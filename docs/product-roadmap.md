# LightStar 产品路线图：自动化测试优先

> 状态：草案 v0.13（2026-12-13，按代码校正实现状态）
> 性质：产品方向与能力规划，不含实现代码
> 前置阅读：[Dashboard 指南](dashboard.zh-CN.md)、[starctl CLI 指南](cli.md)、[E2E 场景](../tests/README.zh-CN.md)、[容器与迁移指南](../docker/README.zh-CN.md)
> 语言：本文档仅有简体中文版本；API 路径、字段与代码标识保持英文，正文为中文。

---

<!-- TOC -->
## 目录

- [TL;DR（一页纸）](#tldr一页纸)
- [1. 定位与目标用户](#1-定位与目标用户)
  - [1.1 一句话定位](#11-一句话定位)
  - [1.2 目标用户与场景](#12-目标用户与场景)
  - [1.3 产品原则](#13-产品原则)
- [2. 现状能力盘点（可复用的家底）](#2-现状能力盘点可复用的家底)
  - [2.1 两块"半成品"（投入产出比最高）](#21-两块半成品投入产出比最高)
  - [2.2 已确认的关键约束](#22-已确认的关键约束)
- [3. 缺口分析（自动化测试视角）](#3-缺口分析自动化测试视角)
- [4. 产品能力地图](#4-产品能力地图)
- [5. Phase 1 MVP：CI 可用的最短闭环](#5-phase-1-mvpci-可用的最短闭环)
  - [5.1 目标与 Definition of Done](#51-目标与-definition-of-done)
  - [5.2 范围（In / Out）](#52-范围in--out)
  - [5.3 能力详设](#53-能力详设)
  - [5.4 API 契约摘要](#54-api-契约摘要)
  - [5.5 数据模型变更](#55-数据模型变更)
  - [5.6 代码落点（实现时按此拆任务）](#56-代码落点实现时按此拆任务)
  - [5.7 实施计划（里程碑）](#57-实施计划里程碑)
  - [5.8 风险与开放问题](#58-风险与开放问题)
  - [5.9 需求走查：项目 + 镜像 + SSH pub-key → 远程 SSH](#59-需求走查项目--镜像--ssh-pub-key--远程-ssh)
  - [5.10 实现状态（v0.13）](#510-实现状态v013)
- [6. Phase 2 / Phase 3 预览](#6-phase-2--phase-3-预览)
  - [Phase 2：多租户、网络与生态（约 4–6 周）](#phase-2多租户网络与生态约-46-周)
  - [Phase 3：开发工作站体验（约 4–6 周）](#phase-3开发工作站体验约-46-周)
- [7. 附录](#7-附录)
  - [A. 目标 CI 使用流程（Phase 1 验收脚本形态）](#a-目标-ci-使用流程phase-1-验收脚本形态)
  - [B. 任务与事件 schema](#b-任务与事件-schema)
  - [C. 标签与 TTL 约定](#c-标签与-ttl-约定)
  - [D. 安全与审计](#d-安全与审计)
  - [E. 兼容与迁移](#e-兼容与迁移)
- [8. 变更记录](#8-变更记录)
<!-- /TOC -->

## TL;DR（一页纸）

- **定位**：单机/小集群的 libvirt 管理面，以"强自动化接口 + 开发体验"为核心差异；不做 OpenStack / KubeVirt 替代。
- **首要场景**：CI/CD 按需创建一次性 VM 与测试拓扑，注入初始化配置，跑完自动回收，失败可留现场；以及"给定项目（git）+ 镜像 → 可远程 SSH 的开发/测试环境"（§5.9）。
- **Phase 1 MVP 的目标**：让一个 CI 流水线能用 **一条命令 + 一份模板** 在 60 秒内拿到可 SSH 的测试机，失败可诊断、资源不泄漏。
- **Phase 1 包含 9 个基础能力 + 2 个需求驱动能力**：基础能力为 API Token 与 v1 契约、标签/幂等/批量、模板与 linked clone、cloud-init 与 guest agent、就绪检测与 IP 发现、异步任务与事件、TTL 与清理、端口映射与 WebSSH、每 VM 指标；需求驱动能力为**项目引导（git 认证）**与**凭据存储**，见 §5.9。**其中 TTL/清理、worker 队列与 Prometheus `/metrics` 尚未交付，详见 §5.10。**
- **Phase 1 边界（v0.3 决策）**：镜像必须带 cloud-init（SSH key 注入的唯一路径）；项目凭据只支持服务端自动生成的 deploy key；非 cloud-init 镜像与 PAT/自带私钥留到后续阶段。
- **不重写内核**：复用现有 VM/快照/网络/存储/审计能力，核心新增是"任务与事件层"，以及把已有的 `sshy` 半成品接线。
- **预计规模**：约 36–49 人日；单人 8–10 周，2–3 人并行 5–6 周左右。

---

## 1. 定位与目标用户

### 1.1 一句话定位

> LightStar 是面向 libvirt 宿主机/小集群的轻量管理面，让"测试环境"和"开发工作站"可以像云资源一样被 API 编排，同时保留单机部署的简单性。

### 1.2 目标用户与场景

| 优先级 | 用户 | 场景 | 关键诉求 | 成功标准 |
| --- | --- | --- | --- | --- |
| P1 | CI 工程师 / 测试开发 | 每次流水线创建 N 台一次性 VM，跑测试后销毁 | API 驱动、无人值守、可诊断、零残留 | 创建到 SSH 可达 ≤ 60s；失败留现场；TTL 自动回收 |
| P2 | 开发者 / 测试开发 | 给定项目（git SSH/token）+ 镜像，创建可远程 SSH 的开发/测试环境 | 无人值守初始化、项目代码就位、凭据安全、接入方式明确 | 创建到 SSH 可登录 ≤ 60s；代码已在；凭据不外泄 |
| P3 | 平台/运维 | 多团队共享一台或几台宿主机 | 配额、项目隔离、审计 | 超额创建被拒；资源账单可追溯 |
| P4 | 开发者 | 浏览器进入远程开发机，持久化 + 快照回滚 | 控制台、端口转发、GPU/嵌套虚拟化 | 一键进入桌面；关机不丢状态 |
| P5 | 自动化框架作者 | 用 Python/pytest/Terraform 驱动 LightStar | SDK、OpenAPI、稳定契约 | 框架接入无需读源码 |

### 1.3 产品原则

1. **先让"一次 CI 运行"完整跑通**，再加平台化能力；每期必须有可演示闭环。
2. **API 是产品的一等公民**：UI 和 `starctl` 都是 API 的消费者，不为某端开小灶。
3. **保持轻量**：单二进制 + JSON 配置文件 + libvirt；不引入数据库、消息队列、外部依赖。
4. **复用不重造**：初始化复用 cloud-init，网络复用 libvirt/dnsmasq，端口转发复用 userspace proxy，镜像复用 `qemu-img`。
5. **默认安全**：Token 可撤销可限权；初始化配置（可能含密钥）不进日志与审计；端口映射监听地址可逐条选择（实现默认 `0.0.0.0` 即所有网卡，生产部署应改为 `127.0.0.1` 或配合防火墙）。
6. **非目标**：不做容器编排（K8s/KubeVirt）、不做分布式存储/HA、不做完整 VDI 网关、不追求跨 hypervisor 调度。

---

## 2. 现状能力盘点（可复用的家底）

| 能力 | 现状 | 主要位置 |
| --- | --- | --- |
| VM 生命周期 | create/start/stop/shutdown/suspend/resume/reset/delete/undefine；CPU/内存可调 | `pkg/http/api/instance.go` |
| 设备 | 磁盘增删/ISO、网卡（virtio/rtl8139）、VNC+SPICE 图形、virtio-serial、spicevmc/webdav 通道 | `pkg/compute/instanceXML.go` |
| 快照 | create/list/revert/delete（virsh 默认语义；E2E 覆盖关机态） | `pkg/http/api/snapshot.go` |
| 网络 | NAT / 隔离 / Linux bridge、DHCP、bridge/VLAN/VXLAN/STP、SR-IOV VF | `pkg/network`、`pkg/http/api` |
| 存储 | 目录/NFS 数据存储、上传/下载/ISO、**qcow2 backing（克隆雏形）** | `pkg/storage`、`pkg/http/api/instance.go` |
| 认证 | session cookie **与 HTTP Basic Auth 均支持**；admin/guest 角色 + 实例指派 | `pkg/http/api/utils.go` |
| 多节点 | PolarStar 中心化管理面 **P1 已交付（2026-12-13）**：节点注册表（service token / legacy_basic、按节点 TLS insecure）、聚合读（缓存 + `stale` + `timeoutMs`/`partial` 契约、environments）、facts 契约、节点模型与 drain/maintenance/quarantine 状态、通用写代理与 requestId 审计、`cluster:r/rw` 用户 scope（监听 10011，`/api/v1/nodes`、`/api/v1/cluster`）；P2/P3（放置、身份委托、HA）未开始 | `cmd/polarstar`、`pkg/http/cluster_server.go`、`pkg/http/api/cluster.go`、`pkg/http/api/node_facts.go`，设计见[多节点管理](multi-node-management.md) |
| 可观测 | 宿主机 CPU/NIC 24h 采样、实例 CPU time、完整审计 + CSV | `pkg/metrics`、`pkg/service/history.go` |
| 控制台 | noVNC Web 控制台（`/ui/console`、`/ui/lite`）+ ws 图形代理 + 审计 | `pkg/http/ext.go` |
| 自启恢复 | autostart + 宿主机 `boot_id` 断点续跑 | `pkg/autostart` |
| 自动化入口 | REST API + `starctl --json` + 稳定退出码 | `cmd/starctl` |

### 2.1 两块"半成品"（投入产出比最高）

| 半成品 | 现状 | 说明 |
| --- | --- | --- |
| `pkg/http/static/sshy` | WebSSH 前端资源已随二进制分发、已加入免认证静态路径，但**没有路由、没有 UI 入口** | 浏览器内 SSH 终端的现成前端 |
| `/api/proxy/tcp` | 只"列出" SSH(22)/RDP(3389) 目标，且仅对 NAT+DHCP 网络有效 | 端口映射/TCP 代理需要另建转发引擎 |
| `spice.html` | 静态页存在但未路由；UI 只走 noVNC | SPICE Web 控制台可后续接 |
| `misc/learn` | 早期原型（websockify/代理/上传） | 历史参考，不直接产品化 |

### 2.2 已确认的关键约束

- 所有 libvirt 操作是**同步 shell-out `virsh`**，无任务队列/事件流；长操作（clone/导入/关机）会阻塞请求。
- 客户端 IP 目前**只在 NAT+DHCP 网络**从 lease 推断（`pkg/http/api/interface.go`）；bridge/静态 IP 场景拿不到。
- 默认创建的 guest **没有 qemu-guest-agent 通道**；已有 `ChannelDeviceXML` 结构，补上即可。
- 快照是 libvirt 默认语义，无 `--live/--memspec` 选项，也没有定时/自动快照。
- 现有 API 无版本前缀、无幂等语义、无标签过滤。

---

## 3. 缺口分析（自动化测试视角）

| 能力 | 现状 | 缺口 | 影响 | 阶段 |
| --- | --- | --- | --- | --- |
| 认证 | Basic Auth + session | 不可撤销、不可限权的长期凭据 | CI 凭据泄露风险；无法按流水线限权 | P1 |
| 幂等/批量 | 单次 create，重名冲突 409 | 无 `Idempotency-Key`、无按名查询、无批量 | 重试产生重复 VM；扩缩容要循环调用 | P1 |
| 标签 | 无 | 无 labels，列表过滤在前端 | 无法按 label 批量清理/查询 | P1 |
| 镜像/模板 | 任意 volume 可当 backing | 无镜像元数据、无模板保护/版本 | 镜像靠人工摆放；易误删模板 | P1 |
| 克隆 | 仅创建时指定 backing | 无 clone API，不改名/MAC/UUID | 无法从运行中的 VM/快照生成模板 | P1 |
| 初始化 | 无 | 无 cloud-init、SSH key、hostname | VM 起来后仍需人工/脚本进控制台 | P1 |
| 就绪检测 | 无 | 无 status 聚合、无等待接口 | CI 只能盲等或轮询 | P1 |
| 异步/事件 | 无 | 无 task、无 SSE/webhook | 批量长任务超时；无法事件驱动 | P1 |
| TTL/清理 | 无 | 无过期时间、无 janitor | CI 失败即泄漏资源 | P1 |
| 诊断留现场 | 无 | 无串口日志/屏幕截图/快照打点 | flaky 测试无法事后分析 | P1 |
| 端口映射 | 无独立转发引擎 | 无 per-VM hostPort→guestPort API | 浏览器预览/IDE 访问要手工搭 | P1 |
| WebSSH | sshy 未接线 | 无浏览器内终端 | 开发者只能用 noVNC | P1 |
| 每 VM 指标 | 仅宿主机采样 + 实例 CPU time | 无 per-VM CPU/内存/IO/网络指标、无 Prometheus | 无法监控/告警/flaky 归因 | P1 |
| health/契约 | 无 | 无 `/api/health`、无版本前缀 | 编排系统无法健康检查 | P1 |
| 静态 IP/DNS | 仅 DHCP 范围 | 无保留、无 DNS 名 | 多机测试互相访问靠扫网段 | P2 |
| 隔离网络 | 手工创建 | 无"每测试自动建网" | 并行测试互相干扰 | P2 |
| 在线/自动快照 | 关机态快照 | 无 live/内存快照、无定时 | 测试前打点需停 VM | P2 |
| 配额/项目 | 仅角色 + 实例指派 | 无项目、无配额 | 多团队共享不可控 | P2 |
| SDK/生态 | 仅 REST + starctl | 无 OpenAPI/SDK/Terraform/Ansible | 接入成本高 | P2 |
| GPU/嵌套/共享 | 无 | 无 PCI/GPU passthrough API、无 nested 开关 | 不适合开发工作站场景 | P3 |

---

## 4. 产品能力地图

> 原规划中的 Phase 0（Token、labels、health、metrics 等"低垂果实"）已并入 Phase 1，不再单列。

| 模块 | 能力 | 阶段 |
| --- | --- | --- |
| M1 接入层 | `/api/v1`、API Token、`/api/health`、错误码规范 | Phase 1 |
| M2 资源语义 | labels、按名查询、`Idempotency-Key`、批量操作 | Phase 1 |
| M3 镜像与模板 | 镜像库（校验和/元数据）、模板保护/版本、linked/full clone | Phase 1 |
| M4 初始化 | cloud-init（NoCloud/ConfigDrive）、SSH key、hostname、guest agent | Phase 1 |
| M5 就绪与访问 | status 聚合、IP 发现、事件 `ready`、端口映射、WebSSH、串口日志 | Phase 1 |
| M6 任务与事件 | 异步任务、SSE、webhook | Phase 1 |
| M7 生命周期 | TTL、janitor、失败留现场（快照/日志/截图） | Phase 1 |
| M8 可观测 | per-VM 指标、Prometheus `/metrics` | Phase 1 |
| M9 网络 | 静态 IP/DHCP 保留、内置 DNS、每测试隔离网络、VLAN 网络 | Phase 2 |
| M10 多租户 | 项目/命名空间、配额、新角色、SSO | Phase 2 |
| M11 生态 | OpenAPI、Python/Go SDK、pytest 插件、Terraform、Ansible、GH Action | Phase 2 |
| M12 快照增强 | live/内存快照、自动打点、快照链清理 | Phase 2 |
| M13 测试编排 | Sandbox API（网络 + N 台 VM + 等待就绪，一次调用）；多节点路径见[多节点自动化与拓扑环境](automation-multi-node.md)：Phase A 单成员集群环境 → Phase B 单节点多 VM → Phase C 跨节点 VXLAN 拓扑 | Phase 2 |
| M14 工作站 | GPU/PCI/vGPU、nested、USB/音频/共享文件夹、定时/空闲策略、备份导出、迁移 | Phase 3 |
| M15 项目引导 | 项目（git）来源建模、凭据注入、clone/setup 引导、SSH 接入信息（ssh 命令/known_hosts/WebSSH） | Phase 1 |
| M16 凭据存储 | Secret 资源：服务端自动生成 deploy key 的加密存储、引用与清理（不落日志、不可回读） | Phase 1 |

> 实现进度（v0.13）：M1–M6 与 M15/M16 已完成，环境事实层（诊断/日志索引/漂移/证据包/事件水位）已完成；M7 的 forensics 已落地，TTL/janitor、M8 指标与 M9–M14 未开始。M13 的集群环境编排改由 PolarStar 承载（见[多节点自动化与拓扑环境](automation-multi-node.md)：Phase A 单成员集群环境已于 2026-12-13 实现，Phase B1 单节点多成员已于 2026-12-16 实现，Phase C 单共享 VXLAN 跨节点组网已于 2026-12-17 实现基础版；links/多网段、段状态对账和 Phase D 未开始）。本版按代码校正了 §5 中 TTL/renew/gc、按 label 批量删除、worker 并发队列与端口映射默认绑定等描述；详见 §5.10。

---

## 5. Phase 1 MVP：CI 可用的最短闭环

> **实现状态说明（v0.13）**：本章是 Phase 1 的设计契约，不等同于已实现能力，以 §5.10 与代码为准。截至本版，**TTL/renew/janitor/gc、按 label 批量删除、进程内 worker 队列（并发上限）、webhook、Prometheus `/metrics` 仍未实现**；端口映射的监听默认值是 `0.0.0.0`（所有网卡，见 `pkg/portmap`），响应中的 `connectHost` 在通配绑定时回落为 `127.0.0.1`。

### 5.1 目标与 Definition of Done

**目标**：CI 流水线用"一条命令 + 一份模板"创建可 SSH 的测试机，测试结束自动回收；失败时能拿到现场。

**Definition of Done（全部满足才算完成）**：

> 截至 v0.13，第 5 条（TTL/按 label 回收）与第 9 条（Prometheus `/metrics`）尚未达成；本版已按代码校正。

1. 管理员可创建/撤销**限权 Token**，CI 用 `Authorization: Bearer` 调用。
2. 可注册模板（含 cloud 镜像、默认规格、默认用户），并从模板**并行创建 3 台** VM（linked clone）。
3. 创建请求支持 `cloudInit.sshKeys`，**60 秒内** `ssh` 可达（KVM + cloud 镜像 + guest agent 条件下）。
4. `GET /api/v1/instance/{id}/status` 返回 `ready/ip`；`GET /api/v1/events` 能收到 `instance.ready`。
5. 支持 `ttl`，到期自动回收；支持按 label 批量删除；**0 残留**（janitor 可验证）。
6. 失败时 `POST /api/v1/instance/{id}/forensics` 产出快照 + 串口日志 + 屏幕截图。
7. 可创建端口映射（hostPort → guestPort），并打印可访问地址。
8. 浏览器可打开 WebSSH 终端（复用 `sshy` 与端口映射能力）。
9. `GET /metrics` 输出 per-VM CPU/内存/状态等 Prometheus 指标。
10. `starctl` 覆盖上述能力；E2E 场景新增覆盖；文档更新。
11. 给定镜像 + 项目（git SSH/token/无认证）+ 用户 SSH 公钥，能创建环境并返回可用的 ssh 命令；SSH 登录成功（见 §5.9）。
12. 项目凭据只在 guest 内临时使用，clone 后清理；不出现在日志/审计/事件中。

### 5.2 范围（In / Out）

**In（Phase 1 交付）**：M1–M8 + M15–M16；`/api/v1` 新前缀；`starctl` 新子命令；E2E 场景 5 个新场景；OpenAPI 摘要。**当前 M7 的 TTL/janitor 与 M8 的 `/metrics` 尚未交付，见 §5.10。**

**Out（Phase 1 不做）**：多租户项目/命名空间与配额/SSO、静态 IP/DNS、在线快照、多 VM Sandbox 编排、GPU/PCI、Windows sysprep、live migration、跨节点事件同步、非 cloud-init 镜像、PAT/自带私钥等其它 git 认证方式。

### 5.3 能力详设

#### 5.3.1 API Token 与 v1 契约（M1）

- **Token**：
  - `POST /api/v1/token`（管理员，Basic 或已有 session）：`{"name":"ci-runner","scope":["instance:rw","template:r"],"expires":"168h"}` → `{"id","token","name","scope","expiresAt"}`；`token` 只在响应中出现一次，落盘只存哈希。
  - `GET /api/v1/token`（管理员）列出元信息；`DELETE /api/v1/token/{id}` 立即吊销。
  - 认证中间件顺序：`Bearer` → `session cookie` → `Basic`；`scope` 在权限规则之前判定。
  - scope 判定：`instance:rw`（实例写）、`image:rw`（镜像注册/删除）、`template:rw`（模板创建/删除）、`secret:r`/`secret:rw`（deploy-key secret 读/写）、`admin`（Token 管理，并覆盖全部资源）；镜像/模板读取对已认证身份开放。`GET /api/v1/token/self` 供 Token 自检。
  - 审计中的 `user` 记为 `token:<name>`，与真人操作可区分。
- **health/version**：
  - `GET /api/health`（免认证）：`{"status":"ok","version":"2.1.0"}`，仅用于 liveness。
  - `GET /api/v1/health`（认证）：额外返回 `libvirt` 可达性、宿主机容量、janitor/task 是否在跑。**当前实现只返回 libvirt 可达性与 token 数；容量与 janitor 状态未实现。**
- **错误码规范**：400 参数错误、401 未认证、403 无权限/超配额、404 不存在、409 冲突/幂等键冲突、422 语义错误（如镜像格式不支持）、429 限流、503 依赖不可用（libvirt/guest agent）。响应体统一 `{"error":{"code","message"}}`。

#### 5.3.2 标签、幂等、批量（M2）

- **labels**：`map[string]string`，键 `^[a-z0-9][a-z0-9._/-]{0,62}$`，最多 32 对；写入 VM 元数据（libvirt `<metadata>` 自定义命名空间 + `instances.json` 缓存），列表支持 `?label=ci-run=123,stage=test`。
- **幂等**：写接口支持 `Idempotency-Key`；24 小时内同 key + 同 body 返回首次结果；同 key 不同 body → 409。存储：**仅进程内内存 LRU，未落盘，重启后丢失**。
- **按名查询**：`GET /api/v1/instance/by-name/{name}`。
- **批量**：`POST /api/v1/instance/batch`：`{"template":"ubuntu-24.04","count":3,"namePrefix":"ci-123","labels":{...},"ttl":"2h","start":true,"async":true}` → `202 {taskId}`；**当前实现为串行创建、单台失败即停止，不回滚已创建项，`partialOk` 未实现**（`ttl` 字段也未实现）。

#### 5.3.3 模板与镜像库（M3）

- **镜像**：`POST /api/v1/image`（multipart 或 `?source=path`）→ 校验格式/大小、计算 sha256；`GET /api/v1/image[/{name}]`；`DELETE`（被模板引用时拒绝）。支持 qcow2/raw；后续加 OVA/vmdk 转换。
- **模板**：`POST /api/v1/template`：`{"name":"ubuntu-24.04","version":"v1","image":"ubuntu-24.04.qcow2","osFamily":"ubuntu","defaultUser":"ubuntu","defaultCpu":2,"defaultMem":2048,"minDisk":"10GiB","protected":true}`；`GET/DELETE`；模板删除需 `force` 且无关联实例。
- **克隆**：创建实例时 `{"template":"ubuntu-24.04","clone":"linked","name":"ci-123-1"}`；服务端生成 qcow2 backing（复用 `storage.CreateImage` 的 `-b/-F` 逻辑），自动分配 MAC、新 UUID；`clone:"full"` 走 `qemu-img convert`。模板作为 backing 时沿用现有"被引用则拒绝删除"的保护语义。
- **保护**：`protected` 模板禁止删除；镜像/模板引用关系在 `templates.json`/`images.json` 中显式记录。

#### 5.3.4 cloud-init 与 guest agent（M4）

- 创建请求新增：

```json
"cloudInit": {
  "hostname": "ci-123-1",
  "sshKeys": ["ssh-ed25519 AAAA..."],
  "userData": "#cloud-config\npackages: [docker.io]\n"
}
```

- 服务端生成 **NoCloud v2** ISO（`user-data` + `meta-data`，`instance-id`/`local-hostname`），作为临时 cdrom 挂载；实例删除时清理 ISO。优先用纯 Go ISO9660 生成（避免依赖 `genisoimage`），失败回退外部工具。
- **镜像前置条件（v0.3 决策）**：镜像必须带 cloud-init（`init: cloud-init`）；SSH 公钥只通过 cloud-init 首启注入，**不实现启动后运行期注入（qemu-ga）**。非 cloud-init 镜像在创建前直接 422，并提示使用 cloud 镜像或自制带 cloud-init 的镜像。
- 默认用户取模板 `defaultUser`；`sshKeys` 也可作为顶层快捷字段；注入结果在 ready 校验中体现。
- **guest agent 通道**：默认实例仍增加 `org.qemu.guest_agent.0` channel（现有 `ChannelDeviceXML` 结构可直接构造），但只用于 IP 发现与优雅关机，**不承担 SSH key 注入职责**。
- 安全：`userData`/`sshKeys` 只写入 ISO，**不写入审计、不写进 App 日志**；需要时在 VM 目录以 `0600` 保留一份原件供排查。

#### 5.3.5 就绪检测与 IP 发现（M5）

- `GET /api/v1/instance/{id}/status` → `{"state":"running","ready":true,"ip":"10.0.0.12","guestAgent":"ok","ssh":{"port":22,"reachable":true},"checkedAt":...}`
- IP 发现顺序：guest agent（`virsh domifaddr --source agent`）→ DHCP lease（现有逻辑）→ 模板/用户声明的静态 IP。bridge 场景依赖 guest agent。
- `ready` 判定：state=running 且（IP 非空 且 SSH 端口可达）或 guest agent 报 ready；可配置只等 state。
- 事件：`instance.ready`（带 ip）、`instance.failed`（带 error）。
- 兼容：guest agent 不可用的镜像回退到 DHCP lease + 端口探测，并在 status 中标记 `guestAgent:"unavailable"`。

#### 5.3.6 异步任务与事件（M6）

- `async` 语义：写接口加 `?async=true`（或 body `async:true`）→ `202 {"taskId","status":"pending"}`；`GET /api/v1/task/{id}` → `{"id","op","target","state":"pending|running|done|failed","progress":0-100,"error","startedAt","finishedAt"}`。
- 任务执行：**当前实现为按请求直接启动 goroutine，没有 worker 队列与并发上限**（规划：进程内 worker 队列，默认并发 4，可配）。落盘 `tasks.json` 仅保留最近 N 条（默认 1000）；重启用 `running` 任务标记 `failed: interrupted`，不自动重放。
- 事件：`GET /api/v1/events?label=...`（SSE，事件类型见附录 B）；**webhook（`webhooks.json`、HMAC、重试）未实现，当前只有 SSE**。
- 事件是"通知"，不是"真相"：消费者仍应以 `GET /status` 为准（文档写明）。

#### 5.3.7 TTL、清理与失败留现场（M7）

> **TTL/janitor/renew/gc 与按 label 批量删除均为规划项，尚未实现**；forensics/证据包已实现。以下为设计契约。

- 创建参数 `ttl`（Go duration 字符串，如 `"2h"`；也接受秒数）→ `expiresAt`；`POST /api/v1/instance/{id}/renew {"ttl":"1h"}` 续期。（未实现）
- janitor 每 30s 扫描：过期实例按"关机 → 删除磁盘/定义 → 清端口映射/临时 ISO"顺序回收，写审计与 `instance.expired` 事件；支持 `POST /api/v1/gc` 手动触发。（未实现）
- 批量清理：`DELETE /api/v1/instance?label=ci-run=123`（危险操作，需 `confirm=true`，默认 dry-run 返回将删列表）。（未实现）
- **失败留现场**：`POST /api/v1/instance/{id}/forensics` → 依次做：关机态快照（或暂停）、导出串口日志、`virsh screenshot` 截图、生成"诊断包"（VM XML、日志、截图、审计片段）路径。**已实现**；证据包按数量保留最近 200 个，设计中的"默认保留到 TTL 到期/`keepUntil`"未实现。

#### 5.3.8 端口映射与 WebSSH（M5）

- **端口映射**：`POST /api/v1/instance/{id}/portmap {"guestPort":8080,"protocol":"tcp"}` → `{"id":"...","host":"0.0.0.0","hostPort":9000,"connectHost":"127.0.0.1","url":"tcp://127.0.0.1:9000"}`；`GET`/`DELETE`。实现端口转发引擎（端口池 9000+，**默认监听 `0.0.0.0`（所有网卡），绑定地址可逐条配置为 `127.0.0.1` 或某个宿主网卡地址**）。`connectHost` 是返回给客户端的建议连接地址：绑定为通配地址时回落为 `127.0.0.1`，配置 `--public:host`/`LIGHTSTAR_PUBLIC_HOST` 后改为外部地址。
- **WebSSH**：UI 增加"SSH 终端"入口；前端复用 `sshy`，后端复用 `/ext/ws/tcp`（补上权限校验、审计 `console.open type=ssh`、空闲超时）；`starctl guest ssh <name>` 输出一次性 URL 或直接打开本地映射端口。
- **WebSSH 登录方式**：浏览器内支持密码与私钥（Ed25519 / RSA，本地签名、私钥不出浏览器）；暂不支持带口令的私钥与 ECDSA；私钥登录不改变端到端加密模型。
- 权限：仅实例 owner/admin；guest 角色按现有实例指派规则校验；审计字段补 `type`。
- 限制：userspace proxy 面向开发/测试流量，文档注明不用于生产大流量；后续可加 nftables 直连模式。

#### 5.3.9 指标与 Prometheus（M8）

> **`/metrics` 尚未实现**；per-VM CPU/内存/磁盘 IO 采样已存在于 `pkg/metrics`，但没有 Prometheus 导出。以下为设计契约。

- 数据源：`virsh domstats`（CPU 时间、内存、磁盘 IO、网络 IO）+ 现有宿主机采样。
- `GET /metrics`（可配 `?token=`/独立监听地址）：Prometheus 文本，指标命名：

| 指标 | 类型 | 标签 |
| --- | --- | --- |
| `lightstar_instance_state` | gauge | `uuid,name,state` |
| `lightstar_instance_cpu_seconds_total` | counter | `uuid,name` |
| `lightstar_instance_memory_used_bytes` | gauge | `uuid,name` |
| `lightstar_instance_disk_io_bytes_total` | counter | `uuid,name,device` |
| `lightstar_instance_network_bytes_total` | counter | `uuid,name,interface` |
| `lightstar_task_duration_seconds` | histogram | `op,state` |
| `lightstar_janitor_reclaimed_total` | counter | — |

- 采样周期沿用 `pkg/metrics`（30s），不额外常驻采集；`/metrics` 请求时向 libvirt 拉取实时值。

### 5.4 API 契约摘要

| 方法 | 路径 | 说明 | 认证/权限 |
| --- | --- | --- | --- |
| POST | `/api/v1/token` | 创建 Token | admin |
| GET | `/api/v1/token` | 列出 Token 元信息 | admin |
| DELETE | `/api/v1/token/{id}` | 吊销 Token | admin |
| GET | `/api/health` | liveness | 免认证 |
| GET | `/api/v1/health` | 依赖与组件状态 | 认证 |
| GET/POST | `/api/v1/image` | 镜像列表/上传 | admin |
| GET/POST/DELETE | `/api/v1/template[/{name}]` | 模板 | admin |
| GET | `/api/v1/instance` | 列表，支持 `label=`、`owner=` | 认证 |
| GET | `/api/v1/instance/by-name/{name}` | 按名查询 | 认证 |
| POST | `/api/v1/instance` | 创建（支持 `template`/`clone`/`cloudInit`/`labels`/`async`；`ttl` 未实现） | admin 或 `instance:rw` |
| POST | `/api/v1/instance/batch` | 批量创建 | 同上 |
| DELETE | `/api/v1/instance` | 按 label 批量删除（dry-run 默认）——**未实现，规划** | admin |
| GET | `/api/v1/instance/{id}/status` | 就绪聚合 | owner/admin |
| POST | `/api/v1/instance/{id}/renew` | 续 TTL——**未实现，规划** | owner/admin |
| POST | `/api/v1/instance/{id}/portmap` | 端口映射 | owner/admin |
| POST | `/api/v1/instance/{id}/forensics` | `bundle` 的 M7 别名 | owner/admin + `instance:rw` |
| GET | `/api/v1/task/{id}` | 任务状态 | 认证 |
| GET | `/api/v1/events` | SSE 事件流（`id:`/`Last-Event-ID` 续传） | 认证 |
| GET | `/api/v1/instance/{id}/diagnostics` | 环境侧判定（error_class/stage/exit_code/suggested_action） | owner/admin |
| GET | `/api/v1/environment/{name}/diagnostics` | 环境视角的同一判定 | owner/admin |
| GET | `/api/v1/instance/{id}/logs[/{name}]` | 日志索引/下载（console、bootstrap） | owner/admin |
| GET | `/api/v1/instance/{id}/diff` | 持久化定义与运行态的漂移 | owner/admin |
| POST | `/api/v1/instance/{id}/bundle` | 采集证据包（可选快照） | owner/admin + `instance:rw` |
| GET/DELETE | `/api/v1/bundle[/{id}[/entries/{name}]]` | 证据包列表/清单/条目/删除 | owner/admin |
| POST/GET | `/api/v1/environment/{name}/bundle` | 按环境采集/列出证据包 | owner/admin |
| GET | `/metrics` | Prometheus——**未实现，规划** | 可配置 |
| POST/GET/DELETE | `/api/v1/secret[/{id}]` | 凭据创建/列出/删除（内容不可回读） | admin/owner |
| POST/GET/DELETE | `/api/v1/environment[/{id}]` | 项目环境创建/查询/删除（异步） | owner/admin |
| GET | `/api/v1/environment/{id}/ssh` | ssh 命令、config 片段、known_hosts、WebSSH 链接 | owner/admin |
| GET | `/api/v1/environment/{id}/log` | clone/postCreate 输出与阶段（读宿主侧串口控制台日志） | owner/admin |

> 现有 `/api/*` 保持兼容；`/api/v1` 只增不改。**当前已实现的 `starctl` 扩展**：`guest wait`、`guest ssh`、`guest portmap`、`template`、`image`、`guest forensics`、`token`、`secret`、`environment`。`guest batch` 与 `guest renew` 为规划项，尚未实现。

### 5.5 数据模型变更

> 以下为 Phase 1 设计模型。当前 `schema.Instance` **没有 `ExpiresAt` 字段**，TTL 相关字段均未实现。

**实例扩展**（`schema.Instance` + `instances.json` 侧车缓存；libvirt `<metadata>` 同步尚未实现）：

```go
Labels    map[string]string // 标签
Owner     string            // 创建者
CreatedAt string            // RFC3339
ExpiresAt string            // RFC3339，空表示不过期
Template  string            // 来源模板
Source    string            // api | starctl | web | batch
IP        string            // 最近一次已知 IP（缓存）
```

**新增 schema**：`Token`、`Image`、`Template`、`PortMap`、`Task`、`Event`、`Secret`、`Environment`。

**新增配置文件**：`tokens.json`、`images.json`、`templates.json`、`portmaps.json`、`webhooks.json`、`tasks.json`、`environments.json`，以及内容加密的 `secrets.json`（均 `0600`，与现有 `auth.json`/`session.json` 风格一致）。

### 5.6 代码落点（实现时按此拆任务）

| 能力 | 文件 |
| --- | --- |
| Token/Bearer/权限 | `pkg/service/credentials.go`、`pkg/http/api/utils.go`（GetUser）、`pkg/http/server.go`（中间件）、新 `pkg/schema/token.go`、新 `pkg/http/api/token.go` |
| labels/幂等/批量/v1 路由 | `pkg/schema/instance.go`、`pkg/http/api/instance.go`、新 `pkg/http/api/batch.go`、新 `pkg/http/idempotency.go`、`pkg/http/server.go` |
| 模板/镜像/克隆 | 新 `pkg/http/api/template.go`、`pkg/storage/files.go`（复用 `CreateImage`）、`pkg/http/api/instance.go`（`Instance2XML`/`NewFileXML`） |
| cloud-init 注入 | 新 `pkg/cloudinit/`、`pkg/http/api/instance.go`、`pkg/compute/instanceXML.go`（guest agent channel 仅用于 IP/关机） |
| 就绪/IP | `pkg/compute/domain.go`（`domifaddr`）、新 `pkg/http/api/status.go`、`pkg/http/api/interface.go` |
| 任务/事件 | 新 `pkg/task/`、新 `pkg/event/`、`pkg/http/api/task.go`、`pkg/http/api/events.go`、`pkg/http/server.go`（SSE） |
| TTL/janitor/留现场 | 新 `pkg/janitor/`、`cmd/lightstar/main.go`（启动 goroutine）、`pkg/http/api/instance.go`、`pkg/http/api/snapshot.go` |
| 端口映射/WebSSH | `pkg/http/api/proxy.go`、`pkg/http/ui.go`、`pkg/http/ext.go`、`pkg/service/permis.go`（规则） |
| 指标 | `pkg/metrics/`、新 `pkg/http/api/metrics.go`、`pkg/compute/domain.go`（`domstats`） |
| 项目引导/凭据 | 新 `pkg/bootstrap/`（git `ls-remote` 预检、bootstrap 脚本渲染）、新 `pkg/service/secret.go`、新 `pkg/http/api/secret.go`、新 `pkg/http/api/environment.go` |
| SSH 接入与公网地址 | `pkg/http/api/environment.go`、`pkg/http/api/proxy.go`、`cmd/lightstar/main.go`（`--public:host`） |
| starctl | `cmd/starctl/*`（新子命令与 `--wait`、`--ttl`、`--label`，以及 `secret`/`environment` 子命令） |
| 测试 | `tests/scenarios/{template,cloudinit,ttl,portmap,metrics,webssh}.sh`、`tests/README.md` |

### 5.7 实施计划（里程碑）

> 里程碑按"实施批次"划分，编号与第 4 节的能力模块（M1–M16）**不是一一对应**；一个批次可能覆盖多个能力。

| 里程碑 | 内容 | 依赖 | 预估 | 验收 |
| --- | --- | --- | --- | --- |
| M1 契约与安全 | `/api/v1` 路由、Token、health、错误码、starctl 透传 | 无 | 3–5 人日 | token 创建/调用/吊销；health 200 |
| M2 资源语义 | labels、按名查询、幂等、批量、task/event 骨架 | M1 | 5–7 人日 | 重复 create 只成功一次；批量 3 台返回 taskId |
| M3 模板与克隆 | 镜像库、模板 CRUD/保护、linked clone | M2 | 5–7 人日 | 模板克隆 3 台 < 15s；删模板被拒 |
| M4 初始化与就绪 | cloud-init ISO、guest agent、status/IP、`instance.ready` | M3 | 6–8 人日 | SSH 60s 可达；status 返回 ip/ready |
| M5 生命周期 | forensics（已实现）、TTL/janitor（未实现） | M2 | 3–4 人日 | `--ttl 30s` 60s 内回收；forensics 产物齐全 |
| M6 访问与指标 | 端口映射、WebSSH、per-VM 指标、`/metrics` | M4 | 5–6 人日 | 端口映射可 curl；浏览器 SSH 可登录；指标可抓取 |
| M8 项目引导与 SSH 接入 | Environment/Secret API、git 凭据注入、clone/setup 引导、ssh 命令/config/WebSSH 输出 | M3、M4、M6 | 6–8 人日 | 给定镜像+项目+pubkey 后返回可用 ssh 命令并登录成功 |
| M7 收尾 | E2E 新场景、starctl 补齐、文档与示例 | M1–M6、M8 | 3–4 人日 | 全部验收用例通过 |

**总计约 36–49 人日**；建议 2–3 人并行（M1→M2 串行，M3/M4/M8 可并行，M5 与 M6 可由另一人推进）。截至 v0.13，M1–M6、M15/M16 与环境事实层已完成，M7 的 forensics/证据包已完成，TTL/janitor、worker 队列、webhook 与 M8 指标未开始。

### 5.8 风险与开放问题

| 风险 | 影响 | 缓解 |
| --- | --- | --- |
| 镜像不含 qemu-guest-agent | IP/就绪探测退化 | 文档要求镜像内置；DHCP lease + 端口探测回退；status 显式标记 |
| cloud-init ISO 生成依赖 | 部署环境缺 `genisoimage` | 纯 Go ISO9660 实现为主，外部工具仅回退 |
| `virsh` 并发与 fork 开销 | 批量 10+ 台变慢 | 任务队列限流（规划，默认并发 4）、批量串行、后续可加连接池 |
| linked clone 依赖 backing 链 | 模板删除破坏实例 | 模板 `protected` + 引用检查（复用现有 backing 保护逻辑） |
| Token / user-data 泄露 | 凭据风险 | 只存哈希；user-data 不进日志/审计；端口映射可逐条选择绑定地址（默认 0.0.0.0，建议配合防火墙） |
| SSE/webhook 仅进程内 | 多节点/重启丢事件 | 事件定位为"通知"；关键状态以 API 查询为准；webhook 未实现，多节点聚合由 PolarStar 承担（见[多节点管理](multi-node-management.md)） |
| userspace proxy 性能 | 大流量场景不适用 | 明确适用边界；后续 nftables 直连模式 |
| 现有权限规则需扩展 | 新接口默认拒绝 | 在 `pkg/service/permis.go` 为新路径补规则并加测试 |
| git 凭据泄露 | 仓库权限/密钥安全 | Secret 加密存储；guest 内 clone 后清理；审计只记 secretRef；日志统一脱敏 |
| 镜像缺 cloud-init | 无法注入 SSH key | Phase 1 仅支持 cloud-init 镜像；缺少时创建前 422 并给出指引 |
| 公网 SSH 暴露 | 安全风险 | WebSSH 仅经授权隧道；端口映射默认绑 `0.0.0.0`，可逐条选择 `127.0.0.1`，对外暴露需配合宿主机防火墙 |
| git 凭据预检失败 | 启动后才报错、浪费资源 | 创建前在宿主机用 `git ls-remote` 预检（临时凭据，不落盘、不落日志） |

**开放问题（实现前需确认）**：
1. OpenAPI 采用"手写 + 校验脚本"还是"注解生成"（建议前者，避免与 handler 漂移）。
2. 事件是否需要在 Phase 1 就持久化（建议不持久化，仅 SSE + webhook）。
3. Python SDK/pytest 插件是否进 Phase 1（建议 Phase 2，Phase 1 先保证 curl/starctl 足够）。
4. cloud-init 是否只支持 NoCloud（建议 Phase 1 只有 NoCloud，ConfigDrive 视 Windows 节奏再定）。
5. 端口映射默认监听地址：**实现默认 `0.0.0.0`（所有网卡）**，是否需要改为 `127.0.0.1` 仍待决策；响应 `connectHost` 在通配绑定时为 `127.0.0.1`。
6. clone 完成后是否保留只读 deploy key 以支持后续 `git pull`（建议默认删除；需要时用短期 key）。
7. PAT / 用户自带私钥等认证方式是否进 Phase 2（v0.3 决策：Phase 1 不做）。

---

### 5.9 需求走查：项目 + 镜像 + SSH pub-key → 远程 SSH

> 本节回应一个新需求：**用户给定一个项目（git SSH 或其他认证）、指定系统镜像，启动完成后注入 SSH 公钥，并提供远程 SSH 接入**。结论：现有 Phase 1 设计覆盖约 80%（镜像、创建、就绪、端口映射、TTL；其中 TTL 仍为设计、未实现），**主要缺口两块**：项目/凭据建模、SSH 接入信息产品化；另有一条镜像前置条件（仅支持 cloud-init）。新增 M15/M16 补齐。

#### 5.9.1 需求拆解

| 编号 | 需求 | 产品语义 |
| --- | --- | --- |
| R1 | 给定项目（git SSH/其他认证） | 环境需要"项目来源 + 认证方式 + 可选初始化脚本"三要素；Phase 1 覆盖 git SSH（自动 deploy key），其它认证为后续 |
| R2 | 指定系统镜像 | 镜像需带 cloud-init 或 qemu-guest-agent，才能无人值守初始化 |
| R3 | 启动完成后注入 SSH pub-key | cloud-init 首启注入（唯一路径）；非 cloud-init 镜像创建前拒绝 |
| R4 | 提供远程 SSH 接入 | 返回 ssh 命令/配置片段/known_hosts；NAT 走端口映射，bridge 走直连 IP，浏览器走 WebSSH |

#### 5.9.2 现有设计覆盖度

| 需求步骤 | 对应能力 | 覆盖度 | 结论 |
| --- | --- | --- | --- |
| 镜像/模板 | M3 | 80% | 已有镜像与 linked clone；补"镜像初始化能力"元数据 |
| 创建 + 启动 | M3/M6 | 90% | 已覆盖；异步/批量可用 |
| 注入 pub-key | M4 | 80% | cloud-init 已规划；补镜像能力校验（非 cloud-init 镜像创建前拒绝） |
| 就绪/SSH 可达 | M5 | 70% | status/端口映射/WebSSH 已规划；缺"连接信息"与公网地址 |
| 项目 clone/setup | 无 | 0% | **新增 M15/M16** |
| 回收/留现场 | M7 | 100%（设计） | forensics 已实现；TTL/janitor 未实现 |
| 凭据安全 | M1（仅 API Token） | 20% | Token 只用于 API；git 凭据需要 Secret 资源 |

#### 5.9.3 设计决策

1. **cloud-init 首启注入（唯一路径，v0.3 决策）**：只支持带 cloud-init 的镜像；"启动完成后注入"通过首启 cloud-init 达成（sshd 启动时公钥已在），不实现运行期 qemu-ga 注入。
   - 镜像元数据新增 `init: cloud-init`（M3 模板字段）；缺少该能力的镜像在创建前 422 并给出指引。
   - `cloud-init`：顶层 `ssh_authorized_keys` + 禁密码登录；项目 deploy key 与 clone 脚本经 `write_files`/`runcmd` 注入，首启完成 clone。
   - qemu-guest-agent 仅用于 IP 发现与优雅关机，不承担注入职责。
2. **项目凭据：只做服务端自动生成的 deploy key**（v0.3 决策，覆盖 git SSH）：
   - `ssh_deploy_key`：服务端生成 ed25519 keypair，返回公钥让用户加到 git 服务；私钥存 Secret，注入 guest 临时使用，clone 后删除。
   - Phase 1 不支持 PAT / 用户自带私钥（列为 Phase 2 候选）；公开仓库可不建 Secret。
3. **SSH 接入信息产品化**：不只返回状态，返回可直接粘贴的 ssh 命令 + `~/.ssh/config` 片段 + `known_hosts` 行 + WebSSH 链接。
4. **对外地址配置**：新增 `LIGHTSTAR_PUBLIC_HOST`；未配置时只返回 WebSSH 链接与 `127.0.0.1` 端口，避免误暴露。
5. **创建前预检**：在宿主机用 `git ls-remote` 验证项目 URL/凭据，失败立即 422，不启动 VM；临时凭据通过 `GIT_SSH_COMMAND` 传入，不落盘、不落日志。
6. **Environment 是 Phase 2 Sandbox 的单机前置**：Phase 1 只做单 VM 项目环境；Phase 2 的 `sandbox` 复用同一模型扩展多 VM 拓扑；多节点实现路径与阶段 A–D 见[多节点自动化与拓扑环境](automation-multi-node.md)（Phase A 单成员集群环境，Phase C 跨节点 VXLAN）。

#### 5.9.4 新增能力与 API

**Secret 资源**（凭据不可回读）：

```
POST /api/v1/secret
  {"name":"gh-deploy","type":"ssh_deploy_key"}
  -> 201 {"id","publicKey":"ssh-ed25519 AAAA...","createdAt":"..."}   # 生成型，返回公钥供用户登记
GET  /api/v1/secret           # 只列 id/name/type/createdAt/refs
DELETE /api/v1/secret/{id}    # 被环境引用时需 force
# Phase 1 仅 ssh_deploy_key（服务端生成）；PAT/自带私钥为 Phase 2 候选
```

**Environment 资源**（异步）：

```
POST /api/v1/environment
{
  "name": "myapp-dev",
  "image": "ubuntu-24.04",
  "resources": {"cpu": 2, "mem": "2GiB", "disk": "10GiB"},
  "project": {
    "url": "git@github.com:org/repo.git",
    "ref": "main",
    "path": "/home/ubuntu/repo",
    "auth": {"type": "ssh_deploy_key", "secretRef": "gh-deploy"},
    "postCreate": "make setup"
  },
  "sshKeys": ["ssh-ed25519 AAAA... user@laptop"],
  "ttl": "8h",                              // 字段当前未实现，会被忽略
  "labels": {"project": "myapp"}
}
-> 202 {"taskId","environmentId"}

GET    /api/v1/environment/{id}       # spec + status（复用 §5.3.5 的 ready/ip/guestAgent）
GET    /api/v1/environment/{id}/ssh   # {user,host,port,command,configSnippet,knownHosts,webssh}
GET    /api/v1/environment/{id}/log   # {bootstrap:{stage,state,exitCode},log}：客户机内 clone/postCreate 输出
DELETE /api/v1/environment/{id}       # 删除实例 + 端口映射 + 临时 ISO + 凭据临时拷贝
```

**starctl**：

```bash
starctl secret create gh-deploy --type ssh_deploy_key --json
starctl environment create myapp-dev --image ubuntu-24.04 \
  --project git@github.com:org/repo.git --ref main --auth ssh_deploy_key:gh-deploy \
  --ssh-key ~/.ssh/id_ed25519.pub --wait ready --json   # --ttl 未实现
starctl environment ssh myapp-dev        # 打印 ssh 命令与 config
```

#### 5.9.5 数据模型

> 以下为设计模型；`Environment.TTL`/`ExpiresAt` 与实例侧 `ttl` 字段**尚未实现**。

```go
type Secret struct {
    Name      string
    Type      string // Phase 1 仅 ssh_deploy_key（服务端生成）
    CreatedAt string
    Encrypted []byte // AES-GCM（主密钥 conf/secret.key，0600；Phase 2 可换 age）
    RefCount  int
}

type Environment struct {
    Name      string
    Image     string
    Resources struct{ Cpu uint; Mem, Disk string }
    Project   struct {
        Url, Ref, Path, PostCreate string
        Auth struct{ Type, SecretRef string }
    }
    SSHKeys   []string
    Instance  string // 关联实例 UUID/名称
    TTL       string
    CreatedAt string
    ExpiresAt string
    Labels    map[string]string
}
```

文件：`environments.json`、`secrets.json`（内容加密，`0600`）；实例侧沿用 §5.5 的 labels/ttl 字段。

#### 5.9.6 端到端流程

1. 注册镜像（M3），声明 `init` 能力。
2. 创建 Secret（生成型返回公钥，用户加到 git 仓库 Deploy Keys）。
3. `POST /environment` → 宿主机 `git ls-remote` 预检（失败 422）→ 异步任务。
4. 任务：linked clone 实例 → 生成 cloud-init（用户 pub-key + 项目凭据 + clone/`postCreate` 脚本）→ 启动。
5. 等待就绪（state + SSH 端口 + 注入校验）→ 发 `environment.ready`；`GET /environment/{id}/log` 轮询 `bootstrap.state=done` 确认 clone 与 `postCreate` 真正完成。
6. `GET /environment/{id}/ssh` 返回连接信息；用户 `ssh` 进入，项目已在 `project.path`。
7. TTL 回收（未实现）或手动删除；失败时 `forensics` + `environment.failed`，错误信息包含 git/clone 失败原因。

#### 5.9.7 代码落点

| 能力 | 文件 |
| --- | --- |
| Secret 加密存储 | 新 `pkg/service/secret.go`、新 `pkg/schema/secret.go`、新 `pkg/http/api/secret.go` |
| 项目模型/预检/脚本 | 新 `pkg/bootstrap/`（`ls-remote` 预检、脚本渲染）、新 `pkg/schema/environment.go`、新 `pkg/http/api/environment.go` |
| 注入路径 | `pkg/cloudinit/`（用户 SSH key、deploy key、clone 脚本）、`pkg/http/api/environment.go` |
| SSH 接入 | `pkg/http/api/environment.go`、`pkg/http/api/proxy.go`、`cmd/lightstar/main.go`（`--public:host`） |
| starctl | `cmd/starctl/`（`secret`/`environment` 子命令） |

#### 5.9.8 验收（本需求）

| 场景 | 期望 |
| --- | --- |
| cloud-init 镜像 + 公开仓库 + 用户公钥 | 创建后 ≤ 60s 返回 ssh 命令；登录成功；项目在指定路径；`git log` 正常 |
| cloud-init 镜像 + 私有仓库 + deploy key | 同上；`git fetch` 成功；日志/审计/事件中无密钥内容 |
| 非 cloud-init 镜像（含仅 qemu-guest-agent） | 创建前 422，错误信息指出需使用带 cloud-init 的镜像 |
| 删除环境 | 实例、端口映射、临时 ISO、凭据临时拷贝全部清理；TTL 到期同样生效（TTL 未实现） |

#### 5.9.9 风险与安全

| 风险 | 缓解 |
| --- | --- |
| 凭据泄露 | Secret 加密存储；API 不可回读；guest 内 clone 后删除；审计只记 secretRef |
| deploy key 进入日志 | 日志、审计、事件、forensics 包统一脱敏 |
| 公网 SSH 暴露 | 端口映射默认监听 `0.0.0.0`（所有网卡），应改为 `127.0.0.1` 或配合防火墙；WebSSH 仅经授权隧道；`LIGHTSTAR_PUBLIC_HOST` 显式开启外部地址 |
| git 预检绕过 | 预检与真实 clone 使用同一凭据解析逻辑 |
| 镜像无初始化能力 | 镜像元数据声明 + 创建前校验 + 明确错误 |
| 长时间 clone 阻塞 | 引导在 guest 内异步执行；任务进度通过 guest-exec 轮询/SSH 探测推进 |

### 5.10 实现状态（v0.13）

> M1–M6、M15/M16 与 AI 控制循环所需的环境事实层（诊断、日志索引、漂移、证据包、事件水位）已落地；实现遵循"现有 `/api` 保持不变，新能力只在 `/api/v1`"的约定。未实现项在表末单列，避免与已交付能力混淆。

| 能力 | 状态 | 入口/文件 | 验证方式 |
| --- | --- | --- | --- |
| API Token | ✅ | `pkg/service/tokens.go`、`pkg/http/api/token.go` | Bearer 认证、scope、撤销立即生效；落盘只存 sha256；审计记为 `token:<name>` |
| `/api/health`、`/api/v1/health` | ✅ | `pkg/http/api/health.go` | 公有 liveness 免认证；v1 返回 libvirt 可达性与 token 数 |
| v1 错误码 | ✅ | `pkg/http/api/utils.go`（`ErrorJson`） | 400/401/403/404/409/422 统一 `{"error":{"code","message"}}` |
| labels | ✅ | `pkg/service/instancemeta.go`、`pkg/http/api/labels.go` | `instances.json` 持久化；`?label=k=v,k2` 过滤；保留前缀拒绝 |
| 按名查询 | ✅ | `GET /api/v1/instance/by-name/{name}` | 命中 200；不存在 404；越权 403 |
| 幂等 | ✅ | `pkg/http/api/idempotency.go` | `Idempotency-Key` 重放；同 key 不同 body → 409；进程内 24h、仅缓存 2xx |
| 批量 + task | ✅ | `POST /api/v1/instance/batch`、`pkg/task`、`GET /api/v1/task[/{id}]` | 202 + `taskId`；进度、items、失败原因；上限 50 台 |
| 事件骨架 | ✅ | `pkg/event`、`GET /api/v1/events`（SSE） | 回放最近 10 条 + 实时推送；事件是"通知"，状态仍以 API 为准 |
| 镜像库 | ✅ | `pkg/storage/image.go`、`pkg/service/catalog.go`、`/api/v1/image`、`/api/v1/instance/{id}/export` | 注册时校验格式（qcow2/raw）与 sha256；列表/详情/删除；被模板引用时拒绝；关机客户机磁盘可展平为独立 qcow2 并注册为镜像（不支持运行中导出） |
| 模板 | ✅ | `/api/v1/template`、`pkg/schema/template.go` | 默认 CPU/内存/初始用户；`protected` 与"被实例引用"双重保护 |
| 克隆 | ✅ | `/api/v1/instance` 的 `template`/`clone` 字段、`create.go` | `linked` 复用 qcow2 backing；`full` 走 `qemu-img convert`；与显式 disks 互斥 |
| cloud-init 注入 | ✅ | `pkg/cloudinit/`、`Instance2XML` | NoCloud seed ISO（`genisoimage`/`mkisofs`/`xorriso`）；`sshKeys`/`hostname`/`userData` 合并；seed 作为 cdrom 并在删除时清理 |
| guest agent | ✅ | `pkg/compute/agent.go`、`Instance2XML` | 默认 `org.qemu.guest_agent.0` 通道；`domifaddr --source agent` 取 IP |
| 就绪状态 | ✅ | `GET /api/v1/instance/{id}/status`、`starctl guest wait` | agent IP → DHCP lease 回退；SSH 22 探测；首次 ready 发 `instance.ready` |
| Dashboard 自动化菜单 | ✅ | `static/js/container/automation.js`、`static/js/container/users.js`、`static/js/widget/user/tokenspage.js`、`static/js/lib/permission.js` | 统一 **Automation** 菜单 + 子菜单：Templates / Images / Environments / Deploy Keys / Tasks；API Token 管理合并到 **用户 → 访问令牌**（`#/users?tab=tokens`，可按 owner 过滤并支持深链接） |
| Token 权限组与 guest Token 自动化 | ✅ | `pkg/service/tokens.go`、`pkg/http/api/utils.go`、`static/js/lib/permission.js`、`pkg/http/static/ui/index.html` | 预设 `instance-read`/`instance-write`/`catalog-read`/`catalog-write`/`node-service` 展开为细粒度 scope，令牌存展开结果、API 返回 `groups`；Token 会话在 `/api/me`、`/api/hyper` 与 `<hyper scopes groups>` 暴露权限；guest Token 可见自动化中心并按 scope 控制标签/写操作，密码 guest 不变 |
| Dashboard 诊断面板 | ✅ | `static/js/widget/instance/diagnostics.js`、`static/js/api/automationapi.js` | 客户机操作栏与项目环境详情打开 **诊断**：判定、日志（sha256/查看/下载）、漂移、证据包（采集/条目下载/二次确认删除）；所有 API 文本按纯文本转义 |
| Dashboard 创建集成 | ✅ | `static/js/widget/instance/instancecreate.js`、`static/js/api/instanceapi.js` | 创建实例时可选模板、传 SSH 公钥/用户/hostname；创建后轮询就绪并提示 SSH 地址 |
| SSH 接入信息 | ✅ | `GET /api/v1/instance/{id}/ssh`、`starctl guest ssh` | 返回 user/ip/port、ssh 命令、config 片段、WebSSH 链接；登录用户从模板推断 |
| 端口映射 | ✅ | `pkg/portmap`、`/api/v1/instance/{id}/portmap` | 用户态 TCP 转发（监听默认 `0.0.0.0`，端口池 9000–9999）；实例删除/重启换 IP 自动清理；`connectHost` 在通配绑定时回落 `127.0.0.1` |
| WebSSH | ✅ | `/static/sshy`、`/ext/ws/proxy` 授权 | 浏览器内 E2E SSH；支持密码 / 私钥（Ed25519、RSA）登录；ws 目标限制为当前用户可访问实例的地址 |
| Dashboard SSH 面板 | ✅ | `static/js/widget/instance/sshinfo.js` | 就绪状态、命令复制、WebSSH、端口映射增删 |
| Deploy key 凭据 | ✅ | `pkg/service/secret.go`、`/api/v1/secret` | ed25519 OpenSSH 私钥（纯 Go 生成，ssh-keygen 可读）；AES-GCM 落盘；API 只返回公钥 |
| 项目预检 | ✅ | `pkg/bootstrap/bootstrap.go` | 建机前 `git ls-remote` 校验 URL/凭据并采集 known_hosts；失败即 422 |
| 项目环境 | ✅ | `/api/v1/environment`、`pkg/service/environment.go` | 镜像 → linked clone → cloud-init 写入 deploy key/known_hosts 并 clone + postCreate → 返回 SSH bundle；删除环境回收客户机 |
| 引导日志 | ✅ | `/api/v1/environment/{name}/log`、`pkg/compute/instanceXML.go` | 实例 XML 增加 `<serial><log>`，引导输出与阶段标记经串口写入宿主侧 `console.log`；CLI `environment log --follow` 与 Dashboard 复用，无需客户机 agent |
| 环境诊断 | ✅ | `pkg/diagnostics`、`/api/v1/instance/{id}/diagnostics`、`/api/v1/environment/{name}/diagnostics` | 稳定词表 `errorClass`/`stage`/`exitCode`/`envSide`/`suggestedAction`；只判环境侧，clone/post-create 失败标 `envSide:false`；首次发现故障发 `instance.failed` |
| 日志索引 | ✅ | `pkg/http/api/v1_logs.go`、`GET /api/v1/instance/{id}/logs[/{name}]` | console/bootstrap 引用带 `sha256`/`size`/`firstSeen`/`updatedAt`；下载头 `X-LightStar-SHA256`，支持 `?bytes=` 尾部窗口 |
| 配置漂移 | ✅ | `pkg/http/api/v1_diff.go`、`GET /api/v1/instance/{id}/diff` | 持久化定义与运行态 domain 的结构化差异（磁盘/网卡/通道/串口）与 checks（guest agent/console/cloud-init seed） |
| 证据包 / forensics | ✅ | `pkg/evidence`、`pkg/http/api/v1_bundle.go`、`POST /api/v1/instance/{id}/bundle\|forensics` | 快照 id + 脱敏 XML + 串口/引导日志 + 就绪事实 + 诊断；每条 sha256；存放在 `<conf>/bundles`，保留最近 200 个，可 `DELETE /api/v1/bundle/{id}` |
| 事件水位 | ✅ | `pkg/event`、`GET /api/v1/events` | 事件带 `id`/`seq`；SSE 输出 `id:`，支持 `Last-Event-ID`/`?lastEventId=` 续传，未知水位先发 `stream.reset` |
| CLI 环境命令 | ✅ | `cmd/starctl/environment.go`、`cmd/starctl/facts.go` | `secret create/list/delete`、`environment create/list/show/ssh/wait/log/delete`；新增 `guest diagnostics/logs/log/diff/bundle/bundles` 与 `environment diagnostics/diff/bundle/bundles` |
| starctl 透传 | ✅ | `cmd/starctl/automation.go` | `token create/list/delete`、`health`、`task show/list`、`--token`/`LIGHTSTAR_TOKEN` |
| 兼容性 | ✅ | 现有 `/api`、既有 `starctl` 命令 | `go build`、`go vet`、`go test ./...`、`-race`（新包）全绿 |
| TTL / renew / janitor / gc | ❌ 未实现 | — | `tests/scenarios/automation/gaps.sh` 探测 404；无 `ExpiresAt`、无 `pkg/janitor` |
| 按 label 批量删除 | ❌ 未实现 | — | 无 `DELETE /api/v1/instance` |
| worker 队列 / 并发上限 | ❌ 未实现 | — | 任务按请求直接启动 goroutine，无队列 |
| webhook | ❌ 未实现 | — | 当前只有 SSE |
| Prometheus `/metrics` | ❌ 未实现 | — | 无路由，指标仅在内存 |

**实现边界（与设计的差异，后续阶段收敛）**：

- TTL/renew/janitor/gc、按 label 批量删除、worker 队列、webhook、Prometheus `/metrics` **尚未实现**，不在当前版本能力承诺内。
- 幂等缓存是进程内的，重启后丢失；资源级去重仍由 name 唯一性兜底。
- Token 由管理员创建，可指定任意已有账号为 owner（用户管理 → 访问令牌，或 `POST /api/v1/token` 的 `user` 字段）；创建时可用权限组（`instance-read`/`instance-write`/`catalog-read`/`catalog-write`/`node-service`）代替细粒度 scope，服务端展开后存储并返回 `groups`。令牌所有者可用它登录 Dashboard（登录页访问令牌模式 / HTTP Basic / cookie 会话），会话携带 token scope 并在吊销或过期后失效；guest 名下 Token 可在本地 `/api/v1` 按 scope 管理 catalog/secret，非 Token 会话仍要求管理员角色。Token 管理本身仍要求 `admin` scope；`template:r`/`image:r` 暂不限制读取（读接口对已认证身份开放）。
- 实例 metadata 使用 `instances.json` 侧车文件，尚未同步 libvirt `<metadata>`（避免改动 libvirt XML 语义，M7/M9 再评估）。
- 事件不持久化、不跨节点，但环形缓冲区内的水位可用 `Last-Event-ID` 续传；批量任务串行执行，**worker 队列/并发上限尚未实现**。
- `starctl` 已补齐 `guest wait`/`forensics`（`guest bundle`）以及诊断、日志、漂移命令。
- 镜像注册只引用数据存储内已有文件；删除镜像只注销记录，文件保留，避免误删共享镜像。
- `full` 克隆依赖宿主机 `qemu-img`（容器镜像与二进制安装已包含）。
- 从模板创建时不能同时指定 disks；额外磁盘后续用 `guest disk add` 追加。
- cloud-init seed 依赖宿主机 `genisoimage`（Docker 镜像已安装；二进制安装需自行安装）；也可用 `cloudInit.seedIso` 指定预生成的 seed。
- 目标镜像需内置 cloud-init 与 sshd；guest agent 可选，缺失时 IP 回退到 NAT DHCP lease。
- 端口映射是进程内状态，服务重启后需要重建；实例重启换 IP 时会清掉旧映射。
- WebSSH 目前仅支持本地节点；跨节点的 ws 代理需要后续阶段扩展（由[多节点管理](multi-node-management.md)的设计覆盖）。
- `/ext/ws/proxy` 只允许连接到当前用户可访问实例的 IP，管理员同样受限，避免 SSRF。
- 项目环境创建依赖宿主机 `git`/`openssh-client`/`genisoimage`；客户机镜像需 cloud-init + sshd，bootstrap 会尝试安装 `git`。
- deploy key 在首次 clone 后删除，环境内后续 `git pull` 需要重新配置；仓库克隆完成与否不进入 ready（ready 仅表示 SSH 可达）。
- 目前仅支持 SSH deploy key 认证；PAT/用户自带私钥与 TTL 回收留到后续阶段。
- cloud-init seed ISO 在实例生命周期内保留且包含 deploy key；bootstrap 还会把 key 安装到登录用户 `~/.ssh` 并保留。应使用只读可轮换的 Deploy Key，环境删除后确认清理。
- `/api/v1` 不参与 GET 响应缓存（自动化语义与 SSE 需要实时）。Token 身份在 `/api/v1` 按 scope 授权（含 guest 所属 Token）；完整的多租户 guest v1 权限矩阵留到 M10。

**快速试用**：

```bash
# 1) 创建 token（Basic 管理员；token 明文只返回一次）
starctl token create ci --scope instance:rw --expires 24h
export LIGHTSTAR_TOKEN=lst_...

# 2) 健康检查
curl https://lightstar/api/health
starctl health

# 3) 标签过滤与按名查询
starctl --json guest list | jq '.items[] | select(.labels["ci-run"]=="123")'
curl -H "Authorization: Bearer $LIGHTSTAR_TOKEN" \
  'https://lightstar/api/v1/instance?label=ci-run=123'
curl -H "Authorization: Bearer $LIGHTSTAR_TOKEN" \
  https://lightstar/api/v1/instance/by-name/ci-123-1

# 4) 镜像与模板
starctl image register ubuntu-24.04 --datastore datastore@01 --file ubuntu.qcow2 \
  --os-family ubuntu --user ubuntu
starctl template create ubuntu --image ubuntu-24.04 --protected
starctl guest create ci-123-1 --template ubuntu --start --wait \
  --ssh-key ~/.ssh/id_ed25519.pub --label ci-run=123

# 5) 批量创建（异步任务；模板字段与 POST /api/instance 相同）
curl -H "Authorization: Bearer $LIGHTSTAR_TOKEN" -H 'Content-Type: application/json' \
  -X POST https://lightstar/api/v1/instance/batch \
  -d '{"count":3,"namePrefix":"ci-123-","labels":{"ci-run":"123"},"start":false,
       "template":{"maxCpu":2,"maxMem":2097152}}'
starctl task list
starctl task show <taskId>

# 6) 事件流（SSE）
curl -N -H "Authorization: Bearer $LIGHTSTAR_TOKEN" https://lightstar/api/v1/events
```

---

## 6. Phase 2 / Phase 3 预览

### Phase 2：多租户、网络与生态（约 4–6 周）

- **多租户**：项目/命名空间、配额（vCPU/内存/磁盘/实例数/端口映射数/快照数）、角色扩展（operator/developer/viewer）、LDAP/OIDC。
- **网络**：静态 IP/DHCP 保留、内置 DNS 名、每测试隔离网络自动创建（网段/端口段池）、VLAN 网络模式。
- **快照增强**：live/内存快照（`--live --memspec`）、测试前自动打点、快照链合并与清理。
- **测试编排（Changelog 级新能力）**：`POST /api/v1/sandbox`——一次调用创建「网络 + N 台 VM + 等待全部 ready」，返回拓扑与 IP 列表；`DELETE` 整体回收。这是相对通用 IaaS 的差异化点。多节点场景由 PolarStar 承担：`POST /api/v1/cluster/environments` + `ct-` 任务 + 拓扑段，见[多节点自动化与拓扑环境](automation-multi-node.md)（Phase A 单成员 → Phase C 跨节点 VXLAN）。
- **生态**：OpenAPI 3 + Go/Python SDK、pytest 插件（fixture 自动建删）、Terraform provider（instance/template/network/volume/snapshot）、Ansible collection、GitHub Actions action。

### Phase 3：开发工作站体验（约 4–6 周）

- 显示与外设：SPICE Web 控制台接线、USB 重定向、音频、剪贴板/文件传输、virtiofs 共享文件夹、多显示器。
- 硬件：GPU/PCI passthrough（通用 `hostdev` API，复用 `HostDevXML`）、vGPU(mdev)、nested 虚拟化开关、NUMA/pinning/hugepages/IOPS 限速。
- 使用策略：定时开关机、空闲休眠、按用户持久化家目录、快照一键回滚、备份/导出 OVA、live migration。
- 身份与会话：SSO、会话录制（审计增强）。

---

## 7. 附录

### A. 目标 CI 使用流程（Phase 1 验收脚本形态）

> 以下是**目标形态**，不是当前可执行脚本：`--ttl`/`guest remove --label`/`/metrics` 依赖尚未实现的 TTL、按 label 回收与指标导出。

```bash
# 1) 管理员一次性配置：创建 CI Token、注册模板
curl -u admin:"$PW" -X POST https://lightstar/api/v1/token \
  -d '{"name":"ci","scope":["instance:rw","template:r"],"expires":"168h"}'
starctl template create ubuntu-24.04 \
  --image ubuntu-24.04-server-cloudimg-amd64.qcow2 \
  --os-family ubuntu --user ubuntu --disk 10GiB

# 2) CI 每次运行：起 3 台，注入 key，打标签，2 小时 TTL
export LIGHTSTAR_TOKEN=...
starctl guest create --template ubuntu-24.04 --count 3 --name-prefix ci-123 \
  --ssh-key ~/.ssh/id_ed25519.pub --ttl 2h --label ci-run=123 --wait ready --json

# 3) 访问：端口映射 / 浏览器 SSH
starctl guest portmap ci-123-1 --guest-port 8080
starctl guest ssh ci-123-1

# 4) 失败留现场（仅在测试失败时）
starctl guest forensics ci-123-1 --json

# 5) 清理：按标签批量删除，或等 TTL 自动回收
starctl guest remove --label ci-run=123 --confirm
```

**预期**：创建到 `ready` ≤ 60s（KVM + cloud 镜像）；SSH 可达；端口可访问；删除后无残留；`/metrics` 中实例状态归零。

#### A.2 项目开发环境

```bash
# 1) 生成 deploy key：把返回的 publicKey 加到 git 仓库的 Deploy Keys
starctl secret create gh-deploy --type ssh_deploy_key --json

# 2) 创建项目环境：镜像 + 项目 + 用户公钥 + TTL
starctl environment create myapp-dev \
  --image ubuntu-24.04 \
  --project git@github.com:org/repo.git --ref main \
  --auth ssh_deploy_key:gh-deploy \
  --ssh-key ~/.ssh/id_ed25519.pub --ttl 8h \
  --wait ready --json

# 3) 取 SSH 接入方式（命令 / config 片段 / WebSSH 链接）
starctl environment ssh myapp-dev
# ssh -p 9000 ubuntu@lightstar.example.com
# 或者：ssh -F <(starctl environment ssh-config myapp-dev) myapp-dev
```

**预期**：创建后 ≤ 60s 返回可用的 ssh 命令；登录后项目已在 `~/repo`；私有仓库 `git fetch` 成功；删除环境后实例、端口映射、临时 ISO、凭据临时拷贝全部清理；日志与审计中不含密钥内容。

### B. 任务与事件 schema

```json
// Task
{"id":"t-01H...","op":"instance.create","target":"ci-123-1","state":"done",
 "progress":100,"error":"","startedAt":"2026-12-06T20:00:00+08:00",
 "finishedAt":"2026-12-06T20:00:12+08:00"}

// Event（SSE data）
{"type":"instance.ready","id":"e-...","time":"2026-12-06T20:00:20+08:00",
 "node":"localhost","instance":{"uuid":"...","name":"ci-123-1",
 "ip":"10.0.0.12","labels":{"ci-run":"123"}}}
```

事件类型：`instance.created`、`instance.ready`、`instance.failed`、`instance.expired`、`instance.deleted`、`task.finished`、`bundle.created`。**`instance.expired` 依赖尚未实现的 TTL/janitor**；每条事件带 `id`/`seq`；SSE 消费方可用 `Last-Event-ID` 续传，水位滚出环形缓冲区时先收到 `stream.reset`。

### C. 标签与 TTL 约定

> **本节 TTL 约定为规划，尚未实现**；标签部分已实现。

- 标签键：小写字母/数字开头，可含 `.` `_` `/` `-`，≤ 63 字符；值 ≤ 255 字符；≤ 32 对。
- 保留前缀 `lightstar.io/` 由系统写入（如 `lightstar.io/template`、`lightstar.io/ttl`）。
- `ttl`：Go duration（`30s`/`2h`/`168h`）或秒数；最短 60s，最长 30 天；续期不能超过创建后 30 天。
- 过期回收顺序：停止 → 删除端口映射/临时 ISO → 删除磁盘 → 删除 VM 定义 → 写审计/事件。

### D. 安全与审计

- Token：只存 sha256；scope 最小化；吊销立即生效；审计记录 `token:<name>`。
- cloud-init：user-data 可能含敏感信息，只落 VM 目录（`0600`），不进应用日志/审计/事件。
- 端口映射：默认监听 `0.0.0.0`（所有网卡）；对外部署应改为 `127.0.0.1` 或配合防火墙，并记录审计。
- WebSSH：仅 owner/admin；审计 `console.open`，新增 `type=ssh`；空闲超时。
- forensics 诊断包可能含敏感内容：默认仅 admin/owner 可下载，路径不进入公开列表。

### E. 兼容与迁移

- 现有 `/api/*`、`starctl` 旧命令、审计字段保持兼容；Phase 1 只新增。
- 新元数据（labels/owner）写入侧车文件；ttl 与 libvirt `<metadata>` 同步尚未实现。旧实例读取时缺失字段按空值处理。
- 升级不要求停机；janitor（规划）只处理带 `expiresAt` 的实例，不触碰存量 VM。

---

## 8. 变更记录

| 版本 | 日期 | 变更 |
| --- | --- | --- |
| v0.1 | 2026-12-06 | 首版：定位、现状盘点、缺口、Phase 1 MVP 详设、Phase 2/3 预览 |
| v0.2 | 2026-12-06 | 新增 §5.9：项目（git 认证）+ 镜像 + SSH pub-key → 远程 SSH 的需求走查；新增 M15 项目引导、M16 凭据存储与 M8 里程碑 |
| v0.3 | 2026-12-06 | 按决策收敛：仅支持 cloud-init 镜像（不做运行期注入）、凭据仅自动生成 deploy key；更新 M4/§5.9 与验收、风险、范围 |
| v0.4 | 2026-12-06 | M1、M2 已实现：API Token/health/v1 契约、labels/按名/幂等/批量/task/事件骨架；新增 §5.10 实现状态 |
| v0.5 | 2026-12-06 | M3 已实现：镜像库、模板、linked/full clone；更新 §5.10 与 CLI 示例 |
| v0.6 | 2026-12-06 | M4 已实现：cloud-init NoCloud 注入 SSH 公钥、guest agent、status/就绪、`guest wait`；更新 §5.10 |
| v0.7 | 2026-12-06 | 新增 Dashboard Automation 统一菜单与子模块（模板/镜像/令牌/任务），创建实例支持模板与 cloud-init SSH 公钥；更新 Dashboard 指南 |
| v0.8 | 2026-12-06 | M5 已实现：SSH 接入信息、端口映射（用户态转发）、WebSSH（sshy + ws 授权）、`--public:host`、Dashboard SSH 面板与 starctl 命令 |
| v0.9 | 2026-12-06 | M15/M16 已实现：deploy key、git 预检、项目环境（cloud-init clone/postCreate）、CLI environment/secret 子命令；README 与 CLI 文档更新 |
| v0.10 | 2026-12-08 | WebSSH 支持私钥登录：浏览器内解析 Ed25519/RSA 私钥并签名（私钥不上传），登录页支持密码/私钥切换与终端交互回退，`webssh` 链接带用户名提示 |
| v0.11 | 2026-12-08 | 项目环境新增引导日志：引导输出与阶段标记写入串口，宿主侧保留 `<guest>/console.log`，`GET /api/v1/environment/{name}/log` 读取该文件；新增 `starctl environment log --follow` 与 Dashboard「查看引导日志」，不依赖客户机 agent |
| v0.12 | 2026-12-10 | 补齐 AI 控制循环所需的环境事实层：诊断（error_class/suggested_action）、日志索引与 sha256、持久化/运行态漂移、证据包与 forensics（快照+脱敏 XML+日志+诊断）、事件 `id`/`Last-Event-ID` 续传；新增 starctl/Python SDK/自动化场景 |
| v0.13 | 2026-12-13 | 按代码校正实现状态：TTL/renew/janitor/gc、按 label 批量删除、worker 并发队列、webhook、Prometheus `/metrics` 标注为未实现；端口映射默认监听统一为 `0.0.0.0`（`connectHost` 通配时回落 `127.0.0.1`）；删除 `keepUntil` 等未实现描述；同步 §5.1/§5.3/§5.4/§5.5/§5.7/§5.9/附录与 §5.10 |
