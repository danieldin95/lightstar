# Guest 详情低频操作归入 More 菜单 — 254/250 部署（2026-12-19）

- 需求：「polar 的 guest 的不常用的 action 需要归类放在一起，避免铺开太多」。
- 提交：`cd2aa8e5`（`Group less-frequent guest VM actions behind More`）；镜像 `lightstar:2.1.0-polarstar-20261219-100812`（image id `a2b53d49f68c14dc24460680ffcf405725016d30640b03b50d4f669f7860141f`），包含 T19 标题旁 node 徽标、T18 侧栏用户信息、T16 guest-owner VM 操作。
- 实现：
  - 内联主操作：**Power on / Shutdown / Reset / Console / SSH access**。
  - **More** 下拉：**Set owner / Export image / Diagnostics**，分隔线后 **Force off / Delete**（危险项红色）；Bootstrap dropdown，`#guest-more` / `#guest-more-menu`。
  - 权限/状态逻辑不变：guest 密码会话仍看到全部 10 个动作，自己名下按状态启用，他人名下全部禁用（仍可打开 More 查看）；environment-only token 只在 More 中显示 Force off/Delete；admin/guest token 行为保持。
  - 新增 i18n `more actions`（More / 更多）与下拉样式；桌面/窄屏不再铺开 10 个按钮。
- 验证：
  - 提交树干净浏览器 `dashboard-polarstar.mjs` **366 PASS**（新增 More 分组、打开/关闭菜单断言；更新 guest/owner 按钮计数与禁用断言）。
  - 无后端/API 变更，T17 live 四区 **385 PASS / 0 FAIL / 1 SKIP** 继续适用。
  - `polarstar.html`、`polarstar-guest-detail.js`、`en-US.json`、`zh-CN.json` 容器内 sha256 与提交版本一致。
- 部署/回滚：254 `/root/polarstar-deploy/20261219-100812/`、250 `/root/lightstar-upgrade/20261219-100812/`，`ROLLBACK.txt` 回 T19 `20261219-095002`；两机 healthy，health `2.1.0`/`cd2aa8e5`；未注入临时 token，tokens 保持 `cc`/`tt`/既有 `k8s-env-setup`，catalog v2 仅 admin。
