package api

import (
	"testing"

	"github.com/danieldin95/lightstar/pkg/schema"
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
