# 详情 label/value 居中（node / env / catalog）— 254/250 部署（2026-12-19）

- 需求：先要求 label/value-only 的 details 居中，随后补充「env 和 catalog 的 details 中 label/value 也要居中显示」。
- 提交与镜像：
  - `0a51b519`（`Center label/value-only detail dialogs`）→ 中间镜像 `lightstar:2.1.0-polarstar-20261219-085200`；
  - `9bd0d8eb`（`Center env and catalog detail label/value blocks`）→ 最终镜像 `lightstar:2.1.0-polarstar-20261219-085740`（image id `02a6f67b56659d48597650b415a21672dbd0b89c1bd5edd0a79fb9d95df68d97`）。
- 样式：`polarstar.html` 新增 `.detail-kv-only`：label/value 定义块用 `fit-content` 两列 grid 在 modal 内居中，label 右对齐、value 左对齐。Node details 始终居中；Environment details 和 catalog 资源/任务详情中的 label/value 也使用该居中样式，成员表、操作栏、任务条目列表保持全宽原样。
- 验证：浏览器 `dashboard-polarstar.mjs` **363 PASS**（computed style 校验：`display:grid`、`justify-content:center`、dt 右对齐、dd 左对齐，覆盖 node/env/catalog 详情）；`dashboard-tasks.mjs` 上一轮 207 PASS；无后端/API 变更，T12 live 四区 **379 PASS / 0 FAIL / 1 SKIP** 继续适用。`polarstar.html`、`cluster.js`、`polarstar-environments.js`、`polarstar-catalog.js` 容器内 sha256 与工作区一致。
- 部署/回滚：254 `/root/polarstar-deploy/20261219-085740/`、250 `/root/lightstar-upgrade/20261219-085740/`，`ROLLBACK.txt` 回 T13 `20261219-085200`（再回 T12 `084130`）；两机 healthy，health `2.1.0`/`9bd0d8eb`；未注入临时 admin token，tokens 保持 `tt`/`cc`。
