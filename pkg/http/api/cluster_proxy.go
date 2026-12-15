package api

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
	"github.com/gorilla/mux"
)

// Proxy forwards a request to one node's public API verbatim. It is the
// default write path of the multi-node design: the manager authenticates the
// caller, swaps the credential for the node's service token and copies the
// request/response without synthesizing resource logic. Typed manager
// endpoints remain for cluster-only semantics (aggregated reads, placement).
//
// Path shape: /api/v1/nodes/{node}/proxy/api/... or .../proxy/ext/...
// Idempotency-Key and X-LightStar-Request-Id are passed through unchanged so
// the node's own deduplication and audit records line up with the manager.
func (Cluster) Proxy(w http.ResponseWriter, r *http.Request) {
	if !clusterAccessAllowed(w, r) {
		return
	}
	// The pass-through reaches the node with its service token, which is
	// administrator-equivalent on the node's legacy /api/* paths. A read-only
	// manager guest must not inherit that authority, so the proxy stays limited
	// to an administrator session or a cluster token even for reads.
	if user, ok := GetUser(r); !ok || (user.Token == "" && user.Type != "admin") {
		ErrorJson(w, http.StatusForbidden, "forbidden",
			"node proxy requires an administrator session or a cluster token")
		return
	}
	name := strings.TrimSpace(mux.Vars(r)["node"])
	node, ok := service.SERVICE.Cluster.Get(name)
	if !ok {
		ErrorJson(w, http.StatusNotFound, "node_not_found", "node not found")
		return
	}
	if node.Disabled {
		ErrorJson(w, http.StatusConflict, "node_disabled", "node is disabled")
		return
	}
	if node.Status.State == schema.NodeStateUnreachable {
		ErrorJson(w, http.StatusServiceUnavailable, "node_unavailable", "node is unreachable")
		return
	}
	if node.Status.Quarantined || node.Status.State == schema.NodeStateQuarantined {
		ErrorJson(w, http.StatusConflict, "node_quarantined", "node is quarantined")
		return
	}
	if node.Status.Maintenance && r.Method != http.MethodGet && r.Method != http.MethodHead {
		ErrorJson(w, http.StatusConflict, "node_maintenance",
			"node is in maintenance; only reads and lifecycle operations are allowed")
		return
	}
	if node.AuthType == schema.NodeAuthLegacyBasic &&
		r.Method != http.MethodGet && r.Method != http.MethodHead {
		ErrorJson(w, http.StatusConflict, "node_read_only",
			"legacy_basic nodes are read-only; upgrade the node for writes")
		return
	}

	// A proxy request must not be forwarded back into a manager proxy. The
	// manager only sets depth=1, so any incoming value is a loop.
	if strings.TrimSpace(r.Header.Get("X-LightStar-Proxy-Depth")) != "" {
		ErrorJson(w, http.StatusConflict, "proxy_loop", "nested proxy requests are not allowed")
		return
	}
	if r.Header.Get("Upgrade") != "" {
		ErrorJson(w, http.StatusBadRequest, "unsupported",
			"WebSocket paths have dedicated routes; use /api/v1/nodes/{node}/proxy/ext/ws/...")
		return
	}

	target, ok := proxyTargetPath(r.URL.Path, name)
	if !ok {
		ErrorJson(w, http.StatusBadRequest, "invalid_proxy_path",
			"proxy path must start with /api/ or /ext/")
		return
	}
	if node.AuthType == schema.NodeAuthLegacyBasic && !strings.HasPrefix(target, "/api/") {
		ErrorJson(w, http.StatusBadRequest, "unsupported",
			"legacy_basic nodes only expose the node API")
		return
	}
	base, err := url.Parse(strings.TrimRight(node.URL, "/"))
	if err != nil {
		ErrorJson(w, http.StatusBadGateway, "node_error", err.Error())
		return
	}
	base.Path = strings.TrimRight(base.Path, "/") + target
	base.RawQuery = r.URL.RawQuery

	req, err := http.NewRequestWithContext(r.Context(), r.Method, base.String(), r.Body)
	if err != nil {
		ErrorJson(w, http.StatusBadGateway, "node_error", err.Error())
		return
	}
	req.ContentLength = r.ContentLength
	copyProxyRequestHeaders(req.Header, r.Header)
	req.Header.Set("Authorization", nodeAuthorization(node))
	req.Header.Set("X-LightStar-Proxy-Depth", "1")
	requestID := strings.TrimSpace(r.Header.Get("X-LightStar-Request-Id"))
	if requestID == "" {
		requestID = fmt.Sprintf("req-%d", time.Now().UnixNano())
	}
	req.Header.Set("X-LightStar-Request-Id", requestID)

	client, err := clusterHTTPClientFor(node)
	if err != nil {
		ErrorJson(w, http.StatusBadGateway, "node_unavailable", err.Error())
		return
	}
	if proxyLongWrite(r.Method, target) {
		// Image upload/registration reads the whole disk image before the node
		// sends response headers; the normal 60s header deadline would cut a
		// legitimate transfer.
		client, err = clusterHTTPClientLongFor(node)
		if err != nil {
			ErrorJson(w, http.StatusBadGateway, "node_unavailable", err.Error())
			return
		}
	}
	resp, err := client.Do(req)
	if err != nil {
		probe := asProbeError(classifyNetError(err))
		status := http.StatusBadGateway
		switch probe.code {
		case "node_timeout":
			status = http.StatusGatewayTimeout
		case "node_unavailable":
			status = http.StatusServiceUnavailable
		}
		ErrorJson(w, status, probe.code, probe.message)
		return
	}
	defer resp.Body.Close()

	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 512))
		ErrorJson(w, http.StatusBadGateway, "node_auth", "node rejected the service token")
		return
	case resp.StatusCode >= http.StatusInternalServerError:
		reply, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		ErrorJson(w, http.StatusBadGateway, "node_error",
			fmt.Sprintf("node returned HTTP %d: %.200s", resp.StatusCode, strings.TrimSpace(string(reply))))
		return
	}

	copyProxyResponseHeaders(w.Header(), resp.Header)
	w.WriteHeader(resp.StatusCode)
	if r.Method != http.MethodHead {
		streamResponseBody(w, resp.Body)
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		// The next aggregated read must not show pre-write state.
		clusterCache.invalidateNode(node.Name)
	}
}

// proxyTargetPath strips /api/v1/nodes/{node}/proxy from the request path and
// leaves the node-local path. Only the node's public namespaces are reachable.
func proxyTargetPath(rawPath, name string) (string, bool) {
	prefix := "/api/v1/nodes/" + name + "/proxy"
	if !strings.HasPrefix(rawPath, prefix) {
		return "", false
	}
	target := strings.TrimPrefix(rawPath, prefix)
	if !strings.HasPrefix(target, "/api/") && !strings.HasPrefix(target, "/ext/") {
		return "", false
	}
	for _, segment := range strings.Split(target, "/") {
		if segment == ".." {
			return "", false
		}
	}
	return target, true
}

var hopByHopHeaders = map[string]struct{}{
	"connection":          {},
	"proxy-connection":    {},
	"keep-alive":          {},
	"proxy-authenticate":  {},
	"proxy-authorization": {},
	"te":                  {},
	"trailer":             {},
	"transfer-encoding":   {},
	"upgrade":             {},
}

func copyProxyRequestHeaders(dst, src http.Header) {
	for key, values := range src {
		lower := strings.ToLower(key)
		if _, skip := hopByHopHeaders[lower]; skip {
			continue
		}
		switch lower {
		case "authorization", "cookie", "host", "content-length":
			continue
		}
		if strings.HasPrefix(lower, "sec-websocket") {
			continue
		}
		for _, value := range values {
			dst.Add(key, value)
		}
	}
}

func copyProxyResponseHeaders(dst, src http.Header) {
	for key, values := range src {
		lower := strings.ToLower(key)
		if _, skip := hopByHopHeaders[lower]; skip {
			continue
		}
		// Let net/http choose the framing for the streamed body.
		if lower == "content-length" {
			continue
		}
		for _, value := range values {
			dst.Add(key, value)
		}
	}
}

func streamResponseBody(w http.ResponseWriter, body io.Reader) {
	flusher, _ := w.(http.Flusher)
	buf := make([]byte, 32*1024)
	for {
		n, err := body.Read(buf)
		if n > 0 {
			if _, writeErr := w.Write(buf[:n]); writeErr != nil {
				return
			}
			if flusher != nil {
				flusher.Flush()
			}
		}
		if err == io.EOF {
			return
		}
		if err != nil {
			return
		}
	}
}

// proxyLongWrite reports whether one proxied catalog write can block on a large
// body before the node answers.
func proxyLongWrite(method, target string) bool {
	if method != http.MethodPost {
		return false
	}
	switch target {
	case "/api/v1/image", "/api/v1/image/upload", "/api/v1/image/download":
		return true
	}
	return strings.HasPrefix(target, "/api/v1/instance/") && strings.HasSuffix(target, "/export")
}
