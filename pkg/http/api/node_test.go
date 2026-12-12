package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
)

// bearerRequest builds a request authenticated with a plaintext API token.
func bearerRequest(method, target, token string) *http.Request {
	req := httptest.NewRequest(method, target, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	return req
}

func TestNodeScopeAllowed(t *testing.T) {
	password := v1Fixture(t)
	clusterApiFixture(t)
	router := federationRouter()

	identityToken := createToken(t, v1Router(), password, `{"name":"node-identity","scopes":["node:identity:r"]}`)
	factsToken := createToken(t, v1Router(), password, `{"name":"node-facts","scopes":["node:facts:r"]}`)
	allToken := createToken(t, v1Router(), password, `{"name":"node-all","scopes":["node:identity:r","node:facts:r","node:instances:r"]}`)
	adminToken := createToken(t, v1Router(), password, `{"name":"node-admin","scopes":["admin"]}`)
	unrelated := createToken(t, v1Router(), password, `{"name":"unrelated","scopes":["instance:r"]}`)

	endpoints := []struct {
		path  string
		scope string
	}{
		{"/api/v1/node/identity", service.ScopeNodeIdentityR},
		{"/api/v1/node/facts", service.ScopeNodeFactsR},
		{"/api/v1/node/instances", service.ScopeNodeInstancesR},
	}

	// Anonymous callers are rejected before the scope check.
	for _, endpoint := range endpoints {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest("GET", "http://lightstar"+endpoint.path, nil))
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("%s anonymous = %d %s", endpoint.path, w.Code, w.Body.String())
		}
		if got := decodeError(t, w.Body.String()).Error.Code; got != "unauthorized" {
			t.Fatalf("%s anonymous code = %q", endpoint.path, got)
		}
	}

	// An administrator session may read every node endpoint.
	for _, endpoint := range endpoints {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, basicRequest("GET", "http://lightstar"+endpoint.path, "admin", password, ""))
		if w.Code != http.StatusOK {
			t.Fatalf("%s admin = %d %s", endpoint.path, w.Code, w.Body.String())
		}
	}

	// A guest session is never allowed on the federation surface.
	for _, endpoint := range endpoints {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, basicRequest("GET", "http://lightstar"+endpoint.path, "bob", "bob-secret", ""))
		if w.Code != http.StatusForbidden {
			t.Fatalf("%s guest = %d %s", endpoint.path, w.Code, w.Body.String())
		}
		if got := decodeError(t, w.Body.String()).Error.Code; got != "forbidden" {
			t.Fatalf("%s guest code = %q", endpoint.path, got)
		}
	}

	// Tokens are scope limited per endpoint; a token never falls back to the
	// role of its owner.
	cases := []struct {
		name      string
		token     string
		wantCodes []int
	}{
		{"identity only", identityToken.Token, []int{200, 403, 403}},
		{"facts only", factsToken.Token, []int{403, 200, 403}},
		{"all node scopes", allToken.Token, []int{200, 200, 200}},
		{"admin scope", adminToken.Token, []int{200, 200, 200}},
		{"unrelated scope", unrelated.Token, []int{403, 403, 403}},
	}
	for _, c := range cases {
		for index, endpoint := range endpoints {
			w := httptest.NewRecorder()
			router.ServeHTTP(w, bearerRequest("GET", "http://lightstar"+endpoint.path, c.token))
			if w.Code != c.wantCodes[index] {
				t.Fatalf("%s %s = %d, want %d: %s", c.name, endpoint.path, w.Code, c.wantCodes[index], w.Body.String())
			}
			if w.Code == http.StatusForbidden {
				envelope := decodeError(t, w.Body.String())
				if envelope.Error.Code != "forbidden" || !strings.Contains(envelope.Error.Message, endpoint.scope) {
					t.Fatalf("%s %s error = %+v", c.name, endpoint.path, envelope.Error)
				}
			}
			if w.Code != http.StatusOK && strings.Contains(w.Body.String(), c.token) {
				t.Fatalf("%s %s leaked the token", c.name, endpoint.path)
			}
		}
	}
}

func TestNodeIdentityStructure(t *testing.T) {
	password := v1Fixture(t)
	cluster := clusterApiFixture(t)
	router := federationRouter()

	w := httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("GET", "http://lightstar/api/v1/node/identity", "admin", password, ""))
	if w.Code != http.StatusOK {
		t.Fatalf("identity = %d %s", w.Code, w.Body.String())
	}
	if contentType := w.Header().Get("Content-Type"); contentType != "application/json" {
		t.Fatalf("content type = %q", contentType)
	}
	var identity schema.NodeIdentity
	if err := json.Unmarshal(w.Body.Bytes(), &identity); err != nil {
		t.Fatalf("decode identity: %v", err)
	}
	if identity.Node != schema.LocalNodeName {
		t.Fatalf("identity node = %q", identity.Node)
	}
	if identity.NodeID == "" || !strings.HasPrefix(identity.NodeID, "nid-") {
		t.Fatalf("identity node id = %q", identity.NodeID)
	}
	if identity.NodeID != cluster.NodeID() {
		t.Fatalf("identity node id %q does not match the registry %q", identity.NodeID, cluster.NodeID())
	}
	if identity.Schema != "lightstar.node-identity/1" {
		t.Fatalf("identity schema = %q", identity.Schema)
	}
	if len(identity.Capabilities) == 0 {
		t.Fatal("identity advertises no capabilities")
	}
	if _, err := time.Parse(time.RFC3339, identity.StartedAt); err != nil {
		t.Fatalf("identity startedAt %q: %v", identity.StartedAt, err)
	}
}

func TestNodeFactsWithoutLibvirt(t *testing.T) {
	password := v1Fixture(t)
	clusterApiFixture(t)
	router := federationRouter()

	// This host has no libvirt/virsh. Facts must still answer with a complete
	// structure instead of panicking or returning an error.
	w := httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("GET", "http://lightstar/api/v1/node/facts", "admin", password, ""))
	if w.Code != http.StatusOK {
		t.Fatalf("facts = %d %s", w.Code, w.Body.String())
	}
	var facts schema.NodeFacts
	if err := json.Unmarshal(w.Body.Bytes(), &facts); err != nil {
		t.Fatalf("decode facts: %v", err)
	}
	if facts.Node != schema.LocalNodeName || facts.Schema != "lightstar.node-facts/1" {
		t.Fatalf("facts node/schema = %q / %q", facts.Node, facts.Schema)
	}
	if facts.Status.State != schema.NodeStateReady {
		t.Fatalf("facts status = %q", facts.Status.State)
	}
	if len(facts.Capabilities) == 0 {
		t.Fatal("facts advertise no capabilities")
	}
	if _, err := time.Parse(time.RFC3339, facts.CollectedAt); err != nil {
		t.Fatalf("facts collectedAt %q: %v", facts.CollectedAt, err)
	}
	if facts.CPU.Sockets != 1 {
		t.Fatalf("facts cpu sockets = %d", facts.CPU.Sockets)
	}
	if facts.Version.Version != schema.NewVersion().Version {
		t.Fatalf("facts version = %+v", facts.Version)
	}

	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("GET", "http://lightstar/api/v1/node/instances", "admin", password, ""))
	if w.Code != http.StatusOK {
		t.Fatalf("instances = %d %s", w.Code, w.Body.String())
	}
	var instances schema.ListInstance
	if err := json.Unmarshal(w.Body.Bytes(), &instances); err != nil {
		t.Fatalf("decode instances: %v", err)
	}
	if instances.Metadata.Size != len(instances.Items) || instances.Metadata.Total != len(instances.Items) {
		t.Fatalf("instances metadata = %+v, items = %d", instances.Metadata, len(instances.Items))
	}
}
