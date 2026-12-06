package service

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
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
