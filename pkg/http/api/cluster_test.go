package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
	"github.com/gorilla/mux"
)

// clusterApiFixture installs a temporary registry as the shared cluster state
// and restores the previous one when the test ends.
func clusterApiFixture(t *testing.T) *service.Cluster {
	t.Helper()
	old := service.SERVICE.Cluster
	t.Cleanup(func() { service.SERVICE.Cluster = old })
	cluster := &service.Cluster{}
	if err := cluster.Load(t.TempDir()); err != nil {
		t.Fatalf("cluster load: %v", err)
	}
	service.SERVICE.Cluster = cluster
	clusterCache.reset()
	return cluster
}

// federationRouter mounts the node-side and manager-side federation handlers.
func federationRouter() *mux.Router {
	router := mux.NewRouter()
	Node{}.Router(router)
	Cluster{}.Router(router)
	return router
}

// injectNode registers a node directly in the registry. Add rejects loopback
// URLs by design, so probe and aggregation tests that target an httptest server
// must inject the URL at the registry level.
func injectNode(t *testing.T, cluster *service.Cluster, node schema.ClusterNode) schema.ClusterNode {
	t.Helper()
	if node.Token == "" {
		node.Token = "lst_remote_service_token"
	}
	cluster.Lock.Lock()
	defer cluster.Lock.Unlock()
	cluster.Nodes[node.Name] = &node
	return node
}

func writeTestJSON(t *testing.T, w http.ResponseWriter, value interface{}) {
	t.Helper()
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(value); err != nil {
		t.Errorf("encode test response: %v", err)
	}
}

// fakeNodeServer serves the read-only federation endpoints of a test node.
func fakeNodeServer(t *testing.T, identity schema.NodeIdentity, facts schema.NodeFacts, instances schema.ListInstance) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/node/identity":
			writeTestJSON(t, w, identity)
		case "/api/v1/node/facts":
			writeTestJSON(t, w, facts)
		case "/api/v1/node/instances":
			writeTestJSON(t, w, instances)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	return server
}

func serveAPI(router *mux.Router, req *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w
}

func TestNodeGetJSON(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		type seenRequest struct{ path, auth string }
		seen := make(chan seenRequest, 1)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			seen <- seenRequest{path: r.URL.Path, auth: r.Header.Get("Authorization")}
			writeTestJSON(t, w, schema.NodeIdentity{NodeID: "nid-x"})
		}))
		t.Cleanup(server.Close)

		node := schema.ClusterNode{URL: server.URL + "/", Token: "lst_probe_token"}
		var identity schema.NodeIdentity
		if err := nodeGetJSON(node, "/api/v1/node/identity", &identity); err != nil {
			t.Fatalf("nodeGetJSON: %v", err)
		}
		got := <-seen
		if identity.NodeID != "nid-x" {
			t.Fatalf("decoded identity = %+v", identity)
		}
		if got.path != "/api/v1/node/identity" {
			t.Fatalf("request path = %q", got.path)
		}
		if got.auth != "Bearer lst_probe_token" {
			t.Fatalf("authorization = %q", got.auth)
		}
	})

	cases := []struct {
		name       string
		status     int
		body       string
		wantCode   string
		wantLegacy bool
	}{
		{"unauthorized", http.StatusUnauthorized, "unauthorized", "node_auth", false},
		{"forbidden", http.StatusForbidden, "forbidden", "node_auth", false},
		{"missing", http.StatusNotFound, "not found", "capability_missing", true},
		{"unavailable", http.StatusServiceUnavailable, "later", "capability_missing", false},
		{"server error", http.StatusInternalServerError, "boom", "node_error", false},
		{"invalid json", http.StatusOK, "not json", "node_error", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(c.status)
				_, _ = w.Write([]byte(c.body))
			}))
			t.Cleanup(server.Close)

			node := schema.ClusterNode{URL: server.URL, Token: "tok"}
			var identity schema.NodeIdentity
			err := nodeGetJSON(node, "/api/v1/node/identity", &identity)
			if err == nil {
				t.Fatal("failed nodeGetJSON returned no error")
			}
			probe := asProbeError(err)
			if probe.code != c.wantCode || probe.legacy != c.wantLegacy {
				t.Fatalf("probe = %+v, want code %q legacy %v", probe, c.wantCode, c.wantLegacy)
			}
		})
	}

	t.Run("unreachable", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		url := server.URL
		server.Close()

		var identity schema.NodeIdentity
		err := nodeGetJSON(schema.ClusterNode{URL: url, Token: "tok"}, "/api/v1/node/identity", &identity)
		if err == nil {
			t.Fatal("closed node returned no error")
		}
		if probe := asProbeError(err); probe.code != "node_unavailable" {
			t.Fatalf("closed node code = %q", probe.code)
		}
	})
}

type timeoutNetError struct{}

func (timeoutNetError) Error() string   { return "i/o timeout" }
func (timeoutNetError) Timeout() bool   { return true }
func (timeoutNetError) Temporary() bool { return true }

func TestNodeProbeErrorClassification(t *testing.T) {
	if probe := asProbeError(classifyNetError(timeoutNetError{})); probe.code != "node_timeout" {
		t.Fatalf("timeout error code = %q", probe.code)
	}
	if probe := asProbeError(classifyNetError(context.DeadlineExceeded)); probe.code != "node_timeout" {
		t.Fatalf("deadline error code = %q", probe.code)
	}
	if probe := asProbeError(classifyNetError(errors.New("connection refused"))); probe.code != "node_unavailable" {
		t.Fatalf("generic error code = %q", probe.code)
	}

	cases := []struct {
		code      string
		wantCode  string
		retryable bool
	}{
		{"node_timeout", "node_timeout", true},
		{"node_auth", "node_auth", false},
		{"capability_missing", "capability_missing", false},
		{"node_error", "node_error", true},
		{"something_else", "node_unavailable", true},
	}
	for _, c := range cases {
		code, message, retryable := probeFailure(&probeError{code: c.code, message: "detail"})
		if code != c.wantCode || message != "detail" || retryable != c.retryable {
			t.Fatalf("probeFailure(%q) = %q, %q, %v", c.code, code, message, retryable)
		}
	}
}

func TestRefreshNodeSuccess(t *testing.T) {
	cluster := clusterApiFixture(t)

	type seenRequest struct{ path, auth string }
	seen := make(chan seenRequest, 2)
	identity := schema.NodeIdentity{
		Node:         "node-a",
		NodeID:       "nid-remote-a",
		Schema:       "lightstar.node-identity/1",
		Version:      schema.Version{Version: "3.2.1"},
		Capabilities: []string{"identity", "facts"},
	}
	facts := schema.NodeFacts{
		Schema:    "lightstar.node-facts/1",
		Instances: schema.NodeInstanceStats{Total: 4, Running: 2, Shutoff: 1, Other: 1},
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen <- seenRequest{path: r.URL.Path, auth: r.Header.Get("Authorization")}
		switch r.URL.Path {
		case "/api/v1/node/identity":
			writeTestJSON(t, w, identity)
		case "/api/v1/node/facts":
			writeTestJSON(t, w, facts)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)

	injectNode(t, cluster, schema.ClusterNode{Name: "node-a", URL: server.URL, Token: "lst_remote_token"})
	node, err := refreshNode("node-a")
	if err != nil {
		t.Fatalf("refreshNode: %v", err)
	}
	if node.Status.State != schema.NodeStateReady {
		t.Fatalf("probed state = %q", node.Status.State)
	}
	if _, err := time.Parse(time.RFC3339, node.Status.LastSeenAt); err != nil {
		t.Fatalf("lastSeenAt %q: %v", node.Status.LastSeenAt, err)
	}
	if node.Version.Version != "3.2.1" || len(node.Capabilities) != 2 {
		t.Fatalf("probed version/capabilities = %+v / %v", node.Version, node.Capabilities)
	}
	if node.Instances == nil || node.Instances.Total != 4 {
		t.Fatalf("probed instances = %+v", node.Instances)
	}

	cached, ok := cluster.Facts("node-a")
	if !ok || cached.Node != "node-a" || cached.NodeID != "nid-remote-a" || cached.Instances.Total != 4 {
		t.Fatalf("cached facts = %+v, ok=%v", cached, ok)
	}
	for i := 0; i < 2; i++ {
		request := <-seen
		if request.auth != "Bearer lst_remote_token" {
			t.Fatalf("%s authorization = %q", request.path, request.auth)
		}
		switch request.path {
		case "/api/v1/node/identity", "/api/v1/node/facts":
		default:
			t.Fatalf("unexpected probe path %q", request.path)
		}
	}

	if _, err := refreshNode("missing"); !errors.Is(err, errClusterNodeNotFound) {
		t.Fatalf("missing node error = %v", err)
	}
}

func TestRefreshNodeFailureStates(t *testing.T) {
	cluster := clusterApiFixture(t)

	var mu sync.Mutex
	mode := "error"
	setMode := func(value string) {
		mu.Lock()
		defer mu.Unlock()
		mode = value
	}
	getMode := func() string {
		mu.Lock()
		defer mu.Unlock()
		return mode
	}
	identity := schema.NodeIdentity{NodeID: "nid-probe", Version: schema.Version{Version: "1.0.0"}}
	facts := schema.NodeFacts{Schema: "lightstar.node-facts/1"}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch getMode() {
		case "ok":
			if r.URL.Path == "/api/v1/node/identity" {
				writeTestJSON(t, w, identity)
			} else {
				writeTestJSON(t, w, facts)
			}
		case "legacy":
			http.NotFound(w, r)
		case "auth":
			http.Error(w, "denied", http.StatusUnauthorized)
		case "facts-error":
			if r.URL.Path == "/api/v1/node/identity" {
				writeTestJSON(t, w, identity)
			} else {
				http.Error(w, "facts boom", http.StatusInternalServerError)
			}
		default:
			http.Error(w, "boom", http.StatusInternalServerError)
		}
	}))
	t.Cleanup(server.Close)

	// Three failed probes degrade the node and the third marks it unreachable.
	injectNode(t, cluster, schema.ClusterNode{Name: "node-a", URL: server.URL, Token: "tok"})
	for attempt := 1; attempt <= 3; attempt++ {
		node, err := refreshNode("node-a")
		if err != nil {
			t.Fatalf("failed probe %d returned an error: %v", attempt, err)
		}
		want := schema.NodeStateDegraded
		if attempt >= 3 {
			want = schema.NodeStateUnreachable
		}
		if node.Status.State != want || node.Status.ConsecutiveFailures != attempt {
			t.Fatalf("probe %d status = %+v, want state %q failures %d", attempt, node.Status, want, attempt)
		}
	}

	// A successful probe recovers the node and resets the failure counter.
	setMode("ok")
	node, err := refreshNode("node-a")
	if err != nil {
		t.Fatalf("recovering probe: %v", err)
	}
	if node.Status.State != schema.NodeStateReady || node.Status.ConsecutiveFailures != 0 {
		t.Fatalf("recovered status = %+v", node.Status)
	}

	// A 404 on the federation surface means the node predates it.
	setMode("legacy")
	injectNode(t, cluster, schema.ClusterNode{Name: "node-legacy", URL: server.URL, Token: "tok"})
	node, err = refreshNode("node-legacy")
	if err != nil {
		t.Fatalf("legacy probe: %v", err)
	}
	if node.Status.State != schema.NodeStateLegacy || node.Status.Message == "" {
		t.Fatalf("legacy status = %+v", node.Status)
	}

	// Identity works but facts fail: the node is degraded with a facts message.
	setMode("facts-error")
	injectNode(t, cluster, schema.ClusterNode{Name: "node-facts", URL: server.URL, Token: "tok"})
	node, err = refreshNode("node-facts")
	if err != nil {
		t.Fatalf("facts-error probe: %v", err)
	}
	if node.Status.State != schema.NodeStateDegraded || !strings.HasPrefix(node.Status.Message, "facts:") {
		t.Fatalf("facts-error status = %+v", node.Status)
	}

	// An authentication failure degrades the node instead of marking it legacy.
	setMode("auth")
	injectNode(t, cluster, schema.ClusterNode{Name: "node-auth", URL: server.URL, Token: "tok"})
	node, err = refreshNode("node-auth")
	if err != nil {
		t.Fatalf("auth probe: %v", err)
	}
	if node.Status.State != schema.NodeStateDegraded || !strings.Contains(node.Status.Message, "denied") {
		t.Fatalf("auth status = %+v", node.Status)
	}
}

func TestClusterInstancesAggregation(t *testing.T) {
	password := v1Fixture(t)
	cluster := clusterApiFixture(t)
	router := federationRouter()

	nodeA := fakeNodeServer(t,
		schema.NodeIdentity{NodeID: "nid-a"},
		schema.NodeFacts{},
		schema.ListInstance{Items: []schema.Instance{
			{Name: "web-2", State: "running"},
			{Name: "web-1", State: "shutoff"},
		}},
	)
	nodeB := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	t.Cleanup(nodeB.Close)

	injectNode(t, cluster, schema.ClusterNode{Name: "node-a", URL: nodeA.URL, Token: "lst_token_a", Status: schema.NodeStatus{State: schema.NodeStateReady}})
	injectNode(t, cluster, schema.ClusterNode{Name: "node-b", URL: nodeB.URL, Token: "lst_token_b", Status: schema.NodeStatus{State: schema.NodeStateReady}})

	w := serveAPI(router, basicRequest("GET", "http://lightstar/api/v1/cluster/instances", "admin", password, ""))
	if w.Code != http.StatusOK {
		t.Fatalf("aggregate = %d %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "lst_token") {
		t.Fatalf("aggregated response leaked a node token: %s", w.Body.String())
	}
	var list schema.ListClusterInstance
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode aggregate: %v", err)
	}
	if !list.Metadata.Partial {
		t.Fatal("aggregate with a failing node was not partial")
	}
	if len(list.Errors) != 1 {
		t.Fatalf("aggregate errors = %+v", list.Errors)
	}
	if failure := list.Errors[0]; failure.Node != "node-b" || failure.Code != "node_error" || !failure.Retryable {
		t.Fatalf("aggregate error = %+v", failure)
	}

	var nodeAItems []string
	for _, item := range list.Items {
		if item.Node == "node-a" {
			nodeAItems = append(nodeAItems, item.Name)
		}
	}
	if len(nodeAItems) != 2 || nodeAItems[0] != "web-1" || nodeAItems[1] != "web-2" {
		t.Fatalf("node-a items = %v", nodeAItems)
	}
	results := map[string]schema.ClusterNodeResult{}
	for _, result := range list.Metadata.Nodes {
		results[result.Node] = result
	}
	if local, ok := results[schema.LocalNodeName]; !ok || local.Result != "ok" {
		t.Fatalf("local node result = %+v, ok=%v", local, ok)
	}
	if nodeA := results["node-a"]; nodeA.Result != "ok" || nodeA.Items != 2 {
		t.Fatalf("node-a result = %+v", nodeA)
	}
	if nodeB := results["node-b"]; nodeB.Result != "node_error" || nodeB.Error == "" {
		t.Fatalf("node-b result = %+v", nodeB)
	}
	if list.Metadata.Total != len(list.Items) || list.Metadata.Size != len(list.Items) {
		t.Fatalf("metadata = %+v with %d items", list.Metadata, len(list.Items))
	}
	if _, err := time.Parse(time.RFC3339, list.Metadata.GeneratedAt); err != nil {
		t.Fatalf("generatedAt %q: %v", list.Metadata.GeneratedAt, err)
	}

	// Filtering to one healthy node removes the partial flag and the errors.
	w = serveAPI(router, basicRequest("GET", "http://lightstar/api/v1/cluster/instances?nodes=node-a", "admin", password, ""))
	if w.Code != http.StatusOK {
		t.Fatalf("filtered aggregate = %d %s", w.Code, w.Body.String())
	}
	var filtered schema.ListClusterInstance
	if err := json.Unmarshal(w.Body.Bytes(), &filtered); err != nil {
		t.Fatalf("decode filtered aggregate: %v", err)
	}
	if filtered.Metadata.Partial || len(filtered.Errors) != 0 {
		t.Fatalf("filtered aggregate = partial %v, errors %+v", filtered.Metadata.Partial, filtered.Errors)
	}
	if len(filtered.Metadata.Nodes) != 1 || filtered.Metadata.Nodes[0].Node != "node-a" {
		t.Fatalf("filtered node results = %+v", filtered.Metadata.Nodes)
	}
	for _, item := range filtered.Items {
		if item.Node != "node-a" {
			t.Fatalf("filtered item from %q", item.Node)
		}
	}

	// An unreachable node is reported without a probe.
	injectNode(t, cluster, schema.ClusterNode{Name: "node-c", URL: nodeA.URL, Token: "tok"})
	for i := 0; i < 3; i++ {
		cluster.ObserveFailure("node-c", "down")
	}
	w = serveAPI(router, basicRequest("GET", "http://lightstar/api/v1/cluster/instances?nodes=node-c", "admin", password, ""))
	var unreachable schema.ListClusterInstance
	if err := json.Unmarshal(w.Body.Bytes(), &unreachable); err != nil {
		t.Fatalf("decode unreachable aggregate: %v", err)
	}
	if !unreachable.Metadata.Partial || len(unreachable.Errors) != 1 {
		t.Fatalf("unreachable aggregate = %+v", unreachable)
	}
	if failure := unreachable.Errors[0]; failure.Code != "node_unavailable" || !failure.Retryable {
		t.Fatalf("unreachable error = %+v", failure)
	}
	if len(unreachable.Items) != 0 {
		t.Fatalf("unreachable node contributed items: %+v", unreachable.Items)
	}
	if len(unreachable.Metadata.Nodes) != 1 || unreachable.Metadata.Nodes[0].Result != "unreachable" {
		t.Fatalf("unreachable results = %+v", unreachable.Metadata.Nodes)
	}

	// A node without the federation surface is reported as legacy.
	injectNode(t, cluster, schema.ClusterNode{Name: "node-d", URL: nodeA.URL, Token: "tok"})
	cluster.SetStatus("node-d", schema.NodeStatus{State: schema.NodeStateLegacy})
	w = serveAPI(router, basicRequest("GET", "http://lightstar/api/v1/cluster/instances?nodes=node-d", "admin", password, ""))
	var legacy schema.ListClusterInstance
	if err := json.Unmarshal(w.Body.Bytes(), &legacy); err != nil {
		t.Fatalf("decode legacy aggregate: %v", err)
	}
	if len(legacy.Errors) != 1 || legacy.Errors[0].Code != "capability_missing" || legacy.Errors[0].Retryable {
		t.Fatalf("legacy aggregate = %+v", legacy)
	}
	if legacy.Metadata.Nodes[0].Result != "legacy" {
		t.Fatalf("legacy result = %+v", legacy.Metadata.Nodes)
	}
}

func TestClusterInstancesPaginationAndSorting(t *testing.T) {
	password := v1Fixture(t)
	cluster := clusterApiFixture(t)
	router := federationRouter()

	server := fakeNodeServer(t,
		schema.NodeIdentity{NodeID: "nid-p"},
		schema.NodeFacts{},
		schema.ListInstance{Items: []schema.Instance{
			{Name: "i5"}, {Name: "i1"}, {Name: "i4"}, {Name: "i2"}, {Name: "i3"},
		}},
	)
	injectNode(t, cluster, schema.ClusterNode{Name: "node-p", URL: server.URL, Token: "tok", Status: schema.NodeStatus{State: schema.NodeStateReady}})

	get := func(query string) schema.ListClusterInstance {
		t.Helper()
		w := serveAPI(router, basicRequest("GET", "http://lightstar/api/v1/cluster/instances?"+query, "admin", password, ""))
		if w.Code != http.StatusOK {
			t.Fatalf("%s = %d %s", query, w.Code, w.Body.String())
		}
		var list schema.ListClusterInstance
		if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
			t.Fatalf("decode %s: %v", query, err)
		}
		return list
	}

	all := get("nodes=node-p")
	names := make([]string, 0, len(all.Items))
	for _, item := range all.Items {
		names = append(names, item.Name)
	}
	wantNames := []string{"i1", "i2", "i3", "i4", "i5"}
	if strings.Join(names, ",") != strings.Join(wantNames, ",") {
		t.Fatalf("sorted names = %v", names)
	}
	if all.Metadata.Total != 5 || all.Metadata.Size != 5 || all.Metadata.Offset != 0 {
		t.Fatalf("default metadata = %+v", all.Metadata)
	}

	page := get("nodes=node-p&limit=2&offset=1")
	if page.Metadata.Total != 5 || page.Metadata.Size != 2 || page.Metadata.Offset != 1 {
		t.Fatalf("paged metadata = %+v", page.Metadata)
	}
	if len(page.Items) != 2 || page.Items[0].Name != "i2" || page.Items[1].Name != "i3" {
		t.Fatalf("paged items = %+v", page.Items)
	}

	beyond := get("nodes=node-p&limit=2&offset=10")
	if beyond.Metadata.Total != 5 || beyond.Metadata.Size != 0 || len(beyond.Items) != 0 {
		t.Fatalf("offset beyond total = %+v / %+v", beyond.Metadata, beyond.Items)
	}

	// Invalid pagination values fall back to the defaults.
	defaulted := get("nodes=node-p&limit=abc&offset=-3")
	if defaulted.Metadata.Size != 5 || defaulted.Metadata.Offset != 0 {
		t.Fatalf("defaulted metadata = %+v", defaulted.Metadata)
	}

	empty := get("nodes=missing")
	if empty.Metadata.Total != 0 || len(empty.Items) != 0 || empty.Metadata.Partial || len(empty.Metadata.Nodes) != 0 {
		t.Fatalf("unknown filter = %+v", empty)
	}

	// The singular node= query selects the same node.
	alias := get("node=node-p&limit=1")
	if alias.Metadata.Total != 5 || len(alias.Items) != 1 || alias.Items[0].Name != "i1" {
		t.Fatalf("node= alias = %+v", alias)
	}
}

func TestClusterNodesAPI(t *testing.T) {
	password := v1Fixture(t)
	cluster := clusterApiFixture(t)
	router := federationRouter()

	injectNode(t, cluster, schema.ClusterNode{Name: "node-a", URL: "https://10.0.0.5:10010", Token: "lst_secret_a"})
	injectNode(t, cluster, schema.ClusterNode{Name: "node-b", URL: "https://10.0.0.6:10010", Token: "lst_secret_b"})

	w := serveAPI(router, basicRequest("GET", "http://lightstar/api/v1/nodes", "admin", password, ""))
	if w.Code != http.StatusOK {
		t.Fatalf("list nodes = %d %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "lst_secret") {
		t.Fatalf("node list leaked a token: %s", w.Body.String())
	}
	var list schema.ListNode
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode node list: %v", err)
	}
	if len(list.Items) != 3 {
		t.Fatalf("node list = %+v", list.Items)
	}
	if list.Items[0].Name != schema.LocalNodeName || list.Items[0].Status.State != schema.NodeStateReady {
		t.Fatalf("first node = %+v", list.Items[0])
	}
	if list.Items[1].Name != "node-a" || list.Items[2].Name != "node-b" {
		t.Fatalf("remote node order = %+v", list.Items)
	}
	for _, item := range list.Items {
		if item.Token != "" {
			t.Fatalf("node %q exposed its token", item.Name)
		}
	}
	if list.Metadata.Total != 3 || list.Metadata.Size != 3 {
		t.Fatalf("node list metadata = %+v", list.Metadata)
	}

	// Reading one node, the local node and a missing node.
	w = serveAPI(router, basicRequest("GET", "http://lightstar/api/v1/nodes/node-a", "admin", password, ""))
	if w.Code != http.StatusOK || strings.Contains(w.Body.String(), "lst_secret_a") {
		t.Fatalf("get node = %d %s", w.Code, w.Body.String())
	}
	var node schema.ClusterNode
	if err := json.Unmarshal(w.Body.Bytes(), &node); err != nil {
		t.Fatalf("decode node: %v", err)
	}
	if node.Name != "node-a" || node.URL != "https://10.0.0.5:10010" || node.Token != "" {
		t.Fatalf("node = %+v", node)
	}

	w = serveAPI(router, basicRequest("GET", "http://lightstar/api/v1/nodes/localhost", "admin", password, ""))
	if w.Code != http.StatusOK {
		t.Fatalf("get local node = %d %s", w.Code, w.Body.String())
	}
	if err := json.Unmarshal(w.Body.Bytes(), &node); err != nil {
		t.Fatalf("decode local node: %v", err)
	}
	if node.Name != schema.LocalNodeName || node.Status.State != schema.NodeStateReady {
		t.Fatalf("local node = %+v", node)
	}

	w = serveAPI(router, basicRequest("GET", "http://lightstar/api/v1/nodes/missing", "admin", password, ""))
	if w.Code != http.StatusNotFound || decodeError(t, w.Body.String()).Error.Code != "node_not_found" {
		t.Fatalf("missing node = %d %s", w.Code, w.Body.String())
	}

	// The local node is not removable; remote nodes are.
	w = serveAPI(router, basicRequest("DELETE", "http://lightstar/api/v1/nodes/localhost", "admin", password, ""))
	if w.Code != http.StatusBadRequest || decodeError(t, w.Body.String()).Error.Code != "invalid_node" {
		t.Fatalf("delete local node = %d %s", w.Code, w.Body.String())
	}
	w = serveAPI(router, basicRequest("DELETE", "http://lightstar/api/v1/nodes/node-b", "admin", password, ""))
	if w.Code != http.StatusOK {
		t.Fatalf("delete node = %d %s", w.Code, w.Body.String())
	}
	if _, ok := cluster.Get("node-b"); ok {
		t.Fatal("deleted node is still registered")
	}
	w = serveAPI(router, basicRequest("GET", "http://lightstar/api/v1/nodes/node-b", "admin", password, ""))
	if w.Code != http.StatusNotFound {
		t.Fatalf("deleted node read = %d", w.Code)
	}

	// Invalid registration attempts are rejected without probing the network.
	addCases := []struct {
		name string
		body string
		code string
	}{
		{"loopback url", `{"name":"node-e","url":"http://localhost:10010","token":"lst_x"}`, "invalid_node"},
		{"duplicate name", `{"name":"node-a","url":"https://10.0.0.7:10010","token":"lst_x"}`, "invalid_node"},
		{"missing token", `{"name":"node-e","url":"https://10.0.0.7:10010"}`, "invalid_node"},
		{"invalid json", `{"name":`, "invalid_body"},
		{"empty body", ``, "invalid_body"},
	}
	for _, c := range addCases {
		w = serveAPI(router, basicRequest("POST", "http://lightstar/api/v1/nodes", "admin", password, c.body))
		if w.Code != http.StatusBadRequest || decodeError(t, w.Body.String()).Error.Code != c.code {
			t.Fatalf("%s = %d %s", c.name, w.Code, w.Body.String())
		}
	}
	if _, ok := cluster.Get("node-e"); ok {
		t.Fatal("rejected node was registered")
	}

	// Invalid updates are rejected too.
	patchCases := []struct {
		name string
		path string
		body string
		code string
	}{
		{"invalid url", "/api/v1/nodes/node-a", `{"url":"ftp://10.0.0.5:10010"}`, "invalid_node"},
		{"missing node", "/api/v1/nodes/missing", `{"labels":{"env":"test"}}`, "invalid_node"},
		{"local node", "/api/v1/nodes/localhost", `{"labels":{"env":"test"}}`, "invalid_node"},
		{"invalid json", "/api/v1/nodes/node-a", `{"labels":`, "invalid_body"},
	}
	for _, c := range patchCases {
		w = serveAPI(router, basicRequest("PATCH", "http://lightstar"+c.path, "admin", password, c.body))
		if w.Code != http.StatusBadRequest || decodeError(t, w.Body.String()).Error.Code != c.code {
			t.Fatalf("%s = %d %s", c.name, w.Code, w.Body.String())
		}
	}
}

func TestClusterHealthAndAuthorization(t *testing.T) {
	password := v1Fixture(t)
	cluster := clusterApiFixture(t)
	router := federationRouter()

	injectNode(t, cluster, schema.ClusterNode{
		Name:    "node-a",
		URL:     "https://10.0.0.5:10010",
		Token:   "lst_health_secret",
		Version: schema.Version{Version: "2.0.0"},
		Status:  schema.NodeStatus{State: schema.NodeStateReady},
	})

	// Authentication is required. A guest account is a read-only viewer of the
	// cluster surface: reads are allowed and mutations are refused.
	w := serveAPI(router, httptest.NewRequest("GET", "http://lightstar/api/v1/cluster/health", nil))
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous health = %d %s", w.Code, w.Body.String())
	}
	w = serveAPI(router, basicRequest("GET", "http://lightstar/api/v1/nodes", "bob", "bob-secret", ""))
	if w.Code != http.StatusOK {
		t.Fatalf("guest node list = %d %s", w.Code, w.Body.String())
	}
	w = serveAPI(router, basicRequest("POST", "http://lightstar/api/v1/nodes", "bob", "bob-secret", `{}`))
	if w.Code != http.StatusForbidden || decodeError(t, w.Body.String()).Error.Code != "forbidden" {
		t.Fatalf("guest node add = %d %s", w.Code, w.Body.String())
	}
	// A node-scoped token owned by a guest must not reach the manager surface.
	nodeOnly := createToken(t, v1Router(), password, `{"name":"node-only","user":"bob","scopes":["node:facts:r"]}`)
	w = serveAPI(router, bearerRequest("GET", "http://lightstar/api/v1/cluster/health", nodeOnly.Token))
	if w.Code != http.StatusForbidden {
		t.Fatalf("node-scoped token health = %d %s", w.Code, w.Body.String())
	}
	w = serveAPI(router, httptest.NewRequest("GET", "http://lightstar/api/v1/nodes", nil))
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous node list = %d", w.Code)
	}

	w = serveAPI(router, basicRequest("GET", "http://lightstar/api/v1/cluster/health", "admin", password, ""))
	if w.Code != http.StatusOK {
		t.Fatalf("health = %d %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "lst_health_secret") {
		t.Fatalf("health response leaked the token: %s", w.Body.String())
	}
	var health schema.ClusterHealth
	if err := json.Unmarshal(w.Body.Bytes(), &health); err != nil {
		t.Fatalf("decode health: %v", err)
	}
	if len(health.Nodes) != 2 || health.Nodes[0].Name != schema.LocalNodeName {
		t.Fatalf("health nodes = %+v", health.Nodes)
	}
	if health.Nodes[0].Status.State != schema.NodeStateReady {
		t.Fatalf("local health = %+v", health.Nodes[0])
	}
	if health.Nodes[1].Name != "node-a" || health.Nodes[1].Token != "" || health.Nodes[1].Version.Version != "2.0.0" {
		t.Fatalf("remote health = %+v", health.Nodes[1])
	}
	if _, err := time.Parse(time.RFC3339, health.GeneratedAt); err != nil {
		t.Fatalf("generatedAt %q: %v", health.GeneratedAt, err)
	}

	// The administrator token scope also works on the manager surface.
	adminToken := createToken(t, v1Router(), password, `{"name":"cluster-admin","scopes":["admin"]}`)
	w = serveAPI(router, bearerRequest("GET", "http://lightstar/api/v1/nodes", adminToken.Token))
	if w.Code != http.StatusOK {
		t.Fatalf("admin token node list = %d %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), adminToken.Token) {
		t.Fatal("admin token leaked in the node list")
	}
}

func TestClusterNodeLifecycleAPI(t *testing.T) {
	oldEnabled := localNodeEnabled
	SetLocalNodeEnabled(false)
	t.Cleanup(func() { SetLocalNodeEnabled(oldEnabled) })
	password := v1Fixture(t)
	cluster := clusterApiFixture(t)
	router := federationRouter()

	server := fakeNodeServer(t,
		schema.NodeIdentity{Version: schema.Version{Version: "2.0.2"}},
		schema.NodeFacts{Instances: schema.NodeInstanceStats{Total: 1, Running: 1}},
		schema.ListInstance{Items: []schema.Instance{{UUID: "uuid-1", Name: "web-1", State: "running"}}})
	injectNode(t, cluster, schema.ClusterNode{
		Name: "node-a", URL: server.URL, Token: "lst_node_a",
		Status: schema.NodeStatus{State: schema.NodeStateReady},
	})
	call := func(method, target, body string) *httptest.ResponseRecorder {
		return serveAPI(router, basicRequest(method, "http://lightstar"+target, "admin", password, body))
	}

	// Edit: PATCH keeps the token and updates labels. The edit target uses a
	// routable URL because Update rejects loopback addresses; node-a stays on
	// its httptest URL for the probe-driven disable/enable checks.
	injectNode(t, cluster, schema.ClusterNode{Name: "node-edit", URL: "http://10.0.0.8:10010", Token: "lst_edit"})
	w := call("PATCH", "/api/v1/nodes/node-edit", `{"labels":{"env":"test"}}`)
	if w.Code != http.StatusOK {
		t.Fatalf("patch = %d %s", w.Code, w.Body.String())
	}
	var node schema.ClusterNode
	if err := json.Unmarshal(w.Body.Bytes(), &node); err != nil {
		t.Fatalf("decode patched node: %v", err)
	}
	if node.Token != "" || node.Labels["env"] != "test" {
		t.Fatalf("patched node = %+v", node)
	}
	if w = call("DELETE", "/api/v1/nodes/node-edit", ""); w.Code != http.StatusOK {
		t.Fatalf("delete edited node = %d %s", w.Code, w.Body.String())
	}

	// Disable: status is disabled, aggregated reads skip it and single-node
	// operations are rejected with 409.
	w = call("POST", "/api/v1/nodes/node-a/disable", "")
	if w.Code != http.StatusOK {
		t.Fatalf("disable = %d %s", w.Code, w.Body.String())
	}
	if err := json.Unmarshal(w.Body.Bytes(), &node); err != nil {
		t.Fatalf("decode disabled node: %v", err)
	}
	if !node.Disabled || node.Status.State != schema.NodeStateDisabled {
		t.Fatalf("disabled node = %+v", node)
	}
	w = call("GET", "/api/v1/cluster/instances?node=node-a", "")
	if w.Code != http.StatusOK {
		t.Fatalf("cluster instances while disabled = %d %s", w.Code, w.Body.String())
	}
	var list schema.ListClusterInstance
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode aggregate: %v", err)
	}
	if len(list.Items) != 0 || len(list.Errors) != 0 {
		t.Fatalf("disabled node appeared in aggregate: %+v", list)
	}
	w = call("GET", "/api/v1/cluster/instances/uuid-1?node=node-a", "")
	if w.Code != http.StatusConflict || decodeError(t, w.Body.String()).Error.Code != "node_disabled" {
		t.Fatalf("single instance on disabled node = %d %s", w.Code, w.Body.String())
	}

	// Enable: the node is probed immediately and becomes ready again.
	w = call("POST", "/api/v1/nodes/node-a/enable", "")
	if w.Code != http.StatusOK {
		t.Fatalf("enable = %d %s", w.Code, w.Body.String())
	}
	node = schema.ClusterNode{}
	if err := json.Unmarshal(w.Body.Bytes(), &node); err != nil {
		t.Fatalf("decode enabled node: %v", err)
	}
	if node.Disabled || node.Status.State != schema.NodeStateReady {
		t.Fatalf("enabled node = %+v", node)
	}

	// Delete refuses to drop a node that still reports instances unless the
	// caller explicitly forces it.
	w = call("DELETE", "/api/v1/nodes/node-a", "")
	if w.Code != http.StatusConflict || decodeError(t, w.Body.String()).Error.Code != "node_has_instances" {
		t.Fatalf("delete with instances = %d %s", w.Code, w.Body.String())
	}
	w = call("DELETE", "/api/v1/nodes/node-a?force=true", "")
	if w.Code != http.StatusOK {
		t.Fatalf("delete = %d %s", w.Code, w.Body.String())
	}
	if _, ok := cluster.Get("node-a"); ok {
		t.Fatal("deleted node is still registered")
	}
	if w = call("GET", "/api/v1/nodes/node-a", ""); w.Code != http.StatusNotFound {
		t.Fatalf("deleted node read = %d", w.Code)
	}

	// Add is covered separately because validateClusterURL rejects loopback
	// test servers; a non-loopback unreachable node still registers.
	w = call("POST", "/api/v1/nodes", `{"name":"node-b","url":"http://10.0.0.9:10010","token":"lst_node_b","labels":{"env":"test"}}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("add = %d %s", w.Code, w.Body.String())
	}
	if added, ok := cluster.Get("node-b"); !ok || added.URL != "http://10.0.0.9:10010" {
		t.Fatalf("added node = %+v ok=%v", added, ok)
	}
	if w = call("DELETE", "/api/v1/nodes/node-b", ""); w.Code != http.StatusOK {
		t.Fatalf("delete added node = %d %s", w.Code, w.Body.String())
	}
}

func TestClusterAddRejectsDuplicateNode(t *testing.T) {
	oldEnabled := localNodeEnabled
	SetLocalNodeEnabled(false)
	t.Cleanup(func() { SetLocalNodeEnabled(oldEnabled) })
	password := v1Fixture(t)
	cluster := clusterApiFixture(t)
	router := federationRouter()
	identity := schema.NodeIdentity{NodeID: "nid-same", Version: schema.Version{Version: "2.0.2"}}
	facts := schema.NodeFacts{Instances: schema.NodeInstanceStats{Total: 1}}
	instances := schema.ListInstance{Items: []schema.Instance{{UUID: "uuid-1", Name: "web-1"}}}
	first := fakeNodeServer(t, identity, facts, instances)
	second := fakeNodeServer(t, identity, facts, instances)
	// 127.1 and 127.0.0.01 are loopback aliases accepted by the URL guard,
	// while both httptest servers listen on 127.0.0.1. This models the same
	// node reached through two different addresses.
	firstURL := strings.Replace(first.URL, "127.0.0.1", "127.1", 1)
	secondURL := strings.Replace(second.URL, "127.0.0.1", "127.0.0.01", 1)
	call := func(body string) *httptest.ResponseRecorder {
		return serveAPI(router, basicRequest("POST", "http://lightstar/api/v1/nodes", "admin", password, body))
	}

	w := call(`{"name":"node-a","url":"` + firstURL + `","token":"lst_a"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("first add = %d %s", w.Code, w.Body.String())
	}
	// Same node identity behind a different address must be rejected and the
	// temporary registration rolled back.
	w = call(`{"name":"node-b","url":"` + secondURL + `","token":"lst_b"}`)
	if w.Code != http.StatusConflict || decodeError(t, w.Body.String()).Error.Code != "node_duplicate" {
		t.Fatalf("duplicate identity = %d %s", w.Code, w.Body.String())
	}
	if _, ok := cluster.Get("node-b"); ok {
		t.Fatal("duplicate node registration was left behind")
	}
	if node, ok := cluster.Get("node-a"); !ok || node.NodeID != "nid-same" {
		t.Fatalf("first node = %+v ok=%v", node, ok)
	}
	// The same listener under yet another name is also rejected by URL.
	w = call(`{"name":"node-c","url":"` + firstURL + `","token":"lst_c"}`)
	if w.Code != http.StatusBadRequest || decodeError(t, w.Body.String()).Error.Code != "invalid_node" {
		t.Fatalf("duplicate url = %d %s", w.Code, w.Body.String())
	}
	if _, ok := cluster.Get("node-c"); ok {
		t.Fatal("duplicate URL registration was left behind")
	}
}
