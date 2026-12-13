package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/danieldin95/lightstar/pkg/compute"
	"github.com/danieldin95/lightstar/pkg/schema"
)

// capturedRequest records one federation call made by the manager.
type capturedRequest struct {
	Method      string
	Path        string
	RawQuery    string
	Body        string
	Auth        string
	ContentType string
}

// fakeFederationNode serves one remote node and records every request so the
// forwarded method, path and body can be asserted.
func fakeFederationNode(t *testing.T, routes map[string]http.HandlerFunc) (*httptest.Server, <-chan capturedRequest) {
	t.Helper()
	captured := make(chan capturedRequest, 64)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		// Handlers below often need the body too; keep it readable.
		r.Body = io.NopCloser(bytes.NewReader(body))
		captured <- capturedRequest{
			Method:      r.Method,
			Path:        r.URL.Path,
			RawQuery:    r.URL.RawQuery,
			Body:        string(body),
			Auth:        r.Header.Get("Authorization"),
			ContentType: r.Header.Get("Content-Type"),
		}
		if route, ok := routes[r.Method+" "+r.URL.Path]; ok {
			route(w, r)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(server.Close)
	return server, captured
}

func jsonReply(value interface{}) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(value)
	}
}

func statusReply(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}
}

func nextCapturedRequest(t *testing.T, captured <-chan capturedRequest) capturedRequest {
	t.Helper()
	select {
	case request := <-captured:
		return request
	default:
		t.Fatal("no request reached the fake node")
		return capturedRequest{}
	}
}

func expectNoCapturedRequest(t *testing.T, captured <-chan capturedRequest) {
	t.Helper()
	select {
	case request := <-captured:
		t.Fatalf("unexpected node request %s %s", request.Method, request.Path)
	default:
	}
}

// deadNodeURL returns the URL of a server that refuses connections.
func deadNodeURL(t *testing.T) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	url := server.URL
	server.Close()
	return url
}

func decodeClusterInstance(t *testing.T, w *httptest.ResponseRecorder) schema.ClusterInstance {
	t.Helper()
	if w.Code != http.StatusOK {
		t.Fatalf("instance = %d %s", w.Code, w.Body.String())
	}
	var value schema.ClusterInstance
	if err := json.Unmarshal(w.Body.Bytes(), &value); err != nil {
		t.Fatalf("decode cluster instance: %v", err)
	}
	return value
}

func TestClusterInstanceForwarding(t *testing.T) {
	password := v1Fixture(t)
	cluster := clusterApiFixture(t)
	router := federationRouter()
	instance := schema.Instance{UUID: "uuid-1", Name: "web-1", State: "running"}
	server, captured := fakeFederationNode(t, map[string]http.HandlerFunc{
		"GET /api/v1/node/instances/uuid-1": jsonReply(instance),
	})
	injectNode(t, cluster, schema.ClusterNode{
		Name: "node-a", URL: server.URL, Token: "lst_node_a",
		Status: schema.NodeStatus{State: schema.NodeStateReady},
	})
	call := func(method, target, body string) *httptest.ResponseRecorder {
		return serveAPI(router, basicRequest(method, target, "admin", password, body))
	}

	got := decodeClusterInstance(t, call("GET", "http://lightstar/api/v1/cluster/instances/uuid-1?node=node-a", ""))
	if got.Node != "node-a" || got.Name != "web-1" || got.UUID != "uuid-1" {
		t.Fatalf("cluster instance = %+v", got)
	}
	request := nextCapturedRequest(t, captured)
	if request.Method != http.MethodGet || request.Path != "/api/v1/node/instances/uuid-1" {
		t.Fatalf("forwarded request = %s %s", request.Method, request.Path)
	}
	if request.Auth != "Bearer lst_node_a" {
		t.Fatalf("forwarded authorization = %q", request.Auth)
	}
	if request.Body != "" {
		t.Fatalf("read forwarded a body: %q", request.Body)
	}

	// Without ?node= the manager resolves the UUID across the cluster.
	w := call("GET", "http://lightstar/api/v1/cluster/instances/uuid-1", "")
	if w.Code != http.StatusOK {
		t.Fatalf("uuid resolution = %d %s", w.Code, w.Body.String())
	}
	if resolved := decodeClusterInstance(t, w); resolved.Node != "node-a" {
		t.Fatalf("resolved node = %q", resolved.Node)
	}
	request = nextCapturedRequest(t, captured)
	if request.Path != "/api/v1/node/instances/uuid-1" {
		t.Fatalf("resolution forwarded = %s", request.Path)
	}

	w = call("GET", "http://lightstar/api/v1/cluster/instances/uuid-1?node=missing", "")
	if w.Code != http.StatusNotFound || decodeError(t, w.Body.String()).Error.Code != "node_not_found" {
		t.Fatalf("unknown node = %d %s", w.Code, w.Body.String())
	}
	expectNoCapturedRequest(t, captured)

	// The local node answers in-process; without libvirt the guest is unknown.
	w = call("GET", "http://lightstar/api/v1/cluster/instances/uuid-1?node=localhost", "")
	if w.Code != http.StatusNotFound || decodeError(t, w.Body.String()).Error.Code != "instance_not_found" {
		t.Fatalf("local instance = %d %s", w.Code, w.Body.String())
	}

	cases := []struct {
		name       string
		status     int
		state      string
		wantStatus int
		wantCode   string
	}{
		{"node error", http.StatusInternalServerError, schema.NodeStateReady, http.StatusBadGateway, "node_error"},
		{"node auth", http.StatusUnauthorized, schema.NodeStateReady, http.StatusBadGateway, "node_auth"},
		{"node missing surface", http.StatusNotFound, schema.NodeStateLegacy, http.StatusBadGateway, "capability_missing"},
		{"instance missing", http.StatusNotFound, schema.NodeStateReady, http.StatusNotFound, "instance_not_found"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			server, _ := fakeFederationNode(t, map[string]http.HandlerFunc{
				"GET /api/v1/node/instances/uuid-1": statusReply(c.status, "node failure"),
			})
			injectNode(t, cluster, schema.ClusterNode{Name: "node-x", URL: server.URL, Token: "tok",
				Status: schema.NodeStatus{State: c.state}})
			w := serveAPI(router, basicRequest("GET", "http://lightstar/api/v1/cluster/instances/uuid-1?node=node-x", "admin", password, ""))
			if w.Code != c.wantStatus || decodeError(t, w.Body.String()).Error.Code != c.wantCode {
				t.Fatalf("%s = %d %s", c.name, w.Code, w.Body.String())
			}
		})
	}

	injectNode(t, cluster, schema.ClusterNode{Name: "node-dead", URL: deadNodeURL(t), Token: "tok"})
	w = call("GET", "http://lightstar/api/v1/cluster/instances/uuid-1?node=node-dead", "")
	if w.Code != http.StatusServiceUnavailable || decodeError(t, w.Body.String()).Error.Code != "node_unavailable" {
		t.Fatalf("unreachable node = %d %s", w.Code, w.Body.String())
	}
}

func TestClusterInstanceActionForwarding(t *testing.T) {
	password := v1Fixture(t)
	cluster := clusterApiFixture(t)
	router := federationRouter()
	server, captured := fakeFederationNode(t, map[string]http.HandlerFunc{
		"POST /api/v1/node/instances/uuid-1/action": jsonReply(map[string]interface{}{"code": 0, "message": "success"}),
	})
	injectNode(t, cluster, schema.ClusterNode{
		Name: "node-a", URL: server.URL, Token: "lst_node_a",
		Status: schema.NodeStatus{State: schema.NodeStateReady},
	})
	call := func(method, target, body string) *httptest.ResponseRecorder {
		return serveAPI(router, basicRequest(method, target, "admin", password, body))
	}

	w := call("POST", "http://lightstar/api/v1/cluster/instances/uuid-1/action", `{"node":"node-a","action":"shutdown"}`)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "success") {
		t.Fatalf("action = %d %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "lst_node_a") {
		t.Fatal("action response leaked the node token")
	}
	request := nextCapturedRequest(t, captured)
	if request.Method != http.MethodPost || request.Path != "/api/v1/node/instances/uuid-1/action" {
		t.Fatalf("forwarded request = %s %s", request.Method, request.Path)
	}
	if request.Auth != "Bearer lst_node_a" || !strings.HasPrefix(request.ContentType, "application/json") {
		t.Fatalf("forwarded headers = %q / %q", request.Auth, request.ContentType)
	}
	var forwarded map[string]string
	if err := json.Unmarshal([]byte(request.Body), &forwarded); err != nil {
		t.Fatalf("forwarded body %q: %v", request.Body, err)
	}
	if len(forwarded) != 1 || forwarded["action"] != "shutdown" {
		t.Fatalf("forwarded body = %v", forwarded)
	}

	// The node may also come from the query string.
	w = call("POST", "http://lightstar/api/v1/cluster/instances/uuid-1/action?node=node-a", `{"action":"start"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("query node action = %d %s", w.Code, w.Body.String())
	}
	request = nextCapturedRequest(t, captured)
	if !strings.Contains(request.Body, `"action":"start"`) {
		t.Fatalf("forwarded body = %q", request.Body)
	}

	// Missing and unknown nodes fail before any forwarding.
	w = call("POST", "http://lightstar/api/v1/cluster/instances/uuid-1/action", `{"action":"start"}`)
	if w.Code != http.StatusBadRequest || decodeError(t, w.Body.String()).Error.Code != "ambiguous_node" {
		t.Fatalf("missing node = %d %s", w.Code, w.Body.String())
	}
	expectNoCapturedRequest(t, captured)
	w = call("POST", "http://lightstar/api/v1/cluster/instances/uuid-1/action", `{"node":"missing","action":"start"}`)
	if w.Code != http.StatusNotFound || decodeError(t, w.Body.String()).Error.Code != "node_not_found" {
		t.Fatalf("unknown node = %d %s", w.Code, w.Body.String())
	}
	w = call("POST", "http://lightstar/api/v1/cluster/instances/uuid-1/action", `{"action":`)
	if w.Code != http.StatusBadRequest || decodeError(t, w.Body.String()).Error.Code != "invalid_body" {
		t.Fatalf("invalid body = %d %s", w.Code, w.Body.String())
	}

	cases := []struct {
		name       string
		status     int
		wantStatus int
		wantCode   string
	}{
		{"node error", http.StatusInternalServerError, http.StatusBadGateway, "node_error"},
		{"node auth", http.StatusUnauthorized, http.StatusBadGateway, "node_auth"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			server, _ := fakeFederationNode(t, map[string]http.HandlerFunc{
				"POST /api/v1/node/instances/uuid-1/action": statusReply(c.status, "boom"),
			})
			injectNode(t, cluster, schema.ClusterNode{Name: "node-x", URL: server.URL, Token: "tok"})
			w := serveAPI(router, basicRequest("POST", "http://lightstar/api/v1/cluster/instances/uuid-1/action",
				"admin", password, `{"node":"node-x","action":"start"}`))
			if w.Code != c.wantStatus || decodeError(t, w.Body.String()).Error.Code != c.wantCode {
				t.Fatalf("%s = %d %s", c.name, w.Code, w.Body.String())
			}
		})
	}

	injectNode(t, cluster, schema.ClusterNode{Name: "node-dead", URL: deadNodeURL(t), Token: "tok"})
	w = call("POST", "http://lightstar/api/v1/cluster/instances/uuid-1/action", `{"node":"node-dead","action":"start"}`)
	if w.Code != http.StatusServiceUnavailable || decodeError(t, w.Body.String()).Error.Code != "node_unavailable" {
		t.Fatalf("unreachable node = %d %s", w.Code, w.Body.String())
	}

	// The local branch rejects actions outside the whitelist with 400.
	fakeV1Lookup(t, map[string]*compute.Domain{
		"uuid-1": {Name: "web-1", UUID: "uuid-1"},
	})
	for _, body := range []string{`{"action":"reboot"}`, `{}`} {
		w = call("POST", "http://lightstar/api/v1/cluster/instances/uuid-1/action?node=localhost", body)
		if w.Code != http.StatusBadRequest || decodeError(t, w.Body.String()).Error.Code != "unsupported_action" {
			t.Fatalf("unsupported action %s = %d %s", body, w.Code, w.Body.String())
		}
	}
}

func TestClusterInstanceDeleteForwarding(t *testing.T) {
	password := v1Fixture(t)
	cluster := clusterApiFixture(t)
	router := federationRouter()
	server, captured := fakeFederationNode(t, map[string]http.HandlerFunc{
		"DELETE /api/v1/node/instances/uuid-1": jsonReply(map[string]interface{}{"code": 0, "message": "success"}),
	})
	injectNode(t, cluster, schema.ClusterNode{Name: "node-a", URL: server.URL, Token: "lst_node_a"})
	call := func(method, target, body string) *httptest.ResponseRecorder {
		return serveAPI(router, basicRequest(method, target, "admin", password, body))
	}

	w := call("DELETE", "http://lightstar/api/v1/cluster/instances/uuid-1?node=node-a", "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "success") {
		t.Fatalf("delete = %d %s", w.Code, w.Body.String())
	}
	request := nextCapturedRequest(t, captured)
	if request.Method != http.MethodDelete || request.Path != "/api/v1/node/instances/uuid-1" {
		t.Fatalf("forwarded request = %s %s", request.Method, request.Path)
	}
	if request.Body != "" || request.Auth != "Bearer lst_node_a" {
		t.Fatalf("forwarded request body/auth = %q / %q", request.Body, request.Auth)
	}

	w = call("DELETE", "http://lightstar/api/v1/cluster/instances/uuid-1", "")
	if w.Code != http.StatusBadRequest || decodeError(t, w.Body.String()).Error.Code != "ambiguous_node" {
		t.Fatalf("missing node = %d %s", w.Code, w.Body.String())
	}
	expectNoCapturedRequest(t, captured)
	w = call("DELETE", "http://lightstar/api/v1/cluster/instances/uuid-1?node=missing", "")
	if w.Code != http.StatusNotFound || decodeError(t, w.Body.String()).Error.Code != "node_not_found" {
		t.Fatalf("unknown node = %d %s", w.Code, w.Body.String())
	}

	// The local branch deletes through the shared delete implementation.
	fakeV1Lookup(t, map[string]*compute.Domain{
		"uuid-1": {Name: "web-1", UUID: "uuid-1"},
	})
	oldDelete := deleteInstance
	t.Cleanup(func() { deleteInstance = oldDelete })
	deleteInstance = func(dom *compute.Domain) (int, error) { return 0, nil }
	w = call("DELETE", "http://lightstar/api/v1/cluster/instances/uuid-1?node=localhost", "")
	if w.Code != http.StatusOK {
		t.Fatalf("local delete = %d %s", w.Code, w.Body.String())
	}
	deleteInstance = func(dom *compute.Domain) (int, error) {
		return http.StatusConflict, errors.New("guest must be inactive")
	}
	w = call("DELETE", "http://lightstar/api/v1/cluster/instances/uuid-1?node=localhost", "")
	if w.Code != http.StatusConflict || decodeError(t, w.Body.String()).Error.Code != "instance_delete_failed" {
		t.Fatalf("local delete failure = %d %s", w.Code, w.Body.String())
	}

	// A failed remote delete maps to 502.
	server, _ = fakeFederationNode(t, map[string]http.HandlerFunc{
		"DELETE /api/v1/node/instances/uuid-1": statusReply(http.StatusInternalServerError, "boom"),
	})
	injectNode(t, cluster, schema.ClusterNode{Name: "node-x", URL: server.URL, Token: "tok"})
	w = call("DELETE", "http://lightstar/api/v1/cluster/instances/uuid-1?node=node-x", "")
	if w.Code != http.StatusBadGateway || decodeError(t, w.Body.String()).Error.Code != "node_error" {
		t.Fatalf("remote delete error = %d %s", w.Code, w.Body.String())
	}

	injectNode(t, cluster, schema.ClusterNode{Name: "node-dead", URL: deadNodeURL(t), Token: "tok"})
	w = call("DELETE", "http://lightstar/api/v1/cluster/instances/uuid-1?node=node-dead", "")
	if w.Code != http.StatusServiceUnavailable || decodeError(t, w.Body.String()).Error.Code != "node_unavailable" {
		t.Fatalf("unreachable delete = %d %s", w.Code, w.Body.String())
	}
}

func TestClusterNetworksAggregation(t *testing.T) {
	password := v1Fixture(t)
	cluster := clusterApiFixture(t)
	router := federationRouter()
	networks := schema.ListNetwork{Items: []schema.Network{
		{Name: "net-b", Bridge: "br-b", State: "active"},
		{Name: "net-a", Bridge: "br-a", State: "inactive"},
	}}
	server, _ := fakeFederationNode(t, map[string]http.HandlerFunc{
		"GET /api/v1/node/networks": jsonReply(networks),
	})
	injectNode(t, cluster, schema.ClusterNode{
		Name: "node-a", URL: server.URL, Token: "lst_node_a",
		Status: schema.NodeStatus{State: schema.NodeStateReady},
	})
	call := func(target string) schema.ListClusterNetwork {
		t.Helper()
		w := serveAPI(router, basicRequest("GET", "http://lightstar"+target, "admin", password, ""))
		if w.Code != http.StatusOK {
			t.Fatalf("%s = %d %s", target, w.Code, w.Body.String())
		}
		var list schema.ListClusterNetwork
		if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
			t.Fatalf("decode %s: %v", target, err)
		}
		return list
	}

	// Filtering to the remote node is deterministic: no local libvirt call.
	filtered := call("/api/v1/cluster/networks?nodes=node-a")
	if filtered.Metadata.Partial || len(filtered.Errors) != 0 {
		t.Fatalf("filtered aggregate partial=%v errors=%+v", filtered.Metadata.Partial, filtered.Errors)
	}
	if len(filtered.Metadata.Nodes) != 1 || filtered.Metadata.Nodes[0].Node != "node-a" ||
		filtered.Metadata.Nodes[0].Result != "ok" || filtered.Metadata.Nodes[0].Items != 2 {
		t.Fatalf("filtered node results = %+v", filtered.Metadata.Nodes)
	}
	if len(filtered.Items) != 2 || filtered.Items[0].Node != "node-a" ||
		filtered.Items[0].Name != "net-a" || filtered.Items[1].Name != "net-b" {
		t.Fatalf("filtered networks = %+v", filtered.Items)
	}
	if filtered.Metadata.Total != 2 || filtered.Metadata.Size != 2 {
		t.Fatalf("filtered metadata = %+v", filtered.Metadata)
	}

	// The unfiltered read also includes the local node; a libvirt-less host
	// reports it as an error, which must surface as partial + errors.
	all := call("/api/v1/cluster/networks")
	if all.Metadata.Partial != (len(all.Errors) > 0) {
		t.Fatalf("partial = %v with errors %+v", all.Metadata.Partial, all.Errors)
	}
	var remote []schema.ClusterNetwork
	for _, item := range all.Items {
		if item.Node == "node-a" {
			remote = append(remote, item)
		}
	}
	if len(remote) != 2 || remote[0].Name != "net-a" || remote[1].Name != "net-b" {
		t.Fatalf("remote networks in aggregate = %+v", remote)
	}
	results := map[string]schema.ClusterNodeResult{}
	for _, result := range all.Metadata.Nodes {
		results[result.Node] = result
	}
	if local, ok := results[schema.LocalNodeName]; !ok || (local.Result != "ok" && local.Result != "error") {
		t.Fatalf("local node result = %+v, ok=%v", local, ok)
	}
	if nodeA := results["node-a"]; nodeA.Result != "ok" || nodeA.Items != 2 {
		t.Fatalf("node-a result = %+v", nodeA)
	}

	// Unreachable and legacy nodes are reported without a request.
	injectNode(t, cluster, schema.ClusterNode{Name: "node-u", URL: server.URL, Token: "tok"})
	for i := 0; i < 3; i++ {
		cluster.ObserveFailure("node-u", "down")
	}
	unreachable := call("/api/v1/cluster/networks?nodes=node-u")
	if !unreachable.Metadata.Partial || len(unreachable.Errors) != 1 ||
		unreachable.Errors[0].Code != "node_unavailable" || !unreachable.Errors[0].Retryable {
		t.Fatalf("unreachable aggregate = %+v", unreachable)
	}
	if len(unreachable.Items) != 0 || unreachable.Metadata.Nodes[0].Result != "unreachable" {
		t.Fatalf("unreachable items/results = %+v / %+v", unreachable.Items, unreachable.Metadata.Nodes)
	}

	injectNode(t, cluster, schema.ClusterNode{Name: "node-l", URL: server.URL, Token: "tok"})
	cluster.SetStatus("node-l", schema.NodeStatus{State: schema.NodeStateLegacy})
	legacy := call("/api/v1/cluster/networks?node=node-l")
	if len(legacy.Errors) != 1 || legacy.Errors[0].Code != "capability_missing" || legacy.Errors[0].Retryable {
		t.Fatalf("legacy aggregate = %+v", legacy.Errors)
	}
	if legacy.Metadata.Nodes[0].Result != "legacy" {
		t.Fatalf("legacy result = %+v", legacy.Metadata.Nodes)
	}

	// A failing remote node marks the aggregate partial without dropping the
	// healthy nodes above.
	server, _ = fakeFederationNode(t, map[string]http.HandlerFunc{
		"GET /api/v1/node/networks": statusReply(http.StatusInternalServerError, "boom"),
	})
	injectNode(t, cluster, schema.ClusterNode{Name: "node-e", URL: server.URL, Token: "tok"})
	failed := call("/api/v1/cluster/networks?nodes=node-e")
	if !failed.Metadata.Partial || len(failed.Errors) != 1 ||
		failed.Errors[0].Code != "node_error" || !failed.Errors[0].Retryable {
		t.Fatalf("failed aggregate = %+v", failed)
	}
	if len(failed.Items) != 0 || failed.Metadata.Nodes[0].Result != "node_error" {
		t.Fatalf("failed items/results = %+v / %+v", failed.Items, failed.Metadata.Nodes)
	}

	unknown := call("/api/v1/cluster/networks?nodes=missing")
	if unknown.Metadata.Partial || len(unknown.Items) != 0 || len(unknown.Metadata.Nodes) != 0 {
		t.Fatalf("unknown filter = %+v", unknown)
	}
}

func TestClusterNetworkActionForwarding(t *testing.T) {
	password := v1Fixture(t)
	cluster := clusterApiFixture(t)
	router := federationRouter()
	server, captured := fakeFederationNode(t, map[string]http.HandlerFunc{
		"POST /api/v1/node/networks/net-a/action": jsonReply(map[string]interface{}{"code": 0, "message": "success"}),
	})
	injectNode(t, cluster, schema.ClusterNode{Name: "node-a", URL: server.URL, Token: "lst_node_a"})
	call := func(target, body string) *httptest.ResponseRecorder {
		return serveAPI(router, basicRequest("POST", "http://lightstar"+target, "admin", password, body))
	}

	w := call("/api/v1/cluster/networks/net-a/action", `{"node":"node-a","action":"start"}`)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "success") {
		t.Fatalf("network action = %d %s", w.Code, w.Body.String())
	}
	request := nextCapturedRequest(t, captured)
	if request.Method != http.MethodPost || request.Path != "/api/v1/node/networks/net-a/action" {
		t.Fatalf("forwarded request = %s %s", request.Method, request.Path)
	}
	if request.Auth != "Bearer lst_node_a" || !strings.HasPrefix(request.ContentType, "application/json") {
		t.Fatalf("forwarded headers = %q / %q", request.Auth, request.ContentType)
	}
	var forwarded map[string]string
	if err := json.Unmarshal([]byte(request.Body), &forwarded); err != nil || forwarded["action"] != "start" || len(forwarded) != 1 {
		t.Fatalf("forwarded body = %q (%v)", request.Body, forwarded)
	}

	w = call("/api/v1/cluster/networks/net-a/action?node=node-a", `{"action":"stop"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("query node action = %d %s", w.Code, w.Body.String())
	}
	request = nextCapturedRequest(t, captured)
	if !strings.Contains(request.Body, `"action":"stop"`) {
		t.Fatalf("forwarded body = %q", request.Body)
	}

	w = call("/api/v1/cluster/networks/net-a/action", `{"action":"start"}`)
	if w.Code != http.StatusBadRequest || decodeError(t, w.Body.String()).Error.Code != "ambiguous_node" {
		t.Fatalf("missing node = %d %s", w.Code, w.Body.String())
	}
	expectNoCapturedRequest(t, captured)
	w = call("/api/v1/cluster/networks/net-a/action", `{"node":"missing","action":"start"}`)
	if w.Code != http.StatusNotFound || decodeError(t, w.Body.String()).Error.Code != "node_not_found" {
		t.Fatalf("unknown node = %d %s", w.Code, w.Body.String())
	}
	w = call("/api/v1/cluster/networks/net-a/action", `{"action":`)
	if w.Code != http.StatusBadRequest || decodeError(t, w.Body.String()).Error.Code != "invalid_body" {
		t.Fatalf("invalid body = %d %s", w.Code, w.Body.String())
	}

	server, _ = fakeFederationNode(t, map[string]http.HandlerFunc{
		"POST /api/v1/node/networks/net-a/action": statusReply(http.StatusInternalServerError, "boom"),
	})
	injectNode(t, cluster, schema.ClusterNode{Name: "node-x", URL: server.URL, Token: "tok"})
	w = call("/api/v1/cluster/networks/net-a/action", `{"node":"node-x","action":"start"}`)
	if w.Code != http.StatusBadGateway || decodeError(t, w.Body.String()).Error.Code != "node_error" {
		t.Fatalf("remote action error = %d %s", w.Code, w.Body.String())
	}

	injectNode(t, cluster, schema.ClusterNode{Name: "node-dead", URL: deadNodeURL(t), Token: "tok"})
	w = call("/api/v1/cluster/networks/net-a/action", `{"node":"node-dead","action":"start"}`)
	if w.Code != http.StatusServiceUnavailable || decodeError(t, w.Body.String()).Error.Code != "node_unavailable" {
		t.Fatalf("unreachable action = %d %s", w.Code, w.Body.String())
	}

	// The local branch has no libvirt here, so it fails inside the action
	// handler rather than succeeding.
	w = call("/api/v1/cluster/networks/net-a/action?node=localhost", `{"action":"start"}`)
	code := decodeError(t, w.Body.String()).Error.Code
	if w.Code != http.StatusInternalServerError || (code != "network_action_failed" && code != "network_not_found") {
		t.Fatalf("local action = %d %s", w.Code, w.Body.String())
	}
}

func TestClusterNetworkDeleteForwarding(t *testing.T) {
	password := v1Fixture(t)
	cluster := clusterApiFixture(t)
	router := federationRouter()
	server, captured := fakeFederationNode(t, map[string]http.HandlerFunc{
		"DELETE /api/v1/node/networks/net-a": jsonReply(map[string]interface{}{"code": 0, "message": "success"}),
	})
	injectNode(t, cluster, schema.ClusterNode{Name: "node-a", URL: server.URL, Token: "lst_node_a"})
	call := func(target string) *httptest.ResponseRecorder {
		return serveAPI(router, basicRequest("DELETE", "http://lightstar"+target, "admin", password, ""))
	}

	w := call("/api/v1/cluster/networks/net-a?node=node-a")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "success") {
		t.Fatalf("network delete = %d %s", w.Code, w.Body.String())
	}
	request := nextCapturedRequest(t, captured)
	if request.Method != http.MethodDelete || request.Path != "/api/v1/node/networks/net-a" || request.Body != "" {
		t.Fatalf("forwarded request = %s %s %q", request.Method, request.Path, request.Body)
	}

	w = call("/api/v1/cluster/networks/net-a")
	if w.Code != http.StatusBadRequest || decodeError(t, w.Body.String()).Error.Code != "ambiguous_node" {
		t.Fatalf("missing node = %d %s", w.Code, w.Body.String())
	}
	expectNoCapturedRequest(t, captured)
	w = call("/api/v1/cluster/networks/net-a?node=missing")
	if w.Code != http.StatusNotFound || decodeError(t, w.Body.String()).Error.Code != "node_not_found" {
		t.Fatalf("unknown node = %d %s", w.Code, w.Body.String())
	}

	injectNode(t, cluster, schema.ClusterNode{Name: "node-dead", URL: deadNodeURL(t), Token: "tok"})
	w = call("/api/v1/cluster/networks/net-a?node=node-dead")
	if w.Code != http.StatusServiceUnavailable || decodeError(t, w.Body.String()).Error.Code != "node_unavailable" {
		t.Fatalf("unreachable delete = %d %s", w.Code, w.Body.String())
	}

	// The local branch reports the libvirt failure as 500.
	w = call("/api/v1/cluster/networks/no-such-network-9f3a?node=localhost")
	if w.Code != http.StatusInternalServerError || decodeError(t, w.Body.String()).Error.Code != "network_delete_failed" {
		t.Fatalf("local delete = %d %s", w.Code, w.Body.String())
	}
}

func TestClusterDatastoreDeleteForwarding(t *testing.T) {
	password := v1Fixture(t)
	cluster := clusterApiFixture(t)
	router := federationRouter()
	server, captured := fakeFederationNode(t, map[string]http.HandlerFunc{
		"DELETE /api/v1/node/datastores/datastore@01": jsonReply(map[string]interface{}{"code": 0, "message": "success"}),
	})
	injectNode(t, cluster, schema.ClusterNode{Name: "node-a", URL: server.URL, Token: "lst_node_a"})
	call := func(target string) *httptest.ResponseRecorder {
		return serveAPI(router, basicRequest("DELETE", "http://lightstar"+target, "admin", password, ""))
	}

	w := call("/api/v1/cluster/datastores/datastore@01?node=node-a")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "success") {
		t.Fatalf("datastore delete = %d %s", w.Code, w.Body.String())
	}
	request := nextCapturedRequest(t, captured)
	if request.Method != http.MethodDelete || request.Path != "/api/v1/node/datastores/datastore@01" || request.Body != "" {
		t.Fatalf("forwarded request = %s %s %q", request.Method, request.Path, request.Body)
	}

	w = call("/api/v1/cluster/datastores/datastore@01")
	if w.Code != http.StatusBadRequest || decodeError(t, w.Body.String()).Error.Code != "ambiguous_node" {
		t.Fatalf("missing node = %d %s", w.Code, w.Body.String())
	}
	expectNoCapturedRequest(t, captured)
	w = call("/api/v1/cluster/datastores/datastore@01?node=missing")
	if w.Code != http.StatusNotFound || decodeError(t, w.Body.String()).Error.Code != "node_not_found" {
		t.Fatalf("unknown node = %d %s", w.Code, w.Body.String())
	}

	injectNode(t, cluster, schema.ClusterNode{Name: "node-dead", URL: deadNodeURL(t), Token: "tok"})
	w = call("/api/v1/cluster/datastores/datastore@01?node=node-dead")
	if w.Code != http.StatusServiceUnavailable || decodeError(t, w.Body.String()).Error.Code != "node_unavailable" {
		t.Fatalf("unreachable delete = %d %s", w.Code, w.Body.String())
	}

	// The local branch has no libvirt here, so the pool lookup fails.
	w = call("/api/v1/cluster/datastores/datastore@01?node=localhost")
	code := decodeError(t, w.Body.String()).Error.Code
	if w.Code != http.StatusNotFound && w.Code != http.StatusInternalServerError {
		t.Fatalf("local delete = %d %s", w.Code, w.Body.String())
	}
	if code != "datastore_not_found" && code != "datastore_delete_failed" {
		t.Fatalf("local delete code = %q", code)
	}
}

func TestClusterDatastoreVolumeDeleteForwarding(t *testing.T) {
	password := v1Fixture(t)
	cluster := clusterApiFixture(t)
	router := federationRouter()
	server, captured := fakeFederationNode(t, map[string]http.HandlerFunc{
		"DELETE /api/v1/node/datastores/datastore@01/volumes/vol-1":      jsonReply(map[string]interface{}{"code": 0, "message": "success"}),
		"DELETE /api/v1/node/datastores/datastore@01/volumes/nested.img": jsonReply(map[string]interface{}{"code": 0, "message": "success"}),
		"GET /api/v1/node/datastores/datastore@01/volumes": jsonReply(schema.Volumes{Items: []schema.Volume{
			{Name: "nested.img", Type: "file", Capacity: 1024, Allocation: 512},
		}}),
	})
	injectNode(t, cluster, schema.ClusterNode{Name: "node-a", URL: server.URL, Token: "lst_node_a"})
	call := func(target string) *httptest.ResponseRecorder {
		return serveAPI(router, basicRequest("DELETE", "http://lightstar"+target, "admin", password, ""))
	}

	w := call("/api/v1/cluster/datastores/datastore@01/volumes/vol-1?node=node-a")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "success") {
		t.Fatalf("volume delete = %d %s", w.Code, w.Body.String())
	}
	request := nextCapturedRequest(t, captured)
	if request.Method != http.MethodDelete ||
		request.Path != "/api/v1/node/datastores/datastore@01/volumes/vol-1" || request.Body != "" {
		t.Fatalf("forwarded request = %s %s %q", request.Method, request.Path, request.Body)
	}

	// A nested directory is forwarded as ?directory=..., for both listing and
	// deletion. The manager must not flatten it into the volume name.
	w = serveAPI(router, basicRequest("GET",
		"http://lightstar/api/v1/cluster/datastores/datastore@01/volumes?node=node-a&directory=dir-1",
		"admin", password, ""))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "nested.img") {
		t.Fatalf("directory list = %d %s", w.Code, w.Body.String())
	}
	request = nextCapturedRequest(t, captured)
	if request.Method != http.MethodGet || request.Path != "/api/v1/node/datastores/datastore@01/volumes" ||
		request.RawQuery != "directory=dir-1" {
		t.Fatalf("forwarded directory list = %s %s?%s", request.Method, request.Path, request.RawQuery)
	}
	w = call("/api/v1/cluster/datastores/datastore@01/volumes/nested.img?node=node-a&directory=dir-1")
	if w.Code != http.StatusOK {
		t.Fatalf("nested delete = %d %s", w.Code, w.Body.String())
	}
	request = nextCapturedRequest(t, captured)
	if request.Method != http.MethodDelete ||
		request.Path != "/api/v1/node/datastores/datastore@01/volumes/nested.img" ||
		request.RawQuery != "directory=dir-1" {
		t.Fatalf("forwarded nested delete = %s %s?%s", request.Method, request.Path, request.RawQuery)
	}

	w = call("/api/v1/cluster/datastores/datastore@01/volumes/vol-1")
	if w.Code != http.StatusBadRequest || decodeError(t, w.Body.String()).Error.Code != "ambiguous_node" {
		t.Fatalf("missing node = %d %s", w.Code, w.Body.String())
	}
	expectNoCapturedRequest(t, captured)
	w = call("/api/v1/cluster/datastores/datastore@01/volumes/vol-1?node=missing")
	if w.Code != http.StatusNotFound || decodeError(t, w.Body.String()).Error.Code != "node_not_found" {
		t.Fatalf("unknown node = %d %s", w.Code, w.Body.String())
	}

	injectNode(t, cluster, schema.ClusterNode{Name: "node-dead", URL: deadNodeURL(t), Token: "tok"})
	w = call("/api/v1/cluster/datastores/datastore@01/volumes/vol-1?node=node-dead")
	if w.Code != http.StatusServiceUnavailable || decodeError(t, w.Body.String()).Error.Code != "node_unavailable" {
		t.Fatalf("unreachable delete = %d %s", w.Code, w.Body.String())
	}

	// The local branch has no libvirt here, so the pool lookup fails.
	w = call("/api/v1/cluster/datastores/datastore@01/volumes/vol-1?node=localhost")
	code := decodeError(t, w.Body.String()).Error.Code
	if w.Code != http.StatusNotFound && w.Code != http.StatusInternalServerError {
		t.Fatalf("local delete = %d %s", w.Code, w.Body.String())
	}
	if code != "volume_not_found" && code != "volume_delete_failed" {
		t.Fatalf("local delete code = %q", code)
	}
}

func TestClusterDatastoresAggregation(t *testing.T) {
	password := v1Fixture(t)
	cluster := clusterApiFixture(t)
	router := federationRouter()
	datastores := schema.ListDataStore{Items: []schema.DataStore{
		{Name: "pool-b", Type: "dir"},
		{Name: "pool-a", Type: "dir"},
	}}
	server, _ := fakeFederationNode(t, map[string]http.HandlerFunc{
		"GET /api/v1/node/datastores": jsonReply(datastores),
	})
	injectNode(t, cluster, schema.ClusterNode{Name: "node-a", URL: server.URL, Token: "lst_node_a"})
	call := func(target string) schema.ListClusterDataStore {
		t.Helper()
		w := serveAPI(router, basicRequest("GET", "http://lightstar"+target, "admin", password, ""))
		if w.Code != http.StatusOK {
			t.Fatalf("%s = %d %s", target, w.Code, w.Body.String())
		}
		var list schema.ListClusterDataStore
		if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
			t.Fatalf("decode %s: %v", target, err)
		}
		return list
	}

	filtered := call("/api/v1/cluster/datastores?nodes=node-a")
	if filtered.Metadata.Partial || len(filtered.Errors) != 0 {
		t.Fatalf("filtered datastores partial=%v errors=%+v", filtered.Metadata.Partial, filtered.Errors)
	}
	if len(filtered.Items) != 2 || filtered.Items[0].Node != "node-a" ||
		filtered.Items[0].Name != "pool-a" || filtered.Items[1].Name != "pool-b" {
		t.Fatalf("filtered datastores = %+v", filtered.Items)
	}
	if len(filtered.Metadata.Nodes) != 1 || filtered.Metadata.Nodes[0].Result != "ok" ||
		filtered.Metadata.Nodes[0].Items != 2 {
		t.Fatalf("filtered results = %+v", filtered.Metadata.Nodes)
	}

	all := call("/api/v1/cluster/datastores")
	if all.Metadata.Partial != (len(all.Errors) > 0) {
		t.Fatalf("partial = %v with errors %+v", all.Metadata.Partial, all.Errors)
	}
	remote := 0
	for _, item := range all.Items {
		if item.Node == "node-a" {
			remote++
		}
	}
	if remote != 2 {
		t.Fatalf("remote datastores = %d in %+v", remote, all.Items)
	}
	var nodeAResult *schema.ClusterNodeResult
	for index := range all.Metadata.Nodes {
		if all.Metadata.Nodes[index].Node == "node-a" {
			nodeAResult = &all.Metadata.Nodes[index]
		}
	}
	if nodeAResult == nil || nodeAResult.Result != "ok" || nodeAResult.Items != 2 {
		t.Fatalf("node-a result = %+v", nodeAResult)
	}
}

func TestGuestActionWhitelist(t *testing.T) {
	for _, action := range []string{"start", "shutdown", "reset", "suspend", "resume", "destroy", "undefine"} {
		if !guestActionAllowed(action) {
			t.Fatalf("action %q is not allowed", action)
		}
	}
	for _, action := range []string{"", "Start", "reboot", "delete", " start"} {
		if guestActionAllowed(action) {
			t.Fatalf("action %q is allowed", action)
		}
	}

	dom := &compute.Domain{Name: "web-1", UUID: "uuid-1"}
	for _, action := range []string{"", "reboot", "Start"} {
		if err := applyInstanceAction(dom, action); !errors.Is(err, errUnsupportedAction) {
			t.Fatalf("applyInstanceAction(%q) = %v", action, err)
		}
	}
}
