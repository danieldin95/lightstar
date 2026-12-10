package diagnostics

import (
	"strings"
	"testing"

	"github.com/danieldin95/lightstar/pkg/bootstrap"
)

func healthyInput() Input {
	return Input{
		InstanceUUID:  "uuid-1",
		InstanceName:  "ci-1",
		State:         "running",
		AgeSeconds:    120,
		Ready:         true,
		IP:            "10.0.0.12",
		SSHReachable:  true,
		GuestAgent:    "ok",
		HasConsoleLog: true,
		Console:       "Linux version 5.15.0\nlogin: ",
	}
}

func TestClassifyHealthy(t *testing.T) {
	report := Classify(healthyInput())
	if report.ErrorClass != ClassNone || report.EnvSide || report.SuggestedAction != ActionNone {
		t.Fatalf("report = %+v", report)
	}
	if report.Stage != "" || report.CapturedAt == "" || report.Classifier != ClassifierVersion {
		t.Fatalf("report = %+v", report)
	}
	if len(report.EvidenceRefs) == 0 {
		t.Fatal("healthy report has no evidence refs")
	}
}

func TestClassifyBootInProgress(t *testing.T) {
	in := healthyInput()
	in.Ready, in.SSHReachable, in.IP = false, false, ""
	report := Classify(in)
	if report.ErrorClass != ClassBootInProgress || !report.Pending || report.SuggestedAction != ActionWait {
		t.Fatalf("report = %+v", report)
	}
	if !report.EnvSide {
		t.Fatal("pending boot should still be an environment observation")
	}
}

func TestClassifyBootstrapInProgress(t *testing.T) {
	in := healthyInput()
	in.Bootstrap = bootstrap.Status{Stage: "clone", State: "running"}
	report := Classify(in)
	if report.ErrorClass != ClassBootstrapInProgress || !report.Pending || report.SuggestedAction != ActionWait {
		t.Fatalf("report = %+v", report)
	}
	if !contains(report.EvidenceRefs, "bootstrap:clone") {
		t.Fatalf("evidence = %v", report.EvidenceRefs)
	}
}

func TestClassifyBootstrapTimeout(t *testing.T) {
	in := healthyInput()
	in.Bootstrap = bootstrap.Status{Stage: "clone", State: "running"}
	in.BootstrapAgeSeconds = 1200
	report := Classify(in)
	if report.ErrorClass != ClassBootstrapTimeout || report.SuggestedAction != ActionRetry || !report.EnvSide {
		t.Fatalf("report = %+v", report)
	}
}

func TestClassifyGuestStopped(t *testing.T) {
	in := healthyInput()
	in.State, in.Ready, in.SSHReachable = "shutoff", false, false
	report := Classify(in)
	if report.ErrorClass != ClassGuestStopped || report.SuggestedAction != ActionReprovision || !report.EnvSide {
		t.Fatalf("report = %+v", report)
	}
}

func TestClassifyUnknownState(t *testing.T) {
	in := healthyInput()
	in.State = ""
	report := Classify(in)
	if report.ErrorClass != ClassUnknown || report.EnvSide {
		t.Fatalf("report = %+v", report)
	}
}

func TestClassifyDiskMissing(t *testing.T) {
	in := healthyInput()
	in.Disks = []DiskFact{{Path: "/lightstar/datastore/01/ci-1/disk0.qcow2", Present: false}}
	report := Classify(in)
	if report.ErrorClass != ClassDiskMissing || report.SuggestedAction != ActionReprovision || !report.EnvSide {
		t.Fatalf("report = %+v", report)
	}
	if !contains(report.EvidenceRefs, "disk:/lightstar/datastore/01/ci-1/disk0.qcow2") {
		t.Fatalf("evidence = %v", report.EvidenceRefs)
	}
}

func TestClassifyBootstrapFailuresAreNotEnvSide(t *testing.T) {
	cases := []struct {
		stage string
		class Class
	}{
		{"clone", ClassBootstrapCloneFailed},
		{"post-create", ClassBootstrapPostCreateFailed},
	}
	for _, c := range cases {
		t.Run(c.stage, func(t *testing.T) {
			in := healthyInput()
			in.Bootstrap = bootstrap.Status{Stage: c.stage, State: "failed", ExitCode: 128}
			report := Classify(in)
			if report.ErrorClass != c.class || report.EnvSide || report.ExitCode != 128 {
				t.Fatalf("report = %+v", report)
			}
			if report.SuggestedAction != ActionNone {
				t.Fatalf("action = %q, want none for a guest-internal failure", report.SuggestedAction)
			}
		})
	}
}

func TestClassifyNetworkAndSSHFaults(t *testing.T) {
	in := healthyInput()
	in.Ready, in.SSHReachable, in.IP = false, false, ""
	in.AgeSeconds = 600
	report := Classify(in)
	if report.ErrorClass != ClassNetworkNoIP || report.SuggestedAction != ActionRetry || !report.EnvSide {
		t.Fatalf("no-ip report = %+v", report)
	}

	// A guest that produced no console output at all is a boot failure, not
	// merely a network failure.
	in.Console = ""
	if report := Classify(in); report.ErrorClass != ClassBootTimeout || report.SuggestedAction != ActionRetry {
		t.Fatalf("empty-console report = %+v", report)
	}

	in = healthyInput()
	in.Ready, in.SSHReachable = false, false
	in.AgeSeconds = 600
	report = Classify(in)
	if report.ErrorClass != ClassSSHUnreachable || report.SuggestedAction != ActionRetry {
		t.Fatalf("ssh report = %+v", report)
	}

	// Inside the grace window an unreachable SSH is still pending.
	in.AgeSeconds = 30
	report = Classify(in)
	if report.ErrorClass != ClassBootInProgress || !report.Pending {
		t.Fatalf("early ssh report = %+v", report)
	}
}

func TestClassifyCloudInitFailure(t *testing.T) {
	in := healthyInput()
	in.Ready, in.SSHReachable, in.IP = false, false, ""
	in.AgeSeconds = 600
	in.Console = "Linux version 5.15.0\nCloud-init v. 24.1 failed to apply network config\nlogin:"
	report := Classify(in)
	if report.ErrorClass != ClassCloudInitFailed || report.SuggestedAction != ActionReprovision {
		t.Fatalf("report = %+v", report)
	}
	if !strings.Contains(report.Detail, "failed") {
		t.Fatalf("detail = %q", report.Detail)
	}

	// The routine "0 errors" summary is not a failure.
	in.Console = "Cloud-init v. 24.1 finished. 0 errors\n"
	if report := Classify(in); report.ErrorClass != ClassNetworkNoIP {
		t.Fatalf("false cloud-init failure: %+v", report)
	}
}

func TestClassifyNoConsole(t *testing.T) {
	in := healthyInput()
	in.HasConsoleLog = false
	in.Ready, in.SSHReachable, in.IP = false, false, ""
	in.AgeSeconds = 600
	report := Classify(in)
	if report.ErrorClass != ClassNetworkNoIP {
		t.Fatalf("report = %+v", report)
	}
	if contains(report.EvidenceRefs, "log:console.log") {
		t.Fatal("evidence references a missing console log")
	}
}

func contains(items []string, want string) bool {
	for _, item := range items {
		if item == want {
			return true
		}
	}
	return false
}
