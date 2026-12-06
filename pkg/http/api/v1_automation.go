package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/danieldin95/lightstar/pkg/event"
	"github.com/danieldin95/lightstar/pkg/task"
	"github.com/gorilla/mux"
)

// Automation exposes task polling and the event stream.
type Automation struct{}

func (Automation) Router(router *mux.Router) {
	router.HandleFunc("/api/v1/task", Automation{}.Tasks).Methods("GET")
	router.HandleFunc("/api/v1/task/{id}", Automation{}.Task).Methods("GET")
	router.HandleFunc("/api/v1/events", Automation{}.Events).Methods("GET")
}

// Task returns one task. Non-admins only see their own tasks.
func (Automation) Task(w http.ResponseWriter, r *http.Request) {
	user, ok := GetUser(r)
	if !ok {
		ErrorJson(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return
	}
	id, ok := GetArg(r, "id")
	if !ok || id == "" {
		ErrorJson(w, http.StatusBadRequest, "invalid_id", "task id is required")
		return
	}
	obj, found := task.Get(id)
	if !found {
		ErrorJson(w, http.StatusNotFound, "not_found", "task not found")
		return
	}
	if !IsAdmin(user) && obj.User != user.Name {
		ErrorJson(w, http.StatusForbidden, "forbidden", "task belongs to another user")
		return
	}
	ResponseJson(w, obj)
}

// Tasks lists recent tasks.
func (Automation) Tasks(w http.ResponseWriter, r *http.Request) {
	user, ok := GetUser(r)
	if !ok {
		ErrorJson(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return
	}
	owner := ""
	if !IsAdmin(user) {
		owner = user.Name
	}
	items := task.List(owner)
	ResponseJson(w, struct {
		Items []task.Task `json:"items"`
		Total int         `json:"total"`
	}{Items: items, Total: len(items)})
}

func writeSSE(w http.ResponseWriter, ev event.Event) bool {
	data, err := json.Marshal(ev)
	if err != nil {
		return false
	}
	if _, err := fmt.Fprintf(w, "data: %s\n\n", data); err != nil {
		return false
	}
	return true
}

// Events streams SSE events. Recent events are replayed first so a consumer
// that connects just after an action still sees it.
func (Automation) Events(w http.ResponseWriter, r *http.Request) {
	if _, ok := GetUser(r); !ok {
		ErrorJson(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		ErrorJson(w, http.StatusInternalServerError, "streaming_unsupported", "the response writer cannot stream")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)

	for _, ev := range event.Recent(10) {
		if !writeSSE(w, ev) {
			return
		}
	}
	if _, err := fmt.Fprint(w, ": ready\n\n"); err != nil {
		return
	}
	flusher.Flush()

	ch, unsubscribe := event.Subscribe()
	defer unsubscribe()
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case ev, open := <-ch:
			if !open {
				return
			}
			if !writeSSE(w, ev) {
				return
			}
			flusher.Flush()
		case <-ticker.C:
			if _, err := fmt.Fprint(w, ": keepalive\n\n"); err != nil {
				return
			}
			flusher.Flush()
		case <-r.Context().Done():
			return
		}
	}
}
