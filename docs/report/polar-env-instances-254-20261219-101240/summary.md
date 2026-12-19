# 环境实例显示与成员行布局修复 — 254/250 部署（2026-12-19）

- 需求：「这两处显示修复下」（两张截图）：
  - 环境详情弹窗的 **Instance** 只显示第一个成员 `k8s-dev-master`，下方 Members 表却列出 `k8s-dev-master`、`k8s-dev-worker` 两个实例（各带 bootstrap 日志按钮）；红框标在 Instance 值右侧空白与 Members 表的 INSTANCE 两格。
  - 创建环境向导 Members 行的名称输入框被压到只剩 `w` / `nc`，下拉框和删除按钮换行。
- 提交：`6c2da4e3`（`Show all environment member instances and fix member rows`）；镜像 `lightstar:2.1.0-polarstar-20261219-101240`（254 image id `sha256:648b8ed7ed37a9ad44e88d8dcae4e46cfd654ab6f53aeded8b51fa6770eecb75`；250 载入后本地 id `40f853e48cde`）。
- 实现：
  - `normalizeEnvironment` 新增 `instances[]`：每个有 `instance`/`instanceName` 的成员一项 `{member, text, href, title, log}`；节点本地/无成员环境回退到记录级实例；全部为空时保留一个 `—` 占位。搜索字段同时纳入每个成员的实例名与 UUID。
  - 环境列表的 Instance 列、环境详情弹窗的 Instance 事实、`#/environments/<name>` 详情页的 Instance 指标均渲染全部成员实例（逗号分隔、每个都是指向客户机的链接）；受管环境在弹窗 Instance 事实与详情页指标中，与 Members 表一样为每个实例提供 `data-member-log` / `bi-file-text` bootstrap 日志按钮（沿用现有 `bindMemberLogs`，刷新后重新绑定）。
  - Members 行改为整行 `col-12` + `.env-member-row` 可换行 flex：名称输入 `flex: 2 1 11rem`（最小 9rem）、节点/模板 `7rem`、克隆方式 `6.5rem`、删除按钮自动；移除半宽 `input-group` 与 `select-twice-md`。1440px 下名称约 196px、下拉约 122px 同排；窄屏换行不重叠、不溢出。字段名与测试选择器保持不变。
- 验证：
  - 提交树干净浏览器 `dashboard-polarstar.mjs` **368 PASS / 0 FAIL**（新增/更新：列表列出全部成员实例；详情弹窗 Instance 事实含 `db-1`+`db-2` 链接及 `env-1`/`env-1-b` 日志按钮；刷新后保留；成员行几何断言（名称 ≥110px、三个下拉 ≥85px、控件同一行且在容器内、无横向溢出）；创建/克隆提交含两个成员；深链详情页指标含两个实例；日志按钮点击与转义断言沿用）。
  - 254 与 250 均 healthy，`/api/health`（254 10010/10011、250 10010）返回 `2.1.0`/`6c2da4e3`。
  - 工作区、254 两容器与 250 容器内 `polarstar-environments.js` sha256 `f0e919a102de47d0b392c225c10000c4ec0787557c3df6094e83e265ab39781e`、`modal.css` sha256 `ac9a01e965945942d5e5f19f2261005afe2e88ada1181d248730dd45b3aa5987`（HTTP 静态一致）；含新标记 `fact.instances`、`env-member-name`、`env-member-row .form-control`。
  - `/ui/login` 200；tokens/catalog/auth/cluster environments 与部署前备份一致；运行中客户机保持 254 `d1, dpdk-es9.01, k8s-dev-master, k8s-dev-worker, ub24.2`、250 `openlan-arm64-0cidljqo, ub01`；`/ui` 无残留待处理任务。
- 部署/回滚：254 `/root/polarstar-deploy/20261219-101240/`、250 `/root/lightstar-upgrade/20261219-101240/`，`ROLLBACK.txt` 均回 T20 `20261219-100812`（`cd2aa8e5`，已含 T18/T19/T20）；镜像 101240 基于 `6c2da4e3`（父提交即 T20），未注入临时 token；tokens 保持 `cc`/`tt`/既有 `k8s-env-setup`，catalog v2 仅 admin。
