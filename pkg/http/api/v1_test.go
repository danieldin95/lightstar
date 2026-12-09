package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
	"github.com/gorilla/mux"
)

// v1Fixture installs temporary users and tokens and returns the admin
// password. Every test restores the shared service state.
func v1Fixture(t *testing.T) string {
	t.Helper()
	oldUsers, oldTokens := service.SERVICE.Users, service.SERVICE.Tokens
	t.Cleanup(func() {
		service.SERVICE.Users, service.SERVICE.Tokens = oldUsers, oldTokens
	})
	dir := t.TempDir()
	data := `{
		"admin": {"type":"admin", "password":"admin-secret"},
		"bob":   {"type":"guest", "password":"bob-secret", "instances":[]}
	}`
	path := filepath.Join(dir, "auth.json")
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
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
	return "admin-secret"
}

func v1Router() *mux.Router {
	router := mux.NewRouter()
	V1{}.Router(router)
	return router
}

type createdToken struct {
	Id     string   `json:"id"`
	Name   string   `json:"name"`
	User   string   `json:"user"`
	Token  string   `json:"token"`
	Scopes []string `json:"scopes"`
}

func createToken(t *testing.T, router *mux.Router, password, body string) createdToken {
	t.Helper()
	req := httptest.NewRequest("POST", "http://lightstar/api/v1/token", strings.NewReader(body))
	req.SetBasicAuth("admin", password)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("create token: %d %s", w.Code, w.Body.String())
	}
	var token createdToken
	if err := json.Unmarshal(w.Body.Bytes(), &token); err != nil {
		t.Fatal(err)
	}
	if token.Token == "" {
		t.Fatal("token plaintext was not returned")
	}
	return token
}

func TestV1TokenLifecycle(t *testing.T) {
	password := v1Fixture(t)
	router := v1Router()

	token := createToken(t, router, password, `{"name":"ci","scopes":["instance:rw","template:r"],"expires":"1h"}`)
	if token.User != "admin" || token.Name != "ci" {
		t.Fatalf("token = %+v", token)
	}
	if len(token.Scopes) != 2 || token.Scopes[0] != service.ScopeInstanceRW {
		t.Fatalf("scopes = %v", token.Scopes)
	}

	// The token authenticates a v1 request.
	req := httptest.NewRequest("GET", "http://lightstar/api/v1/health", nil)
	req.Header.Set("Authorization", "Bearer "+token.Token)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("health with token: %d %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), token.Token) {
		t.Fatal("health response leaked the token")
	}

	// List never returns the plaintext or the hash.
	req = httptest.NewRequest("GET", "http://lightstar/api/v1/token", nil)
	req.SetBasicAuth("admin", password)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("list tokens: %d %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), token.Token) || strings.Contains(w.Body.String(), "hash") {
		t.Fatalf("token list leaked secret material: %s", w.Body.String())
	}

	// Revocation takes effect immediately.
	req = httptest.NewRequest("DELETE", "http://lightstar/api/v1/token/"+token.Id, nil)
	req.SetBasicAuth("admin", password)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("delete token: %d %s", w.Code, w.Body.String())
	}
	req = httptest.NewRequest("GET", "http://lightstar/api/v1/health", nil)
	req.Header.Set("Authorization", "Bearer "+token.Token)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("revoked token accepted: %d", w.Code)
	}
}

func TestV1TokenSelf(t *testing.T) {
	password := v1Fixture(t)
	router := v1Router()
	token := createToken(t, router, password, `{"name":"ci","scopes":["instance:rw","secret:r"],"expires":"1h"}`)

	req := httptest.NewRequest("GET", "http://lightstar/api/v1/token/self", nil)
	req.Header.Set("Authorization", "Bearer "+token.Token)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("token self = %d %s", w.Code, w.Body.String())
	}
	var self schema.ListToken
	if err := json.Unmarshal(w.Body.Bytes(), &self); err != nil {
		t.Fatal(err)
	}
	if self.Name != "ci" || self.User != "admin" || len(self.Scopes) != 2 {
		t.Fatalf("token self = %+v", self)
	}
	if strings.Contains(w.Body.String(), token.Token) || strings.Contains(w.Body.String(), "hash") {
		t.Fatalf("token self leaked secret material: %s", w.Body.String())
	}

	// Session/Basic identities are not tokens.
	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("GET", "http://lightstar/api/v1/token/self", "admin", password, ""))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("token self without bearer = %d %s", w.Code, w.Body.String())
	}
}

func TestV1TokenRequiresAdmin(t *testing.T) {
	password := v1Fixture(t)
	router := v1Router()
	limited := createToken(t, router, password, `{"name":"read-only","scopes":["instance:r"]}`)

	// A token scoped to instance:r is not an administrator.
	req := httptest.NewRequest("POST", "http://lightstar/api/v1/token", strings.NewReader(`{"name":"escalate"}`))
	req.Header.Set("Authorization", "Bearer "+limited.Token)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("scoped token created another token: %d %s", w.Code, w.Body.String())
	}

	// Guest credentials cannot create tokens either.
	req = httptest.NewRequest("POST", "http://lightstar/api/v1/token", strings.NewReader(`{"name":"guest-token"}`))
	req.SetBasicAuth("bob", "bob-secret")
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("guest created a token: %d %s", w.Code, w.Body.String())
	}
}

func TestV1TokenValidation(t *testing.T) {
	password := v1Fixture(t)
	router := v1Router()
	cases := []struct {
		name string
		body string
	}{
		{"missing name", `{"scopes":["instance:rw"]}`},
		{"unknown scope", `{"name":"bad","scopes":["everything"]}`},
		{"bad expires", `{"name":"bad","expires":"tomorrow"}`},
		{"invalid json", `{"name":`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			req := httptest.NewRequest("POST", "http://lightstar/api/v1/token", strings.NewReader(c.body))
			req.SetBasicAuth("admin", password)
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)
			if w.Code != http.StatusBadRequest && w.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d, want 400/422: %s", w.Code, w.Body.String())
			}
			if !strings.Contains(w.Body.String(), `"error"`) {
				t.Fatalf("error envelope missing: %s", w.Body.String())
			}
		})
	}
}

func TestV1HealthIsAuthenticated(t *testing.T) {
	v1Fixture(t)
	router := v1Router()

	req := httptest.NewRequest("GET", "http://lightstar/api/v1/health", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated health: %d %s", w.Code, w.Body.String())
	}
}

func TestHasScope(t *testing.T) {
	tokenUser := schema.User{Token: "ci", Scopes: []string{service.ScopeInstanceR}}
	if !HasScope(tokenUser, service.ScopeInstanceR) {
		t.Fatal("granted scope rejected")
	}
	if HasScope(tokenUser, service.ScopeInstanceRW) {
		t.Fatal("missing scope accepted")
	}
	tokenUser.Scopes = append(tokenUser.Scopes, service.ScopeAdmin)
	if !HasScope(tokenUser, service.ScopeInstanceRW) {
		t.Fatal("admin scope does not grant every scope")
	}
	// Session and Basic users keep their role permissions.
	if !HasScope(schema.User{Type: "guest"}, service.ScopeInstanceRW) {
		t.Fatal("non-token identity was scope limited")
	}
}
