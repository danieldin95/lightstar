package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/danieldin95/lightstar/pkg/compute"
	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
	"github.com/danieldin95/lightstar/pkg/task"
)

func stubTaskCleanup(t *testing.T, doms map[string]*compute.Domain) *[]string {
	t.Helper()
	oldLookup := lookupGuest
	t.Cleanup(func() { lookupGuest = oldLookup })
	lookupGuest = func(id string) (*compute.Domain, error) {
		if dom, ok := doms[id]; ok {
			return dom, nil
		}
		return nil, fmt.Errorf("%s not found", id)
	}
	oldDelete := deleteInstance
	t.Cleanup(func() { deleteInstance = oldDelete })
	deleted := make([]string, 0, len(doms))
	deleteInstance = func(dom *compute.Domain) (int, error) {
		deleted = append(deleted, dom.Name)
		return 0, nil
	}
	return &deleted
}

func finishedTask(t *testing.T, op, target string, items []string) task.Task {
	t.Helper()
	created := task.Create(op, "admin")
	task.Update(created.Id, func(item *task.Task) {
		item.State, item.Stage, item.Progress = task.StateDone, "created", 100
		item.Target = target
		item.Items = items
	})
	return created
}

func deleteTaskRequest(t *testing.T, password, id, query string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	v1Router().ServeHTTP(w, basicRequest("DELETE", "/api/v1/task/"+id+query, "admin", password, ""))
	return w
}

func TestTaskDeleteWithInstances(t *testing.T) {
	password := automationFixture(t)
	deleted := stubTaskCleanup(t, map[string]*compute.Domain{
		"g-one": {Name: "g-one", UUID: "uuid-one"},
		"g-two": {Name: "g-two", UUID: "uuid-two"},
	})
	if err := service.SERVICE.Meta.Set(service.InstanceMeta{Name: "g-one", Owner: "admin"}); err != nil {
		t.Fatal(err)
	}
	created := finishedTask(t, "instance.create", "g-one", []string{"g-one", "g-two", "g-one"})
	if w := deleteTaskRequest(t, password, created.Id, "?withInstances=true"); w.Code != http.StatusOK {
		t.Fatalf("delete = %d %s", w.Code, w.Body.String())
	}
	if got := *deleted; len(got) != 2 || got[0] != "g-one" || got[1] != "g-two" {
		t.Fatalf("deleted = %v", got)
	}
	if _, exists := task.Get(created.Id); exists {
		t.Fatal("task record was kept")
	}
	if _, exists := service.SERVICE.Meta.Get("g-one"); exists {
		t.Fatal("instance metadata was kept")
	}
}

func TestTaskDeleteKeepsInstancesByDefault(t *testing.T) {
	password := automationFixture(t)
	deleted := stubTaskCleanup(t, map[string]*compute.Domain{
		"g-one": {Name: "g-one", UUID: "uuid-one"},
	})
	created := finishedTask(t, "instance.create", "g-one", []string{"g-one"})
	if w := deleteTaskRequest(t, password, created.Id, ""); w.Code != http.StatusOK {
		t.Fatalf("delete = %d %s", w.Code, w.Body.String())
	}
	if len(*deleted) != 0 {
		t.Fatalf("guests were deleted without the flag: %v", *deleted)
	}
	if _, exists := task.Get(created.Id); exists {
		t.Fatal("task record was kept")
	}
}

func TestTaskDeleteWithEnvironmentInstances(t *testing.T) {
	password := automationFixture(t)
	deleted := stubTaskCleanup(t, map[string]*compute.Domain{
		"app-guest": {Name: "app-guest", UUID: "uuid-app"},
	})
	if err := service.SERVICE.Environments.Add(schema.Environment{
		Name: "app", InstanceName: "app-guest", Owner: "admin",
	}); err != nil {
		t.Fatal(err)
	}
	created := finishedTask(t, "environment.create", "app", []string{"app-guest"})
	if w := deleteTaskRequest(t, password, created.Id, "?withInstances=true"); w.Code != http.StatusOK {
		t.Fatalf("delete = %d %s", w.Code, w.Body.String())
	}
	if len(*deleted) != 1 || (*deleted)[0] != "app-guest" {
		t.Fatalf("deleted = %v", *deleted)
	}
	if _, exists := service.SERVICE.Environments.Get("app"); exists {
		t.Fatal("environment record was kept")
	}
	if _, exists := task.Get(created.Id); exists {
		t.Fatal("task record was kept")
	}
}

func TestTaskDeleteWithInstancesRejectedWhileActive(t *testing.T) {
	password := automationFixture(t)
	deleted := stubTaskCleanup(t, map[string]*compute.Domain{
		"g-one": {Name: "g-one", UUID: "uuid-one"},
	})
	created := task.Create("instance.create", "admin")
	task.Update(created.Id, func(item *task.Task) { item.Items = []string{"g-one"} })
	if w := deleteTaskRequest(t, password, created.Id, "?withInstances=true"); w.Code != http.StatusConflict {
		t.Fatalf("delete = %d %s", w.Code, w.Body.String())
	}
	if len(*deleted) != 0 {
		t.Fatal("running task deleted its instances")
	}
	if _, exists := task.Get(created.Id); !exists {
		t.Fatal("running task record was deleted")
	}
}

func TestTaskDeleteCleanupFailureKeepsTask(t *testing.T) {
	password := automationFixture(t)
	stubTaskCleanup(t, map[string]*compute.Domain{
		"g-one": {Name: "g-one", UUID: "uuid-one"},
	})
	oldDelete := deleteInstance
	t.Cleanup(func() { deleteInstance = oldDelete })
	deleteInstance = func(*compute.Domain) (int, error) {
		return http.StatusInternalServerError, fmt.Errorf("disk is busy")
	}
	created := finishedTask(t, "instance.create", "g-one", []string{"g-one"})
	w := deleteTaskRequest(t, password, created.Id, "?withInstances=true")
	if w.Code != http.StatusInternalServerError || !strings.Contains(w.Body.String(), "disk is busy") {
		t.Fatalf("delete = %d %s", w.Code, w.Body.String())
	}
	if _, exists := task.Get(created.Id); !exists {
		t.Fatal("failed cleanup deleted the task record")
	}
}
