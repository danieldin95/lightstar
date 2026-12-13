package http

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/danieldin95/lightstar/pkg/http/api"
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

	// The cluster dashboard itself is behind the login redirect.
	req := httptest.NewRequest(http.MethodGet, "/ui", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusMovedPermanently && w.Code != http.StatusFound {
		t.Fatalf("GET /ui = %d, want a redirect to /ui/login", w.Code)
	}
}
