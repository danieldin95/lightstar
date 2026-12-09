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
)

// TokenPlainPrefix marks API tokens so a leaked value is easy to recognise.
const TokenPlainPrefix = "lst_"

var tokenNamePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$`)

var tokenScopes = map[string]struct{}{
	ScopeAdmin:      {},
	ScopeInstanceRW: {},
	ScopeInstanceR:  {},
	ScopeTemplateR:  {},
	ScopeTemplateRW: {},
	ScopeImageR:     {},
	ScopeImageRW:    {},
	ScopeSecretR:    {},
	ScopeSecretRW:   {},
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
func NormalizeScopes(scopes []string) ([]string, error) {
	if len(scopes) == 0 {
		return []string{ScopeInstanceRW}, nil
	}
	out := make([]string, 0, len(scopes))
	seen := make(map[string]struct{}, len(scopes))
	for _, scope := range scopes {
		scope = strings.TrimSpace(scope)
		if scope == "" {
			continue
		}
		if _, ok := tokenScopes[scope]; !ok {
			return nil, fmt.Errorf("unknown scope %q", scope)
		}
		if _, dup := seen[scope]; dup {
			continue
		}
		seen[scope] = struct{}{}
		out = append(out, scope)
	}
	if len(out) == 0 {
		return []string{ScopeInstanceRW}, nil
	}
	return out, nil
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

// Get resolves a plaintext token. Expired tokens are rejected and pruned.
func (t *Tokens) Get(plain string) (schema.Token, bool) {
	if !strings.HasPrefix(plain, TokenPlainPrefix) {
		return schema.Token{}, false
	}
	hash := HashToken(plain)
	t.Lock.Lock()
	defer t.Lock.Unlock()
	token := t.Tokens[hash]
	if token == nil {
		return schema.Token{}, false
	}
	if token.Expires != "" {
		expires, err := time.Parse(time.RFC3339, token.Expires)
		if err != nil || !time.Now().Before(expires) {
			delete(t.Tokens, hash)
			t.dirty = true
			return schema.Token{}, false
		}
	}
	// Avoid rewriting tokens.json for every request.
	if last, err := time.Parse(time.RFC3339, token.LastUsed); err != nil || time.Since(last) > time.Minute {
		token.LastUsed = time.Now().Format(time.RFC3339)
		t.dirty = true
	}
	copy := *token
	copy.Scopes = append([]string{}, token.Scopes...)
	return copy, true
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

// List returns public token metadata, optionally filtered by owner.
func (t *Tokens) List(user string) []schema.ListToken {
	t.Lock.RLock()
	defer t.Lock.RUnlock()
	out := make([]schema.ListToken, 0, len(t.Tokens))
	for _, token := range t.Tokens {
		if token == nil || (user != "" && token.User != user) {
			continue
		}
		out = append(out, token.Public())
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
