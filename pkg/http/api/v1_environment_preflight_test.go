package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/danieldin95/lightstar/pkg/bootstrap"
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

func TestEnvironmentPreflightSeparateAuto(t *testing.T) {
	password := automationFixture(t)
	if _, err := service.SERVICE.Secrets.CreateDeployKey("project-key"); err != nil {
		t.Fatal(err)
	}
	if _, err := service.SERVICE.Secrets.CreateDeployKey("auto-key"); err != nil {
		t.Fatal(err)
	}
	old := preflightProject
	t.Cleanup(func() { preflightProject = old })
	var calls []string
	preflightProject = func(url, ref, key string) (string, error) {
		calls = append(calls, url+"@"+ref)
		if key == "" {
			t.Errorf("repository %s received no deploy key", url)
		}
		return "github.com ssh-ed25519 AAAA\n", nil
	}
	router := v1Router()
	w := httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("POST", "/api/v1/environment/preflight", "admin", password,
		`{"url":"git@github.com:acme/app.git","ref":"main","secretRef":"project-key",
			"auto":{"url":"git@github.com:acme/star-auto.git","ref":"auto-main","secretRef":"auto-key"}}`))
	if w.Code != http.StatusOK {
		t.Fatalf("preflight = %d %s", w.Code, w.Body.String())
	}
	if len(calls) != 2 || calls[0] != "git@github.com:acme/app.git@main" ||
		calls[1] != "git@github.com:acme/star-auto.git@auto-main" {
		t.Fatalf("preflight calls = %v", calls)
	}

	preflightProject = func(url, ref, key string) (string, error) {
		if strings.Contains(url, "star-auto") {
			return "", fmt.Errorf("fatal: repository not found")
		}
		return "", nil
	}
	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("POST", "/api/v1/environment/preflight", "admin", password,
		`{"url":"git@github.com:acme/app.git","auto":{"url":"git@github.com:acme/star-auto.git"}}`))
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "automation repository") {
		t.Fatalf("auto preflight failure = %d %s", w.Code, w.Body.String())
	}

	// Omitting the automation key reuses the project deploy key.
	var keys []string
	preflightProject = func(url, ref, key string) (string, error) {
		keys = append(keys, key)
		return "", nil
	}
	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("POST", "/api/v1/environment/preflight", "admin", password,
		`{"url":"git@github.com:acme/app.git","secretRef":"project-key",
			"auto":{"url":"git@github.com:acme/star-auto.git"}}`))
	if w.Code != http.StatusOK {
		t.Fatalf("inherited-key preflight = %d %s", w.Code, w.Body.String())
	}
	if len(keys) != 2 || keys[0] == "" || keys[0] != keys[1] {
		t.Fatalf("inherited-key preflight keys = %v", keys)
	}
}

// TestEnvironmentPreflightNodeScope checks that the node service token can
// run the repository preflight through the manager's node proxy.
func TestEnvironmentPreflightNodeScope(t *testing.T) {
	password := automationFixture(t)
	router := v1Router()
	token := nodeScopeToken(t, password, "preflight-node", service.ScopeNodeInstancesRW)
	old := preflightProject
	t.Cleanup(func() { preflightProject = old })
	preflightProject = func(url, ref, key string) (string, error) {
		if url != "https://github.com/acme/app.git" {
			t.Errorf("preflight url = %q", url)
		}
		return "", nil
	}
	req := bearerTokenRequest("POST", "/api/v1/environment/preflight", token,
		`{"url":"https://github.com/acme/app.git"}`)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("node-scope preflight = %d %s", w.Code, w.Body.String())
	}
}

func TestEnvironmentPreflightReturnsBranches(t *testing.T) {
	password := automationFixture(t)
	router := v1Router()
	old := preflightProjectBranches
	t.Cleanup(func() { preflightProjectBranches = old })
	preflightProjectBranches = func(url, ref, key string) (bootstrap.PreflightResult, error) {
		if url == "https://github.com/acme/star-auto.git" {
			return bootstrap.PreflightResult{Branches: []string{"auto-main"}}, nil
		}
		return bootstrap.PreflightResult{Branches: []string{"main", "dev"}}, nil
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("POST", "/api/v1/environment/preflight", "admin", password,
		`{"url":"https://github.com/acme/app.git","branches":true,
			"auto":{"url":"https://github.com/acme/star-auto.git","branches":true}}`))
	if w.Code != http.StatusOK {
		t.Fatalf("branches preflight = %d %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"branches":["main","dev"]`) ||
		!strings.Contains(w.Body.String(), `"autoBranches":["auto-main"]`) {
		t.Fatalf("branches preflight body = %s", w.Body.String())
	}
}
