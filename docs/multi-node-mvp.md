# LightStar 多节点管理 MVP（最小可用版本）

> 语言：本文档仅有简体中文版本。
> 状态：**MVP 设计稿，尚未实现**。本文把[多节点统一管理设计](multi-node-management.md)收敛为第一个可交付切片；实现以本文范围为准，超出部分回到设计稿。
> 基线：LightStar 2.0.1（`VERSION`），2026-12-12。
> 定位：用最小的节点侧改动 + 一个轻量 CentStar，验证「统一视图」与「节点自治」能在不引入分布式系统的前提下成立。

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
<!-- /TOC -->

## 0. 一句话与验证假设

**一句话**：CentStar 用每节点 service token 读取节点身份与容量事实，在一个入口展示所有节点的健康与实例清单；节点本地照常独立运行，CentStar 挂掉不影响任何节点。

MVP 要验证三个假设：

| # | 假设 | 验证方式 |
| --- | --- | --- |
| H1 | 统一只读视图对运维/AI 有真实价值 | 一个页面看到 N 个节点的健康、容量与实例，无需逐节点切换 |
| H2 | 中心化管理面可以不进数据面 | 停掉 CentStar，节点本地 UI/API/CLI/VM 全部正常（A1/A2） |
| H3 | service token 能取代 zone 管理员密码 | 吊销单节点 token 只断该节点；磁盘无明文密码 |

**不做**（MVP 明确排除）：统一创建与放置、跨节点任务/事件、身份断言与授权快照、drain/维护/隔离、HA/mTLS、指标与证据聚合、多租户。

## 1. 范围

| 类别 | MVP 交付 | 明确不做 |
| --- | --- | --- |
| 组件 | **CentStar 独立进程/容器**（`cmd/centstar`，不初始化 libvirt/存储/网络/autostart/metrics） | 多副本/HA、只读副本 |
| 节点侧 | 2 个只读联邦端点：`identity`、`facts`；service token 与最小 scope | 统一创建、放置、drain、heartbeat、注册/join |
| CentStar 侧 | 节点注册表（增删查改）、探测与状态、聚合实例列表、集群健康 | 聚合环境/任务/事件/指标/证据、统一创建 |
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
│ CentStar（独立组件）          │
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
// GET /api/v1/node/facts（节点侧；CentStar 加 fetchedAt/ageMs 后转发）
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

### 3.2 CentStar 侧（admin）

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

- **节点凭据**：管理员在节点上创建 service account（scope `node:identity:r`、`node:facts:r`），把 token 一次性加到 CentStar；CentStar 用本地密钥加密存 `nodes.json`，列表/详情永不回显。
- **传输**：默认校验证书（系统根或 `-cluster:ca`）；生产禁止 `http://`；拒绝自指/回环 URL；代理无环、深度=1、有超时。
- **兼容**：`zone.json` 一次性导入 `nodes.json`（`legacy_basic`），原文件只读保留；`/host/{name}` 与 `/api/zone` 行为不变；节点本地 `/api/*`、`/api/v1/*` 不变；2.0.1 节点降级为 `legacy` 而非报错。
- **管理面单点**：MVP 接受单 CentStar + 冷备（备份 `nodes.json` 与加密密钥），RTO 手工恢复 ≤ 5min。

## 6. 验收标准

| # | 验收项 | 通过标准 |
| --- | --- | --- |
| A | 基本聚合 | 1 CentStar + 2 个 MVP 节点，`/api/v1/cluster/instances` 返回两节点实例，每项带 `node` |
| B | 节点故障 | 停 node-b：列表 `partial:true`、错误含 `node_timeout/unavailable`；恢复后 90s 内回 `ready` 且不再 partial |
| C | 节点自治 | 停 CentStar：两节点本地 UI/API/CLI/VM 全功能（对应设计稿 A1/A2） |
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
| 3 | CentStar 骨架：独立进程、子系统门禁、注册表、加密持久化 | 可启动的 `cmd/centstar` | 3 |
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
| CentStar 单点 | 聚合页不可用 | 节点自治兜底；冷备 + 手工恢复；HA 留 P3 |
| 仅管理员可见 | guest 无法用统一视图 | MVP 明确限制；P2 身份断言与授权快照后开放 |

**前置**：第 6 项（TLS 校验 + URL/环校验 + 超时）必须先于其他项合入，它是现有 Zone 代码的安全修复，与多节点功能解耦。

## 9. 演示脚本（Demo Day）

1. 两台已升级节点各自本地创建 2 台 VM（验证节点本地能力不受影响）。
2. 在节点上创建 service token，CentStar 登记两节点；打开 `/ui/#/cluster` 看到节点卡片与 4 台实例。
3. `curl -H "Authorization: Bearer <admin>" .../api/v1/cluster/instances` 展示带 `node` 的 JSON。
4. 停掉 node-b：页面出现「部分不可达」横幅，实例表只剩 node-a；恢复 node-b 后自动回到完整视图。
5. 停掉 CentStar：分别登录两节点本地 Dashboard，创建/启停 VM 正常。
6. 吊销 node-a token：集群视图仅 node-a 报 `node_auth`，node-b 继续正常；重新下发 token 后恢复。

## 10. 与 P1/P2/P3 的关系

- **MVP = P1 的第一刀**：只读、无放置、无身份委托；把「统一视图 + 自治不退化」先跑通、可演示、可回滚。
- **P1 剩余**：聚合更多资源（网络/存储/镜像/模板/环境）、完整 CLI 与 Dashboard、`zone.json` 密码清理、审计补 WS、能力协商扩展。
- **P2**：统一创建与放置、join/心跳、drain/维护/隔离、Ed25519 断言与授权快照、集群任务与事件。
- **P3**：CentStar 只读副本 + 外部租约单写、`managerEpoch` fencing、mTLS/密钥轮换、滚动升级。

回滚：删除 CentStar、保留 `nodes.json` 备份、节点侧撤销 service token，即可回到单节点独立运行；节点本地数据与 API 语义不受影响。
