package api

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/danieldin95/lightstar/pkg/bootstrap"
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
	// Downloads expose the ~/.codex files bootstrap would install for one
	// provider, so a user can configure Codex by hand or from a script.
	router.HandleFunc("/api/v1/catalog/auth/codex/download", CatalogAuth{}.DownloadCodex).Methods("GET")
	router.HandleFunc("/api/v1/catalog/auth/deepseek/download", CatalogAuth{}.DownloadDeepSeek).Methods("GET")
	router.HandleFunc("/api/v1/catalog/auth/codex-lb/download", CatalogAuth{}.DownloadCodexLB).Methods("GET")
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

// catalogAuthAdmin reports whether the caller may change the cluster-global
// agent credentials. The Codex/DeepSeek/codex-lb values are installed into
// every guest home, so the resource write scopes alone are not enough: like
// token and user management, a token identity must also carry the admin scope.
// An administrator account (password session, Basic or admin-owned token)
// passes through IsAdmin; a guest-owned token is denied even when it has the
// admin or owner-admin scope.
func catalogAuthAdmin(user schema.User) bool {
	return IsAdmin(user) && HasScope(user, service.ScopeAdmin)
}

// requireCatalogAuthAdmin gates the sensitive catalog auth handlers: the caller
// needs one of the write scopes AND an administrator identity. Status reads
// keep using requireCatalogAuthRead.
func requireCatalogAuthAdmin(w http.ResponseWriter, r *http.Request) bool {
	user, ok := requireScope(w, r, catalogAuthWriteScopes...)
	if !ok {
		return false
	}
	if !catalogAuthAdmin(user) {
		ErrorJson(w, http.StatusForbidden, "forbidden", "administrator role and admin scope required")
		return false
	}
	return true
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
	if !requireCatalogAuthAdmin(w, r) {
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
	if !requireCatalogAuthAdmin(w, r) {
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
	if !requireCatalogAuthAdmin(w, r) {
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
	if !requireCatalogAuthAdmin(w, r) {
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
	if !requireCatalogAuthAdmin(w, r) {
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
	if !requireCatalogAuthAdmin(w, r) {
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
	if !requireCatalogAuthAdmin(w, r) {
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
	if !requireCatalogAuthAdmin(w, r) {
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

// DownloadCodex returns the ~/.codex bundle bootstrap would install for the
// stored Codex credential.
func (CatalogAuth) DownloadCodex(w http.ResponseWriter, r *http.Request) {
	catalogAuthDownload(w, r, schema.AuthProviderCodex)
}

// DownloadDeepSeek returns the ~/.codex bundle bootstrap would install for the
// stored DeepSeek credential.
func (CatalogAuth) DownloadDeepSeek(w http.ResponseWriter, r *http.Request) {
	catalogAuthDownload(w, r, schema.AuthProviderDeepSeek)
}

// DownloadCodexLB returns the ~/.codex bundle bootstrap would install for the
// stored codex-lb credential.
func (CatalogAuth) DownloadCodexLB(w http.ResponseWriter, r *http.Request) {
	catalogAuthDownload(w, r, schema.AuthProviderCodexLB)
}

// catalogAuthProviderConfigured reports whether the snapshot carries a usable
// credential for one provider. A snapshot only fills CodexAPIKey or CodexAuth
// depending on the stored Codex auth mode.
func catalogAuthProviderConfigured(provider string, auth schema.CatalogAuthExport) bool {
	switch provider {
	case schema.AuthProviderCodex:
		return strings.TrimSpace(auth.CodexAPIKey) != "" || strings.TrimSpace(auth.CodexAuth) != ""
	case schema.AuthProviderDeepSeek:
		return strings.TrimSpace(auth.DeepSeekAPIKey) != ""
	case schema.AuthProviderCodexLB:
		return strings.TrimSpace(auth.CodexLBToken) != ""
	default:
		return false
	}
}

// catalogAuthDownload renders the files bootstrap writes under ~/.codex for
// one provider as a zip. The stored active provider is ignored so the caller
// can fetch any configured provider's bundle; the download only snapshots the
// store and does not change the active selection or settings.
func catalogAuthDownload(w http.ResponseWriter, r *http.Request, provider string) {
	if !requireCatalogAuthAdmin(w, r) {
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
	if !catalogAuthProviderConfigured(provider, auth) {
		ErrorJson(w, http.StatusNotFound, "auth_not_configured", fmt.Sprintf("%s is not configured", provider))
		return
	}
	cfg := bootstrap.Config{}
	applyCatalogAuth(&cfg, auth)
	cfg.ActiveAuth = provider
	files, err := bootstrap.CodexAuthFiles(cfg)
	if err != nil {
		ErrorJson(w, http.StatusInternalServerError, "codex_auth_files", err.Error())
		return
	}
	var buf bytes.Buffer
	archive := zip.NewWriter(&buf)
	// A fixed entry order and fixed metadata keep the archive byte-for-byte
	// deterministic; the files are private credentials, so the mode is 0600.
	for _, name := range []string{"auth.json", "config.toml", "models.json"} {
		content, ok := files[name]
		if !ok {
			continue
		}
		header := &zip.FileHeader{
			Name:     name,
			Method:   zip.Deflate,
			Modified: time.Date(1980, 1, 1, 0, 0, 0, 0, time.UTC),
		}
		header.SetMode(0600)
		entry, err := archive.CreateHeader(header)
		if err != nil {
			ErrorJson(w, http.StatusInternalServerError, "codex_auth_files", err.Error())
			return
		}
		if _, err := entry.Write([]byte(content)); err != nil {
			ErrorJson(w, http.StatusInternalServerError, "codex_auth_files", err.Error())
			return
		}
	}
	if err := archive.Close(); err != nil {
		ErrorJson(w, http.StatusInternalServerError, "codex_auth_files", err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition",
		fmt.Sprintf("attachment; filename=%q", "lightstar-codex-auth-"+provider+".zip"))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(buf.Bytes())
}
