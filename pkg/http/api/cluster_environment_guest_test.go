package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/danieldin95/lightstar/pkg/compute"
	"github.com/danieldin95/lightstar/pkg/metrics"
	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
)

func environmentTestRecord() schema.ClusterEnvironmentRecord {
	return schema.ClusterEnvironmentRecord{Name: "lab", Owner: "bob", State: "ready",
		Members: []schema.ClusterEnvironmentMember{
			{Name: "worker", Owner: "bob", State: "ready", Node: "a", Instance: "uuid-1", InstanceName: "lab-worker"},
		}}
}

// Exercise the actual node service-token handlers, with only the hypervisor
// and the serial transcript replaced.
func TestClusterEnvironmentLog(t *testing.T) {
	password := automationFixture(t)
	cluster := clusterApiFixture(t)
	store, _, _, _ := clusterEnvironmentFixture(t)
	if err := store.Add(environmentTestRecord()); err != nil {
		t.Fatal(err)
	}
	manager := tokenRoleRouter(true)
	Cluster{}.Router(manager)
	runner := createTokenAsAdmin(t, manager, password, `{"name":"runner","user":"bob","scopes":["env-automation"]}`)
	node := v1Router()
	serviceToken := createToken(t, node, password, `{"name":"polar","scopes":["node-service"]}`)
	server := httptest.NewServer(node)
	t.Cleanup(server.Close)
	injectNode(t, cluster, schema.ClusterNode{Name: "a", URL: server.URL, Token: serviceToken.Token})
	if err := service.SERVICE.Meta.Set(service.InstanceMeta{Name: "lab-worker", Owner: "bob",
		Labels: map[string]string{EnvironmentLabel: "lab-worker"}}); err != nil {
		t.Fatal(err)
	}
	const path = "/api/v1/cluster/environments/lab/log"
	for _, tc := range []struct {
		state, text string
	}{
		{"pending", "booting"},
		{"running", strings.TrimSuffix(consoleTranscript("clone", "running", 0, "fetching"), "== star-bootstrap end 2026-12-08T06:00:40Z\n")},
		{"running", strings.TrimSuffix(consoleTranscript("clone", "done", 0, "cloned"), "== star-bootstrap end 2026-12-08T06:00:40Z\n")},
		{"failed", consoleTranscript("clone", "failed", 128, "clone failed")},
		{"done", consoleTranscript("clone", "done", 0, "cloned ok") + "late console output"},
	} {
		t.Run(tc.state, func(t *testing.T) {
			withConsoleLog(t, tc.text)
			fakeV1Lookup(t, map[string]*compute.Domain{"uuid-1": {Name: "lab-worker", UUID: "uuid-1"}})
			w := serveAPI(manager, bearerTokenRequest("GET", path, runner.Token, ""))
			if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("log = %d %s", w.Code, w.Body.String())
			}
			got := decodeLog(t, w.Body.Bytes())
			if got.Name != "lab" || got.Bootstrap.State != tc.state || strings.Contains(got.Log, "Linux version") ||
				strings.Contains(got.Log, "late console") || (tc.state == "done" && !strings.Contains(got.Log, "cloned ok")) ||
				(tc.state == "failed" && got.Bootstrap.ExitCode != 128) {
				t.Fatalf("unexpected log: %+v", got)
			}
		})
	}
}

func TestClusterEnvironmentGuestScopes(t *testing.T) {
	password := v1Fixture(t)
	cluster := clusterApiFixture(t)
	owners := clusterOwnersFixture(t)
	store, _, _, _ := clusterEnvironmentFixture(t)
	record := environmentTestRecord()
	record.Members = append(record.Members, schema.ClusterEnvironmentMember{
		Node: "a", Name: "db", Instance: "uuid-db", InstanceName: "lab-db", Owner: "bob", State: "ready"})
	if err := store.Add(record); err != nil {
		t.Fatal(err)
	}
	router := tokenRoleRouter(true)
	Cluster{}.Router(router)
	owner := createTokenAsAdmin(t, router, password, `{"name":"owner","user":"bob","scopes":["env:rw"]}`).Token
	other := createTokenAsAdmin(t, router, password, `{"name":"other","scopes":["env-automation"]}`).Token
	mixed := createTokenAsAdmin(t, router, password, `{"name":"mixed","scopes":["env:rw","cluster:r"]}`).Token
	mixedOwner := createTokenAsAdmin(t, router, password, `{"name":"mixed-owner","user":"bob","scopes":["env:rw","cluster:r"]}`).Token
	catalog := createTokenAsAdmin(t, router, password, `{"name":"catalog","scopes":["catalog:r"]}`).Token
	const guest = "/api/v1/cluster/instances/"
	const log = "/api/v1/cluster/environments/lab/log"
	const check = "/api/v1/instance/uuid-1"
	const nodePath = "/api/v1/node/instances/uuid-1"
	const action = `{"node":"a","action":"reset"}`
	inst := schema.Instance{UUID: "uuid-1", Name: "lab-worker", Owner: "bob", Labels: map[string]string{EnvironmentLabel: "lab-worker"}}
	usage := guestUsageList{Items: []metrics.GuestUsage{{UUID: "uuid-1", Name: "lab-worker"}}}
	node, calls := fakeFederationNode(t, map[string]http.HandlerFunc{
		"GET " + check:                     jsonReply(&inst),
		"GET " + check + "/logs/bootstrap": statusReply(200, consoleTranscript("clone", "done", 0, "hello")),
		"GET " + nodePath + "/usage":       jsonReply(&usage),
		"GET " + nodePath + "/snapshots":   jsonReply(schema.ListSnapshot{}),
		"GET " + nodePath + "/ssh":         jsonReply(sshInfo{UUID: "uuid-1", IP: "192.0.2.15", WebSSH: "private", DefaultBind: "private"}),
		"POST " + nodePath + "/action":     statusReply(200, ""),
		"DELETE " + nodePath:               statusReply(200, ""),
	})
	injectNode(t, cluster, schema.ClusterNode{Name: "a", URL: node.URL, Token: "node-secret"})
	call := func(token, method, path, body string, want int) string {
		t.Helper()
		w := serveAPI(router, bearerTokenRequest(method, path, token, body))
		if w.Code != want {
			t.Fatalf("%s %s = %d want %d: %s", method, path, w.Code, want, w.Body.String())
		}
		return w.Body.String()
	}
	expect := func(method, path string) {
		t.Helper()
		got := nextCapturedRequest(t, calls)
		if got.Method != method || got.Path != path || got.RawQuery != "" || got.Auth != "Bearer node-secret" {
			t.Fatalf("unexpected node request %s %s %s", got.Method, got.Path, got.RawQuery)
		}
		if method == "POST" && got.Body != `{"action":"reset"}` {
			t.Fatal(got.Body)
		}
	}
	call(catalog, "GET", log, "", 403)
	call(catalog, "GET", guest+"uuid-1", "", 403)
	call(owner, "GET", log, "", 400)
	call(owner, "GET", log+"?member=bogus", "", 404)
	call(owner, "GET", log+"?member=worker&node=b", "", 400)
	call(owner, "GET", guest+"uuid-1?node=b", "", 404)
	call(owner, "GET", guest+"not-ours", "", 404)
	call(owner, "GET", guest+"by-name/not-ours?node=a", "", 404)
	call(owner, "POST", guest+"uuid-1/action", `{"node":"b","action":"reset"}`, 404)
	call(owner, "POST", guest+"lab-worker/action", action, 404)
	call(owner, "POST", guest+"uuid-1/action", `{"node":"a","action":"undefine"}`, 400)
	call(owner, "PUT", guest+"uuid-1/owner?node=a", "{}", 403)
	call(owner, "GET", "/api/v1/nodes/a/proxy/api/v1/instance/uuid-1/logs/console", "", 403)
	call(other, "GET", log+"?member=worker", "", 404)
	for _, state := range []string{"creating", "failed", "ready"} {
		if err := store.Update("lab", func(rec *schema.ClusterEnvironmentRecord) { rec.State = state }); err != nil {
			t.Fatal(err)
		}
		switch state {
		case "creating":
			if body := call(owner, "GET", log+"?member=worker", "", 200); decodeLog(t, []byte(body)).Bootstrap.State != "pending" {
				t.Fatal(body)
			}
		case "failed":
			call(owner, "GET", log+"?member=worker", "", 409)
		}
		if state != "ready" {
			call(owner, "POST", guest+"uuid-1/action", action, 404)
		}
	}
	for _, suffix := range []string{"", "/usage", "/snapshots", "/ssh"} {
		call(other, "GET", guest+"uuid-1"+suffix+"?node=a", "", 404)
	}
	for _, token := range []string{other, mixed} {
		call(token, "POST", guest+"uuid-1/action", action, 404)
		call(token, "DELETE", guest+"uuid-1?node=a", "", 404)
	}
	expectNoCapturedRequest(t, calls)
	for _, path := range []string{"uuid-1", "by-name/lab-worker?node=a"} {
		call(owner, "GET", guest+path, "", 200)
		expect("GET", check)
	}
	for _, suffix := range []string{"/usage", "/snapshots", "/ssh"} {
		body := call(owner, "GET", guest+"uuid-1"+suffix+"?node=a", "", 200)
		if suffix == "/ssh" && (!strings.Contains(body, "192.0.2.15") || strings.Contains(body, "private")) {
			t.Fatal(body)
		}
		expect("GET", check)
		expect("GET", nodePath+suffix)
	}
	usage.Items[0] = metrics.GuestUsage{UUID: "other-id", Name: "uuid-1"}
	call(owner, "GET", guest+"uuid-1/usage?node=a", "", 404)
	expect("GET", check)
	expect("GET", nodePath+"/usage")
	call(owner, "GET", log+"?member=worker", "", 200)
	expect("GET", check)
	expect("GET", check+"/logs/bootstrap")
	for _, token := range []string{owner, mixedOwner} {
		call(token, "POST", guest+"uuid-1/action", action, 200)
		expect("GET", check)
		expect("POST", nodePath+"/action")
	}
	for _, field := range []*string{&inst.UUID, &inst.Name, &inst.Owner} {
		old := *field
		*field = "other"
		call(owner, "GET", log+"?member=worker", "", 404)
		expect("GET", check)
		call(owner, "POST", guest+"uuid-1/action", action, 404)
		expect("GET", check)
		*field = old
	}
	inst.Labels[EnvironmentLabel] = "unrelated"
	call(owner, "DELETE", guest+"uuid-1?node=a", "", 404)
	expect("GET", check)
	inst.Labels[EnvironmentLabel] = "lab-worker"
	if err := owners.Set("a", "uuid-1", "lab-worker", "admin", "admin"); err != nil {
		t.Fatal(err)
	}
	call(owner, "POST", guest+"uuid-1/action", action, 404)
	expectNoCapturedRequest(t, calls)
	if err := owners.Del("a", "uuid-1"); err != nil {
		t.Fatal(err)
	}
	if err := owners.Set("a", "other-id", "uuid-1", "admin", "admin"); err != nil {
		t.Fatal(err)
	}
	call(owner, "DELETE", guest+"uuid-1?node=a", "", 200)
	if _, ok := owners.Get("a", "other-id"); !ok {
		t.Fatal("removed another guest's assignment by name")
	}
	expect("GET", check)
	expect("DELETE", nodePath)
	call(owner, "GET", guest+"uuid-1", "", 404)
	remaining, _ := store.Get("lab")
	if remaining.State != "degraded" || remaining.Members[0].State != "deleted" || remaining.Members[1].State != "ready" {
		t.Fatalf("bad state: %+v", remaining)
	}
	expectNoCapturedRequest(t, calls)
}

func TestClusterEnvironmentGuestNameReuse(t *testing.T) {
	password := v1Fixture(t)
	cluster := clusterApiFixture(t)
	store, _, _, _ := clusterEnvironmentFixture(t)
	record := environmentTestRecord()
	record.State = "degraded"
	record.Members[0].State = "deleted"
	record.Members = append(record.Members, schema.ClusterEnvironmentMember{
		Name: "db", Node: "a", Owner: "bob", State: "ready", Instance: "uuid-2", InstanceName: "lab-db"})
	if err := store.Add(record); err != nil {
		t.Fatal(err)
	}
	const base = "/api/v1/node/automation/environments/lab-"
	node, calls := fakeFederationNode(t, map[string]http.HandlerFunc{
		"GET " + base + "worker": jsonReply(environmentCreationResult{
			Environment: schema.Environment{Owner: "bob", Instance: "uuid-1", InstanceName: "lab-worker"},
			SSH:         sshInfo{UUID: "replacement"},
		}),
		"GET " + base + "db": jsonReply(environmentCreationResult{
			Environment: schema.Environment{Owner: "bob", Instance: "replacement", InstanceName: "lab-db"},
		}),
	})
	injectNode(t, cluster, schema.ClusterNode{Name: "a", URL: node.URL})
	router := tokenRoleRouter(true)
	Cluster{}.Router(router)
	token := createTokenAsAdmin(t, router, password, `{"name":"owner","user":"bob","scopes":["env:rw"]}`).Token
	w := serveAPI(router, bearerTokenRequest("DELETE", "/api/v1/cluster/environments/lab", token, ""))
	if w.Code != http.StatusOK {
		t.Fatalf("delete = %d %s", w.Code, w.Body.String())
	}
	for _, member := range []string{"worker", "db"} {
		if got := nextCapturedRequest(t, calls); got.Method != "GET" || got.Path != base+member {
			t.Fatalf("unexpected node request %s %s", got.Method, got.Path)
		}
	}
	expectNoCapturedRequest(t, calls)
}
