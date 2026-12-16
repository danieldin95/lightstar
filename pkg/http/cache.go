package http

import (
	"bytes"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// apiCache is a small read cache for the JSON API. Resource pages and the
// dashboard issue several expensive virsh-backed GET requests; serving a
// recent response keeps navigation and refresh instant while a stale entry is
// refreshed in the background (stale-while-revalidate). Writes clear the
// cache, and a hard age bounds how old a served response can be.
type apiCache struct {
	mu      sync.Mutex
	entries map[string]*cacheEntry
	max     int
	maxBody int
	gen     uint64
}

type cacheEntry struct {
	status     int
	header     http.Header
	body       []byte
	at         time.Time
	used       time.Time
	refreshing bool
}

type cacheRecorder struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (r *cacheRecorder) Header() http.Header {
	return r.header
}

func (r *cacheRecorder) WriteHeader(status int) {
	if r.status == 0 {
		r.status = status
	}
}

func (r *cacheRecorder) Write(data []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	return r.body.Write(data)
}

func newAPICache(max, maxBody int) *apiCache {
	return &apiCache{
		entries: make(map[string]*cacheEntry),
		max:     max,
		maxBody: maxBody,
	}
}

var readCache = newAPICache(256, 2<<20)

const (
	softStatics = 15 * time.Second
	hardStatics = time.Minute
	softList    = 5 * time.Second
	hardList    = 45 * time.Second
	softNet     = 10 * time.Second
	hardNet     = time.Minute
	softHyper   = 5 * time.Second
	hardHyper   = 45 * time.Second
	softDefault = 3 * time.Second
	hardDefault = 30 * time.Second
)

func cachePolicy(path string) (time.Duration, time.Duration, bool) {
	switch {
	case path == "/api/me":
		// Different tokens of the same account carry different permissions.
		return 0, 0, false
	case strings.HasPrefix(path, "/api/v1/"):
		// The automation API is intentionally not cached: callers expect
		// every GET to reflect the current state, and it also carries the SSE
		// event stream which cannot go through the response cache.
		return 0, 0, false
	case strings.HasPrefix(path, "/api/upload"):
		return 0, 0, false
	case strings.HasPrefix(path, "/api/proxy"):
		return 0, 0, false
	case strings.HasPrefix(path, "/api/hyper/history"):
		// Small in-memory query; the chart auto-refreshes and must see the
		// current window end instead of a stale one.
		return 0, 0, false
	case strings.HasPrefix(path, "/api/network/") && strings.HasSuffix(path, "/stats"):
		// The network page polls the live port, lease and traffic series.
		return 0, 0, false
	case strings.HasPrefix(path, "/api/instance/usage"):
		// The guest usage chart slides with "now" as well, and both the
		// sampled snapshot and the 1h series are in-memory reads.
		return 0, 0, false
	case strings.HasPrefix(path, "/api/audit"):
		// The audit log is an in-memory read with an explicit refresh; a
		// cached page would hide a record that was just written, and the
		// node and manager dashboards both expect it to be current.
		return 0, 0, false
	case strings.HasPrefix(path, "/api/hyper/statics"):
		return softStatics, hardStatics, true
	case strings.HasPrefix(path, "/api/instance"):
		return softList, hardList, true
	case strings.HasPrefix(path, "/api/network"):
		return softNet, hardNet, true
	case strings.HasPrefix(path, "/api/datastore/") && strings.HasSuffix(path, "/stats"):
		// The datastore page polls the live capacity and usage trend.
		return 0, 0, false
	case strings.HasPrefix(path, "/api/datastore"):
		return softNet, hardNet, true
	case strings.HasPrefix(path, "/api/hyper"):
		return softHyper, hardHyper, true
	default:
		return softDefault, hardDefault, true
	}
}

// Serve answers a cacheable GET and returns true when it wrote the response.
// Missing or hard-expired entries are computed synchronously; stale entries
// are served immediately and refreshed in the background.
func (c *apiCache) Serve(w http.ResponseWriter, r *http.Request, user string, next http.Handler) bool {
	if r.Method != http.MethodGet || user == "" || !strings.HasPrefix(r.URL.Path, "/api/") {
		return false
	}
	if strings.EqualFold(r.Header.Get("Cache-Control"), "no-cache") {
		return false
	}
	soft, hard, ok := cachePolicy(r.URL.Path)
	if !ok {
		return false
	}
	key := user + "\x00" + r.URL.RequestURI()
	now := time.Now()

	c.mu.Lock()
	entry := c.entries[key]
	if entry != nil {
		entry.used = now
		age := now.Sub(entry.at)
		if age <= soft {
			c.mu.Unlock()
			entry.write(w, "HIT")
			return true
		}
		if age <= hard {
			if !entry.refreshing {
				entry.refreshing = true
				// Refresh in the background; holding the cache lock here
				// would block every other request for the whole virsh call.
				go c.refresh(key, r, next)
			}
			c.mu.Unlock()
			entry.write(w, "STALE")
			return true
		}
	}
	gen := c.gen
	c.mu.Unlock()

	rec := &cacheRecorder{header: make(http.Header)}
	next.ServeHTTP(rec, r)
	c.store(key, rec, gen)
	rec.flush(w, "MISS")
	return true
}

func (c *apiCache) refresh(key string, r *http.Request, next http.Handler) {
	// Keep the request context: gorilla/mux stores the route variables there,
	// so a background handler for /api/instance/{id} still sees {id}.
	req := r.Clone(r.Context())
	req.Body = http.NoBody

	c.mu.Lock()
	gen := c.gen
	c.mu.Unlock()

	rec := &cacheRecorder{header: make(http.Header)}
	next.ServeHTTP(rec, req)

	c.mu.Lock()
	entry := c.entries[key]
	if entry != nil {
		entry.refreshing = false
	}
	c.mu.Unlock()

	if rec.status == http.StatusOK && rec.body.Len() > 0 {
		c.store(key, rec, gen)
	} else {
		// Keep serving the old body, but do not retry on every request.
		c.mu.Lock()
		if current := c.entries[key]; current != nil {
			current.at = time.Now()
		}
		c.mu.Unlock()
	}
}

func (c *apiCache) store(key string, rec *cacheRecorder, gen uint64) {
	if rec.status != http.StatusOK || rec.body.Len() == 0 || rec.body.Len() > c.maxBody {
		return
	}
	if rec.header.Get("Set-Cookie") != "" {
		return
	}
	now := time.Now()
	entry := &cacheEntry{
		status: rec.status,
		header: rec.header.Clone(),
		body:   append([]byte(nil), rec.body.Bytes()...),
		at:     now,
		used:   now,
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if gen != c.gen {
		return
	}
	c.entries[key] = entry
	if len(c.entries) > c.max {
		c.evictLocked()
	}
}

func (c *apiCache) evictLocked() {
	var oldestKey string
	var oldest time.Time
	for key, entry := range c.entries {
		if oldestKey == "" || entry.used.Before(oldest) {
			oldestKey, oldest = key, entry.used
		}
	}
	if oldestKey != "" {
		delete(c.entries, oldestKey)
	}
}

// Clear drops every cached response. It is called after any write request so
// a POST/PUT/DELETE is never followed by a stale read.
func (c *apiCache) Clear() {
	c.mu.Lock()
	c.entries = make(map[string]*cacheEntry)
	c.gen++
	c.mu.Unlock()
}

func (e *cacheEntry) write(w http.ResponseWriter, state string) {
	for key, values := range e.header {
		switch {
		case strings.EqualFold(key, "Content-Length"),
			strings.EqualFold(key, "Set-Cookie"),
			strings.EqualFold(key, "Date"),
			strings.EqualFold(key, "X-Cache"):
			continue
		}
		for _, value := range values {
			w.Header().Add(key, value)
		}
	}
	w.Header().Set("X-Cache", state)
	w.Header().Set("Content-Length", strconv.Itoa(len(e.body)))
	w.WriteHeader(e.status)
	_, _ = w.Write(e.body)
}

func (r *cacheRecorder) flush(w http.ResponseWriter, state string) {
	for key, values := range r.header {
		switch {
		case strings.EqualFold(key, "Content-Length"),
			strings.EqualFold(key, "Set-Cookie"),
			strings.EqualFold(key, "X-Cache"):
			continue
		}
		for _, value := range values {
			w.Header().Add(key, value)
		}
	}
	status := r.status
	if status == 0 {
		status = http.StatusOK
	}
	w.Header().Set("X-Cache", state)
	w.Header().Set("Content-Length", strconv.Itoa(r.body.Len()))
	w.WriteHeader(status)
	_, _ = w.Write(r.body.Bytes())
}
