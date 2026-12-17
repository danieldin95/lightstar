package service

import (
	"encoding/json"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/danieldin95/lightstar/pkg/libstar"
	"github.com/danieldin95/lightstar/pkg/schema"
)

// ErrClusterNetworkVNIExhausted means no free VNI is left for a manager-owned
// VXLAN network.
var ErrClusterNetworkVNIExhausted = errors.New("no free VXLAN VNI")

// ErrClusterNetworkIPExhausted means the network prefix has no free member IP.
var ErrClusterNetworkIPExhausted = errors.New("no free IPv4 address in the VXLAN network")

// ClusterNetworks is the manager-owned store for VXLAN networks. The node
// topology segment API remains the data-plane source of truth; this file keeps
// the allocation record (VNI, remotes, segments and static member IPs).
type ClusterNetworks struct {
	Lock  sync.RWMutex
	File  string
	Items map[string]*schema.ClusterNetworkRecord
}

func (e *ClusterNetworks) Load(file string) error {
	e.Lock.Lock()
	defer e.Lock.Unlock()
	e.File = file
	e.Items = make(map[string]*schema.ClusterNetworkRecord)
	data, err := os.ReadFile(file)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	records := make([]*schema.ClusterNetworkRecord, 0, 16)
	if err := json.Unmarshal(data, &records); err != nil {
		return err
	}
	now := time.Now().Format(time.RFC3339)
	changed := false
	for _, record := range records {
		if record == nil || strings.TrimSpace(record.Name) == "" {
			continue
		}
		if record.ExtraRemotes == nil {
			locals := make(map[string]bool)
			for _, segment := range record.Segments {
				if segment.Local != "" {
					locals[segment.Local] = true
				}
			}
			extras := make([]string, 0, len(record.Remotes))
			for _, remote := range record.Remotes {
				if !locals[remote] {
					extras = append(extras, remote)
				}
			}
			record.ExtraRemotes = extras
		}
		if record.State == "creating" || record.State == "deleting" {
			record.State = "partial"
			record.Error = "manager restarted before the VXLAN network operation finished"
			record.UpdatedAt = now
			changed = true
		}
		e.Items[record.Name] = record
	}
	if changed {
		_ = e.saveLocked()
	}
	return nil
}

func (e *ClusterNetworks) Save() error {
	e.Lock.Lock()
	defer e.Lock.Unlock()
	return e.saveLocked()
}

func (e *ClusterNetworks) saveLocked() error {
	if e.File == "" {
		return nil
	}
	records := make([]*schema.ClusterNetworkRecord, 0, len(e.Items))
	for _, record := range e.Items {
		records = append(records, record)
	}
	sort.SliceStable(records, func(i, j int) bool { return records[i].Name < records[j].Name })
	if err := os.MkdirAll(filepath.Dir(e.File), 0700); err != nil {
		libstar.Warn("ClusterNetworks.ensureDir %s", err)
		return err
	}
	return savePrivateJSON(e.File, records)
}

func cloneClusterNetwork(record *schema.ClusterNetworkRecord) schema.ClusterNetworkRecord {
	out := *record
	out.Remotes = slices.Clone(record.Remotes)
	out.ExtraRemotes = slices.Clone(record.ExtraRemotes)
	out.Segments = slices.Clone(record.Segments)
	out.Allocations = make(map[string]string, len(record.Allocations))
	for key, value := range record.Allocations {
		out.Allocations[key] = value
	}
	return out
}

func (e *ClusterNetworks) Add(record schema.ClusterNetworkRecord) error {
	e.Lock.Lock()
	defer e.Lock.Unlock()
	if e.Items == nil {
		e.Items = make(map[string]*schema.ClusterNetworkRecord)
	}
	if _, exists := e.Items[record.Name]; exists {
		return os.ErrExist
	}
	for _, item := range e.Items {
		if item.VNI == record.VNI {
			return ErrVNIConflict
		}
	}
	if !schema.ValidEnvironmentVNI(record.VNI) {
		return ErrClusterNetworkVNIExhausted
	}
	copied := cloneClusterNetwork(&record)
	if copied.Allocations == nil {
		copied.Allocations = make(map[string]string)
	}
	e.Items[record.Name] = &copied
	if err := e.saveLocked(); err != nil {
		delete(e.Items, record.Name)
		return err
	}
	return nil
}

func (e *ClusterNetworks) Get(name string) (schema.ClusterNetworkRecord, bool) {
	e.Lock.RLock()
	defer e.Lock.RUnlock()
	record, ok := e.Items[name]
	if !ok {
		return schema.ClusterNetworkRecord{}, false
	}
	return cloneClusterNetwork(record), true
}

func (e *ClusterNetworks) List() []schema.ClusterNetworkRecord {
	e.Lock.RLock()
	defer e.Lock.RUnlock()
	out := make([]schema.ClusterNetworkRecord, 0, len(e.Items))
	for _, record := range e.Items {
		out = append(out, cloneClusterNetwork(record))
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (e *ClusterNetworks) Update(name string, fn func(*schema.ClusterNetworkRecord)) error {
	e.Lock.Lock()
	defer e.Lock.Unlock()
	record, ok := e.Items[name]
	if !ok {
		return os.ErrNotExist
	}
	old := *record
	copied := cloneClusterNetwork(record)
	fn(&copied)
	copied.UpdatedAt = time.Now().Format(time.RFC3339)
	if err := e.saveLocked(); err != nil {
		*record = old
		return err
	}
	*record = copied
	return nil
}

func (e *ClusterNetworks) Del(name string) (bool, error) {
	e.Lock.Lock()
	defer e.Lock.Unlock()
	record, ok := e.Items[name]
	if !ok {
		return false, nil
	}
	delete(e.Items, name)
	if err := e.saveLocked(); err != nil {
		e.Items[name] = record
		return false, err
	}
	return true, nil
}

// AllocateIP reserves the next free static member address in a network prefix.
// The first host (.1) is kept as the conventional gateway and the broadcast
// address is never allocated. The key is normally "<environment>/<member>".
func (e *ClusterNetworks) AllocateIP(name, key string) (string, error) {
	e.Lock.Lock()
	defer e.Lock.Unlock()
	record, ok := e.Items[name]
	if !ok {
		return "", os.ErrNotExist
	}
	prefix, err := schema.EnvironmentPrefix(record.Prefix, record.MTU)
	if err != nil {
		return "", err
	}
	if ip, exists := record.Allocations[key]; exists {
		return ip, nil
	}
	used := make(map[string]bool, len(record.Allocations))
	for _, ip := range record.Allocations {
		used[ip] = true
	}
	var chosen netip.Addr
	for addr := prefix.Addr().Next().Next(); prefix.Contains(addr.Next()); addr = addr.Next() {
		if used[addr.String()] {
			continue
		}
		chosen = addr
		break
	}
	if !chosen.IsValid() {
		return "", ErrClusterNetworkIPExhausted
	}
	if record.Allocations == nil {
		record.Allocations = make(map[string]string)
	}
	record.Allocations[key] = chosen.String()
	record.UpdatedAt = time.Now().Format(time.RFC3339)
	if err := e.saveLocked(); err != nil {
		delete(record.Allocations, key)
		return "", err
	}
	return chosen.String(), nil
}

// ReleaseEnv frees every static IP reserved for one environment.
func (e *ClusterNetworks) ReleaseEnv(name, environment string) error {
	e.Lock.Lock()
	defer e.Lock.Unlock()
	record, ok := e.Items[name]
	if !ok {
		return os.ErrNotExist
	}
	prefix := environment + "/"
	removed := false
	for key := range record.Allocations {
		if strings.HasPrefix(key, prefix) {
			delete(record.Allocations, key)
			removed = true
		}
	}
	if !removed {
		return nil
	}
	record.UpdatedAt = time.Now().Format(time.RFC3339)
	return e.saveLocked()
}
