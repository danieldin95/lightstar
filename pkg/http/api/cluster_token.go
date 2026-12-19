package api

import (
	"net/http"

	"github.com/danieldin95/lightstar/pkg/schema"
)

// NodeToken reports the permission set of the service token a node is booked
// with. The node answers /api/v1/token/self with that token, so the response is
// the node's own view (name, owner, scopes and groups) and never carries the
// secret. This is what lets an operator explain a node_auth or capability_missing
// aggregation error without reading the node's token store.
//
// A node registered with legacy Basic credentials, or the in-process localhost
// node, has no service token: the manager says so instead of probing.
func (Cluster) NodeToken(w http.ResponseWriter, r *http.Request) {
	if !clusterAccessAllowed(w, r) {
		return
	}
	name, _ := GetArg(r, "node")
	// A guest password session can see node placement/detail information but
	// never the node's service-token metadata.
	if user, ok := GetUser(r); ok && isManagerGuestSession(user) {
		ErrorJson(w, http.StatusNotFound, "node_not_found", "node not found")
		return
	}
	// A node the caller cannot see through /api/v1/nodes/{node} must not
	// reveal its service token metadata here either.
	if !clusterNodeAllowed(w, r, name) {
		return
	}
	node, ok := clusterTargetNode(w, r, name)
	if !ok {
		return
	}
	if node.Name == schema.LocalNodeName {
		ErrorJson(w, http.StatusBadRequest, "no_service_token",
			"the local node uses the manager session, not a service token")
		return
	}
	if node.AuthType == schema.NodeAuthLegacyBasic || node.Legacy {
		ErrorJson(w, http.StatusConflict, "no_service_token",
			"legacy_basic node has no service token; upgrade it to use the federation surface")
		return
	}
	token := schema.ListToken{}
	if err := nodeRequestJSON(node, http.MethodGet, "/api/v1/token/self", nil, &token); err != nil {
		writeClusterOpError(w, err)
		return
	}
	ResponseJson(w, token)
}
