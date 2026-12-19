# PolarStar guest owner 自助（环境/目录/VM UI/节点信息/Test 按钮）— 254/250 最终部署与验证（2026-12-19）

- 需求：guest 可完整管理/删除自己创建的环境与 catalog 资源；随后补充「guest 显示 VM 所有操作 action、cluster node 信息也显示（支持没有操作权限）、create env 需要 Test 按钮、codex auth 也是」。
- 最终提交/镜像：`3ab2b48f`（`Show guest VM actions, node info and Test buttons without granting permissions`），镜像 `lightstar:2.1.0-polarstar-20261219-080930`（image id `31e6a60b4eb102de34ef650ec95a458c4bf002eafe02033ed3b8fad003e750b1`）。该镜像包含：
  - `434ef3a6` manager guest 密码会话完整管理/删除自己的环境与 catalog 资源（模板/镜像/部署密钥、分发、owner/visibility、镜像数据/公钥下载、env preflight）；
  - `9ac9a963` 通用节点代理禁止非管理员读取 `secret/{name}/private-key`（修复 guest/read token 可通过 public secret 读到私钥的安全漏洞；catalog copy 内部用 service token 不受影响）；
  - `38b61c72` 节点放置/信息可见性与更完整的 guest 测试/文档；
  - `3ab2b48f` guest VM 全部操作按钮可见（无权限禁用）、节点列表/详情/facts 可见（service-token 元数据隐藏）、guest 创建环境保留/启用 Test access、只读 Codex 认证显示禁用 Test backend；无操作权限时不授予后端权限。

## 最终行为

- **环境**：manager guest 密码会话可列出自己的环境、创建（owner=自己）、克隆、删除（含批量）；他人环境 404。环境向导支持 **Test access**（/proxy/api/v1/environment/preflight），后端对 guest 密码会话与 env:rw token 放行 preflight；引用模板/镜像/密钥仍按 owner/public 可见性校验。
- **Catalog**：guest 密码会话可经 manager 节点代理创建/删除自己的模板、镜像、部署密钥，下载自己的镜像数据与部署密钥公钥，对自己资源分发（catalog copy）和设置 owner/visibility；manager 账本 owner=guest，节点侧由 service token 执行；任务历史对 guest 只读。guest UI 只对自己拥有的 catalog 行显示操作；Add image 对 guest 使用过滤后的聚合 datastore 列表。
- **节点信息**：guest 密码会话可读节点列表/详情/facts（即使 admin-owned/private）；节点 service-token 元数据 `/api/v1/nodes/{node}/token` 仍对 guest 返回 404；节点写/网络/存储/客户机写仍拒绝。
- **VM 操作**：guest 客户机列表/详情显示全部操作按钮（启动、关机、重置、owner、强制关机、导出镜像、删除、console、SSH、诊断）；无权限的操作禁用，自己名下客户机的 console/SSH 保持可用；后端权限不变，其他 guest/节点操作仍拒绝。
- **Codex 认证/Token**：guest 密码会话继续管理自己的 Codex/DeepSeek/codex-lb 与 token；只读 Codex 认证摘要增加禁用的 **测试后端** 按钮；写/测试/导出/下载仍由后端 scope 限制。
- **安全修复**：非管理员通过节点代理读取部署密钥 `private-key`（含 public secret）统一 403；catalog copy 内部 service-token 读取保留。

## 验证（最终）

- 完整 Go：**19 ok / 0 FAIL**（`go test -mod=vendor ./pkg/... ./cmd/...`）；新增 Go 测试：guest 环境创建/克隆/删除与跨账号、模板/镜像/密钥创建/删除、镜像数据/公钥下载、owner/visibility、guest 自己的 catalog copy（实际任务）、private-key 代理拒绝（含 guest owner-admin token）、节点列表/详情/服务 token 可见性、中间件 allow-list。
- 浏览器：`dashboard-polarstar.mjs` **360 PASS**、`dashboard-tasks.mjs` **207 PASS**；覆盖 guest VM 全部禁用 actions、节点信息、env Test access、catalog 自助、只读 Codex 禁用 Test、管理员/token 流程不变。
- Live 权限套件（254 + node-250，areas `admin,guest,groups,owner`，T10）：**379 PASS / 0 FAIL / 0 KNOWN-FAIL / 1 SKIP**，`residual=[]`；SKIP 为 guest 节点可见时的 service-token 元数据检查（安全上不可见）。覆盖 guest 节点放置元数据/详情/facts、部署密钥私钥 403、guest 密码会话 deploy key 创建/公钥/owner/删除、环境/目录授权校验与 admin-owned 拒绝、guest token/admin 权限不变。证据：本目录 `suite-results.json`/`suite-run.log`。
- 部署：254 `/root/polarstar-deploy/20261219-080930/`、250 `/root/lightstar-upgrade/20261219-080930/` 均有 `ROLLBACK.txt`（第一步回 `20261219-042016` / a3466eea）；最终两机镜像 `20261219-080930`（254 node/polarstar, 250 lightstar）。
- 最终状态：254 容器 healthy，health `2.1.0`/`3ab2b48f`；250 容器 healthy；254 客户机 `dpdk-es9.01`、`ub24.2`、`openlan-r3`、`ovs-r12`、`t3`（T10 前已是 t3），250 `ub01`、`lt-cli-env-1213132530`、`openlan-arm64-0cidljqo`；admin Codex 认证保持 active=deepseek 三提供方配置；`catalog.json` v2 仅 admin owner；临时 admin 校验 token 已吊销，`tokens.json` 仅 `tt`/`cc`；250 token 3 个 admin-owned；六份改动 JS 容器内 sha256 与工作区一致。
- 中间报告：`polar-guest-owner-254-20261219-073749`（T7, 434ef3a6, 376 PASS）与 `...-075650`（T9, 38b61c72, 377 PASS/2 FAIL：当时节点详情仅 placement 可见）已被 T10 取代；修复见 `9ac9a963`/`3ab2b48f`。
