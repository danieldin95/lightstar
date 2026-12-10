package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/danieldin95/lightstar/pkg/compute"
	"github.com/danieldin95/lightstar/pkg/diagnostics"
	"github.com/danieldin95/lightstar/pkg/evidence"
	"github.com/danieldin95/lightstar/pkg/schema"
)

func initEvidenceStore(t *testing.T) {
	t.Helper()
	if err := evidence.Init(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(evidence.Reset)
}

func stubBundleCapture(t *testing.T) {
	t.Helper()
	oldSnapshot, oldXML, oldShot := createGuestSnapshot, guestXMLForBundle, guestScreenshot
	t.Cleanup(func() {
		createGuestSnapshot, guestXMLForBundle, guestScreenshot = oldSnapshot, oldXML, oldShot
	})
	createGuestSnapshot = func(*compute.Domain, string) (string, error) { return "snap-1", nil }
	guestXMLForBundle = func(*compute.Domain, bool) (string, error) {
		return `<domain type="kvm"><name>ci-1</name><devices><graphics type="vnc" port="5900" passwd="secretpw"/></devices></domain>`, nil
	}
	guestScreenshot = func(*compute.Domain) (string, string, []byte, error) {
		return "screenshot.png", "image/png", []byte("\x89PNG\r\n\x1a\nrest"), nil
	}
}

func bundleEntryNames(b bundleResponse) map[string]string {
	out := make(map[string]string, len(b.Entries))
	for _, entry := range b.Entries {
		out[entry.Name] = entry.SHA256
	}
	return out
}

func TestV1BundleCaptureAndRead(t *testing.T) {
	password := automationFixture(t)
	resetFaultSeen()
	t.Cleanup(resetFaultSeen)
	initEvidenceStore(t)
	withConsoleLog(t, consoleTranscript("post-create", "done", 0, "make setup"))
	stubDiagnostics(t, diagnostics.Report{
		InstanceUUID: "uuid-uuid-1", InstanceName: "uuid-1",
		ErrorClass: diagnostics.ClassNone, CapturedAt: "2026-12-08T06:00:00Z",
	})
	stubBundleCapture(t)
	router := v1Router()

	w := httptest.NewRecorder()
	req := basicRequest("POST", "http://lightstar/api/v1/instance/uuid-1/bundle?reason=test", "admin", password, "")
	router.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("capture = %d: %s", w.Code, w.Body.String())
	}
	var created bundleResponse
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.Id == "" || created.SnapshotID != "snap-1" || created.InstanceName != "uuid-1" ||
		created.Owner != "admin" || created.Reason != "test" {
		t.Fatalf("bundle = %+v", created)
	}
	names := bundleEntryNames(created)
	for _, want := range []string{
		"console.log", "bootstrap.log", "diagnostics.json", "facts.json",
		"instance.json", "vm.xml", "vm-live.xml", "screenshot.png",
	} {
		if _, ok := names[want]; !ok {
			t.Fatalf("bundle entry %q missing from %v", want, names)
		}
	}
	if created.SnapshotError != "" {
		t.Fatalf("snapshot error = %q", created.SnapshotError)
	}

	// Graphical console passwords are redacted from evidence XML.
	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("GET",
		"http://lightstar/api/v1/bundle/"+created.Id+"/entries/vm.xml", "admin", password, ""))
	if w.Code != http.StatusOK {
		t.Fatalf("vm.xml = %d: %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "secretpw") || !strings.Contains(w.Body.String(), "redacted") {
		t.Fatalf("vm.xml not redacted: %s", w.Body.String())
	}
	if w.Header().Get("X-LightStar-SHA256") != names["vm.xml"] {
		t.Fatalf("entry digest = %q", w.Header().Get("X-LightStar-SHA256"))
	}

	// The manifest and the lists expose the same bundle.
	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("GET", "http://lightstar/api/v1/bundle/"+created.Id, "admin", password, ""))
	if w.Code != http.StatusOK {
		t.Fatalf("manifest = %d: %s", w.Code, w.Body.String())
	}
	for _, target := range []string{
		"http://lightstar/api/v1/instance/uuid-1/bundle",
		"http://lightstar/api/v1/bundle",
	} {
		w = httptest.NewRecorder()
		router.ServeHTTP(w, basicRequest("GET", target, "admin", password, ""))
		if w.Code != http.StatusOK {
			t.Fatalf("list %s = %d: %s", target, w.Code, w.Body.String())
		}
		var list bundleListView
		if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
			t.Fatal(err)
		}
		if list.Total != 1 || list.Items[0].Id != created.Id {
			t.Fatalf("list %s = %+v", target, list)
		}
	}

	// Another user cannot read the captured evidence.
	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("GET", "http://lightstar/api/v1/bundle/"+created.Id, "bob", "bob-secret", ""))
	if w.Code != http.StatusForbidden {
		t.Fatalf("foreign bundle = %d", w.Code)
	}

	// Read-only tokens can read facts but cannot capture (it may snapshot).
	token := createToken(t, router, password, `{"name":"ro","scopes":["instance:r"]}`)
	req = httptest.NewRequest("POST", "http://lightstar/api/v1/instance/uuid-1/bundle", strings.NewReader(""))
	req.Header.Set("Authorization", "Bearer "+token.Token)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("read-only capture = %d", w.Code)
	}
}

func TestV1ForensicsAlias(t *testing.T) {
	password := automationFixture(t)
	initEvidenceStore(t)
	withConsoleLog(t, consoleTranscript("clone", "done", 0, "clone ok"))
	stubDiagnostics(t, diagnostics.Report{InstanceUUID: "uuid-uuid-1", InstanceName: "uuid-1"})
	stubBundleCapture(t)
	router := v1Router()

	w := httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("POST", "http://lightstar/api/v1/instance/uuid-1/forensics", "admin", password, ""))
	if w.Code != http.StatusCreated {
		t.Fatalf("forensics = %d: %s", w.Code, w.Body.String())
	}
	var created bundleResponse
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.Reason != "forensics" {
		t.Fatalf("reason = %q", created.Reason)
	}
}

func TestV1EnvironmentBundle(t *testing.T) {
	password := automationFixture(t)
	initEvidenceStore(t)
	withConsoleLog(t, consoleTranscript("post-create", "failed", 2, "make setup"))
	stubDiagnostics(t, diagnostics.Report{InstanceUUID: "uuid-app-1", InstanceName: "app-1"})
	stubBundleCapture(t)
	seedEnvironment(t, schema.Environment{
		Name: "app", Owner: "admin", Instance: "uuid-app-1", InstanceName: "app-1",
	})
	router := v1Router()

	w := httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("POST", "http://lightstar/api/v1/environment/app/bundle", "admin", password, ""))
	if w.Code != http.StatusCreated {
		t.Fatalf("env bundle = %d: %s", w.Code, w.Body.String())
	}
	var created bundleResponse
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.Environment != "app" {
		t.Fatalf("environment = %q", created.Environment)
	}

	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("GET", "http://lightstar/api/v1/environment/app/bundle", "admin", password, ""))
	if w.Code != http.StatusOK {
		t.Fatalf("env bundle list = %d: %s", w.Code, w.Body.String())
	}
	var list bundleListView
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if list.Total != 1 || list.Items[0].Environment != "app" {
		t.Fatalf("env bundle list = %+v", list)
	}
}
