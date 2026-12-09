package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/danieldin95/lightstar/pkg/compute"
	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
)

func withPreflight(t *testing.T, fn func(string, string, string) (string, error)) {
	t.Helper()
	old := preflightProject
	preflightProject = fn
	t.Cleanup(func() { preflightProject = old })
}

func seedEnvironment(t *testing.T, environment schema.Environment) {
	t.Helper()
	if err := service.SERVICE.Environments.Add(environment); err != nil {
		t.Fatal(err)
	}
}

func TestSecretAPI(t *testing.T) {
	password := automationFixture(t)
	router := v1Router()

	// Admin creates a deploy key.
	w := httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("POST", "http://lightstar/api/v1/secret", "admin", password,
		`{"name":"gh-deploy","type":"ssh_deploy_key"}`))
	if w.Code != http.StatusCreated {
		t.Fatalf("create secret = %d: %s", w.Code, w.Body.String())
	}
	var created struct {
		Name      string `json:"name"`
		PublicKey string `json:"publicKey"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.PublicKey == "" || created.Name != "gh-deploy" {
		t.Fatalf("secret = %+v", created)
	}

	// Guests cannot read secrets.
	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("GET", "http://lightstar/api/v1/secret", "bob", "bob-secret", ""))
	if w.Code != http.StatusForbidden {
		t.Fatalf("guest secret list = %d", w.Code)
	}

	// An environment referencing the secret blocks deletion.
	seedEnvironment(t, schema.Environment{
		Name: "app", Image: "ubuntu-24.04", Owner: "admin",
		Project: schema.EnvironmentProject{
			Url:  "git@github.com:acme/app.git",
			Auth: schema.EnvironmentAuth{Type: "ssh_deploy_key", SecretRef: "gh-deploy"},
		},
	})
	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("DELETE", "http://lightstar/api/v1/secret/gh-deploy", "admin", password, ""))
	if w.Code != http.StatusConflict {
		t.Fatalf("in-use secret delete = %d: %s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("DELETE", "http://lightstar/api/v1/secret/gh-deploy?force=true", "admin", password, ""))
	if w.Code != http.StatusOK {
		t.Fatalf("forced secret delete = %d: %s", w.Code, w.Body.String())
	}
}

func TestSecretUnsupportedType(t *testing.T) {
	password := automationFixture(t)
	router := v1Router()
	w := httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("POST", "http://lightstar/api/v1/secret", "admin", password,
		`{"name":"pat","type":"https_token"}`))
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("unsupported type = %d", w.Code)
	}
}

func TestSecretScopeEnforcement(t *testing.T) {
	password := automationFixture(t)
	router := v1Router()
	rw := createToken(t, router, password, `{"name":"rw","scopes":["secret:rw"]}`)
	ro := createToken(t, router, password, `{"name":"ro","scopes":["secret:r"]}`)
	tpl := createToken(t, router, password, `{"name":"tpl","scopes":["template:rw"]}`)

	do := func(method, target string, token createdToken, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, target, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token.Token)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}

	// secret:rw creates, lists, reads the public half and deletes deploy keys.
	if w := do("POST", "http://lightstar/api/v1/secret", rw,
		`{"name":"ci-key","type":"ssh_deploy_key"}`); w.Code != http.StatusCreated {
		t.Fatalf("secret:rw create = %d %s", w.Code, w.Body.String())
	}
	if w := do("GET", "http://lightstar/api/v1/secret", rw, ""); w.Code != http.StatusOK {
		t.Fatalf("secret:rw list = %d %s", w.Code, w.Body.String())
	}
	if w := do("GET", "http://lightstar/api/v1/secret/ci-key/public-key", rw, ""); w.Code != http.StatusOK {
		t.Fatalf("secret:rw public key = %d %s", w.Code, w.Body.String())
	}
	if w := do("DELETE", "http://lightstar/api/v1/secret/ci-key", rw, ""); w.Code != http.StatusOK {
		t.Fatalf("secret:rw delete = %d %s", w.Code, w.Body.String())
	}

	// secret:r reads but never writes.
	if w := do("POST", "http://lightstar/api/v1/secret", ro, `{"name":"ro-key"}`); w.Code != http.StatusForbidden {
		t.Fatalf("secret:r create = %d %s", w.Code, w.Body.String())
	}
	if w := do("GET", "http://lightstar/api/v1/secret", ro, ""); w.Code != http.StatusOK {
		t.Fatalf("secret:r list = %d %s", w.Code, w.Body.String())
	}

	// Other resource scopes do not reach the secret store.
	if w := do("POST", "http://lightstar/api/v1/secret", tpl, `{"name":"x"}`); w.Code != http.StatusForbidden {
		t.Fatalf("template:rw create secret = %d %s", w.Code, w.Body.String())
	}
	if w := do("GET", "http://lightstar/api/v1/secret", tpl, ""); w.Code != http.StatusForbidden {
		t.Fatalf("template:rw list secrets = %d %s", w.Code, w.Body.String())
	}
}

func TestEnvironmentValidation(t *testing.T) {
	password := automationFixture(t)
	router := v1Router()
	seedImage(t, "ubuntu-24.04")
	cases := []struct {
		name   string
		body   string
		status int
	}{
		{"missing name", `{"image":"ubuntu-24.04","project":{"url":"https://x/y.git"}}`, http.StatusBadRequest},
		{"unknown image", `{"name":"env1","image":"missing","project":{"url":"https://x/y.git"}}`, http.StatusUnprocessableEntity},
		{"missing project", `{"name":"env1","image":"ubuntu-24.04"}`, http.StatusUnprocessableEntity},
		{"bad auth type", `{"name":"env1","image":"ubuntu-24.04","project":{"url":"https://x/y.git","auth":{"type":"token"}}}`, http.StatusUnprocessableEntity},
		{"missing secret", `{"name":"env1","image":"ubuntu-24.04","project":{"url":"git@x:y.git","auth":{"type":"ssh_deploy_key","secretRef":"nope"}}}`, http.StatusUnprocessableEntity},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			router.ServeHTTP(w, basicRequest("POST", "http://lightstar/api/v1/environment", "admin", password, c.body))
			if w.Code != c.status {
				t.Fatalf("status = %d, want %d: %s", w.Code, c.status, w.Body.String())
			}
		})
	}
}

func TestEnvironmentTemplateValidation(t *testing.T) {
	password := automationFixture(t)
	router := v1Router()
	seedImage(t, "ubuntu-24.04")
	seedTemplate(t, "ubuntu", "ubuntu-24.04", false)
	cases := []struct {
		name   string
		body   string
		status int
	}{
		{"unknown template", `{"name":"env1","template":"missing","project":{"url":"https://x/y.git"}}`, http.StatusUnprocessableEntity},
		{"template and image", `{"name":"env1","template":"ubuntu","image":"ubuntu-24.04","project":{"url":"https://x/y.git"}}`, http.StatusUnprocessableEntity},
		{"no template", `{"name":"env1","project":{"url":"https://x/y.git"}}`, http.StatusUnprocessableEntity},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			router.ServeHTTP(w, basicRequest("POST", "http://lightstar/api/v1/environment", "admin", password, c.body))
			if w.Code != c.status {
				t.Fatalf("status = %d, want %d: %s", w.Code, c.status, w.Body.String())
			}
		})
	}
}

func TestEnvironmentTemplatePreflightFailure(t *testing.T) {
	password := automationFixture(t)
	router := v1Router()
	seedImage(t, "ubuntu-24.04")
	seedTemplate(t, "ubuntu", "ubuntu-24.04", false)
	withPreflight(t, func(url, ref, key string) (string, error) {
		return "", fmt.Errorf("fatal: unreachable")
	})
	w := httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("POST", "http://lightstar/api/v1/environment", "admin", password,
		`{"name":"env1","template":"ubuntu","project":{"url":"https://github.com/acme/app.git"}}`))
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "project_unreachable") {
		t.Fatalf("template preflight failure = %d: %s", w.Code, w.Body.String())
	}
}

func TestEnvironmentPreflightFailure(t *testing.T) {
	password := automationFixture(t)
	router := v1Router()
	seedImage(t, "ubuntu-24.04")
	withPreflight(t, func(url, ref, key string) (string, error) {
		return "", fmt.Errorf("fatal: unreachable")
	})
	w := httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("POST", "http://lightstar/api/v1/environment", "admin", password,
		`{"name":"env1","image":"ubuntu-24.04","project":{"url":"https://github.com/acme/app.git"}}`))
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "project_unreachable") {
		t.Fatalf("preflight failure = %d: %s", w.Code, w.Body.String())
	}
}

func TestEnvironmentGetAndSSH(t *testing.T) {
	password := automationFixture(t)
	router := v1Router()
	seedEnvironment(t, schema.Environment{
		Name: "app", Image: "ubuntu-24.04", Owner: "admin",
		Instance: "uuid-1", InstanceName: "app",
		Project: schema.EnvironmentProject{Url: "git@github.com:acme/app.git"},
	})
	fakeV1Lookup(t, map[string]*compute.Domain{
		"app": {Name: "app", UUID: "uuid-1"},
	})
	withGuestAddress(t, func(*compute.Domain) (string, bool, error) {
		return "10.0.0.12", true, nil
	})

	w := httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("GET", "http://lightstar/api/v1/environment/app", "admin", password, ""))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "10.0.0.12") {
		t.Fatalf("environment get = %d: %s", w.Code, w.Body.String())
	}

	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("GET", "http://lightstar/api/v1/environment/app/ssh", "admin", password, ""))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "ssh ubuntu@10.0.0.12") {
		t.Fatalf("environment ssh = %d: %s", w.Code, w.Body.String())
	}

	// A different guest cannot read it.
	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("GET", "http://lightstar/api/v1/environment/app", "bob", "bob-secret", ""))
	if w.Code != http.StatusForbidden {
		t.Fatalf("foreign environment = %d", w.Code)
	}
}

func TestEnvironmentDuplicate(t *testing.T) {
	password := automationFixture(t)
	router := v1Router()
	seedImage(t, "ubuntu-24.04")
	seedEnvironment(t, schema.Environment{Name: "env1", Image: "ubuntu-24.04", Owner: "admin"})
	w := httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("POST", "http://lightstar/api/v1/environment", "admin", password,
		`{"name":"env1","image":"ubuntu-24.04","project":{"url":"https://github.com/acme/app.git"}}`))
	if w.Code != http.StatusConflict {
		t.Fatalf("duplicate environment = %d: %s", w.Code, w.Body.String())
	}
}
