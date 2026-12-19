package api

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/danieldin95/lightstar/pkg/libstar"
	"github.com/danieldin95/lightstar/pkg/network"
	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
	"github.com/danieldin95/lightstar/pkg/task"
	"github.com/gorilla/mux"
)

// Cluster is the manager-side API: node registry, probe status, aggregated
// reads and cluster health. Nodes remain the source of truth; this layer only
// fans out reads and never mutates node resources.
type Cluster struct{}

var clusterTLS struct {
	sync.RWMutex
	caFile   string
	insecure bool
}

// Per-call deadlines for federation requests. The HTTP client itself does not
// carry a timeout: writes may legitimately take longer than reads, so the
// deadline belongs to the individual call. The old code set a client-wide 3s
// timeout, which silently truncated every 30s write context.
const (
	clusterReadTimeout  = 2 * time.Second
	clusterWriteTimeout = 30 * time.Second
)

// isManagerAdmin reports whether this request bypasses resource ownership.
// A token must carry the admin scope explicitly; an administrator-owned token
// with resource scopes is still limited to the token owner's resources.
func isManagerAdmin(user schema.User) bool {
	if user.Token != "" {
		return HasScope(user, service.ScopeAdmin)
	}
	return IsAdmin(user)
}

// isManagerGuestSession reports a PolarStar guest password session. Manager
// routes add owner-scoped self-service for these sessions (tokens keep their
// explicit scopes; the node listener never mounts the manager routes).
func isManagerGuestSession(user schema.User) bool {
	return user.Token == "" && user.Type == "guest" && user.Name != "" && !isManagerAdmin(user)
}

// authorizeClusterOwnerWrite lets a manager guest password session reach an
// owner-scoped handler. Callers must enforce that the target resource belongs
// to the guest; tokens and administrator sessions keep authorizeCluster.
func authorizeClusterOwnerWrite(w http.ResponseWriter, r *http.Request, scopes ...string) (schema.User, bool) {
	user, ok := GetUser(r)
	if !ok {
		ErrorJson(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return schema.User{}, false
	}
	if isManagerGuestSession(user) {
		return user, true
	}
	return authorizeCluster(w, r, scopes...)
}

// hasManagerResourceScope reports whether a manager token carries one of the
// owner-scoped resource permissions.
func hasManagerResourceScope(user schema.User) bool {
	return user.Token != "" && HasAnyScope(user,
		service.ScopeCatalogRW, service.ScopeImageRW,
		service.ScopeGuestRW, service.ScopeNetworkRW)
}

func resourceScopesForKind(kind string) []string {
	switch kind {
	case clusterResourceInstance:
		return []string{service.ScopeGuestRW}
	case "environment":
		return []string{service.ScopeEnvRW}
	case clusterResourceNetwork:
		return []string{service.ScopeNetworkRW}
	case clusterResourceTemplate, clusterResourceSecret:
		return []string{service.ScopeCatalogR, service.ScopeCatalogRW}
	case clusterResourceImage:
		return []string{service.ScopeImageR, service.ScopeImageRW}
	case clusterResourceNode:
		return []string{service.ScopeClusterR, service.ScopeClusterRW}
	}
	return nil
}

func resourceWriteScopesForKind(kind string) []string {
	switch kind {
	case clusterResourceInstance:
		return []string{service.ScopeGuestRW}
	case "environment":
		return []string{service.ScopeEnvRW}
	case clusterResourceNetwork:
		return []string{service.ScopeNetworkRW}
	case clusterResourceTemplate, clusterResourceSecret:
		return []string{service.ScopeCatalogRW}
	case clusterResourceImage:
		return []string{service.ScopeImageRW}
	case clusterResourceNode:
		return []string{service.ScopeClusterRW}
	}
	return nil
}

// clusterHTTP caches the client/transport so connections are reused across
// fan-out reads. The TLS configuration is immutable for the process lifetime
// except in tests, which call SetClusterTLS to reset it.
var clusterHTTP struct {
	sync.Mutex
	// clients are keyed by "<ca-file>|<insecure>" so per-node insecure TLS
	// gets its own connection pool instead of leaking verification settings
	// between nodes.
	clients map[string]*http.Client
	errs    map[string]error
}

func newClusterHTTPState() {
	clusterHTTP.clients = make(map[string]*http.Client, 4)
	clusterHTTP.errs = make(map[string]error, 4)
}

var clusterProbeInterval = 30 * time.Second

// localNodeEnabled reports whether "localhost" is a real node for this
// process. The embedded dashboard has it; the standalone PolarStar does not.
var localNodeEnabled = true

// SetLocalNodeEnabled disables the in-process localhost node for standalone
// PolarStar deployments, where only registered remote nodes are aggregated.
func SetLocalNodeEnabled(enabled bool) {
	localNodeEnabled = enabled
}

var errClusterNodeNotFound = errors.New("node not found")

// SetClusterTLS configures how the manager verifies node certificates. The CA
// file is optional; the system roots are used when it is empty.
func SetClusterTLS(caFile string, insecure bool) {
	clusterTLS.Lock()
	clusterTLS.caFile = strings.TrimSpace(caFile)
	clusterTLS.insecure = insecure
	clusterTLS.Unlock()

	// The next call rebuilds the client pool and its transports.
	clusterHTTP.Lock()
	newClusterHTTPState()
	clusterHTTP.Unlock()
}

// buildClusterTLSConfig returns a TLS config for node federation calls. The
// WebSocket proxy builds its own dialer, so it shares this configuration
// instead of duplicating the CA/insecure flags.
func buildClusterTLSConfig(caFile string, insecure bool) (*tls.Config, error) {
	cfg := &tls.Config{MinVersion: tls.VersionTLS12}
	if insecure {
		cfg.InsecureSkipVerify = true
		return cfg, nil
	}
	if caFile == "" {
		return cfg, nil
	}
	data, err := os.ReadFile(caFile)
	if err != nil {
		return nil, fmt.Errorf("read cluster CA: %w", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(data) {
		return nil, fmt.Errorf("cluster CA contains no certificates")
	}
	cfg.RootCAs = pool
	return cfg, nil
}

// ClusterTLSConfig returns the TLS settings used for node federation calls.
func ClusterTLSConfig() *tls.Config {
	return ClusterTLSConfigForNode(schema.ClusterNode{})
}

// ClusterTLSConfigForNode returns the TLS settings for one node. A node with
// insecure=true skips verification for that node only; the process-wide
// -cluster:insecure flag remains as a lab fallback.
func ClusterTLSConfigForNode(node schema.ClusterNode) *tls.Config {
	clusterTLS.RLock()
	caFile, insecure := clusterTLS.caFile, clusterTLS.insecure
	clusterTLS.RUnlock()
	insecure = insecure || node.Insecure
	cfg, err := buildClusterTLSConfig(caFile, insecure)
	if err != nil {
		return &tls.Config{MinVersion: tls.VersionTLS12}
	}
	return cfg
}

// nodeAuthorization builds the credential header for a node. legacy_basic
// nodes use HTTP Basic (read-only onboarding); everything else uses the
// per-node service token as a Bearer token.
func nodeAuthorization(node schema.ClusterNode) string {
	if node.AuthType == schema.NodeAuthLegacyBasic {
		value := node.Username + ":" + node.Password
		return "Basic " + base64.StdEncoding.EncodeToString([]byte(value))
	}
	return "Bearer " + node.Token
}

// NodeAuthorization exposes the per-node credential header for the WebSocket
// proxy, which builds its own dialer.
func NodeAuthorization(node schema.ClusterNode) string {
	return nodeAuthorization(node)
}

// SetClusterProbeInterval changes the background probe cadence.
func SetClusterProbeInterval(value time.Duration) {
	if value <= 0 {
		return
	}
	clusterProbeInterval = value
}

// StartClusterProbe refreshes every registered node in the background. It is
// best effort: a failed probe only degrades the node status.
func StartClusterProbe() {
	go func() {
		timer := time.NewTimer(5 * time.Second)
		for range timer.C {
			probeAll()
			timer.Reset(clusterProbeInterval)
		}
	}()
}

func probeAll() {
	nodes := service.SERVICE.Cluster.List()
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for _, node := range nodes {
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			_, _ = refreshNode(name)
		}(node.Name)
	}
	wg.Wait()
}

func (Cluster) Router(router *mux.Router) {
	router.HandleFunc("/api/v1/nodes", Cluster{}.ListNodes).Methods("GET")
	router.HandleFunc("/api/v1/nodes", Cluster{}.AddNode).Methods("POST")
	router.HandleFunc("/api/v1/nodes/{node}", Cluster{}.GetNode).Methods("GET")
	router.HandleFunc("/api/v1/nodes/{node}", Cluster{}.PatchNode).Methods("PATCH")
	router.HandleFunc("/api/v1/nodes/{node}", Cluster{}.DeleteNode).Methods("DELETE")
	router.HandleFunc("/api/v1/nodes/{node}/probe", Cluster{}.ProbeNode).Methods("POST")
	router.HandleFunc("/api/v1/nodes/{node}/disable", Cluster{}.DisableNode).Methods("POST")
	router.HandleFunc("/api/v1/nodes/{node}/enable", Cluster{}.EnableNode).Methods("POST")
	router.HandleFunc("/api/v1/nodes/{node}/drain", Cluster{}.DrainNode).Methods("POST")
	router.HandleFunc("/api/v1/nodes/{node}/undrain", Cluster{}.UndrainNode).Methods("POST")
	router.HandleFunc("/api/v1/nodes/{node}/maintenance", Cluster{}.MaintenanceNode).Methods("POST")
	router.HandleFunc("/api/v1/nodes/{node}/quarantine", Cluster{}.QuarantineNode).Methods("POST")
	router.HandleFunc("/api/v1/nodes/{node}/release", Cluster{}.ReleaseNode).Methods("POST")
	router.HandleFunc("/api/v1/nodes/{node}/facts", Cluster{}.NodeFacts).Methods("GET")
	router.HandleFunc("/api/v1/nodes/{node}/token", Cluster{}.NodeToken).Methods("GET")
	router.HandleFunc("/api/v1/cluster/instances", Cluster{}.Instances).Methods("GET")
	router.HandleFunc("/api/v1/cluster/instances/by-name/{id}", Cluster{}.InstanceByName).Methods("GET")
	router.HandleFunc("/api/v1/cluster/instances/{id}", Cluster{}.Instance).Methods("GET")
	router.HandleFunc("/api/v1/cluster/instances/{id}/action", Cluster{}.InstanceAction).Methods("POST")
	router.HandleFunc("/api/v1/cluster/instances/{id}/owner", Cluster{}.SetInstanceOwner).Methods("PUT")
	router.HandleFunc("/api/v1/cluster/{resource}/{id}/owner", Cluster{}.SetResourceOwner).Methods("PUT")
	router.HandleFunc("/api/v1/cluster/instances/{id}", Cluster{}.DeleteInstance).Methods("DELETE")
	router.HandleFunc("/api/v1/cluster/networks", Cluster{}.Networks).Methods("GET")
	router.HandleFunc("/api/v1/cluster/instances/{id}/snapshots", Cluster{}.InstanceSnapshots).Methods("GET")
	router.HandleFunc("/api/v1/cluster/instances/{id}/usage", Cluster{}.InstanceUsage).Methods("GET")
	router.HandleFunc("/api/v1/cluster/instances/{id}/ssh", Cluster{}.InstanceSSH).Methods("GET")
	router.HandleFunc("/api/v1/cluster/networks/{name}/action", Cluster{}.NetworkAction).Methods("POST")
	router.HandleFunc("/api/v1/cluster/networks/{name}", Cluster{}.Network).Methods("GET")
	router.HandleFunc("/api/v1/cluster/networks/{name}", Cluster{}.UpdateNetwork).Methods("PUT", "PATCH")
	router.HandleFunc("/api/v1/cluster/networks/{name}/ports", Cluster{}.NetworkPorts).Methods("GET")
	router.HandleFunc("/api/v1/cluster/networks/{name}/leases", Cluster{}.NetworkLeases).Methods("GET")
	router.HandleFunc("/api/v1/cluster/networks/{name}/stats", Cluster{}.NetworkStats).Methods("GET")
	router.HandleFunc("/api/v1/cluster/networks/{name}", Cluster{}.DeleteNetwork).Methods("DELETE")
	router.HandleFunc("/api/v1/cluster/datastores", Cluster{}.Datastores).Methods("GET")
	router.HandleFunc("/api/v1/cluster/datastores/{name}", Cluster{}.Datastore).Methods("GET")
	router.HandleFunc("/api/v1/cluster/datastores/{name}/volumes", Cluster{}.DatastoreVolumes).Methods("GET")
	router.HandleFunc("/api/v1/cluster/datastores/{name}/stats", Cluster{}.DatastoreStats).Methods("GET")
	router.HandleFunc("/api/v1/cluster/datastores/{name}/volumes/{volume}", Cluster{}.DeleteDatastoreVolume).Methods("DELETE")
	router.HandleFunc("/api/v1/cluster/datastores/{name}", Cluster{}.DeleteDatastore).Methods("DELETE")
	router.HandleFunc("/api/v1/cluster/environments", Cluster{}.Environments).Methods("GET")
	router.HandleFunc("/api/v1/cluster/environments", Cluster{}.CreateClusterEnvironment).Methods("POST")
	router.HandleFunc("/api/v1/cluster/environments/{name}", Cluster{}.ClusterEnvironment).Methods("GET")
	router.HandleFunc("/api/v1/cluster/environments/{name}/log", Cluster{}.ClusterEnvironmentLog).Methods("GET")
	router.HandleFunc("/api/v1/cluster/environments/{name}", Cluster{}.DeleteClusterEnvironment).Methods("DELETE")
	router.HandleFunc("/api/v1/cluster/environments/{name}/clone", Cluster{}.CloneClusterEnvironment).Methods("POST")
	router.HandleFunc("/api/v1/cluster/environments/{name}/renew", Cluster{}.RenewClusterEnvironment).Methods("POST")
	router.HandleFunc("/api/v1/cluster/tasks", Cluster{}.ClusterTasks).Methods("GET")
	router.HandleFunc("/api/v1/cluster/tasks/{id}", Cluster{}.ClusterTask).Methods("GET")
	router.HandleFunc("/api/v1/cluster/tasks/{id}", Cluster{}.DeleteClusterTask).Methods("DELETE")
	router.HandleFunc("/api/v1/cluster/templates", Cluster{}.Templates).Methods("GET")
	router.HandleFunc("/api/v1/cluster/images", Cluster{}.Images).Methods("GET")
	router.HandleFunc("/api/v1/cluster/secrets", Cluster{}.Secrets).Methods("GET")
	router.HandleFunc("/api/v1/cluster/node-tasks", Cluster{}.NodeTasks).Methods("GET")
	// Catalog copy replicates deploy keys, images and templates from one or
	// more nodes to another; the whole selection runs as one ct- cluster task.
	router.HandleFunc("/api/v1/cluster/catalog/copy", Cluster{}.CatalogCopy).Methods("POST")
	router.HandleFunc("/api/v1/cluster/instances", Cluster{}.CreateInstance).Methods("POST")
	router.HandleFunc("/api/v1/cluster/networks", Cluster{}.CreateNetwork).Methods("POST")
	router.HandleFunc("/api/v1/cluster/health", Cluster{}.Health).Methods("GET")
	// Generic passthrough for node API writes/reads that have no typed
	// manager endpoint. The dedicated WebSocket routes are registered before
	// this one and keep their own handler.
	router.HandleFunc("/api/v1/nodes/{node}/proxy/{rest:.*}", Cluster{}.Proxy).
		Methods("GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS")
}

// CanReadCluster reports whether an authenticated identity has general
// cluster read access. Password guests are viewers. Resource-only tokens
// never inherit their owner's general access.
func CanReadCluster(user schema.User) bool {
	return HasAnyScope(user, service.ScopeClusterR, service.ScopeClusterRW)
}

func clusterAccessAllowed(w http.ResponseWriter, r *http.Request) bool {
	_, ok := authorizeCluster(w, r)
	return ok
}

// authorizeCluster lets a typed handler opt into the resource scopes that may
// use it. The node registry and other cluster-wide writes stay closed to
// resource-only tokens. Handlers enforce object-level ownership restrictions.
// Read-only cluster views are available to resource-scoped tokens so the
// owner-admin pages can list nodes, datastores and tasks they may act on.
func prepareClusterRequest(w http.ResponseWriter, r *http.Request) {
	// Every cluster response is user-scoped and must never be cached by an
	// intermediary. The request id is echoed to the caller and recorded by the
	// server audit middleware, which is what lets manager and node records be
	// correlated.
	requestID := strings.TrimSpace(r.Header.Get("X-LightStar-Request-Id"))
	if requestID == "" {
		requestID = libstar.GenUUID()
	}
	r.Header.Set("X-LightStar-Request-Id", requestID)
	w.Header().Set("X-LightStar-Request-Id", requestID)
	w.Header().Set("Cache-Control", "no-store")
}

func authorizeCluster(w http.ResponseWriter, r *http.Request, resourceScopes ...string) (schema.User, bool) {
	prepareClusterRequest(w, r)
	user, ok := GetUser(r)
	if !ok {
		ErrorJson(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return schema.User{}, false
	}
	read := r.Method == http.MethodGet || r.Method == http.MethodHead
	if user.Token != "" {
		if (read && CanReadCluster(user)) || HasScope(user, service.ScopeClusterRW) {
			return user, true
		}
		required := service.ScopeClusterRW
		if read {
			required = service.ScopeClusterR + " or " + required
		}
		if len(resourceScopes) > 0 && HasAnyScope(user, resourceScopes...) {
			return user, true
		}
		if len(resourceScopes) == 0 && read && hasManagerResourceScope(user) {
			return user, true
		}
		if len(resourceScopes) > 0 {
			required = strings.Join(resourceScopes, " or ") + " or " + required
		}
		ErrorJson(w, http.StatusForbidden, "forbidden", required+" scope required")
		return schema.User{}, false
	}
	if IsAdmin(user) || read {
		return user, true
	}
	ErrorJson(w, http.StatusForbidden, "forbidden",
		"administrator or cluster:rw access required")
	return schema.User{}, false
}

// clusterOwnerVisible enforces manager-side guest ownership for password
// sessions. Manager admin/guest accounts are independent of node accounts:
// administrators see every guest, a guest session sees only guests whose
// metadata owner is its PolarStar username, and token identities stay governed
// by their cluster scopes. Node-local ownership rules are not consulted.
func clusterOwnerVisible(user schema.User, owner string) bool {
	if isManagerAdmin(user) || (user.Token != "" && len(user.Scopes) == 0) {
		return true
	}
	return user.Type == "guest" && user.Name != "" && normalizeResourceOwner(owner) == user.Name
}

// filterClusterOwnedGuests applies the manager guest view to an aggregated
// page. It keeps metadata totals coherent because it runs before pagination.
// errClusterOwnerStore reports a manager that has no ownership ledger
// initialized (the node role, or a test fixture).
var errClusterOwnerStore = errors.New("cluster owner ledger is not available")

// clusterOwnerStore returns the manager-local ownership ledger. It is nil on
// the node role and in tests that do not install one.
func clusterOwnerStore() *service.ClusterOwners {
	return service.SERVICE.ClusterOwners
}

// clusterOwnerFor returns the manager-local owner of one guest. Ownership is
// recorded by PolarStar only; the value the node keeps in its own automation
// metadata is LightStar-local state and is not consulted.
func clusterOwnerFor(node, uuid string) string {
	store := clusterOwnerStore()
	if store == nil || strings.TrimSpace(uuid) == "" {
		return ""
	}
	if record, ok := store.Get(node, uuid); ok {
		return record.Owner
	}
	return ""
}

// Manager resource kinds share the same persisted owner ledger. The node
// value is the registered node name, or PolarStar for manager-owned records.
const (
	clusterResourceNode      = "node"
	clusterResourceInstance  = "instance"
	clusterResourceNetwork   = "network"
	clusterResourceDatastore = "datastore"
	clusterResourceTemplate  = "template"
	clusterResourceImage     = "image"
	clusterResourceSecret    = "secret"
)

func clusterResourceOwner(kind, node, id, fallback string) string {
	if store := clusterOwnerStore(); store != nil {
		if record, ok := store.GetResource(kind, node, id); ok {
			return normalizeResourceOwner(record.Owner)
		}
	}
	return normalizeResourceOwner(fallback)
}

func clusterResourcePublic(kind, node, id string, fallback bool) bool {
	if store := clusterOwnerStore(); store != nil {
		if record, ok := store.GetResource(kind, node, id); ok {
			return record.Public
		}
	}
	return fallback
}

func clusterResourceVisible(user schema.User, owner string) bool {
	if isManagerAdmin(user) {
		return true
	}
	// Keep compatibility for synthetic/legacy token identities that carry no
	// scopes. Real manager tokens always carry a scope and are owner-scoped.
	if user.Token != "" && len(user.Scopes) == 0 {
		return true
	}
	return user.Name != "" && normalizeResourceOwner(owner) == user.Name
}

func clusterResourceVisibleWithPublic(user schema.User, owner string, public bool) bool {
	return isManagerAdmin(user) || public || (user.Token != "" && len(user.Scopes) == 0) ||
		(user.Name != "" && normalizeResourceOwner(owner) == user.Name)
}

func clusterResourceAllowed(w http.ResponseWriter, r *http.Request, kind, node, id, fallback string) (schema.User, bool) {
	user, ok := GetUser(r)
	if !ok {
		ErrorJson(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return schema.User{}, false
	}
	owner := clusterResourceOwner(kind, node, id, fallback)
	public := clusterResourcePublic(kind, node, id, false)
	if !clusterResourceVisibleWithPublic(user, owner, public) ||
		(r.Method != http.MethodGet && r.Method != http.MethodHead && !clusterResourceVisible(user, owner)) {
		ErrorJson(w, http.StatusNotFound, "resource_not_found", "resource not found")
		return schema.User{}, false
	}
	return user, true
}

func setClusterResourceOwner(kind, node, id, name, owner, actor string) {
	setClusterResourceOwnerVisibility(kind, node, id, name, owner, false, actor)
}

func setClusterResourceOwnerVisibility(kind, node, id, name, owner string, public bool, actor string) {
	if store := clusterOwnerStore(); store != nil {
		if err := store.SetResourceVisibility(kind, node, id, name, owner, public, actor); err != nil {
			libstar.Warn("cluster resource owner %s/%s/%s: %s", kind, node, id, err)
		}
	}
}

func clearClusterResourceOwner(kind, node, id string) {
	if store := clusterOwnerStore(); store != nil {
		if err := store.SetResource(kind, node, id, "", "", ""); err != nil {
			libstar.Warn("cluster resource owner delete %s/%s/%s: %s", kind, node, id, err)
		}
	}
}

func clusterNodeVisible(user schema.User, node schema.ClusterNode) bool {
	// Node metadata is shared placement context for owner-scoped resource
	// managers (catalog/image/guest/network); node mutation still requires a
	// cluster scope and the node owner checks. Manager guest password sessions
	// are owner-scoped self-service identities and may read node information
	// (list/detail/facts) even for admin-private nodes; node writes and the
	// node service-token metadata stay denied.
	if hasManagerResourceScope(user) || isManagerGuestSession(user) {
		return true
	}
	node.Owner = clusterResourceOwner(clusterResourceNode, node.Name, node.Name, node.Owner)
	node.Public = clusterResourcePublic(clusterResourceNode, node.Name, node.Name, node.Public)
	return clusterResourceVisibleWithPublic(user, node.Owner, node.Public)
}

// clusterNodePlacementVisible is the read-only node list used by placement
// pickers (environment wizard, catalog add/distribute, catalog copy targets).
// A manager guest password session needs node names/state to choose a target
// for its own resources even when the node is admin-owned/private; node detail,
// token metadata and node writes keep the stricter clusterNodeVisible rule.
func clusterNodePlacementVisible(user schema.User, node schema.ClusterNode) bool {
	return clusterNodeVisible(user, node) || isManagerGuestSession(user)
}

func clusterNodeAllowed(w http.ResponseWriter, r *http.Request, name string) bool {
	user, ok := GetUser(r)
	if !ok {
		ErrorJson(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return false
	}
	if name == schema.LocalNodeName {
		if !localNodeEnabled {
			ErrorJson(w, http.StatusNotFound, "node_not_found", "node not found")
			return false
		}
		if !clusterNodeVisible(user, schema.ClusterNode{Name: name}) {
			ErrorJson(w, http.StatusNotFound, "node_not_found", "node not found")
			return false
		}
		return true
	}
	node, exists := service.SERVICE.Cluster.Get(name)
	if !exists || !clusterNodeVisible(user, node) {
		ErrorJson(w, http.StatusNotFound, "node_not_found", "node not found")
		return false
	}
	return true
}

func requestedOwner(user schema.User, requested string) (string, error) {
	owner := strings.TrimSpace(requested)
	if !isManagerAdmin(user) || owner == "" {
		owner = user.Name
	}
	if owner == "" {
		return "", errors.New("owner is required")
	}
	if _, exists := service.SERVICE.Users.Get(owner); !exists {
		return "", errors.New("owner must be a PolarStar user")
	}
	return owner, nil
}

// clusterInstanceNodeOwner reads the effective owner of one guest from the
// node when the manager ledger has no record. The node federation response
// carries the automation metadata owner (environment-created guests rely on
// it); applyClusterOwner still lets a manager assignment win.
func clusterInstanceNodeOwner(ctx context.Context, nodeName, id string) string {
	node, ok := service.SERVICE.Cluster.Get(strings.TrimSpace(nodeName))
	if !ok {
		return ""
	}
	instance, err := readNodeInstance(ctx, node, strings.TrimSpace(id), clusterReadTimeout)
	if err != nil {
		return ""
	}
	return normalizeResourceOwner(instance.Owner)
}

// applyClusterOwner overlays the manager ledger on the node-reported guest.
// When the ledger has no record (for example a guest created by an older
// environment task), the node automation metadata is the fallback; an empty
// owner still normalizes to admin.
func applyClusterOwner(node string, inst *schema.Instance) {
	if inst == nil {
		return
	}
	if store := clusterOwnerStore(); store != nil {
		if record, ok := store.GetResource(clusterResourceInstance, node, inst.UUID); ok {
			inst.Owner, inst.Public = normalizeResourceOwner(record.Owner), record.Public
			return
		}
	}
	inst.Owner = normalizeResourceOwner(inst.Owner)
}

// clusterOwnerStoreSet records one ownership assignment (or clears it when
// owner is empty) without contacting the node.
func clusterOwnerStoreSet(node string, inst schema.Instance, owner, actor string) error {
	store := clusterOwnerStore()
	if store == nil {
		return errClusterOwnerStore
	}
	return store.Set(node, inst.UUID, inst.Name, owner, actor)
}

func filterClusterOwnedGuests(items []schema.ClusterInstance, user schema.User) []schema.ClusterInstance {
	if isManagerAdmin(user) || (user.Token != "" && len(user.Scopes) == 0) {
		return items
	}
	out := make([]schema.ClusterInstance, 0, len(items))
	for _, item := range items {
		if clusterResourceVisibleWithPublic(user, item.Owner, item.Public) {
			out = append(out, item)
		}
	}
	return out
}

// clusterGuestReadable checks one node-scoped guest read for an owner-scoped
// guest session. Administrators and token identities skip the extra node read.
func clusterGuestReadable(w http.ResponseWriter, r *http.Request, node schema.ClusterNode, id string) bool {
	user, ok := GetUser(r)
	if !ok {
		ErrorJson(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return false
	}
	if isManagerAdmin(user) || (user.Token != "" && len(user.Scopes) == 0) {
		return true
	}
	instance, err := readNodeInstance(r.Context(), node, id, clusterReadTimeout)
	if err != nil {
		writeInstanceLookupError(w, err)
		return false
	}
	if !clusterResourceVisibleWithPublic(user, instance.Owner, instance.Public) {
		ErrorJson(w, http.StatusNotFound, "instance_not_found", "instance not found")
		return false
	}
	return true
}

func sanitizeNode(node schema.ClusterNode) schema.ClusterNode {
	node.Token = ""
	node.Password = ""
	return node
}

func (Cluster) ListNodes(w http.ResponseWriter, r *http.Request) {
	if !clusterAccessAllowed(w, r) {
		return
	}
	user, _ := GetUser(r)
	items := make([]schema.ClusterNode, 0, 8)
	if localNodeEnabled {
		local := localNodeView()
		if clusterNodePlacementVisible(user, local) {
			items = append(items, local)
		}
	}
	for _, node := range service.SERVICE.Cluster.List() {
		if clusterNodePlacementVisible(user, node) {
			items = append(items, sanitizeNode(node))
		}
	}
	list := schema.ListNode{Items: items}
	list.Metadata.Size = len(items)
	list.Metadata.Total = len(items)
	ResponseJson(w, list)
}

func (Cluster) AddNode(w http.ResponseWriter, r *http.Request) {
	if !clusterAccessAllowed(w, r) {
		return
	}
	data := schema.ClusterNode{}
	if err := GetData(r, &data); err != nil {
		ErrorJson(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	user, _ := GetUser(r)
	owner, err := requestedOwner(user, data.Owner)
	if err != nil {
		ErrorJson(w, http.StatusUnprocessableEntity, "unknown_owner", err.Error())
		return
	}
	data.Owner = owner
	if err := service.SERVICE.Cluster.Add(data); err != nil {
		ErrorJson(w, http.StatusBadRequest, "invalid_node", err.Error())
		return
	}
	node, err := refreshNode(data.Name)
	if err != nil {
		node, _ = service.SERVICE.Cluster.Get(data.Name)
	}
	// The probe reveals the node's stable identity. If the same node was
	// already registered under another name/address, undo this registration
	// and report which entry owns it.
	if node.NodeID != "" {
		for _, other := range service.SERVICE.Cluster.List() {
			if other.Name != node.Name && other.NodeID == node.NodeID {
				_ = service.SERVICE.Cluster.Del(node.Name)
				ErrorJson(w, http.StatusConflict, "node_duplicate",
					fmt.Sprintf("node is already registered as %q", other.Name))
				return
			}
		}
	}
	w.WriteHeader(http.StatusCreated)
	ResponseJson(w, sanitizeNode(node))
}

func (Cluster) GetNode(w http.ResponseWriter, r *http.Request) {
	if !clusterAccessAllowed(w, r) {
		return
	}
	name, _ := GetArg(r, "node")
	if name == schema.LocalNodeName {
		if !localNodeEnabled {
			ErrorJson(w, http.StatusNotFound, "node_not_found", "node not found")
			return
		}
		ResponseJson(w, localNodeView())
		return
	}
	node, ok := service.SERVICE.Cluster.Get(name)
	if !ok {
		ErrorJson(w, http.StatusNotFound, "node_not_found", "node not found")
		return
	}
	user, _ := GetUser(r)
	if !clusterNodeVisible(user, node) {
		ErrorJson(w, http.StatusNotFound, "node_not_found", "node not found")
		return
	}
	ResponseJson(w, sanitizeNode(node))
}

func (Cluster) PatchNode(w http.ResponseWriter, r *http.Request) {
	if !clusterAccessAllowed(w, r) {
		return
	}
	name, _ := GetArg(r, "node")
	current, exists := service.SERVICE.Cluster.Get(name)
	user, _ := GetUser(r)
	if exists && !clusterNodeVisible(user, current) {
		ErrorJson(w, http.StatusNotFound, "node_not_found", "node not found")
		return
	}
	// Pointer fields make "explicit false" representable for flags such as
	// insecure; absent fields keep their stored values.
	patch := struct {
		URL      string            `json:"url"`
		Token    string            `json:"token"`
		TokenID  string            `json:"tokenId"`
		Labels   map[string]string `json:"labels"`
		Insecure *bool             `json:"insecure"`
		AuthType string            `json:"authType"`
		Username string            `json:"username"`
		Password string            `json:"password"`
		Role     string            `json:"role"`
		Tenant   string            `json:"tenant"`
		Capacity *struct {
			CPU     *int    `json:"cpu"`
			MemMiB  *uint64 `json:"memMiB"`
			DiskGiB *uint64 `json:"diskGiB"`
		} `json:"capacity"`
		Reserved *struct {
			CPU     *int    `json:"cpu"`
			MemMiB  *uint64 `json:"memMiB"`
			DiskGiB *uint64 `json:"diskGiB"`
		} `json:"reserved"`
	}{}
	if err := GetData(r, &patch); err != nil {
		ErrorJson(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	update := schema.ClusterNode{
		URL:      patch.URL,
		Token:    patch.Token,
		TokenID:  patch.TokenID,
		Labels:   patch.Labels,
		AuthType: patch.AuthType,
		Username: patch.Username,
		Password: patch.Password,
		Role:     patch.Role,
		Tenant:   patch.Tenant,
	}
	if patch.Capacity != nil || patch.Reserved != nil {
		if patch.Capacity != nil {
			merged := current.Capacity
			if patch.Capacity.CPU != nil {
				merged.CPU = *patch.Capacity.CPU
			}
			if patch.Capacity.MemMiB != nil {
				merged.MemMiB = *patch.Capacity.MemMiB
			}
			if patch.Capacity.DiskGiB != nil {
				merged.DiskGiB = *patch.Capacity.DiskGiB
			}
			update.Capacity = merged
		}
		if patch.Reserved != nil {
			merged := current.Reserved
			if patch.Reserved.CPU != nil {
				merged.CPU = *patch.Reserved.CPU
			}
			if patch.Reserved.MemMiB != nil {
				merged.MemMiB = *patch.Reserved.MemMiB
			}
			if patch.Reserved.DiskGiB != nil {
				merged.DiskGiB = *patch.Reserved.DiskGiB
			}
			update.Reserved = merged
		}
	}
	if err := service.SERVICE.Cluster.Update(name, update); err != nil {
		ErrorJson(w, http.StatusBadRequest, "invalid_node", err.Error())
		return
	}
	if patch.Insecure != nil {
		if err := service.SERVICE.Cluster.SetInsecure(name, *patch.Insecure); err != nil {
			ErrorJson(w, http.StatusBadRequest, "invalid_node", err.Error())
			return
		}
	}
	node, err := refreshNode(name)
	if err != nil {
		node, _ = service.SERVICE.Cluster.Get(name)
	}
	clusterCache.invalidateNode(name)
	ResponseJson(w, sanitizeNode(node))
}

func (Cluster) DeleteNode(w http.ResponseWriter, r *http.Request) {
	if !clusterAccessAllowed(w, r) {
		return
	}
	name, _ := GetArg(r, "node")
	if !clusterNodeAllowed(w, r, name) {
		return
	}
	force := isTruthy(r.URL.Query().Get("force"))
	if !force {
		if node, ok := service.SERVICE.Cluster.Get(name); ok && node.Instances != nil && node.Instances.Total > 0 {
			ErrorJson(w, http.StatusConflict, "node_has_instances",
				"node still reports instances; pass ?force=true to unregister without touching them")
			return
		}
	}
	if err := service.SERVICE.Cluster.Del(name); err != nil {
		ErrorJson(w, http.StatusBadRequest, "invalid_node", err.Error())
		return
	}
	clusterCache.invalidateNode(name)
	ResponseMsg(w, 0, "success")
}

func (Cluster) ProbeNode(w http.ResponseWriter, r *http.Request) {
	if !clusterAccessAllowed(w, r) {
		return
	}
	name, _ := GetArg(r, "node")
	if !clusterNodeAllowed(w, r, name) {
		return
	}
	if name == schema.LocalNodeName {
		if !localNodeEnabled {
			ErrorJson(w, http.StatusNotFound, "node_not_found", "node not found")
			return
		}
		ResponseJson(w, localNodeView())
		return
	}
	node, err := refreshNode(name)
	if err != nil {
		if errors.Is(err, errClusterNodeNotFound) {
			ErrorJson(w, http.StatusNotFound, "node_not_found", "node not found")
			return
		}
		ErrorJson(w, http.StatusBadGateway, "node_error", err.Error())
		return
	}
	ResponseJson(w, sanitizeNode(node))
}

func (Cluster) NodeFacts(w http.ResponseWriter, r *http.Request) {
	if !clusterAccessAllowed(w, r) {
		return
	}
	name, _ := GetArg(r, "node")
	if !clusterNodeAllowed(w, r, name) {
		return
	}
	include := strings.TrimSpace(r.URL.Query().Get("include"))
	fresh := isTruthy(r.URL.Query().Get("fresh"))
	timeout := queryTimeout(r, clusterReadTimeout)
	if name == schema.LocalNodeName {
		if !localNodeEnabled {
			ErrorJson(w, http.StatusNotFound, "node_not_found", "node not found")
			return
		}
		facts := collectLocalFactsWithOptions(include, fresh)
		facts.FetchedAt = time.Now().Format(time.RFC3339)
		facts.Transport = "local"
		facts.AgeMs = factsAgeMs(facts.CollectedAt)
		ResponseJson(w, facts)
		return
	}
	node, ok := service.SERVICE.Cluster.Get(name)
	if !ok {
		ErrorJson(w, http.StatusNotFound, "node_not_found", "node not found")
		return
	}
	facts := schema.NodeFacts{}
	query := url.Values{}
	if include != "" {
		query.Set("include", include)
	}
	if fresh {
		query.Set("fresh", "true")
	}
	path := "/api/v1/node/facts"
	if encoded := query.Encode(); encoded != "" {
		path += "?" + encoded
	}
	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()
	if err := nodeRequestJSONContext(ctx, node, http.MethodGet, path, nil, &facts, timeout); err != nil {
		code, message, _ := probeFailure(err)
		ErrorJson(w, http.StatusBadGateway, code, message)
		return
	}
	facts.Node = name
	facts.FetchedAt = time.Now().Format(time.RFC3339)
	facts.Transport = "http"
	facts.AgeMs = factsAgeMs(facts.CollectedAt)
	ResponseJson(w, facts)
}

func isTruthy(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

func queryTimeout(r *http.Request, fallback time.Duration) time.Duration {
	if raw := strings.TrimSpace(r.URL.Query().Get("timeoutMs")); raw != "" {
		if value, err := strconv.Atoi(raw); err == nil && value > 0 {
			if value > 10000 {
				value = 10000
			}
			return time.Duration(value) * time.Millisecond
		}
	}
	return fallback
}

func factsAgeMs(collectedAt string) int64 {
	at, err := time.Parse(time.RFC3339, collectedAt)
	if err != nil {
		return 0
	}
	age := time.Since(at).Milliseconds()
	if age < 0 {
		return 0
	}
	return age
}

func (Cluster) Instances(w http.ResponseWriter, r *http.Request) {
	if _, ok := authorizeCluster(w, r, service.ScopeGuestRW); !ok {
		return
	}
	q := parseClusterQuery(r)
	items := make([]schema.ClusterInstance, 0, 64)
	var lock sync.Mutex
	results, errs := aggregateNodeRead(r, q,
		func() (int, error) {
			local := collectLocalInstances()
			lock.Lock()
			for _, item := range local.Items {
				items = append(items, schema.ClusterInstance{Node: schema.LocalNodeName, Instance: item})
			}
			lock.Unlock()
			return len(local.Items), nil
		},
		func(ctx context.Context, node schema.ClusterNode) (clusterNodeRead, error) {
			list := schema.ListInstance{}
			read, err := cachedNodeGetJSON(ctx, node, "/api/v1/node/instances",
				clusterInstancesTTL, q.timeout, q.fresh, &list)
			if err != nil {
				return clusterNodeRead{}, err
			}
			lock.Lock()
			for _, item := range list.Items {
				items = append(items, schema.ClusterInstance{Node: node.Name, Instance: item})
			}
			lock.Unlock()
			return clusterNodeRead{items: len(list.Items), cached: read.cached, stale: read.stale, capturedAt: read.capturedAt}, nil
		})
	if !q.partial && len(errs) > 0 {
		writeNodesUnavailable(w, errs)
		return
	}

	user, _ := GetUser(r)
	for i := range items {
		applyClusterOwner(items[i].Node, &items[i].Instance)
	}
	items = filterClusterOwnedGuests(items, user)
	items = filterClusterInstances(items, q.state)
	sortClusterList(items, q.sort,
		func(item schema.ClusterInstance) string { return item.Node },
		func(item schema.ClusterInstance) string { return item.Name },
		func(item schema.ClusterInstance) string { return item.CreatedAt })
	total := len(items)
	page := pageSlice(items, q.offset, q.limit)
	ResponseJson(w, schema.ListClusterInstance{
		Items:    page,
		Metadata: newClusterMeta(total, len(page), q.offset, results, errs),
		Errors:   errs,
	})
}

func (Cluster) Health(w http.ResponseWriter, r *http.Request) {
	if !clusterAccessAllowed(w, r) {
		return
	}
	user, _ := GetUser(r)
	items := make([]schema.ClusterNode, 0, 8)
	if localNodeEnabled {
		local := localNodeView()
		if clusterNodePlacementVisible(user, local) {
			items = append(items, local)
		}
	}
	for _, node := range service.SERVICE.Cluster.List() {
		if clusterNodePlacementVisible(user, node) {
			items = append(items, sanitizeNode(node))
		}
	}
	ResponseJson(w, schema.ClusterHealth{
		Nodes:       items,
		GeneratedAt: time.Now().Format(time.RFC3339),
	})
}

// localNodeView describes the manager's own node. It is always ready because
// the process answering the request is, by definition, alive.
func localNodeView() schema.ClusterNode {
	facts := collectLocalFacts()
	now := time.Now().Format(time.RFC3339)
	return schema.ClusterNode{
		Name:         schema.LocalNodeName,
		Status:       schema.NodeStatus{State: schema.NodeStateReady, LastSeenAt: now},
		Version:      facts.Version,
		Capabilities: facts.Capabilities,
		Instances:    &facts.Instances,
	}
}

// ---- probe helpers -------------------------------------------------------

type probeError struct {
	status   int
	nodeCode string // Original v1 code, e.g. log_not_found on a node that supports logs.
	code     string
	message  string
	legacy   bool
}

func (e *probeError) Error() string { return e.message }

func refreshNode(name string) (schema.ClusterNode, error) {
	node, ok := service.SERVICE.Cluster.Get(name)
	if !ok {
		return schema.ClusterNode{}, errClusterNodeNotFound
	}
	if node.Disabled {
		service.SERVICE.Cluster.SetStatus(name, schema.NodeStatus{
			State:   schema.NodeStateDisabled,
			Message: "disabled by administrator",
		})
		updated, _ := service.SERVICE.Cluster.Get(name)
		return updated, nil
	}
	previous := node.Status
	if node.AuthType == schema.NodeAuthLegacyBasic {
		return refreshLegacyNode(name, node, previous)
	}
	identity := schema.NodeIdentity{}
	if err := nodeGetJSON(node, "/api/v1/node/identity", &identity); err != nil {
		probe := asProbeError(err)
		if probe.legacy {
			now := time.Now().Format(time.RFC3339)
			service.SERVICE.Cluster.SetStatus(name, schema.NodeStatus{
				State:      schema.NodeStateLegacy,
				LastSeenAt: now,
				Message:    probe.message,
			})
			updated, _ := service.SERVICE.Cluster.Get(name)
			logProbeTransition(name, previous, updated.Status)
			return updated, nil
		}
		service.SERVICE.Cluster.ObserveFailure(name, probe.message)
		updated, _ := service.SERVICE.Cluster.Get(name)
		logProbeTransition(name, previous, updated.Status)
		return updated, nil
	}
	facts := schema.NodeFacts{}
	if err := nodeGetJSON(node, "/api/v1/node/facts", &facts); err != nil {
		probe := asProbeError(err)
		service.SERVICE.Cluster.ObserveFailure(name, "facts: "+probe.message)
		updated, _ := service.SERVICE.Cluster.Get(name)
		logProbeTransition(name, previous, updated.Status)
		return updated, nil
	}
	facts.Node = name
	facts.NodeID = identity.NodeID
	service.SERVICE.Cluster.SetNodeID(name, identity.NodeID)
	now := time.Now().Format(time.RFC3339)
	status := schema.NodeStatus{State: schema.NodeStateReady, LastSeenAt: now}
	service.SERVICE.Cluster.Observe(name, status, identity.Version, identity.Capabilities, &facts)
	updated, _ := service.SERVICE.Cluster.Get(name)
	logProbeTransition(name, previous, updated.Status)
	return updated, nil
}

// refreshLegacyNode probes a 2.0.1 node that only has the pre-federation API.
// It uses the configured Basic credentials and /api/health, which carries the
// version without requiring any node-scope token. Legacy nodes are read-only
// and do not participate in aggregated resource reads.
func refreshLegacyNode(name string, node schema.ClusterNode, previous schema.NodeStatus) (schema.ClusterNode, error) {
	health := struct {
		Status  string `json:"status"`
		Version string `json:"version"`
		Commit  string `json:"commit"`
	}{}
	err := nodeRequestJSON(node, http.MethodGet, "/api/health", nil, &health)
	if err != nil {
		probe := asProbeError(err)
		service.SERVICE.Cluster.ObserveFailure(name, "legacy health: "+probe.message)
		updated, _ := service.SERVICE.Cluster.Get(name)
		logProbeTransition(name, previous, updated.Status)
		return updated, nil
	}
	now := time.Now().Format(time.RFC3339)
	service.SERVICE.Cluster.SetStatus(name, schema.NodeStatus{
		State:      schema.NodeStateLegacy,
		LastSeenAt: now,
		Message:    "legacy_basic node; read-only proxy, upgrade to enable federation",
	})
	updated, _ := service.SERVICE.Cluster.Get(name)
	service.SERVICE.Cluster.ObserveVersion(updated.Name, schema.Version{Version: health.Version, Commit: health.Commit}, []string{"health"})
	updated, _ = service.SERVICE.Cluster.Get(name)
	logProbeTransition(name, previous, updated.Status)
	return updated, nil
}

// logProbeTransition records a node changing probe state. The UI and the node
// API carry the message as well, but operators watching container logs need
// the same event without opening the dashboard; repeated failures with the
// same state and message stay quiet to avoid a warning every probe interval.
func logProbeTransition(name string, previous, current schema.NodeStatus) {
	if previous.State == current.State && previous.Message == current.Message {
		return
	}
	switch current.State {
	case schema.NodeStateReady:
		libstar.Info("cluster probe %s recovered", name)
	case schema.NodeStateLegacy:
		libstar.Warn("cluster probe %s is legacy: %s", name, current.Message)
	default:
		libstar.Warn("cluster probe %s is %s: %s", name, current.State, current.Message)
	}
}

func fetchNodeFacts(node schema.ClusterNode) (schema.NodeFacts, error) {
	facts := schema.NodeFacts{}
	if err := nodeGetJSON(node, "/api/v1/node/facts", &facts); err != nil {
		return schema.NodeFacts{}, err
	}
	return facts, nil
}

func fetchNodeInstances(node schema.ClusterNode) (schema.ListInstance, error) {
	list := schema.ListInstance{}
	if err := nodeGetJSON(node, "/api/v1/node/instances", &list); err != nil {
		return schema.ListInstance{}, err
	}
	return list, nil
}

func nodeGetJSON(node schema.ClusterNode, path string, out interface{}) error {
	return nodeRequestJSON(node, http.MethodGet, path, nil, out)
}

// nodeRequestJSON calls one federation endpoint on a node. Reads use a short
// deadline; actions and deletes get a longer one because libvirt can take a few
// seconds to shut a guest down.
func nodeRequestJSON(node schema.ClusterNode, method, path string, body interface{}, out interface{}) error {
	timeout := clusterReadTimeout
	if method != http.MethodGet {
		timeout = clusterWriteTimeout
	}
	return nodeRequestJSONContext(context.Background(), node, method, path, body, out, timeout)
}

// nodeRequestJSONContext is nodeRequestJSON with an explicit parent context and
// deadline. Aggregated reads use it to carry the request context and the
// caller's timeoutMs.
func nodeRequestJSONContext(ctx context.Context, node schema.ClusterNode, method, path string,
	body interface{}, out interface{}, timeout time.Duration) error {
	var data []byte
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return &probeError{code: "node_error", message: err.Error()}
		}
		data = encoded
	}
	raw, err := nodeRequestRawContext(ctx, node, method, path, data, timeout)
	if err != nil {
		return err
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return &probeError{code: "node_error", message: "invalid node response: " + err.Error()}
	}
	return nil
}

// nodeRequestJSONLongContext is nodeRequestJSONContext with the long-call
// client. Used for environment creation.
func nodeRequestJSONLongContext(ctx context.Context, node schema.ClusterNode, method, path string,
	body interface{}, out interface{}, timeout time.Duration) error {
	var data []byte
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return &probeError{code: "node_error", message: err.Error()}
		}
		data = encoded
	}
	raw, err := nodeRequestRawLongContext(ctx, node, method, path, data, timeout)
	if err != nil {
		return err
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return &probeError{code: "node_error", message: "invalid node response: " + err.Error()}
	}
	return nil
}

// maxNodeResponseBytes bounds one federation response. The manager only reads
// summaries and lists, so a runaway node cannot exhaust its memory.
const maxNodeResponseBytes = 64 << 20

// nodeRequestRawContext performs the HTTP exchange and returns the response
// body. The shared client has no Timeout of its own; the deadline comes from
// timeout (or the caller's context when timeout <= 0).
func nodeRequestRawContext(ctx context.Context, node schema.ClusterNode, method, path string,
	body []byte, timeout time.Duration) ([]byte, error) {
	client, err := clusterHTTPClientFor(node)
	if err != nil {
		return nil, &probeError{code: "node_unavailable", message: err.Error()}
	}
	return nodeRequestRawWithClient(ctx, node, client, method, path, body, timeout)
}

// nodeRequestRawLongContext is the same exchange with a client that does not
// impose the 60s response-header deadline. Environment creation can run a git
// preflight, clone a disk and wait for cloud-init, so the normal fetch deadline
// would cut a legitimate request.
func nodeRequestRawLongContext(ctx context.Context, node schema.ClusterNode, method, path string,
	body []byte, timeout time.Duration) ([]byte, error) {
	client, err := clusterHTTPClientLongFor(node)
	if err != nil {
		return nil, &probeError{code: "node_unavailable", message: err.Error()}
	}
	return nodeRequestRawWithClient(ctx, node, client, method, path, body, timeout)
}

func nodeRequestRawWithClient(ctx context.Context, node schema.ClusterNode, client *http.Client,
	method, path string, body []byte, timeout time.Duration) ([]byte, error) {
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	target := strings.TrimRight(node.URL, "/") + path
	req, err := http.NewRequestWithContext(ctx, method, target, reader)
	if err != nil {
		return nil, &probeError{code: "node_unavailable", message: err.Error()}
	}
	req.Header.Set("Authorization", nodeAuthorization(node))
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, classifyNetError(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		reply, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		probe := &probeError{status: resp.StatusCode}
		var envelope struct {
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		if json.Unmarshal(reply, &envelope) == nil {
			probe.nodeCode = envelope.Error.Code
		}
		switch resp.StatusCode {
		case http.StatusUnauthorized, http.StatusForbidden:
			probe.code = "node_auth"
			probe.message = fmt.Sprintf("node rejected the service token (HTTP %d): %.200s", resp.StatusCode, strings.TrimSpace(string(reply)))
		case http.StatusNotFound:
			if method == http.MethodGet {
				probe.code = "capability_missing"
				probe.legacy = true
				probe.message = "node does not expose the /api/v1/node federation surface (HTTP 404); upgrade the node"
			} else {
				probe.code = "node_error"
				probe.message = "node does not expose this operation (HTTP 404); upgrade the node"
			}
		case http.StatusServiceUnavailable:
			probe.code = "capability_missing"
			probe.message = "node is unavailable (HTTP 503)"
		default:
			probe.code = "node_error"
			probe.message = fmt.Sprintf("node returned HTTP %d: %.200s", resp.StatusCode, strings.TrimSpace(string(reply)))
		}
		return nil, probe
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxNodeResponseBytes))
	if err != nil {
		return nil, classifyNetError(err)
	}
	return data, nil
}

func clusterTransport(cfg *tls.Config, responseHeaderTimeout time.Duration) *http.Transport {
	return &http.Transport{
		// Node federation is a direct control-plane call; an ambient
		// HTTP_PROXY must not intercept it.
		Proxy:                 nil,
		DialContext:           (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          100,
		MaxIdleConnsPerHost:   8,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   5 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		// Proxy responses may be long-lived streams; the per-call context is
		// the real deadline, this only stops a stalled header exchange.
		ResponseHeaderTimeout: responseHeaderTimeout,
		TLSClientConfig:       cfg,
	}
}

// clusterHTTPClient returns the shared secure client.
func clusterHTTPClient() (*http.Client, error) {
	return clusterHTTPClientFor(schema.ClusterNode{})
}

// clusterHTTPClientFor returns a client whose TLS settings match one node.
func clusterHTTPClientFor(node schema.ClusterNode) (*http.Client, error) {
	clusterTLS.RLock()
	caFile, insecure := clusterTLS.caFile, clusterTLS.insecure
	clusterTLS.RUnlock()
	insecure = insecure || node.Insecure
	key := caFile + "|" + strconv.FormatBool(insecure)

	clusterHTTP.Lock()
	defer clusterHTTP.Unlock()
	if clusterHTTP.clients == nil {
		newClusterHTTPState()
	}
	if client, ok := clusterHTTP.clients[key]; ok {
		return client, clusterHTTP.errs[key]
	}
	cfg, err := buildClusterTLSConfig(caFile, insecure)
	if err != nil {
		clusterHTTP.errs[key] = err
		return nil, err
	}
	client := &http.Client{Transport: clusterTransport(cfg, 60*time.Second)}
	clusterHTTP.clients[key] = client
	clusterHTTP.errs[key] = nil
	return client, nil
}

// clusterHTTPClientLongFor returns a client for one long-running node call.
// It shares the TLS policy but deliberately has no response-header timeout;
// the per-call context still bounds the operation.
func clusterHTTPClientLongFor(node schema.ClusterNode) (*http.Client, error) {
	clusterTLS.RLock()
	caFile, insecure := clusterTLS.caFile, clusterTLS.insecure
	clusterTLS.RUnlock()
	insecure = insecure || node.Insecure
	cfg, err := buildClusterTLSConfig(caFile, insecure)
	if err != nil {
		return nil, err
	}
	return &http.Client{Transport: clusterTransport(cfg, 0)}, nil
}

func classifyNetError(err error) error {
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return &probeError{code: "node_timeout", message: err.Error()}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return &probeError{code: "node_timeout", message: err.Error()}
	}
	return &probeError{code: "node_unavailable", message: err.Error()}
}

func asProbeError(err error) *probeError {
	var probe *probeError
	if errors.As(err, &probe) {
		return probe
	}
	return &probeError{code: "node_error", message: err.Error()}
}

// probeFailure maps a probe error to the aggregated-read error vocabulary.
func probeFailure(err error) (code, message string, retryable bool) {
	probe := asProbeError(err)
	switch probe.code {
	case "node_timeout":
		return "node_timeout", probe.message, true
	case "node_auth":
		return "node_auth", probe.message, false
	case "capability_missing":
		return "capability_missing", probe.message, false
	case "node_error":
		return "node_error", probe.message, true
	default:
		return "node_unavailable", probe.message, true
	}
}

func clusterResult(node, result string, items int, start time.Time, message string) schema.ClusterNodeResult {
	value := schema.ClusterNodeResult{
		Node:      node,
		Result:    result,
		LatencyMs: time.Since(start).Milliseconds(),
		Items:     items,
	}
	if message != "" && result != "ok" {
		value.Error = message
	}
	return value
}

func clusterError(node, code, message string, retryable bool) schema.ClusterError {
	return schema.ClusterError{Node: node, Code: code, Message: message, Retryable: retryable}
}

// ---- query helpers -------------------------------------------------------

func pagination(r *http.Request) (limit, offset int) {
	limit = 100
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if value, err := strconv.Atoi(raw); err == nil && value > 0 {
			limit = value
			if limit > 1000 {
				limit = 1000
			}
		}
	}
	if raw := r.URL.Query().Get("offset"); raw != "" {
		if value, err := strconv.Atoi(raw); err == nil && value > 0 {
			offset = value
		}
	}
	return
}

func nodeFilter(r *http.Request) []string {
	values := r.URL.Query()["nodes"]
	if len(values) == 0 {
		if single := r.URL.Query().Get("node"); single != "" {
			values = []string{single}
		}
	}
	out := make([]string, 0, len(values))
	for _, value := range values {
		for _, name := range strings.Split(value, ",") {
			if name = strings.TrimSpace(name); name != "" {
				out = append(out, name)
			}
		}
	}
	return out
}

func selected(filter []string, name string) bool {
	if len(filter) == 0 {
		return true
	}
	for _, value := range filter {
		if value == name {
			return true
		}
	}
	return false
}

// clusterQuery is the parameter set shared by every aggregated read.
type clusterQuery struct {
	nodes   []string
	labels  map[string]string
	state   string
	sort    string
	fresh   bool
	partial bool
	timeout time.Duration
	limit   int
	offset  int
}

func parseClusterQuery(r *http.Request) clusterQuery {
	limit, offset := pagination(r)
	q := clusterQuery{
		nodes:   nodeFilter(r),
		labels:  nodeLabelFilter(r),
		state:   strings.TrimSpace(r.URL.Query().Get("state")),
		sort:    strings.TrimSpace(r.URL.Query().Get("sort")),
		partial: true,
		timeout: clusterReadTimeout,
		limit:   limit,
		offset:  offset,
	}
	switch strings.ToLower(strings.TrimSpace(r.URL.Query().Get("fresh"))) {
	case "1", "true", "yes":
		q.fresh = true
	}
	switch strings.ToLower(strings.TrimSpace(r.URL.Query().Get("partial"))) {
	case "0", "false", "no":
		q.partial = false
	}
	if raw := strings.TrimSpace(r.URL.Query().Get("timeoutMs")); raw != "" {
		if value, err := strconv.Atoi(raw); err == nil && value > 0 {
			if value > 10000 {
				value = 10000
			}
			q.timeout = time.Duration(value) * time.Millisecond
		}
	}
	return q
}

// nodeLabelFilter reads label selectors from ?label=k=v and the tenant alias.
func nodeLabelFilter(r *http.Request) map[string]string {
	out := make(map[string]string, 4)
	for _, raw := range r.URL.Query()["label"] {
		for _, part := range strings.Split(raw, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			if key, value, ok := strings.Cut(part, "="); ok {
				out[strings.TrimSpace(key)] = strings.TrimSpace(value)
			} else {
				out[part] = ""
			}
		}
	}
	if tenant := strings.TrimSpace(r.URL.Query().Get("tenant")); tenant != "" {
		out["tenant"] = tenant
	}
	return out
}

// nodeMatches applies the node filter and label selectors to one registry
// entry. The local in-process node has no labels, so a non-empty selector
// excludes it.
func nodeMatches(node schema.ClusterNode, q clusterQuery) bool {
	if len(q.nodes) > 0 && !selected(q.nodes, node.Name) {
		return false
	}
	for key, value := range q.labels {
		if value == "" {
			if _, ok := node.Labels[key]; !ok {
				return false
			}
			continue
		}
		if node.Labels[key] != value {
			return false
		}
	}
	return true
}

// writeNodesUnavailable answers partial=false when at least one node failed.
func writeNodesUnavailable(w http.ResponseWriter, errs []schema.ClusterError) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusServiceUnavailable)
	_ = json.NewEncoder(w).Encode(struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
		Errors []schema.ClusterError `json:"errors,omitempty"`
	}{
		Error: struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		}{Code: "nodes_unavailable", Message: "one or more nodes failed; retry with partial=true"},
		Errors: errs,
	})
}

// pageSlice applies limit/offset to any aggregated list.
func pageSlice[T any](items []T, offset, limit int) []T {
	if offset >= len(items) {
		return []T{}
	}
	end := offset + limit
	if end > len(items) {
		end = len(items)
	}
	return items[offset:end]
}

// clusterLess implements the deterministic sort order: primary key first, then
// node name and resource name as tie-breakers so the same input always yields
// the same output.
func clusterLess(order, nodeA, nameA, createdA, nodeB, nameB, createdB string) bool {
	desc := strings.HasPrefix(order, "-")
	key := strings.ToLower(strings.TrimPrefix(order, "-"))
	switch key {
	case "node":
		if nodeA != nodeB {
			if desc {
				return nodeA > nodeB
			}
			return nodeA < nodeB
		}
	case "name":
		if nameA != nameB {
			if desc {
				return nameA > nameB
			}
			return nameA < nameB
		}
	case "createdat":
		if createdA != createdB {
			if desc {
				return createdA > createdB
			}
			return createdA < createdB
		}
	}
	if nodeA != nodeB {
		return nodeA < nodeB
	}
	if nameA != nameB {
		return nameA < nameB
	}
	return createdA < createdB
}

func sortClusterList[T any](items []T, order string, nodeOf, nameOf, createdOf func(T) string) {
	sort.SliceStable(items, func(i, j int) bool {
		return clusterLess(order,
			nodeOf(items[i]), nameOf(items[i]), createdOf(items[i]),
			nodeOf(items[j]), nameOf(items[j]), createdOf(items[j]))
	})
}

func filterClusterInstances(items []schema.ClusterInstance, state string) []schema.ClusterInstance {
	if state == "" {
		return items
	}
	out := make([]schema.ClusterInstance, 0, len(items))
	for _, item := range items {
		if item.State == state {
			out = append(out, item)
		}
	}
	return out
}

// Lifecycle actions change manager-side state only: probe/fan-out keep
// running where the design allows, and P2 placement will consume drain.

func (Cluster) DrainNode(w http.ResponseWriter, r *http.Request) {
	Cluster{}.setLifecycle(w, r, "drain", true)
}

func (Cluster) UndrainNode(w http.ResponseWriter, r *http.Request) {
	Cluster{}.setLifecycle(w, r, "drain", false)
}

func (Cluster) MaintenanceNode(w http.ResponseWriter, r *http.Request) {
	enabled := true
	body := struct {
		Enabled *bool `json:"enabled"`
	}{}
	if err := GetData(r, &body); err == nil && body.Enabled != nil {
		enabled = *body.Enabled
	}
	Cluster{}.setLifecycle(w, r, "maintenance", enabled)
}

func (Cluster) QuarantineNode(w http.ResponseWriter, r *http.Request) {
	Cluster{}.setLifecycle(w, r, "quarantine", true)
}

func (Cluster) ReleaseNode(w http.ResponseWriter, r *http.Request) {
	Cluster{}.setLifecycle(w, r, "quarantine", false)
}

func (Cluster) setLifecycle(w http.ResponseWriter, r *http.Request, action string, enabled bool) {
	if !clusterAccessAllowed(w, r) {
		return
	}
	name, _ := GetArg(r, "node")
	if !clusterNodeAllowed(w, r, name) {
		return
	}
	if err := service.SERVICE.Cluster.SetLifecycle(name, action, enabled); err != nil {
		ErrorJson(w, http.StatusBadRequest, "invalid_node", err.Error())
		return
	}
	clusterCache.invalidateNode(name)
	node, _ := service.SERVICE.Cluster.Get(name)
	ResponseJson(w, sanitizeNode(node))
}

// ---- guest / network / datastore management ------------------------------

// clusterTargetNode resolves the node that owns an operation. Instance and
// network actions always name a node; silently picking one would be ambiguous
// because names are node-scoped.
func clusterTargetNode(w http.ResponseWriter, r *http.Request, name string) (schema.ClusterNode, bool) {
	name = strings.TrimSpace(name)
	if name == "" {
		name = strings.TrimSpace(r.URL.Query().Get("node"))
	}
	if name == "" {
		ErrorJson(w, http.StatusBadRequest, "ambiguous_node", "node is required for this operation")
		return schema.ClusterNode{}, false
	}
	if name == schema.LocalNodeName {
		if !localNodeEnabled {
			ErrorJson(w, http.StatusNotFound, "node_not_found", "node not found")
			return schema.ClusterNode{}, false
		}
		return schema.ClusterNode{Name: schema.LocalNodeName}, true
	}
	node, ok := service.SERVICE.Cluster.Get(name)
	if !ok {
		ErrorJson(w, http.StatusNotFound, "node_not_found", "node not found")
		return schema.ClusterNode{}, false
	}
	if node.Disabled {
		ErrorJson(w, http.StatusConflict, "node_disabled", "node is disabled")
		return schema.ClusterNode{}, false
	}
	if node.Status.Quarantined || node.Status.State == schema.NodeStateQuarantined {
		ErrorJson(w, http.StatusConflict, "node_quarantined", "node is quarantined")
		return schema.ClusterNode{}, false
	}
	if (node.Status.Maintenance || node.Status.State == schema.NodeStateMaintenance) && r.Method != http.MethodGet && r.Method != http.MethodHead {
		ErrorJson(w, http.StatusConflict, "node_maintenance",
			"node is in maintenance; only lifecycle operations are allowed")
		return schema.ClusterNode{}, false
	}
	return node, true
}

// DisableNode parks a node: it stays registered but is skipped by the probe
// loop and aggregated reads until EnableNode. Idempotent on an already
// disabled node.
func (Cluster) DisableNode(w http.ResponseWriter, r *http.Request) {
	if !clusterAccessAllowed(w, r) {
		return
	}
	name, _ := GetArg(r, "node")
	if !clusterNodeAllowed(w, r, name) {
		return
	}
	if name == schema.LocalNodeName {
		ErrorJson(w, http.StatusBadRequest, "invalid_node", "the local node cannot be disabled")
		return
	}
	if err := service.SERVICE.Cluster.SetDisabled(name, true); err != nil {
		ErrorJson(w, http.StatusNotFound, "node_not_found", err.Error())
		return
	}
	node, _ := service.SERVICE.Cluster.Get(name)
	ResponseJson(w, sanitizeNode(node))
}

// EnableNode resumes a parked node and immediately re-probes it so the
// dashboard does not wait for the next background interval.
func (Cluster) EnableNode(w http.ResponseWriter, r *http.Request) {
	if !clusterAccessAllowed(w, r) {
		return
	}
	name, _ := GetArg(r, "node")
	if !clusterNodeAllowed(w, r, name) {
		return
	}
	if name == schema.LocalNodeName {
		ErrorJson(w, http.StatusBadRequest, "invalid_node", "the local node cannot be disabled")
		return
	}
	if err := service.SERVICE.Cluster.SetDisabled(name, false); err != nil {
		ErrorJson(w, http.StatusNotFound, "node_not_found", err.Error())
		return
	}
	node, err := refreshNode(name)
	if err != nil {
		node, _ = service.SERVICE.Cluster.Get(name)
	}
	ResponseJson(w, sanitizeNode(node))
}

func writeClusterOpError(w http.ResponseWriter, err error) {
	probe := asProbeError(err)
	status := http.StatusBadGateway
	code := "node_error"
	switch probe.code {
	case "node_auth":
		status, code = http.StatusBadGateway, "node_auth"
	case "node_unavailable":
		status, code = http.StatusServiceUnavailable, "node_unavailable"
	case "node_timeout":
		status, code = http.StatusGatewayTimeout, "node_timeout"
	case "capability_missing":
		status, code = http.StatusBadGateway, "capability_missing"
	}
	ErrorJson(w, status, code, probe.message)
}

// Instance returns one guest and the node that owns it. With ?node= it reads
// that node; without one it resolves the UUID across the cluster, as the
// design requires (a duplicate UUID is ambiguous and rejected).
func (Cluster) Instance(w http.ResponseWriter, r *http.Request) {
	user, ok := authorizeCluster(w, r, service.ScopeEnvRW, service.ScopeGuestRW)
	if !ok {
		return
	}
	id, _ := GetArg(r, "id")
	if needsEnvironmentGuest(user, r.Method) {
		if target, ok := requestedEnvironmentGuest(w, r, user, "", id, false); ok {
			enrichEnvironmentInstanceIP(target.node.Name, &target.guest)
			ResponseJson(w, schema.ClusterInstance{Node: target.node.Name, Instance: target.guest})
		}
		return
	}
	if name := strings.TrimSpace(r.URL.Query().Get("node")); name != "" {
		node, ok := clusterTargetNode(w, r, name)
		if !ok {
			return
		}
		instance, err := readNodeInstance(r.Context(), node, id, clusterReadTimeout)
		if err != nil {
			writeInstanceLookupError(w, err)
			return
		}
		enrichEnvironmentInstanceIP(node.Name, &instance)
		if !clusterResourceVisibleWithPublic(user, instance.Owner, instance.Public) {
			ErrorJson(w, http.StatusNotFound, "instance_not_found", "instance not found")
			return
		}
		ResponseJson(w, schema.ClusterInstance{Node: node.Name, Instance: instance})
		return
	}

	// Cross-node UUID resolution. UUIDs are expected to be globally unique;
	// names are node-scoped, so only UUID lookup is safe without ?node=.
	type hit struct {
		node     schema.ClusterNode
		instance schema.Instance
	}
	var mu sync.Mutex
	hits := make([]hit, 0, 2)
	failures := 0
	var wg sync.WaitGroup
	sem := make(chan struct{}, 8)
	localView := schema.ClusterNode{Name: schema.LocalNodeName}
	if localNodeEnabled {
		wg.Add(1)
		go func() {
			defer wg.Done()
			value, err := localInstanceGet(id)
			if err == nil {
				enrichEnvironmentInstanceIP(localView.Name, &value)
				mu.Lock()
				hits = append(hits, hit{node: localView, instance: value})
				mu.Unlock()
			}
		}()
	}
	for _, node := range service.SERVICE.Cluster.List() {
		if node.Disabled || node.Status.State == schema.NodeStateUnreachable ||
			node.Status.State == schema.NodeStateLegacy {
			continue
		}
		wg.Add(1)
		go func(node schema.ClusterNode) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			ctx, cancel := context.WithTimeout(r.Context(), clusterReadTimeout)
			defer cancel()
			instance, err := readNodeInstance(ctx, node, id, clusterReadTimeout)
			if err != nil {
				if probe := asProbeError(err); probe.status != http.StatusNotFound {
					mu.Lock()
					failures++
					mu.Unlock()
				}
				return
			}
			enrichEnvironmentInstanceIP(node.Name, &instance)
			mu.Lock()
			hits = append(hits, hit{node: node, instance: instance})
			mu.Unlock()
		}(node)
	}
	wg.Wait()
	if !(isManagerAdmin(user) || (user.Token != "" && len(user.Scopes) == 0)) {
		owned := make([]hit, 0, len(hits))
		for _, item := range hits {
			if clusterResourceVisibleWithPublic(user, item.instance.Owner, item.instance.Public) {
				owned = append(owned, item)
			}
		}
		hits = owned
	}
	switch {
	case len(hits) > 1:
		ErrorJson(w, http.StatusConflict, "ambiguous_uuid",
			"instance uuid exists on more than one node; pass ?node= to disambiguate")
	case len(hits) == 1:
		ResponseJson(w, schema.ClusterInstance{Node: hits[0].node.Name, Instance: hits[0].instance})
	case failures > 0:
		ErrorJson(w, http.StatusServiceUnavailable, "nodes_unavailable",
			"one or more nodes could not be read; retry or pass ?node=")
	default:
		ErrorJson(w, http.StatusNotFound, "instance_not_found", "instance not found on any node")
	}
}

// InstanceByName resolves a node-scoped guest name. Names are not globally
// unique, so ?node= is mandatory.
func (Cluster) InstanceByName(w http.ResponseWriter, r *http.Request) {
	user, ok := authorizeCluster(w, r, service.ScopeEnvRW, service.ScopeGuestRW)
	if !ok {
		return
	}
	id, _ := GetArg(r, "id")
	if strings.TrimSpace(r.URL.Query().Get("node")) == "" {
		ErrorJson(w, http.StatusConflict, "ambiguous_name",
			"guest names are node-scoped; pass ?node= to disambiguate")
		return
	}
	if needsEnvironmentGuest(user, r.Method) {
		if target, ok := requestedEnvironmentGuest(w, r, user, "", id, true); ok {
			enrichEnvironmentInstanceIP(target.node.Name, &target.guest)
			ResponseJson(w, schema.ClusterInstance{Node: target.node.Name, Instance: target.guest})
		}
		return
	}
	node, ok := clusterTargetNode(w, r, "")
	if !ok {
		return
	}
	instance, err := readNodeInstance(r.Context(), node, id, clusterReadTimeout)
	if err != nil {
		writeInstanceLookupError(w, err)
		return
	}
	enrichEnvironmentInstanceIP(node.Name, &instance)
	if !clusterResourceVisibleWithPublic(user, instance.Owner, instance.Public) {
		ErrorJson(w, http.StatusNotFound, "instance_not_found", "instance not found")
		return
	}
	ResponseJson(w, schema.ClusterInstance{Node: node.Name, Instance: instance})
}

// enrichEnvironmentInstanceIP fills the VXLAN interface address from the
// environment IP ledger. libvirt's interface XML carries the bridge but not the
// static guest address, so the manager supplies the address on detail reads.
func enrichEnvironmentInstanceIP(node string, instance *schema.Instance) {
	if instance == nil {
		return
	}
	for _, record := range clusterEnvironmentStore().List("") {
		for _, member := range record.Members {
			if member.IP == "" || (node != "" && member.Node != "" && member.Node != node) {
				continue
			}
			byUUID := member.Instance != "" && member.Instance == instance.UUID
			byName := member.InstanceName != "" && member.InstanceName == instance.Name
			if !byUUID && !byName {
				continue
			}
			bridges := make(map[string]bool)
			for _, network := range record.Networks {
				bridges[network.Bridge()] = true
				if network.Name != "" {
					bridges[network.Name] = true
				}
			}
			if record.SharedNetwork != "" {
				if shared, ok := clusterNetworkStore().Get(record.SharedNetwork); ok {
					network := clusterNetworkEnvironment(shared)
					bridges[network.Bridge()] = true
					if network.Name != "" {
						bridges[network.Name] = true
					}
				}
			}
			if len(bridges) == 0 {
				continue
			}
			for i := range instance.Interfaces {
				iface := &instance.Interfaces[i]
				if iface.IpAddr != "" {
					continue
				}
				if bridges[iface.Source] || bridges[iface.Network] {
					iface.IpAddr = member.IP
				}
			}
		}
	}
}

// readNodeInstance reads one guest from the local node or a remote node.
func readNodeInstance(ctx context.Context, node schema.ClusterNode, id string, timeout time.Duration) (schema.Instance, error) {
	if node.Name == schema.LocalNodeName {
		if !localNodeEnabled {
			return schema.Instance{}, &nodeNotFoundError{name: schema.LocalNodeName}
		}
		value, err := localInstanceGet(id)
		if err != nil {
			return schema.Instance{}, &nodeNotFoundError{name: id}
		}
		applyClusterOwner(node.Name, &value)
		return value, nil
	}
	instance := schema.Instance{}
	path := "/api/v1/node/instances/" + url.PathEscape(id)
	if err := nodeRequestJSONContext(ctx, node, http.MethodGet, path, nil, &instance, timeout); err != nil {
		if probe := asProbeError(err); probe.status == http.StatusNotFound &&
			node.Status.State != schema.NodeStateLegacy {
			return schema.Instance{}, &nodeNotFoundError{name: id}
		}
		return schema.Instance{}, err
	}
	applyClusterOwner(node.Name, &instance)
	return instance, nil
}

// writeInstanceLookupError maps a not-found federation response to the
// manager's instance_not_found vocabulary instead of the generic
// capability_missing used for old nodes.
func writeInstanceLookupError(w http.ResponseWriter, err error) {
	var missing *nodeNotFoundError
	if errors.As(err, &missing) {
		ErrorJson(w, http.StatusNotFound, "instance_not_found", missing.Error())
		return
	}
	if probe := asProbeError(err); probe.status == http.StatusNotFound {
		if probe.legacy {
			// An old node does not expose the federation surface at all; that
			// is a capability gap, not a missing guest.
			writeClusterOpError(w, err)
			return
		}
		ErrorJson(w, http.StatusNotFound, "instance_not_found", probe.message)
		return
	}
	writeClusterOpError(w, err)
}

// InstanceAction runs a power action on the guest's owning node.
func (Cluster) InstanceAction(w http.ResponseWriter, r *http.Request) {
	user, ok := authorizeClusterOwnerWrite(w, r, service.ScopeEnvRW, service.ScopeGuestRW)
	if !ok {
		return
	}
	id, _ := GetArg(r, "id")
	body := struct {
		Node   string `json:"node"`
		Action string `json:"action"`
	}{}
	if err := GetData(r, &body); err != nil {
		ErrorJson(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	if needsEnvironmentGuest(user, r.Method) && (!guestActionAllowed(body.Action) || body.Action == "undefine") {
		ErrorJson(w, http.StatusBadRequest, "unsupported_action", "expected a guest power action")
		return
	}
	node, target, ok := scopedGuestTarget(w, r, user, body.Node, id)
	if !ok {
		return
	}
	if node.Name == schema.LocalNodeName {
		dom, err := lookupGuest(id)
		if err != nil {
			ErrorJson(w, http.StatusNotFound, "instance_not_found", err.Error())
			return
		}
		defer dom.Free()
		if err := applyInstanceAction(dom, body.Action); err != nil {
			status, code := http.StatusInternalServerError, "instance_action_failed"
			if errors.Is(err, errUnsupportedAction) {
				status, code = http.StatusBadRequest, "unsupported_action"
			}
			ErrorJson(w, status, code, err.Error())
			return
		}
	} else {
		path := "/api/v1/node/instances/" + url.PathEscape(id) + "/action"
		if err := nodeRequestJSON(node, http.MethodPost, path,
			map[string]string{"action": body.Action}, nil); err != nil {
			if target != nil {
				writeEnvironmentGuestError(w, err)
			} else {
				writeClusterOpError(w, err)
			}
			return
		}
	}
	clusterCache.invalidateNode(node.Name)
	ResponseMsg(w, 0, "success")
}

// DeleteInstance removes an inactive guest from its owning node.
func (Cluster) DeleteInstance(w http.ResponseWriter, r *http.Request) {
	user, ok := authorizeClusterOwnerWrite(w, r, service.ScopeEnvRW, service.ScopeGuestRW)
	if !ok {
		return
	}
	id, _ := GetArg(r, "id")
	node, target, ok := scopedGuestTarget(w, r, user, "", id)
	if !ok {
		return
	}
	if node.Name == schema.LocalNodeName {
		status, err := localInstanceDelete(id)
		if err != nil {
			if status == 0 {
				status = http.StatusInternalServerError
			}
			ErrorJson(w, status, "instance_delete_failed", err.Error())
			return
		}
	} else {
		path := "/api/v1/node/instances/" + url.PathEscape(id)
		if err := nodeRequestJSON(node, http.MethodDelete, path, nil, nil); err != nil {
			if target != nil {
				writeEnvironmentGuestError(w, err)
			} else {
				writeClusterOpError(w, err)
			}
			return
		}
	}
	if target != nil {
		if err := target.markDeleted(); err != nil && !errors.Is(err, os.ErrNotExist) {
			ErrorJson(w, http.StatusInternalServerError, "environment_store", "guest removed but environment update failed")
			return
		}
	}
	if store := clusterOwnerStore(); store != nil {
		var err error
		if target != nil {
			// Del also matches names. Remove only this exact node and UUID.
			err = store.Set(node.Name, target.guest.UUID, "", "", "")
		} else {
			err = store.Del(node.Name, id)
		}
		if err != nil {
			libstar.Warn("cluster owner delete %s/%s: %s", node.Name, id, err)
		}
	}
	clusterCache.invalidateNode(node.Name)
	ResponseMsg(w, 0, "success")
}

// Networks aggregates virtual networks across nodes.
func (Cluster) Networks(w http.ResponseWriter, r *http.Request) {
	if _, ok := authorizeCluster(w, r, service.ScopeNetworkRW); !ok {
		return
	}
	q := parseClusterQuery(r)
	items := make([]schema.ClusterNetwork, 0, 32)
	var itemsLock sync.Mutex
	results, errs := aggregateNodeRead(r, q,
		func() (int, error) {
			list, err := localNetworkList()
			if err != nil {
				return 0, err
			}
			itemsLock.Lock()
			for _, item := range list.Items {
				items = append(items, schema.ClusterNetwork{Node: schema.LocalNodeName, Network: item})
			}
			itemsLock.Unlock()
			return len(list.Items), nil
		},
		func(ctx context.Context, node schema.ClusterNode) (clusterNodeRead, error) {
			list := schema.ListNetwork{}
			read, err := cachedNodeGetJSON(ctx, node, "/api/v1/node/networks",
				clusterNetworksTTL, q.timeout, q.fresh, &list)
			if err != nil {
				return clusterNodeRead{}, err
			}
			itemsLock.Lock()
			for _, item := range list.Items {
				items = append(items, schema.ClusterNetwork{Node: node.Name, Network: item})
			}
			itemsLock.Unlock()
			return clusterNodeRead{items: len(list.Items), cached: read.cached, stale: read.stale, capturedAt: read.capturedAt}, nil
		})
	if !q.partial && len(errs) > 0 {
		writeNodesUnavailable(w, errs)
		return
	}
	user, _ := GetUser(r)
	owned := items[:0]
	for i := range items {
		item := &items[i]
		fallback := ""
		if item.Node == schema.LocalNodeName {
			fallback = item.Owner
		}
		item.Owner = clusterResourceOwner(clusterResourceNetwork, item.Node, item.Name, fallback)
		item.Public = clusterResourcePublic(clusterResourceNetwork, item.Node, item.Name, item.Public)
		item.Network.Owner = item.Owner
		item.Network.Public = item.Public
		if clusterResourceVisibleWithPublic(user, item.Owner, item.Public) {
			owned = append(owned, *item)
		}
	}
	items = owned
	for _, record := range clusterNetworkStore().List() {
		if len(q.nodes) > 0 && !selected(q.nodes, schema.ClusterManagerNode) {
			matched := false
			for _, segment := range record.Segments {
				if selected(q.nodes, segment.Node) {
					matched = true
					break
				}
			}
			if !matched {
				continue
			}
		}
		managed := clusterNetworkView(record)
		if clusterResourceVisibleWithPublic(user, managed.Owner, managed.Public) {
			items = append(items, managed)
		}
	}
	sortClusterList(items, q.sort,
		func(item schema.ClusterNetwork) string { return item.Node },
		func(item schema.ClusterNetwork) string { return item.Name },
		func(item schema.ClusterNetwork) string { return "" })
	total := len(items)
	page := pageSlice(items, q.offset, q.limit)
	ResponseJson(w, schema.ListClusterNetwork{
		Items:    page,
		Metadata: newClusterMeta(total, len(page), q.offset, results, errs),
		Errors:   errs,
	})
}

// NetworkAction starts, stops or removes one network on its owning node.
func (Cluster) NetworkAction(w http.ResponseWriter, r *http.Request) {
	if _, ok := authorizeCluster(w, r, service.ScopeNetworkRW); !ok {
		return
	}
	name, _ := GetArg(r, "name")
	body := struct {
		Node   string `json:"node"`
		Action string `json:"action"`
	}{}
	if err := GetData(r, &body); err != nil {
		ErrorJson(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	if _, managed := clusterNetworkStore().Get(name); managed &&
		(body.Node == "" || body.Node == schema.ClusterManagerNode) {
		record, _ := clusterNetworkStore().Get(name)
		if _, ok := clusterResourceAllowed(w, r, clusterResourceNetwork, schema.ClusterManagerNode, name, record.Owner); !ok {
			return
		}
		ErrorJson(w, http.StatusConflict, "unsupported_action",
			"manager-owned VXLAN networks have no start/stop action")
		return
	}
	node, ok := clusterTargetNode(w, r, body.Node)
	if !ok {
		return
	}
	if _, ok := clusterResourceAllowed(w, r, clusterResourceNetwork, node.Name, name, ""); !ok {
		return
	}
	if node.Name == schema.LocalNodeName {
		hyper, err := network.GetHyper()
		if err != nil {
			ErrorJson(w, http.StatusInternalServerError, "network_action_failed", err.Error())
			return
		}
		net, err := hyper.LookupNetwork(name)
		if err != nil {
			ErrorJson(w, http.StatusNotFound, "network_not_found", err.Error())
			return
		}
		defer net.Free()
		if err := applyNetworkAction(net, body.Action); err != nil {
			status, code := http.StatusInternalServerError, "network_action_failed"
			if errors.Is(err, errUnsupportedAction) {
				status, code = http.StatusBadRequest, "unsupported_action"
			}
			ErrorJson(w, status, code, err.Error())
			return
		}
	} else {
		path := "/api/v1/node/networks/" + url.PathEscape(name) + "/action"
		if err := nodeRequestJSON(node, http.MethodPost, path,
			map[string]string{"action": body.Action}, nil); err != nil {
			writeClusterOpError(w, err)
			return
		}
	}
	clusterCache.invalidateNode(node.Name)
	ResponseMsg(w, 0, "success")
}

// DeleteNetwork removes a virtual network from its owning node.
func (Cluster) DeleteNetwork(w http.ResponseWriter, r *http.Request) {
	if _, ok := authorizeCluster(w, r, service.ScopeNetworkRW); !ok {
		return
	}
	name, _ := GetArg(r, "name")
	nodeParam := strings.TrimSpace(r.URL.Query().Get("node"))
	if _, managed := clusterNetworkStore().Get(name); managed &&
		(nodeParam == "" || nodeParam == schema.ClusterManagerNode) {
		record, _ := clusterNetworkStore().Get(name)
		if _, ok := clusterResourceAllowed(w, r, clusterResourceNetwork, schema.ClusterManagerNode, name, record.Owner); !ok {
			return
		}
		if err := deleteClusterVXLANNetwork(name); err != nil {
			switch {
			case errors.Is(err, errClusterNetworkInUse):
				ErrorJson(w, http.StatusConflict, "network_in_use", err.Error())
			case errors.Is(err, os.ErrNotExist):
				ErrorJson(w, http.StatusNotFound, "not_found", "VXLAN network not found")
			default:
				ErrorJson(w, http.StatusBadGateway, "network_delete_failed", err.Error())
			}
			return
		}
		clearClusterResourceOwner(clusterResourceNetwork, schema.ClusterManagerNode, name)
		ResponseMsg(w, 0, "success")
		return
	}
	node, ok := clusterTargetNode(w, r, "")
	if !ok {
		return
	}
	if _, ok := clusterResourceAllowed(w, r, clusterResourceNetwork, node.Name, name, ""); !ok {
		return
	}
	if node.Name == schema.LocalNodeName {
		if err := localNetworkDelete(name); err != nil {
			ErrorJson(w, http.StatusInternalServerError, "network_delete_failed", err.Error())
			return
		}
	} else {
		path := "/api/v1/node/networks/" + url.PathEscape(name)
		if err := nodeRequestJSON(node, http.MethodDelete, path, nil, nil); err != nil {
			writeClusterOpError(w, err)
			return
		}
	}
	clearClusterResourceOwner(clusterResourceNetwork, node.Name, name)
	clusterCache.invalidateNode(node.Name)
	ResponseMsg(w, 0, "success")
}

// DeleteDatastore removes one datastore through the node that owns it. Like the
// guest and network deletes, the manager only forwards the operation with the
// stored service token; the node enforces the datastore write scope.
func (Cluster) DeleteDatastore(w http.ResponseWriter, r *http.Request) {
	if !clusterAccessAllowed(w, r) {
		return
	}
	name, _ := GetArg(r, "name")
	node, ok := clusterTargetNode(w, r, "")
	if !ok {
		return
	}
	if _, ok := clusterResourceAllowed(w, r, clusterResourceDatastore, node.Name, name, ""); !ok {
		return
	}
	if node.Name == schema.LocalNodeName {
		status, err := localDatastoreDelete(name)
		if err != nil {
			code := "datastore_delete_failed"
			if status == http.StatusNotFound {
				code = "datastore_not_found"
			}
			if status == 0 {
				status = http.StatusInternalServerError
			}
			ErrorJson(w, status, code, err.Error())
			return
		}
	} else {
		path := "/api/v1/node/datastores/" + url.PathEscape(name)
		if err := nodeRequestJSON(node, http.MethodDelete, path, nil, nil); err != nil {
			writeClusterOpError(w, err)
			return
		}
	}
	clearClusterResourceOwner(clusterResourceDatastore, node.Name, name)
	clusterCache.invalidateNode(node.Name)
	ResponseMsg(w, 0, "success")
}

// DeleteDatastoreVolume removes one volume through the node that owns the
// datastore. The node enforces the datastore write scope on the service token.
func (Cluster) DeleteDatastoreVolume(w http.ResponseWriter, r *http.Request) {
	if !clusterAccessAllowed(w, r) {
		return
	}
	store, _ := GetArg(r, "name")
	volume, _ := GetArg(r, "volume")
	directory := strings.TrimSpace(r.URL.Query().Get("directory"))
	node, ok := clusterTargetNode(w, r, "")
	if !ok {
		return
	}
	if _, ok := clusterResourceAllowed(w, r, clusterResourceDatastore, node.Name, store, ""); !ok {
		return
	}
	if node.Name == schema.LocalNodeName {
		var status int
		var err error
		if directory != "" {
			status, err = localDirectoryVolumeDelete(store, directory, volume)
		} else {
			status, err = localVolumeDelete(store, volume)
		}
		if err != nil {
			code := "volume_delete_failed"
			switch status {
			case http.StatusNotFound:
				code = "volume_not_found"
			case http.StatusConflict:
				code = "volume_in_use"
			}
			if status == 0 {
				status = http.StatusInternalServerError
			}
			ErrorJson(w, status, code, err.Error())
			return
		}
	} else {
		path := "/api/v1/node/datastores/" + url.PathEscape(store) +
			"/volumes/" + url.PathEscape(volume)
		if directory != "" {
			path += "?directory=" + url.QueryEscape(directory)
		}
		if err := nodeRequestJSON(node, http.MethodDelete, path, nil, nil); err != nil {
			writeClusterOpError(w, err)
			return
		}
	}
	clusterCache.invalidateNode(node.Name)
	ResponseMsg(w, 0, "success")
}

// Datastores aggregates datastores across nodes.
func (Cluster) Datastores(w http.ResponseWriter, r *http.Request) {
	if !clusterAccessAllowed(w, r) {
		return
	}
	q := parseClusterQuery(r)
	items := make([]schema.ClusterDataStore, 0, 32)
	var itemsLock sync.Mutex
	results, errs := aggregateNodeRead(r, q,
		func() (int, error) {
			list, err := localDatastoreList()
			if err != nil {
				return 0, err
			}
			itemsLock.Lock()
			for _, item := range list.Items {
				items = append(items, schema.ClusterDataStore{Node: schema.LocalNodeName, DataStore: item})
			}
			itemsLock.Unlock()
			return len(list.Items), nil
		},
		func(ctx context.Context, node schema.ClusterNode) (clusterNodeRead, error) {
			list := schema.ListDataStore{}
			read, err := cachedNodeGetJSON(ctx, node, "/api/v1/node/datastores",
				clusterDatastoresTTL, q.timeout, q.fresh, &list)
			if err != nil {
				return clusterNodeRead{}, err
			}
			itemsLock.Lock()
			for _, item := range list.Items {
				items = append(items, schema.ClusterDataStore{Node: node.Name, DataStore: item})
			}
			itemsLock.Unlock()
			return clusterNodeRead{items: len(list.Items), cached: read.cached, stale: read.stale, capturedAt: read.capturedAt}, nil
		})
	if !q.partial && len(errs) > 0 {
		writeNodesUnavailable(w, errs)
		return
	}
	user, _ := GetUser(r)
	owned := items[:0]
	for i := range items {
		item := &items[i]
		item.Owner = clusterResourceOwner(clusterResourceDatastore, item.Node, item.Name, "")
		item.Public = clusterResourcePublic(clusterResourceDatastore, item.Node, item.Name, item.Public)
		item.DataStore.Owner = item.Owner
		item.DataStore.Public = item.Public
		if clusterResourceVisibleWithPublic(user, item.Owner, item.Public) {
			owned = append(owned, *item)
		}
	}
	items = owned
	sortClusterList(items, q.sort,
		func(item schema.ClusterDataStore) string { return item.Node },
		func(item schema.ClusterDataStore) string { return item.Name },
		func(item schema.ClusterDataStore) string { return "" })
	total := len(items)
	page := pageSlice(items, q.offset, q.limit)
	ResponseJson(w, schema.ListClusterDataStore{
		Items:    page,
		Metadata: newClusterMeta(total, len(page), q.offset, results, errs),
		Errors:   errs,
	})
}

// clusterNodeRead is one node's contribution to an aggregated read, including
// how it was served from the manager cache.
type clusterNodeRead struct {
	items      int
	cached     bool
	stale      bool
	capturedAt time.Time
}

// aggregateNodeRead runs one local and several remote reads and returns the
// per-node outcomes plus errors. Callbacks append to their captured item slice.
// Each remote read gets the request context and the caller's timeoutMs, so a
// slow node cannot exceed the agreed budget.
func aggregateNodeRead(r *http.Request, q clusterQuery, local func() (int, error),
	remote func(context.Context, schema.ClusterNode) (clusterNodeRead, error)) ([]schema.ClusterNodeResult, []schema.ClusterError) {
	results := make([]schema.ClusterNodeResult, 0, 8)
	errs := make([]schema.ClusterError, 0, 4)
	localView := schema.ClusterNode{Name: schema.LocalNodeName}
	if localNodeEnabled && nodeMatches(localView, q) {
		start := time.Now()
		count, err := local()
		if err != nil {
			results = append(results, clusterResult(schema.LocalNodeName, "error", 0, start, err.Error()))
			errs = append(errs, clusterError(schema.LocalNodeName, "node_error", err.Error(), true))
		} else {
			results = append(results, clusterResult(schema.LocalNodeName, "ok", count, start, ""))
		}
	}
	nodes := service.SERVICE.Cluster.List()
	sem := make(chan struct{}, 8)
	var wg sync.WaitGroup
	var lock sync.Mutex
	for _, node := range nodes {
		if node.Disabled || !nodeMatches(node, q) {
			continue
		}
		wg.Add(1)
		go func(node schema.ClusterNode) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			start := time.Now()
			if node.Status.Quarantined || node.Status.State == schema.NodeStateQuarantined {
				failure := clusterResult(node.Name, "unreachable", 0, start, "node_quarantined")
				failure.LastSuccessAt = node.Status.LastSeenAt
				lock.Lock()
				results = append(results, failure)
				errs = append(errs, clusterError(node.Name, "node_quarantined", "node is quarantined", false))
				lock.Unlock()
				return
			}
			if node.Status.State == schema.NodeStateUnreachable {
				failure := clusterResult(node.Name, "unreachable", 0, start, "node_unavailable")
				failure.LastSuccessAt = node.Status.LastSeenAt
				lock.Lock()
				results = append(results, failure)
				errs = append(errs, clusterError(node.Name, "node_unavailable", "node is unreachable", true))
				lock.Unlock()
				return
			}
			if node.Status.State == schema.NodeStateLegacy {
				failure := clusterResult(node.Name, "legacy", 0, start, "capability_missing")
				failure.LastSuccessAt = node.Status.LastSeenAt
				lock.Lock()
				results = append(results, failure)
				errs = append(errs, clusterError(node.Name, "capability_missing", "node does not support this resource; upgrade it", false))
				lock.Unlock()
				return
			}
			ctx, cancel := context.WithTimeout(r.Context(), q.timeout)
			read, err := remote(ctx, node)
			cancel()
			if err != nil {
				code, message, retryable := probeFailure(err)
				failure := clusterResult(node.Name, code, 0, start, message)
				failure.LastSuccessAt = node.Status.LastSeenAt
				lock.Lock()
				results = append(results, failure)
				errs = append(errs, clusterError(node.Name, code, message, retryable))
				lock.Unlock()
				return
			}
			ok := clusterResult(node.Name, "ok", read.items, start, "")
			ok.LastSuccessAt = node.Status.LastSeenAt
			ok.Cached, ok.Stale = read.cached, read.stale
			if !read.capturedAt.IsZero() {
				ok.CapturedAt = read.capturedAt.Format(time.RFC3339)
			}
			lock.Lock()
			results = append(results, ok)
			lock.Unlock()
		}(node)
	}
	wg.Wait()
	sort.SliceStable(results, func(i, j int) bool { return results[i].Node < results[j].Node })
	return results, errs
}

func newClusterMeta(total, size, offset int, results []schema.ClusterNodeResult, errs []schema.ClusterError) schema.ClusterMeta {
	meta := schema.ClusterMeta{
		MetaData:    schema.MetaData{Total: total, Size: size, Offset: offset},
		Partial:     len(errs) > 0,
		GeneratedAt: time.Now().Format(time.RFC3339),
		Nodes:       results,
	}
	hits, misses := 0, 0
	for _, result := range results {
		if result.Result != "ok" || result.Node == schema.LocalNodeName {
			continue
		}
		if result.Cached {
			hits++
		} else {
			misses++
		}
		if result.Stale {
			meta.Stale = true
			meta.StaleNodes = append(meta.StaleNodes, result.Node)
		}
	}
	switch {
	case hits > 0 && misses == 0:
		meta.Cache = "hit"
	case hits > 0:
		meta.Cache = "mixed"
	case misses > 0:
		meta.Cache = "miss"
	}
	return meta
}

// Environments aggregates automation environments across nodes.
func (Cluster) Environments(w http.ResponseWriter, r *http.Request) {
	user, ok := authorizeCluster(w, r, service.ScopeEnvRW)
	if !ok {
		return
	}
	q := parseClusterQuery(r)
	items := make([]schema.ClusterEnvironment, 0, 32)
	// A scoped runner only needs its manager records. Avoid fetching node
	// environments or revealing unrelated totals in the per-node metadata.
	if !CanReadCluster(user) {
		for _, record := range clusterEnvironmentStore().List(user.Name) {
			item := managedClusterEnvironmentItem(record)
			items = append(items, item)
		}
		writeClusterEnvironments(w, q, items, nil, nil)
		return
	}
	var itemsLock sync.Mutex
	results, errs := aggregateNodeRead(r, q,
		func() (int, error) {
			if service.SERVICE.Environments == nil {
				return 0, nil
			}
			list := service.SERVICE.Environments.List("")
			itemsLock.Lock()
			for _, item := range list {
				items = append(items, schema.ClusterEnvironment{Node: schema.LocalNodeName, Environment: item})
			}
			itemsLock.Unlock()
			return len(list), nil
		},
		func(ctx context.Context, node schema.ClusterNode) (clusterNodeRead, error) {
			list := schema.ListEnvironment{}
			read, err := cachedNodeGetJSON(ctx, node, "/api/v1/node/environments",
				clusterCatalogTTL, q.timeout, q.fresh, &list)
			if err != nil {
				return clusterNodeRead{}, err
			}
			itemsLock.Lock()
			for _, item := range list.Items {
				items = append(items, schema.ClusterEnvironment{Node: node.Name, Environment: item})
			}
			itemsLock.Unlock()
			return clusterNodeRead{items: len(list.Items), cached: read.cached, stale: read.stale, capturedAt: read.capturedAt}, nil
		})
	if !q.partial && len(errs) > 0 {
		writeNodesUnavailable(w, errs)
		return
	}
	items = mergeManagedClusterEnvironments(items)
	owned := make([]schema.ClusterEnvironment, 0, len(items))
	for _, item := range items {
		if clusterResourceVisible(user, item.Owner) {
			owned = append(owned, item)
		}
	}
	items = owned
	writeClusterEnvironments(w, q, items, results, errs)
}

func writeClusterEnvironments(w http.ResponseWriter, q clusterQuery, items []schema.ClusterEnvironment,
	results []schema.ClusterNodeResult, errs []schema.ClusterError) {
	if len(q.nodes) != 0 {
		filtered := items[:0]
		for _, item := range items {
			include := selected(q.nodes, item.Node)
			for _, member := range item.Members {
				include = include || selected(q.nodes, member.Node)
			}
			if include {
				filtered = append(filtered, item)
			}
		}
		items = filtered
	}
	sortClusterList(items, q.sort,
		func(item schema.ClusterEnvironment) string { return item.Node },
		func(item schema.ClusterEnvironment) string { return item.Name },
		func(item schema.ClusterEnvironment) string { return item.CreatedAt })
	total := len(items)
	page := pageSlice(items, q.offset, q.limit)
	ResponseJson(w, schema.ListClusterEnvironment{
		Items:    page,
		Metadata: newClusterMeta(total, len(page), q.offset, results, errs),
		Errors:   errs,
	})
}

// Templates aggregates the template catalog across nodes.
func (Cluster) Templates(w http.ResponseWriter, r *http.Request) {
	if _, ok := authorizeCluster(w, r, service.ScopeCatalogR, service.ScopeCatalogRW); !ok {
		return
	}
	q := parseClusterQuery(r)
	items := make([]schema.ClusterTemplate, 0, 32)
	var itemsLock sync.Mutex
	results, errs := aggregateNodeRead(r, q,
		func() (int, error) {
			list := localCatalogTemplates()
			itemsLock.Lock()
			for _, item := range list.Items {
				items = append(items, schema.ClusterTemplate{Node: schema.LocalNodeName, Template: item})
			}
			itemsLock.Unlock()
			return len(list.Items), nil
		},
		func(ctx context.Context, node schema.ClusterNode) (clusterNodeRead, error) {
			list := schema.ListTemplate{}
			read, err := cachedNodeGetJSON(ctx, node, "/api/v1/node/templates",
				clusterCatalogTTL, q.timeout, q.fresh, &list)
			if err != nil {
				return clusterNodeRead{}, err
			}
			itemsLock.Lock()
			for _, item := range list.Items {
				items = append(items, schema.ClusterTemplate{Node: node.Name, Template: item})
			}
			itemsLock.Unlock()
			return clusterNodeRead{items: len(list.Items), cached: read.cached, stale: read.stale, capturedAt: read.capturedAt}, nil
		})
	if !q.partial && len(errs) > 0 {
		writeNodesUnavailable(w, errs)
		return
	}
	user, _ := GetUser(r)
	owned := items[:0]
	for i := range items {
		item := &items[i]
		fallback := ""
		if item.Node == schema.LocalNodeName {
			fallback = item.Owner
		}
		item.Owner = clusterResourceOwner(clusterResourceTemplate, item.Node, item.Name, fallback)
		item.Public = clusterResourcePublic(clusterResourceTemplate, item.Node, item.Name, item.Public)
		item.Template.Owner = item.Owner
		item.Template.Public = item.Public
		if clusterResourceVisibleWithPublic(user, item.Owner, item.Public) {
			owned = append(owned, *item)
		}
	}
	items = owned
	sortClusterList(items, q.sort,
		func(item schema.ClusterTemplate) string { return item.Node },
		func(item schema.ClusterTemplate) string { return item.Name },
		func(item schema.ClusterTemplate) string { return "" })
	total := len(items)
	page := pageSlice(items, q.offset, q.limit)
	ResponseJson(w, schema.ListClusterTemplate{
		Items:    page,
		Metadata: newClusterMeta(total, len(page), q.offset, results, errs),
		Errors:   errs,
	})
}

// Images aggregates the image catalog across nodes.
func (Cluster) Images(w http.ResponseWriter, r *http.Request) {
	if _, ok := authorizeCluster(w, r, service.ScopeCatalogR, service.ScopeCatalogRW,
		service.ScopeImageR, service.ScopeImageRW); !ok {
		return
	}
	q := parseClusterQuery(r)
	items := make([]schema.ClusterImage, 0, 32)
	var itemsLock sync.Mutex
	results, errs := aggregateNodeRead(r, q,
		func() (int, error) {
			list := localCatalogImages()
			itemsLock.Lock()
			for _, item := range list.Items {
				items = append(items, schema.ClusterImage{Node: schema.LocalNodeName, Image: item})
			}
			itemsLock.Unlock()
			return len(list.Items), nil
		},
		func(ctx context.Context, node schema.ClusterNode) (clusterNodeRead, error) {
			list := schema.ListImage{}
			read, err := cachedNodeGetJSON(ctx, node, "/api/v1/node/images",
				clusterCatalogTTL, q.timeout, q.fresh, &list)
			if err != nil {
				return clusterNodeRead{}, err
			}
			itemsLock.Lock()
			for _, item := range list.Items {
				items = append(items, schema.ClusterImage{Node: node.Name, Image: item})
			}
			itemsLock.Unlock()
			return clusterNodeRead{items: len(list.Items), cached: read.cached, stale: read.stale, capturedAt: read.capturedAt}, nil
		})
	if !q.partial && len(errs) > 0 {
		writeNodesUnavailable(w, errs)
		return
	}
	user, _ := GetUser(r)
	owned := items[:0]
	for i := range items {
		item := &items[i]
		fallback := ""
		if item.Node == schema.LocalNodeName {
			fallback = item.Owner
		}
		item.Owner = clusterResourceOwner(clusterResourceImage, item.Node, item.Name, fallback)
		item.Public = clusterResourcePublic(clusterResourceImage, item.Node, item.Name, item.Public)
		item.Image.Owner = item.Owner
		item.Image.Public = item.Public
		if clusterResourceVisibleWithPublic(user, item.Owner, item.Public) {
			owned = append(owned, *item)
		}
	}
	items = owned
	sortClusterList(items, q.sort,
		func(item schema.ClusterImage) string { return item.Node },
		func(item schema.ClusterImage) string { return item.Name },
		func(item schema.ClusterImage) string { return "" })
	total := len(items)
	page := pageSlice(items, q.offset, q.limit)
	ResponseJson(w, schema.ListClusterImage{
		Items:    page,
		Metadata: newClusterMeta(total, len(page), q.offset, results, errs),
		Errors:   errs,
	})
}

// Secrets aggregates deploy keys across nodes. The manager only exposes the
// public metadata the node API already returns; creating or deleting a key
// still targets the owning node.
func (Cluster) Secrets(w http.ResponseWriter, r *http.Request) {
	if _, ok := authorizeCluster(w, r, service.ScopeCatalogR, service.ScopeCatalogRW); !ok {
		return
	}
	q := parseClusterQuery(r)
	items := make([]schema.ClusterSecret, 0, 32)
	var itemsLock sync.Mutex
	results, errs := aggregateNodeRead(r, q,
		func() (int, error) {
			itemsLock.Lock()
			defer itemsLock.Unlock()
			if service.SERVICE.Secrets != nil {
				for _, item := range service.SERVICE.Secrets.List() {
					items = append(items, schema.ClusterSecret{Node: schema.LocalNodeName, Secret: item})
				}
			}
			return len(items), nil
		},
		func(ctx context.Context, node schema.ClusterNode) (clusterNodeRead, error) {
			list := schema.ListSecret{}
			read, err := cachedNodeGetJSON(ctx, node, "/api/v1/secret",
				clusterCatalogTTL, q.timeout, q.fresh, &list)
			if err != nil {
				return clusterNodeRead{}, err
			}
			itemsLock.Lock()
			for _, item := range list.Items {
				items = append(items, schema.ClusterSecret{Node: node.Name, Secret: item})
			}
			itemsLock.Unlock()
			return clusterNodeRead{items: len(list.Items), cached: read.cached, stale: read.stale, capturedAt: read.capturedAt}, nil
		})
	if !q.partial && len(errs) > 0 {
		writeNodesUnavailable(w, errs)
		return
	}
	user, _ := GetUser(r)
	owned := items[:0]
	for i := range items {
		item := &items[i]
		fallback := ""
		if item.Node == schema.LocalNodeName {
			fallback = item.Owner
		}
		item.Owner = clusterResourceOwner(clusterResourceSecret, item.Node, item.Name, fallback)
		item.Public = clusterResourcePublic(clusterResourceSecret, item.Node, item.Name, item.Public)
		item.Secret.Owner = item.Owner
		item.Secret.Public = item.Public
		if clusterResourceVisibleWithPublic(user, item.Owner, item.Public) {
			owned = append(owned, *item)
		}
	}
	items = owned
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].Node != items[j].Node {
			return items[i].Node < items[j].Node
		}
		return items[i].Name < items[j].Name
	})
	total := len(items)
	page := pageSlice(items, q.offset, q.limit)
	ResponseJson(w, schema.ListClusterSecret{
		Items: page, Metadata: newClusterMeta(total, len(page), q.offset, results, errs), Errors: errs,
	})
}

// NodeTasks aggregates node-local background tasks across nodes. Cluster
// tasks (ct-*) keep their own /api/v1/cluster/tasks endpoint.
func (Cluster) NodeTasks(w http.ResponseWriter, r *http.Request) {
	if !clusterAccessAllowed(w, r) {
		return
	}
	q := parseClusterQuery(r)
	items := make([]schema.ClusterNodeTask, 0, 32)
	var itemsLock sync.Mutex
	results, errs := aggregateNodeRead(r, q,
		func() (int, error) {
			list := task.List("")
			itemsLock.Lock()
			for _, item := range list {
				items = append(items, schema.ClusterNodeTask{Node: schema.LocalNodeName, Task: item})
			}
			itemsLock.Unlock()
			return len(list), nil
		},
		func(ctx context.Context, node schema.ClusterNode) (clusterNodeRead, error) {
			list := struct {
				Items []task.Task `json:"items"`
				Total int         `json:"total"`
			}{}
			read, err := cachedNodeGetJSON(ctx, node, "/api/v1/task",
				clusterCatalogTTL, q.timeout, q.fresh, &list)
			if err != nil {
				return clusterNodeRead{}, err
			}
			itemsLock.Lock()
			for _, item := range list.Items {
				items = append(items, schema.ClusterNodeTask{Node: node.Name, Task: item})
			}
			itemsLock.Unlock()
			return clusterNodeRead{items: len(list.Items), cached: read.cached, stale: read.stale, capturedAt: read.capturedAt}, nil
		})
	if !q.partial && len(errs) > 0 {
		writeNodesUnavailable(w, errs)
		return
	}
	user, _ := GetUser(r)
	owned := items[:0]
	for i := range items {
		item := &items[i]
		item.Owner = item.User
		if clusterResourceVisible(user, item.Owner) {
			owned = append(owned, *item)
		}
	}
	items = owned
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].Node != items[j].Node {
			return items[i].Node < items[j].Node
		}
		return items[i].CreatedAt > items[j].CreatedAt
	})
	total := len(items)
	page := pageSlice(items, q.offset, q.limit)
	ResponseJson(w, schema.ListClusterNodeTask{
		Items: page, Metadata: newClusterMeta(total, len(page), q.offset, results, errs), Errors: errs,
	})
}

// CreateInstance creates a guest on the selected node.
func (Cluster) CreateInstance(w http.ResponseWriter, r *http.Request) {
	if _, ok := authorizeCluster(w, r, service.ScopeGuestRW); !ok {
		return
	}
	body := schema.ClusterInstanceCreate{}
	if err := GetData(r, &body); err != nil {
		ErrorJson(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	node, ok := clusterTargetNode(w, r, body.Node)
	if !ok {
		return
	}
	user, _ := GetUser(r)
	owner, err := requestedOwner(user, body.Instance.Owner)
	if err != nil {
		ErrorJson(w, http.StatusUnprocessableEntity, "unknown_owner",
			err.Error())
		return
	}
	body.Instance.Owner = owner
	instance := schema.Instance{}
	if node.Name == schema.LocalNodeName {
		value, status, err := localCreateInstance(&body.Instance, owner)
		if err != nil {
			if status == 0 {
				status = http.StatusInternalServerError
			}
			ErrorJson(w, status, "instance_create_failed", err.Error())
			return
		}
		instance = value
	} else {
		if err := nodeRequestJSON(node, http.MethodPost, "/api/v1/node/instances", body.Instance, &instance); err != nil {
			writeClusterOpError(w, err)
			return
		}
	}
	// Ownership is manager-local: record it in PolarStar's ledger, never on the
	// node, so the assignment works for every node version.
	if err := clusterOwnerStoreSet(node.Name, instance, owner, user.Name); err != nil {
		libstar.Warn("cluster owner record %s/%s: %s", node.Name, instance.UUID, err)
	}
	applyClusterOwner(node.Name, &instance)
	clusterCache.invalidateNode(node.Name)
	w.WriteHeader(http.StatusCreated)
	ResponseJson(w, schema.ClusterInstance{Node: node.Name, Instance: instance})
}

// CreateNetwork creates a virtual network on the selected node.
func (Cluster) CreateNetwork(w http.ResponseWriter, r *http.Request) {
	if _, ok := authorizeCluster(w, r, service.ScopeNetworkRW); !ok {
		return
	}
	body := schema.ClusterNetworkCreate{}
	if err := GetData(r, &body); err != nil {
		ErrorJson(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	provider := strings.TrimSpace(body.Provider)
	if provider == "" && strings.EqualFold(strings.TrimSpace(body.Network.Mode), "vxlan") {
		provider = "vxlan-mesh"
	}
	if provider != "" {
		if provider != "vxlan-mesh" {
			ErrorJson(w, http.StatusUnprocessableEntity, "invalid_topology",
				"only the vxlan-mesh network provider is supported")
			return
		}
		body.Provider = provider
		user, _ := GetUser(r)
		owner, err := requestedOwner(user, body.Network.Owner)
		if err != nil {
			ErrorJson(w, http.StatusUnprocessableEntity, "unknown_owner", err.Error())
			return
		}
		body.Network.Owner = owner
		createClusterVXLANNetwork(w, body, user)
		return
	}
	node, ok := clusterTargetNode(w, r, body.Node)
	if !ok {
		return
	}
	user, _ := GetUser(r)
	owner, err := requestedOwner(user, body.Network.Owner)
	if err != nil {
		ErrorJson(w, http.StatusUnprocessableEntity, "unknown_owner", err.Error())
		return
	}
	body.Network.Owner = owner
	if node.Name == schema.LocalNodeName {
		status, err := createNetwork(body.Network)
		if err != nil {
			if status == 0 {
				status = http.StatusInternalServerError
			}
			ErrorJson(w, status, "network_create_failed", err.Error())
			return
		}
	} else {
		if err := nodeRequestJSON(node, http.MethodPost, "/api/v1/node/networks", body.Network, nil); err != nil {
			writeClusterOpError(w, err)
			return
		}
	}
	setClusterResourceOwner(clusterResourceNetwork, node.Name, body.Network.Name, body.Network.Name, owner, user.Name)
	clusterCache.invalidateNode(node.Name)
	w.WriteHeader(http.StatusCreated)
	ResponseJson(w, schema.ClusterNetwork{Node: node.Name, Owner: owner, Network: body.Network})
}
