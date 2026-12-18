package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
)

var errClusterNetworkInUse = errors.New("VXLAN network is used by an environment")

func clusterNetworkStore() *service.ClusterNetworks {
	if service.SERVICE.ClusterNetworks == nil {
		service.SERVICE.ClusterNetworks = &service.ClusterNetworks{
			Items: make(map[string]*schema.ClusterNetworkRecord),
		}
	}
	return service.SERVICE.ClusterNetworks
}

// clusterNodeVXLANAddress prefers the vxlan-under label (vxlan-ip remains a
// legacy alias), and falls back to the node's management address (the node URL
// hostname) when no VXLAN underlay address is configured.
func clusterNodeVXLANAddress(node schema.ClusterNode) (string, error) {
	local := ""
	for _, key := range []string{"vxlan-under", "vxlan-ip"} {
		if value := strings.TrimSpace(node.Labels[key]); value != "" {
			local = value
			break
		}
	}
	if local == "" {
		if parsed, err := url.Parse(node.URL); err == nil {
			local = parsed.Hostname()
		}
	}
	if !schema.UnderlayIPv4(local) {
		return "", fmt.Errorf("node %q needs a unique IPv4 address in its vxlan-under label or management URL", node.Name)
	}
	return local, nil
}

func clusterNetworkPeers(remotes []string, local string) []string {
	peers := make([]string, 0, len(remotes))
	for _, remote := range remotes {
		if remote != local {
			peers = append(peers, remote)
		}
	}
	return peers
}

func clusterNetworkView(record schema.ClusterNetworkRecord) schema.ClusterNetwork {
	prefix, _ := netip.ParsePrefix(record.Prefix)
	owner := clusterResourceOwner(clusterResourceNetwork, schema.ClusterManagerNode, record.Name, record.Owner)
	public := clusterResourcePublic(clusterResourceNetwork, schema.ClusterManagerNode, record.Name, record.Public)
	network := schema.Network{
		Name:    record.Name,
		Bridge:  fmt.Sprintf("vr-%d", record.VNI),
		State:   "active",
		Auto:    true,
		Address: record.Prefix,
		Prefix:  strconv.Itoa(prefix.Bits()),
		Mode:    "vxlan",
		Type:    record.Provider,
		Owner:   owner,
		Public:  public,
	}
	return schema.ClusterNetwork{
		Node:     schema.ClusterManagerNode,
		Owner:    owner,
		Public:   public,
		Network:  network,
		Managed:  true,
		Provider: record.Provider,
		DHCP:     record.DHCP,
		VNI:      record.VNI,
		MTU:      record.MTU,
		Subnet:   record.Prefix,
		Remotes:  append([]string(nil), record.Remotes...),
		Segments: append([]schema.EnvironmentSegment(nil), record.Segments...),
	}
}

func clusterNetworkEnvironment(record schema.ClusterNetworkRecord) schema.EnvironmentNetwork {
	return schema.EnvironmentNetwork{
		Name:     record.Name,
		Owner:    normalizeResourceOwner(record.Owner),
		Provider: record.Provider,
		DHCP:     record.DHCP,
		Prefix:   record.Prefix,
		MTU:      record.MTU,
		VNI:      record.VNI,
		Remotes:  append([]string(nil), record.Remotes...),
		Segments: append([]schema.EnvironmentSegment(nil), record.Segments...),
	}
}

func clusterNetworkSegment(record schema.ClusterNetworkRecord, index int) schema.TopologySegment {
	segment := record.Segments[index]
	peers := clusterNetworkPeers(record.Remotes, segment.Local)
	local := segment.Local
	if len(peers) == 0 {
		local = ""
	}
	return schema.TopologySegment{
		ID:     record.ID,
		VNI:    record.VNI,
		Prefix: record.Prefix,
		MTU:    record.MTU,
		Local:  local,
		Peers:  peers,
	}
}

func newClusterNetworkID() (string, error) {
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return "cn-" + hex.EncodeToString(raw[:]), nil
}

// allocateClusterVXLANVNI reserves a VNI against both manager-owned VXLAN
// networks and the legacy environment-created networks.
func allocateClusterVXLANVNI(requested int) (int, error) {
	used := make(map[int]bool)
	for _, record := range clusterEnvironmentStore().List("") {
		for _, network := range record.Networks {
			used[network.VNI] = true
		}
	}
	for _, record := range clusterNetworkStore().List() {
		used[record.VNI] = true
	}
	if requested != 0 {
		if !schema.ValidEnvironmentVNI(requested) {
			return 0, fmt.Errorf("VNI must be in %d–%d or 0 for automatic allocation", schema.MinEnvironmentVNI, schema.MaxEnvironmentVNI)
		}
		if used[requested] {
			return 0, service.ErrVNIConflict
		}
		return requested, nil
	}
	for vni := schema.MinEnvironmentVNI; vni <= schema.MaxEnvironmentVNI; vni++ {
		if !used[vni] {
			return vni, nil
		}
	}
	return 0, service.ErrClusterNetworkVNIExhausted
}

func normalizeClusterNetworkNodes(values []string) ([]string, error) {
	out := make([]string, 0, len(values))
	seen := make(map[string]bool)
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if seen[value] {
			return nil, fmt.Errorf("node %q is listed more than once", value)
		}
		seen[value] = true
		out = append(out, value)
	}
	return out, nil
}

func normalizeClusterNetworkRemotes(values []string) ([]string, error) {
	out := make([]string, 0, len(values))
	seen := make(map[string]bool)
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if !schema.UnderlayIPv4(value) {
			return nil, fmt.Errorf("remote %q is not a valid IPv4 address", value)
		}
		if seen[value] {
			return nil, fmt.Errorf("remote %q is listed more than once", value)
		}
		seen[value] = true
		out = append(out, value)
	}
	return out, nil
}

func createClusterVXLANNetwork(w http.ResponseWriter, body schema.ClusterNetworkCreate, user schema.User) {
	if body.DHCP == nil || *body.DHCP {
		ErrorJson(w, http.StatusUnprocessableEntity, "invalid_topology",
			"VXLAN networks do not provide DHCP; declare \"dhcp\": false and use static IP allocation")
		return
	}
	name := strings.TrimSpace(body.Network.Name)
	if !service.ValidCatalogName(name) {
		ErrorJson(w, http.StatusUnprocessableEntity, "invalid_name", "a valid network name is required")
		return
	}
	if _, exists := clusterNetworkStore().Get(name); exists {
		ErrorJson(w, http.StatusConflict, "already_exists", "VXLAN network "+name+" already exists")
		return
	}
	nodes, err := normalizeClusterNetworkNodes(body.Nodes)
	if err != nil {
		ErrorJson(w, http.StatusUnprocessableEntity, "invalid_topology", err.Error())
		return
	}
	if len(nodes) == 0 {
		ErrorJson(w, http.StatusUnprocessableEntity, "invalid_topology", "at least one node is required")
		return
	}
	registered := make(map[string]schema.ClusterNode, len(nodes))
	locals := make(map[string]string, len(nodes))
	localSeen := make(map[string]bool)
	for _, nodeName := range nodes {
		node, status, code, err := validateClusterEnvironmentNode(nodeName)
		if err != nil {
			ErrorJson(w, status, code, err.Error())
			return
		}
		local, err := clusterNodeVXLANAddress(node)
		if err != nil {
			ErrorJson(w, http.StatusUnprocessableEntity, "invalid_topology", err.Error())
			return
		}
		if localSeen[local] {
			ErrorJson(w, http.StatusUnprocessableEntity, "invalid_topology",
				fmt.Sprintf("node %q reuses VXLAN underlay %s", nodeName, local))
			return
		}
		localSeen[local] = true
		registered[nodeName] = node
		locals[nodeName] = local
	}
	extras, err := normalizeClusterNetworkRemotes(body.Remotes)
	if err != nil {
		ErrorJson(w, http.StatusUnprocessableEntity, "invalid_topology", err.Error())
		return
	}
	// Selected nodes must be mutual remotes even when the request only lists
	// extra peers. The effective remote list is persisted explicitly, so no
	// peer is discovered by VXLAN learning.
	remotes := append([]string(nil), extras...)
	for _, nodeName := range nodes {
		local := locals[nodeName]
		if !slices.Contains(remotes, local) {
			remotes = append(remotes, local)
		}
	}
	prefix := strings.TrimSpace(body.Subnet)
	if prefix == "" {
		prefix = "10.77.0.0/24"
	}
	mtu := body.MTU
	if mtu == 0 {
		mtu = 1450
	}
	if _, err := schema.EnvironmentPrefix(prefix, mtu); err != nil {
		ErrorJson(w, http.StatusUnprocessableEntity, "invalid_topology", err.Error())
		return
	}
	vni, err := allocateClusterVXLANVNI(body.VNI)
	if err != nil {
		code := "vni_exhausted"
		if errors.Is(err, service.ErrVNIConflict) {
			code = "vni_conflict"
		} else if !errors.Is(err, service.ErrClusterNetworkVNIExhausted) {
			ErrorJson(w, http.StatusUnprocessableEntity, "invalid_topology", err.Error())
			return
		}
		ErrorJson(w, http.StatusConflict, code, err.Error())
		return
	}
	id, err := newClusterNetworkID()
	if err != nil {
		ErrorJson(w, http.StatusInternalServerError, "network_create_failed", err.Error())
		return
	}
	now := time.Now().Format(time.RFC3339)
	owner := strings.TrimSpace(body.Network.Owner)
	if owner == "" {
		owner = user.Name
	}
	record := schema.ClusterNetworkRecord{
		Name: name, Owner: owner, ID: id, Provider: "vxlan-mesh", DHCP: false, VNI: vni, Prefix: prefix, MTU: mtu,
		Remotes: append([]string(nil), remotes...), ExtraRemotes: append([]string(nil), extras...),
		State: "creating", Allocations: make(map[string]string), CreatedAt: now, UpdatedAt: now,
	}
	for _, nodeName := range nodes {
		record.Segments = append(record.Segments, schema.EnvironmentSegment{
			Node: nodeName, Local: locals[nodeName], State: "pending",
		})
	}
	if err := clusterNetworkStore().Add(record); err != nil {
		if errors.Is(err, os.ErrExist) {
			ErrorJson(w, http.StatusConflict, "already_exists", "VXLAN network "+name+" already exists")
			return
		}
		if errors.Is(err, service.ErrVNIConflict) || errors.Is(err, service.ErrClusterNetworkVNIExhausted) {
			ErrorJson(w, http.StatusConflict, "vni_conflict", err.Error())
			return
		}
		ErrorJson(w, http.StatusInternalServerError, "network_create_failed", err.Error())
		return
	}
	for index := range record.Segments {
		segment := record.Segments[index]
		_ = clusterNetworkStore().Update(name, func(rec *schema.ClusterNetworkRecord) {
			rec.Segments[index].State = "creating"
			rec.Segments[index].Error = ""
		})
		spec := clusterNetworkSegment(record, index)
		var result schema.TopologySegment
		node := registered[segment.Node]
		err := nodeRequestJSONContext(context.Background(), node, http.MethodPost, segmentsPath,
			spec, &result, time.Minute)
		if err == nil && (result.ID != spec.ID || result.VNI != spec.VNI) {
			err = errors.New("segment acknowledgement does not match allocation")
		}
		if err != nil {
			state := "unknown"
			if status := asProbeError(err).status; status >= 400 && status < 500 {
				state = "failed"
			}
			_ = clusterNetworkStore().Update(name, func(rec *schema.ClusterNetworkRecord) {
				rec.Segments[index].State = state
				rec.Segments[index].Error = err.Error()
			})
			current, _ := clusterNetworkStore().Get(name)
			if cleanupErr := removeClusterNetworkSegments(current); cleanupErr != nil {
				_ = clusterNetworkStore().Update(name, func(rec *schema.ClusterNetworkRecord) {
					rec.State, rec.Error = "partial", cleanupErr.Error()
				})
				ErrorJson(w, http.StatusInternalServerError, "cleanup_failed",
					fmt.Sprintf("create VXLAN network: %v; cleanup: %v", err, cleanupErr))
				return
			}
			_, _ = clusterNetworkStore().Del(name)
			ErrorJson(w, http.StatusBadGateway, "segment_failed", err.Error())
			return
		}
		if err := clusterNetworkStore().Update(name, func(rec *schema.ClusterNetworkRecord) {
			rec.Segments[index].State = "ready"
			rec.Segments[index].Error = ""
		}); err != nil {
			ErrorJson(w, http.StatusInternalServerError, "network_create_failed", err.Error())
			return
		}
	}
	if err := clusterNetworkStore().Update(name, func(rec *schema.ClusterNetworkRecord) {
		rec.State, rec.Error = "ready", ""
	}); err != nil {
		ErrorJson(w, http.StatusInternalServerError, "network_create_failed", err.Error())
		return
	}
	created, _ := clusterNetworkStore().Get(name)
	setClusterResourceOwner(clusterResourceNetwork, schema.ClusterManagerNode, name, name, created.Owner, user.Name)
	w.WriteHeader(http.StatusCreated)
	ResponseJson(w, clusterNetworkView(created))
}

func removeClusterNetworkSegments(record schema.ClusterNetworkRecord) error {
	var failures []error
	for index, segment := range record.Segments {
		switch segment.State {
		case "pending", "failed", "deleted":
			continue
		}
		node, ok := service.SERVICE.Cluster.Get(segment.Node)
		var err error
		if !ok {
			err = fmt.Errorf("node %q is not registered", segment.Node)
		} else {
			path := fmt.Sprintf("%s/%d?id=%s", segmentsPath, record.VNI, url.QueryEscape(record.ID))
			err = nodeRequestJSONContext(context.Background(), node, http.MethodDelete, path, nil, nil, time.Minute)
		}
		if err != nil {
			_ = clusterNetworkStore().Update(record.Name, func(rec *schema.ClusterNetworkRecord) {
				rec.Segments[index].State = "unknown"
				rec.Segments[index].Error = err.Error()
			})
			failures = append(failures, fmt.Errorf("remove segment on %s: %w", segment.Node, err))
			continue
		}
		if err := clusterNetworkStore().Update(record.Name, func(rec *schema.ClusterNetworkRecord) {
			rec.Segments[index].State = "deleted"
			rec.Segments[index].Error = ""
		}); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

func clusterNetworkTemplateReference(record schema.ClusterNetworkRecord) (string, bool) {
	for _, node := range service.SERVICE.Cluster.List() {
		if node.Disabled || node.Status.State == schema.NodeStateQuarantined ||
			node.Status.State == schema.NodeStateUnreachable {
			continue
		}
		var list schema.ListTemplate
		if err := nodeGetJSON(node, "/api/v1/node/templates", &list); err != nil {
			continue
		}
		for _, template := range list.Items {
			for _, nic := range template.Interfaces {
				if strings.TrimSpace(nic.Source) == record.Bridge() {
					return node.Name + "/" + template.Name, true
				}
			}
		}
	}
	return "", false
}

func deleteClusterVXLANNetwork(name string) error {
	record, ok := clusterNetworkStore().Get(name)
	if !ok {
		return os.ErrNotExist
	}
	for _, environment := range clusterEnvironmentStore().List("") {
		if environment.SharedNetwork == name {
			return fmt.Errorf("%w: %s", errClusterNetworkInUse, environment.Name)
		}
	}
	if reference, used := clusterNetworkTemplateReference(record); used {
		return fmt.Errorf("%w: template %s", errClusterNetworkInUse, reference)
	}
	if err := removeClusterNetworkSegments(record); err != nil {
		_ = clusterNetworkStore().Update(name, func(rec *schema.ClusterNetworkRecord) {
			rec.State, rec.Error = "partial", err.Error()
		})
		return err
	}
	_, err := clusterNetworkStore().Del(name)
	return err
}

// resolveTemplateVXLANNetwork inspects the node-local templates of all members
// and returns the single manager-owned VXLAN network they select. Templates are
// authoritative for the network: members inherit it rather than declaring an
// ad-hoc network in the environment request.
func resolveTemplateVXLANNetwork(members []schema.ClusterEnvironmentMember) (string, error) {
	if len(clusterNetworkStore().List()) == 0 {
		return "", nil
	}
	templatesByNode := make(map[string]map[string]schema.Template)
	selected := make(map[string]bool)
	for _, member := range members {
		if strings.TrimSpace(member.Template) == "" {
			continue
		}
		nodeName := strings.TrimSpace(member.Node)
		templates, cached := templatesByNode[nodeName]
		if !cached {
			node, ok := service.SERVICE.Cluster.Get(nodeName)
			if !ok {
				return "", fmt.Errorf("node %q is no longer registered", nodeName)
			}
			var list schema.ListTemplate
			if err := nodeGetJSON(node, "/api/v1/node/templates", &list); err != nil {
				return "", fmt.Errorf("read templates on node %s: %w", nodeName, err)
			}
			templates = make(map[string]schema.Template, len(list.Items))
			for _, template := range list.Items {
				templates[template.Name] = template
			}
			templatesByNode[nodeName] = templates
		}
		template, ok := templates[member.Template]
		if !ok {
			return "", fmt.Errorf("template %q was not found on node %q", member.Template, nodeName)
		}
		for _, nic := range template.Interfaces {
			source := strings.TrimSpace(nic.Source)
			for _, record := range clusterNetworkStore().List() {
				if record.State != "ready" || source == "" || source != record.Bridge() {
					continue
				}
				selected[record.Name] = true
			}
		}
	}
	if len(selected) == 0 {
		return "", nil
	}
	if len(selected) > 1 {
		return "", errors.New("all member templates must select the same VXLAN network")
	}
	for name := range selected {
		return name, nil
	}
	return "", nil
}

func allocateClusterEnvironmentIPs(environment, network string, members []schema.ClusterEnvironmentMember) error {
	for index := range members {
		key := environment + "/" + members[index].Name
		ip, err := clusterNetworkStore().AllocateIP(network, key)
		if err != nil {
			_ = clusterNetworkStore().ReleaseEnv(network, environment)
			return err
		}
		members[index].IP = ip
		members[index].Networks = []string{network}
	}
	return nil
}

func releaseClusterEnvironmentIPs(record schema.ClusterEnvironmentRecord) error {
	if record.SharedNetwork == "" {
		return nil
	}
	err := clusterNetworkStore().ReleaseEnv(record.SharedNetwork, record.Name)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// clusterEnvironmentSegmentID is the allocation ID every node attachment and
// cleanup must verify. Environment-private networks use the ct- task while a
// shared manager network keeps its own cn- allocation.
func clusterEnvironmentSegmentID(record schema.ClusterEnvironmentRecord) (string, error) {
	if record.SharedNetwork != "" {
		network, ok := clusterNetworkStore().Get(record.SharedNetwork)
		if !ok {
			return "", fmt.Errorf("shared VXLAN network %q no longer exists", record.SharedNetwork)
		}
		return network.ID, nil
	}
	return record.TaskID, nil
}

func clusterEnvironmentAttachment(record schema.ClusterEnvironmentRecord, taskID string,
	member schema.ClusterEnvironmentMember) (*schema.EnvironmentAttachment, error) {
	if record.SharedNetwork != "" {
		network, ok := clusterNetworkStore().Get(record.SharedNetwork)
		if !ok {
			return nil, fmt.Errorf("shared VXLAN network %q no longer exists", record.SharedNetwork)
		}
		if strings.TrimSpace(member.IP) == "" {
			return nil, fmt.Errorf("member %q has no allocated private address", member.Name)
		}
		return &schema.EnvironmentAttachment{ID: network.ID, VNI: network.VNI, IP: member.IP}, nil
	}
	if len(record.Networks) > 0 {
		return &schema.EnvironmentAttachment{ID: taskID, VNI: record.Networks[0].VNI, IP: member.IP}, nil
	}
	return nil, nil
}

// UpdateNetwork edits the member nodes (and optional extra remotes) of a
// manager-owned VXLAN network.
func (Cluster) UpdateNetwork(w http.ResponseWriter, r *http.Request) {
	if _, ok := authorizeCluster(w, r, service.ScopeNetworkRW); !ok {
		return
	}
	name, _ := GetArg(r, "name")
	record, exists := clusterNetworkStore().Get(name)
	if !exists {
		ErrorJson(w, http.StatusNotFound, "not_found", "VXLAN network not found")
		return
	}
	if _, ok := clusterResourceAllowed(w, r, clusterResourceNetwork, schema.ClusterManagerNode, name, record.Owner); !ok {
		return
	}
	body := schema.ClusterNetworkUpdate{}
	if err := GetData(r, &body); err != nil {
		ErrorJson(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	view, status, code, err := updateClusterVXLANNetwork(name, body)
	if err != nil {
		ErrorJson(w, status, code, err.Error())
		return
	}
	ResponseJson(w, view)
}

func clusterNetworkSegmentIndex(segments []schema.EnvironmentSegment, node string) int {
	for i := range segments {
		if segments[i].Node == node {
			return i
		}
	}
	return -1
}

func clusterNetworkTemplateReferenceOnNode(record schema.ClusterNetworkRecord, nodeName string) (string, bool) {
	node, ok := service.SERVICE.Cluster.Get(nodeName)
	if !ok {
		return "", false
	}
	var list schema.ListTemplate
	if err := nodeGetJSON(node, "/api/v1/node/templates", &list); err != nil {
		return "", false
	}
	for _, template := range list.Items {
		for _, nic := range template.Interfaces {
			if strings.TrimSpace(nic.Source) == record.Bridge() {
				return nodeName + "/" + template.Name, true
			}
		}
	}
	return "", false
}

// updateClusterVXLANNetwork edits the participating nodes (and optional extra
// remotes). Existing nodes get their explicit peer FDB list updated through the
// node PUT segment endpoint; added nodes get a new segment and removed nodes
// have their segment reclaimed. Every step is persisted so a partial failure is
// visible and can be retried with the same edit request.
func updateClusterVXLANNetwork(name string, body schema.ClusterNetworkUpdate) (schema.ClusterNetwork, int, string, error) {
	store := clusterNetworkStore()
	record, ok := store.Get(name)
	if !ok {
		return schema.ClusterNetwork{}, http.StatusNotFound, "not_found", errors.New("VXLAN network not found")
	}
	if record.State == "creating" {
		return schema.ClusterNetwork{}, http.StatusConflict, "network_busy", errors.New("VXLAN network is still being created")
	}
	nodes, err := normalizeClusterNetworkNodes(body.Nodes)
	if err != nil {
		return schema.ClusterNetwork{}, http.StatusUnprocessableEntity, "invalid_topology", err
	}
	if len(nodes) == 0 {
		return schema.ClusterNetwork{}, http.StatusUnprocessableEntity, "invalid_topology", errors.New("at least one node is required")
	}
	oldByNode := make(map[string]schema.EnvironmentSegment, len(record.Segments))
	for _, segment := range record.Segments {
		oldByNode[segment.Node] = segment
	}
	newSet := make(map[string]bool, len(nodes))
	for _, nodeName := range nodes {
		if newSet[nodeName] {
			return schema.ClusterNetwork{}, http.StatusUnprocessableEntity, "invalid_topology",
				fmt.Errorf("node %q is listed more than once", nodeName)
		}
		newSet[nodeName] = true
	}
	locals := make(map[string]string, len(nodes))
	seenLocal := make(map[string]bool, len(nodes))
	for _, nodeName := range nodes {
		node, ok := service.SERVICE.Cluster.Get(nodeName)
		if !ok {
			return schema.ClusterNetwork{}, http.StatusNotFound, "node_not_found", fmt.Errorf("node %q not found", nodeName)
		}
		if _, existed := oldByNode[nodeName]; !existed {
			if _, status, code, err := validateClusterEnvironmentNode(nodeName); err != nil {
				return schema.ClusterNetwork{}, status, code, err
			}
		}
		local, err := clusterNodeVXLANAddress(node)
		if err != nil {
			return schema.ClusterNetwork{}, http.StatusUnprocessableEntity, "invalid_topology", err
		}
		if seenLocal[local] {
			return schema.ClusterNetwork{}, http.StatusUnprocessableEntity, "invalid_topology",
				fmt.Errorf("node %q reuses VXLAN underlay %s", nodeName, local)
		}
		seenLocal[local] = true
		locals[nodeName] = local
	}
	extras := append([]string(nil), record.ExtraRemotes...)
	if body.Remotes != nil {
		extras, err = normalizeClusterNetworkRemotes(body.Remotes)
		if err != nil {
			return schema.ClusterNetwork{}, http.StatusUnprocessableEntity, "invalid_topology", err
		}
	}
	remotes := append([]string(nil), extras...)
	for _, nodeName := range nodes {
		local := locals[nodeName]
		if !slices.Contains(remotes, local) {
			remotes = append(remotes, local)
		}
	}
	// Environments and templates on a removed node keep the network in use.
	for _, environment := range clusterEnvironmentStore().List("") {
		if environment.SharedNetwork != name {
			continue
		}
		for _, member := range environment.Members {
			if member.Node != "" && !newSet[member.Node] {
				return schema.ClusterNetwork{}, http.StatusConflict, "network_in_use",
					fmt.Errorf("%w: environment %s on node %s", errClusterNetworkInUse, environment.Name, member.Node)
			}
		}
	}
	for _, segment := range record.Segments {
		if newSet[segment.Node] {
			continue
		}
		if reference, used := clusterNetworkTemplateReferenceOnNode(record, segment.Node); used {
			return schema.ClusterNetwork{}, http.StatusConflict, "network_in_use",
				fmt.Errorf("%w: template %s", errClusterNetworkInUse, reference)
		}
	}
	currentSegments := append([]schema.EnvironmentSegment(nil), record.Segments...)
	for _, nodeName := range nodes {
		if _, existed := oldByNode[nodeName]; existed {
			continue
		}
		currentSegments = append(currentSegments, schema.EnvironmentSegment{
			Node: nodeName, Local: locals[nodeName], State: "pending",
		})
	}
	if err := store.Update(name, func(rec *schema.ClusterNetworkRecord) {
		rec.Segments = currentSegments
		rec.Remotes = append([]string(nil), remotes...)
		rec.ExtraRemotes = append([]string(nil), extras...)
		rec.State, rec.Error = "updating", ""
	}); err != nil {
		return schema.ClusterNetwork{}, http.StatusInternalServerError, "network_update_failed", err
	}
	setSegment := func(nodeName, state, message string) {
		_ = store.Update(name, func(rec *schema.ClusterNetworkRecord) {
			if index := clusterNetworkSegmentIndex(rec.Segments, nodeName); index >= 0 {
				rec.Segments[index].State, rec.Segments[index].Error = state, message
			}
		})
	}
	fail := func(status int, code string, cause error) (schema.ClusterNetwork, int, string, error) {
		_ = store.Update(name, func(rec *schema.ClusterNetworkRecord) {
			rec.State, rec.Error = "partial", cause.Error()
		})
		return schema.ClusterNetwork{}, status, code, cause
	}
	// 1. Add newly selected nodes.
	for _, nodeName := range nodes {
		if _, existed := oldByNode[nodeName]; existed {
			continue
		}
		setSegment(nodeName, "creating", "")
		current, _ := store.Get(name)
		index := clusterNetworkSegmentIndex(current.Segments, nodeName)
		spec := clusterNetworkSegment(current, index)
		node, _ := service.SERVICE.Cluster.Get(nodeName)
		var result schema.TopologySegment
		err := nodeRequestJSONContext(context.Background(), node, http.MethodPost, segmentsPath,
			spec, &result, time.Minute)
		if err == nil && (result.ID != spec.ID || result.VNI != spec.VNI) {
			err = errors.New("segment acknowledgement does not match allocation")
		}
		if err != nil {
			state := "unknown"
			if status := asProbeError(err).status; status >= 400 && status < 500 {
				state = "failed"
			}
			setSegment(nodeName, state, err.Error())
			cleanupPath := fmt.Sprintf("%s/%d?id=%s", segmentsPath, spec.VNI, url.QueryEscape(spec.ID))
			if cleanupErr := nodeRequestJSONContext(context.Background(), node, http.MethodDelete,
				cleanupPath, nil, nil, time.Minute); cleanupErr == nil {
				_ = store.Update(name, func(rec *schema.ClusterNetworkRecord) {
					filtered := make([]schema.EnvironmentSegment, 0, len(rec.Segments))
					for _, segment := range rec.Segments {
						if segment.Node != nodeName {
							filtered = append(filtered, segment)
						}
					}
					rec.Segments = filtered
				})
			}
			return fail(http.StatusBadGateway, "segment_failed", fmt.Errorf("add segment on %s: %w", nodeName, err))
		}
		setSegment(nodeName, "ready", "")
	}
	// 2. Reconcile explicit peer lists on every selected node.
	for _, nodeName := range nodes {
		current, _ := store.Get(name)
		index := clusterNetworkSegmentIndex(current.Segments, nodeName)
		if index < 0 {
			return fail(http.StatusInternalServerError, "network_update_failed",
				fmt.Errorf("segment for %s is missing from the network record", nodeName))
		}
		spec := clusterNetworkSegment(current, index)
		node, _ := service.SERVICE.Cluster.Get(nodeName)
		path := fmt.Sprintf("%s/%d", segmentsPath, spec.VNI)
		if err := nodeRequestJSONContext(context.Background(), node, http.MethodPut, path,
			spec, nil, time.Minute); err != nil {
			setSegment(nodeName, "unknown", err.Error())
			return fail(http.StatusBadGateway, "segment_failed", fmt.Errorf("update segment on %s: %w", nodeName, err))
		}
		setSegment(nodeName, "ready", "")
	}
	// 3. Remove segments of unselected nodes.
	for _, segment := range record.Segments {
		if newSet[segment.Node] {
			continue
		}
		node, ok := service.SERVICE.Cluster.Get(segment.Node)
		if !ok {
			setSegment(segment.Node, "unknown", "node is not registered")
			return fail(http.StatusConflict, "node_not_found",
				fmt.Errorf("node %q is not registered; remove it explicitly from the network", segment.Node))
		}
		path := fmt.Sprintf("%s/%d?id=%s", segmentsPath, record.VNI, url.QueryEscape(record.ID))
		if err := nodeRequestJSONContext(context.Background(), node, http.MethodDelete,
			path, nil, nil, time.Minute); err != nil {
			setSegment(segment.Node, "unknown", err.Error())
			return fail(http.StatusBadGateway, "segment_failed", fmt.Errorf("remove segment on %s: %w", segment.Node, err))
		}
		_ = store.Update(name, func(rec *schema.ClusterNetworkRecord) {
			filtered := make([]schema.EnvironmentSegment, 0, len(rec.Segments))
			for _, item := range rec.Segments {
				if item.Node != segment.Node {
					filtered = append(filtered, item)
				}
			}
			rec.Segments = filtered
		})
	}
	current, _ := store.Get(name)
	byNode := make(map[string]schema.EnvironmentSegment, len(current.Segments))
	for _, segment := range current.Segments {
		byNode[segment.Node] = segment
	}
	final := make([]schema.EnvironmentSegment, 0, len(nodes))
	for _, nodeName := range nodes {
		segment, ok := byNode[nodeName]
		if !ok {
			return fail(http.StatusInternalServerError, "network_update_failed",
				fmt.Errorf("segment for %s is missing from the network record", nodeName))
		}
		segment.State, segment.Error = "ready", ""
		final = append(final, segment)
	}
	if err := store.Update(name, func(rec *schema.ClusterNetworkRecord) {
		rec.Segments = final
		rec.State, rec.Error = "ready", ""
	}); err != nil {
		return schema.ClusterNetwork{}, http.StatusInternalServerError, "network_update_failed", err
	}
	updated, _ := store.Get(name)
	return clusterNetworkView(updated), 0, "", nil
}
