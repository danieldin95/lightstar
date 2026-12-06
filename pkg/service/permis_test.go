package service

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func matcherFor(rules []Rule) *Permission {
	p := &Permission{}
	for _, rule := range rules {
		p.Guest.Add(rule)
	}
	return p
}

func hasPath(p *Permission, method, target string) bool {
	return p.Has(httptest.NewRequest(method, "http://lightstar"+target, nil))
}

func TestPermissionDenyPrecedence(t *testing.T) {
	// The deny rule is listed after the permit and uses a prefix type, which
	// the old matcher ignored.
	p := matcherFor([]Rule{
		{Path: "/api/instance", Method: "get", Type: "prefix", Action: "permit"},
		{Path: "/api/instance/secret", Method: "get", Type: "prefix", Action: "deny"},
	})
	cases := []struct {
		method string
		path   string
		want   bool
	}{
		{"GET", "/api/instance", true},
		{"GET", "/api/instance/vm-1", true},
		{"GET", "/api/instance/secret", false},
		{"GET", "/api/instance/secret/extra", false},
		{"POST", "/api/instance", false},
	}
	for _, c := range cases {
		if got := hasPath(p, c.method, c.path); got != c.want {
			t.Fatalf("%s %s = %v, want %v", c.method, c.path, got, c.want)
		}
	}

	// Deny also wins for strict path and suffix rules regardless of order.
	p = matcherFor([]Rule{
		{Path: "/api/hyper", Method: "get", Type: "path", Action: "deny"},
		{Path: "/api/hyper", Method: "get", Type: "path", Action: "permit"},
	})
	if hasPath(p, "GET", "/api/hyper") {
		t.Fatal("path deny ignored")
	}
	p = matcherFor([]Rule{
		{Path: "/password", Method: "put", Type: "suffix", Action: "permit"},
		{Path: "/password", Method: "put", Type: "suffix", Action: "deny"},
	})
	if hasPath(p, "PUT", "/api/user/alice/password") {
		t.Fatal("suffix deny ignored")
	}
}

func TestDefaultGuestPolicy(t *testing.T) {
	p := matcherFor(DefaultGuestRules())
	allowed := []struct{ method, path string }{
		{"GET", "/ui"},
		{"GET", "/ui/"},
		{"GET", "/ui/console"},
		{"GET", "/ui/lite"},
		{"GET", "/api/hyper"},
		{"GET", "/api/hyper/statics"},
		{"GET", "/api/zone"},
		{"GET", "/api/audit"},
		{"GET", "/api/me"},
		{"GET", "/api/instance"},
		{"GET", "/api/instance/stats"},
		{"GET", "/api/instance/abc"},
		{"GET", "/api/instance/abc/disk"},
		{"GET", "/api/instance/abc/snapshot/s1"},
		{"GET", "/ext/ws/graphics"},
		{"PUT", "/api/instance/abc/start"},
		{"PUT", "/api/instance/abc/title"},
		{"PUT", "/api/user/alice/password"},
		{"GET", "/host/z1/api/instance"},
		{"PUT", "/host/z1/api/instance/abc/shutdown"},
	}
	for _, c := range allowed {
		if !hasPath(p, c.method, c.path) {
			t.Fatalf("guest policy should allow %s %s", c.method, c.path)
		}
	}
	denied := []struct{ method, path string }{
		{"GET", "/api/datastore"},
		{"GET", "/api/network"},
		{"GET", "/api/user"},
		{"GET", "/api/history"},
		{"GET", "/api/audit/meta"},
		{"GET", "/api/audit/export"},
		{"POST", "/api/instance"},
		{"DELETE", "/api/instance/abc"},
		{"PUT", "/api/instance/abc/undefine"},
		{"POST", "/api/instance/abc/start"},
		{"GET", "/host/z1/api/datastore"},
		{"GET", "/api/instance/abc/../../api/user"},
	}
	for _, c := range denied {
		if hasPath(p, c.method, c.path) {
			t.Fatalf("guest policy should deny %s %s", c.method, c.path)
		}
	}
}

func TestLegacyPolicyUpgradeAndCustomPolicyPreserved(t *testing.T) {
	path := filepath.Join(t.TempDir(), "permission.json")
	encoded, err := json.Marshal(struct {
		Guest []Rule `json:"guest"`
	}{Guest: legacyGuestRules()})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, encoded, 0644); err != nil {
		t.Fatal(err)
	}
	p := &Permission{}
	if err := p.Load(path); err != nil {
		t.Fatal(err)
	}
	if !hasPath(p, "GET", "/api/hyper/statics") || !hasPath(p, "PUT", "/api/instance/a/title") {
		t.Fatal("legacy policy was not upgraded")
	}
	data, _ := os.ReadFile(path)
	var saved struct {
		Guest []Rule `json:"guest"`
	}
	if err := json.Unmarshal(data, &saved); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(saved.Guest, DefaultGuestRules()) {
		t.Fatal("upgraded policy was not persisted")
	}

	custom := []Rule{
		{Path: "/api/hyper", Method: "get", Type: "path", Action: "permit"},
		{Path: "/api/hyper/secret", Method: "get", Type: "prefix", Action: "deny"},
	}
	encoded, _ = json.Marshal(struct {
		Guest []Rule `json:"guest"`
	}{Guest: custom})
	if err := os.WriteFile(path, encoded, 0600); err != nil {
		t.Fatal(err)
	}
	p = &Permission{}
	if err := p.Load(path); err != nil {
		t.Fatal(err)
	}
	if len(p.Guest.Match) != len(custom) {
		t.Fatal("custom policy was rewritten")
	}
	if !hasPath(p, "GET", "/api/hyper") || hasPath(p, "GET", "/api/hyper/secret") {
		t.Fatal("custom policy not applied")
	}
}

func TestPreviousHistoryPolicyUpgradesToAudit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "permission.json")
	encoded, err := json.Marshal(struct {
		Guest []Rule `json:"guest"`
	}{Guest: previousGuestRules()})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, encoded, 0600); err != nil {
		t.Fatal(err)
	}
	p := &Permission{}
	if err := p.Load(path); err != nil {
		t.Fatal(err)
	}
	if !hasPath(p, "GET", "/api/audit") || hasPath(p, "GET", "/api/history") {
		t.Fatal("previous history policy was not upgraded to audit")
	}
	data, _ := os.ReadFile(path)
	var saved struct {
		Guest []Rule `json:"guest"`
	}
	if err := json.Unmarshal(data, &saved); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(saved.Guest, DefaultGuestRules()) {
		t.Fatal("upgraded audit policy was not persisted")
	}
}
