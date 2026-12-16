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
	"regexp"
	"sort"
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
	// Auto is the optional separate automation repository. Its stage scripts
	// are executed against the project checkout, so the automation definition
	// can be versioned independently from the project code.
	Auto *AutoRepo
	// Rerun marks a bootstrap that runs again inside an existing guest: the
	// one-time guest setup is skipped and an existing checkout is reused.
	Rerun bool
	// LogPath overrides the guest-side copy of the transcript; the zero value
	// keeps the default below. Tests use this to stay off /var/log.
	LogPath string
}

// AutoRepo describes the separate automation repository cloned next to the
// project. Dir is the stage-script directory inside the repository; when empty
// the guest uses .star/auto when present and otherwise the repository root.
type AutoRepo struct {
	URL        string
	Ref        string
	Path       string
	Dir        string
	DeployKey  string // PEM private key; empty for public repositories
	KnownHosts string // captured by Preflight; empty means accept-new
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

// JoinKnownHosts combines captured known_hosts entries, dropping blank lines
// and duplicates so both repositories can share one strict host-check file.
func JoinKnownHosts(parts ...string) string {
	seen := make(map[string]bool)
	lines := make([]string, 0)
	for _, part := range parts {
		for _, line := range strings.Split(part, "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") || seen[line] {
				continue
			}
			seen[line] = true
			lines = append(lines, line)
		}
	}
	if len(lines) == 0 {
		return ""
	}
	return strings.Join(lines, "\n") + "\n"
}

// ValidAutoDir accepts a relative stage-script directory inside the automation
// repository. The empty value means the guest auto-detects .star/auto or root.
func ValidAutoDir(dir string) bool {
	if dir == "" {
		return true
	}
	if strings.HasPrefix(dir, "/") {
		return false
	}
	clean := path.Clean(dir)
	return clean != ".." && !strings.HasPrefix(clean, "../")
}

// PreflightResult is what a repository preflight confirms on the host.
type PreflightResult struct {
	KnownHosts string
	Branches   []string
}

// A Gerrit patch set is a remote ref, outside refs/heads and refs/tags.
var gerritPatchSet = regexp.MustCompile("^refs/changes/[0-9]{2}/[0-9]+/[0-9]+$")

// Preflight verifies the project URL and credentials on the LightStar host
// before a guest is created, so a bad deploy key or unreachable host fails
// fast. It returns the known_hosts entry captured during the run.
func Preflight(repoURL, ref, privateKeyPEM string) (string, error) {
	result, err := preflight(repoURL, ref, privateKeyPEM, false)
	return result.KnownHosts, err
}

// PreflightWithBranches also returns the repository's heads (branches), so a
// caller can turn the git ref field into a select after a successful test.
func PreflightWithBranches(repoURL, ref, privateKeyPEM string) (PreflightResult, error) {
	return preflight(repoURL, ref, privateKeyPEM, true)
}

func preflight(repoURL, ref, privateKeyPEM string, withBranches bool) (PreflightResult, error) {
	repoURL = strings.TrimSpace(repoURL)
	if repoURL == "" {
		return PreflightResult{}, fmt.Errorf("project url is required")
	}
	work, err := os.MkdirTemp("", "lightstar-git-*")
	if err != nil {
		return PreflightResult{}, err
	}
	defer os.RemoveAll(work)
	knownPath := filepath.Join(work, "known_hosts")
	env := []string{"GIT_TERMINAL_PROMPT=0"}
	if privateKeyPEM != "" {
		keyPath := filepath.Join(work, "deploy_key")
		if err := os.WriteFile(keyPath, []byte(privateKeyPEM), 0600); err != nil {
			return PreflightResult{}, err
		}
		env = append(env, "GIT_SSH_COMMAND=ssh -i "+keyPath+
			" -o IdentitiesOnly=yes -o StrictHostKeyChecking=accept-new -o UserKnownHostsFile="+knownPath)
	}
	ref = strings.TrimSpace(ref)
	patchSet := gerritPatchSet.MatchString(ref)
	args := []string{"ls-remote", "--heads", repoURL}
	if patchSet {
		args = []string{"ls-remote", "--refs", "--", repoURL, ref}
		if withBranches {
			args = append(args, "refs/heads/*")
		}
	} else if strings.HasPrefix(ref, "refs/changes/") {
		return PreflightResult{}, fmt.Errorf("invalid Gerrit patch set ref %q", ref)
	} else if ref != "" && !withBranches {
		args = append(args, ref)
	}
	out, err := runGit(work, env, args...)
	if err != nil {
		return PreflightResult{}, fmt.Errorf("git ls-remote %s: %v: %s", repoURL, err, strings.TrimSpace(string(out)))
	}
	// ls-remote can succeed with only branches or a suffix match.
	if patchSet && !strings.Contains(string(out)+"\n", "\t"+ref+"\n") {
		return PreflightResult{}, fmt.Errorf("Gerrit patch set %s not found in %s", ref, repoURL)
	}
	known := ""
	if data, err := os.ReadFile(knownPath); err == nil {
		known = string(data)
	}
	result := PreflightResult{KnownHosts: known}
	if withBranches {
		result.Branches = parseBranches(out)
	}
	return result, nil
}

// parseBranches extracts sorted branch names from `git ls-remote`.
func parseBranches(out []byte) []string {
	seen := make(map[string]bool)
	branches := make([]string, 0)
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.SplitN(line, "\t", 2)
		if len(fields) != 2 {
			continue
		}
		ref := strings.TrimSpace(fields[1])
		if !strings.HasPrefix(ref, "refs/heads/") {
			continue
		}
		name := strings.TrimPrefix(ref, "refs/heads/")
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		branches = append(branches, name)
	}
	sort.Strings(branches)
	return branches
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
	if cfg.Auto != nil && cfg.Auto.DeployKey != "" {
		out.WriteString(stageFile(path.Join(StagingDir, "auto_deploy_key"), "LIGHTSTAR_AUTO_DEPLOY_KEY", cfg.Auto.DeployKey))
	}
	knownHosts := JoinKnownHosts(cfg.KnownHosts)
	if cfg.Auto != nil {
		knownHosts = JoinKnownHosts(knownHosts, cfg.Auto.KnownHosts)
	}
	if knownHosts != "" {
		out.WriteString(stageFile(path.Join(StagingDir, "known_hosts"), "LIGHTSTAR_KNOWN_HOSTS", knownHosts))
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
	var auto *AutoRepo
	if cfg.Auto != nil && strings.TrimSpace(cfg.Auto.URL) != "" {
		copied := *cfg.Auto
		copied.URL = strings.TrimSpace(copied.URL)
		copied.Ref = strings.TrimSpace(copied.Ref)
		copied.Path = strings.TrimSpace(copied.Path)
		copied.Dir = strings.TrimSpace(copied.Dir)
		if copied.Path == "" {
			copied.Path = path.Join(home, "star-auto")
		}
		auto = &copied
	}
	for _, value := range []string{sshDir, repoPath} {
		if !strings.HasPrefix(value, "/") {
			return "", nil, fmt.Errorf("bootstrap paths must be absolute")
		}
	}
	if auto != nil {
		if !strings.HasPrefix(auto.Path, "/") {
			return "", nil, fmt.Errorf("bootstrap paths must be absolute")
		}
		if auto.Path == repoPath {
			return "", nil, fmt.Errorf("automation repository path must differ from the project path")
		}
		if !ValidAutoDir(auto.Dir) {
			return "", nil, fmt.Errorf("automation scripts directory must be relative to the automation repository")
		}
	}
	keyPath := path.Join(sshDir, "lightstar_deploy_key")
	autoKeyPath := path.Join(sshDir, "lightstar_auto_deploy_key")
	knownPath := path.Join(sshDir, "known_hosts")
	keyStage := path.Join(StagingDir, "deploy_key")
	autoKeyStage := path.Join(StagingDir, "auto_deploy_key")
	knownStage := path.Join(StagingDir, "known_hosts")

	writeFiles := make([]interface{}, 0, 3)
	logPath := strings.TrimSpace(cfg.LogPath)
	if logPath == "" {
		logPath = DefaultLogPath
	}
	for _, value := range []string{sshDir, repoPath, logPath} {
		if !strings.HasPrefix(value, "/") {
			return "", nil, fmt.Errorf("bootstrap paths must be absolute")
		}
	}
	knownHosts := JoinKnownHosts(cfg.KnownHosts)
	if auto != nil {
		knownHosts = JoinKnownHosts(knownHosts, auto.KnownHosts)
	}
	hasKey := cfg.DeployKey != ""
	explicitAutoKey := auto != nil && auto.DeployKey != ""
	hasAutoKey := explicitAutoKey
	hasKnown := (hasKey || hasAutoKey) && knownHosts != ""

	script := []string{
		"set -eu",
		// Mirror the transcript to the serial console so the host-side console
		// log has it, and keep a copy inside the guest for SSH users. Guests
		// without a serial console keep writing to the file only.
		`if [ -w /dev/ttyS0 ]; then console=/dev/ttyS0
elif [ -w /dev/console ]; then console=/dev/console
else console=; fi`,
		// Mirror each line to the log and the console independently. A wedged
		// serial console must not fail the bootstrap: writing to it can return
		// EIO even when the device is writable, so ignore per-line write errors.
		"if [ -n \"$console\" ]; then exec > >(while IFS= read -r line || [ -n \"$line\" ]; do " +
			"{ printf '%s\\n' \"$line\" >> " + shellQuote(logPath) + "; } 2>/dev/null || true; " +
			"{ printf '%s\\n' \"$line\" > \"$console\"; } 2>/dev/null || true; " +
			"done) 2>&1\n" +
			"else exec >> " + shellQuote(logPath) + " 2>&1; fi",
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
	if auto != nil {
		script = append(script, fmt.Sprintf("install -d -o %s -g %s %s",
			user, user, shellQuote(path.Dir(auto.Path))))
	}
	if !cfg.Rerun {
		// A rerun talks to the guest through the qemu guest agent already, so
		// installing it is a first-boot step only.
		script = append(script,
			`if command -v apt-get >/dev/null 2>&1; then export DEBIAN_FRONTEND=noninteractive; apt-get update -qq && apt-get install -y qemu-guest-agent && systemctl enable --now qemu-guest-agent; elif command -v dnf >/dev/null 2>&1; then dnf install -y qemu-guest-agent && systemctl enable --now qemu-guest-agent; fi || true`)
	}
	// The exit trap closes the transcript even when a stage fails early, and
	// removes the temporary deploy keys and the staged credentials.
	cleanupPaths := make([]string, 0, 6)
	if hasKey {
		cleanupPaths = append(cleanupPaths, shellQuote(keyPath), shellQuote(keyStage))
	}
	if hasAutoKey {
		cleanupPaths = append(cleanupPaths, shellQuote(autoKeyPath), shellQuote(autoKeyStage))
	}
	if hasKnown {
		cleanupPaths = append(cleanupPaths, shellQuote(knownStage))
	}
	cleanup := "mark_end"
	if len(cleanupPaths) > 0 {
		cleanup = "rm -f " + strings.Join(cleanupPaths, " ") + "; mark_end"
	}
	script = append(script, "trap "+shellQuote(cleanup)+" EXIT")

	gitEnvFor := func(keyPath string, known bool) string {
		hostCheck := "accept-new"
		if known {
			hostCheck = "yes"
		}
		return "GIT_SSH_COMMAND=" + shellQuote("ssh -i "+keyPath+
			" -o IdentitiesOnly=yes -o StrictHostKeyChecking="+hostCheck+
			" -o UserKnownHostsFile="+knownPath)
	}
	// Stage as root; the runcmd stage installs the files for the user once
	// cloud-init has created the account.
	if hasKey {
		writeFiles = append(writeFiles, map[string]interface{}{
			"path":        keyStage,
			"permissions": "0600",
			"content":     cfg.DeployKey,
		})
		script = append(script,
			fmt.Sprintf("install -m 0600 -o %s -g %s %s %s", user, user, shellQuote(keyStage), shellQuote(keyPath)))
	}
	if hasAutoKey {
		writeFiles = append(writeFiles, map[string]interface{}{
			"path":        autoKeyStage,
			"permissions": "0600",
			"content":     auto.DeployKey,
		})
		script = append(script,
			fmt.Sprintf("install -m 0600 -o %s -g %s %s %s", user, user, shellQuote(autoKeyStage), shellQuote(autoKeyPath)))
	}
	if hasKnown {
		writeFiles = append(writeFiles, map[string]interface{}{
			"path":        knownStage,
			"permissions": "0600",
			"content":     knownHosts,
		})
		script = append(script,
			fmt.Sprintf("install -m 0600 -o %s -g %s %s %s", user, user, shellQuote(knownStage), shellQuote(knownPath)))
	}

	cloneCommand := func(url, ref, dest, gitEnv string) string {
		if gitEnv != "" {
			gitEnv += " "
		}
		if gerritPatchSet.MatchString(ref) {
			// Fetch just the patch set, even if the default branch is unrelated.
			return "git init -- " + shellQuote(dest) +
				" && cd " + shellQuote(dest) +
				" && git remote add origin " + shellQuote(url) +
				" && " + gitEnv + "git fetch --depth 1 origin " + shellQuote(ref) +
				" && git checkout --detach FETCH_HEAD"
		}
		clone := "git clone --depth 1"
		if ref != "" {
			clone += " --branch " + shellQuote(ref)
		}
		return gitEnv + clone + " " + shellQuote(url) + " " + shellQuote(dest)
	}
	backupExisting := func(dest, label string) []string {
		quoted := shellQuote(dest)
		return []string{
			"if [ -e " + quoted + " ] && { [ ! -d " + quoted + " ] || [ -n \"$(ls -A " + quoted + " 2>/dev/null)\" ]; }; then",
			"backup=" + quoted + ".bak-$(date -u +%Y%m%dT%H%M%SZ)",
			`if [ -e "$backup" ]; then backup="$backup-$$"; fi`,
			"mv " + quoted + ` "$backup"`,
			`echo "bootstrap: moved the existing ` + label + ` checkout to $backup"`,
			"fi",
		}
	}
	cloneBlock := func(stage, url, ref, dest, gitEnv, label string) []string {
		ref = strings.TrimSpace(ref)
		lines := []string{"mark " + stage + " running"}
		command := cloneCommand(url, ref, dest, gitEnv)
		command = "su - " + user + " -c " + shellQuote(command) + " || { rc=$?; mark " + stage + " failed $rc; exit $rc; }"
		if cfg.Rerun {
			// Reuse a checkout that is already complete: a failed post-create must
			// not need the remote again, and re-cloning would discard local work.
			existing := "[ -d " + shellQuote(path.Join(dest, ".git")) + " ]"
			if gerritPatchSet.MatchString(ref) {
				// A failed fetch leaves an initialized repository without a HEAD.
				verify := "git -C " + shellQuote(dest) + " rev-parse --verify HEAD"
				existing += " && su - " + user + " -c " + shellQuote(verify) + " >/dev/null 2>&1"
			}
			lines = append(lines,
				"if "+existing+"; then",
				`echo "bootstrap: reusing the existing `+label+` checkout"`,
				"else")
			lines = append(lines, backupExisting(dest, label)...)
			lines = append(lines, command, "fi")
		} else {
			// A template or exported image can already carry the checkout path
			// (for example an image made from a bootstrapped guest). Move any
			// existing non-empty path aside so the first-boot clone still runs
			// against the requested repository and ref instead of failing with
			// "destination path already exists and is not an empty directory".
			lines = append(lines, backupExisting(dest, label)...)
			lines = append(lines, command)
		}
		return append(lines, "mark "+stage+" done")
	}
	projectGitEnv := ""
	if hasKey {
		projectGitEnv = gitEnvFor(keyPath, knownHosts != "")
	}
	script = append(script, cloneBlock("clone", repoURL, cfg.Ref, repoPath, projectGitEnv, "project")...)
	if auto != nil {
		autoGitEnv := ""
		// An automation repository without its own deploy key reuses the
		// project's key, so a private project and its stage scripts can share
		// one read-only credential.
		if explicitAutoKey {
			autoGitEnv = gitEnvFor(autoKeyPath, knownHosts != "")
		} else if hasKey {
			autoGitEnv = gitEnvFor(keyPath, knownHosts != "")
		}
		script = append(script, cloneBlock("clone-auto", auto.URL, auto.Ref, auto.Path, autoGitEnv, "automation")...)
	}

	postCreate := strings.ReplaceAll(cfg.PostCreate, "\r\n", "\n")
	postCreate = strings.TrimSpace(strings.ReplaceAll(postCreate, "\r", "\n"))
	useRunner := postCreate == ""
	deferRunner := false
	if useRunner {
		postCreate = DefaultPostCreate
		if auto == nil {
			// Backward-compatible inline automation: only run the runner when
			// the project checkout carries .star/auto.
			deferRunner = true
			script = append(script, "if [ -d "+shellQuote(path.Join(repoPath, ".star/auto"))+" ]; then")
		}
	}
	commands := "set -e\ncd " + shellQuote(repoPath) + "\n"
	if auto != nil {
		if auto.Dir != "" {
			commands += "export AUTO=" + shellQuote(path.Join(auto.Path, auto.Dir)) + "\n"
		} else {
			// A dedicated automation repository usually keeps the stage scripts
			// at its root, while one migrated from a project keeps .star/auto.
			commands += "AUTO=" + shellQuote(path.Join(auto.Path, ".star/auto")) + "\n" +
				"if [ ! -d \"$AUTO\" ]; then AUTO=" + shellQuote(auto.Path) + "; fi\n" +
				"export AUTO\n"
		}
	}
	commands += postCreate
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
	)
	if auto != nil {
		script = append(script,
			"printf 'BOOT_AUTO=%s\\n' "+shellQuote(auto.Path)+" >> "+shellQuote(path.Join(StagingDir, "env"))+" 2>/dev/null || true")
	}
	script = append(script,
		"printf 'BOOT_LOG=%s\\n' "+shellQuote(logPath)+" >> "+shellQuote(path.Join(StagingDir, "env"))+" 2>/dev/null || true",
		"chmod 0644 "+shellQuote(path.Join(StagingDir, "post-create.sh"))+" 2>/dev/null || true")
	script = append(script,
		"mark post-create running",
		"su - "+user+" -c "+shellQuote(commands)+" || { rc=$?; mark post-create failed $rc; exit $rc; }",
		"mark post-create done")
	if deferRunner {
		script = append(script, "fi")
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
