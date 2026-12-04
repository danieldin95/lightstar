package schema

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAutostartRegistry(t *testing.T) {
	dir := t.TempDir()
	a := &Autostart{}
	if err := a.Load(dir); err != nil {
		t.Fatalf("load missing registry: %v", err)
	}
	if a.Exists() {
		t.Fatal("missing registry must not report exists")
	}
	if err := a.Add(AutostartGuest, "g1"); err != nil {
		t.Fatalf("add guest: %v", err)
	}
	if err := a.Add(AutostartNetwork, "n1"); err != nil {
		t.Fatalf("add network: %v", err)
	}
	if err := a.Add(AutostartDatastore, "02"); err != nil {
		t.Fatalf("add datastore: %v", err)
	}
	if err := a.Add(AutostartGuest, "g1"); err != nil {
		t.Fatalf("duplicate add: %v", err)
	}
	if got := len(a.List(AutostartGuest)); got != 1 {
		t.Fatalf("guest count = %d, want 1", got)
	}
	if !a.Has(AutostartNetwork, "n1") {
		t.Fatal("network n1 not registered")
	}
	if err := a.Add("bogus", "x"); err == nil {
		t.Fatal("expected an error for an unknown kind")
	}

	path := filepath.Join(dir, "autostart.json")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat registry: %v", err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("registry mode = %v, want 0600", info.Mode().Perm())
	}

	reloaded := &Autostart{}
	if err := reloaded.Load(dir); err != nil {
		t.Fatalf("reload: %v", err)
	}
	if !reloaded.Exists() || !reloaded.Has(AutostartGuest, "g1") ||
		!reloaded.Has(AutostartNetwork, "n1") || !reloaded.Has(AutostartDatastore, "02") {
		t.Fatalf("reloaded registry lost entries: %+v", reloaded)
	}

	if err := reloaded.SetBootID("boot-1"); err != nil {
		t.Fatalf("set boot id: %v", err)
	}
	withBoot := &Autostart{}
	if err := withBoot.Load(dir); err != nil {
		t.Fatalf("reload boot id: %v", err)
	}
	if withBoot.BootIDValue() != "boot-1" {
		t.Fatalf("boot id = %q, want boot-1", withBoot.BootIDValue())
	}

	if err := reloaded.Remove(AutostartGuest, "g1"); err != nil {
		t.Fatalf("remove: %v", err)
	}
	again := &Autostart{}
	if err := again.Load(dir); err != nil {
		t.Fatalf("reload after remove: %v", err)
	}
	if again.Has(AutostartGuest, "g1") {
		t.Fatal("guest g1 still registered after remove")
	}
}
