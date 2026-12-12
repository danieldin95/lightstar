[English](dashboard.md) | [简体中文](dashboard.zh-CN.md)

# LightStar Dashboard guide

LightStar's web Dashboard is the primary management interface for libvirt hosts.
It manages virtual machines, virtual networks, storage, Linux bridges, an audit
log, and user accounts. The Dashboard and the `startctl` client use the same
REST API, so permissions and ownership rules described here apply to both.

Every timestamp is rendered in the browser's time zone and carries the UTC
offset, for example `2026-12-10 15:04:05 +08:00`. The API returns RFC3339 in
the server's zone (usually UTC), so a clock without the offset would be easy to
misread; audit rows, the task/token/image tables, diagnostics dialogs, the
dashboard clock and the performance chart all follow this rule.

<!-- TOC -->
## Contents

- [Screenshots](#screenshots)
- [Overview](#overview)
- [Resource monitoring](#resource-monitoring)
- [Zones and remote nodes](#zones-and-remote-nodes)
- [Roles and user management](#roles-and-user-management)
- [Audit log](#audit-log)
- [Virtual networks](#virtual-networks)
- [Device settings and SR-IOV](#device-settings-and-sr-iov)
- [Linux bridges](#linux-bridges)
- [Automation Center](#automation-center)
- [Related documentation](#related-documentation)
<!-- /TOC -->

## Screenshots

Guest instances

![Guest instances](../misc/images/guest-instances.png)

Virtual networks

![Virtual networks](../misc/images/networks.png)

Linux bridges

![Linux bridges](../misc/images/linux-bridge.png)

Local datastores

![Local datastores](../misc/images/datastores.png)

The datastore overview shows capacity, allocation and free space. A usage
trend window on the left samples the pool capacity every 30 seconds for the
last hour; clicking it opens the same series with axes and a hover tooltip.

## Overview

The Dashboard supports guest lifecycle and devices, snapshots, virtual
networks, storage, an audit log, and Linux Bridge management. Audit records live
in the left navigation rail with click-through details; administrators can open
the full audit log for search, filters, paging and CSV export. The rail shows
counts for guests, datastores, networks, and Linux bridges. Instance, datastore,
and network lists have search boxes; bulk selection only includes the rows
currently visible.

Navigation count badges have a fixed width: 0–99 display exactly and larger
counts display `99+`, with the full count on hover. Labels stay on one line,
with ellipsis when space is limited and the full name on hover.

## Resource monitoring

The monitoring cards on the Dashboard cover both the host and its guests:

- **Host resources**: processor and memory ring gauges read from the host's
  `/proc` and `/sys`.
- **Performance**: host CPU usage, the receive/transmit rates of the selected
  physical NIC, and the disk read/write throughput summed over every guest, over
  a 2h or 24h window. Samples are taken every 30 seconds, kept in memory for 24
  hours, and aggregated into 5 minute buckets for the 24h view.
- **Guest usage**: one row per running guest with its newest CPU and disk
  read/write numbers and a compact one hour trend. The trend is drawn as thin
  lines only, without axes or labels; clicking a row (or pressing Enter on it)
  opens that guest's chart with the clock-aligned time axis, both value axes
  and a hover tooltip. The rows refresh every 30 seconds. The guest detail page
  still shows the sampled CPU and memory numbers in its overview panel: the
  processor tile adds the live usage and the cores in use, the memory tile
  replaces the configured value with the memory the guest actually uses, and the
  disk I/O tile shows the current read and write throughput.

Guest usage is sampled in the background by the daemon: one
`virsh domstats --list-active --state --cpu-total --balloon --vcpu --block` call
every 30 seconds covers every active guest, so opening or refreshing the
Dashboard never talks to libvirt and does not slow down as guests are added.
The CPU percentage is relative to the guest's own vCPUs, so 100% means every
vCPU is busy; each row shows that guest's own percentage, not a host average.
The same samples feed the Performance card: at every host tick the daemon sums
the disk read/write rates of all guests into the host history, so the guest
disk chart follows the selected 2h/24h window.
Disk read and write sum `block.<n>.rd.bytes` and `wr.bytes` over the guest's
devices and become bytes per second. Memory prefers the guest-reported
`balloon.available`, falls back to `balloon.unused`, and then to the qemu
process RSS; when none is available the panel shows `--`. The sampler keeps one
hour of history per guest in memory, so the trends fill as the window slides.
Stopped guests stop adding points and leave the list, and guests only see the
instances assigned to them (their rows are built from those guests alone). The
sampler resolves every domain's UUID as well, so an assignment stored by UUID
shows up in the monitoring cards exactly like a name-based assignment (the
instance list already honours both). The same sampled data is available from
`startctl guest usage`.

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
unassigned instance by guessing its UUID or opening a console URL. A guest also
owns the instances it creates itself (guest create, template instantiation or a
project environment): the creator is recorded in the instance automation
metadata, and that ownership grants the same access as an explicit assignment
without an administrator editing the account first. Changing a user's role,
assignments, or password revokes that user's existing sessions immediately.

The Users page also owns **API access tokens**. Its **Access Tokens** tab
(`#/users?tab=tokens`) lists the tokens of every account, or of one owner when
opened with `&user=<name>`. Tokens are always administered on the local node.
The create dialog offers an owner select for any existing account (administrator
tokens can be issued for themselves or for a guest that runs CI), and a token's
permission groups, expanded scopes, creation, expiry and last use are shown in
the row and its detail dialog. The secret is displayed exactly once, with a copy
button; the list stays usable, and revocation takes effect immediately. Selecting one user in the
**Users** tab and choosing **Access tokens** opens the same tab filtered to that
owner, and a badge on the tab clears the filter.

API tokens authenticate automation clients and can also open a browser session:
the login page offers a **password / access token** switch and the token can be
pasted into either the `token` field or the password box. On the command line,
HTTP Basic accepts `username:token` (the username is optional but must match the
token owner), and `Authorization: Bearer <token>` keeps working unchanged for
`/api/v1`. A token session carries the token's scopes, so v1 endpoints enforce
exactly the same scope checks as a Bearer request, and it is invalidated as soon
as the token is revoked or expires. Deleting an account revokes all of its
tokens.

Tokens are normally issued from four permission groups, which the server
expands to the fine scopes at creation time (the token stores the expanded
list) and reports back as `groups`. The identifiers stay stable for the API and
CLI; the dialog and badges show the capability name:

| Group id | Expands to | Dashboard label |
| --- | --- | --- |
| `instance-read` | `instance:r` | Guest instances · read only |
| `instance-write` | `instance:rw` | Guest instances · read/write |
| `catalog-read` | `template:r`, `image:r`, `secret:r` | Catalog & deploy keys · read only |
| `catalog-write` | `template:rw`, `image:rw`, `secret:rw` | Catalog & deploy keys · read/write |

The create dialog offers one checkbox per group, defaults to `instance-write`, and
shows the fine scopes each preset grants; the token list and detail dialog show
the groups as badges plus the expanded scopes. Fine scopes can still be passed
to the API directly, and a token created that way reports every group whose
complete scope set it holds.

A guest who signs in with an API token sees the **Automation Center** with the
tabs and write actions its scopes allow: the rail entry appears as soon as the
token carries any scope, **Deploy Keys** additionally needs `secret:r` or
`secret:rw`, and create/delete actions are shown only for the matching scope
(`template:rw` for templates, `image:rw` for images, `instance:rw` for
environments, tasks and template instantiation). On the API side a guest-owned
token with `catalog-read`/`catalog-write` can read or manage templates, images and
deploy keys without the account being an administrator, while `ci-*` tokens are
rejected there. Password guest sessions keep the previous behaviour: no
Automation Center and the normal administrator-role rules.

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

A NAT or isolated network is configured in one dialog: the name, the bridge IP
address with a prefix (or a netmask), the DHCP range and, for NAT, the upstream DNS servers and
the local DNS domain. The DHCP range is optional: when it is left empty the
bridge address is reserved and the range starts after it and ends before the
broadcast address, so a /24 with `10.77.0.1` hands out `10.77.0.2-10.77.0.254`.
The bridge name is not part of the dialog; libvirt generates one, and an
explicit name can still be passed through the API, `startctl` or the XML.

Network settings can be changed later from **Actions → Edit**: address, prefix,
DHCP range, DNS servers and DNS domain. The name and the bridge are structural
and stay read-only. Saving an active network restarts it so the new definition
takes effect; guests connected to it may lose connectivity briefly, and the
previous definition is restored when the restart fails.

A NAT network's dnsmasq resolves guest names in the configured domain and
forwards everything else to the configured DNS servers (the host resolver when
none are given). Both settings are visible on the network page and the change
is written to the libvirt network definition.

The network overview also shows live statistics: the virtual port count (with
the active ports), the DHCP leases in use against the address pool size, and the
bridge receive/transmit rates. A mini window on the left of the overview, like
the guest console, carries the one hour traffic trend; clicking it opens the
same series as a chart with clock-aligned axes and a hover tooltip. The
statistics refresh every 30 seconds while the page is open.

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

## Automation Center

Administrators, and guests signed in with an API token, get one **Automation
Center** entry in the navigation rail, marked with the LightStar automation
logo. Like **Device Settings**, it is a single entry whose page carries a
sub-navigation bar with five modules, so the CI-facing features live in one
place instead of being scattered across the Dashboard:

| Module | What it does |
| --- | --- |
| **Guest Templates** | List guest templates, create one from a registered image (name, version, default CPU, memory in GB, minimum disk in GB, initial user, network interfaces, protected flag), instantiate a selected template as a background task, and delete unused templates. The template's minimum disk grows the cloned guest disk; an image that is already larger keeps its own size. Templates referenced by guests or environments automatically show Protected and reject ordinary deletion. Automatic protection clears when all references are removed; manual protection remains. Explicit administrator force deletion is still available. |
| **Image Library** | Register a qcow2/raw file that already lives in a datastore, or use **Upload Image** to stream a local file into the datastore or download a remote image from a URL. The API detects the format, records the size and SHA-256, and refuses to remove an image that a template still uses. |
| **Project Environments** | Create a guest from a **Guest Template** plus a git project. The template supplies image, CPU, memory and initial user, so those fields are not duplicated; the dialog asks for the project, deploy key, the user's SSH keys and the clone mode (linked by default, full for a guest that does not depend on the template image). GitHub, Gerrit and other Git URLs are detected automatically: the guest path is derived from the repository name and initial user, an existing deploy key is selected for SSH URLs, and provider-specific guidance is shown. **Test access** runs the same repository preflight with the selected key before creation and reports reachability inline. The server preflights the repository, cloud-init clones the project on first boot, and the SSH panel opens for remote access. **Actions → Clone environment** (also available in the detail dialog) opens the same dialog pre-filled from the selected environment, so a duplicate only needs a new name; the server copies the project, template, clone mode, deploy key and SSH keys, then clones the repository and bootstraps a fresh guest. |
| **Deploy Keys** | Generate repository deploy keys or import SSH login public keys by pasting a key or choosing a `.pub` file. View, copy and download any public key later; see its type and fingerprint, and delete unused records. |
| **Task Center** | Inspect background operations such as template instantiation and environment creation, including state, progress, failure reason and the created instances. |

The submenu is deep-linkable: each tab has its own URL
(`#/automation?tab=templates`, `?tab=images`, `?tab=environments`,
`?tab=secrets`, `?tab=tasks`), the
zone selector is preserved across tabs, and the rail count shows the combined
number of registered images and templates. API tokens are managed from the
**Users** page instead (see [Roles and user management](#roles-and-user-management)).
A token session only sees the tabs its scopes allow: **Deploy Keys** requires
`secret:r` or `secret:rw`, and the write actions in every tab follow the scope
lists above. Read-only tokens keep the lists, row details, SSH/log/diagnostics
actions and the Task Center. Password guest sessions still do not see the
Automation Center.

Use the checkboxes and the **Actions** menu to manage records. Delete and
revoke actions accept multiple selections. Select one row to instantiate a
template or open an environment's SSH access. Template instantiation submits an
`instance.create` background task and opens the Task Center (like New
Environment), so progress, failure reason and the created guest stay on the
task instead of blocking the Templates tab.

Every tab supports a detail dialog: click anywhere on a row, or select one row
and choose **Actions → View details**. Templates show their image, sizing
(CPU, memory and minimum disk in GB), network interfaces and protection state, and offer **Create
instance** as a shortcut into template instantiation; images
show datastore, file, format, size and the full SHA-256; project environments
show the git project, deploy key, SSH keys, post-create commands, resources,
owner and a link to the guest, plus **View bootstrap log**, **Diagnostics** and
**Clone environment** for the clone and
post-create transcript captured inside the guest and **Diagnostics** for the
environment verdict, logs, drift and evidence bundles; deploy keys show type,
fingerprint and public
key with copy/download; tasks show progress, failure reason and created
instances. Selecting a row
with its checkbox does not open the dialog, and the dialog closes with
**Close** or Escape.

The **Deploy Keys** tab distinguishes generated repository credentials from
imported login public keys. Click anywhere in a key row or choose
**Actions → View details** to copy or download `<name>.pub`; generated private
keys stay on the server. Importing a login public key saves it and confirms with
a toast without reopening the key; a newly generated deploy key opens once so its
public half can be copied.
Saved login keys can be added to the SSH public-key field in template
instantiation, batch-task and project-environment dialogs. The project credential
selector lists generated deploy keys; imported login public keys are selected
separately for guest access. Public keys must be single OpenSSH keys (up to 16 KiB)
and are validated using `ssh-keygen`. Public-key downloads use
`GET /api/v1/secret/{name}/public-key` and require administrator access.

The **Task Center** (`#/automation?tab=tasks`) shows counts for pending,
running, completed and failed tasks. Filter by state and search by task ID,
operation, user, failure reason or a created instance name. Click anywhere in a
task row (or its ID) to open its details: status, progress, creation/start/finish
times, full failure reason and links to the instances already created. Instance
links keep the selected node, including partial results from a failed batch.

**Project Environments → New Environment** also creates an `environment.create`
task. Submission opens its task details on the current node, with repository
preflight, instance creation and environment persistence stages. Repository
authentication failures remain in the task with their error code and message;
no guest is created. Validation errors retain the form inputs. Concurrent
creation of the same environment is rejected, and service restarts mark
unfinished tasks as interrupted. Task completion means the guest was created
and the environment recorded; in-guest cloud-init/git cloning continues during
boot. Open the environment's **View details → View bootstrap log** to read the
clone and post-create output and its stage (`clone`, `post-create`, plus the
exit code of a failure); the dialog refreshes itself while the bootstrap runs.
The transcript comes from the guest serial console, which the host keeps in
`<guest>/console.log`; nothing inside the guest has to cooperate.

**Post-create commands** accepts multiple lines, for example:

```bash
sudo apt install -y make
make test
```

Commands run in order in the project directory, in the same shell as the
instance's initial user. A failed command stops subsequent commands. Use
`sudo` for commands that require administrator privileges.

Tasks are created by the workflows that own the work: **Instantiate Template**
in the Guest Templates tab and **New Environment** in Project Environments, plus
lifecycle operations started through the API. The Task Center itself is read-only
and does not create batch guests.

Select completed or failed tasks, then choose **Actions → Delete** to remove one or more task records. When a task created guests, the confirmation lists them and offers an opt-in to delete the guests and their owned disks together with the task; environment tasks also remove their environment record. Without the option only the task record is deleted and the guests are kept. Pending and running tasks cannot be selected or deleted. Owners can delete their own records; administrators can delete any finished record. Selection stays stable during refresh, and deletion failures keep the record available for retry.

The list and open details refresh every five seconds. Automatic refresh can
be paused; manual refresh remains available. Refresh keeps current filters
and retains the last successful data on a request failure, with an inline
error and a refresh button for retrying. Polling stops after leaving the page
and pauses while the browser tab is hidden.

The guest detail page has an **SSH access** button. It shows readiness, the
suggested login user, the `ssh` command and `~/.ssh/config` snippet, an
**Open WebSSH** link (shyy runs a full SSH client in the browser and the server
only tunnels the encrypted stream, restricted to guest addresses the user can
access), and a user-space port mapping table: forward a guest TCP port (22 by
default) to a free host port, then connect with the printed command/URL. Each
mapping listens on all interfaces (`0.0.0.0`) by default; pick loopback
(`127.0.0.1`) or one specific host address when it should stay local.
`LIGHTSTAR_PUBLIC_HOST` (or `--public:host`) only changes the address returned
in commands and URLs; it does not move the listener.

The guest detail page also has **Actions → Console log**, which opens the
host-side serial console transcript (`<guest dir>/console.log`). The dialog
shows the guest state, transcript size and update time, follows new output while
the guest is running, and can copy or download the text. It is the quickest way
to see why a guest did not boot or why SSH is unreachable, because the graphical
console only shows the current screen. `GET /api/v1/instance/{id}/console-log`
returns the same tail (128 KiB by default through `?bytes=N`, 4 MiB maximum),
and guests created before console capture was enabled answer
`409 console_log_unavailable`. Only the guest owner or an administrator can read
it.

The **Diagnostics** action opens the environment-facts dialog with four tabs:

- **Verdict**: the environment-side `errorClass`, stage, exit code, `envSide`
  and `suggestedAction`, plus evidence references and the capture time. A guest
  that is still inside its readiness window shows **Waiting for readiness**, and
  guest/project-side failures are labelled separately from environment faults.
  Clone, post-create and bootstrap-timeout failures offer **Rerun bootstrap**,
  and a healthy project environment offers the same action so its setup can be
  re-run on demand: the server rebuilds the first-boot script from the
  environment spec, stages the deploy key again and runs it through the guest
  agent, reusing an existing checkout and publishing the same console markers
  so the verdict and the bootstrap log follow the rerun.
- **Logs**: the serial and bootstrap transcripts with size, SHA-256 and update
  time; view them inline or download them. Guest output is rendered as text.
- **Drift**: the structured difference between the persistent and live domain,
  including disks, NICs and channels, plus checks for the guest agent, console
  log and cloud-init seed.
- **Evidence bundles**: capture a bundle (snapshot + redacted XML + logs +
  diagnostics + readiness facts), expand it to download entries with their
  SHA-256, and delete it with a two-click confirmation.

Project environment details offer the same **Diagnostics** action for the
environment guest, next to **View bootstrap log** for the clone and post-create
transcript.

WebSSH opens a login card for the guest's Linux account: pick **Password** or
**Private key**. The suggested user from the SSH bundle is prefilled. The
private key (Ed25519 or RSA, OpenSSH/PKCS#1/PKCS#8) is parsed and used to sign
the SSH userauth request inside the browser, so it never reaches the server; a
passphrase protected key or an ECDSA key is rejected with a hint. Images
without cloud-init/guest-agent cannot report an address. The same panel
has an **SSH address** editor (IP, port, user): set it once and the ssh command,
WebSSH and readiness check use that endpoint (`Clear` returns to automatic
detection). Only the guest owner or an administrator can change it.

WebSSH authenticates in the browser with a password or a private key (the SSH
session is negotiated end-to-end in the browser, the server only forwards the
encrypted stream). Passphrase protected keys and ECDSA keys are not supported
yet; use a password or an unencrypted Ed25519/RSA key. The bundled client negotiates RSA host keys with `rsa-sha2-256`
(RFC 8332) and legacy `ssh-rsa`, so it also works with modern OpenSSH servers
that disabled SHA-1 `ssh-rsa` (OpenSSH 8.8+). Servers that only publish ECDSA or
Ed25519 host keys are not supported yet; add an RSA host key when WebSSH must be
used. Note that OpenSSH 9.8+ enables `PerSourcePenalties` by default, so after
repeated failed or aborted attempts the guest may briefly refuse the LightStar
host with a `Not allowed at this time` banner until the penalty expires.

`GET /api/v1/instance/{id}/ssh` returns the whole bundle, and
`/api/v1/instance/{id}/portmap` manages the forwards.

**Create guest** and **template instantiation** are two different dialogs:

- **Create guest** (Guest instances / Dashboard) builds a guest from a disk or
  ISO. Its last wizard step is **Cloud-init** (hostname, initial user, OpenSSH
  public keys); template and clone fields are not shown.
- **Instantiate Template** (Automation Center → Guest Templates → select a
  template → **Actions → Instantiate Template**, or the **Create instance**
  button in its detail dialog)
  takes the image, CPU, memory, clone-mode defaults, minimum disk and initial
  user from the template, and only asks for the guest name, clone mode,
  hostname, initial user and SSH keys. The cloned disk is grown to the
  template's minimum disk; an image larger than that minimum is not shrunk.

Both call the v1 API. **Create guest** waits for SSH readiness and reports the
address without leaving the browser. **Instantiate Template** runs as a
background task: submission opens the Task Center with the task details, and
the task links to the created guest.

## Related documentation

- [Architecture guide (中文)](architecture.md) — modules, request flows, persistence,
  and deployment topology.

- [startctl CLI guide (中文)](cli.md)
- [README](../README.md)
