package api

import (
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
)

// auditManagerFixture installs the manager audit trail: writes made on the
// PolarStar listener plus node-attributed proxy writes, which carry Node and
// RequestId so the dashboard can correlate them with the node's own trail.
func auditManagerFixture(t *testing.T) {
	t.Helper()
	accessFixture(t)
	oldHistory := service.SERVICE.History
	t.Cleanup(func() { service.SERVICE.History = oldHistory })
	h := &service.History{}
	base := time.Date(2026, 12, 12, 9, 0, 0, 0, time.Local)
	add := func(user, path, action, target, node, requestID, result string, status int, offset time.Duration) {
		h.Add(&schema.History{
			User: user, Date: base.Add(offset).Format(time.RFC3339),
			Method: "POST", Url: path, Action: action,
			Target: target, Node: node, RequestId: requestID,
			Result: result, Status: status, Client: "10.0.0.1:4444",
		})
	}
	add("admin", "/api/user", "user.create", "carol", "", "req-1", "success", 200, 0)
	add("admin", "/api/v1/nodes/node-a/proxy/api/instance/vm-1/start", "node.proxy.PUT", "node-a", "node-a", "req-2", "success", 200, time.Minute)
	add("token:cluster-rw", "/api/v1/nodes/node-b/proxy/api/instance/vm-2/stop", "node.proxy.DELETE", "node-b", "node-b", "req-3", "success", 200, 2*time.Minute)
	add("admin", "/api/user", "user.create", "=cmd|' /C calc'!A0", "", "req-4", "=cmd", 400, 3*time.Minute)
	service.SERVICE.History = h
}

// auditManagerDo calls one manager audit handler. The handlers are invoked
// directly so the test stays independent of the server middleware; the route
// registration itself is covered by pkg/http/cluster_server_test.go.
func auditManagerDo(t *testing.T, target, user, pass string, meta, export bool) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest("GET", "https://lightstar"+target, nil)
	if user != "" {
		req.SetBasicAuth(user, pass)
	}
	w := httptest.NewRecorder()
	manager := Audit{Manager: true}
	switch {
	case meta:
		manager.Meta(w, req)
	case export:
		manager.Export(w, req)
	default:
		manager.Get(w, req)
	}
	return w
}

func decodeAuditError(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	var body struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode audit error: %v (%s)", err, w.Body.String())
	}
	return body.Error.Code
}

func TestManagerAuditList(t *testing.T) {
	auditManagerFixture(t)

	w := auditManagerDo(t, "/api/audit", "admin", "admin-pw", false, false)
	if w.Code != 200 {
		t.Fatalf("manager audit status = %d (%s)", w.Code, w.Body.String())
	}
	if got := w.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("manager audit Cache-Control = %q", got)
	}
	list := decodeAudit(t, w)
	if list.Metadata.Total != 4 || list.Metadata.Size != 4 || len(list.Items) != 4 {
		t.Fatalf("metadata = %+v/%d", list.Metadata, len(list.Items))
	}
	// Newest first: the formula-injection record, then node-b, node-a, /api/user.
	if list.Items[1].Node != "node-b" || list.Items[1].RequestId != "req-3" ||
		list.Items[2].Node != "node-a" || list.Items[2].RequestId != "req-2" {
		t.Fatalf("node/requestId not returned: %+v", list.Items)
	}
	if list.Items[3].Node != "" || list.Items[3].RequestId != "req-1" {
		t.Fatalf("manager record without node = %+v", list.Items[3])
	}

	w = auditManagerDo(t, "/api/audit?node=node-a", "admin", "admin-pw", false, false)
	list = decodeAudit(t, w)
	if list.Metadata.Total != 1 || len(list.Items) != 1 ||
		list.Items[0].Node != "node-a" || list.Items[0].RequestId != "req-2" {
		t.Fatalf("node filtered audit = %+v", list)
	}
	if w := auditManagerDo(t, "/api/audit?node=missing", "admin", "admin-pw", false, false); decodeAudit(t, w).Metadata.Total != 0 {
		t.Fatalf("unknown node filter returned records")
	}
	// q matches the node attribution, the request id and the URL.
	for _, query := range []string{"q=node-b", "q=req-2", "q=vm-2"} {
		w = auditManagerDo(t, "/api/audit?"+query, "admin", "admin-pw", false, false)
		list = decodeAudit(t, w)
		if list.Metadata.Total != 1 {
			t.Fatalf("%s total = %d", query, list.Metadata.Total)
		}
	}

	// Invalid filters keep returning 400, now in the manager error envelope.
	for _, query := range []string{"limit=abc", "limit=0", "offset=-1", "statusClass=9", "from=not-a-time"} {
		w = auditManagerDo(t, "/api/audit?"+query, "admin", "admin-pw", false, false)
		if w.Code != 400 {
			t.Fatalf("%s status = %d", query, w.Code)
		}
		if code := decodeAuditError(t, w); code != "invalid_filter" {
			t.Fatalf("%s error code = %q", query, code)
		}
	}

	// Paging still applies: limit=2 offset=1.
	query := url.Values{"limit": {"2"}, "offset": {"1"}}
	w = auditManagerDo(t, "/api/audit?"+query.Encode(), "admin", "admin-pw", false, false)
	list = decodeAudit(t, w)
	if list.Metadata.Total != 4 || list.Metadata.Size != 2 || list.Metadata.Offset != 1 {
		t.Fatalf("paged manager audit = %+v", list)
	}
}

func TestManagerAuditAccess(t *testing.T) {
	auditManagerFixture(t)

	cases := []struct {
		name    string
		user    string
		pass    string
		status  int
		errCode string
		meta    bool
		export  bool
	}{
		{"list anonymous", "", "", 401, "unauthorized", false, false},
		{"meta anonymous", "", "", 401, "unauthorized", true, false},
		{"export anonymous", "", "", 401, "unauthorized", false, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			target := "/api/audit"
			if c.meta {
				target = "/api/audit/meta"
			} else if c.export {
				target = "/api/audit/export"
			}
			w := auditManagerDo(t, target, c.user, c.pass, c.meta, c.export)
			if w.Code != c.status {
				t.Fatalf("status = %d, want %d (%s)", w.Code, c.status, w.Body.String())
			}
			if got := decodeAuditError(t, w); got != c.errCode {
				t.Fatalf("error code = %q, want %q", got, c.errCode)
			}
			if got := w.Header().Get("Cache-Control"); got != "no-store" {
				t.Fatalf("Cache-Control = %q, want no-store", got)
			}
		})
	}
}

// A manager guest password session reads, filters, facets and exports only its
// own audit records; an explicit ?user=other is overwritten with its username.
func TestManagerAuditGuestScope(t *testing.T) {
	auditManagerFixture(t)
	service.SERVICE.History.Add(&schema.History{
		User: "bob", Date: "2026-12-12T09:10:00+08:00", Method: "POST",
		Url: "/api/v1/cluster/instances/g-1/action", Action: "instance.action",
		Target: "db-1", Node: "node-b", RequestId: "req-bob-1",
		Result: "success", Status: 200, Client: "10.0.0.2:5555",
	})
	service.SERVICE.History.Add(&schema.History{
		User: "bob", Date: "2026-12-12T09:11:00+08:00", Method: "DELETE",
		Url: "/api/v1/cluster/instances/g-2", Action: "instance.delete",
		Target: "web-1", Node: "node-b", RequestId: "req-bob-2",
		Result: "success", Status: 200, Client: "10.0.0.2:5555",
	})

	w := auditManagerDo(t, "/api/audit?user=admin", "bob", "bob-pw", false, false)
	if w.Code != 200 {
		t.Fatalf("guest list status = %d (%s)", w.Code, w.Body.String())
	}
	list := decodeAudit(t, w)
	if list.Metadata.Total != 2 || len(list.Items) != 2 {
		t.Fatalf("guest list = %+v", list)
	}
	for _, item := range list.Items {
		if item.User != "bob" {
			t.Fatalf("guest list leaked user %q", item.User)
		}
	}

	w = auditManagerDo(t, "/api/audit/meta", "bob", "bob-pw", true, false)
	if w.Code != 200 {
		t.Fatalf("guest meta status = %d (%s)", w.Code, w.Body.String())
	}
	var meta struct {
		Users   []string `json:"users"`
		Actions []string `json:"actions"`
		Nodes   []string `json:"nodes"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &meta); err != nil {
		t.Fatal(err)
	}
	if len(meta.Users) != 1 || meta.Users[0] != "bob" ||
		len(meta.Actions) != 2 || meta.Actions[0] != "instance.action" || meta.Actions[1] != "instance.delete" ||
		len(meta.Nodes) != 1 || meta.Nodes[0] != "node-b" {
		t.Fatalf("guest meta = %+v", meta)
	}

	w = auditManagerDo(t, "/api/audit/export?user=admin", "bob", "bob-pw", false, true)
	if w.Code != 200 {
		t.Fatalf("guest export status = %d (%s)", w.Code, w.Body.String())
	}
	body := w.Body.String()
	if strings.Count(body, "\n") != 3 || strings.Contains(body, ",admin,") ||
		!strings.Contains(body, ",bob,") || !strings.Contains(body, "node-b") {
		t.Fatalf("guest CSV scope mismatch:\n%s", body)
	}
}

func TestManagerAuditMeta(t *testing.T) {
	auditManagerFixture(t)

	w := auditManagerDo(t, "/api/audit/meta", "admin", "admin-pw", true, false)
	if w.Code != 200 {
		t.Fatalf("meta status = %d (%s)", w.Code, w.Body.String())
	}
	var meta struct {
		Users   []string `json:"users"`
		Actions []string `json:"actions"`
		Nodes   []string `json:"nodes"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &meta); err != nil {
		t.Fatal(err)
	}
	if len(meta.Users) != 2 || len(meta.Actions) != 3 {
		t.Fatalf("meta = %+v", meta)
	}
	if len(meta.Nodes) != 2 || meta.Nodes[0] != "node-a" || meta.Nodes[1] != "node-b" {
		t.Fatalf("meta nodes = %v", meta.Nodes)
	}
}

func TestManagerAuditExport(t *testing.T) {
	auditManagerFixture(t)

	w := auditManagerDo(t, "/api/audit/export", "admin", "admin-pw", false, true)
	if w.Code != 200 {
		t.Fatalf("export status = %d (%s)", w.Code, w.Body.String())
	}
	body := w.Body.String()
	header := "Date,User,Action,Method,URL,Target,Node,RequestId,Status,Result,Client"
	if !strings.HasPrefix(body, header+"\n") {
		t.Fatalf("manager CSV header = %q", strings.SplitN(body, "\n", 2)[0])
	}
	if strings.Count(body, "\n") != 5 { // header + four records
		t.Fatalf("unexpected CSV rows:\n%s", body)
	}
	// Formula-injection escaping still applies to every string column.
	if !strings.Contains(body, "'=cmd|' /C calc'!A0") || !strings.Contains(body, ",400,'=cmd,") {
		t.Fatalf("formula not escaped:\n%s", body)
	}
	if !strings.Contains(body, ",node-a,req-2,") || !strings.Contains(body, ",node-b,req-3,") {
		t.Fatalf("node/requestId columns missing:\n%s", body)
	}

	w = auditManagerDo(t, "/api/audit/export?node=node-b", "admin", "admin-pw", false, true)
	body = w.Body.String()
	if strings.Count(body, "\n") != 2 || !strings.Contains(body, "node-b") || strings.Contains(body, "node-a") {
		t.Fatalf("filtered CSV mismatch:\n%s", body)
	}

	// The node listener's export keeps its historical 9 columns.
	req := httptest.NewRequest("GET", "https://lightstar/api/audit/export", nil)
	req.SetBasicAuth("admin", "admin-pw")
	nodeW := httptest.NewRecorder()
	Audit{}.Export(nodeW, req)
	if nodeW.Code != 200 {
		t.Fatalf("node export status = %d", nodeW.Code)
	}
	nodeHeader := strings.SplitN(nodeW.Body.String(), "\n", 2)[0]
	if nodeHeader != "Date,User,Action,Method,URL,Target,Status,Result,Client" {
		t.Fatalf("node CSV header changed: %q", nodeHeader)
	}
}
