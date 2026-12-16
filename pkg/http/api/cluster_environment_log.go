package api

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/danieldin95/lightstar/pkg/bootstrap"
	"github.com/danieldin95/lightstar/pkg/schema"
)

// ClusterEnvironmentLog exposes only the bootstrap transcript of a confirmed
// managed member. Neither the node nor the guest ID comes from the caller.
func (Cluster) ClusterEnvironmentLog(w http.ResponseWriter, r *http.Request) {
	_, record, ok := requestedClusterEnvironment(w, r)
	if !ok {
		return
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(query) > 1 || (len(query) == 1 && len(query["member"]) != 1) {
		ErrorJson(w, http.StatusBadRequest, "invalid_query", "only one member selector is supported")
		return
	}
	selector := query.Get("member")
	if selector == "" && len(record.Members) > 1 {
		ErrorJson(w, http.StatusBadRequest, "member_required", "select an environment member")
		return
	}
	payload := environmentLog{Name: record.Name, Status: bootstrap.Status{State: "pending"},
		CheckedAt: time.Now().Format(time.RFC3339)}
	// A create can fail because a different account already owns this name
	// on the node. Never resolve an unconfirmed member by name.
	if record.State == "creating" {
		ResponseJson(w, payload)
		return
	}
	if record.State != "ready" && record.State != "degraded" {
		ErrorJson(w, http.StatusConflict, "environment_not_ready", "environment has no active deployment")
		return
	}
	index := slices.IndexFunc(record.Members, func(m schema.ClusterEnvironmentMember) bool {
		return selector == "" || m.Name == selector
	})
	if index < 0 {
		ErrorJson(w, http.StatusNotFound, "not_found", "environment member not found")
		return
	}
	target, ok := verifyEnvironmentGuest(w, r, record.Owner, record.Name, record.Members[index])
	if !ok {
		return
	}
	path := "/api/v1/instance/" + url.PathEscape(target.guest.UUID) + "/logs/bootstrap"
	raw, err := nodeRequestRawContext(r.Context(), target.node, http.MethodGet, path, nil, clusterReadTimeout)
	if err != nil {
		// Only the node's explicit missing-transcript response means pending.
		if probe := asProbeError(err); probe.status != http.StatusNotFound || probe.nodeCode != "log_not_found" {
			writeEnvironmentGuestError(w, err)
			return
		}
	} else {
		payload.Status, payload.Log, payload.Truncated = bootstrap.ParseConsole(string(raw))
		// A completed clone can still be followed by post-create. Wait for
		// the script's final marker before reporting success to pollers.
		if payload.Status.State == "done" && !strings.Contains(payload.Log, bootstrap.ConsoleMarker+" end") {
			payload.Status.State = "running"
		}
	}
	ResponseJson(w, payload)
}
