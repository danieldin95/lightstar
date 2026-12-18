package compute

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/danieldin95/lightstar/pkg/libstar"
)

// ParseAgentIPs extracts IPv4 addresses from `virsh domifaddr --source agent`
// output. The table has one interface address per line:
//
//	eth0   52:54:00:aa:bb:cc   ipv4   10.0.0.12/24
func ParseAgentIPs(out string) []string {
	ips := make([]string, 0, 2)
	seen := make(map[string]struct{}, 2)
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 4 || fields[2] != "ipv4" {
			continue
		}
		addr := strings.Split(fields[3], "/")[0]
		if addr == "" || addr == "127.0.0.1" || strings.HasPrefix(addr, "169.254.") {
			continue
		}
		if _, ok := seen[addr]; ok {
			continue
		}
		seen[addr] = struct{}{}
		ips = append(ips, addr)
	}
	return ips
}

// GetAgentIP asks qemu-guest-agent for the first IPv4 address.
func (d *Domain) GetAgentIP() (string, error) {
	out, err := d.run("domifaddr", d.domainRef(), "--source", "agent")
	if err != nil {
		return "", err
	}
	ips := ParseAgentIPs(out)
	if len(ips) == 0 {
		return "", libstar.NewErr("guest agent reported no IPv4 address")
	}
	return ips[0], nil
}

// GuestPing verifies that qemu-guest-agent answers inside the guest.
func (d *Domain) GuestPing() error {
	out, err := d.run("qemu-agent-command", d.domainRef(), `{"execute":"guest-ping"}`)
	if err != nil {
		return err
	}
	if strings.Contains(out, `"error"`) {
		return libstar.NewErr("guest agent error: %s", strings.TrimSpace(out))
	}
	return nil
}

// GuestExec asks qemu-guest-agent to run a shell command as root and returns
// the guest-exec status payload. The command runs asynchronously; callers use
// the returned pid with the agent's guest-exec-status to collect its output.
func (d *Domain) GuestExec(command string) (string, error) {
	payload := fmt.Sprintf(`{"execute":"guest-exec","arguments":{"path":"/bin/sh","arg":["-c",%q],"capture-output":true}}`, command)
	out, err := d.run("qemu-agent-command", d.domainRef(), payload)
	if err != nil {
		return "", err
	}
	if strings.Contains(out, `"error"`) {
		return "", libstar.NewErr("guest agent error: %s", strings.TrimSpace(out))
	}
	return out, nil
}

type guestExecReply struct {
	Return struct {
		Pid      int    `json:"pid"`
		Exited   bool   `json:"exited"`
		ExitCode int    `json:"exitcode"`
		OutData  string `json:"out-data"`
		ErrData  string `json:"err-data"`
	} `json:"return"`
	Error *struct {
		Desc string `json:"desc"`
	} `json:"error"`
}

func (r guestExecReply) err() error {
	if r.Error != nil && r.Error.Desc != "" {
		return libstar.NewErr("guest agent error: %s", r.Error.Desc)
	}
	return nil
}

// GuestExecWait runs a shell command through qemu-guest-agent and waits for it
// to exit, returning its captured stdout, stderr and exit code. guest-exec is
// disabled on some guest images; callers should treat the error as optional.
func (d *Domain) GuestExecWait(command string, timeout time.Duration) (stdout, stderr string, exitCode int, err error) {
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	startPayload, err := json.Marshal(map[string]interface{}{
		"execute": "guest-exec",
		"arguments": map[string]interface{}{
			"path":           "/bin/sh",
			"arg":            []string{"-c", command},
			"capture-output": true,
		},
	})
	if err != nil {
		return "", "", 0, err
	}
	out, err := d.run("qemu-agent-command", d.domainRef(), string(startPayload))
	if err != nil {
		return "", "", 0, err
	}
	reply := guestExecReply{}
	if err := json.Unmarshal([]byte(out), &reply); err != nil {
		return "", "", 0, libstar.NewErr("guest-exec reply: %v", err)
	}
	if err := reply.err(); err != nil {
		return "", "", 0, err
	}
	if reply.Return.Pid <= 0 {
		return "", "", 0, libstar.NewErr("guest-exec returned no pid")
	}
	deadline := time.Now().Add(timeout)
	for {
		time.Sleep(25 * time.Millisecond)
		statusPayload, _ := json.Marshal(map[string]interface{}{
			"execute":   "guest-exec-status",
			"arguments": map[string]interface{}{"pid": reply.Return.Pid},
		})
		statusOut, err := d.run("qemu-agent-command", d.domainRef(), string(statusPayload))
		if err != nil {
			return "", "", 0, err
		}
		status := guestExecReply{}
		if err := json.Unmarshal([]byte(statusOut), &status); err != nil {
			return "", "", 0, libstar.NewErr("guest-exec-status reply: %v", err)
		}
		if err := status.err(); err != nil {
			return "", "", 0, err
		}
		if status.Return.Exited {
			rawOut, decodeErr := base64.StdEncoding.DecodeString(status.Return.OutData)
			if decodeErr != nil {
				return "", "", 0, libstar.NewErr("guest-exec stdout: %v", decodeErr)
			}
			rawErr, decodeErr := base64.StdEncoding.DecodeString(status.Return.ErrData)
			if decodeErr != nil {
				return "", "", 0, libstar.NewErr("guest-exec stderr: %v", decodeErr)
			}
			return string(rawOut), string(rawErr), status.Return.ExitCode, nil
		}
		if time.Now().After(deadline) {
			return "", "", 0, libstar.NewErr("guest-exec timed out after %s", timeout)
		}
	}
}
