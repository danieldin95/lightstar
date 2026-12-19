package http

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/danieldin95/lightstar/pkg/schema"
)

// The manager middleware guest owner allow-list is intentionally narrow: only
// owner environments, catalog copy/owner, catalog proxies and preflight become
// reachable; task history, nodes, guests and non-catalog proxies stay denied.
func TestManagerGuestOwnerSelfServiceAllowList(t *testing.T) {
	user := schema.User{Name: "bob", Type: "guest"}
	for _, tc := range []struct {
		method string
		path   string
		want   bool
	}{
		{http.MethodPost, "/api/v1/cluster/environments", true},
		{http.MethodPost, "/api/v1/cluster/environments/lab/clone", true},
		{http.MethodDelete, "/api/v1/cluster/environments/lab", true},
		{http.MethodPost, "/api/v1/cluster/catalog/copy", true},
		{http.MethodPut, "/api/v1/cluster/templates/tpl/owner", true},
		{http.MethodPut, "/api/v1/cluster/images/img/owner", true},
		{http.MethodPut, "/api/v1/cluster/secrets/key/owner", true},
		{http.MethodPost, "/api/v1/nodes/node-a/proxy/api/v1/template", true},
		{http.MethodDelete, "/api/v1/nodes/node-a/proxy/api/v1/image/img", true},
		{http.MethodGet, "/api/v1/nodes/node-a/proxy/api/v1/node/images/img/data", true},
		{http.MethodPost, "/api/v1/nodes/node-a/proxy/api/v1/environment/preflight", true},
		{http.MethodPost, "/api/v1/nodes/node-a/proxy/api/v1/instance/uuid-own/export", true},
		{http.MethodGet, "/api/v1/nodes/node-a/proxy/api/v1/instance/uuid-own/diagnostics", true},
		{http.MethodGet, "/api/v1/nodes/node-a/proxy/api/v1/bundle/b-1", true},
		{http.MethodPost, "/api/v1/cluster/instances/uuid-own/action", true},
		{http.MethodDelete, "/api/v1/cluster/instances/uuid-own", true},
		{http.MethodPut, "/api/v1/cluster/instances/uuid-own/owner", true},
		{http.MethodPost, "/api/v1/cluster/instances", false},
		{http.MethodPost, "/api/v1/cluster/instances/uuid-own/action/extra", false},
		{http.MethodGet, "/api/v1/nodes/node-a/proxy/api/v1/bundle", false},
		{http.MethodPost, "/api/v1/nodes", false},
		{http.MethodDelete, "/api/v1/cluster/tasks/ct-1", false},
		{http.MethodPut, "/api/v1/cluster/networks/net/owner", false},
		{http.MethodGet, "/api/v1/nodes/node-a/proxy/api/v1/node/identity", false},
		{http.MethodPost, "/api/v1/nodes/node-a/proxy/api/v1/instance/g/action", true},
		{http.MethodPost, "/api/v1/user", false},
	} {
		req := httptest.NewRequest(tc.method, "http://polarstar"+tc.path, nil)
		if got := managerGuestOwnerSelfService(user, req, true); got != tc.want {
			t.Errorf("%s %s = %v, want %v", tc.method, tc.path, got, tc.want)
		}
	}
	// The node listener never gets manager self-service.
	req := httptest.NewRequest(http.MethodPost, "http://node/api/v1/cluster/environments", nil)
	if managerGuestOwnerSelfService(user, req, false) {
		t.Fatal("node listener manager guest self-service allowed")
	}
}
