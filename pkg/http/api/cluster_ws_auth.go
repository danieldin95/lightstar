package api

import (
	"context"
	"net"
	"net/url"
	"strconv"
	"strings"

	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
)

// The manager's interactive surfaces (noVNC console and WebSSH) were
// administrator-only because their node-side authorization is the node service
// token and therefore administrator-equivalent. A manager guest account may
// still use them for the guests it owns: the check below is the manager-side
// gate that keeps a guest from opening another account's console or SSH tunnel.

// ClusterConsoleAllowed reports whether the signed-in identity may open the
// console of one cluster guest. Administrators (and administrator-owned cluster
// tokens) may open any console; a guest account only a guest recorded as its
// own in the manager-local ownership ledger.
func ClusterConsoleAllowed(user schema.User, node, id string) bool {
	if isManagerAdmin(user) {
		return CanReadCluster(user)
	}
	if user.Name == "" || (user.Token != "" && len(user.Scopes) == 0) {
		return false
	}
	if clusterGuestOwnedBy(user.Name, node, id) {
		return true
	}
	return clusterInstanceNodeOwner(context.Background(), node, id) == user.Name
}

// ClusterSSHAllowed reports whether the identity may open the WebSSH tunnel to
// target (host:port) through the given node. The SSH page carries a host:port,
// not a guest id, so the manager resolves the target against the SSH bundles of
// the guests owned by that account. Only a target belonging to an owned guest
// is accepted; administrators may tunnel any target the node exposes.
func ClusterSSHAllowed(user schema.User, node, target string) bool {
	if isManagerAdmin(user) {
		return CanReadCluster(user)
	}
	if user.Name == "" || (user.Token != "" && len(user.Scopes) == 0) {
		return false
	}
	target = decodeWSTarget(target)
	if target == "" {
		return false
	}
	nodeInfo, ok := service.SERVICE.Cluster.Get(strings.TrimSpace(node))
	if !ok {
		return false
	}
	for _, record := range clusterOwnedRecords(node, user.Name) {
		if record.UUID == "" {
			continue
		}
		info, err := clusterGuestSSH(nodeInfo, record.UUID)
		if err != nil {
			continue
		}
		if sshTargetMatches(info, target) {
			return true
		}
	}
	return false
}

// clusterGuestOwnedBy reports whether the manager-ledger owner of a guest
// (matched by uuid or name) is owner.
func clusterGuestOwnedBy(owner, node, id string) bool {
	id = strings.TrimSpace(id)
	if id == "" {
		return false
	}
	for _, record := range clusterOwnedRecords(node, owner) {
		if record.UUID == id || (record.Name != "" && record.Name == id) {
			return true
		}
	}
	return false
}

// clusterOwnedRecords returns the manager-side ownership records of one guest
// account on one node.
func clusterOwnedRecords(node, owner string) []service.ClusterOwnerRecord {
	store := clusterOwnerStore()
	node = strings.TrimSpace(node)
	owner = strings.TrimSpace(owner)
	if node == "" || owner == "" {
		return nil
	}
	out := make([]service.ClusterOwnerRecord, 0, 4)
	seen := make(map[string]bool)
	if store != nil {
		for _, record := range store.List() {
			if record.Kind != "" && record.Kind != "instance" {
				continue
			}
			if record.Node == node && record.Owner == owner {
				out = append(out, record)
				seen[record.UUID] = true
			}
		}
	}
	// Environment-created guests may predate manager ledger seeding. An
	// environment member is an ownership fallback only while the ledger has no
	// record for that guest; a manager reassignment remains authoritative.
	if service.SERVICE.ClusterEnvs != nil {
		for _, record := range service.SERVICE.ClusterEnvs.List("") {
			for _, member := range record.Members {
				if member.Node != node || member.Instance == "" || member.State != "ready" ||
					normalizeResourceOwner(member.Owner) != owner {
					continue
				}
				if store != nil {
					if _, found := store.GetResource("instance", node, member.Instance); found {
						continue
					}
				}
				if seen[member.Instance] {
					continue
				}
				seen[member.Instance] = true
				out = append(out, service.ClusterOwnerRecord{
					Kind: "instance", Node: node, UUID: member.Instance,
					Name: member.InstanceName, Owner: owner,
				})
			}
		}
	}
	return out
}

// clusterGuestSSH reads one guest's SSH access bundle from its node.
func clusterGuestSSH(node schema.ClusterNode, id string) (sshInfo, error) {
	if node.Name == schema.LocalNodeName {
		return localInstanceSSH(id)
	}
	info := sshInfo{}
	err := nodeGetJSON(node, "/api/v1/node/instances/"+url.PathEscape(id)+"/ssh", &info)
	return info, err
}

// sshTargetMatches reports whether target (host:port) is the SSH endpoint the
// node exposed for a guest. The UI builds host:port without IPv6 brackets, so
// both forms are accepted.
func sshTargetMatches(info sshInfo, target string) bool {
	host := strings.TrimSpace(info.Host)
	if host == "" {
		host = strings.TrimSpace(info.IP)
	}
	if host == "" {
		return false
	}
	port := info.Port
	if port <= 0 || port > 65535 {
		port = 22
	}
	plain := host + ":" + strconv.Itoa(port)
	if target == plain {
		return true
	}
	return target == net.JoinHostPort(host, strconv.Itoa(port))
}

func decodeWSTarget(target string) string {
	target = strings.TrimSpace(target)
	if target == "" {
		return ""
	}
	if decoded, err := url.PathUnescape(target); err == nil {
		target = strings.TrimSpace(decoded)
	}
	return target
}
