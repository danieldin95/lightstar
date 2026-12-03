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

The rest of this file describes shape A. Shape B is only a sketch at the end.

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
docker build -f docker/Dockerfile -t lightstar:1.0.0 .
```

The build stage uses the vendored dependencies (`-mod=vendor`) with
`CGO_ENABLED=0`. The runtime image includes the server, the `startctl` CLI,
`virsh`, `qemu-img`, and the static assets. Run `docker exec lightstar startctl --help`
to see the available commands.

LightStar records directory datastores in `datastores.json` under its
configuration directory. On first startup it imports standard numbered libvirt
directory pools in place, preserving their UUIDs and disk paths. Existing
libvirt pool definitions are retained for rollback. NFS and other non-directory
pools still use libvirt.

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
  lightstar:1.0.0
```

or the compose file, which reads the same layout from `LIGHTSTAR_ROOT`
(`/opt/lightstar` by default) and starts libvirtd next to the client:

```bash
# host libvirtd already running: client only
LIGHTSTAR_SOCKET=/var/run/libvirt \
  docker compose -f docker/docker-compose.yml up -d lightstar
```

The entrypoint seeds `/etc/lightstar/{auth,zone,permission}.json` from the
packaged examples on first start and then `exec`s the daemon, so `docker stop`
delivers SIGTERM directly to LightStar (it flushes session and history on the
way out).

### Configuration

| env | default | meaning |
| --- | --- | --- |
| `LIGHTSTAR_LISTEN` | `0.0.0.0:10010` | HTTP/HTTPS listen address |
| `LIGHTSTAR_HYPER` | `qemu:///system` | libvirt URI passed to virsh |
| `LIGHTSTAR_CONF` | `/etc/lightstar` | configuration directory |
| `LIGHTSTAR_STATIC` | `/var/lightstar/static` | SPA assets baked into the image |
| `LIGHTSTAR_CRT` | `/var/lightstar/cert` | TLS directory (`crt` + `key`) |
| `LIGHTSTAR_LOG_LEVEL` | `2` | log verbosity |

`auth.json` stores **plain text** passwords (the login handler compares with
`==`), so treat the config volume as a secret: keep it `0600`, do not bake it
into an image, and change the shipped `admin` password on first login.

### What the entrypoints do at runtime

`docker/entrypoint.sh` (client):

- seeds `auth.json`, `zone.json` and `permission.json` from the packaged
  examples when the configuration volume is empty,
- enables TLS only when both `<crt-dir>/crt` and `<crt-dir>/key` exist,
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
- **multi zone**: `zone.json` points at other LightStar instances; nothing
  changes inside the container, but the URLs must be reachable from it (host
  networking makes this the same as running on the host).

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
