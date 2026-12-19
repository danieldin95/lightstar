package api

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/danieldin95/lightstar/pkg/compute"
	"github.com/danieldin95/lightstar/pkg/libstar"
	"github.com/danieldin95/lightstar/pkg/network"
	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
	"github.com/danieldin95/lightstar/pkg/storage"
)

// errUnsupportedAction marks an action outside the exposed operation set. The
// HTTP layer maps it to 400 while libvirt failures stay 500.
var errUnsupportedAction = errors.New("unsupported action")

// guestActionAllowed reports whether the cluster surface may execute action.
// The set mirrors the node dashboard's guest power actions.
func guestActionAllowed(action string) bool {
	switch action {
	case "start", "shutdown", "reset", "suspend", "resume", "destroy", "undefine":
		return true
	}
	return false
}

// applyInstanceAction is the shared implementation of the guest power actions
// used by both the node API and the cluster federation surface.
func applyInstanceAction(dom *compute.Domain, action string) error {
	switch action {
	case "start":
		if err := dom.Create(); err != nil {
			return err
		}
		if err := schema.AUTOSTART.Add(schema.AutostartGuest, dom.Name); err != nil {
			libstar.Warn("Instance.Execute: start autostart %s", err)
		}
		if err := dom.SetAutostart(false); err != nil {
			libstar.Warn("Instance.Execute: start %s", err)
		}
	case "shutdown":
		if err := dom.ShutdownFlags(compute.DomainShutdownAcpi); err != nil {
			return err
		}
		if err := schema.AUTOSTART.Remove(schema.AutostartGuest, dom.Name); err != nil {
			libstar.Warn("Instance.Execute: shutdown autostart %s", err)
		}
		if err := dom.SetAutostart(false); err != nil {
			libstar.Warn("Instance.Execute: shutdown %s", err)
		}
	case "suspend":
		if err := dom.Suspend(); err != nil {
			return err
		}
	case "reset":
		if err := dom.Reset(0); err != nil {
			return err
		}
	case "destroy":
		if err := dom.DestroyFlags(compute.DomainDestroyGraceful); err != nil {
			return err
		}
	case "resume":
		if err := dom.Resume(); err != nil {
			return err
		}
	case "undefine":
		var err error
		if xml := compute.NewDomainXMLFromDom(dom, false); xml != nil && xml.OS.NVRAM != "" {
			err = dom.UndefineWithNVRAM(false)
		} else {
			err = dom.Undefine()
		}
		if err != nil {
			return err
		}
		if err := schema.AUTOSTART.Remove(schema.AutostartGuest, dom.Name); err != nil {
			libstar.Warn("Instance.Execute: undefine autostart %s", err)
		}
	default:
		return fmt.Errorf("%w %q", errUnsupportedAction, action)
	}
	return nil
}

// localInstanceAction runs a guest action against this node's hypervisor.
func localInstanceAction(id, action string) error {
	dom, err := lookupGuest(id)
	if err != nil {
		return err
	}
	defer dom.Free()
	return applyInstanceAction(dom, action)
}

// localInstanceGet returns one guest of this node.
func localInstanceGet(id string) (schema.Instance, error) {
	dom, err := lookupGuest(id)
	if err != nil {
		return schema.Instance{}, err
	}
	defer dom.Free()
	inst := compute.NewInstance(*dom)
	fillInstanceDiskVolumes(&inst)
	fillInstanceInterfaceIPs(&inst)
	return inst, nil
}

// listInstanceLeases is injectable so tests do not touch libvirtd or DHCP.
var listInstanceLeases = func() (schema.DHCPLeases, error) {
	leases := make(schema.DHCPLeases, 64)
	err := (DHCPLease{}).Getx(leases)
	return leases, err
}

// fillInstanceInterfaceIPs assigns each interface the DHCP lease IP matching
// its MAC. The v1/node instance detail paths build the instance from libvirt
// XML only, so the IP address column stayed empty after federation; existing
// explicit IPs are kept and unmatched interfaces stay empty ("—").
func fillInstanceInterfaceIPs(inst *schema.Instance) {
	if inst == nil || len(inst.Interfaces) == 0 {
		return
	}
	leases, err := listInstanceLeases()
	if err != nil || len(leases) == 0 {
		return
	}
	byMac := make(map[string]string, len(leases))
	for _, lease := range leases {
		mac := strings.ToLower(strings.TrimSpace(lease.Mac))
		if mac == "" || strings.TrimSpace(lease.IPAddr) == "" {
			continue
		}
		if _, ok := byMac[mac]; !ok {
			byMac[mac] = lease.IPAddr
		}
	}
	for i := range inst.Interfaces {
		if strings.TrimSpace(inst.Interfaces[i].IpAddr) != "" {
			continue
		}
		mac := strings.ToLower(strings.TrimSpace(inst.Interfaces[i].Address))
		if mac != "" {
			if ip := byMac[mac]; ip != "" {
				inst.Interfaces[i].IpAddr = ip
			}
		}
	}
}

// fillInstanceDiskVolumes stats every disk source so the instance detail
// carries the capacity/allocation the dashboard and the manager read. The
// legacy /api/instance/{id}/disk handler did this per row; the v1/node detail
// responses used by PolarStar did not. A source the node cannot stat (a block
// device, a removed file) keeps the zero Volume and is shown as "-".
func fillInstanceDiskVolumes(inst *schema.Instance) {
	if inst == nil {
		return
	}
	for i := range inst.Disks {
		disk := &inst.Disks[i]
		if strings.TrimSpace(disk.Source) == "" {
			continue
		}
		vol, err := storage.FileVolumeInfo(disk.Source, disk.Format)
		if err != nil {
			continue
		}
		disk.Volume = schema.Volume{
			Type:       vol.Type,
			Capacity:   vol.Capacity,
			Allocation: vol.Allocation,
		}
	}
}

// localInstanceDelete removes an inactive guest and its owned disks.
func localInstanceDelete(id string) (int, error) {
	dom, err := lookupGuest(id)
	if err != nil {
		return 404, err
	}
	defer dom.Free()
	return deleteInstance(dom)
}

// localNetworkList returns the virtual networks of this node.
func localNetworkList() (schema.ListNetwork, error) {
	list := schema.ListNetwork{Items: make([]schema.Network, 0, 16)}
	objs, err := network.ListNetworks()
	if err != nil {
		return list, err
	}
	for _, obj := range objs {
		item := network.NewNetwork(obj)
		list.Items = append(list.Items, item)
		_ = obj.Free()
	}
	sort.SliceStable(list.Items, func(i, j int) bool { return list.Items[i].Name < list.Items[j].Name })
	list.Metadata.Size = len(list.Items)
	list.Metadata.Total = len(list.Items)
	return list, nil
}

// applyNetworkAction is shared by the node and cluster network surfaces.
func applyNetworkAction(net *network.Network, action string) error {
	switch action {
	case "start":
		return net.Create()
	case "stop", "destroy":
		return net.Destroy()
	case "remove":
		if err := net.Destroy(); err != nil {
			libstar.Warn("Network.execute: destroy %s", err)
		}
		if err := net.Undefine(); err != nil {
			return err
		}
		if err := schema.AUTOSTART.Remove(schema.AutostartNetwork, net.Name); err != nil {
			libstar.Warn("Network.execute: remove autostart %s", err)
		}
		return nil
	}
	return fmt.Errorf("%w %q", errUnsupportedAction, action)
}

// localNetworkAction runs a network action against this node.
func localNetworkAction(name, action string) error {
	hyper, err := network.GetHyper()
	if err != nil {
		return err
	}
	net, err := hyper.LookupNetwork(name)
	if err != nil {
		return err
	}
	defer net.Free()
	return applyNetworkAction(net, action)
}

// localNetworkDelete removes a virtual network from this node.
func localNetworkDelete(name string) error {
	return localNetworkAction(name, "remove")
}

// localDatastoreDelete removes one datastore from this node. The pool alias or
// UUID is resolved first so a manager can address a pool exactly like the node
// dashboard does; the same change lock serialises it with the local datastore
// API. Directory pools lose their files here, so only the datastore write scope
// reaches this helper.
func localDatastoreDelete(name string) (int, error) {
	storageChanges.Lock()
	defer storageChanges.Unlock()
	pool, err := storage.LookupPoolByUUIDOrName(name)
	if err != nil {
		return http.StatusNotFound, err
	}
	defer pool.Free()
	if err := pool.Remove(); err != nil {
		return http.StatusInternalServerError, err
	}
	return 0, nil
}

// localDatastoreList returns the datastores of this node.
func localDatastoreList() (schema.ListDataStore, error) {
	list := schema.ListDataStore{Items: make([]schema.DataStore, 0, 16)}
	pools, err := storage.ListPools()
	if err != nil {
		return list, err
	}
	for _, pool := range pools {
		list.Items = append(list.Items, storage.NewDataStore(pool))
	}
	sort.SliceStable(list.Items, func(i, j int) bool { return list.Items[i].Name < list.Items[j].Name })
	list.Metadata.Size = len(list.Items)
	list.Metadata.Total = len(list.Items)
	return list, nil
}

// localCatalogTemplates returns the templates registered on this node.
func localCatalogTemplates() schema.ListTemplate {
	list := schema.ListTemplate{Items: []schema.Template{}}
	if service.SERVICE.Templates == nil {
		return list
	}
	list.Items = service.SERVICE.Templates.List()
	for i := range list.Items {
		list.Items[i] = templateWithArch(list.Items[i])
	}
	list.Total = len(list.Items)
	return list
}

// localCatalogImages returns the images registered on this node.
func localCatalogImages() schema.ListImage {
	list := schema.ListImage{Items: []schema.Image{}}
	if service.SERVICE.Images == nil {
		return list
	}
	list.Items = service.SERVICE.Images.List()
	list.Total = len(list.Items)
	return list
}

// createNetwork defines and starts a virtual network. It is shared by the node
// dashboard, the node federation surface and the PolarStar manager.
func createNetwork(conf schema.Network) (int, error) {
	if strings.TrimSpace(conf.Name) == "" {
		return http.StatusBadRequest, fmt.Errorf("network name is required")
	}
	xmlObj, err := Network2XML(conf)
	if err != nil {
		return http.StatusBadRequest, err
	}
	libstar.Debug("createNetwork %s", libstar.XML.Encode(xmlObj))
	hyper, err := network.GetHyper()
	if err != nil {
		return http.StatusInternalServerError, err
	}
	netVir, err := hyper.NetworkDefineXML(libstar.XML.Encode(xmlObj))
	if err != nil {
		return http.StatusInternalServerError, err
	}
	defer netVir.Free()
	if err := netVir.Create(); err != nil {
		return http.StatusInternalServerError, err
	}
	if err := netVir.SetAutostart(true); err != nil {
		return http.StatusInternalServerError, err
	}
	return 0, nil
}

// localCreateNetwork creates a network on this node.
func localCreateNetwork(conf schema.Network) (int, error) {
	return createNetwork(conf)
}

// localCreateInstance creates a guest from a template (or an explicit disk) on
// this node. It mirrors the v1 create path without the HTTP/idempotency layer,
// so the node and PolarStar share one implementation.
func localCreateInstance(conf *schema.Instance, owner string) (schema.Instance, int, error) {
	if err := ValidateLabels(conf.Labels); err != nil {
		return schema.Instance{}, http.StatusUnprocessableEntity, err
	}
	lifecycle, err := schema.NormalizeLifecycle(conf.Lifecycle)
	if err != nil {
		return schema.Instance{}, http.StatusUnprocessableEntity, err
	}
	conf.Lifecycle = lifecycle
	expiresAt, err := schema.ResolveExpiry(time.Now(), conf.TTL, conf.ExpiresAt)
	if err != nil {
		return schema.Instance{}, http.StatusUnprocessableEntity, err
	}
	conf.ExpiresAt = expiresAt
	if status, code, err := applyCatalogSource(conf); err != nil {
		return schema.Instance{}, status, fmt.Errorf("%s: %w", code, err)
	}
	if !storage.ValidFileName(strings.TrimSpace(conf.Name)) {
		return schema.Instance{}, http.StatusBadRequest, fmt.Errorf("a valid guest name is required")
	}
	dom, _, status, err := createInstance(conf)
	if err != nil {
		if status == 0 {
			status = http.StatusInternalServerError
		}
		return schema.Instance{}, status, err
	}
	defer dom.Free()
	inst := compute.NewInstance(*dom)
	if err := saveInstanceMeta(&inst, owner, conf.Labels, conf.Lifecycle, conf.ExpiresAt); err != nil {
		if _, reclaimErr := reclaimGuest(inst.Name, true); reclaimErr != nil {
			libstar.Warn("cluster create %s: rollback: %v", inst.Name, reclaimErr)
		}
		return schema.Instance{}, http.StatusInternalServerError, err
	}
	publishInstanceEvent("instance.created", owner, inst)
	return inst, http.StatusCreated, nil
}

// SetInstanceOwner assigns a cluster guest to a PolarStar account. Ownership
// is manager-local state (cluster/owners.json): the node is only read to
// confirm the guest exists, never written, so the action works with every node
// version. An empty owner clears the assignment.
func (Cluster) SetInstanceOwner(w http.ResponseWriter, r *http.Request) {
	if _, ok := authorizeClusterOwnerWrite(w, r, service.ScopeGuestRW); !ok {
		return
	}
	id, _ := GetArg(r, "id")
	id = strings.TrimSpace(id)
	if id == "" {
		ErrorJson(w, http.StatusBadRequest, "invalid_id", "guest id is required")
		return
	}
	body := struct {
		Owner  string `json:"owner"`
		Public *bool  `json:"public,omitempty"`
	}{}
	if err := GetData(r, &body); err != nil {
		ErrorJson(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	owner := strings.TrimSpace(body.Owner)
	if len(owner) > 128 || strings.ContainsAny(owner, "\x00\r\n") {
		ErrorJson(w, http.StatusUnprocessableEntity, "invalid_owner", "a valid owner is required")
		return
	}
	if owner != "" {
		if _, ok := service.SERVICE.Users.Get(owner); !ok {
			ErrorJson(w, http.StatusUnprocessableEntity, "unknown_owner",
				"owner must be a PolarStar user")
			return
		}
	}
	user, _ := GetUser(r)
	node, ok := clusterTargetNode(w, r, GetQueryOne(r, "node"))
	if !ok {
		return
	}
	instance, err := readNodeInstance(r.Context(), node, id, clusterReadTimeout)
	if err != nil {
		writeInstanceLookupError(w, err)
		return
	}
	if !isManagerAdmin(user) {
		currentOwner := clusterResourceOwner(clusterResourceInstance, node.Name, instance.UUID, instance.Owner)
		if currentOwner != user.Name || (owner != "" && owner != user.Name) {
			ErrorJson(w, http.StatusNotFound, "instance_not_found", "instance not found")
			return
		}
	}
	public := clusterResourcePublic(clusterResourceInstance, node.Name, instance.UUID, instance.Public)
	if body.Public != nil {
		public = *body.Public
	}
	if store := clusterOwnerStore(); store == nil {
		ErrorJson(w, http.StatusServiceUnavailable, "owner_store",
			"manager owner ledger is not available")
		return
	} else if err := store.SetResourceVisibility(clusterResourceInstance, node.Name, instance.UUID, instance.Name, owner, public, user.Name); err != nil {
		ErrorJson(w, http.StatusServiceUnavailable, "owner_store", "manager owner ledger is not available")
		return
	}
	applyClusterOwner(node.Name, &instance)
	clusterCache.invalidateNode(node.Name)
	ResponseJson(w, schema.ClusterInstance{Node: node.Name, Instance: instance})
}

// SetResourceOwner assigns a manager resource to a PolarStar account. Node
// resources use ?node=, while manager-owned resources use PolarStar as their
// ledger node. The owner check is applied before any subsequent operation.
func (Cluster) SetResourceOwner(w http.ResponseWriter, r *http.Request) {
	resource, _ := GetArg(r, "resource")
	id, _ := GetArg(r, "id")
	resource = strings.TrimSuffix(strings.TrimSpace(resource), "s")
	if resource == "" || id == "" {
		ErrorJson(w, http.StatusBadRequest, "invalid_resource", "resource and id are required")
		return
	}
	kind := resource
	switch kind {
	case "network", "datastore", "template", "image", "secret", "node":
	default:
		ErrorJson(w, http.StatusNotFound, "not_found", "resource not found")
		return
	}
	user, _ := GetUser(r)
	guestCatalogOwner := isManagerGuestSession(user) &&
		(kind == clusterResourceTemplate || kind == clusterResourceImage || kind == clusterResourceSecret)
	if !guestCatalogOwner {
		if _, ok := authorizeCluster(w, r, resourceWriteScopesForKind(kind)...); !ok {
			return
		}
	}
	body := struct {
		Owner  string `json:"owner"`
		Public *bool  `json:"public,omitempty"`
	}{}
	if err := GetData(r, &body); err != nil {
		ErrorJson(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	owner := strings.TrimSpace(body.Owner)
	if owner == "" {
		ErrorJson(w, http.StatusUnprocessableEntity, "invalid_owner", "owner is required")
		return
	}
	if _, exists := service.SERVICE.Users.Get(owner); !exists {
		ErrorJson(w, http.StatusUnprocessableEntity, "unknown_owner", "owner must be a PolarStar user")
		return
	}
	if !isManagerAdmin(user) && owner != user.Name {
		ErrorJson(w, http.StatusForbidden, "forbidden", "only administrators can assign another owner")
		return
	}
	node := schema.ClusterManagerNode
	if kind == "node" {
		node = id
		public := clusterResourcePublic(kind, node, id, false)
		if body.Public != nil {
			public = *body.Public
		}
		if current, ok := service.SERVICE.Cluster.Get(id); !ok {
			ErrorJson(w, http.StatusNotFound, "not_found", "node not found")
			return
		} else if !isManagerAdmin(user) && clusterResourceOwner(kind, node, id, current.Owner) != user.Name {
			ErrorJson(w, http.StatusNotFound, "not_found", "resource not found")
			return
		} else if err := service.SERVICE.Cluster.Update(id, schema.ClusterNode{Owner: owner}); err != nil {
			ErrorJson(w, http.StatusInternalServerError, "owner_store", err.Error())
			return
		} else {
			current.Owner, current.Public = owner, public
			setClusterResourceOwnerVisibility(kind, node, id, current.Name, owner, public, user.Name)
			ResponseJson(w, sanitizeNode(current))
			return
		}
	}
	if kind == clusterResourceNetwork {
		nodeParam := strings.TrimSpace(r.URL.Query().Get("node"))
		if record, ok := clusterNetworkStore().Get(id); ok &&
			(nodeParam == "" || nodeParam == schema.ClusterManagerNode) {
			node = schema.ClusterManagerNode
			public := clusterResourcePublic(kind, node, id, false)
			if body.Public != nil {
				public = *body.Public
			}
			if !isManagerAdmin(user) && clusterResourceOwner(kind, node, id, record.Owner) != user.Name {
				ErrorJson(w, http.StatusNotFound, "not_found", "resource not found")
				return
			}
			_ = clusterNetworkStore().Update(id, func(item *schema.ClusterNetworkRecord) { item.Owner, item.Public = owner, public })
			setClusterResourceOwnerVisibility(kind, node, id, record.Name, owner, public, user.Name)
			ResponseJson(w, clusterNetworkView(func() schema.ClusterNetworkRecord { updated, _ := clusterNetworkStore().Get(id); return updated }()))
			return
		}
	}
	if strings.TrimSpace(r.URL.Query().Get("node")) == "" {
		ErrorJson(w, http.StatusBadRequest, "ambiguous_node", "node is required for this resource")
		return
	}
	node = strings.TrimSpace(r.URL.Query().Get("node"))
	public := clusterResourcePublic(kind, node, id, false)
	if body.Public != nil {
		public = *body.Public
	}
	if _, ok := service.SERVICE.Cluster.Get(node); !ok && node != schema.LocalNodeName {
		ErrorJson(w, http.StatusNotFound, "node_not_found", "node not found")
		return
	}
	if !isManagerAdmin(user) && clusterResourceOwner(kind, node, id, "") != user.Name {
		ErrorJson(w, http.StatusNotFound, "not_found", "resource not found")
		return
	}
	if node == schema.LocalNodeName {
		var err error
		switch kind {
		case clusterResourceTemplate:
			if service.SERVICE.Templates == nil {
				err = os.ErrNotExist
			} else {
				err = service.SERVICE.Templates.SetOwner(id, owner)
			}
		case clusterResourceImage:
			if service.SERVICE.Images == nil {
				err = os.ErrNotExist
			} else {
				err = service.SERVICE.Images.SetOwner(id, owner)
			}
		case clusterResourceSecret:
			if service.SERVICE.Secrets == nil {
				err = os.ErrNotExist
			} else {
				err = service.SERVICE.Secrets.SetOwner(id, owner)
			}
		}
		if err != nil {
			ErrorJson(w, http.StatusNotFound, "not_found", "resource not found")
			return
		}
		if body.Public != nil {
			switch kind {
			case clusterResourceTemplate:
				err = service.SERVICE.Templates.SetPublic(id, public)
			case clusterResourceImage:
				err = service.SERVICE.Images.SetPublic(id, public)
			case clusterResourceSecret:
				err = service.SERVICE.Secrets.SetPublic(id, public)
			}
			if err != nil {
				ErrorJson(w, http.StatusNotFound, "not_found", "resource not found")
				return
			}
		}
	}
	setClusterResourceOwnerVisibility(kind, node, id, id, owner, public, user.Name)
	ResponseJson(w, map[string]interface{}{"resource": resource, "id": id, "owner": owner, "public": public, "node": node})
}
