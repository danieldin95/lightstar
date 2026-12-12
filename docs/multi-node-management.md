# LightStar 多节点统一管理设计（PolarStar 中心化管理面 + 单节点自治）

> 语言：本文档仅有简体中文版本。
> 状态：**设计稿，尚未实现**。本文描述目标架构、接口契约与实施阶段，不代表当前版本已交付；现状以[架构说明](architecture.md)、[产品路线图](product-roadmap.md)和代码为准。
> 基线：LightStar 2.0.1（`VERSION`），2026-12-12。
> 范围：在**单个节点保持完整自治**的前提下，设计多个 LightStar 节点的统一注册、统一视图、统一入口、统一创建与放置、跨节点任务与事件；管理面由**中心化组件 PolarStar** 承担（默认独立部署；小规模/单机验证可用 `-role=both` 同进程形态）。
> 关联：[架构说明](architecture.md) §1/§6/§8、[AI 原生测试与交付架构](ai-native-test-delivery.md)、[产品路线图](product-roadmap.md)、[容器与迁移指南](../docker/README.zh-CN.md)。

<!-- TOC -->
## 目录

- [0. 结论摘要（一页纸）](#0-结论摘要一页纸)
- [1. 现状：Zone 做到了什么，卡在哪](#1-现状zone-做到了什么卡在哪)
- [2. 目标与非目标](#2-目标与非目标)
- [3. 设计原则](#3-设计原则)
- [4. 总体架构](#4-总体架构)
- [5. 节点模型与注册表](#5-节点模型与注册表)
- [6. 统一管理面 API](#6-统一管理面-api)
- [7. 统一创建与放置](#7-统一创建与放置)
- [8. 单节点自治：承诺与验收](#8-单节点自治承诺与验收)
- [9. 身份、权限与信任](#9-身份权限与信任)
- [10. 跨节点任务与事件](#10-跨节点任务与事件)
- [11. 可观测性、审计与运维](#11-可观测性审计与运维)
- [12. 部署形态与高可用](#12-部署形态与高可用)
- [13. 分阶段实施](#13-分阶段实施)
- [14. 风险与待决策项](#14-风险与待决策项)
- [15. 附录](#15-附录)
<!-- /TOC -->

## 0. 结论摘要（一页纸）

**一句话**：节点是完整的 LightStar；**管理面是一等公民的中心化组件 PolarStar**（独立进程/容器，默认独立部署），只做「节点注册表 + 聚合读 + 路由写 + 放置决策」，不进入节点本地的数据路径。节点不依赖管理面就能完成全部本地工作，管理面故障只损失跨节点能力。

**标识约定**：`P1–P3` 指**实施阶段**；`R1–R6` 指**设计原则**（见 §3）。

**组件命名**：PolarStar（北极星）是独立的中心化组件（独立二进制/镜像/发布节奏，也可独立仓库维护）；命名取「节点以它为参照导航，但数据不经过它」之意——它是控制面的参照点，不是数据中枢。它只依赖节点公开 API，节点不感知 PolarStar 的实现。LightStar 的 `-role=both` 是同一契约的轻量内置形态，用于单机验证与 ≤10 节点场景。

核心决策：

| # | 决策 | 要点 |
| --- | --- | --- |
| D1 | 管理面 = 中心化组件 **PolarStar**，节点保持不变 | PolarStar 独立进程/容器（不需要 libvirt，默认生产形态；独立二进制/镜像/发布节奏）；LightStar 保留 `-role=both` 作为同契约的轻量内置形态，用于单机验证与 ≤10 节点。PolarStar 使用自己的配置目录；`-role=both` 时管理面状态在 `<conf>/cluster/` |
| D2 | 节点是唯一事实源 | VM/磁盘/网络/镜像/模板/环境/任务/事件/证据/审计只由节点维护；manager 持有注册表、放置账本、任务索引与事件水位，这些是派生数据或集群元数据 |
| D3 | 单写管理面 + 汇聚读，无共识、无共享库、无消息队列 | 跨节点一致性 = 短 TTL fan-out 读 + 显式 `partial`/`stale` + 幂等键 + 对账；不引入分布式事务与 Raft |
| D4 | 写只落到恰好一个节点 | 默认经 `/api/v1/nodes/{node}/proxy/...` 原样透传；只有「统一创建」是集群语义写，其本质是「选节点 + 代理」 |
| D5 | 聚合读使用独立命名空间 | 新增 `/api/v1/cluster/*`；节点本地 `/api/v1/instance` 等语义不变；`/host/{name}` 与 `/api/zone` 保留兼容别名 |
| D6 | 身份两层 | manager→node 用**每节点可吊销 service token**（替代 `zone.json` 明文管理员密码）；用户身份用 **Ed25519 短时签名断言**下传，节点**本地终审**授权（防御纵深） |
| D7 | 放置确定性可复现 | 硬约束过滤 + 整数打分 + `score → name → id` tie-break；创建前 `admission` 无副作用预检；`placements.json` 记录决策与容量预留 |
| D8 | 事件只是通知 | manager 作为每节点 SSE 订阅者，维护每节点水位与集群序号 `ce-<seq>`；不保证跨节点全序，丢失用 `stream.reset` 对账 |
| D9 | 失败不做隐式跨节点重放 | 创建开始后节点失联标记 `outcome:"unknown"`，不做跨节点回滚/重放；**admission 预检失败**（无副作用）可自动换候选（`admissionFallback` 默认 true） |
| D10 | TLS 校验是 P1 先行子项 | 现状 `InsecureSkipVerify: true`（`pkg/libstar/proxy.go:27`、`pkg/libstar/http.go:22-24`、`cmd/startctl/client.go:38`）必须改为默认校验；该修复独立于多节点功能，先于 P1 功能合入，生产禁止明文 HTTP 与代理环 |
| D11 | 明确非目标 | 跨节点热迁移、分布式存储、统一 libvirt 资源池、自研共识/多主、跨节点网络互联、用 K8s 替代管理面 |
| D12 | 只做增量兼容 | 新端点、新字段；不删除既有路径；节点按**能力**而非版本号降级，滚动升级期间 N/N+1 共存 |

三个阶段：

| 阶段 | 主题 | 交付关键 | 回滚点 |
| --- | --- | --- | --- |
| **P1** | 统一只读 + 去密码 | PolarStar 可独立运行；节点注册表、事实接口、聚合读（partial）、service token；TLS 校验为先行子项；集群健康页 | 保留 `zone.json` 密码直到 P1 退出：切回 `zone` 模式；删除 `nodes.json`；吊销 token |
| **P2** | 生命周期 + 身份委托 + 统一创建 | join/心跳/drain/维护、签名断言 off→warn→enforce、授权快照与本地终审、统一创建 + 放置、集群任务/事件 | 断言切回 `warn/off`；关闭注册；回退手工登记 |
| **P3** | 韧性与规模化 | PolarStar 只读副本 + 外部租约单写、`managerEpoch` fencing、备份恢复演练、滚动升级编排、mTLS/密钥轮换 | 关闭副本与租约，退回单 PolarStar |

## 1. 现状：Zone 做到了什么，卡在哪

### 1.1 现有能力（已实现）

| 能力 | 实现 | 边界 |
| --- | --- | --- |
| 远程节点登记 | `zone.json`：`url/username/password`；`localhost` 内置不可改删 | 只有语法校验，不验证连通性、版本、权限（`pkg/service/zone.go:18,188-211`） |
| 节点切换 | `?node=<name>` + `/host/{name}/api/...` 反向代理；`startctl --host` 同一机制 | 单节点切换，非多节点同屏（`pkg/http/static/js/api/api.js:29-36`、`cmd/startctl/client.go:94-97`） |
| 代理执行 | `/host/{name}/api/*` 与 `/host/{name}/ext/` 整包转发 | 仅 GET/POST/PUT/DELETE；WebSocket 不支持升级（`pkg/http/host.go:27-33`） |
| 远端身份 | 用 zone 凭据做 HTTP Basic 代远端管理员执行 | 远端无法区分最终用户（`pkg/libstar/proxy.go:86-88`） |
| guest 远程面 | 被分配实例的读 + 6 个电源动作与标题修改 + VNC；响应按路径过滤 | `/host` 下 `/api/v1/*` 对 guest 一律 403（`pkg/http/server.go:290-292`、`pkg/service/permis.go:69-88`） |
| 审计 | 入口 `history` 有 `node` 列；控制台单独审计 | 远端记为 zone 账号，无关联 ID；`WsTcp/WsProxy` 无审计（`pkg/http/ext.go:185-310`） |

唯一接近「聚合」的实现是 `/api/proxy/tcp` 的目标列表（`pkg/http/api/proxy.go:80-128`，且远端隧道不可用）和管理员实例分配选择器（`pkg/http/static/js/widget/user/instanceassign.js:63-102`）；它们都不构成统一视图。

### 1.2 六个结构性限制（设计必须正面解决）

1. **资源没有节点维度**：`schema.Instance` 无 node 字段，所有 handler 签名不带 node；`host/uuid` 只是授权字符串的约定（`pkg/service/user.go:334-346`）。
2. **远端没有用户上下文**：代理恒以远端管理员身份执行，权限只能由入口侧「放行清单 + 归属检查 + 响应过滤」三处拼出；三者必须同步修改，且过滤按 HTTP 路径枚举（`pkg/http/host.go:80-111`）。
3. **没有注册、心跳、版本与能力协商**：节点不可达是黑盒；升级、扩缩容、故障编排无从下手。
4. **没有跨节点数据面聚合**：任务、事件、指标、镜像/模板/环境/证据包都是进程内存或本地 JSON（`pkg/task`、`pkg/event`、`pkg/metrics`、`pkg/service`），仅靠 `/host` 轮询会 N 倍放大远端负载且无一致性。
5. **WebSocket 与数据面是 manager 直连**：控制台直接 `net.Dial(node.Hostname:port)`，WebSSH 直接拨 guest IP；依赖 manager 到每个节点 guest 网络可达，且 `/host` 无法承载升级/双工。
6. **凭据与传输安全不达标**：`zone.json` 明文保存远端管理员密码（0600 只是本机权限）、允许 `http://`、默认跳过 TLS 校验、代理无超时/熔断、节点 URL 可自指形成代理环。

### 1.3 为什么不能继续在 `/host` 上做加法

- **授权正确性**：每新增一个资源类型或路径，都要同时改策略白名单、归属守卫、响应过滤器；漏一处即越权或误拒（现状 usage 接口被 `instanceID` 误判 403 就是例子）。
- **表达力**：`/host` 是一对一转发，无法表达「一次查询多个节点」「跨节点按 UUID 定位」「按节点聚合统计」。
- **可运维性**：没有节点身份、健康、能力，无法做注册、排空、升级与故障降级。

结论：Zone 保留为**兼容路径与迁移回滚点**，多节点管理建立新的控制面与信任模型。

### 1.4 必须保留的兼容面

`/host/{name}/api/...`、`/host/{name}/ext/...`、`/api/zone` 的请求/响应形状，`startctl --host` 语义，Dashboard 的 `node=` 选择器，以及节点本地全部 `/api/*` 与 `/api/v1/*`。这些在 P1/P2/P3 均不删除，只新增别名或标记 `Deprecated`。

## 2. 目标与非目标

### 2.1 目标

| # | 目标 | 可验收结果 |
| --- | --- | --- |
| G1 | **统一入口** | 一个 Dashboard/API 地址同时服务 N 个节点；token、用户、审计一致 |
| G2 | **统一视图** | 实例/网络/存储/镜像/模板/环境/任务/事件/健康可跨节点列出，每项带 `node`，不可达节点显式 `partial` |
| G3 | **统一创建与放置** | 一条 API 在满足约束的节点上创建实例/环境，返回放置决策与集群任务 |
| G4 | **统一运维** | 节点登记/注册、健康、排空、维护、升级窗口、摘除、凭据轮换可编排 |
| G5 | **安全身份** | manager→node 使用每节点可吊销、最小权限的 service token；用户身份可归因、可传播到节点审计 |
| G6 | **自治不退化** | manager 全挂时，节点本地 UI/API/CLI/VM/任务/事件/portmap/证据全部正常 |

### 2.2 非目标（明确不做）

- 跨节点热迁移、跨节点内存/磁盘迁移、跨节点统一卷（分布式存储）。
- 把多节点合并成一个 libvirt 资源池；manager 不直接连接任何节点的 libvirt。
- 自研 Raft/Paxos、manager 多主、跨节点分布式事务、共享数据库/消息队列。
- 用 K8s/KubeVirt 替代 LightStar 管理面；跨节点二层/三层网络互联。
- 跨节点全局最优调度（放置是「满足约束的确定性选择」，不是全局优化器）。
- 多租户隔离与配额：本设计只在节点模型预留 `tenant` 标签（展示/放置过滤，不构成鉴权边界），与产品路线图 Phase 2 的多租户/配额/LDAP/OIDC 不是同一交付。

## 3. 设计原则

| 原则 | 含义 | 如何强制 |
| --- | --- | --- |
| **R1 节点是唯一事实源** | 资源状态只由节点写入；manager 不复制权威数据 | manager 无 libvirt/存储访问；架构评审拒绝任何 manager 写节点状态文件的路径 |
| **R2 管理面可选** | 节点不需要管理面即可启动、登录、管理 VM | 节点不反向依赖管理面（P1 阶段纯拉取探测，P2 阶段心跳为尽力而为）；`-role=node` 时不加载 cluster 配置 |
| **R3 单写 + 幂等 + 对账** | 集群元数据单写者；写操作带幂等键；状态以节点为准定期对账 | 无共识协议；manager 重启后对 `ct-` 任务与放置账本向节点对账 |
| **R4 显式降级** | 不完整结果必须标记 `partial`/`stale`，绝不伪装成完整 | 聚合响应携带每节点错误与新鲜度；文档与 SDK 固定该契约 |
| **R5 授权下沉** | 节点对实例归属与危险操作做终审；manager 只做粗准入 | 断言只声明 actor 与动作级别；节点按本地元数据/授权快照判定 |
| **R6 增量兼容** | 只加不改；按能力降级；N/N+1 节点共存 | `/host` 与 `/api/zone` 别名；能力存在性判定而非版本号比较 |

## 4. 总体架构

### 4.1 角色与职责

| 角色 | 职责 | 明确不负责 |
| --- | --- | --- |
| **node（节点）** | 本地 libvirt/存储/网络/镜像/模板/环境/任务/事件/证据/审计；本地用户与破窗管理；节点事实采集；本地授权终审 | 不感知其他节点；不依赖 manager 运行 |
| **manager（管理面）** | 由中心化组件 **PolarStar** 承担（默认独立部署）；LightStar 的 `-role=both` 是可选的轻量内置形态。职责：节点注册表与状态机；聚合读与缓存；路由写与身份断言；统一创建与放置；集群任务/事件索引；集群审计 | 不直接操作 libvirt；不读写节点数据文件；不缓存资源权威副本 |
| **client** | Dashboard、`startctl`、Python SDK、AI Agent/CI | — |

### 4.2 逻辑架构

[![LightStar 多节点统一管理架构](images/multi-node-architecture.svg)](images/multi-node-architecture.svg)

**图 1：多节点统一管理架构。** 调用方经 PolarStar 访问集群，PolarStar 只做注册、聚合、路由与放置；每个节点保留本地入口，是所有资源事实的来源。图中实线为路由写，虚线为聚合读与事件订阅，点线为控制面调用。

### 4.3 三条数据路径

| 路径 | 方向 | 机制 | 一致性 |
| --- | --- | --- | --- |
| **路由写** | client → manager → 单个 node | 认证 + 粗准入 + 签名断言 + 原样透传；幂等键由节点去重 | 单节点强一致（节点本地） |
| **聚合读** | manager → 多个 node | 进程内/HTTP fan-out，每节点独立超时，短 TTL 缓存，`partial`/`stale` 显式 | 最终一致；允许缺节点 |
| **后台采集** | manager ↔ node | P1：manager 主动 probe（pull）。P2：节点可选心跳（push，尽力而为）；manager 每节点一条 SSE 订阅 | 派生数据，可重建 |

要点：

- manager 与节点之间的所有调用都走**节点公开 API**，与人类管理员使用同一契约；不存在「manager 专用后门」，因此节点侧审计天然覆盖 manager 的每次动作。
- 同一进程内（co-located）时，manager 对本节点的调用走**进程内调用**，响应标注 `transport:"local"`，不经 HTTP 回环。
- manager 不进入数据面：实例 CRUD、控制台、WebSSH、证据采集的字节流不经过 manager 内存（控制台/SSH 的跨节点代理是显式例外，见 §6.4、§11.4）。

### 4.4 部署形态

| 形态 | 组成 | 适用 | 说明 |
| --- | --- | --- | --- |
| **A 同进程（co-located）** | 某节点以 `-role=both` 兼任管理面 | 仅单机开发/验证、≤10 节点 | 本地服务与管理面同进程；管理面故障会中断该节点自身服务，**不作为生产默认** |
| **B PolarStar 独立部署（默认）** | 独立进程/容器 **PolarStar**，独立二进制/镜像、独立发布，不启用 libvirt、存储与网络子系统 | 生产默认 | 节点完全不受管理面存亡影响；PolarStar 可快速重建/滚动升级/独立替换 |
| **C PolarStar 与专用管理主机合并** | PolarStar 与一台仅管理、不承载客户的 LightStar 主机同机部署 | 预算有限、想复用现有安装 | 等价 B；仍单点，需注意资源隔离 |

`-role` 默认为 `node`，行为与 2.0.1 完全一致；生产由 PolarStar 提供管理面，LightStar 内置的 `-role=manager|both` 仅保留为同契约的轻量形态。**配置目录规则**：PolarStar 使用自己的 `-conf`（默认 `/etc/polarstar`，注册表等在其 `cluster/` 子目录）；形态 A 同进程时管理面状态在 `<conf>/cluster/`，与节点文件（`auth.json`、`instances.json`）不重名。任何**多进程**部署都禁止共享同一 `<conf>` 并发写（延续 `docs/architecture.md:428-430` 的约束）。

### 4.5 为什么中心化组件不破坏节点自治

PolarStar 是中心化的，但它被刻意排除在数据面之外，所以节点自治不依赖它的可用性：

1. **事实不在 PolarStar**：VM、磁盘、网络、任务、事件、证据仍由节点持有；PolarStar 崩溃不改变任何节点资源状态。
2. **本地入口不经过 PolarStar**：节点的 Dashboard/API/CLI 直连本地进程，节点可以脱管独立运行（A1/A2）。
3. **管理面访问可撤销**：节点给 PolarStar 的是可吊销、最小 scope 的 service token，而不是管理员密码；断网或吊销 token 即切断管理面（A4）。
4. **PolarStar 可重建**：注册表、放置账本、事件水位都是可备份或可重建的集群元数据/派生数据；节点不因 PolarStar 丢失而失联（A7）。
5. **收敛的只是集群级写**：注册、授权、放置是低频、KB 级的单写操作，适合集中；节点本地的高频写仍在本地完成。这也是单 PolarStar 在数十节点规模足够的原因（§12）。

结论：**集中管理面，分散数据面**——中心化组件与节点自治并不矛盾。

## 5. 节点模型与注册表

### 5.1 Node 资源

注册表只保存可写配置与最近一次探测结果；派生字段（`hostname/schema/port`）不落盘。

```jsonc
// GET /api/v1/nodes/node-a（manager）
{
  "name": "node-a",                       // 主键、不可变；沿用 zone 名正则
  "id": "nid-4c1f9a",                     // 节点自报稳定身份，用于发现重装/冒名；首次探测回填
  "url": "https://10.0.0.11:10010",
  "role": "node",                         // node | manager | both（与 -role 同词表）
  "legacy": false,                        // 2.0.1 老节点兼容属性（不是 status.state）
  "tenant": "team-ai",                    // 标签/展示/放置过滤，不是鉴权边界
  "labels": { "zone": "sh-a", "gpu": "false", "nested": "true" },
  "capacity":  { "cpu": 32, "memMiB": 131072, "diskGiB": 2000 },  // 申报容量，advisory
  "reserved":  { "cpu": 2, "memMiB": 4096 },                       // 系统保留，放置时扣减
  "auth": {                                // 不再保存用户名/密码
    "type": "service_token",               // service_token | legacy_basic（迁移期）
    "tokenId": "tok-8f2c",
    "secret": "***",                       // 只写不回显
    "scopes": ["node:facts:r", "node:proxy:r", "node:instances:rw", "node:events:r"]
  },
  "status": {
    "state": "ready",                      // pending|joining|ready|degraded|unreachable|draining|maintenance|quarantined|removed
    "maintenance": false,
    "drain": false,
    "lastSeenAt": "2026-12-12T13:40:02+08:00",
    "consecutiveFailures": 0,
    "message": ""
  },
  "version": { "version": "2.1.0", "commit": "abc123", "apiVersion": "1" },
  "capabilities": ["identity", "facts", "admission", "events.sse", "events.resume",
                   "diagnostics", "logs", "bundle", "idempotency", "batch", "grants"],
  "createdAt": "2026-12-12T13:39:50+08:00",
  "updatedAt": "2026-12-12T13:40:02+08:00"
}
```

- `name` 不可变；`id` 只用于检测重装/冒名（重装后变化 → `identityChanged:true`，需管理员确认）。
- `auth.secret` 与现有 `secrets.json` 同级保护：0600 + manager 本地密钥加密；列表/详情永不回显，写操作只进不出。
- `status/version/capabilities` 是探测结果，不落盘；列表接口只返回最近一次探测值，保证响应时间与节点数无关。

### 5.2 能力协商

manager 每次探测读取节点 `GET /api/v1/node/identity` 的 `capabilities[]`，按**能力存在性**降级，不比较版本号：

| 缺失能力 | 降级行为 |
| --- | --- |
| `facts` | 该节点不进放置候选；聚合读回退为节点本地列表 + TTL；`/nodes/{node}/facts` 返回 `503 capability_missing` |
| `admission` | 该节点 `placementEligible:false`，只参与读与透传写 |
| `events.sse` | 不订阅该节点事件；集群事件 `metadata.partial:true` |
| `grants` | 该节点保持 P1 的「manager 粗过滤」模式，不启用本地终审 |
| `identity` | 节点 `legacy:true`（2.0.1），只能以 `legacy_basic` 凭据代理，不参与注册表高级功能 |

### 5.3 节点状态机

状态转移由「状态表 + 显式动作」定义，不画路径图，避免图与表漂移；任何状态都可由 admin 二次确认后进入 `quarantined` 或 `removed(force)`。

| 状态 | 含义 | 参与放置 | 聚合读 |
| --- | --- | --- | --- |
| `pending` / `joining` | 已登记/已注册，等待身份与首心跳校验 | 否 | 不参与 |
| `ready` | 探测新鲜，可承载资源 | 是 | 正常 |
| `degraded` | 探测过期但在宽限期 | 默认否（可配置） | `stale` + 最后成功时间 |
| `unreachable` | 连续探测失败 | 否 | `partial` + 错误；**不自动摘除** |
| `draining` | 停止新放置，既有资源继续 | 否 | 正常 |
| `maintenance` | drain + 禁止写（除生命周期） | 否 | `stale` |
| `quarantined` | 安全隔离：断开代理/放置，保留数据取证 | 否 | `partial` + `untrusted:true` |
| `removed` | 已摘除；节点身份与 `nodeJoinEpoch` 作废 | 否 | 不参与 |

> `legacy:true` 是**兼容属性而非状态**：2.0.1 节点只能以 `legacy_basic` 凭据代理、不参与注册表高级功能；其 `status.state` 仍取 `ready/degraded/unreachable` 之一。

**不变式**：状态只由管理面写；重复请求必须幂等（返回同一 generation）；`unreachable` 绝不触发自动删除或自动重建；`maintenance` 下仅允许生命周期写（probe/drain/undrain/remove/rotate），资源写一律以明确错误拒绝。

### 5.4 持久化与迁移

管理面（PolarStar）状态目录：独立部署默认 `/etc/polarstar/cluster/`，形态 A 为 `<conf>/cluster/`。

| 文件 | 内容 | 可重建 |
| --- | --- | --- |
| `nodes.json` | 注册表：配置、标签、状态、版本、能力，service token 加密封装 | 否（需备份） |
| `placements.json` | 放置账本与容量预留（TTL） | 是（按节点事实对账） |
| `tasks.json` | 集群任务 `ct-` | 是（向节点对账） |
| `events.json` | 每节点事件水位 | 是（重新订阅，丢失时 `stream.reset`） |
| `assertion.key` / `assertion.pub` | Ed25519 断言密钥对（仅管理面持私钥） | 否（轮换需双 key 过渡） |
| `join-tokens.json` | 一次性 join token（仅存哈希 + TTL） | 是（重新签发） |

节点侧新增状态（均位于节点 `<conf>`，随节点备份）：

| 文件 | 内容 | 权限/加密 | 可重建 | 损坏处置 |
| --- | --- | --- | --- | --- |
| `node-id` | 节点稳定身份 | 0600 | 删除/重装后视为新节点 | 重新注册（`nodeJoinEpoch` 递增） |
| `tokens.json`（既有） | 节点 service token（哈希） | 0600 | 由管理面重新轮换 | 轮换并更新注册表 |
| `grants.json` | 管理面签名的授权快照（版本单调） | 0600 | 从管理面重新拉取 | 回退本地 `auth.json:Instances` 并告警 |
| `manager-epoch.json` | 已见最大 `managerEpoch`（fencing） | 0600 | **否**（回退破坏 fencing） | 本地 `allow-epoch-reset` + 强审计 |

- **`zone.json` 一次性迁移**：启动时若 `nodes.json` 不存在而 `zone.json` 存在，逐条转换为 `legacy_basic` 节点并原子写入。`/api/zone` 保留为兼容别名（GET 返回 `[]schema.Host` 数组，password 恒空、guest 用户名清空；写操作转发注册表，响应头 `X-LightStar-Deprecated`）。
- **密码保留窗口**：P1 迁移只新增 service token，**不删除** `zone.json` 中的 password；确认 `nodes` 模式稳定运行满一个发布窗口后再单独清理（回滚见 §9.8）。

## 6. 统一管理面 API

### 6.1 命名空间

| 命名空间 | 侧 | 语义 | 与现状关系 |
| --- | --- | --- | --- |
| `/api/v1/node/*` | 节点 | 节点自我描述与联邦面：`identity`、`facts`、`admission`、`heartbeat`、`register`、`grants` | 新增 |
| `/api/v1/nodes/*` | manager | 节点注册表 CRUD、状态动作、facts、透传代理 | 新增；`/api/zone` 为兼容别名 |
| `/api/v1/cluster/*` | manager | 聚合读、统一创建、集群任务/事件/健康/审计、join token | 新增；不改节点本地端点 |
| `/host/{name}/...` | manager | 旧代理路径 | **保留**，内部转发到 `/api/v1/nodes/{name}/proxy/...` |
| `/api/*`、`/api/v1/*`（其余） | 节点 | 节点本地资源语义，路径与行为不变 | 不变 |

### 6.2 节点事实

节点自己采集事实（manager 只搬运并加探测元数据），避免两套口径：

```jsonc
// 节点侧 GET /api/v1/node/facts?include=catalog,secrets,network
// manager 侧 GET /api/v1/nodes/node-a/facts 在节点响应上增加 fetchedAt/ageMs/transport
{
  "node": "node-a",
  "schema": "lightstar.node-facts/1",
  "collectedAt": "2026-12-12T13:40:01+08:00",
  "fetchedAt": "2026-12-12T13:40:01.180+08:00",
  "ageMs": 180,
  "transport": "http",                     // http | local
  "version": { "version": "2.1.0", "commit": "abc123", "apiVersion": "1" },
  "capabilities": ["identity", "facts", "admission", "events.sse"],
  "cpu":     { "model": "Xeon 6338", "sockets": 2, "cores": 32, "threads": 64,
               "load1": 3.2, "load5": 2.8, "utilPercent": 21.5 },
  "memory":  { "totalMiB": 131072, "freeMiB": 96200, "availableMiB": 101400, "usedPercent": 22.7 },
  "storage": [ { "name": "datastore@01", "path": "/lightstar/datastore/01",
                 "totalGiB": 2000, "freeGiB": 812, "poolState": "running" } ],
  "network": { "nics": [ { "name": "eth0", "speedMbps": 10000, "rxBps": 1200000, "txBps": 810000 } ],
               "bridges": [ { "name": "virbr0", "type": "nat", "active": 3 } ] },
  "instances": { "total": 12, "running": 9, "shutoff": 2, "other": 1,
                 "allocCpu": 24, "allocMemMiB": 49152 },
  "status":  { "state": "ready", "maintenance": false, "drain": false },
  "labels":  { "zone": "sh-a" },
  "catalog": { "images": ["ubuntu-24.04.qcow2"], "templates": ["ubuntu-24.04"] }, // 仅 include=catalog
  "secrets": ["deploy-key-ai"]                                                    // 仅名字
}
```

- 查询参数：`include=`（`catalog,secrets,network`，默认不含大块）、`fresh=true` 绕过缓存、`timeoutMs`。
- 新鲜度：facts TTL 10s、catalog 30s；响应始终带 `collectedAt/fetchedAt/ageMs`，AI 消费者据此判断 stale。
- `GET /api/v1/nodes` **不逐节点探测**，只返回注册表快照；需要实时数据用 `POST /nodes/{node}/probe` 或 facts。

### 6.3 聚合读契约

所有 `/api/v1/cluster/*` 列表返回同一封装（节点本地端点保持原样）：

```jsonc
// GET /api/v1/cluster/instances?nodes=node-a,node-b&label=...&limit=50&timeoutMs=1500
{
  "items": [
    { "node": "node-a", "uuid": "5f0c3e2a-...", "name": "env-1", "state": "running",
      "maxCpu": 4, "maxMem": 8388608, "owner": "alice",
      "labels": { "lightstar.io/environment": "env-1" } },
    { "node": "node-b", "uuid": "8a7b1d44-...", "name": "env-9", "state": "shutoff",
      "maxCpu": 2, "maxMem": 4194304, "owner": "bob", "labels": {} }
  ],
  "metadata": {
    "total": 2, "size": 2, "offset": 0,
    "partial": true,                        // 有节点失败/超时/能力缺失
    "stale": true,                          // 至少一个应答节点用了超龄缓存
    "generatedAt": "2026-12-12T13:40:03+08:00",
    "cache": "mixed",                       // hit | miss | mixed
    "staleNodes": ["node-a"],               // 数据来自超龄缓存但仍在期限内
    "nodes": [
      { "node": "node-a", "result": "ok",          "latencyMs": 12,   "items": 1,
        "cached": true, "stale": true, "capturedAt": "2026-12-12T13:40:01+08:00",
        "lastSuccessAt": "2026-12-12T13:40:01+08:00" },
      { "node": "node-b", "result": "timeout",     "latencyMs": 1502, "items": 0,
        "error": "node_timeout", "lastSuccessAt": "2026-12-12T13:39:40+08:00" },
      { "node": "node-c", "result": "unreachable", "latencyMs": 0,    "items": 0,
        "error": "node_unavailable", "lastSuccessAt": "" }
    ]
  },
  "errors": [
    { "node": "node-b", "code": "node_timeout",    "message": "deadline exceeded after 1500ms", "retryable": true },
    { "node": "node-c", "code": "node_unavailable", "message": "connect: connection refused",    "retryable": true }
  ]
}
```

契约规则：

1. **每项带 `node`**：由 manager 的包装类型注入（`struct{ Node string; ... }`），不改节点本地 schema。
2. **参数**：`nodes`（逗号分隔或重复）、`label`、`state`、`tenant`、`limit`（默认 100/上限 1000）、`offset`、`sort`（`node|name|createdAt|-createdAt`，默认 `node,name`）、`timeoutMs`（单节点 deadline，默认 2000/上限 10000）、`partial`（默认 true）、`fresh`。
3. **排序**：先按节点名字节序，再按资源名/创建时间，保证同输入同输出。
4. **分页**：`total` 只统计「已应答节点」；跨节点 offset 在资源增删下不稳定，文档明确「穷举导出按节点逐个翻页」，不伪装全局快照。
5. **缓存与新鲜度**：实例/网络/数据存储 2s，镜像/模板/环境 5s，tasks/events 不缓存；响应 `Cache-Control: no-store`（按用户过滤，禁止中间层缓存）；缓存项带 `generatedAt`，超龄只标记 `stale` 并在 `metadata.staleNodes[]` 列出，不阻塞。每个节点条目带 `capturedAt`（数据采集时刻）与 `lastSuccessAt`（最近一次成功探测），供调用方判断数据年龄。
6. **鉴权**：管理面在转发时携带用户断言头，节点按本地 ACL 过滤后返回；`legacy:true` 节点沿用现 `pkg/http/host.go` 的过滤逻辑。权限源在节点。
7. **超时与并发**：单节点独立超时；全局 fan-out 并发 ≤16（读）/≤8（写），每节点读 8/写 2；超时节点 >20% 时缩短 deadline 并返回 partial。
8. **单资源定位**：`GET /cluster/instances/{uuid}` 以 UUID 跨节点解析，重复 UUID 返回 `409 ambiguous_uuid`；按名称必须带 `?node=`，缺失返回 `409 ambiguous_name`（名称是节点作用域）。
9. **降级开关**：`partial=false` 时任一节点失败直接返回 `503 nodes_unavailable`，不返回部分 `items`；默认 `partial=true`。每节点 `result` 取 `ok|timeout|unreachable|error|capability_missing|skipped`，`errors[]` 是 `nodes[].error` 的展开，二者必须一致。

### 6.4 可聚合 / 不可聚合

| 资源 | 聚合 | 说明 |
| --- | --- | --- |
| 实例、网络、数据存储、镜像、模板、环境 | ✅ `cluster/*` | 无状态元数据读，TTL 可接受 |
| 任务、证据包 manifest | ✅ `cluster/tasks`、`cluster/bundles` | 任务索引/摘要；bundle 内容与 task 详情走节点代理；审计汇总见 P3（`cluster/audit`） |
| 宿主指标历史 | ⚠️ `cluster/metrics` 按节点独立序列 | 时钟偏差下不做跨节点对齐、不合并曲线 |
| 实例 facts（status/diagnostics/logs/diff） | ❌ 单实例代理 | UUID 可跨节点定位，但事实必须来自所属节点 |
| portmap 端口映射 | ❌ | 映射在节点进程内存，ID 节点本地，重启失效 |
| WebSSH / 控制台 / WebSocket | ❌（需显式中继） | 有状态长连接；P1 保持 manager 直连节点，P3 可选节点侧中继 |
| 客户机 usage 历史（1h 内存） | ❌ | 只允许最新值进入 facts |
| 用户/Token/会话/Secret | ❌ | 节点本地身份材料；跨节点统一身份见 §9 |
| DHCP 租约、网桥/SR-IOV 等宿主执行态 | ❌ | 节点本地；IP 已由实例 facts 呈现 |

### 6.5 路由写

| 通道 | 路径 | 语义 |
| --- | --- | --- |
| **节点透传写（默认）** | `ANY /api/v1/nodes/{node}/proxy/api/...`（旧 `/host/{node}/api/...` 别名） | manager 只做认证、粗准入、审计、断言、错误映射；请求/响应原样透传；幂等由节点负责 |
| **集群语义写（窄）** | `POST /api/v1/cluster/instances`、`POST /api/v1/cluster/environments` | 唯一需要放置的写；其余写一律透传 |

- manager 不实现资源逻辑，避免与节点行为漂移；启动/停止/删除/快照/portmap/bundle/诊断重跑等全部透传。
- 幂等键两层处理：
  - 透传写：manager **不改写、不缓存**，`Idempotency-Key` 原样进节点；只追加 `X-LightStar-Request-Id` 用于跨节点审计串联。
  - 集群创建：管理面缓存 `(user, key, bodySha256)`，同键不同体返回 `409 idempotency_conflict`；下发节点的键派生为 `<key>@<node>`，在**节点进程未重启且资源名唯一约束**下，保证管理面丢缓存后重试仍能去重；只有 2xx 才写入缓存。节点侧幂等当前只覆盖实例创建（`pkg/http/api/v1_instance.go:202`），environment/task 的幂等与重启后降级语义属 P2 交付（见 §13.2）。
- 错误映射（错误体加性扩展 `node/retryable/upstreamStatus/details`，只解析 `code/message` 的旧客户端不受影响）：

| 场景 | HTTP | code |
| --- | --- | --- |
| 节点返回 4xx | 原样 | 原样 code + `error.node` |
| service token 失效/被吊销 | 502 | `node_auth`（`retryable:false`） |
| 连接拒绝/DNS/TLS 失败 | 503 | `node_unavailable`（`retryable:true`） |
| 代理超时 | 504 | `node_timeout` |
| 节点 5xx | 502 | `node_error` |
| 聚合读全部节点失败 | 503 | `nodes_unavailable` + `errors[]` |
| 无满足约束的节点 | 422 | `unsatisfiable_constraints` + `details[]` |
| 显式钉住节点不可放置 | 409 | `node_not_placeable` |
| 同键不同体 | 409 | `idempotency_conflict` |

错误码词表（管理面与节点共用，稳定可编程）：

| code | HTTP | 侧 | retryable | 触发 |
| --- | --- | --- | --- | --- |
| `node_auth` | 502 | 管理面 | false | service token 失效/被吊销 |
| `node_unavailable` | 503 | 管理面 | true | 连接拒绝/DNS/TLS 失败 |
| `node_timeout` | 504 | 管理面 | true | 单节点 deadline 超时 |
| `node_error` | 502 | 管理面 | true | 节点 5xx |
| `nodes_unavailable` | 503 | 管理面 | true | 聚合读全部节点失败 |
| `capability_missing` | 503 | 管理面/节点 | false | 节点缺所需能力（如 facts） |
| `unsatisfiable_constraints` | 422 | 管理面 | false | `details[].reason` 取 `image_missing`/`template_missing`/`secret_missing`/`insufficient_capacity`/`name_conflict`/`node_draining` |
| `node_not_placeable` | 409 | 管理面 | false | 显式钉住节点不可放置 |
| `ambiguous_uuid` / `ambiguous_name` | 409 | 管理面 | false | 跨节点重复 UUID / 同名 |
| `idempotency_conflict` | 409 | 管理面/节点 | false | 同键不同体 |
| `unsupported` | 422 | 节点 | false | 请求超出节点能力/版本 |

admission 的节点错误码（`insufficient_capacity` 等）进入管理面响应时保持原 code，并放入 `unsatisfiable_constraints.details[].reason`，避免同一失败在两处叫不同名字。

### 6.6 统一创建与放置

```jsonc
// POST /api/v1/cluster/environments
// 请求头：Authorization: Bearer <token>；Idempotency-Key: env-7f3c
{
  "name": "env-1",
  "template": "ubuntu-24.04",
  "project": { "url": "git@github.com:acme/repo.git", "ref": "main",
               "auth": { "type": "ssh_deploy_key", "secretRef": "deploy-key-ai" } },
  "sshKeys": ["ssh-ed25519 AAAA... user@ci"],
  "placement": {
    "node": "",                                  // 非空则钉住，跳过打分
    "selector": { "zone": "sh-a" },              // 匹配 node.labels
    "avoid": ["node-c"],
    "affinity": [ { "key": "lightstar.io/environment", "op": "notin", "values": ["env-1"] } ],
    "spread": true,
    "capacity": { "cpu": 4, "memMiB": 8192, "diskGiB": 40 },
    "allowPartial": false,
    "admissionFallback": true,                   // admission 无副作用拒绝时换候选
    "retryOnOtherNode": false                    // 创建已开始后的隐式重放（D9，默认关闭）
  }
}
```

```jsonc
// 202 Accepted
{
  "taskId": "ct-3b9d1e07",
  "name": "env-1",
  "state": "pending",
  "node": "node-a",
  "decision": {
    "strategy": "spread/headroom/v1",
    "weights": { "headroom": 60, "load": 25, "spread": 15 },
    "candidates": [
      { "node": "node-a", "score": 81450, "admitted": true },
      { "node": "node-b", "score": 76200, "admitted": true },
      { "node": "node-c", "score": 0, "rejected": "maintenance" }
    ],
    "factsAgeMs": { "node-a": 3200, "node-b": 4100 },
    "decidedAt": "2026-12-12T13:40:05+08:00"
  }
}
```

## 7. 统一创建与放置

### 7.1 硬约束（过滤，不满足即淘汰）

1. `status.state == ready`；非 `maintenance`、非 `drain`；`role != manager`。
2. `tenant` 与 `selector` 匹配节点 `labels`；`avoid` 排除。
3. 镜像/模板在该节点 `catalog` facts 中存在；`secretRef` 在该节点 `secrets` facts 中存在（否则 `unsatisfiable_constraints:secret_not_available`）。
4. 容量余量 `capacity - reserved - 已分配 ≥ 请求`（以节点 facts 为准，manager 只做初筛）。
5. 亲和/反亲和基于聚合实例 `labels` 求值；`spread` 按同环境/同租户已放置比例。
6. 节点能力满足请求（缺失 `admission` 的节点不可放置）。

### 7.2 打分与 tie-break

- 整数打分（满分 100000，避免浮点跨平台差异）：
  `score = 600 × min(cpuHeadroomPct, memHeadroomPct) + 250 × (100 − cpuUtilPct) + 150 × spreadPct`，
  其中 `spreadPct = 100 − 同环境/同租户已放置占比`。策略常量版本化为 `spread/headroom/v1`。
- 排序：`score` 降序 → `node.name` 字节序升序 → `node.id` 升序；同输入同结果，便于回放与复现故障。
- 显式 `placement.node` 时只用该节点，不回退。

### 7.3 创建流程与失败语义

```mermaid
sequenceDiagram
  participant C as Client
  participant M as manager
  participant N as node-a
  C->>M: POST /api/v1/cluster/environments (Idempotency-Key)
  M->>M: 认证 + 粗准入 + 读注册表/facts
  M->>N: POST /api/v1/node/admission（无副作用预检）
  N-->>M: 200 {admitted:true}
  M->>M: placements.json 记录决策 + 容量预留 TTL
  M-->>C: 202 {taskId: ct-...}
  M->>N: POST /api/v1/environment（幂等键 key@node）
  N-->>M: 202 {taskId: t-...}
  M->>N: GET /api/v1/task/t-...（轮询 / 事件推进）
  N-->>M: state=done
  M-->>C: GET /api/v1/cluster/tasks/ct-... => state=done
```

- **admission 无副作用**：节点在创建任何资源前判定 `admitted` 或返回稳定错误码（`insufficient_capacity`/`image_missing`/`template_missing`/`secret_missing`/`name_conflict`/`node_draining`），两处使用同一幂等键。
- 失败处理：
  - admission 拒绝（无副作用）且 `admissionFallback:true`（默认）→ 取下一个候选（最多 3 个），任务 stage `placement.retry`；全部失败 → 422 + 逐候选原因。创建一旦开始，是否换节点只由 `retryOnOtherNode`（默认 false）控制。
  - 创建已开始后节点失联 → 任务 `failed`，`outcome:"unknown"`，保留 `node`；**不做跨节点回滚**（无分布式事务）。调用方用同一幂等键重试，或到该节点执行 `DELETE /api/v1/task/{id}?withInstances=true`（已有清理语义）。
  - 批量创建：每实例独立放置、独立任务，`allowPartial` 控制是否接受部分成功；不提供跨节点 all-or-nothing。
  - 节点满/不可达：不排队（无 MQ），立即 422/503 由调用方决策。

### 7.4 容量与预留

- 节点 facts 是容量真相；注册表的 `capacity/reserved` 只是申报值（advisory）。
- `placements.json` 记录 `{id, node, requestHash, capacityReservation, ttl, decidedAt}`，默认 TTL 10 分钟；manager 重启后据此恢复决策与预留，过期后以节点实际状态为准。
- 预留只用于并发创建时防止 herd 超卖；**创建是否成功以节点 admission/创建结果为准**，manager 不直接扣减节点容量。

## 8. 单节点自治：承诺与验收

### 8.1 七条承诺（P1 起必须始终成立）

| # | 承诺 | 验收方式 |
| --- | --- | --- |
| A1 | manager 全挂时，节点本地 UI/API/CLI/VM 生命周期/任务/事件/portmap/证据全部正常 | 停 manager，跑节点本地 e2e 场景 |
| A2 | 节点以默认 `-role=node` 启动，不配置任何管理面也能完整运行；PolarStar/`-role=manager` 在无 libvirt 环境可启动并只做控制面 | 两种角色分别空配置启动；manager 角色验证不初始化 autostart/storage/network |
| A3 | manager 重启不改变任何节点资源状态（manager 只经由节点公开 API 写） | 对比重启前后节点资源清单 |
| A4 | 节点可随时吊销 manager 的访问（删除 service token 即断） | 吊销后 manager 全部调用 502 `node_auth` |
| A5 | 网络分区时双方都只做本地写，不产生双主 | 注入分区，验证无第二个注册表写者、无重复放置 |
| A6 | 节点本地 JSON 损坏或回滚不影响其他节点 | 单节点恢复演练，逐项覆盖 §5.4 节点侧状态（node-id/tokens/grants/manager-epoch） |
| A7 | manager 数据丢失可重建：重新登记节点并采集 facts，不丢节点资源 | 空 manager 从备份重建，核对资源与放置无重复 |

### 8.2 故障矩阵

| 故障 | 节点本地 | manager 管理面 | 聚合读 | 放置/写 |
| --- | --- | --- | --- | --- |
| manager 停止/重启 | 正常 | 不可用 | 不可用 | 拒绝（明确错误） |
| manager↔node 断网 | 正常 | 该节点 `unreachable` | `partial` | 该节点拒绝新放置 |
| 节点进程重启 | 中断后恢复 | 心跳/bootId 变化 → `degraded` → 恢复 | `stale` 后恢复 | 窗口内排除 |
| 节点宕机/宿主故障 | 不可用 | `unreachable`，不自动摘除 | `partial` | 排除 |
| manager 数据损坏 | 正常 | 不可用 | 不可用 | 拒绝；从备份恢复 |
| 节点 JSON 损坏 | 局部不可用 | facts/心跳异常 | `partial` | 隔离该节点 |
| 时钟偏移 | 正常 | 告警；`lastSeen` 用 manager 接收时刻 | 事件时间不可排序 | 断言 TTL 容差 ±60s |

### 8.3 对实现方式的硬性要求

1. 节点不得反向依赖 manager：P1 只有 manager 拉取；P2 心跳是可选、尽力而为，manager 不可达时节点不得重试阻塞或改变本地行为。
2. manager 不读写节点配置文件、不直连 libvirt、不共享节点存储；所有动作经节点 API。
3. 节点对 manager 的每次调用照常审计（`token:<name>` + requestId），manager 身份不是豁免。
4. 多进程部署（PolarStar 与节点、或多个节点进程）必须使用不同配置目录与数据目录，禁止共享 `<conf>` 并发写（延续 `docs/architecture.md:428-430`）；仅形态 A 的单进程 `-role=both` 允许同一 `<conf>`，管理面状态放在其 `cluster/` 子目录。
5. 节点提供本地破窗管理（本地 admin 登录 / `LIGHTSTAR_BREAK_GLASS`），manager 不可用时运维仍能接管。

## 9. 身份、权限与信任

### 9.1 现状问题

| # | 问题 | 后果 |
| --- | --- | --- |
| W1 | `zone.json` 保存远端管理员密码明文 | 备份/快照/误挂载/manager 被读 = 全节点管理员权限 |
| W2 | 共享人类管理员身份 | 节点无法区分「manager 代理」与「管理员本人」，审计不可归因 |
| W3 | 撤销只能改密码或删条目 | 泄露后轮换代价高、窗口长 |
| W4 | 先以管理员取全量、再事后过滤 | 过滤是授权逻辑的第二实现，漏过滤即越权；节点完全信任 manager（confused deputy） |
| W5 | scope 只在 v1 handler 生效 | admin 拥有的窄 scope token 在 legacy 与 `/host` 路径上等同管理员 |
| W6 | 无节点身份/能力/健康 | 不可达是黑盒，无法编排升级与故障 |
| W7 | guest 授权是 manager 用户文件里的字符串 | 节点不参与终审，跨节点越权面不可控 |

### 9.2 三层身份

| 层 | 存放 | 作用 | 生命周期 |
| --- | --- | --- | --- |
| 用户身份 | 只在 manager 用户/Token 库（节点不复制用户库） | manager 认证后签发断言；审计 actor | 现有用户/Token 生命周期 |
| 节点服务身份 | 每节点一个 service account（如 `fleet-manager`），token 存节点 `tokens.json`，manager 侧加密保存 | manager→node 的读取、代理与生命周期调用 | 注册时创建，独立吊销，180 天轮换 |
| 节点本地账号 | 节点 `auth.json` | manager 不可用/被攻破时的破窗运维 | 现有；P2 起仅保留 admin/破窗语义 |

### 9.3 service token 与 scope

节点新增联邦面 `/api/v1/node/*`，由 service account 的 token 访问，显式校验 scope；**不复用 legacy `/api` 与 `/host` 的按角色放行**：

| scope | 允许 | 说明 |
| --- | --- | --- |
| `node:identity:r` | 读节点身份、版本、能力、bootId | 注册/心跳/升级前检查 |
| `node:facts:r` | 读 hyper/statics/实例摘要、网络/存储/健康 | 聚合读；不含磁盘内容 |
| `node:instances:r` | 读实例列表与详情 | manager 粗过滤；节点按断言 actor 二次过滤 |
| `node:instances:rw` | 代用户执行实例动作 | 高危动作另受节点本地策略限制 |
| `node:events:r` | 读事件流与审计摘要 | 集群事件、对账 |
| `node:evidence:r` | 读 bundle manifest/摘要 | 内容仍按实例归属授权 |
| `node:lifecycle:rw` | 接收 drain/maintenance/rotate 指令 | 仅集群控制路径 |
| `node:grants:rw` | 应用 manager 签名的授权快照 | 版本号必须单调 |
| `node:proxy:r` | legacy `/host` 只读代理（P1 过渡） | P2 起逐步收回 |

每节点独立 token，只在该节点有效，泄露不横向扩散；管理面侧用现有 `secret.key` 机制加密保存。节点审计记录 `token:<name>`，`GET /api/v1/token/self` 可自检（既有能力）。

**P1 现实约束**：legacy `/api/*` 与 `/host` 代理仍按角色放行（`pkg/http/server.go:292`），`HasScope` 只在 v1 handler 生效，因此 P1 的 service token 在透传路径上实际等价 admin；`node:*` scope 只对新增 `/api/v1/node/*` 联邦面生效。把 legacy 路径 scope 化（或退役 legacy 代理）列为 P2 交付与验收（见 R13）。

用户 token（管理面侧）另增 `cluster:r` / `cluster:rw`，用于 `/api/v1/cluster/*`；节点 service token 不使用这两个 scope。

### 9.4 用户身份断言

推荐**签名头**（无状态、不回调 manager）：

- 方案 A（推荐）：管理面用 Ed25519 对 `{ver, actor, role, actionClass, node, requestId, iat, exp, jti, managerEpoch}` 签名，头名 `X-LightStar-Assertion`；节点持公钥校验。
- 方案 B（否决）：节点回调 manager introspect——manager 不可达则远程用户不可用，与自治冲突。
- 方案 C（仅破窗）：每节点建用户——凭据扩散、轮换成本高，不作为长期方案。

约束：TTL ≤ 120s（写路径 ≤ 60s）；`aud` 绑定单节点；`jti` 短期缓存防重放；断言携带 `managerEpoch`，节点持久化已见最大值并拒绝更低值（fencing）；断言只给「粗级别 + actor」，**具体实例归属仍由节点本地元数据/授权快照终审**。节点侧 `LIGHTSTAR_ACTOR_ASSERTION=off|warn|enforce` 用于灰度与回滚。

两个 epoch 必须区分：`managerEpoch` 是**管理面写入代**（HA 选主或从备份恢复时递增；节点侧 `manager-epoch.json` 持久化已见最大值，重置需本地 `allow-epoch-reset` + 强审计）；`nodeJoinEpoch` 是**节点身份代**（重新加入/重装时递增，旧凭据与授权快照作废）。

### 9.5 实例归属与统一授权

- 授权键统一为全局形式 `node/uuid`；兼容旧 `uuid`（等价 `localhost/uuid`）、`host/uuid`、`host/name`（现有函数已支持后两者，`pkg/service/user.go:334-346`）。
- **权限写入口只在 manager**（Dashboard/API），生成带版本号的授权集；节点保存 manager 签名的**授权快照** `grants.json`（`version/issuedAt/expires/signature`），用于本地终审，以及 manager 不可达时按快照继续既有访问。
- 快照下发：管理面 `POST /api/v1/node/grants`（签名 + 版本），节点校验签名与版本单调后原子替换；节点 `GET /api/v1/node/grants` 供对账。撤销时管理面递增版本并推送，节点拒绝旧版本；在线 SLO ≤30s。分区期间撤销无法生效，节点保留既有授权并标记 `partitionGrace=true`（显式取舍；备选「分区即全部失效」可用性过差）。
- 本地部署（无 manager）继续使用 `auth.json:Instances`，语义不变。

### 9.6 威胁模型

| 威胁 | 场景 | 处置 |
| --- | --- | --- |
| 伪造身份 | 自造断言/头 | 签名 + aud + TTL + jti + epoch；节点拒绝未签名请求 |
| 凭据泄露 | manager 磁盘/备份泄露 token | 每节点独立、最小 scope、加密、180d 轮换、异常告警即吊销 |
| 重放 | 抓包重发写请求 | HTTPS/mTLS + 短 TTL + jti + 幂等键 + epoch |
| manager 被攻破 | 拿到断言私钥 + 全部 token | 节点危险操作本地策略/二次确认；破窗停用断言；全量轮换；节点本地审计不可改写 |
| 节点被攻破 | root on node | 影响限于该节点；manager 标记 `quarantined`、撤 token、证据失格；重新加入需新 token + 管理员确认 |
| 越权读其他节点实例 | 构造 node 参数/UUID | 断言 `aud` 单节点 + 节点终审 + manager 粗过滤双层 |
| 跨节点伪造审计 | 篡改 manager 汇总 | 节点 append-only 审计 + `requestId` 对账 + 外部日志 sink |
| 代理环/SSRF | zone URL 指向自身或 manager | 拒绝自指/回环、代理深度=1、URL 白名单、禁止明文 HTTP（生产） |

### 9.7 传输安全

- manager→node 默认校验证书：系统根证书或 `-cluster:ca` 指定集群 CA；**移除 `InsecureSkipVerify` 默认值**。
- 生产禁止 `http://` 节点 URL；仅 `localhost` 开发模式可显式放行。
- 可选 mTLS（P2–P3）：每节点证书 SAN=节点名，manager 用集群 CA 签发的客户端证书，节点校验「证书 + 断言」双因子。
- 断言密钥轮换：P3 双 key 重叠 ≥ 2× 心跳周期；节点同时接受新旧公钥，旧 key 到期后拒绝。

### 9.8 迁移路径（可回滚）

1. **P1**：`zone.json` 保留只读；管理面逐节点用现有管理员 Basic 调 `POST /api/v1/node/migrate-credential`，节点创建 `fleet-manager` service account 并一次性返回 token；管理面加密保存 token，**不删除** `zone.json` 中的 password；`LIGHTSTAR_NODE_REGISTRY=zone|nodes|dual` 控制读路径。回滚 = 切回 `zone`（凭据仍在）；P1 退出且验证稳定后才清理 password，清理后如需回滚用节点本地破窗重建管理员密码。
2. **P2**：`dual` 下逐步启用注册/心跳/断言；`off→warn→enforce` 灰度。回滚 = 切回 `warn`，manager 停止发送断言，节点回落本地策略（仅管理员可写）。
3. **P3**：mTLS/双 key 轮换 + 只读副本 + 租约。回滚 = 关闭副本与租约，退回单 manager。

## 10. 跨节点任务与事件

### 10.1 任务命名空间

- 节点任务保持 `t-<hex>`（现有 `pkg/task/task.go:99-105`）；集群任务新增 `ct-<hex>`，由管理面自己的任务注册表持久化。
- 引用格式统一 `node:id`（如 `node-a:t-1a2b`），避免裸 ID 跨节点歧义。
- 子任务在节点侧仍是普通节点任务，节点重启语义不变（运行中任务标记 `state=failed`、`errorCode=interrupted`）。

任务状态与字段（与 `pkg/task` 对齐，`pkg/task/task.go:19-23`；集群任务只增加扩展字段）：

| 字段 | 取值 | 说明 |
| --- | --- | --- |
| `state` | `pending` / `running` / `done` / `failed` | 终态只有 `done` / `failed` |
| `errorCode` | `interrupted` / `placement_failed` / `node_unreachable` / ... | `failed` 的稳定原因 |
| `stage` | `placement` / `create` / `bootstrap.clone` / `task.cleanup` / ... | 由子任务 stage 映射 |
| `outcome`（集群任务扩展） | `known` / `unknown` | 创建已开始但节点失联时为 `unknown` |

集群创建响应只返回任务引用 `{taskId, state}`，统一用 `state`，不再出现 `status` 字段。

```jsonc
// GET /api/v1/cluster/tasks/ct-3b9d1e07
{
  "id": "ct-3b9d1e07",
  "op": "environment.create",
  "user": "alice",
  "state": "running",
  "stage": "bootstrap.clone",              // 由子任务 stage 映射
  "progress": 55,
  "target": "env-1",
  "node": "node-a",
  "subtasks": [
    { "node": "node-a", "taskId": "t-9f1c2a",
      "state": "running", "stage": "bootstrap.clone", "progress": 55,
      "errorCode": "", "checkedAt": "2026-12-12T13:40:09+08:00" }
  ],
  "placement": { "strategy": "spread/headroom/v1", "node": "node-a" },
  "createdAt": "2026-12-12T13:40:05+08:00",
  "startedAt": "2026-12-12T13:40:05+08:00",
  "reconciledAt": ""
}
```

- 进度以子任务为真相：管理面每秒刷新子任务（TTL 1s），不持久化节点进度。
- 管理面重启：对 running 的 `ct-` 任务向节点对账，能取到终态则采纳，否则标 `state=failed`、`errorCode=interrupted`、`outcome=unknown` 并写 `reconciledAt`。
- 清理：`DELETE /api/v1/cluster/tasks/{id}` 只删管理面记录；`?withInstances=true` 透传节点（沿用现有「只允许终态任务」校验）。

### 10.2 集群事件

```text
GET /api/v1/cluster/events
请求头：Last-Event-ID: ce-1042（可选）；Accept: text/event-stream
响应头：X-LightStar-Event-Id: ce-1043
        X-LightStar-Node-Watermarks: node-a=e-77,node-b=e-12
SSE 帧：
id: ce-1043
data: {"id":"ce-1043","seq":1043,"type":"instance.ready","time":"...",
       "user":"token:ci-read","node":"node-a","data":{"name":"env-1","uuid":"5f0c..."}}
```

- 管理面订阅各节点 `GET /api/v1/events`（每节点一条长连接，带 `Last-Event-ID`），归一化后写入有界环形缓冲并赋集群序号 `ce-<seq>`；节点上报的 `localhost` 改写为真实节点名。
- 去重：以 `(node, 节点事件 id)` 去重后入环；`seq` 只表示 manager 的到达顺序，**不是全局因果序**；`time` 来自各节点时钟，消费方不得按它排序。
- 水位持久化：每节点最后处理的节点事件 ID 写入 `events.json`，重启后续订；节点已滚出缓冲时回 `stream.reset`，manager 转发 `stream.reset`（`reason:"node_watermark_expired"`）提示对账。
- 客户端只持有集群 ID；manager 重启导致环形缓冲丢失 → 客户端收 `stream.reset` 后经 `cluster/*` 读对账。**事件只是通知，关键状态以读为准**（与 `docs/ai-native-test-delivery.md` §5.4 一致）。
- manager 宕机期间节点本地事件流照常；集群流恢复后不补发历史（无持久消息日志）。

## 11. 可观测性、审计与运维

### 11.1 集群健康与状态事件

- `GET /api/v1/cluster/health`（admin）：汇总 + 每节点 `{name, state, lastSeen, version, capabilities, capacity, draining, untrusted, lastError}`；UI 显示 `partial/degraded` 横幅与「最后成功时间」。
- 状态事件（manager 事件总线，带集群 `seq` 与 `node` 字段）：`node.registered`、`node.ready`、`node.degraded`、`node.unreachable`、`node.drained`、`node.maintenance.enter/exit`、`node.quarantined`、`node.removed`、`node.credential.rotated`、`grant.snapshot.applied`、`assertion.rejected`、`breaker.open/close`、`reconcile.mismatch`。

### 11.2 审计

- manager 记录代理写（现有 `node` 字段）+ `requestId`、`actor`、`onBehalfOf`、`managerEpoch`；节点记录断言 actor / token、`requestId`、动作、结果（本地 append-only），两端按 `requestId` 对账。
- 补齐现状缺口：`/ext/ws/tcp` 与 `/ext/ws/proxy` 目前无审计，P1 起必须记录（用户、目标、节点、结果）。
- 禁止记录密码、service token 明文、bundle 内容；日志字段统一 `node/state/requestId/actor/token/managerEpoch`。

### 11.3 SLO 与告警（设计目标）

| 指标 | 口径 | 目标 |
| --- | --- | --- |
| 节点本地 API 可用性 | 节点自身 2xx/3xx（与 manager 无关） | ≥99.9%/月 |
| 集群聚合读可用性 | 含 `partial` 的成功响应 | ≥99.5%/月 |
| 心跳新鲜度 | `now − lastSeen` | p99 < 2× 间隔（默认 30s） |
| 聚合读延迟 | p95（≤32 节点） | <1.5s |
| manager RTO / RPO | 故障恢复 / 数据丢失窗口 | RTO ≤5min / RPO ≤1min |
| 审计对账 | 两端 `requestId` 不匹配数 | 0 |
| service token / 证书年龄 | 距创建/轮换、剩余有效期 | token ≤180d；证书 ≥30d |
| 时钟偏移 | 节点与 manager 差 | ≤30s |

### 11.4 Dashboard 与 CLI

- Dashboard：保留现有「节点切换」，新增**集群视图**（节点卡片/健康、跨节点实例/环境/任务列表、不可达横幅）；单节点页面仍走本地或节点代理，v1 自动化页面保持原语义。独立 PolarStar Dashboard 使用 PolarStar 标识与 favicon（见[多节点管理 MVP](multi-node-mvp.md) §11.1），节点 Dashboard 保留 LightStar 标识。
- `startctl`：新增 `startctl cluster node list|add|remove|probe|drain|undrain|maintenance|rotate|quarantine`、`startctl cluster task get/list`、`startctl cluster instance create --placement ...`；现有 `--host` 保持兼容。
- AI Agent/CI：统一走 `/api/v1/cluster/*` 与 node 作用域的透传路径；用户 token 需要 `cluster:r` / `cluster:rw`（见 §9.3 与 §14.2 待决策 11）。

## 12. 部署形态与高可用

- 部署形态见 §4.4。生产默认 **PolarStar 独立部署**（形态 B/C），不承载客户机，节点与管理面解耦升级；PolarStar 有独立发布节奏，节点只依赖其公开契约。
- **单 manager 足够**（数十节点）：manager 不在数据路径，正常成本是聚合 fan-out 与低频写；节点本地可用性不受影响。可用性目标分层：节点 ≥99.9%，集群管理面 ≥99.5%（允许 partial），manager RTO ≤5min。
- **P3 HA**：按投入排序——① 冷备（快照 + 备机，人工切换，RTO 5–15min）；② 主动/待机 + 外部租约（K8s Lease/etcd lease 选主，新 leader 递增 `managerEpoch`，节点 fencing，RTO <1min，推荐）；③ 多副本只读 + 单写（读扩展，写代理到 leader）。**不做自研共识/多主**。
- manager 数据与备份：

| 数据 | 属性 | 备份/恢复 |
| --- | --- | --- |
| `cluster/nodes.json` | 集群权威 | 15min 快照 + 变更 journal 外送；RPO ≤1min；恢复后逐节点校验 token |
| 节点 service token | 集群权威（加密） | 随注册表备份；与 `secret.key` 成对；泄露后全量轮换 |
| 授权记录/索引 | manager 权威，节点持签名快照 | 随注册表备份；恢复后向节点推送版本 |
| `placements.json` | 派生（TTL） | 不备份；重启后按节点事实对账 |
| 集群任务索引 | 派生 | 不备份；向节点 `tasks.json` 对账 |
| manager 审计 | manager 权威 | 每日外送日志 sink；与节点审计 `requestId` 对账 |

恢复演练验收：空 manager 从快照 + journal 恢复后，全部节点仍可本地服务；聚合读恢复；无重复放置；审计缺口可解释。

## 13. 分阶段实施

### 13.1 P1：统一只读 + 去密码（约 1–1.5 人月）

> 第一刀是[多节点管理 MVP](multi-node-mvp.md)：只读集群视图 + PolarStar 最小进程 + service token，约 23 人日；截至 2026-12-12 已实现并部署到 100.100.5.254——PolarStar 以独立容器/进程监听 `10011`（独立配置/用户库/注册表与独立 Dashboard），节点监听 `10010` 只保留节点功能；已支持 guest/network 的创建与生命周期管理。落地范围、验收与回滚见该文档 §11，本文 P1 的其余项（放置/身份委托/HA）在其后交付。

- 交付：PolarStar 作为独立组件交付（独立二进制/镜像 `cmd/polarstar`，含 **role 门禁**：跳过 autostart/storage/network/metrics/libvirt，保留 tasks/evidence/event/cluster；`-role=manager` 为同契约轻量形态）；`cluster/` 注册表与 `zone.json` 迁移（保留密码窗口）；节点 `identity/facts`、service token 与 scope；管理面聚合读（instances/networks/datastores/images/templates/environments/health）与 `partial` 契约；代理超时/并发上限/环检测；集群健康页；审计补 WS。
- 先行子项（独立 PR，不依赖多节点功能）：TLS 默认校验（D10）。
- 关键取舍：先读后写；节点本地授权逻辑不动；`legacy_basic` 节点以 `legacy:true` 只读降级；P1 的 service token 在透传/legacy 路径上仍等价 admin（W5，残余风险 R13），`node:*` scope 只对新联邦面生效，P2 切断言后收回。
- 回滚：`LIGHTSTAR_NODE_REGISTRY=zone`（`zone.json` 密码仍在）；删 `nodes.json`；吊销 service token。
- 验收（设计级）：A1/A2/A4/A7 成立；PolarStar 在无 libvirt 环境可启动并只做控制面；旧 `zone` 配置零改动可读写；聚合读对不可达节点返回 `partial` 不伪造；管理面任何文件无明文密码（自动检查）；token 吊销 ≤1 请求生效；`/api/zone` 数组形状不变且无凭据字段；2.0.1 节点不报错只降级。

### 13.2 P2：生命周期 + 身份委托 + 统一创建（约 2–3 人月）

- 交付：join token/自助注册/心跳/bootId；drain/undrain/maintenance/quarantine/remove/rejoin；凭据轮换；Ed25519 断言（off→warn→enforce）；授权快照与节点本地终审（读出过滤下沉）；节点侧幂等覆盖 environment/task（含重启后降级）；legacy/`/host` 路径 scope 化或退役；统一创建 + 放置 + `placements.json`；集群任务与事件；双审计对账。
- 关键取舍：用户库不复制；断言只给粗级别；节点终审依赖快照版本；危险操作受节点本地策略限制；跨节点创建失败默认不回滚。
- 回滚：`LIGHTSTAR_ACTOR_ASSERTION=warn/off`；关闭注册（撤 token）；回退手工登记。
- 验收（设计级）：伪造/过期/低 epoch 断言被拒；join token 重放被拒；drain 后无新放置且既有实例不中断；manager 停止 24h 节点本地可用；manager 重启后任务/放置对账无重复；分区不产生第二个写者；审计 `requestId` 两端可对账；`/host/{name}` 与 `/api/zone` 仍可用。

### 13.3 P3：韧性与规模化（约 2–4 人月）

- 交付：PolarStar 只读副本 + 单写租约 + `managerEpoch` fencing；备份/恢复演练；滚动升级编排与 N-1 兼容窗口；mTLS/双 key 轮换；跨节点审计汇总与外部 sink；SLO 看板；可选节点侧 WebSSH/控制台中继；可选的镜像复制/预热（放置前确保镜像可用）。
- 回滚：关闭副本/租约退回单 manager；单节点二进制回滚；密钥回退到旧 key 重叠期。
- 验收（设计级）：主备切换 <1min 且无重复生命周期写；低 epoch 请求被节点拒绝；滚动升级期间版本偏移 ≤1 且无客户机中断；恢复演练满足 RTO/RPO；告警演练覆盖 breaker/心跳/证书/时钟。

### 13.4 依赖与门禁

- 依赖：TLS 校验与节点 URL 环检测作为 **P1 先行子项**（独立 PR，可先合入）；它不依赖多节点功能。
- **阶段编号映射**：本设计的 P1/P2/P3 与产品路线图的 Phase 1/2/3 不是同一编号——P1 是路线图 Phase 1 之后的增强（路线图把「多节点」记为现状能力，需改写）；P2 对应路线图 Phase 2 的多节点/HA 方向；P3 属 Phase 2 之后。落地时同步回写路线图 §2 现状表、§5.2 Out 列表与风险表。
- P1 门禁：确认「可聚合资源」矩阵与 `partial` 字段评审通过；安全评审覆盖 W1–W7 的处置。
- P2 门禁：断言/快照的密码学评审与渗透测试；节点危险操作策略评审；灰度与回滚演练。
- P3 门禁：故障演练（杀 leader、断网、时钟偏移、备份恢复、证书过期）全部通过；SLO 连续 30 天达标。

## 14. 风险与待决策项

### 14.1 主要风险

| # | 风险 | 缓解 | 阶段 |
| --- | --- | --- | --- |
| R1 | manager 上的节点凭据泄露 | service token + 加密 + 每节点独立 + 轮换 + 审计 | P1 |
| R2 | service token 泄露 | 最小 scope、180d 轮换、吊销、P3 mTLS | P1/P2 |
| R3 | 断言密钥泄露 / 管理面被攻破 | 短 TTL + jti + aud + `managerEpoch`、危险操作节点本地策略、破窗停用、全量轮换 | P2/P3 |
| R4 | 节点被攻破 | `quarantined`、撤 token、证据失格、重新加入需确认 | P2 |
| R5 | 跨节点越权读/写 | 断言 `aud` 单节点 + 节点终审 + manager 粗过滤双层 | P1/P2 |
| R6 | 双主/脑裂（HA 或旧备份恢复） | 单写 + `managerEpoch` fencing + 节点持久最大 `managerEpoch` + 显式 `managerEpoch` reset；副本只读 | P3 |
| R7 | 网络抖动被误判并摘除 | 不自动摘除；宽限期 + 告警；摘除需二次确认 | P1 |
| R8 | manager 长期不可用 | 节点本地管理 + 破窗；远程写 fail-closed；SLO 声明 | P1/P2 |
| R9 | fan-out 放大拖垮节点/manager | 并发上限、deadline、熔断、缓存/stale、批量分片 | P1 |
| R10 | 升级/版本偏移导致误写 | 能力协商、N-1 窗口、drain 后升级、`capability_missing` | P2/P3 |
| R11 | 授权迁移（`uuid`→`node/uuid`）歧义 | dual-read 迁移 + 一次性迁移报告；空列表=无权限 | P1 |
| R12 | AITD/Sidecar 绕过管理面直连节点 | 节点仍要求 token/断言；约定只读 token；文档化 | P2 |
| R13 | P1 期间 service token 在 legacy/`/host` 路径等价 admin | 最小权限只对新联邦面生效；P2 完成 scope 化并收回；审计告警 | P1 |

### 14.2 待决策（实现前需确认）

1. 高危写（`destroy`/`undefine`/数据存储 `clean`/证据删除）是否必须节点本地二次确认，还是允许 manager 管理员在强审计下直接执行。
2. 节点被攻破后历史证据/日志是否默认失格；恢复节点需要重装还是仅轮换凭据。
3. manager 长期不可用期间，是否允许本地管理员临时接管远程用户授权。
4. 授权权威位置：manager 写入口 + 节点快照终审（本设计推荐），还是允许节点本地规则覆盖 manager。
5. 2.x 是否接受「单 manager + 冷备」作为默认可用性等级，还是 P2 即要求主备。
6. `zone` 密码模式与 `/host` 代理的退役时间（建议 P3 标记 deprecated，移除单独评审）。
7. 审计保留期与是否强制外部日志 sink。
8. AITD/Sidecar 是否允许每节点直连只读（推荐允许，需节点 token 与审计约定）。
9. 跨节点授权是否支持组/标签级授予（当前只有用户/实例粒度）。
10. `tenant` 标签是否在 P2 进入放置与审计字段（建议只保留字段，隔离留到后续）。
11. 用户 Token 的 cluster scope 与现有预设如何组合（建议 `ci-*` 自动含 `cluster:r`，`admin-*` 含 `cluster:rw`）。

### 14.3 与 AI 原生交付层的边界

- `docs/ai-native-test-delivery.md` 中的 Guard 仍是**每节点唯一写入口**，Sidecar 只读；manager 不得成为绕过 Guard 的第二写路径。
- manager 的 service token 与 AITD 凭据分离、各自可吊销；AITD 可经 manager 聚合读事实，也可按每节点只读 token 直连节点（待决策 8）。
- 证据可信性由节点采集侧保证；**只信 manager 转述的证据不可信**，消费方必须校验节点签名或走独立只读路径。

## 15. 附录

### A. 端点总表（新增部分）

| 方法 | 路径 | 侧 | 语义 | 关键约束 |
| --- | --- | --- | --- | --- |
| GET | `/api/v1/node/identity` | 节点 | 身份/版本/能力自述 | service token；返回 nodeId |
| GET | `/api/v1/node/facts` | 节点 | 节点事实 | `?include=catalog,secrets,network` |
| POST | `/api/v1/node/admission` | 节点 | 无副作用放置预检 | 创建前判定，错误码稳定 |
| POST | `/api/v1/node/heartbeat` | 节点 | 心跳（P2） | 尽力而为；`seq/bootId/容量/能力` |
| POST | `/api/v1/node/register` | 节点 | 自助注册（P2） | join token 单次 + 幂等 |
| GET | `/api/v1/node/grants` | 节点 | 读取当前授权快照版本/摘要 | `node:grants:rw` |
| POST | `/api/v1/node/grants` | 节点 | 应用签名授权快照 | 验签 + 版本单调，旧版本拒绝 |
| GET | `/api/v1/nodes` | manager | 注册表列表 | `?status=&role=&tenant=&label=` |
| POST | `/api/v1/nodes` | manager | 登记节点 | admin；同名幂等 |
| GET | `/api/v1/nodes/{node}` | manager | 节点详情 | 凭据脱敏 |
| PATCH | `/api/v1/nodes/{node}` | manager | labels/role/tenant/capacity/token | admin；改 url 触发重探测 |
| DELETE | `/api/v1/nodes/{node}` | manager | 注销 | 有实例 409；`?force` 仅移除注册 |
| POST | `/api/v1/nodes/{node}/probe` | manager | 强制探测 | 异步刷新状态/facts |
| POST | `/api/v1/nodes/{node}/drain`、`/undrain`、`/maintenance` | manager | 生命周期动作 | 目标态幂等；既有资源保留 |
| POST | `/api/v1/nodes/{node}/rotate-credential` | manager | 轮换 service token | 双凭据宽限期 |
| POST | `/api/v1/nodes/{node}/quarantine`、`/release` | manager | 安全隔离 / 解除隔离 | admin；隔离即停代理与放置 |
| POST | `/api/v1/cluster/join-token` | manager | 签发一次性 join token | admin；`{node,ttl≤24h,labels,rejoin}` |
| GET | `/api/v1/nodes/{node}/facts` | manager | 事实（缓存 + 探测元数据） | `?fresh&include&timeoutMs` |
| ANY | `/api/v1/nodes/{node}/proxy/api/...`、`.../proxy/ext/...` | manager | 透传节点 API | 幂等头原样；深度=1，禁环；`/host/{name}/api/...`、`/host/{name}/ext/...` 映射到这里 |
| GET | `/api/v1/cluster/health` | manager | 节点状态汇总 | 逐节点状态 |
| GET | `/api/v1/cluster/instances` | manager | 聚合实例 | §6.3 参数 |
| GET | `/api/v1/cluster/instances/{uuid}` | manager | UUID 跨节点解析 | 重复 → 409 |
| GET | `/api/v1/cluster/instances/by-name/{name}` | manager | 按名称（需 `?node=`） | 缺失 → 409 |
| GET | `/api/v1/cluster/networks`、`/datastores` | manager | 聚合网络/存储 | 仅元数据 |
| GET | `/api/v1/cluster/images`、`/templates` | manager | 聚合镜像/模板 | 仅元数据 |
| GET | `/api/v1/cluster/environments` | manager | 聚合环境 | 仅元数据 |
| GET | `/api/v1/cluster/tasks`、`/tasks/{id}` | manager | 集群任务 | `t-`/`ct-` 引用 `node:id` |
| DELETE | `/api/v1/cluster/tasks/{id}` | manager | 清理记录 | `?withInstances` 透传 |
| GET | `/api/v1/cluster/events` | manager | 合并 SSE | `Last-Event-ID`、`stream.reset` |
| GET | `/api/v1/cluster/bundles`、`/metrics` | manager | 证据摘要 / 指标 | 内容或序列按节点；`/cluster/audit` 汇总属 P3 |
| POST | `/api/v1/cluster/instances`、`/environments` | manager | 统一创建 + 放置 | 恒 202 + `ct-` 任务 |

兼容别名（保持不变）：`/host/{name}/api/...`、`/host/{name}/ext/...`、`/api/zone`；节点本地 `/api/*` 与 `/api/v1/*` 全部保留。

### B. 术语

| 术语 | 含义 |
| --- | --- |
| node / manager | 自治节点 / 集群管理面角色 |
| PolarStar | 管理面的中心化组件（独立进程/容器，推荐生产形态）；`-role=manager` 为同能力的内置角色 |
| managerEpoch | 管理面写入代；HA 选主/恢复时递增，节点持久化已见最大值并拒绝更低值 |
| nodeJoinEpoch | 节点身份代；重新加入/重装时递增，旧凭据与授权快照作废 |
| 聚合读 | manager 并行读取多个节点并合并，允许 `partial` |
| 路由写 | manager 将单次写原样转发到所属节点，不合成资源逻辑 |
| 放置 | 在满足约束的节点中做确定性选择 |
| admission | 节点侧无副作用的创建预检 |
| 断言 | manager 签名的用户/动作短时声明，节点验签并终审 |
| 授权快照 | manager 签发、节点本地保存的实例归属版本 |
| 水位 | 每节点已处理事件 ID，用于续传与去重 |

### C. 与现有代码的映射（实现落点，仅设计定位）

| 现状 | 目标 |
| --- | --- |
| `pkg/service/zone.go`、`pkg/schema/host.go` | 扩展为节点注册表与状态模型；`zone.json` 迁移为 `nodes.json` |
| `pkg/http/host.go`、`pkg/libstar/proxy.go` | 泛化为 `/api/v1/nodes/{node}/proxy`；加超时、并发、环检测、TLS 校验；保留兼容别名 |
| `pkg/http/api/zone.go` | 保留兼容只读/转发；新增 `/api/v1/nodes` 资源 API |
| 新增 `pkg/cluster/` | 注册表、放置、聚合读、断言、任务索引、事件水位 |
| 新增 `cmd/polarstar` | 独立中心化组件：装配注册表/聚合读/放置/断言/任务与事件索引，复用 `pkg/cluster` 与服务层；不初始化 libvirt/存储/网络 |
| 新增节点 `pkg/http/api/v1_node.go` | `identity/facts/admission/heartbeat/register` |
| `pkg/http/api/v1.go` 与路由 | 注册 `cluster/*` 端点；能力声明与版本头 |
| `pkg/http/audit.go`、`pkg/schema/history.go` | 增加 `requestId`/actor/epoch；补 WS 审计 |
| `pkg/task`、`pkg/event` | 新增集群任务/事件类型与水位持久化；节点侧语义不变 |
| `pkg/http/static/js/*`、`cmd/startctl` | 集群视图、节点管理、`startctl cluster` 子命令 |
| `docs/` | 本文档与架构/路线图交叉引用 |

### D. 与现有文档的关系

- 现状与模块职责以[架构说明](architecture.md)为准；本文不替代架构说明。
- 产品目标与阶段以[产品路线图](product-roadmap.md)为准；本文是该路线图「多节点」议题的设计展开，落地时需回写路线图。
- 上层 AI 控制循环与交付门禁见 [AI 原生测试与交付架构](ai-native-test-delivery.md)；本文只定义 manager 与节点之间的契约，不改变上层判定边界。
- 部署步骤见[容器与迁移指南](../docker/README.zh-CN.md)、[二进制安装](../dist/README.zh-CN.md)与 [Kubernetes 示例](../deploy/k8s/README.zh-CN.md)；多节点部署落盘时需补充 PolarStar 的部署拓扑章节。
- **边界变更声明**：本文把跨节点统一事实（聚合读）与放置（统一创建）实现在 LightStar 自带的管理面（PolarStar/manager）中，而当前 `docs/architecture.md:54-56,437-441` 描述为「由上层平台补齐、当前没有跨节点调度器」。这是有意变更，落地时需回写上述段落与 `docs/product-roadmap.md:95,200,394`。
- AITD 侧需补一句：跨节点事实可由管理面聚合读提供，但 Guard 仍是每节点唯一写入口，判定边界不变。
