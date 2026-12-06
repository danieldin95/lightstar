package api

import (
	"testing"
	"time"
)

func TestIdempotencyStore(t *testing.T) {
	store := newIdemStore(time.Hour, 8)
	if _, _, replay, conflict := store.Lookup("admin", "k", "hash-a"); replay || conflict {
		t.Fatal("empty store reported a hit")
	}
	store.Store("admin", "k", "hash-a", 201, []byte(`{"id":"1"}`))

	status, body, replay, conflict := store.Lookup("admin", "k", "hash-a")
	if !replay || conflict || status != 201 || string(body) != `{"id":"1"}` {
		t.Fatalf("replay = %d %q %v %v", status, body, replay, conflict)
	}
	if _, _, replay, conflict := store.Lookup("admin", "k", "hash-b"); replay || !conflict {
		t.Fatal("different body with the same key was not rejected")
	}
	if _, _, replay, _ := store.Lookup("bob", "k", "hash-a"); replay {
		t.Fatal("idempotency key leaked across users")
	}

	// Only 2xx responses are remembered.
	store.Store("admin", "bad", "hash", 400, []byte(`{"error":true}`))
	if _, _, replay, _ := store.Lookup("admin", "bad", "hash"); replay {
		t.Fatal("error response was cached")
	}
	store.Store("admin", "worse", "hash", 500, []byte(`{"error":true}`))
	if _, _, replay, _ := store.Lookup("admin", "worse", "hash"); replay {
		t.Fatal("server error was cached")
	}

	store.Reset()
	if _, _, replay, _ := store.Lookup("admin", "k", "hash-a"); replay {
		t.Fatal("Reset did not clear entries")
	}
}

func TestIdempotencyExpiry(t *testing.T) {
	store := newIdemStore(time.Millisecond, 8)
	store.Store("admin", "k", "hash", 201, []byte(`{}`))
	time.Sleep(5 * time.Millisecond)
	if _, _, replay, _ := store.Lookup("admin", "k", "hash"); replay {
		t.Fatal("expired entry replayed")
	}
}
