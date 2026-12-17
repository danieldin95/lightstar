package cloudinit

import (
	"os/exec"
	"strings"
	"testing"
)

func TestRenderUserDataDefaults(t *testing.T) {
	data, err := RenderUserData(Config{Hostname: "ci-1", User: "ubuntu", SSHKeys: []string{"ssh-ed25519 AAAA test"}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(data, "#cloud-config\n") {
		t.Fatalf("missing cloud-config header: %q", data)
	}
	for _, want := range []string{"hostname: ci-1", "name: ubuntu", "ssh_authorized_keys:", "ssh-ed25519 AAAA test", "ssh_pwauth: false"} {
		if !strings.Contains(data, want) {
			t.Fatalf("user-data missing %q:\n%s", want, data)
		}
	}
}

func TestRenderUserDataMerge(t *testing.T) {
	custom := "hostname: override\npackages:\n  - nginx\n"
	data, err := RenderUserData(Config{Hostname: "ci-1", UserData: custom, SSHKeys: []string{"ssh-rsa KEY"}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(data, "hostname: override") {
		t.Fatalf("custom hostname missing:\n%s", data)
	}
	if !strings.Contains(data, "nginx") {
		t.Fatalf("custom packages missing:\n%s", data)
	}
	if !strings.Contains(data, "ssh-rsa KEY") {
		t.Fatalf("generated ssh key missing:\n%s", data)
	}
}

func TestRenderUserDataInvalid(t *testing.T) {
	if _, err := RenderUserData(Config{Hostname: "x", UserData: "users: ["}); err == nil {
		t.Fatal("invalid userData accepted")
	}
}

func TestRenderMetaData(t *testing.T) {
	data := RenderMetaData(Config{Hostname: "ci-1"})
	for _, want := range []string{"instance-id: lightstar-ci-1", "local-hostname: ci-1"} {
		if !strings.Contains(data, want) {
			t.Fatalf("meta-data missing %q: %s", want, data)
		}
	}
}

func TestWriteSeedRequiresTool(t *testing.T) {
	oldLook, oldRun := lookPath, runCmd
	defer func() { lookPath, runCmd = oldLook, oldRun }()
	lookPath = func(name string) (string, error) { return "", &notFound{} }
	if _, err := WriteSeed(Config{Hostname: "x"}, t.TempDir()); err == nil ||
		!strings.Contains(err.Error(), "genisoimage") {
		t.Fatalf("missing tool error = %v", err)
	}
}

type notFound struct{}

func (notFound) Error() string { return "not found" }

func TestEnvironmentNetwork(t *testing.T) {
	data, err := EnvironmentNetwork("52:54:00:11:22:33", "52:54:00:44:55:66", "10.77.0.2/24", 1450)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, want := range []string{
		"version: 2",
		"macaddress:",
		"52:54:00:11:22:33",
		"52:54:00:44:55:66",
		"dhcp4: true",
		"dhcp4: false",
		"addresses:",
		"10.77.0.2/24",
		"mtu: 1450",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("network-config missing %q:\n%s", want, text)
		}
	}
	for _, unwanted := range []string{"gateway", "nameservers", "10.77.0.1"} {
		if strings.Contains(text, unwanted) {
			t.Fatalf("private network-config must not contain %q:\n%s", unwanted, text)
		}
	}
}

func TestWriteSeedIncludesNetworkConfig(t *testing.T) {
	oldLook, oldRun := lookPath, runCmd
	defer func() { lookPath, runCmd = oldLook, oldRun }()
	var args []string
	lookPath = func(name string) (string, error) { return "/usr/bin/genisoimage", nil }
	runCmd = func(name string, argv ...string) *exec.Cmd {
		args = append([]string(nil), argv...)
		output := ""
		for i := 0; i+1 < len(argv); i++ {
			if argv[i] == "-output" {
				output = argv[i+1]
			}
		}
		if output == "" {
			t.Fatalf("seed command has no -output: %v", argv)
		}
		return exec.Command("touch", output)
	}
	dir := t.TempDir()
	network, err := EnvironmentNetwork("52:54:00:11:22:33", "52:54:00:44:55:66", "10.77.0.2/24", 1450)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := WriteSeed(Config{Hostname: "lab", NetworkConfig: network}, dir); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(args, " "), "network-config") {
		t.Fatalf("seed command does not include network-config: %v", args)
	}
}
