package service

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/danieldin95/lightstar/pkg/schema"
)

const testCodexAuth = `{"auth_mode":"chatgpt","tokens":{"access_token":"sk-codex-test"}}`

func catalogAuthFixture(t *testing.T) (*CatalogAuths, string) {
	t.Helper()
	dir := t.TempDir()
	store := &CatalogAuths{}
	if err := store.Load(filepath.Join(dir, "catalog.json"), filepath.Join(dir, "catalog.key")); err != nil {
		t.Fatal(err)
	}
	return store, dir
}

func catalogAuthFixtureAt(t *testing.T, dir string) (*CatalogAuths, string) {
	t.Helper()
	store := &CatalogAuths{}
	if err := store.Load(filepath.Join(dir, "catalog.json"), filepath.Join(dir, "catalog.key")); err != nil {
		t.Fatal(err)
	}
	return store, dir
}

func TestCatalogAuthsSealAndReload(t *testing.T) {
	store, dir := catalogAuthFixture(t)
	if status := store.Status(); status.Codex.Configured || status.DeepSeek.Configured || status.CodexLB.Configured || status.Active != "" {
		t.Fatalf("empty catalog status = %+v", status)
	}
	// All three providers stay configured; only the active provider is used.
	if err := store.SetCodex(testCodexAuth); err != nil {
		t.Fatal(err)
	}
	if codex, ok, err := store.Codex(); err != nil || !ok || codex != testCodexAuth {
		t.Fatalf("codex = %q, %v, %v", codex, ok, err)
	}
	if status := store.Status(); !status.Codex.Configured || status.Active != schema.AuthProviderCodex ||
		status.Codex.AuthMode != schema.CodexAuthModeAuthJSON {
		t.Fatalf("status after codex = %+v", status)
	}
	if err := store.SetDeepSeekConfig("  sk-deepseek-test  ", CatalogAuthOptions{
		BaseURL: "  https://ds.example/v1  ", Model: "deepseek-v4-pro", ReasoningEffort: "max",
	}); err != nil {
		t.Fatal(err)
	}
	if codex, ok, err := store.Codex(); err != nil || !ok || codex != testCodexAuth {
		t.Fatalf("codex after deepseek = %q, %v, %v", codex, ok, err)
	}
	if deepseek, ok, err := store.DeepSeek(); err != nil || !ok || deepseek != "sk-deepseek-test" {
		t.Fatalf("deepseek = %q, %v, %v", deepseek, ok, err)
	}
	if status := store.Status(); !status.Codex.Configured || !status.DeepSeek.Configured ||
		status.Active != schema.AuthProviderCodex ||
		status.DeepSeek.BaseURL != "https://ds.example/v1" ||
		status.DeepSeek.Model != "deepseek-v4-pro" ||
		status.DeepSeek.ReasoningEffort != "max" {
		t.Fatalf("status after deepseek = %+v", status)
	}
	if err := store.SetCodexLBConfig("  sk-clb-test  ", CatalogAuthOptions{
		BaseURL: "  http://clb.example/backend-api/codex  ", Model: "gpt-6.2-sol", ReasoningEffort: "xhigh",
	}); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := store.Codex(); err != nil || !ok {
		t.Fatalf("codex after codex-lb = %v, %v", ok, err)
	}
	if _, ok, err := store.DeepSeek(); err != nil || !ok {
		t.Fatalf("deepseek after codex-lb = %v, %v", ok, err)
	}
	if codexLB, ok, err := store.CodexLB(); err != nil || !ok || codexLB != "sk-clb-test" {
		t.Fatalf("codex-lb = %q, %v, %v", codexLB, ok, err)
	}
	if status := store.Status(); status.Active != schema.AuthProviderCodex {
		t.Fatalf("active changed while adding another provider: %+v", status)
	}
	if err := store.SetActive(schema.AuthProviderCodexLB); err != nil {
		t.Fatal(err)
	}
	// catalog.json is owner-only and never holds the plaintext credentials.
	path := filepath.Join(dir, "catalog.json")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("catalog.json mode = %o", info.Mode().Perm())
	}
	// A fresh store loads all values, settings and the chosen default.
	reloaded, _ := catalogAuthFixtureAt(t, dir)
	auth, err := reloaded.Snapshot()
	if err != nil || auth.Active != schema.AuthProviderCodexLB ||
		auth.CodexAuth != testCodexAuth || auth.CodexAuthMode != schema.CodexAuthModeAuthJSON ||
		!auth.HasCredentials() || auth.DeepSeekAPIKey != "sk-deepseek-test" ||
		auth.DeepSeekBaseURL != "https://ds.example/v1" ||
		auth.DeepSeekModel != "deepseek-v4-pro" ||
		auth.DeepSeekReasoningEffort != "max" ||
		auth.CodexLBToken != "sk-clb-test" ||
		auth.CodexLBBaseURL != "http://clb.example/backend-api/codex" ||
		auth.CodexLBModel != "gpt-6.2-sol" ||
		auth.CodexLBReasoningEffort != "xhigh" {
		t.Fatalf("snapshot = %+v, %v", auth, err)
	}
	if status := reloaded.Status(); status.Active != schema.AuthProviderCodexLB ||
		!status.Codex.Configured || !status.DeepSeek.Configured || !status.CodexLB.Configured {
		t.Fatalf("status after reload = %+v", status)
	}
	// The persisted document never contains any plaintext credential.
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{testCodexAuth, "sk-codex-test", "sk-deepseek-test", "sk-clb-test"} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("catalog.json stores %q in plaintext", secret)
		}
	}
	// Clearing the active provider falls back to another configured provider
	// and leaves the other credentials intact.
	if err := reloaded.ClearCodexLB(); err != nil {
		t.Fatal(err)
	}
	if status := reloaded.Status(); status.Active != schema.AuthProviderCodex ||
		!status.Codex.Configured || !status.DeepSeek.Configured || status.CodexLB.Configured {
		t.Fatalf("status after clearing active codex-lb = %+v", status)
	}
	if err := reloaded.ClearCodex(); err != nil {
		t.Fatal(err)
	}
	if status := reloaded.Status(); status.Active != schema.AuthProviderDeepSeek ||
		status.Codex.Configured || !status.DeepSeek.Configured {
		t.Fatalf("status after clearing active codex = %+v", status)
	}
	if err := reloaded.ClearDeepSeek(); err != nil {
		t.Fatal(err)
	}
	if status := reloaded.Status(); status.Active != "" || status.Codex.Configured ||
		status.DeepSeek.Configured || status.CodexLB.Configured {
		t.Fatalf("status after clearing all = %+v", status)
	}
}

func TestCatalogAuthsValidation(t *testing.T) {
	store, _ := catalogAuthFixture(t)
	for name, content := range map[string]string{
		"empty":        "",
		"not json":     "not-json",
		"array":        `["sk-x"]`,
		"null":         `null`,
		"empty object": `{}`,
		"too large":    `{"v":"` + strings.Repeat("x", maxCodexAuthBytes) + `"}`,
	} {
		if err := store.SetCodex(content); err == nil {
			t.Fatalf("codex %s was accepted", name)
		}
	}
	for name, key := range map[string]string{
		"empty":       "",
		"whitespace":  "   ",
		"multiline":   "sk-one\nsk-two",
		"space":       "sk one",
		"doublequote": `sk-"quoted"`,
		"backslash":   `sk-\escape`,
		"too large":   strings.Repeat("k", maxProviderKeyBytes+1),
	} {
		if err := store.SetDeepSeek(key, ""); err == nil {
			t.Fatalf("deepseek %s was accepted", name)
		}
		if err := store.SetCodexLB(key, ""); err == nil {
			t.Fatalf("codex-lb %s was accepted", name)
		}
		if err := store.SetCodexAPIKey(key, CatalogAuthOptions{}); err == nil {
			t.Fatalf("codex api key %s was accepted", name)
		}
	}
	for name, opts := range map[string]CatalogAuthOptions{
		"model space":       {Model: "gpt 6"},
		"model quote":       {Model: `gpt-"x"`},
		"model backslash":   {Model: `gpt-\x`},
		"reasoning unknown": {ReasoningEffort: "turbo"},
		"base relative":     {BaseURL: "/backend-api/codex"},
	} {
		if err := store.SetDeepSeekConfig("sk-deepseek-test", opts); err == nil {
			t.Fatalf("deepseek %s was accepted", name)
		}
		if err := store.SetCodexLBConfig("sk-clb-test", opts); err == nil {
			t.Fatalf("codex-lb %s was accepted", name)
		}
		if err := store.SetCodexAPIKey("sk-codex-test", opts); err == nil {
			t.Fatalf("codex %s was accepted", name)
		}
	}
	if status := store.Status(); status.Active != "" || status.Codex.Configured ||
		status.DeepSeek.Configured || status.CodexLB.Configured {
		t.Fatalf("invalid writes changed status: %+v", status)
	}
}

func TestCatalogAuthsBaseURLsAndSettings(t *testing.T) {
	store, _ := catalogAuthFixture(t)
	if err := store.SetCodexLB("sk-clb-test", ""); err != nil {
		t.Fatal(err)
	}
	if status := store.Status(); status.CodexLB.BaseURL != schema.DefaultCodexLBBaseURL ||
		status.CodexLB.Model != schema.DefaultCodexLBModel ||
		status.CodexLB.ReasoningEffort != schema.DefaultReasoningEffort {
		t.Fatalf("default codex-lb settings = %+v", status.CodexLB)
	}
	// Changing only the server URL keeps the write-only token.
	if err := store.SetCodexLB("", "http://clb.example/backend-api/codex"); err != nil {
		t.Fatal(err)
	}
	if token, ok, err := store.CodexLB(); err != nil || !ok || token != "sk-clb-test" {
		t.Fatalf("codex-lb token after URL update = %q, %v, %v", token, ok, err)
	}
	if status := store.Status(); status.CodexLB.BaseURL != "http://clb.example/backend-api/codex" {
		t.Fatalf("custom codex-lb base url = %+v", status.CodexLB)
	}
	if err := store.SetCodexLBConfig("", CatalogAuthOptions{
		BaseURL: "http://clb2.example/backend-api/codex", Model: "gpt-5.5", ReasoningEffort: "max",
	}); err != nil {
		t.Fatal(err)
	}
	if status := store.Status(); status.CodexLB.BaseURL != "http://clb2.example/backend-api/codex" ||
		status.CodexLB.Model != "gpt-5.5" || status.CodexLB.ReasoningEffort != "max" {
		t.Fatalf("updated codex-lb settings = %+v", status.CodexLB)
	}
	for name, baseURL := range map[string]string{
		"relative":    "/backend-api/codex",
		"ftp":         "ftp://clb.example/backend-api/codex",
		"no host":     "https:///backend-api/codex",
		"credentials": "https://user:pass@clb.example/backend-api/codex",
		"whitespace":  "https://clb.example/a b",
	} {
		if err := store.SetDeepSeek("sk-deepseek-test", baseURL); err == nil {
			t.Fatalf("%s base url was accepted", name)
		}
	}
	if status := store.Status(); !status.CodexLB.Configured || status.DeepSeek.Configured {
		t.Fatalf("invalid base URL changed the catalog: %+v", status)
	}
}

func TestCatalogAuthsResolveForTest(t *testing.T) {
	store, _ := catalogAuthFixture(t)
	if _, err := store.ResolveForTest("deepseek", "", "", "", ""); err == nil {
		t.Fatal("missing DeepSeek credential was accepted")
	}
	if _, err := store.ResolveForTest("unknown", "", "", "", ""); err == nil {
		t.Fatal("unsupported provider was accepted")
	}
	if err := store.SetDeepSeekConfig("sk-deepseek-test", CatalogAuthOptions{
		BaseURL: "https://ds.example/v1", Model: "deepseek-v4-pro", ReasoningEffort: "max",
	}); err != nil {
		t.Fatal(err)
	}
	cfg, err := store.ResolveForTest("deepseek", "", "", "", "")
	if err != nil || cfg.APIKey != "sk-deepseek-test" || cfg.BaseURL != "https://ds.example/v1" ||
		cfg.Model != "deepseek-v4-pro" || cfg.ReasoningEffort != "max" {
		t.Fatalf("stored DeepSeek test config = %+v, %v", cfg, err)
	}
	cfg, err = store.ResolveForTest("deepseek", "sk-override-test", "https://override.example/v1",
		"deepseek-flash", "high")
	if err != nil || cfg.APIKey != "sk-override-test" || cfg.BaseURL != "https://override.example/v1" ||
		cfg.Model != "deepseek-flash" || cfg.ReasoningEffort != "high" {
		t.Fatalf("override DeepSeek test config = %+v, %v", cfg, err)
	}
	if status := store.Status(); status.DeepSeek.BaseURL != "https://ds.example/v1" ||
		status.DeepSeek.Model != "deepseek-v4-pro" || status.DeepSeek.ReasoningEffort != "max" {
		t.Fatalf("resolver mutated the catalog: %+v", status)
	}
	if _, err := store.ResolveForTest("deepseek", "", "ftp://bad.example/v1", "", ""); err == nil {
		t.Fatal("invalid test base URL was accepted")
	}
	if err := store.SetCodexLB("sk-clb-test", ""); err != nil {
		t.Fatal(err)
	}
	cfg, err = store.ResolveForTest("codex-lb", "", "", "", "")
	if err != nil || cfg.APIKey != "sk-clb-test" || cfg.BaseURL != schema.DefaultCodexLBBaseURL ||
		cfg.Model != schema.DefaultCodexLBModel || cfg.ReasoningEffort != schema.DefaultReasoningEffort {
		t.Fatalf("stored codex-lb test config = %+v, %v", cfg, err)
	}
	if err := store.SetCodexAPIKey("sk-codex-api", CatalogAuthOptions{
		BaseURL: "https://api.example/v1", Model: "gpt-6.2-sol", ReasoningEffort: "xhigh",
	}); err != nil {
		t.Fatal(err)
	}
	cfg, err = store.ResolveForTest("codex", "", "", "", "")
	if err != nil || cfg.APIKey != "sk-codex-api" || cfg.BaseURL != "https://api.example/v1" ||
		cfg.Model != "gpt-6.2-sol" || cfg.ReasoningEffort != "xhigh" {
		t.Fatalf("stored Codex API-key test config = %+v, %v", cfg, err)
	}
	if err := store.SetCodexAuthJSON(testCodexAuth, CatalogAuthOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ResolveForTest("codex", "", "", "", ""); err == nil {
		t.Fatal("auth.json Codex mode was accepted for an API-key probe without an override")
	}
	if cfg, err = store.ResolveForTest("codex", "sk-override", "", "", ""); err != nil ||
		cfg.APIKey != "sk-override" || cfg.BaseURL != schema.DefaultCodexBaseURL {
		t.Fatalf("override Codex API-key test config = %+v, %v", cfg, err)
	}
}

func TestCatalogAuthsCodexModes(t *testing.T) {
	store, _ := catalogAuthFixture(t)
	if err := store.SetCodexAPIKey("sk-codex-api", CatalogAuthOptions{
		BaseURL: "https://api.example/v1", Model: "gpt-6.2-sol", ReasoningEffort: "xhigh",
	}); err != nil {
		t.Fatal(err)
	}
	if status := store.Status(); !status.Codex.Configured || status.Active != schema.AuthProviderCodex ||
		status.Codex.AuthMode != schema.CodexAuthModeAPIKey ||
		status.Codex.BaseURL != "https://api.example/v1" ||
		status.Codex.Model != "gpt-6.2-sol" || status.Codex.ReasoningEffort != "xhigh" {
		t.Fatalf("Codex API-key status = %+v", status)
	}
	auth, err := store.Snapshot()
	if err != nil || auth.CodexAPIKey != "sk-codex-api" || auth.CodexAuth != "" ||
		auth.CodexAuthMode != schema.CodexAuthModeAPIKey {
		t.Fatalf("Codex API-key snapshot = %+v, %v", auth, err)
	}
	// An empty key updates only settings when API-key mode is already stored.
	if err := store.SetCodexAPIKey("", CatalogAuthOptions{
		BaseURL: "https://api2.example/v1", Model: "gpt-5.5", ReasoningEffort: "max",
	}); err != nil {
		t.Fatal(err)
	}
	if key, ok, err := store.Codex(); err != nil || !ok || key != "sk-codex-api" {
		t.Fatalf("Codex key after settings update = %q, %v, %v", key, ok, err)
	}
	if status := store.Status(); status.Codex.BaseURL != "https://api2.example/v1" ||
		status.Codex.Model != "gpt-5.5" || status.Codex.ReasoningEffort != "max" {
		t.Fatalf("Codex API-key settings = %+v", status.Codex)
	}
	if err := store.SetCodexAuthJSON(testCodexAuth, CatalogAuthOptions{
		Model: "gpt-6.3-astra", ReasoningEffort: "low",
	}); err != nil {
		t.Fatal(err)
	}
	if status := store.Status(); status.Codex.AuthMode != schema.CodexAuthModeAuthJSON ||
		status.Codex.Model != "gpt-6.3-astra" || status.Codex.ReasoningEffort != "low" ||
		status.Codex.BaseURL != schema.DefaultCodexBaseURL {
		t.Fatalf("Codex auth.json status = %+v", status)
	}
	auth, err = store.Snapshot()
	if err != nil || auth.CodexAuth != testCodexAuth || auth.CodexAPIKey != "" ||
		auth.CodexAuthMode != schema.CodexAuthModeAuthJSON {
		t.Fatalf("Codex auth.json snapshot = %+v, %v", auth, err)
	}
	if err := store.SetCodexAuthJSON("", CatalogAuthOptions{Model: "gpt-6.1-sol", ReasoningEffort: "high"}); err != nil {
		t.Fatal(err)
	}
	if raw, ok, err := store.Codex(); err != nil || !ok || raw != testCodexAuth {
		t.Fatalf("Codex auth.json after settings update = %q, %v, %v", raw, ok, err)
	}
	if err := store.SetCodexAPIKey("", CatalogAuthOptions{}); err == nil {
		t.Fatal("switching from auth.json to API-key mode without a key was accepted")
	}
}

func TestCatalogAuthsLoadMigratesLegacyRecord(t *testing.T) {
	store, dir := catalogAuthFixture(t)
	if err := store.SetCodex(testCodexAuth); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "catalog.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Owners map[string]map[string]interface{} `json:"owners"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	owner, ok := doc.Owners[catalogAuthDefaultOwner]
	if !ok {
		t.Fatalf("per-owner document missing %s: %s", catalogAuthDefaultOwner, data)
	}
	delete(owner, "active")
	codex, ok := owner["codex"].(map[string]interface{})
	if !ok {
		t.Fatalf("codex record = %#v", owner["codex"])
	}
	delete(codex, "authMode")
	delete(codex, "model")
	delete(codex, "reasoningEffort")
	data, err = json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	reloaded, _ := catalogAuthFixtureAt(t, dir)
	if status := reloaded.Status(); status.Active != schema.AuthProviderCodex ||
		status.Codex.AuthMode != schema.CodexAuthModeAuthJSON ||
		status.Codex.Model != schema.DefaultCodexModel ||
		status.Codex.ReasoningEffort != schema.DefaultReasoningEffort {
		t.Fatalf("migrated status = %+v", status)
	}
}

func TestCatalogAuthsPerOwnerIsolationAndLegacyMigration(t *testing.T) {
	store, dir := catalogAuthFixture(t)
	if err := store.SetCodexAPIKeyFor("admin", "sk-admin-codex", CatalogAuthOptions{
		BaseURL: "https://admin.example/v1", Model: "gpt-6.2-sol", ReasoningEffort: "xhigh",
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetDeepSeekConfigFor("bob", "sk-bob-deepseek", CatalogAuthOptions{
		BaseURL: "https://bob.example/v1", Model: "deepseek-v4-pro", ReasoningEffort: "max",
	}); err != nil {
		t.Fatal(err)
	}
	admin := store.StatusFor("admin")
	if admin.Active != schema.AuthProviderCodex || !admin.Codex.Configured ||
		admin.DeepSeek.Configured || admin.CodexLB.Configured {
		t.Fatalf("admin status = %+v", admin)
	}
	bob := store.StatusFor("bob")
	if bob.Active != schema.AuthProviderDeepSeek || bob.Codex.Configured ||
		!bob.DeepSeek.Configured || bob.CodexLB.Configured {
		t.Fatalf("bob status = %+v", bob)
	}
	adminSnap, err := store.SnapshotFor("admin")
	if err != nil || adminSnap.CodexAPIKey != "sk-admin-codex" || adminSnap.DeepSeekAPIKey != "" {
		t.Fatalf("admin snapshot = %+v, %v", adminSnap, err)
	}
	bobSnap, err := store.SnapshotFor("bob")
	if err != nil || bobSnap.CodexAPIKey != "" || bobSnap.DeepSeekAPIKey != "sk-bob-deepseek" {
		t.Fatalf("bob snapshot = %+v, %v", bobSnap, err)
	}
	// Another account (or an unknown owner, or the normalized empty owner =>
	// admin) never sees the admin's or bob's auth.
	if other, err := store.SnapshotFor("carol"); err != nil || other.HasCredentials() {
		t.Fatalf("carol snapshot = %+v, %v", other, err)
	}
	if aliased, err := store.SnapshotFor(""); err != nil || aliased.CodexAPIKey != "sk-admin-codex" {
		t.Fatalf("empty owner did not resolve to admin: %+v, %v", aliased, err)
	}
	if _, err := store.SnapshotFor("bob"); err != nil {
		t.Fatal(err)
	}
	// set-active is per owner and only accepts a configured provider of that
	// owner.
	if err := store.SetActiveFor("bob", schema.AuthProviderCodex); err == nil {
		t.Fatal("bob active selected an unconfigured provider")
	}
	if err := store.SetActiveFor("bob", schema.AuthProviderDeepSeek); err != nil {
		t.Fatal(err)
	}
	if status := store.StatusFor("bob"); status.Active != schema.AuthProviderDeepSeek {
		t.Fatalf("bob active = %+v", status)
	}
	if status := store.StatusFor("admin"); status.Active != schema.AuthProviderCodex {
		t.Fatalf("admin active changed by bob: %+v", status)
	}
	// Clearing one account's provider leaves the other account untouched.
	if err := store.ClearDeepSeekFor("bob"); err != nil {
		t.Fatal(err)
	}
	if status := store.StatusFor("bob"); status.DeepSeek.Configured || status.Active != "" {
		t.Fatalf("bob status after clear = %+v", status)
	}
	if status := store.StatusFor("admin"); !status.Codex.Configured || status.Active != schema.AuthProviderCodex {
		t.Fatalf("admin status after bob clear = %+v", status)
	}
	// The persisted document is per-owner and never stores plaintext.
	raw, err := os.ReadFile(filepath.Join(dir, "catalog.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"sk-admin-codex", "sk-bob-deepseek"} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("catalog.json stores %q in plaintext", secret)
		}
	}
	var doc struct {
		Version int                       `json:"version"`
		Owners  map[string]map[string]any `json:"owners"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Version != catalogAuthFormatVersion || doc.Owners["admin"] == nil {
		t.Fatalf("saved document = %s", raw)
	}

	// Deleting an account drops its auth record only.
	if err := store.DeleteOwner("bob"); err != nil {
		t.Fatal(err)
	}
	if snap, err := store.SnapshotFor("bob"); err != nil || snap.HasCredentials() {
		t.Fatalf("deleted owner snapshot = %+v, %v", snap, err)
	}
	if snap, err := store.SnapshotFor("admin"); err != nil || snap.CodexAPIKey != "sk-admin-codex" {
		t.Fatalf("admin snapshot after delete = %+v, %v", snap, err)
	}

	// A legacy single-account document loads as the administrator's record.
	legacy, legacyDir := catalogAuthFixture(t)
	if err := legacy.SetDeepSeekConfig("sk-legacy-deepseek", CatalogAuthOptions{
		BaseURL: "https://legacy.example/v1", Model: "deepseek-v4-pro", ReasoningEffort: "max",
	}); err != nil {
		t.Fatal(err)
	}
	legacyPath := filepath.Join(legacyDir, "catalog.json")
	data, err := os.ReadFile(legacyPath)
	if err != nil {
		t.Fatal(err)
	}
	var newDoc map[string]interface{}
	if err := json.Unmarshal(data, &newDoc); err != nil {
		t.Fatal(err)
	}
	owners, _ := newDoc["owners"].(map[string]interface{})
	adminDoc, _ := owners[catalogAuthDefaultOwner].(map[string]interface{})
	if adminDoc == nil {
		t.Fatalf("new document has no admin owner: %s", data)
	}
	if err := os.WriteFile(legacyPath, mustJSON(t, adminDoc), 0600); err != nil {
		t.Fatal(err)
	}
	migrated, _ := catalogAuthFixtureAt(t, legacyDir)
	status := migrated.StatusFor("admin")
	if status.Active != schema.AuthProviderDeepSeek || !status.DeepSeek.Configured {
		t.Fatalf("migrated admin status = %+v", status)
	}
	if snap, err := migrated.SnapshotFor("admin"); err != nil || snap.DeepSeekAPIKey != "sk-legacy-deepseek" {
		t.Fatalf("migrated admin snapshot = %+v, %v", snap, err)
	}
	if snap, err := migrated.SnapshotFor("bob"); err != nil || snap.HasCredentials() {
		t.Fatalf("bob got legacy admin auth: %+v, %v", snap, err)
	}
}

func mustJSON(t *testing.T, value interface{}) []byte {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
