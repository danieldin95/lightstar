package api

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/danieldin95/lightstar/pkg/bootstrap"
	"github.com/danieldin95/lightstar/pkg/compute"
	"github.com/danieldin95/lightstar/pkg/service"
	"github.com/gorilla/mux"
)

// LogsV1 indexes the host-side evidence logs of a guest. The index carries a
// sha256 per log so a read-only facts consumer can store the reference and
// detect a changed transcript without downloading it again.
type LogsV1 struct{}

func (LogsV1) Router(router *mux.Router) {
	router.HandleFunc("/api/v1/instance/{id}/logs", LogsV1{}.List).Methods("GET")
	router.HandleFunc("/api/v1/instance/{id}/logs/{name}", LogsV1{}.Get).Methods("GET")
}

// logRef is one indexed log.
type logRef struct {
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	URL       string `json:"url"`
	SHA256    string `json:"sha256"`
	Size      int64  `json:"size"`
	FirstSeen string `json:"firstSeen,omitempty"`
	UpdatedAt string `json:"updatedAt,omitempty"`
}

// logListView is the response of GET /api/v1/instance/{id}/logs.
type logListView struct {
	Instance    string   `json:"instance"`
	UUID        string   `json:"uuid"`
	State       string   `json:"state"`
	Environment string   `json:"environment,omitempty"`
	CapturedAt  string   `json:"capturedAt"`
	Items       []logRef `json:"items"`
	Notes       []string `json:"notes,omitempty"`
}

// consoleFileMeta hashes the whole transcript on disk; tests replace it.
var consoleFileMeta = func(path string) (int64, time.Time, string, error) {
	file, err := os.Open(path)
	if err != nil {
		return 0, time.Time{}, "", err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return 0, time.Time{}, "", err
	}
	hasher := sha256.New()
	if _, err := io.Copy(hasher, file); err != nil {
		return 0, time.Time{}, "", err
	}
	return info.Size(), info.ModTime(), hex.EncodeToString(hasher.Sum(nil)), nil
}

// logURL renders the download path of one log reference.
func logURL(uuid, name string) string {
	return "/api/v1/instance/" + uuid + "/logs/" + name
}

const aiReportMaxBytes = 1 << 20

// The AI report lives in the project checkout of the guest. The bootstrap env
// file records the checkout path (which may not be the current build default),
// so read it through the guest agent instead of assuming a path on the host.
const aiReportReadCommand = `env=/var/lib/lightstar-bootstrap/env
repo=$(sed -n 's/^BOOT_REPO=//p' "$env" 2>/dev/null | tail -n 1)
[ -n "$repo" ] || repo="$HOME/repo"
report="$repo/.star/ai-report.md"
[ -r "$report" ] || exit 44
head -c ` + "1048576" + ` "$report"`

var errAIReportMissing = errors.New("the guest has no AI report")

// readGuestAIReport is a variable so API tests can stub the guest agent.
var readGuestAIReport = func(dom *compute.Domain) (string, error) {
	stdout, stderr, code, err := dom.GuestExecWait(aiReportReadCommand, 5*time.Second)
	if err != nil {
		return "", err
	}
	if code == aiReportMissingCode {
		return "", errAIReportMissing
	}
	if code != 0 {
		return "", fmt.Errorf("read ai-report failed (rc=%d): %s", code, strings.TrimSpace(stderr))
	}
	return stdout, nil
}

const aiReportMissingCode = 44

func aiReportRef(uuid, firstSeen, report string) logRef {
	sum := sha256.Sum256([]byte(report))
	return logRef{
		Name:      "ai-report",
		Kind:      "ai-report",
		URL:       logURL(uuid, "ai-report"),
		SHA256:    hex.EncodeToString(sum[:]),
		Size:      int64(len(report)),
		FirstSeen: firstSeen,
	}
}

// List returns the console and bootstrap transcripts with their digests.
func (LogsV1) List(w http.ResponseWriter, r *http.Request) {
	dom, _, ok := v1Guest(w, r)
	if !ok {
		return
	}
	defer dom.Free()
	inst := compute.NewInstance(*dom)
	loadInstanceMeta(&inst)
	payload := logListView{
		Instance:    inst.Name,
		UUID:        inst.UUID,
		State:       inst.State,
		Environment: inst.Labels[EnvironmentLabel],
		CapturedAt:  time.Now().Format(time.RFC3339),
		Items:       make([]logRef, 0, 2),
	}
	firstSeen := ""
	if meta, ok := service.SERVICE.Meta.Get(inst.Name); ok {
		firstSeen = meta.CreatedAt
	}
	path, err := consoleLogFor(dom)
	if errors.Is(err, compute.ErrNoConsoleLog) {
		payload.Notes = append(payload.Notes, "the guest has no console log")
	} else if err != nil {
		ErrorJson(w, http.StatusServiceUnavailable, "console_log", err.Error())
		return
	} else if size, updated, sum, err := consoleFileMeta(path); err != nil {
		if !os.IsNotExist(err) {
			ErrorJson(w, http.StatusInternalServerError, "console_log", err.Error())
			return
		}
		payload.Notes = append(payload.Notes, "the console log has not been written yet")
	} else {
		payload.Items = append(payload.Items, logRef{
			Name:      "console",
			Kind:      "console",
			URL:       logURL(inst.UUID, "console"),
			SHA256:    sum,
			Size:      size,
			FirstSeen: firstSeen,
			UpdatedAt: updated.Format(time.RFC3339),
		})
		// The bootstrap transcript is a view over the console log, not a
		// second file; index it separately so a consumer can subscribe to it.
		if text, _, ok := consoleLogText(dom, environmentLogLimit); ok {
			_, transcript, _ := bootstrap.ParseConsole(text)
			if transcript != "" {
				sum := sha256.Sum256([]byte(transcript))
				payload.Items = append(payload.Items, logRef{
					Name:      "bootstrap",
					Kind:      "bootstrap",
					URL:       logURL(inst.UUID, "bootstrap"),
					SHA256:    hex.EncodeToString(sum[:]),
					Size:      int64(len(transcript)),
					FirstSeen: firstSeen,
					UpdatedAt: updated.Format(time.RFC3339),
				})
			}
		}
	}
	if report, err := readGuestAIReport(dom); err == nil {
		payload.Items = append(payload.Items, aiReportRef(inst.UUID, firstSeen, report))
	}
	w.Header().Set("Cache-Control", "no-store")
	ResponseJson(w, payload)
}

// Get serves one log. The digest header always describes the returned body, so
// a caller that asked for a tail can still verify what it received.
func (LogsV1) Get(w http.ResponseWriter, r *http.Request) {
	dom, _, ok := v1Guest(w, r)
	if !ok {
		return
	}
	defer dom.Free()
	name, _ := GetArg(r, "name")
	if name == "ai-report" {
		serveAIReport(w, dom)
		return
	}
	path, err := consoleLogFor(dom)
	if errors.Is(err, compute.ErrNoConsoleLog) {
		ErrorJson(w, http.StatusConflict, "console_log_unavailable",
			"the guest was created without a console log")
		return
	}
	if err != nil {
		ErrorJson(w, http.StatusServiceUnavailable, "console_log", err.Error())
		return
	}
	limit := consoleLogQueryLimit(r)
	text, truncated, err := readConsoleLog(path, limit)
	if err != nil {
		if os.IsNotExist(err) {
			ErrorJson(w, http.StatusNotFound, "log_not_found", "the log has not been written yet")
			return
		}
		ErrorJson(w, http.StatusInternalServerError, "console_log", err.Error())
		return
	}
	filename := "console.log"
	if name == "bootstrap" {
		if _, transcript, _ := bootstrap.ParseConsole(text); transcript != "" {
			text, filename = transcript, "bootstrap.log"
		} else {
			ErrorJson(w, http.StatusNotFound, "log_not_found", "the guest has no bootstrap transcript")
			return
		}
	} else if name != "console" {
		ErrorJson(w, http.StatusNotFound, "log_not_found", "unknown log "+name)
		return
	}
	sum := sha256.Sum256([]byte(text))
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", "inline; filename="+strconv.Quote(filename))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-LightStar-SHA256", hex.EncodeToString(sum[:]))
	if truncated {
		w.Header().Set("X-LightStar-Truncated", "true")
	}
	_, _ = io.WriteString(w, text)
}

// serveAIReport downloads the AI report generated by the default post-create
// runner. It is read-only and uses the same guest-agent access as diagnostics.
func serveAIReport(w http.ResponseWriter, dom *compute.Domain) {
	report, err := readGuestAIReport(dom)
	if errors.Is(err, errAIReportMissing) {
		ErrorJson(w, http.StatusNotFound, "log_not_found", "the guest has no AI report")
		return
	}
	if err != nil {
		ErrorJson(w, http.StatusConflict, "ai_report_unavailable", err.Error())
		return
	}
	if int64(len(report)) > aiReportMaxBytes {
		report = report[:aiReportMaxBytes]
	}
	sum := sha256.Sum256([]byte(report))
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.Header().Set("Content-Disposition", "attachment; filename="+strconv.Quote("ai-report.md"))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-LightStar-SHA256", hex.EncodeToString(sum[:]))
	_, _ = io.WriteString(w, report)
}
