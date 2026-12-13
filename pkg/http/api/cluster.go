package api

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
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
	defer clusterTLS.Unlock()
	clusterTLS.caFile = strings.TrimSpace(caFile)
	clusterTLS.insecure = insecure
}

// ClusterTLSConfig returns the TLS settings used for node federation calls.
// The WebSocket proxy builds its own dialer, so it shares this configuration
// instead of duplicating the CA/insecure flags.
func ClusterTLSConfig() *tls.Config {
	clusterTLS.RLock()
	defer clusterTLS.RUnlock()
	cfg := &tls.Config{MinVersion: tls.VersionTLS12}
	if clusterTLS.insecure {
		cfg.InsecureSkipVerify = true
	} else if clusterTLS.caFile != "" {
		data, err := os.ReadFile(clusterTLS.caFile)
		if err != nil {
			return cfg
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(data) {
			return cfg
		}
		cfg.RootCAs = pool
	}
	return cfg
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
	router.HandleFunc("/api/v1/nodes/{node}/facts", Cluster{}.NodeFacts).Methods("GET")
	router.HandleFunc("/api/v1/cluster/instances", Cluster{}.Instances).Methods("GET")
	router.HandleFunc("/api/v1/cluster/instances/{id}", Cluster{}.Instance).Methods("GET")
	router.HandleFunc("/api/v1/cluster/instances/{id}/action", Cluster{}.InstanceAction).Methods("POST")
	router.HandleFunc("/api/v1/cluster/instances/{id}", Cluster{}.DeleteInstance).Methods("DELETE")
	router.HandleFunc("/api/v1/cluster/networks", Cluster{}.Networks).Methods("GET")
	router.HandleFunc("/api/v1/cluster/instances/{id}/snapshots", Cluster{}.InstanceSnapshots).Methods("GET")
	router.HandleFunc("/api/v1/cluster/instances/{id}/usage", Cluster{}.InstanceUsage).Methods("GET")
	router.HandleFunc("/api/v1/cluster/instances/{id}/ssh", Cluster{}.InstanceSSH).Methods("GET")
	router.HandleFunc("/api/v1/cluster/networks/{name}/action", Cluster{}.NetworkAction).Methods("POST")
	router.HandleFunc("/api/v1/cluster/networks/{name}", Cluster{}.Network).Methods("GET")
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
	router.HandleFunc("/api/v1/cluster/templates", Cluster{}.Templates).Methods("GET")
	router.HandleFunc("/api/v1/cluster/images", Cluster{}.Images).Methods("GET")
	router.HandleFunc("/api/v1/cluster/instances", Cluster{}.CreateInstance).Methods("POST")
	router.HandleFunc("/api/v1/cluster/networks", Cluster{}.CreateNetwork).Methods("POST")
	router.HandleFunc("/api/v1/cluster/health", Cluster{}.Health).Methods("GET")
}

// clusterAdminAllowed accepts an administrator session or an admin token.
func clusterAdminAllowed(w http.ResponseWriter, r *http.Request) bool {
	user, ok := GetUser(r)
	if !ok {
		ErrorJson(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return false
	}
	if user.Token != "" {
		if HasScope(user, service.ScopeAdmin) {
			return true
		}
		ErrorJson(w, http.StatusForbidden, "forbidden", "administrator scope required")
		return false
	}
	if IsAdmin(user) {
		return true
	}
	ErrorJson(w, http.StatusForbidden, "forbidden", "administrator access required")
	return false
}

func sanitizeNode(node schema.ClusterNode) schema.ClusterNode {
	node.Token = ""
	return node
}

func (Cluster) ListNodes(w http.ResponseWriter, r *http.Request) {
	if !clusterAdminAllowed(w, r) {
		return
	}
	items := make([]schema.ClusterNode, 0, 8)
	if localNodeEnabled {
		items = append(items, localNodeView())
	}
	for _, node := range service.SERVICE.Cluster.List() {
		items = append(items, sanitizeNode(node))
	}
	list := schema.ListNode{Items: items}
	list.Metadata.Size = len(items)
	list.Metadata.Total = len(items)
	ResponseJson(w, list)
}

func (Cluster) AddNode(w http.ResponseWriter, r *http.Request) {
	if !clusterAdminAllowed(w, r) {
		return
	}
	data := schema.ClusterNode{}
	if err := GetData(r, &data); err != nil {
		ErrorJson(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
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
	if !clusterAdminAllowed(w, r) {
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
	ResponseJson(w, sanitizeNode(node))
}

func (Cluster) PatchNode(w http.ResponseWriter, r *http.Request) {
	if !clusterAdminAllowed(w, r) {
		return
	}
	name, _ := GetArg(r, "node")
	patch := schema.ClusterNode{}
	if err := GetData(r, &patch); err != nil {
		ErrorJson(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	if err := service.SERVICE.Cluster.Update(name, patch); err != nil {
		ErrorJson(w, http.StatusBadRequest, "invalid_node", err.Error())
		return
	}
	node, err := refreshNode(name)
	if err != nil {
		node, _ = service.SERVICE.Cluster.Get(name)
	}
	ResponseJson(w, sanitizeNode(node))
}

func (Cluster) DeleteNode(w http.ResponseWriter, r *http.Request) {
	if !clusterAdminAllowed(w, r) {
		return
	}
	name, _ := GetArg(r, "node")
	if err := service.SERVICE.Cluster.Del(name); err != nil {
		ErrorJson(w, http.StatusBadRequest, "invalid_node", err.Error())
		return
	}
	ResponseMsg(w, 0, "success")
}

func (Cluster) ProbeNode(w http.ResponseWriter, r *http.Request) {
	if !clusterAdminAllowed(w, r) {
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
	if !clusterAdminAllowed(w, r) {
		return
	}
	name, _ := GetArg(r, "node")
	if name == schema.LocalNodeName {
		if !localNodeEnabled {
			ErrorJson(w, http.StatusNotFound, "node_not_found", "node not found")
			return
		}
		ResponseJson(w, collectLocalFacts())
		return
	}
	node, ok := service.SERVICE.Cluster.Get(name)
	if !ok {
		ErrorJson(w, http.StatusNotFound, "node_not_found", "node not found")
		return
	}
	facts, err := fetchNodeFacts(node)
	if err != nil {
		code, message, retryable := probeFailure(err)
		_ = retryable
		ErrorJson(w, http.StatusBadGateway, code, message)
		return
	}
	facts.Node = name
	ResponseJson(w, facts)
}

func (Cluster) Instances(w http.ResponseWriter, r *http.Request) {
	if !clusterAdminAllowed(w, r) {
		return
	}
	limit, offset := pagination(r)
	filter := nodeFilter(r)
	items := make([]schema.ClusterInstance, 0, 64)
	results := make([]schema.ClusterNodeResult, 0, 8)
	errs := make([]schema.ClusterError, 0, 4)

	if localNodeEnabled && selected(filter, schema.LocalNodeName) {
		start := time.Now()
		local := collectLocalInstances()
		for _, item := range local.Items {
			items = append(items, schema.ClusterInstance{Node: schema.LocalNodeName, Instance: item})
		}
		results = append(results, clusterResult(schema.LocalNodeName, "ok", len(local.Items), start, ""))
	}

	nodes := service.SERVICE.Cluster.List()
	sem := make(chan struct{}, 8)
	var wg sync.WaitGroup
	var lock sync.Mutex
	for _, node := range nodes {
		if node.Disabled || !selected(filter, node.Name) {
			continue
		}
		wg.Add(1)
		go func(node schema.ClusterNode) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			start := time.Now()
			if node.Status.State == schema.NodeStateUnreachable {
				lock.Lock()
				results = append(results, clusterResult(node.Name, "unreachable", 0, start, "node_unavailable"))
				errs = append(errs, clusterError(node.Name, "node_unavailable", "node is unreachable", true))
				lock.Unlock()
				return
			}
			if node.Status.State == schema.NodeStateLegacy {
				lock.Lock()
				results = append(results, clusterResult(node.Name, "legacy", 0, start, "capability_missing"))
				errs = append(errs, clusterError(node.Name, "capability_missing", "node does not support facts; upgrade it", false))
				lock.Unlock()
				return
			}
			list, err := fetchNodeInstances(node)
			if err != nil {
				code, message, retryable := probeFailure(err)
				lock.Lock()
				results = append(results, clusterResult(node.Name, code, 0, start, message))
				errs = append(errs, clusterError(node.Name, code, message, retryable))
				lock.Unlock()
				return
			}
			lock.Lock()
			for _, item := range list.Items {
				items = append(items, schema.ClusterInstance{Node: node.Name, Instance: item})
			}
			results = append(results, clusterResult(node.Name, "ok", len(list.Items), start, ""))
			lock.Unlock()
		}(node)
	}
	wg.Wait()

	sort.SliceStable(items, func(i, j int) bool {
		if items[i].Node != items[j].Node {
			return items[i].Node < items[j].Node
		}
		return items[i].Name < items[j].Name
	})
	total := len(items)
	items = pageItems(items, offset, limit)
	meta := schema.ClusterMeta{
		MetaData:    schema.MetaData{Total: total, Size: len(items), Offset: offset},
		Partial:     len(errs) > 0,
		Stale:       false,
		GeneratedAt: time.Now().Format(time.RFC3339),
		Nodes:       results,
	}
	sort.SliceStable(meta.Nodes, func(i, j int) bool { return meta.Nodes[i].Node < meta.Nodes[j].Node })
	ResponseJson(w, schema.ListClusterInstance{Items: items, Metadata: meta, Errors: errs})
}

func (Cluster) Health(w http.ResponseWriter, r *http.Request) {
	if !clusterAdminAllowed(w, r) {
		return
	}
	items := make([]schema.ClusterNode, 0, 8)
	if localNodeEnabled {
		items = append(items, localNodeView())
	}
	for _, node := range service.SERVICE.Cluster.List() {
		items = append(items, sanitizeNode(node))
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
	status  int
	code    string
	message string
	legacy  bool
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
	client, err := clusterHTTPClient()
	if err != nil {
		return &probeError{code: "node_unavailable", message: err.Error()}
	}
	timeout := 2 * time.Second
	if method != http.MethodGet {
		timeout = 30 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return &probeError{code: "node_error", message: err.Error()}
		}
		reader = bytes.NewReader(data)
	}
	url := strings.TrimRight(node.URL, "/") + path
	req, err := http.NewRequestWithContext(ctx, method, url, reader)
	if err != nil {
		return &probeError{code: "node_unavailable", message: err.Error()}
	}
	req.Header.Set("Authorization", "Bearer "+node.Token)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := client.Do(req)
	if err != nil {
		return classifyNetError(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		probe := &probeError{status: resp.StatusCode}
		switch resp.StatusCode {
		case http.StatusUnauthorized, http.StatusForbidden:
			probe.code = "node_auth"
			probe.message = fmt.Sprintf("node rejected the service token (HTTP %d): %.200s", resp.StatusCode, strings.TrimSpace(string(body)))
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
			probe.message = fmt.Sprintf("node returned HTTP %d: %.200s", resp.StatusCode, strings.TrimSpace(string(body)))
		}
		return probe
	}
	if out == nil {
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return &probeError{code: "node_error", message: "invalid node response: " + err.Error()}
	}
	return nil
}

func clusterHTTPClient() (*http.Client, error) {
	clusterTLS.RLock()
	caFile := clusterTLS.caFile
	insecure := clusterTLS.insecure
	clusterTLS.RUnlock()
	cfg := &tls.Config{MinVersion: tls.VersionTLS12}
	if insecure {
		cfg.InsecureSkipVerify = true
	} else if caFile != "" {
		data, err := os.ReadFile(caFile)
		if err != nil {
			return nil, fmt.Errorf("read cluster CA: %w", err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(data) {
			return nil, fmt.Errorf("cluster CA contains no certificates")
		}
		cfg.RootCAs = pool
	}
	return &http.Client{
		Timeout: 3 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig: cfg,
		},
	}, nil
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

func pageItems(items []schema.ClusterInstance, offset, limit int) []schema.ClusterInstance {
	if offset >= len(items) {
		return []schema.ClusterInstance{}
	}
	end := offset + limit
	if end > len(items) {
		end = len(items)
	}
	return items[offset:end]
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
	return node, true
}

// DisableNode parks a node: it stays registered but is skipped by the probe
// loop and aggregated reads until EnableNode. Idempotent on an already
// disabled node.
func (Cluster) DisableNode(w http.ResponseWriter, r *http.Request) {
	if !clusterAdminAllowed(w, r) {
		return
	}
	name, _ := GetArg(r, "node")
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
	if !clusterAdminAllowed(w, r) {
		return
	}
	name, _ := GetArg(r, "node")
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

// Instance returns one guest and the node that owns it.
func (Cluster) Instance(w http.ResponseWriter, r *http.Request) {
	if !clusterAdminAllowed(w, r) {
		return
	}
	id, _ := GetArg(r, "id")
	node, ok := clusterTargetNode(w, r, "")
	if !ok {
		return
	}
	instance := schema.Instance{}
	if node.Name == schema.LocalNodeName {
		value, err := localInstanceGet(id)
		if err != nil {
			ErrorJson(w, http.StatusNotFound, "instance_not_found", err.Error())
			return
		}
		instance = value
	} else {
		path := "/api/v1/node/instances/" + url.PathEscape(id)
		if err := nodeGetJSON(node, path, &instance); err != nil {
			writeClusterOpError(w, err)
			return
		}
	}
	ResponseJson(w, schema.ClusterInstance{Node: node.Name, Instance: instance})
}

// InstanceAction runs a power action on the guest's owning node.
func (Cluster) InstanceAction(w http.ResponseWriter, r *http.Request) {
	if !clusterAdminAllowed(w, r) {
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
	node, ok := clusterTargetNode(w, r, body.Node)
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
			writeClusterOpError(w, err)
			return
		}
	}
	ResponseMsg(w, 0, "success")
}

// DeleteInstance removes an inactive guest from its owning node.
func (Cluster) DeleteInstance(w http.ResponseWriter, r *http.Request) {
	if !clusterAdminAllowed(w, r) {
		return
	}
	id, _ := GetArg(r, "id")
	node, ok := clusterTargetNode(w, r, "")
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
			writeClusterOpError(w, err)
			return
		}
	}
	ResponseMsg(w, 0, "success")
}

// Networks aggregates virtual networks across nodes.
func (Cluster) Networks(w http.ResponseWriter, r *http.Request) {
	if !clusterAdminAllowed(w, r) {
		return
	}
	items := make([]schema.ClusterNetwork, 0, 32)
	var itemsLock sync.Mutex
	results, errs := aggregateNodeRead(r,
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
		func(node schema.ClusterNode) (int, error) {
			list := schema.ListNetwork{}
			if err := nodeGetJSON(node, "/api/v1/node/networks", &list); err != nil {
				return 0, err
			}
			itemsLock.Lock()
			for _, item := range list.Items {
				items = append(items, schema.ClusterNetwork{Node: node.Name, Network: item})
			}
			itemsLock.Unlock()
			return len(list.Items), nil
		})
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].Node != items[j].Node {
			return items[i].Node < items[j].Node
		}
		return items[i].Name < items[j].Name
	})
	ResponseJson(w, schema.ListClusterNetwork{
		Items:    items,
		Metadata: newClusterMeta(len(items), results, errs),
		Errors:   errs,
	})
}

// NetworkAction starts, stops or removes one network on its owning node.
func (Cluster) NetworkAction(w http.ResponseWriter, r *http.Request) {
	if !clusterAdminAllowed(w, r) {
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
	node, ok := clusterTargetNode(w, r, body.Node)
	if !ok {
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
	ResponseMsg(w, 0, "success")
}

// DeleteNetwork removes a virtual network from its owning node.
func (Cluster) DeleteNetwork(w http.ResponseWriter, r *http.Request) {
	if !clusterAdminAllowed(w, r) {
		return
	}
	name, _ := GetArg(r, "name")
	node, ok := clusterTargetNode(w, r, "")
	if !ok {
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
	ResponseMsg(w, 0, "success")
}

// DeleteDatastore removes one datastore through the node that owns it. Like the
// guest and network deletes, the manager only forwards the operation with the
// stored service token; the node enforces the datastore write scope.
func (Cluster) DeleteDatastore(w http.ResponseWriter, r *http.Request) {
	if !clusterAdminAllowed(w, r) {
		return
	}
	name, _ := GetArg(r, "name")
	node, ok := clusterTargetNode(w, r, "")
	if !ok {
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
	ResponseMsg(w, 0, "success")
}

// DeleteDatastoreVolume removes one volume through the node that owns the
// datastore. The node enforces the datastore write scope on the service token.
func (Cluster) DeleteDatastoreVolume(w http.ResponseWriter, r *http.Request) {
	if !clusterAdminAllowed(w, r) {
		return
	}
	store, _ := GetArg(r, "name")
	volume, _ := GetArg(r, "volume")
	node, ok := clusterTargetNode(w, r, "")
	if !ok {
		return
	}
	if node.Name == schema.LocalNodeName {
		status, err := localVolumeDelete(store, volume)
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
		if err := nodeRequestJSON(node, http.MethodDelete, path, nil, nil); err != nil {
			writeClusterOpError(w, err)
			return
		}
	}
	ResponseMsg(w, 0, "success")
}

// Datastores aggregates datastores across nodes.
func (Cluster) Datastores(w http.ResponseWriter, r *http.Request) {
	if !clusterAdminAllowed(w, r) {
		return
	}
	items := make([]schema.ClusterDataStore, 0, 32)
	var itemsLock sync.Mutex
	results, errs := aggregateNodeRead(r,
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
		func(node schema.ClusterNode) (int, error) {
			list := schema.ListDataStore{}
			if err := nodeGetJSON(node, "/api/v1/node/datastores", &list); err != nil {
				return 0, err
			}
			itemsLock.Lock()
			for _, item := range list.Items {
				items = append(items, schema.ClusterDataStore{Node: node.Name, DataStore: item})
			}
			itemsLock.Unlock()
			return len(list.Items), nil
		})
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].Node != items[j].Node {
			return items[i].Node < items[j].Node
		}
		return items[i].Name < items[j].Name
	})
	ResponseJson(w, schema.ListClusterDataStore{
		Items:    items,
		Metadata: newClusterMeta(len(items), results, errs),
		Errors:   errs,
	})
}

// aggregateNodeRead runs one local and several remote reads and returns the
// per-node outcomes plus errors. Callbacks append to their captured item slice.
func aggregateNodeRead(r *http.Request, local func() (int, error), remote func(schema.ClusterNode) (int, error)) ([]schema.ClusterNodeResult, []schema.ClusterError) {
	filter := nodeFilter(r)
	results := make([]schema.ClusterNodeResult, 0, 8)
	errs := make([]schema.ClusterError, 0, 4)
	if localNodeEnabled && selected(filter, schema.LocalNodeName) {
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
		if node.Disabled || !selected(filter, node.Name) {
			continue
		}
		wg.Add(1)
		go func(node schema.ClusterNode) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			start := time.Now()
			if node.Status.State == schema.NodeStateUnreachable {
				lock.Lock()
				results = append(results, clusterResult(node.Name, "unreachable", 0, start, "node_unavailable"))
				errs = append(errs, clusterError(node.Name, "node_unavailable", "node is unreachable", true))
				lock.Unlock()
				return
			}
			if node.Status.State == schema.NodeStateLegacy {
				lock.Lock()
				results = append(results, clusterResult(node.Name, "legacy", 0, start, "capability_missing"))
				errs = append(errs, clusterError(node.Name, "capability_missing", "node does not support this resource; upgrade it", false))
				lock.Unlock()
				return
			}
			count, err := remote(node)
			if err != nil {
				code, message, retryable := probeFailure(err)
				lock.Lock()
				results = append(results, clusterResult(node.Name, code, 0, start, message))
				errs = append(errs, clusterError(node.Name, code, message, retryable))
				lock.Unlock()
				return
			}
			lock.Lock()
			results = append(results, clusterResult(node.Name, "ok", count, start, ""))
			lock.Unlock()
		}(node)
	}
	wg.Wait()
	sort.SliceStable(results, func(i, j int) bool { return results[i].Node < results[j].Node })
	return results, errs
}

func newClusterMeta(total int, results []schema.ClusterNodeResult, errs []schema.ClusterError) schema.ClusterMeta {
	return schema.ClusterMeta{
		MetaData:    schema.MetaData{Total: total, Size: total},
		Partial:     len(errs) > 0,
		Stale:       false,
		GeneratedAt: time.Now().Format(time.RFC3339),
		Nodes:       results,
	}
}

// Templates aggregates the template catalog across nodes.
func (Cluster) Templates(w http.ResponseWriter, r *http.Request) {
	if !clusterAdminAllowed(w, r) {
		return
	}
	items := make([]schema.ClusterTemplate, 0, 32)
	var itemsLock sync.Mutex
	results, errs := aggregateNodeRead(r,
		func() (int, error) {
			list := localCatalogTemplates()
			itemsLock.Lock()
			for _, item := range list.Items {
				items = append(items, schema.ClusterTemplate{Node: schema.LocalNodeName, Template: item})
			}
			itemsLock.Unlock()
			return len(list.Items), nil
		},
		func(node schema.ClusterNode) (int, error) {
			list := schema.ListTemplate{}
			if err := nodeGetJSON(node, "/api/v1/node/templates", &list); err != nil {
				return 0, err
			}
			itemsLock.Lock()
			for _, item := range list.Items {
				items = append(items, schema.ClusterTemplate{Node: node.Name, Template: item})
			}
			itemsLock.Unlock()
			return len(list.Items), nil
		})
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].Node != items[j].Node {
			return items[i].Node < items[j].Node
		}
		return items[i].Name < items[j].Name
	})
	ResponseJson(w, schema.ListClusterTemplate{
		Items:    items,
		Metadata: newClusterMeta(len(items), results, errs),
		Errors:   errs,
	})
}

// Images aggregates the image catalog across nodes.
func (Cluster) Images(w http.ResponseWriter, r *http.Request) {
	if !clusterAdminAllowed(w, r) {
		return
	}
	items := make([]schema.ClusterImage, 0, 32)
	var itemsLock sync.Mutex
	results, errs := aggregateNodeRead(r,
		func() (int, error) {
			list := localCatalogImages()
			itemsLock.Lock()
			for _, item := range list.Items {
				items = append(items, schema.ClusterImage{Node: schema.LocalNodeName, Image: item})
			}
			itemsLock.Unlock()
			return len(list.Items), nil
		},
		func(node schema.ClusterNode) (int, error) {
			list := schema.ListImage{}
			if err := nodeGetJSON(node, "/api/v1/node/images", &list); err != nil {
				return 0, err
			}
			itemsLock.Lock()
			for _, item := range list.Items {
				items = append(items, schema.ClusterImage{Node: node.Name, Image: item})
			}
			itemsLock.Unlock()
			return len(list.Items), nil
		})
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].Node != items[j].Node {
			return items[i].Node < items[j].Node
		}
		return items[i].Name < items[j].Name
	})
	ResponseJson(w, schema.ListClusterImage{
		Items:    items,
		Metadata: newClusterMeta(len(items), results, errs),
		Errors:   errs,
	})
}

// CreateInstance creates a guest on the selected node.
func (Cluster) CreateInstance(w http.ResponseWriter, r *http.Request) {
	if !clusterAdminAllowed(w, r) {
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
	instance := schema.Instance{}
	if node.Name == schema.LocalNodeName {
		value, status, err := localCreateInstance(&body.Instance, user.Name)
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
	w.WriteHeader(http.StatusCreated)
	ResponseJson(w, schema.ClusterInstance{Node: node.Name, Instance: instance})
}

// CreateNetwork creates a virtual network on the selected node.
func (Cluster) CreateNetwork(w http.ResponseWriter, r *http.Request) {
	if !clusterAdminAllowed(w, r) {
		return
	}
	body := schema.ClusterNetworkCreate{}
	if err := GetData(r, &body); err != nil {
		ErrorJson(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	node, ok := clusterTargetNode(w, r, body.Node)
	if !ok {
		return
	}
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
	w.WriteHeader(http.StatusCreated)
	ResponseJson(w, schema.ClusterNetwork{Node: node.Name, Network: body.Network})
}
