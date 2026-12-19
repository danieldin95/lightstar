# LightStar 多节点管理 MVP（最小可用版本）

> 语言：本文档仅有简体中文版本。
> 状态：**MVP 已实现，并已部署到 100.100.5.254（2026-12-12）**；2026-12-13 增补通用写代理、聚合读缓存与审计等 P1 能力。§0–§10 是最初的范围设计；实际落地范围、与设计的差异、部署与回滚见 [§11 实现与部署状态](#11-实现与部署状态2026-12-12-部署2026-12-13-代码增补)，超出部分回到[多节点统一管理设计](multi-node-management.md)。
> 基线：LightStar 2.1.0（`VERSION`），2026-12-14。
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
- [11. 实现与部署状态（2026-12-12 部署；2026-12-13 代码增补）](#11-实现与部署状态2026-12-12-部署2026-12-13-代码增补)
<!-- /TOC -->

## 0. 一句话与验证假设

**一句话**：PolarStar 用每节点 service token 读取节点身份与容量事实，在一个入口展示所有节点的健康与实例清单；节点本地照常独立运行，PolarStar 挂掉不影响任何节点。

MVP 要验证三个假设：

| # | 假设 | 验证方式 |
| --- | --- | --- |
| H1 | 统一只读视图对运维/AI 有真实价值 | 一个页面看到 N 个节点的健康、容量与实例，无需逐节点切换 |
| H2 | 中心化管理面可以不进数据面 | 停掉 PolarStar，节点本地 UI/API/CLI/VM 全部正常（A1/A2） |
| H3 | service token 能取代共享管理员密码 | 吊销单节点 token 只断该节点；磁盘无明文密码 |

**不做**（MVP 明确排除）：统一创建与放置、跨节点任务/事件、身份断言与授权快照、drain/维护/隔离、HA/mTLS、指标与证据聚合、多租户。

## 1. 范围

| 类别 | MVP 交付 | 明确不做 |
| --- | --- | --- |
| 组件 | **PolarStar 独立进程/容器**（`cmd/polarstar`，不初始化 libvirt/存储/网络/autostart/metrics） | 多副本/HA、只读副本 |
| 节点侧 | 2 个只读联邦端点：`identity`、`facts`；service token 与最小 scope | 统一创建、放置、drain、heartbeat、注册/join |
| PolarStar 侧 | 节点注册表（增删查改）、探测与状态、聚合实例列表、集群健康 | 聚合环境/任务/事件/指标/证据、统一创建 |
| 入口 | Dashboard「集群」页（admin 读写，guest 只读）；`starctl cluster node list`、`starctl cluster instances`；curl | 完整 CLI 子命令、按归属过滤的 guest 视图、跨节点写代理重构 |
| 安全 | service token + TLS 校验 + URL/环校验 + 代理超时 | 用户断言、mTLS、授权快照 |
| 兼容 | 不读取旧版远程节点配置、2.0.1 节点降级展示、节点本地 `/api/*`、`/api/v1/*` 不变 | 恢复旧跨节点代理路径 |

**访问边界**：MVP 的 `/api/v1/cluster/*` 与 `/api/v1/nodes*` 写操作**仅管理员或 `cluster:rw` token 可用**。2026-12-13 起 manager 的 guest 帐号可以登入 PolarStar 并以 GET/HEAD **只读**浏览统一视图（不暴露写入口、用户/token 管理、通用代理与控制台）；guest 只读范围目前是全集群，按归属过滤仍要等 P2 的身份断言与授权快照。节点本地 guest 继续走节点自己的权限文件与归属规则。

## 2. 最小架构与数据流

```text
Dashboard / starctl / curl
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

**写路径不在 MVP 范围**：MVP 只做只读；实例启停/删除等写操作仍由管理员使用节点本地 API。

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
  "cpu":     { "arch": "x86_64", "sockets": 2, "cores": 32, "load1": 3.2, "utilPercent": 21.5 },
  "memory":  { "totalMiB": 131072, "freeMiB": 96200 },
  "storage": [ { "name": "datastore@01", "totalGiB": 2000, "freeGiB": 812 } ],
  "instances": { "total": 12, "running": 9, "shutoff": 2, "other": 1,
                 "allocCpu": 24, "allocMemMiB": 49152 },
  "status": { "state": "ready" },
  "labels": { "site": "sh-a" }
}
```

### 3.2 PolarStar 侧（admin）

| 方法 | 路径 | 语义 | 约束 |
| --- | --- | --- | --- |
| GET | `/api/v1/nodes` | 注册表 + 最近探测状态 | 不逐个实时探测 |
| POST | `/api/v1/nodes` | 登记 `{name,url,token,labels}` | 同名、同 URL 直接拒绝；探测后按节点 `nodeId` 拒绝同一节点换地址重复登记（409 `node_duplicate`）；token 只写不回显 |
| GET | `/api/v1/nodes/{node}` | 节点详情（凭据脱敏） | — |
| PATCH | `/api/v1/nodes/{node}` | labels / url / token 轮换 | 改 url 触发重探测 |
| POST | `/api/v1/nodes/{node}/disable` | 停用节点：停止探测、聚合读跳过，保留注册与最后事实 | 幂等 |
| POST | `/api/v1/nodes/{node}/enable` | 启用节点并立即探测 | 恢复 ready 后重新参与聚合 |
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
  - `legacy`：节点无 `facts` 能力（2.0.1），只展示 liveness/版本，不参与实例聚合，UI 标「需升级」；
  - `disabled`：管理员停用，探测循环和聚合读都跳过，注册、token、labels 与最后事实保留；单节点操作返回 409 `node_disabled`。
- **不自动摘除**：`unreachable` 保留注册与最后事实；恢复后自动回 `ready`。
- 探测结果只存内存（重启后重新探测）；注册表持久化到 `nodes.json`。

## 5. 权限、安全与兼容

- **节点凭据**：管理员在节点上创建 service account（`node-service` 权限组，展开为 `node:identity:r`、`node:facts:r`、`node:instances:r/rw`、`node:networks:r/rw`、`node:datastores:r/rw`、`node:catalog:r`），把 token 一次性加到 PolarStar；PolarStar 用本地密钥加密存 `nodes.json`，列表/详情永不回显。
- **传输**：默认校验证书（系统根或 `-cluster:ca`）；生产禁止 `http://`；拒绝自指/回环 URL；代理无环、深度=1、有超时。
- **兼容**：不读取旧版远程节点配置（`zone.json` 已退役，可删除）；2.0.1 节点由管理员手工登记后以 `legacy` 只读降级、不参与实例聚合，或升级后再接入；节点本地 `/api/*`、`/api/v1/*` 不变。
- **管理面单点**：MVP 接受单 PolarStar + 冷备（备份 `nodes.json` 与加密密钥），RTO 手工恢复 ≤ 5min。

## 6. 验收标准

| # | 验收项 | 通过标准 |
| --- | --- | --- |
| A | 基本聚合 | 1 PolarStar + 2 个 MVP 节点，`/api/v1/cluster/instances` 返回两节点实例，每项带 `node` |
| B | 节点故障 | 停 node-b：列表 `partial:true`、错误含 `node_timeout/unavailable`；恢复后 90s 内回 `ready` 且不再 partial |
| C | 节点自治 | 停 PolarStar：两节点本地 UI/API/CLI/VM 全功能（对应设计稿 A1/A2） |
| D | 凭据隔离 | 吊销 node-a 的 token：仅 node-a 报 `node_auth`，node-b 不受影响 |
| E | 无明文密码 | `nodes.json` 无明文 token；集群面不保存管理员密码；TLS 默认校验生效 |
| F | 兼容 | 不读取旧版远程节点配置；节点本地 `/api/v1/*` 行为不变；`go test ./...` 通过 |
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
| 8 | `starctl cluster node list`、`cluster instances` | CLI 两个命令 | 1 |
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
| 自签证书 | TLS 校验失败 | `-cluster:ca` 指定集群 CA；实验环境可对单个节点用 `--insecure`（按节点保存，仅 https） |
| PolarStar 单点 | 聚合页不可用 | 节点自治兜底；冷备 + 手工恢复；HA 留 P3 |
| guest 只读视图 | guest 能看到全集群资源 | 2026-12-13 起 manager guest 可登录 PolarStar 只读浏览（写/用户/代理/WS 均拒绝）；按实例归属过滤依赖 P2 身份断言与授权快照，多租户前不要给外部用户开 guest |

**前置**：第 6 项（TLS 校验 + URL/环校验 + 超时）必须先于其他项合入，它是节点 HTTP 客户端的安全修复，与多节点功能解耦。

## 9. 演示脚本（Demo Day）

1. 两台已升级节点各自本地创建 2 台 VM（验证节点本地能力不受影响）。
2. 在节点上创建 service token，PolarStar 登记两节点；打开 `/ui/#/cluster` 看到节点卡片与 4 台实例。
3. `curl -H "Authorization: Bearer <admin>" .../api/v1/cluster/instances` 展示带 `node` 的 JSON。
4. 停掉 node-b：页面出现「部分不可达」横幅，实例表只剩 node-a；恢复 node-b 后自动回到完整视图。
5. 停掉 PolarStar：分别登录两节点本地 Dashboard，创建/启停 VM 正常。
6. 吊销 node-a token：集群视图仅 node-a 报 `node_auth`，node-b 继续正常；重新下发 token 后恢复。

## 10. 与 P1/P2/P3 的关系

- **MVP = P1 的第一刀**：只读、无放置、无身份委托；把「统一视图 + 自治不退化」先跑通、可演示、可回滚。
- **P1 剩余**：完整 CLI/Dashboard 覆盖收尾、能力协商扩展、TLS 默认校验（D10，`starctl` 仍默认 `--insecure`，需 `--verify`）；mTLS 归 P3（明细见 §11.1/§11.2）。
- **P2**：统一创建与放置、join/心跳、drain/维护/隔离的放置联动与节点侧生命周期、Ed25519 断言与授权快照、集群任务与事件。
- **P3**：PolarStar 只读副本 + 外部租约单写、`managerEpoch` fencing、mTLS/密钥轮换、滚动升级。

回滚：删除 PolarStar、保留 `nodes.json` 备份、节点侧撤销 service token，即可回到单节点独立运行；节点本地数据与 API 语义不受影响。

## 11. 实现与部署状态（2026-12-12 部署；2026-12-13 代码增补）

> 本节记录实际落地；§0–§10 保留最初的范围设计，与实现的差异在 §11.2 说明。

### 11.1 已实现

| 层 | 实现 | 位置 |
| --- | --- | --- |
| 节点侧 | `GET /api/v1/node/{identity,facts,instances,networks,datastores,templates,images,environments}`；`GET/POST /node/instances`、`GET /node/instances/{id}`、`POST /node/instances/{id}/action`、`DELETE /node/instances/{id}`、`GET/POST /node/networks`、`POST /node/networks/{name}/action`、`DELETE /node/networks/{name}`、`DELETE /node/datastores/{name}`、`DELETE /node/datastores/{name}/volumes/{volume}`；scope `node:identity:r`、`node:facts:r`、`node:instances:r/rw`、`node:networks:r/rw`、`node:datastores:r/rw`、`node:catalog:r`；facts 10s、实例 2s 进程内缓存 | `pkg/http/api/node.go`、`pkg/http/api/node_facts.go`、`pkg/http/api/cluster_ops.go` |
| 管理面 | 节点注册/探测/健康；聚合实例、网络、数据存储、模板、镜像、环境；guest/network 创建（模板/规格/网络参数）、电源动作与删除（按 `node` 路由到所属节点）、datastore 与卷删除（按 `node` 路由） | `pkg/http/api/cluster.go` |
| 注册表 | `nodes.json`（service token 与 legacy Basic 密码均用 AES-GCM 加密，密钥 `cluster.key` 0600）；`node-id` 稳定标识（启动时以 `Cluster.Load local node id <id>` 写入日志）；探测态只存内存；按节点保存 `authType`/`insecure`/`role`/`tenant`/`capacity`/`reserved` | `pkg/service/cluster.go` |
| 节点接入与 TLS（2026-12-13 第二批） | `authType`（`service_token`/`legacy_basic`）、`username`/`password`（仅 legacy_basic，加密存储、只写不回显）、按节点 `insecure`（仅对 https 生效；全局 `-cluster:insecure` 保留为实验兜底）；`PATCH` 可改 url/token/labels/insecure/auth/role/tenant/capacity/reserved | `pkg/service/cluster.go`、`pkg/http/api/cluster.go`、`cmd/starctl/cluster.go` |
| legacy_basic 只读接入（2026-12-13 第二批） | 2.0.1 节点用 HTTP Basic 探测 `/api/health`（存活+版本），状态显示 `legacy`；不参与实例/网络/存储/环境聚合读（按 `capability_missing` 计入 `partial`）；通用代理仅允许 `GET/HEAD` 且限节点 `/api/` 路径，写返回 409 `node_read_only` | `pkg/http/api/cluster.go`、`pkg/http/api/cluster_proxy.go` |
| facts 契约（2026-12-13 第二批） | 节点 `GET /api/v1/node/facts?include=catalog,network,secrets&fresh&timeoutMs`；新增 CPU `model/threads/load5`、内存 `availableMiB/usedPercent`、存储 `path/poolState`、NIC/bridge、镜像/模板名与 secret 名；基础 TTL 10s，可选块按请求采集不缓存；manager 补 `fetchedAt/ageMs/transport` | `pkg/http/api/node_facts.go`、`pkg/http/api/node.go`、`pkg/http/api/cluster.go` |
| 节点模型与生命周期（2026-12-13 第二批） | `role`/`tenant`/`capacity`/`reserved`、`legacy` 标志；`drain/maintenance/quarantined` 标志持久化并映射 `draining`/`maintenance`/`quarantined` 状态；`POST /api/v1/nodes/{node}/{drain,undrain,maintenance,quarantine,release}`；maintenance 写拒绝、quarantined 断代理并退出聚合读；drain 只改管理面状态（放置属 P2） | `pkg/http/api/cluster.go`、`pkg/service/cluster.go` |
| 管理面 scope 与 CLI/UI（2026-12-13 第二批） | 用户 token `cluster:r`/`cluster:rw`（预设 `cluster-read`/`cluster-write`，仅 PolarStar 10011 的 Token API 可签发）；`starctl cluster node add`/`update` 的 auth/insecure/role/tenant/capacity 参数、`drain`/`undrain`/`maintenance`/`quarantine`/`release`、`cluster environments`、`cluster instance get`/`by-name`；Dashboard 支持 legacy/insecure 与生命周期操作 | `pkg/service/tokens.go`、`cmd/starctl/cluster.go`、`pkg/http/static/js/container/cluster.js` |
| 探测与聚合 | 30s 探测、单节点读 2s/写 30s 超时；`lastSeen < 90s` 为 `ready`，`≥90s` 且连续失败 <3 次为 `degraded`，连续 3 次失败→`unreachable`、恢复→`ready`；本地节点 `localhost` 进程内聚合；`partial`/`stale`/`errors[]` 契约 | `pkg/http/api/cluster.go` |
| 通用写代理（2026-12-13） | `ANY /api/v1/nodes/{node}/proxy/api/...`、`/proxy/ext/...` 原样透传；`Idempotency-Key` 透传、注入 `X-LightStar-Request-Id`、service token 鉴权、节点错误映射、深度=1 环检测；WebSocket 仍走专用路由；覆盖 snapshots/devices/catalog/users/tasks/evidence 等剩余节点写 API | `pkg/http/api/cluster_proxy.go` |
| 聚合读缓存（2026-12-13） | instances/networks/datastores 缓存 2s、environments/templates/images 5s；stale 窗口内返回旧值并标 `stale`/`staleNodes`，每节点 `cached`/`stale`/`capturedAt`；`timeoutMs`（默认 2000、上限 10000）、`fresh`、`partial=false`→503 `nodes_unavailable`、节点 label/tenant 过滤、`sort`、`limit`/`offset`；单实例 UUID 解析（重复→409 `ambiguous_uuid`）、`by-name` 需 `?node=`（缺失→409 `ambiguous_name`） | `pkg/http/api/cluster_cache.go`、`pkg/http/api/cluster.go` |
| 审计（2026-12-13） | manager 历史记录带 `requestId` + `node`；WebSocket 控制台/SSH 代理尝试入审计（用户、目标、节点、结果）；集群 API 响应统一 `Cache-Control: no-store` | `pkg/http/cluster_ws.go`、`pkg/http/audit.go` |
| 入口 | 节点 Dashboard（10010）不再包含集群页；PolarStar 独立 Dashboard（10011，左侧导航 Cluster / Guests / Networks / Datastores / Environments / Users + 品牌标识；PolarStar 自己的 Users 页含 Access Tokens 标签（cluster 预设）；Guests/Networks 含创建弹窗；列表支持行勾选与批量操作：guest 电源/强制关闭/删除、network 启停/删除、datastore 删除、environment 删除（仅 manager 托管且非创建/删除中），datastore 详情页的卷列表也支持批量删除；危险操作先确认并按节点逐个下发）；2026-12-13 节点页新增 legacy/insecure 标识、auth/insecure 编辑与 drain/undrain、maintenance、quarantine/release 操作；`starctl cluster …`（指向 10011）；curl；guest 可只读登录 PolarStar，侧栏隐藏 Users 页与全部写入口 | `cmd/polarstar/main.go`、`pkg/http/cluster_server.go`、`pkg/http/static/ui/polarstar.html`、`pkg/http/static/js/polarstar.js`、`pkg/http/static/js/container/cluster.js`、`pkg/http/static/js/api/clusterapi.js`、`pkg/http/static/images/polarstar*.svg`、`cmd/starctl/cluster.go` |
| 容器 | entrypoint 支持 `LIGHTSTAR_ROLE=polarstar`、`LIGHTSTAR_CLUSTER_LISTEN`、`LIGHTSTAR_CLUSTER_CA`、`LIGHTSTAR_CLUSTER_INSECURE`、`LIGHTSTAR_CLUSTER_PROBE`；镜像同时包含 `lightstar` 与 `polarstar` 两个二进制 | `docker/entrypoint.sh`、`docker/Dockerfile`、`cmd/polarstar` |
| 测试 | `pkg/service`、`pkg/http/api`、`cmd/starctl` 新增单元/集成测试；覆盖注册表加密、探测状态机、聚合 partial/缓存、通用代理与环检测、legacy_basic 探测与只读代理、按节点 insecure、facts include/TTL、生命周期状态机、cluster scope 与 CLI；全量通过 | 各 `*_test.go` |

### 11.2 与设计的差异（有意为之）

> 2026-12-13 增补（两批）：第一批为通用写代理、聚合读缓存与查询契约、跨节点单实例解析、requestId 审计、探测语义对齐；第二批为按节点 `insecure`、`legacy_basic` 只读接入、facts 契约扩展、节点模型/生命周期、`cluster:r/rw` scope 与对应 CLI/UI。明细见 §11.1 中标注 2026-12-13 的行；原先列在「未实现」中的「缓存 TTL 配置」已移除。

- **PolarStar 以独立进程/容器运行**：节点容器（`LIGHTSTAR_ROLE=node`，`LIGHTSTAR_CLUSTER_LISTEN=off`）只在 10010 提供 LightStar 节点功能；PolarStar 是独立容器（`LIGHTSTAR_ROLE=polarstar`），监听 10011，使用自己的 `/opt/polarstar/conf`（用户、Token、注册表、密钥独立；初始管理员从节点复制以保持登录一致）。节点必须先登记到 PolarStar 注册表才会被管理；`10010` 不提供 `/api/v1/nodes` 与 `/api/v1/cluster/*`，`10011` 不提供 `/api/v1/node/*`。
- **集群面按角色 + scope 授权**：管理员会话全量；guest 会话（manager 用户文件里的 guest 帐号）可登录 PolarStar 并只读（GET/HEAD）访问 `/api/v1/nodes*`、`/api/v1/cluster/*`，写操作、`/api/user`、`/api/v1/token`、通用代理仍拒绝；用户 token 继续按 `cluster:r`（读）/`cluster:rw`（写）授权；console/SSH 对 admin 任意、对 guest 仅其 owner 账本内的客户机（§11.10）。仍未引入身份断言与授权快照（P2），节点侧仍按 service token 的 node scope 授权。
- **管理能力范围**：PolarStar 支持 guest/network 的创建（guest 选节点+模板+规格+启动，network 选节点+模式/网桥/地址/DHCP）与生命周期（guest 启停/重置/强制关机/删除，network 启停/删除）；datastore 支持批量删除存储池与卷（manager 按 `node` 转发到节点，节点校验 `node:datastores:rw`）。2026-12-13 起其余节点 API（snapshots/devices/catalog/users/tasks/evidence 等）可经通用写代理原样透传，不再逐个新增 typed 端点（实际授权仍取决于节点侧 service token 的 scope）。
- **未实现**：datastore 创建、统一放置/配额/亲和、集群任务/事件合并、drain/维护/隔离的放置联动（管理面状态动作已实现，`drain` 目前仅改状态）、HA、多租户；P1 收尾缺口（完整 CLI/Dashboard、能力协商扩展、TLS 默认校验）与 P2/P3 范围见[多节点管理](multi-node-management.md) §13.1.1。

### 11.3 254 部署记录

- 主机：`100.100.5.254`（CentOS 7，LightStar 容器，host 网络）。
- 镜像：`lightstar:2.0.2-polarstar-20261212-151846`（版本 `2.0.2`，commit `591c3de6`），同一镜像包含 `lightstar`、`polarstar`、`starctl` 三个二进制；仓库 compose 使用的 `lightstar:2.0.2` 也指向该构建，旧的 `2.0.2`（commit `86b53dfe`）仍以 `lightstar:2.0.2-polarstar-20261212-142907` 保留；上一镜像 `lightstar:2.0.2-polarstar-20261212-145954`（commit `44e59189`）、`lightstar:2.0.2-polarstar-20261212-145508`（commit `f9557598`）、`lightstar:2.0.2-polarstar-20261212-144955`（commit `4d026561`）、`lightstar:2.0.2-polarstar-20261212-144519`（commit `07805475`）、`lightstar:2.0.2-polarstar-20261212-143631`（commit `dde674ae`）、`lightstar:2.0.2-polarstar-20261212-143028`（commit `06fe919f`）、`lightstar:2.0.2-polarstar-20261212-142907`（commit `86b53dfe`）、`lightstar:2.0.2-polarstar-20261212-142312`（commit `9c91a800`）、`lightstar:2.0.2-polarstar-20261212-141752`（commit `dff675ec`）、`lightstar:2.0.2-polarstar-20261212-141117`（commit `240a3a82`）、`lightstar:2.0.2-polarstar-20261212-140714`（commit `b3bfacf3`）、`lightstar:2.0.2-polarstar-20261212-140315`（commit `2144a6ac`）、`lightstar:2.0.2-polarstar-20261212-135652`（commit `0ce4ee94`）、`lightstar:2.0.2-polarstar-20261212-133523`（commit `2d254fbd`）、`lightstar:2.0.2-polarstar-20261212-130028`（commit `2a6a81fc`）与更早的 `lightstar:2.0.2-polarstar-20261212-124343`（commit `4cb6cda4`）保留用于回滚。
- 两个容器（host 网络）：
  - `lightstar`：节点，`LIGHTSTAR_CLUSTER_LISTEN=off`，只监听 10010；
  - `polarstar`：独立管理面，`LIGHTSTAR_ROLE=polarstar`，监听 10011；配置卷 `/opt/polarstar/conf`（0700），证书卷 `/opt/lightstar/cert` 只读；
  - 管理面改为仓库 compose 驱动：`/opt/lightstar/docker-compose.polarstar.yml` 取自 `docker/docker-compose.polarstar.yml`，与节点 compose 叠加启动（`docker compose -f docker-compose.yml -f docker-compose.polarstar.yml up -d`），lab 所需的 `POLARSTAR_INSECURE=1` 写入 `/opt/lightstar/.env`。
- 节点登记：`node-254` → `https://100.100.5.254:10010`，使用节点侧 service token `polarstar-node`（scope 含 `node:catalog:r`、`node:instances:rw`、`node:networks:rw`、`node:datastores:r` 等），登记后状态 `ready`。
- 管理面状态：`/opt/polarstar/conf/{auth.json,secret.key,session.json,cluster/}`；`cluster/nodes.json` 保存加密后的节点 token。
- 版本与 zone：节点与 PolarStar 均报告 `2.0.2`；zone 支持已移除，遗留的 `/opt/lightstar/conf/zone.json` 等已移至 `/root/lightstar-obsolete-20261212-124343/`，服务不再读取。
- 构建暂存与回滚备份：`/root/polarstar-deploy/20261212-151846/`（源码包、新/旧 compose、新旧镜像 inspect、变更前后容器 inspect 与 DEPLOY 记录）；更早备份在 `/root/polarstar-deploy/20261212-145954/`、`/root/polarstar-deploy/20261212-145508/`、`/root/polarstar-deploy/20261212-144955/`、`/root/polarstar-deploy/20261212-144519/`、`/root/polarstar-deploy/20261212-143631/`、`/root/polarstar-deploy/20261212-143028/`、`/root/polarstar-deploy/20261212-142907/`、`/root/polarstar-deploy/20261212-142312/`、`/root/polarstar-deploy/20261212-141752/`、`/root/polarstar-deploy/20261212-141117/`、`/root/polarstar-deploy/20261212-140714/`、`/root/polarstar-deploy/20261212-140315/`、`/root/polarstar-deploy/20261212-135652/`、`/root/polarstar-deploy/20261212-133523/` 与 `/root/polarstar-deploy/20261212-130028/`，`/opt/lightstar/docker-compose.yml.bak-20261212-130329` 仍保留；250 侧备份为 `/opt/lightstar/docker-compose.autotest.yml.bak-20261212-151846` 与 `/opt/lightstar/container-before-upgrade-20261212-151846.json`。
- 第二个节点：`node-250` → `https://100.100.5.250:10010`（`k8s-3`，LightStar `2.0.2` commit `591c3de6`，镜像 `lightstar:2.0.2-polarstar-20261212-151846`，由 `/opt/lightstar/docker-compose.autotest.yml` 覆盖镜像与 `LIGHTSTAR_CLUSTER_LISTEN=off`）。节点侧新建 service token `polarstar-node`（scope：`node:identity:r`、`node:facts:r`、`node:instances:r/rw`、`node:networks:r/rw`、`node:datastores:r`、`node:catalog:r`），替换原先缺 node scope 的 `polar` token；登记后状态 `ready`，跨节点实例/网络/存储读取正常。
- PolarStar 进程参数：`-conf /etc/polarstar -listen 0.0.0.0:10011 -cluster:probe 30s -cluster:insecure`。
- 品牌：10011 使用 PolarStar 标识（左侧导航、`polarstar.svg`、`polarstar-favicon.svg`）；节点 10010 保持 LightStar 标识。
- 入口隔离验证：`10010/api/v1/nodes` 与 `10010/api/v1/cluster/*` 返回 404；`10011/api/v1/node/identity` 返回 404；`10010/api/v1/node/identity` 200；`10011/api/health` 200；10011 的 `/api/v1/nodes` 只包含 `node-254`，不含 `localhost`；`/api/zone` 与 `/host/{node}/...` 在 10010/10011 均已返回 404。
- 入口优化（591c3de6）与管理面 compose（d53b8f13）：
  - 新增 `docker/docker-compose.polarstar.yml`：同镜像 + `LIGHTSTAR_ROLE=polarstar`，host 网络，conf 卷 `/opt/polarstar/conf`，证书卷 `/opt/lightstar/cert` 只读，默认 10011，`POLARSTAR_PROBE`/`POLARSTAR_INSECURE`/`POLARSTAR_CLUSTER_CA` 可调，镜像 HEALTHCHECK 自动跟随端口；
  - entrypoint 改为角色感知：校验 `LIGHTSTAR_ROLE`（`node`/`polarstar`）、共享参数列表、证书目录仅节点侧创建、容器 `command` 透传；关键修复是始终显式传 `-crt:dir`，证书对不可用时传空值——两个 daemon 都是「目录存在即 HTTPS」，旧 entrypoint 会先自行建出证书目录，导致 manager 无证书时 `Server.Start on 0.0.0.0:10111: open .../crt: no such file or directory` 且监听失败；
  - 新镜像四场景实测（250、254 各一遍）：node 无证书 HTTP、node 有证书 HTTPS、polarstar 无证书 HTTP、polarstar 有证书 HTTPS 均正常监听，容器健康检查 `healthy`；
  - 254 升级后：`10010`/`10011` 的 `/api/health` 与 `/ui/login` 均 200，`cluster probe node-250/node-254 recovered`，`node-254` 的 `nodeId=nid-2403b84f9fbe4891` 与 `nodes.json` 均未变；
  - 250 升级后：`10010` `/api/health` 200（HTTPS），`node-250` 的 `nodeId=nid-8a8d96999f29e131` 未变。
- 节点 ID 展示（44e59189）：
  - Cluster 节点表新增 `NODE ID` 列，显示节点 `nodeId`；未成功探测过的节点显示 `—`。
- 节点表操作（f9557598）：
  - Cluster 节点表新增 Actions 列（more 菜单）：Edit（URL/token 轮换、labels 编辑）、Disable/Enable、Remove（二次确认）；
  - 操作成功后刷新节点表与左侧统计徽标。
- 左侧品牌（4d026561）：
  - 侧栏品牌区只保留 PolarStar 图标，不再显示 “PolarStar” 文字；链接仍保留 `aria-label`/`title`。
- 节点重复登记保护（07805475）：
  - 同 URL（忽略大小写/尾斜杠）在写入注册表前拒绝；
  - 探测成功后持久化 `nodeId`，AddNode 发现同一 `nodeId` 已登记时回滚临时注册并返回 409 `node_duplicate`；
  - 254 实测：用 `https://192.168.1.236:10010` 再次登记 `node-254` 返回 `node_duplicate`；清理了此前遗留的同 `nodeId` 重复项 `node-c`。
- 表格分页（dde674ae）：
  - Guests / Networks / Datastores 三个列表共用分页基类：默认每页 10 行，可切换 5/10/20/50；
  - 显示当前区间、页码和上/下一页，筛选自动回到第 1 页，刷新/操作后夹紧当前页；
  - 254 实测 17 个 guest：第 1 页 `1–10 / 17`，第 2 页 `11–17 / 17`。
- 表格行操作（06fe919f）：
  - Guests/Networks 的 Actions 列由内联按钮改为 `⋯` more 菜单；
  - 菜单使用 fixed 定位，避免被表格横向滚动容器裁剪；保留按状态禁用的动作项；
  - 点击/滚动/Esc 关闭，原有 `[data-action]` 委托处理保持行上下文。
- 节点管理生命周期（9c91a800）：
  - `POST /api/v1/nodes/{node}/disable` 停用节点：停止探测、聚合读跳过，保留注册/token/labels/最后事实；`/enable` 立即重新探测；
  - 状态 `disabled` 持久化在 `nodes.json`；单节点操作返回 409 `node_disabled`；
  - CLI `starctl cluster node disable|enable <name>`；
  - `tests/polarstar-node-manager.sh` 在 254 上实测 add → list → edit → disable → aggregated-skip → enable → delete 全部通过。
- 日志清理（240a3a82）：
  - net/http 的服务器错误日志过滤“TLS handshake error ... EOF / connection reset by peer”；Docker HEALTHCHECK 的 TCP 探测不再每 30 秒写一条 127.0.0.1 的 TLS EOF；
  - 其它服务器错误仍保留原 `http: ...` 前缀和 WARN 级别；外部客户端证书不受信任的 `unknown certificate` 仍会记录。
- 节点探测日志（2144a6ac）：
  - 节点探测状态变化（ready/degraded/unreachable/legacy）会写入 PolarStar 容器日志，相同状态与消息的重复失败不重复刷屏；
  - 升级重启后日志可见 `cluster probe node-250 recovered` / `cluster probe node-254 recovered`。
- 采样与侧栏（0ce4ee94）：
  - HyperVisor 采样改为只在节点进程启动（`compute.StartSampler`）；PolarStar 不再尝试连接本机 libvirt，升级后 `docker logs polarstar` 中无 `HyperVisor.LoopForever` 警告；
  - 左侧菜单支持折叠并持久化，四个菜单显示节点/实例/网络/存储统计徽标；
  - Cluster 页只保留节点健康表，移除跨节点实例卡片。
- 详情页与跨节点控制台验证（2d254fbd）：
  - `GET /api/v1/cluster/instances/{uuid}/{snapshots,usage,ssh}?node=node-254`、`/api/v1/cluster/networks/private/{ports,leases,stats}?node=node-254`、`/api/v1/cluster/datastores/datastore%4001/{volumes,stats}?node=node-254` 均返回 200；
  - 管理面 `/ui/console?node=node-254&id=<uuid>` 200；noVNC 经 `/api/v1/nodes/node-254/proxy/ext/ws/graphics?...` 读回 `RFB 003.008`；
  - WebSSH 经 `/api/v1/nodes/node-254/proxy/ext/ws/proxy/192.168.236.167:22` 读回 `SSH-2.0-OpenSSH_9.6p1` banner；
  - UI 实测：Guest 详情含 Overview/Snapshots、Network 详情含 Ports/Leases、Datastore 详情含 Volumes，Console/SSH 按钮走管理面代理。

**验收对照 §6**：

| 项 | 结果 |
| --- | --- |
| A 基本聚合 | ✅ `node-254` 10 实例（5 running），`cluster/instances` 每项带 `node` |
| B 节点故障 | ✅ 临时 `node-b` 停止后 `partial:true` + `node_unavailable`；恢复后 probe 回 `ready`；连续 3 次失败→`unreachable` |
| C 节点自治 | ✅ 升级未影响节点本地 API/VM/自动化能力 |
| D 凭据隔离 | ✅ 仅 node scope 的 token 访问 `/api/v1/nodes`、`/cluster/*` 返回 403；admin token 200 |
| E 无明文密码 | ✅ `nodes.json` 无明文 token；`cluster.key`/`node-id` 0600 |
| F 兼容 | ✅ 不读取旧版远程节点配置；节点本地 `/api/v1/*` 行为不变；受影响包测试通过 |
| G 性能 | ⏳ 未做 8×50 压测；单节点并发页面请求已由 3s/2s 缓存收敛 |
| H 长稳 | ⏳ 未做 24h 观察 |
| I guest 管理 | ✅ 经 PolarStar 创建临时 VM（模板 `2n`，1 vCPU/512 MiB，`start=true`）→ running；强制关机→shutoff；删除→10011/10010 均查不到，磁盘被回收 |
| J network 管理 | ✅ 经 PolarStar 创建 NAT 网络（10.96.0.1/24）→ active（自动桥 virbr1）；停止→inactive；启动→active；删除→网络与桥均消失 |
| K datastore 管理 | ✅ 只读列表返回容量/可用/使用率（datastore@01：794 GiB / 465 GiB / 41.5%） |
| L 独立进程 | ✅ `lightstar`（10010）与 `polarstar`（10011）为两个独立容器/进程，各自 healthy；10011 无 `localhost` 节点，只有登记后的 `node-254` |
| M 创建入口 | ✅ Guests 创建弹窗（节点/模板/规格/start）与 Networks 创建弹窗（节点/模式/网桥/地址/prefix/DHCP）可用，真实创建与错误提示正常 |
| N 左侧导航 | ✅ 固定左栏（PolarStar 品牌 + 6 项），内容区右移；窄屏折叠为顶部横栏 |

UI 验证（当前 PolarStar 镜像）：headless Chrome 以管理员会话访问 `https://100.100.5.254:10011/ui`：
- 左侧导航：6 项（Cluster/Guests/Networks/Datastores/Environments/Users）；实测菜单位于 x≈10、宽≈189，内容区 x≈230；Environments 页复用同一表格/过滤/分页/partial 横幅，项目 URL 只渲染 http(s) 链接，实例链接到 guest 详情；
- Cluster：PolarStar 品牌、节点表 `node-254`、实例表；
- Guests：行内 Start/Shutdown/Reset/Force off/Delete；创建弹窗包含 1 个 ready 节点、4 个模板，默认 2 vCPU / 2048 MiB；
- Networks：行内 Start/Stop/Delete；创建弹窗包含节点、模式（nat/bridge）、bridge/address/prefix/DHCP 字段；
- Datastores：只读容量/可用/使用率。

验证用的临时 guest `polarstar-test-guest`、临时网络 `polarstar-test-net` 已删除；`node-254` 保留为正式登记节点，PolarStar 注册表当前只有它。

### 11.4 接入真实节点

> 集群管理命令（`starctl cluster …`、`/api/v1/nodes`、`/api/v1/cluster/*`）只存在于 **PolarStar 10011**；节点自身的资源命令继续用 10010。

1. 节点升级到同一版本（节点侧新增身份/事实/实例/网络/数据存储/目录的联邦端点，以及创建与动作端点）。
2. 在节点上创建 service token：

   ```bash
   curl -sk -X POST https://<node>:10010/api/v1/token \
     -H "Authorization: Bearer <admin token>" -H "Content-Type: application/json" \
     -d '{"name":"cluster-svc","scopes":["node-service"],"expires":"720h"}'
   ```

   `node-service` 是权限组，服务端创建时展开为 `node:identity:r`、`node:facts:r`、
   `node:instances:r/rw`、`node:networks:r/rw`、`node:datastores:r`、`node:catalog:r`；
   也可以改用 `starctl token create cluster-svc --scope node-service --expires 720h`。

3. 在**管理面 10011** 登记（`localhost` 自动包含，不要手工注册）：

   ```bash
   starctl --url https://100.100.5.254:10011 --user admin --password '<password>' \
     cluster node add --name node-a --url https://10.0.0.11:10010 --token lst_xxx --label site=sh-a
   ```

4. 证书可信时用 `-cluster:ca <ca.pem>`；`-cluster:insecure` 只用于实验环境。
5. `starctl cluster node list` 显示 `ready` 即接入成功。同一节点即使换用不同地址（IP/DNS/端口别名）再次登记，管理面会探测其 `nodeId` 并返回 409 `node_duplicate`，临时注册会自动回滚；重复 URL 在写入注册表前即被拒绝。
6. 节点生命周期：

   ```bash
   starctl cluster node disable node-a   # 停用：跳过探测与聚合
   starctl cluster node enable node-a    # 立即探测并恢复聚合
   starctl cluster node update node-a --label site=sh-b
   starctl cluster node remove node-a
   ```

   对应的 HTTP 端点为 `POST /api/v1/nodes/{node}/disable` 与 `/enable`。

### 11.5 回滚

```bash
# 恢复上一份 compose（镜像 tag 指回旧版本），再重建两个容器
cp /opt/lightstar/docker-compose.yml.bak-<timestamp> /opt/lightstar/docker-compose.yml
docker compose -f /opt/lightstar/docker-compose.yml up -d lightstar polarstar
```

旧版本不识别 `cluster/*`，节点本地功能不受影响；删除 `/opt/lightstar/conf/cluster` 不会丢失任何 VM/网络/存储数据。回滚后如需再次启用，重复 §11.3 的升级步骤即可。

### 11.6 已知限制

- 节点证书不可信时可只对单个节点用 `--insecure`（或仍用全局 `-cluster:insecure` 兜底，仅实验环境）；生产建议配置 CA 或更新证书。
- 管理面按 `cluster:r`/`cluster:rw` 放行用户 token，管理员会话全量；guest 会话可只读浏览统一视图（GET/HEAD），写操作/用户与 token 管理/通用代理/控制台均拒绝。
- `legacy_basic` 节点只读：只探测 `/api/health`、不参与实例/网络/存储/环境聚合读，通用代理仅 `GET/HEAD` 且限 `/api/`；写操作需先升级节点并用 service token 重新登记。
- datastore 支持批量删除存储池与卷；2026-12-13 起其余节点 API（snapshots/devices/catalog/users/tasks/evidence 等）可经通用写代理透传（实际授权仍取决于节点侧 service token 的 scope），但无 typed 端点与统一放置/配额；guest/network 创建限定在节点已有的模板/镜像与网络参数，无跨节点放置/配额。
- 生命周期动作只改管理面状态：`drain` 不迁移/不阻断既有资源，放置联动属 P2；`maintenance` 拒绝资源写，`quarantined` 断开代理并退出聚合读。
- PolarStar 使用独立配置与用户库（首次部署从节点复制管理员以保持登录一致）；与节点是独立容器/进程。
- 无事件合并/HA；探测态只在内存，管理面重启后需一次探测恢复。
- 无 24h 长稳与 8 节点压测数据。
- P1 收尾缺口（完整 CLI/Dashboard 覆盖、能力协商扩展、TLS 默认校验；mTLS 按设计归 P3）与 P2/P3 范围见[多节点管理](multi-node-management.md) §13.1.1。

### 11.7 2026-12-13 第二批升级记录（P1 收尾 + per-node insecure）

- 主机：`100.100.5.254`（CentOS 7，LightStar 容器，host 网络）。本批先升级 254；`100.100.5.250` 当时仍是 `lightstar:2.0.2-polarstar-20261212-151846`（commit `591c3de6`），只有 `identity/facts/instances/networks/datastores/actions` 能力，导致 Environments 聚合出现 `capability_missing` 部分数据提示；随后 250 也升级到 `...-20261213-092712`（commit `c5259dcd-local`，含 `environments`/`automation`），提示消失。
- 镜像：254 最终为 `lightstar:2.0.2-polarstar-20261213-103937`（同时打 `lightstar:2.0.2`；commit `c5259dcd-local`，版本 `2.0.2`）；250 为 `...-20261213-102718`（commit `c5259dcd-local`，2026-12-13 10:30 升级；manager 已到 103937）。包含工作区改动：Phase A 集群环境管理、PolarStar Environments/Users/Access Tokens、节点 Token 自省、按节点 TLS/auth、token 角色隔离、Users 侧栏计数、存储卷目录浏览、PolarStar 银白标识等；中间镜像 `...-20261213-092712`、`...-091605`、`...-091200`、`...-054316`、`...-050128`、`...-044950`、`...-043857` 保留用于回滚。
- 备份：`/root/polarstar-deploy/20261213-043857/`、`.../20261213-044950/`、`.../20261213-050128/`、`.../20261213-054316/`、`.../20261213-091200/`、`.../20261213-091605/`、`.../20261213-092712/` 与 `.../20261213-094142/`、`.../20261213-094947/`、`.../20261213-095904/`、`.../20261213-100249/`、`.../20261213-100614/`、`.../20261213-101025/`、`.../20261213-101834/`、`.../20261213-102140/`、`.../20261213-102718/`、`.../20261213-103937/`；250 节点升级备份在 `/root/lightstar-upgrade-20261213-092712/`（compose/容器 inspect/`DEPLOY`）。043857 为第一批验证镜像，044950 包含节点注销 `--force` 与 CLI/UI 收尾，050128 增加 PolarStar Environments 页面，054316 为 Phase A，091200 为工作区全量构建，091605 增加 Users 侧栏计数，092712 增加存储卷目录浏览，094142 为当前 HEAD 重建，094947 让目录整行可点击，095904 短暂把 Environments 移入 Automation，100249 按评审恢复独立 Environments，并把 Automation 重命名为 Catalog；100614 增加 Catalog 专用 logo；101025 将 Catalog 节点选择器移到页头右上角；101834 修复 token/self 同名错配；102140 让 Catalog 节点选择器与标题保持同一行；102718 为 node-service 预设补充 Catalog 的 template/image/secret scope，轮换两节点 service token，并同步升级 node-250，修复 Deploy Keys 的 `node rejected the service token`；103937 将 Catalog 改为跨节点聚合视图（首列 Node、无节点选择器），新增 `/api/v1/cluster/secrets` 与 `/cluster/node-tasks`。
- 变更：
  - `lightstar` 节点容器指向新镜像；`polarstar` 仍用 `lightstar:2.0.2`（已重指向新镜像），两者均 `--force-recreate`。
  - 管理面改为 per-node TLS：`nodes.json` 的 `node-250`/`node-254` 记录写入 `"insecure": true`，`/opt/lightstar/.env` 的 `POLARSTAR_INSECURE=0`，不再依赖全局跳过校验（启动日志不再出现 “node certificate verification is disabled”）。
- 实测（升级后）：
  - 两个容器 `healthy`；`/api/health` 均为 `2.0.2` / `11263baf-local`；
  - `docker logs polarstar`：`cluster probe node-250 recovered`、`cluster probe node-254 recovered`；升级 250 后 `/api/v1/cluster/environments` 与 `/api/v1/cluster/datastores` 的 `metadata.partial=false`、`errors=null`，两节点 `result=ok`；
  - `GET /api/v1/nodes`（临时 admin token）：两节点 `authType=service_token`、`insecure=true`；`node-250` 旧版本照常 `ready`；
  - `GET /api/v1/nodes/node-254/facts?include=network`：返回 `fetchedAt`/`ageMs`/`transport` 以及 CPU model/threads/load5、memory available/usedPercent、storage path/poolState、network nics；
  - `GET /api/v1/nodes/node-254/proxy/api/v1/node/instances` → 200（通用代理读）；
  - `GET /api/v1/cluster/environments` → 200；PolarStar UI 侧栏新增 Environments（含计数），页面渲染环境名/节点/owner/template/project/instance/createdAt，项目 URL 只渲染 http(s) 链接，实例跳转 guest 详情；
  - `POST /api/v1/nodes/node-254/drain` → `state=draining`，`/undrain` 后回 `ready`。
- 验证用的临时 admin token 已删除（`/opt/polarstar/conf/tokens.json` 保持不存在），未修改管理员密码。
- node-250 service token 曾缺少 `node:datastores:rw`，导致管理面转发存储卷/存储删除时返回 `node rejected the service token`；已轮换为 `polarstar-node-r3`（`node-service` 全量 scope）并清理同名旧 token，当前 probe 正常。`/api/v1/token/self` 也改为按 token id 匹配，避免同名轮换后自省显示旧 scope。
- 回滚：恢复 `$DIR/docker-compose.yml` 与 `$DIR/env.bak`、`$DIR/nodes.json.bak`，把节点 compose 的 image 指回 `lightstar:2.0.2-polarstar-20261213-035027`，再 `docker compose -f docker-compose.yml -f docker-compose.polarstar.yml up -d --force-recreate lightstar polarstar`。

### 11.8 Phase A：集群环境管理（2026-12-13 代码落地）

> Phase A 属于[多节点自动化与拓扑环境设计](automation-multi-node.md)，不是 P1 收尾项；它是把 PolarStar 从「聚合视图」推进到「自动化控制面」的第一步。

- 范围：**单成员**集群环境（环境 → 一台客户机），manager 托管账本 + `ct-` 任务；不支持多成员/拓扑/跨节点网络（Phase B/C）。
- 已实现：
  - manager `POST/GET/DELETE /api/v1/cluster/environments`、`POST /api/v1/cluster/environments/{name}/clone`、`GET /api/v1/cluster/tasks[/{ct-id}]`；`cluster/environments.json` 账本（`pkg/service/cluster_environment.go`）；
  - 节点联邦 `POST/GET/DELETE /api/v1/node/automation/environments[/{name}]`（scope `node:instances:r/rw`，`pkg/http/api/node_automation.go`）；manager 用节点 service token 调用，节点同步创建客户机；
  - `ct-` 任务（`pkg/task.CreatePrefix`），stage `create`→`done`，失败带错误码；创建中删除返回 409 `environment_busy`；
  - PolarStar Environments 页：列表（托管 + 节点本地未托管）、Create 弹窗、详情（状态/任务/成员/客户机链接/Delete）；`starctl cluster environment create/list/show/delete/clone`；**PolarStar Users 页**（账号管理 + Access Tokens 标签）已接入管理面自己的用户/Token 库，Token 弹窗只展示 manager 侧 cluster 预设；节点 Dashboard 不再显示 cluster 预设组；**Environments 保持独立 rail 页面**；原 PolarStar **Automation 已重命名为 Catalog**（templates/images/deploy keys/tasks，旧的 `#/automation` 重定向到 `#/catalog`），Catalog 使用独立 `catalog.svg` 标识（侧栏与页头），Catalog 为跨节点聚合视图：表格首列为 `Node`，不再按节点过滤；模板/镜像/部署密钥/任务分别来自 `/cluster/templates`、`/cluster/images`、`/cluster/secrets`、`/cluster/node-tasks`；节点侧创建/删除仍在节点 Dashboard 的 Automation Center，徽标为模板+镜像数量，Environments 徽标独立统计；节点页新增 service token 自省入口（GET `/api/v1/nodes/{node}/token`）；Datastore 详情卷列表支持进入目录（面包屑/Root/上一级），列表与删除均转发 `directory` 查询，可继续浏览嵌套文件；
  - 简单放置：显式 `node` 优先；否则优先选 facts catalog 命中模板/镜像的 ready 节点，退化到第一个 ready 节点；disabled/quarantined/legacy 节点不可放置。
- 已知边界：单成员；无拓扑/网络段/VNI/IPAM；无 `cleanupPolicy`/自动补偿；无 `Idempotency-Key`；无集群事件；任务只有 `create/done` 两个 stage；节点侧不产生 `t-` 子任务；UI 未接 clone；节点校验错误目前经 manager 收口为 `node_error` 原文。
- 254 部署验证（2026-12-13，最终镜像 `...-20261213-094142`）：两个容器 healthy、`/api/health` 为 `2.0.2`/`c5259dcd-local`、`node-250`/`node-254` probe recovered；`/api/v1/nodes/node-254/token` 与 `/api/user` 路由存在（未认证均 401）；PolarStar shell 含 Users tab 与 `data-manager`；Phase A 的 `POST /api/v1/cluster/environments`、失败任务、DELETE、manager Token 角色隔离与存储卷目录浏览（名称与整行均可点击）均已实测；250 升级后两节点聚合 `partial=false`。

### 11.9 2026-12-13 第三批升级记录（PolarStar guest 只读 + admin/guest 用户与 owner 管理）

- 主机与镜像：`100.100.5.254`（CentOS 7，node+manager 两容器，host 网络）。最终镜像 `lightstar:2.0.2-polarstar-20261213-121044`（同时打 `lightstar:2.0.2`；版本 `2.0.2`，commit `c5259dcd-local`）。中间镜像 `...-20261213-111613`、`...-113330`、`...-114040`、`...-115517` 与上一版 `...-20261213-103937` 均保留，后者用于回滚；`...-114040` 曾短暂部署（约 12 分钟），因构建快照恰好落在并行开发中的 Audit 页面「已加 import、静态文件尚未生成」的窗口，`polarstar.js` 的模块图缺 `polarstar-audit.js`，已由后续镜像取代，勿回滚到该镜像。`...-115517` 含 Audit 页但 owner 仍是「写节点 + 节点联邦回读」的旧方案，owner 依赖节点版本，已由 `...-121044`（owner 改 manager 本地账本）取代，同样不用于回滚。
- 本次范围：
  - **PolarStar guest 只读登录**：修复「guest 用户无法登录」根因（`/ui` 的 admin 门槛把 guest 302 回 `/ui/login`，而该 GET 是服务端登出会清掉会话）。新语义：manager 中间件与 `clusterAccessAllowed` 允许已认证 guest 的 GET/HEAD；写操作、`/api/user`、`/api/v1/token`、节点通用代理仍拒绝；控制台/WS 随后按「只限自己的客户机」放开（见 §11.10）；UI 侧隐藏 Users 页与全部写入口（只读 chip）。
  - **manager admin/guest 用户与 owner 管理**：PolarStar Users 页（账号创建/编辑/删除 + Access Tokens）+ `PUT /api/v1/cluster/instances/{id}/owner`；guest/environment 的列表与详情按 `owner == PolarStar 用户名` 过滤；**owner 是 manager 本地状态**（`<conf>/cluster/owners.json`，`{node,uuid,name,owner,updatedAt,updatedBy}`），manager 只对节点做一次 GET 确认客户机存在，不写节点、不读节点 owner，因此节点版本无关（node-250 未升级也可用）。
  - **PolarStar Audit 页**（同一批本地改动）：manager 本地审计（`/api/audit`、`/api/audit/meta`）管理员可读；guest 在侧栏不出现 Audit tab，直接访问 `#/audit` 回退到 Cluster，接口 403。
- owner 架构按评审调整为 **manager 本地账本**：最初实现把 owner 写进节点 `instances.json` 并通过节点 federation 回读，导致 owner 依赖 LightStar 节点版本/元数据；最终改为 `cluster/owners.json`（manager 唯一事实源），节点只被读一次做存在性校验，不再需要节点 owner 端点、节点 scope 轮换或节点升级。
- 备份与回滚：`/root/polarstar-deploy/20261213-111613/`、`.../113330/`、`.../114040/`、`.../115517/`、`.../121044/`（compose、env、nodes.json、auth.json、session 快照、owners.json、容器/镜像 inspect、`DEPLOY`）；源码构建目录 `/root/lightstar-build-20261213-{111613,113330,114040,115517,121044}/`。回滚：恢复 `.../20261213-111613/docker-compose.yml`（node 镜像指回 `...-103937`），`docker tag lightstar:2.0.2-polarstar-20261213-103937 lightstar:2.0.2`，再 `docker compose -f docker-compose.yml -f docker-compose.polarstar.yml up -d --force-recreate lightstar polarstar`。
- 实测（最终镜像）：
  - 两容器 `healthy`；`https://100.100.5.254:10010|10011/api/health` 均 200，`version=2.0.2`、`commit=c5259dcd-local`；`docker logs polarstar`：`cluster probe node-250/node-254 recovered`；
  - manager 管理员登录 + Users 页正常；通过 `POST /api/user` 创建 guest → guest 登录 301 → `/ui` 200（`role="guest"`、无 Users tab）→ 无归属时实例列表 0 条 → `DELETE /api/user/{name}` 后该账号登录返回 “Invalid username or password”；
  - owner 指派（manager 本地账本）：管理员对**未升级的 node-250** `PUT /api/v1/cluster/instances/{id}/owner?node=node-250` → 200，`cluster/owners.json` 落盘 `{node,uuid,name,owner,updatedAt,updatedBy}`，聚合列表立即显示 owner；该节点日志无 owner 写请求（只被 GET 一次）；同一路径在 node-254 也 200；manager `restart` 后 owners.json 保留、owner 视图不变；
  - guest 过滤：guest 只看到被指派的客户机（node-250 的旧节点同样生效，证明 owner 不依赖节点版本）；自己的 detail/usage 200（含旧 node-250），他人 404；
  - admin `/api/audit`、`/api/audit/meta` 200（Audit 页），guest 同接口 403 且侧栏无 Audit tab；
  - guest 写与管理员面：`POST /api/v1/nodes`、`PUT .../owner`、`GET /api/user`、`GET /api/v1/token`、`GET /ui/console` 均 403，且 `/ui/console` 之后会话仍有效（不再被清）；
  - 清理：临时验证账号 `polar-verify-admin`/`polar-verify-guest`（及临时创建的 guest2）已从 manager `auth.json` 删除，临时会话已登出/过滤；`admin`/`daniel` 账号与既有会话未被修改，测试 owner 全部清空（`owners.json` 为 `[]`），未创建 manager token。清理临时会话时曾因脚本写坏 `session.json` 导致 manager 短暂重启失败，已用本批部署备份恢复并核对 admin 会话未受影响。
- 兼容：owner 写/过滤不依赖节点版本，本批在未升级的 `node-250` 上同样实测可用；guest 只读登录/浏览同样不依赖节点侧变更。`node-250` 仍缺的是与 owner 无关的旧版联邦能力（由后续 250 升级单独处理）。
- 已知边界：guest 只读可见范围仍是集群级；owner 过滤只覆盖 guest/environment，网络/存储/模板/镜像等无 owner 概念的聚合资源仍全量可见。多租户隔离仍待 P2 授权快照/身份断言。

### 11.10 2026-12-13 第三批补充：guest console/SSH（仅限自己的客户机）

- 镜像：`lightstar:2.0.2-polarstar-20261213-124448`（同时打 `lightstar:2.0.2`，版本 `2.0.2`，commit `c5259dcd-local`）；上一版 `...-121044` 保留，回滚可用。
- 变更：
  - manager guest 账号可对自己的客户机使用 **noVNC console** 与 **WebSSH**：`/ui/console` 与 WS 代理（`/api/v1/nodes/{node}/proxy/ext/ws/graphics`、`.../ws/proxy/{target}`）不再仅限 admin；
  - 授权只读 manager 本地账本：graphics 按 `node + id` 查 `owner == 用户名`；SSH 页面只携带 `host:port`，manager 用该账号所有已归属客户机的 SSH bundle 反查匹配（避免 guest 借 SSH 目标连到别人的机器）；
  - UI：guest 的客户机详情页只显示 console/SSH 两个按钮；开关机/重置/删除/owner 变更仍只对 writer 显示并由后端拒绝；
  - 节点侧无需任何改动（节点仍用 service token 鉴权，manager 负责按 owner 收口）。
- 实测（最终镜像，node-250/node-254 均在线）：
  - 临时 guest 被指派 `node-254` 一台运行中的客户机后：`GET /ui/console?node=node-254&id=<uuid>` → 200；未归属的客户机同请求 → 403；
  - WS graphics（guest cookie）→ `101` 且首帧 `RFB 003.008`；WS SSH（guest cookie，target 为该客户机 SSH bundle 的 `ip:22`）→ `101` 且首帧为 `SSH-2.0-OpenSSH_9.9`（SSHy `base64` 子协议）；
  - 负向：guest 打开别人客户机的 graphics/SSH → `101` 后立即收到 close frame（无数据），manager 日志 `ClusterWS.proxy denied ... guest not assigned`；
  - admin 回归：同一个别人客户机 graphics → `RFB 003.008`，未受限制；
  - guest 的客户机详情页实测只有 console/ssh 两个动作按钮，无开关机/删除/owner。
- 清理：测试 owner 已清空（保留此前管理端创建的 `daniel` 的两条 owner 记录）；临时验证账号从 manager `auth.json` 删除；未创建 token。
- 部署记录：`/root/polarstar-deploy/20261213-124448/`（compose、env、nodes.json、auth.json、session.json、owners.json、容器/镜像 inspect、`DEPLOY`）；回滚：恢复同目录 `docker-compose.yml`（node 镜像 121044）并 `docker tag lightstar:2.0.2-polarstar-20261213-121044 lightstar:2.0.2`，再 force-recreate 两容器。

### 11.11 2026-12-13 节点升级：254/250 → 130913（启动日志显示 node-id）

- 镜像：`lightstar:2.0.2-polarstar-20261213-130913`（同时打 `lightstar:2.0.2`；版本 `2.0.2`，commit `c5259dcd-local`）。254 镜像 id `d516398faeff…`；250 通过 `docker save … | gzip -1 | ssh 250 'gunzip | docker load'` 从 254 同步同一构建（本地 id `adfc1d6f71df…`，Created/架构/配置一致）。
- 启动日志：`pkg/service/cluster.go` 在加载集群注册表后输出 `Cluster.Load local node id <nodeId>`，节点与独立管理面启动时各一行；运维可直接 `docker logs lightstar | grep 'local node id'` 取 nodeId 用于 PolarStar 登记，nodeId 本身仍持久化在 `<conf>/cluster/node-id`。
- 升级：254 由 `...-124448` 升到 `...-130913`（node + polarstar 两容器）；250 由 `...-102718` 经 `...-124448`（中间）升到 `...-130913`（`/opt/lightstar/docker-compose.autotest.yml` 固定镜像 tag，`LIGHTSTAR_CLUSTER_LISTEN=off`，证书目录不变，容器 healthy）。
- 验证：250 `https://100.100.5.250:10010/api/health` 200（`version=2.0.2`、`commit=c5259dcd-local`）；启动日志 `Cluster.Load local node id nid-8a8d96999f29e131` 与 `cluster/node-id` 一致（nodeId 未变）；254 node/manager 同为 `...-130913`，启动日志输出 `nid-2403b84f9fbe4891`，manager `cluster probe node-250 recovered`，10010/10011 health 200；升级后无 degraded/unreachable 探测日志。
- 备份与回滚：250 `/root/lightstar-upgrade-20261213-124448/`（102718 基线）与 `/root/lightstar-upgrade-20261213-130913/`（compose 备份、container-before/after、`DEPLOY`）；254 `/root/polarstar-deploy/20261213-130913/`。250 回滚：恢复 `docker-compose.autotest.yml.bak`（指回 `...-102718`）后 `docker compose -f docker-compose.yml -f docker-compose.autotest.yml up -d --force-recreate lightstar`。

### 11.12 2026-12-13 第四批升级记录（Catalog 跨节点同步）

- 镜像与节点：`lightstar:2.0.2-polarstar-20261213-130913`（同时打 `lightstar:2.0.2`，版本 `2.0.2`，commit `c5259dcd-local`）。254（node+manager）由本批升级；250 由并行部署升级到同一 tag（见 §11.11），因此 250/254 均具备本批新增端点。
- 新功能：**Catalog 跨节点同步**（`POST /api/v1/cluster/catalog/sync`，202 + `ct-` 任务；接口后来更名为 `/catalog/copy`，见 §11.16）。manager 读取源节点 automation API，把 deploy key / image / template 复制到目标节点：
  - 只补目标节点缺失的同名资源，重复执行返回 skipped，不覆盖/不删除；
  - 固定顺序 `secrets → images → templates`；image 走字节流（源节点 `GET /api/v1/node/images/{name}/data` → 目标节点 `POST /api/v1/image/upload`），deploy key 通过 `GET /api/v1/secret/{name}/private-key` 与 `POST /api/v1/secret/import`（均需 `secret:rw`）保留同一密钥对；
  - 目标 datastore 可选：留空时优先同名 datastore，否则第一个可用；目标节点处于 disabled/quarantine/maintenance/legacy_basic 时直接拒绝；`datastore=不存在的名字` → 422 `invalid_datastore`；
  - UI：Catalog 页头 writer-only Sync 按钮，弹窗选择 source/target/资源/datastore，轮询任务显示进度、逐项结果（created/skipped/failed）与汇总；guest 不显示、不请求。
- 真实跨节点 E2E（250/254，均 `...-130913`）：
  - `node-254 → node-250`（names 过滤 secrets/images/templates）：任务 `done`、progress 100，items 三条均 `created`；目标 250 上 deploy key 的 `fingerprint` 与源一致、**私钥 PEM 逐字节一致**；image 的 `sha256/size/format` 与源一致；template 的 image/cpu/mem 一致；
  - 反向 `node-250 → node-254`：在 250 新建 deploy key 后同步到 254，`created`，两侧 fingerprint 一致；
  - 幂等/错误路径：另一组全量同步（临时第二节点）第二次执行 `created=0 / skipped=8 / failed=0`；`source==target` → 409 `source_equals_target`；
  - 验证用的 `sync-real*`/`sync-rev*` 资源已在 250/254 全部删除（image purge 同时删文件），临时 manager 管理员账号删除，`admin`/`daniel` 的 hash 未变，未创建 token；两容器 healthy、probe `node-250/node-254 recovered`。
- 版本要求：同步需要源与目标节点都运行含本批端点的版本；任一旧节点会在逐项结果中返回 `capability_missing`（image/template 在旧节点可能部分可用，deploy key 需要 `secret/import`）。
- 备份/回滚：254 `/root/polarstar-deploy/20261213-130913/`；250 备份见 §11.11（`/root/lightstar-upgrade-20261213-130913/`）。回滚到 `...-20261213-124448`（guest console/SSH 版本）或 `...-103937`，按既有 compose 步骤 force-recreate。

### 11.13 2026-12-13 第四批补充：Catalog 行 Actions（下载/删除）

- 镜像：`lightstar:2.0.2-polarstar-20261213-135119`（同时打 `lightstar:2.0.2`）；只升级了 254（node+manager）。250 仍是 `...-130913`：本轮只改 manager Dashboard 的静态前端，250 作为纯节点无需跟随（其节点 Dashboard 不加载 Catalog 页面）。
- 功能：PolarStar Catalog 的 templates/images/deploy keys 三个 tab 增加 **Actions** 列（writer 才渲染，guest 无列无菜单）：
  - images：Download（经 manager 代理流式下载 `node/images/{name}/data` 原文件）、Delete；
  - deploy keys：Download public key（`secret/{name}/public-key`，附件名 `{name}.pub`）、Delete；
  - templates：Delete；
  - Delete 先普通删除；遇到节点返回 409 `in_use`/`protected` 时在同一弹窗二次确认 “Force remove”，确认后带 `?force=true` 重试；成功刷新当前 tab 与侧栏统计，其他错误在弹窗内显示服务端 `error.message`；
  - 顺带修复 Bootstrap modal 在 hide 过渡期间忽略 `show()` 的竞态（连续快速点击不同行的 Delete 时第二个确认框不弹）。
- 后端未改动：全部走 manager 既有节点通用代理（admin/cluster token 可写，guest 403）与节点既有 catalog/secret 接口。
- 实测：
  - headless Chrome 浏览器套件 `tests/dashboard-polarstar.mjs` 131 项全 PASS（含三 tab actions、下载 href、无 force→force 两次 DELETE 的路径/query、成功后重新拉列表、guest 无 Actions 且不发 `/proxy/` 请求），连跑 3 次 browserErrors=0；
  - live 254：manager 提供的静态文件包含 actions 代码与 i18n 键；用临时管理员经代理创建 deploy key → 下载公钥（200 attachment）→ 删除（200）；对受保护模板 `2n` 删除返回 409 `in_use`（与 UI 的强制删除分支一致）；临时账号已清理，`admin`/`daniel` 未动。
- 已知边界：image 的强制删除沿用节点语义（只带 `force`，不带 `purge`），datastore 文件保留；如产品要求“删记录+删文件”，需再加 purge（节点接口支持）。
- 备份/回滚：`/root/polarstar-deploy/20261213-135119/`（升级前 compose/env/nodes/auth/session/owners 与容器、镜像 inspect）；回滚到 `...-130913`。

### 11.14 2026-12-13 第四批补充：Catalog 详情与新建（image/template/deploy key）

- 镜像：`lightstar:2.0.2-polarstar-20261213-141319`（同时打 `lightstar:2.0.2`）；升级 254（node+manager）。250 仍为 `...-130913`（纯节点，无需跟随）。
- 功能（PolarStar Catalog，writer 才显示新建入口；guest 只读可查看详情）：
  - **Detail**：templates/images/secrets 行资源名可点击，打开只读详情弹窗（image：datastore/file/format/size/sha256/osFamily/defaultUser/createdAt；template：version/image/osFamily/defaultUser/cpu/mem/minDisk/protected/interfaces/createdAt；deploy key：type/fingerprint/publicKey/createdAt）。writer 在详情内可直接 Download/Delete（复用行 Actions 的下载与 force 删除流程），guest 无这些按钮。
  - **Add image**：选择节点 → datastore（只列 running）→ 两种模式：上传本地文件（multipart 到节点 `image/upload`）或登记节点 datastore 已有文件（JSON `image`）；成功刷新 images tab。
  - **Add template**：选择节点与镜像（镜像下拉来自该节点），name/version/image/osFamily/defaultUser/cpu/mem/minDisk/bridge → 节点 `template` 创建（interfaces 默认 virbr0/virtio），空镜像列表时禁用并提示。
  - **Add deploy key**：选择节点 → 生成 deploy key 或导入公钥；成功后展示 publicKey+fingerprint，可 Copy/Download（Blob），关闭刷新 secrets tab。
  - 既有行 Actions（下载/删除/force）与跨节点 Sync 保持不变。
- 后端：无新 API，全部走 manager 节点通用代理；仅调整代理客户端选择——`POST /api/v1/image`、`/api/v1/image/upload`、`/api/v1/image/download` 改用无 response-header 超时的 long client，避免大镜像上传/登记被原 60s 头超时截断（`cluster_proxy.go: proxyLongWrite`）。
- 实测：
  - 浏览器套件 154 项全 PASS（含三 tab Add、upload/register 两种模式 payload、template JSON+interfaces、deploy key 生成/导入与结果 Copy、详情字段、guest 无 Add/无下载删除），连跑 4 次 `browserErrors=0`；
  - live 254：manager 静态文件含新增 UI 与 i18n；经代理 GET datastore 列表（datastore@01 running）与节点镜像列表（jammy）；Add template 201；Add deploy key 201 + 公钥下载 200；Add image 上传 1MiB multipart 201（sha256 一致）、登记已有文件 201；对应 force delete/purge 清理成功、datastore 文件删除；临时管理员已清理，`admin`/`daniel` 未动。
- 已知边界：上传无进度条（大文件期间弹窗按钮禁用）；详情数据来自打开时的列表快照，强一致需再取单资源；图片行 Actions 的强制删除仍不带 `purge`（详情/新增流程的测试清理用的是 API purge）。
- 备份/回滚：`/root/polarstar-deploy/20261213-141319/`；回滚到 `...-135119`。

### 11.15 2026-12-13 第四批补充：Catalog 子导航与表格左对齐

- 镜像：`lightstar:2.0.2-polarstar-20261213-142529`（同时打 `lightstar:2.0.2`）；升级 254（node+manager）。250 不变（纯节点，不加载 manager 的 Catalog 页面）。
- 问题：Catalog 的 tab 子导航放在 `.card-body` 内，而通用 `.devices-subnav` 自带 `padding: 0 1rem`（用于它直接挂在卡片下时的 gutter），导致 tab 条比下方 `.card-body-tbl` 表格向右偏 16px（1440 宽实测：tab 左缘 267 / 表格左缘 251）。
- 修复：在 `main.css` 增加仅作用于 Catalog 的规则 `#catalog-page-card .devices-subnav { padding-left: 0; padding-right: 0; }`；修复后 tab 左缘 251 与表格左缘 251 对齐，其他页面（Automation/Users 等仍直接挂在卡片下）不受影响。
- 验证：本地 headless Chrome 用 `getBoundingClientRect` 对修复前后取数（267→251），截图核对 tab 条、表格边框左缘一致；`tests/dashboard-polarstar.mjs` 154 项全 PASS（无回归）。254 部署后容器 healthy、10010/10011 health 200、probe node-250/node-254 recovered，容器内静态 CSS 已包含该规则。
- 备份/回滚：`/root/polarstar-deploy/20261213-142529/`；回滚到 `...-141319`。

### 11.16 Catalog 分发：逐条触发 + 接口更名为 copy（代码；部署见 §11.17）

- 产品反馈两点：① 该能力应是每个 item 上的动作，而不是页头的统一入口；② 命名上"同步"容易被理解成持续对账，界面改叫 **Distribute / 分发**，后端接口由 `/catalog/sync` 更名为 `/catalog/copy`。
- 前端（`pkg/http/static/js/container/polarstar-catalog.js`、`js/api/clusterapi.js`）：
  - 移除 Catalog 页头 writer-only 的 Sync 按钮和弹窗里的 source/资源勾选；入口改到三张表的**行 Actions**（`data-action=distribute`）与**详情弹窗**的 Distribute 按钮（均只对 writer 渲染，guest 既无按钮也无弹窗）；
  - 弹窗固定源节点为该行所属节点，只允许选择目标节点（排除源）；deploy key 不显示 datastore 字段，image/template 可指定目标 datastore；
  - 请求只带该条目：`resources:["secrets"]` / `["images"]` 加 `names:{secrets|images:[name]}`；模板额外带上它引用的镜像（`resources:["images","templates"]`、`names.images:[image]`），manager 仍按 `secrets → images → templates` 执行，镜像在目标已存在时记为 skipped，弹窗显式提示这一点；
  - 进度条/逐项结果/created-skipped-failed 汇总沿用原弹窗；关闭后仍刷新当前 tab 与侧栏计数；`ClusterApi.copyCatalog` 改打 `/cluster/catalog/copy`。
- 后端：`pkg/http/api/cluster.go` 路由改为 `POST /api/v1/cluster/catalog/copy`（`Cluster.CatalogCopy`，旧 `/catalog/sync` 不再保留）；实现移到 `cluster_catalog_copy.go`，`catalogCopy*` 系列重命名，任务 op 改为 `cluster.catalog.copy`；`names` 过滤语义不变（空数组=全量，逐条分发只填一个名字）。
- i18n：`sync*` 词条全部改为 `distribute*`（`distribute` / `distribute image|template|deploy key` / `distribute item description` / `distribute template dependency` / `distribute select target` / `distribute wait nodes` / `distribute in progress|result` / `distribute stage *`），英文入口文案 Distribute、中文「分发」。
- 验证：`go test -mod=vendor ./pkg/http/api/` 通过；`tests/dashboard-polarstar.mjs` 全 PASS（逐条 payload 断言、模板带镜像的 payload、422 回填、guest 无 Actions/无弹窗），`browserErrors=0`。
- 部署：manager 静态前端 + 一个新端点，需重建并升级 manager 镜像；纯节点无需跟随。

### 11.17 2026-12-14 升级记录：254 → `...-20261214-024415`（Catalog 分发）

- 主机：254（`100.100.5.254`，同时跑节点 10010 与管理面 10011）。250（`...-20261213-130913`，纯节点，不加载 Catalog 页面）本批不跟随。
- 镜像：`lightstar:2.0.2-polarstar-20261214-024415`（同时打 `lightstar:2.0.2`；版本 `2.0.2`，commit `4ef70273-local`，含工作区 §11.16 的未提交改动）。上一镜像 `...-20261213-142529` 保留回滚。
- 部署：源码 rsync 到 `/root/lightstar-build-20261214-024415/`，用 `sed "/^# syntax=/d" docker/Dockerfile > Dockerfile.deploy` 构建（`--build-arg COMMIT=4ef70273-local`）；`docker tag ... lightstar:2.0.2`；把 `/opt/lightstar/docker-compose.yml` 的节点镜像指到新 tag 后 `docker compose -f docker-compose.yml -f docker-compose.polarstar.yml up -d --force-recreate lightstar polarstar`。配置未改动（`POLARSTAR_INSECURE=0`、`/opt/lightstar/cert`、`auth.json`/`session.json`/`nodes.json`/`owners.json` 原样）。
- 验证（254 实测）：
  - 两容器 `healthy`；`https://127.0.0.1:10010/api/health` 与 `:10011/api/health` 均 200；manager 日志 `cluster probe node-250 recovered` / `cluster probe node-254 recovered`；
  - 镜像内 `/usr/bin/polarstar` 含 `catalog/copy` 路由（1 处），**不含** `catalog/sync`（0 处），内嵌 `commit=4ef70273-local`、`version=2.0.2`；
  - 10011 提供的 `/static/js/container/polarstar-catalog.js` 含 150 处 `distribute`，`/static/js/api/clusterapi.js` 指向 `/cluster/catalog/copy`，`i18n/en-US.json` 含 `distribute stage done`；`/ui/login` 200；
  - 未授权 `POST /api/v1/cluster/catalog/{copy,sync,nope}` 均返回 401——`/cluster/*` 前缀先鉴权再路由，因此这一步不能区分新旧路由；线上未做带管理员凭据的功能调用，逐条 payload/guest 隔离由本机 mock 的浏览器套件覆盖（203 项 PASS，`browserErrors=0`）。
- 备份/回滚：`/root/polarstar-deploy/20261214-024415/`（升级前 `docker-compose.yml`(节点镜像 142529)、`docker-compose.polarstar.yml`、`env`、`auth.json`、`session.json`、`nodes.json`、`owners.json`、`containers-before.json`、`images-before.json`、`DEPLOY`）。回滚：恢复该目录 `docker-compose.yml`，`docker tag lightstar:2.0.2-polarstar-20261213-142529 lightstar:2.0.2`，再 `docker compose -f docker-compose.yml -f docker-compose.polarstar.yml up -d --force-recreate lightstar polarstar`。
- 已知边界：旧路径 `/api/v1/cluster/catalog/sync` 不再提供，外部脚本需改到 `/catalog/copy`；`docker compose` 重启瞬间 10010/10011 各中断数秒（VM 不受影响）。

### 11.18 2026-12-14 升级记录：254 → `...-20261214-034358`（卷日期/搜索 + 监控卡片）

- 主机：254（`100.100.5.254`，节点 10010 + 管理面 10011）。250 仍是 `...-20261213-130913`，本批不跟随。
- 镜像：`lightstar:2.0.2-polarstar-20261214-034358`（id `2b47ea573912`，同时打 `lightstar:2.0.2`；版本 `2.0.2`，commit `0d56cd0e`，工作区干净且已推送到 `origin/master`）。上一镜像 `...-20261214-024415`（id `baefb452e7bf`）保留回滚。
- 内容（§11.16 之后的三块改动，一条提交 `0d56cd0e`）：
  - Catalog 分发：同步改为行内逐条 Distribute，接口 `/api/v1/cluster/catalog/copy`（任务 op `cluster.catalog.copy`），旧的 `/catalog/sync` 已删除；
  - 存储卷：列表新增 **Modified at**（节点对卷路径 `stat` 取 mtime，RFC3339 输出、前端按浏览器时区显示），路径栏新增搜索（名称/类型/渲染日期/原始时间戳，过滤清空批量选择，进入目录重置过滤）；
  - 监控：Usage trend / Traffic 变成与 Bridge 同款的可点击卡片（内嵌 sparkline），点击打开放大弹窗——完整坐标轴、hover 值、`1h/6h/24h` 切换；stats 接口接受 `?range=`（1h 30s 原始、6h 1min、24h 5min 聚合），datastore 采样保留期扩到 24h，非法 `range` 返回 422 `invalid_range`；manager 校验后透传给节点。顺带修掉 `.modal-lg` 把放大图表压到 400px 宽的问题（`modal.css` 为 `.gu-zoom-dialog` 放开到 `min(94vw,1160px)`，旧版 dashboard 的放大弹窗同时受益）。
- 部署：rsync 到 `/root/lightstar-build-20261214-034358/`，`sed "/^# syntax=/d" docker/Dockerfile > Dockerfile.deploy` 构建（`--build-arg COMMIT=0d56cd0e`）；`docker tag ... lightstar:2.0.2`；compose 节点镜像指到新 tag 后 `docker compose -f docker-compose.yml -f docker-compose.polarstar.yml up -d --force-recreate lightstar polarstar`。配置未改动。
- 验证：两容器 healthy；`10010`/`10011` `/api/health` 与 `/ui/login` 均 200；`cluster probe node-250/node-254 recovered`；镜像内静态含 `distribute`（150 处）、`widget/common/metriczoom.js`、i18n 的 `filter volumes`/`modified at`/`click to enlarge`/`time range`；`/usr/bin/polarstar` 含 `invalid_range` 与 `catalog/copy`，内嵌 `commit=0d56cd0e`。
- 备份/回滚：`/root/polarstar-deploy/20261214-034358/`（升级前 compose/env/nodes/auth/session/owners、容器与镜像 inspect、`DEPLOY`）；回滚：恢复该目录 `docker-compose.yml`（节点镜像 024415），`docker tag lightstar:2.0.2-polarstar-20261214-024415 lightstar:2.0.2`，再 force-recreate 两容器。
- 已知边界：节点 250 仍是旧版本，`?range=` 会被忽略并回 1h 数据（弹窗选 6h/24h 只拿到 1h 曲线，按钮状态与实际窗口不一致）；要让 250 的长周期真实生效需同步升级。线上仍未用管理员凭据做功能冒烟，交互由本机 mock 的 214 项浏览器断言覆盖。

### 11.19 2026-12-14 升级记录：250 → `...-20261214-034358`（节点跟随 254）

- 主机：250（`100.100.5.250`，`k8s-3`，只有节点 10010，管理面在 254）。本批把 §11.18 的同一构建同步到节点侧。
- 镜像：`lightstar:2.0.2-polarstar-20261214-034358`（250 本地 id `6fe340c46568`；版本 `2.0.2`，commit `0d56cd0e`）。上一镜像 `...-20261213-130913`（id `adfc1d6f71df`）保留回滚。
- 传输：`docker save lightstar:2.0.2-polarstar-20261214-034358 | gzip -1 | ssh 250 'gunzip | docker load'`（254 → 250 直连，无需落地中转文件）。
- 部署：`/opt/lightstar/docker-compose.autotest.yml` 的 `image` 指到新 tag 后 `docker compose -f docker-compose.yml -f docker-compose.autotest.yml up -d --force-recreate lightstar`；`lightstar-libvirtd` 与其数据卷未动，`LIGHTSTAR_CLUSTER_LISTEN=off` 的 override 保持原样。
- 验证：
  - `lightstar` 容器 `healthy`（libvirtd 容器仍 Up 10 days）；`https://127.0.0.1:10010/api/health` 与从 254 发起的 `https://100.100.5.250:10010/api/health` 均 200；
  - 启动日志：`2.0.2 2026-12-14T03:44:06+0000 0d56cd0e`、`Server.Start https://0.0.0.0:10010`，节点 ID `nid-8a8d96999f29e131` 未变；
  - 节点二进制含 `invalid_range`，静态 i18n 含 `filter volumes` —— 即 §11.18 的 `?range=` 与卷日期/搜索在节点侧生效；
  - manager（254）日志此前已有 `cluster probe node-250 recovered`，升级后 254 → 250 的 HTTPS 健康检查 200。
- 备份/回滚：`/root/lightstar-upgrade-20261214-034623/`（升级前 `docker-compose.yml`、`docker-compose.autotest.yml`、容器/镜像 inspect、`DEPLOY`；该主机无 `.env`）。回滚：恢复该目录 `docker-compose.autotest.yml`（镜像指回 130913），再 `docker compose -f docker-compose.yml -f docker-compose.autotest.yml up -d --force-recreate lightstar`（旧镜像仍在本机）。
- 结果：254/250 现为同一 `0d56cd0e` 构建，Catalog 分发与两端监控弹窗的 1h/6h/24h 都拿得到真实窗口；§11.18 里"250 只回 1h"的边界解除。

### 11.20 2026-12-14 升级记录：254 管理面 → `...-20261214-054239`（Catalog 新建入口换行）

- 主机：254 的**管理面容器**（10011）；节点容器 `lightstar` 未动。
- 镜像：`lightstar:2.0.2-polarstar-20261214-054239`（id `fd3d44296cc2`，同时打 `lightstar:2.0.2`；版本 `2.0.2`，commit `cfae2db2`）。上一管理面镜像 `...-20261214-034358`（id `2b47ea573912`）保留回滚。
- 内容：Catalog 页的新建入口（Add template / Add image / Add deploy key）从页头移到搜索框与 Refresh 同一行的右侧（之前因 `.card-header .page-head{width:100%}` 被挤到标题下一行）；纯 manager 静态改动。
- 部署（只动管理面）：`docker tag lightstar:2.0.2-polarstar-20261214-054239 lightstar:2.0.2`，`docker compose -f docker-compose.yml -f docker-compose.polarstar.yml up -d --force-recreate polarstar`——节点容器保持 `...-034358`（Up 2h+），VM/网络/存储不受影响。
- 验证：`polarstar` healthy；10011 `/api/health` 与 `/ui/login` 200；10010 `/api/health` 200；manager 日志 `cluster probe node-250/node-254 recovered`（05:43:57）；线上 `/static/js/container/polarstar-catalog.js` 里 `id="catalog-add"` 只剩一处且带 `... flex-shrink-0 ml-2`（工具栏行）；镜像内嵌 `cfae2db2`。
- 备份/回滚：`/root/polarstar-deploy/20261214-054239/`（升级前 compose/env/conf、polarstar 容器 inspect、`lightstar:2.0.2` 镜像 inspect、`DEPLOY`）。回滚：`docker tag lightstar:2.0.2-polarstar-20261214-034358 lightstar:2.0.2`，再 `docker compose -f docker-compose.yml -f docker-compose.polarstar.yml up -d --force-recreate polarstar`。
- 说明：管理面与节点容器现在指向不同 tag（`...-054239` / `...-034358`），两者代码只差这一处静态改动，节点侧页面不加载 Catalog，无需跟随；下次节点升级会自动对齐。

### 11.21 2026-12-14 升级记录：254 管理面 → `...-20261214-055704`（Catalog 多选批量操作）

- 主机：254 的**管理面容器**（10011）；节点容器 `lightstar` 未动。
- 镜像：`lightstar:2.0.2-polarstar-20261214-055704`（id `cd2101b45598`，同时打 `lightstar:2.0.2`；版本 `2.0.2`，commit `7098e580`）。上一管理面镜像 `...-20261214-054239`（id `fd3d44296cc2`）保留回滚。
- 内容：Catalog 四个页签（实例模板/镜像库/部署密钥/任务中心）支持多选批量操作——模板分发/删除，镜像下载/分发/删除，部署密钥下载公钥/分发/删除，任务删除已结束记录；批量分发按源节点分组，模板携带镜像；批量删除一次确认，`in_use`/`protected` 走一次强制确认；筛选、切换页签与刷新清空选择。纯 manager 静态改动，见提交 `7098e580`。
- 构建：为避免工作区里并行开发的其他 Go 改动进入镜像，构建源用 `git archive HEAD`（该提交只含本次功能）导出到 `/root/lightstar-build-20261214-055704/`；`sed "/^# syntax=/d" docker/Dockerfile > Dockerfile.deploy`，`docker build --build-arg COMMIT=7098e580 --build-arg DATE=2026-12-14T05:57:25+0000`。镜像内 `polarstar-catalog.js` 与工作区文件 sha256 一致（`dfd44bb82058…`），i18n 含 `distribute template batch dependency`。
- 部署（只动管理面）：`docker tag lightstar:2.0.2-polarstar-20261214-055704 lightstar:2.0.2`，`docker compose -f docker-compose.yml -f docker-compose.polarstar.yml up -d --force-recreate polarstar`；节点容器保持 `...-034358`（Up 2h+），VM/网络/存储不受影响。
- 验证：`polarstar` healthy（镜像 id `cd2101b45598`）；10011 `/api/health` 返回 `2.0.2`/`7098e580` 且 `/ui/login` 200；10010 `/api/health` 200；manager 日志 `cluster probe node-250/node-254 recovered`（05:58:14/15）；线上 `GET /static/js/container/polarstar-catalog.js` 的 sha256 与本机一致，并含 `catalog-batch-bar`。
- 备份/回滚：`/root/polarstar-deploy/20261214-055704/`（升级前 `docker-compose.yml`、`docker-compose.polarstar.yml`、`env`、`auth.json`、`session.json`、`nodes.json`、`owners.json`、`environments.json`、`cluster.key`、容器与镜像 inspect）。回滚：`docker tag lightstar:2.0.2-polarstar-20261214-054239 lightstar:2.0.2`，再 `docker compose -f docker-compose.yml -f docker-compose.polarstar.yml up -d --force-recreate polarstar`。
- 说明：节点仍为 `...-034358`；本次只改管理面静态资源，节点不加载 Catalog，无需跟随。线上未用管理员凭据做交互冒烟，批量交互由 `tests/dashboard-polarstar.mjs`（含新增批次用例）覆盖。

### 11.22 2026-12-14 修复记录：Catalog 任务批量删除 403（254/250 节点 → `...-20261214-060205`）

- 现象：Catalog → 任务中心批量删除 11 条已结束任务，全部失败，提示 `0 succeeded, 11 failed: t-376e9a430fd96aea: node rejected the service token`。
- 根因：任务批量删除通过管理面节点代理 `DELETE /api/v1/nodes/{node}/proxy/api/v1/task/{id}`，代理换用节点的 service token；该 token 的 scope 是 `node:*` 联邦集合（含 `node:instances:rw`），而节点 `TaskDelete` 只接受节点本地 `instance:rw`，于是节点返回 403，代理统一折叠为 `node_auth`/“node rejected the service token”。11 条任务全部在 250（254 节点 `tasks.json` 为空），因此两台节点都需要更新。
- 修复：提交 `af0b7b83`，`DELETE /api/v1/task/{id}` 同时接受 `instance:rw` 或 `node:instances:rw`；owner 检查保持不变。新增 token 用例覆盖两种 scope，并保留仅 `node:instances:r` 时 403。无需轮换现有 service token。
- 镜像：`lightstar:2.0.2-polarstar-20261214-060205`（254 id `6392d822977e`；250 经 `docker save | gzip -1 | ssh 250 'gunzip | docker load'`，本地 id `7e30a051cb4a`；版本 `2.0.2`，commit `af0b7b83`）。上一镜像 `...-034358`（254 id `2b47ea573912`，250 id `6fe340c46568`）保留回滚；管理面仍是 `...-055704`/`7098e580`，未重启。
- 构建基线：`af0b7b83` 的父提交是 `0a30e402`（过期客户机回收/失败批次回滚），因此该镜像也包含 TTL/janitor 能力；升级前两端 `instances.json` 都没有 `expiresAt`，janitor 不会回收任何现有客户机。管理面仍停在 `7098e580`，不包含这批 TTL 代码。
- 部署：
  - 254：干净 `git archive HEAD`（`af0b7b83`）到 `/root/lightstar-build-20261214-060205/` 构建，`/opt/lightstar/docker-compose.yml` 的节点 image 指到新 tag 后 `docker compose -f docker-compose.yml -f docker-compose.polarstar.yml up -d --force-recreate lightstar`；
  - 250：`/opt/lightstar/docker-compose.autotest.yml` 的 image 指到新 tag 后 `docker compose -f docker-compose.yml -f docker-compose.autotest.yml up -d --force-recreate lightstar`；`lightstar-libvirtd` 未动。
- 验证：两节点容器 healthy；10010 `/api/health` 均返回 `2.0.2`/`af0b7b83`；254 的 `dpdk-es9.01`、`ub24.2` 与 250 的 `ub01` 在升级前后都保持 `running`；管理面 10011 `/api/health` 仍为 `7098e580`，254 → 250 的 HTTPS 健康检查 200；`GOCACHE=$PWD/.gocache go test -mod=vendor -run 'TestV1TaskDelete|TestTaskDelete' ./pkg/http/api` 通过。
- 备份/回滚：254/250 各 `/root/lightstar-upgrade-20261214-060205/`（升级前 compose、容器/镜像 inspect、`virsh-before.txt`）。回滚：compose 的节点 image 指回 `...-20261214-034358`，再 `docker compose ... up -d --force-recreate lightstar`（旧镜像仍在两端本机）。
- 待办：管理面代理的错误信息仍会把 403 折叠为“node rejected the service token”，后续可考虑透出节点错误详情。任务记录在 11.23 升级后已清空（见下）。

### 11.23 2026-12-14 全量升级：254（管理面+节点）与 250（节点）→ `...-20261214-060727`

- 主机：254（`100.100.5.254`，管理面 10011 + 节点 10010）、250（`100.100.5.250`，节点 10010；`lightstar-libvirtd` 未动）。
- 镜像：`lightstar:2.0.2-polarstar-20261214-060727`（254 id `f4d93b25e862`；250 经 `docker save | gzip -1 | ssh 250 'gunzip | docker load'`，本地 id `a1daaf591dbc`；版本 `2.0.2`，commit `b91ed23d`）。上一管理面 `...-055704`/`7098e580`、上一节点 `...-060205`/`af0b7b83` 均保留回滚。
- 内容（截至 `b91ed23d` 的全部已提交代码）：客户机生命周期与 v1 电源动作、TTL/renew/gc 与 janitor 回收、失败批次回滚、Catalog 四页签多选批量操作（`7098e580`）、任务删除接受 `node:instances:rw`（`af0b7b83`），以及此前的挂起/恢复、Catalog 分发与监控窗口等。
- 构建：用 `git archive HEAD`（`b91ed23d`）导出到 `/root/lightstar-build-20261214-060727/`，`sed "/^# syntax=/d" docker/Dockerfile > Dockerfile.deploy`，`docker build --build-arg COMMIT=b91ed23d`；工作区里尚未提交的后续 Catalog 改动没有进入镜像。
- 部署：
  - 254：节点 compose 的 image 指到新 tag，`docker tag ... lightstar:2.0.2`，`docker compose -f docker-compose.yml -f docker-compose.polarstar.yml up -d --force-recreate lightstar polarstar`；
  - 250：`/opt/lightstar/docker-compose.autotest.yml` 的 image 指到新 tag 后 `docker compose -f docker-compose.yml -f docker-compose.autotest.yml up -d --force-recreate lightstar`。
- 验证：254 的 `polarstar` 与 `lightstar`、250 的 `lightstar` 均 healthy；10011/10010 `/api/health` 都返回 `2.0.2`/`b91ed23d`；254 线上 `polarstar-catalog.js` sha256 `dfd44bb82058…`（与提交内文件一致，含 `catalog-batch-bar`）；254 的 `dpdk-es9.01`、`ub24.2` 与 250 的 `ub01` 升级前后都保持 `running`；manager 日志 `cluster probe node-250/node-254 recovered`（06:08:30/31），254 → 250 健康检查 200。
- 备份/回滚：254 `/root/polarstar-deploy/20261214-060727/`（管理面 conf/nodes/owners/environments/cluster.key、容器与两个旧镜像 inspect、节点 `virsh-before.txt`）；250 `/root/lightstar-upgrade-20261214-060727/`（compose、容器/镜像 inspect、`virsh-before.txt`）。回滚：管理面 `docker tag lightstar:2.0.2-polarstar-20261214-055704 lightstar:2.0.2` 并 force-recreate `polarstar`；节点把 compose image 指回 `...-20261214-060205`（或更早 `...-034358`）并 force-recreate `lightstar`。
- 说明：升级后 250 的 `tasks.json` 已是空数组，原 11 条已结束任务记录不再存在（与重试批量删除成功一致）；现有实例都没有 `expiresAt`，janitor 不会回收任何存量客户机。

### 11.21 2026-12-14 升级记录：254 + 250 → `...-20261214-061324`（生命周期、TTL、环境过期）

- 主机：254（节点 10010 + 管理面 10011）与 250（`k8s-3`，节点 10010），两侧同一构建。
- 镜像：`lightstar:2.0.2-polarstar-20261214-061324`（254 本地 id `9a6f6c0d30c8`，同时打 `lightstar:2.0.2`；版本 `2.0.2`，commit `af7ed82e`，origin/master）。上一镜像：254 节点 `...-20261214-060727`、管理面 `lightstar:2.0.2`（id `fd3d44296cc2`）；250 节点 `...-20261214-060727`。
- 内容（本批三条提交）：
  - **guest lifecycle + v1 电源动作**：`lifecycle=ephemeral|persistent`，`GET /api/v1/instance/{id}`、`POST /api/v1/instance/{id}/action`（start/stop/force-stop/suspend/resume/reset）；
  - **LS-1a/1b**：`ttl`/`expiresAt`、`POST /instance/{id}/renew`、`pkg/janitor`（节点与 manager 各一个 `-janitor`，默认 30s）、`DELETE /api/v1/instance/{id}`、按 label 批量回收（默认 dry-run）、`POST /api/v1/instance/gc`；
  - **LS-1d 起步**：批量失败回滚（`partialOk`/`keep` 可退出）、元数据落盘失败补偿删除 guest；
  - **环境 TTL**：节点 `POST /api/v1/environment/{name}/renew`、`POST /api/v1/environment/gc`，janitor 回收环境并发 `environment.expired`；manager `POST /api/v1/cluster/environments/{name}/renew` 与管理面 janitor（到期删除节点成员 + 记录）。
- 构建：**用 `git archive HEAD` 导出的干净树**（当时工作区还有另一会话未提交的 Catalog 多源批量分发改动），rsync 到 `/root/lightstar-build-20261214-061324/`，`Dockerfile.deploy` + `--build-arg COMMIT=af7ed82e`。因此镜像内容严格等于 origin/master，不含未提交代码。
- 部署：254 `docker tag … lightstar:2.0.2` 后 `docker compose -f docker-compose.yml -f docker-compose.polarstar.yml up -d --force-recreate lightstar polarstar`；250 把 `docker-compose.autotest.yml` 的镜像指到新 tag 后只重建 `lightstar`（libvirtd 与数据卷未动）。250 的镜像经 **250 → 254** 拉取（`ssh 250 'ssh 254 "docker save | gzip -1"' | gunzip | docker load`）：本机 → 254 的直连流两次在传输中被 sshd 重置。
- 验证：
  - 254 两容器、250 `lightstar` 容器均 `healthy`；10010/10011 `/api/health` 与 `/ui/login` 200；`cluster probe node-250/node-254 recovered`（06:14:56）；254 → 250 的 HTTPS 健康检查 200；
  - 两侧二进制内嵌 `af7ed82e`；节点侧含 `/api/v1/environment/{name}/renew`、`/api/v1/environment/gc`、`environment.expired`，管理面含 `/api/v1/cluster/environments/{name}/renew`、`environment.expired`；
  - 250 节点 ID `nid-8a8d96999f29e131` 未变；两角色 janitor 均按默认 30s 启动（无到期项时不写日志）。
- 备份/回滚：254 `/root/polarstar-deploy/20261214-061324/`（compose/env/conf、容器与镜像 inspect、`DEPLOY`），回滚 = 恢复该 `docker-compose.yml`（节点镜像 060727）并将 `lightstar:2.0.2` 指回 `...-060727` 后 force-recreate 两容器；250 `/root/lightstar-upgrade-20261214-061539/`（两份 compose、inspect、`DEPLOY`），回滚 = 恢复 `docker-compose.autotest.yml` 后 force-recreate `lightstar`。
- 说明：构建时 254 上运行的 `...-060727` 来自当时的工作区快照，可能包含未提交代码；本次已把两端统一回 origin/master（`af7ed82e`）口径。Catalog 多源批量分发的未提交改动不在本镜像内，提交后再按同一流程升级即可。

### 11.24 2026-12-14 升级记录：254 管理面 → `...-20261214-062746`（客户机来源链接）

- 主机：254 的**管理面容器**（10011）；节点 254/250 保持 `...-20261214-061324`/`af7ed82e` 未动。
- 镜像：`lightstar:2.0.2-polarstar-20261214-062746`（id `41b31a621fff`，同时打 `lightstar:2.0.2`；版本 `2.0.2`，commit `7213ef87`）。上一管理面镜像 `...-20261214-061324`（id `9a6f6c0d30c8`）保留回滚。
- 内容：PolarStar 客户机详情的 **Virtual disk → Source** 不再显示 `/lightstar/datastore/01/...` 全路径，改为 `datastore@NN` 并链接到 `#/datastores/<node>/<datastore>`；**Network interface → Source** 用节点的网络列表把 bridge/名称解析成网络名，链接到 `#/networks/<node>/<network>`。无法识别的 source（hostdev、外部 bridge、非 datastore 路径）保持纯文本；完整路径保留在单元格 title 中。
- 构建：`git archive HEAD`（`7213ef87`）导出到 `/root/lightstar-build-20261214-062746/`，`Dockerfile.deploy` + `--build-arg COMMIT=7213ef87`；工作区里并行会话的未提交 Catalog 改动没有进入镜像。
- 部署（只动管理面）：`docker tag lightstar:2.0.2-polarstar-20261214-062746 lightstar:2.0.2`，`docker compose -f docker-compose.yml -f docker-compose.polarstar.yml up -d --force-recreate polarstar`。
- 验证：`polarstar` healthy，10011 `/api/health` 返回 `2.0.2`/`7213ef87`，`/ui/login` 200；线上 `polarstar-guest-detail.js` sha256 `00b1199a067f…` 与提交内文件一致；manager 日志 `cluster probe node-250/node-254 recovered`（06:28:47/48）；`LIGHTSTAR_TEST_CHROME_NO_SANDBOX=1 node tests/dashboard-polarstar.mjs` 全部通过，包含磁盘 `datastore@01` 链接与网络 `#/networks/node-a/net-a` 链接断言。
- 备份/回滚：`/root/polarstar-deploy/20261214-062746/`（compose/env/conf、节点注册与 cluster.key、polarstar 容器与 `lightstar:2.0.2` 镜像 inspect）。回滚：`docker tag lightstar:2.0.2-polarstar-20261214-061324 lightstar:2.0.2`，再 `docker compose -f docker-compose.yml -f docker-compose.polarstar.yml up -d --force-recreate polarstar`。

### 11.25 2026-12-14 修正：254 管理面磁盘 source 保留文件名 → `...-20261214-064058`

- 背景：§11.24 的初版把 source 缩成只剩 `datastore@NN`，丢掉了文件名；节点 Dashboard 的 Virtual disk source 实际显示 `datastore@NN:/文件`，仅把存储部分做成链接。按该行为修正。
- 镜像：`lightstar:2.0.2-polarstar-20261214-064058`（id `44f9b5284eca`，同时打 `lightstar:2.0.2`；版本 `2.0.2`，commit `f839f87b`）。上一管理面 `...-062746`（id `41b31a621fff`）保留回滚。
- 内容：`/lightstar/datastore/01/db-1.img` 显示为 `datastore@01:/db-1.img`；`datastore@01` 链接到 `#/datastores/<node>/datastore@01`，`:/db-1.img` 为普通文本；完整路径仍在单元格 title 中。网络 source 的解析与链接不变。
- 部署（只动管理面）：`docker tag lightstar:2.0.2-polarstar-20261214-064058 lightstar:2.0.2`，`docker compose -f docker-compose.yml -f docker-compose.polarstar.yml up -d --force-recreate polarstar`；节点 254/250 未动。
- 验证：`polarstar` healthy，10011 `/api/health` 返回 `2.0.2`/`f839f87b`，`/ui/login` 200；线上 `polarstar-guest-detail.js` sha256 `c066fd2e5229…`；manager 日志 `cluster probe node-250/node-254 recovered`（06:41:57/58）；`LIGHTSTAR_TEST_CHROME_NO_SANDBOX=1 node tests/dashboard-polarstar.mjs` 全部通过，断言单元格文本为 `datastore@01:/db-1.img`、链接文本为 `datastore@01`、后缀为 `:/db-1.img`。
- 备份/回滚：`/root/polarstar-deploy/20261214-064058/`；回滚：`docker tag lightstar:2.0.2-polarstar-20261214-062746 lightstar:2.0.2`，再 force-recreate `polarstar`。

### 11.26 2026-12-14 升级记录：254 管理面 → `...-20261214-064758`（console 页品牌）

- 主机：254 的**管理面容器**（10011）；节点 254/250 未动。
- 镜像：`lightstar:2.0.2-polarstar-20261214-064758`（id `0b3dd4093677`，同时打 `lightstar:2.0.2`；版本 `2.0.2`，commit `11c53837`）。上一管理面 `...-064058`（id `44f9b5284eca`）保留回滚。
- 内容：PolarStar 打开的 noVNC console 共用 `ui/console.html`，原来固定写 `Console - LightStar` 且没有 favicon。模板新增 `.PolarStar` 标志：管理面渲染 `Console - PolarStar` + `polarstar-favicon.svg`，节点继续使用 `Console - LightStar` + `favicon.svg`；`ui.Console` 显式传 false，`ClusterUI.Console` 传 true。
- 构建/部署：`git archive HEAD`（`11c53837`）到 `/root/lightstar-build-20261214-064758/`，`Dockerfile.deploy` + `--build-arg COMMIT=11c53837`；`docker tag ... lightstar:2.0.2` 后 force-recreate `polarstar`。
- 验证：`polarstar` healthy，10011 `/api/health` 返回 `2.0.2`/`11c53837`，`/ui/login` 200；镜像内 `console.html` 同时含 PolarStar/LightStar 分支；`GOCACHE=$PWD/.gocache go test -mod=vendor -run 'TestClusterGuestReadOnlyDashboard|TestNodeConsoleKeepsLightStarBrand' ./pkg/http` 通过；`cluster probe node-250/node-254 recovered`（06:48:57）。
- 备份/回滚：`/root/polarstar-deploy/20261214-064758/`；回滚：`docker tag lightstar:2.0.2-polarstar-20261214-064058 lightstar:2.0.2`，再 force-recreate `polarstar`。

### 11.27 2026-12-14 升级记录：254 管理面 → `...-20261214-065215`（WebSSH 品牌）

- 主机：254 的**管理面容器**（10011）；节点 254/250 未动。
- 镜像：`lightstar:2.0.2-polarstar-20261214-065215`（id `9f215edebfc0`，同时打 `lightstar:2.0.2`；版本 `2.0.2`，commit `9c6eab31`）。上一管理面 `...-064758`（id `0b3dd4093677`）保留回滚。
- 内容：SSHy 是节点/管理面共用的静态页。PolarStar 打开时本来就带 `node=<name>`，现在用这个标记把标签标题设为 `PolarStar WebSSH - <target>`、favicon 设为 `polarstar-favicon.svg`，登录卡品牌设为 `PolarStar WebSSH`；节点 Dashboard 打开时没有 `node=`，继续保持 `SSHy - <target>`、`favicon.svg` 和 `LightStar WebSSH`。
- 构建/部署：`git archive HEAD`（`9c6eab31`）到 `/root/lightstar-build-20261214-065215/`，`Dockerfile.deploy` + `--build-arg COMMIT=9c6eab31`；`docker tag ... lightstar:2.0.2` 后 force-recreate `polarstar`。
- 验证：`polarstar` healthy，10011 `/api/health` 返回 `2.0.2`/`9c6eab31`，`/ui/login` 200；镜像内 `sshy/index.html` 与 `ls-authkey.js` 均含 `PolarStar WebSSH` 和 `polarstar-favicon.svg`；`node tests/sshy-auth.mjs` 115 项检查通过；`cluster probe node-250/node-254 recovered`（06:53:15）。`/static/sshy/*` 需要登录态，未做未授权 curl 内容校验。
- 备份/回滚：`/root/polarstar-deploy/20261214-065215/`；回滚：`docker tag lightstar:2.0.2-polarstar-20261214-064758 lightstar:2.0.2`，再 force-recreate `polarstar`。

### 11.28 2026-12-14 修复记录：PolarStar 磁盘 Capacity/Allocation 为空（254/250 节点 → `...-20261214-065751`）

- 现象：PolarStar 客户机详情 → 虚拟磁盘的 **Capacity** 与 **Allocation** 两列都是 `—`；节点 Dashboard 的旧磁盘表正常。
- 根因：旧 `/api/instance/{id}/disk` 会逐行 `storage.FileVolumeInfo` 填 `volume.capacity/allocation`，但 PolarStar 走的是 `/api/v1/node/instances/{id}`（节点联邦详情）→ `localInstanceGet`，以及 v1 详情；这些路径只把 libvirt XML 转成 disk，没有回填 `Volume`，所以 JSON 里 `volume` 全为 0。
- 修复：提交 `55104742` 新增 `fillInstanceDiskVolumes`，在 `localInstanceGet` 和 v1 详情（Get/GetByName/SetOwner 的响应）里对每个 `disk.source` 做 `stat`（qcow2 走 `InspectImage`）并写入 `schema.Volume`；无法 stat 的块设备/已删除文件保留零值，界面继续显示 `—`。新增 `TestFillInstanceDiskVolumes` 覆盖正常文件与缺失文件。
- 镜像：`lightstar:2.0.2-polarstar-20261214-065751`（254 id `ef3e37d55c5d`；250 经 `docker save | gzip -1 | ssh 250 'gunzip | docker load'`；版本 `2.0.2`，commit `55104742`）。管理面仍是 `...-065215`/`9c6eab31`，未重启；上一节点 `...-20261214-061324` 保留回滚。
- 部署：254 `docker-compose.yml`、250 `docker-compose.autotest.yml` 的节点 image 指到新 tag，分别 `docker compose ... up -d --force-recreate lightstar`；`lightstar-libvirtd` 未动。
- 验证：两节点 healthy，10010 `/api/health` 均返回 `2.0.2`/`55104742`；254 的 `dpdk-es9.01`、`ub24.2` 与 250 的 `ub01` 升级前后保持 `running`；管理面 10011 仍为 `9c6eab31`；`GOCACHE=$PWD/.gocache go test -mod=vendor -run TestFillInstanceDiskVolumes ./pkg/http/api` 通过。
- 备份/回滚：254 `/root/lightstar-upgrade-20261214-065751/`、250 同路径（compose、容器/镜像 inspect、`virsh-before.txt`）；回滚把节点 image 指回 `...-20261214-061324` 后 force-recreate `lightstar`。

### 11.29 2026-12-14 升级记录：254 管理面 → `...-20261214-070549`（PolarStar 监控仪表盘）

- 主机：254 的**管理面容器**（10011）；节点 254/250 未动（仍为 `...-065751`/`55104742`）。
- 镜像：`lightstar:2.0.2-polarstar-20261214-070549`（id `936a71ae209a`，同时打 `lightstar:2.0.2`；版本 `2.0.2`，commit `c26bbea1`）。上一管理面 `...-065215`（id `9f215edebfc0`）保留回滚。
- 内容：新增 `#/dashboard` 并设为默认页。8 个 KPI 卡片（就绪节点、运行客户机、已分配 vCPU/内存、数据存储分配率、活动网络、模板、镜像）＋节点健康表、客户机状态分布、各数据存储用量和自动化资产面板；数据全部来自现有聚合 API，无需新管理面接口，只读会话可见；30 秒自动刷新和手动刷新，页头显示最近刷新时间。导航栏把 Dashboard 放在第一项。
- 构建/部署：`git archive HEAD`（`c26bbea1`）到 `/root/lightstar-build-20261214-070549/`，`Dockerfile.deploy` + `--build-arg COMMIT=c26bbea1`；`docker tag ... lightstar:2.0.2` 后 force-recreate `polarstar`。
- 验证：`polarstar` healthy，10011 `/api/health` 返回 `2.0.2`/`c26bbea1`，`/ui/login` 200；镜像内含 `polarstar-dashboard.js`、导航 `data-tab="dashboard"` 和新 i18n 键；`LIGHTSTAR_TEST_CHROME_NO_SANDBOX=1 node tests/dashboard-polarstar.mjs` 全部通过（新增 Dashboard 默认页/KPI/面板断言，guest 回落到只读 Dashboard）；`cluster probe node-250/node-254 recovered`（07:06:49）。
- 备份/回滚：`/root/polarstar-deploy/20261214-070549/`；回滚：`docker tag lightstar:2.0.2-polarstar-20261214-065215 lightstar:2.0.2`，再 force-recreate `polarstar`。

### 11.30 2026-12-14 升级记录：254 管理面 → `...-20261214-071331`（Cluster 节点容量列）

- 主机：254 的**管理面容器**（10011）；节点 254/250 未动（仍为 `...-065751`/`55104742`）。
- 镜像：`lightstar:2.0.2-polarstar-20261214-071331`（id `cabc56e61052`，同时打 `lightstar:2.0.2`；版本 `2.0.2`，commit `531447c3`）。上一管理面 `...-070549`（id `936a71ae209a`）保留回滚。
- 内容：Cluster 节点表新增 **Capacity** 列，按节点 facts 显示已分配/总 vCPU、内存（GiB）和磁盘（GiB，所有数据存储求和）；表先按 `/api/v1/nodes` 渲染，再并行读取 `/api/v1/nodes/{node}/facts` 后回填，legacy/不可达节点显示 `—`。只读会话同样可见。
- 构建/部署：`git archive HEAD`（`531447c3`）到 `/root/lightstar-build-20261214-071331/`，`Dockerfile.deploy` + `--build-arg COMMIT=531447c3`；`docker tag ... lightstar:2.0.2` 后 force-recreate `polarstar`。
- 验证：`polarstar` healthy，10011 `/api/health` 返回 `2.0.2`/`531447c3`，`/ui/login` 200；镜像内 `cluster.js` 含 `loadNodeFacts`、`clusterapi.js` 含 `nodeFacts`、i18n 含 `capacity hint`；`LIGHTSTAR_TEST_CHROME_NO_SANDBOX=1 node tests/dashboard-polarstar.mjs` 全部通过（新增管理员/guest Cluster 容量断言：`4/8`、`4/16 GiB`、`300/500 GiB` 等）；`cluster probe node-250/node-254 recovered`（07:14:30）。
- 备份/回滚：`/root/polarstar-deploy/20261214-071331/`；回滚：`docker tag lightstar:2.0.2-polarstar-20261214-070549 lightstar:2.0.2`，再 force-recreate `polarstar`。

### 11.31 2026-12-14 升级记录：254 管理面 → `...-20261214-083000`（Cluster 节点批量操作）

- 主机：254 的**管理面容器**（10011）；节点 254/250 未动（仍为 `...-065751`/`55104742`）。
- 镜像：`lightstar:2.0.2-polarstar-20261214-083000`（id `94a4295d0555`，同时打 `lightstar:2.0.2`；版本 `2.0.2`，commit `0929eaf8`）。上一管理面 `...-071331`（id `cabc56e61052`）保留回滚。
- 内容：Cluster 节点表新增选择列、全选和批量栏（仅写权限）：启用/停用、排空/取消排空、进入/退出维护、隔离/解除隔离、移除。生命周期操作对整个批次只确认一次；移除复用原对话框并显示批次名称与强制注销开关；按顺序执行并汇总 succeeded/failed，刷新与批量后清空选择。只读会话不渲染选择列和批量栏。
- 构建/部署：`git archive HEAD`（`0929eaf8`）到 `/root/lightstar-build-20261214-083000/`，`Dockerfile.deploy` + `--build-arg COMMIT=0929eaf8`；`docker tag ... lightstar:2.0.2` 后 force-recreate `polarstar`。
- 验证：`polarstar` healthy，10011 `/api/health` 返回 `2.0.2`/`0929eaf8`，`/ui/login` 200；镜像内 `cluster.js` 含 `node-batch-bar`/`batchDefinitions`/`node-select-all`；浏览器套件中节点批量用例通过（批量栏初始隐藏、按状态启用按钮、批量停用一次执行、批量移除两个节点）；`cluster probe node-250/node-254 recovered`（08:31:01）。
- 备份/回滚：`/root/polarstar-deploy/20261214-083000/`；回滚：`docker tag lightstar:2.0.2-polarstar-20261214-071331 lightstar:2.0.2`，再 force-recreate `polarstar`。

### 11.32 2026-12-14 更新记录：254 节点对齐 `...-20261214-093738`

- 背景：254 管理面已在 09:38 重建到 `...-20261214-093738`，节点容器仍是 08:58 的 `...-20261214-085658`；本次只把节点对齐到同一构建。
- 镜像：`lightstar:2.0.2-polarstar-20261214-093738`（id `b50e875f87ce`；版本 `2.0.2`，内嵌 commit `04aa4dea-dashboard-38471dcc`）。上一节点 `...-20261214-085658`（id `4aa88b356885`）保留回滚；管理面未重启。
- 部署：`/opt/lightstar/docker-compose.yml` 的节点 image 指到新 tag 后 `docker compose -f docker-compose.yml -f docker-compose.polarstar.yml up -d --force-recreate lightstar`。
- 验证：`lightstar` healthy，10010 `/api/health` 与管理面 10011 都返回 `04aa4dea-dashboard-38471dcc`；254 的 `dpdk-es9.01`、`ub24.2` 升级前后保持 `running`；manager 的 250/254 探测正常。
- 备份/回滚：`/root/lightstar-upgrade-20261214-094535/`（compose、容器/镜像 inspect、`virsh-before.txt`）；回滚把节点 image 指回 `...-20261214-085658` 后 force-recreate `lightstar`。

### 11.33 2026-12-14 升级记录：254 管理面 → `...-20261214-110332`（Dashboard 健康标绿）

- 主机：254 的**管理面容器**（10011）；节点未动（仍为 `...-093738`）。
- 镜像：`lightstar:2.0.2-polarstar-20261214-110332`（id `5fcb0a9b3dfe`，同时打 `lightstar:2.0.2`；版本 `2.0.2`，构建串 `bf18a95b-dashboard-green`）。上一管理面 `...-093738`（id `b50e875f87ce`）保留回滚。
- 内容：
  - 所有节点就绪时，节点 KPI 卡与 **Node health** 卡片加 `is-healthy` 绿色边框，KPI 数值和图标、卡片标题变绿；节点降级后两处绿色同时清除；
  - 节点健康表的 CPU/内存/磁盘利用率按 `<70%` 绿色、`70–85%` 琥珀、`≥85%` 红色着色；运行客户机的 CPU/内存采样同样按阈值着色；
  - 数据存储进度条在 70% 以下改绿（70–85% 琥珀、≥85% 红）；
  - 文本/类名由 `polarstar-dashboard.js` 和 `main.css` 提供，不新增接口。
- 构建/部署：由于 Dashboard 的重写仍在工作区未提交，本次用 `git ls-files` 把当前工作区的已跟踪文件（含未提交的 Dashboard/CSS/API 改动）同步到 `/root/lightstar-build-20261214-110332/` 构建，`--build-arg COMMIT=bf18a95b-dashboard-green`；`docker tag ... lightstar:2.0.2` 后 force-recreate `polarstar`。
- 验证：`polarstar` healthy，10011 `/api/health` 返回该构建串，`/ui/login` 200；镜像内 `polarstar-dashboard.js` 含 `is-healthy`/`utilizationTone`，`main.css` 含健康与 `is-ok/is-warn/is-crit` 规则；`LIGHTSTAR_TEST_CHROME_NO_SANDBOX=1 node tests/dashboard-polarstar.mjs` 全部通过（含"只有两个节点卡显示健康边框"和"节点降级清除健康边框"）；`cluster probe node-250/node-254 recovered`（11:04:30/31）。
- 备份/回滚：`/root/polarstar-deploy/20261214-110332/`；回滚：`docker tag lightstar:2.0.2-polarstar-20261214-093738 lightstar:2.0.2`，再 force-recreate `polarstar`。

### 11.34 2026-12-14 升级记录：254 管理面 → `...-20261214-110608`（Dashboard 去掉 Automation inventory）

- 主机：254 的**管理面容器**（10011）；节点未动（仍为 `...-093738`）。
- 镜像：`lightstar:2.0.2-polarstar-20261214-110608`（id `c0dd96698aeb`，同时打 `lightstar:2.0.2`；版本 `2.0.2`，构建串 `a5e8269d-dashboard-no-inventory`）。上一管理面 `...-110332`（id `5fcb0a9b3dfe`）保留回滚。
- 内容：Dashboard 移除 **Automation inventory** 面板及其 `deploy keys`/`environments` 数据请求；模板/镜像 KPI 卡与健康标绿保持不变。
- 构建/部署：工作区 Dashboard 仍为未提交状态，继续用 `git ls-files` 同步当前已跟踪文件到 `/root/lightstar-build-20261214-110608/` 构建；`docker tag ... lightstar:2.0.2` 后 force-recreate `polarstar`。
- 验证：`polarstar` healthy，10011 `/api/health` 返回该构建串，`/ui/login` 200；镜像内 Dashboard 不再含 `dashboard-inventory`/`automation inventory`，`is-healthy` 仍在；`LIGHTSTAR_TEST_CHROME_NO_SANDBOX=1 node tests/dashboard-polarstar.mjs` 全部通过（面板断言已改为无 inventory）。
- 备份/回滚：`/root/polarstar-deploy/20261214-110608/`；回滚：`docker tag lightstar:2.0.2-polarstar-20261214-110332 lightstar:2.0.2`，再 force-recreate `polarstar`。

### 11.35 2026-12-14 升级记录：254 管理面 → `...-20261214-111137`（健康卡不再用绿色边框）

- 主机：254 的**管理面容器**（10011）；节点未动（仍为 `...-093738`）。
- 镜像：`lightstar:2.0.2-polarstar-20261214-111137`（id `5507374f96e1`，同时打 `lightstar:2.0.2`；版本 `2.0.2`，构建串 `57be2cee-dashboard-no-green-border`）。上一管理面 `...-110608`（id `c0dd96698aeb`）保留回滚。
- 内容：去掉 Dashboard 健康卡片的绿色边框规则；保留节点 KPI 数值/图标与 **Node health** 标题的绿色，以及利用率数值的红/黄/绿阈值着色。
- 构建/部署：工作区 Dashboard 仍未提交，继续用 `git ls-files` 同步已跟踪文件到 `/root/lightstar-build-20261214-111137/` 构建；`docker tag ... lightstar:2.0.2` 后 force-recreate `polarstar`。
- 验证：`polarstar` healthy，`/api/health` 返回该构建串，`/ui/login` 200；镜像内 `main.css` 已无 `348667` 健康边框颜色，`is-healthy` 只作用于数值/图标/标题；`LIGHTSTAR_TEST_CHROME_NO_SANDBOX=1 node tests/dashboard-polarstar.mjs` 全部通过。
- 备份/回滚：`/root/polarstar-deploy/20261214-111137/`；回滚：`docker tag lightstar:2.0.2-polarstar-20261214-110608 lightstar:2.0.2`，再 force-recreate `polarstar`。

### 11.36 2026-12-14 升级记录：254 管理面 → `...-20261214-111635`（利用率四档配色）

- 主机：254 的**管理面容器**（10011）；节点未动（仍为 `...-093738`）。
- 镜像：`lightstar:2.0.2-polarstar-20261214-111635`（id `a69508b88318`，同时打 `lightstar:2.0.2`；版本 `2.0.2`，构建串 `287f0407-dashboard-colors4`）。上一管理面 `...-20261214-111137`（id `5507374f96e1`）保留回滚。
- 内容：Dashboard 利用率配色改为四档——`<50%` 绿色、`50–70%` 蓝色、`70–90%` 黄色、`>90%` 红色；覆盖节点健康表的 CPU/内存/磁盘、运行客户机行的 CPU/内存，以及数据存储进度条。健康卡不再有绿色边框。
- 构建/部署：工作区 Dashboard 仍未提交，继续用 `git ls-files` 同步已跟踪文件到 `/root/lightstar-build-20261214-111635/` 构建；`docker tag ... lightstar:2.0.2` 后 force-recreate `polarstar`。
- 验证：`polarstar` healthy，`/api/health` 返回该构建串，`/ui/login` 200；镜像内 `polarstar-dashboard.js` 的四档判定为 `>90 is-crit / >=70 is-warn / >=50 is-info / else is-ok`；`LIGHTSTAR_TEST_CHROME_NO_SANDBOX=1 node tests/dashboard-polarstar.mjs` 全部通过（含 28.7% 绿、62.5% 蓝等 class 断言）。
- 备份/回滚：`/root/polarstar-deploy/20261214-111635/`；回滚：`docker tag lightstar:2.0.2-polarstar-20261214-111137 lightstar:2.0.2`，再 force-recreate `polarstar`。

### 11.37 2026-12-14 升级记录：254 管理面 → `...-20261214-111909`（Dashboard 标题不用彩色）

- 主机：254 的**管理面容器**（10011）；节点未动（仍为 `...-093738`）。
- 镜像：`lightstar:2.0.2-polarstar-20261214-111909`（id `af549f2c97bf`，同时打 `lightstar:2.0.2`；版本 `2.0.2`，构建串 `ece9a7c6-dashboard-no-title-color`）。上一管理面 `...-20261214-111635`（id `a69508b88318`）保留回滚。
- 内容：移除 Dashboard 健康卡片的标题绿色规则；健康标记只保留在节点 KPI 数值/图标上，利用率四档配色（`<50` 绿、`50–70` 蓝、`70–90` 黄、`>90` 红）不变。
- 构建/部署：工作区 Dashboard 仍未提交，继续用 `git ls-files` 同步已跟踪文件到 `/root/lightstar-build-20261214-111909/` 构建；`docker tag ... lightstar:2.0.2` 后 force-recreate `polarstar`。
- 验证：`polarstar` healthy，`/api/health` 返回该构建串，`/ui/login` 200；镜像内 CSS 不再有健康卡标题着色规则；`LIGHTSTAR_TEST_CHROME_NO_SANDBOX=1 node tests/dashboard-polarstar.mjs` 全部通过。
- 备份/回滚：`/root/polarstar-deploy/20261214-111909/`；回滚：`docker tag lightstar:2.0.2-polarstar-20261214-111635 lightstar:2.0.2`，再 force-recreate `polarstar`。

### 11.38 2026-12-14 发布 2.1.0：254（管理面+节点）与 250（节点）→ `v2.1.0`

- 主机：254（管理面 10011 + 节点 10010）、250（节点 10010；`lightstar-libvirtd` 未动）。
- 镜像：`lightstar:2.1.0-polarstar-20261214-112735`（254 id `26dad1d8b8e7`，同时打 `lightstar:2.1.0`；250 经 `docker save | gzip -1 | ssh 250 'gunzip | docker load'`，本地 id `51f29d8635ab`；版本 `2.1.0`，commit `e5593981`）。上一管理面 `lightstar:2.0.2`（id `af549f2c97bf`）、上一 254 节点 `...-20261214-093738`、上一 250 节点 `...-20261214-065751` 保留回滚。
- 构建：用干净的 `git archive v2.1.0`（commit `e5593981`）导出到 `/root/lightstar-build-20261214-112735/`，`Dockerfile.deploy` + `--build-arg COMMIT=e5593981`；镜像内包含 `starctl`、Dashboard 健康/四档配色、无 Automation inventory。
- 部署：254 的 `docker-compose.yml` 节点镜像指到新 tag、`docker-compose.polarstar.yml` 的 `lightstar:2.0.2` 改为 `lightstar:2.1.0` 后 force-recreate `lightstar polarstar`；250 的 `docker-compose.autotest.yml` 指到新 tag 后只重建 `lightstar`。
- 验证：254 `polarstar`/`lightstar`、250 `lightstar` 均 healthy；10010/10011 `/api/health` 返回 `2.1.0`/`e5593981`；`/ui/login` 200；254 的 `dpdk-es9.01`、`ub24.2` 与 250 的 `ub01`/`lt-cli-env-1213132530` 保持 `running`；manager 日志 `cluster probe node-250/node-254 recovered`（11:28:45）。
- 备份/回滚：254 `/root/polarstar-deploy/20261214-112735/`（compose/env/conf、容器与旧镜像 inspect、`virsh-before.txt`）；250 `/root/lightstar-upgrade-20261214-112735/`。回滚：254 管理面 compose image 指回 `lightstar:2.0.2`、节点指回 `...-093738` 并 force-recreate 两容器；250 指回 `...-065751` 并 force-recreate `lightstar`。


### 11.39 2026-12-14 修复升级：254（管理面+节点）与 250（节点）→ `...-20261214-114422`（删除被残留 guest 磁盘阻塞）

- 主机：254（管理面 10011 + 节点 10010）、250（节点 10010；`lightstar-libvirtd` 未动）。
- 镜像：`lightstar:2.1.0-polarstar-20261214-114422`（254 id `4cc8481bd9da`，同时打 `lightstar:2.1.0`；250 经 `docker save | gzip -1 | ssh 250 'gunzip | docker load'`，本地 id `dd308685e956`；版本 `2.1.0`，构建串 `b7b27ed4-starfix`）。上一镜像 `lightstar:2.1.0-polarstar-20261214-112735`（254 id `26dad1d8b8e7`、250 id `51f29d8635ab`）保留回滚。
- 内容：`b7b27ed4` 之后的 image guard 修复——`InspectImage` 保留 `qemu-img` stderr；`checkGuestImages` 跳过磁盘源文件已不存在的残留 guest 的 backing chain 检查；用 `errImageInUse` 区分真正被引用（409）与检查失败（500），覆盖 guest/disk/volume 删除路径；对应单测通过。此前 2.1.0 已包含 `starctl` 改名。
- 现象与根因：删除 250 上的 `lt-batch-1213132530-1` 返回 `node_error`/409 `instance_active`，消息为 `inspect image "/lightstar/datastore/01/guest.01/disk-0-v8cmp8mw.img": exit status 1`。实际是该节点残留的关机域 `guest.01` 目录已不存在，删除前遍历所有 guest 磁盘链时 `qemu-img` 报文件不存在，旧代码把该检查错误误判为 guest 活跃。
- 部署：254 的 `docker-compose.yml` 节点镜像指到新 tag（`docker-compose.polarstar.yml` 仍用 `lightstar:2.1.0`，该 tag 已重指新镜像）后 `docker compose -f docker-compose.yml -f docker-compose.polarstar.yml up -d --force-recreate lightstar polarstar`；250 的 `docker-compose.autotest.yml` 指到新 tag 后 `docker compose -f docker-compose.yml -f docker-compose.autotest.yml up -d --force-recreate lightstar`。
- 验证：254 `lightstar`/`polarstar`、250 `lightstar` 均 healthy；10010/10011 `/api/health` 均返回 `2.1.0`/`b7b27ed4-starfix`；254 的 `dpdk-es9.01`、`ub24.2` 与 250 的 `ub01`/`lt-cli-env-1213132530` 升级前后保持 `running`；manager 日志 `cluster probe node-250/node-254 recovered`（11:45:55/56）；升级后通过管理面重试 `DELETE /api/v1/cluster/instances/lt-batch-1213132530-1?node=node-250` 返回 200，guest 与 `/lightstar/datastore/01/lt-batch-1213132530-1` 已删除，而残留 `guest.01` 域仍在（证明不再阻塞其他删除）。
- 备份/回滚：254 `/root/polarstar-deploy/20261214-114422/`（两份 compose、`polarstar-conf`、容器与旧镜像 inspect、`virsh-before.txt`、`DEPLOY`）；250 `/root/lightstar-upgrade/20261214-114422/`（compose、容器与旧镜像 inspect、`virsh-before.txt`、`DEPLOY`）。回滚：254 把节点 compose image 指回 `...-20261214-112735`、`docker tag lightstar:2.1.0-polarstar-20261214-112735 lightstar:2.1.0`，再 force-recreate `lightstar polarstar`；250 把 override image 指回 `...-20261214-112735` 后 force-recreate `lightstar`。

### 11.40 2026-12-14 升级记录：254（管理面+节点）→ `...-20261214-122834`（项目仓库与 star/auto 仓库分离）

- 主机：254（管理面 10011 + 节点 10010）；250 未升级（仍为 `...-20261214-114422` 构建，纯节点）。
- 镜像：`lightstar:2.1.0-polarstar-20261214-122834`（id `3e8542c8b8bc`，同时打 `lightstar:2.1.0`；版本 `2.1.0`，构建串 `8104fe7e-autorepo`）。上一镜像 `lightstar:2.1.0-polarstar-20261214-114422`（id `4cc8481bd9da`）保留回滚。
- 内容：项目环境新增可选 `project.auto` 独立自动化仓库——独立 URL/ref/path/dir/auth，单独预检并克隆（bootstrap 阶段 `clone-auto`）；自动化阶段脚本仍在项目目录中执行，`AUTO` 指向自动化脚本目录；未配置 `project.auto.auth` 时沿用项目 deploy key，预检、创建、rerun 均一致；`project.auto` 随环境持久化、克隆、节点联邦转发。Dashboard 与 PolarStar 创建/详情表单均支持自动化仓库字段，补充中英文文案；`starctl` 新增 `--auto-url/--auto-ref/--auto-path/--auto-dir/--auto-secret`，Python SDK 增加 `auto_*` 参数；文档同步。
- 构建：用 `git ls-files` 把当前工作区已跟踪文件（含未提交的 star/auto 分离改动）打包到 `/root/lightstar-build-20261214-122834/`，`sed "/^# syntax=/d" docker/Dockerfile > Dockerfile.deploy`，`docker build --build-arg COMMIT=8104fe7e-autorepo`。
- 部署：`docker tag lightstar:2.1.0-polarstar-20261214-122834 lightstar:2.1.0`；`/opt/lightstar/docker-compose.yml` 节点镜像指到新 tag 后 `docker compose -f docker-compose.yml -f docker-compose.polarstar.yml up -d --force-recreate lightstar polarstar`。
- 验证：`lightstar`/`polarstar` 均 healthy；`https://127.0.0.1:10010/api/health` 与 `:10011/api/health` 均返回 `2.1.0`/`8104fe7e-autorepo`，`/ui/login` 均 200；manager 日志 `cluster probe node-250 recovered`、`cluster probe node-254 recovered`；254 的 `dpdk-es9.01`、`ub24.2` 升级前后保持 `running`；镜像内两个 Dashboard JS 的 sha256 与工作区一致，10/11 二进制均含 `project.auto.url`。
- 备份/回滚：`/root/polarstar-deploy/20261214-122834/`（两份 compose、`.env`、`polarstar-conf`、容器与旧镜像 inspect、`virsh-before.txt`、`DEPLOY`），另保留 `/opt/lightstar/docker-compose.yml.bak-20261214-122834`。回滚：把节点 compose image 指回 `lightstar:2.1.0-polarstar-20261214-114422`，`docker tag lightstar:2.1.0-polarstar-20261214-114422 lightstar:2.1.0`，再 force-recreate `lightstar polarstar`。
- 注意：250 尚未升级到本构建；在 PolarStar 选择 `node-250` 创建环境时不会具备 `project.auto` 支持，需要时再升级 250 节点。

### 11.41 2026-12-15 升级记录：254 管理面 → `...-20261215-011636`（Cluster Capacity 列排版）

- 主机：254 的管理面容器（10011）；节点 254/250 未动（节点仍为 `...-20261214-122834` 构建）。
- 镜像：`lightstar:2.1.0-polarstar-20261215-011636`（id `3ba2522972ec`，同时打 `lightstar:2.1.0`；版本 `2.1.0`，构建串 `8104fe7e-capacity-spacing`）。上一管理面 `lightstar:2.1.0-polarstar-20261214-122834`（id `3e8542c8b8bc`）保留回滚。
- 内容：Cluster 节点表的 **Capacity** 列改为独立 `.cell-capacity` 布局——CPU/内存/磁盘三行使用 flex 行、固定图标列、行间距与等宽数字，列最小宽度 9rem；分配/总量格式改为 `4 / 8`、`4 / 16 GiB`，避免数值挤在一起。同步更新 `tests/dashboard-polarstar.mjs` 断言。
- 构建：用 `git ls-files` 把当前工作区已跟踪文件打包到 `/root/lightstar-build-20261215-011636/`，`Dockerfile.deploy` + `--build-arg COMMIT=8104fe7e-capacity-spacing`。
- 部署：`docker tag lightstar:2.1.0-polarstar-20261215-011636 lightstar:2.1.0` 后只 force-recreate `polarstar`；节点 compose 仍指 `...-20261214-122834`，未重启。
- 验证：`polarstar` healthy，10011 `/api/health` 返回 `2.1.0`/`8104fe7e-capacity-spacing`，`/ui/login` 200；manager 日志 `cluster probe node-250/node-254 recovered`；镜像内 `cluster.js`、`main.css` 的 sha256 与工作区一致；本地 `LIGHTSTAR_TEST_CHROME_NO_SANDBOX=1 node tests/dashboard-polarstar.mjs` 全部通过。
- 备份/回滚：`/root/polarstar-deploy/20261215-011636/`（两份 compose、`.env`、`polarstar-conf`、容器与旧镜像 inspect、`virsh-before.txt`、`DEPLOY`）。回滚：`docker tag lightstar:2.1.0-polarstar-20261214-122834 lightstar:2.1.0`，再 force-recreate `polarstar`。

### 11.42 2026-12-15 升级记录：254 管理面 → `...-20261215-014805`（PolarStar 创建环境卡片分区与密钥下拉）

- 主机：254 管理面（10011）；节点 254/250 未动（节点仍为 `...-20261214-122834` 构建）。
- 镜像：`lightstar:2.1.0-polarstar-20261215-014805`（id `aeb0bb377918`，同时打 `lightstar:2.1.0`；版本 `2.1.0`，构建串 `8104fe7e-polarstar-cards`）。上一管理面 `lightstar:2.1.0-polarstar-20261215-011636`（id `3ba2522972ec`）保留回滚。
- 内容：PolarStar **创建环境**对话框改为与 Dashboard 一致的卡片分区（环境基础信息、Git 仓库、自动化仓库、客户机配置）；项目 deploy key、自动化仓库 deploy key 改为下拉，选项来自 `/api/v1/cluster/secrets` 并按所选节点过滤；SSH 公钥在文本框下新增“已保存 SSH 公钥”下拉 + 添加按钮（复用 `SavedSSHKeysWid`），自动化仓库 deploy key 留空沿用项目 deploy key。
- 构建：用 `git ls-files` 把当前工作区已跟踪文件打包到 `/root/lightstar-build-20261215-014805/`，`Dockerfile.deploy` + `--build-arg COMMIT=8104fe7e-polarstar-cards`。
- 部署：`docker tag lightstar:2.1.0-polarstar-20261215-014805 lightstar:2.1.0` 后只 force-recreate `polarstar`；节点未重启。
- 验证：`polarstar` healthy，10011 `/api/health` 返回 `2.1.0`/`8104fe7e-polarstar-cards`，`/ui/login` 200；manager 日志 `cluster probe node-250/node-254 recovered`；镜像内 `polarstar-environments.js` 与 `savedsshkeys.js` 的 sha256 与工作区一致；本地 `LIGHTSTAR_TEST_CHROME_NO_SANDBOX=1 node tests/dashboard-polarstar.mjs` 全部通过（含卡片分区、deploy key 下拉、已保存 SSH 公钥下拉与添加断言）。
- 备份/回滚：`/root/polarstar-deploy/20261215-014805/`（两份 compose、`.env`、`polarstar-conf`、容器与旧镜像 inspect、`virsh-before.txt`、`DEPLOY`）。回滚：`docker tag lightstar:2.1.0-polarstar-20261215-011636 lightstar:2.1.0`，再 force-recreate `polarstar`。

### 11.43 2026-12-15 升级记录：254（管理面+节点）→ `...-20261215-015304`（创建环境 Step-by-step 向导）

- 主机：254 管理面（10011）+ 节点（10010）；250 未动。
- 镜像：`lightstar:2.1.0-polarstar-20261215-015304`（id `b2af76e479d3`，同时打 `lightstar:2.1.0`；版本 `2.1.0`，构建串 `8104fe7e-env-wizard`）。上一节点 `lightstar:2.1.0-polarstar-20261214-122834`（id `3e8542c8b8bc`）、上一管理面 `lightstar:2.1.0-polarstar-20261215-014805`（id `aeb0bb377918`）保留回滚。
- 内容：PolarStar 与主 Dashboard 的**创建环境**对话框改为四步向导（基础信息 → Git 仓库 → 自动化仓库 → 客户机配置），每步只显示一张卡片；底部 Previous/Next 逐步切换，最后一步把 Next 换成 Create；当前步骤校验必填项并跳到对应步骤提示错误。非必填但可选的仓库路径、自动化仓库字段分步展示，减少单屏输入；node/template/clone/deploy key/SSH 公钥/自动化 deploy key 均为下拉或选择器。
- 构建：用 `git ls-files` 把当前工作区已跟踪文件打包到 `/root/lightstar-build-20261215-015304/`，`Dockerfile.deploy` + `--build-arg COMMIT=8104fe7e-env-wizard`。
- 部署：`docker tag lightstar:2.1.0-polarstar-20261215-015304 lightstar:2.1.0`；`/opt/lightstar/docker-compose.yml` 节点镜像指到新 tag 后 force-recreate `lightstar polarstar`。
- 验证：两容器 healthy；10010/10011 `/api/health` 均返回 `2.1.0`/`8104fe7e-env-wizard`；`/ui/login` 均 200；manager 日志 `cluster probe node-250/node-254 recovered`；镜像内 `polarstar-environments.js`、`environmentspage.js`、`modal.css` 的 sha256 与工作区一致；本地 `LIGHTSTAR_TEST_CHROME_NO_SANDBOX=1 node tests/dashboard-polarstar.mjs` 全部通过（含四步向导、步骤校验、最后一步 Create 切换断言）。
- 备份/回滚：`/root/polarstar-deploy/20261215-015304/`（两份 compose、`.env`、`polarstar-conf`、容器与旧镜像 inspect、`virsh-before.txt`、`DEPLOY`），另保留 `/opt/lightstar/docker-compose.yml.bak-20261215-015304`。回滚：节点 compose image 指回 `lightstar:2.1.0-polarstar-20261214-122834`，`docker tag lightstar:2.1.0-polarstar-20261215-014805 lightstar:2.1.0`，再 force-recreate `lightstar polarstar`。

### 11.44 2026-12-15 升级记录：254（管理面+节点）→ `...-20261215-015608`（创建环境向导左侧导航）

- 主机：254 管理面（10011）+ 节点（10010）；250 未动。
- 镜像：`lightstar:2.1.0-polarstar-20261215-015608`（id `5f16b0c3ff5b`，同时打 `lightstar:2.1.0`；版本 `2.1.0`，构建串 `8104fe7e-env-wizard-left`）。上一节点 `lightstar:2.1.0-polarstar-20261214-122834`（id `3e8542c8b8bc`）、上一管理面 `lightstar:2.1.0-polarstar-20261215-015304`（id `b2af76e479d3`）保留回滚。
- 内容：PolarStar 与主 Dashboard 的创建环境四步向导把步骤导航从顶部横向 pill 改为**左侧竖向导航**（col-3 步骤列 + col-9 当前步骤卡片，步骤间保留竖线分割），仍保持 Previous/Next/Create 流程与逐步校验。
- 构建：用 `git ls-files` 把当前工作区已跟踪文件打包到 `/root/lightstar-build-20261215-015608/`，`Dockerfile.deploy` + `--build-arg COMMIT=8104fe7e-env-wizard-left`。
- 部署：`docker tag lightstar:2.1.0-polarstar-20261215-015608 lightstar:2.1.0`；节点 compose image 指到新 tag 后 force-recreate `lightstar polarstar`。
- 验证：两容器 healthy；10010/10011 `/api/health` 均返回 `2.1.0`/`8104fe7e-env-wizard-left`；manager 日志 `cluster probe node-250/node-254 recovered`；镜像内 `polarstar-environments.js`、`environmentspage.js`、`modal.css` 的 sha256 与工作区一致；本地 `LIGHTSTAR_TEST_CHROME_NO_SANDBOX=1 node tests/dashboard-polarstar.mjs` 全部通过。
- 备份/回滚：`/root/polarstar-deploy/20261215-015608/`（两份 compose、`.env`、`polarstar-conf`、容器与旧镜像 inspect、`virsh-before.txt`、`DEPLOY`），另保留 `/opt/lightstar/docker-compose.yml.bak-20261215-015608`。回滚：节点 compose image 指回 `lightstar:2.1.0-polarstar-20261214-122834`，`docker tag lightstar:2.1.0-polarstar-20261215-015304 lightstar:2.1.0`，再 force-recreate `lightstar polarstar`。

### 11.45 2026-12-15 升级记录：254（管理面+节点）→ `...-20261215-015934`（创建环境向导宽度调整）

- 主机：254 管理面（10011）+ 节点（10010）；250 未动。
- 镜像：`lightstar:2.1.0-polarstar-20261215-015934`（id `67b513119f98`，同时打 `lightstar:2.1.0`；版本 `2.1.0`，构建串 `8104fe7e-env-wizard-wide`）。上一节点 `lightstar:2.1.0-polarstar-20261214-122834`（id `3e8542c8b8bc`）、上一管理面 `lightstar:2.1.0-polarstar-20261215-015608`（id `5f16b0c3ff5b`）保留回滚。
- 内容：为带左侧步骤导航的创建环境向导放宽对话框宽度——`.modal-dialog.environment-create-modal` 使用 `min(94vw, 960px)`，避免左侧导航与右侧多列表单挤压；主 Dashboard 与 PolarStar 同步生效。
- 构建：`git ls-files` 打包当前工作区已跟踪文件到 `/root/lightstar-build-20261215-015934/`，`Dockerfile.deploy` + `--build-arg COMMIT=8104fe7e-env-wizard-wide`。
- 部署：`docker tag lightstar:2.1.0-polarstar-20261215-015934 lightstar:2.1.0`；节点 compose image 指到新 tag 后 force-recreate `lightstar polarstar`。
- 验证：两容器 healthy；10010/10011 `/api/health` 均返回 `2.1.0`/`8104fe7e-env-wizard-wide`；镜像内 `modal.css` 的 sha256 与工作区一致；本地 `LIGHTSTAR_TEST_CHROME_NO_SANDBOX=1 node tests/dashboard-polarstar.mjs` 全部通过。
- 备份/回滚：`/root/polarstar-deploy/20261215-015934/`（两份 compose、`.env`、`polarstar-conf`、容器与旧镜像 inspect、`virsh-before.txt`、`DEPLOY`），另保留 `/opt/lightstar/docker-compose.yml.bak-20261215-015934`。回滚：节点 compose image 指回 `lightstar:2.1.0-polarstar-20261214-122834`，`docker tag lightstar:2.1.0-polarstar-20261215-015608 lightstar:2.1.0`，再 force-recreate `lightstar polarstar`。

### 11.46 2026-12-15 升级记录：254（管理面+节点）→ `...-20261215-020338`（创建环境仓库可达性测试）

- 主机：254 管理面（10011）+ 节点（10010）；250 未动。
- 镜像：`lightstar:2.1.0-polarstar-20261215-020338`（id `baceca4da733`，同时打 `lightstar:2.1.0`；版本 `2.1.0`，构建串 `8104fe7e-env-preflight`）。上一节点 `lightstar:2.1.0-polarstar-20261214-122834`（id `3e8542c8b8bc`）、上一管理面 `lightstar:2.1.0-polarstar-20261215-015934`（id `67b513119f98`）保留回滚。
- 内容：PolarStar 创建环境向导的 Git 仓库、自动化仓库两步各提供 **Test access** 按钮，走 `/api/v1/nodes/{node}/proxy/api/v1/environment/preflight` 调节点预检，结果就地显示并标注节点；自动选择节点时取第一个拥有所选模板的 ready 节点。自动化仓库未选 deploy key 时按项目 deploy key 测试。主 Dashboard 的自动化仓库也补了自动仓库 Test access 按钮。节点 `EnvironmentPreflight` 允许 `node:instances:rw` service token 调用，供管理面 proxy 使用。
- 构建：`git ls-files` 打包当前工作区已跟踪文件到 `/root/lightstar-build-20261215-020338/`，`Dockerfile.deploy` + `--build-arg COMMIT=8104fe7e-env-preflight`。
- 部署：`docker tag lightstar:2.1.0-polarstar-20261215-020338 lightstar:2.1.0`；节点 compose image 指到新 tag 后 force-recreate `lightstar polarstar`。
- 验证：两容器 healthy；10010/10011 `/api/health` 均返回 `2.1.0`/`8104fe7e-env-preflight`；镜像内 `polarstar-environments.js`、`environmentspage.js`、`clusterapi.js`、i18n 的 sha256 与工作区一致；本地 `LIGHTSTAR_TEST_CHROME_NO_SANDBOX=1 node tests/dashboard-polarstar.mjs` 全部通过（含项目/自动仓库预检请求断言与失败提示）；`go test ./pkg/http/api -run TestEnvironmentPreflight` 通过。
- 备份/回滚：`/root/polarstar-deploy/20261215-020338/`（两份 compose、`.env`、`polarstar-conf`、容器与旧镜像 inspect、`virsh-before.txt`、`DEPLOY`），另保留 `/opt/lightstar/docker-compose.yml.bak-20261215-020338`。回滚：节点 compose image 指回 `lightstar:2.1.0-polarstar-20261214-122834`，`docker tag lightstar:2.1.0-polarstar-20261215-015934 lightstar:2.1.0`，再 force-recreate `lightstar polarstar`。

### 11.47 2026-12-15 升级记录：254（管理面+节点）→ `...-20261215-021326`（可达性测试返回分支列表）

- 主机：254 管理面（10011）+ 节点（10010）；250 未动。
- 镜像：`lightstar:2.1.0-polarstar-20261215-021326`（id `f403cd7bcd41`，同时打 `lightstar:2.1.0`；版本 `2.1.0`，构建串 `8104fe7e-env-branches`）。上一节点 `lightstar:2.1.0-polarstar-20261214-122834`（id `3e8542c8b8bc`）、上一管理面 `lightstar:2.1.0-polarstar-20261215-020338`（id `baceca4da733`）保留回滚。
- 内容：仓库预检新增 `branches: true` 选项，成功时返回 `branches`（以及含自动仓库时的 `autoBranches`）；`git ls-remote --heads` 输出解析为去重、排序的分支列表，兼容 deploy key/known_hosts 流程。PolarStar 与主 Dashboard 的创建环境向导中，项目与自动化仓库的 **git ref** 从文本输入改为**下拉**，测试通过后填充分支列表（默认分支保留为空选项；已有 ref 不在列表时保留为选项）；未测试前只显示“默认分支”。预检请求体带上 `branches: true`。
- 构建：`git ls-files` 打包当前工作区已跟踪文件到 `/root/lightstar-build-20261215-021326/`，`Dockerfile.deploy` + `--build-arg COMMIT=8104fe7e-env-branches`。
- 部署：`docker tag lightstar:2.1.0-polarstar-20261215-021326 lightstar:2.1.0`；节点 compose image 指到新 tag 后 force-recreate `lightstar polarstar`。
- 验证：两容器 healthy；10010/10011 `/api/health` 均返回 `2.1.0`/`8104fe7e-env-branches`；节点二进制含 `PreflightWithBranches`；镜像内 `polarstar-environments.js`、`environmentspage.js`、i18n 的 sha256 与工作区一致；本地 `LIGHTSTAR_TEST_CHROME_NO_SANDBOX=1 node tests/dashboard-polarstar.mjs` 全部通过（含可达性测试后分支下拉选项断言）；`go test ./pkg/bootstrap` 与 `go test ./pkg/http/api -run TestEnvironmentPreflight` 通过。
- 备份/回滚：`/root/polarstar-deploy/20261215-021326/`（两份 compose、`.env`、`polarstar-conf`、容器与旧镜像 inspect、`virsh-before.txt`、`DEPLOY`），另保留 `/opt/lightstar/docker-compose.yml.bak-20261215-021326`。回滚：节点 compose image 指回 `lightstar:2.1.0-polarstar-20261214-122834`，`docker tag lightstar:2.1.0-polarstar-20261215-020338 lightstar:2.1.0`，再 force-recreate `lightstar polarstar`。

### 11.48 2026-12-15 升级记录：254（管理面+节点）→ `...-20261215-022005`（过滤 git clone 命令为仓库 URL）

- 主机：254 管理面（10011）+ 节点（10010）；250 未动。
- 镜像：`lightstar:2.1.0-polarstar-20261215-022005`（id `dd0eea74d8e2`，同时打 `lightstar:2.1.0`；版本 `2.1.0`，构建串 `8104fe7e-clone-url`）。上一节点 `lightstar:2.1.0-polarstar-20261214-122834`（id `3e8542c8b8bc`）、上一管理面 `lightstar:2.1.0-polarstar-20261215-021326`（id `f403cd7bcd41`）保留回滚。
- 内容：新增 `Utils.repositoryURL`：识别并过滤 `git clone "ssh://user@host:29418/path"`、`git clone -b branch --depth 1 "url"` 等克隆命令/引号，只保留仓库 URL，直接粘贴也可以；主 Dashboard 与 PolarStar 的项目地址、自动化仓库地址在输入事件、可达性测试和提交时均归一化，例如 `git clone "ssh://zhihui.ding@review.easystack.cn:29418/easystack/ovs"` 变为 `ssh://zhihui.ding@review.easystack.cn:29418/easystack/ovs`。
- 构建：`git ls-files` 打包当前工作区已跟踪文件到 `/root/lightstar-build-20261215-022005/`，`Dockerfile.deploy` + `--build-arg COMMIT=8104fe7e-clone-url`。
- 部署：`docker tag lightstar:2.1.0-polarstar-20261215-022005 lightstar:2.1.0`；节点 compose image 指到新 tag 后 force-recreate `lightstar polarstar`。
- 验证：两容器 healthy；10010/10011 `/api/health` 均返回 `2.1.0`/`8104fe7e-clone-url`；镜像内 `utils.js`、`environmentspage.js`、`polarstar-environments.js` 的 sha256 与工作区一致；本地 `LIGHTSTAR_TEST_CHROME_NO_SANDBOX=1 node tests/dashboard-polarstar.mjs` 全部通过（含项目/自动化仓库粘贴 `git clone ...` 后归一化断言及后续预检、提交 URL 断言）。
- 备份/回滚：`/root/polarstar-deploy/20261215-022005/`（两份 compose、`.env`、`polarstar-conf`、容器与旧镜像 inspect、`virsh-before.txt`、`DEPLOY`），另保留 `/opt/lightstar/docker-compose.yml.bak-20261215-022005`。回滚：节点 compose image 指回 `lightstar:2.1.0-polarstar-20261214-122834`，`docker tag lightstar:2.1.0-polarstar-20261215-021326 lightstar:2.1.0`，再 force-recreate `lightstar polarstar`。

### 11.49 2026-12-15 升级记录：254（管理面+节点）→ `...-20261215-022426`（Guest Interface IP Address 显示修复）

- 主机：254 管理面（10011）+ 节点（10010）；250 未动。
- 镜像：`lightstar:2.1.0-polarstar-20261215-022426`（id `3f9542c64ee7`，同时打 `lightstar:2.1.0`；版本 `2.1.0`，构建串 `8104fe7e-guest-ip`）。上一节点 `lightstar:2.1.0-polarstar-20261214-122834`（id `3e8542c8b8bc`）、上一管理面 `lightstar:2.1.0-polarstar-20261215-022005`（id `dd0eea74d8e2`）保留回滚。
- 根因：一是节点侧实例详情（`/api/v1/node/instances/{id}`、v1 instance detail、legacy instance/interface detail）只从 libvirt XML 构造接口，没有按 MAC 填 DHCP lease 的 `IpAddr`；二是 PolarStar 前端读取 `item.ipAddr`，而接口 schema 的 JSON 字段实际是 `ipaddr`，即使后端有值也显示 `—`。
- 修复：新增 `fillInstanceInterfaceIPs`，按 MAC（大小写不敏感）匹配 DHCP leases 并填充未设置的 `IpAddr`，保留已有值、无匹配保持空；接入 `localInstanceGet`、v1 instance Get/GetByName/SetOwner、legacy Instance.Get/Interface.Get。PolarStar `interfaceRow` 兼容读取 `item.ipaddr || item.ipAddr`；测试 mock 改为真实 `ipaddr` 字段。
- 构建：`git ls-files` 打包当前工作区已跟踪文件到 `/root/lightstar-build-20261215-022426/`，`Dockerfile.deploy` + `--build-arg COMMIT=8104fe7e-guest-ip`。
- 部署：`docker tag lightstar:2.1.0-polarstar-20261215-022426 lightstar:2.1.0`；节点 compose image 指到新 tag 后 force-recreate `lightstar polarstar`。
- 验证：两容器 healthy；10010/10011 `/api/health` 均返回 `2.1.0`/`8104fe7e-guest-ip`；节点二进制含 `fillInstanceInterfaceIPs`；镜像内 `polarstar-guest-detail.js` 的 sha256 与工作区一致；本地 `go test ./pkg/http/api -run TestFillInstance` 与 `LIGHTSTAR_TEST_CHROME_NO_SANDBOX=1 node tests/dashboard-polarstar.mjs` 通过。
- 备份/回滚：`/root/polarstar-deploy/20261215-022426/`（两份 compose、`.env`、`polarstar-conf`、容器与旧镜像 inspect、`virsh-before.txt`、`DEPLOY`），另保留 `/opt/lightstar/docker-compose.yml.bak-20261215-022426`。回滚：节点 compose image 指回 `lightstar:2.1.0-polarstar-20261214-122834`，`docker tag lightstar:2.1.0-polarstar-20261215-022005 lightstar:2.1.0`，再 force-recreate `lightstar polarstar`。

### 11.50 2026-12-15 升级记录：254（管理面+节点）→ `...-20261215-023121`（PolarStar Guest Diagnostics）

- 主机：254 管理面（10011）+ 节点（10010）；250 未动。
- 镜像：`lightstar:2.1.0-polarstar-20261215-023121`（id `993ec4743a30`，同时打 `lightstar:2.1.0`；版本 `2.1.0`，构建串 `8104fe7e-polar-diagnostics`）。上一节点 `lightstar:2.1.0-polarstar-20261214-122834`（id `3e8542c8b8bc`）、上一管理面 `lightstar:2.1.0-polarstar-20261215-022426`（id `3f9542c64ee7`）保留回滚。
- 内容：PolarStar Guest 详情页新增 **Diagnostics** 按钮与四页签诊断对话框（verdict/logs/drift/evidence bundles），复用 `DiagnosticsWid`；节点本地 facts/bundle API 通过 `ClusterGuestFactsApi`/`ClusterBundleApi` 走 `/api/v1/nodes/{node}/proxy/api/v1/...` 代理，日志下载、bundle 捕获/查看/删除、bootstrap rerun 均针对该节点。管理员或带 cluster token 的查看者显示按钮（密码 guest 账号暂不显示，因 manager 节点 proxy 限制）。节点侧 bundle 写接口允许 `node:instances:rw` service token（与 instance:rw 并列），供 manager proxy 捕获/删除 bundle。
- 构建：`git ls-files` 打包当前工作区已跟踪文件到 `/root/lightstar-build-20261215-023121/`，`Dockerfile.deploy` + `--build-arg COMMIT=8104fe7e-polar-diagnostics`。
- 部署：`docker tag lightstar:2.1.0-polarstar-20261215-023121 lightstar:2.1.0`；节点 compose image 指到新 tag 后 force-recreate `lightstar polarstar`。
- 验证：两容器 healthy；10010/10011 `/api/health` 均返回 `2.1.0`/`8104fe7e-polar-diagnostics`；镜像内 `polarstar-guest-detail.js`、`clusterapi.js`、`diagnostics.js` 的 sha256 与工作区一致；本地 `LIGHTSTAR_TEST_CHROME_NO_SANDBOX=1 node tests/dashboard-polarstar.mjs` 全部通过（新增 Guest Diagnostics 打开、verdict/logs 通过节点代理加载断言）。
- 备份/回滚：`/root/polarstar-deploy/20261215-023121/`（两份 compose、`.env`、`polarstar-conf`、容器与旧镜像 inspect、`virsh-before.txt`、`DEPLOY`），另保留 `/opt/lightstar/docker-compose.yml.bak-20261215-023121`。回滚：节点 compose image 指回 `lightstar:2.1.0-polarstar-20261214-122834`，`docker tag lightstar:2.1.0-polarstar-20261215-022426 lightstar:2.1.0`，再 force-recreate `lightstar polarstar`。

### 11.51 2026-12-15 升级记录：254（管理面+节点）→ `...-20261215-025726`（post-create 重新启用 cloud-init）

- 主机：254 管理面（10011）+ 节点（10010）；250 未动。
- 镜像：`lightstar:2.1.0-polarstar-20261215-025726`（id `5c6517e50529`，同时打 `lightstar:2.1.0`；版本 `2.1.0`，构建串 `8104fe7e-cloudinit-enable`）。上一节点 `lightstar:2.1.0-polarstar-20261214-122834`（id `3e8542c8b8bc`）、上一管理面 `lightstar:2.1.0-polarstar-20261215-023121`（id `993ec4743a30`）保留回滚。
- 内容：默认 post-create runner（`dist/script/post-create.sh`，嵌入二进制）及 `postcreate-debian.sh`/`postcreate-centos.sh` 模板新增 `enable_cloud_init`：若存在 `/etc/cloud/cloud-init.disabled` 则删除；对已安装的 `cloud-init-local/cloud-init/cloud-init-main/cloud-config/cloud-final/cloud-init.target` 做 `unmask` + `enable`（已启用/static 跳过）；检测 `/proc/cmdline` 的 `cloud-init=disabled` 时只告警，需手动改 bootloader。改动下次启动生效，新客户机的新 instance-id 会重新运行 cloud-init；同 instance-id 需 `cloud-init clean --logs` 后重启。`docs/automation/SKILL.md` 故障排查表补充说明。
- 构建：`git ls-files` 打包当前工作区已跟踪文件到 `/root/lightstar-build-20261215-025726/`，`Dockerfile.deploy` + `--build-arg COMMIT=8104fe7e-cloudinit-enable`。
- 部署：`docker tag lightstar:2.1.0-polarstar-20261215-025726 lightstar:2.1.0`；节点 compose image 指到新 tag 后 force-recreate `lightstar polarstar`。
- 验证：两容器 healthy；10010/10011 `/api/health` 均返回 `2.1.0`/`8104fe7e-cloudinit-enable`；节点二进制内嵌脚本含 `enable_cloud_init`；`go test ./pkg/bootstrap` 通过；三个 post-create 脚本 `bash -n` 通过。
- 备份/回滚：`/root/polarstar-deploy/20261215-025726/`（两份 compose、`.env`、`polarstar-conf`、容器与旧镜像 inspect、`virsh-before.txt`、`DEPLOY`），另保留 `/opt/lightstar/docker-compose.yml.bak-20261215-025726`。回滚：节点 compose image 指回 `lightstar:2.1.0-polarstar-20261214-122834`，`docker tag lightstar:2.1.0-polarstar-20261215-023121 lightstar:2.1.0`，再 force-recreate `lightstar polarstar`。

### 11.52 2026-12-15 升级记录：254（管理面+节点）→ `...-20261215-030146`（移除 cloud-init 重新启用逻辑）

- 主机：254 管理面（10011）+ 节点（10010）；250 未动。
- 镜像：`lightstar:2.1.0-polarstar-20261215-030146`（id `20c0184a44fd`，同时打 `lightstar:2.1.0`；版本 `2.1.0`，构建串 `8104fe7e-cloudinit-revert`）。上一节点 `lightstar:2.1.0-polarstar-20261214-122834`（id `3e8542c8b8bc`）、上一管理面 `lightstar:2.1.0-polarstar-20261215-025726`（id `5c6517e50529`）保留回滚。
- 内容：按评审意见移除 `enable_cloud_init` 实现——`dist/script/post-create.sh`、`postcreate-debian.sh`、`postcreate-centos.sh` 不再删除 `/etc/cloud/cloud-init.disabled` 或 unmask/enable cloud-init units；`docs/automation/SKILL.md` 移除对应故障排查说明。post-create 恢复仅执行阶段脚本与自定义命令。
- 构建：`git ls-files` 打包当前工作区已跟踪文件到 `/root/lightstar-build-20261215-030146/`，`Dockerfile.deploy` + `--build-arg COMMIT=8104fe7e-cloudinit-revert`。
- 部署：`docker tag lightstar:2.1.0-polarstar-20261215-030146 lightstar:2.1.0`；节点 compose image 指到新 tag 后 force-recreate `lightstar polarstar`。
- 验证：两容器 healthy；10010/10011 `/api/health` 均返回 `2.1.0`/`8104fe7e-cloudinit-revert`；节点二进制不再包含 `enable_cloud_init`（grep 计数 0）；`go test ./pkg/bootstrap` 通过。
- 备份/回滚：`/root/polarstar-deploy/20261215-030146/`（两份 compose、`.env`、`polarstar-conf`、容器与旧镜像 inspect、`virsh-before.txt`、`DEPLOY`），另保留 `/opt/lightstar/docker-compose.yml.bak-20261215-030146`。回滚：节点 compose image 指回 `lightstar:2.1.0-polarstar-20261214-122834`，`docker tag lightstar:2.1.0-polarstar-20261215-025726 lightstar:2.1.0`，再 force-recreate `lightstar polarstar`。

### 11.53 2026-12-15 升级记录：254（管理面+节点）→ `...-20261215-131231`（客户机磁盘导出为镜像）

- 主机：254 管理面（10011）+ 节点（10010）；250 未动。
- 镜像：`lightstar:2.1.0-polarstar-20261215-131231`（id `7af5a72d11e1`，同时打 `lightstar:2.1.0`；版本 `2.1.0`，构建串 `13e7d143-image-export`）。上一节点/管理面 `lightstar:2.1.0-polarstar-20261215-030146`（id `20c0184a44fd`）保留回滚。
- 内容：新增关机客户机磁盘导出镜像：`POST /api/v1/instance/{id}/export` 将所选系统盘经 `qemu-img convert` 展平为独立 qcow2 并注册进 images.json（linked clone backing 链被展平，客户机不变；运行中返回 409 `guest_active`；需 `instance:rw` + `image:rw`）。`starctl image export <name> --guest <id|name>`、Python SDK `guest_export_image`、节点 Dashboard 客户机详情页 **导出镜像** 对话框（导出中禁用按钮、成功提示、失败在弹窗显示）同步上线。
- 构建：`git ls-files` 加新增未跟踪文件（`pkg/http/api/v1_image_export.go`、`v1_image_export_test.go`、`pkg/http/static/js/widget/instance/imageexport.js`）打包到 `/root/lightstar-build-20261215-131231/`，`Dockerfile.deploy` + `--build-arg COMMIT=13e7d143-image-export`。
- 部署：`docker tag lightstar:2.1.0-polarstar-20261215-131231 lightstar:2.1.0`；`/opt/lightstar/docker-compose.yml` 节点 image 指到新 tag 后 `docker compose -f docker-compose.yml -f docker-compose.polarstar.yml up -d --force-recreate lightstar polarstar`。
- 验证：两容器 healthy；10010/10011 `/api/health` 均返回 `2.1.0`/`13e7d143-image-export`，`/ui/login` 均 200；`POST /api/v1/instance/foo/export` 返回 401（未注册路径为 404）；镜像内 `imageexport.js`、`guest.js` 的 sha256 与工作区一致；manager 日志 `cluster probe node-250/node-254 recovered`；升级前后 running 客户机 `dpdk-es9.01`、`ub24.2`、`ovs-case` 保持不变，其余 shut off 客户机未变；本地 Go 测试 `TestImageExport|TestSelectGuestExportDisk`、`go build ./...` 以及 JS/JSON 校验通过。
- 备份/回滚：`/root/polarstar-deploy/20261215-131231/`（两份 compose、`.env`、`polarstar-conf`、容器与旧镜像 inspect、`virsh-before.txt`、`DEPLOY`），另保留 `/opt/lightstar/docker-compose.yml.bak-20261215-131231`。回滚：节点 compose image 指回 `lightstar:2.1.0-polarstar-20261215-030146`，`docker tag lightstar:2.1.0-polarstar-20261215-030146 lightstar:2.1.0`，再 force-recreate `lightstar polarstar`。

### 11.54 2026-12-15 升级记录：254（管理面+节点）→ `...-20261215-131624`（导出磁盘设备下拉选择）

- 主机：254 管理面（10011）+ 节点（10010）；250 未动。
- 镜像：`lightstar:2.1.0-polarstar-20261215-131624`（id `37e20ab6a435`，同时打 `lightstar:2.1.0`；版本 `2.1.0`，构建串 `13e7d143-image-export-disk-select`）。上一节点/管理面 `lightstar:2.1.0-polarstar-20261215-131231`（id `7af5a72d11e1`）保留回滚。
- 内容：实例磁盘 schema 增加 `kind`（libvirt `device` 属性，`disk`/`cdrom`），`NewFromDiskXML` 保留该值；Dashboard 导出镜像对话框的磁盘设备从文本输入改为下拉选择，选项来自当前客户机磁盘并过滤 cdrom/ISO（有 `kind` 按 `kind=disk`，旧响应按 `.iso` 后缀兜底），默认第一块硬盘，选项显示设备名、文件名与格式。
- 构建：`git ls-files` 加新增未跟踪文件（含 `pkg/http/api/v1_image_export.go`、`pkg/http/static/js/widget/instance/imageexport.js`、`pkg/compute/schema_test.go`）打包到 `/root/lightstar-build-20261215-131624/`，`Dockerfile.deploy` + `--build-arg COMMIT=13e7d143-image-export-disk-select`。
- 部署：`docker tag lightstar:2.1.0-polarstar-20261215-131624 lightstar:2.1.0`；`/opt/lightstar/docker-compose.yml` 节点 image 指到新 tag 后 `docker compose -f docker-compose.yml -f docker-compose.polarstar.yml up -d --force-recreate lightstar polarstar`。
- 验证：两容器 healthy；10010/10011 `/api/health` 均返回 `2.1.0`/`13e7d143-image-export-disk-select`；`POST /api/v1/instance/foo/export` 返回 401（未注册路径 404）；镜像内 `imageexport.js`、`guest.js` 的 sha256 与工作区一致；升级前后 `dpdk-es9.01`、`ub24.2`、`ovs-case` 保持 running，其余关机客户机未变；本地 `go test ./pkg/compute`、`go test ./pkg/http/api -run 'TestImageExport|TestSelectGuestExportDisk'` 与 JS 语法检查通过。
- 备份/回滚：`/root/polarstar-deploy/20261215-131624/`（两份 compose、`.env`、`polarstar-conf`、容器与旧镜像 inspect、`virsh-before.txt`、`DEPLOY`），另保留 `/opt/lightstar/docker-compose.yml.bak-20261215-131624`。回滚：节点 compose image 指回 `lightstar:2.1.0-polarstar-20261215-131231`，`docker tag lightstar:2.1.0-polarstar-20261215-131231 lightstar:2.1.0`，再 force-recreate `lightstar polarstar`。

### 11.55 2026-12-15 升级记录：254（管理面+节点）→ `...-20261215-131820`（导出磁盘设备改为勾选）

- 主机：254 管理面（10011）+ 节点（10010）；250 未动。
- 镜像：`lightstar:2.1.0-polarstar-20261215-131820`（id `37bfe16208a8`，同时打 `lightstar:2.1.0`；版本 `2.1.0`，构建串 `13e7d143-image-export-disk-check`）。上一节点/管理面 `lightstar:2.1.0-polarstar-20261215-131624`（id `37e20ab6a435`）保留回滚。
- 内容：导出镜像对话框的磁盘设备从下拉改为**勾选列表**：列出当前客户机可导出的磁盘（显示设备名、文件名、格式，过滤 cdrom/ISO），首块磁盘默认勾选；单选语义，勾选另一块会取消其它项，始终保留一个勾选项。后端实例磁盘 `kind` 字段仍用于过滤 `device=cdrom` 的介质。
- 构建：`git ls-files` 加新增未跟踪文件（`pkg/http/api/v1_image_export.go`、`pkg/http/static/js/widget/instance/imageexport.js`、`pkg/compute/schema_test.go` 等）打包到 `/root/lightstar-build-20261215-131820/`，`Dockerfile.deploy` + `--build-arg COMMIT=13e7d143-image-export-disk-check`。
- 部署：`docker tag lightstar:2.1.0-polarstar-20261215-131820 lightstar:2.1.0`；`/opt/lightstar/docker-compose.yml` 节点 image 指到新 tag 后 `docker compose -f docker-compose.yml -f docker-compose.polarstar.yml up -d --force-recreate lightstar polarstar`。
- 验证：两容器 healthy；10010/10011 `/api/health` 均返回 `2.1.0`/`13e7d143-image-export-disk-check`；`POST /api/v1/instance/foo/export` 返回 401（未注册路径 404）；镜像内 `imageexport.js`、`guest.js` 的 sha256 与工作区一致；升级前后 `dpdk-es9.01`、`ub24.2`、`ovs-case` 保持 running，其余关机客户机未变；本地 `go test ./pkg/compute`、`go test ./pkg/http/api -run 'TestImageExport|TestSelectGuestExportDisk'` 与 JS 语法检查通过。
- 备份/回滚：`/root/polarstar-deploy/20261215-131820/`（两份 compose、`.env`、`polarstar-conf`、容器与旧镜像 inspect、`virsh-before.txt`、`DEPLOY`），另保留 `/opt/lightstar/docker-compose.yml.bak-20261215-131820`。回滚：节点 compose image 指回 `lightstar:2.1.0-polarstar-20261215-131624`，`docker tag lightstar:2.1.0-polarstar-20261215-131624 lightstar:2.1.0`，再 force-recreate `lightstar polarstar`。

### 11.56 2026-12-15 升级记录：254（管理面+节点）→ `...-20261215-132024`（Automation 导航 logo 默认不再高亮）

- 主机：254 管理面（10011）+ 节点（10010）；250 未动。
- 镜像：`lightstar:2.1.0-polarstar-20261215-132024`（id `b28f72379cf2`，同时打 `lightstar:2.1.0`；版本 `2.1.0`，构建串 `13e7d143-automation-logo-dim`）。上一节点/管理面 `lightstar:2.1.0-polarstar-20261215-131820`（id `37bfe16208a8`）保留回滚。
- 内容：左侧导航的 Automation Center 使用彩色渐变 `automation.svg`，原先未激活时也显示为高亮；现在 `.nav-logo` 默认 `filter: grayscale(1)` + `opacity: .92` 与其它灰色 `.bi` 图标一致，仅在 `nav-item:hover` 或 `nav-item.active` 时恢复原色/不透明度，并带 0.14s 过渡。
- 构建：`git ls-files` 加新增未跟踪文件打包到 `/root/lightstar-build-20261215-132024/`，`Dockerfile.deploy` + `--build-arg COMMIT=13e7d143-automation-logo-dim`。
- 部署：`docker tag lightstar:2.1.0-polarstar-20261215-132024 lightstar:2.1.0`；`/opt/lightstar/docker-compose.yml` 节点 image 指到新 tag 后 `docker compose -f docker-compose.yml -f docker-compose.polarstar.yml up -d --force-recreate lightstar polarstar`。
- 验证：两容器 healthy；10010/10011 `/api/health` 均返回 `2.1.0`/`13e7d143-automation-logo-dim`；10010/10011 线上 `main.css` 的 sha256 与工作区一致（`d4efdd16ef60…`）且包含 `.nav-logo` 的 grayscale/hover 规则；升级前后 `dpdk-es9.01`、`ub24.2`、`ovs-case` 保持 running，其余关机客户机未变。
- 备份/回滚：`/root/polarstar-deploy/20261215-132024/`（两份 compose、`.env`、`polarstar-conf`、容器与旧镜像 inspect、`virsh-before.txt`、`DEPLOY`），另保留 `/opt/lightstar/docker-compose.yml.bak-20261215-132024`。回滚：节点 compose image 指回 `lightstar:2.1.0-polarstar-20261215-131820`，`docker tag lightstar:2.1.0-polarstar-20261215-131820 lightstar:2.1.0`，再 force-recreate `lightstar polarstar`。

### 11.57 2026-12-15 升级记录：254 管理面 → `...-20261215-132353`（Catalog 分发的目标数据存储可勾选）

- 主机：254 管理面（10011）；节点 `lightstar` 仍为 `lightstar:2.1.0-polarstar-20261215-132024`，未重启；250 未动。
- 镜像：`lightstar:2.1.0-polarstar-20261215-132353`（id `cf2ec699a583`，同时打 `lightstar:2.1.0`；版本 `2.1.0`，构建串 `13e7d143-distribute-datastore-select`）。上一管理面 `lightstar:2.1.0-polarstar-20261215-132024`（id `b28f72379cf2`）保留回滚。
- 内容：Catalog 分发对话框的 **目标数据存储** 从文本输入改为下拉选择：打开对话框时请求 `/api/v1/cluster/datastores`，按当前目标节点过滤出数据存储并填入 `<select>`；默认选项“自动（优先同名，否则第一个可用）”保持原空值语义；切换目标节点会重新填充该节点的数据存储列表；secrets 分发仍隐藏该字段。
- 构建：`git ls-files` 加新增未跟踪文件打包到 `/root/lightstar-build-20261215-132353/`，`Dockerfile.deploy` + `--build-arg COMMIT=13e7d143-distribute-datastore-select`。
- 部署：`docker tag lightstar:2.1.0-polarstar-20261215-132353 lightstar:2.1.0`；只 force-recreate `polarstar`，节点 compose 未改。
- 验证：两容器 healthy；10010 `/api/health` 仍返回节点构建串 `13e7d143-automation-logo-dim`，10011 返回 `13e7d143-distribute-datastore-select`；10011 线上 `polarstar-catalog.js` 与 `zh-CN.json` 的 sha256 与工作区一致；manager 日志 `cluster probe node-250/node-254 recovered`；升级前后 `dpdk-es9.01`、`ub24.2`、`ovs-case` 保持 running，其余关机客户机未变；本地 `LIGHTSTAR_TEST_CHROME_NO_SANDBOX=1 node tests/dashboard-polarstar.mjs` 全部通过（含目标节点数据存储选项与提交 `datastore` 断言）。
- 备份/回滚：`/root/polarstar-deploy/20261215-132353/`（两份 compose、`.env`、`polarstar-conf`、容器与旧镜像 inspect、`virsh-before.txt`、`DEPLOY`）。回滚：`docker tag lightstar:2.1.0-polarstar-20261215-132024 lightstar:2.1.0`，再 force-recreate `polarstar`。

### 11.58 2026-12-15 升级记录：254 管理面 → `...-20261215-133022`（任务中心聚合 manager 分发任务）

- 主机：254 管理面（10011）；节点 `lightstar` 仍为 `lightstar:2.1.0-polarstar-20261215-132024`，未重启；250 未动。
- 镜像：`lightstar:2.1.0-polarstar-20261215-133022`（id `2697e5caa15b`，同时打 `lightstar:2.1.0`；版本 `2.1.0`，构建串 `13e7d143-distribute-task-center`）。上一管理面 `lightstar:2.1.0-polarstar-20261215-132353`（id `cf2ec699a583`）保留回滚。
- 内容：Catalog 任务中心同时展示节点任务与 manager 的 `ct-` 任务（catalog distribute、cluster environment create 等，node 列显示 `PolarStar`）；任务列表由 `GET /api/v1/cluster/node-tasks` + `GET /api/v1/cluster/tasks` 合并；新增 `DELETE /api/v1/cluster/tasks/{id}` 仅允许清理已结束的 `ct-` 任务记录（运行中返回 409 `task_active`，不取消执行、不删除资源）；`ClusterApi.tasks` 更名为 `clusterTasks` 避免与 V1Api 的提示容器字段冲突；勾选/删除 manager 任务走 manager 接口，节点任务仍走节点 proxy。
- 构建：`git ls-files` 加新增未跟踪文件打包到 `/root/lightstar-build-20261215-133022/`，`Dockerfile.deploy` + `--build-arg COMMIT=13e7d143-distribute-task-center`。
- 部署：`docker tag lightstar:2.1.0-polarstar-20261215-133022 lightstar:2.1.0`；只 force-recreate `polarstar`，节点 compose 未改。升级前检查 manager 无 pending/running 任务。
- 验证：两容器 healthy；10010 `/api/health` 仍返回 `13e7d143-automation-logo-dim`，10011 返回 `13e7d143-distribute-task-center`；10011 线上 `polarstar-catalog.js`、`clusterapi.js` 的 sha256 与工作区一致；manager 日志 `cluster probe node-250/node-254 recovered`；升级前后 `dpdk-es9.01`、`ub24.2`、`ovs-case` 保持 running，其余关机客户机未变；本地 `go test ./pkg/http/api -run 'TestClusterTaskDelete|TestClusterEnvironmentLifecycle'` 与 `LIGHTSTAR_TEST_CHROME_NO_SANDBOX=1 node tests/dashboard-polarstar.mjs` 全部通过（含 manager 任务行、运行中跳过勾选与 manager/节点混合批量删除断言）。
- 备份/回滚：`/root/polarstar-deploy/20261215-133022/`（两份 compose、`.env`、`polarstar-conf`、容器与旧镜像 inspect、`virsh-before.txt`、`DEPLOY`）。回滚：`docker tag lightstar:2.1.0-polarstar-20261215-132353 lightstar:2.1.0`，再 force-recreate `polarstar`。

### 11.59 2026-12-15 升级记录：254（管理面+节点）→ `...-20261215-134428`（导出磁盘设备改为下拉选择框）

- 主机：254 管理面（10011）+ 节点（10010）；250 未动。
- 镜像：`lightstar:2.1.0-polarstar-20261215-134428`（id `3f9667a3af08`，同时打 `lightstar:2.1.0`；版本 `2.1.0`，构建串 `13e7d143-export-disk-select-box`）。上一节点/管理面 `lightstar:2.1.0-polarstar-20261215-133022`（id `2697e5caa15b`）保留回滚。
- 内容：导出镜像对话框的磁盘设备改回**标准下拉选择框**（`<select name="disk">`），选项来自当前客户机可导出的磁盘（显示设备名、文件名、格式，过滤 cdrom/ISO），默认选中第一块可用磁盘；无可用磁盘时保留“默认：第一块硬盘”占位值。`schema.Disk.kind` 仍用于过滤光驱。
- 构建：`git ls-files` 加新增未跟踪文件打包到 `/root/lightstar-build-20261215-134428/`，`Dockerfile.deploy` + `--build-arg COMMIT=13e7d143-export-disk-select-box`。
- 部署：`docker tag lightstar:2.1.0-polarstar-20261215-134428 lightstar:2.1.0`；`/opt/lightstar/docker-compose.yml` 节点 image 指到新 tag 后 force-recreate `lightstar polarstar`（升级前 manager 无 pending/running 任务）。
- 验证：两容器 healthy；10010/10011 `/api/health` 均返回 `2.1.0`/`13e7d143-export-disk-select-box`；10010 线上 `imageexport.js` 的 sha256 与工作区一致；用浏览器实测客户机详情页导出对话框为下拉框，选项为 `vda · disk-0-8k4fuqlf.img · qcow2`、`vdb · disk-1-ercrdah4.img · qcow2`，默认 `vda`，切换后值为 `vdb`；升级前后 `dpdk-es9.01`、`ub24.2`、`ovs-case` 保持 running，其余关机客户机未变。
- 备份/回滚：`/root/polarstar-deploy/20261215-134428/`（两份 compose、`.env`、`polarstar-conf`、容器与旧镜像 inspect、`virsh-before.txt`、`DEPLOY`），另保留 `/opt/lightstar/docker-compose.yml.bak-20261215-134428`。回滚：节点 compose image 指回 `lightstar:2.1.0-polarstar-20261215-133022`，`docker tag lightstar:2.1.0-polarstar-20261215-133022 lightstar:2.1.0`，再 force-recreate `lightstar polarstar`。

### 11.60 2026-12-15 升级记录：254 管理面 → `...-20261215-135106`（PolarStar Environments 多选批量删除）

- 主机：254 管理面（10011）；节点 `lightstar` 仍为 `lightstar:2.1.0-polarstar-20261215-134428`，未重启；250 未动。
- 镜像：`lightstar:2.1.0-polarstar-20261215-135106`（id `f20159d79999`，同时打 `lightstar:2.1.0`；版本 `2.1.0`，构建串 `05849378-env-multiselect`）。上一管理面 `lightstar:2.1.0-polarstar-20261215-134428`（id `3f9667a3af08`）保留回滚。
- 内容：PolarStar Environments 列表对写权限会话（`cluster:rw` 或管理员）新增选择列、当前页全选与批量操作栏，唯一批量操作是 **删除**：只对 manager 托管且不处于 creating/deleting 的环境生效，节点本地环境自动跳过；一次确认后按顺序删除每个符合条件的受管环境，汇总 succeeded/skipped/failed 并清空选择；只读会话不渲染选择列与批量栏。行上带 `data-state`/`data-managed` 供筛选与行值判断，`rowValue` 保留 managed 标记。
- 构建：`git ls-files` 打包当前工作区到 `/root/lightstar-build-20261215-135106/`，`Dockerfile.deploy` + `--build-arg COMMIT=05849378-env-multiselect`。
- 部署：`docker tag lightstar:2.1.0-polarstar-20261215-135106 lightstar:2.1.0`；只 force-recreate `polarstar`，节点 compose 未改；升级前 manager 无 pending/running 任务。
- 验证：两容器 healthy；10010 `/api/health` 仍返回节点构建串 `13e7d143-export-disk-select-box`，10011 返回 `05849378-env-multiselect`；10011 线上 `polarstar-environments.js` 的 sha256 与工作区一致；manager 日志 `cluster probe node-250/node-254 recovered`；本地 `LIGHTSTAR_TEST_CHROME_NO_SANDBOX=1 node tests/dashboard-polarstar.mjs` 全部通过（含 Environments 写会话选择列、托管/非托管筛选、批量删除一次确认与 skipped 汇总断言）。
- 备份/回滚：`/root/polarstar-deploy/20261215-135106/`（两份 compose、`.env`、`polarstar-conf`、容器与旧镜像 inspect、`virsh-before.txt`、`DEPLOY`）。回滚：`docker tag lightstar:2.1.0-polarstar-20261215-134428 lightstar:2.1.0`，再 force-recreate `polarstar`。

### 11.61 2026-12-15 升级记录：254（管理面+节点）→ `...-20261215-141503`（模板磁盘单位默认 GiB）

- 主机：254 管理面（10011）+ 节点（10010）；250 未动。
- 镜像：`lightstar:2.1.0-polarstar-20261215-141503`（id `4c24abec7a78`，同时打 `lightstar:2.1.0`；版本 `2.1.0`，构建串 `1b14c7ee-template-disk-gib`）。上一节点/管理面 `lightstar:2.1.0-polarstar-20261215-135106`（id `f20159d79999`）保留回滚。
- 内容：节点 Dashboard 创建模板对话框与 PolarStar Catalog 添加模板对话框的 **最小磁盘** 字段新增单位选择框（GiB/MiB/TiB），默认 **GiB**；提交时拼成 `<n><unit>`（例如 `10GiB`），空值仍省略 `minDisk`；节点 Dashboard 默认数值仍为 10，PolarStar 添加模板默认输入为空但单位默认 GiB。i18n 新增 `disk unit`。
- 构建：`git ls-files` 打包当前工作区到 `/root/lightstar-build-20261215-141503/`，`Dockerfile.deploy` + `--build-arg COMMIT=1b14c7ee-template-disk-gib`。
- 部署：`docker tag lightstar:2.1.0-polarstar-20261215-141503 lightstar:2.1.0`；节点 compose image 指到新 tag 后 force-recreate `lightstar polarstar`（升级前 manager 无 pending/running 任务）。
- 验证：两容器 healthy；10010/10011 `/api/health` 均返回 `1b14c7ee-template-disk-gib`；10010 线上 `templatespage.js` 与 10011 线上 `polarstar-catalog.js` 的 sha256 与工作区一致；浏览器实测节点 Dashboard 创建模板对话框 `minDiskUnit` 默认 `GiB`，选项为 `GiB/MiB/TiB`，磁盘值 `10`；升级前后 `dpdk-es9.01`、`ub24.2`、`ovs-case` 保持 running，其余关机客户机未变；本地 `LIGHTSTAR_TEST_CHROME_NO_SANDBOX=1 node tests/dashboard-polarstar.mjs` 全部通过。
- 备份/回滚：`/root/polarstar-deploy/20261215-141503/`（两份 compose、`.env`、`polarstar-conf`、容器与旧镜像 inspect、`virsh-before.txt`、`DEPLOY`），另保留 `/opt/lightstar/docker-compose.yml.bak-20261215-141503`。回滚：节点 compose image 指回 `lightstar:2.1.0-polarstar-20261215-135106`，`docker tag lightstar:2.1.0-polarstar-20261215-135106 lightstar:2.1.0`，再 force-recreate `lightstar polarstar`。

### 11.62 2026-12-15 升级记录：254 管理面 → `...-20261215-142557`（PolarStar 任务详情）

- 主机：254 管理面（10011）；节点 `lightstar` 仍为 `lightstar:2.1.0-polarstar-20261215-141503`，未重启；250 未动。
- 镜像：`lightstar:2.1.0-polarstar-20261215-142557`（id `b32cf0c150fa`，同时打 `lightstar:2.1.0`；版本 `2.1.0`，构建串 `7ca87e86-task-details`）。上一管理面 `lightstar:2.1.0-polarstar-20261215-141503`（id `4c24abec7a78`）保留回滚。
- 内容：Catalog **任务中心** 的任务 ID 可点击打开只读任务详情弹窗，展示节点、任务 ID、操作、目标、状态（本地化）、阶段、用户、创建/开始/完成时间、错误码、进度条、失败原因和任务条目列表（节点任务与 manager `ct-` 任务共用）；任务详情不显示分发/删除操作按钮；聚合列表已含完整 Task 字段，无需额外请求，只读会话同样可查看。i18n 新增 `task items`、`task no items`、`error code`。
- 构建：`git ls-files` 打包当前工作区到 `/root/lightstar-build-20261215-142557/`，`Dockerfile.deploy` + `--build-arg COMMIT=7ca87e86-task-details`。
- 部署：`docker tag lightstar:2.1.0-polarstar-20261215-142557 lightstar:2.1.0`；只 force-recreate `polarstar`，节点 compose 未改；升级前 manager 无 pending/running 任务。
- 验证：两容器 healthy；10010 `/api/health` 仍返回 `1b14c7ee-template-disk-gib`，10011 返回 `7ca87e86-task-details`；10011 线上 `polarstar-catalog.js`、`zh-CN.json` 的 sha256 与工作区一致；manager 日志 `cluster probe node-250/node-254 recovered`；本地 `LIGHTSTAR_TEST_CHROME_NO_SANDBOX=1 node tests/dashboard-polarstar.mjs` 全部通过（含 manager 任务详情字段、进度条、条目列表与无操作按钮断言）。
- 备份/回滚：`/root/polarstar-deploy/20261215-142557/`（两份 compose、`.env`、`polarstar-conf`、容器与旧镜像 inspect、`virsh-before.txt`、`DEPLOY`）。回滚：`docker tag lightstar:2.1.0-polarstar-20261215-141503 lightstar:2.1.0`，再 force-recreate `polarstar`。

### 11.63 2026-12-15 升级记录：254（管理面+节点）→ `...-20261215-145021`（客户机 CPU 模式默认 host-passthrough）

- 主机：254 管理面（10011）+ 节点（10010）；250 未动。
- 镜像：`lightstar:2.1.0-polarstar-20261215-145021`（id `3b77f1c62e15`，同时打 `lightstar:2.1.0`；版本 `2.1.0`，构建串 `3a08791e-cpu-compat`）。上一节点 `lightstar:2.1.0-polarstar-20261215-141503`（id `4c24abec7a78`）、上一管理面 `lightstar:2.1.0-polarstar-20261215-142557`（id `b32cf0c150fa`）保留回滚。
- 内容：`Instance2XML` 在调用方未指定 `cpuMode` 时不再省略 `<cpu>`，默认 `mode='host-passthrough'`（同时保留显式指定的 `host-model` 等模式），使客户机可继承宿主机的 x86-64-v2 指令集，避免 EL9 镜像因 glibc `CPU does not support x86-64-v2` 导致 PID 1 退出、内核 panic；所有创建路径（v1/旧版实例接口、集群节点、PolarStar 环境、模板实例化）统一受益。新增 `TestInstance2XMLCpuMode` 覆盖默认值与显式值。254 宿主机为 Dell R710 / Xeon X5650，`/proc/cpuinfo` 含 `cx16 lahf_lm popcnt sse4_1 sse4_2 ssse3`，满足 v2 基线。
- 构建：`git ls-files` 加新增 `pkg/http/api/instance_cpu_test.go` 打包到 `/root/lightstar-build-20261215-145021/`，`Dockerfile.deploy` + `--build-arg COMMIT=3a08791e-cpu-compat --build-arg DATE=2026-12-15T06:50:36+0000`。
- 部署：`docker tag lightstar:2.1.0-polarstar-20261215-145021 lightstar:2.1.0`；`/opt/lightstar/docker-compose.yml` 节点 image 指到新 tag 后 `docker compose -f docker-compose.yml -f docker-compose.polarstar.yml up -d --force-recreate lightstar polarstar`。
- 验证：两容器 healthy；10010/10011 `/api/health` 均返回 `2.1.0`/`3a08791e-cpu-compat`，`/ui/login` 均 200；manager 日志 `cluster probe node-250/node-254 recovered`；升级前后 `dpdk-es9.01`、`ub24.2`、`ovs-r2` 保持 running，其余关机客户机未变；本地 `go test ./pkg/http/api -count=1` 通过。
- 备份/回滚：`/root/polarstar-deploy/20261215-145021/`（两份 compose、`.env`、`polarstar-conf`、容器与旧镜像 inspect、`virsh-before.txt`、`DEPLOY`），另保留 `/opt/lightstar/docker-compose.yml.bak-20261215-145021`。回滚：`docker tag lightstar:2.1.0-polarstar-20261215-142557 lightstar:2.1.0`，恢复该目录 `docker-compose.yml`（节点镜像指回 `lightstar:2.1.0-polarstar-20261215-141503`），再 force-recreate `lightstar polarstar`。

### 11.64 2026-12-15 升级记录：254 管理面 → `...-20261215-155938`（PolarStar 环境复制）

- 主机：254 管理面（10011）；节点 `lightstar` 为 `lightstar:2.1.0-polarstar-20261215-145021`（构建串 `3a08791e-cpu-compat`），本次未重启；250 未动。
- 镜像：`lightstar:2.1.0-polarstar-20261215-155938`（id `f401615b767c`，同时打 `lightstar:2.1.0`；版本 `2.1.0`，构建串 `3a08791e-env-clone`）。上一管理面 `lightstar:2.1.0-polarstar-20261215-145021`（id `3b77f1c62e15`）保留回滚。
- 内容：PolarStar Environments 的受管环境在列表详情弹窗与详情页提供 **复制环境** 按钮（`cluster:rw` 或管理员）：弹窗显示源环境名并预填 `<name>-copy`，只需填写新名称后调用 `POST /api/v1/cluster/environments/{name}/clone`，由 backend 在同一节点复制模板、项目、克隆方式、部署密钥与 SSH 公钥并排队为 manager `ct-` 任务；成功后提示 `Environment clone queued · task <id>` 并刷新列表；节点本地环境不显示复制入口；只读会话无写入口。新增 i18n `environment clone queued`。
- 构建：`git ls-files` 打包当前工作区到 `/root/lightstar-build-20261215-155938/`，`Dockerfile.deploy` + `--build-arg COMMIT=3a08791e-env-clone`。
- 部署：`docker tag lightstar:2.1.0-polarstar-20261215-155938 lightstar:2.1.0`；只 force-recreate `polarstar`，节点 compose 未改；升级前 manager 无 pending/running 任务。
- 验证：两容器 healthy；10010 `/api/health` 返回节点构建串 `3a08791e-cpu-compat`，10011 返回 `3a08791e-env-clone`；10011 线上 `polarstar-environments.js`、`zh-CN.json` 的 sha256 与工作区一致；manager 日志 `cluster probe node-250/node-254 recovered`；本地 `LIGHTSTAR_TEST_CHROME_NO_SANDBOX=1 node tests/dashboard-polarstar.mjs` 全部通过（含详情弹窗复制入口、默认副本名、提交新名称与排队任务提示断言）。
- 备份/回滚：`/root/polarstar-deploy/20261215-155938/`（两份 compose、`.env`、`polarstar-conf`、容器与旧镜像 inspect、`virsh-before.txt`、`DEPLOY`）。回滚：`docker tag lightstar:2.1.0-polarstar-20261215-145021 lightstar:2.1.0`，再 force-recreate `polarstar`。

### 11.65 2026-12-15 升级记录：254 管理面 → `...-20261215-161656`（修复 PolarStar 环境复制携带 template+image）

- 问题：PolarStar 复制环境时 manager 把源记录的 `spec.template` 和由节点解析出的 `spec.image` 一起转发给节点，节点 `prepareEnvironmentPlan` 对 `template != "" && image != ""` 返回 422 `invalid_template`（`template and image cannot be combined; template is the preferred source`）。节点本地的 `EnvironmentClone` 已经会在 template 非空时清空 image，manager 的 `CloneClusterEnvironment` 之前漏了这一步。
- 修复：`pkg/http/api/cluster_environment.go` 的 `CloneClusterEnvironment` 在构造克隆请求后，若 `Template` 非空则把 `Image` 置空，只复制模板；与节点本地 clone 行为一致。
- 测试：`pkg/http/api/cluster_environment_test.go` 的节点桩增加 template+image 组合返回 422 的真实约束；新增 `TestClusterEnvironmentCloneDropsResolvedImage`，源记录同时带 template/image，断言 clone 202、生成记录为 ready 且发送给节点的 spec 只保留 template、`Image` 为空。`GOCACHE="$PWD/.gocache" GOFLAGS=-mod=vendor GOPROXY=off go test ./pkg/http/api -run 'TestClusterEnvironment' -count=1` 通过。
- 主机：254 管理面（10011）；节点 `lightstar` 仍为 `lightstar:2.1.0-polarstar-20261215-145021`（构建串 `3a08791e-cpu-compat`），本次未重启；250 未动。
- 镜像：`lightstar:2.1.0-polarstar-20261215-161656`（id `bc0521a3a7ab`，同时打 `lightstar:2.1.0`；版本 `2.1.0`，构建串 `05aa6ac8-env-clone-template`）。上一管理面 `lightstar:2.1.0-polarstar-20261215-155938`（id `f401615b767c`）保留回滚。
- 构建/部署：`git ls-files` 打包当前工作区到 `/root/lightstar-build-20261215-161656/`，`Dockerfile.deploy` + `--build-arg COMMIT=05aa6ac8-env-clone-template`；`docker tag ... lightstar:2.1.0` 后只 force-recreate `polarstar`；升级前 manager 无 pending/running 任务。
- 验证：两容器 healthy；10010 `/api/health` 返回 `3a08791e-cpu-compat`，10011 返回 `05aa6ac8-env-clone-template`；manager 日志 `cluster probe node-250/node-254 recovered`。
- 备份/回滚：`/root/polarstar-deploy/20261215-161656/`。回滚：`docker tag lightstar:2.1.0-polarstar-20261215-155938 lightstar:2.1.0`，再 force-recreate `polarstar`。

### 11.66 2026-12-15 升级记录：254 管理面 → `...-20261215-162030`（PolarStar 模板多网卡）

- 主机：254 管理面（10011）；节点 `lightstar` 仍为 `lightstar:2.1.0-polarstar-20261215-145021`（构建串 `3a08791e-cpu-compat`），本次未重启；250 未动。
- 镜像：`lightstar:2.1.0-polarstar-20261215-162030`（id `efe19e8644bf`，同时打 `lightstar:2.1.0`；版本 `2.1.0`，构建串 `fc614299-template-multi-nic`）。上一管理面 `lightstar:2.1.0-polarstar-20261215-161656`（id `bc0521a3a7ab`）保留回滚。
- 内容：PolarStar Catalog 的 **添加模板** 弹窗把单个 bridge 输入替换为多网络接口列表：默认一行 `virbr0`，每行填写网桥名并携带删除按钮，**添加网络接口** 可增行（最多 8 个），提交时把每个非空行转成 `{source, model:"virtio"}` 的 `interfaces` 数组；只有一行时删除按钮禁用，空行不提交。节点 Dashboard 创建模板此前已支持多网卡，管理器侧与之对齐。
- 构建：`git ls-files` 打包当前工作区到 `/root/lightstar-build-20261215-162030/`，`Dockerfile.deploy` + `--build-arg COMMIT=fc614299-template-multi-nic`。
- 部署：`docker tag lightstar:2.1.0-polarstar-20261215-162030 lightstar:2.1.0`；只 force-recreate `polarstar`，节点 compose 未改；升级前 manager 无 pending/running 任务。
- 验证：两容器 healthy；10010 `/api/health` 返回 `3a08791e-cpu-compat`，10011 返回 `fc614299-template-multi-nic`；10011 线上 `polarstar-catalog.js` sha256 与工作区一致；manager 日志 `cluster probe node-250/node-254 recovered`；本地 `LIGHTSTAR_TEST_CHROME_NO_SANDBOX=1 node tests/dashboard-polarstar.mjs` 全部通过（含默认单网卡行、添加第二行 `br1` 与提交两个 `virtio` 接口断言）。
- 备份/回滚：`/root/polarstar-deploy/20261215-162030/`。回滚：`docker tag lightstar:2.1.0-polarstar-20261215-161656 lightstar:2.1.0`，再 force-recreate `polarstar`。

### 11.67 2026-12-15 升级记录：254 节点 → `...-20261215-162321`（修复 bootstrap 串口镜像导致 cloud-final 失败）

- 问题：`ovs-r4` 的 `journalctl -u cloud-final` 显示 `tee: /dev/ttyS0: Input/output error`，随后 `scripts_user` 模块失败、`cloud-final.service` 退出 1。原因：bootstrap 脚本用 `exec > >(tee -a <log> /dev/ttyS0)` 同步写串口；`/dev/ttyS0` 对 root 可写但实际写入返回 EIO，tee 失败使包装脚本退出非零，cloud-init 将 `scripts_user` 判为失败。日志文件本身可能仍已写入，但 guest 引导状态被误报失败。
- 修复：`pkg/bootstrap/bootstrap.go` 的 console 镜像改为按行独立写入日志与串口（`while IFS= read -r line`，两处 `2>/dev/null || true`），串口设备写入失败不再中断脚本或影响退出码，日志仍持续写入；无串口时保持仅追加日志文件。`pkg/bootstrap/bootstrap_test.go` 更新脚本断言。`go test ./pkg/bootstrap -count=1` 通过。
- 主机：254 节点（10010）升级；管理面 `polarstar` 未重启（运行镜像仍为 `20261215-162030`，构建串 `fc614299-template-multi-nic`）；250 未动。
- 镜像：`lightstar:2.1.0-polarstar-20261215-162321`（id `291e4e85cd0b`，同时打 `lightstar:2.1.0`；版本 `2.1.0`，构建串 `ab920a68-bootstrap-console`）。上一节点镜像 `lightstar:2.1.0-polarstar-20261215-145021`（id `3b77f1c62e15`）保留回滚。
- 构建/部署：`git ls-files` 打包当前工作区到 `/root/lightstar-build-20261215-162321/`；`Dockerfile.deploy` + `--build-arg COMMIT=ab920a68-bootstrap-console`；更新 `/opt/lightstar/docker-compose.yml` 节点 image 后只 force-recreate `lightstar`；升级前节点/管理面任务为空。
- 验证：两容器 healthy；10010 `/api/health` 返回 `ab920a68-bootstrap-console`，10011 仍返回 `fc614299-template-multi-nic`；`virsh list --all` 的 10 台客户机（`build-es`、`dpdk-es8.01`、`dpdk-es9.01`、`dpdk-es9.02`、`k8s.1`、`k8s.2`、`ovs-r4`、`ovs-r4-copy`、`ub24.2`、`ubu24.1`）保持原状。
- 备注：已有客户机（如 `ovs-r4`）的 cloud-init user-data 已烘焙在 seed ISO 中，需要执行 bootstrap rerun（Dashboard 环境/客户机诊断的重新运行引导，`POST /api/v1/environment/{name}/bootstrap/rerun` 或 `/api/v1/instance/{id}/bootstrap/rerun`）或重建环境，才会使用新脚本。
- 备份/回滚：`/root/polarstar-deploy/20261215-162321/`，另保留 `/opt/lightstar/docker-compose.yml.bak-20261215-162321`。回滚：节点 compose image 指回 `lightstar:2.1.0-polarstar-20261215-145021`，`docker tag lightstar:2.1.0-polarstar-20261215-145021 lightstar:2.1.0`，再 force-recreate `lightstar`。

### 11.68 2026-12-15 升级记录：254 节点 → `...-20261215-164554`（bootstrap rerun 克隆前备份已存在目录）

- 问题：bootstrap rerun 时项目 checkout 目录 `/home/root/repo` 已存在但没有 `.git`（或不是完整 checkout），`git clone` 报 `fatal: destination path '/home/root/repo' already exists and is not an empty directory`，`stage=clone` 失败。
- 修复：`pkg/bootstrap/bootstrap.go` 在 rerun 分支中保留完整 checkout 的复用逻辑（存在 `dest/.git` 时继续复用）；否则如果目标路径存在且非空（包括不是目录的情况），先 `mv` 到 `<dest>.bak-<UTC timestamp>`（同秒冲突时追加 PID），再执行 clone。空目录仍直接 clone。备份保留旧目录内容，不删除数据。
- 测试：`pkg/bootstrap/bootstrap_test.go` 新增 `TestRerunScriptBacksUpNonEmptyCheckout`，验证非空目录被移动到 `.bak-*`、内容保留且 clone 目标重新创建；原有 rerun 复用/空目录/首次 clone 测试继续通过。`go test ./pkg/bootstrap -count=1` 通过。
- 主机：254 节点（10010）升级；管理面 `polarstar` 未重启（运行镜像仍为 `20261215-162030`，构建串 `fc614299-template-multi-nic`）；250 未动。
- 镜像：`lightstar:2.1.0-polarstar-20261215-164554`（id `03e837efc19c`，同时打 `lightstar:2.1.0`；版本 `2.1.0`，构建串 `dbc36eb6-clone-backup`）。上一节点镜像 `lightstar:2.1.0-polarstar-20261215-162321`（id `291e4e85cd0b`）保留回滚。
- 构建/部署：`git ls-files` 打包当前工作区到 `/root/lightstar-build-20261215-164554/`；`Dockerfile.deploy` + `--build-arg COMMIT=dbc36eb6-clone-backup`；更新 `/opt/lightstar/docker-compose.yml` 节点 image 后只 force-recreate `lightstar`；升级前节点/管理面任务为空。
- 验证：两容器 healthy；10010 `/api/health` 返回 `dbc36eb6-clone-backup`，10011 仍返回 `fc614299-template-multi-nic`；`virsh list --all` 的客户机（`build-es`、`dpdk-es8.01`、`dpdk-es9.01`、`dpdk-es9.02`、`k8s.1`、`k8s.2`、`ovs-r4-1`、`ovs-r4-copy`、`ub24.2`、`ubu24.1`）保持原状。
- 备份/回滚：`/root/polarstar-deploy/20261215-164554/`，另保留 `/opt/lightstar/docker-compose.yml.bak-20261215-164554`。回滚：节点 compose image 指回 `lightstar:2.1.0-polarstar-20261215-162321`，`docker tag lightstar:2.1.0-polarstar-20261215-162321 lightstar:2.1.0`，再 force-recreate `lightstar`。

### 11.69 2026-12-15 升级记录：254 节点 → `...-20261215-165746`（修复 bootstrap rerun 未触发：guest-exec 被禁用时回退 SSH）

- 问题：`ovs-r4-1` 点击/调用 bootstrap rerun 返回 `200 {"status":"rerunning"}` 以外没有实际启动；随后排查发现 `POST .../bootstrap/rerun` 返回 409，`virsh qemu-agent-command ... guest-exec` 报 `Command guest-exec has been disabled: the command is not allowed`。ES9 镜像的 qemu-guest-agent 禁用了 `guest-exec`（以及 `guest-file-*`），但保留了 `guest-ssh-add-authorized-keys`/`guest-ssh-remove-authorized-keys`、`guest-ping` 等命令，所以 rerun 无法通过 guest agent 执行脚本。之前页面的 rerun 调用已被记录（08:53/08:54），但没有新 bootstrap 日志。
- 修复：`pkg/compute/agent.go` 新增 `GuestAddSSHKeys`/`GuestRemoveSSHKeys`（通过 qemu-guest-agent 的 `guest-ssh-add/remove-authorized-keys`，JSON 参数正确转义）；`pkg/http/api/v1_diagnostics.go` 在 `GuestExec` 失败且错误包含 `guest-exec` 时，通过 `guestAddress` 获取 guest IP，使用 `ssh-keygen` 生成临时 ed25519 密钥，经 guest agent 安装到 guest 用户（默认 root/模板登录用户），`ssh` 预检登录成功后异步通过 SSH 执行与 guest agent 相同的 `RerunCommand`（stdin 传入 `/bin/sh -s`），结束后移除临时公钥并删除本地临时目录。其他 guest-exec 错误仍直接报错，避免掩盖真实问题。
- 验证：`GOCACHE="$PWD/.gocache" GOFLAGS=-mod=vendor GOPROXY=off go test ./pkg/compute ./pkg/http/api -count=1` 通过（全量 API 约 118s）。在 254 上部署后实际调用 `POST /api/v1/environment/ovs-r4-1/bootstrap/rerun` 返回 200 `{"status":"rerunning"}`，新 bootstrap 日志出现（start 08:59:27Z、clone 复用/克隆、stage=clone done、post-create running），证明 rerun 已触发；本次运行随后在 `10-prepare.sh` 失败（`yum-builddep /tmp/tmp.XXXX` 无 `.spec` 后缀，guest 内 `/home/root/star-auto` 仍是旧提交 d17d85a，远端最新 eb90ea8 已修复该处），属于 guest 内自动化仓库未更新，不是 rerun 未触发。
- 主机：254 节点（10010）升级；管理面 `polarstar` 未重启（运行镜像仍为 `20261215-162030`，构建串 `fc614299-template-multi-nic`）；250 未动。调用 rerun 前 `/home/root/repo` 已按 11.68 逻辑移动备份并重新克隆。
- 镜像：`lightstar:2.1.0-polarstar-20261215-165746`（id `4cc73d414bc4`，同时打 `lightstar:2.1.0`；版本 `2.1.0`，构建串 `d0cf3e34-rerun-ssh`）。上一节点镜像 `lightstar:2.1.0-polarstar-20261215-164554`（id `03e837efc19c`）保留回滚。
- 构建/部署：`git ls-files` 打包当前工作区到 `/root/lightstar-build-20261215-165746/`；`Dockerfile.deploy` + `--build-arg COMMIT=d0cf3e34-rerun-ssh`；更新 `/opt/lightstar/docker-compose.yml` 节点 image 后只 force-recreate `lightstar`；升级前节点/管理面任务为空。
- 备份/回滚：`/root/polarstar-deploy/20261215-165746/`，另保留 `/opt/lightstar/docker-compose.yml.bak-20261215-165746`。回滚：节点 compose image 指回 `lightstar:2.1.0-polarstar-20261215-164554`，`docker tag lightstar:2.1.0-polarstar-20261215-164554 lightstar:2.1.0`，再 force-recreate `lightstar`。

### 11.70 2026-12-15 升级记录：254（管理面+节点）→ `...-20261215-170555`（按需求移除 SSH 回退，改为明确反馈 rerun 错误）

- 调整：按用户要求“不需要 ssh，只要能反馈错误就行”，撤销 11.69 引入的临时 SSH 公钥 + SSH 执行回退（恢复 `pkg/compute/agent.go`，移除 `startBootstrapSSH`/`sshGuestArgs`）；`rerunBootstrap` 在 `guest-exec` 被禁用时返回简洁的 `409 guest_exec_disabled`：`guest-exec is disabled by the guest agent; enable it in the guest to rerun the bootstrap`，不再返回包含整段 virsh payload 的长错误。
- UI：`pkg/http/static/js/widget/instance/diagnostics.js` 的 rerun 失败回调把错误显示在 verdict 页签顶部的 `[data-rerun-error]` 红色提示和底部状态行，恢复 Rerun 按钮并解除禁用；即使没有宿主页面的 `onError` 处理（节点 Guest 详情/PolarStar Guest 详情），错误也能看到。i18n 新增 `rerun bootstrap failed`。
- 验证：`node --check`、JSON 校验、`go test ./pkg/http/api -run 'TestV1Rerun|TestV1Diagnostics' -count=1` 通过；254 线上调用 `POST /api/v1/environment/ovs-r4-1/bootstrap/rerun` 返回 409 `guest_exec_disabled`（142 字节简洁响应）；浏览器实测节点 Dashboard Guest Diagnostics 点击 Rerun 后 verdict 显示 `Rerun bootstrap failed: guest-exec is disabled by the guest agent; enable it in the guest to rerun the bootstrap`，状态行同样显示且按钮恢复可用。
- 主机：254 管理面（10011）+ 节点（10010）；250 未动。镜像：`lightstar:2.1.0-polarstar-20261215-170555`（id `c37a26ece6b3`，同时打 `lightstar:2.1.0`；版本 `2.1.0`，构建串 `59fd744a-rerun-error`）。上一镜像 `lightstar:2.1.0-polarstar-20261215-165746`（id `4cc73d414bc4`）保留回滚。
- 构建/部署：`git ls-files` 打包当前工作区到 `/root/lightstar-build-20261215-170555/`；`Dockerfile.deploy` + `--build-arg COMMIT=59fd744a-rerun-error`；节点 compose image 指到新 tag 后 force-recreate `lightstar polarstar`（升级前 manager 无 pending/running 任务）。
- 备份/回滚：`/root/polarstar-deploy/20261215-170555/`，另保留 `/opt/lightstar/docker-compose.yml.bak-20261215-170555`。回滚：节点 compose image 指回 `lightstar:2.1.0-polarstar-20261215-165746`，`docker tag lightstar:2.1.0-polarstar-20261215-165746 lightstar:2.1.0`，再 force-recreate `lightstar polarstar`。

### 11.71 2026-12-15 升级记录：254 管理面+节点（PolarStar Guest Image Export）

- 内容：PolarStar Guest 详情页（`#/guests/<node>/<uuid>`）新增写权限可见的 **Export Image** 按钮，复用节点 Dashboard 的共享 `ImageExportWid`：
  - `ImageExportWid` 支持可选 `datastores`/`datastoresLoader`，PolarStar 传入管理面聚合数据存储中过滤到该客户机所属节点的列表；磁盘下拉来自客户机详情 `disks`，仍过滤 CD-ROM 并默认第一块硬盘；
  - 提交经 manager 节点代理 `POST /api/v1/nodes/{node}/proxy/api/v1/instance/{uuid}/export`，成功后提示 `Image exported: <name>` 并刷新 PolarStar stats；运行中客户的返回 409 `guest_active` 显示在导出对话框。
  - `ClusterApi.exportInstanceImage` 走 manager 代理；`proxyLongWrite` 将 `/api/v1/instance/{id}/export` 识别为长写请求，使用无响应头超时的长客户端以支持 qemu-img 转换。
  - 节点导出权限修正：`v1_image_export.go` 同时接受 `instance:rw` 或 `node:instances:rw`（manager node-service token 持有后者），测试覆盖 node-instances token 成功导出；没有前者会导致 manager 代理导出报 `node rejected the service token`（实测日志为节点 403 `instance:rw scope required`）。
  - 管理面节点服务 token 已确认含 `image:rw` 与 `node:instances:rw`。
- 验证：`node --check`、`LIGHTSTAR_TEST_CHROME_NO_SANDBOX=1 node tests/dashboard-polarstar.mjs` 全通过（含导出按钮、仅列出 node-a 的 store-a、磁盘下拉、提交 payload 与 `Image exported` 提示）；`go test ./pkg/http/api -run 'TestProxyLongWrite|TestImageExport' -count=1` 通过。
- 管理面镜像：`lightstar:2.1.0-polarstar-20261215-171018`（id `cca671f61f25`，构建串 `44d4a26c-polar-image-export`），只 force-recreate `polarstar`。
- 节点镜像：`lightstar:2.1.0-polarstar-20261215-171255`（id `02b2f87b18fa`，同时打 `lightstar:2.1.0`，构建串 `44d4a26c-node-export-scope`），更新节点 compose 后只 force-recreate `lightstar`。两容器 healthy；10011 代理实测运行中客户机导出返回节点 409 `guest_active`（权限已通过），不再报 `node rejected the service token`。
- 备份/回滚：`/root/polarstar-deploy/20261215-171018/` 与 `/root/polarstar-deploy/20261215-171255/`。管理面回滚 `docker tag lightstar:2.1.0-polarstar-20261215-170555 lightstar:2.1.0` 再 force-recreate `polarstar`；节点 compose image 指回 `lightstar:2.1.0-polarstar-20261215-170555` 再 force-recreate `lightstar`。

### 11.72 2026-12-16 升级记录：254 管理面 → `...-20261216-110549`（环境 B1 多 VM）

- 内容：实现 Phase B1 单节点多 VM 环境：
  - `schema.ClusterEnvironmentMember` 增加 `resources`；
  - `prepareClusterEnvironment` 支持 `members[]` 多成员（不传 members 仍为隐式单成员），成员名唯一校验（`invalid_member`）、成员模板/镜像/克隆/资源可覆盖或继承顶层、成员必须共享一个节点（跨节点 `unsupported_topology`）、`<环境>-<成员>` 作为节点环境/客户机名（单成员保持环境名）；
  - `runClusterEnvironmentCreate` 按成员顺序调用节点 automation 创建，记录每个成员 instance/instanceName/state，任务进度按成员推进；后续成员失败时清理已创建成员并把记录/成员标 failed；
  - 删除遍历全部成员并按成员环境名回收；克隆复制全部成员（单成员克隆保持旧行为）；`mergeManagedClusterEnvironments` 隐藏所有成员对应的节点本地环境，避免未托管重复项；
  - PolarStar 创建环境弹窗环境基本信息页新增成员列表：最多按需添加额外成员行（成员名/模板/克隆方式），第一成员沿用顶部模板与克隆方式；无额外成员时请求保持原扁平结构；i18n 新增成员提示/校验文案；详情页已有成员表显示多成员状态/实例/错误。
- 测试：`GOCACHE="$PWD/.gocache" GOFLAGS=-mod=vendor GOPROXY=off go test ./pkg/http/api -run 'TestClusterEnvironment|TestMergeManagedClusterEnvironments' -count=1` 通过（含多成员生命周期、克隆、失败清理、成员隐藏、非法成员/跨节点节点校验）；`node --check` 与 `LIGHTSTAR_TEST_CHROME_NO_SANDBOX=1 node tests/dashboard-polarstar.mjs` 全部通过（含新增成员行与 `members[]` 请求断言）。
- 镜像：`lightstar:2.1.0-polarstar-20261216-110549`（id `e753bb611efd`，同时打 `lightstar:2.1.0`；版本 `2.1.0`，构建串 `9c420b80-env-multivm`）。只 force-recreate `polarstar`；节点仍为 `lightstar:2.1.0-polarstar-20261215-171255`（构建串 `44d4a26c-node-export-scope`），未重启。
- 验证：两容器 healthy；10010 `/api/health` 返回 `44d4a26c-node-export-scope`，10011 返回 `9c420b80-env-multivm`；10011 线上 `polarstar-environments.js` sha256 与工作区一致；manager 日志 `cluster probe node-250/node-254 recovered`。
- 备份/回滚：`/root/polarstar-deploy/20261216-110549/`。管理面回滚 `docker tag lightstar:2.1.0-polarstar-20261215-171018 lightstar:2.1.0` 再 force-recreate `polarstar`。

### 11.73 2026-12-16 升级记录：254 管理面 → `...-20261216-111301`（PolarStar 诊断日志每 10 秒自动刷新）

- 内容：共享 `DiagnosticsWid` 新增日志自动刷新：打开 Diagnostics 弹窗后启动 10 秒 `setInterval`，仅在当前选中的是 **Logs** 页签且弹窗仍打开时调用 `loadLogs()`（重新读取日志索引并刷新当前选中日志），关闭弹窗时 `clearInterval`；崩溃/不存在页签/切换页签不会阻止下一次刷新，初始加载和手动 Refresh 行为不变。
- 测试：`tests/dashboard-polarstar.mjs` 在打开 Diagnostics 前记录 `window.setInterval` 间隔，断言存在 `10000` 毫秒定时器；`node --check` 与 `LIGHTSTAR_TEST_CHROME_NO_SANDBOX=1 node tests/dashboard-polarstar.mjs` 全部通过。文档 `dashboard.md`/`dashboard.zh-CN.md` 补充日志每 10 秒自动刷新说明。
- 主机：254 管理面（10011）升级；节点 `lightstar` 仍为 `lightstar:2.1.0-polarstar-20261215-171255`（构建串 `44d4a26c-node-export-scope`），未重启；250 未动。
- 镜像：`lightstar:2.1.0-polarstar-20261216-111301`（id `1dcc393481fb`，同时打 `lightstar:2.1.0`；版本 `2.1.0`，构建串 `eb15735b-diagnos-logs`）。上一管理面 `lightstar:2.1.0-polarstar-20261216-110549`（id `e753bb611efd`）保留回滚。
- 部署：`docker tag lightstar:2.1.0-polarstar-20261216-111301 lightstar:2.1.0`；只 force-recreate `polarstar`；升级前 manager 无 pending/running 任务。
- 验证：两容器 healthy；10010 `/api/health` 返回 `44d4a26c-node-export-scope`，10011 返回 `eb15735b-diagnos-logs`；10011 线上 `diagnostics.js` sha256 与工作区一致；manager 日志 `cluster probe node-250/node-254 recovered`。
- 备份/回滚：`/root/polarstar-deploy/20261216-111301/`。回滚：`docker tag lightstar:2.1.0-polarstar-20261216-110549 lightstar:2.1.0`，再 force-recreate `polarstar`。

### 11.74 2026-12-16 升级记录：254 管理面 → `...-20261216-112009`（诊断日志静默刷新，消除 loading 闪屏）

- 问题：上一版 Diagnostics 日志每 10 秒自动刷新时走完整 `loadLogs()`/`renderLogs()`，会把日志页替换成“select log/loading…”再重新拉取，造成每 10 秒闪屏并重置滚动。
- 修复：`pkg/http/static/js/widget/instance/diagnostics.js` 增加静默刷新路径：
  - 定时器和手动 Refresh 使用 `loadLogs(true)`；
  - 日志索引签名未变时只更新当前选中的 transcript，不再重建整块日志页；
  - transcript 内容未变时不改 DOM；变化时保留用户滚动位置（未在底部时），仅在底部时自动跟随；
  - 静默刷新失败只更新状态行/触发错误回调，不清空当前日志；首次打开仍保留正常 loading 状态；
  - 日志表格容器拆分为 `data-logs-notes`/`data-logs-table`，静默刷新只替换表格与提示，保留 `<pre data-diag-log>` 元素。
- 测试：`node --check` 与 `LIGHTSTAR_TEST_CHROME_NO_SANDBOX=1 node tests/dashboard-polarstar.mjs` 通过；新增手动触发 10 秒定时器并观察日志节点，断言整个刷新过程没有出现 `Loading` 文案且 transcript 保留 `boot log line`。
- 镜像：`lightstar:2.1.0-polarstar-20261216-112009`（id `9f8e90a1ea77`，同时打 `lightstar:2.1.0`；版本 `2.1.0`，构建串 `69911179-diag-silent`）。只 force-recreate `polarstar`；节点仍为 `lightstar:2.1.0-polarstar-20261215-171255`，未重启。
- 验证：两容器 healthy；10010 `/api/health` 返回 `44d4a26c-node-export-scope`，10011 返回 `69911179-diag-silent`；10011 线上 `diagnostics.js` sha256 与工作区一致。
- 备份/回滚：`/root/polarstar-deploy/20261216-112009/`。回滚：`docker tag lightstar:2.1.0-polarstar-20261216-111301 lightstar:2.1.0`，再 force-recreate `polarstar`。

### 11.75 2026-12-16 升级记录：254 管理面 → `...-20261216-143245`（环境自动化权限组）

- 254 仅重建了 `polarstar`（10011）。镜像 `lightstar:2.1.0-polarstar-20261216-143245`（`8a90eace5358`）同时标记为 `lightstar:2.1.0`。构建串 `f738d672-env-automation` 包含基于 `f738d672` 的工作区改动，源码快照位于 `/root/lightstar-build-20261216-143245/`。
- 在无外部网络的临时容器内签发并吊销测试令牌。`env-automation` 仅展开为 `catalog:r`、`env:rw`。目录、环境和任务列表均返回 200，节点代理、目录分发、控制台、用户及审计接口均返回 403。线上未签发测试令牌。
- 两容器均为 `healthy`，10010 和 10011 的健康检查与登录页均返回 200。管理面恢复对 `node-250` 和 `node-254` 的探测。7 个改动的 JS 和语言文件与本地 SHA-256 一致。账号、令牌、节点登记、归属、环境和任务文件与备份一致。254 的 LightStar 节点容器未重启，5 台运行中的客户机保持运行。
- 上一镜像 `lightstar:2.1.0-polarstar-20261216-112009` 已保留。配置备份和回滚命令见 254 的 `/root/polarstar-deploy/20261216-143245/` 和其中的 `ROLLBACK.txt`。

### 11.76 2026-12-16 升级记录：254 节点 → `...-20261216-163454`（首次引导 clone 前备份已存在目录）

- 问题：11.68 只在 bootstrap rerun 分支备份已存在的非空检出路径；首次引导（cloud-init `runcmd`，`Rerun=false`）仍直接 `git clone`。从已引导客户机导出的镜像/模板里自带 `/home/root/repo` 时，`ovs-r7` 创建环境在 `stage=clone` 报 `fatal: destination path '/home/root/repo' already exists and is not an empty directory`（rc=128）。
- 修复：`pkg/bootstrap/bootstrap.go` 首次引导的项目仓库与自动化仓库 clone 也先检查目标路径，非空（含完整 `.git` 检出）先 `mv` 到 `<路径>.bak-<UTC 时间戳>` 再 clone；rerun 继续复用完整 `.git` 工作区。新增 `TestUserDataBacksUpExistingCheckout` 覆盖带/不带 `.git` 的首次引导场景，`go test ./pkg/bootstrap -count=1` 通过；`docs/automation/SKILL.md`、`docs/architecture.md` 补充约定。
- 主机：254 节点（10010）升级；管理面 `polarstar` 未重启（运行镜像仍为 `lightstar:2.1.0`，构建串 `f738d672-env-guest`）；250 未动。
- 镜像：`lightstar:2.1.0-polarstar-20261216-163454`（id `09c769456e0b`，版本 `2.1.0`，构建串 `f738d672-bootstrap-clone-backup`），源码为 `git archive HEAD`（`f738d672`）加工作区 `pkg/bootstrap/bootstrap.go` 修改，快照 `/root/lightstar-build-20261216-163454/`；上一节点镜像 `lightstar:2.1.0-polarstar-20261215-171255`（id `02b2f87b18fa`）保留回滚。
- 部署：备份至 `/root/polarstar-deploy/20261216-163454/`，`docker-compose.yml.bak-20261216-163454` 保留；更新节点 compose image 后 `docker compose -p lightstar -f docker-compose.yml -f docker-compose.polarstar.yml up -d --no-deps --force-recreate --no-build --pull never lightstar`。
- 验证：两容器 healthy；10010 `/api/health` 返回 `f738d672-bootstrap-clone-backup`，10011 仍返回 `f738d672-env-guest`；`virsh list --all --name` 与本机 10 台客户机升级前一致。克隆 `ovs-r7` 为临时验证环境 `ovs-r7-verify-1637`，首次引导日志出现 `bootstrap: moved the existing project checkout ...` 与 `moved the existing automation checkout ...`，`clone`/`clone-auto` 均 done 并进入 post-create（随后按项目脚本在 OVS 版本检查/prepare 阶段失败）；临时环境已删除。对 `ovs-r7` 执行 `POST /api/v1/environment/ovs-r7/bootstrap/rerun`，同样通过 clone 阶段，后续在 guest 内 `star-auto` 的 `10-prepare.sh` `yum-builddep` 处失败（旧检出未更新，与 11.69 记录同类）。
- 回滚：`cd /opt/lightstar && cp -a docker-compose.yml.bak-20261216-163454 docker-compose.yml && docker compose -p lightstar -f docker-compose.yml -f docker-compose.polarstar.yml up -d --no-deps --force-recreate --no-build --pull never lightstar`。

### 11.77 2026-12-16 升级记录：254 节点+管理面（按本地工作区修改直接构建）

- 主机与镜像：254 `lightstar`（10010）与 `polarstar`（10011）一起重建。镜像 `lightstar:2.1.0-polarstar-20261216-164349`（id `8d87ab880ce7`，同时标记为 `lightstar:2.1.0`；版本 `2.1.0`，构建串 `f738d672-local`）。源码为当前工作区完整本地修改（`go.mod`/`go.sum`/`VERSION`/`vendor`/`cmd`/`pkg`/`dist`/`docker`，含未提交的 ANSI 日志 `pkg/http/static/js/lib/ansilog.js` 及未跟踪 API 文件），快照 `/root/lightstar-build-20261216-164349/`。
- 部署：备份至 `/root/polarstar-deploy/20261216-164349/`，节点 compose image 更新到新 tag，`docker tag` 同步 `lightstar:2.1.0` 后 `docker compose -p lightstar -f docker-compose.yml -f docker-compose.polarstar.yml up -d --no-deps --force-recreate --no-build --pull never lightstar polarstar`。上一节点镜像 `...-20261216-163454`（`09c769456e0b`）与上一管理面 `...-20261216-152719`（`3ef0778ff586`）保留回滚。
- 验证：两容器 healthy；10010/10011 `/api/health` 均返回 `2.1.0`/`f738d672-local`，`/ui/login` 均 200；线上 `ansilog.js`、`consolelog.js`、`polarstar-environments.js`、`utils.js` 的 sha256 与本地文件一致；manager 日志 `cluster probe node-250/node-254 recovered`；`virsh list --all --name` 的 10 台客户机与升级前一致。
- 回滚：`cd /opt/lightstar && cp -a docker-compose.yml.bak-20261216-164349 docker-compose.yml && docker tag lightstar:2.1.0-polarstar-20261216-152719 lightstar:2.1.0 && docker compose -p lightstar -f docker-compose.yml -f docker-compose.polarstar.yml up -d --no-deps --force-recreate --no-build --pull never lightstar polarstar`（恢复后节点为 `...-20261216-163454`、管理面为 `...-20261216-152719`）。

### 11.78 2026-12-16 升级记录：254 节点+管理面（环境复制支持编辑）

- 内容：PolarStar Environments 的受管环境在详情弹窗和详情页点击 **复制环境** 时，不再只弹出新名称输入框，而是打开与 **创建环境** 相同的四步向导，并按源环境预填全部字段（名称默认 `<name>-copy`、节点、模板、克隆方式、成员、项目 URL/ref/路径、部署密钥、自动化仓库、post-create 命令、SSH 公钥和成员资源）；所有字段可编辑，提交时走 `POST /api/v1/cluster/environments` 创建新任务；无 catalog 读取权限的 writer 仍回退到只填名称的复制弹窗与 `/clone` 接口。详情页复制会跳转到 Environments 并打开同一预填向导。同步更新 `docs/dashboard.md` / `docs/dashboard.zh-CN.md`、浏览器测试 `tests/dashboard-polarstar.mjs`（覆盖列表弹窗复制、编辑字段后提交、详情页复制复用向导），`node --check` 与 `LIGHTSTAR_TEST_CHROME_NO_SANDBOX=1 node tests/dashboard-polarstar.mjs` 全部通过。
- 主机与镜像：254 `lightstar`（10010）与 `polarstar`（10011）一起重建。镜像 `lightstar:2.1.0-polarstar-20261216-170330`（id `5c8cdb13ff55`，同时标记为 `lightstar:2.1.0`；版本 `2.1.0`，构建串 `f738d672-local`）。源码为当前工作区完整本地修改，快照 `/root/lightstar-build-20261216-170330/`。上一镜像 `...-20261216-164349`（`8d87ab880ce7`）保留回滚。
- 验证：两容器 healthy；10010/10011 `/api/health` 均返回 `2.1.0`/`f738d672-local`；线上 `polarstar-environments.js`、`ansilog.js` 的 sha256 与本地文件一致；`virsh list --all --name` 的客户机保持运行（升级窗口期间用户侧 `ovs-r6` → `ovs-r8` 变化非本次升级）。
- 备份/回滚：`/root/polarstar-deploy/20261216-170330/`；回滚：`cd /opt/lightstar && cp -a docker-compose.yml.bak-20261216-170330 docker-compose.yml && docker tag lightstar:2.1.0-polarstar-20261216-164349 lightstar:2.1.0 && docker compose -p lightstar -f docker-compose.yml -f docker-compose.polarstar.yml up -d --no-deps --force-recreate --no-build --pull never lightstar polarstar`。

### 11.79 2026-12-16 升级记录：254 节点+管理面（接口地址支持复制）

- 内容：`pkg/http/static/js/lib/utils.js` 新增 `Utils.copyText`（异步 Clipboard API，失败或非安全上下文回退隐藏 textarea + `execCommand`）。在 PolarStar Guest 详情接口表的 MAC/IP 列、Network 详情端口表的 MAC/IP 列与 DHCP 租约表的 IP/MAC 列，以及节点 Guest 详情接口表的 MAC/PCI 地址列增加复制按钮，点击后显示 `Copied`/`Copy failed` 提示。浏览器测试 `tests/dashboard-polarstar.mjs` 新增接口与端口地址复制断言；`node --check` 与 `LIGHTSTAR_TEST_CHROME_NO_SANDBOX=1 node tests/dashboard-polarstar.mjs` 全部通过。
- 主机与镜像：254 `lightstar`（10010）与 `polarstar`（10011）一起重建。镜像 `lightstar:2.1.0-polarstar-20261216-171707`（id `b5bbf29a87aa`，同时标记为 `lightstar:2.1.0`；版本 `2.1.0`，构建串 `f738d672-local`），源码为当前工作区完整本地修改，快照 `/root/lightstar-build-20261216-171707/`。上一镜像 `...-20261216-170330`（`5c8cdb13ff55`）保留回滚。
- 验证：两容器 healthy；10010/10011 `/api/health` 均返回 `2.1.0`/`f738d672-local`；线上 `polarstar-guest-detail.js`、`polarstar-network-detail.js`、`interfacetable.js`、`utils.js` 的 sha256 与本地文件一致；manager 日志 `cluster probe node-250/node-254 recovered`；客户机保持运行（升级窗口期间用户侧新增 `ovs-r9`）。
- 备份/回滚：`/root/polarstar-deploy/20261216-171707/`；回滚：`cd /opt/lightstar && cp -a docker-compose.yml.bak-20261216-171707 docker-compose.yml && docker tag lightstar:2.1.0-polarstar-20261216-170330 lightstar:2.1.0 && docker compose -p lightstar -f docker-compose.yml -f docker-compose.polarstar.yml up -d --no-deps --force-recreate --no-build --pull never lightstar polarstar`。

### 11.80 2026-12-16 升级 254 节点和管理面，核验 Gerrit 补丁引用

- 复用 254 上的上一版源码快照，逐一比对 747 个构建输入，文件内容与本地工作区一致。上一版已包含 Gerrit 支持。本次重建使用当前提交和输入清单摘要标记构建，保留未提交的接口地址复制功能。
- 254 的 `lightstar` 和 `polarstar` 均更新为 `lightstar:2.1.0-polarstar-20261216-172521`（`fe512d727f40`），同步更新 `lightstar:2.1.0`。构建标识为 `0e380c2c-local-b4010131`，源码快照在 `/root/lightstar-build-20261216-172521/`。
- 切换前两端都没有等待或运行中的任务。升级后两个容器均为 healthy，10010 和 10011 的健康检查和登录页均返回 200。管理面恢复探测 node-250、node-254。11 台虚机状态保持一致，其中 5 台继续运行。250 未升级。
- 从两个端口分别下载 3 个 JS 和 2 个语言文件，SHA-256 均与构建清单相符。用两端实际提供的 `Utils.repositoryInput` 解析 Gerrit 检出命令，均得到 OVS 仓库地址和 `refs/changes/18/98518/1`。分支与补丁共用 `project.ref`。本次未创建测试虚机。
- 旧镜像 `lightstar:2.1.0-polarstar-20261216-171707`（`b5bbf29a87aa`）已保留。备份、构建日志和回滚脚本在 254 的 `/root/polarstar-deploy/20261216-172521/`。需要回滚时执行 `bash /root/polarstar-deploy/20261216-172521/ROLLBACK.txt`。

### 11.81 2026-12-16 升级 254 和 250，支持双架构客户机与镜像

- 254 的 LightStar 和 PolarStar、250 的 LightStar 使用 `lightstar:2.1.0-polarstar-20261216-190144`，构建标识为 `0e380c2c-local-9f3b127f`。254 同步更新了 `lightstar:2.1.0`。254 的源码快照位于 `/root/lightstar-build-20261216-190144/`。共校验 756 个构建文件，两台机器上三个二进制文件的 SHA-256 一致。
- 先切换 250，再切换 254。切换时均无等待中或运行中的任务。三个应用容器均为 healthy，健康检查、登录页和每个入口的 7 个静态文件校验通过。PolarStar 已恢复探测两个节点。254 的 10 台客户机中有 4 台运行，250 的 4 台中有 3 台运行，切换前后状态和运行 ID 一致。
- 两台宿主机均为 x86_64。250 的 libvirt 可将新版 ARM64 示例 XML 解析为使用 AAVMF、TCG 和 cortex-a72 的 QEMU 命令，现有 ARM64 客户机保持运行。254 的宿主机 libvirt 5.3 未找到 AArch64 模拟器，当前请将 ARM64 客户机放在 250。本次没有更换宿主机虚拟化组件或启动测试虚机。
- 两台机器各自保存了配置备份和回滚脚本。需要回滚时在对应机器执行 `bash /root/polarstar-deploy/20261216-190144/ROLLBACK.txt`。254 保留上一镜像 `...-20261216-172521`，250 保留 `...-20261214-114422`。

### 11.82 2026-12-16 在 254 构建并验证支持 ARM64 模拟的 libvirtd 镜像

- `lightstar-libvirtd:2.1.0` 和 `lightstar-libvirtd:2.1.0-arm-tcg-20261216-195053` 指向镜像 `047415cf2cd7`，包含 libvirt 9.0.0、QEMU 7.2.22 的 x86 和 AArch64 模拟器以及 AAVMF 固件。构建文件和测试记录保存在 `/root/polarstar-deploy/20261216-195053-libvirtd/`。
- 验证使用无网络、无宿主机挂载的临时容器。为适应容器的扩展属性和 cgroup 限制，仅在测试容器中设置 `remember_owner = 0` 和 `cgroup_controllers = []`。通过 libvirt 创建临时 ARM64 客户机，使用空盘、TCG 和 cortex-a72，串口确认进入 UEFI。未测试操作系统及网络。
- 测试结束后临时容器已退出并自动移除。254 的 LightStar 仍连接宿主机的 libvirt，两个应用容器 ID 和 10 台客户机的状态未变。新镜像目前未接管线上客户机。

### 11.83 2026-12-16 升级 254 节点和管理面，Guest 列表单独显示 CPU 架构

- 254 的 LightStar 和 PolarStar 已切换到 `lightstar:2.1.0-polarstar-20261216-202024`（`e53ad249c44a`），构建标识为 `0e380c2c-local-7a751e32`。两端 Guest 列表均在名称后显示架构，缺失时显示 “—”。250 和宿主机 libvirt 保持原状。
- 与上一版相比，756 个构建文件中只有 `instances.js`、`instancetable.js` 和 `polarstar-guests.js` 发生变化。两套本地 Dashboard 浏览器回归均通过。切换时两端均无等待或运行中的任务。
- 两个容器均为 healthy，10010 和 10011 的健康检查和登录页均返回 200，每个入口的 9 个静态文件均通过 SHA-256 校验。节点 ID 和注册表未变，PolarStar 已恢复探测 node-250 和 node-254。11 台客户机状态未变，其中 5 台运行中的客户机保持原运行 ID。
- 源码快照位于 `/root/lightstar-build-20261216-202024/`。254 保留上一镜像 `lightstar:2.1.0-polarstar-20261216-190144`。配置备份与验证记录位于 `/root/polarstar-deploy/20261216-202024/`，需要回滚时在 254 执行 `bash /root/polarstar-deploy/20261216-202024/ROLLBACK.txt`。

### 11.84 2026-12-17 升级 254 和 250，PolarStar Dashboard 支持配置共享 VXLAN

- 254 的 `lightstar`（10010）与 `polarstar`（10011）、250 的 `lightstar`（10010）均更新为 `lightstar:2.1.0-polarstar-20261217-103149`，构建标识 `0e380c2c-vxlan`（VERSION `2.1.0`）。254 同步更新 `lightstar:2.1.0`。源码为当前工作区完整修改，快照位于 254 的 `/root/lightstar-build-20261217-103149/`。
- 功能：PolarStar Environments 创建弹窗新增共享 VXLAN 开关、IPv4 子网输入和成员行节点选择，详情显示网段 VNI/前缀/MTU 与成员私有 IP；后端支持一个共享 `vxlan-mesh` 网段、VNI/IPAM、节点 `/api/v1/node/topology/segments` 及失败回收。
- 验证：先切换 250，再切换 254；三个应用容器均为 `healthy`，10010/10011 健康检查均为 `2.1.0`/`0e380c2c-vxlan`，管理面恢复探测 `node-250` 和 `node-254`。254 的 11 台客户机、250 的 4 台客户机状态与升级前一致。三端线上 `polarstar-environments.js`、`architecture.js`、`zh-CN.json` 的 SHA-256 与工作区一致；本地 `LIGHTSTAR_TEST_CHROME_NO_SANDBOX=1 node tests/dashboard-polarstar.mjs` 通过（含跨节点 VXLAN 创建断言）。
- 备份与回滚：254 `/root/polarstar-deploy/20261217-103149/`（含 `ROLLBACK.txt`），保留旧镜像 `lightstar:2.1.0-polarstar-20261216-202024`；250 `/root/lightstar-upgrade/20261217-103149/`（含 `ROLLBACK.txt`），保留旧镜像 `lightstar:2.1.0-polarstar-20261216-190144`。回滚时在对应机器执行各自目录下的 `ROLLBACK.txt`。

### 11.85 2026-12-17 升级 254 和 250，VXLAN 网络改为 PolarStar Create Network + 模板选择

- 254 的 `lightstar`（10010）与 `polarstar`（10011）、250 的 `lightstar`（10010）均更新为 `lightstar:2.1.0-polarstar-20261217-110805`，构建标识 `0e380c2c-vxlan-net`（VERSION `2.1.0`）。254 同步更新 `lightstar:2.1.0`。源码快照位于 254 的 `/root/lightstar-build-20261217-110805/`。
- 功能：PolarStar Networks 的 Create Network 增加 VXLAN 模式（参与节点、IPv4 子网、MTU、VNI、逐个添加 remote）；节点创建 `nolearning` VXLAN 设备并只使用显式 remote 的 permanent FDB 项。Catalog Add template 的网络接口改为下拉选择（本地网络 + 该节点参与的 VXLAN 网络）；Environments 创建弹窗移除共享 VXLAN 勾选，成员行始终可选择节点；manager 解析模板选中的 VXLAN 网络并为环境成员自动分配静态 IP，删除环境释放 IP、保留共享网络，网络被环境或模板引用时拒绝删除。
- 验证：先切换 250，再切换 254；三个应用容器均为 `healthy`，10010/10011 健康检查均为 `2.1.0`/`0e380c2c-vxlan-net`，管理面恢复探测 `node-250` 和 `node-254`。254 的 11 台客户机、250 的 4 台客户机状态与升级前一致。三端线上 `polarstar-networks.js`、`polarstar-catalog.js`、`polarstar-environments.js` 的 SHA-256 与工作区一致；本地 `LIGHTSTAR_TEST_CHROME_NO_SANDBOX=1 node tests/dashboard-polarstar.mjs` 通过（含 VXLAN Create Network、模板网络下拉、跨节点成员选择断言）。
- 备份与回滚：254 `/root/polarstar-deploy/20261217-110805/`（含 `ROLLBACK.txt`），保留旧镜像 `lightstar:2.1.0-polarstar-20261217-103149`；250 `/root/lightstar-upgrade/20261217-110805/`（含 `ROLLBACK.txt`），保留旧镜像 `lightstar:2.1.0-polarstar-20261217-103149`。回滚时在对应机器执行各自目录下的 `ROLLBACK.txt`。

### 11.86 2026-12-17 升级 254 和 250，VXLAN Create Network remote 按钮文案修正

- 254 的 `lightstar`/`polarstar` 与 250 的 `lightstar` 更新为 `lightstar:2.1.0-polarstar-20261217-111143`（构建标识 `0e380c2c-vxlan-net`）；源码快照在 254 的 `/root/lightstar-build-20261217-111143/`。
- 修正 Create Network 的 remote 删除按钮直接使用 `$()` 构造 HTML 时未编译 i18n 占位符的问题；三端 `polarstar-networks.js` SHA-256 与工作区一致。三个容器 `healthy`，管理面探测 `node-250`/`node-254` 正常，254/250 客户机状态未变。
- 备份与回滚：254 `/root/polarstar-deploy/20261217-111143/`，250 `/root/lightstar-upgrade/20261217-111143/`（均含 `ROLLBACK.txt`）；保留旧镜像 `lightstar:2.1.0-polarstar-20261217-110805`。

### 11.87 2026-12-17 升级 254 和 250，VXLAN 多节点自动互为远端与 vxlan-under 回退管理地址

- 254 的 `lightstar`/`polarstar` 与 250 的 `lightstar` 更新为 `lightstar:2.1.0-polarstar-20261217-131226`（构建标识 `0e380c2c-vxlan-mesh`）。源码快照位于 254 的 `/root/lightstar-build-20261217-131226/`。
- 行为：Create Network 勾选多个节点时，manager 自动把每个选中节点的 underlay 加入 remotes，使节点互为远端；操作者仍可添加额外 remote。节点 underlay 优先读取 `labels["vxlan-under"]`（兼容旧 `vxlan-ip`），未配置时使用管理地址（节点 URL 的 IPv4 hostname）。
- 验证：先切换 250 再切换 254；三个容器 `healthy`，健康检查返回 `2.1.0`/`0e380c2c-vxlan-mesh`，管理面探测 `node-250`/`node-254` 正常；本地 Go 相关包与 `tests/dashboard-polarstar.mjs` 通过。
- 备份与回滚：254 `/root/polarstar-deploy/20261217-131226/`，250 `/root/lightstar-upgrade/20261217-131226/`（均含 `ROLLBACK.txt`）；保留旧镜像 `lightstar:2.1.0-polarstar-20261217-111143`。

### 11.88 2026-12-17 升级 254 和 250，VXLAN 水平分割

- 254 的 `lightstar`/`polarstar` 与 250 的 `lightstar` 更新为 `lightstar:2.1.0-polarstar-20261217-131920`（构建标识 `0e380c2c-vxlan-shadow`）。
- 节点在创建 VXLAN segment 时为 VXLAN bridge port 设置 `learning off` 与 `hairpin off`：每个节点每个 VNI 只有一个 VXLAN bridge 端口，从该端口收到的广播/未知单播不会回发到同一端口，实现水平分割并避免 full-mesh 环路；VXLAN 设备仍为 `nolearning`，remote 只来自显式配置。
- 验证：250/254 节点均实际执行 `bridge link set dev ... learning off` 与 `hairpin off` 成功；三个容器 `healthy`，健康检查返回 `2.1.0`/`0e380c2c-vxlan-shadow`；相关 Go 测试与浏览器回归通过。
- 备份与回滚：254 `/root/polarstar-deploy/20261217-131920/`，250 `/root/lightstar-upgrade/20261217-131920/`（含 `ROLLBACK.txt`）；保留旧镜像 `lightstar:2.1.0-polarstar-20261217-131226`。

### 11.89 2026-12-17 升级 254 和 250，VXLAN 接口名改为 vxb-/vxr-

- 254 的 `lightstar`/`polarstar` 与 250 的 `lightstar` 更新为 `lightstar:2.1.0-polarstar-20261217-134115`（构建标识 `0e380c2c-vxb-vxr`）。生成名称改为：bridge `vxb-<VNI>`、VXLAN 设备 `vxr-<VNI>`（例如 VNI 10000 为 `vxb-10000` / `vxr-10000`）。
- 修复旧内核问题：link alias 在创建时可能被忽略，改为创建后显式执行 `ip link set dev <link> alias polarstar-<id>`；同时兼容旧记录的空 alias。升级前清理了 254 上遗留的旧名称 `vxlab10000`/`vxlan10000` 与 10000 segment（备份在 254 `/root/polarstar-deploy/20261217-131920-vxrename/` 等目录）。
- 验证：三个容器 `healthy`，健康检查返回 `2.1.0`/`0e380c2c-vxb-vxr`，管理面探测 `node-250`/`node-254` 正常；Go 测试与浏览器回归通过。
- 备份与回滚：254 `/root/polarstar-deploy/20261217-134115/`，250 `/root/lightstar-upgrade/20261217-134115/`（含 `ROLLBACK.txt`）；保留旧镜像 `lightstar:2.1.0-polarstar-20261217-131920`。

### 11.90 2026-12-17 升级 254 和 250，VXLAN 创建强制声明 dhcp:false

- 254 的 `lightstar`/`polarstar` 与 250 的 `lightstar` 更新为 `lightstar:2.1.0-polarstar-20261217-134851`（构建标识 `0e380c2c-vxlan-nodhcp`）。
- VXLAN 网络创建要求显式声明 `"dhcp": false`（缺失或 true 返回 422 `invalid_topology`）；网络记录/API 返回 `dhcp:false`，网络不提供 DHCP，成员使用静态 IP 分配。PolarStar Create Network 的 VXLAN 模式显示不可编辑的“不提供 DHCP（仅静态 IP 分配）”声明并提交 `dhcp:false`。
- 验证：三个容器 `healthy`，健康检查返回 `2.1.0`/`0e380c2c-vxlan-nodhcp`，管理面探测正常；线上 `polarstar-networks.js` 哈希与工作区一致；Go 相关包与浏览器回归通过。
- 备份与回滚：254 `/root/polarstar-deploy/20261217-134851/`，250 `/root/lightstar-upgrade/20261217-134851/`（含 `ROLLBACK.txt`）；保留旧镜像 `lightstar:2.1.0-polarstar-20261217-134115`。

### 11.91 2026-12-17 升级 254 和 250，VXLAN 接口名改为 vr-/vni

- 254 的 `lightstar`/`polarstar` 与 250 的 `lightstar` 更新为 `lightstar:2.1.0-polarstar-20261217-135512`（构建标识 `0e380c2c-vr-vni`）。生成名称改为：bridge `vr-<VNI>`、VXLAN 设备 `vni<VNI>`（例如 VNI 10000 为 `vr-10000` / `vni10000`）。
- 验证：三个容器 `healthy`，健康检查返回 `2.1.0`/`0e380c2c-vr-vni`，管理面探测 `node-250`/`node-254` 正常；Go 测试与浏览器回归通过。
- 备份与回滚：254 `/root/polarstar-deploy/20261217-135512/`，250 `/root/lightstar-upgrade/20261217-135512/`（含 `ROLLBACK.txt`）；保留旧镜像 `lightstar:2.1.0-polarstar-20261217-134851`。

### 11.92 2026-12-17 升级 254 和 250，Create Network 先选模式并支持编辑 VXLAN 成员

- 254 的 `lightstar`/`polarstar` 与 250 的 `lightstar` 更新为 `lightstar:2.1.0-polarstar-20261217-140526`（构建标识 `0e380c2c-net-edit`）。
- Create Network 弹窗先选择 Mode，再按模式显示字段（NAT/Bridge/VXLAN）。VXLAN 网络行菜单新增 Edit，可编辑参与节点：新增节点创建 segment 并自动互为 remote，保留节点通过节点 PUT segment 更新 FDB peers，移除节点回收 segment；环境或模板仍引用被移除节点时返回 409 `network_in_use`；移除后只剩一个节点时自动删除 VXLAN 设备。
- 验证：三个容器 `healthy`，健康检查返回 `2.1.0`/`0e380c2c-net-edit`，管理面探测正常；线上 `polarstar-networks.js` 哈希与工作区一致；Go 相关包与浏览器回归通过。
- 备份与回滚：254 `/root/polarstar-deploy/20261217-140526/`，250 `/root/lightstar-upgrade/20261217-140526/`（含 `ROLLBACK.txt`）；保留旧镜像 `lightstar:2.1.0-polarstar-20261217-135512`。

### 11.93 2026-12-17 升级 254 和 250，环境创建/克隆的创建后命令默认折叠

- 254 的 `lightstar`/`polarstar` 与 250 的 `lightstar` 更新为 `lightstar:2.1.0-polarstar-20261217-141120`（构建标识 `0e380c2c-post-collapse`）。
- PolarStar 环境向导和节点 Automation Center 的环境创建/克隆表单中，**创建后命令**改为 Bootstrap collapse 区块，默认收起；克隆预填时仍保留值但保持收起；文档要求的行为不变。
- 验证：三个容器 `healthy`，健康检查返回 `2.1.0`/`0e380c2c-post-collapse`，管理面探测正常；线上 `polarstar-environments.js`、`environmentspage.js` 哈希与工作区一致；`dashboard-polarstar.mjs` 与 `dashboard-tasks.mjs` 浏览器回归通过。
- 备份与回滚：254 `/root/polarstar-deploy/20261217-141120/`，250 `/root/lightstar-upgrade/20261217-141120/`（含 `ROLLBACK.txt`）；保留旧镜像 `lightstar:2.1.0-polarstar-20261217-140526`。

### 11.94 2026-12-17 修复克隆环境时 deploy key 可能丢失

- 根因：克隆向导的 deploy key 回填依赖异步的 node/secret 列表。密钥列表刷新时 `fillKeySelect` 会把当前值重置为空（若该 key 不在本次过滤结果中），而 `applyCloneSecrets` 只执行一次，之后不会恢复；如果用户在异步列表返回前提交，也会漏掉 `project.auth`。
- 修复：`openCreate` 在拿到克隆源后同步应用项目/自动化仓库 deploy key；`fillKeySelect` 对已有非空选择即使不在最新过滤列表中也会保留为选项，服务端仍会校验 key 名称。管理面 clone API 的 `project.auth` 复制补充了回归断言。
- 验证：Go clone 测试通过；`dashboard-polarstar.mjs` 通过（克隆源含 deploy key 时回填并随请求提交 `auth.secretRef=ci-key`）；经 manager proxy 临时生成并删除 deploy key 验证节点写入链路正常，临时 key 已清理。
- 254 的 `lightstar`/`polarstar` 与 250 的 `lightstar` 更新为 `lightstar:2.1.0-polarstar-20261217-142655`（构建标识 `0e380c2c-clone-deploy-key`）；三个容器 `healthy`，管理面探测正常，线上 `polarstar-environments.js` 哈希一致。
- 备份与回滚：254 `/root/polarstar-deploy/20261217-142655/`，250 `/root/lightstar-upgrade/20261217-142655/`（含 `ROLLBACK.txt`）；保留旧镜像 `lightstar:2.1.0-polarstar-20261217-141120`。

### 11.95 2026-12-17 bootstrap 完成后保留 ~/.ssh 下的 deploy key

- bootstrap 不再删除已安装的项目/自动化仓库 deploy key：项目 key 保留在登录用户 `~/.ssh/lightstar_deploy_key`，独立自动化仓库 key 保留在 `~/.ssh/lightstar_auto_deploy_key`（权限 0600、属主为登录用户）；`/var/lib/lightstar-bootstrap` 下的临时暂存副本仍会在退出时清理。首次启动与 rerun 行为一致。
- 更新 `TestUserDataIncludesDeployKeyAndClone` 与 bootstrap 执行测试：断言清理列表包含暂存路径、不包含 `~/.ssh` 下的最终 key；同步更新 README、architecture、CLI、capability-gaps、product-roadmap 说明。cloud-init seed ISO 仍保留 deploy key 内容的安全提示保持不变。
- 验证：`go test ./pkg/bootstrap -count=1` 通过。
- 254 的 `lightstar`/`polarstar` 与 250 的 `lightstar` 更新为 `lightstar:2.1.0-polarstar-20261217-144306`（构建标识 `0e380c2c-keep-deploy-key`）；三个容器 `healthy`，管理面探测正常。
- 备份与回滚：254 `/root/polarstar-deploy/20261217-144306/`，250 `/root/lightstar-upgrade/20261217-144306/`（含 `ROLLBACK.txt`）；保留旧镜像 `lightstar:2.1.0-polarstar-20261217-142655`。

### 11.96 2026-12-17 修正 root 用户 home 路径

- root 的 home 是 `/root`，不在 `/home` 下；原先 bootstrap、环境默认仓库/自动化路径、rerun 配置、节点 Dashboard 的路径推导都假设 `/home/<user>`，root 用户会得到 `/home/root/...`。
- 新增 `schema.UserHome(user)`：空用户回退 `ubuntu`，`root` 返回 `/root`，其余返回 `/home/<user>`；bootstrap（deploy key、known_hosts、默认仓库/自动化路径）、manager 创建环境默认路径、diagnostics rerun 默认路径和节点 Dashboard 派生路径统一使用该规则。
- 验证：新增/更新 `TestUserHome`、`TestUserDataRootHome`、`TestEnvironmentBootstrapConfig` root 断言；相关 Go 套件与 `dashboard-tasks.mjs` 通过。
- 254 的 `lightstar`/`polarstar` 与 250 的 `lightstar` 更新为 `lightstar:2.1.0-polarstar-20261217-145525`（构建标识 `0e380c2c-root-home`）；三个容器 `healthy`，管理面探测正常，线上 `environmentspage.js` 哈希一致。
- 备份与回滚：254 `/root/polarstar-deploy/20261217-145525/`，250 `/root/lightstar-upgrade/20261217-145525/`（含 `ROLLBACK.txt`）；保留旧镜像 `lightstar:2.1.0-polarstar-20261217-144306`。

### 11.97 2026-12-17 修复 254 上 LightStar 与 PolarStar 无法同时登录

- 根因：两个 dashboard 在同一主机不同端口上运行，cookie 不按端口隔离；两者都使用 `token`/`user` cookie，登录其中一个会覆盖另一个的会话，另一个随即变为未登录或会话无效。
- 修复：按监听器命名 cookie。节点 LightStar 继续使用 `token`/`user`；PolarStar manager 使用 `polarstar_token`/`polarstar_user`。middleware 为 cluster listener 的请求注入 cookie scope，`GetUser`/`UpdateCookie`/`ClearSession` 按 scope 读写；PolarStar 登录页用户名回填读取 `polarstar_user`，节点页仍读取 `user`。两个 dashboard 的登录/退出互不影响。
- 验证：新增 `TestNodeAndClusterSessionCookiesCoexist`（同一请求同时携带两个 cookie 时两侧均认证成功，交叉 cookie 被忽略）；调整 manager token/guest 测试；`go test ./pkg/http ./pkg/http/api ./pkg/schema ./pkg/bootstrap -count=1` 通过；254 的 `/ui/login` 实际返回节点 `token/user` 与 manager `polarstar_token/polarstar_user` 两类 cookie。
- 254 的 `lightstar`/`polarstar` 与 250 的 `lightstar` 更新为 `lightstar:2.1.0-polarstar-20261217-152102`（构建标识 `0e380c2c-cookie-scope`）；容器 `healthy`，管理面探测正常。
- 备份与回滚：254 `/root/polarstar-deploy/20261217-152102/`，250 `/root/lightstar-upgrade/20261217-152102/`（含 `ROLLBACK.txt`）；保留旧镜像 `lightstar:2.1.0-polarstar-20261217-145525`。

### 11.98 2026-12-17 更新 254，Codex-only harness、catalog Agent 认证与 Codex 模型后端

- 254 的 `lightstar`/`polarstar` 更新为 `lightstar:2.1.0-polarstar-20261217-164817`（构建标识 `0e380c2c-codex-lb`）；本次只更新 254，250 未更新。
- 默认 postCreate 在运行项目的 auto 脚本前尽力安装 Node.js 24 与 `@openai/codex`（仅安装 Codex，不再安装 `@deepseek-ai/dsh`）。`case` 阶段完成并执行 `post` 收尾后，用 `codex exec --dangerously-bypass-approvals-and-sandbox` 复核引导与测试日志，报告写到项目仓库 `.star/ai-report.md`；prompt 限定只分析和验证测试结论，失败只告警，不改变 `RESULT` 和退出码。
- catalog 新增独立的加密 Agent 认证存储（`catalog.json` + `catalog.key`）与接口/CLI：`codex` 保存 `~/.codex/auth.json` 原文；`deepseek` 保存 API Key 并生成 `~/.codex/config.toml`（`deepseek-flash`，`base_url=https://api.deepseek.com/`）和 `~/.codex/models.json`；`codex-lb` 保存 token 并生成 `~/.codex/config.toml`（`model=gpt-6.3-astra`、`model_reasoning_effort=high`、`[model_providers.codex-lb]`、`base_url=http://codex.easystack.cn:2455/backend-api/codex`、`experimental_bearer_token`）。两种后端同时配置时 codex-lb 优先；认证在 bootstrap 的 clone/postCreate 前以 0600 写入客户机 `~/.codex`，集群环境创建时管理面 catalog 认证随节点创建请求下发。
- API：`GET /api/v1/catalog/auth`、`PUT|DELETE /api/v1/catalog/auth/{codex,deepseek,codex-lb}`、`GET /api/v1/catalog/auth/export`（管理面 `/api/v1/catalog/auth*` 使用 `catalog:r`、`cluster:r/rw` 或 `admin`；节点使用 `secret:r/rw` 或 `admin`）。CLI：`starctl catalog auth show|set-codex|set-deepseek|set-codex-lb|clear`。
- 验证：`go test ./pkg/bootstrap ./pkg/service ./pkg/schema ./cmd/starctl -count=1` 与相关 API 测试通过；新镜像内 `starctl` 含 `set-codex-lb`、`lightstar` 含 `model_reasoning_effort = "high"` 与 `gpt-6.3-astra`、不再含 `@deepseek-ai/dsh`；两个容器 `healthy`，10010/10011 `/api/health` 返回 `2.1.0`/`0e380c2c-codex-lb`，`/api/v1/catalog/auth` 与 `/export` 均返回 401（路由存在）；polarstar 日志 `cluster probe node-250/node-254 recovered`，重启前后 `virsh list --all` 的 11 台客户机状态一致。254 两个 catalog 的 `codex`/`deepseek`/`codexLb` 目前均未配置。
- 备份与回滚：254 `/root/polarstar-deploy/20261217-164817/`（compose/env/conf、容器与镜像 inspect、`virsh-before.txt`、`IMAGE`、`DEPLOY`、`ROLLBACK.txt`）；保留旧镜像 `lightstar:2.1.0-polarstar-20261217-152102`。

### 11.99 2026-12-17 PolarStar Catalog 增加 Codex 认证配置

- 问题：`/api/v1/catalog/auth*` 已经存在，但 PolarStar 的资源目录页只展示模板、镜像、部署密钥和任务，管理面没有配置 Codex 登录态、DeepSeek API Key 或 codex-lb token 的入口。
- 修复：资源目录页新增 **Codex 认证** 页签（`#/catalog?tab=auth`），包含三张只写凭据卡片：Codex 登录态（粘贴或读取 `auth.json` 原文）、DeepSeek 后端 API Key、codex-lb 后端 token。保存时调用 `PUT /api/v1/catalog/auth/{codex,deepseek,codex-lb}`，清除前弹出确认框并调用对应 DELETE；状态只显示已配置/更新时间和只读提示，不回显凭据。页签对管理员、`cluster:rw` 写令牌和具备 `catalog:r`/`cluster:r` 的只读令牌可见；密码 guest 不显示；写操作仅 `cluster:rw`/管理员可用。DeepSeek 与 codex-lb 同时保存时以 codex-lb 为准，修改后需重新引导或重建环境生效。
- 代码：新增 `pkg/http/static/js/api/catalogauthapi.js`、`pkg/http/static/js/widget/common/codexauthpanel.js`；`polarstar-catalog.js` 增加 `auth` 页签、管理面面板/表格切换和销毁清理；`permission.js` 增加 `canReadCodexAuth`/`canWriteCodexAuth`；中英文 i18n、`docs/dashboard*.md` 同步更新。
- 验证：`node tests/dashboard-polarstar.mjs`（含 mock 的 `/api/v1/catalog/auth*` 保存/清除/Catalog 页签检查）通过，共 297 个 PASS；`go test ./pkg/http -run 'Static|UI|Page'` 通过；254 上新镜像内静态资源含 `codexauthpanel.js`/`catalogauthapi.js`，10010/10011 的 `/static/js/widget/common/codexauthpanel.js` 均 200，`/api/v1/catalog/auth` 仍 401（需认证），两容器 `healthy`，`/api/health` 返回 `2.1.0`/`0e380c2c-codex-auth-ui`，polarstar 探测 `node-250/node-254 recovered`，客户机状态与重启前一致。
- 254 的 `lightstar`/`polarstar` 更新为 `lightstar:2.1.0-polarstar-20261217-170443`（构建标识 `0e380c2c-codex-auth-ui`）；备份与回滚 `/root/polarstar-deploy/20261217-170443/`（含 `ROLLBACK.txt`），保留旧镜像 `lightstar:2.1.0-polarstar-20261217-164817`。

### 11.100 2026-12-17 Codex 认证改为单选并清理旧后端配置

- 行为：Codex 登录态（`auth.json`）、DeepSeek 后端 API Key、codex-lb 后端 token 现在是互斥的三种认证方式。`CatalogAuths.SetCodex/SetDeepSeek/SetCodexLB` 在一次原子 catalog 写入中保留目标项并清空另外两项（写盘失败整体回滚）；`PUT` 任一认证接口同样清除另外两项，响应和 `export` 只包含当前选中项。`clear` 只清除当前项，不再存在多凭据优先级。
- Dashboard：PolarStar **Catalog → Codex 认证** 页签改成单选 radio（Codex 登录态 / DeepSeek / codex-lb），只展示所选方式的表单；保存后其他状态徽标变为「未配置」，清除前仍有确认框。中英文 i18n 更新为单选说明。
- Bootstrap：生成的 `~/.codex/config.toml` 带 `# Managed by LightStar bootstrap; do not edit.` 标记。每次引导先清理带标记的旧 `config.toml`/`models.json`；选择任一 Codex 认证方式时还会按旧版生成签名清理未标记的 DeepSeek/codex-lb 配置，切回 Codex 登录态后不会再残留旧 provider。用户自行创建且不带标记/生成签名的配置保持不变。
- 验证：`go test ./pkg/bootstrap ./pkg/service ./pkg/schema ./pkg/http/api`（相关用例）与 `go build` 通过；`tests/dashboard-polarstar.mjs` 通过（299 PASS，含单选保存替换、状态徽标、清除确认、不回显密钥）；镜像内确认新面板含 `data-auth-method`，`lightstar` 含新配置标记。
- 254 的 `lightstar`/`polarstar` 更新为 `lightstar:2.1.0-polarstar-20261217-172800`（构建标识 `0e380c2c-single-auth`）；两容器 `healthy`，`/api/health` 返回 `2.1.0` / `0e380c2c-single-auth`，`/static/js/widget/common/codexauthpanel.js` 含单选控件，`/api/v1/catalog/auth` 仍为 401（需认证），polarstar 探测 `node-250/node-254 recovered`，重启前后 `virsh list --all` 一致。
- 备份与回滚：254 `/root/polarstar-deploy/20261217-172800/`（含 `ROLLBACK.txt`），保留旧镜像 `lightstar:2.1.0-polarstar-20261217-170443`。

### 11.101 2026-12-17 暴露 Codex 后端服务器地址并支持自定义

- 存储/API：catalog 的 DeepSeek 与 codex-lb 认证现在同时保存服务器 **base URL**。默认分别为 `https://api.deepseek.com/` 与 `http://codex.easystack.cn:2455/backend-api/codex`；`GET /api/v1/catalog/auth` 返回有效 `baseUrl`，`PUT /api/v1/catalog/auth/{deepseek,codex-lb}` 接受 `{"apiKey":"...","baseUrl":"..."}`，`/export` 也带所选后端的 base URL。`baseUrl` 为空时使用默认值；已配置时只提交 `baseUrl`（不重复提交 key）会保留原 key。base URL 校验为绝对 http(s) 地址，拒绝用户名密码、空白与控制字符。
- Dashboard/CLI：PolarStar **Catalog → Codex 认证** 的 DeepSeek/codex-lb 表单新增服务器地址字段，默认值由状态接口预填并可修改；只改地址时凭据输入框可留空。`starctl catalog auth set-deepseek|set-codex-lb` 新增 `--base-url`（并支持 `DEEPSEEK_BASE_URL`/`CODEX_LB_BASE_URL`），`show` 增加 BASE URL 列。
- Bootstrap：`bootstrap.Config` 新增 `DeepSeekBaseURL`/`CodexLBBaseURL`，首启、rerun、节点本地环境、PolarStar 集群环境下发与 diagnostics 全部透传；生成的 `~/.codex/config.toml` 使用自定义 `base_url`（缺省时用默认值）。
- 验证：`go build ./pkg/... ./cmd/...` 与 `go test ./pkg/bootstrap ./pkg/service ./pkg/schema ./cmd/starctl -count=1`、相关 `pkg/http/api` 用例通过；`tests/dashboard-polarstar.mjs` 通过（300 PASS，新增默认地址预填、自定义地址保存、只改地址保留 key 的检查）。
- 254 的 `lightstar`/`polarstar` 更新为 `lightstar:2.1.0-polarstar-20261217-173834`（构建标识 `0e380c2c-backend-url`）；两容器 `healthy`，`/api/health` 返回 `2.1.0` / `0e380c2c-backend-url`，静态面板含 `data-auth-base-url`，`/api/v1/catalog/auth` 仍为 401，探测 `node-250/node-254 recovered`，客户机状态未变；管理面 catalog 中已有 codex-lb 配置保留且未写入自定义 baseUrl，因此继续使用默认地址。
- 备份与回滚：254 `/root/polarstar-deploy/20261217-173834/`（含 `ROLLBACK.txt`），保留旧镜像 `lightstar:2.1.0-polarstar-20261217-172800`。

### 11.102 2026-12-17 Dashboard Codex 后端增加测试按钮

- Dashboard：PolarStar **Catalog → Codex 认证** 的 DeepSeek / codex-lb 表单新增 **测试后端** 按钮（Codex 登录态不显示）。按钮用当前表单值发送最小 Responses API 探测：凭据留空用已保存 key，服务器地址留空用保存值/默认地址；不会保存或修改 catalog。成功在内联结果区显示 provider/model/baseUrl/latency，失败显示后端 HTTP 状态与错误消息；写权限会话可见，测试期间 Save/Clear/测试按钮禁用。
- API：新增 `POST /api/v1/catalog/auth/deepseek/test`、`POST /api/v1/catalog/auth/codex-lb/test`，需要写入权限（节点 `secret:rw`，管理面 `cluster:rw`/admin）。请求体可选 `{"apiKey":"...","baseUrl":"..."}` 覆盖探测值；服务端向 `<baseUrl>/responses` 发送 `{"model":"deepseek-flash"|"gpt-6.3-astra","input":"Reply with exactly OK and nothing else.","stream":false}`，Bearer token 来自当前值/已保存值，30s 超时；成功返回 `{ok,provider,model,baseUrl,latencyMs}`，配置无效 422，后端失败 502，超时 504。
- 代码：新增 `pkg/http/api/catalog_auth_probe.go`、`pkg/http/api/catalog_auth_probe_test.go`；`CatalogAuths.ResolveForTest` 支持只读解析覆盖值；`catalogauthapi.js`、`codexauthpanel.js`、中英文 i18n 更新。
- 验证：Go 相关单测（含 fake Responses backend 校验请求路径 `/responses`、Bearer、model、stream=false、覆盖值不落盘、422/502/403）通过；`go build ./pkg/... ./cmd/...` 通过；`tests/dashboard-polarstar.mjs` 通过（304 PASS，覆盖测试按钮显隐、成功结果、失败错误、只保存不修改）。
- 254 的 `lightstar`/`polarstar` 更新为 `lightstar:2.1.0-polarstar-20261217-191538`（构建标识 `0e380c2c-backend-test`）；两容器 `healthy`，`/api/health` 返回 `2.1.0`/`0e380c2c-backend-test`，面板静态资源含 `data-auth-test`，10010/10011 的测试路由在未认证时均 401（路由存在），探测 `node-250/node-254 recovered`，客户机状态未变。部署时管理面曾探测到 codex-lb `no_accounts`/503（上游账号不可用）；11.103 将探测请求改为流式后恢复正常。DeepSeek 需在表单填入 key 后测试。
- 备份与回滚：254 `/root/polarstar-deploy/20261217-191538/`（含 `ROLLBACK.txt`），保留旧镜像 `lightstar:2.1.0-polarstar-20261217-173834`。

### 11.103 2026-12-17 修复测试按钮对 codex-lb 的流式探测

- 修因：codex-lb 的 `/responses` 要求 `stream:true`，11.102 的探测发出 `stream:false` 会得到 `400 Stream must be set to true`。现在探测请求使用 `{"model":...,"input":...,"stream":true}`，`Accept: text/event-stream`；HTTP 2xx 即判定成功且不读取完整 SSE 流，非 2xx 才读取有限错误体并解析 `error.message`。
- 验证：DeepSeek 与 codex-lb 的真实 `/responses` 请求均返回 `200 text/event-stream` 和 `response.created`；隔离 `CODEX_HOME` 下用 Codex CLI 0.178 验证三种认证均可输出 `OK`——Codex 登录态（仅 `auth.json`）、DeepSeek（仅生成的 `config.toml`，无 `auth.json`）、codex-lb（仅生成的 `config.toml`，无 `auth.json`）。macOS 本机测 Codex HTTPS 时需 `SSL_CERT_FILE=/etc/ssl/cert.pem`，客户机 Linux 一般不需设置。
- 自动测试：Go 相关测试与 `go build ./pkg/... ./cmd/...` 通过；`tests/dashboard-polarstar.mjs` 通过（304 PASS，覆盖测试按钮显隐、成功/失败提示、覆盖值不写入 catalog）。
- 254 的 `lightstar`/`polarstar` 更新为 `lightstar:2.1.0-polarstar-20261217-191935`（构建标识 `0e380c2c-backend-test-stream`）；两容器 `healthy`，`/api/health` 返回 `2.1.0`/`0e380c2c-backend-test-stream`，10010/10011 的 DeepSeek/codex-lb 测试路由未认证均 401（路由存在），探测 `node-250/node-254 recovered`。部署窗口内新建的 `openlan-r3` 客户机由其他操作创建，未受影响或删除；此前客户机保持不变。
- 备份与回滚：254 `/root/polarstar-deploy/20261217-191935/`（含 `ROLLBACK.txt`），保留旧镜像 `lightstar:2.1.0-polarstar-20261217-191538`。

### 11.104 2026-12-17 Codex 认证说明去掉高亮

- 变更：Catalog → Codex 认证页签顶部的单选/写入说明不再使用 `alert alert-info` 背景高亮，改为普通小号灰色说明文字；测试结果的成功/失败提示仍保留 alert 样式。
- 验证：`tests/dashboard-polarstar.mjs` 通过（304 PASS）；254 静态资源确认说明为普通 `text-muted`，不再包含 `alert-info` 说明块。
- 254 的 `lightstar`/`polarstar` 更新为 `lightstar:2.1.0-polarstar-20261217-192248`（构建标识 `0e380c2c-auth-note-plain`）；两容器 `healthy`，`/api/health` 返回 `2.1.0`/`0e380c2c-auth-note-plain`，探测 `node-250/node-254 recovered`。
- 备份与回滚：254 `/root/polarstar-deploy/20261217-192248/`（含 `ROLLBACK.txt`），保留旧镜像 `lightstar:2.1.0-polarstar-20261217-191935`。

### 11.105 2026-12-17 Codex 认证改为可同时配置、默认单选、模型/思考模式和 Codex API Key

- 行为：Codex/DeepSeek/codex-lb 三个提供方可以同时保存，不再互相清除；catalog 新增 `active` 默认项。首次保存且无默认时自动选中；之后保存其他项不改变默认；清除非默认项不影响默认；清除默认项自动回退到另一个已配置提供方，全部清除后默认为空。`CatalogAuths.Load` 会把旧单配置 catalog 的已配置项归一化为默认项。
- Codex 认证：新增 API Key 模式，生成 `~/.codex/auth.json`（`auth_mode=apikey`、`OPENAI_API_KEY`）和 `~/.codex/config.toml`（`model_provider=codex-api`、`requires_openai_auth=true`、可自定义 `base_url`），保留 auth.json 上传模式并支持在配置中设置模型/思考模式。API：`PUT /api/v1/catalog/auth/codex` 支持 `authMode=apikey|authjson`、`apiKey`/`content`、`baseUrl`、`model`、`reasoningEffort`；新增 `PUT /api/v1/catalog/auth/active`、`POST /api/v1/catalog/auth/codex/test`；候选测试请求和保存请求都会写入所选 `model` 与 `reasoning.effort`。
- 模型/think：三个提供方都有可自定义模型输入 + 思考模式下拉（DeepSeek 建议 `low/high/max`，Codex/codex-lb 建议 `low/medium/high/xhigh/max/ultra`；服务端校验支持 `minimal/low/medium/high/xhigh/max/ultra`）。默认模型/思考模式：Codex gpt-6.3-astra/high、DeepSeek deepseek-flash/high、codex-lb gpt-6.3-astra/high；`base_url`、模型、思考模式留空时使用默认值，已配置提供方留空凭据可只更新设置并保留原 key。
- Bootstrap：只安装 active 提供方的文件；DeepSeek/codex-lb/Codex 配置使用选定 model/think。新增 `.lightstar-auth.managed` 标记，切换到非 Codex 提供方时清理本功能写入的 auth.json；config.toml/models.json 仍按托管标记和旧签名清理。
- Dashboard：三个卡片同时可见，顶部默认认证单选只允许已配置项、点选即保存；Codex 卡片支持 API Key/auth.json 切换和 auth.json 文件上传；每个卡片独立保存/清除/测试，显示模型、思考模式和服务器地址，测试结果按卡片显示；只读身份看到状态与设置摘要。CLI 增加 `--model`、`--reasoning-effort`、Codex `--auth-mode/--api-key`、`use` 命令。
- 验证：Go 受影响包测试通过（service/bootstrap/schema/http/api/starctl，含 API 多配置/默认回退/Codex 双模式/模型/think/测试接口/集群下发）；`go build ./pkg/... ./cmd/...` 通过；Dashboard 浏览器测试 308 PASS。隔离 `CODEX_HOME` 下用 Codex CLI 0.178 验证 Codex API Key 模式（auth.json apikey + codex-api provider，真实 DeepSeek 端点）输出 OK，DeepSeek/codex-lb 也输出 OK；auth.json 模式配置的 model/think 已被 Codex 识别，但本机 ChatGPT 登录态 refresh token 已在多次测试中失效，未再完成新的真实请求（此前登录态已验证过 OK；重新 `codex login` 后可复测）。
- 254 部署：`lightstar:2.1.0-polarstar-20261217-194638`（构建标识 `0e380c2c-auth-multi-default`）；两容器 `healthy`，`/api/health` 返回 `2.1.0`/`0e380c2c-auth-multi-default`；active/codex/deepseek/codex-lb 路由已注册（未认证返回 401，POST active 为 405），静态资源含 `data-auth-active` 等新控件，探测 `node-250/node-254 recovered`，客户机列表未变化。
- 备份与回滚：254 `/root/polarstar-deploy/20261217-194638/`（含 `ROLLBACK.txt`），保留旧镜像 `lightstar:2.1.0-polarstar-20261217-192248`。

### 11.106 2026-12-17 Codex / DeepSeek / codex-lb 配置卡片边框调亮

- 变更：Dashboard 的 Codex 认证三个配置卡片边框由通用 `--card-border`（`#2e2e2e`）改为稍亮的 `#4a4a4a`，仍使用 1px 边框；浏览器测试增加计算样式断言 `rgb(74, 74, 74)`。
- 验证：`tests/dashboard-polarstar.mjs` 通过（308 PASS）。
- 254 部署：`lightstar:2.1.0-polarstar-20261217-195623`（构建标识 `0e380c2c-auth-card-border`）；两容器 `healthy`，`/api/health` 返回 `2.1.0`/`0e380c2c-auth-card-border`，静态 `main.css` 已包含新边框规则，探测 `node-250/node-254 recovered`，客户机列表未变化。
- 备份与回滚：254 `/root/polarstar-deploy/20261217-195623/`（含 `ROLLBACK.txt`），保留旧镜像 `lightstar:2.1.0-polarstar-20261217-194638`。

### 11.107 2026-12-17 汇总本地其他会话修改重新升级 254

- 检查：工作区存在其他会话的未提交修改，运行时代码集中在 `pkg/`、`cmd/`、`dist/`、`docker/`、`go.mod`/`go.sum`/`vendor/`/`VERSION`。与 254 上次构建快照 `20261217-195623` 做 `rsync -nrc` 对比，除符号链接跳过提示外无文件差异，说明上次镜像已包含这些运行时修改。
- 重新升级：仍按当前完整工作区重新同步运行时代码目录并重建镜像，避免遗漏后续变更。新镜像 `lightstar:2.1.0-polarstar-20261217-195907`（构建标识 `0e380c2c-all-local`）；两容器 `healthy`，`/api/health` 返回 `2.1.0`/`0e380c2c-all-local`，探测 `node-250/node-254 recovered`，客户机列表未变化，管理面 `catalog.json`/`catalog.key` 保持原样。
- 未进入运行镜像：`docs/`、`tests/`、`python/`、README、根目录 `.patch`、Go 工具链压缩包、`.gomodcache/`；`docker/libvirtd.Dockerfile` 是独立 libvirtd 镜像构建文件，254 当前运行组合未使用该镜像，未另外构建。
- 备份与回滚：254 `/root/polarstar-deploy/20261217-195907/`（含 `ROLLBACK.txt`），保留旧镜像 `lightstar:2.1.0-polarstar-20261217-195623`。

### 11.108 2026-12-17 诊断弹窗高度为日志留出更多空间

- 调整：诊断弹窗（诊断日志/verdict/drift/bundles 共用）高度由 `min(80vh, 700px)` 提高到 `min(90vh, 860px)`；日志 transcript 的 `max-height` 由 `26rem` 提高到 `32rem`，宽度 `min(960px, 94vw)` 保持不变，避免切换页签时弹窗尺寸跳动。
- 验证：`tests/dashboard-tasks.mjs` 通过（204 PASS，新增弹窗高度断言）；`tests/dashboard-polarstar.mjs` 通过（308 PASS）。
- 254 部署：`lightstar:2.1.0-polarstar-20261217-200633`（构建标识 `e5edf020-diag-logs-height`）；两容器 `healthy`，`/api/health` 返回 `2.1.0`/`e5edf020-diag-logs-height`，`modal.css`/`main.css` 已包含新高度规则，探测 `node-250/node-254 recovered`，客户机列表未变化。
- 备份与回滚：254 `/root/polarstar-deploy/20261217-200633/`（含 `ROLLBACK.txt`），保留旧镜像 `lightstar:2.1.0-polarstar-20261217-195907`。

### 11.109 2026-12-17 诊断日志文本区去掉底部外边距

- 变更：诊断日志的 transcript `<pre>` 增加 `mb-0`，去掉浏览器默认的底部外边距；日志框仍保留原有内边距和圆角。
- 验证：`tests/dashboard-tasks.mjs` 通过（204 PASS，新增日志文本区 `margin-bottom: 0` 断言）；`tests/dashboard-polarstar.mjs` 通过（308 PASS）。
- 254 部署：`lightstar:2.1.0-polarstar-20261217-201143`（构建标识 `8d78886a-log-margin`）；两容器 `healthy`，`/api/health` 返回 `2.1.0`/`8d78886a-log-margin`，静态 JS 已包含 `bootstrap-log diag-log mb-0`，探测 `node-250/node-254 recovered`，客户机列表未变化。
- 备份与回滚：254 `/root/polarstar-deploy/20261217-201143/`（含 `ROLLBACK.txt`），保留旧镜像 `lightstar:2.1.0-polarstar-20261217-200633`。

### 11.110 2026-12-18 Codex 认证配置卡片改为紧凑网格

- 变更：Catalog → Codex 认证页的三个提供方卡片不再各自占满一行，改为响应式网格（`col-12 col-md-6 col-xl-4`，宽屏 3 张/行、中等屏 2 张/行）；卡片内边距和表单项间距收紧，模型与思考模式字段改为卡片内上下排列，卡片使用 `h-100` 等高，操作按钮支持换行。
- 验证：`tests/dashboard-polarstar.mjs` 通过。
- 254 部署：`lightstar:2.1.0-polarstar-20261218-011215`（构建标识 `bb61a2ef-auth-cards-grid`）；两容器 `healthy`，10010/10011 `/api/health` 返回 `2.1.0`/`bb61a2ef-auth-cards-grid`；容器内 `codexauthpanel.js`、`main.css` 的 sha256 与工作区一致，静态 JS 已包含 `codex-auth-cards` 与 `col-12 col-md-6 col-xl-4`，探测 `node-250/node-254 recovered`。部署窗口内客户机列表发生其他会话操作（`ovs-r10`/`ovs-r11` 移除、`ovs-r12` 新增），本次仅重建容器未操作客户机。
- 备份与回滚：254 `/root/polarstar-deploy/20261218-011215/`（含 `ROLLBACK.txt`），保留旧镜像 `lightstar:2.1.0-polarstar-20261217-201143`。

### 11.111 2026-12-18 Codex 认证卡片去掉绿色状态高亮

- 变更：Catalog → Codex 认证三个卡片的 `Configured`/`Not configured` 状态徽章、默认认证单选旁徽章和 `In use` 徽章不再使用 `badge-success` 绿色，统一为中性 `badge-secondary` 灰色。
- 254 部署：`lightstar:2.1.0-polarstar-20261218-022307`（构建标识 `60158d0b-neutral-badges`，基于 `60158d0b` 加本次 `codexauthpanel.js` 改动构建，未包含工作区其他并行改动）；两容器 `healthy`，10010/10011 `/api/health` 返回 `2.1.0`/`60158d0b-neutral-badges`；容器内 `codexauthpanel.js` sha256 与工作区一致，探测 `node-250/node-254 recovered`，运行中客户机列表未变化。
- 备份与回滚：254 `/root/polarstar-deploy/20261218-022307/`（含 `ROLLBACK.txt`），保留旧镜像 `lightstar:2.1.0-polarstar-20261218-011215`。

### 11.112 2026-12-18 Diagnostics 支持下载 AI 报告，修复 bootstrap 路径持久化

- 变更：Diagnostics 的日志页签现在会列出项目仓库 `.star/ai-report.md`（通过 guest agent `guest-exec` 读取），可在线查看并下载为 `ai-report.md`；新增 `GuestExecWait` 等待 guest-exec 输出。SSH access 也作为 Diagnostics 的一个页签（节点本地可编辑地址/端口映射，PolarStar 下只读）。Codex 认证卡片的绿色状态徽章改为中性灰色。创建环境时把解析后的 `project.path`/`project.auto.path` 写回环境记录；默认 post-create runner 从 `/var/lib/lightstar-bootstrap/env` 的 `BOOT_REPO`/`BOOT_AUTO` 恢复工作目录与自动化仓库，手动从其他目录执行也能找到正确路径。
- 验证：`pkg/http/api` 的日志/环境/诊断相关测试、`pkg/compute`、`pkg/bootstrap` 通过；`tests/dashboard-tasks.mjs` 与 `tests/dashboard-polarstar.mjs` 通过（此前回归）。
- 254 升级：`lightstar:2.1.0-polarstar-20261218-024446`（构建标识 `60158d0b-diag-ai-report`，基于 `60158d0b` 加本轮本地修改构建，未包含工作区中其他会话的 cluster/schema/service 改动）；两容器 `healthy`，10010/10011 `/api/health` 返回 `2.1.0`/`60158d0b-diag-ai-report`，容器内 `sshinfo.js`、`diagnostics.js`、`codexauthpanel.js` 的 sha256 与工作区一致，探测 `node-250/node-254 recovered`，运行中客户机列表未变化。
- 备份与回滚：254 `/root/polarstar-deploy/20261218-024446/`（含 `ROLLBACK.txt`），保留旧镜像 `lightstar:2.1.0-polarstar-20261218-022307`。

### 11.113 2026-12-18 Diagnostics 按 Markdown 渲染 AI 报告，AI 复核增加失败原因分析

- 变更：Diagnostics 日志查看器对 `ai-report` 按 Markdown 渲染（标题、列表、表格、引用、代码块、强调、链接；原始 HTML 转义，仅 http(s)/mailto 链接可点击，客户机本地路径链接显示为带提示的文本）；新增前端 `lib/markdown.js` 与对应样式、`tests/markdown.mjs`。默认 post-create 的 AI prompt 增加失败原因分析要求：失败时必须列出失败项、直接原因、根因判断（区分证据与推测）、排查/修复建议，证据不足标记无法确认；同步更新 CLI/自动化文档。
- 验证：`tests/markdown.mjs`、`tests/dashboard-tasks.mjs`（新增 AI 报告 Markdown 断言）、`tests/dashboard-polarstar.mjs`、`pkg/bootstrap` 相关测试通过。
- 254 升级：`lightstar:2.1.0-polarstar-20261218-025637`（构建标识 `60158d0b-ai-failure-md`，基于 `60158d0b` 叠加本轮本地修改，未包含其他会话的 cluster/schema/service 改动）；两容器 `healthy`，10010/10011 `/api/health` 返回 `2.1.0`/`60158d0b-ai-failure-md`，容器内 `markdown.js`、`diagnostics.js`、`main.css` 的 sha256 与工作区一致，二进制包含“失败原因分析” prompt，探测 `node-250/node-254 recovered`，运行中客户机列表未变化。
- 备份与回滚：254 `/root/polarstar-deploy/20261218-025637/`（含 `ROLLBACK.txt`），保留旧镜像 `lightstar:2.1.0-polarstar-20261218-024446`。

### 11.114 2026-12-18 AI 报告要求先列失败 case 清单再逐个分析原因

- 变更：默认 post-create 的 AI prompt 要求测试失败时先列出所有具体失败的 case/测试名称清单（尽量带完整名称、文件或行号），再按清单顺序逐个 case 分析错误输出/失败断言、直接原因、根因判断（区分证据与推测）和排查/修复建议；允许附共性根因汇总但不能替代逐 case 分析。同步更新 CLI、自动化文档和模板 README。
- 验证：`pkg/bootstrap` 相关测试通过（断言 prompt 包含失败用例清单与逐 case 原因要求）。
- 254 升级：`lightstar:2.1.0-polarstar-20261218-030343`（构建标识 `60158d0b-ai-fail-list`，基于 `60158d0b` 叠加本轮本地修改，未包含其他会话改动）；两容器 `healthy`，10010/10011 `/api/health` 返回 `2.1.0`/`60158d0b-ai-fail-list`，二进制包含“失败用例清单”与“逐 case 原因”prompt，探测 `node-250/node-254 recovered`，运行中客户机列表未变化。
- 备份与回滚：254 `/root/polarstar-deploy/20261218-030343/`（含 `ROLLBACK.txt`），保留旧镜像 `lightstar:2.1.0-polarstar-20261218-025637`。

### 11.115 2026-12-18 Codex 生成配置自动信任项目仓库目录

- 变更：bootstrap 生成的 `~/.codex/config.toml`（各认证提供方，首启与 rerun 一致）追加 `[projects."<项目检出路径>"]` 与 `trust_level = "trusted"`，使 AI 复核及后续 Codex 会话信任项目仓库目录；补充配置/rerun 测试断言，并更新 CLI、自动化文档。同步把最新 `post-create.sh` 与保留 prepare/build/case 注释的 `ai.sh` 更新到客户机 ovs-r12（192.168.236.110），guest 的 `.codex/config.toml` 已包含信任项。
- 验证：`go test ./pkg/bootstrap -count=1` 通过。
- 254 升级：`lightstar:2.1.0-polarstar-20261218-032253`（构建标识 `60158d0b-codex-trust`，基于 `60158d0b` 叠加本轮本地修改，未包含其他会话改动）；两容器 `healthy`，10010/10011 `/api/health` 返回 `2.1.0`/`60158d0b-codex-trust`，二进制包含信任配置与“失败用例清单”prompt，探测 `node-250/node-254 recovered`，运行中客户机列表未变化。
- 备份与回滚：254 `/root/polarstar-deploy/20261218-032253/`（含 `ROLLBACK.txt`），保留旧镜像 `lightstar:2.1.0-polarstar-20261218-030343`。

### 11.116 2026-12-18 调小 Diagnostics 弹窗与文本框高度

- 变更：诊断弹窗高度由 `min(90vh, 860px)` 调小为 `min(80vh, 720px)`；日志/AI 报告文本框 `.diag-log` 最小高度由 `12rem` 调为 `9rem`、最大高度由 `32rem` 调为 `24rem`。同步更新浏览器测试的高度断言。
- 验证：`tests/dashboard-tasks.mjs` 全部通过。
- 254 升级：`lightstar:2.1.0-polarstar-20261218-034102`（构建标识 `60158d0b-diag-height`，基于 `60158d0b` 叠加本轮本地修改，未包含其他会话改动）；两容器 `healthy`，10010/10011 `/api/health` 返回 `2.1.0`/`60158d0b-diag-height`，容器内 `main.css`/`modal.css` sha256 与工作区一致，探测 `node-250/node-254 recovered`，运行中客户机列表未变化。
- 备份与回滚：254 `/root/polarstar-deploy/20261218-034102/`（含 `ROLLBACK.txt`），保留旧镜像 `lightstar:2.1.0-polarstar-20261218-032253`。

### 11.117 2026-12-18 Diagnostics 弹窗去掉主体滚动条并合并本地全部修改升级 254

- 变更：诊断弹窗高度由 `min(80vh, 720px)` 调为 `min(90vh, 780px)`，日志/AI 报告文本框仍为 `9rem–24rem`，使日志页签内容完整显示且 `.modal-body` 不再出现滚动条；浏览器测试增加 `scrollHeight <= clientHeight` 断言。随后按要求将工作区全部本地修改（包含其他会话的 cluster/schema/service/API 及本轮 AI/Diagnostics 改动）一并构建升级。
- 验证：`tests/dashboard-tasks.mjs` 全部通过；全量本地源码构建成功。
- 254 升级：最终运行镜像 `lightstar:2.1.0-polarstar-20261218-034923`（构建标识 `60158d0b-all-local-ai`，包含当前工作区全部修改）；两容器 `healthy`，10010/10011 `/api/health` 返回 `2.1.0`/`60158d0b-all-local-ai`，容器内 `modal.css`/`main.css` sha256 与工作区一致，二进制包含“失败用例清单”与 `trust_level` 配置，探测 `node-250/node-254 recovered`，运行中客户机列表未变化；中间镜像 `lightstar:2.1.0-polarstar-20261218-034733`（`60158d0b-diag-fit`）已构建过。
- 备份与回滚：254 `/root/polarstar-deploy/20261218-034923/`（含 `ROLLBACK.txt`），保留旧镜像 `lightstar:2.1.0-polarstar-20261218-034733`。

### 11.118 2026-12-18 修复 bootstrap rerun 丢失 Codex 认证配置

- 问题：ovs-r12 执行 bootstrap rerun 后 `/root/.codex/config.toml` 与 `auth.json` 消失，`star-ai.log` 报 `Not logged in`。根因：PolarStar 托管环境创建时由管理面下发 catalog 认证，但 rerun 请求经通用节点代理到达节点后，节点只读取自己的 catalog（254 节点无该文件），`planCodexAuth` 为空触发清理命令，删除了带托管标记的 `config.toml`/`auth.json`。
- 修复：管理面代理对管理面托管环境成员的 `/bootstrap/rerun`（instance 与 environment 路径）注入管理面 catalog 快照；节点 rerun 接口读取可选 `catalogAuth` 并优先用于 `environmentBootstrapConfig`，无值时仍回退节点 catalog。补充 override 与代理注入测试。
- 验证：`pkg/http/api` 相关 catalog auth/rerun 测试通过。
- 254 升级：`lightstar:2.1.0-polarstar-20261218-055043`（构建标识 `60158d0b-rerun-catalog-auth`，包含当前工作区全部修改）；两容器 `healthy`，10010/10011 `/api/health` 返回 `2.1.0`/`60158d0b-rerun-catalog-auth`，探测 `node-250/node-254 recovered`，运行中客户机列表未变化。
- 备份与回滚：254 `/root/polarstar-deploy/20261218-055043/`（含 `ROLLBACK.txt`），保留旧镜像 `lightstar:2.1.0-polarstar-20261218-034923`。

### 11.119 2026-12-18 提交本地全部修改并升级 254 到 `47ec3324`

- 提交：`47ec3324`（`Scope cluster resources by owner and surface AI diagnostics`，已推送 `origin/master`）。内容：管理面资源归属/公开可见性扩展（节点、网络、数据存储、模板、镜像、密钥与环境）、按归属过滤集群代理和目录复制、集群 VXLAN 网络归属；Diagnostics 增加 AI 报告查看/下载与 Markdown 渲染及 SSH 页签；bootstrap rerun 携带管理面 catalog 认证、Codex 配置信任项目目录、post-create AI 复核要求逐 case 分析失败原因。同时保留无归属目录记录的自动化兼容行为、环境 `cluster:r` 只读语义、preflight 错误码和本地节点删除行为。
- 验证：`GOCACHE=$PWD/.gocache go test -mod=vendor ./pkg/... ./cmd/...` 全部通过（含 `pkg/http`、`pkg/http/api`）；`tests/dashboard-tasks.mjs`、`tests/dashboard-polarstar.mjs` 与纯前端测试全部通过。
- 254 升级：源码从 `git archive HEAD`（`47ec3324`）导出到 `/root/lightstar-build-20261218-080023/`，`Dockerfile.deploy` + `--build-arg COMMIT=47ec3324` 构建；镜像 `lightstar:2.1.0-polarstar-20261218-080023`（id `116f02fc9776`，同时打 `lightstar:2.1.0`）。节点 compose image 指向新 tag 后 `docker compose -p lightstar -f docker-compose.yml -f docker-compose.polarstar.yml up -d --no-deps --force-recreate --no-build --pull never lightstar polarstar`。
- 验证结果：两容器 `healthy`，10010/10011 `/api/health` 返回 `2.1.0`/`47ec3324`，`/ui/login` 均 200；容器内 `/var/lightstar/static` 全部 352 个文件与工作区 sha256 一致；升级前后运行中客户机 `dpdk-es9.01`、`openlan-r2`、`openlan-r3`、`ovs-r12`、`ub24.2` 保持不变；管理面 `cluster probe node-250/node-254 recovered`，核心配置文件（auth/permission/catalog/cluster/owners/environments/secrets/images/templates/datastores）未变化。
- 备份与回滚：254 `/root/polarstar-deploy/20261218-080023/`（含升级前 compose/env、lightstar-conf、polarstar-conf、容器与镜像记录、`running-guests-before.txt`、`ROLLBACK.txt`），并在 `/opt/lightstar/docker-compose.yml.bak-20261218-080023` 保留节点 compose；保留旧镜像 `lightstar:2.1.0-polarstar-20261218-055043`。回滚：恢复备份 compose，`docker tag lightstar:2.1.0-polarstar-20261218-055043 lightstar:2.1.0`，再 force-recreate 两容器。

### 11.120 2026-12-18 owner 为空兼容为 admin 并再次升级 254

- 提交：`1ed0be2b`（`Treat empty resource owners as the administrator`，已推送 `origin/master`）。新增 `schema.NormalizeOwner`/`DefaultOwner=admin`，owner 为空时在权限判断、按 owner 过滤和返回给界面前统一归一化为 `admin`：适用于目录资源（模板、镜像、密钥）、环境、实例、集群节点以及管理面资源可见性/可写性；原 ownerless 记录因此只对管理员（含管理员身份/管理员 scope）可见可写，不再对所有密码会话或自动化 token 放开。
- 验证：`GOCACHE=$PWD/.gocache go test -mod=vendor ./pkg/... ./cmd/...` 通过；补充了 `TestOwnerEmptyNormalizesToAdmin`、`TestEnvironmentListMatchesLegacyEmptyOwnerAsAdmin`，并把原测试中 bob 使用 ownerless 模板/密钥的场景改为显式设置 owner。
- 254 升级：源码从 `git archive HEAD`（`1ed0be2b`）导出到 `/root/lightstar-build-20261218-082113/`，`Dockerfile.deploy` + `--build-arg COMMIT=1ed0be2b` 构建；镜像 `lightstar:2.1.0-polarstar-20261218-082113`（id `ec4172262c89`，同时打 `lightstar:2.1.0`）。节点 compose image 指向新 tag 后 force-recreate `lightstar` 与 `polarstar`。
- 验证结果：两容器 `healthy`，10010/10011 `/api/health` 返回 `2.1.0`/`1ed0be2b`，`/ui/login` 均 200；容器内 `/var/lightstar/static` 全部 352 个文件与工作区 sha256 一致；运行中客户机列表保持 `dpdk-es9.01`、`openlan-r2`、`openlan-r3`、`ovs-r12`、`ub24.2`；核心配置文件未变化，`cluster probe node-250/node-254 recovered`。
- 备份与回滚：254 `/root/polarstar-deploy/20261218-082113/`（含升级前 compose/env、lightstar-conf、polarstar-conf、容器与镜像记录、`running-guests-before.txt`、`ROLLBACK.txt`）及 `/opt/lightstar/docker-compose.yml.bak-20261218-082113`；保留旧镜像 `lightstar:2.1.0-polarstar-20261218-080023`。回滚：恢复备份 compose，`docker tag lightstar:2.1.0-polarstar-20261218-080023 lightstar:2.1.0`，再 force-recreate 两容器。

### 11.121 2026-12-18 新增 owner-admin 权限组与 owner 权限测试矩阵

- 提交：`56862bc4`（`Add owner-admin permission group and owner scope matrix`，已推送 `origin/master`）。
- 权限组：新增管理面预设 `owner-admin`，展开为 `catalog:rw`、`image:rw`、`guest:rw`、`network:rw`。新增管理面 scope `catalog:rw`、`guest:rw`、`network:rw`；`image:r`/`image:rw` 作为节点与管理面共享 scope；`:rw` 自动覆盖对应的 `:r`。管理面按资源类型在 typed API、节点代理、目录认证和任务接口上强制这些 scope，并保留 owner/public 检查；token 只有在显式携带 `admin` scope 时才绕过 owner 限制（管理员账号的普通资源 token 不再全量绕过）。PolarStar 令牌对话框与 i18n/文档已加入该预设。
- 测试：新增 `TestOwnerAdminPermissionMatrix`（`pkg/http/api/owner_permission_matrix_test.go`），覆盖管理员会话、bob/admin 两个账号的 owner-admin token、own/public/ownerless 资源、目录/镜像/客户机/网络列表与写操作、scope 隔离、节点与用户接口边界、owner 变更以及代理删除；同时补充 `ScopeGroupNames`/`NormalizeScopesForRole` 用例并更新受影响的既有测试。`go test -mod=vendor ./pkg/... ./cmd/...`、`tests/dashboard-tasks.mjs`、`tests/dashboard-polarstar.mjs` 与纯前端测试全部通过。
- 254 升级：源码从 `git archive HEAD`（`56862bc4`）导出到 `/root/lightstar-build-20261218-084419/`，`Dockerfile.deploy` + `--build-arg COMMIT=56862bc4` 构建；镜像 `lightstar:2.1.0-polarstar-20261218-084419`（id `b6e16f8ba296`，同时打 `lightstar:2.1.0`）。节点 compose image 指向新 tag 后 force-recreate `lightstar` 与 `polarstar`。
- 验证结果：两容器 `healthy`，10010/10011 `/api/health` 返回 `2.1.0`/`56862bc4`，`/ui/login` 均 200；容器内 `/var/lightstar/static` 全部 352 个文件与工作区 sha256 一致，静态 `permission.js` 含 `owner-admin`；运行中客户机列表保持 `dpdk-es9.01`、`openlan-r2`、`openlan-r3`、`ovs-r12`、`ub24.2`；核心配置文件未变化，`cluster probe node-250/node-254 recovered`。
- 备份与回滚：254 `/root/polarstar-deploy/20261218-084419/`（含升级前 compose/env、lightstar-conf、polarstar-conf、容器与镜像记录、`running-guests-before.txt`、`ROLLBACK.txt`）及 `/opt/lightstar/docker-compose.yml.bak-20261218-084419`；保留旧镜像 `lightstar:2.1.0-polarstar-20261218-082113`。回滚：恢复备份 compose，`docker tag lightstar:2.1.0-polarstar-20261218-082113 lightstar:2.1.0`，再 force-recreate 两容器。

### 11.122 2026-12-18 重设计所有者与可见性对话框并升级 254

- 提交：`b1351b8d`（`Redesign the owner dialog with visibility controls`，已推送 `origin/master`）。
- 变更：新增共享 `OwnerDialog`（`pkg/http/static/js/widget/common/ownerdialog.js`），替换客户机/目录/网络/数据存储页面原有的 `window.prompt` + `window.confirm` 所有者和公开确认流程。对话框展示资源与节点摘要、所有者（仅管理员可改，按 owner 授权的令牌只读）以及 Private/Public 可见性卡片和说明；`setInstanceOwner` 与 `setResourceOwner` 都会提交 `public` 布尔值，客户机表/详情与目录详情显示并支持修改可见性；`tests/dashboard-polarstar.mjs` 覆盖客户机公开可见性、目录资源 owner/public 更新和 `#owner-modal` 重设计交互。
- 验证：`LIGHTSTAR_TEST_CHROME_NO_SANDBOX=1 node tests/dashboard-polarstar.mjs`、`node tests/dashboard-tasks.mjs`、纯前端测试通过；Go 全量测试保持通过。
- 254 升级：源码从 `git archive HEAD`（`b1351b8d`）导出到 `/root/lightstar-build-20261218-085418/`，`Dockerfile.deploy` + `--build-arg COMMIT=b1351b8d` 构建；镜像 `lightstar:2.1.0-polarstar-20261218-085418`（id `b4449b71d304`，同时打 `lightstar:2.1.0`）。force-recreate `lightstar` 与 `polarstar`。
- 验证结果：两容器 `healthy`，10010/10011 `/api/health` 返回 `2.1.0`/`b1351b8d`，`/ui/login` 均 200；容器内 `/var/lightstar/static` 全部 353 个文件与工作区 sha256 一致，静态包含 `ownerdialog.js`；运行中客户机列表保持 `dpdk-es9.01`、`openlan-r2`、`openlan-r3`、`ovs-r12`、`ub24.2`；核心配置未变化，`cluster probe node-250/node-254 recovered`。
- 备份与回滚：254 `/root/polarstar-deploy/20261218-085418/`（含升级前 compose/env、lightstar-conf、polarstar-conf、容器与镜像记录、`running-guests-before.txt`、`ROLLBACK.txt`）及 `/opt/lightstar/docker-compose.yml.bak-20261218-085418`；保留旧镜像 `lightstar:2.1.0-polarstar-20261218-084419`。回滚：恢复备份 compose，`docker tag lightstar:2.1.0-polarstar-20261218-084419 lightstar:2.1.0`，再 force-recreate 两容器。

### 11.123 2026-12-18 列表页显示可见性列并升级 254

- 提交：`40243c81`（`Show resource visibility in list tables`，已推送 `origin/master`）。
- 变更：客户机、网络、数据存储和 Catalog 模板/镜像/密钥列表新增明确的 **Visibility/可见性** 列，显示本地化的 Private/Public 徽标（Catalog 行显示本地化文本）；所有者和可见性拆为独立单元格，客户端搜索包含可见性，修正数据存储 Actions 表头并对齐各页 `columnCount()`；`tests/dashboard-polarstar.mjs` 覆盖客户机与目录列表的可见性列和 guest 只读列数。
- 验证：`LIGHTSTAR_TEST_CHROME_NO_SANDBOX=1 node tests/dashboard-polarstar.mjs`、`node tests/dashboard-tasks.mjs`、纯前端测试通过；Go 全量测试保持通过。
- 254 升级：源码从 `git archive HEAD`（`40243c81`）导出到 `/root/lightstar-build-20261218-091852/`，`Dockerfile.deploy` + `--build-arg COMMIT=40243c81` 构建；镜像 `lightstar:2.1.0-polarstar-20261218-091852`（id `fbdd44b1286e6db283f539a5370336be21aef42f3c151664dc13d690da754818`，同时打 `lightstar:2.1.0`）。force-recreate `lightstar` 与 `polarstar`。
- 验证结果：两容器 `healthy`，10010/10011 `/api/health` 返回 `2.1.0`/`40243c81`，`/ui/login` 均 200；容器内 `/var/lightstar/static` 全部 353 个文件与工作区 sha256 一致，静态客户机模块包含可见性字段；运行中客户机列表保持 `dpdk-es9.01`、`openlan-r2`、`openlan-r3`、`ovs-r12`、`ub24.2`；核心配置未变化，`cluster probe node-250/node-254 recovered`。
- 备份与回滚：254 `/root/polarstar-deploy/20261218-091852/`（含升级前 compose/env、lightstar-conf、polarstar-conf、容器与镜像记录、`running-guests-before.txt`、`ROLLBACK.txt`）及 `/opt/lightstar/docker-compose.yml.bak-20261218-091852`；保留旧镜像 `lightstar:2.1.0-polarstar-20261218-085418`。回滚：恢复备份 compose，`docker tag lightstar:2.1.0-polarstar-20261218-085418 lightstar:2.1.0`，再 force-recreate 两容器。

### 11.124 2026-12-18 修复 VXLAN 网络可见性更新并升级 254

- 提交：`1a81ba2d`（`Fix manager VXLAN network visibility updates`，已推送 `origin/master`）。
- 变更：`clusterNetworkView` 从归属账本读取并返回 `public`，同时写入嵌入网络视图的所有者与可见性；聚合网络列表对 manager-owned VXLAN 网络使用 `clusterResourceVisibleWithPublic`，公开 VXLAN 网络对非所有者可见；`owner_permission_matrix_test.go` 增加 VXLAN 列表/详情公开可见性和 owner/public 更新断言。
- 验证：`go test -mod=vendor ./pkg/http/api -run 'TestOwnerAdminPermissionMatrix|TestClusterVXLANNetworkCreateAndTemplateEnvironment' -count=1`、`go test -mod=vendor ./pkg/http/api -count=1` 通过。
- 254 升级：源码从 `git archive HEAD`（`1a81ba2d`）导出到 `/root/lightstar-build-20261218-092514/`，`Dockerfile.deploy` + `--build-arg COMMIT=1a81ba2d` 构建；镜像 `lightstar:2.1.0-polarstar-20261218-092514`（id `595b2957788c969bfd5623e5716895684b7cafb43a0e547a0c4466c63da5f666`，同时打 `lightstar:2.1.0`）。force-recreate `lightstar` 与 `polarstar`。
- 验证结果：两容器 `healthy`，10010/10011 `/api/health` 返回 `2.1.0`/`1a81ba2d`，`/ui/login` 均 200；容器内 `/var/lightstar/static` 全部 353 个文件与工作区 sha256 一致；运行中客户机列表保持 `dpdk-es9.01`、`openlan-r2`、`openlan-r3`、`ovs-r12`、`ub24.2`；核心配置未变化，`cluster probe node-250/node-254 recovered`。
- 备份与回滚：254 `/root/polarstar-deploy/20261218-092514/`（含升级前 compose/env、lightstar-conf、polarstar-conf、容器与镜像记录、`running-guests-before.txt`、`ROLLBACK.txt`）及 `/opt/lightstar/docker-compose.yml.bak-20261218-092514`；保留旧镜像 `lightstar:2.1.0-polarstar-20261218-091852`。回滚：恢复备份 compose，`docker tag lightstar:2.1.0-polarstar-20261218-091852 lightstar:2.1.0`，再 force-recreate 两容器。

### 11.125 2026-12-18 修复环境客户机所有者与详情加载并升级 254

- 提交：`e5858ace`（`Fix environment guest ownership and detail loading`，已推送 `origin/master`）。
- 变更：节点 federation 的实例列表/详情补充 `loadInstanceMeta`，返回环境成员的真实 owner/labels；管理器 `applyClusterOwner` 在账本无记录时回退到节点上报的 owner（空 owner 仍归一为 admin）；`SetInstanceOwner` 的权限检查使用同样的回退；创建环境成员后向管理器归属账本写入记录；客户机详情错误卡片显示 API 的实际错误原因。补充节点元数据、owner 回退、环境账本写入测试。
- 验证：`go test -mod=vendor ./pkg/http/api -run 'TestClusterApplyOwnerFallsBackToNodeMetadata|TestClusterEnvironmentLifecycle|TestNodeInstanceIncludesAutomationMeta|TestNodeInstanceEndpoints' -count=1`、`go test -mod=vendor ./pkg/http/api -count=1`、`LIGHTSTAR_TEST_CHROME_NO_SANDBOX=1 node tests/dashboard-polarstar.mjs` 通过。
- 254 升级：源码从 `git archive HEAD`（`e5858ace`）导出到 `/root/lightstar-build-20261218-093714/`，`Dockerfile.deploy` + `--build-arg COMMIT=e5858ace` 构建；镜像 `lightstar:2.1.0-polarstar-20261218-093714`（id `0479cfeb481cda5479a8de70d8b36253093bd11ae4b89edcdc2a545ebec955eb`，同时打 `lightstar:2.1.0`）。force-recreate `lightstar` 与 `polarstar`。
- 验证结果：两容器 `healthy`，10010/10011 `/api/health` 返回 `2.1.0`/`e5858ace`，`/ui/login` 均 200；容器内 `/var/lightstar/static` 全部 353 个文件与工作区 sha256 一致；运行中客户机列表保持 `dpdk-es9.01`、`openlan-r2`、`openlan-r3`、`ovs-r12`、`tt`、`ub24.2`；核心配置未变化，`cluster probe node-250/node-254 recovered`。
- 备份与回滚：254 `/root/polarstar-deploy/20261218-093714/`（含升级前 compose/env、lightstar-conf、polarstar-conf、容器与镜像记录、`running-guests-before.txt`、`ROLLBACK.txt`）及 `/opt/lightstar/docker-compose.yml.bak-20261218-093714`；保留旧镜像 `lightstar:2.1.0-polarstar-20261218-092514`。回滚：恢复备份 compose，`docker tag lightstar:2.1.0-polarstar-20261218-092514 lightstar:2.1.0`，再 force-recreate 两容器。

### 11.126 2026-12-18 放行环境客户机 owner 的 console/SSH/diagnostics 并升级 254

- 提交：`bf73ee1a`（`Allow guest owners to use console and diagnostics`，已推送 `origin/master`）。
- 变更：`clusterOwnedRecords` 在归属账本没有记录时回退到状态为 ready 的环境成员，且账本重新分配 owner 后优先使用账本；`ClusterConsoleAllowed` 在账本/环境成员均无记录时再回退读取节点自动化 owner；manager 节点代理对 instance 请求在账本无记录时读取节点实例 owner，从而允许环境客户机的 diagnostics 读取/采集；补充环境客户机无账本记录时 console/SSH/diagnostics 放行及账本重新分配后拒绝的测试。
- 验证：`go test -mod=vendor ./pkg/http/api -run 'TestClusterConsoleAllowed|TestClusterSSHAllowed|TestClusterEnvironmentGuestConsoleAndDiagnosticsWithoutLedger' -count=1`、`go test -mod=vendor ./pkg/http/api -count=1` 通过。
- 254 升级：源码从 `git archive HEAD`（`bf73ee1a`）导出到 `/root/lightstar-build-20261218-094750/`，`Dockerfile.deploy` + `--build-arg COMMIT=bf73ee1a` 构建；镜像 `lightstar:2.1.0-polarstar-20261218-094750`（id `8519f204ab87de30cd23e61d3b29eb2d823952466915c221ccf2c146bec9b97e`，同时打 `lightstar:2.1.0`）。force-recreate `lightstar` 与 `polarstar`。
- 验证结果：两容器 `healthy`，10010/10011 `/api/health` 返回 `2.1.0`/`bf73ee1a`，`/ui/login` 均 200；容器内 `/var/lightstar/static` 全部 353 个文件与工作区 sha256 一致；运行中客户机列表保持 `dpdk-es9.01`、`openlan-r2`、`openlan-r3`、`ovs-r12`、`tt`、`ub24.2`；核心配置未变化，`cluster probe node-250/node-254 recovered`。
- 备份与回滚：254 `/root/polarstar-deploy/20261218-094750/`（含升级前 compose/env、lightstar-conf、polarstar-conf、容器与镜像记录、`running-guests-before.txt`、`ROLLBACK.txt`）及 `/opt/lightstar/docker-compose.yml.bak-20261218-094750`；保留旧镜像 `lightstar:2.1.0-polarstar-20261218-093714`。回滚：恢复备份 compose，`docker tag lightstar:2.1.0-polarstar-20261218-093714 lightstar:2.1.0`，再 force-recreate 两容器。

### 11.127 2026-12-18 Cluster 节点列表显示 node label 并升级 254

- 提交：`f8375ff2`（`Show node labels in the cluster node list`，已推送 `origin/master`）。
- 变更：PolarStar Cluster 节点表新增 **Labels/标签** 列，按 `key=value` 多行显示 `labels`（空值显示 `—`）；同步 writer/只读 shell 的 `columnCount()` 和表头；补充浏览器测试中的节点 label mock 与显示断言。
- 验证：`LIGHTSTAR_TEST_CHROME_NO_SANDBOX=1 node tests/dashboard-polarstar.mjs` 通过（含 `Cluster nodes show their labels`）。
- 254 升级：源码从 `git archive HEAD`（`f8375ff2`）导出到 `/root/lightstar-build-20261218-095239/`，`Dockerfile.deploy` + `--build-arg COMMIT=f8375ff2` 构建；镜像 `lightstar:2.1.0-polarstar-20261218-095239`（id `5220f687a81d22e7d2f3a63aa7a75419c6444ab40348d187bea9f5b0a781aed6`，同时打 `lightstar:2.1.0`）。force-recreate `lightstar` 与 `polarstar`。
- 验证结果：两容器 `healthy`，10010/10011 `/api/health` 返回 `2.1.0`/`f8375ff2`，`/ui/login` 均 200；容器内 `/var/lightstar/static` 全部 353 个文件与工作区 sha256 一致，`cluster.js` 含 `node-labels`；运行中客户机列表保持 `dpdk-es9.01`、`openlan-r2`、`openlan-r3`、`ovs-r12`、`tt`、`ub24.2`；`cluster probe node-250/node-254 recovered`。
- 备份与回滚：254 `/root/polarstar-deploy/20261218-095239/`（含升级前 compose/env、lightstar-conf、polarstar-conf、容器与镜像记录、`running-guests-before.txt`、`ROLLBACK.txt`）及 `/opt/lightstar/docker-compose.yml.bak-20261218-095239`；保留旧镜像 `lightstar:2.1.0-polarstar-20261218-094750`。回滚：恢复备份 compose，`docker tag lightstar:2.1.0-polarstar-20261218-094750 lightstar:2.1.0`，再 force-recreate 两容器。

### 11.128 2026-12-18 Codex 认证支持按提供方下载配置包并升级 254

- 提交：`6979dc46`（`Support downloading Codex auth config bundles`，已推送 `origin/master`）。
- 变更：PolarStar **资源目录 → Codex 认证** 的每张写权限卡片新增 **下载配置** 按钮（`data-auth-download`），未配置或该提供方保存/清除/测试/默认切换进行中时禁用，只读令牌与密码 guest 不显示；点击用当前 cookie 会话直接 GET `/api/v1/catalog/auth/{codex,deepseek,codex-lb}/download`，不保存表单、不改变默认提供方。下载文件为 `lightstar-codex-auth-<provider>.zip`，根目录包含该提供方 bootstrap 会写入 `~/.codex` 的文件（Codex：`auth.json` + `config.toml`，auth.json 模式为保存的原文；DeepSeek：`config.toml` + `models.json`；codex-lb：`config.toml`），内容由新增的 `bootstrap.CodexAuthFiles` 与引导共用 `planCodexAuth` 渲染，不含 `[projects...]` 项目信任项。接口沿用写权限（节点 `secret:rw`，管理面 `catalog:rw`/`cluster:rw`/`admin`），未配置返回 404 `auth_not_configured`；响应 `Content-Type: application/zip`、`Content-Disposition: attachment; filename="lightstar-codex-auth-<provider>.zip"`、`Cache-Control: no-store`，zip 条目顺序固定（`auth.json`、`config.toml`、`models.json`）、固定 1980 时间戳、0600 权限，重复下载字节一致。同步更新中英文 i18n、README 与 CLI/Dashboard/Automation/权限文档。
- 验证：`GOCACHE=$PWD/.gocache go test -mod=vendor ./pkg/... ./cmd/... -count=1` 通过（19 包 ok，4 包无测试文件）；`LIGHTSTAR_TEST_CHROME_NO_SANDBOX=1 node tests/dashboard-polarstar.mjs` 通过，326 PASS（基线 314，新增 12 项含禁用/进行中状态、非默认提供方下载只发一次 GET 且不改表单与 hash、只读令牌与 guest 无下载入口）；`gofmt`/`node --check`/i18n JSON 校验通过。独立 verifier 用隔离配置启动真实 `polarstar`（127.0.0.1:19011）实测：匿名 401，`catalog:r`/`cluster:r` 403，`catalog:rw`/`cluster:rw`/admin 200；三个压缩包包名/权限/顺序/请求头/确定性正确，非默认提供方可下载且不改 `active` 与 store；auth.json 模式返回原文；`config.toml` 带托管标记且无 `[projects.`/`trust_level`；`/api/v1/catalog/auth` 状态无凭据明文；从 `RerunCommand` 提取的真实引导文件与下载内容一致（仅 `config.toml` 多项目信任项，auth.json 原文差末尾换行归一化）；代理/缓存/审计/调试日志未发现明文泄漏。
- 254 升级：源码从 `git archive HEAD`（`6979dc46`）导出到 `/root/lightstar-build-20261218-151614/`，`Dockerfile.deploy` + `--build-arg COMMIT=6979dc46` 构建；镜像 `lightstar:2.1.0-polarstar-20261218-151614`（id `a46ce3720dcabf8331b50ae9972f6e198a660d848de4d4cfda225711f6878e87`，同时打 `lightstar:2.1.0`）。节点 compose image 指向新 tag 后 force-recreate `lightstar` 与 `polarstar`。
- 验证结果：两容器 `healthy`，10010/10011 `/api/health` 返回 `2.1.0`/`6979dc46`，`/ui/login` 200；容器内 `/var/lightstar/static` 全部 353 个文件与工作区 sha256 一致，HTTP 提供的 `codexauthpanel.js` 含 `data-auth-download`、`catalogauthapi.js` 含 `downloadURL`、中英文 i18n 含下载标签与提示；匿名 GET 下载路由返回 401（路由已注册，完整带凭据下载由上述隔离 live server 与 API 测试覆盖，未使用或修改 254 管理员凭据）；运行中客户机保持 `dpdk-es9.01`、`openlan-r3`、`ovs-r12`、`tt`、`ub24.2`；`cluster probe node-250/node-254 recovered`；部署窗口内 `/opt/polarstar/conf/auth.json` 新增并行权限测试会话创建的临时用户 `pp-68bfc6-bob`/`pp-68bfc6-carol`（非本次改动，其他核心配置未变化）。
- 备份与回滚：254 `/root/polarstar-deploy/20261218-151614/`（含升级前 compose/env、lightstar-conf、polarstar-conf、`containers-before.txt`、`images-before.txt`、`virsh-before.txt`、`running-guests-before.txt`、`core-before.sha256`、`DEPLOY`/`IMAGE`/`OLD-IMAGE`、`ROLLBACK.txt`）及 `/opt/lightstar/docker-compose.yml.bak-20261218-151614`、`docker-compose.polarstar.yml.bak-20261218-151614`；保留旧镜像 `lightstar:2.1.0-polarstar-20261218-095239`。回滚：恢复备份 compose，`docker tag lightstar:2.1.0-polarstar-20261218-095239 lightstar:2.1.0`，再 force-recreate 两容器。

### 11.129 2026-12-18 新增 PolarStar 权限/资源 owner 测试脚本并在 250 实测

- 新增 `tests/polarstar-permission.py`（Python 3 stdlib，live E2E），按区域覆盖 manager 权限模型：`admin`（管理员会话/admin scope token、用户/token/审计、节点与代理）、`guest`（口令 guest 只读、写/管理接口/代理 403、owner/public 过滤、节点可见性与 service token 元数据）、`groups`（`owner-admin`/`env-automation`/`cluster-read`/`cluster-write` 展开、默认 scope、node-only 组/scope 422、各组接口与代理边界、catalog auth status/export/download 边界）、`owner`（部署密钥/模板/一次性客户机的 owner/public 可见性、owner 转移与自分配限制、公开只读、网络/数据存储 owner 只读检查、代理 `?name=` 检查）。脚本自建唯一前缀临时用户/token/资源并清理（`POLARSTAR_KEEP=1` 保留；`POLARSTAR_SKIP_INSTANCE=1` 跳过客户机；`POLARSTAR_STRICT=1` 把已知缺口计为失败）。`tests/README.md` 与 `tests/README.zh-CN.md` 已补充用法与覆盖说明。
- 实测（2026-12-18 23:23–23:25 +08，manager 254 `2.1.0`/`6979dc46`，目标 node-250 `0e380c2c-cookie-scope`）：`POLARSTAR_COOKIE=<admin session> POLARSTAR_NODE=node-250 python3 tests/polarstar-permission.py` → **273 项：265 PASS / 0 FAIL / 8 KNOWN-FAIL / 0 SKIP**（exit 0）；清理复核 `residual=[]`（manager 用户/admin+daniel、token/tt+cc；node-250 无 `pp-*` 资源）。
- 8 个 KNOWN-FAIL 均为前一轮已记录、尚未修复的问题：admin-owned cluster-read token 可管理 legacy `/api/user`（GET 200）并经 `/api/user/{name}/token` 签发 admin-scope token（POST 201）；guest-owned `catalog:rw` 可 export 管理面 catalog 凭据（200，结果文件不保存响应体）；隐藏节点的 service-token 元数据可被 guest 读取（200）；代理 `?name=<自己可见名>` 返回节点全量集合（secret 泄露 `daniel/go`、template 泄露 `2n/es9/u4c8g`、instance 泄露既有 admin 客户机）；非 owner 可 typed DELETE 公开客户机（200，代理路径正确 404）。
- 其余 265 项通过：admin 全权限；guest 只读与 owner/public 过滤；各权限组展开与接口/代理边界；secret/template/guest 的 owner 创建、可见性、admin 转移、owner 自分配限制、public 读写规则（public 可读、secret/template 非 owner 写 404）、owner 删除；`fresh=true` 避免共享读缓存导致写后列表偶发旧值。
- 证据与产物：`docs/report/polar-permission-suite-250-20261218-2320/`（`run.log`、`suite-results.json`、`summary.md`）；前一轮完整 live API（416 用例、410 PASS/6 FAIL/22 findings）、node 隔离与实时 UI 报告在 `docs/report/polar-permission-250-20261218-2230/`。
- 未修改产品代码；测试中未重启/改配 250/254 容器，未触碰 node-254 资源；审计历史按设计追加。

### 11.130 2026-12-19 修复 PolarStar 权限模型发现的六类问题并升级 254/250

- 提交：`78b8173f`（`Unify legacy token scopes and lock down global credentials`，已推送 `origin/master`）。
- 变更：
  1. 代理集合 GET/HEAD（即使带 `?name=`）一律 403 `forbidden` "use the filtered cluster resource endpoint"（`proxyOwnerGuard`），保留 item GET、collection POST 创建与 admin 会话；修复 `?name=` 泄露节点全量 secret/template/instance 的问题；
  2. manager 集群级 Codex/DeepSeek/codex-lb 凭据的修改/清除/默认切换/测试/导出/下载额外要求 `IsAdmin(user) && HasScope(user, admin)`（管理员会话通过；admin-owned 无 admin scope 与 guest-owned token 均 403），状态 GET 保持读 scope；UI `canWriteCodexAuth()` 改为 `isAdmin() && has("admin")`，Catalog 通过 `authWriter` 传给 CodexAuthPanel；
  3. typed 客户机 `action`/`DELETE` 区分读写：public 客户机对非 owner 只读（写返回 404 `instance_not_found`），owner/管理员可用，env 成员路径不变；
  4. `/api/v1/nodes/{node}/token` 跟随 `/nodes/{node}` 的节点可见性（隐藏 → 404 `node_not_found`）；
  5. manager `/api/user*` 对 token 身份要求 admin 角色 + `admin` scope；manager legacy 写操作要求 admin scope；token `/api/user*` 读绕过用户名读缓存；`/api/audit*` 保留管理员角色 + cluster 读例外；
  6. 新增 `pkg/http/legacy_token.go` 统一 legacy token 授权：节点 admin scope 全权、`/api/me` 任意 token、metadata 例外保留、`/api/user*`/`/api/audit*` admin-only，instance/network/bridge/datastore/iso/upload/hyper/physical/sriov/proxy-tcp 分别映射到 `instance:*`/`node:instances:*`/`node:networks:*`/`node:datastores:*`/image/template/node:datastores/`node:facts:r`；未映射路径 admin-only。manager 通用代理凭 node-service token 仍可访问映射后的 legacy instance/network/datastore/hyper/bridge，代理到节点 `/api/user*`、`/api/audit*` 时节点 403；manager 收口为 502 `node_auth`。
- 测试：新增 `pkg/http/legacy_token_test.go`、`pkg/http/api/permission_regression_test.go`、`catalog_auth_test.go` 的 `TestCatalogAuthAPIAdminOnlyCredentials`、`token_user_test.go` 的 `TestLegacyUserTokenScopeRequiresAdminScope`，并更新 `tests/dashboard-polarstar.mjs`（guest owner-admin Codex 认证只读场景）与 `tests/polarstar-permission.py`（已知缺口改为强制断言，增加 node legacy 代理检查）。`GOCACHE=/tmp/lightstar-gocache go test -mod=vendor ./pkg/... ./cmd/... -count=1` 全部通过；`LIGHTSTAR_TEST_CHROME_NO_SANDBOX=1 node tests/dashboard-polarstar.mjs` 通过。
- 254 升级：源码从 `git archive HEAD`（`78b8173f`）导出到 `/root/lightstar-build-20261218-235111/`，`Dockerfile.deploy` + `--build-arg COMMIT=78b8173f` 构建；镜像 `lightstar:2.1.0-polarstar-20261218-235111`（id `sha256:318722870ee8e510ec93b6f6191eae67955bcae888744a90a4f4db1fa628f9e`，同时打 `lightstar:2.1.0`）。force-recreate `lightstar` 与 `polarstar`。
- 250 升级：同一镜像经 254→250 `docker save | gzip` → `docker load` 传入（250 报 image id `sha256:54018343f6075f4265cf211b30ea54b38d1b46b5fda2fbb9bae34378801c45c9`），更新 `/opt/lightstar/docker-compose.autotest.yml` 后 force-recreate `lightstar`。
- 验证结果：254 两容器 `healthy`，10010/10011 `/api/health` 返回 `2.1.0`/`78b8173f`；250 `lightstar` `healthy`，`/api/health` 返回 `2.1.0`/`78b8173f`；250 运行中客户机保持 `lt-cli-env-1213132530`、`openlan-arm64-0cidljqo`、`ub01`、`ub02`。Live 权限套件 `tests/polarstar-permission.py`：**280 项 280 PASS / 0 FAIL / 0 KNOWN-FAIL / 0 SKIP**（manager 254 + node-250，`78b8173f`），清理 `residual=[]`；另在 250 现场用临时 admin-owned token 验证节点 legacy 映射：`node:facts:r` 的 `/api/instance|user|audit` 均 403、`/api/hyper` 200；`instance:r` 读 200/写 403；node-service 风格 token 可读 instance/network/datastore/hyper/bridge、user/audit 403；admin scope token 可读 user/audit（临时 token 全部吊销）。
- 备份与回滚：254 `/root/polarstar-deploy/20261218-235111/`（compose、lightstar/polarstar conf、容器/镜像/客户机快照、`ROLLBACK.txt`、`DEPLOY`）及 `/opt/lightstar/docker-compose.yml.bak-20261218-235111`，保留旧镜像 `lightstar:2.1.0-polarstar-20261218-151614`；250 `/root/lightstar-upgrade/20261218-235111/` 及 `/opt/lightstar/docker-compose.autotest.yml.bak-20261218-235111`，保留旧镜像 `lightstar:2.1.0-polarstar-20261217-152102`。回滚按各自 `ROLLBACK.txt` 恢复 compose、重新 tag 旧镜像并 force-recreate。
- 文档同步：`docs/api-permissions.md`（§0/§2.3/§3/§4/§5/§6/§10/§11/§12）、`docs/cli.md`、`docs/dashboard.md`、`docs/dashboard.zh-CN.md`、`docs/automation.md`、`tests/README.md`、`tests/README.zh-CN.md`。
- 证据：`docs/report/polar-permission-fix-250-20261218-2351/`（`summary.md`、`run.log`、`suite-results.json`）；修复前报告在 `docs/report/polar-permission-250-20261218-2230/` 与 `docs/report/polar-permission-suite-250-20261218-2320/`。
- 残留：node-250 `instances.json` 的已删临时客户机 metadata 不可见残留（当前 HEAD 的 `Node.InstanceDelete` 仍未调用 `Meta.Del`）；审计历史按设计追加。

### 11.131 2026-12-19 限制 guest-owned token 只能拥有三组管理面权限并升级 254/250

- 提交：`2c8518ae`（`Limit guest-owned tokens to allowed permission groups`，已推送 `origin/master`）。
- 策略：PolarStar 管理面 guest 所属 token 只能拥有 `cluster-read`（`cluster:r`）、`env-automation`（`catalog:r`、`env:rw`）和 `owner-admin`（`catalog:rw`、`image:rw`、`guest:rw`、`network:rw`）三组及其细粒度子集；`cluster-write`（`cluster:rw`）与 `admin` scope 只允许 admin 所属账号的 token。节点 listener 的节点侧 scope（`instance:*`、`template:*`、`secret:*`、`node:*`）不受这三组限制，但 guest token 两端都不得携带 `admin`。
- 后端：`service.ValidateTokenScopesForOwner` 按 owner 实际角色校验；`POST /api/v1/token` 与 `POST /api/user/{name}/token` 对 guest owner 的 `cluster:rw`/`admin` 返回 422 `invalid_token`（`cluster-write` 组展开后同样被拒）；`AuthenticateTokenValue`/`applySessionToken` 拒绝存量违规 guest token（Bearer/Basic 401、token 登录失败、旧会话失效）；`HasScope` 对 guest token 忽略 `admin`、拒绝 `cluster:rw` 作为纵深防御。admin-owned `cluster-write`/`admin` 保持可用。
- Dashboard：令牌创建对话框在所属账号为 guest 时隐藏并清除 **Cluster · read/write**、显示限制提示；锁定 guest 过滤或账号角色未知时按 guest fail-closed；提交前再次按 owner 过滤 scope；节点壳不变。同步更新中英文 i18n、README 与 CLI/Dashboard/Automation/权限文档及 `tests/polarstar-permission.py`（移除 guest `bob_crw`，`admin_crw` 改由 `cluster-write` 组创建，新增两个签发入口的 guest 拒绝与允许组检查）和 `tests/README*.md`。
- 测试：`GOCACHE=$PWD/.gocache go test -mod=vendor ./pkg/... ./cmd/... -count=1` 通过；`LIGHTSTAR_TEST_CHROME_NO_SANDBOX=1 node tests/dashboard-polarstar.mjs` 333 PASS、`node tests/dashboard-tasks.mjs` 207 PASS；独立 verifier 以隔离 live server 验证 guest 三组创建/使用、guest `cluster-write`/`cluster:rw`/`admin` 两入口 422 不落库、store 注入存量违规 token Bearer/Basic/token-login/会话全部拒绝、admin→guest 角色变更后原 admin/cluster-write token 失效、节点 listener guest 节点 scope 仍 201；`gofmt`/`node --check`/JSON/`py_compile`/`git diff --check` 干净。
- 254 升级：源码从 `git archive HEAD`（`2c8518ae`）导出到 `/root/lightstar-build-20261219-010700/`，`Dockerfile.deploy` + `--build-arg COMMIT=2c8518ae` 构建；镜像 `lightstar:2.1.0-polarstar-20261219-010700`（id `1ac07ad1f76a724980c97adde34164e6fb25bb778a8f160749ad53ea1663fb30`，同时打 `lightstar:2.1.0`）。备份 `/root/polarstar-deploy/20261219-010700/`（含 `tokens-before` 快照）及 compose `.bak-20261219-010700`；旧镜像 `lightstar:2.1.0-polarstar-20261218-235111` 保留。force-recreate `lightstar` 与 `polarstar`。
- 250 升级：同一镜像经 254→250 `docker save|gzip` → `docker load` 传入（250 报 image id `7dc3a42959dfbf7211cd79407518a380d88235ad67fea1ae950e95c6a5da3286`），更新 `/opt/lightstar/docker-compose.autotest.yml` 后 force-recreate `lightstar`；备份 `/root/lightstar-upgrade/20261219-010700/` 及 compose `.bak-20261219-010700`；旧镜像 `lightstar:2.1.0-polarstar-20261218-235111` 保留。
- 验证结果：254 两容器与 250 `lightstar` `healthy`；254 10010/10011 与 250 10010 `/api/health` 均返回 `2.1.0`/`2c8518ae`；两机 `/var/lightstar/static` 353 个文件与工作区 sha256 一致，HTTP 静态含 `tokenGroupsForOwner` 与 `token guest group hint`，`/ui/login` 200，未认证 `POST /api/v1/token` 401；254 运行客户机保持 `dpdk-es9.01`、`openlan-r3`、`ovs-r12`、`tt`、`ub24.2`，250 保持 `lt-cli-env-1213132530`、`openlan-arm64-0cidljqo`、`ub01`（`ub02` 部署前已关机）；`cluster probe node-250/node-254 recovered`；254 核心配置 sha256 未变、`auth.json` 语义相等（admin/daniel）。
- Live 校验：部署前审计无存量违规 guest token。部署时临时向 254 tokens.json 注入 admin 校验 token 与 guest 违规 token（`cluster:r+cluster:rw`、`admin`）并延长临时 guest 探测 token；验证后全部通过 API 吊销，tokens.json 恢复仅 `tt`/`cc`，admin 校验 token 自吊销后返回 401。结果：允许 guest 探测 token 200，注入的 guest 违规 token 401，临时 admin token `/api/me` type=admin；`POLARSTAR_AREAS=admin,guest,groups` live 套件（254 manager + node-250）**217 PASS / 0 FAIL / 0 KNOWN-FAIL / 0 SKIP**，清理 `residual=[]`。证据见 `docs/report/polar-guest-token-254-20261219-0113/`（`summary.md`、`suite-results.json`）。
- 备份与回滚：254 `/root/polarstar-deploy/20261219-010700/`（含 `ROLLBACK.txt`，回滚时同时恢复备份的 `polarstar-conf/tokens.json` 以撤销验证用临时 token）及 `/opt/lightstar/docker-compose.yml.bak-20261219-010700`、`docker-compose.polarstar.yml.bak-20261219-010700`；250 `/root/lightstar-upgrade/20261219-010700/` 及 `/opt/lightstar/docker-compose.autotest.yml.bak-20261219-010700`。

### 11.132 2026-12-19 Codex 认证按账号隔离、管理员代管并升级 254/250

- 提交：`91d6a7eb`（按账号隔离 + Dashboard 账号选择器）与 `a3466eea`（修复 manager 代理 rerun 的 fail-closed 及 owner UI/读权限/文档问题），已推送 `origin/master`；最终部署镜像 `lightstar:2.1.0-polarstar-20261219-042016`（commit `a3466eea`，image id `614d99d674818382e7f22133572b8c02117d859ccdbd7ac3cb63770dba095768`）。
- 策略：admin 与每个 guest 各自拥有 Codex/DeepSeek/codex-lb 认证，完全按账号隔离、无回退；旧全局认证加载为 admin 的记录（`catalog.json` v2 `{version,owners}`）；环境创建与 rerun 使用环境 owner 的认证，owner 未配置则不注入；guest token 有 `env:rw`（环境自动化）或 `catalog:rw`（所属资源 · 读写）即可管理自己的认证；管理员身份（管理员会话或 admin 角色 + `admin` scope）可在 Dashboard 选择所属账号或通过 `?user=<账号>` 代管任意账号；只读 token 仅能读自己的状态；密码 guest 仍被拒绝；删除账号清理其认证记录。
- 后端：`CatalogAuths` 改为 per-owner 存储，旧单账号文档 Load 为 admin，保存失败回滚内存；所有 `/api/v1/catalog/auth*` 增加 owner 解析与 scope 检查（读：`secret:r/rw`、`catalog:r/rw`、`cluster:r/rw`、`env:rw`、admin；写/清除/active/test/export/download：`secret:rw`、`catalog:rw`、`env:rw`、admin；跨账号另需管理员身份；未知账号 422 `unknown_user`）；manager 集群环境创建/代理 rerun 显式下发 owner 快照（空快照权威），owner 快照读取失败时创建/代理 rerun 失败而不回退；节点本地创建/rerun/diagnostics 使用 `environment.Owner`；`User.Delete` 调用 `DeleteOwner`。
- Dashboard：管理员显示 **Codex 认证账号** 选择器（`GET /api/user`），全部 API/下载携带 `?user=`；guest `env:rw`/`catalog:rw` token 管理自己的认证且无选择器；`cluster:r`/`catalog:r` 只读摘要；密码 guest 不显示页签；读页签 scope 与后端对齐（`image:rw` 单独不显示）；异步文件读取与清除确认增加 owner 变更保护；同步更新中英文 i18n、README、CLI/Dashboard/Automation/权限文档及 `tests/README*`。
- 测试：全量 Go 测试通过；`dashboard-polarstar.mjs` 339 PASS、`dashboard-tasks.mjs` 207 PASS；新增 per-owner 存储/迁移、API 隔离/代管、集群环境创建、代理 rerun、节点本地环境及 fail-closed 测试；独立 verifier 复核核心 PASS，并确认修复前的代理 rerun fail-open 与回滚兼容性风险（已在 `a3466eea` 修复/文档化）；live 权限套件（254 + node-250）**274 PASS / 0 FAIL / 0 KNOWN-FAIL / 0 SKIP**，`residual=[]`（两次因 VPN/请求超时/连接重置中断的重试日志保留在报告目录）；live 校验 admin 旧认证完整保留、guest 无回退、`?user=` 代管/未知账号 422、下载 zip、临时校验 admin token 吊销后 tokens 恢复 `tt`/`cc`。
- 254 升级：`/root/polarstar-deploy/20261219-042016/`（含 legacy `catalog-before.json`、v2 `catalog-after-v2.json`、tokens-before、`ROLLBACK.txt`），旧镜像 `20261219-040144` 保留；250 升级：镜像经 254→250 传入，`/root/lightstar-upgrade/20261219-042016/`（含 `ROLLBACK.txt`），旧镜像 `20261219-040144` 保留。回滚到 per-account 感知的 `20261219-040144` 可直接使用 v2；回滚到更早的 pre-per-account 二进制必须同时恢复 legacy `catalog-before.json`（否则旧版会在下次写入时覆盖按账号记录）。250 首次仅用 override compose 启动的临时错容器已立即纠正为合并 base+override 的 `lightstar` 并清理临时网络，客户机未受影响。
- 最终状态：254 `polarstar`/`lightstar` 与 250 `lightstar` 均 healthy，health 返回 `2.1.0`/`a3466eea`；254 客户机保持 `dpdk-es9.01`、`ub24.2`、`openlan-r3`、`ovs-r12`、`tt`，250 保持 `ub01`、`lt-cli-env-1213132530`、`openlan-arm64-0cidljqo`；`catalog.json` v2 仅 admin owner，admin 认证保持 active=deepseek，临时校验 token 已吊销（tokens 仅 `tt`/`cc`）；证据见 `docs/report/polar-per-account-auth-254-20261219-042016/`。

### 11.133 2026-12-19 guest 自助管理自己的 token 并升级 254/250

- 提交：`7f60b792`（guest 自助 token 功能）、`4596e07c`（修复 manager middleware 拦截 guest 密码会话 token POST/DELETE）、`c4080431`（UI 字面子集对齐、无预设禁用 Create、middleware 只放行 POST `/api/v1/token` 与 DELETE `/api/v1/token/{id}`），均已推送 `origin/master`；最终部署镜像 `lightstar:2.1.0-polarstar-20261219-053622`（commit `c4080431`，image id `885b55babcc9280e288714926e29675698f93c5cb8ee1017bc1010496dc1b1a2`）。
- 策略：PolarStar 管理面 `/api/v1/token` 允许 guest 密码会话和 guest-owned token 只管理自己账号的 token（列表/创建/吊销；`?user=`/body `user` 指向其他账号或删除其他账号 403，未知 id 404）。guest 密码会话可签发 guest 允许的三组及其子集；guest token 只能签发字面 scope 不超过自身的新 token（403 `forbidden`），`admin`/`cluster:rw` 仍 422 `invalid_token`；guest token 可吊销自己账号的 sibling token。节点 listener 与 legacy `/api/user/{name}/token*` 仍仅管理员；admin-owned 但缺 `admin` scope 的 token 仍 403；管理员会话/admin-scope token 对所有账号管理不变。
- 实现：`tokenCaller`/`validateGuestTokenSubset` + `Token.Post/List/Delete` 自助逻辑；`pkg/http/server.go` 的 `managerGuestTokenSelfService` 只对 manager 的 guest 密码会话放行 POST `/api/v1/token` 与 DELETE `/api/v1/token/{id}`（GET 仍由 clusterRead）；新增 guest 侧栏 **访问令牌** 页（`#/tokens`，`AccessTokens` + `TokensPage selfService`），无 owner 选择/过滤、仅显示当前身份可签发的预设（字面完整持有）、无预设时禁用 Create；`Permission.canManageOwnTokens/ownTokenGroups` 使用字面 scope 比较；管理员 Users 页与节点壳不变。同步更新 README、Dashboard/CLI/Automation/权限文档、`tests/README*`。
- 验证：完整 Go 测试通过（19 ok/0 FAIL）；`dashboard-polarstar.mjs` **347 PASS**、`dashboard-tasks.mjs` **207 PASS**；独立 verifier 找到并验证修复了 7f60b792 的 middleware 阻断 bug，并指出字面子集/收窄建议（c4080431 已处理）；live 权限套件最终 `c4080431` **290 PASS / 0 FAIL / 0 KNOWN-FAIL / 0 SKIP**（`residual=[]`），中间 7f60b792 为 287 PASS/2 FAIL（保留证据），4596e07c 为 290 PASS/0 FAIL；live 覆盖 guest 密码会话/guest token 自助、子集 403、admin 422、跨账号 403、admin-owned `admin_cr` 403 等。
- 254 升级：`/root/polarstar-deploy/20261219-053622/`（含清理后 `tokens-before.json`、`catalog-before.json`、`catalog-after-v2.json`、`ROLLBACK.txt`）；`docker-compose.yml.bak-20261219-053622`；250 升级：镜像经 254→250 传入，`/root/lightstar-upgrade/20261219-053622/`（含 `ROLLBACK.txt`）、`docker-compose.autotest.yml.bak-20261219-053622`。最终 `ROLLBACK.txt` 第一步按 `051809` 备份 compose 回到稳定版本 `20261219-042016`（a3466eea）；pre-per-account 回滚仍需从 `042016` 备份恢复 legacy catalog（详见 §11.131/§11.132）。
- 最终状态：254 `polarstar`/`lightstar` 与 250 `lightstar` healthy，health 返回 `2.1.0`/`c4080431`；254 客户机 `dpdk-es9.01`、`ub24.2`、`openlan-r3`、`ovs-r12`、`tt`，250 `ub01`、`lt-cli-env-1213132530`、`openlan-arm64-0cidljqo`；admin Codex 认证保持 active=deepseek 三提供方已配置；`catalog.json` v2 仅 admin owner；临时 admin 校验 token 已吊销，`tokens.json` 仅 `tt`/`cc`，250 token 仍 3 个 admin-owned；静态文件容器内 sha256 与工作区一致。证据见 `docs/report/polar-guest-tokens-254-20261219-053622/`。

### 11.134 2026-12-19 manager guest 密码会话可管理自己的 Codex 认证并升级 254/250

- 提交：`0c2ff6a8`（`Let manager guest password sessions manage their own Codex auth`），已推送 `origin/master`；最终部署镜像 `lightstar:2.1.0-polarstar-20261219-060104`（commit `0c2ff6a8`，image id `07300c79ce139120fda23cda543d5c4aa053391fb092c1befa2625e68dc2b6d0`）。
- 策略：用户选择仅 PolarStar 管理面开放——manager 的 guest 密码会话可查看/保存/清除/测试/导出/下载自己的 Codex/DeepSeek/codex-lb 认证；`?user=<其他账号>` 仍 403；节点 listener 保持 admin/secret-scope token 管理（guest 密码会话仍 403）；admin 会话/admin-scope token 代管与 guest token scope 规则不变；环境使用 owner 认证、无回退不变。
- 实现：`CatalogAuth{Manager:true}`（manager 注册）/`CatalogAuth{}`（节点 v1 注册），`requireCatalogAuthRead/Write` 允许 manager guest 密码会话，`catalogAuthOwner` 仍限制 self；`server.go` 增加 `managerGuestCatalogAuthSelfService` 仅放行 manager guest 会话的 `/api/v1/catalog/auth*`（GET 本已由 clusterRead 放行，其他写仍拒绝）；`Permission.canReadCodexAuth/canWriteCodexAuth` 在 manager 对任意密码会话开放自己的记录；节点壳不变。
- 测试：完整 Go 测试通过（新增 handler 与真实 `NewClusterServer` middleware 测试）；浏览器 `dashboard-polarstar.mjs` **349 PASS**、`dashboard-tasks.mjs` **207 PASS**；live 权限套件最终 **295 PASS / 0 FAIL / 0 KNOWN-FAIL / 0 SKIP**（`residual=[]`），覆盖 guest 密码会话自己 Codex auth 的读/写/export/download/clear、admin/carol 跨账号 403、admin 认证不变；同步更新 README/Dashboard/CLI/权限文档与 `tests/README*`。
- 254 升级：`/root/polarstar-deploy/20261219-060104/`（含清理后的 `tokens-before.json`、`catalog-before.json`、`catalog-after-v2.json`、`ROLLBACK.txt`）；250 `/root/lightstar-upgrade/20261219-060104/`（含 `ROLLBACK.txt`）；最终 `ROLLBACK.txt` 第一步回到 `20261219-042016`（a3466eea），pre-per-account 回滚仍需恢复 `042016` 备份 legacy catalog。
- 最终状态：254 `polarstar`/`lightstar` 与 250 `lightstar` healthy，health `2.1.0`/`0c2ff6a8`；254 客户机保持 `dpdk-es9.01`、`ub24.2`、`openlan-r3`、`ovs-r12`、`tt`，250 保持 `ub01`、`lt-cli-env-1213132530`、`openlan-arm64-0cidljqo`；admin Codex 认证 active=deepseek 三提供方已配置；`catalog.json` v2 仅 admin owner；临时 admin 校验 token 已吊销，`tokens.json` 仅 `tt`/`cc`；250 token 3 个 admin-owned；静态文件容器内 sha256 与工作区一致。证据见 `docs/report/polar-guest-codex-auth-254-20261219-060104/`。

### 11.135 2026-12-19 guest owner 自助（环境/目录）、节点信息、VM 操作与 Test 按钮；最终 254/250 升级

- 需求：guest 密码会话可完整管理/删除自己创建的环境与 catalog 资源；随后补充「guest 显示 VM 所有操作 action、cluster node 信息也显示（支持没有操作权限）、create env 需要 Test 按钮、codex auth 也是」。
- 最终提交：`3ab2b48f`（`Show guest VM actions, node info and Test buttons without granting permissions`），包含 `434ef3a6`（owner 自助）、`9ac9a963`（private-key 代理修复）、`38b61c72`（节点信息/测试/文档）、`3ab2b48f`（VM actions/node/Test UX）。最终镜像 `lightstar:2.1.0-polarstar-20261219-080930`（image id `31e6a60b4eb102de34ef650ec95a458c4bf002eafe02033ed3b8fad003e750b1`）。
- 环境/目录：manager guest 密码会话可创建/查看/克隆/删除自己的环境（owner 固定本人；他人 404），经节点代理创建/删除自己的模板、镜像、部署密钥，下载自己的镜像数据/公钥，对自己资源执行 catalog copy 与 owner/visibility；任务历史只读。Manager middleware 仅放行环境创建/克隆/删除、catalog copy、catalog 资源 owner PUT、catalog 节点代理路径与环境预检；handler 与节点代理按对象归属校验；节点 listener 不挂载这些 manager 路由；guest-owned token 继续按显式 scope 授权；admin 不变。
- 节点信息：guest 密码会话可读节点列表/详情/facts（admin-private 节点也显示）；节点 service-token 元数据 `/api/v1/nodes/{node}/token` 仍 404；节点写仍拒绝。VM：guest 客户机列表/详情显示全部操作按钮，无权限时禁用；自己名下客户机 console/SSH 可用；后端权限不变。create env 对管理员与 guest 密码会话保留/启用仓库 **Test access**（env:rw token 仍走 ref 输入回退，后端 preflight 接受）；只读 Codex 认证摘要显示禁用的 **Test backend**。
- 安全修复（`9ac9a963`）：通用节点代理对非管理员拒绝 `secret/{name}/private-key`（即使 owner/public secret）；catalog copy 内部直接用 service token 读取私钥，不受影响。新增 Go/live 回归。
- 测试：完整 Go **19 ok / 0 FAIL**；浏览器 **360 PASS**（`dashboard-polarstar.mjs`）、**207 PASS**（`dashboard-tasks.mjs`）；live 四区（admin,guest,groups,owner）**379 PASS / 0 FAIL / 1 SKIP**（SKIP 为 guest 节点可见时的 service-token 元数据检查），`residual=[]`。证据与中间报告说明见 `docs/report/polar-guest-owner-254-20261219-080930/`（T7/T9 报告已标注 superseded）。
- 部署/回滚：254 `/root/polarstar-deploy/20261219-080930/`、250 `/root/lightstar-upgrade/20261219-080930/`，`ROLLBACK.txt` 第一步回 `20261219-042016`（a3466eea）；最终两机镜像 `20261219-080930`；健康 `2.1.0`/`3ab2b48f`；admin Codex 认证保持 active=deepseek 三提供方；`catalog.json` v2 仅 admin；临时 admin token 已吊销，`tokens.json` 仅 `tt`/`cc`；254 运行客户机 `dpdk-es9.01 ub24.2 openlan-r3 ovs-r12 t3`（t3 在 T10 前已存在），250 `ub01 lt-cli-env-1213132530 openlan-arm64-0cidljqo`；六份改动 JS 容器内 sha256 与工作区一致。

### 11.136 2026-12-19 PolarStar 节点详情与按标签搜索（T11）

- 需求：「polar 中 node 需要可以显示 detail 信息，并且 node 可以用 label search」。
- 提交：`1de9c43b`（`Add PolarStar node details and label search`），镜像 `lightstar:2.1.0-polarstar-20261219-082355`（image id `b6508fb172f79971ae340e59cb125fc5a80c7dc485b72a0306bf0b7c637e71e4`），包含 T10 全部 guest owner 自助、private-key 修复、VM actions/node info/Test 功能。
- 变更：Cluster 页新增 `#node-filter`（按名称或标签搜索节点；匹配名称/owner/role/tenant/URL/node ID/状态/版本/架构/`key=value` 标签，空格词 AND，空态行）；节点名称可点击打开 **节点详情** 对话框（`#node-detail-modal`），写权限菜单加 **详情**；详情展示登记元数据、标签、能力列表和 facts（CPU/内存/实例分配/存储容量），不显示 service-token 元数据。guest 密码会话可打开节点详情并搜索，节点写与操作菜单仍拒绝。中英文 i18n、Dashboard 文档与浏览器测试同步。
- 验证：浏览器 `dashboard-polarstar.mjs` **363 PASS**、`dashboard-tasks.mjs` **207 PASS**；live 四区 **379 PASS / 0 FAIL / 1 SKIP**（`residual=[]`；SKIP 为 guest 可见节点时的 service-token 元数据检查）；Go 代码自 T10 未变（19 ok）。报告 `docs/report/polar-node-detail-254-20261219-082355/`。
- 部署/回滚：254/250 镜像 `20261219-082355`，两机 healthy，health `1de9c43b`；`ROLLBACK.txt` 回 T10 `20261219-080930`；最终 tokens 仅 `tt`/`cc`，catalog v2 仅 admin，临时 token 已吊销；三份改动静态文件容器内 sha256 与工作区一致。

### 11.137 2026-12-19 节点详情对齐环境详情样式（T12）

- 需求：「node detail 对齐 env detail 的 style」。
- 提交：`d4b38da5`（`Align node detail dialog with environment detail style`）+ `8a515e30`（文档）；镜像 `lightstar:2.1.0-polarstar-20261219-084130`（image id `7c7b985b8d9ddec1e4ffb3f096c05968b06d72de909dd04a12b75bae8c4c1ba7`）。
- 变更：节点详情改为环境详情同款 modal：简单标题 `Node details`、单个 `dl.row.mb-0` + `dt.col-sm-4`/`dd.col-sm-8`、状态 `st-*` 徽标、**刷新**/**关闭** 页脚；Refresh 重新读取节点 registry 与 facts 并原地刷新。字段与服务端可见性不变，service-token 元数据仍隐藏。
- 验证：浏览器 `dashboard-polarstar.mjs` **363 PASS**；live 四区 **379 PASS / 0 FAIL / 1 SKIP**（`residual=[]`）；`cluster.js` 容器内 sha256 一致；报告 `docs/report/polar-node-detail-style-254-20261219-084130/`。
- 部署/回滚：254/250 镜像 `20261219-084130`，`ROLLBACK.txt` 回 T11 `20261219-082355`；两机 healthy，health `8a515e30`；tokens 仅 `tt`/`cc`，catalog v2 仅 admin，临时 token 已吊销。

### 11.138 2026-12-19 详情 label/value 居中（node / env / catalog；T13+T14）

- 需求：先要求 label/value-only 的 details 居中，随后补充「env 和 catalog 的 details 中 label/value 也要居中显示」。
- 提交：`0a51b519`（`Center label/value-only detail dialogs`，T13 中间镜像 `20261219-085200`）+ `9bd0d8eb`（`Center env and catalog detail label/value blocks`，最终镜像 `lightstar:2.1.0-polarstar-20261219-085740`，image id `02a6f67b56659d48597650b415a21672dbd0b89c1bd5edd0a79fb9d95df68d97`）。
- 实现：`polarstar.html` 的 `.detail-kv-only` 将 label/value 定义块改为 `fit-content` 两列 grid 居中（label 右对齐、value 左对齐）；Node details 始终使用；Environment details 与 catalog 资源/任务详情中的 label/value 也使用；成员表、操作栏、任务条目列表保持全宽原样。
- 验证：浏览器 `dashboard-polarstar.mjs` **363 PASS**（computed style 校验覆盖 node/env/catalog 详情），`dashboard-tasks.mjs` 207 PASS；无 API 变更，T12 live 379 PASS / 0 FAIL / 1 SKIP 继续适用；四份静态文件容器内 sha256 与工作区一致；报告 `docs/report/polar-node-detail-style-254-20261219-085740/`。
- 部署/回滚：254/250 最终镜像 `20261219-085740`，`ROLLBACK.txt` 回 T13 `20261219-085200`（再回 T12 `084130`）；两机 healthy，health `9bd0d8eb`；tokens 保持 `tt`/`cc`。

### 11.139 2026-12-19 详情弹窗与 label/value 块固定宽度（T15）

- 需求：「catalog / env 的 detail 宽度固定下」。
- 提交：`b6db5410`（`Fix detail dialog and label/value widths`）；镜像 `lightstar:2.1.0-polarstar-20261219-090347`（image id `6eef2116c2916d9208903fa6353758335a0cb2912eb513596ce0b6bd0e1a49c2`）。
- 实现：`modal.css` 将 Node details 纳入与 catalog/environment details 相同的固定弹窗宽度 `min(800px, 94vw)`；`polarstar.html` 的 `.detail-kv-only dl.row` 从 `fit-content` 改为固定 `min(720px, 100%)` 并继续居中；成员表、操作栏、任务列表保持全宽。
- 验证：浏览器 `dashboard-polarstar.mjs` **363 PASS**；无 API 变更，T12 live 379 PASS / 0 FAIL / 1 SKIP 继续适用；`modal.css`/`polarstar.html` 容器内 sha256 一致；报告 `docs/report/polar-node-detail-width-254-20261219-090347/`。
- 部署/回滚：254/250 最终镜像 `20261219-090347`，`ROLLBACK.txt` 回 T14 `20261219-085740`；两机 healthy，health `b6db5410`；tokens 保持 `tt`/`cc`。

### 11.140 2026-12-19 Guest 操作自己名下的客户机（T16）

- 需求：「guest 不能操作 guest vm」（guest 查看自己的 t3 时除 Console/SSH 外全部禁用）。
- 提交：`b3b5b657`（`Allow guests to operate their own VMs`）；镜像 `lightstar:2.1.0-polarstar-20261219-092133`（image id `08aeb839e1690622bf0e5c3813773276bc5a571a75b6fe5d0631722f9cf11e86`）。
- 权限：manager guest 密码会话可对自己的客户机做 action（start/shutdown/reset/destroy）、delete、owner/visibility（owner 只能自己）、实例导出/诊断/日志/diff/bundle 及按 instanceUUID 校验的 bundle 读写；public 他人客户机仍只读（操作/导出/诊断 404）。guest token 仍按 scope；节点 listener 仍只读。UI 自己名下客户机按钮按状态启用，其他客户机可见但禁用。
- 验证：Go 全量 19 ok / 0 FAIL；浏览器 `dashboard-polarstar.mjs` 363 PASS；live 四区 **385 PASS / 0 FAIL / 1 SKIP**（`residual=[]`，新增 6 项 guest-owner 操作/权限/诊断），报告 `docs/report/polar-guest-vm-254-20261219-092133/`。
- 部署/回滚：254/250 镜像 `20261219-092133`，`ROLLBACK.txt` 回 T15 `20261219-090347`；临时 token 已吊销；保留既有 `k8s-env-setup` admin token。

### 11.141 2026-12-19 详情页 title 带 node 信息（T17）

- 需求：「guest vm / network / datatore 等的 node 信息在 title 中展示」。
- 提交：`e8298d63`（`Include node in detail page titles`）；最终镜像 `lightstar:2.1.0-polarstar-20261219-092829`（image id `e5c24f2f1de443725e19cc878245b2b026a5cae91dbd62cbdcc15968a6d62747`）。
- 实现：guest / network / datastore / environment 详情页浏览器标签页标题为 `<名称> · <节点> - PolarStar`；页面头部展示不变。
- 验证：浏览器 `dashboard-polarstar.mjs` 363 PASS（新增 document.title 断言），live 四区 **385 PASS / 0 FAIL / 1 SKIP**（最终镜像，`residual=[]`）；五份静态文件容器内 sha256 与工作区一致；报告 `docs/report/polar-guest-vm-254-20261219-092829/`。
- 部署/回滚：254/250 最终镜像 `20261219-092829`，`ROLLBACK.txt` 回 T16 `20261219-092133`；两机 healthy，health `e8298d63`；tokens 最终 `cc`/`tt`/既有 `k8s-env-setup`，catalog v2 仅 admin。

### 11.142 2026-12-19 左侧导航显示用户信息（T18）

- 需求：「左侧导航没有显示用户信息」。
- 提交：`e4eafd20`（`Show signed-in user in PolarStar sidebar`）；镜像 `lightstar:2.1.0-polarstar-20261219-094340`（image id `c656006fbed3beea11e32b9b2192302a8aae14c0b0d5eb0fca1c92d2038862a6`）。
- 实现：导航底部（版本/退出登录上方）新增当前登录身份块：首字母头像（admin 蓝色/guest 琥珀色）、用户名、翻译后的 Administrator/Guest 角色；完整 “Signed in as” 身份放在悬停/aria-label；折叠导航保留头像。`polarstar.js` 从 `<hyper>` 填充，服务端 username/type 作为首屏回退。
- 验证：浏览器 `dashboard-polarstar.mjs` **365 PASS**（admin/guest 身份块断言）；`polarstar.html`/`polarstar.js` 容器内 sha256 一致；无 API 变更，T17 live 385 PASS / 0 FAIL / 1 SKIP 继续适用；报告 `docs/report/polar-sidebar-user-254-20261219-094340/`。
- 部署/回滚：254/250 镜像 `20261219-094340`，`ROLLBACK.txt` 回 T17 `20261219-092829`；两机 healthy，health `e4eafd20`；tokens 保持 `cc`/`tt`/既有 `k8s-env-setup`。

### 11.143 2026-12-19 详情页 node 信息移到标题旁（T19）

- 需求：截图显示 guest 详情 node 仍单独显示在操作栏下方，「显示的位置不对」。
- 提交：`a5f28c4d`（`Move detail node info into the page title`）；镜像 `lightstar:2.1.0-polarstar-20261219-095002`（image id `513ea6870c786d9b6704b6e7217ee937b63a735824492c11fc2c3307469d5958`）。
- 实现：guest/network/datastore/environment 详情页标题行增加 `.page-head-node` 节点徽标（rack 图标 + 节点名），与标题同行；移除操作栏下方单独 `Node node-...` 行（environment facts 仍保留 Node 字段）；datastore 副标题只留类型，environment 副标题只留 owner；浏览器标签页标题继续带 `name · node`。
- 验证：浏览器 `dashboard-polarstar.mjs` **365 PASS**（徽标文本、无额外 node 行、副标题、document.title）；无 API 变更，T17 live 385 PASS / 0 FAIL / 1 SKIP 继续适用；报告 `docs/report/polar-node-title-badge-254-20261219-095002/`。
- 部署/回滚：254/250 镜像 `20261219-095002`，`ROLLBACK.txt` 回 T18 `20261219-094340`；两机 healthy，health `a5f28c4d`；tokens 保持 `cc`/`tt`/既有 `k8s-env-setup`。

### 11.144 2026-12-19 Guest 低频操作归入 More 菜单（T20）

- 需求：「polar 的 guest 的不常用的 action 需要归类放在一起，避免铺开太多」。
- 提交：`cd2aa8e5`（`Group less-frequent guest VM actions behind More`）；镜像 `lightstar:2.1.0-polarstar-20261219-100812`（image id `a2b53d49f68c14dc24460680ffcf405725016d30640b03b50d4f669f7860141f`）。
- 实现：guest 详情内联主操作保留 Power on/Shutdown/Reset/Console/SSH access；More 下拉收纳 Set owner、Export image、Diagnostics、Force off、Delete。权限/状态不变：guest 密码会话仍看到全部动作（自己按状态启用、他人禁用但可在 More 中查看），environment-only 仅在 More 显示 Force off/Delete；新增 i18n `more actions` 与下拉样式。
- 验证：提交树浏览器 `dashboard-polarstar.mjs` **366 PASS**（含 More 分组/打开/关闭与按钮计数断言）；无 API 变更，T17 live 385 PASS / 0 FAIL / 1 SKIP 继续适用；四份静态文件容器内 sha256 一致；报告 `docs/report/polar-guest-more-254-20261219-100812/`。
- 部署/回滚：254/250 镜像 `20261219-100812`，`ROLLBACK.txt` 回 T19 `20261219-095002`；两机 healthy，health `cd2aa8e5`；tokens 保持 `cc`/`tt`/既有 `k8s-env-setup`。

### 11.145 2026-12-19 环境详情显示全部成员实例并修复成员行布局（T21）

- 需求：「这两处显示修复下」（两张截图）：环境详情弹窗 Instance 只显示第一个成员，而 Members 表列出全部实例；创建环境向导 Members 行的名称输入框被压扁、下拉和删除按钮换行。
- 提交：`6c2da4e3`（`Show all environment member instances and fix member rows`）；镜像 `lightstar:2.1.0-polarstar-20261219-101240`（254 image id `sha256:648b8ed7ed37a9ad44e88d8dcae4e46cfd654ab6f53aeded8b51fa6770eecb75`，250 本地 id `40f853e48cde`），基于 T20 `cd2aa8e5`。
- 实现：`normalizeEnvironment` 增加 `instances[]`（每成员 `{member, text, href, title, log}`；节点本地环境回退到记录级实例），列表 Instance 列、详情弹窗 Instance 事实、深链详情页 Instance 指标均列出全部成员实例；弹窗事实行与详情页指标为受管成员带上与 Members 表相同的 `data-member-log` bootstrap 日志按钮，搜索也覆盖全部成员实例名/UUID。Members 行改为整行可换行 flex（名称约 196px、下拉约 122px 同排 1440px；窄屏换行不溢出），移除半宽 `input-group`。
- 验证：提交树干净浏览器 `dashboard-polarstar.mjs` **368 PASS / 0 FAIL**（新增成员实例列表/弹窗链接与日志按钮/刷新保留/成员行几何/克隆带两成员/详情页指标断言）；254/250 healthy，health 均 `2.1.0`/`6c2da4e3`；`polarstar-environments.js`、`modal.css` 在 254 两容器、250 容器与 HTTP 静态 sha256 一致；tokens/catalog/auth/environments 与备份一致，运行客户机未变化；报告 `docs/report/polar-env-instances-254-20261219-101240/`。
- 部署/回滚：254/250 镜像 `20261219-101240`（`ROLLBACK.txt` 回 T20 `20261219-100812`）；250 版经 254→250 `docker save | gzip` 传入；未注入临时 token，tokens 保持 `cc`/`tt`/既有 `k8s-env-setup`，catalog v2 仅 admin。

### 11.146 2026-12-19 PolarStar 侧栏身份块与底部布局优化（T22）

- 需求：「这个布局你优化下」+ 截图：侧栏底部加载期间为空头像圆、`admin` 下方重复原始角色 `admin`，版本与 `Log out` 各自居中换行。
- 提交：`5d39d3d1`（`Polish PolarStar sidebar identity and footer layout`）；镜像 `lightstar:2.1.0-polarstar-20261219-104216`（254 image id `sha256:941efe61fe76bdff7344b0d857767a8bf583d7d5f2b930a5cba22b3c9a99e838`，250 本地 id `sha256:6768536d1db53233932fff76510a56ea5043150ea3e4190578dfe2a107a29c17`），基于 T21 `6c2da4e3`。
- 实现：`ClusterUI.Index` 预渲染身份字段 `Initial`/`RoleLabel`/`RoleClass`，侧栏首屏即有首字母头像、Administrator/Guest 角色、主题类与 `Signed in as` 提示（脚本仍按语言覆盖）；修复 `.polarstar-side-user.is-admin/.is-guest` 头像选择器（32px + inset 描边，管理员青蓝/来宾琥珀）；身份行下方版本与 `Log out` 合并为同一行两端对齐，移除 column 居中覆盖；只读 chip、折叠态与移动端保持可用。
- 验证：浏览器 `dashboard-polarstar.mjs` **372 PASS / 0 FAIL**（新增 admin/guest 首屏身份、头像主题色、底栏同一行与顺序断言）；`go test ./pkg/http/...` 通过（增加 guest/admin 首屏身份断言）；254/250 healthy，health 均 `2.1.0`/`5d39d3d1`；`polarstar.html` 容器内 sha256 `c9385736…` 与工作区一致；tokens/catalog/environments 未变、运行客户机未变；Live 首屏 HTML 与无头 Chrome 登录态截图确认头像/角色/底栏布局；报告 `docs/report/polar-sidebar-layout-254-20261219-104216/`。
- 部署/回滚：254/250 镜像 `20261219-104216`（`ROLLBACK.txt` 回 T21 `20261219-101240`）；250 镜像经 254→250 `docker save | gzip` 传入；未注入临时 token，tokens 保持 `cc`/`tt`/既有 `k8s-env-setup`，catalog v2 仅 admin。

### 11.147 2026-12-19 环境详情去重与 overview 风格（T23+T24）

- 需求 1：「env details 中 Instance k8s-dev-master, k8s-dev-worker 显示多余的，下面已经有 members」。
  - 提交 `d1653512`（T23 镜像 `20261219-120335`）：受管环境详情的弹窗 facts 与详情页指标卡不再重复 Instance，成员链接/日志按钮只在 Members 表出现；节点本地环境保留单个 Instance 字段。
- 需求 2：「Environment details 的 label value 域使用 overview 的方式组织，现在跟下面的 members 展示，不太协调」。
  - 提交 `3445b305`（最终镜像 `lightstar:2.1.0-polarstar-20261219-120937`，image id `569d467c4a4ffcf25cd3e23e4cb3a57eda286aeb8e767d600cffc56b3b6fe98e`）：弹窗 label/value 域改为 `.res-overview > dl.res-facts > .res-fact`（label 固定宽、全宽、与 Members 表对齐）；Node/catalog details 保持居中 `detail-kv-only`。
- 验证：浏览器 `dashboard-polarstar.mjs` 375 PASS；无 API 变更，T21 Go 19 ok 与 live 387 PASS / 0 FAIL / 1 SKIP 继续适用；`polarstar-environments.js` 容器内 sha256 一致；报告 `docs/report/polar-env-detail-overview-254-20261219-120937/`。
- 部署/回滚：254/250 最终镜像 `20261219-120937`，`ROLLBACK.txt` 回 T23 `20261219-120335`（再回 T22 `115444`）；两机 healthy，health `3445b305`；tokens 保持 `cc`/`tt`。

### 11.148 2026-12-19 环境 UI/CLI 统一 member → instance（T25）

- 需求：「改成 instance，在 env 中 member 统一改成 instance」。
- 提交：`db235d71`（`Unify environment member wording as instance`）；镜像 `lightstar:2.1.0-polarstar-20261219-122654`（image id `44c06ab13d507fbc2dfe2e152e10c65c5da16788404600f6739d9576a3381032`）。
- 实现：环境向导 Instances / Add instance / Instance name / Remove instance / 提示与错误文案改为 instance；详情表格标题 Instances、首列 Name、客户机链接列保留 Instance；错误码 invalid_member、API members[]、?member= 与 --member 兼容别名保留；starctl 新增 --instance，输出表头 INSTANCE/GUEST。
- 验证：浏览器 `dashboard-polarstar.mjs` 376 PASS；Go 全量 19 ok；live T21 387 PASS / 0 FAIL / 1 SKIP 继续适用；三份静态文件 sha256 一致；报告 `docs/report/polar-env-instance-wording-254-20261219-122654/`。
- 部署/回滚：254/250 镜像 `20261219-122654`，`ROLLBACK.txt` 回 T24 `20261219-120937`；两机 healthy，health `db235d71`；tokens 保持 `cc`/`tt`。

### 11.149 2026-12-19 环境实例网络显示、环境网络增删与详情页（T26）

- 需求：成员 `networks` 在环境中显示；create/clone 时 env network 可 add/delete；env 使用 detail page。
- 提交：`42311ef8`（`Show environment networks and use the env detail page`）；镜像 `lightstar:2.1.0-polarstar-20261219-124525`（image id `98ff89959ad6e4a6de196f0fb11a059f654272d584fa6cfe834272308ebc9ca5`）。
- 实现：Instances 表新增 Networks 列；创建/克隆向导新增 Environment networks（name/prefix/MTU/可选 VNI，Add/Remove，克隆 VNI 自动）；受管环境名称链接 `#/environments/<name>` 详情页，节点本地仍用只读弹窗；克隆/删除/刷新在详情页完成。
- 验证：浏览器 `dashboard-polarstar.mjs` 377 PASS；无 API 变更，T25 Go 19 ok 与 T21 live 387 PASS / 0 FAIL / 1 SKIP 继续适用；报告 `docs/report/polar-env-networks-page-254-20261219-124525/`。
- 部署/回滚：254/250 镜像 `20261219-124525`，`ROLLBACK.txt` 回 T25 `122654`；tokens 保持 `cc`/`tt`。

### 11.150 2026-12-19 环境详情只限制最小高度（T27）

- 需求：「env details 只限制最小高度」。
- 提交：`dc444af7`（`Let environment detail page grow with content`）；最终镜像 `lightstar:2.1.0-polarstar-20261219-125846`（image id `2ca93295088b5026692350a3f610b44c4ce8125648428e4a5ae9fb380e46b38d`）。
- 实现：`#environment-detail .card-body` 设置 `max-height:none; overflow:visible`，不再被全局 340px 卡片高度裁切；只保留内容自然高度。
- 验证：浏览器 `dashboard-polarstar.mjs` 377 PASS（computed style 断言）；T25 Go 19 ok 与 T21 live 387 PASS / 0 FAIL / 1 SKIP 继续适用；`main.css` 容器内 sha256 一致；报告 `docs/report/polar-env-detail-height-254-20261219-125846/`。
- 部署/回滚：254/250 最终镜像 `20261219-125846`，`ROLLBACK.txt` 回 T26 `20261219-124525`（再回 T25 `122654`）；两机 healthy，health `dc444af7`；tokens 保持 `cc`/`tt`。

### 11.151 2026-12-19 Environment details 事实多列卡片（T28）

- 需求：「Owner / Node / Clone mode / Image / Created at / Project ... 做成 card 吧」「可以 card 多列展示」。
- 提交：`10014da0`（`Show environment facts as multi-column cards`）；镜像 `lightstar:2.1.0-polarstar-20261219-130935`（image id `0a49ca27c2ce6a38e2514cae7d384100db77390f0f06c0c4eed4277322b8d6c0`）。
- 实现：环境详情页与节点本地弹窗的 facts 改为响应式多列 `.res-fact` 卡片（3/2/1 列）；Overview 与 Project 字段都卡片化，Post-create 命令 `.res-fact-wide` 跨整行；与顶部指标卡同一视觉语言。
- 验证：浏览器 `dashboard-polarstar.mjs` 377 PASS（grid 多列/卡片背景/弹窗 grid 断言）；无 API 变更，Go 19 ok 与 live 387 PASS / 0 FAIL / 1 SKIP 继续适用；`main.css`/`polarstar-environments.js` 容器内 sha256 一致；报告 `docs/report/polar-env-fact-cards-254-20261219-130935/`。
- 部署/回滚：254/250 镜像 `20261219-130935`，`ROLLBACK.txt` 回 T27 `125846`；两机 healthy，health `10014da0`；tokens 保持 `cc`/`tt`。

### 11.152 2026-12-19 Node detail 使用 env-style 详情页（T29）

- 需求：「node detail 参考 env detail 实现」。
- 提交：`25baea4f`（`Give node details the env-style detail page`）；镜像 `lightstar:2.1.0-polarstar-20261219-132251`（image id `9eee9832640e46ec1289fa8d8819b1b673f1f40849c981e832f46f00921d4330`）。
- 实现：节点名称/详情动作链接 `#/cluster/<name>`；独立节点详情页含页头状态/刷新、4 张概览卡、多列 `.res-fact` 卡片、返回 Cluster；不再打开居中弹窗（catalog 仍保留居中弹窗）。
- 验证：浏览器 `dashboard-polarstar.mjs` 377 PASS；无 API 变更，Go 19 ok 与 live T21 387 PASS / 0 FAIL / 1 SKIP 继续适用；报告 `docs/report/polar-node-detail-page-254-20261219-132251/`。
- 部署/回滚：254/250 镜像 `20261219-132251`，`ROLLBACK.txt` 回 T28 `130935`；两机 healthy，health `25baea4f`。

### 11.153 2026-12-19 Node detail 信息分组 section（T30）

- 需求：「node detail 的信息需要 group 一下 section」。
- 提交：`7b8320b2`（`Group node detail facts into sections`）；镜像 `lightstar:2.1.0-polarstar-20261219-133035`（image id `346361644350560941def23895e5d21ed8eb039124c0d5f9354cd506ed2a11f1`）。
- 实现：Node detail facts 分 Registration / Runtime / Labels & capabilities / Storage 四节（Storage 宽卡）；新增 i18n 章节标题。
- 验证：浏览器 `dashboard-polarstar.mjs` 377 PASS；无 API 变更，Go 19 ok 与 live T21 387 PASS / 0 FAIL / 1 SKIP 继续适用；报告 `docs/report/polar-node-detail-sections-254-20261219-133035/`。
- 部署/回滚：254/250 镜像 `20261219-133035`，`ROLLBACK.txt` 回 T29 `132251`；两机 healthy，health `7b8320b2`。

### 11.154 2026-12-19 VXLAN mesh 接口 IP 与利用率两位小数（T31）

- 需求：客户机网卡行 vxlan mesh 地址未显示；「利用率精确到小数点 2 位」。
- 提交：`e036e645`（`Show env VXLAN interface IP and round node utilization`）；镜像 `lightstar:2.1.0-polarstar-20261219-134207`（image id `113d28a44eadf167185f1b92e6b66bd57e774463c3408eb96d8a6456f0c4c2f1`）。
- 实现：manager 根据 env member IP 账本补全空 `ipaddr` 的 VXLAN 接口（`vr-10001`/`networks[].Bridge()`）；覆盖实例查询 UUID/`?node=`/env token/by-name 路径。节点详情 CPU/内存利用率固定 2 位小数（`formatPercent`）。
- 验证：浏览器 `dashboard-polarstar.mjs` 377 PASS；Go 全量 19 ok（新增 VXLAN IP 补全单测）；live 直查 k8s-dev master `/api/v1/cluster/instances/{uuid}?node=node-254` 返回 `vr-10001` `ipaddr=10.77.0.2`，临时 admin token 已吊销；live T21 全量套件本次未重跑；报告 `docs/report/polar-vxlan-ip-precision-254-20261219-134207/`。
- 部署/回滚：254/250 镜像 `20261219-134207`，`ROLLBACK.txt` 回 T30 `133035`；两机 healthy，health `e036e645`；tokens `cc`/`k8s-ovn-verify`/`tt`。
