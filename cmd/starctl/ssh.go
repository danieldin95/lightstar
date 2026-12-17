package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"net/url"
	"os"
	"strings"
	"text/tabwriter"
)

// guestSSH prints the SSH access bundle of one guest.
func (c *commands) guestSSH(args []string) int {
	if len(args) == 0 {
		return c.missing("guest ssh <id|name>")
	}
	id := args[0]
	raw, err := c.client.Get("/api/v1/instance/" + url.PathEscape(id) + "/ssh")
	if err != nil {
		return c.fail(err)
	}
	if c.json {
		fmt.Println(string(raw))
		return 0
	}
	var info struct {
		Name          string `json:"name"`
		UUID          string `json:"uuid"`
		State         string `json:"state"`
		Ready         bool   `json:"ready"`
		IP            string `json:"ip"`
		User          string `json:"user"`
		Port          int    `json:"port"`
		Host          string `json:"host"`
		Command       string `json:"command"`
		DirectCommand string `json:"directCommand"`
		ConfigSnippet string `json:"configSnippet"`
		KnownHosts    string `json:"knownHosts"`
		WebSSH        string `json:"webssh"`
	}
	if err := json.Unmarshal(raw, &info); err != nil {
		return c.fail(err)
	}
	fmt.Printf("name     %s\n", info.Name)
	fmt.Printf("state    %s\n", info.State)
	fmt.Printf("ready    %v\n", info.Ready)
	if info.IP != "" {
		fmt.Printf("ip       %s\n", info.IP)
	}
	fmt.Printf("user     %s\n", info.User)
	if info.Command != "" {
		fmt.Printf("ssh      %s\n", info.Command)
	} else {
		fmt.Printf("ssh      guest has no reachable address yet\n")
	}
	if info.DirectCommand != "" && info.DirectCommand != info.Command {
		fmt.Printf("direct   %s\n", info.DirectCommand)
	}
	if info.WebSSH != "" {
		fmt.Printf("webssh   %s%s\n", c.client.Base, info.WebSSH)
	}
	if info.ConfigSnippet != "" {
		fmt.Printf("config   %s\n", info.ConfigSnippet)
	}
	printKnownHosts(info.KnownHosts)
	return 0
}

// printKnownHosts prints the known_hosts entries of an SSH bundle, one key per
// line so the long public key lines stay copyable.
func printKnownHosts(known string) {
	known = strings.TrimSpace(known)
	if known == "" {
		return
	}
	for i, line := range strings.Split(known, "\n") {
		if i == 0 {
			fmt.Printf("known    %s\n", line)
			continue
		}
		fmt.Printf("         %s\n", line)
	}
}

// guestPortMap manages host-port forwards for one guest.
func (c *commands) guestPortMap(args []string) int {
	if len(args) == 0 {
		return c.missing("guest portmap list|add|remove ...")
	}
	action := args[0]
	if len(args) < 2 {
		return c.missing("guest portmap " + action + " <id|name>")
	}
	id := args[1]
	base := "/api/v1/instance/" + url.PathEscape(id) + "/portmap"
	switch action {
	case "list":
		raw, err := c.client.Get(base)
		if err != nil {
			return c.fail(err)
		}
		if c.json {
			fmt.Println(string(raw))
			return 0
		}
		var resp struct {
			Items []struct {
				Id          string `json:"id"`
				Host        string `json:"host"`
				HostPort    int    `json:"hostPort"`
				ConnectHost string `json:"connectHost"`
				GuestPort   int    `json:"guestPort"`
				URL         string `json:"url"`
				Command     string `json:"command"`
			} `json:"items"`
		}
		if err := json.Unmarshal(raw, &resp); err != nil {
			return c.fail(err)
		}
		w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(w, "ID\tBIND\tGUEST PORT\tCONNECT")
		for _, item := range resp.Items {
			connect := item.URL
			if item.Command != "" {
				connect = item.Command
			}
			fmt.Fprintf(w, "%s\t%s:%d\t%d\t%s\n", item.Id, item.Host, item.HostPort, item.GuestPort, connect)
		}
		_ = w.Flush()
		return 0
	case "add":
		fs := flag.NewFlagSet("guest portmap add", flag.ContinueOnError)
		fs.SetOutput(os.Stderr)
		guestPort := fs.Int("guest-port", 22, "")
		protocol := fs.String("protocol", "tcp", "")
		bind := fs.String("bind", "", "")
		if err := fs.Parse(args[2:]); err != nil || fs.NArg() != 0 {
			return 2
		}
		body := map[string]interface{}{"guestPort": *guestPort, "protocol": *protocol}
		if strings.TrimSpace(*bind) != "" {
			body["bind"] = strings.TrimSpace(*bind)
		}
		raw, err := c.client.Post(base, body)
		if err != nil {
			return c.fail(err)
		}
		if c.json {
			fmt.Println(string(raw))
			return 0
		}
		var mapping struct {
			Id          string `json:"id"`
			Host        string `json:"host"`
			ConnectHost string `json:"connectHost"`
			HostPort    int    `json:"hostPort"`
			GuestPort   int    `json:"guestPort"`
			Command     string `json:"command"`
			URL         string `json:"url"`
		}
		if err := json.Unmarshal(raw, &mapping); err != nil {
			return c.fail(err)
		}
		fmt.Printf("id       %s\n", mapping.Id)
		fmt.Printf("bind     %s:%d\n", mapping.Host, mapping.HostPort)
		fmt.Printf("forward  %s:%d -> guest:%d\n", mapping.ConnectHost, mapping.HostPort, mapping.GuestPort)
		if mapping.Command != "" {
			fmt.Printf("ssh      %s\n", mapping.Command)
		} else if mapping.URL != "" {
			fmt.Printf("url      %s\n", mapping.URL)
		}
		return 0
	case "remove":
		if len(args) != 3 {
			return c.missing("guest portmap remove <id|name> <mapping-id>")
		}
		raw, err := c.client.Delete(base + "/" + url.PathEscape(args[2]))
		if err != nil {
			return c.fail(err)
		}
		if c.json {
			fmt.Println(string(raw))
			return 0
		}
		fmt.Printf("removed port mapping %s\n", args[2])
		return 0
	default:
		return c.missing("guest portmap list|add|remove ...")
	}
}

// guestAddress records or clears the manual SSH address of a guest whose image
// has no cloud-init/guest-agent.
func (c *commands) guestAddress(args []string) int {
	if len(args) == 0 {
		return c.missing("guest address set|show|clear <id|name>")
	}
	action := args[0]
	if len(args) < 2 {
		return c.missing("guest address " + action + " <id|name>")
	}
	id := args[1]
	base := "/api/v1/instance/" + url.PathEscape(id) + "/ssh"
	switch action {
	case "set":
		fs := flag.NewFlagSet("guest address set", flag.ContinueOnError)
		fs.SetOutput(os.Stderr)
		host := fs.String("host", "", "")
		port := fs.Int("port", 22, "")
		user := fs.String("user", "", "")
		if err := fs.Parse(args[2:]); err != nil || fs.NArg() != 0 || *host == "" {
			return c.missing("guest address set <id|name> --host <ip> [--port 22] [--user ubuntu]")
		}
		body := map[string]interface{}{"host": *host, "port": *port, "user": *user}
		raw, err := c.client.PutJSON(base+"/address", body)
		if err != nil {
			return c.fail(err)
		}
		if c.json {
			fmt.Println(string(raw))
			return 0
		}
		fmt.Printf("address  %s (user %s)\n", *host, *user)
		fmt.Println("next     starctl guest ssh " + id)
		return 0
	case "show":
		raw, err := c.client.Get(base)
		if err != nil {
			return c.fail(err)
		}
		if c.json {
			fmt.Println(string(raw))
			return 0
		}
		var info struct {
			IP     string `json:"ip"`
			Port   int    `json:"port"`
			User   string `json:"user"`
			Manual bool   `json:"manual"`
			Ready  bool   `json:"ready"`
		}
		if err := json.Unmarshal(raw, &info); err != nil {
			return c.fail(err)
		}
		fmt.Printf("ip       %s\n", info.IP)
		fmt.Printf("port     %d\n", info.Port)
		fmt.Printf("user     %s\n", info.User)
		fmt.Printf("manual   %v\n", info.Manual)
		fmt.Printf("ready    %v\n", info.Ready)
		return 0
	case "clear":
		raw, err := c.client.Delete(base + "/address")
		if err != nil {
			return c.fail(err)
		}
		if c.json {
			fmt.Println(string(raw))
			return 0
		}
		fmt.Printf("cleared manual SSH address for %s\n", id)
		return 0
	default:
		return c.missing("guest address set|show|clear <id|name>")
	}
}
