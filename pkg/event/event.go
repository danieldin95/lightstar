// Package event is the in-process event bus for v1 automation events.
package event

import (
	"encoding/json"
	"sync"
	"time"
)

// Event is one automation event. Consumers should treat it as a hint and read
// the authoritative state from the API.
type Event struct {
	Type string                 `json:"type"`
	Time string                 `json:"time"`
	User string                 `json:"user,omitempty"`
	Node string                 `json:"node,omitempty"`
	Data map[string]interface{} `json:"data,omitempty"`
}

// Bus keeps a bounded ring of recent events and fans out live ones.
type Bus struct {
	Lock sync.RWMutex
	ring []Event
	subs map[int]chan Event
	next int
	Max  int
}

var DEFAULT = &Bus{
	ring: make([]Event, 0, 256),
	subs: make(map[int]chan Event),
	Max:  256,
}

// Publish records an event and delivers it to live subscribers without
// blocking when a consumer cannot keep up.
func (b *Bus) Publish(ev Event) {
	if ev.Time == "" {
		ev.Time = time.Now().Format(time.RFC3339)
	}
	b.Lock.Lock()
	defer b.Lock.Unlock()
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

// Reset is used by tests.
func Reset() {
	DEFAULT.Lock.Lock()
	defer DEFAULT.Lock.Unlock()
	DEFAULT.ring = make([]Event, 0, 256)
}
