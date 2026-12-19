package http

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"github.com/danieldin95/lightstar/pkg/http/api"
	"github.com/danieldin95/lightstar/pkg/libstar"
	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
	"github.com/danieldin95/lightstar/pkg/storage"
	"github.com/gorilla/mux"
	"log"
	"net"
	"net/http"
	"os"
	"strings"
	"time"
)

// httpErrorWriter filters the net/http TLS-handshake noise produced by probes
// that open a TCP connection and close it without a ClientHello (the Docker
// healthcheck does exactly this every 30s). Every other server error is still
// logged through libstar.
type httpErrorWriter struct{}

func (httpErrorWriter) Write(p []byte) (int, error) {
	line := strings.TrimSpace(string(p))
	if strings.Contains(line, "TLS handshake error") &&
		(strings.HasSuffix(line, "EOF") || strings.HasSuffix(line, "connection reset by peer")) {
		return len(p), nil
	}
	libstar.Warn("%s", line)
	return len(p), nil
}

type historyResponseWriter struct {
	http.ResponseWriter
	status int
	body   bytes.Buffer
}

func (w *historyResponseWriter) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

func (w *historyResponseWriter) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	if w.body.Len() < 8192 {
		remain := 8192 - w.body.Len()
		if remain > len(p) {
			remain = len(p)
		}
		_, _ = w.body.Write(p[:remain])
	}
	return w.ResponseWriter.Write(p)
}

func (w *historyResponseWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	hj, ok := w.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, http.ErrNotSupported
	}
	return hj.Hijack()
}

func (w *historyResponseWriter) Flush() {
	if fl, ok := w.ResponseWriter.(http.Flusher); ok {
		fl.Flush()
	}
}

func (w *historyResponseWriter) Push(target string, opts *http.PushOptions) error {
	if ps, ok := w.ResponseWriter.(http.Pusher); ok {
		return ps.Push(target, opts)
	}
	return http.ErrNotSupported
}

type Server struct {
	listen      string
	server      *http.Server
	crtFile     string
	keyFile     string
	pubDir      string
	router      *mux.Router
	adminToken  string
	adminFile   string
	clusterOnly bool
}

func NewServer(listen, staticDir, authFile string) (h *Server) {
	h = &Server{
		listen:    listen,
		pubDir:    staticDir,
		adminFile: authFile,
	}
	api.SetStatic(h.pubDir)
	return
}

func (h *Server) Router() *mux.Router {
	if h.router != nil {
		return h.router
	}
	h.router = mux.NewRouter()
	return h.router
}

func (h *Server) LoadRouter() {
	router := h.Router()
	router.NotFoundHandler = http.HandlerFunc(h.Handle404)
	router.Use(h.Middleware)

	// static files
	Static{}.Router(router)
	Download{}.Router(router)
	// proxy websocket
	WsGraphics{}.Router(router)
	WsTcp{}.Router(router)
	WsProxy{}.Router(router)
	// ui router
	UI{}.Router(router)
	Login{}.Router(router)
	// api router
	api.Upload{}.Router(router)
	api.Hyper{}.Router(router)
	api.ISO{}.Router(router)
	api.Volume{}.Router(router)
	api.Bridger{}.Router(router)
	api.SRIOV{}.Router(router)
	api.Physical{}.Router(router)
	api.DataStore{}.Router(router)
	api.Network{}.Router(router)
	api.Instance{}.Router(router)
	api.Disk{}.Router(router)
	api.Interface{}.Router(router)
	api.Processor{}.Router(router)
	api.Memory{}.Router(router)
	api.Graphics{}.Router(router)
	api.ProxyTcp{}.Router(router)
	api.DHCPLease{}.Router(router)
	api.Volume{}.Router(router)
	api.User{}.Router(router)
	api.Snapshot{}.Router(router)
	api.Audit{}.Router(router)
	// versioned automation API; existing /api routes stay unchanged
	api.V1{}.Router(router)
}

// SetPublicHost configures the address returned for port mappings and SSH.
func SetPublicHost(host string) {
	api.SetPublicHost(host)
}

func (h *Server) SetCert(keyFile, crtFile string) {
	h.crtFile = crtFile
	h.keyFile = keyFile
}

func (h *Server) Initialize() {
	r := h.Router()
	if h.server == nil {
		h.server = &http.Server{
			Addr:     h.listen,
			Handler:  r,
			ErrorLog: log.New(httpErrorWriter{}, "", 0),
		}
	}
	// The cluster listener (PolarStar) serves only the manager API and its own
	// dashboard. It deliberately skips the node filesystem/libvirt bootstrap.
	if h.clusterOnly {
		h.LoadClusterRouter()
		return
	}
	path := storage.PATH.RootXML()
	if err := os.Mkdir(path, os.ModePerm); err != nil {
		if !os.IsExist(err) {
			libstar.Warn("Server.Initialize %s", err)
		}
	}
	h.LoadRouter()
}

func (h *Server) Filter(r *http.Request) bool {
	path := r.URL.Path
	if strings.HasPrefix(path, "/static/sshy") {
		return false
	}
	if path == "/" || path == "/api/health" || strings.HasPrefix(path, "/static") ||
		strings.HasPrefix(path, "/favicon.ico") ||
		strings.HasPrefix(path, "/ui/login") ||
		strings.HasPrefix(path, "/ui/console") ||
		strings.HasPrefix(path, "/ext/ws/graphics") {
		return true
	}
	return false
}

func (h *Server) IsAuth(w http.ResponseWriter, r *http.Request) bool {
	// not need to auth.
	if h.Filter(r) {
		return true
	}
	_, ok := api.GetUser(r)
	return ok
}

func (h *Server) LogRequest(r *http.Request) {
	path := r.URL.Path
	// Query strings can contain console passwords or session tokens.
	if strings.HasPrefix(r.URL.Path, "/static") ||
		strings.HasSuffix(r.URL.Path, ".ico") ||
		strings.HasSuffix(r.URL.Path, ".png") ||
		strings.HasSuffix(r.URL.Path, ".gif") {
		libstar.Debug("Server.Middleware %s %s %s", r.RemoteAddr, r.Method, path)
	} else if r.Method == "GET" {
		libstar.Debug("Server.Middleware %s %s %s", r.RemoteAddr, r.Method, path)
	} else {
		libstar.Info("Server.Middleware %s %s %s", r.RemoteAddr, r.Method, path)
	}
}

func (h *Server) History(user schema.User, r *http.Request, status int, body string) {
	if strings.HasPrefix(r.URL.Path, "/ui") {
		return
	}
	// PATCH is used by the manager's node-registry edit endpoint; it is an API
	// write like POST/PUT/DELETE and belongs in the audit trail (PolarStar
	// shows it as nodes.update against the edited node).
	if r.Method == "POST" || r.Method == "PUT" || r.Method == "PATCH" || r.Method == "DELETE" {
		method := strings.ToUpper(strings.TrimSpace(r.Method))
		if method == "" {
			method = "UNKNOWN"
		}
		path := strings.TrimSpace(r.URL.Path)
		if path == "" {
			path = strings.TrimSpace(r.RequestURI)
		}
		if path == "" {
			path = "-"
		}
		result := "success"
		trimBody := strings.TrimSpace(body)
		if trimBody != "" {
			var resp struct {
				Message string `json:"message"`
			}
			if err := json.Unmarshal([]byte(trimBody), &resp); err == nil {
				if strings.TrimSpace(resp.Message) != "" {
					result = strings.TrimSpace(resp.Message)
				}
			}
		}
		if status >= 400 {
			result = trimBody
			if result == "" {
				result = http.StatusText(status)
			}
		}
		action, target := auditRequest(method, r.URL.Path)
		auditUser := user.Name
		if user.Token != "" {
			auditUser = "token:" + user.Token
		}
		// The manager correlates proxy writes with the node's audit trail by
		// request id; generate one when the caller did not supply it.
		requestID := strings.TrimSpace(r.Header.Get(auditRequestIDHeader))
		if requestID == "" {
			requestID = libstar.GenUUID()
		}
		node := auditNodePath(r.URL.Path)
		if node == "" {
			node = strings.TrimSpace(r.URL.Query().Get("node"))
		}
		his := &schema.History{
			User:      auditUser,
			Date:      time.Now().Format(time.RFC3339),
			Method:    method,
			Url:       path,
			Client:    r.RemoteAddr,
			Result:    auditResult(result),
			Status:    status,
			Action:    action,
			Target:    target,
			Node:      node,
			RequestId: requestID,
		}
		service.SERVICE.History.Add(his)
	}
}

// tokenMetadataRead lets a scoped token read the small local resource lists that
// the Automation Center dialogs need to offer real choices: bridges for template
// creation and datastores for image registration. It never opens the rest of the
// legacy admin API.
func tokenMetadataRead(user schema.User, r *http.Request) bool {
	if user.Token == "" || r.Method != http.MethodGet {
		return false
	}
	switch r.URL.Path {
	case "/api/bridge":
		return api.HasScope(user, service.ScopeTemplateRW)
	case "/api/datastore":
		return api.HasScope(user, service.ScopeImageRW)
	default:
		return false
	}
}

// managerCatalogOwnerPath recognizes /api/v1/cluster/{resource}/{id}/owner for
// the catalog resources a manager guest password session may manage.
func managerCatalogOwnerPath(path string) bool {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) != 6 || parts[0] != "api" || parts[1] != "v1" || parts[2] != "cluster" || parts[5] != "owner" {
		return false
	}
	switch strings.TrimSuffix(parts[3], "s") {
	case "template", "image", "secret":
		return true
	}
	return false
}

// managerGuestOwnerSelfService reports whether a guest password session may
// attempt an owner-scoped manager write. The handlers enforce ownership (and
// the node proxy limits guest sessions to catalog resources and preflight).
func managerGuestOwnerSelfService(user schema.User, r *http.Request, clusterOnly bool) bool {
	if !clusterOnly || user.Token != "" || user.Type != "guest" {
		return false
	}
	path := r.URL.Path
	switch {
	case r.Method == http.MethodPost && path == "/api/v1/cluster/environments":
		return true
	case r.Method == http.MethodPost && strings.HasPrefix(path, "/api/v1/cluster/environments/") &&
		strings.HasSuffix(path, "/clone"):
		return true
	case r.Method == http.MethodDelete && strings.HasPrefix(path, "/api/v1/cluster/environments/"):
		return true
	case r.Method == http.MethodPost && path == "/api/v1/cluster/catalog/copy":
		return true
	case r.Method == http.MethodPut && managerCatalogOwnerPath(path):
		return true
	case r.Method == http.MethodPut && strings.HasPrefix(path, "/api/v1/cluster/instances/") &&
		strings.HasSuffix(path, "/owner"):
		return true
	case r.Method == http.MethodPost && strings.HasPrefix(path, "/api/v1/cluster/instances/") &&
		strings.HasSuffix(path, "/action"):
		return true
	case r.Method == http.MethodDelete && strings.HasPrefix(path, "/api/v1/cluster/instances/") &&
		strings.Count(strings.Trim(path, "/"), "/") == 4:
		return true
	case managerGuestCatalogProxyPath(path):
		return true
	}
	return false
}

// managerGuestCatalogProxyPath limits the guest password session's proxy
// writes to the catalog create/read paths and the environment preflight.
// Other proxy resources stay administrator/token-only.
func managerGuestCatalogProxyPath(path string) bool {
	const marker = "/proxy/"
	index := strings.Index(path, marker)
	if !strings.HasPrefix(path, "/api/v1/nodes/") || index < 0 {
		return false
	}
	target := "/" + path[index+len(marker):]
	switch {
	case strings.HasPrefix(target, "/api/v1/template"):
		return true
	case strings.HasPrefix(target, "/api/v1/image"):
		return true
	case strings.HasPrefix(target, "/api/v1/secret"):
		return true
	case strings.HasPrefix(target, "/api/v1/node/images/"):
		return true
	case strings.HasPrefix(target, "/api/v1/instance/"):
		return true
	case strings.HasPrefix(target, "/api/v1/bundle/"):
		return true
	case strings.TrimSuffix(target, "/") == "/api/v1/environment/preflight":
		return true
	}
	return false
}

// managerGuestCatalogAuthSelfService reports whether a guest password session
// may enter the manager's Codex auth endpoints. catalogAuthOwner and the
// handlers restrict it to its own record; the node listener and tokens keep
// the existing scope gates.
func managerGuestCatalogAuthSelfService(user schema.User, r *http.Request, clusterOnly bool) bool {
	if !clusterOnly || user.Token != "" || user.Type != "guest" {
		return false
	}
	path := r.URL.Path
	return path == "/api/v1/catalog/auth" || strings.HasPrefix(path, "/api/v1/catalog/auth/")
}

// managerGuestTokenSelfService reports whether a guest password session may
// enter the PolarStar manager's token self-service endpoints. Only the two
// write routes are opened here (GET is already allowed by clusterRead): POST
// /api/v1/token and DELETE /api/v1/token/{id}. The handler still restricts the
// session to tokens owned by the guest and to guest-allowed scopes; the node
// listener and token identities are handled elsewhere. Keeping the allow list
// this narrow means a future route under /api/v1/token/ cannot silently inherit
// guest-password write access.
func managerGuestTokenSelfService(user schema.User, r *http.Request, clusterOnly bool) bool {
	if !clusterOnly || user.Token != "" || user.Type != "guest" {
		return false
	}
	switch {
	case r.URL.Path == "/api/v1/token":
		return r.Method == http.MethodPost
	case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/api/v1/token/"):
		id := strings.TrimPrefix(r.URL.Path, "/api/v1/token/")
		return id != "" && !strings.Contains(id, "/")
	default:
		return false
	}
}

func (h *Server) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if h.clusterOnly {
			r = r.WithContext(api.WithCookieScope(r.Context(), api.CookieScopeCluster))
		}
		h.LogRequest(r)
		if h.IsAuth(w, r) {
			user, _ := api.GetUser(r)
			public := h.Filter(r)
			// Embedded PolarStar shares the node's token store. Check both
			// bearer and session scopes before role checks or cached reads.
			// Console routes authenticate in their handlers despite Filter.
			if user.Token != "" && (!public || r.URL.Path == "/ext/ws/graphics" || r.URL.Path == "/ui/console") &&
				service.ValidateTokenScopesForRole(user.Scopes, h.clusterOnly) != nil {
				api.ErrorJson(w, http.StatusForbidden, "forbidden", "token is not valid on this listener")
				return
			}
			// Versioned API handlers enforce role and token scopes themselves,
			// so token identities are authorised by scope there instead of the
			// guest path policy.
			tokenV1 := user.Token != "" && strings.HasPrefix(r.URL.Path, "/api/v1/")
			// The legacy user and audit APIs authorize by account role and
			// the read cache is keyed by username. Check before either can
			// grant a resource-only manager token its owner's privileges.
			if h.clusterOnly && !tokenV1 && !public && strings.HasPrefix(r.URL.Path, "/api/") &&
				r.URL.Path != "/api/me" && !api.CanReadCluster(user) {
				api.ErrorJson(w, http.StatusForbidden, "forbidden", "cluster access required")
				return
			}
			// Token identities on the legacy /api/* surface are authorized by
			// scope on both listeners; sessions (user.Token == "") never enter
			// this gate and keep their existing role/permission rules. The
			// manager keeps its read, audit and user-handler semantics; the
			// node uses the resource map in legacy_token.go. Denials are JSON
			// 403 to match the manager middleware's other token errors.
			legacyToken := user.Token != "" && !public && !tokenV1 &&
				strings.HasPrefix(r.URL.Path, "/api/")
			legacyTokenOK := false
			if legacyToken {
				if h.clusterOnly {
					if !managerLegacyTokenAllowed(user, r) {
						api.ErrorJson(w, http.StatusForbidden, "forbidden",
							"admin scope required for legacy manager writes")
						return
					}
				} else {
					legacyTokenOK = nodeLegacyTokenAllowed(user, r)
					if !legacyTokenOK {
						api.ErrorJson(w, http.StatusForbidden, "forbidden",
							"token scope does not allow this legacy API request")
						return
					}
				}
			}
			tokenMeta := tokenMetadataRead(user, r)
			// The manager listener has its own authorization model: every
			// authenticated account, including a guest, may read the cluster
			// surface, while the cluster handlers reject guest mutations. The
			// node's guest permission file belongs to the node dashboard and is
			// not applied here.
			clusterRead := h.clusterOnly &&
				(r.Method == http.MethodGet || r.Method == http.MethodHead)
			legacyGuest := !h.clusterOnly && service.SERVICE.Permission.Has(r)
			// A guest password session may reach the manager's token self-service
			// endpoints even though its writes are otherwise rejected by the
			// middleware. The token handler enforces own-account access,
			// guest-allowed scopes and the subset rule; token identities already
			// pass through tokenV1 and are checked by the same handler.
			tokenSelf := managerGuestTokenSelfService(user, r, h.clusterOnly)
			// A guest password session may manage its own Codex auth (and the
			// token self-service above) on the manager; the handlers enforce
			// own-account access and the admin/cluster:rw exclusion.
			catalogAuthSelf := managerGuestCatalogAuthSelfService(user, r, h.clusterOnly)
			// A guest password session may also manage its own environments and
			// catalog resources (and their preflight/owner/copy paths) on the
			// manager; handlers and the node proxy enforce object ownership.
			ownerSelf := managerGuestOwnerSelfService(user, r, h.clusterOnly)
			// On the node listener a token identity on the legacy API was
			// already authorized by nodeLegacyTokenAllowed above; its owner
			// role must not grant a second, broader legacy path. The manager
			// keeps its existing role/cluster-read allow list after the legacy
			// token write gate.
			if (user.Type == "admin" && !(legacyToken && !h.clusterOnly)) ||
				legacyTokenOK || clusterRead || tokenV1 || tokenMeta || public || legacyGuest || tokenSelf || catalogAuthSelf || ownerSelf {
				api.UpdateCookie(w, r, user)
				if r.Method != http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/") {
					// A write can change what any cached GET should return.
					defer readCache.Clear()
				}
				// The read cache is keyed by the owner's username, but a token's
				// legacy authorization can be narrower than its owner's session
				// (a cluster:r token must not receive an administrator session's
				// cached /api/user list). Send token /api/user* reads straight
				// to the handler.
				tokenUserCache := user.Token != "" && strings.HasPrefix(r.URL.Path, "/api/user")
				if !tokenUserCache && readCache.Serve(w, r, user.Name, next) {
					return
				}
				rw := &historyResponseWriter{ResponseWriter: w}
				next.ServeHTTP(rw, r)
				h.History(user, r, rw.status, rw.body.String())
			} else {
				http.Error(w, "Request not allowed", http.StatusForbidden)
			}
		} else if strings.HasPrefix(r.URL.Path, "/ui") {
			http.Redirect(w, r, "/ui/login", http.StatusMovedPermanently)
		} else {
			//w.Header().Set("WWW-Authenticate", "Basic")
			http.Error(w, "Authorization Required", http.StatusUnauthorized)
		}
	})
}

func (h *Server) Start() {
	h.Initialize()
	if h.keyFile == "" || h.crtFile == "" {
		libstar.Info("Server.Start http://%s", h.listen)
		if err := h.server.ListenAndServe(); err != nil {
			libstar.Error("Server.Start on %s: %s", h.listen, err)
			return
		}
	} else {
		libstar.Info("Server.Start https://%s", h.listen)
		if err := h.server.ListenAndServeTLS(h.crtFile, h.keyFile); err != nil {
			libstar.Error("Server.Start on %s: %s", h.listen, err)
			return
		}
	}
}

func (h *Server) Shutdown() {
	libstar.Info("Server.Shutdown %s", h.listen)
	if err := h.server.Shutdown(context.Background()); err != nil {
		libstar.Error("Server.Shutdown %v", err)
	}
}

func (h *Server) Handle404(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusNotFound)
	file := api.GetFile("ui/404.html")
	if err := api.ParseFiles(w, file, nil); err != nil {
		libstar.Error("Server.Handle404 %s", err)
	}
}
