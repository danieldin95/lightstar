[English](dashboard.md) | [简体中文](dashboard.zh-CN.md)

# LightStar and PolarStar Dashboard guide

LightStar ships two web dashboards. The **LightStar Dashboard** (a node,
default port `10010`) is the primary management interface for one libvirt
host: virtual machines, virtual networks, storage, Linux bridges, an audit log,
user accounts and the Automation Center. The **PolarStar Dashboard** (the
cluster manager, default port `10011`) is a separate management plane that
registers LightStar nodes and gives one entry point for their health, guests,
networks, datastores, environments and catalog (see
[PolarStar dashboard](#polarstar-dashboard)).

The node Dashboard and the `starctl` client use the same node REST API, so the
permissions and ownership rules described here apply to both; PolarStar keeps
its own accounts, tokens and cluster API. The node Dashboard remains fully
usable on its own — PolarStar only aggregates and routes, and a node keeps
working when the manager is down.

Every timestamp the Dashboard formats is rendered in the browser's time zone
and carries the UTC offset, for example `2026-12-10 15:04:05 +08:00`. The API
returns RFC3339 in the server's zone (usually UTC), so a clock without the
offset would be easy to misread; audit rows, the task/token/image tables,
diagnostics dialogs, the dashboard clock and the performance chart all follow
this rule. (The PolarStar guest and environment detail pages print their
`created at` value exactly as the server stored it.)

<!-- TOC -->
## Contents

- [Screenshots](#screenshots)
- [Overview](#overview)
- [Resource monitoring](#resource-monitoring)
- [Roles and user management](#roles-and-user-management)
- [Audit log](#audit-log)
- [Virtual networks](#virtual-networks)
- [Device settings and SR-IOV](#device-settings-and-sr-iov)
- [Linux bridges](#linux-bridges)
- [Automation Center](#automation-center)
- [PolarStar dashboard](#polarstar-dashboard)
- [Related documentation](#related-documentation)
<!-- /TOC -->

## Screenshots

LightStar node Dashboard

Dashboard home

![Dashboard home](../misc/images/dashboard.png)

Guest instances

![Guest instances](../misc/images/guest-instances.png)

Virtual networks

![Virtual networks](../misc/images/networks.png)

Linux bridges

![Linux bridges](../misc/images/linux-bridge.png)

Local datastores

![Local datastores](../misc/images/datastores.png)

The datastore list shows each pool's type, source, capacity, autostart and
state. Opening a datastore shows capacity, allocation and free space, and a
usage trend window on the left samples the pool capacity every 30 seconds for
the last hour; clicking it opens the same series with axes and a hover tooltip.

### PolarStar screenshots

These screenshots come from the cluster manager on port `10011`, with two
registered nodes. See [PolarStar dashboard](#polarstar-dashboard) for the pages
behind them.

PolarStar login

![PolarStar login](../misc/images/polarstar-login.png)

Cluster and nodes

![PolarStar cluster](../misc/images/polarstar-cluster.png)

Guests across nodes

![PolarStar guests](../misc/images/polarstar-guests.png)

Guest detail

![PolarStar guest detail](../misc/images/polarstar-guest-detail.png)

Networks

![PolarStar networks](../misc/images/polarstar-networks.png)

Datastores

![PolarStar datastores](../misc/images/polarstar-datastores.png)

Catalog

![PolarStar catalog](../misc/images/polarstar-catalog.png)

Users and access tokens

![PolarStar users](../misc/images/polarstar-users.png)


## Overview

The Dashboard supports guest lifecycle and devices, snapshots, virtual
networks, storage, an audit log, and Linux Bridge management. Audit records live
in the left navigation rail with click-through details; administrators can open
the full audit log for search, filters, paging and CSV export. The rail shows
live counts for guest instances, datastores and virtual networks, a fixed `2` on
**Device Settings** (its two tabs) and the combined image + template count on
**Automation Center**; Linux bridges are managed inside Device Settings and are
not counted in the rail. Instance, datastore, and network lists have search
boxes; bulk selection only includes the rows currently visible.

The Dashboard home also shows cards: resource counters for guests, datastores,
networks and virtual ports (a guest account sees only guests and ports), host
processor/memory gauges, a **Host information** card (hypervisor, host URI,
version, build date, commit and CPU vendor), datastore usage and performance (administrator-only),
guest usage, and — for administrators — a user summary card with the account
counts and **Manage**/**Create** shortcuts.

Navigation count badges have a fixed width: 0–99 display exactly and larger
counts display `99+`, with the full count on hover. Labels stay on one line,
with ellipsis when space is limited and the full name on hover.

## Resource monitoring

The monitoring cards on the Dashboard cover both the host and its guests:

- **Host resources**: processor and memory ring gauges read from the host's
  `/proc` and `/sys`.
- **Performance**: host CPU usage, the receive/transmit rates of the selected
  physical NIC (or **All interfaces** for the aggregate of every physical NIC),
  and the disk read/write throughput summed over every guest, over a 2h or 24h
  window. Samples are taken every 30 seconds, kept in memory for 24 hours, and
  aggregated into 5 minute buckets for the 24h view.
- **Guest usage**: one row per running guest with its newest CPU and disk
  read/write numbers and a compact one hour trend. The trend is drawn as thin
  lines only, without axes or labels; clicking a row (or pressing Enter on it)
  opens that guest's chart with the clock-aligned time axis, both value axes
  and a hover tooltip, while the guest name in the row links to its detail
  page. The rows refresh every 30 seconds. The guest detail page still shows the
  sampled CPU and memory numbers in its overview panel: the processor tile adds
  the live usage and the cores in use, the memory tile keeps the configured size
  as its main value and shows the memory the guest actually uses plus its
  percentage underneath, and the disk I/O tile shows the current read and write
  throughput.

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
`starctl guest usage`.

## Roles and user management

LightStar has two roles. Administrators see every host, guest, datastore,
network, and device, and manage accounts from the **Users** page: create a
user, change the role, reset the password, and assign instances. Guests only see
the dashboard and the instances granted to them; the navigation hides
administrator-only sections and instance management actions.

The Users page lists every account with its role and assigned instances. The
instance picker loads the instances of the node, so an administrator can grant
a guest access to specific guests. On PolarStar, assignments store guest UUIDs;
the Users page resolves them against the aggregated guest list and shows the
guest names (the full name plus UUID is in the tooltip; an unresolved UUID
falls back to the raw id). An explicit assignment list grants nothing
when empty. Accounts
migrated from older configuration keep the legacy `<username>.*` name ownership
until an administrator edits them; the edit dialog can replace that legacy
ownership with an explicit list.

Instance ownership is enforced for every direct guest read and action, and for
the console WebSocket, so a guest cannot reach an
unassigned instance by guessing its UUID or opening a console URL. A guest also
owns the instances it creates itself (guest create, template instantiation or a
project environment): the creator is recorded in the instance automation
metadata, and that ownership grants the same access as an explicit assignment
without an administrator editing the account first. Changing a user's role,
assignments, or password revokes that user's existing sessions immediately.

The Users page also owns **API access tokens**. Its **Access Tokens** tab
(`#/users?tab=tokens`) lists the tokens of every account, or of one owner when
opened with `&user=<name>`. A guest does not open the Users page; its own
**Access Tokens** page is described below. The create dialog offers an owner select for any
existing account (administrator tokens can be issued for themselves or for a
guest that runs CI), and a token's
permission groups, expanded scopes, creation, expiry and last use are shown in
the row and its detail dialog. The secret is displayed exactly once, with a copy
button; the list stays usable, and revocation takes effect immediately. Selecting one user in the
**Users** tab and choosing **Access tokens** opens the same tab filtered to that
owner; the filter is shown as a read-only name badge, and the **All users**
button clears it.

API tokens authenticate automation clients and can also open a browser session:
the login page offers a **password / access token** switch and the token can be
pasted into either the `token` field or the password box. On the command line,
HTTP Basic accepts `username:token` (the username is optional but must match the
token owner), and `Authorization: Bearer <token>` keeps working unchanged for
`/api/v1`. A token session carries the token's scopes, so v1 endpoints enforce
exactly the same scope checks as a Bearer request, and it is invalidated as soon
as the token is revoked or expires. Deleting an account revokes all of its
tokens.

Tokens are normally issued from permission groups, which the server
expands to the fine scopes at creation time (the token stores the expanded
list) and reports back as `groups`. The identifiers stay stable for the API and
CLI; the dialog and badges show the capability name:

| Group id | Expands to | Dashboard label |
| --- | --- | --- |
| `instance-read` | `instance:r` | Guest instances · read only |
| `instance-write` | `instance:rw` | Guest instances · read/write |
| `catalog-read` | `template:r`, `image:r`, `secret:r` | Catalog & deploy keys · read only |
| `catalog-write` | `template:rw`, `image:rw`, `secret:rw` | Catalog & deploy keys · read/write |
| `node-service` | `node:identity:r`, `node:facts:r`, `node:instances:r/rw`, `node:networks:r/rw`, `node:datastores:r/rw`, `node:catalog:r`, `template:r/rw`, `image:r/rw`, `secret:r/rw` | Node service |

Issue `cluster-read`, `cluster-write`, `env-automation` and `owner-admin` on the
[PolarStar Dashboard](#users-and-access-tokens). `owner-admin` expands to
`catalog:rw`, `image:rw`, `guest:rw` and `network:rw`: it aligns with the
administrator resource permissions, but the manager's ownership checks limit it
to resources owned by the token owner (public resources stay read-only). It also
lets the token manage its own account's Codex/DeepSeek/codex-lb auth (as does
`env-automation`); managing another account's auth needs an administrator
session or an admin-role token with the `admin` scope. The node API rejects these manager
presets and their scopes. PolarStar rejects node presets and scopes.

When the token owner is a **guest** account, the create dialog hides **Cluster ·
read/write** (`cluster-write`) and clears it if it was checked: guest-owned
tokens may hold only **Cluster · read only**, **Environment automation** and
**Owner resources · read/write**, or fine scopes within their union. The
manager API rejects guest-owned `cluster-write`/`cluster:rw` and `admin` scopes
with 422 `invalid_token`, and guest tokens issued before this rule that carry
them are rejected when they authenticate. Tokens owned by an administrator are
unaffected.

The create dialog offers one checkbox per group and defaults to
`instance-write`; the token list and detail dialog show the groups as badges
plus the expanded scopes the token stores. Fine scopes can still be passed
to the API directly, and a token created that way reports every group whose
complete scope set it holds.

Guest self-service tokens live on a guest-only **Access Tokens** rail page
(`#/tokens`), which appears for guest password sessions and guest-owned tokens
on the manager (the node shell has no such page). It lists only the signed-in
account's tokens and has no owner selector or owner filter. The create dialog
offers only manager presets the caller may mint: all three guest presets for a
password guest session, and only presets whose complete scope set the guest
token literally holds for a token login; a guest token's created token is also
limited to a literal subset of its own expanded scopes (a `catalog:rw` scope
does not stand in for `catalog:r`). A password guest session may mint any
guest-allowed manager preset. A guest may revoke only its own account's tokens.
A guest token can never target another account; the manager API enforces the
same rules. Administrators keep using **Users → Access Tokens** for every
account.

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
for user, action, method, status class and a date/time range, with
server-side paging and CSV export of the filtered result.

The log records authentication events (successful and failed logins, logouts),
console sessions, and API writes such as guest lifecycle, user management,
storage, networks and Linux bridges, together with the user, client
address, derived action, target, HTTP status and result. Guests see only
their own audit records; the full filter view and CSV export are
administrator-only. Records are append-only from the API, kept owner-readable on disk, and the
oldest entries are dropped after 20,000 records.

## Virtual networks

Virtual networks support NAT, isolated, and Linux bridge modes. Open vSwitch
virtual networks are not supported. A Linux bridge network is backed by a
host-only Linux bridge selected from the bridges that are not already bound to
a network.

A NAT network is configured in one dialog: the name, the bridge IP
address with a prefix (or a netmask), the DHCP range and, for NAT, the upstream DNS servers and
the local DNS domain. The DHCP range is optional: when it is left empty the
bridge address is reserved and the range starts after it and ends before the
broadcast address, so a /24 with `10.77.0.1` hands out `10.77.0.2-10.77.0.254`.
The bridge name is not part of the dialog; libvirt generates one, and an
explicit name can still be passed through the API, `starctl` or the XML. The
node Dashboard creates NAT networks and Linux-bridge networks in two dialogs;
an isolated network has no Dashboard form yet, but the API, `starctl` and the
XML accept it and the list shows it as **isolated**.

Network settings can be changed later from **Actions → Edit**: address, prefix,
DHCP range, DNS servers and DNS domain. The name and the bridge are structural
and stay read-only. Saving an active network restarts it so the new definition
takes effect; guests connected to it may lose connectivity briefly, and the
previous definition is restored when the restart fails. **Edit** is offered for
NAT and isolated networks only; a Linux-bridge network has no IP settings, and
its page offers autostart, destroy and remove instead.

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
| **Guest Templates** | List guest templates, create one from a registered image (name, version, operating system, default CPU, memory in GB, minimum disk with a unit selector defaulting to GiB, initial user, network interfaces, protected flag), instantiate a selected template as a background task, and delete unused templates. The template's minimum disk grows the cloned guest disk; an image that is already larger keeps its own size. Templates referenced by guests or environments automatically show Protected and reject ordinary deletion. Automatic protection clears when all references are removed; manual protection remains. Explicit administrator force deletion is still available. |
| **Image Library** | Register a qcow2/raw file that already lives in a datastore, or use **Upload Image** to stream a local file into the datastore or download a remote image from a URL. **Upload Image** offers a **Check url** reachability probe before submission, rejects a duplicate image or file with 409, and rejects loopback, link-local and multicast URLs with `422 url_not_allowed` (private addresses are still allowed as an internal image source). The API detects the format, records the size and SHA-256, and refuses to remove an image that a template still uses. A shut-off guest's system disk can also be exported from its detail page with **Export Image**; the resulting standalone qcow2 (linked-clone backing chains flattened) appears here immediately and can be used to build a template. |
| **Project Environments** | Create a guest from a **Guest Template** plus a git project. The template supplies image, CPU, memory and initial user, so those fields are not duplicated; the dialog asks for the project, the Git ref (branch, tag or Gerrit patch set), deploy key, the user's SSH keys and the clone mode (linked by default, full for a guest that does not depend on the template image). GitHub, Gerrit and other Git URLs are detected automatically: the guest path is derived from the repository name and initial user, an existing deploy key is selected for SSH URLs, and provider-specific guidance is shown. **Test access** runs the same repository preflight with the selected key before creation and reports reachability inline. The server preflights the repository, cloud-init clones the project on first boot, and the SSH panel opens for remote access. **Actions → Clone environment** (also available in the detail dialog) opens the same dialog pre-filled from the selected environment, so a duplicate only needs a new name; the server copies the project, git ref, template, clone mode, deploy key, SSH keys and post-create commands, then clones the repository and bootstraps a fresh guest. The optional **Automation repository** section accepts a separate git repository for the `.star/auto` stage scripts (URL, git ref, guest path, scripts directory and deploy key). It is preflighted and cloned in its own `clone-auto` bootstrap stage; an empty automation deploy key reuses the project deploy key. The stage scripts still run in the project checkout and receive `AUTO` pointing at the automation scripts directory. |
| **Deploy Keys** | Generate repository deploy keys or import SSH login public keys by pasting a key or choosing a `.pub` file. View, copy and download any public key later; see its type and fingerprint, and delete unused records. |
| **Task Center** | Inspect background operations such as template instantiation and environment creation, including state, progress, failure reason and the created instances. |

In LightStar and PolarStar, select the image's **Architecture** when registering
or uploading it. **Same as host** uses the target node's CPU architecture.
Choose **ARM64 (aarch64)** explicitly for an ARM64 image on an x86 node.
Older images without an architecture field default to `x86_64`. Templates and
guests inherit the image architecture. For an ISO, select the matching
architecture in **Create Guest**.

Matching architectures use KVM. An x86 node runs ARM64 guests through QEMU
TCG. An ARM64 node rejects x86 guests. ARM64 guests require the AArch64 QEMU
binary and UEFI firmware on the libvirt host. PolarStar prefers a native node
when it automatically places an environment.

In both Dashboard and PolarStar, paste a Gerrit checkout command such as
`git fetch ssh://user@review.example.org:29418/team/app refs/changes/18/98518/1 && git checkout FETCH_HEAD`
into the project or automation repository URL field. The form extracts the URL and
selects `refs/changes/18/98518/1` in the same **Git ref** field used for branches.
**Test access** checks that the patch set exists and keeps it selected when
branches load. The guest fetches that patch set and checks it out with a detached HEAD.

The submenu is deep-linkable: each tab has its own URL
(`#/automation?tab=templates`, `?tab=images`, `?tab=environments`,
`?tab=secrets`, `?tab=tasks`), and the rail count shows the combined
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
environment verdict, logs, drift, evidence bundles and SSH access; deploy keys show type,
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
instantiation and project-environment dialogs. The project credential
selector lists generated deploy keys; imported login public keys are selected
separately for guest access. Public keys must be single OpenSSH keys (up to 16 KiB)
and are validated using `ssh-keygen`. Public-key downloads use
`GET /api/v1/secret/{name}/public-key` and require administrator access.

The **Task Center** (`#/automation?tab=tasks`) shows counts for pending,
running, completed and failed tasks. Filter by state and search by task ID,
operation, user, failure reason or a created instance name. Click anywhere in a
task row (or its ID) to open its details: status, progress, creation/start/finish
times, full failure reason and links to the instances already created. Instance
links open the corresponding details, including partial results from a failed
batch.

**Project Environments → New Environment** also creates an `environment.create`
task. Submission opens its task details, with repository preflight, instance
creation and environment persistence stages. Repository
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

The guest detail page has an **SSH access** button, and the same SSH access is
also available as a **Diagnostics** tab. It shows readiness, the
suggested login user, the `ssh` command and `~/.ssh/config` snippet, the
guest's current `known_hosts` entries (host mode is `[host]:port` when the
endpoint port is not 22), an **Open WebSSH** link (shyy runs a full SSH client
in the browser and the server only tunnels the encrypted stream, restricted to
guest addresses the user can access), and a user-space port mapping table:
forward a guest TCP port (22 by default) to a free host port, then connect with
the printed command/URL. Each mapping listens on all interfaces (`0.0.0.0`) by
default; pick loopback (`127.0.0.1`) or one specific host address when it should
stay local. `LIGHTSTAR_PUBLIC_HOST` (or `--public:host`) only changes the address
returned in commands and URLs; it does not move the listener. When a guest was
rebuilt at the same address, ssh reports that the host key changed; the
**Copy host key fix** button copies a shell command that runs `ssh-keygen -R`
for the endpoint and appends the keys the guest currently offers, after which
the normal `ssh` command reconnects without the warning.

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

The **Diagnostics** action opens the environment-facts dialog with five tabs:

- **Verdict**: the environment-side `errorClass`, stage, exit code, `envSide`
  and `suggestedAction`, plus evidence references and the capture time. A guest
  that is still inside its readiness window shows **Waiting for readiness**, and
  guest/project-side failures are labelled separately from environment faults.
  Clone, post-create and bootstrap-timeout failures offer **Rerun bootstrap**,
  and a healthy project environment offers the same action so its setup can be
  re-run on demand: the server rebuilds the first-boot script from the
  environment spec, stages the deploy key again and runs it through the guest
  agent, reusing an existing checkout and publishing the same console markers
  so the verdict and the bootstrap log follow the rerun. If the image disables
  qemu-guest-agent `guest-exec`, the action does not fall back to SSH: the
  server returns `409 guest_exec_disabled` and the Diagnostics dialog shows the
  reason in the verdict pane and its status line.
- **Logs** lists the serial and bootstrap transcripts with size, SHA-256 and
  update time. View them inline or download them. The viewer displays guest
  output as text, preserves line breaks and lets you scroll long lines horizontally.
  While the Logs tab is open, its index and the selected transcript refresh
  every 10 seconds so a running bootstrap stays visible. The desktop dialog
  reserves a taller frame for the Logs tab, and the transcript textarea has no
  extra bottom margin. When the project checkout contains `.star/ai-report.md`
  (the AI review written by the default postCreate runner), the index also
  lists `ai-report` so it can be viewed and downloaded as `ai-report.md`. The
  viewer renders it as Markdown (headings, lists, tables, code blocks, emphasis
  and links); raw HTML is escaped, only http(s)/mailto links are clickable, and
  links to guest-local paths are shown as text with a tooltip. It is read
  through the guest agent's `guest-exec`; the entry is unavailable when
  `guest-exec` is disabled.
- **Drift**: the structured difference between the persistent and live domain,
  including disks, NICs and channels, plus checks for the guest agent, console
  log and cloud-init seed.
- **Evidence bundles**: capture a bundle (snapshot + redacted XML + logs +
  diagnostics + readiness facts), expand it to download entries with their
  SHA-256, and delete it with a two-click confirmation.
- **SSH access**: the same readiness, `ssh` command, `known_hosts`, **Open local
  SSH** and **Open WebSSH** controls are embedded in the diagnostics dialog. On
  the node Dashboard it also keeps the SSH address and user-space port-mapping
  editors; in the PolarStar manager it is read-only and hides those node-local
  editors.

The guest detail page also offers **Export Image** (requires `instance:rw` and
`image:rw`). The dialog asks for the image name, datastore, file, disk device
(defaults to the first hard disk), operating system and initial user. The guest
must be shut off; otherwise the dialog warns and the server answers
`409 guest_active`. The export reads only the selected system disk, leaves the
guest untouched and flattens linked-clone backing chains; the result appears
immediately in the **Automation Center → Image Library**.

Project environment details offer the same **Diagnostics** action for the
environment guest, next to **View bootstrap log** for the clone and post-create
transcript and **Refresh**, which reloads the environment record in place
without closing the dialog.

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

## PolarStar dashboard

PolarStar is the cluster manager for a fleet of LightStar nodes. The standalone
`polarstar` process or container listens on `10011` by default, with its own
configuration directory (`/etc/polarstar`), its own user and token store and its
own Dashboard. It does not need libvirt and never hosts guests: it registers
LightStar nodes, aggregates their resources and routes writes to the node that
owns them. A node keeps working exactly as before when PolarStar is down; the
node Dashboard on `10010` stays the single-node interface. A LightStar node can
also start the manager listener in-process with `-cluster:listen` /
`LIGHTSTAR_CLUSTER_LISTEN` (default `0.0.0.0:10011`, empty disables it); that
form is for lab and small deployments and shares the node's users,
`auth.json` and audit log, while the standalone PolarStar binary keeps manager
accounts and its audit trail separate.

The manager Dashboard reuses the node Dashboard's static assets but not its
navigation or page graph. It has its own mark and favicon (`polarstar.svg`, the
silver-white mark and `polarstar-favicon.svg`) and its own login page. Sign in
with a PolarStar administrator account — the manager has its own accounts,
separate from node accounts — or with a manager access token through the same
password / access-token switch. A `cluster:r` token opens the read-only shell.
Administrator sessions and `cluster:rw` tokens can manage the cluster.
An `env-automation` token opens **Environments** and can also browse **Catalog**.
In an environment owned by your account, use the log icon to follow an instance's
bootstrap output. Open the instance to inspect usage, snapshots and the SSH
command, control power or delete a stopped guest. The cluster guest list and
WebSSH remain unavailable to this token.
The manager rejects node-specific tokens.

Pages are hash routes: `#/dashboard` (the default), `#/cluster`, `#/guests`,
`#/networks`, `#/datastores`, `#/environments`, `#/catalog`, plus the
administrator-only `#/audit` and `#/users`. Detail views carry the owning node and the resource: `#/guests/<node>/<uuid>`, `#/networks/<node>/<name>`,
`#/datastores/<node>/<name>` and `#/environments/<name>`. Old `#/automation`
links redirect to `#/catalog`; the short-lived
`#/automation?tab=environments` URL redirects to the standalone Environments
page.

### Navigation rail

The left rail lists, in order, **Dashboard**, **Cluster**, **Guests**,
**Networks**, **Datastores**, **Environments**, **Catalog**, **Audit** and —
for administrators only — **Users**. **Audit** is available to administrators
(every record) and to manager guest password sessions (only their own records);
guest-owned tokens do not get the entry. The Dashboard carries no counter.
Every other entry carries one counter that refreshes every 30 seconds, right
after boot and again after a successful change: cluster shows ready nodes over
the registered total (for example `3/4`), guests shows running over the
aggregated total, networks shows active over the total, catalog shows the
combined template and image counts, audit shows the number of audit records,
and datastores, environments and users show their counts. Counts above 99 render
`99+` (the node ratio caps at `999+` for the total); the full value is in the
tooltip. A failed load shows `—` instead of
a fabricated count. The rail collapses to icons with a toggle that keeps its
state in browser storage, and becomes a top bar on narrow screens. The footer
shows the signed-in identity — a tinted initial avatar, the username and the
Administrator/Guest role; the full "Signed in as" identity is in the tooltip,
and the collapsed rail keeps the avatar. The identity is rendered on the server
(first initial, role label and rail tint) so the first paint already matches
the hydrated shell instead of showing an empty avatar or the raw `admin`/`guest`
account type while the scripts and locale catalog load. Below it, the manager
version sits on the left and the log-out link on the right of one compact row.

The aggregated list pages (Guests, Networks, Datastores, Environments) show an
**updated** timestamp and warn when data is partial: a yellow banner lists each
unreachable node with its error code, and data served from the stale window adds
**Data may be stale** after the timestamp; Catalog shows the same banner without
its own timestamp. The Cluster page instead shows each node's own status and the
health timestamp. Missing nodes are never silently presented as empty.

### Dashboard page

The Dashboard (`#/dashboard`, the default page) is the manager-wide monitoring
snapshot. It uses the existing aggregate lists and node facts and works for
read-only sessions. Eight KPI cards show ready nodes over the registered total,
running guests over the aggregate, allocated
vCPU and memory (with the running share), datastore allocation over capacity,
active networks over the total, and the guest-template / registered-image
counts; each card links to its management page. Below them, **Node health**
lists each node's probe state, guest count, CPU usage, memory usage, combined
datastore usage, version and last-seen time. A dash marks a missing measurement.
A green dot marks each ready node. When the node list is current, complete and
nonempty and every node is ready, the **Nodes** KPI value is green; a
degraded node clears the mark.
**Running guest usage** lists each running guest and its node, sampled CPU
usage, memory used and total, and disk read and write rates.
**Datastore usage** shows each datastore's allocation and capacity. Utilization
values are green below 50%, blue at 50–70%, yellow at 70–90% and red above 90%.
The page refreshes every 30 seconds and on demand; the last successful refresh
time is shown in the header.

### Cluster page

The Cluster page is the node registry and health view. The summary line reads
`N nodes · running/total instances running`; the table lists every registered
node (the built-in `localhost` row is marked **Local**). The toolbar has a
**Search nodes by name or label** box: it matches node names, ownership/placement
metadata, state/version, URL, node ID and every `key=value` label; whitespace-
separated terms are ANDed (for example `site=lab gpu=a100`), and unmatched input
shows a no-matching-entries row. Clicking a node name (or **Details** in the
actions menu) opens the dedicated `#/cluster/<name>` node detail page for every
signed-in viewer, including guest password sessions. The page mirrors the
environment detail page: a header with the state badge and **Refresh**, an
overview with four metric cards (state, instances, CPU and memory), then
multi-column `.res-fact` cards grouped under **Registration** (node ID, URL,
owner, visibility, auth type, username, insecure, role, tenant), **Runtime**
(version, commit, last seen), **Labels & capabilities**, and **Storage**
(datastore storage/capacity). CPU and memory utilisation are shown to two
decimal places. The page grows with its content and
is not capped by the list tables' 340px card height. Catalog resource/task
details keep the centered `detail-kv-only` dialog for their label/value facts
(their instance tables, action bars and lists keep their normal full-width
layout); that catalog dialog keeps the fixed `modal-lg` 800px cap (shrinking to
94vw on narrow viewports) and `min(720px, 100%)` label/value width. The
service-token metadata is not part of the node detail page.

| Column | Content |
| --- | --- |
| Node | Name (links to the **Node details** page `#/cluster/<name>`) and URL. The CPU architecture (such as `x86_64` or `aarch64`) appears beside the name when the node reports it. |
| Labels | `key=value` labels; also searchable from the toolbar filter. |
| Auth | **Service token** or **Legacy basic**, plus an **Insecure** badge when TLS verification is skipped for that node |
| Node ID | The node identity reported by the node |
| Status | **Ready**, **Degraded**, **Unreachable**, **Legacy**, **Disabled**, **Draining**, **Maintenance**, **Quarantined** or **Unknown**, with the node's message in the tooltip |
| Version | The node version, with commit and date in the tooltip |
| Instances | Running / total guests on that node |
| Capacity | Allocated / total vCPU, memory and disk from the node's facts (disk sums every datastore) |
| Last seen | Last successful probe, in browser local time with the UTC offset |
| Actions | Per-node menu (write access only) |

**Add node** registers a node with a name, URL, authentication (**Service
token** with a token, or **Legacy basic** with username and password), an
optional **Insecure** TLS switch for self-signed lab nodes, and `key=value`
labels, one per line. The credential is write-only: the manager seals it in its
registry and never shows it again.

The actions menu offers **Details**, **Edit**, **Token permissions**, lifecycle
actions, **Disable**/**Enable** and **Remove**:

- **Edit** changes the URL, authentication, credential (leave the password or
  token blank to keep the stored one), **Insecure**, `role`, `tenant` and labels;
  the node name is immutable. Saving with nothing changed reports **No changes
  to save**.
- **Token permissions** shows the service token as the node itself sees it:
  token name, owner, expiry, permission groups and expanded scopes. A missing
  scope is what appears as `node_auth` or `capability_missing` in aggregated
  reads.
- **Drain**/**Undrain**, **Enter**/**Exit maintenance** and
  **Quarantine**/**Release** change the manager-side lifecycle state after a
  confirmation. Reads keep working; writes are rejected by the states that
  require it, and the node itself is not stopped. **Disable** parks the node (no
  probes, excluded from aggregates) while keeping its registration, and
  **Enable** probes it again.
- **Remove** unregisters the node. **Force unregister** also removes a node that
  still reports instances.

A write session also gets a selection column and a batch bar: enable/disable,
drain/undrain, enter/exit maintenance, quarantine/release and remove. The
lifecycle actions ask once for the whole batch, remove reuses its dialog with a
batch name and the optional **Force unregister** switch, and the operations run
sequentially with a `succeeded/failed` summary.

Legacy 2.0.1 nodes use HTTP Basic and stay read-only: they are probed for
health and version but do not take part in aggregated reads or writes. A
read-only session sees the same registry without **Add node**, the selection
column, the batch bar, the actions column or any lifecycle entry.

### Guests page

The Guests page aggregates the guests of every reachable node. Columns are
**Node**, **Name** (links to the guest detail page), **Architecture**, **State**, **VCPU**,
**Memory** and **Owner** (the PolarStar user recorded in the guest's automation
metadata). Search matches name, architecture, node, owner and state. A client-side pager
offers 5/10/20/50 rows over the aggregated result (the manager caps an
aggregated guest list at 1000 rows). A write session also gets a selection
column and a batch bar.

**Create guest** creates one guest on a selected ready node from that node's
guest template. The dialog asks for the node, template (with its version), guest
name, owner, vCPU and memory — pre-filled from the template defaults — and
**Start after creation**. The owner must be an existing PolarStar user; when it
is left empty the signed-in account owns the guest. The request is routed to
the selected node and the list refreshes.

Row actions: **Power on** (shutoff guests), **Shutdown** and **Reset** (running
guests), **Set owner**, **Force off** (running or paused) and **Delete**
(shutoff only); the detail page can also start a crashed guest. **Force off**
and **Delete** ask for confirmation. The batch bar offers power on, shutdown,
reset, force off and delete; it acts only on the selected rows whose state
applies (the rest are reported as skipped), asks once for a destructive action,
then runs sequentially per node and reports the `succeeded/failed` counts with
the first error. Selection covers the current page only and is cleared by
filtering, paging, refreshing and after a batch.

**Set owner** opens the shared owner & visibility dialog used by guests,
catalog resources, networks and datastores. The owner is stored in PolarStar's
ownership ledger (an empty owner falls back to `admin`); only administrators
can reassign it, while owner-scoped tokens keep the owner field read-only and
can still change visibility for resources they manage. **Private** resources
are visible to the owner and administrators; **Public** resources are readable
by any signed-in account but remain writable only by the owner or an
administrator. Every resource list (guests, catalog templates/images/deploy
keys, networks and datastores) includes a **Visibility** column showing the
current Private/Public state. Ownership drives what a guest-role account can see
(see [Read-only access](#read-only-access)).

The guest detail page (`#/guests/<node>/<uuid>`) shows the newest sampled CPU
and memory usage next to the vCPU and memory configuration, disk and interface
counts, architecture, UUID, owner, creation time, title and labels, with tabs
for **Virtual disk**, **Network interface** and **Snapshots**. The **Network
interface** tab lists each interface's IP address; for an environment VXLAN
interface, where libvirt reports only the bridge (for example `vr-10001`), the
manager fills the missing address from the environment's member IP ledger, so
the mesh network address is shown next to the MAC and bridge. The owning node is
shown as a compact badge beside the page title (and in the browser tab title,
`<name> · <node> - PolarStar`); the network, datastore and environment detail
pages use the same title-row badge and tab-title format, instead of repeating a
separate node line below the actions. The datastore subtitle carries the type
and the environment subtitle the owner; the node is in the badge. Its action bar
keeps the primary power actions and **Console** / **SSH access** inline;
**Set owner**, **Export image**, **Diagnostics**, **Force off** and **Delete**
are grouped under **More**. Console opens the shared noVNC page through the manager's
authenticated WebSocket proxy. **SSH access** opens a dialog with the target
address, a copyable `ssh` command and two access modes: **Open WebSSH** (the
bundled client through the same manager proxy) and **Open local SSH** (hands
`ssh://user@host:port` to the local ssh program; copy the command when the
browser has no protocol handler). The browser never reaches the node listener
directly. **Console** needs a running guest with a configured graphical
console, and **SSH access** resolves the address and port the node computed (it
needs cloud-init or the guest agent to report one). Both interactive channels are
administrator-only: a `cluster:rw` token session sees the buttons, but the
console and proxy endpoints reject non-administrator roles. A writer also gets
**Export Image** for a shut-off guest: it reuses the same dialog as the node
Dashboard, lists only the owning node's datastores and the guest's disks, and
posts through the manager node proxy to `POST /api/v1/instance/{uuid}/export`
(the long conversion uses the long-write proxy client). The exported image is
registered on that node's image library; an active guest is rejected with
`409 guest_active`.

### Networks page

The Networks page aggregates virtual networks across nodes with **Node**,
**Name** (links to the detail page), **State**, **Mode**, **Bridge** and
**Address** columns, the same search and pager, and a batch bar for write
sessions. Row and batch actions are **Start**, **Stop** and **Delete** (with
confirmation); the manager routes each one to the owning node.

**Create network** asks for the mode first (then shows the fields that apply),
the node (ready nodes), name, bridge, and for NAT the address, prefix (`/8`–`/30`, default `/24`)
and optional DHCP range start/end. Bridge mode disables the address fields and
requires an existing bridge; the bridge field suggests bridges already seen on
the selected node. A NAT network may also leave the bridge empty so the node
creates one. The **VXLAN** mode creates a manager-owned cross-node network:
VXLAN networks have no DHCP (the dialog shows a disabled no-DHCP declaration and
submits `dhcp: false`; instances use static IPAM). Select the participating nodes, enter the IPv4 subnet (default
`10.77.0.0/24`), MTU (default 1450) and optional VNI (0 lets the manager
allocate one). Selected nodes automatically become each other's remotes: the
manager uses the node `vxlan-under` label when present, otherwise the
management address (the node URL host) as the underlay IP. Extra remote
underlay IPs can still be added one by one. The node creates a no-learning
VXLAN device, so peers are never discovered by VXLAN learning; each node has one
VXLAN bridge port per VNI with bridge-port learning and hairpin disabled, which
provides VXLAN split horizon and prevents broadcast loops in a full mesh. VXLAN networks appear with node **PolarStar**; their row menu offers **Edit** to
change the participating nodes (selected nodes stay mutual remotes, added nodes
get a segment, removed nodes have their segment reclaimed), plus delete (blocked
while an environment or template uses them); they do not offer start/stop.

The network detail page (`#/networks/<node>/<name>`) shows the node, the
start/stop and delete actions, and three tabs: **Overview** (bridge, mode,
address and netmask, live port and lease counts, UUID, type, DHCP range, DNS,
domain, autostart, and RX/TX rates with a one-hour trend), **Ports** (guest,
device, MAC, IP, model, type, source) and **Leases** (IP, MAC, hostname,
prefix, type). Statistics are best effort: a node that cannot report them
leaves the counters at `--`.

### Datastores page

The Datastores page lists storage pools across nodes: **Node**, **Name** (links
to the detail page), **Type**, **State**, **Capacity**, **Available** and
**Used %** with a usage bar that turns amber at 75% and red at 90%. Search,
pager and the batch bar are shared; the only batch action is **Delete** (with
confirmation, routed to the owning node).

The datastore detail page (`#/datastores/<node>/<name>`) shows
capacity/used/available, type, UUID, id, source and autostart with a one-hour
usage trend, plus a **Volumes** tab. The volume list reports name, type,
capacity and allocation. Directories can be opened (a breadcrumb with **Root**
and **Up one level** navigates nested listings), and a write session can select
several volumes and delete them with one confirmation; each removal is routed
to the owning node and a batch reports its `succeeded/failed` summary. Creating
a datastore is not available from PolarStar; use the node Dashboard.

### Environments page

The Environments page aggregates project environments — a guest template plus a
git project — across nodes: **Node**, **Name**, **State** (with the cluster
task ID underneath while the environment is being created), **Owner**,
**Template**, **Project** (URL and ref; only http(s) URLs become links),
**Instance** (every instance links to its guest, separated by commas)
and **Created at**. A managed environment name opens its dedicated
`#/environments/<name>` detail page (the same pattern as guests and
datastores); node-local environments keep a read-only detail dialog because the
manager has no owned record for them.

**Create environment** asks for the name, an optional node (**Auto-select
node** lets the manager place it on a ready node that has the template),
template, clone mode (**Linked** or **Full** — the disk clone mode, not an
environment copy), project URL, git ref, guest path, deploy key name,
post-create commands and SSH public keys. The manager queues a cluster task and
returns its ID, so creation continues in the background; the list shows the
task ID under the state, and the detail page/dialog shows the task's state,
stage, progress and error. **Add instance** creates additional VMs in the same
environment: every extra row supplies an instance name, node, template and clone
mode in one full-width, wrapping row (the name input stays wide enough to read
and type, and the selects and remove button share the row or wrap on narrow
screens), while the first instance uses the template and clone mode above the
list.
All instances share the project, deploy key, automation repository, post-create
commands and SSH keys. The manager creates one single-VM node environment per
instance (named `<environment>-<instance name>`), creates them sequentially in one `ct-`
task, cleans up already-created instances when a later instance fails, and deletes
all instance environments together. The request without extra instances keeps the
original flat single-VM shape.

**Environment networks** are editable in the create and clone wizard: **Add
network** inserts one optional private VXLAN row (name, IPv4 prefix, MTU and
optional VNI; an empty VNI is allocated automatically) and **Remove network**
deletes it, so the environment can be created with or without its own network.
Clones prefill the source network's name/prefix/MTU with VNI left on automatic,
so the copy receives a fresh allocation; the row can be removed or re-added
before submitting. One environment network is supported per environment and it
is attached to every instance.

If no environment network is added, a template-selected shared VXLAN network can
still be used: create it once in **Networks → Create network** (VXLAN mode) and
select it as a network interface when adding a template in **Catalog**. When an
environment instance uses that template, PolarStar resolves the selected VXLAN
network, allocates a static private IP for the instance and passes the
attachment to the node; the node attaches the overlay NIC (reusing the
template's VXLAN interface when present) and writes cloud-init network-config.
Instances can then choose their own node; without a template-selected VXLAN
network all instances must share one node. The detail page shows the environment
network name, VNI, subnet and MTU (and each instance's private IP); the
Instances table's **Networks** column lists the networks attached to each
instance. Deleting an environment releases its instance IPs and private
environment network but keeps shared VXLAN networks; deleting a shared network
reclaims the node segments.

Users with environment write access get a selection column, a per-page select-all and a batch bar
with **Delete**: only manager-owned environments that are not creating or
deleting are eligible, so node-local rows are skipped. The batch asks once and
deletes each eligible managed environment sequentially, reporting created /
skipped / failed counts and clearing the selection afterwards. A read-only
session sees the same rows without selection or batch controls. Managed
environments offer **Clone environment** on the detail page: it opens the create
wizard pre-filled from the source with every field editable (name, node,
template, instances, environment network, project URL/ref/path, deploy keys,
automation repository, post-create commands and SSH keys), then submits the
edited definition as a new manager `ct-` task. The source-copy API
(`POST /api/v1/cluster/environments/{name}/clone`) remains available for
name-only clones.

The managed environment detail page (and the node-local read-only dialog)
shows the state and owner, the cluster task, template and clone mode, overview
facts, the project definition, the environment/shared network summary (name,
VNI, subnet and MTU) and an **Instances** table with **Name**, Node, Template,
Clone mode, State, **Networks**, Instance and Error. Instance rows (guest links
and bootstrap-log buttons) live in that table only; managed views omit the
duplicate **Instance** fact/metric. The list row's Instance column and the
detail page list every instance; node-local details keep their single Instance
field. **Refresh** reloads the definition, task state and instances in place (a
node-local dialog reloads the aggregated list entry). Users with write access
can **Delete** a managed environment and confirm removal of the record and its
instance guests; a running creation task explains why deletion is blocked.
Direct links to `#/environments/<name>` open the detail page. The environment
detail card grows with its content (it is not capped at the list tables' 340px
card height).

### Catalog

The Catalog page is the manager-wide view of each node's automation catalog,
with five tabs: **Guest Templates**, **Image Library**, **Deploy Keys**,
**Codex Auth** and **Task Center**
(`#/catalog?tab=templates|images|secrets|auth|tasks`). Every aggregated row
starts with the **Node** that owns it, so the tables need no node filter; a
search box filters the current resource tab and a refresh button reloads it.

| Tab | Columns |
| --- | --- |
| Guest Templates | node, name, image, architecture, version, vCPU, memory, protected |
| Image Library | node, name, architecture, datastore, file, format, size |
| Deploy Keys | node, name, type, fingerprint, created |
| Codex Auth | per-account records for admin and guests; an admin **Codex auth account** selector (admin identity only); three independently configurable providers (Codex API Key/auth.json, DeepSeek, codex-lb), a Default authentication radio, per-provider server URL/model/think mode, write-only controls, a Test backend action and a Download config action |
| Task Center | node, ID, operation, target, state, progress, created; click the ID for the full task detail (stage, timestamps, error/errorCode, item list, progress bar) |

**Codex Auth** manages per-account encrypted catalog credentials that are
synced into guest `~/.codex` before bootstrap. Each manager account (admin and
every guest) has its own record; environments use their owner's auth and an
owner without auth gets none (there is no fallback to admin or the node
catalog). An administrator identity (admin session or admin-role token with the
`admin` scope) sees a **Codex auth account** selector and can view, save, test,
download or clear any account's auth; other identities manage their own record
only. On the manager a guest password session manages its own record (without an
owner selector); the node listener keeps guest password sessions out of Codex
auth. All three providers can be configured at once per account. The **Default
authentication** radio chooses the one bootstrap uses for the selected account;
only configured providers are selectable and clicking one saves the default
immediately. Each provider has its own Save, Clear, Test backend and
Download config actions and confirmation before Clear. **Download config** is
enabled only when the provider is configured and downloads the selected
account's currently saved `~/.codex` bundle as `lightstar-codex-auth-<provider>.zip`. The
zip holds the files bootstrap would write for that provider at the archive root
(Codex: `auth.json` + `config.toml`; DeepSeek: `config.toml` + `models.json`;
codex-lb: `config.toml`), rendered from the same bootstrap settings as the
guest install (without project trust entries; `auth.json` is the stored
document); extract it into `~/.codex` on the local machine.
The download uses the saved configuration, not unsaved form edits, and does not
depend on which provider is the default. Because it contains plaintext
credentials, Save/Clear/Test/Download are shown to an administrator session, an
admin-role token with the `admin` scope, or (for their own record) a manager
guest password session or a token carrying `env:rw` (`env-automation`) or
`catalog:rw` (`owner-admin`); a read-only identity such as a `cluster:r` or
`catalog:r` token sees status, effective settings and a disabled Test backend
button only (no operation permission), and the API rejects
write/test/export/download with 403. The node listener keeps guest password
sessions out of Codex auth (administrators and scoped tokens only). Managing another account with `?user=<account>` requires the admin
identity. Codex switches between an OpenAI API key
mode (written as `~/.codex/auth.json` with `auth_mode=apikey`) and an
`auth.json` mode that accepts an uploaded or pasted document. All three
providers expose a server URL (for Codex in API-key mode), a model field that
accepts a custom name, and a think-mode selector; defaults are prefilled. The
saved model and think mode are written to `~/.codex/config.toml`.

Saving a provider keeps the others; when no default was selected, the first
saved provider becomes the default. Saving a configured provider with an empty
credential input updates only its URL/model/think mode and keeps the stored
secret. Clearing the default falls back to another configured provider; clearing
all providers leaves no default. Only the active provider's files are installed
on the guest. Switching providers removes managed `auth.json` (marked by
`.lightstar-auth.managed`), `config.toml` and `models.json` files written by an
earlier LightStar bootstrap, while user-created files without those markers are
left alone. Secrets are never returned by the API, so credential inputs are
write-only; status shows configured/updatedAt, effective server URL, model,
think mode and `authMode` for Codex. The **Test backend** button sends a minimal
streaming Responses API request using the current form values (a blank
credential uses the stored key and a blank URL uses the stored/default address),
reports provider/model/think mode/URL/latency or the backend HTTP error, and
does not save or change the catalog; it is hidden for Codex auth.json mode.
The node listener exposes the same API under `secret:r`/`secret:rw` on the node:
it targets the caller's own node account by default, and an administrator
identity can still select another account with `?user=` (the owner selector is
manager-only). The
equivalent CLI is `starctl catalog auth
show|set-codex|set-deepseek|set-codex-lb|use|clear` (see [CLI](cli.md)); it
operates on the caller's own record, so an administrator uses the Dashboard
account selector or `?user=<account>` to manage a guest's auth.

A cluster writer (`cluster:rw` or an administrator) also gets a selection
column, a per-page select-all and a batch bar:

| Tab | Batch actions |
| --- | --- |
| Guest Templates | Distribute, Delete |
| Image Library | Download, Distribute, Delete |
| Deploy Keys | Download public key, Distribute, Delete |
| Task Center | Delete (finished tasks only) |

The selection is cleared by a filter change, a tab switch or a reload, so a
batch never reaches a row that is no longer listed. **Distribute** copies every
selected row to one target node as a single manager task: the request carries
one group per source node and is answered immediately with `202` and a `ct-`
task id, so a selection that spans nodes is still one operation to follow. The
copy keeps running on the manager, which means the dialog — and the page or
browser — can be closed while it runs; the Task Center shows the task until it
reaches `done` or `failed`. A guest template also carries the images it
references. **Delete** asks once for the whole batch and runs the deletes
sequentially; a resource the node refuses with `in_use` or `protected` is
retried after one **Force remove** confirmation. The task batch deletes only
task records, keeps the guests they created, and leaves running tasks
unselectable.

A read-only session sees the same rows without the selection column, batch bar
or per-row action menu. Creating, uploading and downloading individual files
remain available to a writer from the row menu (and the owning node's
**Automation Center**). **Add template** accepts one or more network interfaces:
each row is a drop-down of the networks available on the selected node (local
libvirt networks plus manager-owned VXLAN networks that include that node) and
submits an interface with model `virtio`; use **Add network interface** to add
rows (up to 8) and the row's remove button to drop one.

### Audit page

The **Audit** page (`#/audit`) sits between Catalog and Users. Administrators
read the whole trail; a manager guest password session reads, filters, facets
and exports only its own records (`user` is forced to its username, even if the
URL asks for another account), while a guest-owned token does not see the entry
and falls back to `#/dashboard` if it opens the hash (see
[Read-only access](#read-only-access)). The page reads the manager's own audit
trail: the writes the manager performs, including the records it attributes to
the targeted cluster node, with one row per request.
Every non-GET `/api` write is recorded: manager-local writes such as accounts,
access tokens and the node registry, and writes routed to a node through
`/api/v1/nodes/{node}/proxy/...`, which are audited as
`node.proxy.create`/`node.proxy.update`/`node.proxy.delete` against the node
they targeted. The owning node keeps its own detailed record of the same
request, and `requestId` joins the two. The rail badge shows the record count.
In the in-process manager form the trail is the node's shared history, so that
node's local records appear too.

The table has ten columns: **time** (browser time zone with the UTC offset),
**user**, **action**, **node**, **target** (with the URL underneath),
**method**, **status**, **result** (truncated), **client** and a trailing
**Actions** column. The ⋯ menu in that column offers **View details** (opens the
record dialog) and **Copy Request ID** (copies the correlation ID; disabled when
the record has none).

The search box filters the trail live — it applies as you type, and Enter
applies immediately — and also matches node and request ID. **Advanced filters**
keep the user, action, node, method, status class (`2xx`–`5xx`) and from/to
date-time filters and apply on change; **Reset** clears the search and every
advanced filter. The search box, **Advanced filters**, **Reset**, **Export CSV**,
**Refresh** and the total count all sit in one toolbar row. Paging is
server-side with 5/10/20/50 rows per page (10 is the default): the pager shows
the `start–end / total` range plus previous/current/next controls, and
**Export CSV** downloads every record matching the current filters, not only the
current page. The manager's CSV header is
`Date,User,Action,Method,URL,Target,Node,RequestId,Status,Result,Client`; the
node Dashboard's own audit page is unchanged — its CSV export keeps nine columns
without Node and Request ID, its guests still read only their own records, and
its meta endpoint still returns only users and actions. Clicking a row (or
pressing Enter on it) opens the record: its method and status in the header,
plus date, user, action, URL, target, node, request ID, status, result and the
client address.

The request ID is the correlation key between the two trails: the manager sets
`X-LightStar-Request-Id` (generated when the caller did not supply one), stores
it with the row and forwards it to the node with the proxied request, so the
node audit record carries the same ID and a manager row can be matched to the
node record.

### Users and access tokens

The **Users** page is administrator-only and manages PolarStar's own accounts,
not node accounts: create a user (role **Guest** or **Administrator**, with a
password), edit the role, reset a password, select one or several users in
**Actions → Delete user**, and open a user's **Access Tokens**. Deleting an
account revokes its tokens.

The **Access Tokens** tab (`#/users?tab=tokens`, optionally `&user=<name>`)
lists manager tokens with name, owner, permission groups, creation and expiry
time, opens a read-only detail dialog on a row click, and revokes tokens from
the row action. **Create Access Token** uses the same permission-group dialog,
but only the manager presets are offered:

| Group | Expands to |
| --- | --- |
| `cluster-read` | `cluster:r` |
| `cluster-write` | `cluster:r`, `cluster:rw` |
| `env-automation` | `catalog:r`, `env:rw` |
| `owner-admin` | `catalog:rw`, `image:rw`, `guest:rw`, `network:rw` |

`owner-admin` gives the same catalog, image, guest and network actions as an
administrator, but only for resources whose owner is the token owner (public
resources remain read-only). It can manage its own account's
Codex/DeepSeek/codex-lb auth and its own access tokens (as can `env-automation`);
node management, users, audit, other accounts' tokens and other accounts' Codex
auth stay out of scope.

Select only **Environment automation** for a runner. Its dashboard opens
**Environments** and also offers **Catalog**. It can read templates, images
and public key information, manage environments owned by its account and
check their tasks. The wizard gets node names from the template catalog.
Enter Git refs directly. The node checks repository access during creation.

The dialog also asks for the owner, token name and expiry (default `720h`), and
shows the expanded scopes. A manager token created without a group defaults to
`cluster:r`. The secret is shown exactly once with a copy button, and
revocation takes effect immediately. The automation badge shows
`catalog:r + env:rw`.

### Read-only access

A token with only `cluster:r` can browse the cluster in read-only mode; a
**Guest** password session on the manager is an owner-scoped self-service
identity (see below). For a `cluster:r` token the shell renders the same data
views but hides every write entry — **Add node**, create dialogs, row action
menus, batch bars, owner and lifecycle actions — and shows a **Read only** chip
in the rail footer. The manager API enforces the same rule for that token:
GET/HEAD are allowed and mutations are rejected.

A guest password session on the manager additionally sees only guests and
environments whose automation metadata owner is its PolarStar username:
aggregated lists are filtered before pagination, and a direct read of a guest it
does not own returns `instance_not_found`. It can open the **Access Tokens**
page, manage its own **Codex Auth** tab, create/manage/delete its own
environments, and create/manage/delete its own catalog resources (templates,
images, deploy keys); its environment page shows **Create environment** and
the catalog page shows Add buttons and actions only on rows it owns. It can
also operate and delete its own guests (start/shutdown/reset/force off/delete),
change their owner/visibility (owner stays itself), export an image from its
own guest, and read its own diagnostics/evidence through the node proxy. Other
owners' guests (even public ones) keep every VM action visible but disabled.
It still cannot write nodes, networks, datastores or create guests, use node
proxies for other resources, delete task history, or manage users and other
accounts' resources. Because it can write owned resources, it no longer shows
the **Read only** chip; other pages remain read-only. Node-listener guest password
sessions remain read-only. It can read node information (list, detail and
facts; names, status, labels, capacity and fact summaries) even for
admin-private nodes so the environment wizard, catalog pickers and cluster
views work; node writes and node service-token metadata stay denied. Networks,
datastores and catalog rows stay owner/public filtered. In the guest list and
detail, a guest password session sees every VM action button; actions for
guests it owns are enabled when the state allows, while other guests' actions
stay visible but disabled. The environment create wizard keeps the repository **Test access**
buttons for administrators and guest password sessions, and read-only Codex
Auth summaries show a disabled **Test backend** button. Administrator sessions and tokens with cluster-wide
read access see all environments. **Users** requires an administrator account.
**Audit** is available to administrators (with cluster-wide read access when
using a token) and to manager guest password sessions, which see only their own
records; guest-owned tokens keep the existing denial. An administrator's
`cluster:r` token can still open both pages, while a token with only
`env-automation` cannot open either page, the remote console or WebSSH. Guests
signed in with a password can open the console and WebSSH for guests they own.
A guest password session or guest-owned token can also open the self-service
**Access Tokens** page; it manages only tokens owned by itself.

### Manager API and refresh behaviour

Manager endpoints live under `/api/v1/nodes` and `/api/v1/cluster`, and the
manager's own audit trail under `/api/audit`; a node API
without a typed manager endpoint is reachable through
`/api/v1/nodes/{node}/proxy/...`, which swaps the caller's session for the
node's service token. `starctl cluster …` uses the same endpoints. Reads are cached briefly (instances, networks and datastores 2 s;
templates, images and environments 5 s) and may be served stale for up to 30 s
while a node is unreachable, with `partial`/`stale` metadata and the banner
described above. Writes go to the owning node with a request id and are audited
on the manager. Aggregated lists are requested with a per-request limit (1000
rows for guests, environments and catalog; the network and datastore lists use
the manager's default 100-row page), so an extremely large fleet can be
truncated. Pages refresh on demand (the **Refresh** button) unless noted; the
rail counters also refresh after a successful change and every 30 seconds.
Cluster API responses are `no-store`. For the full design see
[multi-node management](multi-node-management.md) and
[multi-node MVP](multi-node-mvp.md).

## Related documentation

- [Architecture guide (中文)](architecture.md) — modules, request flows, persistence,
  and deployment topology.

- [starctl CLI guide (中文)](cli.md)
- [Multi-node management design (中文)](multi-node-management.md) and
  [multi-node MVP (中文)](multi-node-mvp.md) — the PolarStar control plane,
  node registration, scopes and rollback.
- [Multi-node automation (中文)](automation-multi-node.md) — cluster environments
  and topology orchestration.
- [API permissions (中文)](api-permissions.md) — the scope matrix behind accounts
  and tokens.
- [README](../README.en.md)

The node Dashboard has no cluster page of its own: an old `#/cluster` bookmark
is redirected to the PolarStar Dashboard on port `10011`.
