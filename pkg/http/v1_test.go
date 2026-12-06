package http

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/danieldin95/lightstar/pkg/service"
)

func TestPublicHealthRoute(t *testing.T) {
	authFixture(t)
	server := NewServer("", "", "")
	handler := server.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest("GET", "https://lightstar/api/health", nil))
	if w.Code != http.StatusNoContent {
		t.Fatalf("public health status = %d", w.Code)
	}

	// The detailed v1 health endpoint still requires authentication.
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest("GET", "https://lightstar/api/v1/health", nil))
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("v1 health without auth = %d", w.Code)
	}
}

func TestBearerTokenMiddleware(t *testing.T) {
	authFixture(t)
	token, plain, err := service.SERVICE.Tokens.Create("ci", "admin", []string{service.ScopeAdmin}, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	server := NewServer("", "", "")
	handler := server.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))

	request := func(plain string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", "https://lightstar/api/v1/health", nil)
		req.Header.Set("Authorization", "Bearer "+plain)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		return w
	}

	if w := request(plain); w.Code != http.StatusNoContent {
		t.Fatalf("valid token rejected: %d", w.Code)
	}
	if _, err := service.SERVICE.Tokens.Del(token.Id); err != nil {
		t.Fatal(err)
	}
	if w := request(plain); w.Code != http.StatusUnauthorized {
		t.Fatalf("revoked token accepted: %d", w.Code)
	}

	// A malformed Bearer header must not silently fall back to Basic auth.
	req := httptest.NewRequest("GET", "https://lightstar/api/v1/health", nil)
	req.SetBasicAuth("admin", "login-secret")
	req.Header.Set("Authorization", "Bearer lst_invalid")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("invalid bearer fell back to Basic: %d", w.Code)
	}
}

func TestTokenAuditIdentity(t *testing.T) {
	authFixture(t)
	token, plain, err := service.SERVICE.Tokens.Create("ci", "admin", []string{service.ScopeAdmin}, time.Time{})
	if err != nil || token.Name != "ci" {
		t.Fatal(err)
	}
	server := NewServer("", "", "")
	handler := server.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"message":"created"}`))
	}))
	req := httptest.NewRequest("POST", "https://lightstar/api/v1/instance", strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer "+plain)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("audited request status = %d", w.Code)
	}
	records, _ := service.SERVICE.History.Query(service.HistoryFilter{Limit: -1})
	found := false
	for _, record := range records {
		if record.User == "token:ci" {
			found = true
		}
		if strings.Contains(record.User, plain) {
			t.Fatal("plaintext token leaked into audit")
		}
	}
	if !found {
		t.Fatalf("token identity missing from audit: %+v", records)
	}
}
