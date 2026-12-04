package network

import (
	"os"
	"path/filepath"
	"testing"
)

func TestListSRIOV(t *testing.T) {
	root := t.TempDir()
	device := filepath.Join(root, "devices", "0000:00:02.0")
	vf0 := filepath.Join(root, "devices", "0000:00:02.1")
	vf1 := filepath.Join(root, "devices", "0000:00:02.2")
	driver := filepath.Join(root, "drivers", "ice")
	for _, dir := range []string{device, vf0, vf1, driver,
		filepath.Join(vf0, "net", "eth0v0"), filepath.Join(vf1, "net", "eth0v1")} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	writeTestFile(t, filepath.Join(device, "sriov_totalvfs"), "4\n")
	writeTestFile(t, filepath.Join(device, "sriov_numvfs"), "2\n")
	writeTestFile(t, filepath.Join(root, "eth0", "operstate"), "up\n")
	writeTestFile(t, filepath.Join(vf0, "net", "eth0v0", "address"), "aa:bb:cc:dd:ee:01\n")
	writeTestFile(t, filepath.Join(vf0, "net", "eth0v0", "operstate"), "up\n")
	writeTestFile(t, filepath.Join(vf1, "net", "eth0v1", "address"), "aa:bb:cc:dd:ee:02\n")
	writeTestFile(t, filepath.Join(vf1, "net", "eth0v1", "operstate"), "down\n")
	for _, link := range []struct{ path, target string }{
		{filepath.Join(root, "eth0", "device"), "../devices/0000:00:02.0"},
		{filepath.Join(device, "driver"), "../../drivers/ice"},
		{filepath.Join(device, "virtfn0"), "../0000:00:02.1"},
		{filepath.Join(device, "virtfn1"), "../0000:00:02.2"},
		{filepath.Join(root, "eth0v0"), "devices/0000:00:02.1/net/eth0v0"},
		{filepath.Join(root, "eth0v1"), "devices/0000:00:02.2/net/eth0v1"},
	} {
		if err := os.Symlink(link.target, link.path); err != nil {
			t.Fatal(err)
		}
	}

	ports, err := listSRIOV(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(ports) != 1 {
		t.Fatalf("expected 1 PF, got %d", len(ports))
	}
	pf := ports[0]
	if pf.Name != "eth0" || pf.PCI != "0000:00:02.0" || pf.Driver != "ice" ||
		pf.TotalVFs != 4 || pf.NumVFs != 2 || !pf.LinkUp {
		t.Fatalf("unexpected PF: %+v", pf)
	}
	if len(pf.VFs) != 2 {
		t.Fatalf("expected 2 VFs, got %d", len(pf.VFs))
	}
	if pf.VFs[0].Name != "eth0v0" || pf.VFs[0].PCI != "0000:00:02.1" ||
		pf.VFs[0].MAC != "aa:bb:cc:dd:ee:01" || pf.VFs[0].State != "up" {
		t.Fatalf("unexpected VF0: %+v", pf.VFs[0])
	}
	if pf.VFs[1].Name != "eth0v1" || pf.VFs[1].State != "down" {
		t.Fatalf("unexpected VF1: %+v", pf.VFs[1])
	}
}

func TestListSRIOVIgnoresPlainNICs(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "eth0"), 0755); err != nil {
		t.Fatal(err)
	}
	ports, err := listSRIOV(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(ports) != 0 {
		t.Fatalf("expected no SR-IOV PFs, got %+v", ports)
	}
}

func writeTestFile(t *testing.T, path, value string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(value), 0644); err != nil {
		t.Fatal(err)
	}
}

func TestSetSRIOVNumVFs(t *testing.T) {
	root := t.TempDir()
	device := filepath.Join(root, "devices", "0000:00:02.0")
	if err := os.MkdirAll(device, 0755); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(device, "sriov_totalvfs"), "4\n")
	writeTestFile(t, filepath.Join(device, "sriov_numvfs"), "0\n")
	if err := os.MkdirAll(filepath.Join(root, "eth0"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../devices/0000:00:02.0", filepath.Join(root, "eth0", "device")); err != nil {
		t.Fatal(err)
	}
	if err := setSRIOVNumVFs(root, "eth0", 2); err != nil {
		t.Fatal(err)
	}
	if got := readSysText(filepath.Join(device, "sriov_numvfs")); got != "2" {
		t.Fatalf("sriov_numvfs = %q, want 2", got)
	}
	if err := setSRIOVNumVFs(root, "eth0", 5); err != ErrSRIOVCount {
		t.Fatalf("expected ErrSRIOVCount, got %v", err)
	}
	if err := setSRIOVNumVFs(root, "missing", 1); err != ErrSRIOVNotFound {
		t.Fatalf("expected ErrSRIOVNotFound, got %v", err)
	}
}

func TestListPhysical(t *testing.T) {
	root := t.TempDir()
	eth0 := filepath.Join(root, "devices", "0000:00:02.0")
	eth1 := filepath.Join(root, "devices", "0000:00:03.0")
	vf := filepath.Join(root, "devices", "0000:00:02.1")
	for _, dir := range []string{eth0, eth1, vf} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	writeTestFile(t, filepath.Join(eth0, "sriov_totalvfs"), "4\n")
	writeTestFile(t, filepath.Join(eth0, "sriov_numvfs"), "1\n")
	for _, dir := range []string{filepath.Join(root, "eth0"), filepath.Join(root, "eth1"), filepath.Join(root, "eth0v0"), filepath.Join(root, "lo")} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	writeTestFile(t, filepath.Join(root, "eth0", "address"), "aa:bb:cc:dd:ee:00\n")
	writeTestFile(t, filepath.Join(root, "eth0", "mtu"), "1500\n")
	writeTestFile(t, filepath.Join(root, "eth0", "operstate"), "up\n")
	writeTestFile(t, filepath.Join(root, "eth1", "address"), "aa:bb:cc:dd:ee:01\n")
	writeTestFile(t, filepath.Join(root, "eth1", "mtu"), "9000\n")
	writeTestFile(t, filepath.Join(root, "eth1", "operstate"), "down\n")
	for _, link := range []struct{ path, target string }{
		{filepath.Join(root, "eth0", "device"), "../devices/0000:00:02.0"},
		{filepath.Join(root, "eth1", "device"), "../devices/0000:00:03.0"},
		{filepath.Join(root, "eth0v0", "device"), "../devices/0000:00:02.1"},
		{filepath.Join(vf, "physfn"), "../0000:00:02.0"},
		{filepath.Join(eth0, "virtfn0"), "../0000:00:02.1"},
		{filepath.Join(vf, "net", "eth0v0"), "../net/eth0v0"},
	} {
		if err := os.MkdirAll(filepath.Dir(link.path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(link.target, link.path); err != nil {
			t.Fatal(err)
		}
	}
	items, err := listPhysical(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 {
		t.Fatalf("expected 2 physical interfaces, got %+v", items)
	}
	if items[0].Name != "eth0" || !items[0].SRIOVCapable || items[0].TotalVFs != 4 ||
		items[0].NumVFs != 1 || items[0].MTU != 1500 || !items[0].LinkUp {
		t.Fatalf("unexpected eth0: %+v", items[0])
	}
	if items[1].Name != "eth1" || items[1].SRIOVCapable || items[1].MTU != 9000 || items[1].LinkUp {
		t.Fatalf("unexpected eth1: %+v", items[1])
	}
}
