package schema

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
)

const (
	AutostartDatastore = "datastores"
	AutostartNetwork   = "networks"
	AutostartGuest     = "guests"
)

// Autostart is the LightStar-owned list of resources to start when the daemon
// comes up. It replaces libvirt's autostart flags: libvirtd is told to stop
// autostarting resources, then LightStar restores host networking and starts
// datastores, networks and guests in that order.
type Autostart struct {
	Datastores []string `json:"datastores,omitempty"`
	Networks   []string `json:"networks,omitempty"`
	Guests     []string `json:"guests,omitempty"`
	// BootID records the host boot the registry was last applied in. The
	// autostart sequence only runs when the host rebooted, not when the
	// container is restarted within the same boot.
	BootID string `json:"bootId,omitempty"`

	mu     sync.RWMutex
	path   string
	exists bool
}

var AUTOSTART = &Autostart{}

// Load reads the registry from confDir. A missing file is not an error: it
// means libvirt still owns autostart and Run has to seed the registry first.
func (a *Autostart) Load(confDir string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.path = filepath.Join(confDir, "autostart.json")
	a.Datastores = nil
	a.Networks = nil
	a.Guests = nil
	a.exists = false
	a.BootID = ""
	data, err := os.ReadFile(a.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, a); err != nil {
		return fmt.Errorf("read autostart registry: %w", err)
	}
	a.exists = true
	return nil
}

// Exists reports whether the registry file was present at Load time. It is
// false on the first start after an upgrade, when Run seeds from libvirt.
func (a *Autostart) Exists() bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.exists
}

// BootIDValue returns the host boot that last ran the autostart sequence.
func (a *Autostart) BootIDValue() string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.BootID
}

// SetBootID records the host boot the sequence ran in.
func (a *Autostart) SetBootID(id string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	old := a.BootID
	a.BootID = id
	if err := a.saveLocked(); err != nil {
		a.BootID = old
		return err
	}
	return nil
}

func (a *Autostart) slice(kind string) *[]string {
	switch kind {
	case AutostartDatastore:
		return &a.Datastores
	case AutostartNetwork:
		return &a.Networks
	case AutostartGuest:
		return &a.Guests
	}
	return nil
}

func containsName(names []string, name string) bool {
	for _, item := range names {
		if item == name {
			return true
		}
	}
	return false
}

// Has reports whether name is registered for the given kind.
func (a *Autostart) Has(kind, name string) bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	names := a.slice(kind)
	if names == nil {
		return false
	}
	return containsName(*names, name)
}

// List returns a copy of the names registered for the given kind.
func (a *Autostart) List(kind string) []string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	names := a.slice(kind)
	if names == nil || len(*names) == 0 {
		return nil
	}
	return append([]string(nil), *names...)
}

// Add registers name and persists the registry.
func (a *Autostart) Add(kind, name string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	names := a.slice(kind)
	if names == nil {
		return fmt.Errorf("unknown autostart kind %q", kind)
	}
	if containsName(*names, name) {
		return nil
	}
	*names = append(*names, name)
	sort.Strings(*names)
	return a.saveLocked()
}

// Remove unregisters name and persists the registry.
func (a *Autostart) Remove(kind, name string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	names := a.slice(kind)
	if names == nil {
		return fmt.Errorf("unknown autostart kind %q", kind)
	}
	kept := (*names)[:0]
	for _, item := range *names {
		if item != name {
			kept = append(kept, item)
		}
	}
	if len(kept) == len(*names) {
		return nil
	}
	*names = kept
	return a.saveLocked()
}

// Save writes the registry to disk.
func (a *Autostart) Save() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.saveLocked()
}

func (a *Autostart) saveLocked() error {
	if a.path == "" {
		return errors.New("autostart registry is not loaded")
	}
	data, err := json.MarshalIndent(a, "", "  ")
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(a.path), ".autostart-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if err := file.Chmod(0600); err != nil {
		_ = file.Close()
		return err
	}
	if _, err := file.Write(data); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if err := os.Rename(file.Name(), a.path); err != nil {
		return err
	}
	a.exists = true
	return nil
}

// Import initializes the registry atomically after all legacy flags were read.
func (a *Autostart) Import(guests, networks, datastores []string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.exists {
		return nil
	}
	oldGuests, oldNetworks, oldDatastores := a.Guests, a.Networks, a.Datastores
	a.Guests, a.Networks, a.Datastores = guests, networks, datastores
	if err := a.saveLocked(); err != nil {
		a.Guests, a.Networks, a.Datastores = oldGuests, oldNetworks, oldDatastores
		return err
	}
	return nil
}
