package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFilePassword(t *testing.T) {
	conf := t.TempDir()
	path := filepath.Join(conf, "auth.json")
	if err := os.WriteFile(path, []byte(`{"admin":{"password":"test-password"}}`), 0600); err != nil {
		t.Fatal(err)
	}

	for _, test := range []struct {
		name, server, user, file string
		wantError                bool
	}{
		{name: "loopback", server: "https://127.0.0.1:10010", user: "admin"},
		{name: "IPv6 loopback", server: "https://[::1]:10010", user: "admin"},
		{name: "unknown user", server: "https://localhost", user: "other", wantError: true},
		{name: "remote default", server: "https://lightstar.example", user: "admin", wantError: true},
		{name: "remote explicit", server: "https://lightstar.example", user: "admin", file: path},
	} {
		t.Run(test.name, func(t *testing.T) {
			password, err := filePassword(test.server, test.user, test.file, conf)
			if test.wantError {
				if err == nil {
					t.Fatal("expected an error")
				}
				return
			}
			if err != nil || password != "test-password" {
				t.Fatalf("expected the selected user's password, error = %v", err)
			}
		})
	}
}

func TestHashedServerPasswordRequiresExplicitCredential(t *testing.T) {
	path := filepath.Join(t.TempDir(), "auth.json")
	if err := os.WriteFile(path, []byte(`{"admin":{"passwordHash":"$2a$10$hash","password":"stale"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if password, err := readPassword(path, "admin"); err == nil || password != "" {
		t.Fatal("server hash or stale plaintext used as CLI credential")
	}
}
