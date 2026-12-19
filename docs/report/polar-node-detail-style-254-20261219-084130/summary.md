# 节点详情对齐环境详情样式 — 254/250 部署与验证（2026-12-19）

- 需求：「node detail 对齐 env detail 的 style」。
- 提交：`d4b38da5`（`Align node detail dialog with environment detail style`）+ `8a515e30`（文档补充）；镜像 `lightstar:2.1.0-polarstar-20261219-084130`（image id `7c7b985b8d9ddec1e4ffb3f096c05968b06d72de909dd04a12b75bae8c4c1ba7`）。
- 对齐内容：
  - 标题改为与 **Environment details** 相同的简单 modal title（`Node details`，不再带图标/节点名后缀；节点名在详情首行）。
  - 内容改为单个 `<dl class="row mb-0">`，统一 `dt.col-sm-4` / `dd.col-sm-8`（`overflow-wrap:anywhere`），状态使用环境详情同样的 `st-*` 状态徽标，去掉自定义小字/大写分节标题。
  - 页脚改为与 env detail 相同的 **Refresh** + **Close** 按钮（图标样式一致）；Refresh 重新读取节点 registry 与 facts 并原地刷新详情。
  - 保留原有字段：节点名/node ID/状态/URL/owner/visibility/认证/用户名/Insecure/role/tenant/version/commit/最后在线/标签/能力/facts（CPU/内存/实例分配/存储容量）；不显示 service-token 元数据。
- 验证：
  - 浏览器 `dashboard-polarstar.mjs` **363 PASS**（新增校验：单个 `dl.row.mb-0`、dt/dd 数量相等、Refresh/Close 页脚、Refresh 重新请求 facts）；`dashboard-tasks.mjs` 自 T11 起未变（207 PASS）。
  - Live 四区套件（T12）：**379 PASS / 0 FAIL / 0 KNOWN-FAIL / 1 SKIP**，`residual=[]`；SKIP 仍为 guest 可见节点时的 service-token 元数据检查。证据见本目录。
- 部署：254 `/root/polarstar-deploy/20261219-084130/`、250 `/root/lightstar-upgrade/20261219-084130/`，各含 `ROLLBACK.txt`（回 T11 `20261219-082355`；更早见 T10/T9 链）；两机 healthy，health `2.1.0`/`8a515e30`；`cluster.js` 容器内 sha256 与工作区一致（`89423178a6a4`）；临时 admin token 已吊销，tokens 仅 `tt`/`cc`，catalog v2 仅 admin。
