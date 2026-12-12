package http

import (
	"net/http"

	"github.com/danieldin95/lightstar/pkg/http/api"
	"github.com/danieldin95/lightstar/pkg/libstar"
	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
	"github.com/gorilla/mux"
)

// NewClusterServer builds the PolarStar listener. It shares the process and
// configuration with the node, but owns a separate port, API namespace and
// dashboard; the node dashboard never serves manager endpoints.
func NewClusterServer(listen, staticDir, authFile string) *Server {
	h := NewServer(listen, staticDir, authFile)
	h.clusterOnly = true
	return h
}

// LoadClusterRouter registers only the manager surface and the cluster
// dashboard. Node endpoints (/api/v1/node/*, /api/v1/instance, ...) stay on the
// node listener so the two dashboards remain independent.
func (h *Server) LoadClusterRouter() {
	router := h.Router()
	// gorilla/mux runs NotFoundHandler outside the middleware chain; wrap it so
	// unauthenticated probes of unknown paths do not reveal the 404 page.
	router.NotFoundHandler = h.Middleware(http.HandlerFunc(h.Handle404))
	router.Use(h.Middleware)

	Static{}.Router(router)
	PolarStarLogin{}.Router(router)
	ClusterUI{}.Router(router)
	ClusterWS{}.Router(router)
	api.Cluster{}.Router(router)
	router.HandleFunc("/api/health", api.Health{}.Liveness).Methods("GET")
}

// PolarStarLogin serves the cluster manager's own login page.
type PolarStarLogin struct{}

func (PolarStarLogin) Router(router *mux.Router) {
	router.HandleFunc("/ui/login", PolarStarLogin{}.Login)
}

// ClusterUI serves the standalone PolarStar dashboard shell.
type ClusterUI struct{}

func (ClusterUI) Router(router *mux.Router) {
	router.HandleFunc("/", ClusterUI{}.Root)
	router.HandleFunc("/ui", ClusterUI{}.Index)
	router.HandleFunc("/ui/index", ClusterUI{}.Index)
	router.HandleFunc("/ui/console", ClusterUI{}.Console)
}

// Console serves the shared noVNC page. The guest's VNC stream connects back
// to /api/v1/nodes/<node>/proxy/ext/ws/graphics; the page's path query selects
// that proxy so the browser never has to reach the node listener.
func (ClusterUI) Console(w http.ResponseWriter, r *http.Request) {
	user, ok := api.GetUser(r)
	if !ok || user.Type != "admin" {
		http.Redirect(w, r, "/ui/login", http.StatusFound)
		return
	}
	w.Header().Set("Cache-Control", "no-cache")
	file := api.GetFile("ui/console.html")
	if err := api.ParseFiles(w, file, nil); err != nil {
		libstar.Error("ClusterUI.Console %s", err)
	}
}

func (ClusterUI) Root(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, "/ui", http.StatusTemporaryRedirect)
}

func (ClusterUI) Index(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-cache")
	user, ok := api.GetUser(r)
	if !ok || user.Type != "admin" {
		http.Redirect(w, r, "/ui/login", http.StatusFound)
		return
	}
	data := struct {
		User    schema.User
		Version schema.Version
	}{
		User:    service.PublicUser(user),
		Version: schema.NewVersion(),
	}
	file := api.GetFile("ui/polarstar.html")
	if err := api.ParseFiles(w, file, data); err != nil {
		libstar.Error("ClusterUI.Index %s", err)
	}
}
