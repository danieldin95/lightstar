[English](README.md) | [简体中文](README.zh-CN.md)

# LightStar end-to-end scenario

The scenario checks HTTP authentication and static assets with `curl`, then uses
`startctl` against a running LightStar server backed by libvirt. It checks command
results and reads back state through the CLI. It needs Bash, curl, Python 3, and
administrator access to the test server.

`tests/scenario.sh` is the entry point and owns setup, cleanup, and the summary.
The checks are split into `tests/scenarios/{access,dashboard,bridge,datastore,network,guest}.sh`.

## Automation feature suite

`tests/automation.sh` is a focused suite for the `/api/v1` automation surface.
It creates and removes uniquely named temporary resources and can run against
any deployed server:

```bash
export LIGHTSTAR_URL=https://127.0.0.1:10010
export LIGHTSTAR_PASSWORD=secret
export LIGHTSTAR_TEST_IMAGE=datastore@01:base.qcow2  # optional, to register
export LIGHTSTAR_TEST_GIT_URL=file:///lightstar/datastore/01/repo.git  # optional
make test-automation
```

Covered checks: public health; session + bearer tokens (create/use/reject/
revoke); Dashboard automation assets; image registration/catalog; guest
template create/list/duplicate; template instantiation via v1; SSH bundle,
manual SSH address and port mappings; background task list and batch create;
deploy keys and project environments. Missing catalog/git resources are
reported as SKIP instead of failures.

## Run

```bash
export LIGHTSTAR_URL=https://127.0.0.1:10010
export LIGHTSTAR_PASSWORD=secret
make test-e2e

# Use a prebuilt CLI and write a summary.
LIGHTSTAR_STARTCTL=/path/to/startctl tests/scenario.sh --report build/test-report
```

`make test-e2e` builds the CLI. `make scenario` is an alias and `make test-all`
runs the unit tests and the scenario. The scenario exits nonzero if a check
fails. The report directory contains `summary.txt` with the guest and network
names and pass, fail, and skip counts.

| Option | Environment | Default |
| --- | --- | --- |
| `--url` | `LIGHTSTAR_URL` | `https://127.0.0.1:10010` |
| `--user` | `LIGHTSTAR_USER` | `admin` |
| `--password` | `LIGHTSTAR_PASSWORD` | demo account password |
| `--store` | `LIGHTSTAR_STORE` | `datastore@01`, fallback guest datastore |
| `--timeout` | | 60 seconds per request and state check |
| `--report` | | no summary file |
| `--keep` | | keep the test guest, network, and datastore |
| `--verbose` | | show HTTP authentication and asset requests |
| `--no-insecure` | `LIGHTSTAR_INSECURE=0` | verify TLS certificates |
| | `LIGHTSTAR_STARTCTL` | `build/startctl` |
| | `LIGHTSTAR_TEST_HOST` | optional configured zone for proxy checks. It must point to the same test server |
| | `LIGHTSTAR_TEST_LIBVIRT_CONTAINER` | optional container with `virsh` connected to the tested hypervisor, for verifying that new directory datastores and guests have no libvirt pools |
| | `LIGHTSTAR_TEST_BRIDGE_CONTAINER` | optional LightStar container with `ip` and `NET_ADMIN`, in the same network namespace as the tested service |
| | `LIGHTSTAR_TEST_SERVICE_CONTAINER` | optional LightStar service container to restart, for the host-state and boot-id checks. It needs `LIGHTSTAR_TEST_BRIDGE_CONTAINER` as well |

```bash
# Full run including the restart checks (the service and bridge containers
# share the host network namespace):
LIGHTSTAR_TEST_SERVICE_CONTAINER=lightstar \
LIGHTSTAR_TEST_BRIDGE_CONTAINER=lightstar \
LIGHTSTAR_TEST_LIBVIRT_CONTAINER=lightstar-libvirtd \
  tests/scenario.sh --url https://127.0.0.1:10010 --password secret
```

## Coverage

- Sign-in, access without a session, hypervisor and guest statistics, bridges,
  zone discovery, and audit with CSV export.
- Directory datastore creation, autostart, stop/start, refresh, XML, and cleanup.
  Uploads a small ISO fixture, compares downloaded bytes, and verifies removal.
- NAT and DHCP configuration, autostart, stop/start, XML, leases, and virtual ports.
- Autostart is LightStar-owned: network, datastore and guest toggles flip the
  API state while libvirt's own autostart flag stays off. A shut-off guest can
  be marked for autostart without being started.
- With both optional containers, restart the service and verify that a bridge
  recorded in `host.json` is recreated, the recorded SR-IOV VF counts match the
  host and the PFs are up, and a shut-off guest with autostart stays off
  because the host did not reboot.
- Optional Linux bridge creation, STP enable/disable, temporary member
  attachment with VLAN 0,
  VLAN subinterface creation (including bringing a down parent up), rejection
  when the parent or subinterface has an address, rejection of deletion while
  a member is attached, and bridge cleanup.
- Guest creation, title, CPU and memory changes, XML, disk and interface attach
  and detach, ISO attach, and offline snapshot create, list, show, revert, and
  remove.
- Create a guest from an uploaded template, reject deletion while it backs the
  guest disk, compare the template bytes after guest removal, and browse the
  guest directory through both the current and legacy volume URLs.
- Start, reset, suspend, resume, ACPI shutdown request, force stop when needed,
  and guest removal. Checks the browser console URL and virt-viewer configuration.

The scenario uses names prefixed with `lt-`, a temporary NAT bridge on
`10.77.0.1/24`, and the first free datastore from `datastore@04` to
`datastore@09`. Use a test host with that subnet available. If all scratch
aliases are occupied, it skips storage-specific checks and uses `LIGHTSTAR_STORE`
for the guest. `--keep` retains the resources for inspection.

A graphical console session, DHCP traffic from inside a guest, external NFS
setup, and password changes require separate fixtures.
