package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
)

func TestClusterOwnerVisibility(t *testing.T) {
	items := []schema.ClusterInstance{
		{Node: "node-a", Instance: schema.Instance{Name: "app", Owner: "bob"}},
		{Node: "node-a", Instance: schema.Instance{Name: "db", Owner: "alice"}},
		{Node: "node-b", Instance: schema.Instance{Name: "orphan"}},
	}
	admin := schema.User{Name: "admin", Type: "admin"}
	guest := schema.User{Name: "bob", Type: "guest"}
	token := schema.User{Name: "bob", Type: "guest", Token: "ci"}

	if got := filterClusterOwnedGuests(items, admin); len(got) != 3 {
		t.Fatalf("admin sees %d guests, want 3", len(got))
	}
	if got := filterClusterOwnedGuests(items, token); len(got) != 3 {
		t.Fatalf("token sees %d guests, want 3", len(got))
	}
	got := filterClusterOwnedGuests(items, guest)
	if len(got) != 1 || got[0].Name != "app" {
		t.Fatalf("guest sees %+v, want only app", got)
	}
	if clusterOwnerVisible(guest, "") {
		t.Fatal("an ownerless guest must not be visible to a guest account")
	}
	if !clusterOwnerVisible(admin, "") || !clusterOwnerVisible(token, "") {
		t.Fatal("admin/token should see ownerless guests")
	}
}

func TestOwnerEmptyNormalizesToAdmin(t *testing.T) {
	admin := schema.User{Name: "admin", Type: "admin"}
	guest := schema.User{Name: "bob", Type: "guest"}
	scopedGuest := schema.User{Name: "bob", Type: "guest", Token: "ci", Scopes: []string{service.ScopeClusterR}}
	if got := normalizeResourceOwner(""); got != schema.DefaultOwner {
		t.Fatalf("empty owner normalized to %q", got)
	}
	if schema.DefaultOwner != "admin" {
		t.Fatalf("default owner = %q", schema.DefaultOwner)
	}
	if !clusterOwnerVisible(admin, "") || clusterOwnerVisible(guest, "") || clusterOwnerVisible(scopedGuest, "") {
		t.Fatal("ownerless resources must be visible only to administrators and admin-owned identities")
	}
	if !clusterResourceVisible(admin, "") || clusterResourceVisible(guest, "") || clusterResourceVisible(scopedGuest, "") {
		t.Fatal("cluster visibility must treat an empty owner as admin")
	}
	if !clusterResourceVisibleWithPublic(guest, "", true) {
		t.Fatal("public ownerless resources must stay readable")
	}
	if !catalogOwnerVisible(admin, "") || catalogOwnerVisible(guest, "") || catalogOwnerVisible(scopedGuest, "") {
		t.Fatal("catalog visibility must treat an empty owner as admin")
	}
	if !catalogOwnerWritable(admin, "") || catalogOwnerWritable(guest, "") {
		t.Fatal("only administrators may write ownerless catalog records")
	}
}

func TestClusterApplyOwnerFallsBackToNodeMetadata(t *testing.T) {
	owners := clusterOwnersFixture(t)
	inst := schema.Instance{UUID: "uuid-env", Name: "tt", Owner: "bob"}
	applyClusterOwner("node-a", &inst)
	if inst.Owner != "bob" {
		t.Fatalf("node owner fallback = %q, want bob", inst.Owner)
	}
	empty := schema.Instance{UUID: "uuid-empty"}
	applyClusterOwner("node-a", &empty)
	if empty.Owner != schema.DefaultOwner {
		t.Fatalf("empty node owner normalized to %q", empty.Owner)
	}
	if err := owners.SetResourceVisibility(clusterResourceInstance, "node-a", "uuid-env", "tt", "admin", true, "test"); err != nil {
		t.Fatal(err)
	}
	inst.Owner, inst.Public = "bob", false
	applyClusterOwner("node-a", &inst)
	if inst.Owner != "admin" || !inst.Public {
		t.Fatalf("ledger override = %+v", inst)
	}
}

func TestEnvironmentListMatchesLegacyEmptyOwnerAsAdmin(t *testing.T) {
	old := service.SERVICE.Environments
	service.SERVICE.Environments = &service.Environments{Items: map[string]*schema.Environment{
		"legacy": {Name: "legacy"},
		"bob":    {Name: "bob-env", Owner: "bob"},
	}}
	t.Cleanup(func() { service.SERVICE.Environments = old })

	admin := service.SERVICE.Environments.List("admin")
	if len(admin) != 1 || admin[0].Name != "legacy" || admin[0].Owner != schema.DefaultOwner {
		t.Fatalf("admin owner filter = %+v", admin)
	}
	bob := service.SERVICE.Environments.List("bob")
	if len(bob) != 1 || bob[0].Name != "bob-env" {
		t.Fatalf("bob owner filter = %+v", bob)
	}
}

// clusterOwnersFixture installs a temporary manager-local ownership ledger.
func clusterOwnersFixture(t *testing.T) *service.ClusterOwners {
	t.Helper()
	old := service.SERVICE.ClusterOwners
	owners := &service.ClusterOwners{}
	service.SERVICE.ClusterOwners = owners
	file := t.TempDir() + "/owners.json"
	if err := owners.Load(file); err != nil {
		t.Fatalf("load owners: %v", err)
	}
	t.Cleanup(func() { service.SERVICE.ClusterOwners = old })
	return owners
}

func TestClusterOwnersStore(t *testing.T) {
	owners := clusterOwnersFixture(t)
	if err := owners.Set("node-a", "uuid-1", "app", "bob", "admin"); err != nil {
		t.Fatal(err)
	}
	record, ok := owners.Get("node-a", "uuid-1")
	if !ok || record.Owner != "bob" || record.Node != "node-a" || record.Name != "app" {
		t.Fatalf("record = %+v, ok=%v", record, ok)
	}

	// The ledger survives a reload (manager restart).
	if err := owners.Save(); err != nil {
		t.Fatal(err)
	}
	reloaded := &service.ClusterOwners{}
	if err := reloaded.Load(owners.File); err != nil {
		t.Fatal(err)
	}
	if record, ok := reloaded.Get("node-a", "uuid-1"); !ok || record.Owner != "bob" {
		t.Fatalf("reloaded record = %+v, ok=%v", record, ok)
	}

	// An empty owner clears the assignment, by uuid or by guest name.
	if err := owners.Set("node-a", "uuid-1", "app", "", "admin"); err != nil {
		t.Fatal(err)
	}
	if _, ok := owners.Get("node-a", "uuid-1"); ok {
		t.Fatal("cleared owner is still present")
	}
	if err := owners.Set("node-a", "uuid-2", "db", "alice", "admin"); err != nil {
		t.Fatal(err)
	}
	if err := owners.Del("node-a", "db"); err != nil {
		t.Fatal(err)
	}
	if _, ok := owners.Get("node-a", "uuid-2"); ok {
		t.Fatal("deleted owner is still present")
	}
}

// TestClusterSetInstanceOwnerUsesManagerLedger proves the owner feature never
// depends on the node: PolarStar reads the guest to confirm it exists, then
// records the assignment in its own ledger and merges it into its views.
func TestClusterSetInstanceOwnerUsesManagerLedger(t *testing.T) {
	password := v1Fixture(t)
	cluster := clusterApiFixture(t)
	owners := clusterOwnersFixture(t)
	oldLocal := localNodeEnabled
	localNodeEnabled = false
	t.Cleanup(func() { localNodeEnabled = oldLocal })
	router := federationRouter()

	instance := schema.Instance{Name: "app", UUID: "uuid-app", State: "running"}
	server, captured := fakeFederationNode(t, map[string]http.HandlerFunc{
		"GET /api/v1/node/instances": func(w http.ResponseWriter, r *http.Request) {
			writeTestJSON(t, w, schema.ListInstance{Items: []schema.Instance{instance}})
		},
		"GET /api/v1/node/instances/uuid-app": func(w http.ResponseWriter, r *http.Request) {
			writeTestJSON(t, w, instance)
		},
	})
	injectNode(t, cluster, schema.ClusterNode{
		Name: "node-a", URL: server.URL, Token: "lst_owner_test",
		Status: schema.NodeStatus{State: schema.NodeStateReady},
	})

	w := serveAPI(router, basicRequest(http.MethodPut,
		"http://lightstar/api/v1/cluster/instances/uuid-app/owner?node=node-a",
		"admin", password, `{"owner":"bob"}`))
	if w.Code != http.StatusOK {
		t.Fatalf("set owner = %d %s", w.Code, w.Body.String())
	}
	var updated schema.ClusterInstance
	if err := json.Unmarshal(w.Body.Bytes(), &updated); err != nil {
		t.Fatal(err)
	}
	if updated.Owner != "bob" {
		t.Fatalf("response owner = %q", updated.Owner)
	}

	// Only the existence read reached the node: ownership stays manager-local.
	if request := nextCapturedRequest(t, captured); request.Method != http.MethodGet {
		t.Fatalf("node received %s %s, want only a GET", request.Method, request.Path)
	}
	expectNoCapturedRequest(t, captured)
	record, ok := owners.Get("node-a", "uuid-app")
	if !ok || record.Owner != "bob" || record.UpdatedBy != "admin" {
		t.Fatalf("ledger record = %+v, ok=%v", record, ok)
	}

	// Administrators see the assignment on the aggregated guest list.
	w = serveAPI(router, basicRequest(http.MethodGet,
		"http://lightstar/api/v1/cluster/instances", "admin", password, ""))
	if w.Code != http.StatusOK {
		t.Fatalf("admin list = %d %s", w.Code, w.Body.String())
	}
	var adminList schema.ListClusterInstance
	if err := json.Unmarshal(w.Body.Bytes(), &adminList); err != nil {
		t.Fatal(err)
	}
	if len(adminList.Items) != 1 || adminList.Items[0].Owner != "bob" {
		t.Fatalf("admin list = %+v", adminList.Items)
	}

	// A guest sees only the guest assigned to it.
	w = serveAPI(router, basicRequest(http.MethodGet,
		"http://lightstar/api/v1/cluster/instances", "bob", "bob-secret", ""))
	if w.Code != http.StatusOK {
		t.Fatalf("guest list = %d %s", w.Code, w.Body.String())
	}
	var guestList schema.ListClusterInstance
	if err := json.Unmarshal(w.Body.Bytes(), &guestList); err != nil {
		t.Fatal(err)
	}
	if len(guestList.Items) != 1 || guestList.Items[0].Name != "app" || guestList.Items[0].Owner != "bob" {
		t.Fatalf("guest list = %+v", guestList.Items)
	}

	// Unknown owners are rejected against the manager's own user directory.
	w = serveAPI(router, basicRequest(http.MethodPut,
		"http://lightstar/api/v1/cluster/instances/uuid-app/owner?node=node-a",
		"admin", password, `{"owner":"nobody"}`))
	if w.Code != http.StatusUnprocessableEntity || decodeError(t, w.Body.String()).Error.Code != "unknown_owner" {
		t.Fatalf("unknown owner = %d %s", w.Code, w.Body.String())
	}

	// An empty owner clears the assignment.
	w = serveAPI(router, basicRequest(http.MethodPut,
		"http://lightstar/api/v1/cluster/instances/uuid-app/owner?node=node-a",
		"admin", password, `{"owner":""}`))
	if w.Code != http.StatusOK {
		t.Fatalf("clear owner = %d %s", w.Code, w.Body.String())
	}
	if _, ok := owners.Get("node-a", "uuid-app"); ok {
		t.Fatal("owner was not cleared")
	}
}
