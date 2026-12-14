package janitor

import (
	"errors"
	"testing"
	"time"
)

func TestPlanOrdersExpiredItems(t *testing.T) {
	now := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	items := []Item{
		{Name: "later", ExpiresAt: now.Add(time.Minute)},
		{Name: "old-b", ExpiresAt: now.Add(-time.Hour)},
		{Name: "never"},
		{Name: "old-a", ExpiresAt: now.Add(-2 * time.Hour)},
		{Name: "old-c", ExpiresAt: now.Add(-time.Hour)},
		{Name: "", ExpiresAt: now.Add(-time.Hour)},
	}
	due := Plan(now, items)
	got := make([]string, 0, len(due))
	for _, item := range due {
		got = append(got, item.Name)
	}
	want := []string{"old-a", "old-b", "old-c"}
	if len(got) != len(want) {
		t.Fatalf("plan = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("plan = %v, want %v", got, want)
		}
	}
}

func TestPlanEmptyAndFuture(t *testing.T) {
	now := time.Now()
	if due := Plan(now, nil); len(due) != 0 {
		t.Fatalf("empty plan = %v", due)
	}
	if due := Plan(now, []Item{{Name: "a", ExpiresAt: now.Add(time.Second)}}); len(due) != 0 {
		t.Fatalf("future item was planned: %v", due)
	}
	if due := Plan(now, []Item{{Name: "a"}}); len(due) != 0 {
		t.Fatalf("item without expiry was planned: %v", due)
	}
}

func TestReaperSweep(t *testing.T) {
	now := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	items := []Item{
		{Kind: "instance", Name: "a", ExpiresAt: now.Add(-time.Minute)},
		{Kind: "instance", Name: "b", ExpiresAt: now.Add(-time.Minute)},
		{Kind: "instance", Name: "c", ExpiresAt: now.Add(-time.Minute)},
		{Kind: "instance", Name: "fresh", ExpiresAt: now.Add(time.Hour)},
	}
	var removed []string
	var reported Result
	reaper := Reaper{
		Now:   func() time.Time { return now },
		Items: func() []Item { return items },
		Remove: func(item Item) error {
			if item.Name == "b" {
				return errors.New("still running")
			}
			removed = append(removed, item.Name)
			return nil
		},
		OnResult: func(result Result) { reported = result },
	}
	result := reaper.Sweep()
	if len(result.Reclaimed) != 2 || result.Reclaimed[0].Name != "a" || result.Reclaimed[1].Name != "c" {
		t.Fatalf("reclaimed = %+v", result.Reclaimed)
	}
	if len(result.Failed) != 1 || result.Failed[0].Item.Name != "b" {
		t.Fatalf("failed = %+v", result.Failed)
	}
	if len(removed) != 2 || removed[0] != "a" || removed[1] != "c" {
		t.Fatalf("removed = %v", removed)
	}
	if len(reported.Reclaimed) != 2 || len(reported.Failed) != 1 {
		t.Fatalf("reported = %+v", reported)
	}
}

func TestReaperDisabledInterval(t *testing.T) {
	reaper := Reaper{Interval: 0, Items: func() []Item {
		t.Fatal("a disabled reaper must not sweep")
		return nil
	}}
	done := make(chan struct{})
	close(done)
	reaper.Start(done)
}

func TestReaperStartSweepsImmediately(t *testing.T) {
	now := time.Now()
	items := []Item{{Name: "a", ExpiresAt: now.Add(-time.Second)}}
	removed := make(chan string, 1)
	reaper := Reaper{
		Interval: time.Hour,
		Items:    func() []Item { return items },
		Remove: func(item Item) error {
			removed <- item.Name
			return nil
		},
	}
	stop := make(chan struct{})
	go reaper.Start(stop)
	select {
	case name := <-removed:
		if name != "a" {
			t.Fatalf("removed = %q", name)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the start-up sweep did not run")
	}
	close(stop)
}
