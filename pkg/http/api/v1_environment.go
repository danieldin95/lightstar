package api

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/danieldin95/lightstar/pkg/bootstrap"
	"github.com/danieldin95/lightstar/pkg/compute"
	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
	"github.com/danieldin95/lightstar/pkg/storage"
	"github.com/gorilla/mux"
)

// EnvironmentLabel records which environment created a guest.
const EnvironmentLabel = "lightstar.io/environment"

// preflightProject is injectable so tests do not touch the network.
var preflightProject = bootstrap.Preflight

// EnvV1 manages project environments and their deploy-key secrets.
type EnvV1 struct{}

func (EnvV1) Router(router *mux.Router) {
	router.HandleFunc("/api/v1/secret", EnvV1{}.SecretCreate).Methods("POST")
	router.HandleFunc("/api/v1/secret", EnvV1{}.Secrets).Methods("GET")
	router.HandleFunc("/api/v1/secret/{name}", EnvV1{}.SecretDelete).Methods("DELETE")
	router.HandleFunc("/api/v1/environment", EnvV1{}.Environments).Methods("GET")
	router.HandleFunc("/api/v1/environment", EnvV1{}.EnvironmentCreate).Methods("POST")
	router.HandleFunc("/api/v1/environment/{name}", EnvV1{}.EnvironmentGet).Methods("GET")
	router.HandleFunc("/api/v1/environment/{name}", EnvV1{}.EnvironmentDelete).Methods("DELETE")
	router.HandleFunc("/api/v1/environment/{name}/ssh", EnvV1{}.EnvironmentSSH).Methods("GET")
}

type secretRequest struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

// SecretCreate generates an SSH deploy key. The public key is returned for
// registration at the git host; the private key never leaves the server.
func (EnvV1) SecretCreate(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireAdmin(w, r); !ok {
		return
	}
	req := secretRequest{}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		ErrorJson(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	if req.Type != "" && req.Type != "ssh_deploy_key" {
		ErrorJson(w, http.StatusUnprocessableEntity, "invalid_type",
			"only ssh_deploy_key secrets are supported in this phase")
		return
	}
	if service.SERVICE.Secrets == nil {
		ErrorJson(w, http.StatusServiceUnavailable, "secret_store", "secret store is not available")
		return
	}
	secret, err := service.SERVICE.Secrets.CreateDeployKey(req.Name)
	if err != nil {
		ErrorJson(w, http.StatusUnprocessableEntity, "invalid_secret", err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, secret)
}

// Secrets lists deploy keys (public metadata only).
func (EnvV1) Secrets(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireAdmin(w, r); !ok {
		return
	}
	if service.SERVICE.Secrets == nil {
		ResponseJson(w, schema.ListSecret{})
		return
	}
	items := service.SERVICE.Secrets.List()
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
	if _, ok := requireAdmin(w, r); !ok {
		return
	}
	name, _ := GetArg(r, "name")
	if service.SERVICE.Secrets == nil {
		ErrorJson(w, http.StatusNotFound, "not_found", "secret not found")
		return
	}
	if _, exists := service.SERVICE.Secrets.Get(name); !exists {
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
	return IsAdmin(user) || environment.Owner == user.Name
}

// Environments lists project environments.
func (EnvV1) Environments(w http.ResponseWriter, r *http.Request) {
	user, ok := GetUser(r)
	if !ok {
		ErrorJson(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return
	}
	owner := ""
	if !IsAdmin(user) {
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
	req.Name = strings.TrimSpace(req.Name)
	req.Image = strings.TrimSpace(req.Image)
	req.Project.Url = strings.TrimSpace(req.Project.Url)
	if !storage.ValidFileName(req.Name) {
		ErrorJson(w, http.StatusBadRequest, "invalid_name", "a valid environment name is required")
		return
	}
	if service.SERVICE.Environments != nil {
		if _, exists := service.SERVICE.Environments.Get(req.Name); exists {
			ErrorJson(w, http.StatusConflict, "already_exists", "environment "+req.Name+" already exists")
			return
		}
	}
	req.Template = strings.TrimSpace(req.Template)
	if req.Template != "" && req.Image != "" {
		ErrorJson(w, http.StatusUnprocessableEntity, "invalid_template",
			"template and image cannot be combined; template is the preferred source")
		return
	}
	var template schema.Template
	var image schema.Image
	useTemplate := req.Template != ""
	if useTemplate {
		if service.SERVICE.Templates == nil {
			ErrorJson(w, http.StatusUnprocessableEntity, "invalid_template", "no templates are registered")
			return
		}
		var exists bool
		template, exists = service.SERVICE.Templates.Get(req.Template)
		if !exists {
			ErrorJson(w, http.StatusUnprocessableEntity, "invalid_template",
				"template "+req.Template+" does not exist")
			return
		}
		req.Image = template.Image
	} else if req.Image != "" {
		// Legacy clients may still send an image and explicit resources.
		if service.SERVICE.Images == nil {
			ErrorJson(w, http.StatusUnprocessableEntity, "invalid_image", "no images are registered")
			return
		}
		var exists bool
		image, exists = service.SERVICE.Images.Get(req.Image)
		if !exists {
			ErrorJson(w, http.StatusUnprocessableEntity, "invalid_image", "image "+req.Image+" does not exist")
			return
		}
	} else {
		ErrorJson(w, http.StatusUnprocessableEntity, "invalid_template",
			"template is required (image is accepted only for legacy clients)")
		return
	}
	if req.Project.Url == "" {
		ErrorJson(w, http.StatusUnprocessableEntity, "invalid_project", "project.url is required")
		return
	}
	for _, key := range req.SSHKeys {
		if key = strings.TrimSpace(key); key != "" && !validSSHPublicKey(key) {
			ErrorJson(w, http.StatusUnprocessableEntity, "invalid_ssh_key", "invalid SSH public key")
			return
		}
	}
	privateKey := ""
	authType := strings.TrimSpace(req.Project.Auth.Type)
	if authType != "" && authType != "ssh_deploy_key" {
		ErrorJson(w, http.StatusUnprocessableEntity, "invalid_auth",
			"only ssh_deploy_key project credentials are supported")
		return
	}
	if authType == "ssh_deploy_key" {
		if req.Project.Auth.SecretRef == "" {
			ErrorJson(w, http.StatusUnprocessableEntity, "invalid_auth", "auth.secretRef is required")
			return
		}
		if service.SERVICE.Secrets == nil {
			ErrorJson(w, http.StatusUnprocessableEntity, "invalid_auth", "secret store is not available")
			return
		}
		key, err := service.SERVICE.Secrets.PrivateKey(req.Project.Auth.SecretRef)
		if err != nil {
			ErrorJson(w, http.StatusUnprocessableEntity, "invalid_auth", err.Error())
			return
		}
		privateKey = key
	}
	knownHosts, err := preflightProject(req.Project.Url, req.Project.Ref, privateKey)
	if err != nil {
		ErrorJson(w, http.StatusUnprocessableEntity, "project_unreachable", err.Error())
		return
	}
	// A template supplies image, disk, CPU, memory and initial user, exactly
	// like POST /api/v1/instance; only the project data is environment-specific.
	conf := &schema.Instance{
		Name:  req.Name,
		Start: "true",
		CloudInit: &schema.CloudInit{
			Hostname: req.Name,
			SSHKeys:  req.SSHKeys,
		},
	}
	loginUser := ""
	if useTemplate {
		conf.Template = template.Name
		if status, code, err := applyTemplate(conf); err != nil {
			ErrorJson(w, status, code, err.Error())
			return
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
		conf.Family = image.OsFamily
		conf.DataStore = image.Datastore
		conf.MaxCpu = cpu
		conf.MaxMem = uint64(mem) * 1024
		conf.Disks = []schema.Disk{{
			Source: imageSource(image),
			Format: image.Format,
			Bus:    "virtio",
			Clone:  "linked",
		}}
	}
	if loginUser == "" {
		loginUser = "ubuntu"
	}
	if conf.CloudInit.User == "" {
		conf.CloudInit.User = loginUser
	}
	repoPath := strings.TrimSpace(req.Project.Path)
	if repoPath == "" {
		repoPath = "/home/" + loginUser + "/repo"
	}
	projectData, err := bootstrap.UserData(bootstrap.Config{
		User:       loginUser,
		RepoURL:    req.Project.Url,
		Ref:        req.Project.Ref,
		RepoPath:   repoPath,
		PostCreate: req.Project.PostCreate,
		DeployKey:  privateKey,
		KnownHosts: knownHosts,
	})
	if err != nil {
		ErrorJson(w, http.StatusUnprocessableEntity, "invalid_project", err.Error())
		return
	}
	conf.CloudInit.UserData = projectData
	// Keep the stored spec informative for lists; the template remains the
	// single source of truth when the guest is (re)created.
	req.Resources = schema.EnvironmentResources{Cpu: conf.MaxCpu, Mem: uint(conf.MaxMem / 1024)}
	dom, _, status, err := createInstance(conf)
	if err != nil {
		ErrorJson(w, status, "create_failed", err.Error())
		return
	}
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
			Owner:  user.Name,
			Labels: labels,
		})
	}
	req.Owner = user.Name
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
		ErrorJson(w, http.StatusInternalServerError, "environment_store", "cannot persist the environment")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]interface{}{
		"environment": req,
		"ssh":         ssh,
	})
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
			if active, _ := dom.IsActive(); active {
				dom.Free()
				ErrorJson(w, http.StatusConflict, "guest_active", "guest is still running")
				return
			}
			dom.Free()
			ErrorJson(w, status, "delete_failed", err.Error())
			return
		}
		dom.Free()
	}
	if service.SERVICE.Meta != nil && environment.InstanceName != "" {
		_ = service.SERVICE.Meta.Del(environment.InstanceName)
	}
	if _, err := service.SERVICE.Environments.Del(name); err != nil {
		ErrorJson(w, http.StatusInternalServerError, "environment_store", err.Error())
		return
	}
	ResponseJson(w, map[string]string{"message": "deleted"})
}
