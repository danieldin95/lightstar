package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/danieldin95/lightstar/pkg/compute"
	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
	"github.com/danieldin95/lightstar/pkg/task"
)

func waitInstanceTask(t *testing.T, id string) task.Task {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		item, ok := task.Get(id)
		if ok && (item.State == task.StateDone || item.State == task.StateFailed) {
			return item
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("instance task %s did not finish", id)
	return task.Task{}
}

func stubInstanceCreate(t *testing.T) {
	t.Helper()
	old := createInstance
	t.Cleanup(func() { createInstance = old })
	createInstance = func(conf *schema.Instance) (*compute.Domain, compute.DomainXML, int, error) {
		if conf.Template != "ubuntu" || conf.CloudInit == nil || conf.CloudInit.User != "ubuntu" ||
			len(conf.CloudInit.SSHKeys) != 1 {
			return nil, compute.DomainXML{}, http.StatusInternalServerError, fmt.Errorf("template or cloud-init was not applied")
		}
		return &compute.Domain{Name: conf.Name, UUID: "uuid-" + conf.Name}, compute.DomainXML{}, 0, nil
	}
}

func acceptedTask(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	if w.Code != http.StatusAccepted {
		t.Fatalf("async create = %d %s", w.Code, w.Body.String())
	}
	var accepted struct {
		TaskID string `json:"taskId"`
		Name   string `json:"name"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &accepted); err != nil {
		t.Fatal(err)
	}
	if accepted.TaskID == "" {
		t.Fatal("missing taskId")
	}
	return accepted.TaskID
}

func TestInstanceAsyncCreate(t *testing.T) {
	password := automationFixture(t)
	seedImage(t, "ubuntu")
	seedTemplate(t, "ubuntu", "ubuntu", false)
	stubInstanceCreate(t)
	body := `{"name":"inst-async","template":"ubuntu","cloudInit":{"user":"ubuntu","sshKeys":["ssh-ed25519 AAAA test"]}}`
	w := httptest.NewRecorder()
	v1Router().ServeHTTP(w, basicRequest("POST", "/api/v1/instance?async=true", "admin", password, body))
	taskID := acceptedTask(t, w)

	finished := waitInstanceTask(t, taskID)
	if finished.Op != "instance.create" || finished.Target != "inst-async" || finished.User != "admin" ||
		finished.State != task.StateDone || finished.Stage != "created" || finished.Progress != 100 ||
		len(finished.Items) != 1 || finished.Items[0] != "inst-async" || finished.FinishedAt == "" {
		t.Fatalf("finished = %+v", finished)
	}
	meta, exists := service.SERVICE.Meta.Get("inst-async")
	if !exists || meta.Owner != "admin" || meta.Labels[TemplateLabel] != "ubuntu" {
		t.Fatalf("metadata = %+v", meta)
	}
	status := httptest.NewRecorder()
	v1Router().ServeHTTP(status, basicRequest("GET", "/api/v1/task/"+taskID, "admin", password, ""))
	if status.Code != http.StatusOK || !json.Valid(status.Body.Bytes()) {
		t.Fatalf("task status = %d %s", status.Code, status.Body.String())
	}
}

func TestInstanceAsyncCreateFailure(t *testing.T) {
	password := automationFixture(t)
	seedImage(t, "ubuntu")
	seedTemplate(t, "ubuntu", "ubuntu", false)
	old := createInstance
	t.Cleanup(func() { createInstance = old })
	createInstance = func(*schema.Instance) (*compute.Domain, compute.DomainXML, int, error) {
		return nil, compute.DomainXML{}, http.StatusInternalServerError, fmt.Errorf("disk full")
	}
	w := httptest.NewRecorder()
	v1Router().ServeHTTP(w, basicRequest("POST", "/api/v1/instance?async=true", "admin", password,
		`{"name":"inst-fail","template":"ubuntu"}`))
	taskID := acceptedTask(t, w)
	failed := waitInstanceTask(t, taskID)
	if failed.State != task.StateFailed || failed.ErrorCode != "create_failed" || failed.Error != "disk full" || failed.FinishedAt == "" {
		t.Fatalf("failed = %+v", failed)
	}
	if _, exists := service.SERVICE.Meta.Get("inst-fail"); exists {
		t.Fatal("failed creation persisted instance metadata")
	}
}

func TestInstanceAsyncValidationDoesNotCreateTask(t *testing.T) {
	password := automationFixture(t)
	seedImage(t, "ubuntu")
	for _, body := range []string{
		`{"name":"","template":"ubuntu","async":true}`,
		`{"name":"inst","template":"missing","async":true}`,
		`{"name":"inst","template":"ubuntu","cloudInit":{"sshKeys":["invalid"]},"async":true}`,
	} {
		w := httptest.NewRecorder()
		v1Router().ServeHTTP(w, basicRequest("POST", "/api/v1/instance", "admin", password, body))
		if w.Code < 400 || len(task.List("")) != 0 {
			t.Fatalf("invalid create = %d %s (tasks %d)", w.Code, w.Body.String(), len(task.List("")))
		}
	}
}

func TestInstanceSyncCreateStaysSynchronousAndBodyHint(t *testing.T) {
	password := automationFixture(t)
	seedImage(t, "ubuntu")
	seedTemplate(t, "ubuntu", "ubuntu", false)
	stubInstanceCreate(t)
	router := v1Router()
	w := httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("POST", "/api/v1/instance", "admin", password,
		`{"name":"inst-sync","template":"ubuntu","cloudInit":{"user":"ubuntu","sshKeys":["ssh-ed25519 AAAA test"]}}`))
	if w.Code != http.StatusCreated || len(task.List("")) != 0 {
		t.Fatalf("sync create = %d %s (tasks %d)", w.Code, w.Body.String(), len(task.List("")))
	}
	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("POST", "/api/v1/instance", "admin", password,
		`{"name":"inst-body","template":"ubuntu","cloudInit":{"user":"ubuntu","sshKeys":["ssh-ed25519 AAAA test"]},"async":true}`))
	taskID := acceptedTask(t, w)
	finished := waitInstanceTask(t, taskID)
	if finished.Target != "inst-body" || finished.State != task.StateDone {
		t.Fatalf("body async task = %+v", finished)
	}
}
