package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/danieldin95/lightstar/pkg/compute"
	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
	"github.com/danieldin95/lightstar/pkg/task"
)

func waitEnvironmentTask(t *testing.T, id string) task.Task {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		item, ok := task.Get(id)
		_, busy := environmentCreations.Load(item.Target)
		if ok && !busy && (item.State == task.StateDone || item.State == task.StateFailed) {
			return item
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("environment task %s did not finish", id)
	return task.Task{}
}

func TestEnvironmentAsyncPreflightAndDuplicate(t *testing.T) {
	password := automationFixture(t)
	seedImage(t, "ubuntu")
	seedTemplate(t, "ubuntu", "ubuntu", false)
	started, release := make(chan struct{}), make(chan struct{})
	withPreflight(t, func(string, string, string) (string, error) {
		select {
		case <-started:
		default:
			close(started)
		}
		<-release
		return "", fmt.Errorf("Permission denied (publickey)")
	})
	router := v1Router()
	body := `{"name":"app-task","template":"ubuntu","project":{"url":"git@github.com:acme/app.git"}}`
	w := httptest.NewRecorder()
	returned := make(chan struct{})
	go func() {
		router.ServeHTTP(w, basicRequest("POST", "/api/v1/environment?async=true", "admin", password, body))
		close(returned)
	}()
	var taskID string
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
		<-returned
		if taskID != "" {
			waitEnvironmentTask(t, taskID)
		}
	}()
	select {
	case <-returned:
	case <-time.After(time.Second):
		t.Fatal("async request waited for repository preflight")
	}
	if w.Code != http.StatusAccepted {
		t.Fatalf("create = %d %s", w.Code, w.Body.String())
	}
	var accepted struct {
		TaskID string `json:"taskId"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &accepted); err != nil {
		t.Fatal(err)
	}
	taskID = accepted.TaskID
	if taskID == "" {
		t.Fatal("missing taskId")
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("preflight did not start")
	}
	current, _ := task.Get(taskID)
	if current.Op != "environment.create" || current.Target != "app-task" || current.User != "admin" || current.State != task.StateRunning || current.Stage != "preflight" {
		t.Fatalf("running task = %+v", current)
	}
	duplicate := httptest.NewRecorder()
	router.ServeHTTP(duplicate, basicRequest("POST", "/api/v1/environment?async=true", "admin", password, body))
	if duplicate.Code != 409 || len(task.List("")) != 1 {
		t.Fatalf("duplicate = %d %s", duplicate.Code, duplicate.Body.String())
	}
	close(release)
	failed := waitEnvironmentTask(t, taskID)
	if failed.State != task.StateFailed || failed.ErrorCode != "project_unreachable" || !strings.Contains(failed.Error, "publickey") || failed.FinishedAt == "" {
		t.Fatalf("failed task = %+v", failed)
	}
	if _, exists := service.SERVICE.Environments.Get("app-task"); exists {
		t.Fatal("preflight failure persisted an environment")
	}
}

func TestEnvironmentAsyncSuccessAndSyncCompatibility(t *testing.T) {
	password := automationFixture(t)
	seedImage(t, "ubuntu")
	seedTemplate(t, "ubuntu", "ubuntu", false)
	if err := service.SERVICE.Templates.SetOwner("ubuntu", "bob"); err != nil {
		t.Fatal(err)
	}
	if _, err := service.SERVICE.Secrets.CreateDeployKey("git-key"); err != nil {
		t.Fatal(err)
	}
	if err := service.SERVICE.Secrets.SetOwner("git-key", "bob"); err != nil {
		t.Fatal(err)
	}
	withPreflight(t, func(url, ref, key string) (string, error) {
		if strings.HasPrefix(url, "git@") && !strings.HasPrefix(key, "-----BEGIN OPENSSH PRIVATE KEY-----") {
			return "", fmt.Errorf("deploy key was not supplied to async preflight")
		}
		return "github.com ssh-ed25519 AAAA\n", nil
	})
	withGuestAddress(t, func(*compute.Domain) (string, bool, error) { return "", false, fmt.Errorf("not ready yet") })
	oldCreate := createEnvironmentGuest
	t.Cleanup(func() { createEnvironmentGuest = oldCreate })
	createEnvironmentGuest = func(conf *schema.Instance) (*compute.Domain, compute.DomainXML, int, error) {
		if conf.Template != "ubuntu" || len(conf.Disks) != 1 || conf.CloudInit.User != "ubuntu" || !strings.Contains(conf.CloudInit.UserData, "git clone") {
			return nil, compute.DomainXML{}, 500, fmt.Errorf("template/bootstrap was not applied")
		}
		return &compute.Domain{Name: conf.Name, UUID: "uuid-" + conf.Name}, compute.DomainXML{}, 0, nil
	}
	router := v1Router()
	w := httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("POST", "/api/v1/environment?async=true", "bob", "bob-secret",
		`{"name":"app-task","template":"ubuntu","project":{"url":"git@github.com:acme/app.git","auth":{"type":"ssh_deploy_key","secretRef":"git-key"}}}`))
	if w.Code != 202 {
		t.Fatalf("async create = %d %s", w.Code, w.Body.String())
	}
	var accepted struct {
		TaskID string `json:"taskId"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &accepted); err != nil {
		t.Fatal(err)
	}
	finished := waitEnvironmentTask(t, accepted.TaskID)
	if finished.State != task.StateDone || finished.Stage != "done" || finished.Progress != 100 || len(finished.Items) != 1 || finished.Items[0] != "app-task" {
		t.Fatalf("finished = %+v", finished)
	}
	environment, exists := service.SERVICE.Environments.Get("app-task")
	if !exists || environment.Owner != "bob" || environment.Instance != "uuid-app-task" {
		t.Fatalf("environment = %+v", environment)
	}
	meta, exists := service.SERVICE.Meta.Get("app-task")
	if !exists || meta.Owner != "bob" || meta.Labels[EnvironmentLabel] != "app-task" {
		t.Fatalf("metadata = %+v", meta)
	}
	status := httptest.NewRecorder()
	router.ServeHTTP(status, basicRequest("GET", "/api/v1/task/"+accepted.TaskID, "bob", "bob-secret", ""))
	if status.Code != 200 || strings.Contains(status.Body.String(), "PRIVATE KEY") || !strings.Contains(status.Body.String(), `"target":"app-task"`) {
		t.Fatalf("task status = %d %s", status.Code, status.Body.String())
	}
	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("POST", "/api/v1/environment", "admin", password,
		`{"name":"sync-app","template":"ubuntu","project":{"url":"https://github.com/acme/app.git"}}`))
	if w.Code != 201 || !strings.Contains(w.Body.String(), `"environment"`) || strings.Contains(w.Body.String(), "taskId") || len(task.List("")) != 1 {
		t.Fatalf("legacy create = %d %s", w.Code, w.Body.String())
	}
}

func TestEnvironmentAsyncCreateFailure(t *testing.T) {
	password := automationFixture(t)
	seedImage(t, "ubuntu")
	seedTemplate(t, "ubuntu", "ubuntu", false)
	withPreflight(t, func(string, string, string) (string, error) { return "", nil })
	oldCreate := createEnvironmentGuest
	t.Cleanup(func() { createEnvironmentGuest = oldCreate })
	createEnvironmentGuest = func(*schema.Instance) (*compute.Domain, compute.DomainXML, int, error) {
		return nil, compute.DomainXML{}, 500, fmt.Errorf("disk full")
	}
	w := httptest.NewRecorder()
	v1Router().ServeHTTP(w, basicRequest("POST", "/api/v1/environment?async=true", "admin", password,
		`{"name":"app-task","template":"ubuntu","project":{"url":"https://github.com/acme/app.git"}}`))
	var accepted struct {
		TaskID string `json:"taskId"`
	}
	if w.Code != 202 {
		t.Fatalf("create = %d %s", w.Code, w.Body.String())
	}
	if err := json.Unmarshal(w.Body.Bytes(), &accepted); err != nil {
		t.Fatal(err)
	}
	failed := waitEnvironmentTask(t, accepted.TaskID)
	if failed.State != task.StateFailed || failed.Stage != "creating" || failed.ErrorCode != "create_failed" || failed.Error != "disk full" || failed.FinishedAt == "" {
		t.Fatalf("failed = %+v", failed)
	}
}

func TestEnvironmentAsyncValidationDoesNotCreateTask(t *testing.T) {
	password := automationFixture(t)
	seedImage(t, "ubuntu")
	for _, body := range []string{
		`{"name":"","image":"ubuntu","project":{"url":"https://x/y"}}`,
		`{"name":"app","template":"missing","project":{"url":"https://x/y"}}`,
		`{"name":"app","image":"ubuntu","sshKeys":["invalid"],"project":{"url":"https://x/y"}}`,
	} {
		w := httptest.NewRecorder()
		v1Router().ServeHTTP(w, basicRequest("POST", "/api/v1/environment?async=true", "admin", password, body))
		if w.Code < 400 || len(task.List("")) != 0 {
			t.Fatalf("invalid create = %d %s", w.Code, w.Body.String())
		}
	}
}
