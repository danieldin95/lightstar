package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"
)

// catalog manages the catalog-backed agent credentials that every guest
// bootstrap syncs into the login user's home directory.
func (c *commands) catalog(args []string) int {
	if len(args) == 0 {
		return c.missing("catalog auth [show|set-codex|set-deepseek|set-codex-lb|use|clear]")
	}
	switch args[0] {
	case "auth":
		return c.catalogAuth(args[1:])
	default:
		return c.missing("catalog auth [show|set-codex|set-deepseek|set-codex-lb|use|clear]")
	}
}

func (c *commands) catalogAuth(args []string) int {
	if len(args) == 0 {
		return c.catalogAuthShow()
	}
	switch args[0] {
	case "show", "status":
		return c.catalogAuthShow()
	case "set-codex":
		return c.catalogAuthSetCodex(args[1:])
	case "set-deepseek":
		return c.catalogAuthSetKey(args[1:], "deepseek",
			"DEEPSEEK_API_KEY", "DEEPSEEK_BASE_URL", "DEEPSEEK_MODEL", "DEEPSEEK_REASONING_EFFORT",
			"/api/v1/catalog/auth/deepseek")
	case "set-codex-lb":
		return c.catalogAuthSetKey(args[1:], "codex-lb",
			"CODEX_LB_TOKEN", "CODEX_LB_BASE_URL", "CODEX_LB_MODEL", "CODEX_LB_REASONING_EFFORT",
			"/api/v1/catalog/auth/codex-lb")
	case "use":
		return c.catalogAuthUse(args[1:])
	case "clear":
		return c.catalogAuthClear(args[1:])
	default:
		return c.missing("catalog auth [show|set-codex|set-deepseek|set-codex-lb|use|clear]")
	}
}

func (c *commands) catalogAuthShow() int {
	raw, err := c.client.Get("/api/v1/catalog/auth")
	if err != nil {
		return c.fail(err)
	}
	return c.printCatalogAuth(raw)
}

type catalogAuthStatusView struct {
	Active string `json:"active"`
	Codex  struct {
		Configured      bool   `json:"configured"`
		UpdatedAt       string `json:"updatedAt"`
		BaseURL         string `json:"baseUrl"`
		Model           string `json:"model"`
		ReasoningEffort string `json:"reasoningEffort"`
		AuthMode        string `json:"authMode"`
	} `json:"codex"`
	DeepSeek struct {
		Configured      bool   `json:"configured"`
		UpdatedAt       string `json:"updatedAt"`
		BaseURL         string `json:"baseUrl"`
		Model           string `json:"model"`
		ReasoningEffort string `json:"reasoningEffort"`
	} `json:"deepseek"`
	CodexLB struct {
		Configured      bool   `json:"configured"`
		UpdatedAt       string `json:"updatedAt"`
		BaseURL         string `json:"baseUrl"`
		Model           string `json:"model"`
		ReasoningEffort string `json:"reasoningEffort"`
	} `json:"codexLb"`
}

// printCatalogAuth renders the public catalog-auth status. Secret values are
// write-only and never printed.
func (c *commands) printCatalogAuth(raw []byte) int {
	if c.json {
		fmt.Println(string(raw))
		return 0
	}
	var status catalogAuthStatusView
	if err := json.Unmarshal(raw, &status); err != nil {
		return c.fail(err)
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintf(w, "DEFAULT\t%s\n", dash(status.Active))
	fmt.Fprintln(w, "PROVIDER\tCONFIGURED\tUPDATED\tMODEL\tTHINK\tAUTH MODE\tBASE URL")
	fmt.Fprintf(w, "codex\t%t\t%s\t%s\t%s\t%s\t%s\n",
		status.Codex.Configured, dash(status.Codex.UpdatedAt), dash(status.Codex.Model),
		dash(status.Codex.ReasoningEffort), dash(status.Codex.AuthMode), dash(status.Codex.BaseURL))
	fmt.Fprintf(w, "deepseek\t%t\t%s\t%s\t%s\t%s\t%s\n",
		status.DeepSeek.Configured, dash(status.DeepSeek.UpdatedAt), dash(status.DeepSeek.Model),
		dash(status.DeepSeek.ReasoningEffort), dash(""), dash(status.DeepSeek.BaseURL))
	fmt.Fprintf(w, "codex-lb\t%t\t%s\t%s\t%s\t%s\t%s\n",
		status.CodexLB.Configured, dash(status.CodexLB.UpdatedAt), dash(status.CodexLB.Model),
		dash(status.CodexLB.ReasoningEffort), dash(""), dash(status.CodexLB.BaseURL))
	_ = w.Flush()
	return 0
}

func (c *commands) catalogAuthSetCodex(args []string) int {
	fs := flag.NewFlagSet("catalog auth set-codex", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	file := fs.String("file", "", "auth.json path (default: ~/.codex/auth.json) or API key file in apikey mode")
	apiKey := fs.String("api-key", "", "Codex OpenAI API key (apikey mode)")
	authMode := fs.String("auth-mode", "", "Codex auth mode: apikey or authjson")
	baseURL := fs.String("base-url", "", "Codex API server base URL (apikey mode)")
	model := fs.String("model", "", "Codex model")
	reasoning := fs.String("reasoning-effort", "", "Codex think mode: minimal|low|medium|high|xhigh|max|ultra")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		return 2
	}
	mode := strings.TrimSpace(*authMode)
	if mode == "" {
		mode = strings.TrimSpace(os.Getenv("CODEX_AUTH_MODE"))
	}
	key := strings.TrimSpace(*apiKey)
	if key == "" {
		key = strings.TrimSpace(os.Getenv("CODEX_API_KEY"))
	}
	if mode == "" {
		if key != "" {
			mode = "apikey"
		} else {
			mode = "authjson"
		}
	}
	base := strings.TrimSpace(*baseURL)
	if base == "" {
		base = strings.TrimSpace(os.Getenv("CODEX_BASE_URL"))
	}
	modelValue := strings.TrimSpace(*model)
	if modelValue == "" {
		modelValue = strings.TrimSpace(os.Getenv("CODEX_MODEL"))
	}
	reasoningValue := strings.TrimSpace(*reasoning)
	if reasoningValue == "" {
		reasoningValue = strings.TrimSpace(os.Getenv("CODEX_REASONING_EFFORT"))
	}
	payload := map[string]string{"authMode": mode}
	if modelValue != "" {
		payload["model"] = modelValue
	}
	if reasoningValue != "" {
		payload["reasoningEffort"] = reasoningValue
	}
	switch mode {
	case "apikey":
		path := strings.TrimSpace(*file)
		if path != "" {
			data, err := os.ReadFile(path)
			if err != nil {
				return c.fail(err)
			}
			key = strings.TrimSpace(string(data))
		}
		if key == "" {
			return c.missing("catalog auth set-codex --auth-mode apikey --api-key <key> [--base-url <url>] [--model <model>] [--reasoning-effort <effort>]")
		}
		payload["apiKey"] = key
		if base != "" {
			payload["baseUrl"] = base
		}
	case "authjson":
		path := strings.TrimSpace(*file)
		if path == "" {
			home, err := os.UserHomeDir()
			if err != nil {
				return c.fail(err)
			}
			path = filepath.Join(home, ".codex", "auth.json")
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return c.fail(err)
		}
		payload["content"] = string(data)
	default:
		return c.missing("catalog auth set-codex --auth-mode apikey|authjson")
	}
	raw, err := c.client.PutJSON("/api/v1/catalog/auth/codex", payload)
	if err != nil {
		return c.fail(err)
	}
	return c.printCatalogAuth(raw)
}

func (c *commands) catalogAuthSetKey(args []string, name, envKey, envBaseURL, envModel, envReasoning, endpoint string) int {
	fs := flag.NewFlagSet("catalog auth set-"+name, flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	apiKey := fs.String("api-key", "", name+" API key")
	file := fs.String("file", "", "file containing the "+name+" API key")
	baseURL := fs.String("base-url", "", name+" server base URL (default: catalog default)")
	model := fs.String("model", "", name+" model")
	reasoning := fs.String("reasoning-effort", "", name+" think mode")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		return 2
	}
	key := strings.TrimSpace(*apiKey)
	if path := strings.TrimSpace(*file); path != "" {
		data, err := os.ReadFile(path)
		if err != nil {
			return c.fail(err)
		}
		key = strings.TrimSpace(string(data))
	}
	if key == "" {
		key = strings.TrimSpace(os.Getenv(envKey))
	}
	base := strings.TrimSpace(*baseURL)
	if base == "" {
		base = strings.TrimSpace(os.Getenv(envBaseURL))
	}
	modelValue := strings.TrimSpace(*model)
	if modelValue == "" {
		modelValue = strings.TrimSpace(os.Getenv(envModel))
	}
	reasoningValue := strings.TrimSpace(*reasoning)
	if reasoningValue == "" {
		reasoningValue = strings.TrimSpace(os.Getenv(envReasoning))
	}
	if key == "" && base == "" && modelValue == "" && reasoningValue == "" {
		return c.missing("catalog auth set-" + name + " --api-key <key> | --file <path> [--base-url <url>] [--model <model>] [--reasoning-effort <effort>]")
	}
	payload := map[string]string{}
	if key != "" {
		payload["apiKey"] = key
	}
	if base != "" {
		payload["baseUrl"] = base
	}
	if modelValue != "" {
		payload["model"] = modelValue
	}
	if reasoningValue != "" {
		payload["reasoningEffort"] = reasoningValue
	}
	raw, err := c.client.PutJSON(endpoint, payload)
	if err != nil {
		return c.fail(err)
	}
	return c.printCatalogAuth(raw)
}

func (c *commands) catalogAuthUse(args []string) int {
	if len(args) != 1 {
		return c.missing("catalog auth use <codex|deepseek|codex-lb>")
	}
	provider := strings.TrimSpace(args[0])
	switch provider {
	case "codex", "deepseek", "codex-lb":
	default:
		return c.missing("catalog auth use <codex|deepseek|codex-lb>")
	}
	raw, err := c.client.PutJSON("/api/v1/catalog/auth/active", map[string]string{"provider": provider})
	if err != nil {
		return c.fail(err)
	}
	return c.printCatalogAuth(raw)
}

func (c *commands) catalogAuthClear(args []string) int {
	if len(args) != 1 {
		return c.missing("catalog auth clear <codex|deepseek|codex-lb>")
	}
	provider := strings.TrimSpace(args[0])
	switch provider {
	case "codex", "deepseek", "codex-lb":
	default:
		return c.missing("catalog auth clear <codex|deepseek|codex-lb>")
	}
	raw, err := c.client.Delete("/api/v1/catalog/auth/" + provider)
	if err != nil {
		return c.fail(err)
	}
	return c.printCatalogAuth(raw)
}
