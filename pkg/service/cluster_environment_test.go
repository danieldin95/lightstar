package service

import (
	"path/filepath"
	"testing"

	"github.com/danieldin95/lightstar/pkg/schema"
)

func TestClusterEnvironmentsStore(t *testing.T) {
	dir := t.TempDir()
	store := &ClusterEnvironments{}
	file := filepath.Join(dir, "environments.json")
	if err := store.Load(file); err != nil {
		t.Fatalf("load: %v", err)
	}
	record := schema.ClusterEnvironmentRecord{
		Name:  "env-1",
		Owner: "alice",
		State: "creating",
		Spec:  schema.Environment{Name: "env-1", Owner: "alice", Template: "ubuntu"},
		Members: []schema.ClusterEnvironmentMember{
			{Name: "env-1", Node: "node-a", State: "creating"},
		},
	}
	if err := store.Add(record); err != nil {
		t.Fatalf("add: %v", err)
	}
	if err := store.Add(record); err == nil {
		t.Fatal("duplicate cluster environment accepted")
	}
	if err := store.Update("env-1", func(item *schema.ClusterEnvironmentRecord) {
		item.State = "ready"
		item.Members[0].Instance = "uuid-1"
	}); err != nil {
		t.Fatalf("update: %v", err)
	}
	reloaded := &ClusterEnvironments{}
	if err := reloaded.Load(file); err != nil {
		t.Fatalf("reload: %v", err)
	}
	got, ok := reloaded.Get("env-1")
	if !ok || got.State != "ready" || got.Members[0].Instance != "uuid-1" {
		t.Fatalf("reloaded record = %+v", got)
	}
	if deleted, err := reloaded.Del("env-1"); err != nil || !deleted {
		t.Fatalf("delete = %v, %v", deleted, err)
	}
	if _, ok := reloaded.Get("env-1"); ok {
		t.Fatal("deleted record still present")
	}
}

func TestClusterEnvironmentsInterruptedCreate(t *testing.T) {
	dir := t.TempDir()
	store := &ClusterEnvironments{}
	file := filepath.Join(dir, "environments.json")
	if err := store.Load(file); err != nil {
		t.Fatalf("load: %v", err)
	}
	if err := store.Add(schema.ClusterEnvironmentRecord{Name: "env-1", State: "creating"}); err != nil {
		t.Fatalf("add: %v", err)
	}
	reloaded := &ClusterEnvironments{}
	if err := reloaded.Load(file); err != nil {
		t.Fatalf("reload: %v", err)
	}
	got, ok := reloaded.Get("env-1")
	if !ok || got.State != "failed" || got.Error == "" {
		t.Fatalf("interrupted record = %+v", got)
	}
}
