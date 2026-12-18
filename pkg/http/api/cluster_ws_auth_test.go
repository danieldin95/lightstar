package api

import (
	"net/http"
	"testing"

	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
)

// clusterWSAuthFixture installs a manager-owned guest, an ownership record and
// a fake node whose SSH bundle exposes one target.
func clusterWSAuthFixture(t *testing.T) {
	t.Helper()
	cluster := clusterApiFixture(t)
	clusterOwnersFixture(t)
	server, _ := fakeFederationNode(t, map[string]http.HandlerFunc{
		"GET /api/v1/node/instances/uuid-app/ssh": func(w http.ResponseWriter, r *http.Request) {
			writeTestJSON(t, w, sshInfo{Name: "app", UUID: "uuid-app", Host: "10.0.0.5", Port: 2222})
		},
		"GET /api/v1/node/instances/uuid-other/ssh": func(w http.ResponseWriter, r *http.Request) {
			writeTestJSON(t, w, sshInfo{Name: "other", UUID: "uuid-other", IP: "10.0.0.6", Port: 22})
		},
	})
	injectNode(t, cluster, schema.ClusterNode{
		Name: "node-a", URL: server.URL, Token: "lst_ws_auth",
		Status: schema.NodeStatus{State: schema.NodeStateReady},
	})
	if err := service.SERVICE.ClusterOwners.Set("node-a", "uuid-app", "app", "bob", "admin"); err != nil {
		t.Fatal(err)
	}
	if err := service.SERVICE.ClusterOwners.Set("node-a", "uuid-other", "other", "alice", "admin"); err != nil {
		t.Fatal(err)
	}
}

func TestClusterConsoleAllowed(t *testing.T) {
	clusterWSAuthFixture(t)
	admin := schema.User{Name: "admin", Type: "admin"}
	guest := schema.User{Name: "bob", Type: "guest"}
	token := schema.User{Name: "bob", Type: "guest", Token: "ci"}
	alice := schema.User{Name: "alice", Type: "guest"}

	cases := []struct {
		name string
		user schema.User
		node string
		id   string
		want bool
	}{
		{"admin any guest", admin, "node-a", "uuid-other", true},
		{"owner by uuid", guest, "node-a", "uuid-app", true},
		{"owner by name", guest, "node-a", "app", true},
		{"other account", guest, "node-a", "uuid-other", false},
		{"other node", guest, "node-b", "uuid-app", false},
		{"empty id", guest, "node-a", "", false},
		{"token identity", token, "node-a", "uuid-app", false},
		{"alice owns other", alice, "node-a", "uuid-other", true},
	}
	for _, c := range cases {
		if got := ClusterConsoleAllowed(c.user, c.node, c.id); got != c.want {
			t.Fatalf("%s: ClusterConsoleAllowed = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestClusterSSHAllowed(t *testing.T) {
	clusterWSAuthFixture(t)
	admin := schema.User{Name: "admin", Type: "admin"}
	guest := schema.User{Name: "bob", Type: "guest"}
	token := schema.User{Name: "bob", Type: "guest", Token: "ci"}

	cases := []struct {
		name   string
		user   schema.User
		node   string
		target string
		want   bool
	}{
		{"admin any target", admin, "node-a", "10.0.0.6:22", true},
		{"owner target", guest, "node-a", "10.0.0.5:2222", true},
		{"owner target escaped", guest, "node-a", "10.0.0.5%3A2222", true},
		{"wrong port", guest, "node-a", "10.0.0.5:22", false},
		{"other account target", guest, "node-a", "10.0.0.6:22", false},
		{"token identity", token, "node-a", "10.0.0.5:2222", false},
		{"empty target", guest, "node-a", "", false},
	}
	for _, c := range cases {
		if got := ClusterSSHAllowed(c.user, c.node, c.target); got != c.want {
			t.Fatalf("%s: ClusterSSHAllowed = %v, want %v", c.name, got, c.want)
		}
	}
}

// An environment-created guest may have no manager ledger record yet. Its
// environment membership and node automation owner still authorize the owner's
// console, SSH and diagnostics proxy reads; a later ledger assignment wins.
func TestClusterEnvironmentGuestConsoleAndDiagnosticsWithoutLedger(t *testing.T) {
	password := v1Fixture(t)
	cluster := clusterApiFixture(t)
	owners := clusterOwnersFixture(t)
	store, _, _, _ := clusterEnvironmentFixture(t)
	if err := store.Add(schema.ClusterEnvironmentRecord{
		Name: "tt", Owner: "bob", State: "ready",
		Members: []schema.ClusterEnvironmentMember{{
			Name: "tt", Node: "node-a", Instance: "uuid-env",
			InstanceName: "tt", Owner: "bob", State: "ready",
		}},
	}); err != nil {
		t.Fatal(err)
	}
	instance := schema.Instance{UUID: "uuid-env", Name: "tt", Owner: "bob",
		Labels: map[string]string{EnvironmentLabel: "tt"}}
	server, _ := fakeFederationNode(t, map[string]http.HandlerFunc{
		"GET /api/v1/node/instances/uuid-env": func(w http.ResponseWriter, r *http.Request) {
			writeTestJSON(t, w, instance)
		},
		"GET /api/v1/node/instances/uuid-env/ssh": func(w http.ResponseWriter, r *http.Request) {
			writeTestJSON(t, w, sshInfo{Name: "tt", UUID: "uuid-env", Host: "10.0.0.7", Port: 22})
		},
		"GET /api/v1/instance/uuid-env/facts": func(w http.ResponseWriter, r *http.Request) {
			writeTestJSON(t, w, map[string]interface{}{"ok": true})
		},
	})
	injectNode(t, cluster, schema.ClusterNode{
		Name: "node-a", URL: server.URL, Token: "lst_ws_env",
		Status: schema.NodeStatus{State: schema.NodeStateReady},
	})
	router := tokenRoleRouter(true)
	Cluster{}.Router(router)
	token := createTokenAsAdmin(t, router, password,
		`{"name":"bob-guest","user":"bob","scopes":["guest:rw"]}`).Token
	user := schema.User{Name: "bob", Type: "guest", Token: "bob-guest",
		Scopes: []string{service.ScopeGuestRW}}
	if !ClusterConsoleAllowed(user, "node-a", "uuid-env") {
		t.Fatal("environment guest owner must be allowed to open the console")
	}
	if !ClusterSSHAllowed(user, "node-a", "10.0.0.7:22") {
		t.Fatal("environment guest owner must be allowed to open WebSSH")
	}
	w := serveAPI(router, bearerTokenRequest("GET",
		"http://lightstar/api/v1/nodes/node-a/proxy/api/v1/instance/uuid-env/facts", token, ""))
	if w.Code != http.StatusOK {
		t.Fatalf("diagnostics proxy = %d %s", w.Code, w.Body.String())
	}

	if err := owners.SetResourceVisibility(clusterResourceInstance, "node-a", "uuid-env", "tt", "admin", false, "admin"); err != nil {
		t.Fatal(err)
	}
	if ClusterConsoleAllowed(user, "node-a", "uuid-env") || ClusterSSHAllowed(user, "node-a", "10.0.0.7:22") {
		t.Fatal("manager ledger reassignment must override the environment fallback")
	}
	w = serveAPI(router, bearerTokenRequest("GET",
		"http://lightstar/api/v1/nodes/node-a/proxy/api/v1/instance/uuid-env/facts", token, ""))
	if w.Code != http.StatusNotFound {
		t.Fatalf("reassigned diagnostics proxy = %d %s", w.Code, w.Body.String())
	}
}
