package api

import (
	"encoding/json"
	"mime"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
)

func TestPublicKeyImportAndDownload(t *testing.T) {
	password := automationFixture(t)
	router := v1Router()
	deploy, err := service.SERVICE.Secrets.CreateDeployKey("deploy")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]string{"name": "laptop", "type": "ssh_public_key", "publicKey": deploy.PublicKey})
	w := httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("POST", "/api/v1/secret", "admin", password, string(body)))
	if w.Code != 201 || strings.Contains(w.Body.String(), "privateKey") {
		t.Fatalf("import = %d %s", w.Code, w.Body.String())
	}
	var imported schema.Secret
	if err := json.Unmarshal(w.Body.Bytes(), &imported); err != nil {
		t.Fatal(err)
	}
	if imported.Type != "ssh_public_key" || imported.PublicKey != deploy.PublicKey {
		t.Fatalf("import response = %+v", imported)
	}
	for _, tc := range []struct {
		name, user, password string
		status               int
	}{
		{"deploy", "admin", password, 200}, {"laptop", "admin", password, 200},
		{"missing", "admin", password, 404}, {"deploy", "bob", "bob-secret", 403},
		{"laptop", "", "", 401},
	} {
		t.Run(tc.name+"/"+tc.user, func(t *testing.T) {
			req := httptest.NewRequest("GET", "/api/v1/secret/"+tc.name+"/public-key", nil)
			if tc.user != "" {
				req.SetBasicAuth(tc.user, tc.password)
			}
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)
			if w.Code != tc.status {
				t.Fatalf("download = %d %s", w.Code, w.Body.String())
			}
			if tc.status != 200 {
				return
			}
			kind, params, err := mime.ParseMediaType(w.Header().Get("Content-Disposition"))
			if err != nil || kind != "attachment" || params["filename"] != tc.name+".pub" {
				t.Fatalf("download disposition = %q", w.Header().Get("Content-Disposition"))
			}
			if w.Body.String() != deploy.PublicKey+"\n" || strings.Contains(w.Body.String(), "PRIVATE KEY") {
				t.Fatal("download did not contain exactly the public key")
			}
			if w.Header().Get("Cache-Control") != "no-store" {
				t.Fatal("public key download is cached")
			}
		})
	}
}

func TestLoginPublicKeyCannotAuthenticateProject(t *testing.T) {
	password := automationFixture(t)
	seedImage(t, "ubuntu")
	deploy, err := service.SERVICE.Secrets.CreateDeployKey("deploy")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.SERVICE.Secrets.ImportPublicKey("laptop", deploy.PublicKey); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	v1Router().ServeHTTP(w, basicRequest("POST", "/api/v1/environment", "admin", password,
		`{"name":"app","image":"ubuntu","project":{"url":"git@github.com:acme/app.git","auth":{"type":"ssh_deploy_key","secretRef":"laptop"}}}`))
	if w.Code != 422 || !strings.Contains(w.Body.String(), `"invalid_auth"`) {
		t.Fatalf("public-only credential = %d %s", w.Code, w.Body.String())
	}
}
