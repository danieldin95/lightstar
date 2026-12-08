package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/danieldin95/lightstar/pkg/bootstrap"
	"github.com/danieldin95/lightstar/pkg/compute"
	"github.com/danieldin95/lightstar/pkg/schema"
)

// withConsoleLog stubs the guest lookup and the host console log reader.
func withConsoleLog(t *testing.T, content string) {
	t.Helper()
	oldLookup, oldFor, oldRead := lookupGuest, consoleLogFor, readConsoleLog
	t.Cleanup(func() { lookupGuest, consoleLogFor, readConsoleLog = oldLookup, oldFor, oldRead })
	lookupGuest = func(name string) (*compute.Domain, error) {
		if name == "gone" {
			return nil, fmt.Errorf("domain not found")
		}
		return &compute.Domain{Name: name, UUID: "uuid-" + name}, nil
	}
	consoleLogFor = func(*compute.Domain) (string, error) {
		return "/lightstar/datastore/01/app/console.log", nil
	}
	readConsoleLog = func(string, int64) (string, bool, error) {
		return content, false, nil
	}
}

func seedLogEnvironment(t *testing.T, name, owner, guest string) {
	t.Helper()
	seedEnvironment(t, schema.Environment{
		Name: name, Template: "ubuntu", Owner: owner,
		Instance: "uuid-" + guest, InstanceName: guest,
		Project: schema.EnvironmentProject{
			Url:        "git@github.com:acme/app.git",
			PostCreate: "make setup",
		},
	})
}

func consoleTranscript(stage, state string, rc int, output string) string {
	return "Linux version 5.15.0\n" +
		bootstrap.ConsoleMarker + " start 2026-12-08T06:00:00Z\n" +
		output +
		"\n" + bootstrap.ConsoleMarker + fmt.Sprintf(" stage=%s state=%s rc=%d at=2026-12-08T06:00:40Z\n", stage, state, rc) +
		bootstrap.ConsoleMarker + " end 2026-12-08T06:00:40Z\n"
}

type logPayload struct {
	Name      string `json:"name"`
	Bootstrap struct {
		Stage    string `json:"stage"`
		State    string `json:"state"`
		ExitCode int    `json:"exitCode"`
		At       string `json:"at"`
	} `json:"bootstrap"`
	Truncated bool   `json:"truncated"`
	Log       string `json:"log"`
}

func decodeLog(t *testing.T, body []byte) logPayload {
	t.Helper()
	payload := logPayload{}
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	return payload
}

func TestEnvironmentLogEndpoint(t *testing.T) {
	password := automationFixture(t)
	seedLogEnvironment(t, "app-log", "bob", "app-log-1")
	withConsoleLog(t, consoleTranscript("post-create", "done", 0, "make setup\nbuilt ok"))
	router := v1Router()

	w := httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("GET", "http://lightstar/api/v1/environment/app-log/log", "bob", "bob-secret", ""))
	if w.Code != http.StatusOK {
		t.Fatalf("environment log = %d %s", w.Code, w.Body.String())
	}
	payload := decodeLog(t, w.Body.Bytes())
	if payload.Name != "app-log" || payload.Bootstrap.State != "done" ||
		payload.Bootstrap.Stage != "post-create" || payload.Bootstrap.ExitCode != 0 {
		t.Fatalf("payload = %+v", payload)
	}
	if !strings.Contains(payload.Log, "built ok") || !strings.Contains(payload.Log, "make setup") {
		t.Fatalf("log = %q", payload.Log)
	}
	if strings.Contains(payload.Log, "Linux version") {
		t.Fatalf("log kept console boot noise: %q", payload.Log)
	}

	// Administrators may inspect any environment.
	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("GET", "http://lightstar/api/v1/environment/app-log/log", "admin", password, ""))
	if w.Code != http.StatusOK {
		t.Fatalf("admin environment log = %d %s", w.Code, w.Body.String())
	}

	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("GET", "http://lightstar/api/v1/environment/missing/log", "admin", password, ""))
	if w.Code != http.StatusNotFound {
		t.Fatalf("unknown environment log = %d", w.Code)
	}
}

func TestEnvironmentLogOwnership(t *testing.T) {
	password := automationFixture(t)
	seedLogEnvironment(t, "admin-env", "admin", "admin-env-1")
	withConsoleLog(t, consoleTranscript("clone", "done", 0, "cloned"))
	router := v1Router()

	w := httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("GET", "http://lightstar/api/v1/environment/admin-env/log", "bob", "bob-secret", ""))
	if w.Code != http.StatusForbidden {
		t.Fatalf("foreign environment log = %d", w.Code)
	}
	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("GET", "http://lightstar/api/v1/environment/admin-env/log", "admin", password, ""))
	if w.Code != http.StatusOK {
		t.Fatalf("admin environment log = %d %s", w.Code, w.Body.String())
	}
}

func TestEnvironmentLogPending(t *testing.T) {
	automationFixture(t)
	seedLogEnvironment(t, "pending-env", "bob", "pending-env-1")
	withConsoleLog(t, "Booting Linux...\nlogin: \n")
	router := v1Router()
	w := httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("GET", "http://lightstar/api/v1/environment/pending-env/log", "bob", "bob-secret", ""))
	if w.Code != http.StatusOK {
		t.Fatalf("pending environment log = %d %s", w.Code, w.Body.String())
	}
	payload := decodeLog(t, w.Body.Bytes())
	if payload.Bootstrap.State != "pending" || payload.Log != "" {
		t.Fatalf("pending payload = %+v", payload)
	}
	// Boot noise outside the bootstrap is not a truncated transcript.
	if payload.Truncated {
		t.Fatalf("pending payload reported truncation: %+v", payload)
	}
}

func TestEnvironmentLogTruncatedTranscript(t *testing.T) {
	automationFixture(t)
	seedLogEnvironment(t, "cut-env", "bob", "cut-env-1")
	// A tail window that starts inside the transcript: stage markers without
	// the start marker.
	withConsoleLog(t, bootstrap.ConsoleMarker+
		" stage=post-create state=running rc=0 at=2026-12-08T06:00:40Z\n")
	router := v1Router()
	w := httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("GET", "http://lightstar/api/v1/environment/cut-env/log", "bob", "bob-secret", ""))
	if w.Code != http.StatusOK {
		t.Fatalf("truncated environment log = %d %s", w.Code, w.Body.String())
	}
	payload := decodeLog(t, w.Body.Bytes())
	if !payload.Truncated || payload.Bootstrap.State != "running" || payload.Bootstrap.Stage != "post-create" {
		t.Fatalf("truncated payload = %+v", payload)
	}
}

func TestEnvironmentLogFailedStage(t *testing.T) {
	automationFixture(t)
	seedLogEnvironment(t, "fail-env", "bob", "fail-env-1")
	withConsoleLog(t, consoleTranscript("post-create", "failed", 2,
		"make: *** No rule to make target 'setup'"))
	router := v1Router()
	w := httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("GET", "http://lightstar/api/v1/environment/fail-env/log", "bob", "bob-secret", ""))
	if w.Code != http.StatusOK {
		t.Fatalf("failed environment log = %d %s", w.Code, w.Body.String())
	}
	payload := decodeLog(t, w.Body.Bytes())
	if payload.Bootstrap.State != "failed" || payload.Bootstrap.Stage != "post-create" ||
		payload.Bootstrap.ExitCode != 2 || !strings.Contains(payload.Log, "No rule to make target") {
		t.Fatalf("failed payload = %+v", payload)
	}
}

func TestEnvironmentLogConsoleNotStarted(t *testing.T) {
	automationFixture(t)
	seedLogEnvironment(t, "notstarted-env", "bob", "notstarted-env-1")
	withConsoleLog(t, "")
	oldRead := readConsoleLog
	t.Cleanup(func() { readConsoleLog = oldRead })
	readConsoleLog = func(string, int64) (string, bool, error) {
		return "", false, os.ErrNotExist
	}
	router := v1Router()
	w := httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("GET", "http://lightstar/api/v1/environment/notstarted-env/log", "bob", "bob-secret", ""))
	if w.Code != http.StatusOK {
		t.Fatalf("missing console log = %d %s", w.Code, w.Body.String())
	}
	if payload := decodeLog(t, w.Body.Bytes()); payload.Bootstrap.State != "pending" {
		t.Fatalf("missing console log payload = %+v", payload)
	}
}

func TestEnvironmentLogWithoutConsole(t *testing.T) {
	automationFixture(t)
	seedLogEnvironment(t, "nolog-env", "bob", "nolog-env-1")
	withConsoleLog(t, "")
	oldFor := consoleLogFor
	t.Cleanup(func() { consoleLogFor = oldFor })
	consoleLogFor = func(*compute.Domain) (string, error) { return "", compute.ErrNoConsoleLog }
	router := v1Router()
	w := httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("GET", "http://lightstar/api/v1/environment/nolog-env/log", "bob", "bob-secret", ""))
	if w.Code != http.StatusConflict {
		t.Fatalf("environment without console log = %d %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "console_log_unavailable") {
		t.Fatalf("missing console error = %s", w.Body.String())
	}
}

func TestEnvironmentLogGuestGone(t *testing.T) {
	automationFixture(t)
	seedLogEnvironment(t, "gone-env", "bob", "gone")
	withConsoleLog(t, "")
	router := v1Router()
	w := httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("GET", "http://lightstar/api/v1/environment/gone-env/log", "bob", "bob-secret", ""))
	if w.Code != http.StatusNotFound {
		t.Fatalf("missing guest environment log = %d %s", w.Code, w.Body.String())
	}
}
