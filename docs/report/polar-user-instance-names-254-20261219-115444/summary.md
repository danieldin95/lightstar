# PolarStar 用户页已分配实例显示名称 — 254/250 部署（2026-12-19）

- 需求：用户页（如 `daniel Guest 3 96f7bfd0-…, 79a01417-…`）的已分配实例显示实例名称，而不是 UUID。
- 提交：`13310077`（`Show guest names in users page instance assignments`）；镜像 `lightstar:2.1.0-polarstar-20261219-115444`（image id `fe404b78d4bfb494074e4245d920d75a7e7f303c0d7ad9d058b82d05e61734b7`），包含 T21 guest 审计及此前全部功能。
- 实现：manager Users 页在加载账号前读取聚合客户机列表，将 `user.instances` 中的 guest UUID 映射为名称；**Assigned instances** 预览显示名称（前两个，超出加 `…`），悬停显示 `名称 (UUID)`，无法解析的 UUID 回退原始 id；搜索同时匹配名称和 UUID；节点端 Users 页保持原显示，不请求 manager 专属接口。
- 验证：浏览器 `dashboard-polarstar.mjs` **375 PASS**（新增 manager 用户页 `bob` 行显示 `db-1`、tooltip `db-1 (g-1)`）。无后端/API 变更，T21 Go 全量 19 ok 与 live **387 PASS / 0 FAIL / 1 SKIP** 继续适用；`users.js` 容器内 sha256 一致（`fc56b45049e9`）。
- 部署/回滚：254 `/root/polarstar-deploy/20261219-115444/`、250 `/root/lightstar-upgrade/20261219-115444/`，`ROLLBACK.txt` 回 T21 `20261219-113936`；两机 healthy，health `2.1.0`/`13310077`；未注入临时 token，tokens 保持 `cc`/`tt`，catalog v2 仅 admin。
