package metrics

import (
	"testing"
	"time"
)

func TestDatastoreSampler(t *testing.T) {
	previous := datastoreRead
	datastoreRead = func() ([]DatastoreUsage, error) {
		return []DatastoreUsage{
			{Name: "pool-b", Capacity: 2000, Allocation: 500, Available: 1500},
			{Name: "pool-a", Capacity: 1000, Allocation: 250, Available: 750},
		}, nil
	}
	defer func() { datastoreRead = previous }()

	sampler := &datastoreSampler{
		usage:   map[string]DatastoreUsage{},
		history: map[string][]DatastorePoint{},
	}
	now := time.Now()
	sampler.sampleAt(now)

	usage, ok := sampler.Lookup("pool-a")
	if !ok || usage.Capacity != 1000 || usage.Allocation != 250 || usage.At != now.Unix() {
		t.Fatalf("unexpected usage %+v", usage)
	}
	points := sampler.History("pool-a", now.Add(-time.Hour).Unix())
	if len(points) != 1 || points[0].Pct != 25 {
		t.Fatalf("unexpected points %+v", points)
	}
	at, snapshot := sampler.Snapshot()
	if at != now.Unix() || len(snapshot) != 2 || snapshot[0].Name != "pool-a" {
		t.Fatalf("unexpected snapshot %d %+v", at, snapshot)
	}

	sampler.sampleAt(now.Add(time.Hour + time.Second))
	if points = sampler.History("pool-a", 0); len(points) != 2 {
		t.Fatalf("points inside the retention window were trimmed: %+v", points)
	}

	// Retention is a day: a day-sized jump trims the oldest sample while the
	// one inside the window survives, and a second jump trims the rest.
	sampler.sampleAt(now.Add(Retention + 2*time.Second))
	if points = sampler.History("pool-a", 0); len(points) != 2 ||
		points[0].Time != now.Add(time.Hour+time.Second).Unix() {
		t.Fatalf("retention trim = %+v, want the hour-old sample kept", points)
	}
	sampler.sampleAt(now.Add(2*Retention + 3*time.Second))
	if points = sampler.History("pool-a", 0); len(points) != 1 ||
		points[0].Time != now.Add(2*Retention+3*time.Second).Unix() {
		t.Fatalf("retention trim after two days = %+v", points)
	}
}

func TestDatastoreHistoryRange(t *testing.T) {
	previous := datastoreRead
	datastoreRead = func() ([]DatastoreUsage, error) {
		return []DatastoreUsage{{Name: "pool-a", Capacity: 1000, Allocation: 100, Available: 900}}, nil
	}
	defer func() { datastoreRead = previous }()

	sampler := &datastoreSampler{
		usage:   map[string]DatastoreUsage{},
		history: map[string][]DatastorePoint{},
	}
	// Align the first sample to the bucket grid so the assertion does not
	// depend on the wall clock's offset inside a bucket.
	base := time.Unix(time.Now().Add(-time.Hour).Unix()/120*120, 0)
	for i := 0; i < 6; i++ {
		sampler.sampleAt(base.Add(time.Duration(i) * datastoreInterval))
	}
	since := base.Add(-time.Minute).Unix()

	// A step at the sampling period keeps every raw point.
	raw := sampler.HistoryRange("pool-a", since, int64(datastoreInterval.Seconds()))
	if len(raw) != 6 {
		t.Fatalf("raw range = %d points, want 6", len(raw))
	}
	// Two-minute buckets average: the six samples land in two aligned
	// buckets and the usage stays 100.
	bucketed := sampler.HistoryRange("pool-a", since, 120)
	if len(bucketed) != 2 {
		t.Fatalf("bucketed range = %d points, want 2: %+v", len(bucketed), bucketed)
	}
	for _, point := range bucketed {
		if point.Used != 100 || point.Pct != 10 {
			t.Fatalf("bucket = %+v, want used 100 / pct 10", point)
		}
	}
	// A range that starts after every sample is empty, not nil.
	if points := sampler.HistoryRange("pool-a", time.Now().Add(time.Hour).Unix(), 300); len(points) != 0 {
		t.Fatalf("future range = %+v, want none", points)
	}
}
