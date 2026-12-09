package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/danieldin95/lightstar/pkg/compute"
)

// guestConsoleLog fetches the console tail as the given account.
func guestConsoleLog(t *testing.T, router http.Handler, user, pass, target string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest("GET", "http://lightstar/api/v1/instance/"+target+"/console-log", nil)
	req.SetBasicAuth(user, pass)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w
}

func decodeConsoleLog(t *testing.T, w *httptest.ResponseRecorder) consoleLogPayload {
	t.Helper()
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d (%s), want 200", w.Code, w.Body.String())
	}
	var payload consoleLogPayload
	if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode response: %v\n%s", err, w.Body.String())
	}
	return payload
}

func consoleLogErrorCode(t *testing.T, w *httptest.ResponseRecorder) (int, string) {
	t.Helper()
	var body struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode error envelope: %v\n%s", err, w.Body.String())
	}
	return w.Code, body.Error.Code
}

func TestV1GuestConsoleLog(t *testing.T) {
	password := v1Fixture(t)
	withConsoleLog(t, "Linux version 5.15.0\ncloud-init: finished\nlogin: ")
	router := v1Router()

	payload := decodeConsoleLog(t, guestConsoleLog(t, router, "admin", password, "uuid-1"))
	if payload.Name != "uuid-1" || payload.UUID != "uuid-uuid-1" {
		t.Fatalf("identity = %q/%q", payload.Name, payload.UUID)
	}
	if payload.State != "shutoff" {
		t.Fatalf("state = %q, want shutoff for a stubbed domain", payload.State)
	}
	if payload.Log != "Linux version 5.15.0\ncloud-init: finished\nlogin: " {
		t.Fatalf("log = %q", payload.Log)
	}
	if payload.Limit != consoleLogDefaultBytes {
		t.Fatalf("limit = %d, want %d", payload.Limit, consoleLogDefaultBytes)
	}
	if payload.Truncated {
		t.Fatal("truncated = true for a complete tail")
	}
	if payload.CheckedAt == "" {
		t.Fatal("checkedAt is empty")
	}

	// A guest account cannot read another owner's console transcript.
	w := guestConsoleLog(t, router, "bob", "bob-secret", "uuid-1")
	if code, reason := consoleLogErrorCode(t, w); code != http.StatusForbidden || reason != "forbidden" {
		t.Fatalf("guest access = %d %q, want 403 forbidden", code, reason)
	}

	// Unknown guests answer 404 instead of leaking whether a UUID exists.
	w = guestConsoleLog(t, router, "admin", password, "gone")
	if code, reason := consoleLogErrorCode(t, w); code != http.StatusNotFound || reason != "not_found" {
		t.Fatalf("unknown guest = %d %q, want 404 not_found", code, reason)
	}
}

func TestV1GuestConsoleLogLimit(t *testing.T) {
	password := v1Fixture(t)
	withConsoleLog(t, "boot\n")
	// Record the window the handler hands to the tail reader.
	var gotLimit int64
	readConsoleLog = func(_ string, maxBytes int64) (string, bool, error) {
		gotLimit = maxBytes
		return "boot\n", false, nil
	}
	router := v1Router()

	cases := []struct {
		name  string
		query string
		want  int64
	}{
		{"default", "", consoleLogDefaultBytes},
		{"explicit", "?bytes=2048", 2048},
		{"clamped to minimum", "?bytes=10", consoleLogMinBytes},
		{"clamped to maximum", "?bytes=99999999", consoleLogMaxBytes},
		{"invalid falls back", "?bytes=lots", consoleLogDefaultBytes},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			req := httptest.NewRequest("GET",
				"http://lightstar/api/v1/instance/uuid-1/console-log"+c.query, nil)
			req.SetBasicAuth("admin", password)
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)
			payload := decodeConsoleLog(t, w)
			if gotLimit != c.want || payload.Limit != c.want {
				t.Fatalf("limit = %d (payload %d), want %d", gotLimit, payload.Limit, c.want)
			}
		})
	}
}

func TestV1GuestConsoleLogTruncated(t *testing.T) {
	password := v1Fixture(t)
	withConsoleLog(t, "tail\n")
	readConsoleLog = func(string, int64) (string, bool, error) {
		return "tail\n", true, nil
	}
	payload := decodeConsoleLog(t, guestConsoleLog(t, v1Router(), "admin", password, "uuid-1"))
	if !payload.Truncated {
		t.Fatal("truncated = false, want true")
	}
}

func TestV1GuestConsoleLogNotCaptured(t *testing.T) {
	password := v1Fixture(t)
	withConsoleLog(t, "")
	consoleLogFor = func(*compute.Domain) (string, error) {
		return "", compute.ErrNoConsoleLog
	}
	w := guestConsoleLog(t, v1Router(), "admin", password, "uuid-1")
	if code, reason := consoleLogErrorCode(t, w); code != http.StatusConflict || reason != "console_log_unavailable" {
		t.Fatalf("missing console = %d %q, want 409 console_log_unavailable", code, reason)
	}
}

func TestV1GuestConsoleLogEmptyFile(t *testing.T) {
	password := v1Fixture(t)
	withConsoleLog(t, "")
	readConsoleLog = func(string, int64) (string, bool, error) {
		return "", false, os.ErrNotExist
	}
	payload := decodeConsoleLog(t, guestConsoleLog(t, v1Router(), "admin", password, "uuid-1"))
	if payload.Log != "" || payload.Truncated {
		t.Fatalf("empty console = %+v", payload)
	}
}

func TestV1GuestConsoleLogReadFailure(t *testing.T) {
	password := v1Fixture(t)
	withConsoleLog(t, "")
	readConsoleLog = func(string, int64) (string, bool, error) {
		return "", false, fmt.Errorf("permission denied")
	}
	w := guestConsoleLog(t, v1Router(), "admin", password, "uuid-1")
	if code, reason := consoleLogErrorCode(t, w); code != http.StatusInternalServerError || reason != "console_log" {
		t.Fatalf("read failure = %d %q, want 500 console_log", code, reason)
	}
}
