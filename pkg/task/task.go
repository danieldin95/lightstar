// Package task tracks long-running v1 operations so automation can poll a task
// id instead of holding an HTTP request open.
package task

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/danieldin95/lightstar/pkg/libstar"
)

const (
	StatePending = "pending"
	StateRunning = "running"
	StateDone    = "done"
	StateFailed  = "failed"
)

// Task is the public representation of a background operation.
type Task struct {
	Id         string   `json:"id"`
	Op         string   `json:"op"`
	User       string   `json:"user"`
	State      string   `json:"state"`
	Progress   int      `json:"progress"`
	Error      string   `json:"error,omitempty"`
	Items      []string `json:"items,omitempty"`
	CreatedAt  string   `json:"createdAt"`
	StartedAt  string   `json:"startedAt,omitempty"`
	FinishedAt string   `json:"finishedAt,omitempty"`
}

// Registry keeps the most recent tasks in memory and mirrors them to disk so
// a restart does not lose the audit trail of finished operations.
type Registry struct {
	Lock  sync.RWMutex
	File  string
	Tasks map[string]*Task
	Max   int
}

var DEFAULT = &Registry{
	Tasks: make(map[string]*Task, 64),
	Max:   1000,
}

// Init enables persistence for the default registry.
func Init(file string, max int) {
	DEFAULT.Lock.Lock()
	defer DEFAULT.Lock.Unlock()
	DEFAULT.File = file
	if max > 0 {
		DEFAULT.Max = max
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return
	}
	tasks := make([]Task, 0, 128)
	if err := json.Unmarshal(data, &tasks); err != nil {
		libstar.Warn("task.Init load %s", err)
		return
	}
	DEFAULT.Tasks = make(map[string]*Task, len(tasks))
	for i := range tasks {
		task := tasks[i]
		if task.Id != "" {
			DEFAULT.Tasks[task.Id] = &task
		}
	}
}

func newId() string {
	var data [8]byte
	if _, err := rand.Read(data[:]); err != nil {
		return time.Now().Format("20060102150405000000")
	}
	return "t-" + hex.EncodeToString(data[:])
}

func (r *Registry) saveLocked() {
	if r.File == "" {
		return
	}
	tasks := make([]Task, 0, len(r.Tasks))
	for _, task := range r.Tasks {
		tasks = append(tasks, *task)
	}
	sort.SliceStable(tasks, func(i, j int) bool { return tasks[i].CreatedAt < tasks[j].CreatedAt })
	if len(tasks) > r.Max {
		tasks = tasks[len(tasks)-r.Max:]
	}
	data, err := json.MarshalIndent(tasks, "", "  ")
	if err != nil {
		libstar.Warn("task.save %s", err)
		return
	}
	if err := os.MkdirAll(filepath.Dir(r.File), 0755); err != nil {
		libstar.Warn("task.save %s", err)
		return
	}
	temp, err := os.CreateTemp(filepath.Dir(r.File), ".tasks-*")
	if err != nil {
		libstar.Warn("task.save %s", err)
		return
	}
	defer os.Remove(temp.Name())
	if _, err := temp.Write(data); err != nil {
		_ = temp.Close()
		libstar.Warn("task.save %s", err)
		return
	}
	if err := temp.Close(); err != nil {
		libstar.Warn("task.save %s", err)
		return
	}
	if err := os.Rename(temp.Name(), r.File); err != nil {
		libstar.Warn("task.save %s", err)
	}
}

// Create registers a pending task.
func (r *Registry) Create(op, user string) Task {
	r.Lock.Lock()
	defer r.Lock.Unlock()
	now := time.Now().Format(time.RFC3339)
	task := &Task{Id: newId(), Op: op, User: user, State: StatePending, CreatedAt: now}
	r.Tasks[task.Id] = task
	r.saveLocked()
	return *task
}

// Update mutates a task and persists it.
func (r *Registry) Update(id string, fn func(*Task)) {
	r.Lock.Lock()
	defer r.Lock.Unlock()
	task := r.Tasks[id]
	if task == nil {
		return
	}
	fn(task)
	if task.State == StateDone || task.State == StateFailed {
		if task.FinishedAt == "" {
			task.FinishedAt = time.Now().Format(time.RFC3339)
		}
	}
	r.saveLocked()
}

func (r *Registry) Get(id string) (Task, bool) {
	r.Lock.RLock()
	defer r.Lock.RUnlock()
	task := r.Tasks[id]
	if task == nil {
		return Task{}, false
	}
	copy := *task
	copy.Items = append([]string{}, task.Items...)
	return copy, true
}

func (r *Registry) List(user string) []Task {
	r.Lock.RLock()
	defer r.Lock.RUnlock()
	out := make([]Task, 0, len(r.Tasks))
	for _, task := range r.Tasks {
		if user != "" && task.User != user {
			continue
		}
		out = append(out, *task)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].CreatedAt > out[j].CreatedAt })
	return out
}

// Package-level helpers on the default registry.

func Create(op, user string) Task { return DEFAULT.Create(op, user) }

func Update(id string, fn func(*Task)) { DEFAULT.Update(id, fn) }

func Get(id string) (Task, bool) { return DEFAULT.Get(id) }

func List(user string) []Task { return DEFAULT.List(user) }

// Reset is used by tests.
func Reset() {
	DEFAULT.Lock.Lock()
	defer DEFAULT.Lock.Unlock()
	DEFAULT.Tasks = make(map[string]*Task)
	DEFAULT.File = ""
}
