# LightStar

LightStar is an AI-oriented automated testing platform built on libvirt. It gives
AI agents and CI/CD control loops disposable virtual environments plus
machine-readable facts about them, and exposes the whole lifecycle through a web
Dashboard, REST API, `starctl` command line client and a Python SDK. The same
platform manages virtual machines, virtual networks, storage and Linux bridges.

Beyond VM management it ships an automation surface designed for AI agents and
CI: guest templates and images, scoped API tokens, background tasks, SSH access
with browser WebSSH and user-space port mappings, project environments that
create a guest from an image, inject an SSH deploy key and clone a git repository
on first boot, and a standard-library Python SDK for the same API.

The product is organized around two scenarios: SSH-reachable development/test
environments, and disposable AI/CI-driven automated test environments. Both
share the same Environment/Instance model and automation API.

All project documentation and their Chinese versions are listed in the
[documentation index](docs/README.md) (简体中文).
For module responsibilities, request flows, persistence, and deployment topology,
see the [architecture guide (中文)](docs/architecture.md).

Version **2.1.0** renames the command line client from `startctl` to `starctl`
(scripts invoking `startctl` must switch to `starctl`) and rounds out PolarStar:
its Dashboard shows cluster health, node capacity and usage, running guest
usage and datastore utilization; cluster nodes support batch lifecycle and remove
actions; the Catalog supports multi-select distribute/delete; guest disks carry
capacity/allocation and link to the owning datastore; and console/WebSSH keep the
manager brand. Guest lifecycle/TTL reclaim and failed-batch rollback are
included; `/api`, `/api/v1`, the Dashboard and the Python SDK keep their
contracts.

The release continues to manage local datastores and guest images as files and
directories. Libvirt continues to manage virtual machines, snapshots, and
virtual networks. Existing numbered directory pools are imported in place,
retaining their UUIDs and disk paths. See the
[container and migration guide](docker/README.md) ([中文](docker/README.zh-CN.md)).

<!-- TOC -->
## Contents

- [Screenshots](#screenshots)
- [AI-native test delivery](#ai-native-test-delivery)
  - [Status and next capabilities](#status-and-next-capabilities)
- [Run with Docker Compose](#run-with-docker-compose)
  - [PolarStar cluster manager](#polarstar-cluster-manager)
  - [Upgrade](#upgrade)
- [Dashboard and CLI](#dashboard-and-cli)
- [Automation and project environments](#automation-and-project-environments)
  - [What you can automate](#what-you-can-automate)
  - [Token scopes](#token-scopes)
  - [End-to-end example](#end-to-end-example)
  - [First boot, logs, and cleanup](#first-boot-logs-and-cleanup)
  - [Server prerequisites](#server-prerequisites)
- [Test](#test)
- [Repository structure](#repository-structure)
<!-- /TOC -->

## Screenshots

Screenshots of guest instances, virtual networks, Linux bridges, and local
datastores are shown in the [Dashboard guide](docs/dashboard.md)
([中文](docs/dashboard.zh-CN.md)).

## AI-native test delivery

LightStar is the execution and evidence substrate for AI-driven test delivery.
The Dashboard is a convenience; the product contract is the machine-readable
surface that an agent or CI orchestrator drives:

1. **Plan** — choose a template/image and create a disposable guest or project
   environment through `/api/v1`.
2. **Execute** — wait on the background task and readiness, run tests over
   SSH/WebSSH or a user-space port map, and rerun project bootstrap when needed.
3. **Observe** — read environment facts with a stable vocabulary: diagnostics
   (`errorClass`, `stage`, `suggestedAction`), log index with SHA-256,
   persistent/live drift and the resumable event stream.
4. **Prove** — capture an evidence bundle (redacted XML, logs, snapshot
   references, diagnostics) whose entries are hashed, so a decision can be
   replayed after the guest is destroyed.
5. **Decide and clean up** — the agent or delivery gate decides PASS/FAIL, then
   deletes the environment; the evidence stays verifiable in the bundle store.

Two properties make this safe for AI control loops: environment facts are
read-only and separated from business verdicts, and every action is available
through a scoped API token (`instance-read`, `instance-write`, `catalog-read`, `catalog-write`)
with deterministic task, event and error contracts. `starctl` and the Python SDK
expose the same API, so an AI agent, a CI job and a human operator share one
contract. See the [architecture guide](docs/architecture.md) for how LightStar
implements the substrate, and the
[AI-native test delivery design](docs/ai-native-test-delivery.md) for the upper
control loop (facts sidecar, guard gateway, evidence and delivery gates).

### Status and next capabilities

The AI-automation testing substrate is in place in the current tree: `/api/v1`
with scoped tokens, images/templates, cloud-init project environments and
bootstrap, SSH/port mapping/WebSSH, the environment facts layer (diagnostics,
log hashes, drift, evidence bundles, event watermark), multi-member PolarStar
cluster environments, and manager-owned VXLAN networks with static member IPAM.
Automation skills live under [docs/automation](docs/automation/README.md): the
direct-node [SKILL.md](docs/automation/SKILL.md) and the packaged
[PolarStar `polarstar-env` skill](docs/automation/polarstar-env/SKILL.md). The
next capabilities fall into four groups:

- **Run lifecycle**: TTL/janitor, label-based bulk cleanup, task cancellation,
  failure compensation and a bounded task queue (environments still require an
  explicit delete; TTL and bulk cleanup are not implemented).
- **Run outputs**: artifact API, structured results and log follow (reports are
  still pulled by CI/AI over SSH/rsync).
- **Test topology**: environment links, multiple networks, a topology editor
  and node-segment reconciliation are still planned; a shared VXLAN network with
  static member IPAM is implemented.
- **Observability and governance**: Prometheus `/metrics`, quotas/rate limits,
  OpenAPI/webhook; PolarStar admission/placement automation, cluster events and
  segment reconciliation.

The development-environment track adds persistence and ergonomics: `persistent`
lifecycle, idle shutdown, durable port maps, snapshot rollback, deploy-key
reuse/rotation. See [capability gaps (中文)](docs/capability-gaps.md) for the
full list, priorities and sequencing, and the
[product roadmap v0.13 (中文)](docs/product-roadmap.md) for implementation
status.

## Run with Docker Compose

On a host with libvirt and Docker Compose, build and run the LightStar client:

```bash
git clone https://github.com/danieldin95/lightstar.git
cd lightstar
git checkout v2.1.0
docker build -f docker/Dockerfile -t lightstar:2.1.0 .
LIGHTSTAR_SOCKET=/var/run/libvirt \
  docker compose -f docker/docker-compose.yml up -d --no-build lightstar
```

The service listens on `https://<host>:10010` when certificates are present in
`/opt/lightstar/cert`, or HTTP otherwise. Configuration is stored in
`/opt/lightstar/conf`, and the default datastore is under `/opt/lightstar/data`.
For a self-contained test host, build both images with `make image` and run
`docker compose -f docker/docker-compose.yml up -d --no-build`.

The [GHCR package](https://github.com/users/danieldin95/packages/container/package/lightstar)
also contains the client image. Access depends on its GitHub visibility and
permissions.

For a native Linux installation, build the self-extracting package with
`make bin` and follow the [binary installation guide](dist/README.md)
([中文](dist/README.zh-CN.md)).

### PolarStar cluster manager

[![PolarStar architecture: a central control plane for autonomous LightStar nodes](docs/images/multi-node-architecture.svg)](docs/images/multi-node-architecture.svg)

**PolarStar architecture.** Clients (Dashboard on 10011, `starctl`, SDK/CI) reach
the cluster through PolarStar, which keeps the node registry, fans out aggregate
reads with explicit `partial` results, routes writes to exactly one node and
decides placement. PolarStar holds its own accounts, tokens, audit log and
cluster metadata, but no libvirt connection, resource facts or guest data path.
Each LightStar node stays autonomous and is the source of truth for its guests,
networks, datastores, tasks, events and evidence; its local Dashboard, API and
CLI never go through PolarStar, so a manager outage does not affect local use.
The [multi-node management design](docs/multi-node-management.md) describes these
paths in detail.

The same image runs the cluster manager in its own container. It keeps its state
under `/opt/polarstar/conf`, listens on 10011 and needs no libvirt access; the
[container guide](docker/README.md#polarstar-the-cluster-manager-container) has
the full reference.

```bash
mkdir -p /opt/polarstar/conf
docker compose -f docker/docker-compose.polarstar.yml up -d

# on a host that also runs a node: layer both files
docker compose -f docker/docker-compose.yml \
               -f docker/docker-compose.polarstar.yml up -d lightstar polarstar
```

Register each node once with `starctl cluster node add`, using a service token
created with `--scope node-service`; a node works without a manager too.
Self-signed lab nodes can be registered with `--insecure` (per node), and 2.0.1
nodes without the federation API can be added read-only with
`--auth legacy_basic --username … --password …`.
Accounts with the `guest` role in PolarStar's own user store can sign in as
**owner-scoped self-service** identities on the manager: they see the unified
view, manage their own tokens and Codex auth, create/manage/delete their own
environments and catalog resources (templates/images/deploy keys, owner fixed
to themselves), and use console/SSH for guests they own. They cannot manage
users, other accounts' resources, node/network/datastore/guest writes, or
node proxies outside catalog and environment preflight. Guest password
sessions remain read-only on the node listener; guest tokens keep their
explicit scopes.

Cluster automation (environment/topology orchestration across nodes) is built on
the same control plane; see the
[multi-node automation design](docs/automation-multi-node.md) for its scope and
phases. Phase A added single-member cluster environments, Phase B1 multi-member
environments, and Phase C manager-owned VXLAN networks (Networks → Create
Network), template network selection, static member IPAM and node segment APIs.
Links, multiple networks, a topology editor and node-segment reconciliation are
still planned; the VXLAN mesh implementation is described in the
[VXLAN mesh note](docs/vxlan-mesh.md).

### Upgrade

Rebuild or pull the client image, then recreate only the client container; the
configuration, certificate, and datastore volumes are reused:

```bash
docker build -f docker/Dockerfile -t lightstar:2.1.0 .
docker compose -f docker/docker-compose.yml up -d --no-build lightstar
```

When using the published image, run `docker compose pull lightstar` before the
`up` command instead of building.
The manager is upgraded the same way: recreate `polarstar` after
pulling or building the image, and its config volume carries the node
registry across the restart.

## Dashboard and CLI

The web Dashboard manages guest lifecycle and devices, snapshots, storage,
virtual networks, Linux bridges, an audit log, and user accounts, with
administrator and guest roles and per-guest instance assignments. See the
[Dashboard guide](docs/dashboard.md) for features, roles, permissions, and
screenshots.

`starctl` provides the same management functions from a shell and is included
in the container image. See the [starctl CLI guide (中文)](docs/cli.md) for
authentication, commands, scripting, and troubleshooting.

`auth.json` stores only bcrypt hashes, so a forgotten password cannot be
recovered. Reset it offline instead: `starctl passwd-reset --conf
/etc/lightstar --user admin --generate` writes a new hash and credential
version and prints the generated password once. A running LightStar
hot-reloads the file within about two seconds, so no restart is needed; the
new credential version still invalidates existing sessions. In the container
run `docker exec lightstar /usr/bin/starctl passwd-reset --conf
/etc/lightstar --user admin --generate` and the container picks the change up
automatically. Add `--hash` to print the hash and version without touching
`auth.json`.

The Dashboard also has an **Automation Center** with **Guest Templates**, an
**Image Library**, **Project Environments**, **Deploy Keys** and a **Task
Center**, plus an SSH panel on every guest. API access tokens are part of user
management: the **Users** page has an **Access Tokens** tab for issuing,
filtering and revoking scoped tokens for any account. On the PolarStar manager,
guests also get a guest-only **Access Tokens** page for their own account.

## Automation and project environments

LightStar exposes a versioned automation API (`/api/v1`) next to the Dashboard
API. The same surface is available from `starctl` and the Python SDK
(`python/lightstar`), and the Dashboard's Automation Center is built on it, so an
AI agent or a CI job can register an image, create a guest from a template, wait
for SSH, forward a port, read the environment facts, capture evidence, and
delete everything again without touching the Dashboard.

### What you can automate

| Capability | What it does | Entry points |
| --- | --- | --- |
| Image library | Register an existing qcow2/raw datastore file, or export a shut-off guest's system disk as a standalone image; detect format and record sha256 | `starctl image ...`, `/api/v1/image`, `/api/v1/instance/{id}/export` |
| Guest templates | Image, CPU/memory, NIC and initial-user defaults; protected while guests or environments reference it | `starctl template ...`, `/api/v1/template` |
| Scoped API tokens | Bearer tokens with resource scopes, expiry and revocation; administrators issue them from node permission-group presets (`instance-read`, `instance-write`, `catalog-read`, `catalog-write`, `node-service`) or the PolarStar presets (`cluster-read`, `cluster-write`, `env-automation`, `owner-admin`); on the PolarStar manager guests also manage tokens for their own account (a guest token can only mint a subset of its own scopes); also usable as a Dashboard login for the token owner | `Users → Access Tokens` (administrator) / **Access Tokens** (guest), `starctl token ...`, `/api/v1/token` |
| Guest lifecycle | Create from a template or image, labels, batch creation, idempotent retries (process-local cache), wait for SSH | `starctl guest ...`, `/api/v1/instance` |
| SSH access | SSH bundle, manual address for images without cloud-init, host-port forwarding (listens on `0.0.0.0` by default; narrow with `--bind`), WebSSH | `starctl guest ssh` / `starctl guest portmap`, `/api/v1/instance/{id}/ssh` |
| Project environments | Deploy key, access preflight, first-boot clone, post-create hook and bootstrap log | `starctl environment ...`, `/api/v1/environment` |
| Agent auth | Store Codex API-key/auth.json, DeepSeek and codex-lb credentials **per account**; environments use their owner's auth (no auth is injected and there is no fallback when unconfigured); the selected default, model and think mode are applied by bootstrap; administrators can switch accounts, and guest password sessions/guest tokens manage their own auth; download each provider's `~/.codex` config bundle for the selected account | PolarStar **Catalog → Codex Auth**, `starctl catalog auth ...`, `/api/v1/catalog/auth` |
| Cluster networks | Manager-owned VXLAN networks with per-node segments, template selection and static IP allocation for environment members | PolarStar **Networks**, `/api/v1/cluster/networks` |
| Environment diagnostics | Environment-side `errorClass`, stage, exit code and `suggestedAction`; never a business verdict | `starctl guest diagnostics`, `/api/v1/instance/{id}/diagnostics`, `/api/v1/environment/{name}/diagnostics` |
| Log index | Console and bootstrap transcripts with sha256, size and first-seen, for read-only facts consumers | `starctl guest logs` / `guest log`, `/api/v1/instance/{id}/logs` |
| Evidence bundle | One verifiable capture: snapshot id, redacted domain XML, transcript, readiness facts and diagnostics | `starctl guest bundle`, `/api/v1/instance/{id}/bundle`, `/api/v1/instance/{id}/forensics` |
| Configuration drift | Structured diff between the persistent and live domain (disks, NICs, channels, console) | `starctl guest diff`, `/api/v1/instance/{id}/diff` |
| Tasks and events | Persisted background tasks for batch and async creates, plus an SSE event stream with resumable ids | `starctl task ...`, `/api/v1/task`, `/api/v1/events` |

The manager catalog also holds Codex, DeepSeek and codex-lb agent credentials
**per account**: admin and each guest have their own records, and environments
use the auth of their owner (an unconfigured owner gets none; there is no
fallback to admin or the node catalog). All three can be stored at once per
account; the default selected in the Dashboard, together with its model and
think mode, is what bootstrap writes into the guest's `~/.codex`. An
administrator can switch accounts in Codex Auth to manage another account's
auth; on the PolarStar manager a guest password session or a token with
`env-automation`/`owner-admin` manages its own (the node listener keeps guest
password sessions out of Codex auth). See the
[Dashboard guide](docs/dashboard.md#catalog) and the [CLI guide](docs/cli.md)
for the fields and `catalog auth` commands.

The diagnostics, log, diff and bundle endpoints are the read-only facts a
control loop consumes before it acts; the corresponding writes keep flowing
through the normal guest and environment APIs. Diagnostics only classifies
environment faults (disk, boot, cloud-init, network, SSH, bootstrap timeouts)
and marks guest-internal failures such as a failing clone or post-create hook
as `envSide: false`, so business attribution stays with the caller. A capture
is stored outside the guest directory and survives guest deletion; console
passwords in the XML are redacted and cloud-init user-data is never included.
Every event carries an `id` and `seq`; reconnect with `Last-Event-ID` (or
`?lastEventId=`) to resume without gaps, and look for `stream.reset` when the
watermark has fallen out of the ring. `instance:r` tokens can read all of the
facts but cannot capture a bundle. The Dashboard offers the same view from the
guest page's **Diagnostics** action and from project environment details:
verdict, downloadable log index, drift, and evidence capture, inspection and
deletion. The architecture for the AI-native test and
delivery system built on these facts is in
[docs/ai-native-test-delivery.md](docs/ai-native-test-delivery.md) (中文).

### Token scopes

Tokens are usually created by an administrator, from the **Users → Access
Tokens** tab for any account or with `starctl token ...`; on the PolarStar
manager a guest can also manage its own account's tokens from the **Access
Tokens** page (only its own account; a guest token can only mint a subset of its
own scopes). The plaintext value is returned only once. `--expires` accepts a Go duration (`24h`) or an RFC3339
timestamp, and a token without a scope defaults to the listener default
(`instance:rw` on a node, `cluster:r` on the manager). The token owner
can also sign in to the Dashboard with it: use the login page's **access token**
mode, paste the token into the password box, or pass HTTP Basic
`username:token`. Such a session carries the token's scopes and is invalidated
as soon as the token is revoked or expires.

Tokens are usually issued from permission-group presets. A group is
expanded to the fine scopes below when the token is created, the stored token
keeps the expanded list, and API responses also report the matching `groups`.
The identifiers stay stable for the API and CLI; the Dashboard shows the
capability name so the label matches what the group really grants:

| Group id | Expands to | Dashboard label |
| --- | --- | --- |
| `instance-read` | `instance:r` | Guest instances · read only |
| `instance-write` | `instance:rw` | Guest instances · read/write |
| `catalog-read` | `template:r`, `image:r`, `secret:r` | Catalog & deploy keys · read only |
| `catalog-write` | `template:rw`, `image:rw`, `secret:rw` | Catalog & deploy keys · read/write |
| `node-service` | `node:identity:r`, `node:facts:r`, `node:instances:r/rw`, `node:networks:r/rw`, `node:datastores:r/rw`, `node:catalog:r`, `template:r/rw`, `image:r/rw`, `secret:r/rw` | Node service |
| `cluster-read` | `cluster:r` | Cluster · read only |
| `cluster-write` | `cluster:r`, `cluster:rw` | Cluster · read/write |
| `env-automation` | `catalog:r`, `env:rw` | Environment automation |

The last three presets are available on PolarStar (port 10011). For environment
jobs, select only **Environment automation**. The token can read the catalog,
manage its owner's environments and check their tasks. It has no node proxy
or cluster-wide access. On the PolarStar manager, guest-owned tokens may hold
only **Cluster · read only**, **Environment automation** and **Owner resources ·
read/write**, or fine scopes within their union; `cluster-write` (`cluster:rw`)
and the `admin` scope require an administrator-owned token (guest creation
returns 422 and the Dashboard hides **Cluster · read/write** for guest owners).
Node-side scopes on the node listener are not part of this manager allowlist,
but a guest token never carries the `admin` scope on either listener.

On the PolarStar manager, guest password sessions and guest-owned tokens can
manage tokens owned by themselves from the **Access Tokens** page: list,
create and revoke only their own account's tokens, never target another account
with `?user=` or a `user` body field (403); a guest token may only create tokens
whose scopes are a subset of its own (otherwise 403), while `admin`/`cluster:rw`
still return 422. The node listener and the legacy `/api/user/{name}/token`
routes remain administrator-only, and admin-owned tokens without the `admin`
scope still cannot manage tokens.

Group names are accepted wherever a scope is: `starctl token create ci
--scope instance-write --scope catalog-read ...` or the checkboxes in the Dashboard create
dialog. The legacy identifiers `ci-read`, `ci-write`, `admin-read` and
`admin-write` are still accepted as aliases. Fine scopes can still be mixed in,
and a token created with only fine scopes reports every group whose complete
scope set it holds.

A guest signed in with a token gets a permission-gated **Automation Center**:
the rail entry appears as soon as the token carries any scope, the Deploy Keys
tab needs `secret:r` or `secret:rw`, and create/write actions appear only for
the matching scope (for example `instance-write` can create guests and environments
but cannot register images or deploy keys). Token identities on the catalog and
secret endpoints are authorized by their scopes even when the token is owned by
a guest account; non-token password sessions still require the administrator
role. Password guest sessions keep the previous behaviour and do not see the
Automation Center.

| Scope | Grants |
| --- | --- |
| `admin` | Every automation resource, plus token creation, listing and revocation |
| `instance:rw` | Create, change and delete guests and environments, port mappings and task records |
| `instance:r` | Read-only guest token for CI jobs that must not write |
| `image:rw`, `template:rw` | Register and delete images, create and delete templates |
| `image:r`, `template:r` | Read images and templates |
| `secret:r`, `secret:rw` | List deploy keys and download public keys / create and delete them |

Scopes compose, so a CI token can combine presets with repeated flags:

```bash
starctl token create ci --scope instance-write --scope catalog-read --expires 720h
# expands to: instance:rw template:r image:r secret:r
```

`starctl token whoami` (or `GET /api/v1/token/self`) reports the name, owner,
scopes and expiry of the current token and is the quickest way to diagnose a
`403`. Guest, image and template reads are open to any authenticated identity
(guests stay owner-scoped), while deploy-key reads need `secret:r` or
`secret:rw`; the `:r` scopes let a token be issued that cannot write.

### End-to-end example

```bash
# once per host: sign the CI token as an administrator
starctl token create ci --scope instance-write --scope catalog-write --expires 720h
export LIGHTSTAR_TOKEN=...        # or pass --token on every call

# once per image: register the file and build a template
starctl image register ubuntu-24.04 --datastore datastore@01 \
  --file ubuntu-24.04-server-cloudimg-amd64.img --os-family ubuntu --user ubuntu
starctl template create ubuntu --image ubuntu-24.04 --network virbr0 \
  --cpu 2 --mem 2048 --min-disk 10GiB --protected

# when needed: export a prepared, shut-off guest disk as a new image (backing chain flattened)
starctl image export golden-dev --guest my-dev --os-family ubuntu --user ubuntu

# once per repository: a server-side deploy key (the private half stays on the server)
starctl secret create gh-deploy
# add the printed public key to the repository Deploy Keys

# per job: an environment with the user's SSH key, waiting until SSH answers
starctl environment create app-dev --template ubuntu \
  --project-url git@github.com:acme/app.git --ref main \
  --secret gh-deploy --ssh-key ~/.ssh/id_ed25519.pub --wait

# follow the clone and post-create transcript
starctl environment log app-dev --follow
```

For a plain guest without a repository,
`starctl guest create ci-123-1 --template ubuntu --clone linked --start --wait`
does the same wait: it polls `/api/v1/instance/{id}/status` until the guest is
running, has an IP address and its SSH port answers.

`starctl guest ssh <guest>` prints the ssh command, a `~/.ssh/config` snippet
and a WebSSH URL, and `starctl guest portmap add <guest> --guest-port 22`
forwards a guest port through a user-space proxy. `--bind` selects the
listening address (defaults to `0.0.0.0`, all interfaces; use `127.0.0.1` for
loopback-only), while the server's `--public:host` or `LIGHTSTAR_PUBLIC_HOST`
only changes the advertised connect address. Images without cloud-init can
record a manual SSH address with `starctl guest address set`.

### First boot, logs, and cleanup

On first boot cloud-init injects the user's public keys and the deploy key,
installs the deploy key under the login user's `~/.ssh/lightstar_deploy_key`
(or `lightstar_auto_deploy_key` for a separate automation repository), clones
the repository into the guest, runs `--post-create` when given, and the guest
becomes reachable over SSH. The installed key is kept for later `git pull` and
automation use; only the temporary staging copy is removed. Because that work
continues after the environment task finishes, `starctl environment log
app-dev --follow` (or **View details → View bootstrap log** in the Dashboard)
streams the transcript with its stage (`clone`, `post-create`, `done`) and exit
code; it reads the host-side serial console log (`<guest dir>/console.log`) and
exits non-zero when the bootstrap fails. WebSSH runs the encrypted SSH session
in the browser (password or private-key login); the server only tunnels bytes
and restricts the tunnel to guest addresses the signed-in user can access.

Long-running work is tracked in the **Task Center**: batch creation and
`?async=true` requests answer `202` with a `taskId`, and `starctl task show`
polls it. Task records survive a restart, while the `Idempotency-Key` cache
(24 hours) and the event stream are process-local.
`DELETE /api/v1/task/{id}?withInstances=true` also removes the guests a
finished task created. Environment cleanup still requires an explicit
`DELETE /api/v1/environment/{name}` or guest deletion; TTL reaping, label-based
bulk cleanup and the janitor are not implemented yet and are tracked in
[capability gaps (中文)](docs/capability-gaps.md).

### Server prerequisites

`git`, `ssh-keygen` (openssh-client) and `genisoimage` (or
`mkisofs`/`xorriso`) for cloud-init seeds; the container image includes them.
Guest images need cloud-init and sshd (the bootstrap installs `git` through
cloud-init when the package manager is available).

The full command walkthrough, scope matrix, error-code table and
troubleshooting order are in the [automation guide (中文)](docs/automation.md);
the command reference is the [starctl CLI guide (中文)](docs/cli.md), the SDK
is documented in [python/README.md](python/README.md), and the end-to-end suite
is `tests/automation.sh` / `make test-automation`. Implementation status and the
phased roadmap are in the [product roadmap v0.13 (中文)](docs/product-roadmap.md);
the next capabilities and their priorities are in
[capability gaps (中文)](docs/capability-gaps.md).

## Test

Build and test with Go 1.26 or newer. Run Go tests with `go test ./...`. The end-to-end scenario uses a running test
server and creates temporary guests, networks, and storage resources:

```bash
LIGHTSTAR_URL=https://127.0.0.1:10010 \
LIGHTSTAR_PASSWORD=<password> make test-e2e
```

See [scenario setup and coverage](tests/README.md)
([中文](tests/README.zh-CN.md)). The scenario scripts are
under `tests/scenarios/`, with `tests/scenario.sh` as the entry point.

`make test-automation` runs the `/api/v1` automation suite
(`tests/automation.sh`, modules under `tests/scenarios/automation/`) against the
same kind of running server, and `make test-python` runs the Python SDK tests.
Both are described in [tests/README.md](tests/README.md) and
[python/README.md](python/README.md).

## Repository structure

```text
lightstar/
├── cmd/
│   ├── lightstar/       # Server entry point
│   ├── polarstar/       # PolarStar cluster manager entry point
│   └── starctl/        # HTTP command line client
├── pkg/                 # Backend modules and shared data models
│   └── http/
│       ├── api/         # Resource and automation APIs
│       └── static/      # Dashboard, console, and WebSSH assets
├── docs/                # Architecture, Dashboard, CLI, automation, roadmap, and capability gaps
├── docker/              # Images, Compose, and container entry points
├── dist/                # Native installation resources and systemd unit
├── deploy/k8s/          # Kubernetes deployment examples
├── tests/               # End-to-end scenarios, automation suite, and test guides
├── python/              # Python SDK for the automation API
├── misc/                # Examples, playbooks, and screenshots
├── vendor/              # Vendored Go dependencies
├── Makefile             # Build, packaging, and test commands
└── go.mod               # Go module and dependencies
```

The [architecture guide](docs/architecture.md#2-源码目录与模块职责) describes the
individual packages. Go unit tests live alongside their packages; end-to-end
scenarios live under `tests/scenarios/`, with the automation suite in
`tests/scenarios/automation/`.

LightStar is licensed under [GPL-3.0](LICENSE).
