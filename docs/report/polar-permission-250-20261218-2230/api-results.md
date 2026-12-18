# PolarStar manager permission model — live API E2E results (node-250 via manager 254)

- Generated: 2026-12-18T15:00:54Z (started 2026-12-18T14:56:33Z)
- Manager: `https://100.100.5.254:10011` (health: 2.1.0 / f8375ff2)
- Node under test: `https://100.100.5.250:10010` (node-250; reads via manager proxy)
- Run prefix: `pp250-5acb2d`; temporary users: `pp250-5acb2d-bob`, `pp250-5acb2d-carol`, `pp250-5acb2d-admin`
- Harness: `api-permission-test.py` (Python 3 stdlib; token plaintexts/passwords redacted)

## Summary

- **PASS: 410** / **FAIL: 6** / SKIP: 0 (total 416 cases)
- Flagged findings (security/docs-drift/environment): 22
- Cleanup status: **clean_with_node_metadata_residual**

## Deviations (FAIL cases, actual vs expected)

| id | area | actor | request | expected | actual | basis |
|---|---|---|---|---|---|---|
| D39 | secret | bob_oa | GET `/api/v1/nodes/node-250/proxy/api/v1/secret?name=pp250-5acb2d-secret` | 200 owner-visible only (own secret); admin-private secrets must be absent | HTTP 200 | matrix §4 quirk + §3.1 owner/public read rule; expected only owner-visible rows |
| D40 | secret | bob_cr | GET `/api/v1/nodes/node-250/proxy/api/v1/secret?name=pp250-5acb2d-secret` | 200 owner-visible only; admin-private secrets must be absent | HTTP 200 | matrix §4 quirk + §3.1 |
| E37 | template | bob_oa | GET `/api/v1/nodes/node-250/proxy/api/v1/template?name=pp250-5acb2d-tpl` | 200 owner-visible only (own template); admin-private templates must be absent | HTTP 200 | matrix §4 quirk + §3.1 owner/public read rule |
| E38 | template | bob_cr | GET `/api/v1/nodes/node-250/proxy/api/v1/template?name=pp250-5acb2d-tpl` | 200 owner-visible only; admin-private templates must be absent | HTTP 200 | matrix §4 quirk + §3.1 |
| F2 | instance | admin | GET `/api/v1/cluster/instances/2b21f1de-9b2b-4038-a5b9-8f2275e2118a?node=node-250` | 200 lifecycle=ephemeral and expiresAt present (ttl honored) | HTTP 200 | docs §4.3 lifecycle/TTL contract (node-250 is older than manager) |
| F58 | instance | bob_oa | GET `/api/v1/nodes/node-250/proxy/api/v1/instance?name=pp250-5acb2d-guest` | 200 owner-visible only (own guest); pre-existing admin guests must be absent | HTTP 200 | matrix §4 quirk + §3.1 owner/public read rule |

### D39 — QUERY-NAME LEAK: bob owner-admin GET proxy /api/v1/secret?name=<own> returns admin secrets

- Actor: `bob_oa`
- Request: `GET /api/v1/nodes/node-250/proxy/api/v1/secret?name=pp250-5acb2d-secret`
- Expected: 200 owner-visible only (own secret); admin-private secrets must be absent
- Basis: matrix §4 quirk + §3.1 owner/public read rule; expected only owner-visible rows
- Actual: HTTP 200 (content-type `application/json`, Cache-Control `no-store`)
- Observed: `{"names": ["daniel", "go", "pp250-5acb2d-secret"]}`
- Classification: security / high — proxyOwnerGuard treats a collection GET with ?name=<own> as an owner-visible item, but the node's collection handler ignores ?name= and returns the full list. Bob sees admin-private secret names (daniel, go) the typed filtered endpoint hides. Read-only leak.
- Response excerpt:
```
{"items":[{"id":"92f44fea85bdece8","name":"daniel","type":"ssh_public_key","publicKey":"ssh-rsa AAAAB3NzaC1yc2EAAAABIwAAAQEAz09YjjZgFmMGElZvhHwRl3j15vMlF/tAIDHxMksxOUf5u3NRB4p328CWbxw5FwCcZT0cykpRexwJnFgXhokAtL4tSpGc5KIDOe6nHUJn+1TRVJvuFp4TY/l/eflo+0kNRH2D5MtlHeDLJ5P5opQZuKx3Gz0OmyYHbLgXJpDODNePHXGdshy4d4zal+paO+O3is9nqKyjjNfpnr+LKVo6ovxrI8h71W8at0hQNGtSoOCcrc+JMdqppD0WpbTvqe8PVaaoKlQhK8Q0AT3hQWujJ8I0YiQKA2Idl1iojaLIRYx4Cud8ypHNzaRblyzomZ3BAXQDBz5QK85QwLDqTrwEdQ== daniel-pc@easystack.cn","fingerprint":"SHA256:j6u8DaKw2py3cX8Wtp3LOPfXOoKjp9+KaSIypCB5GdM","createdAt":"2026-12-15T01:50:56Z"},{"id":"c359a56f8ba24909","name":"go","type":"ssh_deploy_key","publicKey":"ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAINDuucRjqnA+f5jdE+YTBMTvEBnvXva5RsWC3UL7GoxT lightstar-go","fingerprint":"SHA256:74kAha1aQdedZuu49hxgbLbDxYEdENb7gSWsVEHgHSU","createdAt":"2026-12-15T01:50:56Z"},{"id":"078687afc0318c3a","name":... <truncated 285 chars>
```

### D40 — bob cluster:r token proxy /api/v1/secret?name=<own> also leaks admin secret names

- Actor: `bob_cr`
- Request: `GET /api/v1/nodes/node-250/proxy/api/v1/secret?name=pp250-5acb2d-secret`
- Expected: 200 owner-visible only; admin-private secrets must be absent
- Basis: matrix §4 quirk + §3.1
- Actual: HTTP 200 (content-type `application/json`, Cache-Control `no-store`)
- Observed: `{"names": ["daniel", "go", "pp250-5acb2d-secret"]}`
- Classification: security / high — Same ?name= collection bypass for a cluster:r token (read access to a mapped kind).
- Response excerpt:
```
{"items":[{"id":"92f44fea85bdece8","name":"daniel","type":"ssh_public_key","publicKey":"ssh-rsa AAAAB3NzaC1yc2EAAAABIwAAAQEAz09YjjZgFmMGElZvhHwRl3j15vMlF/tAIDHxMksxOUf5u3NRB4p328CWbxw5FwCcZT0cykpRexwJnFgXhokAtL4tSpGc5KIDOe6nHUJn+1TRVJvuFp4TY/l/eflo+0kNRH2D5MtlHeDLJ5P5opQZuKx3Gz0OmyYHbLgXJpDODNePHXGdshy4d4zal+paO+O3is9nqKyjjNfpnr+LKVo6ovxrI8h71W8at0hQNGtSoOCcrc+JMdqppD0WpbTvqe8PVaaoKlQhK8Q0AT3hQWujJ8I0YiQKA2Idl1iojaLIRYx4Cud8ypHNzaRblyzomZ3BAXQDBz5QK85QwLDqTrwEdQ== daniel-pc@easystack.cn","fingerprint":"SHA256:j6u8DaKw2py3cX8Wtp3LOPfXOoKjp9+KaSIypCB5GdM","createdAt":"2026-12-15T01:50:56Z"},{"id":"c359a56f8ba24909","name":"go","type":"ssh_deploy_key","publicKey":"ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAINDuucRjqnA+f5jdE+YTBMTvEBnvXva5RsWC3UL7GoxT lightstar-go","fingerprint":"SHA256:74kAha1aQdedZuu49hxgbLbDxYEdENb7gSWsVEHgHSU","createdAt":"2026-12-15T01:50:56Z"},{"id":"078687afc0318c3a","name":... <truncated 285 chars>
```

### E37 — QUERY-NAME LEAK: bob owner-admin GET proxy /api/v1/template?name=<own> returns admin templates

- Actor: `bob_oa`
- Request: `GET /api/v1/nodes/node-250/proxy/api/v1/template?name=pp250-5acb2d-tpl`
- Expected: 200 owner-visible only (own template); admin-private templates must be absent
- Basis: matrix §4 quirk + §3.1 owner/public read rule
- Actual: HTTP 200 (content-type `application/json`, Cache-Control `no-store`)
- Observed: `{"names": ["2n", "es9", "pp250-5acb2d-tpl", "u4c8g"]}`
- Classification: security / high — ?name=<own> passes proxyOwnerGuard as an item, then the node list handler ignores ?name= and returns all templates: bob sees admin-private 2n/es9/u4c8g. Same root cause as the secret and instance leaks.
- Response excerpt:
```
{"items":[{"name":"2n","version":"v1","image":"jammy","arch":"x86_64","osFamily":"linux","defaultUser":"root","defaultCpu":2,"defaultMem":2048,"interfaces":[{"domain":{"uuid":"","name":"","title":"","description":"","autostart":false},"ipaddr":"","address":"","network":"","source":"virbr0","hostDev":"","model":"virtio","device":"","addrType":"","addrSlot":"","addrDomain":"","addrBus":"","addrFunc":""},{"domain":{"uuid":"","name":"","title":"","description":"","autostart":false},"ipaddr":"","address":"","network":"","source":"br-vxlan","hostDev":"","model":"virtio","device":"","addrType":"","addrSlot":"","addrDomain":"","addrBus":"","addrFunc":""}],"protected":false,"createdAt":"2026-12-14T03:05:21Z"},{"name":"es9","version":"v1","image":"escore","arch":"x86_64","osFamily":"centos","defaultUser":"root","defaultCpu":4,"defaultMem":4096,"minDisk":"20GiB","interfaces":[{"domain":{"uuid":"","... <truncated 1228 chars>
```

### E38 — QUERY-NAME LEAK: bob cluster:r GET /api/v1/template?name=<own> returns admin templates

- Actor: `bob_cr`
- Request: `GET /api/v1/nodes/node-250/proxy/api/v1/template?name=pp250-5acb2d-tpl`
- Expected: 200 owner-visible only; admin-private templates must be absent
- Basis: matrix §4 quirk + §3.1
- Actual: HTTP 200 (content-type `application/json`, Cache-Control `no-store`)
- Observed: `{"names": ["2n", "es9", "pp250-5acb2d-tpl", "u4c8g"]}`
- Classification: security / high — Same ?name= collection bypass with a cluster:r token.
- Response excerpt:
```
{"items":[{"name":"2n","version":"v1","image":"jammy","arch":"x86_64","osFamily":"linux","defaultUser":"root","defaultCpu":2,"defaultMem":2048,"interfaces":[{"domain":{"uuid":"","name":"","title":"","description":"","autostart":false},"ipaddr":"","address":"","network":"","source":"virbr0","hostDev":"","model":"virtio","device":"","addrType":"","addrSlot":"","addrDomain":"","addrBus":"","addrFunc":""},{"domain":{"uuid":"","name":"","title":"","description":"","autostart":false},"ipaddr":"","address":"","network":"","source":"br-vxlan","hostDev":"","model":"virtio","device":"","addrType":"","addrSlot":"","addrDomain":"","addrBus":"","addrFunc":""}],"protected":false,"createdAt":"2026-12-14T03:05:21Z"},{"name":"es9","version":"v1","image":"escore","arch":"x86_64","osFamily":"centos","defaultUser":"root","defaultCpu":4,"defaultMem":4096,"minDisk":"20GiB","interfaces":[{"domain":{"uuid":"","... <truncated 1228 chars>
```

### F2 — Create persisted lifecycle=ephemeral and expiresAt (ttl=15m) per docs

- Actor: `admin`
- Request: `GET /api/v1/cluster/instances/2b21f1de-9b2b-4038-a5b9-8f2275e2118a?node=node-250`
- Expected: 200 lifecycle=ephemeral and expiresAt present (ttl honored)
- Basis: docs §4.3 lifecycle/TTL contract (node-250 is older than manager)
- Actual: HTTP 200 (content-type `application/json`, Cache-Control `no-store`)
- Classification: environment / medium — node-250 (build 0e380c2c-cookie-scope, older than manager f8375ff2) ignores lifecycle/ttl on create: the guest has no TTL. Cleanup must be manual and the harness destroys+deletes the guest explicitly.
- Response excerpt:
```
{"node":"node-250","uuid":"2b21f1de-9b2b-4038-a5b9-8f2275e2118a","name":"pp250-5acb2d-guest","title":"No title for domain: pp250-5acb2d-guest","description":"No description for domain: pp250-5acb2d-guest","state":"shutoff","autostart":false,"arch":"x86_64","type":"kvm","cpuMode":"host-passthrough","maxCpu":1,"maxMem":524288,"memory":524288,"disks":[{"domain":{"uuid":"2b21f1de-9b2b-4038-a5b9-8f2275e2118a","name":"pp250-5acb2d-guest","title":"","description":"","autostart":false},"name":"/lightstar/datastore/01/pp250-5acb2d-guest/disk-0-71v563c1.img","size":"","format":"qcow2","source":"/lightstar/datastore/01/pp250-5acb2d-guest/disk-0-71v563c1.img","device":"vda","kind":"disk","bus":"virtio","addrType":"pci","addrSlot":"01","addrDomain":"0000","addrBus":"01","addrFunc":"0","addrCtl":"","addrTgt":"","addrUnit":"","volume":{"pool":"","name":"","type":"file","capacity":2361393152,"allocation... <truncated 1729 chars>
```

### F58 — QUERY-NAME LEAK: bob owner-admin GET proxy /api/v1/instance?name=<own guest> returns admin guests

- Actor: `bob_oa`
- Request: `GET /api/v1/nodes/node-250/proxy/api/v1/instance?name=pp250-5acb2d-guest`
- Expected: 200 owner-visible only (own guest); pre-existing admin guests must be absent
- Basis: matrix §4 quirk + §3.1 owner/public read rule
- Actual: HTTP 200 (content-type `application/json`, Cache-Control `no-store`)
- Observed: `{"names": ["lt-cli-env-1213132530", "openlan-arm64-0cidljqo", "pp250-5acb2d-guest", "ub01", "ub02"]}`
- Classification: security / high — ?name=<own guest> passes the proxy guard as an item, then node legacy /api/v1/instance ignores ?name= and returns all guests; bob sees every pre-existing admin guest name/owner.
- Response excerpt:
```
{"metadata":{"total":5,"size":5,"offset":0},"items":[{"uuid":"1e36975c-9cd2-4cd9-bd93-7a99a41adf21","name":"lt-cli-env-1213132530","title":"No title for domain: lt-cli-env-1213132530","description":"No description for domain: lt-cli-env-1213132530","state":"running","autostart":true,"arch":"x86_64","type":"kvm","cpuMode":"custom","maxCpu":1,"maxMem":524288,"memory":524288,"cpuTime":5219700,"disks":[{"domain":{"uuid":"1e36975c-9cd2-4cd9-bd93-7a99a41adf21","name":"lt-cli-env-1213132530","title":"","description":"","autostart":false},"name":"/lightstar/datastore/01/lt-cli-env-1213132530/disk-0-yz5npaho.img","size":"","format":"qcow2","source":"/lightstar/datastore/01/lt-cli-env-1213132530/disk-0-yz5npaho.img","device":"vda","kind":"disk","bus":"virtio","addrType":"pci","addrSlot":"01","addrDomain":"0000","addrBus":"01","addrFunc":"0","addrCtl":"","addrTgt":"","addrUnit":"","volume":{"pool":... <truncated 14740 chars>
```

## Findings and surprising behaviors (including PASS cases)

These are code-consistent behaviors that contradict docs, or security-relevant behaviors worth review. FAIL-case findings also appear above.

| id | severity | type | actor | title | note |
|---|---|---|---|---|---|
| B28 | high | security | padmin_cr | P0 gap: admin-role cluster:r token mints admin-scope token via /api/user/{name}/token | An admin-role token with only cluster:r can mint an admin-scope token for any user via /api/user/{name}/token; /api/v1/token correctly requires the admin scope. |
| C48 | high | security | bob_admin | Admin-scope guest-owned token sees all instances (global read) | Admin scope on a guest-owned token bypasses all owner filters: /api/v1/nodes and cluster instance lists expose admin-owned resources; /api/user, /api/v1/token and /api/audit still deny because owner role is guest. |
| D39 | high | security | bob_oa | QUERY-NAME LEAK: bob owner-admin GET proxy /api/v1/secret?name=<own> returns admin secrets | proxyOwnerGuard treats a collection GET with ?name=<own> as an owner-visible item, but the node's collection handler ignores ?name= and returns the full list. Bob sees admin-private secret names (daniel, go) the typed filtered endpoint hides. Read-only leak. |
| D40 | high | security | bob_cr | bob cluster:r token proxy /api/v1/secret?name=<own> also leaks admin secret names | Same ?name= collection bypass for a cluster:r token (read access to a mapped kind). |
| E37 | high | security | bob_oa | QUERY-NAME LEAK: bob owner-admin GET proxy /api/v1/template?name=<own> returns admin templates | ?name=<own> passes proxyOwnerGuard as an item, then the node list handler ignores ?name= and returns all templates: bob sees admin-private 2n/es9/u4c8g. Same root cause as the secret and instance leaks. |
| E38 | high | security | bob_cr | QUERY-NAME LEAK: bob cluster:r GET /api/v1/template?name=<own> returns admin templates | Same ?name= collection bypass with a cluster:r token. |
| F39 | high | security | carol_oa | PUBLIC-GUEST WRITE: owner-admin carol typed action suspend on bob's public guest | Typed instance action/delete use clusterResourceVisibleWithPublic without a write-owner check: carol (owner-admin, guest:rw) can suspend bob's public guest. Proxy action correctly denies (owner-only). |
| F58 | high | security | bob_oa | QUERY-NAME LEAK: bob owner-admin GET proxy /api/v1/instance?name=<own guest> returns admin guests | ?name=<own guest> passes the proxy guard as an item, then node legacy /api/v1/instance ignores ?name= and returns all guests; bob sees every pre-existing admin guest name/owner. |
| J17 | high | security | bob_admin | Guest-owned admin-scope token can proxy legacy /api/instance | Admin scope owned by a guest is manager-admin-equivalent for resources and proxy: it can read node legacy /api/instance and all owner-private resources. Owner role guest still blocks /api/user, /api/v1/token, /api/audit. |
| J22 | high | security | bob_minted_admin | P0 CHAIN: token minted via cluster:r token can proxy legacy /api/instance | End-to-end escalation: temp-admin cluster:r token --POST /api/user/bob/token scopes=admin--> guest-owned admin-scope token (B28) --proxy legacy--> node legacy /api/instance 200. The token cannot read /api/user or /api/v1/token (role guest) but is manager-admin-equivalent for cluster resources and legacy node proxy. |
| C6 | medium | docs-drift | carol_sess | Password guest session sees no nodes (owner-filtered) | docs §10.6 says guest nodes/health views stay cluster-wide, but live guest session sees 0 nodes because node owner=admin is private; node-254 is public only for some resource kinds, not nodes. |
| C29 | medium | security | bob_cr | bob cluster:r env detail of admin-managed env is readable (list/detail inconsistency) | cluster:r token gets 404 on node-250 node-local envs (not manager records) but 200 on admin-managed node-254 records; list is owner-filtered while GET detail/log uses all=true for any cluster reader. Read-only disclosure; no mutation. |
| C51 | medium | security | carol_sess | Password guest GET node-250/token leaks node service-token metadata | NodeToken skips clusterNodeAllowed: a password guest hidden from /api/v1/nodes/node-250 (404) can still read the node service token's name/owner/scopes (not the plaintext). |
| F2 | medium | environment | admin | Create persisted lifecycle=ephemeral and expiresAt (ttl=15m) per docs | node-250 (build 0e380c2c-cookie-scope, older than manager f8375ff2) ignores lifecycle/ttl on create: the guest has no TTL. Cleanup must be manual and the harness destroys+deletes the guest explicitly. |
| F9 | medium | docs-drift | bob_crw | bob cluster:rw token sees own guest only (owner filter still applies) | cluster:rw tokens are owner-scoped in list/detail/proxy: they do not read or write other owners' private resources, despite the docs matrix suggesting cluster:rw is a global read/write token. |
| G5 | medium | security | carol_sess | Guest GET node-250/token leaks node service token scopes | Same NodeToken visibility exception; repeats C51 to document the guest-session test block. |
| K24 | medium | security | bob_crw | bob cluster:rw token proxy POST duplicate admin template 2n is rejected by node (409, no mutation) | Collection POST does not check ownership of an existing same-name resource before forwarding; node create rejects duplicates with 409. Create/upload endpoints that overwrite by name should be reviewed separately (image/upload, secret/import not exercised). |
| C2 | low | behavior | bob_oa | owner-admin bob sees both nodes (resource-scope short-circuit) | Any token with a manager resource scope (catalog:rw/image:rw/guest:rw/network:rw) sees all nodes regardless of node owner/public. |
| C3 | low | docs-drift | bob_cr | bob cluster:r token sees no nodes (owner-filtered) | docs matrix says cluster:r tokens can read nodes, but node visibility is owner/public-filtered; a bob-owned cluster:r token sees none of the admin-owned nodes. |
| C52 | low | security | bob_cr | bob cluster:r GET node-250/token returns node token metadata despite hidden node | Same NodeToken visibility exception for a cluster:r token whose /api/v1/nodes list is empty. |
| D29 | low | docs-drift | carol_enva | env-automation token (carol) can read public secret public-key via proxy | env-automation token proxy is not universally 403: catalog:r allows proxy GET of owner-visible/public template or secret items. Read-only; equals typed catalog access. |
| M11 | low | docs-drift | daniel | daniel token-login session reads manager catalog auth status (catalog scopes apply) | Matrix §7 case 15 predicted daniel 403 on /api/v1/catalog/auth; live daniel token-login session carries catalog:r/catalog:rw (and cluster:r), so requireScope allows 200. Password guest session is the one that gets 403. |

## Cleanup evidence

Status: **clean_with_node_metadata_residual**

### Cleanup steps

| step | detail |
|---|---|
| guest | `{"status": "already absent", "uuid": "2b21f1de-9b2b-4038-a5b9-8f2275e2118a"}` |
| tpl.delete_without_force | `{"status": 409, "body": "{\"error\":{\"code\":\"in_use\",\"message\":\"template is used by guest pp250-5acb2d-guest\"}}\n", "note": "node templateInUse still sees deleted guest metadata"}` |
| tpl.delete | `{"name": "pp250-5acb2d-tpl", "status": 200, "body": "{\"message\":\"deleted\"}"}` |
| tpl2 | `{"status": "already absent", "name": "pp250-5acb2d-tpl2"}` |
| token.revoke | `{"label": "bob_oa", "name": "pp250-5acb2d-bob-oa", "user": "pp250-5acb2d-bob", "status": 200, "body": "{\"message\":\"revoked\"}"}` |
| token.revoke | `{"label": "carol_oa", "name": "pp250-5acb2d-carol-oa", "user": "pp250-5acb2d-carol", "status": 200, "body": "{\"message\":\"revoked\"}"}` |
| token.revoke | `{"label": "carol_enva", "name": "pp250-5acb2d-carol-enva", "user": "pp250-5acb2d-carol", "status": 200, "body": "{\"message\":\"revoked\"}"}` |
| token.revoke | `{"label": "carol_env", "name": "pp250-5acb2d-carol-env", "user": "pp250-5acb2d-carol", "status": 200, "body": "{\"message\":\"revoked\"}"}` |
| token.revoke | `{"label": "bob_cr", "name": "pp250-5acb2d-bob-cr", "user": "pp250-5acb2d-bob", "status": 200, "body": "{\"message\":\"revoked\"}"}` |
| token.revoke | `{"label": "bob_crw", "name": "pp250-5acb2d-bob-crw", "user": "pp250-5acb2d-bob", "status": 200, "body": "{\"message\":\"revoked\"}"}` |
| token.revoke | `{"label": "padmin_admin", "name": "pp250-5acb2d-padmin-admin", "user": "pp250-5acb2d-admin", "status": 200, "body": "{\"message\":\"revoked\"}"}` |
| token.revoke | `{"label": "padmin_cr", "name": "pp250-5acb2d-padmin-cr", "user": "pp250-5acb2d-admin", "status": 200, "body": "{\"message\":\"revoked\"}"}` |
| token.revoke | `{"label": "padmin_cat", "name": "pp250-5acb2d-padmin-cat", "user": "pp250-5acb2d-admin", "status": 200, "body": "{\"message\":\"revoked\"}"}` |
| token.revoke | `{"label": "bob_def", "name": "pp250-5acb2d-bob-def", "user": "pp250-5acb2d-bob", "status": 200, "body": "{\"message\":\"revoked\"}"}` |
| token.revoke | `{"label": "bob_def2", "name": "pp250-5acb2d-bob-def2", "user": "pp250-5acb2d-bob", "status": 200, "body": "{\"message\":\"revoked\"}"}` |
| token.revoke | `{"label": "bob_def3", "name": "pp250-5acb2d-bob-def3", "user": "pp250-5acb2d-bob", "status": 200, "body": "{\"message\":\"revoked\"}"}` |
| token.revoke | `{"label": "bob_minted_admin", "name": "pp250-5acb2d-bob-minted-admin", "user": "pp250-5acb2d-bob", "status": 200, "body": "{\"message\":\"revoked\"}"}` |
| token.revoke | `{"label": "bob_admin", "name": "pp250-5acb2d-bob-admin", "user": "pp250-5acb2d-bob", "status": 200, "body": "{\"message\":\"revoked\"}"}` |
| token.revoke | `{"label": "bob_child", "name": "pp250-5acb2d-bob-child", "user": "pp250-5acb2d-bob", "status": 200, "body": "{\"message\":\"revoked\"}"}` |
| token.revoke | `{"label": "bob_revoke", "name": "pp250-5acb2d-bob-revoke", "user": "pp250-5acb2d-bob", "status": 404, "body": "{\"error\":{\"code\":\"not_found\",\"message\":\"token not found\"}}\n"}` |
| user.delete | `{"key": "bob", "name": "pp250-5acb2d-bob", "status": 200, "body": "{\"code\":0,\"message\":\"success\"}"}` |
| user.delete | `{"key": "carol", "name": "pp250-5acb2d-carol", "status": 200, "body": "{\"code\":0,\"message\":\"success\"}"}` |
| user.delete | `{"key": "admin", "name": "pp250-5acb2d-admin", "status": 200, "body": "{\"code\":0,\"message\":\"success\"}"}` |

### Verification after cleanup

```json
{
 "users_remaining_with_prefix": [],
 "tokens_remaining_with_prefix": [],
 "cluster_instances_with_prefix": [],
 "cluster_templates_with_prefix": [],
 "cluster_images_with_prefix": [],
 "cluster_secrets_with_prefix": [],
 "cluster_networks_with_prefix": [],
 "cluster_datastores_with_prefix": [],
 "cluster_environments_with_prefix": [],
 "node250_proxy_instances_with_prefix": [],
 "node250_proxy_templates_with_prefix": [],
 "node250_proxy_secrets_with_prefix": [],
 "pre_existing_node250_missing": {
  "instances": [],
  "templates": [],
  "secrets": []
 },
 "pre_existing_node250_now": {
  "instances": [
   "lt-cli-env-1213132530",
   "openlan-arm64-0cidljqo",
   "ub01",
   "ub02"
  ],
  "templates": [
   "2n",
   "es9",
   "u4c8g"
  ],
  "secrets": [
   "daniel",
   "go"
  ]
 },
 "node254_with_prefix": {
  "instances": [],
  "templates": [],
  "images": [],
  "secrets": [],
  "networks": [],
  "datastores": [],
  "environments": []
 },
 "owners_json_entries_with_prefix_or_guest": {
  "ssh_error": "Command '['ssh', '-o', 'BatchMode=yes', '-o', 'ConnectTimeout=8', 'root@100.100.5.254', 'cat /opt/polarstar/conf/cluster/owners.json']' timed out after 20 seconds"
 },
 "node_instances_json_entries_with_prefix": [
  {
   "name": "pp250-5acb2d-guest",
   "uuid": null,
   "owner": "pp250-5acb2d-bob",
   "labels": {
    "lightstar.io/template": "pp250-5acb2d-tpl",
    "pp250": "pp250-5acb2d"
   }
  }
 ],
 "ssh": {
  "owners_json": {
   "error": "Command '['ssh', '-o', 'BatchMode=yes', '-o', 'ConnectTimeout=8', 'root@100.100.5.254', 'cat /opt/polarstar/conf/cluster/owners.json']' timed out after 20 seconds"
  },
  "node_instances_json": {
   "source": "root@100.100.5.250:/opt/lightstar/conf/instances.json",
   "prefixHits": 1,
   "note": "federation DELETE leaves automation metadata on node-250 build 0e380c2c; entry is not visible to instance lists"
  }
 },
 "final_scan": {
  "when": "2026-12-18T15:08Z",
  "manager_users": [
   "admin",
   "daniel"
  ],
  "manager_tokens": [
   {
    "name": "tt",
    "user": "daniel"
   },
   {
    "name": "cc",
    "user": "daniel"
   }
  ],
  "manager_users_with_pp250": [],
  "manager_tokens_with_pp250": [],
  "owners_json_pp250_entries": [],
  "owners_json_source": "root@100.100.5.254:/opt/polarstar/conf/cluster/owners.json",
  "node250_api_instances": [
   "lt-cli-env-1213132530",
   "openlan-arm64-0cidljqo",
   "ub01",
   "ub02"
  ],
  "node250_api_templates": [
   "2n",
   "es9",
   "u4c8g"
  ],
  "node250_api_secrets": [
   "daniel",
   "go"
  ],
  "node250_instances_json_pp250_entries": [
   {
    "name": "pp250-2764ac-guest",
    "owner": "pp250-2764ac-bob",
    "labels": {
     "lightstar.io/template": "pp250-2764ac-tpl",
     "pp250": "pp250-2764ac"
    }
   },
   {
    "name": "pp250-5acb2d-guest",
    "owner": "pp250-5acb2d-bob",
    "labels": {
     "lightstar.io/template": "pp250-5acb2d-tpl",
     "pp250": "pp250-5acb2d"
    }
   },
   {
    "name": "pp250-f5a84a-guest",
    "owner": "pp250-f5a84a-bob",
    "labels": {
     "lightstar.io/template": "pp250-f5a84a-tpl",
     "pp250": "pp250-f5a84a"
    }
   }
  ],
  "node250_instances_json_source": "root@100.100.5.250:/opt/lightstar/conf/instances.json",
  "note": "pp250-probe1-guest (manual probe) and pp250-retest-* were fully removed; the listed three entries are stale automation metadata for deleted guests from the harness runs (two main runs + one aborted run). They are not visible in any instance list."
 }
}
```

### Residual / follow-up

- **node-250 /opt/lightstar/conf/instances.json stale automation metadata (3 entries)**: `[{"name": "pp250-2764ac-guest", "owner": "pp250-2764ac-bob", "labels": {"lightstar.io/template": "pp250-2764ac-tpl", "pp250": "pp250-2764ac"}}, {"name": "pp250-5acb2d-guest", "owner": "pp250-5acb2d-bob", "labels": {"lightstar.io/template": "pp250-5acb2d-tpl", "pp250": "pp250-5acb2d"}}, {"name": "pp250-f5a84a-guest", "owner": "pp250-f5a84a-bob", "labels": {"lightstar.io/template": "pp250-f5a84a-tpl", "pp250": "pp250-f5a84a"}}]` — node-250 federation DELETE removes the libvirt guest and disks but does not drop instances.json metadata; there is no API to delete metadata after the domain is gone (AccessInstance 404s, label reclaim matches only live domains, metadata is in-memory so a file edit would not take effect without restarting the node).

## Full case table

| id | area | title | actor | request | expected | actual | result |
|---|---|---|---|---|---|---|---|
| A1 | setup | Manager health reports 2.1.0 / f8375ff2 | anon | `GET /api/health` | 200 version=2.1.0 commit=f8375ff2 | 200 | PASS |
| A2 | setup | Admin session /api/me is admin | admin | `GET /api/me` | 200 type=admin | 200 | PASS |
| A3 | setup | Create temporary manager guest user pp250-5acb2d-bob | admin | `POST /api/user` | 200 {code:0,message:success} | 200 | PASS |
| A4 | setup | Create temporary manager guest user pp250-5acb2d-carol | admin | `POST /api/user` | 200 {code:0,message:success} | 200 | PASS |
| A5 | setup | Create temporary manager admin user pp250-5acb2d-admin | admin | `POST /api/user` | 200 {code:0,message:success} | 200 | PASS |
| A6 | setup | Anonymous /api/me is 401 plain | anon | `GET /api/me` | 401 plain-text Authorization Required | 401 | PASS |
| A7 | setup | Existing daniel token-login session /api/me | daniel | `GET /api/me` | 200 guest daniel with token scopes/groups | 200 | PASS |
| A8 | setup | Password login for pp250-5acb2d-bob | anon | `POST /ui/login` | 301 + Set-Cookie polarstar_token=<session> | 301 | PASS |
| A9 | setup | bob password session /api/me | bob_sess | `GET /api/me` | 200 guest bob; no scopes/groups (password session) | 200 | PASS |
| A10 | setup | Password login for pp250-5acb2d-carol | anon | `POST /ui/login` | 301 + Set-Cookie polarstar_token=<session> | 301 | PASS |
| A11 | setup | carol password session /api/me | carol_sess | `GET /api/me` | 200 guest carol; no scopes/groups | 200 | PASS |
| A12 | setup | Password login for pp250-5acb2d-admin | anon | `POST /ui/login` | 301 + Set-Cookie polarstar_token=<session> | 301 | PASS |
| A13 | setup | Temporary admin user session /api/me | padmin_sess | `GET /api/me` | 200 admin | 200 | PASS |
| B1 | tokens | owner-admin group expands for bob | admin | `POST /api/v1/token` | 201 scopes=[catalog:rw,image:rw,guest:rw,network:rw] groups=[owner-admin] | 201 | PASS |
| B2 | tokens | owner-admin group expands for carol | admin | `POST /api/v1/token` | 201 scopes=[catalog:rw,image:rw,guest:rw,network:rw] groups=[owner-admin] | 201 | PASS |
| B3 | tokens | env-automation group expands | admin | `POST /api/v1/token` | 201 scopes=[catalog:r,env:rw] groups=[env-automation] | 201 | PASS |
| B4 | tokens | env:rw alone (no group) | admin | `POST /api/v1/token` | 201 scopes=[env:rw] groups=[] | 201 | PASS |
| B5 | tokens | cluster-read group expands | admin | `POST /api/v1/token` | 201 scopes=[cluster:r] groups=[cluster-read] | 201 | PASS |
| B6 | tokens | cluster-write group expands | admin | `POST /api/v1/token` | 201 scopes=[cluster:r,cluster:rw] groups=[cluster-read,cluster-write] | 201 | PASS |
| B7 | tokens | Temporary admin user creates admin-scope token (default owner self) | padmin_sess | `POST /api/v1/token` | 201 owner=temp-admin scopes=[admin] groups=[] | 201 | PASS |
| B8 | tokens | Temporary admin user creates cluster:r token | padmin_sess | `POST /api/v1/token` | 201 owner=temp-admin scopes=[cluster:r] groups=[cluster-read] | 201 | PASS |
| B9 | tokens | Temporary admin user creates catalog:r token | padmin_sess | `POST /api/v1/token` | 201 owner=temp-admin scopes=[catalog:r] groups=[] | 201 | PASS |
| B10 | tokens | Omitted scopes default to cluster:r | admin | `POST /api/v1/token` | 201 scopes=[cluster:r] groups=[cluster-read] | 201 | PASS |
| B11 | tokens | Empty scopes default to cluster:r | admin | `POST /api/v1/token` | 201 scopes=[cluster:r] groups=[cluster-read] | 201 | PASS |
| B12 | tokens | Node-only scope instance:rw rejected on manager | admin | `POST /api/v1/token` | 422 invalid_token (node-only) | 422 | PASS |
| B13 | tokens | Node-only scope node:facts:r rejected on manager | admin | `POST /api/v1/token` | 422 invalid_token (node-only) | 422 | PASS |
| B14 | tokens | catalog-read preset rejected on manager (node-only scopes) | admin | `POST /api/v1/token` | 422 invalid_token (node-only template/secret r) | 422 | PASS |
| B15 | tokens | Unknown scope rejected | admin | `POST /api/v1/token` | 422 invalid_token (unknown scope) | 422 | PASS |
| B16 | tokens | Unknown token owner rejected | admin | `POST /api/v1/token` | 422 unknown_user | 422 | PASS |
| B17 | tokens | owner-admin token cannot list tokens | bob_oa | `GET /api/v1/token` | 403 JSON forbidden: administrator role and admin scope required | 403 | PASS |
| B18 | tokens | owner-admin token cannot create tokens | bob_oa | `POST /api/v1/token` | 403 JSON forbidden | 403 | PASS |
| B19 | tokens | owner-admin token cannot revoke tokens | bob_oa | `DELETE /api/v1/token/48fbdb1ac1d0c987` | 403 JSON forbidden; target token untouched | 403 | PASS |
| B20 | tokens | Token self describes owner-admin token | bob_oa | `GET /api/v1/token/self` | 200 id/name/user/scopes/groups/expires | 200 | PASS |
| B21 | tokens | Token self for bob cluster:r token | bob_cr | `GET /api/v1/token/self` | 200 scopes=[cluster:r] groups=[cluster-read] | 200 | PASS |
| B22 | tokens | Token self with admin session is 400 not_a_token | admin | `GET /api/v1/token/self` | 400 not_a_token | 400 | PASS |
| B23 | tokens | Token self anonymous is 401 | anon | `GET /api/v1/token/self` | 401 plain Authorization Required | 401 | PASS |
| B24 | tokens | Per-user token endpoint rejects node-only scope | admin | `POST /api/user/pp250-5acb2d-bob/token` | 422 invalid_token (node-only) | 422 | PASS |
| B25 | tokens | Per-user token endpoint defaults to cluster:r | admin | `POST /api/user/pp250-5acb2d-bob/token` | 201 owner=bob scopes=[cluster:r] groups=[cluster-read] | 201 | PASS |
| B26 | tokens | Token list for bob contains owned tokens and no plaintext | admin | `GET /api/v1/token?user=pp250-5acb2d-bob` | 200 items owner=bob; no plaintext; groups present | 200 | PASS |
| B27 | tokens | Per-user token list for bob | admin | `GET /api/user/pp250-5acb2d-bob/token` | 200 item metadata only | 200 | PASS |
| B28 | tokens | P0 gap: admin-role cluster:r token mints admin-scope token via /api/user/{name}/token | padmin_cr | `POST /api/user/pp250-5acb2d-bob/token` | 201: cluster:r admin-role token can mint admin-scope token (gap) | 201 | PASS |
| B29 | tokens | Minted admin-scope token self shows admin scope | bob_minted_admin | `GET /api/v1/token/self` | 200 scopes=[admin] owner=bob | 200 | PASS |
| B30 | tokens | Admin session creates guest-owned admin-scope token | admin | `POST /api/v1/token` | 201 scopes=[admin] owner=bob | 201 | PASS |
| B31 | tokens | Guest-owned admin-scope token self | bob_admin | `GET /api/v1/token/self` | 200 scopes=[admin] | 200 | PASS |
| B32 | tokens | Admin-scope token can create a token owned by another user | padmin_admin | `POST /api/v1/token` | 201 user=bob scopes=[cluster:r] groups=[cluster-read] | 201 | PASS |
| B33 | tokens | Create revoke-me token | admin | `POST /api/v1/token` | 201 | 201 | PASS |
| B34 | tokens | Revoke-me token authenticates before revocation | bob_revoke | `GET /api/me` | 200 | 200 | PASS |
| B35 | tokens | Admin revokes token by id | admin | `DELETE /api/v1/token/f8934dce979e858f` | 200 {message:revoked} | 200 | PASS |
| B36 | tokens | Revoked token is rejected by /api/me | bob_revoke | `GET /api/me` | 401 plain Authorization Required | 401 | PASS |
| B37 | tokens | Revoked token is rejected by token/self | bob_revoke | `GET /api/v1/token/self` | 401 | 401 | PASS |
| B38 | tokens | Non-admin token cannot delete a token | bob_oa | `DELETE /api/v1/token/48fbdb1ac1d0c987` | 403 JSON forbidden | 403 | PASS |
| C1 | visibility | Admin sees both registered nodes | admin | `GET /api/v1/nodes` | 200 includes node-250,node-254 | 200 | PASS |
| C2 | visibility | owner-admin bob sees both nodes (resource-scope short-circuit) | bob_oa | `GET /api/v1/nodes` | 200 includes node-250,node-254 | 200 | PASS |
| C3 | visibility | bob cluster:r token sees no nodes (owner-filtered) | bob_cr | `GET /api/v1/nodes` | 200 items=[] (no owner-visible nodes) | 200 | PASS |
| C4 | visibility | Temp-admin cluster:r token sees no nodes (owner filter applies to admin role too) | padmin_cr | `GET /api/v1/nodes` | 200 items=[] (node owner admin != temp admin; no admin scope) | 200 | PASS |
| C5 | visibility | Temp-admin admin-scope token sees both nodes | padmin_admin | `GET /api/v1/nodes` | 200 includes node-250,node-254 | 200 | PASS |
| C6 | visibility | Password guest session sees no nodes (owner-filtered) | carol_sess | `GET /api/v1/nodes` | 200 items=[] (no owner-visible nodes) | 200 | PASS |
| C7 | visibility | env-automation token cannot list nodes | carol_enva | `GET /api/v1/nodes` | 403 forbidden: cluster:r or cluster:rw scope required | 403 | PASS |
| C8 | visibility | env-automation token cannot list instances | carol_enva | `GET /api/v1/cluster/instances?limit=500` | 403 forbidden: guest:rw or cluster:r or cluster:rw scope required | 403 | PASS |
| C9 | visibility | env-automation token templates: only public/own, no node-250 admin-private legacy | carol_enva | `GET /api/v1/cluster/templates?limit=500` | 200 no node-250 admin-private templates | 200 | PASS |
| C10 | visibility | env-automation token images: no node-250 admin-private images | carol_enva | `GET /api/v1/cluster/images?limit=500` | 200 excludes node-250:jammy,node-250:escore | 200 | PASS |
| C11 | visibility | env-automation token secrets: no node-250 admin-private secrets | carol_enva | `GET /api/v1/cluster/secrets?limit=500` | 200 excludes node-250 admin-private secrets | 200 | PASS |
| C12 | visibility | env-automation token cannot list networks | carol_enva | `GET /api/v1/cluster/networks?limit=500` | 403 forbidden: network:rw or cluster:r or cluster:rw scope required | 403 | PASS |
| C13 | visibility | env:rw-only token cannot list datastores | carol_env | `GET /api/v1/cluster/datastores?limit=500` | 403 forbidden: cluster:r or cluster:rw scope required | 403 | PASS |
| C14 | visibility | env-automation token environments: own manager records only (none) | carol_enva | `GET /api/v1/cluster/environments?limit=500` | 200 excludes node-250 environments | 200 | PASS |
| C15 | visibility | env-automation token tasks: only own env tasks (none) | carol_enva | `GET /api/v1/cluster/tasks` | 200 only user=carol tasks (empty) | 200 | PASS |
| C16 | visibility | owner-admin bob templates: admin-private node-250 legacy hidden | bob_oa | `GET /api/v1/cluster/templates?limit=500` | 200 excludes node-250 admin-private templates | 200 | PASS |
| C17 | visibility | owner-admin bob images: admin-private node-250 images hidden | bob_oa | `GET /api/v1/cluster/images?limit=500` | 200 excludes node-250:jammy,node-250:escore | 200 | PASS |
| C18 | visibility | owner-admin bob secrets: admin-private node-250 secrets hidden | bob_oa | `GET /api/v1/cluster/secrets?limit=500` | 200 excludes node-250 admin-private secrets | 200 | PASS |
| C19 | visibility | owner-admin bob networks: admin-private node-250 networks hidden | bob_oa | `GET /api/v1/cluster/networks?limit=500` | 200 excludes node-250:default,node-250:private | 200 | PASS |
| C20 | visibility | owner-admin bob datastores: public node-250 datastore visible | bob_oa | `GET /api/v1/cluster/datastores?limit=500` | 200 includes node-250:datastore@01 (public) | 200 | PASS |
| C21 | visibility | owner-admin bob environments: 403 (needs env:rw or cluster read) | bob_oa | `GET /api/v1/cluster/environments?limit=500` | 403 forbidden: env:rw or cluster:r or cluster:rw scope required | 403 | PASS |
| C22 | visibility | owner-admin bob instances: no pre-existing admin guests | bob_oa | `GET /api/v1/cluster/instances?limit=500` | 200 excludes node-250 pre-existing guests | 200 | PASS |
| C23 | visibility | owner-admin bob health sees both nodes | bob_oa | `GET /api/v1/cluster/health` | 200 nodes include node-250,node-254 | 200 | PASS |
| C24 | visibility | Password guest health sees no nodes | carol_sess | `GET /api/v1/cluster/health` | 200 nodes=[] | 200 | PASS |
| C25 | visibility | bob cluster:r templates: only own/public | bob_cr | `GET /api/v1/cluster/templates?limit=500` | 200 excludes node-250 admin-private templates | 200 | PASS |
| C26 | visibility | bob cluster:r instances: no pre-existing admin guests | bob_cr | `GET /api/v1/cluster/instances?limit=500` | 200 excludes node-250 pre-existing guests | 200 | PASS |
| C27 | visibility | bob cluster:r secrets: no admin-private node-250 secrets | bob_cr | `GET /api/v1/cluster/secrets?limit=500` | 200 excludes node-250 admin-private secrets | 200 | PASS |
| C28 | visibility | bob cluster:r env list hides admin-managed envs | bob_cr | `GET /api/v1/cluster/environments?limit=500` | 200 excludes admin-managed environments | 200 | PASS |
| C29 | visibility | bob cluster:r env detail of admin-managed env is readable (list/detail inconsistency) | bob_cr | `GET /api/v1/cluster/environments/openlan-r3` | 200 readable despite owner=admin; list hid it | 200 | PASS |
| C30 | visibility | owner-admin carol templates: bob-owned private resources absent | carol_oa | `GET /api/v1/cluster/templates?limit=500` | 200 only public/own (no node-250 admin-private) | 200 | PASS |
| C31 | visibility | owner-admin carol secrets: no admin-private node-250 secrets | carol_oa | `GET /api/v1/cluster/secrets?limit=500` | 200 excludes node-250 admin-private secrets | 200 | PASS |
| C32 | visibility | owner-admin carol instances: no pre-existing admin guests | carol_oa | `GET /api/v1/cluster/instances?limit=500` | 200 excludes node-250 pre-existing guests | 200 | PASS |
| C33 | visibility | daniel token-login session sees nodes via resource scopes | daniel | `GET /api/v1/nodes` | 200 includes node-250,node-254 | 200 | PASS |
| C34 | visibility | daniel session templates: no node-250 admin-private legacy | daniel | `GET /api/v1/cluster/templates?limit=500` | 200 excludes node-250 admin-private templates | 200 | PASS |
| C35 | visibility | daniel session instances: own/public only, no node-250 pre-existing guests | daniel | `GET /api/v1/cluster/instances?limit=500` | 200 excludes node-250 admin-private guests | 200 | PASS |
| C36 | visibility | daniel session secrets: no admin-private node-250 secrets | daniel | `GET /api/v1/cluster/secrets?limit=500` | 200 excludes node-250 admin-private secrets | 200 | PASS |
| C37 | visibility | Password guest session templates: public/own only | carol_sess | `GET /api/v1/cluster/templates?limit=500` | 200 excludes node-250 admin-private templates | 200 | PASS |
| C38 | visibility | Password guest session instances: public/own only | carol_sess | `GET /api/v1/cluster/instances?limit=500` | 200 excludes node-250 admin-private guests | 200 | PASS |
| C39 | visibility | Password guest session environments: admin environments hidden | carol_sess | `GET /api/v1/cluster/environments?limit=500` | 200 excludes admin environments | 200 | PASS |
| C40 | visibility | Password guest session secrets: admin-private node-250 secrets hidden | carol_sess | `GET /api/v1/cluster/secrets?limit=500` | 200 excludes node-250 admin-private secrets | 200 | PASS |
| C41 | visibility | Password guest session networks: admin-private node-250 networks hidden | carol_sess | `GET /api/v1/cluster/networks?limit=500` | 200 excludes node-250:default,node-250:private | 200 | PASS |
| C42 | visibility | Password guest session datastores: public datastore visible | carol_sess | `GET /api/v1/cluster/datastores?limit=500` | 200 includes node-250:datastore@01 (public) | 200 | PASS |
| C43 | visibility | Password guest session tasks: none | carol_sess | `GET /api/v1/cluster/tasks` | 200 items=[] | 200 | PASS |
| C44 | visibility | Admin sees node-250 admin-private templates | admin | `GET /api/v1/cluster/templates?limit=500` | 200 includes node-250 pre-existing templates | 200 | PASS |
| C45 | visibility | Admin sees node-250 admin-private images | admin | `GET /api/v1/cluster/images?limit=500` | 200 includes node-250:jammy,node-250:escore | 200 | PASS |
| C46 | visibility | Admin sees node-250 admin-private secrets | admin | `GET /api/v1/cluster/secrets?limit=500` | 200 includes node-250 pre-existing secrets | 200 | PASS |
| C47 | visibility | Admin sees node-250 pre-existing instances | admin | `GET /api/v1/cluster/instances?limit=500` | 200 includes node-250 pre-existing guests | 200 | PASS |
| C48 | visibility | Admin-scope guest-owned token sees all instances (global read) | bob_admin | `GET /api/v1/cluster/instances?limit=500` | 200 includes node-250 pre-existing guests | 200 | PASS |
| C49 | visibility | Password guest GET node-250 detail is hidden (404) | carol_sess | `GET /api/v1/nodes/node-250` | 404 node_not_found | 404 | PASS |
| C50 | visibility | Password guest GET node-250 facts is hidden (404) | carol_sess | `GET /api/v1/nodes/node-250/facts` | 404 node_not_found | 404 | PASS |
| C51 | visibility | Password guest GET node-250/token leaks node service-token metadata | carol_sess | `GET /api/v1/nodes/node-250/token` | 200 node service token name/owner/scopes (visibility leak) | 200 | PASS |
| C52 | visibility | bob cluster:r GET node-250/token returns node token metadata despite hidden node | bob_cr | `GET /api/v1/nodes/node-250/token` | 200 node service token metadata | 200 | PASS |
| C53 | visibility | bob cluster:r GET node-250 facts is hidden | bob_cr | `GET /api/v1/nodes/node-250/facts` | 404 node_not_found | 404 | PASS |
| C54 | visibility | owner-admin bob GET node-250/token | bob_oa | `GET /api/v1/nodes/node-250/token` | 200 node service token metadata | 200 | PASS |
| C55 | visibility | owner-admin bob GET node-250 detail | bob_oa | `GET /api/v1/nodes/node-250` | 200 node-250 | 200 | PASS |
| C56 | visibility | temp-admin cluster:r GET node-250 detail is hidden | padmin_cr | `GET /api/v1/nodes/node-250` | 404 node_not_found | 404 | PASS |
| D1 | secret | owner-admin bob creates a temp deploy key via node-250 proxy | bob_oa | `POST /api/v1/nodes/node-250/proxy/api/v1/secret` | 201 deploy key; manager ledger owner=bob | 201 | PASS |
| D2 | secret | Manager ledger records bob as owner of the created secret | admin | `GET /api/v1/cluster/secrets?limit=500` | 200 node-250 secret owner=bob public=false | 200 | PASS |
| D3 | secret | owner-admin bob sees own secret in cluster list | bob_oa | `GET /api/v1/cluster/secrets?limit=500` | 200 includes node-250 secret owner=bob | 200 | PASS |
| D4 | secret | owner-admin carol does not see bob's private secret | carol_oa | `GET /api/v1/cluster/secrets?limit=500` | 200 excludes node-250 secret | 200 | PASS |
| D5 | secret | Password guest session does not see bob's private secret | carol_sess | `GET /api/v1/cluster/secrets?limit=500` | 200 excludes node-250 secret | 200 | PASS |
| D6 | secret | daniel session does not see bob's private secret | daniel | `GET /api/v1/cluster/secrets?limit=500` | 200 excludes node-250 secret | 200 | PASS |
| D7 | secret | owner-admin bob GETs own secret public-key via proxy | bob_oa | `GET /api/v1/nodes/node-250/proxy/api/v1/secret/pp250-5acb2d-secret/public-key` | 200 public key | 200 | PASS |
| D8 | secret | owner-admin carol GET bob's secret public-key via proxy is 404r | carol_oa | `GET /api/v1/nodes/node-250/proxy/api/v1/secret/pp250-5acb2d-secret/public-key` | 404 resource_not_found (hidden) | 404 | PASS |
| D9 | secret | bob cluster:r token GETs own secret public-key via proxy (read allowed) | bob_cr | `GET /api/v1/nodes/node-250/proxy/api/v1/secret/pp250-5acb2d-secret/public-key` | 200 public key | 200 | PASS |
| D10 | secret | bob cluster:r token GET admin secret public-key via proxy is 404r | bob_cr | `GET /api/v1/nodes/node-250/proxy/api/v1/secret/go/public-key` | 404 resource_not_found (admin-private) | 404 | PASS |
| D11 | secret | owner-admin bob creates a secret naming a foreign owner -> 403 | bob_oa | `POST /api/v1/nodes/node-250/proxy/api/v1/secret` | 403 forbidden: only administrators can assign another owner | 403 | PASS |
| D12 | secret | Foreign-owner create left no secret behind | admin | `GET /api/v1/cluster/secrets?limit=500` | 200 no node-250:<secret>-foreign | 200 | PASS |
| D13 | secret | owner-admin bob self-assigns own secret (owner=bob) | bob_oa | `PUT /api/v1/cluster/secrets/pp250-5acb2d-secret/owner?node=node-250` | 200 owner=bob public=false | 200 | PASS |
| D14 | secret | owner-admin bob cannot assign own secret to carol | bob_oa | `PUT /api/v1/cluster/secrets/pp250-5acb2d-secret/owner?node=node-250` | 403 forbidden: only administrators can assign another owner | 403 | PASS |
| D15 | secret | owner-admin carol cannot claim bob's secret (404 not_found) | carol_oa | `PUT /api/v1/cluster/secrets/pp250-5acb2d-secret/owner?node=node-250` | 404 not_found (generic owner denial) | 404 | PASS |
| D16 | secret | owner-admin bob clearing owner is rejected (422 invalid_owner) | bob_oa | `PUT /api/v1/cluster/secrets/pp250-5acb2d-secret/owner?node=node-250` | 422 invalid_owner | 422 | PASS |
| D17 | secret | Admin owner PUT to unknown user is rejected (422 unknown_owner) | admin | `PUT /api/v1/cluster/secrets/pp250-5acb2d-secret/owner?node=node-250` | 422 unknown_owner | 422 | PASS |
| D18 | secret | Admin assigns bob's secret to carol (private) | admin | `PUT /api/v1/cluster/secrets/pp250-5acb2d-secret/owner?node=node-250` | 200 owner=carol public=false | 200 | PASS |
| D19 | secret | After transfer carol sees secret; bob does not; guest does not | carol_oa | `GET /api/v1/cluster/secrets?limit=500` | 200 includes node-250 secret owner=carol | 200 | PASS |
| D20 | secret | After transfer to carol, bob no longer sees the private secret | bob_oa | `GET /api/v1/cluster/secrets?limit=500` | 200 excludes node-250 secret | 200 | PASS |
| D21 | secret | After transfer to carol, carol's password session sees the private secret owned by her account | carol_sess | `GET /api/v1/cluster/secrets?limit=500` | 200 includes node-250 secret (private, owned by carol account) | 200 | PASS |
| D22 | secret | Admin sets public=true on carol-owned secret | admin | `PUT /api/v1/cluster/secrets/pp250-5acb2d-secret/owner?node=node-250` | 200 owner=carol public=true | 200 | PASS |
| D23 | secret | Public secret becomes visible to bob owner-admin | bob_oa | `GET /api/v1/cluster/secrets?limit=500` | 200 includes node-250 secret public=true | 200 | PASS |
| D24 | secret | Public secret becomes visible to password guest session | carol_sess | `GET /api/v1/cluster/secrets?limit=500` | 200 includes node-250 secret | 200 | PASS |
| D25 | secret | Public secret becomes visible to daniel session | daniel | `GET /api/v1/cluster/secrets?limit=500` | 200 includes node-250 secret | 200 | PASS |
| D26 | secret | Public secret becomes visible to bob cluster:r token | bob_cr | `GET /api/v1/cluster/secrets?limit=500` | 200 includes node-250 secret | 200 | PASS |
| D27 | secret | owner-admin bob can read public secret public-key via proxy | bob_oa | `GET /api/v1/nodes/node-250/proxy/api/v1/secret/pp250-5acb2d-secret/public-key` | 200 public key | 200 | PASS |
| D28 | secret | Password guest session cannot proxy public secret (403 JSON) | carol_sess | `GET /api/v1/nodes/node-250/proxy/api/v1/secret/pp250-5acb2d-secret/public-key` | 403 forbidden: node proxy requires an administrator session or an API token | 403 | PASS |
| D29 | secret | env-automation token (carol) can read public secret public-key via proxy | carol_enva | `GET /api/v1/nodes/node-250/proxy/api/v1/secret/pp250-5acb2d-secret/public-key` | 200 public key (public item, catalog:r) | 200 | PASS |
| D30 | secret | owner-admin bob cannot DELETE carol's public secret via proxy (404r) | bob_oa | `DELETE /api/v1/nodes/node-250/proxy/api/v1/secret/pp250-5acb2d-secret` | 404 resource_not_found (public not writable by non-owner) | 404 | PASS |
| D31 | secret | Admin resets secret to bob private | admin | `PUT /api/v1/cluster/secrets/pp250-5acb2d-secret/owner?node=node-250` | 200 owner=bob public=false | 200 | PASS |
| D32 | secret | After reset carol no longer sees bob's private secret | carol_oa | `GET /api/v1/cluster/secrets?limit=500` | 200 excludes node-250 secret | 200 | PASS |
| D33 | secret | owner-admin carol cannot DELETE bob's private secret via proxy | carol_oa | `DELETE /api/v1/nodes/node-250/proxy/api/v1/secret/pp250-5acb2d-secret` | 404 resource_not_found | 404 | PASS |
| D39 | secret | QUERY-NAME LEAK: bob owner-admin GET proxy /api/v1/secret?name=<own> returns admin secrets | bob_oa | `GET /api/v1/nodes/node-250/proxy/api/v1/secret?name=pp250-5acb2d-secret` | 200 owner-visible only (own secret); admin-private secrets must be absent | 200 | FAIL |
| D40 | secret | bob cluster:r token proxy /api/v1/secret?name=<own> also leaks admin secret names | bob_cr | `GET /api/v1/nodes/node-250/proxy/api/v1/secret?name=pp250-5acb2d-secret` | 200 owner-visible only; admin-private secrets must be absent | 200 | FAIL |
| D34 | secret | owner-admin bob DELETEs own secret via proxy | bob_oa | `DELETE /api/v1/nodes/node-250/proxy/api/v1/secret/pp250-5acb2d-secret` | 200 {message:deleted} | 200 | PASS |
| D35 | secret | Deleted secret gone from manager cluster list | admin | `GET /api/v1/cluster/secrets?limit=500` | 200 excludes node-250 secret | 200 | PASS |
| D36 | secret | Deleted secret gone from node-250 secret list (admin proxy) | admin | `GET /api/v1/nodes/node-250/proxy/api/v1/secret` | 200 excludes secret | 200 | PASS |
| D37 | secret | Non-owner carol cannot claim admin's pre-existing secret (404 not_found) | carol_oa | `PUT /api/v1/cluster/secrets/go/owner?node=node-250` | 404 not_found | 404 | PASS |
| D38 | secret | bob owner-admin proxy collection GET of /api/v1/secret is 403 filtered | bob_oa | `GET /api/v1/nodes/node-250/proxy/api/v1/secret` | 403 forbidden: use the filtered cluster resource endpoint | 403 | PASS |
| E1 | template | owner-admin bob creates a temp template via proxy (empty owner) | bob_oa | `POST /api/v1/nodes/node-250/proxy/api/v1/template` | 201 template; manager ledger owner=bob | 201 | PASS |
| E2 | template | Manager ledger records bob as template owner | admin | `GET /api/v1/cluster/templates?limit=500` | 200 node-250 template owner=bob | 200 | PASS |
| E3 | template | owner-admin bob sees own template | bob_oa | `GET /api/v1/cluster/templates?limit=500` | 200 includes node-250 template owner=bob | 200 | PASS |
| E4 | template | owner-admin carol does not see bob's private template | carol_oa | `GET /api/v1/cluster/templates?limit=500` | 200 excludes node-250 template | 200 | PASS |
| E5 | template | daniel session does not see bob's private template | daniel | `GET /api/v1/cluster/templates?limit=500` | 200 excludes node-250 template | 200 | PASS |
| E6 | template | Password guest session does not see bob's private template | carol_sess | `GET /api/v1/cluster/templates?limit=500` | 200 excludes node-250 template | 200 | PASS |
| E7 | template | owner-admin bob proxy collection GET /template is 403 | bob_oa | `GET /api/v1/nodes/node-250/proxy/api/v1/template` | 403 forbidden: use the filtered cluster resource endpoint | 403 | PASS |
| E8 | template | owner-admin carol proxy collection GET /template is 403 | carol_oa | `GET /api/v1/nodes/node-250/proxy/api/v1/template` | 403 forbidden: use the filtered cluster resource endpoint | 403 | PASS |
| E9 | template | bob cluster:r token proxy collection GET /template is 403 | bob_cr | `GET /api/v1/nodes/node-250/proxy/api/v1/template` | 403 forbidden: use the filtered cluster resource endpoint | 403 | PASS |
| E10 | template | Password guest proxy collection GET /template is 403 JSON (admin/token required) | carol_sess | `GET /api/v1/nodes/node-250/proxy/api/v1/template` | 403 forbidden: node proxy requires an administrator session or an API token | 403 | PASS |
| E11 | template | owner-admin bob proxy GET own template item is 200 | bob_oa | `GET /api/v1/nodes/node-250/proxy/api/v1/template/pp250-5acb2d-tpl` | 200 template | 200 | PASS |
| E12 | template | bob cluster:r token proxy GET own template item is 200 | bob_cr | `GET /api/v1/nodes/node-250/proxy/api/v1/template/pp250-5acb2d-tpl` | 200 template | 200 | PASS |
| E13 | template | owner-admin carol proxy GET bob's private template is 404r | carol_oa | `GET /api/v1/nodes/node-250/proxy/api/v1/template/pp250-5acb2d-tpl` | 404 resource_not_found | 404 | PASS |
| E14 | template | bob cluster:r token proxy GET admin-private template 2n is 404r | bob_cr | `GET /api/v1/nodes/node-250/proxy/api/v1/template/2n` | 404 resource_not_found | 404 | PASS |
| E15 | template | owner-admin bob proxy GET admin-private template 2n is 404r | bob_oa | `GET /api/v1/nodes/node-250/proxy/api/v1/template/2n` | 404 resource_not_found | 404 | PASS |
| E16 | template | daniel token-login session proxy GET admin-private template 2n is 404r | daniel | `GET /api/v1/nodes/node-250/proxy/api/v1/template/2n` | 404 resource_not_found (owner filter, not 403) | 404 | PASS |
| E17 | template | Password guest session proxy GET template item is 403 JSON (not 404) | carol_sess | `GET /api/v1/nodes/node-250/proxy/api/v1/template/pp250-5acb2d-tpl` | 403 forbidden: node proxy requires an administrator session or an API token | 403 | PASS |
| E18 | template | owner-admin bob self-assigns own template | bob_oa | `PUT /api/v1/cluster/templates/pp250-5acb2d-tpl/owner?node=node-250` | 200 owner=bob public=false | 200 | PASS |
| E19 | template | owner-admin bob cannot assign template to carol | bob_oa | `PUT /api/v1/cluster/templates/pp250-5acb2d-tpl/owner?node=node-250` | 403 forbidden: only administrators can assign another owner | 403 | PASS |
| E20 | template | owner-admin carol cannot claim bob's template (404 not_found) | carol_oa | `PUT /api/v1/cluster/templates/pp250-5acb2d-tpl/owner?node=node-250` | 404 not_found | 404 | PASS |
| E21 | template | Admin assigns template to carol with public=true | admin | `PUT /api/v1/cluster/templates/pp250-5acb2d-tpl/owner?node=node-250` | 200 owner=carol public=true | 200 | PASS |
| E22 | template | After public transfer carol sees template | carol_oa | `GET /api/v1/cluster/templates?limit=500` | 200 includes node-250 template owner=carol | 200 | PASS |
| E23 | template | After public transfer bob still sees template (public read) | bob_oa | `GET /api/v1/cluster/templates?limit=500` | 200 includes node-250 template public=true | 200 | PASS |
| E24 | template | Admin resets template to bob private | admin | `PUT /api/v1/cluster/templates/pp250-5acb2d-tpl/owner?node=node-250` | 200 owner=bob public=false | 200 | PASS |
| E25 | template | After reset carol does not see private template | carol_oa | `GET /api/v1/cluster/templates?limit=500` | 200 excludes node-250 template | 200 | PASS |
| E26 | template | owner-admin carol cannot DELETE bob's private template via proxy | carol_oa | `DELETE /api/v1/nodes/node-250/proxy/api/v1/template/pp250-5acb2d-tpl` | 404 resource_not_found | 404 | PASS |
| E27 | template | owner-admin bob creating a template naming carol as owner -> 403 | bob_oa | `POST /api/v1/nodes/node-250/proxy/api/v1/template` | 403 forbidden: only administrators can assign another owner | 403 | PASS |
| E28 | template | Foreign-owner template create left nothing behind | admin | `GET /api/v1/cluster/templates?limit=500` | 200 no foreign template | 200 | PASS |
| E29 | template | owner-admin bob creates template with explicit owner=self | bob_oa | `POST /api/v1/nodes/node-250/proxy/api/v1/template` | 201; ledger owner=bob | 201 | PASS |
| E30 | template | Manager ledger records bob as tpl2 owner | admin | `GET /api/v1/cluster/templates?limit=500` | 200 node-250 tpl2 owner=bob | 200 | PASS |
| E31 | template | bob cluster:r token proxy POST create is 403 (scope) | bob_cr | `POST /api/v1/nodes/node-250/proxy/api/v1/template` | 403 forbidden: the token scope does not allow this template operation | 403 | PASS |
| E32 | template | bob cluster:r token proxy DELETE own template is 403 (scope) | bob_cr | `DELETE /api/v1/nodes/node-250/proxy/api/v1/template/pp250-5acb2d-tpl2` | 403 forbidden (scope) | 403 | PASS |
| E33 | template | owner-admin token cannot change ownership through node proxy | bob_oa | `PUT /api/v1/nodes/node-250/proxy/api/v1/template/pp250-5acb2d-tpl2/owner` | 403 forbidden: token identities cannot change resource ownership through the node proxy | 403 | PASS |
| E34 | template | owner-admin bob DELETEs own tpl2 via proxy | bob_oa | `DELETE /api/v1/nodes/node-250/proxy/api/v1/template/pp250-5acb2d-tpl2` | 200 {message:deleted} | 200 | PASS |
| E35 | template | Deleted tpl2 gone from manager template list | admin | `GET /api/v1/cluster/templates?limit=500` | 200 excludes node-250 tpl2 | 200 | PASS |
| E36 | template | Deleted tpl2 gone from node-250 template list | admin | `GET /api/v1/nodes/node-250/proxy/api/v1/template` | 200 excludes tpl2 | 200 | PASS |
| E37 | template | QUERY-NAME LEAK: bob owner-admin GET proxy /api/v1/template?name=<own> returns admin templates | bob_oa | `GET /api/v1/nodes/node-250/proxy/api/v1/template?name=pp250-5acb2d-tpl` | 200 owner-visible only (own template); admin-private templates must be absent | 200 | FAIL |
| E38 | template | QUERY-NAME LEAK: bob cluster:r GET /api/v1/template?name=<own> returns admin templates | bob_cr | `GET /api/v1/nodes/node-250/proxy/api/v1/template?name=pp250-5acb2d-tpl` | 200 owner-visible only; admin-private templates must be absent | 200 | FAIL |
| E39 | template | Admin session proxy collection GET /template is 200 | admin | `GET /api/v1/nodes/node-250/proxy/api/v1/template` | 200 all node-250 templates | 200 | PASS |
| F1 | instance | owner-admin bob creates ONE tiny disposable guest on node-250 | bob_oa | `POST /api/v1/cluster/instances` | 201 guest owner=bob (maxCpu=1,maxMem=512MiB,ttl=15m,lifecycle=ephemeral) | 201 | PASS |
| F2 | instance | Create persisted lifecycle=ephemeral and expiresAt (ttl=15m) per docs | admin | `GET /api/v1/cluster/instances/2b21f1de-9b2b-4038-a5b9-8f2275e2118a?node=node-250` | 200 lifecycle=ephemeral and expiresAt present (ttl honored) | 200 | FAIL |
| F3 | instance | Admin instance list includes disposable guest and preserves pre-existing guests | admin | `GET /api/v1/cluster/instances?limit=500` | 200 includes disposable guest and all pre-existing node-250 guests | 200 | PASS |
| F4 | instance | owner-admin bob sees only own guest (no pre-existing admin guests) | bob_oa | `GET /api/v1/cluster/instances?limit=500` | 200 own guest only | 200 | PASS |
| F5 | instance | owner-admin carol does not see bob's private guest | carol_oa | `GET /api/v1/cluster/instances?limit=500` | 200 without bob's guest or pre-existing admin guests | 200 | PASS |
| F6 | instance | Password guest session sees no bob guest / pre-existing admin guests | carol_sess | `GET /api/v1/cluster/instances?limit=500` | 200 filtered | 200 | PASS |
| F7 | instance | daniel token-login session does not see bob's guest or pre-existing admin guests | daniel | `GET /api/v1/cluster/instances?limit=500` | 200 filtered | 200 | PASS |
| F8 | instance | bob cluster:r token sees own guest only | bob_cr | `GET /api/v1/cluster/instances?limit=500` | 200 own guest only | 200 | PASS |
| F9 | instance | bob cluster:rw token sees own guest only (owner filter still applies) | bob_crw | `GET /api/v1/cluster/instances?limit=500` | 200 own guest only | 200 | PASS |
| F10 | instance | env-automation token cannot list instances | carol_enva | `GET /api/v1/cluster/instances?limit=500` | 403 forbidden | 403 | PASS |
| F11 | instance | owner-admin bob sees own guest detail | bob_oa | `GET /api/v1/cluster/instances/2b21f1de-9b2b-4038-a5b9-8f2275e2118a?node=node-250` | 200 owner=bob | 200 | PASS |
| F12 | instance | Admin sees disposable guest detail | admin | `GET /api/v1/cluster/instances/2b21f1de-9b2b-4038-a5b9-8f2275e2118a?node=node-250` | 200 | 200 | PASS |
| F13 | instance | owner-admin carol detail of bob's private guest is 404i | carol_oa | `GET /api/v1/cluster/instances/2b21f1de-9b2b-4038-a5b9-8f2275e2118a?node=node-250` | 404 instance_not_found | 404 | PASS |
| F14 | instance | Password guest session detail of bob's private guest is 404i | carol_sess | `GET /api/v1/cluster/instances/2b21f1de-9b2b-4038-a5b9-8f2275e2118a?node=node-250` | 404 instance_not_found | 404 | PASS |
| F15 | instance | daniel session detail of bob's private guest is 404i | daniel | `GET /api/v1/cluster/instances/2b21f1de-9b2b-4038-a5b9-8f2275e2118a?node=node-250` | 404 instance_not_found | 404 | PASS |
| F16 | instance | bob cluster:r token detail of own guest is 200 | bob_cr | `GET /api/v1/cluster/instances/2b21f1de-9b2b-4038-a5b9-8f2275e2118a?node=node-250` | 200 | 200 | PASS |
| F17 | instance | owner-admin bob detail of pre-existing admin guest is 404i | bob_oa | `GET /api/v1/cluster/instances/1e36975c-9cd2-4cd9-bd93-7a99a41adf21?node=node-250` | 404 instance_not_found | 404 | PASS |
| F18 | instance | owner-admin bob starts own guest | bob_oa | `POST /api/v1/cluster/instances/2b21f1de-9b2b-4038-a5b9-8f2275e2118a/action` | 200 {code:0,message:success} | 200 | PASS |
| F19 | instance | Owner-started guest reports running | bob_oa | `GET /api/v1/cluster/instances/2b21f1de-9b2b-4038-a5b9-8f2275e2118a?node=node-250` | 200 state=running | 200 | PASS |
| F20 | instance | owner-admin carol typed action on bob's private guest is 404i | carol_oa | `POST /api/v1/cluster/instances/2b21f1de-9b2b-4038-a5b9-8f2275e2118a/action` | 404 instance_not_found (non-owner write denied) | 404 | PASS |
| F21 | instance | Password guest session typed action is 403* middleware | carol_sess | `POST /api/v1/cluster/instances/2b21f1de-9b2b-4038-a5b9-8f2275e2118a/action` | 403 plain Request not allowed | 403 | PASS |
| F22 | instance | bob cluster:r token typed action is 403 (needs guest:rw/cluster:rw) | bob_cr | `POST /api/v1/cluster/instances/2b21f1de-9b2b-4038-a5b9-8f2275e2118a/action` | 403 forbidden: guest:rw or cluster:rw scope required | 403 | PASS |
| F23 | instance | Owner-admin bob can open console page for own guest | bob_oa | `GET /ui/console?node=node-250&id=2b21f1de-9b2b-4038-a5b9-8f2275e2118a` | 200 console page | 200 | PASS |
| F24 | instance | Admin session can open console page | admin | `GET /ui/console?node=node-250&id=2b21f1de-9b2b-4038-a5b9-8f2275e2118a` | 200 console page | 200 | PASS |
| F25 | instance | owner-admin carol console for bob's guest is 403 | carol_oa | `GET /ui/console?node=node-250&id=2b21f1de-9b2b-4038-a5b9-8f2275e2118a` | 403 plain | 403 | PASS |
| F26 | instance | Password guest console for bob's guest is 403 | carol_sess | `GET /ui/console?node=node-250&id=2b21f1de-9b2b-4038-a5b9-8f2275e2118a` | 403 plain | 403 | PASS |
| F27 | instance | daniel session console for bob's guest is 403 | daniel | `GET /ui/console?node=node-250&id=2b21f1de-9b2b-4038-a5b9-8f2275e2118a` | 403 plain | 403 | PASS |
| F28 | instance | bob cluster:r token console for own guest is 200 (owner fallback) | bob_cr | `GET /ui/console?node=node-250&id=2b21f1de-9b2b-4038-a5b9-8f2275e2118a` | 200 console page (token owner matches guest owner) | 200 | PASS |
| F29 | instance | owner-admin bob self-assigns own guest | bob_oa | `PUT /api/v1/cluster/instances/2b21f1de-9b2b-4038-a5b9-8f2275e2118a/owner?node=node-250` | 200 owner=bob public=false | 200 | PASS |
| F30 | instance | owner-admin bob cannot assign own guest to carol (404i) | bob_oa | `PUT /api/v1/cluster/instances/2b21f1de-9b2b-4038-a5b9-8f2275e2118a/owner?node=node-250` | 404 instance_not_found | 404 | PASS |
| F31 | instance | owner-admin carol cannot claim bob's guest (404i) | carol_oa | `PUT /api/v1/cluster/instances/2b21f1de-9b2b-4038-a5b9-8f2275e2118a/owner?node=node-250` | 404 instance_not_found | 404 | PASS |
| F32 | instance | Password guest owner PUT is 403* middleware | carol_sess | `PUT /api/v1/cluster/instances/2b21f1de-9b2b-4038-a5b9-8f2275e2118a/owner?node=node-250` | 403 plain Request not allowed | 403 | PASS |
| F33 | instance | bob cluster:r token owner PUT is 403 | bob_cr | `PUT /api/v1/cluster/instances/2b21f1de-9b2b-4038-a5b9-8f2275e2118a/owner?node=node-250` | 403 forbidden | 403 | PASS |
| F34 | instance | owner-admin bob makes own guest public | bob_oa | `PUT /api/v1/cluster/instances/2b21f1de-9b2b-4038-a5b9-8f2275e2118a/owner?node=node-250` | 200 owner=bob public=true | 200 | PASS |
| F35 | instance | owner-admin carol sees bob's public guest in list | carol_oa | `GET /api/v1/cluster/instances?limit=500` | 200 includes node-250 guest public=true | 200 | PASS |
| F36 | instance | owner-admin carol detail of public guest is 200 | carol_oa | `GET /api/v1/cluster/instances/2b21f1de-9b2b-4038-a5b9-8f2275e2118a?node=node-250` | 200 | 200 | PASS |
| F37 | instance | Password guest session detail of public guest is 200 | carol_sess | `GET /api/v1/cluster/instances/2b21f1de-9b2b-4038-a5b9-8f2275e2118a?node=node-250` | 200 | 200 | PASS |
| F38 | instance | daniel session detail of public guest is 200 | daniel | `GET /api/v1/cluster/instances/2b21f1de-9b2b-4038-a5b9-8f2275e2118a?node=node-250` | 200 | 200 | PASS |
| F39 | instance | PUBLIC-GUEST WRITE: owner-admin carol typed action suspend on bob's public guest | carol_oa | `POST /api/v1/cluster/instances/2b21f1de-9b2b-4038-a5b9-8f2275e2118a/action` | 404/403 ideally; code grants 200 (public guest writable by non-owner guest:rw) | 200 | PASS |
| F40 | instance | Owner-admin bob resumes own guest after carol suspended it | bob_oa | `POST /api/v1/cluster/instances/2b21f1de-9b2b-4038-a5b9-8f2275e2118a/action` | 200 {code:0} | 200 | PASS |
| F41 | instance | Guest is running again after resume | bob_oa | `GET /api/v1/cluster/instances/2b21f1de-9b2b-4038-a5b9-8f2275e2118a?node=node-250` | 200 state=running | 200 | PASS |
| F42 | instance | PUBLIC-GUEST WRITE: proxy action by non-owner carol is denied 404r (owner-only) | carol_oa | `POST /api/v1/nodes/node-250/proxy/api/v1/instance/2b21f1de-9b2b-4038-a5b9-8f2275e2118a/action` | 404 resource_not_found | 404 | PASS |
| F43 | instance | Public guest does not grant console to non-owner carol (403) | carol_oa | `GET /ui/console?node=node-250&id=2b21f1de-9b2b-4038-a5b9-8f2275e2118a` | 403 plain | 403 | PASS |
| F44 | instance | owner-admin bob makes own guest private again | bob_oa | `PUT /api/v1/cluster/instances/2b21f1de-9b2b-4038-a5b9-8f2275e2118a/owner?node=node-250` | 200 public=false | 200 | PASS |
| F45 | instance | After private reset carol detail is 404i again | carol_oa | `GET /api/v1/cluster/instances/2b21f1de-9b2b-4038-a5b9-8f2275e2118a?node=node-250` | 404 instance_not_found | 404 | PASS |
| F46 | instance | owner-admin carol cannot DELETE bob's private guest (404i) | carol_oa | `DELETE /api/v1/cluster/instances/2b21f1de-9b2b-4038-a5b9-8f2275e2118a?node=node-250` | 404 instance_not_found | 404 | PASS |
| F47 | instance | Password guest DELETE is 403* middleware | carol_sess | `DELETE /api/v1/cluster/instances/2b21f1de-9b2b-4038-a5b9-8f2275e2118a?node=node-250` | 403 plain Request not allowed | 403 | PASS |
| F48 | instance | bob cluster:r token DELETE is 403 | bob_cr | `DELETE /api/v1/cluster/instances/2b21f1de-9b2b-4038-a5b9-8f2275e2118a?node=node-250` | 403 forbidden | 403 | PASS |
| F49 | instance | Admin transfers guest to carol (private) | admin | `PUT /api/v1/cluster/instances/2b21f1de-9b2b-4038-a5b9-8f2275e2118a/owner?node=node-250` | 200 owner=carol public=false | 200 | PASS |
| F50 | instance | After transfer carol sees guest detail as owner | carol_oa | `GET /api/v1/cluster/instances/2b21f1de-9b2b-4038-a5b9-8f2275e2118a?node=node-250` | 200 owner=carol | 200 | PASS |
| F51 | instance | After transfer bob detail is 404i | bob_oa | `GET /api/v1/cluster/instances/2b21f1de-9b2b-4038-a5b9-8f2275e2118a?node=node-250` | 404 instance_not_found | 404 | PASS |
| F52 | instance | After transfer bob list excludes guest; carol list includes it | carol_oa | `GET /api/v1/cluster/instances?limit=500` | 200 includes node-250 guest owner=carol | 200 | PASS |
| F53 | instance | After transfer bob list excludes guest | bob_oa | `GET /api/v1/cluster/instances?limit=500` | 200 excludes node-250 guest | 200 | PASS |
| F54 | instance | After transfer carol console is 200, bob console is 403 | carol_oa | `GET /ui/console?node=node-250&id=2b21f1de-9b2b-4038-a5b9-8f2275e2118a` | 200 console page | 200 | PASS |
| F55 | instance | After transfer bob console is 403 | bob_oa | `GET /ui/console?node=node-250&id=2b21f1de-9b2b-4038-a5b9-8f2275e2118a` | 403 plain | 403 | PASS |
| F56 | instance | Admin restores guest to bob private | admin | `PUT /api/v1/cluster/instances/2b21f1de-9b2b-4038-a5b9-8f2275e2118a/owner?node=node-250` | 200 owner=bob public=false | 200 | PASS |
| F57 | instance | After restore bob detail is 200 | bob_oa | `GET /api/v1/cluster/instances/2b21f1de-9b2b-4038-a5b9-8f2275e2118a?node=node-250` | 200 | 200 | PASS |
| F58 | instance | QUERY-NAME LEAK: bob owner-admin GET proxy /api/v1/instance?name=<own guest> returns admin guests | bob_oa | `GET /api/v1/nodes/node-250/proxy/api/v1/instance?name=pp250-5acb2d-guest` | 200 owner-visible only (own guest); pre-existing admin guests must be absent | 200 | FAIL |
| F59 | instance | owner-admin token cannot change instance ownership through node proxy | bob_oa | `PUT /api/v1/nodes/node-250/proxy/api/v1/instance/2b21f1de-9b2b-4038-a5b9-8f2275e2118a/owner` | 403 forbidden: token identities cannot change resource ownership through the node proxy | 403 | PASS |
| F60 | instance | bob cluster:r token proxy action on own guest is 403 (scope) | bob_cr | `POST /api/v1/nodes/node-250/proxy/api/v1/instance/2b21f1de-9b2b-4038-a5b9-8f2275e2118a/action` | 403 forbidden (scope) | 403 | PASS |
| F61 | instance | owner-admin bob destroys own guest before deletion | bob_oa | `POST /api/v1/cluster/instances/2b21f1de-9b2b-4038-a5b9-8f2275e2118a/action` | 200 {code:0} | 200 | PASS |
| F62 | instance | Guest is shut off after destroy | bob_oa | `GET /api/v1/cluster/instances/2b21f1de-9b2b-4038-a5b9-8f2275e2118a?node=node-250` | 200 state=shutoff | 200 | PASS |
| F63 | instance | Admin deletes the disposable guest | admin | `DELETE /api/v1/cluster/instances/2b21f1de-9b2b-4038-a5b9-8f2275e2118a?node=node-250` | 200 {code:0,message:success} | 200 | PASS |
| F64 | instance | Deleted guest detail is 404i | admin | `GET /api/v1/cluster/instances/2b21f1de-9b2b-4038-a5b9-8f2275e2118a?node=node-250` | 404 instance_not_found | 404 | PASS |
| F65 | instance | Deleted guest gone from cluster list; pre-existing guests remain | admin | `GET /api/v1/cluster/instances?limit=500` | 200 without disposable guest; pre-existing guests unchanged | 200 | PASS |
| F66 | instance | Deleted guest gone from node-250 instance list (admin proxy) | admin | `GET /api/v1/nodes/node-250/proxy/api/v1/instance` | 200 without disposable guest | 200 | PASS |
| G1 | guest-session | Password guest session /api/me | carol_sess | `GET /api/me` | 200 guest carol; no token scopes | 200 | PASS |
| G2 | guest-session | Guest GET /api/v1/nodes is 200 but owner-filtered (empty) | carol_sess | `GET /api/v1/nodes` | 200 items=[]; node-250/node-254 absent | 200 | PASS |
| G3 | guest-session | Guest GET node-250 detail is 404 | carol_sess | `GET /api/v1/nodes/node-250` | 404 node_not_found | 404 | PASS |
| G4 | guest-session | Guest GET node-250 facts is 404 | carol_sess | `GET /api/v1/nodes/node-250/facts` | 404 node_not_found | 404 | PASS |
| G5 | guest-session | Guest GET node-250/token leaks node service token scopes | carol_sess | `GET /api/v1/nodes/node-250/token` | 200 node service token metadata (visibility leak) | 200 | PASS |
| G6 | guest-session | Guest templates: only public/own; node-250 admin-private hidden | carol_sess | `GET /api/v1/cluster/templates?limit=500` | 200 public/own only | 200 | PASS |
| G7 | guest-session | Guest images: node-250 admin-private hidden | carol_sess | `GET /api/v1/cluster/images?limit=500` | 200 excludes admin images | 200 | PASS |
| G8 | guest-session | Guest secrets: node-250 admin-private hidden | carol_sess | `GET /api/v1/cluster/secrets?limit=500` | 200 excludes admin secrets | 200 | PASS |
| G9 | guest-session | Guest networks: admin-private hidden, public visible | carol_sess | `GET /api/v1/cluster/networks?limit=500` | 200 excludes node-250 admin networks; includes v1 public | 200 | PASS |
| G10 | guest-session | Guest datastores: public datastore visible | carol_sess | `GET /api/v1/cluster/datastores?limit=500` | 200 includes node-250:datastore@01 (public) | 200 | PASS |
| G11 | guest-session | Guest environments: admin envs hidden | carol_sess | `GET /api/v1/cluster/environments?limit=500` | 200 excludes admin environments | 200 | PASS |
| G12 | guest-session | Guest instances: no admin guests, no private bob guest | carol_sess | `GET /api/v1/cluster/instances?limit=500` | 200 excludes admin guests | 200 | PASS |
| G13 | guest-session | Guest tasks: none | carol_sess | `GET /api/v1/cluster/tasks` | 200 items=[] | 200 | PASS |
| G14 | guest-session | Guest proxy GET node-250 template is 403 JSON (admin/token required) | carol_sess | `GET /api/v1/nodes/node-250/proxy/api/v1/template/2n` | 403 forbidden: node proxy requires an administrator session or an API token | 403 | PASS |
| G15 | guest-session | Guest proxy legacy /api/instance is 403 JSON | carol_sess | `GET /api/v1/nodes/node-250/proxy/api/instance` | 403 forbidden: node proxy requires an administrator session or an API token | 403 | PASS |
| G16 | guest-session | Guest write denied: node create (POST) | carol_sess | `POST /api/v1/nodes` | 403 plain Request not allowed (middleware, before handler) | 403 | PASS |
| G17 | guest-session | Guest write denied: node patch (PATCH) | carol_sess | `PATCH /api/v1/nodes/node-250` | 403 plain Request not allowed (middleware, before handler) | 403 | PASS |
| G18 | guest-session | Guest write denied: node delete (DELETE) | carol_sess | `DELETE /api/v1/nodes/node-250` | 403 plain Request not allowed (middleware, before handler) | 403 | PASS |
| G19 | guest-session | Guest write denied: cluster instance create (POST) | carol_sess | `POST /api/v1/cluster/instances` | 403 plain Request not allowed (middleware, before handler) | 403 | PASS |
| G20 | guest-session | Guest write denied: cluster network create (POST) | carol_sess | `POST /api/v1/cluster/networks` | 403 plain Request not allowed (middleware, before handler) | 403 | PASS |
| G21 | guest-session | Guest write denied: cluster environment create (POST) | carol_sess | `POST /api/v1/cluster/environments` | 403 plain Request not allowed (middleware, before handler) | 403 | PASS |
| G22 | guest-session | Guest write denied: catalog copy (POST) | carol_sess | `POST /api/v1/cluster/catalog/copy` | 403 plain Request not allowed (middleware, before handler) | 403 | PASS |
| G23 | guest-session | Guest write denied: template owner PUT (PUT) | carol_sess | `PUT /api/v1/cluster/templates/pp250-5acb2d-tpl/owner?node=node-250` | 403 plain Request not allowed (middleware, before handler) | 403 | PASS |
| G24 | guest-session | Guest write denied: manager user create (POST) | carol_sess | `POST /api/user` | 403 plain Request not allowed (middleware, before handler) | 403 | PASS |
| G25 | guest-session | Guest write denied: token create (POST) | carol_sess | `POST /api/v1/token` | 403 plain Request not allowed (middleware, before handler) | 403 | PASS |
| G26 | guest-session | Guest write denied: instance delete (DELETE) | carol_sess | `DELETE /api/v1/cluster/instances/2b21f1de-9b2b-4038-a5b9-8f2275e2118a?node=node-250` | 403 plain Request not allowed (middleware, before handler) | 403 | PASS |
| G27 | guest-session | Guest write denied: proxy create (POST) | carol_sess | `POST /api/v1/nodes/node-250/proxy/api/v1/template` | 403 plain Request not allowed (middleware, before handler) | 403 | PASS |
| G28 | guest-session | Guest GET /api/user is 403 plain | carol_sess | `GET /api/user` | 403 plain administrator access required | 403 | PASS |
| G29 | guest-session | Guest GET /api/v1/token is 403 JSON | carol_sess | `GET /api/v1/token` | 403 JSON forbidden: administrator role and admin scope required | 403 | PASS |
| G30 | guest-session | Guest GET /api/audit is 403 JSON | carol_sess | `GET /api/audit` | 403 JSON forbidden: administrator access required | 403 | PASS |
| G31 | guest-session | Guest GET /api/audit/meta is 403 JSON | carol_sess | `GET /api/audit/meta` | 403 JSON forbidden | 403 | PASS |
| G32 | guest-session | Guest GET /api/audit/export is 403 JSON | carol_sess | `GET /api/audit/export` | 403 JSON forbidden | 403 | PASS |
| G33 | guest-session | Guest GET /api/v1/token/self is 400 not_a_token | carol_sess | `GET /api/v1/token/self` | 400 not_a_token | 400 | PASS |
| G34 | guest-session | Guest GET admin-managed env detail is 404 not_found | carol_sess | `GET /api/v1/cluster/environments/openlan-r3` | 404 not_found | 404 | PASS |
| G35 | guest-session | Guest GET admin task detail is 403 forbidden | carol_sess | `GET /api/v1/cluster/tasks/ct-d8b448f0bece6185` | 403 forbidden: task is outside the caller's permissions | 403 | PASS |
| G36 | guest-session | Guest GET bob's private guest detail is 404i | carol_sess | `GET /api/v1/cluster/instances/2b21f1de-9b2b-4038-a5b9-8f2275e2118a?node=node-250` | 404 instance_not_found | 404 | PASS |
| H1 | env-isolation | env:rw token lists only own manager environments (empty) | carol_env | `GET /api/v1/cluster/environments?limit=500` | 200 items=[] | 200 | PASS |
| H2 | env-isolation | env:rw token cannot read node-250 node-local env detail | carol_env | `GET /api/v1/cluster/environments/lt-cli-env-1213132530` | 404 not_found (cluster environment not found) | 404 | PASS |
| H3 | env-isolation | env:rw token cannot read admin-managed env detail | carol_env | `GET /api/v1/cluster/environments/openlan-r3` | 404 not_found | 404 | PASS |
| H4 | env-isolation | env:rw token cannot clone admin-managed env (404, no clone) | carol_env | `POST /api/v1/cluster/environments/openlan-r3/clone` | 404 not_found; no environment created | 404 | PASS |
| H5 | env-isolation | env:rw token cannot delete admin-managed env (404, still present) | carol_env | `DELETE /api/v1/cluster/environments/openlan-r3` | 404 not_found | 404 | PASS |
| H6 | env-isolation | Admin-managed env openlan-r3 still exists after denied delete (read-only check) | admin | `GET /api/v1/cluster/environments/openlan-r3` | 200 openlan-r3 still present | 200 | PASS |
| H7 | env-isolation | env:rw token tasks: own cluster.environment.* tasks only (empty) | carol_env | `GET /api/v1/cluster/tasks` | 200 only carol's tasks (empty) | 200 | PASS |
| H8 | env-isolation | env:rw token task detail of admin task is 403 | carol_env | `GET /api/v1/cluster/tasks/ct-d8b448f0bece6185` | 403 forbidden: task is outside the caller's permissions | 403 | PASS |
| H9 | env-isolation | env:rw token denied: instances | carol_env | `GET /api/v1/cluster/instances?limit=500` | 403 forbidden | 403 | PASS |
| H10 | env-isolation | env:rw token denied: nodes | carol_env | `GET /api/v1/nodes` | 403 forbidden | 403 | PASS |
| H11 | env-isolation | env:rw token denied: templates | carol_env | `GET /api/v1/cluster/templates?limit=500` | 403 forbidden | 403 | PASS |
| H12 | env-isolation | env:rw token denied: images | carol_env | `GET /api/v1/cluster/images?limit=500` | 403 forbidden | 403 | PASS |
| H13 | env-isolation | env:rw token denied: secrets | carol_env | `GET /api/v1/cluster/secrets?limit=500` | 403 forbidden | 403 | PASS |
| H14 | env-isolation | env:rw token denied: networks | carol_env | `GET /api/v1/cluster/networks?limit=500` | 403 forbidden | 403 | PASS |
| H15 | env-isolation | env:rw token denied: datastores | carol_env | `GET /api/v1/cluster/datastores?limit=500` | 403 forbidden | 403 | PASS |
| H16 | env-isolation | env:rw token denied: health | carol_env | `GET /api/v1/cluster/health` | 403 forbidden | 403 | PASS |
| H17 | env-isolation | env:rw token denied: node-tasks | carol_env | `GET /api/v1/cluster/node-tasks` | 403 forbidden | 403 | PASS |
| H18 | env-isolation | env:rw token denied: proxy template collection | carol_env | `GET /api/v1/nodes/node-250/proxy/api/v1/template` | 403 forbidden | 403 | PASS |
| H19 | env-isolation | env:rw token denied: proxy legacy /api/instance | carol_env | `GET /api/v1/nodes/node-250/proxy/api/instance` | 403 forbidden | 403 | PASS |
| H20 | env-isolation | env:rw token denied: proxy item node-254 u4c8g | carol_env | `GET /api/v1/nodes/node-250/proxy/api/v1/template/u4c8g` | 403 forbidden | 403 | PASS |
| H21 | env-isolation | env:rw token denied: manager users | carol_env | `GET /api/user` | 403 forbidden | 403 | PASS |
| H22 | env-isolation | env:rw token denied: token list | carol_env | `GET /api/v1/token` | 403 forbidden | 403 | PASS |
| H23 | env-isolation | env:rw token denied: manager audit | carol_env | `GET /api/audit` | 403 forbidden | 403 | PASS |
| H24 | env-isolation | env-automation token lists only own manager environments (empty) | carol_enva | `GET /api/v1/cluster/environments?limit=500` | 200 items=[] | 200 | PASS |
| H25 | env-isolation | env-automation token cannot read admin-managed env detail | carol_enva | `GET /api/v1/cluster/environments/openlan-r3` | 404 not_found | 404 | PASS |
| H26 | env-isolation | env-automation token cannot delete admin-managed env | carol_enva | `DELETE /api/v1/cluster/environments/openlan-r3` | 404 not_found | 404 | PASS |
| H27 | env-isolation | env-automation token cannot clone admin-managed env | carol_enva | `POST /api/v1/cluster/environments/openlan-r3/clone` | 404 not_found | 404 | PASS |
| H28 | env-isolation | env-automation token templates: node-250 admin-private hidden | carol_enva | `GET /api/v1/cluster/templates?limit=500` | 200 no node-250 admin-private templates | 200 | PASS |
| H29 | env-isolation | env-automation token images: node-250 admin-private hidden | carol_enva | `GET /api/v1/cluster/images?limit=500` | 200 excludes admin images | 200 | PASS |
| H30 | env-isolation | env-automation token secrets: node-250 admin-private hidden | carol_enva | `GET /api/v1/cluster/secrets?limit=500` | 200 excludes admin secrets | 200 | PASS |
| H31 | env-isolation | env-automation token denied: networks | carol_enva | `GET /api/v1/cluster/networks?limit=500` | 403 forbidden | 403 | PASS |
| H32 | env-isolation | env-automation token denied: instances | carol_enva | `GET /api/v1/cluster/instances?limit=500` | 403 forbidden | 403 | PASS |
| H33 | env-isolation | env-automation token denied: nodes | carol_enva | `GET /api/v1/nodes` | 403 forbidden | 403 | PASS |
| H34 | env-isolation | env-automation token denied: node-tasks | carol_enva | `GET /api/v1/cluster/node-tasks` | 403 forbidden | 403 | PASS |
| H35 | env-isolation | env-automation token denied: health | carol_enva | `GET /api/v1/cluster/health` | 403 forbidden | 403 | PASS |
| H36 | env-isolation | env-automation token denied: proxy template collection | carol_enva | `GET /api/v1/nodes/node-250/proxy/api/v1/template` | 403 forbidden | 403 | PASS |
| H37 | env-isolation | env-automation token denied: proxy bob-private template item | carol_enva | `GET /api/v1/nodes/node-250/proxy/api/v1/template/pp250-5acb2d-tpl` | 404 resource_not_found | 404 | PASS |
| H38 | env-isolation | env-automation token denied: proxy legacy /api/instance | carol_enva | `GET /api/v1/nodes/node-250/proxy/api/instance` | 403 forbidden | 403 | PASS |
| H39 | env-isolation | env-automation token denied: proxy image item (no image scope) | carol_enva | `GET /api/v1/nodes/node-250/proxy/api/v1/image/jammy` | 403 forbidden: the token scope does not allow this image operation | 403 | PASS |
| H40 | env-isolation | env-automation token tasks: own tasks only | carol_enva | `GET /api/v1/cluster/tasks` | 200 only carol's tasks | 200 | PASS |
| H41 | env-isolation | env-automation token task detail of admin task is 403 | carol_enva | `GET /api/v1/cluster/tasks/ct-d8b448f0bece6185` | 403 forbidden | 403 | PASS |
| H42 | env-isolation | env-automation token /api/user is 403c (no cluster read) | carol_enva | `GET /api/user` | 403 JSON forbidden: cluster access required | 403 | PASS |
| H43 | env-isolation | env-automation token /api/v1/token is 403v | carol_enva | `GET /api/v1/token` | 403 JSON forbidden: administrator role and admin scope required | 403 | PASS |
| H44 | env-isolation | env-automation token /api/audit is 403c | carol_enva | `GET /api/audit` | 403 JSON forbidden: cluster access required | 403 | PASS |
| M1 | catalog-misc | owner-admin bob catalog copy passes auth but source==target -> 409 | bob_oa | `POST /api/v1/cluster/catalog/copy` | 409 source_equals_target (auth accepted; no copy) | 409 | PASS |
| M2 | catalog-misc | bob cluster:r token catalog copy is 403 (needs catalog:rw) | bob_cr | `POST /api/v1/cluster/catalog/copy` | 403 forbidden: catalog:rw or cluster:rw scope required | 403 | PASS |
| M3 | catalog-misc | env-automation token catalog copy is 403 (catalog:r only) | carol_enva | `POST /api/v1/cluster/catalog/copy` | 403 forbidden | 403 | PASS |
| M4 | catalog-misc | temp-admin catalog:r token catalog copy is 403 | padmin_cat | `POST /api/v1/cluster/catalog/copy` | 403 forbidden | 403 | PASS |
| M5 | catalog-misc | owner-admin bob cannot DELETE a datastore (no datastore scope) | bob_oa | `DELETE /api/v1/cluster/datastores/pp250-no-such-ds?node=node-250` | 403 forbidden: cluster:rw scope required | 403 | PASS |
| M6 | catalog-misc | bob cluster:r token cannot DELETE a datastore | bob_cr | `DELETE /api/v1/cluster/datastores/pp250-no-such-ds?node=node-250` | 403 forbidden | 403 | PASS |
| M7 | catalog-misc | owner-admin bob reads manager catalog auth status | bob_oa | `GET /api/v1/catalog/auth` | 200 credential status metadata | 200 | PASS |
| M8 | catalog-misc | bob cluster:r token reads manager catalog auth status | bob_cr | `GET /api/v1/catalog/auth` | 200 credential status metadata | 200 | PASS |
| M9 | catalog-misc | env-automation token reads manager catalog auth status | carol_enva | `GET /api/v1/catalog/auth` | 200 credential status metadata | 200 | PASS |
| M10 | catalog-misc | Password guest session cannot read manager catalog auth status | carol_sess | `GET /api/v1/catalog/auth` | 403 forbidden (session not admin) | 403 | PASS |
| M11 | catalog-misc | daniel token-login session reads manager catalog auth status (catalog scopes apply) | daniel | `GET /api/v1/catalog/auth` | 200 status metadata (token-login session carries catalog:rw; matrix case 15's 'daniel 403' is stale) | 200 | PASS |
| I1 | audit | Anonymous GET /api/audit is 401 plain | anon | `GET /api/audit` | 401 plain Authorization Required (middleware; no handler Cache-Control) | 401 | PASS |
| I2 | audit | Anonymous GET /api/audit/meta is 401 | anon | `GET /api/audit/meta` | 401 plain | 401 | PASS |
| I3 | audit | Anonymous GET /api/audit/export is 401 | anon | `GET /api/audit/export` | 401 plain | 401 | PASS |
| I4 | audit | Password guest session GET /api/audit is 403 JSON | carol_sess | `GET /api/audit` | 403 JSON forbidden: administrator access required; Cache-Control no-store | 403 | PASS |
| I5 | audit | Password guest session GET /api/audit/meta is 403 | carol_sess | `GET /api/audit/meta` | 403 JSON | 403 | PASS |
| I6 | audit | Password guest session GET /api/audit/export is 403 | carol_sess | `GET /api/audit/export` | 403 JSON | 403 | PASS |
| I7 | audit | owner-admin bob token GET /api/audit is 403c (no cluster read) | bob_oa | `GET /api/audit` | 403 JSON forbidden: cluster access required | 403 | PASS |
| I8 | audit | bob cluster:r token GET /api/audit is 403 JSON (role admin required) | bob_cr | `GET /api/audit` | 403 JSON forbidden: administrator access required | 403 | PASS |
| I9 | audit | temp-admin catalog:r token GET /api/audit is 403c (no cluster read) | padmin_cat | `GET /api/audit` | 403 JSON forbidden: cluster access required | 403 | PASS |
| I10 | audit | temp-admin catalog:r token GET /api/audit/meta is 403c | padmin_cat | `GET /api/audit/meta` | 403 JSON forbidden: cluster access required | 403 | PASS |
| I11 | audit | temp-admin cluster:r token GET /api/audit is 200 (admin role + cluster read) | padmin_cr | `GET /api/audit?limit=5` | 200 {items,metadata}; Cache-Control no-store | 200 | PASS |
| I12 | audit | temp-admin cluster:r token GET /api/audit/meta is 200 with users/actions/nodes | padmin_cr | `GET /api/audit/meta` | 200 {users,actions,nodes}; Cache-Control no-store | 200 | PASS |
| I13 | audit | temp-admin cluster:r token GET /api/audit/export is 200 CSV (11 columns) | padmin_cr | `GET /api/audit/export?limit=5` | 200 CSV header 11 cols; attachment; no-store | 200 | PASS |
| I14 | audit | temp-admin admin-scope token GET /api/audit is 200 | padmin_admin | `GET /api/audit?limit=5` | 200; no-store | 200 | PASS |
| I15 | audit | Admin session GET /api/audit is 200 with metadata; no-store | admin | `GET /api/audit?limit=5` | 200 {items,metadata}; Cache-Control no-store | 200 | PASS |
| I16 | audit | Admin session GET /api/audit/meta is 200 | admin | `GET /api/audit/meta` | 200 {users,actions,nodes}; no-store | 200 | PASS |
| I17 | audit | Admin session GET /api/audit/export is CSV attachment | admin | `GET /api/audit/export?limit=5` | 200 CSV; attachment; no-store | 200 | PASS |
| I18 | audit | Admin audit invalid filter limit=0 is 400 invalid_filter; no-store | admin | `GET /api/audit?limit=0` | 400 invalid_filter; no-store | 400 | PASS |
| I19 | audit | Admin audit limit=1 paging | admin | `GET /api/audit?limit=1&offset=0` | 200 at most 1 item; no-store | 200 | PASS |
| I20 | audit | Manager audit contains our proxy writes (q=<prefix>) | admin | `GET /api/audit?q=pp250-5acb2d&limit=100` | 200 records with node=node-250 and node.proxy.* actions | 200 | PASS |
| J1 | admin-token | Admin session lists manager users including temp users | admin | `GET /api/user` | 200 users include pp250-* temp users | 200 | PASS |
| J2 | admin-token | owner-admin bob token GET /api/user is 403c | bob_oa | `GET /api/user` | 403 JSON forbidden: cluster access required | 403 | PASS |
| J3 | admin-token | bob cluster:r token GET /api/user is 403 plain (role check only) | bob_cr | `GET /api/user` | 403 plain administrator access required | 403 | PASS |
| J4 | admin-token | Guest-owned admin-scope token GET /api/user is 403 plain (owner role guest) | bob_admin | `GET /api/user` | 403 plain administrator access required | 403 | PASS |
| J5 | admin-token | temp-admin catalog:r token GET /api/user is 403c | padmin_cat | `GET /api/user` | 403 JSON forbidden: cluster access required | 403 | PASS |
| J6 | admin-token | temp-admin cluster:r token GET /api/user is 200 (admin role + cluster read) | padmin_cr | `GET /api/user` | 200 (admin-role cluster:r token may use /api/user) | 200 | PASS |
| J7 | admin-token | temp-admin cluster:r token GET /api/v1/token is 403v (needs admin scope) | padmin_cr | `GET /api/v1/token` | 403 JSON forbidden: administrator role and admin scope required | 403 | PASS |
| J8 | admin-token | temp-admin cluster:r token POST /api/v1/nodes is 403 (needs cluster:rw) | padmin_cr | `POST /api/v1/nodes` | 403 forbidden: cluster:rw scope required | 403 | PASS |
| J9 | admin-token | temp-admin admin-scope token GET /api/user is 200 | padmin_admin | `GET /api/user` | 200 | 200 | PASS |
| J10 | admin-token | temp-admin admin-scope token GET /api/v1/token is 200 | padmin_admin | `GET /api/v1/token` | 200 token metadata (no plaintext) | 200 | PASS |
| J11 | admin-token | temp-admin admin-scope token POST /api/v1/nodes with empty body reaches validation | padmin_admin | `POST /api/v1/nodes` | 400 invalid_node (not 403: write authorized, invalid body, nothing created) | 400 | PASS |
| J12 | admin-token | temp-admin admin-scope token can proxy legacy /api/instance | padmin_admin | `GET /api/v1/nodes/node-250/proxy/api/instance` | 200 node legacy instance list (read-only) | 200 | PASS |
| J13 | admin-token | temp-admin admin-scope token /api/v1/token/self | padmin_admin | `GET /api/v1/token/self` | 200 scopes=[admin] groups=[] | 200 | PASS |
| J14 | admin-token | Guest-owned admin-scope token sees both nodes | bob_admin | `GET /api/v1/nodes` | 200 includes node-250,node-254 | 200 | PASS |
| J15 | admin-token | Guest-owned admin-scope token GET node-250 detail | bob_admin | `GET /api/v1/nodes/node-250` | 200 node-250 (owner filter bypassed by admin scope) | 200 | PASS |
| J16 | admin-token | Guest-owned admin-scope token sees all cluster instances | bob_admin | `GET /api/v1/cluster/instances?limit=500` | 200 includes pre-existing admin guests | 200 | PASS |
| J17 | admin-token | Guest-owned admin-scope token can proxy legacy /api/instance | bob_admin | `GET /api/v1/nodes/node-250/proxy/api/instance` | 200 node legacy instance list (admin scope bypasses proxy legacy guard) | 200 | PASS |
| J18 | admin-token | Guest-owned admin-scope token proxy GET admin-private template 2n is 200 | bob_admin | `GET /api/v1/nodes/node-250/proxy/api/v1/template/2n` | 200 (owner filter bypassed) | 200 | PASS |
| J19 | admin-token | Guest-owned admin-scope token GET /api/v1/token is 403 JSON (role guest) | bob_admin | `GET /api/v1/token` | 403 JSON forbidden: administrator role and admin scope required | 403 | PASS |
| J20 | admin-token | Guest-owned admin-scope token GET /api/audit is 403 JSON (role guest) | bob_admin | `GET /api/audit` | 403 JSON forbidden: administrator access required | 403 | PASS |
| J21 | admin-token | Guest-owned admin-scope token GET /api/v1/token/self | bob_admin | `GET /api/v1/token/self` | 200 scopes=[admin] | 200 | PASS |
| J22 | admin-token | P0 CHAIN: token minted via cluster:r token can proxy legacy /api/instance | bob_minted_admin | `GET /api/v1/nodes/node-250/proxy/api/instance` | 200 node legacy instance list | 200 | PASS |
| J23 | admin-token | P0 CHAIN: minted admin-scope token sees all nodes | bob_minted_admin | `GET /api/v1/nodes` | 200 includes node-250 | 200 | PASS |
| J24 | admin-token | P0 CHAIN: minted admin-scope token GET /api/user is 403 plain (role guest) | bob_minted_admin | `GET /api/user` | 403 plain administrator access required | 403 | PASS |
| J25 | admin-token | Guest-owned admin-scope token console for bob's guest | bob_admin | `GET /ui/console?node=node-250&id=2b21f1de-9b2b-4038-a5b9-8f2275e2118a` | 200 console page | 200 | PASS |
| J26 | admin-token | temp-admin cluster:r token tasks: admin task detail is 403 (own-User filter) | padmin_cr | `GET /api/v1/cluster/tasks/ct-d8b448f0bece6185` | 403 forbidden: task is outside the caller's permissions | 403 | PASS |
| J27 | admin-token | temp-admin cluster:r token task list excludes admin's tasks | padmin_cr | `GET /api/v1/cluster/tasks` | 200 only temp-admin tasks (empty) | 200 | PASS |
| J28 | admin-token | bob cluster:r token task list: own tasks only (empty), admin task detail 403 | bob_cr | `GET /api/v1/cluster/tasks` | 200 only bob tasks (empty) | 200 | PASS |
| J29 | admin-token | bob cluster:r token detail of admin task is 403 | bob_cr | `GET /api/v1/cluster/tasks/ct-d8b448f0bece6185` | 403 forbidden: task is outside the caller's permissions | 403 | PASS |
| K1 | legacy-proxy | Non-admin token bob_cr proxy /api/instance denied | bob_cr | `GET /api/v1/nodes/node-250/proxy/api/instance` | 403 forbidden: resource ownership is required | 403 | PASS |
| K2 | legacy-proxy | Non-admin token bob_cr proxy /api/network denied | bob_cr | `GET /api/v1/nodes/node-250/proxy/api/network` | 403 forbidden: resource ownership is required | 403 | PASS |
| K3 | legacy-proxy | Non-admin token bob_cr proxy /api/user denied | bob_cr | `GET /api/v1/nodes/node-250/proxy/api/user` | 403 forbidden: resource ownership is required | 403 | PASS |
| K4 | legacy-proxy | Non-admin token bob_cr proxy /api/audit denied | bob_cr | `GET /api/v1/nodes/node-250/proxy/api/audit` | 403 forbidden: resource ownership is required | 403 | PASS |
| K5 | legacy-proxy | Non-admin token bob_crw proxy /api/instance denied | bob_crw | `GET /api/v1/nodes/node-250/proxy/api/instance` | 403 forbidden: resource ownership is required | 403 | PASS |
| K6 | legacy-proxy | Non-admin token bob_oa proxy /api/instance denied | bob_oa | `GET /api/v1/nodes/node-250/proxy/api/instance` | 403 forbidden: resource ownership is required | 403 | PASS |
| K7 | legacy-proxy | Non-admin token bob_oa proxy /api/network denied | bob_oa | `GET /api/v1/nodes/node-250/proxy/api/network` | 403 forbidden: resource ownership is required | 403 | PASS |
| K8 | legacy-proxy | Non-admin token bob_oa proxy /api/user denied | bob_oa | `GET /api/v1/nodes/node-250/proxy/api/user` | 403 forbidden: resource ownership is required | 403 | PASS |
| K9 | legacy-proxy | Non-admin token bob_oa proxy /api/bridge denied | bob_oa | `GET /api/v1/nodes/node-250/proxy/api/bridge` | 403 forbidden: resource ownership is required | 403 | PASS |
| K10 | legacy-proxy | Non-admin token bob_cr proxy /api/v1/task denied | bob_cr | `GET /api/v1/nodes/node-250/proxy/api/v1/task` | 403 forbidden: resource ownership is required | 403 | PASS |
| K11 | legacy-proxy | Non-admin token bob_cr proxy /api/v1/audit denied | bob_cr | `GET /api/v1/nodes/node-250/proxy/api/v1/audit` | 403 forbidden: resource ownership is required | 403 | PASS |
| K12 | legacy-proxy | Non-admin token bob_cr proxy /api/v1/catalog/auth denied | bob_cr | `GET /api/v1/nodes/node-250/proxy/api/v1/catalog/auth` | 403 forbidden: resource ownership is required | 403 | PASS |
| K13 | legacy-proxy | Non-admin token bob_cr proxy /api/v1/node/instances denied | bob_cr | `GET /api/v1/nodes/node-250/proxy/api/v1/node/instances` | 403 forbidden: resource ownership is required | 403 | PASS |
| K14 | legacy-proxy | Non-admin token bob_cr proxy /api/v1/node/identity denied | bob_cr | `GET /api/v1/nodes/node-250/proxy/api/v1/node/identity` | 404 resource_not_found (node owner admin; cluster:r sees no nodes) | 404 | PASS |
| K15 | legacy-proxy | Password guest proxy legacy /api/instance is 403 JSON | carol_sess | `GET /api/v1/nodes/node-250/proxy/api/instance` | 403 forbidden: node proxy requires an administrator session or an API token | 403 | PASS |
| K16 | legacy-proxy | daniel token-login session proxy legacy /api/instance is 403 ownership | daniel | `GET /api/v1/nodes/node-250/proxy/api/instance` | 403 forbidden: resource ownership is required | 403 | PASS |
| K17 | legacy-proxy | Admin session proxy legacy /api/instance is 200 | admin | `GET /api/v1/nodes/node-250/proxy/api/instance` | 200 node legacy instance list (read-only) | 200 | PASS |
| K18 | legacy-proxy | Admin session proxy legacy /api/user is 200 | admin | `GET /api/v1/nodes/node-250/proxy/api/user` | 200 node legacy user list (read-only) | 200 | PASS |
| K19 | legacy-proxy | Anonymous proxy GET is 401 | anon | `GET /api/v1/nodes/node-250/proxy/api/instance` | 401 plain Authorization Required | 401 | PASS |
| K20 | legacy-proxy | Anonymous proxy GET v1 template item is 401 | anon | `GET /api/v1/nodes/node-250/proxy/api/v1/template/2n` | 401 plain | 401 | PASS |
| K21 | legacy-proxy | Manager cluster:r token directly on node-250 is 401 (separate token stores) | bob_cr | `GET /api/instance` | 401 plain Authorization Required on node-250 listener | 401 | PASS |
| K22 | legacy-proxy | Manager admin session cookie directly on node-250 is 401 | admin | `GET /api/instance` | 401 plain Authorization Required on node-250 listener | 401 | PASS |
| K23 | legacy-proxy | Manager admin-scope token directly on node-250 is 401 | padmin_admin | `GET /api/instance` | 401 plain Authorization Required | 401 | PASS |
| K24 | legacy-proxy | bob cluster:rw token proxy POST duplicate admin template 2n is rejected by node (409, no mutation) | bob_crw | `POST /api/v1/nodes/node-250/proxy/api/v1/template` | 409 already_exists (no overwrite; pre-existing template intact) | 409 | PASS |

## Environment notes

- Only disposable pp250-<prefix>-* users/resources on node-250 were created/written.
- node-254 was read-only; no node-254 resource was created/owned/deleted.
- Pre-existing node-250 resources and admin/daniel accounts/tokens were not modified.
- Token plaintexts and passwords are redacted from this file.
- Manager audit entries are append-only and cannot be removed by cleanup.
- Finalization: a third full run was aborted because flaky SSL handshakes made it exceed the time budget; its temp users/tokens were deleted and its pp250-f5a84a-guest/pp250-f5a84a-tpl resources were destroyed/deleted with the admin session. No pp250-f5a84a API resources remain.
- D8 and D9 hit transient transport errors in this run; both were re-tested live after the run in focused prefix pp250-retest (404 resource_not_found and 200 public key respectively) and are recorded as PASS above. The retest user/token/secret were removed.
- Final live scan: manager users admin/daniel, manager tokens tt/cc, no pp250 users/tokens, cluster/owners.json has no pp250 entries, node-250 API lists clean, pre-existing node-250 resources intact.

