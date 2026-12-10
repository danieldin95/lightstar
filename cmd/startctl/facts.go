package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"text/tabwriter"
)

// guestFacts prints the environment-side facts of one guest: diagnostics, log
// index, drift and captured bundles. These are the read APIs a control loop
// consumes before it calls a model.
func (c *commands) guestFacts(args []string) int {
	if len(args) == 0 {
		return c.missing("guest diagnostics|diff|logs|log|bundle|forensics|bundles ...")
	}
	if len(args) < 2 && args[0] != "bundles" {
		return c.missing("guest " + args[0] + " <id|name>")
	}
	id := ""
	if len(args) >= 2 {
		id = args[1]
	}
	base := "/api/v1/instance/" + url.PathEscape(id)
	switch args[0] {
	case "diagnostics":
		return c.printDiagnostics(base + "/diagnostics")
	case "diff":
		return c.printDiff(base + "/diff")
	case "logs":
		return c.printLogs(base + "/logs")
	case "log":
		name := "console"
		rest := args[2:]
		if len(rest) > 0 && rest[0] != "" && rest[0][0] != '-' {
			name = rest[0]
			rest = rest[1:]
		}
		fs := flag.NewFlagSet("guest log", flag.ContinueOnError)
		fs.SetOutput(os.Stderr)
		bytesWindow := fs.Int("bytes", 0, "")
		if err := fs.Parse(rest); err != nil || fs.NArg() != 0 {
			return 2
		}
		path := base + "/logs/" + url.PathEscape(name)
		if *bytesWindow > 0 {
			path += "?bytes=" + strconv.Itoa(*bytesWindow)
		}
		raw, err := c.client.Get(path)
		if err != nil {
			return c.fail(err)
		}
		_, _ = os.Stdout.Write(raw)
		return 0
	case "bundle", "forensics":
		fs := flag.NewFlagSet("guest bundle", flag.ContinueOnError)
		fs.SetOutput(os.Stderr)
		reason := fs.String("reason", "", "")
		if err := fs.Parse(args[2:]); err != nil || fs.NArg() != 0 {
			return 2
		}
		path, value := base+"/bundle", *reason
		if args[0] == "forensics" {
			path, value = base+"/forensics", "forensics"
		}
		return c.createBundle(path, value)
	case "bundles":
		if id == "" {
			return c.missing("guest bundles <id|name>")
		}
		return c.printBundleList(base + "/bundle")
	default:
		return c.missing("guest diagnostics|diff|logs|log|bundle|forensics|bundles ...")
	}
}

// environmentFacts exposes the same facts for the guest behind an environment.
func (c *commands) environmentFacts(args []string) int {
	if len(args) < 2 {
		return c.missing("environment " + args[0] + " <name>")
	}
	name := args[1]
	base := "/api/v1/environment/" + url.PathEscape(name)
	switch args[0] {
	case "diagnostics":
		return c.printDiagnostics(base + "/diagnostics")
	case "diff":
		return c.printDiff(base + "/diff")
	case "bundle":
		fs := flag.NewFlagSet("environment bundle", flag.ContinueOnError)
		fs.SetOutput(os.Stderr)
		reason := fs.String("reason", "", "")
		if err := fs.Parse(args[2:]); err != nil || fs.NArg() != 0 {
			return 2
		}
		return c.createBundle(base+"/bundle", *reason)
	case "bundles":
		return c.printBundleList(base + "/bundle")
	default:
		return c.missing("environment diagnostics|diff|bundle|bundles <name>")
	}
}

type diagnosticsView struct {
	Classifier      string   `json:"classifier"`
	InstanceUUID    string   `json:"instanceUuid"`
	InstanceName    string   `json:"instanceName"`
	Environment     string   `json:"environment"`
	ErrorClass      string   `json:"errorClass"`
	Stage           string   `json:"stage"`
	ExitCode        int      `json:"exitCode"`
	EnvSide         bool     `json:"envSide"`
	SuggestedAction string   `json:"suggestedAction"`
	Detail          string   `json:"detail"`
	Pending         bool     `json:"pending"`
	EvidenceRefs    []string `json:"evidenceRefs"`
	CapturedAt      string   `json:"capturedAt"`
}

func (c *commands) printDiagnostics(path string) int {
	raw, err := c.client.Get(path)
	if err != nil {
		return c.fail(err)
	}
	if c.json {
		fmt.Println(string(raw))
		return 0
	}
	var report diagnosticsView
	if err := json.Unmarshal(raw, &report); err != nil {
		return c.fail(err)
	}
	fmt.Printf("instance   %s (%s)\n", report.InstanceName, report.InstanceUUID)
	if report.Environment != "" {
		fmt.Printf("env        %s\n", report.Environment)
	}
	fmt.Printf("class      %s\n", report.ErrorClass)
	fmt.Printf("envSide    %v\n", report.EnvSide)
	if report.Stage != "" {
		fmt.Printf("stage      %s\n", report.Stage)
	}
	if report.ExitCode != 0 {
		fmt.Printf("exitCode   %d\n", report.ExitCode)
	}
	fmt.Printf("action     %s\n", report.SuggestedAction)
	fmt.Printf("pending    %v\n", report.Pending)
	fmt.Printf("classifier %s\n", report.Classifier)
	if report.Detail != "" {
		fmt.Printf("detail     %s\n", report.Detail)
	}
	if len(report.EvidenceRefs) > 0 {
		fmt.Printf("evidence   %v\n", report.EvidenceRefs)
	}
	fmt.Printf("captured   %s\n", report.CapturedAt)
	return 0
}

type diffView struct {
	Instance    string `json:"instance"`
	UUID        string `json:"uuid"`
	Environment string `json:"environment"`
	GeneratedAt string `json:"generatedAt"`
	Equal       bool   `json:"equal"`
	Changes     []struct {
		Kind    string `json:"kind"`
		Path    string `json:"path"`
		Field   string `json:"field"`
		Desired string `json:"desired"`
		Actual  string `json:"actual"`
	} `json:"changes"`
	Checks []struct {
		Name   string `json:"name"`
		OK     bool   `json:"ok"`
		Detail string `json:"detail"`
	} `json:"checks"`
}

func (c *commands) printDiff(path string) int {
	raw, err := c.client.Get(path)
	if err != nil {
		return c.fail(err)
	}
	if c.json {
		fmt.Println(string(raw))
		return 0
	}
	var diff diffView
	if err := json.Unmarshal(raw, &diff); err != nil {
		return c.fail(err)
	}
	fmt.Printf("instance  %s (%s)\n", diff.Instance, diff.UUID)
	if diff.Environment != "" {
		fmt.Printf("env       %s\n", diff.Environment)
	}
	fmt.Printf("equal     %v\n", diff.Equal)
	for _, check := range diff.Checks {
		fmt.Printf("check     %-16s ok=%v %s\n", check.Name, check.OK, check.Detail)
	}
	if len(diff.Changes) == 0 {
		fmt.Println("changes   none")
		return 0
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "KIND\tPATH\tFIELD\tDESIRED\tACTUAL")
	for _, change := range diff.Changes {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", change.Kind, change.Path, change.Field, change.Desired, change.Actual)
	}
	_ = w.Flush()
	return 0
}

type logsView struct {
	Instance   string `json:"instance"`
	UUID       string `json:"uuid"`
	State      string `json:"state"`
	CapturedAt string `json:"capturedAt"`
	Items      []struct {
		Name      string `json:"name"`
		Kind      string `json:"kind"`
		URL       string `json:"url"`
		SHA256    string `json:"sha256"`
		Size      int64  `json:"size"`
		UpdatedAt string `json:"updatedAt"`
	} `json:"items"`
	Notes []string `json:"notes"`
}

func (c *commands) printLogs(path string) int {
	raw, err := c.client.Get(path)
	if err != nil {
		return c.fail(err)
	}
	if c.json {
		fmt.Println(string(raw))
		return 0
	}
	var logs logsView
	if err := json.Unmarshal(raw, &logs); err != nil {
		return c.fail(err)
	}
	fmt.Printf("instance  %s (%s) %s\n", logs.Instance, logs.UUID, logs.State)
	for _, note := range logs.Notes {
		fmt.Printf("note      %s\n", note)
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "NAME\tKIND\tSIZE\tSHA256\tUPDATED")
	for _, item := range logs.Items {
		fmt.Fprintf(w, "%s\t%s\t%d\t%s\t%s\n", item.Name, item.Kind, item.Size, item.SHA256, item.UpdatedAt)
	}
	_ = w.Flush()
	return 0
}

type bundleView struct {
	Id           string   `json:"id"`
	InstanceName string   `json:"instanceName"`
	InstanceUUID string   `json:"instanceUuid"`
	Environment  string   `json:"environment"`
	SnapshotID   string   `json:"snapshotId"`
	Reason       string   `json:"reason"`
	CreatedAt    string   `json:"createdAt"`
	Notes        []string `json:"notes"`
	Entries      []struct {
		Name   string `json:"name"`
		Kind   string `json:"kind"`
		Size   int64  `json:"size"`
		SHA256 string `json:"sha256"`
		URL    string `json:"url"`
	} `json:"entries"`
}

func (c *commands) createBundle(path, reason string) int {
	if reason != "" {
		path += "?reason=" + url.QueryEscape(reason)
	}
	raw, err := c.client.Post(path, nil)
	if err != nil {
		return c.fail(err)
	}
	if c.json {
		fmt.Println(string(raw))
		return 0
	}
	var bundle bundleView
	if err := json.Unmarshal(raw, &bundle); err != nil {
		return c.fail(err)
	}
	fmt.Printf("bundle    %s\n", bundle.Id)
	fmt.Printf("instance  %s (%s)\n", bundle.InstanceName, bundle.InstanceUUID)
	if bundle.Environment != "" {
		fmt.Printf("env       %s\n", bundle.Environment)
	}
	if bundle.SnapshotID != "" {
		fmt.Printf("snapshot  %s\n", bundle.SnapshotID)
	}
	fmt.Printf("reason    %s\n", bundle.Reason)
	for _, note := range bundle.Notes {
		fmt.Printf("note      %s\n", note)
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "ENTRY\tKIND\tSIZE\tSHA256")
	for _, entry := range bundle.Entries {
		fmt.Fprintf(w, "%s\t%s\t%d\t%s\n", entry.Name, entry.Kind, entry.Size, entry.SHA256)
	}
	_ = w.Flush()
	return 0
}

func (c *commands) printBundleList(path string) int {
	raw, err := c.client.Get(path)
	if err != nil {
		return c.fail(err)
	}
	if c.json {
		fmt.Println(string(raw))
		return 0
	}
	var resp struct {
		Items []bundleView `json:"items"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return c.fail(err)
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "BUNDLE\tINSTANCE\tENV\tSNAPSHOT\tREASON\tCREATED")
	for _, item := range resp.Items {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n",
			item.Id, item.InstanceName, item.Environment, item.SnapshotID, item.Reason, item.CreatedAt)
	}
	_ = w.Flush()
	return 0
}
