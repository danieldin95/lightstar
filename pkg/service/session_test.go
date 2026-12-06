package service

import (
	"encoding/json"
	"github.com/danieldin95/lightstar/pkg/schema"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSessionMigrationRemovesCredentials(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.json")
	sessions := map[string]*schema.Session{
		"legacy":  {Uuid: "legacy", Value: "YWRtaW46c2VjcmV0", Expires: time.Now().Add(time.Hour).Format(time.RFC3339)},
		"current": {Uuid: "current", User: "admin", AuthVersion: "revision", Expires: time.Now().Add(time.Hour).Format(time.RFC3339)},
		"expired": {Uuid: "expired", User: "admin", AuthVersion: "revision", Expires: time.Now().Add(-time.Hour).Format(time.RFC3339)},
	}
	data, _ := json.Marshal(sessions)
	if err := os.WriteFile(path, data, 0644); err != nil {
		t.Fatal(err)
	}
	s := &Session{}
	if err := s.Load(path); err != nil {
		t.Fatal(err)
	}
	if s.Get("legacy") != nil || s.Get("expired") != nil || s.Get("current") == nil {
		t.Fatal("incorrect session migration")
	}
	data, _ = os.ReadFile(path)
	if strings.Contains(string(data), "YWRtaW46") || strings.Contains(string(data), `"value"`) {
		t.Fatal("legacy credentials remain on disk")
	}
	copy := s.Get("current")
	copy.User = "other"
	if s.Get("current").User != "admin" {
		t.Fatal("Get exposed mutable session")
	}
}
