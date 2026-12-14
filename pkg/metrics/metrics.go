package metrics

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// Interval is the sampling period. Two hours is 240 points, 24 hours is
	// kept in memory at the same resolution and downsampled when queried.
	Interval = 30 * time.Second
	// Retention is how much history the sampler keeps.
	Retention = 24 * time.Hour
	// Bucket24h is the aggregation width used by the 24h chart.
	Bucket24h = 5 * time.Minute

	Range2h  = "2h"
	Range24h = "24h"
)

// Point is one CPU/network sample returned to the UI. RX and TX are bytes per
// second for the selected interface, or the sum over all physical interfaces;
// DiskRead and DiskWrite are the bytes per second of every guest's disks.
type Point struct {
	Time      int64   `json:"t"`
	CPU       float64 `json:"cpu"`
	RX        float64 `json:"rx"`
	TX        float64 `json:"tx"`
	DiskRead  float64 `json:"diskRead"`
	DiskWrite float64 `json:"diskWrite"`
}

// NIC is the current rate of one physical interface, used to fill the selector.
type NIC struct {
	Name string  `json:"name"`
	RX   float64 `json:"rx"`
	TX   float64 `json:"tx"`
}

// Result is the payload of GET /api/hyper/history.
type Result struct {
	Range  string  `json:"range"`
	Start  int64   `json:"start"`
	End    int64   `json:"end"`
	Step   int     `json:"step"`
	Points []Point `json:"points"`
	NICs   []NIC   `json:"nics"`
}

type cpuTimes struct {
	total uint64
	idle  uint64
}

type netCounters struct {
	rx uint64
	tx uint64
}

type sample struct {
	at        int64
	cpu       float64
	rx        map[string]float64
	tx        map[string]float64
	diskRead  float64
	diskWrite float64
	// Bridge (virtual network) rates, keyed by the bridge interface name.
	vrx map[string]float64
	vtx map[string]float64
}

// Sampler keeps a rolling window of host CPU and physical NIC rates. It reads
// /proc/stat and /sys/class/net, so it works in the client container as well.
type Sampler struct {
	mu         sync.RWMutex
	samples    []sample
	names      []string
	lastCPU    cpuTimes
	lastNet    map[string]netCounters
	lastBridge map[string]netCounters
	lastAt     time.Time
	hasLast    bool
	sysClass   string
	procStat   string
}

// HISTORY is the process-wide sampler, started by Start.
var HISTORY = &Sampler{
	sysClass: "/sys/class/net",
	procStat: "/proc/stat",
}

// guestDiskRate returns the summed disk throughput of the newest guest sample.
// It is a variable so tests can sample the host history without a guest
// sampler.
var guestDiskRate = func() (float64, float64) {
	return GUESTS.DiskRate()
}

var once sync.Once

// Start launches the background samplers once.
func Start() {
	once.Do(func() {
		go HISTORY.loop()
		go GUESTS.loop()
		go DATASTORES.loop()
	})
}

func (s *Sampler) loop() {
	s.prime()
	// Take the first point quickly so the dashboard is not empty for a full
	// interval right after a restart; the regular cadence follows.
	time.Sleep(5 * time.Second)
	s.sampleAt(time.Now())
	ticker := time.NewTicker(Interval)
	defer ticker.Stop()
	for now := range ticker.C {
		s.sampleAt(now)
	}
}

func (s *Sampler) prime() {
	cpu, err := readCPU(s.procStat)
	if err != nil {
		return
	}
	names := physicalNICs(s.sysClass)
	net := readCounters(s.sysClass, names)
	bridges := bridgeNICs(s.sysClass)
	s.mu.Lock()
	s.lastCPU = cpu
	s.lastNet = net
	s.lastBridge = readCounters(s.sysClass, bridges)
	s.lastAt = time.Now()
	s.hasLast = true
	s.names = names
	s.mu.Unlock()
}

func (s *Sampler) sampleAt(now time.Time) {
	cpu, err := readCPU(s.procStat)
	if err != nil {
		return
	}
	names := physicalNICs(s.sysClass)
	net := readCounters(s.sysClass, names)
	bridges := bridgeNICs(s.sysClass)
	bridgeNet := readCounters(s.sysClass, bridges)
	// Read the guest sampler before taking this sampler's lock, so the two
	// samplers never nest their locks.
	diskRead, diskWrite := guestDiskRate()

	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.hasLast {
		s.lastCPU = cpu
		s.lastNet = net
		s.lastBridge = bridgeNet
		s.lastAt = now
		s.hasLast = true
		s.names = names
		return
	}
	seconds := now.Sub(s.lastAt).Seconds()
	if seconds <= 0 {
		seconds = Interval.Seconds()
	}
	sm := sample{
		at:        now.Unix(),
		cpu:       cpuUsage(s.lastCPU, cpu),
		rx:        make(map[string]float64, len(names)),
		tx:        make(map[string]float64, len(names)),
		diskRead:  diskRead,
		diskWrite: diskWrite,
		vrx:       make(map[string]float64, len(bridges)),
		vtx:       make(map[string]float64, len(bridges)),
	}
	for _, name := range names {
		prev := s.lastNet[name]
		cur := net[name]
		sm.rx[name] = rate(prev.rx, cur.rx, seconds)
		sm.tx[name] = rate(prev.tx, cur.tx, seconds)
	}
	for _, name := range bridges {
		prev := s.lastBridge[name]
		cur := bridgeNet[name]
		sm.vrx[name] = rate(prev.rx, cur.rx, seconds)
		sm.vtx[name] = rate(prev.tx, cur.tx, seconds)
	}
	s.samples = append(s.samples, sm)
	cutoff := now.Add(-Retention).Unix()
	trim := 0
	for trim < len(s.samples) && s.samples[trim].at < cutoff {
		trim++
	}
	if trim > 0 {
		s.samples = append([]sample(nil), s.samples[trim:]...)
	}
	s.names = names
	s.lastCPU = cpu
	s.lastNet = net
	s.lastBridge = bridgeNet
	s.lastAt = now
}

// LatestCPU returns the most recent host CPU sample. A zero time indicates
// that the sampler has yet to collect a point.
func (s *Sampler) LatestCPU() (float64, time.Time) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if len(s.samples) == 0 {
		return 0, time.Time{}
	}
	latest := s.samples[len(s.samples)-1]
	return latest.cpu, time.Unix(latest.at, 0)
}

// Bridge returns the retained rx/tx rates of one bridge interface since the
// given unix time. The network page uses it for the bridge traffic trend.
func (s *Sampler) Bridge(name string, since int64) []Point {
	s.mu.RLock()
	defer s.mu.RUnlock()
	points := make([]Point, 0, 128)
	for _, sm := range s.samples {
		if sm.at < since {
			continue
		}
		points = append(points, Point{Time: sm.at, RX: sm.vrx[name], TX: sm.vtx[name]})
	}
	return points
}

// BridgeRange returns the bridge rates since the given unix time, averaged into
// step-sized buckets. Rates are averaged, not summed, so a 24h point keeps the
// same bytes/s unit as the one-hour sparkline.
func (s *Sampler) BridgeRange(name string, since int64, step int64) []Point {
	if step <= int64(Interval.Seconds()) {
		return s.Bridge(name, since)
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	points := make([]Point, 0, 128)
	bucket := int64(-1)
	rx, tx := 0.0, 0.0
	count := 0
	flush := func() {
		if count == 0 {
			return
		}
		points = append(points, Point{
			Time: bucket,
			RX:   rx / float64(count),
			TX:   tx / float64(count),
		})
		rx, tx, count = 0, 0, 0
	}
	for _, sm := range s.samples {
		if sm.at < since {
			continue
		}
		key := sm.at - sm.at%step
		if key != bucket {
			flush()
			bucket = key
		}
		rx += sm.vrx[name]
		tx += sm.vtx[name]
		count++
	}
	flush()
	return points
}

// Query returns the chart series for range ("2h" or "24h") and interface
// (empty or "all" aggregates every physical interface).
func (s *Sampler) Query(rng, nic string) (Result, error) {
	if rng == "" {
		rng = Range2h
	}
	step := int64(Interval.Seconds())
	window := 2 * time.Hour
	switch rng {
	case Range2h:
	case Range24h:
		window = Retention
		step = int64(Bucket24h.Seconds())
	default:
		return Result{}, fmt.Errorf("range must be %s or %s", Range2h, Range24h)
	}
	now := time.Now()
	end := now.Unix()
	start := end - int64(window.Seconds())
	cutoff := start

	s.mu.RLock()
	raw := make([]sample, 0, len(s.samples))
	for _, sm := range s.samples {
		if sm.at >= cutoff {
			raw = append(raw, sm)
		}
	}
	names := append([]string(nil), s.names...)
	s.mu.RUnlock()

	result := Result{
		Range:  rng,
		Start:  start,
		End:    end,
		Step:   int(step),
		Points: make([]Point, 0, len(raw)),
		NICs:   make([]NIC, 0, len(names)),
	}
	if len(raw) == 0 {
		// Prime has the physical interface names even before the first sample;
		// return them so the selector is populated immediately.
		for _, name := range names {
			result.NICs = append(result.NICs, NIC{Name: name})
		}
		sort.Slice(result.NICs, func(i, j int) bool { return result.NICs[i].Name < result.NICs[j].Name })
		return result, nil
	}
	latest := raw[len(raw)-1]
	series := raw
	if step > int64(Interval.Seconds()) {
		series = aggregate(raw, step)
	}
	for _, sm := range series {
		point := Point{Time: sm.at, CPU: sm.cpu, DiskRead: sm.diskRead, DiskWrite: sm.diskWrite}
		if nic == "" || nic == "all" {
			for _, value := range sm.rx {
				point.RX += value
			}
			for _, value := range sm.tx {
				point.TX += value
			}
		} else {
			point.RX = sm.rx[nic]
			point.TX = sm.tx[nic]
		}
		result.Points = append(result.Points, point)
	}
	seen := make(map[string]bool, len(names))
	for _, name := range names {
		seen[name] = true
		result.NICs = append(result.NICs, NIC{
			Name: name,
			RX:   latest.rx[name],
			TX:   latest.tx[name],
		})
	}
	for name := range latest.rx {
		if seen[name] {
			continue
		}
		result.NICs = append(result.NICs, NIC{Name: name, RX: latest.rx[name], TX: latest.tx[name]})
	}
	sort.Slice(result.NICs, func(i, j int) bool {
		left := maxRate(result.NICs[i])
		right := maxRate(result.NICs[j])
		if left == right {
			return result.NICs[i].Name < result.NICs[j].Name
		}
		return left > right
	})
	return result, nil
}

func maxRate(nic NIC) float64 {
	if nic.RX > nic.TX {
		return nic.RX
	}
	return nic.TX
}

// aggregate averages samples into fixed buckets. Rates are averaged, not
// summed, so a 24h point keeps the same bytes/s unit as a 2h point.
func aggregate(samples []sample, step int64) []sample {
	var out []sample
	var bucket int64 = -1
	var cpu, diskRead, diskWrite float64
	rx := make(map[string]float64)
	tx := make(map[string]float64)
	count := 0
	flush := func() {
		if count == 0 {
			return
		}
		item := sample{
			at:        bucket,
			cpu:       cpu / float64(count),
			rx:        make(map[string]float64, len(rx)),
			tx:        make(map[string]float64, len(tx)),
			diskRead:  diskRead / float64(count),
			diskWrite: diskWrite / float64(count),
		}
		for name, value := range rx {
			item.rx[name] = value / float64(count)
		}
		for name, value := range tx {
			item.tx[name] = value / float64(count)
		}
		out = append(out, item)
	}
	for _, sm := range samples {
		key := sm.at - sm.at%step
		if key != bucket {
			flush()
			bucket = key
			cpu, diskRead, diskWrite = 0, 0, 0
			rx = make(map[string]float64)
			tx = make(map[string]float64)
			count = 0
		}
		cpu += sm.cpu
		diskRead += sm.diskRead
		diskWrite += sm.diskWrite
		for name, value := range sm.rx {
			rx[name] += value
		}
		for name, value := range sm.tx {
			tx[name] += value
		}
		count++
	}
	flush()
	return out
}

func cpuUsage(prev, cur cpuTimes) float64 {
	if cur.total <= prev.total || cur.idle < prev.idle {
		return 0
	}
	total := cur.total - prev.total
	idle := cur.idle - prev.idle
	if idle > total {
		idle = total
	}
	return float64(total-idle) / float64(total) * 100
}

func rate(prev, cur uint64, seconds float64) float64 {
	if seconds <= 0 || cur < prev {
		return 0
	}
	return float64(cur-prev) / seconds
}

func readCPU(path string) (cpuTimes, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return cpuTimes{}, err
	}
	line := string(data)
	if index := strings.IndexByte(line, '\n'); index >= 0 {
		line = line[:index]
	}
	fields := strings.Fields(line)
	if len(fields) < 5 || fields[0] != "cpu" {
		return cpuTimes{}, fmt.Errorf("unexpected %s format", path)
	}
	values := make([]uint64, 0, len(fields)-1)
	for _, field := range fields[1:] {
		value, err := strconv.ParseUint(field, 10, 64)
		if err != nil {
			return cpuTimes{}, err
		}
		values = append(values, value)
	}
	times := cpuTimes{}
	for _, value := range values {
		times.total += value
	}
	// idle and iowait are the fourth and fifth fields.
	if len(values) > 4 {
		times.idle = values[3] + values[4]
	} else {
		times.idle = values[3]
	}
	return times, nil
}

func physicalNICs(root string) []string {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		base := filepath.Join(root, name)
		if _, err := os.Stat(filepath.Join(base, "device")); err != nil {
			continue
		}
		// A VF has a physfn link; the PF carries the host traffic we chart.
		if _, err := os.Stat(filepath.Join(base, "device", "physfn")); err == nil {
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// bridgeNICs lists the Linux bridge interfaces (virtual network bridges such as
// virbr0). Their counters carry the traffic of every guest port on the bridge.
func bridgeNICs(root string) []string {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if name == "lo" {
			continue
		}
		if _, err := os.Stat(filepath.Join(root, name, "bridge")); err != nil {
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func readCounters(root string, names []string) map[string]netCounters {
	counters := make(map[string]netCounters, len(names))
	for _, name := range names {
		counters[name] = netCounters{
			rx: readUint(filepath.Join(root, name, "statistics", "rx_bytes")),
			tx: readUint(filepath.Join(root, name, "statistics", "tx_bytes")),
		}
	}
	return counters
}

func readUint(path string) uint64 {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	value, err := strconv.ParseUint(strings.TrimSpace(string(data)), 10, 64)
	if err != nil {
		return 0
	}
	return value
}
