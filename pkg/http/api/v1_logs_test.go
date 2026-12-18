package api

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/danieldin95/lightstar/pkg/compute"
)

func stubConsoleMeta(t *testing.T, size int64, sum string) {
	t.Helper()
	old := consoleFileMeta
	consoleFileMeta = func(string) (int64, time.Time, string, error) {
		return size, time.Date(2026, 12, 8, 6, 0, 0, 0, time.UTC), sum, nil
	}
	t.Cleanup(func() { consoleFileMeta = old })
}

func TestV1LogsIndex(t *testing.T) {
	password := automationFixture(t)
	withConsoleLog(t, consoleTranscript("clone", "done", 0, "cloning acme/app"))
	stubConsoleMeta(t, 123, "digest-console")
	router := v1Router()

	w := httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("GET", "http://lightstar/api/v1/instance/uuid-1/logs", "admin", password, ""))
	if w.Code != http.StatusOK {
		t.Fatalf("logs = %d: %s", w.Code, w.Body.String())
	}
	var payload logListView
	if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Instance != "uuid-1" || payload.UUID != "uuid-uuid-1" || payload.CapturedAt == "" {
		t.Fatalf("payload = %+v", payload)
	}
	if len(payload.Items) != 2 {
		t.Fatalf("items = %+v", payload.Items)
	}
	console, bootstrap := payload.Items[0], payload.Items[1]
	if console.Name != "console" || console.SHA256 != "digest-console" || console.Size != 123 ||
		console.URL != "/api/v1/instance/uuid-uuid-1/logs/console" {
		t.Fatalf("console ref = %+v", console)
	}
	if bootstrap.Name != "bootstrap" || bootstrap.Kind != "bootstrap" || bootstrap.SHA256 == "" ||
		bootstrap.Size == 0 {
		t.Fatalf("bootstrap ref = %+v", bootstrap)
	}
	if console.UpdatedAt != "2026-12-08T06:00:00Z" {
		t.Fatalf("updatedAt = %q", console.UpdatedAt)
	}

	// The console download carries the digest of the returned body.
	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("GET", "http://lightstar/api/v1/instance/uuid-1/logs/console", "admin", password, ""))
	if w.Code != http.StatusOK {
		t.Fatalf("console download = %d: %s", w.Code, w.Body.String())
	}
	sum := sha256.Sum256(w.Body.Bytes())
	if got := w.Header().Get("X-LightStar-SHA256"); got != hex.EncodeToString(sum[:]) {
		t.Fatalf("console digest = %q", got)
	}
	if w.Header().Get("Content-Type") != "text/plain; charset=utf-8" {
		t.Fatalf("content type = %q", w.Header().Get("Content-Type"))
	}

	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("GET", "http://lightstar/api/v1/instance/uuid-1/logs/bootstrap", "admin", password, ""))
	if w.Code != http.StatusOK || w.Body.Len() == 0 {
		t.Fatalf("bootstrap download = %d: %s", w.Code, w.Body.String())
	}
	if got := w.Header().Get("Content-Disposition"); got == "" {
		t.Fatal("bootstrap download has no content disposition")
	}

	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("GET", "http://lightstar/api/v1/instance/uuid-1/logs/unknown", "admin", password, ""))
	if w.Code != http.StatusNotFound {
		t.Fatalf("unknown log = %d", w.Code)
	}

	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("GET", "http://lightstar/api/v1/instance/uuid-1/logs", "bob", "bob-secret", ""))
	if w.Code != http.StatusForbidden {
		t.Fatalf("foreign logs = %d", w.Code)
	}
}

func TestV1LogsWithoutConsole(t *testing.T) {
	password := automationFixture(t)
	withConsoleLog(t, "")
	consoleLogFor = func(*compute.Domain) (string, error) { return "", compute.ErrNoConsoleLog }
	router := v1Router()

	w := httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("GET", "http://lightstar/api/v1/instance/uuid-1/logs", "admin", password, ""))
	if w.Code != http.StatusOK {
		t.Fatalf("logs = %d: %s", w.Code, w.Body.String())
	}
	var payload logListView
	if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if len(payload.Items) != 0 || len(payload.Notes) == 0 {
		t.Fatalf("payload = %+v", payload)
	}

	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("GET", "http://lightstar/api/v1/instance/uuid-1/logs/console", "admin", password, ""))
	if w.Code != http.StatusConflict {
		t.Fatalf("console download without capture = %d", w.Code)
	}
}

func TestV1LogsAIReport(t *testing.T) {
	password := automationFixture(t)
	withConsoleLog(t, consoleTranscript("clone", "done", 0, "cloning acme/app"))
	stubConsoleMeta(t, 123, "digest-console")
	report := "# AI report\n\nAGREE\n"
	oldRead := readGuestAIReport
	t.Cleanup(func() { readGuestAIReport = oldRead })
	readGuestAIReport = func(*compute.Domain) (string, error) { return report, nil }
	router := v1Router()

	w := httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("GET", "http://lightstar/api/v1/instance/uuid-1/logs", "admin", password, ""))
	if w.Code != http.StatusOK {
		t.Fatalf("logs = %d: %s", w.Code, w.Body.String())
	}
	var payload logListView
	if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	var ref *logRef
	for i := range payload.Items {
		if payload.Items[i].Name == "ai-report" {
			ref = &payload.Items[i]
		}
	}
	if ref == nil || ref.Kind != "ai-report" ||
		ref.URL != "/api/v1/instance/uuid-uuid-1/logs/ai-report" ||
		ref.Size != int64(len(report)) || ref.SHA256 == "" {
		t.Fatalf("ai-report ref = %+v (items %+v)", ref, payload.Items)
	}

	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("GET", "http://lightstar/api/v1/instance/uuid-1/logs/ai-report", "admin", password, ""))
	if w.Code != http.StatusOK || w.Body.String() != report {
		t.Fatalf("ai-report download = %d: %s", w.Code, w.Body.String())
	}
	sum := sha256.Sum256([]byte(report))
	if got := w.Header().Get("X-LightStar-SHA256"); got != hex.EncodeToString(sum[:]) {
		t.Fatalf("ai-report digest = %q", got)
	}
	if w.Header().Get("Content-Type") != "text/markdown; charset=utf-8" ||
		w.Header().Get("Content-Disposition") != `attachment; filename="ai-report.md"` {
		t.Fatalf("ai-report headers = %v", w.Header())
	}

	readGuestAIReport = func(*compute.Domain) (string, error) { return "", errAIReportMissing }
	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("GET", "http://lightstar/api/v1/instance/uuid-1/logs/ai-report", "admin", password, ""))
	if w.Code != http.StatusNotFound {
		t.Fatalf("missing ai-report = %d: %s", w.Code, w.Body.String())
	}
	readGuestAIReport = func(*compute.Domain) (string, error) { return "", errors.New("guest-exec is disabled") }
	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("GET", "http://lightstar/api/v1/instance/uuid-1/logs/ai-report", "admin", password, ""))
	if w.Code != http.StatusConflict {
		t.Fatalf("unavailable ai-report = %d: %s", w.Code, w.Body.String())
	}
}
