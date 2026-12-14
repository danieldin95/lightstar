package storage

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// realTempDir resolves the platform temp-dir symlink (macOS /var -> /private/var)
// so directoryPath sees an unchanged path.
func realTempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func writeTestFile(t *testing.T, dir, name string, data []byte) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestDetectImageFormat(t *testing.T) {
	dir := realTempDir(t)
	qcow := writeTestFile(t, dir, "disk.qcow2", append([]byte(qcow2Magic), make([]byte, 32)...))
	raw := writeTestFile(t, dir, "disk.raw", []byte("not a qcow2 file"))
	empty := writeTestFile(t, dir, "empty.img", nil)

	if format, err := DetectImageFormat(qcow); err != nil || format != "qcow2" {
		t.Fatalf("qcow2 = %q, %v", format, err)
	}
	if format, err := DetectImageFormat(raw); err != nil || format != "raw" {
		t.Fatalf("raw = %q, %v", format, err)
	}
	if _, err := DetectImageFormat(empty); err == nil {
		t.Fatal("empty file accepted")
	}
	if _, err := DetectImageFormat(dir); err == nil {
		t.Fatal("directory accepted as image")
	}
}

func TestInspectImageIncludesStderr(t *testing.T) {
	old := qemuImg
	defer func() { qemuImg = old }()
	qemuImg = func(name string, args ...string) *exec.Cmd {
		return exec.Command("sh", "-c", "echo 'Could not open backing file' >&2; exit 1")
	}
	_, err := InspectImage("/tmp/missing.qcow2", "qcow2")
	if err == nil || !strings.Contains(err.Error(), "Could not open backing file") {
		t.Fatalf("InspectImage error = %v, want qemu-img stderr", err)
	}
}

func TestImageSHA256(t *testing.T) {
	path := writeTestFile(t, realTempDir(t), "hash.raw", []byte("abc"))
	sum, err := ImageSHA256(path)
	if err != nil {
		t.Fatal(err)
	}
	if sum != "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" {
		t.Fatalf("sha256 = %s", sum)
	}
}

func TestCreateCloneAndCopyImage(t *testing.T) {
	old := qemuImg
	defer func() { qemuImg = old }()
	qemuImg = func(name string, args ...string) *exec.Cmd {
		// The image files already exist as temp files; a no-op command is
		// enough to exercise path, naming and collision handling.
		return exec.Command("true")
	}
	dir := realTempDir(t)
	backing := writeTestFile(t, dir, "base.qcow2", append([]byte(qcow2Magic), make([]byte, 32)...))

	clone, err := CreateClone(dir, "clone.qcow2", backing, "qcow2")
	if err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(clone); err != nil || !info.Mode().IsRegular() {
		t.Fatalf("clone missing: %v", err)
	}
	if _, err := CreateClone(dir, "clone.qcow2", backing, "qcow2"); err == nil {
		t.Fatal("clone overwrote an existing disk")
	}

	full := filepath.Join(dir, "full.qcow2")
	if err := CopyImage(backing, full); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(full); err != nil || !info.Mode().IsRegular() {
		t.Fatalf("full copy missing: %v", err)
	}
	if err := CopyImage(backing, full); err == nil {
		t.Fatal("copy over an existing disk succeeded")
	}
}

func TestCreateCloneRejectsBadFormat(t *testing.T) {
	old := qemuImg
	defer func() { qemuImg = old }()
	qemuImg = func(name string, args ...string) *exec.Cmd { return exec.Command("true") }
	dir := realTempDir(t)
	backing := writeTestFile(t, dir, "base.txt", []byte("data"))
	if _, err := CreateClone(dir, "clone.qcow2", backing, "vmdk"); err == nil {
		t.Fatal("unsupported backing format accepted")
	}
}

func TestResizeImageGrowsOnly(t *testing.T) {
	old := qemuImg
	defer func() { qemuImg = old }()
	var resizes [][]string
	qemuImg = func(name string, args ...string) *exec.Cmd {
		if len(args) > 0 && args[0] == "info" {
			return exec.Command("echo", `{"format":"qcow2","virtual-size":1073741824}`)
		}
		resizes = append(resizes, append([]string{name}, args...))
		return exec.Command("true")
	}
	if err := ResizeImage("/tmp/disk.qcow2", 1<<30); err != nil {
		t.Fatal(err)
	}
	if len(resizes) != 0 {
		t.Fatalf("resize ran for a disk that is already large enough: %v", resizes)
	}
	if err := ResizeImage("/tmp/disk.qcow2", 20<<30); err != nil {
		t.Fatal(err)
	}
	if len(resizes) != 1 || resizes[0][0] != "qemu-img" || resizes[0][1] != "resize" ||
		resizes[0][3] != "21474836480" {
		t.Fatalf("resize calls = %v", resizes)
	}
}
