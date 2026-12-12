package metrics

import (
	"errors"
	"testing"
	"time"
)

var errStatUnavailable = errors.New("virsh domstats: unavailable")

// domStatsFixture is the shape `virsh domstats --state --cpu-total --balloon
// --vcpu --block` prints for two guests.
const domStatsFixture = `Domain: 'demo-vm'
  state.state=1
  state.reason=1
  cpu.time=45123456789
  cpu.user=32000000000
  cpu.system=13000000000
  balloon.current=2097152
  balloon.maximum=4194304
  balloon.swap_in=0
  balloon.swap_out=0
  balloon.major_fault=0
  balloon.minor_fault=0
  balloon.unused=1700000
  balloon.available=1572864
  balloon.rss=900000
  vcpu.0.state=1
  vcpu.0.time=22561728394
  vcpu.0.wait=0
  vcpu.1.state=1
  vcpu.1.time=22561728395
  block.0.name=vda
  block.0.rd.bytes=1048576
  block.0.wr.bytes=2097152
  block.1.name=vdb
  block.1.rd.bytes=4096
  block.1.wr.bytes=8192
Domain: 'idle-vm'
  state.state=3
  cpu.time=1000
  balloon.current=1048576
`

func TestParseDomStats(t *testing.T) {
	got := parseDomStats(domStatsFixture)
	if len(got) != 2 {
		t.Fatalf("parsed %d guests, want 2: %+v", len(got), got)
	}
	demo := got[0]
	if demo.name != "demo-vm" || demo.state != "running" {
		t.Fatalf("demo identity = %+v", demo)
	}
	if demo.vcpu != 2 {
		t.Fatalf("demo vcpu = %d, want 2", demo.vcpu)
	}
	if demo.cpuTime != 45123456789 {
		t.Fatalf("demo cpu time = %d", demo.cpuTime)
	}
	if demo.memTotal != 2097152 || demo.memAvail != 1572864 ||
		demo.memUnused != 1700000 || demo.memRSS != 900000 {
		t.Fatalf("demo memory = %+v", demo)
	}
	if len(demo.blocks) != 2 ||
		demo.blocks["0"].read != 1048576 || demo.blocks["0"].write != 2097152 ||
		demo.blocks["1"].read != 4096 || demo.blocks["1"].write != 8192 {
		t.Fatalf("demo blocks = %+v", demo.blocks)
	}
	paused := got[1]
	if paused.name != "idle-vm" || paused.state != "paused" {
		t.Fatalf("idle identity = %+v", paused)
	}
	// A guest without vcpu counters still divides by one vCPU, and a guest
	// without block counters has no disk devices.
	if paused.vcpu != 1 {
		t.Fatalf("idle vcpu = %d, want 1", paused.vcpu)
	}
	if len(paused.blocks) != 0 {
		t.Fatalf("idle blocks = %+v", paused.blocks)
	}
	if paused.memTotal != 1048576 {
		t.Fatalf("idle memory = %+v", paused)
	}
}

func TestParseDomStatsEmpty(t *testing.T) {
	if got := parseDomStats(""); len(got) != 0 {
		t.Fatalf("empty output parsed as %+v", got)
	}
	if got := parseDomStats("\n\n"); len(got) != 0 {
		t.Fatalf("blank output parsed as %+v", got)
	}
}

func TestGuestCPUUsage(t *testing.T) {
	prev := guestSnapshot{name: "demo", vcpu: 2, cpuTime: 1e9}
	// One second of wall time, two seconds of CPU time on two vCPUs: both
	// cores were busy the whole time.
	cur := guestSnapshot{name: "demo", vcpu: 2, cpuTime: 3e9}
	if got := guestCPUUsage(prev, cur, 1); got != 100 {
		t.Fatalf("busy = %v, want 100", got)
	}
	cur.cpuTime = 2e9
	if got := guestCPUUsage(prev, cur, 1); got != 50 {
		t.Fatalf("half busy = %v, want 50", got)
	}
	// A guest that was restarted reports a smaller counter.
	cur.cpuTime = 0
	if got := guestCPUUsage(prev, cur, 1); got != 0 {
		t.Fatalf("reset = %v, want 0", got)
	}
	if got := guestCPUUsage(prev, guestSnapshot{vcpu: 2, cpuTime: 3e9}, 0); got != 0 {
		t.Fatalf("without a period = %v, want 0", got)
	}
}

func TestGuestMemoryUsed(t *testing.T) {
	cases := []struct {
		name string
		in   guestSnapshot
		want uint64
	}{
		{"available wins", guestSnapshot{memTotal: 2048, memAvail: 1024, memUnused: 512, memRSS: 2000}, 1024},
		{"unused fallback", guestSnapshot{memTotal: 2048, memUnused: 512, memRSS: 2000}, 1536},
		{"rss fallback", guestSnapshot{memTotal: 2048, memRSS: 900}, 900},
		{"unknown without balloon", guestSnapshot{memTotal: 2048}, 0},
		{"unknown without memory", guestSnapshot{memAvail: 1024}, 0},
	}
	for _, c := range cases {
		if got := guestMemoryUsed(c.in); got != c.want {
			t.Fatalf("%s = %d, want %d", c.name, got, c.want)
		}
	}
}

func TestGuestSamplerSample(t *testing.T) {
	old := guestReadStats
	t.Cleanup(func() { guestReadStats = old })

	first := []guestSnapshot{
		{name: "demo-vm", state: "running", vcpu: 2, cpuTime: 1e9,
			memTotal: 2048, memAvail: 1024},
		{name: "idle-vm", state: "running", vcpu: 1, cpuTime: 1e9,
			memTotal: 1024, memAvail: 1024},
	}
	second := []guestSnapshot{
		// Two vCPUs busy for the whole ten second window consume twenty
		// seconds of CPU time.
		{name: "demo-vm", state: "running", vcpu: 2, cpuTime: 1e9 + 20e9,
			memTotal: 2048, memAvail: 512},
		{name: "idle-vm", state: "running", vcpu: 1, cpuTime: 1e9,
			memTotal: 1024, memAvail: 1024},
	}
	call := 0
	guestReadStats = func() ([]guestSnapshot, error) {
		call++
		if call == 1 {
			return first, nil
		}
		return second, nil
	}

	s := &GuestSampler{usage: map[string]GuestUsage{}, last: map[string]guestSnapshot{}}
	start := time.Unix(1_700_000_000, 0)
	s.sample(start)
	if at, items := s.Snapshot(); at != start.Unix() || len(items) != 2 {
		t.Fatalf("first sample = %d, %+v", at, items)
	}
	// The first reading only primes the counters, so no rate is known yet.
	for _, item := range mustSnapshot(t, s) {
		if item.CPU != 0 {
			t.Fatalf("first sample cpu of %s = %v, want 0", item.Name, item.CPU)
		}
	}
	s.sample(start.Add(10 * time.Second))

	items := mustSnapshot(t, s)
	if len(items) != 2 {
		t.Fatalf("items = %+v", items)
	}
	demo := items[0]
	if demo.Name != "demo-vm" || demo.CPU != 100 {
		t.Fatalf("busy guest = %+v", demo)
	}
	// available dropped from 1024 to 512 KiB of 2048 KiB.
	if demo.MemUsed != 1536 || demo.MemTotal != 2048 {
		t.Fatalf("busy guest memory = %+v", demo)
	}
	if demo.VCPU != 2 || demo.State != "running" || demo.At != start.Add(10*time.Second).Unix() {
		t.Fatalf("busy guest fields = %+v", demo)
	}
	if idle := items[1]; idle.Name != "idle-vm" || idle.CPU != 0 || idle.MemUsed != 0 {
		t.Fatalf("idle guest = %+v", idle)
	}
}

func TestGuestSamplerDropsStoppedGuests(t *testing.T) {
	old := guestReadStats
	t.Cleanup(func() { guestReadStats = old })

	guestReadStats = func() ([]guestSnapshot, error) {
		return []guestSnapshot{{name: "demo-vm", state: "running", vcpu: 1, memTotal: 1024}}, nil
	}
	s := &GuestSampler{usage: map[string]GuestUsage{}, last: map[string]guestSnapshot{}}
	s.sample(time.Unix(1_700_000_000, 0))
	if _, items := s.Snapshot(); len(items) != 1 {
		t.Fatalf("items = %+v", items)
	}
	guestReadStats = func() ([]guestSnapshot, error) { return nil, nil }
	s.sample(time.Unix(1_700_000_030, 0))
	if _, items := s.Snapshot(); len(items) != 0 {
		t.Fatalf("stopped guest kept: %+v", items)
	}
}

func TestGuestSamplerKeepsReadingOnError(t *testing.T) {
	old := guestReadStats
	t.Cleanup(func() { guestReadStats = old })

	guestReadStats = func() ([]guestSnapshot, error) {
		return []guestSnapshot{{name: "demo-vm", state: "running", vcpu: 1, memTotal: 1024}}, nil
	}
	s := &GuestSampler{usage: map[string]GuestUsage{}, last: map[string]guestSnapshot{}}
	now := time.Unix(1_700_000_000, 0)
	s.sample(now)
	guestReadStats = func() ([]guestSnapshot, error) {
		return nil, errStatUnavailable
	}
	s.sample(now.Add(30 * time.Second))
	// A failed read must not wipe the panel; the last values stay visible.
	if _, items := s.Snapshot(); len(items) != 1 {
		t.Fatalf("usage dropped on error: %+v", items)
	}
}

func TestGuestDiskRates(t *testing.T) {
	prev := guestSnapshot{blocks: map[string]blockCounters{
		"0": {read: 1000, write: 2000},
		"1": {read: 500, write: 400},
	}}
	cur := guestSnapshot{blocks: map[string]blockCounters{
		"0": {read: 3000, write: 6000},
		// A write counter that went backwards means the device was reset.
		"1": {read: 500, write: 100},
		// A hot-plugged device has no previous counter.
		"2": {read: 1 << 20, write: 1 << 20},
	}}
	read, write := guestDiskRates(prev, cur, 2)
	if read != 1000 || write != 2000 {
		t.Fatalf("rates = %v/%v, want 1000/2000", read, write)
	}
	if read, write := guestDiskRates(prev, cur, 0); read != 0 || write != 0 {
		t.Fatalf("rates without a period = %v/%v", read, write)
	}
	// A new guest has no previous reading at all.
	if read, write := guestDiskRates(guestSnapshot{}, cur, 2); read != 0 || write != 0 {
		t.Fatalf("rates without history = %v/%v", read, write)
	}
}

func TestGuestDiskRate(t *testing.T) {
	s := &GuestSampler{usage: map[string]GuestUsage{
		"vm-a": {Name: "vm-a", DiskRead: 1000, DiskWrite: 2000},
		"vm-b": {Name: "vm-b", DiskRead: 500, DiskWrite: 0},
	}}
	read, write := s.DiskRate()
	if read != 1500 || write != 2000 {
		t.Fatalf("disk rate = %v/%v, want 1500/2000", read, write)
	}
	if read, write := (&GuestSampler{}).DiskRate(); read != 0 || write != 0 {
		t.Fatalf("empty disk rate = %v/%v", read, write)
	}
}

func TestGuestSamplerSeries(t *testing.T) {
	old := guestReadStats
	t.Cleanup(func() { guestReadStats = old })

	start := time.Unix(1_700_000_000, 0)
	reading := func(demoCPU uint64, read, write uint64) []guestSnapshot {
		return []guestSnapshot{
			{name: "demo-vm", state: "running", vcpu: 2, cpuTime: demoCPU,
				blocks: map[string]blockCounters{"0": {read: read, write: write}}},
			{name: "idle-vm", state: "running", vcpu: 1, cpuTime: 1e9},
		}
	}
	// First reading primes the counters; the second one covers a 30 second
	// window with both vCPUs of demo-vm busy and one read/sample.
	responses := []struct {
		at     time.Time
		guests []guestSnapshot
	}{
		{start, reading(1e9, 0, 0)},
		{start.Add(30 * time.Second), reading(1e9+60e9, 30e6, 60e6)},
		{start.Add(60 * time.Second), reading(1e9+60e9, 30e6, 60e6)},
	}
	call := 0
	guestReadStats = func() ([]guestSnapshot, error) {
		resp := responses[call]
		call++
		return resp.guests, nil
	}

	s := &GuestSampler{usage: map[string]GuestUsage{}, last: map[string]guestSnapshot{}}
	for _, resp := range responses {
		s.sample(resp.at)
	}
	series := s.Series(start.Unix(), nil)
	if len(series) != 2 {
		t.Fatalf("series = %+v", series)
	}
	// The series are sorted by name: demo-vm first, idle-vm second.
	demo, idle := series[0], series[1]
	if demo.Name != "demo-vm" || demo.VCPU != 2 || demo.State != "running" {
		t.Fatalf("demo identity = %+v", demo)
	}
	// The newest sample of demo-vm saw no CPU or disk work (the counters did
	// not advance between the second and the third reading).
	if demo.CPU != 0 || demo.Read != 0 || demo.Write != 0 {
		t.Fatalf("demo newest = %+v", demo)
	}
	if demo.At != start.Add(60*time.Second).Unix() {
		t.Fatalf("demo sample time = %d", demo.At)
	}
	// The primed reading is not plotted, so the window has two points.
	if len(demo.Points) != 2 {
		t.Fatalf("demo points = %+v", demo.Points)
	}
	busy := demo.Points[0]
	if busy.Time != start.Add(30*time.Second).Unix() || busy.CPU != 100 ||
		busy.Read != 1e6 || busy.Write != 2e6 {
		t.Fatalf("demo first point = %+v", busy)
	}
	// The counters did not advance in the third sample.
	if last := demo.Points[1]; last.CPU != 0 || last.Read != 0 || last.Write != 0 {
		t.Fatalf("demo idle point = %+v", last)
	}
	if idle.Name != "idle-vm" || idle.CPU != 0 || len(idle.Points) != 2 {
		t.Fatalf("idle series = %+v", idle)
	}

	// A guest role only gets the guests it owns.
	filtered := s.Series(start.Unix(), func(name string) bool {
		return name == "demo-vm"
	})
	if len(filtered) != 1 || filtered[0].Name != "demo-vm" || len(filtered[0].Points) != 2 {
		t.Fatalf("filtered series = %+v", filtered)
	}

	// demo-vm stops: its points stay in the window, but it is no longer
	// sampled and therefore no longer returned.
	guestReadStats = func() ([]guestSnapshot, error) {
		return []guestSnapshot{{name: "idle-vm", state: "running", vcpu: 1, cpuTime: 1e9}}, nil
	}
	s.sample(start.Add(90 * time.Second))
	series = s.Series(start.Unix(), nil)
	if len(series) != 1 || series[0].Name != "idle-vm" || len(series[0].Points) != 3 {
		t.Fatalf("stopped series = %+v", series)
	}
}

func TestGuestSamplerHistoryRetention(t *testing.T) {
	old := guestReadStats
	t.Cleanup(func() { guestReadStats = old })

	now := time.Unix(1_700_000_000, 0)
	guestReadStats = func() ([]guestSnapshot, error) {
		return []guestSnapshot{{name: "demo-vm", state: "running", vcpu: 1, cpuTime: 1e9}}, nil
	}
	s := &GuestSampler{usage: map[string]GuestUsage{}, last: map[string]guestSnapshot{}}
	s.sample(now)
	for i := 1; i <= 3; i++ {
		s.sample(now.Add(time.Duration(i) * 30 * time.Second))
	}
	if got := s.Series(now.Unix(), nil); len(got) != 1 || len(got[0].Points) != 3 {
		t.Fatalf("history = %+v", got)
	}
	// Two hours later every old sample fell out of the one hour window.
	s.sample(now.Add(2 * time.Hour))
	if got := s.Series(now.Unix(), nil); len(got) != 1 || len(got[0].Points) != 1 {
		t.Fatalf("retained history = %+v", got)
	}
}

// The dashboard ownership check accepts UUID grants, so the sampler must carry
// the domain UUID with the name-only domstats reading.
func TestGuestSamplerKeepsDomainUUID(t *testing.T) {
	old := guestReadStats
	t.Cleanup(func() { guestReadStats = old })
	guestReadStats = func() ([]guestSnapshot, error) {
		return []guestSnapshot{{name: "vm-a", uuid: "uuid-a", state: "running", vcpu: 1, memTotal: 1024}}, nil
	}
	s := &GuestSampler{usage: map[string]GuestUsage{}, last: map[string]guestSnapshot{}}
	now := time.Unix(1_700_000_000, 0)
	s.sample(now)
	s.sample(now.Add(30 * time.Second))
	_, items := s.Snapshot()
	if len(items) != 1 || items[0].UUID != "uuid-a" {
		t.Fatalf("usage uuid = %+v", items)
	}
	series := s.Series(now.Unix(), nil)
	if len(series) != 1 || series[0].UUID != "uuid-a" {
		t.Fatalf("series uuid = %+v", series)
	}
}

func mustSnapshot(t *testing.T, s *GuestSampler) []GuestUsage {
	t.Helper()
	_, items := s.Snapshot()
	if len(items) != 2 {
		t.Fatalf("items = %+v", items)
	}
	return items
}
