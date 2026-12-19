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

	// catalogAuthFormatVersion is the per-owner catalog document version. An
	// older document stores one account at the top level; Load migrates that
	// record to the administrator account.
	catalogAuthFormatVersion = 2
	// catalogAuthDefaultOwner is the administrator account that owns the
	// legacy single-account catalog and the default for the legacy helpers.
	catalogAuthDefaultOwner = schema.DefaultOwner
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

// catalogAuthRecord is one account's persisted Codex auth document.
type catalogAuthRecord struct {
	Active   string           `json:"active,omitempty"`
	Codex    catalogAuthValue `json:"codex"`
	DeepSeek catalogAuthValue `json:"deepseek"`
	CodexLB  catalogAuthValue `json:"codexLb"`
}

// catalogAuthDocument is the per-owner catalog document. Owners holds one
// record per manager account; legacy documents with the record fields at the
// top level are read as the administrator's record.
type catalogAuthDocument struct {
	Version int                           `json:"version,omitempty"`
	Owners  map[string]*catalogAuthRecord `json:"owners"`
}

// CatalogAuths stores the agent credentials for every account that guest
// bootstrap syncs into the login user's home directory: the Codex auth.json or
// API key, the DeepSeek API key and the codex-lb token. Each account (admin and
// guests) has its own record; environments use the auth of their owner and an
// unconfigured owner gets no Codex auth. All three providers may be configured
// at once per account; Active selects the one bootstrap uses. The store is
// independent of the deploy-key Secrets store and seals each payload with
// catalog.key.
type CatalogAuths struct {
	Lock    sync.RWMutex
	File    string
	KeyFile string
	owners  map[string]*catalogAuthRecord
	key     []byte
}

func normalizeCatalogAuthOwner(owner string) string {
	return schema.NormalizeOwner(owner)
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

func catalogAuthValueEmpty(value catalogAuthValue) bool {
	return value == (catalogAuthValue{})
}

func catalogAuthRecordEmpty(record *catalogAuthRecord) bool {
	if record == nil {
		return true
	}
	return record.Active == "" &&
		catalogAuthValueEmpty(record.Codex) &&
		catalogAuthValueEmpty(record.DeepSeek) &&
		catalogAuthValueEmpty(record.CodexLB)
}

func cloneCatalogAuthOwners(src map[string]*catalogAuthRecord) map[string]*catalogAuthRecord {
	out := make(map[string]*catalogAuthRecord, len(src))
	for name, record := range src {
		if record == nil {
			continue
		}
		copied := *record
		out[name] = &copied
	}
	return out
}

func (c *CatalogAuths) recordLocked(owner string) *catalogAuthRecord {
	if c.owners == nil {
		return nil
	}
	return c.owners[normalizeCatalogAuthOwner(owner)]
}

func (c *CatalogAuths) viewLocked(owner string) catalogAuthRecord {
	if record := c.recordLocked(owner); record != nil {
		return *record
	}
	return catalogAuthRecord{}
}

func (c *CatalogAuths) ensureOwnerLocked(owner string) *catalogAuthRecord {
	if c.owners == nil {
		c.owners = make(map[string]*catalogAuthRecord)
	}
	keyName := normalizeCatalogAuthOwner(owner)
	record := c.owners[keyName]
	if record == nil {
		record = &catalogAuthRecord{}
		c.owners[keyName] = record
	}
	return record
}

// pruneOwnerLocked drops an account record that has no remaining credentials
// or settings after a clear.
func (c *CatalogAuths) pruneOwnerLocked(owner string) {
	keyName := normalizeCatalogAuthOwner(owner)
	if record := c.owners[keyName]; record != nil && catalogAuthRecordEmpty(record) {
		delete(c.owners, keyName)
	}
}

func providerValue(record *catalogAuthRecord, provider string) *catalogAuthValue {
	if record == nil {
		return nil
	}
	switch provider {
	case schema.AuthProviderCodex:
		return &record.Codex
	case schema.AuthProviderDeepSeek:
		return &record.DeepSeek
	case schema.AuthProviderCodexLB:
		return &record.CodexLB
	default:
		return nil
	}
}

func providerConfigured(record *catalogAuthRecord, provider string) bool {
	value := providerValue(record, provider)
	return value != nil && value.Payload != ""
}

func fallbackActive(record *catalogAuthRecord) string {
	for _, provider := range []string{
		schema.AuthProviderCodex,
		schema.AuthProviderDeepSeek,
		schema.AuthProviderCodexLB,
	} {
		if providerConfigured(record, provider) {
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

// normalizeCatalogAuthRecord normalizes one account record in memory: a raw
// Codex auth.json is recognized as the authjson mode, and the active default
// falls back to the first configured provider.
func normalizeCatalogAuthRecord(record *catalogAuthRecord) {
	if record == nil {
		return
	}
	if record.Codex.AuthMode != schema.CodexAuthModeAPIKey && record.Codex.AuthMode != schema.CodexAuthModeAuthJSON {
		if record.Codex.Payload != "" {
			record.Codex.AuthMode = schema.CodexAuthModeAuthJSON
		} else {
			record.Codex.AuthMode = ""
		}
	}
	if record.Active != "" && !providerConfigured(record, record.Active) {
		record.Active = ""
	}
	if record.Active == "" {
		record.Active = fallbackActive(record)
	}
}

// Load reads catalog.json and the catalog master key. A missing document is an
// empty catalog so an installation without stored agent credentials starts
// cleanly. A legacy single-account document is loaded as the administrator's
// record; the file is rewritten in the per-owner format on the next save.
func (c *CatalogAuths) Load(file, keyFile string) error {
	c.Lock.Lock()
	defer c.Lock.Unlock()
	c.File = file
	c.KeyFile = keyFile
	c.owners = make(map[string]*catalogAuthRecord)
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
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return fmt.Errorf("catalog auth %q: %w", file, err)
	}
	if ownersRaw, ok := raw["owners"]; ok {
		var owners map[string]*catalogAuthRecord
		if err := json.Unmarshal(ownersRaw, &owners); err != nil {
			return fmt.Errorf("catalog auth %q: %w", file, err)
		}
		c.owners = owners
	} else {
		var legacy catalogAuthRecord
		if err := json.Unmarshal(data, &legacy); err != nil {
			return fmt.Errorf("catalog auth %q: %w", file, err)
		}
		if !catalogAuthRecordEmpty(&legacy) {
			c.owners[catalogAuthDefaultOwner] = &legacy
		}
	}
	if c.owners == nil {
		c.owners = make(map[string]*catalogAuthRecord)
	}
	for name, record := range c.owners {
		if record == nil {
			delete(c.owners, name)
			continue
		}
		normalizeCatalogAuthRecord(record)
		if catalogAuthRecordEmpty(record) {
			delete(c.owners, name)
		}
	}
	return nil
}

func (c *CatalogAuths) saveLocked() error {
	if c.File == "" {
		return nil
	}
	if c.owners == nil {
		c.owners = make(map[string]*catalogAuthRecord)
	}
	return savePrivateJSON(c.File, catalogAuthDocument{
		Version: catalogAuthFormatVersion,
		Owners:  c.owners,
	})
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

// setProviderValueLocked stores one validated provider value into the owner's
// record. The first configured provider becomes the active default; an
// existing valid selection is preserved. On a save failure the whole owners
// map is rolled back.
func (c *CatalogAuths) setProviderValueLocked(owner, provider string, value catalogAuthValue, previous map[string]*catalogAuthRecord) error {
	record := c.ensureOwnerLocked(owner)
	target := providerValue(record, provider)
	if target == nil {
		c.owners = previous
		return fmt.Errorf("unsupported catalog auth provider %q", provider)
	}
	*target = value
	if record.Active == "" || !providerConfigured(record, record.Active) {
		record.Active = provider
	}
	if err := c.saveLocked(); err != nil {
		c.owners = previous
		return err
	}
	return nil
}

func (c *CatalogAuths) setProviderKeyFor(owner, provider, apiKey string, opts CatalogAuthOptions, defaultBaseURL, defaultModel string) error {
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
	var existing catalogAuthValue
	if record := c.recordLocked(owner); record != nil {
		if target := providerValue(record, provider); target != nil {
			existing = *target
		}
	}
	sealed := existing.Payload
	if keyErr != nil {
		if strings.TrimSpace(apiKey) != "" || existing.Payload == "" {
			return keyErr
		}
	} else {
		sealed, err = c.sealLocked(key)
		if err != nil {
			return err
		}
	}
	previous := cloneCatalogAuthOwners(c.owners)
	return c.setProviderValueLocked(owner, provider, catalogAuthValue{
		Payload:         sealed,
		BaseURL:         base,
		Model:           model,
		ReasoningEffort: effort,
		UpdatedAt:       time.Now().UTC().Format(time.RFC3339),
	}, previous)
}

// SetDeepSeekFor stores the DeepSeek API key and server URL for one account.
// Empty baseURL uses schema.DefaultDeepSeekBaseURL.
func (c *CatalogAuths) SetDeepSeekFor(owner, apiKey, baseURL string) error {
	return c.SetDeepSeekConfigFor(owner, apiKey, CatalogAuthOptions{BaseURL: baseURL})
}

// SetDeepSeekConfigFor stores the DeepSeek API key, server URL, model and think
// mode for one account; the account's other providers stay configured.
func (c *CatalogAuths) SetDeepSeekConfigFor(owner, apiKey string, opts CatalogAuthOptions) error {
	return c.setProviderKeyFor(owner, schema.AuthProviderDeepSeek, apiKey, opts,
		schema.DefaultDeepSeekBaseURL, schema.DefaultDeepSeekModel)
}

// SetCodexLBFor stores the codex-lb bearer token and server URL for one account.
func (c *CatalogAuths) SetCodexLBFor(owner, apiKey, baseURL string) error {
	return c.SetCodexLBConfigFor(owner, apiKey, CatalogAuthOptions{BaseURL: baseURL})
}

// SetCodexLBConfigFor stores the codex-lb token, server URL, model and think
// mode for one account; the account's other providers stay configured.
func (c *CatalogAuths) SetCodexLBConfigFor(owner, apiKey string, opts CatalogAuthOptions) error {
	return c.setProviderKeyFor(owner, schema.AuthProviderCodexLB, apiKey, opts,
		schema.DefaultCodexLBBaseURL, schema.DefaultCodexLBModel)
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

// SetCodexFor stores a raw ~/.codex/auth.json document for one account.
func (c *CatalogAuths) SetCodexFor(owner, content string) error {
	return c.SetCodexAuthJSONFor(owner, content, CatalogAuthOptions{})
}

// SetCodexAuthJSONFor stores a raw auth.json document plus the model and think
// mode for one account. An empty content updates only settings when authjson is
// already the stored Codex mode.
func (c *CatalogAuths) SetCodexAuthJSONFor(owner, content string, opts CatalogAuthOptions) error {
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
	var existing catalogAuthValue
	if record := c.recordLocked(owner); record != nil {
		existing = record.Codex
	}
	sealed := existing.Payload
	if content != "" {
		sealed, err = c.sealLocked(content)
		if err != nil {
			return err
		}
	} else if existing.Payload == "" || effectiveCodexAuthMode(existing) != schema.CodexAuthModeAuthJSON {
		return fmt.Errorf("codex auth content is required")
	}
	previous := cloneCatalogAuthOwners(c.owners)
	return c.setProviderValueLocked(owner, schema.AuthProviderCodex, catalogAuthValue{
		Payload:         sealed,
		AuthMode:        schema.CodexAuthModeAuthJSON,
		Model:           model,
		ReasoningEffort: effort,
		UpdatedAt:       time.Now().UTC().Format(time.RFC3339),
	}, previous)
}

// SetCodexAPIKeyFor stores an OpenAI API key that bootstrap writes as Codex's
// API-key auth.json, plus its server URL, model and think mode for one account.
// An empty key updates only settings when apikey is already the stored mode.
func (c *CatalogAuths) SetCodexAPIKeyFor(owner, apiKey string, opts CatalogAuthOptions) error {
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
	var existing catalogAuthValue
	if record := c.recordLocked(owner); record != nil {
		existing = record.Codex
	}
	sealed := existing.Payload
	if keyErr != nil {
		if strings.TrimSpace(apiKey) != "" || existing.Payload == "" ||
			effectiveCodexAuthMode(existing) != schema.CodexAuthModeAPIKey {
			return keyErr
		}
	} else {
		sealed, err = c.sealLocked(key)
		if err != nil {
			return err
		}
	}
	previous := cloneCatalogAuthOwners(c.owners)
	return c.setProviderValueLocked(owner, schema.AuthProviderCodex, catalogAuthValue{
		Payload:         sealed,
		AuthMode:        schema.CodexAuthModeAPIKey,
		BaseURL:         base,
		Model:           model,
		ReasoningEffort: effort,
		UpdatedAt:       time.Now().UTC().Format(time.RFC3339),
	}, previous)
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

// CodexFor returns the stored auth.json or API key payload for one account, or
// empty when none is stored.
func (c *CatalogAuths) CodexFor(owner string) (string, bool, error) {
	c.Lock.Lock()
	defer c.Lock.Unlock()
	record := c.recordLocked(owner)
	if record == nil {
		return "", false, nil
	}
	return c.openValueLocked(record.Codex)
}

// DeepSeekFor returns the stored DeepSeek API key for one account.
func (c *CatalogAuths) DeepSeekFor(owner string) (string, bool, error) {
	c.Lock.Lock()
	defer c.Lock.Unlock()
	record := c.recordLocked(owner)
	if record == nil {
		return "", false, nil
	}
	return c.openValueLocked(record.DeepSeek)
}

// CodexLBFor returns the stored codex-lb bearer token for one account.
func (c *CatalogAuths) CodexLBFor(owner string) (string, bool, error) {
	c.Lock.Lock()
	defer c.Lock.Unlock()
	record := c.recordLocked(owner)
	if record == nil {
		return "", false, nil
	}
	return c.openValueLocked(record.CodexLB)
}

// SnapshotFor returns every plaintext credential and effective setting of one
// account for one bootstrap run. Missing credentials are empty strings.
func (c *CatalogAuths) SnapshotFor(owner string) (schema.CatalogAuthExport, error) {
	c.Lock.Lock()
	defer c.Lock.Unlock()
	record := c.viewLocked(owner)
	codex, _, err := c.openValueLocked(record.Codex)
	if err != nil {
		return schema.CatalogAuthExport{}, err
	}
	deepseek, _, err := c.openValueLocked(record.DeepSeek)
	if err != nil {
		return schema.CatalogAuthExport{}, err
	}
	codexLB, _, err := c.openValueLocked(record.CodexLB)
	if err != nil {
		return schema.CatalogAuthExport{}, err
	}
	out := schema.CatalogAuthExport{
		Active:                  record.Active,
		CodexAuthMode:           effectiveCodexAuthMode(record.Codex),
		CodexBaseURL:            effectiveBaseURL(record.Codex.BaseURL, schema.DefaultCodexBaseURL),
		CodexModel:              effectiveModel(record.Codex.Model, schema.DefaultCodexModel),
		CodexReasoningEffort:    effectiveReasoningEffort(record.Codex.ReasoningEffort),
		DeepSeekAPIKey:          deepseek,
		DeepSeekBaseURL:         effectiveBaseURL(record.DeepSeek.BaseURL, schema.DefaultDeepSeekBaseURL),
		DeepSeekModel:           effectiveModel(record.DeepSeek.Model, schema.DefaultDeepSeekModel),
		DeepSeekReasoningEffort: effectiveReasoningEffort(record.DeepSeek.ReasoningEffort),
		CodexLBToken:            codexLB,
		CodexLBBaseURL:          effectiveBaseURL(record.CodexLB.BaseURL, schema.DefaultCodexLBBaseURL),
		CodexLBModel:            effectiveModel(record.CodexLB.Model, schema.DefaultCodexLBModel),
		CodexLBReasoningEffort:  effectiveReasoningEffort(record.CodexLB.ReasoningEffort),
	}
	if out.CodexAuthMode == schema.CodexAuthModeAPIKey {
		out.CodexAPIKey = codex
	} else {
		out.CodexAuth = codex
	}
	return out, nil
}

// ResolveForTestFor returns the configuration a provider test should use for
// one account. Optional overrides are validated but never written to the
// catalog.
func (c *CatalogAuths) ResolveForTestFor(owner, provider, apiKeyOverride, baseURLOverride, modelOverride, reasoningOverride string) (CatalogAuthTestConfig, error) {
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
	record := c.recordLocked(owner)
	target := providerValue(record, provider)
	if target == nil {
		target = &catalogAuthValue{}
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

// SetActiveFor selects the provider bootstrap uses for one account. The
// provider must already be configured on that account.
func (c *CatalogAuths) SetActiveFor(owner, provider string) error {
	c.Lock.Lock()
	defer c.Lock.Unlock()
	if provider != schema.AuthProviderCodex &&
		provider != schema.AuthProviderDeepSeek &&
		provider != schema.AuthProviderCodexLB {
		return fmt.Errorf("unsupported catalog auth provider %q", provider)
	}
	record := c.recordLocked(owner)
	if record == nil || !providerConfigured(record, provider) {
		return fmt.Errorf("%s is not configured", provider)
	}
	previous := cloneCatalogAuthOwners(c.owners)
	record = c.ensureOwnerLocked(owner)
	record.Active = provider
	if err := c.saveLocked(); err != nil {
		c.owners = previous
		return err
	}
	return nil
}

// StatusFor returns the public metadata of one account's stored credentials.
func (c *CatalogAuths) StatusFor(owner string) schema.CatalogAuthStatus {
	c.Lock.RLock()
	defer c.Lock.RUnlock()
	record := c.viewLocked(owner)
	active := record.Active
	if active != "" && !providerConfigured(&record, active) {
		active = ""
	}
	return schema.CatalogAuthStatus{
		Active: active,
		Codex: schema.CatalogAuthEntry{
			Configured:      record.Codex.Payload != "",
			UpdatedAt:       record.Codex.UpdatedAt,
			AuthMode:        effectiveCodexAuthMode(record.Codex),
			BaseURL:         effectiveBaseURL(record.Codex.BaseURL, schema.DefaultCodexBaseURL),
			Model:           effectiveModel(record.Codex.Model, schema.DefaultCodexModel),
			ReasoningEffort: effectiveReasoningEffort(record.Codex.ReasoningEffort),
		},
		DeepSeek: schema.CatalogAuthEntry{
			Configured:      record.DeepSeek.Payload != "",
			UpdatedAt:       record.DeepSeek.UpdatedAt,
			BaseURL:         effectiveBaseURL(record.DeepSeek.BaseURL, schema.DefaultDeepSeekBaseURL),
			Model:           effectiveModel(record.DeepSeek.Model, schema.DefaultDeepSeekModel),
			ReasoningEffort: effectiveReasoningEffort(record.DeepSeek.ReasoningEffort),
		},
		CodexLB: schema.CatalogAuthEntry{
			Configured:      record.CodexLB.Payload != "",
			UpdatedAt:       record.CodexLB.UpdatedAt,
			BaseURL:         effectiveBaseURL(record.CodexLB.BaseURL, schema.DefaultCodexLBBaseURL),
			Model:           effectiveModel(record.CodexLB.Model, schema.DefaultCodexLBModel),
			ReasoningEffort: effectiveReasoningEffort(record.CodexLB.ReasoningEffort),
		},
	}
}

func (c *CatalogAuths) clearProviderFor(owner, provider string) error {
	c.Lock.Lock()
	defer c.Lock.Unlock()
	if record := c.recordLocked(owner); record == nil {
		return nil
	}
	previous := cloneCatalogAuthOwners(c.owners)
	record := c.ensureOwnerLocked(owner)
	target := providerValue(record, provider)
	if target == nil {
		c.owners = previous
		return fmt.Errorf("unsupported catalog auth provider %q", provider)
	}
	*target = catalogAuthValue{}
	if record.Active == provider {
		record.Active = fallbackActive(record)
	}
	c.pruneOwnerLocked(owner)
	if err := c.saveLocked(); err != nil {
		c.owners = previous
		return err
	}
	return nil
}

// ClearCodexFor removes one account's stored Codex credential.
func (c *CatalogAuths) ClearCodexFor(owner string) error {
	return c.clearProviderFor(owner, schema.AuthProviderCodex)
}

// ClearDeepSeekFor removes one account's stored DeepSeek API key.
func (c *CatalogAuths) ClearDeepSeekFor(owner string) error {
	return c.clearProviderFor(owner, schema.AuthProviderDeepSeek)
}

// ClearCodexLBFor removes one account's stored codex-lb bearer token.
func (c *CatalogAuths) ClearCodexLBFor(owner string) error {
	return c.clearProviderFor(owner, schema.AuthProviderCodexLB)
}

// DeleteOwner removes every Codex auth record owned by an account (used when
// the account is deleted).
func (c *CatalogAuths) DeleteOwner(owner string) error {
	c.Lock.Lock()
	defer c.Lock.Unlock()
	keyName := normalizeCatalogAuthOwner(owner)
	if c.owners == nil {
		return nil
	}
	if _, exists := c.owners[keyName]; !exists {
		return nil
	}
	previous := cloneCatalogAuthOwners(c.owners)
	delete(c.owners, keyName)
	if err := c.saveLocked(); err != nil {
		c.owners = previous
		return err
	}
	return nil
}

// The methods below keep the pre-per-owner API: they operate on the
// administrator account (the owner of the legacy single-account catalog) and
// are used by tests and older callers. New code should call the *For methods
// with the account that owns the environment or the requested auth.

// Codex returns the administrator account's stored Codex payload.
func (c *CatalogAuths) Codex() (string, bool, error) {
	return c.CodexFor(catalogAuthDefaultOwner)
}

// DeepSeek returns the administrator account's stored DeepSeek API key.
func (c *CatalogAuths) DeepSeek() (string, bool, error) {
	return c.DeepSeekFor(catalogAuthDefaultOwner)
}

// CodexLB returns the administrator account's stored codex-lb bearer token.
func (c *CatalogAuths) CodexLB() (string, bool, error) {
	return c.CodexLBFor(catalogAuthDefaultOwner)
}

// Status returns the administrator account's public metadata.
func (c *CatalogAuths) Status() schema.CatalogAuthStatus {
	return c.StatusFor(catalogAuthDefaultOwner)
}

// Snapshot returns the administrator account's plaintext snapshot.
func (c *CatalogAuths) Snapshot() (schema.CatalogAuthExport, error) {
	return c.SnapshotFor(catalogAuthDefaultOwner)
}

// SetDeepSeek stores the administrator account's DeepSeek API key and URL.
func (c *CatalogAuths) SetDeepSeek(apiKey, baseURL string) error {
	return c.SetDeepSeekConfigFor(catalogAuthDefaultOwner, apiKey, CatalogAuthOptions{BaseURL: baseURL})
}

// SetDeepSeekConfig stores the administrator account's DeepSeek settings.
func (c *CatalogAuths) SetDeepSeekConfig(apiKey string, opts CatalogAuthOptions) error {
	return c.SetDeepSeekConfigFor(catalogAuthDefaultOwner, apiKey, opts)
}

// SetCodexLB stores the administrator account's codex-lb token and URL.
func (c *CatalogAuths) SetCodexLB(apiKey, baseURL string) error {
	return c.SetCodexLBConfigFor(catalogAuthDefaultOwner, apiKey, CatalogAuthOptions{BaseURL: baseURL})
}

// SetCodexLBConfig stores the administrator account's codex-lb settings.
func (c *CatalogAuths) SetCodexLBConfig(apiKey string, opts CatalogAuthOptions) error {
	return c.SetCodexLBConfigFor(catalogAuthDefaultOwner, apiKey, opts)
}

// SetCodex stores the administrator account's raw auth.json document.
func (c *CatalogAuths) SetCodex(content string) error {
	return c.SetCodexAuthJSONFor(catalogAuthDefaultOwner, content, CatalogAuthOptions{})
}

// SetCodexAuthJSON stores the administrator account's auth.json and settings.
func (c *CatalogAuths) SetCodexAuthJSON(content string, opts CatalogAuthOptions) error {
	return c.SetCodexAuthJSONFor(catalogAuthDefaultOwner, content, opts)
}

// SetCodexAPIKey stores the administrator account's API-key Codex mode.
func (c *CatalogAuths) SetCodexAPIKey(apiKey string, opts CatalogAuthOptions) error {
	return c.SetCodexAPIKeyFor(catalogAuthDefaultOwner, apiKey, opts)
}

// ResolveForTest resolves a provider test against the administrator account.
func (c *CatalogAuths) ResolveForTest(provider, apiKeyOverride, baseURLOverride, modelOverride, reasoningOverride string) (CatalogAuthTestConfig, error) {
	return c.ResolveForTestFor(catalogAuthDefaultOwner, provider, apiKeyOverride, baseURLOverride, modelOverride, reasoningOverride)
}

// SetActive selects the administrator account's active provider.
func (c *CatalogAuths) SetActive(provider string) error {
	return c.SetActiveFor(catalogAuthDefaultOwner, provider)
}

// ClearCodex removes the administrator account's Codex credential.
func (c *CatalogAuths) ClearCodex() error {
	return c.ClearCodexFor(catalogAuthDefaultOwner)
}

// ClearDeepSeek removes the administrator account's DeepSeek API key.
func (c *CatalogAuths) ClearDeepSeek() error {
	return c.ClearDeepSeekFor(catalogAuthDefaultOwner)
}

// ClearCodexLB removes the administrator account's codex-lb bearer token.
func (c *CatalogAuths) ClearCodexLB() error {
	return c.ClearCodexLBFor(catalogAuthDefaultOwner)
}
