package http

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func cacheRequest(path string) *http.Request {
	return httptest.NewRequest(http.MethodGet, path, nil)
}

func TestCacheHitAndClear(t *testing.T) {
	var calls int64
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt64(&calls, 1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":1}`))
	})
	cache := newAPICache(8, 1<<20)
	req := cacheRequest("/api/instance")
	if got := atomic.LoadInt64(&calls); got != 0 {
		t.Fatalf("handler called before Serve: %d", got)
	}

	first := httptest.NewRecorder()
	if !cache.Serve(first, req, "admin", next) {
		t.Fatal("expected /api/instance to be cacheable")
	}
	if first.Header().Get("X-Cache") != "MISS" || first.Body.String() != `{"ok":1}` {
		t.Fatalf("unexpected first response: %s %q", first.Header().Get("X-Cache"), first.Body.String())
	}
	second := httptest.NewRecorder()
	if !cache.Serve(second, req, "admin", next) {
		t.Fatal("expected a cached response")
	}
	if second.Header().Get("X-Cache") != "HIT" || second.Body.String() != `{"ok":1}` {
		t.Fatalf("unexpected cached response: %s %q", second.Header().Get("X-Cache"), second.Body.String())
	}
	if got := atomic.LoadInt64(&calls); got != 1 {
		t.Fatalf("handler calls = %d, want 1", got)
	}

	cache.Clear()
	third := httptest.NewRecorder()
	cache.Serve(third, req, "admin", next)
	if third.Header().Get("X-Cache") != "MISS" {
		t.Fatalf("expected MISS after Clear, got %s", third.Header().Get("X-Cache"))
	}
	if got := atomic.LoadInt64(&calls); got != 2 {
		t.Fatalf("handler calls after Clear = %d, want 2", got)
	}
}

func TestCacheIsPerUser(t *testing.T) {
	var calls int64
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt64(&calls, 1)
		_, _ = w.Write([]byte("ok"))
	})
	cache := newAPICache(8, 1<<20)
	req := cacheRequest("/api/instance")
	cache.Serve(httptest.NewRecorder(), req, "admin", next)
	cache.Serve(httptest.NewRecorder(), req, "bob", next)
	if got := atomic.LoadInt64(&calls); got != 2 {
		t.Fatalf("handler calls = %d, want 2 for two users", got)
	}
}

func TestCacheStaleWhileRevalidate(t *testing.T) {
	refreshed := make(chan struct{}, 1)
	var calls int64
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt64(&calls, 1)
		_, _ = w.Write([]byte(`{"new":1}`))
		select {
		case refreshed <- struct{}{}:
		default:
		}
	})
	cache := newAPICache(8, 1<<20)
	key := "admin\x00/api/hyper/statics"
	cache.entries[key] = &cacheEntry{
		status: 200,
		header: http.Header{"Content-Type": []string{"application/json"}},
		body:   []byte(`{"old":1}`),
		at:     time.Now().Add(-20 * time.Second),
		used:   time.Now().Add(-20 * time.Second),
	}

	rec := httptest.NewRecorder()
	cache.Serve(rec, cacheRequest("/api/hyper/statics"), "admin", next)
	if rec.Header().Get("X-Cache") != "STALE" || rec.Body.String() != `{"old":1}` {
		t.Fatalf("unexpected stale response: %s %q", rec.Header().Get("X-Cache"), rec.Body.String())
	}
	select {
	case <-refreshed:
	case <-time.After(2 * time.Second):
		t.Fatal("background refresh did not run")
	}
	if got := atomic.LoadInt64(&calls); got != 1 {
		t.Fatalf("handler calls = %d, want 1", got)
	}

	// Wait for the refresh to store the new body, then serve it from cache.
	deadline := time.Now().Add(2 * time.Second)
	for {
		rec = httptest.NewRecorder()
		cache.Serve(rec, cacheRequest("/api/hyper/statics"), "admin", next)
		if rec.Header().Get("X-Cache") == "HIT" {
			if rec.Body.String() != `{"new":1}` {
				t.Fatalf("refreshed body = %q", rec.Body.String())
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("refreshed entry was not stored, last body %q", rec.Body.String())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestCacheSkipsUploadsAndWrites(t *testing.T) {
	cache := newAPICache(8, 1<<20)
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {})
	for _, path := range []string{
		"/api/upload/01/volume/a.iso", "/api/proxy/tcp", "/api/hyper/history",
		"/api/instance/usage", "/api/instance/usage/history",
		"/api/network/net-1/stats",
	} {
		if cache.Serve(httptest.NewRecorder(), cacheRequest(path), "admin", next) {
			t.Fatalf("%s must not be cached", path)
		}
	}
	post := httptest.NewRequest(http.MethodPost, "/api/instance", nil)
	if cache.Serve(httptest.NewRecorder(), post, "admin", next) {
		t.Fatal("POST must not be served from the read cache")
	}
}

func TestZoneListIsNotCached(t *testing.T) {
	var calls int64
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt64(&calls, 1)
		_, _ = w.Write([]byte(`[]`))
	})
	cache := newAPICache(8, 1<<20)
	req := cacheRequest("/api/zone")
	for i := 0; i < 2; i++ {
		if cache.Serve(httptest.NewRecorder(), req, "admin", next) {
			t.Fatal("/api/zone must not be cached")
		}
	}
	if got := atomic.LoadInt64(&calls); got != 0 {
		t.Fatalf("non-cacheable Serve called the handler %d times", got)
	}
}

func TestCachePolicySkipsV1(t *testing.T) {
	for _, path := range []string{"/api/v1/events", "/api/v1/instance", "/api/v1/token"} {
		if _, _, ok := cachePolicy(path); ok {
			t.Fatalf("%s must not be cached", path)
		}
	}
}
