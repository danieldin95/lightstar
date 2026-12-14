package storage

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/danieldin95/lightstar/pkg/libstar"
	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/virsh"
)

func ToDomainPool(domain string) string {
	return "." + domain
}

func IsDomainPool(name string) bool {
	return strings.HasPrefix(name, ".")
}

func IsStorePool(name string) bool {
	if IsDomainPool(name) {
		return false
	}
	if len(name) <= 0 || len(name) > 2 {
		return false
	}
	if libstar.IsDigit(name) {
		return true
	}
	return false
}

func IsISCSIPoolType(poolType string) bool {
	poolType = strings.ToLower(strings.TrimSpace(poolType))
	return poolType == "iscsi" || poolType == "iscsi-direct"
}

type StoragePoolState int

const (
	STORAGE_POOL_INACTIVE StoragePoolState = iota
	STORAGE_POOL_BUILDING
	STORAGE_POOL_RUNNING
	STORAGE_POOL_DEGRADED
	STORAGE_POOL_INACCESSIBLE
)

type PoolInfo struct {
	State      StoragePoolState
	Capacity   uint64
	Allocation uint64
	Available  uint64
}

type Pool struct {
	Type string
	Name string
	UUID string
	Size uint64
	Path string
	XML  string

	hyper     *HyperVisor
	directory bool
}

func (pol *Pool) run(args ...string) (string, error) {
	h, err := GetHyper()
	if err != nil {
		return "", err
	}
	if pol.hyper == nil {
		pol.hyper = h
	}
	return virsh.Run(pol.hyper.Name, args...)
}

func (pol *Pool) Free() error { return nil }

func LookupPoolByUUID(uuid string) (*Pool, error) {
	if pool, found, err := lookupDirectory(uuid); found || err != nil {
		return pool, err
	}
	h, err := GetHyper()
	if err != nil {
		return nil, err
	}
	nameOut, err := virsh.Run(h.Name, "pool-name", uuid)
	if err != nil {
		return nil, err
	}
	name := strings.TrimSpace(nameOut)
	if pool, found, err := lookupDirectory(name); found || err != nil {
		if err == nil && pool.UUID != uuid {
			return nil, libstar.NewErr("datastore UUID no longer registered")
		}
		return pool, err
	}
	return h.lookupPool(name)
}

func LookupPoolByUUIDOrName(uuid string) (*Pool, error) {
	if pool, found, err := lookupDirectory(uuid); found || err != nil {
		return pool, err
	}
	uuid = strings.TrimPrefix(uuid, DataStore)
	h, err := GetHyper()
	if err != nil {
		return nil, err
	}
	name := uuid
	if out, err := virsh.Run(h.Name, "pool-name", uuid); err == nil {
		name = strings.TrimSpace(out)
		if pool, found, err := lookupDirectory(name); found || err != nil {
			if err == nil && pool.UUID != uuid {
				return nil, libstar.NewErr("datastore UUID no longer registered")
			}
			return pool, err
		}
	}
	return h.lookupPool(name)
}

func LookupPoolByTargetPath(target string) (*Pool, error) {
	pools, err := ListPools()
	if err != nil {
		return nil, err
	}
	for _, p := range pools {
		xmlData, err := p.GetXMLDesc(0)
		if err != nil {
			continue
		}
		obj := &PoolXML{}
		if err := libstar.XML.Decode(obj, xmlData); err != nil {
			continue
		}
		if filepath.Clean(obj.Target.Path) == filepath.Clean(target) {
			p := p
			return &p, nil
		}
	}
	return nil, libstar.NewErr("pool not found by target path")
}

func NewPoolFromVir(name, uuid string, hyper *HyperVisor) *Pool {
	return &Pool{Name: name, UUID: uuid, hyper: hyper}
}

func CreatePool(name, target string) (*Pool, error) {
	pol := &Pool{Type: "dir", Name: name, Path: target}
	xmlObj := &PoolXML{Type: pol.Type, Name: pol.Name, Target: TargetXML{Path: pol.Path}}
	pol.XML = libstar.XML.Encode(xmlObj)
	return pol, pol.Create()
}

func (pol *Pool) Create() error {
	if IsISCSIPoolType(pol.Type) {
		return fmt.Errorf("unsupported datastore type %q", pol.Type)
	}
	h, err := GetHyper()
	if err != nil {
		return err
	}
	pol.hyper = h
	if _, err := virsh.Run(h.Name, "pool-info", pol.Name); err == nil {
		_, err := h.lookupPool(pol.Name)
		return err
	}
	file, cleanup, err := virsh.TempXML("pool-define", pol.XML)
	if err != nil {
		return err
	}
	defer cleanup()
	if _, err := virsh.Run(h.Name, "pool-define", file); err != nil {
		return err
	}
	_, _ = virsh.Run(h.Name, "pool-build", pol.Name)
	if _, err := virsh.Run(h.Name, "pool-start", pol.Name); err != nil {
		return err
	}
	// New non-directory pools autostart through LightStar, never through
	// libvirtd: the daemon restores host networking before starting them.
	if err := schema.AUTOSTART.Add(schema.AutostartDatastore, pol.Name); err != nil {
		libstar.Warn("Pool.Create autostart %s", err)
	}
	if _, err := virsh.Run(h.Name, "pool-autostart", pol.Name, "--disable"); err != nil {
		libstar.Warn("Pool.Create disable hyper autostart %s", err)
	}
	return nil
}

func (pol *Pool) Clean() error {
	if pol.directory {
		return pol.removeDirectory(true)
	}
	p, err := LookupPoolByUUIDOrName(pol.Name)
	if err != nil {
		return nil
	}
	vols, err := p.listVolumeNames()
	if err == nil {
		for _, vol := range vols {
			if _, err := p.run("vol-delete", vol, "--pool", p.Name); err != nil {
				return err
			}
		}
	}
	if _, err := p.run("pool-destroy", p.Name); err != nil {
		libstar.Warn("Pool.Remove %s", err)
	}
	if _, err := p.run("pool-delete", p.Name); err != nil {
		libstar.Warn("Pool.Delete %s", err)
	}
	if _, err := p.run("pool-undefine", p.Name); err != nil {
		libstar.Warn("Pool.Remove %s", err)
	}
	_ = schema.AUTOSTART.Remove(schema.AutostartDatastore, p.Name)
	return nil
}

func (pol *Pool) Remove() error {
	if pol.directory {
		return pol.removeDirectory(false)
	}
	p, err := LookupPoolByUUIDOrName(pol.Name)
	if err != nil {
		return nil
	}
	if _, err := p.run("pool-destroy", p.Name); err != nil {
		libstar.Warn("Pool.Remove %s", err)
	}
	if _, err := p.run("pool-delete", p.Name); err != nil {
		libstar.Warn("Pool.Delete %s", err)
	}
	if _, err := p.run("pool-undefine", p.Name); err != nil {
		libstar.Warn("Pool.Remove %s", err)
	}
	_ = schema.AUTOSTART.Remove(schema.AutostartDatastore, p.Name)
	return nil
}

func (pol *Pool) listVolumeNames() ([]string, error) {
	_, _ = pol.run("pool-refresh", pol.Name)
	out, err := pol.run("vol-list", "--pool", pol.Name)
	if err != nil {
		return nil, err
	}
	ret := make([]string, 0, 32)
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "Name") || strings.HasPrefix(line, "-") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		ret = append(ret, fields[0])
	}
	return ret, nil
}

func (pol *Pool) list() (map[string]VolumeInfo, error) {
	if pol.directory {
		return pol.listFiles()
	}
	_, _ = pol.run("pool-refresh", pol.Name)
	out, err := pol.run("vol-list", "--pool", pol.Name)
	if err != nil {
		return nil, err
	}
	infos := make(map[string]VolumeInfo, 32)
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "Name") || strings.HasPrefix(line, "-") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		name := fields[0]
		path := fields[len(fields)-1]
		infoOut, err := pol.run("vol-info", name, "--pool", pol.Name)
		if err != nil {
			continue
		}
		kv := virsh.ParseKV(infoOut)
		info := VolumeInfo{
			Pool:       pol.Name,
			Name:       name,
			Type:       strings.ToLower(kv["type"]),
			Allocation: virsh.ParseBytes(kv["allocation"]),
			Capacity:   virsh.ParseBytes(kv["capacity"]),
		}
		// vol-info carries no timestamps; the volume path is file-backed for
		// directory pools and for libvirt's default storage, so stat it. A
		// path the host cannot see (iscsi/rbd) simply keeps a zero time.
		if stat, err := os.Lstat(path); err == nil {
			info.ModifiedAt = stat.ModTime()
		}
		infos[path] = info
	}
	return infos, nil
}

func (pol *Pool) List() (map[string]VolumeInfo, error) {
	p, err := LookupPoolByUUIDOrName(pol.Name)
	if err != nil {
		return nil, err
	}
	return p.list()
}

func (pol *Pool) ListByTarget() (map[string]VolumeInfo, error) {
	p, err := LookupPoolByTargetPath(pol.Path)
	if err != nil {
		return nil, err
	}
	return p.list()
}

func ListPools() ([]Pool, error) {
	directoryMu.Lock()
	dirs, err := readDirectories()
	directoryMu.Unlock()
	if err != nil {
		return nil, err
	}
	legacy, err := legacyPools()
	if err != nil && len(dirs) == 0 {
		return nil, err
	}
	pools := make([]Pool, 0, len(dirs)+len(legacy))
	for _, dir := range dirs {
		if !dir.Removed {
			pools = append(pools, dir.pool())
		}
	}
	for _, pool := range legacy {
		if _, managed := dirs[pool.Name]; !managed && pool.Type != "" && !IsISCSIPoolType(pool.Type) {
			pools = append(pools, pool)
		}
	}
	return pools, nil
}

func legacyPools() ([]Pool, error) {
	h, err := GetHyper()
	if err != nil {
		return nil, err
	}
	return h.ListAllPools()
}

func poolStateFromText(text string) StoragePoolState {
	s := strings.ToLower(strings.TrimSpace(text))
	switch {
	case strings.Contains(s, "running"):
		return STORAGE_POOL_RUNNING
	case strings.Contains(s, "building"):
		return STORAGE_POOL_BUILDING
	case strings.Contains(s, "degraded"):
		return STORAGE_POOL_DEGRADED
	case strings.Contains(s, "inaccessible"):
		return STORAGE_POOL_INACCESSIBLE
	default:
		return STORAGE_POOL_INACTIVE
	}
}

func (pol *Pool) GetInfo() (PoolInfo, error) {
	if pol.directory {
		return pol.directoryInfo()
	}
	out, err := pol.run("pool-info", pol.Name)
	if err != nil {
		return PoolInfo{}, err
	}
	kv := virsh.ParseKV(out)
	return PoolInfo{
		State:      poolStateFromText(kv["state"]),
		Capacity:   virsh.ParseBytes(kv["capacity"]),
		Allocation: virsh.ParseBytes(kv["allocation"]),
		Available:  virsh.ParseBytes(kv["available"]),
	}, nil
}

func (pol *Pool) GetXMLDesc(flags uint32) (string, error) {
	if pol.directory {
		return libstar.XML.Encode(&PoolXML{Type: "dir", Name: pol.Name, UUID: pol.UUID, Target: TargetXML{Path: pol.Path}}), nil
	}
	args := []string{"pool-dumpxml", pol.Name}
	if flags != 0 {
		args = append(args, "--inactive")
	}
	out, err := pol.run(args...)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

func (pol *Pool) IsActive() (bool, error) {
	info, err := pol.GetInfo()
	if err != nil {
		return false, err
	}
	return info.State == STORAGE_POOL_RUNNING, nil
}

func (pol *Pool) IsAutostart() (bool, error) {
	if pol.directory {
		directoryMu.Lock()
		defer directoryMu.Unlock()
		dir, err := pol.directoryState()
		return dir.Autostart, err
	}
	out, err := pol.run("pool-info", pol.Name)
	if err != nil {
		return false, err
	}
	val := strings.ToLower(strings.TrimSpace(virsh.ParseKV(out)["autostart"]))
	return val == "yes", nil
}

func (pol *Pool) Start() error {
	if pol.directory {
		return pol.updateDirectory(func(dir *directoryPool) error {
			if _, err := directoryPath(dir.Path); err != nil {
				return err
			}
			dir.Active = true
			return nil
		})
	}
	_, err := pol.run("pool-start", pol.Name)
	return err
}

func (pol *Pool) Destroy() error {
	if pol.directory {
		return pol.updateDirectory(func(dir *directoryPool) error { dir.Active = false; return nil })
	}
	_, err := pol.run("pool-destroy", pol.Name)
	return err
}

func (pol *Pool) Refresh() error {
	if pol.directory {
		_, err := pol.TargetPath()
		return err
	}
	_, err := pol.run("pool-refresh", pol.Name)
	return err
}

func (pol *Pool) SetAutostart(enable bool) error {
	if pol.directory {
		if err := pol.updateDirectory(func(dir *directoryPool) error { dir.Autostart = enable; return nil }); err != nil {
			return err
		}
		_ = pol.DisableHyperAutostart()
		return nil
	}
	var err error
	if enable {
		err = schema.AUTOSTART.Add(schema.AutostartDatastore, pol.Name)
	} else {
		err = schema.AUTOSTART.Remove(schema.AutostartDatastore, pol.Name)
	}
	if err != nil {
		return err
	}
	return pol.DisableHyperAutostart()
}

// DisableHyperAutostart clears libvirt's own autostart flag. The flag is not
// the source of truth anymore; LightStar starts pools itself in order.
func (pol *Pool) DisableHyperAutostart() error {
	_, err := pol.run("pool-autostart", pol.Name, "--disable")
	return err
}

func PoolState2Str(state StoragePoolState) string {
	switch state {
	case STORAGE_POOL_BUILDING:
		return "building"
	case STORAGE_POOL_INACTIVE:
		return "inactive"
	case STORAGE_POOL_RUNNING:
		return "running"
	case STORAGE_POOL_DEGRADED:
		return "degraded"
	case STORAGE_POOL_INACCESSIBLE:
		return "inaccessible"
	default:
		return "unknown"
	}
}
