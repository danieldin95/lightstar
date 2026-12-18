package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/danieldin95/lightstar/pkg/compute"
	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
)

// nodeScopeToken creates an API token with exactly the given node scopes.
func nodeScopeToken(t *testing.T, password, name string, scopes ...string) string {
	t.Helper()
	body, err := json.Marshal(struct {
		Name   string   `json:"name"`
		Scopes []string `json:"scopes"`
	}{Name: name, Scopes: scopes})
	if err != nil {
		t.Fatal(err)
	}
	return createToken(t, v1Router(), password, string(body)).Token
}

// requireNodeAllowed fails when the request was rejected by the scope layer.
func requireNodeAllowed(t *testing.T, w *httptest.ResponseRecorder, label string) {
	t.Helper()
	if w.Code == http.StatusUnauthorized || w.Code == http.StatusForbidden {
		t.Fatalf("%s was denied: %d %s", label, w.Code, w.Body.String())
	}
}

func TestNodeManageScopeAllowed(t *testing.T) {
	password := v1Fixture(t)
	router := federationRouter()

	instancesR := nodeScopeToken(t, password, "instances-r", "node:instances:r")
	instancesRW := nodeScopeToken(t, password, "instances-rw", "node:instances:rw")
	networksR := nodeScopeToken(t, password, "networks-r", "node:networks:r")
	networksRW := nodeScopeToken(t, password, "networks-rw", "node:networks:rw")
	datastoresR := nodeScopeToken(t, password, "datastores-r", "node:datastores:r")
	factsOnly := nodeScopeToken(t, password, "facts-only", "node:facts:r")

	endpoints := []struct {
		label    string
		method   string
		path     string
		body     string
		token    string
		deniedBy string // a token without the endpoint scope
	}{
		{"instance get", "GET", "/api/v1/node/instances/uuid-1", "", instancesR, factsOnly},
		{"instance action", "POST", "/api/v1/node/instances/uuid-1/action", `{"action":"bogus"}`, instancesRW, instancesR},
		{"instance delete", "DELETE", "/api/v1/node/instances/uuid-1", "", instancesRW, instancesR},
		{"networks list", "GET", "/api/v1/node/networks", "", networksR, factsOnly},
		{"network action", "POST", "/api/v1/node/networks/net-a/action", `{"action":"bogus"}`, networksRW, networksR},
		{"network delete", "DELETE", "/api/v1/node/networks/ls-missing-net-9f3a", "", networksRW, networksR},
		{"datastores list", "GET", "/api/v1/node/datastores", "", datastoresR, factsOnly},
	}
	for _, endpoint := range endpoints {
		target := "http://lightstar" + endpoint.path

		w := serveAPI(router, httptest.NewRequest(endpoint.method, target, strings.NewReader(endpoint.body)))
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("%s anonymous = %d %s", endpoint.label, w.Code, w.Body.String())
		}

		w = serveAPI(router, basicRequest(endpoint.method, target, "bob", "bob-secret", endpoint.body))
		if w.Code != http.StatusForbidden || decodeError(t, w.Body.String()).Error.Code != "forbidden" {
			t.Fatalf("%s guest = %d %s", endpoint.label, w.Code, w.Body.String())
		}

		w = serveAPI(router, bearerRequest(endpoint.method, target, endpoint.deniedBy))
		envelope := decodeError(t, w.Body.String())
		if w.Code != http.StatusForbidden || envelope.Error.Code != "forbidden" ||
			!strings.Contains(envelope.Error.Message, "token scope") {
			t.Fatalf("%s missing scope = %d %s", endpoint.label, w.Code, w.Body.String())
		}

		w = serveAPI(router, bearerRequest(endpoint.method, target, endpoint.token))
		requireNodeAllowed(t, w, endpoint.label)
	}
}

func TestNodeInstanceIncludesAutomationMeta(t *testing.T) {
	password := automationFixture(t)
	router := federationRouter()
	fakeV1Lookup(t, map[string]*compute.Domain{
		"uuid-1": {Name: "tt", UUID: "uuid-1"},
	})
	if err := service.SERVICE.Meta.Set(service.InstanceMeta{
		Name: "tt", Owner: "bob", Labels: map[string]string{EnvironmentLabel: "tt-worker"},
	}); err != nil {
		t.Fatal(err)
	}
	w := serveAPI(router, basicRequest("GET", "http://lightstar/api/v1/node/instances/uuid-1", "admin", password, ""))
	if w.Code != http.StatusOK {
		t.Fatalf("get instance = %d %s", w.Code, w.Body.String())
	}
	var instance schema.Instance
	if err := json.Unmarshal(w.Body.Bytes(), &instance); err != nil {
		t.Fatalf("decode instance: %v", err)
	}
	if instance.Owner != "bob" || instance.Labels[EnvironmentLabel] != "tt-worker" {
		t.Fatalf("instance metadata = %+v", instance)
	}
}

func TestNodeInstanceEndpoints(t *testing.T) {
	password := v1Fixture(t)
	router := federationRouter()
	fakeV1Lookup(t, map[string]*compute.Domain{
		"uuid-1": {Name: "web-1", UUID: "uuid-1"},
	})
	admin := func(method, target, body string) *httptest.ResponseRecorder {
		return serveAPI(router, basicRequest(method, target, "admin", password, body))
	}

	w := admin("GET", "http://lightstar/api/v1/node/instances/uuid-1", "")
	if w.Code != http.StatusOK {
		t.Fatalf("get instance = %d %s", w.Code, w.Body.String())
	}
	var instance schema.Instance
	if err := json.Unmarshal(w.Body.Bytes(), &instance); err != nil {
		t.Fatalf("decode instance: %v", err)
	}
	if instance.Name != "web-1" || instance.UUID != "uuid-1" {
		t.Fatalf("instance = %+v", instance)
	}

	w = admin("GET", "http://lightstar/api/v1/node/instances/missing", "")
	if w.Code != http.StatusNotFound || decodeError(t, w.Body.String()).Error.Code != "instance_not_found" {
		t.Fatalf("missing instance = %d %s", w.Code, w.Body.String())
	}

	// Actions outside the whitelist are rejected before libvirt is touched.
	w = admin("POST", "http://lightstar/api/v1/node/instances/uuid-1/action", `{"action":"reboot"}`)
	if w.Code != http.StatusBadRequest || decodeError(t, w.Body.String()).Error.Code != "unsupported_action" {
		t.Fatalf("unknown action = %d %s", w.Code, w.Body.String())
	}
	w = admin("POST", "http://lightstar/api/v1/node/instances/uuid-1/action", `{}`)
	if w.Code != http.StatusBadRequest || decodeError(t, w.Body.String()).Error.Code != "unsupported_action" {
		t.Fatalf("empty action = %d %s", w.Code, w.Body.String())
	}
	w = admin("POST", "http://lightstar/api/v1/node/instances/uuid-1/action", `{"action":`)
	if w.Code != http.StatusBadRequest || decodeError(t, w.Body.String()).Error.Code != "invalid_body" {
		t.Fatalf("invalid body = %d %s", w.Code, w.Body.String())
	}

	// Deletion uses the shared delete implementation.
	oldDelete := deleteInstance
	t.Cleanup(func() { deleteInstance = oldDelete })
	deleteInstance = func(dom *compute.Domain) (int, error) { return 0, nil }
	w = admin("DELETE", "http://lightstar/api/v1/node/instances/uuid-1", "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "success") {
		t.Fatalf("delete instance = %d %s", w.Code, w.Body.String())
	}
	deleteInstance = func(dom *compute.Domain) (int, error) {
		return http.StatusConflict, errors.New("guest must be inactive")
	}
	w = admin("DELETE", "http://lightstar/api/v1/node/instances/uuid-1", "")
	if w.Code != http.StatusConflict || decodeError(t, w.Body.String()).Error.Code != "instance_active" {
		t.Fatalf("delete failure = %d %s", w.Code, w.Body.String())
	}

	w = admin("DELETE", "http://lightstar/api/v1/node/instances/missing", "")
	if w.Code != http.StatusNotFound || decodeError(t, w.Body.String()).Error.Code != "instance_not_found" {
		t.Fatalf("delete missing instance = %d %s", w.Code, w.Body.String())
	}
}

func TestNodeNetworkEndpoints(t *testing.T) {
	password := v1Fixture(t)
	router := federationRouter()
	admin := func(method, target, body string) *httptest.ResponseRecorder {
		return serveAPI(router, basicRequest(method, target, "admin", password, body))
	}

	// Listing needs libvirt; without it the handler reports a clean 500.
	w := admin("GET", "http://lightstar/api/v1/node/networks", "")
	if w.Code == http.StatusOK {
		var list schema.ListNetwork
		if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
			t.Fatalf("decode networks: %v", err)
		}
	} else if w.Code != http.StatusInternalServerError ||
		decodeError(t, w.Body.String()).Error.Code != "network_list_failed" {
		t.Fatalf("network list = %d %s", w.Code, w.Body.String())
	}

	w = admin("POST", "http://lightstar/api/v1/node/networks/net-a/action", `{"action":`)
	if w.Code != http.StatusBadRequest || decodeError(t, w.Body.String()).Error.Code != "invalid_body" {
		t.Fatalf("invalid action body = %d %s", w.Code, w.Body.String())
	}

	// Without libvirt the network is unknown; a host with libvirt reports the
	// same action as unsupported. Both are acceptable failures here.
	w = admin("POST", "http://lightstar/api/v1/node/networks/net-a/action", `{"action":"bogus"}`)
	envelope := decodeError(t, w.Body.String())
	switch w.Code {
	case http.StatusInternalServerError:
		if envelope.Error.Code != "network_action_failed" {
			t.Fatalf("network action error = %d %s", w.Code, w.Body.String())
		}
	case http.StatusNotFound:
		if envelope.Error.Code != "network_not_found" {
			t.Fatalf("network action error = %d %s", w.Code, w.Body.String())
		}
	case http.StatusBadRequest:
		if envelope.Error.Code != "unsupported_action" {
			t.Fatalf("network action error = %d %s", w.Code, w.Body.String())
		}
	default:
		t.Fatalf("network action = %d %s", w.Code, w.Body.String())
	}

	w = admin("DELETE", "http://lightstar/api/v1/node/networks/ls-missing-net-9f3a", "")
	if w.Code != http.StatusInternalServerError || decodeError(t, w.Body.String()).Error.Code != "network_delete_failed" {
		t.Fatalf("network delete = %d %s", w.Code, w.Body.String())
	}
}

func TestNodeDatastoresEndpoint(t *testing.T) {
	password := v1Fixture(t)
	router := federationRouter()

	w := serveAPI(router, basicRequest("GET", "http://lightstar/api/v1/node/datastores", "admin", password, ""))
	if w.Code == http.StatusOK {
		var list schema.ListDataStore
		if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
			t.Fatalf("decode datastores: %v", err)
		}
		return
	}
	if w.Code != http.StatusInternalServerError ||
		decodeError(t, w.Body.String()).Error.Code != "datastore_list_failed" {
		t.Fatalf("datastore list = %d %s", w.Code, w.Body.String())
	}
}

func TestNodeDatastoreDelete(t *testing.T) {
	password := v1Fixture(t)
	router := federationRouter()
	target := "http://lightstar/api/v1/node/datastores/missing-pool-9f3a"

	// Without libvirt the pool cannot be resolved; the handler still reports a
	// clean failure instead of a panic or a silent success.
	w := serveAPI(router, basicRequest("DELETE", target, "admin", password, ""))
	code := decodeError(t, w.Body.String()).Error.Code
	if w.Code != http.StatusNotFound && w.Code != http.StatusInternalServerError {
		t.Fatalf("datastore delete = %d %s", w.Code, w.Body.String())
	}
	if code != "datastore_not_found" && code != "datastore_delete_failed" {
		t.Fatalf("datastore delete code = %q", code)
	}

	// Reading a datastore does not authorise its removal.
	readToken := nodeScopeToken(t, password, "node-datastores-r", service.ScopeNodeDatastoresR)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, bearerRequest(http.MethodDelete, target, readToken))
	if w.Code != http.StatusForbidden {
		t.Fatalf("read-only delete = %d %s", w.Code, w.Body.String())
	}
	envelope := decodeError(t, w.Body.String())
	if envelope.Error.Code != "forbidden" ||
		!strings.Contains(envelope.Error.Message, service.ScopeNodeDatastoresRW) {
		t.Fatalf("read-only delete error = %+v", envelope.Error)
	}

	// The write scope reaches the handler (and then fails on the missing pool).
	rwToken := nodeScopeToken(t, password, "node-datastores-rw", service.ScopeNodeDatastoresRW)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, bearerRequest(http.MethodDelete, target, rwToken))
	if w.Code == http.StatusForbidden {
		t.Fatalf("write-scope delete rejected: %s", w.Body.String())
	}
}

func TestNodeDatastoreVolumeDelete(t *testing.T) {
	password := v1Fixture(t)
	router := federationRouter()
	target := "http://lightstar/api/v1/node/datastores/missing-pool-9f3a/volumes/vol-1"

	// Without libvirt the pool cannot be resolved; the handler reports a clean
	// failure instead of a panic or a silent success.
	w := serveAPI(router, basicRequest("DELETE", target, "admin", password, ""))
	code := decodeError(t, w.Body.String()).Error.Code
	if w.Code != http.StatusNotFound && w.Code != http.StatusInternalServerError {
		t.Fatalf("volume delete = %d %s", w.Code, w.Body.String())
	}
	if code != "volume_not_found" && code != "volume_delete_failed" {
		t.Fatalf("volume delete code = %q", code)
	}

	// Reading datastores does not authorise removing their volumes.
	readToken := nodeScopeToken(t, password, "node-datastores-r", service.ScopeNodeDatastoresR)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, bearerRequest(http.MethodDelete, target, readToken))
	if w.Code != http.StatusForbidden {
		t.Fatalf("read-only volume delete = %d %s", w.Code, w.Body.String())
	}
	envelope := decodeError(t, w.Body.String())
	if envelope.Error.Code != "forbidden" ||
		!strings.Contains(envelope.Error.Message, service.ScopeNodeDatastoresRW) {
		t.Fatalf("read-only volume delete error = %+v", envelope.Error)
	}

	// The write scope reaches the handler (and then fails on the missing pool).
	rwToken := nodeScopeToken(t, password, "node-datastores-rw", service.ScopeNodeDatastoresRW)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, bearerRequest(http.MethodDelete, target, rwToken))
	if w.Code == http.StatusForbidden {
		t.Fatalf("write-scope volume delete rejected: %s", w.Body.String())
	}
}

func TestNodeRequestJSONForwarding(t *testing.T) {
	instance := schema.Instance{UUID: "uuid-1", Name: "web-1"}
	server, captured := fakeFederationNode(t, map[string]http.HandlerFunc{
		"GET /api/v1/node/instances/uuid-1":         jsonReply(instance),
		"POST /api/v1/node/instances/uuid-1/action": jsonReply(map[string]interface{}{"code": 0}),
		"DELETE /api/v1/node/instances/uuid-1":      statusReply(http.StatusOK, "not json"),
	})
	node := schema.ClusterNode{URL: server.URL, Token: "lst_structural"}

	var got schema.Instance
	if err := nodeGetJSON(node, "/api/v1/node/instances/uuid-1", &got); err != nil {
		t.Fatalf("nodeGetJSON: %v", err)
	}
	if got.Name != "web-1" || got.UUID != "uuid-1" {
		t.Fatalf("decoded instance = %+v", got)
	}
	request := nextCapturedRequest(t, captured)
	if request.Method != http.MethodGet || request.Body != "" || request.Auth != "Bearer lst_structural" {
		t.Fatalf("GET forwarding = %+v", request)
	}

	if err := nodeRequestJSON(node, http.MethodPost, "/api/v1/node/instances/uuid-1/action",
		map[string]string{"action": "start"}, nil); err != nil {
		t.Fatalf("POST forwarding: %v", err)
	}
	request = nextCapturedRequest(t, captured)
	if request.Method != http.MethodPost || request.Body != `{"action":"start"}` {
		t.Fatalf("POST forwarding = %+v", request)
	}
	if !strings.HasPrefix(request.ContentType, "application/json") {
		t.Fatalf("POST content type = %q", request.ContentType)
	}

	// A nil out means the response body is drained without decoding.
	if err := nodeRequestJSON(node, http.MethodDelete, "/api/v1/node/instances/uuid-1", nil, nil); err != nil {
		t.Fatalf("DELETE forwarding: %v", err)
	}
	request = nextCapturedRequest(t, captured)
	if request.Method != http.MethodDelete || request.Body != "" {
		t.Fatalf("DELETE forwarding = %+v", request)
	}

	// Non-GET failures use the same probe classification as reads.
	server, _ = fakeFederationNode(t, map[string]http.HandlerFunc{
		"POST /api/v1/node/instances/uuid-1/action": statusReply(http.StatusInternalServerError, "boom"),
	})
	node = schema.ClusterNode{URL: server.URL, Token: "lst_structural"}
	err := nodeRequestJSON(node, http.MethodPost, "/api/v1/node/instances/uuid-1/action",
		map[string]string{"action": "start"}, nil)
	if probe := asProbeError(err); probe.code != "node_error" {
		t.Fatalf("POST failure code = %+v", probe)
	}
	err = nodeRequestJSON(schema.ClusterNode{URL: deadNodeURL(t)}, http.MethodDelete,
		"/api/v1/node/instances/uuid-1", nil, nil)
	if err == nil {
		t.Fatal("DELETE to a dead node returned no error")
	}
	if probe := asProbeError(err); probe.code != "node_unavailable" {
		t.Fatalf("DELETE unreachable code = %+v", probe)
	}
}
