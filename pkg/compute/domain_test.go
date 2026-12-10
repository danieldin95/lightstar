package compute

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestUndefineSnapshotMetadata pins the two undefine shapes: guest removal must
// ask libvirt to drop snapshot metadata, otherwise libvirt refuses to undefine
// a guest that still owns snapshots, while a plain undefine stays as it is.
func TestUndefineSnapshotMetadata(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "undefine-args")
	script := `#!/bin/sh
if [ "$1" = "--connect" ]; then shift 2; fi
case "$1" in
undefine) printf '%s\n' "$*" >> "$DOMAIN_TEST_LOG" ;;
esac
exit 0
`
	if err := os.WriteFile(filepath.Join(dir, "virsh"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("DOMAIN_TEST_LOG", log)
	hyper, err := GetHyper()
	if err != nil {
		t.Fatal(err)
	}
	dom := &Domain{Name: "demo", UUID: "uuid-demo", hyper: hyper}
	if err := dom.Undefine(); err != nil {
		t.Fatalf("undefine: %v", err)
	}
	if err := dom.UndefineDropSnapshots(); err != nil {
		t.Fatalf("undefine with snapshots: %v", err)
	}
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	want := "undefine demo\nundefine demo --snapshots-metadata"
	if got := strings.TrimSpace(string(data)); got != want {
		t.Fatalf("undefine args = %q, want %q", got, want)
	}
}

// TestReDefineKeepsSnapshots checks that a configuration change (CPU here)
// redefines the guest in place. Undefining first would refuse - or cost the
// snapshots - as soon as the guest owns a snapshot.
func TestReDefineKeepsSnapshots(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "calls")
	defined := filepath.Join(dir, "defined.xml")
	script := `#!/bin/sh
if [ "$1" = "--connect" ]; then shift 2; fi
case "$1" in
dumpxml) echo '<domain><name>demo</name><uuid>uuid-demo</uuid><vcpu>2</vcpu><memory unit="KiB">1048576</memory></domain>' ;;
define)
  printf '%s\n' "$*" >> "$DOMAIN_TEST_LOG"
  cp "$2" "$DOMAIN_TEST_DEFINE"
  ;;
undefine) printf '%s\n' "$*" >> "$DOMAIN_TEST_LOG" ;;
esac
exit 0
`
	if err := os.WriteFile(filepath.Join(dir, "virsh"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("DOMAIN_TEST_LOG", log)
	t.Setenv("DOMAIN_TEST_DEFINE", defined)
	hyper, err := GetHyper()
	if err != nil {
		t.Fatal(err)
	}
	dom := &Domain{Name: "demo", UUID: "uuid-demo", hyper: hyper}
	if err := dom.SetCpu("4", "host-passthrough"); err != nil {
		t.Fatalf("set cpu: %v", err)
	}
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	calls := strings.TrimSpace(string(data))
	if strings.Contains(calls, "undefine") {
		t.Fatalf("reconfiguration undefined the guest: %q", calls)
	}
	if !strings.HasPrefix(calls, "define ") {
		t.Fatalf("reconfiguration calls = %q, want a define", calls)
	}
	body, err := os.ReadFile(defined)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "<vcpu>4</vcpu>") ||
		!strings.Contains(string(body), "host-passthrough") {
		t.Fatalf("defined XML = %q, want the new vcpu and cpu mode", body)
	}
}

func TestParseAutostart(t *testing.T) {
	cases := []struct {
		name string
		body string
		want bool
	}{
		{"dominfo enable", "Name:           demo\nAutostart:      enable\n", true},
		{"dominfo disable", "Name:           demo\nAutostart:      disable\n", false},
		{"net-info style yes", "Autostart:      yes\n", true},
		{"net-info style no", "Autostart:      no\n", false},
		{"missing", "Name:           demo\n", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := parseAutostart(c.body); got != c.want {
				t.Fatalf("parseAutostart(%q) = %v, want %v", c.body, got, c.want)
			}
		})
	}
}
