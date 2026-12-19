package http

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
)

// clusterGuestFixture mounts the PolarStar listener with a guest account and
// the real dashboard templates. It returns the router and the guest's session
// cookie, obtained exactly the way a browser obtains it: by posting the login
// form and keeping the non-deletion cookies.
func clusterGuestFixture(t *testing.T) (http.Handler, *http.Cookie) {
	t.Helper()
	authFixture(t)
	if err := service.SERVICE.Users.Add(&schema.User{
		Name: "bob", Type: "guest", Password: "bob-secret",
	}); err != nil {
		t.Fatal(err)
	}
	readCache.Clear()
	// Manager-local ownership: guest "bob" owns node-a/guest-1, which is what
	// the console/SSH gate checks at the manager.
	oldOwners := service.SERVICE.ClusterOwners
	service.SERVICE.ClusterOwners = &service.ClusterOwners{Items: map[string]service.ClusterOwnerRecord{}}
	t.Cleanup(func() { service.SERVICE.ClusterOwners = oldOwners })
	if err := service.SERVICE.ClusterOwners.Set("node-a", "guest-1", "app", "bob", "test"); err != nil {
		t.Fatal(err)
	}

	server := NewClusterServer("", "static", "")
	server.LoadClusterRouter()
	router := server.Router()

	form := url.Values{"name": {"bob"}, "password": {"bob-secret"}}
	req := httptest.NewRequest(http.MethodPost, "http://polarstar/ui/login", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusMovedPermanently || w.Header().Get("Location") != "/ui#" {
		t.Fatalf("guest login = %d %q %s", w.Code, w.Header().Get("Location"), w.Body.String())
	}
	var cookie *http.Cookie
	for _, c := range w.Result().Cookies() {
		// ClearSession first expires the old cookie; the new session cookie is
		// the one with a value.
		if c.MaxAge < 0 || (c.Name == "polarstar_token" && c.Value == "") {
			continue
		}
		if c.Name == "polarstar_token" {
			cookie = c
		}
	}
	if cookie == nil || cookie.Value == "" {
		t.Fatal("guest login did not set a session cookie")
	}
	return router, cookie
}

func withSession(router http.Handler, method, target string, cookie *http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, nil)
	req.AddCookie(cookie)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w
}

// TestClusterGuestReadOnlyDashboard is the regression test for the reported
// "PolarStar guest cannot sign in" bug: a guest session used to be bounced from
// /ui back to /ui/login, and rendering the login page then cleared the session.
// The guest now gets the dashboard and a read-only cluster surface.
func TestClusterGuestReadOnlyDashboard(t *testing.T) {
	router, cookie := clusterGuestFixture(t)
	oldCatalog := service.SERVICE.CatalogAuths
	store := &service.CatalogAuths{}
	dir := t.TempDir()
	if err := store.Load(filepath.Join(dir, "catalog.json"), filepath.Join(dir, "catalog.key")); err != nil {
		t.Fatal(err)
	}
	service.SERVICE.CatalogAuths = store
	t.Cleanup(func() { service.SERVICE.CatalogAuths = oldCatalog })

	// The dashboard shell renders for the guest, with its role exposed for the
	// frontend to hide write controls.
	w := withSession(router, http.MethodGet, "http://polarstar/ui", cookie)
	if w.Code != http.StatusOK {
		t.Fatalf("GET /ui = %d %s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	for _, want := range []string{`data-manager="true"`, `role="guest"`, `user="bob"`, "PolarStar",
		`polarstar-side-user is-guest`,
		`id="polarstar-user-avatar" aria-hidden="true">B<`,
		`id="polarstar-user-role">Guest<`,
		`Signed in as: bob (Guest)`} {
		if !strings.Contains(body, want) {
			t.Fatalf("shell is missing %s", want)
		}
	}

	// The guest keeps a valid session and can read the aggregated cluster
	// endpoints.
	w = withSession(router, http.MethodGet, "http://polarstar/api/v1/nodes", cookie)
	if w.Code != http.StatusOK {
		t.Fatalf("guest GET /api/v1/nodes = %d %s", w.Code, w.Body.String())
	}
	var list struct {
		Items []json.RawMessage `json:"items"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode node list: %v", err)
	}

	// User administration stays administrator-only. A guest session may list
	// its own API tokens (guest self-service on the manager) but never sees
	// another account's tokens.
	if w = withSession(router, http.MethodGet, "http://polarstar/api/user", cookie); w.Code != http.StatusForbidden {
		t.Fatalf("guest GET /api/user = %d %s", w.Code, w.Body.String())
	}
	if w = withSession(router, http.MethodGet, "http://polarstar/api/v1/token", cookie); w.Code != http.StatusOK {
		t.Fatalf("guest GET /api/v1/token = %d %s", w.Code, w.Body.String())
	} else {
		var tokens struct {
			Items []struct {
				User string `json:"user"`
			} `json:"items"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &tokens); err != nil {
			t.Fatalf("decode guest token list: %v", err)
		}
		for _, item := range tokens.Items {
			if item.User != "bob" {
				t.Fatalf("guest listed another account's token: %+v", item)
			}
		}
	}

	// The middleware must let a guest password session reach the manager's
	// token self-service endpoints (its writes are otherwise rejected) so the
	// handler can enforce own-account access and guest scopes.
	tokenReq := func(method, body, target string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, target, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.AddCookie(cookie)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}
	w = tokenReq(http.MethodPost, `{"name":"guest-session-token","scopes":["env-automation"],"expires":"1h"}`,
		"http://polarstar/api/v1/token")
	if w.Code != http.StatusCreated {
		t.Fatalf("guest session creates own token = %d %s", w.Code, w.Body.String())
	}
	var createdToken struct {
		Id     string   `json:"id"`
		User   string   `json:"user"`
		Scopes []string `json:"scopes"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &createdToken); err != nil {
		t.Fatalf("decode guest-created token: %v", err)
	}
	if createdToken.User != "bob" || createdToken.Id == "" ||
		len(createdToken.Scopes) != 2 || createdToken.Scopes[0] != service.ScopeCatalogR ||
		createdToken.Scopes[1] != service.ScopeEnvRW {
		t.Fatalf("guest session created token = %+v", createdToken)
	}
	if w = tokenReq(http.MethodPost, `{"name":"guest-session-admin","scopes":["admin"]}`,
		"http://polarstar/api/v1/token"); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("guest session admin-scope token = %d %s", w.Code, w.Body.String())
	}
	if w = tokenReq(http.MethodPost, `{"name":"guest-session-other","user":"admin","scopes":["env-automation"]}`,
		"http://polarstar/api/v1/token"); w.Code != http.StatusForbidden {
		t.Fatalf("guest session token for admin = %d %s", w.Code, w.Body.String())
	}
	if w = tokenReq(http.MethodGet, "", "http://polarstar/api/v1/token?user=admin"); w.Code != http.StatusForbidden {
		t.Fatalf("guest session lists admin tokens = %d %s", w.Code, w.Body.String())
	}
	if w = tokenReq(http.MethodDelete, "", "http://polarstar/api/v1/token/"+createdToken.Id); w.Code != http.StatusOK {
		t.Fatalf("guest session revokes own token = %d %s", w.Code, w.Body.String())
	}

	// A guest password session also manages its own Codex auth on the manager;
	// the middleware must let the write reach the handler, which keeps it to
	// the guest's own record and still rejects other accounts.
	catalogReq := func(method, target, body string, useSession bool) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, target, strings.NewReader(body))
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if useSession {
			req.AddCookie(cookie)
		} else {
			req.SetBasicAuth("admin", "login-secret")
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}
	if w = catalogReq(http.MethodPut, "http://polarstar/api/v1/catalog/auth/deepseek",
		`{"apiKey":"sk-admin-catalog"}`, false); w.Code != http.StatusOK {
		t.Fatalf("admin session sets admin Codex auth = %d %s", w.Code, w.Body.String())
	}
	var catalogStatus schema.CatalogAuthStatus
	readGuestStatus := func(target string) (int, schema.CatalogAuthStatus) {
		t.Helper()
		w := catalogReq(http.MethodGet, target, "", true)
		var status schema.CatalogAuthStatus
		if w.Code == http.StatusOK {
			if err := json.Unmarshal(w.Body.Bytes(), &status); err != nil {
				t.Fatalf("decode guest catalog status: %v", err)
			}
		}
		return w.Code, status
	}
	code, catalogStatus := readGuestStatus("http://polarstar/api/v1/catalog/auth")
	if code != http.StatusOK || catalogStatus.DeepSeek.Configured {
		t.Fatalf("guest session own Codex auth = %d %+v (must not see admin auth)", code, catalogStatus)
	}
	if w = catalogReq(http.MethodPut, "http://polarstar/api/v1/catalog/auth/deepseek",
		`{"apiKey":"sk-bob-catalog"}`, true); w.Code != http.StatusOK {
		t.Fatalf("guest session sets own Codex auth = %d %s", w.Code, w.Body.String())
	}
	code, catalogStatus = readGuestStatus("http://polarstar/api/v1/catalog/auth")
	if code != http.StatusOK || !catalogStatus.DeepSeek.Configured {
		t.Fatalf("guest session own Codex auth after write = %d %+v", code, catalogStatus)
	}
	if code, _ = readGuestStatus("http://polarstar/api/v1/catalog/auth?user=admin"); code != http.StatusForbidden {
		t.Fatalf("guest session reads admin Codex auth = %d, want 403", code)
	}
	if code, _ = readGuestStatus("http://polarstar/api/v1/catalog/auth?user=carol"); code != http.StatusForbidden {
		t.Fatalf("guest session reads carol Codex auth = %d, want 403", code)
	}
	if w = catalogReq(http.MethodPut, "http://polarstar/api/v1/catalog/auth/deepseek?user=admin",
		`{"apiKey":"sk-denied"}`, true); w.Code != http.StatusForbidden {
		t.Fatalf("guest session writes admin Codex auth = %d %s", w.Code, w.Body.String())
	}
	adminView := catalogReq(http.MethodGet, "http://polarstar/api/v1/catalog/auth?user=bob", "", false)
	if adminView.Code != http.StatusOK {
		t.Fatalf("admin views bob Codex auth = %d %s", adminView.Code, adminView.Body.String())
	}
	if err := json.Unmarshal(adminView.Body.Bytes(), &catalogStatus); err != nil {
		t.Fatal(err)
	}
	if !catalogStatus.DeepSeek.Configured {
		t.Fatalf("admin view of bob Codex auth = %+v", catalogStatus)
	}
	if w = catalogReq(http.MethodDelete, "http://polarstar/api/v1/catalog/auth/deepseek", "", true); w.Code != http.StatusOK {
		t.Fatalf("guest session clears own Codex auth = %d %s", w.Code, w.Body.String())
	}
	code, catalogStatus = readGuestStatus("http://polarstar/api/v1/catalog/auth")
	if code != http.StatusOK || catalogStatus.DeepSeek.Configured {
		t.Fatalf("guest session own Codex auth after clear = %d %+v", code, catalogStatus)
	}

	// The generic node proxy reaches node APIs with the node service token, so
	// a read-only guest must not use it, not even for a GET.
	w = withSession(router, http.MethodGet,
		"http://polarstar/api/v1/nodes/node-a/proxy/api/v1/node/identity", cookie)
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), `"forbidden"`) {
		t.Fatalf("guest node proxy = %d %s", w.Code, w.Body.String())
	}

	// Mutations are rejected by the manager middleware.
	w = withSession(router, http.MethodPost, "http://polarstar/api/v1/nodes", cookie)
	if w.Code != http.StatusForbidden {
		t.Fatalf("guest POST /api/v1/nodes = %d %s", w.Code, w.Body.String())
	}

	// The console page is open to the owner of the guest and refused for any
	// other guest; a refusal must not sign the session out.
	w = withSession(router, http.MethodGet,
		"http://polarstar/ui/console?node=node-a&id=guest-1", cookie)
	if w.Code != http.StatusOK {
		t.Fatalf("guest GET own console = %d %s", w.Code, w.Body.String())
	}
	if body := w.Body.String(); !strings.Contains(body, "Console - PolarStar") ||
		!strings.Contains(body, "polarstar-favicon.svg") {
		t.Fatalf("manager console is not branded: %s", body)
	}
	w = withSession(router, http.MethodGet,
		"http://polarstar/ui/console?node=node-a&id=other", cookie)
	if w.Code != http.StatusForbidden {
		t.Fatalf("guest GET foreign console = %d %s", w.Code, w.Body.String())
	}
	if w = withSession(router, http.MethodGet, "http://polarstar/ui/console", cookie); w.Code != http.StatusForbidden {
		t.Fatalf("guest GET console without guest = %d %s", w.Code, w.Body.String())
	}
	if w = withSession(router, http.MethodGet, "http://polarstar/api/v1/nodes", cookie); w.Code != http.StatusOK {
		t.Fatalf("guest session was lost after /ui/console: %d %s", w.Code, w.Body.String())
	}
}
