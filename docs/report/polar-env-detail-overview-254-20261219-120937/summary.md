# Environment details 去重与 overview 风格 — 254/250 部署（2026-12-19）

- 需求 1：「env details 中 Instance k8s-dev-master, k8s-dev-worker 显示多余的，下面已经有 members」。
  - 提交 `d1653512`（`Remove duplicate instance row from environment details`，T23 镜像 `20261219-120335`）：受管环境详情的弹窗 facts 与详情页指标卡不再重复显示 Instance（成员链接/日志按钮只在下方 Members 表出现）；节点本地环境保留单个 Instance 字段。
- 需求 2：「Environment details 的 label value 域使用 overview 的方式组织，现在跟下面的 members 展示，不太协调」。
  - 提交 `3445b305`（`Use overview-style facts in environment details`，最终镜像 `lightstar:2.1.0-polarstar-20261219-120937`，image id `569d467c4a4ffcf25cd3e23e4cb3a57eda286aeb8e767d600cffc56b3b6fe98e`）。
  - 实现：环境详情弹窗 label/value 域从居中 `detail-kv-only` 定义表改为 overview 风格：`.res-overview > dl.res-facts > .res-fact`（label 固定宽、值左对齐、全宽），与下方 Members 表对齐；Node details 与 catalog details 仍保持居中 `detail-kv-only`。
- 验证：浏览器 `dashboard-polarstar.mjs` **375 PASS**（环境详情：非 `detail-kv-only`、`.res-facts` 为 flex-column、`.res-fact` 数量、仅 Members 表含成员链接/日志、无重复 Instance；页面详情无 Instance 指标）；无后端/API 变更，T21 Go 全量 19 ok 与 live **387 PASS / 0 FAIL / 1 SKIP** 继续适用；`polarstar-environments.js` 容器内 sha256 一致（`ddeb0cd0000e`）。
- 部署/回滚：254 `/root/polarstar-deploy/20261219-120937/`、250 `/root/lightstar-upgrade/20261219-120937/`，两机 manager+node 均为 T24；`ROLLBACK.txt` 回 T23 `20261219-120335`（T23 再回 T22 `20261219-115444`）；两机 healthy，health `2.1.0`/`3445b305`；未注入临时 token，tokens 保持 `cc`/`tt`。
