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

// A token-backed session revalidates its token by id on every request, so
// GetByID must behave exactly like Get for live, unknown, revoked and expired
// tokens.
func TestTokenGetByID(t *testing.T) {
	tokens := tokenFixture(t)
	token, _, err := tokens.Create("session", "admin", []string{ScopeInstanceR}, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	got, ok := tokens.GetByID(token.Id)
	if !ok {
		t.Fatal("live token not found by id")
	}
	if got.Id != token.Id || got.Name != "session" || got.User != "admin" {
		t.Fatalf("GetByID = %+v", got)
	}
	if len(got.Scopes) != 1 || got.Scopes[0] != ScopeInstanceR {
		t.Fatalf("GetByID scopes = %v", got.Scopes)
	}
	// The copy must not alias the stored token's scope slice.
	got.Scopes[0] = "mutated"
	if again, _ := tokens.GetByID(token.Id); again.Scopes[0] != ScopeInstanceR {
		t.Fatal("GetByID returned an aliased scope slice")
	}
	if _, ok := tokens.GetByID(""); ok {
		t.Fatal("empty id accepted")
	}
	if _, ok := tokens.GetByID("not-a-token-id"); ok {
		t.Fatal("unknown id accepted")
	}

	expired, _, err := tokens.Create("expired", "admin", nil, time.Now().Add(-time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := tokens.GetByID(expired.Id); ok {
		t.Fatal("expired token accepted by id")
	}

	if deleted, err := tokens.Del(token.Id); err != nil || !deleted {
		t.Fatalf("Del = %v, %v", deleted, err)
	}
	if _, ok := tokens.GetByID(token.Id); ok {
		t.Fatal("revoked token accepted by id")
	}
}

// Deleting an account revokes its tokens; other owners must keep theirs.
func TestTokenDelByUser(t *testing.T) {
	tokens := tokenFixture(t)
	admin, _, err := tokens.Create("ci-admin", "admin", nil, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	bob, _, err := tokens.Create("bob-ci", "bob", nil, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	other, _, err := tokens.Create("bob-readonly", "bob", []string{ScopeInstanceR}, time.Time{})
	if err != nil {
		t.Fatal(err)
	}

	if removed, err := tokens.DelByUser("alice"); err != nil || removed != 0 {
		t.Fatalf("DelByUser(unknown) = %d, %v", removed, err)
	}
	if removed, err := tokens.DelByUser("  "); err != nil || removed != 0 {
		t.Fatalf("DelByUser(empty) = %d, %v", removed, err)
	}
	removed, err := tokens.DelByUser("bob")
	if err != nil {
		t.Fatal(err)
	}
	if removed != 2 {
		t.Fatalf("DelByUser(bob) = %d, want 2", removed)
	}
	if _, ok := tokens.GetByID(bob.Id); ok {
		t.Fatal("revoked bob token still accepted")
	}
	if _, ok := tokens.GetByID(other.Id); ok {
		t.Fatal("revoked bob token still accepted")
	}
	if _, ok := tokens.GetByID(admin.Id); !ok {
		t.Fatal("admin token removed by another owner's cleanup")
	}

	// The revocation has to be persisted, not only applied in memory.
	reloaded := &Tokens{}
	if err := reloaded.Load(tokens.File); err != nil {
		t.Fatal(err)
	}
	if got := reloaded.List("bob"); len(got) != 0 {
		t.Fatalf("bob tokens survived reload: %+v", got)
	}
	if got := reloaded.List("admin"); len(got) != 1 || got[0].Id != admin.Id {
		t.Fatalf("admin tokens after reload = %+v", got)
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
		{"group instance-read", []string{GroupInstanceRead}, []string{ScopeInstanceR}, false},
		{"group instance-write", []string{GroupInstanceWrite}, []string{ScopeInstanceRW}, false},
		{"group catalog-read", []string{GroupCatalogRead}, []string{ScopeTemplateR, ScopeImageR, ScopeSecretR}, false},
		{"group catalog-write", []string{GroupCatalogWrite}, []string{ScopeTemplateRW, ScopeImageRW, ScopeSecretRW}, false},
		{"group node-service", []string{GroupNodeService}, []string{
			ScopeNodeIdentityR, ScopeNodeFactsR, ScopeNodeInstancesR, ScopeNodeInstancesRW,
			ScopeNodeNetworksR, ScopeNodeNetworksRW, ScopeNodeDatastoresR, ScopeNodeDatastoresRW,
			ScopeNodeCatalogR, ScopeTemplateR, ScopeTemplateRW, ScopeImageR, ScopeImageRW,
			ScopeSecretR, ScopeSecretRW,
		}, false},
		{"mixed groups and fine scopes", []string{GroupInstanceRead, ScopeInstanceR, GroupCatalogRead},
			[]string{ScopeInstanceR, ScopeTemplateR, ScopeImageR, ScopeSecretR}, false},
		{"mixed expansion order", []string{GroupCatalogWrite, GroupInstanceWrite},
			[]string{ScopeTemplateRW, ScopeImageRW, ScopeSecretRW, ScopeInstanceRW}, false},
		{"group repeated", []string{GroupInstanceRead, GroupInstanceRead},
			[]string{ScopeInstanceR}, false},
		{"legacy alias ci-read", []string{"ci-read"}, []string{ScopeInstanceR}, false},
		{"legacy alias ci-write", []string{"ci-write"}, []string{ScopeInstanceRW}, false},
		{"legacy alias admin-read", []string{"admin-read"},
			[]string{ScopeTemplateR, ScopeImageR, ScopeSecretR}, false},
		{"legacy alias admin-write", []string{"admin-write"},
			[]string{ScopeTemplateRW, ScopeImageRW, ScopeSecretRW}, false},
		{"legacy alias and canonical dedupe", []string{"ci-write", GroupInstanceWrite},
			[]string{ScopeInstanceRW}, false},
		{"unknown group", []string{"ci-everything"}, nil, true},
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

func assertStrings(t *testing.T, label string, got, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s = %v, want %v", label, got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("%s = %v, want %v", label, got, want)
		}
	}
}

// The permission groups are fixed presets over the existing fine scopes; the
// helpers describe them in canonical order and return copies.
func TestScopeGroupDefinitions(t *testing.T) {
	want := []string{GroupInstanceRead, GroupInstanceWrite, GroupCatalogRead, GroupCatalogWrite, GroupNodeService, GroupClusterRead, GroupClusterWrite, GroupEnvAutomation, GroupOwnerAdmin}
	names := ScopeGroupNames()
	assertStrings(t, "ScopeGroupNames", names, want)
	// The caller must not be able to mutate the canonical order.
	names[0] = "mutated"
	assertStrings(t, "ScopeGroupNames after mutation", ScopeGroupNames(), want)

	wants := map[string][]string{
		GroupInstanceRead:  {ScopeInstanceR},
		GroupInstanceWrite: {ScopeInstanceRW},
		GroupCatalogRead:   {ScopeTemplateR, ScopeImageR, ScopeSecretR},
		GroupCatalogWrite:  {ScopeTemplateRW, ScopeImageRW, ScopeSecretRW},
		GroupNodeService: {
			ScopeNodeIdentityR, ScopeNodeFactsR, ScopeNodeInstancesR, ScopeNodeInstancesRW,
			ScopeNodeNetworksR, ScopeNodeNetworksRW, ScopeNodeDatastoresR, ScopeNodeDatastoresRW,
			ScopeNodeCatalogR, ScopeTemplateR, ScopeTemplateRW, ScopeImageR, ScopeImageRW,
			ScopeSecretR, ScopeSecretRW,
		},
		GroupClusterRead:   {ScopeClusterR},
		GroupClusterWrite:  {ScopeClusterR, ScopeClusterRW},
		GroupEnvAutomation: {"catalog:r", "env:rw"},
		GroupOwnerAdmin:    {ScopeCatalogRW, ScopeImageRW, ScopeGuestRW, ScopeNetworkRW},
	}
	for _, group := range want {
		if !IsScopeGroup(group) {
			t.Fatalf("IsScopeGroup(%q) = false", group)
		}
		scopes := ScopeGroupScopes(group)
		assertStrings(t, "ScopeGroupScopes("+group+")", scopes, wants[group])
		if len(scopes) > 0 {
			scopes[0] = "mutated"
			assertStrings(t, "ScopeGroupScopes("+group+") after mutation", ScopeGroupScopes(group), wants[group])
		}
	}
	// The original identifiers stay accepted as aliases for existing clients
	// while the API reports the capability names.
	for alias, canonical := range map[string]string{
		"ci-read":     GroupInstanceRead,
		"ci-write":    GroupInstanceWrite,
		"admin-read":  GroupCatalogRead,
		"admin-write": GroupCatalogWrite,
	} {
		if !IsScopeGroup(alias) {
			t.Fatalf("IsScopeGroup(%q) = false", alias)
		}
		assertStrings(t, "ScopeGroupScopes("+alias+")", ScopeGroupScopes(alias), wants[canonical])
	}
	for _, value := range []string{"", ScopeAdmin, ScopeInstanceR, "ci-everything"} {
		if IsScopeGroup(value) {
			t.Fatalf("IsScopeGroup(%q) = true", value)
		}
		if scopes := ScopeGroupScopes(value); scopes != nil {
			t.Fatalf("ScopeGroupScopes(%q) = %v, want nil", value, scopes)
		}
	}

	// GroupsForScopes reports a group only when its whole scope set is present.
	cases := []struct {
		name   string
		scopes []string
		want   []string
	}{
		{"empty", nil, nil},
		{"instance-read", []string{ScopeInstanceR}, []string{GroupInstanceRead}},
		{"instance-write", []string{ScopeInstanceRW}, []string{GroupInstanceWrite}},
		{"catalog-read", []string{ScopeTemplateR, ScopeImageR, ScopeSecretR}, []string{GroupCatalogRead}},
		{"catalog-write", []string{ScopeTemplateRW, ScopeImageRW, ScopeSecretRW}, []string{GroupCatalogWrite}},
		{"node-service", []string{
			ScopeNodeIdentityR, ScopeNodeFactsR, ScopeNodeInstancesR, ScopeNodeInstancesRW,
			ScopeNodeNetworksR, ScopeNodeNetworksRW, ScopeNodeDatastoresR, ScopeNodeDatastoresRW,
			ScopeNodeCatalogR, ScopeTemplateR, ScopeTemplateRW, ScopeImageR, ScopeImageRW,
			ScopeSecretR, ScopeSecretRW,
		}, []string{GroupCatalogRead, GroupCatalogWrite, GroupNodeService}},
		{"canonical order", []string{ScopeInstanceRW, ScopeInstanceR}, []string{GroupInstanceRead, GroupInstanceWrite}},
		{"incomplete catalog-read", []string{ScopeTemplateR, ScopeImageR}, nil},
		{"env-automation", []string{ScopeEnvRW, ScopeCatalogR}, []string{"env-automation"}},
		{"owner-admin", []string{ScopeNetworkRW, ScopeGuestRW, ScopeImageRW, ScopeCatalogRW}, []string{GroupOwnerAdmin}},
		{"incomplete owner-admin", []string{ScopeCatalogRW, ScopeImageRW, ScopeGuestRW}, nil},
		{"env only", []string{ScopeEnvRW}, nil},
		{"catalog only", []string{ScopeCatalogR}, nil},
		{"no match", []string{ScopeImageR}, nil},
		{"admin scope alone", []string{ScopeAdmin}, nil},
		{"all scopes", []string{
			ScopeInstanceR, ScopeInstanceRW, ScopeTemplateR, ScopeImageR, ScopeSecretR,
			ScopeTemplateRW, ScopeImageRW, ScopeSecretRW,
			ScopeNodeIdentityR, ScopeNodeFactsR, ScopeNodeInstancesR, ScopeNodeInstancesRW,
			ScopeNodeNetworksR, ScopeNodeNetworksRW, ScopeNodeDatastoresR, ScopeNodeDatastoresRW,
			ScopeNodeCatalogR,
		}, []string{GroupInstanceRead, GroupInstanceWrite, GroupCatalogRead, GroupCatalogWrite, GroupNodeService}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assertStrings(t, "GroupsForScopes", GroupsForScopes(c.scopes), c.want)
		})
	}
}

// Tokens store the expanded fine scopes, never the group names, and the list
// response re-derives the groups.
func TestTokenCreateWithPermissionGroups(t *testing.T) {
	tokens := tokenFixture(t)
	token, plain, err := tokens.Create("ci-groups", "admin", []string{GroupInstanceRead, GroupCatalogRead}, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	wantScopes := []string{ScopeInstanceR, ScopeTemplateR, ScopeImageR, ScopeSecretR}
	assertStrings(t, "stored scopes", token.Scopes, wantScopes)
	got, ok := tokens.Get(plain)
	if !ok {
		t.Fatal("group-created token does not resolve")
	}
	assertStrings(t, "Get scopes", got.Scopes, wantScopes)

	items := tokens.List("admin")
	if len(items) != 1 {
		t.Fatalf("List = %+v", items)
	}
	assertStrings(t, "List scopes", items[0].Scopes, wantScopes)
	assertStrings(t, "List groups", items[0].Groups, []string{GroupInstanceRead, GroupCatalogRead})

	// Group names are a creation-time convenience only.
	data, err := os.ReadFile(tokens.File)
	if err != nil {
		t.Fatal(err)
	}
	for _, group := range []string{GroupInstanceRead, GroupCatalogRead} {
		if strings.Contains(string(data), group) {
			t.Fatalf("group name %q persisted to tokens.json", group)
		}
	}

	// Fine-scope input still reports the matching derived preset.
	fine, _, err := tokens.Create("ci-fine", "admin", []string{ScopeInstanceRW}, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	// The node-service preset is the one-shot way to mint a cluster manager
	// token: all node scopes are stored, and the group is derived again.
	node, _, err := tokens.Create("cluster-svc", "admin", []string{GroupNodeService}, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	wantNodeScopes := []string{
		ScopeNodeIdentityR, ScopeNodeFactsR, ScopeNodeInstancesR, ScopeNodeInstancesRW,
		ScopeNodeNetworksR, ScopeNodeNetworksRW, ScopeNodeDatastoresR, ScopeNodeDatastoresRW,
		ScopeNodeCatalogR, ScopeTemplateR, ScopeTemplateRW, ScopeImageR, ScopeImageRW,
		ScopeSecretR, ScopeSecretRW,
	}
	assertStrings(t, "node-service scopes", node.Scopes, wantNodeScopes)
	reloaded := &Tokens{}
	if err := reloaded.Load(tokens.File); err != nil {
		t.Fatal(err)
	}
	for _, item := range reloaded.List("admin") {
		switch item.Id {
		case fine.Id:
			assertStrings(t, "fine token groups", item.Groups, []string{GroupInstanceWrite})
		case node.Id:
			assertStrings(t, "node-service token groups", item.Groups,
				[]string{GroupCatalogRead, GroupCatalogWrite, GroupNodeService})
		}
	}
}

func TestNormalizeScopesForRole(t *testing.T) {
	cases := []struct {
		name    string
		scopes  []string
		manager bool
		want    []string
		wantErr bool
	}{
		{"node instance write", []string{"instance-write"}, false, []string{ScopeInstanceRW}, false},
		{"node cluster read rejected", []string{"cluster-read"}, false, nil, true},
		{"node automation rejected", []string{"env-automation"}, false, nil, true},
		{"node env scope rejected", []string{"env:rw"}, false, nil, true},
		{"node catalog scope rejected", []string{"catalog:r"}, false, nil, true},
		{"node empty defaults instance:rw", nil, false, []string{ScopeInstanceRW}, false},
		{"manager cluster read", []string{"cluster-read"}, true, []string{ScopeClusterR}, false},
		{"manager cluster write", []string{"cluster-write"}, true, []string{ScopeClusterR, ScopeClusterRW}, false},
		{"manager automation", []string{"env-automation", "catalog:r", "env:rw"}, true, []string{ScopeCatalogR, ScopeEnvRW}, false},
		{"manager owner-admin", []string{GroupOwnerAdmin}, true, []string{ScopeCatalogRW, ScopeImageRW, ScopeGuestRW, ScopeNetworkRW}, false},
		{"manager catalog rw", []string{ScopeCatalogRW}, true, []string{ScopeCatalogRW}, false},
		{"manager guest rw", []string{ScopeGuestRW}, true, []string{ScopeGuestRW}, false},
		{"manager network rw", []string{ScopeNetworkRW}, true, []string{ScopeNetworkRW}, false},
		{"manager image rw shared", []string{ScopeImageRW}, true, []string{ScopeImageRW}, false},
		{"node owner-admin rejected", []string{GroupOwnerAdmin}, false, nil, true},
		{"node catalog rw rejected", []string{ScopeCatalogRW}, false, nil, true},
		{"node guest rw rejected", []string{ScopeGuestRW}, false, nil, true},
		{"node network rw rejected", []string{ScopeNetworkRW}, false, nil, true},
		{"manager node catalog group rejected", []string{"catalog-read"}, true, nil, true},
		{"manager empty defaults cluster:r", nil, true, []string{ScopeClusterR}, false},
		{"manager node scope rejected", []string{"instance-write"}, true, nil, true},
		{"manager admin allowed", []string{"admin"}, true, []string{ScopeAdmin}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := NormalizeScopesForRole(c.scopes, c.manager)
			if c.wantErr {
				if err == nil {
					t.Fatalf("expected error, got scopes %v", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			assertStrings(t, "NormalizeScopesForRole", got, c.want)
		})
	}
}

func TestValidateTokenScopesForOwner(t *testing.T) {
	allowed := []string{
		ScopeClusterR,
		ScopeCatalogR, ScopeCatalogRW, ScopeEnvRW,
		ScopeImageR, ScopeImageRW, ScopeGuestRW, ScopeNetworkRW,
	}
	for _, scope := range allowed {
		if err := ValidateTokenScopesForOwner("guest", []string{scope}); err != nil {
			t.Fatalf("guest scope %q rejected: %v", scope, err)
		}
	}
	if err := ValidateTokenScopesForOwner("guest",
		[]string{GroupEnvAutomation, GroupOwnerAdmin, GroupClusterRead}); err != nil {
		t.Fatalf("guest allowed groups rejected: %v", err)
	}
	for _, scope := range []string{ScopeAdmin, ScopeClusterRW} {
		if err := ValidateTokenScopesForOwner("guest", []string{scope}); err == nil {
			t.Fatalf("guest scope %q was allowed", scope)
		}
		if err := ValidateTokenScopesForOwner("guest", []string{ScopeClusterR, scope}); err == nil {
			t.Fatalf("guest scope set with %q was allowed", scope)
		}
		if err := ValidateTokenScopesForOwner("admin", []string{scope}); err != nil {
			t.Fatalf("admin scope %q rejected: %v", scope, err)
		}
	}
	if err := ValidateTokenScopesForOwner("", []string{ScopeAdmin, ScopeClusterRW}); err != nil {
		t.Fatalf("non-guest owner restricted: %v", err)
	}
}
