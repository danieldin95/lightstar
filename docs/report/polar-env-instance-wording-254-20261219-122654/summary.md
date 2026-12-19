# 环境 UI 与 CLI 统一 member → instance — 254/250 部署（2026-12-19）

- 需求：「改成 instance，在 env 中 member 统一改成 instance」。
- 提交：`db235d71`（`Unify environment member wording as instance`）；镜像 `lightstar:2.1.0-polarstar-20261219-122654`（image id `44c06ab13d507fbc2dfe2e152e10c65c5da16788404600f6739d9576a3381032`）。
- 实现：
  - 环境创建/克隆向导：**Instances**、**Add instance**、**Instance name**、**Remove instance**、提示文案改为 instance。
  - 环境详情：表格标题 **Instances**，首列 **Name**，客户机链接列保留 **Instance**（避免重复标签）；空态为 No instances recorded。
  - 错误文案改为 instance；错误码 `invalid_member`、API `members[]`字段、`?member=` 查询参数、`--member` 兼容别名保留。
  - `starctl`：新增 `--instance`，`--member` 保留为 deprecated alias；环境成员表头改为 `INSTANCE ... GUEST`。
- 验证：浏览器 `dashboard-polarstar.mjs` **376 PASS**（新增 Instances/Add instance/Instance name/Remove instance、表头 Name…Instance… 断言）；Go 全量 **19 ok / 0 FAIL**；live T21 **387 PASS / 0 FAIL / 1 SKIP** 继续适用（仅文案/CLI 变更）；三份静态文件容器内 sha256 一致。
- 部署/回滚：254 `/root/polarstar-deploy/20261219-122654/`、250 `/root/lightstar-upgrade/20261219-122654/`，`ROLLBACK.txt` 回 T24 `20261219-120937`；两机 healthy，health `2.1.0`/`db235d71`；tokens 保持 `cc`/`tt`。
