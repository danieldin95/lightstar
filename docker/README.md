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
| `/var/run/libvirt/libvirt-sock` mounted | `qemu:///system` connects through this socket |
| host network namespace | the UI proxies the console over `/ext/ws/graphics` to the qemu VNC/SPICE port, which listens on loopback |
| datastore paths mounted at the **same** path | domain XML stores host paths; ISO upload writes into the pool directory |
| `/etc/lightstar` writable | `history.json` and `session.json` are rewritten periodically |
| `/var/lightstar/cert` with `crt` + `key` | optional, switches the listener to HTTPS |
| root inside the container | the socket is `root:libvirt 0660`; otherwise map the libvirt GID |

Everything else — creating VMs, defining networks, refreshing pools — is done
by the **host** libvirtd, so the container needs no `NET_ADMIN`, no `/dev/kvm`
and no privileged mode.

### Build

```bash
docker build -f docker/Dockerfile -t lightstar:0.9.4 .
```

The build stage uses the vendored dependencies (`-mod=vendor`) with
`CGO_ENABLED=0`, so the runtime image only carries the binary, `virsh`, and the
static assets.

### Run

```bash
docker run -d --name lightstar \
  --network host \
  -v /var/run/libvirt/libvirt-sock:/var/run/libvirt/libvirt-sock \
  -v /var/lib/libvirt/images:/var/lib/libvirt/images \
  -v lightstar-conf:/etc/lightstar \
  -e LIGHTSTAR_LISTEN=0.0.0.0:10010 \
  lightstar:0.9.4
```

or `docker compose -f docker/docker-compose.yml up -d --build`.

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
  `virsh pool-dumpxml`.
- **multi zone**: `zone.json` points at other LightStar instances; nothing
  changes inside the container, but the URLs must be reachable from it (host
  networking makes this the same as running on the host).

## Shape B: all-in-one (for tests only)

Running the whole stack in one container means:

- libvirtd, qemu, dnsmasq and the network bridges inside the container,
- `--privileged` plus `/dev/kvm`, `/sys/fs/cgroup` and `/sys/fs/fuse`
  (or the newer cgroup namespace),
- `network_mode: host` so the guests are reachable,
- a storage directory that is either an image volume or a host bind mount.

It is a lot of surface for little gain: the container becomes a full
virtualisation host, images grow by hundreds of megabytes, and nested
virtualisation is required when the host is itself a VM. Use it only to try
the UI, never for production.
