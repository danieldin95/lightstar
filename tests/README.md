[English](README.md) | [简体中文](README.zh-CN.md)

# LightStar end-to-end scenario

The scenario checks HTTP authentication and static assets with `curl`, then uses
`starctl` against a running LightStar server backed by libvirt. It checks command
results and reads back state through the CLI. It needs Bash, curl, Python 3, and
administrator access to the test server.

`tests/scenario.sh` is the entry point and owns setup, cleanup, and the summary.
The checks are split into `tests/scenarios/{access,dashboard,bridge,datastore,network,guest}.sh`.

## PolarStar node-manager lifecycle

`tests/polarstar-node-manager.sh` drives the PolarStar manager API through a
full node lifecycle: **add → list → edit → disable → enable → delete**. It
also checks that a disabled node is skipped by aggregated reads and that the
deleted node is gone.

The target node must already run a node-scoped LightStar service token; the
script only changes the manager registration. It needs Bash, curl and Python 3.

```bash
POLARSTAR_URL=https://127.0.0.1:10011 \
POLARSTAR_COOKIE=<admin session cookie> \
POLARSTAR_NODE_NAME=polarstar-test-$$ \
POLARSTAR_NODE_URL=https://10.0.0.11:10010 \
POLARSTAR_NODE_TOKEN=lst_xxx \
  tests/polarstar-node-manager.sh
```

Manager auth can be `POLARSTAR_TOKEN` (admin bearer), `POLARSTAR_COOKIE`
(session cookie value) or `POLARSTAR_USER`/`POLARSTAR_PASSWORD`. The node is
deleted at the end; set `POLARSTAR_KEEP=1` to stop after the enable check.

## PolarStar permission and resource-owner checks

`tests/polarstar-permission.py` exercises the manager permission model live
against one registered node. It has four selectable areas (`POLARSTAR_AREAS`,
default all):

| Area | Coverage |
| --- | --- |
| `admin` | administrator session and admin-scope token: user/token/audit access, node visibility, node proxy and service-token metadata |
| `guest` | password guest session: readable cluster views, own token, Codex auth, environment and catalog self-service, own-guest VM operations (power action, owner/visibility, diagnostics proxy, denial on others), own audit trail (list/meta/export; `?user=` forced to self), read-only node list/detail/facts (service-token metadata hidden), denied other writes/admin APIs/foreign proxy, owner/public resource visibility filtering |
| `groups` | token permission groups: `owner-admin`, `env-automation`, `cluster-read` expansion, plus `cluster-write` expansion for the admin-owned token; default scopes; rejection of node-only groups/scopes and of guest-owned `cluster-write`/`cluster:rw`/`admin` on both token-creation endpoints; each group's effective endpoint and proxy gates |
| `owner` | owner/public rules for secrets, templates and a disposable guest; owner transfer and self-assignment restrictions; public read-only writes; password guest owner power action, visibility self-service and diagnostics; read-only network/datastore ownership checks; proxy `?name=` collection checks |

It creates uniquely prefixed temporary manager users/tokens and, on the target
node, a deploy key, a template and one tiny guest, then removes them (and
revokes tokens) unless `POLARSTAR_KEEP=1`. It needs Python 3 (stdlib only) and
never targets a node other than `POLARSTAR_NODE` (default `node-250`). Manager
auth is the same as the node-manager script: `POLARSTAR_COOKIE` (session cookie
value), `POLARSTAR_TOKEN` (admin-scope bearer) or `POLARSTAR_USER`/
`POLARSTAR_PASSWORD`. The image for the temporary template is
`POLARSTAR_TEST_IMAGE` or the first image on the node; pass
`POLARSTAR_SKIP_INSTANCE=1` to skip the disposable guest cases.

```bash
POLARSTAR_URL=https://127.0.0.1:10011 \
POLARSTAR_COOKIE=<admin session cookie> \
POLARSTAR_NODE=node-250 \
POLARSTAR_TEST_IMAGE=jammy \
  python3 tests/polarstar-permission.py
```

The checks encode the 2026-12-18 fixes: an admin-owned cluster-read token
cannot use legacy `/api/user` or mint tokens, node service-token metadata
follows node visibility, proxy collection GET (even with `?name=`) is rejected,
public guests are read-only for non-owners and guest-owned `catalog:rw` tokens
cannot write resources they do not own. Per-account Codex auth (2026-12-19) is
covered in the manager area: a fresh guest has no Codex auth of its own (no
admin fallback); guest tokens with `env:rw`/`catalog:rw` can save, clear,
export and download their own record while `cluster:r`/`catalog:r` tokens read
their own status only; guest tokens never target admin or another account via
`?user=`; an administrator session or an admin-scope token can manage a guest's
record through `?user=<name>` (including export/download), while an admin-owned
`cluster:r` token cannot target another account; a manager guest password session
manages only its own record (the node listener guest-password denial is covered
by the Go tests); admin's own auth is unchanged after guest/cross-account
attempts. Manager guest owner self-service (2026-12-19) is covered in the guest
area for deploy-key create/public-key download/self owner-visibility/delete,
environment create and catalog-copy authorization validation, own-guest power
action, owner/visibility and diagnostics, read-only node placement metadata,
and denial of another owner's secret/private key or guest operations (node
detail/facts are readable; node service-token metadata is not); Go tests cover
guest environment create/clone/delete, template/image/secret create/delete,
image data/public-key download, owner/visibility, actual catalog-copy ownership,
own-guest action/delete/owner/export/diagnostics, private-key proxy denial and
middleware allow-lists; `dashboard-polarstar.mjs` covers the guest
environment/template create, owner-scoped catalog UI, own-guest enabled actions
and disabled foreign actions, and the guest password audit tab/list/meta/export
scope. Guest-owned tokens keep Audit hidden. The node listener keeps guest password sessions out
of these manager surfaces. Backend
probe calls, unknown-account 422 responses and legacy-catalog migration are
covered by the Go tests and independent live verification (the suite has no
probe or admin-owned `catalog:rw` token). Manager guest self-service tokens
(2026-12-19) are covered in the guest and groups areas: a guest password session
lists only its own tokens, creates its own env-automation token and revokes it;
owner-admin/env-automation/cluster-read tokens list only their own account;
owner-admin and env-automation tokens mint subset tokens and reject outside
scopes with 403, while cross-account targets and guest admin-scope grants
return 403/422; cluster-read subset minting, the manager-only node listener and
the admin-owned token gap (also checked live via `admin_cr`) are covered by the
Go tests. The 2026-12-19 guest-token
policy is covered too: manager guest-owned tokens are limited to the
`env-automation`, `owner-admin` and `cluster-read` presets (or fine scopes drawn
from them), and creating a guest-owned token with the `cluster-write` group or
`cluster:rw` / `admin` scope is rejected with 422 `invalid_token` on both
`POST /api/v1/token` and `POST /api/user/{name}/token`; cluster-write endpoint
checks use the admin-owned token. Auth-time rejection of pre-existing guest
tokens carrying those scopes is covered by the Go tests (the live suite cannot
mint them through the API). The `known_gap` mechanism
remains for future documented gaps (`KNOWN-FAIL`; does not fail the exit status,
or fails with `POLARSTAR_STRICT=1`). `POLARSTAR_RESULTS=/path/results.json`
writes the machine-readable result to a file for a report.

## Automation feature suite

`tests/automation.sh` is the entry point for the `/api/v1` automation surface
described in `docs/product-roadmap.md` (M1/M2/M3/M4/M5/M6/M15/M16 plus the
environment facts layer and the Dashboard automation UI). It creates uniquely named `lt-*` resources with a
unique run suffix and deletes them again in reverse dependency order unless
`--keep` is given. It only ever touches resources it created itself: pre-existing
catalogue entries and guests are matched read-only and left untouched.

The entry owns option/environment parsing, login, HTTP helpers, the cleanup trap,
the summary and the report. The checks are split into
`tests/scenarios/automation/{health,catalog,token,instance,ssh,environment,diagnostics,cli,gaps}.sh`
and share fixtures through the entry (`IMAGE_NAME`, `TPL_NAME`, `VM_NAME`,
`VM_UUID`, `ENV_NAME`, ...).

| Module | Responsibility |
| --- | --- |
| `health.sh` | Public/auth health, v1 error envelope, Dashboard + SSH static assets |
| `token.sh` | Token lifecycle, scopes, expiry, revocation, `token:<name>` audit identity |
| `catalog.sh` | Image register/get/list/delete/checksum and template CRUD/protection/`interfaces` |
| `instance.sh` | Template instantiation, cloud-init, labels, by-name, idempotency, validation, status/ready, SSE, batch tasks; creates the main VM |
| `ssh.sh` | SSH bundle, manual address, port mappings and real TCP reachability, WebSSH fields |
| `environment.sh` | Deploy-key secrets, environment validation/preflight and the environment happy path |
| `diagnostics.sh` | Guest/environment diagnostics, log index + sha256, persistent/live drift, evidence bundle capture/read/delete and the forensics alias |
| `cli.sh` | starctl passthrough for tokens, images, templates, guests, port maps, secrets and environments |
| `upload.sh` | Local multipart image upload, URL preflight (including the loopback/link-local address policy) and asynchronous URL download (with `--image-url`) |
| `sdk.sh` | Runs `python/lightstar` against the same server and fixtures (`sdk_check.py`) |
| `gaps.sh` | Probes designed-but-unimplemented endpoints and reports them as SKIP |

### Run

```bash
# Local: the service is on this machine; fixtures point at datastore files and
# a git repository. The URL must be readable by the LightStar host (preflight)
# and, when clone verification is enabled, by the guest (the clone runs there).
export LIGHTSTAR_URL=https://127.0.0.1:10010
export LIGHTSTAR_PASSWORD=secret            # or set LIGHTSTAR_TOKEN / --token
export LIGHTSTAR_TEST_IMAGE=datastore@01:ubuntu-24.04-cloudimg-amd64.qcow2
# file:// works for the preflight only; use a guest-reachable URL (git://, https)
# with LIGHTSTAR_VERIFY_CLONE=1.
export LIGHTSTAR_TEST_GIT_URL=file:///srv/git/demo.git
export LIGHTSTAR_TEST_BRIDGE=virbr0
tests/automation.sh --report build/automation-report

# 250-style: run from the 250 test host against its local deployment. All
# credentials and fixture paths come from the environment; none are committed.
LIGHTSTAR_URL=https://127.0.0.1:10010 \
LIGHTSTAR_PASSWORD="$LIGHTSTAR_PASSWORD" \
LIGHTSTAR_TEST_IMAGE="datastore@01:images/<cloud-image>.qcow2" \
LIGHTSTAR_TEST_GIT_URL="git://192.168.240.1/lightstar-repo.git" \
LIGHTSTAR_TEST_BRIDGE=virbr3 \
LIGHTSTAR_TEST_CLOUD_USER=debian \
LIGHTSTAR_VERIFY_CLONE=1 \
  tests/automation.sh --report build/automation-250 --verbose

# Boot-free smoke run on a host without a usable cloud image:
tests/automation.sh --skip-boot --token "$LIGHTSTAR_TOKEN"
```

`make test-automation` builds `build/starctl` and runs the suite with the
environment defaults. Exit status is non-zero only when a check FAILs; absent
design features are reported as SKIP.

### Options and environment

Flags win over the environment.

| Flag | Environment | Default | Meaning |
| --- | --- | --- | --- |
| `--url` | `LIGHTSTAR_URL` | `https://127.0.0.1:10010` | Server base URL |
| `--user` | `LIGHTSTAR_USER` | `admin` | Login name |
| `--password` | `LIGHTSTAR_PASSWORD` | unset | Login password (required unless `--token`) |
| `--token` | `LIGHTSTAR_TOKEN` | unset | Pre-issued bearer token; skips session login. `instance:rw,image:rw,template:rw,secret:rw` covers every module; the full suite also works with an `admin`-scope token. Checks rejected for a missing scope are reported as SKIP |
| `--image` | `LIGHTSTAR_TEST_IMAGE` | unset | `datastore@NN:relative/file` image to register as the fixture |
| `--image-url` | `LIGHTSTAR_TEST_IMAGE_URL` | unset | Reachable remote file for the upload module's URL preflight + async download happy path (skip when unset) |
| `--git-url` | `LIGHTSTAR_TEST_GIT_URL` | unset | Public/clonable git URL for the environment happy path |
| `--secret` | `LIGHTSTAR_TEST_SECRET` | unset | Pre-existing deploy-key secret to clone a private repository; its CRUD checks and cleanup are skipped (the secret is only used) |
| `--bridge` | `LIGHTSTAR_TEST_BRIDGE` | `virbr0` | Bridge written into the template `interfaces` |
| `--os-family` | `LIGHTSTAR_TEST_OS_FAMILY` | `linux` | Template `osFamily`; `linux` selects the virtio NIC model (the default branch forces rtl8139) |
| `--timeout` | `LIGHTSTAR_TIMEOUT` | `60` | Per-request and status-poll timeout (seconds) |
| `--report` | | unset | Write `summary.txt` and `modules.txt` into this directory |
| `--keep` | | off | Keep created resources and print their names |
| `--verbose` | | off | Log method/path/status and a short body (tokens, secrets and passwords are redacted) |
| `--insecure` | `LIGHTSTAR_INSECURE` | `1` | Skip TLS verification |
| `--no-insecure` | `LIGHTSTAR_INSECURE=0` | | Verify TLS certificates |
| `--skip-boot` | `LIGHTSTAR_SKIP_BOOT` | `0` | Skip checks that need a booted guest (readiness, SSH, port-map reachability, environment wait/clone); creation errors still FAIL |
| `--verify-clone` | `LIGHTSTAR_VERIFY_CLONE` | `0` | SSH into the environment guest and verify the project checkout with `git log` |
| | `LIGHTSTAR_STARCTL` | `build/starctl` | starctl binary used by the `cli` module |
| | `LIGHTSTAR_TEST_CLOUD_USER` | `ubuntu` | cloud-init login user (template `defaultUser`) |
| | `LIGHTSTAR_TEST_OS_FAMILY` | `linux` | Guest family used by the fixture template |

Requirements: Bash 4+, `curl`, `python3`. `ssh`/`ssh-keygen` are optional: the
real-SSH login, in-guest clone and any check that needs the generated key are
reported as SKIP when the client tools are missing (the port-map TCP check only
needs `python3` and a SSH-ready guest). The target image must ship cloud-init
and sshd; the LightStar host needs `genisoimage` (or mkisofs/xorriso), `qemu-img`
and `git`. Use `LIGHTSTAR_TEST_OS_FAMILY=linux` for Linux cloud images: the
domain builder forces the rtl8139 NIC model for other families and many cloud
kernels have no driver for it (readiness then never happens). Port-map
reachability assumes the suite runs on the LightStar host (the mapping binds
`127.0.0.1` by default).

Template reference protection is covered by `go test -mod=vendor ./pkg/http/api -run 'TestCatalogTemplateReferenceProtection|TestCatalogEnvironmentTemplateProtectionWithoutGuestMetadata'`: list/detail protection, guest and environment references, protection after reloading stored references, release after the last reference, manual protection, and explicit force deletion.

### Coverage matrix

| Capability | Module(s) | Main checks |
| --- | --- | --- |
| M1 API token + v1 contract | `health`, `token`, `gaps` | Public `/api/health`; auth `/api/v1/health`; error envelope; token create/list/revoke, `lst_` prefix, default `instance:rw` scope, `instance:r` cannot create, admin-scope token can manage tokens, `template:rw`/`image:rw` tokens manage only their resource and cannot mint tokens, invalid scope/expiry, 1s expiry, invalid bearer never falls back to the cookie, `token:<name>` audit identity; designed-but-absent endpoints are probed as SKIP |
| M2 labels, idempotency, by-name, batch | `instance` | User labels + system label filtering (`?label=k=v,k2`, invalid selector 400), by-name 200/404, `Idempotency-Key` replay + 409 on a different body, batch count bounds 0/51, 202 task, progress/items polling, task list/404, batch guests exist by name |
| M3 images + templates | `catalog` | Image register/get/list/delete, duplicate 409, missing/absolute file 400, wrong sha256 422 `checksum_mismatch`, correct sha 201; template CRUD, defaults (v1/2 vCPU/2048 MiB), `interfaces` persisted + model default + >8/empty-source 422, protected delete 409/force 200, image in-use 409 |
| M4 cloud-init + guest agent | `instance` | Create with linked clone, `cloudInit.sshKeys`/hostname/user, real SSH login with the generated key, `guestAgent` reported by status, invalid SSH key 422 |
| M5 readiness, IP, SSH, port maps, WebSSH | `instance`, `ssh` | Status `state/ready/ip/guestAgent/ssh.port=22/checkedAt`, ready polling, SSH bundle fields, manual address set/validate/clear, port-map 201/9000-9999/list/delete/404/400, real TCP connection through the mapping, WebSSH target |
| M6 tasks + SSE events | `instance` | `GET /api/v1/events` streams `text/event-stream`, `data:` frames, replay `instance.created`/`: ready`; async batch task polling |
| M15 project environments | `environment`, `cli` | Environment validation/preflight errors (template+image, unknown/missing template, missing project URL, auth type/secretRef, unreachable URL `project_unreachable`, invalid sshKeys); happy path create/duplicate 409/list/get/ssh/delete with guest cleanup; optional in-guest clone verification; bootstrap log endpoint (state reaches done from the host console log; 409 skipped when the guest has none) |
| M16 deploy-key secrets | `environment`, `cli` | Secret create (public key only, fingerprint), duplicate 422, list is public-only, unknown 404, secret-in-use 409, delete 200 |
| Dashboard automation UI | `health` | `container/automation.js`, `widget/automation/*`, `api/automationapi.js`, `images/automation.svg` are public 200; the WebSSH assets under `/static/sshy` are served 200 with a session/token and the anonymous WebSSH page is rejected with 401 |
| WebSSH private key login | standalone Node case | Ed25519/RSA key parsing (OpenSSH, PKCS#1, PKCS#8), RFC 8032 vectors, RSA signatures identical to OpenSSL for `rsa-sha2-256`/`ssh-rsa`, generated userauth packet parsed independently and verified over `session-id + request`, public/encrypted/ECDSA keys rejected, page loads the login card assets |
| starctl passthrough | `cli` | `version`, `health`, `token create/list/delete`, `image register/list/delete`, `template create --network`/list/delete, `guest create --template/--label/--ssh-key`, show/list/wait/ssh/address set+show+clear/portmap add/list/remove, remove --force, `task list`, `secret create/list/delete`, `environment list/show/ssh/wait` (+create/delete with a git fixture) |
| Image upload + download | `upload` | Local file uploaded as multipart into the fixture datastore (201, sha256/format verified, duplicate 409, checksum mismatch 422 without leaving a file), URL preflight (`reachable=false` on an unreachable URL, 422 `invalid_url` for non-HTTP), asynchronous download task (`202 taskId`, `done` + registered image with `--image-url`, 422 `url_unreachable` otherwise), and `?purge=true` removal of the stored file |
| Python SDK | `sdk` | `python/lightstar` runs against the same server/fixtures: health, authenticated health, token self (SKIP until the endpoint is deployed), image/template/guest list against the fixtures, guest status + SSH bundle, environment/task lists, audit query, and the v1 error envelope mapping (404 `not_found`); the module SKIPs when `python3` or `python/lightstar` is missing |
| Environment facts | `diagnostics`, `cli` | Diagnostics `classifier/errorClass/stage/envSide/suggestedAction/capturedAt`; log index entries with `sha256`/`size`/`url` and console download; drift `equal/changes/checks`; bundle 201 with `snapshotId`/entries, manifest + entry download, guest list, delete, `forensics` alias; environment diagnostics/drift naming the environment |
| Not implemented yet | `gaps` | TTL renew, janitor/`POST /api/v1/gc`, `GET /metrics`, `DELETE /api/v1/instance?label=...`, live snapshots: probed once, always reported as SKIP with the observed HTTP status |

### Task test cases

Run the focused cases using temporary files and HTTP test servers; a running
LightStar service or libvirt installation is not required:

```bash
go test -mod=vendor ./pkg/task ./pkg/http/api ./cmd/starctl -run 'TestTask|TestV1Task|TestRunTask' -v
```

| Case | Action | Expected result | Test file |
| --- | --- | --- | --- |
| Delete records | Delete done/failed and pending/running tasks; reload storage; make storage unwritable | Only terminal tasks delete; unknown ID returns not found; deleted records stay deleted; save failures restore memory | `pkg/task/task_test.go` |
| Delete API and CLI | Owner/admin/foreign user, read-only token, active/missing IDs; text/JSON and argument errors | Correct DELETE request; 200/401/403/404/409 as applicable; CLI output and exit status match | `pkg/http/api/v1_task_test.go`, `cmd/starctl/task_test.go` |
| State and partial results | pending → running → done/failed; update a terminal task again | No finish time while running; terminal states set an RFC3339 finish time and preserve an existing value; progress, completed items and failure reason are retained | `pkg/task/task_test.go` |
| Filtering and ordering | Create tasks for different owners and dates; list all/specific/unknown owners | Matching tasks only, newest first; unknown owner returns an empty list | `pkg/task/task_test.go` |
| Unknown ID and copy isolation | Update a missing ID; mutate items returned by Get | No callback or new task for the unknown ID; changing the copy leaves stored items intact | `pkg/task/task_test.go` |
| Persistence and retention | Reload a failed task; save 3 tasks with Max=2 | State and failure reason survive reload; disk retains the newest 2 tasks and parent directories are created | `pkg/task/task_test.go` |
| Detail authentication and access | Read anonymously/with wrong password/as owner/as admin/as another user | 401/401/200/200/403; missing ID returns 404; error envelopes contain code and message | `pkg/http/api/v1_task_test.go` |
| Detail fields | Read a failed task with partial results | ID, operation, owner, state, progress, items, error and timestamps match the stored task | `pkg/http/api/v1_task_test.go` |
| API lists | Empty/admin/guest/anonymous lists | Empty list is `items:[]`/`total:0`; admin sees all, guest sees own tasks only, total matches; anonymous gets 401 | `pkg/http/api/v1_task_test.go` |
| CLI success and empty list | `task show/list` in text and `--json` modes | Correct GET path and Bearer auth; text includes state/progress/error/items; JSON preserves response; exit 0 and empty stderr | `cmd/starctl/task_test.go` |
| CLI service errors | Detail returns 403/404; list returns invalid JSON | Exit 1, diagnostics on stderr, empty stdout | `cmd/starctl/task_test.go` |
| CLI argument errors | Missing subcommand/ID, extra show argument, unknown subcommand | Exit 2, usage/error diagnostic, no HTTP request | `cmd/starctl/task_test.go` |

The real batch creation flow remains in `instance.sh`: 202 and taskId, polling
to done with progress=100, and items matching both created guests. `cli.sh`
checks task list/show. `make test` also runs the three packages above.

Dashboard interaction checks use a local mock API with the repository's actual
page, jQuery and Bootstrap assets. No LightStar service or libvirt is required.
Install Node.js 22+ and Chrome/Chromium, then run:

```bash
make test-dashboard
# If the browser cannot be located automatically:
LIGHTSTAR_TEST_CHROME=/path/to/chromium node tests/dashboard-tasks.mjs
# In containers or nested sandboxes that block Chrome's own sandbox:
LIGHTSTAR_TEST_CHROME_NO_SANDBOX=1 make test-dashboard
```

| Dashboard case | Expected result |
| --- | --- |
| Task deletion | Finished/failed records can be selected and deleted after confirmation; the dialog lists created guests and can delete them with their disks (environment tasks also remove the environment); record-only deletion keeps guests; pending/running tasks are disabled; cancellation and errors retain records; refresh preserves selection and filters; select all skips active tasks |
| Read-only Task Center | No create-task button or batch dialog; tasks arrive from template instantiation and environment creation |
| Multiline post commands | Textarea preserves line breaks through form serialization, failed submissions and the JSON request |
| New Environment tasks | Validation/submission errors retain the form; duplicate submission is blocked; 202 opens task details while preserving the node; stages, repository auth errors and guest links are shown; task deep links survive reload |
| GitHub/Gerrit environment input | A GitHub URL detects the provider and derives `/home/<user>/<repo>` with no key; a Gerrit SSH URL detects Gerrit, selects an existing deploy key and derives its path; hints describe each provider |
| Project access test | Test access sends the URL, ref and selected deploy key to the preflight endpoint; a reachable repository shows a success hint and a failure shows the escaped service reason inline |
| Template instantiate task | Missing guest name stays in the dialog; one `instance.create` task is submitted with template and cloud-init; the Task Center opens with the guest target and the completed task links to the created guest |
| Guest/environment diagnostics | Guest **Actions → Diagnostics** and environment details show the verdict (class, `envSide`, action), log index with transcript, SHA-256 and download, drift changes/checks, and evidence bundles; capture submits once, entries open for download, a bundle is deleted after two clicks, and API text stays escaped |
| Guest console log | Actions → Console log on the guest detail page shows the host-side serial transcript with state, size, update time and the truncation notice; log text is escaped and the dialog closes cleanly |
| Guest usage rows | One row per guest shows the newest CPU and disk read/write; each row carries an axis-free trend; clicking a row opens that guest's chart with axes and a hover tooltip, and the dialog closes cleanly |
| Guest overview | The detail page overview shows the sampled CPU cores in use, memory used and disk read/write rates (with read/write dots); a missing sample keeps `--` |
| Performance card | Host CPU, physical NIC and summed guest disk I/O charts; the wide disk chart has read/write lines and latest values, and it re-renders when the 2h/24h range changes |
| Network statistics | The network overview shows virtual port and DHCP lease counts with the pool size and the receive/transmit rates; the one hour trend sits in a left mini window (axis-free) and clicking it opens the chart with axes and a hover tooltip |
| Deploy/login key management | Distinct key types; viewing/copying existing keys, actual `.pub` downloads, file import saved with a toast and without reopening the key, retained input after errors and deletion, generated keys still opening once; credential selectors exclude public-only keys, login fields merge keys without duplicates |
| Navigation count bounds | English/Chinese at 390/768/1024/1440px with 0, 9, 99, 100, 999, 1000, nine digits and the maximum safe integer; badges stay on one line without overflow, show 99+ above 99 and retain exact title/aria-label values |
| Combined state and keyword filters | Case-insensitive search includes instance names; unmatched filters show an empty-state message |
| Details and partial results | Complete timestamps, progress, errors and instance links; links preserve the node |
| Automation tab details | Clicking a row (or Actions → View details for one selected row) opens a read-only dialog for templates, images, project environments, deploy keys, access tokens and tasks; checkbox clicks do not open it; fields come from the API and are escaped; guest links preserve the node |
| Automatic and manual refresh | List and details update every 5s without losing filters; pause stops requests while manual refresh remains available |
| List/detail error recovery | Existing data remains visible; inline errors clear after a successful retry; failed batches retain created instances |
| Async responses and navigation | Stale detail responses cannot overwrite a different task; leaving the page stops polling |
| Text, empty states and layout | API text cannot inject HTML; 0% remains visible; empty list message; English/Chinese labels; filters fit a narrow viewport |

`pkg/http/api/v1_batch_template_test.go` verifies expansion of saved templates
into batch disks, resources, networking, initial user and system labels.
Unknown templates, invalid clone modes, conflicting disks and invalid SSH keys
are rejected without creating tasks. Existing raw-schema batches remain compatible.

Public-key backend cases in `pkg/service/secret_test.go` and
`pkg/http/api/v1_public_key_test.go` cover format validation, private/multiple/oversized
input rejection, persistence, OpenSSH fingerprint parity, public-only downloads,
401/403/404 and attachment filenames, and preventing login public keys from being
used for repository authentication.

`pkg/http/api/v1_environment_task_test.go` covers immediate async acceptance,
duplicate-name exclusion, deploy-key forwarding, preflight/creation failures,
ownership and successful results, input validation and synchronous API compatibility.
`pkg/task/task_test.go` verifies interrupted task state is persisted after restart.

`pkg/bootstrap/bootstrap_test.go` executes the generated shell with setup and
cloning replaced by test shims. It verifies multiline order, Windows line endings,
shared variables, quoting and working directory, stop-on-failure behavior and
temporary deploy-key cleanup after failures.

### PolarStar dashboard checks

`tests/dashboard-polarstar.mjs` loads the standalone PolarStar shell with a mock
manager API and checks the administrator write surface, the manager-local audit
trail and the read-only guest shell. On the administrator side it covers row
selection and the per-page batch bar, the create/owner/delete dialogs, the
detail pages of the five node-scoped pages (Guests, Networks, Datastores,
Catalog and Environments), per-node request fan-out and the partial-failure
summary. It needs Node.js 22+ and Chrome/Chromium:

```bash
make test-polarstar
LIGHTSTAR_TEST_CHROME=/path/to/chromium node tests/dashboard-polarstar.mjs
LIGHTSTAR_TEST_CHROME_NO_SANDBOX=1 make test-polarstar
```

| PolarStar case | Expected result |
| --- | --- |
| Selection scope | The batch bar stays hidden until a row is selected; select-all covers the visible page and clears again; a partial selection marks the header indeterminate; filtering, paging, refreshing and a tab switch drop the selection |
| Navigation rail | The admin and guest shells show the signed-in identity above version/logout: initial avatar, username, translated Administrator/Guest role and the full "Signed in as" tooltip |
| Guest audit | A guest password shell shows the Audit tab and its own record-count badge, opens `#/audit`, sees only guest-owned rows, a user filter limited to the guest, and an own-scope export link; a guest token shell keeps Audit hidden |
| Cluster nodes | The node table shows labels and capacity; a node name/Details links to the dedicated env-style Node detail page (`#/cluster/<name>`) with four overview metric cards (CPU/memory utilisation to two decimals) and sectioned multi-column `.res-fact` cards — Registration, Runtime, Labels & capabilities, Storage (metadata, labels, capabilities, CPU/memory/storage facts, Refresh, back link); the toolbar filter matches label terms (ANDed) and node names with an empty-state row; guest password sessions can open the detail page and filter without seeing node actions |
| Guests | Power on/shutdown/reset only target rows in the matching state; force off and delete ask first; the batch sends one action per selected guest and shows the result summary |
| Guest create and owner | The create dialog lists only ready nodes, reloads that node's template list and its CPU/memory defaults, and posts the definition with the owner and memory converted to KiB; the owner dialog offers the manager accounts and PUTs the cluster owner |
| Environment details | Managed environments open the dedicated `#/environments/<name>` page (node-local rows keep the read-only dialog); facts use a multi-column grid of `.res-fact` cards (post-create spans the grid), the Instances table shows Name / Networks / Instance columns (member networks such as k8s-net are visible), instance links and log buttons live only there and the duplicate Instance fact/metric is omitted |
| Users | The manager users page resolves assigned guest UUIDs to guest names (UUID in the tooltip, raw id fallback); node users keep the legacy name/assignment display |
| Guest detail | The detail page renders the usage meters, disks, interfaces and snapshots from the manager federation; the lifecycle buttons follow the state, and a running guest with graphics opens the shared Console (proxied WebSocket path) and SSH (node-computed target) pages; primary VM actions stay inline while Set owner, Export image, Diagnostics, Force off and Delete are grouped behind a working More dropdown; guest/network/datastore/environment detail pages show the owning node as a badge beside the title (no separate node line under the actions) and include it in the browser-tab title |
| Guest owner VM operations | A guest password session sees all VM actions on every guest; for its own guest lifecycle/owner/export/diagnostics are enabled (state still gates start/delete) and a shutdown POST is sent, while another account's guest stays fully disabled; the guest list enables only its own row's actions |
| Networks and datastores | Start/stop follow the state; delete asks first and is forwarded per owning node; the datastore batch lists every selected pool |
| Network detail | The create dialog posts a NAT definition (address, prefix, DHCP range) or a bridge definition (bridge only); the row menu and the detail page send start/stop/delete to the owning node, and the detail page renders the configuration, ports, DHCP leases and traffic counters |
| Volumes | The datastore detail volume tab has its own select-all and batch bar; delete asks first, forwards one request per volume with the owning node, and a referenced volume fails without blocking the rest |
| Datastore detail | The datastores page has no create entry; the detail page renders capacity/used/available facts and the usage-trend placeholder and reloads them on refresh |
| Catalog | Templates, images, deploy keys and tasks aggregate per node; the Add dialogs post through the manager's node proxy (template JSON, image multipart upload or datastore registration, deploy key generation/import) and their node-scoped dropdowns follow the selected node; the detail dialog renders every resource; writer-only Actions download the image data or public key and delete with a forced retry on 409; every tab has a selection column and batch bar (distribute/delete, download for images and keys, delete for finished tasks), and a batch distribute posts one copy task per source node; a guest password session gets owner-scoped actions on its own rows (create template/image/secret, distribute, owner/visibility, download, delete) while admin-owned rows are actionless and task history stays read-only; a read-only guest token still gets the aggregate and detail without actions |
| Environments | Managed rows link to the detail page; the create dialog offers auto placement or a node-scoped template list, labels extra rows with instance wording (Instances, Add instance, Instance name, Remove instance), adds/removes an optional environment VXLAN network (name/prefix/MTU/auto VNI), and posts the project, deploy-key, SSH-key and network definition; clones prefill the source network and can remove/re-add it with VNI auto; the detail table uses Instances / Name / Networks / Instance; the detail page shows the ct- task (including a failed task and record error), renders the instances and deletes with confirmation, and a delete while the task is still running is refused on the page |
| Partial failure | Successful items still apply, the table refreshes, and the toast reports the succeeded/failed counts with the first error message |
| Audit trail | The Audit rail entry sits between Catalog and Users; the guest-style toolbar has a live debounced search (no Apply button) and the table adds a trailing Actions menu (view details / copy request ID) after the Node column; rows per page (5/10/20/50) and Next/Prev page the server trail, the node filter and CSV link carry the active query, the row menu opens the node/request-ID detail or copies the id with a toast; a guest password session sees its own audited records, while a guest token hides the entry |

### Not implemented yet

The `gaps` module probes these designed features and always reports them as
SKIP so the coverage gap is explicit in the report:

- TTL / `POST /api/v1/instance/{id}/renew`
- janitor / `POST /api/v1/gc` (and the `instance.expired` event)
- Prometheus metrics / `GET /metrics`
- label-driven batch delete / `DELETE /api/v1/instance?label=...`
- live snapshots (offline snapshots remain on the legacy `/api` surface)

Known implementation boundaries (documented in `docs/product-roadmap.md` §5.10)
are not treated as failures: idempotency is process-local, token scopes are only
enforced for writes (instance:rw, image:rw, template:rw; reads stay open and
deploy-key secrets require admin), events
are in-process (task records persist in `tasks.json`), port mappings do not survive a service restart, and
unauthenticated `/api/v1` routes can be short-circuited by the HTTP middleware
with a plain 401 instead of the v1 error envelope (the suite reports the
envelope check as SKIP in that case).

### WebSSH private key login

`node tests/sshy-auth.mjs` (or `make test-webssh`) checks the browser-side key
authentication module without a browser or SSH server: SHA-1/256/512 and Ed25519
against Node's OpenSSL implementation (including the RFC 8032 vectors), parsing
and signing of OpenSSH, PKCS#1 and PKCS#8 Ed25519/RSA keys generated by
`ssh-keygen`, byte-identical RSA `rsa-sha2-256`/`ssh-rsa` signatures, the
generated `SSH_MSG_USERAUTH_REQUEST` packet and its signature over
`session-id + request`, rejection of public/encrypted/ECDSA keys, and the static
wiring of `/static/sshy/index.html` (script order, `defer`, CSS, both login
modes). `ssh-keygen` is optional: the OpenSSH format cases are skipped when it
is missing.

### Dashboard timestamps

`node tests/time-format.mjs` (or `make test-time`) runs the Dashboard timestamp
helpers (`pkg/http/static/js/lib/time.js`) in child processes with explicit
`TZ` values. It checks that API instants are converted to the browser zone and
always printed with the offset (`YYYY-MM-DD HH:mm:ss +08:00`), that the build
date form `+0800` without a colon parses, that epoch seconds and milliseconds
are both accepted, and that empty or unparsable values keep their text.

### Dashboard charts

`node tests/linechart.mjs` (or `make test-chart`) renders the Dashboard chart
(`pkg/http/static/js/lib/linechart.js`) without a browser. It checks rate and
axis rounding, the coordinate geometry (window edges, clamping, nearest
sample), clock-aligned x labels, the dual axis with percent and
bytes-per-second labels, thin 1.2px strokes, the hover shell (crosshair,
tooltip and dots), the axis-free compact sparkline, the chart button semantics
and the empty state.

### Dashboard logs

`node tests/ansilog.mjs` (or `make test-log`) runs the Dashboard terminal
transcript renderer (`pkg/http/static/js/lib/ansilog.js`) without a browser. It
checks HTML escaping, SGR colours (basic, bold/bright, background/inverse,
256-colour and truecolour, attribute resets), the collapse of systemd spinner
frames (reverse index, erase line), carriage-return progress output, backspace
and tab handling, and stripping of OSC titles, charset switches, private modes
and other control characters.

### Report

`--report DIR` writes `summary.txt` (URL/user/image/git/bridge/template/guest/
environment, pass/fail/skip counts, per-module counts, skipped design gaps) and
`modules.txt` (one `module pass=... fail=... skip=...` line each).

## Run

```bash
export LIGHTSTAR_URL=https://127.0.0.1:10010
export LIGHTSTAR_PASSWORD=secret
make test-e2e

# Use a prebuilt CLI and write a summary.
LIGHTSTAR_STARCTL=/path/to/starctl tests/scenario.sh --report build/test-report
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
| | `LIGHTSTAR_STARCTL` | `build/starctl` |
| | `LIGHTSTAR_TEST_LIBVIRT_CONTAINER` | optional container with `virsh` connected to the tested hypervisor, for verifying that new directory datastores and guests have no libvirt pools |
| | `LIGHTSTAR_TEST_LIBVIRT_URI` | explicit `virsh` connection URI; enables host-side checks when no container is set, or selects the connection inside the configured container |
| | `LIGHTSTAR_TEST_BRIDGE_CONTAINER` | optional LightStar container with `ip` and `NET_ADMIN`, in the same network namespace as the tested service |
| | `LIGHTSTAR_TEST_SERVICE_CONTAINER` | optional LightStar service container to restart, for the host-state and boot-id checks. It needs `LIGHTSTAR_TEST_BRIDGE_CONTAINER` as well |

```bash
# When LightStar uses the host's libvirt socket (as on 250), run virsh on
# that host, not in an independent libvirt container:
LIGHTSTAR_TEST_LIBVIRT_URI=qemu:///system \
  tests/scenario.sh --report build/test-report

# Full run including the restart checks (the service and bridge containers
# share the host network namespace):
LIGHTSTAR_TEST_SERVICE_CONTAINER=lightstar \
LIGHTSTAR_TEST_BRIDGE_CONTAINER=lightstar \
LIGHTSTAR_TEST_LIBVIRT_CONTAINER=lightstar-libvirtd \
  tests/scenario.sh --url https://127.0.0.1:10010 --password secret
```

The selected libvirt connection must contain the same guests and networks as
LightStar. A matching URI string alone does not imply that two containers use
the same daemon. Missing resources are reported as inspection errors, not as
enabled autostart flags. The audit CSV check follows the nine-column
`starctl audit --csv` format; the HTTP audit export has its own schema.

## Coverage

- Sign-in, access without a session, hypervisor and guest statistics, bridges,
  and audit with CSV export.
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
