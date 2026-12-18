package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
)

func catalogAuthAPIFixture(t *testing.T) {
	t.Helper()
	old := service.SERVICE.CatalogAuths
	t.Cleanup(func() { service.SERVICE.CatalogAuths = old })
	dir := t.TempDir()
	store := &service.CatalogAuths{}
	if err := store.Load(filepath.Join(dir, "catalog.json"), filepath.Join(dir, "catalog.key")); err != nil {
		t.Fatal(err)
	}
	service.SERVICE.CatalogAuths = store
}

func decodeCatalogStatus(t *testing.T, raw []byte) schema.CatalogAuthStatus {
	t.Helper()
	var status schema.CatalogAuthStatus
	if err := json.Unmarshal(raw, &status); err != nil {
		t.Fatal(err)
	}
	return status
}

func TestCatalogAuthAPIStoresWriteOnlySecrets(t *testing.T) {
	password := v1Fixture(t)
	catalogAuthAPIFixture(t)
	router := v1Router()
	writer := createToken(t, router, password, `{"name":"catalog","scopes":["secret:r","secret:rw"]}`)
	call := func(token, method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "http://lightstar"+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}

	w := call(writer.Token, "GET", "/api/v1/catalog/auth", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status: %d %s", w.Code, w.Body.String())
	}
	status := decodeCatalogStatus(t, w.Body.Bytes())
	if status.Codex.Configured || status.DeepSeek.Configured || status.CodexLB.Configured || status.Active != "" {
		t.Fatalf("empty status = %+v", status)
	}

	// All three providers can stay configured; the first one saved becomes the
	// active default when no default was selected.
	codexBody := `{"authMode":"apikey","apiKey":"sk-codex-api","baseUrl":"https://api.example/v1","model":"gpt-6.2-sol","reasoningEffort":"xhigh"}`
	w = call(writer.Token, "PUT", "/api/v1/catalog/auth/codex", codexBody)
	if w.Code != http.StatusOK {
		t.Fatalf("set codex: %d %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "sk-codex-api") {
		t.Fatalf("set codex response leaked the secret: %s", w.Body.String())
	}
	status = decodeCatalogStatus(t, w.Body.Bytes())
	if !status.Codex.Configured || status.Codex.UpdatedAt == "" ||
		status.Codex.AuthMode != schema.CodexAuthModeAPIKey ||
		status.Codex.BaseURL != "https://api.example/v1" ||
		status.Codex.Model != "gpt-6.2-sol" ||
		status.Codex.ReasoningEffort != "xhigh" ||
		status.DeepSeek.Configured || status.CodexLB.Configured ||
		status.Active != schema.AuthProviderCodex {
		t.Fatalf("codex status = %+v", status)
	}

	w = call(writer.Token, "PUT", "/api/v1/catalog/auth/deepseek",
		`{"apiKey":"sk-deepseek-test","baseUrl":"https://ds.example/v1","model":"deepseek-v4-pro","reasoningEffort":"max"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("set deepseek: %d %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "sk-deepseek-test") {
		t.Fatalf("set deepseek response leaked the secret: %s", w.Body.String())
	}
	status = decodeCatalogStatus(t, w.Body.Bytes())
	if !status.Codex.Configured || !status.DeepSeek.Configured || status.CodexLB.Configured ||
		status.DeepSeek.BaseURL != "https://ds.example/v1" ||
		status.DeepSeek.Model != "deepseek-v4-pro" ||
		status.DeepSeek.ReasoningEffort != "max" ||
		status.Active != schema.AuthProviderCodex {
		t.Fatalf("deepseek did not keep Codex or preserve the active default: %+v", status)
	}

	w = call(writer.Token, "PUT", "/api/v1/catalog/auth/codex-lb",
		`{"apiKey":"sk-clb-test","baseUrl":"http://clb.example/backend-api/codex","model":"gpt-6.2-sol","reasoningEffort":"max"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("set codex-lb: %d %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "sk-clb-test") {
		t.Fatalf("set codex-lb response leaked the secret: %s", w.Body.String())
	}
	status = decodeCatalogStatus(t, w.Body.Bytes())
	if !status.Codex.Configured || !status.DeepSeek.Configured || !status.CodexLB.Configured ||
		status.CodexLB.BaseURL != "http://clb.example/backend-api/codex" ||
		status.CodexLB.Model != "gpt-6.2-sol" ||
		status.CodexLB.ReasoningEffort != "max" ||
		status.Active != schema.AuthProviderCodex {
		t.Fatalf("codex-lb status = %+v", status)
	}

	// Selecting a configured provider changes the default without discarding
	// the other credentials.
	w = call(writer.Token, "PUT", "/api/v1/catalog/auth/active", `{"provider":"deepseek"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("set active: %d %s", w.Code, w.Body.String())
	}
	status = decodeCatalogStatus(t, w.Body.Bytes())
	if status.Active != schema.AuthProviderDeepSeek || !status.Codex.Configured ||
		!status.DeepSeek.Configured || !status.CodexLB.Configured {
		t.Fatalf("status after selecting deepseek = %+v", status)
	}

	// A settings-only update keeps the write-only token and the active default.
	w = call(writer.Token, "PUT", "/api/v1/catalog/auth/codex-lb",
		`{"baseUrl":"http://clb2.example/backend-api/codex","model":"gpt-5.5","reasoningEffort":"high"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("update codex-lb settings: %d %s", w.Code, w.Body.String())
	}
	status = decodeCatalogStatus(t, w.Body.Bytes())
	if !status.CodexLB.Configured || status.CodexLB.BaseURL != "http://clb2.example/backend-api/codex" ||
		status.CodexLB.Model != "gpt-5.5" || status.Active != schema.AuthProviderDeepSeek {
		t.Fatalf("codex-lb settings update = %+v", status)
	}

	// Export is the catalog-sync path and carries every credential plus the
	// active default for a writer.
	w = call(writer.Token, "GET", "/api/v1/catalog/auth/export", "")
	if w.Code != http.StatusOK {
		t.Fatalf("export: %d %s", w.Code, w.Body.String())
	}
	for _, want := range []string{
		`"active":"deepseek"`, `"codexApiKey":"sk-codex-api"`, `"sk-deepseek-test"`,
		`"codexLbToken":"sk-clb-test"`, `"codexLbBaseUrl":"http://clb2.example/backend-api/codex"`,
		`"codexModel":"gpt-6.2-sol"`, `"deepseekModel":"deepseek-v4-pro"`,
	} {
		if !strings.Contains(w.Body.String(), want) {
			t.Fatalf("export missing %q: %s", want, w.Body.String())
		}
	}

	// A read-only token can read status but cannot write, select or export.
	reader := createToken(t, router, password, `{"name":"catalog-reader","scopes":["secret:r"]}`)
	if w = call(reader.Token, "GET", "/api/v1/catalog/auth", ""); w.Code != http.StatusOK {
		t.Fatalf("reader status: %d %s", w.Code, w.Body.String())
	}
	for _, request := range []struct {
		method string
		path   string
		body   string
	}{
		{"PUT", "/api/v1/catalog/auth/deepseek", `{"apiKey":"sk-x"}`},
		{"PUT", "/api/v1/catalog/auth/active", `{"provider":"codex"}`},
		{"GET", "/api/v1/catalog/auth/export", ""},
		{"POST", "/api/v1/catalog/auth/deepseek/test", `{}`},
	} {
		if w = call(reader.Token, request.method, request.path, request.body); w.Code != http.StatusForbidden {
			t.Fatalf("reader %s %s: %d %s", request.method, request.path, w.Code, w.Body.String())
		}
	}

	if w = call(writer.Token, "PUT", "/api/v1/catalog/auth/codex", `{"authMode":"authjson","content":"not-json"}`); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("invalid codex: %d %s", w.Code, w.Body.String())
	}
	if w = call(writer.Token, "PUT", "/api/v1/catalog/auth/deepseek", `{"apiKey":"has space"}`); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("invalid deepseek: %d %s", w.Code, w.Body.String())
	}
	if w = call(writer.Token, "PUT", "/api/v1/catalog/auth/deepseek", `{"model":"bad model"}`); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("invalid deepseek model: %d %s", w.Code, w.Body.String())
	}
	if w = call(writer.Token, "PUT", "/api/v1/catalog/auth/codex-lb", `{"apiKey":"has space"}`); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("invalid codex-lb: %d %s", w.Code, w.Body.String())
	}
	if w = call(writer.Token, "PUT", "/api/v1/catalog/auth/active", `{"provider":"unknown"}`); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("invalid active provider: %d %s", w.Code, w.Body.String())
	}

	// Clearing a non-active provider keeps the default; clearing the active
	// provider falls back to another configured provider.
	if w = call(writer.Token, "DELETE", "/api/v1/catalog/auth/codex", ""); w.Code != http.StatusOK {
		t.Fatalf("clear non-active codex: %d %s", w.Code, w.Body.String())
	}
	status = decodeCatalogStatus(t, w.Body.Bytes())
	if status.Codex.Configured || !status.DeepSeek.Configured || !status.CodexLB.Configured ||
		status.Active != schema.AuthProviderDeepSeek {
		t.Fatalf("status after clearing non-active codex = %+v", status)
	}
	if w = call(writer.Token, "DELETE", "/api/v1/catalog/auth/deepseek", ""); w.Code != http.StatusOK {
		t.Fatalf("clear active deepseek: %d %s", w.Code, w.Body.String())
	}
	status = decodeCatalogStatus(t, w.Body.Bytes())
	if status.Codex.Configured || status.DeepSeek.Configured || !status.CodexLB.Configured ||
		status.Active != schema.AuthProviderCodexLB {
		t.Fatalf("status after clearing active deepseek = %+v", status)
	}
	if w = call(writer.Token, "DELETE", "/api/v1/catalog/auth/codex-lb", ""); w.Code != http.StatusOK {
		t.Fatalf("clear active codex-lb: %d %s", w.Code, w.Body.String())
	}
	status = decodeCatalogStatus(t, w.Body.Bytes())
	if status.Codex.Configured || status.DeepSeek.Configured || status.CodexLB.Configured || status.Active != "" {
		t.Fatalf("status after clearing all = %+v", status)
	}
	if w = call(writer.Token, "PUT", "/api/v1/catalog/auth/active", `{"provider":"codex"}`); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("selecting an unconfigured provider: %d %s", w.Code, w.Body.String())
	}
}

func TestCatalogAuthAPICodexAuthJSONMode(t *testing.T) {
	password := v1Fixture(t)
	catalogAuthAPIFixture(t)
	router := v1Router()
	writer := createToken(t, router, password, `{"name":"catalog","scopes":["secret:r","secret:rw"]}`)
	call := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "http://lightstar"+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+writer.Token)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}
	rawAuth := `{"auth_mode":"chatgpt","tokens":{"access_token":"sk-codex-test"}}`
	// The legacy body (content only) still means auth.json mode.
	body, _ := json.Marshal(map[string]string{"content": rawAuth})
	w := call("PUT", "/api/v1/catalog/auth/codex", string(body))
	if w.Code != http.StatusOK {
		t.Fatalf("set codex auth.json: %d %s", w.Code, w.Body.String())
	}
	status := decodeCatalogStatus(t, w.Body.Bytes())
	if !status.Codex.Configured || status.Codex.AuthMode != schema.CodexAuthModeAuthJSON ||
		status.Codex.Model != schema.DefaultCodexModel ||
		status.Codex.ReasoningEffort != schema.DefaultReasoningEffort {
		t.Fatalf("auth.json status = %+v", status)
	}
	// Updating model/think mode with an empty auth.json keeps the stored file.
	w = call("PUT", "/api/v1/catalog/auth/codex",
		`{"authMode":"authjson","model":"gpt-6.1-sol","reasoningEffort":"low"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("update auth.json settings: %d %s", w.Code, w.Body.String())
	}
	status = decodeCatalogStatus(t, w.Body.Bytes())
	if status.Codex.AuthMode != schema.CodexAuthModeAuthJSON || status.Codex.Model != "gpt-6.1-sol" ||
		status.Codex.ReasoningEffort != "low" {
		t.Fatalf("auth.json settings = %+v", status)
	}
	w = call("GET", "/api/v1/catalog/auth/export", "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"codexAuth":"{\"auth_mode\":\"chatgpt\"`) {
		t.Fatalf("auth.json export: %d %s", w.Code, w.Body.String())
	}
	if w = call("PUT", "/api/v1/catalog/auth/codex", `{"authMode":"apikey"}`); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("switch to API-key mode without a key: %d %s", w.Code, w.Body.String())
	}
	w = call("PUT", "/api/v1/catalog/auth/codex",
		`{"authMode":"apikey","apiKey":"sk-codex-api","baseUrl":"https://api.example/v1","model":"gpt-6.2-sol","reasoningEffort":"xhigh"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("switch to API-key mode: %d %s", w.Code, w.Body.String())
	}
	status = decodeCatalogStatus(t, w.Body.Bytes())
	if status.Codex.AuthMode != schema.CodexAuthModeAPIKey || status.Codex.BaseURL != "https://api.example/v1" ||
		status.Codex.Model != "gpt-6.2-sol" || status.Codex.ReasoningEffort != "xhigh" {
		t.Fatalf("API-key status = %+v", status)
	}
	w = call("GET", "/api/v1/catalog/auth/export", "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"codexApiKey":"sk-codex-api"`) ||
		strings.Contains(w.Body.String(), `"codexAuth":`) {
		t.Fatalf("API-key export: %d %s", w.Code, w.Body.String())
	}
	if w = call("PUT", "/api/v1/catalog/auth/codex", `{"authMode":"authjson"}`); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("switch to auth.json without content: %d %s", w.Code, w.Body.String())
	}
	if w = call("PUT", "/api/v1/catalog/auth/codex", `{"authMode":"bogus"}`); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("unknown codex auth mode: %d %s", w.Code, w.Body.String())
	}
}

func TestEnvironmentBootstrapConfigCatalogAuth(t *testing.T) {
	automationFixture(t)
	catalogAuthAPIFixture(t)
	if err := service.SERVICE.CatalogAuths.SetCodexAPIKey("sk-codex-env", service.CatalogAuthOptions{
		BaseURL: "https://api.example/v1", Model: "gpt-6.2-sol", ReasoningEffort: "xhigh",
	}); err != nil {
		t.Fatal(err)
	}
	if err := service.SERVICE.CatalogAuths.SetDeepSeekConfig("sk-deepseek-env", service.CatalogAuthOptions{
		BaseURL: "https://ds.example/v1", Model: "deepseek-v4-pro", ReasoningEffort: "max",
	}); err != nil {
		t.Fatal(err)
	}
	if err := service.SERVICE.CatalogAuths.SetCodexLBConfig("sk-clb-env", service.CatalogAuthOptions{
		BaseURL: "http://clb.example/backend-api/codex", Model: "gpt-6.2-sol", ReasoningEffort: "max",
	}); err != nil {
		t.Fatal(err)
	}
	env := schema.Environment{
		Name: "app", LoginUser: "dev",
		Project: schema.EnvironmentProject{Url: "https://example.com/app.git"},
	}
	cfg, err := environmentBootstrapConfig(env)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ActiveAuth != schema.AuthProviderCodex ||
		cfg.CodexAPIKey != "sk-codex-env" || cfg.CodexAuth != "" ||
		cfg.CodexAuthMode != schema.CodexAuthModeAPIKey ||
		cfg.CodexBaseURL != "https://api.example/v1" ||
		cfg.CodexModel != "gpt-6.2-sol" || cfg.CodexReasoningEffort != "xhigh" ||
		cfg.DeepSeekKey != "sk-deepseek-env" || cfg.DeepSeekBaseURL != "https://ds.example/v1" ||
		cfg.DeepSeekModel != "deepseek-v4-pro" || cfg.DeepSeekReasoningEffort != "max" ||
		cfg.CodexLBToken != "sk-clb-env" || cfg.CodexLBBaseURL != "http://clb.example/backend-api/codex" ||
		cfg.CodexLBModel != "gpt-6.2-sol" || cfg.CodexLBReasoningEffort != "max" {
		t.Fatalf("catalog auth settings not applied: %+v", cfg)
	}
	if err := service.SERVICE.CatalogAuths.SetActive(schema.AuthProviderDeepSeek); err != nil {
		t.Fatal(err)
	}
	cfg, err = environmentBootstrapConfig(env)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ActiveAuth != schema.AuthProviderDeepSeek || cfg.DeepSeekKey != "sk-deepseek-env" ||
		cfg.CodexAPIKey != "sk-codex-env" || cfg.CodexLBToken != "sk-clb-env" {
		t.Fatalf("DeepSeek active setting not applied: %+v", cfg)
	}
	if err := service.SERVICE.CatalogAuths.SetActive(schema.AuthProviderCodexLB); err != nil {
		t.Fatal(err)
	}
	cfg, err = environmentBootstrapConfig(env)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ActiveAuth != schema.AuthProviderCodexLB || cfg.CodexLBToken != "sk-clb-env" {
		t.Fatalf("codex-lb active setting not applied: %+v", cfg)
	}
}

func TestEnvironmentBootstrapConfigPrefersManagerCatalogAuth(t *testing.T) {
	automationFixture(t)
	catalogAuthAPIFixture(t)
	env := schema.Environment{
		Name: "app", LoginUser: "root",
		Project: schema.EnvironmentProject{Url: "https://example.com/app.git"},
	}
	override := schema.CatalogAuthExport{
		Active:                  schema.AuthProviderDeepSeek,
		DeepSeekAPIKey:          "sk-manager-override",
		DeepSeekBaseURL:         "https://ds.example/v1",
		DeepSeekModel:           "deepseek-v4-pro",
		DeepSeekReasoningEffort: "max",
	}
	cfg, err := environmentBootstrapConfig(env, &override)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ActiveAuth != schema.AuthProviderDeepSeek ||
		cfg.DeepSeekKey != "sk-manager-override" ||
		cfg.DeepSeekBaseURL != "https://ds.example/v1" ||
		cfg.DeepSeekModel != "deepseek-v4-pro" ||
		cfg.DeepSeekReasoningEffort != "max" {
		t.Fatalf("manager catalog override was not applied: %+v", cfg)
	}
}
