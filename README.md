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

Guest instances

![Guest instances](misc/images/guest-instances.png)

Virtual networks

![Virtual networks](misc/images/networks.png)

Linux bridges

![Linux bridges](misc/images/linux-bridge.png)

Local datastores

![Local datastores](misc/images/datastores.png)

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

The Dashboard supports guest lifecycle and devices, snapshots, virtual
networks, storage, operation history, and Linux Bridge management. Operation
history lives in the left navigation rail, with search, paging, CSV export, and
click-through details. The rail shows counts for guests, datastores, networks,
and Linux bridges. Instance, datastore, and network lists have filters;
bulk selection only includes the rows currently visible.

Virtual networks support NAT, isolated, and Linux bridge modes. Open vSwitch
virtual networks are not supported. A Linux bridge network is backed by a
host-only Linux bridge selected from the bridges that are not already bound to
a network.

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

Linux bridges use a list and detail view: create or delete a bridge, attach and
detach host interfaces, click a member to inspect its type, state, MAC, MTU,
parent/VLAN/VXLAN fields and addresses, filter the forwarding database (port
number, interface, MAC, local flag, and ageing timer), and see which virtual
network owns a bridge. Adding a
member takes an optional VLAN: 0 attaches the whole interface, while 1-4094
creates <interface>.<vlan> and attaches that. A down parent is brought up
automatically for a VLAN subinterface. VXLAN interfaces can be created from the
bridge detail and attached directly, and STP can be enabled or disabled per
bridge. The member list shows each interface with its type, STP state, MAC,
link and admin state; when STP is enabled the state is forwarding, listening,
learning, or blocking. Both interfaces and subinterfaces must be free of
addresses. A bridge cannot be deleted
while it still has member interfaces or is used by a virtual network. Bridge
changes take effect immediately; configure settings that must survive a reboot
through the host's network configuration.

`startctl` uses the same API as the Dashboard. Build it locally with
`make startctl`, or run it inside the LightStar container:

```bash
docker exec lightstar startctl version
docker exec lightstar startctl guest list
docker exec lightstar startctl datastore list
docker exec lightstar startctl bridge list
docker exec lightstar startctl bridge create br-test
docker exec lightstar startctl bridge add-member br-test eth-test
# VLAN 0 would attach eth-test itself; 100 creates eth-test.100.
docker exec lightstar startctl bridge add-vlan br-test eth-test 100
docker exec lightstar startctl bridge add-vxlan br-test vxlan100 100 192.0.2.1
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
