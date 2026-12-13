// Package task tracks long-running v1 operations so automation can poll a task
// id instead of holding an HTTP request open.
package task

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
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

var (
	ErrNotFound = errors.New("task not found")
	ErrActive   = errors.New("only completed or failed tasks can be deleted")
)

// Task is the public representation of a background operation.
type Task struct {
	Id         string   `json:"id"`
	Op         string   `json:"op"`
	Target     string   `json:"target,omitempty"`
	Stage      string   `json:"stage,omitempty"`
	User       string   `json:"user"`
	State      string   `json:"state"`
	Progress   int      `json:"progress"`
	Error      string   `json:"error,omitempty"`
	ErrorCode  string   `json:"errorCode,omitempty"`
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
	interrupted := false
	for i := range tasks {
		task := tasks[i]
		if task.Id != "" {
			if task.State == StatePending || task.State == StateRunning {
				task.State = StateFailed
				task.ErrorCode = "interrupted"
				task.Error = "service restarted before task completed"
				task.FinishedAt = time.Now().Format(time.RFC3339)
				interrupted = true
			}
			DEFAULT.Tasks[task.Id] = &task
		}
	}
	if interrupted {
		DEFAULT.saveLocked()
	}
}

func newId(prefix string) string {
	var data [8]byte
	if _, err := rand.Read(data[:]); err != nil {
		return prefix + time.Now().Format("20060102150405000000")
	}
	return prefix + hex.EncodeToString(data[:])
}

func (r *Registry) saveLocked() error {
	if r.File == "" {
		return nil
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
		return err
	}
	if err := os.MkdirAll(filepath.Dir(r.File), 0755); err != nil {
		libstar.Warn("task.save %s", err)
		return err
	}
	temp, err := os.CreateTemp(filepath.Dir(r.File), ".tasks-*")
	if err != nil {
		libstar.Warn("task.save %s", err)
		return err
	}
	defer os.Remove(temp.Name())
	if _, err := temp.Write(data); err != nil {
		_ = temp.Close()
		libstar.Warn("task.save %s", err)
		return err
	}
	if err := temp.Close(); err != nil {
		libstar.Warn("task.save %s", err)
		return err
	}
	if err := os.Rename(temp.Name(), r.File); err != nil {
		libstar.Warn("task.save %s", err)
		return err
	}
	return nil
}

// Create registers a pending task.
func (r *Registry) Create(op, user string) Task {
	return r.CreatePrefix("t-", op, user)
}

// CreatePrefix is Create with a caller-chosen id prefix. The cluster manager
// uses "ct-" so cluster task ids cannot be confused with node task ids.
func (r *Registry) CreatePrefix(prefix, op, user string) Task {
	if prefix == "" {
		prefix = "t-"
	}
	r.Lock.Lock()
	defer r.Lock.Unlock()
	now := time.Now().Format(time.RFC3339)
	task := &Task{Id: newId(prefix), Op: op, User: user, State: StatePending, CreatedAt: now}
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

// Delete removes a terminal task record, leaving its created resources intact.
// The state check and deletion share the lock with Update.
func (r *Registry) Delete(id string) error {
	r.Lock.Lock()
	defer r.Lock.Unlock()
	item := r.Tasks[id]
	if item == nil {
		return ErrNotFound
	}
	if item.State != StateDone && item.State != StateFailed {
		return ErrActive
	}
	delete(r.Tasks, id)
	if err := r.saveLocked(); err != nil {
		r.Tasks[id] = item
		return err
	}
	return nil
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

// CreatePrefix creates a task with a custom id prefix (the manager uses ct-).
func CreatePrefix(prefix, op, user string) Task { return DEFAULT.CreatePrefix(prefix, op, user) }

func Update(id string, fn func(*Task)) { DEFAULT.Update(id, fn) }

func Get(id string) (Task, bool) { return DEFAULT.Get(id) }

func Delete(id string) error { return DEFAULT.Delete(id) }

func List(user string) []Task { return DEFAULT.List(user) }

// Reset is used by tests.
func Reset() {
	DEFAULT.Lock.Lock()
	defer DEFAULT.Lock.Unlock()
	DEFAULT.Tasks = make(map[string]*Task)
	DEFAULT.File = ""
}
