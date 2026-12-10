package evidence

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newTestStore(t *testing.T) *Store {
	t.Helper()
	store, err := NewStore(t.TempDir(), 2)
	if err != nil {
		t.Fatal(err)
	}
	return store
}

func TestCreateBundleWritesEntriesAndManifest(t *testing.T) {
	store := newTestStore(t)
	bundle, err := store.Create(Bundle{
		InstanceUUID: "uuid-1",
		InstanceName: "ci-1",
		SnapshotID:   "snap-1",
	}, []File{
		{Name: "console.log", Kind: "console", Data: []byte("boot\n")},
		{Name: "vm.xml", Kind: "xml", ContentType: "application/xml", Data: []byte("<domain/>")},
	})
	if err != nil {
		t.Fatal(err)
	}
	if bundle.Id == "" || bundle.Schema != SchemaVersion || bundle.CreatedAt == "" {
		t.Fatalf("bundle = %+v", bundle)
	}
	if len(bundle.Entries) != 2 || bundle.Entries[0].Name != "console.log" {
		t.Fatalf("entries = %+v", bundle.Entries)
	}
	sum := sha256.Sum256([]byte("boot\n"))
	if bundle.Entries[0].SHA256 != hex.EncodeToString(sum[:]) || bundle.Entries[0].Size != 5 {
		t.Fatalf("console entry = %+v", bundle.Entries[0])
	}
	if bundle.Entries[1].ContentType != "application/xml" {
		t.Fatalf("xml entry = %+v", bundle.Entries[1])
	}

	// The index is written and can be reopened.
	again, err := NewStore(store.Root, 2)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := again.Get(bundle.Id)
	if !ok || got.InstanceName != "ci-1" || len(got.Entries) != 2 {
		t.Fatalf("reloaded bundle = %+v, %v", got, ok)
	}
	if _, err := os.Stat(filepath.Join(store.Root, bundle.Id, "manifest.json")); err != nil {
		t.Fatalf("manifest missing: %v", err)
	}
}

func TestOpenOnlyKnownEntries(t *testing.T) {
	store := newTestStore(t)
	bundle, err := store.Create(Bundle{InstanceUUID: "uuid-1"}, []File{
		{Name: "console.log", Data: []byte("hello")},
	})
	if err != nil {
		t.Fatal(err)
	}
	path, entry, err := store.Open(bundle.Id, "console.log")
	if err != nil || entry.Size != 5 {
		t.Fatalf("open = %q, %+v, %v", path, entry, err)
	}
	if _, _, err := store.Open(bundle.Id, "../index.json"); err != ErrNotFound {
		t.Fatalf("traversal error = %v", err)
	}
	if _, _, err := store.Open("missing", "console.log"); err != ErrNotFound {
		t.Fatalf("unknown bundle error = %v", err)
	}
}

func TestCreateRejectsInvalidEntryNames(t *testing.T) {
	store := newTestStore(t)
	for _, name := range []string{"../escape", "sub/dir", ".hidden", ""} {
		if _, err := store.Create(Bundle{}, []File{{Name: name, Data: []byte("x")}}); err == nil {
			t.Fatalf("entry %q accepted", name)
		}
	}
	// A rejected bundle leaves no directory behind.
	items := store.List("")
	if len(items) != 0 {
		t.Fatalf("bundles = %+v", items)
	}
}

func TestListFiltersAndPrunes(t *testing.T) {
	store := newTestStore(t)
	for i, name := range []string{"a", "b", "c"} {
		_, err := store.Create(Bundle{
			Id:           "bnd-" + name,
			InstanceUUID: "uuid-" + name,
			CreatedAt:    "2026-12-0" + string(rune('1'+i)) + "T00:00:00Z",
		}, []File{{Name: "console.log", Data: []byte(name)}})
		if err != nil {
			t.Fatal(err)
		}
	}
	if items := store.List("uuid-b"); len(items) != 1 || items[0].Id != "bnd-b" {
		t.Fatalf("filtered list = %+v", items)
	}
	// Max is 2, so the oldest bundle is pruned from the index and disk.
	items := store.List("")
	if len(items) != 2 || items[0].Id != "bnd-c" {
		t.Fatalf("pruned list = %+v", items)
	}
	if _, err := os.Stat(filepath.Join(store.Root, "bnd-a")); !os.IsNotExist(err) {
		t.Fatalf("pruned directory still exists: %v", err)
	}
}

func TestDeleteBundle(t *testing.T) {
	store := newTestStore(t)
	bundle, err := store.Create(Bundle{}, []File{{Name: "console.log", Data: []byte("x")}})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Delete(bundle.Id); err != nil {
		t.Fatal(err)
	}
	if _, ok := store.Get(bundle.Id); ok {
		t.Fatal("deleted bundle is still listed")
	}
	if _, err := os.Stat(filepath.Join(store.Root, bundle.Id)); !os.IsNotExist(err) {
		t.Fatalf("bundle directory survived delete: %v", err)
	}
}

func TestValidEntryName(t *testing.T) {
	for _, name := range []string{"console.log", "vm.xml", "screen_1.png", "facts-1.json"} {
		if !validEntryName(name) {
			t.Fatalf("%q rejected", name)
		}
	}
	for _, name := range []string{"../x", "a/b", ".x", "a b", "a:b"} {
		if validEntryName(name) {
			t.Fatalf("%q accepted", name)
		}
	}
	if !strings.HasPrefix(NewBundleID(), "bnd-") {
		t.Fatal("unreachable")
	}
}
