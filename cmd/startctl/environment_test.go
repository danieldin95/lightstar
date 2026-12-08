package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRunSecretAndEnvironment(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer lst_test" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "POST" && r.URL.Path == "/api/v1/secret":
			_, _ = w.Write([]byte(`{"name":"gh-deploy","type":"ssh_deploy_key","publicKey":"ssh-ed25519 AAAA","fingerprint":"SHA256:x"}`))
		case r.URL.Path == "/api/v1/secret":
			_, _ = w.Write([]byte(`{"items":[{"name":"gh-deploy","type":"ssh_deploy_key","fingerprint":"SHA256:x"}],"total":1}`))
		case r.URL.Path == "/api/v1/environment":
			_, _ = w.Write([]byte(`{"items":[{"name":"app","image":"ubuntu-24.04","project":{"url":"git@x:y.git"},"instanceName":"app","owner":"admin"}],"total":1}`))
		case r.URL.Path == "/api/v1/environment/app":
			_, _ = w.Write([]byte(`{"environment":{"name":"app","image":"ubuntu-24.04","instanceName":"app","owner":"admin","project":{"url":"git@x:y.git"}},"ssh":{"state":"running","ready":true,"ip":"10.0.0.12","user":"ubuntu"}}`))
		case r.URL.Path == "/api/v1/environment/app/ssh":
			_, _ = w.Write([]byte(`{"state":"running","ready":true,"ip":"10.0.0.12","user":"ubuntu","command":"ssh ubuntu@10.0.0.12","webssh":"/static/sshy/index.html?target=10.0.0.12%3A22"}`))
		case r.URL.Path == "/api/v1/environment/app/log":
			_, _ = w.Write([]byte(`{"name":"app","bootstrap":{"stage":"post-create","state":"done","exitCode":0},"log":"== lightstar bootstrap start\nmake setup\n"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cases := [][]string{
		{"--url", srv.URL, "--token", "lst_test", "secret", "create", "gh-deploy"},
		{"--url", srv.URL, "--token", "lst_test", "secret", "list"},
		{"--url", srv.URL, "--token", "lst_test", "environment", "list"},
		{"--url", srv.URL, "--token", "lst_test", "environment", "show", "app"},
		{"--url", srv.URL, "--token", "lst_test", "environment", "ssh", "app"},
		{"--url", srv.URL, "--token", "lst_test", "environment", "log", "app"},
		{"--url", srv.URL, "--token", "lst_test", "environment", "log", "app", "--follow"},
	}
	for _, args := range cases {
		if code := run(args); code != 0 {
			t.Fatalf("%v exit = %d", args, code)
		}
	}
}

// A failed post-create command must be visible to CI through the exit code.
func TestRunEnvironmentLogFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/v1/environment/app/log":
			_, _ = w.Write([]byte(`{"name":"app","bootstrap":{"stage":"post-create","state":"failed","exitCode":2},"log":"make: *** No rule to make target 'setup'\n"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	if code := run([]string{"--url", srv.URL, "--token", "lst_test", "environment", "log", "app"}); code == 0 {
		t.Fatal("failed bootstrap log returned exit code 0")
	}
}
