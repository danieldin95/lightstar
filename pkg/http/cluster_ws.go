package http

import (
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/danieldin95/lightstar/pkg/http/api"
	"github.com/danieldin95/lightstar/pkg/libstar"
	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
	"github.com/gorilla/mux"
	"golang.org/x/net/websocket"
)

// ClusterWS proxies the node dashboard's stateful WebSocket endpoints (noVNC
// console and the WebSSH TCP tunnel) through the manager. The manager session
// authenticates the browser; the node service token authenticates the manager
// to the node. Frames are relayed unchanged, so both protocols stay stateful.
type ClusterWS struct{}

func (ClusterWS) Router(router *mux.Router) {
	router.Handle("/api/v1/nodes/{node}/proxy/ext/ws/graphics", websocket.Handler(ClusterWS{}.Graphics))
	router.Handle("/api/v1/nodes/{node}/proxy/ext/ws/proxy/{target}", websocket.Handler(ClusterWS{}.SSH))
}

// Graphics tunnels /ext/ws/graphics?<query> (noVNC VNC stream).
func (ClusterWS) Graphics(ws *websocket.Conn) {
	nodePath := "/ext/ws/graphics"
	ClusterWS{}.proxy(ws, "cluster.console", nodePath, nodePath, true)
}

// SSH tunnels /ext/ws/proxy/<target> (the WebSSH base64 stream).
func (ClusterWS) SSH(ws *websocket.Conn) {
	target, _ := api.GetArg(ws.Request(), "target")
	ClusterWS{}.proxy(ws, "cluster.ssh", "/ext/ws/proxy/"+url.PathEscape(target), target, false)
}

// auditWSRecord builds the audit record for one console/SSH proxy attempt. It
// is pure so the field mapping is unit-testable without opening a tunnel.
// Tokens never reach the record in plaintext: user.Token is the token name
// api.GetUser resolved, not the bearer value.
func auditWSRecord(req *http.Request, user schema.User, authenticated bool, action, node, target, result string, status int) *schema.History {
	auditUser := "anonymous"
	if authenticated {
		switch {
		case user.Token != "":
			auditUser = "token:" + user.Token
		case user.Name != "":
			auditUser = user.Name
		}
	}
	requestID := strings.TrimSpace(req.Header.Get(auditRequestIDHeader))
	if requestID == "" {
		requestID = libstar.GenUUID()
	}
	return &schema.History{
		User:      auditUser,
		Date:      time.Now().Format(time.RFC3339),
		Method:    "WS",
		Url:       req.URL.Path,
		Client:    req.RemoteAddr,
		Result:    auditResult(result),
		Status:    status,
		Action:    action,
		Target:    target,
		Node:      node,
		RequestId: requestID,
	}
}

// audit appends one proxy attempt to the manager audit log.
func (ClusterWS) audit(req *http.Request, user schema.User, authenticated bool, action, node, target, result string, status int) {
	service.SERVICE.History.Add(auditWSRecord(req, user, authenticated, action, node, target, result, status))
}

func (ClusterWS) proxy(client *websocket.Conn, action, nodePath, target string, binary bool) {
	defer client.Close()
	req := client.Request()
	name, _ := api.GetArg(req, "node")
	user, ok := api.GetUser(req)
	if !ok {
		libstar.Warn("ClusterWS.proxy denied anonymous user for %s", req.URL.Path)
		ClusterWS{}.audit(req, user, false, action, name, target, "denied", http.StatusUnauthorized)
		return
	}
	// Administrators may open any console/tunnel; a manager guest only the
	// console/SSH endpoint of a guest recorded as its own in the manager
	// ownership ledger. The node never sees the caller's identity (it is
	// authenticated with the node service token), so this is the only gate.
	if action == "cluster.console" {
		if !api.ClusterConsoleAllowed(user, name, req.URL.Query().Get("id")) {
			libstar.Warn("ClusterWS.proxy denied %q for console of %s on %s", user.Name, req.URL.Query().Get("id"), name)
			ClusterWS{}.audit(req, user, true, action, name, target, "denied: guest not assigned", http.StatusForbidden)
			return
		}
	} else if !api.ClusterSSHAllowed(user, name, target) {
		libstar.Warn("ClusterWS.proxy denied %q for ssh %s on %s", user.Name, target, name)
		ClusterWS{}.audit(req, user, true, action, name, target, "denied: guest not assigned", http.StatusForbidden)
		return
	}
	node, found := service.SERVICE.Cluster.Get(name)
	if !found {
		libstar.Warn("ClusterWS.proxy unknown node %q", name)
		ClusterWS{}.audit(req, user, true, action, name, target, "unknown node: "+name, http.StatusNotFound)
		return
	}
	location, err := nodeWSURL(node, nodePath, req.URL.RawQuery)
	if err != nil {
		libstar.Warn("ClusterWS.proxy url %s", err)
		ClusterWS{}.audit(req, user, true, action, node.Name, target, err.Error(), http.StatusBadGateway)
		return
	}
	origin, err := url.Parse(node.URL)
	if err != nil {
		ClusterWS{}.audit(req, user, true, action, node.Name, target, err.Error(), http.StatusBadGateway)
		return
	}
	cfg := &websocket.Config{
		Location:  location,
		Origin:    origin,
		Version:   websocket.ProtocolVersionHybi13,
		TlsConfig: api.ClusterTLSConfigForNode(node),
		Header: http.Header{
			"Authorization":      []string{"Bearer " + node.Token},
			auditRequestIDHeader: []string{auditRequestID(req)},
		},
		Dialer: &net.Dialer{Timeout: 5 * time.Second},
	}
	server, err := websocket.DialConfig(cfg)
	if err != nil {
		libstar.Warn("ClusterWS.proxy dial %s: %s", location, err)
		ClusterWS{}.audit(req, user, true, action, node.Name, target, err.Error(), http.StatusBadGateway)
		return
	}
	defer server.Close()
	ClusterWS{}.audit(req, user, true, action, node.Name, target, "opened", http.StatusSwitchingProtocols)
	if binary {
		relayBinary(client, server)
	} else {
		relayText(client, server)
	}
}

func nodeWSURL(node schema.ClusterNode, path, rawQuery string) (*url.URL, error) {
	location, err := url.Parse(strings.TrimSpace(node.URL))
	if err != nil {
		return nil, err
	}
	if location.Scheme == "https" {
		location.Scheme = "wss"
	} else {
		location.Scheme = "ws"
	}
	location.Path = strings.TrimRight(location.Path, "/") + path
	location.RawQuery = rawQuery
	return location, nil
}

// relayBinary forwards the noVNC VNC stream. The node handler pins the socket
// to BinaryFrame, so bytes stay bytes end to end.
func relayBinary(a, b *websocket.Conn) {
	done := make(chan struct{}, 2)
	copy := func(dst, src *websocket.Conn) {
		defer func() { done <- struct{}{} }()
		for {
			var payload []byte
			if err := websocket.Message.Receive(src, &payload); err != nil {
				return
			}
			if err := websocket.Message.Send(dst, payload); err != nil {
				return
			}
		}
	}
	go copy(a, b)
	go copy(b, a)
	<-done
	_ = a.Close()
	_ = b.Close()
	<-done
}

// relayText forwards the WebSSH base64 stream. Both ends of that protocol use
// text frames (the node side encodes/decodes base64 itself).
func relayText(a, b *websocket.Conn) {
	done := make(chan struct{}, 2)
	copy := func(dst, src *websocket.Conn) {
		defer func() { done <- struct{}{} }()
		for {
			var payload string
			if err := websocket.Message.Receive(src, &payload); err != nil {
				return
			}
			if err := websocket.Message.Send(dst, payload); err != nil {
				return
			}
		}
	}
	go copy(a, b)
	go copy(b, a)
	<-done
	_ = a.Close()
	_ = b.Close()
	<-done
}
