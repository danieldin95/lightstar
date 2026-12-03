# LightStar

LightStar is a lightweight virtualization management platform for libvirt hosts.
It manages virtual machines, virtual networks, storage, and Linux bridges through
a web Dashboard, REST API, and the `startctl` command line client.

Version **1.0.0** manages local datastores and guest images as files and
directories. Libvirt continues to manage virtual machines, snapshots, and
virtual networks. Existing numbered directory pools are imported in place,
retaining their UUIDs and disk paths. See the
[container and migration guide](docker/README.md).

## Screenshots

Dashboard

![LightStar Dashboard](misc/images/dashboard.png)

Guest Instances

![Guest Instances](misc/images/guest-instances.png)

Guest Details

![Guest Details](misc/images/guest-details.png)

Linux Bridge

![Linux Bridge](misc/images/linux-bridge.png)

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
`make bin` and follow the [binary installation guide](dist/README.md).

## Dashboard and CLI

The Dashboard supports guest lifecycle and devices, snapshots, virtual
networks, storage, history, and Linux Bridge management. Linux bridges can be
created, deleted, and assigned member interfaces. Bridge changes take effect
immediately. Configure persistent bridge settings through the host's network
configuration.

`startctl` uses the same API as the Dashboard. Build it locally with
`make startctl`, or run it inside the LightStar container:

```bash
docker exec lightstar startctl version
docker exec lightstar startctl guest list
docker exec lightstar startctl datastore list
docker exec lightstar startctl bridge list
docker exec lightstar startctl bridge create br-test
docker exec lightstar startctl bridge add-member br-test eth-test
```

Run `startctl --help` for guest, network, datastore, bridge, console, and
history commands. For a local URL, the CLI reads the selected user's password
from the LightStar auth file. Set `LIGHTSTAR_PASSWORD`, pass `--password`, or
select a file with `--auth-file` when connecting remotely.

## Test

Run Go tests with `go test ./...`. The end-to-end scenario uses a running test
server and creates temporary guests, networks, and storage resources:

```bash
LIGHTSTAR_URL=https://127.0.0.1:10010 \
LIGHTSTAR_PASSWORD=<password> make test-e2e
```

See [scenario setup and coverage](tests/README.md). The scenario scripts are
under `tests/scenarios/`, with `tests/scenario.sh` as the entry point.

LightStar is licensed under [GPL-3.0](LICENSE).
