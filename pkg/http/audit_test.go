package http

import (
	"strings"
	"testing"
)

func TestAuditRequest(t *testing.T) {
	cases := []struct {
		method, path         string
		node, action, target string
	}{
		{"POST", "/api/zone", "", "zone.create", ""},
		{"PUT", "/api/zone/node-a", "", "zone.update", "node-a"},
		{"DELETE", "/api/zone/node-a", "", "zone.delete", "node-a"},
		{"POST", "/api/user", "", "user.create", ""},
		{"PUT", "/api/user/alice", "", "user.update", "alice"},
		{"PUT", "/api/user/alice/password", "", "user.password", "alice"},
		{"DELETE", "/api/user/alice", "", "user.delete", "alice"},
		{"POST", "/api/instance", "", "instance.create", ""},
		{"DELETE", "/api/instance/uuid-1", "", "instance.delete", "uuid-1"},
		{"PUT", "/api/instance/uuid-1/start", "", "instance.start", "uuid-1"},
		{"POST", "/api/instance/uuid-1/disk", "", "instance.disk.create", "uuid-1"},
		{"DELETE", "/api/instance/uuid-1/disk/vda", "", "instance.disk.delete", "uuid-1"},
		{"PUT", "/api/datastore/store-1/remove", "", "datastore.remove", "store-1"},
		{"PUT", "/host/node-a/api/instance/uuid-2/shutdown", "node-a", "instance.shutdown", "uuid-2"},
		{"POST", "/host/node-a/api/zone", "node-a", "zone.create", ""},
		{"GET", "/api/instance", "", "instance.get", ""},
		{"GET", "/ext/ws/graphics", "", "", ""},
	}
	for _, c := range cases {
		node, action, target := auditRequest(c.method, c.path)
		if node != c.node || action != c.action || target != c.target {
			t.Fatalf("auditRequest(%s %s) = (%q,%q,%q), want (%q,%q,%q)",
				c.method, c.path, node, action, target, c.node, c.action, c.target)
		}
	}
}

func TestAuditResultBounds(t *testing.T) {
	if got := auditResult("  success \n"); got != "success" {
		t.Fatalf("auditResult trimmed = %q", got)
	}
	long := strings.Repeat("x", 600)
	got := auditResult(long)
	if len(got) > 520 || !strings.HasSuffix(got, "…") {
		t.Fatalf("long result not bounded: len=%d", len(got))
	}
}
