package storage

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"syscall"

	"github.com/danieldin95/lightstar/pkg/libstar"
)

type directoryPool struct {
	Name, UUID, Path           string
	Active, Autostart, Removed bool
}

var directoryMu sync.Mutex
var directoryStateDir = "/etc/lightstar"

func directoryRegistry() string {
	return filepath.Join(directoryStateDir, "datastores.json")
}

func readDirectories() (map[string]directoryPool, error) {
	pools := make(map[string]directoryPool)
	data, err := os.ReadFile(directoryRegistry())
	if errors.Is(err, os.ErrNotExist) {
		return pools, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &pools); err != nil {
		return nil, fmt.Errorf("read datastore registry: %w", err)
	}
	if pools == nil {
		return nil, fmt.Errorf("invalid datastore registry")
	}
	return pools, nil
}

func saveDirectories(pools map[string]directoryPool) error {
	file, err := os.CreateTemp(directoryStateDir, ".lightstar-pools-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	err = json.NewEncoder(file).Encode(pools)
	if err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(file.Name(), directoryRegistry())
}

func (d directoryPool) pool() Pool {
	return Pool{Name: d.Name, UUID: d.UUID, Path: d.Path, Type: "dir", directory: true}
}

func lookupDirectory(id string) (*Pool, bool, error) {
	directoryMu.Lock()
	defer directoryMu.Unlock()
	pools, err := readDirectories()
	if err != nil {
		return nil, false, err
	}
	for _, d := range pools {
		if id == d.Name || id == d.UUID || id == DataStore+d.Name {
			if d.Removed {
				return nil, true, fmt.Errorf("datastore %q not found", id)
			}
			pool := d.pool()
			return &pool, true, nil
		}
	}
	return nil, false, nil
}

// InitializeDirectories imports the standard directory pools without changing
// their paths or libvirt definitions. The registry also records removals so an
// older definition cannot bring back a datastore on restart.
func InitializeDirectories(confDir string) error {
	directoryStateDir = confDir
	pools, err := legacyPools()
	if err != nil {
		return err
	}
	directoryMu.Lock()
	defer directoryMu.Unlock()
	dirs, err := readDirectories()
	if err != nil {
		return err
	}
	changed, hasDefault := false, false
	for _, pool := range pools {
		hasDefault = hasDefault || pool.Name == "01"
		if _, known := dirs[pool.Name]; known {
			continue
		}
		xmlDesc, err := pool.GetXMLDesc(0)
		if err != nil {
			return err
		}
		var desc PoolXML
		if err := libstar.XML.Decode(&desc, xmlDesc); err != nil {
			return err
		}
		if desc.Type != "dir" || filepath.Clean(desc.Target.Path) != filepath.Join(PATH.Root(), pool.Name) || desc.UUID == "" {
			continue
		}
		active, err := pool.IsActive()
		if err != nil {
			return err
		}
		auto, err := pool.IsAutostart()
		if err != nil {
			return err
		}
		dirs[pool.Name] = directoryPool{Name: pool.Name, UUID: desc.UUID, Path: filepath.Clean(desc.Target.Path), Active: active, Autostart: auto}
		changed = true
	}
	if _, known := dirs["01"]; !known && !hasDefault {
		path := filepath.Join(PATH.Root(), "01")
		if err := os.MkdirAll(path, 0755); err != nil {
			return err
		}
		dirs["01"] = directoryPool{Name: "01", UUID: libstar.GenUUID(), Path: path, Active: true, Autostart: true}
		changed = true
	}
	for name, dir := range dirs {
		active := dir.Autostart && !dir.Removed
		if dir.Active != active {
			dir.Active = active
			dirs[name] = dir
			changed = true
		}
	}
	if changed {
		return saveDirectories(dirs)
	}
	return nil
}

func CreateDirectory(name string) error {
	if !IsStoreID(name) {
		return fmt.Errorf("expected a two-digit datastore ID")
	}
	directoryMu.Lock()
	defer directoryMu.Unlock()
	pools, err := readDirectories()
	if err != nil {
		return err
	}
	previous, exists := pools[name]
	if exists && !previous.Removed {
		return nil
	}
	if !exists {
		legacy, err := legacyPools()
		if err != nil {
			return err
		}
		for _, pool := range legacy {
			if pool.Name == name {
				return fmt.Errorf("datastore alias already exists")
			}
		}
	}
	path := filepath.Join(PATH.Root(), name)
	if err := os.MkdirAll(path, 0755); err != nil {
		return err
	}
	if _, err := directoryPath(path); err != nil {
		return err
	}
	pools[name] = directoryPool{Name: name, UUID: libstar.GenUUID(), Path: path, Active: true, Autostart: true}
	return saveDirectories(pools)
}

func (p *Pool) directoryState() (directoryPool, error) {
	pools, err := readDirectories()
	if err != nil {
		return directoryPool{}, err
	}
	d, ok := pools[p.Name]
	if !ok || d.Removed || d.UUID != p.UUID {
		return directoryPool{}, fmt.Errorf("datastore %q not found", p.Name)
	}
	return d, nil
}

func (p *Pool) updateDirectory(update func(*directoryPool) error) error {
	directoryMu.Lock()
	defer directoryMu.Unlock()
	pools, err := readDirectories()
	if err != nil {
		return err
	}
	d, ok := pools[p.Name]
	if !ok || d.Removed || d.UUID != p.UUID {
		return fmt.Errorf("datastore %q not found", p.Name)
	}
	if err := update(&d); err != nil {
		return err
	}
	pools[p.Name] = d
	return saveDirectories(pools)
}

func directoryPath(path string) (string, error) {
	clean := filepath.Clean(path)
	real, err := filepath.EvalSymlinks(clean)
	if err != nil {
		return "", err
	}
	if real != clean {
		return "", fmt.Errorf("unexpected symbolic link in datastore path %q", clean)
	}
	info, err := os.Stat(real)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%q is not a directory", real)
	}
	return real, nil
}

func (p *Pool) TargetPath() (string, error) {
	if p.directory {
		directoryMu.Lock()
		defer directoryMu.Unlock()
		dir, err := p.directoryState()
		if err != nil {
			return "", err
		}
		if !dir.Active {
			return "", fmt.Errorf("datastore %q is inactive", p.Name)
		}
		return directoryPath(dir.Path)
	}
	active, err := p.IsActive()
	if err != nil {
		return "", err
	}
	if !active {
		return "", fmt.Errorf("datastore %q is inactive", p.Name)
	}
	desc, err := p.GetXMLDesc(0)
	if err != nil {
		return "", err
	}
	var pool PoolXML
	if err := libstar.XML.Decode(&pool, desc); err != nil {
		return "", err
	}
	return directoryPath(pool.Target.Path)
}

func (p *Pool) directoryInfo() (PoolInfo, error) {
	directoryMu.Lock()
	defer directoryMu.Unlock()
	dir, err := p.directoryState()
	if err != nil || !dir.Active {
		return PoolInfo{}, err
	}
	root, err := directoryPath(dir.Path)
	if err != nil {
		return PoolInfo{State: STORAGE_POOL_INACCESSIBLE}, nil
	}
	var stats syscall.Statfs_t
	if err := syscall.Statfs(root, &stats); err != nil {
		return PoolInfo{}, err
	}
	block := uint64(stats.Bsize)
	return PoolInfo{State: STORAGE_POOL_RUNNING, Capacity: uint64(stats.Blocks) * block,
		Allocation: uint64(stats.Blocks-stats.Bfree) * block, Available: uint64(stats.Bavail) * block}, nil
}

func (p *Pool) removeDirectory(clean bool) error {
	return p.updateDirectory(func(d *directoryPool) error {
		if clean {
			if _, err := directoryPath(d.Path); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
			// Only an empty directory can be cleaned. Individual volumes must
			// pass the guest reference checks before they can be removed.
			entries, err := os.ReadDir(d.Path)
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
			if len(entries) != 0 {
				return fmt.Errorf("datastore is not empty")
			}
			if err := os.Remove(d.Path); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
		d.Removed, d.Active = true, false
		return nil
	})
}

func ValidFileName(name string) bool {
	return name != "" && name != "." && name != ".." && filepath.Base(name) == name && name[0] != '.'
}

func (p *Pool) IsDirectory() bool { return p.directory }
