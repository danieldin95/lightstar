package http

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/danieldin95/lightstar/pkg/service"
)

// The Automation Center dialogs need the local bridge/datastore lists to offer
// real choices. A scoped token may read only the list its write scope needs;
// everything else in the legacy admin API and every remote proxy stays gated.
func TestGuestTokenReadsAutomationMetadata(t *testing.T) {
	tokenLoginFixture(t)
	_, templateToken := fixtureToken(t, "tmpl-writer", "bob", []string{service.ScopeTemplateRW})
	_, imageToken := fixtureToken(t, "image-writer", "bob", []string{service.ScopeImageRW})
	_, ciToken := fixtureToken(t, "ci-runner", "bob", []string{service.ScopeInstanceRW})

	handler := NewServer("", "", "").Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	request := func(method, path, token, name, password string) int {
		readCache.Clear()
		req := httptest.NewRequest(method, "https://lightstar"+path, nil)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if name != "" {
			req.SetBasicAuth(name, password)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		return w.Code
	}

	cases := []struct {
		name     string
		method   string
		path     string
		token    string
		user     string
		password string
		want     int
	}{
		{"template writer may list bridges", http.MethodGet, "/api/bridge", templateToken, "", "", http.StatusNoContent},
		{"image writer may list datastores", http.MethodGet, "/api/datastore", imageToken, "", "", http.StatusNoContent},
		{"template writer may not list datastores", http.MethodGet, "/api/datastore", templateToken, "", "", http.StatusForbidden},
		{"image writer may not list bridges", http.MethodGet, "/api/bridge", imageToken, "", "", http.StatusForbidden},
		{"ci token may not list bridges", http.MethodGet, "/api/bridge", ciToken, "", "", http.StatusForbidden},
		{"guest password may not list bridges", http.MethodGet, "/api/bridge", "", "bob", "bob-secret", http.StatusForbidden},
		{"metadata read stays GET-only", http.MethodPost, "/api/bridge", templateToken, "", "", http.StatusForbidden},
		{"remote proxy stays gated", http.MethodGet, "/host/edge/api/bridge", templateToken, "", "", http.StatusForbidden},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := request(c.method, c.path, c.token, c.user, c.password); got != c.want {
				t.Fatalf("%s %s status = %d, want %d", c.method, c.path, got, c.want)
			}
		})
	}
}
