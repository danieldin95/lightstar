# 环境实例网络显示、环境网络增删与详情页 — 254/250 部署（2026-12-19）

- 需求：
  1. 环境中成员的 `networks: ["k8s-net"]` 需要显示出来，跟 instances 一样；
  2. env network 在 create env / clone env 时可 add/delete；
  3. env 跟 guest/datastore 一样使用 detail page 更合理。
- 提交：`42311ef8`（`Show environment networks and use the env detail page`）；镜像 `lightstar:2.1.0-polarstar-20261219-124525`（image id `98ff89959ad6e4a6de196f0fb11a059f654272d584fa6cfe834272308ebc9ca5`）。
- 实现：
  - **成员网络**：环境 Instances 表新增 **Networks** 列（Name | Node | Template | Clone mode | State | Networks | Instance | Error），显示每个成员的 `networks`（如 k8s-net）；搜索也匹配网络。
  - **环境网络**：创建/克隆向导新增 **Environment networks** 区块与 Add/Remove network；可填名称、IPv4 前缀、MTU、可选 VNI（留空自动分配）；每个环境一个私有 VXLAN 网络，Add 在已有行时禁用，删除行即不创建；克隆预填源网络 name/prefix/MTU，VNI 自动，提交前可删除/重加。请求体按需带 `networks`。
  - **详情页**：受管环境名称改为链接 `#/environments/<name>`（与 guest/datastore 一致），原详情弹窗只保留给节点本地环境（管理面无记录）；受管详情页的克隆/删除/刷新走页面自身按钮。
- 验证：浏览器 `dashboard-polarstar.mjs` **377 PASS**（新增 Networks 列/表头、环境网络 Add/Remove/默认值/克隆预填与删除重加、受管详情页导航、删除/克隆页面流程、guest 自有环境删除等断言）；无后端/API 变更，T25 Go 全量 **19 ok / 0 FAIL** 与 T21 live **387 PASS / 0 FAIL / 1 SKIP** 继续适用；`polarstar-environments.js`/`modal.css`/i18n 容器内 sha256 一致。
- 部署/回滚：254 `/root/polarstar-deploy/20261219-124525/`、250 `/root/lightstar-upgrade/20261219-124525/`，`ROLLBACK.txt` 回 T25 `20261219-122654`；两机 healthy，health `42311ef8`；tokens 保持 `cc`/`tt`。
