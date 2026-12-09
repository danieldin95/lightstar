package http

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/danieldin95/lightstar/pkg/http/api"
	"github.com/gorilla/mux"
)

// The Dashboard is upgraded in place, so every response that carries the UI or
// its modules must be revalidated: a browser's heuristic caching would otherwise
// keep running the bundle from before the upgrade.
func TestStaticAssetsRequireRevalidation(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "js"), 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "js", "app.js")
	if err := os.WriteFile(file, []byte("console.log(1)\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	old := api.GetStatic()
	api.SetStatic(dir)
	t.Cleanup(func() { api.SetStatic(old) })

	router := mux.NewRouter()
	Static{}.Router(router)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest("GET", "http://lightstar/static/js/app.js", nil))
	if w.Code != http.StatusOK || w.Body.String() != "console.log(1)\n" {
		t.Fatalf("static asset = %d %q", w.Code, w.Body.String())
	}
	if got := w.Header().Get("Cache-Control"); got != "no-cache" {
		t.Fatalf("static asset cache-control = %q, want no-cache", got)
	}

	// Revalidation keeps costing a 304 rather than a body.
	req := httptest.NewRequest("GET", "http://lightstar/static/js/app.js", nil)
	req.Header.Set("If-Modified-Since", time.Now().UTC().Add(time.Minute).Format(http.TimeFormat))
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusNotModified {
		t.Fatalf("conditional static request = %d, want 304", w.Code)
	}
}

func TestUIPagesRequireRevalidation(t *testing.T) {
	authFixture(t)
	w := httptest.NewRecorder()
	Login{}.Login(w, httptest.NewRequest("GET", "http://lightstar/ui/login", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("login page = %d", w.Code)
	}
	if got := w.Header().Get("Cache-Control"); got != "no-cache" {
		t.Fatalf("login page cache-control = %q, want no-cache", got)
	}
}
