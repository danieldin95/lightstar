package metrics

import (
	"sort"
	"sync"
	"time"

	"github.com/danieldin95/lightstar/pkg/libstar"
	"github.com/danieldin95/lightstar/pkg/storage"
)

// DatastoreUsage is the capacity snapshot of one datastore.
type DatastoreUsage struct {
	Name       string `json:"name"`
	Capacity   uint64 `json:"capacity"`
	Allocation uint64 `json:"allocation"`
	Available  uint64 `json:"available"`
	At         int64  `json:"at"`
}

// DatastorePoint is one datastore usage sample on the trend.
type DatastorePoint struct {
	Time int64   `json:"t"`
	Used uint64  `json:"used"`
	Pct  float64 `json:"pct"`
}

const (
	datastoreWindow   = time.Hour
	datastoreInterval = 30 * time.Second
)

// datastoreRead is a variable so tests can feed a stub instead of virsh.
var datastoreRead = readDatastores

func readDatastores() ([]DatastoreUsage, error) {
	pools, err := storage.ListPools()
	if err != nil {
		return nil, err
	}
	usage := make([]DatastoreUsage, 0, len(pools))
	for _, pool := range pools {
		info, err := pool.GetInfo()
		if err != nil {
			libstar.Warn("datastore sampler: %s, %s", pool.Name, err)
			continue
		}
		used := info.Allocation
		if used == 0 && info.Capacity > 0 && info.Available <= info.Capacity {
			used = info.Capacity - info.Available
		}
		usage = append(usage, DatastoreUsage{
			Name:       pool.Name,
			Capacity:   info.Capacity,
			Allocation: used,
			Available:  info.Available,
		})
	}
	return usage, nil
}

type datastoreSampler struct {
	mu      sync.RWMutex
	usage   map[string]DatastoreUsage
	history map[string][]DatastorePoint
	at      int64
}

// DATASTORES samples the capacity of every datastore for the usage trend.
var DATASTORES = &datastoreSampler{
	usage:   map[string]DatastoreUsage{},
	history: map[string][]DatastorePoint{},
}

func (s *datastoreSampler) loop() {
	for {
		s.sampleAt(time.Now())
		time.Sleep(datastoreInterval)
	}
}

func (s *datastoreSampler) sampleAt(now time.Time) {
	usage, err := datastoreRead()
	if err != nil {
		return
	}
	at := now.Unix()
	cut := at - int64(datastoreWindow.Seconds())
	s.mu.Lock()
	defer s.mu.Unlock()
	s.at = at
	for _, u := range usage {
		u.At = at
		s.usage[u.Name] = u
		pct := 0.0
		if u.Capacity > 0 {
			pct = float64(u.Allocation) / float64(u.Capacity) * 100
		}
		points := append(s.history[u.Name], DatastorePoint{Time: at, Used: u.Allocation, Pct: pct})
		i := 0
		for i < len(points) && points[i].Time < cut {
			i++
		}
		if i > 0 {
			points = append([]DatastorePoint(nil), points[i:]...)
		}
		s.history[u.Name] = points
	}
}

// Lookup returns the latest snapshot of one datastore by name.
func (s *datastoreSampler) Lookup(name string) (DatastoreUsage, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	usage, ok := s.usage[name]
	return usage, ok
}

// Snapshot returns the sample time and every datastore, sorted by name.
func (s *datastoreSampler) Snapshot() (int64, []DatastoreUsage) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	usage := make([]DatastoreUsage, 0, len(s.usage))
	for _, item := range s.usage {
		usage = append(usage, item)
	}
	sort.SliceStable(usage, func(i, j int) bool {
		return usage[i].Name < usage[j].Name
	})
	return s.at, usage
}

// History returns the samples of one datastore at or after since.
func (s *datastoreSampler) History(name string, since int64) []DatastorePoint {
	s.mu.RLock()
	defer s.mu.RUnlock()
	points := s.history[name]
	i := 0
	for i < len(points) && points[i].Time < since {
		i++
	}
	return append([]DatastorePoint(nil), points[i:]...)
}
