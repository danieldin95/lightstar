package http

import (
	"net/http"
	"strings"

	"github.com/danieldin95/lightstar/pkg/http/api"
	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
)

// Central authorization for token identities on the legacy (non-/api/v1)
// /api/* surface.
//
// Only token identities (user.Token != "") are handled here. Sessions keep the
// historical rules: node administrators may call every legacy API, node guests
// are checked against permission.json, and manager guests keep the read-only
// cluster gate. Public paths, /api/v1/*, /ext/* and /ui/* are outside this
// helper and keep their existing behavior.
//
// Denials use the same 403 JSON envelope as the manager middleware's other
// token errors:
//
//	{"error":{"code":"forbidden","message":"..."}}
//
// The legacy user handlers keep their historical error shapes (/api/user* is
// plain text, /api/user/{name}/token* is the v1 JSON envelope; see
// pkg/http/api/user.go).

// legacyReadMethod reports whether method is a read on the legacy API. The
// scope map treats GET/HEAD/OPTIONS as reads and every other method as a write.
func legacyReadMethod(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return true
	}
	return false
}

// legacyPath matches a legacy API prefix on a path-segment boundary, so
// /api/instance does not also match an unrelated /api/instance-other route.
func legacyPath(path, prefix string) bool {
	return path == prefix || strings.HasPrefix(path, prefix+"/")
}

// managerLegacyTokenAllowed reports whether a token identity may continue past
// the manager middleware's legacy-token gate.
//
// The manager deliberately does not use the node resource prefix map: its
// legacy surface is /api/me, /api/user*, /api/audit* and the generic proxy's
// /api/v1/* namespace. Reads keep the existing cluster-read gate; /api/audit*
// keeps its admin-role handler plus the documented cluster:r exception;
// /api/user* is decided by the handler (admin role + admin scope). Only legacy
// writes need the admin scope here, so a cluster:r token cannot write a legacy
// manager resource before the handler sees it. Admin sessions are not routed
// through this function.
func managerLegacyTokenAllowed(user schema.User, r *http.Request) bool {
	if legacyReadMethod(r.Method) {
		return true
	}
	return api.HasScope(user, service.ScopeAdmin)
}

// nodeLegacyTokenAllowed reports whether a token identity may call a legacy
// node /api/* path.
//
// The node listener is the shared admin dashboard for the local resources, so
// each legacy resource group is mapped to the narrow scopes that already guard
// its federation (/api/v1/node/*) counterpart plus the historical instance and
// catalog scopes:
//
//   - /api/instance*:                instance:r/rw OR node:instances:r/rw
//   - /api/network*, /api/bridge*:   node:networks:r/rw
//   - /api/datastore*:               node:datastores:r/rw
//   - /api/iso*, /api/upload*:       image, template OR node:datastores (r/rw)
//   - /api/hyper*, /api/physical*,
//     /api/sriov*:                   node:facts:r reads; writes admin-only
//   - /api/proxy/tcp:                instance:r OR node:instances:r
//
// /api/me is open to any token; /api/user* and /api/audit* require admin scope
// (the user handler also requires the admin owner role); any other legacy path
// is admin-only. The two tokenMetadataRead GET exceptions (GET /api/bridge with
// template:rw, GET /api/datastore with image:rw) are honored before the map.
//
// This map keeps the manager's generic proxy working: the manager swaps to the
// node service token (node:* plus template/image/secret), so proxied legacy
// instance, network, datastore, hyper, bridge and iso/upload calls still pass.
// Proxying a node /api/user* or /api/audit* path now fails: the node returns
// 403 because the node service token has no admin scope, and the manager folds
// that 403 into 502 node_auth for the caller.
func nodeLegacyTokenAllowed(user schema.User, r *http.Request) bool {
	// Admin scope is the break-glass capability on the node legacy surface. It
	// opens every legacy path; the user handlers still separately require the
	// admin role, so a guest-owned admin-scope token cannot manage users.
	if api.HasScope(user, service.ScopeAdmin) {
		return true
	}
	path := r.URL.Path
	read := legacyReadMethod(r.Method)
	switch {
	case path == "/api/me":
		// Any token may describe itself.
		return true
	case tokenMetadataRead(user, r):
		// Automation Center metadata exceptions: GET /api/bridge needs
		// template:rw and GET /api/datastore needs image:rw.
		return true
	case legacyPath(path, "/api/user"), legacyPath(path, "/api/audit"):
		// User and audit are administrator surfaces; no resource scope opens
		// them. The user handler still checks the admin owner role.
		return false
	case legacyPath(path, "/api/instance"):
		if read {
			return api.HasAnyScope(user, service.ScopeInstanceR, service.ScopeNodeInstancesR)
		}
		return api.HasAnyScope(user, service.ScopeInstanceRW, service.ScopeNodeInstancesRW)
	case legacyPath(path, "/api/network"):
		if read {
			return api.HasScope(user, service.ScopeNodeNetworksR)
		}
		return api.HasScope(user, service.ScopeNodeNetworksRW)
	case legacyPath(path, "/api/datastore"):
		if read {
			return api.HasScope(user, service.ScopeNodeDatastoresR)
		}
		return api.HasScope(user, service.ScopeNodeDatastoresRW)
	case legacyPath(path, "/api/bridge"):
		// Beyond the GET metadata exception above, bridge reads and writes
		// belong to the node network scope.
		if read {
			return api.HasScope(user, service.ScopeNodeNetworksR)
		}
		return api.HasScope(user, service.ScopeNodeNetworksRW)
	case legacyPath(path, "/api/iso"), legacyPath(path, "/api/upload"):
		if read {
			return api.HasAnyScope(user, service.ScopeImageR, service.ScopeTemplateR, service.ScopeNodeDatastoresR)
		}
		return api.HasAnyScope(user, service.ScopeImageRW, service.ScopeTemplateRW, service.ScopeNodeDatastoresRW)
	case legacyPath(path, "/api/hyper"), legacyPath(path, "/api/physical"), legacyPath(path, "/api/sriov"):
		// Facts reads are useful to a service token; these paths have no
		// scoped write and stay admin-only (handled above).
		return read && api.HasScope(user, service.ScopeNodeFactsR)
	case path == "/api/proxy/tcp":
		return read && api.HasAnyScope(user, service.ScopeInstanceR, service.ScopeNodeInstancesR)
	default:
		// Unknown legacy paths are closed to every non-admin token.
		return false
	}
}
