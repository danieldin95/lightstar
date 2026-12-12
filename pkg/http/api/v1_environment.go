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
	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
	"github.com/danieldin95/lightstar/pkg/task"
	"github.com/gorilla/mux"
)

// EnvironmentLabel records which environment created a guest.
const EnvironmentLabel = "lightstar.io/environment"

// preflightProject is injectable so tests do not touch the network.
var preflightProject = bootstrap.Preflight
var createEnvironmentGuest = createInstance
var environmentCreations sync.Map

// EnvV1 manages project environments and their deploy-key secrets.
type EnvV1 struct{}

func (EnvV1) Router(router *mux.Router) {
	router.HandleFunc("/api/v1/secret", EnvV1{}.SecretCreate).Methods("POST")
	router.HandleFunc("/api/v1/secret", EnvV1{}.Secrets).Methods("GET")
	router.HandleFunc("/api/v1/secret/{name}", EnvV1{}.SecretDelete).Methods("DELETE")
	router.HandleFunc("/api/v1/secret/{name}/public-key", EnvV1{}.SecretPublicKey).Methods("GET")
	router.HandleFunc("/api/v1/environment", EnvV1{}.Environments).Methods("GET")
	router.HandleFunc("/api/v1/environment", EnvV1{}.EnvironmentCreate).Methods("POST")
	router.HandleFunc("/api/v1/environment/{name}/clone", EnvV1{}.EnvironmentClone).Methods("POST")
	router.HandleFunc("/api/v1/environment/preflight", EnvV1{}.EnvironmentPreflight).Methods("POST")
	router.HandleFunc("/api/v1/environment/{name}", EnvV1{}.EnvironmentGet).Methods("GET")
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
	if _, ok := requireScope(w, r, service.ScopeSecretRW); !ok {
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
	writeJSON(w, http.StatusCreated, secret)
}

// SecretPublicKey downloads only the public half of either key type.
func (EnvV1) SecretPublicKey(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireScope(w, r, service.ScopeSecretR, service.ScopeSecretRW); !ok {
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
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": key.Name + ".pub"}))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = io.WriteString(w, strings.TrimSpace(key.PublicKey)+"\n")
}

// Secrets lists generated deploy keys and imported login public keys.
func (EnvV1) Secrets(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireScope(w, r, service.ScopeSecretR, service.ScopeSecretRW); !ok {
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
	if _, ok := requireScope(w, r, service.ScopeSecretRW); !ok {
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
		Project:   source.Project,
		SSHKeys:   append([]string(nil), source.SSHKeys...),
	}
	if next.Template != "" {
		// The source records the image resolved from its template; the create
		// path rejects template+image, so carry only the template.
		next.Image = ""
	}
	createEnvironment(w, r, user, next)
}

// createEnvironment validates a create request and starts the sync or async
// creation. Both POST /api/v1/environment and the clone endpoint share it.
func createEnvironment(w http.ResponseWriter, r *http.Request, user schema.User, req schema.Environment) {
	req.Name = strings.TrimSpace(req.Name)
	req.Image = strings.TrimSpace(req.Image)
	req.Project.Url = strings.TrimSpace(req.Project.Url)
	if !service.ValidCatalogName(req.Name) {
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
	clone := strings.TrimSpace(req.Clone)
	if clone == "" {
		clone = "linked"
	}
	if clone != "linked" && clone != "full" {
		ErrorJson(w, http.StatusUnprocessableEntity, "invalid_clone", "clone must be linked or full")
		return
	}
	req.Clone = clone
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
	// Reserve names across both sync and async requests until creation finishes.
	if _, busy := environmentCreations.LoadOrStore(req.Name, struct{}{}); busy {
		ErrorJson(w, http.StatusConflict, "already_exists", "environment "+req.Name+" is being created")
		return
	}
	plan := environmentPlan{Request: req, Template: template, Image: image, PrivateKey: privateKey}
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

// environmentPreflightTimeout bounds the synchronous access test, so an
// unreachable host cannot pin an HTTP request forever.
var environmentPreflightTimeout = 20 * time.Second

type environmentPreflightRequest struct {
	Url       string `json:"url"`
	Ref       string `json:"ref"`
	SecretRef string `json:"secretRef"`
}

type environmentPreflightResult struct {
	err error
}

// EnvironmentPreflight verifies the project URL and optional deploy key before
// an environment is created, so the Dashboard can offer a Test access button.
func (EnvV1) EnvironmentPreflight(w http.ResponseWriter, r *http.Request) {
	user, ok := GetUser(r)
	if !ok {
		ErrorJson(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return
	}
	if !HasScope(user, service.ScopeInstanceRW) {
		ErrorJson(w, http.StatusForbidden, "forbidden", "instance:rw scope required")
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
	privateKey := ""
	if req.SecretRef != "" {
		if service.SERVICE.Secrets == nil {
			ErrorJson(w, http.StatusUnprocessableEntity, "invalid_auth", "secret store is not available")
			return
		}
		key, err := service.SERVICE.Secrets.PrivateKey(req.SecretRef)
		if err != nil {
			ErrorJson(w, http.StatusUnprocessableEntity, "invalid_auth", err.Error())
			return
		}
		privateKey = key
	}
	result := make(chan environmentPreflightResult, 1)
	go func() {
		_, err := preflightProject(req.Url, req.Ref, privateKey)
		result <- environmentPreflightResult{err: err}
	}()
	select {
	case res := <-result:
		if res.err != nil {
			ErrorJson(w, http.StatusUnprocessableEntity, "project_unreachable", res.err.Error())
			return
		}
		ResponseJson(w, map[string]interface{}{"ok": true})
	case <-time.After(environmentPreflightTimeout):
		ErrorJson(w, http.StatusGatewayTimeout, "project_timeout", "repository access test timed out")
	}
}

type environmentPlan struct {
	Request    schema.Environment
	Template   schema.Template
	Image      schema.Image
	PrivateKey string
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
