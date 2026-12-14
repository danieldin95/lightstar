package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/danieldin95/lightstar/pkg/compute"
	"github.com/danieldin95/lightstar/pkg/service"
)

// fakeDeleteInstance replaces the libvirt removal so a reclaim test does not
// need disks or a hypervisor.
func fakeDeleteInstance(t *testing.T) *[]string {
	t.Helper()
	old := deleteInstance
	t.Cleanup(func() { deleteInstance = old })
	deleted := make([]string, 0, 4)
	deleteInstance = func(dom *compute.Domain) (int, error) {
		deleted = append(deleted, dom.Name)
		return 0, nil
	}
	return &deleted
}

// fakeListDomains makes the label batch see a fixed guest set.
func fakeListDomains(t *testing.T, domains ...compute.Domain) {
	t.Helper()
	old := listGuestDomains
	t.Cleanup(func() { listGuestDomains = old })
	listGuestDomains = func() ([]compute.Domain, error) {
		out := make([]compute.Domain, len(domains))
		copy(out, domains)
		return out, nil
	}
}

func TestV1InstanceTTLValidation(t *testing.T) {
	password := automationFixture(t)
	router := v1Router()
	cases := []struct {
		name   string
		body   string
		status int
		code   string
	}{
		{"bad duration", `{"name":"ttl-1","ttl":"soon"}`, http.StatusUnprocessableEntity, "invalid_ttl"},
		{"negative", `{"name":"ttl-2","ttl":"-1h"}`, http.StatusUnprocessableEntity, "invalid_ttl"},
		{"both", `{"name":"ttl-3","ttl":"1h","expiresAt":"2026-12-15T10:00:00Z"}`, http.StatusUnprocessableEntity, "invalid_ttl"},
		{"past", `{"name":"ttl-4","expiresAt":"2020-01-01T00:00:00Z"}`, http.StatusUnprocessableEntity, "invalid_ttl"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			router.ServeHTTP(w, basicRequest("POST", "http://lightstar/api/v1/instance", "admin", password, c.body))
			if w.Code != c.status || decodeError(t, w.Body.String()).Error.Code != c.code {
				t.Fatalf("%s = %d %s", c.name, w.Code, w.Body.String())
			}
		})
	}
	// A valid ttl passes validation and fails later on the missing disk instead.
	w := httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("POST", "http://lightstar/api/v1/instance", "admin", password,
		`{"name":"ttl-ok","ttl":"30m"}`))
	if strings.Contains(w.Body.String(), "invalid_ttl") {
		t.Fatalf("valid ttl was rejected: %s", w.Body.String())
	}
}

func TestV1InstanceRenew(t *testing.T) {
	automationFixture(t)
	router := v1Router()
	fakeV1Lookup(t, map[string]*compute.Domain{
		"uuid-ttl": {Name: "ttl-1", UUID: "uuid-ttl"},
	})
	if err := service.SERVICE.Meta.Set(service.InstanceMeta{
		Name: "ttl-1", Owner: "admin", ExpiresAt: time.Now().Add(time.Minute).UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatal(err)
	}
	token := instanceRWToken(t, service.ScopeInstanceRW)

	w := httptest.NewRecorder()
	router.ServeHTTP(w, bearerRequestPOST("http://lightstar/api/v1/instance/uuid-ttl/renew", token, `{"ttl":"2h"}`))
	if w.Code != http.StatusOK {
		t.Fatalf("renew = %d %s", w.Code, w.Body.String())
	}
	var resp struct {
		Name      string `json:"name"`
		ExpiresAt string `json:"expiresAt"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	expires, err := time.Parse(time.RFC3339, resp.ExpiresAt)
	if err != nil || resp.Name != "ttl-1" || expires.Before(time.Now().Add(90*time.Minute)) {
		t.Fatalf("renew response = %+v (%v)", resp, err)
	}
	meta, ok := service.SERVICE.Meta.Get("ttl-1")
	if !ok || meta.ExpiresAt != resp.ExpiresAt {
		t.Fatalf("renew did not persist: %+v", meta)
	}

	// Without a ttl the request is rejected, and a read-only token cannot renew.
	w = httptest.NewRecorder()
	router.ServeHTTP(w, bearerRequestPOST("http://lightstar/api/v1/instance/uuid-ttl/renew", token, `{}`))
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("empty renew = %d %s", w.Code, w.Body.String())
	}
	readOnly := instanceRWToken(t, service.ScopeInstanceR)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, bearerRequestPOST("http://lightstar/api/v1/instance/uuid-ttl/renew", readOnly, `{"ttl":"1h"}`))
	if w.Code != http.StatusForbidden {
		t.Fatalf("read-only renew = %d %s", w.Code, w.Body.String())
	}
}

func TestV1InstanceGCReclaimsExpired(t *testing.T) {
	automationFixture(t)
	router := v1Router()
	fakeV1Lookup(t, map[string]*compute.Domain{
		"old-1": {Name: "old-1", UUID: "uuid-old"},
		"new-1": {Name: "new-1", UUID: "uuid-new"},
	})
	deleted := fakeDeleteInstance(t)
	for _, meta := range []service.InstanceMeta{
		{Name: "old-1", Owner: "admin", ExpiresAt: time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)},
		{Name: "new-1", Owner: "admin", ExpiresAt: time.Now().Add(time.Hour).UTC().Format(time.RFC3339)},
		{Name: "keep-1", Owner: "admin"},
	} {
		if err := service.SERVICE.Meta.Set(meta); err != nil {
			t.Fatal(err)
		}
	}
	token := instanceRWToken(t, service.ScopeInstanceRW)

	// The dry run reports the due guest and leaves everything in place.
	w := httptest.NewRecorder()
	router.ServeHTTP(w, bearerRequestPOST("http://lightstar/api/v1/instance/gc", token, ""))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"dryRun":true`) ||
		!strings.Contains(w.Body.String(), "old-1") || strings.Contains(w.Body.String(), "new-1") {
		t.Fatalf("gc dry run = %d %s", w.Code, w.Body.String())
	}
	if len(*deleted) != 0 {
		t.Fatalf("dry run deleted %v", *deleted)
	}
	if _, ok := service.SERVICE.Meta.Get("old-1"); !ok {
		t.Fatal("dry run dropped the metadata")
	}

	// confirm=true reclaims the expired guest and keeps the others.
	w = httptest.NewRecorder()
	router.ServeHTTP(w, bearerRequestPOST("http://lightstar/api/v1/instance/gc?confirm=true", token, ""))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"reclaimed":["old-1"]`) {
		t.Fatalf("gc confirm = %d %s", w.Code, w.Body.String())
	}
	if len(*deleted) != 1 || (*deleted)[0] != "old-1" {
		t.Fatalf("deleted = %v", *deleted)
	}
	if _, ok := service.SERVICE.Meta.Get("old-1"); ok {
		t.Fatal("expired metadata survived")
	}
	if _, ok := service.SERVICE.Meta.Get("new-1"); !ok {
		t.Fatal("a live guest was reclaimed")
	}
}

func TestV1InstanceDelete(t *testing.T) {
	automationFixture(t)
	router := v1Router()
	// The handler resolves the guest twice: by the request id, then by name
	// when it reclaims it. Removing the entries afterwards models libvirt
	// forgetting the guest.
	domains := map[string]*compute.Domain{
		"uuid-del": {Name: "del-1", UUID: "uuid-del"},
		"del-1":    {Name: "del-1", UUID: "uuid-del"},
	}
	fakeV1Lookup(t, domains)
	deleted := fakeDeleteInstance(t)
	if err := service.SERVICE.Meta.Set(service.InstanceMeta{
		Name: "del-1", Owner: "admin", Labels: map[string]string{"run": "1"},
	}); err != nil {
		t.Fatal(err)
	}
	token := instanceRWToken(t, service.ScopeInstanceRW)

	w := httptest.NewRecorder()
	router.ServeHTTP(w, bearerRequest("DELETE", "http://lightstar/api/v1/instance/uuid-del", token))
	if w.Code != http.StatusOK {
		t.Fatalf("delete = %d %s", w.Code, w.Body.String())
	}
	if len(*deleted) != 1 || (*deleted)[0] != "del-1" {
		t.Fatalf("deleted = %v", *deleted)
	}
	if _, ok := service.SERVICE.Meta.Get("del-1"); ok {
		t.Fatal("metadata survived the delete")
	}
	delete(domains, "uuid-del")
	delete(domains, "del-1")

	w = httptest.NewRecorder()
	router.ServeHTTP(w, bearerRequest("DELETE", "http://lightstar/api/v1/instance/uuid-del", token))
	if w.Code != http.StatusNotFound {
		t.Fatalf("second delete = %d %s", w.Code, w.Body.String())
	}
}

func TestV1InstanceReclaimByLabel(t *testing.T) {
	automationFixture(t)
	router := v1Router()
	fakeV1Lookup(t, map[string]*compute.Domain{
		"ci-1":  {Name: "ci-1", UUID: "uuid-ci-1"},
		"ci-2":  {Name: "ci-2", UUID: "uuid-ci-2"},
		"dev-1": {Name: "dev-1", UUID: "uuid-dev-1"},
	})
	fakeListDomains(t,
		compute.Domain{Name: "ci-1", UUID: "uuid-ci-1"},
		compute.Domain{Name: "ci-2", UUID: "uuid-ci-2"},
		compute.Domain{Name: "dev-1", UUID: "uuid-dev-1"},
	)
	deleted := fakeDeleteInstance(t)
	for _, meta := range []service.InstanceMeta{
		{Name: "ci-1", Owner: "admin", Labels: map[string]string{"run": "42"}},
		{Name: "ci-2", Owner: "admin", Labels: map[string]string{"run": "42"}},
		{Name: "dev-1", Owner: "admin", Labels: map[string]string{"run": "other"}},
	} {
		if err := service.SERVICE.Meta.Set(meta); err != nil {
			t.Fatal(err)
		}
	}
	token := instanceRWToken(t, service.ScopeInstanceRW)

	// The dry run lists the matching guests only.
	w := httptest.NewRecorder()
	router.ServeHTTP(w, bearerRequest("DELETE", "http://lightstar/api/v1/instance?label=run=42", token))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"dryRun":true`) {
		t.Fatalf("batch dry run = %d %s", w.Code, w.Body.String())
	}
	var dry struct {
		Matched []struct {
			Name string `json:"name"`
		} `json:"matched"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &dry); err != nil {
		t.Fatal(err)
	}
	if len(dry.Matched) != 2 || dry.Matched[0].Name != "ci-1" || dry.Matched[1].Name != "ci-2" {
		t.Fatalf("dry run matched = %+v", dry.Matched)
	}
	if len(*deleted) != 0 {
		t.Fatalf("dry run deleted %v", *deleted)
	}

	// confirm=true deletes exactly the matched guests.
	w = httptest.NewRecorder()
	router.ServeHTTP(w, bearerRequest("DELETE", "http://lightstar/api/v1/instance?label=run=42&confirm=true", token))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"deleted":["ci-1","ci-2"]`) {
		t.Fatalf("batch confirm = %d %s", w.Code, w.Body.String())
	}
	if len(*deleted) != 2 {
		t.Fatalf("deleted = %v", *deleted)
	}
	if _, ok := service.SERVICE.Meta.Get("ci-1"); ok {
		t.Fatal("ci-1 metadata survived")
	}
	if _, ok := service.SERVICE.Meta.Get("dev-1"); !ok {
		t.Fatal("dev-1 was reclaimed")
	}

	// A batch reclaim needs a label filter unless all=true is explicit.
	w = httptest.NewRecorder()
	router.ServeHTTP(w, bearerRequest("DELETE", "http://lightstar/api/v1/instance?confirm=true", token))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("unfiltered batch = %d %s", w.Code, w.Body.String())
	}
}

func TestRollbackBatchGuests(t *testing.T) {
	automationFixture(t)
	fakeV1Lookup(t, map[string]*compute.Domain{
		"ci-1": {Name: "ci-1", UUID: "uuid-ci-1"},
		"ci-2": {Name: "ci-2", UUID: "uuid-ci-2"},
	})
	deleted := fakeDeleteInstance(t)
	for _, name := range []string{"ci-1", "ci-2"} {
		if err := service.SERVICE.Meta.Set(service.InstanceMeta{Name: name, Owner: "admin"}); err != nil {
			t.Fatal(err)
		}
	}
	// A missing guest is skipped, so a partially cleaned batch still rolls back
	// the rest instead of failing the whole compensation.
	rolledBack, err := rollbackBatchGuests([]string{"ci-1", "gone", "ci-2"})
	if err != nil || rolledBack != 2 {
		t.Fatalf("rollback = %d, %v", rolledBack, err)
	}
	if len(*deleted) != 2 || (*deleted)[0] != "ci-1" || (*deleted)[1] != "ci-2" {
		t.Fatalf("deleted = %v", *deleted)
	}
	for _, name := range []string{"ci-1", "ci-2"} {
		if _, ok := service.SERVICE.Meta.Get(name); ok {
			t.Fatalf("%s metadata survived the rollback", name)
		}
	}
}

func TestBatchRollbackPolicy(t *testing.T) {
	cases := []struct {
		req  batchRequest
		want bool
	}{
		{batchRequest{}, true},
		{batchRequest{PartialOk: true}, false},
		{batchRequest{Keep: true}, false},
		{batchRequest{PartialOk: true, Keep: true}, false},
	}
	for _, c := range cases {
		if got := batchShouldRollback(c.req); got != c.want {
			t.Fatalf("%+v = %v, want %v", c.req, got, c.want)
		}
	}
}
