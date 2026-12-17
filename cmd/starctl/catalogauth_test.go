package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunCatalogAuth(t *testing.T) {
	dir := t.TempDir()
	authFile := filepath.Join(dir, "auth.json")
	codexAuth := `{"auth_mode":"apikey","OPENAI_API_KEY":"sk-codex-test"}`
	if err := os.WriteFile(authFile, []byte(codexAuth), 0600); err != nil {
		t.Fatal(err)
	}
	status := `{"active":"deepseek","codex":{"configured":true,"updatedAt":"2026-01-01T00:00:00Z","baseUrl":"https://api.openai.com/v1","model":"gpt-6.2-sol","reasoningEffort":"xhigh","authMode":"apikey"},"deepseek":{"configured":true,"updatedAt":"2026-01-01T00:00:00Z","baseUrl":"https://api.deepseek.com/","model":"deepseek-v4-pro","reasoningEffort":"max"},"codexLb":{"configured":true,"updatedAt":"2026-01-01T00:00:00Z","baseUrl":"http://codex.easystack.cn:2455/backend-api/codex","model":"gpt-6.2-sol","reasoningEffort":"xhigh"}}`
	type codexRequest struct {
		Content         string `json:"content"`
		APIKey          string `json:"apiKey"`
		AuthMode        string `json:"authMode"`
		BaseURL         string `json:"baseUrl"`
		Model           string `json:"model"`
		ReasoningEffort string `json:"reasoningEffort"`
	}
	type keyRequest struct {
		APIKey          string `json:"apiKey"`
		BaseURL         string `json:"baseUrl"`
		Model           string `json:"model"`
		ReasoningEffort string `json:"reasoningEffort"`
	}
	var codexRequests []codexRequest
	var deepseekSet keyRequest
	var codexLBSet keyRequest
	activeSet := ""
	var deleted []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer lst_test" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "GET" && r.URL.Path == "/api/v1/catalog/auth":
			_, _ = w.Write([]byte(status))
		case r.Method == "PUT" && r.URL.Path == "/api/v1/catalog/auth/codex":
			body, _ := io.ReadAll(r.Body)
			var req codexRequest
			_ = json.Unmarshal(body, &req)
			codexRequests = append(codexRequests, req)
			_, _ = w.Write([]byte(status))
		case r.Method == "PUT" && r.URL.Path == "/api/v1/catalog/auth/deepseek":
			body, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(body, &deepseekSet)
			_, _ = w.Write([]byte(status))
		case r.Method == "PUT" && r.URL.Path == "/api/v1/catalog/auth/codex-lb":
			body, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(body, &codexLBSet)
			_, _ = w.Write([]byte(status))
		case r.Method == "PUT" && r.URL.Path == "/api/v1/catalog/auth/active":
			body, _ := io.ReadAll(r.Body)
			var req struct {
				Provider string `json:"provider"`
			}
			_ = json.Unmarshal(body, &req)
			activeSet = req.Provider
			_, _ = w.Write([]byte(status))
		case r.Method == "DELETE" && strings.HasPrefix(r.URL.Path, "/api/v1/catalog/auth/"):
			deleted = append(deleted, strings.TrimPrefix(r.URL.Path, "/api/v1/catalog/auth/"))
			_, _ = w.Write([]byte(status))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cases := [][]string{
		{"--url", srv.URL, "--token", "lst_test", "catalog", "auth", "show"},
		{"--url", srv.URL, "--token", "lst_test", "catalog", "auth", "set-codex", "--file", authFile},
		{"--url", srv.URL, "--token", "lst_test", "catalog", "auth", "set-codex",
			"--auth-mode", "apikey", "--api-key", "sk-codex-api",
			"--base-url", "https://api.example/v1", "--model", "gpt-6.2-sol", "--reasoning-effort", "xhigh"},
		{"--url", srv.URL, "--token", "lst_test", "catalog", "auth", "set-deepseek",
			"--api-key", "sk-deepseek-test", "--base-url", "https://ds.example/v1",
			"--model", "deepseek-v4-pro", "--reasoning-effort", "max"},
		{"--url", srv.URL, "--token", "lst_test", "catalog", "auth", "set-codex-lb",
			"--api-key", "sk-clb-test", "--base-url", "http://clb.example/backend-api/codex",
			"--model", "gpt-6.2-sol", "--reasoning-effort", "xhigh"},
		{"--url", srv.URL, "--token", "lst_test", "catalog", "auth", "use", "deepseek"},
		{"--url", srv.URL, "--token", "lst_test", "catalog", "auth", "clear", "codex"},
		{"--url", srv.URL, "--token", "lst_test", "catalog", "auth", "clear", "codex-lb"},
	}
	for _, args := range cases {
		if code := run(args); code != 0 {
			t.Fatalf("%v exit = %d", args, code)
		}
	}
	if len(codexRequests) != 2 {
		t.Fatalf("codex requests = %+v", codexRequests)
	}
	if codexRequests[0].AuthMode != "authjson" || codexRequests[0].Content != codexAuth {
		t.Fatalf("auth.json codex request = %+v", codexRequests[0])
	}
	if got := codexRequests[1]; got.AuthMode != "apikey" || got.APIKey != "sk-codex-api" ||
		got.BaseURL != "https://api.example/v1" || got.Model != "gpt-6.2-sol" ||
		got.ReasoningEffort != "xhigh" {
		t.Fatalf("API-key codex request = %+v", got)
	}
	if deepseekSet.APIKey != "sk-deepseek-test" || deepseekSet.BaseURL != "https://ds.example/v1" ||
		deepseekSet.Model != "deepseek-v4-pro" || deepseekSet.ReasoningEffort != "max" {
		t.Fatalf("set deepseek = %+v", deepseekSet)
	}
	if codexLBSet.APIKey != "sk-clb-test" || codexLBSet.BaseURL != "http://clb.example/backend-api/codex" ||
		codexLBSet.Model != "gpt-6.2-sol" || codexLBSet.ReasoningEffort != "xhigh" {
		t.Fatalf("set codex-lb = %+v", codexLBSet)
	}
	if activeSet != "deepseek" {
		t.Fatalf("active provider = %q", activeSet)
	}
	if len(deleted) != 2 || deleted[0] != "codex" || deleted[1] != "codex-lb" {
		t.Fatalf("deleted = %v", deleted)
	}
}
