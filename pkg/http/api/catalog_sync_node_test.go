package api

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
)

// TestSecretExportImportAPI exercises the node side of catalog sync: export a
// deploy key with its private material, then import the same pair under a new
// node without regenerating it.
func TestSecretExportImportAPI(t *testing.T) {
	password := automationFixture(t)
	router := v1Router()

	w := serveAPI(router, basicRequest(http.MethodPost, "http://lightstar/api/v1/secret", "admin", password,
		`{"name":"sync-src","type":"ssh_deploy_key"}`))
	if w.Code != http.StatusCreated {
		t.Fatalf("create secret = %d %s", w.Code, w.Body.String())
	}

	w = serveAPI(router, basicRequest(http.MethodGet,
		"http://lightstar/api/v1/secret/sync-src/private-key", "admin", password, ""))
	if w.Code != http.StatusOK {
		t.Fatalf("export secret = %d %s", w.Code, w.Body.String())
	}
	var export struct {
		Name        string `json:"name"`
		Type        string `json:"type"`
		PublicKey   string `json:"publicKey"`
		Fingerprint string `json:"fingerprint"`
		PrivateKey  string `json:"privateKey"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &export); err != nil {
		t.Fatal(err)
	}
	if export.Name != "sync-src" || export.Type != "ssh_deploy_key" ||
		export.PublicKey == "" || export.Fingerprint == "" ||
		!strings.Contains(export.PrivateKey, "OPENSSH PRIVATE KEY") {
		t.Fatalf("export = %+v", export)
	}

	body, _ := json.Marshal(map[string]string{
		"name": "sync-dst", "type": "ssh_deploy_key",
		"publicKey": export.PublicKey, "privateKey": export.PrivateKey,
	})
	w = serveAPI(router, basicRequest(http.MethodPost, "http://lightstar/api/v1/secret/import", "admin", password, string(body)))
	if w.Code != http.StatusCreated {
		t.Fatalf("import secret = %d %s", w.Code, w.Body.String())
	}
	imported, ok := service.SERVICE.Secrets.Get("sync-dst")
	if !ok || imported.PublicKey != export.PublicKey || imported.Fingerprint != export.Fingerprint {
		t.Fatalf("imported secret = %+v", imported)
	}
	key, err := service.SERVICE.Secrets.PrivateKey("sync-dst")
	if err != nil || key != export.PrivateKey {
		t.Fatalf("imported private key mismatch: %v", err)
	}

	// Private material is administratively sensitive: guests cannot export it.
	if w = serveAPI(router, basicRequest(http.MethodGet,
		"http://lightstar/api/v1/secret/sync-src/private-key", "bob", "bob-secret", "")); w.Code != http.StatusForbidden {
		t.Fatalf("guest export = %d %s", w.Code, w.Body.String())
	}
	// A second import of the same name must not overwrite the existing key.
	if w = serveAPI(router, basicRequest(http.MethodPost, "http://lightstar/api/v1/secret/import", "admin", password, string(body))); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("duplicate import = %d %s", w.Code, w.Body.String())
	}
}

// TestNodeImageData streams a registered image file for the manager's sync.
func TestNodeImageData(t *testing.T) {
	password := automationFixture(t)
	dir := withImageDatastore(t)
	data := []byte("tiny-image-bytes")
	if err := os.WriteFile(dir+"/tiny.raw", data, 0644); err != nil {
		t.Fatal(err)
	}
	image := schema.Image{
		Name: "tiny", Datastore: "ds1", File: "tiny.raw", Format: "raw",
		Size: uint64(len(data)), Sha256: "sha",
	}
	if err := service.SERVICE.Images.Add(image); err != nil {
		t.Fatal(err)
	}
	router := federationRouter()
	token := nodeScopeToken(t, password, "catalog-reader", service.ScopeNodeCatalogR)

	w := serveAPI(router, bearerRequest(http.MethodGet, "http://lightstar/api/v1/node/images/tiny/data", token))
	if w.Code != http.StatusOK {
		t.Fatalf("image data = %d %s", w.Code, w.Body.String())
	}
	if w.Body.String() != string(data) {
		t.Fatalf("image data = %q", w.Body.String())
	}
	if disposition := w.Header().Get("Content-Disposition"); !strings.Contains(disposition, "tiny.raw") {
		t.Fatalf("content-disposition = %q", disposition)
	}
	if w = serveAPI(router, bearerRequest(http.MethodGet,
		"http://lightstar/api/v1/node/images/missing/data", token)); w.Code != http.StatusNotFound {
		t.Fatalf("missing image data = %d", w.Code)
	}
	// A token without the catalog scope cannot read image bytes.
	instances := nodeScopeToken(t, password, "instances-reader", service.ScopeNodeInstancesR)
	if w = serveAPI(router, bearerRequest(http.MethodGet,
		"http://lightstar/api/v1/node/images/tiny/data", instances)); w.Code != http.StatusForbidden {
		t.Fatalf("wrong scope image data = %d %s", w.Code, w.Body.String())
	}
}
