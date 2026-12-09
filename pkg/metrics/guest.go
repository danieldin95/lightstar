package metrics

import (
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/danieldin95/lightstar/pkg/compute"
	"github.com/danieldin95/lightstar/pkg/libstar"
	"github.com/danieldin95/lightstar/pkg/virsh"
)

// GuestUsage is the sampled CPU and memory usage of one guest.
type GuestUsage struct {
	Name     string  `json:"name"`
	State    string  `json:"state"`
	VCPU     uint    `json:"vcpu"`
	CPU      float64 `json:"cpu"`      // percent of the guest's allocated vCPUs
	MemUsed  uint64  `json:"memUsed"`  // KiB
	MemTotal uint64  `json:"memTotal"` // KiB
	At       int64   `json:"at"`       // unix time of the sample
}

// guestSnapshot is one raw `virsh domstats` reading. CPU time is nanoseconds
// summed over all vCPUs, every memory counter is KiB.
type guestSnapshot struct {
	name      string
	state     string
	vcpu      uint
	cpuTime   uint64
	memTotal  uint64 // balloon.current
	memAvail  uint64 // balloon.available, reported by the guest
	memUnused uint64 // balloon.unused, reported by the balloon driver
	memRSS    uint64 // balloon.rss, the qemu process size on the host
}

// guestReadStats reads the raw counters of every guest. It is a variable so
// tests can run the sampler without libvirt.
var guestReadStats = func() ([]guestSnapshot, error) {
	hyper, err := compute.GetHyper()
	if err != nil {
		return nil, err
	}
	// One call covers every active domain, which keeps the sampler cheap even
	// when the host runs many guests.
	out, err := virsh.Run(hyper.Url, "domstats", "--list-active",
		"--state", "--cpu-total", "--balloon", "--vcpu")
	if err != nil {
		return nil, err
	}
	return parseDomStats(out), nil
}

// GuestSampler keeps the newest usage of every active guest. libvirt reports
// monotonically growing counters, so a percentage needs the previous reading;
// only the newest snapshot is kept.
type GuestSampler struct {
	mu      sync.RWMutex
	usage   map[string]GuestUsage
	last    map[string]guestSnapshot
	lastAt  time.Time
	at      int64
	lastErr string
}

// GUESTS is the process-wide guest sampler, started by Start.
var GUESTS = &GuestSampler{
	usage: make(map[string]GuestUsage),
	last:  make(map[string]guestSnapshot),
}

func (s *GuestSampler) loop() {
	// The daemon is still starting when this runs, so give it a moment before
	// the first libvirt call. The first reading only establishes the counters,
	// the second one produces the rate the dashboard shows.
	time.Sleep(5 * time.Second)
	s.sample(time.Now())
	time.Sleep(5 * time.Second)
	s.sample(time.Now())
	ticker := time.NewTicker(Interval)
	defer ticker.Stop()
	for now := range ticker.C {
		s.sample(now)
	}
}

// sample refreshes the usage of every guest and computes the CPU rate from the
// previous reading.
func (s *GuestSampler) sample(now time.Time) {
	snapshots, err := guestReadStats()
	if err != nil {
		s.report(err)
		return
	}
	s.report(nil)

	s.mu.Lock()
	defer s.mu.Unlock()
	seconds := now.Sub(s.lastAt).Seconds()
	usage := make(map[string]GuestUsage, len(snapshots))
	last := make(map[string]guestSnapshot, len(snapshots))
	for _, cur := range snapshots {
		item := GuestUsage{
			Name:     cur.name,
			State:    cur.state,
			VCPU:     cur.vcpu,
			MemUsed:  guestMemoryUsed(cur),
			MemTotal: cur.memTotal,
			At:       now.Unix(),
		}
		if prev, ok := s.last[cur.name]; ok {
			item.CPU = guestCPUUsage(prev, cur, seconds)
		}
		usage[cur.name] = item
		last[cur.name] = cur
	}
	s.usage, s.last, s.lastAt, s.at = usage, last, now, now.Unix()
}

// report logs a sampling failure once, then only when the message changes, so
// a host without libvirt does not fill the log every interval.
func (s *GuestSampler) report(err error) {
	message := ""
	if err != nil {
		message = err.Error()
	}
	s.mu.Lock()
	changed := message != s.lastErr
	s.lastErr = message
	s.mu.Unlock()
	if !changed {
		return
	}
	if message == "" {
		libstar.Info("metrics: guest statistics available again")
		return
	}
	libstar.Warn("metrics: guest statistics unavailable: %s", message)
}

// Snapshot returns the time of the newest sample (0 before the first one) and
// the usage of every guest, busiest first.
func (s *GuestSampler) Snapshot() (int64, []GuestUsage) {
	s.mu.RLock()
	at := s.at
	items := make([]GuestUsage, 0, len(s.usage))
	for _, item := range s.usage {
		items = append(items, item)
	}
	s.mu.RUnlock()
	sort.Slice(items, func(i, j int) bool {
		if items[i].CPU != items[j].CPU {
			return items[i].CPU > items[j].CPU
		}
		return items[i].Name < items[j].Name
	})
	return at, items
}

// guestCPUUsage converts the CPU time consumed since the previous sample into a
// percentage of the guest's vCPUs: 100% means every vCPU was busy.
func guestCPUUsage(prev, cur guestSnapshot, seconds float64) float64 {
	if seconds <= 0 || cur.vcpu == 0 || cur.cpuTime < prev.cpuTime {
		return 0
	}
	cpu := float64(cur.cpuTime-prev.cpuTime) / float64(time.Second) / seconds / float64(cur.vcpu) * 100
	return math.Min(100, math.Max(0, cpu))
}

// guestMemoryUsed derives the guest's used memory. available and unused are
// reported by the guest, so they are preferred; without a balloon driver the
// qemu resident size is the only estimate left. A zero result means unknown.
func guestMemoryUsed(cur guestSnapshot) uint64 {
	if cur.memTotal == 0 {
		return 0
	}
	for _, free := range []uint64{cur.memAvail, cur.memUnused} {
		if free > 0 && free < cur.memTotal {
			return cur.memTotal - free
		}
	}
	if cur.memRSS > 0 && cur.memRSS < cur.memTotal {
		return cur.memRSS
	}
	return 0
}

// parseDomStats decodes the key=value blocks printed by `virsh domstats`:
//
//	Domain: 'demo'
//	  state.state=1
//	  cpu.time=45123456789
//	  balloon.current=2097152
func parseDomStats(text string) []guestSnapshot {
	snapshots := make([]guestSnapshot, 0, 8)
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if name, ok := domStatsHeader(line); ok {
			snapshots = append(snapshots, guestSnapshot{name: name, vcpu: 1})
			continue
		}
		if len(snapshots) == 0 {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		cur := &snapshots[len(snapshots)-1]
		key = strings.TrimSpace(key)
		switch key {
		case "state.state":
			cur.state = compute.DomainState2Str(compute.DomainState(parseStatUint(value)))
		case "cpu.time":
			cur.cpuTime = parseStatUint(value)
		case "balloon.current":
			cur.memTotal = parseStatUint(value)
		case "balloon.available":
			cur.memAvail = parseStatUint(value)
		case "balloon.unused":
			cur.memUnused = parseStatUint(value)
		case "balloon.rss":
			cur.memRSS = parseStatUint(value)
		case "vcpu.current", "vcpu.maximum":
			if count := uint(parseStatUint(value)); count > cur.vcpu {
				cur.vcpu = count
			}
		default:
			// vcpu.<n>.time counts one vCPU; the highest index also gives the
			// number of vCPUs when the explicit fields are missing.
			if index, ok := vcpuTimeIndex(key); ok && uint(index)+1 > cur.vcpu {
				cur.vcpu = uint(index) + 1
			}
		}
	}
	return snapshots
}

// domStatsHeader splits "Domain: 'name'" into the domain name.
func domStatsHeader(line string) (string, bool) {
	if !strings.HasPrefix(line, "Domain:") {
		return "", false
	}
	name := strings.TrimSpace(strings.TrimPrefix(line, "Domain:"))
	name = strings.TrimSuffix(strings.TrimPrefix(name, "'"), "'")
	if name == "" {
		return "", false
	}
	return name, true
}

// vcpuTimeIndex returns N for the "vcpu.<N>.time" key.
func vcpuTimeIndex(key string) (int, bool) {
	parts := strings.Split(key, ".")
	if len(parts) != 3 || parts[0] != "vcpu" || parts[2] != "time" {
		return 0, false
	}
	index, err := strconv.Atoi(parts[1])
	if err != nil || index < 0 {
		return 0, false
	}
	return index, true
}

// parseStatUint reads a libvirt counter. Every value used here is a
// non-negative integer, but a decimal form is accepted as well.
func parseStatUint(text string) uint64 {
	text = strings.TrimSpace(text)
	if text == "" {
		return 0
	}
	if value, err := strconv.ParseUint(text, 10, 64); err == nil {
		return value
	}
	if value, err := strconv.ParseFloat(text, 64); err == nil && value > 0 {
		return uint64(value)
	}
	return 0
}
