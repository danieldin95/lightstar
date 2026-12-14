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

// Catalog copy replicates catalog resources (deploy keys, images and
// templates) from one managed node to another. The manager orchestrates the
// copy: the source node exports the bytes/key material through its automation
// API, the manager streams them to the target node, and every resource is
// created with the target node's own service token. Nothing is copied when a
// same-named resource already exists, so a copy is idempotent and safe to
// repeat.

const (
	catalogCopySecrets   = "secrets"
	catalogCopyImages    = "images"
	catalogCopyTemplates = "templates"
)

// catalogCopyOrder is the dependency order: images must exist before their
// templates can be created on the target node.
var catalogCopyOrder = []string{catalogCopySecrets, catalogCopyImages, catalogCopyTemplates}

type clusterCatalogCopyRequest struct {
	Source    string              `json:"source"`
	Target    string              `json:"target"`
	Resources []string            `json:"resources"`
	Names     map[string][]string `json:"names"`
	Datastore string              `json:"datastore"`
}

type clusterCatalogCopyResponse struct {
	TaskID string `json:"taskId"`
	Source string `json:"source"`
	Target string `json:"target"`
	State  string `json:"state"`
}

type catalogCopyGateError struct {
	status  int
	code    string
	message string
}

func (e *catalogCopyGateError) Error() string { return e.message }

func catalogCopyNodeGate(node schema.ClusterNode, write bool) *catalogCopyGateError {
	if node.Disabled {
		return &catalogCopyGateError{http.StatusConflict, "node_disabled", "node is disabled"}
	}
	if node.Status.Quarantined || node.Status.State == schema.NodeStateQuarantined {
		return &catalogCopyGateError{http.StatusConflict, "node_quarantined", "node is quarantined"}
	}
	if node.Status.State == schema.NodeStateUnreachable {
		return &catalogCopyGateError{http.StatusServiceUnavailable, "node_unavailable", "node is unreachable"}
	}
	if write && node.Status.Maintenance {
		return &catalogCopyGateError{http.StatusConflict, "node_maintenance",
			"node is in maintenance; catalog copy writes are refused"}
	}
	if node.AuthType == schema.NodeAuthLegacyBasic {
		return &catalogCopyGateError{http.StatusConflict, "node_read_only",
			"legacy_basic nodes do not support catalog copy; upgrade the node"}
	}
	return nil
}

// normalizeCatalogCopyResources validates the requested resource list and
// returns it in dependency order.
func normalizeCatalogCopyResources(resources []string) ([]string, error) {
	if len(resources) == 0 {
		return append([]string{}, catalogCopyOrder...), nil
	}
	seen := make(map[string]bool, len(resources))
	for _, resource := range resources {
		name := strings.ToLower(strings.TrimSpace(resource))
		switch name {
		case catalogCopySecrets, catalogCopyImages, catalogCopyTemplates:
			seen[name] = true
		case "":
			continue
		default:
			return nil, fmt.Errorf("unknown catalog resource %q (want secrets, images or templates)", resource)
		}
	}
	out := make([]string, 0, len(seen))
	for _, name := range catalogCopyOrder {
		if seen[name] {
			out = append(out, name)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("at least one resource is required")
	}
	return out, nil
}

func catalogCopySelected(selection map[string][]string, resource, name string) bool {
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

// CatalogCopy starts a manager-side copy of deploy keys, images and templates
// from one node's catalog to another. The copy runs as a cluster task; the
// response carries its id for polling.
func (Cluster) CatalogCopy(w http.ResponseWriter, r *http.Request) {
	if !clusterAccessAllowed(w, r) {
		return
	}
	req := clusterCatalogCopyRequest{}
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
	resources, err := normalizeCatalogCopyResources(req.Resources)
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
		if err := catalogCopyNodeGate(gate.node, gate.write); err != nil {
			ErrorJson(w, err.status, err.code, err.message)
			return
		}
	}
	// Validate a caller-chosen target datastore before starting the task so a
	// typo fails fast instead of after the images are already being copied.
	if req.Datastore != "" {
		datastores, err := catalogCopyTargetDatastores(target)
		if err != nil {
			ErrorJson(w, http.StatusBadGateway, "node_error", catalogCopyErrorText(err))
			return
		}
		if !catalogCopyHasDatastore(datastores, req.Datastore) {
			ErrorJson(w, http.StatusUnprocessableEntity, "invalid_datastore",
				"datastore "+req.Datastore+" does not exist on "+target.Name)
			return
		}
	}

	user, _ := GetUser(r)
	created := task.CreatePrefix("ct-", "cluster.catalog.copy", user.Name)
	task.Update(created.Id, func(item *task.Task) {
		item.Target = source.Name + " -> " + target.Name
		item.Stage = "pending"
	})
	go runClusterCatalogCopy(created.Id, source, target, req)
	w.WriteHeader(http.StatusAccepted)
	ResponseJson(w, clusterCatalogCopyResponse{
		TaskID: created.Id, Source: source.Name, Target: target.Name, State: task.StatePending,
	})
}

// catalogCopyRun accumulates the per-item results of one copy.
type catalogCopyRun struct {
	id         string
	source     schema.ClusterNode
	target     schema.ClusterNode
	req        clusterCatalogCopyRequest
	items      []string
	created    int
	skipped    int
	failed     int
	stage      string
	datastores []schema.DataStore
}

func (r *catalogCopyRun) result(format string, args ...interface{}) {
	line := fmt.Sprintf(format, args...)
	r.items = append(r.items, line)
	task.Update(r.id, func(item *task.Task) {
		item.Items = append([]string{}, r.items...)
		item.Stage = r.stage
	})
	libstar.Info("cluster.catalog.copy %s: %s", r.id, line)
}

func (r *catalogCopyRun) setStage(stage string) {
	r.stage = stage
	task.Update(r.id, func(item *task.Task) { item.Stage = stage })
}

func (r *catalogCopyRun) setProgress(percent int) {
	if percent < 0 {
		percent = 0
	}
	if percent > 99 {
		percent = 99
	}
	task.Update(r.id, func(item *task.Task) { item.Progress = percent })
}

func runClusterCatalogCopy(id string, source, target schema.ClusterNode, req clusterCatalogCopyRequest) {
	run := &catalogCopyRun{id: id, source: source, target: target, req: req}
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
		case catalogCopySecrets:
			run.copySecrets(base, next)
		case catalogCopyImages:
			run.copyImages(base, next)
		case catalogCopyTemplates:
			run.copyTemplates(base, next)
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

func (r *catalogCopyRun) copySecrets(base, next int) {
	sourceList := schema.ListSecret{}
	if err := nodeGetJSON(r.source, "/api/v1/secret", &sourceList); err != nil {
		r.failAll(catalogCopySecrets, len(sourceList.Items), fmt.Errorf("list source secrets: %w", err))
		return
	}
	targetList := schema.ListSecret{}
	if err := nodeGetJSON(r.target, "/api/v1/secret", &targetList); err != nil {
		r.failAll(catalogCopySecrets, len(sourceList.Items), fmt.Errorf("list target secrets: %w", err))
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
			r.result("secret/%s: failed: %s", item.Name, catalogCopyErrorText(err))
			continue
		}
		r.created++
		r.result("secret/%s: created", item.Name)
	}
}

func filteredSecrets(items []schema.Secret, req clusterCatalogCopyRequest) []schema.Secret {
	out := make([]schema.Secret, 0, len(items))
	for _, item := range items {
		if catalogCopySelected(req.Names, catalogCopySecrets, item.Name) {
			out = append(out, item)
		}
	}
	return out
}

func (r *catalogCopyRun) copySecret(secret schema.Secret) error {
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

func (r *catalogCopyRun) copyImages(base, next int) {
	sourceList := schema.ListImage{}
	if err := nodeGetJSON(r.source, "/api/v1/image", &sourceList); err != nil {
		r.failAll(catalogCopyImages, 0, fmt.Errorf("list source images: %w", err))
		return
	}
	targetList := schema.ListImage{}
	if err := nodeGetJSON(r.target, "/api/v1/image", &targetList); err != nil {
		r.failAll(catalogCopyImages, len(sourceList.Items), fmt.Errorf("list target images: %w", err))
		return
	}
	existing := make(map[string]bool, len(targetList.Items))
	for _, item := range targetList.Items {
		existing[item.Name] = true
	}
	selected := make([]schema.Image, 0, len(sourceList.Items))
	for _, item := range sourceList.Items {
		if catalogCopySelected(r.req.Names, catalogCopyImages, item.Name) {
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
			r.result("image/%s: failed: %s", item.Name, catalogCopyErrorText(err))
			continue
		}
		r.created++
		r.result("image/%s: created", item.Name)
	}
}

func (r *catalogCopyRun) copyImage(image schema.Image) error {
	datastore, err := r.resolveTargetDatastore(image)
	if err != nil {
		return err
	}
	filename := filepath.Base(filepath.ToSlash(image.File))
	if filename == "." || filename == "/" || filename == "" {
		return fmt.Errorf("image %s has no usable file name", image.Name)
	}
	resp, err := catalogCopyOpenNodeStream(r.source, "/api/v1/node/images/"+url.PathEscape(image.Name)+"/data")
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
	return catalogCopyUploadNode(r.target, "/api/v1/image/upload?"+query.Encode(), filename, resp.Body)
}

func (r *catalogCopyRun) resolveTargetDatastore(image schema.Image) (string, error) {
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
		if catalogCopyDatastoreReady(item) {
			return item.Name, nil
		}
	}
	return datastores[0].Name, nil
}

func (r *catalogCopyRun) targetDatastoreList() ([]schema.DataStore, error) {
	if r.datastores != nil {
		return r.datastores, nil
	}
	list, err := catalogCopyTargetDatastores(r.target)
	if err != nil {
		return nil, err
	}
	r.datastores = list
	return list, nil
}

func (r *catalogCopyRun) copyTemplates(base, next int) {
	sourceList := schema.ListTemplate{}
	if err := nodeGetJSON(r.source, "/api/v1/template", &sourceList); err != nil {
		r.failAll(catalogCopyTemplates, 0, fmt.Errorf("list source templates: %w", err))
		return
	}
	targetList := schema.ListTemplate{}
	if err := nodeGetJSON(r.target, "/api/v1/template", &targetList); err != nil {
		r.failAll(catalogCopyTemplates, len(sourceList.Items), fmt.Errorf("list target templates: %w", err))
		return
	}
	existing := make(map[string]bool, len(targetList.Items))
	for _, item := range targetList.Items {
		existing[item.Name] = true
	}
	selected := make([]schema.Template, 0, len(sourceList.Items))
	for _, item := range sourceList.Items {
		if catalogCopySelected(r.req.Names, catalogCopyTemplates, item.Name) {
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
			r.result("template/%s: failed: %s", item.Name, catalogCopyErrorText(err))
			continue
		}
		r.created++
		r.result("template/%s: created", item.Name)
	}
}

func (r *catalogCopyRun) copyTemplate(template schema.Template) error {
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
func (r *catalogCopyRun) failAll(resource string, count int, err error) {
	if count < 1 {
		count = 1
	}
	r.failed += count
	for i := 0; i < count; i++ {
		r.result("%s: failed: %s", resource, catalogCopyErrorText(err))
	}
}

func catalogCopyErrorText(err error) string {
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

func catalogCopyTargetDatastores(node schema.ClusterNode) ([]schema.DataStore, error) {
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

func catalogCopyHasDatastore(items []schema.DataStore, name string) bool {
	for _, item := range items {
		if item.Name == name {
			return true
		}
	}
	return false
}

func catalogCopyDatastoreReady(item schema.DataStore) bool {
	switch strings.ToLower(strings.TrimSpace(item.State)) {
	case "", "active", "running", "online":
		return true
	default:
		return false
	}
}

// catalogCopyOpenNodeStream opens one node endpoint and returns the unread
// response so the manager can stream a large image body without buffering it.
func catalogCopyOpenNodeStream(node schema.ClusterNode, path string) (*http.Response, error) {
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
		return nil, catalogCopyHTTPError("source node", resp.StatusCode, string(reply))
	}
	return resp, nil
}

// catalogCopyUploadNode streams body to the target node as a multipart file.
// The long client is used because the response headers only arrive after the
// whole disk image has been received and registered.
func catalogCopyUploadNode(node schema.ClusterNode, path, filename string, body io.Reader) error {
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
		return catalogCopyHTTPError("target node", resp.StatusCode, string(reply))
	}
	return nil
}

func catalogCopyHTTPError(role string, status int, reply string) error {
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
