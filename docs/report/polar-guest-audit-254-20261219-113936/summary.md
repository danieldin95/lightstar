# PolarStar guest 审计显示 — 254/250 部署与验证（2026-12-19）

- 需求：「polar 的 guest 用户的审计也需要显示」。
- 提交：`0bf39d78`（`Show manager audit to guest password sessions`）；最终镜像 `lightstar:2.1.0-polarstar-20261219-113936`（image id `00ce0794fa653ff403eddb2a21c590aa54e8deeac400d32643936ca7e6431320`），包含此前已部署的 104216（侧栏布局/环境实例）与 T16–T20。
- 权限（manager guest 密码会话；guest-owned token 保持原拒绝；节点 listener 不变）：
  - `/api/audit`、`/api/audit/meta`、`/api/audit/export` 对 guest 密码会话开放；`user` 参数被强制为自己，`meta` 只返回自己的 users/actions/nodes 分面，CSV 只导出自己的记录；匿名 401、guest token 403。
  - 导航栏对 guest 密码会话显示 **Audit** 入口与自己的记录数徽标；guest token 的 Audit 入口仍在启动时移除；`#/audit` 不再回落 dashboard。
  - 审计页复用既有工具栏/筛选/分页/详情/CSV；guest 的 User 筛选只包含自己。
- 验证：
  - Go 全量 **19 ok / 0 FAIL**（新增 manager audit guest 自范围 list/meta/export 与真实 router 测试；guest cluster token 403 保持）。
  - 浏览器 `dashboard-polarstar.mjs` **374 PASS**（guest 密码会话：Audit tab/badge=12、仅自己记录、user 筛选仅 guest、导出链接；guest token 仍隐藏 Audit）。
  - Live 四区 **387 PASS / 0 FAIL / 0 KNOWN-FAIL / 1 SKIP**，`residual=[]`；新增 guest 会话审计仅自己（`?user=admin` 无效）、meta 仅自己、CSV 仅自己。证据见本目录。
  - `polarstar.html`、`polarstar.js`、`permission.js`、`polarstar-audit.js`、`polarstar-menu.js` 容器内 sha256 与工作区一致。
- 部署/回滚：254 `/root/polarstar-deploy/20261219-113936/`、250 `/root/lightstar-upgrade/20261219-113936/`，两机 manager+node 均为 T21；`ROLLBACK.txt` 回上一版 `20261219-104216`；两机 healthy，health `2.1.0`/`0bf39d78`；临时 `zz-auth-verify` 已吊销，最终 tokens `cc`/`tt`，catalog v2 仅 admin。
