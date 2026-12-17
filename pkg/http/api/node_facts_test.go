package api

import (
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
)

func TestParseNodeFactsInclude(t *testing.T) {
	cases := []struct {
		include string
		want    nodeFactsInclude
	}{
		{"", nodeFactsInclude{}},
		{"catalog", nodeFactsInclude{Catalog: true}},
		{"network", nodeFactsInclude{Network: true}},
		{"secrets", nodeFactsInclude{Secrets: true}},
		{"catalog,network,secrets", nodeFactsInclude{Catalog: true, Network: true, Secrets: true}},
		{"secrets,catalog", nodeFactsInclude{Catalog: true, Secrets: true}},
		{" catalog , NETWORK ", nodeFactsInclude{Catalog: true, Network: true}},
		{"catalog,,network", nodeFactsInclude{Catalog: true, Network: true}},
		// Unknown values are tolerated: a newer manager may request a block an
		// older node does not serve.
		{"unknown,catalog,bogus", nodeFactsInclude{Catalog: true}},
		{"bogus", nodeFactsInclude{}},
	}
	for _, c := range cases {
		if got := parseNodeFactsInclude(c.include); got != c.want {
			t.Fatalf("include %q = %+v, want %+v", c.include, got, c.want)
		}
	}
}

func TestParseNodeFactsQuery(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/api/v1/node/facts?include=catalog,unknown&fresh=true&timeoutMs=1500", nil)
	q := parseNodeFactsQuery(req)
	if q.include != "catalog,unknown" {
		t.Fatalf("include = %q", q.include)
	}
	if !q.fresh {
		t.Fatal("fresh was not parsed")
	}
	if q.timeout != 1500*time.Millisecond {
		t.Fatalf("timeout = %v", q.timeout)
	}

	// Repeated include parameters are combined like one comma separated value.
	req = httptest.NewRequest(http.MethodGet, "/api/v1/node/facts?include=catalog&include=secrets", nil)
	include := parseNodeFactsInclude(parseNodeFactsQuery(req).include)
	if !include.Catalog || !include.Secrets || include.Network {
		t.Fatalf("repeated include = %+v", include)
	}

	// Invalid or unknown values fall back to the defaults instead of failing.
	req = httptest.NewRequest(http.MethodGet, "/api/v1/node/facts?include=bogus&fresh=maybe&timeoutMs=abc", nil)
	q = parseNodeFactsQuery(req)
	if q.fresh {
		t.Fatal("invalid fresh value was accepted")
	}
	if q.timeout != nodeFactsDefaultTimeout {
		t.Fatalf("invalid timeout = %v, want %v", q.timeout, nodeFactsDefaultTimeout)
	}
	if include := parseNodeFactsInclude(q.include); include != (nodeFactsInclude{}) {
		t.Fatalf("unknown include = %+v", include)
	}

	// timeoutMs is accepted but clamped to the aggregate cap.
	req = httptest.NewRequest(http.MethodGet, "/api/v1/node/facts?timeoutMs=60000", nil)
	if q := parseNodeFactsQuery(req); q.timeout != nodeFactsMaxTimeout {
		t.Fatalf("clamped timeout = %v, want %v", q.timeout, nodeFactsMaxTimeout)
	}
}

func TestNodeFactsBaseTTL(t *testing.T) {
	if nodeFactsBaseTTL != 10*time.Second {
		t.Fatalf("base facts ttl = %v, want 10s", nodeFactsBaseTTL)
	}
}

func TestNodeFactsCacheFreshBypass(t *testing.T) {
	cache := &nodeFactsCache{}
	t.Cleanup(cache.reset)
	calls := 0
	load := func() schema.NodeFacts {
		calls++
		return schema.NodeFacts{
			Node:        "node-a",
			Schema:      "lightstar.node-facts/1",
			CollectedAt: time.Now().Format(time.RFC3339),
		}
	}

	first, cached := cache.get(nodeFactsBaseTTL, false, load)
	if cached || calls != 1 {
		t.Fatalf("cold read cached=%v calls=%d", cached, calls)
	}
	if first.Node != "node-a" {
		t.Fatalf("first facts = %+v", first)
	}

	second, cached := cache.get(nodeFactsBaseTTL, false, load)
	if !cached || calls != 1 {
		t.Fatalf("warm read cached=%v calls=%d", cached, calls)
	}
	// A cache hit must keep the original collection time, not refresh it.
	if second.CollectedAt != first.CollectedAt {
		t.Fatalf("cache hit changed collectedAt: %q -> %q", first.CollectedAt, second.CollectedAt)
	}

	// fresh=true bypasses the cached snapshot even when it is young.
	if _, cached := cache.get(nodeFactsBaseTTL, true, load); cached || calls != 2 {
		t.Fatalf("fresh read cached=%v calls=%d", cached, calls)
	}

	// An over-age snapshot is collected again.
	cache.mu.Lock()
	cache.at = time.Now().Add(-nodeFactsBaseTTL - time.Second)
	cache.mu.Unlock()
	if _, cached := cache.get(nodeFactsBaseTTL, false, load); cached || calls != 3 {
		t.Fatalf("expired read cached=%v calls=%d", cached, calls)
	}
}

func TestNodeFactsDecorationIncludes(t *testing.T) {
	base := schema.NodeFacts{Node: "node-a", CPU: schema.NodeCPU{Cores: 4}}
	sources := nodeFactsSources{
		catalog: func() *schema.NodeCatalog {
			return &schema.NodeCatalog{Images: []string{"img-a"}, Templates: []string{"tpl-a"}}
		},
		network: func() *schema.NodeNetwork {
			return &schema.NodeNetwork{
				Nics:    []schema.NodeNic{{Name: "eth0", MAC: "aa:bb", LinkUp: true}},
				Bridges: []schema.NodeBridge{{Name: "virbr0", Type: "nat"}},
			}
		},
		secrets: func() []string { return []string{"deploy-key"} },
	}

	bare := decorateNodeFacts(base, parseNodeFactsInclude(""), sources)
	if bare.Catalog != nil || bare.Network != nil || len(bare.Secrets) != 0 {
		t.Fatalf("default facts leaked optional blocks: %+v", bare)
	}

	catalogOnly := decorateNodeFacts(base, parseNodeFactsInclude("catalog"), sources)
	if catalogOnly.Catalog == nil || len(catalogOnly.Catalog.Images) != 1 {
		t.Fatalf("catalog block = %+v", catalogOnly.Catalog)
	}
	if catalogOnly.Network != nil || len(catalogOnly.Secrets) != 0 {
		t.Fatalf("catalog include leaked other blocks: %+v", catalogOnly)
	}

	all := decorateNodeFacts(base, parseNodeFactsInclude("catalog,network,secrets"), sources)
	if all.Catalog == nil || all.Network == nil || len(all.Secrets) != 1 {
		t.Fatalf("all include = catalog=%+v network=%+v secrets=%v", all.Catalog, all.Network, all.Secrets)
	}
	if all.Network.Nics[0].Name != "eth0" || all.Network.Bridges[0].Name != "virbr0" {
		t.Fatalf("network mapping = %+v", all.Network)
	}
	if all.CPU.Cores != base.CPU.Cores || all.Node != base.Node {
		t.Fatalf("decoration changed the base facts: %+v", all)
	}

	// Unknown-only includes return no optional blocks.
	if unknown := decorateNodeFacts(base, parseNodeFactsInclude("bogus"), sources); unknown.Catalog != nil || unknown.Network != nil {
		t.Fatalf("unknown include = %+v", unknown)
	}

	// A missing collector is an omitted block, not a crash.
	empty := decorateNodeFacts(base, parseNodeFactsInclude("catalog,network,secrets"), nodeFactsSources{})
	if empty.Catalog != nil || empty.Network != nil || len(empty.Secrets) != 0 {
		t.Fatalf("empty sources = %+v", empty)
	}
}

func TestNodeCPUArch(t *testing.T) {
	if got := nodeCPUArch(schema.Hyper{Host: "remote", CpuVendor: "aarch64"}); got != "aarch64" {
		t.Fatalf("remote architecture = %q", got)
	}
	if got := nodeCPUArch(schema.Hyper{Host: "remote"}); got != "" {
		t.Fatalf("unknown remote architecture = %q", got)
	}
	if got := nodeCPUArch(schema.Hyper{Host: "localhost"}); got == "" {
		t.Fatal("missing local architecture fallback")
	}
}

func TestNodeFactsIncludeHTTP(t *testing.T) {
	password := v1Fixture(t)
	clusterApiFixture(t)
	router := federationRouter()

	// Stub the optional collectors so the assertions do not depend on real
	// libvirt, /sys/class/net or registry contents.
	oldSources := defaultNodeFactsSources
	t.Cleanup(func() { defaultNodeFactsSources = oldSources })
	defaultNodeFactsSources = nodeFactsSources{
		catalog: func() *schema.NodeCatalog {
			return &schema.NodeCatalog{Images: []string{"img-a"}, Templates: []string{"tpl-a"}}
		},
		network: func() *schema.NodeNetwork {
			return &schema.NodeNetwork{Nics: []schema.NodeNic{{Name: "eth0", LinkUp: true}}}
		},
		secrets: func() []string { return []string{"deploy-key"} },
	}
	localFactsCache.reset()
	t.Cleanup(localFactsCache.reset)

	fetch := func(target string) (schema.NodeFacts, string) {
		t.Helper()
		w := httptest.NewRecorder()
		router.ServeHTTP(w, basicRequest(http.MethodGet, "http://lightstar"+target, "admin", password, ""))
		if w.Code != http.StatusOK {
			t.Fatalf("%s = %d %s", target, w.Code, w.Body.String())
		}
		var facts schema.NodeFacts
		if err := json.Unmarshal(w.Body.Bytes(), &facts); err != nil {
			t.Fatalf("%s decode: %v", target, err)
		}
		return facts, w.Body.String()
	}
	optionalKeys := []string{`"catalog":`, `"network":`, `"secrets":`}
	hasOptionalKeys := func(body string) bool {
		for _, key := range optionalKeys {
			if strings.Contains(body, key) {
				return true
			}
		}
		return false
	}

	// The default response keeps the expensive blocks out even when the
	// collectors can serve them.
	facts, body := fetch("/api/v1/node/facts")
	if facts.Catalog != nil || facts.Network != nil || len(facts.Secrets) != 0 {
		t.Fatalf("default facts include optional blocks: catalog=%+v network=%+v secrets=%v", facts.Catalog, facts.Network, facts.Secrets)
	}
	if hasOptionalKeys(body) {
		t.Fatalf("default facts leaked an optional block: %s", body)
	}
	if facts.Schema != "lightstar.node-facts/1" || facts.Status.State != schema.NodeStateReady {
		t.Fatalf("default facts schema/status = %q / %q", facts.Schema, facts.Status.State)
	}
	if facts.CPU.Arch == "" {
		t.Fatal("default node facts are missing cpu.arch")
	}

	// Requesting every block returns it.
	facts, body = fetch("/api/v1/node/facts?fresh=true&include=catalog,network,secrets")
	if facts.Catalog == nil || len(facts.Catalog.Images) != 1 || facts.Catalog.Images[0] != "img-a" {
		t.Fatalf("catalog = %+v", facts.Catalog)
	}
	if facts.Network == nil || len(facts.Network.Nics) != 1 || facts.Network.Nics[0].Name != "eth0" {
		t.Fatalf("network = %+v", facts.Network)
	}
	if len(facts.Secrets) != 1 || facts.Secrets[0] != "deploy-key" {
		t.Fatalf("secrets = %v", facts.Secrets)
	}
	for _, key := range optionalKeys {
		if !strings.Contains(body, key) {
			t.Fatalf("include response missing %s: %s", key, body)
		}
	}

	// Unknown include values are ignored instead of failing the request.
	facts, body = fetch("/api/v1/node/facts?include=bogus")
	if facts.Catalog != nil || facts.Network != nil || len(facts.Secrets) != 0 {
		t.Fatalf("unknown include returned blocks: %+v", facts)
	}
	if hasOptionalKeys(body) {
		t.Fatalf("unknown include leaked an optional block: %s", body)
	}
}

func TestNodeFactsFreshBypassHTTP(t *testing.T) {
	password := v1Fixture(t)
	clusterApiFixture(t)
	router := federationRouter()
	localFactsCache.reset()
	t.Cleanup(localFactsCache.reset)

	// Seed the cache with a sentinel snapshot: a normal read must serve it, a
	// fresh read must ignore it and collect from the node.
	localFactsCache.mu.Lock()
	localFactsCache.facts = schema.NodeFacts{
		Node:        "cached-sentinel",
		Schema:      "lightstar.node-facts/1",
		CollectedAt: time.Now().Format(time.RFC3339),
	}
	localFactsCache.at = time.Now()
	localFactsCache.ok = true
	localFactsCache.mu.Unlock()

	get := func(target string) schema.NodeFacts {
		t.Helper()
		w := httptest.NewRecorder()
		router.ServeHTTP(w, basicRequest(http.MethodGet, "http://lightstar"+target, "admin", password, ""))
		if w.Code != http.StatusOK {
			t.Fatalf("%s = %d %s", target, w.Code, w.Body.String())
		}
		var facts schema.NodeFacts
		if err := json.Unmarshal(w.Body.Bytes(), &facts); err != nil {
			t.Fatalf("%s decode: %v", target, err)
		}
		return facts
	}

	if facts := get("/api/v1/node/facts"); facts.Node != "cached-sentinel" {
		t.Fatalf("cached read = %q, want the seeded snapshot", facts.Node)
	}
	if facts := get("/api/v1/node/facts?fresh=true"); facts.Node != schema.LocalNodeName {
		t.Fatalf("fresh read = %q, want a real collection", facts.Node)
	}
}

func TestLocalFactsProcReaders(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
		return path
	}
	missing := filepath.Join(dir, "missing")

	cpuInfo := write("cpuinfo", "processor\t: 0\nmodel name\t: Intel(R) Xeon(R) 6338\n\nprocessor\t: 1\nmodel name\t: Intel(R) Xeon(R) 6338\n")
	if model, threads := readCPUInfo(cpuInfo); model != "Intel(R) Xeon(R) 6338" || threads != 2 {
		t.Fatalf("cpuinfo = %q / %d", model, threads)
	}
	if model, threads := readCPUInfo(missing); model != "" || threads != 0 {
		t.Fatalf("missing cpuinfo = %q / %d", model, threads)
	}

	loadAvg := write("loadavg", "3.20 2.80 2.10 4/512 12345\n")
	if load1, load5 := readLoadAverage(loadAvg); load1 != 3.2 || load5 != 2.8 {
		t.Fatalf("loadavg = %v / %v", load1, load5)
	}
	if load1, load5 := readLoadAverage(missing); load1 != 0 || load5 != 0 {
		t.Fatalf("missing loadavg = %v / %v", load1, load5)
	}

	// The values below are the design example values in KiB.
	memInfo := write("meminfo", "MemTotal:       134217728 kB\nMemFree:         98508800 kB\nMemAvailable:   103833600 kB\n")
	total, free, available, ok := readMemInfo(memInfo)
	if !ok || total != 131072 || free != 96200 || available != 101400 {
		t.Fatalf("meminfo = total=%d free=%d available=%d ok=%v", total, free, available, ok)
	}
	if _, _, _, ok := readMemInfo(missing); ok {
		t.Fatal("missing meminfo reported ok")
	}
}

func TestCollectMemoryUsedPercent(t *testing.T) {
	got := memoryUsedPercent(131072, 101400)
	want := float64(131072-101400) / 131072 * 100
	if math.Abs(got-want) > 0.0001 {
		t.Fatalf("used percent = %v, want %v", got, want)
	}
	if used := memoryUsedPercent(0, 0); used != 0 {
		t.Fatalf("zero total = %v", used)
	}
	// A host whose available memory exceeds the reported total must not publish
	// a negative percentage.
	if used := memoryUsedPercent(100, 200); used != 0 {
		t.Fatalf("available > total = %v", used)
	}
	if used := memoryUsedPercent(100, 50); used != 50 {
		t.Fatalf("half used = %v", used)
	}
}

func TestCollectNodeFactsOptionalBlocks(t *testing.T) {
	catalogFixture(t)
	catalog := collectCatalogFacts()
	if catalog == nil {
		t.Fatal("catalog block is nil")
	}
	if strings.Join(catalog.Images, ",") != "img-a,img-b" {
		t.Fatalf("catalog images = %v", catalog.Images)
	}
	if strings.Join(catalog.Templates, ",") != "tpl-a,tpl-b" {
		t.Fatalf("catalog templates = %v", catalog.Templates)
	}

	// Secrets are names only, and a nil registry is tolerated.
	oldSecrets := service.SERVICE.Secrets
	t.Cleanup(func() { service.SERVICE.Secrets = oldSecrets })
	service.SERVICE.Secrets = nil
	if names := collectSecretNames(); names != nil {
		t.Fatalf("nil secrets registry = %v", names)
	}
	dir := t.TempDir()
	secrets := &service.Secrets{}
	if err := secrets.Load(filepath.Join(dir, "secrets.json"), filepath.Join(dir, "secret.key")); err != nil {
		t.Fatalf("secrets load: %v", err)
	}
	if _, err := secrets.CreateDeployKey("deploy"); err != nil {
		t.Fatalf("create deploy key: %v", err)
	}
	service.SERVICE.Secrets = secrets
	if names := collectSecretNames(); len(names) != 1 || names[0] != "deploy" {
		t.Fatalf("secret names = %v", names)
	}

	// The network collector is best effort; on hosts without sysfs the block is
	// omitted and on hosts with NICs every entry is well formed.
	if block := collectNetworkFacts(); block != nil {
		for _, nic := range block.Nics {
			if nic.Name == "" {
				t.Fatalf("network nic without a name: %+v", block)
			}
		}
		for _, bridge := range block.Bridges {
			if bridge.Name == "" {
				t.Fatalf("network bridge without a name: %+v", block)
			}
		}
	}
}
