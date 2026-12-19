# Guest owner 操作自己的客户机 — 254/250 部署与验证（2026-12-19）

- 需求：「guest 不能操作 guest vm」（截图：guest 查看自己名下的 t3，除 Console/SSH 外全部禁用）。
- 提交：`b3b5b657`（`Allow guests to operate their own VMs`）；镜像 `lightstar:2.1.0-polarstar-20261219-092133`（image id `08aeb839e1690622bf0e5c3813773276bc5a571a75b6fe5d0631722f9cf11e86`）。
- 权限（仅 manager guest 密码会话；guest-owned token 仍按 scope；节点 listener 仍只读）：
  - 自己名下客户机：`POST /api/v1/cluster/instances/{id}/action`（start/shutdown/reset/destroy）、`DELETE .../{id}`、`PUT .../{id}/owner`（owner 只能为自己，可切 public/private）；列表/详情全部 VM 按钮按状态启用。
  - 自己名下客户机的节点代理：实例导出、诊断/日志/diff/bundle 与 `GET/DELETE /proxy/api/v1/bundle/{id}`（按 bundle 的 `instanceUUID` 归属校验；`/api/v1/bundle` 集合仍拒绝）。
  - 其他 owner 的客户机（包括 public）所有操作/导出/诊断仍 404，UI 仍显示全部按钮但禁用；仍然不能写节点/网络/存储、创建客户机、删除任务历史等。
- 验证：
  - Go 全量 **19 ok / 0 FAIL**（`pkg/http` + `pkg/http/api` 含新增 owner action/delete/owner/export/diagnostics/bundle 与 middleware 测试）。
  - 浏览器 `dashboard-polarstar.mjs` **363 PASS**（guest 列表仅自己行启用、详情自己 VM 启用并实际 POST shutdown、他人 VM 全禁用）。
  - Live 四区套件 **385 PASS / 0 FAIL / 0 KNOWN-FAIL / 1 SKIP**，`residual=[]`；新增：bob 操作自己的 guest、carol 不能操作 bob 的 public guest、bob 设置自己的可见性、不能转给 carol、恢复 private、读取自己的诊断。SKIP 仍为 guest 可见节点时的 service-token 元数据检查。证据见本目录。
- 部署/回滚：254 `/root/polarstar-deploy/20261219-092133/`、250 `/root/lightstar-upgrade/20261219-092133/`，回 T15 `20261219-090347`；两机 healthy。
- 最终 tokens：`cc`/`tt` 及既有 `k8s-env-setup`（admin，部署前已存在，保留）；临时 `zz-auth-verify` 已吊销；catalog v2 仅 admin。
