package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRunGuestSSHAndPortMap(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer lst_test" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/instance/ci-1/ssh/address":
			_, _ = w.Write([]byte(`{"manual":true,"ip":"192.168.50.10","port":2222,"user":"dev"}`))
		case "/api/v1/instance/ci-1/ssh":
			_, _ = w.Write([]byte(`{"name":"ci-1","uuid":"uuid-1","state":"running","ready":true,"ip":"10.0.0.12","user":"ubuntu","port":22,"command":"ssh ubuntu@10.0.0.12","webssh":"/static/sshy/index.html?target=10.0.0.12%3A22"}`))
		case "/api/v1/instance/ci-1/portmap":
			_, _ = w.Write([]byte(`{"items":[{"id":"pm-1","connectHost":"127.0.0.1","hostPort":9000,"guestPort":22,"url":"tcp://127.0.0.1:9000","command":"ssh -p 9000 <user>@127.0.0.1"}],"total":1}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	for _, args := range [][]string{
		{"--url", srv.URL, "--token", "lst_test", "guest", "ssh", "ci-1"},
		{"--url", srv.URL, "--token", "lst_test", "guest", "portmap", "list", "ci-1"},
		{"--url", srv.URL, "--token", "lst_test", "guest", "address", "set", "ci-1", "--host", "192.168.50.10", "--port", "2222", "--user", "dev"},
		{"--url", srv.URL, "--token", "lst_test", "guest", "address", "show", "ci-1"},
		{"--url", srv.URL, "--token", "lst_test", "guest", "address", "clear", "ci-1"},
	} {
		if code := run(args); code != 0 {
			t.Fatalf("%v exit = %d", args, code)
		}
	}
}
