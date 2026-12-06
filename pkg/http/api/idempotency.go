package api

import (
	"crypto/sha256"
	"encoding/hex"
	"sync"
	"time"
)

// idemEntry is one remembered Idempotency-Key result.
type idemEntry struct {
	status  int
	body    []byte
	request string
	expires time.Time
}

// idemStore is a bounded, per-process cache. It is deliberately not
// persistent: the roadmap documents that idempotency only covers the lifetime
// of the process, while resource-level deduplication (by name) covers the
// rest.
type idemStore struct {
	Lock    sync.Mutex
	entries map[string]*idemEntry
	TTL     time.Duration
	Max     int
}

func newIdemStore(ttl time.Duration, max int) *idemStore {
	return &idemStore{entries: make(map[string]*idemEntry), TTL: ttl, Max: max}
}

var idem = newIdemStore(24*time.Hour, 1024)

func hashBody(body []byte) string {
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

func (s *idemStore) key(user, key string) string {
	return user + "\x00" + key
}

func (s *idemStore) pruneLocked() {
	now := time.Now()
	for key, entry := range s.entries {
		if entry == nil || now.After(entry.expires) {
			delete(s.entries, key)
		}
	}
	if len(s.entries) <= s.Max {
		return
	}
	// Drop the oldest half when the bound is exceeded. Entries carry no
	// ordering, so this is a coarse but bounded eviction.
	drop := len(s.entries) - s.Max/2
	for key := range s.entries {
		if drop <= 0 {
			break
		}
		delete(s.entries, key)
		drop--
	}
}

// Lookup returns a cached result for the key. If the same key was used with a
// different request body, conflict is reported.
func (s *idemStore) Lookup(user, key, request string) (status int, body []byte, replay, conflict bool) {
	s.Lock.Lock()
	defer s.Lock.Unlock()
	s.pruneLocked()
	entry := s.entries[s.key(user, key)]
	if entry == nil {
		return 0, nil, false, false
	}
	if entry.request != request {
		return 0, nil, false, true
	}
	return entry.status, append([]byte{}, entry.body...), true, false
}

// Store remembers a successful result. Only 2xx responses are cached.
func (s *idemStore) Store(user, key, request string, status int, body []byte) {
	if key == "" || status < 200 || status >= 300 {
		return
	}
	s.Lock.Lock()
	defer s.Lock.Unlock()
	s.pruneLocked()
	s.entries[s.key(user, key)] = &idemEntry{
		status:  status,
		body:    append([]byte{}, body...),
		request: request,
		expires: time.Now().Add(s.TTL),
	}
}

func (s *idemStore) Reset() {
	s.Lock.Lock()
	defer s.Lock.Unlock()
	s.entries = make(map[string]*idemEntry)
}
