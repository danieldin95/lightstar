package service

import (
	"encoding/json"
	"errors"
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

// ClusterEnvironments is the manager-owned store for cluster environments.
// Node-local Automation environments stay in the node's own Environments store;
// this file only keeps the cluster metadata (owner, state, task, members).
type ClusterEnvironments struct {
	Lock  sync.RWMutex
	File  string
	Items map[string]*schema.ClusterEnvironmentRecord
}

// Load reads cluster/environments.json. A missing file means no managed
// environments yet; interrupted "creating" records are marked failed so a
// manager restart cannot leave the UI showing a phantom in-progress create.
func (e *ClusterEnvironments) Load(file string) error {
	e.Lock.Lock()
	defer e.Lock.Unlock()
	e.File = file
	e.Items = make(map[string]*schema.ClusterEnvironmentRecord)
	data, err := os.ReadFile(file)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	records := make([]*schema.ClusterEnvironmentRecord, 0, 16)
	if err := json.Unmarshal(data, &records); err != nil {
		return err
	}
	interrupted := false
	for _, record := range records {
		if record == nil || strings.TrimSpace(record.Name) == "" {
			continue
		}
		if record.State == "creating" || record.State == "deleting" {
			record.State = "failed"
			if len(record.Networks) > 0 {
				record.State = "partial"
				for i := range record.Members {
					if record.Members[i].State == "creating" {
						record.Members[i].State = "unknown"
					}
				}
			}
			record.Error = "manager restarted before the environment operation finished"
			record.UpdatedAt = time.Now().Format(time.RFC3339)
			interrupted = true
		}
		e.Items[record.Name] = record
	}
	if interrupted {
		_ = e.saveLocked()
	}
	return nil
}

func (e *ClusterEnvironments) Save() error {
	e.Lock.Lock()
	defer e.Lock.Unlock()
	return e.saveLocked()
}

func (e *ClusterEnvironments) saveLocked() error {
	if e.File == "" {
		return nil
	}
	records := make([]*schema.ClusterEnvironmentRecord, 0, len(e.Items))
	for _, record := range e.Items {
		records = append(records, record)
	}
	sort.SliceStable(records, func(i, j int) bool { return records[i].Name < records[j].Name })
	return savePrivateJSON(e.File, records)
}

var (
	ErrVNIConflict  = errors.New("environment VNI is already allocated")
	ErrVNIExhausted = errors.New("no free environment VNI")
)

// The environment record is the allocation ledger. Persisting placement and
// reservation in the same write avoids a crash window between two files.
func (e *ClusterEnvironments) allocateLocked(networks []schema.EnvironmentNetwork) error {
	if len(networks) == 0 {
		return nil
	}
	used := make(map[int]bool)
	for _, item := range e.Items {
		for _, n := range item.Networks {
			used[n.VNI] = true
		}
	}
	for i := range networks {
		n := &networks[i]
		if n.VNI == 0 {
			for id := schema.MinEnvironmentVNI; id <= schema.MaxEnvironmentVNI; id++ {
				if !used[id] {
					n.VNI = id
					break
				}
			}
		}
		if !schema.ValidEnvironmentVNI(n.VNI) {
			return ErrVNIExhausted
		}
		if used[n.VNI] {
			return ErrVNIConflict
		}
		used[n.VNI] = true
	}
	return nil
}

func cloneNetworks(networks []schema.EnvironmentNetwork) []schema.EnvironmentNetwork {
	out := slices.Clone(networks)
	for i := range out {
		out[i].Segments = slices.Clone(out[i].Segments)
	}
	return out
}

func (e *ClusterEnvironments) Add(record schema.ClusterEnvironmentRecord) error {
	e.Lock.Lock()
	defer e.Lock.Unlock()
	if e.Items == nil {
		e.Items = make(map[string]*schema.ClusterEnvironmentRecord)
	}
	if _, exists := e.Items[record.Name]; exists {
		return os.ErrExist
	}
	copy := record
	copy.Networks = cloneNetworks(record.Networks)
	if err := e.allocateLocked(copy.Networks); err != nil {
		return err
	}
	e.Items[record.Name] = &copy
	if err := e.saveLocked(); err != nil {
		delete(e.Items, record.Name)
		return err
	}
	return nil
}

func (e *ClusterEnvironments) Get(name string) (schema.ClusterEnvironmentRecord, bool) {
	e.Lock.RLock()
	defer e.Lock.RUnlock()
	record, ok := e.Items[name]
	if !ok {
		return schema.ClusterEnvironmentRecord{}, false
	}
	copy := *record
	copy.Owner = schema.NormalizeOwner(copy.Owner)
	return copy, true
}

func (e *ClusterEnvironments) List(owner string) []schema.ClusterEnvironmentRecord {
	e.Lock.RLock()
	defer e.Lock.RUnlock()
	out := make([]schema.ClusterEnvironmentRecord, 0, len(e.Items))
	for _, record := range e.Items {
		if owner != "" && schema.NormalizeOwner(record.Owner) != owner {
			continue
		}
		copy := *record
		copy.Owner = schema.NormalizeOwner(copy.Owner)
		out = append(out, copy)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (e *ClusterEnvironments) Update(name string, fn func(*schema.ClusterEnvironmentRecord)) error {
	e.Lock.Lock()
	defer e.Lock.Unlock()
	record, ok := e.Items[name]
	if !ok {
		return os.ErrNotExist
	}
	old := *record
	// Readers hold member snapshots after releasing the store lock. Publish a
	// new slice so a concurrent create or guest removal cannot change one.
	record.Members = slices.Clone(record.Members)
	record.Networks = cloneNetworks(record.Networks)
	fn(record)
	record.UpdatedAt = time.Now().Format(time.RFC3339)
	if err := e.saveLocked(); err != nil {
		*record = old
		return err
	}
	return nil
}

func (e *ClusterEnvironments) Del(name string) (bool, error) {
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

// ensure the directory exists even when the file was never written before.
func (e *ClusterEnvironments) ensureDir() error {
	if e.File == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(e.File), 0700); err != nil {
		libstar.Warn("ClusterEnvironments.ensureDir %s", err)
		return err
	}
	return nil
}
