package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/task"
)

func TestManagerAutomationToken(t *testing.T) {
	password := v1Fixture(t)
	cluster := clusterApiFixture(t)
	owners := clusterOwnersFixture(t)
	if err := owners.SetResourceVisibility(clusterResourceTemplate, "node-a", "ubuntu", "ubuntu", "admin", true, "test"); err != nil {
		t.Fatal(err)
	}
	store, server, _, _ := clusterEnvironmentFixture(t)
	injectNode(t, cluster, schema.ClusterNode{
		Name: "node-a", URL: server.URL, Status: schema.NodeStatus{State: schema.NodeStateReady},
	})
	catalogNode, _ := fakeFederationNode(t, map[string]http.HandlerFunc{
		"GET /api/v1/node/templates": jsonReply(schema.ListTemplate{Items: []schema.Template{{Name: "ci-template"}}}),
		"GET /api/v1/node/images":    jsonReply(schema.ListImage{Items: []schema.Image{{Name: "ci-image"}}}),
		"GET /api/v1/secret":         jsonReply(schema.ListSecret{Items: []schema.Secret{{Name: "ci-key"}}}),
	})
	injectNode(t, cluster, schema.ClusterNode{
		Name: "catalog-node", URL: catalogNode.URL, Status: schema.NodeStatus{State: schema.NodeStateReady},
	})
	router := tokenRoleRouter(true)
	Cluster{}.Router(router)
	runner := createTokenAsAdmin(t, router, password, `{"name":"runner","scopes":["env-automation"]}`)
	assertGroupStrings(t, "runner scopes", runner.Scopes, []string{"catalog:r", "env:rw"})
	assertGroupStrings(t, "runner groups", runner.Groups, []string{"env-automation"})

	call := func(token, method, path, body string, want int) string {
		t.Helper()
		w := serveAPI(router, bearerTokenRequest(method, "/api/v1/"+path, token, body))
		if w.Code != want {
			t.Fatalf("%s %s = %d, want %d: %s", method, path, w.Code, want, w.Body.String())
		}
		return w.Body.String()
	}
	self := decodeCreatedTokenGroups(t, call(runner.Token, "GET", "token/self", "", http.StatusOK))
	assertGroupStrings(t, "self scopes", self.Scopes, runner.Scopes)
	assertGroupStrings(t, "self groups", self.Groups, runner.Groups)

	const envs = "cluster/environments"
	const tasks = "cluster/tasks"
	catalog := createTokenAsAdmin(t, router, password, `{"name":"catalog","scopes":["catalog:r"]}`)
	env := createTokenAsAdmin(t, router, password, `{"name":"env","scopes":["env:rw"]}`)
	for resource, name := range map[string]string{"templates": "ci-template", "images": "ci-image", "secrets": "ci-key"} {
		path := "cluster/" + resource + "?node=catalog-node&partial=false"
		if result := call(runner.Token, "GET", path, "", http.StatusOK); !strings.Contains(result, name) {
			t.Fatalf("expected %s in %s", name, result)
		}
		call(catalog.Token, "GET", path, "", http.StatusOK)
		call(env.Token, "GET", path, "", http.StatusForbidden)
	}
	call(catalog.Token, "GET", envs, "", http.StatusForbidden)
	call(catalog.Token, "POST", envs, "{}", http.StatusForbidden)
	call(catalog.Token, "GET", tasks, "", http.StatusForbidden)
	for _, path := range []string{"nodes", "nodes/node-a/token", "nodes/node-a/proxy/api/v1/secret",
		"cluster/instances", "cluster/networks", "cluster/datastores", "cluster/health", "cluster/node-tasks", "token"} {
		call(runner.Token, "GET", path, "", http.StatusForbidden)
	}
	for _, path := range []string{"nodes", "nodes/node-a/proxy/api/v1/environment", "cluster/instances",
		"cluster/catalog/copy", "token"} {
		call(runner.Token, "POST", path, "{}", http.StatusForbidden)
	}

	// Even an admin-owned runner can only poll its own environment operations.
	other := task.CreatePrefix("ct-", "cluster.environment.create", "bob")
	copyTask := task.CreatePrefix("ct-", "cluster.catalog.copy", "admin")
	body := `{"name":"ci-env","node":"node-a","template":"ubuntu","project":{"url":"https://example.org/app.git"}}`
	call(runner.Token, "POST", envs, body, http.StatusAccepted)
	record := waitClusterEnvironmentReady(t, store, "ci-env")
	call(runner.Token, "GET", envs+"/ci-env", "", http.StatusOK)
	call(env.Token, "GET", tasks+"/"+record.TaskID, "", http.StatusOK)
	call(runner.Token, "DELETE", tasks+"/"+record.TaskID, "", http.StatusForbidden)
	list := call(runner.Token, "GET", tasks, "", http.StatusOK)
	if !strings.Contains(list, record.TaskID) {
		t.Fatalf("missing environment task: %s", list)
	}
	for _, id := range []string{other.Id, copyTask.Id} {
		if strings.Contains(list, id) {
			t.Fatalf("unexpected task %s in %s", id, list)
		}
		call(runner.Token, "GET", tasks+"/"+id, "", http.StatusForbidden)
	}

	bob := createTokenAsAdmin(t, router, password, `{"name":"other-runner","user":"bob","scopes":["env-automation"]}`)
	call(bob.Token, "POST", envs, `{"name":"bob-env","node":"node-a","template":"ubuntu","project":{"url":"https://example.org/app.git"},"members":[{"name":"worker","owner":"admin"}]}`, http.StatusAccepted)
	bobEnv := waitClusterEnvironmentReady(t, store, "bob-env")
	if bobEnv.Owner != "bob" || bobEnv.Members[0].Owner != "bob" {
		t.Fatalf("unexpected owner: %+v", bobEnv)
	}
	call(bob.Token, "GET", tasks+"/"+bobEnv.TaskID, "", http.StatusOK)
	call(runner.Token, "GET", tasks+"/"+bobEnv.TaskID, "", http.StatusForbidden)
	list = call(runner.Token, "GET", envs, "", http.StatusOK)
	if !strings.Contains(list, "ci-env") || strings.Contains(list, "bob-env") {
		t.Fatalf("unexpected environment list: %s", list)
	}
	call(runner.Token, "GET", envs+"/bob-env", "", http.StatusNotFound)
	mixed := createTokenAsAdmin(t, router, password, `{"name":"mixed","scopes":["cluster-read","env-automation"]}`)
	call(mixed.Token, "GET", envs+"/bob-env", "", http.StatusOK)
	for _, token := range []string{runner.Token, mixed.Token} {
		call(token, "POST", envs+"/bob-env/clone", `{"name":"copy"}`, http.StatusNotFound)
		call(token, "POST", envs+"/bob-env/renew", `{"ttl":"1h"}`, http.StatusNotFound)
		call(token, "DELETE", envs+"/bob-env", "", http.StatusNotFound)
	}
	call(runner.Token, "POST", envs+"/ci-env/renew", `{"ttl":"1h"}`, http.StatusOK)
	call(runner.Token, "POST", envs+"/ci-env/clone", `{"name":"copy"}`, http.StatusAccepted)
	waitClusterEnvironmentReady(t, store, "copy")
	call(runner.Token, "DELETE", envs+"/copy", "", http.StatusOK)
	call(env.Token, "DELETE", envs+"/ci-env", "", http.StatusOK)
	call(bob.Token, "DELETE", envs+"/bob-env", "", http.StatusOK)
}

func TestAutomationFailedEnvironmentCleanup(t *testing.T) {
	password := v1Fixture(t)
	cluster := clusterApiFixture(t)
	store, _, _, _ := clusterEnvironmentFixture(t)
	const base = "/api/v1/node/automation/environments/lab-"
	node, calls := fakeFederationNode(t, map[string]http.HandlerFunc{
		"GET " + base + "reused": jsonReply(environmentCreationResult{
			Environment: schema.Environment{Owner: "bob", Instance: "new"},
		}),
		"GET " + base + "ours": jsonReply(environmentCreationResult{
			Environment: schema.Environment{Owner: "admin", Instance: "confirmed"},
		}),
		"DELETE " + base + "ours": jsonReply(map[string]string{"message": "deleted"}),
	})
	injectNode(t, cluster, schema.ClusterNode{Name: "node-a", URL: node.URL})
	if err := store.Add(schema.ClusterEnvironmentRecord{
		Name: "lab", Owner: "admin", State: "failed",
		Members: []schema.ClusterEnvironmentMember{
			{Node: "node-a", Name: "conflict"},
			{Node: "node-a", Name: "reused", Instance: "old"},
			{Node: "node-a", Name: "ours", Instance: "confirmed"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	router := tokenRoleRouter(true)
	Cluster{}.Router(router)
	runner := createTokenAsAdmin(t, router, password, `{"name":"runner","scopes":["env-automation"]}`)
	w := serveAPI(router, bearerTokenRequest("DELETE", "/api/v1/cluster/environments/lab", runner.Token, ""))
	if w.Code != http.StatusOK {
		t.Fatalf("delete = %d %s", w.Code, w.Body.String())
	}
	for _, want := range []string{"GET " + base + "reused", "GET " + base + "ours", "DELETE " + base + "ours"} {
		got := nextCapturedRequest(t, calls)
		if got.Method+" "+got.Path != want {
			t.Fatalf("got %s %s, want %s", got.Method, got.Path, want)
		}
	}
	if len(calls) != 0 {
		t.Fatal("unexpected extra node requests")
	}
}

func TestAutomationGroupOnUserTokenRoutes(t *testing.T) {
	password := v1Fixture(t)
	for _, manager := range []bool{false, true} {
		router := tokenRoleRouter(manager)
		User{Manager: manager}.Router(router)
		for _, path := range []string{"/api/user/bob/token", "/api/v1/token"} {
			req := basicRequest("POST", path, "admin", password, `{"name":"runner","scopes":["env-automation"]}`)
			w := serveAPI(router, req)
			if !manager {
				if w.Code != http.StatusUnprocessableEntity {
					t.Fatalf("node %s accepted manager group: %d", path, w.Code)
				}
				continue
			}
			if w.Code != http.StatusCreated {
				t.Fatalf("manager %s: %d %s", path, w.Code, w.Body.String())
			}
			token := decodeCreatedTokenGroups(t, w.Body.String())
			assertGroupStrings(t, path, token.Scopes, []string{"catalog:r", "env:rw"})
		}
	}
}
