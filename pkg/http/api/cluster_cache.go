package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/danieldin95/lightstar/pkg/schema"
)

// Manager-side aggregate read cache. The manager is not the source of truth;
// the cache only exists to keep one dashboard page load or one API call from
// multiplying virsh work on every node. Freshness follows the multi-node
// design: instances/networks/datastores 2s, catalog 5s, and an over-age entry
// may be served once more marked as stale while it is refreshed in the
// background.
const (
	clusterInstancesTTL  = 2 * time.Second
	clusterNetworksTTL   = 2 * time.Second
	clusterDatastoresTTL = 2 * time.Second
	clusterCatalogTTL    = 5 * time.Second

	// clusterCacheMaxAge bounds how old an entry may be before a request has
	// to wait for a fresh node read. Older entries are not served.
	clusterCacheMaxAge = 30 * time.Second
)

type clusterCacheEntry struct {
	body       []byte
	capturedAt time.Time
}

// clusterCacheCall deduplicates concurrent reads of the same node endpoint.
type clusterCacheCall struct {
	done       chan struct{}
	body       []byte
	capturedAt time.Time
	err        error
}

type clusterReadCache struct {
	mu      sync.Mutex
	entries map[string]*clusterCacheEntry
	calls   map[string]*clusterCacheCall
}

var clusterCache = newClusterReadCache()

func newClusterReadCache() *clusterReadCache {
	return &clusterReadCache{
		entries: make(map[string]*clusterCacheEntry, 32),
		calls:   make(map[string]*clusterCacheCall, 8),
	}
}

// cacheRead is the per-node cache outcome of one aggregated read.
type cacheRead struct {
	cached     bool
	stale      bool
	capturedAt time.Time
}

// reset drops all cached entries. Used by tests and when the TLS/transport
// configuration changes.
func (c *clusterReadCache) reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries = make(map[string]*clusterCacheEntry, 32)
	c.calls = make(map[string]*clusterCacheCall, 8)
}

// invalidateNode removes every cached endpoint of one node. Called after a
// successful write so the next read does not show pre-write state.
func (c *clusterReadCache) invalidateNode(name string) {
	prefix := name + "|"
	c.mu.Lock()
	defer c.mu.Unlock()
	for key := range c.entries {
		if strings.HasPrefix(key, prefix) {
			delete(c.entries, key)
		}
	}
}

func (c *clusterReadCache) get(ctx context.Context, key string, ttl, maxAge time.Duration, fresh bool,
	load func(context.Context) ([]byte, error)) ([]byte, cacheRead, error) {
	if !fresh {
		c.mu.Lock()
		entry := c.entries[key]
		c.mu.Unlock()
		if entry != nil {
			age := time.Since(entry.capturedAt)
			if age <= ttl {
				return entry.body, cacheRead{cached: true, capturedAt: entry.capturedAt}, nil
			}
			if age <= maxAge {
				// Serve the over-age value now and refresh it in the
				// background; a slow node must not block the page.
				c.refreshAsync(key, maxAge, load)
				return entry.body, cacheRead{cached: true, stale: true, capturedAt: entry.capturedAt}, nil
			}
		}
	}
	return c.loadSync(ctx, key, load)
}

// loadSync performs a read at most once per key at a time. Callers waiting on
// the same in-flight read share its result.
func (c *clusterReadCache) loadSync(ctx context.Context, key string, load func(context.Context) ([]byte, error)) ([]byte, cacheRead, error) {
	c.mu.Lock()
	if call, ok := c.calls[key]; ok {
		c.mu.Unlock()
		select {
		case <-call.done:
			return call.body, cacheRead{capturedAt: call.capturedAt}, call.err
		case <-ctx.Done():
			return nil, cacheRead{}, ctx.Err()
		}
	}
	call := &clusterCacheCall{done: make(chan struct{})}
	c.calls[key] = call
	c.mu.Unlock()

	body, err := load(ctx)
	capturedAt := time.Now()
	c.finish(key, call, body, capturedAt, err)
	return body, cacheRead{capturedAt: capturedAt}, err
}

func (c *clusterReadCache) refreshAsync(key string, maxAge time.Duration, load func(context.Context) ([]byte, error)) {
	c.mu.Lock()
	if _, ok := c.calls[key]; ok {
		c.mu.Unlock()
		return
	}
	call := &clusterCacheCall{done: make(chan struct{})}
	c.calls[key] = call
	c.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), maxAge)
		defer cancel()
		body, err := load(ctx)
		c.finish(key, call, body, time.Now(), err)
	}()
}

func (c *clusterReadCache) finish(key string, call *clusterCacheCall, body []byte, capturedAt time.Time, err error) {
	c.mu.Lock()
	delete(c.calls, key)
	if err == nil {
		c.entries[key] = &clusterCacheEntry{body: body, capturedAt: capturedAt}
		c.pruneLocked()
	}
	c.mu.Unlock()

	call.body = body
	call.capturedAt = capturedAt
	call.err = err
	close(call.done)
}

// pruneLocked keeps the cache bounded when nodes are frequently re-registered
// or their URLs change. Entries are tiny (one list per node endpoint).
func (c *clusterReadCache) pruneLocked() {
	const limit = 2048
	if len(c.entries) <= limit {
		return
	}
	now := time.Now()
	for key, entry := range c.entries {
		if now.Sub(entry.capturedAt) > clusterCacheMaxAge {
			delete(c.entries, key)
		}
		if len(c.entries) <= limit {
			return
		}
	}
}

// cachedNodeGetJSON reads one node endpoint through the cache and decodes the
// JSON body into out. The returned cacheRead feeds the per-node metadata in the
// aggregated response.
func cachedNodeGetJSON(ctx context.Context, node schema.ClusterNode, path string, ttl, timeout time.Duration,
	fresh bool, out interface{}) (cacheRead, error) {
	key := node.Name + "|" + path
	body, read, err := clusterCache.get(ctx, key, ttl, clusterCacheMaxAge, fresh, func(loadCtx context.Context) ([]byte, error) {
		return nodeRequestRawContext(loadCtx, node, http.MethodGet, path, nil, timeout)
	})
	if err != nil {
		return cacheRead{}, err
	}
	if err := json.Unmarshal(body, out); err != nil {
		return cacheRead{}, &probeError{code: "node_error", message: "invalid node response: " + err.Error()}
	}
	return read, nil
}
