package http

import (
	"net/http"
	"strings"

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
	// The manager's own catalog holds cluster-wide Codex/DeepSeek agent
	// credentials; cluster environment creation forwards them to each node.
	api.CatalogAuth{Manager: true}.Router(router)
	// The manager owns its own user/token store; expose the same admin-facing
	// user and token surfaces as the node dashboard so PolarStar can manage its
	// own accounts and mint manager tokens on 10011.
	api.User{Manager: true}.Router(router)
	api.Token{Manager: true}.Router(router)
	// The manager reads its own audit trail (including the node-attributed
	// proxy writes) here; the node listener registers the node-scoped variant.
	api.Audit{Manager: true}.Router(router)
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
//
// Administrators may open any console; a manager guest account may open the
// console of a guest recorded as its own in the manager ownership ledger. An
// authenticated non-owner gets a plain 403 instead of a login redirect, because
// rendering the login page would clear the session and sign the user out.
func (ClusterUI) Console(w http.ResponseWriter, r *http.Request) {
	user, ok := api.GetUser(r)
	if !ok {
		http.Redirect(w, r, "/ui/login", http.StatusFound)
		return
	}
	node := strings.TrimSpace(r.URL.Query().Get("node"))
	id := strings.TrimSpace(r.URL.Query().Get("id"))
	if !api.ClusterConsoleAllowed(user, node, id) {
		http.Error(w, "PolarStar console is not assigned to this account", http.StatusForbidden)
		return
	}
	w.Header().Set("Cache-Control", "no-cache")
	file := api.GetFile("ui/console.html")
	// A console opened from PolarStar keeps the manager brand in the tab even
	// though it is the same noVNC page the node serves.
	data := struct{ PolarStar bool }{PolarStar: true}
	if err := api.ParseFiles(w, file, data); err != nil {
		libstar.Error("ClusterUI.Console %s", err)
	}
}

func (ClusterUI) Root(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, "/ui", http.StatusTemporaryRedirect)
}

// Index renders the PolarStar shell for every signed-in account. Guests get the
// same shell but the dashboard hides the write controls and the Users page;
// the cluster API enforces the same split, so the page is never the only guard.
func (ClusterUI) Index(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-cache")
	user, ok := api.GetUser(r)
	if !ok {
		http.Redirect(w, r, "/ui/login", http.StatusFound)
		return
	}
	// Render the identity block's final shape on the server: the shell shows
	// the signed-in avatar, role label and tooltip before polarstar.js and the
	// i18n catalog finish loading, so the pre-JS frame does not flash an empty
	// avatar or the raw account type ("admin") next to the username. The script
	// still replaces the role and tooltip with the current locale.
	public := service.PublicUser(user)
	initial := "?"
	if runes := []rune(public.Name); len(runes) > 0 {
		initial = strings.ToUpper(string(runes[0]))
	}
	roleLabel, roleClass := "Guest", "is-guest"
	if public.Type == "admin" {
		roleLabel, roleClass = "Administrator", "is-admin"
	}
	data := struct {
		User      schema.User
		Version   schema.Version
		Initial   string
		RoleLabel string
		RoleClass string
	}{
		User:      public,
		Version:   schema.NewVersion(),
		Initial:   initial,
		RoleLabel: roleLabel,
		RoleClass: roleClass,
	}
	file := api.GetFile("ui/polarstar.html")
	if err := api.ParseFiles(w, file, data); err != nil {
		libstar.Error("ClusterUI.Index %s", err)
	}
}
