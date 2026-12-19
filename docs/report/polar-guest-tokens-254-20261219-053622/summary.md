# PolarStar guest 自助管理自己的 token — 254/250 部署与验证（2026-12-19）

- 需求：guest 可以管理自己的 token。用户选择：(1) guest 密码会话 + guest-owned token 都可管理自己的 token，guest token 只能签发 scope 不超过自身（字面子集）的 token；(2) Dashboard 新增 guest 可见的 **访问令牌** 侧栏页（`#/tokens`），管理员 Users 页面不变；(3) 仅 PolarStar 管理面开放，节点 listener（10010）保持仅管理员可管理 token。
- 提交：`7f60b792`（feature）、`4596e07c`（manager middleware 放行 guest 密码会话的 token POST/DELETE）、`c4080431`（UI 字面子集对齐 + 中间件路由收窄），均已推送 `origin/master`。
- 最终部署：镜像 `lightstar:2.1.0-polarstar-20261219-053622`（commit `c4080431`，image id `885b55babcc9280e288714926e29675698f93c5cb8ee1017bc1010496dc1b1a2`）；254 上同时打 `lightstar:2.1.0`。

## 行为

- **管理面 `/api/v1/token`**：guest 密码会话与 guest-owned token 可以 `GET`（只返回 owner 为自己的 token）、`POST`（owner 固定自己；`user` 为其他账号返回 403）、`DELETE /{id}`（只能吊销自己的 token；其他账号 403，未知 id 404）；`GET ?user=<其他账号>` 返回 403。
- **创建限制**：guest 密码会话可签发 guest 允许的管理面 scope（三组及其子集）；`admin`/`cluster:rw` 仍 422 `invalid_token`。guest token 只能签发 **字面 scope 子集**——展开后的每个 scope 必须已在该 token 的 scope 中，否则 403 `forbidden`（例如 `catalog:rw + env:rw` token 不能签发 env-automation，因为缺少字面 `catalog:r`）。guest token 可吊销自己账号名下的其他 token（含 scope 更宽的 sibling）。
- **管理员不变**：管理员会话和 admin 角色 + `admin` scope token 仍可管理所有账号的 token；admin-owned 但缺 `admin` scope 的 token 仍 403；legacy `/api/user/{name}/token*` 仍仅管理员。
- **节点 listener**：`/api/v1/token` 仍仅管理员（guest 密码会话或 token 的写入在 middleware 即 403）。
- **Middleware**：`managerGuestTokenSelfService` 仅对 manager 的 guest 密码会话放行 `POST /api/v1/token` 与 `DELETE /api/v1/token/{id}`（GET 由既有 clusterRead 放行）；其余 manager 写仍被拒绝。
- **Dashboard**：guest 密码会话/gues-owned token 侧栏出现 **访问令牌** 页（`#/tokens`），只列自己账号 token，无所属账号选择/过滤；创建对话框只显示当前身份可签发的权限组（密码 guest 三组；guest token 仅字面完整持有的组），显示子集提示；无任何可签发预设时禁用 Create。管理员仍使用 `#/users?tab=tokens` 管理所有账号。

## 发现与修复

- 独立 verifier 在 `7f60b792` 的隔离 real-HTTP 测试中发现：guest 密码会话可以 GET 列自己的 token，但 POST/DELETE 被 `pkg/http/server.go` middleware 以 403 拦截（`tokenV1` 只覆盖 token 身份，密码会话仅 GET 走 clusterRead）；live 套件在 7f60b792 上首次运行也得到 287 PASS / 2 FAIL（`guest session creates its own token`、`admin-scope token` 均 403）。
- 修复 `4596e07c`：增加仅 manager 的 guest 密码会话 token 写入放行，并在 `pkg/http/cluster_guest_test.go` 增加走完整 `NewClusterServer` middleware 的测试（POST 201、admin scope 422、他账号 403、`?user=admin` 403、DELETE own 200）；4596e07c 的 live run 为 290 PASS / 0 FAIL。
- verifier 在 4596e07c 上确认修复，另指出前端 `ownTokenGroups` 使用 `Permission.has`（将 `catalog:rw` 视为覆盖 `catalog:r`）与后端字面子集不一致，以及 `/api/v1/token/` 前缀放行可收窄。修复 `c4080431`：UI 改为字面 scope 比较、无预设时禁用 Create、middleware 仅放行 POST `/api/v1/token` 与 DELETE `/api/v1/token/{id}`；新增 mixed fine-scope browser case（`catalog:rw + env:rw` token 无字面完整预设，Create 禁用）。

## 测试与 live 验证

- Go：`GOCACHE=$PWD/.gocache go test -mod=vendor ./pkg/... ./cmd/... -count=1` 全通过（最终 c4080431；19 ok / 0 FAIL）。新增 `token_self_service_test.go`（manager guest 自管理、guest token 子集、跨账号/角色、admin 不变、node listener 仅管理员）、middleware 完整路径测试、owner matrix/guest dashboard 更新。
- 浏览器：`LIGHTSTAR_TEST_CHROME_NO_SANDBOX=1 node tests/dashboard-polarstar.mjs` → **347 PASS**；`tests/dashboard-tasks.mjs` → **207 PASS**。覆盖 guest 密码会话侧栏访问令牌页（仅 guest token 列表、预设过滤、创建/吊销自己的 token）、owner-admin token 只提供自身预设、mixed fine-scope token 无预设且禁用 Create、管理员 Users 页不变、节点壳不变、guest 壳不调用 admin-only API。
- 静态检查：`gofmt`、`node --check`、i18n JSON、`py_compile`、`git diff --check` 干净；254 polarstar/lightstar 与 250 lightstar 容器内变更静态文件 sha256 与工作区一致（permission.js/tokenspage.js/access-tokens.js 等）。
- Live 套件（254 + node-250，`POLARSTAR_AREAS=admin,guest,groups`，`POLARSTAR_TIMEOUT=90`）：
  - 最终 `c4080431`：**290 PASS / 0 FAIL / 0 KNOWN-FAIL / 0 SKIP**，`residual=[]`（`docs/report/polar-guest-tokens-254-20261219-053622/`）。
  - 中间 `4596e07c`：290 PASS / 0 FAIL（`docs/report/polar-guest-tokens-254-20261219-052554/`）。
  - 首次 `7f60b792`：287 PASS / 2 FAIL（guest 密码会话 POST token 403；`docs/report/polar-guest-tokens-254-20261219-051809/`），据此定位 middleware 修复。
  - 新增 live 检查：guest 密码会话只列自己 token、创建/吊销自己的 env-automation token、创建 admin scope 422、为他账号创建 403；guest token 只列自己、owner-admin/env-automation 可创建自身子集、越界 scope 403、跨账号 403、删除 admin token 403；admin-owned `admin_cr` 仍 403。
- Live 状态：admin 的既有 Codex 认证保持 active=deepseek、三提供方 configured；`catalog.json` v2 仅 admin owner；临时 admin 校验 token 通过 API 吊销，`tokens.json` 恢复仅 `tt`/`cc`；250 token 保持 3 个 admin-owned；250 无 catalog.json；容器 healthy、health 返回 `2.1.0`/`c4080431`；254 客户机保持 `dpdk-es9.01`、`ub24.2`、`openlan-r3`、`ovs-r12`、`tt`，250 保持 `ub01`、`lt-cli-env-1213132530`、`openlan-arm64-0cidljqo`。

## 备份与回滚

- 254：`/root/polarstar-deploy/20261219-053622/`（compose、conf、tokens-before（清理后仅 `tt`/`cc`）、catalog-before/after-v2、containers/images/virsh/running-guests、`ROLLBACK.txt`）；`docker-compose.yml.bak-20261219-053622`。
- 250：`/root/lightstar-upgrade/20261219-053622/`（compose、conf tar、tokens、containers/images/virsh/running-guests、`ROLLBACK.txt`）；`docker-compose.autotest.yml.bak-20261219-053622`。
- 回滚：`ROLLBACK.txt` 第一步使用 `20261219-051809` 备份的 compose 回到 `20261219-042016`（a3466eea，按账号 Codex 认证、token 管理仅管理员）；更早的 pre-per-account 回滚需从 `20261219-042016` 备份恢复 legacy `catalog-before.json`/`catalog-before.key`（会丢失之后配置的按账号认证），并在旧镜像下更新 compose image tag。中间备份 `051809`（7f60b792）与 `052554`（4596e07c）保留；最终只回滚到稳定版本 `042016`。
