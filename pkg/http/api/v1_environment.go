package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/danieldin95/lightstar/pkg/bootstrap"
	"github.com/danieldin95/lightstar/pkg/compute"
	"github.com/danieldin95/lightstar/pkg/event"
	"github.com/danieldin95/lightstar/pkg/janitor"
	"github.com/danieldin95/lightstar/pkg/network"
	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
	"github.com/danieldin95/lightstar/pkg/task"
	"github.com/gorilla/mux"
)

// EnvironmentLabel records which environment created a guest.
const EnvironmentLabel = "lightstar.io/environment"

// preflightProject is injectable so tests do not touch the network.
var preflightProject = bootstrap.Preflight

// preflightProjectBranches is the branch-aware variant used when a client
// asks the reachability test to return the repository's branch list.
var preflightProjectBranches = bootstrap.PreflightWithBranches
var createEnvironmentGuest = createInstance
var environmentCreations sync.Map

// EnvV1 manages project environments and their deploy-key secrets.
type EnvV1 struct{}

func (EnvV1) Router(router *mux.Router) {
	router.HandleFunc("/api/v1/secret", EnvV1{}.SecretCreate).Methods("POST")
	router.HandleFunc("/api/v1/secret", EnvV1{}.Secrets).Methods("GET")
	router.HandleFunc("/api/v1/secret/{name}", EnvV1{}.SecretDelete).Methods("DELETE")
	router.HandleFunc("/api/v1/secret/{name}/public-key", EnvV1{}.SecretPublicKey).Methods("GET")
	// Catalog sync moves one deploy key to another node: export carries the
	// encrypted-at-rest private half, import re-seals it locally. Both need the
	// write scope because the private material is sensitive.
	router.HandleFunc("/api/v1/secret/{name}/private-key", EnvV1{}.SecretPrivateKey).Methods("GET")
	router.HandleFunc("/api/v1/secret/import", EnvV1{}.SecretImport).Methods("POST")
	router.HandleFunc("/api/v1/environment", EnvV1{}.Environments).Methods("GET")
	router.HandleFunc("/api/v1/environment", EnvV1{}.EnvironmentCreate).Methods("POST")
	router.HandleFunc("/api/v1/environment/gc", EnvV1{}.EnvironmentGC).Methods("POST")
	router.HandleFunc("/api/v1/environment/{name}/clone", EnvV1{}.EnvironmentClone).Methods("POST")
	router.HandleFunc("/api/v1/environment/preflight", EnvV1{}.EnvironmentPreflight).Methods("POST")
	router.HandleFunc("/api/v1/environment/{name}", EnvV1{}.EnvironmentGet).Methods("GET")
	router.HandleFunc("/api/v1/environment/{name}/renew", EnvV1{}.EnvironmentRenew).Methods("POST")
	router.HandleFunc("/api/v1/environment/{name}", EnvV1{}.EnvironmentDelete).Methods("DELETE")
	router.HandleFunc("/api/v1/environment/{name}/ssh", EnvV1{}.EnvironmentSSH).Methods("GET")
	router.HandleFunc("/api/v1/environment/{name}/log", EnvV1{}.EnvironmentLog).Methods("GET")
}

type secretRequest struct {
	Name      string `json:"name"`
	Type      string `json:"type"`
	PublicKey string `json:"publicKey"`
}

// SecretCreate generates a deploy key or imports a login public key. Only
// public material is returned; generated private keys remain on the server.
func (EnvV1) SecretCreate(w http.ResponseWriter, r *http.Request) {
	user, ok := requireScope(w, r, service.ScopeSecretRW)
	if !ok {
		return
	}
	req := secretRequest{}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		ErrorJson(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	if req.Type != "" && req.Type != "ssh_deploy_key" && req.Type != "ssh_public_key" {
		ErrorJson(w, http.StatusUnprocessableEntity, "invalid_type",
			"type must be ssh_deploy_key or ssh_public_key")
		return
	}
	if service.SERVICE.Secrets == nil {
		ErrorJson(w, http.StatusServiceUnavailable, "secret_store", "secret store is not available")
		return
	}
	var secret schema.Secret
	var err error
	if req.Type == "ssh_public_key" {
		secret, err = service.SERVICE.Secrets.ImportPublicKey(req.Name, req.PublicKey)
	} else {
		if req.PublicKey != "" {
			ErrorJson(w, http.StatusUnprocessableEntity, "invalid_type", "use ssh_public_key to import a public key")
			return
		}
		secret, err = service.SERVICE.Secrets.CreateDeployKey(req.Name)
	}
	if err != nil {
		ErrorJson(w, http.StatusUnprocessableEntity, "invalid_secret", err.Error())
		return
	}
	_ = service.SERVICE.Secrets.SetOwner(secret.Name, user.Name)
	secret.Owner = user.Name
	writeJSON(w, http.StatusCreated, secret)
}

// SecretPublicKey downloads only the public half of either key type.
func (EnvV1) SecretPublicKey(w http.ResponseWriter, r *http.Request) {
	user, ok := requireScope(w, r, service.ScopeSecretR, service.ScopeSecretRW)
	if !ok {
		return
	}
	name, _ := GetArg(r, "name")
	if service.SERVICE.Secrets == nil {
		ErrorJson(w, http.StatusNotFound, "not_found", "key not found")
		return
	}
	key, exists := service.SERVICE.Secrets.Get(name)
	if !exists {
		ErrorJson(w, http.StatusNotFound, "not_found", "key not found")
		return
	}
	if !catalogOwnerVisible(user, key.Owner) {
		ErrorJson(w, http.StatusNotFound, "not_found", "key not found")
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": key.Name + ".pub"}))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = io.WriteString(w, strings.TrimSpace(key.PublicKey)+"\n")
}

// SecretExport is the catalog-sync body: the full key pair plus metadata.
type SecretExport struct {
	schema.Secret
	PrivateKey string `json:"privateKey,omitempty"`
}

// SecretPrivateKey exports a deploy key for the manager's catalog sync. Only
// the write scope may read private material; login public keys have none.
func (EnvV1) SecretPrivateKey(w http.ResponseWriter, r *http.Request) {
	user, ok := requireScope(w, r, service.ScopeSecretRW)
	if !ok {
		return
	}
	name, _ := GetArg(r, "name")
	if service.SERVICE.Secrets == nil {
		ErrorJson(w, http.StatusNotFound, "not_found", "key not found")
		return
	}
	key, exists := service.SERVICE.Secrets.Get(name)
	if !exists {
		ErrorJson(w, http.StatusNotFound, "not_found", "key not found")
		return
	}
	if !catalogOwnerVisible(user, key.Owner) {
		ErrorJson(w, http.StatusNotFound, "not_found", "key not found")
		return
	}
	if key.Type != "ssh_deploy_key" {
		ErrorJson(w, http.StatusUnprocessableEntity, "invalid_type",
			"only deploy keys have private material")
		return
	}
	privateKey, err := service.SERVICE.Secrets.PrivateKey(name)
	if err != nil {
		ErrorJson(w, http.StatusInternalServerError, "secret_store", err.Error())
		return
	}
	ResponseJson(w, SecretExport{Secret: key, PrivateKey: privateKey})
}

type secretImportRequest struct {
	Name       string `json:"name"`
	Type       string `json:"type"`
	PublicKey  string `json:"publicKey"`
	PrivateKey string `json:"privateKey"`
}

// SecretImport stores a key exported from another node. Deploy keys keep the
// same pair; login public keys import their public half only.
func (EnvV1) SecretImport(w http.ResponseWriter, r *http.Request) {
	user, ok := requireScope(w, r, service.ScopeSecretRW)
	if !ok {
		return
	}
	req := secretImportRequest{}
	if err := json.NewDecoder(io.LimitReader(r.Body, 128<<10)).Decode(&req); err != nil {
		ErrorJson(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	if req.Type != "" && req.Type != "ssh_deploy_key" && req.Type != "ssh_public_key" {
		ErrorJson(w, http.StatusUnprocessableEntity, "invalid_type",
			"type must be ssh_deploy_key or ssh_public_key")
		return
	}
	if service.SERVICE.Secrets == nil {
		ErrorJson(w, http.StatusServiceUnavailable, "secret_store", "secret store is not available")
		return
	}
	var (
		secret schema.Secret
		err    error
	)
	if req.Type == "ssh_public_key" || strings.TrimSpace(req.PrivateKey) == "" {
		secret, err = service.SERVICE.Secrets.ImportPublicKey(req.Name, req.PublicKey)
	} else {
		secret, err = service.SERVICE.Secrets.ImportDeployKey(req.Name, req.PublicKey, req.PrivateKey)
	}
	if err != nil {
		ErrorJson(w, http.StatusUnprocessableEntity, "invalid_secret", err.Error())
		return
	}
	_ = service.SERVICE.Secrets.SetOwner(secret.Name, user.Name)
	secret.Owner = user.Name
	writeJSON(w, http.StatusCreated, secret)
}

// Secrets lists generated deploy keys and imported login public keys.
func (EnvV1) Secrets(w http.ResponseWriter, r *http.Request) {
	user, ok := requireScope(w, r, service.ScopeSecretR, service.ScopeSecretRW)
	if !ok {
		return
	}
	if service.SERVICE.Secrets == nil {
		ResponseJson(w, schema.ListSecret{})
		return
	}
	items := service.SERVICE.Secrets.List()
	filtered := items[:0]
	for _, item := range items {
		if catalogOwnerVisible(user, item.Owner) {
			filtered = append(filtered, item)
		}
	}
	items = filtered
	ResponseJson(w, schema.ListSecret{Items: items, Total: len(items)})
}

func secretInUse(name string) (string, bool) {
	if service.SERVICE.Environments == nil {
		return "", false
	}
	for _, environment := range service.SERVICE.Environments.List("") {
		if environment.Project.Auth.SecretRef == name {
			return environment.Name, true
		}
	}
	return "", false
}

// SecretDelete removes a deploy key unless an environment still references it.
func (EnvV1) SecretDelete(w http.ResponseWriter, r *http.Request) {
	user, ok := requireScope(w, r, service.ScopeSecretRW)
	if !ok {
		return
	}
	name, _ := GetArg(r, "name")
	if service.SERVICE.Secrets == nil {
		ErrorJson(w, http.StatusNotFound, "not_found", "secret not found")
		return
	}
	secret, exists := service.SERVICE.Secrets.Get(name)
	if !exists {
		ErrorJson(w, http.StatusNotFound, "not_found", "secret not found")
		return
	}
	if !catalogOwnerVisible(user, secret.Owner) {
		ErrorJson(w, http.StatusNotFound, "not_found", "secret not found")
		return
	}
	if environment, used := secretInUse(name); used && !queryBool(r, "force") {
		ErrorJson(w, http.StatusConflict, "in_use", "secret is used by environment "+environment)
		return
	}
	if _, err := service.SERVICE.Secrets.Del(name); err != nil {
		ErrorJson(w, http.StatusInternalServerError, "secret_store", err.Error())
		return
	}
	ResponseJson(w, map[string]string{"message": "deleted"})
}

func ownerOrAdmin(user schema.User, environment schema.Environment) bool {
	return isManagerAdmin(user) || normalizeResourceOwner(environment.Owner) == user.Name
}

// Environments lists project environments.
func (EnvV1) Environments(w http.ResponseWriter, r *http.Request) {
	user, ok := GetUser(r)
	if !ok {
		ErrorJson(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return
	}
	owner := ""
	if !isManagerAdmin(user) {
		owner = user.Name
	}
	if service.SERVICE.Environments == nil {
		ResponseJson(w, schema.ListEnvironment{})
		return
	}
	items := service.SERVICE.Environments.List(owner)
	ResponseJson(w, schema.ListEnvironment{Items: items, Total: len(items)})
}

// EnvironmentCreate preflights the project, creates the guest and starts it.
func (EnvV1) EnvironmentCreate(w http.ResponseWriter, r *http.Request) {
	user, ok := GetUser(r)
	if !ok {
		ErrorJson(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return
	}
	if !HasScope(user, service.ScopeInstanceRW) {
		ErrorJson(w, http.StatusForbidden, "forbidden", "instance:rw scope required")
		return
	}
	req := schema.Environment{}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		ErrorJson(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	createEnvironment(w, r, user, req)
}

// EnvironmentClone creates a copy of an existing environment: the project,
// template, clone mode, deploy key and SSH keys are carried over, while the new
// environment gets its own name, guest and bootstrap run.
func (EnvV1) EnvironmentClone(w http.ResponseWriter, r *http.Request) {
	user, ok := GetUser(r)
	if !ok {
		ErrorJson(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return
	}
	if !HasScope(user, service.ScopeInstanceRW) {
		ErrorJson(w, http.StatusForbidden, "forbidden", "instance:rw scope required")
		return
	}
	source, _, ok := v1Environment(w, r)
	if !ok {
		return
	}
	body := struct {
		Name string `json:"name"`
	}{}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil {
		ErrorJson(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	next := schema.Environment{
		Name:      strings.TrimSpace(body.Name),
		Template:  source.Template,
		Image:     source.Image,
		Clone:     source.Clone,
		Resources: source.Resources,
		Project:   cloneEnvironmentProject(source.Project),
		SSHKeys:   append([]string(nil), source.SSHKeys...),
	}
	if next.Template != "" {
		// The source records the image resolved from its template; the create
		// path rejects template+image, so carry only the template.
		next.Image = ""
	}
	createEnvironment(w, r, user, next)
}

// cloneEnvironmentProject copies an environment's project spec so validation
// of the duplicate cannot mutate the stored source environment.
func cloneEnvironmentProject(project schema.EnvironmentProject) schema.EnvironmentProject {
	if project.Auto != nil {
		auto := *project.Auto
		project.Auto = &auto
	}
	return project
}

// prepareEnvironmentPlan trims and validates a create request: name, template
// or legacy image, project URL, SSH keys, clone mode and deploy key. It is the
// single validation path shared by POST /api/v1/environment, the clone endpoint
// and the node federation endpoint the cluster manager calls, so every caller
// reports the same status and error codes. It returns an HTTP status and error
// code plus the error when the request is invalid.
func prepareEnvironmentPlan(req schema.Environment) (environmentPlan, int, string, error) {
	req.SegmentID = "" // supplied exclusively by a verified node attachment
	req.Name = strings.TrimSpace(req.Name)
	req.Image = strings.TrimSpace(req.Image)
	req.Project.Url = strings.TrimSpace(req.Project.Url)
	req.Project.Ref = strings.TrimSpace(req.Project.Ref)
	req.Project.Path = strings.TrimSpace(req.Project.Path)
	req.Project.Auth.Type = strings.TrimSpace(req.Project.Auth.Type)
	req.Project.Auth.SecretRef = strings.TrimSpace(req.Project.Auth.SecretRef)
	if req.Project.Auto != nil {
		auto := req.Project.Auto
		auto.Url = strings.TrimSpace(auto.Url)
		auto.Ref = strings.TrimSpace(auto.Ref)
		auto.Path = strings.TrimSpace(auto.Path)
		auto.Dir = strings.TrimSpace(auto.Dir)
		auto.Auth.Type = strings.TrimSpace(auto.Auth.Type)
		auto.Auth.SecretRef = strings.TrimSpace(auto.Auth.SecretRef)
		if auto.Url == "" {
			if auto.Ref != "" || auto.Path != "" || auto.Dir != "" ||
				auto.Auth.Type != "" || auto.Auth.SecretRef != "" {
				return environmentPlan{}, http.StatusUnprocessableEntity, "invalid_project",
					fmt.Errorf("project.auto.url is required when project.auto is set")
			}
			req.Project.Auto = nil
		} else {
			if auto.Path != "" && !strings.HasPrefix(auto.Path, "/") {
				return environmentPlan{}, http.StatusUnprocessableEntity, "invalid_project",
					fmt.Errorf("project.auto.path must be absolute")
			}
			if !bootstrap.ValidAutoDir(auto.Dir) {
				return environmentPlan{}, http.StatusUnprocessableEntity, "invalid_project",
					fmt.Errorf("project.auto.dir must be relative to the automation repository")
			}
			if req.Project.Path != "" && req.Project.Path == auto.Path {
				return environmentPlan{}, http.StatusUnprocessableEntity, "invalid_project",
					fmt.Errorf("project.auto.path must differ from project.path")
			}
		}
	}
	if !service.ValidCatalogName(req.Name) {
		return environmentPlan{}, http.StatusBadRequest, "invalid_name",
			fmt.Errorf("a valid environment name is required")
	}
	if service.SERVICE.Environments != nil {
		if _, exists := service.SERVICE.Environments.Get(req.Name); exists {
			return environmentPlan{}, http.StatusConflict, "already_exists",
				fmt.Errorf("environment %s already exists", req.Name)
		}
	}
	req.Template = strings.TrimSpace(req.Template)
	if req.Template != "" && req.Image != "" {
		return environmentPlan{}, http.StatusUnprocessableEntity, "invalid_template",
			fmt.Errorf("template and image cannot be combined; template is the preferred source")
	}
	var template schema.Template
	var image schema.Image
	useTemplate := req.Template != ""
	if useTemplate {
		if service.SERVICE.Templates == nil {
			return environmentPlan{}, http.StatusUnprocessableEntity, "invalid_template", fmt.Errorf("no templates are registered")
		}
		var exists bool
		template, exists = service.SERVICE.Templates.Get(req.Template)
		if !exists {
			return environmentPlan{}, http.StatusUnprocessableEntity, "invalid_template",
				fmt.Errorf("template %s does not exist", req.Template)
		}
		req.Image = template.Image
	} else if req.Image != "" {
		// Legacy clients may still send an image and explicit resources.
		if service.SERVICE.Images == nil {
			return environmentPlan{}, http.StatusUnprocessableEntity, "invalid_image", fmt.Errorf("no images are registered")
		}
		var exists bool
		image, exists = service.SERVICE.Images.Get(req.Image)
		if !exists {
			return environmentPlan{}, http.StatusUnprocessableEntity, "invalid_image", fmt.Errorf("image %s does not exist", req.Image)
		}
	} else {
		return environmentPlan{}, http.StatusUnprocessableEntity, "invalid_template",
			fmt.Errorf("template is required (image is accepted only for legacy clients)")
	}
	if req.Project.Url == "" {
		return environmentPlan{}, http.StatusUnprocessableEntity, "invalid_project", fmt.Errorf("project.url is required")
	}
	for _, key := range req.SSHKeys {
		if key = strings.TrimSpace(key); key != "" && !validSSHPublicKey(key) {
			return environmentPlan{}, http.StatusUnprocessableEntity, "invalid_ssh_key", fmt.Errorf("invalid SSH public key")
		}
	}
	clone := strings.TrimSpace(req.Clone)
	if clone == "" {
		clone = "linked"
	}
	if clone != "linked" && clone != "full" {
		return environmentPlan{}, http.StatusUnprocessableEntity, "invalid_clone", fmt.Errorf("clone must be linked or full")
	}
	req.Clone = clone
	expiresAt, err := schema.ResolveExpiry(time.Now(), req.TTL, req.ExpiresAt)
	if err != nil {
		return environmentPlan{}, http.StatusUnprocessableEntity, "invalid_ttl", err
	}
	req.ExpiresAt = expiresAt
	privateKey, err := resolveEnvironmentAuth(req.Project.Auth, "auth")
	if err != nil {
		return environmentPlan{}, http.StatusUnprocessableEntity, "invalid_auth", err
	}
	autoPrivateKey := ""
	if req.Project.Auto != nil {
		if strings.TrimSpace(req.Project.Auto.Auth.Type) == "" {
			// No automation credential: reuse the project's deploy key.
			autoPrivateKey = privateKey
		} else {
			autoPrivateKey, err = resolveEnvironmentAuth(req.Project.Auto.Auth, "project.auto.auth")
			if err != nil {
				return environmentPlan{}, http.StatusUnprocessableEntity, "invalid_auth", err
			}
		}
	}
	return environmentPlan{Request: req, Template: template, Image: image,
		PrivateKey: privateKey, AutoPrivateKey: autoPrivateKey}, 0, "", nil
}

// authTypeForSecret keeps the preflight endpoint's flat secretRef field
// compatible: a non-empty secret always selects an ssh_deploy_key.
func authTypeForSecret(secretRef string) string {
	if strings.TrimSpace(secretRef) == "" {
		return ""
	}
	return "ssh_deploy_key"
}

// resolveEnvironmentAuth returns the PEM private key selected by an auth block,
// or empty for a public repository. Field names the auth block in errors so the
// project and automation repositories report distinct messages.
func resolveEnvironmentAuth(auth schema.EnvironmentAuth, field string) (string, error) {
	authType := strings.TrimSpace(auth.Type)
	if authType == "" {
		return "", nil
	}
	if authType != "ssh_deploy_key" {
		return "", fmt.Errorf("only ssh_deploy_key project credentials are supported")
	}
	secretRef := strings.TrimSpace(auth.SecretRef)
	if secretRef == "" {
		return "", fmt.Errorf("%s.secretRef is required", field)
	}
	if service.SERVICE.Secrets == nil {
		return "", fmt.Errorf("secret store is not available")
	}
	key, err := service.SERVICE.Secrets.PrivateKey(secretRef)
	if err != nil {
		return "", err
	}
	return key, nil
}

// reserveEnvironmentCreation marks a name busy until its creation finishes, so
// concurrent sync and async requests cannot race for the same environment name.
func reserveEnvironmentCreation(name string) bool {
	if _, busy := environmentCreations.LoadOrStore(name, struct{}{}); busy {
		return false
	}
	return true
}

// createEnvironment validates a create request and starts the sync or async
// creation. Both POST /api/v1/environment and the clone endpoint share it.
func createEnvironment(w http.ResponseWriter, r *http.Request, user schema.User, req schema.Environment) {
	plan, status, code, err := prepareEnvironmentPlan(req)
	if err != nil {
		ErrorJson(w, status, code, err.Error())
		return
	}
	if plan.Request.Template != "" && !catalogOwnerVisible(user, plan.Template.Owner) {
		ErrorJson(w, http.StatusNotFound, "invalid_template", "template not found")
		return
	}
	if plan.Request.Template == "" && plan.Request.Image != "" && !catalogOwnerVisible(user, plan.Image.Owner) {
		ErrorJson(w, http.StatusNotFound, "invalid_image", "image not found")
		return
	}
	for _, secret := range []string{plan.Request.Project.Auth.SecretRef} {
		if strings.TrimSpace(secret) == "" {
			continue
		}
		var key schema.Secret
		var exists bool
		if service.SERVICE.Secrets != nil {
			key, exists = service.SERVICE.Secrets.Get(strings.TrimSpace(secret))
		}
		if !exists || !catalogOwnerVisible(user, key.Owner) {
			ErrorJson(w, http.StatusNotFound, "invalid_auth", "secret not found")
			return
		}
	}
	if plan.Request.Project.Auto != nil && strings.TrimSpace(plan.Request.Project.Auto.Auth.SecretRef) != "" {
		secret := strings.TrimSpace(plan.Request.Project.Auto.Auth.SecretRef)
		var key schema.Secret
		var exists bool
		if service.SERVICE.Secrets != nil {
			key, exists = service.SERVICE.Secrets.Get(secret)
		}
		if !exists || !catalogOwnerVisible(user, key.Owner) {
			ErrorJson(w, http.StatusNotFound, "invalid_auth", "secret not found")
			return
		}
	}
	req = plan.Request
	// Reserve names across both sync and async requests until creation finishes.
	if !reserveEnvironmentCreation(req.Name) {
		ErrorJson(w, http.StatusConflict, "already_exists", "environment "+req.Name+" is being created")
		return
	}
	if queryBool(r, "async") {
		created := task.Create("environment.create", user.Name)
		task.Update(created.Id, func(item *task.Task) { item.Target = req.Name })
		go runEnvironmentCreation(created.Id, user.Name, automationUser(user), plan)
		writeJSON(w, http.StatusAccepted, map[string]string{"taskId": created.Id, "status": task.StatePending, "name": req.Name})
		return
	}
	defer environmentCreations.Delete(req.Name)
	result, status, code, err := createProjectEnvironment(user.Name, plan, func(string, int) {})
	if err != nil {
		ErrorJson(w, status, code, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, result)
}

// createEnvironmentForManager creates a node-local environment on behalf of the
// cluster manager. The owner comes from the manager's request (cluster policy),
// and the caller's node scope is the authorization, so unlike the user API this
// path never requires instance:rw or an administrator role. It is synchronous
// on purpose: the manager reports the guest and SSH bundle from this response.
func createEnvironmentForManager(owner string, req schema.NodeEnvironmentCreate) (environmentCreationResult, int, string, error) {
	plan, status, code, err := prepareEnvironmentPlan(req.Environment)
	if err != nil {
		return environmentCreationResult{}, status, code, err
	}
	plan.CatalogAuth = req.CatalogAuth
	if !reserveEnvironmentCreation(plan.Request.Name) {
		return environmentCreationResult{}, http.StatusConflict, "already_exists",
			fmt.Errorf("environment %s is being created", plan.Request.Name)
	}
	defer environmentCreations.Delete(plan.Request.Name)
	if a := req.Attachment; a != nil {
		segment, release, err := network.HOST.AcquireSegment(*a)
		if err != nil {
			return environmentCreationResult{}, http.StatusConflict, "segment_unavailable", err
		}
		defer release()
		plan.Request.SegmentID = segment.ID
		plan.Segment, plan.IP = &segment, a.IP
	}
	return createProjectEnvironment(owner, plan, func(string, int) {})
}

// environmentPreflightTimeout bounds the synchronous access test, so an
// unreachable host cannot pin an HTTP request forever.
var environmentPreflightTimeout = 20 * time.Second

type environmentPreflightRequest struct {
	Url       string                    `json:"url"`
	Ref       string                    `json:"ref"`
	SecretRef string                    `json:"secretRef"`
	Branches  bool                      `json:"branches,omitempty"`
	Auto      *environmentPreflightAuto `json:"auto,omitempty"`
}

type environmentPreflightAuto struct {
	Url       string `json:"url"`
	Ref       string `json:"ref"`
	SecretRef string `json:"secretRef"`
}

type environmentPreflightResult struct {
	err          error
	branches     []string
	autoBranches []string
}

// EnvironmentPreflight verifies the project URL and optional deploy key before
// an environment is created, so the Dashboard can offer a Test access button.
func (EnvV1) EnvironmentPreflight(w http.ResponseWriter, r *http.Request) {
	user, ok := GetUser(r)
	if !ok {
		ErrorJson(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return
	}
	if !HasScope(user, service.ScopeInstanceRW) && !HasScope(user, service.ScopeNodeInstancesRW) {
		ErrorJson(w, http.StatusForbidden, "forbidden", "instance:rw or node:instances:rw scope required")
		return
	}
	req := environmentPreflightRequest{}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		ErrorJson(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	req.Url = strings.TrimSpace(req.Url)
	req.Ref = strings.TrimSpace(req.Ref)
	req.SecretRef = strings.TrimSpace(req.SecretRef)
	if req.Url == "" {
		ErrorJson(w, http.StatusUnprocessableEntity, "invalid_project", "project url is required")
		return
	}
	if req.Auto != nil {
		req.Auto.Url = strings.TrimSpace(req.Auto.Url)
		req.Auto.Ref = strings.TrimSpace(req.Auto.Ref)
		req.Auto.SecretRef = strings.TrimSpace(req.Auto.SecretRef)
		if req.Auto.Url == "" {
			ErrorJson(w, http.StatusUnprocessableEntity, "invalid_project", "project.auto.url is required when project.auto is set")
			return
		}
	}
	for _, secret := range []string{req.SecretRef} {
		if secret == "" {
			continue
		}
		key, exists := schema.Secret{}, false
		if service.SERVICE.Secrets != nil {
			key, exists = service.SERVICE.Secrets.Get(secret)
		}
		// A missing secret is reported by resolveEnvironmentAuth as a 422
		// invalid_auth, matching the create endpoint; only hide a secret that
		// exists but belongs to another user.
		if exists && !catalogOwnerVisible(user, key.Owner) {
			ErrorJson(w, http.StatusNotFound, "invalid_auth", "secret not found")
			return
		}
	}
	if req.Auto != nil && req.Auto.SecretRef != "" {
		key, exists := schema.Secret{}, false
		if service.SERVICE.Secrets != nil {
			key, exists = service.SERVICE.Secrets.Get(req.Auto.SecretRef)
		}
		if exists && !catalogOwnerVisible(user, key.Owner) {
			ErrorJson(w, http.StatusNotFound, "invalid_auth", "secret not found")
			return
		}
	}
	privateKey, err := resolveEnvironmentAuth(schema.EnvironmentAuth{
		Type: authTypeForSecret(req.SecretRef), SecretRef: req.SecretRef,
	}, "auth")
	if err != nil {
		ErrorJson(w, http.StatusUnprocessableEntity, "invalid_auth", err.Error())
		return
	}
	autoPrivateKey := ""
	if req.Auto != nil {
		if req.Auto.SecretRef == "" {
			// No automation credential: reuse the project's deploy key.
			autoPrivateKey = privateKey
		} else {
			autoPrivateKey, err = resolveEnvironmentAuth(schema.EnvironmentAuth{
				Type: authTypeForSecret(req.Auto.SecretRef), SecretRef: req.Auto.SecretRef,
			}, "project.auto.auth")
			if err != nil {
				ErrorJson(w, http.StatusUnprocessableEntity, "invalid_auth", err.Error())
				return
			}
		}
	}
	result := make(chan environmentPreflightResult, 1)
	go func() {
		out := environmentPreflightResult{}
		if req.Branches {
			project, err := preflightProjectBranches(req.Url, req.Ref, privateKey)
			if err != nil {
				out.err = err
			} else {
				out.branches = project.Branches
				if req.Auto != nil {
					auto, autoErr := preflightProjectBranches(req.Auto.Url, req.Auto.Ref, autoPrivateKey)
					if autoErr != nil {
						out.err = fmt.Errorf("automation repository: %w", autoErr)
					} else {
						out.autoBranches = auto.Branches
					}
				}
			}
		} else {
			_, err := preflightProject(req.Url, req.Ref, privateKey)
			if err == nil && req.Auto != nil {
				_, err = preflightProject(req.Auto.Url, req.Auto.Ref, autoPrivateKey)
				if err != nil {
					err = fmt.Errorf("automation repository: %w", err)
				}
			}
			out.err = err
		}
		result <- out
	}()
	select {
	case res := <-result:
		if res.err != nil {
			ErrorJson(w, http.StatusUnprocessableEntity, "project_unreachable", res.err.Error())
			return
		}
		payload := map[string]interface{}{"ok": true}
		if req.Branches {
			payload["branches"] = res.branches
			if req.Auto != nil {
				payload["autoBranches"] = res.autoBranches
			}
		}
		ResponseJson(w, payload)
	case <-time.After(environmentPreflightTimeout):
		ErrorJson(w, http.StatusGatewayTimeout, "project_timeout", "repository access test timed out")
	}
}

type environmentPlan struct {
	Segment        *schema.TopologySegment
	IP             string
	Request        schema.Environment
	Template       schema.Template
	Image          schema.Image
	PrivateKey     string
	AutoPrivateKey string
	// CatalogAuth is the manager's catalog-held agent credentials for this
	// bootstrap. Nil means the node's own catalog is used.
	CatalogAuth *schema.CatalogAuthExport
}

type environmentCreationResult struct {
	Environment schema.Environment `json:"environment"`
	SSH         sshInfo            `json:"ssh"`
}

func runEnvironmentCreation(id, owner, auditUser string, plan environmentPlan) {
	defer environmentCreations.Delete(plan.Request.Name)
	defer func() {
		if recovered := recover(); recovered != nil {
			task.Update(id, func(item *task.Task) {
				item.State, item.ErrorCode, item.Error = task.StateFailed, "create_failed", "environment creation interrupted"
			})
		}
		if current, ok := task.Get(id); ok {
			event.Publish(event.Event{Type: "task.finished", User: auditUser, Node: "localhost",
				Data: map[string]interface{}{"taskId": id, "op": "environment.create", "state": current.State, "target": plan.Request.Name}})
		}
	}()
	task.Update(id, func(item *task.Task) { item.State, item.StartedAt = task.StateRunning, time.Now().Format(time.RFC3339) })
	result, _, code, err := createProjectEnvironment(owner, plan, func(stage string, progress int) {
		task.Update(id, func(item *task.Task) { item.Stage, item.Progress = stage, progress })
	})
	if err != nil {
		task.Update(id, func(item *task.Task) { item.State, item.ErrorCode, item.Error = task.StateFailed, code, err.Error() })
		return
	}
	task.Update(id, func(item *task.Task) {
		item.State, item.Stage, item.Progress = task.StateDone, "done", 100
		item.Items = []string{result.Environment.InstanceName}
	})
}

func createProjectEnvironment(owner string, plan environmentPlan, progress func(string, int)) (environmentCreationResult, int, string, error) {
	req, template, image, privateKey := plan.Request, plan.Template, plan.Image, plan.PrivateKey
	clone := strings.TrimSpace(req.Clone)
	if clone == "" {
		clone = "linked"
	}
	useTemplate := req.Template != ""
	progress("preflight", 10)
	knownHosts, err := preflightProject(req.Project.Url, req.Project.Ref, privateKey)
	if err != nil {
		return environmentCreationResult{}, http.StatusUnprocessableEntity, "project_unreachable", err
	}
	autoKnownHosts := ""
	if req.Project.Auto != nil {
		autoKnownHosts, err = preflightProject(req.Project.Auto.Url, req.Project.Auto.Ref, plan.AutoPrivateKey)
		if err != nil {
			return environmentCreationResult{}, http.StatusUnprocessableEntity, "project_unreachable",
				fmt.Errorf("automation repository: %v", err)
		}
	}
	// A template supplies image, disk, CPU, memory and initial user, exactly
	// like POST /api/v1/instance; only the project data is environment-specific.
	conf := &schema.Instance{
		Name:  req.Name,
		Start: "true",
		Clone: clone,
		CloudInit: &schema.CloudInit{
			Hostname: req.Name,
			SSHKeys:  req.SSHKeys,
		},
	}
	loginUser := ""
	if useTemplate {
		conf.Template = template.Name
		if status, code, err := applyTemplate(conf); err != nil {
			return environmentCreationResult{}, status, code, err
		}
		loginUser = conf.CloudInit.User
		req.Image = template.Image
	} else {
		cpu := req.Resources.Cpu
		if cpu == 0 {
			cpu = 2
		}
		mem := req.Resources.Mem
		if mem == 0 {
			mem = 2048
		}
		loginUser = image.DefaultUser
		conf.Image = image.Name
		conf.Arch = image.Arch
		conf.Family = image.OsFamily
		conf.DataStore = image.Datastore
		conf.MaxCpu = cpu
		conf.MaxMem = uint64(mem) * 1024
		conf.Disks = []schema.Disk{{
			Source: imageSource(image),
			Format: image.Format,
			Bus:    "virtio",
			Clone:  clone,
		}}
	}
	if plan.Segment != nil {
		if err := attachEnvironmentNetwork(conf, *plan.Segment, plan.IP); err != nil {
			return environmentCreationResult{}, http.StatusUnprocessableEntity, "invalid_topology", err
		}
	}
	if loginUser == "" {
		loginUser = "ubuntu"
	}
	if conf.CloudInit.User == "" {
		conf.CloudInit.User = loginUser
	}
	repoPath := strings.TrimSpace(req.Project.Path)
	if repoPath == "" {
		repoPath = schema.UserHome(loginUser) + "/repo"
	}
	// Persist the resolved checkout path: a later bootstrap rerun must use the
	// same directory even if the default landing path changes between builds.
	req.Project.Path = repoPath
	cfg := bootstrap.Config{
		User:       loginUser,
		RepoURL:    req.Project.Url,
		Ref:        req.Project.Ref,
		RepoPath:   repoPath,
		PostCreate: req.Project.PostCreate,
		DeployKey:  privateKey,
		KnownHosts: knownHosts,
	}
	if req.Project.Auto != nil {
		autoPath := strings.TrimSpace(req.Project.Auto.Path)
		if autoPath == "" {
			autoPath = schema.UserHome(loginUser) + "/star-auto"
		}
		req.Project.Auto.Path = autoPath
		autoDeployKey := ""
		if strings.TrimSpace(req.Project.Auto.Auth.Type) != "" {
			autoDeployKey = plan.AutoPrivateKey
		}
		cfg.Auto = &bootstrap.AutoRepo{
			URL:        req.Project.Auto.Url,
			Ref:        req.Project.Auto.Ref,
			Path:       autoPath,
			Dir:        req.Project.Auto.Dir,
			DeployKey:  autoDeployKey,
			KnownHosts: autoKnownHosts,
		}
	}
	// Codex auth is per account: the active provider, model/think mode and
	// effective server URL of the environment owner are installed into the
	// guest home before every bootstrap. A manager-managed environment uses the
	// owner snapshot the manager supplied (even an empty one, so an owner
	// without auth gets no fallback); a node-local environment uses the owner's
	// record from the node's own catalog.
	if plan.CatalogAuth != nil {
		applyCatalogAuth(&cfg, *plan.CatalogAuth)
	} else if service.SERVICE.CatalogAuths != nil {
		auth, catalogErr := service.SERVICE.CatalogAuths.SnapshotFor(owner)
		if catalogErr != nil {
			return environmentCreationResult{}, http.StatusInternalServerError, "catalog_auth", catalogErr
		}
		applyCatalogAuth(&cfg, auth)
	}
	projectData, err := bootstrap.UserData(cfg)
	if err != nil {
		return environmentCreationResult{}, http.StatusUnprocessableEntity, "invalid_project", err
	}
	conf.CloudInit.UserData = projectData
	// Keep the stored spec informative for lists; the template remains the
	// single source of truth when the guest is (re)created.
	req.Resources = schema.EnvironmentResources{Cpu: conf.MaxCpu, Mem: uint(conf.MaxMem / 1024)}
	progress("creating", 45)
	dom, _, status, err := createEnvironmentGuest(conf)
	if err != nil {
		return environmentCreationResult{}, status, "create_failed", err
	}
	progress("saving", 85)
	inst := compute.NewInstance(*dom)
	ssh := sshInfoFor(dom)
	dom.Free()
	if service.SERVICE.Meta != nil {
		labels := map[string]string{EnvironmentLabel: req.Name}
		for key, value := range conf.Labels {
			labels[key] = value
		}
		_ = service.SERVICE.Meta.Set(service.InstanceMeta{
			Name:   inst.Name,
			Owner:  owner,
			Labels: labels,
		})
	}
	req.Owner = owner
	req.LoginUser = loginUser
	req.Instance = inst.UUID
	req.InstanceName = inst.Name
	req.CreatedAt = time.Now().Format(time.RFC3339)
	if service.SERVICE.Environments == nil || service.SERVICE.Environments.Add(req) != nil {
		// Do not leave a guest behind when the environment cannot be recorded.
		if dom, err := lookupGuest(inst.Name); err == nil && dom != nil {
			if active, _ := dom.IsActive(); active {
				_ = dom.DestroyFlags(0)
			}
			_, _ = deleteInstance(dom)
			dom.Free()
		}
		return environmentCreationResult{}, http.StatusInternalServerError, "environment_store", fmt.Errorf("cannot persist the environment")
	}
	return environmentCreationResult{Environment: req, SSH: ssh}, 0, "", nil
}

// EnvironmentGet returns the spec plus live guest state.
func (EnvV1) EnvironmentGet(w http.ResponseWriter, r *http.Request) {
	user, ok := GetUser(r)
	if !ok {
		ErrorJson(w, http.StatusUnauthorized, "unauthorized", "authentication required")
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
	if !ownerOrAdmin(user, environment) {
		ErrorJson(w, http.StatusForbidden, "forbidden", "environment belongs to another user")
		return
	}
	payload := map[string]interface{}{"environment": environment}
	dom, err := lookupGuest(environment.InstanceName)
	if err == nil && dom != nil {
		payload["ssh"] = sshInfoFor(dom)
		dom.Free()
	}
	ResponseJson(w, payload)
}

// EnvironmentSSH returns the SSH access bundle of the environment guest.
func (EnvV1) EnvironmentSSH(w http.ResponseWriter, r *http.Request) {
	user, ok := GetUser(r)
	if !ok {
		ErrorJson(w, http.StatusUnauthorized, "unauthorized", "authentication required")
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
	if !ownerOrAdmin(user, environment) {
		ErrorJson(w, http.StatusForbidden, "forbidden", "environment belongs to another user")
		return
	}
	dom, err := lookupGuest(environment.InstanceName)
	if err != nil || dom == nil {
		ErrorJson(w, http.StatusNotFound, "not_found", "environment guest is gone")
		return
	}
	defer dom.Free()
	ResponseJson(w, sshInfoFor(dom))
}

// environmentLogLimit bounds the console transcript tail returned to clients.
// Boot and cloud-init output comes first, so the window has to be large enough
// to also hold the bootstrap transcript that follows it.
var environmentLogLimit int64 = 128 * 1024

// consoleLogFor resolves the host-side serial console log of a guest. It is a
// variable so tests do not need libvirt.
var consoleLogFor = func(dom *compute.Domain) (string, error) {
	return dom.ConsoleLogFile()
}

// readConsoleLog tails a host file; the returned bool reports truncation.
var readConsoleLog = readFileTail

// environmentLog is the bootstrap transcript of one environment guest.
type environmentLog struct {
	Name      string           `json:"name"`
	Status    bootstrap.Status `json:"bootstrap"`
	Truncated bool             `json:"truncated,omitempty"`
	Log       string           `json:"log"`
	CheckedAt string           `json:"checkedAt"`
}

// readFileTail returns at most maxBytes from the end of a file, starting on a
// line boundary, and reports whether older content was dropped.
func readFileTail(path string, maxBytes int64) (string, bool, error) {
	if maxBytes <= 0 {
		maxBytes = 64 * 1024
	}
	file, err := os.Open(path)
	if err != nil {
		return "", false, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return "", false, err
	}
	start := info.Size() - maxBytes
	if start < 0 {
		start = 0
	}
	if _, err := file.Seek(start, io.SeekStart); err != nil {
		return "", false, err
	}
	data, err := io.ReadAll(io.LimitReader(file, maxBytes))
	if err != nil {
		return "", false, err
	}
	text := string(data)
	if start > 0 {
		if index := strings.IndexByte(text, '\n'); index >= 0 {
			text = text[index+1:]
		}
	}
	return text, start > 0, nil
}

// EnvironmentLog returns the clone and post-create output of the guest. Those
// commands run inside the guest after the environment task has finished, so the
// transcript is read from the serial console log the host keeps for the guest;
// no agent or SSH access inside the guest is involved.
func (EnvV1) EnvironmentLog(w http.ResponseWriter, r *http.Request) {
	user, ok := GetUser(r)
	if !ok {
		ErrorJson(w, http.StatusUnauthorized, "unauthorized", "authentication required")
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
	if !ownerOrAdmin(user, environment) {
		ErrorJson(w, http.StatusForbidden, "forbidden", "environment belongs to another user")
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
	payload := environmentLog{Name: environment.Name, Status: bootstrap.Status{State: "pending"},
		CheckedAt: time.Now().Format(time.RFC3339)}
	path, err := consoleLogFor(dom)
	if errors.Is(err, compute.ErrNoConsoleLog) {
		ErrorJson(w, http.StatusConflict, "console_log_unavailable",
			"the guest was created without a console log; recreate the environment")
		return
	}
	if err != nil {
		ErrorJson(w, http.StatusServiceUnavailable, "console_log", err.Error())
		return
	}
	text, _, err := readConsoleLog(path, environmentLogLimit)
	if err != nil {
		if !os.IsNotExist(err) {
			ErrorJson(w, http.StatusInternalServerError, "console_log", err.Error())
			return
		}
		// The guest has not started writing yet.
		ResponseJson(w, payload)
		return
	}
	status, transcript, cut := bootstrap.ParseConsole(text)
	payload.Status = status
	payload.Log = transcript
	// Truncated reports only that the transcript was cut; a tail window that
	// starts inside the boot log is expected and not worth flagging.
	payload.Truncated = cut
	ResponseJson(w, payload)
}

// EnvironmentDelete stops and removes the guest, then forgets the environment.
func (EnvV1) EnvironmentDelete(w http.ResponseWriter, r *http.Request) {
	user, ok := GetUser(r)
	if !ok {
		ErrorJson(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return
	}
	if !HasScope(user, service.ScopeInstanceRW) {
		ErrorJson(w, http.StatusForbidden, "forbidden", "instance:rw scope required")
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
	if !ownerOrAdmin(user, environment) {
		ErrorJson(w, http.StatusForbidden, "forbidden", "environment belongs to another user")
		return
	}
	if status, code, err := deleteEnvironmentResources(environment); err != nil {
		ErrorJson(w, status, code, err.Error())
		return
	}
	ResponseJson(w, map[string]string{"message": "deleted"})
}

// deleteEnvironmentResources stops and removes the environment guest, its
// instance metadata and the environment record. It returns an HTTP status and
// error code for the caller's response (0 when successful), so automation task
// cleanup can reuse the same behaviour.
func deleteEnvironmentResources(environment schema.Environment) (int, string, error) {
	if dom, err := lookupGuest(environment.InstanceName); err == nil && dom != nil {
		active, _ := dom.IsActive()
		if active {
			_ = dom.DestroyFlags(0)
			for i := 0; i < 20; i++ {
				if active, _ = dom.IsActive(); !active {
					break
				}
				time.Sleep(200 * time.Millisecond)
			}
		}
		if status, err := deleteInstance(dom); err != nil {
			stillActive, _ := dom.IsActive()
			dom.Free()
			if stillActive {
				return http.StatusConflict, "guest_active", fmt.Errorf("guest is still running")
			}
			return status, "delete_failed", err
		}
		dom.Free()
	}
	if service.SERVICE.Meta != nil && environment.InstanceName != "" {
		_ = service.SERVICE.Meta.Del(environment.InstanceName)
	}
	if _, err := service.SERVICE.Environments.Del(environment.Name); err != nil {
		return http.StatusInternalServerError, "environment_store", err
	}
	return 0, "", nil
}

// EnvironmentRenew extends the lifetime of an environment and its guest. The
// new expiry is resolved from the body's ttl/expiresAt with the same rules the
// create path uses.
func (EnvV1) EnvironmentRenew(w http.ResponseWriter, r *http.Request) {
	user, ok := GetUser(r)
	if !ok {
		ErrorJson(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return
	}
	if !HasScope(user, service.ScopeInstanceRW) {
		ErrorJson(w, http.StatusForbidden, "forbidden", "instance:rw scope required")
		return
	}
	if service.SERVICE.Environments == nil {
		ErrorJson(w, http.StatusServiceUnavailable, "environment_store", "environment store is not available")
		return
	}
	name, _ := GetArg(r, "name")
	environment, ok := service.SERVICE.Environments.Get(name)
	if !ok {
		ErrorJson(w, http.StatusNotFound, "not_found", "environment not found")
		return
	}
	if !ownerOrAdmin(user, environment) {
		ErrorJson(w, http.StatusForbidden, "forbidden", "environment belongs to another user")
		return
	}
	req := struct {
		TTL       string `json:"ttl"`
		ExpiresAt string `json:"expiresAt"`
	}{}
	if r.Body != nil {
		_ = json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req)
	}
	if strings.TrimSpace(req.TTL) == "" {
		req.TTL = strings.TrimSpace(GetQueryOne(r, "ttl"))
	}
	if strings.TrimSpace(req.ExpiresAt) == "" {
		req.ExpiresAt = strings.TrimSpace(GetQueryOne(r, "expiresAt"))
	}
	if strings.TrimSpace(req.TTL) == "" && strings.TrimSpace(req.ExpiresAt) == "" {
		ErrorJson(w, http.StatusUnprocessableEntity, "invalid_ttl", "ttl or expiresAt is required")
		return
	}
	expiresAt, err := schema.ResolveExpiry(time.Now(), req.TTL, req.ExpiresAt)
	if err != nil {
		ErrorJson(w, http.StatusUnprocessableEntity, "invalid_ttl", err.Error())
		return
	}
	environment.ExpiresAt = expiresAt
	if err := service.SERVICE.Environments.Set(environment); err != nil {
		ErrorJson(w, http.StatusInternalServerError, "environment_store", err.Error())
		return
	}
	ResponseJson(w, map[string]string{"name": environment.Name, "expiresAt": expiresAt})
}

// EnvironmentGC runs one expiry sweep over environments. It reports the due
// environments without touching them unless ?confirm=true is passed.
func (EnvV1) EnvironmentGC(w http.ResponseWriter, r *http.Request) {
	user, ok := GetUser(r)
	if !ok {
		ErrorJson(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return
	}
	if !HasScope(user, service.ScopeInstanceRW) {
		ErrorJson(w, http.StatusForbidden, "forbidden", "instance:rw scope required")
		return
	}
	now := time.Now()
	if !queryBool(r, "confirm") {
		due := janitor.Plan(now, environmentJanitorItems())
		list := make([]map[string]string, 0, len(due))
		for _, item := range due {
			list = append(list, map[string]string{
				"name": item.Name, "expiresAt": item.ExpiresAt.UTC().Format(time.RFC3339),
			})
		}
		ResponseJson(w, map[string]interface{}{
			"dryRun": true, "expired": list, "count": len(list),
			"hint": "pass confirm=true to reclaim these environments",
		})
		return
	}
	result := sweepExpiredEnvironments(now)
	reclaimed := make([]string, 0, len(result.Reclaimed))
	for _, item := range result.Reclaimed {
		reclaimed = append(reclaimed, item.Name)
	}
	failed := make([]map[string]string, 0, len(result.Failed))
	for _, failure := range result.Failed {
		failed = append(failed, map[string]string{"name": failure.Item.Name, "error": failure.Err.Error()})
	}
	ResponseJson(w, map[string]interface{}{
		"dryRun": false, "reclaimed": reclaimed, "failed": failed,
	})
}

func applyCatalogAuth(cfg *bootstrap.Config, auth schema.CatalogAuthExport) {
	cfg.ActiveAuth = auth.Active
	cfg.CodexAuth = auth.CodexAuth
	cfg.CodexAPIKey = auth.CodexAPIKey
	cfg.CodexAuthMode = auth.CodexAuthMode
	cfg.CodexBaseURL = auth.CodexBaseURL
	cfg.CodexModel = auth.CodexModel
	cfg.CodexReasoningEffort = auth.CodexReasoningEffort
	cfg.DeepSeekKey = auth.DeepSeekAPIKey
	cfg.DeepSeekBaseURL = auth.DeepSeekBaseURL
	cfg.DeepSeekModel = auth.DeepSeekModel
	cfg.DeepSeekReasoningEffort = auth.DeepSeekReasoningEffort
	cfg.CodexLBToken = auth.CodexLBToken
	cfg.CodexLBBaseURL = auth.CodexLBBaseURL
	cfg.CodexLBModel = auth.CodexLBModel
	cfg.CodexLBReasoningEffort = auth.CodexLBReasoningEffort
}
