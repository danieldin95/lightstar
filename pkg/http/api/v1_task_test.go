package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/danieldin95/lightstar/pkg/service"
	"github.com/danieldin95/lightstar/pkg/task"
)

func TestV1TaskAccessAndResponse(t *testing.T) {
	password := v1Fixture(t)
	task.Reset()
	t.Cleanup(task.Reset)
	router := v1Router()
	adminTask := task.Create("instance.batch", "admin")
	bobTask := task.Create("instance.batch", "bob")
	task.Update(bobTask.Id, func(item *task.Task) {
		item.State = task.StateFailed
		item.Progress = 50
		item.Items = []string{"vm-1"}
		item.Error = "second guest failed"
		item.StartedAt = "2026-01-01T00:00:00Z"
	})
	wantBob, _ := task.Get(bobTask.Id)
	for _, tc := range []struct {
		name, user, password, id string
		status                   int
		errorCode                string
	}{
		{"anonymous", "", "", bobTask.Id, 401, "unauthorized"},
		{"wrong password", "bob", "wrong", bobTask.Id, 401, "unauthorized"},
		{"owner", "bob", "bob-secret", bobTask.Id, 200, ""},
		{"admin reads foreign task", "admin", password, bobTask.Id, 200, ""},
		{"foreign task", "bob", "bob-secret", adminTask.Id, 403, "forbidden"},
		{"missing task", "bob", "bob-secret", "missing", 404, "not_found"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest("GET", "/api/v1/task/"+tc.id, nil)
			if tc.user != "" {
				req.SetBasicAuth(tc.user, tc.password)
			}
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)
			if w.Code != tc.status {
				t.Fatalf("status = %d, want %d: %s", w.Code, tc.status, w.Body.String())
			}
			if tc.errorCode != "" {
				var body struct {
					Error struct{ Code, Message string }
				}
				if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
					t.Fatal(err)
				}
				if body.Error.Code != tc.errorCode || body.Error.Message == "" {
					t.Fatalf("error envelope = %s", w.Body.String())
				}
				return
			}
			var got task.Task
			if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, wantBob) {
				t.Fatalf("task response = %+v, want %+v", got, wantBob)
			}
		})
	}
}

func TestV1TaskListVisibility(t *testing.T) {
	password := v1Fixture(t)
	task.Reset()
	t.Cleanup(task.Reset)
	router := v1Router()
	for _, tc := range []struct {
		name, user, password string
		seed                 bool
		want                 int
	}{
		{"empty", "admin", password, false, 0},
		{"admin sees all", "admin", password, true, 2},
		{"guest sees own", "bob", "bob-secret", true, 1},
		{"anonymous", "", "", false, -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			task.Reset()
			if tc.seed {
				task.Create("instance.batch", "admin")
				task.Create("instance.batch", "bob")
			}
			req := httptest.NewRequest("GET", "/api/v1/task", nil)
			if tc.user != "" {
				req.SetBasicAuth(tc.user, tc.password)
			}
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)
			if tc.want < 0 {
				if w.Code != http.StatusUnauthorized {
					t.Fatalf("anonymous list = %d: %s", w.Code, w.Body.String())
				}
				return
			}
			var body struct {
				Items []task.Task `json:"items"`
				Total int         `json:"total"`
			}
			if w.Code != http.StatusOK {
				t.Fatalf("list status = %d: %s", w.Code, w.Body.String())
			}
			if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			if body.Items == nil || len(body.Items) != tc.want || body.Total != tc.want {
				t.Fatalf("list response = %s, want %d items", w.Body.String(), tc.want)
			}
			for _, item := range body.Items {
				if tc.user == "bob" && item.User != "bob" {
					t.Fatalf("guest saw foreign task: %+v", item)
				}
			}
		})
	}
}

func TestV1TaskDelete(t *testing.T) {
	password := automationFixture(t)
	router := v1Router()
	_, readOnly, err := service.SERVICE.Tokens.Create("task-reader", "admin", []string{service.ScopeInstanceR}, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	// The manager's node-service token carries node:instances:rw, not the
	// node-local instance:rw; task cleanup is proxied and must accept it.
	_, nodeService, err := service.SERVICE.Tokens.Create("task-node-service", "admin",
		[]string{service.ScopeNodeInstancesR, service.ScopeNodeInstancesRW}, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	_, nodeReader, err := service.SERVICE.Tokens.Create("task-node-reader", "admin",
		[]string{service.ScopeNodeInstancesR}, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, user, password, owner, state, token, code string
		status                                          int
	}{
		{"anonymous", "", "", "bob", task.StateDone, "", "unauthorized", 401},
		{"bad password", "bob", "wrong", "bob", task.StateDone, "", "unauthorized", 401},
		{"foreign task", "bob", "bob-secret", "admin", task.StateDone, "", "forbidden", 403},
		{"read only token", "", "", "admin", task.StateDone, readOnly, "forbidden", 403},
		{"node service token", "", "", "admin", task.StateDone, nodeService, "", 200},
		{"node read only token", "", "", "admin", task.StateDone, nodeReader, "forbidden", 403},
		{"pending owner", "bob", "bob-secret", "bob", task.StatePending, "", "task_active", 409},
		{"running admin", "admin", password, "bob", task.StateRunning, "", "task_active", 409},
		{"done owner", "bob", "bob-secret", "bob", task.StateDone, "", "", 200},
		{"failed owner", "bob", "bob-secret", "bob", task.StateFailed, "", "", 200},
		{"admin foreign", "admin", password, "bob", task.StateFailed, "", "", 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			item := task.Create("environment.create", tc.owner)
			task.Update(item.Id, func(item *task.Task) { item.State = tc.state })
			req := httptest.NewRequest("DELETE", "/api/v1/task/"+item.Id, nil)
			if tc.user != "" {
				req.SetBasicAuth(tc.user, tc.password)
			}
			if tc.token != "" {
				req.Header.Set("Authorization", "Bearer "+tc.token)
			}
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)
			var body struct{ Error struct{ Code string } }
			if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || w.Code != tc.status || body.Error.Code != tc.code {
				t.Fatalf("delete = %d %s (%v)", w.Code, w.Body.String(), err)
			}
			_, exists := task.Get(item.Id)
			if exists != (tc.status != 200) {
				t.Fatalf("task exists after delete: %v", exists)
			}
		})
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("DELETE", "/api/v1/task/missing", "admin", password, ""))
	if w.Code != http.StatusNotFound {
		t.Fatalf("delete unknown task = %d %s", w.Code, w.Body.String())
	}
}
