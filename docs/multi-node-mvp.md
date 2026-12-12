# LightStar 多节点管理 MVP（最小可用版本）

> 语言：本文档仅有简体中文版本。
> 状态：**MVP 已实现，并已部署到 100.100.5.254（2026-12-12）**。§0–§10 是最初的范围设计；实际落地范围、与设计的差异、部署与回滚见 [§11 实现与部署状态](#11-实现与部署状态2026-12-12)，超出部分回到[多节点统一管理设计](multi-node-management.md)。
> 基线：LightStar 2.0.1（`VERSION`），2026-12-12。
> 定位：用最小的节点侧改动 + 一个轻量 PolarStar，验证「统一视图」与「节点自治」能在不引入分布式系统的前提下成立。

<!-- TOC -->
## 目录

- [0. 一句话与验证假设](#0-一句话与验证假设)
- [1. 范围](#1-范围)
- [2. 最小架构与数据流](#2-最小架构与数据流)
- [3. 接口契约](#3-接口契约)
- [4. 探测与节点状态](#4-探测与节点状态)
- [5. 权限、安全与兼容](#5-权限安全与兼容)
- [6. 验收标准](#6-验收标准)
- [7. 工作拆解与估算](#7-工作拆解与估算)
- [8. 风险与前置](#8-风险与前置)
- [9. 演示脚本（Demo Day）](#9-演示脚本demo-day)
- [10. 与 P1/P2/P3 的关系](#10-与-p1p2p3-的关系)
- [11. 实现与部署状态（2026-12-12）](#11-实现与部署状态2026-12-12)
<!-- /TOC -->

## 0. 一句话与验证假设

**一句话**：PolarStar 用每节点 service token 读取节点身份与容量事实，在一个入口展示所有节点的健康与实例清单；节点本地照常独立运行，PolarStar 挂掉不影响任何节点。

MVP 要验证三个假设：

| # | 假设 | 验证方式 |
| --- | --- | --- |
| H1 | 统一只读视图对运维/AI 有真实价值 | 一个页面看到 N 个节点的健康、容量与实例，无需逐节点切换 |
| H2 | 中心化管理面可以不进数据面 | 停掉 PolarStar，节点本地 UI/API/CLI/VM 全部正常（A1/A2） |
| H3 | service token 能取代 zone 管理员密码 | 吊销单节点 token 只断该节点；磁盘无明文密码 |

**不做**（MVP 明确排除）：统一创建与放置、跨节点任务/事件、身份断言与授权快照、drain/维护/隔离、HA/mTLS、指标与证据聚合、多租户。

## 1. 范围

| 类别 | MVP 交付 | 明确不做 |
| --- | --- | --- |
| 组件 | **PolarStar 独立进程/容器**（`cmd/polarstar`，不初始化 libvirt/存储/网络/autostart/metrics） | 多副本/HA、只读副本 |
| 节点侧 | 2 个只读联邦端点：`identity`、`facts`；service token 与最小 scope | 统一创建、放置、drain、heartbeat、注册/join |
| PolarStar 侧 | 节点注册表（增删查改）、探测与状态、聚合实例列表、集群健康 | 聚合环境/任务/事件/指标/证据、统一创建 |
| 入口 | Dashboard「集群」页（admin）；`startctl cluster node list`、`startctl cluster instances`；curl | 完整 CLI 子命令、guest 视图、跨节点写代理重构 |
| 安全 | service token + TLS 校验 + URL/环校验 + 代理超时 | 用户断言、mTLS、授权快照 |
| 兼容 | `zone.json` 只读迁移、`/host/{name}` 与 `/api/zone` 保留、2.0.1 节点降级展示 | 删除 legacy 路径 |

**访问边界**：MVP 的 `/api/v1/cluster/*` 与 `/api/v1/nodes*` **仅管理员可用**（与现有 Zones 页面一致）。guest 用户继续走节点本地与 `/host` 现有语义。这样 MVP 不需要引入身份断言与授权快照（P2 再做）。

## 2. 最小架构与数据流

```text
Dashboard / startctl / curl
        │  admin + Bearer
        ▼
┌──────────────────────────────┐
│ PolarStar（独立组件）          │
│  /api/v1/nodes               │  注册表 nodes.json
│  /api/v1/cluster/instances   │  探测 30s · 缓存 10s
│  /api/v1/cluster/health      │  fan-out + partial
└──────────────┬───────────────┘
               │ service token（每节点独立、可吊销）
     ┌─────────┼─────────┐
     ▼         ▼         ▼
  node-a     node-b    node-c
  各自 LightStar + libvirt + 本地 JSON / 存储（唯一事实源）
```

三条最小路径：

1. **登记**：管理员 `POST /api/v1/nodes`（name/url/token/labels）→ 探测 `node/identity` 通过 → `ready`。
2. **探测**：每 30s 拉 `node/identity` + `node/facts`，更新状态、`lastSeen`、容量摘要；失败 3 次进入 `unreachable`。
3. **聚合读**：`GET /api/v1/cluster/instances` 对全部 `ready/degraded` 节点 fan-out 拉实例列表，2s 单节点 deadline，合并为带 `node` 字段的列表；任一节点失败返回 `partial:true` + 逐节点错误。

**写路径不动**：实例启停/删除等仍走现有 `/host/{node}/...` 管理员透传，MVP 不新增写语义。

## 3. 接口契约

### 3.1 节点侧（仅两个端点，`service token`）

| 方法 | 路径 | scope | 内容 |
| --- | --- | --- | --- |
| GET | `/api/v1/node/identity` | `node:identity:r` | `nodeId`、`name`、`version`、`capabilities`、`bootId` |
| GET | `/api/v1/node/facts` | `node:facts:r` | CPU/内存/存储/实例计数/状态/labels（不做 catalog/secrets） |

```jsonc
// GET /api/v1/node/facts（节点侧；PolarStar 加 fetchedAt/ageMs 后转发）
{
  "node": "node-a",
  "nodeId": "nid-4c1f9a",
  "schema": "lightstar.node-facts/1",
  "collectedAt": "2026-12-12T13:40:01+08:00",
  "version": { "version": "2.1.0", "commit": "abc123" },
  "capabilities": ["identity", "facts"],
  "cpu":     { "sockets": 2, "cores": 32, "load1": 3.2, "utilPercent": 21.5 },
  "memory":  { "totalMiB": 131072, "freeMiB": 96200 },
  "storage": [ { "name": "datastore@01", "totalGiB": 2000, "freeGiB": 812 } ],
  "instances": { "total": 12, "running": 9, "shutoff": 2, "other": 1,
                 "allocCpu": 24, "allocMemMiB": 49152 },
  "status": { "state": "ready" },
  "labels": { "zone": "sh-a" }
}
```

### 3.2 PolarStar 侧（admin）

| 方法 | 路径 | 语义 | 约束 |
| --- | --- | --- | --- |
| GET | `/api/v1/nodes` | 注册表 + 最近探测状态 | 不逐个实时探测 |
| POST | `/api/v1/nodes` | 登记 `{name,url,token,labels}` | 同名幂等；token 只写不回显 |
| GET | `/api/v1/nodes/{node}` | 节点详情（凭据脱敏） | — |
| PATCH | `/api/v1/nodes/{node}` | labels / url / token 轮换 | 改 url 触发重探测 |
| DELETE | `/api/v1/nodes/{node}` | 注销（仅移除注册，不删除节点数据） | 需二次确认 |
| POST | `/api/v1/nodes/{node}/probe` | 立即探测 | 结果写回状态 |
| GET | `/api/v1/nodes/{node}/facts` | facts（缓存 10s） | `?fresh=true` 绕过缓存 |
| GET | `/api/v1/cluster/instances` | 聚合实例 | `nodes/label/state/limit/offset/sort/timeoutMs` |
| GET | `/api/v1/cluster/health` | 节点状态汇总 | 逐节点 `state/lastSeen/version/capacity` |

```jsonc
// GET /api/v1/cluster/instances?limit=50（node-b 不可达时的 partial 响应）
{
  "items": [
    { "node": "node-a", "uuid": "5f0c3e2a-...", "name": "env-1", "state": "running",
      "maxCpu": 4, "maxMem": 8388608, "owner": "alice", "labels": {} }
  ],
  "metadata": {
    "total": 1, "size": 1, "offset": 0,
    "partial": true,
    "stale": false,
    "generatedAt": "2026-12-12T13:40:03+08:00",
    "nodes": [
      { "node": "node-a", "result": "ok",      "latencyMs": 12, "items": 1 },
      { "node": "node-b", "result": "timeout", "latencyMs": 2001, "items": 0,
        "error": "node_timeout", "lastSuccessAt": "2026-12-12T13:39:40+08:00" }
    ]
  },
  "errors": [
    { "node": "node-b", "code": "node_timeout", "message": "deadline exceeded", "retryable": true }
  ]
}
```

### 3.3 错误最小集

| code | HTTP | 场景 |
| --- | --- | --- |
| `node_auth` | 502 | 节点 token 失效/被吊销 |
| `node_unavailable` | 503 | 连接拒绝/DNS/TLS 失败 |
| `node_timeout` | 504 | 单节点 deadline 超时 |
| `node_not_ready` | 409 | 对未 ready 节点强制探测以外的操作 |
| `idempotency_conflict` | 409 | 同键不同体（登记） |

错误体沿用 `{"error":{"code","message","node","retryable"}}` 加性扩展。

## 4. 探测与节点状态

- 探测周期 **30s**，单节点 deadline **2s**，并发上限 **8**；`POST /probe` 立即触发。
- 状态：
  - `ready`：最近一次探测成功且 `lastSeen < 90s`；
  - `degraded`：`lastSeen ≥ 90s` 但不足 3 次连续失败；
  - `unreachable`：连续 3 次失败；
  - `legacy`：节点无 `facts` 能力（2.0.1），只展示 liveness/版本，不参与实例聚合，UI 标「需升级」。
- **不自动摘除**：`unreachable` 保留注册与最后事实；恢复后自动回 `ready`。
- 探测结果只存内存（重启后重新探测）；注册表持久化到 `nodes.json`。

## 5. 权限、安全与兼容

- **节点凭据**：管理员在节点上创建 service account（scope `node:identity:r`、`node:facts:r`），把 token 一次性加到 PolarStar；PolarStar 用本地密钥加密存 `nodes.json`，列表/详情永不回显。
- **传输**：默认校验证书（系统根或 `-cluster:ca`）；生产禁止 `http://`；拒绝自指/回环 URL；代理无环、深度=1、有超时。
- **兼容**：`zone.json` 一次性导入 `nodes.json`（`legacy_basic`），原文件只读保留；`/host/{name}` 与 `/api/zone` 行为不变；节点本地 `/api/*`、`/api/v1/*` 不变；2.0.1 节点降级为 `legacy` 而非报错。
- **管理面单点**：MVP 接受单 PolarStar + 冷备（备份 `nodes.json` 与加密密钥），RTO 手工恢复 ≤ 5min。

## 6. 验收标准

| # | 验收项 | 通过标准 |
| --- | --- | --- |
| A | 基本聚合 | 1 PolarStar + 2 个 MVP 节点，`/api/v1/cluster/instances` 返回两节点实例，每项带 `node` |
| B | 节点故障 | 停 node-b：列表 `partial:true`、错误含 `node_timeout/unavailable`；恢复后 90s 内回 `ready` 且不再 partial |
| C | 节点自治 | 停 PolarStar：两节点本地 UI/API/CLI/VM 全功能（对应设计稿 A1/A2） |
| D | 凭据隔离 | 吊销 node-a 的 token：仅 node-a 报 `node_auth`，node-b 不受影响 |
| E | 无明文密码 | `nodes.json` 无明文 token；旧 `zone.json` 密码处于只读保留窗口；TLS 默认校验生效 |
| F | 兼容 | `/host/{name}`、`/api/zone`、节点本地 `/api/v1/*` 行为不变；`go test ./...` 通过 |
| G | 性能 | 8 节点 × 50 实例：冷缓存 p95 <1.5s，命中缓存 p95 <300ms |
| H | 稳定性 | 24h 探测无连接/goroutine 泄漏；节点反复宕机 100 次不误删注册、不重复实例 |

## 7. 工作拆解与估算

| # | 工作项 | 产出 | 人日 |
| --- | --- | --- | --- |
| 1 | 节点 `identity` / `facts` + facts 采集与 10s 缓存 | 两个端点、采集并行化 | 3 |
| 2 | service token 与 `/api/v1/node/*` scope 校验 | 节点侧最小鉴权面 | 2 |
| 3 | PolarStar 骨架：独立进程、子系统门禁、注册表、加密持久化 | 可启动的 `cmd/polarstar` | 3 |
| 4 | 探测循环、状态机、健康汇总 | ready/degraded/unreachable/legacy | 2 |
| 5 | 聚合读：fan-out、deadline、并发上限、partial、缓存 | `/cluster/instances`、`/cluster/health` | 3 |
| 6 | 安全前置：TLS 校验、URL/环校验、代理超时 | 可独立合入的修复 | 2 |
| 7 | Dashboard 集群页（节点卡片 + 实例表 + 横幅） | admin 页面 | 3 |
| 8 | `startctl cluster node list`、`cluster instances` | CLI 两个命令 | 1 |
| 9 | 单元/集成/双节点 e2e + 故障注入脚本 | 可重复验收 | 3 |
| 10 | 文档、runbook 与演示材料 | 交付说明 | 1 |
|  | **合计** |  | **≈23 人日** |

排期建议：2 人并行约 **2.5 周**（含 15% buffer），或 1 人约 4.5 周。第 6 项与第 1 项可先并行启动。

## 8. 风险与前置

| 风险 | 影响 | 缓解 |
| --- | --- | --- |
| facts 采集成本（多次 virsh 调用） | 探测放大节点负载 | 节点侧并行采集 + 10s 缓存；只返回汇总，不返回逐实例明细 |
| fan-out 放大 | 聚合页拖慢或打挂节点 | 单节点 deadline 2s、并发上限 8、单节点连续失败熔断 30s、缓存 2s |
| 2.0.1 节点无 facts | 无法聚合实例 | 标 `legacy` 只展示 liveness/版本；文档明确「升级后可用」 |
| 自签证书 | TLS 校验失败 | `-cluster:ca` 指定集群 CA；MVP 不支持跳过校验 |
| PolarStar 单点 | 聚合页不可用 | 节点自治兜底；冷备 + 手工恢复；HA 留 P3 |
| 仅管理员可见 | guest 无法用统一视图 | MVP 明确限制；P2 身份断言与授权快照后开放 |

**前置**：第 6 项（TLS 校验 + URL/环校验 + 超时）必须先于其他项合入，它是现有 Zone 代码的安全修复，与多节点功能解耦。

## 9. 演示脚本（Demo Day）

1. 两台已升级节点各自本地创建 2 台 VM（验证节点本地能力不受影响）。
2. 在节点上创建 service token，PolarStar 登记两节点；打开 `/ui/#/cluster` 看到节点卡片与 4 台实例。
3. `curl -H "Authorization: Bearer <admin>" .../api/v1/cluster/instances` 展示带 `node` 的 JSON。
4. 停掉 node-b：页面出现「部分不可达」横幅，实例表只剩 node-a；恢复 node-b 后自动回到完整视图。
5. 停掉 PolarStar：分别登录两节点本地 Dashboard，创建/启停 VM 正常。
6. 吊销 node-a token：集群视图仅 node-a 报 `node_auth`，node-b 继续正常；重新下发 token 后恢复。

## 10. 与 P1/P2/P3 的关系

- **MVP = P1 的第一刀**：只读、无放置、无身份委托；把「统一视图 + 自治不退化」先跑通、可演示、可回滚。
- **P1 剩余**：聚合更多资源（网络/存储/镜像/模板/环境）、完整 CLI 与 Dashboard、`zone.json` 密码清理、审计补 WS、能力协商扩展。
- **P2**：统一创建与放置、join/心跳、drain/维护/隔离、Ed25519 断言与授权快照、集群任务与事件。
- **P3**：PolarStar 只读副本 + 外部租约单写、`managerEpoch` fencing、mTLS/密钥轮换、滚动升级。

回滚：删除 PolarStar、保留 `nodes.json` 备份、节点侧撤销 service token，即可回到单节点独立运行；节点本地数据与 API 语义不受影响。

## 11. 实现与部署状态（2026-12-12）

> 本节记录实际落地；§0–§10 保留最初的范围设计，与实现的差异在 §11.2 说明。

### 11.1 已实现

| 层 | 实现 | 位置 |
| --- | --- | --- |
| 节点侧 | `GET /api/v1/node/{identity,facts,instances,networks,datastores}`；`GET /node/instances/{id}`、`POST /node/instances/{id}/action`、`DELETE /node/instances/{id}`、`POST /node/networks/{name}/action`、`DELETE /node/networks/{name}`；scope `node:identity:r`、`node:facts:r`、`node:instances:r/rw`、`node:networks:r/rw`、`node:datastores:r`；facts 3s、实例 2s 进程内缓存 | `pkg/http/api/node.go`、`pkg/http/api/cluster_ops.go` |
| 管理面 | 节点注册/探测/健康；聚合实例、虚拟网络、数据存储；guest 电源动作与删除、network 启停/删除（按 `node` 路由到所属节点） | `pkg/http/api/cluster.go` |
| 注册表 | `nodes.json`（service token 用 AES-GCM 加密，密钥 `cluster.key` 0600）；`node-id` 稳定标识；探测态只存内存 | `pkg/service/cluster.go` |
| 探测与聚合 | 30s 探测、单节点 2s 超时、连续 3 次失败→`unreachable`、恢复→`ready`；本地节点 `localhost` 进程内聚合；`partial`/`stale`/`errors[]` 契约 | `pkg/http/api/cluster.go` |
| 入口 | 节点 Dashboard（10010）不再包含集群页；PolarStar 独立 Dashboard（10011，品牌标识 + 四个页签 Cluster / Guests / Networks / Datastores）；`startctl cluster …`（指向 10011）；curl | `pkg/http/cluster_server.go`、`pkg/http/static/ui/polarstar.html`、`pkg/http/static/js/polarstar.js`、`pkg/http/static/js/container/polarstar-*.js`、`pkg/http/static/images/polarstar*.svg`、`cmd/startctl/cluster.go` |
| 容器 | entrypoint 支持 `LIGHTSTAR_CLUSTER_LISTEN`、`LIGHTSTAR_CLUSTER_CA`、`LIGHTSTAR_CLUSTER_INSECURE`、`LIGHTSTAR_CLUSTER_PROBE` | `docker/entrypoint.sh` |
| 测试 | `pkg/service`、`pkg/http/api`、`cmd/startctl` 新增单元/集成测试；覆盖注册表加密、探测状态机、聚合 partial、远程转发、scope 与 action 白名单；全量通过 | 各 `*_test.go` |

### 11.2 与设计的差异（有意为之）

- **管理面形态为同进程的独立 PolarStar 监听**：MVP 由同一个 LightStar 进程同时启动两个监听——节点 `10010` 与 PolarStar `10011`——但 API 命名空间、页面与入口完全分离：`10010` 不提供 `/api/v1/nodes` 与 `/api/v1/cluster/*`，`10011` 不提供 `/api/v1/node/*`，PolarStar 有独立页头与 `Log out`。它与节点共享进程、配置与用户库；完全独立的 PolarStar 进程/容器与 `-role` 门禁留到 P1 后续，API 契约与状态格式保持一致。
- **集群面仅管理员可用**：guest 维持节点本地/`/host` 现有语义，因此未引入身份断言与授权快照（P2）。
- **管理能力范围**：PolarStar 负责已存在资源的生命周期——guest 启停/重置/强制关机/删除、network 启停/删除、datastore 只读；**创建仍走节点 Dashboard/CLI**（统一创建与放置属于 P2）。
- **未实现**：统一创建与放置、集群任务/事件合并、drain/维护/隔离、HA、多租户、缓存 TTL 配置。

### 11.3 254 部署记录

- 主机：`100.100.5.254`（CentOS 7，LightStar 容器，host 网络）。
- 镜像：`lightstar:2.1.0-mvp-20261212-111812`（commit `b867e164507d-mvp`；`VERSION` 仍为 2.0.1）。
- 监听：节点 Dashboard `https://100.100.5.254:10010`；PolarStar Dashboard `https://100.100.5.254:10011`。
- compose：`/opt/lightstar/docker-compose.yml`，已增加 `LIGHTSTAR_CLUSTER_LISTEN: "0.0.0.0:10011"` 与 `LIGHTSTAR_CLUSTER_INSECURE: "1"`。**仅实验环境**：该机证书已于 2024-09 过期，生产接入真实节点前应换证书并用 CA。
- 管理面状态：`/opt/lightstar/conf/cluster/{cluster.key,node-id,nodes.json}`（目录 0700，文件 0600；`nodes.json` 在首次注册节点时生成）。
- 构建暂存与回滚备份：`/root/lightstar-mvp/<timestamp>/`、`/opt/lightstar/docker-compose.yml.bak-<timestamp>`、`/opt/lightstar/container-before-upgrade-<timestamp>.json`。
- 容器进程参数：`-cluster:listen 0.0.0.0:10011 -cluster:probe 30s -cluster:insecure`。
- 品牌：10011 使用 PolarStar 标识（页头 `PolarStar`、`polarstar.svg`、`polarstar-favicon.svg`）；节点 10010 保持 LightStar 标识。
- 入口隔离验证：`10010/api/v1/nodes` 与 `10010/api/v1/cluster/*` 返回 404；`10011/api/v1/node/identity` 返回 404；`10010/api/v1/node/identity` 200；`10011/api/health` 200；节点 Dashboard 不再出现 Cluster 导航项。

**验收对照 §6**：

| 项 | 结果 |
| --- | --- |
| A 基本聚合 | ✅ `localhost` 10 实例（5 running），`cluster/instances` 每项带 `node` |
| B 节点故障 | ✅ 临时 `node-b` 停止后 `partial:true` + `node_unavailable`；恢复后 probe 回 `ready`；连续 3 次失败→`unreachable` |
| C 节点自治 | ✅ 升级未影响节点本地 API/VM/自动化能力 |
| D 凭据隔离 | ✅ 仅 node scope 的 token 访问 `/api/v1/nodes`、`/cluster/*` 返回 403；admin token 200 |
| E 无明文密码 | ✅ `nodes.json` 无明文 token；`cluster.key`/`node-id` 0600 |
| F 兼容 | ✅ `/host`、`/api/zone`、节点本地 `/api/v1/*` 行为不变；受影响包测试通过 |
| G 性能 | ⏳ 未做 8×50 压测；单节点并发页面请求已由 3s/2s 缓存收敛 |
| H 长稳 | ⏳ 未做 24h 观察 |
| I guest 管理 | ✅ 节点创建临时 VM 后，经 PolarStar 启动→running、强制关机→shutoff、删除→10011/10010 均查不到，磁盘被回收 |
| J network 管理 | ✅ 节点创建临时 NAT 网络后，经 PolarStar 停止→inactive、启动→active、删除→网络与临时网桥均消失 |
| K datastore 管理 | ✅ 只读列表返回容量/可用/使用率（datastore@01：794 GiB / 465 GiB / 41.5%） |

UI 验证（当前 PolarStar 镜像）：headless Chrome 以管理员会话访问 `https://100.100.5.254:10011/ui`，四个页签均正常：
- Cluster：PolarStar 页头（版本、Log out）、节点表（1 节点、`5/10` running、版本 `2.1.0-mvp`）、实例表 10 条；
- Guests：10 行，含 NODE/STATE/VCPU/MEMORY/OWNER 与 Start/Shutdown/Reset/Force off/Delete；
- Networks：2 行（private、vxlan），含 Start/Stop/Delete；
- Datastores：1 行（`datastore@01`，794.10 GiB / 464.51 GiB / 41.5%）。

验证用的临时 `node-b` 容器、`legacy-250` 注册、测试 token 均已删除；临时 guest `mvp-pol-guest`、临时网络 `mvp-pol-net` 及其网桥也已清理，当前注册表只有本机 `localhost`。

### 11.4 接入真实节点

> 集群管理命令（`startctl cluster …`、`/api/v1/nodes`、`/api/v1/cluster/*`）只存在于 **PolarStar 10011**；节点自身的资源命令继续用 10010。

1. 节点升级到同一版本（节点侧新增身份/事实/实例/网络/数据存储的联邦端点与动作端点）。
2. 在节点上创建 service token：

   ```bash
   curl -sk -X POST https://<node>:10010/api/v1/token \
     -H "Authorization: Bearer <admin token>" -H "Content-Type: application/json" \
     -d '{"name":"cluster-svc","scopes":["node:identity:r","node:facts:r","node:instances:r","node:instances:rw","node:networks:r","node:networks:rw","node:datastores:r"],"expires":"720h"}'
   ```

3. 在**管理面 10011** 登记（`localhost` 自动包含，不要手工注册）：

   ```bash
   startctl --url https://100.100.5.254:10011 --user admin --password '<password>' \
     cluster node add --name node-a --url https://10.0.0.11:10010 --token lst_xxx --label zone=sh-a
   ```

4. 证书可信时用 `-cluster:ca <ca.pem>`；`-cluster:insecure` 只用于实验环境。
5. `startctl cluster node list` 显示 `ready` 即接入成功。

### 11.5 回滚

```bash
# 恢复上一份 compose（镜像 tag 指回旧版本），再重建容器
cp /opt/lightstar/docker-compose.yml.bak-<timestamp> /opt/lightstar/docker-compose.yml
docker compose -f /opt/lightstar/docker-compose.yml up -d lightstar
```

旧版本不识别 `cluster/*`，节点本地功能不受影响；删除 `/opt/lightstar/conf/cluster` 不会丢失任何 VM/网络/存储数据。回滚后如需再次启用，重复 §11.3 的升级步骤即可。

### 11.6 已知限制

- 证书过期导致必须 `-cluster:insecure`（仅实验环境）；生产需更新证书或提供 CA。
- 集群面仅管理员可见；guest 无统一视图。
- guest/network 的**创建**仍走节点入口；PolarStar 只做已存在资源的生命周期与删除，datastore 只读；统一创建与放置属 P2。
- PolarStar 与节点共享进程、配置与用户库（同域会话），独立进程/容器与独立账号库为后续步骤。
- 无事件合并/HA；探测态只在内存，管理面重启后需一次探测恢复。
- 无 24h 长稳与 8 节点压测数据。
