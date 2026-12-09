package storage

import (
	"os"
	"path/filepath"
	"testing"
)

// testDirectoryPool registers a filesystem datastore in a temporary registry so
// volume lookups and guest directory removal run without libvirt.
func testDirectoryPool(t *testing.T) (*Pool, string) {
	t.Helper()
	root := realTempDir(t)
	previous := directoryStateDir
	directoryStateDir = realTempDir(t)
	t.Cleanup(func() { directoryStateDir = previous })

	const uuid = "0f6c1b1e-0000-4000-8000-000000000001"
	dirs := map[string]directoryPool{
		"01": {Name: "01", UUID: uuid, Path: root, Active: true, Autostart: true},
	}
	if err := saveDirectories(dirs); err != nil {
		t.Fatal(err)
	}
	return &Pool{Name: "01", UUID: uuid, Type: "dir", Path: root, directory: true}, root
}

func TestLookupStorageVolDirectory(t *testing.T) {
	pool, root := testDirectoryPool(t)
	name := "lt-vm-1209140325"
	dir := filepath.Join(root, name)
	if err := os.Mkdir(dir, 0755); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, dir, "vda", []byte("disk"))
	writeTestFile(t, dir, "console.log", []byte("boot"))

	vol, err := pool.LookupStorageVolByName(name)
	if err != nil {
		t.Fatalf("lookup guest directory: %v", err)
	}
	if !vol.IsDirectory() {
		t.Fatal("guest directory was reported as a regular volume")
	}
	if path, err := vol.GetPath(); err != nil || path != dir {
		t.Fatalf("path = %q, %v", path, err)
	}
	if err := vol.Delete(0); err != nil {
		t.Fatalf("delete guest directory: %v", err)
	}
	if _, err := os.Lstat(dir); !os.IsNotExist(err) {
		t.Fatalf("guest directory still exists: %v", err)
	}
}

func TestLookupStorageVolFile(t *testing.T) {
	pool, root := testDirectoryPool(t)
	path := writeTestFile(t, root, "centos.qcow2", []byte("image"))

	vol, err := pool.LookupStorageVolByName("centos.qcow2")
	if err != nil {
		t.Fatalf("lookup volume: %v", err)
	}
	if vol.IsDirectory() {
		t.Fatal("regular volume reported as a directory")
	}
	if err := vol.Delete(0); err != nil {
		t.Fatalf("delete volume: %v", err)
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("volume still exists: %v", err)
	}
}

func TestLookupStorageVolRejectsInvalidName(t *testing.T) {
	pool, _ := testDirectoryPool(t)
	for _, name := range []string{"", ".", "..", "../01", ".hidden"} {
		if _, err := pool.LookupStorageVolByName(name); err == nil {
			t.Fatalf("lookup accepted %q", name)
		}
	}
}

func TestRemoveGuestDirectory(t *testing.T) {
	pool, root := testDirectoryPool(t)
	name := "lt-vm-1"
	guest := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Join(guest, "nested"), 0755); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, guest, "vda", []byte("disk"))
	writeTestFile(t, guest, "console.log", []byte("boot"))
	writeTestFile(t, filepath.Join(guest, "nested"), "seed.iso", []byte("seed"))

	if err := pool.RemoveGuestDirectory(name); err != nil {
		t.Fatalf("remove guest directory: %v", err)
	}
	if _, err := os.Lstat(guest); !os.IsNotExist(err) {
		t.Fatalf("guest directory still exists: %v", err)
	}
	// A guest without a directory must not turn removal into an error.
	if err := pool.RemoveGuestDirectory(name); err != nil {
		t.Fatalf("remove missing guest directory: %v", err)
	}
	for _, invalid := range []string{"", ".", "..", "../01"} {
		if err := pool.RemoveGuestDirectory(invalid); err == nil {
			t.Fatalf("removal accepted %q", invalid)
		}
	}
}
