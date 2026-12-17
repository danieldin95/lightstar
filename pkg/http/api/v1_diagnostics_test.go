package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/danieldin95/lightstar/pkg/bootstrap"
	"github.com/danieldin95/lightstar/pkg/compute"
	"github.com/danieldin95/lightstar/pkg/diagnostics"
	"github.com/danieldin95/lightstar/pkg/event"
	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
)

// TestEnvironmentBootstrapConfig checks that a rerun rebuilds the bootstrap the
// environment was created with, including the deploy key from the secret store.
func TestEnvironmentBootstrapConfig(t *testing.T) {
	automationFixture(t)
	if err := service.SERVICE.Templates.Add(schema.Template{
		Name: "lab", Version: "v1", Image: "ubuntu-24.04", OsFamily: "ubuntu", DefaultUser: "dev",
	}); err != nil {
		t.Fatal(err)
	}
	if err := service.SERVICE.Images.Add(schema.Image{
		Name: "ubuntu-24.04", DefaultUser: "imguser",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.SERVICE.Secrets.CreateDeployKey("deploy"); err != nil {
		t.Fatal(err)
	}
	if _, err := service.SERVICE.Secrets.CreateDeployKey("auto-deploy"); err != nil {
		t.Fatal(err)
	}
	environment := schema.Environment{
		Name: "app", Template: "lab", Image: "ubuntu-24.04", LoginUser: "dev",
		Project: schema.EnvironmentProject{
			Url: "git@github.com:acme/app.git", Ref: "main", PostCreate: "make setup",
			Auth: schema.EnvironmentAuth{Type: "ssh_deploy_key", SecretRef: "deploy"},
			Auto: &schema.EnvironmentAuto{
				Url: "git@github.com:acme/star-auto.git", Ref: "auto-main", Dir: ".star/auto",
				Auth: schema.EnvironmentAuth{Type: "ssh_deploy_key", SecretRef: "auto-deploy"},
			},
		},
	}
	cfg, err := environmentBootstrapConfig(environment)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Rerun || cfg.User != "dev" || cfg.RepoPath != "/home/dev/repo" ||
		cfg.RepoURL != "git@github.com:acme/app.git" || cfg.Ref != "main" ||
		cfg.PostCreate != "make setup" || cfg.DeployKey == "" {
		t.Fatalf("config = %+v", cfg)
	}
	if cfg.Auto == nil || cfg.Auto.URL != "git@github.com:acme/star-auto.git" ||
		cfg.Auto.Ref != "auto-main" || cfg.Auto.Path != "/home/dev/star-auto" ||
		cfg.Auto.Dir != ".star/auto" || cfg.Auto.DeployKey == "" ||
		cfg.Auto.DeployKey == cfg.DeployKey {
		t.Fatalf("auto config = %+v", cfg.Auto)
	}
	// An explicit project path wins over the default checkout location.
	environment.Project.Path = "/srv/app"
	if cfg, err = environmentBootstrapConfig(environment); err != nil || cfg.RepoPath != "/srv/app" {
		t.Fatalf("config = %+v, err = %v", cfg, err)
	}
	// A recorded login user wins over a changed template default.
	environment.LoginUser = "pinned"
	if cfg, err = environmentBootstrapConfig(environment); err != nil || cfg.User != "pinned" {
		t.Fatalf("config = %+v, err = %v", cfg, err)
	}
	// Environments created from a legacy image use that image's default user.
	environment.LoginUser, environment.Template, environment.Project.Path = "", "", ""
	if cfg, err = environmentBootstrapConfig(environment); err != nil || cfg.User != "imguser" ||
		cfg.RepoPath != "/home/imguser/repo" {
		t.Fatalf("config = %+v, err = %v", cfg, err)
	}
	// root's home is /root, not /home/root.
	environment.LoginUser = "root"
	environment.Project.Path = ""
	environment.Project.Url = "git@github.com:acme/app.git"
	if cfg, err = environmentBootstrapConfig(environment); err != nil ||
		cfg.RepoPath != "/root/repo" || cfg.Auto == nil || cfg.Auto.Path != "/root/star-auto" {
		t.Fatalf("root config = %+v, err = %v", cfg, err)
	}
	environment.Project.Url = ""
	if _, err = environmentBootstrapConfig(environment); err == nil {
		t.Fatal("environment without a project url was accepted")
	}
}

// TestRerunKnownHostsSeparateAuto checks that a rerun re-verifies both
// repositories and keeps both known hosts entries for strict host checking.
func TestRerunKnownHostsSeparateAuto(t *testing.T) {
	old := preflightProject
	t.Cleanup(func() { preflightProject = old })
	preflightProject = func(url, ref, key string) (string, error) {
		if url == "git@github.com:acme/star-auto.git" {
			return "github.com ssh-ed25519 AUTO\n", nil
		}
		return "github.com ssh-ed25519 PROJECT\n", nil
	}
	known, err := rerunKnownHosts(bootstrap.Config{
		RepoURL: "git@github.com:acme/app.git", Ref: "main", DeployKey: "project-key",
		Auto: &bootstrap.AutoRepo{URL: "git@github.com:acme/star-auto.git", Ref: "auto-main", DeployKey: "auto-key"},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"github.com ssh-ed25519 PROJECT", "github.com ssh-ed25519 AUTO"} {
		if !strings.Contains(known, want) {
			t.Fatalf("known hosts missing %q: %q", want, known)
		}
	}
	// Without an automation credential the rerun preflights both repositories
	// with the project deploy key.
	var keys []string
	preflightProject = func(url, ref, key string) (string, error) {
		keys = append(keys, key)
		return "github.com ssh-ed25519 AAAA\n", nil
	}
	if _, err := rerunKnownHosts(bootstrap.Config{
		RepoURL: "git@github.com:acme/app.git", DeployKey: "project-key",
		Auto: &bootstrap.AutoRepo{URL: "git@github.com:acme/star-auto.git"},
	}); err != nil {
		t.Fatal(err)
	}
	if len(keys) != 2 || keys[0] != "project-key" || keys[1] != "project-key" {
		t.Fatalf("rerun preflight keys = %v", keys)
	}
}

// TestV1RerunEndpoints checks that the rerun bootstrap endpoints are routed and
// reject guests and environments they cannot rebuild the bootstrap for.
func TestV1RerunEndpoints(t *testing.T) {
	password := automationFixture(t)
	router := v1Router()
	fakeV1Lookup(t, map[string]*compute.Domain{
		"uuid-1": {Name: "ci-1", UUID: "uuid-1"},
	})
	w := httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("POST", "http://lightstar/api/v1/instance/uuid-1/bootstrap/rerun",
		"admin", password, ""))
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "no project environment") {
		t.Fatalf("guest without environment = %d: %s", w.Code, w.Body.String())
	}
	seedEnvironment(t, schema.Environment{
		Name: "app", Image: "ubuntu-24.04", Owner: "admin",
		InstanceName: "gone", Project: schema.EnvironmentProject{Url: "https://example.com/app.git"},
	})
	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("POST", "http://lightstar/api/v1/environment/app/bootstrap/rerun",
		"admin", password, ""))
	if w.Code != http.StatusNotFound {
		t.Fatalf("environment without guest = %d: %s", w.Code, w.Body.String())
	}
}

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
