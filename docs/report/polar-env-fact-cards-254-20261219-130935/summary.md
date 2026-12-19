# Environment details 事实改为多列卡片 — 254/250 部署（2026-12-19）

- 需求：「Owner / Node / Clone mode / Image / Created at / Project ... 做成 card 吧」「可以 card 多列展示」。
- 提交：`10014da0`（`Show environment facts as multi-column cards`）；镜像 `lightstar:2.1.0-polarstar-20261219-130935`（image id `0a49ca27c2ce6a38e2514cae7d384100db77390f0f06c0c4eed4277322b8d6c0`）。
- 实现：
  - 环境详情页与节点本地弹窗的 `label/value` 事实改为响应式多列 `.res-fact` 卡片网格（3 列；≤1200px 2 列；≤768px 1 列），卡片样式复用 overview 指标卡（圆角浅底、标签大写小字、值加粗）。
  - Overview 的 Owner/Node/Clone mode/Image/Created at，以及 Project 的 Project URL/Git ref/Guest path/Deploy key 都成为卡片；Post-create commands 使用 `.res-fact-wide` 跨整行显示。
  - Overview 顶部 State/Task/Template 指标卡与下方事实卡片保持同一视觉语言；Instances 表仍在其后。
- 验证：浏览器 `dashboard-polarstar.mjs` **377 PASS**（新增/更新：`.res-facts` 为 grid、`grid-template-columns` 多列、`.res-fact` 卡片背景、节点本地弹窗 facts 也为 grid）；无后端/API 变更，Go 全量 19 ok 与 live T21 387 PASS / 0 FAIL / 1 SKIP 继续适用；`main.css`/`polarstar-environments.js` 容器内 sha256 一致（`fd358c95078a`/`3290e17354bc`）。
- 部署/回滚：254 `/root/polarstar-deploy/20261219-130935/`、250 `/root/lightstar-upgrade/20261219-130935/`，`ROLLBACK.txt` 回 T27 `20261219-125846`；两机 healthy，health `10014da0`；tokens 保持 `cc`/`tt`。
