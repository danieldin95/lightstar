package api

import (
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/danieldin95/lightstar/pkg/bootstrap"
	"github.com/danieldin95/lightstar/pkg/compute"
	"github.com/danieldin95/lightstar/pkg/diagnostics"
	"github.com/danieldin95/lightstar/pkg/event"
	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
	"github.com/danieldin95/lightstar/pkg/storage"
)

// factsConsoleLimit bounds how much of the serial transcript the facts
// collector reads. It is larger than the UI tail because diagnostics needs the
// bootstrap markers that follow a noisy boot.
const factsConsoleLimit int64 = 256 * 1024

// fileExists is a variable so tests can describe disks without touching the
// host filesystem.
var fileExists = func(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// v1Guest authenticates the caller and resolves the {id} guest, verifying
// ownership. It writes the v1 error envelope and returns false when the request
// must stop; the caller owns the returned domain and must free it.
func v1Guest(w http.ResponseWriter, r *http.Request) (*compute.Domain, schema.User, bool) {
	user, ok := GetUser(r)
	if !ok {
		ErrorJson(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return nil, schema.User{}, false
	}
	id, _ := GetArg(r, "id")
	if id == "" {
		ErrorJson(w, http.StatusBadRequest, "invalid_id", "guest id is required")
		return nil, schema.User{}, false
	}
	dom, err := lookupGuest(id)
	if err != nil || dom == nil {
		ErrorJson(w, http.StatusNotFound, "not_found", "guest not found")
		return nil, schema.User{}, false
	}
	if !CanAccessInstance(&user, "", dom.UUID, dom.Name) {
		_ = dom.Free()
		ErrorJson(w, http.StatusForbidden, "forbidden", "access to instance denied")
		return nil, schema.User{}, false
	}
	return dom, user, true
}

// v1Environment authenticates the caller and resolves the {name} environment.
func v1Environment(w http.ResponseWriter, r *http.Request) (schema.Environment, schema.User, bool) {
	user, ok := GetUser(r)
	if !ok {
		ErrorJson(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return schema.Environment{}, schema.User{}, false
	}
	if service.SERVICE.Environments == nil {
		ErrorJson(w, http.StatusNotFound, "not_found", "environment not found")
		return schema.Environment{}, schema.User{}, false
	}
	name, _ := GetArg(r, "name")
	environment, ok := service.SERVICE.Environments.Get(name)
	if !ok {
		ErrorJson(w, http.StatusNotFound, "not_found", "environment not found")
		return schema.Environment{}, schema.User{}, false
	}
	if !ownerOrAdmin(user, environment) {
		ErrorJson(w, http.StatusForbidden, "forbidden", "environment belongs to another user")
		return schema.Environment{}, schema.User{}, false
	}
	return environment, user, true
}

// secondsSince parses an RFC3339 timestamp and returns the whole seconds since
// then. A missing or future timestamp yields zero so age checks fall back to
// their grace window instead of firing immediately.
func secondsSince(stamp string) int64 {
	if stamp == "" {
		return 0
	}
	at, err := time.Parse(time.RFC3339, stamp)
	if err != nil {
		return 0
	}
	age := time.Since(at)
	if age < 0 {
		return 0
	}
	return int64(age.Seconds())
}

// consoleLogText reads the serial transcript of a guest. ok is false when the
// guest has no console log or the file cannot be read.
func consoleLogText(dom *compute.Domain, limit int64) (text, path string, ok bool) {
	path, err := consoleLogFor(dom)
	if err != nil || path == "" {
		return "", "", false
	}
	text, _, err = readConsoleLog(path, limit)
	if err != nil {
		return "", path, false
	}
	return text, path, true
}

// gatherGuestFacts collects the raw facts the environment classifier needs.
func gatherGuestFacts(dom *compute.Domain) diagnostics.Input {
	inst := compute.NewInstance(*dom)
	loadInstanceMeta(&inst)
	in := diagnostics.Input{
		InstanceUUID: inst.UUID,
		InstanceName: inst.Name,
		State:        inst.State,
		GuestAgent:   "unavailable",
		Environment:  inst.Labels[EnvironmentLabel],
		// Without a recorded creation time the guest may be old, so start at
		// the grace boundary instead of holding it in "boot in progress".
		AgeSeconds: diagnostics.DefaultGraceSeconds,
	}
	if service.SERVICE.Meta != nil {
		if meta, ok := service.SERVICE.Meta.Get(inst.Name); ok {
			in.Environment = meta.Labels[EnvironmentLabel]
			if meta.CreatedAt != "" {
				in.AgeSeconds = secondsSince(meta.CreatedAt)
			}
		}
	}
	if text, _, ok := consoleLogText(dom, factsConsoleLimit); ok {
		in.HasConsoleLog = true
		in.Console = text
		status, _, _ := bootstrap.ParseConsole(text)
		in.Bootstrap = status
		in.BootstrapAgeSeconds = secondsSince(status.At)
	}
	if ip, viaAgent, err := guestAddress(dom); err == nil {
		in.IP = ip
		if viaAgent || dom.GuestPing() == nil {
			in.GuestAgent = "ok"
		}
		in.SSHReachable = sshReachableAddr(ip, 22)
	} else if dom.GuestPing() == nil {
		in.GuestAgent = "ok"
	}
	in.Ready = inst.State == "running" && in.IP != "" && in.SSHReachable
	if xmlObj := compute.NewDomainXMLFromDom(dom, false); xmlObj != nil {
		for _, disk := range xmlObj.Devices.Disks {
			// Only real disks count: a missing cloud-init seed ISO must not be
			// reported as a lost backing file.
			if disk.Device != "" && disk.Device != "disk" {
				continue
			}
			if disk.Source.File == "" {
				continue
			}
			path := storage.PATH.Unix(disk.Source.File)
			in.Disks = append(in.Disks, diagnostics.DiskFact{Path: path, Present: fileExists(path)})
		}
	}
	return in
}

// buildDiagnostics is injectable so handler tests can describe a verdict
// without libvirt; the classifier itself is covered by package tests.
var buildDiagnostics = func(dom *compute.Domain) diagnostics.Report {
	return diagnostics.Classify(gatherGuestFacts(dom))
}

// faultSeen remembers the last environment fault reported per guest so a
// polling observer does not flood the event stream with duplicates.
var faultSeen sync.Map

// observeDiagnostics publishes instance.failed the first time a guest is seen
// in a new environment-fault class, and forgets it once the guest is healthy.
func observeDiagnostics(report diagnostics.Report, user string) {
	if report.InstanceUUID == "" {
		return
	}
	if report.ErrorClass == diagnostics.ClassNone || report.Pending || !report.EnvSide {
		faultSeen.Delete(report.InstanceUUID)
		return
	}
	if previous, ok := faultSeen.Load(report.InstanceUUID); ok && previous == report.ErrorClass {
		return
	}
	faultSeen.Store(report.InstanceUUID, report.ErrorClass)
	event.Publish(event.Event{
		Type: "instance.failed",
		User: user,
		Node: "localhost",
		Data: map[string]interface{}{
			"name":            report.InstanceName,
			"uuid":            report.InstanceUUID,
			"environment":     report.Environment,
			"errorClass":      report.ErrorClass,
			"stage":           report.Stage,
			"exitCode":        report.ExitCode,
			"suggestedAction": report.SuggestedAction,
			"classifier":      report.Classifier,
		},
	})
}

// resetFaultSeen clears the diagnostics event dedupe state (tests).
func resetFaultSeen() {
	faultSeen.Range(func(key, _ interface{}) bool {
		faultSeen.Delete(key)
		return true
	})
}
