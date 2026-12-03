# Scenario test

`tests/scenario.sh` drives a running LightStar the way the web UI does: it logs
in over the login form, then creates a datastore, a network and a guest through
the REST API, starts the guest, stops it, removes everything and checks that
each step really happened.

It needs a reachable instance (the host libvirtd and, for the guest part, a
working qemu), `bash`, `curl` and `python3`. The same steps can be repeated by
hand with `lightstarctl` once `make lightstarctl` has built it. It creates only namespaced
resources and removes them again, also when a check fails:

- guest `lt-vm-<stamp>` in `LIGHTSTAR_STORE`,
- network `lt-net-<stamp>` on bridge `ltbr<stamp>`,
- datastore `datastore@0N` (the first free alias from 04 to 09).

## Run

```bash
# against the local container stack
tests/scenario.sh --url https://127.0.0.1:10010 --password "$(cat /opt/lightstar/conf/auth.json | python3 -c 'import json,sys;print(json.load(sys.stdin)["admin"]["password"])')"

# against another host, keeping the resources for inspection
tests/scenario.sh --url https://10.0.0.5:10010 --user admin --password secret --keep

# through make
LIGHTSTAR_URL=https://10.0.0.5:10010 LIGHTSTAR_PASSWORD=secret make scenario
```

Exit code is 0 only when every check passed. A run looks like:

```
ui: the web assets are served
  PASS GET /ui/login -> 200
auth: the API is closed before login
  PASS GET /api/instance -> 401
login: a session can be opened
  PASS POST /ui/login -> 301
  PASS GET /api/hyper -> 200 (qemu:///system)
...
summary: 18 passed, 0 failed, 0 skipped
```

## Options

| flag | environment | default | meaning |
| --- | --- | --- | --- |
| `--url` | `LIGHTSTAR_URL` | `https://127.0.0.1:10010` | where the instance listens |
| `--user` | `LIGHTSTAR_USER` | `admin` | login name |
| `--password` | `LIGHTSTAR_PASSWORD` | `2c814f8fd` | login password |
| `--store` | `LIGHTSTAR_STORE` | `datastore@01` | datastore used for the guest disk |
| `--timeout` | | `60` | seconds to wait for a state change |
| `--report` | | | write `summary.txt` into this directory |
| `--keep` | | off | leave the created resources in place |
| `--verbose` | | off | print every request and response |

`--insecure` (the default) passes `-k` to curl; use `--no-insecure` when the
certificate is trusted.

## What is covered, and what is not

Covered: static assets, session enforcement, login, hypervisor info, datastore
create/list, network define/start, guest define, start, force stop, delete, and
the resource lists after each step.

Not covered: the embedded VNC/SPICE console (it needs a websocket client and a
guest with a graphical OS), ISO upload, snapshots and the multi-zone proxy.
