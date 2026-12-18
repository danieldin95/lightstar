# PolarStar 权限模型实测（通过 node-250）— 2026-12-18

- 被测部署：PolarStar manager `https://100.100.5.254:10011`（`2.1.0` / `f8375ff2`）；
  被管理的节点 `node-250` = `https://100.100.5.250:10010`（`2.1.0` / `0e380c2c-cookie-scope`，
  2026-12-17 构建，**早于 manager**）。测试资源仅落在 node-250，manager 侧只在 254 的配置目录。
- 时间：2026-12-18 22:30–23:10 +08:00（14:30–15:10Z）。
- 范围：manager 身份/角色与 scope、管理员会话、guest 口令会话、owner-admin / env-automation /
  cluster:r / cluster:rw / catalog:r / catalog:rw / image:rw / guest:rw / network:rw / admin token、
  owner/public 可见性与写权限、node 通用代理、环境/客户机/目录/网络/存储/任务接口、
  `/api/user*`、`/api/v1/token*`、`/api/audit*`、console/WS 相关代码路径、
  node-250 的 token 签发/legacy `/api/*`/federation 隔离，以及 manager 实时 UI 的只读/写权限呈现。
- 未修改任何产品代码、未重启/重建容器、未触碰 node-254 资源、未影响 OpenLAN/longrun。
  manager 上的临时用户/token、node-250 上的临时 token/模板/密钥/客户机均已清理（见「清理」）。

## 结果总览

| 验证 | 规模 | 结果 |
|---|---|---|
| Manager API 现场 E2E（`api-results.md`） | 416 个用例 | **410 PASS / 6 FAIL / 0 SKIP**，22 条安全/文档/环境类记录 |
| node-250 与跨层隔离（`node-isolation-results.md`） | ~90 项探测 | 与代码/文档预期一致；确认 §10.1 节点 legacy 绕过仍在 |
| 实时 Dashboard UI（`ui-live-results.md`） | admin 会话 / 口令 guest / owner-admin token 会话 | 页面读写入口与 API 一致；2 个 UI/文档偏差 |
| Lead 独立复核 | manager token 提权链、catalog auth 明文导出、`?name=` 泄露、console | 均复现，证据见下 |

6 个 FAIL 中：5 个是同一个**新发现的高危代理 `?name=` 集合泄露**（secret/template/instance × 2 身份 + instance × 1 身份），
1 个是 node-250 旧构建不支持 lifecycle/ttl（能力差异，不是 manager 权限判定）。其余 410 项通过，
包括所有 owner/public 可见性、owner-admin/env-automation/cluster scope 边界、admin/guest/token 管理、审计与代理规则。

## 新发现 / 需修复问题（按严重性）

| # | 严重度 | 问题 | 现场证据 |
|---|---|---|---|
| 1 | **高（新）** | **Manager 代理集合 GET `?name=<自己可见的名字>` 泄露节点全量资源**：`GET /api/v1/nodes/node-250/proxy/api/v1/{secret,template,instance}?name=<own>` 被 `proxyOwnerGuard` 当作单资源放行，但节点集合 handler 忽略 `?name=` 并返回全量列表，导致 bob-owned owner-admin/cluster:r token 看到 node-250 上 admin 私有的 `daniel`/`go` 密钥、`2n`/`es9`/`u4c8g` 模板和全部既有客户机；typed 集合接口和不带 name 的代理 GET 均正确隐藏。 | `api-results.md` D39/D40/E37/E38/F58；Lead 独立复现：bob 的 secret 名作为 `?name=` 时返回 `daniel/go/own` 三个名字。 |
| 2 | **高（新）** | **`/api/v1/nodes/{node}/token` 未做节点可见性检查**：与 `/api/v1/nodes/node-250` 返回 404 的 password guest 仍可读取 node-250 service token 的 name/owner/scopes（无明文）；resource token 同样可读。 | `api-results.md` C51/G5/C52；matrix 预期 R2。 |
| 3 | **高（新）** | **manager catalog 的 Codex/DeepSeek 凭据无 owner 隔离**：guest-owned `owner-admin`（`catalog:rw`）token `GET /api/v1/catalog/auth` 200，`GET /api/v1/catalog/auth/export` **200 并返回明文凭据**（当前 active=deepseek，含 Codex JWT/API key 等）；写/清空同理。文档 §3.1 写的是“owner 为自己的 … Codex 认证”。测试中只读取了状态/确认导出存在，未保存或写入凭据，报告不复述任何密钥内容。 | Lead 独立复核（`pp250-lead2-oa` 为 guest 所有 token，export 200）。 |
| 4 | **高（新）** | **PUBLIC 客户机被非 owner 写**：typed `POST /api/v1/cluster/instances/{id}/action` 与 `DELETE` 用 `clusterResourceVisibleWithPublic` 判定所有方法；carol 的 owner-admin token 可 suspend bob 的 public 客户机（200），而同一资源的代理 action 正确拒绝 404 `resource_not_found`。文档写“公开客户机只读”。 | `api-results.md` F39；代码 `pkg/http/api/cluster_environment_guest.go` `scopedGuestTarget`/`clusterGuestReadable`（唯一写检查来源）。 |
| 5 | **高（已记录 P0，实测确认）** | **Manager legacy `/api/user*` 被 admin-owned 低权限 token 绕过并提权**：`cluster:r` token（admin owner）可 `GET /api/user`、`POST /api/user` 建用户、`POST /api/user/{name}/token` 签发 **`admin` scope** token（201）；`/api/v1/token` 正确拒绝。形成“cluster:r → admin-scope guest token → 代理 legacy `/api/instance` 200”的完整链。 | `api-results.md` B28/J17/J22-24；node-isolation-results §5.4；Lead 独立复现（建用户 + mint admin token，已清理）。 |
| 6 | **高（已记录 P0，实测确认）** | **node-250 legacy `/api/*` 对 admin-owned token 仍无 scope 约束**：`node:facts:r`/`instance:r` token 可读 `/api/instance|network|datastore|hyper|user|audit`（200），`DELETE/PUT /api/instance/pp250n-nonexistent` 进入 handler 返回 404 而非 403；`node-service` token 在 legacy 上等价节点管理员。 | `node-isolation-results.md` §4.1、§6。 |
| 7 | 中（新/不一致） | `cluster:r` token 的环境**列表**被 owner 过滤，但 `GET /api/v1/cluster/environments/{name}`（`all=true`）可读 admin 托管环境详情/日志（200）；`cluster:r`/`cluster:rw` 也不是全局读者（只看到 own/public/nodes 过滤）。 | `api-results.md` C29/F9/C3。 |
| 8 | 中（文档/UI 漂移） | **password guest 的统一视图被 owner/public 全面过滤**：`/api/v1/nodes` total 0、instances 0、node-250 资源不可见，只看到 public/daniel-owned 行；与 `docs/api-permissions.md` §10.6（“nodes/health 等节点级视图仍为只读全量”）和 `tests/dashboard-polarstar.mjs` 的 guest mock（期望 2 个节点）不一致。实例列表等过滤是 47ec3324 之后的新实现，文档/前端 mock 未同步。 | `api-results.md` C6/G5/C2；`ui-live-results.md`。 |
| 9 | 中（功能缺口） | manager 登记的 node service token（`polarstar-node-r4`，与 §3.4 一致）**不含 `instance:rw`**，因此 manager 代理访问 node `/api/v1/instance*` 的自动化写/动作接口全部 502 `node_auth`（admin 会话同样；node 审计为 403 `instance:rw scope required`）；federation `/api/v1/node/instances*` 正常。需要决定是扩 service token scope 还是明确代理不支持这些端点。 | `node-isolation-results.md` §5.3、§6。 |
| 10 | 中（旧节点能力） | node-250 构建（`0e380c2c-cookie-scope`）创建客户机时忽略 `lifecycle`/`ttl/expiresAt`（manager 下发但节点未持久化）；`guest:rw/network:rw/catalog:rw` 在节点上返回 422 `unknown scope`（仍拒绝）；节点 `:rw` 不隐含 `:r`（`node:instances:rw` 不能 GET instances），manager 已支持 rw→r。 | `api-results.md` F2；`node-isolation-results.md` §8 D1/D9。 |
| 11 | 低（UI/路由） | Admin Users 页面渲染时调用 `GET /api/instance?format=schema`，manager listener 无该路由 → 404；页面其余功能可用。 | `ui-live-results.md` 观察 3。 |
| 12 | 低（清理残留） | node-250 旧构建的 federation DELETE 不删除 automation 元数据：`/opt/lightstar/conf/instances.json` 最终残留 2 条已删除临时客户机的 metadata（`pp250-5acb2d-guest`、`pp250-f5a84a-guest`，仅 name/owner/labels，无 UUID；`pp250-2764ac-guest` 已不在文件中），对实例列表不可见；无 API 可清，需节点重启或改配置。 | 收尾时直接读取 node-250 `instances.json` 核实；`api-results.md` 清理证据。 |

### 已确认的已知风险（文档 §10，非新回归）

- §10.1 / §10.2 / §10.3 / §10.4 / §10.5 仍成立，且本次实测补充了能力/文档漂移：节点 legacy token 绕过、manager `/api/user*` 提权链、无端到端身份断言
  （node 审计只记 `token:polarstar-node-r4`，manager 用户仅能靠 requestId 关联）、node service token 权限面大且缺 `instance:rw`、两套用户/token 库。
- Console/WS：任何 admin-owned token（即使无 cluster read，如 catalog:r/env:rw）可进入 admin-owned 客户机 console；env-automation token 可 console/SSH
  属于自己的环境成员，与文档 §5.6“env-automation 不能用 console/WebSSH”不一致。WS 拒绝为 101 后关闭 + 审计 403，不是 HTTP 403；
  生命周期门禁未统一（以上来自代码路径推导，未做破坏性 live 验证）。
- 匿名/guest 写被 middleware 以纯文本 401/403 短路（`Authorization Required` / `Request not allowed`），不是 v1 JSON envelope（文档/单测契约漂移）。
- `env-automation` token：环境按 owner 隔离；owner-admin 不含 `env:rw`，访问环境列表为 403；owner-admin 不能改 datastore owner/删除 datastore（需 cluster:rw）。

## 结论

1. **owner/public 权限模型在 manager 侧主体工作正常**：410/416 用例通过；token 角色/scope 校验、owner-admin 组展开、
   scope 隔离、node/service token 跨端隔离（独立库一律 401）、admin/guest/token API 边界、owner/public 读过滤与写拒绝、
   审计/Token 自描述均符合预期。实时 UI 对 guest 正确标记只读并隐藏 Users/Audit 与写入口，owner-admin token 会话显示写入口
   但隐藏 admin-only 页，未请求任何 admin-only API。
2. **发现 4 个新的高/中危问题**（#1 `?name=` 集合泄露、#3 catalog auth 明文凭据导出、#4 public 客户机被非 owner 写、
   #2 node token 元数据泄露），以及 2 个已记录但未修的 P0 绕过（#5、#6）。建议优先修复 #1/#3/#4/#2（改动局部），
   再处理 #5/#6 的令牌授权统一（需要决定 legacy `/api/*` 对 token 的 scope 模型，否则会影响 manager 代理/服务 token）。
3. node-250 旧构建带来能力差异（#10、#12），权限判定仍在 manager 侧生效；如需完整验证最新节点行为，需将 node-250 升级到含
   `56862bc4` 及之后提交的镜像后复跑 `api-permission-test.py` / `node-isolation-test.py`。

## 产物

- `summary.md`（本文件）
- `api-results.md` / `api-results.json`：416 个 live 用例、FAIL 证据、22 条 findings、清理验证；
  `api-permission-test.py`：Python 3 stdlib 可复跑 harness（自建/自清 `pp250-<random>-*`）。
- `node-isolation-results.md` / `node-isolation-test.py`：node-250 与跨层隔离 ~90 项探测、偏差表、清理状态。
- `expected-matrix.md`：基于 HEAD `f8375ff2` 代码与文档推演的预期矩阵（15 种身份 × 全端点）、20 条 quirk 与 16 个 live 用例。
- `ui-live-results.md` / `ui-check.mjs`：manager 实时 Dashboard 三种身份的只读/写入口与数据可见性检查。
- 原始排查材料未入库（`/tmp` 临时脚本/输出）。

## 清理

- manager 最终：用户 `admin`、`daniel`；token `tt`、`cc`（无 `pp250-*`）；`cluster/owners.json` 无 `pp250-*` 条目。
- node-250 最终：token `polar-ci`、`polarstar-node-r3`、`polarstar-node-r4`；用户 `admin`、`ciadmin`；secrets `daniel`、`go`；
  templates `2n`、`es9`、`u4c8g`；instances `lt-cli-env-1213132530`、`openlan-arm64-0cidljqo`、`ub01`、`ub02`（均为测试前既有）。
  无 `pp250-*` 的实例/模板/密钥/用户/token；仅 `instances.json` 中 2 条已删临时客户机的不可见 metadata 残留（见 #12）。
- node-254 未写入；manager 历史审计/node 审计按设计追加记录（不可回滚）。
- manager `/opt/polarstar/conf/session.json` 仍保留已删除临时用户的会话记录（已实测失效：携带旧 cookie 访问 `/api/me` 返回 401）；清理它们需要重启 manager 或删除会话文件，本轮未做。
- 注意：收尾时工作区存在**其他并行会话**未提交的产品代码/文档改动（`git status` 非空，`docs/api-permissions.md` 等已修改，
  且有一个未跟踪的 `v1-0001-*.patch`）；本报告未改动或提交这些文件，也未提交本次报告目录。
