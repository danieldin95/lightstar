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
		{"bad clone", `{"name":"env1","image":"ubuntu-24.04","clone":"copy","project":{"url":"https://x/y.git"}}`, http.StatusUnprocessableEntity},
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

// TestEnvironmentCloneMode checks the clone mode requested for an environment
// reaches the guest disk for both the template and the legacy image path, and
// that the environment record keeps it for later views.
func TestEnvironmentCloneMode(t *testing.T) {
	password := automationFixture(t)
	seedImage(t, "ubuntu-24.04")
	seedTemplate(t, "ubuntu", "ubuntu-24.04", false)
	withPreflight(t, func(string, string, string) (string, error) { return "", nil })
	withGuestAddress(t, func(*compute.Domain) (string, bool, error) { return "", false, fmt.Errorf("not ready") })
	oldCreate := createEnvironmentGuest
	t.Cleanup(func() { createEnvironmentGuest = oldCreate })
	disks := make([]string, 0, 3)
	createEnvironmentGuest = func(conf *schema.Instance) (*compute.Domain, compute.DomainXML, int, error) {
		if len(conf.Disks) != 1 {
			return nil, compute.DomainXML{}, http.StatusInternalServerError, fmt.Errorf("template was not applied")
		}
		disks = append(disks, conf.Disks[0].Clone)
		return &compute.Domain{Name: conf.Name, UUID: "uuid-" + conf.Name}, compute.DomainXML{}, 0, nil
	}
	router := v1Router()
	for _, test := range []struct{ name, body, want string }{
		{"template full", `{"name":"env-full","template":"ubuntu","clone":"full","project":{"url":"https://github.com/acme/app.git"}}`, "full"},
		{"image full", `{"name":"env-image","image":"ubuntu-24.04","clone":"full","project":{"url":"https://github.com/acme/app.git"}}`, "full"},
		{"default linked", `{"name":"env-linked","template":"ubuntu","project":{"url":"https://github.com/acme/app.git"}}`, "linked"},
	} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, basicRequest("POST", "http://lightstar/api/v1/environment", "admin", password, test.body))
		if w.Code != http.StatusCreated {
			t.Fatalf("%s create = %d: %s", test.name, w.Code, w.Body.String())
		}
	}
	if len(disks) != 3 || disks[0] != "full" || disks[1] != "full" || disks[2] != "linked" {
		t.Fatalf("guest disk clones = %v", disks)
	}
	environment, ok := service.SERVICE.Environments.Get("env-full")
	if !ok || environment.Clone != "full" {
		t.Fatalf("environment record = %+v", environment)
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

// TestEnvironmentClone checks that duplicating an environment carries over its
// project, template, clone mode, deploy key and SSH keys while creating a fresh
// guest, and that ownership and name collisions are enforced.
func TestEnvironmentClone(t *testing.T) {
	password := automationFixture(t)
	seedImage(t, "ubuntu-24.04")
	seedTemplate(t, "ubuntu", "ubuntu-24.04", false)
	if _, err := service.SERVICE.Secrets.CreateDeployKey("deploy"); err != nil {
		t.Fatal(err)
	}
	withPreflight(t, func(string, string, string) (string, error) { return "", nil })
	withGuestAddress(t, func(*compute.Domain) (string, bool, error) { return "", false, fmt.Errorf("not ready") })
	oldCreate := createEnvironmentGuest
	t.Cleanup(func() { createEnvironmentGuest = oldCreate })
	var created []*schema.Instance
	createEnvironmentGuest = func(conf *schema.Instance) (*compute.Domain, compute.DomainXML, int, error) {
		created = append(created, conf)
		return &compute.Domain{Name: conf.Name, UUID: "uuid-" + conf.Name}, compute.DomainXML{}, 0, nil
	}
	seedEnvironment(t, schema.Environment{
		Name: "app", Template: "ubuntu", Image: "ubuntu-24.04", Clone: "full", Owner: "admin",
		Project: schema.EnvironmentProject{
			Url: "git@github.com:acme/app.git", Ref: "main", Path: "/home/ubuntu/app",
			PostCreate: "make setup", Auth: schema.EnvironmentAuth{Type: "ssh_deploy_key", SecretRef: "deploy"},
			Auto: &schema.EnvironmentAuto{Url: "git@github.com:acme/star-auto.git", Ref: "auto-main"},
		},
		SSHKeys: []string{"ssh-ed25519 AAAA app@test"},
	})
	router := v1Router()
	w := httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("POST", "http://lightstar/api/v1/environment/app/clone", "admin", password,
		`{"name":"app-copy"}`))
	if w.Code != http.StatusCreated {
		t.Fatalf("clone = %d: %s", w.Code, w.Body.String())
	}
	copied, ok := service.SERVICE.Environments.Get("app-copy")
	if !ok {
		t.Fatal("cloned environment was not recorded")
	}
	if copied.Template != "ubuntu" || copied.Image != "ubuntu-24.04" || copied.Clone != "full" ||
		copied.Project.Url != "git@github.com:acme/app.git" || copied.Project.Ref != "main" ||
		copied.Project.Path != "/home/ubuntu/app" || copied.Project.PostCreate != "make setup" ||
		copied.Project.Auth.SecretRef != "deploy" ||
		copied.Project.Auto == nil || copied.Project.Auto.Url != "git@github.com:acme/star-auto.git" ||
		copied.Project.Auto.Ref != "auto-main" || len(copied.SSHKeys) != 1 || copied.Owner != "admin" {
		t.Fatalf("cloned environment = %+v", copied)
	}
	if len(created) != 1 || created[0].Name != "app-copy" || created[0].Template != "ubuntu" ||
		created[0].Clone != "full" || len(created[0].Disks) != 1 || created[0].Disks[0].Clone != "full" ||
		!strings.Contains(created[0].CloudInit.UserData, "git@github.com:acme/app.git") ||
		!strings.Contains(created[0].CloudInit.UserData, "git@github.com:acme/star-auto.git") {
		t.Fatalf("cloned guest = %+v", created)
	}
	// A legacy image environment carries its image and resources, defaulting
	// the clone mode when the source record predates it.
	seedEnvironment(t, schema.Environment{
		Name: "legacy", Image: "ubuntu-24.04", Owner: "admin",
		Project: schema.EnvironmentProject{Url: "https://github.com/acme/legacy.git"},
	})
	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("POST", "http://lightstar/api/v1/environment/legacy/clone", "admin", password,
		`{"name":"legacy-copy"}`))
	if w.Code != http.StatusCreated {
		t.Fatalf("legacy clone = %d: %s", w.Code, w.Body.String())
	}
	if len(created) != 2 || created[1].Disks[0].Clone != "linked" {
		t.Fatalf("legacy clone disk = %+v", created)
	}
	// Name collisions are rejected and other owners cannot clone the record.
	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("POST", "http://lightstar/api/v1/environment/app/clone", "admin", password,
		`{"name":"app-copy"}`))
	if w.Code != http.StatusConflict {
		t.Fatalf("duplicate clone = %d: %s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("POST", "http://lightstar/api/v1/environment/app/clone", "bob", "bob-secret",
		`{"name":"bob-copy"}`))
	if w.Code != http.StatusForbidden {
		t.Fatalf("foreign clone = %d: %s", w.Code, w.Body.String())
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

// TestEnvironmentSeparateAutoRepository checks that a separate automation
// repository is preflighted with its own deploy key, cloned next to the
// project through its own stage, and persisted with the environment spec.
func TestEnvironmentSeparateAutoRepository(t *testing.T) {
	password := automationFixture(t)
	seedImage(t, "ubuntu-24.04")
	seedTemplate(t, "ubuntu", "ubuntu-24.04", false)
	if _, err := service.SERVICE.Secrets.CreateDeployKey("project-key"); err != nil {
		t.Fatal(err)
	}
	if _, err := service.SERVICE.Secrets.CreateDeployKey("auto-key"); err != nil {
		t.Fatal(err)
	}
	type preflightCall struct{ url, ref, key string }
	var calls []preflightCall
	withPreflight(t, func(url, ref, key string) (string, error) {
		calls = append(calls, preflightCall{url: url, ref: ref, key: key})
		if strings.Contains(url, "star-auto") {
			return "github.com ssh-ed25519 AUTO\n", nil
		}
		return "github.com ssh-ed25519 PROJECT\n", nil
	})
	withGuestAddress(t, func(*compute.Domain) (string, bool, error) { return "", false, fmt.Errorf("not ready") })
	oldCreate := createEnvironmentGuest
	t.Cleanup(func() { createEnvironmentGuest = oldCreate })
	var created *schema.Instance
	createEnvironmentGuest = func(conf *schema.Instance) (*compute.Domain, compute.DomainXML, int, error) {
		created = conf
		return &compute.Domain{Name: conf.Name, UUID: "uuid-" + conf.Name}, compute.DomainXML{}, 0, nil
	}
	body := `{"name":"env-auto","template":"ubuntu","project":{
		"url":"git@github.com:acme/project.git","ref":"main",
		"auth":{"type":"ssh_deploy_key","secretRef":"project-key"},
		"auto":{"url":"git@github.com:acme/star-auto.git","ref":"auto-main",
			"auth":{"type":"ssh_deploy_key","secretRef":"auto-key"}}}}`
	w := httptest.NewRecorder()
	v1Router().ServeHTTP(w, basicRequest("POST", "http://lightstar/api/v1/environment", "admin", password, body))
	if w.Code != http.StatusCreated {
		t.Fatalf("create = %d: %s", w.Code, w.Body.String())
	}
	if len(calls) != 2 || calls[0].url != "git@github.com:acme/project.git" ||
		calls[1].url != "git@github.com:acme/star-auto.git" ||
		calls[1].ref != "auto-main" ||
		!strings.HasPrefix(calls[0].key, "-----BEGIN OPENSSH PRIVATE KEY-----") ||
		!strings.HasPrefix(calls[1].key, "-----BEGIN OPENSSH PRIVATE KEY-----") ||
		calls[0].key == calls[1].key {
		t.Fatalf("preflight calls = %+v", calls)
	}
	environment, ok := service.SERVICE.Environments.Get("env-auto")
	if !ok || environment.Project.Auto == nil ||
		environment.Project.Auto.Url != "git@github.com:acme/star-auto.git" ||
		environment.Project.Auto.Ref != "auto-main" ||
		environment.Project.Auto.Auth.SecretRef != "auto-key" ||
		environment.Project.Path != "/home/ubuntu/repo" ||
		environment.Project.Auto.Path != "/home/ubuntu/star-auto" {
		t.Fatalf("environment record = %+v", environment)
	}
	if created == nil || created.CloudInit == nil {
		t.Fatal("guest configuration was not created")
	}
	userData := created.CloudInit.UserData
	for _, want := range []string{
		"git@github.com:acme/star-auto.git", "--branch", "auto-main",
		"clone-auto", "lightstar_auto_deploy_key", "auto_deploy_key",
		"/home/ubuntu/star-auto/.star/auto", "export AUTO",
		"github.com ssh-ed25519 PROJECT", "github.com ssh-ed25519 AUTO",
	} {
		if !strings.Contains(userData, want) {
			t.Fatalf("user-data missing %q:\n%s", want, userData)
		}
	}
}

func TestEnvironmentAutoValidation(t *testing.T) {
	password := automationFixture(t)
	seedImage(t, "ubuntu-24.04")
	seedTemplate(t, "ubuntu", "ubuntu-24.04", false)
	router := v1Router()
	for name, tc := range map[string]struct {
		body, want string
	}{
		"missing url": {
			`{"name":"env-bad","template":"ubuntu","project":{"url":"https://x/y.git","auto":{"ref":"main"}}}`,
			"project.auto.url is required",
		},
		"relative path": {
			`{"name":"env-bad","template":"ubuntu","project":{"url":"https://x/y.git","auto":{"url":"https://x/auto.git","path":"auto"}}}`,
			"project.auto.path must be absolute",
		},
		"absolute dir": {
			`{"name":"env-bad","template":"ubuntu","project":{"url":"https://x/y.git","auto":{"url":"https://x/auto.git","path":"/home/ubuntu/auto","dir":"/etc"}}}`,
			"project.auto.dir",
		},
		"same path": {
			`{"name":"env-bad","template":"ubuntu","project":{"url":"https://x/y.git","path":"/home/ubuntu/repo","auto":{"url":"https://x/auto.git","path":"/home/ubuntu/repo"}}}`,
			"must differ",
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := httptest.NewRecorder()
			router.ServeHTTP(w, basicRequest("POST", "http://lightstar/api/v1/environment", "admin", password, tc.body))
			if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), tc.want) {
				t.Fatalf("status = %d body = %s", w.Code, w.Body.String())
			}
		})
	}
	if _, err := service.SERVICE.Secrets.CreateDeployKey("auto-key"); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("POST", "http://lightstar/api/v1/environment", "admin", password,
		`{"name":"env-bad","template":"ubuntu","project":{"url":"https://x/y.git","auto":{
			"url":"https://x/auto.git","auth":{"type":"ssh_deploy_key","secretRef":"missing"}}}}`))
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "invalid_auth") {
		t.Fatalf("missing auto auth = %d: %s", w.Code, w.Body.String())
	}
}

// TestEnvironmentAutoPreflightFailure checks that an unreachable automation
// repository fails creation and names the repository in the error.
func TestEnvironmentAutoPreflightFailure(t *testing.T) {
	password := automationFixture(t)
	seedImage(t, "ubuntu-24.04")
	seedTemplate(t, "ubuntu", "ubuntu-24.04", false)
	withPreflight(t, func(url, ref, key string) (string, error) {
		if strings.Contains(url, "star-auto") {
			return "", fmt.Errorf("Permission denied (publickey)")
		}
		return "", nil
	})
	w := httptest.NewRecorder()
	v1Router().ServeHTTP(w, basicRequest("POST", "http://lightstar/api/v1/environment", "admin", password,
		`{"name":"env-bad","template":"ubuntu","project":{"url":"https://x/y.git",
			"auto":{"url":"https://x/star-auto.git"}}}`))
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "project_unreachable") ||
		!strings.Contains(w.Body.String(), "automation repository") {
		t.Fatalf("auto preflight failure = %d: %s", w.Code, w.Body.String())
	}
}

// TestEnvironmentAutoRepositoryInheritsProjectKey checks that omitting
// project.auto.auth reuses the project deploy key for preflight and clone
// instead of treating the automation repository as public.
func TestEnvironmentAutoRepositoryInheritsProjectKey(t *testing.T) {
	password := automationFixture(t)
	seedImage(t, "ubuntu-24.04")
	seedTemplate(t, "ubuntu", "ubuntu-24.04", false)
	if _, err := service.SERVICE.Secrets.CreateDeployKey("project-key"); err != nil {
		t.Fatal(err)
	}
	type preflightCall struct{ url, key string }
	var calls []preflightCall
	withPreflight(t, func(url, ref, key string) (string, error) {
		calls = append(calls, preflightCall{url: url, key: key})
		return "github.com ssh-ed25519 AAAA\n", nil
	})
	withGuestAddress(t, func(*compute.Domain) (string, bool, error) { return "", false, fmt.Errorf("not ready") })
	oldCreate := createEnvironmentGuest
	t.Cleanup(func() { createEnvironmentGuest = oldCreate })
	var created *schema.Instance
	createEnvironmentGuest = func(conf *schema.Instance) (*compute.Domain, compute.DomainXML, int, error) {
		created = conf
		return &compute.Domain{Name: conf.Name, UUID: "uuid-" + conf.Name}, compute.DomainXML{}, 0, nil
	}
	body := `{"name":"env-auto-inherit","template":"ubuntu","project":{
		"url":"git@github.com:acme/project.git",
		"auth":{"type":"ssh_deploy_key","secretRef":"project-key"},
		"auto":{"url":"git@github.com:acme/star-auto.git"}}}`
	w := httptest.NewRecorder()
	v1Router().ServeHTTP(w, basicRequest("POST", "http://lightstar/api/v1/environment", "admin", password, body))
	if w.Code != http.StatusCreated {
		t.Fatalf("create = %d: %s", w.Code, w.Body.String())
	}
	if len(calls) != 2 || calls[0].key == "" || calls[0].key != calls[1].key {
		t.Fatalf("preflight calls = %+v", calls)
	}
	environment, ok := service.SERVICE.Environments.Get("env-auto-inherit")
	if !ok || environment.Project.Auto == nil ||
		environment.Project.Auto.Auth.Type != "" || environment.Project.Auto.Auth.SecretRef != "" {
		t.Fatalf("environment record = %+v", environment)
	}
	if created == nil || created.CloudInit == nil {
		t.Fatal("guest configuration was not created")
	}
	userData := created.CloudInit.UserData
	if strings.Contains(userData, "lightstar_auto_deploy_key") ||
		strings.Count(userData, "lightstar_deploy_key") < 2 ||
		!strings.Contains(userData, "clone-auto") ||
		!strings.Contains(userData, "git@github.com:acme/star-auto.git") {
		t.Fatalf("user-data did not reuse the project key:\n%s", userData)
	}
}
