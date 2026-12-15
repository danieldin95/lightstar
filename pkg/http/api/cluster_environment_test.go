package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
	"github.com/danieldin95/lightstar/pkg/task"
)

func clusterEnvironmentFixture(t *testing.T) (*service.ClusterEnvironments, *httptest.Server, *int32, *int32) {
	t.Helper()
	old := service.SERVICE.ClusterEnvs
	t.Cleanup(func() { service.SERVICE.ClusterEnvs = old })
	store := &service.ClusterEnvironments{}
	if err := store.Load(filepath.Join(t.TempDir(), "environments.json")); err != nil {
		t.Fatalf("load cluster environments: %v", err)
	}
	service.SERVICE.ClusterEnvs = store
	var created, deleted int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/node/automation/environments":
			atomic.AddInt32(&created, 1)
			env := schema.Environment{}
			if err := json.NewDecoder(r.Body).Decode(&env); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			if strings.TrimSpace(env.Template) != "" && strings.TrimSpace(env.Image) != "" {
				w.WriteHeader(http.StatusUnprocessableEntity)
				writeTestJSON(t, w, map[string]interface{}{"error": map[string]string{
					"code": "invalid_template", "message": "template and image cannot be combined; template is the preferred source",
				}})
				return
			}
			env.Instance = "uuid-" + env.Name
			env.InstanceName = env.Name
			env.CreatedAt = time.Now().Format(time.RFC3339)
			writeTestJSON(t, w, map[string]interface{}{"environment": env})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/node/environments":
			writeTestJSON(t, w, schema.ListEnvironment{Items: []schema.Environment{}})
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/api/v1/node/automation/environments/"):
			atomic.AddInt32(&deleted, 1)
			writeTestJSON(t, w, map[string]string{"message": "deleted"})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	return store, server, &created, &deleted
}

func TestClusterEnvironmentLifecycle(t *testing.T) {
	password := v1Fixture(t)
	cluster := clusterApiFixture(t)
	store, nodeServer, created, deleted := clusterEnvironmentFixture(t)
	router := federationRouter()
	injectNode(t, cluster, schema.ClusterNode{
		Name: "node-a", URL: nodeServer.URL, Token: "tok",
		Status: schema.NodeStatus{State: schema.NodeStateReady},
	})
	call := func(method, target, body string) *httptest.ResponseRecorder {
		return serveAPI(router, basicRequest(method, "http://lightstar"+target, "admin", password, body))
	}

	body := `{"name":"env-1","node":"node-a","template":"ubuntu","project":{"url":"git@example.com:acme/app.git"},"sshKeys":["ssh-ed25519 AAAA"]}`
	w := call("POST", "/api/v1/cluster/environments", body)
	if w.Code != http.StatusAccepted {
		t.Fatalf("create = %d %s", w.Code, w.Body.String())
	}
	var accepted struct {
		TaskID string `json:"taskId"`
		Name   string `json:"name"`
		State  string `json:"state"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &accepted); err != nil {
		t.Fatalf("decode create: %v", err)
	}
	if !strings.HasPrefix(accepted.TaskID, "ct-") || accepted.Name != "env-1" || accepted.State != "pending" {
		t.Fatalf("accepted = %+v", accepted)
	}

	deadline := time.Now().Add(5 * time.Second)
	for {
		record, ok := store.Get("env-1")
		if ok && record.State == "ready" {
			if len(record.Members) != 1 || record.Members[0].Instance != "uuid-env-1" {
				t.Fatalf("record = %+v", record)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("environment did not become ready: %+v", record)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := atomic.LoadInt32(created); got != 1 {
		t.Fatalf("node create calls = %d", got)
	}

	// The manager task is queryable and done.
	w = call("GET", "/api/v1/cluster/tasks/"+accepted.TaskID, "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"state":"done"`) {
		t.Fatalf("task = %d %s", w.Code, w.Body.String())
	}

	// The aggregated list keeps one managed item and hides the node-local copy
	// of the same environment.
	w = call("GET", "/api/v1/cluster/environments", "")
	if w.Code != http.StatusOK {
		t.Fatalf("list = %d %s", w.Code, w.Body.String())
	}
	var list schema.ListClusterEnvironment
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	var managed *schema.ClusterEnvironment
	for index := range list.Items {
		if list.Items[index].Name == "env-1" {
			managed = &list.Items[index]
		}
	}
	if managed == nil || !managed.Managed || managed.State != "ready" || managed.Node != "node-a" {
		t.Fatalf("managed item = %+v", managed)
	}

	w = call("GET", "/api/v1/cluster/environments/env-1", "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"managed":true`) {
		t.Fatalf("detail = %d %s", w.Code, w.Body.String())
	}

	// Delete forwards to the node and drops the manager record.
	w = call("DELETE", "/api/v1/cluster/environments/env-1", "")
	if w.Code != http.StatusOK {
		t.Fatalf("delete = %d %s", w.Code, w.Body.String())
	}
	if got := atomic.LoadInt32(deleted); got != 1 {
		t.Fatalf("node delete calls = %d", got)
	}
	if _, ok := store.Get("env-1"); ok {
		t.Fatal("cluster environment record was not removed")
	}
}

func TestClusterEnvironmentCloneDropsResolvedImage(t *testing.T) {
	password := v1Fixture(t)
	cluster := clusterApiFixture(t)
	store, nodeServer, created, _ := clusterEnvironmentFixture(t)
	router := federationRouter()
	injectNode(t, cluster, schema.ClusterNode{
		Name: "node-a", URL: nodeServer.URL, Token: "tok",
		Status: schema.NodeStatus{State: schema.NodeStateReady},
	})
	// Node records store the image resolved from their template. Cloning the
	// definition must send only the template, or the node rejects the create.
	if err := store.Add(schema.ClusterEnvironmentRecord{
		Name: "env-src", Owner: "admin", State: "ready",
		Spec: schema.Environment{
			Name: "env-src", Template: "ubuntu", Image: "ubuntu-24.04", Clone: "linked",
			Project: schema.EnvironmentProject{Url: "https://github.com/acme/app.git"},
		},
		Members: []schema.ClusterEnvironmentMember{{
			Name: "env-src", Node: "node-a", Template: "ubuntu", Image: "ubuntu-24.04",
			Clone: "linked", State: "ready",
		}},
	}); err != nil {
		t.Fatalf("add source environment: %v", err)
	}
	w := serveAPI(router, basicRequest("POST",
		"http://lightstar/api/v1/cluster/environments/env-src/clone", "admin", password,
		`{"name":"env-copy"}`))
	if w.Code != http.StatusAccepted {
		t.Fatalf("clone = %d %s", w.Code, w.Body.String())
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		record, ok := store.Get("env-copy")
		if ok && record.State == "ready" {
			if record.Spec.Template != "ubuntu" || record.Spec.Image != "" {
				t.Fatalf("clone spec = %+v", record.Spec)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("clone did not become ready: %+v", record)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if got := atomic.LoadInt32(created); got != 1 {
		t.Fatalf("node create calls = %d", got)
	}
}

func TestClusterEnvironmentValidation(t *testing.T) {
	password := v1Fixture(t)
	clusterApiFixture(t)
	store, nodeServer, _, _ := clusterEnvironmentFixture(t)
	router := federationRouter()
	service.SERVICE.ClusterEnvs = store
	injectNode(t, service.SERVICE.Cluster, schema.ClusterNode{
		Name: "node-a", URL: nodeServer.URL, Token: "tok",
		Status: schema.NodeStatus{State: schema.NodeStateReady},
	})
	call := func(target, body string) *httptest.ResponseRecorder {
		return serveAPI(router, basicRequest("POST", "http://lightstar"+target, "admin", password, body))
	}
	cases := []struct {
		name string
		body string
		code string
	}{
		{"missing name", `{"node":"node-a","template":"ubuntu","project":{"url":"x"}}`, "invalid_name"},
		{"missing project", `{"name":"env-1","node":"node-a","template":"ubuntu"}`, "invalid_project"},
		{"missing template", `{"name":"env-1","node":"node-a","project":{"url":"x"}}`, "invalid_template"},
		{"unknown node", `{"name":"env-1","node":"missing","template":"ubuntu","project":{"url":"x"}}`, "node_not_found"},
		{"too many members", `{"name":"env-1","members":[{"name":"a"},{"name":"b"}]}`, "unsupported_topology"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := call("/api/v1/cluster/environments", c.body)
			if w.Code < 400 || decodeError(t, w.Body.String()).Error.Code != c.code {
				t.Fatalf("%s = %d %s", c.name, w.Code, w.Body.String())
			}
		})
	}
}

func TestClusterTaskDelete(t *testing.T) {
	password := v1Fixture(t)
	clusterApiFixture(t)
	router := federationRouter()
	task.Reset()
	t.Cleanup(task.Reset)

	finished := task.CreatePrefix("ct-", "cluster.catalog.copy", "admin")
	task.Update(finished.Id, func(item *task.Task) {
		item.State = task.StateDone
		item.FinishedAt = time.Now().Format(time.RFC3339)
	})
	running := task.CreatePrefix("ct-", "cluster.environment.create", "admin")
	task.Update(running.Id, func(item *task.Task) { item.State = task.StateRunning })
	nodeTask := task.Create("instance.create", "admin")

	call := func(method, target string) *httptest.ResponseRecorder {
		return serveAPI(router, basicRequest(method, "http://lightstar"+target, "admin", password, ""))
	}
	w := call("DELETE", "/api/v1/cluster/tasks/"+running.Id)
	if w.Code != http.StatusConflict || decodeError(t, w.Body.String()).Error.Code != "task_active" {
		t.Fatalf("running task delete = %d %s", w.Code, w.Body.String())
	}
	w = call("DELETE", "/api/v1/cluster/tasks/"+finished.Id)
	if w.Code != http.StatusOK {
		t.Fatalf("finished task delete = %d %s", w.Code, w.Body.String())
	}
	if _, ok := task.Get(finished.Id); ok {
		t.Fatal("finished cluster task record was not deleted")
	}
	if _, ok := task.Get(running.Id); !ok {
		t.Fatal("running cluster task was deleted")
	}
	w = call("DELETE", "/api/v1/cluster/tasks/"+nodeTask.Id)
	if w.Code != http.StatusNotFound {
		t.Fatalf("node task via cluster route = %d %s", w.Code, w.Body.String())
	}
}
