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

func auditAPIFixture(t *testing.T) {
	t.Helper()
	accessFixture(t)
	oldHistory := service.SERVICE.History
	t.Cleanup(func() { service.SERVICE.History = oldHistory })
	h := &service.History{}
	base := time.Date(2026, 12, 6, 10, 0, 0, 0, time.Local)
	add := func(user, method, path, action, node, target, result string, status int, offset time.Duration) {
		h.Add(&schema.History{
			User: user, Date: base.Add(offset).Format(time.RFC3339),
			Method: method, Url: path, Action: action, Node: node,
			Target: target, Result: result, Status: status, Client: "10.0.0.1:4444",
		})
	}
	add("admin", "PUT", "/api/instance/vm-1/start", "instance.start", "", "vm-1", "success", 200, 0)
	add("alice", "POST", "/api/zone", "zone.create", "", "node-a", "success", 200, time.Minute)
	add("bob", "PUT", "/host/node-a/api/instance/vm-2/title", "instance.title", "node-a", "vm-2", "forbidden", 403, 2*time.Minute)
	add("alice", "DELETE", "/api/user/bob", "user.delete", "", "bob", "conflict", 409, 3*time.Minute)
	service.SERVICE.History = h
}

func auditGet(t *testing.T, target, user, pass string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest("GET", "https://lightstar"+target, nil)
	if user != "" {
		req.SetBasicAuth(user, pass)
	}
	w := httptest.NewRecorder()
	Audit{}.Get(w, req)
	return w
}

func decodeAudit(t *testing.T, w *httptest.ResponseRecorder) schema.ListHistory {
	t.Helper()
	var list schema.ListHistory
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode audit: %v (%s)", err, w.Body.String())
	}
	return list
}

func TestAuditAPIAccessAndPaging(t *testing.T) {
	auditAPIFixture(t)

	w := auditGet(t, "/api/audit", "bob", "bob-pw")
	if w.Code != 200 {
		t.Fatalf("guest status = %d", w.Code)
	}
	guestList := decodeAudit(t, w)
	if guestList.Metadata.Total != 1 || len(guestList.Items) != 1 || guestList.Items[0].User != "bob" {
		t.Fatalf("guest audit = %+v", guestList)
	}
	// A guest cannot widen the query to another user's records: the forced
	// user filter still returns only bob's records.
	w = auditGet(t, "/api/audit?user=alice", "bob", "bob-pw")
	guestList = decodeAudit(t, w)
	if guestList.Metadata.Total != 1 || len(guestList.Items) != 1 || guestList.Items[0].User != "bob" {
		t.Fatalf("guest user filter escaped: %+v", guestList)
	}
	if w := auditGet(t, "/api/audit", "", ""); w.Code != 401 {
		t.Fatalf("anonymous status = %d", w.Code)
	}

	w = auditGet(t, "/api/audit", "admin", "admin-pw")
	if w.Code != 200 {
		t.Fatalf("audit status = %d (%s)", w.Code, w.Body.String())
	}
	list := decodeAudit(t, w)
	if list.Metadata.Total != 4 || list.Metadata.Size != 4 || len(list.Items) != 4 {
		t.Fatalf("metadata = %+v/%d", list.Metadata, len(list.Items))
	}
	if list.Items[0].Action != "user.delete" || list.Items[3].Action != "instance.start" {
		t.Fatalf("unexpected order: %+v", list.Items)
	}

	query := url.Values{
		"user": {"alice"}, "action": {"user.delete"}, "node": {"localhost"},
		"method": {"delete"}, "statusClass": {"4"}, "q": {"conflict"},
		"limit": {"2"}, "offset": {"0"},
	}
	w = auditGet(t, "/api/audit?"+query.Encode(), "admin", "admin-pw")
	list = decodeAudit(t, w)
	if list.Metadata.Total != 1 || len(list.Items) != 1 || list.Items[0].User != "alice" {
		t.Fatalf("filtered audit = %+v", list)
	}

	query = url.Values{"limit": {"2"}, "offset": {"1"}}
	w = auditGet(t, "/api/audit?"+query.Encode(), "admin", "admin-pw")
	list = decodeAudit(t, w)
	if list.Metadata.Total != 4 || list.Metadata.Size != 2 || list.Metadata.Offset != 1 ||
		list.Items[0].Action != "instance.title" || list.Items[1].Action != "zone.create" {
		t.Fatalf("paged audit = %+v", list)
	}

	query = url.Values{"from": {"2026-12-06T10:02:00"}, "to": {"2026-12-06T10:03:00"}}
	w = auditGet(t, "/api/audit?"+query.Encode(), "admin", "admin-pw")
	list = decodeAudit(t, w)
	if list.Metadata.Total != 2 || list.Items[0].Action != "user.delete" || list.Items[1].Action != "instance.title" {
		t.Fatalf("date filtered audit = %+v", list)
	}

	if w := auditGet(t, "/api/audit?limit=abc", "admin", "admin-pw"); w.Code != 400 {
		t.Fatalf("invalid limit status = %d", w.Code)
	}
	if w := auditGet(t, "/api/audit?from=not-a-time", "admin", "admin-pw"); w.Code != 400 {
		t.Fatalf("invalid date status = %d", w.Code)
	}
}

func TestAuditAPIMetaAndExport(t *testing.T) {
	auditAPIFixture(t)

	req := httptest.NewRequest("GET", "https://lightstar/api/audit/meta", nil)
	req.SetBasicAuth("admin", "admin-pw")
	w := httptest.NewRecorder()
	Audit{}.Meta(w, req)
	if w.Code != 200 {
		t.Fatalf("meta status = %d", w.Code)
	}
	var meta struct {
		Users   []string `json:"users"`
		Actions []string `json:"actions"`
		Nodes   []string `json:"nodes"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &meta); err != nil {
		t.Fatal(err)
	}
	if len(meta.Users) != 3 || meta.Nodes[0] != "localhost" || len(meta.Actions) != 4 {
		t.Fatalf("meta = %+v", meta)
	}

	req = httptest.NewRequest("GET", "https://lightstar/api/audit/export?user=alice", nil)
	req.SetBasicAuth("admin", "admin-pw")
	w = httptest.NewRecorder()
	Audit{}.Export(w, req)
	if w.Code != 200 {
		t.Fatalf("export status = %d", w.Code)
	}
	if !strings.HasPrefix(w.Header().Get("Content-Type"), "text/csv") {
		t.Fatalf("export content type = %q", w.Header().Get("Content-Type"))
	}
	body := w.Body.String()
	if !strings.Contains(body, "Date,User,Action,Node,Method,URL,Target,Status,Result,Client") {
		t.Fatalf("missing header: %s", body)
	}
	if strings.Count(body, "\n") != 3 { // header + two alice records
		t.Fatalf("unexpected CSV rows:\n%s", body)
	}
	if !strings.Contains(body, "user.delete") || strings.Contains(body, "instance.start") {
		t.Fatalf("filtered CSV mismatch:\n%s", body)
	}

	req = httptest.NewRequest("GET", "https://lightstar/api/audit/export", nil)
	req.SetBasicAuth("bob", "bob-pw")
	w = httptest.NewRecorder()
	Audit{}.Export(w, req)
	if w.Code != 403 {
		t.Fatalf("guest export status = %d", w.Code)
	}
	if got := csvSafe("=cmd|' /C calc'!A0"); !strings.HasPrefix(got, "'") {
		t.Fatalf("formula not escaped: %q", got)
	}
}
