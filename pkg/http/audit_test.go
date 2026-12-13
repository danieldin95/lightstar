package http

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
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
		// Manager proxy writes are audited against the node, not the
		// proxied node resource: the node keeps its own detailed record.
		{"POST", "/api/v1/nodes/node-a/proxy/api/v1/instance", "node.proxy.create", "node-a"},
		{"PUT", "/api/v1/nodes/node-a/proxy/api/v1/instance/uuid-1/start", "node.proxy.update", "node-a"},
		{"DELETE", "/api/nodes/node-a/proxy/api/v1/instance/uuid-1", "node.proxy.delete", "node-a"},
	}
	for _, c := range cases {
		action, target := auditRequest(c.method, c.path)
		if action != c.action || target != c.target {
			t.Fatalf("auditRequest(%s %s) = (%q,%q), want (%q,%q)",
				c.method, c.path, action, target, c.action, c.target)
		}
	}
}

func TestAuditNodePath(t *testing.T) {
	cases := []struct {
		path, node string
	}{
		{"/api/v1/nodes/node-a/proxy/api/v1/instance", "node-a"},
		{"/api/v1/nodes/node-a", "node-a"},
		{"/api/nodes/node-b/proxy/api/v1/instance/uuid-1", "node-b"},
		{"/api/v1/nodes", ""},
		{"/api/v1/nodes/", ""},
		{"/api/v1/instance/uuid-1", ""},
		{"/api/user/alice", ""},
		{"/ext/ws/graphics", ""},
		{"", ""},
	}
	for _, c := range cases {
		if got := auditNodePath(c.path); got != c.node {
			t.Fatalf("auditNodePath(%q) = %q, want %q", c.path, got, c.node)
		}
	}
}

// wsAuditRequest builds a request shaped like the manager's proxy endpoints.
func wsAuditRequest(path, remote, requestID string) *http.Request {
	r := httptest.NewRequest("GET", path, nil)
	r.RemoteAddr = remote
	if requestID != "" {
		r.Header.Set(auditRequestIDHeader, requestID)
	}
	return r
}

func TestAuditWSRecord(t *testing.T) {
	cases := []struct {
		name       string
		req        *http.Request
		user       schema.User
		auth       bool
		action     string
		node       string
		target     string
		result     string
		status     int
		wantUser   string
		wantReqID  string
		wantMethod string
	}{
		{
			name:      "console opened by admin",
			req:       wsAuditRequest("/api/v1/nodes/node-a/proxy/ext/ws/graphics", "10.0.0.5:1234", "req-1"),
			user:      schema.User{Name: "alice", Type: "admin"},
			auth:      true,
			action:    "cluster.console",
			node:      "node-a",
			target:    "/ext/ws/graphics",
			result:    "opened",
			status:    http.StatusSwitchingProtocols,
			wantUser:  "alice",
			wantReqID: "req-1",
		},
		{
			name:      "ssh opened by token identity",
			req:       wsAuditRequest("/api/v1/nodes/node-b/proxy/ext/ws/proxy/root%4010.0.0.9", "10.0.0.6:2222", "req-2"),
			user:      schema.User{Name: "ci", Token: "deployer", Password: "must-not-leak"},
			auth:      true,
			action:    "cluster.ssh",
			node:      "node-b",
			target:    "root@10.0.0.9",
			result:    "opened",
			status:    http.StatusSwitchingProtocols,
			wantUser:  "token:deployer",
			wantReqID: "req-2",
		},
		{
			name:      "denied anonymous",
			req:       wsAuditRequest("/api/v1/nodes/node-a/proxy/ext/ws/graphics", "10.0.0.7:3333", ""),
			auth:      false,
			action:    "cluster.console",
			node:      "node-a",
			target:    "/ext/ws/graphics",
			result:    "denied",
			status:    http.StatusUnauthorized,
			wantUser:  "anonymous",
			wantReqID: "generated",
		},
		{
			name:      "dial error",
			req:       wsAuditRequest("/api/v1/nodes/node-c/proxy/ext/ws/proxy/root%4010.0.0.9", "10.0.0.8:4444", "req-3"),
			user:      schema.User{Name: "alice", Type: "admin"},
			auth:      true,
			action:    "cluster.ssh",
			node:      "node-c",
			target:    "root@10.0.0.9",
			result:    "dial: connection refused",
			status:    http.StatusBadGateway,
			wantUser:  "alice",
			wantReqID: "req-3",
		},
	}
	for _, c := range cases {
		rec := auditWSRecord(c.req, c.user, c.auth, c.action, c.node, c.target, c.result, c.status)
		if rec == nil {
			t.Fatalf("%s: nil record", c.name)
		}
		if rec.User != c.wantUser {
			t.Fatalf("%s: user = %q, want %q", c.name, rec.User, c.wantUser)
		}
		if rec.Action != c.action || rec.Node != c.node || rec.Target != c.target {
			t.Fatalf("%s: action/node/target = %q/%q/%q", c.name, rec.Action, rec.Node, rec.Target)
		}
		if rec.Result != c.result || rec.Status != c.status {
			t.Fatalf("%s: result/status = %q/%d", c.name, rec.Result, c.status)
		}
		if rec.Method != "WS" {
			t.Fatalf("%s: method = %q, want WS", c.name, rec.Method)
		}
		if rec.Url != c.req.URL.Path || rec.Client != c.req.RemoteAddr {
			t.Fatalf("%s: url/client = %q/%q", c.name, rec.Url, rec.Client)
		}
		if _, err := time.Parse(time.RFC3339, rec.Date); err != nil {
			t.Fatalf("%s: date %q: %v", c.name, rec.Date, err)
		}
		if c.wantReqID == "generated" {
			if len(rec.RequestId) != 36 || strings.Count(rec.RequestId, "-") != 4 {
				t.Fatalf("%s: generated request id = %q", c.name, rec.RequestId)
			}
		} else if rec.RequestId != c.wantReqID {
			t.Fatalf("%s: request id = %q, want %q", c.name, rec.RequestId, c.wantReqID)
		}
		// Credentials must never reach the audit trail.
		for _, secret := range []string{c.user.Password, c.req.Header.Get("Authorization")} {
			if secret != "" && strings.Contains(rec.User+rec.Result+rec.Target, secret) {
				t.Fatalf("%s: secret leaked into audit record", c.name)
			}
		}
	}
}

func TestHistoryNodeRequestID(t *testing.T) {
	old := service.SERVICE.History
	service.SERVICE.History = &service.History{}
	t.Cleanup(func() { service.SERVICE.History = old })

	srv := &Server{}
	admin := schema.User{Name: "admin", Type: "admin"}

	// Explicit request id plus node from the proxy path.
	proxy := httptest.NewRequest(http.MethodPost, "/api/v1/nodes/node-a/proxy/api/v1/instance", nil)
	proxy.Header.Set(auditRequestIDHeader, "  req-42  ")
	srv.History(admin, proxy, http.StatusOK, `{"message":"success"}`)

	// No header: a request id is generated; node comes from the query string.
	query := httptest.NewRequest(http.MethodPut, "/api/v1/instance/uuid-1?node=node-b", nil)
	srv.History(admin, query, http.StatusOK, "")

	// A plain local path carries neither node nor an incoming request id.
	local := httptest.NewRequest(http.MethodDelete, "/api/instance/uuid-2", nil)
	srv.History(admin, local, http.StatusOK, "")

	// PATCH is an API write too: the manager edits its node registry with it.
	edit := httptest.NewRequest(http.MethodPatch, "/api/v1/nodes/node-c", nil)
	srv.History(admin, edit, http.StatusOK, `{"message":"updated"}`)

	records, total := service.SERVICE.History.Query(service.HistoryFilter{Limit: -1})
	if total != 4 {
		t.Fatalf("history records = %d, want 4", total)
	}
	byURL := make(map[string]schema.History, len(records))
	for _, rec := range records {
		byURL[rec.Url] = rec
	}
	if rec := byURL["/api/v1/nodes/node-c"]; rec.Method != "PATCH" || rec.Action != "nodes.update" ||
		rec.Node != "node-c" || rec.Target != "node-c" || rec.Result != "updated" {
		t.Fatalf("patch record = method %q action %q node %q target %q result %q",
			rec.Method, rec.Action, rec.Node, rec.Target, rec.Result)
	}
	if rec := byURL["/api/v1/nodes/node-a/proxy/api/v1/instance"]; rec.Node != "node-a" ||
		rec.RequestId != "req-42" || rec.Action != "node.proxy.create" || rec.Target != "node-a" {
		t.Fatalf("proxy record = node %q requestId %q action %q target %q",
			rec.Node, rec.RequestId, rec.Action, rec.Target)
	}
	queryRec := byURL["/api/v1/instance/uuid-1"]
	if queryRec.Node != "node-b" {
		t.Fatalf("query node = %q, want node-b", queryRec.Node)
	}
	if len(queryRec.RequestId) != 36 {
		t.Fatalf("generated request id = %q", queryRec.RequestId)
	}
	localRec := byURL["/api/instance/uuid-2"]
	if localRec.Node != "" || localRec.RequestId == "" {
		t.Fatalf("local record = node %q requestId %q", localRec.Node, localRec.RequestId)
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
