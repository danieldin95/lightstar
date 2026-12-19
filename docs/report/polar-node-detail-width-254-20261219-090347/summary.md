# 详情弹窗与 label/value 块固定宽度 — 254/250 部署（2026-12-19）

- 需求：「catalog / env 的 detail 宽度固定下」。
- 提交：`b6db5410`（`Fix detail dialog and label/value widths`）；镜像 `lightstar:2.1.0-polarstar-20261219-090347`（image id `6eef2116c2916d9208903fa6353758335a0cb2912eb513596ce0b6bd0e1a49c2`）。
- 实现：
  - `modal.css` 把 Node details 也纳入与 catalog/environment details 相同的固定弹窗宽度 `min(800px, 94vw)`。
  - `polarstar.html` 的 `.detail-kv-only dl.row` 从 `fit-content` 改为固定 `min(720px, 100%)`，在弹窗内继续居中（label 右对齐、value 左对齐）。
  - 成员表、操作栏和任务列表仍保持全宽。
- 验证：浏览器 `dashboard-polarstar.mjs` **363 PASS**；无后端/API 变更，T12 live 四区 **379 PASS / 0 FAIL / 1 SKIP** 继续适用；`modal.css`/`polarstar.html` 容器内 sha256 与工作区一致（`a7e9fe8e8bef`/`d28ff1d48c93`）。
- 部署：254 `/root/polarstar-deploy/20261219-090347/`、250 `/root/lightstar-upgrade/20261219-090347/`，各有 `ROLLBACK.txt` 回 T14 `20261219-085740`；两机 healthy，health `2.1.0`/`b6db5410`；未注入临时 admin token，tokens 保持 `tt`/`cc`。
