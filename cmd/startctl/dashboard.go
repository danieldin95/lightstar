package main

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/danieldin95/lightstar/pkg/schema"
)

func (c *commands) output(raw []byte) int {
	if c.json || !json.Valid(raw) {
		fmt.Println(string(raw))
		return 0
	}
	var formatted bytes.Buffer
	if err := json.Indent(&formatted, raw, "", "  "); err != nil {
		return c.fail(err)
	}
	fmt.Println(strings.TrimSpace(formatted.String()))
	return 0
}

func (c *commands) send(method, path string, body interface{}) int {
	raw, err := c.client.call(method, path, body)
	if err != nil {
		return c.fail(err)
	}
	return c.output(raw)
}

func (c *commands) get(path string) int {
	return c.send("GET", path, nil)
}

func (c *commands) bridge(args []string) int {
	if len(args) >= 5 && args[0] == "add-vxlan" {
		vni, err := strconv.Atoi(args[3])
		if err != nil {
			return c.fail(fmt.Errorf("invalid vni %q", args[3]))
		}
		name := args[2]
		if name == "-" {
			name = ""
		}
		local := ""
		if len(args) > 5 {
			local = args[5]
		}
		port := 4789
		if len(args) > 6 {
			port, err = strconv.Atoi(args[6])
			if err != nil {
				return c.fail(fmt.Errorf("invalid port %q", args[6]))
			}
		}
		path := "/api/bridge/" + url.PathEscape(args[1]) + "/vxlan"
		return c.send("POST", path, map[string]interface{}{
			"name":   name,
			"vni":    vni,
			"remote": args[4],
			"local":  local,
			"port":   port,
		})
	}
	switch len(args) {
	case 1:
		if args[0] == "list" {
			return c.get("/api/bridge")
		}
	case 2:
		path := "/api/bridge/" + url.PathEscape(args[1])
		switch args[0] {
		case "show":
			return c.get(path)
		case "create":
			return c.send("POST", "/api/bridge", map[string]string{"name": args[1]})
		case "remove":
			return c.send("DELETE", path, nil)
		}
	case 3:
		if args[0] == "stp" {
			var enabled bool
			switch strings.ToLower(args[2]) {
			case "on", "true", "1", "enable", "enabled":
				enabled = true
			case "off", "false", "0", "disable", "disabled":
				enabled = false
			default:
				return c.missing("bridge stp <name> <on|off>")
			}
			path := "/api/bridge/" + url.PathEscape(args[1]) + "/stp"
			return c.send("PUT", path, map[string]bool{"enabled": enabled})
		}
		path := "/api/bridge/" + url.PathEscape(args[1]) + "/member/" + url.PathEscape(args[2])
		switch args[0] {
		case "add-member":
			return c.send("PUT", path, nil)
		case "remove-member":
			return c.send("DELETE", path, nil)
		}
	case 4:
		if args[0] == "add-vlan" {
			vlan, err := strconv.Atoi(args[3])
			if err != nil || vlan < 0 || vlan > 4094 {
				return c.fail(fmt.Errorf("invalid vlan id %q", args[3]))
			}
			path := "/api/bridge/" + url.PathEscape(args[1]) + "/vlan"
			return c.send("POST", path, map[string]interface{}{
				"parent": args[2],
				"vlan":   vlan,
			})
		}
	}
	return c.missing("bridge list|show|create|remove|add-member|remove-member|add-vlan|add-vxlan")
}

func (c *commands) actionResult(raw []byte, action, path string) int {
	if c.json {
		return c.output(raw)
	}
	fmt.Printf("%-9s%s\n", action, path[strings.LastIndexByte(path, '/')+1:])
	return 0
}

func (c *commands) resourcePath(collection, id string) (string, error) {
	uuid, err := c.resolve(collection, id)
	if err != nil {
		return "", err
	}
	return collection + "/" + url.PathEscape(uuid), nil
}

func positiveInt(value string) bool {
	n, err := strconv.ParseUint(value, 10, 64)
	return err == nil && n > 0
}

func parseDiskSize(value string) (size, unit string, valid bool) {
	unit = "GiB"
	if strings.HasSuffix(value, "MiB") || strings.HasSuffix(value, "GiB") || strings.HasSuffix(value, "TiB") {
		unit = value[len(value)-3:]
		value = strings.TrimSuffix(value, unit)
	}
	n, err := strconv.ParseUint(value, 10, 63)
	max := ^uint64(0)
	switch unit {
	case "MiB":
		max >>= 20
	case "GiB":
		max >>= 30
	case "TiB":
		max >>= 40
	}
	return strconv.FormatUint(n, 10), unit, err == nil && n <= max
}

func (c *commands) guestDetail(args []string) int {
	action := args[0]
	switch action {
	case "title", "memory", "cpu":
		if len(args) < 3 || len(args) > 4 || (len(args) == 4 && action != "cpu") {
			return c.missing("guest " + action + " <id|name> <value> (CPU also accepts a mode)")
		}
		if action != "title" && !positiveInt(args[2]) {
			return c.missing("a positive " + action + " value")
		}
	case "autostart":
		if len(args) != 3 || (args[2] != "true" && args[2] != "false") {
			return c.missing("guest autostart <id|name> <true|false>")
		}
	default:
		if len(args) != 2 {
			return c.missing("guest " + action + " <id|name>")
		}
	}

	path, err := c.resourcePath("/api/instance", args[1])
	if err != nil {
		return c.fail(err)
	}
	switch action {
	case "title":
		return c.send("PUT", path+"/title", map[string]string{"title": args[2]})
	case "cpu":
		mode := "host-passthrough"
		if len(args) == 4 {
			mode = args[3]
		}
		return c.send("PUT", path+"/processor", map[string]string{"cpu": args[2], "mode": mode})
	case "memory":
		return c.send("PUT", path+"/memory", map[string]string{"size": args[2], "unit": "MiB"})
	case "autostart":
		return c.send("PUT", path+"/autostart?enable="+args[2], nil)
	case "xml":
		return c.get(path + "?format=xml")
	case "viewer":
		raw, err := c.client.Get(path + "/graphics?format=vv")
		if err != nil {
			return c.fail(err)
		}
		if len(raw) == 0 {
			return c.fail(fmt.Errorf("guest has no VNC or SPICE display"))
		}
		fmt.Print(string(raw))
		return 0
	case "console":
		raw, err := c.client.Get(path + "?format=schema")
		if err != nil {
			return c.fail(err)
		}
		var instance schema.Instance
		if err := json.Unmarshal(raw, &instance); err != nil {
			return c.fail(err)
		}
		for _, graphics := range instance.Graphics {
			if graphics.Type == "vnc" {
				query := url.Values{"id": {instance.UUID}, "title": {instance.Name}, "password": {graphics.Password}}
				if c.client.host != "" {
					query.Set("node", c.client.host)
				}
				link := c.client.Base + "/ui/console?" + query.Encode()
				if c.json {
					return c.output([]byte(strconv.Quote(link)))
				}
				fmt.Println(link)
				return 0
			}
		}
		return c.fail(fmt.Errorf("guest has no VNC display"))
	}
	return c.missing("guest " + action)
}

func (c *commands) guestDevice(resource string, args []string) int {
	if len(args) < 2 {
		return c.missing("guest " + resource + " <action> <guest>")
	}

	action, values := args[0], args[2:]
	method, suffix := "", ""
	var body interface{}
	switch {
	case action == "list" && len(values) == 0:
		method = "GET"
	case resource == "disk" && action == "add" && (len(values) == 2 || len(values) == 3):
		size, unit, valid := parseDiskSize(values[0])
		if !valid || size == "0" {
			return c.missing("a positive disk size in MiB, GiB or TiB")
		}
		bus := "virtio"
		if len(values) == 3 {
			bus = values[2]
		}
		method, body = "POST", &schema.Disk{Size: size, SizeUnit: unit, Seq: values[1], Bus: bus}
	case resource == "disk" && action == "iso" && len(values) == 2:
		if !strings.HasSuffix(strings.ToLower(values[0]), ".iso") {
			return c.missing("an ISO file path")
		}
		method, body = "POST", &schema.Disk{Source: values[0], Seq: values[1]}
	case resource == "interface" && action == "add" && len(values) >= 2 && len(values) <= 4:
		nic := &schema.Interface{Source: values[0], Seq: values[1], Model: "virtio"}
		if len(values) >= 3 {
			nic.Model = values[2]
		}
		if len(values) == 4 {
			nic.Type = values[3]
		}
		method, body = "POST", nic
	case resource == "graphics" && action == "add" && len(values) == 1:
		if values[0] != "vnc" && values[0] != "spice" {
			return c.missing("vnc or spice")
		}
		method, body = "POST", &schema.Graphics{Type: values[0], AutoPort: "yes"}
	case resource == "snapshot" && len(values) == 1:
		suffix = "/" + url.PathEscape(values[0])
		switch action {
		case "show":
			method = "GET"
		case "create":
			method, suffix, body = "POST", "", &schema.Snapshot{Name: values[0]}
		case "revert":
			method, suffix = "PUT", suffix+"/revert"
		case "remove":
			method = "DELETE"
		}
	case (resource == "disk" || resource == "interface") && action == "remove" && len(values) == 1:
		method, suffix = "DELETE", "/"+url.PathEscape(values[0])
	}
	if method == "" {
		return c.missing("a guest " + resource + " command from startctl --help")
	}

	path, err := c.resourcePath("/api/instance", args[1])
	if err != nil {
		return c.fail(err)
	}
	return c.send(method, path+"/"+resource+suffix, body)
}

func (c *commands) datastoreDetail(args []string) int {
	action := args[0]
	switch action {
	case "iso":
		if len(args) != 2 {
			return c.missing("datastore iso <alias>")
		}
		return c.get("/api/iso?datastore=" + url.QueryEscape(args[1]))
	case "volume":
		if len(args) < 3 {
			return c.missing("datastore volume list|download|remove <id|name> [volume]")
		}
		op := args[1]
		if !(op == "list" && len(args) == 3 || (op == "download" || op == "remove") && len(args) == 4) {
			return c.missing("datastore volume list|download|remove <id|name> [volume]")
		}
		path, err := c.resourcePath("/api/datastore", args[2])
		if err != nil {
			return c.fail(err)
		}
		switch op {
		case "list":
			return c.get(path + "/volume")
		case "download":
			download := "/api/upload/" + strings.TrimPrefix(path, "/api/datastore/") + "/volume/" + url.PathEscape(args[3])
			if err := c.client.request("GET", download, nil, "", os.Stdout); err != nil {
				return c.fail(err)
			}
			return 0
		case "remove":
			return c.send("DELETE", path+"/volume/"+url.PathEscape(args[3]), nil)
		}
	case "upload":
		if len(args) != 3 {
			return c.missing("datastore upload <id|name> <file>")
		}
		path, err := c.resourcePath("/api/datastore", args[1])
		if err != nil {
			return c.fail(err)
		}
		raw, err := c.client.upload("/api/upload/"+strings.TrimPrefix(path, "/api/datastore/"), args[2])
		if err != nil {
			return c.fail(err)
		}
		return c.output(raw)
	}
	return c.resourceAction("/api/datastore", args, "refresh", "clean")
}

func (c *commands) networkDetail(args []string) int {
	switch args[0] {
	case "leases":
		if len(args) == 1 {
			return c.get("/api/network/all/lease")
		}
		if len(args) != 2 {
			return c.missing("network leases [id|name]")
		}
		path, err := c.resourcePath("/api/network", args[1])
		if err != nil {
			return c.fail(err)
		}
		return c.get(path + "/lease")
	case "ports":
		if len(args) != 2 {
			return c.missing("network ports <id|name>")
		}
		path, err := c.resourcePath("/api/network", args[1])
		if err != nil {
			return c.fail(err)
		}
		raw, err := c.client.Get(path)
		if err != nil {
			return c.fail(err)
		}
		var network schema.Network
		if err := json.Unmarshal(raw, &network); err != nil {
			return c.fail(err)
		}
		return c.get("/api/network/" + url.PathEscape(network.Bridge) + "/interface?uuid=" + url.QueryEscape(network.UUID))
	}
	return c.resourceAction("/api/network", args)
}

func (c *commands) resourceAction(collection string, args []string, extraActions ...string) int {
	method, suffix := "PUT", ""
	switch args[0] {
	case "show":
		method = "GET"
	case "xml":
		method, suffix = "GET", "?format=xml"
	case "start":
		suffix = "/start"
	case "stop", "destroy":
		suffix = "/destroy"
	case "undefine":
		suffix = "/remove"
	case "autostart":
		if len(args) != 3 || (args[2] != "true" && args[2] != "false") {
			return c.missing(args[0] + " <id|name> <true|false>")
		}
		suffix = "/autostart?enable=" + args[2]
	default:
		for _, action := range extraActions {
			if args[0] == action {
				suffix = "/" + action
				break
			}
		}
		if suffix == "" {
			return c.missing("a " + strings.TrimPrefix(collection, "/api/") + " command from startctl --help")
		}
	}
	if args[0] != "autostart" && len(args) != 2 {
		return c.missing(args[0] + " <id|name>")
	}
	path, err := c.resourcePath(collection, args[1])
	if err != nil {
		return c.fail(err)
	}
	return c.send(method, path+suffix, nil)
}

type dhcpRanges struct {
	ranges *[]schema.Range
}

func (r *dhcpRanges) String() string { return "" }

func (r *dhcpRanges) Set(value string) error {
	start, end, ok := strings.Cut(value, ",")
	if !ok || net.ParseIP(start).To4() == nil || net.ParseIP(end).To4() == nil {
		return fmt.Errorf("expected IPv4 addresses as start,end")
	}
	*r.ranges = append(*r.ranges, schema.Range{Start: start, End: end})
	return nil
}

// networkList splits the comma or space separated value of --dns into the list
// the API expects.
func networkList(value string) []string {
	items := strings.FieldsFunc(value, func(r rune) bool {
		return r == ',' || r == ' ' || r == '\t'
	})
	out := make([]string, 0, len(items))
	for _, item := range items {
		if item = strings.TrimSpace(item); item != "" {
			out = append(out, item)
		}
	}
	return out
}

func (c *commands) changePassword(args []string) int {
	newPassword := os.Getenv("LIGHTSTAR_NEW_PASSWORD")
	if len(args) != 0 || c.client.host != "" || newPassword == "" {
		return c.missing("passwd on the local server with LIGHTSTAR_NEW_PASSWORD set")
	}
	return c.send("PUT", "/api/user/"+url.PathEscape(c.client.User)+"/password",
		map[string]string{"old": c.client.Password, "new": newPassword})
}

// fetchAudit walks the paged audit endpoint so the CLI can print or export
// every record the current account is allowed to see.
func (c *commands) fetchAudit() ([]schema.History, error) {
	const pageSize = 500
	records := make([]schema.History, 0, 128)
	for offset := 0; ; {
		raw, err := c.client.Get(fmt.Sprintf("/api/audit?limit=%d&offset=%d", pageSize, offset))
		if err != nil {
			return nil, err
		}
		var page schema.ListHistory
		if err := json.Unmarshal(raw, &page); err != nil {
			return nil, err
		}
		records = append(records, page.Items...)
		if len(page.Items) == 0 || len(records) >= page.Metadata.Total {
			break
		}
		offset += len(page.Items)
	}
	sort.SliceStable(records, func(i, j int) bool { return records[i].Date > records[j].Date })
	return records, nil
}

func (c *commands) audit(args []string) int {
	if len(args) == 0 {
		return c.get("/api/audit?limit=500")
	}
	if len(args) != 1 || args[0] != "--csv" || c.json {
		return c.missing("audit [--csv] (CSV and --json are mutually exclusive)")
	}
	records, err := c.fetchAudit()
	if err != nil {
		return c.fail(err)
	}
	writer := csv.NewWriter(os.Stdout)
	_ = writer.Write([]string{"User", "Date", "Client", "Action", "Node", "Method", "URL", "Target", "Status", "Message"})
	for _, item := range records {
		node := item.Node
		if node == "" {
			node = "localhost"
		}
		_ = writer.Write([]string{
			item.User, item.Date, item.Client, item.Action, node,
			item.Method, item.Url, item.Target,
			strconv.Itoa(item.Status), item.Result,
		})
	}
	writer.Flush()
	if err := writer.Error(); err != nil {
		return c.fail(err)
	}
	return 0
}
