package api

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
	"github.com/gorilla/mux"
)

// CatalogAuth manages the agent credentials the catalog syncs into every guest
// home before bootstrap: the Codex ~/.codex/auth.json document and the DeepSeek
// or codex-lb API key that becomes Codex's model backend. Values are write-only;
// the read endpoints return only whether each credential is configured and when
// it last changed.
type CatalogAuth struct{}

func (CatalogAuth) Router(router *mux.Router) {
	router.HandleFunc("/api/v1/catalog/auth", CatalogAuth{}.Status).Methods("GET")
	router.HandleFunc("/api/v1/catalog/auth/active", CatalogAuth{}.SetActive).Methods("PUT")
	router.HandleFunc("/api/v1/catalog/auth/codex", CatalogAuth{}.SetCodex).Methods("PUT")
	router.HandleFunc("/api/v1/catalog/auth/codex", CatalogAuth{}.ClearCodex).Methods("DELETE")
	router.HandleFunc("/api/v1/catalog/auth/deepseek", CatalogAuth{}.SetDeepSeek).Methods("PUT")
	router.HandleFunc("/api/v1/catalog/auth/deepseek", CatalogAuth{}.ClearDeepSeek).Methods("DELETE")
	router.HandleFunc("/api/v1/catalog/auth/codex-lb", CatalogAuth{}.SetCodexLB).Methods("PUT")
	router.HandleFunc("/api/v1/catalog/auth/codex-lb", CatalogAuth{}.ClearCodexLB).Methods("DELETE")
	router.HandleFunc("/api/v1/catalog/auth/codex/test", CatalogAuth{}.TestCodex).Methods("POST")
	router.HandleFunc("/api/v1/catalog/auth/deepseek/test", CatalogAuth{}.TestDeepSeek).Methods("POST")
	router.HandleFunc("/api/v1/catalog/auth/codex-lb/test", CatalogAuth{}.TestCodexLB).Methods("POST")
	// Catalog sync reads the plaintext values from the owning node with the
	// write scope because the payload is sensitive.
	router.HandleFunc("/api/v1/catalog/auth/export", CatalogAuth{}.Export).Methods("GET")
}

// catalogAuthReadScopes covers both a node (secret:*) and the PolarStar
// manager (catalog:r, cluster:*). Only the matching listener can mint each
// scope family, and admin covers both.
var catalogAuthReadScopes = []string{
	service.ScopeSecretR, service.ScopeSecretRW,
	service.ScopeCatalogR, service.ScopeCatalogRW,
	service.ScopeClusterR, service.ScopeClusterRW,
}

var catalogAuthWriteScopes = []string{
	service.ScopeSecretRW, service.ScopeCatalogRW, service.ScopeClusterRW,
}

func requireCatalogAuthRead(w http.ResponseWriter, r *http.Request) bool {
	_, ok := requireScope(w, r, catalogAuthReadScopes...)
	return ok
}

func requireCatalogAuthWrite(w http.ResponseWriter, r *http.Request) bool {
	_, ok := requireScope(w, r, catalogAuthWriteScopes...)
	return ok
}

func catalogAuthStore(w http.ResponseWriter) *service.CatalogAuths {
	if service.SERVICE.CatalogAuths == nil {
		ErrorJson(w, http.StatusServiceUnavailable, "catalog_store", "catalog auth store is not available")
		return nil
	}
	return service.SERVICE.CatalogAuths
}

// Status returns the public metadata of the stored agent credentials.
func (CatalogAuth) Status(w http.ResponseWriter, r *http.Request) {
	if !requireCatalogAuthRead(w, r) {
		return
	}
	store := catalogAuthStore(w)
	if store == nil {
		return
	}
	ResponseJson(w, store.Status())
}

type catalogCodexAuthRequest struct {
	Content         string `json:"content"`
	APIKey          string `json:"apiKey"`
	AuthMode        string `json:"authMode"`
	BaseURL         string `json:"baseUrl"`
	Model           string `json:"model"`
	ReasoningEffort string `json:"reasoningEffort"`
}

type catalogProviderKeyRequest struct {
	APIKey          string `json:"apiKey"`
	BaseURL         string `json:"baseUrl"`
	Model           string `json:"model"`
	ReasoningEffort string `json:"reasoningEffort"`
}

type catalogActiveAuthRequest struct {
	Provider string `json:"provider"`
}

// SetCodex stores the raw ~/.codex/auth.json document or an API key for the
// auth.json apikey mode, plus the requested model and think mode.
func (CatalogAuth) SetCodex(w http.ResponseWriter, r *http.Request) {
	if !requireCatalogAuthWrite(w, r) {
		return
	}
	req := catalogCodexAuthRequest{}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		ErrorJson(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	store := catalogAuthStore(w)
	if store == nil {
		return
	}
	mode := strings.TrimSpace(req.AuthMode)
	if mode == "" {
		if strings.TrimSpace(req.Content) == "" && strings.TrimSpace(req.APIKey) != "" {
			mode = schema.CodexAuthModeAPIKey
		} else {
			mode = schema.CodexAuthModeAuthJSON
		}
	}
	opts := service.CatalogAuthOptions{
		BaseURL: strings.TrimSpace(req.BaseURL), Model: req.Model, ReasoningEffort: req.ReasoningEffort,
	}
	var err error
	switch mode {
	case schema.CodexAuthModeAPIKey:
		err = store.SetCodexAPIKey(req.APIKey, opts)
	case schema.CodexAuthModeAuthJSON:
		err = store.SetCodexAuthJSON(req.Content, opts)
	default:
		err = fmt.Errorf("unsupported codex auth mode %q", req.AuthMode)
	}
	if err != nil {
		ErrorJson(w, http.StatusUnprocessableEntity, "invalid_codex_auth", err.Error())
		return
	}
	ResponseJson(w, store.Status())
}

// SetActive selects the provider bootstrap uses. The provider must already be
// configured; all three credentials stay stored.
func (CatalogAuth) SetActive(w http.ResponseWriter, r *http.Request) {
	if !requireCatalogAuthWrite(w, r) {
		return
	}
	req := catalogActiveAuthRequest{}
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&req); err != nil {
		ErrorJson(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	store := catalogAuthStore(w)
	if store == nil {
		return
	}
	if err := store.SetActive(strings.TrimSpace(req.Provider)); err != nil {
		ErrorJson(w, http.StatusUnprocessableEntity, "invalid_active_auth", err.Error())
		return
	}
	ResponseJson(w, store.Status())
}

// ClearCodex removes the stored Codex auth document.
func (CatalogAuth) ClearCodex(w http.ResponseWriter, r *http.Request) {
	if !requireCatalogAuthWrite(w, r) {
		return
	}
	store := catalogAuthStore(w)
	if store == nil {
		return
	}
	if err := store.ClearCodex(); err != nil {
		ErrorJson(w, http.StatusInternalServerError, "catalog_store", err.Error())
		return
	}
	ResponseJson(w, store.Status())
}

// SetDeepSeek stores the DeepSeek API key used by Codex's DeepSeek backend.
func (CatalogAuth) SetDeepSeek(w http.ResponseWriter, r *http.Request) {
	if !requireCatalogAuthWrite(w, r) {
		return
	}
	req := catalogProviderKeyRequest{}
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&req); err != nil {
		ErrorJson(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	store := catalogAuthStore(w)
	if store == nil {
		return
	}
	if err := store.SetDeepSeekConfig(req.APIKey, service.CatalogAuthOptions{
		BaseURL: req.BaseURL, Model: req.Model, ReasoningEffort: req.ReasoningEffort,
	}); err != nil {
		ErrorJson(w, http.StatusUnprocessableEntity, "invalid_deepseek_auth", err.Error())
		return
	}
	ResponseJson(w, store.Status())
}

// ClearDeepSeek removes the stored DeepSeek API key.
func (CatalogAuth) ClearDeepSeek(w http.ResponseWriter, r *http.Request) {
	if !requireCatalogAuthWrite(w, r) {
		return
	}
	store := catalogAuthStore(w)
	if store == nil {
		return
	}
	if err := store.ClearDeepSeek(); err != nil {
		ErrorJson(w, http.StatusInternalServerError, "catalog_store", err.Error())
		return
	}
	ResponseJson(w, store.Status())
}

// SetCodexLB stores the bearer token used by Codex's codex-lb backend.
func (CatalogAuth) SetCodexLB(w http.ResponseWriter, r *http.Request) {
	if !requireCatalogAuthWrite(w, r) {
		return
	}
	req := catalogProviderKeyRequest{}
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&req); err != nil {
		ErrorJson(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	store := catalogAuthStore(w)
	if store == nil {
		return
	}
	if err := store.SetCodexLBConfig(req.APIKey, service.CatalogAuthOptions{
		BaseURL: req.BaseURL, Model: req.Model, ReasoningEffort: req.ReasoningEffort,
	}); err != nil {
		ErrorJson(w, http.StatusUnprocessableEntity, "invalid_codex_lb_auth", err.Error())
		return
	}
	ResponseJson(w, store.Status())
}

// ClearCodexLB removes the stored codex-lb bearer token.
func (CatalogAuth) ClearCodexLB(w http.ResponseWriter, r *http.Request) {
	if !requireCatalogAuthWrite(w, r) {
		return
	}
	store := catalogAuthStore(w)
	if store == nil {
		return
	}
	if err := store.ClearCodexLB(); err != nil {
		ErrorJson(w, http.StatusInternalServerError, "catalog_store", err.Error())
		return
	}
	ResponseJson(w, store.Status())
}

// Export returns the plaintext credentials for the manager's catalog sync.
func (CatalogAuth) Export(w http.ResponseWriter, r *http.Request) {
	if !requireCatalogAuthWrite(w, r) {
		return
	}
	store := catalogAuthStore(w)
	if store == nil {
		return
	}
	auth, err := store.Snapshot()
	if err != nil {
		ErrorJson(w, http.StatusInternalServerError, "catalog_store", err.Error())
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	ResponseJson(w, auth)
}
