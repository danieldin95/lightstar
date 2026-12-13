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
