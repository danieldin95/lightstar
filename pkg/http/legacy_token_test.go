package http

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/danieldin95/lightstar/pkg/service"
)

// legacyServe sends one legacy API request through handler without touching the
// read cache.
func legacyServe(handler http.Handler, method, path, token, user, password, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "https://lightstar"+path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if user != "" {
		req.SetBasicAuth(user, password)
	}
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	return w
}

// legacyRequest is legacyServe with a clean read cache, so each table case is
// independent of the previous one.
func legacyRequest(handler http.Handler, method, path, token, user, password, body string) *httptest.ResponseRecorder {
	readCache.Clear()
	return legacyServe(handler, method, path, token, user, password, body)
}

func legacyNodeHandler() http.Handler {
	return NewServer("", "", "").Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
}

func TestNodeLegacyTokenScopeMap(t *testing.T) {
	tokenLoginFixture(t)
	_, factsToken := fixtureToken(t, "facts-reader", "admin", []string{service.ScopeNodeFactsR})
	_, instanceReadToken := fixtureToken(t, "instance-reader", "admin", []string{service.ScopeInstanceR})
	_, instanceWriteToken := fixtureToken(t, "instance-writer", "admin", []string{service.ScopeInstanceRW})
	_, guestInstanceToken := fixtureToken(t, "bob-instance-reader", "bob", []string{service.ScopeInstanceR})
	_, adminScopeToken := fixtureToken(t, "admin-scope", "admin", []string{service.ScopeAdmin})
	_, serviceToken := fixtureToken(t, "node-service-style", "admin", []string{
		service.ScopeNodeIdentityR,
		service.ScopeNodeFactsR,
		service.ScopeNodeInstancesR,
		service.ScopeNodeInstancesRW,
		service.ScopeNodeNetworksR,
		service.ScopeNodeNetworksRW,
		service.ScopeNodeDatastoresR,
		service.ScopeNodeDatastoresRW,
		service.ScopeNodeCatalogR,
		service.ScopeTemplateR,
		service.ScopeTemplateRW,
		service.ScopeImageR,
		service.ScopeImageRW,
		service.ScopeSecretR,
		service.ScopeSecretRW,
	})
	handler := legacyNodeHandler()

	type legacyCase struct {
		name   string
		method string
		path   string
		token  string
		user   string
		pass   string
		want   int
	}
	cases := []legacyCase{
		// A narrow node:facts:r token cannot read unrelated legacy resources,
		// not even the administrator user/audit surfaces.
		{"facts token cannot list instances", http.MethodGet, "/api/instance", factsToken, "", "", http.StatusForbidden},
		{"facts token cannot list networks", http.MethodGet, "/api/network", factsToken, "", "", http.StatusForbidden},
		{"facts token cannot list datastores", http.MethodGet, "/api/datastore", factsToken, "", "", http.StatusForbidden},
		{"facts token cannot list users", http.MethodGet, "/api/user", factsToken, "", "", http.StatusForbidden},
		{"facts token cannot read audit", http.MethodGet, "/api/audit", factsToken, "", "", http.StatusForbidden},
		{"facts token cannot read unknown legacy path", http.MethodGet, "/api/other", factsToken, "", "", http.StatusForbidden},
		{"facts token reads hyper facts", http.MethodGet, "/api/hyper", factsToken, "", "", http.StatusNoContent},
		{"facts token reads physical facts", http.MethodGet, "/api/physical", factsToken, "", "", http.StatusNoContent},
		{"facts token reads sriov facts", http.MethodGet, "/api/sriov", factsToken, "", "", http.StatusNoContent},
		{"facts token cannot write hyper facts", http.MethodPost, "/api/hyper", factsToken, "", "", http.StatusForbidden},

		// instance:r allows the instance read surface (and the TCP target list)
		// but no instance write unless instance:rw is also present.
		{"instance read lists instances", http.MethodGet, "/api/instance", instanceReadToken, "", "", http.StatusNoContent},
		{"instance read lists usage", http.MethodGet, "/api/instance/usage", instanceReadToken, "", "", http.StatusNoContent},
		{"instance read mints no write", http.MethodDelete, "/api/instance/vm-1", instanceReadToken, "", "", http.StatusForbidden},
		{"instance read cannot start", http.MethodPut, "/api/instance/vm-1/start", instanceReadToken, "", "", http.StatusForbidden},
		{"instance read cannot create", http.MethodPost, "/api/instance", instanceReadToken, "", "", http.StatusForbidden},
		{"instance read cannot list networks", http.MethodGet, "/api/network", instanceReadToken, "", "", http.StatusForbidden},
		{"instance read can list tcp targets", http.MethodGet, "/api/proxy/tcp", instanceReadToken, "", "", http.StatusNoContent},

		{"instance write starts", http.MethodPut, "/api/instance/vm-1/start", instanceWriteToken, "", "", http.StatusNoContent},
		{"instance write creates", http.MethodPost, "/api/instance", instanceWriteToken, "", "", http.StatusNoContent},
		{"instance write deletes", http.MethodDelete, "/api/instance/vm-1", instanceWriteToken, "", "", http.StatusNoContent},

		// The node service token (also used by the manager's generic proxy)
		// keeps its legacy instance/network/datastore/facts/catalog access,
		// while user and audit management stay closed.
		{"service token reads instances", http.MethodGet, "/api/instance", serviceToken, "", "", http.StatusNoContent},
		{"service token writes instances", http.MethodPost, "/api/instance", serviceToken, "", "", http.StatusNoContent},
		{"service token reads networks", http.MethodGet, "/api/network", serviceToken, "", "", http.StatusNoContent},
		{"service token writes networks", http.MethodPost, "/api/network", serviceToken, "", "", http.StatusNoContent},
		{"service token reads datastores", http.MethodGet, "/api/datastore", serviceToken, "", "", http.StatusNoContent},
		{"service token writes datastores", http.MethodPost, "/api/datastore", serviceToken, "", "", http.StatusNoContent},
		{"service token reads hyper", http.MethodGet, "/api/hyper", serviceToken, "", "", http.StatusNoContent},
		{"service token reads hyper history", http.MethodGet, "/api/hyper/history", serviceToken, "", "", http.StatusNoContent},
		{"service token reads bridges", http.MethodGet, "/api/bridge", serviceToken, "", "", http.StatusNoContent},
		{"service token writes bridges", http.MethodPost, "/api/bridge", serviceToken, "", "", http.StatusNoContent},
		{"service token reads isos", http.MethodGet, "/api/iso", serviceToken, "", "", http.StatusNoContent},
		{"service token reads uploads", http.MethodGet, "/api/upload/vm-1/volume/a.iso", serviceToken, "", "", http.StatusNoContent},
		{"service token writes uploads", http.MethodPost, "/api/upload/vm-1", serviceToken, "", "", http.StatusNoContent},
		{"service token reads physical facts", http.MethodGet, "/api/physical", serviceToken, "", "", http.StatusNoContent},
		{"service token reads sriov facts", http.MethodGet, "/api/sriov", serviceToken, "", "", http.StatusNoContent},
		{"service token reads tcp targets", http.MethodGet, "/api/proxy/tcp", serviceToken, "", "", http.StatusNoContent},
		{"service token reads itself", http.MethodGet, "/api/me", serviceToken, "", "", http.StatusNoContent},
		{"service token cannot list users", http.MethodGet, "/api/user", serviceToken, "", "", http.StatusForbidden},
		{"service token cannot read audit", http.MethodGet, "/api/audit", serviceToken, "", "", http.StatusForbidden},
		{"service token cannot read audit meta", http.MethodGet, "/api/audit/meta", serviceToken, "", "", http.StatusForbidden},
		{"service token cannot write hyper", http.MethodPost, "/api/hyper", serviceToken, "", "", http.StatusForbidden},

		// A guest-owned token is authorized by its scopes, not its owner's
		// role or the guest permission file.
		{"guest token with instance:r reads instances", http.MethodGet, "/api/instance", guestInstanceToken, "", "", http.StatusNoContent},
		{"guest token with instance:r reads itself", http.MethodGet, "/api/me", guestInstanceToken, "", "", http.StatusNoContent},
		{"guest token with instance:r cannot list users", http.MethodGet, "/api/user", guestInstanceToken, "", "", http.StatusForbidden},
		{"guest token with instance:r cannot read audit", http.MethodGet, "/api/audit", guestInstanceToken, "", "", http.StatusForbidden},
		{"guest token with instance:r cannot list networks", http.MethodGet, "/api/network", guestInstanceToken, "", "", http.StatusForbidden},

		// The admin scope is the legacy break-glass capability.
		{"admin scope lists users", http.MethodGet, "/api/user", adminScopeToken, "", "", http.StatusNoContent},
		{"admin scope reads audit", http.MethodGet, "/api/audit", adminScopeToken, "", "", http.StatusNoContent},
		{"admin scope exports audit", http.MethodGet, "/api/audit/export", adminScopeToken, "", "", http.StatusNoContent},
		{"admin scope reads instances", http.MethodGet, "/api/instance", adminScopeToken, "", "", http.StatusNoContent},
		{"admin scope writes instances", http.MethodPost, "/api/instance", adminScopeToken, "", "", http.StatusNoContent},
		{"admin scope deletes instances", http.MethodDelete, "/api/instance/vm-1", adminScopeToken, "", "", http.StatusNoContent},
		{"admin scope reaches unknown legacy paths", http.MethodGet, "/api/other", adminScopeToken, "", "", http.StatusNoContent},

		// Sessions keep their historical behavior: an admin session is not
		// scope limited.
		{"admin session lists users", http.MethodGet, "/api/user", "", "admin", "login-secret", http.StatusNoContent},
		{"admin session reads audit", http.MethodGet, "/api/audit", "", "admin", "login-secret", http.StatusNoContent},
		{"admin session reads instances", http.MethodGet, "/api/instance", "", "admin", "login-secret", http.StatusNoContent},
		{"admin session writes instances", http.MethodDelete, "/api/instance/vm-1", "", "admin", "login-secret", http.StatusNoContent},

		// Public, v1 and non-/api paths are not part of the legacy token map.
		{"facts token reads public health", http.MethodGet, "/api/health", factsToken, "", "", http.StatusNoContent},
		{"facts token keeps v1 access", http.MethodGet, "/api/v1/health", factsToken, "", "", http.StatusNoContent},
		{"facts token keeps ext access", http.MethodGet, "/ext/ws/graphics", factsToken, "", "", http.StatusNoContent},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := legacyRequest(handler, c.method, c.path, c.token, c.user, c.pass, "")
			if w.Code != c.want {
				t.Fatalf("%s %s = %d, want %d: %s", c.method, c.path, w.Code, c.want, w.Body.String())
			}
			if c.want == http.StatusForbidden && strings.Contains(c.token, "lst_") &&
				!strings.Contains(w.Body.String(), `"code":"forbidden"`) {
				t.Fatalf("legacy token denial is not the JSON forbidden envelope: %s", w.Body.String())
			}
		})
	}
}

func TestManagerLegacyTokenAuthorization(t *testing.T) {
	tokenLoginFixture(t)
	_, clusterReadToken := fixtureToken(t, "mgr-cluster-read", "admin", []string{service.ScopeClusterR})
	_, adminScopeToken := fixtureToken(t, "mgr-admin-scope", "admin", []string{service.ScopeAdmin})
	_, guestClusterToken := fixtureToken(t, "mgr-bob-cluster-read", "bob", []string{service.ScopeClusterR})
	_, guestAdminToken := fixtureToken(t, "mgr-bob-admin-scope", "bob", []string{service.ScopeAdmin})

	server := NewClusterServer("", "static", "")
	server.LoadClusterRouter()
	router := server.Router()

	type managerCase struct {
		name   string
		method string
		path   string
		token  string
		user   string
		pass   string
		body   string
		want   int
		// wantBody is checked when non-empty.
		wantBody string
	}
	cases := []managerCase{
		// An admin-owned token with only cluster:r cannot manage users, but
		// the denial still comes from the plain user handler.
		{"cluster token cannot list users", http.MethodGet, "/api/user", clusterReadToken, "", "", "", http.StatusForbidden, "administrator access required"},
		{"cluster token cannot mint tokens", http.MethodPost, "/api/user/bob/token", clusterReadToken, "", "", `{"name":"escalate","scopes":["admin"]}`, http.StatusForbidden, `"code":"forbidden"`},

		// The admin scope keeps the legacy user and audit API available to an
		// administrator-owned token.
		{"admin-scope token lists users", http.MethodGet, "/api/user", adminScopeToken, "", "", "", http.StatusOK, `"items"`},
		{"admin session lists users", http.MethodGet, "/api/user", "", "admin", "login-secret", "", http.StatusOK, `"items"`},

		// The documented manager audit exception: an admin-owned cluster:r
		// token still reads /api/audit through the handler's admin role check.
		{"cluster token reads audit", http.MethodGet, "/api/audit", clusterReadToken, "", "", "", http.StatusOK, ""},
		{"cluster token reads itself", http.MethodGet, "/api/me", clusterReadToken, "", "", "", http.StatusOK, ""},

		// A guest-owned token stays subject to the owner role in the handlers.
		{"guest cluster token cannot read audit", http.MethodGet, "/api/audit", guestClusterToken, "", "", "", http.StatusForbidden, `"code":"forbidden"`},
		{"guest cluster token cannot list users", http.MethodGet, "/api/user", guestClusterToken, "", "", "", http.StatusForbidden, "administrator access required"},
		// A guest-owned token carrying the admin scope is rejected at
		// authentication, before any handler can grant it the owner's role.
		{"guest admin-scope token cannot list users", http.MethodGet, "/api/user", guestAdminToken, "", "", "", http.StatusUnauthorized, "Authorization Required"},
		{"guest admin-scope token cannot write users", http.MethodPost, "/api/user/bob/token", guestAdminToken, "", "", `{"name":"guest-escalate","scopes":["cluster:r"]}`, http.StatusUnauthorized, "Authorization Required"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := legacyRequest(router, c.method, c.path, c.token, c.user, c.pass, c.body)
			if w.Code != c.want {
				t.Fatalf("%s %s = %d, want %d: %s", c.method, c.path, w.Code, c.want, w.Body.String())
			}
			if c.wantBody != "" && !strings.Contains(w.Body.String(), c.wantBody) {
				t.Fatalf("%s %s body missing %q: %s", c.method, c.path, c.wantBody, w.Body.String())
			}
		})
	}

	// Neither the denied cluster-scope request nor the guest attempts may have
	// created a token.
	for _, item := range service.SERVICE.Tokens.List("bob") {
		if item.Name == "escalate" || item.Name == "guest-escalate" {
			t.Fatalf("denied request created token %q", item.Name)
		}
	}

	// An administrator-owned admin-scope token may still create a manager
	// token through the legacy user path.
	w := legacyRequest(router, http.MethodPost, "/api/user/bob/token", adminScopeToken, "", "",
		`{"name":"bob-manager","scopes":["cluster:r"]}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("admin-scope token create = %d: %s", w.Code, w.Body.String())
	}
	created := false
	for _, item := range service.SERVICE.Tokens.List("bob") {
		if item.Name == "bob-manager" {
			created = true
		}
	}
	if !created {
		t.Fatal("admin-scope token did not create the user's token")
	}
}

// The read cache is keyed by owner username, so an administrator session's
// cached /api/user list must never satisfy a narrower admin-owned token.
func TestManagerLegacyTokenUserReadIgnoresAdminCache(t *testing.T) {
	tokenLoginFixture(t)
	_, clusterReadToken := fixtureToken(t, "cache-cluster-read", "admin", []string{service.ScopeClusterR})
	_, adminScopeToken := fixtureToken(t, "cache-admin-scope", "admin", []string{service.ScopeAdmin})

	server := NewClusterServer("", "static", "")
	server.LoadClusterRouter()
	router := server.Router()

	readCache.Clear()
	// Prime the cache under the "admin" username with an administrator session.
	w := legacyServe(router, http.MethodGet, "/api/user", "", "admin", "login-secret", "")
	if w.Code != http.StatusOK {
		t.Fatalf("admin session prime = %d: %s", w.Code, w.Body.String())
	}
	// The cluster:r token must be decided by its scope, not by the cached
	// administrator response.
	w = legacyServe(router, http.MethodGet, "/api/user", clusterReadToken, "", "", "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("cluster token reused admin cache: %d: %s", w.Code, w.Body.String())
	}
	// An admin-scope token reaches the handler and succeeds.
	w = legacyServe(router, http.MethodGet, "/api/user", adminScopeToken, "", "", "")
	if w.Code != http.StatusOK {
		t.Fatalf("admin-scope token = %d: %s", w.Code, w.Body.String())
	}
}

// The manager listener does not apply the node resource prefix map. Its legacy
// token gate adds only the write requirement: a cluster:r token may still pass
// the middleware's existing read path, while any legacy write needs admin scope.
// Sessions keep the manager's role/cluster-read rules.
func TestManagerLegacyMiddlewareDoesNotUseNodePrefixMap(t *testing.T) {
	tokenLoginFixture(t)
	_, clusterReadToken := fixtureToken(t, "mw-cluster-read", "admin", []string{service.ScopeClusterR})
	_, adminScopeToken := fixtureToken(t, "mw-admin-scope", "admin", []string{service.ScopeAdmin})

	server := NewServer("", "", "")
	server.clusterOnly = true
	handler := server.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))

	// A cluster:r token passes the manager's existing read path for paths the
	// node map would have denied; the manager does not use that map.
	for _, path := range []string{
		"/api/instance", "/api/network", "/api/datastore", "/api/bridge",
		"/api/iso", "/api/hyper", "/api/physical", "/api/sriov",
	} {
		w := legacyRequest(handler, http.MethodGet, path, clusterReadToken, "", "", "")
		if w.Code != http.StatusNoContent {
			t.Fatalf("manager cluster:r GET %s = %d, want 204: %s", path, w.Code, w.Body.String())
		}
	}

	// Manager legacy token writes require the admin scope; the denial is the
	// middleware's JSON forbidden envelope.
	for _, tc := range []struct{ method, path string }{
		{http.MethodPost, "/api/instance"},
		{http.MethodDelete, "/api/network/net-1"},
		{http.MethodPut, "/api/bridge/br-1"},
	} {
		w := legacyRequest(handler, tc.method, tc.path, clusterReadToken, "", "", "")
		if w.Code != http.StatusForbidden {
			t.Fatalf("manager cluster:r %s %s = %d, want 403: %s", tc.method, tc.path, w.Code, w.Body.String())
		}
		if !strings.Contains(w.Body.String(), `"code":"forbidden"`) {
			t.Fatalf("manager legacy write denial is not JSON: %s", w.Body.String())
		}
	}
	if w := legacyRequest(handler, http.MethodPost, "/api/instance", adminScopeToken, "", "", ""); w.Code != http.StatusNoContent {
		t.Fatalf("manager admin-scope token write = %d, want 204: %s", w.Code, w.Body.String())
	}
	if w := legacyRequest(handler, http.MethodPost, "/api/instance", "", "admin", "login-secret", ""); w.Code != http.StatusNoContent {
		t.Fatalf("manager admin session write = %d, want 204: %s", w.Code, w.Body.String())
	}

	// Manager guest read is unchanged; guest writes stay denied.
	if w := legacyRequest(handler, http.MethodGet, "/api/instance", "", "bob", "bob-secret", ""); w.Code != http.StatusNoContent {
		t.Fatalf("manager guest read = %d, want 204: %s", w.Code, w.Body.String())
	}
	if w := legacyRequest(handler, http.MethodPost, "/api/instance", "", "bob", "bob-secret", ""); w.Code != http.StatusForbidden {
		t.Fatalf("manager guest write = %d, want 403: %s", w.Code, w.Body.String())
	}
}
