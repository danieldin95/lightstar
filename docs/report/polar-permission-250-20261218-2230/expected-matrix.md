# PolarStar permission model — expected matrix for the node-250 live test

- Report dir: `docs/report/polar-permission-250-20261218-2230/`
- Manager: `https://100.100.5.254:10011` (PolarStar) — commit **f8375ff2**
- Node: `https://100.100.5.250:10010` (LightStar) — build **0e380c2c-cookie-scope** (base `0e380c2c` + cookie-scope change, 2026-12-17; **older than the manager**)
- Derived from: `docs/api-permissions.md` (authoritative doc), `docs/multi-node-mvp.md` §11.118–11.127, `pkg/http/api/cluster*.go` (incl. `cluster_proxy.go`, `cluster_ws_auth.go`, `cluster_ws.go`, `cluster_environment*.go`, `cluster_ops.go`, `cluster_detail.go`, `cluster_network.go`, `cluster_catalog_copy.go`), `pkg/service/tokens.go`, `pkg/http/server.go`, `pkg/http/cluster_server.go`, `pkg/service/cluster*.go`, `owner_permission_matrix_test.go`, `cluster_guest_test.go`, `cluster_automation_scope_test.go`, `cluster_owner_test.go`, `cluster_environment_guest_test.go`, `cluster_ws_auth_test.go`.
- This file is **expectations only**. No live host was modified while deriving it. Live results belong in `api-results.md` / `node-isolation-results.md`.

> **How to read this file.** `docs/api-permissions.md` is treated as the authoritative *design* doc, but the checked-out code at f8375ff2 is newer than several of its statements. Where the expected live behaviour differs from the doc, the table follows the **code** and the disagreement is listed in §6. The live findings reported by the Lead on 2026-12-18 22:xx (guest lists are owner/public-filtered; node-250 legacy rows are not visible to the guest) match the code, not the doc.

---

## 1. Identities and assumptions

### 1.1 Identities (all tokens are manager tokens unless stated)

| Label | Identity | Owner | Effective scopes |
|---|---|---|---|
| `A` | anonymous | — | — |
| `AS` | manager admin password session (`admin`) | admin (role admin) | non-token (`HasScope` ⇒ true) |
| `GS` | manager guest password session (`daniel`) | daniel (role guest) | non-token, read-only at middleware + owner/public filter |
| `CR` | token `pp250-cr` | **admin** | `cluster:r` |
| `CRW` | token `pp250-crw` | **admin** | `cluster:r`, `cluster:rw` |
| `AT` | token `pp250-admin` | **admin** | `admin` |
| `CATR` | token `pp250-catr` | admin | `catalog:r` |
| `CATW` | token `pp250-catrw` | admin | `catalog:rw` |
| `IMG` | token `pp250-img` | admin | `image:rw` |
| `GUE` | token `pp250-guest` | admin | `guest:rw` |
| `NET` | token `pp250-net` | admin | `network:rw` |
| `OA` | token `pp250-oa` (created with `scopes:["owner-admin"]`) | admin | `catalog:rw`, `image:rw`, `guest:rw`, `network:rw` |
| `EA` | token `pp250-ea` (created with `scopes:["env-automation"]`) | admin | `catalog:r`, `env:rw` |
| `OA-B` | token `pp250-oa-bob` owned by **bob** | bob (role **guest**) | same as OA |
| `EA-B` | token `pp250-ea-bob` owned by **bob** | bob (role guest) | same as EA |

`bob` = the test guest account owned by the matrix (use the team's `pp250-bob`; this report writes `bob` for readability). `carol` (`pp250-carol`) is used only as a second guest for cross-owner checks. `daniel` is the pre-existing manager guest session account.

**Token owner matters.** A manager token's identity = token owner's role + scopes (`AuthenticateTokenValue`). `isManagerAdmin(user)` for a token is true **only** when the token carries `admin` scope; an admin-owned token with `cluster:r` is still owner-filtered to `admin`. `HasScope` treats `admin` as granting every scope; non-token identities pass every `HasScope` check, so session/role checks are what limit them.

### 1.2 Manager-side status notation (important — several are NOT the v1 JSON envelope)

| Mark | Meaning |
|---|---|
| `200`, `201`, `202` | success (body per endpoint) |
| `401*` | plain-text `Authorization Required` (HTTP 401) written by the listener middleware before routing. **Anonymous requests get this, not `{"error":{"code":"unauthorized"}}`** (manager and node listener behave the same). |
| `403` | v1 JSON envelope, `code:"forbidden"`, message as noted in §4 |
| `403*` | plain-text `Request not allowed` from middleware. This is what **a password guest session gets for every non-GET `/api/*`** request (including `/api/v1/*` and `/api/user`), before the handler's JSON checks run. |
| `403c` | JSON `403 {"error":{"code":"forbidden","message":"cluster access required"}}` — manager listener middleware for a **token without cluster read** on a legacy `/api/*` path (`/api/user*`, `/api/audit*`, etc.; `/api/me` excluded) |
| `403u` | legacy handler plain-text `administrator access required` (`userAdmin`) |
| `403v` | handler JSON `forbidden`, `"administrator role and admin scope required"` (`/api/v1/token*`) |
| `404i` | JSON `{"error":{"code":"instance_not_found",...}}` (typed instance paths) |
| `404r` | JSON `resource_not_found` (proxy, network, datastore, `clusterResourceAllowed` checks; managed VXLAN owner writes) |
| `404n` | JSON `not_found` (environment `"cluster environment not found"`, task, token, etc.) |
| `404N` | JSON `node_not_found` (node registry) |
| `404e` | environment detail/list object-hidden: `not_found`, `"cluster environment not found"` |
| `409` | conflict: `node_has_instances` (DELETE node without force), `task_active` (delete running task), `environment_busy`, `node_disabled` / `node_quarantined` / `node_maintenance` / `node_read_only`, etc. |
| `hide` | object absent from the list (200 with fewer items) |
| `env` | env:rw token gets the normal env-member check; non-member ⇒ `404i` (env tokens) |

Anonymous/unknown-bearer on the manager listener ⇒ `401*`. A **valid token with scopes invalid for that listener** (possible only when manager/node share one token store) ⇒ JSON `403 {"error":{"code":"forbidden","message":"token is not valid on this listener"}}`. Live manager and node-250 have **separate** stores, so cross-plane tokens fail authentication (`401*`) — see §8.

### 1.3 Resource states

Manager ownership is the **manager-local ledger** `cluster/owners.json` for kinds `node`, `instance`, `network`, `datastore`, `template`, `image`, `secret`; environments come from `cluster/environments.json` (`Owner`); `task.User` is the task owner. The node is only consulted for existence (instances are read once) and, for instances, as an owner fallback when the ledger has no record.

| State | Meaning / expected live node-250 realization |
|---|---|
| admin-private | ledger record `owner=admin, public=false`, **or no ledger record** (empty owner normalizes to `admin`). On node-250, **all pre-existing templates/images/secrets/networks/datastores/instances and the `node-250` registry entry are expected to be admin-private** (`owner=admin, public=false`); legacy resources “reported with owner admin and public=false”. |
| admin-public | ledger `owner=admin, public=true` |
| bob-private | ledger `owner=<bob>, public=false` |
| bob-public | ledger `owner=<bob>, public=true` |
| ownerless | no ledger record / empty owner → normalized to `admin` (identical to admin-private) |
| node-250 legacy | no ledger record for that node resource (same as admin-private after normalization) |
| env admin / env bob | `cluster/environments.json` record owner `admin` / `bob` (owner is normalized; no `public` flag for environments) |

Owner must be an existing PolarStar user (else `422 unknown_owner`). `public` is manager-only metadata (the node never sees it). Clearing ownership: instance `PUT .../owner {"owner":""}` clears the record (⇒ ownerless/admin); the generic `PUT /api/v1/cluster/{resource}/{id}/owner` rejects an empty owner with `422 invalid_owner`.

### 1.4 Node-250 capability assumptions (older build)

Node-250's binary is the **local workspace build `0e380c2c-cookie-scope`** (2026-12-17 15:21), not a plain `0e380c2c` build; the build string only identifies the base commit. Its node-side feature set is therefore a snapshot of the uncommitted workspace on Dec 17 15:21, updated from later commits only when node-250 was upgraded (it was **not** upgraded after Dec 17 15:21; 254 was). Practical consequences for the live test:

- Confirmed present (needed by the aggregated reads and top cases): `/api/v1/node/{identity,facts,instances,networks,datastores,templates,images,environments}`, `/api/v1/node/automation/environments*`, `/api/v1/instance/*` (incl. `logs/bootstrap`, `logs/console`, `facts`, `ssh`, `usage`, `snapshots`, `bootstrap/rerun`), `/api/v1/{template,image,secret,environment,task}`, `/api/v1/token/self`, legacy `/api/*`.
- **Likely present, verify:** node topology federation `/api/v1/node/topology/segments*`. The VXLAN node work was already deployed to node-250 in the `0e380c2c-vxlan` / `-vxlan-net` builds (Dec 17 10:31/11:08) and was committed later as part of `e5edf020`; the later `cookie-scope` build is expected to carry it. Probe before treating topology/VXLAN as missing.
- **Expected absent:** node-side multi-provider catalog auth `/api/v1/catalog/auth*` (added to the manager build `0e380c2c-codex-lb` at 16:48 and committed in `e5edf020`, after node-250's last upgrade); manager node-proxy of `/api/v1/catalog/auth*` (admin session) would reach a node 404. Also absent: owner/public metadata in node catalog/env and federation instance owner/labels (`47ec3324`), owner normalization (`1ed0be2b`), and federation `loadInstanceMeta` (`e5858ace`) — all Dec 18 commits. Node-250's node API reports legacy owner values/empty; manager ledger + normalization decide what the API shows.
- Node federation instance owner: manager uses ledger first, then node-reported owner, then normalizes empty to admin. **Expected: pre-existing node-250 instances show owner=admin**; manager-created environment members get ledger records (new manager) so they keep the creating account's owner.
- Node-250 legacy resources expose no manager-meaningful owner/public; expected manager view = admin-private unless the ledger says otherwise.
- Manager functions that reach missing node endpoints surface `502 capability_missing` (or a forwarded node 404), not a permission result — do not count those as authorization failures.

---

## 2. Access gates — cluster reads and writes

Scope of the gate check (`authorizeCluster`):

- `AS` / `AT`: always pass; `AT` also bypasses all owner filters (`isManagerAdmin`).
- `GS`: GET/HEAD pass the gate; **owner/public filter** applies to the returned rows. Non-GET never reaches the handler (`403*`).
- `CR`: GET/HEAD pass; write requires `cluster:rw` ⇒ `403`. Reads are **owner-filtered** (`admin`/public for an admin-owned token) — not global.
- `CRW`: read+write pass; object filters still apply (owner-only for writes; admin-owned for an admin-owned token).
- Resource tokens: each typed handler whitelists its resource scopes; `clusterAccessAllowed` endpoints (nodes, datastores, health, node-tasks) additionally let **any** manager resource token (`catalog:rw`, `image:rw`, `guest:rw`, `network:rw`, `owner-admin`) read.
- `EA`/`EA-B`: `env:rw` reaches only env/member/task endpoints (plus catalog read via `catalog:r`); a bare `env:rw` token (not the group) would not read templates/images/secrets.

### 2.1 Anonymous, admin session, guest session, cluster tokens, admin-scope token

Columns: `A` anonymous · `AS` admin session · `GS` guest session (`daniel`) · `CR` admin-owned cluster:r · `CRW` admin-owned cluster:rw · `AT` admin-owned admin-scope.

| # | Operation | A | AS | GS | CR | CRW | AT |
|---|---|---|---|---|---|---|---|
| R1 | GET `/api/v1/nodes`, `/nodes/node-250`, `/nodes/node-250/facts` | 401* | 200 | 200 / 404N | 200 / 404N | 200 / 404N | 200 |
| R2 | GET `/api/v1/nodes/node-250/token` | 401* | 200 | **200 (no visibility check)** | 200 | 200 | 200 |
| R3 | GET `/api/v1/cluster/instances` | 401* | 200 | 200 (hide) | 200 (hide) | 200 (hide) | 200 |
| R4 | GET `/cluster/instances/{id}`, `/by-name/{name}`, `/{id}/usage`, `/{id}/snapshots`, `/{id}/ssh` | 401* | 200 | 200 / 404i | 200 / 404i | 200 / 404i | 200 |
| R5 | GET `/cluster/networks`, `/{name}` (+ports/leases/stats) | 401* | 200 | 200 (hide) | 200 (hide) | 200 (hide) | 200 |
| R6 | GET `/cluster/datastores`, `/{name}` (+volumes/stats) | 401* | 200 | 200 (hide) | 200 (hide) | 200 (hide) | 200 |
| R7 | GET `/cluster/templates` | 401* | 200 | 200 (hide) | 200 (hide) | 200 (hide) | 200 |
| R8 | GET `/cluster/images` | 401* | 200 | 200 (hide) | 200 (hide) | 200 (hide) | 200 |
| R9 | GET `/cluster/secrets` | 401* | 200 | 200 (hide) | 200 (hide) | 200 (hide) | 200 |
| R10 | GET `/cluster/environments`, `/{name}`, `/{name}/log` | 401* | 200 | 200 / 404e (own only) | list 200 (own only); **detail/log of any env 200** | 200 (any env) | 200 |
| R11 | GET `/cluster/tasks`, `/tasks/{id}` | 401* | 200 | 200 own; other's detail 403 | 200 own; other's detail 403 | 200 own; other's detail 403 | 200 |
| R12 | GET `/cluster/node-tasks` | 401* | 200 | 200 (own task.User) | 200 (own task.User) | 200 (own task.User) | 200 |
| R13 | GET `/cluster/health` | 401* | 200 | 200 (nodes filtered) | 200 (nodes filtered) | 200 (nodes filtered) | 200 |
| W1 | POST `/api/v1/nodes` | 401* | 201 | 403* | 403 | 201 | 201 |
| W2 | PATCH/DELETE `/nodes/{node}`, `/probe`, `/disable`, `/enable`, `/drain`, `/undrain`, `/maintenance`, `/quarantine`, `/release` | 401* | 200 / DELETE 409 | 403* | 403 | 200 / 404N; DELETE 409 | 200 / 409 |
| W3 | POST `/cluster/instances` | 401* | 201 | 403* | 403 | 201 | 201 |
| W4 | POST `/cluster/instances/{id}/action`, DELETE `/{id}`, PUT `/{id}/owner` | 401* | 200 | 403* | 403 | 200 / 404i; PUT owner: own only | 200 |
| W5 | POST `/cluster/networks`; network action, PUT/PATCH, DELETE | 401* | 200 / 201 | 403* | 403 | 200 / 404r | 200 |
| W6 | DELETE `/cluster/datastores/{name}`, `/volumes/{volume}` | 401* | 200 | 403* | 403 | 200 / 404r | 200 |
| W7 | PUT `/cluster/{resource}/{id}/owner?node=node-250` | 401* | 200 | 403* | 403 | 200 / 404n (own only; cannot assign other) | 200 |
| W8 | POST `/cluster/environments`; DELETE/clone/renew `/{name}` | 401* | 202 / 200 | 403* | 403 | 202 / 200 (any env) | 202 / 200 |
| W9 | DELETE `/cluster/tasks/{id}` | 401* | 200 / 409 | 403* | 403 | 200 own / 403 other's; 409 running | 200 / 409 |
| W10 | POST `/cluster/catalog/copy` | 401* | 202 | 403* | 403 | 202 | 202 |

Notes for 2.1:

- **R2 leak**: `NodeToken` does not call `clusterNodeAllowed`; any identity that passes `clusterAccessAllowed` gets node 250's service-token **name/owner/scopes/groups** (never plaintext), even if the node is hidden from that identity in R1. `GET /nodes/node-250` for such an identity is `404N`.
- **W2 node visibility**: `CRW` is non-admin, so `PATCH/DELETE/probe/lifecycle` first check `clusterNodeVisible` — admin-owned `node-250` visible; a **bob-owned private node gives `404N` even to `CRW`**. `AT`/`AS` see all nodes. DELETE without `?force=true` on a node reporting instances = `409 node_has_instances` (safe); `?force=true` unregisters (destructive).
- **W4**: for `CRW`, action/delete on an admin-owned guest is allowed; on a bob-owned **public** guest the typed action/delete is **allowed** (public is not write-protected on typed instance actions — see §6 item 8); on bob-private ⇒ `404i`. `PUT owner` for non-admin tokens: current owner must equal token owner, so `CRW`/`GUE`/`OA` can only keep own ownership, toggle `public`, or (instance owner only) clear to `""`; assigning another user ⇒ `404i` (non-admin) / `403` in `SetResourceOwner`.
- **W5**: network writes are owner-only even for public rows (`404r` for public other-owned). `PUT/PATCH /cluster/networks/{name}` only applies to manager-owned VXLAN records; a plain node network yields `404 not_found`.
- **W6**: datastore/volume delete requires `cluster:rw`/admin **plus** owner match for non-admin tokens. `OA`/resource tokens get `403` at the gate; `CRW` on a bob-owned datastore gets `404r` even when public.
- **W7**: `SetResourceOwner` for `datastore` and `node` requires `cluster:rw` (there is no datastore scope); `OA` gets `403`. For template/secret `CATW`+`OA`; image `IMG`+`OA`; network `NET`+`OA`. Non-admin token must already own the resource and may only assign itself (`owner` must equal user name; else `403 only administrators can assign another owner`); public is togglable. `CRW`/`AT` can assign any existing user.
- **W8**: environments require `env:rw` (or write via `cluster:rw`/admin). `OA` and `catalog:rw`/`image:rw`/`guest:rw`/`network:rw` ⇒ `403`. `CRW` can delete/clone/renew **any** environment (all=true); `EA`/`EA-B` only their own (`404e` otherwise). Creating requires template/image/secret visible to the token owner (owner/public); on node-250 bob `EA-B` cannot use admin-private legacy templates (`404 not_found` from `prepareClusterEnvironment`), admin `EA` can.
- **W9**: task delete needs `cluster:rw` or one of `catalog:rw`/`image:rw`/`guest:rw`/`network:rw` + `task.User == caller`. A bare `env:rw`/`env-automation` token always `403`; `CR` always `403`; other user's task `403 forbidden "task belongs to another user"`; running task `409 task_active`; non-`ct-`/missing `404 not_found`.
- **W10**: copy requires `cluster:rw` or `catalog:rw`; `CR`, `CATR`, `IMG`, `GUE`, `NET`, `EA` ⇒ `403`; `OA`/`CRW`/admin/`AT` ⇒ 202. Source items are selected **owner-only (public excluded)** for non-admin-scope actors; bob `OA-B` copying admin-owned node-250 legacy names silently selects nothing (task finishes `done` with no items). Target/source node must be visible: `hasManagerResourceScope` tokens see all nodes; `CRW` uses node owner/public (admin-owned node-250 visible).
- **R10 detail quirk**: `requestedClusterEnvironment` sets `all=true` for any token when `GET && CanReadCluster`. So `CR`/`CRW` can read **bob-owned** environment detail/log while their environment *list* is owner-filtered. `CRW` can also modify bob's environment.
- **R11**: `clusterTaskVisible` for a token without cluster read and without a resource-write scope (`EA`, `EA-B`) restricts to `item.User == caller && op` starting `cluster.environment.`; `OA`-style tokens see own `item.User` tasks of any op; `CR`/`CRW` see own `item.User` tasks only (`isManagerAdmin` false); `AS`/`AT` see all. Detail of an existing non-visible task = `403 forbidden "task is outside the caller's permissions"` (not 404).
- **R12**: node tasks are `clusterAccessAllowed` (so `EA` ⇒ 403) and then filtered by `clusterResourceVisible(user, task.User)` — owner only, no public. Node task `User` is whatever the node reports (may be `admin`/`token:…`); a token owned by `admin` sees only tasks whose `User == "admin"`. This can hide node tasks from admin-owned tokens while `AS` sees them.
- **GS writes**: every non-GET `/api/*` on the manager listener is stopped by middleware with plain `403 Request not allowed` — not the doc's `administrator or cluster:rw access required` JSON. This includes `/api/v1/cluster/*`, `/api/v1/nodes*`, `/api/v1/token*`, `/api/user*`.

### 2.2 Resource-scoped tokens (admin-owned) and guest-owned tokens

Columns: `CATR` catalog:r · `CATW` catalog:rw · `IMG` image:rw · `GUE` guest:rw · `NET` network:rw · `OA` admin-owned owner-admin · `EA` admin-owned env-automation · `OA-B` bob-owned owner-admin · `EA-B` bob-owned env-automation. All are admin-owned except `-B`; ownership filters use the token owner (admin vs bob).

| # | Operation | CATR | CATW | IMG | GUE | NET | OA | EA | OA-B | EA-B |
|---|---|---|---|---|---|---|---|---|---|---|
| R1 | GET `/nodes*` list/detail/facts | 403 | 200 (all nodes) | 200 (all) | 200 (all) | 200 (all) | 200 (all) | 403 | 200 (all) | 403 |
| R2 | GET `/nodes/node-250/token` | 403 | 200 | 200 | 200 | 200 | 200 | 403 | 200 | 403 |
| R3 | GET `/cluster/instances` | 403 | 403 | 403 | 200 | 403 | 200 | 403 | 200 | 403 |
| R4 | GET instance item / by-name / usage / snapshots / ssh | 403 | 403 | 403 | 200 | 403 | 200 | 200 (env only) | 200 | 200 (env only) |
| R5 | GET `/cluster/networks*` | 403 | 403 | 403 | 403 | 200 | 200 | 403 | 200 | 403 |
| R6 | GET `/cluster/datastores*` | 403 | 200 | 200 | 200 | 200 | 200 | 403 | 200 | 403 |
| R7 | GET `/cluster/templates` | 200 | 200 | 403 | 403 | 403 | 200 | 200 | 200 | 200 |
| R8 | GET `/cluster/images` | 200 | 200 | 200 | 403 | 403 | 200 | 200 | 200 | 200 |
| R9 | GET `/cluster/secrets` | 200 | 200 | 403 | 403 | 403 | 200 | 200 | 200 | 200 |
| R10 | GET `/cluster/environments*` (list/detail/log) | 403 | 403 | 403 | 403 | 403 | 403 | 200 (own) | 403 | 200 (own) |
| R11 | GET `/cluster/tasks*` | 403 | 200 | 200 | 200 | 200 | 200 | 200 (env ops) | 200 | 200 (env ops) |
| R12 | GET `/cluster/node-tasks` | 403 | 200 | 200 | 200 | 200 | 200 | 403 | 200 | 403 |
| R13 | GET `/cluster/health` | 403 | 200 (all nodes) | 200 | 200 | 200 | 200 | 403 | 200 | 403 |
| W1 | POST `/api/v1/nodes` | 403 | 403 | 403 | 403 | 403 | 403 | 403 | 403 | 403 |
| W2 | node PATCH/DELETE/probe/lifecycle | 403 | 403 | 403 | 403 | 403 | 403 | 403 | 403 | 403 |
| W3 | POST `/cluster/instances` | 403 | 403 | 403 | 201 | 403 | 201 | 403 | 201 | 403 |
| W4 | instance action / delete / PUT owner | 403 | 403 | 403 | 200 / 404i | 403 | 200 / 404i | 200 env member; owner 403 | 200 / 404i | 200 env member; owner 403 |
| W5 | network create/action/update/delete | 403 | 403 | 403 | 403 | 200 / 404r | 200 / 404r | 403 | 200 / 404r | 403 |
| W6 | datastore / volume delete | 403 | 403 | 403 | 403 | 403 | 403 | 403 | 403 | 403 |
| W7 | PUT `/cluster/{resource}/{id}/owner` | 403 | own T/S 200; other 404n; image/net/datastore/node 403 | own image 200; other 404n; else 403 | 403 | own net 200; other 404n; else 403 | own T/I/S/N 200; other 404n; datastore/node 403 | 403 | own T/I/S/N 200; other 404n; datastore/node 403 | 403 |
| W8 | env create / delete / clone / renew | 403 | 403 | 403 | 403 | 403 | 403 | 202 / 200 own | 403 | 202 / 200 own |
| W9 | DELETE `/cluster/tasks/{id}` | 403 | 200 own admin | 200 own admin | 200 own admin | 200 own admin | 200 own admin | 403 | 200 own bob | 403 |
| W10 | POST `/cluster/catalog/copy` | 403 | 202 | 403 | 403 | 403 | 202 | 403 | 202 | 403 |

Notes for 2.2:

- **R1**: for any token with a manager resource scope (`CATW`/`IMG`/`GUE`/`NET`/`OA`/`OA-B`), `clusterNodeVisible` short-circuits to **all nodes**, regardless of node owner/public. `CR`/`CRW` do **not** get this and are node-owner-filtered. `CATR`/`EA`/`EA-B` are `403`.
- **R4** for `EA`/`EA-B`: environment-member lookup is enforced on every instance read/write (writes always; reads when the token has no `cluster:r`). GET of a non-member instance ⇒ `404i` (`"environment guest not found"`). A token that combines `env:rw + cluster:r` reads owner-visible global instances (owner/public), but **writes remain env-member-only**.
- **R5/R6/R7**: typed handlers only accept their resource scope (plus cluster read/write). `CATW`/`IMG`/`GUE`/`NET` do **not** read networks/instances/templates implicitly. The only “any manager resource token read” fallback is on `clusterAccessAllowed` endpoints: `R1`, `R2`, `R6`, `R12`, `R13`, plus `W2` gate (write still needs `cluster:rw`).
- **R11/W9**: `CATW`/`IMG`/`GUE`/`NET`/`OA` see/delete their own `task.User` tasks for any op; `EA`/`EA-B` only own `cluster.environment.*` and can never delete tasks.
- **W4 owner**: `EA`/`EA-B` cannot call `PUT .../owner` at all (`403`, needs `guest:rw`). `GUE`/`OA`/`OA-B`: own-only; public other-owned action/delete allowed (typed bug), owner change only self/public/clear (instance) — no transfer to carol.
- **W7**: `CRW` also passes the W7 gate for all kinds, but follows the same ownership restrictions as `CR` (own/public toggle only; cannot assign another owner). `CATW` cannot PUT owner on image/network/datastore/node; `IMG` only image; `NET` only network; `OA` T/I/S/N but not datastore/node.
- **W8**: `EA`/`EA-B` see/create only envs owned by their token owner; `EA-B` create is additionally limited to bob-owned/public templates/images/secrets — node-250 legacy admin-private catalog ⇒ `404 not_found` at create.
- **R10** `EA` list uses manager records only (no node-local envs) and only its owner; `CR`/`CRW` lists aggregate node envs too. `EA`/`EA-B` cannot read environments of the other account (`404e`).

---

## 3. Object visibility and write rules by resource state

Cells are the **object-level** result after the §2 gate passes: `200` visible/readable, `404i`/`404r`/`404n`/`404N` hidden with that code, `env` = only via env membership, `gate` = 403 already at the endpoint gate (see §2). `AS` and `AT` see/write everything (`200`) unless noted. Admin-owned tokens see `admin`-owned + public rows; bob-owned tokens see `bob`-owned + public rows.

### 3.1 Read visibility

| Resource / state | GS (daniel) | CR | CRW | OA (admin) | OA-B | EA (admin) | EA-B |
|---|---|---|---|---|---|---|---|
| node admin-private (node-250, ownerless) | 404N / hide | 200 | 200 | 200 (all nodes) | 200 (all nodes) | gate | gate |
| node admin-public | 200 | 200 | 200 | 200 | 200 | gate | gate |
| node bob-private | hide | 404N | 404N | 200 (all nodes) | 200 (all nodes) | gate | gate |
| node bob-public | 200 | 200 | 200 | 200 | 200 | gate | gate |
| instance admin-private | 404i / hide | 200 | 200 | 200 | 404i | env | env |
| instance admin-public | 200 | 200 | 200 | 200 | 200 | env | env |
| instance bob-private | 404i / hide | 404i / hide | 404i / hide | 404i / hide | 200 | env | env |
| instance bob-public | 200 | 200 | 200 | 200 | 200 | env | env |
| network admin-private | 404r / hide | 200 | 200 | 200 | 404r | gate | gate |
| network admin-public | 200 | 200 | 200 | 200 | 200 | gate | gate |
| network bob-private | 404r / hide | 404r / hide | 404r / hide | 404r / hide | 200 | gate | gate |
| network bob-public | 200 | 200 | 200 | 200 | 200 | gate | gate |
| datastore admin-private | 404r / hide | 200 | 200 | 200* | 404r | gate | gate |
| datastore admin-public | 200 | 200 | 200 | 200* | 200 | gate | gate |
| datastore bob-private | 404r / hide | 404r / hide | 404r / hide | 404r / hide* | 200 | gate | gate |
| datastore bob-public | 200 | 200 | 200 | 200* | 200 | gate | gate |
| template/image/secret admin-private | hide; proxy 404r | 200 (T/I/S) | 200 (T/I/S) | 200 | hide; proxy 404r | 200 (T/S; images list via catalog:r) | hide; proxy 404r |
| template/image/secret admin-public | 200 | 200 | 200 | 200 | 200 | 200 | 200 |
| template/image/secret bob-private | hide; proxy 404r | 404r | 404r | 404r | 200 | 404r | 200 |
| template/image/secret bob-public | 200 | 200 | 200 | 200 | 200 | 200 | 200 |
| environment admin-owned | 404e / hide (unless daniel) | list hide; **detail/log 200** | 200 | gate | gate | 200 | 404e |
| environment bob-owned | 404e / hide | list hide; **detail/log 200** | 200 | gate | gate | 404e | 200 |
| ct task `User=admin` (any op) | hide; detail 403 | 200 | 200 | 200 | hide; detail 403 | 200 only `cluster.environment.*` | hide; detail 403 |
| ct task `User=bob` | hide; detail 403 | hide; detail 403 | hide; detail 403 | hide; detail 403 | 200 any op | hide; detail 403 | 200 only `cluster.environment.*` |
| node task `User=admin` | hide | 200 | 200 | 200 | hide | gate 403 | gate 403 |
| node task `User=bob` | hide | hide | hide | hide | 200 | gate | gate |
| health nodes | filtered like node rows | filtered | filtered | all (resource-token short-circuit) | all | gate | gate |

`*` Datastore rows: `CATW`, `IMG`, `GUE`, `NET` also pass the datastore gate and follow the same owner/public filter (admin-owned tokens see admin/public; bob `OA-B` sees bob/public only). `EA`/`EA-B`/`CATR` never pass the datastore gate.

`legacy node-250` states equal the corresponding admin-private row (no ledger record, owner normalized to admin, public=false). For instances, node-250 pre-existing entries are expected to report owner admin → same as admin-private.

### 3.2 Write rules by resource kind

| Kind | Rule | Hidden/denied result |
|---|---|---|
| instances (typed action/delete) | Allowed if the instance is **visible** (`owner==caller` **or `public`**; `clusterResourceVisibleWithPublic`) and caller has write gate: `AS`/`AT`/`CRW`/`GUE`/`OA`/`OA-B`; env tokens only env members. **Public other-owned typed actions/deletes are allowed (code bug vs “public read-only”)**; use only a disposable `pp250-` guest to verify. | private other-owned: `404i`; env non-member: `404i`; `CR`/`GS`/catalog/image/network tokens: `403` at gate |
| instance owner PUT | `AS`/`AT`: any user, `public` toggle, or `""` to clear (ownerless⇒admin). Other tokens: only current owner; may keep self, toggle public, or clear to `""`; assigning another user returns `404i` (`SetInstanceOwner`) — `CRW` included. `EA`/`EA-B`: `403` (no guest:rw). | hidden: `404i`; unknown owner: `422 unknown_owner`; bad body: `400 invalid_body`; owner too long/control chars: `422 invalid_owner` |
| instances (proxy writes) | Stricter: `clusterResourceAllowed` write requires **owner**, public other-owned ⇒ `404r`; action/delete/owner are write. | `404r`; env proxy: `403` |
| networks | Writes owner-only for every non-admin identity (`CRW` included): public other-owned ⇒ `404r`; `CRW` can write admin-owned. `OA`/`NET` own. `AS`/`AT` any. | `404r`; non-writers `403` |
| datastores | Delete pool/volume requires `CRW`/`AS`/`AT` **and** owner for non-admin (`CRW` admin-owned only; bob-owned public ⇒ `404r`). `OA`/all resource tokens ⇒ `403` (no datastore write scope). | `404r`; gate `403` |
| templates/images/secrets | Only via **proxy**: item write/delete only if owner (public other-owned ⇒ `404r`); collection POST allowed with matching write scope; created resource ledger owner = token owner (or admin session's owner request). No typed writes. | `404r`; missing scope `403` |
| resource owner PUT | See §2.2 W7 and §2.1 W7. `SetResourceOwner`: non-admin cannot assign another owner (`403 forbidden`), must already own the resource (`404 not_found` `"resource not found"`; for the node kind the same `404 not_found`; a missing node is `404 node_not_found`); owner must exist (`422 unknown_owner`), empty owner `422 invalid_owner`; `?node=` required for node resources (`400 ambiguous_node`); datastore/node require `CRW`/admin (`403`). `SetInstanceOwner` (instances) uses `404 instance_not_found` for the ownership check. For remote non-node resources existence is **not** checked (admin can write a ledger entry for a non-existent name — quirk). Managed VXLAN network owner updates use the same `404 not_found` ownership check; network action/delete/update go through `clusterResourceAllowed` and return `404 resource_not_found` when not owned. | as listed |
| environments | create: write gate `env:rw`/`cluster:rw`/admin; owner is always caller; template/image/secret must be owner/public-visible. delete/clone/renew: owner or `CRW`/admin; non-owner env token ⇒ `404e`; `CRW`/admin any; env still `creating`/`deleting` ⇒ `409 environment_busy`; invalid TTL ⇒ `422 invalid_ttl`, invalid project ⇒ `422 invalid_project`, bad name `400 invalid_name`, duplicate `409 already_exists`. | `404e`, `403`, `409`, `422` |
| tasks | delete: gate `CRW` or `catalog:rw`/`image:rw`/`guest:rw`/`network:rw`/admin + `task.User == caller`; other user `403`; running `409 task_active`; missing/non-`ct-` `404 not_found`. `EA`/`EA-B`/`CR` always `403`. | as listed |
| nodes | writes need `CRW`/`AS`/`AT`; non-admin writers additionally need node visibility (`404N` for bob-private nodes). Lifecycle state gates apply on proxy but not on these manager registry writes. DELETE without force on node with instances = `409 node_has_instances`. | `403`, `404N`, `409` |
| catalog auth (`/api/v1/catalog/auth*`) | manager-global, **no owner filter**: read = `catalog:r`/`catalog:rw`, `cluster:r`/`cluster:rw`, `secret:r`/`secret:rw`, `admin`; write/export/test = `catalog:rw`, `cluster:rw`, `secret:rw`, `admin`. `OA`/`OA-B`/`CATW` can read **and write/export** manager-global Codex/DeepSeek credentials; `EA`/`EA-B` read only. | `AS`/`AT` allowed; `CATR`/`CR` read yes write no; `IMG`/`GUE`/`NET` `403`; `GS` `403`; `A` 401* |

### 3.3 Tasks / environments summary (owner-filter quirks)

- `CR`/`CRW` (admin-owned): task list shows **only tasks with `User=admin`** (not bob's), while `AS`/`AT` see all. `CR` can read **any** environment detail/log (even bob's) but list is owner-filtered.
- `EA`/`EA-B`: environments list = manager records of the token owner (node-local envs not aggregated for env-only tokens); task list = only own `cluster.environment.*`; task detail of another user's task = `403`; task delete always `403`; proxy template/secret item GET is allowed owner-visible, image item/proxy collection/env/instance proxy are `403`; proxy `environment` is always `403 use the filtered cluster environment endpoint` for tokens.
- `OA`/`OA-B`: no environment access at all (need `env:rw`); tasks own-user any op; task delete own-user; catalog copy allowed (owner-only sources); nodes/datastores readable, node writes denied.

---

## 4. Proxy matrix (`/api/v1/nodes/{node}/proxy/...`)

Routing/guard order: `GetUser` (anonymous `401*`) → **password guest** ⇒ `403` JSON `"node proxy requires an administrator session or an API token"` (before node lookup) → node lookup (`404 node_not_found`) → node state gates (`409 node_disabled|node_quarantined|node_maintenance`, `503 node_unavailable`, legacy_basic write `409 node_read_only`) → depth header non-empty `409 proxy_loop`; `Upgrade` header `400 unsupported "WebSocket paths have dedicated routes"` → path must be `/api/...` or `/ext/...` (`400 invalid_proxy_path`, `..` rejected) → `proxyOwnerGuard` → credential swap → forward → node 401/403 collapsed to `502 node_auth "node rejected the service token"`; node 5xx → `502 node_error`; other statuses (incl. 404/409/422) forwarded with the node's body (no manager envelope).

`proxyOwnerGuard`:
1. `AS`/`AT` (i.e. `isManagerAdmin`) ⇒ **full proxy** (legacy, v1, unmapped, `/ext/`), no ownership filter.
2. password guests already rejected; any other token:
   - path not mapped to a resource kind (legacy `/api/*`; `/api/v1/task`, `/events`, `/token`, `/audit`, `/user`, `/bridge`, `/catalog/auth*`; federation paths outside the mapped list; all `/ext/*`) ⇒ `403` `"resource ownership is required"`. **A non-admin token cannot proxy legacy `/api/*` at all.**
   - resource-mapped: `/api/v1/template|image|secret|network|datastore|instance|environment[/{id}...]`, `/api/v1/node/{identity,facts}` (node kind), `/api/v1/node/{instances,networks,datastores,templates,images,environments}`. `CATR`/`CATW`/`IMG`/`GUE`/`NET`/`OA`/`EA` map to kinds per `resourceScopesForKind`: instance→`guest:rw`, network→`network:rw`, template/secret→`catalog:r|rw` (write: `catalog:rw`), image→`image:r|rw` (write: `image:rw`), datastore→(no resource scope: only cluster read/write/admin), node→`cluster:r|rw` (only cluster tokens/admin), environment→`env:rw` (then always rejected).
   - `CR`/`CRW`: read (`CR`) / read+write (`CRW`) for any mapped kind; `CR` write ⇒ `403 "the token scope does not allow this <kind> operation"`.
   - `EA`/`EA-B`: read template/secret item (catalog:r); image item `403` (no image scope); everything else `403`.
   - `ref.kind == "environment"` after scope check ⇒ `403 "use the filtered cluster environment endpoint"` (all tokens).
   - path suffix `/owner` ⇒ `403 "token identities cannot change resource ownership through the node proxy"`.
   - collection (`ref.collection`) with **no id**:
     - `GET/HEAD/OPTIONS` ⇒ `403 "use the filtered cluster resource endpoint"` (non-admin tokens cannot read collections through the proxy; use the typed `/api/v1/cluster/*` endpoint).
     - `POST` ⇒ allowed if the token has the kind's write scope and the JSON body's `owner` is empty or equals the caller; otherwise `403 "only administrators can assign another owner"`. A successful create records the manager ledger owner (UUID for instances, name for catalog/network); a **GET collection with `?name=<x>`** is treated as an item and is owner-guarded (quirk).
   - item: `clusterResourceAllowed(kind, node, id, fallback)` — read requires owner **or public**; write requires owner only; hidden ⇒ `404r`.
3. `POST /api/v1/instance/{id}/export` maps to kind instance + `createdKind=image` ⇒ needs both `guest:rw` and `image:rw`; a successful proxy DELETE clears the ledger record.
4. `X-LightStar-Request-Id` is echoed/forwarded; `Idempotency-Key` is forwarded.

| Target | A | GS (password) | Token (non-admin-scope) | AS / AT |
|---|---|---|---|---|
| legacy `/api/*` (e.g. `/proxy/api/instance`, `/proxy/api/user`, `/proxy/api/audit`) | 401* | 403 JSON proxy needs admin/token | **403 `resource ownership is required`** (any kind, incl. `CR`/`CRW`/`OA`/`EA`) | allowed → node service token ⇒ node legacy semantics (200); e.g. `GET /proxy/api/instance` 200, `GET /proxy/api/user` 200 |
| `/api/v1/*` mapped **item** GET | 401* | 403 JSON | allowed per kind/scope + owner/public visibility: `CR`/`CRW` any owner-visible mapped kind (template/image/secret/network/datastore/instance/node; environment is always 403); `CATR`/`CATW` template+secret; `IMG` image; `GUE` instance; `NET` network; `OA` template/image/secret/network/instance (not datastore/node/environment); `EA` template/secret only. Bob-owned tokens see bob/public; public other-owned readable; hidden ⇒ `404r` | 200 (node 404 forwarded) |
| mapped **item** write/action/delete | 401* | 403* (middleware) | `CR` ⇒ 403 scope; `CRW`/`OA` per kind and **owner only** (public other-owned ⇒ `404r`); `GUE` instance owner; `NET` network owner; `CATW` catalog owner; `IMG` image owner; `EA` image/template writes lack write scope or are env-blocked ⇒ 403; `/owner` always 403 for tokens | 200 |
| mapped **collection** GET | 401* | 403 JSON | **403 "use the filtered cluster resource endpoint"** (even `CR`/`CRW`/`OA`); `?name=` becomes item and follows item rules | 200 |
| mapped **collection** POST (create) | 401* | 403* | allowed with kind write scope (`CRW` any mapped non-environment kind; `OA` template/secret/image/network/instance; `CATW` template/secret; `IMG` image/upload/download; `GUE` instance; `NET` network; `EA` none; `CR` none); body `owner` must be empty/self; 201 and ledger owner = token owner. `CR`/`CATR`/`EA` ⇒ 403. | 201 |
| `environment` any method | 401* | 403 JSON | **403 "use the filtered cluster environment endpoint"** (after scope check; `CR`/`CRW`/`EA` who pass scope; `CATW` etc `403` scope) | allowed |
| `/api/v1/instance/{id}/export` | 401* | 403* | needs `guest:rw` **and** `image:rw`; `GUE` alone/`IMG` alone `403`; `OA` allowed owner-visible; `CRW` allowed owner-visible; `CR` `403` (write) | allowed (`0e380c2c` base includes image export; a node 404 is a capability gap) |
| `/ext/*` non-WS | 401* | 403 JSON | 403 resource ownership | allowed, except `Upgrade` ⇒ 400 unsupported |
| `/ext/ws/*` with `Upgrade` | 401* (middleware, before upgrade) | GET passes middleware; dedicated WS route handles | dedicated WS route; `Upgrade` on generic proxy path ⇒ 400 unsupported | dedicated WS route |

Node-250 is `service_token` mode and `ready`, so the state gates are not exercised live unless the team temporarily changes state (avoid). `GET /nodes/node-250/proxy/api/v1/template/<admin-legacy>`: admin `AS`/`AT`/`CR`/`CRW`/`OA` 200; bob `OA-B`/`EA-B` 404r (owner admin private); `EA` 200 (admin-owned token, catalog:r); `CATR` 200 (read; admin-owned); `CATW` 200; `IMG` 403 (scope).

---

## 5. Manager-local APIs, audit, user, token, me, console/WS

### 5.1 Manager-local endpoints

| Identity | `/api/me` | `/api/user*` GET | `/api/user*` non-GET | `/api/user/{name}/token*` | `/api/v1/token` GET/POST/DELETE | `/api/v1/token/self` | `/api/audit*` | `/api/v1/catalog/auth*` | `/api/health` |
|---|---|---|---|---|---|---|---|---|---|
| A | 401* | 401* | 401* | 401* | 401* | 401* | 401* | 401* | 200 |
| AS | 200 | 200 | 200/201 | allowed | 200 / 201 / 200 | 400 `not_a_token` | 200 | 200 read/write | 200 |
| GS | 200 | 403u | 403* | 403 JSON (GET) / 403* (non-GET) | GET 403 JSON; POST/DELETE 403* | 400 `not_a_token` | 403 JSON `administrator access required` | 403 JSON (read) / 403* (write) | 200 |
| CR (admin-owned) | 200 | **200 (bypass)** | **allowed (201 etc.)** | **allowed** | 403v | 200 | **200** | read 200; write 403 | 200 |
| CRW (admin-owned) | 200 | **200 (bypass)** | **allowed** | **allowed** | 403v | 200 | **200** | read+write 200 | 200 |
| AT (admin-owned) | 200 | 200 | allowed | allowed | 200/201/200 | 200 | 200 | read/write 200 | 200 |
| CATR | 200 | 403c | 403c | 403c | 403v | 200 | 403c | read 200; write 403 | 200 |
| CATW | 200 | 403c | 403c | 403c | 403v | 200 | 403c | read+write 200 | 200 |
| IMG | 200 | 403c | 403c | 403c | 403v | 200 | 403c | 403 | 200 |
| GUE | 200 | 403c | 403c | 403c | 403v | 200 | 403c | 403 | 200 |
| NET | 200 | 403c | 403c | 403c | 403v | 200 | 403c | 403 | 200 |
| OA (admin-owned) | 200 | 403c | 403c | 403c | 403v | 200 | 403c | read+write 200 | 200 |
| EA (admin-owned) | 200 | 403c | 403c | 403c | 403v | 200 | 403c | read 200; write 403 | 200 |
| OA-B | 200 | 403c | 403c | 403c | 403v | 200 | 403c | read+write 200 | 200 |
| EA-B | 200 | 403c | 403c | 403c | 403v | 200 | 403c | read 200; write 403 | 200 |
| guest-owned `cluster:r` (contrast) | 200 | 403u (GET) | 403* | 403 JSON (GET) / 403* (non-GET) | GET 403 JSON; non-GET 403* | 200 | 403 JSON `administrator access required` | 403 JSON (no read scope) | 200 |
| node-scoped token (live separate store) | 401* | 401* | 401* | 401* | 401* | 401* | 401* | 401* | 200 |
| manager token presented to node-250 | node: 401* everywhere except `/api/health` 200 | — | — | — | — | — | — | — | — |

Notes:

- **Admin-owned `cluster:r`/`cluster:rw` tokens still have the §10.1 legacy bypass at manager's own `/api/user*`**: middleware lets them through (`CanReadCluster` + `user.Type==admin`), `userAdmin` only checks `user.Type=="admin"`, and `/api/user/{name}/token*` uses `userTokenAdmin` (role only, no admin scope). A `CR` token can `GET /api/user`, create/edit/delete users, list/create/revoke tokens for any user (including minting an `admin`-scope token via `POST /api/user/<user>/token {"scopes":["admin"]}`). This is the highest-impact live finding; test read-only (GET) first, then only `pp250-` temp writes with full cleanup.
- `/api/v1/token*` is the newer path and **does** require `IsAdmin && HasScope(admin)`: `CR`/`CRW`/resource tokens ⇒ `403 forbidden "administrator role and admin scope required"`; guest-owned `admin`-scope token ⇒ `403` (role check); admin-owned `AT` ⇒ allowed. `/api/v1/token/self` needs only a token (any scope) ⇒ 200; sessions/Basic ⇒ `400 not_a_token`.
- `/api/audit*` = admin role + cluster read for tokens: `CR`/`CRW` admin-owned 200 (incl. meta/export); `AT` 200; `CATR`/resource tokens 403c; guest-owned cluster:r 403 JSON; `GS` 403 JSON; `A` 401*. Invalid filter (e.g. `limit=0`, bad `statusClass`, bad date) after auth ⇒ `400 invalid_filter` JSON; `limit>500` clamps; `export` CSV 11 columns; `meta` has users/actions/nodes.
- `GS` GET `/api/user`/`/api/audit` reach the handler (`403u` plain / 403 JSON), but non-GET is intercepted by middleware (`403*`). `/api/v1/token` GET is a handler `403v` (JSON); POST/DELETE by GS are middleware `403*`.
- `/api/me` is excluded from the cluster-read legacy block: every authenticated identity gets 200 (`PublicUser`), including env/session/cross-owner tokens; anonymous gets plain 401*.
- `/api/health` is public (200) on both listeners.
- **Manager has no node `/api/instance` route.** The admin Users page's `/api/instance?format=schema` call on 10011 returns `404` (authenticated) — a UI/route mismatch, not a permission rule; note it in live results.
- `PUT /api/user/{name}/password` is self-only (`actor.Name == name`); guest sessions are blocked by middleware (non-GET), admin sessions/tokens owned by that user can use it with the old password. Not a privilege boundary for the matrix.

### 5.2 Console / WebSocket

`ClusterConsoleAllowed(user,node,id)`:
- `AS`/`AT` (`isManagerAdmin`) ⇒ `CanReadCluster(user)` (true for AS and for admin-scope/`cluster:*` tokens) ⇒ any guest.
- Other tokens: `clusterGuestOwnedBy(user.Name, node, id)` (ledger records + ready env members) OR `clusterInstanceNodeOwner(node,id) == user.Name` (node-reported owner fallback). **No cluster-read requirement** for this branch.
- Password guest: `clusterGuestOwnedBy` (ledger + ready env members) OR node owner fallback. Public does **not** grant console. Token-login session behaves as its token identity.

`ClusterSSHAllowed(user,node,target)`:
- `AS`/`AT` ⇒ any target.
- Other tokens / password guest: target `host:port` must match the SSH bundle of a guest from `clusterOwnedRecords(node, user.Name)` — ledger records with owner==caller, plus ready env members whose guest has **no ledger record**; **no node owner fallback**. Admin-owned token owned by `admin` matches ledger/env records owned `admin`; a pre-existing node-250 admin-owned guest with no ledger/env record cannot be SSH'd by a non-admin-scope admin-owned token, but **can** be console'd via node fallback.

| Identity | `/ui/console?node=node-250&id=<admin guest>` | WebSocket graphics (admin guest) | WebSocket SSH (admin guest's target) |
|---|---|---|---|
| A | 302 → `/ui/login` | 401* before upgrade | 401* before upgrade |
| AS / AT | 200 HTML | 101, opens | 101, opens |
| GS (daniel) | 403 plain `PolarStar console is not assigned to this account` | 101 then immediate close; audit `denied: guest not assigned`, status 403 | same (101+close, audit 403) |
| CR / CRW (admin-owned) | 200 (node owner fallback = admin) | 101, opens | 101 only if ledger/env record owned admin; pre-existing unrecorded → 101+close |
| CATR/CATW/IMG/GUE/NET/OA (admin-owned) | **200** (node owner fallback = admin; no cluster read needed) | 101, opens | own ledger/env records only |
| EA (admin-owned) | **200** (admin-owned guest fallback) | 101, opens | admin ledger/env records only |
| OA-B / EA-B (bob-owned) | 403 (admin-owned) / 200 (bob-owned or node owner bob) | admin-owned: 101+close; bob-owned: opens | bob ledger/env records only |
| GS token-login with owned guest | same as that token's row | same | same |
| env `env:rw` bob token owning its env member | 200 for its env member (code: `clusterOwnedRecords` env fallback) — **contrary to docs §5.6 “env-automation tokens cannot access console/WebSSH”** | 101, opens for its env member | 101 for its env member's SSH target |

- WS routes: `/api/v1/nodes/{node}/proxy/ext/ws/graphics?id=<uuid>` and `.../proxy/ext/ws/proxy/{target}`; WS GET passes the manager middleware as a read. Manager runs `ClusterWS` **before** the generic proxy route; `Upgrade` on the generic `/proxy/...` path returns 400.
- **WS denials happen after the WebSocket handshake**: for an authenticated but non-owner caller the client sees HTTP `101` followed by an immediate close, not JSON `403`. The audit record (manager `service.History`) carries status 403 / result `denied: guest not assigned` (graphics/SSH) or 401 `denied` for anonymous; unknown node 404 audit, dial failure 502, success 101 `opened`. So use WS audit records or a WS client, not curl status, to assert WS permissions.
- WS has **no node lifecycle/visibility gate** (disabled/quarantined/maintenance/legacy node still dialed if owned); `nodeWSURL` always sends `Authorization: Bearer <node.Token>` even for `legacy_basic` nodes (doc §10.2 remains true). On node-250 (service token, ready) this only matters for the audit/design gap.
- `/ui/console` is public in middleware (`Filter`), so anonymous reaches the handler and is redirected 302; `/ui` requires auth (401*/302 login). `/api/v1/nodes/node-250/proxy/ext/ws/graphics` is not public: anonymous ⇒ 401*.
- Node-250 noVNC/WebSSH themselves authenticate the manager's service token on the node; the node cannot see the real caller (doc §10.3). Manager audit has `cluster.console`/`cluster.ssh` with the real user; node audit sees the service token. WS attempts are audited only in the manager history (write audit middleware does not cover WS).

---

## 6. Explicit quirks, known gaps (§10) and docs ↔ code disagreements

Ordered by severity/likelihood of a FAIL being reported. “Doc” = `docs/api-permissions.md` unless noted.

1. **§10.1 — legacy `/api/*` admin-token bypass: split reality.**
   - *Manager proxy:* **fixed** for non-admin tokens. `CR`/`CRW`/`OA`/`EA` get `403 forbidden "resource ownership is required"` on legacy `/api/*`, `/ext/*`, `/api/user`, `/api/audit`, `/api/v1/token`, `/api/v1/task`, unmapped `/api/v1/*`. Only `AS` and tokens with **`admin` scope** proxy legacy. Doc §10.1 (“cluster:r token can proxy read node legacy; cluster:rw write”) is **stale**.
   - *Manager's own legacy user API:* still bypassable. Admin-owned `CR`/`CRW` tokens get `/api/user*` 200/allowed (role check only) and can mint tokens via `/api/user/{name}/token*`, including `admin`-scope tokens. Doc §5.1 says a manager token needs cluster read for user APIs; code only enforces `CanReadCluster` in middleware + `user.Type=="admin"`, so `CR` passes; `/api/v1/token` is correctly stricter. This is the top live risk.
   - *Node side (node-250):* the node middleware still lets any **admin-owned** node token through legacy `/api/*` regardless of scope (`user.Type=="admin"`), including node `/api/user`, `/api/audit`; a low-scope admin-owned node token can call node legacy management. This is node-security's §10.1 case; node-250 at `0e380c2c` still has it. Manager proxy to node legacy is only `AS`/`AT`, but `AT` is admin-equivalent by design.
2. **Admin-scope token owned by a guest is cluster-admin**: `isManagerAdmin` = `HasScope(admin)`, independent of owner role. Only a token with `admin` scope qualifies (owner-admin/cluster/env tokens do not): it bypasses every owner filter, proxy legacy (`GET /proxy/api/instance` 200), env/task filters, node visibility; but `IsAdmin(user)` is false (owner role guest), so `/api/user*`, `/api/v1/token*`, `/api/audit*` are denied (`403`/`403u`). Admin can create such a token (`POST /api/v1/token {"user":"pp250-bob","scopes":["admin"]}`). Expected live: read-only demonstration in top case 5.
3. **§10.2 — WebSocket inconsistencies remain, and are broader in code:** no lifecycle gates, no node visibility check, `legacy_basic` dials with Bearer, denials are post-upgrade close + audit. Also `ClusterConsoleAllowed` does **not** require cluster read for non-admin tokens: *any* admin-owned token (even `catalog:r`/`env:rw`) can console admin-owned guests via the node-owner fallback, and a bob-owned `env:rw`/`owner-admin` token can console/SSH its own env members. Docs §5.6/§6.2 “env-automation tokens cannot access console/WebSSH” / “admin-owned tokens need cluster read” are **not** what code does. SSH does not use the node owner fallback, so admin-owned admin tokens without ledger/env records can console but not SSH pre-existing node-250 guests.
4. **§10.3 — no end-to-end identity assertion**: manager → node always uses the node service token; node audit shows `token:<service-token>` not the real caller; manager audit/request ID correlation is the only link. Node-250's `/api/v1/node/token` shows the service token's scopes (not plaintext). All node-250 writes triggered through manager appear in node audit as the service token.
5. **§10.4 — broad node service token**: `GET /api/v1/nodes/node-250/token` (any identity passing the read gate, **including a password guest**, because `NodeToken` skips node visibility) exposes its name/owner/scopes; node-250's `polarstar-node-r3` carries full `node-service` (node:* + template/image/secret rw). Manager uses it for proxy; node-side legacy bypass makes it admin-equivalent on node-250.
6. **§10.5 — separate user/token stores**: live manager 254 and node-250 are separate stores; manager token on node ⇒ plain `401*` (not 403), node token on manager ⇒ plain `401*`. Cookie names also differ (`polarstar_token` vs `token`; `cookie-scope` fix means manager session cookies are ignored by the node even on a shared host). Embedded/shared-store behavior: token-scope validation per listener ⇒ JSON `403` `"token is not valid on this listener"` for manager-only scopes on the node (or node-only on manager); `admin` scope and `image:r/rw` are accepted on both. Token **creation** rejects the wrong listener's scopes with `422 invalid_token` even in separate deployments (see §8).
7. **§10.6 — guest read-only view: code filters far more than doc.** The doc says only guests/environments are owner-filtered and nodes/health and network/datastore/template/image views remain cluster-wide; code (`47ec3324`) filters **all** owner-capable rows (nodes, instances, networks, datastores, templates, images, secrets, environments, tasks by `User`) for guest sessions and non-admin-scope tokens, including public rows as readable. Live observations match code: password guest `GET /nodes` total 0, node-250 legacy resources absent, only public/daniel-owned rows visible. Node-250's admin-private legacy resources are therefore invisible to `GS` and to bob-owned tokens until assigned/public. The UI mock test that expects 2 nodes in the guest cluster page is stale relative to the code (or relies on public nodes); it is a contract mismatch to note, not a live bug in the API. Exception: `GET /nodes/{node}/token` leaks node service-token metadata to guests.
8. **Public ≠ writable — except typed instance actions.** Networks, datastores, catalog items and proxy writes enforce owner-only for writes; a bob-owned/public resource yields `404r`/`404r` on write to non-owners. But typed instance `action`/`delete` (and snapshots/usage/ssh are reads) use `clusterResourceVisibleWithPublic` with no method check in `clusterGuestReadable`, so any `guest:rw`/`cluster:rw`/`owner-admin` token can act on/delete a **public** guest owned by another account (e.g. `OA-B` on admin-owned public guest ⇒ 200; proxy action on the same guest ⇒ `404r`). This contradicts “public 客户机只读” and the owner matrix test only covers private other-owned. Verify only with a disposable `pp250-` guest (§7 case 14).
9. **§5.5 / §5.4.1 / §6.2 — proxy and copy scopes:** proxy is no longer “admin session or cluster token”; resource-scoped tokens can proxy mapped resource items (owner-visible) and collection creates; `cluster:r`/`cluster:rw` cannot read collections or legacy paths; environment proxy always `403` for tokens; `POST /api/v1/cluster/catalog/copy` also accepts **`catalog:rw`/`owner-admin`** (not only cluster:rw/admin); copy sources are owner-only (public excluded) and bob-owned copies of admin legacy names silently select nothing. `4xx/5xx` mapping in copy: invalid target/source/datastore ⇒ `404 node_not_found` / `422 invalid_datastore` / `409 source_equals_target` before any write.
10. **Datastore ownership without a datastore scope:** datastore reads accept any manager resource token (`clusterAccessAllowed`) and are owner-filtered, but there is **no datastore resource scope** — `DELETE` datastore/volume and `PUT /cluster/datastores/{id}/owner` need `cluster:rw`/admin; `owner-admin` cannot manage datastores at all. Doc §5.4 lists storage delete without describing this gap.
11. **§10.7 — drain is now partially enforced:** environment placement (`validateClusterEnvironmentNode`) and adding nodes to a VXLAN network reject `drain(ing)` with `409 node_not_placeable`; proxy writes, `CreateInstance`/`CreateNetwork` (via `clusterTargetNode`), and catalog copy (`catalogCopyNodeGate`) do **not** check drain. So “drain not enforced” is stale for env/mesh placement but still true for proxy/guest create/copy. No drain test is needed live (state change on shared node).
12. **`cluster:r`/`cluster:rw` are owner-scoped, not global readers** (doc only mentions guest/environment filtering): admin-owned `CR`/`CRW` lists omit bob-owned private rows and hide non-admin nodes; task lists are own-`User` only; environment list owner-only while detail of any record is readable (`GET && CanReadCluster`); node token endpoint is not visibility-filtered. Admin session/`AT` are the only global readers.
13. **`env-automation` / `env:rw`:** environment endpoints require `env:rw` (or cluster read for GET / `cluster:rw` for writes); owner-admin/catalog:rw/image:rw/guest:rw/network:rw get `403`, `env:rw` alone can read/create/delete only own manager envs; `env:rw + cluster:r` widens reads (global owner/public instances, node env aggregation) but **writes stay membership-scoped**; env list for env-only tokens comes from manager records only (no node-local envs). Env log of an env owned by someone else is readable by `CR` (detail `all=true` quirk) but not by `EA`. Environment template/image/secret references require owner/public visibility; bob `EA-B` cannot create from node-250 legacy admin-private templates (`404 not_found`).
14. **Task delete vs task read:** read scopes (`cluster:r`, `env:rw`) do not imply delete; delete needs `cluster:rw` or a resource write scope and `task.User == caller`; `EA` cannot delete; admins (`AS`/`AT`) any. Task detail of an existing non-visible `ct-` task is 403, not 404.
15. **Anonymous response shape:** 401 is plain text from middleware (not the documented v1 envelope). Guest writes are plain-text 403 “Request not allowed” from middleware, while docs/unit tests show the handler JSON (`administrator or cluster:rw access required`) — live must expect plain text for GS writes and JSON for token/AS writes. Legacy `/api/user*` handler errors are plain text (`administrator access required`); `/api/user/{name}/token*` use the v1 JSON envelope (`forbidden`, `administrator access required`); `/api/v1/token*` and `/api/audit*` are JSON.
16. **Manager catalog auth is global, not owner-scoped:** `catalog:rw` (including guest-owned `OA-B`/`CATW`) can read status, **export plaintext credentials** (`GET /api/v1/catalog/auth/export`), and overwrite/clear manager Codex/DeepSeek/codex-lb credentials; `catalog:r`/`EA`/`CR` read only; `IMG`/`GUE`/`NET`/`GS` 403. Doc §3.1 says “owner 为自己的 … Codex 认证”; code has no owner dimension. Node-250 is expected to have no node `/api/v1/catalog/auth*` (that node code was built after its last upgrade), so proxying catalog auth to node-250 by `AS` yields node 404 (or route-not-found); manager's own catalog auth is not affected.
17. **Node-250 build gaps:** node-side catalog-auth routes (`/api/v1/catalog/auth*`) are expected absent from the Dec-17 `0e380c2c-cookie-scope` binary (manager-side catalog auth was added at 16:48 that day and committed later in `e5edf020`), so proxied catalog-auth by an admin session gets a node 404. Node topology federation is likely present (VXLAN build earlier on Dec 17) but must be probed; if absent, VXLAN mesh node segments surface `capability_missing`. Node federation instance owner/labels are absent (47ec3324/e5858ace, Dec 18) → manager's owner fallback for pre-existing node-250 instances is admin; environment members rely on manager ledger records (seeded at manager env creation) or fall back to admin. None of these are permission results.
18. **`/api/v1/nodes/{node}/token` does not apply node visibility** (R2 leak) and **node-token / health / node list disagree**: `GET /nodes` hides bob-private nodes from `CR`/`GS`, while `/nodes/{node}/token` still returns 200 for the same identity; `health` filters nodes like the list; `AS`/`AT`/resource-scoped tokens see all nodes.
19. **`owner-admin` cannot transfer ownership** (non-admin) and cannot clear via generic owner PUT; only self-assignment/public toggle on owned resources (instances additionally allow clearing to `""`). Admin session/`AT` can assign any existing user. Ownerless normalizes to admin; a non-admin token cannot claim an admin/ownerless resource by PUT owner (`404 not_found` for generic resources, `404i` for instances); admin must assign it first.
20. **UI/route mismatch:** admin Users page calls node `/api/instance?format=schema` on manager 10011 → 404 (manager listener has no node routes). Mock guest cluster test expects 2 nodes; live code filters nodes by owner/public. These are frontend/fixture drifts, not API permission behavior.

---

## 7. Top ~15 highest-value live cases (exact requests)

Base vars used below:

```bash
M=https://100.100.5.254:10011
N=https://100.100.5.250:10010
AS_COOKIE='polarstar_token=<admin-manager-session>'     # task board admin session (cookie header value)
DANIEL_COOKIE='polarstar_token=<daniel-guest-session>'   # task board daniel guest session (cookie value)
BOB_JAR=/tmp/pp250-bob.jar; BOBTOK_JAR=/tmp/pp250-bob-tok.jar
# T_CR T_CRW T_ADMIN T_CATR T_CATW T_IMG T_GUE T_NET T_OA T_EA T_OA_BOB T_EA_BOB T_CR_BOB T_ADMIN_BOB
# are the plaintext lst_ values from the setup calls below.
TPL_A='<admin-owned node-250 template name, no ledger record; e.g. 2n>'
INST_A='<admin-owned node-250 guest UUID>'
ENV_ADMIN='<admin-owned cluster environment name>'
TASK_ADMIN='<a ct- task id created by admin>'; TASK_BOB='<a ct- task id created by pp250-bob>'
```

Setup (manager admin session; safe: only `pp250-` test users/tokens; clean up at end):

```bash
# test users (if not already created by api-tester) — guest role
curl -sk -X POST "$M/api/user" -H "Cookie: $AS_COOKIE" -H 'Content-Type: application/json' \
  -d '{"name":"pp250-bob","type":"guest","password":"<known>"}'
# token creation; response is 201, {token:<plaintext>,scopes:[...],groups:[...]}
for spec in \
 'pp250-cr admin ["cluster:r"]' 'pp250-crw admin ["cluster:rw"]' 'pp250-admin admin ["admin"]' \
 'pp250-catr admin ["catalog:r"]' 'pp250-catrw admin ["catalog:rw"]' 'pp250-img admin ["image:rw"]' \
 'pp250-guest admin ["guest:rw"]' 'pp250-net admin ["network:rw"]' 'pp250-oa admin ["owner-admin"]' \
 'pp250-ea admin ["env-automation"]' 'pp250-oa-bob pp250-bob ["owner-admin"]' \
 'pp250-ea-bob pp250-bob ["env-automation"]' 'pp250-cr-bob pp250-bob ["cluster:r"]' \
 'pp250-admin-bob pp250-bob ["admin"]'; do
  set -- $spec; name=$1; user=$2; scopes=$3
  curl -sk -X POST "$M/api/v1/token" -H "Cookie: $AS_COOKIE" -H 'Content-Type: application/json' \
    -d "{\"name\":\"$name\",\"user\":\"$user\",\"scopes\":$scopes}" > /tmp/$name.json
done
# password session for bob: curl -sk -i -c $BOB_JAR -X POST "$M/ui/login" --data-urlencode name=pp250-bob --data-urlencode password=...
# token-login session for bob with pp250-oa-bob (or pp250-catr-bob): 
# curl -sk -i -c $BOBTOK_JAR -X POST "$M/ui/login" --data-urlencode 'token='$T_OA_BOB
```

Cleanup: revoke every `pp250-*` token (`DELETE /api/v1/token/{id}` as admin), delete `pp250-*` temp resources through the manager (`DELETE /proxy/api/v1/secret|template|image/...` as admin), delete temp users (`DELETE /api/user/pp250-bob` revokes their tokens), verify `cluster/owners.json` has no `pp250-` entries.

| # | Prio | Purpose / exact request(s) | Expected | Safety |
|---|---|---|---|---|
| 1 | P0 | **§10.1 manager user bypass** — admin-owned `cluster:r` token: `GET $M/api/user`; `GET $M/api/audit?limit=5`; `GET $M/api/v1/token`; (optional write proof) `POST $M/api/user/pp250-bob/token` body `{"name":"pp250-minted","scopes":["cluster:r"]}` | `/api/user` **200** (bypass, despite no admin scope); `/api/audit` **200**; `/api/v1/token` **403** `forbidden` `"administrator role and admin scope required"`; mint **201** (then revoke; admin can also mint `admin` scope here — do not leave it) | read-only safe; POST only to `pp250-` target and revoke; **highest value** |
| 2 | P0 | **Proxy legacy vs mapped** — `GET $M/api/v1/nodes/node-250/proxy/api/instance` with `$T_CR`; same with `$AS_COOKIE`; `GET .../proxy/api/v1/template` with `$T_CR`; `GET .../proxy/api/v1/template/$TPL_A` with `$T_CR`; same item with `$T_OA_BOB` | CR legacy **403** `forbidden` `"resource ownership is required"`; AS legacy **200**; CR collection **403** `"use the filtered cluster resource endpoint"`; CR item admin-owned **200**; bob item **404** `resource_not_found` | read-only safe |
| 3 | P0 | **Guest session read filter + proxy + writes** — `GET $M/api/v1/nodes` with `$DANIEL_COOKIE`; `GET $M/api/v1/nodes/node-250`; `GET .../node-250/token`; `GET .../node-250/proxy/api/v1/template/$TPL_A`; `POST $M/api/v1/cluster/instances` body `{"node":"node-250","name":"pp250-denied"}`; `POST $M/api/user` body `{"name":"pp250-denied","type":"guest"}` | nodes **200 total 0** (or only daniel/public); node detail **404** `node_not_found`; token endpoint **200** (leak quirk); proxy **403 JSON** `"node proxy requires an administrator session or an API token"`; both POSTs **403 plain `Request not allowed`** (middleware) and create nothing | safe; no state change |
| 4 | P0 | **Password guest vs token-login session** — bob token-login cookie from `$T_OA_BOB`: `GET .../proxy/api/v1/template/$TPL_A`; `GET $M/api/v1/cluster/instances`; compare `$DANIEL_COOKIE` proxy | token session: item **404** `resource_not_found` (bob ≠ owner admin); instances **200** bob/public only (likely 0 for node-250 legacy); password guest proxy **403 JSON**; session behaves as token identity for all endpoints | read-only safe |
| 5 | P0 | **admin-scope token: admin-owned vs guest-owned** — `GET $M/api/user`, `GET $M/api/v1/token`, `GET $M/api/audit?limit=1`, `GET .../proxy/api/instance` with `$T_ADMIN`; same four with `$T_ADMIN_BOB` | `$T_ADMIN`: **200/200/200/200**. `$T_ADMIN_BOB`: `/api/user` **403 plain `administrator access required`**; `/api/v1/token` **403 JSON**; `/api/audit` **403 JSON** `administrator access required`; proxy legacy **200** (admin-scope bypasses owner filter + proxy legacy). Also `GET $M/api/v1/nodes/node-250` with `$T_ADMIN_BOB` **200** | read-only safe; revoke `pp250-admin-bob` after |
| 6 | P0 | **bob owner-admin create + visibility + public read-only** — `POST .../proxy/api/v1/secret` with `$T_OA_BOB` body `{"name":"pp250-oa-bob-key","type":"ssh_deploy_key"}`; `GET $M/api/v1/cluster/secrets?node=node-250&partial=false` with `$T_OA`; `GET .../proxy/api/v1/secret/pp250-oa-bob-key` with `$T_OA`; delete same with `$T_OA`; then `PUT $M/api/v1/cluster/secrets/pp250-oa-bob-key/owner?node=node-250` (admin session) body `{"owner":"pp250-bob","public":true}`; `GET .../proxy/api/v1/secret/pp250-oa-bob-key` with `$T_OA`, with `$DANIEL_COOKIE`; `DELETE .../proxy/api/v1/secret/pp250-oa-bob-key` with `$T_OA`; finally delete as admin | create **201**; before public: bob list sees it, `$T_OA` list hides it, `$T_OA` item **404r**, delete **404r** (not deleted); owner PUT **200**; after public: `$T_OA` list includes it, item **200**, daniel **200**, `$T_OA` DELETE **404r** (public not writable by non-owner), admin DELETE **200**; ledger cleared on delete | temp `pp250-` resource only; safe |
| 7 | P0 | **env-automation isolation** — with `$T_EA_BOB`: `GET $M/api/v1/nodes`; `GET $M/api/v1/cluster/instances`; `GET $M/api/v1/cluster/templates?node=node-250&partial=false`; `GET .../proxy/api/v1/template/$TPL_A`; `GET $M/api/v1/cluster/environments`; `GET $M/api/v1/cluster/environments/$ENV_ADMIN`; `DELETE $M/api/v1/cluster/environments/$ENV_ADMIN`; `GET $M/api/v1/cluster/tasks`. With `$T_EA` (admin-owned): proxy item and proxy collection, proxy image, templates | EA-B: nodes/instances **403**; templates **200** but no admin legacy; proxy item **404r**; env list **200 only bob envs**; admin env detail/delete **404** `not_found` (no deletion); tasks **200 only bob env ops**. EA: nodes **403**; proxy template item admin-owned **200**; collection **403** filtered endpoint; proxy image **403** `"the token scope does not allow this image operation"`; env list **200 admin envs**; templates **200 admin legacy** | env DELETE expected 404; verify `$ENV_ADMIN` is admin-owned first; safe |
| 8 | P0 | **node-250 legacy visibility & node views** — `GET $M/api/v1/cluster/templates?node=node-250&partial=false` with `$T_OA_BOB` and `$T_OA`; `GET $M/api/v1/cluster/templates?node=node-250&partial=false` with `$T_CR`; `GET $M/api/v1/nodes` with `$T_OA_BOB`, `$T_CR`, `$T_CR_BOB`; `GET $M/api/v1/nodes/node-250` with `$T_CR_BOB` | bob OA: **200**, empty of admin private legacy; admin OA: sees admin legacy; CR admin: sees admin/public legacy; node list: OA-B **200 includes node-250** (resource-scope short-circuit), CR admin **200 includes node-250**, CR-B **200 excludes node-250**, CR-B detail **404N**; `GET /nodes/node-250/token` with `$T_CR_BOB` still **200** | read-only safe |
| 9 | P0 | **tasks owner filtering** — `GET $M/api/v1/cluster/tasks` with `$T_CR`, `$T_CRW`, `$T_EA`, `$T_OA`, `$T_OA_BOB`; `GET $M/api/v1/cluster/tasks/$TASK_BOB` with `$T_CR`; `DELETE $M/api/v1/cluster/tasks/$TASK_ADMIN` with `$T_CR`; `DELETE $M/api/v1/cluster/tasks/$TASK_BOB` with `$T_OA` | CR/CRW: own `User=admin` tasks only; `$TASK_BOB` detail **403** `forbidden` `"task is outside the caller's permissions"`; CR delete **403**; OA delete bob task **403** `"task belongs to another user"`; EA admin: only admin `cluster.environment.*`; EA-B: only bob env tasks; OA admin: admin any-op; OA-B: bob any-op | read-only except DELETE of temp tasks; use only `pp250-` tasks and expect 403 for non-owned |
| 10 | P1 | **audit/user/token matrix** — `GET $M/api/audit` with `$T_EA_BOB`, `$T_CR_BOB`, `$DANIEL_COOKIE`, `$AS_COOKIE`; `GET $M/api/user` with `$T_OA`, `$T_CR_BOB`; `GET $M/api/v1/token/self` with `$T_CR`; `GET $M/api/me` with `$T_EA_BOB` and anonymous; `GET $M/api/v1/token` with `$T_CR` | EA-B audit **403c** `cluster access required`; CR-B audit **403** `administrator access required`; daniel audit **403** `administrator access required`; admin **200**; user: OA **403c**, CR-B **403u**; token/self CR **200**; /api/me EA-B **200**, anonymous **401***; /api/v1/token CR **403** `administrator role and admin scope required` | read-only safe |
| 11 | P1 | **scope creation + cross-plane isolation** — `POST $M/api/v1/token` (admin) body `{"name":"pp250-bad-a","scopes":["node:facts:r"]}`; body `{"name":"pp250-bad-b","scopes":["catalog-read"]}`; `POST $N/api/v1/token` (node-250 admin session, see node-security) body `{"name":"pp250n-bad","scopes":["cluster:r"]}`; `GET $N/api/v1/token/self` with `$T_CR`; `GET $M/api/v1/nodes` with a node-250 token | manager: **422** `invalid_token` for `node:facts:r` (“node-only”) and for `catalog-read` (expands to node-only `template:r`/`secret:r`); node: **422** for manager-only `cluster:r`; manager token at node **401***; node token at manager **401*** (separate stores); if shared store: **403** `"token is not valid on this listener"` | safe; token creation only `pp250-` names; cross-plane reads safe |
| 12 | P1 | **node-token leak vs node visibility** — `GET $M/api/v1/nodes/node-250/token` with `$DANIEL_COOKIE`, `$T_OA_BOB`, `$T_EA`, `$T_CR`; `GET $M/api/v1/nodes/node-250/facts` with `$DANIEL_COOKIE`; `GET $M/api/v1/cluster/health` with `$DANIEL_COOKIE`, `$T_OA_BOB` | token: daniel **200**, OA-B **200**, EA **403**, CR **200**; facts: daniel **404** `node_not_found`; health: daniel **200 nodes filtered** (node-250 hidden), OA-B **200 all nodes** (resource-scope short-circuit) | read-only safe |
| 13 | P1 | **owner/public transition reflected in list for CR/GS** — admin session: `POST .../proxy/api/v1/secret` body `{"name":"pp250-pub-key","type":"ssh_deploy_key"}` (creates admin-owned), then `PUT $M/api/v1/cluster/secrets/pp250-pub-key/owner?node=node-250` body `{"owner":"admin","public":true}` (or use instance owner PUT); `GET $M/api/v1/cluster/secrets?node=node-250` with `$T_CR`, `$DANIEL_COOKIE`, `$T_CR_BOB`; then set `{"owner":"pp250-bob","public":false}` and repeat with `$T_OA`, `$T_CR`, `$T_OA_BOB`; cleanup delete as admin | admin-private: CR **sees**, GS hides, OA-B hides; public: GS **sees**, CR **sees**, OA-B **sees**; bob-private: CR hides, OA (admin) hides, OA-B **sees**; note `$T_CR` hides bob-owned private while `$T_OA_BOB` sees it | temp secret only; `PUT owner` changes are reversible by delete; safe |
| 14 | P1 | **public-instance write asymmetry (only with disposable pp250- guest)** — admin session `POST $M/api/v1/cluster/instances` body `{"node":"node-250","name":"pp250-pub-guest","template":"<safe tiny pp250/existing template>","owner":"admin"}` (or use a guest created by the harness); `PUT $M/api/v1/cluster/instances/{uuid}/owner?node=node-250` body `{"owner":"admin","public":true}`; then `POST $M/api/v1/cluster/instances/{uuid}/action` with `$T_OA_BOB` body `{"node":"node-250","action":"start"}`; `POST $M/api/v1/nodes/node-250/proxy/api/v1/instance/{uuid}/action` with `$T_OA_BOB` body `{"action":"start"}`; `PUT $M/api/v1/cluster/instances/{uuid}/owner?node=node-250` with `$T_OA_BOB` body `{"owner":"pp250-bob"}`; `POST .../action` with `$T_CR` body `{"node":"node-250","action":"start"}`; cleanup: admin action `destroy` then `DELETE $M/api/v1/cluster/instances/{uuid}?node=node-250` | typed action as `$T_OA_BOB` **200** (bug: public writable; ensure the disposable guest is shut off before `start`), proxy action **404r** (owner-only, checked before the node), owner transfer **404i**; `$T_OA_BOB` read **200**; `$T_CR` read **200**, action **403** (cluster:r cannot write); confirm no state change on pre-existing guests | **only with disposable `pp250-` guest; otherwise skip** — this is the highest-risk code path but do not touch existing guests |
| 15 | P1 | **console/WS + catalog-auth scope (no writes)** — `GET $M/ui/console?node=node-250&id=$INST_A` with `$DANIEL_COOKIE`, `$T_CR`, `$T_OA_BOB`, `$T_CR_BOB`; `GET $M/api/v1/catalog/auth` with `$T_CATR`, `$T_EA`, `$T_OA`, `$T_IMG`, `$DANIEL_COOKIE`; optional WS denial with `$DANIEL_COOKIE`/`$T_CR_BOB` via a WS client or `curl -i -N -H 'Connection: Upgrade' -H 'Upgrade: websocket' -H 'Sec-WebSocket-Key: ...' -H 'Sec-WebSocket-Version: 13' "$M/api/v1/nodes/node-250/proxy/ext/ws/graphics?id=$INST_A"` | console: daniel **403 plain**, CR (admin-owned, cluster:r) **200** (node owner fallback), OA-B **403** (admin guest), CR-B **403**; catalog/auth: CATR **200**, EA **200**, OA **200**, IMG **403**, daniel **403**; WS denied = **101 then close** (audit 403) not HTTP 403; anonymous WS = **401*** | page GETs safe; WS denial only for non-owner; **do not open an authorized console/SSH session unless needed**; avoid `catalog/auth/export` (plaintext credentials) and any catalog-auth write |
| 16 | P2 | **catalog copy authorization without any write** — `POST $M/api/v1/cluster/catalog/copy` body `{"target":"node-250","groups":[{"source":"node-250","resources":["secrets"]}]}` with `$T_EA`, `$T_CR`, `$T_CATR`, `$T_OA_BOB` (and `$T_CRW` optional) | EA/CR/CATR **403** (no `catalog:rw`); bob OA **409** `source_equals_target` (passes auth + node visibility; no copy); (with `$T_CRW`: same 409 because admin-owned node-250 visible); a nonexistent target would be `404 node_not_found`; do **not** point a copy at node-254 or any non-`pp250-` names | no resources touched; safe |

Additional high-value P0/P1 checks not in the 16 above (fast, read-only): `GET $M/api/v1/nodes/node-250/proxy/api/user` with `$T_OA`/`$T_CR` ⇒ 403 ownership, with `$T_ADMIN`/`$AS_COOKIE` ⇒ 200 (node legacy `/api/user` bypass is only via admin-equivalent proxy; node-side direct bypass is node-security's task); `GET $M/api/v1/nodes/node-250/proxy/api/v1/secret` with `$T_EA` ⇒ 403 collection but `?name=<visible>` ⇒ item semantics; `DELETE $M/api/v1/cluster/datastores/<name>?node=node-250` with `$T_OA` ⇒ 403 (no datastore scope); `DELETE $M/api/v1/nodes/node-250` with `$AS_COOKIE` ⇒ **409 `node_has_instances`** if node reports instances (safe) — do not use `?force=true`; `GET $M/api/v1/nodes/node-250/drain` wrong method ⇒ 405; avoid actual lifecycle POSTs.

---

## 8. Node-250 / cross-layer scope-minting quick reference

`NormalizeScopesForRole(scopes, manager)` at token creation (both `/api/v1/token` and `/api/user/{name}/token`; `user` field selects owner; default when omitted: manager `cluster:r`, node `instance:rw`):

| Requested scopes | Manager (254) | Node-250 |
|---|---|---|
| omitted / empty | 201, `["cluster:r"]` | 201, `["instance:rw"]` |
| `cluster-read` | 201, `["cluster:r"]` | 422 invalid_token (manager-only) |
| `cluster-write` | 201, `["cluster:r","cluster:rw"]` | 422 |
| `cluster:r` / `cluster:rw` | 201 | 422 |
| `env-automation` | 201, `["catalog:r","env:rw"]` | 422 (manager-only) |
| `owner-admin` | 201, `["catalog:rw","image:rw","guest:rw","network:rw"]` | 422 |
| `catalog:r` / `catalog:rw` | 201 | 422 (manager-only) |
| `guest:rw` / `network:rw` / `env:rw` | 201 | 422 |
| `catalog-read` | **422** (`template:r`, `secret:r` are node-only) | 201, expands `template:r,image:r,secret:r` |
| `catalog-write` | **422** | 201, expands `template:rw,image:rw,secret:rw` |
| `node-service` | **422** (node-only scopes) | 201, all `node:*` + template/image/secret rw |
| `node:facts:r`, `node:instances:r/rw`, `node:instances:rw`, `node:networks:*`, `node:datastores:*`, `node:catalog:r`, `node:identity:r` | 422 | 201 |
| `instance:r` / `instance:rw`, `template:r` / `template:rw`, `secret:r` / `secret:rw` | 422 | 201 |
| `image:r` / `image:rw` | 201 (shared) | 201 (shared) |
| `admin` | 201 (accepted both) | 201 (accepted both) |
| unknown scope | 422 `invalid_token` `unknown scope` | 422 `invalid_token` |

Additional token rules: `/api/v1/token` requires admin role + `admin` scope; `/api/user/{name}/token` requires admin role (for token identities, middleware also requires `CanReadCluster`); manager `admin`-owned `cluster:r`/`cluster:rw` satisfy that, guest-owned `cluster:r` fails role, resource-only tokens fail middleware (`403c`). The `scopes` response is expanded; `groups` lists complete presets (`owner-admin`, `env-automation`, `cluster-read`, ...). `user` must exist (`422 unknown_user`); token names match `^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$`; `expires` accepts Go duration or RFC3339 (`400 invalid_expires`). Token `self` returns id/name/owner/scopes/groups/expiry; list/delete are admin-only.

Node listener side: `/api/v1/token/self` requires a token identity (session/Basic ⇒ 400 not_a_token); node `/api/v1/token` is role+scope guarded like the manager; legacy node `/api/user*` remains role-only for admin **sessions** and admin-owned tokens (see §10.1 node-side). The existing manager-registered node-250 service token is `polarstar-node-r3` (full `node-service`); its plaintext is never sent to the manager API, but `/api/v1/nodes/node-250/token` returns its metadata to any reader (guest included).

---

## 9. Cleanup checklist for the live run

- Revoke every `pp250-*` manager token with the admin session (`DELETE /api/v1/token/{id}`); an admin-owned `cluster:r` token gets `403` there (role+admin-scope required), so do not use it for cleanup.
- Delete `pp250-*` users (also revokes their tokens) and any `pp250-n` node tokens created on node-250.
- Delete all `pp250-*` temp node-250 resources via manager admin proxy (secret/image/template/network) and temp guests/environments; do not leave public/owner ledger entries for `pp250-*`.
- Verify `GET /api/v1/cluster/{instances,networks,datastores,templates,images,secrets}?node=node-250&partial=false` and `/api/v1/cluster/environments` as admin contain no `pp250-` rows, and `GET /api/v1/token` contains no `pp250-` names.
- Never mutate `node-250`/`node-254` registry entries or pre-existing resources; avoid all writes to node-254; avoid lifecycle/network-action/datastore deletes except on disposable `pp250-` items.

---

## 10. Open questions to resolve from live results (would indicate code/doc drift beyond this file)

1. Does `GET /api/v1/nodes/node-250` as `GS` return 404 while `GET /api/v1/nodes/node-250/token` returns 200 (expected leak)? Confirm and report as a finding.
2. Does `OA-B` typed `action` on an admin-owned **public** guest return 200 while proxy action returns 404? (Requires disposable guest; expected bug.)
3. Which `GS` resources are actually visible on the live hosts? Lead saw nodes 0, instances 0, templates 2 (node-254 public), images 0, networks 2, datastores 2, secrets 2, environments 0, tasks empty. This implies public/owned ledger/node metadata on node-254 and/or public nodes; node-250 legacy admin-private rows are hidden as predicted. Determine the 2 visible datastores/networks owners (`public` metadata from node-254 vs ledger) if the team needs a complete ownership inventory.
4. Node-250 `0e380c2c-cookie-scope` capability probes: `/api/v1/node/topology/segments` (likely present from the Dec-17 VXLAN build) and `/api/v1/catalog/auth` (expected absent). Record which one is true; adjust §1.4/topology notes accordingly.
5. Confirm `cluster:r` admin-owned token can still mint a token via legacy `POST /api/user/<user>/token` (expected 201) and whether `CR` can create/modify normal users via `/api/user` (expected yes). This is the main security finding to escalate to the Lead.
6. Manager admin Users page `/api/instance?format=schema` 404 on 10011 — record as UI/route bug (no manager endpoint); do not treat as permission failure.
