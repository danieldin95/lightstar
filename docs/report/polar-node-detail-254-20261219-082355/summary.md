# PolarStar 节点详情与标签搜索 — 254/250 部署与验证（2026-12-19）

- 需求：「polar 中 node 需要可以显示 detail 信息，并且 node 可以用 label search」。
- 提交：`1de9c43b`（`Add PolarStar node details and label search`），已推送 `origin/master`；镜像 `lightstar:2.1.0-polarstar-20261219-082355`（image id `b6508fb172f79971ae340e59cb125fc5a80c7dc485b72a0306bf0b7c637e71e4`），包含 T10 全部 guest owner 自助/安全/VM 操作/Test 功能。
- 变更：
  - Cluster 页新增节点搜索框（`#node-filter`，**按名称或标签搜索节点**）：匹配节点名称、owner/role/tenant/URL/node ID/状态/版本/架构和所有 `key=value` 标签；空格分隔多个词按 AND 组合（如 `site=lab gpu=a100`）；无匹配显示空态行。
  - 节点名称变为可点击按钮，打开 **节点详情** 对话框；写权限操作菜单新增 **详情**。详情显示登记元数据（节点名、node ID、状态/消息、URL、owner/visibility、认证方式、用户名、Insecure、role、tenant、version/commit、last seen）、标签、能力列表和 facts（架构/型号、cores/threads/利用率、内存、实例分配、数据存储容量）；service-token 元数据不在详情中显示。
  - guest 密码会话也可打开节点详情、搜索/过滤节点（节点 info 可见），仍无节点写操作和操作菜单。
  - 新增/更新中英文 i18n 键，更新 Dashboard 文档（EN/ZH）与浏览器测试。
- 验证：
  - 浏览器 `dashboard-polarstar.mjs` **363 PASS**；`dashboard-tasks.mjs` **207 PASS**；新增 admin/guest 节点详情与标签过滤（含 AND 组合、空态、清除）测试。
  - Live 权限套件（T11，254 + node-250，`admin,guest,groups,owner`）：**379 PASS / 0 FAIL / 0 KNOWN-FAIL / 1 SKIP**，`residual=[]`；SKIP 为 guest 节点可见时的 service-token 元数据检查。证据见本目录 `suite-results.json`/`suite-run.log`。
  - Go 代码自 T10（`3ab2b48f`，19 ok / 0 FAIL）未改动；本次仅静态 JS/i18n/测试/文档。
- 部署：254 `/root/polarstar-deploy/20261219-082355/`、250 `/root/lightstar-upgrade/20261219-082355/`，各有 `ROLLBACK.txt`（回 T10 `20261219-080930`）；两机 healthy，health `2.1.0`/`1de9c43b`；`cluster.js`/i18n 容器内 sha256 与工作区一致；最终 tokens 仅 `tt`/`cc`，`catalog.json` v2 仅 admin；临时 admin token 已吊销。T10 报告见 `../polar-guest-owner-254-20261219-080930/`。
