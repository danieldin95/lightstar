package service

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/danieldin95/lightstar/pkg/schema"
)

func zoneFixture(t *testing.T) (*Zone, string) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "zone.json")
	data := `{
		"node-a": {"url":"https://10.0.0.5:10010/", "username":"admin", "password":"secret"},
		"node-b": {"url":"http://10.0.0.6:10010", "username":"ops", "password":"pw2"}
	}`
	if err := os.WriteFile(file, []byte(data), 0644); err != nil {
		t.Fatal(err)
	}
	z := &Zone{}
	if err := z.Load(file); err != nil {
		t.Fatal(err)
	}
	return z, file
}

func TestZoneLoad(t *testing.T) {
	z, file := zoneFixture(t)
	if z.Get(LocalZoneName) == nil {
		t.Fatal("local node missing")
	}
	node := z.Get("node-a")
	if node == nil || node.Url != "https://10.0.0.5:10010" || node.Hostname != "10.0.0.5" || node.Schema != "https" {
		t.Fatalf("loaded zone = %+v", node)
	}
	info, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("zone file mode = %o", info.Mode().Perm())
	}

	missing := &Zone{}
	if err := missing.Load(filepath.Join(t.TempDir(), "zone.json")); err != nil {
		t.Fatalf("missing zone.json should mean no remote nodes: %v", err)
	}
	if missing.Get(LocalZoneName) == nil {
		t.Fatal("local node missing after loading an empty config")
	}
}

func TestZoneSetUpdateDelete(t *testing.T) {
	z, file := zoneFixture(t)

	candidate := &schema.Host{Name: "node-c", Url: "https://10.0.0.7:10010/", Username: "admin", Password: "pw3"}
	if err := z.Set(candidate); err != nil {
		t.Fatal(err)
	}
	node := z.Get("node-c")
	if node.Url != "https://10.0.0.7:10010" || node.Hostname != "10.0.0.7" {
		t.Fatalf("created zone = %+v", node)
	}
	if err := z.Set(&schema.Host{Name: "node-c", Url: "https://10.0.0.8:10010", Username: "admin", Password: "x"}); err == nil {
		t.Fatal("duplicate zone accepted")
	}

	invalid := []*schema.Host{
		{Name: LocalZoneName, Url: "https://10.0.0.9:10010", Username: "admin", Password: "x"},
		{Name: "bad name", Url: "https://10.0.0.9:10010", Username: "admin", Password: "x"},
		{Name: "node-d", Url: "10.0.0.9:10010", Username: "admin", Password: "x"},
		{Name: "node-d", Url: "ftp://10.0.0.9:10010", Username: "admin", Password: "x"},
		{Name: "node-d", Url: "https://10.0.0.9:10010", Username: "", Password: "x"},
		{Name: "node-d", Url: "https://10.0.0.9:10010", Username: "admin", Password: ""},
	}
	for _, h := range invalid {
		if err := z.Set(h); err == nil {
			t.Fatalf("invalid zone accepted: %+v", h)
		}
	}

	// An empty password keeps the stored credential.
	update := &schema.Host{Url: "https://10.0.0.7:10011", Username: "ops"}
	if err := z.Update("node-c", update); err != nil {
		t.Fatal(err)
	}
	node = z.Get("node-c")
	if node.Url != "https://10.0.0.7:10011" || node.Username != "ops" || node.Password != "pw3" || node.Port != "10011" {
		t.Fatalf("updated zone = %+v", node)
	}
	if err := z.Update(LocalZoneName, update); err == nil {
		t.Fatal("local node was updated")
	}
	if err := z.Update("missing", update); err == nil {
		t.Fatal("missing zone was updated")
	}
	if err := z.Del(LocalZoneName); err == nil {
		t.Fatal("local node was deleted")
	}
	if err := z.Del("node-a"); err != nil {
		t.Fatal(err)
	}
	if z.Get("node-a") != nil {
		t.Fatal("zone not deleted")
	}
	if err := z.Del("node-a"); err != nil {
		t.Fatalf("deleting a missing zone should be idempotent: %v", err)
	}

	// Only remote nodes are persisted; credentials stay owner-readable.
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var saved map[string]zoneConfig
	if err := json.Unmarshal(data, &saved); err != nil {
		t.Fatal(err)
	}
	if _, ok := saved[LocalZoneName]; ok {
		t.Fatal("local node persisted")
	}
	if _, ok := saved["node-a"]; ok {
		t.Fatal("deleted node persisted")
	}
	if saved["node-c"].Password != "pw3" {
		t.Fatal("update lost the stored password")
	}
	reloaded := &Zone{}
	if err := reloaded.Load(file); err != nil {
		t.Fatal(err)
	}
	if reloaded.Get("node-c") == nil || reloaded.Get("node-b") == nil {
		t.Fatal("remote nodes did not survive reload")
	}
}

func TestZoneWriteFailureRollsBack(t *testing.T) {
	z, _ := zoneFixture(t)
	z.File = filepath.Join(t.TempDir(), "missing", "zone.json")

	if err := z.Set(&schema.Host{Name: "node-c", Url: "https://10.0.0.7:10010", Username: "admin", Password: "pw"}); err == nil {
		t.Fatal("write failure not reported")
	}
	if z.Get("node-c") != nil {
		t.Fatal("failed create retained the node")
	}

	before := *z.Get("node-b")
	if err := z.Update("node-b", &schema.Host{Url: "https://10.0.0.99:10010", Username: "other", Password: ""}); err == nil {
		t.Fatal("update write failure not reported")
	}
	after := z.Get("node-b")
	if after.Url != before.Url || after.Username != before.Username {
		t.Fatal("failed update changed the node")
	}

	if err := z.Del("node-b"); err == nil {
		t.Fatal("delete write failure not reported")
	}
	if z.Get("node-b") == nil {
		t.Fatal("failed delete removed the node")
	}
}

func TestZoneValidationMessages(t *testing.T) {
	z := &Zone{File: filepath.Join(t.TempDir(), "zone.json")}
	z.Host = map[string]*schema.Host{LocalZoneName: {Name: LocalZoneName}}
	cases := []struct {
		name string
		want string
	}{
		{"url", "url"},
		{"username", "username"},
		{"password", "password"},
	}
	for _, c := range cases {
		h := &schema.Host{Name: "node", Url: "https://10.0.0.5:10010", Username: "admin", Password: "pw"}
		switch c.name {
		case "url":
			h.Url = ""
		case "username":
			h.Username = ""
		case "password":
			h.Password = " "
		}
		err := z.Set(h)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Fatalf("validation %s: %v", c.name, err)
		}
	}
}
