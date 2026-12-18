package service

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/danieldin95/lightstar/pkg/libstar"
	"github.com/danieldin95/lightstar/pkg/schema"
)

// clusterNamePattern matches the node names accepted by the cluster registry.
// Node names use the same lowercase, dot, dash and underscore rules as the
// other LightStar resource names.
var clusterNamePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$`)

// nodeDegradedAfter is how long a node may go without a successful probe
// before a failed probe reports it as degraded. A node that never succeeded is
// degraded from its first failure; three consecutive failures make it
// unreachable regardless of this window.
const nodeDegradedAfter = 90 * time.Second

// clusterRecord is the on-disk form of a registered node. The service token is
// sealed with cluster.key; status, version and facts are probe results and are
// deliberately not persisted.
type clusterRecord struct {
	URL         string              `json:"url"`
	Owner       string              `json:"owner,omitempty"`
	NodeID      string              `json:"nodeId,omitempty"`
	AuthType    string              `json:"authType,omitempty"`
	TokenID     string              `json:"tokenId,omitempty"`
	Token       string              `json:"token,omitempty"`
	Username    string              `json:"username,omitempty"`
	Password    string              `json:"password,omitempty"`
	Insecure    bool                `json:"insecure,omitempty"`
	Legacy      bool                `json:"legacy,omitempty"`
	Role        string              `json:"role,omitempty"`
	Tenant      string              `json:"tenant,omitempty"`
	Labels      map[string]string   `json:"labels,omitempty"`
	Capacity    schema.NodeCapacity `json:"capacity,omitempty"`
	Reserved    schema.NodeCapacity `json:"reserved,omitempty"`
	Disabled    bool                `json:"disabled,omitempty"`
	Drain       bool                `json:"drain,omitempty"`
	Maintenance bool                `json:"maintenance,omitempty"`
	Quarantined bool                `json:"quarantined,omitempty"`
	CreatedAt   string              `json:"createdAt,omitempty"`
	UpdatedAt   string              `json:"updatedAt,omitempty"`
}

// Cluster is the manager-side node registry. It owns only cluster metadata:
// nodes, encrypted service tokens, the local node id and the last probe
// observation. Resource state stays with the nodes.
type Cluster struct {
	Lock        sync.RWMutex
	Dir         string
	File        string
	KeyFile     string
	key         []byte
	NodeIDValue string
	Nodes       map[string]*schema.ClusterNode
	facts       map[string]*schema.NodeFacts
	// baseStates remembers the last probe state so clearing a lifecycle flag
	// restores ready/degraded/unreachable instead of guessing. It is derived
	// data: a manager restart re-probes the nodes.
	baseStates map[string]string
}

// Load initializes the registry directory and reads nodes.json. A missing file
// only means no remote nodes are registered yet.
func (c *Cluster) Load(dir string) error {
	c.Lock.Lock()
	defer c.Lock.Unlock()
	c.Dir = dir
	c.File = filepath.Join(dir, "nodes.json")
	c.KeyFile = filepath.Join(dir, "cluster.key")
	c.Nodes = make(map[string]*schema.ClusterNode, 8)
	c.facts = make(map[string]*schema.NodeFacts, 8)
	c.baseStates = make(map[string]string, 8)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	if err := c.loadKeyLocked(); err != nil {
		return err
	}
	if err := c.loadNodeIDLocked(); err != nil {
		return err
	}
	// The node id is the identity a node is registered under, so print it in
	// the startup log: an operator can copy it from `docker logs` instead of
	// reading the private state file or calling the identity endpoint.
	libstar.Info("Cluster.Load local node id %s", c.NodeIDValue)
	data, err := os.ReadFile(c.File)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	records := make(map[string]clusterRecord, 8)
	if err := json.Unmarshal(data, &records); err != nil {
		return fmt.Errorf("parse %s: %w", c.File, err)
	}
	for name, rec := range records {
		if !clusterNamePattern.MatchString(name) || name == schema.LocalNodeName {
			continue
		}
		token := ""
		if rec.Token != "" {
			plain, err := c.openLocked(rec.Token)
			if err != nil {
				libstar.Warn("Cluster.Load %s: token cannot be decrypted: %v", name, err)
				continue
			}
			token = string(plain)
		}
		password := ""
		if rec.Password != "" {
			plain, err := c.openLocked(rec.Password)
			if err != nil {
				libstar.Warn("Cluster.Load %s: password cannot be decrypted: %v", name, err)
				continue
			}
			password = string(plain)
		}
		status := schema.NodeStatus{
			State:       schema.NodeStateUnknown,
			Drain:       rec.Drain,
			Maintenance: rec.Maintenance,
			Quarantined: rec.Quarantined,
		}
		if rec.Disabled {
			status.State = schema.NodeStateDisabled
			status.Message = "disabled by administrator"
		}
		authType := rec.AuthType
		if authType == "" {
			authType = schema.NodeAuthServiceToken
		}
		switch authType {
		case schema.NodeAuthServiceToken:
			if token == "" {
				libstar.Warn("Cluster.Load %s: service token is missing", name)
				continue
			}
		case schema.NodeAuthLegacyBasic:
			if rec.Username == "" || password == "" {
				libstar.Warn("Cluster.Load %s: legacy basic credentials are missing", name)
				continue
			}
		default:
			libstar.Warn("Cluster.Load %s: unknown auth type %q", name, authType)
			continue
		}
		node := &schema.ClusterNode{
			Name:      name,
			Owner:     rec.Owner,
			URL:       strings.TrimRight(rec.URL, "/"),
			NodeID:    rec.NodeID,
			AuthType:  authType,
			TokenID:   rec.TokenID,
			Token:     token,
			Username:  rec.Username,
			Password:  password,
			Insecure:  rec.Insecure,
			Legacy:    rec.Legacy || authType == schema.NodeAuthLegacyBasic,
			Role:      rec.Role,
			Tenant:    rec.Tenant,
			Labels:    rec.Labels,
			Capacity:  rec.Capacity,
			Reserved:  rec.Reserved,
			Disabled:  rec.Disabled,
			Status:    status,
			CreatedAt: rec.CreatedAt,
			UpdatedAt: rec.UpdatedAt,
		}
		c.Nodes[name] = node
		c.baseStates[name] = schema.NodeStateUnknown
		c.applyLifecycleStateLocked(node)
	}
	return nil
}

func (c *Cluster) loadKeyLocked() error {
	data, err := os.ReadFile(c.KeyFile)
	if err == nil && len(data) == 32 {
		c.key = data
		return nil
	}
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return err
	}
	c.key = key
	return writePrivateFile(c.KeyFile, key)
}

func (c *Cluster) loadNodeIDLocked() error {
	file := filepath.Join(c.Dir, "node-id")
	if data, err := os.ReadFile(file); err == nil {
		if value := strings.TrimSpace(string(data)); value != "" {
			c.NodeIDValue = value
			return nil
		}
	}
	raw := make([]byte, 8)
	if _, err := rand.Read(raw); err != nil {
		return err
	}
	c.NodeIDValue = "nid-" + hex.EncodeToString(raw)
	return writePrivateFile(file, []byte(c.NodeIDValue+"\n"))
}

func (c *Cluster) sealLocked(plain string) (string, error) {
	block, err := aes.NewCipher(c.key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	out := append(nonce, gcm.Seal(nil, nonce, []byte(plain), nil)...)
	return base64.StdEncoding.EncodeToString(out), nil
}

func (c *Cluster) openLocked(sealed string) ([]byte, error) {
	raw, err := base64.StdEncoding.DecodeString(sealed)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(c.key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	if len(raw) < gcm.NonceSize() {
		return nil, fmt.Errorf("encrypted token is truncated")
	}
	return gcm.Open(nil, raw[:gcm.NonceSize()], raw[gcm.NonceSize():], nil)
}

func (c *Cluster) saveLocked() error {
	records := make(map[string]clusterRecord, len(c.Nodes))
	for name, node := range c.Nodes {
		sealed := ""
		if node.Token != "" {
			value, err := c.sealLocked(node.Token)
			if err != nil {
				return err
			}
			sealed = value
		}
		sealedPassword := ""
		if node.Password != "" {
			value, err := c.sealLocked(node.Password)
			if err != nil {
				return err
			}
			sealedPassword = value
		}
		records[name] = clusterRecord{
			URL:         node.URL,
			Owner:       node.Owner,
			NodeID:      node.NodeID,
			AuthType:    node.AuthType,
			TokenID:     node.TokenID,
			Token:       sealed,
			Username:    node.Username,
			Password:    sealedPassword,
			Insecure:    node.Insecure,
			Legacy:      node.Legacy,
			Role:        node.Role,
			Tenant:      node.Tenant,
			Labels:      node.Labels,
			Capacity:    node.Capacity,
			Reserved:    node.Reserved,
			Disabled:    node.Disabled,
			Drain:       node.Status.Drain,
			Maintenance: node.Status.Maintenance,
			Quarantined: node.Status.Quarantined,
			CreatedAt:   node.CreatedAt,
			UpdatedAt:   node.UpdatedAt,
		}
	}
	return savePrivateJSON(c.File, records)
}

// Save flushes the registry to disk.
func (c *Cluster) Save() error {
	c.Lock.Lock()
	defer c.Lock.Unlock()
	return c.saveLocked()
}

// NodeID returns the stable identity of the local node.
func (c *Cluster) NodeID() string {
	c.Lock.RLock()
	defer c.Lock.RUnlock()
	return c.NodeIDValue
}

// Add registers a remote node. Names are immutable and the local node cannot be
// registered as a remote peer.
func (c *Cluster) Add(node schema.ClusterNode) error {
	if node.AuthType == "" {
		node.AuthType = schema.NodeAuthServiceToken
	}
	if err := validateClusterNode(&node, true, true); err != nil {
		return err
	}
	c.Lock.Lock()
	defer c.Lock.Unlock()
	if _, ok := c.Nodes[node.Name]; ok {
		return fmt.Errorf("node %q already exists", node.Name)
	}
	if other := c.urlConflictLocked(node.URL, ""); other != "" {
		return fmt.Errorf("node url is already registered as %q", other)
	}
	node.NodeID = ""
	node.Legacy = node.AuthType == schema.NodeAuthLegacyBasic
	node.Status = schema.NodeStatus{State: schema.NodeStateUnknown}
	now := time.Now().Format(time.RFC3339)
	node.CreatedAt = now
	node.UpdatedAt = now
	c.Nodes[node.Name] = &node
	c.baseStates[node.Name] = schema.NodeStateUnknown
	c.applyLifecycleStateLocked(&node)
	if err := c.saveLocked(); err != nil {
		delete(c.Nodes, node.Name)
		delete(c.baseStates, node.Name)
		return err
	}
	return nil
}

// Update changes url, token or labels. An empty token keeps the stored one and
// the node name is immutable.
func (c *Cluster) Update(name string, patch schema.ClusterNode) error {
	if name == schema.LocalNodeName {
		return fmt.Errorf("the local node cannot be modified")
	}
	c.Lock.Lock()
	defer c.Lock.Unlock()
	old, ok := c.Nodes[name]
	if !ok {
		return fmt.Errorf("node %q not found", name)
	}
	candidate := *old
	if strings.TrimSpace(patch.Owner) != "" {
		candidate.Owner = strings.TrimSpace(patch.Owner)
	}
	candidate.Labels = old.Labels
	candidate.Disabled = old.Disabled
	candidate.NodeID = old.NodeID
	if strings.TrimSpace(patch.URL) != "" {
		candidate.URL = strings.TrimRight(strings.TrimSpace(patch.URL), "/")
	}
	if patch.Token != "" {
		candidate.Token = strings.TrimSpace(patch.Token)
	}
	if patch.TokenID != "" {
		candidate.TokenID = patch.TokenID
	}
	if patch.Labels != nil {
		candidate.Labels = patch.Labels
	}
	if patch.AuthType != "" {
		candidate.AuthType = patch.AuthType
	}
	if patch.Username != "" {
		candidate.Username = patch.Username
	}
	if patch.Password != "" {
		candidate.Password = patch.Password
	}
	if patch.Role != "" {
		candidate.Role = patch.Role
	}
	if patch.Tenant != "" {
		candidate.Tenant = patch.Tenant
	}
	if patch.Capacity != (schema.NodeCapacity{}) {
		candidate.Capacity = patch.Capacity
	}
	if patch.Reserved != (schema.NodeCapacity{}) {
		candidate.Reserved = patch.Reserved
	}
	if candidate.AuthType == schema.NodeAuthLegacyBasic {
		candidate.Legacy = true
	}
	candidate.Name = name
	if err := validateClusterNode(&candidate, true, patch.URL != ""); err != nil {
		return err
	}
	if other := c.urlConflictLocked(candidate.URL, name); other != "" {
		return fmt.Errorf("node url is already registered as %q", other)
	}
	candidate.UpdatedAt = time.Now().Format(time.RFC3339)
	c.Nodes[name] = &candidate
	if err := c.saveLocked(); err != nil {
		c.Nodes[name] = old
		return err
	}
	return nil
}

// SetInsecure changes per-node TLS verification. The change persists in the
// registry and applies to the next probe/proxy call.
func (c *Cluster) SetInsecure(name string, insecure bool) error {
	if name == schema.LocalNodeName {
		return fmt.Errorf("the local node cannot be modified")
	}
	c.Lock.Lock()
	defer c.Lock.Unlock()
	node, ok := c.Nodes[name]
	if !ok {
		return fmt.Errorf("node %q not found", name)
	}
	if node.Insecure == insecure {
		return nil
	}
	old := *node
	node.Insecure = insecure
	node.UpdatedAt = time.Now().Format(time.RFC3339)
	if err := c.saveLocked(); err != nil {
		*node = old
		return err
	}
	return nil
}

// SetAuth switches a node between a service token and legacy Basic
// credentials. Empty username/password keep their stored values.
func (c *Cluster) SetAuth(name, authType, username, password string) error {
	if name == schema.LocalNodeName {
		return fmt.Errorf("the local node cannot be modified")
	}
	c.Lock.Lock()
	defer c.Lock.Unlock()
	node, ok := c.Nodes[name]
	if !ok {
		return fmt.Errorf("node %q not found", name)
	}
	candidate := *node
	authType = strings.TrimSpace(authType)
	if authType != "" {
		candidate.AuthType = authType
	}
	if strings.TrimSpace(username) != "" {
		candidate.Username = strings.TrimSpace(username)
	}
	if password != "" {
		candidate.Password = password
	}
	if candidate.AuthType == "" {
		candidate.AuthType = schema.NodeAuthServiceToken
	}
	candidate.Legacy = candidate.AuthType == schema.NodeAuthLegacyBasic
	if err := validateClusterNode(&candidate, true, false); err != nil {
		return err
	}
	candidate.UpdatedAt = time.Now().Format(time.RFC3339)
	c.Nodes[name] = &candidate
	if err := c.saveLocked(); err != nil {
		c.Nodes[name] = node
		return err
	}
	return nil
}

// SetLifecycle changes one manager-side lifecycle flag. Probe results keep
// updating the base state, but the reported state is the lifecycle state while
// the flag is set.
func (c *Cluster) SetLifecycle(name, action string, enabled bool) error {
	if name == schema.LocalNodeName {
		return fmt.Errorf("the local node cannot be modified")
	}
	c.Lock.Lock()
	defer c.Lock.Unlock()
	node, ok := c.Nodes[name]
	if !ok {
		return fmt.Errorf("node %q not found", name)
	}
	status := &node.Status
	switch action {
	case "drain":
		status.Drain = enabled
	case "maintenance":
		status.Maintenance = enabled
	case "quarantine":
		status.Quarantined = enabled
	default:
		return fmt.Errorf("unknown lifecycle action %q", action)
	}
	c.applyLifecycleStateLocked(node)
	node.UpdatedAt = time.Now().Format(time.RFC3339)
	if err := c.saveLocked(); err != nil {
		switch action {
		case "drain":
			status.Drain = !enabled
		case "maintenance":
			status.Maintenance = !enabled
		case "quarantine":
			status.Quarantined = !enabled
		}
		c.applyLifecycleStateLocked(node)
		return err
	}
	return nil
}

// applyLifecycleStateLocked derives the reported state from the lifecycle
// flags and the last probe state. The caller holds c.Lock.
func (c *Cluster) applyLifecycleStateLocked(node *schema.ClusterNode) {
	if node.Disabled {
		node.Status.State = schema.NodeStateDisabled
		return
	}
	switch {
	case node.Status.Quarantined:
		node.Status.State = schema.NodeStateQuarantined
	case node.Status.Maintenance:
		node.Status.State = schema.NodeStateMaintenance
	case node.Status.Drain:
		node.Status.State = schema.NodeStateDraining
	default:
		base := c.baseStates[node.Name]
		if base == "" ||
			base == schema.NodeStateDraining ||
			base == schema.NodeStateMaintenance ||
			base == schema.NodeStateQuarantined ||
			base == schema.NodeStateDisabled {
			base = schema.NodeStateUnknown
		}
		node.Status.State = base
	}
}

// urlConflictLocked returns another node that already uses rawURL. The check is
// case-insensitive on the normalized URL so the same listener cannot be
// registered twice under different names.
func (c *Cluster) urlConflictLocked(rawURL, except string) string {
	target := strings.TrimRight(strings.TrimSpace(rawURL), "/")
	for name, node := range c.Nodes {
		if name == except {
			continue
		}
		if strings.EqualFold(strings.TrimRight(node.URL, "/"), target) {
			return name
		}
	}
	return ""
}

// SetNodeID records the stable identity reported by a successful probe. It
// persists the id in nodes.json so duplicate detection survives a manager
// restart; a write failure is logged but does not fail the probe.
func (c *Cluster) SetNodeID(name, nodeID string) {
	c.Lock.Lock()
	defer c.Lock.Unlock()
	node, ok := c.Nodes[name]
	if !ok || node.NodeID == nodeID || nodeID == "" {
		return
	}
	old := node.NodeID
	node.NodeID = nodeID
	if err := c.saveLocked(); err != nil {
		node.NodeID = old
		libstar.Warn("Cluster.SetNodeID %s: %v", name, err)
	}
}

// SetDisabled parks or resumes a registered node. A disabled node stays in the
// registry (URL, token, labels and last facts are kept) but is skipped by the
// probe loop and by aggregated reads until it is enabled again.
func (c *Cluster) SetDisabled(name string, disabled bool) error {
	if name == schema.LocalNodeName {
		return fmt.Errorf("the local node cannot be disabled")
	}
	c.Lock.Lock()
	defer c.Lock.Unlock()
	node, ok := c.Nodes[name]
	if !ok {
		return fmt.Errorf("node %q not found", name)
	}
	if node.Disabled == disabled {
		return nil
	}
	old := *node
	node.Disabled = disabled
	node.UpdatedAt = time.Now().Format(time.RFC3339)
	if disabled {
		node.Status.State = schema.NodeStateDisabled
		node.Status.Message = "disabled by administrator"
	} else {
		node.Status.State = schema.NodeStateUnknown
		node.Status.Message = ""
		c.baseStates[name] = schema.NodeStateUnknown
		c.applyLifecycleStateLocked(node)
	}
	if err := c.saveLocked(); err != nil {
		*node = old
		return err
	}
	return nil
}

// Del removes a registered node. Deleting a missing node is not an error.
func (c *Cluster) Del(name string) error {
	if name == schema.LocalNodeName {
		return fmt.Errorf("the local node cannot be removed")
	}
	c.Lock.Lock()
	defer c.Lock.Unlock()
	old, ok := c.Nodes[name]
	if !ok {
		return nil
	}
	delete(c.Nodes, name)
	delete(c.baseStates, name)
	delete(c.facts, name)
	if err := c.saveLocked(); err != nil {
		c.Nodes[name] = old
		return err
	}
	delete(c.facts, name)
	return nil
}

// Get returns a copy of one registered node.
func (c *Cluster) Get(name string) (schema.ClusterNode, bool) {
	c.Lock.RLock()
	defer c.Lock.RUnlock()
	node, ok := c.Nodes[name]
	if !ok {
		return schema.ClusterNode{}, false
	}
	copy := *node
	copy.Owner = schema.NormalizeOwner(copy.Owner)
	return copy, true
}

// List returns every registered node sorted by name. The local node is not
// part of the registry; callers prepend it.
func (c *Cluster) List() []schema.ClusterNode {
	c.Lock.RLock()
	defer c.Lock.RUnlock()
	items := make([]schema.ClusterNode, 0, len(c.Nodes))
	for _, node := range c.Nodes {
		copy := *node
		copy.Owner = schema.NormalizeOwner(copy.Owner)
		items = append(items, copy)
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].Name < items[j].Name })
	return items
}

// Observe records a successful probe. Status and facts are in-memory derived
// data, so a manager restart simply re-probes.
func (c *Cluster) Observe(name string, status schema.NodeStatus, version schema.Version, capabilities []string, facts *schema.NodeFacts) {
	c.Lock.Lock()
	defer c.Lock.Unlock()
	node, ok := c.Nodes[name]
	if !ok || node.Disabled {
		return
	}
	status.Drain = node.Status.Drain
	status.Maintenance = node.Status.Maintenance
	status.Quarantined = node.Status.Quarantined
	c.baseStates[name] = status.State
	node.Status = status
	node.Version = version
	node.Capabilities = capabilities
	if facts != nil {
		node.Instances = &facts.Instances
		c.facts[name] = facts
	}
	c.applyLifecycleStateLocked(node)
}

// ObserveFailure records a failed probe. The node first becomes degraded, and
// only once it has gone nodeDegradedAfter without a successful probe (or has
// never succeeded at all); a short transient failure keeps the previous state
// so a single missed probe does not flap a healthy node. Three consecutive
// failures make the node unreachable.
func (c *Cluster) ObserveFailure(name string, message string) schema.NodeStatus {
	c.Lock.Lock()
	defer c.Lock.Unlock()
	node, ok := c.Nodes[name]
	if !ok {
		return schema.NodeStatus{State: schema.NodeStateUnknown}
	}
	if node.Disabled {
		return node.Status
	}
	status := &node.Status
	status.ConsecutiveFailures++
	status.Message = message
	if status.ConsecutiveFailures >= 3 {
		status.State = schema.NodeStateUnreachable
		c.baseStates[name] = schema.NodeStateUnreachable
		c.applyLifecycleStateLocked(node)
		return *status
	}
	if status.LastSeenAt == "" {
		// The node has never answered a probe, so even the first failure is a
		// degradation rather than a transient blip.
		status.State = schema.NodeStateDegraded
		c.baseStates[name] = schema.NodeStateDegraded
		c.applyLifecycleStateLocked(node)
		return *status
	}
	lastSeen, err := time.Parse(time.RFC3339, status.LastSeenAt)
	if err != nil || time.Since(lastSeen) >= nodeDegradedAfter {
		status.State = schema.NodeStateDegraded
	} else if status.State == "" {
		status.State = schema.NodeStateReady
	}
	c.baseStates[name] = status.State
	// Otherwise the last successful probe is still fresh: keep the previous
	// state (normally ready) and only record the failure counters/message.
	c.applyLifecycleStateLocked(node)
	return *status
}

// ObserveVersion updates the version/capabilities of a legacy node that has no
// federation facts endpoint. The probe status is managed separately.
func (c *Cluster) ObserveVersion(name string, version schema.Version, capabilities []string) {
	c.Lock.Lock()
	defer c.Lock.Unlock()
	node, ok := c.Nodes[name]
	if !ok {
		return
	}
	node.Version = version
	if capabilities != nil {
		node.Capabilities = capabilities
	}
}

// Facts returns the last successful facts for a node, if any.
func (c *Cluster) Facts(name string) (schema.NodeFacts, bool) {
	c.Lock.RLock()
	defer c.Lock.RUnlock()
	facts, ok := c.facts[name]
	if !ok {
		return schema.NodeFacts{}, false
	}
	return *facts, true
}

func validateClusterNode(node *schema.ClusterNode, requireToken, requireURL bool) error {
	name := strings.TrimSpace(node.Name)
	if !clusterNamePattern.MatchString(name) {
		return fmt.Errorf("node name must be 1-64 letters, digits, dots, underscores or hyphens, starting with a letter or digit")
	}
	if name == schema.LocalNodeName {
		return fmt.Errorf("%q is reserved for the local node", schema.LocalNodeName)
	}
	node.Name = name
	node.URL = strings.TrimRight(strings.TrimSpace(node.URL), "/")
	if requireURL || strings.TrimSpace(node.URL) == "" {
		if node.URL == "" {
			return fmt.Errorf("node url is required")
		}
		if err := validateClusterURL(node.URL); err != nil {
			return err
		}
	}
	if node.AuthType == "" {
		node.AuthType = schema.NodeAuthServiceToken
	}
	switch node.AuthType {
	case schema.NodeAuthServiceToken:
		if requireToken && strings.TrimSpace(node.Token) == "" {
			return fmt.Errorf("node service token is required")
		}
		node.Username, node.Password = "", ""
		node.Legacy = false
	case schema.NodeAuthLegacyBasic:
		if strings.TrimSpace(node.Username) == "" || node.Password == "" {
			return fmt.Errorf("legacy_basic nodes require username and password")
		}
		node.Token, node.TokenID = "", ""
		node.Legacy = true
	default:
		return fmt.Errorf("node auth type must be %q or %q", schema.NodeAuthServiceToken, schema.NodeAuthLegacyBasic)
	}
	if node.Labels != nil {
		labels := make(map[string]string, len(node.Labels))
		for key, value := range node.Labels {
			labels[strings.TrimSpace(key)] = value
		}
		node.Labels = labels
	}
	return nil
}

func writePrivateFile(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".cluster-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if err := f.Chmod(0600); err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func validateClusterURL(raw string) error {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return fmt.Errorf("node url must be http(s)://host[:port]")
	}
	host := strings.TrimSuffix(strings.ToLower(parsed.Hostname()), ".")
	if host == "" {
		return fmt.Errorf("node url must include a host")
	}
	if host == "localhost" || host == "127.0.0.1" || host == "::1" || host == "0.0.0.0" {
		// The local node is served in-process; a remote entry pointing back at
		// the manager would create a probe loop.
		return fmt.Errorf("node url must not point at the local node")
	}
	return nil
}

// SetStatus records a probe state without touching the other observation
// fields. Used for legacy nodes that answer but lack the federation surface.
func (c *Cluster) SetStatus(name string, status schema.NodeStatus) {
	c.Lock.Lock()
	defer c.Lock.Unlock()
	node, ok := c.Nodes[name]
	if !ok {
		return
	}
	status.Drain = node.Status.Drain
	status.Maintenance = node.Status.Maintenance
	status.Quarantined = node.Status.Quarantined
	c.baseStates[name] = status.State
	node.Status = status
	c.applyLifecycleStateLocked(node)
}
