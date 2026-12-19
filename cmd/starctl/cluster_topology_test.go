package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/danieldin95/lightstar/pkg/schema"
)

func TestClusterEnvironmentVXLAN(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req schema.ClusterEnvironmentCreate
		if r.URL.Path != "/api/v1/cluster/environments" || json.NewDecoder(r.Body).Decode(&req) != nil ||
			len(req.Members) != 2 || req.Members[0].Node != "a" || req.Members[1].Name != "server" ||
			req.Members[1].Node != "b" || len(req.Networks) != 1 || req.Networks[0].Prefix != "10.88.0.0/24" {
			t.Errorf("unexpected environment request: %s %+v", r.URL.Path, req)
		}
		_, _ = w.Write([]byte(`{"taskId":"ct-test","state":"pending"}`))
	}))
	defer srv.Close()
	if code := run([]string{"--url", srv.URL, "--token", "lst_test", "cluster", "environment", "create", "--name", "mesh", "--template", "linux", "--project-url", "https://example.org/demo.git", "--instance", "client@a", "--member", "server@b", "--vxlan", "10.88.0.0/24"}); code != 0 {
		t.Fatalf("exit %d", code)
	}
}
