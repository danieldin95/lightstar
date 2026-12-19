# guest VM / network / datastore 等的 node 信息进入 title — 254/250 部署（2026-12-19）

- 需求：「guest vm / network / datatore 等的 node 信息在 title 中展示」。
- 提交：`e8298d63`（`Include node in detail page titles`）；最终镜像 `lightstar:2.1.0-polarstar-20261219-092829`（image id `e5c24f2f1de443725e19cc878245b2b026a5cae91dbd62cbdcc15968a6d62747`），包含 T16 全部 guest-owner VM 操作。
- 实现：guest、network、datastore、environment 详情页的浏览器标签页标题改为 `<名称> · <节点> - PolarStar`（guest/network/datastore 用 `this.node`，environment 用 `view.node`）；页面头部原有标题/副标题展示不变。
- 验证：浏览器 `dashboard-polarstar.mjs` **363 PASS**（新增 `document.title` 校验：`db-1 · node-a`、`net-a · node-a`、`store-a · node-a`、`env-1 · node-a`）；live 四区套件（最终镜像）**385 PASS / 0 FAIL / 0 KNOWN-FAIL / 1 SKIP**，`residual=[]`（见 `../polar-guest-vm-254-20261219-092133/suite-run.log`）；五份改动静态文件容器内 sha256 与工作区一致。
- 部署/回滚：254 `/root/polarstar-deploy/20261219-092829/`、250 `/root/lightstar-upgrade/20261219-092829/`，`ROLLBACK.txt` 回 T16 `20261219-092133`（再回 T15 `090347`）；两机 healthy，health `2.1.0`/`e8298d63`；临时 admin token 已吊销；最终 tokens `cc`/`tt`/既有 `k8s-env-setup`，catalog v2 仅 admin。
