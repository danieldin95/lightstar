package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"
	"text/tabwriter"
	"time"
)

const usage = `lightstarctl - command line client for LightStar

Usage:
  lightstarctl [options] <command> [arguments]

Options:
  --url <url>          server address (LIGHTSTAR_URL, default https://127.0.0.1:10010)
  --user <name>        login name (LIGHTSTAR_USER, default admin)
  --password <pass>    login password (LIGHTSTAR_PASSWORD)
  --insecure           skip TLS verification (default true, use --verify to check)
  --timeout <seconds>  request timeout (default 30)
  --json               print the raw JSON answer

Commands:
  version                        server version and user
  hyper                          hypervisor address and capacity
  zone                           configured zones

  guest list                     list guests
  guest show <id|name>           show one guest
  guest create <name> [flags]    create a guest
        --cpu <n>                vcpus (default 1)
        --mem <MiB>              memory (default 512)
        --disk <GiB>             disk size (default 1, 0 for none)
        --datastore <alias>      datastore (default datastore@01)
        --family <name>          linux, windows or other (default linux)
        --cpu-mode <mode>        host-passthrough or host-model
        --start                  boot it right after create
  guest start <id|name>          start a guest
  guest stop <id|name>           force stop a guest
  guest destroy <id|name>        alias of stop
  guest remove <id|name> [--force]  remove a guest (stops it first with --force)

  datastore list                 list datastores
  datastore create <alias>       create a directory datastore, e.g. datastore@05
  datastore remove <id|name>     remove a datastore

  network list                   list networks
  network create <name> [flags]  define a network
        --bridge <name>          bridge name (default ltbr<name suffix>)
        --mode <mode>            nat or empty for an isolated bridge
        --address <addr>         IPv4 address, e.g. 10.0.0.1
        --prefix <n>             prefix length, default 24
  network remove <id|name>       remove a network
`

type options struct {
	url      string
	user     string
	password string
	insecure bool
	timeout  int
	json     bool
}

func main() {
	os.Exit(run(os.Args[1:]))
}

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func run(args []string) int {
	opts := &options{}
	fs := flag.NewFlagSet("lightstarctl", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	fs.StringVar(&opts.url, "url", env("LIGHTSTAR_URL", "https://127.0.0.1:10010"), "")
	fs.StringVar(&opts.user, "user", env("LIGHTSTAR_USER", "admin"), "")
	fs.StringVar(&opts.password, "password", env("LIGHTSTAR_PASSWORD", ""), "")
	fs.BoolVar(&opts.insecure, "insecure", true, "")
	fs.BoolVar(&opts.json, "json", false, "")
	fs.IntVar(&opts.timeout, "timeout", 30, "")
	verify := fs.Bool("verify", false, "verify the TLS certificate")
	help := fs.Bool("help", false, "show this help")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *help || fs.NArg() == 0 {
		fmt.Print(usage)
		if *help {
			return 0
		}
		return 2
	}
	if *verify {
		opts.insecure = false
	}
	if opts.password == "" {
		fmt.Fprintln(os.Stderr, "lightstarctl: a password is required (--password or LIGHTSTAR_PASSWORD)")
		return 2
	}

	c := NewClient(opts.url, opts.user, opts.password, opts.insecure, time.Duration(opts.timeout)*time.Second)
	cmd := &commands{client: c, json: opts.json}
	rest := fs.Args()
	switch rest[0] {
	case "version":
		return cmd.version()
	case "hyper":
		return cmd.hyper()
	case "zone":
		return cmd.zone()
	case "guest":
		return cmd.guest(rest[1:])
	case "datastore":
		return cmd.datastore(rest[1:])
	case "network":
		return cmd.network(rest[1:])
	default:
		fmt.Fprintf(os.Stderr, "lightstarctl: unknown command %q\n\n%s", rest[0], usage)
		return 2
	}
}

type commands struct {
	client *Client
	json   bool
}

func (c *commands) fail(err error) int {
	fmt.Fprintf(os.Stderr, "lightstarctl: %v\n", err)
	return 1
}

func (c *commands) print(raw []byte, v interface{}, render func()) int {
	if c.json {
		fmt.Println(string(raw))
		return 0
	}
	if v != nil {
		if err := json.Unmarshal(raw, v); err != nil {
			return c.fail(err)
		}
	}
	render()
	return 0
}

func (c *commands) version() int {
	raw, err := c.client.Get("/api/hyper")
	if err != nil {
		return c.fail(err)
	}
	info := hyperInfo{}
	if err := json.Unmarshal(raw, &info); err != nil {
		return c.fail(err)
	}
	if c.json {
		fmt.Println(string(raw))
		return 0
	}
	fmt.Printf("server   %s\n", info.Version.Version)
	fmt.Printf("user     %s (%s)\n", info.User.Name, info.User.Type)
	fmt.Printf("hyper    %s\n", info.Hyper.Name)
	return 0
}

func (c *commands) hyper() int {
	raw, err := c.client.Get("/api/hyper")
	if err != nil {
		return c.fail(err)
	}
	info := hyperInfo{}
	if err := json.Unmarshal(raw, &info); err != nil {
		return c.fail(err)
	}
	if c.json {
		fmt.Println(string(raw))
		return 0
	}
	fmt.Printf("address  %s\n", info.Hyper.Name)
	fmt.Printf("host     %s\n", info.Hyper.Host)
	fmt.Printf("cpu      %d\n", info.Hyper.CpuNum)
	fmt.Printf("memory   %s\n", humanBytes(info.Hyper.MemTotal))
	return 0
}

func (c *commands) zone() int {
	raw, err := c.client.Get("/api/zone")
	if err != nil {
		return c.fail(err)
	}
	hosts := []host{}
	if err := json.Unmarshal(raw, &hosts); err != nil {
		return c.fail(err)
	}
	if c.json {
		fmt.Println(string(raw))
		return 0
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "NAME\tURL\tUSER")
	for _, h := range hosts {
		fmt.Fprintf(w, "%s\t%s\t%s\n", h.Name, h.Url, h.Username)
	}
	_ = w.Flush()
	return 0
}

// ------------------------------------------------------------------ guests --

func (c *commands) guest(args []string) int {
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, usage)
		return 2
	}
	switch args[0] {
	case "list":
		return c.guestList()
	case "show":
		if len(args) < 2 {
			return c.missing("guest show <id|name>")
		}
		return c.guestShow(args[1])
	case "create":
		return c.guestCreate(args[1:])
	case "start", "stop", "destroy", "remove":
		if len(args) < 2 {
			return c.missing("guest " + args[0] + " <id|name>")
		}
		return c.guestAction(args[0], args[1], args[2:])
	default:
		return c.missing("guest list|show|create|start|stop|remove")
	}
}

func (c *commands) missing(what string) int {
	fmt.Fprintf(os.Stderr, "lightstarctl: expected %s\n", what)
	return 2
}

func (c *commands) guestList() int {
	raw, err := c.client.Get("/api/instance")
	if err != nil {
		return c.fail(err)
	}
	l := list{}
	return c.print(raw, &l, func() {
		w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(w, "UUID\tNAME\tSTATE\tVCPU\tMEMORY")
		for _, g := range l.Items {
			fmt.Fprintf(w, "%s\t%s\t%s\t%d\t%s\n", g.UUID, g.Name, g.State, g.MaxCpu, humanKiB(g.MaxMem))
		}
		_ = w.Flush()
	})
}

func (c *commands) guestShow(id string) int {
	uuid, err := c.resolve("/api/instance", id)
	if err != nil {
		return c.fail(err)
	}
	raw, err := c.client.Get("/api/instance/" + uuid + "?format=schema")
	if err != nil {
		return c.fail(err)
	}
	g := Item{}
	return c.print(raw, &g, func() {
		fmt.Printf("uuid     %s\n", g.UUID)
		fmt.Printf("name     %s\n", g.Name)
		fmt.Printf("state    %s\n", g.State)
		fmt.Printf("vcpu     %d\n", g.MaxCpu)
		fmt.Printf("memory   %s\n", humanKiB(g.MaxMem))
	})
}

func (c *commands) guestCreate(args []string) int {
	if len(args) == 0 {
		return c.missing("guest create <name> [flags]")
	}
	name := args[0]
	fs := flag.NewFlagSet("guest create", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	cpu := fs.Uint("cpu", 1, "")
	mem := fs.Uint64("mem", 512, "")
	disk := fs.Uint64("disk", 1, "")
	store := fs.String("datastore", env("LIGHTSTAR_STORE", "datastore@01"), "")
	family := fs.String("family", "linux", "")
	cpuMode := fs.String("cpu-mode", "host-passthrough", "")
	boot := fs.Bool("start", false, "")
	if err := fs.Parse(args[1:]); err != nil {
		return 2
	}
	body := guestCreate{
		Name:      name,
		Family:    *family,
		DataStore: *store,
		CpuMode:   *cpuMode,
		MaxCpu:    *cpu,
		MaxMem:    *mem * 1024,
		Boots:     "hd,cdrom,network",
		Start:     "false",
	}
	if *boot {
		body.Start = "true"
	}
	if *disk > 0 {
		body.Disks = []guestDisk{{Size: fmt.Sprint(*disk), SizeUnit: "GiB"}}
	}
	raw, err := c.client.Post("/api/instance", body)
	if err != nil {
		return c.fail(err)
	}
	g := Item{}
	return c.print(raw, &g, func() {
		fmt.Printf("created  %s (%s)\n", g.Name, g.UUID)
	})
}

func (c *commands) guestAction(action, id string, args []string) int {
	uuid, err := c.resolve("/api/instance", id)
	if err != nil {
		return c.fail(err)
	}
	switch action {
	case "start":
		if _, err := c.client.Put("/api/instance/" + uuid + "/start"); err != nil {
			return c.fail(err)
		}
		fmt.Printf("started  %s\n", uuid)
	case "stop", "destroy":
		if _, err := c.client.Put("/api/instance/" + uuid + "/destroy"); err != nil {
			return c.fail(err)
		}
		fmt.Printf("stopped  %s\n", uuid)
	case "remove":
		force := false
		for _, a := range args {
			if a == "--force" || a == "-force" {
				force = true
			}
		}
		if force {
			if _, err := c.client.Put("/api/instance/" + uuid + "/destroy"); err != nil {
				fmt.Fprintf(os.Stderr, "lightstarctl: stop before remove: %v\n", err)
			}
		}
		if _, err := c.client.Delete("/api/instance/" + uuid); err != nil {
			return c.fail(err)
		}
		fmt.Printf("removed  %s\n", uuid)
	}
	return 0
}

// -------------------------------------------------------------- datastores --

func (c *commands) datastore(args []string) int {
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, usage)
		return 2
	}
	switch args[0] {
	case "list":
		raw, err := c.client.Get("/api/datastore")
		if err != nil {
			return c.fail(err)
		}
		l := list{}
		return c.print(raw, &l, func() {
			w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
			fmt.Fprintln(w, "UUID\tNAME\tTYPE\tSTATE\tCAPACITY\tUSED")
			for _, d := range l.Items {
				fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n",
					d.UUID, d.Name, d.Type, d.State, humanBytes(d.Capacity), humanBytes(d.Allocation))
			}
			_ = w.Flush()
		})
	case "create":
		if len(args) < 2 {
			return c.missing("datastore create <alias>")
		}
		alias := args[1]
		if !strings.Contains(alias, "@") {
			alias = "datastore@" + alias
		}
		raw, err := c.client.Post("/api/datastore", datastoreCreate{Name: alias, Type: "dir"})
		if err != nil {
			return c.fail(err)
		}
		if c.json {
			fmt.Println(string(raw))
			return 0
		}
		fmt.Printf("created  %s\n", alias)
		return 0
	case "remove":
		if len(args) < 2 {
			return c.missing("datastore remove <id|name>")
		}
		uuid, err := c.resolve("/api/datastore", args[1])
		if err != nil {
			return c.fail(err)
		}
		if _, err := c.client.Delete("/api/datastore/" + uuid); err != nil {
			return c.fail(err)
		}
		fmt.Printf("removed  %s\n", uuid)
		return 0
	default:
		return c.missing("datastore list|create|remove")
	}
}

// ---------------------------------------------------------------- networks --

func (c *commands) network(args []string) int {
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, usage)
		return 2
	}
	switch args[0] {
	case "list":
		raw, err := c.client.Get("/api/network")
		if err != nil {
			return c.fail(err)
		}
		l := list{}
		return c.print(raw, &l, func() {
			w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
			fmt.Fprintln(w, "UUID\tNAME\tBRIDGE\tMODE\tSTATE\tADDRESS")
			for _, n := range l.Items {
				fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n",
					n.UUID, n.Name, n.Bridge, n.Mode, n.State, n.Address)
			}
			_ = w.Flush()
		})
	case "create":
		if len(args) < 2 {
			return c.missing("network create <name> [flags]")
		}
		name := args[1]
		fs := flag.NewFlagSet("network create", flag.ContinueOnError)
		fs.SetOutput(os.Stderr)
		bridge := fs.String("bridge", "", "")
		mode := fs.String("mode", "", "")
		address := fs.String("address", "", "")
		prefix := fs.String("prefix", "24", "")
		if err := fs.Parse(args[2:]); err != nil {
			return 2
		}
		if *bridge == "" {
			suffix := name
			if len(suffix) > 6 {
				suffix = suffix[len(suffix)-6:]
			}
			*bridge = "ltbr" + suffix
			if len(*bridge) > 15 {
				*bridge = (*bridge)[:15]
			}
		}
		body := networkCreate{Name: name, Bridge: *bridge, Mode: *mode, Address: *address}
		if *address != "" {
			body.Prefix = *prefix
		}
		raw, err := c.client.Post("/api/network", body)
		if err != nil {
			return c.fail(err)
		}
		if c.json {
			fmt.Println(string(raw))
			return 0
		}
		fmt.Printf("created  %s on %s\n", name, *bridge)
		return 0
	case "remove":
		if len(args) < 2 {
			return c.missing("network remove <id|name>")
		}
		uuid, err := c.resolve("/api/network", args[1])
		if err != nil {
			return c.fail(err)
		}
		if _, err := c.client.Delete("/api/network/" + uuid); err != nil {
			return c.fail(err)
		}
		fmt.Printf("removed  %s\n", uuid)
		return 0
	default:
		return c.missing("network list|create|remove")
	}
}

// ----------------------------------------------------------------- helpers --

// resolve turns a name into the uuid the API expects; a uuid passes through.
func (c *commands) resolve(path, id string) (string, error) {
	if strings.Count(id, "-") == 4 { // looks like a uuid
		return id, nil
	}
	raw, err := c.client.Get(path)
	if err != nil {
		return "", err
	}
	l := list{}
	if err := json.Unmarshal(raw, &l); err != nil {
		return "", err
	}
	for _, it := range l.Items {
		if it.Name == id || it.UUID == id {
			return it.UUID, nil
		}
	}
	return "", fmt.Errorf("%s: not found", id)
}

func humanKiB(kib uint64) string {
	return humanBytes(kib * 1024)
}

func humanBytes(n uint64) string {
	units := []string{"B", "KiB", "MiB", "GiB", "TiB", "PiB"}
	v := float64(n)
	i := 0
	for v >= 1024 && i < len(units)-1 {
		v /= 1024
		i++
	}
	if i == 0 {
		return fmt.Sprintf("%.0f %s", v, units[i])
	}
	return fmt.Sprintf("%.1f %s", v, units[i])
}
