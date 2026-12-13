package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/danieldin95/lightstar/pkg/compute"
	"github.com/danieldin95/lightstar/pkg/event"
	"github.com/danieldin95/lightstar/pkg/service"
	"github.com/danieldin95/lightstar/pkg/task"
)

func automationFixture(t *testing.T) string {
	t.Helper()
	password := v1Fixture(t)
	oldMeta := service.SERVICE.Meta
	service.SERVICE.Meta = &service.InstanceMetas{}
	if err := service.SERVICE.Meta.Load(filepath.Join(t.TempDir(), "instances.json")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { service.SERVICE.Meta = oldMeta })
	oldImages, oldTemplates := service.SERVICE.Images, service.SERVICE.Templates
	dir := t.TempDir()
	service.SERVICE.Images = &service.Images{}
	if err := service.SERVICE.Images.Load(filepath.Join(dir, "images.json")); err != nil {
		t.Fatal(err)
	}
	service.SERVICE.Templates = &service.Templates{}
	if err := service.SERVICE.Templates.Load(filepath.Join(dir, "templates.json")); err != nil {
		t.Fatal(err)
	}
	oldSecrets, oldEnvironments := service.SERVICE.Secrets, service.SERVICE.Environments
	service.SERVICE.Secrets = &service.Secrets{}
	if err := service.SERVICE.Secrets.Load(filepath.Join(dir, "secrets.json"), filepath.Join(dir, "secret.key")); err != nil {
		t.Fatal(err)
	}
	service.SERVICE.Environments = &service.Environments{}
	if err := service.SERVICE.Environments.Load(filepath.Join(dir, "environments.json")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		service.SERVICE.Images, service.SERVICE.Templates = oldImages, oldTemplates
		service.SERVICE.Secrets, service.SERVICE.Environments = oldSecrets, oldEnvironments
	})
	oldEventMax := event.DEFAULT.Max
	event.Reset()
	t.Cleanup(func() { event.Reset(); event.DEFAULT.Max = oldEventMax })
	task.Reset()
	t.Cleanup(task.Reset)
	idem.Reset()
	t.Cleanup(idem.Reset)
	return password
}

func fakeV1Lookup(t *testing.T, domains map[string]*compute.Domain) {
	t.Helper()
	old := lookupGuest
	t.Cleanup(func() { lookupGuest = old })
	lookupGuest = func(id string) (*compute.Domain, error) {
		if dom, ok := domains[id]; ok {
			return dom, nil
		}
		return nil, fmt.Errorf("domain not found")
	}
}

func basicRequest(method, target, user, password string, body string) *http.Request {
	var reader *strings.Reader
	if body == "" {
		reader = strings.NewReader("")
	} else {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, target, reader)
	req.SetBasicAuth(user, password)
	return req
}

func TestV1InstanceByNameAndLabels(t *testing.T) {
	password := automationFixture(t)
	router := v1Router()
	fakeV1Lookup(t, map[string]*compute.Domain{
		"web.1": {Name: "web.1", UUID: "uuid-1"},
	})
	if err := service.SERVICE.Meta.Set(service.InstanceMeta{
		Name: "web.1", Owner: "admin", Labels: map[string]string{"ci-run": "123"},
	}); err != nil {
		t.Fatal(err)
	}

	w := httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("GET", "http://lightstar/api/v1/instance/by-name/web.1", "admin", password, ""))
	if w.Code != http.StatusOK {
		t.Fatalf("by-name status = %d: %s", w.Code, w.Body.String())
	}
	var inst struct {
		Name   string            `json:"name"`
		UUID   string            `json:"uuid"`
		Labels map[string]string `json:"labels"`
		Owner  string            `json:"owner"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &inst); err != nil {
		t.Fatal(err)
	}
	if inst.Name != "web.1" || inst.UUID != "uuid-1" || inst.Labels["ci-run"] != "123" || inst.Owner != "admin" {
		t.Fatalf("instance = %+v", inst)
	}

	// Guessing another name is forbidden for a guest account.
	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("GET", "http://lightstar/api/v1/instance/by-name/web.1", "bob", "bob-secret", ""))
	if w.Code != http.StatusForbidden {
		t.Fatalf("guest by-name status = %d", w.Code)
	}

	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("GET", "http://lightstar/api/v1/instance/by-name/missing", "admin", password, ""))
	if w.Code != http.StatusNotFound {
		t.Fatalf("missing guest status = %d", w.Code)
	}
}

func TestV1InstanceListLabelValidation(t *testing.T) {
	password := automationFixture(t)
	router := v1Router()
	w := httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("GET", "http://lightstar/api/v1/instance?label==bad", "admin", password, ""))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("invalid label status = %d: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"error"`) {
		t.Fatalf("error envelope missing: %s", w.Body.String())
	}
}

func TestV1InstanceCreateValidation(t *testing.T) {
	password := automationFixture(t)
	router := v1Router()
	cases := []struct {
		name   string
		body   string
		status int
	}{
		{"malformed json", `{"name":`, http.StatusBadRequest},
		{"missing name", `{"cpu":1}`, http.StatusBadRequest},
		{"reserved label", `{"name":"ok-1","labels":{"lightstar.io/x":"1"}}`, http.StatusUnprocessableEntity},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			router.ServeHTTP(w, basicRequest("POST", "http://lightstar/api/v1/instance", "admin", password, c.body))
			if w.Code != c.status {
				t.Fatalf("status = %d, want %d: %s", w.Code, c.status, w.Body.String())
			}
		})
	}
}

func TestV1InstanceScopeEnforcement(t *testing.T) {
	password := automationFixture(t)
	router := v1Router()
	created, plain, err := service.SERVICE.Tokens.Create("read-only", "admin", []string{service.ScopeInstanceR}, time.Time{})
	if err != nil || created.Id == "" {
		t.Fatal(err)
	}
	req := httptest.NewRequest("POST", "http://lightstar/api/v1/instance", strings.NewReader(`{"name":"scoped-1"}`))
	req.Header.Set("Authorization", "Bearer "+plain)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("read-only token created a guest: %d %s", w.Code, w.Body.String())
	}

	// Admin credentials are not scope limited.
	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("POST", "http://lightstar/api/v1/instance", "admin", password, `{"name":""}`))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("admin empty name status = %d", w.Code)
	}
}

func TestV1InstanceIdempotencyConflict(t *testing.T) {
	password := automationFixture(t)
	router := v1Router()
	idem.Store("admin", "key-1", "other-hash", 201, []byte(`{"id":"cached"}`))

	req := basicRequest("POST", "http://lightstar/api/v1/instance", "admin", password, `{"name":"idem-1"}`)
	req.Header.Set("Idempotency-Key", "key-1")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusConflict {
		t.Fatalf("idempotency conflict status = %d: %s", w.Code, w.Body.String())
	}
}

func TestV1BatchValidation(t *testing.T) {
	password := automationFixture(t)
	router := v1Router()
	cases := []struct {
		name   string
		body   string
		status int
	}{
		{"zero count", `{"count":0,"namePrefix":"ci-"}`, http.StatusBadRequest},
		{"empty prefix", `{"count":1,"namePrefix":""}`, http.StatusBadRequest},
		{"bad labels", `{"count":1,"namePrefix":"ci-","labels":{"BAD":"x"}}`, http.StatusUnprocessableEntity},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			router.ServeHTTP(w, basicRequest("POST", "http://lightstar/api/v1/instance/batch", "admin", password, c.body))
			if w.Code != c.status {
				t.Fatalf("status = %d, want %d: %s", w.Code, c.status, w.Body.String())
			}
		})
	}
}

func TestV1BatchIsAsync(t *testing.T) {
	password := automationFixture(t)
	router := v1Router()
	body := `{"count":1,"namePrefix":"ci-","start":false}`
	w := httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("POST", "http://lightstar/api/v1/instance/batch", "admin", password, body))
	if w.Code != http.StatusAccepted {
		t.Fatalf("batch status = %d: %s", w.Code, w.Body.String())
	}
	var accepted struct {
		TaskId string   `json:"taskId"`
		Names  []string `json:"names"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &accepted); err != nil {
		t.Fatal(err)
	}
	if accepted.TaskId == "" || len(accepted.Names) != 1 || accepted.Names[0] != "ci-1" {
		t.Fatalf("batch response = %+v", accepted)
	}
	// Without virsh the batch task fails, but it must reach a terminal state.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if got, ok := task.Get(accepted.TaskId); ok && (got.State == task.StateDone || got.State == task.StateFailed) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("batch task did not finish")
}

func TestV1TaskAndEventsHandlers(t *testing.T) {
	password := automationFixture(t)
	router := v1Router()
	created := task.Create("instance.batch", "admin")
	task.Update(created.Id, func(t *task.Task) { t.State = task.StateDone })

	w := httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("GET", "http://lightstar/api/v1/task/"+created.Id, "admin", password, ""))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), created.Id) {
		t.Fatalf("task status = %d: %s", w.Code, w.Body.String())
	}

	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("GET", "http://lightstar/api/v1/task/missing", "admin", password, ""))
	if w.Code != http.StatusNotFound {
		t.Fatalf("missing task status = %d", w.Code)
	}

	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("GET", "http://lightstar/api/v1/task/"+created.Id, "bob", "bob-secret", ""))
	if w.Code != http.StatusForbidden {
		t.Fatalf("foreign task status = %d", w.Code)
	}

	// The event stream replays recent events before streaming live ones.
	event.Publish(event.Event{Type: "instance.created", User: "admin"})
	ctx, cancel := context.WithCancel(context.Background())
	req := httptest.NewRequest("GET", "http://lightstar/api/v1/events", nil).WithContext(ctx)
	req.SetBasicAuth("admin", password)
	recorder := httptest.NewRecorder()
	eventRouter := v1Router()
	done := make(chan struct{})
	go func() {
		defer close(done)
		eventRouter.ServeHTTP(recorder, req)
	}()
	time.Sleep(100 * time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("event stream did not stop after cancel")
	}
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), "instance.created") {
		t.Fatalf("event stream = %d %s", recorder.Code, recorder.Body.String())
	}
}

func TestV1InstanceSetOwner(t *testing.T) {
	password := automationFixture(t)
	router := v1Router()
	fakeV1Lookup(t, map[string]*compute.Domain{
		"uuid-owner": {Name: "owner-1", UUID: "uuid-owner"},
	})
	if err := service.SERVICE.Meta.Set(service.InstanceMeta{
		Name: "owner-1", Labels: map[string]string{"stage": "ci"}, Owner: "admin",
	}); err != nil {
		t.Fatal(err)
	}

	// A scoped instance token may not reassign ownership.
	_, plain, err := service.SERVICE.Tokens.Create("owner-test", "bob",
		[]string{service.ScopeInstanceRW}, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPut, "http://lightstar/api/v1/instance/uuid-owner/owner",
		strings.NewReader(`{"owner":"alice"}`))
	req.Header.Set("Authorization", "Bearer "+plain)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("guest token changed owner: %d %s", w.Code, w.Body.String())
	}

	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest(http.MethodPut, "http://lightstar/api/v1/instance/uuid-owner/owner",
		"admin", password, `{"owner":"alice"}`))
	if w.Code != http.StatusOK {
		t.Fatalf("admin set owner status = %d: %s", w.Code, w.Body.String())
	}
	meta, ok := service.SERVICE.Meta.Get("owner-1")
	if !ok || meta.Owner != "alice" {
		t.Fatalf("owner = %+v, want alice", meta)
	}
	if meta.Labels["stage"] != "ci" {
		t.Fatalf("labels lost while setting owner: %+v", meta.Labels)
	}
}
