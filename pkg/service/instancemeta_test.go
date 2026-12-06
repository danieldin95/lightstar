package service

import (
	"path/filepath"
	"testing"

	"github.com/danieldin95/lightstar/pkg/schema"
)

func metaFixture(t *testing.T) *InstanceMetas {
	t.Helper()
	metas := &InstanceMetas{}
	if err := metas.Load(filepath.Join(t.TempDir(), "instances.json")); err != nil {
		t.Fatal(err)
	}
	return metas
}

func TestInstanceMetaLifecycle(t *testing.T) {
	metas := metaFixture(t)
	if err := metas.Set(InstanceMeta{Name: "ci-1", Labels: map[string]string{"ci-run": "123"}, Owner: "admin"}); err != nil {
		t.Fatal(err)
	}
	meta, ok := metas.Get("ci-1")
	if !ok || meta.Owner != "admin" || meta.Labels["ci-run"] != "123" || meta.CreatedAt == "" {
		t.Fatalf("meta = %+v", meta)
	}
	created := meta.CreatedAt

	// A later update keeps the original creation time.
	if err := metas.Set(InstanceMeta{Name: "ci-1", Labels: map[string]string{"stage": "test"}, Owner: "admin"}); err != nil {
		t.Fatal(err)
	}
	meta, _ = metas.Get("ci-1")
	if meta.CreatedAt != created {
		t.Fatalf("createdAt changed from %q to %q", created, meta.CreatedAt)
	}
	if _, ok := meta.Labels["ci-run"]; ok {
		t.Fatal("labels were merged instead of replaced")
	}

	// Reload from disk.
	reloaded := &InstanceMetas{}
	if err := reloaded.Load(metas.File); err != nil {
		t.Fatal(err)
	}
	if meta, ok := reloaded.Get("ci-1"); !ok || meta.Labels["stage"] != "test" {
		t.Fatalf("reloaded meta = %+v", meta)
	}
	if got := reloaded.List(); len(got) != 1 || got[0].Name != "ci-1" {
		t.Fatalf("List = %+v", got)
	}
	if err := reloaded.Del("ci-1"); err != nil {
		t.Fatal(err)
	}
	if _, ok := reloaded.Get("ci-1"); ok {
		t.Fatal("deleted meta still present")
	}
}

func TestInstanceMetaApply(t *testing.T) {
	meta := InstanceMeta{Name: "ci-2", Labels: map[string]string{"a": "b"}, Owner: "alice", CreatedAt: "2026-01-01T00:00:00Z"}
	inst := schema.Instance{Name: "ci-2"}
	meta.Apply(&inst)
	if inst.Labels["a"] != "b" || inst.Owner != "alice" || inst.CreatedAt != "2026-01-01T00:00:00Z" {
		t.Fatalf("applied instance = %+v", inst)
	}
	// Mutating the applied labels must not mutate the store copy.
	inst.Labels["a"] = "changed"
	if meta.Labels["a"] != "b" {
		t.Fatal("Apply shared the labels map")
	}
}
