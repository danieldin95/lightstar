package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestRunTaskCommands(t *testing.T) {
	const detail = `{"id":"t-1","op":"instance.batch","user":"bob","state":"failed","progress":50,"items":["vm-1"],"error":"second guest failed","createdAt":"2026-01-01T00:00:00Z","finishedAt":"2026-01-01T00:00:01Z"}`
	for _, tc := range []struct {
		name       string
		args       []string
		path, body string
		status     int
		exit       int
		contains   []string
		json       bool
	}{
		{"show text", []string{"task", "show", "t-1"}, "/api/v1/task/t-1", detail, 200, 0, []string{"t-1", "instance.batch", "bob", "failed (50%)", "vm-1", "second guest failed", "2026-01-01T00:00:01Z"}, false},
		{"show JSON", []string{"--json", "task", "show", "t-1"}, "/api/v1/task/t-1", detail, 200, 0, nil, true},
		{"environment task", []string{"task", "show", "t-env"}, "/api/v1/task/t-env", `{"id":"t-env","op":"environment.create","target":"app-env","stage":"preflight","state":"failed","progress":10,"error":"Permission denied (publickey)","errorCode":"project_unreachable"}`, 200, 0, []string{"environment.create", "app-env", "preflight", "project_unreachable", "Permission denied (publickey)"}, false},
		{"list text", []string{"task", "list"}, "/api/v1/task", `{"items":[` + detail + `],"total":1}`, 200, 0, []string{"ID", "OP", "STATE", "PROGRESS", "t-1", "instance.batch", "failed", "50%"}, false},
		{"list JSON", []string{"--json", "task", "list"}, "/api/v1/task", `{"items":[` + detail + `],"total":1}`, 200, 0, nil, true},
		{"empty list", []string{"task", "list"}, "/api/v1/task", `{"items":[],"total":0}`, 200, 0, []string{"ID", "PROGRESS"}, false},
		{"delete text", []string{"task", "delete", "t-1"}, "/api/v1/task/t-1", `{"message":"deleted"}`, 200, 0, []string{"deleted task t-1"}, false},
		{"delete JSON", []string{"--json", "task", "delete", "t-1"}, "/api/v1/task/t-1", `{"message":"deleted"}`, 200, 0, nil, true},
		{"delete active", []string{"task", "delete", "t-1"}, "/api/v1/task/t-1", `{"error":{"code":"task_active","message":"only completed or failed tasks can be deleted"}}`, 409, 1, []string{"only completed or failed"}, false},
		{"delete missing id", []string{"task", "delete"}, "", "", 0, 2, []string{"usage:"}, false},
		{"delete extra argument", []string{"task", "delete", "t-1", "extra"}, "", "", 0, 2, []string{"usage:"}, false},
		{"not found", []string{"task", "show", "missing"}, "/api/v1/task/missing", `{"error":{"code":"not_found","message":"task not found"}}`, 404, 1, []string{"task not found"}, false},
		{"forbidden", []string{"task", "show", "t-1"}, "/api/v1/task/t-1", `{"error":{"code":"forbidden","message":"task belongs to another user"}}`, 403, 1, []string{"task belongs to another user"}, false},
		{"invalid response", []string{"task", "list"}, "/api/v1/task", `{`, 200, 1, []string{"unexpected end"}, false},
		{"missing subcommand", []string{"task"}, "", "", 0, 2, []string{"usage:"}, false},
		{"missing id", []string{"task", "show"}, "", "", 0, 2, []string{"usage:"}, false},
		{"extra show argument", []string{"task", "show", "t-1", "extra"}, "", "", 0, 2, []string{"usage:"}, false},
		{"unknown subcommand", []string{"task", "unknown"}, "", "", 0, 2, []string{"unknown task command"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				method := http.MethodGet
				if strings.Contains(strings.Join(tc.args, " "), "task delete") {
					method = http.MethodDelete
				}
				if r.Method != method || r.URL.Path != tc.path || r.Header.Get("Authorization") != "Bearer lst_test" {
					t.Errorf("unexpected request: %s %s, auth=%q", r.Method, r.URL.Path, r.Header.Get("Authorization"))
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			stdout, stderr := os.Stdout, os.Stderr
			out, err := os.CreateTemp(t.TempDir(), "stdout")
			if err != nil {
				t.Fatal(err)
			}
			defer out.Close()
			errOut, err := os.CreateTemp(t.TempDir(), "stderr")
			if err != nil {
				t.Fatal(err)
			}
			defer errOut.Close()
			t.Cleanup(func() { os.Stdout, os.Stderr = stdout, stderr })
			os.Stdout, os.Stderr = out, errOut
			args := append([]string{"--url", srv.URL, "--token", "lst_test"}, tc.args...)
			code := run(args)
			os.Stdout, os.Stderr = stdout, stderr
			output, err := os.ReadFile(out.Name())
			if err != nil {
				t.Fatal(err)
			}
			diagnostic, err := os.ReadFile(errOut.Name())
			if err != nil {
				t.Fatal(err)
			}
			if code != tc.exit {
				t.Fatalf("exit = %d, want %d; stderr: %s", code, tc.exit, diagnostic)
			}
			wantCalls := 1
			if tc.path == "" {
				wantCalls = 0
			}
			if calls != wantCalls {
				t.Fatalf("HTTP calls = %d, want %d", calls, wantCalls)
			}
			check := string(output)
			if tc.exit != 0 {
				if len(output) != 0 {
					t.Fatalf("error wrote data to stdout: %s", output)
				}
				check = string(diagnostic)
			} else if len(diagnostic) != 0 {
				t.Fatalf("success wrote to stderr: %s", diagnostic)
			}
			for _, value := range tc.contains {
				if !strings.Contains(check, value) {
					t.Errorf("output %q does not contain %q", check, value)
				}
			}
			if tc.json && (!json.Valid(output) || strings.TrimSpace(string(output)) != tc.body) {
				t.Fatalf("JSON output = %s, want %s", output, tc.body)
			}
		})
	}
}
