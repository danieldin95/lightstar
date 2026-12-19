# 环境详情只受最小高度限制 — 254/250 部署（2026-12-19）

- 需求：「env details 只限制最小高度」。
- 提交：`dc444af7`（`Let environment detail page grow with content`）；最终镜像 `lightstar:2.1.0-polarstar-20261219-125846`（image id `2ca93295088b5026692350a3f610b44c4ce8125648428e4a5ae9fb380e46b38d`）。
- 实现：`#environment-detail .card-body` 加入 guest/network/datastore 详情页的 `max-height: none; overflow: visible` 规则，不再受全局 `.card-body` 340px 上限裁切；内容按自身高度增长（只保留内容最小高度），无内部滚动。节点本地详情弹窗不受影响。
- 验证：浏览器 `dashboard-polarstar.mjs` **377 PASS**（新增 computed style 断言：`#environment-detail .card-body` 的 `max-height: none`、`overflow: visible`）；无 API 变更，T25 Go 全量 19 ok 与 T21 live 387 PASS / 0 FAIL / 1 SKIP 继续适用；`main.css` 容器内 sha256 一致（`295d9973de5a`）。
- 部署/回滚：254/250 最终镜像 `20261219-125846`（manager+node 一致），`ROLLBACK.txt` 回 T26 `20261219-124525`（再回 T25 `122654`）；两机 healthy，health `dc444af7`；tokens 保持 `cc`/`tt`。
