# PolarStar guest 密码会话管理自己的 Codex 认证 — 254/250 部署与验证（2026-12-19）

- 需求：guest 用户也有自己的 Codex 认证；用户选择「是，仅 PolarStar 管理面开放」——manager 的 guest 密码会话可直接查看/保存/清除/测试/导出/下载自己账号的 Codex/DeepSeek/codex-lb 认证；节点 listener 保持现状（节点 Codex 认证仍由管理员或带 secret scope 的 token 管理）；不能管理其他账号，admin 代管不变。
- 提交：`0c2ff6a8`（`Let manager guest password sessions manage their own Codex auth`），已推送 `origin/master`；最终部署镜像 `lightstar:2.1.0-polarstar-20261219-060104`（commit `0c2ff6a8`，image id `07300c79ce139120fda23cda543d5c4aa053391fb092c1befa2625e68dc2b6d0`）。
- 背景：按账号隔离的 Codex 认证已在 `91d6a7eb`/`a3466eea` 上线（每账号独立记录、环境使用 owner、无回退、admin 代管、guest token 自管理）；本次补上此前仍只读的 manager guest 密码会话。

## 行为

- **manager API**：`CatalogAuth{Manager:true}` 注册在 PolarStar listener；`requireCatalogAuthRead/Write` 允许 manager 的 guest 密码会话（`user.Token=="" && user.Type=="guest"`）访问；`catalogAuthOwner` 仍只允许 self，`?user=<其他账号>` 返回 403；节点 listener 的 `CatalogAuth{}` 不开放该自助，guest 密码会话仍 403。admin 会话/admin-scope token 跨账号代管、guest token 的 `env:rw`/`catalog:rw`/`secret:rw` scope 规则均不变。
- **middleware**：`managerGuestCatalogAuthSelfService` 仅对 manager guest 密码会话放行 `/api/v1/catalog/auth*`（GET 原本已由 clusterRead 放行）；其他 manager 写仍被拒绝；节点 listener 不放行。
- **Dashboard**：manager 的 guest 密码会话现在能看到 **Catalog → Codex 认证** 页签，写入/测试/下载控件可用，无账号选择器，所有请求/下载携带 `?user=<guest>`；其他账号仍不可见。节点壳不变。
- **live 结果**：guest 密码会话可读自己记录（无 admin 回退）、写自己 deepseek、导出/下载自己的 bundle、清除自己的记录；对 admin/carol 的读取与写入均 403；admin 自己的 Codex 认证在测试前后不变。

## 验证

- 完整 Go 测试通过（`pkg/... ./cmd/...`，19 ok / 0 FAIL）；新增 handler 与完整 manager middleware 测试（`TestCatalogAuthAPIPerAccountCredentials`、`TestClusterGuestReadOnlyDashboard` 中通过真实 `NewClusterServer` + guest cookie 的 Codex auth 读写/清除/跨账号检查），并验证 node listener guest 密码会话仍 403。
- 浏览器：`dashboard-polarstar.mjs` **349 PASS**（guest 密码会话 Codex 认证页签、无 owner 选择器、保存/测试/下载自己的认证、`?user=guest`）；`dashboard-tasks.mjs` **207 PASS**。
- Live 权限套件（254 + node-250，`POLARSTAR_AREAS=admin,guest,groups`，`POLARSTAR_TIMEOUT=90`）：**295 PASS / 0 FAIL / 0 KNOWN-FAIL / 0 SKIP**，`residual=[]`；新增 guest area 自己 Codex 认证为空/不能读 admin，groups area 密码 guest 读/写/导出/下载/清除自己记录与对 admin/carol 的 403。证据见本目录 `suite-results.json`/`suite-run.log`。
- 部署：254 `/root/polarstar-deploy/20261219-060104/`（含清理后的 `tokens-before.json`、`catalog-before.json`、`catalog-after-v2.json`、`ROLLBACK.txt`）；250 `/root/lightstar-upgrade/20261219-060104/`（含 `ROLLBACK.txt`）；两机 compose image 指向 `20261219-060104`。最终 `ROLLBACK.txt` 第一步回到 `20261219-042016`（a3466eea）；pre-per-account 回滚需从 `042016` 备份恢复 legacy catalog。
- 最终状态：254 `polarstar`/`lightstar` 与 250 `lightstar` healthy，health 返回 `2.1.0`/`0c2ff6a8`；254 客户机 `dpdk-es9.01`、`ub24.2`、`openlan-r3`、`ovs-r12`、`tt`，250 `ub01`、`lt-cli-env-1213132530`、`openlan-arm64-0cidljqo`；admin Codex 认证保持 active=deepseek 三提供方已配置；`catalog.json` v2 仅 admin owner；临时 admin 校验 token 已吊销，`tokens.json` 仅 `tt`/`cc`；250 token 保持 3 个 admin-owned；静态 permission.js 容器内 sha256 与工作区一致。
