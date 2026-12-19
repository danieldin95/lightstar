package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/danieldin95/lightstar/pkg/schema"
)

// cluster is the CLI entry point of the multi-node MVP. Every command talks to
// the manager itself (/api/v1/nodes, /api/v1/cluster/*) with an administrator
// session or an admin token; the nodes stay the source of truth.
func (c *commands) cluster(args []string) int {
	if len(args) == 0 {
		return c.missing("cluster node|instances|instance|environments|environment|health ...")
	}
	switch args[0] {
	case "node":
		return c.clusterNode(args[1:])
	case "instances":
		return c.clusterInstances(args[1:])
	case "environments":
		return c.clusterEnvironments(args[1:])
	case "environment":
		return c.clusterEnvironment(args[1:])
	case "instance":
		return c.clusterInstance(args[1:])
	case "health":
		if len(args) != 1 {
			return c.missing("cluster health")
		}
		return c.clusterHealth()
	default:
		fmt.Fprintf(os.Stderr, "starctl: unknown cluster command %q\n", args[0])
		return 2
	}
}

func (c *commands) clusterNode(args []string) int {
	if len(args) == 0 {
		return c.missing("cluster node list|show|add|update|disable|enable|remove|probe|facts|drain|undrain|maintenance|quarantine|release ...")
	}
	action, rest := args[0], args[1:]
	switch action {
	case "list":
		if len(rest) != 0 {
			return c.missing("cluster node list")
		}
		return c.clusterNodeList()
	case "show":
		if len(rest) != 1 {
			return c.missing("cluster node show <name>")
		}
		return c.clusterNodeShow(rest[0])
	case "add":
		return c.clusterNodeAdd(rest)
	case "update":
		if len(rest) < 1 {
			return c.missing("cluster node update <name> [--url|--token|--auth|--insecure|--label|--role|--tenant|--capacity-*]")
		}
		return c.clusterNodeUpdate(rest[0], rest[1:])
	case "remove":
		if len(rest) < 1 {
			return c.missing("cluster node remove <name> [--force]")
		}
		return c.clusterNodeRemove(rest)
	case "disable":
		if len(rest) != 1 {
			return c.missing("cluster node disable <name>")
		}
		return c.clusterNodeToggle(rest[0], "disable")
	case "enable":
		if len(rest) != 1 {
			return c.missing("cluster node enable <name>")
		}
		return c.clusterNodeToggle(rest[0], "enable")
	case "drain", "undrain", "quarantine", "release":
		if len(rest) != 1 {
			return c.missing("cluster node " + action + " <name>")
		}
		return c.clusterNodeLifecycle(rest[0], action, nil)
	case "maintenance":
		return c.clusterNodeMaintenance(rest)
	case "probe":
		if len(rest) != 1 {
			return c.missing("cluster node probe <name>")
		}
		return c.clusterNodeProbe(rest[0])
	case "facts":
		if len(rest) != 1 {
			return c.missing("cluster node facts <name>")
		}
		return c.clusterNodeFacts(rest[0])
	default:
		fmt.Fprintf(os.Stderr, "starctl: unknown cluster node command %q\n", action)
		return 2
	}
}

// nodePath escapes a node name into its API path.
func nodePath(name string) string {
	return "/api/v1/nodes/" + url.PathEscape(name)
}

func (c *commands) clusterNodeList() int {
	raw, err := c.client.Get("/api/v1/nodes")
	if err != nil {
		return c.fail(err)
	}
	list := schema.ListNode{}
	return c.print(raw, &list, func() {
		w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(w, "NAME\tURL\tAUTH\tINSECURE\tSTATE\tLAST SEEN\tVERSION\tINSTANCES")
		for _, node := range list.Items {
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
				dash(node.Name), dash(node.URL), nodeAuthLabel(node), insecureLabel(node.Insecure),
				nodeLifecycleState(node), dash(node.Status.LastSeenAt), versionString(node.Version),
				instanceCounts(node.Instances))
		}
		_ = w.Flush()
	})
}

func (c *commands) clusterNodeShow(name string) int {
	raw, err := c.client.Get(nodePath(name))
	if err != nil {
		return c.fail(err)
	}
	node := schema.ClusterNode{}
	return c.print(raw, &node, func() { c.renderNode(node) })
}

func (c *commands) clusterNodeAdd(args []string) int {
	fs := flag.NewFlagSet("cluster node add", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	name := fs.String("name", "", "node name")
	nodeURL := fs.String("url", "", "node API URL")
	token := fs.String("token", "", "node service token (service_token auth)")
	auth := fs.String("auth", "", "credential type: service_token (default) or legacy_basic")
	username := fs.String("username", "", "legacy_basic user name")
	password := fs.String("password", "", "legacy_basic password")
	insecure := fs.Bool("insecure", false, "skip TLS verification for this node")
	labels := map[string]string{}
	fs.Func("label", "node label key=value (repeatable)", func(value string) error {
		key, val, ok := strings.Cut(value, "=")
		if !ok || strings.TrimSpace(key) == "" {
			return fmt.Errorf("label must be key=value")
		}
		labels[strings.TrimSpace(key)] = val
		return nil
	})
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		return 2
	}
	if *name == "" || *nodeURL == "" {
		return c.missing("cluster node add --name <name> --url <url> (--token <token> | --auth legacy_basic --username <user> --password <pass>)")
	}
	if err := validateNodeAuth(*auth); err != nil {
		return c.invalid(err)
	}
	body := schema.ClusterNode{Name: *name, URL: *nodeURL, Insecure: *insecure}
	if nodeAuthIsLegacy(*auth) {
		// Legacy 2.0.1 nodes use HTTP Basic and are read-only; there is no
		// service token to store.
		if *token != "" {
			return c.invalid(fmt.Errorf("--token cannot be combined with --auth legacy_basic"))
		}
		if *username == "" || *password == "" {
			return c.missing("cluster node add --auth legacy_basic --username <user> --password <pass>")
		}
		body.AuthType = schema.NodeAuthLegacyBasic
		body.Username = *username
		body.Password = *password
	} else {
		if *token == "" {
			return c.missing("cluster node add --token <token> (or --auth legacy_basic with --username/--password)")
		}
		if *auth != "" {
			body.AuthType = schema.NodeAuthServiceToken
		}
		body.Token = *token
	}
	if len(labels) > 0 {
		body.Labels = labels
	}
	raw, err := c.client.Post("/api/v1/nodes", body)
	if err != nil {
		return c.fail(err)
	}
	node := schema.ClusterNode{}
	return c.print(raw, &node, func() { c.renderNode(node) })
}

func (c *commands) clusterNodeUpdate(name string, args []string) int {
	fs := flag.NewFlagSet("cluster node update", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	nodeURL := fs.String("url", "", "new node API URL")
	token := fs.String("token", "", "new node service token")
	auth := fs.String("auth", "", "credential type: service_token or legacy_basic")
	username := fs.String("username", "", "legacy_basic user name")
	password := fs.String("password", "", "legacy_basic password (empty keeps the stored one)")
	insecure := fs.Bool("insecure", false, "skip TLS verification for this node (--insecure=false verifies)")
	role := fs.String("role", "", "node role advisory")
	tenant := fs.String("tenant", "", "node tenant advisory")
	capacityCPU := fs.Int("capacity-cpu", 0, "advertised vCPU capacity")
	capacityMem := fs.Uint64("capacity-mem", 0, "advertised memory capacity in MiB")
	capacityDisk := fs.Uint64("capacity-disk", 0, "advertised disk capacity in GiB")
	labels := map[string]string{}
	fs.Func("label", "node label key=value (repeatable)", func(value string) error {
		key, val, ok := strings.Cut(value, "=")
		if !ok || strings.TrimSpace(key) == "" {
			return fmt.Errorf("label must be key=value")
		}
		labels[strings.TrimSpace(key)] = val
		return nil
	})
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		return 2
	}
	// PATCH only sends the fields the caller actually set; an absent field
	// keeps the stored value on the manager (and insecure=false is sent
	// explicitly to turn TLS verification back on).
	changed := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { changed[f.Name] = true })
	if len(changed) == 0 {
		return c.missing("cluster node update <name> [--url <url>] [--token <token>] [--auth <type>] [--insecure] [--label k=v] [--role <role>] [--tenant <tenant>] [--capacity-cpu N] [--capacity-mem MiB] [--capacity-disk GiB]")
	}
	if err := validateNodeAuth(*auth); err != nil {
		return c.invalid(err)
	}
	if changed["url"] && strings.TrimSpace(*nodeURL) == "" {
		return c.invalid(fmt.Errorf("--url cannot be empty"))
	}
	if changed["token"] && strings.TrimSpace(*token) == "" {
		return c.invalid(fmt.Errorf("--token cannot be empty"))
	}
	if changed["capacity-cpu"] && *capacityCPU < 0 {
		return c.invalid(fmt.Errorf("--capacity-cpu must not be negative"))
	}
	body := map[string]interface{}{}
	if changed["url"] {
		body["url"] = strings.TrimSpace(*nodeURL)
	}
	if changed["token"] {
		body["token"] = strings.TrimSpace(*token)
	}
	if changed["auth"] {
		body["authType"] = strings.TrimSpace(*auth)
	}
	if changed["username"] && *username != "" {
		body["username"] = *username
	}
	if changed["password"] && *password != "" {
		body["password"] = *password
	}
	if changed["insecure"] {
		body["insecure"] = *insecure
	}
	if changed["role"] && *role != "" {
		body["role"] = *role
	}
	if changed["tenant"] && *tenant != "" {
		body["tenant"] = *tenant
	}
	capacity := map[string]interface{}{}
	if changed["capacity-cpu"] {
		capacity["cpu"] = *capacityCPU
	}
	if changed["capacity-mem"] {
		capacity["memMiB"] = *capacityMem
	}
	if changed["capacity-disk"] {
		capacity["diskGiB"] = *capacityDisk
	}
	if len(capacity) > 0 {
		body["capacity"] = capacity
	}
	if changed["label"] {
		body["labels"] = labels
	}
	raw, err := c.patchJSON(nodePath(name), body)
	if err != nil {
		return c.fail(err)
	}
	node := schema.ClusterNode{}
	return c.print(raw, &node, func() { c.renderNode(node) })
}

// patchJSON sends a JSON PATCH; Client only exposes the verb helpers it needs,
// so PATCH goes through the shared call path.
func (c *commands) patchJSON(path string, body interface{}) ([]byte, error) {
	return c.client.call(http.MethodPatch, path, body)
}

func (c *commands) clusterNodeRemove(args []string) int {
	fs := flag.NewFlagSet("cluster node remove", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	force := fs.Bool("force", false, "unregister even when the node still reports instances")
	if err := fs.Parse(args[1:]); err != nil || fs.NArg() != 0 {
		return 2
	}
	path := nodePath(args[0])
	if *force {
		path += "?force=true"
	}
	raw, err := c.client.Delete(path)
	if err != nil {
		return c.fail(err)
	}
	return c.actionResult(raw, "removed", path)
}

func (c *commands) clusterNodeToggle(name, action string) int {
	path := nodePath(name) + "/" + action
	raw, err := c.client.Post(path, nil)
	if err != nil {
		return c.fail(err)
	}
	node := schema.ClusterNode{}
	return c.print(raw, &node, func() { c.renderNode(node) })
}

// clusterNodeLifecycle runs the idempotent lifecycle actions: drain, undrain,
// quarantine and release. Maintenance carries its own enabled flag.
func (c *commands) clusterNodeLifecycle(name, action string, body interface{}) int {
	path := nodePath(name) + "/" + action
	raw, err := c.client.Post(path, body)
	if err != nil {
		return c.fail(err)
	}
	done := map[string]string{
		"drain":       "drained",
		"undrain":     "undrained",
		"maintenance": "maintenance updated",
		"quarantine":  "quarantined",
		"release":     "released",
	}[action]
	return c.printNodeResult(raw, done, name)
}

func (c *commands) clusterNodeMaintenance(args []string) int {
	if len(args) < 1 {
		return c.missing("cluster node maintenance <name> --enabled=true|false")
	}
	name := args[0]
	fs := flag.NewFlagSet("cluster node maintenance", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	enabled := fs.Bool("enabled", false, "enter (true) or exit (false) maintenance")
	if err := fs.Parse(args[1:]); err != nil {
		return 2
	}
	if fs.NArg() != 0 {
		return c.missing("cluster node maintenance <name> --enabled=true|false")
	}
	set := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "enabled" {
			set = true
		}
	})
	if !set {
		return c.missing("cluster node maintenance <name> --enabled=true|false")
	}
	return c.clusterNodeLifecycle(name, "maintenance", map[string]bool{"enabled": *enabled})
}

func (c *commands) clusterNodeProbe(name string) int {
	raw, err := c.client.Post(nodePath(name)+"/probe", nil)
	if err != nil {
		return c.fail(err)
	}
	node := schema.ClusterNode{}
	return c.print(raw, &node, func() { c.renderNode(node) })
}

func (c *commands) clusterNodeFacts(name string) int {
	raw, err := c.client.Get(nodePath(name) + "/facts")
	if err != nil {
		return c.fail(err)
	}
	facts := schema.NodeFacts{}
	return c.print(raw, &facts, func() { c.renderFacts(facts) })
}

func (c *commands) clusterInstances(args []string) int {
	fs := flag.NewFlagSet("cluster instances", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	node := fs.String("node", "", "limit the view to one node")
	limit := fs.Int("limit", 0, "page size")
	offset := fs.Int("offset", 0, "page offset")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 0 {
		return c.missing("cluster instances [--node <name>] [--limit N] [--offset N]")
	}
	query := url.Values{}
	if *node != "" {
		query.Set("node", *node)
	}
	if *limit > 0 {
		query.Set("limit", strconv.Itoa(*limit))
	}
	if *offset > 0 {
		query.Set("offset", strconv.Itoa(*offset))
	}
	path := "/api/v1/cluster/instances"
	if encoded := query.Encode(); encoded != "" {
		path += "?" + encoded
	}
	raw, err := c.client.Get(path)
	if err != nil {
		return c.fail(err)
	}
	list := schema.ListClusterInstance{}
	return c.print(raw, &list, func() {
		w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(w, "NODE\tNAME\tSTATE\tVCPU\tMEMORY\tOWNER\tARCH")
		for _, item := range list.Items {
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
				dash(item.Node), dash(item.Name), dash(item.State),
				positiveOrDash(int(item.MaxCpu)), humanKiB(item.MaxMem), dash(item.Owner), dash(item.Arch))
		}
		_ = w.Flush()
		// A partial answer is a normal outcome when a node is down, so make the
		// per-node failures visible instead of silently shrinking the table.
		c.renderPartial(list.Metadata, list.Errors)
	})
}

// clusterEnvironments lists the automation environments aggregated across the
// reachable nodes.
func (c *commands) clusterEnvironments(args []string) int {
	fs := flag.NewFlagSet("cluster environments", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	node := fs.String("node", "", "limit the view to one node")
	limit := fs.Int("limit", 0, "page size")
	offset := fs.Int("offset", 0, "page offset")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 0 {
		return c.missing("cluster environments [--node <name>] [--limit N] [--offset N]")
	}
	query := url.Values{}
	if *node != "" {
		query.Set("node", *node)
	}
	if *limit > 0 {
		query.Set("limit", strconv.Itoa(*limit))
	}
	if *offset > 0 {
		query.Set("offset", strconv.Itoa(*offset))
	}
	path := "/api/v1/cluster/environments"
	if encoded := query.Encode(); encoded != "" {
		path += "?" + encoded
	}
	raw, err := c.client.Get(path)
	if err != nil {
		return c.fail(err)
	}
	list := schema.ListClusterEnvironment{}
	return c.print(raw, &list, func() {
		w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(w, "NAME\tNODE\tOWNER\tINSTANCE")
		for _, item := range list.Items {
			instance := item.InstanceName
			if instance == "" {
				instance = item.Instance
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\n",
				dash(item.Name), dash(item.Node), dash(item.Owner), dash(instance))
		}
		_ = w.Flush()
		c.renderPartial(list.Metadata, list.Errors)
	})
}

// ------------------------------------------------------------- environment --

// clusterEnvironment is the manager-owned automation environment API group.
// The legacy "cluster environments" command lists the aggregated node-local
// view; this group creates records in the manager store and queues a cluster
// task (ct-) that performs placement and creation on the target node.
func (c *commands) clusterEnvironment(args []string) int {
	if len(args) == 0 {
		return c.missing("cluster environment create|list|show|delete|clone ...")
	}
	action, rest := args[0], args[1:]
	switch action {
	case "create":
		return c.clusterEnvironmentCreate(rest)
	case "list":
		return c.clusterEnvironmentList(rest)
	case "show":
		return c.clusterEnvironmentShow(rest)
	case "delete":
		return c.clusterEnvironmentDelete(rest)
	case "clone":
		return c.clusterEnvironmentClone(rest)
	default:
		fmt.Fprintf(os.Stderr, "starctl: unknown cluster environment command %q\n", action)
		return 2
	}
}

// clusterEnvironmentProject mirrors schema.EnvironmentProject. The CLI keeps
// its own copy of the environment wire types so it does not race the manager
// when the schema grows new optional fields.
type clusterEnvironmentProject struct {
	URL        string `json:"url"`
	Ref        string `json:"ref"`
	Path       string `json:"path"`
	PostCreate string `json:"postCreate"`
	Auth       struct {
		Type      string `json:"type"`
		SecretRef string `json:"secretRef"`
	} `json:"auth"`
}

// clusterEnvironmentMember is one placed member of a managed environment.
type clusterEnvironmentMember struct {
	IP           string `json:"ip"`
	Name         string `json:"name"`
	Node         string `json:"node"`
	Template     string `json:"template"`
	Image        string `json:"image"`
	Clone        string `json:"clone"`
	Instance     string `json:"instance"`
	InstanceName string `json:"instanceName"`
	State        string `json:"state"`
	Error        string `json:"error"`
}

// clusterEnvironmentItem is the managed record returned by
// GET /api/v1/cluster/environments[/{name}] and by the aggregated list.
type clusterEnvironmentItem struct {
	Networks []struct {
		Name   string `json:"name"`
		Prefix string `json:"prefix"`
		VNI    int    `json:"vni"`
		MTU    int    `json:"mtu"`
	} `json:"networks"`
	Node         string                     `json:"node"`
	Name         string                     `json:"name"`
	Owner        string                     `json:"owner"`
	Template     string                     `json:"template"`
	Image        string                     `json:"image"`
	Clone        string                     `json:"clone"`
	Project      clusterEnvironmentProject  `json:"project"`
	Instance     string                     `json:"instance"`
	InstanceName string                     `json:"instanceName"`
	CreatedAt    string                     `json:"createdAt"`
	Managed      bool                       `json:"managed"`
	State        string                     `json:"state"`
	TaskID       string                     `json:"taskId"`
	Error        string                     `json:"error"`
	Members      []clusterEnvironmentMember `json:"members"`
}

// clusterEnvironmentList is the aggregated list envelope.
type clusterEnvironmentList struct {
	Items    []clusterEnvironmentItem `json:"items"`
	Metadata schema.ClusterMeta       `json:"metadata"`
	Errors   []schema.ClusterError    `json:"errors,omitempty"`
}

// clusterEnvironmentTask is either the 202 accepted answer (taskId/name/state)
// or one cluster task from GET /api/v1/cluster/tasks.
type clusterEnvironmentTask struct {
	ID         string `json:"id"`
	TaskID     string `json:"taskId"`
	Op         string `json:"op"`
	Target     string `json:"target"`
	Stage      string `json:"stage"`
	State      string `json:"state"`
	Progress   int    `json:"progress"`
	Error      string `json:"error"`
	ErrorCode  string `json:"errorCode"`
	CreatedAt  string `json:"createdAt"`
	StartedAt  string `json:"startedAt"`
	FinishedAt string `json:"finishedAt"`
}

func (t clusterEnvironmentTask) id() string {
	if t.TaskID != "" {
		return t.TaskID
	}
	return t.ID
}

// clusterEnvironmentCreate creates one environment and prints the cluster task
// id. node is optional: without it the manager places the environment on a
// ready node that owns the template.
func (c *commands) clusterEnvironmentCreate(args []string) int {
	fs := flag.NewFlagSet("cluster environment create", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	name := fs.String("name", "", "environment name")
	node := fs.String("node", "", "target node (default: manager placement)")
	vxlan := fs.String("vxlan", "", "shared VXLAN subnet (IPv4 CIDR)")
	var members []map[string]string
	addInstance := func(value string) error {
		name, node, explicit := strings.Cut(strings.TrimSpace(value), "@")
		if name == "" || (explicit && (node == "" || strings.Contains(node, "@"))) {
			return fmt.Errorf("expected name[@node]")
		}
		m := map[string]string{"name": name}
		if explicit {
			m["node"] = node
		}
		members = append(members, m)
		return nil
	}
	fs.Func("instance", "instance name[@node] (repeatable, replaces the implicit instance)", addInstance)
	// Retained as a compatibility alias for scripts written before the
	// environment terminology switched from member to instance.
	fs.Func("member", "deprecated alias for --instance", addInstance)
	templateName := fs.String("template", "", "guest template")
	image := fs.String("image", "", "library image (legacy alternative to --template)")
	clone := fs.String("clone", "", "clone mode: linked or full")
	projectURL := fs.String("project-url", "", "git project URL")
	projectRef := fs.String("project-ref", "", "git ref")
	projectPath := fs.String("project-path", "", "path inside the guest")
	postCreate := fs.String("post-create", "", "post-create commands run in the project")
	secretRef := fs.String("secret", "", "deploy key (secret) name")
	cpu := fs.Uint("cpu", 0, "vCPU resource hint")
	mem := fs.Uint("mem", 0, "memory resource hint in MiB")
	sshKeys := make([]string, 0, 2)
	fs.Func("ssh-key", "SSH public key or key file (repeatable)", func(value string) error {
		key := value
		if data, err := os.ReadFile(value); err == nil {
			key = strings.TrimSpace(string(data))
		}
		sshKeys = append(sshKeys, key)
		return nil
	})
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 0 {
		return c.missing("cluster environment create --name <name> --project-url <url> ...")
	}
	if strings.TrimSpace(*name) == "" {
		return c.missing("cluster environment create --name <name> ...")
	}
	if strings.TrimSpace(*projectURL) == "" {
		return c.missing("cluster environment create --name <name> --project-url <url>")
	}
	if strings.TrimSpace(*templateName) == "" && strings.TrimSpace(*image) == "" {
		return c.missing("cluster environment create --name <name> --template <template> (or --image <image>)")
	}
	if err := validateCloneMode(*clone); err != nil {
		return c.invalid(err)
	}
	project := map[string]interface{}{"url": strings.TrimSpace(*projectURL)}
	if strings.TrimSpace(*projectRef) != "" {
		project["ref"] = strings.TrimSpace(*projectRef)
	}
	if strings.TrimSpace(*projectPath) != "" {
		project["path"] = strings.TrimSpace(*projectPath)
	}
	if strings.TrimSpace(*postCreate) != "" {
		project["postCreate"] = *postCreate
	}
	if strings.TrimSpace(*secretRef) != "" {
		project["auth"] = map[string]string{
			"type": "ssh_deploy_key", "secretRef": strings.TrimSpace(*secretRef),
		}
	}
	body := map[string]interface{}{
		"name":    strings.TrimSpace(*name),
		"project": project,
	}
	if len(members) > 0 {
		body["members"] = members
	}
	if prefix := strings.TrimSpace(*vxlan); prefix != "" {
		body["networks"] = []map[string]string{{"name": "lab", "provider": "vxlan-mesh", "prefix": prefix}}
	}
	if strings.TrimSpace(*node) != "" {
		body["node"] = strings.TrimSpace(*node)
	}
	if strings.TrimSpace(*templateName) != "" {
		body["template"] = strings.TrimSpace(*templateName)
	} else {
		body["image"] = strings.TrimSpace(*image)
	}
	if *clone != "" {
		body["clone"] = strings.TrimSpace(*clone)
	}
	if len(sshKeys) > 0 {
		body["sshKeys"] = sshKeys
	}
	resources := map[string]interface{}{}
	if *cpu > 0 {
		resources["cpu"] = *cpu
	}
	if *mem > 0 {
		resources["mem"] = *mem
	}
	if len(resources) > 0 {
		body["resources"] = resources
	}
	raw, err := c.client.Post("/api/v1/cluster/environments", body)
	if err != nil {
		return c.fail(err)
	}
	task := clusterEnvironmentTask{}
	return c.print(raw, &task, func() {
		fmt.Printf("environment %s queued\n", strings.TrimSpace(*name))
		fmt.Printf("task         %s\n", dash(task.id()))
		fmt.Printf("state        %s\n", dash(task.State))
	})
}

func (c *commands) clusterEnvironmentList(args []string) int {
	fs := flag.NewFlagSet("cluster environment list", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	node := fs.String("node", "", "limit the view to one node")
	limit := fs.Int("limit", 0, "page size")
	offset := fs.Int("offset", 0, "page offset")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 0 {
		return c.missing("cluster environment list [--node <name>] [--limit N] [--offset N]")
	}
	query := url.Values{}
	if *node != "" {
		query.Set("node", *node)
	}
	if *limit > 0 {
		query.Set("limit", strconv.Itoa(*limit))
	}
	if *offset > 0 {
		query.Set("offset", strconv.Itoa(*offset))
	}
	path := "/api/v1/cluster/environments"
	if encoded := query.Encode(); encoded != "" {
		path += "?" + encoded
	}
	raw, err := c.client.Get(path)
	if err != nil {
		return c.fail(err)
	}
	list := clusterEnvironmentList{}
	return c.print(raw, &list, func() {
		w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(w, "NAME\tNODE\tSTATE\tTASK\tOWNER\tTEMPLATE\tINSTANCE")
		for _, item := range list.Items {
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
				dash(item.Name), dash(environmentNode(item)), dash(environmentState(item)),
				dash(item.TaskID), dash(item.Owner), dash(environmentTemplate(item)),
				dash(environmentInstance(item)))
		}
		_ = w.Flush()
		c.renderPartial(list.Metadata, list.Errors)
	})
}

func (c *commands) clusterEnvironmentShow(args []string) int {
	fs := flag.NewFlagSet("cluster environment show", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	nameFlag := fs.String("name", "", "environment name")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	name := strings.TrimSpace(*nameFlag)
	if name == "" && fs.NArg() == 1 {
		name = fs.Arg(0)
	} else if fs.NArg() != 0 {
		return c.missing("cluster environment show <name>")
	}
	if name == "" {
		return c.missing("cluster environment show <name>")
	}
	raw, err := c.client.Get("/api/v1/cluster/environments/" + url.PathEscape(name))
	if err != nil {
		return c.fail(err)
	}
	item := clusterEnvironmentItem{}
	return c.print(raw, &item, func() { c.renderClusterEnvironment(item) })
}

func (c *commands) clusterEnvironmentDelete(args []string) int {
	fs := flag.NewFlagSet("cluster environment delete", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	nameFlag := fs.String("name", "", "environment name")
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		*nameFlag = args[0]
		args = args[1:]
	}
	if err := fs.Parse(args); err != nil {
		return 2
	}
	name := strings.TrimSpace(*nameFlag)
	if name == "" && fs.NArg() == 1 {
		name = fs.Arg(0)
	} else if fs.NArg() != 0 {
		return c.missing("cluster environment delete <name>")
	}
	if name == "" {
		return c.missing("cluster environment delete <name>")
	}
	path := "/api/v1/cluster/environments/" + url.PathEscape(name)
	raw, err := c.client.Delete(path)
	if err != nil {
		return c.fail(err)
	}
	return c.actionResult(raw, "deleted", path)
}

// clusterEnvironmentClone copies an environment definition into a new task.
// Both "clone <source> --name <new>" and "clone --name <new> <source>" work.
func (c *commands) clusterEnvironmentClone(args []string) int {
	var source string
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		source = args[0]
		args = args[1:]
	}
	fs := flag.NewFlagSet("cluster environment clone", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	newName := fs.String("name", "", "new environment name")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if source == "" && fs.NArg() == 1 {
		source = fs.Arg(0)
	} else if fs.NArg() != 0 {
		return c.missing("cluster environment clone <source> --name <new-name>")
	}
	if strings.TrimSpace(source) == "" || strings.TrimSpace(*newName) == "" {
		return c.missing("cluster environment clone <source> --name <new-name>")
	}
	raw, err := c.client.Post(
		"/api/v1/cluster/environments/"+url.PathEscape(source)+"/clone",
		map[string]string{"name": strings.TrimSpace(*newName)})
	if err != nil {
		return c.fail(err)
	}
	task := clusterEnvironmentTask{}
	return c.print(raw, &task, func() {
		fmt.Printf("environment %s cloned to %s\n", source, strings.TrimSpace(*newName))
		fmt.Printf("task         %s\n", dash(task.id()))
		fmt.Printf("state        %s\n", dash(task.State))
	})
}

// ------------------------------------------------------------------ render --

// environmentNode includes all participating nodes for a multi-node environment.
func environmentNode(item clusterEnvironmentItem) string {
	if len(item.Networks) == 0 && item.Node != "" {
		return item.Node
	}
	nodes := make([]string, 0, len(item.Members))
	seen := map[string]bool{}
	for _, member := range item.Members {
		if member.Node == "" || seen[member.Node] {
			continue
		}
		seen[member.Node] = true
		nodes = append(nodes, member.Node)
	}
	return strings.Join(nodes, ",")
}

// environmentState falls back to the first member state while a managed record
// carries only per-member states.
func environmentState(item clusterEnvironmentItem) string {
	if item.State != "" {
		return item.State
	}
	for _, member := range item.Members {
		if member.State != "" {
			return member.State
		}
	}
	return ""
}

func environmentTemplate(item clusterEnvironmentItem) string {
	if item.Template != "" {
		return item.Template
	}
	if item.Image != "" {
		return item.Image
	}
	for _, member := range item.Members {
		if member.Template != "" {
			return member.Template
		}
		if member.Image != "" {
			return member.Image
		}
	}
	return ""
}

func environmentInstance(item clusterEnvironmentItem) string {
	if item.InstanceName != "" {
		return item.InstanceName
	}
	if item.Instance != "" {
		return item.Instance
	}
	for _, member := range item.Members {
		if member.InstanceName != "" {
			return member.InstanceName
		}
		if member.Instance != "" {
			return member.Instance
		}
	}
	return ""
}

func environmentMemberInstance(member clusterEnvironmentMember) string {
	if member.InstanceName != "" {
		return member.InstanceName
	}
	return member.Instance
}

func (c *commands) renderClusterEnvironment(item clusterEnvironmentItem) {
	project := item.Project
	fmt.Printf("name         %s\n", dash(item.Name))
	fmt.Printf("state        %s\n", dash(environmentState(item)))
	fmt.Printf("task         %s\n", dash(item.TaskID))
	fmt.Printf("owner        %s\n", dash(item.Owner))
	fmt.Printf("node         %s\n", dash(environmentNode(item)))
	fmt.Printf("template     %s\n", dash(item.Template))
	if item.Image != "" {
		fmt.Printf("image        %s\n", dash(item.Image))
	}
	fmt.Printf("clone        %s\n", dash(item.Clone))
	fmt.Printf("project url  %s\n", dash(project.URL))
	fmt.Printf("project ref  %s\n", dash(project.Ref))
	fmt.Printf("project path %s\n", dash(project.Path))
	if project.Auth.SecretRef != "" {
		fmt.Printf("deploy key   %s\n", dash(project.Auth.SecretRef))
	}
	if project.PostCreate != "" {
		// Keep a multi-line postCreate readable in the key/value block.
		fmt.Printf("post create  %s\n", strings.ReplaceAll(project.PostCreate, "\n", "\n             "))
	}
	fmt.Printf("instance     %s\n", dash(environmentInstance(item)))
	if item.Error != "" {
		fmt.Printf("error        %s\n", item.Error)
	}
	fmt.Printf("created      %s\n", dash(item.CreatedAt))
	for _, n := range item.Networks {
		fmt.Printf("network      %s  %s  VNI %d  MTU %d\n", n.Name, n.Prefix, n.VNI, n.MTU)
	}
	if len(item.Members) == 0 {
		return
	}
	fmt.Println()
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "INSTANCE\tNODE\tTEMPLATE\tSTATE\tGUEST\tPRIVATE-IP")
	for _, member := range item.Members {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n",
			dash(member.Name), dash(member.Node),
			dash(firstNonEmpty(member.Template, member.Image)),
			dash(member.State), dash(environmentMemberInstance(member)), dash(member.IP))
	}
	_ = w.Flush()
	for _, member := range item.Members {
		if member.Error != "" {
			fmt.Printf("%s error: %s\n", dash(member.Name), member.Error)
		}
	}
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

// validateCloneMode accepts the two modes schema.Environment documents.
func validateCloneMode(mode string) error {
	switch strings.TrimSpace(mode) {
	case "", "linked", "full":
		return nil
	}
	return fmt.Errorf("--clone must be linked or full")
}

// clusterInstance resolves one guest. The manager resolves the UUID across
// nodes unless --node pins the lookup; names are node-scoped and need --node.
func (c *commands) clusterInstance(args []string) int {
	if len(args) == 0 {
		return c.missing("cluster instance get <uuid> [--node <name>]")
	}
	action, rest := args[0], args[1:]
	switch action {
	case "get":
		if len(rest) < 1 {
			return c.missing("cluster instance get <uuid> [--node <name>]")
		}
		return c.clusterInstanceGet(rest[0], rest[1:])
	case "by-name":
		if len(rest) < 1 {
			return c.missing("cluster instance by-name <name> --node <name>")
		}
		return c.clusterInstanceByName(rest[0], rest[1:])
	default:
		fmt.Fprintf(os.Stderr, "starctl: unknown cluster instance command %q\n", action)
		return 2
	}
}

func (c *commands) clusterInstanceGet(uuid string, args []string) int {
	fs := flag.NewFlagSet("cluster instance get", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	node := fs.String("node", "", "pin the lookup to one node")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 0 {
		return c.missing("cluster instance get <uuid> [--node <name>]")
	}
	path := "/api/v1/cluster/instances/" + url.PathEscape(uuid)
	if *node != "" {
		path += "?node=" + url.QueryEscape(*node)
	}
	raw, err := c.client.Get(path)
	if err != nil {
		return c.fail(err)
	}
	return c.renderInstanceResponse(raw)
}

func (c *commands) clusterInstanceByName(name string, args []string) int {
	fs := flag.NewFlagSet("cluster instance by-name", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	node := fs.String("node", "", "node that owns the guest (required)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 0 || *node == "" {
		return c.missing("cluster instance by-name <name> --node <name>")
	}
	path := "/api/v1/cluster/instances/by-name/" + url.PathEscape(name) +
		"?node=" + url.QueryEscape(*node)
	raw, err := c.client.Get(path)
	if err != nil {
		return c.fail(err)
	}
	return c.renderInstanceResponse(raw)
}

func (c *commands) renderInstanceResponse(raw []byte) int {
	item := schema.ClusterInstance{}
	return c.print(raw, &item, func() { c.renderInstance(item) })
}

func (c *commands) clusterHealth() int {
	raw, err := c.client.Get("/api/v1/cluster/health")
	if err != nil {
		return c.fail(err)
	}
	health := schema.ClusterHealth{}
	return c.print(raw, &health, func() {
		w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(w, "NAME\tSTATE\tLAST SEEN\tFAILURES\tVERSION\tINSTANCES")
		for _, node := range health.Nodes {
			fmt.Fprintf(w, "%s\t%s\t%s\t%d\t%s\t%s\n",
				dash(node.Name), dash(node.Status.State), dash(node.Status.LastSeenAt),
				node.Status.ConsecutiveFailures, versionString(node.Version),
				instanceCounts(node.Instances))
		}
		_ = w.Flush()
		if health.GeneratedAt != "" {
			fmt.Printf("\ngenerated  %s\n", health.GeneratedAt)
		}
	})
}

// ------------------------------------------------------------------ render --

func (c *commands) renderNode(node schema.ClusterNode) {
	fmt.Printf("name         %s\n", dash(node.Name))
	fmt.Printf("url          %s\n", dash(node.URL))
	fmt.Printf("auth         %s\n", nodeAuthLabel(node))
	fmt.Printf("insecure     %s\n", insecureLabel(node.Insecure))
	fmt.Printf("state        %s\n", dash(nodeLifecycleState(node)))
	fmt.Printf("disabled     %t\n", node.Disabled)
	fmt.Printf("last seen    %s\n", dash(node.Status.LastSeenAt))
	fmt.Printf("failures     %d\n", node.Status.ConsecutiveFailures)
	fmt.Printf("message      %s\n", dash(node.Status.Message))
	fmt.Printf("version      %s\n", versionString(node.Version))
	fmt.Printf("role         %s\n", dash(node.Role))
	fmt.Printf("tenant       %s\n", dash(node.Tenant))
	fmt.Printf("capacity     %s\n", capacitySummary(node.Capacity))
	fmt.Printf("reserved     %s\n", capacitySummary(node.Reserved))
	fmt.Printf("capabilities %s\n", joinOrDash(node.Capabilities))
	fmt.Printf("instances    %s\n", instanceDetail(node.Instances))
	fmt.Printf("labels       %s\n", labelPairs(node.Labels))
	fmt.Printf("token id     %s\n", dash(node.TokenID))
	fmt.Printf("created      %s\n", dash(node.CreatedAt))
	fmt.Printf("updated      %s\n", dash(node.UpdatedAt))
}

func (c *commands) renderInstance(item schema.ClusterInstance) {
	fmt.Printf("node         %s\n", dash(item.Node))
	fmt.Printf("uuid         %s\n", dash(item.UUID))
	fmt.Printf("name         %s\n", dash(item.Name))
	fmt.Printf("state        %s\n", dash(item.State))
	fmt.Printf("arch         %s\n", dash(item.Arch))
	fmt.Printf("vcpu         %s\n", positiveOrDash(int(item.MaxCpu)))
	fmt.Printf("memory       %s\n", humanKiB(item.MaxMem))
	fmt.Printf("family       %s\n", dash(item.Family))
	fmt.Printf("datastore    %s\n", dash(item.DataStore))
	if len(item.Interfaces) > 0 {
		fmt.Printf("network      %s\n", interfaceSummary(item.Interfaces))
	}
	fmt.Printf("owner        %s\n", dash(item.Owner))
	fmt.Printf("autostart    %t\n", item.Auto)
	fmt.Printf("created      %s\n", dash(item.CreatedAt))
}

// renderPartial prints the per-node failures of an aggregated read. A partial
// answer is normal when a node is down, so it must stay visible instead of
// silently shrinking the table.
func (c *commands) renderPartial(meta schema.ClusterMeta, errors []schema.ClusterError) {
	if !meta.Partial {
		return
	}
	fmt.Println()
	fmt.Println("partial  true")
	for _, item := range meta.Nodes {
		if item.Result == "ok" || item.Result == "" {
			continue
		}
		fmt.Printf("%-8s %s (%dms)\n", item.Node, dash(item.Error), item.LatencyMs)
	}
	for _, item := range errors {
		fmt.Printf("%-8s %s: %s (retryable=%v)\n", item.Node, item.Code, item.Message, item.Retryable)
	}
}

func (c *commands) renderFacts(facts schema.NodeFacts) {
	fmt.Printf("node          %s\n", dash(facts.Node))
	fmt.Printf("node id       %s\n", dash(facts.NodeID))
	fmt.Printf("schema        %s\n", dash(facts.Schema))
	fmt.Printf("collected     %s\n", dash(facts.CollectedAt))
	fmt.Printf("version       %s\n", versionString(facts.Version))
	fmt.Printf("capabilities  %s\n", joinOrDash(facts.Capabilities))
	fmt.Printf("arch          %s\n", dash(facts.CPU.Arch))
	fmt.Printf("cpu           %d sockets, %d cores, load %.2f, util %.1f%%\n",
		facts.CPU.Sockets, facts.CPU.Cores, facts.CPU.Load1, facts.CPU.UtilPercent)
	fmt.Printf("memory        %d MiB total, %d MiB free\n", facts.Memory.TotalMiB, facts.Memory.FreeMiB)
	fmt.Printf("storage       %s\n", storageSummary(facts.Storage))
	fmt.Printf("instances     %s\n", instanceDetail(&facts.Instances))
	fmt.Printf("status        %s\n", dash(facts.Status.State))
	fmt.Printf("labels        %s\n", labelPairs(facts.Labels))
}

// ----------------------------------------------------------------- helpers --

// invalid reports a usage error the same way missing does, so flag mistakes
// stay distinguishable from API failures (exit 2 vs 1).
func (c *commands) invalid(err error) int {
	fmt.Fprintf(os.Stderr, "starctl: %v\n", err)
	return 2
}

func validateNodeAuth(auth string) error {
	switch strings.TrimSpace(auth) {
	case "", schema.NodeAuthServiceToken, schema.NodeAuthLegacyBasic:
		return nil
	}
	return fmt.Errorf("--auth must be %q or %q", schema.NodeAuthServiceToken, schema.NodeAuthLegacyBasic)
}

func nodeAuthIsLegacy(auth string) bool {
	return strings.TrimSpace(auth) == schema.NodeAuthLegacyBasic
}

// nodeAuthLabel is the compact table form: "service" or "legacy". The manager
// persists authType for every remote node; the fallback covers older registries
// where only the legacy flag exists.
func nodeAuthLabel(node schema.ClusterNode) string {
	if node.AuthType == schema.NodeAuthLegacyBasic || node.Legacy {
		return "legacy"
	}
	return "service"
}

func insecureLabel(insecure bool) string {
	if insecure {
		return "yes"
	}
	return "-"
}

// nodeLifecycleState prefers the manager-side lifecycle flags over the probe
// state so a draining/maintenance/quarantined node is unmistakable.
func nodeLifecycleState(node schema.ClusterNode) string {
	switch {
	case node.Status.Quarantined:
		return schema.NodeStateQuarantined
	case node.Status.Maintenance:
		return schema.NodeStateMaintenance
	case node.Status.Drain:
		return schema.NodeStateDraining
	}
	if node.Status.State != "" {
		return node.Status.State
	}
	return "unknown"
}

func capacitySummary(capacity schema.NodeCapacity) string {
	if capacity == (schema.NodeCapacity{}) {
		return "-"
	}
	return fmt.Sprintf("%d vCPU, %d MiB, %d GiB",
		capacity.CPU, capacity.MemMiB, capacity.DiskGiB)
}

func interfaceSummary(items []schema.Interface) string {
	parts := make([]string, 0, len(items))
	for _, item := range items {
		value := item.Source
		if value == "" {
			value = item.Network
		}
		if value == "" {
			value = item.Name
		}
		address := item.Address
		if address == "" {
			address = item.IpAddr
		}
		if address != "" {
			value += " (" + address + ")"
		}
		parts = append(parts, value)
	}
	if len(parts) == 0 {
		return "-"
	}
	return strings.Join(parts, ", ")
}

// printNodeResult renders a lifecycle mutation. The manager normally answers
// with the updated node; a plain {"code":0} success message is accepted too.
func (c *commands) printNodeResult(raw []byte, done, name string) int {
	if c.json {
		fmt.Println(string(raw))
		return 0
	}
	node := schema.ClusterNode{}
	if err := json.Unmarshal(raw, &node); err == nil && node.Name != "" {
		c.renderNode(node)
		return 0
	}
	fmt.Printf("%s %s\n", done, name)
	return 0
}

// dash renders a missing string field the way the table contract wants it.
func dash(value string) string {
	if strings.TrimSpace(value) == "" {
		return "-"
	}
	return value
}

func joinOrDash(values []string) string {
	if len(values) == 0 {
		return "-"
	}
	return strings.Join(values, ",")
}

func labelPairs(labels map[string]string) string {
	if len(labels) == 0 {
		return "-"
	}
	keys := make([]string, 0, len(labels))
	for key := range labels {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	pairs := make([]string, 0, len(keys))
	for _, key := range keys {
		pairs = append(pairs, key+"="+labels[key])
	}
	return strings.Join(pairs, ",")
}

func versionString(v schema.Version) string {
	if v.Version == "" {
		return "-"
	}
	if v.CommitShort != "" {
		return v.Version + " (" + v.CommitShort + ")"
	}
	return v.Version
}

func positiveOrDash(value int) string {
	if value <= 0 {
		return "-"
	}
	return strconv.Itoa(value)
}

// instanceCounts is the compact table form: total/running.
func instanceCounts(stats *schema.NodeInstanceStats) string {
	if stats == nil {
		return "-"
	}
	return fmt.Sprintf("%d/%d", stats.Total, stats.Running)
}

func instanceDetail(stats *schema.NodeInstanceStats) string {
	if stats == nil {
		return "-"
	}
	return fmt.Sprintf("%d total, %d running, %d shutoff, %d other, %d vCPU / %d MiB allocated",
		stats.Total, stats.Running, stats.Shutoff, stats.Other, stats.AllocCpu, stats.AllocMemMiB)
}

func storageSummary(stores []schema.NodeStorage) string {
	if len(stores) == 0 {
		return "-"
	}
	parts := make([]string, 0, len(stores))
	for _, store := range stores {
		parts = append(parts, fmt.Sprintf("%s %d GiB free of %d GiB", store.Name, store.FreeGiB, store.TotalGiB))
	}
	return strings.Join(parts, "; ")
}
