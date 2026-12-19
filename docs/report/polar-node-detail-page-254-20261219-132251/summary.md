# Node detail 使用 env-style 详情页 — 254/250 部署（2026-12-19）

- 需求：「node detail 参考 env detail 实现」。
- 提交：`25baea4f`（`Give node details the env-style detail page`）；镜像 `lightstar:2.1.0-polarstar-20261219-132251`（image id `9eee9832640e46ec1289fa8d8819b1b673f1f40849c981e832f46f00921d4330`）。
- 实现：Cluster 节点名称（及操作菜单 **详情**）链接到独立 `#/cluster/<name>` 节点详情页；页头带状态徽标、返回 Cluster 和刷新；概览四张指标卡（状态、实例、CPU、内存）+ 多列 `.res-fact` 卡片；节点 ID/URL/owner/可见性/认证/用户名/Insecure/role/tenant/版本/commit/最后在线/标签/能力/存储均卡片化。旧节点详情弹窗仅保留兼容方法，节点列表不再打开弹窗；catalog 仍保留居中 `detail-kv-only` 弹窗。页面不受 340px card-body 高度上限。
- 验证：浏览器 `dashboard-polarstar.mjs` **377 PASS**（admin/guest 节点详情页断言、无弹窗、四指标卡、facts grid、15+ 卡片、刷新、返回 Cluster）；无 API 变更，Go 全量 19 ok 与 live T21 387 PASS / 0 FAIL / 1 SKIP 继续适用；`cluster.js`/`polarstar.js`/`main.css` 容器内 sha256 一致。
- 部署/回滚：254/250 镜像 `20261219-132251`，`ROLLBACK.txt` 回 T28 `130935`；两机 healthy，health `25baea4f`；tokens 保持 `cc`/`k8s-ovn-verify`/`tt`。
