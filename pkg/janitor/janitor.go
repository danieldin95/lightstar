// Package janitor reclaims automation resources whose TTL has passed. The
// expiry rules and the sweep loop live here; the node supplies how to list the
// resources and how to remove one, so the loop stays testable without libvirt
// or the HTTP layer.
package janitor

import (
	"sort"
	"time"

	"github.com/danieldin95/lightstar/pkg/libstar"
)

// Item is one reclaimable resource with its absolute expiry.
type Item struct {
	Kind      string            `json:"kind"`
	Name      string            `json:"name"`
	Labels    map[string]string `json:"labels,omitempty"`
	ExpiresAt time.Time         `json:"expiresAt"`
}

// Plan returns the expired items, oldest expiry first. A zero expiry never
// expires and a future one is left alone, so a sweep can run on every tick.
func Plan(now time.Time, items []Item) []Item {
	due := make([]Item, 0, len(items))
	for _, item := range items {
		if item.Name == "" || item.ExpiresAt.IsZero() || item.ExpiresAt.After(now) {
			continue
		}
		due = append(due, item)
	}
	sort.SliceStable(due, func(i, j int) bool {
		if due[i].ExpiresAt.Equal(due[j].ExpiresAt) {
			return due[i].Name < due[j].Name
		}
		return due[i].ExpiresAt.Before(due[j].ExpiresAt)
	})
	return due
}

// Failure is one item the sweep could not reclaim.
type Failure struct {
	Item Item
	Err  error
}

// Result is the outcome of one sweep.
type Result struct {
	Reclaimed []Item    `json:"reclaimed"`
	Failed    []Failure `json:"failed,omitempty"`
}

// Reaper sweeps expired items on an interval.
type Reaper struct {
	Interval time.Duration
	// Now, Items, Remove and OnResult are supplied by the node.
	Now      func() time.Time
	Items    func() []Item
	Remove   func(Item) error
	OnResult func(Result)
}

func (r Reaper) clock() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

// Sweep runs one pass and reports what it reclaimed. Removal failures are
// collected per item so one broken guest does not stop the rest of the sweep.
func (r Reaper) Sweep() Result {
	result := Result{Reclaimed: make([]Item, 0, 8)}
	if r.Items == nil || r.Remove == nil {
		return result
	}
	for _, item := range Plan(r.clock(), r.Items()) {
		if err := r.Remove(item); err != nil {
			result.Failed = append(result.Failed, Failure{Item: item, Err: err})
			continue
		}
		result.Reclaimed = append(result.Reclaimed, item)
	}
	if r.OnResult != nil {
		r.OnResult(result)
	}
	return result
}

// Start sweeps immediately and then on every interval until stop closes (a nil
// stop means forever). A zero interval disables the loop, which keeps the
// janitor off anywhere it was not configured.
func (r Reaper) Start(stop <-chan struct{}) {
	if r.Interval <= 0 {
		return
	}
	r.Sweep()
	ticker := time.NewTicker(r.Interval)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
			r.Sweep()
		}
	}
}

// Log reports the outcome through the process logger; the node uses it as the
// default OnResult so a reclaim is visible without watching the API.
func Log(result Result) {
	for _, item := range result.Reclaimed {
		libstar.Info("janitor: reclaimed %s/%s", item.Kind, item.Name)
	}
	for _, failure := range result.Failed {
		libstar.Warn("janitor: %s/%s not reclaimed: %v", failure.Item.Kind, failure.Item.Name, failure.Err)
	}
}
