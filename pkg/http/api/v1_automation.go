package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/danieldin95/lightstar/pkg/event"
	"github.com/danieldin95/lightstar/pkg/service"
	"github.com/danieldin95/lightstar/pkg/task"
	"github.com/gorilla/mux"
)

// Automation exposes task polling and the event stream.
type Automation struct{}

func (Automation) Router(router *mux.Router) {
	router.HandleFunc("/api/v1/task", Automation{}.Tasks).Methods("GET")
	router.HandleFunc("/api/v1/task/{id}", Automation{}.Task).Methods("GET")
	router.HandleFunc("/api/v1/task/{id}", Automation{}.TaskDelete).Methods("DELETE")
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
	if !isManagerAdmin(user) && obj.User != user.Name {
		ErrorJson(w, http.StatusForbidden, "forbidden", "task belongs to another user")
		return
	}
	ResponseJson(w, obj)
}

// TaskDelete removes a finished task record. With ?withInstances=true the
// guests the task created (and their owned disks) are removed as well; an
// environment task also removes its environment record.
//
// The manager reaches this route through its node proxy, whose service token
// carries node:instances:rw rather than the node-local instance:rw. Both are
// accepted so the Catalog task batch can remove finished records without
// minting a second token; the owner check below still keeps a node-service
// token from deleting another user's task unless its owner is an administrator.
func (Automation) TaskDelete(w http.ResponseWriter, r *http.Request) {
	user, ok := GetUser(r)
	if !ok {
		ErrorJson(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return
	}
	if !HasScope(user, service.ScopeInstanceRW) && !HasScope(user, service.ScopeNodeInstancesRW) {
		ErrorJson(w, http.StatusForbidden, "forbidden", "instance:rw or node:instances:rw scope required")
		return
	}
	id, _ := GetArg(r, "id")
	item, found := task.Get(id)
	if !found {
		ErrorJson(w, http.StatusNotFound, "not_found", "task not found")
		return
	}
	if !isManagerAdmin(user) && item.User != user.Name {
		ErrorJson(w, http.StatusForbidden, "forbidden", "task belongs to another user")
		return
	}
	if strings.EqualFold(r.URL.Query().Get("withInstances"), "true") {
		if item.State != task.StateDone && item.State != task.StateFailed {
			ErrorJson(w, http.StatusConflict, "task_active", "only finished tasks can delete their instances")
			return
		}
		if status, code, err := deleteTaskResources(item); err != nil {
			ErrorJson(w, status, code, err.Error())
			return
		}
	}
	if err := task.Delete(id); err != nil {
		switch {
		case errors.Is(err, task.ErrNotFound):
			ErrorJson(w, http.StatusNotFound, "not_found", err.Error())
		case errors.Is(err, task.ErrActive):
			ErrorJson(w, http.StatusConflict, "task_active", err.Error())
		default:
			ErrorJson(w, http.StatusInternalServerError, "task_store", "failed to persist task deletion")
		}
		return
	}
	ResponseJson(w, map[string]string{"message": "deleted"})
}

// deleteTaskResources removes the guests and environment a finished task
// created. Resources already removed by hand are skipped so the task record
// can still be deleted.
func deleteTaskResources(item task.Task) (int, string, error) {
	if item.Op == "environment.create" && item.Target != "" && service.SERVICE.Environments != nil {
		if environment, ok := service.SERVICE.Environments.Get(item.Target); ok {
			return deleteEnvironmentResources(environment)
		}
	}
	return deleteTaskGuests(item.Items)
}

// deleteTaskGuests stops and removes each named guest together with its owned
// disks and instance metadata.
func deleteTaskGuests(names []string) (int, string, error) {
	seen := make(map[string]bool, len(names))
	for _, name := range names {
		name = strings.TrimSpace(name)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		dom, err := lookupGuest(name)
		if err != nil || dom == nil {
			continue
		}
		active, _ := dom.IsActive()
		if active {
			_ = dom.DestroyFlags(0)
			for i := 0; i < 20; i++ {
				if active, _ = dom.IsActive(); !active {
					break
				}
				time.Sleep(200 * time.Millisecond)
			}
		}
		if active {
			dom.Free()
			return http.StatusConflict, "guest_active", fmt.Errorf("%s is still running", name)
		}
		status, err := deleteInstance(dom)
		dom.Free()
		if err != nil {
			return status, "delete_failed", fmt.Errorf("delete %s: %w", name, err)
		}
		if service.SERVICE.Meta != nil {
			_ = service.SERVICE.Meta.Del(name)
		}
	}
	return 0, "", nil
}

// Tasks lists recent tasks.
func (Automation) Tasks(w http.ResponseWriter, r *http.Request) {
	user, ok := GetUser(r)
	if !ok {
		ErrorJson(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return
	}
	owner := ""
	if !isManagerAdmin(user) {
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
	// The id field is the SSE resume watermark: a consumer that reconnects
	// with Last-Event-ID only receives what it has not seen.
	if ev.Id != "" {
		if _, err := fmt.Fprintf(w, "id: %s\ndata: %s\n\n", ev.Id, data); err != nil {
			return false
		}
		return true
	}
	if _, err := fmt.Fprintf(w, "data: %s\n\n", data); err != nil {
		return false
	}
	return true
}

// Events streams SSE events. Without Last-Event-ID the newest events are
// replayed so a consumer that connects just after an action still sees it.
// With Last-Event-ID only the events after that watermark are sent; when the
// watermark has fallen out of the ring the stream reports stream.reset and the
// consumer must reconcile through the API.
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
	lastID := strings.TrimSpace(r.Header.Get("Last-Event-ID"))
	if lastID == "" {
		lastID = strings.TrimSpace(GetQueryOne(r, "lastEventId"))
	}
	replay, resumed := event.Since(lastID)
	watermark, _ := event.Watermark()

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	if watermark != "" {
		w.Header().Set("X-LightStar-Event-Id", watermark)
	}
	w.WriteHeader(http.StatusOK)

	if lastID != "" && !resumed {
		if !writeSSE(w, event.Event{
			Type: "stream.reset",
			Data: map[string]interface{}{"reason": "unknown_last_event_id", "lastEventId": lastID},
		}) {
			return
		}
		replay = event.Recent(10)
	}
	for _, ev := range replay {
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
