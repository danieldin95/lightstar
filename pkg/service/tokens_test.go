package service

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func tokenFixture(t *testing.T) *Tokens {
	t.Helper()
	tokens := &Tokens{}
	if err := tokens.Load(filepath.Join(t.TempDir(), "tokens.json")); err != nil {
		t.Fatal(err)
	}
	return tokens
}

func TestTokenCreateGetRevoke(t *testing.T) {
	tokens := tokenFixture(t)
	token, plain, err := tokens.Create("ci-runner", "admin", nil, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(plain, TokenPlainPrefix) {
		t.Fatalf("plaintext token %q lacks the recognisable prefix", plain)
	}
	if len(token.Scopes) != 1 || token.Scopes[0] != ScopeInstanceRW {
		t.Fatalf("default scopes = %v", token.Scopes)
	}
	if token.User != "admin" || token.Name != "ci-runner" || token.Hash == "" {
		t.Fatalf("token = %+v", token)
	}

	got, ok := tokens.Get(plain)
	if !ok || got.Id != token.Id || got.User != "admin" {
		t.Fatalf("Get(plain) = %+v, %v", got, ok)
	}
	if _, ok := tokens.Get("lst_not-a-real-token"); ok {
		t.Fatal("unknown token accepted")
	}

	// Only the hash may be persisted.
	data, err := os.ReadFile(tokens.File)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), plain) {
		t.Fatal("plaintext token persisted to tokens.json")
	}
	if !strings.Contains(string(data), HashToken(plain)) {
		t.Fatal("token hash missing from tokens.json")
	}

	deleted, err := tokens.Del(token.Id)
	if err != nil || !deleted {
		t.Fatalf("Del = %v, %v", deleted, err)
	}
	if _, ok := tokens.Get(plain); ok {
		t.Fatal("revoked token still accepted")
	}
	if deleted, _ := tokens.Del(token.Id); deleted {
		t.Fatal("second delete reported a deletion")
	}
}

func TestTokenExpiryAndReload(t *testing.T) {
	tokens := tokenFixture(t)
	expired, expiredPlain, err := tokens.Create("expired", "admin", nil, time.Now().Add(-time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if expired.Id == "" {
		t.Fatal("expired token was not created")
	}
	expiredGet, ok := tokens.Get(expiredPlain)
	if ok {
		t.Fatalf("expired token accepted: %+v", expiredGet)
	}
	if err := tokens.Save(); err != nil {
		t.Fatal(err)
	}

	valid, validPlain, err := tokens.Create("valid", "admin", []string{ScopeAdmin}, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	reloaded := &Tokens{}
	if err := reloaded.Load(tokens.File); err != nil {
		t.Fatal(err)
	}
	if _, ok := reloaded.Get(validPlain); !ok {
		t.Fatal("valid token lost on reload")
	}
	if _, ok := reloaded.Get(expiredPlain); ok {
		t.Fatal("expired token survived reload")
	}
	if got := reloaded.List("admin"); len(got) != 1 || got[0].Id != valid.Id {
		t.Fatalf("List = %+v", got)
	}
	if got := reloaded.List("someone-else"); len(got) != 0 {
		t.Fatalf("List(other) = %+v", got)
	}
}

func TestNormalizeScopes(t *testing.T) {
	cases := []struct {
		name    string
		in      []string
		want    []string
		wantErr bool
	}{
		{"default", nil, []string{ScopeInstanceRW}, false},
		{"dedupe", []string{ScopeInstanceRW, ScopeInstanceRW}, []string{ScopeInstanceRW}, false},
		{"unknown", []string{"instance:write-everything"}, nil, true},
		{"admin", []string{ScopeAdmin}, []string{ScopeAdmin}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := NormalizeScopes(c.in)
			if c.wantErr {
				if err == nil {
					t.Fatalf("expected an error for %v", c.in)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != len(c.want) {
				t.Fatalf("scopes = %v, want %v", got, c.want)
			}
			for i := range c.want {
				if got[i] != c.want[i] {
					t.Fatalf("scopes = %v, want %v", got, c.want)
				}
			}
		})
	}
}
