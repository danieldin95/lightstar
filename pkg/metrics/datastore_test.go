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
	if points = sampler.History("pool-a", 0); len(points) != 1 {
		t.Fatalf("old points were not trimmed: %+v", points)
	}
}
