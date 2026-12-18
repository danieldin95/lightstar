package api

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/danieldin95/lightstar/pkg/bootstrap"
	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
	"github.com/gorilla/mux"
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
	writer := createToken(t, router, password, `{"name":"catalog","scopes":["secret:r","secret:rw","admin"]}`)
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
	writer := createToken(t, router, password, `{"name":"catalog","scopes":["secret:r","secret:rw","admin"]}`)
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

func catalogAuthRequest(t *testing.T, router *mux.Router, token, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, "http://lightstar"+path, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w
}

// catalogAuthDownloadEntries opens a download response and returns its entry
// names in archive order plus each entry's content.
func catalogAuthDownloadEntries(t *testing.T, w *httptest.ResponseRecorder) ([]string, map[string]string) {
	t.Helper()
	if w.Code != http.StatusOK {
		t.Fatalf("download status = %d: %s", w.Code, w.Body.String())
	}
	zr, err := zip.NewReader(bytes.NewReader(w.Body.Bytes()), int64(w.Body.Len()))
	if err != nil {
		t.Fatalf("download is not a zip archive: %v", err)
	}
	names := make([]string, 0, len(zr.File))
	files := make(map[string]string, len(zr.File))
	for _, entry := range zr.File {
		if perm := entry.Mode().Perm(); perm != 0600 {
			t.Errorf("zip entry %s mode = %#o, want 0600", entry.Name, perm)
		}
		rc, err := entry.Open()
		if err != nil {
			t.Fatalf("open zip entry %s: %v", entry.Name, err)
		}
		content, readErr := io.ReadAll(rc)
		_ = rc.Close()
		if readErr != nil {
			t.Fatalf("read zip entry %s: %v", entry.Name, readErr)
		}
		names = append(names, entry.Name)
		files[entry.Name] = string(content)
	}
	return names, files
}

func decodeCatalogAuthError(t *testing.T, raw []byte) (string, string) {
	t.Helper()
	var body struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatalf("invalid error body %q: %v", raw, err)
	}
	return body.Error.Code, body.Error.Message
}

func TestCatalogAuthAPIDownloadsProviderBundles(t *testing.T) {
	password := v1Fixture(t)
	catalogAuthAPIFixture(t)
	router := v1Router()
	writer := createToken(t, router, password, `{"name":"catalog","scopes":["secret:r","secret:rw","admin"]}`)

	// Store every provider with distinct settings. DeepSeek is the stored
	// active provider, so a download must force the requested provider rather
	// than follow the active selection.
	for _, setup := range []struct {
		provider string
		body     string
	}{
		{schema.AuthProviderCodex, `{"authMode":"apikey","apiKey":"sk-codex-download","baseUrl":"https://api.example/v1","model":"gpt-6.2-sol","reasoningEffort":"xhigh"}`},
		{schema.AuthProviderDeepSeek, `{"apiKey":"sk-deepseek-download","baseUrl":"https://ds.example/v1","model":"deepseek-v4-pro","reasoningEffort":"max"}`},
		{schema.AuthProviderCodexLB, `{"apiKey":"sk-clb-download","baseUrl":"http://clb.example/backend-api/codex","model":"gpt-6.1-sol","reasoningEffort":"low"}`},
	} {
		w := catalogAuthRequest(t, router, writer.Token, "PUT", "/api/v1/catalog/auth/"+setup.provider, setup.body)
		if w.Code != http.StatusOK {
			t.Fatalf("configure %s: %d %s", setup.provider, w.Code, w.Body.String())
		}
	}
	w := catalogAuthRequest(t, router, writer.Token, "PUT", "/api/v1/catalog/auth/active", `{"provider":"deepseek"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("select deepseek: %d %s", w.Code, w.Body.String())
	}
	beforeStatus := catalogAuthRequest(t, router, writer.Token, "GET", "/api/v1/catalog/auth", "").Body.String()
	beforeStore, err := service.SERVICE.CatalogAuths.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if beforeStore.Active != schema.AuthProviderDeepSeek {
		t.Fatalf("stored active = %q, want deepseek", beforeStore.Active)
	}

	order := map[string][]string{
		schema.AuthProviderCodex:    {"auth.json", "config.toml"},
		schema.AuthProviderDeepSeek: {"config.toml", "models.json"},
		schema.AuthProviderCodexLB:  {"config.toml"},
	}
	contains := map[string]map[string][]string{
		schema.AuthProviderCodex: {
			"auth.json": {
				`"auth_mode":"apikey"`,
				`"OPENAI_API_KEY":"sk-codex-download"`,
			},
			"config.toml": {
				`model = "gpt-6.2-sol"`,
				`model_reasoning_effort = "xhigh"`,
				`base_url = "https://api.example/v1"`,
			},
		},
		schema.AuthProviderDeepSeek: {
			"config.toml": {
				`model = "deepseek-v4-pro"`,
				`model_reasoning_effort = "max"`,
				`model_provider = "deepseek"`,
				`base_url = "https://ds.example/v1"`,
				`experimental_bearer_token = "sk-deepseek-download"`,
			},
			"models.json": {
				`"deepseek-v4-pro"`,
			},
		},
		schema.AuthProviderCodexLB: {
			"config.toml": {
				`model = "gpt-6.1-sol"`,
				`model_reasoning_effort = "low"`,
				`model_provider = "codex-lb"`,
				`base_url = "http://clb.example/backend-api/codex"`,
				`experimental_bearer_token = "sk-clb-download"`,
			},
		},
	}

	for _, provider := range []string{
		schema.AuthProviderCodex, schema.AuthProviderDeepSeek, schema.AuthProviderCodexLB,
	} {
		path := "/api/v1/catalog/auth/" + provider + "/download"
		w = catalogAuthRequest(t, router, writer.Token, "GET", path, "")
		if w.Code != http.StatusOK {
			t.Fatalf("%s download: %d %s", provider, w.Code, w.Body.String())
		}
		if got := w.Header().Get("Content-Type"); got != "application/zip" {
			t.Fatalf("%s Content-Type = %q, want application/zip", provider, got)
		}
		wantDisposition := `attachment; filename="lightstar-codex-auth-` + provider + `.zip"`
		if got := w.Header().Get("Content-Disposition"); got != wantDisposition {
			t.Fatalf("%s Content-Disposition = %q, want %q", provider, got, wantDisposition)
		}
		if got := w.Header().Get("Cache-Control"); got != "no-store" {
			t.Fatalf("%s Cache-Control = %q, want no-store", provider, got)
		}
		names, files := catalogAuthDownloadEntries(t, w)
		if !reflect.DeepEqual(names, order[provider]) {
			t.Fatalf("%s zip entry order = %v, want %v", provider, names, order[provider])
		}

		// The bundle must be exactly what bootstrap would install for the
		// stored settings with this provider forced active.
		expectedCfg := bootstrap.Config{}
		applyCatalogAuth(&expectedCfg, beforeStore)
		expectedCfg.ActiveAuth = provider
		expectedFiles, err := bootstrap.CodexAuthFiles(expectedCfg)
		if err != nil {
			t.Fatal(err)
		}
		if len(files) != len(expectedFiles) {
			t.Fatalf("%s bundle has %d files, bootstrap renders %d", provider, len(files), len(expectedFiles))
		}
		for name, want := range expectedFiles {
			got, ok := files[name]
			if !ok || got != want {
				t.Fatalf("%s/%s differs from bootstrap output:\ngot:\n%s\nwant:\n%s", provider, name, got, want)
			}
		}
		for name, wants := range contains[provider] {
			content, ok := files[name]
			if !ok {
				t.Fatalf("%s bundle missing %s", provider, name)
			}
			for _, want := range wants {
				if !strings.Contains(content, want) {
					t.Fatalf("%s/%s missing %q:\n%s", provider, name, want, content)
				}
			}
		}
		config := files["config.toml"]
		if !strings.Contains(config, "# Managed by LightStar bootstrap; do not edit.") {
			t.Fatalf("%s config.toml missing the managed marker:\n%s", provider, config)
		}
		for _, unwanted := range []string{"[projects.", "trust_level"} {
			if strings.Contains(config, unwanted) {
				t.Fatalf("%s config.toml contains the project trust entry %q:\n%s", provider, unwanted, config)
			}
		}

		// The archive is byte-for-byte deterministic.
		again := catalogAuthRequest(t, router, writer.Token, "GET", path, "")
		if again.Code != http.StatusOK {
			t.Fatalf("%s second download: %d %s", provider, again.Code, again.Body.String())
		}
		if !bytes.Equal(w.Body.Bytes(), again.Body.Bytes()) {
			t.Fatalf("%s download is not deterministic across requests", provider)
		}
	}

	// Downloading must not change the stored status or active selection.
	afterStatus := catalogAuthRequest(t, router, writer.Token, "GET", "/api/v1/catalog/auth", "").Body.String()
	if afterStatus != beforeStatus {
		t.Fatalf("download mutated status:\nbefore: %s\nafter:  %s", beforeStatus, afterStatus)
	}
	afterStore, err := service.SERVICE.CatalogAuths.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(beforeStore, afterStore) {
		t.Fatalf("download mutated the store:\nbefore: %+v\nafter:  %+v", beforeStore, afterStore)
	}
}

func TestCatalogAuthAPIDownloadCodexAuthJSONMode(t *testing.T) {
	password := v1Fixture(t)
	catalogAuthAPIFixture(t)
	router := v1Router()
	writer := createToken(t, router, password, `{"name":"catalog","scopes":["secret:r","secret:rw","admin"]}`)
	rawAuth := `{"auth_mode":"chatgpt","tokens":{"access_token":"sk-codex-raw"}}`
	body, err := json.Marshal(map[string]string{
		"authMode": "authjson", "content": rawAuth,
		"model": "gpt-6.1-sol", "reasoningEffort": "low",
	})
	if err != nil {
		t.Fatal(err)
	}
	w := catalogAuthRequest(t, router, writer.Token, "PUT", "/api/v1/catalog/auth/codex", string(body))
	if w.Code != http.StatusOK {
		t.Fatalf("set codex auth.json: %d %s", w.Code, w.Body.String())
	}
	w = catalogAuthRequest(t, router, writer.Token, "GET", "/api/v1/catalog/auth/codex/download", "")
	names, files := catalogAuthDownloadEntries(t, w)
	if want := []string{"auth.json", "config.toml"}; !reflect.DeepEqual(names, want) {
		t.Fatalf("auth.json zip entry order = %v, want %v", names, want)
	}
	if files["auth.json"] != rawAuth {
		t.Fatalf("auth.json bundle = %q, want the stored raw document %q", files["auth.json"], rawAuth)
	}
	config := files["config.toml"]
	for _, want := range []string{
		"# Managed by LightStar bootstrap; do not edit.",
		`model = "gpt-6.1-sol"`,
		`model_reasoning_effort = "low"`,
	} {
		if !strings.Contains(config, want) {
			t.Fatalf("auth.json config.toml missing %q:\n%s", want, config)
		}
	}
	for _, unwanted := range []string{
		`[model_providers.`, `model_provider =`, `base_url =`,
		`[projects.`, `trust_level`,
	} {
		if strings.Contains(config, unwanted) {
			t.Fatalf("auth.json config.toml unexpectedly contains %q:\n%s", unwanted, config)
		}
	}
	snapshot, err := service.SERVICE.CatalogAuths.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	expectedCfg := bootstrap.Config{}
	applyCatalogAuth(&expectedCfg, snapshot)
	expectedCfg.ActiveAuth = schema.AuthProviderCodex
	expectedFiles, err := bootstrap.CodexAuthFiles(expectedCfg)
	if err != nil {
		t.Fatal(err)
	}
	expectedAuth, ok := expectedFiles["auth.json"]
	if !ok || expectedAuth != rawAuth {
		t.Fatalf("bootstrap auth.json = %q, want the raw stored document", expectedAuth)
	}
	if expectedConfig, ok := expectedFiles["config.toml"]; !ok || expectedConfig != config {
		t.Fatalf("auth.json config.toml differs from bootstrap output:\ngot:\n%s\nwant:\n%s", config, expectedConfig)
	}
}

func TestCatalogAuthAPIDownloadPermissions(t *testing.T) {
	password := v1Fixture(t)
	catalogAuthAPIFixture(t)
	router := v1Router()
	writer := createToken(t, router, password, `{"name":"catalog","scopes":["secret:r","secret:rw","admin"]}`)
	reader := createToken(t, router, password, `{"name":"catalog-reader","scopes":["secret:r"]}`)
	w := catalogAuthRequest(t, router, writer.Token, "PUT", "/api/v1/catalog/auth/codex",
		`{"authMode":"apikey","apiKey":"sk-codex-perm"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("configure codex: %d %s", w.Code, w.Body.String())
	}
	paths := []string{
		"/api/v1/catalog/auth/codex/download",
		"/api/v1/catalog/auth/deepseek/download",
		"/api/v1/catalog/auth/codex-lb/download",
	}
	for _, path := range paths {
		w = catalogAuthRequest(t, router, reader.Token, "GET", path, "")
		if w.Code != http.StatusForbidden {
			t.Fatalf("read-only token %s: %d %s", path, w.Code, w.Body.String())
		}
		if code, _ := decodeCatalogAuthError(t, w.Body.Bytes()); code != "forbidden" {
			t.Fatalf("read-only token error code = %q, want forbidden", code)
		}
		w = catalogAuthRequest(t, router, "", "GET", path, "")
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("anonymous %s: %d %s", path, w.Code, w.Body.String())
		}
		if code, _ := decodeCatalogAuthError(t, w.Body.Bytes()); code != "unauthorized" {
			t.Fatalf("anonymous error code = %q, want unauthorized", code)
		}
	}

	// An unavailable catalog auth store keeps the existing 503 behavior.
	oldStore := service.SERVICE.CatalogAuths
	service.SERVICE.CatalogAuths = nil
	t.Cleanup(func() { service.SERVICE.CatalogAuths = oldStore })
	w = catalogAuthRequest(t, router, writer.Token, "GET", paths[0], "")
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("unavailable store: %d %s", w.Code, w.Body.String())
	}
	if code, _ := decodeCatalogAuthError(t, w.Body.Bytes()); code != "catalog_store" {
		t.Fatalf("unavailable store error code = %q, want catalog_store", code)
	}
}

func TestCatalogAuthAPIDownloadUnconfiguredProvider(t *testing.T) {
	password := v1Fixture(t)
	catalogAuthAPIFixture(t)
	router := v1Router()
	writer := createToken(t, router, password, `{"name":"catalog","scopes":["secret:r","secret:rw","admin"]}`)

	// Nothing is stored yet: every provider reports auth_not_configured.
	for _, provider := range []string{
		schema.AuthProviderCodex, schema.AuthProviderDeepSeek, schema.AuthProviderCodexLB,
	} {
		w := catalogAuthRequest(t, router, writer.Token, "GET",
			"/api/v1/catalog/auth/"+provider+"/download", "")
		if w.Code != http.StatusNotFound {
			t.Fatalf("unconfigured %s: %d %s", provider, w.Code, w.Body.String())
		}
		if got := w.Header().Get("Content-Type"); got != "application/json" {
			t.Fatalf("unconfigured %s Content-Type = %q, want application/json", provider, got)
		}
		code, message := decodeCatalogAuthError(t, w.Body.Bytes())
		if code != "auth_not_configured" || message != provider+" is not configured" {
			t.Fatalf("unconfigured %s error = {%q, %q}, want {auth_not_configured, %q}",
				provider, code, message, provider+" is not configured")
		}
	}

	// Configuring Codex only makes its own bundle available; the other
	// providers stay 404 and the check is per provider, not global.
	w := catalogAuthRequest(t, router, writer.Token, "PUT", "/api/v1/catalog/auth/codex",
		`{"authMode":"apikey","apiKey":"sk-codex-only"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("configure codex: %d %s", w.Code, w.Body.String())
	}
	w = catalogAuthRequest(t, router, writer.Token, "GET", "/api/v1/catalog/auth/codex/download", "")
	if _, files := catalogAuthDownloadEntries(t, w); len(files) != 2 {
		t.Fatalf("configured codex download has %d files, want 2", len(files))
	}
	for _, provider := range []string{schema.AuthProviderDeepSeek, schema.AuthProviderCodexLB} {
		w = catalogAuthRequest(t, router, writer.Token, "GET",
			"/api/v1/catalog/auth/"+provider+"/download", "")
		if w.Code != http.StatusNotFound {
			t.Fatalf("unconfigured %s: %d %s", provider, w.Code, w.Body.String())
		}
		code, message := decodeCatalogAuthError(t, w.Body.Bytes())
		if code != "auth_not_configured" || message != provider+" is not configured" {
			t.Fatalf("unconfigured %s error = {%q, %q}", provider, code, message)
		}
	}

	// Clearing the provider turns its own download into a 404.
	w = catalogAuthRequest(t, router, writer.Token, "DELETE", "/api/v1/catalog/auth/codex", "")
	if w.Code != http.StatusOK {
		t.Fatalf("clear codex: %d %s", w.Code, w.Body.String())
	}
	w = catalogAuthRequest(t, router, writer.Token, "GET", "/api/v1/catalog/auth/codex/download", "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("cleared codex: %d %s", w.Code, w.Body.String())
	}
	code, message := decodeCatalogAuthError(t, w.Body.Bytes())
	if code != "auth_not_configured" || message != "codex is not configured" {
		t.Fatalf("cleared codex error = {%q, %q}", code, message)
	}
}

// TestCatalogAuthAPIAdminOnlyCredentials pins the cluster-global credential
// policy. The Codex/DeepSeek/codex-lb values are installed into every guest
// home, so changing, testing, exporting or downloading them requires an
// administrator identity: the owner account must be admin AND a token identity
// must carry the admin scope. A guest-owned token keeps its status read and is
// denied every sensitive operation, even with catalog:rw, owner-admin or the
// admin scope. Admin-owned tokens without the admin scope are denied too.
func TestCatalogAuthAPIAdminOnlyCredentials(t *testing.T) {
	password := v1Fixture(t)
	catalogAuthAPIFixture(t)
	router := tokenRoleRouter(true)
	CatalogAuth{}.Router(router)

	adminWriter := createTokenAsAdmin(t, router, password,
		`{"name":"catalog-admin","scopes":["catalog:rw","admin"]}`)
	adminScopeOnly := createTokenAsAdmin(t, router, password,
		`{"name":"catalog-admin-scope","scopes":["admin"]}`)
	adminCatalogOnly := createTokenAsAdmin(t, router, password,
		`{"name":"catalog-owned-catalog-only","scopes":["catalog:rw"]}`)
	bobOwnerAdmin := createTokenAsAdmin(t, router, password,
		`{"name":"bob-owner-admin","user":"bob","scopes":["owner-admin"]}`)
	bobCatalog := createTokenAsAdmin(t, router, password,
		`{"name":"bob-catalog","user":"bob","scopes":["catalog:rw"]}`)
	bobAdminScope := createTokenAsAdmin(t, router, password,
		`{"name":"bob-admin-scope","user":"bob","scopes":["admin"]}`)
	bobReader := createTokenAsAdmin(t, router, password,
		`{"name":"bob-reader","user":"bob","scopes":["catalog:r"]}`)

	// A node listener can mint an admin-owned secret:rw token without the admin
	// scope. The shared token store lets the manager authenticate it; the
	// sensitive catalog auth operations must still refuse it.
	nodeRouter := tokenRoleRouter(false)
	nodeWriter := createTokenAsAdmin(t, nodeRouter, password,
		`{"name":"node-catalog","scopes":["secret:r","secret:rw"]}`)

	basicCall := func(method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		return serveAPI(router, basicRequest(method, "http://lightstar"+path, "admin", password, body))
	}
	call := func(token, method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		return catalogAuthRequest(t, router, token, method, path, body)
	}
	mustStatus := func(w *httptest.ResponseRecorder, want int, what string) {
		t.Helper()
		if w.Code != want {
			t.Fatalf("%s = %d, want %d: %s", what, w.Code, want, w.Body.String())
		}
	}
	mustForbidden := func(w *httptest.ResponseRecorder, what string) {
		t.Helper()
		mustStatus(w, http.StatusForbidden, what)
		if code, _ := decodeCatalogAuthError(t, w.Body.Bytes()); code != "forbidden" {
			t.Fatalf("%s error code = %q, want forbidden: %s", what, code, w.Body.String())
		}
	}

	// A standard administrator session passes every sensitive operation.
	mustStatus(basicCall("PUT", "/api/v1/catalog/auth/codex",
		`{"authMode":"apikey","apiKey":"sk-codex-policy"}`), http.StatusOK,
		"admin session set codex")
	adminExport := basicCall("GET", "/api/v1/catalog/auth/export", "")
	mustStatus(adminExport, http.StatusOK, "admin session export")
	if !strings.Contains(adminExport.Body.String(), `"codexApiKey":"sk-codex-policy"`) {
		t.Fatalf("admin session export missing the saved key: %s", adminExport.Body.String())
	}
	mustStatus(basicCall("GET", "/api/v1/catalog/auth/codex/download", ""), http.StatusOK,
		"admin session download")

	// An admin-owned writer token with the admin scope manages the store.
	mustStatus(call(adminWriter.Token, "PUT", "/api/v1/catalog/auth/codex",
		`{"authMode":"apikey","apiKey":"sk-codex-policy"}`), http.StatusOK, "admin writer set codex")
	mustStatus(call(adminWriter.Token, "PUT", "/api/v1/catalog/auth/active", `{"provider":"codex"}`),
		http.StatusOK, "admin writer set active")
	mustStatus(call(adminWriter.Token, "GET", "/api/v1/catalog/auth/export", ""), http.StatusOK,
		"admin writer export")
	mustStatus(call(adminWriter.Token, "GET", "/api/v1/catalog/auth/codex/download", ""), http.StatusOK,
		"admin writer download")
	// The backend test endpoint's auth gate passes; the empty DeepSeek
	// credential is then rejected as unprocessable rather than forbidden.
	mustStatus(call(adminWriter.Token, "POST", "/api/v1/catalog/auth/deepseek/test", `{}`),
		http.StatusUnprocessableEntity, "admin writer backend test")

	// An admin-owned token with only the admin scope is admin-equivalent and
	// works even though it lacks the catalog write scope.
	mustStatus(call(adminScopeOnly.Token, "PUT", "/api/v1/catalog/auth/deepseek",
		`{"apiKey":"sk-deepseek-policy"}`), http.StatusOK, "admin-scope token set deepseek")
	mustStatus(call(adminScopeOnly.Token, "PUT", "/api/v1/catalog/auth/active", `{"provider":"deepseek"}`),
		http.StatusOK, "admin-scope token set active")
	mustStatus(call(adminScopeOnly.Token, "GET", "/api/v1/catalog/auth/export", ""), http.StatusOK,
		"admin-scope token export")
	mustStatus(call(adminScopeOnly.Token, "GET", "/api/v1/catalog/auth/deepseek/download", ""),
		http.StatusOK, "admin-scope token download")
	mustStatus(call(adminScopeOnly.Token, "DELETE", "/api/v1/catalog/auth/deepseek", ""),
		http.StatusOK, "admin-scope token clear deepseek")

	// Read-only scopes still expose the status metadata to guests and to
	// admin-owned tokens, whatever their admin scope.
	beforeStatus := call(adminWriter.Token, "GET", "/api/v1/catalog/auth", "").Body.String()
	for _, reader := range []struct{ name, token string }{
		{"bob catalog:r", bobReader.Token},
		{"bob catalog:rw", bobCatalog.Token},
		{"bob owner-admin", bobOwnerAdmin.Token},
		{"bob admin scope", bobAdminScope.Token},
		{"admin-owned catalog:rw", adminCatalogOnly.Token},
		{"admin-owned secret:rw", nodeWriter.Token},
	} {
		w := call(reader.token, "GET", "/api/v1/catalog/auth", "")
		mustStatus(w, http.StatusOK, reader.name+" status read")
		if w.Body.String() != beforeStatus {
			t.Fatalf("%s status = %s, want %s", reader.name, w.Body.String(), beforeStatus)
		}
	}

	// Every sensitive operation is forbidden for guest-owned tokens carrying
	// resource or admin scopes, and for admin-owned tokens lacking admin scope.
	beforeStore, err := service.SERVICE.CatalogAuths.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	denied := []struct{ name, token string }{
		{"admin-owned catalog:rw token", adminCatalogOnly.Token},
		{"admin-owned secret:rw token", nodeWriter.Token},
		{"guest-owned owner-admin token", bobOwnerAdmin.Token},
		{"guest-owned catalog:rw token", bobCatalog.Token},
		{"guest-owned admin-scope token", bobAdminScope.Token},
	}
	for _, actor := range denied {
		for _, request := range []struct{ method, path, body string }{
			{"PUT", "/api/v1/catalog/auth/codex", `{"authMode":"apikey","apiKey":"sk-denied"}`},
			{"DELETE", "/api/v1/catalog/auth/codex", ""},
			{"PUT", "/api/v1/catalog/auth/deepseek", `{"apiKey":"sk-denied"}`},
			{"DELETE", "/api/v1/catalog/auth/deepseek", ""},
			{"PUT", "/api/v1/catalog/auth/codex-lb", `{"apiKey":"sk-denied"}`},
			{"DELETE", "/api/v1/catalog/auth/codex-lb", ""},
			{"PUT", "/api/v1/catalog/auth/active", `{"provider":"deepseek"}`},
			{"POST", "/api/v1/catalog/auth/codex/test", `{}`},
			{"POST", "/api/v1/catalog/auth/deepseek/test", `{}`},
			{"POST", "/api/v1/catalog/auth/codex-lb/test", `{}`},
			{"GET", "/api/v1/catalog/auth/export", ""},
			{"GET", "/api/v1/catalog/auth/codex/download", ""},
			{"GET", "/api/v1/catalog/auth/deepseek/download", ""},
			{"GET", "/api/v1/catalog/auth/codex-lb/download", ""},
		} {
			w := call(actor.token, request.method, request.path, request.body)
			mustForbidden(w, actor.name+" "+request.method+" "+request.path)
		}
	}
	afterStore, err := service.SERVICE.CatalogAuths.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(beforeStore, afterStore) {
		t.Fatalf("forbidden catalog auth requests mutated the store:\nbefore: %+v\nafter:  %+v", beforeStore, afterStore)
	}

	// Anonymous callers keep the 401 envelope.
	for _, path := range []string{"/api/v1/catalog/auth/export", "/api/v1/catalog/auth/codex/download"} {
		w := catalogAuthRequest(t, router, "", "GET", path, "")
		mustStatus(w, http.StatusUnauthorized, "anonymous "+path)
		if code, _ := decodeCatalogAuthError(t, w.Body.Bytes()); code != "unauthorized" {
			t.Fatalf("anonymous %s error code = %q, want unauthorized", path, code)
		}
	}
}
