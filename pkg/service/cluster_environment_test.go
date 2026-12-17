package service

import (
	"errors"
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

func TestClusterEnvironmentsNetworkAllocation(t *testing.T) {
	store := &ClusterEnvironments{}
	file := filepath.Join(t.TempDir(), "environments.json")
	if err := store.Load(file); err != nil {
		t.Fatal(err)
	}
	addNetwork := func(name string, vni int) error {
		return store.Add(schema.ClusterEnvironmentRecord{
			Name: name, Owner: "alice", State: "creating",
			Networks: []schema.EnvironmentNetwork{{Name: "lab", Provider: "vxlan-mesh", Prefix: "10.77.0.0/24", MTU: 1450, VNI: vni}},
		})
	}
	if err := addNetwork("env-1", 0); err != nil {
		t.Fatal(err)
	}
	if err := addNetwork("env-2", 0); err != nil {
		t.Fatal(err)
	}
	first, _ := store.Get("env-1")
	second, _ := store.Get("env-2")
	if first.Networks[0].VNI != schema.MinEnvironmentVNI || second.Networks[0].VNI != schema.MinEnvironmentVNI+1 {
		t.Fatalf("automatic VNIs = %d, %d", first.Networks[0].VNI, second.Networks[0].VNI)
	}
	if err := addNetwork("env-3", schema.MinEnvironmentVNI); !errors.Is(err, ErrVNIConflict) {
		t.Fatalf("duplicate explicit VNI error = %v", err)
	}
	if err := addNetwork("env-4", schema.MaxEnvironmentVNI+1); !errors.Is(err, ErrVNIExhausted) {
		t.Fatalf("out-of-range VNI error = %v", err)
	}
	if _, err := store.Del("env-1"); err != nil {
		t.Fatal(err)
	}
	if err := addNetwork("env-5", 0); err != nil {
		t.Fatal(err)
	}
	reused, _ := store.Get("env-5")
	if reused.Networks[0].VNI != first.Networks[0].VNI {
		t.Fatalf("freed VNI was not reused: got %d, want %d", reused.Networks[0].VNI, first.Networks[0].VNI)
	}
}

func TestClusterEnvironmentsInterruptedOverlayCreate(t *testing.T) {
	store := &ClusterEnvironments{}
	file := filepath.Join(t.TempDir(), "environments.json")
	if err := store.Load(file); err != nil {
		t.Fatal(err)
	}
	if err := store.Add(schema.ClusterEnvironmentRecord{
		Name: "lab", Owner: "alice", State: "creating",
		Members: []schema.ClusterEnvironmentMember{
			{Name: "client", Node: "node-a", State: "creating"},
			{Name: "server", Node: "node-b", State: "ready"},
		},
		Networks: []schema.EnvironmentNetwork{{Name: "lab", VNI: 10000, Prefix: "10.77.0.0/24", MTU: 1450}},
	}); err != nil {
		t.Fatal(err)
	}
	reloaded := &ClusterEnvironments{}
	if err := reloaded.Load(file); err != nil {
		t.Fatal(err)
	}
	record, ok := reloaded.Get("lab")
	if !ok || record.State != "partial" {
		t.Fatalf("interrupted overlay record = %+v", record)
	}
	if record.Members[0].State != "unknown" || record.Members[1].State != "ready" {
		t.Fatalf("interrupted overlay members = %+v", record.Members)
	}
}
