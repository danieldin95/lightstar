# PolarStar 权限测试脚本（guest / admin / permission group / resource owner）— 2026-12-18

- 新增脚本：`tests/polarstar-permission.py`（Python 3 stdlib，live E2E）。
  说明已补充到 `tests/README.md` 与 `tests/README.zh-CN.md`。
- 被测环境：manager `https://100.100.5.254:10011`（`2.1.0` / **`6979dc46`**，23:16 由另一并行会话升级），
  目标节点 `node-250`（`0e380c2c-cookie-scope`）；本脚本未改动/重启容器，未触碰 node-254 资源。
- 运行时间：2026-12-18 23:23–23:25 +08:00（15:23–15:25Z）；254 升级完成后复跑，结果对应 `6979dc46`。
- 运行命令：

```bash
POLARSTAR_URL=https://100.100.5.254:10011 \
POLARSTAR_COOKIE=<admin session cookie> \
POLARSTAR_NODE=node-250 \
POLARSTAR_RESULTS=docs/report/polar-permission-suite-250-20261218-2320/suite-results.json \
  python3 tests/polarstar-permission.py
```

## 脚本覆盖

| 区域 | 用例数（约） | 覆盖 |
| --- | --- | --- |
| `admin` | 14 | 匿名边界、admin 会话、admin scope token、用户/token/审计、节点与代理、service token 元数据 |
| `guest` | 30+ | 口令 guest 可读视图、全部写/管理接口 403、代理 403、admin-private 资源不可见、节点可见性与 token 元数据 |
| `groups` | 100+ | `owner-admin` / `env-automation` / `cluster-read` / `cluster-write` 展开、默认 scope、node-only 组/scope 422、各组的接口与代理边界、admin-owned 与 guest-owned token、catalog auth status/export/download 读写边界 |
| `owner` | 60+ | 密钥/模板/一次性客户机的 owner/public 可见性、owner 自分配与转移限制、公开只读、owner 删除、网络/数据存储/镜像只读检查、代理 `?name=` 集合泄露 |

脚本会自建唯一前缀（`pp-<6hex>`）的临时用户、15 个 token、1 个部署密钥、1 个模板和 1 台最小客户机，
结束时撤销 token、删除用户与资源并复核无残留（`residual=[]`）。可用 `POLARSTAR_AREAS` 只跑部分区域，
`POLARSTAR_SKIP_INSTANCE=1` 跳过客户机，`POLARSTAR_KEEP=1` 保留现场。

## 结果

**273 项：265 PASS / 0 FAIL / 8 KNOWN-FAIL / 0 SKIP**（exit 0；`POLARSTAR_STRICT=1` 时已知缺口计为失败）。

8 个 KNOWN-FAIL 都是上一轮已记录、尚未修复的问题，本轮用脚本固化验证：

| 区域 | 已知缺口 | 实测 |
| --- | --- | --- |
| groups | admin-owned cluster-read token 可管理 legacy `/api/user` | GET `/api/user` 200（预期 403） |
| groups | admin-owned cluster-read token 可通过 `/api/user/{name}/token` 签发 admin-scope token | POST 201（预期 403） |
| groups | guest-owned `catalog:rw` token 可导出管理面 catalog 凭据 | GET `/api/v1/catalog/auth/export` 200（预期 403；结果文件不保存响应体） |
| guest | 被隐藏节点的 service-token 元数据仍可被 guest 读取 | GET `/api/v1/nodes/node-250/token` 200（预期 403/404） |
| owner | 代理 `?name=<自己可见的名字>` 泄露 secret 全量集合 | bob-owned name 触发 200，返回 admin 私有 `daniel/go`（预期不含） |
| owner | 同上，template 集合泄露 | 返回 `2n/es9/u4c8g` |
| owner | 同上，instance 集合泄露 | 返回既有 admin 客户机 |
| owner | 非 owner 可删除 public 客户机 | carol 的 owner-admin token typed DELETE 200（预期 403/404；代理路径正确拒绝） |

其余 265 项全部通过，包括：

- **admin**：admin 会话及 admin-scope token 的用户/token/审计/节点/代理权限；节点 service token 元数据可读且不含明文。
- **guest**：口令 guest 只读；写/用户/token/审计/catalog auth/代理均 403；对 templates/images/secrets/networks/datastores/instances
  均只看到自己或 public 的行，admin 私有行全部隐藏（含 node-250 legacy admin-private 资源）；隐藏节点的详情/facts 为 404。
- **permission groups**：`owner-admin` 展开为 `catalog:rw,image:rw,guest:rw,network:rw`；`env-automation` 展开为 `catalog:r,env:rw`；
  `cluster-read` → `cluster:r`；`cluster-write` → `cluster:r+cluster:rw`；空 scopes 默认 `cluster:r`；`image:rw`/`admin` 接受；
  node-only 组（`instance-read/instance-write/catalog-read/catalog-write/node-service`）与 node-only scope 均 422；
  owner-admin 无 env/用户/token 权限、不能写节点/环境；env-automation 只读目录+本账号环境；cluster-read 只读、写 403；
  cluster-write 可写但代理 legacy/集合仍 403；catalog:r/catalog:rw/image:rw/guest:rw/network:rw/env:rw 的接口边界逐项通过；
  `/api/v1/token/self`、per-user token endpoint 与默认值通过；`catalog:r` 可读 catalog auth 状态，但 export 与 Codex 下载均 403。
- **resource owner**：owner-admin 通过代理创建的 secret/template 记录 owner=bob、private；bob 可见、carol/guest 不可见、admin 可见；
  bob 可自分配、不能转给 carol；admin 可转移并设 public；public 后 carol/guest 可读、非 owner 写被拒（secret/template 代理 404）；
  carol 作为新 owner 可改回 private；admin 可转回 bob。一次性客户机同样验证 owner/public/列表/详情/转移/可见性；
  admin 可改 owner/public，bob 失权后详情 404、carol 可见；公开后非 owner 读 200（写见上面的已知缺口）。
  网络/数据存储：owner-admin 不能接管 admin 的 public 网络（404）、不能改 datastore owner（403）；owner-admin 的镜像列表不含 admin 私有镜像。

## 清理与残留

- 本次运行 `residual=[]`：manager 用户恢复 `admin`/`daniel`，token 恢复 `tt`/`cc`；node-250 无 `pp-*` 客户机/模板/密钥/网络/环境。
- 已知环境残留：node-250 旧构建的 federation DELETE 不删除 automation metadata，`/opt/lightstar/conf/instances.json` 现有 4 条本脚本/调试临时客户机的 metadata-only 记录（`pp-a271fc-guest`、`pp-360e87-guest`、`pp-68bfc6-guest`、`pp-6aaf02-guest`）和 1 条手动调试记录 `pp250-lead-list-guest`；均无 UUID、对实例列表不可见，且当前 HEAD 的 `Node.InstanceDelete` 同样不调用 `Meta.Del`；无 API 可清，需节点重启/升级或后续代码修复。
  manager `session.json` 仍保留失效的临时用户会话记录（旧 cookie 访问返回 401）；均不影响 API 权限结果。
- 运行结果中未保存任何 token 明文、密码或 catalog 凭据；`suite-results.json` 只含状态/断言摘要。
- 防抖：聚合列表检查统一带 `fresh=true`，避免共享 manager 2s 读缓存导致“写入后立刻列表”偶发旧值（首次调试时出现一次，已修正）。

## 产物

- `tests/polarstar-permission.py`（新增；可复跑，支持 `--` 环境变量配置与区域选择）
- `tests/README.md` / `tests/README.zh-CN.md`（使用说明）
- `run.log`：273 项逐条结果（PASS / KNOWN-FAIL / 汇总）
- `suite-results.json`：机器可读结果（每项 area/desc/ok/status/known_gap，清理记录）
- `summary.md`（本文件）
- 上一轮完整实测与本轮已知缺口的证据：`../polar-permission-250-20261218-2230/`
