package http

import (
	"net/http"
	"strings"

	"github.com/danieldin95/lightstar/pkg/libstar"
)

// auditActionSegments are operation names that describe an API write better
// than the generic create/update/delete verb.
var auditActionSegments = map[string]struct{}{
	"start": {}, "shutdown": {}, "reset": {}, "destroy": {},
	"suspend": {}, "resume": {}, "title": {}, "autostart": {},
	"undefine": {}, "remove": {}, "clean": {}, "refresh": {},
	"password": {}, "revert": {}, "attach": {}, "detach": {},
	"upload": {}, "enable": {}, "disable": {},
}

// auditSubresources turn a nested write into e.g. instance.disk.create.
var auditSubresources = map[string]struct{}{
	"disk": {}, "interface": {}, "snapshot": {}, "graphics": {},
	"memory": {}, "processor": {}, "volume": {}, "iso": {},
	"member": {},
}

// auditRequestIDHeader carries the correlation id between a manager proxy
// request and the node audit record it produces. The manager generates one
// when the caller did not supply it.
const auditRequestIDHeader = "X-LightStar-Request-Id"

// auditRequestID returns the correlation id of a request, generating one when
// the caller (usually the PolarStar manager) did not supply it.
func auditRequestID(req *http.Request) string {
	requestID := strings.TrimSpace(req.Header.Get(auditRequestIDHeader))
	if requestID == "" {
		requestID = libstar.GenUUID()
	}
	return requestID
}

// isAPIVersion reports whether seg is a version prefix such as "v1".
func isAPIVersion(seg string) bool {
	return strings.HasPrefix(seg, "v") && seg[1:] != "" &&
		strings.Trim(seg[1:], "0123456789") == ""
}

func auditMethodVerb(method string) string {
	switch strings.ToUpper(strings.TrimSpace(method)) {
	case "POST":
		return "create"
	case "PUT", "PATCH":
		return "update"
	case "DELETE":
		return "delete"
	default:
		return strings.ToLower(method)
	}
}

// auditRequest derives the action and target of an API write from its
// request path. Actions are stable product labels such as "instance.start"
// and "user.password" and are used for filtering the audit log.
func auditRequest(method, rawPath string) (action, target string) {
	path := rawPath
	if !strings.HasPrefix(path, "/api/") {
		return "", ""
	}
	parts := strings.Split(strings.TrimPrefix(path, "/api/"), "/")
	// Versioned routes (/api/v1/...) keep the same audit vocabulary.
	if len(parts) > 1 && isAPIVersion(parts[0]) {
		parts = parts[1:]
	}
	if len(parts) == 0 || parts[0] == "" {
		return "", ""
	}
	resource := parts[0]
	rest := parts[1:]
	if len(rest) > 0 {
		target = rest[0]
	}
	verb := auditMethodVerb(method)
	// A manager proxy write is audited as node.proxy.<verb> against the node,
	// not against the API resource the node happens to expose: the node keeps
	// its own detailed audit record.
	if resource == "nodes" && len(rest) >= 2 && rest[1] == "proxy" {
		return "node.proxy." + verb, target
	}
	for _, segment := range rest {
		if _, ok := auditActionSegments[segment]; ok {
			return resource + "." + segment, target
		}
	}
	if len(rest) >= 2 {
		if _, ok := auditSubresources[rest[1]]; ok {
			return resource + "." + rest[1] + "." + verb, target
		}
	}
	return resource + "." + verb, target
}

// auditNodePath extracts the {node} segment of a manager-scope path such as
// /api/v1/nodes/node-a/proxy/api/v1/instance or /api/v1/nodes/node-a. The
// unversioned /api/nodes/... form is accepted too. It returns "" for every
// other path, which includes the node listener's local /api/v1/instance
// namespace.
func auditNodePath(raw string) string {
	path := strings.TrimSpace(raw)
	if !strings.HasPrefix(path, "/api/") {
		return ""
	}
	parts := strings.Split(strings.TrimPrefix(path, "/api/"), "/")
	if len(parts) > 1 && isAPIVersion(parts[0]) {
		parts = parts[1:]
	}
	if len(parts) < 2 || parts[0] != "nodes" {
		return ""
	}
	node := strings.TrimSpace(parts[1])
	if node == "" || strings.Contains(node, "/") {
		return ""
	}
	return node
}

// auditResult bounds the response message stored in the audit log.
func auditResult(result string) string {
	result = strings.TrimSpace(result)
	limit := 512
	if len(result) <= limit {
		return result
	}
	// Avoid cutting a multi-byte rune in half.
	for limit > 0 && result[limit]&0xC0 == 0x80 {
		limit--
	}
	return result[:limit] + "…"
}
