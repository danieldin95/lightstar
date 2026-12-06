[English](dashboard.md) | [简体中文](dashboard.zh-CN.md)

# LightStar Dashboard guide

LightStar's web Dashboard is the primary management interface for libvirt hosts.
It manages virtual machines, virtual networks, storage, Linux bridges, an audit
log, and user accounts. The Dashboard and the `startctl` client use the same
REST API, so permissions and ownership rules described here apply to both.

## Screenshots

Guest instances

![Guest instances](../misc/images/guest-instances.png)

Virtual networks

![Virtual networks](../misc/images/networks.png)

Linux bridges

![Linux bridges](../misc/images/linux-bridge.png)

Local datastores

![Local datastores](../misc/images/datastores.png)

## Overview

The Dashboard supports guest lifecycle and devices, snapshots, virtual
networks, storage, an audit log, and Linux Bridge management. Audit records live
in the left navigation rail with click-through details; administrators can open
the full audit log for search, filters, paging and CSV export. The rail shows
counts for guests, datastores, networks, and Linux bridges. Instance, datastore,
and network lists have filters; bulk selection only includes the rows currently
visible.

## Zones and remote nodes

The zone selector in the top navigation switches the Dashboard between
hypervisors. `localhost` is the node that serves the page; remote nodes are
other LightStar instances configured in the manager's `zone.json`.

Administrators can manage remote nodes from the zone selector's **Manage
nodes** action (page `#/zones`): add a node with a name, URL and login
credentials, edit its URL and credentials, test the connection, or remove it.
The list shows a Local or Remote badge, the machine hostname fetched from the
node's `/api/hyper`, and its username; the URL is kept as secondary information.
New node URLs default to `https://host:10010` when the scheme or port is omitted.
The local node is built in and cannot be edited or removed. Zone credentials are
stored owner-readable in `zone.json` (mode `0600`) and are never returned by the
API. A remote node named `default` becomes the node the Dashboard opens by
default.

Selecting a remote node routes Dashboard requests through the manager's
`/host/<name>/...` proxy using the stored credentials, so guests, datastores,
networks, devices and console follow the same permission rules as on the local
node. Administrators see all remote resources; guests see only instances
assigned to them on that node. Removing a node stops proxying immediately; if it
is the currently selected node the Dashboard falls back to `localhost`.

Remote nodes must be reachable from the manager host or container, and the
configured URL must point at the remote LightStar API, including the scheme and
usually the port, for example `https://10.0.0.5:10010`.

## Roles and user management

LightStar has two roles. Administrators see every host, guest, datastore,
network, and device, and manage accounts from the **Users** page: create a
user, change the role, reset the password, and assign instances. Guests only see
the dashboard and the instances granted to them; the navigation hides
administrator-only sections and instance management actions.

The Users page lists every account with its role and assigned instances. The
instance picker loads the local instances plus the instances of every
configured Zone, so an administrator can grant a guest access to remote guests
as well. An explicit assignment list grants nothing when empty. Accounts
migrated from older configuration keep the legacy `<username>.*` name ownership
until an administrator edits them; the edit dialog can replace that legacy
ownership with an explicit list.

Instance ownership is enforced for every direct guest read and action, for the
remote host proxy, and for the console WebSocket, so a guest cannot reach an
unassigned instance by guessing its UUID or opening a console URL. Changing a
user's role, assignments, or password revokes that user's existing sessions
immediately.

## Audit log

Audit is part of the navigation rail: everyone sees their own recent records
there with click-through details, and administrators can open the full audit log
from the rail's expand button. The full view provides text search plus filters
for user, action, node, method, status class and a date/time range, with
server-side paging and CSV export of the filtered result.

The log records authentication events (successful and failed logins, logouts),
console sessions, and API writes such as guest lifecycle, user management,
zones, storage, networks and Linux bridges, together with the user, client
address, node, derived action, target, HTTP status and result. Guests see only
their own audit records; the full filter view and CSV export are
administrator-only. Records are append-only from the API, kept owner-readable on disk, and the
oldest entries are dropped after 20,000 records.

## Virtual networks

Virtual networks support NAT, isolated, and Linux bridge modes. Open vSwitch
virtual networks are not supported. A Linux bridge network is backed by a
host-only Linux bridge selected from the bridges that are not already bound to
a network.

## Device settings and SR-IOV

**Device Settings** combines Linux bridges and physical interfaces. The
physical interface list shows every NIC and exposes SR-IOV as a per-interface
feature toggle. Enabling it asks for the initial VF count and then shows the VF
table; the count can be changed later. Changing the count of an enabled
interface releases the existing VFs first, because most drivers reject a direct
move between two non-zero counts with `-EBUSY` when writing
`/sys/class/net/<pf>/device/sriov_numvfs`. Interfaces without SR-IOV show the
toggle disabled.

SR-IOV virtual functions can be attached to a guest from the interface dialog.
VFs must be enabled on the physical NIC first; LightStar lists free VFs, passes
the selected VF through with libvirt hostdev, and accepts an optional MAC and
VLAN. This requires IOMMU and VFIO on the host.

## Linux bridges

Linux bridges use a list and detail view: create or delete a bridge, attach and
detach host interfaces, click a member to inspect its type, state, MAC, MTU,
parent/VLAN/VXLAN fields and addresses, filter the forwarding database (port
number, interface, MAC, local flag, and ageing timer), and see which virtual
network owns a bridge. Adding a member takes an optional VLAN: 0 attaches the
whole interface, while 1-4094 creates `<interface>.<vlan>` and attaches that. A
down parent is brought up automatically for a VLAN subinterface. VXLAN
interfaces can be created from the bridge detail and attached directly, and STP
can be enabled or disabled per bridge. The member list shows each interface
with its type, STP state, MAC, link and admin state; when STP is enabled the
state is forwarding, listening, learning, or blocking. Both interfaces and
subinterfaces must be free of addresses. A bridge cannot be deleted while it
still has member interfaces or is used by a virtual network. Bridge changes
take effect immediately. LightStar restores bridges it created from `host.json`;
externally managed bridges remain under the host network manager.

## Related documentation

- [startctl CLI guide (中文)](cli.md)
- [README](../README.md)
