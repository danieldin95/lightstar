package autostart

import (
	"errors"
	"github.com/danieldin95/lightstar/pkg/schema"
	"os"
	"path/filepath"
	"testing"
)

func TestRecoveryRetriesOnlyFailedGuestsAcrossRestart(t *testing.T) {
	dir := t.TempDir()
	registry := &schema.Autostart{}
	if err := registry.Load(dir); err != nil {
		t.Fatal(err)
	}
	if err := registry.SetBootID("old"); err != nil {
		t.Fatal(err)
	}
	p, err := loadProgress(dir, "new")
	if err != nil {
		t.Fatal(err)
	}
	firstStarts, secondStarts := 0, 0
	fail := true
	attempt := func() error {
		return completeBoot(func() error { return registry.SetBootID("new") }, func() error {
			if err := p.run("guests", "first", func() error { firstStarts++; return nil }); err != nil {
				return err
			}
			return p.run("guests", "second", func() error {
				secondStarts++
				if fail {
					return errors.New("storage temporarily unavailable")
				}
				return nil
			})
		})
	}
	if attempt() == nil || registry.BootIDValue() != "old" {
		t.Fatal("failed boot acknowledged")
	}
	// Simulate service restart after the operator stopped the first guest.
	p, err = loadProgress(dir, "new")
	if err != nil {
		t.Fatal(err)
	}
	fail = false
	if err := attempt(); err != nil {
		t.Fatal(err)
	}
	if firstStarts != 1 || secondStarts != 2 || registry.BootIDValue() != "new" {
		t.Fatal("retry replayed successful resources or missed failed resource")
	}
	next, err := loadProgress(dir, "next")
	if err != nil || len(next.Done) != 0 {
		t.Fatal("progress leaked across host boots")
	}
}

func TestRecoveryDependencyFailureAndCommitFailure(t *testing.T) {
	called := false
	err := completeBoot(func() error { called = true; return nil },
		func() error { return errors.New("host network unavailable") },
		func() error { called = true; return nil })
	if err == nil || called {
		t.Fatal("continued after dependency failure")
	}
	dir := t.TempDir()
	registry := &schema.Autostart{}
	if err := registry.Load(dir); err != nil {
		t.Fatal(err)
	}
	if err := registry.SetBootID("old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "autostart.json")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "autostart.json"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := registry.SetBootID("new"); err == nil || registry.BootIDValue() != "old" {
		t.Fatal("failed commit advanced in-memory boot ID")
	}
}

func TestRecoveryRejectsCorruptProgress(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "autostart-progress.json"), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadProgress(dir, "boot"); err == nil {
		t.Fatal("corrupt progress silently discarded")
	}
}

func TestGuestStartFailureIsRetriedWithVirsh(t *testing.T) {
	dir := t.TempDir()
	script := `#!/bin/sh
if [ "$1" = "--connect" ]; then shift 2; fi
case "$1" in
 uri) echo 'qemu:///system' ;;
 domuuid) echo "$2" ;;
 domstate) echo 'shut off' ;;
 start)
  echo "$2" >> "$AUTOSTART_TEST_DIR/calls"
  if [ "$2" = "second" ] && [ ! -f "$AUTOSTART_TEST_DIR/ready" ]; then exit 1; fi
  ;;
 *) exit 1 ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "virsh"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("AUTOSTART_TEST_DIR", dir)
	original := schema.AUTOSTART
	schema.AUTOSTART = &schema.Autostart{}
	t.Cleanup(func() { schema.AUTOSTART = original })
	if err := schema.AUTOSTART.Load(dir); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"first", "second"} {
		if err := schema.AUTOSTART.Add(schema.AutostartGuest, name); err != nil {
			t.Fatal(err)
		}
	}
	p, err := loadProgress(dir, "boot")
	if err != nil {
		t.Fatal(err)
	}
	if err := startGuests(p); err == nil {
		t.Fatal("virsh failure was swallowed")
	}
	p, err = loadProgress(dir, "boot")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ready"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := startGuests(p); err != nil {
		t.Fatal(err)
	}
	calls, err := os.ReadFile(filepath.Join(dir, "calls"))
	if err != nil {
		t.Fatal(err)
	}
	if string(calls) != "first\nsecond\nsecond\n" {
		t.Fatalf("unexpected start commands: %s", calls)
	}
}
