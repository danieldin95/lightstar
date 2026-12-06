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
	case <-time.After(time.Second):
		t.Fatal("subscriber did not receive the event")
	}

	recent := Recent(10)
	if len(recent) != 1 || recent[0].Type != "instance.created" {
		t.Fatalf("Recent = %+v", recent)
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
		DEFAULT.Max = 256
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
