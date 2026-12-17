# LightStar / PolarStar 能力补齐建议

> 状态：分析稿 v0.1（2026-12-13）
> 基线：LightStar 2.0.2（HEAD `96ad7550`）+ 工作区未提交的 PolarStar 增量
> 目的：在“面向 AI 自动化测试的产品化能力”基线交付之后，回答两个产品下一批该补什么、为什么、按什么顺序。
> 语言：本文档仅有简体中文版本。API 路径、字段与代码标识保持英文。
> 关联：[产品路线图](product-roadmap.md)、[自动化 skill](automation/SKILL.md)、[多节点统一管理](multi-node-management.md)、[多节点自动化与拓扑环境](automation-multi-node.md)、[AI 原生测试与交付](ai-native-test-delivery.md)

---

<!-- TOC -->
## 目录

- [0. 一页纸结论](#0-一页纸结论)
- [1. 基线：已经交付的产品化能力](#1-基线已经交付的产品化能力)
  - [1.1 LightStar 节点](#11-lightstar-节点)
  - [1.2 PolarStar 管理面（含未提交增量）](#12-polarstar-管理面含未提交增量)
  - [1.3 基线边界与文档漂移](#13-基线边界与文档漂移)
- [2. LightStar：下一批能力](#2-lightstar下一批能力)
  - [2.1 运行生命周期闭环（P0/P1）](#21-运行生命周期闭环p0p1)
  - [2.2 运行产物与结果（P0/P1）](#22-运行产物与结果p0p1)
  - [2.3 网络与拓扑（P0/P1）](#23-网络与拓扑p0p1)
  - [2.4 可观测性（P0/P1）](#24-可观测性p0p1)
  - [2.5 治理、多租户与安全（P0/P1）](#25-治理多租户与安全p0p1)
  - [2.6 快照、镜像与计算能力（P2）](#26-快照镜像与计算能力p2)
  - [2.7 契约与生态（P1/P2）](#27-契约与生态p1p2)
- [3. PolarStar：下一批能力](#3-polarstar下一批能力)
  - [3.1 放置与准入（P0/P1）](#31-放置与准入p0p1)
  - [3.2 身份委托与权限边界（P0/P1）](#32-身份委托与权限边界p0p1)
  - [3.3 集群任务与事件（P1）](#33-集群任务与事件p1)
  - [3.4 拓扑环境 Phase B/C/D（P1/P2）](#34-拓扑环境-phase-bcdp1p2)
  - [3.5 目录与凭据分发（P1）](#35-目录与凭据分发p1)
  - [3.6 集群事实与可观测（P1/P2）](#36-集群事实与可观测p1p2)
  - [3.7 韧性与规模化（P2）](#37-韧性与规模化p2)
- [4. 交付工程：对外产品化的硬门槛（P0）](#4-交付工程对外产品化的硬门槛p0)
- [5. 建议实施顺序](#5-建议实施顺序)
- [6. 需要先做的决策](#6-需要先做的决策)
- [7. 按场景收口：开发环境 vs AI 自动化测试](#7-按场景收口开发环境-vs-ai-自动化测试)
- [附录 A. 审计口径](#附录-a-审计口径)
<!-- /TOC -->

## 0. 一页纸结论

**已经交付的产品化基线**（截至 2026-12-13）：LightStar 单节点已具备 `/api/v1` + 限权 Token、镜像/模板、cloud-init 项目环境与 bootstrap、SSH/端口映射/WebSSH、环境事实层（诊断、日志 SHA-256、配置漂移、证据包、事件水位）、任务/批量/幂等，以及自动化 skill 和 CLI/Python SDK/Dashboard。PolarStar 已具备独立进程/容器（10011）、节点注册与探测、service token 与 legacy 只读接入、聚合读（cache/stale/partial）、facts、通用写代理、生命周期状态动作、`cluster:r/rw`、独立 Dashboard/CLI，以及 Phase A 单成员集群环境 + `ct-` 任务；工作区未提交增量包括 catalog sync、manager 审计、guest console/SSH 授权与 manager 本地 owner 账本。

**判断**：底座已经“能用”，但距离“AI 可以无人值守、可治理、可集群编排、可对外交付”还有四类缺口：

1. **运行闭环**：创建之后没有 TTL/回收/取消/失败补偿。AI 每失败一次就可能泄漏一套环境，Phase 1 的“0 残留”尚未成立。
2. **运行产物**：测试报告、JUnit、截图、覆盖率仍靠 SSH/rsync 手工捞取；平台没有一等公民的“运行结果/产物”契约，AI 无法机器可读地收口。
3. **集群编排**：PolarStar 目前是“聚合视图 + 代理 + 单成员环境”，还不是带放置、幂等、任务/事件、拓扑段的控制面。
4. **可交付性**：没有 CI/发布流水线、版本单一事实源、安全默认值、Prometheus/readiness 与 OpenAPI；功能实现跑在发布工程前面（tag `v2.0.2` 之后已有 44 个提交、106 个文件、约 1.87 万行未发布，69 项工作区改动）。

**最值得先做的 10 件事**（按顺序）：

| # | 事项 | 归属 | 优先级 | 对应缺口 |
| --- | --- | --- | --- | --- |
| 1 | TTL/janitor + v1 删除/按 label 批量回收 + 任务取消 + 失败补偿 | LightStar | P0 | LS-1 |
| 2 | `/metrics`、`/readyz`、每 VM 网络指标与结构化日志 | LightStar | P0 | LS-4 |
| 3 | manager 权限边界修复 + 强制 https/TLS 校验 + catalog sync 私钥链路审计 | PolarStar | P0 | PS-2 |
| 4 | 放置/准入（capacity、drain-aware、`placements.json`）+ manager 幂等键 | PolarStar | P0 | PS-1 |
| 5 | CI + 发布流水线 + 版本单一事实源 + 安全默认值 | 发布工程 | P0 | DE-1/2/3 |
| 6 | 集群事件流 + 集群任务索引/对账/取消 | PolarStar | P1 | PS-3 |
| 7 | 单节点多成员 Sandbox/拓扑 + v1 网络 API + 静态 IP/DNS | LightStar + PolarStar | P1 | LS-3/PS-4 |
| 8 | Ed25519 身份断言 + 授权快照 + 节点终审 | PolarStar | P1 | PS-2 |
| 9 | 运行产物/结果 API + webhook + OpenAPI | LightStar | P1 | LS-2/LS-7 |
| 10 | 项目/配额/多租户 + legacy `/api/*` scope 收口 | LightStar | P1 | LS-5 |

## 1. 基线：已经交付的产品化能力

### 1.1 LightStar 节点

| 能力域 | 已交付（HEAD `96ad7550`） | 关键入口 |
| --- | --- | --- |
| API 契约与认证 | `/api/v1`、Bearer Token（只存 sha256）、scope/权限组、`/api/health`、统一错误体 | `pkg/http/api/v1.go`、`pkg/http/api/token.go`、`pkg/service/tokens.go` |
| 目录与镜像 | 镜像注册/上传/下载/预检、关机客户机磁盘导出为镜像、模板保护、linked/full clone | `/api/v1/image`、`/api/v1/instance/{id}/export`、`/api/v1/template`、`pkg/storage/image.go` |
| 环境创建 | 模板/镜像建机、cloud-init NoCloud 注入 SSH key/deploy key、首启 clone + postCreate、异步任务、引导日志 | `/api/v1/environment`、`pkg/cloudinit/`、`pkg/bootstrap/` |
| 就绪与访问 | status（agent IP→DHCP 回退、SSH 探测）、SSH 接入信息、端口映射、WebSSH、noVNC 控制台 | `/api/v1/instance/{id}/status`、`/api/v1/instance/{id}/ssh`、`pkg/portmap/`、`pkg/http/ext.go` |
| 事实层 | 诊断（errorClass/stage/envSide/suggestedAction）、日志索引与 SHA-256、配置漂移、证据包/forensics、事件水位（`Last-Event-ID`） | `pkg/diagnostics/`、`pkg/evidence/`、`pkg/event/`、`/api/v1/instance/{id}/{diagnostics,logs,diff,bundle}` |
| 自动化语义 | labels、按名查询、`Idempotency-Key`（进程内）、批量创建、任务查询/清理 | `/api/v1/instance/batch`、`pkg/task/`、`pkg/http/api/idempotency.go` |
| 交付配套 | `starctl`、Python SDK、Dashboard 自动化菜单、`docs/automation/SKILL.md` | `cmd/starctl/`、`python/lightstar/`、`docs/automation/` |

### 1.2 PolarStar 管理面（含未提交增量）

| 能力域 | 已交付（HEAD） | 未提交增量（进行中） |
| --- | --- | --- |
| 节点注册与探测 | `nodes.json`、service token（AES-GCM）、`nodeId` 稳定标识、30s 探测、ready/degraded/unreachable、legacy_basic 只读接入 | — |
| 聚合读 | instances/networks/datastores/templates/images/secrets/environments、`timeoutMs`/`fresh`/`partial`/`stale`、跨节点 UUID 解析、`X-LightStar-Request-Id` | — |
| facts 与代理 | `/api/v1/node/facts`（`include=catalog,network,secrets`）、通用写代理、环检测、维护/隔离/legacy 门禁 | 节点镜像二进制导出 `GET /api/v1/node/images/{name}/data` |
| 生命周期 | drain/undrain/maintenance/quarantine/release/disable/enable（管理面状态），typed 写门禁 | — |
| 集群自动化 | 单成员 `cluster/environments` CRUD/clone、`ct-` 任务、节点 automation 联邦、PolarStar Environments 页 | catalog sync（secret/image/template 跨节点复制）、manager 审计页、guest console/SSH 授权、manager 本地 owner 账本 |
| 管理面入口 | 独立 `polarstar` 二进制/容器（10011）、`cluster:r/rw`、独立 Dashboard（Cluster/Guests/Networks/Datastores/Environments/Catalog/Users）、`starctl cluster ...` | Audit 页 |

### 1.3 基线边界与文档漂移

- 本文以**代码为准**，状态口径分三档：**已实现**（HEAD 可运行）、**进行中**（工作区未提交）、**缺失**（无代码/路由/配置）。文档只作线索。
- 设计文档部分内容早于实现，**v0.13 已按代码校正**：`docs/product-roadmap.md` 中 TTL/renew/gc、按 label 批量删除、worker 并发队列、webhook、Prometheus `/metrics` 已标注为未实现；端口映射默认绑定统一为 `0.0.0.0`（`pkg/portmap`），响应 `connectHost` 在通配绑定时为 `127.0.0.1`。仍存在的漂移：`docs/automation-multi-node.md` 称 maintenance 节点未在放置阶段拦截，代码实际已排除。
- `tag v2.0.2` 之后已有 44 个提交和大量未提交改动，但 README/Compose/K8s/Python 仍写 2.0.2，同名镜像被反复重打。版本与发布纪律是第 4 节的第一优先级。

## 2. LightStar：下一批能力

### 2.1 运行生命周期闭环（P0/P1）

| 编号 | 能力 | 现状 | 缺口/建议 | 优先级 |
| --- | --- | --- | --- | --- |
| LS-1a | TTL 与自动回收 | 无 `ExpiresAt`、无 `pkg/janitor`、无 `renew`/`gc` 路由；`tests/scenarios/automation/gaps.sh` 显式探测 404 | 实例/环境增加 TTL；janitor 周期扫描；发 `instance.expired`；支持 `POST /renew`、`POST /gc`；到期回收顺序可审计 | P0 |
| LS-1b | v1 删除与批量回收 | `/api/v1/instance` 只有 GET/POST/by-name/batch；`DELETE /api/v1/instance`、按 label 删除缺失；legacy 删除要求资源归属（或 admin）且实例已关机，且不受 v1 scope 约束 | 增加 `DELETE /api/v1/instance/{id}`（force 语义）与 `DELETE /api/v1/instance?label=...&confirm=true`（默认 dry-run）；环境删除同步清理端口映射/seed ISO | P0 |
| LS-1c | 任务取消与超时 | 运行中的 task 不能删除（`ErrActive`），只能等失败；建机/环境任务无超时取消 | 增加 cancel 语义与超时；取消后执行补偿（删除已创建资源）；批量任务支持 `partialOk`/失败回滚 | P0 |
| LS-1d | 失败补偿 | 环境创建在 guest 已建但后续失败时，除“环境落盘失败”外没有统一回滚；批量创建失败只停不回收 | 把创建流程做成显式事务：失败按“删除实例→清理元数据/端口映射/seed→写审计/事件”补偿；提供 `keep` 选项留现场 | P0 |
| LS-1e | 状态持久化 | 端口映射仅在进程内；幂等缓存仅在进程内 | 端口映射落盘或重建协议；幂等键持久化（至少 24h，支持重启后去重）；事件水位如需跨重启再评估 | P1 |

**验收**：`ttl=30s` 的环境在 60s 内被回收且留下 `instance.expired` 与审计；创建过程中断后无残留 VM/磁盘/端口；cancel 返回终态；重启服务后同一 `Idempotency-Key` 不重复建机。

### 2.2 运行产物与结果（P0/P1）

自动化 skill 的“完成标准”目前要求把 `run.md`/JUnit/日志 `rsync` 回本地，这一步完全落在 agent/CI 侧，平台不感知。对 AI 自动化测试产品，这是“跑完拿不到结果”的最后一公里。

| 编号 | 能力 | 现状 | 缺口/建议 | 优先级 |
| --- | --- | --- | --- | --- |
| LS-2a | 产物 API | 无测试产物上传/列表/下载接口；bundle 只采集宿主侧文件 | 新增运行产物资源（例如 `POST/GET /api/v1/environment/{name}/artifacts`，multipart 上传、sha256、类型、保留期、下载）；或在文档中明确“产物归 AITD 证据库”，但至少要提供稳定的传输/校验通道 | P0 |
| LS-2b | 结构化运行结果 | bootstrap 只有 stage/state/exitCode + 串口文本；业务结果靠 `RESULT rc=N` 行 | 增加结构化结果（JSON schema）：用例数/通过/失败/耗时/失败首条断言/产物引用；与环境、实例、日志 sha256 绑定 | P1 |
| LS-2c | 日志 follow | 环境日志是客户端轮询；console 只有 tail GET | 增加 SSE/流式日志（环境 stage 日志 + console tail），支持断线续读；对 AI 控制循环比轮询更省扇出 | P1 |
| LS-2d | 证据保留与导出 | bundle 保留最近 200 个，无外部对象存储 | 可配置保留策略/导出；与 AITD 证据库的引用格式对齐（bundle id + 条目 sha256） | P2 |

**验收**：一次自动化运行结束后，CI 只调用 API 即可拿到“结果摘要 + JUnit/tar 产物 + 日志引用”，且每项可校验哈希；删除环境后产物/证据仍可回放。

### 2.3 网络与拓扑（P0/P1）

| 编号 | 能力 | 现状 | 缺口/建议 | 优先级 |
| --- | --- | --- | --- | --- |
| LS-3a | Sandbox / 多 VM 拓扑 | 无 `/api/v1/sandbox`；PolarStar Phase B1 已支持 `members[]` 多成员，Phase C 已支持一个共享 VXLAN 网段、静态 IP 和跨节点成员；`links[]`/多网络仍未实现 | 面向 CI 的单次 `sandbox` 入口（隔离网络 + N 台 VM + 等待就绪，返回拓扑与 IP）和整体回收；补齐多网络/链路 | P0 |
| LS-3b | v1 网络 API | 网络创建/查询只在 legacy `/api/network*`（admin）与节点联邦 `/api/v1/node/networks`（service token）；CI Token 无法建网 | 在 `/api/v1` 提供网络 CRUD 与 attach/detach，纳入 `instance:rw`/新 scope；支持“每测试自动建网/回收” | P0 |
| LS-3c | 静态 IP / DHCP 保留 / DNS 名 | 只有 NAT DHCP 与网络级 DNS domain/forwarder；无地址保留与主机记录 API | 地址池/保留、静态 IP 分配、内置 DNS 名（或明确依赖 dnsmasq 配置）；多机测试可直接按名互访 | P1 |
| LS-3d | 拓扑段与跨节点 | Phase C 已实现：PolarStar Create Network 的 VXLAN 网络（节点/子网/MTU/VNI/显式 remote）、`nolearning` VXLAN 设备 + permanent FDB、模板网络下拉、环境静态 IPAM、`/api/v1/node/topology/segments`、失败回收/`partial`；无 links/多段、段状态漂移对账、OpenLAN | 见 PS-4；补齐段状态对账、多网段/链路与 OpenLAN provider | P2 |

**验收**：一次调用得到 `1 client + 1 server + isolated network`，两台互通、按名可达、删除无残留；CI 无需接触宿主机网络命令。

### 2.4 可观测性（P0/P1）

| 编号 | 能力 | 现状 | 缺口/建议 | 优先级 |
| --- | --- | --- | --- | --- |
| LS-4a | Prometheus `/metrics` | 无路由；`pkg/metrics` 只有内存采样（宿主 24h、客户机 1h） | 暴露 `lightstar_instance_state`、CPU/内存/磁盘/网络 IO、task 时长/结果、janitor 回收数、构建信息；按计划拉取 `virsh domstats` 或复用采样 | P0 |
| LS-4b | readiness | `/api/v1/health` 需认证且只返回 libvirt/token；容器/K8s 健康检查用 TCP 或 `/ui/login` | 增加免认证 `/readyz`（libvirt/存储/关键依赖），以及依赖就绪语义 | P0 |
| LS-4c | 每 VM 网络与任务指标 | per-VM 只有 CPU/内存/磁盘 IO，无网络字节；无 task histogram | 补网络 rx/tx 与任务耗时/失败率；接入现有采样周期 | P1 |
| LS-4d | 日志与追踪 | 文本日志、启动截断、无轮转/JSON/request id（manager 有 requestId） | 结构化 JSON 日志 + 请求 id + 轮转；与 PolarStar 的 requestId 对齐 | P1 |

**验收**：Prometheus 可抓取并出实例/任务/janitor 面板；编排器用 `/readyz` 做依赖门禁；一条请求可从审计关联到日志。

### 2.5 治理、多租户与安全（P0/P1）

| 编号 | 能力 | 现状 | 缺口/建议 | 优先级 |
| --- | --- | --- | --- | --- |
| LS-5a | 项目/配额 | 只有 admin/guest 角色 + owner；全仓库无 quota/429 | 项目/命名空间、vCPU/内存/磁盘/实例数/端口映射/快照配额；超额 403/429；配额进入创建与批量路径 | P1 |
| LS-5b | legacy `/api/*` scope 收口 | `pkg/http/server.go` 对 `user.Type=="admin"` 直接放行；admin 属主签发的低权限 Token 可调 legacy 管理面 | 统一“角色 + scope”判定；legacy 写接口按 scope 收敛；保留兼容期与审计告警 | P0 |
| LS-5c | 只读 scope 真正生效 | 读接口不校验 `instance:r`/`catalog:r`（Token 只受认证约束） | 最小权限：facts 消费者只拿 `instance:r`，不能读目录/其他资源；补权限矩阵测试 | P1 |
| LS-5d | 安全默认值 | 默认 HTTP；starctl `--insecure=true`；Python SDK `verify=False`；登录无失败限速 | 安装器生成自签证书并默认 HTTPS；客户端默认校验证书；登录失败限速/锁定；首登强制改密 | P0 |
| LS-5e | 凭据与敏感接口 | deploy key 私钥不可回读是正确设计；未提交增量新增 `GET /api/v1/secret/{name}/private-key`，且 GET 不进审计 | 为私钥导出补审计/最小 scope/短期有效；或改为“导出一次性令牌”；轮换 secret 引用 | P0 |

### 2.6 快照、镜像与计算能力（P2）

| 编号 | 能力 | 现状 | 缺口/建议 | 优先级 |
| --- | --- | --- | --- | --- |
| LS-6a | 在线/自动快照 | 只有关机态磁盘快照；无 `--live/--memspec`、无定时/测试前打点、无链合并 | live/内存快照、测试前自动打点、快照链清理；在 v1 提供快照写 API（当前仅 legacy） | P2 |
| LS-6b | 镜像生命周期 | 注册/上传/下载/预检、关机客户机磁盘导出；删除默认只注销记录；无格式转换、无 GC/版本 | 镜像 GC、引用保护、模板版本、OVA/vmdk 转换（先评估需求） | P2 |
| LS-6c | Windows | 只切 NIC/磁盘总线；无 sysprep/ConfigDrive，cloud-init 不适用 | Windows 无人值守初始化（cloudbase-init/sysprep），否则 AI 无法托管 Windows 测试机 | P2 |
| LS-6d | GPU/PCI/nested/工作站 | `HostDevXML` 仅用于 SRIOV VF；无 GPU/vGPU/nested/USB/virtiofs/定时开关机/OVA 导出/live migration | 按目标场景（AI 推理/嵌套虚拟化）补齐；这是 Phase 3 工作站能力 | P2 |

### 2.7 契约与生态（P1/P2）

| 编号 | 能力 | 现状 | 缺口/建议 | 优先级 |
| --- | --- | --- | --- | --- |
| LS-7a | OpenAPI | 无 OpenAPI/Swagger；契约只存在于 handler 与文档 | `/api/v1`（含 PolarStar `cluster`）OpenAPI 3 + 契约测试；这是 AI 工具调用/代码生成/第三方接入的前置 | P1 |
| LS-7b | webhook | 无 webhook/HMAC；事件仅 SSE + 内存 ring | 事件外推（URL + 过滤 + HMAC + 指数退避）；CI/IM 不需自建 SSE 消费者 | P1 |
| LS-7c | SDK/生态 | Python SDK 覆盖 `/api/v1`，无 PolarStar API、无 PyPI、无 pytest 插件/Terraform/Ansible/GH Action；Go client 已删除但 Makefile/README 仍引用 | 发布 SDK；补 pytest fixture；按需做 Terraform/Ansible/GH Action；修 `make test` 与文档 | P1 |

## 3. PolarStar：下一批能力

### 3.1 放置与准入（P0/P1）

| 编号 | 能力 | 现状 | 缺口/建议 | 优先级 |
| --- | --- | --- | --- | --- |
| PS-1a | 统一创建与放置 | 集群创建要求显式 `node`；环境创建是“catalog 命中优先、否则第一个 ready”；无容量/打分/tie-break/`placements.json` | 硬约束过滤（catalog/network/datastore/capacity/tenant/drain/quarantine/legacy）+ 整数打分 + tie-break；写 `placements.json`；返回放置原因 | P0 |
| PS-1b | 准入预检 | 无 `/api/v1/node/admission`；目标节点缺模板/密钥要等创建失败 | 创建前 admission（无副作用），错误码稳定；`node_catalog_missing.details[]` 可用 | P0 |
| PS-1c | drain 与容量联动 | drain 只改管理面状态，不阻止放置；`capacity/reserved` 只存不算 | drain 排除新放置；容量/预留进入打分与准入；maintenance 节点写拒绝、读保留 | P1 |
| PS-1d | manager 幂等 | manager 环境/目录同步无 `Idempotency-Key`（节点实例创建已有） | 所有集群写支持幂等键并持久化；重试返回首次结果 | P0 |

**验收**：AI 发一次“创建 3 台，随便放”请求可确定性落位并返回原因；节点满/缺目录/在 drain 时被拒绝且可读；重试不产生重复环境。

### 3.2 身份委托与权限边界（P0/P1）

| 编号 | 能力 | 现状 | 缺口/建议 | 优先级 |
| --- | --- | --- | --- | --- |
| PS-2a | manager 权限边界 | `/api/user` 只查 admin 角色不查 scope；admin 名下只读 `cluster:r` Token 可建 admin 用户/读审计 | 管理面接口统一“admin 角色 + admin scope”；或 Token 不继承 owner 的 admin 类型；补权限矩阵测试 | P0 |
| PS-2b | 传输安全 | 允许 `http://` 节点；starctl 默认跳过 TLS；catalog sync 会把私钥/镜像经 manager 转发 | 对外模式强制 https（显式 `--allow-http` 才降级）；starctl 默认校验证书；catalog sync 仅在 TLS/受信链路启用并审计 | P0 |
| PS-2c | 身份断言 | 无 Ed25519 actor assertion、无 `managerEpoch`/jti/aud/TTL | `LIGHTSTAR_ACTOR_ASSERTION=off→warn→enforce` 三步；短 TTL + 单节点 aud + epoch；节点本地校验 | P1 |
| PS-2d | 授权快照与节点终审 | 节点只认 service token，所有代理动作在节点侧等价 admin（R13） | manager 粗过滤 + 授权快照（grants.json）下发 + 节点终审；存量节点 dual-read 迁移 | P1 |
| PS-2e | 节点 `/api/*` scope 化 | 旧 `/api/*` 透传路径 service token 仍等同 admin | 与 PS-2d 同批收回；危险写（destroy/undefine/clean/证据删除）节点本地二次确认 | P1 |
| PS-2f | Token 轮换 | 只能 PATCH 覆盖 token，无轮换/双 key 重叠 | `rotate-credential` + 重叠宽限 + 审计；P3 再做 mTLS | P2 |

### 3.3 集群任务与事件（P1）

| 编号 | 能力 | 现状 | 缺口/建议 | 优先级 |
| --- | --- | --- | --- | --- |
| PS-3a | 集群事件流 | 无 `/api/v1/cluster/events`；节点 `/api/v1/events` 未被订阅 | manager 订阅各节点事件，合并为带 `ce-` id/seq/watermark 的 SSE，支持 `Last-Event-ID` 与 `stream.reset`；断线对账 | P1 |
| PS-3b | 集群任务索引 | `ct-` 复用 manager `tasks.json`；无节点 `t-` 子任务关联；重启无对账；无取消 | 独立集群任务索引（ct- ↔ node/t-），阶段/进度/错误码；取消与补偿；重启后对账 | P1 |
| PS-3c | 双端审计对账 | 节点审计有 requestId；typed 调用（环境创建、生命周期、catalog sync）未统一注入；无 `/cluster/audit` 汇总 | 统一 requestId 注入；汇总视图与 mismatch 检测；外部 sink（P3） | P1 |

**验收**：AI 用事件等待“成员 ready/任务失败”，不再轮询；任务失败/manager 重启后可解释；一次跨节点动作可在两端审计按 requestId 对上。

### 3.4 拓扑环境 Phase B/C/D（P1/P2）

| 编号 | 能力 | 现状 | 缺口/建议 | 优先级 |
| --- | --- | --- | --- | --- |
| PS-4a | Phase B 单节点多成员 | B1 已实现（2026-12-16）：`members[]` 创建/删除/克隆、失败清理；Phase C 的 VXLAN 网络/静态 IPAM 已落地；`links[]`/多 `networks[]` 未实现 | 补齐多网络/链路、拓扑在线校验（ping/SSH）和拓扑详情 | P1 |
| PS-4b | Phase C 跨节点 | 已实现（2026-12-17）：PolarStar Create Network VXLAN、模板选择网络、环境模板解析与静态 IP 分配、显式 remote + `nolearning`、显式跨节点放置、`partial/unknown`、drain 排除、VNI/IPAM 分配/回收；未做 provider 配置切换、节点段状态轮询对账、集群事件 | 补齐段状态对账/漂移修复、放置打分与目录预检、集群事件 | P2 |
| PS-4c | Phase D/Provider | 未开始；无 OpenLAN 代码 | OpenLAN provider 插件、镜像/密钥预热、集群事件/任务持久化增强、多 manager/HA | P2 |

### 3.5 目录与凭据分发（P1）

| 编号 | 能力 | 现状 | 缺口/建议 | 优先级 |
| --- | --- | --- | --- | --- |
| PS-5a | catalog sync 收尾 | 未提交的图片/模板/secret 手动同步；无 CLI/真机 E2E；未接放置预检 | 增加 CLI + 真机场景；幂等/校验和/版本；缺目录时由 placement 自动触发 preheat 或拒绝并给指引 | P1 |
| PS-5b | 密钥分发与轮换 | 同步私钥经 manager；无轮换/过期策略 | 明确数据面例外与审计；deploy key 轮换/吊销；避免私钥落 manager 磁盘 | P1 |
| PS-5c | 镜像预热 | 无放置前预热；跨节点建环境可能因目标节点缺镜像失败 | 放置前 catalog 检查 + 按需同步；大镜像异步预热与进度 | P2 |

### 3.6 集群事实与可观测（P1/P2）

| 编号 | 能力 | 现状 | 缺口/建议 | 优先级 |
| --- | --- | --- | --- | --- |
| PS-6a | 集群事实聚合 | manager 只聚合 instances/network/datastore/catalog/health；诊断/日志/漂移/证据包仍要直连节点 | 明确两种模式：AITD 持只读 Token 直连节点（推荐，已有事实契约）；manager 提供 `/cluster/bundles` 等汇总（按需） | P1 |
| PS-6b | 集群健康/指标/SLO | 只有 `/cluster/health` 与节点 facts；无 `/metrics`/SLO/告警 | 集群级指标（节点容量、任务失败率、事实新鲜度）、SLO 看板、告警规则 | P2 |
| PS-6c | 容量与成本视图 | facts 有 CPU/内存/存储与实例计数；无配额/成本 | 容量仪表盘 + 预留/超卖口径；与放置/配额联动 | P2 |

### 3.7 韧性与规模化（P2）

| 编号 | 能力 | 现状 | 缺口/建议 | 优先级 |
| --- | --- | --- | --- | --- |
| PS-7a | 自助注册/心跳 | 手工 `POST /api/v1/nodes`；无 join token/心跳/bootId 消费/重装识别 | join token + 心跳 + bootId 变化处理 + 凭据轮换；节点重装/漂移可识别 | P2 |
| PS-7b | HA/fencing | 单 manager；无副本/租约/`managerEpoch` | 只读副本 + 单写租约 + epoch fencing；备份/恢复演练；RTO/RPO | P2 |
| PS-7c | 升级与兼容 | 无滚动升级编排/N-1 窗口；能力协商只展示不驱动 | 能力→降级矩阵；drain 后升级；N-1 兼容窗口与版本偏差告警 | P2 |
| PS-7d | 审计外送与 mTLS | 审计单 JSON、上限 2 万条；无外部 sink；无 mTLS | 审计归档/外部 sink；mTLS/证书轮换（P3） | P2 |

## 4. 交付工程：对外产品化的硬门槛（P0）

以下问题不属于“功能路线图”，但不修就不能对外宣称“产品化”。证据来自 2026-12-13 只读审计。

| 编号 | 问题 | 现状证据 | 建议 | 优先级 |
| --- | --- | --- | --- | --- |
| DE-1 | 没有 CI/发布流水线 | `.github/` 只有 `dependabot.yml`；`.travis.yml` 陈旧；`make test` 仍引用已删除的 `pkg/http/client`，会失败 | 加 GitHub Actions：`go build/vet/test -race`、Python/Node 测试、文档链接检查；tag 产出不可变镜像（tag+digest）、checksums、SBOM、release notes | P0 |
| DE-2 | 版本无单一事实源 | `VERSION=2.0.2`，但 tag 之后 44 提交/106 文件；README/Compose/K8s/dist/python 30+ 处手写 2.0.2；同名镜像被反复重打 | 决定下一版本（2.1.0/3.0.0），用生成文件/脚本替代手写字面量；禁止重打同名 tag；写 CHANGELOG | P0 |
| DE-3 | 安全默认值 | 随包固定 admin 密码 `2c814f8fd`；TLS 仅证书存在时启用；starctl 默认 `--insecure=true`；Python SDK `verify=False`；无登录限速 | 首启随机密码/强制改密；安装器生成自签证书并默认 HTTPS；客户端默认校验证书；登录限速/锁定 | P0 |
| DE-4 | 升级/回滚安全 | 认证格式单向（旧二进制读不了新密码）；无升级前备份/健康断言；回滚靠手工恢复 compose+旧镜像 | 升级前自动备份配置+密钥；升级后健康断言；认证格式版本化；演练一次回滚 | P0 |
| DE-5 | 备份/恢复 | 只有文档手工 `tar`；`secrets.json`+`secret.key`、`nodes.json`+`cluster.key` 必须成对 | 提供 `starctl system backup`、`restore`（校验和、版本、RTO/RPO），并纳入升级流程 | P1 |
| DE-6 | 配置校验/迁移 | 部分状态文件损坏仅打错误继续跑，下一次落盘会覆盖；无 schema 版本 | `--check-config`/validate；迁移框架与 dry-run；损坏文件拒绝启动而非静默覆盖 | P1 |
| DE-7 | 可观测性 | 无 `/metrics`/`/readyz`；日志文本、启动截断、无轮转；审计 2 万条单 JSON | 与 LS-4 合并交付；审计归档/外部 sink | P1（LT）/P2（PS） |
| DE-8 | 契约与文档 | 无 OpenAPI；`docs/automation-multi-node.md` 此前未进文档索引（本文已补）；README 仍列已删除的 `pkg/http/client`；`docs/report/*` 有过期描述 | 补 OpenAPI/契约测试；文档索引与链接检查进 CI；版本化文档发布说明 | P1 |

## 5. 建议实施顺序

按“先让 AI 安全跑完一次，再让它跑很多次，最后让它跑在集群上”的顺序，分三波；每波都可独立交付/演示。规模为粗略人日，按 2–3 人并行估算。

### Wave 1：可无人值守地跑完一次（约 3–4 周）

| 交付 | 内容 | 依赖 | 验收 |
| --- | --- | --- | --- |
| 运行闭环 | LS-1a/1b/1c/1d：TTL/janitor、v1 删除/批量回收、任务取消、失败补偿 | 无 | 任意失败/取消/超时后 0 残留；`ttl` 到期自动回收 |
| 可观测 MVP | LS-4a/4b：`/metrics` + `/readyz` | 无 | Prometheus 可抓取；编排器依赖门禁可用 |
| 发布工程 | DE-1/2/3/4：CI、版本单一事实源、安全默认值、升级备份 | 无 | 每次提交自动验证；tag 产出不可变制品；默认部署无固定密码/明文 |
| 集群可重试 | PS-1a/1b/1d：放置/准入/幂等 | 无 | 一次请求确定性落位；重试不重复 |
| 目录分发收尾 | PS-5a/5b：catalog sync CLI + E2E + 审计 | PS-1 | 跨节点建环境不再因缺目录失败；私钥链路可审计 |

### Wave 2：可隔离地编排（约 4–6 周）

| 交付 | 内容 | 依赖 | 验收 |
| --- | --- | --- | --- |
| 运行产物 | LS-2a/2b/2c：产物 API、结构化结果、日志 follow | Wave 1 | CI 只调 API 拿到结果+产物+日志引用 |
| 单节点拓扑 | LS-3a/3b + PS-4a：Sandbox、v1 网络、静态 IP/DNS、Phase B 多成员 | Wave 1 | 一次调用创建多 VM 拓扑并互通、删除无残留 |
| 集群事件/任务 | PS-3a/3b/3c：事件流、任务索引/取消、审计对账 | Wave 1 | AI 用事件等待；任务失败可解释；审计可关联 |
| 安全治理 | LS-5a/5b/5c/5e + PS-2a/2b：配额/项目、scope 收口、只读 scope、私钥审计、manager 边界、TLS | DE-3 | 只读 Token 不能提权/越权；超额创建被拒 |
| 契约 | LS-7a/7b：OpenAPI + webhook | Wave 1 | AI/CI 可从契约接入并接收事件 |

### Wave 3：可规模化交付（约 6–10 周）

| 交付 | 内容 | 依赖 | 验收 |
| --- | --- | --- | --- |
| 身份委托 | PS-2c/2d/2e/2f：actor assertion、grants、节点终审、scope 化、轮换 | PS-3 | 每动作可归因到真实用户/AI actor；危险写可二次确认 |
| 跨节点拓扑 | PS-4b/4c：Phase C VXLAN、Phase D OpenLAN/provider | PS-1/PS-3 | 2+ 节点拓扑互通；节点失联 `partial/unknown` 正确 |
| 韧性 | PS-7a/7b/7c/7d：join/心跳、HA/fencing、升级、审计外送/mTLS | PS-2 | 主备切换 <1min 无重复写；滚动升级无中断；备份可演练 |
| 计算与快照 | LS-6a/6b/6c：live/自动快照、镜像生命周期、Windows | Wave 1 | 运行中打点/回滚；Windows 可无人值守 |
| 生态 | LS-7c + PS-6b/6c：SDK/pytest、集群指标/SLO/容量视图 | Wave 2 | 第三方/AI 框架接入无需读源码 |

## 6. 需要先做的决策

1. **运行产物归谁**：LightStar 做“传输 + 校验 + 保留”，测试域内容（JUnit/归因）归 AITD；还是 LightStar 直接做结构化结果？建议前者，避免把业务判定塞进事实层。
2. **legacy `/api/*` scope 收口方式**：统一“角色 + scope”，还是把低权限 Token 挡在 legacy 面之外？影响兼容期与现有 CI。
3. **集群数据面例外**：catalog sync 让私钥/镜像经 manager 转发是否可接受？若接受，必须强制 TLS + 审计 + 不落盘；否则改为节点间直连或共享存储。
4. **身份断言的落地节奏**：PS-2c/2d 是否与 Phase C 绑定？若延后，需要接受“节点侧唯一身份=service token”，并限制 AI 在集群上的破坏性动作。
5. **危险写的二次确认**：destroy/undefine/datastore clean/证据删除是否要求节点本地确认？这决定 AI 能否完全无人值守。
6. **放置策略输入**：catalog/network/datastore 亲和、容量/预留、tenant 哪些先进入打分？Phase C 前必须定。
7. **版本策略**：现有 44 个提交进 2.1.0 还是 3.0.0？是否承诺 N-1 升级窗口？镜像 tag 是否允许覆盖？
8. **文档与代码的单一事实源**：路线图状态、`automation-multi-node.md` 的 maintenance 描述、端口映射默认绑定等已出现漂移；建议把“状态表由代码/测试生成或 CI 校验”纳入发布流程。

## 7. 按场景收口：开发环境 vs AI 自动化测试

> 本节把前面的能力清单按两条产品线重新归并。**开发环境**指“镜像/项目 → 可 SSH 的持久开发测试机”（路线图目标用户 P2），进阶形态是带 GPU/桌面的工作站（P3）；**AI 自动化测试**指“一次性/批量环境 + 机器可读事实 + 证据 + 编排”（当前主线）。两者共用同一套 `Environment`/`Instance` 模型，建议只增加 `lifecycle: ephemeral|persistent` 与用途标签，不为两条线分叉 API。

| 能力 | 开发环境所需 | AI 自动化测试所需 | 共用点与建议 |
| --- | --- | --- | --- |
| 生命周期 | 持久、停止/挂起/恢复、空闲自动关机、连接即唤醒；不能按 TTL 删除 | TTL/janitor、批量回收、取消、失败补偿 | 同一状态机两种策略；先做 `persistent` 再上 janitor，避免误删开发环境 |
| 访问与网络 | SSH/WebSSH + 稳定 DNS 名 + 端口映射持久化 + 浏览器 IDE/端口暴露 | SSH/端口映射 + 事件/webhook + 拓扑内互访 | 共用 SSH bundle 与 portmap；优先补 DNS 名与映射持久化 |
| 持久化与快照 | 家目录持久化、快照/回滚、共享目录、OVA 导出 | 测试前打点、live/内存快照、证据包 | 共用 v1 快照 API；开发环境更依赖“恢复”，测试更依赖“取证” |
| 项目与凭据 | deploy key 可复用/轮换以支持日常 `git pull`；dotfiles/凭据注入 | deploy key 下发、secret 轮换与清理 | 当前 bootstrap 会把 deploy key 安装到登录用户 `~/.ssh` 并保留；缺少轮换、自动清理和长期凭据管理策略 |
| 计算形态 | GPU/PCI/vGPU、nested（Docker/K8s）、Windows、热插拔 | GPU/Windows 测试目标、嵌套虚拟化 | 共用 hostdev/nested/镜像能力；按测试矩阵决定优先级 |
| 隔离 | 每环境隔离网段、静态 IP/DNS、按需暴露端口 | 每测试隔离网络、Sandbox 多 VM 拓扑、跨节点 VXLAN | 共用 `network` 原语；AI 测试先要 Sandbox/拓扑 |
| 多用户与配额 | 每用户环境数/CPU/内存配额、共享环境/协作者 | 租户隔离、批量配额、限流 | 共用项目/配额模型；当前只有 owner，无项目与配额 |
| 集群 | 跨节点 SSH/控制台、共享 NFS 数据存储亲和、按用户可见 | 放置/准入、集群事件/任务、Phase B/C 拓扑、actor 断言 | PolarStar 同一套编排；开发环境先要“可达与共享存储”，测试先要“放置与事件” |
| 可观测 | 闲置时长、成本、可用性、睡眠/唤醒 | `/metrics`、任务时长/失败率、事实新鲜度、证据覆盖率 | 共用 metrics/readyz 与结构化日志 |
| 集成与契约 | `ssh` 命令/config、IDE 模板、文件传输 | OpenAPI、webhook、SDK/pytest、MCP/工具 schema | 共用 OpenAPI 与事件；开发环境更依赖 SSH/IDE 体验 |

**两条线的近期 P0**：

- **开发环境（约 2–3 周）**
  1. `lifecycle=persistent` + v1 的 stop/suspend/resume + 空闲自动关机/连接唤醒；这是“开发机”与“一次性测试机”的分水岭。
  2. 端口映射持久化 + 稳定 DNS 名/`known_hosts` + v1 快照/回滚；解决“重启后端口失效、IP 变化、回滚只能走 legacy”。
  3. deploy key 生命周期：支持保留/轮换以执行日常 `git pull`，或提供“短期 key 重取”的一等流程（当前只能重跑 bootstrap）。
  4. 每用户配额与共享/协作者；否则多人共用宿主机无法治理。
  5. 按目标场景决定 GPU/PCI/nested/Windows 的先后；若目标包含 AI 开发，GPU 与 Docker/K8s 嵌套优先于桌面外设。
- **AI 自动化测试（约 3–4 周，与第 5 节 Wave 1 对齐）**
  1. LS-1：TTL/janitor + 批量回收 + 任务取消 + 失败补偿——先让“一次运行”零残留。
  2. LS-2a/2b/2c：产物 API + 结构化结果 + 日志 follow——先让“结果”可通过 API 获取。
  3. LS-3a/3b + PS-4a：Sandbox/单节点多成员 + v1 网络 + 静态 IP/DNS——先让“测试拓扑”一次调用成立。
  4. LS-4/5 + LS-7a/7b：`/metrics`、配额/限流、OpenAPI、webhook——先让 AI/CI 可监控、可限权、可事件驱动。
  5. PS-1/PS-3：放置/准入 + 集群事件/任务——先让集群侧的重试与等待可判定。

**共用底座（两条线都绕不开）**：v1 生命周期与网络 API 补全、项目/配额模型、`/metrics` + `/readyz`、OpenAPI、CI/发布与安全默认值（第 4 节）。建议按“共用底座 → 各自 P0 → 进阶能力”排期，避免为两条线各做一套。

## 附录 A. 审计口径

- 基线：`HEAD 96ad7550`（2026-12-13，VERSION 2.0.2）+ 审计时约 69 项未提交改动；`v2.0.2` tag 为 `81ee4c24`，其后 44 个提交。
- “已实现”= HEAD 中可运行且有路由/测试；“进行中”= 工作区未提交；“缺失”= 仓库无对应代码/路由/配置。
- 主要证据：`pkg/http/api/*.go` 路由与 handler、`pkg/{task,event,metrics,portmap,cloudinit,bootstrap,diagnostics,evidence,service}/`、`cmd/starctl/`、`cmd/polarstar/`、`python/lightstar/client.py`、`tests/scenarios/automation/gaps.sh`、`docs/product-roadmap.md`、`docs/multi-node-management.md`、`docs/automation-multi-node.md`、`docs/automation/SKILL.md`。
- 本文只是能力分析，不代替设计文档；具体接口与数据模型在立项时按现有文档风格补设计。路线图与多节点设计中的历史状态以本文与代码核对结果为准。
