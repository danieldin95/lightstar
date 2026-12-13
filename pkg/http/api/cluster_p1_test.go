package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/danieldin95/lightstar/pkg/schema"
)

func TestClusterHTTPClientIsShared(t *testing.T) {
	SetClusterTLS("", false)
	t.Cleanup(func() { SetClusterTLS("", false) })

	first, err := clusterHTTPClient()
	if err != nil {
		t.Fatalf("client: %v", err)
	}
	second, err := clusterHTTPClient()
	if err != nil {
		t.Fatalf("client: %v", err)
	}
	if first != second {
		t.Fatal("cluster HTTP client is rebuilt on every call")
	}
	if first.Timeout != 0 {
		t.Fatalf("shared client still carries a global timeout: %v", first.Timeout)
	}
	if _, ok := first.Transport.(*http.Transport); !ok {
		t.Fatalf("transport = %T", first.Transport)
	}
}

func TestClusterHTTPWriteNotCappedAtThreeSeconds(t *testing.T) {
	// The old client-wide 3s Timeout truncated writes. A 200ms action must
	// succeed under the per-call 30s deadline.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(200 * time.Millisecond)
		writeTestJSON(t, w, map[string]string{"status": "ok"})
	}))
	t.Cleanup(server.Close)

	node := schema.ClusterNode{Name: "node-a", URL: server.URL, Token: "tok"}
	if err := nodeRequestJSON(node, http.MethodPost, "/api/v1/node/instances/x/action", map[string]string{"action": "start"}, nil); err != nil {
		t.Fatalf("slow write failed: %v", err)
	}
}

func TestClusterAggregateCacheHitAndFresh(t *testing.T) {
	password := v1Fixture(t)
	cluster := clusterApiFixture(t)
	router := federationRouter()

	var hits int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/node/instances" {
			http.NotFound(w, r)
			return
		}
		atomic.AddInt32(&hits, 1)
		writeTestJSON(t, w, schema.ListInstance{Items: []schema.Instance{{Name: "web-1", State: "running"}}})
	}))
	t.Cleanup(server.Close)
	injectNode(t, cluster, schema.ClusterNode{
		Name: "node-a", URL: server.URL, Token: "lst_node_a",
		Status: schema.NodeStatus{State: schema.NodeStateReady},
	})

	call := func(target string) schema.ListClusterInstance {
		t.Helper()
		w := serveAPI(router, basicRequest("GET", "http://lightstar"+target, "admin", password, ""))
		if w.Code != http.StatusOK {
			t.Fatalf("%s = %d %s", target, w.Code, w.Body.String())
		}
		var list schema.ListClusterInstance
		if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
			t.Fatalf("decode %s: %v", target, err)
		}
		return list
	}

	first := call("/api/v1/cluster/instances")
	if got := atomic.LoadInt32(&hits); got != 1 {
		t.Fatalf("first read hit node %d times", got)
	}
	if first.Metadata.Cache != "miss" || first.Metadata.Stale {
		t.Fatalf("first meta = %+v", first.Metadata)
	}
	nodeResult := findNodeResult(first.Metadata.Nodes, "node-a")
	if nodeResult == nil || nodeResult.Cached {
		t.Fatalf("first node result = %+v", nodeResult)
	}

	second := call("/api/v1/cluster/instances")
	if got := atomic.LoadInt32(&hits); got != 1 {
		t.Fatalf("cached read hit node %d times", got)
	}
	if second.Metadata.Cache != "hit" {
		t.Fatalf("second cache = %q", second.Metadata.Cache)
	}
	nodeResult = findNodeResult(second.Metadata.Nodes, "node-a")
	if nodeResult == nil || !nodeResult.Cached || nodeResult.CapturedAt == "" {
		t.Fatalf("second node result = %+v", nodeResult)
	}
	if _, err := time.Parse(time.RFC3339, nodeResult.CapturedAt); err != nil {
		t.Fatalf("capturedAt %q: %v", nodeResult.CapturedAt, err)
	}

	// fresh=true bypasses the cache.
	fresh := call("/api/v1/cluster/instances?fresh=true")
	if got := atomic.LoadInt32(&hits); got != 2 {
		t.Fatalf("fresh read hit node %d times", got)
	}
	if fresh.Metadata.Cache != "miss" {
		t.Fatalf("fresh cache = %q", fresh.Metadata.Cache)
	}

	// A write invalidates the node's cached reads.
	clusterCache.invalidateNode("node-a")
	call("/api/v1/cluster/instances")
	if got := atomic.LoadInt32(&hits); got != 3 {
		t.Fatalf("read after invalidation hit node %d times", got)
	}
}

func findNodeResult(results []schema.ClusterNodeResult, name string) *schema.ClusterNodeResult {
	for index := range results {
		if results[index].Node == name {
			return &results[index]
		}
	}
	return nil
}

func TestClusterReadCacheServesStaleAndRefreshes(t *testing.T) {
	cache := newClusterReadCache()
	var loads int32
	load := func(context.Context) ([]byte, error) {
		atomic.AddInt32(&loads, 1)
		return []byte(`{}`), nil
	}
	ctx := context.Background()
	if _, read, err := cache.get(ctx, "node|path", 20*time.Millisecond, time.Second, false, load); err != nil || read.cached {
		t.Fatalf("initial read = %+v, %v", read, err)
	}
	if _, read, err := cache.get(ctx, "node|path", 20*time.Millisecond, time.Second, false, load); err != nil || !read.cached || read.stale {
		t.Fatalf("fresh cache read = %+v, %v", read, err)
	}
	time.Sleep(60 * time.Millisecond)
	if _, read, err := cache.get(ctx, "node|path", 20*time.Millisecond, time.Second, false, load); err != nil || !read.cached || !read.stale {
		t.Fatalf("stale cache read = %+v, %v", read, err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for atomic.LoadInt32(&loads) < 2 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if got := atomic.LoadInt32(&loads); got < 2 {
		t.Fatalf("background refresh did not run: %d loads", got)
	}
}

func TestClusterProxyForwarding(t *testing.T) {
	password := v1Fixture(t)
	cluster := clusterApiFixture(t)
	router := federationRouter()

	type seen struct {
		method, path, query, body, auth string
		idem, requestID, depth          string
	}
	var mu sync.Mutex
	var got seen
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		got = seen{
			method: r.Method, path: r.URL.Path, query: r.URL.RawQuery, body: string(body),
			auth: r.Header.Get("Authorization"), idem: r.Header.Get("Idempotency-Key"),
			requestID: r.Header.Get("X-LightStar-Request-Id"), depth: r.Header.Get("X-LightStar-Proxy-Depth"),
		}
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Node-Header", "present")
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"code":0,"message":"accepted"}`))
	}))
	t.Cleanup(server.Close)
	injectNode(t, cluster, schema.ClusterNode{
		Name: "node-a", URL: server.URL, Token: "lst_node_a",
		Status: schema.NodeStatus{State: schema.NodeStateReady},
	})

	req := basicRequest("POST", "http://lightstar/api/v1/nodes/node-a/proxy/api/v1/instance/uuid-1/action?force=1",
		"admin", password, `{"action":"start"}`)
	req.Header.Set("Idempotency-Key", "env-7")
	req.Header.Set("X-LightStar-Request-Id", "req-123")
	req.Header.Set("Cookie", "session=secret")
	w := serveAPI(router, req)
	if w.Code != http.StatusAccepted {
		t.Fatalf("proxy = %d %s", w.Code, w.Body.String())
	}
	if strings.TrimSpace(w.Body.String()) != `{"code":0,"message":"accepted"}` {
		t.Fatalf("proxied body = %q", w.Body.String())
	}
	if w.Header().Get("X-Node-Header") != "present" || w.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("proxied headers = %v", w.Header())
	}
	if w.Header().Get("X-LightStar-Request-Id") != "req-123" {
		t.Fatalf("response request id = %q", w.Header().Get("X-LightStar-Request-Id"))
	}
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("cluster response is cacheable: %q", w.Header().Get("Cache-Control"))
	}

	mu.Lock()
	defer mu.Unlock()
	if got.method != http.MethodPost || got.path != "/api/v1/instance/uuid-1/action" || got.query != "force=1" {
		t.Fatalf("forwarded request = %+v", got)
	}
	if got.body != `{"action":"start"}` {
		t.Fatalf("forwarded body = %q", got.body)
	}
	if got.auth != "Bearer lst_node_a" {
		t.Fatalf("forwarded auth = %q", got.auth)
	}
	if got.idem != "env-7" || got.requestID != "req-123" || got.depth != "1" {
		t.Fatalf("forwarded headers = %+v", got)
	}

	// A nested proxy request is rejected and never reaches the node.
	loop := basicRequest("GET", "http://lightstar/api/v1/nodes/node-a/proxy/api/v1/instance", "admin", password, "")
	loop.Header.Set("X-LightStar-Proxy-Depth", "1")
	w = serveAPI(router, loop)
	if w.Code != http.StatusConflict || decodeError(t, w.Body.String()).Error.Code != "proxy_loop" {
		t.Fatalf("loop guard = %d %s", w.Code, w.Body.String())
	}

	// WebSocket upgrades have dedicated routes.
	upgrade := basicRequest("GET", "http://lightstar/api/v1/nodes/node-a/proxy/ext/ws/graphics", "admin", password, "")
	upgrade.Header.Set("Upgrade", "websocket")
	w = serveAPI(router, upgrade)
	if w.Code != http.StatusBadRequest || decodeError(t, w.Body.String()).Error.Code != "unsupported" {
		t.Fatalf("upgrade proxy = %d %s", w.Code, w.Body.String())
	}
}

func TestClusterProxyUpstreamErrors(t *testing.T) {
	password := v1Fixture(t)
	cluster := clusterApiFixture(t)
	router := federationRouter()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/node/boom":
			http.Error(w, "boom", http.StatusInternalServerError)
		case "/api/v1/node/denied":
			http.Error(w, "denied", http.StatusUnauthorized)
		default:
			_, _ = w.Write([]byte("{}"))
		}
	}))
	t.Cleanup(server.Close)
	injectNode(t, cluster, schema.ClusterNode{Name: "node-a", URL: server.URL, Token: "tok",
		Status: schema.NodeStatus{State: schema.NodeStateReady}})

	post := func(path string) *httptest.ResponseRecorder {
		return serveAPI(router, basicRequest("POST", "http://lightstar/api/v1/nodes/node-a/proxy"+path, "admin", password, "{}"))
	}
	w := post("/api/v1/node/boom")
	if w.Code != http.StatusBadGateway || decodeError(t, w.Body.String()).Error.Code != "node_error" {
		t.Fatalf("5xx mapping = %d %s", w.Code, w.Body.String())
	}
	w = post("/api/v1/node/denied")
	if w.Code != http.StatusBadGateway || decodeError(t, w.Body.String()).Error.Code != "node_auth" {
		t.Fatalf("auth mapping = %d %s", w.Code, w.Body.String())
	}
	w = post("/other")
	if w.Code != http.StatusBadRequest || decodeError(t, w.Body.String()).Error.Code != "invalid_proxy_path" {
		t.Fatalf("path guard = %d %s", w.Code, w.Body.String())
	}
}

func TestClusterCrossNodeInstanceLocate(t *testing.T) {
	password := v1Fixture(t)
	cluster := clusterApiFixture(t)
	router := federationRouter()
	instance := schema.Instance{UUID: "uuid-1", Name: "web-1", State: "running"}

	nodeA, _ := fakeFederationNode(t, map[string]http.HandlerFunc{
		"GET /api/v1/node/instances/uuid-1": jsonReply(instance),
		"GET /api/v1/node/instances/web-1":  jsonReply(instance),
	})
	nodeB, _ := fakeFederationNode(t, map[string]http.HandlerFunc{
		"GET /api/v1/node/instances/uuid-1": jsonReply(instance),
	})
	injectNode(t, cluster, schema.ClusterNode{Name: "node-a", URL: nodeA.URL, Token: "tok",
		Status: schema.NodeStatus{State: schema.NodeStateReady}})
	injectNode(t, cluster, schema.ClusterNode{Name: "node-b", URL: nodeB.URL, Token: "tok",
		Status: schema.NodeStatus{State: schema.NodeStateReady}})

	w := serveAPI(router, basicRequest("GET", "http://lightstar/api/v1/cluster/instances/uuid-1", "admin", password, ""))
	if w.Code != http.StatusConflict || decodeError(t, w.Body.String()).Error.Code != "ambiguous_uuid" {
		t.Fatalf("ambiguous uuid = %d %s", w.Code, w.Body.String())
	}

	w = serveAPI(router, basicRequest("GET", "http://lightstar/api/v1/cluster/instances/by-name/web-1", "admin", password, ""))
	if w.Code != http.StatusConflict || decodeError(t, w.Body.String()).Error.Code != "ambiguous_name" {
		t.Fatalf("ambiguous name = %d %s", w.Code, w.Body.String())
	}
	w = serveAPI(router, basicRequest("GET", "http://lightstar/api/v1/cluster/instances/by-name/web-1?node=node-a", "admin", password, ""))
	if w.Code != http.StatusOK {
		t.Fatalf("by-name = %d %s", w.Code, w.Body.String())
	}
	var resolved schema.ClusterInstance
	if err := json.Unmarshal(w.Body.Bytes(), &resolved); err != nil {
		t.Fatalf("decode by-name: %v", err)
	}
	if resolved.Node != "node-a" || resolved.Name != "web-1" {
		t.Fatalf("by-name result = %+v", resolved)
	}
}

func TestClusterAggregateContract(t *testing.T) {
	password := v1Fixture(t)
	cluster := clusterApiFixture(t)
	router := federationRouter()

	nodeA := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/node/instances":
			writeTestJSON(t, w, schema.ListInstance{Items: []schema.Instance{
				{Name: "web-b", State: "running"},
				{Name: "web-a", State: "shutoff"},
			}})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(nodeA.Close)
	nodeB := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	t.Cleanup(nodeB.Close)

	injectNode(t, cluster, schema.ClusterNode{Name: "node-a", URL: nodeA.URL, Token: "tok",
		Labels: map[string]string{"site": "sh-a"},
		Status: schema.NodeStatus{State: schema.NodeStateReady}})
	injectNode(t, cluster, schema.ClusterNode{Name: "node-b", URL: nodeB.URL, Token: "tok",
		Labels: map[string]string{"site": "sh-b"},
		Status: schema.NodeStatus{State: schema.NodeStateReady}})

	call := func(target string) *httptest.ResponseRecorder {
		return serveAPI(router, basicRequest("GET", "http://lightstar"+target, "admin", password, ""))
	}

	// label filter excludes node-b and therefore its error.
	w := call("/api/v1/cluster/instances?label=site=sh-a")
	if w.Code != http.StatusOK {
		t.Fatalf("label filter = %d %s", w.Code, w.Body.String())
	}
	var filtered schema.ListClusterInstance
	if err := json.Unmarshal(w.Body.Bytes(), &filtered); err != nil {
		t.Fatalf("decode filtered: %v", err)
	}
	if filtered.Metadata.Partial || len(filtered.Metadata.Nodes) != 1 || filtered.Metadata.Nodes[0].Node != "node-a" {
		t.Fatalf("filtered metadata = %+v", filtered.Metadata)
	}

	// state filter and sort are applied to the merged list.
	w = call("/api/v1/cluster/instances?label=site=sh-a&state=shutoff")
	var shutoff schema.ListClusterInstance
	if err := json.Unmarshal(w.Body.Bytes(), &shutoff); err != nil {
		t.Fatalf("decode state: %v", err)
	}
	if len(shutoff.Items) != 1 || shutoff.Items[0].Name != "web-a" {
		t.Fatalf("state filter = %+v", shutoff.Items)
	}
	w = call("/api/v1/cluster/instances?label=site=sh-a&sort=-name")
	var sorted schema.ListClusterInstance
	if err := json.Unmarshal(w.Body.Bytes(), &sorted); err != nil {
		t.Fatalf("decode sort: %v", err)
	}
	if len(sorted.Items) != 2 || sorted.Items[0].Name != "web-b" || sorted.Items[1].Name != "web-a" {
		t.Fatalf("sort = %+v", sorted.Items)
	}

	// partial=false fails closed when a node is unavailable.
	w = call("/api/v1/cluster/instances?partial=false")
	if w.Code != http.StatusServiceUnavailable || decodeError(t, w.Body.String()).Error.Code != "nodes_unavailable" {
		t.Fatalf("partial=false = %d %s", w.Code, w.Body.String())
	}

	// timeoutMs is honoured per node.
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(80 * time.Millisecond)
		writeTestJSON(t, w, schema.ListInstance{})
	}))
	t.Cleanup(slow.Close)
	injectNode(t, cluster, schema.ClusterNode{Name: "node-slow", URL: slow.URL, Token: "tok",
		Status: schema.NodeStatus{State: schema.NodeStateReady}})
	w = call("/api/v1/cluster/instances?nodes=node-slow&timeoutMs=20")
	var timedOut schema.ListClusterInstance
	if err := json.Unmarshal(w.Body.Bytes(), &timedOut); err != nil {
		t.Fatalf("decode timeout: %v", err)
	}
	if !timedOut.Metadata.Partial || len(timedOut.Errors) != 1 || timedOut.Errors[0].Code != "node_timeout" {
		t.Fatalf("timeout result = %+v / %+v", timedOut.Metadata, timedOut.Errors)
	}
}

func TestClusterEnvironmentsAggregation(t *testing.T) {
	password := v1Fixture(t)
	cluster := clusterApiFixture(t)
	router := federationRouter()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/node/environments" {
			http.NotFound(w, r)
			return
		}
		writeTestJSON(t, w, schema.ListEnvironment{Items: []schema.Environment{
			{Name: "env-1", Owner: "alice", CreatedAt: "2026-12-13T10:00:00+08:00"},
		}, Total: 1})
	}))
	t.Cleanup(server.Close)
	injectNode(t, cluster, schema.ClusterNode{Name: "node-a", URL: server.URL, Token: "tok",
		Status: schema.NodeStatus{State: schema.NodeStateReady}})

	w := serveAPI(router, basicRequest("GET", "http://lightstar/api/v1/cluster/environments", "admin", password, ""))
	if w.Code != http.StatusOK {
		t.Fatalf("environments = %d %s", w.Code, w.Body.String())
	}
	var list schema.ListClusterEnvironment
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode environments: %v", err)
	}
	if len(list.Items) != 1 || list.Items[0].Node != "node-a" || list.Items[0].Name != "env-1" {
		t.Fatalf("environments = %+v", list.Items)
	}
	if list.Metadata.Cache != "miss" {
		t.Fatalf("environment cache meta = %+v", list.Metadata)
	}
}
