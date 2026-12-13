package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/danieldin95/lightstar/pkg/service"
)

// TestClusterAccessMatrix pins the manager authorization matrix: administrators
// read and write, a password session whose account is a guest is a read-only
// viewer, and token identities are authorized by their cluster scopes. The
// node-facing guest read-only semantics must not leak manager writes.
func TestClusterAccessMatrix(t *testing.T) {
	v1Fixture(t)

	readToken := func(name string, scopes []string) string {
		t.Helper()
		_, plain, err := service.SERVICE.Tokens.Create(name, "admin", scopes, time.Time{})
		if err != nil {
			t.Fatalf("create %s token: %v", name, err)
		}
		return plain
	}
	clusterRead := readToken("cluster-read", []string{service.ScopeClusterR})
	clusterWrite := readToken("cluster-write", []string{service.ScopeClusterRW})
	nodeOnly := readToken("node-only", []string{service.ScopeNodeFactsR})

	type testCase struct {
		name   string
		method string
		user   string
		pass   string
		token  string
		want   int
	}
	cases := []testCase{
		{name: "anonymous read", method: http.MethodGet, want: http.StatusUnauthorized},

		{name: "admin read", method: http.MethodGet, user: "admin", pass: "admin-secret", want: http.StatusNoContent},
		{name: "admin write", method: http.MethodPost, user: "admin", pass: "admin-secret", want: http.StatusNoContent},
		{name: "admin delete", method: http.MethodDelete, user: "admin", pass: "admin-secret", want: http.StatusNoContent},

		{name: "guest read", method: http.MethodGet, user: "bob", pass: "bob-secret", want: http.StatusNoContent},
		{name: "guest head", method: http.MethodHead, user: "bob", pass: "bob-secret", want: http.StatusNoContent},
		{name: "guest write", method: http.MethodPost, user: "bob", pass: "bob-secret", want: http.StatusForbidden},
		{name: "guest patch", method: http.MethodPatch, user: "bob", pass: "bob-secret", want: http.StatusForbidden},
		{name: "guest delete", method: http.MethodDelete, user: "bob", pass: "bob-secret", want: http.StatusForbidden},

		{name: "cluster:r read", method: http.MethodGet, token: clusterRead, want: http.StatusNoContent},
		{name: "cluster:r write", method: http.MethodPost, token: clusterRead, want: http.StatusForbidden},
		{name: "cluster:rw read", method: http.MethodGet, token: clusterWrite, want: http.StatusNoContent},
		{name: "cluster:rw write", method: http.MethodPost, token: clusterWrite, want: http.StatusNoContent},
		{name: "node-only token read", method: http.MethodGet, token: nodeOnly, want: http.StatusForbidden},
		{name: "node-only token write", method: http.MethodPost, token: nodeOnly, want: http.StatusForbidden},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			req := httptest.NewRequest(c.method, "http://lightstar/api/v1/nodes", nil)
			if c.token != "" {
				req.Header.Set("Authorization", "Bearer "+c.token)
			} else if c.user != "" {
				req.SetBasicAuth(c.user, c.pass)
			}
			w := httptest.NewRecorder()
			if clusterAccessAllowed(w, req) {
				w.WriteHeader(http.StatusNoContent)
			}
			if w.Code != c.want {
				t.Fatalf("%s %s = %d, want %d (%s)", c.method, req.URL.Path, w.Code, c.want, w.Body.String())
			}
			if c.want == http.StatusForbidden {
				if code := decodeError(t, w.Body.String()).Error.Code; code != "forbidden" {
					t.Fatalf("%s error code = %q", c.name, code)
				}
			}
			// Every response carries the correlation headers, including denials.
			if w.Header().Get("X-LightStar-Request-Id") == "" {
				t.Fatalf("%s missing request id", c.name)
			}
			if w.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("%s cache-control = %q", c.name, w.Header().Get("Cache-Control"))
			}
		})
	}
}
