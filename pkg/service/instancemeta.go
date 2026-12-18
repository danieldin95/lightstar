package service

import (
	"encoding/json"
	"os"
	"sort"
	"sync"
	"time"

	"github.com/danieldin95/lightstar/pkg/schema"
)

// InstanceMeta is the lightstar-owned metadata of one guest. It is kept apart
// from the libvirt domain XML so that an operator editing XML by hand does not
// silently drop labels or ownership.
type InstanceMeta struct {
	Name       string             `json:"name"`
	Labels     map[string]string  `json:"labels,omitempty"`
	Owner      string             `json:"owner,omitempty"`
	CreatedAt  string             `json:"createdAt,omitempty"`
	UpdatedAt  string             `json:"updatedAt,omitempty"`
	SSHAddress *schema.SSHAddress `json:"sshAddress,omitempty"`
	// Lifecycle is schema.LifecycleEphemeral or LifecyclePersistent. Older
	// records leave it empty, which reads as the default ephemeral guest.
	Lifecycle string `json:"lifecycle,omitempty"`
	// ExpiresAt is the RFC3339 instant the janitor may reclaim the guest; an
	// empty value never expires.
	ExpiresAt string `json:"expiresAt,omitempty"`
}

func (m InstanceMeta) Clone() InstanceMeta {
	copy := m
	copy.Owner = schema.NormalizeOwner(copy.Owner)
	if m.Labels != nil {
		copy.Labels = make(map[string]string, len(m.Labels))
		for key, value := range m.Labels {
			copy.Labels[key] = value
		}
	}
	if m.SSHAddress != nil {
		address := *m.SSHAddress
		copy.SSHAddress = &address
	}
	return copy
}

// InstanceMetas persists per-guest automation metadata in instances.json.
type InstanceMetas struct {
	Lock      sync.RWMutex
	File      string
	Instances map[string]*InstanceMeta `json:"instances"`
}

func (m *InstanceMetas) Load(file string) error {
	m.Lock.Lock()
	defer m.Lock.Unlock()
	m.File = file
	m.Instances = make(map[string]*InstanceMeta)
	data, err := os.ReadFile(file)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if err := json.Unmarshal(data, &m.Instances); err != nil {
		m.Instances = make(map[string]*InstanceMeta)
		return err
	}
	if m.Instances == nil {
		m.Instances = make(map[string]*InstanceMeta)
	}
	return nil
}

func (m *InstanceMetas) Save() error {
	m.Lock.Lock()
	defer m.Lock.Unlock()
	if m.File == "" {
		return nil
	}
	return savePrivateJSON(m.File, m.Instances)
}

// Set stores metadata and persists it. The caller normally passes the
// creation time once and leaves it untouched on later updates.
func (m *InstanceMetas) Set(meta InstanceMeta) error {
	if meta.Name == "" {
		return nil
	}
	m.Lock.Lock()
	defer m.Lock.Unlock()
	if m.Instances == nil {
		m.Instances = make(map[string]*InstanceMeta)
	}
	now := time.Now().Format(time.RFC3339)
	meta.UpdatedAt = now
	if meta.CreatedAt == "" {
		if old := m.Instances[meta.Name]; old != nil && old.CreatedAt != "" {
			meta.CreatedAt = old.CreatedAt
		} else {
			meta.CreatedAt = now
		}
	}
	copy := meta.Clone()
	m.Instances[meta.Name] = &copy
	if err := savePrivateJSON(m.File, m.Instances); err != nil {
		return err
	}
	return nil
}

func (m *InstanceMetas) Get(name string) (InstanceMeta, bool) {
	m.Lock.RLock()
	defer m.Lock.RUnlock()
	meta := m.Instances[name]
	if meta == nil {
		return InstanceMeta{}, false
	}
	return meta.Clone(), true
}

func (m *InstanceMetas) Del(name string) error {
	m.Lock.Lock()
	defer m.Lock.Unlock()
	if _, ok := m.Instances[name]; !ok {
		return nil
	}
	delete(m.Instances, name)
	return savePrivateJSON(m.File, m.Instances)
}

func (m *InstanceMetas) List() []InstanceMeta {
	m.Lock.RLock()
	defer m.Lock.RUnlock()
	out := make([]InstanceMeta, 0, len(m.Instances))
	for _, meta := range m.Instances {
		if meta != nil {
			out = append(out, meta.Clone())
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Apply copies the owned metadata fields onto a guest representation.
func (m InstanceMeta) Apply(inst *schema.Instance) {
	if inst == nil {
		return
	}
	if len(m.Labels) > 0 {
		inst.Labels = make(map[string]string, len(m.Labels))
		for key, value := range m.Labels {
			inst.Labels[key] = value
		}
	}
	inst.Owner = schema.NormalizeOwner(m.Owner)
	inst.CreatedAt = m.CreatedAt
	inst.Lifecycle = m.Lifecycle
	if inst.Lifecycle == "" {
		inst.Lifecycle = schema.LifecycleEphemeral
	}
	inst.ExpiresAt = m.ExpiresAt
}
