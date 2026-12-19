# 详情页 node 信息移到页面标题旁 — 254/250 部署（2026-12-19）

- 需求：截图显示 guest 详情的 node 信息仍单独占一行（`Node node-250`），上方标题旁为空；用户指出「显示的位置不对」。
- 提交：`a5f28c4d`（`Move detail node info into the page title`）；镜像 `lightstar:2.1.0-polarstar-20261219-095002`（image id `513ea6870c786d9b6704b6e7217ee937b63a735824492c11fc2c3307469d5958`），包含 T18 侧栏用户信息、T16 guest-owner VM 操作与 T17 title。
- 实现：
  - guest / network / datastore / environment 详情页头部标题行新增 `.page-head-node` 紧凑节点徽标（rack 图标 + 节点名，悬停 `Node <node>`），与页面标题同一行；移除操作栏下方单独的 `Node node-...` 行（environment 的 facts 区仍保留 Node 字段）。
  - datastore 副标题只保留类型（`dir`），environment 副标题只保留 owner（`alice`）；节点由标题旁徽标承载。guest/network 副标题不变；浏览器标签页标题继续包含 `name · node`。
- 验证：浏览器 `dashboard-polarstar.mjs` **365 PASS**（新增/更新：`#guest-node`/`#net-node`/`#ds-node`/`#env-node` 徽标文本、操作栏下方不再有 node 行、datastore/env 副标题更新、document.title 仍带 node）；无后端/API 变更，T17 live **385 PASS / 0 FAIL / 1 SKIP** 继续适用。
- 部署/回滚：254 `/root/polarstar-deploy/20261219-095002/`、250 `/root/lightstar-upgrade/20261219-095002/`，`ROLLBACK.txt` 回 T18 `20261219-094340`；两机 healthy，health `2.1.0`/`a5f28c4d`；未注入临时 token，tokens 保持 `cc`/`tt`/既有 `k8s-env-setup`，catalog v2 仅 admin。
