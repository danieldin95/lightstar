package compute

import (
	"fmt"
	"strings"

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
