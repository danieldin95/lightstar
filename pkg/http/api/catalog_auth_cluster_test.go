package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
)

// TestClusterEnvironmentCreatePassesCatalogAuth checks that a PolarStar-managed
// environment forwards the manager's catalog credentials to the node create
// request, where the node bootstrap installs them.
func TestClusterEnvironmentCreatePassesCatalogAuth(t *testing.T) {
	password := v1Fixture(t)
	cluster := clusterApiFixture(t)
	catalogAuthAPIFixture(t)
	if err := service.SERVICE.CatalogAuths.SetCodexAPIKey("sk-cluster-codex", service.CatalogAuthOptions{
		BaseURL: "https://api.example/v1", Model: "gpt-6.2-sol", ReasoningEffort: "xhigh",
	}); err != nil {
		t.Fatal(err)
	}
	if err := service.SERVICE.CatalogAuths.SetDeepSeekConfig("sk-cluster-deepseek", service.CatalogAuthOptions{
		BaseURL: "https://ds.example/v1", Model: "deepseek-v4-pro", ReasoningEffort: "max",
	}); err != nil {
		t.Fatal(err)
	}
	if err := service.SERVICE.CatalogAuths.SetCodexLBConfig("sk-cluster-codex-lb", service.CatalogAuthOptions{
		BaseURL: "http://clb.example/backend-api/codex", Model: "gpt-6.2-sol", ReasoningEffort: "max",
	}); err != nil {
		t.Fatal(err)
	}
	if err := service.SERVICE.CatalogAuths.SetActive(schema.AuthProviderCodexLB); err != nil {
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
	var received *schema.NodeEnvironmentCreate
	nodeServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/v1/node/automation/environments" {
			var body schema.NodeEnvironmentCreate
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			copied := body
			mu.Lock()
			received = &copied
			mu.Unlock()
			body.Instance = "uuid-" + body.Name
			body.InstanceName = body.Name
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
	body := `{"name":"cat-env","node":"node-a","template":"ubuntu","project":{"url":"git@example.com:acme/app.git"}}`
	w := serveAPI(router, basicRequest("POST", "http://lightstar/api/v1/cluster/environments", "admin", password, body))
	if w.Code != http.StatusAccepted {
		t.Fatalf("create = %d %s", w.Code, w.Body.String())
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		record, ok := store.Get("cat-env")
		if ok && record.State == "ready" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("environment did not become ready: %+v", record)
		}
		time.Sleep(10 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if received == nil || received.CatalogAuth == nil {
		t.Fatalf("node did not receive catalog auth: %+v", received)
	}
	if received.CatalogAuth.Active != schema.AuthProviderCodexLB ||
		received.CatalogAuth.CodexAPIKey != "sk-cluster-codex" ||
		received.CatalogAuth.CodexModel != "gpt-6.2-sol" ||
		received.CatalogAuth.CodexReasoningEffort != "xhigh" ||
		received.CatalogAuth.DeepSeekAPIKey != "sk-cluster-deepseek" ||
		received.CatalogAuth.DeepSeekModel != "deepseek-v4-pro" ||
		received.CatalogAuth.DeepSeekReasoningEffort != "max" ||
		received.CatalogAuth.CodexLBToken != "sk-cluster-codex-lb" ||
		received.CatalogAuth.CodexLBBaseURL != "http://clb.example/backend-api/codex" ||
		received.CatalogAuth.CodexLBModel != "gpt-6.2-sol" ||
		received.CatalogAuth.CodexLBReasoningEffort != "max" {
		t.Fatalf("catalog auth = %+v", received.CatalogAuth)
	}
}
