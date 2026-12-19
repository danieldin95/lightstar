package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
)

// TestOwnerAdminPermissionMatrix pins the owner-scoped "owner-admin" preset
// against the manager's resource APIs. The preset carries admin-equivalent
// catalog, image, guest and network scopes, but every handler must still keep
// it to resources owned by the token owner (public resources stay read-only).
func TestOwnerAdminPermissionMatrix(t *testing.T) {
	password := v1Fixture(t)
	cluster := clusterApiFixture(t)
	owners := clusterOwnersFixture(t)
	catalogAuthAPIFixture(t)
	oldNetworks := service.SERVICE.ClusterNetworks
	managedNetworks := &service.ClusterNetworks{Items: map[string]*schema.ClusterNetworkRecord{
		"vxlan-bob": {Name: "vxlan-bob", Owner: "bob", ID: "cn-vxlan-bob",
			Provider: "vxlan-mesh", VNI: 40001, Prefix: "10.200.0.0/24", State: "ready"},
		"vxlan-public": {Name: "vxlan-public", Owner: "admin", Public: true, ID: "cn-vxlan-public",
			Provider: "vxlan-mesh", VNI: 40002, Prefix: "10.201.0.0/24", State: "ready"},
		"vxlan-admin": {Name: "vxlan-admin", Owner: "admin", ID: "cn-vxlan-admin",
			Provider: "vxlan-mesh", VNI: 40003, Prefix: "10.202.0.0/24", State: "ready"},
	}}
	service.SERVICE.ClusterNetworks = managedNetworks
	t.Cleanup(func() { service.SERVICE.ClusterNetworks = oldNetworks })

	instances := schema.ListInstance{Items: []schema.Instance{
		{UUID: "uuid-bob", Name: "bob-guest", Owner: "bob"},
		{UUID: "uuid-admin", Name: "admin-guest", Owner: "admin"},
		{UUID: "uuid-public", Name: "public-guest", Owner: "admin"},
		{UUID: "uuid-legacy", Name: "legacy-guest"},
	}}
	networks := schema.ListNetwork{Items: []schema.Network{
		{UUID: "net-bob", Name: "net-bob", Owner: "bob", State: "active"},
		{UUID: "net-admin", Name: "net-admin", Owner: "admin", State: "active"},
		{UUID: "net-public", Name: "net-public", Owner: "admin", State: "active"},
		{UUID: "net-legacy", Name: "net-legacy", State: "active"},
	}}
	templates := schema.ListTemplate{Items: []schema.Template{
		{Name: "tpl-bob", Owner: "bob", Image: "img-bob"},
		{Name: "tpl-admin", Owner: "admin", Image: "img-admin"},
		{Name: "tpl-public", Owner: "admin", Image: "img-public"},
		{Name: "tpl-legacy"},
	}}
	images := schema.ListImage{Items: []schema.Image{
		{Name: "img-bob", Owner: "bob", Datastore: "ds@01", File: "bob.qcow2"},
		{Name: "img-admin", Owner: "admin", Datastore: "ds@01", File: "admin.qcow2"},
		{Name: "img-public", Owner: "admin", Datastore: "ds@01", File: "public.qcow2"},
		{Name: "img-legacy", Datastore: "ds@01", File: "legacy.qcow2"},
	}}
	secrets := schema.ListSecret{Items: []schema.Secret{
		{Name: "key-bob", Owner: "bob"},
		{Name: "key-admin", Owner: "admin"},
		{Name: "key-public", Owner: "admin"},
		{Name: "key-legacy"},
	}}

	// Manager-local ownership ledger: bob owns the "-bob" rows, admin owns the
	// "-admin" rows, the "-public" rows are public admin resources, and the
	// "-legacy" rows have no record (empty owner = admin).
	seed := func(kind string, ids map[string]string, public map[string]bool) {
		for id, owner := range ids {
			if err := owners.SetResourceVisibility(kind, "node-a", id, id, owner, public[id], "test"); err != nil {
				t.Fatal(err)
			}
		}
	}
	seed(clusterResourceInstance,
		map[string]string{"uuid-bob": "bob", "uuid-admin": "admin", "uuid-public": "admin", "uuid-bob-del": "bob"},
		map[string]bool{"uuid-public": true})
	seed(clusterResourceNetwork,
		map[string]string{"net-bob": "bob", "net-admin": "admin", "net-public": "admin", "net-bob-del": "bob"},
		map[string]bool{"net-public": true})
	seed(clusterResourceTemplate,
		map[string]string{"tpl-bob": "bob", "tpl-admin": "admin", "tpl-public": "admin", "tpl-bob-del": "bob"},
		map[string]bool{"tpl-public": true})
	seed(clusterResourceImage,
		map[string]string{"img-bob": "bob", "img-admin": "admin", "img-public": "admin", "img-bob-del": "bob"},
		map[string]bool{"img-public": true})
	seed(clusterResourceSecret,
		map[string]string{"key-bob": "bob", "key-admin": "admin", "key-public": "admin", "key-bob-del": "bob"},
		map[string]bool{"key-public": true})
	for id, entry := range map[string]struct {
		owner  string
		public bool
	}{
		"vxlan-bob":    {owner: "bob"},
		"vxlan-public": {owner: "admin", public: true},
		"vxlan-admin":  {owner: "admin"},
	} {
		if err := owners.SetResourceVisibility(clusterResourceNetwork, schema.ClusterManagerNode,
			id, id, entry.owner, entry.public, "test"); err != nil {
			t.Fatal(err)
		}
	}

	findInstance := func(id string) schema.Instance {
		for _, item := range instances.Items {
			if item.UUID == id || item.Name == id {
				return item
			}
		}
		return schema.Instance{}
	}
	node := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/node/instances":
			writeTestJSON(t, w, instances)
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v1/node/instances/"):
			item := findInstance(strings.TrimPrefix(r.URL.Path, "/api/v1/node/instances/"))
			if item.UUID == "" {
				http.NotFound(w, r)
				return
			}
			writeTestJSON(t, w, item)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/node/instances":
			var item schema.Instance
			if err := json.NewDecoder(r.Body).Decode(&item); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			item.UUID = "uuid-created"
			writeTestJSON(t, w, item)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/action"):
			statusReply(http.StatusOK, "{}")(w, r)
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/api/v1/node/instances/"):
			statusReply(http.StatusOK, "{}")(w, r)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/node/networks":
			writeTestJSON(t, w, networks)
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v1/node/networks/"):
			name := strings.TrimPrefix(r.URL.Path, "/api/v1/node/networks/")
			for _, item := range networks.Items {
				if item.Name == name {
					writeTestJSON(t, w, item)
					return
				}
			}
			http.NotFound(w, r)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/node/networks":
			statusReply(http.StatusCreated, "{}")(w, r)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/action"):
			statusReply(http.StatusOK, "{}")(w, r)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/node/templates":
			writeTestJSON(t, w, templates)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/node/images":
			writeTestJSON(t, w, images)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/secret":
			writeTestJSON(t, w, secrets)
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v1/template/"):
			writeTestJSON(t, w, schema.Template{Name: strings.TrimPrefix(r.URL.Path, "/api/v1/template/")})
		case r.Method == http.MethodDelete && (strings.HasPrefix(r.URL.Path, "/api/v1/template/") ||
			strings.HasPrefix(r.URL.Path, "/api/v1/image/") ||
			strings.HasPrefix(r.URL.Path, "/api/v1/secret/") ||
			strings.HasPrefix(r.URL.Path, "/api/v1/instance/") ||
			strings.HasPrefix(r.URL.Path, "/api/v1/network/")):
			statusReply(http.StatusOK, "{}")(w, r)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(node.Close)
	injectNode(t, cluster, schema.ClusterNode{
		Name: "node-a", URL: node.URL, Token: "node-secret",
		Status: schema.NodeStatus{State: schema.NodeStateReady},
	})

	router := tokenRoleRouter(true)
	CatalogAuth{}.Router(router)
	Cluster{}.Router(router)

	bobAdmin := createTokenAsAdmin(t, router, password,
		`{"name":"bob-owner-admin","user":"bob","scopes":["owner-admin"]}`)
	assertGroupStrings(t, "owner-admin scopes", bobAdmin.Scopes,
		[]string{service.ScopeCatalogRW, service.ScopeImageRW, service.ScopeGuestRW, service.ScopeNetworkRW})
	assertGroupStrings(t, "owner-admin groups", bobAdmin.Groups, []string{service.GroupOwnerAdmin})
	adminAdmin := createTokenAsAdmin(t, router, password,
		`{"name":"admin-owner-admin","scopes":["owner-admin"]}`)
	catalogOnly := createTokenAsAdmin(t, router, password,
		`{"name":"bob-catalog-only","user":"bob","scopes":["catalog:rw"]}`)
	guestOnly := createTokenAsAdmin(t, router, password,
		`{"name":"bob-guest-only","user":"bob","scopes":["guest:rw"]}`)
	networkOnly := createTokenAsAdmin(t, router, password,
		`{"name":"bob-network-only","user":"bob","scopes":["network:rw"]}`)
	imageOnly := createTokenAsAdmin(t, router, password,
		`{"name":"bob-image-only","user":"bob","scopes":["image:rw"]}`)

	call := func(token, method, path, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		if !strings.HasPrefix(path, "/") {
			path = "/api/v1/" + path
		}
		w := serveAPI(router, bearerTokenRequest(method, path, token, body))
		if w.Code != want {
			t.Fatalf("%s %s = %d, want %d: %s", method, path, w.Code, want, w.Body.String())
		}
		return w
	}
	callSession := func(method, path, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		if !strings.HasPrefix(path, "/") {
			path = "/api/v1/" + path
		}
		w := serveAPI(router, basicRequest(method, "http://lightstar"+path, "admin", password, body))
		if w.Code != want {
			t.Fatalf("admin %s %s = %d, want %d: %s", method, path, w.Code, want, w.Body.String())
		}
		return w
	}
	expectList := func(token, path, want string, contains, excludes []string) {
		t.Helper()
		body := call(token, http.MethodGet, path, "", http.StatusOK).Body.String()
		if !strings.Contains(body, want) {
			t.Fatalf("%s does not contain %q: %s", path, want, body)
		}
		for _, value := range contains {
			if !strings.Contains(body, value) {
				t.Fatalf("%s does not contain %q: %s", path, value, body)
			}
		}
		for _, value := range excludes {
			if strings.Contains(body, value) {
				t.Fatalf("%s leaked %q: %s", path, value, body)
			}
		}
	}

	// Read matrix: admin session sees everything; owner-admin tokens see their
	// owner's resources plus public rows, never another owner's private rows.
	callSession(http.MethodGet, "cluster/instances", "", http.StatusOK)
	expectList(bobAdmin.Token, "cluster/instances", "bob-guest",
		[]string{"public-guest"}, []string{"admin-guest", "legacy-guest"})
	expectList(adminAdmin.Token, "cluster/instances", "admin-guest",
		[]string{"public-guest", "legacy-guest"}, []string{"bob-guest"})
	expectList(bobAdmin.Token, "cluster/networks", "net-bob",
		[]string{"net-public", "vxlan-bob", "vxlan-public"}, []string{"net-admin", "net-legacy", "vxlan-admin"})
	expectList(adminAdmin.Token, "cluster/networks", "net-admin",
		[]string{"net-public", "net-legacy", "vxlan-admin", "vxlan-public"}, []string{"net-bob", "vxlan-bob"})
	expectList(bobAdmin.Token, "cluster/templates", "tpl-bob",
		[]string{"tpl-public"}, []string{"tpl-admin", "tpl-legacy"})
	expectList(adminAdmin.Token, "cluster/templates", "tpl-admin",
		[]string{"tpl-public", "tpl-legacy"}, []string{"tpl-bob"})
	expectList(bobAdmin.Token, "cluster/images", "img-bob",
		[]string{"img-public"}, []string{"img-admin", "img-legacy"})
	expectList(adminAdmin.Token, "cluster/images", "img-admin",
		[]string{"img-public", "img-legacy"}, []string{"img-bob"})
	expectList(bobAdmin.Token, "cluster/secrets", "key-bob",
		[]string{"key-public"}, []string{"key-admin", "key-legacy"})
	expectList(adminAdmin.Token, "cluster/secrets", "key-admin",
		[]string{"key-public", "key-legacy"}, []string{"key-bob"})

	// Direct detail reads follow the same ownership/public rules.
	call(bobAdmin.Token, http.MethodGet, "cluster/instances/uuid-bob?node=node-a", "", http.StatusOK)
	call(bobAdmin.Token, http.MethodGet, "cluster/instances/uuid-admin?node=node-a", "", http.StatusNotFound)
	call(bobAdmin.Token, http.MethodGet, "cluster/instances/uuid-public?node=node-a", "", http.StatusOK)
	call(adminAdmin.Token, http.MethodGet, "cluster/instances/uuid-bob?node=node-a", "", http.StatusNotFound)
	call(adminAdmin.Token, http.MethodGet, "cluster/instances/uuid-legacy?node=node-a", "", http.StatusOK)
	call(bobAdmin.Token, http.MethodGet, "cluster/networks/net-bob?node=node-a", "", http.StatusOK)
	call(bobAdmin.Token, http.MethodGet, "cluster/networks/net-admin?node=node-a", "", http.StatusNotFound)
	call(bobAdmin.Token, http.MethodGet, "cluster/networks/net-public?node=node-a", "", http.StatusOK)
	managedPublic := call(bobAdmin.Token, http.MethodGet, "cluster/networks/vxlan-public?node=PolarStar", "", http.StatusOK)
	var managedPublicView schema.ClusterNetwork
	if err := json.Unmarshal(managedPublic.Body.Bytes(), &managedPublicView); err != nil {
		t.Fatal(err)
	}
	if !managedPublicView.Managed || !managedPublicView.Public || managedPublicView.Owner != "admin" {
		t.Fatalf("managed public VXLAN view = %+v", managedPublicView)
	}
	call(bobAdmin.Token, http.MethodGet, "cluster/networks/vxlan-admin?node=PolarStar", "", http.StatusNotFound)

	// Owner mutation is also limited to the owner or an administrator. A
	// non-admin token cannot hand its own resource to another account.
	call(bobAdmin.Token, http.MethodPut, "cluster/instances/uuid-bob/owner?node=node-a",
		`{"owner":"bob","public":true}`, http.StatusOK)
	call(bobAdmin.Token, http.MethodPut, "cluster/instances/uuid-admin/owner?node=node-a",
		`{"owner":"admin"}`, http.StatusNotFound)
	call(adminAdmin.Token, http.MethodPut, "cluster/instances/uuid-bob/owner?node=node-a",
		`{"owner":"admin"}`, http.StatusNotFound)
	call(bobAdmin.Token, http.MethodPut, "cluster/network/net-bob/owner?node=node-a",
		`{"owner":"bob","public":true}`, http.StatusOK)
	call(bobAdmin.Token, http.MethodPut, "cluster/network/net-admin/owner?node=node-a",
		`{"owner":"bob"}`, http.StatusNotFound)
	managedUpdated := call(bobAdmin.Token, http.MethodPut, "cluster/network/vxlan-bob/owner?node=PolarStar",
		`{"owner":"bob","public":true}`, http.StatusOK)
	var managedUpdatedView schema.ClusterNetwork
	if err := json.Unmarshal(managedUpdated.Body.Bytes(), &managedUpdatedView); err != nil {
		t.Fatal(err)
	}
	if !managedUpdatedView.Public || managedUpdatedView.Owner != "bob" {
		t.Fatalf("managed VXLAN owner update = %+v", managedUpdatedView)
	}
	if record, ok := managedNetworks.Get("vxlan-bob"); !ok || !record.Public || record.Owner != "bob" {
		t.Fatalf("managed VXLAN record = %+v, ok=%v", record, ok)
	}
	call(bobAdmin.Token, http.MethodPut, "cluster/network/vxlan-admin/owner?node=PolarStar",
		`{"owner":"bob"}`, http.StatusNotFound)
	call(bobAdmin.Token, http.MethodPut, "cluster/template/tpl-bob/owner?node=node-a",
		`{"owner":"admin"}`, http.StatusForbidden)
	call(adminAdmin.Token, http.MethodPut, "cluster/template/tpl-bob/owner?node=node-a",
		`{"owner":"admin"}`, http.StatusNotFound)

	// Node metadata is shared read context for resource managers, but node
	// writes are not part of the owner-admin scopes.
	call(bobAdmin.Token, http.MethodGet, "nodes", "", http.StatusOK)
	call(bobAdmin.Token, http.MethodPost, "nodes", `{}`, http.StatusForbidden)
	call(bobAdmin.Token, http.MethodDelete, "nodes/node-a", "", http.StatusForbidden)

	// Read-write scopes let the owner create resources; other resources or
	// scopes cannot cross the boundary.
	call(bobAdmin.Token, http.MethodPost, "cluster/instances",
		`{"node":"node-a","name":"created-by-bob"}`, http.StatusCreated)
	call(bobAdmin.Token, http.MethodPost, "cluster/networks",
		`{"node":"node-a","name":"created-net-by-bob","mode":"nat"}`, http.StatusCreated)
	call(bobAdmin.Token, http.MethodPost, "cluster/instances/uuid-bob/action",
		`{"node":"node-a","action":"start"}`, http.StatusOK)
	call(bobAdmin.Token, http.MethodPost, "cluster/instances/uuid-admin/action",
		`{"node":"node-a","action":"start"}`, http.StatusNotFound)
	call(bobAdmin.Token, http.MethodPost, "cluster/networks/net-bob/action",
		`{"node":"node-a","action":"start"}`, http.StatusOK)
	call(bobAdmin.Token, http.MethodPost, "cluster/networks/net-admin/action",
		`{"node":"node-a","action":"start"}`, http.StatusNotFound)

	// Scope separation: only the matching resource scope can exercise its
	// endpoint; catalog/image/guest/network do not substitute for each other.
	call(catalogOnly.Token, http.MethodDelete, "nodes/node-a/proxy/api/v1/template/tpl-bob", "", http.StatusOK)
	call(catalogOnly.Token, http.MethodPost, "cluster/instances",
		`{"node":"node-a","name":"denied"}`, http.StatusForbidden)
	call(catalogOnly.Token, http.MethodPost, "cluster/networks",
		`{"node":"node-a","name":"denied","mode":"nat"}`, http.StatusForbidden)
	call(guestOnly.Token, http.MethodPost, "cluster/instances/uuid-bob/action",
		`{"node":"node-a","action":"start"}`, http.StatusOK)
	call(guestOnly.Token, http.MethodDelete, "nodes/node-a/proxy/api/v1/template/tpl-bob", "", http.StatusForbidden)
	call(guestOnly.Token, http.MethodPost, "cluster/networks/net-bob/action",
		`{"node":"node-a","action":"start"}`, http.StatusForbidden)
	call(networkOnly.Token, http.MethodPost, "cluster/networks/net-bob/action",
		`{"node":"node-a","action":"start"}`, http.StatusOK)
	call(networkOnly.Token, http.MethodPost, "cluster/instances/uuid-bob/action",
		`{"node":"node-a","action":"start"}`, http.StatusForbidden)
	call(imageOnly.Token, http.MethodDelete, "nodes/node-a/proxy/api/v1/image/img-bob", "", http.StatusOK)
	call(imageOnly.Token, http.MethodDelete, "nodes/node-a/proxy/api/v1/template/tpl-bob", "", http.StatusForbidden)
	call(catalogOnly.Token, http.MethodDelete, "nodes/node-a/proxy/api/v1/secret/key-bob", "", http.StatusOK)
	call(imageOnly.Token, http.MethodDelete, "nodes/node-a/proxy/api/v1/secret/key-bob", "", http.StatusForbidden)

	// Proxy writes use the same resource scopes and ownership guard, including
	// ownerless records normalized to admin and public rows that stay read-only.
	call(adminAdmin.Token, http.MethodDelete, "nodes/node-a/proxy/api/v1/template/tpl-bob-del", "", http.StatusNotFound)
	call(bobAdmin.Token, http.MethodDelete, "nodes/node-a/proxy/api/v1/template/tpl-bob-del", "", http.StatusOK)
	call(bobAdmin.Token, http.MethodDelete, "nodes/node-a/proxy/api/v1/template/tpl-admin", "", http.StatusNotFound)
	call(bobAdmin.Token, http.MethodDelete, "nodes/node-a/proxy/api/v1/template/tpl-public", "", http.StatusNotFound)
	call(bobAdmin.Token, http.MethodGet, "nodes/node-a/proxy/api/v1/template/tpl-public", "", http.StatusOK)
	call(bobAdmin.Token, http.MethodDelete, "nodes/node-a/proxy/api/v1/image/img-bob-del", "", http.StatusOK)
	call(bobAdmin.Token, http.MethodDelete, "nodes/node-a/proxy/api/v1/image/img-admin", "", http.StatusNotFound)
	call(bobAdmin.Token, http.MethodDelete, "nodes/node-a/proxy/api/v1/secret/key-bob-del", "", http.StatusOK)
	call(bobAdmin.Token, http.MethodDelete, "nodes/node-a/proxy/api/v1/secret/key-admin", "", http.StatusNotFound)
	call(bobAdmin.Token, http.MethodDelete, "nodes/node-a/proxy/api/v1/network/net-bob-del", "", http.StatusOK)
	call(bobAdmin.Token, http.MethodDelete, "nodes/node-a/proxy/api/v1/network/net-admin", "", http.StatusNotFound)
	call(bobAdmin.Token, http.MethodDelete, "nodes/node-a/proxy/api/v1/instance/uuid-bob-del", "", http.StatusOK)
	call(bobAdmin.Token, http.MethodDelete, "nodes/node-a/proxy/api/v1/instance/uuid-admin", "", http.StatusNotFound)
	call(adminAdmin.Token, http.MethodDelete, "nodes/node-a/proxy/api/v1/template/tpl-admin", "", http.StatusOK)

	// Catalog-backed Codex credentials follow the catalog write scope even for
	// a manager token without cluster:rw.
	call(bobAdmin.Token, http.MethodGet, "catalog/auth", "", http.StatusOK)

	// Guest self-service on the manager lets an owner-admin token list its own
	// tokens; an admin-owned resource token that lacks the admin scope still
	// cannot manage tokens.
	call(bobAdmin.Token, http.MethodGet, "token", "", http.StatusOK)
	call(adminAdmin.Token, http.MethodGet, "token", "", http.StatusForbidden)
}
