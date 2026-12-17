package api

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/danieldin95/lightstar/pkg/compute"
	"github.com/danieldin95/lightstar/pkg/event"
	"github.com/danieldin95/lightstar/pkg/libstar"
	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
	"github.com/danieldin95/lightstar/pkg/storage"
	"github.com/danieldin95/lightstar/pkg/task"
	"github.com/gorilla/mux"
)

// InstanceV1 is the automation-oriented instance API. It delegates the actual
// libvirt work to the same createInstance used by /api/instance, and adds
// labels, idempotency and batch creation on top.
type InstanceV1 struct{}

func (InstanceV1) Router(router *mux.Router) {
	router.HandleFunc("/api/v1/instance", InstanceV1{}.List).Methods("GET")
	router.HandleFunc("/api/v1/instance", InstanceV1{}.Create).Methods("POST")
	router.HandleFunc("/api/v1/instance/by-name/{name}", InstanceV1{}.GetByName).Methods("GET")
	router.HandleFunc("/api/v1/instance/batch", InstanceV1{}.Batch).Methods("POST")
	router.HandleFunc("/api/v1/instance/{id}/owner", InstanceV1{}.SetOwner).Methods("PUT")
	// One guest by UUID or name, and the power actions a development or test
	// controller drives: start/stop/suspend/resume (plus reset and force-stop).
	router.HandleFunc("/api/v1/instance/{id}", InstanceV1{}.Get).Methods("GET")
	router.HandleFunc("/api/v1/instance/{id}/action", InstanceV1{}.Action).Methods("POST")
	// Export one disk of a shut-off guest as a standalone catalogue image.
	router.HandleFunc("/api/v1/instance/{id}/export", InstanceV1{}.ExportImage).Methods("POST")
	// Reclaim: one sweep, one guest, or the guests matching a label set. The
	// batch delete is a dry run unless confirm=true.
	router.HandleFunc("/api/v1/instance/gc", InstanceV1{}.GC).Methods("POST")
	router.HandleFunc("/api/v1/instance/{id}/renew", InstanceV1{}.Renew).Methods("POST")
	router.HandleFunc("/api/v1/instance/{id}", InstanceV1{}.Delete).Methods("DELETE")
	router.HandleFunc("/api/v1/instance", InstanceV1{}.Reclaim).Methods("DELETE")
}

// automationUser is the audit identity for tokens.
func automationUser(user schema.User) string {
	if user.Token != "" {
		return "token:" + user.Token
	}
	return user.Name
}

func writeRaw(w http.ResponseWriter, status int, body []byte) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

func writeJSON(w http.ResponseWriter, status int, v interface{}) []byte {
	payload, err := json.Marshal(v)
	if err != nil {
		ErrorJson(w, http.StatusInternalServerError, "encode", err.Error())
		return nil
	}
	writeRaw(w, status, payload)
	return payload
}

// loadInstanceMeta attaches the instances.json metadata to a guest.
func loadInstanceMeta(inst *schema.Instance) {
	if service.SERVICE.Meta == nil || inst == nil {
		return
	}
	if meta, ok := service.SERVICE.Meta.Get(inst.Name); ok {
		meta.Apply(inst)
	}
}

// saveInstanceMeta persists labels, ownership, lifecycle and expiry for a new
// guest.
func saveInstanceMeta(inst *schema.Instance, owner string, labels map[string]string, lifecycle, expiresAt string) error {
	if service.SERVICE.Meta == nil || inst == nil {
		return nil
	}
	if err := service.SERVICE.Meta.Set(service.InstanceMeta{
		Name:      inst.Name,
		Labels:    labels,
		Owner:     owner,
		Lifecycle: lifecycle,
		ExpiresAt: expiresAt,
	}); err != nil {
		return err
	}
	if meta, ok := service.SERVICE.Meta.Get(inst.Name); ok {
		meta.Apply(inst)
	}
	return nil
}

func publishInstanceEvent(typ, user string, inst schema.Instance) {
	event.Publish(event.Event{
		Type: typ,
		User: user,
		Node: "localhost",
		Data: map[string]interface{}{
			"name":   inst.Name,
			"uuid":   inst.UUID,
			"state":  inst.State,
			"labels": inst.Labels,
		},
	})
}

// List returns guests, optionally filtered by ?label=k=v,k2.
func (InstanceV1) List(w http.ResponseWriter, r *http.Request) {
	user, ok := GetUser(r)
	if !ok {
		ErrorJson(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return
	}
	matchers, err := ParseLabelQuery(GetQueryOne(r, "label"))
	if err != nil {
		ErrorJson(w, http.StatusBadRequest, "invalid_label", err.Error())
		return
	}
	all := schema.ListInstance{Items: make([]schema.Instance, 0, 32)}
	Instance{}.GetByUser(&user, &all)
	items := make([]schema.Instance, 0, len(all.Items))
	for _, inst := range all.Items {
		loadInstanceMeta(&inst)
		if MatchLabels(inst.Labels, matchers) {
			items = append(items, inst)
		}
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].Name < items[j].Name })
	list := schema.ListInstance{Items: items}
	list.Metadata.Size = len(items)
	list.Metadata.Total = len(items)
	ResponseJson(w, list)
}

// GetByName looks a guest up by its name instead of its UUID.
func (InstanceV1) GetByName(w http.ResponseWriter, r *http.Request) {
	user, ok := GetUser(r)
	if !ok {
		ErrorJson(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return
	}
	name, ok := GetArg(r, "name")
	if !ok || name == "" {
		ErrorJson(w, http.StatusBadRequest, "invalid_name", "guest name is required")
		return
	}
	dom, err := lookupGuest(name)
	if err != nil {
		ErrorJson(w, http.StatusNotFound, "not_found", err.Error())
		return
	}
	defer dom.Free()
	if !CanAccessInstance(&user, dom.UUID, dom.Name) {
		ErrorJson(w, http.StatusForbidden, "forbidden", "guest belongs to another user")
		return
	}
	inst := compute.NewInstance(*dom)
	loadInstanceMeta(&inst)
	fillInstanceDiskVolumes(&inst)
	fillInstanceInterfaceIPs(&inst)
	ResponseJson(w, inst)
}

// guestOwnerAdmin reports whether the caller may reassign a guest owner.
// Ownership changes are administrative: a guest token with instance:rw must
// not be able to hand its guest to another account (or clear the owner).
func guestOwnerAdmin(user schema.User) bool {
	return user.Type == "admin" || HasScope(user, service.ScopeAdmin)
}

// SetOwner updates the owner recorded in the guest's automation metadata. The
// owner is a username, not a libvirt field: it is what CanAccessInstance uses
// for guests. PolarStar keeps its own manager-local ownership ledger and never
// writes this field, so the node stays independent of the manager's accounts.
func (InstanceV1) SetOwner(w http.ResponseWriter, r *http.Request) {
	user, ok := GetUser(r)
	if !ok {
		ErrorJson(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return
	}
	if !HasScope(user, service.ScopeInstanceRW) {
		ErrorJson(w, http.StatusForbidden, "forbidden", "instance:rw scope required")
		return
	}
	if !guestOwnerAdmin(user) {
		ErrorJson(w, http.StatusForbidden, "forbidden", "administrator role or admin scope required")
		return
	}
	id, _ := GetArg(r, "id")
	if strings.TrimSpace(id) == "" {
		ErrorJson(w, http.StatusBadRequest, "invalid_id", "guest id is required")
		return
	}
	body := struct {
		Owner string `json:"owner"`
	}{}
	if err := GetData(r, &body); err != nil {
		ErrorJson(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	owner := strings.TrimSpace(body.Owner)
	if len(owner) > 128 || strings.ContainsAny(owner, "\x00\r\n") {
		ErrorJson(w, http.StatusUnprocessableEntity, "invalid_owner", "a valid owner is required")
		return
	}
	dom, err := lookupGuest(id)
	if err != nil {
		ErrorJson(w, http.StatusNotFound, "not_found", err.Error())
		return
	}
	defer dom.Free()
	if service.SERVICE.Meta == nil {
		ErrorJson(w, http.StatusServiceUnavailable, "metadata_unavailable", "guest metadata store is not available")
		return
	}
	meta, _ := service.SERVICE.Meta.Get(dom.Name)
	meta.Name = dom.Name
	meta.Owner = owner
	if err := service.SERVICE.Meta.Set(meta); err != nil {
		ErrorJson(w, http.StatusInternalServerError, "metadata_error", err.Error())
		return
	}
	inst := compute.NewInstance(*dom)
	loadInstanceMeta(&inst)
	fillInstanceDiskVolumes(&inst)
	fillInstanceInterfaceIPs(&inst)
	ResponseJson(w, inst)
}

// Create creates one guest. It accepts labels and an Idempotency-Key header.
func (InstanceV1) Create(w http.ResponseWriter, r *http.Request) {
	user, ok := GetUser(r)
	if !ok {
		ErrorJson(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return
	}
	if !HasScope(user, service.ScopeInstanceRW) {
		ErrorJson(w, http.StatusForbidden, "forbidden", "instance:rw scope required")
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	_ = r.Body.Close()
	if err != nil {
		ErrorJson(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	conf := &schema.Instance{}
	if err := json.Unmarshal(body, conf); err != nil {
		ErrorJson(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	if err := ValidateLabels(conf.Labels); err != nil {
		ErrorJson(w, http.StatusUnprocessableEntity, "invalid_labels", err.Error())
		return
	}
	lifecycle, err := schema.NormalizeLifecycle(conf.Lifecycle)
	if err != nil {
		ErrorJson(w, http.StatusUnprocessableEntity, "invalid_lifecycle", err.Error())
		return
	}
	conf.Lifecycle = lifecycle
	expiresAt, err := schema.ResolveExpiry(time.Now(), conf.TTL, conf.ExpiresAt)
	if err != nil {
		ErrorJson(w, http.StatusUnprocessableEntity, "invalid_ttl", err.Error())
		return
	}
	conf.ExpiresAt = expiresAt
	if status, code, err := applyCatalogSource(conf); err != nil {
		ErrorJson(w, status, code, err.Error())
		return
	}
	if conf.CloudInit != nil {
		for _, key := range conf.CloudInit.SSHKeys {
			key = strings.TrimSpace(key)
			if key == "" {
				continue
			}
			if !validSSHPublicKey(key) {
				ErrorJson(w, http.StatusUnprocessableEntity, "invalid_ssh_key", "invalid SSH public key")
				return
			}
		}
	}
	if !storage.ValidFileName(strings.TrimSpace(conf.Name)) {
		ErrorJson(w, http.StatusBadRequest, "invalid_name", "a valid guest name is required")
		return
	}

	idemKey := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	requestHash := hashBody(body)
	if idemKey != "" {
		status, cached, replay, conflict := idem.Lookup(user.Name, idemKey, requestHash)
		if conflict {
			ErrorJson(w, http.StatusConflict, "idempotency_conflict", "Idempotency-Key was used with a different request body")
			return
		}
		if replay {
			writeRaw(w, status, cached)
			return
		}
	}

	owner := strings.TrimSpace(conf.Owner)
	if owner != "" && !guestOwnerAdmin(user) {
		ErrorJson(w, http.StatusForbidden, "forbidden", "administrator role or admin scope required to set owner")
		return
	}
	if owner == "" {
		owner = user.Name
	}

	auditUser := automationUser(user)
	if requestIsAsync(r, body) {
		created := task.Create("instance.create", user.Name)
		task.Update(created.Id, func(item *task.Task) {
			item.State, item.Stage, item.Target = task.StateRunning, "creating", conf.Name
			item.StartedAt = time.Now().Format(time.RFC3339)
		})
		go runInstanceCreate(created.Id, auditUser, owner, conf)
		payload := writeJSON(w, http.StatusAccepted, map[string]interface{}{
			"taskId": created.Id,
			"name":   conf.Name,
			"status": "pending",
		})
		if idemKey != "" && payload != nil {
			idem.Store(user.Name, idemKey, requestHash, http.StatusAccepted, payload)
		}
		return
	}

	dom, _, status, err := createInstance(conf)
	if err != nil {
		code := "create_failed"
		if status == http.StatusBadRequest {
			code = "invalid_request"
		} else if status == http.StatusConflict {
			code = "already_exists"
		}
		ErrorJson(w, status, code, err.Error())
		return
	}
	defer dom.Free()
	inst := compute.NewInstance(*dom)
	if err := saveInstanceMeta(&inst, owner, conf.Labels, conf.Lifecycle, conf.ExpiresAt); err != nil {
		// The guest exists but cannot be tracked: remove it rather than leave
		// an untracked machine behind.
		if _, reclaimErr := reclaimGuest(inst.Name, true); reclaimErr != nil {
			libstar.Warn("instance.create %s: rollback: %v", inst.Name, reclaimErr)
		}
		ErrorJson(w, http.StatusInternalServerError, "metadata_error", err.Error())
		return
	}
	publishInstanceEvent("instance.created", auditUser, inst)
	payload := writeJSON(w, http.StatusCreated, inst)
	if idemKey != "" && payload != nil {
		idem.Store(user.Name, idemKey, requestHash, http.StatusCreated, payload)
	}
}

// requestIsAsync accepts the background-task flag in the query string (used by
// the Dashboard) or in the JSON body (used by clients that cannot easily add a
// query parameter).
func requestIsAsync(r *http.Request, body []byte) bool {
	if strings.EqualFold(r.URL.Query().Get("async"), "true") {
		return true
	}
	var hint struct {
		Async bool `json:"async"`
	}
	return json.Unmarshal(body, &hint) == nil && hint.Async
}

// runInstanceCreate creates one guest in the background and keeps the task in
// sync with the same failure codes the synchronous endpoint returns.
func runInstanceCreate(id, auditUser, owner string, conf *schema.Instance) {
	defer func() {
		if recovered := recover(); recovered != nil {
			task.Update(id, func(item *task.Task) {
				item.State, item.ErrorCode = task.StateFailed, "create_failed"
				item.Error = fmt.Sprintf("instance creation interrupted: %v", recovered)
			})
		}
		if current, ok := task.Get(id); ok {
			event.Publish(event.Event{Type: "task.finished", User: auditUser, Node: "localhost",
				Data: map[string]interface{}{"taskId": id, "op": "instance.create", "state": current.State, "target": conf.Name}})
		}
	}()
	task.Update(id, func(item *task.Task) { item.Stage = "creating" })
	dom, _, status, err := createInstance(conf)
	if err != nil {
		code := "create_failed"
		switch status {
		case http.StatusBadRequest:
			code = "invalid_request"
		case http.StatusConflict:
			code = "already_exists"
		}
		task.Update(id, func(item *task.Task) {
			item.State, item.Stage, item.ErrorCode, item.Error = task.StateFailed, "creating", code, err.Error()
		})
		event.Publish(event.Event{
			Type: "instance.failed", User: auditUser, Node: "localhost",
			Data: map[string]interface{}{"name": conf.Name, "error": err.Error(), "status": status},
		})
		return
	}
	defer dom.Free()
	inst := compute.NewInstance(*dom)
	if err := saveInstanceMeta(&inst, owner, conf.Labels, conf.Lifecycle, conf.ExpiresAt); err != nil {
		if _, reclaimErr := reclaimGuest(inst.Name, true); reclaimErr != nil {
			libstar.Warn("instance.create %s: rollback: %v", inst.Name, reclaimErr)
		}
		task.Update(id, func(item *task.Task) {
			item.State, item.Stage = task.StateFailed, "metadata"
			item.ErrorCode, item.Error = "metadata_error", err.Error()
		})
		return
	}
	publishInstanceEvent("instance.created", auditUser, inst)
	task.Update(id, func(item *task.Task) {
		item.State, item.Stage, item.Progress = task.StateDone, "created", 100
		item.Items = append(item.Items, inst.Name)
	})
}

type batchRequest struct {
	Count      int               `json:"count"`
	NamePrefix string            `json:"namePrefix"`
	Template   schema.Instance   `json:"template"`
	Labels     map[string]string `json:"labels"`
	Start      bool              `json:"start"`
	// PartialOk keeps the guests already created when a later one fails. The
	// default rolls them back so a failed batch leaves nothing behind; Keep
	// rolls back nothing at all, which keeps the scene for a post-mortem.
	PartialOk bool `json:"partialOk"`
	Keep      bool `json:"keep"`
}

// Batch creates count guests from one template in the background.
func (InstanceV1) Batch(w http.ResponseWriter, r *http.Request) {
	user, ok := GetUser(r)
	if !ok {
		ErrorJson(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return
	}
	if !HasScope(user, service.ScopeInstanceRW) {
		ErrorJson(w, http.StatusForbidden, "forbidden", "instance:rw scope required")
		return
	}
	req := batchRequest{}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(&req); err != nil {
		ErrorJson(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	if req.Count < 1 || req.Count > 50 {
		ErrorJson(w, http.StatusBadRequest, "invalid_count", "count must be between 1 and 50")
		return
	}
	req.NamePrefix = strings.TrimSpace(req.NamePrefix)
	if req.NamePrefix == "" || !storage.ValidFileName(fmt.Sprintf("%s%d", req.NamePrefix, req.Count)) {
		ErrorJson(w, http.StatusBadRequest, "invalid_name_prefix", "a valid namePrefix is required")
		return
	}
	if err := ValidateLabels(req.Labels); err != nil {
		ErrorJson(w, http.StatusUnprocessableEntity, "invalid_labels", err.Error())
		return
	}
	if status, code, err := prepareBatchTemplate(&req); err != nil {
		ErrorJson(w, status, code, err.Error())
		return
	}
	names := make([]string, 0, req.Count)
	for i := 0; i < req.Count; i++ {
		names = append(names, fmt.Sprintf("%s%d", req.NamePrefix, i+1))
	}
	created := task.Create("instance.batch", user.Name)
	task.Update(created.Id, func(t *task.Task) {
		t.State = task.StateRunning
		t.StartedAt = time.Now().Format(time.RFC3339)
	})
	go runBatch(created.Id, automationUser(user), user.Name, req, names)
	writeJSON(w, http.StatusAccepted, map[string]interface{}{
		"taskId": created.Id,
		"count":  req.Count,
		"names":  names,
	})
}

// batchShouldRollback reports whether a failed batch must remove the guests it
// already created. partialOk and keep are explicit opt-outs.
func batchShouldRollback(req batchRequest) bool {
	return !req.PartialOk && !req.Keep
}

// rollbackBatchGuests removes the guests a failed batch already created, using
// the same reclaim path as the janitor so disks, metadata and the environment
// records go with them. It reports how many were reclaimed.
func rollbackBatchGuests(names []string) (int, error) {
	rolledBack := 0
	var firstErr error
	for _, name := range names {
		if strings.TrimSpace(name) == "" {
			continue
		}
		removed, err := reclaimGuest(name, true)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if removed {
			rolledBack++
		}
	}
	return rolledBack, firstErr
}

// Resolve catalogue templates before starting the task, so invalid input does
// not create a background task or silently fall back to an empty guest.
func prepareBatchTemplate(req *batchRequest) (int, string, error) {
	lifecycle, err := schema.NormalizeLifecycle(req.Template.Lifecycle)
	if err != nil {
		return http.StatusUnprocessableEntity, "invalid_lifecycle", err
	}
	req.Template.Lifecycle = lifecycle
	expiresAt, err := schema.ResolveExpiry(time.Now(), req.Template.TTL, req.Template.ExpiresAt)
	if err != nil {
		return http.StatusUnprocessableEntity, "invalid_ttl", err
	}
	req.Template.ExpiresAt = expiresAt
	req.Template.Labels = make(map[string]string, len(req.Labels)+1)
	for key, value := range req.Labels {
		req.Template.Labels[key] = value
	}
	if status, code, err := applyCatalogSource(&req.Template); err != nil {
		return status, code, err
	}
	if req.Template.CloudInit != nil {
		for _, key := range req.Template.CloudInit.SSHKeys {
			if key = strings.TrimSpace(key); key != "" && !validSSHPublicKey(key) {
				return http.StatusUnprocessableEntity, "invalid_ssh_key", fmt.Errorf("invalid SSH public key")
			}
		}
	}
	req.Labels = req.Template.Labels
	return 0, "", nil
}

func runBatch(id, auditUser, owner string, req batchRequest, names []string) {
	defer func() {
		if rec := recover(); rec != nil {
			task.Update(id, func(t *task.Task) {
				t.State = task.StateFailed
				t.Error = fmt.Sprintf("panic: %v", rec)
			})
		}
	}()
	for i, name := range names {
		conf := req.Template
		conf.Name = name
		conf.Labels = req.Labels
		conf.Start = "false"
		if req.Start {
			conf.Start = "true"
		}
		dom, _, status, err := createInstance(&conf)
		if err != nil {
			msg := fmt.Sprintf("create %s: %s", name, err.Error())
			if batchShouldRollback(req) {
				// Compensation: a failed batch must not leave the guests it
				// already created behind. Keep/partialOk opt out explicitly.
				created, _ := task.Get(id)
				if rolledBack, rollbackErr := rollbackBatchGuests(created.Items); rollbackErr != nil {
					msg += fmt.Sprintf("; rollback failed: %v", rollbackErr)
				} else if rolledBack > 0 {
					msg += fmt.Sprintf("; rolled back %d guest(s)", rolledBack)
				}
			}
			task.Update(id, func(t *task.Task) {
				t.State = task.StateFailed
				t.Error = msg
				t.Progress = i * 100 / len(names)
			})
			event.Publish(event.Event{
				Type: "instance.failed", User: auditUser, Node: "localhost",
				Data: map[string]interface{}{"name": name, "error": err.Error(), "status": status},
			})
			return
		}
		inst := compute.NewInstance(*dom)
		dom.Free()
		if err := saveInstanceMeta(&inst, owner, req.Labels, req.Template.Lifecycle, req.Template.ExpiresAt); err != nil {
			if _, reclaimErr := reclaimGuest(inst.Name, true); reclaimErr != nil {
				libstar.Warn("instance.batch %s: rollback: %v", inst.Name, reclaimErr)
			}
			task.Update(id, func(t *task.Task) {
				t.State = task.StateFailed
				t.Error = fmt.Sprintf("track %s: %v", inst.Name, err)
				t.Progress = i * 100 / len(names)
			})
			return
		}
		publishInstanceEvent("instance.created", auditUser, inst)
		task.Update(id, func(t *task.Task) {
			t.Items = append(t.Items, inst.Name)
			t.Progress = (i + 1) * 100 / len(names)
		})
	}
	task.Update(id, func(t *task.Task) {
		t.State = task.StateDone
		t.Progress = 100
	})
	event.Publish(event.Event{Type: "task.finished", User: auditUser, Node: "localhost",
		Data: map[string]interface{}{"taskId": id, "op": "instance.batch", "state": task.StateDone}})
}

// imageSource renders the libvirt-facing disk source. Registered images keep a
// datastore-relative file, while StorePath.Unix expects the alias form
// "datastore@01:/file", so normalise the separator here.
func imageSource(image schema.Image) string {
	file := image.File
	if !strings.HasPrefix(file, "/") {
		file = "/" + file
	}
	return image.Datastore + ":" + file
}

func checkImageArch(requested string, image schema.Image) (string, string, error) {
	arch, err := schema.NormalizeArch(requested)
	if err != nil {
		return "", "invalid_arch", err
	}
	if arch != "" && arch != image.Arch {
		return "", "arch_mismatch", fmt.Errorf("requested architecture %s does not match image %s (%s)", arch, image.Name, image.Arch)
	}
	return image.Arch, "", nil
}

// applyCatalogSource also supports clients that select a registered image
// directly. Both paths use the same defaults and architecture checks.
func applyCatalogSource(conf *schema.Instance) (int, string, error) {
	if conf.Template != "" {
		if conf.Image != "" {
			return http.StatusUnprocessableEntity, "template_conflict", fmt.Errorf("template and image cannot be combined")
		}
		return applyTemplate(conf)
	}
	if conf.Image == "" {
		return 0, "", nil
	}
	if len(conf.Disks) != 0 {
		return http.StatusUnprocessableEntity, "image_conflict", fmt.Errorf("image and disks cannot be combined")
	}
	if images := service.SERVICE.Images; images != nil {
		if image, ok := images.Get(conf.Image); ok {
			return applyGuestImage(conf, image, schema.Template{OsFamily: image.OsFamily, DefaultUser: image.DefaultUser})
		}
	}
	return http.StatusNotFound, "image_not_found", fmt.Errorf("image %q not found", conf.Image)
}

func applyTemplate(conf *schema.Instance) (int, string, error) {
	if service.SERVICE.Templates == nil || service.SERVICE.Images == nil {
		return http.StatusNotFound, "template_not_found", fmt.Errorf("template %q not found", conf.Template)
	}
	template, ok := service.SERVICE.Templates.Get(conf.Template)
	if !ok {
		return http.StatusNotFound, "template_not_found", fmt.Errorf("template %q not found", conf.Template)
	}
	image, ok := service.SERVICE.Images.Get(template.Image)
	if !ok {
		return http.StatusInternalServerError, "template_image_missing",
			fmt.Errorf("template %q references missing image %q", template.Name, template.Image)
	}
	if len(conf.Disks) > 0 {
		return http.StatusUnprocessableEntity, "template_conflict",
			fmt.Errorf("template and disks cannot be combined")
	}
	return applyGuestImage(conf, image, template)
}

func applyGuestImage(conf *schema.Instance, image schema.Image, template schema.Template) (int, string, error) {
	arch, code, err := checkImageArch(conf.Arch, image)
	if err != nil {
		return http.StatusUnprocessableEntity, code, err
	}
	conf.Arch = arch
	clone := strings.TrimSpace(conf.Clone)
	if clone == "" {
		clone = "linked"
	}
	if clone != "linked" && clone != "full" {
		return http.StatusUnprocessableEntity, "invalid_clone", fmt.Errorf("clone must be linked or full")
	}
	if conf.DataStore == "" {
		conf.DataStore = image.Datastore
	}
	if conf.Family == "" {
		conf.Family = template.OsFamily
	}
	if conf.MaxCpu == 0 {
		conf.MaxCpu = template.DefaultCpu
	}
	if conf.MaxCpu == 0 {
		conf.MaxCpu = 2
	}
	if conf.MaxMem == 0 {
		conf.MaxMem = uint64(template.DefaultMem) * 1024
	}
	if conf.MaxMem == 0 {
		conf.MaxMem = 2 * 1024 * 1024
	}
	if conf.CloudInit != nil && conf.CloudInit.User == "" {
		conf.CloudInit.User = template.DefaultUser
	}
	if template.Name != "" {
		if conf.Labels == nil {
			conf.Labels = make(map[string]string, 2)
		}
		// The system label is added after user label validation on purpose.
		conf.Labels[TemplateLabel] = template.Name
	}
	disk := schema.Disk{
		Source: imageSource(image),
		Format: image.Format,
		Bus:    "virtio",
		Clone:  clone,
	}
	// The minimum disk belongs to the template: the cloned image is grown to
	// it when the guest is defined. Without this the guest kept the image size
	// and the template setting was silently ignored.
	if template.MinDisk != "" {
		size, err := libstar.ParseSizeBytes(template.MinDisk)
		if err != nil {
			return http.StatusUnprocessableEntity, "invalid_template_disk",
				fmt.Errorf("template %q has invalid minDisk %q", template.Name, template.MinDisk)
		}
		disk.Size = strconv.FormatUint(size, 10)
		disk.SizeUnit = "Bytes"
	}
	conf.Disks = []schema.Disk{disk}
	// Network info belongs to the template so instantiated guests are
	// reachable without repeating the interface in every create dialog.
	if len(conf.Interfaces) == 0 {
		if len(template.Interfaces) > 0 {
			conf.Interfaces = append([]schema.Interface{}, template.Interfaces...)
		} else {
			// Backward compatibility for templates created before templates
			// carried interfaces: use the standard libvirt default bridge.
			conf.Interfaces = []schema.Interface{{Source: "virbr0", Model: "virtio"}}
		}
	}
	return 0, "", nil
}

// validSSHPublicKey accepts the common OpenSSH public key prefixes.
func validSSHPublicKey(key string) bool {
	fields := strings.Fields(key)
	if len(fields) < 2 {
		return false
	}
	for _, prefix := range []string{"ssh-", "ecdsa-sha2-", "sk-ssh-", "sk-ecdsa-"} {
		if strings.HasPrefix(fields[0], prefix) {
			return true
		}
	}
	return false
}

// Get returns one guest by UUID or name, with its automation metadata applied.
// Automation clients poll it after an action to read the resulting state.
func (InstanceV1) Get(w http.ResponseWriter, r *http.Request) {
	user, ok := GetUser(r)
	if !ok {
		ErrorJson(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return
	}
	id, _ := GetArg(r, "id")
	dom, err := lookupGuest(id)
	if err != nil {
		ErrorJson(w, http.StatusNotFound, "not_found", "guest not found")
		return
	}
	defer dom.Free()
	if !CanAccessInstance(&user, dom.UUID, dom.Name) {
		ErrorJson(w, http.StatusForbidden, "forbidden", "access to instance denied")
		return
	}
	inst := compute.NewInstance(*dom)
	loadInstanceMeta(&inst)
	fillInstanceDiskVolumes(&inst)
	fillInstanceInterfaceIPs(&inst)
	ResponseJson(w, inst)
}

// v1InstanceAction maps the automation action names onto the libvirt actions
// shared with the node dashboard. "stop" is the graceful shutdown an
// automation client expects; "force-stop" powers the guest off.
func v1InstanceAction(name string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "start", "suspend", "resume", "reset":
		return strings.ToLower(strings.TrimSpace(name)), nil
	case "stop", "shutdown":
		return "shutdown", nil
	case "force-stop", "force-off", "poweroff", "destroy":
		return "destroy", nil
	}
	return "", fmt.Errorf("unsupported action %q (use start, stop, force-stop, suspend, resume or reset)", name)
}

// runInstanceAction is the power action executor; tests substitute it so the
// handler can be exercised without a hypervisor.
var runInstanceAction = applyInstanceAction

// Action runs one power action on a guest: start, stop (graceful shutdown),
// force-stop (power off), suspend, resume or reset. It needs instance:rw and
// answers with the guest identity, the executed action and its lifecycle so a
// controller can decide whether to wait for the guest or wake it later.
func (InstanceV1) Action(w http.ResponseWriter, r *http.Request) {
	user, ok := GetUser(r)
	if !ok {
		ErrorJson(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return
	}
	if !HasScope(user, service.ScopeInstanceRW) {
		ErrorJson(w, http.StatusForbidden, "forbidden", "instance:rw scope required")
		return
	}
	id, _ := GetArg(r, "id")
	var req struct {
		Action string `json:"action"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&req); err != nil {
		ErrorJson(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	action, err := v1InstanceAction(req.Action)
	if err != nil {
		ErrorJson(w, http.StatusBadRequest, "invalid_action", err.Error())
		return
	}

	storageChanges.Lock()
	defer storageChanges.Unlock()
	dom := AccessInstance(w, r, id)
	if dom == nil {
		return
	}
	defer dom.Free()
	if err := runInstanceAction(dom, action); err != nil {
		ErrorJson(w, http.StatusInternalServerError, "action_failed", err.Error())
		return
	}
	lifecycle := schema.LifecycleEphemeral
	if service.SERVICE.Meta != nil {
		if meta, exists := service.SERVICE.Meta.Get(dom.Name); exists && meta.Lifecycle != "" {
			lifecycle = meta.Lifecycle
		}
	}
	ResponseJson(w, map[string]string{
		"message":   "success",
		"action":    action,
		"name":      dom.Name,
		"uuid":      dom.UUID,
		"lifecycle": lifecycle,
	})
}
