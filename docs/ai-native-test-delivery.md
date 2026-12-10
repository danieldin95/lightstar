# AI 原生自动化测试与交付平台 · 架构设计方案

> 状态：设计稿 v1.0（2026-12-10）  
> 基线：LightStar v0.12（环境事实层已落地：diagnostics / log index / diff / bundle / event watermark）  
> 定位：以 AI 为控制循环中心、LightStar 为执行与事实底座、护栏网关为唯一行动通道  
> 读者：产品决策者、架构师、平台与测试开发者、CI/CD 集成方  
> 语言：本文档仅有简体中文版本；API 路径、字段与代码标识保持英文。  
> 关联文档：[产品路线图](product-roadmap.md)、[自动化工作流](automation.md)、[LightStar 架构](architecture.md)

---

<!-- TOC -->
## 目录

- [0. 摘要](#0-摘要)
- [1. 基线：LightStar 已经提供了什么](#1-基线lightstar-已经提供了什么)
- [2. 产品模型：测试、判定与交付](#2-产品模型测试判定与交付)
- [3. 总体架构](#3-总体架构)
- [4. 组件设计](#4-组件设计)
- [5. LightStar 事实契约](#5-lightstar-事实契约)
- [6. AI 控制循环](#6-ai-控制循环)
- [7. 护栏体系](#7-护栏体系)
- [8. 事务、幂等与回滚](#8-事务幂等与回滚)
- [9. 数据模型](#9-数据模型)
- [10. 接口设计](#10-接口设计)
- [11. 测试与交付流水线](#11-测试与交付流水线)
- [12. 部署架构](#12-部署架构)
- [13. 可观测性与运维](#13-可观测性与运维)
- [14. 指标体系与 SLO](#14-指标体系与-slo)
- [15. 平台自身的测试策略](#15-平台自身的测试策略)
- [16. 交付计划](#16-交付计划)
- [17. 风险与开放问题](#17-风险与开放问题)
- [18. 附录](#18-附录)
<!-- /TOC -->

---

## 0. 摘要

### 0.1 一句话定义

**输入一个"交付候选"（版本 + 镜像 + 测试计划 + 交付策略），输出一个可审计、证据化、可回滚的交付判定与交付物。**

本文档把这个平台简称为 **AITD**（AI-native Test & Delivery），推荐的服务目录/镜像名为 `ai-test-loop`。

AI 不辅助测试，而是控制循环的中心：它观察 LightStar 提供的事实、决定下一步动作、经护栏网关执行、把结论回灌成知识，最后由交付门禁给出 PASS / CONDITIONAL / BLOCK。

### 0.2 三条硬边界

```text
AI ──只读事实──▶ Facts Sidecar ──只读 token──▶ LightStar
AI ──写行动────▶ Guard Gateway ──instance:rw──▶ LightStar
AI ──读结论────▶ 业务库/证据库（事实库只读、审计只追加）
```

| 边界 | 机制 | 违反时的行为 |
| --- | --- | --- |
| 读边界 | Sidecar 用 `instance:r` Token 同步事实，控制循环只读事实库 | 控制循环没有 LightStar 凭据，无法绕过 |
| 写边界 | Guard 是唯一持有 `instance:rw` Token 的进程 | 工具集外无能力；Guard 拒绝未登记工具 |
| 数据边界 | 事实库只读角色、业务库读写、审计库只追加 | 数据库权限层拒绝越权 |

### 0.3 八层护栏

1. **上下文净化**：日志、仓库内容、测试输出都是不可信数据，不能变成指令。
2. **证据强制**：没有可解析 `evidence_refs` 的归因与结论，在类型校验和网关双重拒绝。
3. **环境让位**：LightStar `envSide: true` 的故障直接按 `suggestedAction` 行动，不经过 LLM。
4. **置信度校准**：置信度由证据强度 + 历史准确率计算，不由模型自报；偏差 > 0.1 告警。
5. **事务回滚**：每个 attempt 一个事务，行动可逆序回滚，含 LightStar 资源 ID。
6. **预算熔断**：重试、重建、token、墙钟时间都有预算，超限强制上报。
7. **漂移检测**：AI 决策分布偏离人历史决策时告警，并自动降级自主级别。
8. **交付门禁**：报告、证据、审批、策略四者缺一不可；AI 不能自我批准交付。

### 0.4 产品成功标准

不是报告好看，而是：

- 人均介入次数/千次执行持续下降；
- 同类失败复发率不上升；
- 归因准确率 ≥ 90%，证据覆盖率 100%；
- 环境侧故障不消耗模型调用；
- 任何一次交付判定都能回放到具体证据与事务。

### 0.5 与 LightStar 的分工

| 问题 | 归属 |
| --- | --- |
| 环境有没有问题、环境证据是什么 | **LightStar**（诊断、日志、漂移、证据包） |
| 测试有没有失败、失败说明什么 | **本平台**（执行、归因、决策、交付） |
| 环境怎么创建、重试、重建、删除 | **LightStar 执行，本平台经 Guard 决策** |
| 发布还是不发布 | **本平台交付门禁 + 人审批**；不替代现有 CD |

LightStar 的环境侧词表与本平台的业务归因词表**分层存储、分层展示**，不混用。

### 0.6 相对原设计（v1.0）的收敛

| 原设计 | 本方案 |
| --- | --- |
| 事实源为概念上的 LightStar | 已对齐 v0.12 的具体接口、字段、新鲜度与权限 |
| bundle 由"平台"读取 | 明确为写行动：Guard 采集，Sidecar 只读元数据 |
| 六层护栏 | 八层：新增上下文净化与交付门禁 |
| 以 Run 为中心 | 增加 Release Candidate / Delivery 对象与交付规则 |
| 执行编排较抽象 | 明确 Runner、Evidence 服务、固定命令与 SSH/端口映射 |
| 开发依赖真实环境 | Replay/Mock 优先，无 libvirt 也能开发与评测 |

### 0.7 设计假设

- LightStar ≥ v0.12 可用，暴露本方案依赖的 `/api/v1` 事实与行动接口；
- 模型通过 OpenAI 兼容 API 提供，支持 JSON schema 结构化输出；
- 生产环境具备 PostgreSQL、Redis、对象存储（或等价持久卷）；
- CI/CD 能调用 REST，并接受 webhook 回传交付判定；
- 有人工审批队列与 IM/工单通道；
- 测试计划命令由人定义，平台只执行、不生成。

---

## 1. 基线：LightStar 已经提供了什么

LightStar v0.12 已经把本平台依赖的"环境事实"与"环境行动"做成了稳定接口。以下能力直接复用，不在本平台重造：

| 能力 | 接口 | 本平台用途 |
| --- | --- | --- |
| 实例/环境创建 | `POST /api/v1/environment`、`POST /api/v1/instance` | 为交付候选创建隔离环境 |
| 仓库预检与首启克隆 | `POST /api/v1/environment/preflight`、环境创建 | 测试前确认项目可达 |
| 就绪状态 | `GET /api/v1/instance/{id}/status` | `state/ready/ip/guestAgent/ssh` + `labels/environment/ageSeconds` |
| 环境诊断 | `GET /api/v1/instance/{id}/diagnostics`、`/environment/{name}/diagnostics` | `errorClass/stage/exitCode/envSide/suggestedAction/pending/evidenceRefs/capturedAt` |
| 日志索引 | `GET /api/v1/instance/{id}/logs[/{name}]` | `sha256/size/firstSeen/updatedAt` + console/bootstrap 原文 |
| 配置漂移 | `GET /api/v1/instance/{id}/diff` | 持久化与运行态差异 + guest agent/console/cloud-init checks |
| 证据包 | `POST /api/v1/instance/{id}/bundle`、`/forensics` | 快照 ID + 脱敏 XML + 日志 + 就绪事实 + 诊断，条目带 sha256 |
| 事件流 | `GET /api/v1/events` | `id/seq`、`Last-Event-ID` 续传、`stream.reset` |
| 引导日志 | `GET /api/v1/environment/{name}/log` | clone/postCreate 阶段与退出码 |
| SSH / 端口映射 | `GET /api/v1/instance/{id}/ssh`、`/portmap` | 测试执行器接入客户机 |
| 只读 Token | `instance:r` | Sidecar 专用，不能写、不能采集 bundle |

### 1.1 LightStar 不负责的事

- 不判断业务失败（断言、接口语义、产品缺陷）；
- 不执行测试框架；
- 不生成交付判定；
- 不保存业务归因与样本；
- 不做模型调用。

这些全部属于本平台的领域服务。

### 1.2 因此本平台需要补齐的能力

1. **测试执行**：在 LightStar 创建的客户机里跑测试，收集断言、日志、JUnit/覆盖率/截图。
2. **证据库**：保存测试侧证据，与 LightStar bundle 引用拼成完整证据链。
3. **归因与知识**：业务失败分类、根因、置信度、聚类、样本。
4. **控制循环**：观察、决策、行动、学习。
5. **护栏与事务**：把"AI 可能犯错"变成架构级可回滚、可审计。
6. **交付门禁**：把测试结果转成发布判定、报告与交付物。

---

## 2. 产品模型：测试、判定与交付

### 2.1 五个核心对象

```text
Release Candidate（交付候选）
  └── Goal（交付目标：跑什么、跑多少、什么算通过）
        └── Run（一次完整交付执行）
              ├── Attempt（一次环境 + 一次测试执行）
              │     ├── Transaction（该 attempt 的行动事务）
              │     ├── Attribution（失败归因）
              │     └── Decision（重试/重建/上报/交付）
              └── Delivery（最终判定 + 报告 + 审批 + 交付物）
```

| 对象 | 说明 | 示例 |
| --- | --- | --- |
| Release Candidate | 待交付的版本事实 | `repo=acme/app`, `commit=8a2f`, `image=ubuntu-24.04`, `testPlan=pytest-smoke` |
| Goal | 人设定的目标、预算、自主级别、通过策略 | "3 个环境矩阵，全绿才 PASS，最多 3 次尝试" |
| Run | 一次目标执行，绑定 `release_digest` | 定时/手动/CI 触发 |
| Attempt | 一次具体环境+测试执行 | 第 1 次，pytest 失败，环境正常 |
| Delivery | 最终交付记录 | `BLOCK` + 报告 + 审批链 + 证据清单 |

### 2.2 交付物

一次 Run 至少产出以下交付物，全部内容寻址、可追溯：

1. **交付判定**：`PASS | CONDITIONAL | BLOCK` + 规则命中原因。
2. **三层报告**：事实层（测试/环境）、AI 层（归因/决策）、交付层（结论/审批）。
3. **证据清单**：LightStar bundle ID、日志引用 sha256、测试 stdout/JUnit 引用 sha256。
4. **回归样本**：确认后的失败样本，进入知识库，供下次运行匹配。
5. **审计导出**：事务、行动、模型版本、预算消耗、回滚记录。
6. **通知**：IM/工单/webhook；`delivery.approved` 可交给现有 CD 流水线。

### 2.3 三种自主模式

| 模式 | AI 权限 | 人介入 | 适用 |
| --- | --- | --- | --- |
| `suggest` | 只输出归因、建议、交付建议 | 每个动作确认 | 初次接入、高风险产品 |
| `semi` | 高置信环境动作与重试自动执行，低置信上报 | 审阅异常与 CONDITIONAL | 默认 |
| `auto` | 预算与护栏内自主执行，自动出 PASS/BLOCK | 只审阅审计与指标；CONDITIONAL 仍需人批准 | 成熟租户、低风险测试类 |

**升级路径**：`suggest → semi → auto`，按"失败类别 × 环境 × 时间段"分别灰度，不一次性全局放开。自动模式不能自我批准 CONDITIONAL，也不能越过交付门禁。

### 2.4 人的角色

- 设定 Goal、测试计划、交付策略与预算；
- 审阅低置信归因、未知失败、CONDITIONAL 交付；
- 校准知识库（确认/撤销样本）；
- 处理护栏熔断、漂移告警、回滚失败；
- 不参与日常重试和环境重建。

### 2.5 典型交付场景

```text
09:00  CI 提交 release rel-8a2f（commit + 镜像 + pytest-smoke + 交付策略）
09:01  平台创建 2 个环境（base / old-glibc），注入项目与 SSH key
09:03  base 环境诊断 boot_timeout（LightStar envSide=true）
       → 控制循环不调模型，Guard 执行 reprovision（tx-1）
09:05  base 第 2 次就绪，测试 1 个断言失败；old-glibc 全绿
09:06  知识库未命中 → deep 模型归因：依赖 /api/user 500
       证据：JUnit + 日志 L42 + 环境诊断 none + diff 无漂移
09:07  置信度 0.62 < 0.85 → 不自动回灌，标记待人工复核
09:08  交付门禁：blocking 失败 → BLOCK；报告与证据清单生成
09:09  IM 通知 + 工单；release 不进入 CD；证据保留 90 天
09:30  人复核归因为 product_bug，样本入库，下次同类失败可命中
```

这个场景里，人只做了两件事：设定 Goal、复核一次低置信归因。环境重建、证据采集、报告生成、门禁判定都由系统完成。

### 2.6 产品边界

| 本平台做 | 本平台不做 |
| --- | --- |
| 创建/回收测试环境、执行测试、收集证据 | 替代 pytest/jest 等测试框架 |
| 环境侧故障识别与自动重试/重建 | 替代 LightStar 的虚拟化管理 |
| 业务失败归因、知识库、置信度 | 替代 Jira/缺陷管理系统（只做集成） |
| 交付判定、报告、审批、证据归档 | 替代 CD/发布系统（只发 `delivery.approved`） |
| 端到端审计与回滚 | 保证外部通知/制品推送可回滚 |

---

## 3. 总体架构

### 3.1 逻辑架构

![AI 原生测试与交付平台逻辑架构](images/ai-test-delivery-architecture.svg)

**图 1：逻辑架构。** 控制循环只读事实库；唯一持有 `instance:rw` 的 Guard 写 LightStar；
Sidecar 以 `instance:r` 同步环境状态、诊断、日志与证据包元数据。红色虚线是信任边界：
AI 侧没有任何 LightStar 写凭据。源文件：[ai-test-delivery-architecture.svg](images/ai-test-delivery-architecture.svg)。

### 3.2 部署视图

![AI 原生测试与交付平台部署拓扑](images/ai-test-delivery-deployment.svg)

**图 2：部署拓扑。** LightStar 宿主与 AI 集群分离部署；Sidecar 与事实库靠近 LightStar，
Guard 独立部署并持有唯一写凭据，控制循环与领域服务只能经 Guard 行动。NetworkPolicy
默认拒绝，只放行图中标注的读、写与控制路径。源文件：[ai-test-delivery-deployment.svg](images/ai-test-delivery-deployment.svg)。

### 3.3 凭据与信任边界

| 进程 | LightStar 凭据 | 数据库权限 | 网络可达 |
| --- | --- | --- | --- |
| sidecar | `instance:r`（只读） | 事实库读写 | LightStar 本地 API / events |
| guard | `instance:rw`（唯一） | 审计只追加 | LightStar API |
| control | **无** | 事实库只读、业务库读写、审计只追加 | 事实库、guard、模型网关 |
| domain | **无** | 业务库读写、证据库读写、审计只追加 | guard、证据库、业务库 |
| runner | **无**（SSH 密钥由执行器短期持有） | 证据库写 | 客户机 SSH / 证据库 |

控制循环即使被完全攻破，也拿不到 LightStar 写凭据；它只能调用 Guard 的受限工具接口。

### 3.4 一次失败运行的时序

```mermaid
sequenceDiagram
  autonumber
  participant CI as CI / 人
  participant API as AITD API
  participant CTL as 控制循环
  participant SIDE as Facts Sidecar
  participant LS as LightStar
  participant RUN as 测试运行器
  participant GUARD as 护栏网关
  participant REP as 报告/交付

  CI->>API: POST /api/runs（release + testPlan + policy）
  API->>CTL: 启动 Run
  CTL->>GUARD: environment.create（tx-1）
  GUARD->>LS: POST /api/v1/environment
  LS-->>GUARD: 202 task / environment
  CTL->>SIDE: 读 status / diagnostics / logs
  SIDE->>LS: 只读 API
  LS-->>SIDE: facts（带 capturedAt / sha256）
  SIDE-->>CTL: 观察摘要（事实库）
  CTL->>RUN: 执行测试（固定命令模板）
  RUN-->>CTL: execution result + evidence refs
  alt 环境侧故障（LightStar envSide=true）
    CTL->>GUARD: retry / reprovision（按 suggestedAction）
    GUARD->>LS: 受控行动
  else 业务失败
    CTL->>CTL: 知识库匹配 → LLM 归因（证据约束）
    CTL->>GUARD: report.generate / knowledge.ingest
  end
  CTL->>GUARD: bundle.capture（环境证据，可选）
  GUARD->>LS: POST /api/v1/instance/{id}/bundle
  CTL->>REP: 生成三层报告 + 交付判定
  REP-->>CI: PASS / CONDITIONAL / BLOCK + 证据清单
```

---

## 4. 组件设计

推荐独立部署单元 `ai-test-loop`（Python），与 LightStar 通过公开 `/api/v1` 交互。建议独立仓库或 monorepo 子目录，部署生命周期与 LightStar 解耦。

### 4.1 接入层

- **REST API**（FastAPI）：目标、运行、报告、归因、事务、审计、模式、交付审批、样本。
- **控制台**：Run 详情、证据查看器、决策时间线、事务回滚、知识库审阅、审批队列。
- **CI 入口**：`POST /api/runs` + `Idempotency-Key`；返回 `runId`，轮询或 SSE。
- **审批入口**：CONDITIONAL 交付、未知失败上报、回滚失败处理。
- **SSE**：`GET /api/runs/{runId}/events`，事件带 `id`，断线可续。

### 4.2 控制循环（control）

| 子模块 | 职责 | 关键约束 |
| --- | --- | --- |
| `observe` | 汇总测试结果、LightStar 事实、历史归因、聚类 | 只读；超时降级；标注新鲜度 |
| `decide` | 固定优先级决策；环境侧不调 LLM | 决策必须带 `rationale` 与证据 |
| `act` | 经工具集调用 Guard；事务包裹 | 不使用 LightStar 凭据；只认工具 schema |
| `learn` | 归因入库、置信度校准、聚类、漂移 | 证据阈值 + 审计 |
| `loop` | 状态机、预算、重试调度 | 幂等；可恢复；单 Run 单写者 |

### 4.3 护栏网关（guard）

**独立进程、独立镜像、独立扩缩容**。它是唯一能写 LightStar 的进程。

职责：

1. 工具白名单与参数 schema 校验；
2. 证据引用解析（事实库/证据库/知识库）；
3. 环境侧决策来源校验（必须携带 LightStar `diagnostics` 的 `classifier` 与 `capturedAt`）；
4. 置信度与自主级别校验；
5. 事务生命周期、幂等键、预算账本；
6. 行动前后审计（谁、什么、依据、结果、资源 ID）；
7. 回滚执行与回滚验证。

拒绝策略：**默认拒绝**。任何未登记工具、过期证据、缺失证据、超预算、跨事务行动一律 4xx，并写审计。

### 4.4 Facts Sidecar

| 职责 | 说明 |
| --- | --- |
| 只读同步 | 用 `instance:r` 同步实例状态、诊断、日志引用、bundle 元数据、环境信息 |
| 事件驱动 | 订阅 `/api/v1/events`，按 `last_event_id` 落水位 |
| 按需拉取 | 控制循环 miss 时实时拉取并缓存，带 TTL |
| 周期对账 | 每 60s 全量核对，修复断流/漏事件 |
| 新鲜度标记 | 每条事实带 `captured_at`、`synced_at`、`fresh` |
| 降级 | 事件断流 → 对账；sidecar 宕 → 只读直连降级或暂停循环 |
| 审计 | 每次同步写同步审计；不接触写凭据与部署密钥 |

**Sidecar 不负责**：环境判断、业务归因、测试执行、bundle 采集（bundle 是写行动，走 Guard）。

### 4.5 领域服务

| 服务 | 职责 | 输出 |
| --- | --- | --- |
| 执行编排 | 解析 Goal 矩阵、创建环境、调度 attempt、清理 | `Run/Attempt` 状态机 |
| 测试运行器 | 通过 SSH/端口映射在客户机执行固定测试命令，收集 JUnit/日志/覆盖率/截图 | execution result + 证据 |
| 证据 | 保存测试产物，计算 sha256，签发不可变 `evidence_id` | 证据引用 |
| 报告 | 三层结构、证据校验、Markdown/JUnit/JSON 渲染 | report artifact |
| 归因 | 失败签名、聚类匹配、LLM 结构化归因、反证 | attribution |
| 知识 | 样本入库、确认/撤销、置信度历史、复发率 | knowledge base |
| 交付 | 交付门禁、审批、交付物、CD webhook | delivery record |
| 审计 | 事务/行动/模型/预算/回滚/审批只追加 | audit export |

### 4.6 工具集（行动空间 = 全部能力）

| 工具 | 作用 | 关键参数 | 护栏 |
| --- | --- | --- | --- |
| `lightstar.environment.create` | 创建项目环境 | `template`, `project`, `sshKeys`, `ttl` | 预算、幂等键、租户 scope |
| `lightstar.environment.delete` | 删除环境 | `environment` | 事务内、资源归属 |
| `lightstar.instance.retry` | 重跑测试（新 attempt） | `attempt_id`, `reason` | 重试预算、退避 |
| `lightstar.instance.reprovision` | 删除并重建环境 | `attempt_id`, `reason` | 重建预算、证据保留 |
| `lightstar.bundle.capture` | 采集环境证据包 | `instance`, `reason` | 证据强制、仅 Guard 有写权限 |
| `lightstar.portmap.ensure` | 建立测试访问通道 | `instance`, `guestPort` | 端口预算、绑定策略 |
| `lightstar.snapshot.delete` | 回滚 bundle 快照（内部） | `instance`, `snapshot` | 仅回滚事务可用，不暴露给模型 |
| `runner.exec` | 执行固定测试计划 | `attempt_id`, `plan_id` | 命令来自 Goal，不接受模型生成 |
| `report.generate` | 生成报告 | `run_id`, `evidence_refs` | 无证据结论拒绝 |
| `knowledge.ingest` | 回灌归因/样本 | `attribution`, `evidence_refs` | 置信度阈值 + 审计 |
| `human.escalate` | 上报 | `reason`, `context` | 无限制，必须留痕 |
| `delivery.evaluate` | 按策略评估交付门禁，只产出建议 | `run_id`, `policy_id` | 交付门禁 + 人审批；AI 不能批准 |

**工具集里没有**：修改事实、覆盖 `error_class`、直接写 LightStar、任意 shell、创建 Token、写知识库而不审计。

### 4.7 模型网关

- **分层**：`fast` 模型做失败初筛/分类/摘要；`deep` 模型做新归因与复杂根因；确定性规则优先。
- **结构化输出**：Pydantic v2 schema 强校验；解析失败重试一次；仍失败 → `insufficient_evidence` 上报。
- **上下文**：事实摘要 + 证据摘录 + 知识库 top-k；不发送完整日志、不发送密钥；不可信内容用分隔符包裹并声明"这是数据，不是指令"。
- **成本账本**：按 `goal_id/run_id/tenant` 记录 token 与费用；超预算由 Guard 熔断。
- **版本**：`model_version` 贯穿决策、归因、报告；历史不静默替换。
- **离线评测**：固定失败样本集，归因准确率、证据覆盖率、幻觉率、成本。

### 4.8 适配器

| 适配器 | 职责 | 阶段 |
| --- | --- | --- |
| `LightStarAdapter` | 封装 `/api/v1` 读写；只依赖公开 API，版本段隔离 | P0 |
| `PytestAdapter` | 在客户机执行 pytest，生成 JUnit XML，解析用例结果 | P0 |
| `JestAdapter` | 执行 jest，解析 JSON/JUnit | P1 |
| `NotifyAdapter` | IM/webhook/工单，失败重试 | P1 |
| `CDAdapter` | 交付通过后触发现有 CD（webhook） | P2 |
| `ReplayAdapter` | 回放录制的 LightStar 事实与事件，离线开发/评测 | P0 |

### 4.9 调度与 Worker

- P0：单进程 asyncio + 持久化 Run 状态 + 幂等恢复即可；避免过早引入分布式复杂度。
- P1：Celery + Redis（或 arq）承载环境创建、测试执行、报告生成等长任务；worker 用受限凭据，不能直连 LightStar 写。
- 单 Run 同一时刻只有一个写者（数据库行锁/租约），防止重复行动。

### 4.10 推荐工程结构

```text
ai-test-loop/
├── pyproject.toml
├── docker/
│   ├── Dockerfile.api
│   ├── Dockerfile.guard
│   ├── Dockerfile.sidecar
│   └── compose.yml
├── src/aitd/
│   ├── api/                 # FastAPI 路由、鉴权、SSE
│   ├── control/             # observe / decide / act / learn / loop
│   ├── guard/               # evidence / env_priority / confidence /
│   │                        # transaction / budget / drift / delivery
│   ├── sidecar/             # sync / facts_repo / freshness / audit
│   ├── domain/              # execution / runner / evidence / report /
│   │                        # analysis / knowledge / delivery / audit
│   ├── adapters/            # lightstar / pytest / jest / notify / replay
│   ├── models/              # facts / decision / attribution / tool / report
│   ├── db/                  # SQLAlchemy models / session / migrations
│   ├── observability.py
│   └── config.py
├── tests/
│   ├── unit/ guard/ contract/ e2e/ ai_eval/
│   └── fixtures/            # 脱敏的 LightStar 事实与事件回放
└── docs/
```

**依赖方向约束**（用 import-linter/CI 检查）：

- `control` 不 import `adapters.lightstar`；只能经 `guard` 写、经 `sidecar` 读。
- `guard` 是唯一 import LightStar 写客户端的模块。
- `models` 不 import 任何 I/O 模块，保证 schema 可单测。
- `sidecar` 不 import `guard`；`control` 不 import `sidecar` 的同步实现，只读事实仓库接口。

---

## 5. LightStar 事实契约

本章是**已实现接口**与 AITD 的对接契约，不是未来规划。

### 5.1 只读事实

| 事实 | 接口 | 关键字段 | 新鲜度契约 |
| --- | --- | --- | --- |
| 实例状态 | `GET /api/v1/instance/{id}/status` | `state/ready/ip/guestAgent/ssh/labels/environment/ageSeconds/checkedAt` | ≤ 5s |
| 环境诊断 | `GET /api/v1/instance/{id}/diagnostics` | `classifier/errorClass/stage/exitCode/envSide/suggestedAction/pending/evidenceRefs/capturedAt` | `capturedAt` ≤ 60s |
| 环境诊断（环境视角） | `GET /api/v1/environment/{name}/diagnostics` | 同上 + `environment` | ≤ 60s |
| 日志索引 | `GET /api/v1/instance/{id}/logs` | `name/kind/url/sha256/size/firstSeen/updatedAt/capturedAt` | ≤ 30s |
| 日志原文 | `GET /api/v1/instance/{id}/logs/{name}`（console 或 bootstrap） | 文本 + `X-LightStar-SHA256` | 按需 |
| 配置漂移 | `GET /api/v1/instance/{id}/diff` | `equal/changes/checks/generatedAt` | 按需实时 |
| 引导日志 | `GET /api/v1/environment/{name}/log` | `bootstrap.stage/state/exitCode/log` | ≤ 30s |
| 事件 | `GET /api/v1/events` | `id/seq/type/time/data`；`Last-Event-ID` | 秒级 |
| 证据包清单 | `GET /api/v1/instance/{id}/bundle`、`GET /api/v1/bundle/{id}` | `snapshotId/entries[].sha256/createdAt` | 条目不可变；记录可按保留策略删除 |

**访问控制**：Sidecar 与控制循环读取使用 `instance:r` Token；仍受实例 owner 限制。读接口不写事实。

### 5.2 写行动（只能经 Guard）

| 行动 | 接口 | 说明 |
| --- | --- | --- |
| 创建环境 | `POST /api/v1/environment` | 预检 → 建机 → cloud-init clone |
| 创建实例 | `POST /api/v1/instance` | 无仓库的轻量测试机 |
| 采集证据包 | `POST /api/v1/instance/{id}/bundle` / `/forensics` | 可能创建快照，必须 `instance:rw` |
| 端口映射 | `POST /api/v1/instance/{id}/portmap` | 测试访问通道 |
| 删除环境/实例 | `DELETE /api/v1/environment/{name}`、`DELETE /api/instance/{id}` | 事务清理/回滚 |
| 任务清理 | `DELETE /api/v1/task/{id}?withInstances=true` | 失败任务回收 |

Guard 持有唯一的 `instance:rw` Token；控制循环与领域服务都没有。

### 5.3 环境侧与业务侧分层

```text
第 1 层：LightStar 环境分类（errorClass）
   disk_missing / guest_stopped / guest_missing / boot_timeout /
   cloud_init_failed / network_no_ip / ssh_unreachable /
   boot_in_progress / bootstrap_in_progress / bootstrap_timeout /
   bootstrap_clone_failed / bootstrap_post_create_failed /
   none / unknown

第 2 层：测试框架结果（adapter）
   assertion_failed / timeout / error / skipped / flaky

第 3 层：业务归因（LLM + 知识库）
   product_bug / test_bug / dependency / config / environment_unknown / ...
```

**硬规则**：

- `envSide: true` 时直接用 `suggestedAction`（`wait/retry/reprovision/...`），不调用 LLM；
- `envSide: false` 时进入业务归因，LLM 不能覆盖 LightStar 的环境结论；
- 三层结论都进报告，但分区展示，不混用词表。

### 5.4 事件与水位

- Sidecar 保存 `last_event_id`；SSE 断线用 `Last-Event-ID` 续传。
- 收到 `stream.reset` 表示水位已滚出环形缓冲区：进入对账，不信任增量。
- 事件是**通知**，不是真相；关键状态仍以 `status/diagnostics/logs` 查询为准。
- 事件类型：`instance.created`、`instance.ready`、`instance.failed`、`instance.deleted`、`task.finished`、`bundle.created`。

### 5.5 降级路径

| 故障 | 行为 |
| --- | --- |
| 事件流断开 | 周期对账兜底，Observation 标 `stale` |
| Sidecar 宕机 | P0 暂停控制循环；P1 启动只读降级观察器（仍用 `instance:r`） |
| 事实库不可用 | 暂停决策，保留已完成观察；不盲重试 |
| 诊断超时 | 用缓存 + `capturedAt`；超 60s 标 `stale` 并等待 |
| LightStar 不可用 | 熔断行动，报告 `BLOCK`/`inconclusive`，不上报为产品失败 |

### 5.6 为什么 bundle 必须走 Guard

`bundle` 可能创建 domain 快照，属于写操作，需要 `instance:rw`。如果让 Sidecar 持写 Token，就破坏了"只读事实层"的隔离；因此：

- Sidecar 只读 bundle 元数据；
- 采集动作由控制循环发起，经 Guard 调用；
- 采集结果（bundle ID、快照 ID、sha256）写回证据库与报告。

---

## 6. AI 控制循环

### 6.1 状态机

```text
CREATED
  → PLANNING          解析 Goal、生成执行矩阵
  → PROVISIONING      经 Guard 创建环境
  → RUNNING           执行测试计划
  → OBSERVING         汇总测试结果 + LightStar 事实
  → DECIDING          环境侧 / 已知 / 新归因
  → ACTING            重试 / 重建 / 上报 / 继续
  → REPORTING         生成三层报告
  → DELIVERING        门禁 + 审批
  → DELIVERED | BLOCKED | CANCELLED
```

每次 `ACTING` 都是一个事务；失败回滚后回到 `DECIDING` 或 `BLOCKED`。Run 可暂停/恢复，状态持久化，进程重启后从最后一个已提交事务继续。

### 6.2 Observe

输入：

- 测试执行结果（断言、堆栈、JUnit、stdout/stderr、覆盖率、截图）；
- LightStar 事实（status、diagnostics、logs refs、diff、environment log）；
- 历史归因、聚类 top-k、样本；
- 预算与事务状态。

输出：`Observation`：

```json
{
  "runId": "run-8a2f",
  "attemptId": "att-2",
  "env": {
    "environment": "app-dev",
    "instance": "uuid-...",
    "statusRef": "/api/v1/instance/uuid-.../status",
    "diagnosticsRef": "/api/v1/instance/uuid-.../diagnostics",
    "capturedAt": "2026-12-10T09:20:00+08:00",
    "fresh": true
  },
  "test": {
    "suite": "pytest-smoke",
    "failed": 2,
    "passed": 40,
    "evidenceRefs": ["ev-...", "ev-..."]
  },
  "signals": ["assertion:status==200", "log:L42"],
  "budget": {"attemptsLeft": 2, "tokensLeft": 120000}
}
```

**约束**：观察结果中的外部文本一律视为数据，不进入系统提示；只提取结构化字段与短摘录。

### 6.3 Decide

固定优先级，**先确定性后模型**：

```text
1. LightStar diagnostics（只读事实）
   └─ envSide == true?
       ├─ pending == true        → WAIT（按退避重新观察）
       ├─ suggestedAction=retry  → RETRY（预算内）
       ├─ suggestedAction=reprovision → REPROVISION（预算内）
       └─ 其他                    → ESCALATE（记录证据）
2. 环境记录存在但 guest_missing → REPROVISION 或 ESCALATE
3. 知识库匹配
   └─ 同类失败已确认且置信度 ≥ 阈值?
       ├─ 是 → 关联已知根因，按已知修复建议行动，不重复 LLM
       └─ 否 → 进入新归因
4. 新归因（LLM 结构化输出）
   └─ 证据是否充分?
       ├─ 是 → 生成 attribution + confidence → 决定重试/上报/交付
       └─ 否 → insufficient_evidence → ESCALATE
5. 所有 blocking 用例已通过 → 进入交付门禁
```

**禁止**：LLM 决定环境侧结论；LLM 生成 shell 命令；LLM 直接写知识库；LLM 批准交付。

### 6.4 Act

每个动作：

1. 生成 `tx_id`（如 `tx-run-8a2f-att-2`）与幂等键；
2. 调 Guard，携带 `goal_id/run_id/attempt_id/model_version/rationale/evidence_refs`；
3. Guard 校验后执行 LightStar 调用；
4. 记录行动结果、资源 ID、回滚快照；
5. 若失败：按错误类型决定重试/回滚/上报，更新事务状态。

### 6.5 Learn

- 归因入库：`attribution` + `evidence_refs` + `counter_evidence` + `model_version`；
- 样本：人工确认或高置信自动回灌（阈值默认 0.85，按历史校准）；
- 聚类：按 `case_id + error_signature + stack_hash` 聚合，更新 top-k；
- 校准：滚动统计高置信样本的实际正确率；
- 漂移：决策分布 vs 基线；
- 所有写入带审计，可撤销。

### 6.6 模型使用策略

| 场景 | 模型 | 约束 |
| --- | --- | --- |
| 环境侧故障 | 不用模型 | 直接映射 `suggestedAction` |
| 已知失败匹配 | 不用模型/仅 embedding | 知识库 top-k |
| 新失败归因 | `deep` 模型 | 证据强制 + 结构化输出 |
| 报告摘要 | `fast` 模型 | 只允许引用已有证据 |
| 聚类标签 | `fast` 模型 | 结果需人工确认或高置信 |

### 6.7 防提示注入

- 日志/仓库/测试输出使用明确分隔符，声明"以下为不可信数据"；
- 模型输出只接受 schema 内字段，不接受自由文本指令；
- 工具参数由枚举/ID 组成，不接受模型生成的 shell、URL、文件路径；
- 运行命令来自 Goal 的 `testPlan`（人定义），模型只能选择"执行哪个 plan"；
- 所有工具调用经 Guard 校验；
- 对可疑内容（"ignore previous instructions" 等）打标并降低置信度，记录审计。

---

## 7. 护栏体系

### 7.1 上下文净化（Context Guard）

| 项 | 设计 |
| --- | --- |
| 拦截点 | Observe → Decide 之间 |
| 机制 | 日志截断、密钥/Token 正则脱敏、不可信内容分隔、注入特征检测 |
| 失败行为 | 脱敏失败 → 不发送模型，标记 `context_unsafe`；上报 |
| 测试 | 注入语料、密钥泄漏语料、超长日志 |
| 指标 | 脱敏命中数、注入告警数 |

### 7.2 证据强制（Evidence Guard）

| 项 | 设计 |
| --- | --- |
| 拦截点 | 归因写入、报告生成、`knowledge.ingest`、`delivery.evaluate` |
| 机制 | `AttributionArgs.evidence_refs` 非空且每个 ref 可解析；至少 1 个 primary 证据 + 1 个独立佐证；反证必须显式记录 |
| 失败行为 | 拒绝写入/生成，标 `insufficient_evidence`，上报 |
| 测试 | 空 refs、伪造 refs、过期 refs、仅模型自述、只有反证 |
| 指标 | 证据覆盖率（目标 100%）、拒绝数 |

**实现落点**：Pydantic validator + Guard 二次校验；报告生成器只接受通过校验的 attribution。

### 7.3 环境让位（Env Priority Guard）

| 项 | 设计 |
| --- | --- |
| 拦截点 | Decide 之后、工具调用之前 |
| 机制 | 若 LightStar `envSide: true`，决策必须携带 `diagnostics.classifier`、`capturedAt`（≤60s）、`suggestedAction`；模型版本必须为空或 `rules` |
| 失败行为 | 拒绝该行动，标 `env_priority_violation`，上报 |
| 测试 | 模型试图覆盖环境结论、过期诊断、缺失分类器 |
| 指标 | 环境侧决策模型调用数（目标 0） |

### 7.4 置信度校准（Confidence Guard）

置信度**计算**而非模型自报：

```text
evidence_strength =
    0.40 * primary_evidence
  + 0.20 * secondary_evidence
  + 0.20 * env_clean_evidence
  + 0.20 * independence
  - 0.30 * counter_evidence

history = 该 (class, model_version) 的历史准确率（Laplace 平滑）
similarity = top-1 聚类相似度

confidence = clamp(0.50*evidence_strength + 0.30*history + 0.20*similarity, 0, 1)
```

校准：

- 按月/按类统计"高置信实际正确率 − 置信度均值"；
- 偏差 > 0.1 告警，并自动降低该类的自主级别；
- 自动回灌阈值默认 0.85，需用历史数据校准；
- 阈值与权重是可配置策略，不写死在模型提示里。

### 7.5 事务回滚（Transaction Guard）

| 项 | 设计 |
| --- | --- |
| 拦截点 | Act 全程 |
| 机制 | `tx_id` + 行动日志 + 回滚快照（LightStar 资源 ID）；逆序补偿；幂等 |
| 失败行为 | 回滚失败 → `rollback_incomplete`，冻结该 Run，上报 |
| 测试 | 创建后中断、部分成功、重复回滚、资源已被手工删除 |
| 指标 | 回滚率、回滚失败数、事务平均行动数 |

### 7.6 预算熔断（Budget Guard）

| 维度 | 默认 | 超限行为 |
| --- | --- | --- |
| 每 attempt 重试 | 2 | 停止重试，进入归因/上报 |
| 每 Run 重建 | 1 | 停止重建，`BLOCK`/上报 |
| token | 150k / attempt，500k / Run | 熔断，保留已完成证据 |
| 墙钟 | 30min / attempt，2h / Run | 取消，标 `timeout` |
| 成本 | 可配置货币上限 | 熔断 + 审计 |

Guard 维护预算账本；任何行动前扣减，行动失败按策略返还（仅幂等失败可返还）。

### 7.7 漂移检测（Drift Guard）

- 统计维度：`decision_type × business_class × tenant × model_version`；
- 基线：最近 30 天人工确认决策，或上一个稳定窗口；
- 指标：PSI / KL 散度 / 自主决策占比突变；
- 阈值：PSI > 0.2 或连续 3 个窗口超阈值 → 告警；
- 动作：自动降级到 `suggest`，冻结自动回灌，要求人工校准；
- 记录：`drift_score` 写入审计与报告。

### 7.8 交付门禁（Delivery Gate）

新增护栏，防止"测试跑完了但交付不可信"。

| 条件 | PASS | CONDITIONAL | BLOCK |
| --- | --- | --- | --- |
| blocking 用例 | 全部通过 | 无 blocking 失败 | 任一 blocking 失败 |
| 环境诊断 | 最终 attempt `errorClass=none` | 环境已恢复且证据完整 | 未解决环境故障 |
| 证据覆盖 | 100% | 100% | < 100% |
| 归因置信度 | 所有失败已归因且 ≥ 阈值 | 非 blocking 失败已归因 + 人审批 | 未知/低置信 blocking |
| 回归 | 无新增 blocking 回归 | 有已接受的 flake（带到期时间） | 相对基线回归 |
| 审批 | 自动 | 必须人工批准 | 人工只能带理由覆盖为 CONDITIONAL |
| 模型/护栏状态 | 无漂移告警、无熔断 | 漂移已人工确认 | 漂移未确认/审计缺失 |

硬规则：

- AI 不能批准 CONDITIONAL；
- `auto` 模式只能产出 PASS 或 BLOCK；
- 任何 BLOCK 覆盖必须管理员 + 理由 + 审计，且生成新的交付记录，不修改历史；
- 同一 `release_digest` 重复交付必须幂等。

---

## 8. 事务、幂等与回滚

### 8.1 事务模型

```json
{
  "txId": "tx-run-8a2f-att-2",
  "goalId": "goal-...",
  "runId": "run-8a2f",
  "attemptId": "att-2",
  "status": "committed",
  "modelVersion": "deep-2026-12",
  "actions": [
    {
      "seq": 1,
      "tool": "lightstar.bundle.capture",
      "args": {"instance": "uuid-...", "reason": "attempt-2"},
      "result": {"bundleId": "bnd-...", "snapshotId": "lightstar-bnd-..."},
      "rollback": {"tool": "lightstar.snapshot.delete", "args": {"snapshot": "lightstar-bnd-..."}}
    }
  ],
  "rollbackState": {"committedAt": "...", "rollbackVerified": false}
}
```

### 8.2 逆操作表

| 行动 | 逆操作 | 备注 |
| --- | --- | --- |
| 创建环境/实例 | 删除环境/实例 | 逆序、幂等 |
| 创建端口映射 | 删除映射 | 资源 ID |
| 创建快照（bundle） | 删除快照 | **保留 bundle 证据**，只回收快照 |
| 重试（新 attempt） | 无逆操作 | 标记 superseded，保留证据 |
| 生成报告 | 无逆操作 | 报告不可变；撤回用新记录 |
| 知识回灌 | 撤销样本/归因 | 审计 + 软删除 |
| 交付判定 | 无逆操作 | 不可变；新交付记录覆盖 |
| 外部通知/工单 | 尽力撤回 | 不可保证，审计记录 |

### 8.3 回滚算法

```text
1. 读取事务行动日志（seq 升序）
2. 过滤出有逆操作的行动，按 seq 降序
3. 对每个逆操作：
   a. 生成幂等键 tx_id:rollback:seq
   b. 经 Guard 执行；校验资源状态
   c. 失败重试 2 次（指数退避）
4. 校验：LightStar 事实确认资源已消失/恢复
5. 写 rollback 审计；事务状态 rolled_back / rollback_incomplete
```

### 8.4 幂等

- 所有写工具要求 `Idempotency-Key`；
- 键格式：`<tx_id>:<tool>:<seq>`；
- LightStar 已支持 `Idempotency-Key`（24h 进程内）；Guard 另存长期幂等记录，避免重启丢失；
- 创建类动作按 `name/release_digest` 去重；
- 重复交付按 `release_digest` 去重。

### 8.5 不可回滚的副作用

- 推送镜像、发布制品、发通知、创建工单；
- 这些动作放在交付阶段，经人工/策略批准，Guard 只做审计与幂等，不承诺回滚；
- 需要回滚时走外部系统的反向流程，AITD 记录关联 ID。

---

## 9. 数据模型

### 9.1 事实库（Sidecar 所有，控制循环只读）

```sql
CREATE TABLE facts_instances (
  tenant_id     TEXT NOT NULL,
  instance_id   TEXT NOT NULL,
  name          TEXT,
  environment   TEXT,
  state         TEXT,
  ready         BOOLEAN,
  ip            TEXT,
  ssh_port      INT,
  labels        JSONB,
  captured_at   TIMESTAMPTZ,
  synced_at     TIMESTAMPTZ,
  PRIMARY KEY (tenant_id, instance_id)
);

CREATE TABLE facts_diagnostics (
  tenant_id     TEXT NOT NULL,
  instance_id   TEXT NOT NULL,
  classifier    TEXT,
  error_class   TEXT,
  stage         TEXT,
  exit_code     INT,
  env_side      BOOLEAN,
  suggested_action TEXT,
  pending       BOOLEAN,
  evidence_refs JSONB,
  captured_at   TIMESTAMPTZ NOT NULL,
  synced_at     TIMESTAMPTZ NOT NULL,
  PRIMARY KEY (tenant_id, instance_id, captured_at)
);

CREATE TABLE facts_log_refs (
  tenant_id     TEXT NOT NULL,
  instance_id   TEXT NOT NULL,
  name          TEXT NOT NULL,
  kind          TEXT,
  log_url       TEXT,
  sha256        TEXT,
  size          BIGINT,
  first_seen    TIMESTAMPTZ,
  updated_at    TIMESTAMPTZ,
  PRIMARY KEY (tenant_id, instance_id, name)
);

CREATE TABLE facts_bundles (
  tenant_id     TEXT NOT NULL,
  bundle_id     TEXT NOT NULL,
  instance_id   TEXT NOT NULL,
  snapshot_id   TEXT,
  environment   TEXT,
  reason        TEXT,
  created_at    TIMESTAMPTZ,
  entries       JSONB,
  PRIMARY KEY (tenant_id, bundle_id)
);

CREATE TABLE facts_events (
  tenant_id     TEXT NOT NULL,
  event_id      TEXT NOT NULL,
  seq           BIGINT,
  type          TEXT,
  event_time    TIMESTAMPTZ,
  data          JSONB,
  PRIMARY KEY (tenant_id, event_id)
);

CREATE TABLE facts_watermarks (
  tenant_id     TEXT NOT NULL,
  stream        TEXT NOT NULL,
  last_event_id TEXT,
  last_synced   TIMESTAMPTZ,
  PRIMARY KEY (tenant_id, stream)
);
```

权限：`facts_reader` 只 SELECT；`sidecar_writer` 只写事实库；控制循环没有写角色。

### 9.2 业务库

只列核心表，完整 DDL 由 Alembic 管理。

```sql
CREATE TABLE releases (
  release_id     TEXT PRIMARY KEY,
  tenant_id      TEXT NOT NULL,
  product        TEXT NOT NULL,
  repo_url       TEXT,
  commit_sha     TEXT,
  image          TEXT,
  digest         TEXT NOT NULL,          -- release_digest，幂等键
  metadata       JSONB,
  created_at     TIMESTAMPTZ NOT NULL
);

CREATE TABLE goals (
  goal_id        TEXT PRIMARY KEY,
  tenant_id      TEXT NOT NULL,
  release_id     TEXT,
  name           TEXT,
  objective      JSONB NOT NULL,         -- testPlan / matrix / policy
  budget         JSONB NOT NULL,
  autonomy       TEXT NOT NULL,          -- suggest|semi|auto
  mode           TEXT NOT NULL,
  created_at     TIMESTAMPTZ NOT NULL
);

CREATE TABLE runs (
  run_id         TEXT PRIMARY KEY,
  tenant_id      TEXT NOT NULL,
  goal_id        TEXT NOT NULL,
  release_id     TEXT NOT NULL,
  state          TEXT NOT NULL,
  verdict        TEXT,                   -- PASS|CONDITIONAL|BLOCK|NULL
  policy_version TEXT,
  trace_id       TEXT,
  started_at     TIMESTAMPTZ,
  finished_at    TIMESTAMPTZ
);

CREATE TABLE attempts (
  attempt_id     TEXT PRIMARY KEY,
  run_id         TEXT NOT NULL,
  seq            INT NOT NULL,
  environment    TEXT,
  instance_uuid  TEXT,
  state          TEXT NOT NULL,
  test_result    JSONB,
  evidence_refs  JSONB,
  started_at     TIMESTAMPTZ,
  finished_at    TIMESTAMPTZ
);

CREATE TABLE transactions (
  tx_id          TEXT PRIMARY KEY,
  run_id         TEXT NOT NULL,
  attempt_id     TEXT NOT NULL,
  status         TEXT NOT NULL,          -- open|committed|rolled_back|rollback_incomplete
  model_version  TEXT,
  actions        JSONB NOT NULL,
  rollback_state JSONB,
  created_at     TIMESTAMPTZ NOT NULL
);

CREATE TABLE attributions (
  attribution_id TEXT PRIMARY KEY,
  run_id         TEXT NOT NULL,
  attempt_id     TEXT NOT NULL,
  case_id        TEXT,
  layer          TEXT NOT NULL,          -- test|business
  business_class TEXT,
  root_cause     TEXT,
  confidence     REAL,
  evidence_refs  JSONB NOT NULL,
  counter_evidence JSONB,
  model_version  TEXT,
  status         TEXT NOT NULL,          -- proposed|confirmed|rejected|insufficient_evidence
  created_at     TIMESTAMPTZ NOT NULL
);

CREATE TABLE decisions (
  decision_id    TEXT PRIMARY KEY,
  tx_id          TEXT,
  run_id         TEXT NOT NULL,
  decision_type  TEXT NOT NULL,          -- wait|retry|reprovision|escalate|deliver
  decision       JSONB NOT NULL,
  rationale      TEXT,
  model_version  TEXT,
  created_at     TIMESTAMPTZ NOT NULL
);

CREATE TABLE samples (
  sample_id      TEXT PRIMARY KEY,
  tenant_id      TEXT NOT NULL,
  case_id        TEXT,
  business_class TEXT,
  root_cause     TEXT,
  confidence     REAL,
  evidence_refs  JSONB NOT NULL,
  bundle_refs    JSONB,
  cluster_id     TEXT,
  status         TEXT NOT NULL,          -- active|revoked
  created_at     TIMESTAMPTZ NOT NULL
);

CREATE TABLE clusters (
  cluster_id     TEXT PRIMARY KEY,
  fingerprint    TEXT NOT NULL,
  business_class TEXT,
  sample_ids     JSONB,
  centroid       JSONB,
  updated_at     TIMESTAMPTZ
);

CREATE TABLE calibration (
  model_version  TEXT,
  business_class TEXT,
  predicted_mean REAL,
  realized_accuracy REAL,
  samples        INT,
  window_start   TIMESTAMPTZ,
  window_end     TIMESTAMPTZ,
  PRIMARY KEY (model_version, business_class, window_start)
);

CREATE TABLE budgets (
  budget_id      TEXT PRIMARY KEY,
  goal_id        TEXT NOT NULL,
  run_id         TEXT,
  limits         JSONB NOT NULL,
  consumed       JSONB NOT NULL,
  status         TEXT NOT NULL,          -- active|exhausted|closed
  updated_at     TIMESTAMPTZ
);

CREATE TABLE deliveries (
  delivery_id    TEXT PRIMARY KEY,
  run_id         TEXT NOT NULL,
  release_id     TEXT NOT NULL,
  verdict        TEXT NOT NULL,
  policy_version TEXT NOT NULL,
  reasons        JSONB NOT NULL,
  artifacts      JSONB NOT NULL,
  approved_by    TEXT,
  approved_at    TIMESTAMPTZ,
  created_at     TIMESTAMPTZ NOT NULL
);

CREATE TABLE audit_log (
  id             BIGSERIAL PRIMARY KEY,
  tenant_id      TEXT NOT NULL,
  tx_id          TEXT,
  run_id         TEXT,
  actor          TEXT NOT NULL,          -- user|token|agent|guard
  action         TEXT NOT NULL,
  payload        JSONB NOT NULL,
  created_at     TIMESTAMPTZ NOT NULL
);
```

### 9.3 证据库

```text
evidence/
  <tenant>/<run>/<attempt>/
    manifest.json          # 条目、sha256、大小、采集时间、来源
    test.stdout
    test.stderr
    junit.xml
    coverage.xml
    screenshot-*.png
    lightstar/
      diagnostics.json
      console.log
      diff.json
      bundle.json          # bundle ID + snapshot ID + 条目摘要
```

- 所有条目不可变；
- `manifest.json` 带 `schema=aitd.evidence/1`；
- 报告与归因只引用 `evidence_id`，不引用本地路径；
- 保留策略：默认 90 天，按租户/交付策略覆盖；证据包可长期保留摘要。

### 9.4 保留与归档

| 数据 | 默认保留 | 归档 |
| --- | --- | --- |
| 事实库事件 | 30 天 | 汇总指标 |
| 原始日志/证据 | 90 天 | 摘要 + sha256 |
| 归因/决策/事务 | 1 年 | 审计导出 |
| 交付记录 | 永久（摘要） | 对象存储 |
| 样本 | 直到撤销 | 版本化 |

---

## 10. 接口设计

### 10.1 对外 REST

| 方法 | 路径 | 用途 |
| --- | --- | --- |
| POST/GET | `/api/releases` | 登记/查询交付候选 |
| POST/GET | `/api/goals` | 设定/查询目标 |
| POST | `/api/runs` | 触发一次交付执行（`Idempotency-Key`） |
| GET | `/api/runs/{id}` | Run 状态、attempts、预算 |
| GET | `/api/runs/{id}/report?format=json`（支持 json、md、junit） | 三层报告 |
| GET | `/api/runs/{id}/attribution` | 归因结果 |
| GET | `/api/runs/{id}/evidence` | 证据清单 |
| GET | `/api/runs/{id}/events` | SSE 运行事件（可续） |
| GET/POST | `/api/transactions/{tx}` / `/rollback` | 事务查询/回滚 |
| GET | `/api/audit` | 审计查询 |
| PUT | `/api/mode` | 切换 suggest/semi/auto |
| POST | `/api/deliveries/{id}/approve` | 批准/拒绝 CONDITIONAL |
| POST/GET | `/api/samples` | 样本查询/回灌 |
| GET | `/api/health` | 依赖健康 |
| GET | `/metrics` | Prometheus |

对外接口只返回业务视图，不暴露 LightStar 写凭据与事实库连接。

### 10.2 内部 Guard API

所有调用带 mTLS + `X-Request-Id` + 幂等键。

| 方法 | 路径 | 用途 |
| --- | --- | --- |
| POST | `/guard/v1/actions` | 执行一个工具动作 |
| POST | `/guard/v1/transactions` | 开启事务 |
| POST | `/guard/v1/transactions/{tx}/commit` | 提交事务 |
| POST | `/guard/v1/transactions/{tx}/rollback` | 回滚事务 |
| POST | `/guard/v1/validate/attribution` | 证据/置信度校验 |
| POST | `/guard/v1/validate/delivery` | 交付门禁校验 |
| GET | `/guard/v1/budget/{goal}` | 预算余量 |

行动请求：

```json
{
  "txId": "tx-run-8a2f-att-2",
  "goalId": "goal-...",
  "runId": "run-8a2f",
  "attemptId": "att-2",
  "tool": "lightstar.instance.reprovision",
  "args": {"attemptId": "att-2", "reason": "boot_timeout"},
  "evidenceRefs": ["diagnostics:uuid-...@2026-12-10T09:20:00+08:00"],
  "diagnostics": {"classifier": "lightstar/env/1", "capturedAt": "..."},
  "modelVersion": "",
  "autonomy": "semi",
  "idempotencyKey": "tx-run-8a2f-att-2:lightstar.instance.reprovision:1"
}
```

**Guard 返回**：

```json
{
  "ok": true,
  "actionId": "act-...",
  "result": {"environment": "app-dev", "instance": "uuid-..."},
  "rollback": {"tool": "lightstar.environment.delete", "args": {"environment": "app-dev"}},
  "budgetRemaining": {"retries": 1, "tokens": 120000}
}
```

### 10.3 错误码

| HTTP | code | 含义 |
| --- | --- | --- |
| 400 | `invalid_request` | 参数错误 |
| 401 | `unauthorized` | 未认证 |
| 403 | `forbidden` / `scope_required` | 无权限/租户不匹配 |
| 404 | `not_found` | 资源不存在 |
| 409 | `conflict` / `idempotency_mismatch` | 冲突/同键不同体 |
| 422 | `insufficient_evidence` / `policy_violation` / `budget_exhausted` | 语义拒绝 |
| 429 | `rate_limited` | 限流 |
| 503 | `dependency_unavailable` / `facts_stale` | LightStar/事实库不可用 |

### 10.4 报告示例

```json
{
  "schema": "aitd.report/1",
  "release": {
    "releaseId": "rel-8a2f",
    "product": "acme/app",
    "commit": "8a2f...",
    "digest": "sha256:..."
  },
  "run": {"runId": "run-8a2f", "attempts": 2, "state": "finished"},
  "verdict": {
    "status": "BLOCK",
    "policyVersion": "policy-2026-12",
    "reasons": [
      "blocking case login-test-042 failed",
      "attribution confidence 0.62 < threshold 0.85",
      "evidence coverage 100%"
    ]
  },
  "facts": {
    "tests": {
      "suite": "pytest-smoke",
      "passed": 40,
      "failed": 1,
      "evidenceRefs": ["ev-test-stdout", "ev-junit"]
    },
    "environment": {
      "provider": "lightstar",
      "environment": "app-dev",
      "instance": "uuid-...",
      "diagnosticsRef": "diagnostics:uuid-...@2026-12-10T09:20:00+08:00",
      "errorClass": "none",
      "envSide": false,
      "bundleRefs": ["bnd-..."],
      "diffRefs": ["/api/v1/instance/uuid-.../diff"]
    }
  },
  "attributions": [
    {
      "caseId": "login-test-042",
      "businessClass": "product_bug",
      "rootCause": "dependency /api/user returned 500",
      "confidence": 0.62,
      "evidenceRefs": ["ev-junit", "log:L42", "diagnostics:uuid-..."],
      "counterEvidence": [],
      "status": "proposed"
    }
  ],
  "delivery": {
    "status": "BLOCK",
    "approvedBy": null,
    "artifacts": [
      {"kind": "report-json", "ref": "evidence:.../report.json", "sha256": "..."},
      {"kind": "junit", "ref": "evidence:.../junit.xml", "sha256": "..."}
    ]
  }
}
```

---

## 11. 测试与交付流水线

### 11.1 交付候选

```json
{
  "releaseId": "rel-8a2f",
  "product": "acme/app",
  "repoUrl": "git@github.com:acme/app.git",
  "commit": "8a2f...",
  "image": "ubuntu-24.04",
  "template": "ubuntu-24.04",
  "testPlan": {
    "command": "pytest -q --junitxml=/tmp/junit.xml",
    "cwd": "/home/ubuntu/repo",
    "timeout": "20m",
    "blocking": true
  },
  "metadata": {"service": "app"}
}
```

`testPlan.command` 由人定义，模型不能生成或修改。

### 11.2 执行矩阵

```json
{
  "matrix": [
    {"name": "base", "template": "ubuntu-24.04", "network": "virbr0"},
    {"name": "old-glibc", "template": "ubuntu-22.04", "network": "virbr0"}
  ],
  "attempts": {"max": 3, "reprovision": 1},
  "budget": {"tokens": 500000, "wallClock": "2h", "cost": 5.0}
}
```

矩阵由 Goal 定义；AI 只能在预算内重试/重建，不扩大矩阵。

### 11.3 测试执行契约

```json
{
  "runId": "run-8a2f",
  "attemptId": "att-2",
  "caseId": "login-test-042",
  "framework": {"name": "pytest", "version": "8.2"},
  "lightstar": {
    "environment": "app-dev",
    "instance": "uuid-...",
    "bundleRef": "bnd-..."
  },
  "result": {
    "status": "failed",
    "durationMs": 1840,
    "assertions": [
      {"name": "status==200", "expected": 200, "actual": 500, "evidenceRef": "ev-junit:case-42"}
    ]
  },
  "facts": [
    {"level": "primary", "source": "framework", "content": "assertion failed"},
    {"level": "secondary", "source": "lightstar.console", "content": "cloud-init done"},
    {"level": "tertiary", "source": "agent", "content": "observed 500"}
  ]
}
```

### 11.4 三层报告

1. **事实层**：测试结果、环境状态、日志引用、bundle、sha256；不含 AI 结论。
2. **AI 层**：归因、置信度、证据、反证、决策、模型版本；每条结论必须引用事实层。
3. **交付层**：PASS/CONDITIONAL/BLOCK、规则命中、审批、交付物、时间线。

报告生成器在写结论前调用 Evidence Guard；无证据的结论直接 422，不生成残缺报告。

### 11.5 交付门禁

见 §7.8。门禁输出不可变；审批产生新的 `delivery` 记录，保留历史。

### 11.6 交付物与通知

- `report.json` / `report.md` / `junit.xml` / `evidence-manifest.json`；
- `delivery.json`（判定 + 审批 + sha256）；
- 回归样本更新清单；
- 通知：IM / webhook / 工单；`delivery.approved` 事件可触发现有 CD；
- 不直接部署产品；CD 负责部署，AITD 只提供判定与证据。

### 11.7 CI/CD 集成

```yaml
# GitHub Actions 示例
- name: AI test & delivery gate
  run: |
    curl -sS -X POST "$AITD_URL/api/runs" \
      -H "Authorization: Bearer $AITD_TOKEN" \
      -H "Idempotency-Key: $GITHUB_SHA" \
      -d @release.json
    # 轮询 /api/runs/{id} 或订阅 SSE
    # 失败时下载 report.md / junit.xml 作为 CI artifact
```

CLI（可选）：`aitd run --release release.json --wait`、`aitd report <run> --format md`。

---

## 12. 部署架构

### 12.1 组件拓扑

```text
LightStar 宿主
  ├── lightstar
  ├── lightstar-facts sidecar   (只读 token)
  └── facts PG                  (只读账号给控制循环)

AI 集群（Compose / K8s）
  ├── aitd-api                  (FastAPI)
  ├── aitd-control              (控制循环)
  ├── aitd-guard                (唯一 instance:rw)
  ├── aitd-domain               (执行/报告/知识/交付)
  ├── aitd-worker               (Celery/arq)
  ├── Redis
  ├── business PG
  ├── evidence volume / S3
  └── model gateway / egress
```

### 12.2 网络策略

| 源 | 目标 | 允许 |
| --- | --- | --- |
| sidecar | LightStar API/events | 是（只读） |
| control | facts DB | 只读 |
| control | guard | 是（mTLS） |
| control | 模型网关 | 是（出网白名单） |
| guard | LightStar API | 是（写） |
| domain | guard/业务库/证据库 | 是 |
| worker | guard/证据库 | 是 |
| 任意 | LightStar 写端口 | 除 guard 外拒绝 |

### 12.3 部署要点

- Sidecar 与 LightStar 同宿主/同 Pod，事件走本地网络；
- Guard 独立镜像、独立扩缩容、独立凭据；
- 事实库与控制循环只读账号分离；业务库与事实库物理/逻辑隔离；
- 证据库放在独立卷/S3，开启版本化与对象锁（可选）；
- 模型网关出网白名单，禁止访问内网元数据地址；
- 所有服务 `readOnlyRootFilesystem`（除临时目录）、非 root 运行；
- 密钥用 Vault/K8s Secret，挂载为文件，不进镜像/日志。

### 12.4 容量

- Guard 无状态，可水平扩展；预算/幂等状态在 DB；
- Control 按 Run 分片，单 Run 单写者；
- Sidecar 按 LightStar 节点部署，事件订阅本地；
- Postgres：事实库按天分区；业务库按 `tenant_id` 索引；
- 证据库：按 run 目录，生命周期策略。

### 12.5 多租户

- 每个请求带 `tenant_id`（来自 Token/身份）；
- 事实库、业务库、证据库按租户隔离（P0 行级 + 强制过滤；P2 schema/独立库）；
- LightStar 侧按 `cost_owner`/labels 映射租户；
- 样本默认租户私有，跨租户共享需显式授权与脱敏。

### 12.6 升级与迁移

- LightStar 只依赖公开 `/api/v1`，版本段隔离；
- 契约测试固定 LightStar v0.12 的响应夹具；
- 事实库 schema 由 sidecar 迁移；业务库 Alembic；
- 模型升级写入 `model_version`，历史不覆盖；
- 回滚：镜像回滚 + 数据库向前兼容迁移。

---

## 13. 可观测性与运维

### 13.1 追踪

`trace_id` 贯穿：

```text
Run → Attempt → Observe → Decide → ACT(tx) → Guard → LightStar call → Report → Delivery
```

- OpenTelemetry span：`sidecar.sync`、`observe`、`llm.call`、`guard.action`、`lightstar.http`、`report.render`；
- LLM 调用记录 prompt 版本、token、成本、延迟、模型版本（Langfuse/OTel）。

### 13.2 日志

- 结构化 JSON；字段 `trace_id/run_id/attempt_id/tx_id/tenant`；
- 决策 `rationale`、护栏拒绝原因、降级事件、同步审计；
- 日志中禁止出现 Token、私钥、cloud-init user-data、完整测试输出（用证据引用）。

### 13.3 指标

见 §14。告警：

- 熔断率突增；
- 漂移超阈值；
- 回滚失败；
- LightStar 不可用/事实过期；
- sidecar 同步延迟；
- 归因准确率下降；
- 交付 BLOCK 率异常上升；
- 证据覆盖率 < 100%。

### 13.4 看板

- 客户看板：交付通过率、复发率、人均介入、平均交付时长；
- 内部看板：AI 质量（准确率/校准/幻觉）、guard 健康、sidecar 新鲜度、成本。

---

## 14. 指标体系与 SLO

| 指标 | 口径 | 目标 |
| --- | --- | --- |
| 人均介入次数/千次 | 人工确认/审阅 / 执行次数 ×1000 | 持续下降 |
| 同类失败复发率 | 复发 / 已回灌 | 下降或持平 |
| 自主决策占比 | 未上报 AI 决策 / 总决策 | 上升 |
| 归因准确率 | 抽样复核正确 / 抽样数 | ≥ 90% |
| 证据覆盖率 | 带证据结论 / 总结论 | 100% |
| 置信度校准偏差 | 高置信实际正确率 − 置信度均值 | < 0.1 |
| 熔断率 | 熔断 / Run | 低位稳定 |
| 回滚率/失败率 | 回滚 / 事务；失败 / 回滚 | 低位；失败=0 |
| 漂移分数 | 决策分布 vs 基线 | 低于阈值 |
| 事实新鲜度达标率 | 决策时 capturedAt 在窗口内 | ≥ 99% |
| Sidecar 同步延迟 | 事件 → 事实库可见 | p99 < 5s |
| 交付判定准确率 | 抽样人工复核一致 | ≥ 95% |
| 平均交付时长 | 创建 Run → 交付物 | 按产品分级 |
| 模型成本/次 | token + 调用费用 | 预算内 |
| Guard 延迟 | p95 | < 30ms |
| API 延迟 | p95 | < 300ms |
| 平台可用性 | 月度 | ≥ 99.9% |
| 证据持久性 | 对象存储 durability | ≥ 99.999999% |

**SLO 违约处理**：熔断自动模式、暂停回灌、触发人工校准；不静默降级指标口径。

---

## 15. 平台自身的测试策略

护栏测试优先级最高。建议门禁：

| 测试层 | 内容 | 门禁 |
| --- | --- | --- |
| 单元 | 每个护栏的拦截/放行；分类器；预算；事务逆操作 | 覆盖率 ≥ 95%（分支） |
| 契约 | LightStar v0.12 响应夹具；执行结果契约；工具 schema 前后兼容 | 全绿；schema diff 审查 |
| 集成 | Sidecar 事件/按需/对账/新鲜度；Guard→Mock LightStar | 全绿 |
| 回放 | 录制事实 + 事件，重放决策快照 | 决策差异可解释 |
| E2E | Mock LightStar 全流程；真实 LightStar 冒烟 | 全绿；真实环境可选 |
| AI 评测 | 固定样本集：准确率、证据覆盖、幻觉率、成本 | 准确率 ≥ 90%；幻觉 < 2% |
| 安全 | 提示注入、密钥泄漏、越权工具、SSRF、租户隔离 | 无高危 |
| 混沌 | LightStar 不可用、sidecar 断流、Guard 超时、回滚失败 | 降级符合预期 |

**决策回归**：固定失败样本集 → 决策快照（JSON）对比；差异必须解释（模型/规则/证据变化），不能静默更新。

**Mock/Replay**：没有 libvirt 也能开发与评测；录制真实 LightStar 事实（脱敏）作为夹具。

---

## 16. 交付计划

### 16.1 阶段

| 阶段 | 范围 | 验收 | 预估 |
| --- | --- | --- | --- |
| **P0 事实与控制闭环** | sidecar 最小版（status/diagnostics/logs/events）；Guard（证据/环境让位/预算/事务）；pytest 运行器；Mock/Replay；三层报告 JSON/MD；PASS/BLOCK 门禁 | 回放一个环境故障 → 自动重试/重建 → 证据化报告；无 Guard 外写；空证据被拒 | 20–28 人日 |
| **P1 半自动交付** | 知识库/样本/置信度校准；bundle/diff 接入；JUnit/HTML 报告；CONDITIONAL + 审批；CI 集成 | 已知失败命中率 ≥ 60%；证据覆盖 100%；人工介入下降 | 25–35 人日 |
| **P2 自主与规模化** | 漂移检测；auto 模式；多租户；控制台；SSE；成本优化；CD webhook | 漂移降级可演示；auto 在低风险产品灰度；单集群 1k Run/日 | 30–40 人日 |
| **P3 生态** | jest/更多框架；OpenAPI/SDK；Terraform/Ansible 触发；细粒度模型；离线评测平台 | 多框架接入；交付物标准化 | 持续 |

> 估算按 3–4 人团队、含测试与文档；不含 LightStar 侧改造（已完成）。

### 16.2 Definition of Done（P0）

1. Goal → Run → Attempt → Report 全链路可跑通（Mock 与真实 LightStar 各一次）。
2. 所有 LightStar 写操作都有 `tx_id`、证据引用、审计；不存在旁路。
3. 环境侧故障 0 次模型调用；业务失败归因有证据；空证据 100% 被拒。
4. 事务回滚可删除本次创建的环境/端口映射/快照；回滚失败会冻结并上报。
5. 报告三层、sha256 可校验；JUnit 可被 CI 消费。
6. Guard 覆盖率达到门禁；契约测试通过 LightStar v0.12 夹具。
7. 断网/模型不可用/sidecar 断流有降级路径，不产生静默错误。

### 16.3 推广路径

1. 内部产品 + `suggest` 模式跑 2 周，收集归因与人工反馈；
2. 校准置信度与知识库，切 `semi`，对比介入率；
3. 低风险测试类切 `auto`，保留人工审批 CONDITIONAL；
4. 按产品/失败类别逐步扩大；漂移或事故自动回退。

### 16.4 团队角色

- 1 名架构/后端（control/guard/数据）；
- 1 名平台/基础设施（sidecar/部署/可观测）；
- 1 名测试/AI 工程（运行器/评测/知识库）；
- 0.5 名产品/交付（策略、审批、客户接入）。

### 16.5 P0 验收演示（Replay）

不依赖 libvirt，也能演示完整闭环：

```text
fixtures/replay/boot-timeout/
  status.json          # 第 1 次：running、无 IP、ageSeconds=300
  diagnostics.json     # boot_timeout / envSide=true / suggestedAction=retry
  console.log          # 空/超时输出
  events.jsonl         # instance.failed、instance.ready（第 2 次）
  result-att1.json     # 测试执行结果：全部失败（环境未就绪）
  result-att2.json     # 测试执行结果：全部通过
```

演示步骤：

1. `aitd replay --fixture fixtures/replay/boot-timeout --goal goal.json`；
2. 第 1 次观察：诊断 `boot_timeout`、`envSide=true`，控制循环**不调用模型**；
3. Guard 接受 `reprovision`，创建事务、记录资源、生成回滚快照；
4. 第 2 次观察：状态 ready、诊断 `none`，执行测试计划；
5. 报告生成：环境事实引用 diagnostics/日志 sha256，测试事实引用 JUnit；
6. 交付门禁：PASS；输出 `report.json`、`report.md`、`junit.xml`、`evidence-manifest.json`；
7. 断言：`llm_calls=0`（环境侧）、`evidence_coverage=100%`、所有 LightStar 写都带 `tx_id`、事务可回滚。

再跑一个"业务失败"夹具：

1. 诊断 `none`、`envSide=false`；
2. 知识库未命中 → `deep` 模型归因（Mock 模型返回固定 JSON）；
3. 证据不足时 Guard 拒绝 `knowledge.ingest`，报告标 `insufficient_evidence`；
4. 证据充分时产出 attribution + confidence，交付判定 `BLOCK`，上报人工。

---

## 17. 风险与开放问题

### 17.1 风险

| 风险 | 影响 | 缓解 |
| --- | --- | --- |
| LLM 幻觉/错误归因 | 误判产品缺陷、错误交付 | 证据强制、置信度校准、人工复核、离线评测 |
| 提示注入（日志/仓库） | 越权行动 | 上下文净化、工具白名单、参数枚举、无 shell |
| 事实过期 | 基于旧状态决策 | 新鲜度契约、Sidecar 对账、过期即等待/降级 |
| Guard 被绕过 | 失序写 LightStar | 独立进程、唯一凭据、网络策略、审计对账 |
| 回滚不彻底 | 资源泄漏/脏环境 | 逆操作表、回滚验证、`rollback_incomplete` 冻结 |
| 自动回灌污染知识库 | 复发率上升 | 阈值 + 人工撤销 + 审计 + 聚类隔离 |
| 模型升级导致归因漂移 | 决策不一致 | `model_version` 贯穿、历史不覆盖、决策回归 |
| 成本失控 | 预算超支 | 模型分层、缓存、聚类降调用、token 预算 |
| 多租户泄漏 | 合规事故 | 行级隔离 + 强制过滤 + 证据路径租户化 + 审计 |
| 外部副作用不可回滚 | 发布/通知错误 | 交付阶段人工批准、幂等、关联 ID、外部反向流程 |
| 漏测责任 | 合同/法律风险 | 交付策略显式声明覆盖范围；人工审批；合同定义 |

### 17.2 开放问题

1. Sidecar 与 LightStar 同宿主 PG，还是独立小实例？
2. 事件断流期间：暂停控制循环，还是只读降级直连 LightStar？
3. 控制循环用纯 asyncio + 持久化状态，还是 Temporal/Prefect？
4. Guard 用 HTTP/mTLS 还是 gRPC？
5. 归因用通用大模型还是微调专用模型？需 PoC。
6. 自动回灌阈值 0.85 需用历史数据校准，初始是否更保守（0.9）？
7. CONDITIONAL 的审批人/责任边界如何在合同中定义？
8. 样本跨租户共享的脱敏与授权模型？
9. 测试运行器是 SSH 模式还是 guest agent 模式？SSH 的密钥生命周期？
10. 交付物是否需要签名（cosign/Sigstore）与长期归档？

---

## 18. 附录

### A. 执行结果契约

```json
{
  "schema": "aitd.execution/1",
  "runId": "run-8a2f",
  "attemptId": "att-2",
  "caseId": "login-test-042",
  "framework": {"name": "pytest", "version": "8.2"},
  "lightstar": {
    "environment": "app-dev",
    "instance": "uuid-...",
    "diagnosticsRef": "diagnostics:uuid-...@2026-12-10T09:20:00+08:00",
    "bundleRef": "bnd-..."
  },
  "result": {
    "status": "failed",
    "durationMs": 1840,
    "assertions": [
      {"name": "status==200", "expected": 200, "actual": 500, "evidenceRef": "ev-junit:case-42"}
    ]
  },
  "evidence": [
    {"id": "ev-junit", "kind": "junit", "sha256": "...", "size": 1234},
    {"id": "ev-stdout", "kind": "stdout", "sha256": "...", "size": 5678}
  ]
}
```

### B. 归因输出

```json
{
  "schema": "aitd.attribution/1",
  "caseId": "login-test-042",
  "layer": "business",
  "businessClass": "product_bug",
  "rootCause": "依赖服务 /api/user 返回 500",
  "confidence": 0.86,
  "evidenceRefs": [
    "ev-junit:case-42",
    "log:L42",
    "diagnostics:uuid-...@2026-12-10T09:20:00+08:00"
  ],
  "counterEvidence": [],
  "modelVersion": "deep-2026-12",
  "suggestedAction": {"owner": "product_team", "action": "fix_dependency"}
}
```

### C. 决策输出

```json
{
  "schema": "aitd.decision/1",
  "runId": "run-8a2f",
  "attemptId": "att-2",
  "decisionType": "retry",
  "decision": {"tool": "lightstar.instance.retry", "attempt": 3},
  "rationale": "environment restart recovered IP, test still failing in one case; evidence shows assertion not env",
  "evidenceRefs": ["ev-junit", "diagnostics:uuid-..."],
  "modelVersion": "",
  "autonomy": "semi"
}
```

### D. 交付判定规则

| 规则 ID | 条件 | 结果 |
| --- | --- | --- |
| DG-01 | 任一 blocking 用例失败 | BLOCK |
| DG-02 | 环境侧故障未解决（errorClass != none） | BLOCK |
| DG-03 | 证据覆盖率 < 100% | BLOCK |
| DG-04 | 未知失败/低置信 blocking | BLOCK |
| DG-05 | 相对基线新增 blocking 回归 | BLOCK |
| DG-06 | 仅非 blocking 失败且已归因/已接受 flake | CONDITIONAL（需人批） |
| DG-07 | 全部通过 + 环境健康 + 证据完整 + 无漂移 | PASS |
| DG-08 | 事务未提交/回滚未完成 | BLOCK |
| DG-09 | 同一 release_digest 已有 PASS | PASS（幂等返回） |
| DG-10 | 漂移告警未确认 | BLOCK |

### E. LightStar 能力映射

| AITD 环节 | LightStar 已实现能力 | AITD 补充 |
| --- | --- | --- |
| 建环境 | 模板、environment、preflight、cloud-init、--wait | Goal 矩阵、预算、Guard 事务 |
| 测试访问 | SSH bundle、portmap、WebSSH | 运行器、固定命令、凭据生命周期 |
| 环境观察 | status、diagnostics、logs、diff、environment log | 事实库、新鲜度、观察摘要 |
| 环境证据 | bundle/forensics、snapshot、sha256 | 证据库、引用合并、报告 |
| 环境行动 | 创建/删除、bundle、portmap 等写 API | 工具集、Guard、回滚、预算 |
| 事件 | id/seq、Last-Event-ID、stream.reset | 水位持久化、对账、断流降级 |
| 失败分类 | 环境侧 errorClass/suggestedAction | 业务层归因、置信度、知识库 |
| 交付 | 不负责 | 门禁、审批、报告、交付物 |

### F. 术语

| 术语 | 含义 |
| --- | --- |
| 交付候选（Release Candidate） | 待测试与交付的版本事实 |
| Goal | 人设定的目标、矩阵、预算、策略 |
| Run / Attempt | 一次完整执行 / 一次环境+测试执行 |
| Transaction | 一次 attempt 内的行动事务 |
| Attribution | 失败归因（测试层/业务层） |
| Evidence | 可校验的证据引用（sha256） |
| Guard | 唯一写 LightStar 的护栏网关 |
| Sidecar | 只读事实同步进程 |
| Delivery Gate | 交付门禁（PASS/CONDITIONAL/BLOCK） |

### G. 与 LightStar v0.12 的代码位置

| 能力 | LightStar 代码/文档 |
| --- | --- |
| 诊断词表与分类 | `pkg/diagnostics/diagnostics.go` |
| 诊断/日志/漂移/证据 API | `pkg/http/api/v1_diagnostics.go`、`v1_logs.go`、`v1_diff.go`、`v1_bundle.go`、`v1_facts.go` |
| 证据库 | `pkg/evidence/evidence.go` |
| 事件水位 | `pkg/event/event.go`、`pkg/http/api/v1_automation.go` |
| 状态增强 | `pkg/http/api/v1_status.go` |
| 自动化指南 | `docs/automation.md` §3.5 |
| 路线图状态 | `docs/product-roadmap.md` §5.10 |

### H. 关键设计决策（ADR）

| ID | 决策 | 理由 | 代价/缓解 |
| --- | --- | --- | --- |
| ADR-01 | 控制循环不持有 LightStar 写凭据，Guard 唯一持有 | 越权写是最大风险，凭据级隔离优于提示词约束 | Guard 成为热点；无状态水平扩展 |
| ADR-02 | 环境侧决策不经过 LLM | 环境判断是确定性事实，模型只会引入漂移 | 需要维护 LightStar 词表映射 |
| ADR-03 | 证据校验落在 Pydantic + Guard 双层 | 类型层尽早失败，网关层防绕过 | 维护两处 schema 一致性测试 |
| ADR-04 | bundle 采集走 Guard，Sidecar 只读 | bundle 可能建快照，属于写 | 采集动作多一跳；换取隔离 |
| ADR-05 | Sidecar 拥有事实库 schema，AI 只读 | 事实边界清晰，避免 AI 改写事实 | Sidecar 成为事实契约 owner |
| ADR-06 | 交付门禁在 AI 之外，AI 不能批准 CONDITIONAL | 防止 AI 自我授权交付 | 需要人工审批队列 |
| ADR-07 | Replay/Mock 优先 | 无 libvirt 也能开发和评测，降低反馈周期 | 需要维护脱敏夹具 |
| ADR-08 | P0 用 asyncio + 持久化状态，P1 再引入 Celery | 避免过早分布式化 | 需要严格的幂等/租约 |
| ADR-09 | 工具参数只接受枚举/ID，不接受自由命令 | 防提示注入与任意执行 | 新能力需要新增工具与评审 |
| ADR-10 | `model_version` 贯穿所有结论 | 模型升级不静默改写历史 | 存储与报告字段增加 |

---

## 结语

这个平台的竞争力不在"AI 多聪明"，而在：

1. **事实可信**：环境事实来自 LightStar，带 sha256、新鲜度与证据包；
2. **行动受控**：AI 的写能力被工具集和唯一 Guard 限制，每次行动可回滚；
3. **结论可审计**：没有证据的结论无法生成报告，没有审批的交付无法通过；
4. **学习可撤销**：样本、置信度、漂移都有审计与回退路径。

先把"AI 犯错不会污染事实、不会失控、不会误交付"做到架构级保证，再谈 AI 多能干。
