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

// GuestUsage is the sampled CPU, memory and disk usage of one guest.
type GuestUsage struct {
	Name      string  `json:"name"`
	UUID      string  `json:"uuid,omitempty"` // domain UUID, for UUID-based ownership grants
	State     string  `json:"state"`
	VCPU      uint    `json:"vcpu"`
	CPU       float64 `json:"cpu"`       // percent of the guest's allocated vCPUs
	MemUsed   uint64  `json:"memUsed"`   // KiB
	MemTotal  uint64  `json:"memTotal"`  // KiB
	DiskRead  float64 `json:"diskRead"`  // bytes per second read from the guest's disks
	DiskWrite float64 `json:"diskWrite"` // bytes per second written to the guest's disks
	At        int64   `json:"at"`        // unix time of the sample
}

// guestSnapshot is one raw `virsh domstats` reading. CPU time is nanoseconds
// summed over all vCPUs, every memory counter is KiB, every block counter is
// bytes.
type guestSnapshot struct {
	name      string
	uuid      string // resolved separately: domstats does not print the UUID
	state     string
	vcpu      uint
	cpuTime   uint64
	memTotal  uint64 // balloon.current
	memAvail  uint64 // balloon.available, reported by the guest
	memUnused uint64 // balloon.unused, reported by the balloon driver
	memRSS    uint64 // balloon.rss, the qemu process size on the host
	blocks    map[string]blockCounters
}

// blockCounters is the read/write counter of one block device, keyed by its
// position in the domstats output rather than by name, because the name line
// may follow the counters.
type blockCounters struct {
	read  uint64
	write uint64
}

// GuestHistoryWindow is how much guest history is retained for the dashboard
// chart.
const GuestHistoryWindow = time.Hour

// GuestRange1h is the window the guest usage chart queries.
const GuestRange1h = "1h"

// GuestPoint is one aggregated sample of the guest history: CPU is a
// percentage over every included guest and read/write are bytes per second.
type GuestPoint struct {
	Time  int64   `json:"t"`
	CPU   float64 `json:"cpu"`
	Read  float64 `json:"read"`
	Write float64 `json:"write"`
}

// guestPoint is one per-guest history entry. CPU is relative to the guest's
// own vCPUs, so vcpu keeps the weight used when aggregating several guests.
type guestPoint struct {
	at    int64
	cpu   float64
	read  float64
	write float64
	vcpu  uint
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
		"--state", "--cpu-total", "--balloon", "--vcpu", "--block")
	if err != nil {
		return nil, err
	}
	snapshots := parseDomStats(out)
	// domstats identifies a domain by name only, while ownership grants may be
	// stored by UUID. Enrich the samples so the usage endpoints can apply the
	// same UUID/name ownership predicate as the instance list.
	if uuids, err := readDomainUUIDs(); err == nil {
		for i := range snapshots {
			snapshots[i].uuid = uuids[snapshots[i].name]
		}
	}
	return snapshots, nil
}

// readDomainUUIDs resolves every domain name to its UUID. It runs at the
// sampler cadence (not per dashboard request) so the usage handlers stay
// in-memory. A failure leaves the UUIDs empty and name-based grants still work.
func readDomainUUIDs() (map[string]string, error) {
	domains, err := compute.ListDomains()
	if err != nil {
		return nil, err
	}
	uuids := make(map[string]string, len(domains))
	for _, dom := range domains {
		if dom.Name != "" && dom.UUID != "" {
			uuids[dom.Name] = dom.UUID
		}
	}
	return uuids, nil
}

// GuestSampler keeps the newest usage of every active guest. libvirt reports
// monotonically growing counters, so a percentage needs the previous reading;
// only the newest snapshot is kept.
type GuestSampler struct {
	mu      sync.RWMutex
	usage   map[string]GuestUsage
	last    map[string]guestSnapshot
	history map[string][]guestPoint
	lastAt  time.Time
	at      int64
	lastErr string
}

// GUESTS is the process-wide guest sampler, started by Start.
var GUESTS = &GuestSampler{
	usage:   make(map[string]GuestUsage),
	last:    make(map[string]guestSnapshot),
	history: make(map[string][]guestPoint),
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

// sample refreshes the usage of every guest, computes the CPU and disk rates
// from the previous reading and appends one history point per guest.
func (s *GuestSampler) sample(now time.Time) {
	snapshots, err := guestReadStats()
	if err != nil {
		s.report(err)
		return
	}
	s.report(nil)

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.history == nil {
		s.history = make(map[string][]guestPoint)
	}
	seconds := now.Sub(s.lastAt).Seconds()
	usage := make(map[string]GuestUsage, len(snapshots))
	last := make(map[string]guestSnapshot, len(snapshots))
	for _, cur := range snapshots {
		item := GuestUsage{
			Name:     cur.name,
			UUID:     cur.uuid,
			State:    cur.state,
			VCPU:     cur.vcpu,
			MemUsed:  guestMemoryUsed(cur),
			MemTotal: cur.memTotal,
			At:       now.Unix(),
		}
		if prev, ok := s.last[cur.name]; ok {
			item.CPU = guestCPUUsage(prev, cur, seconds)
			item.DiskRead, item.DiskWrite = guestDiskRates(prev, cur, seconds)
			// The first reading only primes the counters; recording it would
			// plot a fake idle point before the first real interval.
			s.history[cur.name] = append(s.history[cur.name], guestPoint{
				at:    now.Unix(),
				cpu:   item.CPU,
				read:  item.DiskRead,
				write: item.DiskWrite,
				vcpu:  cur.vcpu,
			})
		}
		usage[cur.name] = item
		last[cur.name] = cur
	}
	s.trimHistory(now)
	s.usage, s.last, s.lastAt, s.at = usage, last, now, now.Unix()
}

// trimHistory drops the samples that fell out of the retained window. A guest
// that stopped keeps its history until the window passes, so the chart still
// shows what the guests that ran in the window actually did.
func (s *GuestSampler) trimHistory(now time.Time) {
	cutoff := now.Add(-GuestHistoryWindow).Unix()
	for name, series := range s.history {
		trim := 0
		for trim < len(series) && series[trim].at < cutoff {
			trim++
		}
		if trim == 0 {
			continue
		}
		if trim == len(series) {
			delete(s.history, name)
			continue
		}
		s.history[name] = append([]guestPoint(nil), series[trim:]...)
	}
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

// DiskRate returns the summed disk throughput of the newest guest sample, in
// bytes per second. The host history samples it to plot all guests together.
func (s *GuestSampler) DiskRate() (float64, float64) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var read, write float64
	for _, item := range s.usage {
		read += item.DiskRead
		write += item.DiskWrite
	}
	return read, write
}

// GuestSeries is one guest's monitoring data: the newest sample and the
// retained history of that guest, so the UI can draw a line per guest.
type GuestSeries struct {
	Name   string       `json:"name"`
	UUID   string       `json:"uuid,omitempty"` // domain UUID, when the sampler resolved it
	State  string       `json:"state"`
	VCPU   uint         `json:"vcpu"`
	CPU    float64      `json:"cpu"`   // newest sample, percent of the guest's vCPUs
	Read   float64      `json:"read"`  // newest disk read, bytes per second
	Write  float64      `json:"write"` // newest disk write, bytes per second
	At     int64        `json:"at"`    // unix time of the newest sample
	Points []GuestPoint `json:"points"`
}

// Series returns the retained history of every guest accepted by keep since
// the given unix time, plus each guest's newest sample. Guests that are not
// sampled right now are not returned; their retained points stay in memory
// until the window passes.
func (s *GuestSampler) Series(since int64, keep func(name string) bool) []GuestSeries {
	s.mu.RLock()
	defer s.mu.RUnlock()

	out := make([]GuestSeries, 0, len(s.usage))
	for name, item := range s.usage {
		if keep != nil && !keep(name) {
			continue
		}
		series := GuestSeries{
			Name:   name,
			UUID:   item.UUID,
			State:  item.State,
			VCPU:   item.VCPU,
			CPU:    item.CPU,
			Read:   item.DiskRead,
			Write:  item.DiskWrite,
			At:     item.At,
			Points: []GuestPoint{},
		}
		for _, p := range s.history[name] {
			if p.at < since {
				continue
			}
			series.Points = append(series.Points, GuestPoint{
				Time:  p.at,
				CPU:   p.cpu,
				Read:  p.read,
				Write: p.write,
			})
		}
		out = append(out, series)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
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

// guestDiskRates sums the per-device block throughput between two readings.
// Devices are matched by their domstats position: a hot-plugged disk has no
// previous counter and contributes nothing until the next sample.
func guestDiskRates(prev, cur guestSnapshot, seconds float64) (float64, float64) {
	if seconds <= 0 {
		return 0, 0
	}
	var read, write float64
	for index, device := range cur.blocks {
		before, ok := prev.blocks[index]
		if !ok {
			continue
		}
		read += rate(before.read, device.read, seconds)
		write += rate(before.write, device.write, seconds)
	}
	return read, write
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
			// block.<n>.rd.bytes / wr.bytes are the per-device counters.
			if index, field, ok := blockCounterKey(key); ok {
				if cur.blocks == nil {
					cur.blocks = make(map[string]blockCounters)
				}
				device := cur.blocks[index]
				switch field {
				case "rd.bytes":
					device.read = parseStatUint(value)
				case "wr.bytes":
					device.write = parseStatUint(value)
				}
				cur.blocks[index] = device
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

// blockCounterKey splits "block.<N>.rd.bytes" into the device index and the
// counter field. Names, capacities and the other block fields are ignored.
func blockCounterKey(key string) (string, string, bool) {
	parts := strings.Split(key, ".")
	if len(parts) != 4 || parts[0] != "block" || parts[1] == "" {
		return "", "", false
	}
	if _, err := strconv.Atoi(parts[1]); err != nil {
		return "", "", false
	}
	field := parts[2] + "." + parts[3]
	if field != "rd.bytes" && field != "wr.bytes" {
		return "", "", false
	}
	return parts[1], field, true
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
