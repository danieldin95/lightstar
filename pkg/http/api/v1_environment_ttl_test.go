package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/danieldin95/lightstar/pkg/compute"
	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
)

// environmentTTLFixture registers one image and template so the create plan
// resolves a source, and stubs the network preflight and the guest creation so
// an environment can be created without libvirt.
func environmentTTLFixture(t *testing.T) {
	t.Helper()
	if err := service.SERVICE.Images.Add(schema.Image{
		Name: "base", Datastore: "datastore@01", File: "base.qcow2", Format: "qcow2",
		OsFamily: "linux", DefaultUser: "root",
	}); err != nil {
		t.Fatal(err)
	}
	if err := service.SERVICE.Templates.Add(schema.Template{
		Name: "base-tpl", Image: "base", Version: "v1", DefaultCpu: 2, DefaultMem: 1024,
		DefaultUser: "root", OsFamily: "linux",
		Interfaces: []schema.Interface{{Source: "virbr0", Model: "virtio"}},
	}); err != nil {
		t.Fatal(err)
	}
	oldPreflight := preflightProject
	t.Cleanup(func() { preflightProject = oldPreflight })
	preflightProject = func(url, ref, privateKey string) (string, error) {
		return "example.com ssh-ed25519 AAAA", nil
	}
	oldCreate := createEnvironmentGuest
	t.Cleanup(func() { createEnvironmentGuest = oldCreate })
	createEnvironmentGuest = func(conf *schema.Instance) (*compute.Domain, compute.DomainXML, int, error) {
		return &compute.Domain{Name: conf.Name, UUID: "uuid-" + conf.Name}, compute.DomainXML{}, 0, nil
	}
}

func TestEnvironmentCreateTTL(t *testing.T) {
	password := automationFixture(t)
	environmentTTLFixture(t)
	router := v1Router()

	body := `{"name":"env-ttl","template":"base-tpl","project":{"url":"ssh://git@example.com/acme/repo.git"},"ttl":"45m"}`
	w := httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("POST", "http://lightstar/api/v1/environment", "admin", password, body))
	if w.Code != http.StatusCreated {
		t.Fatalf("create = %d %s", w.Code, w.Body.String())
	}
	environment, ok := service.SERVICE.Environments.Get("env-ttl")
	if !ok || environment.ExpiresAt == "" {
		t.Fatalf("environment = %+v (ok=%v)", environment, ok)
	}
	expires, err := time.Parse(time.RFC3339, environment.ExpiresAt)
	if err != nil || expires.Before(time.Now().Add(40*time.Minute)) {
		t.Fatalf("expiresAt = %q (%v)", environment.ExpiresAt, err)
	}

	// An invalid ttl is rejected before any guest is created.
	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("POST", "http://lightstar/api/v1/environment", "admin", password,
		`{"name":"env-bad","template":"base-tpl","project":{"url":"ssh://git@example.com/acme/repo.git"},"ttl":"later"}`))
	if w.Code != http.StatusUnprocessableEntity ||
		decodeError(t, w.Body.String()).Error.Code != "invalid_ttl" {
		t.Fatalf("invalid ttl = %d %s", w.Code, w.Body.String())
	}
}

func TestEnvironmentRenewAndGC(t *testing.T) {
	password := automationFixture(t)
	router := v1Router()
	fakeV1Lookup(t, map[string]*compute.Domain{
		"env-1": {Name: "env-1", UUID: "uuid-env-1"},
	})
	deleted := fakeDeleteInstance(t)
	if err := service.SERVICE.Environments.Add(schema.Environment{
		Name: "env-1", Owner: "admin", InstanceName: "env-1", Instance: "uuid-env-1",
		ExpiresAt: time.Now().Add(time.Minute).UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatal(err)
	}

	// Renewal replaces the record with a later expiry.
	w := httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("POST", "http://lightstar/api/v1/environment/env-1/renew",
		"admin", password, `{"ttl":"3h"}`))
	if w.Code != http.StatusOK {
		t.Fatalf("renew = %d %s", w.Code, w.Body.String())
	}
	renewed, ok := service.SERVICE.Environments.Get("env-1")
	if !ok {
		t.Fatal("renew dropped the environment")
	}
	expires, err := time.Parse(time.RFC3339, renewed.ExpiresAt)
	if err != nil || expires.Before(time.Now().Add(150*time.Minute)) {
		t.Fatalf("renewed expiresAt = %q (%v)", renewed.ExpiresAt, err)
	}

	// The dry run reports the expired environment and keeps it.
	if err := service.SERVICE.Environments.Set(schema.Environment{
		Name: "env-1", Owner: "admin", InstanceName: "env-1", Instance: "uuid-env-1",
		ExpiresAt: time.Now().Add(-time.Minute).UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatal(err)
	}
	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("POST", "http://lightstar/api/v1/environment/gc",
		"admin", password, ""))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"dryRun":true`) ||
		!strings.Contains(w.Body.String(), "env-1") {
		t.Fatalf("env gc dry run = %d %s", w.Code, w.Body.String())
	}
	if len(*deleted) != 0 {
		t.Fatalf("dry run deleted %v", *deleted)
	}

	// confirm=true reclaims the environment, its guest and the record.
	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("POST", "http://lightstar/api/v1/environment/gc?confirm=true",
		"admin", password, ""))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"reclaimed":["env-1"]`) {
		t.Fatalf("env gc confirm = %d %s", w.Code, w.Body.String())
	}
	if len(*deleted) != 1 || (*deleted)[0] != "env-1" {
		t.Fatalf("deleted = %v", *deleted)
	}
	if _, ok := service.SERVICE.Environments.Get("env-1"); ok {
		t.Fatal("expired environment survived")
	}
}
