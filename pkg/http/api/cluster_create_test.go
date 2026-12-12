package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
)

// catalogFixture installs a small deterministic template/image catalog and
// restores the previous one when the test ends.
func catalogFixture(t *testing.T) {
	t.Helper()
	oldTemplates, oldImages := service.SERVICE.Templates, service.SERVICE.Images
	t.Cleanup(func() {
		service.SERVICE.Templates, service.SERVICE.Images = oldTemplates, oldImages
	})
	service.SERVICE.Templates = &service.Templates{Items: map[string]*schema.Template{
		"tpl-b": {Name: "tpl-b", Version: "v2"},
		"tpl-a": {Name: "tpl-a", Version: "v1"},
	}}
	service.SERVICE.Images = &service.Images{Items: map[string]*schema.Image{
		"img-b": {Name: "img-b", Format: "qcow2"},
		"img-a": {Name: "img-a", Format: "raw"},
	}}
}

func decodeNodeTemplates(t *testing.T, w *httptest.ResponseRecorder) schema.ListTemplate {
	t.Helper()
	if w.Code != http.StatusOK {
		t.Fatalf("templates = %d %s", w.Code, w.Body.String())
	}
	var list schema.ListTemplate
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode templates: %v", err)
	}
	return list
}

func decodeNodeImages(t *testing.T, w *httptest.ResponseRecorder) schema.ListImage {
	t.Helper()
	if w.Code != http.StatusOK {
		t.Fatalf("images = %d %s", w.Code, w.Body.String())
	}
	var list schema.ListImage
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode images: %v", err)
	}
	return list
}

func TestNodeCatalogEndpoints(t *testing.T) {
	password := v1Fixture(t)
	catalogFixture(t)
	router := federationRouter()
	catalogToken := nodeScopeToken(t, password, "catalog-r", service.ScopeNodeCatalogR)
	factsToken := nodeScopeToken(t, password, "facts-r", service.ScopeNodeFactsR)

	endpoints := []string{"/api/v1/node/templates", "/api/v1/node/images"}
	for _, path := range endpoints {
		target := "http://lightstar" + path

		w := serveAPI(router, httptest.NewRequest("GET", target, nil))
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("%s anonymous = %d %s", path, w.Code, w.Body.String())
		}
		w = serveAPI(router, basicRequest("GET", target, "bob", "bob-secret", ""))
		if w.Code != http.StatusForbidden {
			t.Fatalf("%s guest = %d %s", path, w.Code, w.Body.String())
		}
		w = serveAPI(router, bearerRequest("GET", target, factsToken))
		if envelope := decodeError(t, w.Body.String()); w.Code != http.StatusForbidden ||
			!strings.Contains(envelope.Error.Message, "token scope") {
			t.Fatalf("%s missing scope = %d %s", path, w.Code, w.Body.String())
		}
		w = serveAPI(router, basicRequest("GET", target, "admin", password, ""))
		if w.Code != http.StatusOK {
			t.Fatalf("%s admin = %d %s", path, w.Code, w.Body.String())
		}
		w = serveAPI(router, bearerRequest("GET", target, catalogToken))
		if w.Code != http.StatusOK {
			t.Fatalf("%s catalog token = %d %s", path, w.Code, w.Body.String())
		}
	}

	templates := decodeNodeTemplates(t, serveAPI(router, basicRequest("GET", "http://lightstar/api/v1/node/templates", "admin", password, "")))
	if len(templates.Items) != 2 || templates.Items[0].Name != "tpl-a" || templates.Items[1].Name != "tpl-b" {
		t.Fatalf("templates = %+v", templates)
	}
	if templates.Total != 2 {
		t.Fatalf("template total = %d", templates.Total)
	}
	images := decodeNodeImages(t, serveAPI(router, basicRequest("GET", "http://lightstar/api/v1/node/images", "admin", password, "")))
	if len(images.Items) != 2 || images.Items[0].Name != "img-a" || images.Items[1].Name != "img-b" {
		t.Fatalf("images = %+v", images)
	}
	if images.Total != 2 {
		t.Fatalf("image total = %d", images.Total)
	}
}

func TestNodeCreateEndpoints(t *testing.T) {
	password := v1Fixture(t)
	router := federationRouter()
	instancesRW := nodeScopeToken(t, password, "instances-rw", service.ScopeNodeInstancesRW)
	instancesR := nodeScopeToken(t, password, "instances-r", service.ScopeNodeInstancesR)
	networksRW := nodeScopeToken(t, password, "networks-rw", service.ScopeNodeNetworksRW)
	networksR := nodeScopeToken(t, password, "networks-r", service.ScopeNodeNetworksR)
	admin := func(method, path, body string) *httptest.ResponseRecorder {
		return serveAPI(router, basicRequest(method, "http://lightstar"+path, "admin", password, body))
	}

	// Malformed bodies are rejected before any work is attempted.
	w := admin("POST", "/api/v1/node/instances", `{"name":`)
	if w.Code != http.StatusBadRequest || decodeError(t, w.Body.String()).Error.Code != "invalid_body" {
		t.Fatalf("instance invalid body = %d %s", w.Code, w.Body.String())
	}
	w = admin("POST", "/api/v1/node/networks", `{"name":`)
	if w.Code != http.StatusBadRequest || decodeError(t, w.Body.String()).Error.Code != "invalid_body" {
		t.Fatalf("network invalid body = %d %s", w.Code, w.Body.String())
	}

	// Request-local validation fails deterministically without libvirt.
	w = admin("POST", "/api/v1/node/instances", `{"name":"../escape"}`)
	if w.Code != http.StatusBadRequest || decodeError(t, w.Body.String()).Error.Code != "instance_create_failed" {
		t.Fatalf("invalid guest name = %d %s", w.Code, w.Body.String())
	}
	w = admin("POST", "/api/v1/node/networks", `{}`)
	if w.Code != http.StatusBadRequest || decodeError(t, w.Body.String()).Error.Code != "network_create_failed" {
		t.Fatalf("missing network name = %d %s", w.Code, w.Body.String())
	}

	// Guests are never allowed; the write scope must be carried by a token.
	w = serveAPI(router, basicRequest("POST", "http://lightstar/api/v1/node/instances", "bob", "bob-secret", `{"name":"web-1"}`))
	if w.Code != http.StatusForbidden {
		t.Fatalf("guest instance create = %d %s", w.Code, w.Body.String())
	}
	w = serveAPI(router, bearerRequest("POST", "http://lightstar/api/v1/node/instances", instancesR))
	if w.Code != http.StatusForbidden {
		t.Fatalf("read token instance create = %d %s", w.Code, w.Body.String())
	}
	w = serveAPI(router, bearerRequest("POST", "http://lightstar/api/v1/node/networks", networksR))
	if w.Code != http.StatusForbidden {
		t.Fatalf("read token network create = %d %s", w.Code, w.Body.String())
	}

	// The write tokens reach the handlers (validation still fails).
	w = serveAPI(router, bearerRequestPOST("http://lightstar/api/v1/node/instances", instancesRW, `{}`))
	if w.Code != http.StatusBadRequest || decodeError(t, w.Body.String()).Error.Code != "instance_create_failed" {
		t.Fatalf("write token instance create = %d %s", w.Code, w.Body.String())
	}
	w = serveAPI(router, bearerRequestPOST("http://lightstar/api/v1/node/networks", networksRW, `{}`))
	if w.Code != http.StatusBadRequest || decodeError(t, w.Body.String()).Error.Code != "network_create_failed" {
		t.Fatalf("write token network create = %d %s", w.Code, w.Body.String())
	}
}

// bearerRequestPOST is bearerRequest with a request body.
func bearerRequestPOST(target, token, body string) *http.Request {
	req := httptest.NewRequest("POST", target, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	return req
}

func TestNodeRequestJSONAccepts201(t *testing.T) {
	server, captured := fakeFederationNode(t, map[string]http.HandlerFunc{
		"POST /api/v1/node/instances": statusReply(http.StatusCreated,
			`{"uuid":"uuid-201","name":"web-201"}`),
	})
	node := schema.ClusterNode{URL: server.URL, Token: "lst_create_token"}

	// A 201 is a success and its body is decoded into out.
	var created schema.Instance
	if err := nodeRequestJSON(node, http.MethodPost, "/api/v1/node/instances",
		schema.Instance{Name: "web-201"}, &created); err != nil {
		t.Fatalf("201 decode: %v", err)
	}
	if created.UUID != "uuid-201" || created.Name != "web-201" {
		t.Fatalf("decoded instance = %+v", created)
	}
	request := nextCapturedRequest(t, captured)
	if request.Method != http.MethodPost || request.Path != "/api/v1/node/instances" {
		t.Fatalf("forwarded request = %s %s", request.Method, request.Path)
	}
	if !strings.Contains(request.Body, `"name":"web-201"`) {
		t.Fatalf("forwarded body = %q", request.Body)
	}

	// A 201 with a nil out is drained without error.
	if err := nodeRequestJSON(node, http.MethodPost, "/api/v1/node/instances",
		schema.Instance{Name: "web-202"}, nil); err != nil {
		t.Fatalf("201 nil out: %v", err)
	}
}

func TestClusterCatalogAggregation(t *testing.T) {
	password := v1Fixture(t)
	catalogFixture(t)
	cluster := clusterApiFixture(t)
	router := federationRouter()
	remoteTemplates := schema.ListTemplate{Items: []schema.Template{
		{Name: "remote-tpl-b", Version: "v2"},
		{Name: "remote-tpl-a", Version: "v1"},
	}}
	remoteImages := schema.ListImage{Items: []schema.Image{
		{Name: "remote-img-b", Format: "qcow2"},
		{Name: "remote-img-a", Format: "raw"},
	}}
	server, _ := fakeFederationNode(t, map[string]http.HandlerFunc{
		"GET /api/v1/node/templates": jsonReply(remoteTemplates),
		"GET /api/v1/node/images":    jsonReply(remoteImages),
	})
	injectNode(t, cluster, schema.ClusterNode{
		Name: "node-a", URL: server.URL, Token: "lst_node_a",
		Status: schema.NodeStatus{State: schema.NodeStateReady},
	})
	call := func(path string) *httptest.ResponseRecorder {
		return serveAPI(router, basicRequest("GET", "http://lightstar"+path, "admin", password, ""))
	}

	// Remote-only reads are deterministic.
	w := call("/api/v1/cluster/templates?nodes=node-a")
	if w.Code != http.StatusOK {
		t.Fatalf("templates = %d %s", w.Code, w.Body.String())
	}
	var templates schema.ListClusterTemplate
	if err := json.Unmarshal(w.Body.Bytes(), &templates); err != nil {
		t.Fatalf("decode cluster templates: %v", err)
	}
	if templates.Metadata.Partial || len(templates.Errors) != 0 {
		t.Fatalf("filtered templates partial=%v errors=%+v", templates.Metadata.Partial, templates.Errors)
	}
	if len(templates.Items) != 2 || templates.Items[0].Node != "node-a" ||
		templates.Items[0].Name != "remote-tpl-a" || templates.Items[1].Name != "remote-tpl-b" {
		t.Fatalf("cluster templates = %+v", templates.Items)
	}
	if len(templates.Metadata.Nodes) != 1 || templates.Metadata.Nodes[0].Result != "ok" ||
		templates.Metadata.Nodes[0].Items != 2 {
		t.Fatalf("template node results = %+v", templates.Metadata.Nodes)
	}

	w = call("/api/v1/cluster/images?nodes=node-a")
	if w.Code != http.StatusOK {
		t.Fatalf("images = %d %s", w.Code, w.Body.String())
	}
	var images schema.ListClusterImage
	if err := json.Unmarshal(w.Body.Bytes(), &images); err != nil {
		t.Fatalf("decode cluster images: %v", err)
	}
	if images.Metadata.Partial || len(images.Items) != 2 || images.Items[0].Name != "remote-img-a" ||
		images.Items[0].Node != "node-a" {
		t.Fatalf("cluster images = %+v", images)
	}

	// The local catalog is aggregated too.
	w = call("/api/v1/cluster/templates?nodes=localhost")
	var localTemplates schema.ListClusterTemplate
	if err := json.Unmarshal(w.Body.Bytes(), &localTemplates); err != nil {
		t.Fatalf("decode local templates: %v", err)
	}
	if localTemplates.Metadata.Partial || len(localTemplates.Items) != 2 ||
		localTemplates.Items[0].Node != schema.LocalNodeName ||
		localTemplates.Items[0].Name != "tpl-a" || localTemplates.Items[1].Name != "tpl-b" {
		t.Fatalf("local templates = %+v", localTemplates)
	}

	// The unfiltered read merges both catalogues and keeps per-node outcomes.
	w = call("/api/v1/cluster/templates")
	var all schema.ListClusterTemplate
	if err := json.Unmarshal(w.Body.Bytes(), &all); err != nil {
		t.Fatalf("decode all templates: %v", err)
	}
	if all.Metadata.Partial != (len(all.Errors) > 0) {
		t.Fatalf("partial = %v with errors %+v", all.Metadata.Partial, all.Errors)
	}
	if len(all.Items) != 4 {
		t.Fatalf("aggregated templates = %+v", all.Items)
	}
	results := map[string]schema.ClusterNodeResult{}
	for _, result := range all.Metadata.Nodes {
		results[result.Node] = result
	}
	if local := results[schema.LocalNodeName]; local.Result != "ok" || local.Items != 2 {
		t.Fatalf("local result = %+v", local)
	}
	if remote := results["node-a"]; remote.Result != "ok" || remote.Items != 2 {
		t.Fatalf("remote result = %+v", remote)
	}

	// A failing remote catalogue marks the response partial.
	server, _ = fakeFederationNode(t, map[string]http.HandlerFunc{
		"GET /api/v1/node/templates": statusReply(http.StatusInternalServerError, "boom"),
	})
	injectNode(t, cluster, schema.ClusterNode{Name: "node-err", URL: server.URL, Token: "tok"})
	w = call("/api/v1/cluster/templates?nodes=node-err")
	var failed schema.ListClusterTemplate
	if err := json.Unmarshal(w.Body.Bytes(), &failed); err != nil {
		t.Fatalf("decode failed templates: %v", err)
	}
	if !failed.Metadata.Partial || len(failed.Errors) != 1 ||
		failed.Errors[0].Code != "node_error" || !failed.Errors[0].Retryable {
		t.Fatalf("failed templates = %+v", failed)
	}
	if len(failed.Items) != 0 || failed.Metadata.Nodes[0].Result != "node_error" {
		t.Fatalf("failed items/results = %+v / %+v", failed.Items, failed.Metadata.Nodes)
	}
}

func TestClusterCreateInstanceForwarding(t *testing.T) {
	password := v1Fixture(t)
	cluster := clusterApiFixture(t)
	router := federationRouter()
	server, captured := fakeFederationNode(t, map[string]http.HandlerFunc{
		"POST /api/v1/node/instances": statusReply(http.StatusCreated,
			`{"uuid":"uuid-1","name":"web-1","state":"running"}`),
	})
	injectNode(t, cluster, schema.ClusterNode{Name: "node-a", URL: server.URL, Token: "lst_node_a"})
	call := func(target, body string) *httptest.ResponseRecorder {
		return serveAPI(router, basicRequest("POST", "http://lightstar"+target, "admin", password, body))
	}

	// The embedded Instance must survive JSON decoding and be forwarded with
	// instance fields only (the manager-only node field is not sent to nodes).
	body := `{"node":"node-a","name":"web-1","description":"demo","maxCpu":2,` +
		`"maxMem":2097152,"template":"tpl-a","labels":{"env":"test"}}`
	w := call("/api/v1/cluster/instances", body)
	if w.Code != http.StatusCreated {
		t.Fatalf("cluster create = %d %s", w.Code, w.Body.String())
	}
	var created schema.ClusterInstance
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode created instance: %v", err)
	}
	if created.Node != "node-a" || created.Name != "web-1" || created.UUID != "uuid-1" {
		t.Fatalf("created instance = %+v", created)
	}

	request := nextCapturedRequest(t, captured)
	if request.Method != http.MethodPost || request.Path != "/api/v1/node/instances" {
		t.Fatalf("forwarded request = %s %s", request.Method, request.Path)
	}
	if request.Auth != "Bearer lst_node_a" || !strings.HasPrefix(request.ContentType, "application/json") {
		t.Fatalf("forwarded headers = %q / %q", request.Auth, request.ContentType)
	}
	var forwarded map[string]interface{}
	if err := json.Unmarshal([]byte(request.Body), &forwarded); err != nil {
		t.Fatalf("forwarded body %q: %v", request.Body, err)
	}
	if _, hasNode := forwarded["node"]; hasNode {
		t.Fatalf("node field leaked into the node request: %v", forwarded)
	}
	var forwardedInstance schema.Instance
	if err := json.Unmarshal([]byte(request.Body), &forwardedInstance); err != nil {
		t.Fatalf("decode forwarded instance: %v", err)
	}
	if forwardedInstance.Name != "web-1" || forwardedInstance.Description != "demo" ||
		forwardedInstance.MaxCpu != 2 || forwardedInstance.MaxMem != 2097152 ||
		forwardedInstance.Template != "tpl-a" || forwardedInstance.Labels["env"] != "test" {
		t.Fatalf("forwarded embedded instance = %+v", forwardedInstance)
	}

	// The node may also be provided as a query parameter.
	w = call("/api/v1/cluster/instances?node=node-a", `{"name":"web-2"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("query node create = %d %s", w.Code, w.Body.String())
	}
	request = nextCapturedRequest(t, captured)
	if !strings.Contains(request.Body, `"name":"web-2"`) {
		t.Fatalf("forwarded body = %q", request.Body)
	}

	w = call("/api/v1/cluster/instances", `{"name":"web-3"}`)
	if w.Code != http.StatusBadRequest || decodeError(t, w.Body.String()).Error.Code != "ambiguous_node" {
		t.Fatalf("missing node = %d %s", w.Code, w.Body.String())
	}
	expectNoCapturedRequest(t, captured)
	w = call("/api/v1/cluster/instances", `{"node":"missing","name":"web-3"}`)
	if w.Code != http.StatusNotFound || decodeError(t, w.Body.String()).Error.Code != "node_not_found" {
		t.Fatalf("unknown node = %d %s", w.Code, w.Body.String())
	}
	w = call("/api/v1/cluster/instances", `{"node":`)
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
		// POST 404 is an operation failure, not a legacy read surface.
		{"missing operation", http.StatusNotFound, http.StatusBadGateway, "node_error"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			server, _ := fakeFederationNode(t, map[string]http.HandlerFunc{
				"POST /api/v1/node/instances": statusReply(c.status, "boom"),
			})
			injectNode(t, cluster, schema.ClusterNode{Name: "node-x", URL: server.URL, Token: "tok"})
			w := serveAPI(router, basicRequest("POST", "http://lightstar/api/v1/cluster/instances",
				"admin", password, `{"node":"node-x","name":"web-1"}`))
			if w.Code != c.wantStatus || decodeError(t, w.Body.String()).Error.Code != c.wantCode {
				t.Fatalf("%s = %d %s", c.name, w.Code, w.Body.String())
			}
		})
	}

	injectNode(t, cluster, schema.ClusterNode{Name: "node-dead", URL: deadNodeURL(t), Token: "tok"})
	w = call("/api/v1/cluster/instances", `{"node":"node-dead","name":"web-1"}`)
	if w.Code != http.StatusServiceUnavailable || decodeError(t, w.Body.String()).Error.Code != "node_unavailable" {
		t.Fatalf("unreachable create = %d %s", w.Code, w.Body.String())
	}
}

func TestClusterCreateNetworkForwarding(t *testing.T) {
	password := v1Fixture(t)
	cluster := clusterApiFixture(t)
	router := federationRouter()
	server, captured := fakeFederationNode(t, map[string]http.HandlerFunc{
		"POST /api/v1/node/networks": statusReply(http.StatusCreated, `{"name":"net-a"}`),
	})
	injectNode(t, cluster, schema.ClusterNode{Name: "node-a", URL: server.URL, Token: "lst_node_a"})
	call := func(body string) *httptest.ResponseRecorder {
		return serveAPI(router, basicRequest("POST", "http://lightstar/api/v1/cluster/networks", "admin", password, body))
	}

	body := `{"node":"node-a","name":"net-a","bridge":"br0","mode":"nat",` +
		`"address":"10.10.0.1","netmask":"255.255.255.0"}`
	w := call(body)
	if w.Code != http.StatusCreated {
		t.Fatalf("cluster create network = %d %s", w.Code, w.Body.String())
	}
	var created schema.ClusterNetwork
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode created network: %v", err)
	}
	if created.Node != "node-a" || created.Name != "net-a" || created.Bridge != "br0" {
		t.Fatalf("created network = %+v", created)
	}

	request := nextCapturedRequest(t, captured)
	if request.Method != http.MethodPost || request.Path != "/api/v1/node/networks" {
		t.Fatalf("forwarded request = %s %s", request.Method, request.Path)
	}
	var forwarded map[string]interface{}
	if err := json.Unmarshal([]byte(request.Body), &forwarded); err != nil {
		t.Fatalf("forwarded body %q: %v", request.Body, err)
	}
	if _, hasNode := forwarded["node"]; hasNode {
		t.Fatalf("node field leaked into the node request: %v", forwarded)
	}
	var forwardedNetwork schema.Network
	if err := json.Unmarshal([]byte(request.Body), &forwardedNetwork); err != nil {
		t.Fatalf("decode forwarded network: %v", err)
	}
	if forwardedNetwork.Name != "net-a" || forwardedNetwork.Bridge != "br0" ||
		forwardedNetwork.Mode != "nat" || forwardedNetwork.Address != "10.10.0.1" {
		t.Fatalf("forwarded embedded network = %+v", forwardedNetwork)
	}

	w = call(`{"name":"net-b"}`)
	if w.Code != http.StatusBadRequest || decodeError(t, w.Body.String()).Error.Code != "ambiguous_node" {
		t.Fatalf("missing node = %d %s", w.Code, w.Body.String())
	}
	expectNoCapturedRequest(t, captured)
	w = call(`{"node":"missing","name":"net-b"}`)
	if w.Code != http.StatusNotFound || decodeError(t, w.Body.String()).Error.Code != "node_not_found" {
		t.Fatalf("unknown node = %d %s", w.Code, w.Body.String())
	}
	w = call(`{"node":`)
	if w.Code != http.StatusBadRequest || decodeError(t, w.Body.String()).Error.Code != "invalid_body" {
		t.Fatalf("invalid body = %d %s", w.Code, w.Body.String())
	}

	server, _ = fakeFederationNode(t, map[string]http.HandlerFunc{
		"POST /api/v1/node/networks": statusReply(http.StatusInternalServerError, "boom"),
	})
	injectNode(t, cluster, schema.ClusterNode{Name: "node-x", URL: server.URL, Token: "tok"})
	w = call(`{"node":"node-x","name":"net-b"}`)
	if w.Code != http.StatusBadGateway || decodeError(t, w.Body.String()).Error.Code != "node_error" {
		t.Fatalf("remote network create = %d %s", w.Code, w.Body.String())
	}
}

func TestPolarStarLocalNodeDisabled(t *testing.T) {
	password := v1Fixture(t)
	cluster := clusterApiFixture(t)
	router := federationRouter()
	injectNode(t, cluster, schema.ClusterNode{
		Name: "node-a", URL: "https://10.0.0.5:10010", Token: "lst_node_a",
		Status: schema.NodeStatus{State: schema.NodeStateReady},
	})
	oldEnabled := localNodeEnabled
	t.Cleanup(func() { SetLocalNodeEnabled(oldEnabled) })
	call := func(method, path, body string) *httptest.ResponseRecorder {
		return serveAPI(router, basicRequest(method, "http://lightstar"+path, "admin", password, body))
	}

	// The standalone PolarStar manager has no in-process localhost node.
	SetLocalNodeEnabled(false)

	w := call("GET", "/api/v1/nodes", "")
	if w.Code != http.StatusOK {
		t.Fatalf("nodes = %d %s", w.Code, w.Body.String())
	}
	var nodes schema.ListNode
	if err := json.Unmarshal(w.Body.Bytes(), &nodes); err != nil {
		t.Fatalf("decode nodes: %v", err)
	}
	if len(nodes.Items) != 1 || nodes.Items[0].Name != "node-a" {
		t.Fatalf("nodes without localhost = %+v", nodes.Items)
	}
	if nodes.Metadata.Total != 1 || nodes.Metadata.Size != 1 {
		t.Fatalf("nodes metadata = %+v", nodes.Metadata)
	}

	w = call("GET", "/api/v1/cluster/health", "")
	var health schema.ClusterHealth
	if err := json.Unmarshal(w.Body.Bytes(), &health); err != nil {
		t.Fatalf("decode health: %v", err)
	}
	if len(health.Nodes) != 1 || health.Nodes[0].Name != "node-a" {
		t.Fatalf("health without localhost = %+v", health.Nodes)
	}

	w = call("GET", "/api/v1/nodes/localhost", "")
	if w.Code != http.StatusNotFound || decodeError(t, w.Body.String()).Error.Code != "node_not_found" {
		t.Fatalf("local node view = %d %s", w.Code, w.Body.String())
	}

	w = call("POST", "/api/v1/cluster/instances", `{"node":"localhost","name":"web-1"}`)
	if w.Code != http.StatusNotFound || decodeError(t, w.Body.String()).Error.Code != "node_not_found" {
		t.Fatalf("local instance create = %d %s", w.Code, w.Body.String())
	}
	w = call("POST", "/api/v1/cluster/networks", `{"node":"localhost","name":"net-a"}`)
	if w.Code != http.StatusNotFound || decodeError(t, w.Body.String()).Error.Code != "node_not_found" {
		t.Fatalf("local network create = %d %s", w.Code, w.Body.String())
	}

	// Aggregations skip the in-process node entirely.
	w = call("GET", "/api/v1/cluster/instances?nodes=localhost", "")
	var instances schema.ListClusterInstance
	if err := json.Unmarshal(w.Body.Bytes(), &instances); err != nil {
		t.Fatalf("decode instances: %v", err)
	}
	if len(instances.Items) != 0 || len(instances.Metadata.Nodes) != 0 || instances.Metadata.Partial {
		t.Fatalf("local aggregation with localhost disabled = %+v", instances)
	}
	w = call("GET", "/api/v1/cluster/templates?nodes=localhost", "")
	var templates schema.ListClusterTemplate
	if err := json.Unmarshal(w.Body.Bytes(), &templates); err != nil {
		t.Fatalf("decode templates: %v", err)
	}
	if len(templates.Items) != 0 || len(templates.Metadata.Nodes) != 0 {
		t.Fatalf("local catalogue with localhost disabled = %+v", templates)
	}

	// Restoring the embedded-dashboard mode brings localhost back.
	SetLocalNodeEnabled(true)
	w = call("GET", "/api/v1/nodes", "")
	if err := json.Unmarshal(w.Body.Bytes(), &nodes); err != nil {
		t.Fatalf("decode restored nodes: %v", err)
	}
	if len(nodes.Items) != 2 || nodes.Items[0].Name != schema.LocalNodeName ||
		nodes.Items[1].Name != "node-a" {
		t.Fatalf("restored nodes = %+v", nodes.Items)
	}
	w = call("GET", "/api/v1/cluster/health", "")
	if err := json.Unmarshal(w.Body.Bytes(), &health); err != nil {
		t.Fatalf("decode restored health: %v", err)
	}
	if len(health.Nodes) != 2 || health.Nodes[0].Name != schema.LocalNodeName {
		t.Fatalf("restored health = %+v", health.Nodes)
	}
	w = call("GET", "/api/v1/nodes/localhost", "")
	if w.Code != http.StatusOK {
		t.Fatalf("restored local node view = %d %s", w.Code, w.Body.String())
	}
	w = call("GET", "/api/v1/cluster/instances?nodes=localhost", "")
	if err := json.Unmarshal(w.Body.Bytes(), &instances); err != nil {
		t.Fatalf("decode restored instances: %v", err)
	}
	if len(instances.Metadata.Nodes) != 1 || instances.Metadata.Nodes[0].Node != schema.LocalNodeName ||
		instances.Metadata.Nodes[0].Result != "ok" {
		t.Fatalf("restored local aggregation = %+v", instances.Metadata.Nodes)
	}
}
