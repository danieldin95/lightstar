package metrics

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCPUUsage(t *testing.T) {
	prev := cpuTimes{total: 1000, idle: 800}
	cur := cpuTimes{total: 2000, idle: 1400}
	if got := cpuUsage(prev, cur); got != 40 {
		t.Fatalf("cpuUsage = %v, want 40", got)
	}
	if got := cpuUsage(cur, prev); got != 0 {
		t.Fatalf("cpuUsage with a reset = %v, want 0", got)
	}
}

func TestLatestCPU(t *testing.T) {
	s := &Sampler{}
	if _, at := s.LatestCPU(); !at.IsZero() {
		t.Fatalf("empty sampler reported a sample at %v", at)
	}
	s.samples = []sample{{at: 30, cpu: 55}, {at: 60, cpu: 0}}
	if utilization, at := s.LatestCPU(); utilization != 0 || at.Unix() != 60 {
		t.Fatalf("latest CPU = %v at %v, want the idle sample at 60", utilization, at)
	}
}

func TestRate(t *testing.T) {
	if got := rate(100, 700, 30); got != 20 {
		t.Fatalf("rate = %v, want 20", got)
	}
	if got := rate(700, 100, 30); got != 0 {
		t.Fatalf("rate with a reset = %v, want 0", got)
	}
	if got := rate(100, 200, 0); got != 0 {
		t.Fatalf("rate without a period = %v, want 0", got)
	}
}

func TestReadCPU(t *testing.T) {
	path := filepath.Join(t.TempDir(), "stat")
	body := "cpu  100 0 100 700 100 0 0 0 0 0\ncpu0 1 2 3 4\n"
	if err := os.WriteFile(path, []byte(body), 0644); err != nil {
		t.Fatal(err)
	}
	got, err := readCPU(path)
	if err != nil {
		t.Fatalf("readCPU: %v", err)
	}
	if got.total != 1000 || got.idle != 800 {
		t.Fatalf("readCPU = %+v, want total 1000 idle 800", got)
	}
}

func TestPhysicalNICs(t *testing.T) {
	root := t.TempDir()
	for _, dir := range []string{
		"em1/device",
		"p2p1/device",
		"p2p1_0/device/physfn",
		"lo",
	} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0755); err != nil {
			t.Fatal(err)
		}
	}
	got := physicalNICs(root)
	if len(got) != 2 || got[0] != "em1" || got[1] != "p2p1" {
		t.Fatalf("physicalNICs = %v, want [em1 p2p1]", got)
	}
}

func TestQueryPerNICAndAll(t *testing.T) {
	now := time.Now().Unix()
	s := &Sampler{
		samples: []sample{
			{
				at:        now - 60,
				cpu:       10,
				rx:        map[string]float64{"em1": 100, "p2p1": 50},
				tx:        map[string]float64{"em1": 200, "p2p1": 60},
				diskRead:  1000,
				diskWrite: 2000,
			},
			{
				at:        now - 30,
				cpu:       20,
				rx:        map[string]float64{"em1": 300, "p2p1": 70},
				tx:        map[string]float64{"em1": 400, "p2p1": 80},
				diskRead:  3000,
				diskWrite: 4000,
			},
		},
		names: []string{"em1", "p2p1"},
	}
	res, err := s.Query(Range2h, "em1")
	if err != nil {
		t.Fatalf("query em1: %v", err)
	}
	if len(res.Points) != 2 || res.Step != 30 {
		t.Fatalf("unexpected series: %+v", res)
	}
	if res.End-res.Start != 2*60*60 {
		t.Fatalf("window = %d, want 2h", res.End-res.Start)
	}
	if res.Points[0].CPU != 10 || res.Points[1].CPU != 20 {
		t.Fatalf("unexpected cpu: %+v", res.Points)
	}
	if res.Points[1].RX != 300 || res.Points[1].TX != 400 {
		t.Fatalf("unexpected em1 rates: %+v", res.Points[1])
	}
	if res.Points[1].DiskRead != 3000 || res.Points[1].DiskWrite != 4000 {
		t.Fatalf("unexpected guest disk rates: %+v", res.Points[1])
	}
	if len(res.NICs) != 2 || res.NICs[0].Name != "em1" {
		t.Fatalf("unexpected nics: %+v", res.NICs)
	}

	all, err := s.Query(Range2h, "")
	if err != nil {
		t.Fatalf("query all: %v", err)
	}
	if all.Points[1].RX != 370 || all.Points[1].TX != 480 {
		t.Fatalf("unexpected aggregate rates: %+v", all.Points[1])
	}
}

func TestQuery24hAggregates(t *testing.T) {
	now := time.Now().Unix()
	base := (now - 900) / 300 * 300
	samples := make([]sample, 0, 20)
	for i := 0; i < 20; i++ {
		at := base + int64(i*30)
		samples = append(samples, sample{
			at:        at,
			cpu:       float64(i * 5),
			rx:        map[string]float64{"em1": float64(i * 10)},
			tx:        map[string]float64{"em1": float64(i * 20)},
			diskRead:  float64(i * 1000),
			diskWrite: float64(i * 2000),
		})
	}
	s := &Sampler{samples: samples, names: []string{"em1"}}
	res, err := s.Query(Range24h, "em1")
	if err != nil {
		t.Fatalf("query 24h: %v", err)
	}
	if res.Step != 300 {
		t.Fatalf("step = %d, want 300", res.Step)
	}
	if res.End-res.Start != 24*60*60 {
		t.Fatalf("window = %d, want 24h", res.End-res.Start)
	}
	if len(res.Points) != 2 {
		t.Fatalf("points = %d, want 2 (two 5m buckets): %+v", len(res.Points), res.Points)
	}
	if res.Points[0].CPU != 22.5 {
		t.Fatalf("first bucket cpu = %v, want 22.5", res.Points[0].CPU)
	}
	if res.Points[1].CPU != 72.5 {
		t.Fatalf("second bucket cpu = %v, want 72.5", res.Points[1].CPU)
	}
	// Rates are averaged inside the bucket, not summed.
	if res.Points[0].DiskRead != 4500 || res.Points[0].DiskWrite != 9000 {
		t.Fatalf("first bucket disk = %v/%v, want 4500/9000",
			res.Points[0].DiskRead, res.Points[0].DiskWrite)
	}
	if res.Points[1].DiskRead != 14500 || res.Points[1].DiskWrite != 29000 {
		t.Fatalf("second bucket disk = %v/%v, want 14500/29000",
			res.Points[1].DiskRead, res.Points[1].DiskWrite)
	}
}

func TestBridgeNICs(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"virbr0", "br0"} {
		if err := os.MkdirAll(filepath.Join(root, name, "bridge"), 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(root, "em1", "device"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "lo"), 0755); err != nil {
		t.Fatal(err)
	}
	got := bridgeNICs(root)
	if len(got) != 2 || got[0] != "br0" || got[1] != "virbr0" {
		t.Fatalf("bridgeNICs = %v, want [br0 virbr0]", got)
	}
}

func TestBridgeSeries(t *testing.T) {
	now := time.Now().Unix()
	s := &Sampler{samples: []sample{
		{at: now - 60, vrx: map[string]float64{"virbr0": 100}, vtx: map[string]float64{"virbr0": 200}},
		{at: now - 30, vrx: map[string]float64{"virbr0": 300}, vtx: map[string]float64{"virbr0": 400}},
	}}
	points := s.Bridge("virbr0", now-45)
	if len(points) != 1 || points[0].Time != now-30 || points[0].RX != 300 || points[0].TX != 400 {
		t.Fatalf("bridge series = %+v", points)
	}
	if points := s.Bridge("missing", now-60); len(points) != 2 || points[0].RX != 0 {
		t.Fatalf("missing bridge = %+v", points)
	}
}

func TestBridgeRange(t *testing.T) {
	// Two aligned buckets of two samples each: the coarse chart keeps one
	// point per bucket with the mean rate, in the same bytes/s unit.
	base := time.Now().Unix() / 120 * 120
	s := &Sampler{samples: []sample{
		{at: base, vrx: map[string]float64{"virbr0": 100}, vtx: map[string]float64{"virbr0": 20}},
		{at: base + 30, vrx: map[string]float64{"virbr0": 300}, vtx: map[string]float64{"virbr0": 40}},
		{at: base + 120, vrx: map[string]float64{"virbr0": 500}, vtx: map[string]float64{"virbr0": 60}},
		{at: base + 150, vrx: map[string]float64{"virbr0": 700}, vtx: map[string]float64{"virbr0": 80}},
	}}
	points := s.BridgeRange("virbr0", base-1, 120)
	if len(points) != 2 {
		t.Fatalf("bridge range = %d points, want 2: %+v", len(points), points)
	}
	if points[0].Time != base || points[0].RX != 200 || points[0].TX != 30 {
		t.Fatalf("first bucket = %+v, want rx 200 / tx 30", points[0])
	}
	if points[1].Time != base+120 || points[1].RX != 600 || points[1].TX != 70 {
		t.Fatalf("second bucket = %+v, want rx 600 / tx 70", points[1])
	}
	// A step at the sampling period keeps the raw points.
	if raw := s.BridgeRange("virbr0", base-1, 30); len(raw) != 4 {
		t.Fatalf("raw bridge range = %d points, want 4", len(raw))
	}
}

func TestQueryRejectsUnknownRange(t *testing.T) {
	s := &Sampler{}
	if _, err := s.Query("7d", ""); err == nil {
		t.Fatal("expected an error for an unknown range")
	}
}
