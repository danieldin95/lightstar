// Package bootstrap preflights a git project on the server and renders the
// cloud-init fragment that clones it inside a guest.
package bootstrap

import (
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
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
}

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
// clones the project as the login user and optionally runs postCreate.
func UserData(cfg Config) (string, error) {
	repoURL := strings.TrimSpace(cfg.RepoURL)
	if repoURL == "" {
		return "", fmt.Errorf("project url is required")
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
			return "", fmt.Errorf("bootstrap paths must be absolute")
		}
	}
	keyPath := path.Join(sshDir, "lightstar_deploy_key")
	knownPath := path.Join(sshDir, "known_hosts")

	writeFiles := make([]interface{}, 0, 2)
	script := []string{
		"set -eu",
		fmt.Sprintf("install -d -m 0700 -o %s -g %s %s", user, user, sshDir),
		fmt.Sprintf("install -d -o %s -g %s %s", user, user, path.Dir(repoPath)),
	}
	gitEnv := ""
	if cfg.DeployKey != "" {
		writeFiles = append(writeFiles, map[string]interface{}{
			"path":        keyPath,
			"owner":       user + ":" + user,
			"permissions": "0600",
			"content":     cfg.DeployKey,
		})
		hostCheck := "accept-new"
		if cfg.KnownHosts != "" {
			hostCheck = "yes"
			writeFiles = append(writeFiles, map[string]interface{}{
				"path":        knownPath,
				"owner":       user + ":" + user,
				"permissions": "0600",
				"content":     cfg.KnownHosts,
			})
		}
		gitEnv = "GIT_SSH_COMMAND=" + shellQuote("ssh -i "+keyPath+
			" -o IdentitiesOnly=yes -o StrictHostKeyChecking="+hostCheck+
			" -o UserKnownHostsFile="+knownPath)
	}
	clone := "git clone --depth 1"
	if ref := strings.TrimSpace(cfg.Ref); ref != "" {
		clone += " --branch " + shellQuote(ref)
	}
	clone += " " + shellQuote(repoURL) + " " + shellQuote(repoPath)
	if gitEnv != "" {
		clone = gitEnv + " " + clone
	}
	script = append(script, "su - "+user+" -c "+shellQuote(clone))
	if postCreate := strings.TrimSpace(cfg.PostCreate); postCreate != "" {
		script = append(script, "su - "+user+" -c "+shellQuote("cd "+repoPath+" && "+postCreate))
	}
	if cfg.DeployKey != "" {
		script = append(script, "rm -f "+keyPath)
	}

	userData := map[interface{}]interface{}{
		"packages": []interface{}{"git"},
		"runcmd": []interface{}{
			[]interface{}{"bash", "-euc", strings.Join(script, "\n")},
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
