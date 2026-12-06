package http

import (
	"bytes"
	"encoding/base64"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/danieldin95/lightstar/pkg/http/api"
	"github.com/danieldin95/lightstar/pkg/libstar"
	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
)

func authFixture(t *testing.T) {
	t.Helper()
	oldUsers, oldSessions, oldHistory := service.SERVICE.Users, service.SERVICE.Session, service.SERVICE.History
	oldTokens := service.SERVICE.Tokens
	oldStatic := api.GetStatic()
	t.Cleanup(func() {
		service.SERVICE.Users, service.SERVICE.Session, service.SERVICE.History = oldUsers, oldSessions, oldHistory
		service.SERVICE.Tokens = oldTokens
		api.SetStatic(oldStatic)
		readCache.Clear()
	})
	dir := t.TempDir()
	path := filepath.Join(dir, "auth.json")
	if err := os.WriteFile(path, []byte(`{"admin":{"type":"admin","password":"login-secret"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	service.SERVICE.Users = &service.Users{}
	if err := service.SERVICE.Users.Load(path); err != nil {
		t.Fatal(err)
	}
	service.SERVICE.Tokens = &service.Tokens{}
	if err := service.SERVICE.Tokens.Load(filepath.Join(dir, "tokens.json")); err != nil {
		t.Fatal(err)
	}
	service.SERVICE.Session = &service.Session{}
	if err := service.SERVICE.Session.Load(filepath.Join(dir, "session.json")); err != nil {
		t.Fatal(err)
	}
	service.SERVICE.History = &service.History{}
	if err := os.Mkdir(filepath.Join(dir, "ui"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ui", "login.html"), []byte("{{.Error}}"), 0600); err != nil {
		t.Fatal(err)
	}
	api.SetStatic(dir)
	readCache.Clear()
}

func loginCookie(t *testing.T, scheme string) *http.Cookie {
	t.Helper()
	form := url.Values{"name": {"admin"}, "password": {"login-secret"}}
	req := httptest.NewRequest("POST", scheme+"://lightstar/ui/login", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	Login{}.Login(w, req)
	if w.Code != http.StatusMovedPermanently {
		t.Fatalf("login failed: %d %s", w.Code, w.Body.String())
	}
	for _, cookie := range w.Result().Cookies() {
		if cookie.Name == "token" && cookie.Value != "" {
			if !cookie.HttpOnly || cookie.SameSite != http.SameSiteLaxMode || cookie.Secure != (scheme == "https") {
				t.Fatalf("incorrect session cookie attributes: %+v", cookie)
			}
			return cookie
		}
	}
	t.Fatal("missing token cookie")
	return nil
}

func TestLoginSessionAndPasswordRevocation(t *testing.T) {
	for _, scheme := range []string{"http", "https"} {
		t.Run(scheme, func(t *testing.T) {
			authFixture(t)
			token := loginCookie(t, scheme)
			req := httptest.NewRequest("GET", scheme+"://lightstar/api/user", nil)
			req.AddCookie(token)
			if _, ok := api.GetUser(req); !ok {
				t.Fatal("valid session rejected")
			}
			sess := service.SERVICE.Session.Get(token.Value)
			if sess == nil || sess.Value != "" || sess.User != "admin" {
				t.Fatal("session contains credentials or lacks identity")
			}
			data, _ := os.ReadFile(service.SERVICE.Session.File)
			if bytes.Contains(data, []byte("login-secret")) || bytes.Contains(data, []byte(base64.StdEncoding.EncodeToString([]byte("admin:login-secret")))) {
				t.Fatal("credentials persisted in session")
			}
			w := httptest.NewRecorder()
			NewServer("", "", "").Middleware(http.HandlerFunc(api.User{}.Get)).ServeHTTP(w, req)
			if w.Code != http.StatusOK {
				t.Fatalf("authenticated API rejected: %d", w.Code)
			}
			for _, secret := range []string{"login-secret", "passwordHash", "authVersion", token.Value} {
				if strings.Contains(w.Body.String(), secret) {
					t.Fatal("credential exposed by user API")
				}
			}
			if err := service.SERVICE.Users.SetPass("admin", "login-secret", "changed-secret"); err != nil {
				t.Fatal(err)
			}
			if _, ok := api.GetUser(req); ok {
				t.Fatal("old session survives password change")
			}
		})
	}
}

func TestLogoutRevokesSessionOnDisk(t *testing.T) {
	authFixture(t)
	token := loginCookie(t, "https")
	req := httptest.NewRequest("GET", "https://lightstar/ui/login", nil)
	req.AddCookie(token)
	w := httptest.NewRecorder()
	Login{}.Login(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("logout failed: %d", w.Code)
	}
	reloaded := &service.Session{}
	if err := reloaded.Load(service.SERVICE.Session.File); err != nil {
		t.Fatal(err)
	}
	if reloaded.Get(token.Value) != nil {
		t.Fatal("logout session remains on disk")
	}
	if _, ok := api.GetUser(req); ok {
		t.Fatal("logged-out token accepted")
	}
}

func TestInvalidAuthenticationAndCredentialLogs(t *testing.T) {
	authFixture(t)
	var logs bytes.Buffer
	oldLog := log.Writer()
	log.SetOutput(&logs)
	libstar.SetLog(0)
	t.Cleanup(func() { log.SetOutput(oldLog); libstar.SetLog(2) })
	server := NewServer("", "", "")
	req := httptest.NewRequest("GET", "https://lightstar/api/user?password=console-secret", nil)
	req.SetBasicAuth("admin", "login-secret")
	if !server.IsAuth(httptest.NewRecorder(), req) {
		t.Fatal("valid basic credentials rejected")
	}
	server.LogRequest(req)
	req.SetBasicAuth("admin", "wrong-secret")
	if server.IsAuth(httptest.NewRecorder(), req) {
		t.Fatal("wrong password accepted")
	}
	req.Header.Del("Authorization")
	req.AddCookie(&http.Cookie{Name: "token", Value: "invalid"})
	if server.IsAuth(httptest.NewRecorder(), req) {
		t.Fatal("unknown session accepted")
	}
	service.SERVICE.Session.Add(&schema.Session{Uuid: "invalid", Value: base64.StdEncoding.EncodeToString([]byte("admin:login-secret")), Expires: time.Now().Add(time.Hour).Format(time.RFC3339)})
	if server.IsAuth(httptest.NewRecorder(), req) {
		t.Fatal("legacy credential session accepted")
	}
	for _, secret := range []string{"login-secret", "wrong-secret", "console-secret", base64.StdEncoding.EncodeToString([]byte("admin:login-secret"))} {
		if strings.Contains(logs.String(), secret) {
			t.Fatal("credentials leaked to logs")
		}
	}
}

func TestMiddlewarePublicRoutes(t *testing.T) {
	authFixture(t)
	server := NewServer("", "", "")
	handler := server.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	cases := []struct {
		name   string
		method string
		target string
		status int
	}{
		{"login page", "GET", "https://lightstar/ui/login", http.StatusNoContent},
		{"static asset", "GET", "https://lightstar/static/css/main.css", http.StatusNoContent},
		{"api requires auth", "GET", "https://lightstar/api/me", http.StatusUnauthorized},
		{"guest page requires auth", "GET", "https://lightstar/ui/index", http.StatusMovedPermanently},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, httptest.NewRequest(c.method, c.target, nil))
			if w.Code != c.status {
				t.Fatalf("status = %d, want %d", w.Code, c.status)
			}
		})
	}
}

func TestLoginAuditTrail(t *testing.T) {
	authFixture(t)
	failForm := url.Values{"name": {"admin"}, "password": {"wrong-secret"}}
	req := httptest.NewRequest("POST", "http://lightstar/ui/login", strings.NewReader(failForm.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	Login{}.Login(httptest.NewRecorder(), req)

	fails, total := service.SERVICE.History.Query(service.HistoryFilter{Action: "auth.login", Limit: -1})
	if total != 1 || fails[0].Status != 401 || fails[0].User != "admin" || fails[0].Result != "invalid credentials" {
		t.Fatalf("failed login audit = %+v", fails)
	}

	token := loginCookie(t, "http")
	logins, _ := service.SERVICE.History.Query(service.HistoryFilter{Action: "auth.login", Limit: -1})
	if len(logins) != 2 || logins[0].Status != 200 || logins[0].Target != "admin" {
		t.Fatalf("successful login audit = %+v", logins)
	}

	logout := httptest.NewRequest("GET", "http://lightstar/ui/login", nil)
	logout.AddCookie(token)
	Login{}.Login(httptest.NewRecorder(), logout)
	logouts, total := service.SERVICE.History.Query(service.HistoryFilter{Action: "auth.logout", Limit: -1})
	if total != 1 || logouts[0].User != "admin" || logouts[0].Target != "admin" {
		t.Fatalf("logout audit = %+v", logouts)
	}

	records, _ := service.SERVICE.History.Query(service.HistoryFilter{Limit: -1})
	for _, record := range records {
		for _, field := range []string{record.Result, record.Url, record.Target} {
			if strings.Contains(field, "login-secret") || strings.Contains(field, "wrong-secret") {
				t.Fatal("password leaked into the audit log")
			}
		}
	}
}
