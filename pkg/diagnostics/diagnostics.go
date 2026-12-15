// Package diagnostics turns the facts LightStar owns (domain state, serial
// console, bootstrap markers, disk presence and network readiness) into a
// stable environment-side verdict: error class, stage, exit code and suggested
// action. It deliberately does not classify business/test failures; that is the
// AI control loop's job. The vocabulary here is versioned and additive.
package diagnostics

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/danieldin95/lightstar/pkg/bootstrap"
)

// ClassifierVersion identifies the classification rules. Consumers may store
// it next to an attribution to explain which rules produced a verdict.
const ClassifierVersion = "lightstar/env/1"

// Class is the stable environment-failure vocabulary.
type Class string

const (
	// ClassNone means the environment looks healthy enough for the test to run.
	ClassNone Class = "none"
	// ClassBootInProgress means the guest has not been up long enough to judge.
	ClassBootInProgress Class = "boot_in_progress"
	// ClassBootstrapInProgress means the guest is up but clone/post-create runs.
	ClassBootstrapInProgress Class = "bootstrap_in_progress"
	// ClassGuestStopped means the domain is shut off, crashed or otherwise down.
	ClassGuestStopped Class = "guest_stopped"
	// ClassGuestMissing means the environment record has no live guest.
	ClassGuestMissing Class = "guest_missing"
	// ClassBootTimeout means the guest did not reach a usable network in time.
	ClassBootTimeout Class = "boot_timeout"
	// ClassCloudInitFailed means cloud-init reported a failure in the console.
	ClassCloudInitFailed Class = "cloud_init_failed"
	// ClassBootstrapCloneFailed means the project clone exited non-zero.
	ClassBootstrapCloneFailed Class = "bootstrap_clone_failed"
	// ClassBootstrapPostCreateFailed means the post-create hook exited non-zero.
	ClassBootstrapPostCreateFailed Class = "bootstrap_post_create_failed"
	// ClassBootstrapTimeout means the bootstrap stopped reporting progress.
	ClassBootstrapTimeout Class = "bootstrap_timeout"
	// ClassDiskMissing means a disk backing file of the guest is gone.
	ClassDiskMissing Class = "disk_missing"
	// ClassNetworkNoIP means the guest is running but has no usable address.
	ClassNetworkNoIP Class = "network_no_ip"
	// ClassSSHUnreachable means the guest has an address but SSH refuses.
	ClassSSHUnreachable Class = "ssh_unreachable"
	// ClassUnknown means the facts did not match a known environment fault.
	ClassUnknown Class = "unknown"
)

// Action is the environment-side suggestion the control loop may pass through
// without a model call.
type Action string

const (
	ActionNone         Action = "none"
	ActionWait         Action = "wait"
	ActionRetry        Action = "retry"
	ActionReprovision  Action = "reprovision"
	ActionEscalate     Action = "escalate"
	ActionCheckConsole Action = "check_console"
)

// Defaults bound how long a guest may take before its state is a fault. They
// are variables so tests and operators can tighten them.
var (
	// DefaultGraceSeconds is the boot/readiness grace before "not ready" turns
	// into boot_timeout, network_no_ip or ssh_unreachable.
	DefaultGraceSeconds int64 = 180
	// DefaultBootstrapGraceSeconds is how long the bootstrap transcript may
	// stay unchanged before it is reported as stuck.
	DefaultBootstrapGraceSeconds int64 = 900
)

// DiskFact is one guest disk and whether its backing file still exists.
type DiskFact struct {
	Path    string `json:"path"`
	Present bool   `json:"present"`
}

// Input is the raw fact set the API collects. It is intentionally a plain
// struct so the classifier stays testable without libvirt.
type Input struct {
	InstanceUUID string `json:"instanceUuid"`
	InstanceName string `json:"instanceName"`
	Environment  string `json:"environment,omitempty"`

	State        string `json:"state"`
	AgeSeconds   int64  `json:"ageSeconds"`
	Ready        bool   `json:"ready"`
	IP           string `json:"ip,omitempty"`
	SSHReachable bool   `json:"sshReachable"`
	GuestAgent   string `json:"guestAgent"`

	HasConsoleLog         bool             `json:"hasConsoleLog"`
	Console               string           `json:"-"`
	Bootstrap             bootstrap.Status `json:"bootstrap"`
	Disks                 []DiskFact       `json:"disks,omitempty"`
	GraceSeconds          int64            `json:"graceSeconds,omitempty"`
	BootstrapAgeSeconds   int64            `json:"bootstrapAgeSeconds,omitempty"`
	BootstrapGraceSeconds int64            `json:"bootstrapGraceSeconds,omitempty"`
}

// Observed is the compact observation snapshot returned with the verdict.
type Observed struct {
	State        string `json:"state"`
	AgeSeconds   int64  `json:"ageSeconds"`
	Ready        bool   `json:"ready"`
	IP           string `json:"ip,omitempty"`
	SSHReachable bool   `json:"sshReachable"`
	GuestAgent   string `json:"guestAgent,omitempty"`
	ConsoleLog   bool   `json:"consoleLog"`
}

// Report is the environment-side verdict. EnvSide is false when the failure is
// guest-internal (a failing clone or post-create hook) or cannot be classified,
// so the control loop keeps ownership of the business attribution.
type Report struct {
	Classifier      string   `json:"classifier"`
	InstanceUUID    string   `json:"instanceUuid,omitempty"`
	InstanceName    string   `json:"instanceName,omitempty"`
	Environment     string   `json:"environment,omitempty"`
	ErrorClass      Class    `json:"errorClass"`
	Stage           string   `json:"stage"`
	ExitCode        int      `json:"exitCode"`
	EnvSide         bool     `json:"envSide"`
	SuggestedAction Action   `json:"suggestedAction"`
	Detail          string   `json:"detail,omitempty"`
	Pending         bool     `json:"pending,omitempty"`
	EvidenceRefs    []string `json:"evidenceRefs"`
	Observed        Observed `json:"observed"`
	CapturedAt      string   `json:"capturedAt"`
}

// Classify returns the environment verdict for one guest.
func Classify(in Input) Report {
	grace := in.GraceSeconds
	if grace <= 0 {
		grace = DefaultGraceSeconds
	}
	bootstrapGrace := in.BootstrapGraceSeconds
	if bootstrapGrace <= 0 {
		bootstrapGrace = DefaultBootstrapGraceSeconds
	}
	report := Report{
		Classifier:      ClassifierVersion,
		InstanceUUID:    in.InstanceUUID,
		InstanceName:    in.InstanceName,
		Environment:     in.Environment,
		ErrorClass:      ClassUnknown,
		SuggestedAction: ActionEscalate,
		EvidenceRefs:    []string{},
		Observed: Observed{
			State:        in.State,
			AgeSeconds:   in.AgeSeconds,
			Ready:        in.Ready,
			IP:           in.IP,
			SSHReachable: in.SSHReachable,
			GuestAgent:   in.GuestAgent,
			ConsoleLog:   in.HasConsoleLog,
		},
		CapturedAt: time.Now().Format(time.RFC3339),
	}
	if in.HasConsoleLog {
		report.EvidenceRefs = append(report.EvidenceRefs, "log:console.log")
	}
	report.EvidenceRefs = append(report.EvidenceRefs, "libvirt:state")
	if in.GuestAgent != "" {
		report.EvidenceRefs = append(report.EvidenceRefs, "guest-agent:"+in.GuestAgent)
	}

	finish := func(class Class, stage string, exit int, envSide bool, action Action, detail string) Report {
		report.ErrorClass = class
		report.Stage = stage
		report.ExitCode = exit
		report.EnvSide = envSide
		report.SuggestedAction = action
		report.Detail = detail
		return report
	}

	// A missing backing file is unambiguous and cannot recover by waiting.
	for _, disk := range in.Disks {
		if disk.Present {
			continue
		}
		report.EvidenceRefs = append(report.EvidenceRefs, "disk:"+disk.Path)
		return finish(ClassDiskMissing, "disk", 0, true, ActionReprovision,
			fmt.Sprintf("backing file %s is missing", disk.Path))
	}

	// A failed transcript is a fact; only environment stages are env-side.
	if strings.EqualFold(in.Bootstrap.State, "failed") {
		report.EvidenceRefs = append(report.EvidenceRefs, "bootstrap:"+in.Bootstrap.Stage)
		switch in.Bootstrap.Stage {
		case "clone":
			return finish(ClassBootstrapCloneFailed, "clone", in.Bootstrap.ExitCode, false, ActionNone,
				fmt.Sprintf("git clone exited %d; the project or its credentials need attention", in.Bootstrap.ExitCode))
		case "clone-auto":
			return finish(ClassBootstrapCloneFailed, "clone-auto", in.Bootstrap.ExitCode, false, ActionNone,
				fmt.Sprintf("git clone exited %d; the automation repository or its credentials need attention", in.Bootstrap.ExitCode))
		case "post-create":
			return finish(ClassBootstrapPostCreateFailed, "post-create", in.Bootstrap.ExitCode, false, ActionNone,
				fmt.Sprintf("post-create hook exited %d; the project setup command failed", in.Bootstrap.ExitCode))
		default:
			return finish(ClassUnknown, in.Bootstrap.Stage, in.Bootstrap.ExitCode, false, ActionEscalate,
				fmt.Sprintf("bootstrap stage %q failed with exit %d", in.Bootstrap.Stage, in.Bootstrap.ExitCode))
		}
	}

	// A guest that is down cannot make progress; report it before timing out.
	switch strings.ToLower(strings.TrimSpace(in.State)) {
	case "running", "paused", "pmsuspended", "in shutdown", "shutdown":
		// Still alive; continue with readiness checks.
	case "":
		return finish(ClassUnknown, "runtime", 0, false, ActionEscalate,
			"the domain state could not be read")
	default:
		return finish(ClassGuestStopped, "runtime", 0, true, ActionReprovision,
			fmt.Sprintf("the guest is %s instead of running", in.State))
	}

	if strings.EqualFold(in.Bootstrap.State, "running") {
		report.EvidenceRefs = append(report.EvidenceRefs, "bootstrap:"+in.Bootstrap.Stage)
		if in.BootstrapAgeSeconds >= bootstrapGrace {
			return finish(ClassBootstrapTimeout, "bootstrap", in.Bootstrap.ExitCode, true, ActionRetry,
				fmt.Sprintf("bootstrap stage %q has not reported progress for %ds", in.Bootstrap.Stage, in.BootstrapAgeSeconds))
		}
	}

	if in.IP == "" {
		// No address yet: either still booting or a boot/network fault.
		if in.AgeSeconds < grace {
			report.Pending = true
			report.EvidenceRefs = append(report.EvidenceRefs, "network:readiness")
			return finish(ClassBootInProgress, "boot", 0, true, ActionWait,
				fmt.Sprintf("the guest has been up for %ds and has no address yet", in.AgeSeconds))
		}
		report.EvidenceRefs = append(report.EvidenceRefs, "network:readiness")
		if ok, excerpt := cloudInitFailure(in.Console); ok {
			report.Detail = excerpt
			return finish(ClassCloudInitFailed, "cloud-init", 0, true, ActionReprovision,
				"cloud-init reported a failure before the guest got an address: "+excerpt)
		}
		if in.HasConsoleLog && strings.TrimSpace(in.Console) == "" {
			return finish(ClassBootTimeout, "boot", 0, true, ActionRetry,
				fmt.Sprintf("the guest has been up for %ds with no console output and no address", in.AgeSeconds))
		}
		return finish(ClassNetworkNoIP, "network", 0, true, ActionRetry,
			fmt.Sprintf("the guest has been up for %ds without an address", in.AgeSeconds))
	}

	if !in.SSHReachable {
		if in.AgeSeconds < grace {
			report.Pending = true
			return finish(ClassBootInProgress, "ssh", 0, true, ActionWait,
				fmt.Sprintf("SSH is not reachable yet after %ds", in.AgeSeconds))
		}
		if ok, excerpt := cloudInitFailure(in.Console); ok {
			report.Detail = excerpt
			return finish(ClassCloudInitFailed, "cloud-init", 0, true, ActionReprovision,
				"cloud-init reported a failure before sshd answered: "+excerpt)
		}
		return finish(ClassSSHUnreachable, "ssh", 0, true, ActionRetry,
			fmt.Sprintf("SSH on %s did not answer after %ds", in.IP, in.AgeSeconds))
	}

	if strings.EqualFold(in.Bootstrap.State, "running") {
		report.Pending = true
		return finish(ClassBootstrapInProgress, "bootstrap", in.Bootstrap.ExitCode, true, ActionWait,
			fmt.Sprintf("bootstrap stage %q is still running", in.Bootstrap.Stage))
	}

	// SSH answers and bootstrap is done (or absent): no environment fault.
	return finish(ClassNone, "", 0, false, ActionNone, "")
}

// cloudInitFailure looks for explicit cloud-init failures in a console tail.
// It ignores the routine "0 errors" summary so a successful boot is not
// reported as failed.
func cloudInitFailure(console string) (bool, string) {
	if console == "" {
		return false, ""
	}
	for _, line := range strings.Split(strings.ReplaceAll(console, "\r", ""), "\n") {
		lower := strings.ToLower(line)
		if !strings.Contains(lower, "cloud-init") && !strings.Contains(lower, "cloud_init") {
			continue
		}
		if !failureWord.MatchString(lower) || successSummary.MatchString(lower) {
			continue
		}
		excerpt := strings.TrimSpace(line)
		if len(excerpt) > 240 {
			excerpt = excerpt[:240]
		}
		return true, excerpt
	}
	return false, ""
}

var (
	failureWord    = regexp.MustCompile(`\b(failed|failure|traceback|fatal)\b`)
	successSummary = regexp.MustCompile(`\b(0|no) errors?\b`)
)
