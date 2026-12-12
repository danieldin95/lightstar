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

// health prints the authenticated v1 dependency health report.
func (c *commands) health() int {
	raw, err := c.client.Get("/api/v1/health")
	if err != nil {
		return c.fail(err)
	}
	if c.json {
		fmt.Println(string(raw))
		return 0
	}
	var info struct {
		Status  string `json:"status"`
		Version string `json:"version"`
		User    string `json:"user"`
		Libvirt struct {
			Uri   string `json:"uri"`
			Ok    bool   `json:"ok"`
			Error string `json:"error"`
		} `json:"libvirt"`
		Tokens int `json:"tokens"`
	}
	if err := json.Unmarshal(raw, &info); err != nil {
		return c.fail(err)
	}
	fmt.Printf("status   %s\n", info.Status)
	fmt.Printf("version  %s\n", info.Version)
	fmt.Printf("user     %s\n", info.User)
	fmt.Printf("libvirt  %s (ok=%v)\n", info.Libvirt.Uri, info.Libvirt.Ok)
	if info.Libvirt.Error != "" {
		fmt.Printf("error    %s\n", info.Libvirt.Error)
	}
	fmt.Printf("tokens   %d\n", info.Tokens)
	return 0
}

func (c *commands) token(args []string) int {
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, "usage: startctl token create|list|whoami|delete ...\n")
		return 2
	}
	switch args[0] {
	case "create":
		return c.tokenCreate(args[1:])
	case "list":
		return c.tokenList()
	case "whoami":
		return c.tokenWhoami()
	case "delete":
		if len(args) != 2 {
			fmt.Fprint(os.Stderr, "usage: startctl token delete <id>\n")
			return 2
		}
		raw, err := c.client.Delete("/api/v1/token/" + args[1])
		if err != nil {
			return c.fail(err)
		}
		if c.json {
			fmt.Println(string(raw))
			return 0
		}
		fmt.Printf("revoked token %s\n", args[1])
		return 0
	default:
		fmt.Fprintf(os.Stderr, "unknown token command %q\n", args[0])
		return 2
	}
}

func (c *commands) tokenCreate(args []string) int {
	name := ""
	expires := ""
	scopes := make([]string, 0, 2)
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--scope", "--group":
			if i+1 >= len(args) {
				return 2
			}
			i++
			scopes = append(scopes, args[i])
		case "--expires":
			if i+1 >= len(args) {
				return 2
			}
			i++
			expires = args[i]
		default:
			if strings.HasPrefix(args[i], "-") || name != "" {
				fmt.Fprintf(os.Stderr, "unexpected token argument %q\n", args[i])
				return 2
			}
			name = args[i]
		}
	}
	if name == "" {
		fmt.Fprint(os.Stderr, "usage: startctl token create <name> [--scope <scope>|--group <group>] [--expires <duration>]\n")
		return 2
	}
	raw, err := c.client.Post("/api/v1/token", map[string]interface{}{
		"name":    name,
		"scopes":  scopes,
		"expires": expires,
	})
	if err != nil {
		return c.fail(err)
	}
	if c.json {
		fmt.Println(string(raw))
		return 0
	}
	var created struct {
		Id      string   `json:"id"`
		Name    string   `json:"name"`
		User    string   `json:"user"`
		Token   string   `json:"token"`
		Scopes  []string `json:"scopes"`
		Groups  []string `json:"groups"`
		Expires string   `json:"expires"`
	}
	if err := json.Unmarshal(raw, &created); err != nil {
		return c.fail(err)
	}
	fmt.Printf("id       %s\n", created.Id)
	fmt.Printf("name     %s\n", created.Name)
	fmt.Printf("user     %s\n", created.User)
	if len(created.Groups) > 0 {
		fmt.Printf("groups   %s\n", strings.Join(created.Groups, ","))
	}
	fmt.Printf("scopes   %s\n", strings.Join(created.Scopes, ","))
	if created.Expires != "" {
		fmt.Printf("expires  %s\n", created.Expires)
	}
	fmt.Printf("token    %s\n", created.Token)
	fmt.Println("note     the token is only shown once; store it now")
	return 0
}

func (c *commands) tokenList() int {
	raw, err := c.client.Get("/api/v1/token")
	if err != nil {
		return c.fail(err)
	}
	if c.json {
		fmt.Println(string(raw))
		return 0
	}
	var resp struct {
		Items []struct {
			Id        string   `json:"id"`
			Name      string   `json:"name"`
			User      string   `json:"user"`
			Scopes    []string `json:"scopes"`
			Groups    []string `json:"groups"`
			CreatedAt string   `json:"createdAt"`
			Expires   string   `json:"expires"`
		} `json:"items"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return c.fail(err)
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "ID\tNAME\tUSER\tGROUPS\tSCOPES\tEXPIRES")
	for _, item := range resp.Items {
		expires := item.Expires
		if expires == "" {
			expires = "-"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", item.Id, item.Name, item.User,
			strings.Join(item.Groups, ","), strings.Join(item.Scopes, ","), expires)
	}
	_ = w.Flush()
	return 0
}

// tokenWhoami prints what the current bearer token may do. It is the only
// token command a scoped (non-admin) token can run.
func (c *commands) tokenWhoami() int {
	raw, err := c.client.Get("/api/v1/token/self")
	if err != nil {
		return c.fail(err)
	}
	if c.json {
		fmt.Println(string(raw))
		return 0
	}
	var info struct {
		Name      string   `json:"name"`
		User      string   `json:"user"`
		Scopes    []string `json:"scopes"`
		Groups    []string `json:"groups"`
		CreatedAt string   `json:"createdAt"`
		Expires   string   `json:"expires"`
	}
	if err := json.Unmarshal(raw, &info); err != nil {
		return c.fail(err)
	}
	expires := info.Expires
	if expires == "" {
		expires = "-"
	}
	fmt.Printf("name     %s\n", info.Name)
	fmt.Printf("user     %s\n", info.User)
	if len(info.Groups) > 0 {
		fmt.Printf("groups   %s\n", strings.Join(info.Groups, ","))
	}
	fmt.Printf("scopes   %s\n", strings.Join(info.Scopes, ","))
	fmt.Printf("expires  %s\n", expires)
	return 0
}

func (c *commands) task(args []string) int {
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, "usage: startctl task show <id>|list|delete <id>\n")
		return 2
	}
	switch args[0] {
	case "delete":
		if len(args) != 2 {
			fmt.Fprint(os.Stderr, "usage: startctl task delete <id>\n")
			return 2
		}
		raw, err := c.client.Delete("/api/v1/task/" + url.PathEscape(args[1]))
		if err != nil {
			return c.fail(err)
		}
		if c.json {
			fmt.Println(string(raw))
		} else {
			fmt.Printf("deleted task %s\n", args[1])
		}
		return 0
	case "show":
		if len(args) != 2 {
			fmt.Fprint(os.Stderr, "usage: startctl task show <id>\n")
			return 2
		}
		raw, err := c.client.Get("/api/v1/task/" + args[1])
		if err != nil {
			return c.fail(err)
		}
		if c.json {
			fmt.Println(string(raw))
			return 0
		}
		var obj struct {
			Id         string   `json:"id"`
			Op         string   `json:"op"`
			Target     string   `json:"target"`
			Stage      string   `json:"stage"`
			User       string   `json:"user"`
			State      string   `json:"state"`
			Progress   int      `json:"progress"`
			Error      string   `json:"error"`
			ErrorCode  string   `json:"errorCode"`
			Items      []string `json:"items"`
			CreatedAt  string   `json:"createdAt"`
			FinishedAt string   `json:"finishedAt"`
		}
		if err := json.Unmarshal(raw, &obj); err != nil {
			return c.fail(err)
		}
		fmt.Printf("id        %s\n", obj.Id)
		fmt.Printf("op        %s\n", obj.Op)
		if obj.Target != "" {
			fmt.Printf("target    %s\n", obj.Target)
		}
		if obj.Stage != "" {
			fmt.Printf("stage     %s\n", obj.Stage)
		}
		fmt.Printf("user      %s\n", obj.User)
		fmt.Printf("state     %s (%d%%)\n", obj.State, obj.Progress)
		if obj.Error != "" {
			fmt.Printf("error     %s\n", obj.Error)
		}
		if obj.ErrorCode != "" {
			fmt.Printf("code      %s\n", obj.ErrorCode)
		}
		if len(obj.Items) > 0 {
			fmt.Printf("items     %s\n", strings.Join(obj.Items, ","))
		}
		fmt.Printf("created   %s\n", obj.CreatedAt)
		if obj.FinishedAt != "" {
			fmt.Printf("finished  %s\n", obj.FinishedAt)
		}
		return 0
	case "list":
		raw, err := c.client.Get("/api/v1/task")
		if err != nil {
			return c.fail(err)
		}
		if c.json {
			fmt.Println(string(raw))
			return 0
		}
		var resp struct {
			Items []struct {
				Id       string `json:"id"`
				Op       string `json:"op"`
				State    string `json:"state"`
				Progress int    `json:"progress"`
			} `json:"items"`
		}
		if err := json.Unmarshal(raw, &resp); err != nil {
			return c.fail(err)
		}
		w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(w, "ID\tOP\tSTATE\tPROGRESS")
		for _, item := range resp.Items {
			fmt.Fprintf(w, "%s\t%s\t%s\t%d%%\n", item.Id, item.Op, item.State, item.Progress)
		}
		_ = w.Flush()
		return 0
	default:
		fmt.Fprintf(os.Stderr, "unknown task command %q\n", args[0])
		return 2
	}
}

// guestWait polls the v1 status endpoint until the guest is SSH-ready.
func (c *commands) guestWait(args []string) int {
	if len(args) == 0 {
		return c.missing("guest wait <id|name> [--timeout <seconds>]")
	}
	id := args[0]
	fs := flag.NewFlagSet("guest wait", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	timeout := fs.Int("timeout", 120, "")
	interval := fs.Int("interval", 2, "")
	if err := fs.Parse(args[1:]); err != nil || fs.NArg() != 0 {
		return 2
	}
	if *timeout <= 0 {
		return 2
	}
	if *interval <= 0 {
		*interval = 1
	}
	deadline := time.Now().Add(time.Duration(*timeout) * time.Second)
	warned := false
	for {
		raw, err := c.client.Get("/api/v1/instance/" + url.PathEscape(id) + "/status")
		if err == nil {
			var status struct {
				State      string `json:"state"`
				Ready      bool   `json:"ready"`
				IP         string `json:"ip"`
				GuestAgent string `json:"guestAgent"`
				SSH        struct {
					Port      int  `json:"port"`
					Reachable bool `json:"reachable"`
				} `json:"ssh"`
			}
			if json.Unmarshal(raw, &status) == nil {
				if status.Ready {
					if c.json {
						fmt.Println(string(raw))
						return 0
					}
					fmt.Printf("ready    %s\n", status.State)
					fmt.Printf("ip       %s\n", status.IP)
					fmt.Printf("ssh      ssh %s -p %d\n", status.IP, status.SSH.Port)
					return 0
				}
				if !warned {
					fmt.Fprintf(os.Stderr, "waiting for %s (state=%s ip=%s)\n", id, status.State, status.IP)
					warned = true
				}
			}
		}
		if time.Now().After(deadline) {
			return c.fail(fmt.Errorf("timeout after %ds waiting for %s", *timeout, id))
		}
		time.Sleep(time.Duration(*interval) * time.Second)
	}
}
