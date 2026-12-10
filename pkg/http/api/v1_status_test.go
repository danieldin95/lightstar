package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/danieldin95/lightstar/pkg/compute"
	"github.com/danieldin95/lightstar/pkg/service"
)

func TestV1StatusEndpoint(t *testing.T) {
	password := automationFixture(t)
	router := v1Router()
	resetReady()
	fakeV1Lookup(t, map[string]*compute.Domain{
		"uuid-1": {Name: "ci-1", UUID: "uuid-1"},
	})
	if err := service.SERVICE.Meta.Set(service.InstanceMeta{
		Name: "ci-1", Owner: "admin",
		Labels: map[string]string{EnvironmentLabel: "app", "lt-run": "1"},
	}); err != nil {
		t.Fatal(err)
	}

	w := httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("GET", "http://lightstar/api/v1/instance/uuid-1/status", "admin", password, ""))
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	var status struct {
		State       string            `json:"state"`
		Ready       bool              `json:"ready"`
		GuestAgent  string            `json:"guestAgent"`
		Environment string            `json:"environment"`
		Labels      map[string]string `json:"labels"`
		AgeSeconds  int64             `json:"ageSeconds"`
		SSH         struct {
			Port int `json:"port"`
		} `json:"ssh"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	if status.Ready {
		t.Fatal("guest without agent reported ready")
	}
	if status.GuestAgent == "" || status.SSH.Port != 22 {
		t.Fatalf("status = %+v", status)
	}
	if status.Environment != "app" || status.Labels["lt-run"] != "1" {
		t.Fatalf("status labels = %+v", status)
	}

	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("GET", "http://lightstar/api/v1/instance/missing/status", "admin", password, ""))
	if w.Code != http.StatusNotFound {
		t.Fatalf("missing guest status = %d", w.Code)
	}

	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("GET", "http://lightstar/api/v1/instance/uuid-1/status", "bob", "bob-secret", ""))
	if w.Code != http.StatusForbidden {
		t.Fatalf("foreign guest status = %d", w.Code)
	}
}

func TestV1CloudInitKeyValidation(t *testing.T) {
	password := automationFixture(t)
	router := v1Router()
	w := httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("POST", "http://lightstar/api/v1/instance", "admin", password,
		`{"name":"ci-2","cloudInit":{"sshKeys":["not-a-key"]}}`))
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("invalid ssh key status = %d: %s", w.Code, w.Body.String())
	}
}

func TestValidSSHPublicKey(t *testing.T) {
	valid := []string{
		"ssh-ed25519 AAAA user@example",
		"ssh-rsa AAAA user@example",
		"ecdsa-sha2-nistp256 AAAA user@example",
		"sk-ssh-ed25519@openssh.com AAAA user@example",
	}
	for _, key := range valid {
		if !validSSHPublicKey(key) {
			t.Fatalf("%q rejected", key)
		}
	}
	invalid := []string{"", "not-a-key", "ssh-ed25519", "AAAAB3NzaC1yc2E"}
	for _, key := range invalid {
		if validSSHPublicKey(key) {
			t.Fatalf("%q accepted", key)
		}
	}
}
