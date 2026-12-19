package service

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/danieldin95/lightstar/pkg/schema"
)

// Token scopes understood by the v1 API. A token with "admin" may call every
// v1 endpoint; the remaining scopes are checked by the handlers that need
// them.
const (
	ScopeAdmin      = "admin"
	ScopeInstanceRW = "instance:rw"
	ScopeInstanceR  = "instance:r"
	ScopeTemplateR  = "template:r"
	ScopeTemplateRW = "template:rw"
	ScopeImageR     = "image:r"
	ScopeImageRW    = "image:rw"
	ScopeSecretR    = "secret:r"
	ScopeSecretRW   = "secret:rw"

	// Node scopes gate the node-side federation surface that a cluster manager
	// calls. They are deliberately narrow and split by resource and direction,
	// so a read-only service token cannot mutate a node.
	ScopeNodeIdentityR    = "node:identity:r"
	ScopeNodeFactsR       = "node:facts:r"
	ScopeNodeInstancesR   = "node:instances:r"
	ScopeNodeInstancesRW  = "node:instances:rw"
	ScopeNodeNetworksR    = "node:networks:r"
	ScopeNodeNetworksRW   = "node:networks:rw"
	ScopeNodeDatastoresR  = "node:datastores:r"
	ScopeNodeDatastoresRW = "node:datastores:rw"
	ScopeNodeCatalogR     = "node:catalog:r"

	// Cluster scopes gate the manager API (/api/v1/nodes/*,
	// /api/v1/cluster/*). Admin sessions/tokens keep working; scoped tokens
	// used by CI/AI get exactly the direction they need.
	ScopeClusterR  = "cluster:r"
	ScopeClusterRW = "cluster:rw"
	ScopeCatalogR  = "catalog:r"
	ScopeCatalogRW = "catalog:rw"
	ScopeEnvRW     = "env:rw"
	// Manager resource scopes mirror the admin resource permissions for a
	// token owner, while object-level checks limit it to owned (or public)
	// resources. The guest scope covers PolarStar guests (instances).
	ScopeGuestRW   = "guest:rw"
	ScopeNetworkRW = "network:rw"
)

// TokenPlainPrefix marks API tokens so a leaked value is easy to recognise.
const TokenPlainPrefix = "lst_"

var tokenNamePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$`)

var tokenScopes = map[string]struct{}{
	ScopeAdmin:            {},
	ScopeInstanceRW:       {},
	ScopeInstanceR:        {},
	ScopeTemplateR:        {},
	ScopeTemplateRW:       {},
	ScopeImageR:           {},
	ScopeImageRW:          {},
	ScopeSecretR:          {},
	ScopeSecretRW:         {},
	ScopeNodeIdentityR:    {},
	ScopeNodeFactsR:       {},
	ScopeNodeInstancesR:   {},
	ScopeNodeInstancesRW:  {},
	ScopeNodeNetworksR:    {},
	ScopeNodeNetworksRW:   {},
	ScopeNodeDatastoresR:  {},
	ScopeNodeDatastoresRW: {},
	ScopeNodeCatalogR:     {},
	ScopeClusterR:         {},
	ScopeClusterRW:        {},
	ScopeCatalogR:         {},
	ScopeCatalogRW:        {},
	ScopeEnvRW:            {},
	ScopeGuestRW:          {},
	ScopeNetworkRW:        {},
}

// Token permission groups are coarse presets. A token always stores the
// expanded fine-grained scopes, so authorization keeps using HasScope; the
// groups are only a creation/display convenience and are derived from scopes.
const (
	GroupInstanceRead  = "instance-read"
	GroupInstanceWrite = "instance-write"
	GroupCatalogRead   = "catalog-read"
	GroupCatalogWrite  = "catalog-write"

	// GroupNodeService is the node-side federation surface a cluster manager
	// needs: identity/facts, catalog reads, datastore reads/removal, instance
	// and network management, plus the template/image/deploy-key scopes the
	// manager's Catalog proxy uses. It exists for `starctl token create
	// --scope node-service` and the Dashboard preset, which otherwise require
	// enumerating the fine-grained scopes by hand.
	GroupNodeService = "node-service"

	// GroupClusterRead/Write are manager-side presets for CI/AI tokens.
	GroupClusterRead   = "cluster-read"
	GroupClusterWrite  = "cluster-write"
	GroupEnvAutomation = "env-automation"
	// GroupOwnerAdmin grants admin-equivalent resource scopes (catalog,
	// images, guests and networks) while the manager's ownership checks keep
	// it limited to resources owned by the token owner (plus public reads).
	GroupOwnerAdmin = "owner-admin"
)

// Deprecated: the original identifiers are still accepted as aliases so API
// clients, CLI scripts and docs written before the rename keep working.
const (
	GroupCIRead     = GroupInstanceRead
	GroupCIWrite    = GroupInstanceWrite
	GroupAdminRead  = GroupCatalogRead
	GroupAdminWrite = GroupCatalogWrite
)

// scopeGroupOrder is the canonical ordering used for expansion and for the
// groups reported by the API.
var scopeGroupOrder = []string{
	GroupInstanceRead, GroupInstanceWrite, GroupCatalogRead, GroupCatalogWrite, GroupNodeService,
	GroupClusterRead, GroupClusterWrite, GroupEnvAutomation, GroupOwnerAdmin,
}

var scopeGroups = map[string][]string{
	GroupInstanceRead:  {ScopeInstanceR},
	GroupInstanceWrite: {ScopeInstanceRW},
	GroupCatalogRead:   {ScopeTemplateR, ScopeImageR, ScopeSecretR},
	GroupCatalogWrite:  {ScopeTemplateRW, ScopeImageRW, ScopeSecretRW},
	GroupNodeService: {
		ScopeNodeIdentityR,
		ScopeNodeFactsR,
		ScopeNodeInstancesR,
		ScopeNodeInstancesRW,
		ScopeNodeNetworksR,
		ScopeNodeNetworksRW,
		ScopeNodeDatastoresR,
		ScopeNodeDatastoresRW,
		ScopeNodeCatalogR,
		// The manager proxies Catalog tabs (templates, images, deploy keys)
		// through the node service token, so the node-service preset carries
		// the matching catalog scopes as well.
		ScopeTemplateR,
		ScopeTemplateRW,
		ScopeImageR,
		ScopeImageRW,
		ScopeSecretR,
		ScopeSecretRW,
	},
	GroupClusterRead:   {ScopeClusterR},
	GroupClusterWrite:  {ScopeClusterR, ScopeClusterRW},
	GroupEnvAutomation: {ScopeCatalogR, ScopeEnvRW},
	GroupOwnerAdmin:    {ScopeCatalogRW, ScopeImageRW, ScopeGuestRW, ScopeNetworkRW},
}

// legacyScopeGroupAliases maps the pre-rename identifiers to the canonical
// capability names. They are accepted anywhere a group is accepted, but the
// groups returned by the API always use the canonical names.
var legacyScopeGroupAliases = map[string]string{
	"ci-read":     GroupInstanceRead,
	"ci-write":    GroupInstanceWrite,
	"admin-read":  GroupCatalogRead,
	"admin-write": GroupCatalogWrite,
}

// resolveScopeGroup maps a canonical or legacy group name to its preset.
func resolveScopeGroup(name string) (string, []string, bool) {
	if canonical, ok := legacyScopeGroupAliases[name]; ok {
		name = canonical
	}
	scopes, ok := scopeGroups[name]
	return name, scopes, ok
}

// IsScopeGroup reports whether name is a token permission group, including its
// legacy identifier.
func IsScopeGroup(name string) bool {
	_, _, ok := resolveScopeGroup(name)
	return ok
}

// ScopeGroupScopes returns the fine-grained scopes a permission group grants.
// A legacy identifier resolves to the same preset.
func ScopeGroupScopes(name string) []string {
	_, scopes, ok := resolveScopeGroup(name)
	if !ok {
		return nil
	}
	return append([]string{}, scopes...)
}

// ScopeGroupNames returns every permission group in canonical order.
func ScopeGroupNames() []string {
	return append([]string{}, scopeGroupOrder...)
}

// GroupsForScopes derives the permission groups whose complete scope set is
// present in scopes. Tokens created with fine-grained scopes therefore still
// report the matching coarse presets.
func GroupsForScopes(scopes []string) []string {
	if len(scopes) == 0 {
		return nil
	}
	have := make(map[string]struct{}, len(scopes))
	for _, scope := range scopes {
		have[scope] = struct{}{}
	}
	groups := make([]string, 0, len(scopeGroupOrder))
	for _, name := range scopeGroupOrder {
		complete := true
		for _, scope := range scopeGroups[name] {
			if _, ok := have[scope]; !ok {
				complete = false
				break
			}
		}
		if complete {
			groups = append(groups, name)
		}
	}
	return groups
}

// Tokens persists API tokens by the sha256 of the plaintext value. The
// plaintext is only ever returned by Create.
type Tokens struct {
	Lock   sync.RWMutex
	File   string
	Tokens map[string]*schema.Token `json:"tokens"`
	dirty  bool
}

// HashToken returns the lookup key for a plaintext token.
func HashToken(plain string) string {
	sum := sha256.Sum256([]byte(plain))
	return hex.EncodeToString(sum[:])
}

func (t *Tokens) ensureLocked() {
	if t.Tokens == nil {
		t.Tokens = make(map[string]*schema.Token)
	}
}

func (t *Tokens) pruneLocked() {
	for hash, token := range t.Tokens {
		if token == nil || token.User == "" || token.Name == "" {
			delete(t.Tokens, hash)
			continue
		}
		if token.Expires == "" {
			continue
		}
		expires, err := time.Parse(time.RFC3339, token.Expires)
		if err != nil || !time.Now().Before(expires) {
			delete(t.Tokens, hash)
			t.dirty = true
		}
	}
}

func (t *Tokens) Load(file string) error {
	t.Lock.Lock()
	defer t.Lock.Unlock()
	t.File = file
	t.Tokens = make(map[string]*schema.Token)
	data, err := os.ReadFile(file)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if err := json.Unmarshal(data, &t.Tokens); err != nil {
		t.Tokens = make(map[string]*schema.Token)
		return err
	}
	t.ensureLocked()
	t.pruneLocked()
	return nil
}

func (t *Tokens) Save() error {
	t.Lock.Lock()
	defer t.Lock.Unlock()
	if !t.dirty || t.File == "" {
		return nil
	}
	if err := savePrivateJSON(t.File, t.Tokens); err != nil {
		return err
	}
	t.dirty = false
	return nil
}

// NormalizeScopes validates the requested scopes and applies the default.
// Groups and legacy aliases expand to fine-grained scopes. Groups and scopes
// may be mixed and duplicates are dropped in input order.
func NormalizeScopes(scopes []string) ([]string, error) {
	out := make([]string, 0, len(scopes))
	seen := make(map[string]struct{}, len(scopes))
	appendScope := func(scope string) {
		if _, dup := seen[scope]; dup {
			return
		}
		seen[scope] = struct{}{}
		out = append(out, scope)
	}
	for _, raw := range scopes {
		value := strings.TrimSpace(raw)
		if value == "" {
			continue
		}
		if _, group, ok := resolveScopeGroup(value); ok {
			for _, scope := range group {
				appendScope(scope)
			}
			continue
		}
		if _, ok := tokenScopes[value]; !ok {
			return nil, fmt.Errorf("unknown scope %q", value)
		}
		appendScope(value)
	}
	if len(out) == 0 {
		return []string{ScopeInstanceRW}, nil
	}
	return out, nil
}

// NormalizeScopesForRole validates token scopes for the process role. Cluster
// scopes only make sense on PolarStar; node scopes only make sense on a
// LightStar node. Keeping the split here stops a node token from advertising a
// permission it can never exercise, and stops a manager token from carrying
// credentials for a node it does not manage.
func NormalizeScopesForRole(scopes []string, manager bool) ([]string, error) {
	raw := make([]string, 0, len(scopes))
	for _, scope := range scopes {
		if strings.TrimSpace(scope) != "" {
			raw = append(raw, scope)
		}
	}
	if len(raw) == 0 {
		if manager {
			return []string{ScopeClusterR}, nil
		}
		return []string{ScopeInstanceRW}, nil
	}
	out, err := NormalizeScopes(raw)
	if err != nil {
		return nil, err
	}
	if err := ValidateTokenScopesForRole(out, manager); err != nil {
		return nil, err
	}
	return out, nil
}

// ValidateTokenScopesForOwner restricts an expanded token by the role of the
// account that owns it. Guest accounts may hold only the manager presets
// cluster-read (cluster:r), env-automation (catalog:r, env:rw) and owner-admin
// (catalog:rw, image:rw, guest:rw, network:rw) plus their fine-grained
// subsets; the cluster:rw and admin scopes are reserved for tokens owned by
// administrator accounts. The check is listener independent: guest tokens can
// never carry admin, and cluster:rw is manager-only anyway.
func ValidateTokenScopesForOwner(ownerType string, scopes []string) error {
	if strings.TrimSpace(ownerType) != "guest" {
		return nil
	}
	for _, scope := range scopes {
		switch strings.TrimSpace(scope) {
		case ScopeAdmin:
			return fmt.Errorf("guest-owned tokens cannot carry the admin scope")
		case ScopeClusterRW:
			return fmt.Errorf("guest-owned tokens cannot carry the cluster:rw scope; cluster-write is limited to administrator-owned tokens")
		}
	}
	return nil
}

// ValidateTokenScopesForRole checks an expanded token against a listener.
// The embedded manager and the node share a token and session store.
func ValidateTokenScopesForRole(scopes []string, manager bool) error {
	for _, scope := range scopes {
		if scope == ScopeAdmin {
			continue
		}
		// Image scopes are shared: the node manages images, and the manager's
		// owner-scoped resource tokens use image:rw for image operations.
		shared := scope == ScopeImageR || scope == ScopeImageRW
		managerScope := shared || scope == ScopeClusterR || scope == ScopeClusterRW ||
			scope == ScopeCatalogR || scope == ScopeCatalogRW || scope == ScopeEnvRW ||
			scope == ScopeGuestRW || scope == ScopeNetworkRW
		if manager && !managerScope {
			return fmt.Errorf("scope %q is node-only; create that token on a LightStar node", scope)
		}
		if !manager && managerScope && !shared {
			return fmt.Errorf("scope %q is manager-only; create that token on PolarStar", scope)
		}
	}
	return nil
}

// Create stores a new token and returns it together with its plaintext value.
func (t *Tokens) Create(name, user string, scopes []string, expires time.Time) (schema.Token, string, error) {
	name = strings.TrimSpace(name)
	if !tokenNamePattern.MatchString(name) {
		return schema.Token{}, "", fmt.Errorf("a valid token name is required")
	}
	if user == "" {
		return schema.Token{}, "", fmt.Errorf("token owner is required")
	}
	scopes, err := NormalizeScopes(scopes)
	if err != nil {
		return schema.Token{}, "", err
	}
	plain, err := NewToken()
	if err != nil {
		return schema.Token{}, "", err
	}
	plain = TokenPlainPrefix + plain
	hash := HashToken(plain)
	now := time.Now().Format(time.RFC3339)

	t.Lock.Lock()
	defer t.Lock.Unlock()
	t.ensureLocked()
	id := ""
	for {
		id, err = NewToken()
		if err != nil {
			return schema.Token{}, "", err
		}
		id = id[:16]
		exists := false
		for _, token := range t.Tokens {
			if token != nil && token.Id == id {
				exists = true
				break
			}
		}
		if !exists {
			break
		}
	}
	token := &schema.Token{
		Id:        id,
		Name:      name,
		User:      user,
		Scopes:    scopes,
		Hash:      hash,
		CreatedAt: now,
	}
	if !expires.IsZero() {
		token.Expires = expires.Format(time.RFC3339)
	}
	t.Tokens[hash] = token
	if err := savePrivateJSON(t.File, t.Tokens); err != nil {
		delete(t.Tokens, hash)
		return schema.Token{}, "", err
	}
	t.dirty = false
	copy := *token
	copy.Scopes = append([]string{}, token.Scopes...)
	return copy, plain, nil
}

// copyLocked returns a deep copy of a stored token. The caller must hold the
// lock.
func copyLocked(token *schema.Token) schema.Token {
	copy := *token
	copy.Scopes = append([]string{}, token.Scopes...)
	return copy
}

// liveLocked reports whether a stored token may still be used, pruning it when
// it expired. The caller must hold the write lock.
func (t *Tokens) liveLocked(hash string, token *schema.Token) bool {
	if token == nil || token.User == "" || token.Name == "" {
		delete(t.Tokens, hash)
		t.dirty = true
		return false
	}
	if token.Expires == "" {
		return true
	}
	expires, err := time.Parse(time.RFC3339, token.Expires)
	if err != nil || !time.Now().Before(expires) {
		delete(t.Tokens, hash)
		t.dirty = true
		return false
	}
	return true
}

// touchLocked records when a token was used. Updates are throttled so a busy
// token does not rewrite tokens.json on every request. The caller must hold the
// write lock.
func (t *Tokens) touchLocked(token *schema.Token) {
	if last, err := time.Parse(time.RFC3339, token.LastUsed); err == nil && time.Since(last) <= time.Minute {
		return
	}
	token.LastUsed = time.Now().Format(time.RFC3339)
	t.dirty = true
}

// Get resolves a plaintext token. Expired tokens are rejected and pruned.
func (t *Tokens) Get(plain string) (schema.Token, bool) {
	if !strings.HasPrefix(plain, TokenPlainPrefix) {
		return schema.Token{}, false
	}
	hash := HashToken(plain)
	t.Lock.Lock()
	defer t.Lock.Unlock()
	token := t.Tokens[hash]
	if !t.liveLocked(hash, token) {
		return schema.Token{}, false
	}
	t.touchLocked(token)
	return copyLocked(token), true
}

// GetByID resolves a live token by its metadata id. It is used to revalidate
// token-backed sessions on every request: a revoked or expired token makes the
// session unusable immediately.
func (t *Tokens) GetByID(id string) (schema.Token, bool) {
	id = strings.TrimSpace(id)
	if id == "" {
		return schema.Token{}, false
	}
	t.Lock.Lock()
	defer t.Lock.Unlock()
	for hash, token := range t.Tokens {
		if token == nil || token.Id != id {
			continue
		}
		if !t.liveLocked(hash, token) {
			return schema.Token{}, false
		}
		t.touchLocked(token)
		return copyLocked(token), true
	}
	return schema.Token{}, false
}

// Del revokes a token by id and reports whether it existed.
func (t *Tokens) Del(id string) (bool, error) {
	t.Lock.Lock()
	defer t.Lock.Unlock()
	for hash, token := range t.Tokens {
		if token != nil && token.Id == id {
			delete(t.Tokens, hash)
			if err := savePrivateJSON(t.File, t.Tokens); err != nil {
				t.Tokens[hash] = token
				return false, err
			}
			return true, nil
		}
	}
	return false, nil
}

// DelByUser revokes every token owned by user, for example when the account is
// deleted. The whole set is persisted in one write and restored on failure.
func (t *Tokens) DelByUser(user string) (int, error) {
	user = strings.TrimSpace(user)
	if user == "" {
		return 0, nil
	}
	t.Lock.Lock()
	defer t.Lock.Unlock()
	removed := make(map[string]*schema.Token)
	for hash, token := range t.Tokens {
		if token != nil && token.User == user {
			removed[hash] = token
		}
	}
	if len(removed) == 0 {
		return 0, nil
	}
	for hash := range removed {
		delete(t.Tokens, hash)
	}
	if err := savePrivateJSON(t.File, t.Tokens); err != nil {
		for hash, token := range removed {
			t.Tokens[hash] = token
		}
		return 0, err
	}
	t.dirty = false
	return len(removed), nil
}

// List returns public token metadata, optionally filtered by owner.
func (t *Tokens) List(user string) []schema.ListToken {
	t.Lock.RLock()
	defer t.Lock.RUnlock()
	out := make([]schema.ListToken, 0, len(t.Tokens))
	for _, token := range t.Tokens {
		if token == nil || (user != "" && token.User != user) {
			continue
		}
		public := token.Public()
		public.Groups = GroupsForScopes(token.Scopes)
		out = append(out, public)
	}
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].CreatedAt < out[j].CreatedAt
	})
	return out
}

// Count returns the number of live tokens.
func (t *Tokens) Count() int {
	t.Lock.RLock()
	defer t.Lock.RUnlock()
	return len(t.Tokens)
}
