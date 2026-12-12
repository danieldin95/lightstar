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
	ClusterWS{}.proxy(ws, "/ext/ws/graphics", true)
}

// SSH tunnels /ext/ws/proxy/<target> (the WebSSH base64 stream).
func (ClusterWS) SSH(ws *websocket.Conn) {
	target, _ := api.GetArg(ws.Request(), "target")
	ClusterWS{}.proxy(ws, "/ext/ws/proxy/"+url.PathEscape(target), false)
}

func (ClusterWS) proxy(client *websocket.Conn, nodePath string, binary bool) {
	defer client.Close()
	req := client.Request()
	user, ok := api.GetUser(req)
	if !ok || user.Type != "admin" {
		libstar.Warn("ClusterWS.proxy denied user for %s", req.URL.Path)
		return
	}
	name, _ := api.GetArg(req, "node")
	node, ok := service.SERVICE.Cluster.Get(name)
	if !ok {
		libstar.Warn("ClusterWS.proxy unknown node %q", name)
		return
	}
	location, err := nodeWSURL(node, nodePath, req.URL.RawQuery)
	if err != nil {
		libstar.Warn("ClusterWS.proxy url %s", err)
		return
	}
	origin, err := url.Parse(node.URL)
	if err != nil {
		return
	}
	cfg := &websocket.Config{
		Location:  location,
		Origin:    origin,
		Version:   websocket.ProtocolVersionHybi13,
		TlsConfig: api.ClusterTLSConfig(),
		Header:    http.Header{"Authorization": []string{"Bearer " + node.Token}},
		Dialer:    &net.Dialer{Timeout: 5 * time.Second},
	}
	server, err := websocket.DialConfig(cfg)
	if err != nil {
		libstar.Warn("ClusterWS.proxy dial %s: %s", location, err)
		return
	}
	defer server.Close()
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
