package http

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/danieldin95/lightstar/pkg/http/api"
	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
	"github.com/gorilla/mux"
)

// The node listener must not serve the manager API: the two dashboards and
// their endpoint sets are independent.
func TestNodeRouterExcludesClusterManagerAPI(t *testing.T) {
	router := mux.NewRouter()
	api.V1{}.Router(router)
	for _, path := range []string{"/api/v1/nodes", "/api/v1/cluster/instances", "/api/v1/cluster/health"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		match := &mux.RouteMatch{}
		if router.Match(req, match) {
			t.Fatalf("node router unexpectedly serves %s", path)
		}
	}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/node/identity", nil)
	match := &mux.RouteMatch{}
	if !router.Match(req, match) {
		t.Fatalf("node router must keep serving /api/v1/node/identity")
	}
}

// The PolarStar listener serves the manager API and its own dashboard, and keeps
// the login/liveness surface needed to bootstrap it.
func TestClusterServerRoutes(t *testing.T) {
	old := api.GetStatic()
	api.SetStatic("static")
	t.Cleanup(func() { api.SetStatic(old) })

	server := NewClusterServer("", "static", "")
	server.LoadClusterRouter()
	router := server.Router()

	check := func(method, path string, want int) {
		t.Helper()
		req := httptest.NewRequest(method, path, nil)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s = %d, want %d (%s)", method, path, w.Code, want, w.Body.String())
		}
	}
	check(http.MethodGet, "/api/health", http.StatusOK)
	check(http.MethodGet, "/api/v1/nodes", http.StatusUnauthorized)
	check(http.MethodGet, "/api/v1/cluster/instances", http.StatusUnauthorized)
	// The manager token API must exist on 10011 so cluster:r/cluster:rw tokens
	// can be minted where they are valid.
	check(http.MethodGet, "/api/v1/token", http.StatusUnauthorized)
	check(http.MethodGet, "/api/user", http.StatusUnauthorized)
	check(http.MethodGet, "/ui/login", http.StatusOK)
	check(http.MethodGet, "/", http.StatusTemporaryRedirect)
	check(http.MethodGet, "/api/v1/node/identity", http.StatusUnauthorized)

	// The manager audit API is registered on the cluster listener (the node
	// listener keeps its own node-scoped Audit routes). Route walk is used
	// instead of ServeHTTP because the middleware answers 401 for every
	// anonymous path, registered or not.
	registered := make(map[string]bool)
	if err := router.Walk(func(route *mux.Route, _ *mux.Router, _ []*mux.Route) error {
		if tpl, err := route.GetPathTemplate(); err == nil && tpl != "" {
			registered[tpl] = true
		}
		return nil
	}); err != nil {
		t.Fatalf("walk cluster routes: %v", err)
	}
	for _, path := range []string{"/api/audit", "/api/audit/meta", "/api/audit/export"} {
		if !registered[path] {
			t.Fatalf("cluster router must serve %s", path)
		}
	}

	// The cluster dashboard itself is behind the login redirect.
	req := httptest.NewRequest(http.MethodGet, "/ui", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusMovedPermanently && w.Code != http.StatusFound {
		t.Fatalf("GET /ui = %d, want a redirect to /ui/login", w.Code)
	}
}

// TestClusterServerAuditAPI exercises the manager audit API through the real
// PolarStar listener, middleware included: administrators read their own trail
// with node attribution, guests get the manager API error envelope.
func TestClusterServerAuditAPI(t *testing.T) {
	authFixture(t)
	if err := service.SERVICE.Users.Add(&schema.User{
		Name: "bob", Type: "guest", Password: "bob-secret",
	}); err != nil {
		t.Fatal(err)
	}
	service.SERVICE.History.Add(&schema.History{
		User: "admin", Date: time.Now().Format(time.RFC3339), Method: "POST",
		Url: "/api/v1/nodes/node-a/proxy/api/user", Action: "node.proxy.POST",
		Target: "node-a", Node: "node-a", RequestId: "req-1",
		Result: "success", Status: 200, Client: "10.0.0.1:4444",
	})
	server := NewClusterServer("", "static", "")
	server.LoadClusterRouter()
	router := server.Router()
	get := func(target, user, pass string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, target, nil)
		req.SetBasicAuth(user, pass)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}

	w := get("/api/audit", "admin", "login-secret")
	if w.Code != http.StatusOK {
		t.Fatalf("manager audit = %d (%s)", w.Code, w.Body.String())
	}
	if got := w.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q", got)
	}
	var list schema.ListHistory
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if list.Metadata.Total != 1 || len(list.Items) != 1 ||
		list.Items[0].Node != "node-a" || list.Items[0].RequestId != "req-1" {
		t.Fatalf("manager audit list = %+v", list)
	}

	w = get("/api/audit/meta", "admin", "login-secret")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"nodes":["node-a"]`) {
		t.Fatalf("manager audit meta = %d (%s)", w.Code, w.Body.String())
	}
	w = get("/api/audit/export?node=node-a", "admin", "login-secret")
	if w.Code != http.StatusOK ||
		!strings.HasPrefix(w.Body.String(), "Date,User,Action,Method,URL,Target,Node,RequestId,Status,Result,Client") {
		t.Fatalf("manager audit export = %d (%s)", w.Code, w.Body.String())
	}

	// A manager guest password session reads only its own audit records:
	// ?user=admin is overwritten and meta/export use the same scoped facets.
	service.SERVICE.History.Add(&schema.History{
		User: "bob", Date: time.Now().Format(time.RFC3339), Method: "POST",
		Url: "/api/v1/cluster/instances/g-1/action", Action: "instance.action",
		Target: "db-1", Node: "node-b", RequestId: "req-bob", Result: "success",
		Status: 200, Client: "10.0.0.2:5555",
	})
	w = get("/api/audit?user=admin", "bob", "bob-secret")
	if w.Code != http.StatusOK {
		t.Fatalf("guest audit = %d (%s)", w.Code, w.Body.String())
	}
	var guestList schema.ListHistory
	if err := json.Unmarshal(w.Body.Bytes(), &guestList); err != nil {
		t.Fatal(err)
	}
	if guestList.Metadata.Total != 1 || len(guestList.Items) != 1 ||
		guestList.Items[0].User != "bob" || guestList.Items[0].RequestId != "req-bob" {
		t.Fatalf("guest audit list = %+v", guestList)
	}
	w = get("/api/audit/meta", "bob", "bob-secret")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"users":["bob"]`) ||
		!strings.Contains(w.Body.String(), `"nodes":["node-b"]`) {
		t.Fatalf("guest audit meta = %d (%s)", w.Code, w.Body.String())
	}
	w = get("/api/audit/export?user=admin", "bob", "bob-secret")
	if w.Code != http.StatusOK || strings.Contains(w.Body.String(), ",admin,") ||
		!strings.Contains(w.Body.String(), ",bob,") || !strings.Contains(w.Body.String(), "node-b") {
		t.Fatalf("guest audit export = %d (%s)", w.Code, w.Body.String())
	}
}

// The node and PolarStar dashboards commonly share a host but use different
// ports. Cookies ignore ports, so each listener must keep its own cookie name;
// otherwise logging into one dashboard overwrites the other's session and the
// browser appears to be signed out of it.
func TestNodeAndClusterSessionCookiesCoexist(t *testing.T) {
	authFixture(t)
	clusterServer := NewClusterServer("", "static", "")
	clusterServer.LoadClusterRouter()
	nodeServer := NewServer("", "static", "")
	nodeServer.LoadRouter()
	login := func(router http.Handler, target, cookieName string) *http.Cookie {
		t.Helper()
		form := url.Values{"name": {"admin"}, "password": {"login-secret"}}
		req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != http.StatusMovedPermanently {
			t.Fatalf("login %s = %d %s", target, w.Code, w.Body.String())
		}
		for _, cookie := range w.Result().Cookies() {
			if cookie.Name == cookieName && cookie.Value != "" && cookie.MaxAge >= 0 {
				return cookie
			}
		}
		t.Fatalf("login %s did not set %s", target, cookieName)
		return nil
	}
	managerCookie := login(clusterServer.Router(), "http://polarstar/ui/login", "polarstar_token")
	nodeCookie := login(nodeServer.Router(), "http://lightstar/ui/login", "token")
	call := func(router http.Handler, cookies ...*http.Cookie) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/api/user", nil)
		for _, cookie := range cookies {
			req.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}
	// A browser that has logged into both dashboards sends both cookies.
	if w := call(clusterServer.Router(), nodeCookie, managerCookie); w.Code != http.StatusOK {
		t.Fatalf("manager with both cookies = %d %s", w.Code, w.Body.String())
	}
	if w := call(nodeServer.Router(), nodeCookie, managerCookie); w.Code != http.StatusOK {
		t.Fatalf("node with both cookies = %d %s", w.Code, w.Body.String())
	}
	// Neither cookie is accepted on the other listener.
	if w := call(nodeServer.Router(), managerCookie); w.Code != http.StatusUnauthorized {
		t.Fatalf("node accepted manager cookie: %d", w.Code)
	}
	if w := call(clusterServer.Router(), nodeCookie); w.Code != http.StatusUnauthorized {
		t.Fatalf("manager accepted node cookie: %d", w.Code)
	}

	// The server-rendered shell already carries the signed-in identity so the
	// rail does not flash an empty avatar or the raw account type while the
	// module graph and i18n catalog load.
	if w := withSession(clusterServer.Router(), http.MethodGet, "http://polarstar/ui", managerCookie); w.Code != http.StatusOK {
		t.Fatalf("manager /ui = %d %s", w.Code, w.Body.String())
	} else {
		body := w.Body.String()
		for _, want := range []string{`polarstar-side-user is-admin`,
			`id="polarstar-user-avatar" aria-hidden="true">A<`,
			`id="polarstar-user-role">Administrator<`,
			`Signed in as: admin (Administrator)`} {
			if !strings.Contains(body, want) {
				t.Fatalf("admin shell is missing %s", want)
			}
		}
	}
}

// An administrator can issue an automation token to their own account.
// Neither a bearer request nor a dashboard login should inherit that role.
func TestClusterAutomationTokenAccess(t *testing.T) {
	authFixture(t)
	server := NewClusterServer("", "static", "")
	server.LoadClusterRouter()
	router := server.Router()
	_, plain := fixtureToken(t, "runner", "admin", []string{service.GroupEnvAutomation})
	form := url.Values{"token": {plain}}
	login := httptest.NewRequest("POST", "/ui/login", strings.NewReader(form.Encode()))
	login.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	result := httptest.NewRecorder()
	router.ServeHTTP(result, login)
	cookie := sessionCookie(result)
	if result.Code != http.StatusMovedPermanently || cookie == nil {
		t.Fatalf("manager token login failed: %d %s", result.Code, result.Body.String())
	}
	if sessionCookie(postLogin(t, form)) != nil {
		t.Fatal("node login accepted the manager token")
	}
	node := NewServer("", "static", "")
	node.LoadRouter()
	scopeCookie := *cookie
	scopeCookie.Name = "token"
	for _, path := range []string{"/api/user", "/api/v1/token/self", "/ui/console", "/ext/ws/graphics"} {
		if path != "/ext/ws/graphics" {
			if w := withSession(node.Router(), "GET", path, cookie); w.Code == http.StatusOK {
				t.Fatalf("node %s accepted the PolarStar session cookie: %d", path, w.Code)
			}
		}
		if w := withSession(node.Router(), "GET", path, &scopeCookie); w.Code != http.StatusForbidden {
			t.Fatalf("node %s accepted manager session scopes: %d", path, w.Code)
		}
		req := httptest.NewRequest("GET", path, nil)
		req.Header.Set("Authorization", "Bearer "+plain)
		w := httptest.NewRecorder()
		node.Router().ServeHTTP(w, req)
		if w.Code != http.StatusForbidden {
			t.Fatalf("node %s accepted manager token: %d", path, w.Code)
		}
	}
	// Prime the username-based cache with an administrator response first.
	req := httptest.NewRequest("GET", "/api/user", nil)
	req.SetBasicAuth("admin", "login-secret")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatal(w.Body.String())
	}
	for _, tc := range []struct {
		method, path string
		want         int
	}{
		{"GET", "/api/me", http.StatusOK},
		{"GET", "/api/v1/token/self", http.StatusOK},
		{"GET", "/api/v1/cluster/tasks", http.StatusOK},
		{"GET", "/api/v1/nodes", http.StatusForbidden},
		{"GET", "/api/user", http.StatusForbidden},
		{"POST", "/api/user/admin/token", http.StatusForbidden},
		{"GET", "/api/audit", http.StatusForbidden},
		{"GET", "/ui/console?node=node-a&id=guest", http.StatusForbidden},
	} {
		for _, useCookie := range []bool{false, true} {
			req := httptest.NewRequest(tc.method, tc.path, nil)
			if useCookie {
				req.AddCookie(cookie)
			} else {
				req.Header.Set("Authorization", "Bearer "+plain)
			}
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)
			if w.Code != tc.want {
				t.Fatalf("%s %s (cookie %t) = %d, want %d: %s", tc.method, tc.path, useCookie, w.Code, tc.want, w.Body.String())
			}
		}
	}
	user, ok := api.AuthenticateToken(plain)
	if !ok || api.ClusterSSHAllowed(user, "node-a", "example.org:22") {
		t.Fatal("expected an authenticated automation token without WebSSH access")
	}
}
