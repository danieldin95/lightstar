[English](README.md) | [简体中文](README.zh-CN.md)

# LightStar

LightStar is a lightweight virtualization management platform for libvirt hosts.
It manages virtual machines, virtual networks, storage, and Linux bridges through
a web Dashboard, REST API, and the `startctl` command line client.

All project documentation and their Chinese versions are listed in the
[documentation index](docs/README.md) (简体中文).

Version **1.0.0** manages local datastores and guest images as files and
directories. Libvirt continues to manage virtual machines, snapshots, and
virtual networks. Existing numbered directory pools are imported in place,
retaining their UUIDs and disk paths. See the
[container and migration guide](docker/README.md) ([中文](docker/README.zh-CN.md)).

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

LightStar is licensed under [GPL-3.0](LICENSE).
