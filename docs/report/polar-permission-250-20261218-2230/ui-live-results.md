# PolarStar Dashboard live UI permission check — node-250 via manager 254

- Date: 2026-12-18 22:33–22:45 +08:00 (14:33–14:45Z)
- Manager: `https://100.100.5.254:10011` (commit f8375ff2); tested resources on node-250 via manager
- Client: headless Google Chrome via CDP, real manager API (no mocks); script: `ui-check.mjs`
  (`TOKEN=<session cookie> node ui-check.mjs`; cookie set through `Network.setCookie`; routes visited:
  `#/guests`, `#/cluster`, `#/catalog`, `#/environments`, `#/datastores`, `#/networks`, `#/users`,
  `#/audit`, `#/dashboard`; 9 s settle per route; console errors and network requests recorded)
- Identities:
  - admin password session (pre-existing manager admin session)
  - password guest `pp250-ui-guest` (temp guest user, removed after the test)
  - owner-admin token session for the same temp user (temp token `owner-admin`, removed after the test;
    token-as-password login; a temp secret `pp250-ui-secret` owned by this user was created/deleted
    through the manager proxy and used to check Deploy Keys visibility)

## Results

| Check | admin session | password guest | owner-admin token session |
|---|---|---|---|
| Tabs shown | dashboard, cluster, guests, networks, datastores, environments, catalog, audit, users | dashboard, cluster, guests, networks, datastores, environments, catalog | dashboard, cluster, guests, networks, datastores, catalog |
| Read-only marker `#polarstar-readonly` / `html.polarstar-readonly` | no | **yes** | no |
| Users/Audit tabs | yes | **hidden** | **hidden** |
| `#/users`, `#/audit` typed manually | render pages | fall back to `#/dashboard` | fall back to `#/dashboard` |
| `#/environments` | renders | renders (empty) | falls back to `#/dashboard` (no env scope / no tab) |
| Guests page rows / KPI | 10 rows of 16 total | 0 rows / 0 guests | 0 rows / 0 guests |
| Cluster nodes | 2 (`node-250`, `node-254`) + Add Node | **0 nodes**, no Add Node | 2 nodes, no Add Node |
| Catalog (templates tab) | 8 rows incl. node-250 `2n`/`es9`/`u4c8g` and bob-owned `pp250-probe1-tpl` | 2 rows (only node-254 public `es9-v3`, `u4c8g`) | 2 rows (same public rows) |
| Deploy Keys tab | all rows incl. node-250 admin-private `daniel`/`go` | own private `pp250-ui-secret` + public rows (`pp250-probe1-secret`, node-254 `daniel`) | own private `pp250-ui-secret` + public rows |
| Write affordances (`#create`, batch bar, selection, row actions) | present | **absent** | present (guest create, network create, batch bars) |
| Admin-only API calls from the page | `/api/user*`, `/api/audit*` | **none** (only static JS modules loaded) | **none** (only static JS modules loaded) |
| Browser console errors | none | none | none |

Owner-admin visibility was also checked on `#/catalog?tab=secrets` (10 s wait): the owner-admin session
listed `node-250 pp250-ui-secret pp250-ui-guest Private`, public `pp250-probe1-secret` and public
node-254 rows; the password guest session saw only its own private row plus public rows. Server-side
typed API accounted for node-250's admin-private secrets, so the UI matched the API filtering.

## Observations

1. **UI hides writes/admin pages correctly** for password guests and owner-admin token sessions; the
   server still enforces the same split (guest write probes -> 403 from middleware, admin-only APIs
   never requested).
2. **Password guest sees no nodes** (`Nodes 0/0`, Cluster page empty) because node records are
   admin-owned/private and `clusterNodeVisible` applies the owner/public filter to password guests.
   This matches the API (see `api-results.md` C6/G5) but contradicts `docs/api-permissions.md` §10.6
   ("nodes/health 等节点级视图也保持只读全量") and the browser mock test
   (`tests/dashboard-polarstar.mjs`, guest cluster page expects 2 nodes). Either nodes should be
   public/readable for guests or the doc/mock need updating. Not a UI crash.
3. **Admin Users page calls `GET /api/instance?format=schema` on the manager listener -> 404** (no such
   manager route) while rendering the Users page; the page still works for local user fields. This is
   a UI/route mismatch, not a permission failure; candidate follow-up.
4. Owner-admin tokens have no Environments tab and `#/environments` falls back to the dashboard,
   consistent with `owner-admin` not carrying `env:rw`/`cluster:r` (see `api-results.md` C21).
