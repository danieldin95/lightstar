package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"math/big"
	"os"
	"path/filepath"

	"golang.org/x/crypto/bcrypt"
)

const (
	generatedPasswordLength = 20
	maxPasswordBytes        = 72
)

// passwordAlphabet avoids look-alike characters so a generated password can be
// typed from a terminal or copied out of a log without ambiguity.
const passwordAlphabet = "abcdefghijkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"

// passwdReset resets a local account password without the old password. It is
// the break-glass path when auth.json only contains a bcrypt hash and the
// administrator forgot the plaintext. A running service hot-reloads auth.json
// within a couple of seconds, so no restart is required.
func (c *commands) passwdReset(args []string) int {
	fs := flag.NewFlagSet("passwd-reset", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	authFile := fs.String("auth-file", "", "path to auth.json")
	confDir := fs.String("conf", env("LIGHTSTAR_CONF", ""), "configuration directory containing auth.json")
	user := fs.String("user", "", "account name (default admin)")
	generate := fs.Bool("generate", false, "generate a random password instead of using LIGHTSTAR_NEW_PASSWORD")
	hashOnly := fs.Bool("hash", false, "print the hash instead of writing auth.json")
	fs.Usage = func() {
		fmt.Fprintln(os.Stderr, "Usage: startctl passwd-reset [--conf <dir>|--auth-file <file>] [--user <name>] [--generate] [--hash]")
		fmt.Fprintln(os.Stderr, "")
		fmt.Fprintln(os.Stderr, "Reset a forgotten local account password offline. A running service hot-reloads")
		fmt.Fprintln(os.Stderr, "auth.json within a couple of seconds; the new credential version also")
		fmt.Fprintln(os.Stderr, "invalidates existing sessions.")
		fmt.Fprintln(os.Stderr, "With --hash the password, bcrypt hash and authVersion are printed without touching")
		fmt.Fprintln(os.Stderr, "auth.json, so the two fields can be pasted in by hand.")
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() != 0 {
		return c.missing("passwd-reset [--conf <dir>|--auth-file <file>] [--user <name>] [--generate] [--hash]")
	}

	name := *user
	if name == "" {
		name = "admin"
	}
	password := os.Getenv("LIGHTSTAR_NEW_PASSWORD")
	generated := false
	if password == "" {
		if !*generate {
			return c.missing("passwd-reset with LIGHTSTAR_NEW_PASSWORD set or --generate")
		}
		value, err := randomPassword(generatedPasswordLength)
		if err != nil {
			return c.fail(err)
		}
		password = value
		generated = true
	}
	if len(password) > maxPasswordBytes {
		return c.fail(fmt.Errorf("password must be at most %d bytes", maxPasswordBytes))
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return c.fail(err)
	}
	version, err := newCredentialVersion()
	if err != nil {
		return c.fail(err)
	}

	path := ""
	if !*hashOnly {
		path, err = resolveAuthFile(*authFile, *confDir)
		if err != nil {
			return c.fail(err)
		}
		if err := writeResetPassword(path, name, string(hash), version); err != nil {
			return c.fail(err)
		}
	}
	return c.printPasswordReset(name, path, password, generated, string(hash), version)
}

// printPasswordReset renders the generated/replacement secret. A password the
// caller supplied through LIGHTSTAR_NEW_PASSWORD is never echoed.
func (c *commands) printPasswordReset(user, path, password string, generated bool, hash, version string) int {
	if c.json {
		payload := struct {
			User         string `json:"user"`
			AuthFile     string `json:"authFile,omitempty"`
			Password     string `json:"password,omitempty"`
			PasswordHash string `json:"passwordHash"`
			AuthVersion  string `json:"authVersion"`
		}{user, path, "", hash, version}
		if generated {
			payload.Password = password
		}
		if err := json.NewEncoder(os.Stdout).Encode(payload); err != nil {
			return c.fail(err)
		}
		return 0
	}
	fmt.Printf("user          %s\n", user)
	if path != "" {
		fmt.Printf("auth.json     %s\n", path)
	}
	if generated {
		fmt.Printf("password      %s\n", password)
	}
	fmt.Printf("passwordHash  %s\n", hash)
	fmt.Printf("authVersion   %s\n", version)
	if path != "" {
		fmt.Println()
		fmt.Println("The new password takes effect within a couple of seconds; existing sessions are invalidated.")
	} else {
		fmt.Println()
		fmt.Println("Set passwordHash and authVersion in auth.json; a running LightStar hot-reloads it.")
	}
	return 0
}

// resolveAuthFile prefers an explicit path, then <conf>/auth.json, then the
// two default installation locations.
func resolveAuthFile(authFile, confDir string) (string, error) {
	if authFile != "" {
		return authFile, nil
	}
	if confDir != "" {
		return filepath.Join(confDir, "auth.json"), nil
	}
	for _, path := range []string{"/etc/lightstar/auth.json", "/opt/lightstar/conf/auth.json"} {
		if _, err := os.Stat(path); err == nil {
			return path, nil
		}
	}
	return "", fmt.Errorf("auth.json not found: pass --conf or --auth-file")
}

// writeResetPassword replaces passwordHash and authVersion for one account,
// drops any legacy plaintext password/session fields and rewrites auth.json
// atomically with owner-only permissions. Other accounts and unknown fields are
// preserved.
func writeResetPassword(path, user, hash, version string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	users := make(map[string]json.RawMessage)
	if err := json.Unmarshal(data, &users); err != nil {
		return fmt.Errorf("%s: invalid auth.json: %w", path, err)
	}
	raw, ok := users[user]
	if !ok {
		return fmt.Errorf("user %q not found in %s", user, path)
	}
	record := make(map[string]json.RawMessage)
	if err := json.Unmarshal(raw, &record); err != nil {
		return fmt.Errorf("%s: invalid record for user %q: %w", path, user, err)
	}
	passwordHash, err := json.Marshal(hash)
	if err != nil {
		return err
	}
	authVersion, err := json.Marshal(version)
	if err != nil {
		return err
	}
	record["passwordHash"] = passwordHash
	record["authVersion"] = authVersion
	delete(record, "password")
	delete(record, "session")
	updated, err := json.Marshal(record)
	if err != nil {
		return err
	}
	users[user] = updated

	out, err := json.MarshalIndent(users, "", "  ")
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".auth-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	if err := file.Chmod(0600); err != nil {
		return err
	}
	if _, err := file.Write(out); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

// randomPassword returns a cryptographically random password from a
// terminal-friendly alphabet.
func randomPassword(length int) (string, error) {
	if length <= 0 {
		return "", fmt.Errorf("password length must be positive")
	}
	buf := make([]byte, length)
	limit := big.NewInt(int64(len(passwordAlphabet)))
	for i := range buf {
		index, err := rand.Int(rand.Reader, limit)
		if err != nil {
			return "", err
		}
		buf[i] = passwordAlphabet[index.Int64()]
	}
	return string(buf), nil
}

// newCredentialVersion mirrors service.NewToken: a random value that is stored
// per user so every existing session can be invalidated at once.
func newCredentialVersion() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}
