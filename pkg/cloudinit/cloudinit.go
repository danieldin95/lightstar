// Package cloudinit renders the NoCloud seed (user-data + meta-data) used to
// inject SSH keys and first-boot configuration into a guest.
package cloudinit

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v2"
)

// Config is the rendered first-boot configuration.
type Config struct {
	NetworkConfig []byte
	Hostname      string
	User          string
	SSHKeys       []string
	UserData      string
}

func (c *Config) normalize() {
	if strings.TrimSpace(c.User) == "" {
		c.User = "ubuntu"
	}
	if strings.TrimSpace(c.Hostname) == "" {
		c.Hostname = "lightstar"
	}
}

func sshKeyList(keys []string) []interface{} {
	out := make([]interface{}, 0, len(keys))
	for _, key := range keys {
		if key = strings.TrimSpace(key); key != "" {
			out = append(out, key)
		}
	}
	return out
}

func mergeInto(dst, src map[interface{}]interface{}) {
	for key, value := range src {
		if srcMap, ok := value.(map[interface{}]interface{}); ok {
			if dstMap, ok := dst[key].(map[interface{}]interface{}); ok {
				mergeInto(dstMap, srcMap)
				continue
			}
		}
		dst[key] = value
	}
}

// RenderUserData builds the cloud-config document. A custom UserData document
// is merged on top, so its keys win; keys can be injected with either
// Config.SSHKeys or a users: block in UserData.
func RenderUserData(cfg Config) (string, error) {
	cfg.normalize()
	user := map[interface{}]interface{}{
		"name":        cfg.User,
		"sudo":        "ALL=(ALL) NOPASSWD:ALL",
		"shell":       "/bin/bash",
		"lock_passwd": true,
	}
	if keys := sshKeyList(cfg.SSHKeys); len(keys) > 0 {
		user["ssh_authorized_keys"] = keys
	}
	base := map[interface{}]interface{}{
		"hostname":          cfg.Hostname,
		"preserve_hostname": false,
		"ssh_pwauth":        false,
		"disable_root":      true,
		"users":             []interface{}{user},
	}
	if strings.TrimSpace(cfg.UserData) != "" {
		custom := map[interface{}]interface{}{}
		if err := yaml.Unmarshal([]byte(cfg.UserData), &custom); err != nil {
			return "", fmt.Errorf("parse userData: %w", err)
		}
		mergeInto(base, custom)
	}
	out, err := yaml.Marshal(base)
	if err != nil {
		return "", err
	}
	return "#cloud-config\n" + string(out), nil
}

// EnvironmentNetwork renders NoCloud network-config v2. No gateway or
// nameservers are installed on the private segment.
func EnvironmentNetwork(management, overlay, address string, mtu int) ([]byte, error) {
	return yaml.Marshal(map[string]any{
		"version": 2,
		"ethernets": map[string]any{
			"management": map[string]any{"match": map[string]string{"macaddress": management}, "dhcp4": true},
			"overlay": map[string]any{"match": map[string]string{"macaddress": overlay}, "dhcp4": false,
				"addresses": []string{address}, "mtu": mtu},
		},
	})
}

// RenderMetaData builds the NoCloud meta-data document.
func RenderMetaData(cfg Config) string {
	cfg.normalize()
	return fmt.Sprintf("instance-id: lightstar-%s\nlocal-hostname: %s\n", cfg.Hostname, cfg.Hostname)
}

// Seed ISOs are produced by the first available standard tool. The tools are
// battle tested and keep the image valid for every cloud-init release.
var (
	lookPath = exec.LookPath
	runCmd   = exec.Command
)

var seedTools = []string{"genisoimage", "mkisofs", "xorriso"}

func seedArgs(tool, output string) (string, []string) {
	base := filepath.Base(tool)
	args := []string{"-quiet", "-output", output, "-volid", "cidata", "-joliet", "-rock", "user-data", "meta-data"}
	if base == "xorriso" {
		return tool, append([]string{"-as", "mkisofs"}, args...)
	}
	return tool, args
}

// WriteSeed renders user-data/meta-data into dir and returns the seed ISO
// path. It fails with actionable text when no ISO tool is installed.
func WriteSeed(cfg Config, dir string) (string, error) {
	work, err := os.MkdirTemp(dir, ".seed-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(work)

	userData, err := RenderUserData(cfg)
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(work, "user-data"), []byte(userData), 0600); err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(work, "meta-data"), []byte(RenderMetaData(cfg)), 0600); err != nil {
		return "", err
	}

	tool := ""
	for _, name := range seedTools {
		if path, err := lookPath(name); err == nil {
			tool = path
			break
		}
	}
	if tool == "" {
		return "", fmt.Errorf("cloud-init seed needs genisoimage, mkisofs or xorriso; install genisoimage")
	}
	output := filepath.Join(dir, "seed.iso")
	_ = os.Remove(output)
	name, args := seedArgs(tool, output)
	if len(cfg.NetworkConfig) > 0 {
		if err := os.WriteFile(filepath.Join(work, "network-config"), cfg.NetworkConfig, 0600); err != nil {
			return "", err
		}
		args = append(args, "network-config")
	}
	cmd := runCmd(name, args...)
	cmd.Dir = work
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("create seed iso: %w: %s", err, strings.TrimSpace(string(out)))
	}
	if _, err := os.Stat(output); err != nil {
		return "", err
	}
	if err := os.Chmod(output, 0660); err != nil {
		return "", err
	}
	return output, nil
}
