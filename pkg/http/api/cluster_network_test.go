package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
)

func clusterNetworkFixture(t *testing.T) *service.ClusterNetworks {
	t.Helper()
	old := service.SERVICE.ClusterNetworks
	t.Cleanup(func() { service.SERVICE.ClusterNetworks = old })
	store := &service.ClusterNetworks{}
	if err := store.Load(filepath.Join(t.TempDir(), "networks.json")); err != nil {
		t.Fatal(err)
	}
	service.SERVICE.ClusterNetworks = store
	return store
}

func TestClusterVXLANNetworkCreateAndTemplateEnvironment(t *testing.T) {
	store, nodeA, nodeB, _, _, _, password := vxlanManagerFixture(t)
	networkStore := clusterNetworkFixture(t)
	router := federationRouter()
	call := func(method, target, body string) *httptest.ResponseRecorder {
		return serveAPI(router, basicRequest(method, "http://lightstar"+target, "admin", password, body))
	}
	networkBody := `{"name":"lab","mode":"vxlan","provider":"vxlan-mesh","dhcp":false,
		"nodes":["node-a","node-b"],"subnet":"10.99.0.0/24","mtu":1450}`
	w := call(http.MethodPost, "/api/v1/cluster/networks", networkBody)
	if w.Code != http.StatusCreated {
		t.Fatalf("create VXLAN network = %d %s", w.Code, w.Body.String())
	}
	var created schema.ClusterNetwork
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if !created.Managed || created.Provider != "vxlan-mesh" || created.VNI != schema.MinEnvironmentVNI ||
		created.Bridge != "vr-10000" || created.Node != schema.ClusterManagerNode ||
		len(created.Segments) != 2 || created.MTU != 1450 || created.Subnet != "10.99.0.0/24" {
		t.Fatalf("created network = %+v", created)
	}
	record, ok := networkStore.Get("lab")
	if !ok || !strings.HasPrefix(record.ID, "cn-") || record.State != "ready" ||
		len(record.Remotes) != 2 {
		t.Fatalf("stored network = %+v (found %v)", record, ok)
	}
	specA, ok := nodeA.segment(created.VNI)
	if !ok || specA.ID != record.ID || specA.Local != "192.0.2.1" ||
		len(specA.Peers) != 1 || specA.Peers[0] != "192.0.2.2" || specA.MTU != 1450 {
		t.Fatalf("node-a segment = %+v (found %v)", specA, ok)
	}
	specB, ok := nodeB.segment(created.VNI)
	if !ok || specB.ID != record.ID || specB.Local != "192.0.2.2" ||
		len(specB.Peers) != 1 || specB.Peers[0] != "192.0.2.1" {
		t.Fatalf("node-b segment = %+v (found %v)", specB, ok)
	}

	// The template list follows the node filter and includes the managed
	// VXLAN network only on nodes that participate in it.
	w = call(http.MethodGet, "/api/v1/cluster/networks?node=node-a", "")
	if w.Code != http.StatusOK {
		t.Fatalf("list networks = %d %s", w.Code, w.Body.String())
	}
	var list schema.ListClusterNetwork
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, item := range list.Items {
		if item.Name == "lab" && item.Managed && item.VNI == schema.MinEnvironmentVNI {
			found = true
		}
	}
	if !found {
		t.Fatalf("node-filtered network list = %+v", list.Items)
	}

	template := schema.Template{
		Name: "ubuntu", Image: "ubuntu-24.04",
		Interfaces: []schema.Interface{{Source: created.Bridge, Model: "virtio"}},
	}
	nodeA.setTemplate(template)
	nodeB.setTemplate(template)

	envBody := `{"name":"mesh","template":"ubuntu","project":{"url":"git@example.com:acme/app.git"},
		"members":[{"name":"client","node":"node-a"},{"name":"server","node":"node-b"}]}`
	w = call(http.MethodPost, "/api/v1/cluster/environments", envBody)
	if w.Code != http.StatusAccepted {
		t.Fatalf("create template environment = %d %s", w.Code, w.Body.String())
	}
	env := waitClusterEnvironment(t, store, "mesh", func(record schema.ClusterEnvironmentRecord) bool {
		return record.State == "ready"
	})
	if env.SharedNetwork != "lab" || len(env.Networks) != 0 {
		t.Fatalf("environment network fields = %+v", env)
	}
	if len(env.Members) != 2 || env.Members[0].IP != "10.99.0.2" ||
		env.Members[1].IP != "10.99.0.3" {
		t.Fatalf("member IPs = %+v", env.Members)
	}
	attachmentA, ok := nodeA.attachment("mesh-client")
	if !ok || attachmentA.ID != record.ID || attachmentA.VNI != record.VNI ||
		attachmentA.IP != "10.99.0.2" {
		t.Fatalf("node-a attachment = %+v (found %v)", attachmentA, ok)
	}
	attachmentB, ok := nodeB.attachment("mesh-server")
	if !ok || attachmentB.ID != record.ID || attachmentB.IP != "10.99.0.3" {
		t.Fatalf("node-b attachment = %+v (found %v)", attachmentB, ok)
	}
	if _, ok := nodeA.segment(record.VNI); !ok {
		t.Fatal("template environment created its own VXLAN segment instead of using the shared network")
	}

	w = call(http.MethodGet, "/api/v1/cluster/environments/mesh", "")
	if w.Code != http.StatusOK {
		t.Fatalf("environment detail = %d %s", w.Code, w.Body.String())
	}
	var detail schema.ClusterEnvironment
	if err := json.Unmarshal(w.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	if len(detail.Networks) != 1 || detail.Networks[0].Name != "lab" ||
		detail.Networks[0].VNI != record.VNI || len(detail.Members) != 2 {
		t.Fatalf("environment detail = %+v", detail)
	}

	// A network referenced by an environment cannot be deleted underneath it.
	w = call(http.MethodDelete, "/api/v1/cluster/networks/lab", "")
	if w.Code != http.StatusConflict || decodeError(t, w.Body.String()).Error.Code != "network_in_use" {
		t.Fatalf("delete network in use = %d %s", w.Code, w.Body.String())
	}

	// Deleting the environment removes the members and releases their IPs but
	// keeps the shared VXLAN network and its segments.
	w = call(http.MethodDelete, "/api/v1/cluster/environments/mesh", "")
	if w.Code != http.StatusOK {
		t.Fatalf("delete environment = %d %s", w.Code, w.Body.String())
	}
	if _, ok := nodeA.segment(record.VNI); !ok {
		t.Fatal("environment deletion removed the shared network segment")
	}
	current, ok := networkStore.Get("lab")
	if !ok || len(current.Allocations) != 0 {
		t.Fatalf("network allocations after environment delete = %+v (found %v)", current, ok)
	}
	// A template still selecting the network also keeps it in use.
	w = call(http.MethodDelete, "/api/v1/cluster/networks/lab", "")
	if w.Code != http.StatusConflict || decodeError(t, w.Body.String()).Error.Code != "network_in_use" {
		t.Fatalf("delete network used by template = %d %s", w.Code, w.Body.String())
	}
	nodeA.clearTemplates()
	nodeB.clearTemplates()

	w = call(http.MethodDelete, "/api/v1/cluster/networks/lab", "")
	if w.Code != http.StatusOK {
		t.Fatalf("delete VXLAN network = %d %s", w.Code, w.Body.String())
	}
	if _, ok := networkStore.Get("lab"); ok {
		t.Fatal("VXLAN network record was not removed")
	}
	if _, ok := nodeA.segment(record.VNI); ok {
		t.Fatal("node-a segment was not removed")
	}
	if _, ok := nodeB.segment(record.VNI); ok {
		t.Fatal("node-b segment was not removed")
	}

}

func TestClusterVXLANNetworkValidation(t *testing.T) {
	_, _, _, _, _, _, password := vxlanManagerFixture(t)
	clusterNetworkFixture(t)
	router := federationRouter()
	call := func(body string) *httptest.ResponseRecorder {
		return serveAPI(router, basicRequest(http.MethodPost,
			"http://lightstar/api/v1/cluster/networks", "admin", password, body))
	}
	cases := []struct {
		name string
		body string
		code string
	}{
		{"missing dhcp", `{"name":"lab","provider":"vxlan-mesh","nodes":["node-a"]}`, "invalid_topology"},
		{"dhcp true", `{"name":"lab","provider":"vxlan-mesh","dhcp":true,"nodes":["node-a"]}`, "invalid_topology"},
		{"missing nodes", `{"name":"lab","provider":"vxlan-mesh","dhcp":false,"remotes":["192.0.2.1"]}`, "invalid_topology"},
		{"bad remote", `{"name":"lab","provider":"vxlan-mesh","dhcp":false,"nodes":["node-a"],"remotes":["node-b"]}`, "invalid_topology"},
		{"bad subnet", `{"name":"lab","provider":"vxlan-mesh","dhcp":false,"nodes":["node-a"],"subnet":"10.77.0.1/24"}`, "invalid_topology"},
		{"unknown provider", `{"name":"lab","provider":"openlan","nodes":["node-a"]}`, "invalid_topology"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := call(tc.body)
			if w.Code < 400 || decodeError(t, w.Body.String()).Error.Code != tc.code {
				t.Fatalf("%s = %d %s", tc.name, w.Code, w.Body.String())
			}
		})
	}
	// Selected nodes are automatically added to the remote list, while extra
	// remotes supplied by the operator are kept.
	_, nodeA, _, _, _, _, _ := vxlanManagerFixture(t)
	networkStore := clusterNetworkFixture(t)
	router = federationRouter()
	call = func(body string) *httptest.ResponseRecorder {
		return serveAPI(router, basicRequest(http.MethodPost,
			"http://lightstar/api/v1/cluster/networks", "admin", password, body))
	}
	w := call(`{"name":"lab-auto","provider":"vxlan-mesh","dhcp":false,"nodes":["node-a","node-b"],
		"remotes":["203.0.113.9"]}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("create auto-remote network = %d %s", w.Code, w.Body.String())
	}
	var auto schema.ClusterNetwork
	if err := json.Unmarshal(w.Body.Bytes(), &auto); err != nil {
		t.Fatal(err)
	}
	record, ok := networkStore.Get("lab-auto")
	if !ok {
		t.Fatal("auto-remote network was not stored")
	}
	for _, want := range []string{"203.0.113.9", "192.0.2.1", "192.0.2.2"} {
		found := false
		for _, remote := range record.Remotes {
			if remote == want {
				found = true
			}
		}
		if !found {
			t.Fatalf("stored remotes %v missing %s", record.Remotes, want)
		}
	}
	specA, ok := nodeA.segment(auto.VNI)
	if !ok || len(specA.Peers) != 2 {
		t.Fatalf("node-a segment = %+v (found %v)", specA, ok)
	}
	// A draining node cannot participate in a new VXLAN network.
	if node, ok := service.SERVICE.Cluster.Get("node-b"); ok {
		node.Status.Drain = true
		node.Status.State = schema.NodeStateDraining
		service.SERVICE.Cluster.Lock.Lock()
		service.SERVICE.Cluster.Nodes["node-b"] = &node
		service.SERVICE.Cluster.Lock.Unlock()
	}
	w = call(`{"name":"lab-drain","provider":"vxlan-mesh","dhcp":false,"nodes":["node-b"],"remotes":["192.0.2.2"]}`)
	if w.Code != http.StatusConflict || decodeError(t, w.Body.String()).Error.Code != "node_not_placeable" {
		t.Fatalf("drain node network create = %d %s", w.Code, w.Body.String())
	}
}

func TestClusterNodeVXLANAddress(t *testing.T) {
	cases := []struct {
		name string
		node schema.ClusterNode
		want string
		ok   bool
	}{
		{name: "vxlan-under", node: schema.ClusterNode{
			Name: "node-a", URL: "https://100.100.5.254:10010",
			Labels: map[string]string{"vxlan-under": "192.0.2.10", "vxlan-ip": "192.0.2.11"},
		}, want: "192.0.2.10", ok: true},
		{name: "legacy vxlan-ip", node: schema.ClusterNode{
			Name: "node-b", URL: "https://100.100.5.250:10010",
			Labels: map[string]string{"vxlan-ip": "192.0.2.20"},
		}, want: "192.0.2.20", ok: true},
		{name: "management fallback", node: schema.ClusterNode{
			Name: "node-c", URL: "https://100.100.5.251:10010",
		}, want: "100.100.5.251", ok: true},
		{name: "hostname without label", node: schema.ClusterNode{
			Name: "node-d", URL: "https://node-d.example:10010",
		}, ok: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := clusterNodeVXLANAddress(tc.node)
			if (err == nil) != tc.ok || (tc.ok && got != tc.want) {
				t.Fatalf("clusterNodeVXLANAddress = %q, %v; want %q ok=%v", got, err, tc.want, tc.ok)
			}
		})
	}
}

func TestClusterVXLANNetworkFailureReleasesEnvironmentIPs(t *testing.T) {
	store, nodeA, nodeB, _, _, _, password := vxlanManagerFixture(t)
	networkStore := clusterNetworkFixture(t)
	router := federationRouter()
	call := func(method, target, body string) *httptest.ResponseRecorder {
		return serveAPI(router, basicRequest(method, "http://lightstar"+target, "admin", password, body))
	}
	w := call(http.MethodPost, "/api/v1/cluster/networks",
		`{"name":"lab","provider":"vxlan-mesh","dhcp":false,"nodes":["node-a","node-b"],"subnet":"10.99.0.0/24","remotes":["192.0.2.1","192.0.2.2"]}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("create network = %d %s", w.Code, w.Body.String())
	}
	network, _ := networkStore.Get("lab")
	template := schema.Template{
		Name: "ubuntu", Image: "ubuntu-24.04",
		Interfaces: []schema.Interface{{Source: network.Bridge(), Model: "virtio"}},
	}
	nodeA.setTemplate(template)
	nodeB.setTemplate(template)
	nodeB.setFailure(false, false, "mesh-server")
	w = call(http.MethodPost, "/api/v1/cluster/environments",
		`{"name":"mesh","template":"ubuntu","project":{"url":"git@example.com:acme/app.git"},
		  "members":[{"name":"client","node":"node-a"},{"name":"server","node":"node-b"}]}`)
	if w.Code != http.StatusAccepted {
		t.Fatalf("create environment = %d %s", w.Code, w.Body.String())
	}
	record := waitClusterEnvironment(t, store, "mesh", func(record schema.ClusterEnvironmentRecord) bool {
		return record.State == "failed"
	})
	if record.SharedNetwork != "lab" {
		t.Fatalf("failed environment network = %+v", record)
	}
	current, _ := networkStore.Get("lab")
	if len(current.Allocations) != 0 {
		t.Fatalf("failed environment kept IP allocations: %+v", current.Allocations)
	}
	if _, ok := nodeA.segment(network.VNI); !ok {
		t.Fatal("failed environment removed the shared segment")
	}
	w = call(http.MethodDelete, "/api/v1/cluster/environments/mesh", "")
	if w.Code != http.StatusOK {
		t.Fatalf("delete failed environment = %d %s", w.Code, w.Body.String())
	}
}

func TestClusterVXLANNetworkEditMembers(t *testing.T) {
	_, nodeA, nodeB, _, _, _, password := vxlanManagerFixture(t)
	networkStore := clusterNetworkFixture(t)
	router := federationRouter()
	call := func(method, target, body string) *httptest.ResponseRecorder {
		return serveAPI(router, basicRequest(method, "http://lightstar"+target, "admin", password, body))
	}
	w := call(http.MethodPost, "/api/v1/cluster/networks",
		`{"name":"lab","provider":"vxlan-mesh","dhcp":false,"nodes":["node-a"]}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("create single-node network = %d %s", w.Code, w.Body.String())
	}
	record, _ := networkStore.Get("lab")
	if len(record.Segments) != 1 || record.Segments[0].Node != "node-a" {
		t.Fatalf("initial segments = %+v", record.Segments)
	}
	specA, ok := nodeA.segment(record.VNI)
	if !ok || len(specA.Peers) != 0 || specA.Local != "" {
		t.Fatalf("single-node segment = %+v (found %v)", specA, ok)
	}
	// Add node-b: node-a and node-b become mutual remotes.
	w = call(http.MethodPut, "/api/v1/cluster/networks/lab", `{"nodes":["node-a","node-b"]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("start update add node = %d %s", w.Code, w.Body.String())
	}
	record, _ = networkStore.Get("lab")
	if len(record.Segments) != 2 || record.State != "ready" {
		t.Fatalf("segments after add = %+v state=%s", record.Segments, record.State)
	}
	specA, ok = nodeA.segment(record.VNI)
	if !ok || len(specA.Peers) != 1 || specA.Peers[0] != "192.0.2.2" || specA.Local != "192.0.2.1" {
		t.Fatalf("node-a after add = %+v (found %v)", specA, ok)
	}
	specB, ok := nodeB.segment(record.VNI)
	if !ok || len(specB.Peers) != 1 || specB.Peers[0] != "192.0.2.1" || specB.Local != "192.0.2.2" {
		t.Fatalf("node-b after add = %+v (found %v)", specB, ok)
	}
	// Remove node-a: node-b keeps the network as a single-node segment.
	w = call(http.MethodPut, "/api/v1/cluster/networks/lab", `{"nodes":["node-b"]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("update remove node = %d %s", w.Code, w.Body.String())
	}
	record, _ = networkStore.Get("lab")
	if len(record.Segments) != 1 || record.Segments[0].Node != "node-b" {
		t.Fatalf("segments after remove = %+v", record.Segments)
	}
	if _, ok := nodeA.segment(record.VNI); ok {
		t.Fatal("removed node-a segment was not deleted")
	}
	specB, ok = nodeB.segment(record.VNI)
	if !ok || len(specB.Peers) != 0 || specB.Local != "" {
		t.Fatalf("single-node node-b segment = %+v (found %v)", specB, ok)
	}
	if len(record.Remotes) != 1 || record.Remotes[0] != "192.0.2.2" {
		t.Fatalf("remotes after remove = %+v", record.Remotes)
	}
}
