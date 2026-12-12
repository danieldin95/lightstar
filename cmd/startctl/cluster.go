package main

import (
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
		return c.missing("cluster node|instances|health ...")
	}
	switch args[0] {
	case "node":
		return c.clusterNode(args[1:])
	case "instances":
		return c.clusterInstances(args[1:])
	case "health":
		if len(args) != 1 {
			return c.missing("cluster health")
		}
		return c.clusterHealth()
	default:
		fmt.Fprintf(os.Stderr, "startctl: unknown cluster command %q\n", args[0])
		return 2
	}
}

func (c *commands) clusterNode(args []string) int {
	if len(args) == 0 {
		return c.missing("cluster node list|show|add|update|disable|enable|remove|probe|facts ...")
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
			return c.missing("cluster node update <name> [--url|--token|--label]")
		}
		return c.clusterNodeUpdate(rest[0], rest[1:])
	case "remove":
		if len(rest) != 1 {
			return c.missing("cluster node remove <name>")
		}
		return c.clusterNodeRemove(rest[0])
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
		fmt.Fprintf(os.Stderr, "startctl: unknown cluster node command %q\n", action)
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
		fmt.Fprintln(w, "NAME\tURL\tSTATE\tLAST SEEN\tVERSION\tINSTANCES")
		for _, node := range list.Items {
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n",
				dash(node.Name), dash(node.URL), dash(node.Status.State),
				dash(node.Status.LastSeenAt), versionString(node.Version),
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
	token := fs.String("token", "", "node service token")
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
	if *name == "" || *nodeURL == "" || *token == "" {
		return c.missing("cluster node add --name <name> --url <url> --token <token> [--label k=v]")
	}
	body := schema.ClusterNode{Name: *name, URL: *nodeURL, Token: *token}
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
	// An empty URL or token means "keep the stored value" on the API side, so
	// the command has to require at least one real change.
	if *nodeURL == "" && *token == "" && len(labels) == 0 {
		return c.missing("cluster node update <name> [--url <url>] [--token <token>] [--label k=v]")
	}
	body := schema.ClusterNode{URL: *nodeURL, Token: *token}
	if len(labels) > 0 {
		body.Labels = labels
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

func (c *commands) clusterNodeRemove(name string) int {
	path := nodePath(name)
	raw, err := c.client.Delete(path)
	if err != nil {
		return c.fail(err)
	}
	return c.actionResult(raw, "removed", path)
}

func (c *commands) clusterNodeToggle(name, action string) int {
	raw, err := c.client.Post(nodePath(name)+"/"+action, nil)
	if err != nil {
		return c.fail(err)
	}
	node := schema.ClusterNode{}
	return c.print(raw, &node, func() { c.renderNode(node) })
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
		fmt.Fprintln(w, "NODE\tNAME\tSTATE\tVCPU\tMEMORY\tOWNER")
		for _, item := range list.Items {
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n",
				dash(item.Node), dash(item.Name), dash(item.State),
				positiveOrDash(int(item.MaxCpu)), humanKiB(item.MaxMem), dash(item.Owner))
		}
		_ = w.Flush()
		// A partial answer is a normal outcome when a node is down, so make the
		// per-node failures visible instead of silently shrinking the table.
		if list.Metadata.Partial {
			fmt.Println()
			fmt.Println("partial  true")
			for _, item := range list.Metadata.Nodes {
				if item.Result == "ok" || item.Result == "" {
					continue
				}
				fmt.Printf("%-8s %s (%dms)\n", item.Node, dash(item.Error), item.LatencyMs)
			}
			for _, item := range list.Errors {
				fmt.Printf("%-8s %s: %s (retryable=%v)\n", item.Node, item.Code, item.Message, item.Retryable)
			}
		}
	})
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
	fmt.Printf("state        %s\n", dash(node.Status.State))
	fmt.Printf("disabled     %t\n", node.Disabled)
	fmt.Printf("last seen    %s\n", dash(node.Status.LastSeenAt))
	fmt.Printf("failures     %d\n", node.Status.ConsecutiveFailures)
	fmt.Printf("message      %s\n", dash(node.Status.Message))
	fmt.Printf("version      %s\n", versionString(node.Version))
	fmt.Printf("capabilities %s\n", joinOrDash(node.Capabilities))
	fmt.Printf("instances    %s\n", instanceDetail(node.Instances))
	fmt.Printf("labels       %s\n", labelPairs(node.Labels))
	fmt.Printf("token id     %s\n", dash(node.TokenID))
	fmt.Printf("created      %s\n", dash(node.CreatedAt))
	fmt.Printf("updated      %s\n", dash(node.UpdatedAt))
}

func (c *commands) renderFacts(facts schema.NodeFacts) {
	fmt.Printf("node          %s\n", dash(facts.Node))
	fmt.Printf("node id       %s\n", dash(facts.NodeID))
	fmt.Printf("schema        %s\n", dash(facts.Schema))
	fmt.Printf("collected     %s\n", dash(facts.CollectedAt))
	fmt.Printf("version       %s\n", versionString(facts.Version))
	fmt.Printf("capabilities  %s\n", joinOrDash(facts.Capabilities))
	fmt.Printf("cpu           %d sockets, %d cores, load %.2f, util %.1f%%\n",
		facts.CPU.Sockets, facts.CPU.Cores, facts.CPU.Load1, facts.CPU.UtilPercent)
	fmt.Printf("memory        %d MiB total, %d MiB free\n", facts.Memory.TotalMiB, facts.Memory.FreeMiB)
	fmt.Printf("storage       %s\n", storageSummary(facts.Storage))
	fmt.Printf("instances     %s\n", instanceDetail(&facts.Instances))
	fmt.Printf("status        %s\n", dash(facts.Status.State))
	fmt.Printf("labels        %s\n", labelPairs(facts.Labels))
}

// ----------------------------------------------------------------- helpers --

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
