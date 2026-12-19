package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/danieldin95/lightstar/pkg/schema"
)

const (
	catalogAuthTestTimeout = 30 * time.Second
	catalogAuthTestPrompt  = "Reply with exactly OK and nothing else."
	catalogAuthTestMaxBody = 64 << 10
)

var catalogAuthTestClient = &http.Client{Timeout: catalogAuthTestTimeout}

// TestCodex sends a minimal Responses API request to the configured Codex
// API-key backend. It is not available for the auth.json mode without an API
// key override.
func (t CatalogAuth) TestCodex(w http.ResponseWriter, r *http.Request) {
	catalogAuthTestBackend(w, r, schema.AuthProviderCodex, t.Manager)
}

// TestDeepSeek sends a minimal Responses API request to the configured
// DeepSeek backend. It uses the stored credential/URL unless the caller passes
// overrides in the request body, and never changes the catalog.
func (t CatalogAuth) TestDeepSeek(w http.ResponseWriter, r *http.Request) {
	catalogAuthTestBackend(w, r, schema.AuthProviderDeepSeek, t.Manager)
}

// TestCodexLB sends a minimal Responses API request to the configured codex-lb
// backend, with the same stored/override and no-mutation semantics as
// TestDeepSeek.
func (t CatalogAuth) TestCodexLB(w http.ResponseWriter, r *http.Request) {
	catalogAuthTestBackend(w, r, schema.AuthProviderCodexLB, t.Manager)
}

func catalogAuthTestBackend(w http.ResponseWriter, r *http.Request, provider string, manager bool) {
	user, ok := requireCatalogAuthWrite(w, r, manager)
	if !ok {
		return
	}
	owner, ok := catalogAuthOwner(w, r, user)
	if !ok {
		return
	}
	req := catalogProviderKeyRequest{}
	if err := json.NewDecoder(io.LimitReader(r.Body, catalogAuthTestMaxBody)).Decode(&req); err != nil &&
		!errors.Is(err, io.EOF) {
		ErrorJson(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	store := catalogAuthStore(w)
	if store == nil {
		return
	}
	resolved, err := store.ResolveForTestFor(owner, provider, req.APIKey, req.BaseURL, req.Model, req.ReasoningEffort)
	if err != nil {
		ErrorJson(w, http.StatusUnprocessableEntity, "invalid_backend_test_config", err.Error())
		return
	}
	endpoint, err := catalogAuthTestEndpoint(resolved.BaseURL)
	if err != nil {
		ErrorJson(w, http.StatusUnprocessableEntity, "invalid_backend_test_config", err.Error())
		return
	}
	payload, err := json.Marshal(struct {
		Model     string `json:"model"`
		Input     string `json:"input"`
		Stream    bool   `json:"stream"`
		Reasoning struct {
			Effort string `json:"effort"`
		} `json:"reasoning"`
	}{
		Model: resolved.Model, Input: catalogAuthTestPrompt, Stream: true,
		Reasoning: struct {
			Effort string `json:"effort"`
		}{Effort: resolved.ReasoningEffort},
	})
	if err != nil {
		ErrorJson(w, http.StatusInternalServerError, "backend_test_failed", err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), catalogAuthTestTimeout)
	defer cancel()
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		ErrorJson(w, http.StatusUnprocessableEntity, "invalid_backend_test_config", err.Error())
		return
	}
	httpReq.Header.Set("Authorization", "Bearer "+resolved.APIKey)
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "text/event-stream")

	started := time.Now()
	resp, err := catalogAuthTestClient.Do(httpReq)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			ErrorJson(w, http.StatusGatewayTimeout, "backend_test_timeout",
				fmt.Sprintf("%s backend request timed out after %s", provider, catalogAuthTestTimeout))
			return
		}
		ErrorJson(w, http.StatusBadGateway, "backend_test_failed",
			fmt.Sprintf("%s backend request failed: %v", provider, err))
		return
	}
	defer resp.Body.Close()
	latency := time.Since(started).Milliseconds()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, catalogAuthTestMaxBody))
		detail := ""
		if readErr == nil {
			detail = catalogAuthTestErrorDetail(body)
		}
		if detail == "" {
			detail = http.StatusText(resp.StatusCode)
		}
		ErrorJson(w, http.StatusBadGateway, "backend_test_failed",
			fmt.Sprintf("%s backend returned HTTP %d: %s", provider, resp.StatusCode, detail))
		return
	}
	ResponseJson(w, struct {
		OK              bool   `json:"ok"`
		Provider        string `json:"provider"`
		Model           string `json:"model"`
		ReasoningEffort string `json:"reasoningEffort,omitempty"`
		BaseURL         string `json:"baseUrl"`
		LatencyMS       int64  `json:"latencyMs"`
	}{
		OK: true, Provider: provider, Model: resolved.Model,
		ReasoningEffort: resolved.ReasoningEffort, BaseURL: resolved.BaseURL, LatencyMS: latency,
	})
}

func catalogAuthTestEndpoint(baseURL string) (string, error) {
	parsed, err := url.Parse(baseURL)
	if err != nil {
		return "", fmt.Errorf("invalid backend base url")
	}
	scheme := strings.ToLower(parsed.Scheme)
	if parsed.Host == "" || (scheme != "http" && scheme != "https") {
		return "", fmt.Errorf("backend base url must be an absolute http(s) URL")
	}
	parsed.Path = strings.TrimRight(parsed.Path, "/") + "/responses"
	parsed.RawPath = ""
	parsed.Fragment = ""
	return parsed.String(), nil
}

func catalogAuthTestErrorDetail(body []byte) string {
	var envelope struct {
		Error   json.RawMessage `json:"error"`
		Message string          `json:"message"`
	}
	if err := json.Unmarshal(body, &envelope); err == nil {
		if len(envelope.Error) > 0 {
			var nested struct {
				Message string `json:"message"`
			}
			if err := json.Unmarshal(envelope.Error, &nested); err == nil && nested.Message != "" {
				return catalogAuthTestClip(nested.Message)
			}
			var text string
			if err := json.Unmarshal(envelope.Error, &text); err == nil && text != "" {
				return catalogAuthTestClip(text)
			}
		}
		if envelope.Message != "" {
			return catalogAuthTestClip(envelope.Message)
		}
	}
	return catalogAuthTestClip(strings.TrimSpace(string(body)))
}

func catalogAuthTestClip(value string) string {
	value = strings.TrimSpace(value)
	runes := []rune(value)
	if len(runes) <= 500 {
		return value
	}
	return string(runes[:500]) + "…"
}
