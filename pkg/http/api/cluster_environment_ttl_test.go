package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/danieldin95/lightstar/pkg/schema"
)

func waitClusterEnvironmentReady(t *testing.T, store interface {
	Get(string) (schema.ClusterEnvironmentRecord, bool)
}, name string) schema.ClusterEnvironmentRecord {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		record, ok := store.Get(name)
		if ok && record.State == "ready" {
			return record
		}
		if time.Now().After(deadline) {
			t.Fatalf("environment did not become ready: %+v", record)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestClusterEnvironmentTTL(t *testing.T) {
	password := v1Fixture(t)
	cluster := clusterApiFixture(t)
	store, nodeServer, _, deleted := clusterEnvironmentFixture(t)
	router := federationRouter()
	injectNode(t, cluster, schema.ClusterNode{
		Name: "node-a", URL: nodeServer.URL, Token: "tok",
		Status: schema.NodeStatus{State: schema.NodeStateReady},
	})
	call := func(method, target, body string) *httptest.ResponseRecorder {
		return serveAPI(router, basicRequest(method, "http://lightstar"+target, "admin", password, body))
	}

	body := `{"name":"env-ttl","node":"node-a","template":"ubuntu","project":{"url":"git@example.com:acme/app.git"},"ttl":"30m"}`
	if w := call("POST", "/api/v1/cluster/environments", body); w.Code != http.StatusAccepted {
		t.Fatalf("create = %d %s", w.Code, w.Body.String())
	}
	record := waitClusterEnvironmentReady(t, store, "env-ttl")
	expires, err := time.Parse(time.RFC3339, record.ExpiresAt)
	if err != nil || expires.Before(time.Now().Add(25*time.Minute)) {
		t.Fatalf("expiresAt = %q (%v)", record.ExpiresAt, err)
	}

	// The detail carries the manager-owned expiry.
	w := call("GET", "/api/v1/cluster/environments/env-ttl", "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"expiresAt"`) {
		t.Fatalf("detail = %d %s", w.Code, w.Body.String())
	}

	// Renewal replaces the record's expiry.
	w = call("POST", "/api/v1/cluster/environments/env-ttl/renew", `{"ttl":"3h"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("renew = %d %s", w.Code, w.Body.String())
	}
	renewed, _ := store.Get("env-ttl")
	expires, err = time.Parse(time.RFC3339, renewed.ExpiresAt)
	if err != nil || expires.Before(time.Now().Add(150*time.Minute)) {
		t.Fatalf("renewed expiresAt = %q (%v)", renewed.ExpiresAt, err)
	}
	if w = call("POST", "/api/v1/cluster/environments/env-ttl/renew", `{}`); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("empty renew = %d %s", w.Code, w.Body.String())
	}

	// A malformed ttl is rejected before the environment record is created.
	w = call("POST", "/api/v1/cluster/environments",
		`{"name":"env-bad","node":"node-a","template":"ubuntu","project":{"url":"git@example.com:acme/app.git"},"ttl":"soon"}`)
	if w.Code != http.StatusUnprocessableEntity ||
		decodeError(t, w.Body.String()).Error.Code != "invalid_ttl" {
		t.Fatalf("invalid ttl = %d %s", w.Code, w.Body.String())
	}

	// The sweep reclaims the expired environment: node member and record.
	before := atomic.LoadInt32(deleted)
	if err := store.Update("env-ttl", func(rec *schema.ClusterEnvironmentRecord) {
		rec.ExpiresAt = time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)
	}); err != nil {
		t.Fatal(err)
	}
	result := sweepExpiredClusterEnvironments(time.Now())
	if len(result.Reclaimed) != 1 || result.Reclaimed[0].Name != "env-ttl" || len(result.Failed) != 0 {
		t.Fatalf("sweep = %+v", result)
	}
	if got := atomic.LoadInt32(deleted); got != before+1 {
		t.Fatalf("node delete calls = %d, want %d", got, before+1)
	}
	if _, ok := store.Get("env-ttl"); ok {
		t.Fatal("expired record survived")
	}
}

func TestClusterEnvironmentTTLValidation(t *testing.T) {
	password := v1Fixture(t)
	cluster := clusterApiFixture(t)
	store, nodeServer, _, _ := clusterEnvironmentFixture(t)
	router := federationRouter()
	injectNode(t, cluster, schema.ClusterNode{
		Name: "node-a", URL: nodeServer.URL, Token: "tok",
		Status: schema.NodeStatus{State: schema.NodeStateReady},
	})
	// An empty ttl means "no expiry" and is valid; only malformed values are
	// rejected.
	cases := []struct {
		ttl  string
		code string
	}{
		{"soon", "invalid_ttl"},
		{"-1h", "invalid_ttl"},
	}
	for _, c := range cases {
		body := `{"name":"env-bad","node":"node-a","template":"ubuntu","project":{"url":"git@example.com:acme/app.git"},"ttl":"` + c.ttl + `"}`
		w := serveAPI(router, basicRequest("POST", "http://lightstar/api/v1/cluster/environments", "admin", password, body))
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("ttl %q = %d %s", c.ttl, w.Code, w.Body.String())
		}
		var decoded struct {
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		_ = json.Unmarshal(w.Body.Bytes(), &decoded)
		if decoded.Error.Code != c.code {
			t.Fatalf("ttl %q code = %q, want %q", c.ttl, decoded.Error.Code, c.code)
		}
	}
	if _, ok := store.Get("env-bad"); ok {
		t.Fatal("an invalid ttl still created a record")
	}
}
