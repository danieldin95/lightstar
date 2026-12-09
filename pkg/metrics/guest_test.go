package metrics

import (
	"errors"
	"testing"
	"time"
)

var errStatUnavailable = errors.New("virsh domstats: unavailable")

// domStatsFixture is the shape `virsh domstats --state --cpu-total --balloon
// --vcpu` prints for two guests.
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
  vcpu.1.state=1
  vcpu.1.time=22561728395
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
	paused := got[1]
	if paused.name != "idle-vm" || paused.state != "paused" {
		t.Fatalf("idle identity = %+v", paused)
	}
	// A guest without vcpu counters still divides by one vCPU.
	if paused.vcpu != 1 {
		t.Fatalf("idle vcpu = %d, want 1", paused.vcpu)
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

func mustSnapshot(t *testing.T, s *GuestSampler) []GuestUsage {
	t.Helper()
	_, items := s.Snapshot()
	if len(items) != 2 {
		t.Fatalf("items = %+v", items)
	}
	return items
}
