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

// CatalogAuth manages the per-account agent credentials the catalog syncs into
// guest homes before bootstrap: the Codex ~/.codex/auth.json document and the
// DeepSeek or codex-lb API key that becomes Codex's model backend. Every
// account has its own record; a request targets the caller's record by default
// and an administrator may select another account with ?user=<name>. Values are
// write-only; the read endpoints return only whether each credential is
// configured and when it last changed.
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
	// Export returns the plaintext snapshot of one account for catalog sync and
	// administrative inspection; the payload is sensitive, so it needs write
	// permission on that account.
	router.HandleFunc("/api/v1/catalog/auth/export", CatalogAuth{}.Export).Methods("GET")
}

// catalogAuthReadScopes covers both a node (secret:*) and the PolarStar
// manager (catalog:*, cluster:*, env:rw). Only the matching listener can mint
// each scope family, and admin covers both.
var catalogAuthReadScopes = []string{
	service.ScopeSecretR, service.ScopeSecretRW,
	service.ScopeCatalogR, service.ScopeCatalogRW,
	service.ScopeClusterR, service.ScopeClusterRW,
	service.ScopeEnvRW,
}

// catalogAuthWriteScopes are the self-management scopes: Environment
// automation (env:rw), Owner resources (catalog:rw) and the node secret:rw.
// An administrator identity or the admin scope also passes. cluster:rw alone
// is not a Codex auth write scope.
var catalogAuthWriteScopes = []string{
	service.ScopeSecretRW, service.ScopeCatalogRW, service.ScopeEnvRW,
}

func requireCatalogAuthRead(w http.ResponseWriter, r *http.Request) (schema.User, bool) {
	return requireScope(w, r, catalogAuthReadScopes...)
}

func requireCatalogAuthWrite(w http.ResponseWriter, r *http.Request) (schema.User, bool) {
	return requireScope(w, r, catalogAuthWriteScopes...)
}

// catalogAuthOwner resolves the account whose Codex auth the request targets.
// The default is the caller. Selecting another account with ?user=<name>
// requires an administrator identity (admin session, or an admin-owned token
// with the admin scope) and an existing account.
func catalogAuthOwner(w http.ResponseWriter, r *http.Request, user schema.User) (string, bool) {
	requested := strings.TrimSpace(r.URL.Query().Get("user"))
	if requested == "" || requested == user.Name {
		return user.Name, true
	}
	if !IsAdmin(user) || !HasScope(user, service.ScopeAdmin) {
		ErrorJson(w, http.StatusForbidden, "forbidden",
			"administrator access required to manage another account's Codex auth")
		return "", false
	}
	if service.SERVICE.Users != nil {
		if _, exists := service.SERVICE.Users.Get(requested); !exists {
			ErrorJson(w, http.StatusUnprocessableEntity, "unknown_user", "token owner does not exist")
			return "", false
		}
	}
	return requested, true
}

func catalogAuthStore(w http.ResponseWriter) *service.CatalogAuths {
	if service.SERVICE.CatalogAuths == nil {
		ErrorJson(w, http.StatusServiceUnavailable, "catalog_store", "catalog auth store is not available")
		return nil
	}
	return service.SERVICE.CatalogAuths
}

// Status returns the public metadata of the targeted account's agent
// credentials.
func (CatalogAuth) Status(w http.ResponseWriter, r *http.Request) {
	user, ok := requireCatalogAuthRead(w, r)
	if !ok {
		return
	}
	owner, ok := catalogAuthOwner(w, r, user)
	if !ok {
		return
	}
	store := catalogAuthStore(w)
	if store == nil {
		return
	}
	ResponseJson(w, store.StatusFor(owner))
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
// auth.json apikey mode, plus the requested model and think mode, for the
// targeted account.
func (CatalogAuth) SetCodex(w http.ResponseWriter, r *http.Request) {
	user, ok := requireCatalogAuthWrite(w, r)
	if !ok {
		return
	}
	owner, ok := catalogAuthOwner(w, r, user)
	if !ok {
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
		err = store.SetCodexAPIKeyFor(owner, req.APIKey, opts)
	case schema.CodexAuthModeAuthJSON:
		err = store.SetCodexAuthJSONFor(owner, req.Content, opts)
	default:
		err = fmt.Errorf("unsupported codex auth mode %q", req.AuthMode)
	}
	if err != nil {
		ErrorJson(w, http.StatusUnprocessableEntity, "invalid_codex_auth", err.Error())
		return
	}
	ResponseJson(w, store.StatusFor(owner))
}

// SetActive selects the provider bootstrap uses for the targeted account. The
// provider must already be configured; all three credentials stay stored.
func (CatalogAuth) SetActive(w http.ResponseWriter, r *http.Request) {
	user, ok := requireCatalogAuthWrite(w, r)
	if !ok {
		return
	}
	owner, ok := catalogAuthOwner(w, r, user)
	if !ok {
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
	if err := store.SetActiveFor(owner, strings.TrimSpace(req.Provider)); err != nil {
		ErrorJson(w, http.StatusUnprocessableEntity, "invalid_active_auth", err.Error())
		return
	}
	ResponseJson(w, store.StatusFor(owner))
}

// ClearCodex removes the targeted account's stored Codex auth document.
func (CatalogAuth) ClearCodex(w http.ResponseWriter, r *http.Request) {
	user, ok := requireCatalogAuthWrite(w, r)
	if !ok {
		return
	}
	owner, ok := catalogAuthOwner(w, r, user)
	if !ok {
		return
	}
	store := catalogAuthStore(w)
	if store == nil {
		return
	}
	if err := store.ClearCodexFor(owner); err != nil {
		ErrorJson(w, http.StatusInternalServerError, "catalog_store", err.Error())
		return
	}
	ResponseJson(w, store.StatusFor(owner))
}

// SetDeepSeek stores the DeepSeek API key used by the targeted account's
// Codex DeepSeek backend.
func (CatalogAuth) SetDeepSeek(w http.ResponseWriter, r *http.Request) {
	user, ok := requireCatalogAuthWrite(w, r)
	if !ok {
		return
	}
	owner, ok := catalogAuthOwner(w, r, user)
	if !ok {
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
	if err := store.SetDeepSeekConfigFor(owner, req.APIKey, service.CatalogAuthOptions{
		BaseURL: req.BaseURL, Model: req.Model, ReasoningEffort: req.ReasoningEffort,
	}); err != nil {
		ErrorJson(w, http.StatusUnprocessableEntity, "invalid_deepseek_auth", err.Error())
		return
	}
	ResponseJson(w, store.StatusFor(owner))
}

// ClearDeepSeek removes the targeted account's stored DeepSeek API key.
func (CatalogAuth) ClearDeepSeek(w http.ResponseWriter, r *http.Request) {
	user, ok := requireCatalogAuthWrite(w, r)
	if !ok {
		return
	}
	owner, ok := catalogAuthOwner(w, r, user)
	if !ok {
		return
	}
	store := catalogAuthStore(w)
	if store == nil {
		return
	}
	if err := store.ClearDeepSeekFor(owner); err != nil {
		ErrorJson(w, http.StatusInternalServerError, "catalog_store", err.Error())
		return
	}
	ResponseJson(w, store.StatusFor(owner))
}

// SetCodexLB stores the bearer token used by the targeted account's codex-lb
// backend.
func (CatalogAuth) SetCodexLB(w http.ResponseWriter, r *http.Request) {
	user, ok := requireCatalogAuthWrite(w, r)
	if !ok {
		return
	}
	owner, ok := catalogAuthOwner(w, r, user)
	if !ok {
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
	if err := store.SetCodexLBConfigFor(owner, req.APIKey, service.CatalogAuthOptions{
		BaseURL: req.BaseURL, Model: req.Model, ReasoningEffort: req.ReasoningEffort,
	}); err != nil {
		ErrorJson(w, http.StatusUnprocessableEntity, "invalid_codex_lb_auth", err.Error())
		return
	}
	ResponseJson(w, store.StatusFor(owner))
}

// ClearCodexLB removes the targeted account's stored codex-lb bearer token.
func (CatalogAuth) ClearCodexLB(w http.ResponseWriter, r *http.Request) {
	user, ok := requireCatalogAuthWrite(w, r)
	if !ok {
		return
	}
	owner, ok := catalogAuthOwner(w, r, user)
	if !ok {
		return
	}
	store := catalogAuthStore(w)
	if store == nil {
		return
	}
	if err := store.ClearCodexLBFor(owner); err != nil {
		ErrorJson(w, http.StatusInternalServerError, "catalog_store", err.Error())
		return
	}
	ResponseJson(w, store.StatusFor(owner))
}

// Export returns one account's plaintext credentials for the manager's catalog
// sync and administrative inspection. Selecting another account requires an
// administrator identity (catalogAuthOwner).
func (CatalogAuth) Export(w http.ResponseWriter, r *http.Request) {
	user, ok := requireCatalogAuthWrite(w, r)
	if !ok {
		return
	}
	owner, ok := catalogAuthOwner(w, r, user)
	if !ok {
		return
	}
	store := catalogAuthStore(w)
	if store == nil {
		return
	}
	auth, err := store.SnapshotFor(owner)
	if err != nil {
		ErrorJson(w, http.StatusInternalServerError, "catalog_store", err.Error())
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	ResponseJson(w, auth)
}

// DownloadCodex returns the ~/.codex bundle bootstrap would install for the
// targeted account's stored Codex credential.
func (CatalogAuth) DownloadCodex(w http.ResponseWriter, r *http.Request) {
	catalogAuthDownload(w, r, schema.AuthProviderCodex)
}

// DownloadDeepSeek returns the ~/.codex bundle bootstrap would install for the
// targeted account's stored DeepSeek credential.
func (CatalogAuth) DownloadDeepSeek(w http.ResponseWriter, r *http.Request) {
	catalogAuthDownload(w, r, schema.AuthProviderDeepSeek)
}

// DownloadCodexLB returns the ~/.codex bundle bootstrap would install for the
// targeted account's stored codex-lb credential.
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
	user, ok := requireCatalogAuthWrite(w, r)
	if !ok {
		return
	}
	owner, ok := catalogAuthOwner(w, r, user)
	if !ok {
		return
	}
	store := catalogAuthStore(w)
	if store == nil {
		return
	}
	auth, err := store.SnapshotFor(owner)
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
