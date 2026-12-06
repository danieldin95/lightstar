package http

import (
	"strings"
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

// auditRequest derives the node, action and target of an API write from its
// request path. Actions are stable product labels such as "instance.start",
// "user.password" and "zone.delete" and are used for filtering the audit log.
func auditRequest(method, rawPath string) (node, action, target string) {
	path := rawPath
	if strings.HasPrefix(path, "/host/") {
		rest := strings.TrimPrefix(path, "/host/")
		if idx := strings.IndexByte(rest, '/'); idx > 0 {
			node = rest[:idx]
			path = rest[idx:]
		}
	}
	if !strings.HasPrefix(path, "/api/") {
		return node, "", ""
	}
	parts := strings.Split(strings.TrimPrefix(path, "/api/"), "/")
	// Versioned routes (/api/v1/...) keep the same audit vocabulary.
	if len(parts) > 1 && strings.HasPrefix(parts[0], "v") && parts[0][1:] != "" &&
		strings.Trim(parts[0][1:], "0123456789") == "" {
		parts = parts[1:]
	}
	if len(parts) == 0 || parts[0] == "" {
		return node, "", ""
	}
	resource := parts[0]
	rest := parts[1:]
	if len(rest) > 0 {
		target = rest[0]
	}
	verb := auditMethodVerb(method)
	for _, segment := range rest {
		if _, ok := auditActionSegments[segment]; ok {
			return node, resource + "." + segment, target
		}
	}
	if len(rest) >= 2 {
		if _, ok := auditSubresources[rest[1]]; ok {
			return node, resource + "." + rest[1] + "." + verb, target
		}
	}
	return node, resource + "." + verb, target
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
