package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/danieldin95/lightstar/pkg/bootstrap"
	"github.com/danieldin95/lightstar/pkg/compute"
	"github.com/danieldin95/lightstar/pkg/event"
	"github.com/danieldin95/lightstar/pkg/evidence"
	"github.com/danieldin95/lightstar/pkg/libstar"
	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
	"github.com/gorilla/mux"
)

// BundleV1 captures and serves diagnostic bundles. A bundle is the evidence
// the control loop is allowed to read: console transcript, domain XML,
// readiness facts, diagnostics and, when libvirt allows it, a snapshot and a
// screen capture. Captures are content-addressed and survive guest deletion.
type BundleV1 struct{}

func (BundleV1) Router(router *mux.Router) {
	router.HandleFunc("/api/v1/instance/{id}/bundle", BundleV1{}.Create).Methods("POST")
	router.HandleFunc("/api/v1/instance/{id}/forensics", BundleV1{}.Forensics).Methods("POST")
	router.HandleFunc("/api/v1/instance/{id}/bundle", BundleV1{}.ListInstance).Methods("GET")
	router.HandleFunc("/api/v1/environment/{name}/bundle", BundleV1{}.CreateEnvironment).Methods("POST")
	router.HandleFunc("/api/v1/environment/{name}/bundle", BundleV1{}.ListEnvironment).Methods("GET")
	router.HandleFunc("/api/v1/bundle", BundleV1{}.List).Methods("GET")
	router.HandleFunc("/api/v1/bundle/{bundle}", BundleV1{}.Get).Methods("GET")
	router.HandleFunc("/api/v1/bundle/{bundle}", BundleV1{}.Delete).Methods("DELETE")
	router.HandleFunc("/api/v1/bundle/{bundle}/entries/{entry}", BundleV1{}.Entry).Methods("GET")
}

// createGuestSnapshot is injectable so tests do not need libvirt.
var createGuestSnapshot = func(dom *compute.Domain, name string) (string, error) {
	xml := libstar.XML.Encode(&compute.SnapshotXML{Name: name})
	snx, err := dom.CreateSnapshotXML(xml, 0)
	if err != nil {
		return "", err
	}
	_ = snx.Free()
	return name, nil
}

// guestXMLForBundle returns the persistent domain XML with credentials
// removed. Security-info XML and cloud-init user-data are never included.
var guestXMLForBundle = func(dom *compute.Domain, live bool) (string, error) {
	var data string
	var err error
	if live {
		data, err = dom.GetLiveXMLDesc()
	} else {
		data, err = dom.GetXMLDesc(false)
	}
	if err != nil {
		return "", err
	}
	return redactDomainXML(data), nil
}

var domainPassword = regexp.MustCompile(`(passwd\s*=\s*")[^"]*(")`)

// redactDomainXML removes graphical console passwords from evidence XML.
func redactDomainXML(data string) string {
	return domainPassword.ReplaceAllString(data, `${1}redacted${2}`)
}

// guestScreenshot captures the graphical console. It is injectable for tests.
var guestScreenshot = func(dom *compute.Domain) (name, contentType string, data []byte, err error) {
	dir, err := os.MkdirTemp("", "lightstar-screenshot-*")
	if err != nil {
		return "", "", nil, err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "screen.png")
	if err := dom.Screenshot(path); err != nil {
		return "", "", nil, err
	}
	data, err = os.ReadFile(path)
	if err != nil {
		return "", "", nil, err
	}
	switch {
	case len(data) >= 8 && string(data[:8]) == "\x89PNG\r\n\x1a\n":
		return "screenshot.png", "image/png", data, nil
	case len(data) >= 2 && string(data[:2]) == "P6":
		return "screenshot.ppm", "image/x-portable-pixmap", data, nil
	default:
		return "screenshot.bin", "application/octet-stream", data, nil
	}
}

// jsonEvidence marshals one structured evidence entry.
func jsonEvidence(name, kind string, value interface{}) (evidence.File, error) {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return evidence.File{}, err
	}
	return evidence.File{Name: name, Kind: kind, ContentType: "application/json", Data: append(data, '\n')}, nil
}

// captureBundle collects the facts of one guest into a new bundle. Missing
// optional evidence (snapshot, screenshot, console) is recorded as a note
// instead of failing the capture: a bundle with gaps is still useful.
func captureBundle(dom *compute.Domain, user schema.User, reason, environment string) (evidence.Bundle, error) {
	reason = strings.TrimSpace(reason)
	if len(reason) > 200 {
		reason = reason[:200]
	}
	inst := compute.NewInstance(*dom)
	loadInstanceMeta(&inst)
	if environment == "" {
		environment = inst.Labels[EnvironmentLabel]
	}
	bundle := evidence.Bundle{
		Id:           evidence.NewBundleID(),
		InstanceUUID: inst.UUID,
		InstanceName: inst.Name,
		Environment:  environment,
		Owner:        user.Name,
		Reason:       reason,
	}
	notes := make([]string, 0, 4)
	if snapshot, err := createGuestSnapshot(dom, "lightstar-"+bundle.Id); err != nil {
		bundle.SnapshotError = err.Error()
		notes = append(notes, "snapshot: "+err.Error())
	} else {
		bundle.SnapshotID = snapshot
	}
	files := make([]evidence.File, 0, 7)
	report := diagnosticsOf(dom)
	if file, err := jsonEvidence("diagnostics.json", "diagnostics", report); err != nil {
		notes = append(notes, "diagnostics: "+err.Error())
	} else {
		files = append(files, file)
	}
	if file, err := jsonEvidence("facts.json", "facts", report.Observed); err != nil {
		notes = append(notes, "facts: "+err.Error())
	} else {
		files = append(files, file)
	}
	if file, err := jsonEvidence("instance.json", "instance", inst); err != nil {
		notes = append(notes, "instance: "+err.Error())
	} else {
		files = append(files, file)
	}
	for _, item := range []struct {
		name string
		live bool
	}{
		{"vm.xml", false},
		{"vm-live.xml", true},
	} {
		data, err := guestXMLForBundle(dom, item.live)
		if err != nil {
			notes = append(notes, item.name+": "+err.Error())
			continue
		}
		files = append(files, evidence.File{
			Name: item.name, Kind: "xml", ContentType: "application/xml",
			Data: []byte(redactDomainXML(data)),
		})
	}
	if text, _, ok := consoleLogText(dom, consoleLogMaxBytes); ok {
		files = append(files, evidence.File{
			Name: "console.log", Kind: "console", ContentType: "text/plain; charset=utf-8", Data: []byte(text),
		})
		if _, transcript, _ := bootstrap.ParseConsole(text); transcript != "" {
			files = append(files, evidence.File{
				Name: "bootstrap.log", Kind: "transcript", ContentType: "text/plain; charset=utf-8",
				Data: []byte(transcript),
			})
		}
	} else {
		notes = append(notes, "console.log: the guest has no readable console log")
	}
	if name, contentType, data, err := guestScreenshot(dom); err != nil {
		notes = append(notes, "screenshot: "+err.Error())
	} else if int64(len(data)) > evidence.MaxEntryBytes/2 {
		// A very large screen capture is optional evidence; do not let it fail
		// the whole bundle.
		notes = append(notes, "screenshot: capture exceeds the entry size limit")
	} else {
		files = append(files, evidence.File{Name: name, Kind: "screenshot", ContentType: contentType, Data: data})
	}
	bundle.Notes = notes
	created, err := evidence.Create(bundle, files)
	if err != nil {
		return evidence.Bundle{}, err
	}
	event.Publish(event.Event{
		Type: "bundle.created",
		User: automationUser(user),
		Node: "localhost",
		Data: map[string]interface{}{
			"bundleId":    created.Id,
			"instance":    created.InstanceName,
			"uuid":        created.InstanceUUID,
			"environment": created.Environment,
			"snapshotId":  created.SnapshotID,
			"entries":     len(created.Entries),
			"reason":      created.Reason,
		},
	})
	return created, nil
}

// bundleEntryView adds the download URL to an entry.
type bundleEntryView struct {
	evidence.Entry
	URL string `json:"url"`
}

// bundleResponse is the API view of a bundle manifest.
type bundleResponse struct {
	Schema        string            `json:"schema"`
	Id            string            `json:"id"`
	InstanceUUID  string            `json:"instanceUuid"`
	InstanceName  string            `json:"instanceName"`
	Environment   string            `json:"environment,omitempty"`
	Owner         string            `json:"owner,omitempty"`
	SnapshotID    string            `json:"snapshotId,omitempty"`
	SnapshotError string            `json:"snapshotError,omitempty"`
	Reason        string            `json:"reason,omitempty"`
	Notes         []string          `json:"notes,omitempty"`
	CreatedAt     string            `json:"createdAt"`
	Entries       []bundleEntryView `json:"entries"`
}

func bundleView(bundle evidence.Bundle) bundleResponse {
	entries := make([]bundleEntryView, 0, len(bundle.Entries))
	for _, entry := range bundle.Entries {
		entries = append(entries, bundleEntryView{
			Entry: entry,
			URL: "/api/v1/bundle/" + url.PathEscape(bundle.Id) +
				"/entries/" + url.PathEscape(entry.Name),
		})
	}
	return bundleResponse{
		Schema: bundle.Schema, Id: bundle.Id,
		InstanceUUID: bundle.InstanceUUID, InstanceName: bundle.InstanceName,
		Environment: bundle.Environment, Owner: bundle.Owner,
		SnapshotID: bundle.SnapshotID, SnapshotError: bundle.SnapshotError,
		Reason: bundle.Reason, Notes: bundle.Notes, CreatedAt: bundle.CreatedAt,
		Entries: entries,
	}
}

type bundleListView struct {
	Items []bundleResponse `json:"items"`
	Total int              `json:"total"`
}

// Create captures a bundle of the addressed guest. It requires instance:rw
// because the capture may create a domain snapshot.
func (BundleV1) Create(w http.ResponseWriter, r *http.Request) {
	dom, user, ok := v1Guest(w, r)
	if !ok {
		return
	}
	if !HasScope(user, service.ScopeInstanceRW) && !HasScope(user, service.ScopeNodeInstancesRW) {
		dom.Free()
		ErrorJson(w, http.StatusForbidden, "forbidden", "instance:rw or node:instances:rw scope required")
		return
	}
	defer dom.Free()
	reason := strings.TrimSpace(GetQueryOne(r, "reason"))
	if reason == "" {
		reason = "manual"
	}
	bundle, err := captureBundle(dom, user, reason, "")
	if err != nil {
		ErrorJson(w, http.StatusInternalServerError, "bundle_failed", err.Error())
		return
	}
	w.Header().Set("Location", "/api/v1/bundle/"+url.PathEscape(bundle.Id))
	writeJSON(w, http.StatusCreated, bundleView(bundle))
}

// Forensics is the M7 name for the same capture; tests and scripts use it.
func (BundleV1) Forensics(w http.ResponseWriter, r *http.Request) {
	dom, user, ok := v1Guest(w, r)
	if !ok {
		return
	}
	if !HasScope(user, service.ScopeInstanceRW) && !HasScope(user, service.ScopeNodeInstancesRW) {
		dom.Free()
		ErrorJson(w, http.StatusForbidden, "forbidden", "instance:rw or node:instances:rw scope required")
		return
	}
	defer dom.Free()
	bundle, err := captureBundle(dom, user, "forensics", "")
	if err != nil {
		ErrorJson(w, http.StatusInternalServerError, "bundle_failed", err.Error())
		return
	}
	w.Header().Set("Location", "/api/v1/bundle/"+url.PathEscape(bundle.Id))
	writeJSON(w, http.StatusCreated, bundleView(bundle))
}

// CreateEnvironment captures the guest behind a project environment.
func (BundleV1) CreateEnvironment(w http.ResponseWriter, r *http.Request) {
	environment, user, ok := v1Environment(w, r)
	if !ok {
		return
	}
	if !HasScope(user, service.ScopeInstanceRW) && !HasScope(user, service.ScopeNodeInstancesRW) {
		ErrorJson(w, http.StatusForbidden, "forbidden", "instance:rw or node:instances:rw scope required")
		return
	}
	if environment.InstanceName == "" {
		ErrorJson(w, http.StatusNotFound, "not_found", "environment guest is gone")
		return
	}
	dom, err := lookupGuest(environment.InstanceName)
	if err != nil || dom == nil {
		ErrorJson(w, http.StatusNotFound, "not_found", "environment guest is gone")
		return
	}
	defer dom.Free()
	reason := strings.TrimSpace(GetQueryOne(r, "reason"))
	if reason == "" {
		reason = "environment"
	}
	bundle, err := captureBundle(dom, user, reason, environment.Name)
	if err != nil {
		ErrorJson(w, http.StatusInternalServerError, "bundle_failed", err.Error())
		return
	}
	w.Header().Set("Location", "/api/v1/bundle/"+url.PathEscape(bundle.Id))
	writeJSON(w, http.StatusCreated, bundleView(bundle))
}

// ListInstance lists the bundles of one guest.
func (BundleV1) ListInstance(w http.ResponseWriter, r *http.Request) {
	dom, _, ok := v1Guest(w, r)
	if !ok {
		return
	}
	uuid := dom.UUID
	dom.Free()
	items := evidence.List(uuid)
	views := make([]bundleResponse, 0, len(items))
	for _, bundle := range items {
		views = append(views, bundleView(bundle))
	}
	ResponseJson(w, bundleListView{Items: views, Total: len(views)})
}

// ListEnvironment lists bundles by environment name or by its current guest.
func (BundleV1) ListEnvironment(w http.ResponseWriter, r *http.Request) {
	environment, _, ok := v1Environment(w, r)
	if !ok {
		return
	}
	views := make([]bundleResponse, 0, 8)
	for _, bundle := range evidence.List("") {
		if bundle.Environment != environment.Name && bundle.InstanceUUID != environment.Instance {
			continue
		}
		views = append(views, bundleView(bundle))
	}
	ResponseJson(w, bundleListView{Items: views, Total: len(views)})
}

// List returns bundles visible to the caller, optionally filtered by
// ?instance= and ?environment=. Non-admins only see bundles they captured.
func (BundleV1) List(w http.ResponseWriter, r *http.Request) {
	user, ok := GetUser(r)
	if !ok {
		ErrorJson(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return
	}
	instance := strings.TrimSpace(GetQueryOne(r, "instance"))
	environment := strings.TrimSpace(GetQueryOne(r, "environment"))
	views := make([]bundleResponse, 0, 16)
	for _, bundle := range evidence.List(instance) {
		if !isManagerAdmin(user) && bundle.Owner != user.Name {
			continue
		}
		if environment != "" && bundle.Environment != environment {
			continue
		}
		views = append(views, bundleView(bundle))
	}
	ResponseJson(w, bundleListView{Items: views, Total: len(views)})
}

// v1BundleResolve authenticates the caller and resolves the {bundle} id.
func v1BundleResolve(w http.ResponseWriter, r *http.Request) (evidence.Bundle, schema.User, bool) {
	user, ok := GetUser(r)
	if !ok {
		ErrorJson(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return evidence.Bundle{}, schema.User{}, false
	}
	id, _ := GetArg(r, "bundle")
	bundle, found := evidence.Get(id)
	if !found {
		ErrorJson(w, http.StatusNotFound, "not_found", "bundle not found")
		return evidence.Bundle{}, schema.User{}, false
	}
	if !isManagerAdmin(user) && bundle.Owner != user.Name {
		ErrorJson(w, http.StatusForbidden, "forbidden", "bundle belongs to another user")
		return evidence.Bundle{}, schema.User{}, false
	}
	return bundle, user, true
}

// Get returns one bundle manifest.
func (BundleV1) Get(w http.ResponseWriter, r *http.Request) {
	bundle, _, ok := v1BundleResolve(w, r)
	if !ok {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	ResponseJson(w, bundleView(bundle))
}

// Delete removes a bundle. Captures are retained by the store's bound, but an
// operator (or a test) may retire one earlier.
func (BundleV1) Delete(w http.ResponseWriter, r *http.Request) {
	bundle, user, ok := v1BundleResolve(w, r)
	if !ok {
		return
	}
	if !HasScope(user, service.ScopeInstanceRW) && !HasScope(user, service.ScopeNodeInstancesRW) {
		ErrorJson(w, http.StatusForbidden, "forbidden", "instance:rw or node:instances:rw scope required")
		return
	}
	if err := evidence.Delete(bundle.Id); err != nil {
		ErrorJson(w, http.StatusNotFound, "not_found", "bundle not found")
		return
	}
	ResponseJson(w, map[string]string{"message": "deleted", "id": bundle.Id})
}

// Entry downloads one bundle entry with its sha256 so the reader can verify
// the captured bytes.
func (BundleV1) Entry(w http.ResponseWriter, r *http.Request) {
	bundle, _, ok := v1BundleResolve(w, r)
	if !ok {
		return
	}
	name, _ := GetArg(r, "entry")
	path, entry, err := evidence.Open(bundle.Id, name)
	if err != nil {
		ErrorJson(w, http.StatusNotFound, "not_found", "bundle entry not found")
		return
	}
	file, err := os.Open(path)
	if err != nil {
		ErrorJson(w, http.StatusNotFound, "not_found", "bundle entry not found")
		return
	}
	defer file.Close()
	w.Header().Set("Content-Type", entry.ContentType)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-LightStar-SHA256", entry.SHA256)
	w.Header().Set("ETag", `"`+entry.SHA256+`"`)
	w.Header().Set("Content-Disposition",
		fmt.Sprintf("inline; filename=%q", entry.Name))
	http.ServeContent(w, r, entry.Name, time.Time{}, file)
}
