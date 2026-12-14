package api

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/danieldin95/lightstar/pkg/schema"
)

// Detail reads for the PolarStar dashboards. Each handler resolves the owning
// node (the ?node= parameter is mandatory) and either serves the local node or
// forwards to the node's /api/v1/node/... federation endpoint. No resource is
// mutated here.

func writeDetailError(w http.ResponseWriter, err error) {
	if _, ok := err.(*nodeNotFoundError); ok {
		ErrorJson(w, http.StatusNotFound, "not_found", err.Error())
		return
	}
	writeClusterOpError(w, err)
}

// Network returns one network plus its node.
func (Cluster) Network(w http.ResponseWriter, r *http.Request) {
	if !clusterAccessAllowed(w, r) {
		return
	}
	name, _ := GetArg(r, "name")
	node, ok := clusterTargetNode(w, r, "")
	if !ok {
		return
	}
	item := schema.Network{}
	var err error
	if node.Name == schema.LocalNodeName {
		item, err = localNetworkDetail(name)
	} else {
		err = nodeGetJSON(node, "/api/v1/node/networks/"+url.PathEscape(name), &item)
	}
	if err != nil {
		writeDetailError(w, err)
		return
	}
	ResponseJson(w, schema.ClusterNetwork{Node: node.Name, Network: item})
}

// Datastore returns one datastore plus its node.
func (Cluster) Datastore(w http.ResponseWriter, r *http.Request) {
	if !clusterAccessAllowed(w, r) {
		return
	}
	name, _ := GetArg(r, "name")
	node, ok := clusterTargetNode(w, r, "")
	if !ok {
		return
	}
	item := schema.DataStore{}
	var err error
	if node.Name == schema.LocalNodeName {
		item, err = localDatastoreDetail(name)
	} else {
		err = nodeGetJSON(node, "/api/v1/node/datastores/"+url.PathEscape(name), &item)
	}
	if err != nil {
		writeDetailError(w, err)
		return
	}
	ResponseJson(w, schema.ClusterDataStore{Node: node.Name, DataStore: item})
}

// InstanceSnapshots returns one guest's snapshots.
func (Cluster) InstanceSnapshots(w http.ResponseWriter, r *http.Request) {
	if !clusterAccessAllowed(w, r) {
		return
	}
	id, _ := GetArg(r, "id")
	node, ok := clusterTargetNode(w, r, "")
	if !ok {
		return
	}
	if !clusterGuestReadable(w, r, node, id) {
		return
	}
	list := schema.ListSnapshot{}
	var err error
	if node.Name == schema.LocalNodeName {
		list, err = localInstanceSnapshots(id)
	} else {
		err = nodeGetJSON(node, "/api/v1/node/instances/"+url.PathEscape(id)+"/snapshots", &list)
	}
	if err != nil {
		writeDetailError(w, err)
		return
	}
	ResponseJson(w, list)
}

// InstanceUsage returns the newest usage sample of one guest.
func (Cluster) InstanceUsage(w http.ResponseWriter, r *http.Request) {
	if !clusterAccessAllowed(w, r) {
		return
	}
	id, _ := GetArg(r, "id")
	node, ok := clusterTargetNode(w, r, "")
	if !ok {
		return
	}
	if !clusterGuestReadable(w, r, node, id) {
		return
	}
	list := guestUsageList{}
	var err error
	if node.Name == schema.LocalNodeName {
		list, err = localInstanceUsage(id)
	} else {
		err = nodeGetJSON(node, "/api/v1/node/instances/"+url.PathEscape(id)+"/usage", &list)
	}
	if err != nil {
		writeDetailError(w, err)
		return
	}
	ResponseJson(w, list)
}

// InstanceSSH returns the SSH access bundle of one guest, including the
// node-local target that the manager's WebSSH proxy tunnels to.
func (Cluster) InstanceSSH(w http.ResponseWriter, r *http.Request) {
	if !clusterAccessAllowed(w, r) {
		return
	}
	id, _ := GetArg(r, "id")
	node, ok := clusterTargetNode(w, r, "")
	if !ok {
		return
	}
	if !clusterGuestReadable(w, r, node, id) {
		return
	}
	info := sshInfo{}
	var err error
	if node.Name == schema.LocalNodeName {
		info, err = localInstanceSSH(id)
	} else {
		err = nodeGetJSON(node, "/api/v1/node/instances/"+url.PathEscape(id)+"/ssh", &info)
	}
	if err != nil {
		writeDetailError(w, err)
		return
	}
	ResponseJson(w, info)
}

// DatastoreVolumes lists one datastore's volumes.
func (Cluster) DatastoreVolumes(w http.ResponseWriter, r *http.Request) {
	if !clusterAccessAllowed(w, r) {
		return
	}
	name, _ := GetArg(r, "name")
	node, ok := clusterTargetNode(w, r, "")
	if !ok {
		return
	}
	directory := strings.TrimSpace(r.URL.Query().Get("directory"))
	list := schema.Volumes{}
	var err error
	if node.Name == schema.LocalNodeName {
		list, err = localDatastoreVolumesAt(name, directory)
	} else {
		query := ""
		if directory != "" {
			query = "?directory=" + url.QueryEscape(directory)
		}
		err = nodeGetJSON(node, "/api/v1/node/datastores/"+url.PathEscape(name)+"/volumes"+query, &list)
	}
	if err != nil {
		writeDetailError(w, err)
		return
	}
	ResponseJson(w, list)
}

// DatastoreStats returns current usage and the trend for the requested range
// (?range=1h|6h|24h, default 1h).
func (Cluster) DatastoreStats(w http.ResponseWriter, r *http.Request) {
	if !clusterAccessAllowed(w, r) {
		return
	}
	name, _ := GetArg(r, "name")
	node, ok := clusterTargetNode(w, r, "")
	if !ok {
		return
	}
	rangeValue := strings.TrimSpace(r.URL.Query().Get("range"))
	window, err := parseStatsWindow(rangeValue)
	if err != nil {
		ErrorJson(w, http.StatusUnprocessableEntity, "invalid_range", err.Error())
		return
	}
	stats := dataStoreStats{}
	if node.Name == schema.LocalNodeName {
		stats, err = localDatastoreStats(name, window)
	} else {
		path := "/api/v1/node/datastores/" + url.PathEscape(name) + "/stats"
		if rangeValue != "" {
			path += "?range=" + url.QueryEscape(rangeValue)
		}
		err = nodeGetJSON(node, path, &stats)
	}
	if err != nil {
		writeDetailError(w, err)
		return
	}
	ResponseJson(w, stats)
}

// NetworkPorts lists the guest interfaces attached to one network.
func (Cluster) NetworkPorts(w http.ResponseWriter, r *http.Request) {
	if !clusterAccessAllowed(w, r) {
		return
	}
	name, _ := GetArg(r, "name")
	node, ok := clusterTargetNode(w, r, "")
	if !ok {
		return
	}
	list := schema.ListInterface{}
	var err error
	if node.Name == schema.LocalNodeName {
		list, err = localNetworkPorts(name)
	} else {
		err = nodeGetJSON(node, "/api/v1/node/networks/"+url.PathEscape(name)+"/ports", &list)
	}
	if err != nil {
		writeDetailError(w, err)
		return
	}
	ResponseJson(w, list)
}

// NetworkLeases lists the DHCP leases of one network.
func (Cluster) NetworkLeases(w http.ResponseWriter, r *http.Request) {
	if !clusterAccessAllowed(w, r) {
		return
	}
	name, _ := GetArg(r, "name")
	node, ok := clusterTargetNode(w, r, "")
	if !ok {
		return
	}
	list := schema.ListDHCPLease{}
	var err error
	if node.Name == schema.LocalNodeName {
		list, err = localNetworkLeases(name)
	} else {
		err = nodeGetJSON(node, "/api/v1/node/networks/"+url.PathEscape(name)+"/leases", &list)
	}
	if err != nil {
		writeDetailError(w, err)
		return
	}
	ResponseJson(w, list)
}

// NetworkStats returns port/lease counts and the bridge traffic trend for the
// requested range (?range=1h|6h|24h, default 1h).
func (Cluster) NetworkStats(w http.ResponseWriter, r *http.Request) {
	if !clusterAccessAllowed(w, r) {
		return
	}
	name, _ := GetArg(r, "name")
	node, ok := clusterTargetNode(w, r, "")
	if !ok {
		return
	}
	rangeValue := strings.TrimSpace(r.URL.Query().Get("range"))
	window, err := parseStatsWindow(rangeValue)
	if err != nil {
		ErrorJson(w, http.StatusUnprocessableEntity, "invalid_range", err.Error())
		return
	}
	stats := networkStats{}
	if node.Name == schema.LocalNodeName {
		stats, err = localNetworkStats(name, window)
	} else {
		path := "/api/v1/node/networks/" + url.PathEscape(name) + "/stats"
		if rangeValue != "" {
			path += "?range=" + url.QueryEscape(rangeValue)
		}
		err = nodeGetJSON(node, path, &stats)
	}
	if err != nil {
		writeDetailError(w, err)
		return
	}
	ResponseJson(w, stats)
}
