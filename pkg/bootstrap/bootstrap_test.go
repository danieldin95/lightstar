package bootstrap

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v2"
)

// flatten joins every scalar of a decoded YAML document so assertions are not
// affected by the YAML style chosen for quoting.
func flatten(t *testing.T, text string) string {
	t.Helper()
	var value interface{}
	if err := yaml.Unmarshal([]byte(text), &value); err != nil {
		t.Fatalf("invalid user-data YAML: %v\n%s", err, text)
	}
	var parts []string
	var walk func(interface{})
	walk = func(node interface{}) {
		switch typed := node.(type) {
		case map[interface{}]interface{}:
			for key, item := range typed {
				parts = append(parts, strings.TrimSpace(key.(string)))
				walk(item)
			}
		case []interface{}:
			for _, item := range typed {
				walk(item)
			}
		case string:
			parts = append(parts, typed)
		default:
			parts = append(parts, "")
		}
	}
	walk(value)
	return strings.Join(parts, "\n")
}

func TestUserDataIncludesDeployKeyAndClone(t *testing.T) {
	data, err := UserData(Config{
		User:       "ubuntu",
		RepoURL:    "git@github.com:acme/app.git",
		Ref:        "main",
		PostCreate: "make setup",
		DeployKey:  "-----BEGIN OPENSSH PRIVATE KEY-----\nsecret\n-----END OPENSSH PRIVATE KEY-----",
		KnownHosts: "github.com ssh-ed25519 AAAA",
	})
	if err != nil {
		t.Fatal(err)
	}
	flat := flatten(t, data)
	for _, want := range []string{
		"lightstar_deploy_key", "0600", "git@github.com:acme/app.git",
		"--branch", "main", "make setup", "known_hosts",
		"StrictHostKeyChecking=yes", "rm -f /home/ubuntu/.ssh/lightstar_deploy_key",
	} {
		if !strings.Contains(flat, want) {
			t.Fatalf("user-data missing %q:\n%s", want, flat)
		}
	}
}

func TestUserDataPublicRepo(t *testing.T) {
	data, err := UserData(Config{User: "ubuntu", RepoURL: "https://github.com/acme/app.git"})
	if err != nil {
		t.Fatal(err)
	}
	flat := flatten(t, data)
	if strings.Contains(flat, "lightstar_deploy_key") || strings.Contains(data, "write_files:") {
		t.Fatalf("public repository rendered a deploy key:\n%s", data)
	}
	if !strings.Contains(flat, "git clone --depth 1") {
		t.Fatalf("clone missing:\n%s", flat)
	}
}

func TestUserDataValidation(t *testing.T) {
	if _, err := UserData(Config{User: "ubuntu"}); err == nil {
		t.Fatal("empty url accepted")
	}
	if _, err := UserData(Config{User: "ubuntu", RepoURL: "https://x/y.git", RepoPath: "relative/path"}); err == nil {
		t.Fatal("relative path accepted")
	}
}

func TestPreflightCapturesKnownHosts(t *testing.T) {
	old := runGit
	defer func() { runGit = old }()
	var gotArgs []string
	var gotEnv []string
	runGit = func(dir string, env []string, args ...string) ([]byte, error) {
		gotArgs = append([]string{}, args...)
		gotEnv = append([]string{}, env...)
		for _, item := range env {
			if !strings.HasPrefix(item, "GIT_SSH_COMMAND=") {
				continue
			}
			fields := strings.Fields(item)
			for _, field := range fields {
				if strings.HasPrefix(field, "UserKnownHostsFile=") {
					path := strings.TrimPrefix(field, "UserKnownHostsFile=")
					_ = os.WriteFile(path, []byte("github.com ssh-ed25519 AAAA\n"), 0600)
				}
			}
		}
		return []byte("refs/heads/main\tdeadbeef\n"), nil
	}
	known, err := Preflight("git@github.com:acme/app.git", "main", "pem")
	if err != nil {
		t.Fatal(err)
	}
	if known != "github.com ssh-ed25519 AAAA\n" {
		t.Fatalf("known_hosts = %q", known)
	}
	joined := strings.Join(gotArgs, " ")
	if !strings.Contains(joined, "ls-remote --heads git@github.com:acme/app.git main") {
		t.Fatalf("args = %v", gotArgs)
	}
	if !strings.Contains(strings.Join(gotEnv, " "), "GIT_SSH_COMMAND=ssh -i ") {
		t.Fatalf("env = %v", gotEnv)
	}
}

func TestPreflightFailure(t *testing.T) {
	old := runGit
	defer func() { runGit = old }()
	runGit = func(dir string, env []string, args ...string) ([]byte, error) {
		return []byte("fatal: could not read Username"), errTest
	}
	_, err := Preflight("https://example.com/repo.git", "", "")
	if err == nil || !strings.Contains(err.Error(), "git ls-remote") {
		t.Fatalf("error = %v", err)
	}
}

type testError struct{}

func (testError) Error() string { return "exit status 128" }

var errTest = testError{}

// TestPreflightRealGit runs the real git client against a local bare
// repository, validating the argument and environment wiring end to end.
func TestPreflightRealGit(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git is not installed")
	}
	dir := t.TempDir()
	bare := filepath.Join(dir, "repo.git")
	if out, err := exec.Command(git, "init", "--bare", bare).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	known, err := Preflight("file://"+bare, "", "")
	if err != nil {
		t.Fatalf("preflight local repo: %v", err)
	}
	_ = known
}
