package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"net/url"
	"os"
	"text/tabwriter"
	"time"
)

func (c *commands) image(args []string) int {
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, "usage: starctl image register|upload|download|preflight|export|list|delete ...\n")
		return 2
	}
	switch args[0] {
	case "register":
		return c.imageRegister(args[1:])
	case "upload":
		return c.imageUpload(args[1:])
	case "download":
		return c.imageDownload(args[1:])
	case "preflight":
		return c.imagePreflight(args[1:])
	case "export":
		return c.imageExport(args[1:])
	case "list":
		return c.imageList()
	case "delete":
		return c.imageDelete(args[1:])
	default:
		fmt.Fprintf(os.Stderr, "unknown image command %q\n", args[0])
		return 2
	}
}

func (c *commands) imageRegister(args []string) int {
	if len(args) == 0 {
		return c.missing("image register <name> --datastore <ds> --file <file>")
	}
	name := args[0]
	fs := flag.NewFlagSet("image register", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	datastore := fs.String("datastore", "", "")
	file := fs.String("file", "", "")
	arch := fs.String("arch", "", "x86_64 or aarch64 (default: host architecture)")
	osFamily := fs.String("os-family", "", "")
	user := fs.String("user", "", "")
	sha := fs.String("sha256", "", "")
	if err := fs.Parse(args[1:]); err != nil || fs.NArg() != 0 {
		return 2
	}
	if *datastore == "" || *file == "" {
		return c.missing("image register <name> --datastore <ds> --file <file>")
	}
	body := map[string]string{
		"name":        name,
		"datastore":   *datastore,
		"file":        *file,
		"arch":        *arch,
		"osFamily":    *osFamily,
		"defaultUser": *user,
		"sha256":      *sha,
	}
	raw, err := c.client.Post("/api/v1/image", body)
	if err != nil {
		return c.fail(err)
	}
	if c.json {
		fmt.Println(string(raw))
		return 0
	}
	return c.printImage(raw)
}

// imageExport flattens one disk of a shut-off guest into a new catalogue image.
func (c *commands) imageExport(args []string) int {
	if len(args) == 0 {
		return c.missing("image export <name> --guest <id|name>")
	}
	name := args[0]
	fs := flag.NewFlagSet("image export", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	guest := fs.String("guest", "", "")
	datastore := fs.String("datastore", "", "")
	file := fs.String("file", "", "")
	disk := fs.String("disk", "", "")
	osFamily := fs.String("os-family", "", "")
	user := fs.String("user", "", "")
	if err := fs.Parse(args[1:]); err != nil || fs.NArg() != 0 {
		return 2
	}
	if *guest == "" {
		return c.missing("image export <name> --guest <id|name>")
	}
	body := map[string]string{
		"name":        name,
		"datastore":   *datastore,
		"file":        *file,
		"disk":        *disk,
		"osFamily":    *osFamily,
		"defaultUser": *user,
	}
	raw, err := c.client.Post("/api/v1/instance/"+url.PathEscape(*guest)+"/export", body)
	if err != nil {
		return c.fail(err)
	}
	return c.printImage(raw)
}

// printImage renders one image record for register/upload/download output.
func (c *commands) printImage(raw []byte) int {
	if c.json {
		fmt.Println(string(raw))
		return 0
	}
	var image struct {
		Name      string `json:"name"`
		Datastore string `json:"datastore"`
		File      string `json:"file"`
		Arch      string `json:"arch"`
		Format    string `json:"format"`
		Size      uint64 `json:"size"`
		Sha256    string `json:"sha256"`
	}
	if err := json.Unmarshal(raw, &image); err != nil {
		return c.fail(err)
	}
	fmt.Printf("name       %s\n", image.Name)
	fmt.Printf("datastore  %s\n", image.Datastore)
	fmt.Printf("file       %s\n", image.File)
	fmt.Printf("arch       %s\n", dash(image.Arch))
	fmt.Printf("format     %s\n", image.Format)
	fmt.Printf("size       %s\n", humanBytes(image.Size))
	fmt.Printf("sha256     %s\n", image.Sha256)
	return 0
}

// imageUpload streams a local file into a directory datastore and registers it.
func (c *commands) imageUpload(args []string) int {
	if len(args) == 0 {
		return c.missing("image upload <name> --datastore <ds> --local <path>")
	}
	name := args[0]
	fs := flag.NewFlagSet("image upload", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	datastore := fs.String("datastore", "", "")
	local := fs.String("local", "", "")
	file := fs.String("file", "", "")
	arch := fs.String("arch", "", "x86_64 or aarch64 (default: host architecture)")
	osFamily := fs.String("os-family", "", "")
	user := fs.String("user", "", "")
	sha := fs.String("sha256", "", "")
	if err := fs.Parse(args[1:]); err != nil || fs.NArg() != 0 {
		return 2
	}
	if *datastore == "" || *local == "" {
		return c.missing("image upload <name> --datastore <ds> --local <path>")
	}
	query := url.Values{}
	query.Set("name", name)
	query.Set("datastore", *datastore)
	query.Set("file", *file)
	query.Set("arch", *arch)
	query.Set("osFamily", *osFamily)
	query.Set("defaultUser", *user)
	query.Set("sha256", *sha)
	raw, err := c.client.upload("/api/v1/image/upload?"+query.Encode(), *local)
	if err != nil {
		return c.fail(err)
	}
	return c.printImage(raw)
}

// imagePreflight reports whether a remote image URL is reachable.
func (c *commands) imagePreflight(args []string) int {
	fs := flag.NewFlagSet("image preflight", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	target := fs.String("url", "", "")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 || *target == "" {
		return c.missing("image preflight --url <url>")
	}
	raw, err := c.client.Post("/api/v1/image/preflight", map[string]string{"url": *target})
	if err != nil {
		return c.fail(err)
	}
	if c.json {
		fmt.Println(string(raw))
	} else {
		var probe struct {
			Reachable     bool   `json:"reachable"`
			Status        int    `json:"status"`
			ContentLength int64  `json:"contentLength"`
			ContentType   string `json:"contentType"`
			Filename      string `json:"filename"`
			Error         string `json:"error"`
		}
		if err := json.Unmarshal(raw, &probe); err != nil {
			return c.fail(err)
		}
		fmt.Printf("reachable  %v\n", probe.Reachable)
		fmt.Printf("status     %d\n", probe.Status)
		if probe.ContentLength > 0 {
			fmt.Printf("size       %s\n", humanBytes(uint64(probe.ContentLength)))
		}
		if probe.ContentType != "" {
			fmt.Printf("type       %s\n", probe.ContentType)
		}
		if probe.Filename != "" {
			fmt.Printf("filename   %s\n", probe.Filename)
		}
		if probe.Error != "" {
			fmt.Printf("error      %s\n", probe.Error)
		}
		if !probe.Reachable {
			return 1
		}
	}
	return 0
}

// imageDownload submits an asynchronous URL download and optionally waits.
func (c *commands) imageDownload(args []string) int {
	if len(args) == 0 {
		return c.missing("image download <name> --url <url> --datastore <ds>")
	}
	name := args[0]
	fs := flag.NewFlagSet("image download", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	target := fs.String("url", "", "")
	datastore := fs.String("datastore", "", "")
	file := fs.String("file", "", "")
	arch := fs.String("arch", "", "x86_64 or aarch64 (default: host architecture)")
	osFamily := fs.String("os-family", "", "")
	user := fs.String("user", "", "")
	sha := fs.String("sha256", "", "")
	wait := fs.Bool("wait", false, "")
	timeout := fs.Int("timeout", 3600, "")
	if err := fs.Parse(args[1:]); err != nil || fs.NArg() != 0 {
		return 2
	}
	if *target == "" || *datastore == "" {
		return c.missing("image download <name> --url <url> --datastore <ds>")
	}
	body := map[string]string{
		"name":        name,
		"url":         *target,
		"datastore":   *datastore,
		"file":        *file,
		"arch":        *arch,
		"osFamily":    *osFamily,
		"defaultUser": *user,
		"sha256":      *sha,
	}
	raw, err := c.client.Post("/api/v1/image/download", body)
	if err != nil {
		return c.fail(err)
	}
	var started struct {
		TaskID string `json:"taskId"`
		Name   string `json:"name"`
	}
	if err := json.Unmarshal(raw, &started); err != nil {
		return c.fail(err)
	}
	if c.json {
		fmt.Println(string(raw))
	} else {
		fmt.Printf("task       %s\n", started.TaskID)
		fmt.Printf("name       %s\n", started.Name)
		fmt.Printf("state      running\n")
	}
	if !*wait {
		return 0
	}
	deadline := time.Now().Add(time.Duration(*timeout) * time.Second)
	for time.Now().Before(deadline) {
		status, err := c.client.Get("/api/v1/task/" + started.TaskID)
		if err != nil {
			return c.fail(err)
		}
		var item struct {
			State     string `json:"state"`
			Progress  int    `json:"progress"`
			Error     string `json:"error"`
			ErrorCode string `json:"errorCode"`
		}
		if err := json.Unmarshal(status, &item); err != nil {
			return c.fail(err)
		}
		if item.State == "done" {
			if c.json {
				return 0
			}
			image, err := c.client.Get("/api/v1/image/" + name)
			if err != nil {
				return c.fail(err)
			}
			return c.printImage(image)
		}
		if item.State == "failed" {
			fmt.Fprintf(os.Stderr, "download failed: %s %s\n", item.ErrorCode, item.Error)
			return 1
		}
		time.Sleep(2 * time.Second)
	}
	fmt.Fprintln(os.Stderr, "download did not finish before timeout")
	return 1
}

func (c *commands) imageList() int {
	raw, err := c.client.Get("/api/v1/image")
	if err != nil {
		return c.fail(err)
	}
	if c.json {
		fmt.Println(string(raw))
		return 0
	}
	var resp struct {
		Items []struct {
			Name      string `json:"name"`
			Datastore string `json:"datastore"`
			File      string `json:"file"`
			Arch      string `json:"arch"`
			Format    string `json:"format"`
			Size      uint64 `json:"size"`
		} `json:"items"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return c.fail(err)
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "NAME\tDATASTORE\tFILE\tFORMAT\tSIZE\tARCH")
	for _, item := range resp.Items {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", item.Name, item.Datastore, item.File, item.Format, humanBytes(item.Size), dash(item.Arch))
	}
	_ = w.Flush()
	return 0
}

func (c *commands) imageDelete(args []string) int {
	if len(args) == 0 {
		return c.missing("image delete <name> [--force] [--purge]")
	}
	fs := flag.NewFlagSet("image delete", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	force := fs.Bool("force", false, "")
	purge := fs.Bool("purge", false, "")
	if err := fs.Parse(args[1:]); err != nil || fs.NArg() != 0 {
		return c.missing("image delete <name> [--force] [--purge]")
	}
	query := url.Values{}
	if *force {
		query.Set("force", "true")
	}
	if *purge {
		query.Set("purge", "true")
	}
	path := "/api/v1/image/" + url.PathEscape(args[0])
	if len(query) > 0 {
		path += "?" + query.Encode()
	}
	raw, err := c.client.Delete(path)
	if err != nil {
		return c.fail(err)
	}
	if c.json {
		fmt.Println(string(raw))
		return 0
	}
	fmt.Printf("deleted image %s\n", args[0])
	return 0
}

func (c *commands) template(args []string) int {
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, "usage: starctl template create|list|delete ...\n")
		return 2
	}
	switch args[0] {
	case "create":
		return c.templateCreate(args[1:])
	case "list":
		return c.templateList()
	case "delete":
		return c.templateDelete(args[1:])
	default:
		fmt.Fprintf(os.Stderr, "unknown template command %q\n", args[0])
		return 2
	}
}

func (c *commands) templateCreate(args []string) int {
	if len(args) == 0 {
		return c.missing("template create <name> --image <image>")
	}
	name := args[0]
	fs := flag.NewFlagSet("template create", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	image := fs.String("image", "", "")
	version := fs.String("version", "v1", "")
	cpu := fs.Uint("cpu", 2, "")
	mem := fs.Uint("mem", 2048, "")
	user := fs.String("user", "", "")
	osFamily := fs.String("os-family", "", "")
	minDisk := fs.String("min-disk", "", "")
	network := fs.String("network", "", "")
	protected := fs.Bool("protected", false, "")
	if err := fs.Parse(args[1:]); err != nil || fs.NArg() != 0 {
		return 2
	}
	if *image == "" {
		return c.missing("template create <name> --image <image>")
	}
	body := map[string]interface{}{
		"name":        name,
		"version":     *version,
		"image":       *image,
		"defaultCpu":  *cpu,
		"defaultMem":  *mem,
		"defaultUser": *user,
		"osFamily":    *osFamily,
		"minDisk":     *minDisk,
		"protected":   *protected,
	}
	if *network != "" {
		body["interfaces"] = []map[string]string{{"source": *network, "model": "virtio"}}
	}
	raw, err := c.client.Post("/api/v1/template", body)
	if err != nil {
		return c.fail(err)
	}
	if c.json {
		fmt.Println(string(raw))
		return 0
	}
	var tmpl struct {
		Name        string `json:"name"`
		Version     string `json:"version"`
		Image       string `json:"image"`
		Arch        string `json:"arch"`
		DefaultUser string `json:"defaultUser"`
		DefaultCpu  uint   `json:"defaultCpu"`
		DefaultMem  uint   `json:"defaultMem"`
		Protected   bool   `json:"protected"`
	}
	if err := json.Unmarshal(raw, &tmpl); err != nil {
		return c.fail(err)
	}
	fmt.Printf("name       %s\n", tmpl.Name)
	fmt.Printf("version    %s\n", tmpl.Version)
	fmt.Printf("image      %s\n", tmpl.Image)
	fmt.Printf("arch       %s\n", dash(tmpl.Arch))
	fmt.Printf("user       %s\n", tmpl.DefaultUser)
	fmt.Printf("cpu/mem    %d vCPU / %d MiB\n", tmpl.DefaultCpu, tmpl.DefaultMem)
	fmt.Printf("protected  %v\n", tmpl.Protected)
	return 0
}

func (c *commands) templateList() int {
	raw, err := c.client.Get("/api/v1/template")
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
			Version     string `json:"version"`
			Image       string `json:"image"`
			Arch        string `json:"arch"`
			DefaultUser string `json:"defaultUser"`
			DefaultCpu  uint   `json:"defaultCpu"`
			DefaultMem  uint   `json:"defaultMem"`
			Protected   bool   `json:"protected"`
		} `json:"items"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return c.fail(err)
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "NAME\tVERSION\tIMAGE\tUSER\tCPU\tMEM\tPROTECTED\tARCH")
	for _, item := range resp.Items {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%d\t%dMiB\t%v\t%s\n",
			item.Name, item.Version, item.Image, item.DefaultUser, item.DefaultCpu, item.DefaultMem, item.Protected, dash(item.Arch))
	}
	_ = w.Flush()
	return 0
}

func (c *commands) templateDelete(args []string) int {
	if len(args) == 0 {
		return c.missing("template delete <name> [--force]")
	}
	path := "/api/v1/template/" + args[0]
	if len(args) == 2 && args[1] == "--force" {
		path += "?force=true"
	} else if len(args) != 1 {
		return c.missing("template delete <name> [--force]")
	}
	raw, err := c.client.Delete(path)
	if err != nil {
		return c.fail(err)
	}
	if c.json {
		fmt.Println(string(raw))
		return 0
	}
	fmt.Printf("deleted template %s\n", args[0])
	return 0
}
