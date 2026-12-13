[English](README.md) | [简体中文](README.zh-CN.md)

# Containerising LightStar

LightStar is a single static Go binary that renders the SPA, exposes the REST
API and drives libvirt. It does **not** link against libvirt: every operation
runs `virsh --connect <uri> ...` (see `pkg/virsh`). That decides how it can be
containerised.

There are two shapes, and they are very different in cost:

| shape | what runs in the container | use it for |
| --- | --- | --- |
| **A. client** (recommended) | lightstar + virsh | production, next to an existing libvirtd |
| **B. all-in-one** | lightstar + libvirtd + qemu | demos, CI, throwaway hosts |

The image also contains `polarstar`, the cluster manager for several nodes. It is
not a third shape: the same image starts in the manager role
(`LIGHTSTAR_ROLE=polarstar`), has no libvirt dependency, and is described in
[PolarStar: the cluster manager container](#polarstar-the-cluster-manager-container)
below.

The rest of this file describes shape A, then the PolarStar manager role;
shape B is only a sketch at the end.

## Shape A: client container

```
┌──────────────── container ────────────────┐
│ lightstar ── virsh ──┐                     │
└──────────────────────┼─────────────────────┘
                       │ /var/run/libvirt/libvirt-sock
┌──────────────────────┼──────── host ───────┐
│ libvirtd ────────────┘                     │
│   ├── qemu:///system  VMs                  │
│   ├── networks, storage pools              │
│   └── VNC/SPICE on 127.0.0.1:59xx          │
└────────────────────────────────────────────┘
```

### What the container needs, and why

| requirement | reason |
| --- | --- |
| `libvirt-clients` (virsh) in the image | every API call shells out to it |
| `iproute2` and `NET_ADMIN` | administrators can manage Linux bridges in the host network namespace |
| `/var/run/libvirt/libvirt-sock` mounted | `qemu:///system` connects through this socket |
| host network namespace | the UI proxies the console over `/ext/ws/graphics` to the qemu VNC/SPICE port, which listens on loopback |
| datastore paths mounted at the **same** path | domain XML stores host paths; ISO upload writes into the pool directory |
| `/lightstar` mounted | datastore `01` is at `/lightstar/datastore/01`. Guest disk paths must be identical in LightStar and libvirt |
| `/etc/lightstar` writable | `history.json` and `session.json` are rewritten periodically |
| `/var/lightstar/cert` with `crt` + `key` | optional, switches the listener to HTTPS |
| root inside the container | the socket is `root:libvirt 0660`; otherwise map the libvirt GID |

The container can manage Linux bridges with `--network host --cap-add NET_ADMIN`.
Libvirt still handles VM and virtual network operations through its control socket.
Linux bridge changes apply to the running kernel. Use the node's network
configuration for settings that must survive a reboot.

### Build

```bash
docker build -f docker/Dockerfile -t lightstar:2.0.2 .
```

The build stage uses the vendored dependencies (`-mod=vendor`) with
`CGO_ENABLED=0`. The runtime image includes the server, the `startctl` CLI,
`virsh`, `qemu-img`, and the static assets. Run `docker exec lightstar startctl --help`
to see the available commands. The [startctl CLI guide (中文)](../docs/cli.md)
covers credentials, container execution, resource management, and troubleshooting.

LightStar records directory datastores in `datastores.json` under its
configuration directory. On first startup it imports standard numbered libvirt
directory pools in place, preserving their UUIDs and disk paths. Existing
libvirt pool definitions are retained for rollback. NFS and other supported
non-directory pools still use libvirt. LightStar excludes iSCSI pools from
datastore management and leaves their definitions and data on the host.

Removing a directory datastore unregisters it and preserves its files. Cleaning
it requires an empty directory. Remove volumes individually so LightStar can
check guest and backing-image references before deletion.

### Run

```bash
# Everything the deployment owns is kept under one root, /opt/lightstar:
#   conf/ cert/ data/   (data is the libvirt datastore, mounted at /lightstar)
mkdir -p /opt/lightstar/{conf,cert,data}

docker run -d --name lightstar \
  --network host \
  --cap-add NET_ADMIN \
  -v /var/run/libvirt/libvirt-sock:/var/run/libvirt/libvirt-sock \
  -v /opt/lightstar/conf:/etc/lightstar \
  -v /opt/lightstar/cert:/var/lightstar/cert \
  -v /opt/lightstar/data:/lightstar \
  -v /var/lib/libvirt/images:/var/lib/libvirt/images \
  -v /sys/devices:/sys/devices:rw \
  lightstar:2.0.2
```

or the compose file, which reads the same layout from `LIGHTSTAR_ROOT`
(`/opt/lightstar` by default) and starts libvirtd next to the client:

```bash
# host libvirtd already running: client only
LIGHTSTAR_SOCKET=/var/run/libvirt \
  docker compose -f docker/docker-compose.yml up -d lightstar
```

The entrypoint seeds `/etc/lightstar/{auth,permission}.json` from the
packaged examples on first start and then `exec`s the daemon, so `docker stop`
delivers SIGTERM directly to LightStar (it flushes session and history on the
way out).

### Migrating a host that runs the binary package

A host installed from `dist/` keeps its state in `/etc/lightstar`,
`/var/lightstar/cert`, `/var/lightstar/static` and the datastore under
`/lightstar` (pool `01`). Config and certificates move to new volumes; the SPA
is baked into the image, and the datastore stays where it is because the domain
XML, `qemu-img` backings and guest disks all use absolute paths.

```bash
# 1. Stage config and certificates; keep the old tree for rollback.
mkdir -p /opt/lightstar/{conf,cert}
cp -a /etc/lightstar/. /opt/lightstar/conf/
cp -a /var/lightstar/cert/. /opt/lightstar/cert/
tar czf /opt/lightstar/pre-docker.tgz -C / etc/lightstar lightstar/datastore/libvirt

# 2. Run the client against the host libvirtd, with /lightstar as it is.
docker run -d --name lightstar --restart unless-stopped \
  --network host --cap-add NET_ADMIN \
  -v /var/run/libvirt:/var/run/libvirt \
  -v /opt/lightstar/conf:/etc/lightstar \
  -v /opt/lightstar/cert:/var/lightstar/cert \
  -v /lightstar:/lightstar \
  -v /sys/devices:/sys/devices:rw \
  ghcr.io/danieldin95/lightstar:2.0.2

# 3. Take over :10010 from the systemd unit.
systemctl stop lightstar && systemctl disable lightstar
cp -a /etc/lightstar/{auth,permission,history,session}.json /opt/lightstar/conf/
curl -sk -o /dev/null -w '%{http_code}\n' https://127.0.0.1:10010/ui/login

# Rollback is the mirror image.
docker rm -f lightstar
systemctl enable --now lightstar
```

On the first start the daemon imports the legacy `virsh autostart` flags into
`autostart.json`, clears them in libvirt, and from then on starts datastores,
networks and guests in that order. Per-guest helper pools (names beginning with
a dot) are not user datastores and are left out of the registry.

The image ships libvirt 9.0's `virsh`; a host may still run libvirt 5.3 on
CentOS 7. LightStar only issues long-standing subcommands, and that pairing was
verified in production, but keep client and daemon within a few major releases.
Because sessions live in the container's own `session.json`, users sign in once
more after the switch.

### Configuration

| env | default | meaning |
| --- | --- | --- |
| `LIGHTSTAR_LISTEN` | `0.0.0.0:10010` | HTTP/HTTPS listen address |
| `LIGHTSTAR_HYPER` | `qemu:///system` | libvirt URI passed to virsh |
| `LIGHTSTAR_CONF` | `/etc/lightstar` | configuration directory |
| `LIGHTSTAR_STATIC` | `/var/lightstar/static` | SPA assets baked into the image |
| `LIGHTSTAR_CRT` | `/var/lightstar/cert` | TLS directory (`crt` + `key`) |
| `LIGHTSTAR_BUNDLE_DIR` | `<conf>/bundles` | diagnostic evidence bundles (put it on a persistent volume) |
| `LIGHTSTAR_LOG_LEVEL` | `2` | log verbosity |
| `LIGHTSTAR_ROLE` | `node` | `node` or `polarstar`; the entrypoint starts that binary |
| `LIGHTSTAR_CLUSTER_LISTEN` | `0.0.0.0:10011` | node's in-process manager listener; empty, `off` or `none` disables it |
| `LIGHTSTAR_CLUSTER_PROBE` | `30s` | interval between manager probes |
| `LIGHTSTAR_CLUSTER_CA` | empty | CA file the manager uses to verify node certificates; system roots when empty |
| `LIGHTSTAR_CLUSTER_INSECURE` | `0` | `1` skips node certificate verification (lab only) |

On startup, plaintext `password` fields in `auth.json` are replaced atomically
with bcrypt `passwordHash` fields and a credential revision. Existing sessions
that contain passwords are removed; sign in again with the original password.
The files use mode `0600`. Passwords must be at most 72 bytes. Migration or
credential-file failures stop startup. Hashed server credentials cannot be used
as CLI passwords: pass `LIGHTSTAR_PASSWORD` or `--password` explicitly. Password
changes invalidate all previous sessions, and visiting the login page revokes
the current session on the server. Keep the config volume private and change the
shipped administrator password on first login. Older binaries cannot read the
new password format.

If the administrator password is lost, reset it offline without the old
password; this writes a new bcrypt hash and credential version into the config
volume and prints the generated password once:

```bash
docker exec lightstar /usr/bin/startctl passwd-reset \
  --conf /etc/lightstar --user admin --generate
```

The running container hot-reloads the file within about two seconds, so no
restart is needed. A missing or half-written file keeps the previous
credentials serving requests, so an incomplete edit cannot lock anyone out.

Add `--hash` to print the hash and credential version without writing the file
(for example when maintaining `auth.json` by hand).

The token cookie is HttpOnly and SameSite=Lax; direct HTTPS also sets Secure.
When TLS terminates at a reverse proxy, configure it to enforce Secure cookies.
LightStar does not trust client-supplied forwarded headers to detect HTTPS.

### What the entrypoints do at runtime

`docker/entrypoint.sh` (both roles of the same image):

- validates `LIGHTSTAR_ROLE` (`node` or `polarstar`, default `node`) and
  refuses anything else,
- seeds `auth.json` and `permission.json` from the packaged examples when the
  configuration volume is empty; a missing example is a warning, not a crash,
- creates the configuration directory (mode `0700` when new) and, for the node
  only, the certificate directory,
- always passes `-crt:dir` explicitly: TLS is on only when
  `<crt-dir>/{crt,key}` both exist, otherwise the empty value keeps the
  listener on HTTP. Both daemons switch to HTTPS whenever the directory
  exists, so the empty value is what lets the manager start without
  certificates,
- appends arguments given to the container (a compose `command:` or
  `docker run ... <args>`) to the daemon command line,
- `exec`s the daemon, so `docker stop` delivers SIGTERM and sessions/history
  are flushed.

`docker/libvirtd-entrypoint.sh` (host) does what systemd would otherwise do:

- maps the group that owns `/dev/kvm` onto `libvirt-qemu` — the device keeps
  the *host* group id, which never matches the image, and qemu otherwise dies
  with `Could not access KVM kernel module: Permission denied`,
- starts `virtlogd` and `virtlockd`, without which every domain start fails
  with `Failed to connect socket to /run/libvirt/virtlogd-sock`,
- starts the system bus when available (libvirt otherwise logs an error and
  drops firewalld integration),
- defines and starts the `default` NAT network.

### Autostart and host state

LightStar owns autostart; libvirtd does not. On every start the daemon:

1. waits for the libvirt socket,
2. on the first start after an upgrade, copies the legacy `virsh autostart`
   flags into `autostart.json` in the config volume,
3. clears libvirt's own autostart flags, so libvirtd cannot start datastores,
   networks or guests before host networking is ready,
4. restores `host.json`: SR-IOV VF counts, the PFs' link state, and the Linux
   bridges created through the bridge API (VLAN members, VXLANs, STP, links),
5. starts autostart datastores, then networks, then guests.

Both files live in the config volume next to `auth.json`. Only bridges created
through LightStar are recorded; bridges owned by NetworkManager or libvirt stay
under their owner's control. Writing `sriov_numvfs` requires `/sys/devices` to
be mounted read-write (the compose file does this); without it LightStar can
retry restoration and block dependent resource startup until the configured
VF counts can be restored.

The sequence runs on the first start of each host boot, not on every container
restart: `autostart.json` records the host boot id. A container restart still
re-applies `host.json`, so a bridge deleted by hand is recreated, but a guest
that was stopped on purpose is not started again. If recovery fails, the boot
ID is not acknowledged and recovery retries every 10 seconds (libvirt connection
attempts can wait up to three minutes). Failures stop subsequent startup stages.
`autostart-progress.json` records successfully handled resources, so retries and
service restarts within the same boot do not restart them after an operator
stops them. The progress is discarded logically on the next host boot. Keep this
file with `autostart.json` when restoring the service configuration.

Guest autostart can be changed without starting the guest with
`PUT /api/instance/{id}/autostart?enable=true|false`; networks and datastores
have the same endpoint. Starting a guest still enables autostart and shutting
it down disables it.

### Verify

```bash
curl -sI http://127.0.0.1:10010/ui | head -1        # 301 to /ui/login
curl -s -o /dev/null -w '%{http_code}\n' http://127.0.0.1:10010/ui/login   # 200

# The shipped admin password is 2c814f8fd: change it right after the first
# login. The POST sets the session cookies used by everything below.
curl -c /tmp/c -s -o /dev/null -d 'name=admin&password=2c814f8fd' \
  http://127.0.0.1:10010/ui/login
curl -b /tmp/c -s http://127.0.0.1:10010/api/hyper

docker exec lightstar virsh --connect qemu:///system uri
docker exec lightstar virsh --connect qemu:///system list --all
docker logs lightstar | tail
```

If the UI loads but every panel reports `Authorization Required`, the session
expired — log out and in again. If the panels report virsh errors, the socket
mount or its permissions are wrong.

### Caveats

- **SELinux hosts**: the socket and datastore bind mounts need a relabel, e.g.
  `-v ...:z` or `security_opt: ["label:disable"]`.
- **AppArmor**: the Debian package profile for libvirt may deny the socket to
  a containerised client on Ubuntu; `aa-complain` or a local profile fixes it.
- **Socket group**: root in the container can always use the socket. For a
  non-root container, `--group-add "$(getent group libvirt | cut -d: -f3)"`.
- **virsh version skew**: the client inside the image talks to the host
  libvirtd; keep `libvirt-clients` at the same major version as the host.
- **storage**: an upload into a pool that is not bind mounted at its host path
  fails or writes to the wrong place. Mount every pool listed by
  `virsh pool-dumpxml`. The daemon adds one pool of its own, `01`, under
  `/lightstar/datastore/01`, and keeps the domain XML in
  `/lightstar/datastore/libvirt`; without a `/lightstar` mount the first start
  logs `mkdir /lightstar/datastore/libvirt: no such file or directory` and the
  pool never appears.
- **legacy zone config**: a legacy `zone.json` is no longer read by LightStar and
  can be deleted. Multi-node management is provided by the separate PolarStar
  cluster manager (port 10011); see
  [multi-node management](../docs/multi-node-management.md).

## PolarStar: the cluster manager container

The same image also contains `polarstar`, the cluster manager, selected with
`LIGHTSTAR_ROLE=polarstar`. It never touches libvirt, storage or the node data
stores: it serves the cluster dashboard, `/api/v1/nodes` and `/api/v1/cluster`
on its own port and probes the LightStar nodes in its registry. Nodes work
without a manager; the manager is an extra component.

> A node also serves the same manager surface on 10011 by default (the
> in-process form). With a dedicated manager, give every node
> `LIGHTSTAR_CLUSTER_LISTEN=off`.

`docker/docker-compose.polarstar.yml` is the ready-made deployment:

```bash
mkdir -p /opt/polarstar/conf          # registry and keys; keep it 0700
docker compose -f docker/docker-compose.polarstar.yml up -d
```

On a host that also runs a node, layer that file over the node stack so one
command brings up both (the service names stay distinct):

```bash
docker compose -f docker/docker-compose.yml \
               -f docker/docker-compose.polarstar.yml up -d lightstar polarstar
```

The layout mirrors the node's `/opt` tree:

| path | purpose |
| --- | --- |
| `${POLARSTAR_ROOT:-/opt/polarstar}/conf` → `/etc/polarstar` | admin users, `secret.key`, `session.json`, `cluster/{cluster.key,nodes.json}` |
| `${LIGHTSTAR_ROOT:-/opt/lightstar}/cert` → `/var/lightstar/cert` (read-only) | optional TLS pair, normally the node's |

`cluster/nodes.json` is the only file that cannot be rebuilt: it holds the
registry and the encrypted service tokens. Back up the config volume; recreating
the container without it means registering every node again.

| env | default | meaning |
| --- | --- | --- |
| `POLARSTAR_ROOT` | `/opt/polarstar` | host directory of the config volume |
| `POLARSTAR_LISTEN` | `0.0.0.0:10011` | manager listen address (`LIGHTSTAR_LISTEN`) |
| `POLARSTAR_PROBE` | `30s` | interval between node probes |
| `POLARSTAR_CLUSTER_CA` | empty | CA file for verifying node certificates; system roots when empty |
| `POLARSTAR_INSECURE` | `0` | `1` skips node certificate verification (lab only) |

The image `HEALTHCHECK` probes `LIGHTSTAR_LISTEN` through bash `/dev/tcp`, so it
follows the port above without a curl dependency. The manager needs no
`--cap-add`, no privileges and no libvirt socket.

First start and registration:

```bash
# On the first start the entrypoint seeds /etc/polarstar/auth.json from the
# packaged example, so the shipped admin password works: change it right after
# the first login. To share the node's login, copy its conf/auth.json in before
# the first start instead.

# 1. On the node: one service token with the federation scopes.
docker exec lightstar startctl token create polarstar-node \
  --scope node-service --expires 720h

# 2. On the manager: register the node once. The token is the one printed above;
#    nodeId is filled in by the first successful probe.
docker exec polarstar startctl --url https://127.0.0.1:10011 \
  --user admin --password '<admin-password>' \
  cluster node add --name node-a --url https://10.0.0.11:10010 --token lst_...
```

A node is identified by its own `nodeId` (generated once into
`<node-conf>/cluster/node-id`), so registering the same node through another URL
is rejected with `409 node_duplicate`. The daemon prints it in its startup log
as `Cluster.Load local node id <nodeId>`, so `docker logs lightstar | grep
'local node id'` shows the id to register. The manager's config volume also gets
a `cluster/node-id`; the manager never registers itself, so that file and its
startup log line can be ignored.

### Verify the manager

```bash
curl -sk -o /dev/null -w '%{http_code}\n' https://127.0.0.1:10011/api/health   # 200
curl -sk -o /dev/null -w '%{http_code}\n' https://127.0.0.1:10011/ui/login     # 200
docker logs polarstar | grep 'cluster probe'          # node-a ready/recovered
docker exec polarstar startctl --url https://127.0.0.1:10011 \
  --user admin --password '<admin-password>' cluster node list
```

`10011` never serves the node API (`/api/v1/node/*`) and `10010` never serves the
manager API, so the two dashboards stay independent. `TLS handshake error` in
the manager log is normally a client rejecting the server certificate: mount a
real pair in the cert volume, and keep the CA/insecure settings for the node
federation direction only.

## Shape B: libvirt in a container as well

Sometimes the host cannot run libvirt: an immutable OS, a demo laptop, a CI
runner, a Kubernetes node where everything must be a pod. Then libvirtd and
qemu move into containers too, and the topology becomes:

```
┌─ lightstar container ─┐        ┌─ libvirtd container ──────────────┐
│ lightstar ── virsh ───┼──sock──┤ libvirtd ── qemu ── VNC/SPICE :59xx│
│ (client only)         │        │ (privileged, host network)        │
└───────────────────────┘        └───────────────────────────────────┘
        └────────────── shared datastore volumes ────────────────────┘
```

One compose file covers both shapes. The default run starts the pair; a host
that already runs libvirtd only needs the client, pointed at the host socket.

| run | containers |
| --- | --- |
| `docker compose -f docker/docker-compose.yml up -d` | libvirtd + lightstar |
| `LIGHTSTAR_SOCKET=/var/run/libvirt docker compose -f docker/docker-compose.yml up -d lightstar` | lightstar only, against the host libvirtd |

An all-in-one image (both daemons in one container) is not shipped: it saves a
container and loses the only isolation left.

The split is preferred because LightStar keeps running unprivileged: only the
libvirtd container is root-equivalent.

### What a libvirt container needs

| requirement | reason |
| --- | --- |
| `privileged: true` (or `/dev/kvm` + `/dev/net/tun` + `SYS_ADMIN`/`NET_ADMIN`) | qemu opens `/dev/kvm`, NAT networks need a tun device |
| `cgroup: host` (`--cgroupns=host`) and `/sys/fs/cgroup` read-write | libvirt applies cpu/memory limits through cgroups |
| host network namespace | `virbr0` bridges and the guests' VNC ports must be reachable |
| shared `/var/run/libvirt` between the two containers | `qemu:///system` is a unix socket, and the URI hard-codes that path |
| identical datastore paths in **both** containers | domain XML and `vol-*` commands use absolute paths |
| `apparmor=unconfined` (and often `seccomp=unconfined`) | the host profile forbids what qemu does |

### What changes for LightStar

Nothing. It still runs `virsh --connect qemu:///system`; the socket simply
belongs to another container now. The client image stays small and unprivileged.

### Caveats of running libvirt in containers

- **Root equivalence.** Anyone who can reach the libvirtd container can run a
  guest that owns the host kernel. Treat it like an SSH server, never publish
  the socket over TCP without SASL and TLS.
- **The host `virsh` sees nothing.** Guests live in the container's libvirt
  instance; `virsh list` on the host stays empty and host tools (virt-manager,
  monitoring agents, `virsh` in cron) are blind to them.
- **Firewall.** With the host network namespace, libvirt writes iptables rules
  on the host for the `default` NAT network. Expect host rule changes.
- **Nested virtualisation.** `/dev/kvm` only exists if the host exposes it; on
  a cloud VM enable nested virt or guests run under emulation and crawl.
- **Storage drivers.** Keep images on a real volume (bind mount or block
  device), not on overlayfs: qcow2 on overlay costs a copy-up per write.
- **Device passthrough** (USB, PCI, GPU) needs those devices in the container
  and a working IOMMU group; it is doable but no longer a copy/paste recipe.
- **Upgrades** mean replacing the libvirtd container; guests survive only if
  the images volume is persisted. Guest definitions live in `/etc/libvirt`,
  so it has to be persisted too — but mounting an empty directory over it
  hides the packaged `qemu.conf`/`libvirtd.conf`, so copy `/etc/libvirt` out
  of a running container first, then mount it back.
- **All-in-one** (B2) is just the two images merged into one entrypoint; it
  saves a container and loses the only isolation left, so it is not shipped
  here.

Still, the client-only shape A is the better default: it keeps the
virtualisation host on the host, where the kernel, the devices and the
networking already are.
