[English](README.md) | [简体中文](README.zh-CN.md)

# LightStar

LightStar is a lightweight virtualization management platform for libvirt hosts.
It manages virtual machines, virtual networks, storage, and Linux bridges through
a web Dashboard, REST API, and the `startctl` command line client.

Beyond VM management it ships an automation surface built for CI: guest
templates and images, scoped API tokens, background tasks, SSH access with
browser WebSSH and user-space port mappings, and project environments that
create a guest from an image, inject an SSH deploy key and clone a git
repository on first boot.

All project documentation and their Chinese versions are listed in the
[documentation index](docs/README.md) (简体中文).
For module responsibilities, request flows, persistence, and deployment topology,
see the [architecture guide (中文)](docs/architecture.md).

Version **1.0.0** manages local datastores and guest images as files and
directories. Libvirt continues to manage virtual machines, snapshots, and
virtual networks. Existing numbered directory pools are imported in place,
retaining their UUIDs and disk paths. See the
[container and migration guide](docker/README.md) ([中文](docker/README.zh-CN.md)).

<!-- TOC -->
## Contents

- [Screenshots](#screenshots)
- [Run with Docker Compose](#run-with-docker-compose)
  - [Upgrade](#upgrade)
- [Dashboard and CLI](#dashboard-and-cli)
- [Automation and project environments](#automation-and-project-environments)
- [Test](#test)
- [Repository structure](#repository-structure)
<!-- /TOC -->

## Screenshots

Screenshots of guest instances, virtual networks, Linux bridges, and local
datastores are shown in the [Dashboard guide](docs/dashboard.md)
([中文](docs/dashboard.zh-CN.md)).

## Run with Docker Compose

On a host with libvirt and Docker Compose, build and run the LightStar client:

```bash
git clone https://github.com/danieldin95/lightstar.git
cd lightstar
git checkout v1.0.0
docker build -f docker/Dockerfile -t lightstar:1.0.0 .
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

### Upgrade

Rebuild or pull the client image, then recreate only the client container; the
configuration, certificate, and datastore volumes are reused:

```bash
docker build -f docker/Dockerfile -t lightstar:1.0.0 .
docker compose -f docker/docker-compose.yml up -d --no-build lightstar
```

When using the published image, run `docker compose pull lightstar` before the
`up` command instead of building.

## Dashboard and CLI

The web Dashboard manages guest lifecycle and devices, snapshots, storage,
virtual networks, Linux bridges, an audit log, user accounts, and remote node
zones, with administrator and guest roles and per-guest instance assignments. See the
[Dashboard guide](docs/dashboard.md) for features, roles, permissions, and
screenshots.

`startctl` provides the same management functions from a shell and is included
in the container image. See the [startctl CLI guide (中文)](docs/cli.md) for
authentication, commands, scripting, and troubleshooting.

The Dashboard also has an **Automation Center** with **Guest Templates**, an
**Image Library**, **Access Tokens** and a **Task Center**, plus an SSH panel on
every guest.

## Automation and project environments

LightStar exposes a versioned automation API (`/api/v1`) next to the Dashboard
API. It is designed for CI pipelines and developer workstations:

- **API tokens** — `startctl token create ci --scope instance:rw --expires 24h`,
  then use `--token` or `LIGHTSTAR_TOKEN`.
- **Images and templates** — register an existing qcow2/raw file and create
  templates with default CPU, memory and initial user.
- **SSH access** — `startctl guest ssh <guest>` prints the ssh command, a
  `~/.ssh/config` snippet and a WebSSH URL; `startctl guest portmap add`
  forwards a guest TCP port through a user-space proxy (all interfaces by
  default). Pick the local bind address with `--bind` or the Dashboard
  selector (`127.0.0.1` for loopback-only, or a host address); `--public:host`
  or `LIGHTSTAR_PUBLIC_HOST` only changes the returned connect address. Images
  without cloud-init can record a manual SSH address with `startctl guest
  address set`.
- **Project environments** — generate a deploy key, add its public half to the
  git repository, then create an environment from a guest template. The Dashboard
  manages both under **Automation Center → Project Environments / Deploy Keys**.

```bash
# 1) server-side deploy key (the private part never leaves the server)
startctl secret create gh-deploy
# add the printed public key to the repository Deploy Keys

# 2) register an image and a template (once per image)
startctl image register ubuntu-24.04 --datastore datastore@01 --file ubuntu.qcow2 --user ubuntu
startctl template create ubuntu --image ubuntu-24.04 --protected

# 3) CI: scoped token + environment with the user's SSH key, wait for SSH
startctl token create ci --scope instance:rw --expires 24h
export LIGHTSTAR_TOKEN=...
startctl environment create app-dev --template ubuntu \
  --project-url git@github.com:acme/app.git --ref main \
  --secret gh-deploy --ssh-key ~/.ssh/id_ed25519.pub --wait
```

On first boot cloud-init injects the user's public keys and the deploy key,
clones the repository into the guest (optionally running `--post-create`),
removes the deploy key, and the guest becomes reachable over SSH. Because that
work continues after the environment task finishes, `startctl environment log
app-dev --follow` (or **View details → View bootstrap log** in the Dashboard)
streams the clone and post-create output with its stage and exit code; it reads
the host-side serial console log (`<guest dir>/console.log`) and exits
non-zero when the bootstrap fails. WebSSH runs
the encrypted SSH session in the browser (password or private-key login); the
server only tunnels bytes and restricts the tunnel to guest addresses the
signed-in user can access.

Server prerequisites: `git`, `ssh-keygen` (openssh-client) and `genisoimage`
(or `mkisofs`/`xorriso`) for cloud-init seeds; the container image includes
them. Guest images need cloud-init and sshd (the bootstrap installs `git`
through cloud-init when the package manager is available).

The design, API surface and phased roadmap are in the
[product roadmap](docs/product-roadmap.md). Command reference:
[startctl CLI guide (中文)](docs/cli.md).

## Test

Build and test with Go 1.23 or newer. Run Go tests with `go test ./...`. The end-to-end scenario uses a running test
server and creates temporary guests, networks, and storage resources:

```bash
LIGHTSTAR_URL=https://127.0.0.1:10010 \
LIGHTSTAR_PASSWORD=<password> make test-e2e
```

See [scenario setup and coverage](tests/README.md)
([中文](tests/README.zh-CN.md)). The scenario scripts are
under `tests/scenarios/`, with `tests/scenario.sh` as the entry point.

## Repository structure

```text
lightstar/
├── cmd/
│   ├── lightstar/       # Server entry point
│   └── startctl/        # HTTP command line client
├── pkg/                 # Backend modules and shared data models
│   └── http/
│       ├── api/         # Resource and automation APIs
│       ├── client/      # Go HTTP client
│       └── static/      # Dashboard, console, and WebSSH assets
├── docs/                # Architecture, Dashboard, CLI, and roadmap
├── docker/              # Images, Compose, and container entry points
├── dist/                # Native installation resources and systemd unit
├── deploy/k8s/          # Kubernetes deployment examples
├── tests/               # End-to-end scenarios and test guides
├── misc/                # Examples, playbooks, and screenshots
├── vendor/              # Vendored Go dependencies
├── Makefile             # Build, packaging, and test commands
└── go.mod               # Go module and dependencies
```

The [architecture guide](docs/architecture.md#2-源码目录与模块职责) describes the
individual packages. Go unit tests live alongside their packages; end-to-end
scenarios live under `tests/scenarios/`.

LightStar is licensed under [GPL-3.0](LICENSE).
