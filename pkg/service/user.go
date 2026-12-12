package service

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"
	"sync"

	"github.com/danieldin95/lightstar/pkg/schema"
	"golang.org/x/crypto/bcrypt"
)

type Users struct {
	Lock  sync.RWMutex
	File  string
	Users map[string]*schema.User `json:"user"`
}

const maxPasswordLen = 72

func (u *Users) Save() error {
	u.Lock.Lock()
	defer u.Lock.Unlock()
	return savePrivateJSON(u.File, u.Users)
}

func (u *Users) Load(file string) error {
	u.Lock.Lock()
	defer u.Lock.Unlock()
	// Do not serve partially loaded or unmigrated credentials on failure.
	u.Users = make(map[string]*schema.User)
	u.File = file
	data, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	users := make(map[string]*schema.User)
	if err := json.Unmarshal(data, &users); err != nil {
		return err
	}
	for name, user := range users {
		if user == nil {
			continue
		}
		user.Name = name
		// Older files used "other" for non-administrators; the guest policy
		// has always applied to every non-admin account.
		if user.Type != "admin" {
			user.Type = "guest"
		}
		user.Session = ""
		// Scopes/Groups are transient token-derived response fields; never
		// trust or persist them from disk.
		user.Scopes, user.Groups = nil, nil
		user.Token, user.TokenId = "", ""
		if user.PasswordHash == "" {
			if user.Password == "" {
				return fmt.Errorf("user %q: password is required", name)
			}
			hash, err := bcrypt.GenerateFromPassword([]byte(user.Password), bcrypt.DefaultCost)
			if err != nil {
				return fmt.Errorf("migrate password for %q: %w", name, err)
			}
			user.PasswordHash = string(hash)
		}
		if _, err := bcrypt.Cost([]byte(user.PasswordHash)); err != nil {
			return fmt.Errorf("invalid password hash for %q", name)
		}
		user.Password = ""
		if user.AuthVersion == "" {
			user.AuthVersion, err = NewToken()
			if err != nil {
				return err
			}
		}
	}
	// Also tightens permissions on existing installations; no plaintext backup.
	if err := savePrivateJSON(file, users); err != nil {
		return err
	}
	u.Users = users
	return nil
}

func (u *Users) Add(v *schema.User) error {
	user := *v
	if user.Type == "" {
		user.Type = "guest"
	}
	if err := validateUser(&user); err != nil {
		return err
	}
	if user.Password == "" {
		return fmt.Errorf("password is required")
	}
	if err := validatePassword(user.Password); err != nil {
		return err
	}
	user.Instances = append([]string{}, v.Instances...)
	hash, err := bcrypt.GenerateFromPassword([]byte(user.Password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	version, err := NewToken()
	if err != nil {
		return err
	}
	user.Password, user.PasswordHash, user.AuthVersion, user.Session = "", string(hash), version, ""
	// Token-derived fields are response-only; never persist them.
	user.Token, user.TokenId, user.Scopes, user.Groups = "", "", nil, nil
	u.Lock.Lock()
	defer u.Lock.Unlock()
	if u.Users == nil {
		u.Users = make(map[string]*schema.User)
	}
	if _, ok := u.Users[user.Name]; ok {
		return fmt.Errorf("user already exists")
	}
	u.Users[user.Name] = &user
	if err := savePrivateJSON(u.File, u.Users); err != nil {
		delete(u.Users, user.Name)
		return err
	}
	return nil
}

func (u *Users) Del(name string) error {
	u.Lock.Lock()
	defer u.Lock.Unlock()
	old, ok := u.Users[name]
	if !ok {
		return nil
	}
	if old != nil && old.Type == "admin" && u.adminCountLocked() <= 1 {
		return fmt.Errorf("cannot remove the last administrator")
	}
	delete(u.Users, name)
	if err := savePrivateJSON(u.File, u.Users); err != nil {
		u.Users[name] = old
		return err
	}
	return nil
}

func (u *Users) Get(name string) (schema.User, bool) {
	u.Lock.RLock()
	defer u.Lock.RUnlock()
	user := u.Users[name]
	if user == nil {
		return schema.User{}, false
	}
	copy := *user
	if user.Instances != nil {
		copy.Instances = append([]string{}, user.Instances...)
	}
	return copy, true
}

func (u *Users) Authenticate(name, password string) (schema.User, bool) {
	user, ok := u.Get(name)
	if !ok || user.PasswordHash == "" || len(password) > maxPasswordLen ||
		bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(password)) != nil {
		return schema.User{}, false
	}
	return user, true
}

func (u *Users) SetPass(name, old, password string) error {
	user, ok := u.Authenticate(name, old)
	if !ok {
		return fmt.Errorf("invalid password")
	}
	if err := validatePassword(password); err != nil {
		return err
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	version, err := NewToken()
	if err != nil {
		return err
	}
	u.Lock.Lock()
	defer u.Lock.Unlock()
	current := u.Users[name]
	if current == nil || current.AuthVersion != user.AuthVersion {
		return fmt.Errorf("credentials changed; sign in again")
	}
	updated := *current
	updated.Password, updated.PasswordHash, updated.AuthVersion = "", string(hash), version
	updated.Token, updated.TokenId, updated.Scopes, updated.Groups = "", "", nil, nil
	u.Users[name] = &updated
	if err := savePrivateJSON(u.File, u.Users); err != nil {
		u.Users[name] = current
		return err
	}
	return nil
}

// PublicUser removes credentials before logging or serializing a user. The
// transient Scopes/Groups are kept: they are a read-only description of the
// caller's own token permissions, used by the Dashboard to gate its UI.
func PublicUser(user schema.User) schema.User {
	user.Password, user.PasswordHash, user.AuthVersion, user.Session = "", "", "", ""
	user.Token, user.TokenId = "", ""
	return user
}

func (u *Users) List() <-chan *schema.User {
	u.Lock.RLock()
	defer u.Lock.RUnlock()
	c := make(chan *schema.User, len(u.Users))
	for _, user := range u.Users {
		if user != nil {
			public := PublicUser(*user)
			if user.Instances != nil {
				public.Instances = append([]string{}, user.Instances...)
			}
			c <- &public
		}
	}
	close(c)
	return c
}

var userNamePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$`)

func validateUser(user *schema.User) error {
	if !userNamePattern.MatchString(user.Name) {
		return fmt.Errorf("username must be 1-64 letters, digits, dots, underscores or hyphens, starting with a letter or digit")
	}
	if user.Type != "admin" && user.Type != "guest" {
		return fmt.Errorf("role must be admin or guest")
	}
	for _, instance := range user.Instances {
		if strings.TrimSpace(instance) == "" || len(instance) > 256 {
			return fmt.Errorf("invalid instance assignment")
		}
	}
	return nil
}

func validatePassword(password string) error {
	if password == "" {
		return fmt.Errorf("password is required")
	}
	if len(password) > maxPasswordLen {
		return fmt.Errorf("password must be at most %d bytes", maxPasswordLen)
	}
	return nil
}

func (u *Users) adminCountLocked() int {
	count := 0
	for _, user := range u.Users {
		if user != nil && user.Type == "admin" {
			count++
		}
	}
	return count
}

// Update changes role and explicit assignments; a supplied password resets it.
// An empty role or a nil instances slice keeps the current value, while an
// explicit empty slice revokes every assignment. Every edit revokes sessions so
// removed permissions take effect immediately.
func (u *Users) Update(name, role string, instances []string, password string) error {
	var hash []byte
	if password != "" {
		if err := validatePassword(password); err != nil {
			return err
		}
		var err error
		hash, err = bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
		if err != nil {
			return err
		}
	}
	u.Lock.Lock()
	defer u.Lock.Unlock()
	old := u.Users[name]
	if old == nil {
		return fmt.Errorf("user not found")
	}
	if role == "" {
		role = old.Type
	}
	candidate := schema.User{Name: name, Type: role, Instances: old.Instances}
	if instances != nil {
		candidate.Instances = instances
	}
	if err := validateUser(&candidate); err != nil {
		return err
	}
	if old.Type == "admin" && role != "admin" && u.adminCountLocked() <= 1 {
		return fmt.Errorf("cannot demote the last administrator")
	}
	version, err := NewToken()
	if err != nil {
		return err
	}
	updated := *old
	updated.Type, updated.AuthVersion = role, version
	updated.Token, updated.TokenId, updated.Scopes, updated.Groups = "", "", nil, nil
	if instances != nil {
		updated.Instances = append([]string{}, instances...)
	}
	if hash != nil {
		updated.PasswordHash = string(hash)
	}
	u.Users[name] = &updated
	if err := savePrivateJSON(u.File, u.Users); err != nil {
		u.Users[name] = old
		return err
	}
	return nil
}

// CanAccessInstance understands host/UUID grants and legacy name/UUID grants.
// A missing (null) list retains legacy username.* ownership. An explicit empty
// list grants nothing, allowing administrators to revoke all instance access.
func CanAccessInstance(user schema.User, host, uuid, name string) bool {
	if user.Type == "admin" {
		return true
	}
	if user.Type != "guest" || user.Name == "" {
		return false
	}
	if host == "" {
		host = "localhost"
	}
	if user.Instances == nil {
		return name != "" && strings.HasPrefix(name, user.Name+".")
	}
	for _, grant := range user.Instances {
		switch {
		case uuid != "" && grant == uuid:
			return true
		case name != "" && grant == name:
			return true
		case uuid != "" && grant == host+"/"+uuid:
			return true
		case name != "" && grant == host+"/"+name:
			return true
		}
	}
	return false
}
