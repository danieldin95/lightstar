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

const nodeAutomationBase = "http://lightstar/api/v1/node/automation/environments"

// nodeAutomationRequest authenticates a request with a node service token, the
// way a PolarStar cluster manager calls a member node.
func nodeAutomationRequest(method, target, token, body string) *http.Request {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	return req
}

// requireNodeError asserts the v1 error envelope carries the expected code.
func requireNodeError(t *testing.T, w *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	if w.Code != status {
		t.Fatalf("status = %d, want %d: %s", w.Code, status, w.Body.String())
	}
	if got := decodeError(t, w.Body.String()).Error.Code; got != code {
		t.Fatalf("error code = %q, want %q: %s", got, code, w.Body.String())
	}
}

// TestNodeAutomationScopeEnforcement checks that the node federation surface is
// gated by node scopes: read for GET, read/write for create and delete, and no
// route for a token that only carries another node scope.
func TestNodeAutomationScopeEnforcement(t *testing.T) {
	password := automationFixture(t)
	router := v1Router()

	rw := createToken(t, router, password, `{"name":"node-rw","scopes":["node:instances:rw"]}`)
	ro := createToken(t, router, password, `{"name":"node-ro","scopes":["node:instances:r"]}`)
	wrong := createToken(t, router, password, `{"name":"node-facts","scopes":["node:facts:r"]}`)
	seedEnvironment(t, schema.Environment{
		Name: "cluster-app", Owner: "cluster",
		Project: schema.EnvironmentProject{Url: "git@github.com:acme/app.git"},
	})

	// node:instances:r can read the node's environments.
	w := serveAPI(router, nodeAutomationRequest("GET", nodeAutomationBase+"/cluster-app", ro.Token, ""))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "cluster-app") {
		t.Fatalf("node:instances:r get = %d: %s", w.Code, w.Body.String())
	}
	// ...but cannot create or delete them.
	w = serveAPI(router, nodeAutomationRequest("POST", nodeAutomationBase, ro.Token, `{}`))
	requireNodeError(t, w, http.StatusForbidden, "forbidden")
	w = serveAPI(router, nodeAutomationRequest("DELETE", nodeAutomationBase+"/cluster-app", ro.Token, ""))
	requireNodeError(t, w, http.StatusForbidden, "forbidden")

	// node:instances:rw passes the scope gate for writes (the empty body then
	// fails validation, not authorization).
	w = serveAPI(router, nodeAutomationRequest("POST", nodeAutomationBase, rw.Token, `{}`))
	requireNodeError(t, w, http.StatusBadRequest, "invalid_name")
	w = serveAPI(router, nodeAutomationRequest("DELETE", nodeAutomationBase+"/missing", rw.Token, ""))
	requireNodeError(t, w, http.StatusNotFound, "not_found")

	// A token with an unrelated node scope is rejected on every method.
	for _, target := range []struct{ method, path string }{
		{"POST", nodeAutomationBase},
		{"GET", nodeAutomationBase + "/cluster-app"},
		{"DELETE", nodeAutomationBase + "/cluster-app"},
	} {
		w = serveAPI(router, nodeAutomationRequest(target.method, target.path, wrong.Token, `{}`))
		requireNodeError(t, w, http.StatusForbidden, "forbidden")
	}

	// Administrator Basic auth keeps working without a token, and the node's
	// capabilities advertise the automation surface.
	w = serveAPI(router, basicRequest("GET", nodeAutomationBase+"/cluster-app", "admin", password, ""))
	if w.Code != http.StatusOK {
		t.Fatalf("admin get = %d: %s", w.Code, w.Body.String())
	}
	w = serveAPI(router, basicRequest("GET", "http://lightstar/api/v1/node/identity", "admin", password, ""))
	if w.Code != http.StatusOK {
		t.Fatalf("identity = %d: %s", w.Code, w.Body.String())
	}
	var identity schema.NodeIdentity
	if err := json.Unmarshal(w.Body.Bytes(), &identity); err != nil {
		t.Fatal(err)
	}
	hasAutomation := false
	for _, capability := range identity.Capabilities {
		if capability == "automation" {
			hasAutomation = true
		}
	}
	if !hasAutomation {
		t.Fatalf("capabilities = %v, want automation", identity.Capabilities)
	}

	// Guest credentials never reach the node federation surface.
	w = serveAPI(router, basicRequest("GET", nodeAutomationBase+"/cluster-app", "bob", "bob-secret", ""))
	requireNodeError(t, w, http.StatusForbidden, "forbidden")
}

// TestNodeAutomationEnvironmentCreate checks the manager-driven create path:
// owner attribution, the returned environment/ssh bundle, duplicate names and
// the validation codes shared with POST /api/v1/environment.
func TestNodeAutomationEnvironmentCreate(t *testing.T) {
	password := automationFixture(t)
	seedImage(t, "ubuntu-24.04")
	seedTemplate(t, "ubuntu", "ubuntu-24.04", false)
	withPreflight(t, func(string, string, string) (string, error) { return "", nil })
	withGuestAddress(t, func(*compute.Domain) (string, bool, error) {
		return "", false, fmt.Errorf("not ready")
	})
	oldCreate := createEnvironmentGuest
	t.Cleanup(func() { createEnvironmentGuest = oldCreate })
	var created []*schema.Instance
	createEnvironmentGuest = func(conf *schema.Instance) (*compute.Domain, compute.DomainXML, int, error) {
		created = append(created, conf)
		return &compute.Domain{Name: conf.Name, UUID: "uuid-" + conf.Name}, compute.DomainXML{}, 0, nil
	}
	router := v1Router()
	rw := createToken(t, router, password, `{"name":"node-rw","scopes":["node:instances:rw"]}`)

	// A manager request without owner is attributed to the cluster.
	w := serveAPI(router, nodeAutomationRequest("POST", nodeAutomationBase, rw.Token,
		`{"name":"cluster-app","template":"ubuntu","project":{"url":"https://github.com/acme/app.git"}}`))
	if w.Code != http.StatusCreated {
		t.Fatalf("create = %d: %s", w.Code, w.Body.String())
	}
	var result environmentCreationResult
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Environment.Name != "cluster-app" || result.Environment.Owner != "cluster" ||
		result.Environment.InstanceName != "cluster-app" || result.Environment.Template != "ubuntu" ||
		result.Environment.Image != "ubuntu-24.04" {
		t.Fatalf("created environment = %+v", result.Environment)
	}
	if result.SSH.Name != "cluster-app" || result.SSH.UUID != "uuid-cluster-app" {
		t.Fatalf("created ssh bundle = %+v", result.SSH)
	}
	if len(created) != 1 || created[0].Name != "cluster-app" || created[0].Template != "ubuntu" {
		t.Fatalf("created guest = %+v", created)
	}
	record, ok := service.SERVICE.Environments.Get("cluster-app")
	if !ok || record.Owner != "cluster" || record.InstanceName != "cluster-app" {
		t.Fatalf("stored environment = %+v (found %v)", record, ok)
	}

	// A manager-supplied owner wins over the default.
	w = serveAPI(router, nodeAutomationRequest("POST", nodeAutomationBase, rw.Token,
		`{"name":"cluster-db","owner":"team-a","template":"ubuntu","project":{"url":"https://github.com/acme/db.git"}}`))
	if w.Code != http.StatusCreated {
		t.Fatalf("create with owner = %d: %s", w.Code, w.Body.String())
	}
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Environment.Owner != "team-a" {
		t.Fatalf("owner = %q, want team-a", result.Environment.Owner)
	}

	// An existing environment name is a conflict, matching the user API.
	w = serveAPI(router, nodeAutomationRequest("POST", nodeAutomationBase, rw.Token,
		`{"name":"cluster-app","template":"ubuntu","project":{"url":"https://github.com/acme/app.git"}}`))
	requireNodeError(t, w, http.StatusConflict, "already_exists")

	// Validation uses the same status and codes as POST /api/v1/environment.
	for _, tc := range []struct {
		name   string
		body   string
		status int
		code   string
	}{
		{"invalid body", `{"name":`, http.StatusBadRequest, "invalid_body"},
		{"missing name", `{"template":"ubuntu","project":{"url":"https://x/y.git"}}`, http.StatusBadRequest, "invalid_name"},
		{"unknown template", `{"name":"bad-template","template":"missing","project":{"url":"https://x/y.git"}}`, http.StatusUnprocessableEntity, "invalid_template"},
		{"template and image", `{"name":"bad-both","template":"ubuntu","image":"ubuntu-24.04","project":{"url":"https://x/y.git"}}`, http.StatusUnprocessableEntity, "invalid_template"},
		{"missing project", `{"name":"bad-project","template":"ubuntu"}`, http.StatusUnprocessableEntity, "invalid_project"},
		{"bad clone", `{"name":"bad-clone","template":"ubuntu","clone":"copy","project":{"url":"https://x/y.git"}}`, http.StatusUnprocessableEntity, "invalid_clone"},
		{"bad auth", `{"name":"bad-auth","template":"ubuntu","project":{"url":"git@x:y.git","auth":{"type":"token"}}}`, http.StatusUnprocessableEntity, "invalid_auth"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := serveAPI(router, nodeAutomationRequest("POST", nodeAutomationBase, rw.Token, tc.body))
			requireNodeError(t, w, tc.status, tc.code)
		})
	}
}

// TestNodeAutomationEnvironmentGetAndDelete covers the read and delete halves:
// live SSH is attached when the guest is present, and deletion reuses the shared
// environment cleanup before the 404 that follows it.
func TestNodeAutomationEnvironmentGetAndDelete(t *testing.T) {
	password := automationFixture(t)
	router := v1Router()
	rw := createToken(t, router, password, `{"name":"node-rw","scopes":["node:instances:rw"]}`)
	ro := createToken(t, router, password, `{"name":"node-ro","scopes":["node:instances:r"]}`)
	seedEnvironment(t, schema.Environment{
		Name: "cluster-web", Owner: "cluster", InstanceName: "cluster-web",
		Project: schema.EnvironmentProject{Url: "git@github.com:acme/web.git"},
	})
	fakeV1Lookup(t, map[string]*compute.Domain{
		"cluster-web": {Name: "cluster-web", UUID: "uuid-web"},
	})
	withGuestAddress(t, func(*compute.Domain) (string, bool, error) {
		return "10.0.0.12", true, nil
	})

	w := serveAPI(router, nodeAutomationRequest("GET", nodeAutomationBase+"/cluster-web", ro.Token, ""))
	if w.Code != http.StatusOK {
		t.Fatalf("get = %d: %s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	for _, want := range []string{`"environment"`, `"cluster-web"`, `"ssh"`, "10.0.0.12"} {
		if !strings.Contains(body, want) {
			t.Fatalf("get body missing %q: %s", want, body)
		}
	}

	w = serveAPI(router, nodeAutomationRequest("GET", nodeAutomationBase+"/missing", ro.Token, ""))
	requireNodeError(t, w, http.StatusNotFound, "not_found")

	// Delete reuses deleteEnvironmentResources: the guest teardown goes through
	// the shared deleteInstance path and the environment record is removed.
	oldDelete := deleteInstance
	t.Cleanup(func() { deleteInstance = oldDelete })
	guestDeleted := false
	deleteInstance = func(dom *compute.Domain) (int, error) {
		guestDeleted = true
		return 0, nil
	}
	w = serveAPI(router, nodeAutomationRequest("DELETE", nodeAutomationBase+"/cluster-web", rw.Token, ""))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"message":"deleted"`) {
		t.Fatalf("delete = %d: %s", w.Code, w.Body.String())
	}
	if !guestDeleted {
		t.Fatal("delete did not run the shared guest teardown")
	}
	if _, ok := service.SERVICE.Environments.Get("cluster-web"); ok {
		t.Fatal("environment record survived delete")
	}
	w = serveAPI(router, nodeAutomationRequest("GET", nodeAutomationBase+"/cluster-web", ro.Token, ""))
	requireNodeError(t, w, http.StatusNotFound, "not_found")
	w = serveAPI(router, nodeAutomationRequest("DELETE", nodeAutomationBase+"/cluster-web", rw.Token, ""))
	requireNodeError(t, w, http.StatusNotFound, "not_found")
}

// TestNodeAutomationEnvironmentCatalogAuth checks that the manager's
// catalog-held agent credentials reach the node bootstrap user-data.
func TestNodeAutomationEnvironmentCatalogAuth(t *testing.T) {
	password := automationFixture(t)
	seedImage(t, "ubuntu-24.04")
	seedTemplate(t, "ubuntu", "ubuntu-24.04", false)
	withPreflight(t, func(string, string, string) (string, error) { return "", nil })
	oldCreate := createEnvironmentGuest
	t.Cleanup(func() { createEnvironmentGuest = oldCreate })
	var created []*schema.Instance
	createEnvironmentGuest = func(conf *schema.Instance) (*compute.Domain, compute.DomainXML, int, error) {
		created = append(created, conf)
		return &compute.Domain{Name: conf.Name, UUID: "uuid-" + conf.Name}, compute.DomainXML{}, 0, nil
	}
	router := v1Router()
	rw := createToken(t, router, password, `{"name":"node-rw","scopes":["node:instances:rw"]}`)
	body := `{"name":"cluster-auth","template":"ubuntu",
		"project":{"url":"https://github.com/acme/app.git"},
		"catalogAuth":{"active":"codex-lb","codexAuth":"{\"OPENAI_API_KEY\":\"sk-manager-codex\"}","deepseekApiKey":"sk-manager-deepseek","deepseekBaseUrl":"https://ds.example/v1","codexLbToken":"sk-manager-codex-lb","codexLbBaseUrl":"http://clb.example/backend-api/codex"}}`
	w := serveAPI(router, nodeAutomationRequest("POST", nodeAutomationBase, rw.Token, body))
	if w.Code != http.StatusCreated {
		t.Fatalf("create = %d: %s", w.Code, w.Body.String())
	}
	if len(created) != 1 || created[0].CloudInit == nil {
		t.Fatalf("created guest = %+v", created)
	}
	userData := created[0].CloudInit.UserData
	for _, want := range []string{
		"/home/ubuntu/.codex/config.toml",
		`model = "gpt-6.3-astra"`,
		`model_provider = "codex-lb"`,
		`[model_providers.codex-lb]`,
		`base_url = "http://clb.example/backend-api/codex"`,
		`experimental_bearer_token = "sk-manager-codex-lb"`,
	} {
		if !strings.Contains(userData, want) {
			t.Fatalf("user-data missing %q:\n%s", want, userData)
		}
	}
	// Only the active catalogAuth provider is staged.
	for _, unwanted := range []string{
		"sk-manager-deepseek", "deepseek-flash", "codex_models.json",
		".dsh", "https://ds.example/v1", `"codexAuth"`,
	} {
		if strings.Contains(userData, unwanted) {
			t.Fatalf("user-data unexpectedly contains %q:\n%s", unwanted, userData)
		}
	}
}
