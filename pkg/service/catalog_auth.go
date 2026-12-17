package service

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/danieldin95/lightstar/pkg/schema"
)

const (
	maxCodexAuthBytes   = 256 << 10
	maxProviderKeyBytes = 4 << 10
	maxBaseURLBytes     = 1024
	maxModelBytes       = 256
	maxReasoningBytes   = 32
	catalogKeyFileMode  = 0600
)

var supportedReasoningEfforts = map[string]struct{}{
	"minimal": {},
	"low":     {},
	"medium":  {},
	"high":    {},
	"xhigh":   {},
	"max":     {},
	"ultra":   {},
}

// CatalogAuthOptions are the non-secret settings stored alongside a provider
// credential. Empty values use the provider defaults.
type CatalogAuthOptions struct {
	BaseURL         string
	Model           string
	ReasoningEffort string
}

// CatalogAuthTestConfig is the fully resolved configuration a backend probe
// should use. Overrides are not persisted.
type CatalogAuthTestConfig struct {
	Provider        string
	APIKey          string
	BaseURL         string
	Model           string
	ReasoningEffort string
}

// catalogAuthValue is one sealed credential in catalog.json. Payload holds
// base64(nonce || ciphertext) so the file never contains plaintext keys.
type catalogAuthValue struct {
	Payload         string `json:"payload,omitempty"`
	AuthMode        string `json:"authMode,omitempty"`
	BaseURL         string `json:"baseUrl,omitempty"`
	Model           string `json:"model,omitempty"`
	ReasoningEffort string `json:"reasoningEffort,omitempty"`
	UpdatedAt       string `json:"updatedAt,omitempty"`
}

// catalogAuthRecord is the persisted catalog document.
type catalogAuthRecord struct {
	Active   string           `json:"active,omitempty"`
	Codex    catalogAuthValue `json:"codex"`
	DeepSeek catalogAuthValue `json:"deepseek"`
	CodexLB  catalogAuthValue `json:"codexLb"`
}

// CatalogAuths stores all configured agent credentials that every guest
// bootstrap syncs into the login user's home directory: the Codex auth.json or
// API key, the DeepSeek API key and the codex-lb token. All three may be
// configured at once; Active selects the one bootstrap uses. The store is
// independent of the deploy-key Secrets store and seals each payload with
// catalog.key.
type CatalogAuths struct {
	Lock    sync.RWMutex
	File    string
	KeyFile string
	values  catalogAuthRecord
	key     []byte
}

func (c *CatalogAuths) ensureKeyLocked() error {
	if len(c.key) > 0 {
		return nil
	}
	if c.KeyFile == "" {
		return fmt.Errorf("catalog key file is not configured")
	}
	data, err := os.ReadFile(c.KeyFile)
	if err == nil {
		if len(data) != 32 {
			return fmt.Errorf("catalog key %q must be 32 bytes", c.KeyFile)
		}
		c.key = append([]byte{}, data...)
		return nil
	}
	if !os.IsNotExist(err) {
		return err
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return err
	}
	if err := os.WriteFile(c.KeyFile, key, catalogKeyFileMode); err != nil {
		return err
	}
	c.key = key
	return nil
}

func (c *CatalogAuths) providerValue(provider string) *catalogAuthValue {
	switch provider {
	case schema.AuthProviderCodex:
		return &c.values.Codex
	case schema.AuthProviderDeepSeek:
		return &c.values.DeepSeek
	case schema.AuthProviderCodexLB:
		return &c.values.CodexLB
	default:
		return nil
	}
}

func (c *CatalogAuths) providerConfiguredLocked(provider string) bool {
	value := c.providerValue(provider)
	return value != nil && value.Payload != ""
}

func (c *CatalogAuths) fallbackActiveLocked() string {
	for _, provider := range []string{
		schema.AuthProviderCodex,
		schema.AuthProviderDeepSeek,
		schema.AuthProviderCodexLB,
	} {
		if c.providerConfiguredLocked(provider) {
			return provider
		}
	}
	return ""
}

func effectiveCodexAuthMode(value catalogAuthValue) string {
	if value.AuthMode == schema.CodexAuthModeAPIKey || value.AuthMode == schema.CodexAuthModeAuthJSON {
		return value.AuthMode
	}
	if value.Payload != "" {
		return schema.CodexAuthModeAuthJSON
	}
	return schema.CodexAuthModeAPIKey
}

func providerDefaults(provider string) (name, baseURL, model string, ok bool) {
	switch provider {
	case schema.AuthProviderCodex:
		return provider, schema.DefaultCodexBaseURL, schema.DefaultCodexModel, true
	case schema.AuthProviderDeepSeek:
		return provider, schema.DefaultDeepSeekBaseURL, schema.DefaultDeepSeekModel, true
	case schema.AuthProviderCodexLB:
		return provider, schema.DefaultCodexLBBaseURL, schema.DefaultCodexLBModel, true
	default:
		return provider, "", "", false
	}
}

// Load reads catalog.json and the catalog master key. A missing document is an
// empty catalog so an installation without stored agent credentials starts
// cleanly. Older single-value catalogs are normalized in memory: a sole
// configured provider becomes the active default and raw Codex auth.json is
// recognized as the authjson mode.
func (c *CatalogAuths) Load(file, keyFile string) error {
	c.Lock.Lock()
	defer c.Lock.Unlock()
	c.File = file
	c.KeyFile = keyFile
	c.values = catalogAuthRecord{}
	if err := c.ensureKeyLocked(); err != nil {
		return err
	}
	data, err := os.ReadFile(file)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	var values catalogAuthRecord
	if err := json.Unmarshal(data, &values); err != nil {
		return fmt.Errorf("catalog auth %q: %w", file, err)
	}
	if values.Codex.AuthMode != schema.CodexAuthModeAPIKey && values.Codex.AuthMode != schema.CodexAuthModeAuthJSON {
		if values.Codex.Payload != "" {
			values.Codex.AuthMode = schema.CodexAuthModeAuthJSON
		} else {
			values.Codex.AuthMode = ""
		}
	}
	c.values = values
	if c.values.Active != "" && !c.providerConfiguredLocked(c.values.Active) {
		c.values.Active = ""
	}
	if c.values.Active == "" {
		c.values.Active = c.fallbackActiveLocked()
	}
	return nil
}

func (c *CatalogAuths) saveLocked() error {
	if c.File == "" {
		return nil
	}
	return savePrivateJSON(c.File, c.values)
}

func (c *CatalogAuths) sealLocked(plain string) (string, error) {
	block, err := aes.NewCipher(c.key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	out := append(nonce, gcm.Seal(nil, nonce, []byte(plain), nil)...)
	return base64.StdEncoding.EncodeToString(out), nil
}

func (c *CatalogAuths) openLocked(sealed string) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(sealed)
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(c.key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	if len(raw) < gcm.NonceSize() {
		return "", fmt.Errorf("encrypted catalog auth is truncated")
	}
	plain, err := gcm.Open(nil, raw[:gcm.NonceSize()], raw[gcm.NonceSize():], nil)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

func (c *CatalogAuths) openValueLocked(value catalogAuthValue) (string, bool, error) {
	if value.Payload == "" {
		return "", false, nil
	}
	plain, err := c.openLocked(value.Payload)
	if err != nil {
		return "", false, err
	}
	return plain, true, nil
}

// setValueLocked stores one provider without touching the other providers. A
// catalog with no active provider picks the newly saved provider; an existing
// explicit active selection is preserved.
func (c *CatalogAuths) setValueLocked(provider string, target *catalogAuthValue, value catalogAuthValue) error {
	if err := c.ensureKeyLocked(); err != nil {
		return err
	}
	previous := c.values
	*target = value
	if c.values.Active == "" || !c.providerConfiguredLocked(c.values.Active) {
		c.values.Active = provider
	}
	if err := c.saveLocked(); err != nil {
		c.values = previous
		return err
	}
	return nil
}

func (c *CatalogAuths) setProviderLocked(provider string, target *catalogAuthValue, apiKey string, opts CatalogAuthOptions, defaultBaseURL, defaultModel string) error {
	base, err := validateBaseURL(provider, opts.BaseURL)
	if err != nil {
		return err
	}
	if base == "" {
		base = defaultBaseURL
	}
	model, err := validateModel(provider, opts.Model)
	if err != nil {
		return err
	}
	if model == "" {
		model = defaultModel
	}
	effort, err := validateReasoningEffort(provider, opts.ReasoningEffort)
	if err != nil {
		return err
	}
	if effort == "" {
		effort = schema.DefaultReasoningEffort
	}
	key, keyErr := validateProviderKey(provider, apiKey)
	c.Lock.Lock()
	defer c.Lock.Unlock()
	if err := c.ensureKeyLocked(); err != nil {
		return err
	}
	sealed := target.Payload
	if keyErr != nil {
		if strings.TrimSpace(apiKey) != "" || target.Payload == "" {
			return keyErr
		}
	} else {
		sealed, err = c.sealLocked(key)
		if err != nil {
			return err
		}
	}
	return c.setValueLocked(provider, target, catalogAuthValue{
		Payload:         sealed,
		BaseURL:         base,
		Model:           model,
		ReasoningEffort: effort,
		UpdatedAt:       time.Now().UTC().Format(time.RFC3339),
	})
}

// SetDeepSeek stores the DeepSeek API key and server URL while keeping the
// other configured providers. Empty baseURL uses schema.DefaultDeepSeekBaseURL.
func (c *CatalogAuths) SetDeepSeek(apiKey, baseURL string) error {
	return c.SetDeepSeekConfig(apiKey, CatalogAuthOptions{BaseURL: baseURL})
}

// SetDeepSeekConfig stores the DeepSeek API key, server URL, model and think
// mode. The other providers stay configured.
func (c *CatalogAuths) SetDeepSeekConfig(apiKey string, opts CatalogAuthOptions) error {
	return c.setProviderLocked(schema.AuthProviderDeepSeek, &c.values.DeepSeek, apiKey,
		opts, schema.DefaultDeepSeekBaseURL, schema.DefaultDeepSeekModel)
}

// SetCodexLB stores the codex-lb bearer token and server URL while keeping the
// other configured providers. Empty baseURL uses schema.DefaultCodexLBBaseURL.
func (c *CatalogAuths) SetCodexLB(apiKey, baseURL string) error {
	return c.SetCodexLBConfig(apiKey, CatalogAuthOptions{BaseURL: baseURL})
}

// SetCodexLBConfig stores the codex-lb token, server URL, model and think mode.
// The other providers stay configured.
func (c *CatalogAuths) SetCodexLBConfig(apiKey string, opts CatalogAuthOptions) error {
	return c.setProviderLocked(schema.AuthProviderCodexLB, &c.values.CodexLB, apiKey,
		opts, schema.DefaultCodexLBBaseURL, schema.DefaultCodexLBModel)
}

// validateCodexAuthJSON verifies a raw auth.json document.
func validateCodexAuthJSON(content string) error {
	if len(content) == 0 {
		return fmt.Errorf("codex auth content is required")
	}
	if len(content) > maxCodexAuthBytes {
		return fmt.Errorf("codex auth content must not exceed %d bytes", maxCodexAuthBytes)
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal([]byte(content), &doc); err != nil || doc == nil {
		return fmt.Errorf("codex auth content must be a JSON object")
	}
	if len(doc) == 0 {
		return fmt.Errorf("codex auth content must not be an empty JSON object")
	}
	return nil
}

// SetCodex stores the raw ~/.codex/auth.json document while keeping the other
// providers configured. It must be a JSON object.
func (c *CatalogAuths) SetCodex(content string) error {
	return c.SetCodexAuthJSON(content, CatalogAuthOptions{})
}

// SetCodexAuthJSON stores a raw auth.json document plus the model and think
// mode. An empty content updates only settings when authjson is already the
// stored Codex mode.
func (c *CatalogAuths) SetCodexAuthJSON(content string, opts CatalogAuthOptions) error {
	if content != "" {
		if err := validateCodexAuthJSON(content); err != nil {
			return err
		}
	}
	model, err := validateModel(schema.AuthProviderCodex, opts.Model)
	if err != nil {
		return err
	}
	if model == "" {
		model = schema.DefaultCodexModel
	}
	effort, err := validateReasoningEffort(schema.AuthProviderCodex, opts.ReasoningEffort)
	if err != nil {
		return err
	}
	if effort == "" {
		effort = schema.DefaultReasoningEffort
	}
	c.Lock.Lock()
	defer c.Lock.Unlock()
	if err := c.ensureKeyLocked(); err != nil {
		return err
	}
	sealed := c.values.Codex.Payload
	if content != "" {
		sealed, err = c.sealLocked(content)
		if err != nil {
			return err
		}
	} else if c.values.Codex.Payload == "" || effectiveCodexAuthMode(c.values.Codex) != schema.CodexAuthModeAuthJSON {
		return fmt.Errorf("codex auth content is required")
	}
	return c.setValueLocked(schema.AuthProviderCodex, &c.values.Codex, catalogAuthValue{
		Payload:         sealed,
		AuthMode:        schema.CodexAuthModeAuthJSON,
		Model:           model,
		ReasoningEffort: effort,
		UpdatedAt:       time.Now().UTC().Format(time.RFC3339),
	})
}

// SetCodexAPIKey stores an OpenAI API key that bootstrap writes as Codex's
// API-key auth.json, plus its server URL, model and think mode. An empty key
// updates only settings when apikey is already the stored Codex mode.
func (c *CatalogAuths) SetCodexAPIKey(apiKey string, opts CatalogAuthOptions) error {
	base, err := validateBaseURL(schema.AuthProviderCodex, opts.BaseURL)
	if err != nil {
		return err
	}
	if base == "" {
		base = schema.DefaultCodexBaseURL
	}
	model, err := validateModel(schema.AuthProviderCodex, opts.Model)
	if err != nil {
		return err
	}
	if model == "" {
		model = schema.DefaultCodexModel
	}
	effort, err := validateReasoningEffort(schema.AuthProviderCodex, opts.ReasoningEffort)
	if err != nil {
		return err
	}
	if effort == "" {
		effort = schema.DefaultReasoningEffort
	}
	key, keyErr := validateProviderKey(schema.AuthProviderCodex, apiKey)
	c.Lock.Lock()
	defer c.Lock.Unlock()
	if err := c.ensureKeyLocked(); err != nil {
		return err
	}
	sealed := c.values.Codex.Payload
	if keyErr != nil {
		if strings.TrimSpace(apiKey) != "" || c.values.Codex.Payload == "" ||
			effectiveCodexAuthMode(c.values.Codex) != schema.CodexAuthModeAPIKey {
			return keyErr
		}
	} else {
		sealed, err = c.sealLocked(key)
		if err != nil {
			return err
		}
	}
	return c.setValueLocked(schema.AuthProviderCodex, &c.values.Codex, catalogAuthValue{
		Payload:         sealed,
		AuthMode:        schema.CodexAuthModeAPIKey,
		BaseURL:         base,
		Model:           model,
		ReasoningEffort: effort,
		UpdatedAt:       time.Now().UTC().Format(time.RFC3339),
	})
}

// validateProviderKey keeps provider API keys safe to embed in TOML and on a
// single line.
func validateProviderKey(name, value string) (string, error) {
	key := strings.TrimSpace(value)
	if key == "" {
		return "", fmt.Errorf("%s api key is required", name)
	}
	if len(key) > maxProviderKeyBytes {
		return "", fmt.Errorf("%s api key must not exceed %d bytes", name, maxProviderKeyBytes)
	}
	for _, r := range key {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return "", fmt.Errorf("%s api key must be a single line without whitespace", name)
		}
		if r == '"' || r == '\\' {
			return "", fmt.Errorf("%s api key must not contain double quotes or backslashes", name)
		}
	}
	return key, nil
}

// validateBaseURL normalizes an optional model-backend server URL. Empty means
// the caller applies its default; a custom value must be an absolute http(s)
// URL without credentials, whitespace or control characters.
func validateBaseURL(name, value string) (string, error) {
	baseURL := strings.TrimSpace(value)
	if baseURL == "" {
		return "", nil
	}
	if len(baseURL) > maxBaseURLBytes {
		return "", fmt.Errorf("%s base url must not exceed %d bytes", name, maxBaseURLBytes)
	}
	for _, r := range baseURL {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return "", fmt.Errorf("%s base url must be a single line without whitespace", name)
		}
	}
	parsed, err := url.Parse(baseURL)
	if err != nil {
		return "", fmt.Errorf("%s base url must be an absolute http(s) URL", name)
	}
	scheme := strings.ToLower(parsed.Scheme)
	if parsed.Host == "" || (scheme != "http" && scheme != "https") {
		return "", fmt.Errorf("%s base url must be an absolute http(s) URL", name)
	}
	if parsed.User != nil {
		return "", fmt.Errorf("%s base url must not include credentials", name)
	}
	return baseURL, nil
}

func validateModel(name, value string) (string, error) {
	model := strings.TrimSpace(value)
	if model == "" {
		return "", nil
	}
	if len(model) > maxModelBytes {
		return "", fmt.Errorf("%s model must not exceed %d bytes", name, maxModelBytes)
	}
	for _, r := range model {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return "", fmt.Errorf("%s model must be a single line without whitespace", name)
		}
		if r == '"' || r == '\\' {
			return "", fmt.Errorf("%s model must not contain double quotes or backslashes", name)
		}
	}
	return model, nil
}

func validateReasoningEffort(name, value string) (string, error) {
	effort := strings.ToLower(strings.TrimSpace(value))
	if effort == "" {
		return "", nil
	}
	if len(effort) > maxReasoningBytes {
		return "", fmt.Errorf("%s reasoning effort is too long", name)
	}
	if _, ok := supportedReasoningEfforts[effort]; !ok {
		return "", fmt.Errorf("%s reasoning effort %q is not supported", name, value)
	}
	return effort, nil
}

func effectiveBaseURL(stored, fallback string) string {
	if value := strings.TrimSpace(stored); value != "" {
		return value
	}
	return fallback
}

func effectiveModel(stored, fallback string) string {
	if value := strings.TrimSpace(stored); value != "" {
		return value
	}
	return fallback
}

func effectiveReasoningEffort(stored string) string {
	if value := strings.TrimSpace(stored); value != "" {
		return value
	}
	return schema.DefaultReasoningEffort
}

// Codex returns the stored auth.json or API key payload, or empty when none is
// stored.
func (c *CatalogAuths) Codex() (string, bool, error) {
	c.Lock.Lock()
	defer c.Lock.Unlock()
	return c.openValueLocked(c.values.Codex)
}

// DeepSeek returns the stored DeepSeek API key, or empty when none is stored.
func (c *CatalogAuths) DeepSeek() (string, bool, error) {
	c.Lock.Lock()
	defer c.Lock.Unlock()
	return c.openValueLocked(c.values.DeepSeek)
}

// CodexLB returns the stored codex-lb bearer token, or empty when none is stored.
func (c *CatalogAuths) CodexLB() (string, bool, error) {
	c.Lock.Lock()
	defer c.Lock.Unlock()
	return c.openValueLocked(c.values.CodexLB)
}

// Snapshot returns every plaintext credential and effective setting for one
// bootstrap run. Missing credentials are empty strings.
func (c *CatalogAuths) Snapshot() (schema.CatalogAuthExport, error) {
	c.Lock.Lock()
	defer c.Lock.Unlock()
	codex, _, err := c.openValueLocked(c.values.Codex)
	if err != nil {
		return schema.CatalogAuthExport{}, err
	}
	deepseek, _, err := c.openValueLocked(c.values.DeepSeek)
	if err != nil {
		return schema.CatalogAuthExport{}, err
	}
	codexLB, _, err := c.openValueLocked(c.values.CodexLB)
	if err != nil {
		return schema.CatalogAuthExport{}, err
	}
	out := schema.CatalogAuthExport{
		Active:                  c.values.Active,
		CodexAuthMode:           effectiveCodexAuthMode(c.values.Codex),
		CodexBaseURL:            effectiveBaseURL(c.values.Codex.BaseURL, schema.DefaultCodexBaseURL),
		CodexModel:              effectiveModel(c.values.Codex.Model, schema.DefaultCodexModel),
		CodexReasoningEffort:    effectiveReasoningEffort(c.values.Codex.ReasoningEffort),
		DeepSeekAPIKey:          deepseek,
		DeepSeekBaseURL:         effectiveBaseURL(c.values.DeepSeek.BaseURL, schema.DefaultDeepSeekBaseURL),
		DeepSeekModel:           effectiveModel(c.values.DeepSeek.Model, schema.DefaultDeepSeekModel),
		DeepSeekReasoningEffort: effectiveReasoningEffort(c.values.DeepSeek.ReasoningEffort),
		CodexLBToken:            codexLB,
		CodexLBBaseURL:          effectiveBaseURL(c.values.CodexLB.BaseURL, schema.DefaultCodexLBBaseURL),
		CodexLBModel:            effectiveModel(c.values.CodexLB.Model, schema.DefaultCodexLBModel),
		CodexLBReasoningEffort:  effectiveReasoningEffort(c.values.CodexLB.ReasoningEffort),
	}
	if out.CodexAuthMode == schema.CodexAuthModeAPIKey {
		out.CodexAPIKey = codex
	} else {
		out.CodexAuth = codex
	}
	return out, nil
}

// ResolveForTest returns the configuration a provider test should use. Optional
// overrides are validated but never written to the catalog.
func (c *CatalogAuths) ResolveForTest(provider, apiKeyOverride, baseURLOverride, modelOverride, reasoningOverride string) (CatalogAuthTestConfig, error) {
	_, defaultBaseURL, defaultModel, ok := providerDefaults(provider)
	if !ok {
		return CatalogAuthTestConfig{}, fmt.Errorf("unsupported catalog auth provider %q", provider)
	}
	base, err := validateBaseURL(provider, baseURLOverride)
	if err != nil {
		return CatalogAuthTestConfig{}, err
	}
	model, err := validateModel(provider, modelOverride)
	if err != nil {
		return CatalogAuthTestConfig{}, err
	}
	effort, err := validateReasoningEffort(provider, reasoningOverride)
	if err != nil {
		return CatalogAuthTestConfig{}, err
	}
	keyOverride := strings.TrimSpace(apiKeyOverride)
	if keyOverride != "" {
		keyOverride, err = validateProviderKey(provider, keyOverride)
		if err != nil {
			return CatalogAuthTestConfig{}, err
		}
	}
	c.Lock.Lock()
	defer c.Lock.Unlock()
	target := c.providerValue(provider)
	if target == nil {
		return CatalogAuthTestConfig{}, fmt.Errorf("unsupported catalog auth provider %q", provider)
	}
	key := keyOverride
	if key == "" {
		if provider == schema.AuthProviderCodex && effectiveCodexAuthMode(*target) != schema.CodexAuthModeAPIKey {
			return CatalogAuthTestConfig{}, fmt.Errorf("codex api key auth is required")
		}
		stored, configured, err := c.openValueLocked(*target)
		if err != nil {
			return CatalogAuthTestConfig{}, err
		}
		if !configured || stored == "" {
			return CatalogAuthTestConfig{}, fmt.Errorf("%s api key is required", provider)
		}
		key = stored
	}
	if base == "" {
		base = effectiveBaseURL(target.BaseURL, defaultBaseURL)
	}
	if model == "" {
		model = effectiveModel(target.Model, defaultModel)
	}
	if effort == "" {
		effort = effectiveReasoningEffort(target.ReasoningEffort)
	}
	return CatalogAuthTestConfig{
		Provider:        provider,
		APIKey:          key,
		BaseURL:         base,
		Model:           model,
		ReasoningEffort: effort,
	}, nil
}

// SetActive selects the provider bootstrap uses. The provider must be
// configured.
func (c *CatalogAuths) SetActive(provider string) error {
	c.Lock.Lock()
	defer c.Lock.Unlock()
	if provider != schema.AuthProviderCodex &&
		provider != schema.AuthProviderDeepSeek &&
		provider != schema.AuthProviderCodexLB {
		return fmt.Errorf("unsupported catalog auth provider %q", provider)
	}
	if !c.providerConfiguredLocked(provider) {
		return fmt.Errorf("%s is not configured", provider)
	}
	previous := c.values.Active
	c.values.Active = provider
	if err := c.saveLocked(); err != nil {
		c.values.Active = previous
		return err
	}
	return nil
}

// Status returns the public metadata of all stored credentials.
func (c *CatalogAuths) Status() schema.CatalogAuthStatus {
	c.Lock.RLock()
	defer c.Lock.RUnlock()
	active := c.values.Active
	if active != "" && !c.providerConfiguredLocked(active) {
		active = ""
	}
	return schema.CatalogAuthStatus{
		Active: active,
		Codex: schema.CatalogAuthEntry{
			Configured:      c.values.Codex.Payload != "",
			UpdatedAt:       c.values.Codex.UpdatedAt,
			AuthMode:        effectiveCodexAuthMode(c.values.Codex),
			BaseURL:         effectiveBaseURL(c.values.Codex.BaseURL, schema.DefaultCodexBaseURL),
			Model:           effectiveModel(c.values.Codex.Model, schema.DefaultCodexModel),
			ReasoningEffort: effectiveReasoningEffort(c.values.Codex.ReasoningEffort),
		},
		DeepSeek: schema.CatalogAuthEntry{
			Configured:      c.values.DeepSeek.Payload != "",
			UpdatedAt:       c.values.DeepSeek.UpdatedAt,
			BaseURL:         effectiveBaseURL(c.values.DeepSeek.BaseURL, schema.DefaultDeepSeekBaseURL),
			Model:           effectiveModel(c.values.DeepSeek.Model, schema.DefaultDeepSeekModel),
			ReasoningEffort: effectiveReasoningEffort(c.values.DeepSeek.ReasoningEffort),
		},
		CodexLB: schema.CatalogAuthEntry{
			Configured:      c.values.CodexLB.Payload != "",
			UpdatedAt:       c.values.CodexLB.UpdatedAt,
			BaseURL:         effectiveBaseURL(c.values.CodexLB.BaseURL, schema.DefaultCodexLBBaseURL),
			Model:           effectiveModel(c.values.CodexLB.Model, schema.DefaultCodexLBModel),
			ReasoningEffort: effectiveReasoningEffort(c.values.CodexLB.ReasoningEffort),
		},
	}
}

func (c *CatalogAuths) clearProviderLocked(provider string, target *catalogAuthValue) error {
	previous := c.values
	*target = catalogAuthValue{}
	if c.values.Active == provider {
		c.values.Active = c.fallbackActiveLocked()
	}
	if err := c.saveLocked(); err != nil {
		c.values = previous
		return err
	}
	return nil
}

// ClearCodex removes the stored Codex credential.
func (c *CatalogAuths) ClearCodex() error {
	c.Lock.Lock()
	defer c.Lock.Unlock()
	return c.clearProviderLocked(schema.AuthProviderCodex, &c.values.Codex)
}

// ClearDeepSeek removes the stored DeepSeek API key.
func (c *CatalogAuths) ClearDeepSeek() error {
	c.Lock.Lock()
	defer c.Lock.Unlock()
	return c.clearProviderLocked(schema.AuthProviderDeepSeek, &c.values.DeepSeek)
}

// ClearCodexLB removes the stored codex-lb bearer token.
func (c *CatalogAuths) ClearCodexLB() error {
	c.Lock.Lock()
	defer c.Lock.Unlock()
	return c.clearProviderLocked(schema.AuthProviderCodexLB, &c.values.CodexLB)
}
