# guest-owned token 权限上限（254 manager + 250 node）— 2026-12-19

- 代码：`2c8518ae`（`Limit guest-owned tokens to allowed permission groups`）。
- 部署：254 两容器与 250 `lightstar` 均升级到 `lightstar:2.1.0-polarstar-20261219-010700`（commit `2c8518ae`）。
- 策略：PolarStar 管理面 guest 所属 token 只能拥有 `cluster-read`（`cluster:r`）、`env-automation`（`catalog:r`、`env:rw`）、`owner-admin`（`catalog:rw`、`image:rw`、`guest:rw`、`network:rw`）三组及其细粒度子集；`cluster-write`（`cluster:rw`）与 `admin` scope 仅 admin 所属 token 可签发。节点 listener 的节点侧 scope（`instance:*`、`template:*`、`secret:*`、`node:*`）不变，但 guest token 两端都不得携带 `admin`。

## 实现与测试

- `service.ValidateTokenScopesForOwner`：guest owner 的 `admin`/`cluster:rw` 返回错误；两个签发入口 `POST /api/v1/token`、`POST /api/user/{name}/token` 按目标 owner 实际角色校验，返回 422 `invalid_token`。
- 认证：`AuthenticateTokenValue` 与 `applySessionToken` 拒绝存量违规 guest token（Bearer/Basic 401、token 登录失败、会话失效）；`HasScope` 对 guest token 忽略 `admin`、拒绝 `cluster:rw`（纵深防御）。
- Dashboard：所属账号为 guest 时隐藏并清除 **Cluster · read/write**、显示限制提示；锁定 guest 过滤时对未知角色按 guest 处理（fail-closed）；节点壳不受影响。
- Go 全量：`GOCACHE=$PWD/.gocache go test -mod=vendor ./pkg/... ./cmd/... -count=1` 通过；浏览器：`dashboard-polarstar.mjs` 333 PASS、`dashboard-tasks.mjs` 207 PASS。
- 独立 verifier 隔离 live server：guest 三组 201 且可用；guest `cluster-write`/`cluster:rw`/`admin`（含混合 scope、两个签发入口、admin token 调用者）422 且不落库；admin-owned `cluster-write`/`admin` 仍 201；store 注入的存量违规 guest token Bearer/Basic/token-login/旧会话全部拒绝；admin→guest 角色变更后原 admin/cluster-write token 失效；节点 listener 上 guest 节点 scope 仍 201、admin/cluster-write 422。

## Live 验证（254 + 250，`2c8518ae`）

- 部署前审计：254 管理面 token `tt`/`cc`/`zz-guest-probe` 均为 daniel（guest）且 scope 在允许集合内；250 仅 3 个 admin-owned 节点 token；无违规存量 token。
- 为 live 校验临时向 254 `tokens.json` 注入 admin 校验 token 与 guest 违规 token（重启加载），并延长临时 guest 探测 token；验证后全部通过 API 吊销，`tokens.json` 恢复为 `tt`/`cc` 两个 guest token，校验 admin token 自吊销后自己访问返回 401。
- 结果：允许的 guest 探测 token `/api/v1/token/self` 200；注入的 guest `cluster:r+cluster:rw` 与 guest `admin` token 均 401；临时 admin token `/api/me` type=admin。
- `POLARSTAR_AREAS=admin,guest,groups` live 套件（manager 254 + node-250）：**217 PASS / 0 FAIL / 0 KNOWN-FAIL / 0 SKIP**，清理 `residual=[]`；覆盖 guest 三组创建 201、guest cluster-write/cluster:rw/admin 在两个签发入口 422、admin-owned cluster-write 展开与接口、现有 admin/guest/owner 检查。
- 部署后：254 两容器、250 `lightstar` 均 `healthy`；10010/10011（254）与 10010（250）`/api/health` 返回 `2.1.0`/`2c8518ae`；两机 `/var/lightstar/static` 353 个文件与工作区 sha256 一致，HTTP 静态文件含 `tokenGroupsForOwner` 与 `token guest group hint`；`/ui/login` 200；未认证 `POST /api/v1/token` 401；254 运行客户机 `dpdk-es9.01`、`openlan-r3`、`ovs-r12`、`tt`、`ub24.2` 未变，250 运行客户机 `lt-cli-env-1213132530`、`openlan-arm64-0cidljqo`、`ub01` 未变（`ub02` 部署前已关机）；`cluster probe node-250/node-254 recovered`；254 核心配置 sha256 未变，`auth.json` 语义相等（仅 admin/daniel）。

## 部署与回滚

- 254：构建 `/root/lightstar-build-20261219-010700/`，`--build-arg COMMIT=2c8518ae`；镜像 `lightstar:2.1.0-polarstar-20261219-010700`（id `1ac07ad1f76a724980c97adde34164e6fb25bb778a8f160749ad53ea1663fb30`，同时打 `lightstar:2.1.0`）。备份 `/root/polarstar-deploy/20261219-010700/`（含 compose、conf、`tokens-before` 快照、容器/镜像/客户机快照、`ROLLBACK.txt`）及 `/opt/lightstar/docker-compose.yml.bak-20261219-010700`、`docker-compose.polarstar.yml.bak-20261219-010700`；旧镜像 `lightstar:2.1.0-polarstar-20261218-235111` 保留。
- 250：镜像经 254→250 `docker save|gzip` → `docker load` 传入（250 报 image id `7dc3a42959dfbf7211cd79407518a380d88235ad67fea1ae950e95c6a5da3286`，同 tag/commit）；备份 `/root/lightstar-upgrade/20261219-010700/`（含 compose、`lightstar-conf.tar.gz`、`tokens-before.json`、容器/镜像/客户机快照、`ROLLBACK.txt`）及 `/opt/lightstar/docker-compose.autotest.yml.bak-20261219-010700`；旧镜像 `lightstar:2.1.0-polarstar-20261218-235111` 保留。
- 回滚：见各备份目录 `ROLLBACK.txt`（254 同时恢复备份的 `polarstar-conf/tokens.json` 以撤销验证用临时 token；恢复 compose、重新 tag 旧镜像、force-recreate）。
