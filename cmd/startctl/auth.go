package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

func filePassword(server, user, authFile, confDir string) (string, error) {
	if authFile != "" {
		return readPassword(authFile, user)
	}

	target, err := url.Parse(server)
	if err != nil {
		return "", fmt.Errorf("invalid server URL")
	}
	host := target.Hostname()
	if !strings.EqualFold(host, "localhost") && !net.ParseIP(host).IsLoopback() {
		return "", fmt.Errorf("a password or an explicit auth file is required for a remote server (--password, LIGHTSTAR_PASSWORD or --auth-file)")
	}
	if confDir != "" {
		return readPassword(filepath.Join(confDir, "auth.json"), user)
	}

	for _, path := range []string{"/etc/lightstar/auth.json", "/opt/lightstar/conf/auth.json"} {
		password, err := readPassword(path, user)
		if !errors.Is(err, os.ErrNotExist) {
			return password, err
		}
	}
	return "", fmt.Errorf("no local auth.json found in /etc/lightstar or /opt/lightstar/conf (use --auth-file or --password)")
}

func readPassword(path, user string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	var users map[string]struct {
		Password     string `json:"password"`
		PasswordHash string `json:"passwordHash"`
	}
	if err := json.Unmarshal(data, &users); err != nil {
		return "", fmt.Errorf("%s: invalid auth.json", path)
	}
	if users[user].PasswordHash != "" {
		return "", fmt.Errorf("%s: server passwords are hashed; provide --password or LIGHTSTAR_PASSWORD", path)
	}
	if password := users[user].Password; password != "" {
		return password, nil
	}
	return "", fmt.Errorf("%s: no password for user %q", path, user)
}
