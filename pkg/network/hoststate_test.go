package network

import (
	"os"
	"path/filepath"
	"testing"
)

func TestHostState(t *testing.T) {
	dir := t.TempDir()
	state := &HostState{}
	if err := state.Load(dir); err != nil {
		t.Fatalf("load missing state: %v", err)
	}
	if state.Exists() {
		t.Fatal("missing state must not report exists")
	}

	if err := state.AddBridge("br-lt"); err != nil {
		t.Fatalf("add bridge: %v", err)
	}
	if err := state.SetBridgeSTP("br-lt", true); err != nil {
		t.Fatalf("set stp: %v", err)
	}
	if err := state.AddBridgeMember("br-lt", "p2p1", 100); err != nil {
		t.Fatalf("add member: %v", err)
	}
	if err := state.AddBridgeMember("br-lt", "p2p1", 100); err != nil {
		t.Fatalf("duplicate member: %v", err)
	}
	if err := state.AddBridgeLink("br-lt", "p2p1_1"); err != nil {
		t.Fatalf("add link: %v", err)
	}
	if err := state.AddBridgeVxlan("br-lt", VxlanConfig{Name: "vx-lt", VNI: 100, Remote: "10.0.0.1", Port: 4789}); err != nil {
		t.Fatalf("add vxlan: %v", err)
	}
	if err := state.SetSRIOV("p2p1", 8); err != nil {
		t.Fatalf("set sriov: %v", err)
	}

	// A bridge not created through LightStar must not be recorded.
	if err := state.AddBridgeMember("br-ext", "eth3", 0); err != nil {
		t.Fatalf("add external member: %v", err)
	}
	if state.Manages("br-ext") {
		t.Fatal("external bridge was recorded")
	}

	reloaded := &HostState{}
	if err := reloaded.Load(dir); err != nil {
		t.Fatalf("reload: %v", err)
	}
	if !reloaded.Exists() || !reloaded.Manages("br-lt") {
		t.Fatalf("reloaded state lost br-lt: %+v", reloaded)
	}
	st := reloaded.Bridges["br-lt"]
	if st == nil {
		t.Fatal("br-lt missing after reload")
	}
	if !st.STP || len(st.Members) != 1 || st.Members[0].Parent != "p2p1" ||
		st.Members[0].VLAN != 100 {
		t.Fatalf("unexpected bridge state: %+v", *st)
	}
	if len(st.Links) != 1 || st.Links[0] != "p2p1_1" {
		t.Fatalf("unexpected links: %+v", st.Links)
	}
	if len(st.Vxlans) != 1 || st.Vxlans[0].VNI != 100 {
		t.Fatalf("unexpected vxlans: %+v", st.Vxlans)
	}
	if reloaded.SRIOV["p2p1"] != 8 {
		t.Fatalf("sriov p2p1 = %d, want 8", reloaded.SRIOV["p2p1"])
	}

	if err := reloaded.RemoveBridgeLink("br-lt", "p2p1_1"); err != nil {
		t.Fatalf("remove link: %v", err)
	}
	if err := reloaded.RemoveBridge("br-lt"); err != nil {
		t.Fatalf("remove bridge: %v", err)
	}
	final := &HostState{}
	if err := final.Load(dir); err != nil {
		t.Fatalf("reload after remove: %v", err)
	}
	if final.Manages("br-lt") {
		t.Fatal("br-lt still recorded after removal")
	}
}

func TestHostApplyReportsMissingPF(t *testing.T) {
	original := sysClassNet
	sysClassNet = t.TempDir()
	t.Cleanup(func() { sysClassNet = original })
	state := &HostState{SRIOV: map[string]int{"missing-pf": 4}}
	if err := state.Apply(); err == nil {
		t.Fatal("missing PF must block dependent resource startup")
	}
}

func TestSeedSRIOVRetriesFailedPersistence(t *testing.T) {
	root := t.TempDir()
	device := filepath.Join(root, "pf0", "device")
	if err := os.MkdirAll(device, 0700); err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]string{"sriov_totalvfs": "8", "sriov_numvfs": "4"} {
		if err := os.WriteFile(filepath.Join(device, name), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	original := sysClassNet
	sysClassNet = root
	t.Cleanup(func() { sysClassNet = original })
	dir := t.TempDir()
	state := &HostState{path: filepath.Join(dir, "missing", "host.json")}
	if err := state.SeedSRIOV(); err == nil {
		t.Fatal("missing persistence error")
	}
	if len(state.SRIOV) != 0 {
		t.Fatal("failed seed prevents retry")
	}
	state.path = filepath.Join(dir, "host.json")
	if err := state.SeedSRIOV(); err != nil {
		t.Fatal(err)
	}
	reloaded := &HostState{}
	if err := reloaded.Load(dir); err != nil {
		t.Fatal(err)
	}
	if reloaded.SRIOV["pf0"] != 4 {
		t.Fatal("retry failed to persist VF count")
	}
}
