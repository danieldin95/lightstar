package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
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
	var environments sync.Map
	const prefix = "/api/v1/node/automation/environments/"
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
			environments.Store(env.Name, env)
			writeTestJSON(t, w, map[string]interface{}{"environment": env})
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, prefix):
			env, ok := environments.Load(strings.TrimPrefix(r.URL.Path, prefix))
			if !ok {
				ErrorJson(w, http.StatusNotFound, "not_found", "environment not found")
				return
			}
			writeTestJSON(t, w, map[string]interface{}{"environment": env})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/node/environments":
			writeTestJSON(t, w, schema.ListEnvironment{Items: []schema.Environment{}})
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, prefix):
			environments.Delete(strings.TrimPrefix(r.URL.Path, prefix))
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
	owners := clusterOwnersFixture(t)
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
			if owned, found := owners.GetResource(clusterResourceInstance, "node-a", "uuid-env-1"); !found ||
				owned.Owner != schema.DefaultOwner || owned.Public {
				t.Fatalf("environment owner ledger = %+v, found=%v", owned, found)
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

func TestClusterEnvironmentMultiMemberLifecycle(t *testing.T) {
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
	body := `{"name":"lab","node":"node-a","template":"ubuntu","project":{"url":"git@example.com:acme/app.git"},
		"members":[{"name":"client"},{"name":"server","template":"rocky","resources":{"cpu":2,"mem":2048}}]}`
	w := call("POST", "/api/v1/cluster/environments", body)
	if w.Code != http.StatusAccepted {
		t.Fatalf("multi create = %d %s", w.Code, w.Body.String())
	}
	deadline := time.Now().Add(5 * time.Second)
	var record schema.ClusterEnvironmentRecord
	for {
		var ok bool
		record, ok = store.Get("lab")
		if ok && record.State == "ready" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("multi environment did not become ready: %+v", record)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(record.Members) != 2 {
		t.Fatalf("members = %+v", record.Members)
	}
	for index, want := range []struct {
		name, template, instanceName string
		cpu                          uint
	}{
		{"client", "ubuntu", "lab-client", 0},
		{"server", "rocky", "lab-server", 2},
	} {
		member := record.Members[index]
		if member.Name != want.name || member.Node != "node-a" ||
			member.Template != want.template || member.InstanceName != want.instanceName ||
			member.Resources.Cpu != want.cpu || member.State != "ready" {
			t.Fatalf("member[%d] = %+v", index, member)
		}
		if member.Instance != "uuid-"+want.instanceName {
			t.Fatalf("member[%d] instance = %q", index, member.Instance)
		}
	}
	if got := atomic.LoadInt32(created); got != 2 {
		t.Fatalf("node create calls = %d", got)
	}
	w = call("GET", "/api/v1/cluster/environments/lab", "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"client"`) ||
		!strings.Contains(w.Body.String(), `"server"`) {
		t.Fatalf("detail = %d %s", w.Code, w.Body.String())
	}
	if w = call("DELETE", "/api/v1/cluster/environments/lab", ""); w.Code != http.StatusOK {
		t.Fatalf("multi delete = %d %s", w.Code, w.Body.String())
	}
	if got := atomic.LoadInt32(deleted); got != 2 {
		t.Fatalf("node delete calls = %d", got)
	}
	if _, ok := store.Get("lab"); ok {
		t.Fatal("multi environment record was not removed")
	}
}

func TestClusterEnvironmentMultiMemberCreationCleansUp(t *testing.T) {
	password := v1Fixture(t)
	cluster := clusterApiFixture(t)
	store := &service.ClusterEnvironments{}
	if err := store.Load(filepath.Join(t.TempDir(), "environments.json")); err != nil {
		t.Fatal(err)
	}
	old := service.SERVICE.ClusterEnvs
	service.SERVICE.ClusterEnvs = store
	t.Cleanup(func() { service.SERVICE.ClusterEnvs = old })
	var created, deleted []string
	var calls sync.Mutex
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/node/automation/environments":
			env := schema.Environment{}
			if err := json.NewDecoder(r.Body).Decode(&env); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			calls.Lock()
			created = append(created, env.Name)
			calls.Unlock()
			if env.Name == "lab-server" {
				w.WriteHeader(http.StatusUnprocessableEntity)
				writeTestJSON(t, w, map[string]interface{}{"error": map[string]string{
					"code": "invalid_template", "message": "missing template",
				}})
				return
			}
			env.Instance = "uuid-" + env.Name
			env.InstanceName = env.Name
			writeTestJSON(t, w, map[string]interface{}{"environment": env})
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/api/v1/node/automation/environments/"):
			calls.Lock()
			deleted = append(deleted, strings.TrimPrefix(r.URL.Path, "/api/v1/node/automation/environments/"))
			calls.Unlock()
			writeTestJSON(t, w, map[string]string{"message": "deleted"})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	router := federationRouter()
	injectNode(t, cluster, schema.ClusterNode{
		Name: "node-a", URL: server.URL, Token: "tok",
		Status: schema.NodeStatus{State: schema.NodeStateReady},
	})
	body := `{"name":"lab","node":"node-a","template":"ubuntu","project":{"url":"git@example.com:acme/app.git"},
		"members":[{"name":"client"},{"name":"server"}]}`
	w := serveAPI(router, basicRequest("POST", "http://lightstar/api/v1/cluster/environments", "admin", password, body))
	if w.Code != http.StatusAccepted {
		t.Fatalf("create = %d %s", w.Code, w.Body.String())
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		record, ok := store.Get("lab")
		if ok && record.State == "failed" {
			if len(record.Members) != 2 || record.Members[0].State != "failed" {
				t.Fatalf("failed record members = %+v", record.Members)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("environment did not fail: %+v", record)
		}
		time.Sleep(10 * time.Millisecond)
	}
	calls.Lock()
	gotCreated := append([]string(nil), created...)
	gotDeleted := append([]string(nil), deleted...)
	calls.Unlock()
	if len(gotCreated) != 2 || gotCreated[0] != "lab-client" || gotCreated[1] != "lab-server" {
		t.Fatalf("node create sequence = %v", gotCreated)
	}
	if len(gotDeleted) != 1 || gotDeleted[0] != "lab-client" {
		t.Fatalf("cleanup deletes = %v", gotDeleted)
	}
}

func TestClusterEnvironmentMultiMemberClone(t *testing.T) {
	password := v1Fixture(t)
	cluster := clusterApiFixture(t)
	store, nodeServer, created, _ := clusterEnvironmentFixture(t)
	router := federationRouter()
	injectNode(t, cluster, schema.ClusterNode{
		Name: "node-a", URL: nodeServer.URL, Token: "tok",
		Status: schema.NodeStatus{State: schema.NodeStateReady},
	})
	if err := store.Add(schema.ClusterEnvironmentRecord{
		Name: "lab", Owner: "admin", State: "ready",
		Spec: schema.Environment{
			Name: "lab", Template: "ubuntu", Clone: "linked",
			Project: schema.EnvironmentProject{
				Url:  "https://github.com/acme/app.git",
				Auth: schema.EnvironmentAuth{Type: "ssh_deploy_key", SecretRef: "lab-key"},
			},
		},
		Members: []schema.ClusterEnvironmentMember{
			{Name: "client", Node: "node-a", Template: "ubuntu", Clone: "linked", State: "ready"},
			{Name: "server", Node: "node-a", Template: "rocky", Clone: "full", State: "ready"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	w := serveAPI(router, basicRequest("POST",
		"http://lightstar/api/v1/cluster/environments/lab/clone", "admin", password,
		`{"name":"lab-copy"}`))
	if w.Code != http.StatusAccepted {
		t.Fatalf("clone = %d %s", w.Code, w.Body.String())
	}
	deadline := time.Now().Add(5 * time.Second)
	var copied schema.ClusterEnvironmentRecord
	for {
		var ok bool
		copied, ok = store.Get("lab-copy")
		if ok && copied.State == "ready" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("clone did not become ready: %+v", copied)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(copied.Members) != 2 ||
		copied.Members[0].InstanceName != "lab-copy-client" ||
		copied.Members[1].InstanceName != "lab-copy-server" ||
		copied.Members[1].Template != "rocky" ||
		copied.Members[1].Clone != "full" {
		t.Fatalf("cloned members = %+v", copied.Members)
	}
	if copied.Spec.Project.Auth.Type != "ssh_deploy_key" || copied.Spec.Project.Auth.SecretRef != "lab-key" {
		t.Fatalf("cloned project auth = %+v", copied.Spec.Project.Auth)
	}
	if got := atomic.LoadInt32(created); got != 2 {
		t.Fatalf("node create calls = %d", got)
	}
}

func TestMergeManagedClusterEnvironmentsHidesMembers(t *testing.T) {
	old := service.SERVICE.ClusterEnvs
	t.Cleanup(func() { service.SERVICE.ClusterEnvs = old })
	service.SERVICE.ClusterEnvs = &service.ClusterEnvironments{Items: map[string]*schema.ClusterEnvironmentRecord{}}
	if err := service.SERVICE.ClusterEnvs.Add(schema.ClusterEnvironmentRecord{
		Name: "lab", Owner: "admin", State: "ready",
		Members: []schema.ClusterEnvironmentMember{{Name: "client"}, {Name: "server"}},
	}); err != nil {
		t.Fatal(err)
	}
	items := []schema.ClusterEnvironment{
		{Environment: schema.Environment{Name: "lab-client"}},
		{Environment: schema.Environment{Name: "lab-server"}},
		{Environment: schema.Environment{Name: "manual"}},
	}
	out := mergeManagedClusterEnvironments(items)
	names := make([]string, 0, len(out))
	for _, item := range out {
		names = append(names, item.Name)
	}
	if len(names) != 2 || names[0] != "manual" || names[1] != "lab" {
		t.Fatalf("merged environment names = %v", names)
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
	clusterNetworkFixture(t)
	router := federationRouter()
	service.SERVICE.ClusterEnvs = store
	injectNode(t, service.SERVICE.Cluster, schema.ClusterNode{
		Name: "node-a", URL: nodeServer.URL, Token: "tok",
		Status: schema.NodeStatus{State: schema.NodeStateReady},
	})
	injectNode(t, service.SERVICE.Cluster, schema.ClusterNode{
		Name: "node-b", URL: nodeServer.URL, Token: "tok",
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
		{"duplicate member", `{"name":"env-1","project":{"url":"x"},"template":"ubuntu","members":[{"name":"a"},{"name":"a"}]}`, "invalid_member"},
		{"empty member name", `{"name":"env-1","project":{"url":"x"},"template":"ubuntu","members":[{"name":"a"},{"name":""}]}`, "invalid_member"},
		{"member missing template", `{"name":"env-1","project":{"url":"x"},"members":[{"name":"a"},{"name":"b"}]}`, "invalid_template"},
		{"members on different nodes", `{"name":"env-1","project":{"url":"x"},"template":"ubuntu","members":[{"name":"a","node":"node-a"},{"name":"b","node":"node-b"}]}`, "unsupported_topology"},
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

func TestEnrichEnvironmentInstanceIPFillsVXLANInterface(t *testing.T) {
	old := service.SERVICE.ClusterEnvs
	t.Cleanup(func() { service.SERVICE.ClusterEnvs = old })
	store := &service.ClusterEnvironments{}
	if err := store.Load(filepath.Join(t.TempDir(), "environments.json")); err != nil {
		t.Fatalf("load cluster environments: %v", err)
	}
	service.SERVICE.ClusterEnvs = store
	if err := store.Add(schema.ClusterEnvironmentRecord{
		Name:  "k8s-dev",
		Owner: "admin",
		Members: []schema.ClusterEnvironmentMember{{
			Name: "master", Node: "node-254", Instance: "uuid-master", InstanceName: "k8s-dev-master",
			IP: "10.77.0.2", Networks: []string{"k8s-net"},
		}},
		Networks: []schema.EnvironmentNetwork{{
			Name: "k8s-net", Provider: "vxlan-mesh", Prefix: "10.77.0.0/24", MTU: 1450, VNI: 10001,
		}},
	}); err != nil {
		t.Fatalf("add environment: %v", err)
	}
	instance := schema.Instance{
		UUID: "uuid-master", Name: "k8s-dev-master",
		Interfaces: []schema.Interface{
			{Source: "vr-10001", Network: "k8s-net"},
			{Source: "virbr0", Network: "net-a"},
		},
	}
	enrichEnvironmentInstanceIP("node-254", &instance)
	if instance.Interfaces[0].IpAddr != "10.77.0.2" {
		t.Fatalf("VXLAN interface IP = %q, want 10.77.0.2", instance.Interfaces[0].IpAddr)
	}
	if instance.Interfaces[1].IpAddr != "" {
		t.Fatalf("unrelated interface IP = %q, want empty", instance.Interfaces[1].IpAddr)
	}
	// A node mismatch must not leak the allocation onto another node's guest.
	other := schema.Instance{UUID: "uuid-master", Name: "k8s-dev-master",
		Interfaces: []schema.Interface{{Source: "vr-10001"}}}
	enrichEnvironmentInstanceIP("node-250", &other)
	if other.Interfaces[0].IpAddr != "" {
		t.Fatalf("node-mismatched interface IP = %q, want empty", other.Interfaces[0].IpAddr)
	}
}
