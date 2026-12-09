package api

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRemoveDirectoryVolume(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "lt-vm-1209140325")
	if err := os.Mkdir(dir, 0755); err != nil {
		t.Fatal(err)
	}

	if err := removeDirectoryVolume(dir); err != nil {
		t.Fatalf("remove empty guest directory: %v", err)
	}
	if _, err := os.Lstat(dir); !os.IsNotExist(err) {
		t.Fatalf("guest directory still exists: %v", err)
	}
	// A regular file is not a directory, so the sweep must refuse it even when
	// the browser sends the wrong kind of volume.
	file := filepath.Join(root, "vda")
	if err := os.WriteFile(file, []byte("disk"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := removeDirectoryVolume(file); err == nil {
		t.Fatal("regular file accepted as a directory")
	}
	if _, err := os.Lstat(file); err != nil {
		t.Fatalf("regular file was removed: %v", err)
	}
}
