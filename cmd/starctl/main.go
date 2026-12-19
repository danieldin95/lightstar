package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/satori/go.uuid"
)

const usage = `starctl - command line client for LightStar

Usage:
  starctl [options] <command> [arguments]

Options:
  --url <url>          server address (LIGHTSTAR_URL, default https://127.0.0.1:10010)
  --user <name>        login name (LIGHTSTAR_USER, default admin)
  --password <pass>    login password (LIGHTSTAR_PASSWORD)
  --auth-file <path>   read login from auth.json (LIGHTSTAR_AUTH_FILE)
  --token <token>      API token from "starctl token create" (LIGHTSTAR_TOKEN)
  --insecure           skip TLS verification (default true, use --verify to check)
  --timeout <seconds>  request timeout (default 30)
  --json               print the raw JSON answer

Commands:
  version                        server version and user
  hyper                          hypervisor address and capacity
  hyper stats                    Dashboard capacity and resource counts
  audit [--csv]                   audit log with CSV export
  bridge list                    list node bridges and libvirt bridges
  bridge show <name>             show members and available interfaces
  bridge create|remove <name>    create or remove a Linux bridge
  bridge add-member|remove-member <name> <interface>
  bridge add-vlan <name> <parent> <vlan>
  bridge add-vxlan <name> <vxlan|-> <vni> <remote> [local] [port]
  bridge stp <name> <on|off>     enable or disable spanning tree
  passwd                         change local account password using LIGHTSTAR_NEW_PASSWORD
  passwd-reset [--conf <dir>|--auth-file <file>] [--user <name>] [--generate] [--hash]
                                 reset a forgotten password offline; --generate prints a new one

  guest list                     list guests
  guest show <id|name>           show one guest
  guest create <name> [flags]    create a guest
        --cpu <n>                vcpus (default 1)
        --mem <MiB>              memory (default 512)
        --disk <size>            disk size (default 1GiB, bare numbers in GiB, 0 for none)
        --datastore <alias>      datastore (default datastore@01)
        --family <name>          linux, windows or other (default linux)
        --arch <arch>            x86_64 or aarch64 (default: template or host)
        --cpu-mode <mode>        host-passthrough or host-model
        --start                  boot it right after create
        --iso <store:/file>      attach installation media
        --disk-source <path>     use a backing image instead of a blank disk
        --bridge <name>          attach an interface at creation
        --template <name>        create from a registered template (API v1)
        --image <name>           create from a registered image (API v1)
        --clone <linked|full>    clone mode with --template or --image (default linked)
        --label <k=v>            instance label (repeatable, API v1)
        --ssh-key <path|key>     inject an SSH public key via cloud-init (repeatable)
        --cloud-user <name>      cloud-init login user (default from template/image)
        --hostname <name>        cloud-init hostname (default: guest name)
        --user-data <file>       extra cloud-config document merged on top
        --wait                   wait until the guest is SSH-ready after create
  guest wait <id|name> [--timeout <s>]
                                 wait until the guest is SSH-ready (API v1)
  guest start <id|name>          start a guest
  guest stop <id|name>           force stop a guest
  guest destroy <id|name>        alias of stop
  guest remove <id|name> [--force]  remove a guest (stops it first with --force)
  guest shutdown|reset|suspend|resume <id|name>
  guest title <id|name> <title>
  guest autostart <id|name> <true|false>
  guest cpu <id|name> <count> [mode]
  guest memory <id|name> <MiB>
  guest stats
  guest usage                    show sampled CPU, memory and disk usage per guest
  guest xml|console|viewer <id|name>
  guest disk list <guest>
  guest disk add <guest> <size> <slot> [bus]   e.g. 512MiB or 2GiB
  guest disk iso <guest> <store:/file> <slot>
  guest disk remove <guest> <device>
  guest interface list <guest>
  guest interface add <guest> <bridge> <slot> [model] [type]
  guest interface remove <guest> <MAC>
  guest graphics list <guest>
  guest graphics add <guest> <vnc|spice>
  guest snapshot list <guest>
  guest snapshot show|create|revert|remove <guest> <name>
  guest ssh <id|name>            show SSH access (command, WebSSH, port mappings)
  guest address set <id|name> --host <ip> [--port 22] [--user <user>]
                                 record a manual SSH address (image without cloud-init)
  guest address show <id|name>   show the effective SSH address
  guest address clear <id|name>  clear the manual SSH address
  guest portmap list <id|name>   list host-port forwards
  guest portmap add <id|name> [--guest-port 22] [--protocol tcp] [--bind 127.0.0.1]
  guest portmap remove <id|name> <mapping-id>
  guest diagnostics <id|name>    environment-side verdict (class, stage, action)
  guest diff <id|name>           drift between persistent and live domain state
  guest logs <id|name>           index console/bootstrap logs with sha256
  guest log <id|name> [name] [--bytes N]  print a log (console or bootstrap)
  guest bundle <id|name> [--reason <text>]  capture a diagnostic evidence bundle
  guest forensics <id|name>      alias of guest bundle (M7 name)
  guest bundles <id|name>        list captured bundles

  datastore list                 list datastores
  datastore create <alias> [--type dir|netfs] [--host <host> --path <export>]
  datastore remove <id|name>     remove a datastore
  datastore show|xml|start|stop|refresh|clean|undefine <id|name>
  datastore autostart <id|name> <true|false>
  datastore upload <id|name> <file>
  datastore volume list <id|name>
  datastore volume download <id|name> <name>   stream to stdout
  datastore volume remove <id|name> <name>
  datastore iso <alias>          list ISO images in a datastore

  network list                   list networks
  network create <name> [flags]  define a network
        --bridge <name>          bridge name (default ltbr<name suffix>)
        --mode <mode>            nat, bridge or empty for an isolated bridge
        --dhcp-range <start,end> DHCP range (repeatable; default after the bridge address)
        --address <addr>         IPv4 address, e.g. 10.0.0.1
        --prefix <n>             prefix length, default 24
        --netmask <mask>         netmask instead of the prefix length
        --dns <addr[,addr]>      upstream DNS servers for the network's dnsmasq
        --domain <name>          local DNS domain, e.g. lab.local
  network remove <id|name>       remove a network
  network show|xml|start|stop|undefine|ports <id|name>
  network autostart <id|name> <true|false>
  network leases [id|name]       list DHCP leases for one or all networks

  token create <name> [--scope <scope> | --group <group>] [--expires <duration>]
                                 create an API token; the secret is printed once
  token list                     list API tokens
  token whoami                   show the scopes and expiry of the current token
  token delete <id>              revoke an API token

  image register <name> --datastore <ds> --file <file> [--arch <arch>] [--os-family <f>] [--user <u>]
                                 register an existing datastore file as an image
  image upload <name> --datastore <ds> --local <path> [--file <ds-name>]
        [--arch <arch>] [--os-family <f>] [--user <u>] [--sha256 <sum>]
                                 stream a local file into the datastore and register it
  image download <name> --url <url> --datastore <ds> [--file <ds-name>]
        [--sha256 <sum>] [--arch <arch>] [--os-family <f>] [--user <u>] [--wait] [--timeout <s>]
                                 download a remote image in the background
  image preflight --url <url>    check that a remote image URL is reachable
  image export <name> --guest <id|name> [--datastore <ds>] [--file <file>]
        [--disk <dev>] [--os-family <f>] [--user <u>]
                                 export a shut-off guest's disk as a standalone image
  image list                     list registered images
  image delete <name> [--force] [--purge]
                                 forget an image; --purge also removes the file
  template create <name> --image <image> [--network <bridge>] [--version <v>] [--cpu <n>] [--mem <MiB>] [--user <u>] [--protected]
                                 create a guest template on top of an image
  template list                  list templates
  template delete <name> [--force]  delete a template
  secret create <name>           generate an SSH deploy key for git projects
  secret list                    list deploy keys
  secret delete <name> [--force] delete a deploy key
  catalog auth show              show codex/deepseek/codex-lb auth stored in the catalog
  catalog auth set-codex [--file <path>]
                                 store Codex ~/.codex/auth.json (default path) in the catalog
  catalog auth set-deepseek [--api-key <key> | --file <path>] [--base-url <url>]
                                 store the DeepSeek API key (or DEEPSEEK_API_KEY) and optional server URL
                                 (default: https://api.deepseek.com/; env DEEPSEEK_BASE_URL)
  catalog auth set-codex-lb [--api-key <key> | --file <path>] [--base-url <url>]
                                 store the codex-lb token (or CODEX_LB_TOKEN) and optional server URL
                                 (default: http://codex.easystack.cn:2455/backend-api/codex; env CODEX_LB_BASE_URL)
  catalog auth clear <codex|deepseek|codex-lb>
                                 remove one catalog auth entry; the selected credential syncs before bootstrap
  environment create <name> --template <template> --project-url <url>
        [--ref <ref>] [--secret <deploy-key>] [--ssh-key <path|key>]
        [--path <guest-path>] [--post-create <cmd>] [--wait]
        (legacy: --image/--cpu/--mem instead of --template)
                                 create a project environment (guest + clone)
  environment list               list project environments
  environment show <name>        show environment and guest state
  environment ssh <name>         show SSH access for the environment guest
  environment wait <name> [--timeout <s>]  wait until the environment is SSH-ready
  environment log <name> [--follow] [--timeout <s>]
                                 print the clone/post-create log from the guest
  environment diagnostics <name> environment-side verdict of the environment
  environment diff <name>        drift of the environment guest
  environment bundle <name> [--reason <text>]  capture environment evidence
  environment bundles <name>     list environment bundles
  environment delete <name>      remove the environment guest

  health                         authenticated dependency health (API v1)
  task show <id>                 show one background task (API v1)
  task list                      list recent background tasks (API v1)
  task delete <id>               delete a completed or failed task record

  cluster node list              list registered nodes and their probe state
  cluster node show <name>       show one node (localhost is the local node)
  cluster node add --name <n> --url <u> --token <t>
        [--auth service_token|legacy_basic] [--username <u>] [--password <p>]
        [--insecure] [--label k=v]
                                 register a node; legacy_basic uses HTTP Basic and
                                 is read-only, service_token uses a Bearer token
  cluster node update <name> [--url <u>] [--token <t>] [--auth <type>]
        [--username <u>] [--password <p>] [--insecure[=false]]
        [--role <role>] [--tenant <tenant>] [--label k=v]
        [--capacity-cpu N] [--capacity-mem MiB] [--capacity-disk GiB]
                                 change only the fields that are given; an empty
                                 token/password keeps the stored credential
  cluster node remove <name> [--force]
                                 unregister a node (keeps the node's data);
                                 --force is required if it still has instances
  cluster node probe <name>      probe a node now
  cluster node facts <name>      show a node's capacity and health facts
  cluster node drain|undrain <name>
                                 stop/allow new placement on the node
  cluster node maintenance <name> --enabled=true|false
                                 enter/exit maintenance (writes rejected)
  cluster node quarantine|release <name>
                                 isolate a node from placement/proxy, or release it
  cluster instances [--node <name>] [--limit N] [--offset N]
                                 aggregated instance view across nodes
  cluster instance get <uuid> [--node <name>]
                                 one guest; the manager resolves the UUID across
                                 nodes unless --node pins the lookup
  cluster instance by-name <name> --node <name>
                                 one guest by its node-scoped name
  cluster environments [--node <name>] [--limit N] [--offset N]
                                 aggregated automation environments across nodes
  cluster environment create --name <n> --template <t> --project-url <url>
        [--instance <name[@node]> ...] [--vxlan <IPv4-CIDR>]
        [--node <name>] [--image <img>] [--clone linked|full]
        [--project-ref <ref>] [--project-path <path>]
        [--post-create <cmd>] [--secret <deploy-key>]
        [--ssh-key <path|key>] [--cpu N] [--mem MiB]
                                 create a manager-owned environment and print
                                 the cluster task id (ct-...); when --node is
                                 omitted the manager places a ready node;
                                 --member is a deprecated alias for --instance
  cluster environment list [--node <name>] [--limit N] [--offset N]
                                 manager environments with state and task
  cluster environment show <name>
                                 one environment, its instances and task state
  cluster environment delete <name>
                                 remove an environment and its instance guest
  cluster environment clone <source> --name <new-name>
                                 clone an environment definition as a new task
  cluster health                 cluster-wide node health summary

  For environment automation on PolarStar, use --group env-automation
  (catalog:r, env:rw). Cluster-wide access uses cluster:r or cluster:rw.
`

type options struct {
	url      string
	user     string
	password string
	token    string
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
	fs := flag.NewFlagSet("starctl", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	fs.StringVar(&opts.url, "url", env("LIGHTSTAR_URL", "https://127.0.0.1:10010"), "")
	fs.StringVar(&opts.user, "user", env("LIGHTSTAR_USER", "admin"), "")
	fs.StringVar(&opts.password, "password", env("LIGHTSTAR_PASSWORD", ""), "")
	fs.StringVar(&opts.token, "token", env("LIGHTSTAR_TOKEN", ""), "")
	authFile := fs.String("auth-file", os.Getenv("LIGHTSTAR_AUTH_FILE"), "")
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
	rest := fs.Args()
	// passwd-reset works on local files and must not require a reachable
	// server or a usable login password.
	if rest[0] == "passwd-reset" {
		return (&commands{json: opts.json}).passwdReset(rest[1:])
	}
	if opts.token == "" && opts.password == "" {
		password, err := filePassword(opts.url, opts.user, *authFile, os.Getenv("LIGHTSTAR_CONF"))
		if err != nil {
			fmt.Fprintf(os.Stderr, "starctl: %v\n", err)
			return 2
		}
		opts.password = password
	}

	c := NewClient(opts.url, opts.user, opts.password, opts.insecure, time.Duration(opts.timeout)*time.Second)
	c.Token = opts.token
	cmd := &commands{client: c, json: opts.json}
	switch rest[0] {
	case "version":
		return cmd.version()
	case "hyper":
		if len(rest) == 2 && rest[1] == "stats" {
			return cmd.get("/api/hyper/statics")
		}
		return cmd.hyper()
	case "audit":
		return cmd.audit(rest[1:])
	case "bridge":
		return cmd.bridge(rest[1:])
	case "passwd":
		return cmd.changePassword(rest[1:])
	case "guest":
		return cmd.guest(rest[1:])
	case "datastore":
		return cmd.datastore(rest[1:])
	case "network":
		return cmd.network(rest[1:])
	case "token":
		return cmd.token(rest[1:])
	case "image":
		return cmd.image(rest[1:])
	case "template":
		return cmd.template(rest[1:])
	case "health":
		return cmd.health()
	case "task":
		return cmd.task(rest[1:])
	case "secret":
		return cmd.secret(rest[1:])
	case "catalog":
		return cmd.catalog(rest[1:])
	case "environment":
		return cmd.environment(rest[1:])
	case "cluster":
		return cmd.cluster(rest[1:])
	default:
		fmt.Fprintf(os.Stderr, "starctl: unknown command %q\n\n%s", rest[0], usage)
		return 2
	}
}

type commands struct {
	client *Client
	json   bool
}

func (c *commands) fail(err error) int {
	fmt.Fprintf(os.Stderr, "starctl: %v\n", err)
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
	hostname := info.Hyper.Hostname
	if hostname == "" {
		hostname = "-"
	}
	fmt.Printf("address  %s\n", info.Hyper.Name)
	fmt.Printf("hostname %s\n", hostname)
	fmt.Printf("host     %s\n", info.Hyper.Host)
	fmt.Printf("cpu      %d\n", info.Hyper.CpuNum)
	fmt.Printf("memory   %s\n", humanBytes(info.Hyper.MemTotal))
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
	case "wait":
		return c.guestWait(args[1:])
	case "start", "stop", "destroy", "remove", "shutdown", "reset", "suspend", "resume":
		if len(args) < 2 {
			return c.missing("guest " + args[0] + " <id|name>")
		}
		return c.guestAction(args[0], args[1], args[2:])
	case "stats":
		return c.get("/api/instance/stats")
	case "usage":
		return c.get("/api/instance/usage")
	case "title", "cpu", "memory", "xml", "console", "viewer", "autostart":
		return c.guestDetail(args)
	case "disk", "interface", "graphics", "snapshot":
		return c.guestDevice(args[0], args[1:])
	case "ssh":
		return c.guestSSH(args[1:])
	case "portmap":
		return c.guestPortMap(args[1:])
	case "address":
		return c.guestAddress(args[1:])
	case "diagnostics", "diff", "logs", "log", "bundle", "forensics", "bundles":
		return c.guestFacts(args)
	default:
		return c.missing("a guest command from starctl --help")
	}
}

func (c *commands) missing(what string) int {
	fmt.Fprintf(os.Stderr, "starctl: expected %s\n", what)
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
		fmt.Fprintln(w, "UUID\tNAME\tSTATE\tVCPU\tMEMORY\tARCH")
		for _, g := range l.Items {
			fmt.Fprintf(w, "%s\t%s\t%s\t%d\t%s\t%s\n", g.UUID, g.Name, g.State, g.MaxCpu, humanKiB(g.MaxMem), dash(g.Arch))
		}
		_ = w.Flush()
	})
}

func (c *commands) guestShow(id string) int {
	path, err := c.resourcePath("/api/instance", id)
	if err != nil {
		return c.fail(err)
	}
	raw, err := c.client.Get(path + "?format=schema")
	if err != nil {
		return c.fail(err)
	}
	g := Item{}
	return c.print(raw, &g, func() {
		fmt.Printf("uuid     %s\n", g.UUID)
		fmt.Printf("name     %s\n", g.Name)
		fmt.Printf("state    %s\n", g.State)
		fmt.Printf("arch     %s\n", dash(g.Arch))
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
	disk := fs.String("disk", "1", "")
	store := fs.String("datastore", env("LIGHTSTAR_STORE", "datastore@01"), "")
	family := fs.String("family", "linux", "")
	arch := fs.String("arch", "", "x86_64 or aarch64")
	cpuMode := fs.String("cpu-mode", "host-passthrough", "")
	boot := fs.Bool("start", false, "")
	iso := fs.String("iso", "", "")
	diskSource := fs.String("disk-source", "", "")
	bridge := fs.String("bridge", "", "")
	template := fs.String("template", "", "")
	image := fs.String("image", "", "")
	clone := fs.String("clone", "linked", "")
	wait := fs.Bool("wait", false, "")
	cloudUser := fs.String("cloud-user", "", "")
	hostname := fs.String("hostname", "", "")
	userDataFile := fs.String("user-data", "", "")
	sshKeys := make([]string, 0, 2)
	fs.Func("ssh-key", "SSH public key or key file (repeatable)", func(value string) error {
		key := value
		if data, err := os.ReadFile(value); err == nil {
			key = strings.TrimSpace(string(data))
		}
		sshKeys = append(sshKeys, key)
		return nil
	})
	labels := map[string]string{}
	fs.Func("label", "instance label key=value", func(value string) error {
		key, val, ok := strings.Cut(value, "=")
		if !ok || key == "" {
			return fmt.Errorf("label must be key=value")
		}
		labels[key] = val
		return nil
	})
	if err := fs.Parse(args[1:]); err != nil || fs.NArg() != 0 {
		return 2
	}
	diskSize, diskUnit, validDisk := parseDiskSize(*disk)
	if !validDisk {
		return c.missing("--disk in MiB, GiB or TiB")
	}
	body := guestCreate{
		Name:      name,
		Family:    *family,
		Arch:      *arch,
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
	apiPath := "/api/instance"
	if len(sshKeys) > 0 || *cloudUser != "" || *hostname != "" || *userDataFile != "" {
		initCfg := &schema.CloudInit{User: *cloudUser, Hostname: *hostname, SSHKeys: sshKeys}
		if *userDataFile != "" {
			data, err := os.ReadFile(*userDataFile)
			if err != nil {
				return c.fail(err)
			}
			initCfg.UserData = string(data)
		}
		body.CloudInit = initCfg
	}
	if *template != "" || *image != "" {
		if *image != "" && (*template != "" || *diskSource != "" || *iso != "") {
			return c.missing("--image cannot be combined with --template, --disk-source or --iso")
		}
		body.Template = *template
		body.Image = *image
		body.Clone = *clone
		body.Labels = labels
		body.Disks = nil
		if *bridge != "" {
			body.Interfaces = []schema.Interface{{Source: *bridge}}
		}
		apiPath = "/api/v1/instance"
	} else {
		if *iso != "" {
			body.Disks = append(body.Disks, guestDisk{Source: *iso})
		}
		if *diskSource != "" {
			body.Disks = append(body.Disks, guestDisk{Source: *diskSource})
		} else if diskSize != "0" {
			body.Disks = append(body.Disks, guestDisk{Size: diskSize, SizeUnit: diskUnit})
		}
		if *bridge != "" {
			body.Interfaces = []schema.Interface{{Source: *bridge}}
		}
		if len(labels) > 0 {
			body.Labels = labels
			apiPath = "/api/v1/instance"
		}
	}
	raw, err := c.client.Post(apiPath, body)
	if err != nil {
		return c.fail(err)
	}
	g := Item{}
	if *wait {
		if err := json.Unmarshal(raw, &g); err != nil {
			return c.fail(err)
		}
		if code := c.guestWait([]string{g.UUID, "--timeout", "180"}); code != 0 {
			return code
		}
	}
	return c.print(raw, &g, func() {
		fmt.Printf("created  %s (%s)\n", g.Name, g.UUID)
	})
}

func (c *commands) guestAction(action, id string, args []string) int {
	force := action == "remove" && len(args) == 1 && (args[0] == "--force" || args[0] == "-force")
	if len(args) != 0 && !force {
		return c.missing("guest " + action + " <id|name>")
	}
	path, err := c.resourcePath("/api/instance", id)
	if err != nil {
		return c.fail(err)
	}
	switch action {
	case "shutdown", "reset", "suspend", "resume":
		return c.send("PUT", path+"/"+action, nil)
	case "start":
		raw, err := c.client.Put(path + "/start")
		if err != nil {
			return c.fail(err)
		}
		return c.actionResult(raw, "started", path)
	case "stop", "destroy":
		raw, err := c.client.Put(path + "/destroy")
		if err != nil {
			return c.fail(err)
		}
		return c.actionResult(raw, "stopped", path)
	case "remove":
		if force {
			if _, err := c.client.Put(path + "/destroy"); err != nil {
				fmt.Fprintf(os.Stderr, "starctl: stop before remove: %v\n", err)
			}
		}
		raw, err := c.client.Delete(path)
		if err != nil {
			return c.fail(err)
		}
		return c.actionResult(raw, "removed", path)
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
		fs := flag.NewFlagSet("datastore create", flag.ContinueOnError)
		typ := fs.String("type", "dir", "datastore type")
		host := fs.String("host", "", "NFS server")
		path := fs.String("path", "", "NFS export")
		if fs.Parse(args[2:]) != nil || fs.NArg() != 0 {
			return 2
		}
		body := schema.DataStore{Name: alias, Type: *typ}
		switch *typ {
		case "netfs", "nfs":
			if *host == "" || *path == "" {
				return c.missing("--host and --path for an NFS datastore")
			}
			body.Type = "netfs"
			body.NFS = &schema.NFS{Host: *host, Path: *path, Format: "nfs"}
		case "dir":
			if *host != "" || *path != "" {
				return c.missing("--type netfs with --host or --path")
			}
		default:
			return c.missing("--type dir or netfs")
		}
		raw, err := c.client.Post("/api/datastore", body)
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
		if len(args) != 2 {
			return c.missing("datastore remove <id|name>")
		}
		path, err := c.resourcePath("/api/datastore", args[1])
		if err != nil {
			return c.fail(err)
		}
		raw, err := c.client.Delete(path)
		if err != nil {
			return c.fail(err)
		}
		return c.actionResult(raw, "removed", path)
	default:
		return c.datastoreDetail(args)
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
		netmask := fs.String("netmask", "", "")
		dns := fs.String("dns", "", "")
		domain := fs.String("domain", "", "")
		var ranges []schema.Range
		fs.Var(&dhcpRanges{ranges: &ranges}, "dhcp-range", "DHCP start,end")
		if err := fs.Parse(args[2:]); err != nil || fs.NArg() != 0 {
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
		if len(ranges) > 0 && *address == "" {
			return c.missing("--address with --dhcp-range")
		}
		body := schema.Network{Name: name, Bridge: *bridge, Mode: *mode, Address: *address, Range: ranges, Domain: *domain}
		if *address != "" {
			if *netmask != "" {
				body.Netmask = *netmask
			} else {
				body.Prefix = *prefix
			}
		}
		if list := networkList(*dns); len(list) > 0 {
			body.DNS = list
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
		if len(args) != 2 {
			return c.missing("network remove <id|name>")
		}
		path, err := c.resourcePath("/api/network", args[1])
		if err != nil {
			return c.fail(err)
		}
		raw, err := c.client.Delete(path)
		if err != nil {
			return c.fail(err)
		}
		return c.actionResult(raw, "removed", path)
	default:
		return c.networkDetail(args)
	}
}

// ----------------------------------------------------------------- helpers --

// resolve turns a name into the uuid the API expects; a uuid passes through.
func (c *commands) resolve(path, id string) (string, error) {
	if parsed, err := uuid.FromString(id); err == nil && strings.EqualFold(parsed.String(), id) {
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
		if (it.Name == id || it.UUID == id) && it.UUID != "" {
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
