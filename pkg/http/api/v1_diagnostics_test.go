package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/danieldin95/lightstar/pkg/compute"
	"github.com/danieldin95/lightstar/pkg/diagnostics"
	"github.com/danieldin95/lightstar/pkg/event"
	"github.com/danieldin95/lightstar/pkg/schema"
)

func stubDiagnostics(t *testing.T, report diagnostics.Report) {
	t.Helper()
	old := buildDiagnostics
	buildDiagnostics = func(*compute.Domain) diagnostics.Report { return report }
	t.Cleanup(func() { buildDiagnostics = old })
}

func failedReports() int {
	count := 0
	for _, ev := range event.Recent(100) {
		if ev.Type == "instance.failed" {
			count++
		}
	}
	return count
}

func TestV1DiagnosticsEndpoint(t *testing.T) {
	password := automationFixture(t)
	resetFaultSeen()
	t.Cleanup(resetFaultSeen)
	router := v1Router()
	fakeV1Lookup(t, map[string]*compute.Domain{
		"uuid-1": {Name: "ci-1", UUID: "uuid-1"},
	})
	stubDiagnostics(t, diagnostics.Report{
		Classifier:      diagnostics.ClassifierVersion,
		InstanceUUID:    "uuid-1",
		InstanceName:    "ci-1",
		ErrorClass:      diagnostics.ClassSSHUnreachable,
		Stage:           "ssh",
		EnvSide:         true,
		SuggestedAction: diagnostics.ActionRetry,
		EvidenceRefs:    []string{"log:console.log"},
	})

	w := httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("GET", "http://lightstar/api/v1/instance/uuid-1/diagnostics", "admin", password, ""))
	if w.Code != http.StatusOK {
		t.Fatalf("diagnostics = %d: %s", w.Code, w.Body.String())
	}
	var report diagnostics.Report
	if err := json.Unmarshal(w.Body.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if report.ErrorClass != diagnostics.ClassSSHUnreachable || !report.EnvSide ||
		report.SuggestedAction != diagnostics.ActionRetry || report.Classifier != diagnostics.ClassifierVersion {
		t.Fatalf("report = %+v", report)
	}
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("cache-control = %q", w.Header().Get("Cache-Control"))
	}

	// A second poll with the same class does not repeat the failure event.
	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("GET", "http://lightstar/api/v1/instance/uuid-1/diagnostics", "admin", password, ""))
	if w.Code != http.StatusOK || failedReports() != 1 {
		t.Fatalf("duplicate fault events = %d", failedReports())
	}

	// Healthy clears the dedupe; a later fault is reported again.
	stubDiagnostics(t, diagnostics.Report{InstanceUUID: "uuid-1", ErrorClass: diagnostics.ClassNone})
	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("GET", "http://lightstar/api/v1/instance/uuid-1/diagnostics", "admin", password, ""))
	if w.Code != http.StatusOK {
		t.Fatalf("healthy diagnostics = %d", w.Code)
	}
	stubDiagnostics(t, diagnostics.Report{
		InstanceUUID: "uuid-1", ErrorClass: diagnostics.ClassBootTimeout, EnvSide: true,
	})
	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("GET", "http://lightstar/api/v1/instance/uuid-1/diagnostics", "admin", password, ""))
	if w.Code != http.StatusOK || failedReports() != 2 {
		t.Fatalf("fault after recovery = %d events", failedReports())
	}

	// Ownership is enforced for read-only facts too.
	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("GET", "http://lightstar/api/v1/instance/uuid-1/diagnostics", "bob", "bob-secret", ""))
	if w.Code != http.StatusForbidden {
		t.Fatalf("foreign diagnostics = %d", w.Code)
	}
	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("GET", "http://lightstar/api/v1/instance/gone/diagnostics", "admin", password, ""))
	if w.Code != http.StatusNotFound {
		t.Fatalf("missing diagnostics = %d", w.Code)
	}
}

func TestV1EnvironmentDiagnostics(t *testing.T) {
	password := automationFixture(t)
	router := v1Router()
	fakeV1Lookup(t, map[string]*compute.Domain{
		"uuid-1": {Name: "app-1", UUID: "uuid-1"},
		"app-1":  {Name: "app-1", UUID: "uuid-1"},
	})
	seedEnvironment(t, schema.Environment{
		Name: "app", Owner: "admin", Instance: "uuid-1", InstanceName: "app-1",
	})
	stubDiagnostics(t, diagnostics.Report{
		InstanceUUID: "uuid-1", ErrorClass: diagnostics.ClassBootTimeout, EnvSide: true,
	})

	w := httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("GET", "http://lightstar/api/v1/environment/app/diagnostics", "admin", password, ""))
	if w.Code != http.StatusOK {
		t.Fatalf("environment diagnostics = %d: %s", w.Code, w.Body.String())
	}
	var report diagnostics.Report
	if err := json.Unmarshal(w.Body.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if report.Environment != "app" || report.ErrorClass != diagnostics.ClassBootTimeout {
		t.Fatalf("report = %+v", report)
	}

	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("GET", "http://lightstar/api/v1/environment/app/diagnostics", "bob", "bob-secret", ""))
	if w.Code != http.StatusForbidden {
		t.Fatalf("foreign environment diagnostics = %d", w.Code)
	}

	// An environment whose guest was deleted is a verdict, not a 404.
	seedEnvironment(t, schema.Environment{
		Name: "gone", Owner: "admin", Instance: "uuid-gone", InstanceName: "gone-1",
	})
	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("GET", "http://lightstar/api/v1/environment/gone/diagnostics", "admin", password, ""))
	if w.Code != http.StatusOK {
		t.Fatalf("missing guest diagnostics = %d: %s", w.Code, w.Body.String())
	}
	if err := json.Unmarshal(w.Body.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if report.ErrorClass != diagnostics.ClassGuestMissing || !report.EnvSide ||
		report.SuggestedAction != diagnostics.ActionReprovision || report.Environment != "gone" {
		t.Fatalf("missing guest report = %+v", report)
	}
}
