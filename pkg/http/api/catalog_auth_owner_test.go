package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/danieldin95/lightstar/pkg/compute"
	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
)

// TestClusterEnvironmentCreateUsesOwnerCatalogAuth verifies that a
// manager-managed cluster environment receives its owner's Codex auth, that
// another account's auth is never used, and that an owner without auth gets an
// authoritative empty snapshot (no fallback to the admin or the node catalog).
func TestClusterEnvironmentCreateUsesOwnerCatalogAuth(t *testing.T) {
	password := v1Fixture(t)
	cluster := clusterApiFixture(t)
	owners := clusterOwnersFixture(t)
	catalogAuthAPIFixture(t)
	if err := owners.SetResourceVisibility(clusterResourceTemplate, "node-a", "ubuntu", "ubuntu", "admin", true, "test"); err != nil {
		t.Fatal(err)
	}
	if err := service.SERVICE.CatalogAuths.SetDeepSeekConfig("sk-admin-env", service.CatalogAuthOptions{
		BaseURL: "https://admin.example/v1", Model: "deepseek-flash", ReasoningEffort: "high",
	}); err != nil {
		t.Fatal(err)
	}
	if err := service.SERVICE.CatalogAuths.SetDeepSeekConfigFor("bob", "sk-bob-env", service.CatalogAuthOptions{
		BaseURL: "https://bob.example/v1", Model: "deepseek-v4-pro", ReasoningEffort: "max",
	}); err != nil {
		t.Fatal(err)
	}
	oldEnvs := service.SERVICE.ClusterEnvs
	store := &service.ClusterEnvironments{}
	if err := store.Load(filepath.Join(t.TempDir(), "environments.json")); err != nil {
		t.Fatal(err)
	}
	service.SERVICE.ClusterEnvs = store
	t.Cleanup(func() { service.SERVICE.ClusterEnvs = oldEnvs })

	var mu sync.Mutex
	var received []*schema.NodeEnvironmentCreate
	nodeServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/v1/node/automation/environments" {
			var body schema.NodeEnvironmentCreate
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			copied := body
			mu.Lock()
			received = append(received, &copied)
			mu.Unlock()
			body.Instance = "uuid-" + body.Name
			body.InstanceName = body.Name
			body.Owner = body.Owner
			writeTestJSON(t, w, map[string]interface{}{"environment": body.Environment})
			return
		}
		writeTestJSON(t, w, schema.ListEnvironment{Items: []schema.Environment{}})
	}))
	defer nodeServer.Close()
	router := federationRouter()
	injectNode(t, cluster, schema.ClusterNode{
		Name: "node-a", URL: nodeServer.URL, Token: "tok",
		Status: schema.NodeStatus{State: schema.NodeStateReady},
	})
	tokenRouter := tokenRoleRouter(true)
	bob := createTokenAsAdmin(t, tokenRouter, password,
		`{"name":"bob-env","user":"bob","scopes":["env-automation"]}`)

	create := func(name string) *schema.NodeEnvironmentCreate {
		t.Helper()
		body := `{"name":"` + name + `","node":"node-a","template":"ubuntu","project":{"url":"git@example.com:acme/app.git"}}`
		w := serveAPI(router, bearerTokenRequest("POST", "http://lightstar/api/v1/cluster/environments", bob.Token, body))
		if w.Code != http.StatusAccepted {
			t.Fatalf("create %s = %d %s", name, w.Code, w.Body.String())
		}
		deadline := time.Now().Add(5 * time.Second)
		for {
			if record, ok := store.Get(name); ok && record.State == "ready" {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("environment %s did not become ready", name)
			}
			time.Sleep(10 * time.Millisecond)
		}
		mu.Lock()
		defer mu.Unlock()
		last := received[len(received)-1]
		if last.Name != name || last.Owner != "bob" {
			t.Fatalf("node request = %+v", last)
		}
		return last
	}

	got := create("bob-env")
	if got.CatalogAuth == nil {
		t.Fatal("node did not receive the owner's catalog auth")
	}
	if got.CatalogAuth.DeepSeekAPIKey != "sk-bob-env" ||
		got.CatalogAuth.DeepSeekBaseURL != "https://bob.example/v1" ||
		got.CatalogAuth.DeepSeekModel != "deepseek-v4-pro" ||
		got.CatalogAuth.CodexAPIKey != "" || got.CatalogAuth.CodexAuth != "" {
		t.Fatalf("bob env catalog auth = %+v", got.CatalogAuth)
	}

	// Clear bob's auth: the next environment must carry an explicit empty
	// snapshot so the node neither falls back to admin's auth nor to its catalog.
	if err := service.SERVICE.CatalogAuths.ClearDeepSeekFor("bob"); err != nil {
		t.Fatal(err)
	}
	got = create("bob-env-empty")
	if got.CatalogAuth == nil {
		t.Fatal("node did not receive an explicit empty catalog auth snapshot")
	}
	if got.CatalogAuth.HasCredentials() {
		t.Fatalf("owner without auth received credentials: %+v", got.CatalogAuth)
	}
}

// TestProxyRerunCatalogAuthUsesEnvironmentOwner verifies that a manager-proxied
// bootstrap rerun injects the environment owner's snapshot (never admin's) and
// that an owner without auth still gets an authoritative empty snapshot.
func TestProxyRerunCatalogAuthUsesEnvironmentOwner(t *testing.T) {
	catalogAuthAPIFixture(t)
	if err := service.SERVICE.CatalogAuths.SetDeepSeekConfig("sk-admin-rerun", service.CatalogAuthOptions{
		BaseURL: "https://admin.example/v1", Model: "deepseek-flash", ReasoningEffort: "high",
	}); err != nil {
		t.Fatal(err)
	}
	if err := service.SERVICE.CatalogAuths.SetDeepSeekConfigFor("bob", "sk-bob-rerun", service.CatalogAuthOptions{
		BaseURL: "https://bob.example/v1", Model: "deepseek-v4-pro", ReasoningEffort: "max",
	}); err != nil {
		t.Fatal(err)
	}
	oldEnvs := service.SERVICE.ClusterEnvs
	store := &service.ClusterEnvironments{}
	if err := store.Load(filepath.Join(t.TempDir(), "environments.json")); err != nil {
		t.Fatal(err)
	}
	service.SERVICE.ClusterEnvs = store
	t.Cleanup(func() { service.SERVICE.ClusterEnvs = oldEnvs })
	if err := store.Add(schema.ClusterEnvironmentRecord{
		Name: "bob-app", Owner: "bob", State: "ready",
		Members: []schema.ClusterEnvironmentMember{{
			Name: "bob-app", Node: "node-a", Instance: "uuid-bob", InstanceName: "bob-app-1", State: "ready",
		}},
	}); err != nil {
		t.Fatal(err)
	}
	readInjected := func(target string) *schema.CatalogAuthExport {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost,
			"http://lightstar/api/v1/nodes/node-a/proxy"+target, strings.NewReader("{}"))
		req.Header.Set("Content-Type", "application/json")
		if err := injectProxyRerunCatalogAuth(req, "node-a", target); err != nil {
			t.Fatalf("inject rerun auth: %v", err)
		}
		body, err := io.ReadAll(req.Body)
		if err != nil {
			t.Fatal(err)
		}
		var payload struct {
			CatalogAuth *schema.CatalogAuthExport `json:"catalogAuth"`
		}
		if err := json.Unmarshal(body, &payload); err != nil {
			t.Fatalf("invalid rerun body %s: %v", body, err)
		}
		return payload.CatalogAuth
	}
	auth := readInjected("/api/v1/instance/uuid-bob/bootstrap/rerun")
	if auth == nil || auth.DeepSeekAPIKey != "sk-bob-rerun" || auth.DeepSeekModel != "deepseek-v4-pro" {
		t.Fatalf("bob rerun auth = %+v", auth)
	}
	if strings.Contains(auth.DeepSeekAPIKey, "admin") {
		t.Fatalf("bob rerun received admin auth: %+v", auth)
	}
	if err := service.SERVICE.CatalogAuths.ClearDeepSeekFor("bob"); err != nil {
		t.Fatal(err)
	}
	empty := readInjected("/api/v1/instance/uuid-bob/bootstrap/rerun")
	if empty == nil {
		t.Fatal("bob rerun without auth did not receive an explicit empty snapshot")
	}
	if empty.HasCredentials() {
		t.Fatalf("bob rerun without auth received credentials: %+v", empty)
	}
	// A node-local environment outside the manager records is left untouched.
	other := httptest.NewRequest(http.MethodPost,
		"http://lightstar/api/v1/nodes/node-a/proxy/api/v1/instance/uuid-other/bootstrap/rerun",
		strings.NewReader("{}"))
	if err := injectProxyRerunCatalogAuth(other, "node-a", "/api/v1/instance/uuid-other/bootstrap/rerun"); err != nil {
		t.Fatalf("node-local rerun should not be touched: %v", err)
	}
	body, err := io.ReadAll(other.Body)
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != "{}" {
		t.Fatalf("node-local rerun body changed: %s", body)
	}
}

// TestNodeEnvironmentUsesOwnerCatalogAuth verifies that a node-local
// environment installs the environment owner's Codex auth, never another
// account's, and installs none when the owner has no auth.
func TestNodeEnvironmentUsesOwnerCatalogAuth(t *testing.T) {
	automationFixture(t)
	catalogAuthAPIFixture(t)
	seedImage(t, "ubuntu-24.04")
	seedTemplate(t, "ubuntu", "ubuntu-24.04", false)
	withPreflight(t, func(string, string, string) (string, error) { return "", nil })
	oldCreate := createEnvironmentGuest
	t.Cleanup(func() { createEnvironmentGuest = oldCreate })
	var created []*schema.Instance
	createEnvironmentGuest = func(conf *schema.Instance) (*compute.Domain, compute.DomainXML, int, error) {
		copied := *conf
		created = append(created, &copied)
		return &compute.Domain{Name: conf.Name, UUID: "uuid-" + conf.Name}, compute.DomainXML{}, 0, nil
	}
	if err := service.SERVICE.CatalogAuths.SetDeepSeekConfigFor("admin", "sk-admin-node", service.CatalogAuthOptions{
		BaseURL: "https://admin.example/v1", Model: "deepseek-flash", ReasoningEffort: "high",
	}); err != nil {
		t.Fatal(err)
	}
	if err := service.SERVICE.CatalogAuths.SetDeepSeekConfigFor("bob", "sk-bob-node", service.CatalogAuthOptions{
		BaseURL: "https://bob.example/v1", Model: "deepseek-v4-pro", ReasoningEffort: "max",
	}); err != nil {
		t.Fatal(err)
	}

	create := func(owner, name string) string {
		t.Helper()
		plan, status, code, err := prepareEnvironmentPlan(schema.Environment{
			Name: name, Template: "ubuntu", Project: schema.EnvironmentProject{Url: "https://github.com/acme/app.git"},
		})
		if err != nil {
			t.Fatalf("prepare %s: %d %s %v", name, status, code, err)
		}
		if _, status, code, err := createProjectEnvironment(owner, plan, func(string, int) {}); err != nil {
			t.Fatalf("create %s: %d %s %v", name, status, code, err)
		}
		if len(created) == 0 {
			t.Fatalf("%s did not create a guest", name)
		}
		userData := created[len(created)-1].CloudInit.UserData
		if userData == "" {
			t.Fatalf("%s has no user-data", name)
		}
		return userData
	}

	bobData := create("bob", "bob-node-env")
	for _, want := range []string{"sk-bob-node", "https://bob.example/v1", `model = "deepseek-v4-pro"`} {
		if !strings.Contains(bobData, want) {
			t.Fatalf("bob environment user-data missing %q:\n%s", want, bobData)
		}
	}
	if strings.Contains(bobData, "sk-admin-node") || strings.Contains(bobData, "https://admin.example/v1") {
		t.Fatalf("bob environment received admin auth:\n%s", bobData)
	}
	adminData := create("admin", "admin-node-env")
	for _, want := range []string{"sk-admin-node", "https://admin.example/v1"} {
		if !strings.Contains(adminData, want) {
			t.Fatalf("admin environment user-data missing %q:\n%s", want, adminData)
		}
	}
	if strings.Contains(adminData, "sk-bob-node") {
		t.Fatalf("admin environment received bob auth:\n%s", adminData)
	}
	// bob without auth (admin still configured) gets no Codex auth at all.
	if err := service.SERVICE.CatalogAuths.ClearDeepSeekFor("bob"); err != nil {
		t.Fatal(err)
	}
	emptyData := create("bob", "bob-node-env-empty")
	for _, unwanted := range []string{"sk-bob-node", "sk-admin-node", "https://admin.example/v1", "https://bob.example/v1"} {
		if strings.Contains(emptyData, unwanted) {
			t.Fatalf("bob environment without auth contains %q:\n%s", unwanted, emptyData)
		}
	}
}

// TestProxyRerunCatalogAuthFailsClosedOnSnapshotError verifies that a
// manager-managed environment never reruns with the node's catalog when the
// owner's manager snapshot cannot be read (corrupt payload or unavailable
// store). The proxy must fail instead of forwarding the request unchanged.
func TestProxyRerunCatalogAuthFailsClosedOnSnapshotError(t *testing.T) {
	catalogAuthAPIFixture(t)
	store := service.SERVICE.CatalogAuths
	if err := store.SetDeepSeekConfigFor("bob", "sk-bob-rerun", service.CatalogAuthOptions{}); err != nil {
		t.Fatal(err)
	}
	oldEnvs := service.SERVICE.ClusterEnvs
	envStore := &service.ClusterEnvironments{}
	if err := envStore.Load(filepath.Join(t.TempDir(), "environments.json")); err != nil {
		t.Fatal(err)
	}
	service.SERVICE.ClusterEnvs = envStore
	t.Cleanup(func() { service.SERVICE.ClusterEnvs = oldEnvs })
	if err := envStore.Add(schema.ClusterEnvironmentRecord{
		Name: "bob-app", Owner: "bob", State: "ready",
		Members: []schema.ClusterEnvironmentMember{{
			Name: "bob-app", Node: "node-a", Instance: "uuid-bob", InstanceName: "bob-app-1", State: "ready",
		}},
	}); err != nil {
		t.Fatal(err)
	}
	// Corrupt bob's sealed payload while keeping a loadable document.
	data, err := os.ReadFile(store.File)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]interface{}
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	owners := doc["owners"].(map[string]interface{})
	bob := owners["bob"].(map[string]interface{})
	deepseek := bob["deepseek"].(map[string]interface{})
	deepseek["payload"] = "not-valid-base64"
	data, err = json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(store.File, data, 0600); err != nil {
		t.Fatal(err)
	}
	corrupted := &service.CatalogAuths{}
	if err := corrupted.Load(store.File, store.KeyFile); err != nil {
		t.Fatalf("load corrupted store: %v", err)
	}
	service.SERVICE.CatalogAuths = corrupted
	const target = "/api/v1/instance/uuid-bob/bootstrap/rerun"
	req := httptest.NewRequest(http.MethodPost,
		"http://lightstar/api/v1/nodes/node-a/proxy"+target, strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	if err := injectProxyRerunCatalogAuth(req, "node-a", target); err == nil {
		t.Fatal("corrupt owner snapshot was silently ignored; rerun would fall back to the node catalog")
	}
	body, err := io.ReadAll(req.Body)
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != "{}" {
		t.Fatalf("failed injection still rewrote the rerun body: %s", body)
	}
	// An unavailable manager store is also a fail-closed error for a
	// manager-managed environment.
	service.SERVICE.CatalogAuths = nil
	req = httptest.NewRequest(http.MethodPost,
		"http://lightstar/api/v1/nodes/node-a/proxy"+target, strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	if err := injectProxyRerunCatalogAuth(req, "node-a", target); err == nil {
		t.Fatal("missing manager catalog store was silently ignored")
	}
}
