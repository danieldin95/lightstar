package api

import (
	"errors"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/danieldin95/lightstar/pkg/compute"
	"github.com/danieldin95/lightstar/pkg/network"
	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
	"github.com/danieldin95/lightstar/pkg/storage"
	"github.com/gorilla/mux"
)

// Node exposes the federation surface of a node. These endpoints are what a
// cluster manager (PolarStar) calls: reads feed the aggregated dashboards, and
// the few writes mirror the operations the manager dashboard exposes (guest
// power/delete, network lifecycle, datastore removal). Every handler is gated
// by a node scope, so a read-only service token cannot mutate the node.
type Node struct{}

var nodeStartedAt = time.Now().Format(time.RFC3339)

var nodeCapabilities = []string{"identity", "facts", "instances", "networks", "datastores", "environments", "automation", "actions", "vxlan-mesh"}

// SetNodeStartedAt lets the process record its real start time once at boot.
func SetNodeStartedAt(value string) {
	if value != "" {
		nodeStartedAt = value
	}
}

func (Node) Router(router *mux.Router) {
	router.HandleFunc("/api/v1/node/identity", Node{}.Identity).Methods("GET")
	router.HandleFunc("/api/v1/node/facts", Node{}.Facts).Methods("GET")
	router.HandleFunc("/api/v1/node/instances", Node{}.Instances).Methods("GET")
	router.HandleFunc("/api/v1/node/instances/{id}", Node{}.Instance).Methods("GET")
	router.HandleFunc("/api/v1/node/instances/{id}/action", Node{}.InstanceAction).Methods("POST")
	router.HandleFunc("/api/v1/node/instances/{id}", Node{}.InstanceDelete).Methods("DELETE")
	router.HandleFunc("/api/v1/node/networks", Node{}.Networks).Methods("GET")
	router.HandleFunc("/api/v1/node/instances/{id}/snapshots", Node{}.InstanceSnapshots).Methods("GET")
	router.HandleFunc("/api/v1/node/instances/{id}/usage", Node{}.InstanceUsage).Methods("GET")
	router.HandleFunc("/api/v1/node/instances/{id}/ssh", Node{}.InstanceSSH).Methods("GET")
	router.HandleFunc("/api/v1/node/networks/{name}/action", Node{}.NetworkAction).Methods("POST")
	router.HandleFunc("/api/v1/node/networks/{name}", Node{}.Network).Methods("GET")
	router.HandleFunc("/api/v1/node/networks/{name}/ports", Node{}.NetworkPorts).Methods("GET")
	router.HandleFunc("/api/v1/node/networks/{name}/leases", Node{}.NetworkLeases).Methods("GET")
	router.HandleFunc("/api/v1/node/networks/{name}/stats", Node{}.NetworkStats).Methods("GET")
	router.HandleFunc("/api/v1/node/networks/{name}", Node{}.NetworkDelete).Methods("DELETE")
	router.HandleFunc("/api/v1/node/datastores", Node{}.Datastores).Methods("GET")
	router.HandleFunc("/api/v1/node/datastores/{name}", Node{}.Datastore).Methods("GET")
	router.HandleFunc("/api/v1/node/datastores/{name}/volumes", Node{}.DatastoreVolumes).Methods("GET")
	router.HandleFunc("/api/v1/node/datastores/{name}/stats", Node{}.DatastoreStats).Methods("GET")
	router.HandleFunc("/api/v1/node/datastores/{name}", Node{}.DatastoreDelete).Methods("DELETE")
	router.HandleFunc("/api/v1/node/datastores/{name}/volumes/{volume}", Node{}.DatastoreVolumeDelete).Methods("DELETE")
	router.HandleFunc("/api/v1/node/templates", Node{}.Templates).Methods("GET")
	router.HandleFunc("/api/v1/node/images", Node{}.Images).Methods("GET")
	// Raw image bytes for the manager's catalog sync. The manager streams this
	// into the target node's image upload endpoint.
	router.HandleFunc("/api/v1/node/images/{name}/data", Node{}.ImageData).Methods("GET")
	router.HandleFunc("/api/v1/node/environments", Node{}.Environments).Methods("GET")
	router.HandleFunc("/api/v1/node/instances", Node{}.CreateInstance).Methods("POST")
	router.HandleFunc("/api/v1/node/networks", Node{}.CreateNetwork).Methods("POST")
	// Cluster-managed automation environments live under their own prefix so
	// they cannot be confused with the read-only /node/environments view.
	NodeAutomation{}.Router(router)
	router.HandleFunc(segmentsPath, Node{}.TopologySegment).Methods("POST")
	router.HandleFunc(segmentsPath+"/{vni}", Node{}.TopologySegment).Methods("GET", "DELETE", "PUT")
}

// nodeScopeAllowed accepts an administrator session or a service token that
// carries the requested node scope. Node endpoints are never reachable by a
// guest session.
func nodeScopeAllowed(w http.ResponseWriter, r *http.Request, scope string) bool {
	user, ok := GetUser(r)
	if !ok {
		ErrorJson(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return false
	}
	if user.Token != "" {
		if !HasScope(user, scope) {
			ErrorJson(w, http.StatusForbidden, "forbidden", "token scope "+scope+" required")
			return false
		}
		return true
	}
	if !IsAdmin(user) {
		ErrorJson(w, http.StatusForbidden, "forbidden", "administrator access required")
		return false
	}
	return true
}

func (Node) Identity(w http.ResponseWriter, r *http.Request) {
	if !nodeScopeAllowed(w, r, service.ScopeNodeIdentityR) {
		return
	}
	ResponseJson(w, localNodeIdentity())
}

func (Node) Facts(w http.ResponseWriter, r *http.Request) {
	if !nodeScopeAllowed(w, r, service.ScopeNodeFactsR) {
		return
	}
	q := parseNodeFactsQuery(r)
	ResponseJson(w, collectLocalFactsWithOptions(q.include, q.fresh))
}

func (Node) Instances(w http.ResponseWriter, r *http.Request) {
	if !nodeScopeAllowed(w, r, service.ScopeNodeInstancesR) {
		return
	}
	ResponseJson(w, collectLocalInstances())
}

// localNodeIdentity describes the process that serves the request.
func localNodeIdentity() schema.NodeIdentity {
	id := schema.NodeIdentity{
		Node:         schema.LocalNodeName,
		NodeID:       service.SERVICE.Cluster.NodeID(),
		Schema:       "lightstar.node-identity/1",
		Version:      schema.NewVersion(),
		Capabilities: nodeCapabilities,
		BootID:       readBootID(),
		StartedAt:    nodeStartedAt,
	}
	return id
}

// Local collections are expensive (one virsh round-trip per guest), and one
// cluster page load asks for facts, instances and health at once. A short TTL
// cache keeps those concurrent requests from multiplying virsh calls while
// staying fresh enough for a read-only view. Base facts live longer than the
// instance cache; optional facts blocks are never cached.
var localFactsCache nodeFactsCache

var localInstancesCache struct {
	sync.Mutex
	at   time.Time
	list schema.ListInstance
	ok   bool
}

// collectLocalInstances returns every guest with the node's administrator view.
// The cluster manager is an administrator-only surface in the MVP, so ownership
// filtering happens on the manager side (and not here).
func collectLocalInstances() schema.ListInstance {
	localInstancesCache.Lock()
	defer localInstancesCache.Unlock()
	if localInstancesCache.ok && time.Since(localInstancesCache.at) < 2*time.Second {
		return localInstancesCache.list
	}
	list := collectLocalInstancesUncached()
	for i := range list.Items {
		loadInstanceMeta(&list.Items[i])
	}
	localInstancesCache.list = list
	localInstancesCache.at = time.Now()
	localInstancesCache.ok = true
	return list
}

func collectLocalInstancesUncached() schema.ListInstance {
	admin := schema.User{Type: "admin", Name: "cluster"}
	list := schema.ListInstance{Items: make([]schema.Instance, 0, 32)}
	Instance{}.GetByUser(&admin, &list)
	sort.SliceStable(list.Items, func(i, j int) bool {
		return list.Items[i].Name < list.Items[j].Name
	})
	list.Metadata.Size = len(list.Items)
	list.Metadata.Total = len(list.Items)
	return list
}

// collectLocalFacts gathers the cached base facts for callers that do not need
// the optional catalog/network/secrets blocks (the health and local-node views).
func collectLocalFacts() schema.NodeFacts {
	return collectLocalFactsWithOptions("", false)
}

func collectLocalFactsUncached() schema.NodeFacts {
	hyper := compute.NewHyper()
	instances := collectLocalInstances()
	stats := instanceStats(instances.Items)
	cpuModel, cpuThreads := collectCPUInfo()
	load1, load5 := readLoadAverage(procLoadAvgPath)
	totalMiB := hyper.MemTotal / (1024 * 1024)
	freeMiB := hyper.MemFree / (1024 * 1024)
	availableMiB := collectAvailableMemoryMiB(freeMiB)
	facts := schema.NodeFacts{
		Node:         schema.LocalNodeName,
		NodeID:       service.SERVICE.Cluster.NodeID(),
		Schema:       "lightstar.node-facts/1",
		CollectedAt:  time.Now().Format(time.RFC3339),
		Version:      schema.NewVersion(),
		Capabilities: nodeCapabilities,
		CPU: schema.NodeCPU{
			Arch:    nodeCPUArch(hyper),
			Model:   cpuModel,
			Sockets: 1,
			Cores:   int(hyper.CpuNum),
			Threads: cpuThreads,
			Load1:   load1,
			Load5:   load5,
		},
		Memory: schema.NodeMemory{
			TotalMiB:     totalMiB,
			FreeMiB:      freeMiB,
			AvailableMiB: availableMiB,
			UsedPercent:  memoryUsedPercent(totalMiB, availableMiB),
		},
		Storage:   localStorageFacts(),
		Instances: stats,
		Status:    schema.NodeStatus{State: schema.NodeStateReady},
		Labels:    map[string]string{},
	}
	return facts
}

func instanceStats(items []schema.Instance) schema.NodeInstanceStats {
	stats := schema.NodeInstanceStats{Total: len(items)}
	for _, item := range items {
		switch item.State {
		case "running":
			stats.Running++
		case "shutoff":
			stats.Shutoff++
		default:
			stats.Other++
		}
		stats.AllocCpu += int(item.MaxCpu)
		stats.AllocMemMiB += item.MaxMem / 1024
	}
	return stats
}

// localStorageFacts summarises the datastores visible to this node. Pool detail
// is best effort: a datastore whose pool-info fails still reports its capacity
// with an empty path/state instead of dropping out of the list.
func localStorageFacts() []schema.NodeStorage {
	pools, err := storage.ListPools()
	if err != nil {
		return nil
	}
	const gib = uint64(1024 * 1024 * 1024)
	out := make([]schema.NodeStorage, 0, len(pools))
	for _, pool := range pools {
		store := storage.NewDataStore(pool)
		item := schema.NodeStorage{
			Name:     store.Name,
			Path:     pool.Path,
			TotalGiB: store.Capacity / gib,
			FreeGiB:  store.Available / gib,
		}
		if info, err := pool.GetInfo(); err == nil {
			item.PoolState = storage.PoolState2Str(info.State)
		}
		out = append(out, item)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func readBootID() string {
	data, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

// Instance returns one guest to a cluster manager.
func (Node) Instance(w http.ResponseWriter, r *http.Request) {
	if !nodeScopeAllowed(w, r, service.ScopeNodeInstancesR) {
		return
	}
	id, _ := GetArg(r, "id")
	instance, err := localInstanceGet(id)
	if err != nil {
		ErrorJson(w, http.StatusNotFound, "instance_not_found", err.Error())
		return
	}
	loadInstanceMeta(&instance)
	ResponseJson(w, instance)
}

// InstanceAction executes a guest power action for a cluster manager.
func (Node) InstanceAction(w http.ResponseWriter, r *http.Request) {
	if !nodeScopeAllowed(w, r, service.ScopeNodeInstancesRW) {
		return
	}
	id, _ := GetArg(r, "id")
	body := struct {
		Action string `json:"action"`
	}{}
	if err := GetData(r, &body); err != nil {
		ErrorJson(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	dom, err := lookupGuest(id)
	if err != nil {
		ErrorJson(w, http.StatusNotFound, "instance_not_found", err.Error())
		return
	}
	defer dom.Free()
	if err := applyInstanceAction(dom, body.Action); err != nil {
		status := http.StatusInternalServerError
		code := "instance_action_failed"
		if errors.Is(err, errUnsupportedAction) {
			status = http.StatusBadRequest
			code = "unsupported_action"
		}
		ErrorJson(w, status, code, err.Error())
		return
	}
	ResponseMsg(w, 0, "success")
}

// InstanceDelete removes an inactive guest and its owned disks.
func (Node) InstanceDelete(w http.ResponseWriter, r *http.Request) {
	if !nodeScopeAllowed(w, r, service.ScopeNodeInstancesRW) {
		return
	}
	id, _ := GetArg(r, "id")
	status, err := localInstanceDelete(id)
	if err != nil {
		code := "instance_delete_failed"
		switch status {
		case http.StatusNotFound:
			code = "instance_not_found"
		case http.StatusConflict:
			code = "instance_active"
		case 0:
			status = http.StatusInternalServerError
		}
		ErrorJson(w, status, code, err.Error())
		return
	}
	ResponseMsg(w, 0, "success")
}

// Networks returns the node's virtual networks to a cluster manager.
func (Node) Networks(w http.ResponseWriter, r *http.Request) {
	if !nodeScopeAllowed(w, r, service.ScopeNodeNetworksR) {
		return
	}
	list, err := localNetworkList()
	if err != nil {
		ErrorJson(w, http.StatusInternalServerError, "network_list_failed", err.Error())
		return
	}
	ResponseJson(w, list)
}

// NetworkAction starts, stops or removes one network.
func (Node) NetworkAction(w http.ResponseWriter, r *http.Request) {
	if !nodeScopeAllowed(w, r, service.ScopeNodeNetworksRW) {
		return
	}
	name, _ := GetArg(r, "name")
	body := struct {
		Action string `json:"action"`
	}{}
	if err := GetData(r, &body); err != nil {
		ErrorJson(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	hyper, err := network.GetHyper()
	if err != nil {
		ErrorJson(w, http.StatusInternalServerError, "network_action_failed", err.Error())
		return
	}
	net, err := hyper.LookupNetwork(name)
	if err != nil {
		ErrorJson(w, http.StatusNotFound, "network_not_found", err.Error())
		return
	}
	defer net.Free()
	if err := applyNetworkAction(net, body.Action); err != nil {
		status := http.StatusInternalServerError
		code := "network_action_failed"
		if errors.Is(err, errUnsupportedAction) {
			status = http.StatusBadRequest
			code = "unsupported_action"
		}
		ErrorJson(w, status, code, err.Error())
		return
	}
	ResponseMsg(w, 0, "success")
}

// NetworkDelete removes one virtual network from the node.
func (Node) NetworkDelete(w http.ResponseWriter, r *http.Request) {
	if !nodeScopeAllowed(w, r, service.ScopeNodeNetworksRW) {
		return
	}
	name, _ := GetArg(r, "name")
	if err := localNetworkDelete(name); err != nil {
		ErrorJson(w, http.StatusInternalServerError, "network_delete_failed", err.Error())
		return
	}
	ResponseMsg(w, 0, "success")
}

// Datastores returns the node's datastores to a cluster manager.
func (Node) Datastores(w http.ResponseWriter, r *http.Request) {
	if !nodeScopeAllowed(w, r, service.ScopeNodeDatastoresR) {
		return
	}
	list, err := localDatastoreList()
	if err != nil {
		ErrorJson(w, http.StatusInternalServerError, "datastore_list_failed", err.Error())
		return
	}
	ResponseJson(w, list)
}

// DatastoreDelete removes one datastore from this node. The name is the pool
// alias (datastore@01) or the pool UUID, matching the read endpoints.
func (Node) DatastoreDelete(w http.ResponseWriter, r *http.Request) {
	if !nodeScopeAllowed(w, r, service.ScopeNodeDatastoresRW) {
		return
	}
	name, _ := GetArg(r, "name")
	status, err := localDatastoreDelete(name)
	if err != nil {
		code := "datastore_delete_failed"
		if status == http.StatusNotFound {
			code = "datastore_not_found"
		}
		if status == 0 {
			status = http.StatusInternalServerError
		}
		ErrorJson(w, status, code, err.Error())
		return
	}
	ResponseMsg(w, 0, "success")
}

// DatastoreVolumeDelete removes one volume from a datastore on this node. The
// store may be an alias or a UUID, and the volume keeps its pool name.
func (Node) DatastoreVolumeDelete(w http.ResponseWriter, r *http.Request) {
	if !nodeScopeAllowed(w, r, service.ScopeNodeDatastoresRW) {
		return
	}
	store, _ := GetArg(r, "name")
	volume, _ := GetArg(r, "volume")
	var status int
	var err error
	if directory := r.URL.Query().Get("directory"); directory != "" {
		status, err = localDirectoryVolumeDelete(store, directory, volume)
	} else {
		status, err = localVolumeDelete(store, volume)
	}
	if err != nil {
		code := "volume_delete_failed"
		switch status {
		case http.StatusNotFound:
			code = "volume_not_found"
		case http.StatusConflict:
			code = "volume_in_use"
		}
		if status == 0 {
			status = http.StatusInternalServerError
		}
		ErrorJson(w, status, code, err.Error())
		return
	}
	ResponseMsg(w, 0, "success")
}

// Templates returns the node's template catalog to a cluster manager.
func (Node) Templates(w http.ResponseWriter, r *http.Request) {
	if !nodeScopeAllowed(w, r, service.ScopeNodeCatalogR) {
		return
	}
	ResponseJson(w, localCatalogTemplates())
}

// Images returns the node's image catalog to a cluster manager.
// ImageData streams one registered image's datastore file to the manager for
// catalog sync. Names are resolved through the image record, so the caller can
// never select an arbitrary path.
func (Node) ImageData(w http.ResponseWriter, r *http.Request) {
	if !nodeScopeAllowed(w, r, service.ScopeNodeCatalogR) {
		return
	}
	name, _ := GetArg(r, "name")
	if service.SERVICE.Images == nil {
		ErrorJson(w, http.StatusNotFound, "not_found", "image not found")
		return
	}
	image, exists := service.SERVICE.Images.Get(name)
	if !exists {
		ErrorJson(w, http.StatusNotFound, "not_found", "image not found")
		return
	}
	filePath, err := imageDatastoreFile(image.Datastore, image.File)
	if err != nil {
		ErrorJson(w, http.StatusNotFound, "not_found", err.Error())
		return
	}
	file, err := os.Open(filePath)
	if err != nil {
		ErrorJson(w, http.StatusNotFound, "not_found", err.Error())
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		ErrorJson(w, http.StatusInternalServerError, "image_data", err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment",
		map[string]string{"filename": filepath.Base(image.File)}))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, filepath.Base(image.File), info.ModTime(), file)
}

func (Node) Images(w http.ResponseWriter, r *http.Request) {
	if !nodeScopeAllowed(w, r, service.ScopeNodeCatalogR) {
		return
	}
	ResponseJson(w, localCatalogImages())
}

// Environments publishes the node's automation environments for the manager's
// aggregated view. The project URL and public SSH keys are metadata already
// visible to the node administrator; the service token only needs read scope.
func (Node) Environments(w http.ResponseWriter, r *http.Request) {
	if !nodeScopeAllowed(w, r, service.ScopeNodeFactsR) {
		return
	}
	list := schema.ListEnvironment{Items: make([]schema.Environment, 0, 8)}
	if service.SERVICE.Environments != nil {
		list.Items = service.SERVICE.Environments.List("")
	}
	list.Total = len(list.Items)
	ResponseJson(w, list)
}

// CreateInstance creates a guest for a cluster manager.
func (Node) CreateInstance(w http.ResponseWriter, r *http.Request) {
	if !nodeScopeAllowed(w, r, service.ScopeNodeInstancesRW) {
		return
	}
	user, _ := GetUser(r)
	conf := schema.Instance{}
	if err := GetData(r, &conf); err != nil {
		ErrorJson(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	owner := strings.TrimSpace(conf.Owner)
	if owner != "" && !guestOwnerAdmin(user) {
		ErrorJson(w, http.StatusForbidden, "forbidden", "administrator role or admin scope required to set owner")
		return
	}
	if owner == "" {
		owner = user.Name
	}
	inst, status, err := localCreateInstance(&conf, owner)
	if err != nil {
		if status == 0 {
			status = http.StatusInternalServerError
		}
		ErrorJson(w, status, "instance_create_failed", err.Error())
		return
	}
	w.WriteHeader(http.StatusCreated)
	ResponseJson(w, inst)
}

// CreateNetwork creates a virtual network for a cluster manager.
func (Node) CreateNetwork(w http.ResponseWriter, r *http.Request) {
	if !nodeScopeAllowed(w, r, service.ScopeNodeNetworksRW) {
		return
	}
	conf := schema.Network{}
	if err := GetData(r, &conf); err != nil {
		ErrorJson(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	status, err := localCreateNetwork(conf)
	if err != nil {
		if status == 0 {
			status = http.StatusInternalServerError
		}
		ErrorJson(w, status, "network_create_failed", err.Error())
		return
	}
	w.WriteHeader(http.StatusCreated)
	ResponseMsg(w, 0, conf.Name+" success")
}
