package service

import (
	"encoding/json"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

// ClusterOwnerRecord binds one cluster guest (node + uuid) to a PolarStar
// account. Ownership is manager-local state: it never travels to the node, so
// the feature works with every node version and does not depend on LightStar
// metadata. The node's own automation owner (used by the node dashboard for
// node-local access rules) is a separate concept.
type ClusterOwnerRecord struct {
	Node      string `json:"node"`
	UUID      string `json:"uuid"`
	Name      string `json:"name,omitempty"`
	Owner     string `json:"owner"`
	UpdatedAt string `json:"updatedAt"`
	UpdatedBy string `json:"updatedBy,omitempty"`
}

// ClusterOwners is the manager-owned owner ledger for cluster guests. It lives
// in <conf>/cluster/owners.json next to the node registry and survives manager
// restarts.
type ClusterOwners struct {
	Lock  sync.RWMutex
	File  string
	Items map[string]ClusterOwnerRecord
}

func clusterOwnerKey(node, uuid string) string {
	return strings.TrimSpace(node) + "\x00" + strings.TrimSpace(uuid)
}

// Load reads cluster/owners.json. A missing file means no ownership assigned
// yet. Records without a node or uuid are ignored instead of poisoning the
// lookup table.
func (o *ClusterOwners) Load(file string) error {
	o.Lock.Lock()
	defer o.Lock.Unlock()
	o.File = file
	o.Items = make(map[string]ClusterOwnerRecord)
	data, err := os.ReadFile(file)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	records := make([]ClusterOwnerRecord, 0, 32)
	if err := json.Unmarshal(data, &records); err != nil {
		return err
	}
	for _, record := range records {
		record.Node = strings.TrimSpace(record.Node)
		record.UUID = strings.TrimSpace(record.UUID)
		record.Owner = strings.TrimSpace(record.Owner)
		if record.Node == "" || record.UUID == "" || record.Owner == "" {
			continue
		}
		o.Items[clusterOwnerKey(record.Node, record.UUID)] = record
	}
	return nil
}

func (o *ClusterOwners) Save() error {
	o.Lock.Lock()
	defer o.Lock.Unlock()
	return o.saveLocked()
}

func (o *ClusterOwners) saveLocked() error {
	if o.File == "" {
		return nil
	}
	records := make([]ClusterOwnerRecord, 0, len(o.Items))
	for _, record := range o.Items {
		records = append(records, record)
	}
	sort.Slice(records, func(i, j int) bool {
		if records[i].Node != records[j].Node {
			return records[i].Node < records[j].Node
		}
		return records[i].UUID < records[j].UUID
	})
	return savePrivateJSON(o.File, records)
}

// Get returns the manager-local owner of one guest.
func (o *ClusterOwners) Get(node, uuid string) (ClusterOwnerRecord, bool) {
	o.Lock.RLock()
	defer o.Lock.RUnlock()
	record, ok := o.Items[clusterOwnerKey(node, uuid)]
	return record, ok
}

// Set records (or clears, when owner is empty) the owner of one guest.
func (o *ClusterOwners) Set(node, uuid, name, owner, actor string) error {
	node = strings.TrimSpace(node)
	uuid = strings.TrimSpace(uuid)
	owner = strings.TrimSpace(owner)
	o.Lock.Lock()
	defer o.Lock.Unlock()
	if o.Items == nil {
		o.Items = make(map[string]ClusterOwnerRecord)
	}
	key := clusterOwnerKey(node, uuid)
	if owner == "" {
		delete(o.Items, key)
		return o.saveLocked()
	}
	o.Items[key] = ClusterOwnerRecord{
		Node:      node,
		UUID:      uuid,
		Name:      strings.TrimSpace(name),
		Owner:     owner,
		UpdatedAt: time.Now().Format(time.RFC3339),
		UpdatedBy: strings.TrimSpace(actor),
	}
	return o.saveLocked()
}

// Del removes the ownership record of one guest, matched by uuid or name.
func (o *ClusterOwners) Del(node, id string) error {
	o.Lock.Lock()
	defer o.Lock.Unlock()
	node = strings.TrimSpace(node)
	id = strings.TrimSpace(id)
	removed := false
	for key, record := range o.Items {
		if record.Node != node {
			continue
		}
		if record.UUID == id || (record.Name != "" && record.Name == id) {
			delete(o.Items, key)
			removed = true
		}
	}
	if !removed {
		return nil
	}
	return o.saveLocked()
}

// List returns a copy of every ownership record.
func (o *ClusterOwners) List() []ClusterOwnerRecord {
	o.Lock.RLock()
	defer o.Lock.RUnlock()
	out := make([]ClusterOwnerRecord, 0, len(o.Items))
	for _, record := range o.Items {
		out = append(out, record)
	}
	return out
}
