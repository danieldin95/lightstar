# PolarStar 权限修复与回归（node-250 / manager 254）— 2026-12-18/19

- 代码：`78b8173f`（`Unify legacy token scopes and lock down global credentials`）；其后仅补文档/脚本/注释，已随记录提交。
- 被测部署：manager 254 与 node-250 均升级到 `lightstar:2.1.0-polarstar-20261218-235111`（commit `78b8173f`）。
- 时间：2026-12-18 23:51–2026-12-19 00:07 +08:00。
- 范围：修复上一轮 `docs/report/polar-permission-250-20261218-2230` 与 `polar-permission-suite-250-20261218-2320` 中的 #1–#6，补 Go 单测/回归并在 250 实测。

## 修复内容

| # | 问题 | 修复 | 主要文件/测试 |
|---|---|---|---|
| 1 | 代理集合 GET `?name=<own>` 泄露节点全量集合（secret/template/instance） | `proxyOwnerGuard` 对非 POST 集合请求一律 403 `forbidden` "use the filtered cluster resource endpoint"（不论是否带 `?name=`）；item GET 与 collection POST 创建保持原语义 | `pkg/http/api/cluster_proxy.go`、`permission_regression_test.go` `TestProxyCollectionGetRejectsNameFilter` |
| 2 | manager 集群级 Codex/DeepSeek/codex-lb 凭据可被 guest-owned `catalog:rw`/`owner-admin` 导出/修改 | 敏感操作（Set/Clear/SetActive/Test/Export/Download）额外要求 `IsAdmin(user) && HasScope(user, admin)`（管理员会话通过；admin-owned 无 admin scope token 与 guest-owned token 均 403）；状态 GET 保持读 scope；UI `canWriteCodexAuth()=isAdmin() && has("admin")` 并通过 `authWriter` 传给 CodexAuthPanel | `pkg/http/api/catalog_auth.go`、`catalog_auth_probe.go`、`permission.js`、`polarstar-catalog.js`、`catalog_auth_test.go`、`tests/dashboard-polarstar.mjs` |
| 3 | 非 owner 可 typed action/delete 另一个账号的 public 客户机 | `scopedGuestTarget` 区分读/写：读仍允许 public；写改用 `clusterGuestWritable`（owner-only），非 owner 返回 404 `instance_not_found`；owner/管理员保持可用；env 成员路径不变 | `pkg/http/api/cluster_environment_guest.go`、`TestClusterGuestPublicReadOnly` |
| 4 | `/api/v1/nodes/{node}/token` 未检查节点可见性，隐藏 guest 仍可读 service token 元数据 | `Cluster.NodeToken` 先调用 `clusterNodeAllowed`，与 `/nodes/{node}` 一致（隐藏 → 404 `node_not_found`） | `pkg/http/api/cluster_token.go`、`TestNodeTokenRequiresNodeVisibility` |
| 5 | manager legacy `/api/user*` 对 admin-owned 低权限 token 放行，可读取用户/签发 admin-scope token | `userAdmin`/`userTokenAdmin` 对 token 身份额外要求 `HasScope(admin)`（会话保持 admin 角色）；manager legacy 写操作在中间件要求 admin scope；token `/api/user*` 读绕过用户名读缓存；manager `/api/audit*` 保留管理员角色 + cluster 读例外 | `pkg/http/api/user.go`、`pkg/http/server.go`、`pkg/http/legacy_token.go`、`legacy_token_test.go`、`token_user_test.go` |
| 6 | node legacy `/api/*` 对 admin-owned 窄 scope token 放行（可读写 legacy 管理面） | 新增节点 legacy token scope 映射：admin scope 全权；`/api/me` 任意；`tokenMetadataRead` 例外；`/api/user*`、`/api/audit*` admin-only；instance→`instance:r/rw` 或 `node:instances:r/rw`；network/bridge→`node:networks:*`；datastore→`node:datastores:*`；iso/upload→image/template/node:datastores；hyper/physical/sriov 读→`node:facts:r`；proxy/tcp 读→instance/node:instances；其余 admin-only。manager 通用代理凭 node-service token 仍可访问映射后的 instance/network/datastore/hyper/bridge 等 legacy 路径 | `pkg/http/legacy_token.go`、`pkg/http/server.go`、`legacy_token_test.go` |

同步更新：`docs/api-permissions.md`（§0/§2.3/§3/§4/§5/§6/§10/§11/§12）、`docs/cli.md`、`docs/dashboard.md`、`docs/dashboard.zh-CN.md`、`docs/automation.md`、`tests/README*.md`、`tests/polarstar-permission.py`（已知缺口改为强制断言，并增加 node legacy 代理检查）。

## 验证结果

- Go 全量：`GOCACHE=/tmp/lightstar-gocache go test -mod=vendor ./pkg/... ./cmd/... -count=1` → 全部通过（`pkg/http` 15.3s、`pkg/http/api` 123.1s 等）。
- 浏览器：`LIGHTSTAR_TEST_CHROME_NO_SANDBOX=1 node tests/dashboard-polarstar.mjs` → ALL PASSED（含新增 guest owner-admin Codex 认证只读场景，runner 只读预期保持）。
- Live 回归（`tests/polarstar-permission.py`，manager 254 `78b8173f` + node-250 `78b8173f`）：
  **280 项：280 PASS / 0 FAIL / 0 KNOWN-FAIL / 0 SKIP**（exit 0）；清理 `residual=[]`（manager 用户 admin/daniel、token tt/cc；node-250 无 `pp-*` 资源）。
  其中覆盖：admin-owned `cluster:r` token `/api/user` GET/POST 均 403（不再签发 token）；guest-owned `owner-admin`/`catalog:rw` export/download/test 均 403、状态 GET 仍 200；隐藏节点 `/token` 404；代理 `?name=` secret/template/instance 均 403；非 owner 删除 public 客户机 403/404；admin 代理 node legacy instance/network/datastore/hyper 通过 node-service scope 映射 200，node legacy user/audit 被节点拒绝并由 manager 收口为 502 `node_auth`。
- 节点 legacy 现场矩阵（250 升级后，临时 admin-owned token，已全部吊销）：`node:facts:r` token：`/api/instance|user|audit` 403、`/api/hyper` 200；`instance:r`：`/api/instance` 200、写 403、`/api/network|user` 403；`instance:rw`：写探针进入 handler（404 而非 403）；node-service 风格 token：instance/network/datastore/hyper/bridge 200、user/audit 403；admin scope token：user/audit 200；admin 会话：user 200。
- 部署后：254 两容器 healthy（`2.1.0`/`78b8173f`），10010/10011 health 正常；250 lightstar healthy（`2.1.0`/`78b8173f`），运行中客户机保持 `lt-cli-env-1213132530`、`openlan-arm64-0cidljqo`、`ub01`、`ub02`。

## 部署与回滚

- 254：构建 `/root/lightstar-build-20261218-235111/`（`Dockerfile.deploy`，`--build-arg COMMIT=78b8173f`）；镜像 `lightstar:2.1.0-polarstar-20261218-235111`（id `sha256:318722870ee8e510ec93b6f6191eae67955bcae888744a90a4f4db1fa628f9e`，同时打 `lightstar:2.1.0`）。备份 `/root/polarstar-deploy/20261218-235111/`（compose、lightstar/polarstar conf、容器/镜像/客户机快照、ROLLBACK、DEPLOY）及 `/opt/lightstar/docker-compose.yml.bak-20261218-235111`；旧镜像 `lightstar:2.1.0-polarstar-20261218-151614` 保留。
- 250：通过 254→250 传镜像（`docker save | gzip` → 250 `docker load`，250 报 image id `sha256:54018343f6075f4265cf211b30ea54b38d1b46b5fda2fbb9bae34378801c45c9`，同一 tag/commit）；备份 `/root/lightstar-upgrade/20261218-235111/` 与 `/opt/lightstar/docker-compose.autotest.yml.bak-20261218-235111`；旧镜像 `lightstar:2.1.0-polarstar-20261217-152102` 保留。
- 回滚脚本见两个备份目录的 `ROLLBACK.txt`（恢复 compose、重新 tag 旧镜像、force-recreate）。

## 清理与残留

- 临时 token/用户/客户机/模板/密钥均清理；manager owners 无 `pp-*`；node-250 token 列表恢复 `polar-ci`、`polarstar-node-r3`、`polarstar-node-r4`；用户 `admin`/`ciadmin`；运行中客户机未变化。node 一次性 admin 会话 key 文件 `/tmp/node250-admin.key` 已删除（会话记录按设计保留在服务端 session.json，到期失效）。
- 既有环境行为未变：node-250 `instances.json` 的 federation DELETE 不清理 automation metadata（当前 HEAD 的 `Node.InstanceDelete` 仍未调用 `Meta.Del`），本次测试新增了 `pp-555998-guest`、`pp-ff28d5-guest` 两条 metadata-only 记录，累计 7 条 `pp-*` 不可见记录；无 API 可清，需节点重启/改配或后续代码修复。
- 未触碰 254 其它 OpenLAN 容器；未执行 longrun/case；审计历史按设计追加。

## 产物

- `run.log`：live 权限套件 280 项逐条结果
- `suite-results.json`：机器可读结果（summary 280/0/0/0，cleanup，residual=[]）
- `summary.md`（本文件）
- 修复前证据：`../polar-permission-250-20261218-2230/`、`../polar-permission-suite-250-20261218-2320/`
- 代码测试：`pkg/http/legacy_token_test.go`、`pkg/http/api/permission_regression_test.go`、`pkg/http/api/catalog_auth_test.go`（新增 `TestCatalogAuthAPIAdminOnlyCredentials`）、`pkg/http/api/token_user_test.go`（新增 `TestLegacyUserTokenScopeRequiresAdminScope`）
