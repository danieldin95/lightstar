package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/danieldin95/lightstar/pkg/libstar"
	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
	"github.com/danieldin95/lightstar/pkg/task"
)

// Cluster environments are manager-owned records. The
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
	user, ok := authorizeClusterOwnerWrite(w, r, service.ScopeEnvRW)
	if !ok {
		return
	}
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
		if record.SharedNetwork != "" {
			_ = releaseClusterEnvironmentIPs(record)
		}
		task.Update(created.Id, func(item *task.Task) {
			item.State, item.Error = task.StateFailed, err.Error()
		})
		_ = task.Delete(created.Id)
		if errors.Is(err, service.ErrVNIConflict) || errors.Is(err, service.ErrVNIExhausted) {
			code := "vni_conflict"
			if errors.Is(err, service.ErrVNIExhausted) {
				code = "vni_exhausted"
			}
			ErrorJson(w, http.StatusConflict, code, err.Error())
			return
		}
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

// clusterMemberEnvironmentName maps a logical member to the single-VM
// environment name on the node. A legacy single member named after its
// environment keeps the environment name; all other members are suffixed.
func clusterMemberEnvironmentName(environment, member string) string {
	environment = strings.TrimSpace(environment)
	member = strings.TrimSpace(member)
	if member == "" || member == environment {
		return environment
	}
	return environment + "-" + member
}

// validateClusterEnvironmentNode enforces that a node can host automation
// environments. The manager keeps the catalog checks best-effort because the
// node reports the precise missing-template/image error.
func validateClusterEnvironmentNode(name string) (schema.ClusterNode, int, string, error) {
	node, ok := service.SERVICE.Cluster.Get(name)
	if !ok {
		return schema.ClusterNode{}, http.StatusNotFound, "node_not_found",
			fmt.Errorf("node %q not found", name)
	}
	if node.Disabled || node.Status.Drain || node.Status.State == schema.NodeStateDraining || node.Status.Quarantined || node.Status.Maintenance ||
		node.Status.State == schema.NodeStateQuarantined ||
		node.Status.State == schema.NodeStateMaintenance ||
		node.Status.State == schema.NodeStateUnreachable {
		return schema.ClusterNode{}, http.StatusConflict, "node_not_placeable",
			fmt.Errorf("node %q is disabled, draining, quarantined, in maintenance or unreachable", name)
	}
	if node.AuthType == schema.NodeAuthLegacyBasic || node.Status.State == schema.NodeStateLegacy {
		return schema.ClusterNode{}, http.StatusConflict, "node_not_placeable",
			fmt.Errorf("node %q is legacy and cannot host automation environments", name)
	}
	return node, 0, "", nil
}

func clusterCatalogOwner(kind, node, name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return ""
	}
	if node == schema.LocalNodeName {
		switch kind {
		case clusterResourceTemplate:
			if service.SERVICE.Templates != nil {
				if item, ok := service.SERVICE.Templates.Get(name); ok {
					return item.Owner
				}
			}
		case clusterResourceImage:
			if service.SERVICE.Images != nil {
				if item, ok := service.SERVICE.Images.Get(name); ok {
					return item.Owner
				}
			}
		case clusterResourceSecret:
			if service.SERVICE.Secrets != nil {
				if item, ok := service.SERVICE.Secrets.Get(name); ok {
					return item.Owner
				}
			}
		}
	}
	return clusterResourceOwner(kind, node, name, "")
}

func clusterCatalogAllowed(user schema.User, kind, node, name string) bool {
	owner := normalizeResourceOwner(clusterCatalogOwner(kind, node, name))
	public := clusterResourcePublic(kind, node, name, false)
	return clusterResourceVisibleWithPublic(user, owner, public)
}

// prepareClusterEnvironment validates the single or multi-member form. Every
// member is a single-VM node environment. Without an explicit shared network
// the original single-node placement rules still apply.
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
	topTemplate := strings.TrimSpace(req.Template)
	topImage := strings.TrimSpace(req.Image)
	topClone := strings.TrimSpace(req.Clone)
	if topClone == "" {
		topClone = "linked"
	}
	if topClone != "linked" && topClone != "full" {
		return schema.ClusterEnvironmentRecord{}, http.StatusUnprocessableEntity, "invalid_clone",
			fmt.Errorf("clone must be linked or full")
	}
	if strings.TrimSpace(req.Project.Url) == "" {
		return schema.ClusterEnvironmentRecord{}, http.StatusUnprocessableEntity, "invalid_project",
			fmt.Errorf("project.url is required")
	}
	expiresAt, err := schema.ResolveExpiry(time.Now(), req.TTL, req.ExpiresAt)
	if err != nil {
		return schema.ClusterEnvironmentRecord{}, http.StatusUnprocessableEntity, "invalid_ttl", err
	}

	members := append([]schema.ClusterEnvironmentMember(nil), req.Members...)
	if len(members) == 0 {
		members = []schema.ClusterEnvironmentMember{{Name: req.Name}}
	}
	if len(members) == 1 && strings.TrimSpace(members[0].Name) == "" {
		members[0].Name = req.Name
	}
	seen := make(map[string]bool, len(members))
	explicitNode := strings.TrimSpace(req.Node)
	for index := range members {
		member := &members[index]
		member.Name = strings.TrimSpace(member.Name)
		if member.Name == "" {
			return schema.ClusterEnvironmentRecord{}, http.StatusUnprocessableEntity, "invalid_member",
				fmt.Errorf("instance %d requires a name", index)
		}
		if !service.ValidCatalogName(member.Name) {
			return schema.ClusterEnvironmentRecord{}, http.StatusUnprocessableEntity, "invalid_member",
				fmt.Errorf("instance %q is not a valid name", member.Name)
		}
		if seen[member.Name] {
			return schema.ClusterEnvironmentRecord{}, http.StatusUnprocessableEntity, "invalid_member",
				fmt.Errorf("duplicate instance %q", member.Name)
		}
		seen[member.Name] = true
		if !service.ValidCatalogName(clusterMemberEnvironmentName(req.Name, member.Name)) {
			return schema.ClusterEnvironmentRecord{}, http.StatusUnprocessableEntity, "invalid_member",
				fmt.Errorf("instance %q produces an invalid environment name", member.Name)
		}
		member.Node = strings.TrimSpace(member.Node)
		member.IP = ""
		if member.Node != "" && len(req.Networks) == 0 && explicitNode == "" {
			explicitNode = member.Node
		}
		// A member may override template/image/clone/resources; otherwise it
		// inherits the environment defaults. Template wins over a derived image.
		memberTemplate := strings.TrimSpace(member.Template)
		memberImage := strings.TrimSpace(member.Image)
		if memberTemplate == "" && memberImage == "" {
			memberTemplate, memberImage = topTemplate, topImage
		}
		memberClone := strings.TrimSpace(member.Clone)
		if memberClone == "" {
			memberClone = topClone
		}
		if memberClone != "linked" && memberClone != "full" {
			return schema.ClusterEnvironmentRecord{}, http.StatusUnprocessableEntity, "invalid_clone",
				fmt.Errorf("clone must be linked or full")
		}
		if memberTemplate == "" && memberImage == "" {
			return schema.ClusterEnvironmentRecord{}, http.StatusUnprocessableEntity, "invalid_template",
				fmt.Errorf("instance %q requires a template or image", member.Name)
		}
		if memberTemplate != "" {
			memberImage = ""
		}
		member.Template = memberTemplate
		member.Image = memberImage
		member.Clone = memberClone
		if member.Resources == (schema.EnvironmentResources{}) {
			member.Resources = req.Resources
		}
		member.Owner = user.Name
		member.State = "creating"
		member.Error = ""
		member.Instance = ""
		member.InstanceName = ""
	}

	var unplaced []schema.ClusterEnvironmentMember
	for i := range members {
		if members[i].Node == "" {
			members[i].Node = explicitNode
		}
		if members[i].Node == "" {
			unplaced = append(unplaced, members[i])
		}
	}
	if len(unplaced) > 0 {
		name, status, code, err := pickClusterEnvironmentNode(unplaced)
		if err != nil {
			return schema.ClusterEnvironmentRecord{}, status, code, err
		}
		for i := range members {
			if members[i].Node == "" {
				members[i].Node = name
			}
		}
	}
	for _, member := range members {
		if _, status, code, err := validateClusterEnvironmentNode(member.Node); err != nil {
			return schema.ClusterEnvironmentRecord{}, status, code, err
		}
		if member.Template != "" && !clusterCatalogAllowed(user, clusterResourceTemplate, member.Node, member.Template) {
			return schema.ClusterEnvironmentRecord{}, http.StatusNotFound, "not_found", fmt.Errorf("template %q not found", member.Template)
		}
		if member.Image != "" && !clusterCatalogAllowed(user, clusterResourceImage, member.Node, member.Image) {
			return schema.ClusterEnvironmentRecord{}, http.StatusNotFound, "not_found", fmt.Errorf("image %q not found", member.Image)
		}
		secrets := []string{strings.TrimSpace(req.Project.Auth.SecretRef)}
		if req.Project.Auto != nil {
			secrets = append(secrets, strings.TrimSpace(req.Project.Auto.Auth.SecretRef))
		}
		for _, secret := range secrets {
			if secret != "" && !clusterCatalogAllowed(user, clusterResourceSecret, member.Node, secret) {
				return schema.ClusterEnvironmentRecord{}, http.StatusNotFound, "not_found", fmt.Errorf("secret %q not found", secret)
			}
		}
	}
	networks, err := prepareEnvironmentNetwork(req, members)
	if err != nil {
		return schema.ClusterEnvironmentRecord{}, http.StatusUnprocessableEntity, "invalid_topology", err
	}
	for i := range networks {
		networks[i].Owner = user.Name
		if existing, ok := clusterNetworkStore().Get(networks[i].Name); ok && !clusterResourceVisible(user, clusterResourceOwner(clusterResourceNetwork, schema.ClusterManagerNode, existing.Name, existing.Owner)) {
			return schema.ClusterEnvironmentRecord{}, http.StatusNotFound, "not_found", fmt.Errorf("network %q not found", networks[i].Name)
		}
	}
	sharedNetwork := ""
	if len(networks) == 0 {
		sharedNetwork, err = resolveTemplateVXLANNetwork(members)
		if err != nil {
			return schema.ClusterEnvironmentRecord{}, http.StatusUnprocessableEntity, "invalid_topology", err
		}
		if sharedNetwork != "" {
			network, exists := clusterNetworkStore().Get(sharedNetwork)
			if !exists || !clusterResourceVisible(user, clusterResourceOwner(clusterResourceNetwork, schema.ClusterManagerNode, sharedNetwork, network.Owner)) {
				return schema.ClusterEnvironmentRecord{}, http.StatusNotFound, "not_found", fmt.Errorf("network %q not found", sharedNetwork)
			}
			if err := allocateClusterEnvironmentIPs(req.Name, sharedNetwork, members); err != nil {
				status, code := http.StatusUnprocessableEntity, "invalid_topology"
				if !errors.Is(err, service.ErrClusterNetworkIPExhausted) && !errors.Is(err, os.ErrNotExist) {
					status, code = http.StatusInternalServerError, "environment_store"
				}
				return schema.ClusterEnvironmentRecord{}, status, code, err
			}
		}
	}
	if len(networks) == 0 && sharedNetwork == "" {
		for _, member := range members[1:] {
			if member.Node != members[0].Node {
				return schema.ClusterEnvironmentRecord{}, http.StatusUnprocessableEntity, "unsupported_topology",
					fmt.Errorf("all instances must share one node unless their template selects a shared VXLAN network")
			}
		}
	}

	specTemplate := topTemplate
	specImage := topImage
	specClone := topClone
	specResources := req.Resources
	if specTemplate == "" && specImage == "" {
		specTemplate, specImage = members[0].Template, members[0].Image
	}
	if len(members) > 0 {
		if strings.TrimSpace(req.Clone) == "" {
			specClone = members[0].Clone
		}
		if req.Resources == (schema.EnvironmentResources{}) {
			specResources = members[0].Resources
		}
	}
	if specTemplate != "" {
		specImage = ""
	}
	spec := schema.Environment{
		Name:      req.Name,
		Owner:     user.Name,
		Template:  specTemplate,
		Image:     specImage,
		Clone:     specClone,
		Project:   req.Project,
		SSHKeys:   append([]string(nil), req.SSHKeys...),
		Resources: specResources,
	}
	now := time.Now().Format(time.RFC3339)
	return schema.ClusterEnvironmentRecord{
		Name:          req.Name,
		Owner:         user.Name,
		State:         "creating",
		Spec:          spec,
		Members:       members,
		Networks:      networks,
		SharedNetwork: sharedNetwork,
		CreatedAt:     now,
		UpdatedAt:     now,
		ExpiresAt:     expiresAt,
	}, 0, "", nil
}

// Prefer native execution for the whole environment. Older nodes that cannot
// advertise a catalog or architectures remain eligible as a fallback.
const (
	placementIncompatible = iota
	placementNoCatalog
	placementUnknownArch
	placementEmulated
	placementNative
)

func pickClusterEnvironmentNode(members []schema.ClusterEnvironmentMember) (string, int, string, error) {
	best, rank := "", placementIncompatible
	for _, node := range service.SERVICE.Cluster.List() {
		if node.Disabled || node.Status.Drain || node.Status.State == schema.NodeStateDraining || node.Status.Quarantined || node.Status.Maintenance ||
			node.Status.State == schema.NodeStateQuarantined ||
			node.Status.State == schema.NodeStateMaintenance ||
			node.AuthType == schema.NodeAuthLegacyBasic ||
			node.Status.State == schema.NodeStateLegacy ||
			node.Status.State == schema.NodeStateUnreachable {
			continue
		}
		if score := environmentPlacement(node, members); score > rank {
			best, rank = node.Name, score
			if rank == placementNative {
				break
			}
		}
	}
	if best != "" {
		return best, 0, "", nil
	}
	return "", http.StatusUnprocessableEntity, "unsatisfiable_constraints",
		fmt.Errorf("no ready node can host the environment")
}

func environmentPlacement(node schema.ClusterNode, members []schema.ClusterEnvironmentMember) int {
	facts := schema.NodeFacts{}
	ctx, cancel := context.WithTimeout(context.Background(), clusterReadTimeout)
	defer cancel()
	if err := nodeRequestJSONContext(ctx, node, http.MethodGet,
		"/api/v1/node/facts?include=catalog", nil, &facts, clusterReadTimeout); err != nil || facts.Catalog == nil {
		return placementNoCatalog
	}
	rank := placementNative
	catalog := facts.Catalog
	for _, member := range members {
		name, names, arches := member.Image, catalog.Images, catalog.ImageArch
		if member.Template != "" {
			name, names, arches = member.Template, catalog.Templates, catalog.TemplateArch
		}
		if !containsString(names, name) {
			return placementIncompatible
		}
		if facts.CPU.Arch == "" || arches[name] == "" {
			rank = placementUnknownArch
			continue
		}
		switch guestDriver(facts.CPU.Arch, arches[name]) {
		case "":
			return placementIncompatible
		case "qemu":
			rank = min(rank, placementEmulated)
		}
	}
	return rank
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

// cleanupClusterEnvironmentMembers deletes the node environments created
// before a later member failed. Cleanup is best effort: the original failure is
// what the record and task report.
func cleanupClusterEnvironmentMembers(members []schema.ClusterEnvironmentMember, environment string) {
	for _, member := range members {
		node, ok := service.SERVICE.Cluster.Get(member.Node)
		if !ok {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		var ignored interface{}
		_ = nodeRequestJSONLongContext(ctx, node, http.MethodDelete,
			"/api/v1/node/automation/environments/"+clusterMemberEnvironmentName(environment, member.Name),
			nil, &ignored, 5*time.Minute)
		cancel()
	}
}

func runClusterEnvironmentCreate(taskID, name, owner string) {
	store := clusterEnvironmentStore()
	stage := "create"
	var createdMembers []schema.ClusterEnvironmentMember
	fail := func(code string, cause error) {
		state, message := "failed", cause.Error()
		record, ok := store.Get(name)
		if ok && (len(record.Networks) > 0 || record.SharedNetwork != "") {
			// Never detach the network until all possibly-created guests have
			// been checked against the allocation and removed.
			if err := reclaimEnvironmentResources(record); err != nil {
				state, code = "partial", "cleanup_failed"
				message += "; cleanup: " + err.Error()
			}
		} else {
			cleanupClusterEnvironmentMembers(createdMembers, name)
		}
		_ = store.Update(name, func(rec *schema.ClusterEnvironmentRecord) {
			rec.State, rec.Error = state, message
			for i := range rec.Members {
				m := &rec.Members[i]
				if state == "partial" && (m.State == "unknown" || m.Instance != "") {
					m.State = "unknown"
				} else {
					m.State = "failed"
				}
				m.Error = message
			}
		})
		task.Update(taskID, func(item *task.Task) {
			item.State, item.Stage, item.ErrorCode, item.Error = task.StateFailed, stage, code, message
		})
	}
	defer func() {
		if recovered := recover(); recovered != nil {
			fail("create_failed", fmt.Errorf("environment creation interrupted: %v", recovered))
		}
	}()
	record, ok := store.Get(name)
	privateOverlay := len(record.Networks) > 0
	if privateOverlay {
		stage = "network"
	}
	task.Update(taskID, func(item *task.Task) {
		item.State, item.Stage, item.StartedAt = task.StateRunning, stage, time.Now().Format(time.RFC3339)
	})
	if !ok || len(record.Members) == 0 {
		fail("environment_store", errors.New("cluster environment record is missing"))
		return
	}
	if privateOverlay {
		if err := ensureEnvironmentSegments(record); err != nil {
			fail("segment_failed", err)
			return
		}
		stage = "create"
		task.Update(taskID, func(item *task.Task) { item.Stage = stage })
	}
	// Codex auth is per account: the environment owner's snapshot is passed
	// with each node create so the guest bootstrap installs it before clone and
	// postCreate. An empty snapshot is passed as well (never nil) so an owner
	// without Codex auth gets no fallback to another account or the node.
	var catalogAuth *schema.CatalogAuthExport
	if service.SERVICE.CatalogAuths != nil {
		auth, snapshotErr := service.SERVICE.CatalogAuths.SnapshotFor(record.Owner)
		if snapshotErr != nil {
			fail("catalog_auth", snapshotErr)
			return
		}
		catalogAuth = &auth
	} else {
		// Even an unavailable manager store sends an explicit empty snapshot:
		// a manager-managed environment never falls back to the node catalog.
		empty := schema.CatalogAuthExport{}
		catalogAuth = &empty
	}
	firstCreated := schema.Environment{}
	for index, member := range record.Members {
		node, _, code, err := validateClusterEnvironmentNode(member.Node)
		if err != nil {
			fail(code, err)
			return
		}
		body := schema.NodeEnvironmentCreate{Environment: record.Spec, CatalogAuth: catalogAuth}
		body.Name = clusterMemberEnvironmentName(name, member.Name)
		body.Owner = owner
		body.Template = member.Template
		body.Image = member.Image
		body.Clone = member.Clone
		body.Resources = member.Resources
		attachment, err := clusterEnvironmentAttachment(record, taskID, member)
		if err != nil {
			fail("network_not_found", err)
			return
		}
		if attachment != nil {
			body.Attachment = attachment
			if err := store.Update(name, func(rec *schema.ClusterEnvironmentRecord) {
				rec.Members[index].State = "unknown"
			}); err != nil {
				fail("environment_store", err)
				return
			}
		}
		var result environmentCreationResult
		err = nodeRequestJSONLongContext(context.Background(), node, http.MethodPost,
			"/api/v1/node/automation/environments", body, &result, clusterEnvironmentCreateTimeout)
		if err != nil {
			code, _, _ := probeFailure(err)
			fail(code, err)
			return
		}
		created := result.Environment
		expectedSegmentID := ""
		if attachment != nil {
			expectedSegmentID = attachment.ID
		}
		if attachment != nil && (created.SegmentID != expectedSegmentID || created.Instance == "" ||
			created.Name != body.Name || normalizeResourceOwner(created.Owner) != normalizeResourceOwner(owner)) {
			fail("create_failed", errors.New("node did not confirm the environment network attachment"))
			return
		}
		if created.Name == "" {
			created = body.Environment
		}
		if index == 0 {
			firstCreated = created
			firstCreated.Name, firstCreated.SegmentID = name, ""
		}
		createdMembers = append(createdMembers, member)
		if err := store.Update(name, func(rec *schema.ClusterEnvironmentRecord) {
			rec.Members[index].Instance = created.Instance
			rec.Members[index].InstanceName = created.InstanceName
			rec.Members[index].State = "ready"
			rec.Members[index].Error = ""
		}); err != nil {
			fail("environment_store", err)
			return
		}
		// The node keeps the automation metadata, but manager views and owner
		// scoped APIs read the manager ledger. Record each created member so a
		// non-admin environment owner can see and operate its own guest.
		if created.Instance != "" {
			if err := clusterOwnerStoreSet(member.Node, schema.Instance{
				UUID: created.Instance, Name: created.InstanceName,
			}, owner, owner); err != nil {
				libstar.Warn("cluster environment owner %s/%s: %s", member.Node, created.Instance, err)
			}
		}
		task.Update(taskID, func(item *task.Task) {
			item.Progress = (index + 1) * 100 / len(record.Members)
			if created.InstanceName != "" {
				item.Items = append(item.Items, created.InstanceName)
			}
		})
	}
	if err := store.Update(name, func(rec *schema.ClusterEnvironmentRecord) {
		rec.State = "ready"
		rec.Error = ""
		rec.Spec = firstCreated
	}); err != nil {
		fail("environment_store", err)
		return
	}
	task.Update(taskID, func(item *task.Task) {
		item.State, item.Stage, item.Progress = task.StateDone, "done", 100
		item.FinishedAt = time.Now().Format(time.RFC3339)
	})
}

// An env:rw token acts on its owner's managed environments. Adding cluster:r
// broadens reads only, even when the token belongs to an administrator.
func requestedClusterEnvironment(w http.ResponseWriter, r *http.Request) (schema.User, schema.ClusterEnvironmentRecord, bool) {
	user, ok := authorizeClusterOwnerWrite(w, r, service.ScopeEnvRW)
	if !ok {
		return schema.User{}, schema.ClusterEnvironmentRecord{}, false
	}
	name, _ := GetArg(r, "name")
	record, found := clusterEnvironmentStore().Get(name)
	// An env:rw token acts on its owner's managed environments. Adding
	// cluster:r broadens reads only, even when the token belongs to an
	// administrator.
	all := IsAdmin(user)
	if user.Token != "" {
		all = HasScope(user, service.ScopeClusterRW) || (r.Method == http.MethodGet && CanReadCluster(user))
	}
	if !found || (!all && normalizeResourceOwner(record.Owner) != user.Name) {
		ErrorJson(w, http.StatusNotFound, "not_found", "cluster environment not found")
		return schema.User{}, schema.ClusterEnvironmentRecord{}, false
	}
	return user, record, true
}

// ClusterEnvironment returns one managed environment record.
func (Cluster) ClusterEnvironment(w http.ResponseWriter, r *http.Request) {
	_, record, ok := requestedClusterEnvironment(w, r)
	if !ok {
		return
	}
	ResponseJson(w, managedClusterEnvironmentItem(record))
}

// errEnvironmentBusy and errEnvironmentNodeMissing let the delete handler map
// the shared removal onto stable error codes.
var (
	errEnvironmentBusy        = errors.New("environment operation is still running")
	errEnvironmentNodeMissing = errors.New("instance node is not registered; re-register it or clean the guest manually")
)

var clusterEnvironmentDeletes sync.Map

// Manual and TTL deletion share the same guard. A stale retry must never
// release the reservation of a newer environment with the same name.
func deleteClusterEnvironmentRecord(record schema.ClusterEnvironmentRecord) error {
	if _, busy := clusterEnvironmentDeletes.LoadOrStore(record.Name, true); busy {
		return errEnvironmentBusy
	}
	defer clusterEnvironmentDeletes.Delete(record.Name)
	store := clusterEnvironmentStore()
	current, ok := store.Get(record.Name)
	if !ok || current.TaskID != record.TaskID || current.State == "creating" || current.State == "deleting" {
		return errEnvironmentBusy
	}
	if err := reclaimEnvironmentResources(current); err != nil {
		if len(current.Networks) > 0 || current.SharedNetwork != "" {
			_ = store.Update(current.Name, func(rec *schema.ClusterEnvironmentRecord) {
				rec.State, rec.Error = "partial", err.Error()
			})
		}
		return err
	}
	_, err := store.Del(current.Name)
	return err
}

func reclaimEnvironmentResources(record schema.ClusterEnvironmentRecord) error {
	overlay := len(record.Networks) > 0 || record.SharedNetwork != ""
	expectedSegmentID, _ := clusterEnvironmentSegmentID(record)
	nodes := make(map[string]schema.ClusterNode, len(record.Members))
	for _, member := range record.Members {
		if _, checked := nodes[member.Node]; checked {
			continue
		}
		node, found := service.SERVICE.Cluster.Get(member.Node)
		if !found {
			return errEnvironmentNodeMissing
		}
		nodes[member.Node] = node
	}
	for _, member := range record.Members {
		node := nodes[member.Node]
		path := "/api/v1/node/automation/environments/" + clusterMemberEnvironmentName(record.Name, member.Name)
		// A failed create may never have owned the name. Even a previously
		// ready member can have been removed and replaced on the node.
		if member.Instance == "" && !(overlay && member.State == "unknown") {
			continue
		}
		if assigned := clusterOwnerFor(member.Node, member.Instance); assigned != "" && assigned != normalizeResourceOwner(record.Owner) {
			if overlay {
				return errors.New("instance ownership has changed")
			}
			continue
		}
		var current environmentCreationResult
		if err := nodeGetJSON(node, path, &current); err != nil {
			if probe := asProbeError(err); probe.status == http.StatusNotFound && probe.nodeCode == "not_found" {
				continue
			}
			return err
		}
		if overlay && expectedSegmentID != "" && current.Environment.SegmentID != expectedSegmentID {
			continue
		}
		if member.Instance == "" && overlay {
			member.Instance = current.Environment.Instance
		}
		if current.Environment.Instance != member.Instance ||
			normalizeResourceOwner(current.Environment.Owner) != normalizeResourceOwner(record.Owner) ||
			(member.InstanceName != "" && current.Environment.InstanceName != member.InstanceName) ||
			(current.SSH.UUID != "" && current.SSH.UUID != member.Instance) {
			continue
		}
		if overlay && expectedSegmentID != "" {
			path += "?segmentId=" + expectedSegmentID
		}
		var ignored interface{}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		err := nodeRequestJSONLongContext(ctx, node, http.MethodDelete, path, nil, &ignored, 5*time.Minute)
		cancel()
		if err != nil {
			if probe := asProbeError(err); probe.status != http.StatusNotFound || (overlay && probe.nodeCode != "not_found") {
				return err
			}
		}
	}
	if len(record.Networks) > 0 {
		return removeEnvironmentSegments(record)
	}
	return releaseClusterEnvironmentIPs(record)
}

// DeleteClusterEnvironment removes the node-local member and the manager
// record. A record that is still creating is rejected instead of racing the
// create goroutine.
func (Cluster) DeleteClusterEnvironment(w http.ResponseWriter, r *http.Request) {
	_, record, ok := requestedClusterEnvironment(w, r)
	if !ok {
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
	user, source, ok := requestedClusterEnvironment(w, r)
	if !ok {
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
	for _, network := range source.Networks {
		network.VNI, network.Segments = 0, nil
		req.Networks = append(req.Networks, network)
	}
	if len(source.Members) > 0 {
		req.Node = source.Members[0].Node
	}
	switch len(source.Members) {
	case 0:
	case 1:
		member := source.Members[0]
		member.Name = body.Name
		member.Instance, member.InstanceName = "", ""
		member.State, member.Error = "", ""
		member.Networks, member.IP = nil, ""
		req.Members = []schema.ClusterEnvironmentMember{member}
	default:
		for _, member := range source.Members {
			copied := member
			copied.Instance, copied.InstanceName = "", ""
			copied.State, copied.Error = "", ""
			copied.Networks, copied.IP = nil, ""
			req.Members = append(req.Members, copied)
		}
	}
	if strings.TrimSpace(req.Template) != "" {
		// Node records carry the image resolved from their template. The node
		// create validation rejects template+image, so clone only the template.
		req.Image = ""
	}
	Cluster{}.createClusterEnvironment(w, r, user, req)
}

func clusterTaskVisible(user schema.User, item task.Task) bool {
	if !CanReadCluster(user) {
		if item.User != user.Name {
			return false
		}
		if HasAnyScope(user, service.ScopeCatalogRW, service.ScopeImageRW,
			service.ScopeGuestRW, service.ScopeNetworkRW) {
			return true
		}
		return strings.HasPrefix(item.Op, "cluster.environment.")
	}
	return isManagerAdmin(user) || item.User == user.Name
}

// ClusterTasks lists ct- tasks only; node tasks use a different prefix and
// live on the nodes.
func (Cluster) ClusterTasks(w http.ResponseWriter, r *http.Request) {
	user, ok := authorizeCluster(w, r, service.ScopeEnvRW, service.ScopeCatalogRW,
		service.ScopeImageRW, service.ScopeGuestRW, service.ScopeNetworkRW)
	if !ok {
		return
	}
	items := make([]task.Task, 0, 16)
	for _, item := range task.List("") {
		if !strings.HasPrefix(item.Id, "ct-") {
			continue
		}
		if !clusterTaskVisible(user, item) {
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
	user, ok := authorizeCluster(w, r, service.ScopeEnvRW, service.ScopeCatalogRW,
		service.ScopeImageRW, service.ScopeGuestRW, service.ScopeNetworkRW)
	if !ok {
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
	if !clusterTaskVisible(user, item) {
		ErrorJson(w, http.StatusForbidden, "forbidden", "task is outside the caller's permissions")
		return
	}
	ResponseJson(w, item)
}

// DeleteClusterTask removes a finished manager task (ct-*) from the task
// registry. Running tasks are refused; removing the record never cancels the
// underlying operation and leaves its resources untouched.
func (Cluster) DeleteClusterTask(w http.ResponseWriter, r *http.Request) {
	if _, ok := authorizeCluster(w, r, service.ScopeCatalogRW,
		service.ScopeImageRW, service.ScopeGuestRW, service.ScopeNetworkRW); !ok {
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
	if !isManagerAdmin(user) && item.User != user.Name {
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
	env.Owner = normalizeResourceOwner(record.Owner)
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
	networks := record.Networks
	if record.SharedNetwork != "" {
		if shared, ok := clusterNetworkStore().Get(record.SharedNetwork); ok {
			networks = []schema.EnvironmentNetwork{clusterNetworkEnvironment(shared)}
		}
	}
	return schema.ClusterEnvironment{
		Node:        node,
		Environment: env,
		Managed:     true,
		State:       record.State,
		TaskID:      record.TaskID,
		Error:       record.Error,
		Members:     record.Members,
		Networks:    networks,
	}
}

// mergeManagedClusterEnvironments appends manager-owned environments and hides
// the node-local copy of the same environment from the aggregated list.
func mergeManagedClusterEnvironments(items []schema.ClusterEnvironment) []schema.ClusterEnvironment {
	records := clusterEnvironmentStore().List("")
	if len(records) == 0 {
		return items
	}
	managed := make(map[string]bool, len(records)*2)
	for _, record := range records {
		managed[record.Name] = true
		for _, member := range record.Members {
			managed[clusterMemberEnvironmentName(record.Name, member.Name)] = true
		}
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
