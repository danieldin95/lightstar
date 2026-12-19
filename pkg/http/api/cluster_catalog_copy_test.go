package api

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/task"
)

func catalogCopyTaskWait(t *testing.T, id string) task.Task {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		item, ok := task.Get(id)
		if ok && (item.State == task.StateDone || item.State == task.StateFailed) {
			return item
		}
		time.Sleep(20 * time.Millisecond)
	}
	item, _ := task.Get(id)
	t.Fatalf("catalog copy task %s did not finish: %+v", id, item)
	return task.Task{}
}

func drainCapturedRequests(ch <-chan capturedRequest) []capturedRequest {
	out := make([]capturedRequest, 0, 16)
	for {
		select {
		case item := <-ch:
			out = append(out, item)
		case <-time.After(200 * time.Millisecond):
			return out
		}
	}
}

func catalogCopyRoutes(requests []capturedRequest) map[string]capturedRequest {
	out := make(map[string]capturedRequest, len(requests))
	for _, item := range requests {
		out[item.Method+" "+item.Path] = item
	}
	return out
}

type fakeNode struct {
	mu        sync.Mutex
	secrets   []schema.Secret
	images    []schema.Image
	templates []schema.Template
}

// TestClusterCatalogCopy replicates the three catalog resources to another
// node and proves a repeat run skips them instead of duplicating work.
func TestClusterCatalogCopy(t *testing.T) {
	password := v1Fixture(t)
	cluster := clusterApiFixture(t)
	task.Reset()

	source := fakeNode{
		secrets: []schema.Secret{{
			Name: "deploy-a", Type: "ssh_deploy_key",
			PublicKey:   "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIFake sync",
			Fingerprint: "SHA256:fake",
		}},
		images: []schema.Image{{
			Name: "img-a", Arch: "aarch64", Datastore: "ds1", File: "nested/img-a.raw",
			Format: "raw", Size: 9, Sha256: "abc", OsFamily: "linux", DefaultUser: "root",
		}},
		templates: []schema.Template{{
			Name: "tpl-a", Version: "v1", Image: "img-a", Arch: "aarch64", OsFamily: "linux",
			DefaultUser: "root", DefaultCpu: 2, DefaultMem: 2048,
		}},
	}
	var target fakeNode
	srcServer, srcCaptured := fakeFederationNode(t, map[string]http.HandlerFunc{
		"GET /api/v1/secret": func(w http.ResponseWriter, r *http.Request) {
			writeTestJSON(t, w, schema.ListSecret{Items: source.secrets, Total: len(source.secrets)})
		},
		"GET /api/v1/secret/deploy-a/private-key": func(w http.ResponseWriter, r *http.Request) {
			writeTestJSON(t, w, map[string]interface{}{
				"name": "deploy-a", "type": "ssh_deploy_key",
				"publicKey":   source.secrets[0].PublicKey,
				"fingerprint": source.secrets[0].Fingerprint,
				"privateKey":  "-----BEGIN OPENSSH PRIVATE KEY-----\nfake-key\n-----END OPENSSH PRIVATE KEY-----",
			})
		},
		"GET /api/v1/image": func(w http.ResponseWriter, r *http.Request) {
			writeTestJSON(t, w, schema.ListImage{Items: source.images, Total: len(source.images)})
		},
		"GET /api/v1/node/images/img-a/data": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = io.WriteString(w, "IMG-BYTES")
		},
		"GET /api/v1/template": func(w http.ResponseWriter, r *http.Request) {
			writeTestJSON(t, w, schema.ListTemplate{Items: source.templates, Total: len(source.templates)})
		},
	})
	tgtServer, tgtCaptured := fakeFederationNode(t, map[string]http.HandlerFunc{
		"GET /api/v1/secret": func(w http.ResponseWriter, r *http.Request) {
			target.mu.Lock()
			defer target.mu.Unlock()
			writeTestJSON(t, w, schema.ListSecret{Items: target.secrets, Total: len(target.secrets)})
		},
		"GET /api/v1/image": func(w http.ResponseWriter, r *http.Request) {
			target.mu.Lock()
			defer target.mu.Unlock()
			writeTestJSON(t, w, schema.ListImage{Items: target.images, Total: len(target.images)})
		},
		"GET /api/v1/template": func(w http.ResponseWriter, r *http.Request) {
			target.mu.Lock()
			defer target.mu.Unlock()
			writeTestJSON(t, w, schema.ListTemplate{Items: target.templates, Total: len(target.templates)})
		},
		"GET /api/v1/node/datastores": func(w http.ResponseWriter, r *http.Request) {
			writeTestJSON(t, w, schema.ListDataStore{Items: []schema.DataStore{{Name: "ds1", State: "running"}}})
		},
		"POST /api/v1/secret/import": func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			var req struct {
				Name, Type, PublicKey, PrivateKey string
			}
			if err := json.Unmarshal(body, &req); err != nil {
				t.Errorf("import secret body: %v", err)
			}
			target.mu.Lock()
			target.secrets = append(target.secrets, schema.Secret{Name: req.Name, Type: req.Type, PublicKey: req.PublicKey})
			target.mu.Unlock()
			w.WriteHeader(http.StatusCreated)
			writeTestJSON(t, w, schema.Secret{Name: req.Name, Type: req.Type})
		},
		"POST /api/v1/image/upload": func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			name := r.URL.Query().Get("name")
			target.mu.Lock()
			target.images = append(target.images, schema.Image{Name: name, Arch: r.URL.Query().Get("arch")})
			target.mu.Unlock()
			w.WriteHeader(http.StatusCreated)
			writeTestJSON(t, w, schema.Image{Name: name})
		},
		"POST /api/v1/template": func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			var tpl schema.Template
			if err := json.Unmarshal(body, &tpl); err != nil {
				t.Errorf("template body: %v", err)
			}
			target.mu.Lock()
			target.templates = append(target.templates, tpl)
			target.mu.Unlock()
			w.WriteHeader(http.StatusCreated)
			writeTestJSON(t, w, tpl)
		},
	})
	injectNode(t, cluster, schema.ClusterNode{
		Name: "node-src", URL: srcServer.URL, Token: "lst_src",
		Status: schema.NodeStatus{State: schema.NodeStateReady},
	})
	injectNode(t, cluster, schema.ClusterNode{
		Name: "node-dst", URL: tgtServer.URL, Token: "lst_dst",
		Status: schema.NodeStatus{State: schema.NodeStateReady},
	})
	router := federationRouter()
	call := func(body string) *http.Response {
		w := serveAPI(router, basicRequest(http.MethodPost,
			"http://lightstar/api/v1/cluster/catalog/copy", "admin", password, body))
		return w.Result()
	}

	resp := call(`{"source":"node-src","target":"node-dst"}`)
	if resp.StatusCode != http.StatusAccepted {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("copy = %d %s", resp.StatusCode, body)
	}
	var accepted clusterCatalogCopyResponse
	if err := json.NewDecoder(resp.Body).Decode(&accepted); err != nil {
		t.Fatal(err)
	}
	item := catalogCopyTaskWait(t, accepted.TaskID)
	if item.State != task.StateDone || item.Progress != 100 || item.Stage != "done" {
		t.Fatalf("task = %+v", item)
	}
	want := []string{"secret/deploy-a: created", "image/img-a: created", "template/tpl-a: created"}
	for _, line := range want {
		if !strings.Contains(strings.Join(item.Items, "\n"), line) {
			t.Fatalf("task items = %v, want %q", item.Items, line)
		}
	}
	srcCalls := catalogCopyRoutes(drainCapturedRequests(srcCaptured))
	if _, ok := srcCalls["GET /api/v1/secret/deploy-a/private-key"]; !ok {
		t.Fatalf("source requests = %+v", srcCalls)
	}
	if _, ok := srcCalls["GET /api/v1/node/images/img-a/data"]; !ok {
		t.Fatalf("source image data was not read: %+v", srcCalls)
	}
	tgtCalls := drainCapturedRequests(tgtCaptured)
	tgt := catalogCopyRoutes(tgtCalls)
	if captured, ok := tgt["POST /api/v1/secret/import"]; !ok ||
		!strings.Contains(captured.Body, "BEGIN OPENSSH PRIVATE KEY") ||
		!strings.Contains(captured.Body, "deploy-a") {
		t.Fatalf("target secret import = %+v", tgt["POST /api/v1/secret/import"])
	}
	if captured, ok := tgt["POST /api/v1/image/upload"]; !ok ||
		!strings.Contains(captured.RawQuery, "name=img-a") ||
		!strings.Contains(captured.RawQuery, "datastore=ds1") ||
		!strings.Contains(captured.RawQuery, "arch=aarch64") ||
		!strings.Contains(captured.RawQuery, "file=img-a.raw") ||
		!strings.Contains(captured.ContentType, "multipart/form-data") ||
		!strings.Contains(captured.Body, "IMG-BYTES") {
		t.Fatalf("target image upload = %+v", tgt["POST /api/v1/image/upload"])
	}
	if captured, ok := tgt["POST /api/v1/template"]; !ok ||
		!strings.Contains(captured.Body, `"arch":"aarch64"`) ||
		!strings.Contains(captured.Body, `"name":"tpl-a"`) ||
		!strings.Contains(captured.Body, `"image":"img-a"`) {
		t.Fatalf("target template create = %+v", tgt["POST /api/v1/template"])
	}

	// A second run is a no-op: the target now knows all three names.
	resp = call(`{"source":"node-src","target":"node-dst"}`)
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("second copy = %d", resp.StatusCode)
	}
	if err := json.NewDecoder(resp.Body).Decode(&accepted); err != nil {
		t.Fatal(err)
	}
	item = catalogCopyTaskWait(t, accepted.TaskID)
	if item.State != task.StateDone {
		t.Fatalf("second task = %+v", item)
	}
	for _, line := range []string{"secret/deploy-a: skipped", "image/img-a: skipped", "template/tpl-a: skipped"} {
		if !strings.Contains(strings.Join(item.Items, "\n"), line) {
			t.Fatalf("second task items = %v, want %q", item.Items, line)
		}
	}
	for _, request := range drainCapturedRequests(tgtCaptured) {
		if request.Method != http.MethodGet {
			t.Fatalf("second copy wrote to the target: %+v", request)
		}
	}
	target.mu.Lock()
	target.images[0].Arch = "x86_64"
	target.templates[0].Arch = "x86_64"
	target.mu.Unlock()
	resp = call(`{"source":"node-src","target":"node-dst"}`)
	if err := json.NewDecoder(resp.Body).Decode(&accepted); err != nil {
		t.Fatal(err)
	}
	item = catalogCopyTaskWait(t, accepted.TaskID)
	if item.State != task.StateFailed || strings.Count(strings.Join(item.Items, "\n"), "target architecture x86_64 differs from source aarch64") != 2 {
		t.Fatalf("conflicting image and template = %+v", item)
	}
}

func TestClusterCatalogCopyValidation(t *testing.T) {
	password := v1Fixture(t)
	cluster := clusterApiFixture(t)
	source, _ := fakeFederationNode(t, map[string]http.HandlerFunc{})
	injectNode(t, cluster, schema.ClusterNode{
		Name: "node-src", URL: source.URL, Token: "lst_src",
		Status: schema.NodeStatus{State: schema.NodeStateReady},
	})
	injectNode(t, cluster, schema.ClusterNode{
		Name: "node-dst", URL: source.URL, Token: "lst_dst",
		Status: schema.NodeStatus{State: schema.NodeStateReady},
	})
	router := federationRouter()
	cases := []struct {
		name   string
		user   string
		pass   string
		body   string
		status int
		code   string
	}{
		{"same node", "admin", password, `{"source":"node-src","target":"node-src"}`, http.StatusConflict, "source_equals_target"},
		{"missing source", "admin", password, `{"source":"nope","target":"node-dst"}`, http.StatusNotFound, "node_not_found"},
		{"bad resource", "admin", password, `{"source":"node-src","target":"node-dst","resources":["volumes"]}`, http.StatusUnprocessableEntity, "invalid_resources"},
		// A manager guest password session now reaches owner-scoped catalog
		// copy validation; an unknown resource kind is rejected by the handler.
		{"guest", "bob", "bob-secret", `{"source":"node-src","target":"node-dst","resources":["volumes"]}`, http.StatusUnprocessableEntity, "invalid_resources"},
	}
	for _, c := range cases {
		w := serveAPI(router, basicRequest(http.MethodPost,
			"http://lightstar/api/v1/cluster/catalog/copy", c.user, c.pass, c.body))
		if w.Code != c.status {
			t.Fatalf("%s = %d %s", c.name, w.Code, w.Body.String())
		}
		if code := decodeError(t, w.Body.String()).Error.Code; code != c.code {
			t.Fatalf("%s code = %q, want %q", c.name, code, c.code)
		}
	}
}

// TestClusterCatalogCopyMultiSourceTask proves a selection that spans source
// nodes becomes one manager task: both sources are copied inside the same
// ct- task, one group at a time, and every item line carries its source node.
func TestClusterCatalogCopyMultiSourceTask(t *testing.T) {
	password := v1Fixture(t)
	cluster := clusterApiFixture(t)
	task.Reset()

	sourceA, _ := fakeFederationNode(t, map[string]http.HandlerFunc{
		"GET /api/v1/secret": func(w http.ResponseWriter, r *http.Request) {
			writeTestJSON(t, w, schema.ListSecret{Items: []schema.Secret{{
				Name: "key-a", Type: "ssh_deploy_key", PublicKey: "ssh-ed25519 AAAA key-a",
			}}, Total: 1})
		},
		"GET /api/v1/secret/key-a/private-key": func(w http.ResponseWriter, r *http.Request) {
			writeTestJSON(t, w, map[string]interface{}{
				"name": "key-a", "type": "ssh_deploy_key", "publicKey": "ssh-ed25519 AAAA key-a",
				"privateKey": "-----BEGIN OPENSSH PRIVATE KEY-----\nmulti\n-----END OPENSSH PRIVATE KEY-----",
			})
		},
		// The merged group also asks for templates; an empty list is a no-op.
		"GET /api/v1/template": func(w http.ResponseWriter, r *http.Request) {
			writeTestJSON(t, w, schema.ListTemplate{})
		},
	})
	sourceB, _ := fakeFederationNode(t, map[string]http.HandlerFunc{
		"GET /api/v1/template": func(w http.ResponseWriter, r *http.Request) {
			writeTestJSON(t, w, schema.ListTemplate{Items: []schema.Template{{
				Name: "tpl-b", Image: "img-b", OsFamily: "linux", DefaultCpu: 2, DefaultMem: 2048,
			}}, Total: 1})
		},
	})
	target, targetCaptured := fakeFederationNode(t, map[string]http.HandlerFunc{
		"GET /api/v1/secret": func(w http.ResponseWriter, r *http.Request) {
			writeTestJSON(t, w, schema.ListSecret{})
		},
		"GET /api/v1/image": func(w http.ResponseWriter, r *http.Request) {
			writeTestJSON(t, w, schema.ListImage{})
		},
		"GET /api/v1/template": func(w http.ResponseWriter, r *http.Request) {
			writeTestJSON(t, w, schema.ListTemplate{})
		},
		"POST /api/v1/secret/import": func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusCreated)
			writeTestJSON(t, w, schema.Secret{})
		},
		"POST /api/v1/template": func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusCreated)
			writeTestJSON(t, w, schema.Template{})
		},
	})
	for name, server := range map[string]string{
		"node-a": sourceA.URL, "node-b": sourceB.URL, "node-dst": target.URL,
	} {
		injectNode(t, cluster, schema.ClusterNode{
			Name: name, URL: server, Token: "lst_" + name,
			Status: schema.NodeStatus{State: schema.NodeStateReady},
		})
	}
	router := federationRouter()
	// node-a is listed twice: the manager merges the groups of one source so a
	// node is walked once, keeping the first-seen source order.
	body := `{"target":"node-dst","groups":[
		{"source":"node-a","resources":["secrets"],"names":{"secrets":["key-a"]}},
		{"source":"node-b","resources":["templates"],"names":{"templates":["tpl-b"]}},
		{"source":"node-a","resources":["templates"]}]}`
	resp := serveAPI(router, basicRequest(http.MethodPost,
		"http://lightstar/api/v1/cluster/catalog/copy", "admin", password, body)).Result()
	if resp.StatusCode != http.StatusAccepted {
		payload, _ := io.ReadAll(resp.Body)
		t.Fatalf("multi-source copy = %d %s", resp.StatusCode, payload)
	}
	var accepted clusterCatalogCopyResponse
	if err := json.NewDecoder(resp.Body).Decode(&accepted); err != nil {
		t.Fatal(err)
	}
	if strings.Join(accepted.Sources, ",") != "node-a,node-b" || accepted.Source != "" ||
		accepted.Target != "node-dst" || accepted.State != task.StatePending {
		t.Fatalf("accepted = %+v", accepted)
	}
	item := catalogCopyTaskWait(t, accepted.TaskID)
	if item.State != task.StateDone || item.Progress != 100 || item.Stage != "done" {
		t.Fatalf("task = %+v", item)
	}
	if item.Target != "node-a, node-b -> node-dst" {
		t.Fatalf("task target = %q", item.Target)
	}
	want := []string{"node-a/secret/key-a: created", "node-b/template/tpl-b: created"}
	if strings.Join(item.Items, "|") != strings.Join(want, "|") {
		t.Fatalf("task items = %v, want %v", item.Items, want)
	}
	// Both groups wrote to the same target inside the one task.
	writes := 0
	for _, request := range drainCapturedRequests(targetCaptured) {
		if request.Method == http.MethodPost {
			writes++
		}
	}
	if writes != 2 {
		t.Fatalf("target writes = %d, want 2", writes)
	}
}

func TestClusterCatalogCopyGroupValidation(t *testing.T) {
	password := v1Fixture(t)
	cluster := clusterApiFixture(t)
	source, _ := fakeFederationNode(t, map[string]http.HandlerFunc{})
	injectNode(t, cluster, schema.ClusterNode{
		Name: "node-src", URL: source.URL, Token: "lst_src",
		Status: schema.NodeStatus{State: schema.NodeStateReady},
	})
	injectNode(t, cluster, schema.ClusterNode{
		Name: "node-dst", URL: source.URL, Token: "lst_dst",
		Status: schema.NodeStatus{State: schema.NodeStateReady},
	})
	router := federationRouter()
	cases := []struct {
		name   string
		body   string
		status int
		code   string
	}{
		{"group on the target", `{"target":"node-src","groups":[{"source":"node-src"}]}`,
			http.StatusConflict, "source_equals_target"},
		{"group without source", `{"target":"node-dst","groups":[{"resources":["images"]}]}`,
			http.StatusUnprocessableEntity, "invalid_node"},
		{"no source at all", `{"target":"node-dst"}`,
			http.StatusUnprocessableEntity, "invalid_node"},
		{"unknown group source", `{"target":"node-dst","groups":[{"source":"nope"}]}`,
			http.StatusNotFound, "node_not_found"},
		{"bad group resource", `{"target":"node-dst","groups":[{"source":"node-src","resources":["volumes"]}]}`,
			http.StatusUnprocessableEntity, "invalid_resources"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := serveAPI(router, basicRequest(http.MethodPost,
				"http://lightstar/api/v1/cluster/catalog/copy", "admin", password, c.body))
			if w.Code != c.status {
				t.Fatalf("%s = %d %s", c.name, w.Code, w.Body.String())
			}
			if code := decodeError(t, w.Body.String()).Error.Code; code != c.code {
				t.Fatalf("%s code = %q, want %q", c.name, code, c.code)
			}
		})
	}
}
