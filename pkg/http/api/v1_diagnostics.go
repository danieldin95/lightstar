package api

import (
	"fmt"
	"net/http"
	"time"

	"github.com/danieldin95/lightstar/pkg/compute"
	"github.com/danieldin95/lightstar/pkg/diagnostics"
	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/gorilla/mux"
)

// DiagnosticsV1 exposes the environment-side verdict of a guest. The control
// loop uses it before any model call: an envSide verdict is acted on directly
// with suggestedAction, everything else goes to business attribution.
type DiagnosticsV1 struct{}

func (DiagnosticsV1) Router(router *mux.Router) {
	router.HandleFunc("/api/v1/instance/{id}/diagnostics", DiagnosticsV1{}.Get).Methods("GET")
	router.HandleFunc("/api/v1/environment/{name}/diagnostics", DiagnosticsV1{}.Environment).Methods("GET")
	router.HandleFunc("/api/v1/instance/{id}/bootstrap/retry", DiagnosticsV1{}.Retry).Methods("POST")
	router.HandleFunc("/api/v1/environment/{name}/bootstrap/retry", DiagnosticsV1{}.RetryEnvironment).Methods("POST")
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

// retryBootstrap re-runs the saved setup script inside the guest through
// qemu-guest-agent. The bootstrap stores it under /var/lib/lightstar-bootstrap.
func retryBootstrap(dom *compute.Domain) error {
	if err := dom.GuestPing(); err != nil {
		return fmt.Errorf("guest agent is not connected: %s", err)
	}
	if _, err := dom.GuestExec("/bin/sh /var/lib/lightstar-bootstrap/retry.sh"); err != nil {
		return err
	}
	return nil
}

// Retry re-runs the project setup of one guest.
func (DiagnosticsV1) Retry(w http.ResponseWriter, r *http.Request) {
	dom, _, ok := v1Guest(w, r)
	if !ok {
		return
	}
	defer dom.Free()
	if err := retryBootstrap(dom); err != nil {
		ErrorJson(w, http.StatusConflict, "bootstrap_retry", err.Error())
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	ResponseJson(w, map[string]string{"status": "running"})
}

// RetryEnvironment re-runs the project setup of the guest behind an environment.
func (DiagnosticsV1) RetryEnvironment(w http.ResponseWriter, r *http.Request) {
	environment, _, ok := v1Environment(w, r)
	if !ok {
		return
	}
	if environment.InstanceName == "" {
		ErrorJson(w, http.StatusConflict, "bootstrap_retry", "environment has no guest")
		return
	}
	dom, err := lookupGuest(environment.InstanceName)
	if err != nil || dom == nil {
		ErrorJson(w, http.StatusNotFound, "bootstrap_retry", "guest not found")
		return
	}
	defer dom.Free()
	if err := retryBootstrap(dom); err != nil {
		ErrorJson(w, http.StatusConflict, "bootstrap_retry", err.Error())
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	ResponseJson(w, map[string]string{"status": "running"})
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
