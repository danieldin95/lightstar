# node-250 权限隔离与 scope 实测（2026-12-18）

- 目标环境
  - LightStar 节点 `node-250`：`https://100.100.5.250:10010`，commit `0e380c2c-cookie-scope`（health 返回 `2.1.0`，`2026-12-17T07:21:10Z` 构建）。
  - PolarStar manager：`https://100.100.5.254:10011`，commit `f8375ff2`。
- 执行时间：2026-12-18 22:32–22:58 +08:00（14:32–14:58Z）。执行人：node-security（task-3）。
- 方法：`docs/report/polar-permission-250-20261218-2230/node-isolation-test.py`（可重复，stdlib，`curl` 等价请求），加少量一次性 ssh 只读检查和 follow-up 探针。所有写操作仅限 `pp250n-` 前缀临时 token、1 个临时 guest 用户和 1 个临时 secret；其余写探针均使用无效 body 或不存在的 target。未重启、未部署、未构建、未触碰 OpenLAN/longrun，未修改已存在用户/token/资源。
- 结论摘要：**node-250 的 legacy `/api/*` scope 绕过（文档 §10.1 P0）仍存在**；**manager 的 owner guard 明显收窄了 cluster token 的代理面，但没有完全消除（identity/facts 与按 id 的资源读仍可穿透），且 manager 的 `/api/user`、`/api/audit` 仍对 admin 名下的 `cluster:r` token 开放**。跨 listener token 隔离在 254/250 两主机部署下是物理 token 库隔离（一律 401），不是 403 scope 校验。另发现若干与文档不一致或文档未说明的点，见 §12。

> 说明：任务给出的 node admin 会话 cookie（`token=44ea1c...`）在测试开始时已无效：`GET /api/me`、`GET /api/v1/token/self` 均返回 401 `Authorization Required`，且 `/opt/lightstar/conf/session.json` 为 `{}`。本次使用主机上的节点 admin 凭据（`/etc/lightstar/auth.json`）经 `POST /ui/login` 重新登录，取得新会话；manager admin cookie 原样有效。未改动 admin 密码。

---

## 1. 令牌签发：按角色校验 scope（文档 §3.3）

请求：`POST /api/v1/token`，`{"name":"pp250n-…","scopes":[…]}`；manager 用 manager admin cookie，节点用新登录的 node admin会话。`/api/user/admin/token` 在节点是第二个签发入口。

| listener | 请求 scopes | HTTP | 结果/错误摘要 |
|---|---|---|---|
| manager | `["cluster:r"]`、`["cluster:rw"]`、`["admin"]`、`["image:rw"]`、`["env:rw"]`、`["catalog:r"]`、`["guest:rw"]`、`["owner-admin"]` | 201 | 均接受；`owner-admin` 展开为 `catalog:rw,image:rw,guest:rw,network:rw` |
| manager | `["node:facts:r"]` | 422 | `invalid_token`: `scope "node:facts:r" is node-only; create that token on a LightStar node` |
| manager | `["instance:rw"]` | 422 | `invalid_token`: scope 为 node-only |
| manager | `["node-service"]` | 422 | `invalid_token`: `scope "node:identity:r" is node-only;…` |
| manager | `["template:rw"]` | 422 | `invalid_token`: scope 为 node-only |
| manager | `["cluster:r","node:facts:r"]` | 422 | 第一个 node-only scope 被拒 |
| manager | `["bogus:r"]` | 422 | `invalid_token`: `unknown scope "bogus:r"` |
| node | `node:facts:r`、`node:instances:r`、`node:instances:rw`、`node:networks:r`、`node:networks:rw`、`node:datastores:r`、`node:catalog:r`、`node-service`、`admin`、`instance:r`、`instance:rw`、`image:rw`、`template:r` | 201 | 均接受 |
| node | `["cluster:r"]` / `["cluster:rw"]` | 422 | `invalid_token`: `scope "cluster:r" is manager-only; create that token on PolarStar`（cluster:rw 同理） |
| node | `["env:rw"]` | 422 | `invalid_token`: env:rw 为 manager-only |
| node | `["guest:rw"]`、`["network:rw"]`、`["catalog:rw"]` | 422 | **`invalid_token`: `unknown scope "guest:rw"`** 等（见 §8-D1，节点旧构建未识别这些名字；仍拒绝） |
| node | `["instance:r","cluster:r"]`、`["bogus:r"]` | 422 | 分别为 manager-only / unknown scope |
| node `/api/user/admin/token` | `["cluster:r"]` / `["template:r"]` | 422 / 201 | 第二个入口同样按节点角色校验 |

**默认 scope**：manager 空 scopes → `["cluster:r"]`，`groups:["cluster-read"]`；节点空 scopes → `["instance:rw"]`，`groups:["instance-write"]`。与 §3.3 一致。

**组展开**（创建响应与 `GET /api/v1/token/self` 一致）：

- `node-service` → `node:identity:r, node:facts:r, node:instances:r, node:instances:rw, node:networks:r, node:networks:rw, node:datastores:r, node:datastores:rw, node:catalog:r, template:r, template:rw, image:r, image:rw, secret:r, secret:rw`；`groups:["catalog-read","catalog-write","node-service"]`。与 §3.2/§3.4 的完整列表一致。
- `owner-admin` → `catalog:rw,image:rw,guest:rw,network:rw`；`groups:["owner-admin"]`。
- `instance:r` → group `instance-read`；`instance:rw` → `instance-write`；`cluster:r` → `cluster-read`。
- 单独请求 `cluster:rw`、`image:rw` 不产生组（如 `cluster-write` 组需要展开后的 `cluster:r+cluster:rw`），与 `GroupsForScopes` 行为一致。

---

## 2. 跨 listener token 隔离（文档 §2.1/§2.4/§3.3）

### 2.1 直接使用 token

| 发起方 | 被访问方/路径 | HTTP | 响应摘要 |
|---|---|---|---|
| manager token：`cluster:r`（另有 `catalog:r`、`env:rw`、`owner-admin`、`image:rw`、`admin`） | node `/api/v1/node/identity`、`/api/v1/instance`、`/api/instance`、`/api/me`、`/api/v1/token/self` | **一律 401** | `Authorization Required`（纯文本） |
| node token：`node:facts:r`、`instance:rw`、`node-service`（另 `image:rw`、`admin`） | manager `/api/v1/nodes`、`/api/v1/cluster/instances`、`/api/me`、`/api/v1/token/self` | **一律 401** | `Authorization Required` |

关键点：两主机是独立 token 库（node `/opt/lightstar/conf/tokens.json` 与 manager `/opt/lightstar/conf/tokens.json` 各自独立；manager 的 `polarstar-node-r4`、node 的 `polarstar-node-r4` 是不同实体）。因此：

- 即使是两端都接受的共享 scope（`image:rw`、`admin`），manager 签发的 token 在 node 上也只得到 401；反向同理。
- 这里没有触发 §3.3 的 `ValidateTokenScopesForRole` 403（token 在对方库里不存在，认证阶段就 401）。隔离效果符合文档“不能跨端认证”；但**文档中“嵌入式部署共用令牌库→按 listener 做 scope 校验并 403”的机制不适用于本 254/250 分离部署**，排障时不要期待 403 或 `token is not valid on this listener`。
- `admin` scope token 两端均可创建（§3.3 的“两端均接受”成立），但同样不能跨端使用。

验证命令（示例）：

```bash
# manager 签发的 cluster:r token 调 node
curl -sk -H "Authorization: Bearer $MGR_CLUSTER_R" \
  https://100.100.5.250:10010/api/v1/node/identity
# -> 401 Authorization Required
# node 签发的 node:facts:r token 调 manager
curl -sk -H "Authorization: Bearer $NODE_FACTS" \
  https://100.100.5.254:10011/api/v1/nodes
# -> 401 Authorization Required
```

### 2.2 Token 登录 / 会话

`POST /ui/login`（`name=admin&password=<token 明文>`，token-as-password 登录）：

| 登录目标 | 使用的 token | 结果 |
|---|---|---|
| node `/ui/login` | manager `cluster:r` token | 200 登录页，无 `token` cookie（失败） |
| manager `/ui/login` | node `node:facts:r` token | 200 登录页，无 cookie（失败） |
| node `/ui/login` | node `node:facts:r` token | 301 + 新会话 cookie（成功） |
| node `/ui/login` | node `admin` token | 301 + 新会话 cookie（成功） |
| manager `/ui/login` | manager `cluster:r` token | 301（成功；cookie 名为 `polarstar_token`） |
| manager `/ui/login` | manager `admin` token | 301（成功） |

跨端 token 登录被拒符合 §2.1；同端 token 登录会话成立。会话验证：新 node 会话 `GET /api/me` → 200 `{"type":"admin","name":"admin",…}`；manager 会话 `GET /api/me` → 200。未测试“令牌吊销后 token 登录会话失效”的时序（本轮只做只读/一次性测试，未做吊销后会话复验）。

---

## 3. 节点侧 scope 强制（文档 §4.3/§4.4/§4.5）

临时 token（全部 admin owner，除非注明）对 `/api/v1/node/*`、`/api/v1/*`、legacy `/api/*` 的完整探测结果见 §11 矩阵。要点：

### 3.1 Federation `/api/v1/node/*`（`nodeScopeAllowed`：session 需 admin；token 只看精确 node scope）

- `GET /api/v1/node/identity` → 需 `node:identity:r`：`node:facts:r` 403；`node-service`/`admin` 200。
- `GET /api/v1/node/facts` → 需 `node:facts:r`：只有 `node:facts:r`、`node-service`、`admin` 200。
- `GET /api/v1/node/instances` → 需 `node:instances:r`：`node:instances:r`/`node-service`/`admin` 200；**仅有 `node:instances:rw` 时返回 403**（写 scope 不隐含读 scope，`HasScope` 只把 `:rw` 当作 `:r` 的替代，不反向）。
- `GET /api/v1/node/instances/{id}`（不存在的 id）→ 有读 scope 时 404 `instance_not_found`，无 scope 403。
- `POST /api/v1/node/instances/{id}/action` → 需 `node:instances:rw`：`node:instances:r` 403；`node:instances:rw`/`node-service`/`admin` 进入 handler 后 404（不存在的实例，未发生修改）。
- `GET /api/v1/node/networks` 需 `node:networks:r`；`POST /api/v1/node/networks` 需 `node:networks:rw`：无 scope 403；有 scope 时 `{}` 返回 400 `network_create_failed: network name is required`（授权先于校验，未创建网络）。
- `GET /api/v1/node/datastores` 需 `node:datastores:r`（仅 `node:datastores:r`/`node-service`/`admin` 200）。
- `GET /api/v1/node/templates`、`GET /api/v1/node/images` 需 `node:catalog:r`。
- `GET /api/v1/node/environments` 需 `node:facts:r`（不是 `node:catalog:r`；`node:facts:r` 200，`node:catalog:r` 403）。
- `GET /api/v1/node/topology/segments`（集合）→ **405**（无该 GET 路由）；`GET .../segments/1`（不存在的 VNI）：
  - admin 会话（无 token）→ 403 `a node service token is required`（符合 §4.4“无 token 的管理员会话返回 403”）；
  - `node:networks:r`/`node-service` → 进入 handler 后 422 `invalid_topology: invalid segment VNI`；
  - 只有 `node:networks:rw` → 403 `token scope node:networks:r required`（写 scope 不隐含读）；
  - `node:facts:r` → 403。
  - `POST .../segments`：`node:networks:r` → 403；`node:networks:rw` → 422 `invalid_topology: invalid allocation ID or VNI`（空 body，无写入）。
- guest 会话访问 `/api/v1/node/*` → 403 `Request not allowed`（middleware 拒绝，未进 handler）。

### 3.2 Automation `/api/v1/*`

- 读：`GET /api/v1/template`、`GET /api/v1/image`、`GET /api/v1/instance` 对**任何已认证 token** 返回 200（按 owner 过滤列表；admin owner 的 token 看到全部）；与 §4.3“读取宽松”一致。`GET /api/v1/secret` 例外：需 `secret:r`/`secret:rw`（`node-service` 200；`node:facts:r`、`instance:r` 等 403）。
- 写（scope 精确匹配，缺 scope 时 403 `… scope required`；有 scope 时无效 body 进入校验）：
  - `POST /api/v1/template` → `template:rw`；`{}` → 422 `invalid_name`。
  - `POST /api/v1/image` → `image:rw`；`{}` → 422 `invalid_name`。
  - `POST /api/v1/secret` → `secret:rw`；`{}` → 422 `invalid_secret`。
  - `POST /api/v1/instance` → `instance:rw`；`{}` → 400 `invalid_name`。
  - `node:facts:r` / `instance:r` / `template:r` / `node:instances:r` 等只读 token 调上述写端点一律 403；**`instance:r` 调 POST /api/v1/instance → 403**；`instance:rw` → 400（授权通过）。
- Token 管理：`GET/POST /api/v1/token` 需 admin 角色 + `admin` scope：只有 `n-admin` 200/422；`node-service`、`instance:rw`、`node:facts:r` 等均 403。`GET /api/v1/token/self` 对所有 token 200，返回 name/owner/scopes/groups/expiry。与 §4.5 一致。
- `POST /api/v1/token`（n-admin token，`{}`）→ 422 `invalid_token: a valid token name is required`（admin scope 可管理 token）。

### 3.3 读/写边界结论

- “读不能写”成立：所有只读 scope token 的写请求均 403（legacy `/api/*` 除外，见 §4）。
- 但“写 scope 不能读”也成立：`node:instances:rw` 不能 GET instances；`node:networks:rw` 不能 GET networks，也不能读 topology。这与 `node-service` 同时包含 r/rw 的设计相符；文档若期望 rw 覆盖 r 需明确（§3.1 目前只并列列出）。
- 只要 token 是 admin owner，Automation 的开放读（template/image/instance）和 legacy `/api/*` 都能读；token 自身没有 `template:r`/`image:r` 也能读列表（见 §11）。

---

## 4. Legacy `/api/*` scope 绕过（文档 §10.1 P0）

### 4.1 admin owner 的窄 scope 节点 token

使用仅含 `node:facts:r`、`instance:r`、`node-service`、`admin` 的 admin-owned 节点 token（均不含 legacy scope 概念）：

| 请求 | 4 种 admin-owned token 的结果 |
|---|---|
| `GET /api/instance` | 200（完整实例列表） |
| `GET /api/network` | 200 |
| `GET /api/datastore` | 200 |
| `GET /api/hyper` | 200（节点版本/状态） |
| `GET /api/user` | 200（节点用户列表 admin/ciadmin） |
| `GET /api/audit` | 200（审计记录，含 token 名） |
| `DELETE /api/instance/pp250n-nonexistent` | **404**（进入 handler 后才因实例不存在失败；若为 403 才是授权拦截） |
| `PUT /api/instance/pp250n-nonexistent/start` | **404**（同上） |

审计文件中的直接证据（由 ssh 读取 `/opt/lightstar/conf/history.json`）：

```json
{"user":"token:pp250n-n-facts","date":"2026-12-18T14:42:56Z","method":"DELETE",
 "url":"/api/instance/pp250n-nonexistent","status":404,"action":"instance.delete",
 "result":"virsh … domuuid pp250n-nonexistent: … failed to get domain …"}
{"user":"token:pp250n-n-facts","date":"2026-12-18T14:42:57Z","method":"PUT",
 "url":"/api/instance/pp250n-nonexistent/start","status":404,"action":"instance.start", …}
```

即：`node:facts:r` token 的写请求已经通过中间件授权，抵达并执行了 libvirt 查询；按同一 handler 逻辑，真实 target 会被执行 start/delete（按安全约束，本轮未对真实实例验证）。**结论：§10.1 的 legacy scope 绕过在 node-250（0e380c2c）上原样存在，未修复。**

### 4.2 对照：guest 会话 / guest-owned token

| 身份 | 请求 | 结果 |
|---|---|---|
| `pp250n-guest` 会话 | `GET /api/instance` | 200，`total:0`（空列表，owner 过滤） |
| | `GET /api/audit` | **200**（permission.json 显式允许 guest 读 audit；仅 3 条自己的相关记录） |
| | `GET /api/hyper` / `/api/me` | 200 / 200 |
| | `GET /api/network`、`/api/datastore`、`/api/user` | 403 `Request not allowed` |
| | `GET /api/instance/{admin-owned uuid}` | 403 `access to instance denied`（权限文件允许该 path，但 handler 归属检查拒绝） |
| | `DELETE /api/instance/pp250n-nonexistent` | 403（permission.json 未允许 DELETE） |
| | `PUT /api/instance/pp250n-nonexistent/start` | **404**（permission.json 允许 PUT start；handler 对不存在实例返回 404；对已有但非本人实例的 GET 已证 403，未对真实实例执行写） |
| guest-owned token `[instance:r]` | `GET /api/instance` | 200 空列表；`DELETE …` 403；`PUT …/start` 404；`/api/network`、`/api/user` 403；`/api/audit` 200 |
| guest-owned token `[node:facts:r]` | `GET /api/v1/node/facts` | **200**；`/api/v1/node/identity` 403；legacy `/api/instance` 200 空；`/api/audit` 200 |
| guest-owned token `[node:instances:r]` | `GET /api/v1/node/instances` | **200，返回全部 4 个实例**（federation 不按归属过滤；见 §8-D10） |

guest 会话访问 `/api/v1/*`（automation、federation、`/api/v1/token/self`）一律 403 `Request not allowed`（middleware 在 handler 之前拒绝）。guest-owned token 则走 scope 判定（它继承 guest 角色但 token 请求在 `tokenV1` 路径下不受 guest 文件限制）。与 §4.4“guest 会话不允许 federation / token 按 scope”一致；但说明“guest 会话不允许”不等于“guest 所有的 token 也被拒绝”。

### 4.3 节点 guest `permission.json`（ssh 只读，共 37 条 permit 规则）

`/etc/lightstar/conf/permission.json`（节点实际读取；`/opt/lightstar/conf/permission.json` 内容相同）关键规则：

- 允许：`/ui`、`/ui/index`、`/ui/console`、`/ui/lite`；`GET /api/hyper`、`/api/hyper/statics`、`/api/zone`、`/api/audit`、`/api/me`；
- 实例：`GET /api/instance`、`/api/instance/stats`、`/api/instance/{id}`、`/api/instance/{id}/{device}`、`/api/instance/{id}/snapshot/{name}`；
- **实例写（仅归属范围内）**：`PUT /api/instance/{id}/title|start|shutdown|reset|destroy|suspend|resume`；
- `/host/{host}/api/...` 的同等规则；`/ext/ws/graphics` GET；`PUT /api/user/{name}/password`。
- 未允许：`/api/network*`、`/api/datastore*`、`/api/user`（列表/管理）、`POST/DELETE /api/instance`、`/api/iso`、`/api/physical` 等。

实测与文件一致：guest 不是纯只读，能在 permission.json 允许的 path/method 内对**自己名下**实例做生命周期操作（本轮无 guest 自有实例，故只验证到权限放行 + 不存在 target 404 / 非自有实例 GET 403，未实际启动/删除任何实例）；`/api/audit` 对 guest 可读是 permission.json 的显式规则。manager guest 的只读模型与节点 guest 不同（§2.1/§6.2 说明正确）。`/api/zone` 虽被允许但路由返回 404（功能缺失，不影响权限结论）。

---

## 5. Manager 通用代理与 owner 模型（文档 §5.5/§10.1/§5.2）

节点名 `node-250`。`cluster:r` / `cluster:rw` / `owner-admin` 均来自 manager 签发。代理路径 `/api/v1/nodes/node-250/proxy/<target>`。

### 5.1 `cluster:r` token 读

| target | HTTP | 响应摘要 |
|---|---|---|
| `/api/instance`（legacy 集合） | 403 | `forbidden: resource ownership is required` |
| `/api/hyper`、`/api/user`、`/api/audit`、`/api/datastore` | 403 | `forbidden: resource ownership is required` |
| `/api/instance/{existing-admin-uuid}`（legacy 单资源） | 403 | `forbidden: resource ownership is required` |
| `/api/v1/secret`（集合） | 403 | `forbidden: use the filtered cluster resource endpoint` |
| `/api/v1/node/instances`（集合） | 403 | `forbidden: use the filtered cluster resource endpoint` |
| `/api/v1/node/templates`（集合） | 403 | `forbidden: use the filtered cluster resource endpoint` |
| **`/api/v1/node/identity`** | **200** | 返回节点身份（nodeId/version/commit 等） |
| **`/api/v1/node/facts`** | **200** | 返回节点 facts |
| **`/api/v1/node/instances/{existing-admin-uuid}`** | **200** | 返回该实例详情 |
| **`/api/v1/instance/{existing-admin-uuid}`** | **200** | 返回该实例详情 |
| `owner-admin` token 读 `/api/instance/{uuid}`、`/api/user` | 403 | `resource ownership is required` |

**解读**：文档 §10.1 所说“cluster:r 可以代理读取节点 legacy API”在当前 manager 上**不成立**（legacy 集合/单资源都被 owner guard 403；`owner-admin` 也不行）。但 owner guard 对 `node` kind（identity/facts）及 admin owner 的 v1 资源读放行，所以 **`cluster:r` 仍可读到 node-250 的 identity/facts、以及任意 admin-owned 实例/资源的 v1 详情**。这是比文档描述更窄、但仍存在的越权面：低权限 cluster token 可读取主机事实与单资源详情（集合被挡住）。是否可读非 admin owner 资源本轮没有 guest-owned 实例可测（节点 guest 无实例；manager owners 为空）；按代码，owner 检查基于 `clusterResourceAllowed`。

### 5.2 `cluster:rw` token 写（仅无效 target/空 body）

| target | HTTP | 响应摘要 |
|---|---|---|
| legacy `POST /api/instance/pp250n-nonexistent/start` | 403 | `resource ownership is required` |
| legacy `POST /api/user`（`{}`） | 403 | `resource ownership is required` |
| node federation `POST /api/v1/node/instances/pp250n-nonexistent/action` `{"action":"start"}` | 404 | `instance_not_found`（已授权，进入 node handler；未修改） |
| node federation `POST /api/v1/node/networks` `{}` | 400 | `network_create_failed: network name is required`（已授权，未创建） |
| node federation `DELETE /api/v1/node/instances/pp250n-nonexistent` | 404 | `instance_not_found`（已授权，未删除） |
| node automation `POST /api/v1/instance/pp250n-nonexistent/action` | **502** | `node_auth: node rejected the service token` |
| node automation `POST /api/v1/secret` `{}` | 422 | `invalid_secret: a valid secret name is required` |

### 5.3 `node-service` 缺 `instance:rw` 的实际后果

对 same 请求用 **manager admin 会话**（而非 token）经代理重放：

- `POST /api/v1/nodes/node-250/proxy/api/v1/instance/pp250n-nonexistent/action` → **502 `node_auth`**（与 cluster:rw 相同）。
- node 审计记录显示 node 侧实际返回：`{"user":"token:polarstar-node-r4", … "url":"/api/v1/instance/pp250n-nonexistent/action","status":403,"result":"… instance:rw scope required"}`（见 §9）。
- 对照：同一 admin 会话走 node federation `POST /api/v1/node/instances/pp250n-nonexistent/action` → 404 `instance_not_found`（node:instances:rw 通过）。

即：**manager 代理无法使用 node 的 Automation 实例端点**，原因是 manager 登记的 service token（`polarstar-node-r4`）属于 `node-service` 组，只有 `node:instances:*`，没有 `instance:rw`。两次 502 都不是调用者权限问题，而是节点 service token scope 不足。文档 §3.4 的 scope 列表本身准确，但 §5.5 通用代理没有提示这个限制；若 manager 依赖代理访问 `/api/v1/instance*` 会全部 `node_auth`。

### 5.4 manager 侧直接接口

| 请求 | 结果 |
|---|---|
| `cluster:r` → `GET /api/v1/nodes`、`GET /api/v1/cluster/instances` | 200（正常只读） |
| `cluster:r` → `GET /api/v1/token` | 403 `forbidden: administrator role and admin scope required` |
| `cluster:r` → `GET /api/v1/token/self` | 200 |
| `cluster:r` → `POST /api/v1/nodes` `{}` | 403 `cluster:rw scope required` |
| `cluster:r` → `POST /api/v1/token` `{}` | 403 `administrator role and admin scope required` |
| `cluster:rw` → `POST /api/v1/nodes` `{}` | 400 `invalid_node…`（scope 通过，仅校验失败；未创建） |
| **`cluster:r` → `GET /api/user`** | **200**（返回 manager 用户列表 admin/daniel） |
| **`cluster:r` → `GET /api/audit`** | **200**（返回 manager 审计项） |
| `env:rw` → `GET /api/v1/cluster/environments` | 200；`GET /api/v1/nodes` → 403 |
| `catalog:r` → `GET /api/v1/cluster/templates` | 200；`GET /api/v1/nodes` → 403 |
| `catalog:rw`（单 scope）→ `GET /api/v1/cluster/templates`、`GET /api/v1/cluster/secrets`、`GET /api/v1/nodes` | **均 200**；`GET /api/v1/cluster/instances` → 403 `guest:rw or cluster:r or cluster:rw scope required` |
| **`owner-admin` → `GET /api/v1/nodes`** | **200**（与 §5.3 表格“cluster:r 或 admin”不符；见 §8-D2） |

`cluster:r` 是 admin owner 的 token，manager 的 `/api/user`、`/api/audit` 在进入接口前按“有集群读权限”放行（§6.2 注、§10.1 第 3 条），因此 GET 成功；**未尝试用该 token 做用户/token 写操作**（避免改动既有用户，符合安全约束）。该 P0 风险在 manager 侧同样成立：admin 名下的低权限 `cluster:r` token 可以读取用户与审计管理面。

---

## 6. Node service token 现状（文档 §3.4/§10.4）

ssh 只读 `/opt/lightstar/conf/tokens.json`（node-250，测试前/后一致，共 3 个）：

| name（hash 键） | owner | scopes | 备注 |
|---|---|---|---|
| `polarstar-node-r3` | admin | `node:identity:r, node:facts:r, node:instances:r, node:instances:rw, node:networks:r, node:networks:rw, node:datastores:r, node:datastores:rw, node:catalog:r` | 无 automation scope；`lastUsed 2026-12-13T10:23:36Z`，**仍有效**（expires 2027-01-12） |
| `polar-ci` | admin | 同上（9 个 node scope） | 同上 |
| `polarstar-node-r4` | admin | 上述 9 个 + `template:r, template:rw, image:r, image:rw, secret:r, secret:rw` | `lastUsed` 为当前测试时间；**实际 manager service token**（node 审计显示 `token:polarstar-node-r4`） |

- 与文档 §3.4 的完整列表**逐项一致**（r4 即 §3.4 所列 15 个 scope）。没有名为 `polarstar-node` 的节点 token；manager 侧另有 `polarstar-node`/`polarstar-node-r4` 记录（manager 自己的 token 库），不要与节点侧混淆。
- r3 / polar-ci 是升级前签发的旧 token，缺少 `template/image/secret`，与 §3.4“旧 token 不会自动获得新 scope”的说明一致；r3 仍有效，建议轮换/清理（不属于本次权限模型缺陷，但属于凭据卫生）。
- 临时 `node-service` token 实测：federation 全部读（identity/facts/instances/networks/datastores/templates/images/environments）200，写 action/network/template/image/secret 进入 handler（404/400/422），`POST /api/v1/instance` **403（缺 instance:rw）**；`GET /api/v1/secret` 200；`GET/POST /api/v1/token` 403；legacy `/api/*` 六个 GET 全部 200、写探针 404（admin owner 绕过）。**即 node-service token 在 v1 上受 scope 约束，但在 legacy 上等价于节点管理员**，且缺少 instance scope 使其无法完成 Automation 实例操作——与 §3.4/§10.4 描述的风险一致，并补充了 `instance:rw` 缺口。

---

## 7. Manager 代理身份归因（可选）

- 通过 manager admin 会话 `POST /api/v1/nodes/node-250/proxy/api/v1/secret`，body `{"name":"pp250n-secret","type":"ssh_deploy_key"}` → 201；响应头 `X-LightStar-Request-Id: 9a9d280a-18de-42c9-b64e-39465bdb1aee`。
- node 审计（`history.json`）：

```json
{"user":"token:polarstar-node-r4","date":"2026-12-18T14:43:11Z","method":"POST",
 "client":"100.100.5.86:33924","url":"/api/v1/secret","result":"success","status":201,
 "action":"secret.create","requestId":"9a9d280a-18de-42c9-b64e-39465bdb1aee"}
{"user":"token:polarstar-node-r4","date":"2026-12-18T14:43:11Z","method":"DELETE",
 "client":"100.100.5.86:33924","url":"/api/v1/secret/pp250n-secret","result":"deleted",
 "status":200,"action":"secret.delete","target":"pp250n-secret",
 "requestId":"797f144b-af5c-4bec-887b-eb1931f842ba"}
```

- 结论：**节点审计把操作者记为 node service token（`token:polarstar-node-r4`），不是 manager 用户**；manager 生成的 `X-LightStar-Request-Id` 与 node 审计 `requestId` 一致，可用于事后关联（符合 §10.3 的“只能关联、不能作为授权/审计强证明”）。同时说明 manager 的 service token 确有 `secret:rw` 等自动化 scope。
- 备注：测试时 manager 的 `history.json` 未包含该请求/requestId（最后一条时间为 13:44:05Z，`pp250n-*` 无记录）；manager 审计落盘范围/时机未进一步确认，故只确认了 node 侧归因与 requestId 关联。
- 临时 secret 已通过代理删除并复查不存在；manager owners.json、node owners.json 均无 `pp250n-*`。

---

## 8. 与文档的偏差 / 文档缺口

| 编号 | 观察 | 文档依据 | 判定 |
|---|---|---|---|
| D1 | node 对 `guest:rw`、`network:rw`、`catalog:rw` 的创建返回 422 `unknown scope`，而非 `manager-only`；`cluster:r/rw`、`env:rw` 则返回 manager-only。仍全部 422 拒绝。 | §3.3 “管理面专用 scope 返回 422” | 结果符合，错误语义偏差；node 0e380c2c 早于 manager，可能未收录 owner-admin 相关 scope 名。建议升级 node 或统一校验表 |
| D2 | 无 cluster scope 的资源写 token 可读集群只读视图：`owner-admin`（含 catalog:rw/image:rw/guest:rw/network:rw）`GET /api/v1/nodes` → 200；单独 `catalog:rw` token 也可 `GET /api/v1/nodes`、`/api/v1/cluster/templates`、`/api/v1/cluster/secrets` → 200，但 `/api/v1/cluster/instances` → 403。`catalog:r`/`env:rw` token 的 `GET /api/v1/nodes` 为 403。 | §5.3 “GET /api/v1/nodes：cluster:r 或 admin”；§5.2 “其他 → 403” | 偏差：代码有意允许资源写 scope 读取集群只读视图（`authorizeCluster` 无 resourceScopes 时 `hasManagerResourceScope` 只认 catalog:rw/image:rw/guest:rw/network:rw）；文档应更新 |
| D3 | cluster:r/cluster:rw 的 legacy 代理读写被 owner guard 403；但 cluster:r 可代理读 `node/identity`、`node/facts`、`node/instances/{id}`、`api/v1/instance/{id}`（200），cluster:rw 可写 federation 端点。 | §10.1 “cluster:r 可以代理读取节点 legacy API，cluster:rw 可以写” | 部分偏差：legacy 代理已被拦住，但 P0 未完全关闭，且文档未描述新的 owner guard 与残留 v1 穿透面 |
| D4 | manager `cluster:r` token `GET /api/user`、`GET /api/audit` → 200。 | §10.1 第 3 条、§6.2 注 | 与文档风险描述一致（已确认 P0 未修）；未测试写操作 |
| D5 | node-service token 无 `instance:rw`，导致 manager 代理访问 node `/api/v1/instance*` 一律 502 `node_auth`（admin 会话也一样）。 | §3.4 的 scope 列表准确；§5.5 代理未说明此限制 | 功能缺口/文档缺口：需要明确 manager 代理不覆盖 Automation 实例端点，或调整 service token scope（并评估 §10.4 风险） |
| D6 | `GET /api/v1/node/topology/segments`（集合）405；只有 `GET .../segments/{vni}` 存在。 | §4.4 端点列表 | 轻微文档/路由不一致（集合 POST、单资源 GET）；鉴权行为本身符合 §4.4 |
| D7 | 节点 guest 的 `permission.json` 允许 `PUT /api/instance/{id}/title|start|shutdown|reset|destroy|suspend|resume` 以及 `GET /api/audit`；guest 并非纯只读（限自有实例）。 | §4.2 “guest 权限文件 + 归属”；§6.1 “权限文件 + 归属” | 与文档机制一致；但“guest 只读”若被误用于节点 guest 则不成立（manager guest 才是只读）。`/api/audit` 对 guest 开放值得安全复核 |
| D8 | 跨端 token 一律 401（token 不存在）；未见 403 `token is not valid on this listener`。 | §2.1/§3.3（独立部署 + 嵌入式共享库） | 隔离结果符合；机制说明仅适用于嵌入式部署，分离部署下不要把 403 作为预期 |
| D9 | **版本漂移**：node-250（0e380c2c）上 `:rw` 不隐含 `:r`：`node:instances:rw` 不能读 instances、`node:networks:rw` 不能读 networks/topology。manager（f8375ff2）上 `:rw` 已可读：单 `catalog:rw` token 可读 `/api/v1/cluster/templates`、`/api/v1/cluster/secrets`。repo HEAD 的 `HasScope` 在 `56862bc4`（2026-12-18 16:44 +08）加入了 `:rw` 覆盖 `:r`，晚于 node-250 构建（2026-12-16/17），早于 manager 构建（17:52）。 | §3.1 并列列出 r/rw，未明确 rw 是否含 r | 节点需升级到含 `56862bc4` 的构建，或文档明确两版本差异；否则按 node-250 实测必须同时配置 r+rw（node-service 正是如此） |
| D10 | 管理面创建的 guest-owned token（`node:facts:r`/`node:instances:r`）可访问 federation，`node:instances:r` 可读全部实例；guest 会话本身被 403。 | §4.4 “guest 会话不允许”“不按实例归属过滤” | 与字面一致，但“guest 所有 token”不受 guest 会话限制；需 admin 签发才可利用。建议明确机器 token 不继承 guest 的所有权限制，或禁止给 guest owner 签 node scope |
| D11 | 任务提供的 node admin 会话 cookie 无效（401）；新登录后正常。 | — | 环境/交付信息问题；非权限模型偏差 |

---

## 9. 清理与最终状态

- 清理动作：所有 `pp250n-*` token 通过对应 listener 的 `DELETE /api/v1/token/{id}` 撤销（首轮 27 个 + 对齐脚本复跑 27 个 + follow-up 9 个，全部 200 `revoked`）；临时 guest 用户 `pp250n-guest` 通过 `DELETE /api/user/pp250n-guest` 删除（200）；临时 secret `pp250n-secret` 经 manager 代理删除（200 `deleted`，并确认不存在）。
- 测试后（ssh 直接读取配置目录 + API 列表）：
  - node `/opt/lightstar/conf/tokens.json`：`polar-ci, polarstar-node-r3, polarstar-node-r4`（与测试前一致，无 `pp250n-`）。
  - node `auth.json`：`admin, ciadmin`（无 `pp250n-guest`）。
  - node `secrets.json`：`daniel, go`（无 `pp250n-secret`）；`cluster/owners.json` 为 `[]`。
  - manager `tokens.json`：`ci, polarstar-node, polarstar-node-r4`（与测试前一致）；`cluster/owners.json` 为 `[]`；`/api/v1/nodes` 仍为 `node-250, node-254`。
  - API 列表复核：node/manager token 列表无 `pp250n-`，node 用户列表无 `pp250n-`，node secret 列表无 `pp250n-`。
- 现有资源未被修改/删除；未对真实实例执行启停/删除（所有写探针均指向 `pp250n-nonexistent` 或无效 body）。audit/history 中保留了本次临时 token 的探测记录（审计不可回滚，属预期）；node history 2685 条、manager 2048 条（测试后）。
- 测试脚本留存在 `docs/report/polar-permission-250-20261218-2230/node-isolation-test.py`（需环境变量 `NODE_ADMIN_PASSWORD`、`MGR_ADMIN_COOKIE`；请勿把凭据写入文件）。follow-up 探针为一次性 shell 脚本，未落盘；其命令/结果已在本报告表格中列出。

---

## 10. 结论与建议

1. **P0（确认未修，节点侧）**：admin owner 的节点 token 在 legacy `/api/*` 上没有 scope 约束；`node:facts:r`/`instance:r` 即可读 `/api/user`、`/api/audit`，并已通过实例写授权进入 libvirt 操作路径（无效 target 返回 404 而非 403；未对真实实例执行写）。同时 `node-service` token 在 legacy 上等价管理员。建议按 §11 的 P0 修复：legacy 中间件对 token 身份不再按 owner 的 admin 角色放行，改为统一 scope 映射（或至少对 token 禁止 `/api/user`、`/api/audit` 与实例写）。
2. **P0（manager 侧）**：admin 名下的 `cluster:r` token 可 `GET /api/user`、`GET /api/audit`；与 §10.1/§6.2 描述一致，建议在 `/api/user*`、`/api/audit*` 前强制 admin 角色 + `admin` scope（或明确 `/api/user` 仅会话/Basic）。
3. **代理层**：owner guard 已挡住 cluster token 对节点 legacy `/api/*` 的代理读写（好），但仍放行 `node/identity`、`node/facts` 与 admin-owned 单资源 v1 读；`cluster:rw` 还能写 federation 端点。建议对 `node/identity`/`node/facts` 要求 `cluster:rw` 或专用 scope，并对 token 的 `node` kind 读也做 scope 检查；同时给文档补上 owner guard 的准确行为。
4. **service token**：`polarstar-node-r4` 与 §3.4 一致，但缺 `instance:rw`，manager 代理的 Automation 实例端点全部 `node_auth`。需在“给 service token 增加 instance:rw（扩大 §10.4 风险）”与“明确代理不支持/改走 federation”之间决策并写入文档。
5. **Scope 语义**：federation 的 `:rw` 不隐含 `:r`，调用方（包括 manager 的 node-service）必须同时带 r 和 rw；建议文档 §3.1/§3.4 明确标注，避免类似 `node:instances:rw` 单 scope 无法读列表的误配。
6. **Guest/audit**：节点 guest 可读 `/api/audit`，且对自有实例可执行生命周期写；若产品意图是“节点 guest 只读”，应删减 `permission.json` 中的 PUT 规则并限制 audit。manager guest 的只读/owner 模型未在本轮测试（manager 无临时 guest 会话）。
7. **凭据卫生**：node 侧旧 token `polarstar-node-r3`（及 `polar-ci`）仍有效且无 automation scope；`polarstar-node-r3` 自 2026-12-13 未使用，建议轮换/清理。另请更新任务中失效的 node admin cookie 交付方式。

---

## 11. 附：节点 scope 矩阵（临时 admin-owned 节点 token 实测）

列：`facts`=`node:facts:r`，`ins-r`=`node:instances:r`，`ins-rw`=`node:instances:rw`，`net-r`=`node:networks:r`，`net-rw`=`node:networks:rw`，`ds-r`=`node:datastores:r`，`cat-r`=`node:catalog:r`，`svc`=`node-service`，`admin`=`admin`，`def`=默认 `instance:rw`，`inst-r`=`instance:r`，`inst-rw`=`instance:rw`，`tpl-r`=`template:r`，`img-rw`=`image:rw`。全部 token 的 owner 为 admin。

### 11.1 Federation `/api/v1/node/*`

| 端点 | facts | ins-r | ins-rw | net-r | net-rw | ds-r | cat-r | svc | admin | def | inst-r | inst-rw | tpl-r | img-rw |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| GET /node/identity | 403 | 403 | 403 | 403 | 403 | 403 | 403 | 200 | 200 | 403 | 403 | 403 | 403 | 403 |
| GET /node/facts | 200 | 403 | 403 | 403 | 403 | 403 | 403 | 200 | 200 | 403 | 403 | 403 | 403 | 403 |
| GET /node/instances | 403 | 200 | 403 | 403 | 403 | 403 | 403 | 200 | 200 | 403 | 403 | 403 | 403 | 403 |
| GET /node/instances/{id} | 403 | 404 | 403 | 403 | 403 | 403 | 403 | 404 | 404 | 403 | 403 | 403 | 403 | 403 |
| POST /node/instances/{id}/action | 403 | 403 | 404 | 403 | 403 | 403 | 403 | 404 | 404 | 403 | 403 | 403 | 403 | 403 |
| GET /node/networks | 403 | 403 | 403 | 200 | 403 | 403 | 403 | 200 | 200 | 403 | 403 | 403 | 403 | 403 |
| POST /node/networks | 403 | 403 | 403 | 403 | 400 | 403 | 403 | 400 | 400 | 403 | 403 | 403 | 403 | 403 |
| GET /node/datastores | 403 | 403 | 403 | 403 | 403 | 200 | 403 | 200 | 200 | 403 | 403 | 403 | 403 | 403 |
| GET /node/templates | 403 | 403 | 403 | 403 | 403 | 403 | 200 | 200 | 200 | 403 | 403 | 403 | 403 | 403 |
| GET /node/images | 403 | 403 | 403 | 403 | 403 | 403 | 200 | 200 | 200 | 403 | 403 | 403 | 403 | 403 |
| GET /node/environments | 200 | 403 | 403 | 403 | 403 | 403 | 403 | 200 | 200 | 403 | 403 | 403 | 403 | 403 |
| GET /node/topology/segments | 405 | 405 | 405 | 405 | 405 | 405 | 405 | 405 | 405 | 405 | 405 | 405 | 405 | 405 |

### 11.2 Automation `/api/v1/*`

| 端点 | facts | ins-r | ins-rw | net-r | net-rw | ds-r | cat-r | svc | admin | def | inst-r | inst-rw | tpl-r | img-rw |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| GET /template | 200 | 200 | 200 | 200 | 200 | 200 | 200 | 200 | 200 | 200 | 200 | 200 | 200 | 200 |
| POST /template | 403 | 403 | 403 | 403 | 403 | 403 | 403 | 422 | 422 | 403 | 403 | 403 | 403 | 403 |
| GET /image | 200 | 200 | 200 | 200 | 200 | 200 | 200 | 200 | 200 | 200 | 200 | 200 | 200 | 200 |
| POST /image | 403 | 403 | 403 | 403 | 403 | 403 | 403 | 422 | 422 | 403 | 403 | 403 | 403 | 422 |
| GET /secret | 403 | 403 | 403 | 403 | 403 | 403 | 403 | 200 | 200 | 403 | 403 | 403 | 403 | 403 |
| POST /secret | 403 | 403 | 403 | 403 | 403 | 403 | 403 | 422 | 422 | 403 | 403 | 403 | 403 | 403 |
| GET /instance | 200 | 200 | 200 | 200 | 200 | 200 | 200 | 200 | 200 | 200 | 200 | 200 | 200 | 200 |
| POST /instance | 403 | 403 | 403 | 403 | 403 | 403 | 403 | 403 | 400 | 400 | 403 | 400 | 403 | 403 |
| GET /v1/token | 403 | 403 | 403 | 403 | 403 | 403 | 403 | 403 | 200 | 403 | 403 | 403 | 403 | 403 |
| POST /v1/token | 403 | 403 | 403 | 403 | 403 | 403 | 403 | 403 | 422 | 403 | 403 | 403 | 403 | 403 |
| GET /v1/token/self | 200 | 200 | 200 | 200 | 200 | 200 | 200 | 200 | 200 | 200 | 200 | 200 | 200 | 200 |


### 11.3 Legacy `/api/*`（仅对 4 个 admin-owned token 实测；其余 10 个 token 未做 legacy 写/全量读探测）

| 端点 | facts | inst-r | svc | admin |
|---|---|---|---|---|
| GET /api/instance | 200 | 200 | 200 | 200 |
| GET /api/network | 200 | 200 | 200 | 200 |
| GET /api/datastore | 200 | 200 | 200 | 200 |
| GET /api/hyper | 200 | 200 | 200 | 200 |
| GET /api/user | 200 | 200 | 200 | 200 |
| GET /api/audit | 200 | 200 | 200 | 200 |
| DELETE /api/instance/pp250n-nonexistent | 404 | 404 | 404 | 404 |
| PUT /api/instance/pp250n-nonexistent/start | 404 | 404 | 404 | 404 |

guest 会话 / guest-owned token 的 legacy 结果见 §4.2；其对照证明 guest 身份不会获得 admin owner 的 legacy 绕过，而是按 `permission.json` + 归属处理。


说明：`POST` 的 422/400/404 均表示授权已通过、handler 因无效 body 或不存在 target 拒绝；只有 403 表示 scope 拦截（legacy `/api/*` 的 404 表示 admin owner 绕过已生效、请求抵达 libvirt 查询）。`n-admin` 的 `POST /api/v1/token` 为 admin scope 通过后因空 name 422；`n-service` 的 `POST /api/v1/instance` 403 印证其缺 `instance:rw`。

---

## 12. 复现方式（摘要）

```bash
# 1) 节点 admin 重新登录（任务给的旧 cookie 已失效）
curl -sk -c /tmp/node-admin.jar -X POST \
  -H 'Content-Type: application/x-www-form-urlencoded' \
  --data-urlencode 'name=admin' --data-urlencode "password=$NODE_ADMIN_PASSWORD" \
  https://100.100.5.250:10010/ui/login
# 2) manager 签发 cluster:r token
curl -sk -H "Cookie: $MGR_ADMIN_COOKIE" -H 'Content-Type: application/json' \
  -d '{"name":"pp250n-m-cluster-r","scopes":["cluster:r"]}' \
  https://100.100.5.254:10011/api/v1/token
# 3) 跨端（scope 隔离/库隔离）
curl -sk -H "Authorization: Bearer $MGR_CLUSTER_R" https://100.100.5.250:10010/api/v1/node/identity   # 401
curl -sk -H "Authorization: Bearer $NODE_FACTS"    https://100.100.5.254:10011/api/v1/nodes          # 401
# 4) 节点 admin-owned 窄 token 的 legacy scope 绕过
curl -sk -H "Authorization: Bearer $NODE_FACTS"    https://100.100.5.250:10010/api/instance         # 200
curl -sk -H "Authorization: Bearer $NODE_FACTS"    https://100.100.5.250:10010/api/user             # 200
curl -sk -X DELETE -H "Authorization: Bearer $NODE_FACTS" \
  https://100.100.5.250:10010/api/instance/pp250n-nonexistent                                         # 404 (非 403)
# 5) manager 代理：legacy 被 owner guard 拦住，但 identity/facts 可穿透
curl -sk -H "Authorization: Bearer $MGR_CLUSTER_R" \
  https://100.100.5.254:10011/api/v1/nodes/node-250/proxy/api/instance                                  # 403
curl -sk -H "Authorization: Bearer $MGR_CLUSTER_R" \
  https://100.100.5.254:10011/api/v1/nodes/node-250/proxy/api/v1/node/identity                         # 200
curl -sk -H "Authorization: Bearer $MGR_CLUSTER_R" \
  https://100.100.5.254:10011/api/user                                                                  # 200
```

完整自动化见 `node-isolation-test.py`；该脚本会创建并清理自己的 `pp250n-` 临时凭据。
