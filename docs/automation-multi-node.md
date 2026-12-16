# LightStar 多节点自动化与拓扑环境设计（PolarStar 自动化控制面）

> 语言：本文档仅有简体中文版本。
> 状态：**设计稿 + Phase A 已实现（2026-12-13）+ Phase B1 已实现（2026-12-16，单节点多 VM `members[]`）**。Phase A（单成员集群环境 CRUD + `ct-` 任务 + UI/CLI）与 PolarStar P1 增量同期实现；Phase B1 增加 manager 多成员创建/删除/克隆、顺序节点创建与失败清理和 PolarStar 创建弹窗成员行；B2（networks/links/IPAM）与 Phase C–D 尚未开始。现状以[多节点统一管理设计](multi-node-management.md)、[产品路线图](product-roadmap.md)和代码为准。
> 基线：LightStar 2.1.0（`VERSION`），2026-12-13；PolarStar P1 已实现（见 `multi-node-management.md` §13.1.1）。
> 范围：在单节点 Automation Center 保持本地执行器的前提下，为 PolarStar 增加**集群自动化控制面**：把「环境」从单台客户机升级为可跨物理节点的**拓扑环境**（成员、网络、链路、放置与清理策略），并提供集群环境 API、`ct-` 集群任务与阶段化编排。
> 关联：[多节点统一管理设计](multi-node-management.md)、[多节点管理 MVP](multi-node-mvp.md)、[产品路线图](product-roadmap.md) §4 M13、[AI 原生测试与交付架构](ai-native-test-delivery.md)、[自动化指南](automation.md)。

<!-- TOC -->
## 目录

- [0. 结论摘要（一页纸）](#0-结论摘要一页纸)
- [1. 目标与非目标](#1-目标与非目标)
- [2. 现状与缺口](#2-现状与缺口)
- [3. 目标模型](#3-目标模型)
- [4. API 契约](#4-api-契约)
- [5. 编排流程](#5-编排流程)
- [6. 网络提供者（NetworkProvider）](#6-网络提供者networkprovider)
- [7. 集群任务与事件](#7-集群任务与事件)
- [8. 目录、镜像与密钥约束](#8-目录镜像与密钥约束)
- [9. 安全与审计](#9-安全与审计)
- [10. UI、CLI 与 AITD 映射](#10-uicli-与-aitd-映射)
- [11. 阶段 A–D](#11-阶段-ad)
- [12. 风险与开放问题](#12-风险与开放问题)
- [13. 与现有文档和代码的关系](#13-与现有文档和代码的关系)
<!-- /TOC -->

## 0. 结论摘要（一页纸）

**一句话**：PolarStar 负责**跨节点的自动化编排**（环境拓扑、放置、网络段、`ct-` 任务与补偿），每个节点的 Automation Center 继续负责**本地执行**（建机、cloud-init、clone、引导、就绪判断）。manager 不直接操作任何节点的 libvirt。

**标识约定**：`Phase A–D` 指本文实施阶段；`P1–P3` 指多节点管理设计的实施阶段（见 `multi-node-management.md` §13）。Phase A 依赖 P1 的 service token / 聚合读 / 通用代理；Phase C 依赖 P2 的放置与集群任务/事件。

核心决策：

| # | 决策 | 要点 |
| --- | --- | --- |
| C1 | 控制面与执行面分离 | manager 编排「做什么、放哪台、用哪个网段」；节点执行「建机、网络成员、引导」。节点仍是唯一事实源，manager 只持编排账本 |
| C2 | 环境 = 拓扑 | 环境从「一台客户机」升级为 `members[] + networks[] + links[]`；单成员/无 `members` 时退化为现有单 VM 环境语义 |
| C3 | 无分布式事务 | 编排是「预检 → 放置 → 分段 → 建成员 → 等待」的状态机；失败按 `cleanupPolicy` 补偿，结果允许 `partial`/`unknown`，不做跨节点回滚重放 |
| C4 | 网络由 Provider 抽象 | 默认 `vxlan-mesh`（每个参与节点一条 bridge + 单播全互联 VXLAN，静态 IPAM）；后续接 `openlan`。manager 只调 provider API，不碰节点内核网络细节 |
| C5 | 集群任务 `ct-`（Phase A 已实现） | manager 用 `pkg/task` 的 `ct-` 前缀记录阶段/进度/错误码；Phase A 节点侧同步创建（无节点子任务），Phase B/C 再把节点 `t-` 关联进成员；事件聚合到 `/api/v1/cluster/events`（P2） |
| C6 | 目录与密钥不复制 | 目标节点必须已有模板/镜像；部署密钥（secret）默认必须在目标节点存在；共享 datastore 与密钥分发是后续阶段的可选能力 |
| C7 | 受控 overlay 是唯一例外 | 不在全局合并节点网络平面；仅自动化拓扑环境可按需创建受控 VXLAN 段，VNI 由 manager 账本分配并回收 |
| C8 | 安全默认最小 | manager 环境自动化用 `env-automation` 用户 token；节点自动化端点用 `node:instances:r/rw`，未来拓扑端点用 `node:topology:r/rw`；拓扑段只接受 manager service token + peer allowlist |
| C9 | 放置确定性 | 复用多节点设计的「硬约束过滤 + 整数打分 + tie-break」；Phase A 只支持显式 `node` 或单候选，跨节点放置 Phase C 才启用 |
| C10 | 分阶段交付 | A：单成员集群环境 CRUD + `ct-`；B：单节点多 VM 拓扑；C：跨节点 VXLAN 放置；D：OpenLAN/provider 插件与 HA |

**当前状态（2026-12-16）**：Phase A 已实现——单成员集群环境 CRUD、`ct-` 任务、节点 automation 联邦、PolarStar Environments 页面（列表/创建/详情/删除）与 `starctl cluster environment`。Phase B1 已实现——`members[]` 多成员单节点环境：manager 把每个成员映射为一个单 VM 节点环境（`<env>-<member>`），按顺序创建并记录成员进度，失败时清理已创建成员，删除/克隆遍历全部成员，PolarStar 创建弹窗支持添加成员行。Phase B 的网络/链路/静态 IPAM（B2）与跨节点拓扑（C）尚未开始。

## 1. 目标与非目标

### 1.1 目标

| # | 目标 | 可验收结果 |
| --- | --- | --- |
| A1 | 集群环境统一入口 | 一次 `POST /api/v1/cluster/environments` 在集群侧创建一个环境，返回 `ct-` 任务；`list/get/delete/clone` 与节点本地环境列表共存 |
| A2 | 环境即拓扑 | 环境可声明多个成员、多个网络与成员间链路；单成员时与现有单 VM 环境完全兼容 |
| A3 | 跨节点网络编排 | 多个成员分布到不同节点时，由 provider 建立受控 overlay（默认 VXLAN mesh）并分配静态地址 |
| A4 | 可追踪、可补偿 | 每个阶段有任务进度与错误码；失败按清理策略回收已创建资源，部分失败显式标记而不是伪装成功 |
| A5 | 安全边界不变 | 节点本地 Guard/授权继续有效；manager 只持集群编排凭据，不获得节点 libvirt 访问 |
| A6 | 最小侵入 | 节点既有 `/api/v1/environment` 与 Automation Center 行为不变；新能力全部走增量端点与新增字段 |

### 1.2 非目标

- 不做分布式事务/两阶段提交、跨节点回滚重放、全局资源池。
- 不做任意跨节点二层/三层互联；只做自动化拓扑环境所需的**受控 overlay 段**（见 C7 与 `multi-node-management.md` D11 修订）。
- 不做跨节点热迁移、分布式存储、统一 libvirt 资源池。
- 不在 manager 上跑 libvirt 或复制节点数据面流量（拓扑段是节点间直连转发，不经 manager）。
- Phase B1 支持单节点多成员（每个成员一个单 VM 节点环境）；跨节点拓扑（B2/C）尚未开始。

## 2. 现状与缺口

### 2.1 节点侧：环境 = 一台客户机

现有环境 API（`pkg/http/api/v1_environment.go`）：

- `POST /api/v1/environment`、`GET/DELETE /api/v1/environment/{name}`、`POST /api/v1/environment/{name}/clone`、`/ssh`、`/log`、`/preflight`；
- `schema.Environment` 是一个单成员模型：`name/template/image/clone/resources/project{url,ref,path,postCreate,auth{type,secretRef}}/sshKeys/loginUser/owner/instance/instanceName/createdAt`；
- 创建由 `createProjectEnvironment(owner, plan, progress)` 完成：预检仓库 → 选模板/镜像 → 建机 → 启动 → 等待 SSH/cloud-init → 记录 `instance`/`instanceName`；支持同步与 `?async` 的 `t-` 任务；
- 环境归属按 `owner` 与实例标签 `lightstar.io/environment` 判定。

**缺口**：没有成员数组、网络/链路描述、放置与清理策略；一个环境无法表达「1 台 client + 1 台 server + 隔离网络」这类测试拓扑。

### 2.2 集群侧：Phase A 之前只有聚合读

P1 的 `pkg/http/api/cluster.go` 的 `Cluster.Environments` 只做 fan-out 聚合：节点侧 `GET /api/v1/node/environments`（`pkg/http/api/node.go`）返回本地环境列表，manager 合并成 `GET /api/v1/cluster/environments` 的只读列表。

2026-12-13 的 **Phase A** 在此之上增加了 manager 侧环境账本与 CRUD：`pkg/http/api/cluster_environment.go`（创建/详情/删除/clone）、`pkg/service/cluster_environment.go`（`cluster/environments.json`）、`pkg/schema/cluster_environment.go`、节点联邦 `pkg/http/api/node_automation.go`，以及 `ct-` 任务与 PolarStar Environments 页面。**仍未实现**：多成员拓扑、跨节点网络段/VNI/IPAM、集群事件聚合、自动补偿/`cleanupPolicy`。

### 2.3 任务与事件

`pkg/task` 的任务 ID 原为 `t-` 前缀、落盘在节点 `tasks.json`；`pkg/event` 事件在节点进程内。Phase A 给 manager 增加了 `ct-` 前缀（`task.CreatePrefix`）与 `/api/v1/cluster/tasks`，但任务表仍复用 manager 的 `tasks.json`，没有独立的集群任务索引；集群事件合并（`/cluster/events`）仍属 P2。

### 2.4 网络缺口

- 节点具备 Linux bridge 与 VXLAN 成员能力（`pkg/network/node_bridge.go` 的 `VxlanConfig{Name,VNI,Remote,Local,Port}`，`pkg/network/hoststate.go` 持久化 bridge/vxlan 期望状态），但**没有集群级 VNI 分配、peer 编排、拓扑段生命周期与状态机**。
- manager 只做网络元数据聚合（`/api/v1/cluster/networks`），不创建跨节点网络。
- 多节点管理设计旧版 D11/§2.2 把「跨节点网络互联」列为非目标；自动化拓扑需要受控例外（本次修订）。
- 实验室已有 OpenLAN 环境，但 LightStar 目前没有任何 OpenLAN 集成代码。

### 2.5 目录、镜像与密钥缺口

- 模板/镜像/secret 都是**节点本地**资源；manager 的聚合读只带名字（facts `include=catalog`、secret 名）。
- 目标节点缺模板/镜像/密钥时无法创建成员；没有镜像同步或密钥分发机制。
- 共享 datastore（NFS/目录）已支持，可作为「同一存储挂到多节点」的过渡方案，但 manager 尚未有 datastore 亲和记录。

### 2.6 与多节点设计 D11 的冲突与修订

`multi-node-management.md` 原 D11/§2.2 将「跨节点网络互联」列为非目标。本文将其修订为：**不做把节点网络平面合并为全局二层/三层，但允许自动化拓扑环境按需创建受控 overlay 段**（NetworkProvider 实现，Phase C 起）。修订已回写 `multi-node-management.md` D11/§2.2，并在 §13.2 标注 P2 的第一消费者是本文的拓扑环境。

## 3. 目标模型

### 3.1 两层对象

| 层 | 对象 | 归属 | 职责 |
| --- | --- | --- | --- |
| 集群层 | `ClusterEnvironment`（manager） | PolarStar `environments.json` | 声明 `spec`（成员/网络/链路/放置/清理）× 记录 `status`（阶段、成员引用、错误） |
| 节点层 | `Environment`（现有） | 节点 `environments.json` | 实际创建并拥有客户机；成员就是节点环境的引用（node + name + instance） |

`ClusterEnvironment` 不复制节点的事实，只保存编排账本：成员指向 `{node, name, instance(uuid), ip}`，状态由节点事实与 `ct-` 任务推导。

### 3.2 ClusterEnvironment JSON（Phase B/C 目标模型）

> 下面是 Phase B/C 的目标形态（`spec` × `status` 分组）；**Phase A 已实现的是扁平记录**，字段与返回形状见 §3.2.1，不包含 `networks`/`links`/`cleanupPolicy`。

```jsonc
// GET /api/v1/cluster/environments/sandbox-123（manager）
{
  "name": "sandbox-123",
  "owner": "alice",
  "state": "ready",                    // pending|placing|creating|ready|failed|deleting|deleted|partial
  "taskId": "ct-8f2c9a1b3d7e5f60",
  "managed": true,                      // manager 管理的环境（与节点本地未托管环境区分）
  "spec": {
    "members": [
      { "name": "client", "node": "node-a", "template": "ubuntu-24.04",
        "clone": "linked", "resources": { "cpu": 2, "mem": 2048 },
        "networks": ["lab"], "sshKeys": [], "project": { "url": "git@github.com:acme/repo.git" } },
      { "name": "server", "node": "node-b", "template": "ubuntu-24.04",
        "clone": "linked", "networks": ["lab"] }
    ],
    "networks": [
      { "name": "lab", "provider": "vxlan-mesh", "vni": 0,
        "prefix": "10.77.0.0/24", "dhcp": false, "mtu": 1450 }
    ],
    "links": [ { "from": "client", "to": "server", "network": "lab" } ],
    "placement": { "mode": "explicit", "node": "node-a" },   // explicit|spread|selector
    "cleanupPolicy": { "onFailure": "destroy", "ttl": "4h" }
  },
  "status": {
    "members": [
      { "name": "client", "node": "node-a", "instance": "5f0c3e2a-...",
        "instanceName": "sandbox-123-client", "ip": "10.77.0.11", "state": "ready" },
      { "name": "server", "node": "node-b", "instance": "8a7b1d44-...",
        "instanceName": "sandbox-123-server", "ip": "10.77.0.12", "state": "ready" }
    ],
    "networks": [
      { "name": "lab", "vni": 10021, "segments": [
          { "node": "node-a", "bridge": "vxlab10021", "device": "vxlan10021", "state": "ready" },
          { "node": "node-b", "bridge": "vxlab10021", "device": "vxlan10021", "state": "ready" }
      ] }
    ],
    "startedAt": "2026-12-13T13:40:00+08:00",
    "finishedAt": "2026-12-13T13:42:10+08:00"
  },
  "createdAt": "2026-12-13T13:39:50+08:00",
  "updatedAt": "2026-12-13T13:42:10+08:00"
}
```

约定：

- `members[].name` 在环境内唯一（DNS label）；客户机名默认 `<env>-<member>`（可被成员级别名覆盖）。
- `networks[].vni` 由 manager 分配（请求可带 0/空表示自动；显式值仅在范围内且未占用时接受）。
- `links` 是可选的显式拓扑声明；Phase B 起用于校验连通性，Phase C 起用于 provider 建立 peer 关系。未声明时同 `networks[]` 的成员默认互通。
- `placement.mode`：`explicit`（Phase A，单成员，`node` 可空由 manager 选一个可放置节点）、`spread`/`selector`（Phase C）。
- `cleanupPolicy.onFailure`：`destroy`（默认，回收已创建成员/段）或 `keep`（留现场，便于诊断；任务标 `partial`）。
- `state` 是 manager 视角的聚合状态；成员真实状态以节点 `environment`/实例状态为准，存在偏差时以节点事实对账。

### 3.2.1 Phase A 实际记录（2026-12-13 落地）

```jsonc
// GET /api/v1/cluster/environments/sandbox-123（Phase A，manager）
{
  "node": "node-a",                     // manager 放置的节点（成员 node 的镜像）
  "name": "sandbox-123",
  "owner": "alice",
  "template": "ubuntu-24.04",
  "clone": "linked",
  "project": { "url": "git@github.com:acme/repo.git", "ref": "main" },
  "sshKeys": ["ssh-ed25519 AAAA... user@ci"],
  "resources": { "cpu": 2, "mem": 2048 },
  "instance": "5f0c3e2a-...",
  "instanceName": "sandbox-123",
  "managed": true,
  "state": "ready",                     // creating|ready|failed
  "taskId": "ct-8f2c9a1b3d7e5f60",
  "error": "",
  "members": [
    { "name": "sandbox-123", "node": "node-a", "template": "ubuntu-24.04",
      "clone": "linked", "instance": "5f0c3e2a-...", "instanceName": "sandbox-123",
      "owner": "alice", "state": "ready" }
  ],
  "createdAt": "2026-12-13T13:39:50+08:00"
}
```

实现要点（与代码一致）：

- manager 记录 `schema.ClusterEnvironmentRecord`（`{name,owner,state,taskId,error,spec,members,createdAt,updatedAt}`），API 返回时把 `spec`（`schema.Environment`）展平为 `ClusterEnvironment` 并附加 `node/managed/state/taskId/error/members`；`updatedAt` 只在 manager 落盘记录里，不在列表/详情响应中。
- Phase B1 支持 `members[]` 多成员（字段为 `name/node/template/image/clone/resources`），每个成员映射为一个单 VM 节点环境，环境名为 `<环境>-<成员>`（单成员隐式成员仍为环境名）；不传 `members` 时继续用扁平 `template/image/clone` 生成隐式成员。成员名重复/非法返回 422 `invalid_member`，成员指定不同节点返回 422 `unsupported_topology`。
- 成员状态只有 `creating/ready/failed`；manager 记录状态只有 `creating/ready/failed`（`deleting` 为后续阶段预留）。
- 没有 `networks[]`/`links[]`/`cleanupPolicy`/`status` 嵌套；这些是 Phase B/C 的增量字段，Phase A 请求里出现会被忽略。
- `managed:true` 只表示 manager 托管记录；节点本地未托管环境在列表里 `managed:false` 并保留 `node` 字段。

Phase A 的 manager 侧文件：`pkg/schema/cluster_environment.go`、`pkg/service/cluster_environment.go`、`pkg/http/api/cluster_environment.go`；节点侧：`pkg/http/api/node_automation.go`。

### 3.3 成员、网络、链路、放置、清理

| 概念 | 说明 | 阶段 |
| --- | --- | --- |
| member | 一台客户机：模板/镜像 + clone 模式 + 资源 + 网络 + 项目 + SSH key | A（单成员） |
| network | 一个逻辑网段：provider、VNI、prefix、MTU、是否 DHCP；Phase C 起可跨节点 | A 只声明、不建段；B/C 建段 |
| link | 成员间显式连线；默认同网段成员全互通 | B 起 |
| placement | 成员到节点的选择；Phase A 单节点，Phase C 跨节点 | A/C |
| cleanupPolicy | 失败/删除时的回收策略与可选 TTL | A 起 |

### 3.4 向后兼容

- `POST /api/v1/cluster/environments` 不带 `members` 时，按现有单 VM 环境语义解释：使用 `template/image/clone/resources/project/sshKeys` 生成**一个隐式成员**（名字 = 环境名），在 `node` 指定的节点上创建；行为与节点本地 `POST /api/v1/environment` 对齐。
- 现有节点环境（未托管）继续出现在 `GET /api/v1/cluster/environments` 的聚合结果中，`managed:false`，字段与现在一致；manager 只读不劫持。
- `DELETE` 托管环境只删除 manager 账本并转发删除各成员；未托管节点环境仍由节点本地 API 管理。

### 3.5 持久化与对账

| 文件 | 归属 | 内容 | 可重建 | 阶段 |
| --- | --- | --- | --- | --- |
| `cluster/environments.json` | manager | 集群环境记录（owner/state/taskId/spec/members） | 否（需备份） | A 已实现 |
| `cluster/networks.json` | manager | VNI 账本、provider 段状态、peer 列表 | 是（按节点 state 与节点 bridge 对账） | C |
| `cluster/placements.json` | manager | 放置决策/占位（P2 放置账本的一部分） | 是 | C（复用 P2） |
| 节点 `environments.json` / `tasks.json` | 节点 | 实际环境与本地任务（`t-`） | 节点事实源 | 既有 |

对账原则：manager 重启后从 `environments.json` 出发，逐成员向节点 `GET /api/v1/node/automation/environments/{name}` 查询；节点不存在则标 `missing`，节点存在但 manager 无记录的环境保留为未托管项，不自动删除。

## 4. API 契约

### 4.1 命名空间与 scope

| 命名空间 | 侧 | 语义 | scope |
| --- | --- | --- | --- |
| `/api/v1/cluster/templates`、`images`、`secrets` | manager | 目录聚合读取 | `catalog:r` 或集群读权限 |
| `/api/v1/cluster/environments` | manager | 集群环境创建、查询、删除、克隆和续期 | `env:rw` 限本账号，`cluster:r` 读全部，`cluster:rw` 读写全部 |
| `/api/v1/cluster/tasks` | manager | `ct-` 集群任务列表/详情 | `env:rw` 限本账号的环境任务，其他任务需集群读权限 |
| `/api/v1/cluster/events` | manager | SSE 合并事件（P2） | `cluster:r` |
| `/api/v1/node/automation/environments` | 节点 | 节点自动化联邦：创建/查询/删除成员环境 | `node:instances:rw` / `node:instances:r` |
| `/api/v1/node/topology/segments` | 节点 | 未来拓扑段创建/删除/状态（Phase C） | `node:topology:rw` / `node:topology:r` |
| `/api/v1/environment`（节点本地） | 节点 | 既有单 VM 环境 API，行为不变 | `instance:rw` 等既有规则 |

在 PolarStar 上给自动化账号签发 `env-automation`，只展开为 `catalog:r` 和 `env:rw`。同一账号下的令牌共享托管环境，可为需要相互隔离的流水线分配不同账号。节点调用仍由管理面使用独立的节点 service token 完成。

```bash
starctl --url https://polarstar.example.com:10011 token create env-ci --group env-automation --expires 24h
```

### 4.2 manager 集群环境 API

| 方法 | 路径 | 语义 | 关键约束 |
| --- | --- | --- | --- |
| POST | `/api/v1/cluster/environments` | 创建托管环境（单成员/多成员） | **同步校验/放置后**返回 202 `{taskId:"ct-…",name,state:"pending"}`；创建异步执行；manager 账本同名 409 `already_exists`（节点侧同名会让 `ct-` 任务失败并带节点消息）；多成员在 Phase B1 必须共享一个节点（否则 422 `unsupported_topology`） |
| GET | `/api/v1/cluster/environments` | 聚合列表：托管环境 + 节点本地未托管环境 | 复用聚合读参数（`nodes`/`node`、`label`、`state`、`tenant`、`sort`、`limit`、`offset`、`partial`、`fresh`、`timeoutMs`）；托管记录 `managed:true`，同名节点本地项被隐藏 |
| GET | `/api/v1/cluster/environments/{name}` | 托管环境详情（成员/状态/任务） | 只查 manager 账本；未托管（仅节点本地）返回 404 `not_found` |
| GET | `/api/v1/cluster/environments/{name}/log` | 读取成员的 bootstrap 日志 | 多成员必填 `?member=<成员名>`，返回 `bootstrap`、`log`、`checkedAt` 和可选的 `truncated`。未开始时为 `pending`，不返回完整串口日志 |
| DELETE | `/api/v1/cluster/environments/{name}` | 删除托管环境并回收成员 | 创建中返回 409 `environment_busy`；先调节点 automation 删除成员（节点 404 容忍），再删 manager 记录 |
| POST | `/api/v1/cluster/environments/{name}/clone` | 克隆已托管环境 | 202 + `ct-`；`{name}` 必填；沿用源环境的节点/模板/项目/SSH key；同名 409 |
| GET | `/api/v1/cluster/tasks`、`/api/v1/cluster/tasks/{ct-id}` | 集群任务列表/详情 | 只返回 `ct-` 任务；非管理员只能看自己的任务；`t-` 或不存在 404 |

Phase A **没有** `POST /cluster/environments/preflight`（仓库预检由节点创建时执行）；`cleanupPolicy`、`networks/links` 与多成员拓扑是 Phase B/C 的增量。

创建请求（Phase A，扁平；`members` 可省略，出现时只允许 1 个）：

```jsonc
// POST /api/v1/cluster/environments
{
  "name": "sandbox-123",
  "node": "node-a",                       // 可空：manager 做简单放置
  "template": "ubuntu-24.04",             // template 与 image 二选一
  "clone": "linked",                      // linked（默认）| full
  "project": { "url": "git@github.com:acme/repo.git", "ref": "main", "path": "/home/ubuntu/repo" },
  "sshKeys": ["ssh-ed25519 AAAA... user@ci"],
  "resources": { "cpu": 2, "mem": 2048 }
}
```

Phase A 响应：

```jsonc
// 202 Accepted
{ "taskId": "ct-8f2c9a1b3d7e5f60", "name": "sandbox-123", "state": "pending" }
```

Phase A 行为细节（与代码一致）：

1. **同步拒绝**：`name` 非法 400 `invalid_name`；`clone` 非 linked/full 422 `invalid_clone`；缺 template/image 422 `invalid_template`；缺 `project.url` 422 `invalid_project`；显式 `node` 不存在 404 `node_not_found`；显式 node 为 disabled/quarantined/legacy 409 `node_not_placeable`；没有可放置节点 422 `unsatisfiable_constraints`。这些错误不创建 `ct-` 任务。
2. **简单放置**：显式 `node` 优先；否则在 ready（排除 disabled/quarantined/legacy/unreachable）节点里优先选 facts `include=catalog` 命中的节点，否则退回第一个 ready 候选——模板/镜像缺失由节点创建时精确报错，而不是 manager 预检拦截。
3. **异步创建**：`ct-` 任务 stage 只有 `create` → `done`（progress 按成员数递增到 100），manager 逐个成员调节点 `POST /api/v1/node/automation/environments`（每个成员 15 分钟 deadline）；成功回填成员 `instance/instanceName/state=ready`，成员失败时清理已创建成员并把记录和成员标 `failed`，节点错误码写入任务。
4. **删除**：不排队；创建中 409；节点删除失败直接返回（节点 404 视为已不存在），成功才删 manager 记录。
5. **Phase B1 尚未支持的能力**：`Idempotency-Key`、`cleanupPolicy`（当前固定清理已创建成员）、跨节点成员、`networks[]`/`links[]`、拓扑段、VNI/IPAM、集群事件（P2）。

成员名与客户机名：隐式成员名 = 环境名；多成员时节点环境/客户机名 = `<环境>-<成员>`；环境/成员名复用 `service.ValidCatalogName` 规则，禁止路径分隔符与保留名。

### 4.3 集群任务与事件

- Phase A 的 `ct-` 任务就是 manager `pkg/task` 的任务，只是 ID 前缀由 `t-` 变为 `ct-`（`task.CreatePrefix("ct-", …)`）。响应字段为现有任务形状：`{id,op,target,user,state,stage,progress,error,errorCode,items,createdAt,startedAt,finishedAt}`，**没有** `node`/`members[]` 字段；成员信息在环境记录里。
- 任务列表/详情只过滤 `ct-` 前缀：`GET /api/v1/cluster/tasks`、`GET /api/v1/cluster/tasks/{ct-id}`；非管理员只能看到自己的任务，`t-`/不存在返回 404。CLI 没有单独的 `cluster tasks` 子命令，`cluster environment create/clone` 会打印 `ct-`，可用 curl 查询任务进度。
- Phase A 的任务 stage 只有 `create`（进行中）与 `done`；错误码取节点错误映射（`node_auth`/`node_unavailable`/`node_timeout`/`node_error`/`capability_missing` 等）。
- 节点同步创建时，manager 的 `ct-` 任务完成表示客户机已创建。继续查询成员的 `/log`，以 `bootstrap.state` 的 `done` 或 `failed` 判断引导结果。PolarStar 使用已登记的节点凭据按 UUID 核对客户机并读取 `/api/v1/instance/{uuid}/logs/bootstrap`。节点凭据须能读取该实例和日志。
- `env:rw` 支持[本账号成员客户机读写](api-permissions.md#54-聚合读与-typed-写)。读取 SSH 连接信息不授予 WebSSH 或通用代理权限。
- `GET /api/v1/cluster/events`（P2）把各节点 SSE 按 `ce-<seq>` 合并；Phase A 只轮询任务/环境详情，不依赖集群事件。

### 4.4 节点自动化联邦 API（Phase A）

| 方法 | 路径 | scope | 语义 |
| --- | --- | --- | --- |
| POST | `/api/v1/node/automation/environments` | `node:instances:rw` | 同步创建成员环境；body 为 `schema.Environment`（owner 由 manager 指定，缺省 `cluster`）；201 `{environment,ssh}`；同名 409 `already_exists` |
| GET | `/api/v1/node/automation/environments/{name}` | `node:instances:r` | 查询成员环境 + 实时 SSH/实例状态；404 `not_found` |
| DELETE | `/api/v1/node/automation/environments/{name}` | `node:instances:rw` | 回收成员环境；200 `{"message":"deleted"}`；404 `not_found` |

- 节点侧复用 `createProjectEnvironment`/`deleteEnvironmentResources` 的内部逻辑，不经过用户会话与 `instance:rw` 判定；节点 scope 即授权。
- owner 由 manager 放在 body 的 `owner` 字段；空值回退为 `cluster`。Phase A 的 manager→节点调用走通用 HTTP 客户端，**尚未**附加 `X-LightStar-Cluster-Environment` 或透传 `X-LightStar-Request-Id` 到节点审计；Phase B 补齐两端 requestId 对账（manager 侧已有 requestId 审计）。

### 4.5 未来拓扑段 API（Phase C）

```text
POST   /api/v1/node/topology/segments            {vni, name, prefix, mtu, peers:[{node,address}]}
GET    /api/v1/node/topology/segments/{vni}
DELETE /api/v1/node/topology/segments/{vni}
```

- 节点只接收 manager service token；payload 经严格校验（VNI 范围、名字、peer allowlist）。
- 节点用现有 Linux bridge + VXLAN 能力落地：每环境一条 bridge、每 peer 一个 `vxlan<vni>` 成员；期望状态进 `hoststate.json`，重启后恢复。

### 4.6 错误码（增量）

Phase A 已实现（manager / 节点）：

| code | HTTP | 侧 | 含义 |
| --- | --- | --- | --- |
| `invalid_body` | 400 | manager/节点 | JSON 解析失败 |
| `invalid_name` | 400 | manager/节点 | 环境名非法 |
| `already_exists` | 409 | manager/节点 | 环境名已存在（manager 账本或节点环境） |
| `unsupported_topology` | 422 | manager | Phase B1 多成员必须共享同一个节点 |
| `invalid_clone` / `invalid_template` / `invalid_project` | 422 | manager/节点 | 与节点本地环境 API 同语义 |
| `node_not_found` | 404 | manager | 显式指定的节点未登记 |
| `node_not_placeable` | 409 | manager | 显式 node 为 disabled/quarantined/legacy |
| `unsatisfiable_constraints` | 422 | manager | 没有可放置的 ready 节点 |
| `environment_busy` | 409 | manager | 创建中删除（`state=creating/deleting`） |
| `environment_store` | 500 | manager | manager 账本读写失败 |
| `not_found` | 404 | manager/节点 | 托管记录/节点环境不存在 |
| `forbidden` | 403 | manager | 任务/环境不属于当前用户（非管理员） |

Phase B/C 目标新增：`invalid_member`（成员声明非法）、`invalid_topology`（links/网络/放置声明非法）、`node_catalog_missing`（目标节点缺模板/镜像/密钥 + `details[]`）、`placement_unsatisfiable`、`vni_exhausted`、`segment_failed`、`cleanup_failed`、`not_managed`。

兼容与现状：节点侧校验错误（`invalid_template`/`invalid_project`/`invalid_auth`/`project_unreachable` 等）目前由 manager 的通用节点调用错误映射收口为 `node_error`（HTTP 422 保留在 message 原文中），Phase B 再做结构化透传。`Idempotency-Key` 在 Phase A 未接入，同键重复请求按同名/重试规则处理。

## 5. 编排流程

### 5.1 阶段

Phase A 已实现（manager 侧同步 + 一个异步阶段）：

```text
POST /api/v1/cluster/environments
  │
  ├─ 1. validate     同步：名字/clone/模板/项目/节点校验；失败直接 4xx，不建 ct-
  ├─ 2. placement    同步：显式 node 优先；否则选 ready 且 facts catalog 命中的节点，退化到第一个 ready
  ├─ 3. record       同步：写 manager 账本（state=creating）+ 创建 ct- 任务（stage=create）
  ├─ 4. members      异步：POST /api/v1/node/automation/environments（单成员，节点同步创建客户机）
  └─ 5. done/failed  异步：回填成员/记录状态；任务 done（progress=100）或 failed（错误码 + 节点错误消息）
```

Phase B/C 目标流程（增量）：

```text
POST /cluster/environments（多成员/拓扑 spec）
  ├─ validate + preflight（目录/密钥/容量）
  ├─ placement（跨节点 node→member 映射）
  ├─ network（VNI/IPAM 分配 + 逐节点 EnsureSegment）
  ├─ members（逐成员 create，节点异步任务 t-）
  ├─ wait（轮询到 ready；记录 IP/SSH）
  └─ done（可选清理/对账）
```

阶段与任务字段对应（Phase A 实际）：任务 stage 只有 `create`/`done`，progress 0/100；目标阶段扩展为 `validate|preflight|placement|network|members|wait|done|cleanup`。

### 5.2 失败语义与补偿

Phase A 实际：

| 失败点 | 行为 |
| --- | --- |
| 同步校验/放置 | 直接 4xx（400/404/409/422），不创建 `ct-`、无副作用 |
| 节点创建失败 | manager 记录与成员标 `failed`，`ct-` 任务 `failed` + 错误码/消息；**不自动清理**（节点侧 `createProjectEnvironment` 自己的失败路径负责其已建资源；`cleanupPolicy` 尚未实现） |
| 节点超时/失联 | manager→节点调用失败 → 记录 `failed`；不做跨节点重放（Phase A 本来只有一个节点） |
| 删除失败 | 节点删除调用失败直接返回错误，manager 记录保留（可重试）；节点 404 视为已不存在 |

Phase B/C 目标补偿：

| 失败点 | 行为 |
| --- | --- |
| 成员部分创建 | 按 `cleanupPolicy.onFailure` 回收已建成员与段：`destroy` 全部回滚；`keep` 保留并标 `partial` |
| 等待超时/节点失联 | 成员标 `unknown`（不假设失败），环境 `partial`；不自动跨节点重放 |
| 删除时回收失败 | 环境 `partial` + `cleanup_failed`，成员保留在现场，需人工重试 |

**不变量**：任何时刻不出现「manager 认为已删除、节点仍在运行」而无人知晓的状态——后续阶段用对账把差异标 `partial`/`unknown` 并写入审计。

### 5.3 幂等与并发

- Phase A 未接入 `Idempotency-Key`；同名环境在 manager 账本与节点侧都以名称唯一约束兜底（manager 返回 409 `already_exists`）。
- 同一环境名由 manager 记录状态保护：创建中删除返回 409 `environment_busy`（`deleting` 状态预留给后续异步删除）；重复 create 由 `already_exists` 拒绝。
- Phase A 只有一个 manager 进程写账本；P2 的 `managerEpoch` fencing 与幂等键在后续阶段补齐。

## 6. 网络提供者（NetworkProvider）

### 6.1 接口

```go
// manager 侧抽象；provider 只通过节点公开 API 落地，不碰 libvirt。
type NetworkProvider interface {
    // EnsureSegment 在一个或多个节点上创建/更新段（bridge + VXLAN peer）。
    EnsureSegment(ctx context.Context, spec NetworkSpec, nodes []string) ([]SegmentStatus, error)
    // DeleteSegment 删除段并回收 VNI。
    DeleteSegment(ctx context.Context, spec NetworkSpec, nodes []string) error
    // Status 查询每节点段状态。
    Status(ctx context.Context, spec NetworkSpec, nodes []string) ([]SegmentStatus, error)
}
```

`NetworkSpec`：`name/vni/prefix/mtu/dhcp/peers[]`；`SegmentStatus`：`{node,bridge,device,vni,state,error}`。provider 由 manager 装配（配置项 `-cluster:network-provider=vxlan-mesh|openlan`），节点的网络落地能力通过 `/api/v1/node/topology/segments`（Phase C）或既有 bridge API 调用。

### 6.2 vxlan-mesh（默认，Phase C）

- **VNI**：manager 账本 `networks.json` 分配，默认范围 `10000–16383`（可配），删除环境后回收；显式请求需在范围内且未占用。
- **每节点**：建一条环境专用 bridge（`vxlab<vni>`），加入一个 `vxlan<vni>` 设备；单播全互联：对该环境参与的每个对端节点建一个 VXLAN 成员（`Remote=<peer underlay IP>`、`Local=<本节点 underlay IP>`、`Port=4789`）。
- **underlay 地址**：来自节点 facts 的 `network` 块（`nics[].name/mac/mtu/linkUp/driver`）与节点注册信息/运维配置；默认取第一个 `linkUp` 物理网卡地址，可在环境 spec 中显式指定 `underlay`。
- **MTU**：默认 `underlay MTU − 50`（通常 1450），可在 `networks[].mtu` 覆盖；不一致时拒绝创建并报 `invalid_topology`。
- **IPAM**：manager 在 `prefix` 内为每个成员分配静态地址（跳过网络/广播/网关保留位），通过成员环境创建请求的 cloud-init 网络配置下发；**不使用跨节点 DHCP**（DHCP 只可能发生在单节点内部 NAT 网络）。
- **连通性**：VXLAN 单播全互联 + bridge 学习；不引入 BGP/EVPN/控制器。节点间只要求 UDP 4789 可达。
- **状态与对账**：段期望状态写入节点 `hoststate.json` 以便重启恢复；manager 以节点 `GET /topology/segments/{vni}` 对账。
- **安全**：仅 manager 注册的节点可作为 peer（allowlist）；节点拒绝未知 peer/VNI；VNI 与名字校验（见 §9）。

### 6.3 OpenLAN（后续，Phase D）

- 实验室已有 OpenLAN 环境，但仓库当前没有 OpenLAN 集成代码；Phase D 以 `NetworkProvider` 插件接入（`openlan`）。
- 预期能力：由 OpenLAN 提供受控 L2/L3 连接与地址管理，LightStar 侧只创建成员网卡并挂到 OpenLAN 提供的接口/网段；provider 负责与 OpenLAN 控制器交互。
- 约束：不把 OpenLAN 变成 manager 的强制依赖；默认 provider 仍是 `vxlan-mesh`，OpenLAN 为可选配置。

### 6.4 provider 选择

| provider | 状态 | 适用 |
| --- | --- | --- |
| `none` | Phase A 实际（无网络编排）；Phase B 可保留 | 单节点、无跨节点网络：成员只用节点本地 NAT/bridge |
| `vxlan-mesh` | Phase C 实现 | 多数测试拓扑：受控 L2、静态 IP、跨 2–N 节点 |
| `openlan` | Phase D | 实验室已有 OpenLAN 环境、需要与既有网络对接 |

## 7. 集群任务与事件

Phase A 已实现：

- **`ct-` 任务**：manager 的 `pkg/task` 任务，ID 前缀由 `t-` 改为 `ct-`（`task.CreatePrefix`）；字段就是现有 `Task`：`{id,op,target,user,state,stage,progress,error,errorCode,items,createdAt,startedAt,finishedAt}`，没有额外的 `node/members/environment` 字段。
- **阶段**：只有 `create`（进行中）与 `done`；`progress` 0 → 100。失败时 `state=failed` 并写 `errorCode/error`（节点错误映射）。
- **持久化**：manager 的 `tasks.json`（`cmd/polarstar` 启动时 `task.Init`），与节点 `tasks.json` 分离；任务列表/详情只暴露 `ct-` 前缀，非管理员只看到自己的任务。
- **子任务**：Phase A 节点侧同步创建，**没有**节点 `t-` 子任务，`members[]` 也不带 `taskId`；环境记录里的成员状态（`creating/ready/failed`）就是进度来源。
- **事件**：Phase A 没有单独的集群事件流（manager 任务状态变化不发布会话事件）；消费方轮询 `/api/v1/cluster/tasks/{ct-id}` 或环境详情。

Phase B/C 目标：

- **字段扩展**：`ct-` 增加 `node`/`members[]`（`{name,node,taskId,state,error}`）/`environment`，形成集群任务索引（不再只是 manager 进程任务）。
- **阶段加权**：validate 5/preflight 15/placement 20/network 30/members 60/wait 90/done 100。
- **子任务**：每个成员创建在节点产生 `t-` 任务，`ct-` 的 `members[].taskId` 记录它，任务详情可展开。
- **事件**：`/api/v1/cluster/events` 合并节点 SSE（`instance.ready`、`task.finished`、`environment.*`），按 `ce-<seq>` 排序，节点水位对账；AITD 消费方订阅集群事件 + 轮询环境详情，不直接依赖单节点事件流。
- **与 P2 的关系**：P2 的「集群任务/事件」把 Phase A 的 manager 任务升级为集群级索引（与节点任务对账、事件合并）；Phase A 不等待 P2。

## 8. 目录、镜像与密钥约束

| 约束 | 现状 | Phase A 实际 | Phase B/C/D 目标 |
| --- | --- | --- | --- |
| 模板/镜像 | 节点本地；manager 只有名字聚合 | manager 简单放置时按 `facts?include=catalog` **尽力匹配**；未命中则回退第一个 ready 节点，由节点创建时精确报错（当前 manager 把它映射为 `node_error`，message 保留节点原文） | 创建前正式预检 → `node_catalog_missing` + `details[]`，不自动复制 |
| 部署密钥 secret | 节点本地；manager 只知名字 | `project.auth.secretRef` 必须在目标节点存在；缺失时节点返回 `invalid_auth`（经 `node_error` 透出）。manager 不保存私钥 | 同上 + 结构化错误透传；Phase D 可选密钥分发 |
| 密钥分发 | 无 | 未实现 | Phase D（或 C 后期）：manager 生成/推送 deploy key 到目标节点（新增节点 federation secret 端点，最小 scope `node:catalog:rw`），或使用外部密钥管理 |
| 共享 datastore | 已有 NFS/目录 datastore | 可让多节点看到同一镜像/模板；manager 尚未记录 datastore 亲和 | Phase C 起在 placement 中记录 datastore 亲和，作为镜像同步的过渡方案 |
| 镜像同步/预热 | 无 | 未实现 | Phase D 可选：创建前把镜像复制到目标节点 datastore，失败回退为显式预置 |

规则：目录/密钥**不做隐式复制**（放置时不会为创建环境自动搬镜像/密钥）。Phase A 的目录检查是**尽力而为**（选节点时优先命中 catalog，但最终以节点创建结果为准）；Phase B/C 收敛为「预检失败得早、错误可读」，任务错误里带 `node` 与缺失资源名，便于运维预置。

显式复制由 **Catalog 分发**提供（2026-12-13 的 catalog sync，接口已更名为 `POST /api/v1/cluster/catalog/copy`）：把 deploy key / image / template 从一个 node 复制到另一个 node，只补缺、不覆盖、幂等，作为「节点目录/密钥不一致」的运维手段；它不改变放置逻辑，也不做后台自动同步。需要源与目标节点都运行含该能力的版本（旧节点逐项返回 `capability_missing`）。

## 9. 安全与审计

Phase A 实际：

- **scope**：manager 环境 API 接受 `env:rw` 或相应的集群读写权限（见第 4.1 节），guest 密码会话只读；节点 automation 联邦用 `node:instances:r/rw` 节点 service token（`nodeScopeAllowed`，管理员会话也放行）。**不**把 `cluster:*` 下发给节点。
- **归属**：`owner` 由 manager 写入成员环境；manager 列表/删除接口当前对所有 manager 管理员开放（不按 owner 隐藏，与 P1 集群页一致）。节点侧环境归属仍按 owner 与实例标签判定。
- **审计**：manager 的集群 API 走统一审计中间件（`X-LightStar-Request-Id`、node）；节点 automation 调用由节点 API 审计记录 token/动作/结果。Phase A 尚未把 requestId 透传到节点 automation 调用，两端 requestId 对账是 Phase B 目标。
- **无 libvirt 越权**：manager 不直连节点 libvirt、不进入数据面；成员创建全部经节点公开 API。
- **生命周期**：Phase A 显式 `node` 为 disabled/quarantined/legacy 时返回 409 `node_not_placeable`；未显式指定时简单放置已排除这些节点与 `unreachable`。`maintenance` 节点目前未单独拦截（节点侧写策略会拒绝），Phase B 把放置过滤接到 lifecycle 状态。
- **删除**：先删除节点成员，再移除管理面记录。创建失败后再次清理时，只删除已确认实例 ID 且归属一致的成员。未收到实例 ID 的成员需在节点上核实，避免误删同名资源。

Phase B/C 目标：

- **节点网络端点专属**：`/api/v1/node/topology/*` 只接受 manager 注册的 service token，拒绝用户会话/用户 token；请求体校验 VNI 范围、名字（DNS label）、peer allowlist（只允许已注册节点 + 其 underlay 地址）、MTU 一致性。
- **VNI/命名**：VNI 由 manager 账本分配，显式值需在保留范围内且未占用；环境/成员/网络名禁止 `..`、`/`、控制字符；客户机名受节点本地名称规则约束。
- **归属与标签**：成员带 `lightstar.io/environment=<env>`、`lightstar.io/cluster-env=<env>`、`lightstar.io/cluster-member=<member>` 标签；manager 按 owner 过滤/授权；删除/回收只允许 owner 或 admin（与节点本地规则一致）。
- **审计**：manager 记录 `requestId`、`node`、环境/成员、阶段、结果；节点记录收到的 automation 请求（token 名、requestId、动作、结果）。两端按 `requestId` 对账；任务/事件/日志不记录 secret 私钥或明文凭据。
- **生命周期**：`draining` 节点不接受新放置；`maintenance`/`quarantined` 节点拒绝成员创建，既有成员保留并显式报错。
- **失败留现场**：`cleanupPolicy=keep` 时保留成员与段便于取证；`destroy` 回收后必须能在节点侧确认无残留（对账）。

## 10. UI、CLI 与 AITD 映射

### 10.1 PolarStar Dashboard

- **Phase A 已实现**：Environments 页面 = 集群环境入口：列表（托管 + 节点本地未托管，托管行显示 state/task 并链接详情）、Create 弹窗（名字/节点/模板/clone/project URL/ref/path/postCreate/deploy key/SSH key）、详情页（状态、`ct-` 任务与 stage/progress、成员表、客户机链接、错误、Delete 并处理创建中 409）；节点下拉只列 ready 节点，模板下拉按所选节点过滤。
- Phase A 未做：UI 上的 clone 按钮（API/CLI 已支持）、拓扑只读视图、拓扑编辑器。
- Phase B：详情页增加成员/网络拓扑只读视图。
- Phase C：拓扑编辑器（成员拖放、网络/链路、IPAM 预览、放置建议），提交后仍是 `ct-` 任务。
- Phase D：provider 选择（vxlan-mesh/openlan）、镜像/密钥预置向导。

### 10.2 CLI（Phase A）

```bash
# 创建托管环境：manager 放置（--node 省略）或指定节点；立即返回 ct- 任务
starctl --url https://<manager>:10011 cluster environment create --name sandbox-123 \
  --project-url git@github.com:acme/repo.git --template ubuntu-24.04 \
  [--node node-a] [--clone linked|full] [--image <img>] \
  [--project-ref main] [--project-path /home/ubuntu/repo] [--post-create '<cmd>'] \
  [--secret deploy-key-ai] [--ssh-key ~/.ssh/id_ed25519.pub] [--cpu 2] [--mem 2048]

starctl --url https://<manager>:10011 cluster environment list [--node <name>] [--limit N] [--offset N]
starctl --url https://<manager>:10011 cluster environment show sandbox-123
starctl --url https://<manager>:10011 cluster environment delete sandbox-123
starctl --url https://<manager>:10011 cluster environment clone sandbox-123 --name sandbox-124
```

- `create`/`clone` 打印 `ct-` 任务 ID 与 `state`；`--json` 输出原始 202/错误响应。查看任务进度用 `curl -H "Authorization: Bearer $TOKEN" https://<manager>:10011/api/v1/cluster/tasks/<ct-id>`（CLI 暂无 `cluster tasks` 子命令）。
- `--ssh-key` 可重复，值可以是公钥本身或公钥文件路径；`--secret` 对应节点上已存在的 deploy key（`project.auth.secretRef`）。
- **注意命令区分**：`cluster environments`（复数，无子命令）是旧的**节点本地环境聚合只读列表**；`cluster environment <action>`（单数）是 Phase A 的**托管集群环境** CRUD。
- CLI 只调用 manager 10011，不直连节点。

### 10.3 AITD / Guard 映射

| 层 | 现状 | 多节点后的角色 |
| --- | --- | --- |
| AITD Guard | 唯一持有 `instance:rw` 的写入口 | 仍持有 run 级写凭据；使用 PolarStar `env-automation` token 创建/删除集群环境视为一次受控行动（工具集登记、幂等、事务补偿由 AITD 记录） |
| PolarStar 自动化控制面 | Phase A 已实现（单成员） | 执行「集群环境 → 成员客户机」的编排；不绕过节点本地 Guard/授权；Phase C 起支持跨节点拓扑 |
| 节点 Automation Center | 本地执行器 | 只执行 manager 下发的成员创建/回收；节点本地策略仍生效 |
| Facts Sidecar | 每节点只读 | P2 起可订阅 `/api/v1/cluster/events` + 轮询 `/cluster/environments/{name}`，不直连节点写 |
| 证据 | 节点 bundle | 成员级 bundle 仍由节点产生；集群级证据聚合属 P2/P3 |

硬边界：AITD 的写行动仍只能经 Guard；Guard 的 PolarStar 凭据只用于环境编排（`env-automation`），不得持有节点 libvirt 凭据。节点本地 Guard 仍是该节点唯一写入口，manager 的 service token 只做节点自动化联邦（P2 的身份断言/授权快照落地后进一步收敛）。

## 11. 阶段 A–D

| 阶段 | 主题 | 交付物 | 验收 | 回滚 |
| --- | --- | --- | --- | --- |
| **A（已实现，2026-12-13）** | 集群环境 CRUD（单成员） | manager 环境账本（`cluster/environments.json`）+ `POST/GET/DELETE/clone /api/v1/cluster/environments` + `ct-` 任务（`/cluster/tasks`）+ 节点 `/api/v1/node/automation/environments` + PolarStar Environments 页（create/list/detail/delete + 任务轮询）+ `starctl cluster environment create/list/show/delete/clone` | 单成员环境创建到 `ready`；`ct-` 任务 `create`→`done` 可见；list 合并托管/未托管且隐藏同名节点本地项；delete/clone 正常；显式节点 disabled/quarantined/legacy 返回 409 `node_not_placeable`；缺模板/密钥由节点报错（manager 收口为 `node_error` 原文）；既有节点本地环境 API 不变 | 删除 `cluster/environments.json` 与托管记录；用节点 automation DELETE 或节点本地 API 回收成员；用户仍可用节点本地环境 |
| **B1（已实现，2026-12-16）** | 单节点多 VM（无自定义网络） | `members[]` 多成员创建/删除/克隆、顺序节点创建与失败清理、PolarStar 创建弹窗成员行 | 单节点上 2–N 成员创建到 `ready`；失败清理已创建成员；删除无残留；详情显示成员 | 删除环境；回到单成员 |
| **B2（未开始）** | 单节点拓扑网络 | `networks[]`/`links[]` + 节点内网络编排 + 静态 IPAM + 连通性校验 | 成员按声明建网络并互通；拓扑详情显示成员/网络 | provider=none；回到 B1 |
| **C（未开始）** | 跨节点 VXLAN 放置 | 跨节点 placement + vxlan-mesh provider + `/node/topology/segments` + 集群事件聚合 | 2+ 节点拓扑创建成功，成员跨节点互通（ping/SSH）；节点失联时 `partial`/`unknown` 正确、隐藏残留可对账；drain 节点不参与放置 | 删除环境回收段/VNI；provider 切回 `none`；manager 环境账本可手工清理 |
| **D（未开始）** | OpenLAN/provider 插件与 HA | `openlan` provider、镜像/密钥预置、集群事件/任务持久化增强、多 manager/HA 与拓扑对账 | OpenLAN 拓扑创建/回收；provider 插件可配置切换；HA 切换后环境账本无重复/无丢失；SLO/演练达到多节点设计 P3 要求 | 关闭 provider/副本，退回 vxlan-mesh + 单 manager；删除 provider 段 |

**Phase A 的已知边界**（不要写进发布说明的能力）：只有单成员；无拓扑/网络段/VNI/IPAM；placement 是「显式节点或第一个 ready」的简化版（无容量打分/admission）；节点创建同步、无节点子任务；无 `cleanupPolicy`/自动补偿；无 `Idempotency-Key`；无集群事件；clone 仅 API/CLI（UI 未接线）。

**依赖**：A 依赖 P1（service token、通用代理、facts catalog）；B 依赖 A；C 依赖 B + P2 的放置/集群任务事件；D 依赖 C 与多节点设计 P3（HA/mTLS）。**阶段边界**：Phase A 不承诺跨节点网络；跨节点拓扑是 Phase C；不要把 Phase C 的验收写进 Phase A 的文档/发布说明。

## 12. 风险与开放问题

| # | 风险/问题 | 处理 |
| --- | --- | --- |
| R1 | 节点目录/密钥不一致导致创建失败 | Phase A 选节点时尽力匹配 facts catalog，精确错误由节点返回（manager 目前收口为 `node_error`）；Phase B 收敛为 `node_catalog_missing.details[]` 预检 |
| R2 | VXLAN 依赖节点间 UDP 4789 与 underlay 路由 | 部署前网络预检（`/cluster/environments/preflight` 扩展或运维脚本）；失败提前报错 |
| R3 | manager 重启后任务/环境状态漂移 | Phase A 启动时把 `creating/deleting` 记录标 `failed`（已实现）；集群任务表仍用 manager `tasks.json`（重启时 running→failed 由 task.Init 处理）；完整对账在 B/C |
| R4 | 部分创建后清理失败 | Phase A 无自动补偿：失败只标记录/任务 `failed`；`cleanupPolicy` + `partial`/`cleanup_failed` + 对账在 B/C |
| R5 | VNI 冲突/耗尽 | manager 账本 + 范围校验 + `vni_exhausted`；删除回收；与节点既有 VXLAN 设备冲突时拒绝 |
| R6 | MTU/underlay 选错 | 从 facts 推导 + 显式覆盖；创建前一致性校验 |
| R7 | secret 在多节点复制带来泄露面 | 默认要求节点已有 secret；分发能力放 Phase D 并审计/轮换；manager 不存私钥 |
| R8 | 多成员 IPAM 冲突 | manager 按 prefix 记账分配；成员创建前检查节点内地址占用 |
| R9 | 拓扑规模/节点数上限 | Phase C 限制单环境成员数与参与节点数（配置项），超出 422 |
| R10 | AITD/Guard 与 manager 双写边界 | Guard 仍唯一写入口；manager 只接受环境编排；P2 断言/授权快照进一步收敛 |

**开放问题**：

1. 环境删除的 `force` 语义与「创建中」的取消（是否支持 cancel `ct-` 任务）。
2. 拓扑段默认 MTU/underlay 选择是否需要管理面显式配置（多网卡节点）。
3. 共享 datastore 是否能承担 Phase C 的镜像一致性，还是必须 Phase D 做镜像同步。
4. OpenLAN provider 的接口边界：由 OpenLAN 管地址还是 LightStar IPAM 管地址。
5. 集群事件是否要对 AITD 暴露「成员级」事件，还是只暴露环境级聚合事件。
6. 多 manager/HA 下 VNI 账本与 `ct-` 任务的 fencing 细节（P3）。

## 13. 与现有文档和代码的关系

- 多节点总体设计（节点模型/身份/放置/任务/事件）：[multi-node-management.md](multi-node-management.md)；本文是其「自动化拓扑环境」议题的展开，Phase A 落在其 P1 之后、P2 之前。
- MVP 与部署：[multi-node-mvp.md](multi-node-mvp.md) §11 记录 Phase A 的落地状态。
- 产品路线图：本文补足 M13（Sandbox API / 多 VM 拓扑）的多节点实现路径，见 [product-roadmap.md](product-roadmap.md) §4。
- 节点本地环境 API 与 Automation Center：[automation.md](automation.md)；本文不改变其语义。
- AITD 边界：[ai-native-test-delivery.md](ai-native-test-delivery.md)；Guard 仍是每节点/每 run 的唯一写入口，manager 只做环境编排。
- 代码落点（Phase A 已实现）：`pkg/http/api/cluster_environment.go`、`pkg/service/cluster_environment.go`、`pkg/schema/cluster_environment.go`、`pkg/http/api/node_automation.go`、`cmd/starctl/cluster.go`、`pkg/http/static/js/container/polarstar-environments.js`、`pkg/http/static/js/api/clusterapi.js`；改动的既有文件：`pkg/http/api/v1_environment.go`（抽取 manager 创建路径）、`pkg/http/api/cluster.go`（路由与列表合并）、`pkg/task/task.go`（`CreatePrefix`/`ct-`）、`pkg/service/service.go`（账本加载）、`cmd/starctl/main.go`（命令帮助）。
- Phase B/C 落点：`pkg/network/node_bridge.go`（VXLAN 成员能力）、新增 `pkg/service/cluster_topology.go` 与节点 `/api/v1/node/topology/*` handler。
