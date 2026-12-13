package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"github.com/danieldin95/lightstar/pkg/libstar"
	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
	"github.com/danieldin95/lightstar/pkg/task"
)

// Catalog sync copies catalog resources (deploy keys, images and templates)
// from one managed node to another. The manager orchestrates the copy: the
// source node exports the bytes/key material through its automation API, the
// manager streams them to the target node, and every resource is created with
// the target node's own service token. Nothing is copied when a same-named
// resource already exists, so a sync is idempotent and safe to repeat.

const (
	catalogSyncSecrets   = "secrets"
	catalogSyncImages    = "images"
	catalogSyncTemplates = "templates"
)

// catalogSyncOrder is the dependency order: images must exist before their
// templates can be created on the target node.
var catalogSyncOrder = []string{catalogSyncSecrets, catalogSyncImages, catalogSyncTemplates}

type clusterCatalogSyncRequest struct {
	Source    string              `json:"source"`
	Target    string              `json:"target"`
	Resources []string            `json:"resources"`
	Names     map[string][]string `json:"names"`
	Datastore string              `json:"datastore"`
}

type clusterCatalogSyncResponse struct {
	TaskID string `json:"taskId"`
	Source string `json:"source"`
	Target string `json:"target"`
	State  string `json:"state"`
}

type catalogSyncGateError struct {
	status  int
	code    string
	message string
}

func (e *catalogSyncGateError) Error() string { return e.message }

func catalogSyncNodeGate(node schema.ClusterNode, write bool) *catalogSyncGateError {
	if node.Disabled {
		return &catalogSyncGateError{http.StatusConflict, "node_disabled", "node is disabled"}
	}
	if node.Status.Quarantined || node.Status.State == schema.NodeStateQuarantined {
		return &catalogSyncGateError{http.StatusConflict, "node_quarantined", "node is quarantined"}
	}
	if node.Status.State == schema.NodeStateUnreachable {
		return &catalogSyncGateError{http.StatusServiceUnavailable, "node_unavailable", "node is unreachable"}
	}
	if write && node.Status.Maintenance {
		return &catalogSyncGateError{http.StatusConflict, "node_maintenance",
			"node is in maintenance; catalog sync writes are refused"}
	}
	if node.AuthType == schema.NodeAuthLegacyBasic {
		return &catalogSyncGateError{http.StatusConflict, "node_read_only",
			"legacy_basic nodes do not support catalog sync; upgrade the node"}
	}
	return nil
}

// normalizeCatalogSyncResources validates the requested resource list and
// returns it in dependency order.
func normalizeCatalogSyncResources(resources []string) ([]string, error) {
	if len(resources) == 0 {
		return append([]string{}, catalogSyncOrder...), nil
	}
	seen := make(map[string]bool, len(resources))
	for _, resource := range resources {
		name := strings.ToLower(strings.TrimSpace(resource))
		switch name {
		case catalogSyncSecrets, catalogSyncImages, catalogSyncTemplates:
			seen[name] = true
		case "":
			continue
		default:
			return nil, fmt.Errorf("unknown catalog resource %q (want secrets, images or templates)", resource)
		}
	}
	out := make([]string, 0, len(seen))
	for _, name := range catalogSyncOrder {
		if seen[name] {
			out = append(out, name)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("at least one resource is required")
	}
	return out, nil
}

func catalogSyncSelected(selection map[string][]string, resource, name string) bool {
	names := selection[resource]
	if len(names) == 0 {
		return true
	}
	for _, item := range names {
		if strings.TrimSpace(item) == name {
			return true
		}
	}
	return false
}

// CatalogSync starts a manager-side copy of deploy keys, images and templates
// from one node's catalog to another. The copy runs as a cluster task; the
// response carries its id for polling.
func (Cluster) CatalogSync(w http.ResponseWriter, r *http.Request) {
	if !clusterAccessAllowed(w, r) {
		return
	}
	req := clusterCatalogSyncRequest{}
	if err := GetData(r, &req); err != nil {
		ErrorJson(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	req.Source = strings.TrimSpace(req.Source)
	req.Target = strings.TrimSpace(req.Target)
	req.Datastore = strings.TrimSpace(req.Datastore)
	if req.Source == "" || req.Target == "" {
		ErrorJson(w, http.StatusUnprocessableEntity, "invalid_node", "source and target nodes are required")
		return
	}
	if req.Source == req.Target {
		ErrorJson(w, http.StatusConflict, "source_equals_target", "source and target nodes must differ")
		return
	}
	resources, err := normalizeCatalogSyncResources(req.Resources)
	if err != nil {
		ErrorJson(w, http.StatusUnprocessableEntity, "invalid_resources", err.Error())
		return
	}
	req.Resources = resources

	source, ok := service.SERVICE.Cluster.Get(req.Source)
	if !ok {
		ErrorJson(w, http.StatusNotFound, "node_not_found", "source node "+req.Source+" is not registered")
		return
	}
	target, ok := service.SERVICE.Cluster.Get(req.Target)
	if !ok {
		ErrorJson(w, http.StatusNotFound, "node_not_found", "target node "+req.Target+" is not registered")
		return
	}
	for _, gate := range []struct {
		node  schema.ClusterNode
		write bool
	}{{source, false}, {target, true}} {
		if err := catalogSyncNodeGate(gate.node, gate.write); err != nil {
			ErrorJson(w, err.status, err.code, err.message)
			return
		}
	}
	// Validate a caller-chosen target datastore before starting the task so a
	// typo fails fast instead of after the images are already being copied.
	if req.Datastore != "" {
		datastores, err := catalogSyncTargetDatastores(target)
		if err != nil {
			ErrorJson(w, http.StatusBadGateway, "node_error", catalogSyncErrorText(err))
			return
		}
		if !catalogSyncHasDatastore(datastores, req.Datastore) {
			ErrorJson(w, http.StatusUnprocessableEntity, "invalid_datastore",
				"datastore "+req.Datastore+" does not exist on "+target.Name)
			return
		}
	}

	user, _ := GetUser(r)
	created := task.CreatePrefix("ct-", "cluster.catalog.sync", user.Name)
	task.Update(created.Id, func(item *task.Task) {
		item.Target = source.Name + " -> " + target.Name
		item.Stage = "pending"
	})
	go runClusterCatalogSync(created.Id, source, target, req)
	w.WriteHeader(http.StatusAccepted)
	ResponseJson(w, clusterCatalogSyncResponse{
		TaskID: created.Id, Source: source.Name, Target: target.Name, State: task.StatePending,
	})
}

// catalogSyncRun accumulates the per-item results of one sync.
type catalogSyncRun struct {
	id         string
	source     schema.ClusterNode
	target     schema.ClusterNode
	req        clusterCatalogSyncRequest
	items      []string
	created    int
	skipped    int
	failed     int
	stage      string
	datastores []schema.DataStore
}

func (r *catalogSyncRun) result(format string, args ...interface{}) {
	line := fmt.Sprintf(format, args...)
	r.items = append(r.items, line)
	task.Update(r.id, func(item *task.Task) {
		item.Items = append([]string{}, r.items...)
		item.Stage = r.stage
	})
	libstar.Info("cluster.catalog.sync %s: %s", r.id, line)
}

func (r *catalogSyncRun) setStage(stage string) {
	r.stage = stage
	task.Update(r.id, func(item *task.Task) { item.Stage = stage })
}

func (r *catalogSyncRun) setProgress(percent int) {
	if percent < 0 {
		percent = 0
	}
	if percent > 99 {
		percent = 99
	}
	task.Update(r.id, func(item *task.Task) { item.Progress = percent })
}

func runClusterCatalogSync(id string, source, target schema.ClusterNode, req clusterCatalogSyncRequest) {
	run := &catalogSyncRun{id: id, source: source, target: target, req: req}
	task.Update(id, func(item *task.Task) {
		item.State = task.StateRunning
		item.StartedAt = time.Now().Format(time.RFC3339)
	})
	span := 100 / len(req.Resources)
	for index, resource := range req.Resources {
		run.setStage(resource)
		base := index * span
		next := base + span
		switch resource {
		case catalogSyncSecrets:
			run.syncSecrets(base, next)
		case catalogSyncImages:
			run.syncImages(base, next)
		case catalogSyncTemplates:
			run.syncTemplates(base, next)
		}
	}
	finished := time.Now().Format(time.RFC3339)
	if run.failed > 0 {
		task.Update(id, func(item *task.Task) {
			item.State = task.StateFailed
			item.ErrorCode = "partial_failure"
			item.Error = fmt.Sprintf("%d item(s) failed", run.failed)
			item.Items = append([]string{}, run.items...)
			item.Progress = 100
			item.Stage = "done"
			item.FinishedAt = finished
		})
		return
	}
	task.Update(id, func(item *task.Task) {
		item.State = task.StateDone
		item.Progress = 100
		item.Stage = "done"
		item.FinishedAt = finished
	})
}

func (r *catalogSyncRun) syncSecrets(base, next int) {
	sourceList := schema.ListSecret{}
	if err := nodeGetJSON(r.source, "/api/v1/secret", &sourceList); err != nil {
		r.failAll(catalogSyncSecrets, len(sourceList.Items), fmt.Errorf("list source secrets: %w", err))
		return
	}
	targetList := schema.ListSecret{}
	if err := nodeGetJSON(r.target, "/api/v1/secret", &targetList); err != nil {
		r.failAll(catalogSyncSecrets, len(sourceList.Items), fmt.Errorf("list target secrets: %w", err))
		return
	}
	existing := make(map[string]bool, len(targetList.Items))
	for _, item := range targetList.Items {
		existing[item.Name] = true
	}
	selected := filteredSecrets(sourceList.Items, r.req)
	for index, item := range selected {
		r.setProgress(base + (index*next-base)/maxInt(len(selected), 1))
		if existing[item.Name] {
			r.skipped++
			r.result("secret/%s: skipped (already exists)", item.Name)
			continue
		}
		if err := r.copySecret(item); err != nil {
			r.failed++
			r.result("secret/%s: failed: %s", item.Name, catalogSyncErrorText(err))
			continue
		}
		r.created++
		r.result("secret/%s: created", item.Name)
	}
}

func filteredSecrets(items []schema.Secret, req clusterCatalogSyncRequest) []schema.Secret {
	out := make([]schema.Secret, 0, len(items))
	for _, item := range items {
		if catalogSyncSelected(req.Names, catalogSyncSecrets, item.Name) {
			out = append(out, item)
		}
	}
	return out
}

func (r *catalogSyncRun) copySecret(secret schema.Secret) error {
	body := map[string]interface{}{
		"name": secret.Name,
		"type": secret.Type,
	}
	if secret.Type == "ssh_deploy_key" {
		export := struct {
			schema.Secret
			PrivateKey string `json:"privateKey"`
		}{}
		if err := nodeGetJSON(r.source, "/api/v1/secret/"+url.PathEscape(secret.Name)+"/private-key", &export); err != nil {
			return err
		}
		if strings.TrimSpace(export.PrivateKey) == "" {
			return errors.New("source node returned an empty private key")
		}
		body["publicKey"] = export.PublicKey
		body["privateKey"] = export.PrivateKey
	} else {
		body["publicKey"] = secret.PublicKey
	}
	return nodeRequestJSON(r.target, http.MethodPost, "/api/v1/secret/import", body, nil)
}

func (r *catalogSyncRun) syncImages(base, next int) {
	sourceList := schema.ListImage{}
	if err := nodeGetJSON(r.source, "/api/v1/image", &sourceList); err != nil {
		r.failAll(catalogSyncImages, 0, fmt.Errorf("list source images: %w", err))
		return
	}
	targetList := schema.ListImage{}
	if err := nodeGetJSON(r.target, "/api/v1/image", &targetList); err != nil {
		r.failAll(catalogSyncImages, len(sourceList.Items), fmt.Errorf("list target images: %w", err))
		return
	}
	existing := make(map[string]bool, len(targetList.Items))
	for _, item := range targetList.Items {
		existing[item.Name] = true
	}
	selected := make([]schema.Image, 0, len(sourceList.Items))
	for _, item := range sourceList.Items {
		if catalogSyncSelected(r.req.Names, catalogSyncImages, item.Name) {
			selected = append(selected, item)
		}
	}
	for index, item := range selected {
		r.setProgress(base + (index*next-base)/maxInt(len(selected), 1))
		if existing[item.Name] {
			r.skipped++
			r.result("image/%s: skipped (already exists)", item.Name)
			continue
		}
		if err := r.copyImage(item); err != nil {
			r.failed++
			r.result("image/%s: failed: %s", item.Name, catalogSyncErrorText(err))
			continue
		}
		r.created++
		r.result("image/%s: created", item.Name)
	}
}

func (r *catalogSyncRun) copyImage(image schema.Image) error {
	datastore, err := r.resolveTargetDatastore(image)
	if err != nil {
		return err
	}
	filename := filepath.Base(filepath.ToSlash(image.File))
	if filename == "." || filename == "/" || filename == "" {
		return fmt.Errorf("image %s has no usable file name", image.Name)
	}
	resp, err := catalogSyncOpenNodeStream(r.source, "/api/v1/node/images/"+url.PathEscape(image.Name)+"/data")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	query := url.Values{}
	query.Set("name", image.Name)
	query.Set("datastore", datastore)
	query.Set("file", filename)
	if image.OsFamily != "" {
		query.Set("osFamily", image.OsFamily)
	}
	if image.DefaultUser != "" {
		query.Set("defaultUser", image.DefaultUser)
	}
	if image.Sha256 != "" {
		query.Set("sha256", image.Sha256)
	}
	return catalogSyncUploadNode(r.target, "/api/v1/image/upload?"+query.Encode(), filename, resp.Body)
}

func (r *catalogSyncRun) resolveTargetDatastore(image schema.Image) (string, error) {
	datastores, err := r.targetDatastoreList()
	if err != nil {
		return "", err
	}
	if len(datastores) == 0 {
		return "", fmt.Errorf("target node has no datastore")
	}
	if r.req.Datastore != "" {
		for _, item := range datastores {
			if item.Name == r.req.Datastore {
				return item.Name, nil
			}
		}
		return "", fmt.Errorf("datastore %s does not exist on the target node", r.req.Datastore)
	}
	// Prefer the source datastore name so the record keeps referring to the same
	// pool once both nodes use the standard layout.
	for _, item := range datastores {
		if item.Name == image.Datastore {
			return item.Name, nil
		}
	}
	for _, item := range datastores {
		if catalogSyncDatastoreReady(item) {
			return item.Name, nil
		}
	}
	return datastores[0].Name, nil
}

func (r *catalogSyncRun) targetDatastoreList() ([]schema.DataStore, error) {
	if r.datastores != nil {
		return r.datastores, nil
	}
	list, err := catalogSyncTargetDatastores(r.target)
	if err != nil {
		return nil, err
	}
	r.datastores = list
	return list, nil
}

func (r *catalogSyncRun) syncTemplates(base, next int) {
	sourceList := schema.ListTemplate{}
	if err := nodeGetJSON(r.source, "/api/v1/template", &sourceList); err != nil {
		r.failAll(catalogSyncTemplates, 0, fmt.Errorf("list source templates: %w", err))
		return
	}
	targetList := schema.ListTemplate{}
	if err := nodeGetJSON(r.target, "/api/v1/template", &targetList); err != nil {
		r.failAll(catalogSyncTemplates, len(sourceList.Items), fmt.Errorf("list target templates: %w", err))
		return
	}
	existing := make(map[string]bool, len(targetList.Items))
	for _, item := range targetList.Items {
		existing[item.Name] = true
	}
	selected := make([]schema.Template, 0, len(sourceList.Items))
	for _, item := range sourceList.Items {
		if catalogSyncSelected(r.req.Names, catalogSyncTemplates, item.Name) {
			selected = append(selected, item)
		}
	}
	for index, item := range selected {
		r.setProgress(base + (index*next-base)/maxInt(len(selected), 1))
		if existing[item.Name] {
			r.skipped++
			r.result("template/%s: skipped (already exists)", item.Name)
			continue
		}
		if err := r.copyTemplate(item); err != nil {
			r.failed++
			r.result("template/%s: failed: %s", item.Name, catalogSyncErrorText(err))
			continue
		}
		r.created++
		r.result("template/%s: created", item.Name)
	}
}

func (r *catalogSyncRun) copyTemplate(template schema.Template) error {
	body := struct {
		Name        string             `json:"name"`
		Version     string             `json:"version"`
		Image       string             `json:"image"`
		OsFamily    string             `json:"osFamily"`
		DefaultUser string             `json:"defaultUser"`
		DefaultCpu  uint               `json:"defaultCpu"`
		DefaultMem  uint               `json:"defaultMem"`
		MinDisk     string             `json:"minDisk,omitempty"`
		Interfaces  []schema.Interface `json:"interfaces,omitempty"`
	}{
		Name: template.Name, Version: template.Version, Image: template.Image,
		OsFamily: template.OsFamily, DefaultUser: template.DefaultUser,
		DefaultCpu: template.DefaultCpu, DefaultMem: template.DefaultMem,
		MinDisk: template.MinDisk, Interfaces: template.Interfaces,
	}
	return nodeRequestJSON(r.target, http.MethodPost, "/api/v1/template", body, nil)
}

// failAll records one failure covering every selected item of a resource when
// its list could not be read.
func (r *catalogSyncRun) failAll(resource string, count int, err error) {
	if count < 1 {
		count = 1
	}
	r.failed += count
	for i := 0; i < count; i++ {
		r.result("%s: failed: %s", resource, catalogSyncErrorText(err))
	}
}

func catalogSyncErrorText(err error) string {
	if err == nil {
		return ""
	}
	probe := asProbeError(err)
	if probe.message != "" {
		if probe.code != "" && probe.code != "node_error" {
			return probe.code + ": " + probe.message
		}
		return probe.message
	}
	return err.Error()
}

func catalogSyncTargetDatastores(node schema.ClusterNode) ([]schema.DataStore, error) {
	list := schema.ListDataStore{}
	if err := nodeGetJSON(node, "/api/v1/node/datastores", &list); err != nil {
		return nil, err
	}
	items := make([]schema.DataStore, 0, len(list.Items))
	for _, item := range list.Items {
		if strings.TrimSpace(item.Name) != "" {
			items = append(items, item)
		}
	}
	return items, nil
}

func catalogSyncHasDatastore(items []schema.DataStore, name string) bool {
	for _, item := range items {
		if item.Name == name {
			return true
		}
	}
	return false
}

func catalogSyncDatastoreReady(item schema.DataStore) bool {
	switch strings.ToLower(strings.TrimSpace(item.State)) {
	case "", "active", "running", "online":
		return true
	default:
		return false
	}
}

// catalogSyncOpenNodeStream opens one node endpoint and returns the unread
// response so the manager can stream a large image body without buffering it.
func catalogSyncOpenNodeStream(node schema.ClusterNode, path string) (*http.Response, error) {
	client, err := clusterHTTPClientLongFor(node)
	if err != nil {
		return nil, &probeError{code: "node_unavailable", message: err.Error()}
	}
	target := strings.TrimRight(node.URL, "/") + path
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, target, nil)
	if err != nil {
		return nil, &probeError{code: "node_unavailable", message: err.Error()}
	}
	req.Header.Set("Authorization", nodeAuthorization(node))
	req.Header.Set("Accept", "application/octet-stream")
	resp, err := client.Do(req)
	if err != nil {
		return nil, classifyNetError(err)
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		defer resp.Body.Close()
		reply, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, catalogSyncHTTPError("source node", resp.StatusCode, string(reply))
	}
	return resp, nil
}

// catalogSyncUploadNode streams body to the target node as a multipart file.
// The long client is used because the response headers only arrive after the
// whole disk image has been received and registered.
func catalogSyncUploadNode(node schema.ClusterNode, path, filename string, body io.Reader) error {
	client, err := clusterHTTPClientLongFor(node)
	if err != nil {
		return &probeError{code: "node_unavailable", message: err.Error()}
	}
	reader, writer := io.Pipe()
	multipartWriter := multipart.NewWriter(writer)
	go func() {
		part, err := multipartWriter.CreateFormFile(imageUploadField, filename)
		if err == nil {
			_, err = io.Copy(part, body)
		}
		if err == nil {
			err = multipartWriter.Close()
		}
		if err != nil {
			_ = writer.CloseWithError(err)
			return
		}
		_ = writer.Close()
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	target := strings.TrimRight(node.URL, "/") + path
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, reader)
	if err != nil {
		_ = reader.CloseWithError(err)
		return &probeError{code: "node_unavailable", message: err.Error()}
	}
	req.Header.Set("Authorization", nodeAuthorization(node))
	req.Header.Set("Content-Type", multipartWriter.FormDataContentType())
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		_ = reader.CloseWithError(err)
		return classifyNetError(err)
	}
	defer resp.Body.Close()
	reply, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return catalogSyncHTTPError("target node", resp.StatusCode, string(reply))
	}
	return nil
}

func catalogSyncHTTPError(role string, status int, reply string) error {
	message := fmt.Sprintf("%s returned HTTP %d: %.300s", role, status, strings.TrimSpace(reply))
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden:
		return &probeError{status: status, code: "node_auth", message: message}
	case http.StatusNotFound:
		return &probeError{status: status, code: "capability_missing", message: message}
	case http.StatusConflict:
		return &probeError{status: status, code: "already_exists", message: message}
	default:
		return &probeError{status: status, code: "node_error", message: message}
	}
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
