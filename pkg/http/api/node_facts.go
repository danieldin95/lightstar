package api

import (
	"bufio"
	"net/http"
	"os"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/danieldin95/lightstar/pkg/metrics"
	"github.com/danieldin95/lightstar/pkg/network"
	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
)

// Node facts contract, see docs/multi-node-management.md §6.2.
//
// A node always answers with the base facts snapshot (CPU, memory, storage,
// instances, status). The expensive blocks — catalog, network and secrets —
// are served only when the caller asks for them with `include=catalog,network,
// secrets`; a plain facts read stays small on purpose.
//
// The base snapshot is cached for nodeFactsBaseTTL. Optional blocks are
// collected per request and are never cached: asking for them is the signal
// that the caller wants the fresh, expensive data. `fresh=true` bypasses the
// base cache as well, so a manager that suspects a stale node can force a full
// recollect.

const (
	// nodeFactsBaseTTL is the base facts cache lifetime from the design. It is
	// deliberately longer than the two second instance cache: facts do not
	// change between two dashboard refreshes, and every miss costs a virsh
	// round-trip per guest.
	nodeFactsBaseTTL = 10 * time.Second

	// nodeFactsDefaultTimeout is the default `timeoutMs` value accepted for the
	// node endpoint. Local collection is synchronous and ignores the bound; the
	// parameter exists so the manager can send the same query to every node.
	nodeFactsDefaultTimeout = 2 * time.Second

	// nodeFactsMaxTimeout mirrors the aggregate read cap (design §6.3).
	nodeFactsMaxTimeout = 10 * time.Second

	procCPUInfoPath = "/proc/cpuinfo"
	procLoadAvgPath = "/proc/loadavg"
	procMemInfoPath = "/proc/meminfo"
)

// nodeFactsInclude selects the optional blocks of GET /api/v1/node/facts.
type nodeFactsInclude struct {
	Catalog bool
	Network bool
	Secrets bool
}

// parseNodeFactsInclude accepts the comma separated `include` value. Unknown
// names are ignored so a newer manager can request blocks an older node does
// not serve without turning the whole call into an error.
func parseNodeFactsInclude(include string) nodeFactsInclude {
	parsed := nodeFactsInclude{}
	for _, part := range strings.Split(include, ",") {
		switch strings.ToLower(strings.TrimSpace(part)) {
		case "catalog":
			parsed.Catalog = true
		case "network":
			parsed.Network = true
		case "secrets":
			parsed.Secrets = true
		}
	}
	return parsed
}

// nodeFactsQuery is the parsed query of GET /api/v1/node/facts.
type nodeFactsQuery struct {
	include string
	fresh   bool
	// timeout is accepted for contract parity with the manager. Local facts
	// collection is synchronous and does not enforce it.
	timeout time.Duration
}

// parseNodeFactsQuery reads `include`, `fresh` and `timeoutMs`. Repeated
// include parameters are combined like a single comma separated value.
func parseNodeFactsQuery(r *http.Request) nodeFactsQuery {
	query := r.URL.Query()
	q := nodeFactsQuery{
		include: strings.Join(query["include"], ","),
		timeout: nodeFactsDefaultTimeout,
	}
	switch strings.ToLower(strings.TrimSpace(query.Get("fresh"))) {
	case "1", "true", "yes":
		q.fresh = true
	}
	if raw := strings.TrimSpace(query.Get("timeoutMs")); raw != "" {
		if value, err := strconv.Atoi(raw); err == nil && value > 0 {
			q.timeout = time.Duration(value) * time.Millisecond
			if q.timeout > nodeFactsMaxTimeout {
				q.timeout = nodeFactsMaxTimeout
			}
		}
	}
	return q
}

// nodeFactsCache stores the base facts snapshot. The mutex is held across the
// collector call so concurrent dashboard requests share one collection instead
// of stampeding virsh.
type nodeFactsCache struct {
	mu    sync.Mutex
	at    time.Time
	facts schema.NodeFacts
	ok    bool
}

// get returns the cached snapshot when it is younger than ttl and fresh is
// false; otherwise it runs load and stores the result. cached reports whether
// the returned value came from the cache. On a cache hit the snapshot keeps its
// original collectedAt, so callers can still tell how old it is.
func (c *nodeFactsCache) get(ttl time.Duration, fresh bool, load func() schema.NodeFacts) (facts schema.NodeFacts, cached bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !fresh && c.ok && time.Since(c.at) < ttl {
		return c.facts, true
	}
	c.facts = load()
	c.at = time.Now()
	c.ok = true
	return c.facts, false
}

// reset clears the snapshot. Tests use it; production code has no reason to.
func (c *nodeFactsCache) reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at = time.Time{}
	c.facts = schema.NodeFacts{}
	c.ok = false
}

// nodeFactsSources collects the optional blocks. Keeping them behind function
// fields lets the include contract be tested without libvirt, /sys or a
// service registry.
type nodeFactsSources struct {
	catalog func() *schema.NodeCatalog
	network func() *schema.NodeNetwork
	secrets func() []string
}

var defaultNodeFactsSources = nodeFactsSources{
	catalog: collectCatalogFacts,
	network: collectNetworkFacts,
	secrets: collectSecretNames,
}

// collectLocalFactsWithOptions collects node facts for the federation endpoint.
// include is the raw `include` value; fresh bypasses the base facts cache.
// Existing callers that only need the base view use collectLocalFacts.
func collectLocalFactsWithOptions(include string, fresh bool) schema.NodeFacts {
	facts, _ := localFactsCache.get(nodeFactsBaseTTL, fresh, collectLocalFactsUncached)
	if utilization, sampledAt := metrics.HISTORY.LatestCPU(); !sampledAt.IsZero() && time.Since(sampledAt) <= 2*metrics.Interval {
		facts.CPU.UtilPercent = utilization
		facts.CPU.UtilSampledAt = sampledAt.UTC().Format(time.RFC3339)
	}
	return decorateNodeFacts(facts, parseNodeFactsInclude(include), defaultNodeFactsSources)
}

// decorateNodeFacts appends the requested optional blocks to a base snapshot.
// A block whose collector is unavailable is omitted instead of failing the
// call: the manager can still render placement from the base snapshot.
func decorateNodeFacts(facts schema.NodeFacts, include nodeFactsInclude, sources nodeFactsSources) schema.NodeFacts {
	if include.Catalog && sources.catalog != nil {
		facts.Catalog = sources.catalog()
	}
	if include.Network && sources.network != nil {
		facts.Network = sources.network()
	}
	if include.Secrets && sources.secrets != nil {
		facts.Secrets = sources.secrets()
	}
	return facts
}

// collectCatalogFacts lists the local image and template names.
func collectCatalogFacts() *schema.NodeCatalog {
	catalog := &schema.NodeCatalog{
		ImageArch: make(map[string]string), TemplateArch: make(map[string]string),
	}
	for _, image := range localCatalogImages().Items {
		catalog.Images = append(catalog.Images, image.Name)
		catalog.ImageArch[image.Name] = image.Arch
	}
	for _, template := range localCatalogTemplates().Items {
		catalog.Templates = append(catalog.Templates, template.Name)
		if template.Arch != "" {
			catalog.TemplateArch[template.Name] = template.Arch
		}
	}
	sort.Strings(catalog.Images)
	sort.Strings(catalog.Templates)
	return catalog
}

// collectNetworkFacts lists host NICs and bridges. Both sources are best
// effort: a host without /sys/class/net (a container, a non-Linux host) still
// answers, either with the blocks it could read or with the block omitted.
func collectNetworkFacts() *schema.NodeNetwork {
	block := &schema.NodeNetwork{}
	if items, err := network.ListPhysical(); err == nil {
		for _, item := range items {
			block.Nics = append(block.Nics, schema.NodeNic{
				Name:   item.Name,
				MAC:    item.MAC,
				MTU:    item.MTU,
				LinkUp: item.LinkUp,
				Driver: item.Driver,
			})
		}
	}
	bridgeMgr := &network.BridgeMgr{}
	for _, bridge := range bridgeMgr.List() {
		block.Bridges = append(block.Bridges, schema.NodeBridge{
			Name:    bridge.Name,
			Network: bridge.Network,
			Type:    bridge.Type,
		})
	}
	if len(block.Nics) == 0 && len(block.Bridges) == 0 {
		return nil
	}
	return block
}

// collectSecretNames returns secret names only. The manager needs to know which
// credentials a project may reference, never their key material.
func collectSecretNames() []string {
	if service.SERVICE.Secrets == nil {
		return nil
	}
	secrets := service.SERVICE.Secrets.List()
	names := make([]string, 0, len(secrets))
	for _, secret := range secrets {
		if secret.Name != "" {
			names = append(names, secret.Name)
		}
	}
	return names
}

// CpuVendor holds the architecture from virsh nodeinfo's "CPU model".
// Only a local hypervisor can fall back to the node process architecture.
func nodeCPUArch(hyper schema.Hyper) string {
	value := hyper.CpuVendor
	if value == "" && hyper.Host == "localhost" {
		value = runtime.GOARCH
	}
	if arch, err := schema.NormalizeArch(value); err == nil {
		return arch
	}
	return value
}

// collectCPUInfo reads the CPU model and logical processor count from procfs,
// falling back to the runtime view on hosts without /proc (non-Linux, or a
// container with a masked proc).
func collectCPUInfo() (model string, threads int) {
	model, threads = readCPUInfo(procCPUInfoPath)
	if threads == 0 {
		threads = runtime.NumCPU()
	}
	return model, threads
}

// collectAvailableMemoryMiB prefers MemAvailable and falls back to the free
// memory the hypervisor reported when procfs exposes neither.
func collectAvailableMemoryMiB(fallbackMiB uint64) uint64 {
	if _, _, availableMiB, ok := readMemInfo(procMemInfoPath); ok && availableMiB > 0 {
		return availableMiB
	}
	return fallbackMiB
}

// memoryUsedPercent is (total-available)/total*100, clamped to [0,100] so a
// host whose procfs and libvirt disagree cannot publish a nonsensical value.
func memoryUsedPercent(totalMiB, availableMiB uint64) float64 {
	if totalMiB == 0 || availableMiB >= totalMiB {
		return 0
	}
	used := float64(totalMiB-availableMiB) / float64(totalMiB) * 100
	if used > 100 {
		return 100
	}
	return used
}

// readCPUInfo parses /proc/cpuinfo. The model is the first "model name" line
// and threads is the number of "processor" entries; both are empty/zero when
// the file is missing or does not expose them (for example ARM hosts).
func readCPUInfo(path string) (model string, threads int) {
	file, err := os.Open(path)
	if err != nil {
		return "", 0
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		key, value, ok := strings.Cut(scanner.Text(), ":")
		if !ok {
			continue
		}
		switch strings.TrimSpace(key) {
		case "model name":
			if model == "" {
				model = strings.TrimSpace(value)
			}
		case "processor":
			threads++
		}
	}
	return model, threads
}

// readLoadAverage parses the one and five minute load averages from
// /proc/loadavg. A missing or malformed file yields zeroes.
func readLoadAverage(path string) (load1, load5 float64) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, 0
	}
	fields := strings.Fields(string(data))
	if len(fields) > 0 {
		load1, _ = strconv.ParseFloat(fields[0], 64)
	}
	if len(fields) > 1 {
		load5, _ = strconv.ParseFloat(fields[1], 64)
	}
	return load1, load5
}

// readMemInfo parses /proc/meminfo into whole MiB. ok is false when the file is
// missing or unreadable.
func readMemInfo(path string) (totalMiB, freeMiB, availableMiB uint64, ok bool) {
	file, err := os.Open(path)
	if err != nil {
		return 0, 0, 0, false
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		key, value, found := strings.Cut(scanner.Text(), ":")
		if !found {
			continue
		}
		fields := strings.Fields(value)
		if len(fields) == 0 {
			continue
		}
		kib, err := strconv.ParseUint(fields[0], 10, 64)
		if err != nil {
			continue
		}
		switch strings.TrimSpace(key) {
		case "MemTotal":
			totalMiB = kib / 1024
		case "MemFree":
			freeMiB = kib / 1024
		case "MemAvailable":
			availableMiB = kib / 1024
		}
	}
	return totalMiB, freeMiB, availableMiB, true
}

// readLoad1 is kept for callers that only need the one minute average.
func readLoad1() float64 {
	load1, _ := readLoadAverage(procLoadAvgPath)
	return load1
}
