package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/task"
)

func guestEnvironmentReady(t *testing.T, name string) schema.ClusterEnvironmentRecord {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		record, ok := clusterEnvironmentStore().Get(name)
		if ok && record.State == "ready" {
			return record
		}
		if time.Now().After(deadline) {
			t.Fatalf("environment %s did not become ready: %+v", name, record)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestManagerGuestPasswordEnvironmentSelfService(t *testing.T) {
	password := v1Fixture(t)
	cluster := clusterApiFixture(t)
	clusterOwnersFixture(t)
	store, nodeServer, _, _ := clusterEnvironmentFixture(t)
	router := federationRouter()
	injectNode(t, cluster, schema.ClusterNode{
		Name: "node-a", URL: nodeServer.URL, Token: "tok",
		Status: schema.NodeStatus{State: schema.NodeStateReady},
	})
	call := func(user, pass, method, target, body string) *httptest.ResponseRecorder {
		t.Helper()
		return serveAPI(router, basicRequest(method, "http://lightstar"+target, user, pass, body))
	}
	const project = `"project":{"url":"git@example.com:acme/app.git"}`
	if w := call("admin", password, "POST", "/api/v1/cluster/environments",
		`{"name":"admin-env","node":"node-a","template":"ubuntu",`+project+`}`); w.Code != http.StatusAccepted {
		t.Fatalf("admin env create = %d %s", w.Code, w.Body.String())
	}
	guestEnvironmentReady(t, "admin-env")
	// The node fixture has no catalog; make its ubuntu template public so the
	// guest's create validates the same visibility rule as a real catalog.
	setClusterResourceOwnerVisibility(clusterResourceTemplate, "node-a", "ubuntu", "ubuntu", "admin", true, "admin")

	// A guest password session creates its own environment.
	if w := call("bob", "bob-secret", "POST", "/api/v1/cluster/environments",
		`{"name":"guest-env","node":"node-a","template":"ubuntu",`+project+`}`); w.Code != http.StatusAccepted {
		t.Fatalf("guest env create = %d %s", w.Code, w.Body.String())
	}
	record := guestEnvironmentReady(t, "guest-env")
	if record.Owner != "bob" {
		t.Fatalf("guest env owner = %q, want bob", record.Owner)
	}

	// It can clone and delete its own environment, but never the admin's.
	if w := call("bob", "bob-secret", "POST", "/api/v1/cluster/environments/guest-env/clone",
		`{"name":"guest-env-copy"}`); w.Code != http.StatusAccepted {
		t.Fatalf("guest env clone = %d %s", w.Code, w.Body.String())
	}
	guestEnvironmentReady(t, "guest-env-copy")
	for _, target := range []string{
		"/api/v1/cluster/environments",
		"/api/v1/cluster/environments/admin-env",
		"/api/v1/cluster/environments/admin-env/log",
	} {
		w := call("bob", "bob-secret", "GET", target, "")
		if target == "/api/v1/cluster/environments" {
			if w.Code != http.StatusOK {
				t.Fatalf("guest env list = %d", w.Code)
			}
			continue
		}
		if w.Code != http.StatusNotFound {
			t.Fatalf("guest reads admin env %s = %d, want 404", target, w.Code)
		}
	}
	if w := call("bob", "bob-secret", "DELETE", "/api/v1/cluster/environments/admin-env", ""); w.Code != http.StatusNotFound {
		t.Fatalf("guest deletes admin env = %d %s", w.Code, w.Body.String())
	}
	if w := call("bob", "bob-secret", "POST", "/api/v1/cluster/environments/admin-env/clone",
		`{"name":"stolen"}`); w.Code != http.StatusNotFound {
		t.Fatalf("guest clones admin env = %d %s", w.Code, w.Body.String())
	}
	if w := call("bob", "bob-secret", "DELETE", "/api/v1/cluster/environments/guest-env-copy", ""); w.Code != http.StatusOK {
		t.Fatalf("guest deletes own env = %d %s", w.Code, w.Body.String())
	}
	if _, found := store.Get("guest-env-copy"); found {
		t.Fatal("guest env copy still present after delete")
	}
}

func TestManagerGuestPasswordCatalogSelfService(t *testing.T) {
	password := v1Fixture(t)
	cluster := clusterApiFixture(t)
	clusterOwnersFixture(t)
	node, _ := fakeFederationNode(t, map[string]http.HandlerFunc{
		"POST /api/v1/environment/preflight":      jsonReply(map[string]bool{"ok": true}),
		"POST /api/v1/template":                   jsonReply(map[string]string{"name": "guest-tpl"}),
		"DELETE /api/v1/template/guest-tpl":       statusReply(http.StatusOK, ""),
		"POST /api/v1/image":                      jsonReply(map[string]string{"name": "guest-img-new"}),
		"DELETE /api/v1/image/guest-img-new":      statusReply(http.StatusOK, ""),
		"POST /api/v1/secret":                     jsonReply(map[string]string{"name": "guest-key"}),
		"DELETE /api/v1/secret/guest-key":         statusReply(http.StatusOK, ""),
		"GET /api/v1/secret/guest-key/public-key": statusReply(http.StatusOK, "ssh-ed25519 AAAA"),
		"GET /api/v1/secret/admin-key/public-key": statusReply(http.StatusOK, "ssh-ed25519 ADMIN"),
		"GET /api/v1/node/images/guest-img/data":  statusReply(http.StatusOK, "image-bytes"),
		"GET /api/v1/node/images/admin-img/data":  statusReply(http.StatusOK, "admin-bytes"),
	})
	injectNode(t, cluster, schema.ClusterNode{
		Name: "node-a", URL: node.URL, Token: "node-secret",
		Status: schema.NodeStatus{State: schema.NodeStateReady},
	})
	router := federationRouter()
	Token{Manager: true}.Router(router)
	call := func(user, method, target, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := basicRequest(method, "http://lightstar"+target, user, "bob-secret", body)
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		return serveAPI(router, req)
	}
	const proxy = "/api/v1/nodes/node-a/proxy"

	// The create wizard's Test access preflight is allowed for a guest session.
	if w := call("bob", "POST", proxy+"/api/v1/environment/preflight",
		`{"url":"ssh://example.com/app"}`); w.Code != http.StatusOK {
		t.Fatalf("guest preflight = %d %s", w.Code, w.Body.String())
	}
	// Non-catalog proxy resources remain denied before the node lookup.
	if w := call("bob", "GET", proxy+"/api/v1/node/identity", ""); w.Code != http.StatusForbidden {
		t.Fatalf("guest node identity proxy = %d %s", w.Code, w.Body.String())
	}
	if w := call("bob", "POST", proxy+"/api/v1/node/instances", `{"name":"x"}`); w.Code != http.StatusForbidden {
		t.Fatalf("guest instance proxy = %d %s", w.Code, w.Body.String())
	}

	// Placement metadata is visible read-only to the guest password session,
	// even though the injected node is admin-owned/private. This is what lets
	// the wizard and catalog pickers select a target node.
	guestNodes := call("bob", "GET", "/api/v1/nodes", "")
	if guestNodes.Code != http.StatusOK || !strings.Contains(guestNodes.Body.String(), `"name":"node-a"`) {
		t.Fatalf("guest node placement list = %d %s", guestNodes.Code, guestNodes.Body.String())
	}

	// A guest creates a template owned by itself; assigning another owner is
	// rejected by the same owner guard as owner-admin tokens.
	if w := call("bob", "POST", proxy+"/api/v1/template",
		`{"name":"guest-tpl","image":"ubuntu","owner":"admin"}`); w.Code != http.StatusForbidden {
		t.Fatalf("guest template other owner = %d %s", w.Code, w.Body.String())
	}
	if w := call("bob", "POST", proxy+"/api/v1/template",
		`{"name":"guest-tpl","image":"ubuntu"}`); w.Code != http.StatusOK {
		t.Fatalf("guest template create = %d %s", w.Code, w.Body.String())
	}
	if owner := clusterResourceOwner(clusterResourceTemplate, "node-a", "guest-tpl", ""); owner != "bob" {
		t.Fatalf("guest template owner = %q, want bob", owner)
	}

	// Deleting an admin-owned template is not visible to the guest.
	setClusterResourceOwner(clusterResourceTemplate, "node-a", "admin-tpl", "admin-tpl", "admin", "admin")
	if w := call("bob", "DELETE", proxy+"/api/v1/template/admin-tpl", ""); w.Code != http.StatusNotFound {
		t.Fatalf("guest deletes admin template = %d %s", w.Code, w.Body.String())
	}
	if w := call("bob", "DELETE", proxy+"/api/v1/template/guest-tpl", ""); w.Code != http.StatusOK {
		t.Fatalf("guest deletes own template = %d %s", w.Code, w.Body.String())
	}
	if owner := clusterResourceOwner(clusterResourceTemplate, "node-a", "guest-tpl", ""); owner == "bob" {
		t.Fatal("guest template ownership survived delete")
	}

	// Deploy keys: create, public-key download, own-only delete.
	if w := call("bob", "POST", proxy+"/api/v1/secret",
		`{"name":"guest-key","type":"ssh_deploy_key"}`); w.Code != http.StatusOK {
		t.Fatalf("guest secret create = %d %s", w.Code, w.Body.String())
	}
	if owner := clusterResourceOwner(clusterResourceSecret, "node-a", "guest-key", ""); owner != "bob" {
		t.Fatalf("guest secret owner = %q, want bob", owner)
	}
	if w := call("bob", "GET", proxy+"/api/v1/secret/guest-key/public-key", ""); w.Code != http.StatusOK ||
		!strings.Contains(w.Body.String(), "ssh-ed25519 AAAA") {
		t.Fatalf("guest own public key = %d %s", w.Code, w.Body.String())
	}
	setClusterResourceOwner(clusterResourceSecret, "node-a", "admin-key", "admin-key", "admin", "admin")
	if w := call("bob", "GET", proxy+"/api/v1/secret/admin-key/public-key", ""); w.Code != http.StatusNotFound {
		t.Fatalf("guest admin public key = %d %s", w.Code, w.Body.String())
	}
	// Private key material is never exposed through the generic proxy, even
	// for the secret's owner and even when the secret is public. A read-only
	// public secret must not leak its private key to a guest or a catalog token.
	if w := call("bob", "GET", proxy+"/api/v1/secret/guest-key/private-key", ""); w.Code != http.StatusForbidden {
		t.Fatalf("guest own private key = %d %s", w.Code, w.Body.String())
	}
	setClusterResourceOwnerVisibility(clusterResourceSecret, "node-a", "admin-pub", "admin-pub", "admin", true, "admin")
	if w := call("bob", "GET", proxy+"/api/v1/secret/admin-pub/private-key", ""); w.Code != http.StatusForbidden {
		t.Fatalf("guest public admin private key = %d %s", w.Code, w.Body.String())
	}
	// The same private-material guard applies to tokens: a guest owner-admin
	// token cannot read its own private key through the manager proxy either.
	guestOwnerToken := createTokenAsAdmin(t, router, password,
		`{"name":"guest-private-key","user":"bob","scopes":["catalog:rw"]}`).Token
	if w := serveAPI(router, bearerTokenRequest("GET",
		"http://lightstar"+proxy+"/api/v1/secret/guest-key/private-key", guestOwnerToken, "")); w.Code != http.StatusForbidden {
		t.Fatalf("guest owner-admin token private key = %d %s", w.Code, w.Body.String())
	}
	if w := call("bob", "DELETE", proxy+"/api/v1/secret/guest-key", ""); w.Code != http.StatusOK {
		t.Fatalf("guest deletes own secret = %d %s", w.Code, w.Body.String())
	}

	// Image registration through the manager proxy creates an owned image.
	if w := call("bob", "POST", proxy+"/api/v1/image",
		`{"name":"guest-img-new","datastore":"ds","file":"x.img"}`); w.Code != http.StatusOK {
		t.Fatalf("guest image create = %d %s", w.Code, w.Body.String())
	}
	if owner := clusterResourceOwner(clusterResourceImage, "node-a", "guest-img-new", ""); owner != "bob" {
		t.Fatalf("guest image owner = %q, want bob", owner)
	}
	if w := call("bob", "DELETE", proxy+"/api/v1/image/guest-img-new", ""); w.Code != http.StatusOK {
		t.Fatalf("guest deletes own image = %d %s", w.Code, w.Body.String())
	}
	if owner := clusterResourceOwner(clusterResourceImage, "node-a", "guest-img-new", ""); owner == "bob" {
		t.Fatal("guest image ownership survived delete")
	}

	// Image data downloads use the image owner ledger (and the node/images
	// path mapping); own images download and other owners stay hidden.
	setClusterResourceOwner(clusterResourceImage, "node-a", "guest-img", "guest-img", "bob", "bob")
	setClusterResourceOwner(clusterResourceImage, "node-a", "admin-img", "admin-img", "admin", "admin")
	if w := call("bob", "GET", proxy+"/api/v1/node/images/guest-img/data", ""); w.Code != http.StatusOK ||
		w.Body.String() != "image-bytes" {
		t.Fatalf("guest own image data = %d %s", w.Code, w.Body.String())
	}
	if w := call("bob", "GET", proxy+"/api/v1/node/images/admin-img/data", ""); w.Code != http.StatusNotFound {
		t.Fatalf("guest admin image data = %d %s", w.Code, w.Body.String())
	}

	// Set owner & visibility is owner-scoped: self/public is allowed, another
	// account is rejected, and another owner's resource is hidden.
	setClusterResourceOwner(clusterResourceTemplate, "node-a", "owned-tpl", "owned-tpl", "bob", "bob")
	if w := call("bob", "PUT", "/api/v1/cluster/templates/owned-tpl/owner?node=node-a",
		`{"owner":"bob","public":true}`); w.Code != http.StatusOK {
		t.Fatalf("guest own visibility = %d %s", w.Code, w.Body.String())
	}
	if !clusterResourcePublic(clusterResourceTemplate, "node-a", "owned-tpl", false) {
		t.Fatal("guest visibility change was not stored")
	}
	if w := call("bob", "PUT", "/api/v1/cluster/templates/owned-tpl/owner?node=node-a",
		`{"owner":"admin","public":false}`); w.Code != http.StatusForbidden {
		t.Fatalf("guest assigns another owner = %d %s", w.Code, w.Body.String())
	}
	setClusterResourceOwner(clusterResourceTemplate, "node-a", "owned-tpl", "owned-tpl", "admin", "admin")
	if w := call("bob", "PUT", "/api/v1/cluster/templates/owned-tpl/owner?node=node-a",
		`{"owner":"bob"}`); w.Code != http.StatusNotFound {
		t.Fatalf("guest takes admin template = %d %s", w.Code, w.Body.String())
	}

	// Catalog copy reaches validation for a guest session (authorization no
	// longer stops it); guest ownership is enforced by the copy source checks.
	if w := call("bob", "POST", "/api/v1/cluster/catalog/copy", `{}`); w.Code != http.StatusUnprocessableEntity ||
		!strings.Contains(w.Body.String(), "invalid_node") {
		t.Fatalf("guest catalog copy validation = %d %s", w.Code, w.Body.String())
	}
}

func TestManagerGuestPasswordCatalogCopyOwnSecret(t *testing.T) {
	v1Fixture(t)
	cluster := clusterApiFixture(t)
	clusterOwnersFixture(t)
	task.Reset()

	source, _ := fakeFederationNode(t, map[string]http.HandlerFunc{
		"GET /api/v1/secret": func(w http.ResponseWriter, r *http.Request) {
			writeTestJSON(t, w, schema.ListSecret{Items: []schema.Secret{{
				Name: "guest-copy", Type: "ssh_deploy_key", PublicKey: "ssh-ed25519 AAAA guest-copy",
			}, {
				Name: "admin-copy", Type: "ssh_deploy_key", PublicKey: "ssh-ed25519 AAAA admin-copy",
			}}, Total: 2})
		},
		"GET /api/v1/secret/guest-copy/private-key": func(w http.ResponseWriter, r *http.Request) {
			writeTestJSON(t, w, map[string]interface{}{
				"name": "guest-copy", "type": "ssh_deploy_key",
				"publicKey":  "ssh-ed25519 AAAA guest-copy",
				"privateKey": "-----BEGIN OPENSSH PRIVATE KEY-----\nfa\n-----END OPENSSH PRIVATE KEY-----",
			})
		},
		"GET /api/v1/template": func(w http.ResponseWriter, r *http.Request) {
			writeTestJSON(t, w, schema.ListTemplate{})
		},
	})
	target, _ := fakeFederationNode(t, map[string]http.HandlerFunc{
		"GET /api/v1/secret": func(w http.ResponseWriter, r *http.Request) {
			writeTestJSON(t, w, schema.ListSecret{})
		},
		"POST /api/v1/secret/import": func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusCreated)
			writeTestJSON(t, w, schema.Secret{})
		},
	})
	injectNode(t, cluster, schema.ClusterNode{
		Name: "node-a", URL: source.URL, Token: "lst_a",
		Status: schema.NodeStatus{State: schema.NodeStateReady},
	})
	injectNode(t, cluster, schema.ClusterNode{
		Name: "node-b", URL: target.URL, Token: "lst_b",
		Status: schema.NodeStatus{State: schema.NodeStateReady},
	})
	setClusterResourceOwner(clusterResourceSecret, "node-a", "guest-copy", "guest-copy", "bob", "bob")
	setClusterResourceOwner(clusterResourceSecret, "node-a", "admin-copy", "admin-copy", "admin", "admin")
	router := federationRouter()
	req := basicRequest("POST", "http://lightstar/api/v1/cluster/catalog/copy", "bob", "bob-secret",
		`{"source":"node-a","target":"node-b","resources":["secrets"],"names":{"secrets":["guest-copy"]}}`)
	req.Header.Set("Content-Type", "application/json")
	w := serveAPI(router, req)
	if w.Code != http.StatusAccepted {
		t.Fatalf("guest catalog copy = %d %s", w.Code, w.Body.String())
	}
	var accepted struct {
		TaskID string `json:"taskId"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &accepted); err != nil {
		t.Fatal(err)
	}
	item := catalogCopyTaskWait(t, accepted.TaskID)
	if item.State != task.StateDone {
		t.Fatalf("guest catalog copy task = %+v", item)
	}
	if owner := clusterResourceOwner(clusterResourceSecret, "node-b", "guest-copy", ""); owner != "bob" {
		t.Fatalf("guest copy target owner = %q, want bob", owner)
	}
	if owner := clusterResourceOwner(clusterResourceSecret, "node-b", "admin-copy", ""); owner == "bob" {
		t.Fatal("guest copied an admin-owned secret")
	}
}

func TestManagerGuestPasswordOwnGuestOperations(t *testing.T) {
	v1Fixture(t)
	cluster := clusterApiFixture(t)
	clusterOwnersFixture(t)
	own := schema.Instance{UUID: "uuid-own", Name: "own-vm", Owner: "bob", State: "shutoff"}
	admin := schema.Instance{UUID: "uuid-admin", Name: "admin-vm", Owner: "admin", State: "shutoff"}
	node, _ := fakeFederationNode(t, map[string]http.HandlerFunc{
		"GET /api/v1/node/instances/uuid-own":           jsonReply(own),
		"GET /api/v1/node/instances/uuid-admin":         jsonReply(admin),
		"POST /api/v1/node/instances/uuid-own/action":   jsonReply(map[string]string{"message": "success"}),
		"POST /api/v1/node/instances/uuid-admin/action": jsonReply(map[string]string{"message": "success"}),
		"DELETE /api/v1/node/instances/uuid-own":        statusReply(http.StatusOK, ""),
		"POST /api/v1/instance/uuid-own/export":         jsonReply(map[string]string{"name": "exported-img"}),
		"GET /api/v1/instance/uuid-own/diagnostics":     jsonReply(map[string]string{"verdict": "ok"}),
		"GET /api/v1/bundle/b-own":                      jsonReply(map[string]string{"instanceUUID": "uuid-own"}),
		"GET /api/v1/bundle/b-admin":                    jsonReply(map[string]string{"instanceUUID": "uuid-admin"}),
	})
	injectNode(t, cluster, schema.ClusterNode{
		Name: "node-a", URL: node.URL, Token: "node-secret",
		Status: schema.NodeStatus{State: schema.NodeStateReady},
	})
	setClusterResourceOwner(clusterResourceInstance, "node-a", "uuid-own", "own-vm", "bob", "bob")
	setClusterResourceOwner(clusterResourceInstance, "node-a", "uuid-admin", "admin-vm", "admin", "admin")
	router := federationRouter()
	call := func(user, method, target, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := basicRequest(method, "http://lightstar"+target, user, "bob-secret", body)
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		return serveAPI(router, req)
	}

	// A guest password owner can operate/delete its own VM and manage its
	// visibility; it cannot act on another account's guest.
	if w := call("bob", "POST", "/api/v1/cluster/instances/uuid-own/action",
		`{"node":"node-a","action":"shutdown"}`); w.Code != http.StatusOK {
		t.Fatalf("guest own action = %d %s", w.Code, w.Body.String())
	}
	if w := call("bob", "POST", "/api/v1/cluster/instances/uuid-admin/action",
		`{"node":"node-a","action":"shutdown"}`); w.Code != http.StatusNotFound {
		t.Fatalf("guest admin action = %d %s", w.Code, w.Body.String())
	}
	if w := call("bob", "PUT", "/api/v1/cluster/instances/uuid-own/owner?node=node-a",
		`{"owner":"bob","public":true}`); w.Code != http.StatusOK {
		t.Fatalf("guest own visibility = %d %s", w.Code, w.Body.String())
	}
	if !clusterResourcePublic(clusterResourceInstance, "node-a", "uuid-own", false) {
		t.Fatal("guest VM visibility change was not stored")
	}
	if w := call("bob", "PUT", "/api/v1/cluster/instances/uuid-own/owner?node=node-a",
		`{"owner":"admin","public":false}`); w.Code != http.StatusNotFound {
		t.Fatalf("guest assigns own VM to admin = %d %s", w.Code, w.Body.String())
	}
	if w := call("bob", "DELETE", "/api/v1/cluster/instances/uuid-admin?node=node-a", ""); w.Code != http.StatusNotFound {
		t.Fatalf("guest deletes admin VM = %d %s", w.Code, w.Body.String())
	}
	// The node proxy also allows own-VM diagnostics and image export, while
	// another owner's guest stays hidden.
	if w := call("bob", "GET",
		"/api/v1/nodes/node-a/proxy/api/v1/instance/uuid-own/diagnostics", ""); w.Code != http.StatusOK ||
		!strings.Contains(w.Body.String(), `"verdict":"ok"`) {
		t.Fatalf("guest own diagnostics = %d %s", w.Code, w.Body.String())
	}
	if w := call("bob", "GET",
		"/api/v1/nodes/node-a/proxy/api/v1/instance/uuid-admin/diagnostics", ""); w.Code != http.StatusNotFound {
		t.Fatalf("guest admin diagnostics = %d %s", w.Code, w.Body.String())
	}
	if w := call("bob", "POST",
		"/api/v1/nodes/node-a/proxy/api/v1/instance/uuid-own/export",
		`{"name":"exported-img","datastore":"ds"}`); w.Code != http.StatusOK {
		t.Fatalf("guest own export = %d %s", w.Code, w.Body.String())
	}
	if owner := clusterResourceOwner(clusterResourceImage, "node-a", "exported-img", ""); owner != "bob" {
		t.Fatalf("guest exported image owner = %q, want bob", owner)
	}
	// Evidence bundles are readable only when their instance belongs to the
	// guest; the all-bundles collection is never exposed to guest sessions.
	if w := call("bob", "GET",
		"/api/v1/nodes/node-a/proxy/api/v1/bundle/b-own", ""); w.Code != http.StatusOK {
		t.Fatalf("guest own bundle = %d %s", w.Code, w.Body.String())
	}
	if w := call("bob", "GET",
		"/api/v1/nodes/node-a/proxy/api/v1/bundle/b-admin", ""); w.Code != http.StatusNotFound {
		t.Fatalf("guest admin bundle = %d %s", w.Code, w.Body.String())
	}
	if w := call("bob", "GET",
		"/api/v1/nodes/node-a/proxy/api/v1/bundle", ""); w.Code != http.StatusForbidden {
		t.Fatalf("guest bundle collection = %d %s", w.Code, w.Body.String())
	}
	if w := call("bob", "DELETE", "/api/v1/cluster/instances/uuid-own?node=node-a", ""); w.Code != http.StatusOK {
		t.Fatalf("guest deletes own VM = %d %s", w.Code, w.Body.String())
	}
}
