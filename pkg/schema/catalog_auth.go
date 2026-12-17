package schema

// Authentication providers and Codex credential modes stored in the catalog.
const (
	AuthProviderCodex    = "codex"
	AuthProviderDeepSeek = "deepseek"
	AuthProviderCodexLB  = "codex-lb"

	CodexAuthModeAPIKey   = "apikey"
	CodexAuthModeAuthJSON = "authjson"
)

// Default server URLs, models and reasoning effort. The catalog returns and
// bootstraps these defaults when a custom value is not stored, and the
// Dashboard/CLI expose the fields so an installation can override them.
const (
	DefaultCodexBaseURL    = "https://api.openai.com/v1"
	DefaultDeepSeekBaseURL = "https://api.deepseek.com/"
	DefaultCodexLBBaseURL  = "http://codex.easystack.cn:2455/backend-api/codex"

	DefaultCodexModel      = "gpt-6.3-astra"
	DefaultDeepSeekModel   = "deepseek-flash"
	DefaultCodexLBModel    = "gpt-6.3-astra"
	DefaultReasoningEffort = "high"
)

// CatalogAuthEntry describes one agent credential stored in the catalog. The
// credential value itself is write-only and never returned by the API; BaseURL,
// Model and ReasoningEffort are the effective settings for that provider.
type CatalogAuthEntry struct {
	Configured      bool   `json:"configured"`
	UpdatedAt       string `json:"updatedAt,omitempty"`
	BaseURL         string `json:"baseUrl,omitempty"`
	Model           string `json:"model,omitempty"`
	ReasoningEffort string `json:"reasoningEffort,omitempty"`
	AuthMode        string `json:"authMode,omitempty"`
}

// CatalogAuthStatus is the public view of the agent credentials the catalog
// syncs into every guest home before bootstrap. All three providers may be
// configured at the same time; Active names the one used by bootstrap.
type CatalogAuthStatus struct {
	Active   string           `json:"active,omitempty"`
	Codex    CatalogAuthEntry `json:"codex"`
	DeepSeek CatalogAuthEntry `json:"deepseek"`
	CodexLB  CatalogAuthEntry `json:"codexLb"`
}

// CatalogAuthExport is the secret-bearing catalog-sync body: the manager reads
// it from the owning node and writes it to the target node. It carries every
// stored provider plus the active default so bootstrap can choose one.
type CatalogAuthExport struct {
	Active string `json:"active,omitempty"`

	CodexAuth            string `json:"codexAuth,omitempty"`
	CodexAPIKey          string `json:"codexApiKey,omitempty"`
	CodexAuthMode        string `json:"codexAuthMode,omitempty"`
	CodexBaseURL         string `json:"codexBaseUrl,omitempty"`
	CodexModel           string `json:"codexModel,omitempty"`
	CodexReasoningEffort string `json:"codexReasoningEffort,omitempty"`

	DeepSeekAPIKey          string `json:"deepseekApiKey,omitempty"`
	DeepSeekBaseURL         string `json:"deepseekBaseUrl,omitempty"`
	DeepSeekModel           string `json:"deepseekModel,omitempty"`
	DeepSeekReasoningEffort string `json:"deepseekReasoningEffort,omitempty"`

	CodexLBToken           string `json:"codexLbToken,omitempty"`
	CodexLBBaseURL         string `json:"codexLbBaseUrl,omitempty"`
	CodexLBModel           string `json:"codexLbModel,omitempty"`
	CodexLBReasoningEffort string `json:"codexLbReasoningEffort,omitempty"`
}

// HasCredentials reports whether any provider has a stored secret.
func (a CatalogAuthExport) HasCredentials() bool {
	return a.CodexAuth != "" || a.CodexAPIKey != "" || a.DeepSeekAPIKey != "" || a.CodexLBToken != ""
}
