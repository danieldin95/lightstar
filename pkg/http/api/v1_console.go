package api

import (
	"errors"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/danieldin95/lightstar/pkg/compute"
	"github.com/gorilla/mux"
)

// ConsoleV1 serves the host-side serial console transcript of a guest. The
// graphical console shows the current screen; this transcript keeps boot,
// kernel and cloud-init output, which is what users need when a guest does not
// reach SSH.
type ConsoleV1 struct{}

func (ConsoleV1) Router(router *mux.Router) {
	router.HandleFunc("/api/v1/instance/{id}/console-log", ConsoleV1{}.Get).Methods("GET")
}

const (
	// consoleLogDefaultBytes bounds the tail returned by default.
	consoleLogDefaultBytes int64 = 128 * 1024
	// consoleLogMinBytes avoids useless replies for tiny requested windows.
	consoleLogMinBytes int64 = 1024
	// consoleLogMaxBytes caps one request so a huge transcript cannot exhaust
	// memory or bandwidth.
	consoleLogMaxBytes int64 = 4 * 1024 * 1024
)

// consoleLogPayload is the serial console tail plus the metadata the guest
// diagnostics dialog needs to explain what it is showing.
type consoleLogPayload struct {
	Name      string `json:"name"`
	UUID      string `json:"uuid"`
	State     string `json:"state"`
	Size      int64  `json:"size"`
	Limit     int64  `json:"limit"`
	Truncated bool   `json:"truncated,omitempty"`
	Log       string `json:"log"`
	UpdatedAt string `json:"updatedAt,omitempty"`
	CheckedAt string `json:"checkedAt"`
}

// Get returns the last bytes of the guest console log. Access follows guest
// ownership: the owner or an administrator may read it.
func (ConsoleV1) Get(w http.ResponseWriter, r *http.Request) {
	user, ok := GetUser(r)
	if !ok {
		ErrorJson(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return
	}
	id, ok := GetArg(r, "id")
	if !ok || id == "" {
		ErrorJson(w, http.StatusBadRequest, "invalid_id", "guest id is required")
		return
	}
	dom, err := lookupGuest(id)
	if err != nil || dom == nil {
		ErrorJson(w, http.StatusNotFound, "not_found", "guest not found")
		return
	}
	defer dom.Free()
	if !CanAccessInstance(&user, "", dom.UUID, dom.Name) {
		ErrorJson(w, http.StatusForbidden, "forbidden", "access to instance denied")
		return
	}
	path, err := consoleLogFor(dom)
	if errors.Is(err, compute.ErrNoConsoleLog) {
		ErrorJson(w, http.StatusConflict, "console_log_unavailable",
			"the guest was created without a console log; recreate the guest to capture it")
		return
	}
	if err != nil {
		ErrorJson(w, http.StatusServiceUnavailable, "console_log", err.Error())
		return
	}
	limit := consoleLogQueryLimit(r)
	payload := consoleLogPayload{
		Name:      dom.Name,
		UUID:      dom.UUID,
		State:     "shutoff",
		Limit:     limit,
		CheckedAt: time.Now().Format(time.RFC3339),
	}
	if active, _ := dom.IsActive(); active {
		payload.State = "running"
	}
	// The file may not exist yet on a guest that has never booted; report an
	// empty transcript instead of failing the diagnostics dialog.
	if info, err := os.Stat(path); err == nil {
		payload.Size = info.Size()
		payload.UpdatedAt = info.ModTime().Format(time.RFC3339)
	}
	text, truncated, err := readConsoleLog(path, limit)
	if err != nil && !os.IsNotExist(err) {
		ErrorJson(w, http.StatusInternalServerError, "console_log", err.Error())
		return
	}
	payload.Log = text
	payload.Truncated = truncated
	ResponseJson(w, payload)
}

// consoleLogQueryLimit parses and clamps ?bytes= so callers can ask for a
// larger window without reading an unbounded file.
func consoleLogQueryLimit(r *http.Request) int64 {
	value := GetQueryOne(r, "bytes")
	if value == "" {
		return consoleLogDefaultBytes
	}
	parsed, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return consoleLogDefaultBytes
	}
	if parsed < consoleLogMinBytes {
		return consoleLogMinBytes
	}
	if parsed > consoleLogMaxBytes {
		return consoleLogMaxBytes
	}
	return parsed
}
