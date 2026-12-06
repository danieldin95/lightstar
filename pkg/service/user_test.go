package service

import (
	"github.com/danieldin95/lightstar/pkg/schema"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func loadTestUsers(t *testing.T) *Users {
	t.Helper()
	path := filepath.Join(t.TempDir(), "auth.json")
	if err := os.WriteFile(path, []byte(`{"admin":{"type":"admin","password":"original-secret"}}`), 0644); err != nil {
		t.Fatal(err)
	}
	u := &Users{}
	if err := u.Load(path); err != nil {
		t.Fatal(err)
	}
	return u
}

func TestPasswordMigrationAndRotation(t *testing.T) {
	u := loadTestUsers(t)
	data, _ := os.ReadFile(u.File)
	if strings.Contains(string(data), "original-secret") || strings.Contains(string(data), `"password":`) {
		t.Fatal("plaintext persisted")
	}
	info, _ := os.Stat(u.File)
	if info.Mode().Perm() != 0600 {
		t.Fatal("credential file must be owner-only")
	}
	user, ok := u.Authenticate("admin", "original-secret")
	if !ok {
		t.Fatal("migrated password rejected")
	}
	if _, ok := u.Authenticate("admin", user.PasswordHash); ok {
		t.Fatal("hash accepted as a password")
	}
	for public := range u.List() {
		if public.Password != "" || public.PasswordHash != "" || public.AuthVersion != "" {
			t.Fatal("credentials exposed")
		}
	}
	if err := u.SetPass("admin", "wrong", "new-secret"); err == nil {
		t.Fatal("wrong old password accepted")
	}
	if err := u.SetPass("admin", "original-secret", "new-secret"); err != nil {
		t.Fatal(err)
	}
	reloaded := &Users{}
	if err := reloaded.Load(u.File); err != nil {
		t.Fatal(err)
	}
	updated, ok := reloaded.Authenticate("admin", "new-secret")
	if !ok || updated.AuthVersion == user.AuthVersion {
		t.Fatal("password/version not rotated durably")
	}
	if _, ok := reloaded.Authenticate("admin", "original-secret"); ok {
		t.Fatal("old password accepted")
	}
}

func TestCredentialWriteFailureRollsBack(t *testing.T) {
	u := loadTestUsers(t)
	original, _ := u.Get("admin")
	u.File = filepath.Join(t.TempDir(), "missing", "auth.json")
	if err := u.SetPass("admin", "original-secret", "new-secret"); err == nil {
		t.Fatal("missing write failure")
	}
	current, ok := u.Authenticate("admin", "original-secret")
	if !ok || current.AuthVersion != original.AuthVersion {
		t.Fatal("failed update changed credentials")
	}
	if err := u.Del("admin"); err == nil {
		t.Fatal("missing delete write failure")
	}
	if _, ok := u.Get("admin"); !ok {
		t.Fatal("failed delete removed user")
	}
	if err := u.Add(&schema.User{Name: "new", Password: "secret"}); err == nil {
		t.Fatal("missing create write failure")
	}
	if _, ok := u.Get("new"); ok {
		t.Fatal("failed create retained user")
	}
}

func TestPasswordLengthAndLoadFailure(t *testing.T) {
	u := loadTestUsers(t)
	if err := u.SetPass("admin", "original-secret", strings.Repeat("x", 73)); err == nil {
		t.Fatal("oversized password accepted")
	}
	if err := os.WriteFile(u.File, []byte(`{"admin":`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := u.Load(u.File); err == nil {
		t.Fatal("corrupt credentials accepted")
	}
	if _, ok := u.Authenticate("admin", "original-secret"); ok {
		t.Fatal("load failure retained access")
	}
}

func TestUpdateUserRoleAssignmentsAndPassword(t *testing.T) {
	u := loadTestUsers(t)
	if err := u.Add(&schema.User{Name: "alice", Type: "guest", Password: "alice-secret"}); err != nil {
		t.Fatal(err)
	}
	before, _ := u.Authenticate("alice", "alice-secret")
	if before.Instances == nil || len(before.Instances) != 0 {
		t.Fatalf("new user should start with an explicit empty assignment: %#v", before.Instances)
	}
	if err := u.Update("alice", "guest", []string{"vm-1"}, "new-secret"); err != nil {
		t.Fatal(err)
	}
	after, ok := u.Authenticate("alice", "new-secret")
	if !ok || after.AuthVersion == before.AuthVersion {
		t.Fatal("password reset did not rotate credentials")
	}
	if len(after.Instances) != 1 || after.Instances[0] != "vm-1" {
		t.Fatalf("assignments not saved: %#v", after.Instances)
	}
	if _, ok := u.Authenticate("alice", "alice-secret"); ok {
		t.Fatal("old password still accepted")
	}

	// An empty role and nil instances keep the stored values.
	if err := u.Update("alice", "", nil, ""); err != nil {
		t.Fatal(err)
	}
	kept, _ := u.Get("alice")
	if kept.Type != "guest" || len(kept.Instances) != 1 || kept.Instances[0] != "vm-1" {
		t.Fatalf("partial update changed values: %+v", kept)
	}
	// An explicit empty list revokes every assignment.
	if err := u.Update("alice", "", []string{}, ""); err != nil {
		t.Fatal(err)
	}
	cleared, _ := u.Get("alice")
	if cleared.Instances == nil || len(cleared.Instances) != 0 {
		t.Fatalf("explicit empty assignment not honoured: %#v", cleared.Instances)
	}
	if err := u.Update("alice", "superuser", nil, ""); err == nil {
		t.Fatal("invalid role accepted")
	}
	if err := u.Update("alice", "", nil, strings.Repeat("x", 73)); err == nil {
		t.Fatal("oversized password accepted")
	}
}

func TestAdministratorGuards(t *testing.T) {
	u := loadTestUsers(t)
	if err := u.Add(&schema.User{Name: "bob", Type: "admin", Password: "bob-secret"}); err != nil {
		t.Fatal(err)
	}
	if err := u.Update("admin", "guest", nil, ""); err != nil {
		t.Fatalf("demoting one of two administrators failed: %v", err)
	}
	if err := u.Update("bob", "guest", nil, ""); err == nil {
		t.Fatal("demoted the last administrator")
	}
	if err := u.Del("bob"); err == nil {
		t.Fatal("removed the last administrator")
	}
	if err := u.Update("bob", "", []string{""}, ""); err == nil {
		t.Fatal("blank assignment accepted")
	}
}

func TestCanAccessInstanceGrants(t *testing.T) {
	admin := schema.User{Name: "admin", Type: "admin"}
	if !CanAccessInstance(admin, "z1", "uuid-1", "web.1") {
		t.Fatal("administrator denied")
	}
	legacy := schema.User{Name: "alice", Type: "guest"}
	if !CanAccessInstance(legacy, "", "uuid-1", "alice.web") {
		t.Fatal("legacy name ownership denied")
	}
	if CanAccessInstance(legacy, "", "uuid-1", "bob.web") {
		t.Fatal("legacy prefix matched another user")
	}
	guest := schema.User{Name: "carol", Type: "guest", Instances: []string{}}
	if CanAccessInstance(guest, "", "uuid-1", "carol.web") {
		t.Fatal("explicit empty assignment fell back to legacy ownership")
	}
	guest.Instances = []string{"uuid-1", "z2/uuid-2", "z2/web.3", "named"}
	if !CanAccessInstance(guest, "", "uuid-1", "whatever") {
		t.Fatal("uuid grant missing")
	}
	cases := []struct {
		host, uuid, name string
		want             bool
	}{
		{"", "uuid-1", "x", true},
		{"localhost", "uuid-1", "x", true},
		{"", "named", "named", true},
		{"z2", "uuid-2", "y", true},
		{"z2", "uuid-9", "web.3", true},
		{"z1", "uuid-2", "y", false},
		{"z1", "uuid-9", "other", false},
	}
	for _, c := range cases {
		if got := CanAccessInstance(guest, c.host, c.uuid, c.name); got != c.want {
			t.Fatalf("guest %s/%s/%s = %v, want %v", c.host, c.uuid, c.name, got, c.want)
		}
	}
	if CanAccessInstance(schema.User{Name: "nobody", Type: "guest", Instances: nil}, "", "u", "") {
		t.Fatal("empty guest name granted access")
	}
}
