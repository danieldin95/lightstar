# VXLAN mesh 接口 IP 显示 + 节点利用率两位小数 — 254/250 部署（2026-12-19）

- 需求：
  1. 客户机网卡行 `net8 virtio vnet8 52:54:00:cf:c8:16 — vr-10001 bridge` 中 vxlan mesh 网络地址没有显示（IP 列为 `—`）；
  2. 「利用率精确到小数点 2 位」（节点详情 CPU/MEMORY 显示长小数）。
- 提交：`e036e645`（`Show env VXLAN interface IP and round node utilization`）；镜像 `lightstar:2.1.0-polarstar-20261219-134207`（image id `113d28a44eadf167185f1b92e6b66bd57e774463c3408eb96d8a6456f0c4c2f1`）。
- 实现：
  - **VXLAN 接口 IP**：新增 manager 侧 `enrichEnvironmentInstanceIP(node, instance)`：当 libvirt 只上报桥（如 `vr-10001`）且 `ipaddr` 为空时，根据环境记录的 `members[].ip`（如 `10.77.0.2`）和 `networks[].Bridge()`/共享 VXLAN bridge 补全接口 IP；覆盖 `/api/v1/cluster/instances/{id}`（UUID 解析、`?node=`、environment 令牌路径）和 by-name 路径。客户机详情 **Network interface** 表因此显示 vxlan mesh 地址与拷贝按钮。
  - **利用率精度**：节点详情 CPU 利用率与内存利用率改用 `formatPercent` 固定 2 位小数（如 `28.70%`、`62.50%`）；旧节点弹窗同步。
- 验证：
  - 浏览器 `dashboard-polarstar.mjs` **377 PASS**（新增 `vr-10001`/`10.77.0.2` 网卡行、IP 拷贝按钮、`28.70%`/`62.50%` 断言）。
  - Go 全量 **19 ok / 0 FAIL**（新增 `TestEnrichEnvironmentInstanceIPFillsVXLANInterface`，含 node 不匹配不串用分配的断言）。
  - Live 直查（254 manager，k8s-dev master `10.77.0.2`，instance `ba18b0b1-1810-44f7-b924-408ca68ab969`，node-254）：`/api/v1/cluster/instances/{uuid}?node=node-254` 返回 `vr-10001` 接口 `ipaddr: "10.77.0.2"`；验证用临时 admin token 已吊销（tokens 恢复 `cc`/`k8s-ovn-verify`/`tt`），临时 token 访问返回 401。live T21 全量套件本次未重跑（仅此 additive interface IP 补全；Go 全量通过）。
- 部署/回滚：254/250 镜像 `20261219-134207`，`ROLLBACK.txt` 回 T30 `133035`；两机 healthy，health `e036e645`；tokens 保持 `cc`/`k8s-ovn-verify`/`tt`。
