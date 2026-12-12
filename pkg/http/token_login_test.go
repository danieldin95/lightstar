package http

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/danieldin95/lightstar/pkg/http/api"
	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
	"github.com/gorilla/mux"
)

// tokenLoginFixture extends authFixture with a guest account used to check
// per-user tokens, keeping every test on temporary auth/token/session files.
func tokenLoginFixture(t *testing.T) {
	t.Helper()
	authFixture(t)
	guest := &schema.User{Name: "bob", Type: "guest", Password: "bob-secret"}
	if err := service.SERVICE.Users.Add(guest); err != nil {
		t.Fatal(err)
	}
}

// fixtureToken creates a token directly in the service store.
func fixtureToken(t *testing.T, name, owner string, scopes []string) (schema.Token, string) {
	t.Helper()
	token, plain, err := service.SERVICE.Tokens.Create(name, owner, scopes, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	return token, plain
}

func sessionCookie(w *httptest.ResponseRecorder) *http.Cookie {
	for _, cookie := range w.Result().Cookies() {
		if cookie.Name == "token" && cookie.Value != "" {
			return cookie
		}
	}
	return nil
}

func postLogin(t *testing.T, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest("POST", "http://lightstar/ui/login", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	Login{}.Login(w, req)
	return w
}

// tokenLogin posts the dedicated token field of the login form and returns the
// new session cookie.
func tokenLogin(t *testing.T, plain string) *http.Cookie {
	t.Helper()
	w := postLogin(t, url.Values{"token": {plain}})
	if w.Code != http.StatusMovedPermanently {
		t.Fatalf("token login failed: %d %s", w.Code, w.Body.String())
	}
	cookie := sessionCookie(w)
	if cookie == nil {
		t.Fatal("token login did not set a session cookie")
	}
	if !cookie.HttpOnly || cookie.SameSite != http.SameSiteLaxMode || cookie.Secure {
		t.Fatalf("incorrect session cookie attributes: %+v", cookie)
	}
	return cookie
}

// loginRouter mounts the middleware plus the two handlers used to prove that a
// token-backed session carries its scope through the HTTP layer.
func loginRouter() *mux.Router {
	router := mux.NewRouter()
	router.Use(NewServer("", "", "").Middleware)
	router.HandleFunc("/api/v1/health", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}).Methods("GET")
	router.HandleFunc("/api/v1/task/{id}", api.Automation{}.TaskDelete).Methods("DELETE")
	return router
}

// POST /ui/login with the token field creates a session that carries the token
// identity, its scopes and an audit trail without ever storing the plaintext.
func TestTokenLoginSessionIdentity(t *testing.T) {
	tokenLoginFixture(t)
	token, plain := fixtureToken(t, "ci-runner", "admin", []string{service.ScopeInstanceR})

	cookie := tokenLogin(t, plain)
	sess := service.SERVICE.Session.Get(cookie.Value)
	if sess == nil || sess.User != "admin" || sess.Value != "" {
		t.Fatalf("session = %+v", sess)
	}
	if sess.Token != token.Name || sess.TokenId != token.Id {
		t.Fatalf("session token identity = %+v", sess)
	}
	if len(sess.Scopes) != 1 || sess.Scopes[0] != service.ScopeInstanceR {
		t.Fatalf("session scopes = %v", sess.Scopes)
	}

	// The session must never persist the plaintext token.
	data, err := os.ReadFile(service.SERVICE.Session.File)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte(plain)) {
		t.Fatal("plaintext token persisted in session.json")
	}

	// The derived identity is the owner, with the token identity attached and
	// no password material.
	req := httptest.NewRequest("GET", "http://lightstar/api/v1/health", nil)
	req.AddCookie(cookie)
	user, ok := api.GetUser(req)
	if !ok {
		t.Fatal("token session rejected")
	}
	if user.Name != "admin" || user.Type != "admin" {
		t.Fatalf("token session user = %+v", user)
	}
	if user.Token != token.Name || user.TokenId != token.Id {
		t.Fatalf("token session identity = %+v", user)
	}
	if len(user.Scopes) != 1 || user.Scopes[0] != service.ScopeInstanceR {
		t.Fatalf("token session scopes = %v", user.Scopes)
	}
	if user.Password != "" || user.PasswordHash != "" {
		t.Fatal("token session exposed password material")
	}

	// The audit trail identifies the token, not the plaintext.
	logins, total := service.SERVICE.History.Query(service.HistoryFilter{Action: "auth.login", Limit: -1})
	if total != 1 || logins[0].Status != http.StatusOK || logins[0].User != "token:"+token.Name || logins[0].Target != "admin" {
		t.Fatalf("token login audit = %+v", logins)
	}
	for _, field := range []string{logins[0].User, logins[0].Result, logins[0].Url, logins[0].Target} {
		if strings.Contains(field, plain) {
			t.Fatal("plaintext token leaked into the audit log")
		}
	}

	// Middleware accepts the session and refreshes it without dropping the
	// token identity; the v1 handler still enforces the granted scope.
	router := loginRouter()
	req = httptest.NewRequest("GET", "http://lightstar/api/v1/health", nil)
	req.AddCookie(cookie)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusNoContent {
		t.Fatalf("token session rejected by middleware: %d %s", w.Code, w.Body.String())
	}
	refreshed := service.SERVICE.Session.Get(cookie.Value)
	if refreshed == nil || refreshed.TokenId != token.Id || refreshed.Token != token.Name {
		t.Fatalf("cookie refresh dropped the token identity: %+v", refreshed)
	}
	if len(refreshed.Scopes) != 1 || refreshed.Scopes[0] != service.ScopeInstanceR {
		t.Fatalf("cookie refresh dropped the scopes: %v", refreshed.Scopes)
	}

	req = httptest.NewRequest("DELETE", "http://lightstar/api/v1/task/t-1", nil)
	req.AddCookie(cookie)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("missing scope status = %d %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "instance:rw") {
		t.Fatalf("missing scope error = %s", w.Body.String())
	}
}

// A token pasted into the password field is also accepted as token login, which
// keeps scripts that filled the old password box working.
func TestTokenLoginViaPasswordField(t *testing.T) {
	tokenLoginFixture(t)
	token, plain := fixtureToken(t, "ci-password", "admin", []string{service.ScopeInstanceRW})

	w := postLogin(t, url.Values{"name": {"admin"}, "password": {plain}})
	if w.Code != http.StatusMovedPermanently {
		t.Fatalf("token-in-password login failed: %d %s", w.Code, w.Body.String())
	}
	cookie := sessionCookie(w)
	if cookie == nil {
		t.Fatal("token-in-password login did not set a session cookie")
	}
	sess := service.SERVICE.Session.Get(cookie.Value)
	if sess == nil || sess.Token != token.Name || sess.TokenId != token.Id {
		t.Fatalf("session = %+v", sess)
	}
	req := httptest.NewRequest("GET", "http://lightstar/api/v1/health", nil)
	req.AddCookie(cookie)
	if user, ok := api.GetUser(req); !ok || user.Token != token.Name {
		t.Fatalf("token-in-password session identity = %+v, %v", user, ok)
	}
}

// Invalid credentials keep the existing login page and error strings.
func TestTokenLoginRejectsInvalid(t *testing.T) {
	tokenLoginFixture(t)
	cases := []struct {
		name     string
		form     url.Values
		expected string
	}{
		{"invalid token field", url.Values{"token": {"lst_not-a-real-token"}}, "Invalid access token."},
		{"invalid token password", url.Values{"name": {"admin"}, "password": {"lst_not-a-real-token"}}, "Invalid access token."},
		{"invalid password", url.Values{"name": {"admin"}, "password": {"wrong-secret"}}, "Invalid username or password."},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := postLogin(t, c.form)
			if w.Code != http.StatusOK {
				t.Fatalf("failed login status = %d", w.Code)
			}
			if got := strings.TrimSpace(w.Body.String()); got != c.expected {
				t.Fatalf("login error = %q, want %q", got, c.expected)
			}
			if cookie := sessionCookie(w); cookie != nil {
				t.Fatalf("failed login set a session cookie: %+v", cookie)
			}
		})
	}
}

// Password login is unchanged: same redirect/cookie, and the session carries no
// token identity.
func TestPasswordLoginStillWorks(t *testing.T) {
	tokenLoginFixture(t)
	cookie := loginCookie(t, "http")
	req := httptest.NewRequest("GET", "http://lightstar/api/v1/health", nil)
	req.AddCookie(cookie)
	user, ok := api.GetUser(req)
	if !ok || user.Name != "admin" {
		t.Fatalf("password session rejected: %+v, %v", user, ok)
	}
	if user.Token != "" || user.TokenId != "" || len(user.Scopes) != 0 {
		t.Fatalf("password session gained a token identity: %+v", user)
	}
	sess := service.SERVICE.Session.Get(cookie.Value)
	if sess == nil || sess.TokenId != "" || sess.Token != "" || len(sess.Scopes) != 0 {
		t.Fatalf("password session = %+v", sess)
	}
	router := loginRouter()
	req = httptest.NewRequest("GET", "http://lightstar/api/v1/health", nil)
	req.AddCookie(cookie)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusNoContent {
		t.Fatalf("password session rejected by middleware: %d %s", w.Code, w.Body.String())
	}
}

// Revoking or expiring the token must invalidate every session derived from it,
// even though the cookie and the session record still exist.
func TestTokenSessionInvalidated(t *testing.T) {
	t.Run("revoked", func(t *testing.T) {
		tokenLoginFixture(t)
		token, plain := fixtureToken(t, "ci-revoked", "admin", nil)
		cookie := tokenLogin(t, plain)
		req := httptest.NewRequest("GET", "http://lightstar/api/v1/health", nil)
		req.AddCookie(cookie)
		if _, ok := api.GetUser(req); !ok {
			t.Fatal("token session rejected before revocation")
		}
		if deleted, err := service.SERVICE.Tokens.Del(token.Id); err != nil || !deleted {
			t.Fatalf("Del = %v, %v", deleted, err)
		}
		if service.SERVICE.Session.Get(cookie.Value) == nil {
			t.Fatal("test expected the session record to remain on disk")
		}
		if _, ok := api.GetUser(req); ok {
			t.Fatal("revoked token session accepted")
		}
		router := loginRouter()
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("revoked token session middleware status = %d %s", w.Code, w.Body.String())
		}
	})

	t.Run("expired", func(t *testing.T) {
		tokenLoginFixture(t)
		token, plain := fixtureToken(t, "ci-expired", "admin", nil)
		cookie := tokenLogin(t, plain)
		req := httptest.NewRequest("GET", "http://lightstar/api/v1/health", nil)
		req.AddCookie(cookie)
		if _, ok := api.GetUser(req); !ok {
			t.Fatal("token session rejected before expiry")
		}
		// Force the stored token past its expiry; GetByID prunes it.
		tokens := service.SERVICE.Tokens
		tokens.Lock.Lock()
		for _, item := range tokens.Tokens {
			if item != nil && item.Id == token.Id {
				item.Expires = time.Now().Add(-time.Minute).Format(time.RFC3339)
			}
		}
		tokens.Lock.Unlock()
		if _, ok := api.GetUser(req); ok {
			t.Fatal("expired token session accepted")
		}
	})
}

// HTTP Basic accepts an API token as the password for the token owner; the
// username is optional but must match the owner when present.
func TestBasicAuthWithTokenPassword(t *testing.T) {
	tokenLoginFixture(t)
	token, plain := fixtureToken(t, "bob-ci", "bob", []string{service.ScopeInstanceR})

	basicUser := func(name, pass string) (schema.User, bool) {
		req := httptest.NewRequest("GET", "http://lightstar/api/v1/health", nil)
		req.SetBasicAuth(name, pass)
		return api.GetUser(req)
	}

	user, ok := basicUser("bob", plain)
	if !ok || user.Name != "bob" || user.Token != token.Name || user.TokenId != token.Id {
		t.Fatalf("Basic owner token identity = %+v, %v", user, ok)
	}
	if len(user.Scopes) != 1 || user.Scopes[0] != service.ScopeInstanceR {
		t.Fatalf("Basic token scopes = %v", user.Scopes)
	}
	if user.Password != "" || user.PasswordHash != "" {
		t.Fatal("Basic token identity exposed password material")
	}
	if user, ok := basicUser("", plain); !ok || user.Name != "bob" {
		t.Fatalf("Basic with empty username = %+v, %v", user, ok)
	}
	if user, ok := basicUser("admin", plain); ok {
		t.Fatalf("token owner mismatch accepted: %+v", user)
	}
	if user, ok := basicUser("bob", "not-a-token"); ok {
		t.Fatalf("invalid Basic password accepted: %+v", user)
	}

	// A malformed Bearer token must not fall back to a valid cookie session.
	cookie := loginCookie(t, "http")
	req := httptest.NewRequest("GET", "http://lightstar/api/v1/health", nil)
	req.AddCookie(cookie)
	if _, ok := api.GetUser(req); !ok {
		t.Fatal("password cookie rejected before the Bearer check")
	}
	req.Header.Set("Authorization", "Bearer not-a-real-token")
	if user, ok := api.GetUser(req); ok {
		t.Fatalf("malformed Bearer fell back to the cookie: %+v", user)
	}
	req.Header.Set("Authorization", "Bearer "+plain)
	if user, ok := api.GetUser(req); !ok || user.Token != token.Name {
		t.Fatalf("Bearer token accepted? %+v, %v", user, ok)
	}
}

func stringList(value []string) string {
	return strings.Join(value, ",")
}

func assertStringList(t *testing.T, label string, got, want []string) {
	t.Helper()
	if stringList(got) != stringList(want) {
		t.Fatalf("%s = %v, want %v", label, got, want)
	}
}

// A token-backed session exposes its scopes and derived groups through the
// authenticated APIs and through the server-rendered Dashboard shell, while
// password sessions keep both fields absent.
func TestTokenSessionExposesPermissions(t *testing.T) {
	tokenLoginFixture(t)
	_, plain := fixtureToken(t, "perm-instance", "admin", []string{service.GroupInstanceRead, service.GroupCatalogRead})
	cookie := tokenLogin(t, plain)
	wantScopes := []string{service.ScopeInstanceR, service.ScopeTemplateR, service.ScopeImageR, service.ScopeSecretR}
	wantGroups := []string{service.GroupInstanceRead, service.GroupCatalogRead}

	// /api/me returns the caller's transient permissions.
	req := httptest.NewRequest("GET", "http://lightstar/api/me", nil)
	req.AddCookie(cookie)
	w := httptest.NewRecorder()
	api.User{}.Me(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("api/me = %d %s", w.Code, w.Body.String())
	}
	var me schema.User
	if err := json.Unmarshal(w.Body.Bytes(), &me); err != nil {
		t.Fatal(err)
	}
	assertStringList(t, "me scopes", me.Scopes, wantScopes)
	assertStringList(t, "me groups", me.Groups, wantGroups)
	if me.Token != "" || me.TokenId != "" {
		t.Fatalf("api/me leaked the token identity: %+v", me)
	}
	if strings.Contains(w.Body.String(), plain) || strings.Contains(w.Body.String(), "tokenId") {
		t.Fatalf("api/me leaked token material: %s", w.Body.String())
	}

	// /api/hyper builds the same Index for the navigation widget.
	req = httptest.NewRequest("GET", "http://lightstar/api/hyper", nil)
	req.AddCookie(cookie)
	w = httptest.NewRecorder()
	api.Hyper{}.Get(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("api/hyper = %d %s", w.Code, w.Body.String())
	}
	var index schema.Index
	if err := json.Unmarshal(w.Body.Bytes(), &index); err != nil {
		t.Fatal(err)
	}
	assertStringList(t, "hyper scopes", index.User.Scopes, wantScopes)
	assertStringList(t, "hyper groups", index.User.Groups, wantGroups)

	// The server-rendered shell carries the attributes the UI gates on. A
	// temporary index.html keeps the test hermetic; the shipped template is
	// checked separately below.
	uiDir := filepath.Join(api.GetStatic(), "ui")
	shell := `<hyper role="{{.User.Type}}" user="{{.User.Name}}" scopes="{{.User.ScopeAttr}}" groups="{{.User.GroupAttr}}"></hyper>`
	if err := os.WriteFile(filepath.Join(uiDir, "index.html"), []byte(shell), 0600); err != nil {
		t.Fatal(err)
	}
	req = httptest.NewRequest("GET", "http://lightstar/ui", nil)
	req.AddCookie(cookie)
	w = httptest.NewRecorder()
	UI{}.Home(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("ui home = %d %s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	for _, want := range []string{
		`scopes="instance:r template:r image:r secret:r"`,
		`groups="instance-read catalog-read"`,
		`role="admin"`,
		`user="admin"`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("rendered shell missing %s: %s", want, body)
		}
	}

	// Password sessions render empty permission attributes and omit the JSON
	// fields entirely.
	passwordCookie := loginCookie(t, "http")
	req = httptest.NewRequest("GET", "http://lightstar/api/me", nil)
	req.AddCookie(passwordCookie)
	w = httptest.NewRecorder()
	api.User{}.Me(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("password api/me = %d %s", w.Code, w.Body.String())
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(w.Body.Bytes(), &fields); err != nil {
		t.Fatal(err)
	}
	for _, omitted := range []string{"scopes", "groups", "token", "tokenId"} {
		if _, ok := fields[omitted]; ok {
			t.Fatalf("password session /api/me exposed %q: %s", omitted, w.Body.String())
		}
	}
	req = httptest.NewRequest("GET", "http://lightstar/ui", nil)
	req.AddCookie(passwordCookie)
	w = httptest.NewRecorder()
	UI{}.Home(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("password ui home = %d %s", w.Code, w.Body.String())
	}
	for _, want := range []string{`scopes=""`, `groups=""`, `role="admin"`} {
		if !strings.Contains(w.Body.String(), want) {
			t.Fatalf("password shell missing %s: %s", want, w.Body.String())
		}
	}
}

// The shipped Dashboard shell must keep wiring the permission attributes; the
// temporary template above only proves the Go plumbing.
func TestDashboardShellTemplateWiresPermissions(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("static", "ui", "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	shell := string(data)
	for _, want := range []string{
		`scopes="{{.User.ScopeAttr}}"`,
		`groups="{{.User.GroupAttr}}"`,
		`user="{{.User.Name}}"`,
		`role="{{.User.Type}}"`,
	} {
		if !strings.Contains(shell, want) {
			t.Fatalf("static/ui/index.html missing %s", want)
		}
	}
}

// Guest token sessions may reach the local v1 API (handlers enforce scopes),
// while the remote host proxy and non-admin password sessions keep the guest
// path policy.
func TestTokenGuestMiddlewareScopeGate(t *testing.T) {
	tokenLoginFixture(t)
	_, ciPlain := fixtureToken(t, "bob-ci", "bob", []string{service.GroupInstanceWrite})
	_, adminReadPlain := fixtureToken(t, "bob-catalog-read", "bob", []string{service.GroupCatalogRead})

	server := NewServer("", "", "")
	router := mux.NewRouter()
	router.Use(server.Middleware)
	api.V1{}.Router(router)
	// The real server proxies /host/{name}/api/ through its own route; register
	// it so the middleware (not the mux 404) decides on the remote request.
	Host{}.Router(router)

	serve := func(req *http.Request) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}

	// Local v1: the middleware lets a guest token through and the handler
	// enforces the scope, so the 403 is the JSON scope error.
	req := httptest.NewRequest("GET", "http://lightstar/api/v1/secret", nil)
	req.Header.Set("Authorization", "Bearer "+ciPlain)
	w := serve(req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("instance-write local secret = %d %s", w.Code, w.Body.String())
	}
	var envelope struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &envelope); err != nil || envelope.Error.Code != "forbidden" {
		t.Fatalf("instance-write local secret was not the handler scope error: %s", w.Body.String())
	}
	if strings.Contains(w.Body.String(), "Request not allowed") {
		t.Fatal("middleware blocked the local v1 token request")
	}

	// The same token still reads secrets when granted catalog-read.
	req = httptest.NewRequest("GET", "http://lightstar/api/v1/secret", nil)
	req.Header.Set("Authorization", "Bearer "+adminReadPlain)
	if w := serve(req); w.Code != http.StatusOK {
		t.Fatalf("catalog-read local secret = %d %s", w.Code, w.Body.String())
	}

	// Remote host proxies stay behind the guest path policy for token
	// identities as well.
	req = httptest.NewRequest("GET", "http://lightstar/host/edge/api/v1/secret", nil)
	req.Header.Set("Authorization", "Bearer "+adminReadPlain)
	w = serve(req)
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "Request not allowed") {
		t.Fatalf("remote proxy token gate = %d %s", w.Code, w.Body.String())
	}

	// Password guests keep the historical gate; administrators still pass.
	req = httptest.NewRequest("GET", "http://lightstar/api/v1/secret", nil)
	req.SetBasicAuth("bob", "bob-secret")
	w = serve(req)
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "Request not allowed") {
		t.Fatalf("guest Basic gate = %d %s", w.Code, w.Body.String())
	}
	req = httptest.NewRequest("GET", "http://lightstar/api/v1/secret", nil)
	req.SetBasicAuth("admin", "login-secret")
	if w := serve(req); w.Code != http.StatusOK {
		t.Fatalf("admin Basic local secret = %d %s", w.Code, w.Body.String())
	}
}
