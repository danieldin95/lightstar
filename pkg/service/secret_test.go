package service

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/danieldin95/lightstar/pkg/schema"
)

func secretFixture(t *testing.T) *Secrets {
	t.Helper()
	dir := t.TempDir()
	secrets := &Secrets{}
	if err := secrets.Load(filepath.Join(dir, "secrets.json"), filepath.Join(dir, "secret.key")); err != nil {
		t.Fatal(err)
	}
	return secrets
}

func TestImportLoginPublicKey(t *testing.T) {
	secrets := secretFixture(t)
	deploy, err := secrets.CreateDeployKey("deploy")
	if err != nil {
		t.Fatal(err)
	}
	imported, err := secrets.ImportPublicKey("laptop", "  "+deploy.PublicKey+"\r\n")
	if err != nil {
		t.Fatal(err)
	}
	if imported.Type != "ssh_public_key" || imported.PublicKey != deploy.PublicKey || imported.Fingerprint != deploy.Fingerprint {
		t.Fatalf("imported = %+v", imported)
	}
	if _, err := secrets.PrivateKey("laptop"); err == nil {
		t.Fatal("public-only key was accepted as a git credential")
	}
	data, err := os.ReadFile(secrets.File)
	if err != nil {
		t.Fatal(err)
	}
	var records map[string]map[string]interface{}
	if err := json.Unmarshal(data, &records); err != nil {
		t.Fatal(err)
	}
	if _, exists := records["laptop"]["privateKey"]; exists {
		t.Fatal("imported key has a privateKey field")
	}
	// Repair old generated-key fingerprints on load without changing the key.
	records["deploy"]["fingerprint"] = "legacy-fingerprint"
	data, _ = json.Marshal(records)
	if err := os.WriteFile(secrets.File, data, 0600); err != nil {
		t.Fatal(err)
	}
	reloaded := &Secrets{}
	if err := reloaded.Load(secrets.File, secrets.KeyFile); err != nil {
		t.Fatal(err)
	}
	got, ok := reloaded.Get("laptop")
	imported.Owner = schema.DefaultOwner
	if !ok || got != imported {
		t.Fatalf("public key did not survive reload: %+v", got)
	}
	got, _ = reloaded.Get("deploy")
	if got.Fingerprint != deploy.Fingerprint {
		t.Fatalf("legacy fingerprint was not repaired: %+v", got)
	}
	if removed, err := reloaded.Del("laptop"); err != nil || !removed {
		t.Fatalf("remove imported key = %v, %v", removed, err)
	}
}

func TestImportPublicKeyValidation(t *testing.T) {
	secrets := secretFixture(t)
	deploy, err := secrets.CreateDeployKey("deploy")
	if err != nil {
		t.Fatal(err)
	}
	privateKey, err := secrets.PrivateKey("deploy")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, key string }{
		{"empty", ""}, {"malformed", "ssh-ed25519 not-a-key"},
		{"truncated", "ssh-ed25519 AAAA"}, {"private", privateKey},
		{"multiple", deploy.PublicKey + "\n" + deploy.PublicKey},
		{"options", `from="127.0.0.1" ` + deploy.PublicKey},
		{"too large", strings.Repeat("x", 16385)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := secrets.ImportPublicKey("invalid", tc.key); err == nil {
				t.Fatal("invalid key accepted")
			}
			if _, exists := secrets.Get("invalid"); exists {
				t.Fatal("failed import created a record")
			}
		})
	}
	if _, err := secrets.ImportPublicKey("deploy", deploy.PublicKey); err == nil {
		t.Fatal("duplicate name accepted")
	}
	if _, err := secrets.ImportPublicKey("bad name", deploy.PublicKey); err == nil {
		t.Fatal("invalid name accepted")
	}
}

func TestDeployKeyGenerateAndDecrypt(t *testing.T) {
	secrets := secretFixture(t)
	created, err := secrets.CreateDeployKey("gh-deploy")
	if err != nil {
		t.Fatal(err)
	}
	if created.Type != "ssh_deploy_key" || !strings.HasPrefix(created.PublicKey, "ssh-ed25519 ") {
		t.Fatalf("secret = %+v", created)
	}
	if !strings.HasPrefix(created.Fingerprint, "SHA256:") {
		t.Fatalf("fingerprint = %q", created.Fingerprint)
	}
	privatePEM, err := secrets.PrivateKey("gh-deploy")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(privatePEM, "-----BEGIN OPENSSH PRIVATE KEY-----") {
		t.Fatalf("private key header: %.40q", privatePEM)
	}

	// OpenSSH must accept the generated key and derive the same public key.
	if _, err := exec.LookPath("ssh-keygen"); err == nil {
		path := filepath.Join(t.TempDir(), "id_ed25519")
		if err := os.WriteFile(path, []byte(privatePEM), 0600); err != nil {
			t.Fatal(err)
		}
		out, err := exec.Command("ssh-keygen", "-y", "-f", path).Output()
		if err != nil {
			t.Fatalf("ssh-keygen could not read the generated key: %v", err)
		}
		fields := strings.Fields(strings.TrimSpace(string(out)))
		want := strings.Fields(created.PublicKey)
		if len(fields) < 2 || len(want) < 2 || fields[1] != want[1] {
			t.Fatalf("public key mismatch: %v vs %v", fields, want)
		}
		fingerprint, err := exec.Command("ssh-keygen", "-l", "-E", "sha256", "-f", path).Output()
		if err != nil || len(strings.Fields(string(fingerprint))) < 2 || strings.Fields(string(fingerprint))[1] != created.Fingerprint {
			t.Fatalf("fingerprint differs from OpenSSH: %q, %v", fingerprint, err)
		}
	}

	// The encrypted file must not contain the plaintext key.
	data, err := os.ReadFile(secrets.File)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "PRIVATE KEY") || strings.Contains(string(data), privatePEM) {
		t.Fatal("secrets.json contains plaintext private key material")
	}

	// Reload with the same master key still decrypts.
	reloaded := &Secrets{}
	if err := reloaded.Load(secrets.File, secrets.KeyFile); err != nil {
		t.Fatal(err)
	}
	if got, err := reloaded.PrivateKey("gh-deploy"); err != nil || got != privatePEM {
		t.Fatalf("reloaded private key mismatch: %v", err)
	}

	if deleted, err := reloaded.Del("gh-deploy"); err != nil || !deleted {
		t.Fatalf("Del = %v, %v", deleted, err)
	}
	if deleted, _ := reloaded.Del("gh-deploy"); deleted {
		t.Fatal("second delete succeeded")
	}
}

func TestDeployKeyDuplicateAndValidation(t *testing.T) {
	secrets := secretFixture(t)
	if _, err := secrets.CreateDeployKey(""); err == nil {
		t.Fatal("empty name accepted")
	}
	if _, err := secrets.CreateDeployKey("bad name"); err == nil {
		t.Fatal("invalid name accepted")
	}
	if _, err := secrets.CreateDeployKey("gh"); err != nil {
		t.Fatal(err)
	}
	if _, err := secrets.CreateDeployKey("gh"); err == nil {
		t.Fatal("duplicate secret accepted")
	}
	if _, err := secrets.PrivateKey("missing"); err == nil {
		t.Fatal("missing secret decrypted")
	}
	if got := secrets.List(); len(got) != 1 || got[0].Name != "gh" {
		t.Fatalf("List = %+v", got)
	}
}

func TestImportDeployKey(t *testing.T) {
	source := secretFixture(t)
	target := secretFixture(t)
	original, err := source.CreateDeployKey("gh-deploy")
	if err != nil {
		t.Fatal(err)
	}
	privateKey, err := source.PrivateKey("gh-deploy")
	if err != nil {
		t.Fatal(err)
	}
	imported, err := target.ImportDeployKey("gh-deploy", original.PublicKey, privateKey)
	if err != nil {
		t.Fatal(err)
	}
	if imported.Type != "ssh_deploy_key" || imported.PublicKey != original.PublicKey ||
		imported.Fingerprint != original.Fingerprint {
		t.Fatalf("imported = %+v, original = %+v", imported, original)
	}
	gotPrivate, err := target.PrivateKey("gh-deploy")
	if err != nil || !strings.Contains(gotPrivate, "OPENSSH PRIVATE KEY") {
		t.Fatalf("target private key = %q, err = %v", gotPrivate, err)
	}

	// A mismatched public half must be rejected instead of storing a broken pair.
	other, err := source.CreateDeployKey("other")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := target.ImportDeployKey("broken", other.PublicKey, privateKey); err == nil {
		t.Fatal("mismatched public key was accepted")
	}
	// Importing the same name twice is refused so a sync cannot overwrite it.
	if _, err := target.ImportDeployKey("gh-deploy", original.PublicKey, privateKey); err == nil {
		t.Fatal("duplicate deploy key was accepted")
	}
	// Without a public half the key is derived from the private key.
	derived, err := target.ImportDeployKey("derived", "", privateKey)
	if err != nil {
		t.Fatal(err)
	}
	if derived.Fingerprint != original.Fingerprint {
		t.Fatalf("derived fingerprint = %q, want %q", derived.Fingerprint, original.Fingerprint)
	}
}
