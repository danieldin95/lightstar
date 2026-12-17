package api

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
	"github.com/gorilla/mux"
)

// NodeAutomation is the node-side half of cluster environment federation. A
// PolarStar cluster manager owns the cluster-level environment record (name,
// placement, topology) and calls these endpoints with its node service token to
// materialise and retire the node-local environment (one guest and its spec).
//
// The handlers deliberately reuse the user API's validation and creation path
// (prepareEnvironmentPlan/createProjectEnvironment/deleteEnvironmentResources)
// so a cluster-managed environment behaves exactly like one created from the
// node's own Automation Center. The node service scope is the authorization
// here: an instance:rw scope or the administrator role is not required.
type NodeAutomation struct{}

func (NodeAutomation) Router(router *mux.Router) {
	router.HandleFunc("/api/v1/node/automation/environments", NodeAutomation{}.EnvironmentCreate).Methods("POST")
	router.HandleFunc("/api/v1/node/automation/environments/{name}", NodeAutomation{}.EnvironmentGet).Methods("GET")
	router.HandleFunc("/api/v1/node/automation/environments/{name}", NodeAutomation{}.EnvironmentDelete).Methods("DELETE")
}

// defaultAutomationOwner is recorded when the manager does not set an owner, so
// node-side views and RBAC keep a stable attribution for federated work.
const defaultAutomationOwner = "cluster"

// EnvironmentCreate materialises a cluster environment on this node. The body is
// the same schema.Environment POST /api/v1/environment accepts. Creation is
// synchronous; the response is 201 with the stored environment and its SSH
// bundle. Validation failures use the user API's status and error codes, and an
// environment name that already exists is 409 already_exists.
func (NodeAutomation) EnvironmentCreate(w http.ResponseWriter, r *http.Request) {
	if !nodeScopeAllowed(w, r, service.ScopeNodeInstancesRW) {
		return
	}
	req := schema.NodeEnvironmentCreate{}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		ErrorJson(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	if req.Attachment != nil && !nodeScopeAllowed(w, r, service.ScopeNodeNetworksRW) {
		return
	}
	owner := strings.TrimSpace(req.Owner)
	if owner == "" {
		owner = defaultAutomationOwner
	}
	result, status, code, err := createEnvironmentForManager(owner, req)
	if err != nil {
		ErrorJson(w, status, code, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, result)
}

// EnvironmentGet returns one node-local environment and, when its guest is
// still present, the live SSH bundle. A missing environment is 404 not_found.
func (NodeAutomation) EnvironmentGet(w http.ResponseWriter, r *http.Request) {
	if !nodeScopeAllowed(w, r, service.ScopeNodeInstancesR) {
		return
	}
	if service.SERVICE.Environments == nil {
		ErrorJson(w, http.StatusNotFound, "not_found", "environment not found")
		return
	}
	name, _ := GetArg(r, "name")
	environment, ok := service.SERVICE.Environments.Get(name)
	if !ok {
		ErrorJson(w, http.StatusNotFound, "not_found", "environment not found")
		return
	}
	payload := map[string]interface{}{"environment": environment}
	if dom, err := lookupGuest(environment.InstanceName); err == nil && dom != nil {
		payload["ssh"] = sshInfoFor(dom)
		dom.Free()
	}
	ResponseJson(w, payload)
}

// EnvironmentDelete retires one node-local environment: the guest is stopped and
// removed, then the environment record is forgotten. It reuses the user API's
// deleteEnvironmentResources so manager-driven cleanup matches node cleanup.
func (NodeAutomation) EnvironmentDelete(w http.ResponseWriter, r *http.Request) {
	if !nodeScopeAllowed(w, r, service.ScopeNodeInstancesRW) {
		return
	}
	if service.SERVICE.Environments == nil {
		ErrorJson(w, http.StatusNotFound, "not_found", "environment not found")
		return
	}
	name, _ := GetArg(r, "name")
	environment, ok := service.SERVICE.Environments.Get(name)
	if !ok {
		ErrorJson(w, http.StatusNotFound, "not_found", "environment not found")
		return
	}
	if id := r.URL.Query().Get("segmentId"); id != "" && id != environment.SegmentID {
		ErrorJson(w, http.StatusConflict, "segment_conflict", "member allocation has changed")
		return
	}
	if status, code, err := deleteEnvironmentResources(environment); err != nil {
		ErrorJson(w, status, code, err.Error())
		return
	}
	ResponseJson(w, map[string]string{"message": "deleted"})
}
