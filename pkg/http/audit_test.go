package http

import (
	"strings"
	"testing"
)

func TestAuditRequest(t *testing.T) {
	cases := []struct {
		method, path   string
		action, target string
	}{
		{"POST", "/api/user", "user.create", ""},
		{"PUT", "/api/user/alice", "user.update", "alice"},
		{"PUT", "/api/user/alice/password", "user.password", "alice"},
		{"DELETE", "/api/user/alice", "user.delete", "alice"},
		{"POST", "/api/instance", "instance.create", ""},
		{"DELETE", "/api/instance/uuid-1", "instance.delete", "uuid-1"},
		{"PUT", "/api/instance/uuid-1/start", "instance.start", "uuid-1"},
		{"POST", "/api/instance/uuid-1/disk", "instance.disk.create", "uuid-1"},
		{"DELETE", "/api/instance/uuid-1/disk/vda", "instance.disk.delete", "uuid-1"},
		{"PUT", "/api/datastore/store-1/remove", "datastore.remove", "store-1"},
		{"GET", "/api/instance", "instance.get", ""},
		{"GET", "/ext/ws/graphics", "", ""},
	}
	for _, c := range cases {
		action, target := auditRequest(c.method, c.path)
		if action != c.action || target != c.target {
			t.Fatalf("auditRequest(%s %s) = (%q,%q), want (%q,%q)",
				c.method, c.path, action, target, c.action, c.target)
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
