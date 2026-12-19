# PolarStar 左侧导航显示用户信息 — 254/250 部署（2026-12-19）

- 需求：「左侧导航没有显示用户信息」。
- 提交：`e4eafd20`（`Show signed-in user in PolarStar sidebar`）；镜像 `lightstar:2.1.0-polarstar-20261219-094340`（image id `c656006fbed3beea11e32b9b2192302a8aae14c0b0d5eb0fca1c92d2038862a6`），包含 T16 guest-owner VM 操作与 T17 详情页 title。
- 实现：左侧导航底部、版本/退出登录上方新增身份块：首字母头像（admin 蓝色、guest 琥珀色）、用户名、翻译后的 **Administrator / Guest** 角色（`signed in as` 完整信息在悬停/aria-label 中）；折叠导航仅保留头像（悬停仍可看身份）。`polarstar.js` 在启动时从 `<hyper>` 填充，HTML 用服务端 username/type 作为首屏回退。
- 验证：浏览器 `dashboard-polarstar.mjs` **365 PASS**（新增 admin/guest 两侧栏身份块断言：头像/用户名/角色/tooltip）；`polarstar.html`/`polarstar.js` 容器内 sha256 与工作区一致（`7ec71a21aaff`/`0f6805cfb70e`）；无后端/API 变更，T17 live **385 PASS / 0 FAIL / 1 SKIP** 继续适用。
- 部署/回滚：254 `/root/polarstar-deploy/20261219-094340/`、250 `/root/lightstar-upgrade/20261219-094340/`，`ROLLBACK.txt` 回 T17 `20261219-092829`；两机 healthy，health `2.1.0`/`e4eafd20`；未注入临时 admin token，tokens 保持 `cc`/`tt`/既有 `k8s-env-setup`，catalog v2 仅 admin。
