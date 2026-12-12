package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/danieldin95/lightstar/pkg/schema"
)

const (
	clusterNodeJSON = `{"name":"node-a","url":"https://10.0.0.2:10010","status":{"state":"ready","lastSeenAt":"2026-12-12T13:40:01+08:00","consecutiveFailures":0},"version":{"version":"2.1.0","commit":"abc123","commitShort":"abc123"},"capabilities":["identity","facts"],"instances":{"total":3,"running":2,"shutoff":1},"labels":{"zone":"sh-a"},"createdAt":"2026-12-12T13:00:00+08:00"}`

	clusterNodeListJSON = `{"items":[` + clusterNodeJSON + `],"metadata":{"total":1,"size":1,"offset":0}}`

	clusterFactsJSON = `{"node":"node-a","nodeId":"nid-4c1f9a","schema":"lightstar.node-facts/1","collectedAt":"2026-12-12T13:40:01+08:00","version":{"version":"2.1.0"},"capabilities":["identity","facts"],"cpu":{"sockets":2,"cores":32,"load1":3.2,"utilPercent":21.5},"memory":{"totalMiB":131072,"freeMiB":96200},"storage":[{"name":"datastore@01","totalGiB":2000,"freeGiB":812}],"instances":{"total":3,"running":2,"shutoff":1,"other":0,"allocCpu":6,"allocMemMiB":6144},"status":{"state":"ready"},"labels":{"zone":"sh-a"}}`

	clusterInstancesJSON = `{"items":[{"node":"node-a","uuid":"5f0c3e2a-1111-2222-3333-444455556666","name":"env-1","state":"running","maxCpu":4,"maxMem":8388608,"owner":"alice"}],"metadata":{"total":1,"size":1,"offset":0,"partial":true,"stale":false,"generatedAt":"2026-12-12T13:40:03+08:00","nodes":[{"node":"node-a","result":"ok","latencyMs":12,"items":1},{"node":"node-b","result":"timeout","latencyMs":2001,"items":0,"error":"node_timeout"}]},"errors":[{"node":"node-b","code":"node_timeout","message":"deadline exceeded","retryable":true}]}`

	clusterHealthJSON = `{"nodes":[{"name":"localhost","url":"","status":{"state":"ready","lastSeenAt":"2026-12-12T13:40:00+08:00"},"version":{"version":"2.1.0"},"instances":{"total":1,"running":1}},{"name":"node-a","url":"https://10.0.0.2:10010","status":{"state":"degraded","lastSeenAt":"2026-12-12T13:39:00+08:00","consecutiveFailures":1,"message":"connection refused"},"version":{"version":"2.1.0"},"instances":{"total":3,"running":2}}],"generatedAt":"2026-12-12T13:40:05+08:00"}`
)

// clusterAPI is a fake manager API. It records the last request so tests can
// check method, path, query and body without a router.
type clusterAPI struct {
	t    *testing.T
	last struct {
		method string
		path   string
		query  url.Values
		body   []byte
	}
}

func newClusterAPI(t *testing.T) (*clusterAPI, *httptest.Server) {
	t.Helper()
	api := &clusterAPI{t: t}
	srv := httptest.NewServer(http.HandlerFunc(api.serve))
	return api, srv
}

func (a *clusterAPI) serve(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer lst_test" {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	data, _ := io.ReadAll(r.Body)
	a.last.method, a.last.path, a.last.query, a.last.body = r.Method, r.URL.Path, r.URL.Query(), data
	w.Header().Set("Content-Type", "application/json")
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/api/v1/nodes":
		a.write(w, http.StatusOK, clusterNodeListJSON)
	case r.Method == http.MethodPost && r.URL.Path == "/api/v1/nodes":
		a.write(w, http.StatusCreated, clusterNodeJSON)
	case r.Method == http.MethodGet && r.URL.Path == "/api/v1/nodes/node-a":
		a.write(w, http.StatusOK, clusterNodeJSON)
	case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/nodes/node-a":
		a.write(w, http.StatusOK, clusterNodeJSON)
	case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/nodes/node-a":
		a.write(w, http.StatusOK, `{"code":0,"message":"success"}`)
	case r.Method == http.MethodPost && r.URL.Path == "/api/v1/nodes/node-a/probe":
		a.write(w, http.StatusOK, clusterNodeJSON)
	case r.Method == http.MethodGet && r.URL.Path == "/api/v1/nodes/node-a/facts":
		a.write(w, http.StatusOK, clusterFactsJSON)
	case r.Method == http.MethodGet && r.URL.Path == "/api/v1/cluster/instances":
		a.write(w, http.StatusOK, clusterInstancesJSON)
	case r.Method == http.MethodGet && r.URL.Path == "/api/v1/cluster/health":
		a.write(w, http.StatusOK, clusterHealthJSON)
	case r.Method == http.MethodGet && r.URL.Path == "/api/v1/nodes/broken":
		a.write(w, http.StatusOK, `{`)
	default:
		a.write(w, http.StatusNotFound, `{"error":{"code":"node_not_found","message":"node not found"}}`)
	}
}

func (a *clusterAPI) write(w http.ResponseWriter, status int, body string) {
	w.WriteHeader(status)
	_, _ = w.Write([]byte(body))
}

// run executes startctl against the fake API and captures stdout and stderr.
func (a *clusterAPI) run(srv *httptest.Server, args ...string) (int, string, string) {
	a.t.Helper()
	origOut, origErr := os.Stdout, os.Stderr
	outFile, err := os.CreateTemp(a.t.TempDir(), "stdout")
	if err != nil {
		a.t.Fatal(err)
	}
	defer outFile.Close()
	errFile, err := os.CreateTemp(a.t.TempDir(), "stderr")
	if err != nil {
		a.t.Fatal(err)
	}
	defer errFile.Close()
	os.Stdout, os.Stderr = outFile, errFile
	code := run(append([]string{"--url", srv.URL, "--token", "lst_test"}, args...))
	os.Stdout, os.Stderr = origOut, origErr
	outData, err := os.ReadFile(outFile.Name())
	if err != nil {
		a.t.Fatal(err)
	}
	errData, err := os.ReadFile(errFile.Name())
	if err != nil {
		a.t.Fatal(err)
	}
	return code, string(outData), string(errData)
}

func (a *clusterAPI) want(method, path string) {
	a.t.Helper()
	if a.last.method != method || a.last.path != path {
		a.t.Fatalf("request = %s %s, want %s %s", a.last.method, a.last.path, method, path)
	}
}

func requireContains(t *testing.T, output string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(output, want) {
			t.Errorf("output %q does not contain %q", output, want)
		}
	}
}

func TestClusterNodeList(t *testing.T) {
	api, srv := newClusterAPI(t)
	defer srv.Close()

	code, out, errOut := api.run(srv, "cluster", "node", "list")
	if code != 0 {
		t.Fatalf("exit = %d, stderr: %s", code, errOut)
	}
	if errOut != "" {
		t.Fatalf("success wrote to stderr: %s", errOut)
	}
	api.want(http.MethodGet, "/api/v1/nodes")
	requireContains(t, out, "NAME", "URL", "STATE", "LAST SEEN", "VERSION", "INSTANCES",
		"node-a", "https://10.0.0.2:10010", "ready", "2.1.0", "3/2", "2026-12-12T13:40:01+08:00")

	code, out, errOut = api.run(srv, "--json", "cluster", "node", "list")
	if code != 0 {
		t.Fatalf("JSON exit = %d, stderr: %s", code, errOut)
	}
	if strings.TrimSpace(out) != clusterNodeListJSON {
		t.Fatalf("JSON output = %s, want %s", out, clusterNodeListJSON)
	}
}

func TestClusterNodeShow(t *testing.T) {
	api, srv := newClusterAPI(t)
	defer srv.Close()

	code, out, errOut := api.run(srv, "cluster", "node", "show", "node-a")
	if code != 0 {
		t.Fatalf("exit = %d, stderr: %s", code, errOut)
	}
	api.want(http.MethodGet, "/api/v1/nodes/node-a")
	requireContains(t, out, "node-a", "https://10.0.0.2:10010", "ready",
		"2.1.0 (abc123)", "identity,facts", "3 total, 2 running, 1 shutoff",
		"zone=sh-a", "2026-12-12T13:00:00+08:00")

	code, out, _ = api.run(srv, "--json", "cluster", "node", "show", "node-a")
	if code != 0 || strings.TrimSpace(out) != clusterNodeJSON {
		t.Fatalf("JSON output = %s (exit %d)", out, code)
	}
}

func TestClusterNodeAdd(t *testing.T) {
	api, srv := newClusterAPI(t)
	defer srv.Close()

	code, out, errOut := api.run(srv, "cluster", "node", "add",
		"--name", "node-a", "--url", "https://10.0.0.2:10010",
		"--token", "lst_node", "--label", "zone=sh-a", "--label", "rack=r1")
	if code != 0 {
		t.Fatalf("exit = %d, stderr: %s", code, errOut)
	}
	api.want(http.MethodPost, "/api/v1/nodes")
	body := schema.ClusterNode{}
	if err := json.Unmarshal(api.last.body, &body); err != nil {
		t.Fatalf("request body %s: %v", api.last.body, err)
	}
	if body.Name != "node-a" || body.URL != "https://10.0.0.2:10010" || body.Token != "lst_node" {
		t.Fatalf("request body = %+v", body)
	}
	if body.Labels["zone"] != "sh-a" || body.Labels["rack"] != "r1" {
		t.Fatalf("labels = %v", body.Labels)
	}
	requireContains(t, out, "node-a", "ready")
}

func TestClusterNodeUpdate(t *testing.T) {
	api, srv := newClusterAPI(t)
	defer srv.Close()

	code, _, errOut := api.run(srv, "cluster", "node", "update", "node-a",
		"--url", "https://10.0.0.3:10010", "--label", "zone=sh-b")
	if code != 0 {
		t.Fatalf("exit = %d, stderr: %s", code, errOut)
	}
	api.want(http.MethodPatch, "/api/v1/nodes/node-a")
	body := schema.ClusterNode{}
	if err := json.Unmarshal(api.last.body, &body); err != nil {
		t.Fatalf("request body %s: %v", api.last.body, err)
	}
	if body.URL != "https://10.0.0.3:10010" || body.Labels["zone"] != "sh-b" {
		t.Fatalf("request body = %+v", body)
	}
	if body.Token != "" {
		t.Fatalf("update sent a token: %q", body.Token)
	}
}

func TestClusterNodeRemove(t *testing.T) {
	api, srv := newClusterAPI(t)
	defer srv.Close()

	code, out, errOut := api.run(srv, "cluster", "node", "remove", "node-a")
	if code != 0 {
		t.Fatalf("exit = %d, stderr: %s", code, errOut)
	}
	api.want(http.MethodDelete, "/api/v1/nodes/node-a")
	if errOut != "" {
		t.Fatalf("success wrote to stderr: %s", errOut)
	}
	requireContains(t, out, "removed", "node-a")

	code, out, _ = api.run(srv, "--json", "cluster", "node", "remove", "node-a")
	if code != 0 || strings.TrimSpace(out) != `{"code":0,"message":"success"}` {
		t.Fatalf("JSON output = %s (exit %d)", out, code)
	}
}

func TestClusterNodeProbe(t *testing.T) {
	api, srv := newClusterAPI(t)
	defer srv.Close()

	code, out, errOut := api.run(srv, "cluster", "node", "probe", "node-a")
	if code != 0 {
		t.Fatalf("exit = %d, stderr: %s", code, errOut)
	}
	api.want(http.MethodPost, "/api/v1/nodes/node-a/probe")
	requireContains(t, out, "node-a", "state", "ready")
}

func TestClusterNodeFacts(t *testing.T) {
	api, srv := newClusterAPI(t)
	defer srv.Close()

	code, out, errOut := api.run(srv, "cluster", "node", "facts", "node-a")
	if code != 0 {
		t.Fatalf("exit = %d, stderr: %s", code, errOut)
	}
	api.want(http.MethodGet, "/api/v1/nodes/node-a/facts")
	requireContains(t, out, "node-a", "nid-4c1f9a", "lightstar.node-facts/1",
		"2 sockets, 32 cores", "131072 MiB total, 96200 MiB free",
		"datastore@01 812 GiB free of 2000 GiB", "3 total, 2 running", "zone=sh-a")

	code, out, _ = api.run(srv, "--json", "cluster", "node", "facts", "node-a")
	if code != 0 || strings.TrimSpace(out) != clusterFactsJSON {
		t.Fatalf("JSON output = %s (exit %d)", out, code)
	}
}

func TestClusterInstances(t *testing.T) {
	api, srv := newClusterAPI(t)
	defer srv.Close()

	code, out, errOut := api.run(srv, "cluster", "instances")
	if code != 0 {
		t.Fatalf("exit = %d, stderr: %s", code, errOut)
	}
	api.want(http.MethodGet, "/api/v1/cluster/instances")
	if errOut != "" {
		t.Fatalf("success wrote to stderr: %s", errOut)
	}
	requireContains(t, out, "NODE", "NAME", "STATE", "VCPU", "MEMORY", "OWNER",
		"node-a", "env-1", "running", "8.0 GiB", "alice",
		"partial", "node-b", "node_timeout", "deadline exceeded")

	code, out, _ = api.run(srv, "--json", "cluster", "instances")
	if code != 0 || strings.TrimSpace(out) != clusterInstancesJSON {
		t.Fatalf("JSON output = %s (exit %d)", out, code)
	}
}

func TestClusterInstancesQuery(t *testing.T) {
	api, srv := newClusterAPI(t)
	defer srv.Close()

	code, _, errOut := api.run(srv, "cluster", "instances",
		"--node", "node-a", "--limit", "5", "--offset", "2")
	if code != 0 {
		t.Fatalf("exit = %d, stderr: %s", code, errOut)
	}
	api.want(http.MethodGet, "/api/v1/cluster/instances")
	if api.last.query.Get("node") != "node-a" {
		t.Errorf("node = %q", api.last.query.Get("node"))
	}
	if api.last.query.Get("limit") != "5" || api.last.query.Get("offset") != "2" {
		t.Errorf("query = %s", api.last.query.Encode())
	}
}

func TestClusterHealth(t *testing.T) {
	api, srv := newClusterAPI(t)
	defer srv.Close()

	code, out, errOut := api.run(srv, "cluster", "health")
	if code != 0 {
		t.Fatalf("exit = %d, stderr: %s", code, errOut)
	}
	api.want(http.MethodGet, "/api/v1/cluster/health")
	requireContains(t, out, "NAME", "STATE", "FAILURES", "localhost", "node-a",
		"ready", "degraded", "generated", "2026-12-12T13:40:05+08:00")

	code, out, _ = api.run(srv, "--json", "cluster", "health")
	if code != 0 || strings.TrimSpace(out) != clusterHealthJSON {
		t.Fatalf("JSON output = %s (exit %d)", out, code)
	}
}

func TestClusterErrors(t *testing.T) {
	api, srv := newClusterAPI(t)
	defer srv.Close()

	for _, tc := range []struct {
		name     string
		args     []string
		exit     int
		contains []string
	}{
		{"missing command", []string{"cluster"}, 2, []string{"expected cluster"}},
		{"unknown cluster command", []string{"cluster", "bogus"}, 2, []string{"unknown cluster command"}},
		{"missing node command", []string{"cluster", "node"}, 2, []string{"expected cluster node"}},
		{"unknown node command", []string{"cluster", "node", "bogus"}, 2, []string{"unknown cluster node command"}},
		{"missing show name", []string{"cluster", "node", "show"}, 2, []string{"expected cluster node show"}},
		{"extra show argument", []string{"cluster", "node", "show", "node-a", "extra"}, 2, []string{"expected cluster node show"}},
		{"add missing token", []string{"cluster", "node", "add", "--name", "node-a", "--url", "https://10.0.0.2:10010"}, 2, []string{"expected cluster node add"}},
		{"add malformed label", []string{"cluster", "node", "add", "--name", "node-a", "--url", "https://10.0.0.2:10010", "--token", "t", "--label", "zone"}, 2, []string{"label must be key=value"}},
		{"update without flags", []string{"cluster", "node", "update", "node-a"}, 2, []string{"expected cluster node update"}},
		{"remove missing name", []string{"cluster", "node", "remove"}, 2, []string{"expected cluster node remove"}},
		{"probe missing name", []string{"cluster", "node", "probe"}, 2, []string{"expected cluster node probe"}},
		{"facts missing name", []string{"cluster", "node", "facts"}, 2, []string{"expected cluster node facts"}},
		{"health extra argument", []string{"cluster", "health", "extra"}, 2, []string{"expected cluster health"}},
		{"instances extra argument", []string{"cluster", "instances", "extra"}, 2, []string{"expected"}},
		{"api error", []string{"cluster", "node", "show", "missing"}, 1, []string{"node not found"}},
		{"invalid json", []string{"cluster", "node", "show", "broken"}, 1, []string{"unexpected end"}},
		{"host is manager only", []string{"--host", "zone-a", "cluster", "health"}, 2, []string{"drop --host"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, out, errOut := api.run(srv, tc.args...)
			if code != tc.exit {
				t.Fatalf("exit = %d, want %d; stderr: %s", code, tc.exit, errOut)
			}
			if out != "" {
				t.Fatalf("error wrote data to stdout: %s", out)
			}
			requireContains(t, errOut, tc.contains...)
		})
	}
}
