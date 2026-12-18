package api

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
)

// Called after authorizeCluster(..., ScopeEnvRW). A token that also carries
// cluster:r still needs a membership check for every write.
func needsEnvironmentGuest(user schema.User, method string) bool {
	if user.Token == "" || !HasScope(user, service.ScopeEnvRW) ||
		HasScope(user, service.ScopeGuestRW) {
		return false
	}
	return !HasScope(user, service.ScopeClusterRW) &&
		(method != http.MethodGet || !CanReadCluster(user))
}

type environmentGuest struct {
	environment string
	node        schema.ClusterNode
	guest       schema.Instance
}

func guestNotFound(w http.ResponseWriter) {
	ErrorJson(w, http.StatusNotFound, "instance_not_found", "environment guest not found")
}

// Resolve the caller's placement before looking up a node. A guessed UUID or
// node must not trigger a cluster search or reveal whether that node exists.
func requestedEnvironmentGuest(w http.ResponseWriter, r *http.Request, user schema.User, nodeName, id string, byName bool) (*environmentGuest, bool) {
	if user.Name == "" || id == "" || !HasScope(user, service.ScopeEnvRW) {
		guestNotFound(w)
		return nil, false
	}
	nodeName = strings.TrimSpace(nodeName)
	if nodeName == "" {
		nodeName = strings.TrimSpace(r.URL.Query().Get("node"))
	}
	var match schema.ClusterEnvironmentMember
	var environment string
	for _, record := range clusterEnvironmentStore().List(user.Name) {
		if record.State != "ready" && record.State != "degraded" {
			continue
		}
		for _, member := range record.Members {
			key := member.Instance
			if byName {
				key = member.InstanceName
			}
			if key != id || member.State != "ready" || (nodeName != "" && nodeName != member.Node) {
				continue
			}
			if environment != "" {
				ErrorJson(w, http.StatusConflict, "ambiguous_uuid", "select one node with ?node=")
				return nil, false
			}
			match, environment = member, record.Name
		}
	}
	return verifyEnvironmentGuest(w, r, user.Name, environment, match)
}

// Check both the manager's placement and the node's live automation identity.
// Neither a matching name nor an assignment in the guest ledger grants access.
func verifyEnvironmentGuest(w http.ResponseWriter, r *http.Request, owner, environment string, member schema.ClusterEnvironmentMember) (*environmentGuest, bool) {
	owner = normalizeResourceOwner(owner)
	if environment == "" || normalizeResourceOwner(member.Owner) != owner || member.State != "ready" ||
		!service.ValidCatalogName(member.Instance) || member.InstanceName == "" ||
		strings.TrimSpace(member.Node) == "" || member.Node == schema.LocalNodeName {
		guestNotFound(w)
		return nil, false
	}
	if assigned := clusterOwnerFor(member.Node, member.Instance); assigned != "" && assigned != owner {
		guestNotFound(w)
		return nil, false
	}
	node, ok := clusterTargetNode(w, r, member.Node)
	if !ok {
		return nil, false
	}
	if node.AuthType == schema.NodeAuthLegacyBasic || node.Status.State == schema.NodeStateLegacy {
		ErrorJson(w, http.StatusConflict, "capability_missing", "node does not support environment guests")
		return nil, false
	}
	// The v1 instance view includes the automation owner and environment label.
	// The cluster guest view replaces that owner with a separate ledger.
	var guest schema.Instance
	path := "/api/v1/instance/" + url.PathEscape(member.Instance)
	if err := nodeRequestJSONContext(r.Context(), node, http.MethodGet, path, nil, &guest, clusterReadTimeout); err != nil {
		writeEnvironmentGuestError(w, err)
		return nil, false
	}
	if guest.UUID != member.Instance || guest.Name != member.InstanceName ||
		normalizeResourceOwner(guest.Owner) != owner ||
		guest.Labels[EnvironmentLabel] != clusterMemberEnvironmentName(environment, member.Name) {
		guestNotFound(w)
		return nil, false
	}
	guest.CloudInit = nil
	guest.Graphics = nil
	return &environmentGuest{environment: environment, node: node, guest: guest}, true
}

// Do not relay node error bodies, which can include local paths or credentials.
func writeEnvironmentGuestError(w http.ResponseWriter, err error) {
	probe := asProbeError(err)
	switch {
	case probe.status == http.StatusNotFound && (probe.nodeCode == "not_found" || probe.nodeCode == "instance_not_found"):
		guestNotFound(w)
	case probe.status == http.StatusConflict && probe.nodeCode == "console_log_unavailable":
		ErrorJson(w, http.StatusConflict, "console_log_unavailable", "bootstrap capture is unavailable")
	case probe.status == http.StatusConflict && probe.nodeCode == "instance_active":
		ErrorJson(w, http.StatusConflict, "instance_active", "guest must be inactive before removal")
	default:
		writeClusterOpError(w, &probeError{code: probe.code, message: "environment guest request failed"})
	}
}

// scopedGuestTarget preserves the cluster role checks for normal callers and
// restricts env:rw to an exact UUID in that account's managed environments.
func scopedGuestTarget(w http.ResponseWriter, r *http.Request, user schema.User, nodeName, id string) (schema.ClusterNode, *environmentGuest, bool) {
	if needsEnvironmentGuest(user, r.Method) {
		target, ok := requestedEnvironmentGuest(w, r, user, nodeName, id, false)
		if !ok {
			return schema.ClusterNode{}, nil, false
		}
		return target.node, target, true
	}
	node, ok := clusterTargetNode(w, r, nodeName)
	if !ok {
		return schema.ClusterNode{}, nil, false
	}
	// Public visibility only grants a read. Mutations stay with the owner or
	// an administrator, matching the proxy and typed resource guards.
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		if !clusterGuestReadable(w, r, node, id) {
			return schema.ClusterNode{}, nil, false
		}
	} else if !clusterGuestWritable(w, r, node, id) {
		return schema.ClusterNode{}, nil, false
	}
	return node, nil, true
}

// clusterGuestWritable is the write counterpart of clusterGuestReadable: it
// requires owner visibility rather than public visibility, so another owner's
// public guest cannot be acted on or deleted. Hidden guests keep the same 404
// as private ones.
func clusterGuestWritable(w http.ResponseWriter, r *http.Request, node schema.ClusterNode, id string) bool {
	user, ok := GetUser(r)
	if !ok {
		ErrorJson(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return false
	}
	if isManagerAdmin(user) || (user.Token != "" && len(user.Scopes) == 0) {
		return true
	}
	instance, err := readNodeInstance(r.Context(), node, id, clusterReadTimeout)
	if err != nil {
		writeInstanceLookupError(w, err)
		return false
	}
	if !clusterResourceVisible(user, instance.Owner) {
		ErrorJson(w, http.StatusNotFound, "instance_not_found", "instance not found")
		return false
	}
	return true
}

// A deleted guest no longer grants access. Keep the original UUID so that
// later environment cleanup can distinguish a reused node-local name.
func (target *environmentGuest) markDeleted() error {
	return clusterEnvironmentStore().Update(target.environment, func(record *schema.ClusterEnvironmentRecord) {
		for i, member := range record.Members {
			if member.Node == target.node.Name && member.Instance == target.guest.UUID {
				record.Members[i].State = "deleted"
				record.State = "degraded"
				return
			}
		}
	})
}
