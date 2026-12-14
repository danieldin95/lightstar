package api

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/danieldin95/lightstar/pkg/compute"
	"github.com/danieldin95/lightstar/pkg/metrics"
	"github.com/danieldin95/lightstar/pkg/network"
	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
	"github.com/danieldin95/lightstar/pkg/storage"
)

// The node federation surface carries one resource at a time so PolarStar can
// render a detail page without proxying the node dashboard's /api routes. Every
// handler below is read-only and reuses the same helpers as the corresponding
// local handler, so the node dashboard and the manager stay in sync.

// Network returns one virtual network by name or UUID.
func (Node) Network(w http.ResponseWriter, r *http.Request) {
	if !nodeScopeAllowed(w, r, service.ScopeNodeNetworksR) {
		return
	}
	name, _ := GetArg(r, "name")
	item, err := localNetworkDetail(name)
	if err != nil {
		ErrorJson(w, http.StatusNotFound, "network_not_found", err.Error())
		return
	}
	ResponseJson(w, item)
}

// Datastore returns one datastore by name or UUID.
func (Node) Datastore(w http.ResponseWriter, r *http.Request) {
	if !nodeScopeAllowed(w, r, service.ScopeNodeDatastoresR) {
		return
	}
	name, _ := GetArg(r, "name")
	item, err := localDatastoreDetail(name)
	if err != nil {
		ErrorJson(w, http.StatusNotFound, "datastore_not_found", err.Error())
		return
	}
	ResponseJson(w, item)
}

// InstanceSnapshots returns the snapshot list of one guest.
func (Node) InstanceSnapshots(w http.ResponseWriter, r *http.Request) {
	if !nodeScopeAllowed(w, r, service.ScopeNodeInstancesR) {
		return
	}
	id, _ := GetArg(r, "id")
	list, err := localInstanceSnapshots(id)
	if err != nil {
		ErrorJson(w, http.StatusNotFound, "instance_not_found", err.Error())
		return
	}
	ResponseJson(w, list)
}

// InstanceUsage returns the newest usage sample of one guest.
func (Node) InstanceUsage(w http.ResponseWriter, r *http.Request) {
	if !nodeScopeAllowed(w, r, service.ScopeNodeInstancesR) {
		return
	}
	id, _ := GetArg(r, "id")
	list, err := localInstanceUsage(id)
	if err != nil {
		ErrorJson(w, http.StatusNotFound, "instance_not_found", err.Error())
		return
	}
	ResponseJson(w, list)
}

// InstanceSSH returns the SSH access bundle of one guest.
func (Node) InstanceSSH(w http.ResponseWriter, r *http.Request) {
	if !nodeScopeAllowed(w, r, service.ScopeNodeInstancesR) {
		return
	}
	id, _ := GetArg(r, "id")
	info, err := localInstanceSSH(id)
	if err != nil {
		ErrorJson(w, http.StatusNotFound, "instance_not_found", err.Error())
		return
	}
	ResponseJson(w, info)
}

// DatastoreVolumes lists the volumes of one datastore.
func (Node) DatastoreVolumes(w http.ResponseWriter, r *http.Request) {
	if !nodeScopeAllowed(w, r, service.ScopeNodeDatastoresR) {
		return
	}
	name, _ := GetArg(r, "name")
	list, err := localDatastoreVolumesAt(name, r.URL.Query().Get("directory"))
	if err != nil {
		ErrorJson(w, http.StatusNotFound, "datastore_not_found", err.Error())
		return
	}
	ResponseJson(w, list)
}

// DatastoreStats returns the current usage and last-hour history of one
// datastore.
func (Node) DatastoreStats(w http.ResponseWriter, r *http.Request) {
	if !nodeScopeAllowed(w, r, service.ScopeNodeDatastoresR) {
		return
	}
	name, _ := GetArg(r, "name")
	window, err := parseStatsWindow(r.URL.Query().Get("range"))
	if err != nil {
		ErrorJson(w, http.StatusUnprocessableEntity, "invalid_range", err.Error())
		return
	}
	stats, err := localDatastoreStats(name, window)
	if err != nil {
		ErrorJson(w, http.StatusNotFound, "datastore_not_found", err.Error())
		return
	}
	ResponseJson(w, stats)
}

// NetworkPorts lists the guest interfaces attached to one network.
func (Node) NetworkPorts(w http.ResponseWriter, r *http.Request) {
	if !nodeScopeAllowed(w, r, service.ScopeNodeNetworksR) {
		return
	}
	name, _ := GetArg(r, "name")
	list, err := localNetworkPorts(name)
	if err != nil {
		ErrorJson(w, http.StatusNotFound, "network_not_found", err.Error())
		return
	}
	ResponseJson(w, list)
}

// NetworkLeases lists the DHCP leases of one network.
func (Node) NetworkLeases(w http.ResponseWriter, r *http.Request) {
	if !nodeScopeAllowed(w, r, service.ScopeNodeNetworksR) {
		return
	}
	name, _ := GetArg(r, "name")
	list, err := localNetworkLeases(name)
	if err != nil {
		ErrorJson(w, http.StatusNotFound, "network_not_found", err.Error())
		return
	}
	ResponseJson(w, list)
}

// NetworkStats returns the port/lease counts and last-hour bridge traffic.
func (Node) NetworkStats(w http.ResponseWriter, r *http.Request) {
	if !nodeScopeAllowed(w, r, service.ScopeNodeNetworksR) {
		return
	}
	name, _ := GetArg(r, "name")
	window, err := parseStatsWindow(r.URL.Query().Get("range"))
	if err != nil {
		ErrorJson(w, http.StatusUnprocessableEntity, "invalid_range", err.Error())
		return
	}
	stats, err := localNetworkStats(name, window)
	if err != nil {
		ErrorJson(w, http.StatusNotFound, "network_not_found", err.Error())
		return
	}
	ResponseJson(w, stats)
}

// ---- local helpers --------------------------------------------------------

func localNetworkDetail(name string) (schema.Network, error) {
	objs, err := network.ListNetworks()
	if err != nil {
		return schema.Network{}, err
	}
	for _, obj := range objs {
		item := network.NewNetwork(obj)
		_ = obj.Free()
		if item.Name == name || (item.UUID != "" && item.UUID == name) {
			return item, nil
		}
	}
	return schema.Network{}, errNodeNotFound("network", name)
}

func localDatastoreDetail(name string) (schema.DataStore, error) {
	pool, err := storage.LookupPoolByUUIDOrName(name)
	if err != nil {
		return schema.DataStore{}, err
	}
	defer pool.Free()
	return storage.NewDataStore(*pool), nil
}

func localInstanceSnapshots(id string) (schema.ListSnapshot, error) {
	list := schema.ListSnapshot{Items: make([]schema.Snapshot, 0, 16)}
	dom, err := lookupGuest(id)
	if err != nil {
		return list, err
	}
	defer dom.Free()
	objs, err := dom.ListAllSnapshots(0)
	if err != nil {
		return list, err
	}
	for _, obj := range objs {
		if sn := compute.NewSnapshotXMLFromDom(&obj); sn != nil {
			list.Items = append(list.Items, schema.Snapshot{
				Name:      sn.Name,
				State:     sn.State,
				IsCurrent: sn.IsCurrent,
				Uptime:    time.Now().Unix() - sn.CreateAt,
			})
		}
		_ = obj.Free()
	}
	sort.SliceStable(list.Items, func(i, j int) bool { return list.Items[i].Uptime < list.Items[j].Uptime })
	list.Metadata.Size = len(list.Items)
	list.Metadata.Total = len(list.Items)
	return list, nil
}

func localInstanceUsage(id string) (guestUsageList, error) {
	at, items := guestUsageSnapshot()
	for _, item := range items {
		if item.UUID == id || item.Name == id {
			list := guestUsageList{At: at, Items: []metrics.GuestUsage{item}}
			list.Metadata.Size = 1
			list.Metadata.Total = 1
			return list, nil
		}
	}
	return guestUsageList{}, errNodeNotFound("instance", id)
}

func localInstanceSSH(id string) (sshInfo, error) {
	dom, err := lookupGuest(id)
	if err != nil {
		return sshInfo{}, err
	}
	defer dom.Free()
	return sshInfoFor(dom), nil
}

func localDatastoreVolumes(name string) (schema.Volumes, error) {
	return localDatastoreVolumesAt(name, "")
}

// localDatastoreVolumesAt lists the root or one directory inside a datastore.
// The relative directory is validated by storage.DirectoryPath, so a manager or
// operator can browse nested directories without escaping the pool.
func localDatastoreVolumesAt(name, directory string) (schema.Volumes, error) {
	list := schema.Volumes{Items: make([]schema.Volume, 0, 32)}
	pool, err := storage.LookupPoolByUUIDOrName(name)
	if err != nil {
		return list, err
	}
	defer pool.Free()
	var infos map[string]storage.VolumeInfo
	if directory = strings.TrimSpace(directory); directory != "" {
		infos, err = pool.ListDirectory(directory)
	} else {
		infos, err = pool.List()
	}
	if err != nil {
		return list, err
	}
	for _, info := range infos {
		volume := schema.Volume{
			Pool:       info.Pool,
			Name:       info.Name,
			Type:       info.Type,
			Allocation: info.Allocation,
			Capacity:   info.Capacity,
		}
		if !info.ModifiedAt.IsZero() {
			volume.ModifiedAt = info.ModifiedAt.Format(time.RFC3339)
		}
		list.Items = append(list.Items, volume)
	}
	sort.Slice(list.Items, func(i, j int) bool { return list.Items[i].Name < list.Items[j].Name })
	list.Metadata.Size = len(list.Items)
	list.Metadata.Total = len(list.Items)
	return list, nil
}

// statsWindow is the window one detail chart asks for. The one-hour default
// feeds the sparkline tile; the zoom dialog can ask for 6h or 24h and the
// samplers downsample so the series stays chart-sized.
type statsWindow struct {
	Window time.Duration
	Step   time.Duration
}

// parseStatsWindow validates the ?range= value shared by the datastore and
// network statistics endpoints.
func parseStatsWindow(value string) (statsWindow, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", "1h":
		return statsWindow{Window: time.Hour, Step: metrics.Interval}, nil
	case "6h":
		return statsWindow{Window: 6 * time.Hour, Step: time.Minute}, nil
	case "24h":
		return statsWindow{Window: 24 * time.Hour, Step: 5 * time.Minute}, nil
	default:
		return statsWindow{}, fmt.Errorf("range must be 1h, 6h or 24h")
	}
}

func localDatastoreStats(name string, window statsWindow) (dataStoreStats, error) {
	pool, err := storage.LookupPoolByUUIDOrName(name)
	if err != nil {
		return dataStoreStats{}, err
	}
	defer pool.Free()
	now := time.Now().Unix()
	usage, found := metrics.DATASTORES.Lookup(pool.Name)
	if !found {
		info, err := pool.GetInfo()
		if err != nil {
			return dataStoreStats{}, err
		}
		used := info.Allocation
		if used == 0 && info.Capacity > 0 && info.Available <= info.Capacity {
			used = info.Capacity - info.Available
		}
		usage = metrics.DatastoreUsage{
			Name: pool.Name, Capacity: info.Capacity,
			Allocation: used, Available: info.Available, At: now,
		}
	}
	pct := 0.0
	if usage.Capacity > 0 {
		pct = float64(usage.Allocation) / float64(usage.Capacity) * 100
	}
	start := now - int64(window.Window.Seconds())
	step := int64(window.Step.Seconds())
	return dataStoreStats{
		Name: pool.Name, Capacity: usage.Capacity, Used: usage.Allocation,
		Available: usage.Available, Pct: pct, At: now, Start: start, End: now,
		Step: int(step), Points: metrics.DATASTORES.HistoryRange(pool.Name, start, step),
	}, nil
}

func networkLeaseOf(name string) (schema.Network, []network.DHCPLease, error) {
	item, err := localNetworkDetail(name)
	if err != nil {
		return schema.Network{}, nil, err
	}
	leases, lerr := network.LookupLeases(item.UUID)
	if lerr != nil && item.Name != "" {
		leases, lerr = network.LookupLeases(item.Name)
	}
	if lerr != nil {
		leases = nil
	}
	return item, leases, nil
}

func localNetworkPorts(name string) (schema.ListInterface, error) {
	list := schema.ListInterface{Items: make([]schema.Interface, 0, 16)}
	item, leases, err := networkLeaseOf(name)
	if err != nil {
		return list, err
	}
	byMac := make(map[string]string, len(leases))
	for _, lease := range leases {
		byMac[strings.ToLower(lease.Mac)] = lease.IPAddr
	}
	for _, dom := range collectLocalInstances().Items {
		for _, port := range dom.Interfaces {
			if port.Source != item.Bridge && port.Source != item.Name && port.Source != item.UUID {
				continue
			}
			if ip := byMac[strings.ToLower(port.Address)]; ip != "" {
				port.IpAddr = ip
			}
			list.Items = append(list.Items, port)
		}
	}
	sort.SliceStable(list.Items, func(i, j int) bool {
		if list.Items[i].Domain.Name != list.Items[j].Domain.Name {
			return list.Items[i].Domain.Name < list.Items[j].Domain.Name
		}
		return list.Items[i].Device < list.Items[j].Device
	})
	list.Metadata.Size = len(list.Items)
	list.Metadata.Total = len(list.Items)
	return list, nil
}

func localNetworkLeases(name string) (schema.ListDHCPLease, error) {
	list := schema.ListDHCPLease{Items: make([]schema.DHCPLease, 0, 32)}
	_, leases, err := networkLeaseOf(name)
	if err != nil {
		return list, err
	}
	for _, lease := range leases {
		list.Items = append(list.Items, schema.DHCPLease{
			Mac: lease.Mac, IPAddr: lease.IPAddr, Prefix: lease.Prefix,
			Hostname: lease.Hostname, Type: lease.Type,
		})
	}
	sort.SliceStable(list.Items, func(i, j int) bool { return list.Items[i].IPAddr < list.Items[j].IPAddr })
	list.Metadata.Size = len(list.Items)
	list.Metadata.Total = len(list.Items)
	return list, nil
}

func localNetworkStats(name string, window statsWindow) (networkStats, error) {
	item, leases, err := networkLeaseOf(name)
	if err != nil {
		return networkStats{}, err
	}
	end := time.Now().Unix()
	start := end - int64(window.Window.Seconds())
	step := int64(window.Step.Seconds())
	points := metrics.HISTORY.BridgeRange(item.Bridge, start, step)
	if points == nil {
		points = []metrics.Point{}
	}
	rx, tx := 0.0, 0.0
	if len(points) > 0 {
		last := points[len(points)-1]
		rx, tx = last.RX, last.TX
	}
	admin := schema.User{Name: "admin", Type: "admin"}
	return networkStats{
		UUID: item.UUID, Name: item.Name, Bridge: item.Bridge, State: item.State,
		Ports:  networkPortCount(&admin, item.Bridge),
		Leases: networkLeaseStats{Used: len(leases), Pool: leasePoolSize(item.Range)},
		RX:     rx, TX: tx, Start: start, End: end,
		Step: int(step), Points: points,
	}, nil
}

// errNodeNotFound keeps the detail helpers' 404s recognisable without a new
// dependency on the mux layer.
func errNodeNotFound(kind, name string) error {
	return &nodeNotFoundError{kind: kind, name: name}
}

type nodeNotFoundError struct {
	kind string
	name string
}

func (e *nodeNotFoundError) Error() string {
	return e.kind + " not found: " + e.name
}
