package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"text/tabwriter"
)

func (c *commands) image(args []string) int {
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, "usage: startctl image register|list|delete ...\n")
		return 2
	}
	switch args[0] {
	case "register":
		return c.imageRegister(args[1:])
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
	var image struct {
		Name      string `json:"name"`
		Datastore string `json:"datastore"`
		File      string `json:"file"`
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
	fmt.Printf("format     %s\n", image.Format)
	fmt.Printf("size       %s\n", humanBytes(image.Size))
	fmt.Printf("sha256     %s\n", image.Sha256)
	return 0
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
			Format    string `json:"format"`
			Size      uint64 `json:"size"`
		} `json:"items"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return c.fail(err)
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "NAME\tDATASTORE\tFILE\tFORMAT\tSIZE")
	for _, item := range resp.Items {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", item.Name, item.Datastore, item.File, item.Format, humanBytes(item.Size))
	}
	_ = w.Flush()
	return 0
}

func (c *commands) imageDelete(args []string) int {
	if len(args) == 0 {
		return c.missing("image delete <name> [--force]")
	}
	path := "/api/v1/image/" + args[0]
	if len(args) == 2 && args[1] == "--force" {
		path += "?force=true"
	} else if len(args) != 1 {
		return c.missing("image delete <name> [--force]")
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
		fmt.Fprint(os.Stderr, "usage: startctl template create|list|delete ...\n")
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
	fmt.Fprintln(w, "NAME\tVERSION\tIMAGE\tUSER\tCPU\tMEM\tPROTECTED")
	for _, item := range resp.Items {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%d\t%dMiB\t%v\n",
			item.Name, item.Version, item.Image, item.DefaultUser, item.DefaultCpu, item.DefaultMem, item.Protected)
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
