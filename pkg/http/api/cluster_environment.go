package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
	"github.com/danieldin95/lightstar/pkg/task"
)

// Phase A cluster environments are manager-owned records with one member. The
// node remains the source of truth for the guest; the manager stores the
// cluster metadata, the ct- task and the member placement.
const clusterEnvironmentCreateTimeout = 15 * time.Minute

func clusterEnvironmentStore() *service.ClusterEnvironments {
	if service.SERVICE.ClusterEnvs == nil {
		service.SERVICE.ClusterEnvs = &service.ClusterEnvironments{
			Items: make(map[string]*schema.ClusterEnvironmentRecord),
		}
	}
	return service.SERVICE.ClusterEnvs
}

// CreateClusterEnvironment creates one managed environment asynchronously. The
// node-side worker runs the git preflight and guest creation; the manager only
// owns placement, the cluster record and the ct- task.
func (Cluster) CreateClusterEnvironment(w http.ResponseWriter, r *http.Request) {
	if !clusterAccessAllowed(w, r) {
		return
	}
	user, _ := GetUser(r)
	req := schema.ClusterEnvironmentCreate{}
	if err := GetData(r, &req); err != nil {
		ErrorJson(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	Cluster{}.createClusterEnvironment(w, r, user, req)
}

func (Cluster) createClusterEnvironment(w http.ResponseWriter, r *http.Request, user schema.User,
	req schema.ClusterEnvironmentCreate) {
	record, status, code, err := prepareClusterEnvironment(req, user)
	if err != nil {
		ErrorJson(w, status, code, err.Error())
		return
	}
	created := task.CreatePrefix("ct-", "cluster.environment.create", user.Name)
	task.Update(created.Id, func(item *task.Task) { item.Target = record.Name })
	record.TaskID = created.Id
	if err := clusterEnvironmentStore().Add(record); err != nil {
		if errors.Is(err, os.ErrExist) {
			ErrorJson(w, http.StatusConflict, "already_exists",
				"cluster environment "+record.Name+" already exists")
			return
		}
		ErrorJson(w, http.StatusInternalServerError, "environment_store", err.Error())
		return
	}
	go runClusterEnvironmentCreate(created.Id, record.Name, user.Name)
	w.WriteHeader(http.StatusAccepted)
	ResponseJson(w, map[string]interface{}{
		"taskId": created.Id,
		"name":   record.Name,
		"state":  task.StatePending,
	})
}

// prepareClusterEnvironment validates Phase A's single-member form and picks a
// node when the caller did not pin one.
func prepareClusterEnvironment(req schema.ClusterEnvironmentCreate, user schema.User) (schema.ClusterEnvironmentRecord, int, string, error) {
	req.Name = strings.TrimSpace(req.Name)
	if !service.ValidCatalogName(req.Name) {
		return schema.ClusterEnvironmentRecord{}, http.StatusBadRequest, "invalid_name",
			fmt.Errorf("a valid environment name is required")
	}
	if _, exists := clusterEnvironmentStore().Get(req.Name); exists {
		return schema.ClusterEnvironmentRecord{}, http.StatusConflict, "already_exists",
			fmt.Errorf("cluster environment %s already exists", req.Name)
	}
	if len(req.Members) > 1 {
		return schema.ClusterEnvironmentRecord{}, http.StatusUnprocessableEntity, "unsupported_topology",
			fmt.Errorf("Phase A supports exactly one environment member")
	}
	member := schema.ClusterEnvironmentMember{}
	if len(req.Members) == 1 {
		member = req.Members[0]
	}
	if member.Node != "" {
		req.Node = member.Node
	}
	if member.Template != "" {
		req.Template = member.Template
	}
	if member.Image != "" {
		req.Image = member.Image
	}
	if member.Clone != "" {
		req.Clone = member.Clone
	}
	req.Template = strings.TrimSpace(req.Template)
	req.Image = strings.TrimSpace(req.Image)
	req.Clone = strings.TrimSpace(req.Clone)
	if req.Clone == "" {
		req.Clone = "linked"
	}
	if req.Clone != "linked" && req.Clone != "full" {
		return schema.ClusterEnvironmentRecord{}, http.StatusUnprocessableEntity, "invalid_clone",
			fmt.Errorf("clone must be linked or full")
	}
	if req.Template == "" && req.Image == "" {
		return schema.ClusterEnvironmentRecord{}, http.StatusUnprocessableEntity, "invalid_template",
			fmt.Errorf("template is required")
	}
	if strings.TrimSpace(req.Project.Url) == "" {
		return schema.ClusterEnvironmentRecord{}, http.StatusUnprocessableEntity, "invalid_project",
			fmt.Errorf("project.url is required")
	}
	expiresAt, err := schema.ResolveExpiry(time.Now(), req.TTL, req.ExpiresAt)
	if err != nil {
		return schema.ClusterEnvironmentRecord{}, http.StatusUnprocessableEntity, "invalid_ttl", err
	}
	nodeName := strings.TrimSpace(req.Node)
	if nodeName == "" {
		name, status, code, err := pickClusterEnvironmentNode(req.Template, req.Image)
		if err != nil {
			return schema.ClusterEnvironmentRecord{}, status, code, err
		}
		nodeName = name
	} else {
		node, ok := service.SERVICE.Cluster.Get(nodeName)
		if !ok {
			return schema.ClusterEnvironmentRecord{}, http.StatusNotFound, "node_not_found",
				fmt.Errorf("node %q not found", nodeName)
		}
		if node.Disabled || node.Status.Quarantined || node.Status.Maintenance ||
			node.Status.State == schema.NodeStateQuarantined ||
			node.Status.State == schema.NodeStateMaintenance ||
			node.Status.State == schema.NodeStateUnreachable {
			return schema.ClusterEnvironmentRecord{}, http.StatusConflict, "node_not_placeable",
				fmt.Errorf("node %q is disabled, quarantined, in maintenance or unreachable", nodeName)
		}
		if node.AuthType == schema.NodeAuthLegacyBasic || node.Status.State == schema.NodeStateLegacy {
			return schema.ClusterEnvironmentRecord{}, http.StatusConflict, "node_not_placeable",
				fmt.Errorf("node %q is legacy and cannot host automation environments", nodeName)
		}
	}
	spec := schema.Environment{
		Name:      req.Name,
		Owner:     user.Name,
		Template:  req.Template,
		Image:     req.Image,
		Clone:     req.Clone,
		Project:   req.Project,
		SSHKeys:   append([]string(nil), req.SSHKeys...),
		Resources: req.Resources,
	}
	member.Name = req.Name
	member.Node = nodeName
	member.Template = req.Template
	member.Image = req.Image
	member.Clone = req.Clone
	member.Owner = user.Name
	member.State = "creating"
	now := time.Now().Format(time.RFC3339)
	return schema.ClusterEnvironmentRecord{
		Name:      req.Name,
		Owner:     user.Name,
		State:     "creating",
		Spec:      spec,
		Members:   []schema.ClusterEnvironmentMember{member},
		CreatedAt: now,
		UpdatedAt: now,
		ExpiresAt: expiresAt,
	}, 0, "", nil
}

// pickClusterEnvironmentNode implements Phase A's "simple placement": prefer a
// ready node whose catalog reports the template/image, otherwise the first
// ready node (the node will report a precise invalid_template error if the
// catalog use is not visible). Full admission/placement is P2.
func pickClusterEnvironmentNode(template, image string) (string, int, string, error) {
	nodes := service.SERVICE.Cluster.List()
	candidates := make([]schema.ClusterNode, 0, len(nodes))
	for _, node := range nodes {
		if node.Disabled || node.Status.Quarantined || node.Status.Maintenance ||
			node.Status.State == schema.NodeStateQuarantined ||
			node.Status.State == schema.NodeStateMaintenance ||
			node.AuthType == schema.NodeAuthLegacyBasic ||
			node.Status.State == schema.NodeStateLegacy ||
			node.Status.State == schema.NodeStateUnreachable {
			continue
		}
		candidates = append(candidates, node)
	}
	for _, node := range candidates {
		if clusterNodeHasCatalog(node, template, image) {
			return node.Name, 0, "", nil
		}
	}
	if len(candidates) > 0 {
		return candidates[0].Name, 0, "", nil
	}
	return "", http.StatusUnprocessableEntity, "unsatisfiable_constraints",
		fmt.Errorf("no ready node can host the environment")
}

func clusterNodeHasCatalog(node schema.ClusterNode, template, image string) bool {
	facts := schema.NodeFacts{}
	ctx, cancel := context.WithTimeout(context.Background(), clusterReadTimeout)
	defer cancel()
	if err := nodeRequestJSONContext(ctx, node, http.MethodGet,
		"/api/v1/node/facts?include=catalog", nil, &facts, clusterReadTimeout); err != nil {
		return false
	}
	if facts.Catalog == nil {
		return false
	}
	if template != "" && !containsString(facts.Catalog.Templates, template) {
		return false
	}
	if image != "" && !containsString(facts.Catalog.Images, image) {
		return false
	}
	return true
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func runClusterEnvironmentCreate(taskID, name, owner string) {
	defer func() {
		if recovered := recover(); recovered != nil {
			task.Update(taskID, func(item *task.Task) {
				item.State, item.Stage, item.ErrorCode = task.StateFailed, "create", "create_failed"
				item.Error = fmt.Sprintf("environment creation interrupted: %v", recovered)
			})
			_ = clusterEnvironmentStore().Update(name, func(record *schema.ClusterEnvironmentRecord) {
				record.State, record.Error = "failed", "environment creation interrupted"
			})
		}
	}()
	task.Update(taskID, func(item *task.Task) {
		item.State, item.Stage, item.StartedAt = task.StateRunning, "create", time.Now().Format(time.RFC3339)
	})
	record, ok := clusterEnvironmentStore().Get(name)
	if !ok || len(record.Members) == 0 {
		task.Update(taskID, func(item *task.Task) {
			item.State, item.ErrorCode, item.Error = task.StateFailed, "environment_store", "cluster environment record is missing"
		})
		return
	}
	node, ok := service.SERVICE.Cluster.Get(record.Members[0].Node)
	if !ok {
		_ = clusterEnvironmentStore().Update(name, func(record *schema.ClusterEnvironmentRecord) {
			record.State, record.Error = "failed", "node not found"
		})
		task.Update(taskID, func(item *task.Task) {
			item.State, item.ErrorCode, item.Error = task.StateFailed, "node_not_found", "node not found"
		})
		return
	}
	body := record.Spec
	body.Owner = owner
	var result struct {
		Environment schema.Environment `json:"environment"`
	}
	ctx, cancel := context.WithTimeout(context.Background(), clusterEnvironmentCreateTimeout)
	defer cancel()
	err := nodeRequestJSONLongContext(ctx, node, http.MethodPost,
		"/api/v1/node/automation/environments", body, &result, clusterEnvironmentCreateTimeout)
	if err != nil {
		code, message, _ := probeFailure(err)
		_ = clusterEnvironmentStore().Update(name, func(record *schema.ClusterEnvironmentRecord) {
			record.State, record.Error = "failed", message
			for index := range record.Members {
				record.Members[index].State = "failed"
				record.Members[index].Error = message
			}
		})
		task.Update(taskID, func(item *task.Task) {
			item.State, item.Stage, item.ErrorCode, item.Error = task.StateFailed, "create", code, message
			item.FinishedAt = time.Now().Format(time.RFC3339)
		})
		return
	}
	created := result.Environment
	if created.Name == "" {
		created = record.Spec
	}
	_ = clusterEnvironmentStore().Update(name, func(record *schema.ClusterEnvironmentRecord) {
		record.State = "ready"
		record.Error = ""
		record.Spec = created
		for index := range record.Members {
			record.Members[index].Instance = created.Instance
			record.Members[index].InstanceName = created.InstanceName
			record.Members[index].State = "ready"
			record.Members[index].Error = ""
		}
	})
	task.Update(taskID, func(item *task.Task) {
		item.State, item.Stage, item.Progress = task.StateDone, "done", 100
		item.Items = []string{created.InstanceName}
		item.FinishedAt = time.Now().Format(time.RFC3339)
	})
}

// ClusterEnvironment returns one managed environment record.
func (Cluster) ClusterEnvironment(w http.ResponseWriter, r *http.Request) {
	if !clusterAccessAllowed(w, r) {
		return
	}
	name, _ := GetArg(r, "name")
	record, ok := clusterEnvironmentStore().Get(name)
	if !ok {
		ErrorJson(w, http.StatusNotFound, "not_found", "cluster environment not found")
		return
	}
	if user, ok := GetUser(r); ok && user.Token == "" && !IsAdmin(user) && record.Owner != user.Name {
		ErrorJson(w, http.StatusNotFound, "not_found", "cluster environment not found")
		return
	}
	ResponseJson(w, managedClusterEnvironmentItem(record))
}

// errEnvironmentBusy and errEnvironmentNodeMissing let the delete handler map
// the shared removal onto stable error codes.
var (
	errEnvironmentBusy        = errors.New("environment operation is still running")
	errEnvironmentNodeMissing = errors.New("member node is not registered; re-register it or clean the guest manually")
)

// deleteClusterEnvironmentRecord removes the node-local member and the manager
// record. It is shared by the HTTP handler and the janitor, so an expired
// environment is reclaimed exactly like a manual delete.
func deleteClusterEnvironmentRecord(record schema.ClusterEnvironmentRecord) error {
	if record.State == "creating" || record.State == "deleting" {
		return errEnvironmentBusy
	}
	if len(record.Members) > 0 {
		node, found := service.SERVICE.Cluster.Get(record.Members[0].Node)
		if !found {
			return errEnvironmentNodeMissing
		}
		var ignored interface{}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		err := nodeRequestJSONLongContext(ctx, node, http.MethodDelete,
			"/api/v1/node/automation/environments/"+record.Name, nil, &ignored, 5*time.Minute)
		if err != nil {
			if probe := asProbeError(err); probe.status != http.StatusNotFound {
				return err
			}
		}
	}
	_, err := clusterEnvironmentStore().Del(record.Name)
	return err
}

// DeleteClusterEnvironment removes the node-local member and the manager
// record. A record that is still creating is rejected instead of racing the
// create goroutine.
func (Cluster) DeleteClusterEnvironment(w http.ResponseWriter, r *http.Request) {
	if !clusterAccessAllowed(w, r) {
		return
	}
	name, _ := GetArg(r, "name")
	record, ok := clusterEnvironmentStore().Get(name)
	if !ok {
		ErrorJson(w, http.StatusNotFound, "not_found", "cluster environment not found")
		return
	}
	switch err := deleteClusterEnvironmentRecord(record); {
	case err == nil:
	case errors.Is(err, errEnvironmentBusy):
		ErrorJson(w, http.StatusConflict, "environment_busy", err.Error())
		return
	case errors.Is(err, errEnvironmentNodeMissing):
		ErrorJson(w, http.StatusConflict, "node_not_found", err.Error())
		return
	default:
		writeClusterOpError(w, err)
		return
	}
	ResponseMsg(w, 0, "success")
}

// CloneClusterEnvironment creates a copy of a managed environment on its
// original node.
func (Cluster) CloneClusterEnvironment(w http.ResponseWriter, r *http.Request) {
	if !clusterAccessAllowed(w, r) {
		return
	}
	user, _ := GetUser(r)
	name, _ := GetArg(r, "name")
	source, ok := clusterEnvironmentStore().Get(name)
	if !ok {
		ErrorJson(w, http.StatusNotFound, "not_found", "cluster environment not found")
		return
	}
	body := struct {
		Name string `json:"name"`
	}{}
	if err := GetData(r, &body); err != nil {
		ErrorJson(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	req := schema.ClusterEnvironmentCreate{
		Name:      body.Name,
		Node:      "",
		Template:  source.Spec.Template,
		Image:     source.Spec.Image,
		Clone:     source.Spec.Clone,
		Project:   source.Spec.Project,
		SSHKeys:   append([]string(nil), source.Spec.SSHKeys...),
		Resources: source.Spec.Resources,
	}
	if len(source.Members) > 0 {
		req.Node = source.Members[0].Node
	}
	if strings.TrimSpace(req.Template) != "" {
		// Node records carry the image resolved from their template. The node
		// create validation rejects template+image, so clone only the template.
		req.Image = ""
	}
	Cluster{}.createClusterEnvironment(w, r, user, req)
}

// ClusterTasks lists ct- tasks only; node tasks use a different prefix and
// live on the nodes.
func (Cluster) ClusterTasks(w http.ResponseWriter, r *http.Request) {
	if !clusterAccessAllowed(w, r) {
		return
	}
	user, _ := GetUser(r)
	items := make([]task.Task, 0, 16)
	for _, item := range task.List("") {
		if !strings.HasPrefix(item.Id, "ct-") {
			continue
		}
		if !IsAdmin(user) && item.User != user.Name {
			continue
		}
		items = append(items, item)
	}
	ResponseJson(w, struct {
		Items []task.Task `json:"items"`
		Total int         `json:"total"`
	}{Items: items, Total: len(items)})
}

// ClusterTask returns one ct- task.
func (Cluster) ClusterTask(w http.ResponseWriter, r *http.Request) {
	if !clusterAccessAllowed(w, r) {
		return
	}
	id, _ := GetArg(r, "id")
	if !strings.HasPrefix(id, "ct-") {
		ErrorJson(w, http.StatusNotFound, "not_found", "cluster task not found")
		return
	}
	item, found := task.Get(id)
	if !found {
		ErrorJson(w, http.StatusNotFound, "not_found", "cluster task not found")
		return
	}
	user, _ := GetUser(r)
	if !IsAdmin(user) && item.User != user.Name {
		ErrorJson(w, http.StatusForbidden, "forbidden", "task belongs to another user")
		return
	}
	ResponseJson(w, item)
}

// DeleteClusterTask removes a finished manager task (ct-*) from the task
// registry. Running tasks are refused; removing the record never cancels the
// underlying operation and leaves its resources untouched.
func (Cluster) DeleteClusterTask(w http.ResponseWriter, r *http.Request) {
	if !clusterAccessAllowed(w, r) {
		return
	}
	id, _ := GetArg(r, "id")
	if !strings.HasPrefix(id, "ct-") {
		ErrorJson(w, http.StatusNotFound, "not_found", "cluster task not found")
		return
	}
	item, found := task.Get(id)
	if !found {
		ErrorJson(w, http.StatusNotFound, "not_found", "cluster task not found")
		return
	}
	user, _ := GetUser(r)
	if !IsAdmin(user) && item.User != user.Name {
		ErrorJson(w, http.StatusForbidden, "forbidden", "task belongs to another user")
		return
	}
	if err := task.Delete(id); err != nil {
		switch {
		case errors.Is(err, task.ErrNotFound):
			ErrorJson(w, http.StatusNotFound, "not_found", "cluster task not found")
		case errors.Is(err, task.ErrActive):
			ErrorJson(w, http.StatusConflict, "task_active", "only finished tasks can be deleted")
		default:
			ErrorJson(w, http.StatusInternalServerError, "task_store", "failed to persist task deletion")
		}
		return
	}
	ResponseJson(w, map[string]string{"message": "deleted"})
}

// managedClusterEnvironmentItem maps a manager record to the aggregated list
// shape used by the Environments page.
func managedClusterEnvironmentItem(record schema.ClusterEnvironmentRecord) schema.ClusterEnvironment {
	env := record.Spec
	env.Name = record.Name
	env.Owner = record.Owner
	if env.CreatedAt == "" {
		env.CreatedAt = record.CreatedAt
	}
	env.ExpiresAt = record.ExpiresAt
	node := ""
	if len(record.Members) > 0 {
		node = record.Members[0].Node
		env.Instance = record.Members[0].Instance
		env.InstanceName = record.Members[0].InstanceName
	}
	return schema.ClusterEnvironment{
		Node:        node,
		Environment: env,
		Managed:     true,
		State:       record.State,
		TaskID:      record.TaskID,
		Error:       record.Error,
		Members:     record.Members,
	}
}

// mergeManagedClusterEnvironments appends manager-owned environments and hides
// the node-local copy of the same environment from the aggregated list.
func mergeManagedClusterEnvironments(items []schema.ClusterEnvironment) []schema.ClusterEnvironment {
	records := clusterEnvironmentStore().List("")
	if len(records) == 0 {
		return items
	}
	managed := make(map[string]bool, len(records))
	for _, record := range records {
		managed[record.Name] = true
	}
	out := make([]schema.ClusterEnvironment, 0, len(items)+len(records))
	for _, item := range items {
		if managed[item.Name] {
			continue
		}
		out = append(out, item)
	}
	for _, record := range records {
		out = append(out, managedClusterEnvironmentItem(record))
	}
	return out
}
