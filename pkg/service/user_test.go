package service

import (
	"github.com/danieldin95/lightstar/pkg/schema"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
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

func writeUsersFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestUsersReload(t *testing.T) {
	u := loadTestUsers(t)
	original, _ := u.Get("admin")

	// A manual edit (or a copied auth.json) is applied without a restart.
	writeUsersFile(t, u.File, `{"admin":{"type":"admin","password":"admin-secret"},"bob":{"type":"guest","password":"bob-secret"}}`)
	if err := u.Reload(); err != nil {
		t.Fatal(err)
	}
	if _, ok := u.Authenticate("admin", "original-secret"); ok {
		t.Fatal("old password accepted after reload")
	}
	admin, ok := u.Authenticate("admin", "admin-secret")
	if !ok {
		t.Fatal("reloaded password rejected")
	}
	if admin.AuthVersion == original.AuthVersion {
		t.Fatal("reload did not refresh the credential version")
	}
	if _, ok := u.Authenticate("bob", "bob-secret"); !ok {
		t.Fatal("new user missing after reload")
	}

	// A half-written file keeps the last good table serving requests.
	writeUsersFile(t, u.File, `{"admin":`)
	if err := u.Reload(); err == nil {
		t.Fatal("corrupt reload accepted")
	}
	if _, ok := u.Authenticate("admin", "admin-secret"); !ok {
		t.Fatal("corrupt reload dropped credentials")
	}

	// Deleting auth.json is not a reload trigger either.
	if err := os.Remove(u.File); err != nil {
		t.Fatal(err)
	}
	if err := u.Reload(); err == nil {
		t.Fatal("missing file reload accepted")
	}
	if _, ok := u.Get("admin"); !ok {
		t.Fatal("missing file dropped credentials")
	}
}

func TestUsersReloadIfChanged(t *testing.T) {
	u := loadTestUsers(t)
	changed, err := u.ReloadIfChanged()
	if err != nil || changed {
		t.Fatalf("unchanged file reloaded: changed=%v err=%v", changed, err)
	}

	writeUsersFile(t, u.File, `{"admin":{"type":"admin","password":"rotated-secret"}}`)
	changed, err = u.ReloadIfChanged()
	if err != nil || !changed {
		t.Fatalf("changed file not reloaded: changed=%v err=%v", changed, err)
	}
	if _, ok := u.Authenticate("admin", "rotated-secret"); !ok {
		t.Fatal("rotated password rejected")
	}

	// The reload recorded the new signature, so the next tick is a no-op.
	changed, err = u.ReloadIfChanged()
	if err != nil || changed {
		t.Fatalf("signature not recorded: changed=%v err=%v", changed, err)
	}

	// A dashboard write updates the signature too; it must not look like an
	// external edit and force a reload of the process's own change.
	if err := u.SetPass("admin", "rotated-secret", "again-secret"); err != nil {
		t.Fatal(err)
	}
	changed, err = u.ReloadIfChanged()
	if err != nil || changed {
		t.Fatalf("own save triggered a reload: changed=%v err=%v", changed, err)
	}

	// A broken edit is reported once and keeps the current table.
	writeUsersFile(t, u.File, `{"admin":`)
	changed, err = u.ReloadIfChanged()
	if err == nil || changed {
		t.Fatalf("corrupt change accepted: changed=%v err=%v", changed, err)
	}
	if _, ok := u.Authenticate("admin", "again-secret"); !ok {
		t.Fatal("corrupt change dropped credentials")
	}
	// The failed revision is remembered; an identical file does not retry.
	if _, err = u.ReloadIfChanged(); err != nil {
		t.Fatalf("failed revision retried: %v", err)
	}
}

func TestWatchAuthFile(t *testing.T) {
	interval := authReloadInterval
	authReloadInterval = 10 * time.Millisecond
	defer func() { authReloadInterval = interval }()

	path := filepath.Join(t.TempDir(), "auth.json")
	writeUsersFile(t, path, `{"admin":{"type":"admin","password":"first-secret"}}`)
	users := &Users{}
	if err := users.Load(path); err != nil {
		t.Fatal(err)
	}
	s := &Service{Users: users, Done: make(chan bool)}
	s.watchAuthFile(path)
	defer close(s.Done)

	writeUsersFile(t, path, `{"admin":{"type":"admin","password":"second-secret"},"bob":{"type":"guest","password":"bob-secret"}}`)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if _, ok := users.Authenticate("bob", "bob-secret"); ok {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("watcher did not hot-reload auth.json")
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
	if !CanAccessInstance(admin, "uuid-1", "web.1") {
		t.Fatal("administrator denied")
	}
	legacy := schema.User{Name: "alice", Type: "guest"}
	if !CanAccessInstance(legacy, "uuid-1", "alice.web") {
		t.Fatal("legacy name ownership denied")
	}
	if CanAccessInstance(legacy, "uuid-1", "bob.web") {
		t.Fatal("legacy prefix matched another user")
	}
	guest := schema.User{Name: "carol", Type: "guest", Instances: []string{}}
	if CanAccessInstance(guest, "uuid-1", "carol.web") {
		t.Fatal("explicit empty assignment fell back to legacy ownership")
	}
	guest.Instances = []string{"uuid-1", "named"}
	if !CanAccessInstance(guest, "uuid-1", "whatever") {
		t.Fatal("uuid grant missing")
	}
	cases := []struct {
		uuid, name string
		want       bool
	}{
		{"uuid-1", "x", true},
		{"named", "named", true},
		{"uuid-2", "y", false},
		{"uuid-9", "other", false},
	}
	for _, c := range cases {
		if got := CanAccessInstance(guest, c.uuid, c.name); got != c.want {
			t.Fatalf("guest %s/%s = %v, want %v", c.uuid, c.name, got, c.want)
		}
	}
	if CanAccessInstance(schema.User{Name: "nobody", Type: "guest", Instances: nil}, "u", "") {
		t.Fatal("empty guest name granted access")
	}
}
