package event

import (
	"testing"
	"time"
)

func TestEventPublishAndSubscribe(t *testing.T) {
	Reset()
	defer Reset()
	ch, unsubscribe := Subscribe()
	defer unsubscribe()

	Publish(Event{Type: "instance.created", User: "admin"})
	select {
	case ev := <-ch:
		if ev.Type != "instance.created" || ev.Time == "" {
			t.Fatalf("event = %+v", ev)
		}
		if ev.Id == "" || ev.Seq == 0 {
			t.Fatalf("event has no watermark: %+v", ev)
		}
	case <-time.After(time.Second):
		t.Fatal("subscriber did not receive the event")
	}

	recent := Recent(10)
	if len(recent) != 1 || recent[0].Type != "instance.created" {
		t.Fatalf("Recent = %+v", recent)
	}
}

func TestEventIdsAreMonotonic(t *testing.T) {
	Reset()
	defer Reset()
	Publish(Event{Type: "a"})
	Publish(Event{Type: "b"})
	recent := Recent(10)
	if len(recent) != 2 {
		t.Fatalf("Recent = %+v", recent)
	}
	if recent[0].Seq >= recent[1].Seq {
		t.Fatalf("sequence did not increase: %+v", recent)
	}
	if recent[0].Id != "e-1" || recent[1].Id != "e-2" {
		t.Fatalf("ids = %q, %q", recent[0].Id, recent[1].Id)
	}
	if last, ok := Watermark(); !ok || last != "e-2" {
		t.Fatalf("watermark = %q, %v", last, ok)
	}
}

func TestEventSinceWatermark(t *testing.T) {
	Reset()
	defer Reset()
	Publish(Event{Type: "a"})
	Publish(Event{Type: "b"})
	Publish(Event{Type: "c"})

	events, ok := Since("e-1")
	if !ok || len(events) != 2 || events[0].Type != "b" || events[1].Type != "c" {
		t.Fatalf("Since(e-1) = %+v, %v", events, ok)
	}
	events, ok = Since("e-3")
	if !ok || len(events) != 0 {
		t.Fatalf("Since(latest) = %+v, %v", events, ok)
	}
	if _, ok := Since("e-missing"); ok {
		t.Fatal("unknown watermark reported as resumable")
	}
}

func TestEventRingBound(t *testing.T) {
	Reset()
	defer Reset()
	DEFAULT.Lock.Lock()
	DEFAULT.Max = 2
	DEFAULT.Lock.Unlock()
	defer func() {
		DEFAULT.Lock.Lock()
		DEFAULT.Max = 1024
		DEFAULT.Lock.Unlock()
	}()
	Publish(Event{Type: "a"})
	Publish(Event{Type: "b"})
	Publish(Event{Type: "c"})
	recent := Recent(10)
	if len(recent) != 2 || recent[0].Type != "b" || recent[1].Type != "c" {
		t.Fatalf("Recent = %+v", recent)
	}
}

func TestEventSubscribeCancel(t *testing.T) {
	Reset()
	defer Reset()
	_, unsubscribe := Subscribe()
	unsubscribe()
	// Unsubscribing twice is safe.
	unsubscribe()
}
