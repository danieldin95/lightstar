package cloudinit

import (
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
