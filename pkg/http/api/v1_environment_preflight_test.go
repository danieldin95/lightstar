package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/danieldin95/lightstar/pkg/service"
)

func TestEnvironmentPreflightEndpoint(t *testing.T) {
	password := automationFixture(t)
	if _, err := service.SERVICE.Secrets.CreateDeployKey("git-key"); err != nil {
		t.Fatal(err)
	}
	old := preflightProject
	t.Cleanup(func() { preflightProject = old })

	var gotURL, gotRef, gotKey string
	preflightProject = func(url, ref, key string) (string, error) {
		gotURL, gotRef, gotKey = url, ref, key
		return "github.com ssh-ed25519 AAAA\n", nil
	}
	w := httptest.NewRecorder()
	v1Router().ServeHTTP(w, basicRequest("POST", "/api/v1/environment/preflight", "admin", password,
		`{"url":"git@github.com:acme/app.git","ref":"main","secretRef":"git-key"}`))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"ok":true`) {
		t.Fatalf("preflight = %d %s", w.Code, w.Body.String())
	}
	if gotURL != "git@github.com:acme/app.git" || gotRef != "main" ||
		!strings.HasPrefix(gotKey, "-----BEGIN OPENSSH PRIVATE KEY-----") {
		t.Fatalf("preflight args = %q %q %q", gotURL, gotRef, gotKey[:16])
	}

	preflightProject = func(url, ref, key string) (string, error) {
		if key != "" {
			t.Errorf("public repository received a deploy key")
		}
		return "", nil
	}
	w = httptest.NewRecorder()
	v1Router().ServeHTTP(w, basicRequest("POST", "/api/v1/environment/preflight", "admin", password,
		`{"url":"https://github.com/acme/app.git"}`))
	if w.Code != http.StatusOK {
		t.Fatalf("public preflight = %d %s", w.Code, w.Body.String())
	}

	preflightProject = func(string, string, string) (string, error) {
		return "", fmt.Errorf("Permission denied (publickey)")
	}
	w = httptest.NewRecorder()
	v1Router().ServeHTTP(w, basicRequest("POST", "/api/v1/environment/preflight", "admin", password,
		`{"url":"git@github.com:acme/app.git","secretRef":"git-key"}`))
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "project_unreachable") ||
		!strings.Contains(w.Body.String(), "Permission denied (publickey)") {
		t.Fatalf("unreachable preflight = %d %s", w.Code, w.Body.String())
	}
}

func TestEnvironmentPreflightValidation(t *testing.T) {
	password := automationFixture(t)
	cases := []struct {
		body string
		code int
	}{
		{`{"url":""}`, http.StatusUnprocessableEntity},
		{`{"url":"git@github.com:acme/app.git","secretRef":"missing"}`, http.StatusUnprocessableEntity},
		{`{`, http.StatusBadRequest},
	}
	for _, tc := range cases {
		w := httptest.NewRecorder()
		v1Router().ServeHTTP(w, basicRequest("POST", "/api/v1/environment/preflight", "admin", password, tc.body))
		if w.Code != tc.code {
			t.Fatalf("body %s = %d %s", tc.body, w.Code, w.Body.String())
		}
	}
}

func TestEnvironmentPreflightTimeout(t *testing.T) {
	password := automationFixture(t)
	release := make(chan struct{})
	oldPreflight, oldTimeout := preflightProject, environmentPreflightTimeout
	t.Cleanup(func() {
		preflightProject, environmentPreflightTimeout = oldPreflight, oldTimeout
		close(release)
	})
	preflightProject = func(string, string, string) (string, error) {
		<-release
		return "", nil
	}
	environmentPreflightTimeout = 50 * time.Millisecond
	w := httptest.NewRecorder()
	v1Router().ServeHTTP(w, basicRequest("POST", "/api/v1/environment/preflight", "admin", password,
		`{"url":"https://example.invalid/repo.git"}`))
	if w.Code != http.StatusGatewayTimeout || !strings.Contains(w.Body.String(), "project_timeout") {
		t.Fatalf("timeout preflight = %d %s", w.Code, w.Body.String())
	}
}
