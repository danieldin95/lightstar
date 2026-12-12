package main

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"
)

// runOffline executes a command that does not need a server and captures what
// it prints.
func runOffline(t *testing.T, args ...string) (int, string) {
	t.Helper()
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	code := run(args)
	_ = w.Close()
	os.Stdout = old
	data, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return code, string(data)
}

func TestPasswdResetWritesHashAndVersion(t *testing.T) {
	t.Setenv("LIGHTSTAR_NEW_PASSWORD", "reset-secret")
	dir := t.TempDir()
	path := filepath.Join(dir, "auth.json")
	original := `{
  "admin": {"type": "admin", "passwordHash": "old-hash", "authVersion": "old-version", "language": "zh"},
  "bob": {"type": "guest", "instances": []}
}`
	if err := os.WriteFile(path, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}

	code, out := runOffline(t, "passwd-reset", "--auth-file", path, "--user", "admin")
	if code != 0 {
		t.Fatalf("exit = %d, output = %s", code, out)
	}
	if strings.Contains(out, "reset-secret") {
		t.Fatal("a caller-supplied password must not be echoed")
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var users map[string]struct {
		Type         string   `json:"type"`
		Language     string   `json:"language"`
		PasswordHash string   `json:"passwordHash"`
		AuthVersion  string   `json:"authVersion"`
		Password     string   `json:"password"`
		Instances    []string `json:"instances"`
	}
	if err := json.Unmarshal(data, &users); err != nil {
		t.Fatal(err)
	}
	admin := users["admin"]
	if admin.PasswordHash == "" || admin.PasswordHash == "old-hash" {
		t.Fatalf("passwordHash was not replaced: %q", admin.PasswordHash)
	}
	if err := bcrypt.CompareHashAndPassword([]byte(admin.PasswordHash), []byte("reset-secret")); err != nil {
		t.Fatalf("new hash does not match the password: %v", err)
	}
	if admin.AuthVersion == "" || admin.AuthVersion == "old-version" {
		t.Fatalf("authVersion was not rotated: %q", admin.AuthVersion)
	}
	if admin.Language != "zh" {
		t.Fatalf("unrelated fields were lost: %+v", admin)
	}
	if admin.Password != "" {
		t.Fatalf("plaintext password was written: %q", admin.Password)
	}
	if users["bob"].Type != "guest" {
		t.Fatalf("another account changed: %+v", users["bob"])
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("auth.json mode = %o, want 0600", info.Mode().Perm())
	}
}

func TestPasswdResetGeneratedPassword(t *testing.T) {
	t.Setenv("LIGHTSTAR_NEW_PASSWORD", "")
	path := filepath.Join(t.TempDir(), "auth.json")
	if err := os.WriteFile(path, []byte(`{"admin":{"type":"admin","passwordHash":"old"}}`), 0600); err != nil {
		t.Fatal(err)
	}

	code, out := runOffline(t, "--json", "passwd-reset", "--auth-file", path, "--generate")
	if code != 0 {
		t.Fatalf("exit = %d, output = %s", code, out)
	}
	var payload struct {
		User         string `json:"user"`
		Password     string `json:"password"`
		PasswordHash string `json:"passwordHash"`
		AuthVersion  string `json:"authVersion"`
	}
	if err := json.Unmarshal([]byte(out), &payload); err != nil {
		t.Fatalf("output is not JSON: %v (%s)", err, out)
	}
	if payload.User != "admin" || len(payload.Password) != generatedPasswordLength {
		t.Fatalf("unexpected payload: %+v", payload)
	}
	if err := bcrypt.CompareHashAndPassword([]byte(payload.PasswordHash), []byte(payload.Password)); err != nil {
		t.Fatalf("printed hash and password do not match: %v", err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var users map[string]struct {
		PasswordHash string `json:"passwordHash"`
		AuthVersion  string `json:"authVersion"`
	}
	if err := json.Unmarshal(data, &users); err != nil {
		t.Fatal(err)
	}
	if users["admin"].PasswordHash != payload.PasswordHash || users["admin"].AuthVersion != payload.AuthVersion {
		t.Fatal("auth.json does not contain the printed hash and version")
	}
}

func TestPasswdResetHashOnlyDoesNotWrite(t *testing.T) {
	t.Setenv("LIGHTSTAR_NEW_PASSWORD", "hash-only-secret")
	path := filepath.Join(t.TempDir(), "missing.json")
	code, out := runOffline(t, "passwd-reset", "--auth-file", path, "--hash")
	if code != 0 {
		t.Fatalf("exit = %d, output = %s", code, out)
	}
	if !strings.Contains(out, "passwordHash") || !strings.Contains(out, "authVersion") {
		t.Fatalf("missing fields in output: %s", out)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("--hash must not create or touch auth.json")
	}
}

func TestPasswdResetUnknownUser(t *testing.T) {
	t.Setenv("LIGHTSTAR_NEW_PASSWORD", "reset-secret")
	path := filepath.Join(t.TempDir(), "auth.json")
	if err := os.WriteFile(path, []byte(`{"admin":{"type":"admin","passwordHash":"old"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	code, _ := runOffline(t, "passwd-reset", "--auth-file", path, "--user", "ghost")
	if code == 0 {
		t.Fatal("resetting an unknown user must fail")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"old"`) {
		t.Fatal("auth.json was rewritten for an unknown user")
	}
}

func TestRandomPassword(t *testing.T) {
	seen := make(map[string]struct{})
	for i := 0; i < 32; i++ {
		password, err := randomPassword(generatedPasswordLength)
		if err != nil {
			t.Fatal(err)
		}
		if len(password) != generatedPasswordLength {
			t.Fatalf("length = %d", len(password))
		}
		for _, char := range password {
			if !strings.ContainsRune(passwordAlphabet, char) {
				t.Fatalf("password contains %q", char)
			}
		}
		if _, ok := seen[password]; ok {
			t.Fatal("generated duplicate password")
		}
		seen[password] = struct{}{}
	}
}
