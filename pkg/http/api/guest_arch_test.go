package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/danieldin95/lightstar/pkg/cloudinit"
	"github.com/danieldin95/lightstar/pkg/libstar"
	"github.com/danieldin95/lightstar/pkg/schema"
)

func TestGuestPlatform(t *testing.T) {
	for _, tc := range []struct {
		host, guest, arch, driver string
	}{
		{"amd64", "", "x86_64", "kvm"},
		{"x86_64", "x86", "x86_64", "kvm"},
		{"arm64", "", "aarch64", "kvm"},
		{"aarch64", "ARM64", "aarch64", "kvm"},
		{"x86_64", "arm64", "aarch64", "qemu"},
		{"aarch64", "amd64", "", ""},
		{"amd64", "unsupported", "", ""},
		{"", "arm64", "", ""},
	} {
		t.Run(tc.host+"-"+tc.guest, func(t *testing.T) {
			conf := &schema.Instance{Name: "vm", Arch: tc.guest, Type: "untrusted", MaxCpu: 2, MaxMem: 2097152}
			err := prepareGuestPlatform(conf, tc.host)
			if tc.driver == "" {
				if err == nil {
					t.Fatal("unsupported platform was accepted")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var created []string
			dom, err := buildInstanceXML(conf, t.TempDir(), &created)
			if err != nil {
				t.Fatal(err)
			}
			if dom.Type != tc.driver || dom.OS.Type.Arch != tc.arch {
				t.Fatalf("got %s/%s, want %s/%s", dom.Type, dom.OS.Type.Arch, tc.driver, tc.arch)
			}
			if tc.driver == "kvm" && dom.CPU.Mode != "host-passthrough" {
				t.Fatalf("native CPU = %+v", dom.CPU)
			}
			if tc.arch == "x86_64" && (dom.Features.Apic == nil || dom.Devices.Video.Model.Type != "qxl") {
				t.Fatal("missing PC devices")
			}
			if tc.arch == "aarch64" && (dom.OS.Type.Machine != "virt" || dom.OS.Firmware != "efi") {
				t.Fatalf("ARM OS = %+v", dom.OS)
			}
		})
	}
}

func TestARMGuestXML(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "qemu-img"), []byte("#!/bin/sh\nexit 0\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	old := writeCloudInitSeed
	t.Cleanup(func() { writeCloudInitSeed = old })
	writeCloudInitSeed = func(_ cloudinit.Config, dir string) (string, error) {
		return filepath.Join(dir, "seed.iso"), nil
	}
	conf := &schema.Instance{
		Name: "arm", Family: "ubuntu", Arch: "arm64", CpuMode: "host-passthrough", MaxCpu: 2, MaxMem: 2097152,
		Disks: []schema.Disk{{Source: "/dev/sr0"}, {Size: "3", SizeUnit: "GiB"}}, Interfaces: []schema.Interface{{Source: "virbr0"}},
		CloudInit: &schema.CloudInit{},
	}
	if err := prepareGuestPlatform(conf, "x86_64"); err != nil {
		t.Fatal(err)
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var created []string
	dom, err := buildInstanceXML(conf, dir, &created)
	if err != nil {
		t.Fatal(err)
	}
	xml := libstar.XML.Encode(dom)
	for _, want := range []string{`type="qemu"`, `arch="aarch64"`, `machine="virt"`, `firmware="efi"`,
		`<model>cortex-a72</model>`, `model="virtio-scsi"`, `bus="scsi"`, `dev="sda"`, `dev="sdb"`,
		`bus="virtio"`, `dev="vda"`, `type="virtio"`, `org.qemu.guest_agent.0`, `console.log`} {
		if !strings.Contains(xml, want) {
			t.Fatalf("missing %s in %s", want, xml)
		}
	}
	for _, unwanted := range []string{"host-passthrough", "apic", "pae", "ich6", "qxl", "spice", "pci-bridge", "rtl8139", `bus="ide"`, `<address type="pci"`} {
		if strings.Contains(xml, unwanted) {
			t.Fatalf("unexpected %s in %s", unwanted, xml)
		}
	}
}

func TestImageArchitecture(t *testing.T) {
	password := automationFixture(t)
	dir := withImageDatastore(t)
	if err := os.WriteFile(filepath.Join(dir, "arm.raw"), []byte("disk"), 0600); err != nil {
		t.Fatal(err)
	}
	router := v1Router()
	for _, tc := range []struct {
		arch   string
		status int
	}{{"bad", 422}, {"arm64", 201}} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, basicRequest("POST", "http://lightstar/api/v1/image", "admin", password,
			`{"name":"arm","datastore":"ds1","file":"arm.raw","arch":"`+tc.arch+`"}`))
		if w.Code != tc.status {
			t.Fatalf("register %s = %d: %s", tc.arch, w.Code, w.Body.String())
		}
	}
	seedTemplate(t, "arm-template", "arm", false)
	named := &schema.Instance{Image: "arm"}
	if _, _, err := applyCatalogSource(named); err != nil || named.Arch != "aarch64" ||
		len(named.Disks) != 1 || named.Disks[0].Source != "ds1:/arm.raw" || named.Labels[TemplateLabel] != "" {
		t.Fatalf("guest from named image = %+v, %v", named, err)
	}
	if _, code, err := applyCatalogSource(&schema.Instance{Image: "arm", Arch: "x86"}); err == nil || code != "arch_mismatch" {
		t.Fatalf("conflicting image architecture = %s, %v", code, err)
	}
	direct := &schema.Instance{Disks: []schema.Disk{{Source: "ds1:/arm.raw"}}}
	if err := prepareGuestPlatform(direct, "amd64"); err != nil || direct.Type != "qemu" || direct.Arch != "aarch64" {
		t.Fatalf("direct image platform = %s/%s, %v", direct.Arch, direct.Type, err)
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("POST", "http://lightstar/api/v1/template", "admin", password,
		`{"name":"wrong","image":"arm","arch":"x86_64"}`))
	if w.Code != 422 || !strings.Contains(w.Body.String(), "arch_mismatch") {
		t.Fatalf("conflicting template = %d: %s", w.Code, w.Body.String())
	}
	if items := localCatalogTemplates().Items; len(items) != 1 || items[0].Arch != "aarch64" {
		t.Fatalf("federated templates = %+v", items)
	}
	if catalog := collectCatalogFacts(); catalog.ImageArch["arm"] != "aarch64" || catalog.TemplateArch["arm-template"] != "aarch64" {
		t.Fatalf("catalog architectures = %+v", catalog)
	}
	conf := &schema.Instance{Template: "arm-template"}
	if _, _, err := applyTemplate(conf); err != nil || conf.Arch != "aarch64" {
		t.Fatalf("template architecture = %q, %v", conf.Arch, err)
	}
	conf = &schema.Instance{Template: "arm-template", Arch: "amd64"}
	if status, code, err := applyTemplate(conf); err == nil || status != http.StatusUnprocessableEntity || code != "arch_mismatch" {
		t.Fatalf("template mismatch = %d %s %v", status, code, err)
	}
	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("POST", "http://lightstar/api/v1/image", "admin", password,
		`{"name":"ambiguous","datastore":"ds1","file":"arm.raw","arch":"x86_64"}`))
	if w.Code != http.StatusCreated {
		t.Fatalf("register second record = %d: %s", w.Code, w.Body.String())
	}
	direct.Arch = ""
	if err := prepareGuestPlatform(direct, "amd64"); err == nil {
		t.Fatal("accepted conflicting architectures for the same backing file")
	}
}

func TestEnvironmentPlacementArchitectures(t *testing.T) {
	cluster := clusterApiFixture(t)
	addNode := func(name, arch string) {
		server, _ := fakeFederationNode(t, map[string]http.HandlerFunc{
			"GET /api/v1/node/facts": func(w http.ResponseWriter, r *http.Request) {
				writeTestJSON(t, w, schema.NodeFacts{
					CPU: schema.NodeCPU{Arch: arch},
					Catalog: &schema.NodeCatalog{
						Images: []string{"pc"}, ImageArch: map[string]string{"pc": "x86_64"},
						Templates: []string{"arm"}, TemplateArch: map[string]string{"arm": "aarch64"},
					},
				})
			},
		})
		injectNode(t, cluster, schema.ClusterNode{Name: name, URL: server.URL, Status: schema.NodeStatus{State: schema.NodeStateReady}})
	}
	arm := []schema.ClusterEnvironmentMember{{Template: "arm"}}
	mixed := append(arm, schema.ClusterEnvironmentMember{Image: "pc"})
	addNode("a-arm", "aarch64")
	if _, status, _, err := pickClusterEnvironmentNode(mixed); err == nil || status != 422 {
		t.Fatalf("mixed environment on ARM = %d, %v", status, err)
	}
	addNode("b-x86", "x86_64")
	if node, _, _, err := pickClusterEnvironmentNode(mixed); err != nil || node != "b-x86" {
		t.Fatalf("mixed placement = %s, %v", node, err)
	}
	addNode("a-0-x86", "x86_64")
	if node, _, _, err := pickClusterEnvironmentNode(arm); err != nil || node != "a-arm" {
		t.Fatalf("native ARM placement = %s, %v", node, err)
	}
}
