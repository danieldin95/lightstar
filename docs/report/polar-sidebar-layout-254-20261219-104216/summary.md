# PolarStar 侧栏身份块与底部布局优化 — 254/250 部署（2026-12-19）

- 需求：「这个布局你优化下」+ 截图：PolarStar 左侧栏底部在页面加载时显示空头像圆、用户名 `admin` 下方重复原始角色 `admin`，版本 `2.1.0` 与 `Log out` 各自居中换行；页面初始化后布局也不够紧凑。
- 提交：`5d39d3d1`（`Polish PolarStar sidebar identity and footer layout`）；镜像 `lightstar:2.1.0-polarstar-20261219-104216`（254 image id `sha256:941efe61fe76bdff7344b0d857767a8bf583d7d5f2b930a5cba22b3c9a99e838`，250 本地 id `sha256:6768536d1db53233932fff76510a56ea5043150ea3e4190578dfe2a107a29c17`），基于 T21 `6c2da4e3`。
- 实现：
  - 服务端先渲染身份块：`ClusterUI.Index` 传入 `Initial`（用户名首字母大写，空名 `?`）、`RoleLabel`（`Administrator`/`Guest`）、`RoleClass`（`is-admin`/`is-guest`）；`polarstar.html` 的 `#polarstar-user` 直接带角色类、`Signed in as: <name> (<role>)` 的 title/aria-label、首字母头像与角色文字。脚本与语言包加载前首屏即与最终状态一致，不再闪现空头像/原始 `admin`/`guest`；`polarstar.js` 仍按当前语言覆盖角色与提示。
  - 修复头像主题色选择器：由不匹配的 `.polarstar-user.is-admin/.is-guest` 改为 `.polarstar-side-user.is-admin/.is-guest`；头像 32px，加 inset 描边；管理员青蓝 `rgba(56,189,248,.22)`/`#bae6fd`，来宾琥珀 `rgba(251,191,36,.2)`/`#fde68a`。
  - 底部布局：身份行（头像 + 用户名/角色）在上，版本与 `Log out` 在下方同一行两端对齐（space-between、垂直居中、悬停/焦点态、focus-visible 描边）；移除原先 column 居中的覆盖。只读 chip 压缩后仍与版本/退出同排；折叠态保留居中头像 + 退出图标，移动端保持顶部栏右对齐。
- 验证：
  - 浏览器 `dashboard-polarstar.mjs` **372 PASS / 0 FAIL**（新增 4 项：admin/guest 服务端首屏身份与 hydration 后一致；头像主题色 + 版本/退出同排、在侧栏内；身份块在底栏上方）。
  - Go `go test ./pkg/http/...` 通过（`TestClusterGuestReadOnlyDashboard` 增加 guest 首屏 `is-guest`/`B`/`Guest`/`Signed in as: bob (Guest)` 断言；`TestNodeAndClusterSessionCookiesCoexist` 增加 admin 首屏 `is-admin`/`A`/`Administrator`/`Signed in as: admin (Administrator)` 断言）。
  - Live：254/250 均 healthy，health（254 10010/10011、250 10010）返回 `2.1.0`/`5d39d3d1`；`polarstar.html` 在 254 两容器与 250 容器内 sha256 `c9385736864eef3e95e008ba72a22b75b32311f4cde9a0ba2c26347f1d6a29de` 与工作区一致。
  - Live 首屏 HTML（管理员会话）已含 `polarstar-side-user is-admin`、头像 `A`、角色 `Administrator`、`Signed in as: admin (Administrator)`；无头 Chrome 登录态截图确认加载后头像为青蓝 `A`、`admin / Administrator`，底部 `2.1.0` 左、`Log out` 右同一行。页面主内容正常加载。
  - tokens/catalog/cluster environments 与部署前备份一致；运行中客户机 254 `d1, dpdk-es9.01, k8s-dev-master, k8s-dev-worker, ub24.2`、250 `openlan-arm64-0cidljqo, ub01` 未变化。
- 部署/回滚：254 `/root/polarstar-deploy/20261219-104216/`、250 `/root/lightstar-upgrade/20261219-104216/`，`ROLLBACK.txt` 均回 T21 `20261219-101240`（`6c2da4e3`）；250 镜像经 254→250 `docker save | gzip` 传入；未注入临时 token，tokens 保持 `cc`/`tt`/既有 `k8s-env-setup`，catalog v2 仅 admin。
