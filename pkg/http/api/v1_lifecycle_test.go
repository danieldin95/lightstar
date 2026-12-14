package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/danieldin95/lightstar/pkg/compute"
	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
)

// fakeInstanceAction records the libvirt action the handler would run.
func fakeInstanceAction(t *testing.T, fail error) *[]string {
	t.Helper()
	old := runInstanceAction
	t.Cleanup(func() { runInstanceAction = old })
	calls := make([]string, 0, 4)
	runInstanceAction = func(dom *compute.Domain, action string) error {
		calls = append(calls, dom.Name+":"+action)
		return fail
	}
	return &calls
}

func instanceRWToken(t *testing.T, scopes ...string) string {
	t.Helper()
	created, plain, err := service.SERVICE.Tokens.Create("lifecycle", "admin", scopes, time.Time{})
	if err != nil || created.Id == "" || plain == "" {
		t.Fatalf("create token: %v", err)
	}
	return plain
}

func TestNormalizeLifecycle(t *testing.T) {
	cases := map[string]string{
		"":             "ephemeral",
		"ephemeral":    "ephemeral",
		"Persistent":   "persistent",
		" persistent ": "persistent",
	}
	for value, want := range cases {
		got, err := schema.NormalizeLifecycle(value)
		if err != nil || got != want {
			t.Fatalf("NormalizeLifecycle(%q) = %q, %v; want %q", value, got, err, want)
		}
	}
	if _, err := schema.NormalizeLifecycle("resident"); err == nil {
		t.Fatal("an unknown lifecycle was accepted")
	}
}

func TestV1InstanceLifecycleInResponses(t *testing.T) {
	password := automationFixture(t)
	router := v1Router()
	fakeV1Lookup(t, map[string]*compute.Domain{
		"dev-1": {Name: "dev-1", UUID: "uuid-dev-1"},
		"ci-1":  {Name: "ci-1", UUID: "uuid-ci-1"},
	})
	if err := service.SERVICE.Meta.Set(service.InstanceMeta{
		Name: "dev-1", Owner: "admin", Lifecycle: "persistent",
	}); err != nil {
		t.Fatal(err)
	}
	if err := service.SERVICE.Meta.Set(service.InstanceMeta{
		Name: "ci-1", Owner: "admin",
	}); err != nil {
		t.Fatal(err)
	}

	// A persistent guest reports its lifecycle; a record without one reads as
	// the default ephemeral guest.
	w := httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("GET", "http://lightstar/api/v1/instance/by-name/dev-1", "admin", password, ""))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"lifecycle":"persistent"`) {
		t.Fatalf("persistent guest = %d %s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("GET", "http://lightstar/api/v1/instance/by-name/ci-1", "admin", password, ""))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"lifecycle":"ephemeral"`) {
		t.Fatalf("default guest = %d %s", w.Code, w.Body.String())
	}
}

func TestV1InstanceLifecycleValidation(t *testing.T) {
	password := automationFixture(t)
	router := v1Router()
	w := httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("POST", "http://lightstar/api/v1/instance", "admin", password,
		`{"name":"bad-1","lifecycle":"resident"}`))
	if w.Code != http.StatusUnprocessableEntity ||
		decodeError(t, w.Body.String()).Error.Code != "invalid_lifecycle" {
		t.Fatalf("invalid lifecycle = %d %s", w.Code, w.Body.String())
	}

	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("POST", "http://lightstar/api/v1/instance", "admin", password,
		`{"name":"bad-2","lifecycle":"persistent","template":""}`))
	// The lifecycle itself is valid, so the request moves past validation and
	// fails on the missing disk/image instead of the lifecycle.
	if strings.Contains(w.Body.String(), "invalid_lifecycle") {
		t.Fatalf("valid lifecycle was rejected: %s", w.Body.String())
	}
}

func TestV1InstanceAction(t *testing.T) {
	automationFixture(t)
	router := v1Router()
	fakeV1Lookup(t, map[string]*compute.Domain{
		"uuid-run": {Name: "run-1", UUID: "uuid-run"},
	})
	calls := fakeInstanceAction(t, nil)
	token := instanceRWToken(t, service.ScopeInstanceRW)

	cases := []struct {
		body   string
		mapped string
	}{
		{`{"action":"start"}`, "start"},
		{`{"action":"stop"}`, "shutdown"},
		{`{"action":"shutdown"}`, "shutdown"},
		{`{"action":"suspend"}`, "suspend"},
		{`{"action":"resume"}`, "resume"},
		{`{"action":"force-stop"}`, "destroy"},
		{`{"action":"reset"}`, "reset"},
	}
	for _, c := range cases {
		*calls = (*calls)[:0]
		req := bearerRequestPOST("http://lightstar/api/v1/instance/uuid-run/action", token, c.body)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("%s = %d %s", c.body, w.Code, w.Body.String())
		}
		if len(*calls) != 1 || (*calls)[0] != "run-1:"+c.mapped {
			t.Fatalf("%s ran %v, want run-1:%s", c.body, *calls, c.mapped)
		}
		var resp struct {
			Action    string `json:"action"`
			Name      string `json:"name"`
			Lifecycle string `json:"lifecycle"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		if resp.Action != c.mapped || resp.Name != "run-1" || resp.Lifecycle != "ephemeral" {
			t.Fatalf("%s response = %+v", c.body, resp)
		}
	}

	// A read-only token cannot drive power actions.
	readOnly := instanceRWToken(t, service.ScopeInstanceR)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, bearerRequestPOST("http://lightstar/api/v1/instance/uuid-run/action", readOnly, `{"action":"start"}`))
	if w.Code != http.StatusForbidden {
		t.Fatalf("read-only action = %d %s", w.Code, w.Body.String())
	}

	// Unknown actions and unknown guests are rejected before libvirt.
	*calls = (*calls)[:0]
	w = httptest.NewRecorder()
	router.ServeHTTP(w, bearerRequestPOST("http://lightstar/api/v1/instance/uuid-run/action", token, `{"action":"reboot"}`))
	if w.Code != http.StatusBadRequest || len(*calls) != 0 {
		t.Fatalf("unknown action = %d %s calls=%v", w.Code, w.Body.String(), *calls)
	}
	w = httptest.NewRecorder()
	router.ServeHTTP(w, bearerRequestPOST("http://lightstar/api/v1/instance/missing/action", token, `{"action":"start"}`))
	if w.Code != http.StatusNotFound || len(*calls) != 0 {
		t.Fatalf("missing guest = %d %s calls=%v", w.Code, w.Body.String(), *calls)
	}
}

func TestV1InstanceActionFailure(t *testing.T) {
	automationFixture(t)
	router := v1Router()
	fakeV1Lookup(t, map[string]*compute.Domain{
		"uuid-run": {Name: "run-1", UUID: "uuid-run"},
	})
	fakeInstanceAction(t, http.ErrHandlerTimeout)
	token := instanceRWToken(t, service.ScopeInstanceRW)

	w := httptest.NewRecorder()
	router.ServeHTTP(w, bearerRequestPOST("http://lightstar/api/v1/instance/uuid-run/action", token, `{"action":"start"}`))
	if w.Code != http.StatusInternalServerError ||
		decodeError(t, w.Body.String()).Error.Code != "action_failed" {
		t.Fatalf("action failure = %d %s", w.Code, w.Body.String())
	}
}

func TestV1InstanceGet(t *testing.T) {
	password := automationFixture(t)
	router := v1Router()
	fakeV1Lookup(t, map[string]*compute.Domain{
		"uuid-get": {Name: "get-1", UUID: "uuid-get"},
	})
	if err := service.SERVICE.Meta.Set(service.InstanceMeta{
		Name: "get-1", Owner: "admin", Labels: map[string]string{"ci": "1"}, Lifecycle: "persistent",
	}); err != nil {
		t.Fatal(err)
	}

	w := httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("GET", "http://lightstar/api/v1/instance/uuid-get", "admin", password, ""))
	if w.Code != http.StatusOK {
		t.Fatalf("get = %d %s", w.Code, w.Body.String())
	}
	var inst struct {
		Name      string            `json:"name"`
		Owner     string            `json:"owner"`
		Lifecycle string            `json:"lifecycle"`
		Labels    map[string]string `json:"labels"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &inst); err != nil {
		t.Fatal(err)
	}
	if inst.Name != "get-1" || inst.Owner != "admin" || inst.Lifecycle != "persistent" ||
		inst.Labels["ci"] != "1" {
		t.Fatalf("get body = %+v", inst)
	}

	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("GET", "http://lightstar/api/v1/instance/missing", "admin", password, ""))
	if w.Code != http.StatusNotFound {
		t.Fatalf("missing get = %d %s", w.Code, w.Body.String())
	}
}
