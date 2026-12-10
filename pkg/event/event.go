// Package event is the in-process event bus for v1 automation events.
package event

import (
	"encoding/json"
	"fmt"
	"sync"
	"time"
)

// Event is one automation event. Consumers should treat it as a hint and read
// the authoritative state from the API. Id and Seq form a stable watermark:
// an SSE client can reconnect with Last-Event-ID and receive only the events
// it has not seen yet.
type Event struct {
	Id   string                 `json:"id"`
	Seq  uint64                 `json:"seq"`
	Type string                 `json:"type"`
	Time string                 `json:"time"`
	User string                 `json:"user,omitempty"`
	Node string                 `json:"node,omitempty"`
	Data map[string]interface{} `json:"data,omitempty"`
}

// Bus keeps a bounded ring of recent events and fans out live ones.
type Bus struct {
	Lock    sync.RWMutex
	ring    []Event
	subs    map[int]chan Event
	next    int
	nextSeq uint64
	Max     int
}

var DEFAULT = &Bus{
	ring: make([]Event, 0, 1024),
	subs: make(map[int]chan Event),
	Max:  1024,
}

// Publish records an event and delivers it to live subscribers without
// blocking when a consumer cannot keep up. The bus assigns the event id and
// sequence so every consumer observes the same watermark.
func (b *Bus) Publish(ev Event) {
	if ev.Time == "" {
		ev.Time = time.Now().Format(time.RFC3339)
	}
	b.Lock.Lock()
	defer b.Lock.Unlock()
	if ev.Seq == 0 {
		b.nextSeq++
		ev.Seq = b.nextSeq
	} else if ev.Seq > b.nextSeq {
		b.nextSeq = ev.Seq
	}
	if ev.Id == "" {
		ev.Id = fmt.Sprintf("e-%d", ev.Seq)
	}
	b.ring = append(b.ring, ev)
	if len(b.ring) > b.Max {
		b.ring = append([]Event(nil), b.ring[len(b.ring)-b.Max:]...)
	}
	for _, ch := range b.subs {
		select {
		case ch <- ev:
		default:
		}
	}
}

// Subscribe returns a channel and an unsubscribe function.
func (b *Bus) Subscribe() (<-chan Event, func()) {
	b.Lock.Lock()
	defer b.Lock.Unlock()
	id := b.next
	b.next++
	ch := make(chan Event, 64)
	b.subs[id] = ch
	return ch, func() {
		b.Lock.Lock()
		defer b.Lock.Unlock()
		if existing, ok := b.subs[id]; ok {
			delete(b.subs, id)
			close(existing)
		}
	}
}

// Recent returns up to n of the newest events.
func (b *Bus) Recent(n int) []Event {
	b.Lock.RLock()
	defer b.Lock.RUnlock()
	if n <= 0 || n > len(b.ring) {
		n = len(b.ring)
	}
	out := make([]Event, n)
	copy(out, b.ring[len(b.ring)-n:])
	return out
}

// Since returns the events that follow the one with the given id. The second
// result reports whether the watermark is still in the ring; a consumer that
// receives false has missed events and must reconcile through the API instead
// of trusting the stream.
func (b *Bus) Since(id string) ([]Event, bool) {
	if id == "" {
		return b.Recent(10), true
	}
	b.Lock.RLock()
	defer b.Lock.RUnlock()
	for i, ev := range b.ring {
		if ev.Id != id {
			continue
		}
		out := make([]Event, len(b.ring)-i-1)
		copy(out, b.ring[i+1:])
		return out, true
	}
	return nil, false
}

// Watermark returns the newest event id and whether the ring is non-empty.
func (b *Bus) Watermark() (string, bool) {
	b.Lock.RLock()
	defer b.Lock.RUnlock()
	if len(b.ring) == 0 {
		return "", false
	}
	return b.ring[len(b.ring)-1].Id, true
}

// MarshalData is a small helper for handlers building event payloads.
func MarshalData(v interface{}) map[string]interface{} {
	data, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	out := make(map[string]interface{})
	if err := json.Unmarshal(data, &out); err != nil {
		return nil
	}
	return out
}

// Package-level helpers on the default bus.

func Publish(ev Event) { DEFAULT.Publish(ev) }

func Subscribe() (<-chan Event, func()) { return DEFAULT.Subscribe() }

func Recent(n int) []Event { return DEFAULT.Recent(n) }

func Since(id string) ([]Event, bool) { return DEFAULT.Since(id) }

func Watermark() (string, bool) { return DEFAULT.Watermark() }

// Reset is used by tests.
func Reset() {
	DEFAULT.Lock.Lock()
	defer DEFAULT.Lock.Unlock()
	DEFAULT.ring = make([]Event, 0, 1024)
	DEFAULT.nextSeq = 0
}
