# LightStar 多节点管理 MVP（最小可用版本）

> 语言：本文档仅有简体中文版本。
> 状态：**MVP 已实现，并已部署到 100.100.5.254（2026-12-12）**。§0–§10 是最初的范围设计；实际落地范围、与设计的差异、部署与回滚见 [§11 实现与部署状态](#11-实现与部署状态2026-12-12)，超出部分回到[多节点统一管理设计](multi-node-management.md)。
> 基线：LightStar 2.0.2（`VERSION`），2026-12-12。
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
| H3 | service token 能取代共享管理员密码 | 吊销单节点 token 只断该节点；磁盘无明文密码 |

**不做**（MVP 明确排除）：统一创建与放置、跨节点任务/事件、身份断言与授权快照、drain/维护/隔离、HA/mTLS、指标与证据聚合、多租户。

## 1. 范围

| 类别 | MVP 交付 | 明确不做 |
| --- | --- | --- |
| 组件 | **PolarStar 独立进程/容器**（`cmd/polarstar`，不初始化 libvirt/存储/网络/autostart/metrics） | 多副本/HA、只读副本 |
| 节点侧 | 2 个只读联邦端点：`identity`、`facts`；service token 与最小 scope | 统一创建、放置、drain、heartbeat、注册/join |
| PolarStar 侧 | 节点注册表（增删查改）、探测与状态、聚合实例列表、集群健康 | 聚合环境/任务/事件/指标/证据、统一创建 |
| 入口 | Dashboard「集群」页（admin）；`startctl cluster node list`、`startctl cluster instances`；curl | 完整 CLI 子命令、guest 视图、跨节点写代理重构 |
| 安全 | service token + TLS 校验 + URL/环校验 + 代理超时 | 用户断言、mTLS、授权快照 |
| 兼容 | 不读取旧版远程节点配置、2.0.1 节点降级展示、节点本地 `/api/*`、`/api/v1/*` 不变 | 恢复旧跨节点代理路径 |

**访问边界**：MVP 的 `/api/v1/cluster/*` 与 `/api/v1/nodes*` **仅管理员可用**。guest 用户继续走节点本地 API 的现有语义。这样 MVP 不需要引入身份断言与授权快照（P2 再做）。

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
  "cpu":     { "sockets": 2, "cores": 32, "load1": 3.2, "utilPercent": 21.5 },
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
- **P1 剩余**：聚合更多资源（网络/存储/镜像/模板/环境）、完整 CLI 与 Dashboard、审计补 WS、能力协商扩展。
- **P2**：统一创建与放置、join/心跳、drain/维护/隔离、Ed25519 断言与授权快照、集群任务与事件。
- **P3**：PolarStar 只读副本 + 外部租约单写、`managerEpoch` fencing、mTLS/密钥轮换、滚动升级。

回滚：删除 PolarStar、保留 `nodes.json` 备份、节点侧撤销 service token，即可回到单节点独立运行；节点本地数据与 API 语义不受影响。

## 11. 实现与部署状态（2026-12-12）

> 本节记录实际落地；§0–§10 保留最初的范围设计，与实现的差异在 §11.2 说明。

### 11.1 已实现

| 层 | 实现 | 位置 |
| --- | --- | --- |
| 节点侧 | `GET /api/v1/node/{identity,facts,instances,networks,datastores,templates,images}`；`GET/POST /node/instances`、`GET /node/instances/{id}`、`POST /node/instances/{id}/action`、`DELETE /node/instances/{id}`、`GET/POST /node/networks`、`POST /node/networks/{name}/action`、`DELETE /node/networks/{name}`、`DELETE /node/datastores/{name}`、`DELETE /node/datastores/{name}/volumes/{volume}`；scope `node:identity:r`、`node:facts:r`、`node:instances:r/rw`、`node:networks:r/rw`、`node:datastores:r/rw`、`node:catalog:r`；facts 3s、实例 2s 进程内缓存 | `pkg/http/api/node.go`、`pkg/http/api/cluster_ops.go` |
| 管理面 | 节点注册/探测/健康；聚合实例、网络、数据存储、模板、镜像；guest/network 创建（模板/规格/网络参数）、电源动作与删除（按 `node` 路由到所属节点）、datastore 与卷删除（按 `node` 路由） | `pkg/http/api/cluster.go` |
| 注册表 | `nodes.json`（service token 用 AES-GCM 加密，密钥 `cluster.key` 0600）；`node-id` 稳定标识；探测态只存内存 | `pkg/service/cluster.go` |
| 探测与聚合 | 30s 探测、单节点 2s 超时、连续 3 次失败→`unreachable`、恢复→`ready`；本地节点 `localhost` 进程内聚合；`partial`/`stale`/`errors[]` 契约 | `pkg/http/api/cluster.go` |
| 入口 | 节点 Dashboard（10010）不再包含集群页；PolarStar 独立 Dashboard（10011，左侧导航 Cluster / Guests / Networks / Datastores + 品牌标识；Guests/Networks 含创建弹窗；三张列表支持行勾选与批量操作：guest 电源/强制关闭/删除、network 启停/删除、datastore 删除，datastore 详情页的卷列表也支持批量删除；危险操作先确认并按节点逐个下发）；`startctl cluster …`（指向 10011）；curl | `cmd/polarstar/main.go`、`pkg/http/cluster_server.go`、`pkg/http/static/ui/polarstar.html`、`pkg/http/static/js/polarstar.js`、`pkg/http/static/js/container/polarstar-*.js`、`pkg/http/static/images/polarstar*.svg`、`cmd/startctl/cluster.go` |
| 容器 | entrypoint 支持 `LIGHTSTAR_ROLE=polarstar`、`LIGHTSTAR_CLUSTER_LISTEN`、`LIGHTSTAR_CLUSTER_CA`、`LIGHTSTAR_CLUSTER_INSECURE`、`LIGHTSTAR_CLUSTER_PROBE`；镜像同时包含 `lightstar` 与 `polarstar` 两个二进制 | `docker/entrypoint.sh`、`docker/Dockerfile`、`cmd/polarstar` |
| 测试 | `pkg/service`、`pkg/http/api`、`cmd/startctl` 新增单元/集成测试；覆盖注册表加密、探测状态机、聚合 partial、远程转发、scope 与 action 白名单；全量通过 | 各 `*_test.go` |

### 11.2 与设计的差异（有意为之）

- **PolarStar 以独立进程/容器运行**：节点容器（`LIGHTSTAR_ROLE=node`，`LIGHTSTAR_CLUSTER_LISTEN=off`）只在 10010 提供 LightStar 节点功能；PolarStar 是独立容器（`LIGHTSTAR_ROLE=polarstar`），监听 10011，使用自己的 `/opt/polarstar/conf`（用户、Token、注册表、密钥独立；初始管理员从节点复制以保持登录一致）。节点必须先登记到 PolarStar 注册表才会被管理；`10010` 不提供 `/api/v1/nodes` 与 `/api/v1/cluster/*`，`10011` 不提供 `/api/v1/node/*`。
- **集群面仅管理员可用**：guest 维持节点本地现有语义，因此未引入身份断言与授权快照（P2）。
- **管理能力范围**：PolarStar 支持 guest/network 的创建（guest 选节点+模板+规格+启动，network 选节点+模式/网桥/地址/DHCP）与生命周期（guest 启停/重置/强制关机/删除，network 启停/删除）；datastore 支持批量删除存储池与卷（manager 按 `node` 转发到节点，节点校验 `node:datastores:rw`），其余操作只读。
- **未实现**：datastore 创建、统一放置/配额/亲和、集群任务/事件合并、drain/维护/隔离、HA、多租户、缓存 TTL 配置。

### 11.3 254 部署记录

- 主机：`100.100.5.254`（CentOS 7，LightStar 容器，host 网络）。
- 镜像：`lightstar:2.0.2-polarstar-20261212-151846`（版本 `2.0.2`，commit `591c3de6`），同一镜像包含 `lightstar`、`polarstar`、`startctl` 三个二进制；仓库 compose 使用的 `lightstar:2.0.2` 也指向该构建，旧的 `2.0.2`（commit `86b53dfe`）仍以 `lightstar:2.0.2-polarstar-20261212-142907` 保留；上一镜像 `lightstar:2.0.2-polarstar-20261212-145954`（commit `44e59189`）、`lightstar:2.0.2-polarstar-20261212-145508`（commit `f9557598`）、`lightstar:2.0.2-polarstar-20261212-144955`（commit `4d026561`）、`lightstar:2.0.2-polarstar-20261212-144519`（commit `07805475`）、`lightstar:2.0.2-polarstar-20261212-143631`（commit `dde674ae`）、`lightstar:2.0.2-polarstar-20261212-143028`（commit `06fe919f`）、`lightstar:2.0.2-polarstar-20261212-142907`（commit `86b53dfe`）、`lightstar:2.0.2-polarstar-20261212-142312`（commit `9c91a800`）、`lightstar:2.0.2-polarstar-20261212-141752`（commit `dff675ec`）、`lightstar:2.0.2-polarstar-20261212-141117`（commit `240a3a82`）、`lightstar:2.0.2-polarstar-20261212-140714`（commit `b3bfacf3`）、`lightstar:2.0.2-polarstar-20261212-140315`（commit `2144a6ac`）、`lightstar:2.0.2-polarstar-20261212-135652`（commit `0ce4ee94`）、`lightstar:2.0.2-polarstar-20261212-133523`（commit `2d254fbd`）、`lightstar:2.0.2-polarstar-20261212-130028`（commit `2a6a81fc`）与更早的 `lightstar:2.0.2-polarstar-20261212-124343`（commit `4cb6cda4`）保留用于回滚。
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
  - CLI `startctl cluster node disable|enable <name>`；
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
| N 左侧导航 | ✅ 固定左栏（PolarStar 品牌 + 4 项），内容区右移；窄屏折叠为顶部横栏 |

UI 验证（当前 PolarStar 镜像）：headless Chrome 以管理员会话访问 `https://100.100.5.254:10011/ui`：
- 左侧导航：4 项（Cluster/Guests/Networks/Datastores）；实测菜单位于 x≈10、宽≈189，内容区 x≈230；
- Cluster：PolarStar 品牌、节点表 `node-254`、实例表；
- Guests：行内 Start/Shutdown/Reset/Force off/Delete；创建弹窗包含 1 个 ready 节点、4 个模板，默认 2 vCPU / 2048 MiB；
- Networks：行内 Start/Stop/Delete；创建弹窗包含节点、模式（nat/bridge）、bridge/address/prefix/DHCP 字段；
- Datastores：只读容量/可用/使用率。

验证用的临时 guest `polarstar-test-guest`、临时网络 `polarstar-test-net` 已删除；`node-254` 保留为正式登记节点，PolarStar 注册表当前只有它。

### 11.4 接入真实节点

> 集群管理命令（`startctl cluster …`、`/api/v1/nodes`、`/api/v1/cluster/*`）只存在于 **PolarStar 10011**；节点自身的资源命令继续用 10010。

1. 节点升级到同一版本（节点侧新增身份/事实/实例/网络/数据存储/目录的联邦端点，以及创建与动作端点）。
2. 在节点上创建 service token：

   ```bash
   curl -sk -X POST https://<node>:10010/api/v1/token \
     -H "Authorization: Bearer <admin token>" -H "Content-Type: application/json" \
     -d '{"name":"cluster-svc","scopes":["node-service"],"expires":"720h"}'
   ```

   `node-service` 是权限组，服务端创建时展开为 `node:identity:r`、`node:facts:r`、
   `node:instances:r/rw`、`node:networks:r/rw`、`node:datastores:r`、`node:catalog:r`；
   也可以改用 `startctl token create cluster-svc --scope node-service --expires 720h`。

3. 在**管理面 10011** 登记（`localhost` 自动包含，不要手工注册）：

   ```bash
   startctl --url https://100.100.5.254:10011 --user admin --password '<password>' \
     cluster node add --name node-a --url https://10.0.0.11:10010 --token lst_xxx --label site=sh-a
   ```

4. 证书可信时用 `-cluster:ca <ca.pem>`；`-cluster:insecure` 只用于实验环境。
5. `startctl cluster node list` 显示 `ready` 即接入成功。同一节点即使换用不同地址（IP/DNS/端口别名）再次登记，管理面会探测其 `nodeId` 并返回 409 `node_duplicate`，临时注册会自动回滚；重复 URL 在写入注册表前即被拒绝。
6. 节点生命周期：

   ```bash
   startctl cluster node disable node-a   # 停用：跳过探测与聚合
   startctl cluster node enable node-a    # 立即探测并恢复聚合
   startctl cluster node update node-a --label site=sh-b
   startctl cluster node remove node-a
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

- 证书过期导致必须 `-cluster:insecure`（仅实验环境）；生产需更新证书或提供 CA。
- 集群面仅管理员可见；guest 无统一视图。
- datastore 支持批量删除存储池与卷、其余写操作仍只读；guest/network 创建限定在节点已有的模板/镜像与网络参数，无跨节点放置/配额。
- PolarStar 使用独立配置与用户库（首次部署从节点复制管理员以保持登录一致）；与节点是独立容器/进程。
- 无事件合并/HA；探测态只在内存，管理面重启后需一次探测恢复。
- 无 24h 长稳与 8 节点压测数据。
