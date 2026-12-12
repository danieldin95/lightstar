// Package bootstrap preflights a git project on the server and renders the
// guest-side script that clones it on first boot and when the bootstrap is
// rerun from the diagnostics dialog.
package bootstrap

import (
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"gopkg.in/yaml.v2"
)

// Config describes one project bootstrap run.
type Config struct {
	User       string
	RepoURL    string
	Ref        string
	RepoPath   string
	PostCreate string
	DeployKey  string // PEM private key; empty for public repositories
	KnownHosts string // captured by Preflight; empty means accept-new
	// Rerun marks a bootstrap that runs again inside an existing guest: the
	// one-time guest setup is skipped and an existing checkout is reused.
	Rerun bool
	// LogPath overrides the guest-side copy of the transcript; the zero value
	// keeps the default below. Tests use this to stay off /var/log.
	LogPath string
}

// Bootstrap transcript. Every stage is echoed to the guest serial console, so
// the host-side console log (see compute.ChardevLogXML) has both the output and
// the current stage. A copy is kept inside the guest for SSH users.
const (
	DefaultLogPath = "/var/log/star-bootstrap.log"
	// ConsoleMarker prefixes every line the API parses out of the console.
	ConsoleMarker = "== star-bootstrap"
	// StagingDir holds the deploy key and known_hosts until the runcmd stage
	// installs them for the login user. cloud-init writes regular files before
	// it creates the login user on stock cloud images, so an `owner:` pointing
	// at that user fails and the file is dropped.
	StagingDir = "/var/lib/lightstar-bootstrap"
)

// runGit is injectable so preflight tests do not touch the network.
var runGit = func(dir string, env []string, args ...string) ([]byte, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	return cmd.CombinedOutput()
}

func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}

// Preflight verifies the project URL and credentials on the LightStar host
// before a guest is created, so a bad deploy key or unreachable host fails
// fast. It returns the known_hosts entry captured during the run.
func Preflight(repoURL, ref, privateKeyPEM string) (string, error) {
	repoURL = strings.TrimSpace(repoURL)
	if repoURL == "" {
		return "", fmt.Errorf("project url is required")
	}
	work, err := os.MkdirTemp("", "lightstar-git-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(work)
	knownPath := filepath.Join(work, "known_hosts")
	env := []string{"GIT_TERMINAL_PROMPT=0"}
	if privateKeyPEM != "" {
		keyPath := filepath.Join(work, "deploy_key")
		if err := os.WriteFile(keyPath, []byte(privateKeyPEM), 0600); err != nil {
			return "", err
		}
		env = append(env, "GIT_SSH_COMMAND=ssh -i "+keyPath+
			" -o IdentitiesOnly=yes -o StrictHostKeyChecking=accept-new -o UserKnownHostsFile="+knownPath)
	}
	args := []string{"ls-remote", "--heads", repoURL}
	if ref = strings.TrimSpace(ref); ref != "" {
		args = append(args, ref)
	}
	out, err := runGit(work, env, args...)
	if err != nil {
		return "", fmt.Errorf("git ls-remote %s: %v: %s", repoURL, err, strings.TrimSpace(string(out)))
	}
	known := ""
	if data, err := os.ReadFile(knownPath); err == nil {
		known = string(data)
	}
	return known, nil
}

// UserData renders the cloud-config fragment (write_files + runcmd) that
// bootstraps the project on first boot: the staged credentials are installed,
// the repository is cloned as the login user and postCreate is optional.
func UserData(cfg Config) (string, error) {
	script, writeFiles, err := renderScript(cfg)
	if err != nil {
		return "", err
	}
	userData := map[interface{}]interface{}{
		"packages": []interface{}{"git"},
		"runcmd": []interface{}{
			[]interface{}{"bash", "-euc", script},
		},
	}
	if len(writeFiles) > 0 {
		userData["write_files"] = writeFiles
	}
	out, err := yaml.Marshal(userData)
	if err != nil {
		return "", err
	}
	return string(out), nil
}

// RerunCommand renders the guest-agent command that bootstraps an existing
// guest again. cloud-init is not there to stage the credentials, so the command
// writes them under StagingDir itself; the setup script is the same one that
// runs on first boot, so a rerun republishes the console markers and the
// transcript that the diagnostics verdict and the bootstrap log parse. The
// deploy key travels over the guest-agent channel, the same credential
// cloud-init delivered on first boot, and the script deletes it on exit.
func RerunCommand(cfg Config) (string, error) {
	cfg.Rerun = true
	script, _, err := renderScript(cfg)
	if err != nil {
		return "", err
	}
	var out strings.Builder
	out.WriteString("install -d " + shellQuote(StagingDir) + " 2>/dev/null; ")
	if cfg.DeployKey != "" {
		out.WriteString(stageFile(path.Join(StagingDir, "deploy_key"), "LIGHTSTAR_DEPLOY_KEY", cfg.DeployKey))
	}
	if cfg.KnownHosts != "" {
		out.WriteString(stageFile(path.Join(StagingDir, "known_hosts"), "LIGHTSTAR_KNOWN_HOSTS", cfg.KnownHosts))
	}
	scriptPath := path.Join(StagingDir, "bootstrap.sh")
	out.WriteString(stageFile(scriptPath, "LIGHTSTAR_BOOTSTRAP", script))
	out.WriteString("chmod 0755 " + shellQuote(scriptPath) + " && /bin/bash " + shellQuote(scriptPath))
	return out.String(), nil
}

// stageFile renders a heredoc write that argument quoting cannot break: the
// delimiter is quoted so the content is copied verbatim.
func stageFile(target, delimiter, content string) string {
	return "{ cat > " + shellQuote(target) + " <<'" + delimiter + "'\n" +
		strings.TrimRight(content, "\n") + "\n" + delimiter + "\n} && chmod 0600 " + shellQuote(target) + "; "
}

// renderScript renders the shell script one bootstrap runs and the cloud-init
// write_files that stage its credentials before the first run.
func renderScript(cfg Config) (string, []interface{}, error) {
	repoURL := strings.TrimSpace(cfg.RepoURL)
	if repoURL == "" {
		return "", nil, fmt.Errorf("project url is required")
	}
	user := strings.TrimSpace(cfg.User)
	if user == "" {
		user = "ubuntu"
	}
	home := "/home/" + user
	sshDir := path.Join(home, ".ssh")
	repoPath := strings.TrimSpace(cfg.RepoPath)
	if repoPath == "" {
		repoPath = path.Join(home, "repo")
	}
	for _, value := range []string{sshDir, repoPath} {
		if !strings.HasPrefix(value, "/") {
			return "", nil, fmt.Errorf("bootstrap paths must be absolute")
		}
	}
	keyPath := path.Join(sshDir, "lightstar_deploy_key")
	knownPath := path.Join(sshDir, "known_hosts")
	keyStage := path.Join(StagingDir, "deploy_key")
	knownStage := path.Join(StagingDir, "known_hosts")

	writeFiles := make([]interface{}, 0, 2)
	logPath := strings.TrimSpace(cfg.LogPath)
	if logPath == "" {
		logPath = DefaultLogPath
	}
	for _, value := range []string{sshDir, repoPath, logPath} {
		if !strings.HasPrefix(value, "/") {
			return "", nil, fmt.Errorf("bootstrap paths must be absolute")
		}
	}
	script := []string{
		"set -eu",
		// Mirror the transcript to the serial console so the host-side console
		// log has it, and keep a copy inside the guest for SSH users. Guests
		// without a serial console keep writing to the file only.
		`if [ -w /dev/ttyS0 ]; then console=/dev/ttyS0
elif [ -w /dev/console ]; then console=/dev/console
else console=; fi`,
		// tee also copies to its own stdout, which cloud-init already mirrors to
		// the console; discard that copy so every line is logged once.
		"if [ -n \"$console\" ]; then exec > >(tee -a " + shellQuote(logPath) + ` "$console" >/dev/null) 2>&1
else exec >> ` + shellQuote(logPath) + ` 2>&1; fi`,
		`echo "` + ConsoleMarker + ` start $(date -u +%Y-%m-%dT%H:%M:%SZ)"`,
		`mark() { echo "` + ConsoleMarker + ` stage=$1 state=$2 rc=${3:-0} at=$(date -u +%Y-%m-%dT%H:%M:%SZ)"; }`,
		`mark_end() { echo "` + ConsoleMarker + ` end $(date -u +%Y-%m-%dT%H:%M:%SZ)"; }`,
	}
	if cfg.Rerun {
		script = append(script, `echo "bootstrap: re-running the project setup"`)
	}
	script = append(script,
		fmt.Sprintf("install -d -m 0700 -o %s -g %s %s", user, user, shellQuote(sshDir)),
		fmt.Sprintf("install -d -o %s -g %s %s", user, user, shellQuote(path.Dir(repoPath))),
	)
	if !cfg.Rerun {
		// A rerun talks to the guest through the qemu guest agent already, so
		// installing it is a first-boot step only.
		script = append(script,
			`if command -v apt-get >/dev/null 2>&1; then export DEBIAN_FRONTEND=noninteractive; apt-get update -qq && apt-get install -y qemu-guest-agent && systemctl enable --now qemu-guest-agent; elif command -v dnf >/dev/null 2>&1; then dnf install -y qemu-guest-agent && systemctl enable --now qemu-guest-agent; fi || true`)
	}
	// The exit trap closes the transcript even when a stage fails early, and
	// removes the temporary deploy key and the staged credentials.
	cleanup := "mark_end"
	if cfg.DeployKey != "" {
		cleanup = "rm -f " + shellQuote(keyPath) + " " + shellQuote(keyStage) +
			" " + shellQuote(knownStage) + "; mark_end"
	}
	script = append(script, "trap "+shellQuote(cleanup)+" EXIT")
	gitEnv := ""
	if cfg.DeployKey != "" {
		// Stage as root; the runcmd stage installs the files for the user once
		// cloud-init has created the account.
		writeFiles = append(writeFiles, map[string]interface{}{
			"path":        keyStage,
			"permissions": "0600",
			"content":     cfg.DeployKey,
		})
		hostCheck := "accept-new"
		if cfg.KnownHosts != "" {
			hostCheck = "yes"
			writeFiles = append(writeFiles, map[string]interface{}{
				"path":        knownStage,
				"permissions": "0600",
				"content":     cfg.KnownHosts,
			})
		}
		gitEnv = "GIT_SSH_COMMAND=" + shellQuote("ssh -i "+keyPath+
			" -o IdentitiesOnly=yes -o StrictHostKeyChecking="+hostCheck+
			" -o UserKnownHostsFile="+knownPath)
	}
	if cfg.DeployKey != "" {
		script = append(script,
			fmt.Sprintf("install -m 0600 -o %s -g %s %s %s", user, user, shellQuote(keyStage), shellQuote(keyPath)))
	}
	if cfg.KnownHosts != "" {
		script = append(script,
			fmt.Sprintf("install -m 0600 -o %s -g %s %s %s", user, user, shellQuote(knownStage), shellQuote(knownPath)))
	}
	clone := "git clone --depth 1"
	if ref := strings.TrimSpace(cfg.Ref); ref != "" {
		clone += " --branch " + shellQuote(ref)
	}
	clone += " " + shellQuote(repoURL) + " " + shellQuote(repoPath)
	if gitEnv != "" {
		clone = gitEnv + " " + clone
	}
	script = append(script, "mark clone running")
	if cfg.Rerun {
		// Reuse a checkout that is already complete: a failed post-create must
		// not need the remote again, and re-cloning would discard local work.
		script = append(script, "if [ -d "+shellQuote(path.Join(repoPath, ".git"))+" ]; then",
			`echo "bootstrap: reusing the existing project checkout"`,
			"mark clone done", "else")
	}
	script = append(script,
		"su - "+user+" -c "+shellQuote(clone)+" || { rc=$?; mark clone failed $rc; exit $rc; }")
	if cfg.Rerun {
		script = append(script, "fi")
	}
	postCreate := strings.ReplaceAll(cfg.PostCreate, "\r\n", "\n")
	postCreate = strings.TrimSpace(strings.ReplaceAll(postCreate, "\r", "\n"))
	useProjectAutomation := postCreate == ""
	if useProjectAutomation {
		script = append(script, "if [ -d "+shellQuote(path.Join(repoPath, ".star/auto"))+" ]; then")
		postCreate = DefaultPostCreate
	}
	commands := "set -e\ncd " + shellQuote(repoPath) + "\n" + postCreate
	// Keep the setup script and the environment it ran with in the guest so
	// SSH users can inspect them.
	script = append(script,
		"install -d "+shellQuote(StagingDir)+" 2>/dev/null || true",
		// The post-create-only retry wrapper is obsolete now that a rerun runs
		// the whole bootstrap; drop it from guests bootstrapped by older builds.
		"rm -f "+shellQuote(path.Join(StagingDir, "retry.sh"))+" 2>/dev/null || true",
		"{ cat > "+shellQuote(path.Join(StagingDir, "post-create.sh"))+" 2>/dev/null <<'LIGHTSTAR_POST_CREATE'\n"+postCreate+"\nLIGHTSTAR_POST_CREATE\n} || true",
		"printf 'BOOT_USER=%s\\n' "+shellQuote(user)+" > "+shellQuote(path.Join(StagingDir, "env"))+" 2>/dev/null || true",
		"printf 'BOOT_REPO=%s\\n' "+shellQuote(repoPath)+" >> "+shellQuote(path.Join(StagingDir, "env"))+" 2>/dev/null || true",
		"printf 'BOOT_LOG=%s\\n' "+shellQuote(logPath)+" >> "+shellQuote(path.Join(StagingDir, "env"))+" 2>/dev/null || true",
		"chmod 0644 "+shellQuote(path.Join(StagingDir, "post-create.sh"))+" 2>/dev/null || true")
	script = append(script,
		"mark post-create running",
		"su - "+user+" -c "+shellQuote(commands)+" || { rc=$?; mark post-create failed $rc; exit $rc; }",
		"mark post-create done")
	if useProjectAutomation {
		script = append(script, "else", "mark clone done", "fi")
	}
	return strings.Join(script, "\n"), writeFiles, nil
}

// Status is the last bootstrap stage seen in the console transcript. State is
// "running" while a stage executes, "done" once the whole bootstrap finished
// and "failed" when a stage exited non-zero.
type Status struct {
	Stage    string `json:"stage,omitempty"`
	State    string `json:"state"`
	ExitCode int    `json:"exitCode"`
	At       string `json:"at,omitempty"`
}

// ParseConsole extracts the bootstrap transcript and its current stage from the
// host-side serial console log. The console also carries kernel and cloud-init
// output, so the transcript starts at the last "start" marker; a window that no
// longer holds that marker is reported as truncated.
func ParseConsole(text string) (Status, string, bool) {
	status := Status{State: "pending"}
	// apt and dpkg draw progress with carriage returns; drop them so the
	// transcript does not break lines in the middle of a word in the UI.
	lines := strings.Split(strings.ReplaceAll(text, "\r", ""), "\n")
	start, firstStage, end := -1, -1, -1
	for i, line := range lines {
		switch {
		case strings.Contains(line, ConsoleMarker+" start"):
			start = i
		case strings.Contains(line, ConsoleMarker+" end"):
			end = i
		case firstStage < 0 && strings.Contains(line, ConsoleMarker+" stage="):
			firstStage = i
		}
	}
	truncated := false
	if start < 0 {
		if firstStage < 0 {
			return status, "", false
		}
		start, truncated = firstStage, true
	}
	stop := len(lines)
	if end > start {
		// Everything after the end marker is cloud-init's own output.
		stop = end + 1
	}
	for i := start; i < stop; i++ {
		if strings.Contains(lines[i], ConsoleMarker+" stage=") {
			status = parseMarkers(lines[i])
		}
	}
	transcript := strings.TrimRight(strings.Join(lines[start:stop], "\n"), "\n")
	return status, transcript, truncated
}

// parseMarkers decodes one "stage=... state=... rc=... at=..." marker line.
func parseMarkers(line string) Status {
	status := Status{State: "unknown"}
	for _, field := range strings.Fields(line) {
		key, value, ok := strings.Cut(field, "=")
		if !ok {
			continue
		}
		switch key {
		case "stage":
			status.Stage = value
		case "state":
			status.State = value
		case "rc":
			if code, err := strconv.Atoi(value); err == nil {
				status.ExitCode = code
			}
		case "at":
			status.At = value
		}
	}
	return status
}
