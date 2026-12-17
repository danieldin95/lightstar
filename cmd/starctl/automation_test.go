package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestGuestCreateImageArchitecture(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body guestCreate
		if r.URL.Path != "/api/v1/instance" || json.NewDecoder(r.Body).Decode(&body) != nil ||
			body.Image != "ubuntu-arm" || body.Arch != "arm64" || len(body.Disks) != 0 {
			t.Errorf("create request %s = %+v", r.URL.Path, body)
		}
		_, _ = w.Write([]byte(`{"name":"vm"}`))
	}))
	defer srv.Close()
	if code := run([]string{"--url", srv.URL, "--token", "lst_test", "--json", "guest", "create", "vm", "--image", "ubuntu-arm", "--arch", "arm64"}); code != 0 {
		t.Fatalf("guest create exit = %d", code)
	}
}

func TestTokenClientSendsBearerWithoutLogin(t *testing.T) {
	var gotAuth string
	var loginCalls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/ui/login" {
			loginCalls++
		}
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	}))
	defer srv.Close()

	c := NewClient(srv.URL, "admin", "", true, 2*time.Second)
	c.Token = "lst_test"
	if _, err := c.Get("/api/v1/health"); err != nil {
		t.Fatal(err)
	}
	if gotAuth != "Bearer lst_test" {
		t.Fatalf("authorization header = %q", gotAuth)
	}
	if loginCalls != 0 {
		t.Fatalf("token client performed %d logins", loginCalls)
	}
}

func TestRunTokenListWithToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer lst_test" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"items":[{"id":"t1","name":"ci","scopes":["instance:rw"]}],"total":1}`))
	}))
	defer srv.Close()

	if code := run([]string{"--url", srv.URL, "--token", "lst_test", "--json", "token", "list"}); code != 0 {
		t.Fatalf("token list exit = %d", code)
	}
	if code := run([]string{"--url", srv.URL, "--token", "lst_test", "task", "show"}); code != 2 {
		t.Fatalf("task show without id exit = %d", code)
	}
}

func TestRunTokenWhoami(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/token/self" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer lst_test" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"name":"ci","user":"admin","scopes":["instance:rw","secret:r"],"expires":"2026-12-10T00:00:00Z"}`))
	}))
	defer srv.Close()

	if code := run([]string{"--url", srv.URL, "--token", "lst_test", "token", "whoami"}); code != 0 {
		t.Fatalf("token whoami exit = %d", code)
	}
	if code := run([]string{"--url", srv.URL, "--token", "lst_test", "--json", "token", "whoami"}); code != 0 {
		t.Fatalf("token whoami --json exit = %d", code)
	}
}

func TestRunImagePreflight(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/image/preflight" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"reachable":false,"status":0,"error":"connection refused"}`))
	}))
	defer srv.Close()
	if code := run([]string{"--url", srv.URL, "--token", "lst_test", "image", "preflight",
		"--url", "http://127.0.0.1:1/x.raw"}); code != 1 {
		t.Fatalf("unreachable preflight exit = %d", code)
	}
}

func TestRunImageDownloadWait(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/v1/image/download" && r.Method == "POST":
			var body map[string]string
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body["arch"] != "arm64" {
				t.Errorf("download request = %+v, %v", body, err)
			}
			_, _ = w.Write([]byte(`{"taskId":"t1","name":"dl","state":"running"}`))
		case r.URL.Path == "/api/v1/task/t1":
			_, _ = w.Write([]byte(`{"id":"t1","state":"done","progress":100}`))
		case r.URL.Path == "/api/v1/image/dl":
			_, _ = w.Write([]byte(`{"name":"dl","datastore":"ds","file":"dl.raw","format":"raw","size":10}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	if code := run([]string{"--url", srv.URL, "--token", "lst_test", "image", "download",
		"dl", "--arch", "arm64", "--url", "http://127.0.0.1:1/dl.raw", "--datastore", "ds", "--wait"}); code != 0 {
		t.Fatalf("download wait exit = %d", code)
	}
}

func TestRunCatalogListWithToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer lst_test" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/image":
			_, _ = w.Write([]byte(`{"items":[{"name":"ubuntu-24.04","format":"qcow2","size":1024}],"total":1}`))
		case "/api/v1/template":
			_, _ = w.Write([]byte(`{"items":[{"name":"ubuntu","image":"ubuntu-24.04","defaultCpu":2}],"total":1}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	for _, args := range [][]string{
		{"--url", srv.URL, "--token", "lst_test", "--json", "image", "list"},
		{"--url", srv.URL, "--token", "lst_test", "--json", "template", "list"},
	} {
		if code := run(args); code != 0 {
			t.Fatalf("%v exit = %d", args, code)
		}
	}
}

func TestRunImageExport(t *testing.T) {
	var body map[string]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer lst_test" || r.Method != http.MethodPost ||
			r.URL.Path != "/api/v1/instance/golden-vm/export" {
			http.NotFound(w, r)
			return
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"name":"golden","datastore":"datastore@01","file":"golden.qcow2","format":"qcow2","size":1024}`))
	}))
	defer srv.Close()

	code := run([]string{"--url", srv.URL, "--token", "lst_test", "image", "export", "golden",
		"--guest", "golden-vm", "--datastore", "datastore@01", "--file", "golden.qcow2",
		"--disk", "vda", "--os-family", "ubuntu", "--user", "ubuntu"})
	if code != 0 {
		t.Fatalf("image export exit = %d", code)
	}
	if body["name"] != "golden" || body["disk"] != "vda" || body["datastore"] != "datastore@01" ||
		body["file"] != "golden.qcow2" || body["osFamily"] != "ubuntu" || body["defaultUser"] != "ubuntu" {
		t.Fatalf("export body = %+v", body)
	}
	if code := run([]string{"--url", srv.URL, "--token", "lst_test", "image", "export", "golden"}); code != 2 {
		t.Fatalf("image export without guest exit = %d", code)
	}
}

func TestRunGuestWait(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer lst_test" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if r.URL.Path != "/api/v1/instance/ci-1/status" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"state":"running","ready":true,"ip":"10.0.0.5","guestAgent":"ok","ssh":{"port":22,"reachable":true}}`))
	}))
	defer srv.Close()

	code := run([]string{"--url", srv.URL, "--token", "lst_test", "--json",
		"guest", "wait", "ci-1", "--timeout", "5", "--interval", "1"})
	if code != 0 {
		t.Fatalf("guest wait exit = %d", code)
	}
}
