package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"net/url"
	"os"
	"strings"
	"text/tabwriter"
	"time"
)

// secret manages deploy keys used by project environments.
func (c *commands) secret(args []string) int {
	if len(args) == 0 {
		return c.missing("secret create|list|delete ...")
	}
	switch args[0] {
	case "create":
		if len(args) < 2 {
			return c.missing("secret create <name>")
		}
		fs := flag.NewFlagSet("secret create", flag.ContinueOnError)
		fs.SetOutput(os.Stderr)
		kind := fs.String("type", "ssh_deploy_key", "")
		if err := fs.Parse(args[2:]); err != nil || fs.NArg() != 0 {
			return 2
		}
		raw, err := c.client.Post("/api/v1/secret", map[string]string{"name": args[1], "type": *kind})
		if err != nil {
			return c.fail(err)
		}
		if c.json {
			fmt.Println(string(raw))
			return 0
		}
		var created struct {
			Name        string `json:"name"`
			Type        string `json:"type"`
			PublicKey   string `json:"publicKey"`
			Fingerprint string `json:"fingerprint"`
		}
		if err := json.Unmarshal(raw, &created); err != nil {
			return c.fail(err)
		}
		fmt.Printf("name         %s\n", created.Name)
		fmt.Printf("type         %s\n", created.Type)
		fmt.Printf("fingerprint  %s\n", created.Fingerprint)
		fmt.Printf("public key   %s\n", created.PublicKey)
		fmt.Println("next         add the public key to the git repository Deploy Keys")
		return 0
	case "list":
		raw, err := c.client.Get("/api/v1/secret")
		if err != nil {
			return c.fail(err)
		}
		if c.json {
			fmt.Println(string(raw))
			return 0
		}
		var resp struct {
			Items []struct {
				Name        string `json:"name"`
				Type        string `json:"type"`
				Fingerprint string `json:"fingerprint"`
			} `json:"items"`
		}
		if err := json.Unmarshal(raw, &resp); err != nil {
			return c.fail(err)
		}
		w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(w, "NAME\tTYPE\tFINGERPRINT")
		for _, item := range resp.Items {
			fmt.Fprintf(w, "%s\t%s\t%s\n", item.Name, item.Type, item.Fingerprint)
		}
		_ = w.Flush()
		return 0
	case "delete":
		if len(args) < 2 {
			return c.missing("secret delete <name> [--force]")
		}
		path := "/api/v1/secret/" + url.PathEscape(args[1])
		if len(args) == 3 && args[2] == "--force" {
			path += "?force=true"
		} else if len(args) != 2 {
			return c.missing("secret delete <name> [--force]")
		}
		raw, err := c.client.Delete(path)
		if err != nil {
			return c.fail(err)
		}
		if c.json {
			fmt.Println(string(raw))
			return 0
		}
		fmt.Printf("deleted secret %s\n", args[1])
		return 0
	default:
		return c.missing("secret create|list|delete ...")
	}
}

// environment manages guests created from an image plus a git project.
func (c *commands) environment(args []string) int {
	if len(args) == 0 {
		return c.missing("environment create|list|show|ssh|log|delete ...")
	}
	switch args[0] {
	case "create":
		return c.environmentCreate(args[1:])
	case "clone":
		return c.environmentClone(args[1:])
	case "list":
		raw, err := c.client.Get("/api/v1/environment")
		if err != nil {
			return c.fail(err)
		}
		if c.json {
			fmt.Println(string(raw))
			return 0
		}
		var resp struct {
			Items []struct {
				Name    string `json:"name"`
				Image   string `json:"image"`
				Project struct {
					Url string `json:"url"`
				} `json:"project"`
				InstanceName string `json:"instanceName"`
				Owner        string `json:"owner"`
			} `json:"items"`
		}
		if err := json.Unmarshal(raw, &resp); err != nil {
			return c.fail(err)
		}
		w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(w, "NAME\tIMAGE\tPROJECT\tGUEST\tOWNER")
		for _, item := range resp.Items {
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", item.Name, item.Image, item.Project.Url, item.InstanceName, item.Owner)
		}
		_ = w.Flush()
		return 0
	case "show":
		if len(args) < 2 {
			return c.missing("environment show <name>")
		}
		raw, err := c.client.Get("/api/v1/environment/" + url.PathEscape(args[1]))
		if err != nil {
			return c.fail(err)
		}
		if c.json {
			fmt.Println(string(raw))
			return 0
		}
		var resp struct {
			Environment struct {
				Name         string `json:"name"`
				Image        string `json:"image"`
				InstanceName string `json:"instanceName"`
				Owner        string `json:"owner"`
				Project      struct {
					Url        string `json:"url"`
					Ref        string `json:"ref"`
					Path       string `json:"path"`
					PostCreate string `json:"postCreate"`
					Auto       *struct {
						Url  string `json:"url"`
						Ref  string `json:"ref"`
						Path string `json:"path"`
						Dir  string `json:"dir"`
					} `json:"auto"`
				} `json:"project"`
			} `json:"environment"`
			SSH struct {
				State string `json:"state"`
				Ready bool   `json:"ready"`
				IP    string `json:"ip"`
				User  string `json:"user"`
			} `json:"ssh"`
		}
		if err := json.Unmarshal(raw, &resp); err != nil {
			return c.fail(err)
		}
		env := resp.Environment
		fmt.Printf("name     %s\n", env.Name)
		fmt.Printf("image    %s\n", env.Image)
		fmt.Printf("guest    %s\n", env.InstanceName)
		fmt.Printf("owner    %s\n", env.Owner)
		fmt.Printf("project  %s\n", env.Project.Url)
		if env.Project.Ref != "" {
			fmt.Printf("ref      %s\n", env.Project.Ref)
		}
		if env.Project.Path != "" {
			fmt.Printf("path     %s\n", env.Project.Path)
		}
		if env.Project.PostCreate != "" {
			fmt.Printf("post     %s\n", env.Project.PostCreate)
		}
		if env.Project.Auto != nil {
			fmt.Printf("auto     %s\n", env.Project.Auto.Url)
			if env.Project.Auto.Ref != "" {
				fmt.Printf("auto-ref %s\n", env.Project.Auto.Ref)
			}
			if env.Project.Auto.Path != "" {
				fmt.Printf("auto-path %s\n", env.Project.Auto.Path)
			}
			if env.Project.Auto.Dir != "" {
				fmt.Printf("auto-dir %s\n", env.Project.Auto.Dir)
			}
		}
		if resp.SSH.State != "" {
			fmt.Printf("state    %s\n", resp.SSH.State)
			fmt.Printf("ready    %v\n", resp.SSH.Ready)
		}
		if resp.SSH.IP != "" {
			fmt.Printf("ip       %s\n", resp.SSH.IP)
			fmt.Printf("ssh      ssh %s@%s\n", resp.SSH.User, resp.SSH.IP)
		}
		return 0
	case "ssh":
		if len(args) < 2 {
			return c.missing("environment ssh <name>")
		}
		raw, err := c.client.Get("/api/v1/environment/" + url.PathEscape(args[1]) + "/ssh")
		if err != nil {
			return c.fail(err)
		}
		if c.json {
			fmt.Println(string(raw))
			return 0
		}
		var info struct {
			State         string `json:"state"`
			Ready         bool   `json:"ready"`
			IP            string `json:"ip"`
			User          string `json:"user"`
			Command       string `json:"command"`
			DirectCommand string `json:"directCommand"`
			ConfigSnippet string `json:"configSnippet"`
			KnownHosts    string `json:"knownHosts"`
			WebSSH        string `json:"webssh"`
		}
		if err := json.Unmarshal(raw, &info); err != nil {
			return c.fail(err)
		}
		fmt.Printf("state    %s\n", info.State)
		fmt.Printf("ready    %v\n", info.Ready)
		if info.IP != "" {
			fmt.Printf("ip       %s\n", info.IP)
		}
		fmt.Printf("user     %s\n", info.User)
		if info.Command != "" {
			fmt.Printf("ssh      %s\n", info.Command)
		}
		if info.ConfigSnippet != "" {
			fmt.Printf("config   %s\n", info.ConfigSnippet)
		}
		printKnownHosts(info.KnownHosts)
		if info.WebSSH != "" {
			fmt.Printf("webssh   %s%s\n", c.client.Base, info.WebSSH)
		}
		return 0
	case "delete":
		if len(args) < 2 {
			return c.missing("environment delete <name>")
		}
		raw, err := c.client.Delete("/api/v1/environment/" + url.PathEscape(args[1]))
		if err != nil {
			return c.fail(err)
		}
		if c.json {
			fmt.Println(string(raw))
			return 0
		}
		fmt.Printf("deleted environment %s\n", args[1])
		return 0
	case "wait":
		return c.environmentWait(args[1:])
	case "log":
		return c.environmentLog(args[1:])
	case "diagnostics", "diff", "bundle", "bundles":
		return c.environmentFacts(args)
	default:
		return c.missing("environment create|list|show|ssh|log|delete ...")
	}
}

func (c *commands) environmentCreate(args []string) int {
	if len(args) == 0 {
		return c.missing("environment create <name> --image <image> --project-url <url>")
	}
	name := args[0]
	fs := flag.NewFlagSet("environment create", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	image := fs.String("image", "", "")
	templateName := fs.String("template", "", "")
	projectURL := fs.String("project-url", "", "")
	ref := fs.String("ref", "", "")
	secretRef := fs.String("secret", "", "")
	sshKey := fs.String("ssh-key", "", "")
	repoPath := fs.String("path", "", "")
	postCreate := fs.String("post-create", "", "")
	autoURL := fs.String("auto-url", "", "")
	autoRef := fs.String("auto-ref", "", "")
	autoPath := fs.String("auto-path", "", "")
	autoDir := fs.String("auto-dir", "", "")
	autoSecret := fs.String("auto-secret", "", "")
	cpu := fs.Uint("cpu", 2, "")
	mem := fs.Uint("mem", 2048, "")
	clone := fs.String("clone", "", "")
	wait := fs.Bool("wait", false, "")
	if err := fs.Parse(args[1:]); err != nil || fs.NArg() != 0 {
		return 2
	}
	if *templateName == "" && *image == "" || *projectURL == "" {
		return c.missing("environment create <name> --template <template> --project-url <url>")
	}
	body := map[string]interface{}{
		"name": name,
		"project": map[string]interface{}{
			"url":        *projectURL,
			"ref":        *ref,
			"path":       *repoPath,
			"postCreate": *postCreate,
		},
	}
	if *templateName != "" {
		body["template"] = *templateName
	} else {
		// Legacy path kept for older scripts; new callers should use --template.
		body["image"] = *image
		body["resources"] = map[string]interface{}{"cpu": *cpu, "mem": *mem}
	}
	if *secretRef != "" {
		body["project"].(map[string]interface{})["auth"] = map[string]string{
			"type": "ssh_deploy_key", "secretRef": *secretRef,
		}
	}
	if *autoURL != "" {
		auto := map[string]interface{}{
			"url":  *autoURL,
			"ref":  *autoRef,
			"path": *autoPath,
			"dir":  *autoDir,
		}
		if *autoSecret != "" {
			auto["auth"] = map[string]string{
				"type": "ssh_deploy_key", "secretRef": *autoSecret,
			}
		}
		body["project"].(map[string]interface{})["auto"] = auto
	}
	if *clone != "" {
		body["clone"] = *clone
	}
	keys := make([]string, 0, 2)
	if *sshKey != "" {
		key := *sshKey
		if data, err := os.ReadFile(*sshKey); err == nil {
			key = strings.TrimSpace(string(data))
		}
		keys = append(keys, key)
	}
	if len(keys) > 0 {
		body["sshKeys"] = keys
	}
	raw, err := c.client.Post("/api/v1/environment", body)
	if err != nil {
		return c.fail(err)
	}
	if c.json {
		fmt.Println(string(raw))
		if *wait {
			return c.environmentWait([]string{name, "--timeout", "300"})
		}
		return 0
	}
	var resp struct {
		Environment struct {
			Name         string `json:"name"`
			Instance     string `json:"instance"`
			InstanceName string `json:"instanceName"`
		} `json:"environment"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return c.fail(err)
	}
	fmt.Printf("environment  %s\n", resp.Environment.Name)
	fmt.Printf("guest        %s (%s)\n", resp.Environment.InstanceName, resp.Environment.Instance)
	if *wait {
		return c.environmentWait([]string{resp.Environment.Name, "--timeout", "300"})
	}
	fmt.Println("next         starctl environment ssh " + resp.Environment.Name)
	return 0
}

// environmentClone duplicates an existing project environment under a new name.
func (c *commands) environmentClone(args []string) int {
	if len(args) < 2 {
		return c.missing("environment clone <source> <new-name> [--wait]")
	}
	source, name := args[0], args[1]
	fs := flag.NewFlagSet("environment clone", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	wait := fs.Bool("wait", false, "")
	if err := fs.Parse(args[2:]); err != nil || fs.NArg() != 0 {
		return 2
	}
	raw, err := c.client.Post("/api/v1/environment/"+url.PathEscape(source)+"/clone",
		map[string]string{"name": name})
	if err != nil {
		return c.fail(err)
	}
	if c.json {
		fmt.Println(string(raw))
	} else {
		var resp struct {
			Environment struct {
				Name         string `json:"name"`
				Instance     string `json:"instance"`
				InstanceName string `json:"instanceName"`
			} `json:"environment"`
		}
		if err := json.Unmarshal(raw, &resp); err != nil {
			return c.fail(err)
		}
		fmt.Printf("environment  %s\n", resp.Environment.Name)
		fmt.Printf("guest        %s (%s)\n", resp.Environment.InstanceName, resp.Environment.Instance)
	}
	if *wait {
		return c.environmentWait([]string{name, "--timeout", "300"})
	}
	return 0
}

// environmentWait polls the environment SSH bundle until it is ready.
func (c *commands) environmentWait(args []string) int {
	if len(args) == 0 {
		return c.missing("environment wait <name> [--timeout <seconds>]")
	}
	name := args[0]
	fs := flag.NewFlagSet("environment wait", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	timeout := fs.Int("timeout", 180, "")
	interval := fs.Int("interval", 2, "")
	if err := fs.Parse(args[1:]); err != nil || fs.NArg() != 0 || *timeout <= 0 {
		return 2
	}
	if *interval <= 0 {
		*interval = 1
	}
	deadline := time.Now().Add(time.Duration(*timeout) * time.Second)
	for {
		raw, err := c.client.Get("/api/v1/environment/" + url.PathEscape(name) + "/ssh")
		if err == nil {
			var info struct {
				Ready   bool   `json:"ready"`
				IP      string `json:"ip"`
				Command string `json:"command"`
			}
			if json.Unmarshal(raw, &info) == nil && info.Ready {
				if c.json {
					fmt.Println(string(raw))
					return 0
				}
				fmt.Printf("ready    true\n")
				fmt.Printf("ssh      %s\n", info.Command)
				return 0
			}
		}
		if time.Now().After(deadline) {
			return c.fail(fmt.Errorf("timeout after %ds waiting for environment %s", *timeout, name))
		}
		time.Sleep(time.Duration(*interval) * time.Second)
	}
}

// environmentLogEntry is one bootstrap log read from the server.
type environmentLogEntry struct {
	Name      string `json:"name"`
	Bootstrap struct {
		Stage    string `json:"stage"`
		State    string `json:"state"`
		ExitCode int    `json:"exitCode"`
		At       string `json:"at"`
	} `json:"bootstrap"`
	Truncated bool   `json:"truncated"`
	Log       string `json:"log"`
}

// environmentLog prints the clone/post-create transcript kept inside the guest.
// Those commands run after the environment task finishes, so this is the only
// way to see whether the project really came up.
func (c *commands) environmentLog(args []string) int {
	if len(args) == 0 {
		return c.missing("environment log <name> [--follow]")
	}
	name := args[0]
	fs := flag.NewFlagSet("environment log", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	follow := fs.Bool("follow", false, "")
	timeout := fs.Int("timeout", 600, "")
	interval := fs.Int("interval", 2, "")
	if err := fs.Parse(args[1:]); err != nil || fs.NArg() != 0 || *timeout <= 0 {
		return 2
	}
	if *interval <= 0 {
		*interval = 1
	}
	deadline := time.Now().Add(time.Duration(*timeout) * time.Second)
	printed, lastState, warned, flushed := "", "", false, false
	for {
		raw, err := c.client.Get("/api/v1/environment/" + url.PathEscape(name) + "/log")
		if err != nil {
			return c.fail(err)
		}
		if c.json {
			fmt.Println(string(raw))
			return 0
		}
		entry := environmentLogEntry{}
		if err := json.Unmarshal(raw, &entry); err != nil {
			return c.fail(err)
		}
		state := entry.Bootstrap.State
		if entry.Bootstrap.Stage != "" {
			state += " (" + entry.Bootstrap.Stage + ")"
		}
		if state != lastState {
			fmt.Fprintf(os.Stderr, "state    %s\n", state)
			lastState = state
		}
		switch {
		case entry.Log == printed:
		case strings.HasPrefix(entry.Log, printed):
			fmt.Print(entry.Log[len(printed):])
		default:
			// The tail window moved between reads; start over on the new one.
			fmt.Print(entry.Log)
		}
		printed = entry.Log
		if entry.Truncated && !warned {
			warned = true
			fmt.Fprintln(os.Stderr, "note     log truncated to the most recent bytes")
		}
		finished := entry.Bootstrap.State == "done" || entry.Bootstrap.State == "failed"
		if !*follow || finished {
			if *follow && finished && !flushed {
				// The status file is written just before the final log line is
				// flushed, so read once more before leaving.
				flushed = true
				time.Sleep(300 * time.Millisecond)
				continue
			}
			if printed != "" && !strings.HasSuffix(printed, "\n") {
				fmt.Println()
			}
			if entry.Bootstrap.State == "failed" {
				return c.fail(fmt.Errorf("bootstrap failed at stage %s with exit code %d",
					entry.Bootstrap.Stage, entry.Bootstrap.ExitCode))
			}
			return 0
		}
		if time.Now().After(deadline) {
			return c.fail(fmt.Errorf("timeout after %ds following environment %s", *timeout, name))
		}
		time.Sleep(time.Duration(*interval) * time.Second)
	}
}
