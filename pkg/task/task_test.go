package task

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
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
