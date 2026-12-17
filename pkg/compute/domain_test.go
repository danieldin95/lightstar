package compute

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// removalFixture installs a virsh stand-in for a guest named "demo" that owns
// the snapshots s1 and s2, and returns the domain plus the call log. Every
// snapshot-delete and undefine is recorded; DOMAIN_TEST_FAIL names a snapshot
// whose deletion must fail.
func removalFixture(t *testing.T) (*Domain, string) {
	t.Helper()
	dir := t.TempDir()
	log := filepath.Join(dir, "calls")
	script := `#!/bin/sh
if [ "$1" = "--connect" ]; then shift 2; fi
case "$1" in
snapshot-list) printf 's1\ns2\n' ;;
snapshot-delete|undefine)
  printf '%s\n' "$*" >> "$DOMAIN_TEST_LOG"
  if [ -n "${DOMAIN_TEST_FAIL:-}" ] && [ "$3" = "$DOMAIN_TEST_FAIL" ]; then exit 1; fi
  ;;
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
	return &Domain{Name: "demo", UUID: "uuid-demo", hyper: hyper}, log
}

func TestUndefineWithNVRAM(t *testing.T) {
	dom, log := removalFixture(t)
	for _, remove := range []bool{false, true} {
		if err := dom.UndefineWithNVRAM(remove); err != nil {
			t.Fatal(err)
		}
	}
	if data, err := os.ReadFile(log); err != nil || string(data) != "undefine demo --keep-nvram\nundefine demo --nvram\n" {
		t.Fatalf("undefine calls = %q, %v", data, err)
	}
}

// TestDropSnapshotsThenUndefine pins guest removal to the per-snapshot form.
// `undefine --snapshots-metadata` kills libvirt 5.3 with a NULL callback, so it
// must not come back.
func TestDropSnapshotsThenUndefine(t *testing.T) {
	dom, log := removalFixture(t)
	if err := dom.DropSnapshots(); err != nil {
		t.Fatalf("drop snapshots: %v", err)
	}
	if err := dom.Undefine(); err != nil {
		t.Fatalf("undefine: %v", err)
	}
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	want := "snapshot-delete demo s1 --metadata\n" +
		"snapshot-delete demo s2 --metadata\n" +
		"undefine demo"
	if got := strings.TrimSpace(string(data)); got != want {
		t.Fatalf("calls = %q, want %q", got, want)
	}
	if strings.Contains(string(data), "--snapshots-metadata") {
		t.Fatal("removal used undefine --snapshots-metadata, which crashes libvirt 5.3")
	}
}

// TestDropSnapshotsStopsOnFailure checks the caller can stop before undefining
// anything when a snapshot cannot be released.
func TestDropSnapshotsStopsOnFailure(t *testing.T) {
	dom, log := removalFixture(t)
	t.Setenv("DOMAIN_TEST_FAIL", "s2")
	err := dom.DropSnapshots()
	if err == nil || !strings.Contains(err.Error(), `snapshot "s2"`) {
		t.Fatalf("drop snapshots = %v, want a failure for s2", err)
	}
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	want := "snapshot-delete demo s1 --metadata\nsnapshot-delete demo s2 --metadata"
	if got := strings.TrimSpace(string(data)); got != want {
		t.Fatalf("calls = %q, want %q", got, want)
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
dumpxml) echo "$DOMAIN_TEST_XML" ;;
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
	t.Setenv("DOMAIN_TEST_XML", `<domain><name>demo</name><uuid>uuid-demo</uuid><vcpu>2</vcpu><memory unit="KiB">1048576</memory></domain>`)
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
	t.Setenv("DOMAIN_TEST_XML", `<domain type="qemu"><os><type arch="aarch64">hvm</type></os><cpu mode="custom"><model>cortex-a72</model></cpu><vcpu>2</vcpu></domain>`)
	if err := dom.SetCpu("3", "host-passthrough"); err != nil {
		t.Fatal(err)
	}
	body, err = os.ReadFile(defined)
	if err != nil || !strings.Contains(string(body), "<vcpu>3</vcpu>") ||
		!strings.Contains(string(body), `<cpu mode="custom"><model>cortex-a72</model></cpu>`) {
		t.Fatalf("ARM CPU resize = %s, %v", body, err)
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
