# Node detail 信息分组 section — 254/250 部署（2026-12-19）

- 需求：「node detail 的信息需要 group 一下 section」。
- 提交：`7b8320b2`（`Group node detail facts into sections`）；镜像 `lightstar:2.1.0-polarstar-20261219-133035`（image id `346361644350560941def23895e5d21ed8eb039124c0d5f9354cd506ed2a11f1`）。
- 实现：节点详情 facts 卡片按章节分组——**Registration**（节点 ID、URL、owner/可见性、认证、用户名、Insecure、role、tenant）、**Runtime**（版本/commit、最后在线）、**Labels & capabilities**、**Storage**（容量宽卡片）；章节标题使用既有 `h3.h6.text-uppercase` 样式，新增 `registration`/`runtime`/`labels and capabilities` i18n key。
- 验证：浏览器 `dashboard-polarstar.mjs` **377 PASS**（5 个 `.res-overview`、4 个 `.res-facts`、章节标题顺序、Storage 宽卡、admin/guest 页面）；无 API 变更，Go 19 ok 与 live T21 387 PASS / 0 FAIL / 1 SKIP 继续适用；`cluster.js` 容器内 sha256 一致。
- 部署/回滚：254/250 镜像 `20261219-133035`，`ROLLBACK.txt` 回 T29 `132251`；两机 healthy，health `7b8320b2`；tokens 保持 `cc`/`k8s-ovn-verify`/`tt`。
