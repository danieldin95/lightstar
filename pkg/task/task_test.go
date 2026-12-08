package task

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestTaskLifecycle(t *testing.T) {
	Reset()
	defer Reset()
	created := Create("instance.batch", "admin")
	if created.Id == "" || created.State != StatePending || created.Op != "instance.batch" {
		t.Fatalf("created task = %+v", created)
	}
	Update(created.Id, func(t *Task) { t.State = StateRunning; t.StartedAt = "now" })
	Update(created.Id, func(t *Task) {
		t.State = StateDone
		t.Progress = 100
		t.Items = []string{"a", "b"}
	})
	got, ok := Get(created.Id)
	if !ok || got.State != StateDone || len(got.Items) != 2 || got.FinishedAt == "" {
		t.Fatalf("finished task = %+v", got)
	}
	if _, ok := Get("missing"); ok {
		t.Fatal("unknown task found")
	}
	if got := List(""); len(got) != 1 {
		t.Fatalf("List = %+v", got)
	}
	if got := List("someone"); len(got) != 0 {
		t.Fatalf("List(other) = %+v", got)
	}
}

func TestTaskTerminalStates(t *testing.T) {
	for _, state := range []string{StateDone, StateFailed} {
		t.Run(state, func(t *testing.T) {
			r := &Registry{Tasks: make(map[string]*Task)}
			created := r.Create("instance.batch", "alice")
			r.Update(created.Id, func(task *Task) {
				task.State = StateRunning
				task.Progress = 50
				task.Items = []string{"vm-1"}
			})
			running, _ := r.Get(created.Id)
			if running.FinishedAt != "" {
				t.Fatalf("running task has a finish time: %+v", running)
			}
			r.Update(created.Id, func(task *Task) {
				task.State = state
				if state == StateFailed {
					task.Error = "second guest failed"
				}
			})
			finished, _ := r.Get(created.Id)
			if _, err := time.Parse(time.RFC3339, finished.FinishedAt); err != nil {
				t.Fatalf("invalid finish time %q: %v", finished.FinishedAt, err)
			}
			if finished.Progress != 50 || !reflect.DeepEqual(finished.Items, []string{"vm-1"}) {
				t.Fatalf("terminal update lost partial results: %+v", finished)
			}
			if state == StateFailed && finished.Error != "second guest failed" {
				t.Fatalf("failure reason = %q", finished.Error)
			}
			// A later update must preserve an explicitly recorded finish time.
			const finish = "2026-01-01T00:00:00Z"
			r.Update(created.Id, func(task *Task) { task.FinishedAt = finish })
			r.Update(created.Id, func(task *Task) { task.Progress = 100 })
			got, _ := r.Get(created.Id)
			if got.FinishedAt != finish {
				t.Fatalf("finish time overwritten: %+v", got)
			}
		})
	}
}

func TestTaskListFiltersAndSorts(t *testing.T) {
	r := &Registry{Tasks: make(map[string]*Task)}
	for i, owner := range []string{"alice", "bob", "alice"} {
		created := r.Create("instance.batch", owner)
		r.Update(created.Id, func(task *Task) {
			task.CreatedAt = time.Date(2026, 1, i+1, 0, 0, 0, 0, time.UTC).Format(time.RFC3339)
		})
	}
	for _, tc := range []struct {
		owner string
		count int
	}{{"", 3}, {"alice", 2}, {"bob", 1}, {"missing", 0}} {
		t.Run("owner="+tc.owner, func(t *testing.T) {
			items := r.List(tc.owner)
			if len(items) != tc.count {
				t.Fatalf("List(%q) = %+v", tc.owner, items)
			}
			for i, item := range items {
				if tc.owner != "" && item.User != tc.owner {
					t.Fatalf("foreign task listed: %+v", item)
				}
				if i > 0 && items[i-1].CreatedAt < item.CreatedAt {
					t.Fatalf("tasks are not newest first: %+v", items)
				}
			}
		})
	}
	called := false
	r.Update("missing", func(*Task) { called = true })
	if called || len(r.List("")) != 3 {
		t.Fatal("updating an unknown task changed the registry")
	}
}

func TestTaskGetReturnsIndependentItems(t *testing.T) {
	r := &Registry{Tasks: make(map[string]*Task)}
	created := r.Create("instance.batch", "alice")
	r.Update(created.Id, func(task *Task) { task.Items = []string{"vm-1"} })
	copy, _ := r.Get(created.Id)
	copy.Items[0] = "changed"
	got, _ := r.Get(created.Id)
	if got.Items[0] != "vm-1" {
		t.Fatalf("caller changed stored task items: %+v", got)
	}
}

func TestTaskPersistenceRetainsNewest(t *testing.T) {
	r := &Registry{File: filepath.Join(t.TempDir(), "nested", "tasks.json"), Max: 2, Tasks: make(map[string]*Task)}
	var ids []string
	for i := 0; i < 3; i++ {
		created := r.Create("instance.batch", "alice")
		ids = append(ids, created.Id)
		r.Update(created.Id, func(task *Task) {
			task.CreatedAt = time.Date(2026, 1, i+1, 0, 0, 0, 0, time.UTC).Format(time.RFC3339)
		})
	}
	data, err := os.ReadFile(r.File)
	if err != nil {
		t.Fatal(err)
	}
	var persisted []Task
	if err := json.Unmarshal(data, &persisted); err != nil {
		t.Fatal(err)
	}
	if len(persisted) != 2 || persisted[0].Id != ids[1] || persisted[1].Id != ids[2] {
		t.Fatalf("expected newest two tasks on disk, got %+v", persisted)
	}
}

func TestTaskPersistence(t *testing.T) {
	Reset()
	defer Reset()
	file := filepath.Join(t.TempDir(), "tasks.json")
	Init(file, 100)
	created := Create("instance.batch", "admin")
	Update(created.Id, func(t *Task) { t.State = StateFailed; t.Error = "boom" })

	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), created.Id) || !strings.Contains(string(data), "boom") {
		t.Fatalf("tasks.json = %s", data)
	}

	Reset()
	Init(file, 100)
	got, ok := Get(created.Id)
	if !ok || got.State != StateFailed || got.Error != "boom" {
		t.Fatalf("reloaded task = %+v", got)
	}
}

func TestTaskRestartFailsInterruptedWork(t *testing.T) {
	Reset()
	defer Reset()
	file := filepath.Join(t.TempDir(), "tasks.json")
	Init(file, 100)
	created := Create("environment.create", "admin")
	Update(created.Id, func(item *Task) {
		item.State, item.Stage, item.Target, item.Progress = StateRunning, "creating", "app", 45
	})
	Reset()
	Init(file, 100)
	got, _ := Get(created.Id)
	if got.State != StateFailed || got.ErrorCode != "interrupted" || got.FinishedAt == "" || got.Target != "app" || got.Stage != "creating" || got.Progress != 45 {
		t.Fatalf("interrupted task = %+v", got)
	}
	Reset()
	Init(file, 100)
	persisted, _ := Get(created.Id)
	if persisted.Error != got.Error || persisted.FinishedAt != got.FinishedAt {
		t.Fatalf("restart failure did not persist: %+v", persisted)
	}
}

func TestTaskDelete(t *testing.T) {
	Reset()
	defer Reset()
	file := filepath.Join(t.TempDir(), "tasks.json")
	Init(file, 100)
	for _, state := range []string{StatePending, StateRunning, StateDone, StateFailed} {
		created := Create("instance.batch", "alice")
		Update(created.Id, func(item *Task) { item.State = state; item.Items = []string{"vm-1"} })
		err := Delete(created.Id)
		_, exists := Get(created.Id)
		if state == StatePending || state == StateRunning {
			if !errors.Is(err, ErrActive) || !exists {
				t.Fatalf("delete %s = %v, exists %v", state, err, exists)
			}
		} else {
			if err != nil || exists {
				t.Fatalf("delete %s = %v, exists %v", state, err, exists)
			}
			// Late callbacks must not resurrect a deleted task.
			Update(created.Id, func(item *Task) { item.Progress = 100 })
			Reset()
			Init(file, 100)
			if _, exists := Get(created.Id); exists {
				t.Fatal("deleted task reappeared after reload")
			}
		}
	}
	if err := Delete("missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete missing = %v", err)
	}
	if len(List("")) != 2 {
		t.Fatal("deleting terminal tasks affected unrelated tasks")
	}
}

func TestTaskDeletePersistenceFailure(t *testing.T) {
	r := &Registry{Max: 100, Tasks: make(map[string]*Task)}
	created := r.Create("instance.batch", "alice")
	r.Update(created.Id, func(item *Task) { item.State = StateDone })
	blocker := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(blocker, []byte("block"), 0600); err != nil {
		t.Fatal(err)
	}
	r.File = filepath.Join(blocker, "tasks.json")
	if err := r.Delete(created.Id); err == nil {
		t.Fatal("failed persistence reported successful deletion")
	}
	if item, exists := r.Get(created.Id); !exists || item.State != StateDone {
		t.Fatal("failed persistence did not restore the task")
	}
}
