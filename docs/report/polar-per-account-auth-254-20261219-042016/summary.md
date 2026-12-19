# PolarStar Codex 认证按账号隔离 — 254/250 部署与验证（2026-12-19）

- 需求：admin 和每个 guest 各自拥有 Codex/DeepSeek/codex-lb 认证；完全按账号隔离、不回退；旧的全局 catalog 迁移为 admin 的认证；环境（创建与 rerun）使用环境 owner 的认证；admin 可在 Codex 认证页切换账号代管；guest token 具备 `env:rw` 或 `catalog:rw` 即可管理自己的认证；node/`cluster-read`/`catalog:r` 等只读身份只能读自己的状态。
- 提交：`91d6a7eb`（`Store Codex auth per account and manage it from Codex Auth`）与 `a3466eea`（`Fail closed on missing Codex auth snapshots and harden owner UI`），均已推送 `origin/master`。
- 最终部署：镜像 `lightstar:2.1.0-polarstar-20261219-042016`（commit `a3466eea`，image id `614d99d674818382e7f22133572b8c02117d859ccdbd7ac3cb63770dba095768`）；254 上同时打 `lightstar:2.1.0`。

## 实现要点

- 存储（`pkg/service/catalog_auth.go`）：`catalog.json` v2 为 `{"version":2,"owners":{<账号>:<active/codex/deepseek/codexLb>}}`；旧顶层单账号文档在 Load 时加载为 admin 的记录（不在 Load 时改写，下一次写入升级为 v2）。每个 owner 独立三提供方与 active；`DeleteOwner` 在删除账号时清理记录；AEAD 加密/0600/无明文保持不变；保存失败回滚内存。
- API（`pkg/http/api/catalog_auth.go`、`catalog_auth_probe.go`）：所有 `/api/v1/catalog/auth*` endpoint 接受可选 `?user=<账号>`，默认调用者；指定其他账号要求管理员身份（管理员会话或 admin 角色 + `admin` scope token）且目标账号存在（否则 422 `unknown_user`）。读取自己的状态接受 `secret:r/rw`、`catalog:r/rw`、`cluster:r/rw`、`env:rw`；写入/清除/active/test/export/download 自己的记录接受 `secret:rw`、`catalog:rw`、`env:rw`（或 admin）；密码 guest 仍 403。`cluster:rw` 单独不是 Codex 认证写 scope。
- 环境注入（`cluster_environment.go`、`cluster_proxy.go`、`v1_environment.go`、`v1_diagnostics.go`）：manager 创建集群环境与代理 rerun 时显式下发 owner 快照（空快照也显式，节点不回退）；owner 快照读取失败时创建/代理 rerun 直接失败（不转发、不回退）；节点本地创建/rerun/diagnostics 使用 `environment.Owner` 的节点 catalog 记录。用户删除时清理认证记录。
- Dashboard（`codexauthpanel.js`、`catalogauthapi.js`、`permission.js`、`polarstar-catalog.js`、i18n）：管理员身份显示 **Codex 认证账号** 选择器，可代管任意账号；所有 API 调用与下载链接携带 `?user=<owner>`；`env-automation`/`owner-admin` guest token 显示自己认证的写操作但无选择器；`cluster:r`/`catalog:r` 只读；密码 guest 不显示页签；文件读取/清除确认增加 owner 变更保护；读权限提示与后端 scope 对齐（`image:rw` 单独不显示）。
- 独立 verifier（task-12）：核心功能 PASS；发现 manager 代理 rerun 在 owner 快照读取失败时未 fail-closed（可能回退到节点 catalog），已在 `a3466eea` 修复并补充测试；同时修复异步文件读取/清除确认的 stale-owner、读权限提示不一致，并补充回滚/迁移/后端探测说明。回滚风险：v2 `catalog.json` 不被旧版二进制读取，需在回滚时恢复升级前的 legacy catalog（见下）。

## 备份与部署

- 254：`/root/polarstar-deploy/20261219-042016/`（compose、`polarstar-conf`、`lightstar-conf`、tokens-before、`catalog-before.json`（legacy）、`catalog-before.key`、`catalog-after-v2.json`、containers/images/virsh/running-guests、`ROLLBACK.txt`）；`docker-compose.yml.bak-20261219-042016`。最终节点 compose 指向 `lightstar:2.1.0-polarstar-20261219-042016`。
- 250：`/root/lightstar-upgrade/20261219-042016/`（compose、conf tar、tokens、containers/images/virsh/running-guests、`ROLLBACK.txt`）；`docker-compose.autotest.yml.bak-20261219-042016`；镜像经 254→250 `docker save|gzip` 传入。250 无 `catalog.json`（没有节点本地认证记录）。
- 中间部署：`20261219-040144`（`91d6a7eb`）先部署到两机，随后 `20261219-042016`（`a3466eea`）为最终版本。250 首次仅用 `docker-compose.autotest.yml` 启动时缺少 base compose 的挂载/网络，产生临时的 `lightstar-lightstar-1` 与 `lightstar_default` 网络；立即改用合并的 `-f docker-compose.yml -f docker-compose.autotest.yml` 恢复正确容器 `lightstar`，并删除临时网络；运行中客户机未受影响。
- 回滚：`ROLLBACK.txt` 第一步可回滚到 `20261219-040144`（`91d6a7eb`，仍读写 v2 catalog）；如回滚到更早的 pre-per-account 镜像，必须同时把 `catalog-before.json`/`catalog-before.key` 恢复回 `/opt/polarstar/conf/`（会丢失升级后配置的按账号认证），否则旧版二进制无法读取 v2 并在下次写入时覆盖按账号记录。

## 测试与 live 验证

- Go：`GOCACHE=$PWD/.gocache go test -mod=vendor ./pkg/... ./cmd/... -count=1` 全通过（19 ok，0 FAIL；含新增 per-owner storage/migration、API scope/owner、manager env create、proxy rerun、node-local env 与 fail-closed 测试）。
- 浏览器：`LIGHTSTAR_TEST_CHROME_NO_SANDBOX=1 node tests/dashboard-polarstar.mjs` → 339 PASS；`tests/dashboard-tasks.mjs` → 207 PASS。
- 静态：`node --check`、i18n JSON parse、`py_compile`、`gofmt`、`git diff --check` 干净；254 polarstar/lightstar 与 250 lightstar 容器内变更静态文件的 sha256 与工作区一致。
- Live 权限套件（manager 254 + node-250，`POLARSTAR_AREAS=admin,guest,groups`，最终 `POLARSTAR_TIMEOUT=90`）：**274 PASS / 0 FAIL / 0 KNOWN-FAIL / 0 SKIP**，`residual=[]`；evidence 见 `suite-results.json`、`suite-run.log`。
- 套件重试记录：attempt1 在 194 PASS 后遇到 `/api/v1/cluster/templates` 读超时；attempt2 在 13 PASS 后遇到 node-250 代理连接重置；attempt3（无并发网络操作）完整通过。两次中断日志保留为 `suite-run-attempt1-timeout.log`/`suite-run-attempt2-reset.log`，均无 FAIL。
- Live 单独校验：部署后 admin 原有三提供方认证完整保留（active=deepseek），daniel 无认证（无 admin 回退）；`?user=zz-nobody` 返回 422 `unknown_user`；admin 下载自己的 DeepSeek 配置包为 200 zip（`config.toml` + `models.json`，0600，无 `[projects...]`）；管理员 `?user=` 代管、guest 自管理/只读/跨账号拒绝等由套件覆盖；套件后 `catalog.json` 为 v2、`owners=['admin']`、admin 认证未变；临时 admin 校验 token 已通过 API 吊销（`/api/me` 401），`tokens.json` 恢复仅 `tt`/`cc`。
- 运行状态：254 容器 `polarstar`/`lightstar` 与 250 `lightstar` 均 healthy，10010/10011 `/api/health` 均返回 `2.1.0`/`a3466eea`；254 运行客户机保持 `dpdk-es9.01`、`ub24.2`、`openlan-r3`、`ovs-r12`、`tt`，250 保持 `ub01`、`lt-cli-env-1213132530`、`openlan-arm64-0cidljqo`；`cluster probe node-250/node-254 recovered`；250 的 token 保持 3 个 admin-owned token；备份已清理临时校验 token。
