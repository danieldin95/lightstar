package bootstrap

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/danieldin95/lightstar/pkg/schema"
	"gopkg.in/yaml.v2"
)

// TestMain keeps the default post-create runner from installing the Codex CLI
// or invoking Codex on the machine running the tests. Individual tests
// re-enable the step they cover.
func TestMain(m *testing.M) {
	os.Setenv("LIGHTSTAR_HARNESS_INSTALL", "0")
	os.Setenv("LIGHTSTAR_ANALYZE", "0")
	os.Exit(m.Run())
}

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
		"StrictHostKeyChecking=yes", "trap", "rm -f", "/var/lib/lightstar-bootstrap/deploy_key",
		DefaultLogPath, ConsoleMarker + " start", "mark clone running", "mark post-create running",
		"/dev/ttyS0", "while IFS= read -r line", "2>/dev/null || true", ">/dev/null", StagingDir,
	} {
		if !strings.Contains(flat, want) {
			t.Fatalf("user-data missing %q:\n%s", want, flat)
		}
	}
	// The installed key stays under ~/.ssh; only its staging copy is removed.
	hasStagingCleanup := false
	for _, line := range strings.Split(flat, "\n") {
		if strings.Contains(line, "rm -f") && strings.Contains(line, "/home/ubuntu/.ssh/lightstar_deploy_key") {
			t.Fatalf("bootstrap removes the installed deploy key:\n%s", line)
		}
		if strings.Contains(line, "rm -f") && strings.Contains(line, "/var/lib/lightstar-bootstrap/deploy_key") {
			hasStagingCleanup = true
		}
	}
	if !hasStagingCleanup {
		t.Fatalf("bootstrap does not clean the staged deploy key:\n%s", flat)
	}
	// cloud-init writes these files before it creates the login user on stock
	// cloud images, so write_files must not name that user as the owner.
	if strings.Contains(string(data), "owner:") {
		t.Fatalf("write_files must not set owner:\n%s", data)
	}
}

func TestUserDataRootHome(t *testing.T) {
	data, err := UserData(Config{
		User:       "root",
		RepoURL:    "https://github.com/acme/app.git",
		DeployKey:  "-----BEGIN OPENSSH PRIVATE KEY-----\nsecret\n-----END OPENSSH PRIVATE KEY-----",
		KnownHosts: "github.com ssh-ed25519 AAAA",
	})
	if err != nil {
		t.Fatal(err)
	}
	flat := flatten(t, data)
	for _, want := range []string{
		"/root/.ssh/lightstar_deploy_key", "/root/repo", "/root/.ssh/known_hosts",
	} {
		if !strings.Contains(flat, want) {
			t.Fatalf("root user-data missing %q:\n%s", want, flat)
		}
	}
	if strings.Contains(flat, "/home/root") {
		t.Fatalf("root user-data uses /home/root:\n%s", flat)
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

func TestUserDataProjectAutomation(t *testing.T) {
	for _, test := range []struct {
		name, commands, wantStage, wantOutput string
		hooks                                 bool
	}{
		{name: "clone only", wantStage: "clone"},
		{name: "default hooks", hooks: true, wantStage: "post-create", wantOutput: "test-auto_RESULT rc=7"},
		{name: "explicit commands", hooks: true, commands: "echo custom-post-create", wantStage: "post-create", wantOutput: "custom-post-create"},
	} {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			repo := filepath.Join(dir, "repo with space's")
			bin := filepath.Join(dir, "bin")
			for _, path := range []string{repo, bin} {
				if err := os.Mkdir(path, 0755); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(filepath.Join(bin, "timeout"), []byte("#!/bin/sh\nshift\nexec \"$@\"\n"), 0700); err != nil {
				t.Fatal(err)
			}
			if test.hooks {
				auto := filepath.Join(repo, ".star", "auto")
				if err := os.MkdirAll(auto, 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(auto, "30-case.sh"), []byte("#!/bin/sh\necho case-ran\nexit 7\n"), 0700); err != nil {
					t.Fatal(err)
				}
			}
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			t.Setenv("AUTO", "")
			t.Setenv("LIGHTSTAR_JOB", "test-auto")
			stageLog := filepath.Join(dir, "star-auto.log")
			t.Setenv("LIGHTSTAR_LOG", stageLog)
			logPath := filepath.Join(dir, "bootstrap.log")
			data, err := UserData(Config{User: "ubuntu", RepoURL: "https://example.com/repo.git", RepoPath: repo,
				PostCreate: test.commands, LogPath: logPath})
			if err != nil {
				t.Fatal(err)
			}
			runScript(t, data, dir, `install() { return 0; }
mv() { return 0; }
su() { case "$4" in *"git clone"*) return 0;; *) bash -c "$4";; esac; }
`)
			logText, err := os.ReadFile(logPath)
			if err != nil {
				t.Fatal(err)
			}
			status, transcript, cut := ParseConsole(string(logText))
			if cut || status.State != "done" || status.Stage != test.wantStage || !strings.Contains(transcript, test.wantOutput) {
				t.Fatalf("status = %+v transcript = %q", status, transcript)
			}
			if strings.Contains(transcript, "failed rc=0") {
				t.Fatalf("a passing stage was reported as failed: %q", transcript)
			}
			stageText, err := os.ReadFile(stageLog)
			if test.hooks && test.commands == "" {
				if err != nil || !strings.Contains(string(stageText), "case-ran") {
					t.Fatalf("case log = %q, %v", stageText, err)
				}
				if !strings.Contains(transcript, "auto case failed rc=7: 30-case.sh") {
					t.Fatalf("case failure does not name the script: %q", transcript)
				}
			} else if !os.IsNotExist(err) {
				t.Fatalf("unexpected automation log = %q, %v", stageText, err)
			}
		})
	}
}

// TestUserDataFailingStageNamesTheScript checks a failing prepare/build hook
// fails the environment with that script's exit code and names the script. The
// console tee can time out or fail; that must not be reported as a stage
// failure (the old "auto build failed rc=0" line) or let the next stage run.
func TestUserDataFailingStageNamesTheScript(t *testing.T) {
	dir := t.TempDir()
	repo := filepath.Join(dir, "repo")
	auto := filepath.Join(repo, ".star", "auto")
	bin := filepath.Join(dir, "bin")
	for _, path := range []string{auto, bin} {
		if err := os.MkdirAll(path, 0755); err != nil {
			t.Fatal(err)
		}
	}
	for name, body := range map[string]string{
		"10-build.sh": "echo first-build-ran\n",
		"20-build.sh": "echo second-build-ran\nexit 5\n",
		"30-case.sh":  "echo case-ran\n",
	} {
		if err := os.WriteFile(filepath.Join(auto, name), []byte(body), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(bin, "timeout"), []byte("#!/bin/sh\nshift\nexec \"$@\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("AUTO", "")
	t.Setenv("LIGHTSTAR_JOB", "test-auto")
	t.Setenv("LIGHTSTAR_LOG", filepath.Join(dir, "star-auto.log"))
	logPath := filepath.Join(dir, "bootstrap.log")
	data, err := UserData(Config{User: "ubuntu", RepoURL: "https://example.com/repo.git", RepoPath: repo, LogPath: logPath})
	if err != nil {
		t.Fatal(err)
	}
	runScriptError(t, data, dir, `install() { return 0; }
mv() { return 0; }
su() { case "$4" in *"git clone"*) return 0;; *) bash -c "$4";; esac; }
`)
	text, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	status, transcript, cut := ParseConsole(string(text))
	if cut || status.State != "failed" || status.Stage != "post-create" || status.ExitCode != 5 {
		t.Fatalf("status = %+v truncated=%v transcript = %q", status, cut, transcript)
	}
	for _, want := range []string{
		"auto build: 10-build.sh",
		"auto build: 20-build.sh",
		"auto build failed rc=5: 20-build.sh",
	} {
		if !strings.Contains(transcript, want) {
			t.Fatalf("transcript missing %q: %q", want, transcript)
		}
	}
	if strings.Contains(transcript, "step 3/3: case") || strings.Contains(transcript, "case-ran") {
		t.Fatalf("a failed build stage must stop before case: %q", transcript)
	}
	if strings.Contains(transcript, "failed rc=0") {
		t.Fatalf("a passing stage was reported as failed: %q", transcript)
	}
}

func TestUserDataMultilinePostCommands(t *testing.T) {
	for _, tc := range []struct {
		name, commands, want string
		fail, missingRepo    bool
	}{
		{"ordered", "printf 'first\\n' > result\nprintf 'second\\n' >> result", "first\nsecond\n", false, false},
		{"windows newlines", "printf 'first\\n' > result\r\nprintf 'second\\n' >> result", "first\nsecond\n", false, false},
		{"shared variables", "MESSAGE='hello world'\nprintf '%s\\n' \"$MESSAGE\" > result", "hello world\n", false, false},
		{"quotes", "printf '%s\\n' \"it's ready\" > result", "it's ready\n", false, false},
		{"stop first failure", "false\nprintf 'must not run\\n' > result", "", true, false},
		{"stop middle failure", "printf 'before\\n' > result\nfalse\nprintf 'must not run\\n' >> result", "before\n", true, false},
		{"missing directory", "printf 'must not run\\n' > result", "", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			repo := filepath.Join(dir, "project with space's")
			if !tc.missingRepo {
				if err := os.Mkdir(repo, 0755); err != nil {
					t.Fatal(err)
				}
			}
			logPath := filepath.Join(dir, "bootstrap.log")
			data, err := UserData(Config{User: "ubuntu", RepoURL: "https://example.com/repo.git", RepoPath: repo,
				PostCreate: tc.commands, DeployKey: "test-deploy-key", LogPath: logPath})
			if err != nil {
				t.Fatal(err)
			}
			var config struct {
				Commands [][]string `yaml:"runcmd"`
			}
			if err := yaml.Unmarshal([]byte(data), &config); err != nil {
				t.Fatal(err)
			}
			if len(config.Commands) != 1 || len(config.Commands[0]) != 3 {
				t.Fatalf("runcmd = %+v", config.Commands)
			}
			// Execute the generated shell and quoting. Replace host setup and
			// cloning with no-ops; post commands run in a temporary directory.
			shim := `install() { return 0; }
mv() { return 0; }
su() { case "$4" in *"git clone"*) return 0;; *) /bin/sh -c "$4";; esac; }
rm() { printf '%s\n' "$@" > "$POST_TEST_CLEANUP"; }
`
			command := config.Commands[0]
			cmd := exec.Command(command[0], command[1], shim+command[2])
			cmd.Dir = dir
			cleanup := filepath.Join(dir, "key-cleanup")
			cmd.Env = append(os.Environ(), "POST_TEST_CLEANUP="+cleanup)
			out, err := cmd.CombinedOutput()
			if (err != nil) != tc.fail {
				t.Fatalf("post commands: %v\n%s", err, out)
			}
			logText, readLogErr := os.ReadFile(logPath)
			if readLogErr != nil {
				t.Fatalf("bootstrap log was not written: %v", readLogErr)
			}
			status, transcript, cut := ParseConsole(string(logText))
			if cut || !strings.Contains(transcript, ConsoleMarker+" start") {
				t.Fatalf("console transcript = %q truncated=%v", transcript, cut)
			}
			if !strings.Contains(transcript, ConsoleMarker+" end") {
				t.Fatalf("transcript has no end marker: %q", transcript)
			}
			if tc.fail {
				if status.State != "failed" || status.Stage != "post-create" || status.ExitCode == 0 {
					t.Fatalf("failed bootstrap status = %+v (%q)", status, transcript)
				}
			} else if status.State != "done" || status.Stage != "post-create" {
				t.Fatalf("completed bootstrap status = %+v (%q)", status, transcript)
			}
			result, readErr := os.ReadFile(filepath.Join(repo, "result"))
			if tc.want == "" {
				if !os.IsNotExist(readErr) {
					t.Fatalf("later command ran after failure: %q, %v", result, readErr)
				}
				if _, err := os.Stat(filepath.Join(dir, "result")); !os.IsNotExist(err) {
					t.Fatal("command ran outside the project directory")
				}
			} else if readErr != nil || string(result) != tc.want {
				t.Fatalf("result = %q, %v; want %q", result, readErr, tc.want)
			}
			removed, err := os.ReadFile(cleanup)
			if err != nil {
				t.Fatalf("cleanup paths were not recorded: %v", err)
			}
			fields := strings.Fields(string(removed))
			contains := func(want string) bool {
				for _, field := range fields {
					if field == want {
						return true
					}
				}
				return false
			}
			if !contains("/var/lib/lightstar-bootstrap/deploy_key") {
				t.Fatalf("staged deploy key was not cleaned up: %q", removed)
			}
			if contains("/home/ubuntu/.ssh/lightstar_deploy_key") {
				t.Fatalf("installed deploy key must stay under ~/.ssh: %q", removed)
			}
		})
	}
}

func TestUserDataLogCapturesPostCreateOutput(t *testing.T) {
	dir := t.TempDir()
	repo := filepath.Join(dir, "repo")
	if err := os.Mkdir(repo, 0755); err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(dir, "bootstrap.log")
	data, err := UserData(Config{User: "ubuntu", RepoURL: "https://example.com/repo.git", RepoPath: repo,
		PostCreate: "echo hello-from-post\necho warn-line >&2", LogPath: logPath})
	if err != nil {
		t.Fatal(err)
	}
	script := runScript(t, data, dir, `install() { return 0; }
mv() { return 0; }
su() { case "$4" in *"git clone"*) return 0;; *) /bin/sh -c "$4";; esac; }
`)
	logText, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"hello-from-post", "warn-line", ConsoleMarker + " start", ConsoleMarker + " end"} {
		if !strings.Contains(string(logText), want) {
			t.Fatalf("bootstrap log missing %q: %q", want, logText)
		}
	}
	status, transcript, cut := ParseConsole(string(logText))
	if cut || status.State != "done" || status.Stage != "post-create" {
		t.Fatalf("status = %+v truncated=%v (%q); script = %s", status, cut, transcript, script)
	}
}

// runScript executes the generated runcmd entry with the given shell shim
// prepended and fails the test when the bootstrap exits non-zero.
func runScript(t *testing.T, userData, dir, shim string) string {
	t.Helper()
	out, err := runScriptError(t, userData, dir, shim)
	if err != nil {
		t.Fatalf("bootstrap script: %v\n%s", err, out)
	}
	return out
}

// runScriptError executes the generated runcmd entry and returns its exit
// status, for tests that expect the bootstrap to fail.
func runScriptError(t *testing.T, userData, dir, shim string) (string, error) {
	t.Helper()
	var config struct {
		Commands [][]string `yaml:"runcmd"`
	}
	if err := yaml.Unmarshal([]byte(userData), &config); err != nil {
		t.Fatal(err)
	}
	if len(config.Commands) != 1 || len(config.Commands[0]) != 3 {
		t.Fatalf("runcmd = %+v", config.Commands)
	}
	command := config.Commands[0]
	cmd := exec.Command(command[0], command[1], shim+command[2])
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func TestParseConsole(t *testing.T) {
	boot := "Linux version 5.15.0\n" +
		ConsoleMarker + " start 2026-12-08T06:00:00Z\n" +
		"Cloning into '/home/ubuntu/repo'...\n" +
		ConsoleMarker + " stage=clone state=running rc=0 at=2026-12-08T06:00:00Z\n" +
		ConsoleMarker + " stage=post-create state=running rc=0 at=2026-12-08T06:00:20Z\n" +
		"make: ok\n" +
		ConsoleMarker + " stage=post-create state=done rc=0 at=2026-12-08T06:00:40Z\n" +
		ConsoleMarker + " end 2026-12-08T06:00:40Z\n" +
		"-----BEGIN SSH HOST KEY KEYS-----\ntrailing noise\n"
	status, transcript, cut := ParseConsole(boot)
	if cut || status.State != "done" || status.Stage != "post-create" || status.ExitCode != 0 {
		t.Fatalf("status = %+v truncated=%v", status, cut)
	}
	if !strings.HasPrefix(transcript, ConsoleMarker+" start") || strings.Contains(transcript, "Linux version") {
		t.Fatalf("transcript = %q", transcript)
	}
	if !strings.Contains(transcript, "make: ok") {
		t.Fatalf("transcript lost command output: %q", transcript)
	}
	if strings.Contains(transcript, "bootstrap end 2026") == false || strings.Contains(transcript, "trailing noise") {
		t.Fatalf("transcript should stop at the end marker: %q", transcript)
	}

	failed := ConsoleMarker + " start 2026-12-08T06:00:00Z\n" +
		ConsoleMarker + " stage=post-create state=failed rc=2 at=2026-12-08T06:01:00Z\n"
	status, _, _ = ParseConsole(failed)
	if status.State != "failed" || status.Stage != "post-create" || status.ExitCode != 2 {
		t.Fatalf("failed status = %+v", status)
	}

	// A tail window that lost the start marker reports truncation.
	window := ConsoleMarker + " stage=clone state=running rc=0 at=2026-12-08T06:00:00Z\n"
	status, transcript, cut = ParseConsole(window)
	if !cut || status.State != "running" || status.Stage != "clone" || !strings.Contains(transcript, "state=running") {
		t.Fatalf("window status = %+v truncated=%v (%q)", status, cut, transcript)
	}

	// Carriage returns from apt/dpkg progress must not break lines.
	status, transcript, cut = ParseConsole(ConsoleMarker + " start 2026-12-08T06:00:00Z\n" +
		"(Reading database ... 5%\r(Reading database ... 50%)\r\n" +
		ConsoleMarker + " stage=clone state=done rc=0 at=2026-12-08T06:00:40Z\n")
	if strings.Contains(transcript, "\r") || !strings.Contains(transcript, "(Reading database ... 50%)") {
		t.Fatalf("transcript kept carriage returns: %q", transcript)
	}

	// Kernel noise with no bootstrap marker yet means "not started".
	status, transcript, cut = ParseConsole("Booting...\nlogin: \n")
	if status.State != "pending" || cut || transcript != "" {
		t.Fatalf("pending status = %+v truncated=%v (%q)", status, cut, transcript)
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

func TestGerritPatchSet(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	dir := t.TempDir()
	git := func(repo string, args ...string) string {
		t.Helper()
		command := []string{"-C", repo, "-c", "user.name=Test", "-c", "user.email=test@example.org", "-c", "commit.gpgsign=false"}
		out, err := exec.Command("git", append(command, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	const ref = "refs/changes/18/98518/1"
	const missing = "refs/changes/18/98518/2"
	source := filepath.Join(dir, "source")
	url := "file://" + source
	git(dir, "init", "-q", source)
	git(source, "symbolic-ref", "HEAD", "refs/heads/main")
	git(source, "commit", "--allow-empty", "-qm", "base")
	git(source, "checkout", "-q", "--detach")
	git(source, "commit", "--allow-empty", "-qm", "patch set")
	patch := git(source, "rev-parse", "HEAD")
	git(source, "update-ref", ref, patch)
	git(source, "checkout", "-q", "main")

	result, err := PreflightWithBranches(url, ref, "")
	if err != nil || strings.Join(result.Branches, ",") != "main" {
		t.Fatalf("patch set and branches: %+v, %v", result, err)
	}
	if _, err := Preflight(url, ref, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := PreflightWithBranches(url, missing, ""); err == nil || !strings.Contains(err.Error(), missing) {
		t.Fatalf("existing branch masked missing patch set: %v", err)
	}
	if _, err := Preflight(url, missing, ""); err == nil {
		t.Fatal("missing patch set passed creation preflight")
	}

	project := filepath.Join(dir, "project with space's")
	auto := filepath.Join(dir, "auto")
	// A previous fetch failed after git init. A rerun must retry it.
	git(dir, "init", "-q", project)
	data, err := UserData(Config{
		RepoURL: url, Ref: ref, RepoPath: project, Rerun: true,
		Auto:    &AutoRepo{URL: url, Ref: ref, Path: auto},
		LogPath: filepath.Join(dir, "bootstrap.log"), PostCreate: "git rev-parse HEAD > checked-out",
	})
	if err != nil {
		t.Fatal(err)
	}
	data = strings.ReplaceAll(data, StagingDir, filepath.Join(dir, "staging"))
	runScript(t, data, dir, `install() { return 0; }
su() { /bin/sh -c "$4"; }
`)
	for _, repo := range []string{project, auto} {
		if head := git(repo, "rev-parse", "HEAD"); head != patch {
			t.Fatalf("checkout %s = %s, want %s", repo, head, patch)
		}
		if name := git(repo, "rev-parse", "--abbrev-ref", "HEAD"); name != "HEAD" {
			t.Fatalf("expected detached HEAD, got %s", name)
		}
	}
	if got, err := os.ReadFile(filepath.Join(project, "checked-out")); err != nil || strings.TrimSpace(string(got)) != patch {
		t.Fatalf("post-create saw %q, want %s: %v", got, patch, err)
	}
}

// TestRerunCommandStagesCredentialsAndRunsScript checks the guest side of a
// bootstrap rerun: cloud-init is not there to stage the deploy keys, so the
// command restores them and runs the same setup script as the first boot.
func TestRerunCommandStagesCredentialsAndRunsScript(t *testing.T) {
	command, err := RerunCommand(Config{
		User: "ubuntu", RepoURL: "https://example.com/repo.git", RepoPath: "/home/ubuntu/repo",
		PostCreate: "make setup", DeployKey: "-----BEGIN OPENSSH PRIVATE KEY-----\nsecret\n-----END OPENSSH PRIVATE KEY-----",
		KnownHosts: "github.com ssh-ed25519 AAAA",
		Auto: &AutoRepo{
			URL: "https://example.com/auto.git", Path: "/home/ubuntu/star-auto",
			DeployKey: "-----BEGIN OPENSSH PRIVATE KEY-----\nauto-secret\n-----END OPENSSH PRIVATE KEY-----",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"cat > '/var/lib/lightstar-bootstrap/deploy_key' <<'LIGHTSTAR_DEPLOY_KEY'",
		"secret\n-----END OPENSSH PRIVATE KEY-----",
		"cat > '/var/lib/lightstar-bootstrap/auto_deploy_key' <<'LIGHTSTAR_AUTO_DEPLOY_KEY'",
		"auto-secret\n-----END OPENSSH PRIVATE KEY-----",
		"cat > '/var/lib/lightstar-bootstrap/known_hosts' <<'LIGHTSTAR_KNOWN_HOSTS'",
		"cat > '/var/lib/lightstar-bootstrap/bootstrap.sh' <<'LIGHTSTAR_BOOTSTRAP'",
		"re-running the project setup",
		"if [ -d '/home/ubuntu/repo/.git' ]; then",
		"reusing the existing project checkout",
		"rm -f '/var/lib/lightstar-bootstrap/retry.sh'",
		ConsoleMarker + " start",
		ConsoleMarker + " end",
		"&& /bin/bash '/var/lib/lightstar-bootstrap/bootstrap.sh'",
	} {
		if !strings.Contains(command, want) {
			t.Fatalf("rerun command missing %q:\n%s", want, command)
		}
	}
	// The guest agent already proves qemu-guest-agent is installed, and the
	// first-boot only package step must not slow every rerun down.
	if strings.Contains(command, "apt-get update") {
		t.Fatalf("rerun command repeats the first-boot package installation:\n%s", command)
	}
}

// TestRerunScriptReusesCheckout runs the rerun script in a checkout that is
// already complete: the post-create stage must run without cloning again, and
// the transcript must still end in a parsed done state.
func TestRerunScriptReusesCheckout(t *testing.T) {
	dir := t.TempDir()
	repo := filepath.Join(dir, "repo with space's")
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0755); err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(dir, "bootstrap.log")
	script, _, err := renderScript(Config{
		User: "ubuntu", RepoURL: "https://example.com/repo.git", RepoPath: repo,
		PostCreate: "echo custom-post-create-ran", LogPath: logPath, Rerun: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	runBootstrapScript(t, script, dir)
	text, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	status, transcript, cut := ParseConsole(string(text))
	if cut || status.State != "done" || status.Stage != "post-create" {
		t.Fatalf("status = %+v truncated=%v transcript = %q", status, cut, transcript)
	}
	for _, want := range []string{"reusing the existing project checkout", "custom-post-create-ran"} {
		if !strings.Contains(transcript, want) {
			t.Fatalf("transcript missing %q: %q", want, transcript)
		}
	}
}

// TestRerunScriptClonesMissingCheckout covers a rerun after a clone failure:
// the checkout does not exist yet, so the clone stage runs before post-create.
func TestRerunScriptClonesMissingCheckout(t *testing.T) {
	dir := t.TempDir()
	repo := filepath.Join(dir, "repo")
	if err := os.Mkdir(repo, 0755); err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(dir, "bootstrap.log")
	script, _, err := renderScript(Config{
		User: "ubuntu", RepoURL: "https://example.com/repo.git", RepoPath: repo,
		PostCreate: "echo custom-post-create-ran", LogPath: logPath, Rerun: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	runBootstrapScript(t, script, dir)
	text, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	status, transcript, cut := ParseConsole(string(text))
	if cut || status.State != "done" || status.Stage != "post-create" {
		t.Fatalf("status = %+v truncated=%v transcript = %q", status, cut, transcript)
	}
	if !strings.Contains(transcript, "custom-post-create-ran") ||
		!strings.Contains(transcript, ConsoleMarker+" stage=clone state=running") {
		t.Fatalf("clone + post-create stages missing: %q", transcript)
	}
}

// TestRerunScriptBacksUpNonEmptyCheckout covers a stale, non-empty destination
// without a .git directory: it is moved to a timestamped backup before the
// clone runs instead of making git clone fail.
func TestRerunScriptBacksUpNonEmptyCheckout(t *testing.T) {
	dir := t.TempDir()
	repo := filepath.Join(dir, "repo")
	if err := os.Mkdir(repo, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "stale.txt"), []byte("keep"), 0644); err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(dir, "bootstrap.log")
	script, _, err := renderScript(Config{
		User: "ubuntu", RepoURL: "https://example.com/repo.git", RepoPath: repo,
		PostCreate: "echo custom-post-create-ran", LogPath: logPath, Rerun: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	// The clone is faked, but it recreates the destination like a real clone.
	shim := `install() { return 0; }
su() { case "$4" in *"git clone"*) dest=${4##* }; dest=${dest#\'}; dest=${dest%\'}; mkdir -p "$dest";; *) /bin/sh -c "$4";; esac; }
`
	cmd := exec.Command("bash", "-euc", shim+script)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("bootstrap script: %v\n%s", err, out)
	}
	text, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	status, transcript, cut := ParseConsole(string(text))
	if cut || status.State != "done" || status.Stage != "post-create" {
		t.Fatalf("status = %+v truncated=%v transcript = %q", status, cut, transcript)
	}
	if !strings.Contains(transcript, "moved the existing project checkout") ||
		!strings.Contains(transcript, "custom-post-create-ran") {
		t.Fatalf("backup + post-create stages missing: %q", transcript)
	}
	matches, err := filepath.Glob(repo + ".bak-*")
	if err != nil || len(matches) != 1 {
		t.Fatalf("backup directories = %v, %v", matches, err)
	}
	kept, err := os.ReadFile(filepath.Join(matches[0], "stale.txt"))
	if err != nil || string(kept) != "keep" {
		t.Fatalf("backup did not preserve the old path: %q, %v", kept, err)
	}
	if _, err := os.Stat(repo); err != nil {
		t.Fatalf("clone destination was not recreated: %v", err)
	}
}

// TestUserDataBacksUpExistingCheckout covers a first-boot cloud-init run on a
// template or image that already carries the checkout path (for example an
// image exported from a bootstrapped guest). The existing path is moved to a
// timestamped backup and the requested repository is cloned instead of git
// failing with "destination path already exists and is not an empty directory".
func TestUserDataBacksUpExistingCheckout(t *testing.T) {
	for _, tc := range []struct {
		name   string
		hasGit bool
	}{
		{name: "complete checkout in image", hasGit: true},
		{name: "stale non-empty directory", hasGit: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			repo := filepath.Join(dir, "repo")
			if err := os.MkdirAll(repo, 0755); err != nil {
				t.Fatal(err)
			}
			if tc.hasGit {
				if err := os.Mkdir(filepath.Join(repo, ".git"), 0755); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(filepath.Join(repo, "stale.txt"), []byte("keep"), 0644); err != nil {
				t.Fatal(err)
			}
			logPath := filepath.Join(dir, "bootstrap.log")
			data, err := UserData(Config{
				User: "ubuntu", RepoURL: "https://example.com/repo.git", RepoPath: repo,
				PostCreate: "echo first-boot-post-create-ran", LogPath: logPath,
			})
			if err != nil {
				t.Fatal(err)
			}
			shim := `install() { return 0; }
su() { case "$4" in *"git clone"*) dest=${4##* }; dest=${dest#\'}; dest=${dest%\'}; mkdir -p "$dest";; *) /bin/sh -c "$4";; esac; }
`
			runScript(t, data, dir, shim)
			text, err := os.ReadFile(logPath)
			if err != nil {
				t.Fatal(err)
			}
			status, transcript, cut := ParseConsole(string(text))
			if cut || status.State != "done" || status.Stage != "post-create" {
				t.Fatalf("status = %+v truncated=%v transcript = %q", status, cut, transcript)
			}
			if !strings.Contains(transcript, "moved the existing project checkout") ||
				!strings.Contains(transcript, "first-boot-post-create-ran") {
				t.Fatalf("backup + post-create stages missing: %q", transcript)
			}
			if strings.Contains(transcript, "reusing the existing project checkout") {
				t.Fatalf("first boot must clone the requested repository: %q", transcript)
			}
			matches, err := filepath.Glob(repo + ".bak-*")
			if err != nil || len(matches) != 1 {
				t.Fatalf("backup directories = %v, %v", matches, err)
			}
			kept, err := os.ReadFile(filepath.Join(matches[0], "stale.txt"))
			if err != nil || string(kept) != "keep" {
				t.Fatalf("backup did not preserve the old path: %q, %v", kept, err)
			}
			if _, err := os.Stat(repo); err != nil {
				t.Fatalf("clone destination was not recreated: %v", err)
			}
		})
	}
}

// runBootstrapScript executes a rendered bootstrap script with the host setup
// replaced by no-ops, so tests stay off /var/log, the network and root.
func runBootstrapScript(t *testing.T, script, dir string) string {
	t.Helper()
	shim := `install() { return 0; }
mv() { return 0; }
su() { case "$4" in *"git clone"*) return 0;; *) /bin/sh -c "$4";; esac; }
`
	cmd := exec.Command("bash", "-euc", shim+script)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("bootstrap script: %v\n%s", err, out)
	}
	return string(out)
}

// TestUserDataSeparateAutoRepo checks that a dedicated automation repository
// is cloned beside the project, its deploy key is staged independently, and
// the stage scripts run with the project checkout as the working directory
// while AUTO points at the automation repository.
func TestUserDataSeparateAutoRepo(t *testing.T) {
	for _, tc := range []struct {
		name, layout, dir string
	}{
		{name: "scripts at repo root"},
		{name: "scripts in star/auto", layout: ".star/auto"},
		{name: "explicit script dir", layout: "scripts", dir: "scripts"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			project := filepath.Join(dir, "project")
			autoRepo := filepath.Join(dir, "star-auto")
			bin := filepath.Join(dir, "bin")
			scripts := filepath.Join(autoRepo, tc.layout)
			for _, path := range []string{project, scripts, bin} {
				if err := os.MkdirAll(path, 0755); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(filepath.Join(bin, "timeout"), []byte("#!/bin/sh\nshift\nexec \"$@\"\n"), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(scripts, "10-prepare.sh"),
				[]byte("#!/bin/sh\npwd > prepared-cwd\n"), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(scripts, "30-case.sh"),
				[]byte("#!/bin/sh\necho auto-dir=$AUTO\necho case-ran\n"), 0700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			t.Setenv("AUTO", "")
			t.Setenv("LIGHTSTAR_JOB", "test-auto")
			t.Setenv("LIGHTSTAR_LOG", filepath.Join(dir, "star-auto.log"))
			logPath := filepath.Join(dir, "bootstrap.log")
			data, err := UserData(Config{
				User: "ubuntu", RepoURL: "https://example.com/project.git", RepoPath: project,
				DeployKey: "project-key", KnownHosts: "github.com ssh-ed25519 PROJECT\n",
				Auto: &AutoRepo{
					URL: "https://example.com/auto.git", Path: autoRepo, Dir: tc.dir,
					DeployKey: "auto-key", KnownHosts: "github.com ssh-ed25519 AUTO\n",
				},
				LogPath: logPath,
			})
			if err != nil {
				t.Fatal(err)
			}
			flat := flatten(t, data)
			for _, want := range []string{
				"https://example.com/auto.git", autoRepo, "lightstar_auto_deploy_key",
				"auto_deploy_key", "clone-auto", "GIT_SSH_COMMAND",
				"github.com ssh-ed25519 PROJECT", "github.com ssh-ed25519 AUTO",
			} {
				if !strings.Contains(flat, want) {
					t.Fatalf("user-data missing %q:\n%s", want, flat)
				}
			}
			runScript(t, data, dir, `install() { return 0; }
mv() { return 0; }
su() { case "$4" in *"git clone"*) return 0;; *) bash -c "$4";; esac; }
`)
			text, err := os.ReadFile(logPath)
			if err != nil {
				t.Fatal(err)
			}
			status, transcript, cut := ParseConsole(string(text))
			if cut || status.State != "done" || status.Stage != "post-create" {
				t.Fatalf("status = %+v truncated=%v transcript = %q", status, cut, transcript)
			}
			for _, want := range []string{
				ConsoleMarker + " stage=clone-auto state=done", "auto-dir=" + scripts, "case-ran",
			} {
				if !strings.Contains(transcript, want) {
					t.Fatalf("transcript missing %q: %q", want, transcript)
				}
			}
			cwd, err := os.ReadFile(filepath.Join(project, "prepared-cwd"))
			if err != nil {
				t.Fatal(err)
			}
			if strings.TrimSpace(string(cwd)) != project {
				t.Fatalf("stage scripts ran in %q, want project checkout %q", strings.TrimSpace(string(cwd)), project)
			}
		})
	}
}

func TestUserDataSeparateAutoRepoValidation(t *testing.T) {
	base := Config{User: "ubuntu", RepoURL: "https://example.com/project.git", RepoPath: "/home/ubuntu/repo"}
	for name, auto := range map[string]*AutoRepo{
		"relative path": {URL: "https://example.com/auto.git", Path: "star-auto"},
		"same path":     {URL: "https://example.com/auto.git", Path: "/home/ubuntu/repo"},
		"absolute dir":  {URL: "https://example.com/auto.git", Path: "/home/ubuntu/star-auto", Dir: "/etc"},
		"escaping dir":  {URL: "https://example.com/auto.git", Path: "/home/ubuntu/star-auto", Dir: "../other"},
	} {
		t.Run(name, func(t *testing.T) {
			cfg := base
			cfg.Auto = auto
			if _, err := UserData(cfg); err == nil {
				t.Fatalf("accepted invalid automation repository: %+v", auto)
			}
		})
	}
}

// TestUserDataAutoRepoInheritsProjectKey checks that an automation repository
// without its own deploy key clones with the project deploy key and does not
// stage a second credential file.
func TestUserDataAutoRepoInheritsProjectKey(t *testing.T) {
	data, err := UserData(Config{
		User:       "ubuntu",
		RepoURL:    "https://example.com/project.git",
		DeployKey:  "project-key",
		KnownHosts: "github.com ssh-ed25519 AAAA\n",
		Auto:       &AutoRepo{URL: "https://example.com/auto.git"},
	})
	if err != nil {
		t.Fatal(err)
	}
	flat := flatten(t, data)
	for _, unwanted := range []string{"lightstar_auto_deploy_key", "auto_deploy_key"} {
		if strings.Contains(flat, unwanted) {
			t.Fatalf("auto repository staged its own credential %q:\n%s", unwanted, flat)
		}
	}
	if strings.Count(flat, "GIT_SSH_COMMAND=") != 2 ||
		strings.Count(flat, "-i /home/ubuntu/.ssh/lightstar_deploy_key") != 2 {
		t.Fatalf("both repositories must use the project key:\n%s", flat)
	}
	for _, want := range []string{"https://example.com/auto.git", "clone-auto", "mark clone-auto running"} {
		if !strings.Contains(flat, want) {
			t.Fatalf("user-data missing %q:\n%s", want, flat)
		}
	}
}

// TestUserDataAutoTemplateWorksInBothModes checks the same template expression
// used by the postCreate and stage-starter docs: without project.auto it
// resolves the project's .star/auto, and with project.auto it sees the AUTO
// exported by the bootstrap pointing at the automation repository.
func TestUserDataAutoTemplateWorksInBothModes(t *testing.T) {
	for _, tc := range []struct {
		name, autoLayout string
		separate         bool
	}{
		{name: "inline project scripts"},
		{name: "separate repo scripts at root", separate: true},
		{name: "separate repo in star/auto", separate: true, autoLayout: ".star/auto"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			project := filepath.Join(dir, "project")
			autoRepo := filepath.Join(dir, "star-auto")
			if err := os.MkdirAll(project, 0755); err != nil {
				t.Fatal(err)
			}
			want := filepath.Join(project, ".star", "auto")
			cfg := Config{
				User: "ubuntu", RepoURL: "https://example.com/project.git", RepoPath: project,
				PostCreate: "printf '%s\\n' \"${AUTO:-$PWD/.star/auto}\" > auto-seen",
				LogPath:    filepath.Join(dir, "bootstrap.log"),
			}
			if tc.separate {
				want = filepath.Join(autoRepo, tc.autoLayout)
				// Create the selected script directory so the bootstrap's
				// auto-detect resolves it the same way the runner would.
				if err := os.MkdirAll(want, 0755); err != nil {
					t.Fatal(err)
				}
				cfg.Auto = &AutoRepo{URL: "https://example.com/auto.git", Path: autoRepo}
			} else {
				if err := os.MkdirAll(want, 0755); err != nil {
					t.Fatal(err)
				}
			}
			data, err := UserData(cfg)
			if err != nil {
				t.Fatal(err)
			}
			runScript(t, data, dir, `install() { return 0; }
mv() { return 0; }
su() { case "$4" in *"git clone"*) return 0;; *) bash -c "$4";; esac; }
`)
			// The postCreate runs after `cd project`, so relative output lands here.
			seen, err := os.ReadFile(filepath.Join(project, "auto-seen"))
			if err != nil {
				t.Fatal(err)
			}
			if strings.TrimSpace(string(seen)) != want {
				t.Fatalf("AUTO = %q, want %q", strings.TrimSpace(string(seen)), want)
			}
		})
	}
}

func TestPreflightWithBranches(t *testing.T) {
	old := runGit
	defer func() { runGit = old }()
	var gotArgs []string
	runGit = func(dir string, env []string, args ...string) ([]byte, error) {
		gotArgs = append([]string{}, args...)
		return []byte("deadbeef\trefs/heads/main\ncafe\trefs/heads/dev\nbeef\trefs/tags/v1\n"), nil
	}
	result, err := PreflightWithBranches("https://example.com/repo.git", "main", "")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(result.Branches, ",") != "dev,main" {
		t.Fatalf("branches = %v", result.Branches)
	}
	joined := strings.Join(gotArgs, " ")
	if joined != "ls-remote --heads https://example.com/repo.git" {
		t.Fatalf("args = %v", gotArgs)
	}
}

// TestDefaultPostCreateHarnessRunsBeforeAutoScripts checks the default runner
// installs the Codex CLI with the official installer before it starts the
// project's auto scripts.
func TestDefaultPostCreateHarnessRunsBeforeAutoScripts(t *testing.T) {
	call := strings.LastIndex(DefaultPostCreate, "install_harness")
	prepare := strings.Index(DefaultPostCreate, `say "step 1/3: prepare"`)
	if call < 0 || prepare < 0 || call > prepare {
		t.Fatalf("install_harness call = %d, prepare = %d", call, prepare)
	}
	for _, want := range []string{
		"curl -fsSL https://chatgpt.com/codex/install.sh | sh",
		"harness: codex installed",
	} {
		if !strings.Contains(DefaultPostCreate, want) {
			t.Fatalf("default post-create missing %q", want)
		}
	}
	for _, unwanted := range []string{
		"npm install", "nodesource", "@openai/codex", "@deepseek-ai/dsh", "harness_install_node",
	} {
		if strings.Contains(DefaultPostCreate, unwanted) {
			t.Fatalf("default post-create still references %q; Codex uses the official installer", unwanted)
		}
	}
}

// defaultPostCreateRun is one default post-create runner execution.
type defaultPostCreateRun struct {
	Output string
	Log    string
	Repo   string
	Err    error
}

// runDefaultPostCreateProject runs the default post-create runner against a
// temporary project. Extra auto scripts override the default passing case
// script. Shims are placed first on PATH.
func runDefaultPostCreateProject(t *testing.T, env, shims, scripts map[string]string) defaultPostCreateRun {
	t.Helper()
	dir := t.TempDir()
	repo := filepath.Join(dir, "repo")
	auto := filepath.Join(repo, ".star", "auto")
	bin := filepath.Join(dir, "bin")
	for _, p := range []string{auto, bin} {
		if err := os.MkdirAll(p, 0755); err != nil {
			t.Fatal(err)
		}
	}
	write := func(dir, name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0700); err != nil {
			t.Fatal(err)
		}
	}
	write(bin, "timeout", "#!/bin/sh\nshift\nexec \"$@\"\n")
	for name, body := range shims {
		write(bin, name, body)
	}
	write(auto, "30-case.sh", "#!/bin/sh\necho case-ran\n")
	for name, body := range scripts {
		write(auto, name, body)
	}
	logPath := filepath.Join(dir, "star-auto.log")
	t.Setenv("PATH", bin+":/usr/bin:/bin")
	t.Setenv("AUTO", "")
	t.Setenv("LIGHTSTAR_JOB", "test-auto")
	t.Setenv("LIGHTSTAR_LOG", logPath)
	for key, value := range env {
		t.Setenv(key, value)
	}
	scriptPath := filepath.Join(dir, "post-create.sh")
	if err := os.WriteFile(scriptPath, []byte(DefaultPostCreate), 0700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", scriptPath)
	cmd.Dir = repo
	out, err := cmd.CombinedOutput()
	logText, readErr := os.ReadFile(logPath)
	if readErr != nil {
		t.Fatal(readErr)
	}
	return defaultPostCreateRun{Output: string(out), Log: string(logText), Repo: repo, Err: err}
}

// runDefaultPostCreate runs the default post-create runner and fails the test
// when the runner exits non-zero.
func runDefaultPostCreate(t *testing.T, env, shims map[string]string) (string, string) {
	t.Helper()
	run := runDefaultPostCreateProject(t, env, shims, nil)
	if run.Err != nil {
		t.Fatalf("post-create runner: %v\n%s", run.Err, run.Output)
	}
	return run.Output, run.Log
}

func TestDefaultPostCreateHarnessWarnsAndContinues(t *testing.T) {
	out, _ := runDefaultPostCreate(t, map[string]string{
		"LIGHTSTAR_HARNESS_INSTALL": "1",
		"HOME":                      t.TempDir(),
	}, map[string]string{
		"sudo": "#!/bin/sh\nexit 127\n",
		"curl": "#!/bin/sh\nexit 1\n",
	})
	for _, want := range []string{"warn: harness:", "case-ran", "test-auto_RESULT rc=0"} {
		if !strings.Contains(out, want) {
			t.Fatalf("output missing %q:\n%s", want, out)
		}
	}
}

func TestDefaultPostCreateHarnessCanBeSkipped(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "curl-called")
	out, _ := runDefaultPostCreate(t, map[string]string{
		"LIGHTSTAR_HARNESS_INSTALL": "0",
	}, map[string]string{
		"curl": "#!/bin/sh\necho called > '" + marker + "'\nexit 1\n",
	})
	if !strings.Contains(out, "harness: installation skipped") {
		t.Fatalf("skip message missing:\n%s", out)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("curl was invoked while the harness step was disabled: %v", err)
	}
}

func TestDefaultPostCreateHarnessInstallsWithCurl(t *testing.T) {
	home := t.TempDir()
	argsFile := filepath.Join(t.TempDir(), "curl-args")
	npmMarker := filepath.Join(t.TempDir(), "npm-called")
	configPath := filepath.Join(home, ".codex", "config.toml")
	configBefore := "model = \"deepseek-flash\"\n"
	if err := os.MkdirAll(filepath.Dir(configPath), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, []byte(configBefore), 0600); err != nil {
		t.Fatal(err)
	}
	curlShim := `#!/bin/sh
printf '%s\n' "$*" >> '` + argsFile + `'
cat <<'LIGHTSTAR_CODEX_INSTALLER'
mkdir -p "$HOME/.local/bin"
printf '%s\n' '#!/bin/sh' 'exit 0' > "$HOME/.local/bin/codex"
chmod +x "$HOME/.local/bin/codex"
LIGHTSTAR_CODEX_INSTALLER
`
	out, _ := runDefaultPostCreate(t, map[string]string{
		"LIGHTSTAR_HARNESS_INSTALL": "1",
		"HOME":                      home,
	}, map[string]string{
		"curl": curlShim,
		"npm":  "#!/bin/sh\necho called > '" + npmMarker + "'\nexit 1\n",
	})
	if !strings.Contains(out, "harness: codex installed") {
		t.Fatalf("install message missing:\n%s", out)
	}
	if strings.Contains(out, "harness: dsh installed") {
		t.Fatalf("dsh must not be installed:\n%s", out)
	}
	args, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatalf("curl was not invoked: %v\n%s", err, out)
	}
	if got := strings.TrimSpace(string(args)); got != "-fsSL https://chatgpt.com/codex/install.sh" {
		t.Fatalf("curl args = %q, want the official installer", got)
	}
	codex := filepath.Join(home, ".local", "bin", "codex")
	if _, err := os.Stat(codex); err != nil {
		t.Fatalf("installer did not produce %s: %v\n%s", codex, err, out)
	}
	if _, err := os.Stat(npmMarker); !os.IsNotExist(err) {
		t.Fatalf("npm was invoked by the Codex installer path: %v", err)
	}
	configAfter, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("config.toml was removed by the harness install: %v", err)
	}
	if string(configAfter) != configBefore {
		t.Fatalf("config.toml changed during harness install: %q", configAfter)
	}
}

func TestUserDataCatalogAuth(t *testing.T) {
	codexAuth := `{"auth_mode":"chatgpt","tokens":{"access_token":"sk-codex-test"}}`
	deepSeekKey := "sk-deepseek-test"
	data, err := UserData(Config{
		User: "dev", RepoURL: "https://example.com/repo.git",
		ActiveAuth:              schema.AuthProviderDeepSeek,
		CodexAuth:               codexAuth,
		DeepSeekKey:             deepSeekKey,
		DeepSeekBaseURL:         "https://ds.example/v1",
		DeepSeekModel:           "deepseek-v4-pro",
		DeepSeekReasoningEffort: "max",
		CodexLBToken:            "sk-clb-test",
	})
	if err != nil {
		t.Fatal(err)
	}
	flat := flatten(t, data)
	for _, want := range []string{
		"/var/lib/lightstar-bootstrap/codex_config.toml",
		"/var/lib/lightstar-bootstrap/codex_models.json",
		"/home/dev/.codex/config.toml",
		"/home/dev/.codex/models.json",
		deepSeekKey,
		`[model_providers.deepseek]`,
		`experimental_bearer_token = "sk-deepseek-test"`,
		`model = "deepseek-v4-pro"`,
		`model_reasoning_effort = "max"`,
		`base_url = "https://ds.example/v1"`,
		`model_provider = "deepseek"`,
		`model_catalog_json = "~/.codex/models.json"`,
		codexConfigMarker,
		`[projects."/home/dev/repo"]`,
		`trust_level = "trusted"`,
		`"deepseek-flash"`, `"deepseek-v4-pro"`,
		`/home/dev/.codex/.lightstar-auth.managed`,
	} {
		if !strings.Contains(flat, want) {
			t.Fatalf("user-data missing %q:\n%s", want, flat)
		}
	}
	if strings.Contains(flat, "codex_auth.json") ||
		strings.Contains(flat, "sk-codex-test") ||
		strings.Contains(flat, "sk-clb-test") {
		t.Fatalf("user-data staged an inactive provider:\n%s", flat)
	}
	if strings.Contains(flat, ".dsh") {
		t.Fatalf("user-data still references dsh:\n%s", flat)
	}
	var config struct {
		Commands [][]string `yaml:"runcmd"`
	}
	if err := yaml.Unmarshal([]byte(data), &config); err != nil {
		t.Fatal(err)
	}
	if len(config.Commands) != 1 || len(config.Commands[0]) != 3 {
		t.Fatalf("runcmd = %+v", config.Commands)
	}
	script := config.Commands[0][2]
	// The bootstrap script only moves the staged files into home; it must not
	// embed the credentials themselves (the script is kept on disk in the guest).
	for _, secret := range []string{"sk-codex-test", "sk-deepseek-test", "sk-clb-test"} {
		if strings.Contains(script, secret) {
			t.Fatalf("bootstrap script embeds secret %q:\n%s", secret, script)
		}
	}
	for _, want := range []string{
		"/home/dev/.codex/auth.json", "/home/dev/.codex/config.toml",
		"/home/dev/.codex/models.json",
		"/home/dev/.codex/.lightstar-auth.managed",
		"install -d -m 0700 -o dev -g dev",
		"rm -f '/home/dev/.codex/config.toml' '/home/dev/.codex/models.json'",
		"rm -f '/home/dev/.codex/auth.json' '/home/dev/.codex/.lightstar-auth.managed'",
		"rm -f", "codex_config.toml", "codex_models.json",
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("bootstrap script missing %q:\n%s", want, script)
		}
	}
}

func TestRerunCommandStagesCatalogAuth(t *testing.T) {
	command, err := RerunCommand(Config{
		User: "dev", RepoURL: "https://example.com/repo.git", RepoPath: "/home/dev/repo",
		PostCreate:              "echo done",
		ActiveAuth:              schema.AuthProviderDeepSeek,
		CodexAuth:               `{"OPENAI_API_KEY":"sk-codex-test"}`,
		DeepSeekKey:             "sk-deepseek-test",
		DeepSeekBaseURL:         "https://ds.example/v1",
		DeepSeekModel:           "deepseek-v4-pro",
		DeepSeekReasoningEffort: "max",
		CodexLBToken:            "sk-clb-test",
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"cat > '/var/lib/lightstar-bootstrap/codex_config.toml' <<'LIGHTSTAR_CODEX_CONFIG'",
		"cat > '/var/lib/lightstar-bootstrap/codex_models.json' <<'LIGHTSTAR_CODEX_MODELS'",
		"sk-deepseek-test",
		`[model_providers.deepseek]`, `experimental_bearer_token = "sk-deepseek-test"`,
		`model_reasoning_effort = "max"`,
		`model_catalog_json = "~/.codex/models.json"`, `"deepseek-flash"`,
		`base_url = "https://ds.example/v1"`,
		`[projects."/home/dev/repo"]`, `trust_level = "trusted"`,
	} {
		if !strings.Contains(command, want) {
			t.Fatalf("rerun command missing %q:\n%s", want, command)
		}
	}
	for _, unwanted := range []string{"codex_auth.json", "sk-codex-test", "sk-clb-test"} {
		if strings.Contains(command, unwanted) {
			t.Fatalf("rerun command staged inactive provider %q:\n%s", unwanted, command)
		}
	}
	if strings.Contains(command, "deepseek_credentials.yaml") {
		t.Fatalf("rerun command still stages the dsh credentials file:\n%s", command)
	}
}

func TestDefaultPostCreateRunsCodexAnalysisAfterCase(t *testing.T) {
	work := t.TempDir()
	caseMarker := filepath.Join(work, "case-finished")
	promptFile := filepath.Join(work, "prompt.txt")
	argsFile := filepath.Join(work, "args.txt")
	bootLog := filepath.Join(work, "bootstrap.log")
	aiLog := filepath.Join(work, "ai.log")
	if err := os.WriteFile(bootLog, []byte("== star-bootstrap start\n"), 0600); err != nil {
		t.Fatal(err)
	}
	shim := "#!/bin/sh\nout=\"\"\nprev=\"\"\nfor a in \"$@\"; do\n" +
		"  if [ \"$prev\" = \"-o\" ]; then out=\"$a\"; fi\n  prev=\"$a\"\ndone\n" +
		"printf '%s\\n' \"$*\" > '" + argsFile + "'\n" +
		"cat > '" + promptFile + "'\n" +
		"if [ ! -f '" + caseMarker + "' ]; then exit 9; fi\n" +
		"if [ -n \"$out\" ]; then printf '# AI report\\n\\nAGREE\\n' > \"$out\"; fi\n" +
		"exit 0\n"
	caseScript := "#!/bin/sh\necho case-ran\nprintf done > '" + caseMarker + "'\n"
	run := runDefaultPostCreateProject(t,
		map[string]string{
			"LIGHTSTAR_ANALYZE":         "1",
			"LIGHTSTAR_HARNESS_INSTALL": "0",
			"LIGHTSTAR_BOOTSTRAP_LOG":   bootLog,
			"LIGHTSTAR_AI_LOG":          aiLog,
		},
		map[string]string{"codex": shim},
		map[string]string{"30-case.sh": caseScript},
	)
	if run.Err != nil {
		t.Fatalf("runner: %v\n%s", run.Err, run.Output)
	}
	report := filepath.Join(run.Repo, ".star", "ai-report.md")
	content, err := os.ReadFile(report)
	if err != nil {
		t.Fatalf("report not written: %v\n%s", err, run.Output)
	}
	if !strings.Contains(string(content), "AGREE") {
		t.Fatalf("report content = %q", content)
	}
	args, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatalf("codex args not recorded: %v", err)
	}
	for _, want := range []string{
		"--dangerously-bypass-approvals-and-sandbox",
		"--skip-git-repo-check", "-o " + report, "-C " + run.Repo,
	} {
		if !strings.Contains(string(args), want) {
			t.Fatalf("codex args missing %q: %s", want, args)
		}
	}
	prompt, err := os.ReadFile(promptFile)
	if err != nil {
		t.Fatalf("codex prompt not recorded: %v", err)
	}
	for _, want := range []string{
		"case_exit_code: 0", "job: test-auto",
		"失败原因分析", "分析失败原因",
		"失败用例清单", "逐 case 原因",
		"report_path: " + report, "bootstrap_log: " + bootLog,
	} {
		if !strings.Contains(string(prompt), want) {
			t.Fatalf("codex prompt missing %q: %s", want, prompt)
		}
	}
	caseIdx := strings.Index(run.Output, "case-ran")
	aiIdx := strings.Index(run.Output, "ai: verifying the test conclusion")
	if caseIdx < 0 || aiIdx < 0 || caseIdx > aiIdx {
		t.Fatalf("analysis did not run after the case stage:\n%s", run.Output)
	}
}

func TestDefaultPostCreateAnalysisFailureOnlyWarns(t *testing.T) {
	work := t.TempDir()
	bootLog := filepath.Join(work, "bootstrap.log")
	run := runDefaultPostCreateProject(t, map[string]string{
		"LIGHTSTAR_ANALYZE":         "1",
		"LIGHTSTAR_HARNESS_INSTALL": "0",
		"LIGHTSTAR_BOOTSTRAP_LOG":   bootLog,
		"LIGHTSTAR_AI_LOG":          filepath.Join(work, "ai.log"),
	}, map[string]string{
		"codex": "#!/bin/sh\ncat >/dev/null\nexit 1\n",
	}, nil)
	if run.Err != nil {
		t.Fatalf("analysis failure changed the runner exit: %v\n%s", run.Err, run.Output)
	}
	for _, want := range []string{
		"case-ran", "test-auto_RESULT rc=0",
		"warn: ai: codex analysis failed rc=1",
	} {
		if !strings.Contains(run.Output, want) {
			t.Fatalf("output missing %q:\n%s", want, run.Output)
		}
	}
	if _, err := os.Stat(filepath.Join(run.Repo, ".star", "ai-report.md")); !os.IsNotExist(err) {
		t.Fatalf("report exists after failed analysis: %v", err)
	}
}

func TestDefaultPostCreateAnalysisCanBeDisabled(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "codex-called")
	shim := "#!/bin/sh\nprintf called > '" + marker + "'\ncat >/dev/null\nexit 0\n"
	run := runDefaultPostCreateProject(t, map[string]string{
		"LIGHTSTAR_ANALYZE":         "0",
		"LIGHTSTAR_HARNESS_INSTALL": "0",
	}, map[string]string{"codex": shim}, nil)
	if run.Err != nil {
		t.Fatalf("runner: %v\n%s", run.Err, run.Output)
	}
	if !strings.Contains(run.Output, "ai: analysis skipped") {
		t.Fatalf("skip message missing:\n%s", run.Output)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("codex was called while analysis was disabled: %v", err)
	}
}

func TestDefaultPostCreateAnalysisWaitsForTests(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "codex-called")
	shim := "#!/bin/sh\nprintf called > '" + marker + "'\ncat >/dev/null\nexit 0\n"
	run := runDefaultPostCreateProject(t, map[string]string{
		"LIGHTSTAR_ANALYZE":         "1",
		"LIGHTSTAR_HARNESS_INSTALL": "0",
	}, map[string]string{
		"codex": shim,
		"sudo":  "#!/bin/sh\nexit 127\n",
	}, map[string]string{
		"10-prepare.sh": "#!/bin/sh\necho prepare-failed\nexit 2\n",
	})
	if run.Err == nil {
		t.Fatalf("prepare failure returned success:\n%s", run.Output)
	}
	if strings.Contains(run.Output, "ai: verifying the test conclusion") {
		t.Fatalf("analysis ran when the case stage never started:\n%s", run.Output)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("codex was called before the tests ran: %v", err)
	}
}

func TestCodexDeepSeekConfig(t *testing.T) {
	config := codexDeepSeekConfig("sk-deepseek-test", schema.DefaultDeepSeekBaseURL, schema.DefaultDeepSeekModel, schema.DefaultReasoningEffort)
	for _, want := range []string{
		`model = "deepseek-flash"`,
		`model_provider = "deepseek"`,
		`model_catalog_json = "~/.codex/models.json"`,
		`[model_providers.deepseek]`,
		`base_url = "https://api.deepseek.com/"`,
		`wire_api = "responses"`,
		`experimental_bearer_token = "sk-deepseek-test"`,
		codexConfigMarker,
	} {
		if !strings.Contains(config, want) {
			t.Fatalf("config missing %q:\n%s", want, config)
		}
	}
	// Forcing API login would log out the synchronized Codex ChatGPT auth.json.
	if strings.Contains(config, "forced_login_method") {
		t.Fatalf("config must not force api login:\n%s", config)
	}
	for _, slug := range []string{"deepseek-flash", "deepseek-v4-pro"} {
		if !strings.Contains(codexDeepSeekModels, `"`+slug+`"`) {
			t.Fatalf("embedded model catalog missing %q", slug)
		}
	}
	custom := codexDeepSeekConfig("sk-deepseek-test", "https://ds.example/v1", "deepseek-v4-pro", "max")
	for _, want := range []string{
		`base_url = "https://ds.example/v1"`,
		`model = "deepseek-v4-pro"`,
		`model_reasoning_effort = "max"`,
	} {
		if !strings.Contains(custom, want) {
			t.Fatalf("custom DeepSeek setting %q was not used:\n%s", want, custom)
		}
	}
}

func TestCodexLBConfig(t *testing.T) {
	config := codexLBConfig("sk-clb-test", schema.DefaultCodexLBBaseURL, schema.DefaultCodexLBModel, schema.DefaultReasoningEffort)
	for _, want := range []string{
		`model = "gpt-6.3-astra"`,
		`model_reasoning_effort = "high"`,
		`model_provider = "codex-lb"`,
		`[model_providers.codex-lb]`,
		`name = "openai"`,
		`base_url = "http://codex.easystack.cn:2455/backend-api/codex"`,
		`wire_api = "responses"`,
		`supports_websockets = true`,
		`supports_standalone_web_search = true`,
		`requires_openai_auth = false`,
		`experimental_bearer_token = "sk-clb-test"`,
		codexConfigMarker,
	} {
		if !strings.Contains(config, want) {
			t.Fatalf("config missing %q:\n%s", want, config)
		}
	}
	custom := codexLBConfig("sk-clb-test", "http://clb.example/backend-api/codex", "gpt-6.2-sol", "xhigh")
	for _, want := range []string{
		`base_url = "http://clb.example/backend-api/codex"`,
		`model = "gpt-6.2-sol"`,
		`model_reasoning_effort = "xhigh"`,
	} {
		if !strings.Contains(custom, want) {
			t.Fatalf("custom codex-lb setting %q was not used:\n%s", want, custom)
		}
	}
}

func TestCodexAuthFiles(t *testing.T) {
	repoPath := "/home/dev/repo"
	codexAuth := `{"auth_mode":"chatgpt","tokens":{"access_token":"sk-codex-test"}}`
	cases := []struct {
		name       string
		cfg        Config
		wantAuth   string
		wantConfig string
		wantModels string
	}{
		{
			name: "codex api key",
			cfg: Config{
				ActiveAuth:           schema.AuthProviderCodex,
				CodexAPIKey:          "sk-codex-api",
				CodexAuthMode:        schema.CodexAuthModeAPIKey,
				CodexBaseURL:         "https://api.example/v1",
				CodexModel:           "gpt-6.2-sol",
				CodexReasoningEffort: "xhigh",
				RepoPath:             repoPath,
				CodexAuth:            "inactive raw auth must be ignored",
				DeepSeekKey:          "sk-deepseek-inactive",
				CodexLBToken:         "sk-clb-inactive",
			},
			wantAuth:   codexAPIKeyAuthJSON("sk-codex-api"),
			wantConfig: codexAPIKeyConfig("https://api.example/v1", "gpt-6.2-sol", "xhigh"),
		},
		{
			name: "codex auth json",
			cfg: Config{
				ActiveAuth:           schema.AuthProviderCodex,
				CodexAuth:            codexAuth,
				CodexAuthMode:        schema.CodexAuthModeAuthJSON,
				CodexModel:           "gpt-6.1-sol",
				CodexReasoningEffort: "low",
				RepoPath:             repoPath,
				CodexAPIKey:          "sk-codex-api-inactive",
				DeepSeekKey:          "sk-deepseek-inactive",
				CodexLBToken:         "sk-clb-inactive",
			},
			wantAuth:   codexAuth,
			wantConfig: codexAuthJSONConfig("gpt-6.1-sol", "low"),
		},
		{
			name: "deepseek",
			cfg: Config{
				ActiveAuth:              schema.AuthProviderDeepSeek,
				DeepSeekKey:             "sk-deepseek-test",
				DeepSeekBaseURL:         "https://ds.example/v1",
				DeepSeekModel:           "deepseek-v4-pro",
				DeepSeekReasoningEffort: "max",
				RepoPath:                repoPath,
				CodexAPIKey:             "sk-codex-api-inactive",
				CodexAuth:               "inactive raw auth must be ignored",
				CodexLBToken:            "sk-clb-inactive",
			},
			wantConfig: codexDeepSeekConfig("sk-deepseek-test", "https://ds.example/v1", "deepseek-v4-pro", "max"),
			wantModels: codexDeepSeekModels,
		},
		{
			name: "codex lb defaults",
			cfg: Config{
				ActiveAuth:   schema.AuthProviderCodexLB,
				CodexLBToken: "sk-clb-test",
				RepoPath:     repoPath,
				CodexAPIKey:  "sk-codex-api-inactive",
				CodexAuth:    "inactive raw auth must be ignored",
				DeepSeekKey:  "sk-deepseek-inactive",
			},
			wantConfig: codexLBConfig("sk-clb-test",
				schema.DefaultCodexLBBaseURL, schema.DefaultCodexLBModel, schema.DefaultReasoningEffort),
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			files, err := CodexAuthFiles(tc.cfg)
			if err != nil {
				t.Fatal(err)
			}
			want := map[string]string{}
			if tc.wantAuth != "" {
				want["auth.json"] = tc.wantAuth
			}
			if tc.wantConfig != "" {
				want["config.toml"] = tc.wantConfig
			}
			if tc.wantModels != "" {
				want["models.json"] = tc.wantModels
			}
			if len(files) != len(want) {
				t.Fatalf("CodexAuthFiles returned %d files, want %d", len(files), len(want))
			}
			for name, content := range want {
				got, ok := files[name]
				if !ok {
					t.Fatalf("CodexAuthFiles missing %s", name)
				}
				if got != content {
					t.Fatalf("%s content mismatch:\ngot:\n%s\nwant:\n%s", name, got, content)
				}
			}
			if config := files["config.toml"]; config != "" {
				if !strings.Contains(config, codexConfigMarker) {
					t.Fatalf("config.toml missing the managed marker:\n%s", config)
				}
				for _, unwanted := range []string{"[projects.", "trust_level", repoPath} {
					if strings.Contains(config, unwanted) {
						t.Fatalf("config.toml carries the project trust entry %q:\n%s", unwanted, config)
					}
				}
			}
		})
	}
	// A provider without a stored credential cannot render a bundle.
	if _, err := CodexAuthFiles(Config{ActiveAuth: schema.AuthProviderDeepSeek}); err == nil {
		t.Fatal("CodexAuthFiles accepted a provider without a credential")
	}
}

func TestCodexManagedCleanup(t *testing.T) {
	cases := []struct {
		name        string
		config      string
		matchLegacy bool
		keepConfig  bool
		keepModels  bool
	}{
		{
			name:   "marked config",
			config: codexConfigMarker + "\nmodel_provider = \"deepseek\"\n",
		},
		{
			name: "legacy DeepSeek config when switching",
			config: "model = \"deepseek-flash\"\nmodel_provider = \"deepseek\"\n" +
				"base_url = \"https://api.deepseek.com/\"\n",
			matchLegacy: true,
		},
		{
			name: "legacy codex-lb config when switching",
			config: "model = \"gpt-6.3-astra\"\n[model_providers.codex-lb]\n" +
				"base_url = \"http://codex.easystack.cn:2455/backend-api/codex\"\n",
			matchLegacy: true,
		},
		{
			name: "legacy config left when no method is selected",
			config: "model = \"deepseek-flash\"\nmodel_provider = \"deepseek\"\n" +
				"base_url = \"https://api.deepseek.com/\"\n",
			keepConfig: true,
			keepModels: true,
		},
		{
			name:        "user-managed config when switching",
			config:      "model = \"o3\"\n# user settings\n",
			matchLegacy: true,
			keepConfig:  true,
			keepModels:  true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			config := filepath.Join(dir, "config.toml")
			models := filepath.Join(dir, "models.json")
			if err := os.WriteFile(config, []byte(tc.config), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(models, []byte("{}"), 0600); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("sh", "-c", "set -eu\n"+codexManagedCleanupCommand(config, models, tc.matchLegacy))
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("cleanup command failed: %v\n%s", err, out)
			}
			_, configErr := os.Stat(config)
			if (configErr == nil) != tc.keepConfig {
				t.Fatalf("config kept = %v, want %v (err=%v)", configErr == nil, tc.keepConfig, configErr)
			}
			_, modelsErr := os.Stat(models)
			if (modelsErr == nil) != tc.keepModels {
				t.Fatalf("models kept = %v, want %v (err=%v)", modelsErr == nil, tc.keepModels, modelsErr)
			}
		})
	}
}

func TestUserDataCodexAuthCleansManagedBackend(t *testing.T) {
	data, err := UserData(Config{
		User: "dev", RepoURL: "https://example.com/repo.git",
		CodexAuth: `{"auth_mode":"chatgpt","tokens":{}}`,
	})
	if err != nil {
		t.Fatal(err)
	}
	flat := flatten(t, data)
	if strings.Contains(flat, "codex_models.json") ||
		strings.Contains(flat, "[model_providers.deepseek]") {
		t.Fatalf("auth.json mode staged a model backend:\n%s", flat)
	}
	for _, want := range []string{
		"/var/lib/lightstar-bootstrap/codex_auth.json",
		"/var/lib/lightstar-bootstrap/codex_config.toml",
		"/home/dev/.codex/auth.json",
		"/home/dev/.codex/config.toml",
		"/home/dev/.codex/.lightstar-auth.managed",
		"rm -f '/home/dev/.codex/config.toml' '/home/dev/.codex/models.json'",
		codexConfigMarker,
	} {
		if !strings.Contains(flat, want) {
			t.Fatalf("auth.json user-data missing %q:\n%s", want, flat)
		}
	}
}

func TestUserDataCodexAPIKeyAuth(t *testing.T) {
	data, err := UserData(Config{
		User: "dev", RepoURL: "https://example.com/repo.git",
		ActiveAuth:           schema.AuthProviderCodex,
		CodexAPIKey:          "sk-codex-api",
		CodexAuthMode:        schema.CodexAuthModeAPIKey,
		CodexBaseURL:         "https://api.example/v1",
		CodexModel:           "gpt-6.2-sol",
		CodexReasoningEffort: "xhigh",
	})
	if err != nil {
		t.Fatal(err)
	}
	flat := flatten(t, data)
	for _, want := range []string{
		"/var/lib/lightstar-bootstrap/codex_auth.json",
		"/var/lib/lightstar-bootstrap/codex_config.toml",
		"/home/dev/.codex/auth.json",
		"/home/dev/.codex/config.toml",
		"/home/dev/.codex/.lightstar-auth.managed",
		`"auth_mode":"apikey"`,
		`"OPENAI_API_KEY":"sk-codex-api"`,
		`model = "gpt-6.2-sol"`,
		`model_reasoning_effort = "xhigh"`,
		`model_provider = "codex-api"`,
		`[model_providers.codex-api]`,
		`base_url = "https://api.example/v1"`,
		`requires_openai_auth = true`,
		codexConfigMarker,
	} {
		if !strings.Contains(flat, want) {
			t.Fatalf("Codex API-key user-data missing %q:\n%s", want, flat)
		}
	}
	if strings.Contains(flat, "codex_models.json") ||
		strings.Contains(flat, "deepseek-flash") ||
		strings.Contains(flat, "experimental_bearer_token") {
		t.Fatalf("Codex API-key user-data leaked another provider:\n%s", flat)
	}
}

func TestUserDataCodexAuthJSONSettings(t *testing.T) {
	data, err := UserData(Config{
		User: "dev", RepoURL: "https://example.com/repo.git",
		ActiveAuth:           schema.AuthProviderCodex,
		CodexAuth:            `{"auth_mode":"chatgpt","tokens":{}}`,
		CodexAuthMode:        schema.CodexAuthModeAuthJSON,
		CodexModel:           "gpt-6.1-sol",
		CodexReasoningEffort: "low",
	})
	if err != nil {
		t.Fatal(err)
	}
	flat := flatten(t, data)
	for _, want := range []string{
		"/var/lib/lightstar-bootstrap/codex_auth.json",
		"/var/lib/lightstar-bootstrap/codex_config.toml",
		`model = "gpt-6.1-sol"`,
		`model_reasoning_effort = "low"`,
		codexConfigMarker,
	} {
		if !strings.Contains(flat, want) {
			t.Fatalf("Codex auth.json user-data missing %q:\n%s", want, flat)
		}
	}
	if strings.Contains(flat, `model_provider = "codex-api"`) ||
		strings.Contains(flat, "experimental_bearer_token") {
		t.Fatalf("auth.json mode added an API-key provider:\n%s", flat)
	}
}

func TestUserDataCodexLBBackendTakesPrecedence(t *testing.T) {
	data, err := UserData(Config{
		User: "dev", RepoURL: "https://example.com/repo.git",
		CodexAuth:    `{"OPENAI_API_KEY":"sk-codex"}`,
		DeepSeekKey:  "sk-deepseek-test",
		CodexLBToken: "sk-clb-test",
	})
	if err != nil {
		t.Fatal(err)
	}
	flat := flatten(t, data)
	for _, want := range []string{
		"/home/dev/.codex/config.toml",
		`model = "gpt-6.3-astra"`,
		`model_provider = "codex-lb"`,
		`[model_providers.codex-lb]`,
		`experimental_bearer_token = "sk-clb-test"`,
	} {
		if !strings.Contains(flat, want) {
			t.Fatalf("user-data missing %q:\n%s", want, flat)
		}
	}
	if strings.Contains(flat, "codex_models.json") ||
		strings.Contains(flat, "codex_auth.json") ||
		strings.Contains(flat, "deepseek-flash") {
		t.Fatalf("codex-lb did not take precedence over the other providers:\n%s", flat)
	}
	var config struct {
		Commands [][]string `yaml:"runcmd"`
	}
	if err := yaml.Unmarshal([]byte(data), &config); err != nil {
		t.Fatal(err)
	}
	script := config.Commands[0][2]
	for _, secret := range []string{"sk-codex", "sk-deepseek-test", "sk-clb-test"} {
		if strings.Contains(script, secret) {
			t.Fatalf("bootstrap script embeds secret %q:\n%s", secret, script)
		}
	}
}

func TestRerunCommandStagesCodexLB(t *testing.T) {
	command, err := RerunCommand(Config{
		User: "dev", RepoURL: "https://example.com/repo.git", RepoPath: "/home/dev/repo",
		PostCreate:      "echo done",
		DeepSeekKey:     "sk-deepseek-test",
		DeepSeekBaseURL: "https://ds.example/v1",
		CodexLBToken:    "sk-clb-test",
		CodexLBBaseURL:  "http://clb.example/backend-api/codex",
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"cat > '/var/lib/lightstar-bootstrap/codex_config.toml' <<'LIGHTSTAR_CODEX_CONFIG'",
		`model = "gpt-6.3-astra"`,
		`[model_providers.codex-lb]`,
		`experimental_bearer_token = "sk-clb-test"`,
		`base_url = "http://clb.example/backend-api/codex"`,
	} {
		if !strings.Contains(command, want) {
			t.Fatalf("rerun command missing %q:\n%s", want, command)
		}
	}
	if strings.Contains(command, "codex_models.json") || strings.Contains(command, "deepseek-flash") {
		t.Fatalf("codex-lb rerun staged DeepSeek models:\n%s", command)
	}
}

func TestUserDataCustomBackendBaseURLs(t *testing.T) {
	cases := []struct {
		name string
		cfg  Config
		want string
		old  string
	}{
		{
			name: "DeepSeek",
			cfg: Config{
				User: "dev", RepoURL: "https://example.com/repo.git",
				DeepSeekKey: "sk-deepseek-test", DeepSeekBaseURL: "https://ds.example/v1",
			},
			want: `base_url = "https://ds.example/v1"`,
			old:  `base_url = "https://api.deepseek.com/"`,
		},
		{
			name: "codex-lb",
			cfg: Config{
				User: "dev", RepoURL: "https://example.com/repo.git",
				CodexLBToken: "sk-clb-test", CodexLBBaseURL: "http://clb.example/backend-api/codex",
			},
			want: `base_url = "http://clb.example/backend-api/codex"`,
			old:  `base_url = "http://codex.easystack.cn:2455/backend-api/codex"`,
		},
		{
			name: "Codex API key",
			cfg: Config{
				User: "dev", RepoURL: "https://example.com/repo.git",
				ActiveAuth:  schema.AuthProviderCodex,
				CodexAPIKey: "sk-codex-test", CodexAuthMode: schema.CodexAuthModeAPIKey,
				CodexBaseURL: "https://api.example/v1",
			},
			want: `base_url = "https://api.example/v1"`,
			old:  `base_url = "https://api.openai.com/v1"`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data, err := UserData(tc.cfg)
			if err != nil {
				t.Fatal(err)
			}
			var doc struct {
				WriteFiles []struct {
					Path    string `yaml:"path"`
					Content string `yaml:"content"`
				} `yaml:"write_files"`
			}
			if err := yaml.Unmarshal([]byte(data), &doc); err != nil {
				t.Fatal(err)
			}
			content := ""
			for _, file := range doc.WriteFiles {
				if file.Path == "/var/lib/lightstar-bootstrap/codex_config.toml" {
					content = file.Content
				}
			}
			if content == "" {
				t.Fatalf("codex config was not staged:\n%s", data)
			}
			if !strings.Contains(content, tc.want) {
				t.Fatalf("staged config missing custom URL %q:\n%s", tc.want, content)
			}
			if strings.Contains(content, tc.old) {
				t.Fatalf("staged config still contains default URL %q:\n%s", tc.old, content)
			}
		})
	}
}
