package service

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/danieldin95/lightstar/pkg/schema"
)

func historyRecord(user, date, method, url, action, target, result string, status int) *schema.History {
	return &schema.History{
		User:   user,
		Date:   date,
		Method: method,
		Url:    url,
		Action: action,
		Target: target,
		Result: result,
		Status: status,
		Client: "127.0.0.1:1234",
	}
}

func historyFixture(t *testing.T) (*History, string) {
	t.Helper()
	h := &History{}
	file := filepath.Join(t.TempDir(), "history.json")
	if err := h.Load(file); err != nil {
		t.Fatalf("missing history file should be empty: %v", err)
	}
	base := time.Date(2026, 12, 6, 10, 0, 0, 0, time.Local)
	h.Add(historyRecord("admin", base.Format(time.RFC3339), "PUT", "/api/instance/vm-1/start", "instance.start", "vm-1", "success", 200))
	h.Add(historyRecord("alice", base.Add(time.Minute).Format(time.RFC3339), "POST", "/api/template", "template.create", "tpl-1", "success", 200))
	h.Add(historyRecord("bob", base.Add(2*time.Minute).Format(time.RFC3339), "PUT", "/api/instance/vm-2/title", "instance.title", "vm-2", "forbidden", 403))
	h.Add(historyRecord("alice", base.Add(3*time.Minute).Format(time.RFC3339), "DELETE", "/api/user/bob", "user.delete", "bob", "conflict", 409))
	return h, file
}

func TestHistoryQueryAndPaging(t *testing.T) {
	h, _ := historyFixture(t)
	all, total := h.Query(HistoryFilter{Limit: -1})
	if total != 4 || len(all) != 4 {
		t.Fatalf("total=%d len=%d", total, len(all))
	}
	// Newest first.
	if all[0].Action != "user.delete" || all[3].Action != "instance.start" {
		t.Fatalf("unexpected order: %s ... %s", all[0].Action, all[3].Action)
	}
	page, total := h.Query(HistoryFilter{Limit: 2, Offset: 1})
	if total != 4 || len(page) != 2 || page[0].Action != "instance.title" || page[1].Action != "template.create" {
		t.Fatalf("unexpected page: %d %+v", total, page)
	}
	page, _ = h.Query(HistoryFilter{Limit: 2, Offset: 99})
	if len(page) != 0 {
		t.Fatalf("offset beyond total returned %d records", len(page))
	}

	cases := []struct {
		name   string
		filter HistoryFilter
		want   int
	}{
		{"user", HistoryFilter{User: "alice", Limit: -1}, 2},
		{"action", HistoryFilter{Action: "instance.start", Limit: -1}, 1},
		{"method", HistoryFilter{Method: "delete", Limit: -1}, 1},
		{"status class", HistoryFilter{StatusClass: 4, Limit: -1}, 2},
		{"search", HistoryFilter{Search: "vm-2", Limit: -1}, 1},
		{"result", HistoryFilter{Result: "conflict", Limit: -1}, 1},
		{"from", HistoryFilter{From: time.Date(2026, 12, 6, 10, 2, 0, 0, time.Local), Limit: -1}, 2},
		{"to", HistoryFilter{To: time.Date(2026, 12, 6, 10, 1, 30, 0, time.Local), Limit: -1}, 2},
	}
	for _, c := range cases {
		if _, total := h.Query(c.filter); total != c.want {
			t.Fatalf("%s: total=%d want %d", c.name, total, c.want)
		}
	}
}

func TestHistoryPersistenceAndCap(t *testing.T) {
	h, file := historyFixture(t)
	if err := h.Save(); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("history file mode = %o", info.Mode().Perm())
	}
	reloaded := &History{}
	if err := reloaded.Load(file); err != nil {
		t.Fatal(err)
	}
	if _, total := reloaded.Query(HistoryFilter{Limit: -1}); total != 4 {
		t.Fatalf("reloaded total = %d", total)
	}
	// Saving an unchanged log does not rewrite the file.
	if err := reloaded.Save(); err != nil {
		t.Fatal(err)
	}
	if info2, _ := os.Stat(file); !info2.ModTime().Equal(info.ModTime()) {
		t.Fatal("clean history was rewritten")
	}

	for i := 0; i < maxHistoryEntries+5; i++ {
		reloaded.Add(historyRecord("admin", time.Now().Format(time.RFC3339), "POST", "/api/template", "template.create", "", "success", 200))
	}
	all, total := reloaded.Query(HistoryFilter{Limit: -1})
	if total != maxHistoryEntries || len(all) != maxHistoryEntries {
		t.Fatalf("cap total=%d len=%d", total, len(all))
	}
}

func TestHistoryFacets(t *testing.T) {
	h, _ := historyFixture(t)
	users, actions, nodes := h.Facets()
	if len(users) != 3 || users[0] != "admin" || users[1] != "alice" || users[2] != "bob" {
		t.Fatalf("users = %v", users)
	}
	if len(actions) != 4 {
		t.Fatalf("actions = %v", actions)
	}
	// The node fixture carries no node attribution, so the additive facet is
	// empty rather than missing.
	if len(nodes) != 0 {
		t.Fatalf("nodes = %v", nodes)
	}
}

// The manager audit view filters by the cluster node a record was attributed to
// and its request id; both participate in the free-text search as well.
func TestHistoryNodeFilterAndSearch(t *testing.T) {
	h := &History{}
	base := time.Date(2026, 12, 12, 9, 0, 0, 0, time.Local)
	add := func(node, requestID, path string, offset time.Duration) {
		h.Add(&schema.History{
			User: "admin", Date: base.Add(offset).Format(time.RFC3339),
			Method: "PUT", Url: path, Action: "node.proxy.PUT",
			Target: node, Node: node, RequestId: requestID,
			Result: "success", Status: 200, Client: "10.0.0.1:4444",
		})
	}
	add("node-a", "req-a", "/api/v1/nodes/node-a/proxy/api/instance/vm-1/start", 0)
	add("node-b", "req-b", "/api/v1/nodes/node-b/proxy/api/instance/vm-2/start", time.Minute)
	add("", "", "/api/user", 2*time.Minute)

	if _, total := h.Query(HistoryFilter{Node: "node-a", Limit: -1}); total != 1 {
		t.Fatalf("node filter total = %d", total)
	}
	if _, total := h.Query(HistoryFilter{Node: "node", Limit: -1}); total != 0 {
		t.Fatalf("node filter must match exactly, got %d", total)
	}
	if _, total := h.Query(HistoryFilter{Search: "req-b", Limit: -1}); total != 1 {
		t.Fatalf("request id search total = %d", total)
	}
	if _, total := h.Query(HistoryFilter{Search: "node-a", Limit: -1}); total != 1 {
		t.Fatalf("node search total = %d", total)
	}
	users, actions, nodes := h.Facets()
	if len(users) != 1 || len(actions) != 1 {
		t.Fatalf("facets users=%v actions=%v", users, actions)
	}
	if len(nodes) != 2 || nodes[0] != "node-a" || nodes[1] != "node-b" {
		t.Fatalf("facets nodes = %v", nodes)
	}
}
