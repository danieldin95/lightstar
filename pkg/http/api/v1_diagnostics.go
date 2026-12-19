package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/danieldin95/lightstar/pkg/bootstrap"
	"github.com/danieldin95/lightstar/pkg/compute"
	"github.com/danieldin95/lightstar/pkg/diagnostics"
	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
	"github.com/gorilla/mux"
)

// DiagnosticsV1 exposes the environment-side verdict of a guest. The control
// loop uses it before any model call: an envSide verdict is acted on directly
// with suggestedAction, everything else goes to business attribution.
type DiagnosticsV1 struct{}

func (DiagnosticsV1) Router(router *mux.Router) {
	router.HandleFunc("/api/v1/instance/{id}/diagnostics", DiagnosticsV1{}.Get).Methods("GET")
	router.HandleFunc("/api/v1/environment/{name}/diagnostics", DiagnosticsV1{}.Environment).Methods("GET")
	router.HandleFunc("/api/v1/instance/{id}/bootstrap/rerun", DiagnosticsV1{}.Rerun).Methods("POST")
	router.HandleFunc("/api/v1/environment/{name}/bootstrap/rerun", DiagnosticsV1{}.RerunEnvironment).Methods("POST")
}

// Get returns the diagnostics of one guest.
func (DiagnosticsV1) Get(w http.ResponseWriter, r *http.Request) {
	dom, user, ok := v1Guest(w, r)
	if !ok {
		return
	}
	defer dom.Free()
	report := buildDiagnostics(dom)
	observeDiagnostics(report, automationUser(user))
	w.Header().Set("Cache-Control", "no-store")
	ResponseJson(w, report)
}

// Rerun re-runs the project bootstrap of one guest.
func (DiagnosticsV1) Rerun(w http.ResponseWriter, r *http.Request) {
	dom, user, ok := v1Guest(w, r)
	if !ok {
		return
	}
	defer dom.Free()
	environment, ok := environmentForGuest(dom)
	if !ok {
		ErrorJson(w, http.StatusConflict, "rerun_bootstrap", "guest has no project environment to rerun")
		return
	}
	if !ownerOrAdmin(user, environment) {
		ErrorJson(w, http.StatusForbidden, "forbidden", "environment belongs to another user")
		return
	}
	rerunBootstrap(w, dom, environment, rerunCatalogAuth(r))
}

// RerunEnvironment re-runs the project bootstrap of the guest behind an environment.
func (DiagnosticsV1) RerunEnvironment(w http.ResponseWriter, r *http.Request) {
	environment, _, ok := v1Environment(w, r)
	if !ok {
		return
	}
	if environment.InstanceName == "" {
		ErrorJson(w, http.StatusConflict, "rerun_bootstrap", "environment has no guest")
		return
	}
	dom, err := lookupGuest(environment.InstanceName)
	if err != nil || dom == nil {
		ErrorJson(w, http.StatusNotFound, "rerun_bootstrap", "guest not found")
		return
	}
	defer dom.Free()
	rerunBootstrap(w, dom, environment, rerunCatalogAuth(r))
}

// rerunCatalogAuth reads the optional manager-supplied catalog snapshot from a
// rerun request. A PolarStar-managed environment carries its owner's snapshot
// on rerun (an empty snapshot is authoritative: the owner has no Codex auth,
// so the node must not fall back to another account or its own catalog).
func rerunCatalogAuth(r *http.Request) *schema.CatalogAuthExport {
	if r == nil || r.Body == nil {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil || strings.TrimSpace(string(data)) == "" {
		return nil
	}
	var body struct {
		CatalogAuth *schema.CatalogAuthExport `json:"catalogAuth,omitempty"`
	}
	if json.Unmarshal(data, &body) != nil || body.CatalogAuth == nil {
		return nil
	}
	return body.CatalogAuth
}

// rerunPreflightTimeout bounds the repository access test of a rerun so an
// unreachable git host cannot pin the diagnostics dialog.
var rerunPreflightTimeout = 20 * time.Second

// errRerunPreflightTimeout reports that the repository access test hit the bound.
var errRerunPreflightTimeout = errors.New("repository access test timed out")

// rerunKnownHosts re-verifies the project (and the optional automation
// repository) on the server and captures the known hosts entries the rerun
// needs for strict host checking.
func rerunKnownHosts(cfg bootstrap.Config) (string, error) {
	known, err := rerunPreflight(cfg.RepoURL, cfg.Ref, cfg.DeployKey)
	if err != nil {
		return "", err
	}
	if cfg.Auto == nil || strings.TrimSpace(cfg.Auto.URL) == "" {
		return known, nil
	}
	autoKey := cfg.Auto.DeployKey
	if strings.TrimSpace(autoKey) == "" {
		// The automation repository reuses the project deploy key when it has
		// no credential of its own.
		autoKey = cfg.DeployKey
	}
	autoKnown, err := rerunPreflight(cfg.Auto.URL, cfg.Auto.Ref, autoKey)
	if err != nil {
		return "", fmt.Errorf("automation repository: %w", err)
	}
	return bootstrap.JoinKnownHosts(known, autoKnown), nil
}

// rerunPreflight bounds one repository access test so an unreachable git host
// cannot pin the diagnostics dialog.
func rerunPreflight(repoURL, ref, privateKey string) (string, error) {
	type result struct {
		known string
		err   error
	}
	done := make(chan result, 1)
	go func() {
		known, err := preflightProject(repoURL, ref, privateKey)
		done <- result{known: known, err: err}
	}()
	select {
	case res := <-done:
		return res.known, res.err
	case <-time.After(rerunPreflightTimeout):
		return "", errRerunPreflightTimeout
	}
}

// environmentForGuest finds the project environment that owns a guest.
func environmentForGuest(dom *compute.Domain) (schema.Environment, bool) {
	inst := compute.NewInstance(*dom)
	loadInstanceMeta(&inst)
	name := strings.TrimSpace(inst.Labels[EnvironmentLabel])
	if name == "" || service.SERVICE.Environments == nil {
		return schema.Environment{}, false
	}
	return service.SERVICE.Environments.Get(name)
}

// rerunBootstrap re-runs the bootstrap of an existing guest through the guest
// agent. The server rebuilds the first-boot script from the environment spec,
// so the rerun republishes the console transcript that the diagnostics verdict
// and the bootstrap log are parsed from.
func rerunBootstrap(w http.ResponseWriter, dom *compute.Domain, environment schema.Environment,
	catalogAuth *schema.CatalogAuthExport) {
	if err := dom.GuestPing(); err != nil {
		ErrorJson(w, http.StatusConflict, "guest_agent_unavailable",
			"guest agent is not connected: "+err.Error())
		return
	}
	cfg, err := environmentBootstrapConfig(environment, catalogAuth)
	if err != nil {
		ErrorJson(w, http.StatusUnprocessableEntity, "invalid_project", err.Error())
		return
	}
	knownHosts, err := rerunKnownHosts(cfg)
	if errors.Is(err, errRerunPreflightTimeout) {
		ErrorJson(w, http.StatusGatewayTimeout, "project_timeout", err.Error())
		return
	}
	if err != nil {
		ErrorJson(w, http.StatusUnprocessableEntity, "project_unreachable", err.Error())
		return
	}
	cfg.KnownHosts = knownHosts
	command, err := bootstrap.RerunCommand(cfg)
	if err != nil {
		ErrorJson(w, http.StatusUnprocessableEntity, "invalid_project", err.Error())
		return
	}
	if _, err := dom.GuestExec(command); err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "guest-exec") {
			ErrorJson(w, http.StatusConflict, "guest_exec_disabled",
				"guest-exec is disabled by the guest agent; enable it in the guest to rerun the bootstrap")
			return
		}
		ErrorJson(w, http.StatusConflict, "rerun_bootstrap", err.Error())
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	ResponseJson(w, map[string]string{"status": "rerunning"})
}

// environmentBootstrapConfig rebuilds the bootstrap inputs of an environment so
// a rerun uses what the first boot used: the template/image login user, the
// project repository path and the stored deploy key.
func environmentBootstrapConfig(environment schema.Environment,
	override ...*schema.CatalogAuthExport) (bootstrap.Config, error) {
	repoURL := strings.TrimSpace(environment.Project.Url)
	if repoURL == "" {
		return bootstrap.Config{}, fmt.Errorf("environment has no project url")
	}
	user := strings.TrimSpace(environment.LoginUser)
	if user == "" {
		if user = strings.TrimSpace(environmentLoginUser(environment)); user == "" {
			user = "ubuntu"
		}
	}
	repoPath := strings.TrimSpace(environment.Project.Path)
	if repoPath == "" {
		repoPath = schema.UserHome(user) + "/repo"
	}
	cfg := bootstrap.Config{
		User:       user,
		RepoURL:    repoURL,
		Ref:        strings.TrimSpace(environment.Project.Ref),
		RepoPath:   repoPath,
		PostCreate: environment.Project.PostCreate,
		Rerun:      true,
	}
	key, err := resolveEnvironmentAuth(environment.Project.Auth, "auth")
	if err != nil {
		return bootstrap.Config{}, err
	}
	cfg.DeployKey = key
	if environment.Project.Auto != nil && strings.TrimSpace(environment.Project.Auto.Url) != "" {
		auto := environment.Project.Auto
		autoPath := strings.TrimSpace(auto.Path)
		if autoPath == "" {
			autoPath = schema.UserHome(user) + "/star-auto"
		}
		autoKey, err := resolveEnvironmentAuth(auto.Auth, "project.auto.auth")
		if err != nil {
			return bootstrap.Config{}, err
		}
		cfg.Auto = &bootstrap.AutoRepo{
			URL:       strings.TrimSpace(auto.Url),
			Ref:       strings.TrimSpace(auto.Ref),
			Path:      autoPath,
			Dir:       strings.TrimSpace(auto.Dir),
			DeployKey: autoKey,
		}
	}
	var catalog *schema.CatalogAuthExport
	if len(override) > 0 {
		catalog = override[0]
	}
	if catalog != nil {
		// A supplied snapshot, including an empty one, is authoritative: the
		// manager already resolved the owner's per-account auth.
		applyCatalogAuth(&cfg, *catalog)
	} else if service.SERVICE.CatalogAuths != nil {
		auth, err := service.SERVICE.CatalogAuths.SnapshotFor(environment.Owner)
		if err != nil {
			return bootstrap.Config{}, fmt.Errorf("catalog auth: %v", err)
		}
		applyCatalogAuth(&cfg, auth)
	}
	return cfg, nil
}

// environmentLoginUser recovers the login user the environment was created
// with, mirroring the template/image defaults applied at creation.
func environmentLoginUser(environment schema.Environment) string {
	if name := strings.TrimSpace(environment.Template); name != "" {
		if service.SERVICE.Templates != nil {
			if template, ok := service.SERVICE.Templates.Get(name); ok {
				return template.DefaultUser
			}
		}
		// A deleted template cannot be consulted; fall back to the image.
	}
	if name := strings.TrimSpace(environment.Image); name != "" && service.SERVICE.Images != nil {
		if image, ok := service.SERVICE.Images.Get(name); ok {
			return image.DefaultUser
		}
	}
	return ""
}

// Environment returns the diagnostics of the guest behind an environment and
// always names that environment, even when the guest labels were lost.
func (DiagnosticsV1) Environment(w http.ResponseWriter, r *http.Request) {
	environment, user, ok := v1Environment(w, r)
	if !ok {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if environment.InstanceName == "" {
		report := guestMissingReport(environment)
		observeDiagnostics(report, automationUser(user))
		ResponseJson(w, report)
		return
	}
	dom, err := lookupGuest(environment.InstanceName)
	if err != nil || dom == nil {
		report := guestMissingReport(environment)
		observeDiagnostics(report, automationUser(user))
		ResponseJson(w, report)
		return
	}
	defer dom.Free()
	report := buildDiagnostics(dom)
	report.Environment = environment.Name
	observeDiagnostics(report, automationUser(user))
	ResponseJson(w, report)
}

// diagnosticsOf is the shared environment verdict used by the bundle and diff
// endpoints; it keeps the diagnostics construction in one place.
func diagnosticsOf(dom *compute.Domain) diagnostics.Report {
	return buildDiagnostics(dom)
}

// guestMissingReport describes an environment whose guest no longer exists.
// The environment record is still useful evidence, so this is a verdict rather
// than a 404.
func guestMissingReport(environment schema.Environment) diagnostics.Report {
	return diagnostics.Report{
		Classifier:      diagnostics.ClassifierVersion,
		InstanceUUID:    environment.Instance,
		InstanceName:    environment.InstanceName,
		Environment:     environment.Name,
		ErrorClass:      diagnostics.ClassGuestMissing,
		Stage:           "runtime",
		EnvSide:         true,
		SuggestedAction: diagnostics.ActionReprovision,
		Detail:          "the environment guest no longer exists",
		EvidenceRefs:    []string{"environment:" + environment.Name},
		CapturedAt:      time.Now().Format(time.RFC3339),
	}
}
