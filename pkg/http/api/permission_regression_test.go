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

func addRegressionUser(t *testing.T, name string) {
	t.Helper()
	if err := service.SERVICE.Users.Add(&schema.User{
		Name:     name,
		Type:     "guest",
		Password: name + "-secret",
	}); err != nil {
		t.Fatalf("add user %s: %v", name, err)
	}
}

// TestProxyCollectionGetRejectsNameFilter pins the #1 regression: the node
// collection handlers ignore ?name=, so the manager must not treat a named
// collection GET as an item read and let the node return every owner's rows.
func TestProxyCollectionGetRejectsNameFilter(t *testing.T) {
	password := v1Fixture(t)
	cluster := clusterApiFixture(t)
	owners := clusterOwnersFixture(t)

	for _, item := range []struct{ kind, id, name string }{
		{clusterResourceSecret, "key-bob", "key-bob"},
		{clusterResourceTemplate, "tpl-bob", "tpl-bob"},
		{clusterResourceInstance, "uuid-bob", "bob-guest"},
	} {
		if err := owners.SetResourceVisibility(item.kind, "node-a", item.id, item.name, "bob", false, "test"); err != nil {
			t.Fatal(err)
		}
	}

	server, captured := fakeFederationNode(t, map[string]http.HandlerFunc{
		"GET /api/v1/secret": func(w http.ResponseWriter, r *http.Request) {
			writeTestJSON(t, w, schema.ListSecret{Items: []schema.Secret{
				{Name: "key-bob", Owner: "bob"},
				{Name: "key-admin", Owner: "admin"},
			}})
		},
		"GET /api/v1/secret/key-bob": func(w http.ResponseWriter, r *http.Request) {
			writeTestJSON(t, w, schema.Secret{Name: "key-bob", Owner: "bob"})
		},
		"POST /api/v1/secret": func(w http.ResponseWriter, r *http.Request) {
			var body struct {
				Name string `json:"name"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			writeTestJSON(t, w, schema.Secret{Name: body.Name, Owner: "bob"})
		},
		"GET /api/v1/template": func(w http.ResponseWriter, r *http.Request) {
			writeTestJSON(t, w, schema.ListTemplate{Items: []schema.Template{
				{Name: "tpl-bob", Owner: "bob"},
				{Name: "tpl-admin", Owner: "admin"},
			}})
		},
		"GET /api/v1/template/tpl-bob": func(w http.ResponseWriter, r *http.Request) {
			writeTestJSON(t, w, schema.Template{Name: "tpl-bob", Owner: "bob"})
		},
		"GET /api/v1/instance": func(w http.ResponseWriter, r *http.Request) {
			writeTestJSON(t, w, schema.ListInstance{Items: []schema.Instance{
				{UUID: "uuid-bob", Name: "bob-guest", Owner: "bob"},
				{UUID: "uuid-admin", Name: "admin-guest", Owner: "admin"},
			}})
		},
		"GET /api/v1/instance/uuid-bob": func(w http.ResponseWriter, r *http.Request) {
			writeTestJSON(t, w, schema.Instance{UUID: "uuid-bob", Name: "bob-guest", Owner: "bob"})
		},
	})
	injectNode(t, cluster, schema.ClusterNode{
		Name: "node-a", URL: server.URL, Token: "lst_proxy_regression",
		Status: schema.NodeStatus{State: schema.NodeStateReady},
	})

	router := tokenRoleRouter(true)
	Cluster{}.Router(router)

	bobOwnerAdmin := createTokenAsAdmin(t, router, password,
		`{"name":"bob-owner-admin","user":"bob","scopes":["owner-admin"]}`)
	bobClusterRead := createTokenAsAdmin(t, router, password,
		`{"name":"bob-cluster-read","user":"bob","scopes":["cluster:r"]}`)
	adminToken := createTokenAsAdmin(t, router, password,
		`{"name":"admin-scope","scopes":["admin"]}`)

	proxyPath := func(target string) string {
		return "/api/v1/nodes/node-a/proxy/api/v1/" + target
	}
	call := func(method, path, token, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		var req *http.Request
		if token == "" {
			req = basicRequest(method, "http://lightstar"+path, "admin", password, body)
		} else {
			req = bearerTokenRequest(method, "http://lightstar"+path, token, body)
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		w := serveAPI(router, req)
		if w.Code != want {
			t.Fatalf("%s %s = %d, want %d: %s", method, path, w.Code, want, w.Body.String())
		}
		return w
	}
	expectFiltered := func(w *httptest.ResponseRecorder) {
		t.Helper()
		envelope := decodeError(t, w.Body.String())
		if envelope.Error.Code != "forbidden" ||
			envelope.Error.Message != "use the filtered cluster resource endpoint" {
			t.Fatalf("collection denial = %+v", envelope.Error)
		}
	}

	// An administrator session still sees the raw collection; so does an
	// admin-scope token, matching the existing proxy behavior.
	w := call(http.MethodGet, proxyPath("secret"), "", "", http.StatusOK)
	if !strings.Contains(w.Body.String(), "key-admin") {
		t.Fatalf("admin collection = %s", w.Body.String())
	}
	if got := nextCapturedRequest(t, captured); got.Method != http.MethodGet || got.Path != "/api/v1/secret" {
		t.Fatalf("admin forwarded request = %s %s", got.Method, got.Path)
	}
	w = call(http.MethodGet, proxyPath("secret"), adminToken.Token, "", http.StatusOK)
	if !strings.Contains(w.Body.String(), "key-admin") {
		t.Fatalf("admin token collection = %s", w.Body.String())
	}
	if got := nextCapturedRequest(t, captured); got.Path != "/api/v1/secret" {
		t.Fatalf("admin token forwarded request = %s %s", got.Method, got.Path)
	}

	// An owner-visible ?name= must not turn the collection GET into an item
	// read: secret, template and instance collections are all rejected before
	// any node request, for both owner-admin and cluster:r tokens.
	for _, token := range []string{bobOwnerAdmin.Token, bobClusterRead.Token} {
		for _, target := range []string{
			"secret?name=key-bob",
			"template?name=tpl-bob",
			"instance?name=uuid-bob",
			"secret",
			"template",
			"instance",
		} {
			expectFiltered(call(http.MethodGet, proxyPath(target), token, "", http.StatusForbidden))
		}
		expectFiltered(call(http.MethodHead, proxyPath("secret?name=key-bob"), token, "", http.StatusForbidden))
	}
	expectNoCapturedRequest(t, captured)

	// Legitimate item reads keep working for both token shapes.
	w = call(http.MethodGet, proxyPath("secret/key-bob"), bobOwnerAdmin.Token, "", http.StatusOK)
	if !strings.Contains(w.Body.String(), "key-bob") {
		t.Fatalf("owner item read = %s", w.Body.String())
	}
	if got := nextCapturedRequest(t, captured); got.Method != http.MethodGet || got.Path != "/api/v1/secret/key-bob" {
		t.Fatalf("owner item forwarded = %s %s", got.Method, got.Path)
	}
	call(http.MethodGet, proxyPath("template/tpl-bob"), bobClusterRead.Token, "", http.StatusOK)
	if got := nextCapturedRequest(t, captured); got.Method != http.MethodGet || got.Path != "/api/v1/template/tpl-bob" {
		t.Fatalf("cluster item forwarded = %s %s", got.Method, got.Path)
	}

	// Collection POST creates keep their owner-body check and owner recording.
	call(http.MethodPost, proxyPath("secret"), bobOwnerAdmin.Token,
		`{"name":"key-created","owner":"bob"}`, http.StatusOK)
	if got := nextCapturedRequest(t, captured); got.Method != http.MethodPost || got.Path != "/api/v1/secret" {
		t.Fatalf("create forwarded = %s %s", got.Method, got.Path)
	}
	if record, ok := owners.GetResource(clusterResourceSecret, "node-a", "key-created"); !ok || record.Owner != "bob" {
		t.Fatalf("created owner = %+v, ok=%v", record, ok)
	}
	call(http.MethodPost, proxyPath("secret"), bobOwnerAdmin.Token,
		`{"name":"key-created-empty"}`, http.StatusOK)
	if got := nextCapturedRequest(t, captured); got.Method != http.MethodPost || got.Path != "/api/v1/secret" {
		t.Fatalf("empty owner create forwarded = %s %s", got.Method, got.Path)
	}
	if record, ok := owners.GetResource(clusterResourceSecret, "node-a", "key-created-empty"); !ok || record.Owner != "bob" {
		t.Fatalf("empty owner create = %+v, ok=%v", record, ok)
	}
	call(http.MethodPost, proxyPath("secret"), bobOwnerAdmin.Token,
		`{"name":"key-other","owner":"admin"}`, http.StatusForbidden)
	if _, ok := owners.GetResource(clusterResourceSecret, "node-a", "key-other"); ok {
		t.Fatal("rejected create recorded an owner")
	}
	expectNoCapturedRequest(t, captured)
}

// TestClusterGuestPublicReadOnly pins the #3 regression: public visibility is
// read-only. A non-owner token may read another owner's public guest, but typed
// action and delete must behave like the private guest (404 instance_not_found).
func TestClusterGuestPublicReadOnly(t *testing.T) {
	password := v1Fixture(t)
	cluster := clusterApiFixture(t)
	owners := clusterOwnersFixture(t)
	addRegressionUser(t, "carol")

	instances := map[string]schema.Instance{
		"uuid-public": {UUID: "uuid-public", Name: "public-guest", Owner: "bob", State: "running"},
		"uuid-bob":    {UUID: "uuid-bob", Name: "bob-guest", Owner: "bob", State: "running"},
		"uuid-admin":  {UUID: "uuid-admin", Name: "admin-guest", Owner: "admin", State: "running"},
	}
	for _, item := range []struct {
		id, name, owner string
		public          bool
	}{
		{"uuid-public", "public-guest", "bob", true},
		{"uuid-bob", "bob-guest", "bob", false},
		{"uuid-admin", "admin-guest", "admin", false},
	} {
		if err := owners.SetResourceVisibility(clusterResourceInstance, "node-a",
			item.id, item.name, item.owner, item.public, "test"); err != nil {
			t.Fatal(err)
		}
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		const prefix = "/api/v1/node/instances/"
		if !strings.HasPrefix(r.URL.Path, prefix) {
			http.NotFound(w, r)
			return
		}
		rest := strings.TrimPrefix(r.URL.Path, prefix)
		if strings.HasSuffix(rest, "/action") {
			if r.Method == http.MethodPost {
				statusReply(http.StatusOK, "{}")(w, r)
				return
			}
			http.NotFound(w, r)
			return
		}
		item, exists := instances[rest]
		switch {
		case r.Method == http.MethodGet && exists:
			writeTestJSON(t, w, item)
		case r.Method == http.MethodDelete && exists:
			statusReply(http.StatusOK, "{}")(w, r)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	injectNode(t, cluster, schema.ClusterNode{
		Name: "node-a", URL: server.URL, Token: "lst_guest_regression",
		Status: schema.NodeStatus{State: schema.NodeStateReady},
	})

	router := tokenRoleRouter(true)
	Cluster{}.Router(router)

	carolOwnerAdmin := createTokenAsAdmin(t, router, password,
		`{"name":"carol-owner-admin","user":"carol","scopes":["owner-admin"]}`)
	carolGuestRW := createTokenAsAdmin(t, router, password,
		`{"name":"carol-guest-rw","user":"carol","scopes":["guest:rw"]}`)
	bobOwnerAdmin := createTokenAsAdmin(t, router, password,
		`{"name":"bob-owner-admin","user":"bob","scopes":["owner-admin"]}`)

	callToken := func(token, method, path, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		req := bearerTokenRequest(method, "http://lightstar"+path, token, body)
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		w := serveAPI(router, req)
		if w.Code != want {
			t.Fatalf("%s %s = %d, want %d: %s", method, path, w.Code, want, w.Body.String())
		}
		return w
	}
	callSession := func(method, path, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		req := basicRequest(method, "http://lightstar"+path, "admin", password, body)
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		w := serveAPI(router, req)
		if w.Code != want {
			t.Fatalf("admin %s %s = %d, want %d: %s", method, path, w.Code, want, w.Body.String())
		}
		return w
	}
	expectNotFound := func(w *httptest.ResponseRecorder) {
		t.Helper()
		envelope := decodeError(t, w.Body.String())
		if envelope.Error.Code != "instance_not_found" {
			t.Fatalf("hidden guest = %d %+v", w.Code, envelope.Error)
		}
	}
	const actionBody = `{"node":"node-a","action":"start"}`

	// Carol's tokens can read bob's public guest but cannot act on or delete
	// it; bob's private guest stays hidden on every method.
	for _, token := range []string{carolOwnerAdmin.Token, carolGuestRW.Token} {
		w := callToken(token, http.MethodGet, "/api/v1/cluster/instances/uuid-public?node=node-a", "", http.StatusOK)
		if !strings.Contains(w.Body.String(), "public-guest") {
			t.Fatalf("public read = %s", w.Body.String())
		}
		expectNotFound(callToken(token, http.MethodPost,
			"/api/v1/cluster/instances/uuid-public/action", actionBody, http.StatusNotFound))
		expectNotFound(callToken(token, http.MethodDelete,
			"/api/v1/cluster/instances/uuid-public?node=node-a", "", http.StatusNotFound))
		expectNotFound(callToken(token, http.MethodGet,
			"/api/v1/cluster/instances/uuid-bob?node=node-a", "", http.StatusNotFound))
		expectNotFound(callToken(token, http.MethodPost,
			"/api/v1/cluster/instances/uuid-bob/action", actionBody, http.StatusNotFound))
		expectNotFound(callToken(token, http.MethodDelete,
			"/api/v1/cluster/instances/uuid-bob?node=node-a", "", http.StatusNotFound))
	}

	// The owner keeps write access to its own public and private guests.
	callToken(bobOwnerAdmin.Token, http.MethodPost,
		"/api/v1/cluster/instances/uuid-public/action", actionBody, http.StatusOK)
	callToken(bobOwnerAdmin.Token, http.MethodPost,
		"/api/v1/cluster/instances/uuid-bob/action", actionBody, http.StatusOK)
	callToken(bobOwnerAdmin.Token, http.MethodDelete,
		"/api/v1/cluster/instances/uuid-bob?node=node-a", "", http.StatusOK)

	// The administrator session is still allowed to write any guest.
	callSession(http.MethodPost, "/api/v1/cluster/instances/uuid-public/action", actionBody, http.StatusOK)
	callSession(http.MethodDelete, "/api/v1/cluster/instances/uuid-public?node=node-a", "", http.StatusOK)
}

// TestNodeTokenRequiresNodeVisibility pins the #4 regression: /nodes/{node}/token
// must enforce the same node visibility as /nodes/{node}, so hidden identities
// cannot read the service token metadata.
func TestNodeTokenRequiresNodeVisibility(t *testing.T) {
	password := v1Fixture(t)
	cluster := clusterApiFixture(t)
	_ = clusterOwnersFixture(t)

	token := schema.ListToken{
		Id:     "tok-1",
		Name:   "polarstar-node",
		User:   "admin",
		Scopes: []string{"node:identity:r", "node:facts:r"},
		Groups: []string{"node-service"},
	}
	server, captured := fakeFederationNode(t, map[string]http.HandlerFunc{
		"GET /api/v1/token/self": jsonReply(token),
	})
	injectNode(t, cluster, schema.ClusterNode{
		Name: "node-a", URL: server.URL, Token: "lst_token_regression",
		Status: schema.NodeStatus{State: schema.NodeStateReady},
	})

	router := tokenRoleRouter(true)
	Cluster{}.Router(router)

	adminToken := createTokenAsAdmin(t, router, password,
		`{"name":"admin-scope","scopes":["admin"]}`)
	guestClusterRead := createTokenAsAdmin(t, router, password,
		`{"name":"bob-cluster-read","user":"bob","scopes":["cluster:r"]}`)
	guestResource := createTokenAsAdmin(t, router, password,
		`{"name":"bob-guest-rw","user":"bob","scopes":["guest:rw"]}`)

	call := func(req *http.Request, want int) *httptest.ResponseRecorder {
		t.Helper()
		w := serveAPI(router, req)
		if w.Code != want {
			t.Fatalf("%s %s = %d, want %d: %s", req.Method, req.URL.Path, w.Code, want, w.Body.String())
		}
		return w
	}
	expectNodeNotFound := func(w *httptest.ResponseRecorder) {
		t.Helper()
		envelope := decodeError(t, w.Body.String())
		if envelope.Error.Code != "node_not_found" {
			t.Fatalf("hidden node = %d %+v", w.Code, envelope.Error)
		}
	}
	const tokenPath = "/api/v1/nodes/node-a/token"
	const nodePath = "/api/v1/nodes/node-a"

	// A manager guest password session can read node detail information (owner
	// self-service needs placement context), but the node service-token
	// metadata stays hidden and the node is never probed for it.
	if w := call(basicRequest(http.MethodGet, "http://lightstar"+nodePath, "bob", "bob-secret", ""), http.StatusOK); w.Body.Len() == 0 {
		t.Fatal("guest node detail is empty")
	}
	expectNodeNotFound(call(basicRequest(http.MethodGet, "http://lightstar"+tokenPath, "bob", "bob-secret", ""), http.StatusNotFound))
	expectNoCapturedRequest(t, captured)

	// A guest-owned cluster:r token is likewise visibility-filtered.
	expectNodeNotFound(call(bearerTokenRequest(http.MethodGet, "http://lightstar"+nodePath, guestClusterRead.Token, ""), http.StatusNotFound))
	expectNodeNotFound(call(bearerTokenRequest(http.MethodGet, "http://lightstar"+tokenPath, guestClusterRead.Token, ""), http.StatusNotFound))
	expectNoCapturedRequest(t, captured)

	// An administrator session still sees the node token metadata.
	w := call(basicRequest(http.MethodGet, "http://lightstar"+tokenPath, "admin", password, ""), http.StatusOK)
	if !strings.Contains(w.Body.String(), token.Name) {
		t.Fatalf("admin node token = %s", w.Body.String())
	}
	if got := nextCapturedRequest(t, captured); got.Method != http.MethodGet || got.Path != "/api/v1/token/self" {
		t.Fatalf("admin token probe = %s %s", got.Method, got.Path)
	}

	// An admin-scope token is an administrator too.
	w = call(bearerTokenRequest(http.MethodGet, "http://lightstar"+tokenPath, adminToken.Token, ""), http.StatusOK)
	if !strings.Contains(w.Body.String(), token.Name) {
		t.Fatalf("admin token node token = %s", w.Body.String())
	}
	if got := nextCapturedRequest(t, captured); got.Path != "/api/v1/token/self" {
		t.Fatalf("admin token probe = %s %s", got.Method, got.Path)
	}

	// A resource-scoped token sees node metadata through the manager short
	// circuit, so it may still read the token metadata.
	call(bearerTokenRequest(http.MethodGet, "http://lightstar"+nodePath, guestResource.Token, ""), http.StatusOK)
	w = call(bearerTokenRequest(http.MethodGet, "http://lightstar"+tokenPath, guestResource.Token, ""), http.StatusOK)
	if !strings.Contains(w.Body.String(), token.Name) {
		t.Fatalf("resource token node token = %s", w.Body.String())
	}
	if got := nextCapturedRequest(t, captured); got.Path != "/api/v1/token/self" {
		t.Fatalf("resource token probe = %s %s", got.Method, got.Path)
	}
}
