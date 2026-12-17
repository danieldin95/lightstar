# LightStar 架构说明

> 语言：本文档仅有简体中文版本。
> 范围：基于当前仓库实现（`VERSION` 为 `2.1.0`）描述系统结构、模块职责和运行流程。
> 产品目标与后续阶段见[产品路线图](product-roadmap.md)，部署步骤见[容器与迁移指南](../docker/README.zh-CN.md)。

LightStar 是**面向 AI 的自动化测试平台**，以 Linux/libvirt 宿主机作为虚拟化执行
底座：AI Agent 与 CI 控制循环通过机器可读接口创建一次性测试环境、执行测试、读取
环境事实并采集证据；一个 `lightstar` 进程提供 Dashboard、REST API、控制台与 SSH
转发，`starctl` 是独立的 HTTP 客户端。虚拟机和虚拟网络由 libvirt/QEMU 执行，本地
目录数据存储、镜像文件与管理元数据由 LightStar 管理。系统使用 JSON 文件保存状态，
无需部署数据库或消息队列。

平台的核心价值不是 Dashboard，而是把「环境执行」与「环境事实」做成稳定契约，
让 AI 可以在没有人类点页面、也不接触 libvirt 细节的情况下完成
**创建 → 执行 → 观察 → 取证 → 判定/清理** 的完整测试闭环。

<!-- TOC -->
## 目录

- [1. 总体架构](#1-总体架构)
  - [1.1 面向 AI 的自动化测试平台](#11-面向-ai-的自动化测试平台)
  - [1.2 AI 控制循环与接口契约](#12-ai-控制循环与接口契约)
- [2. 源码目录与模块职责](#2-源码目录与模块职责)
  - [2.1 接入与展示](#21-接入与展示)
  - [2.2 业务逻辑与资源适配](#22-业务逻辑与资源适配)
  - [2.3 libvirt、宿主网络与文件系统](#23-libvirt宿主网络与文件系统)
- [3. 服务启动与请求处理](#3-服务启动与请求处理)
  - [3.1 启动顺序](#31-启动顺序)
  - [3.2 请求链路](#32-请求链路)
  - [3.3 接口分工](#33-接口分工)
- [4. 核心资源与持久化](#4-核心资源与持久化)
  - [4.1 数据归属](#41-数据归属)
  - [4.2 配置文件](#42-配置文件)
  - [4.3 存储布局与迁移](#43-存储布局与迁移)
- [5. 关键业务流程](#5-关键业务流程)
  - [5.1 从模板创建实例](#51-从模板创建实例)
  - [5.2 创建项目环境](#52-创建项目环境)
  - [5.3 就绪检测、SSH 与端口映射](#53-就绪检测ssh-与端口映射)
  - [5.4 宿主重启后的恢复](#54-宿主重启后的恢复)
- [6. 认证与权限](#6-认证与权限)
- [7. 部署与运行依赖](#7-部署与运行依赖)
- [8. 可观测性与当前边界](#8-可观测性与当前边界)
- [9. 开发与验证入口](#9-开发与验证入口)
<!-- /TOC -->

## 1. 总体架构

[![LightStar 总体架构：面向 AI 自动化测试的统一 API、资源执行与环境事实](images/architecture.svg)](images/architecture.svg)

核心链路是 **AI Agent / CI / Dashboard / starctl → 统一 API → LightStar 管理服务
→ 宿主机资源与事实层**。服务提供资源执行、自动化环境与环境事实三类能力；管理
状态保存在本地 JSON 文件中。后台任务和事件总线也在同一进程内运行。LightStar 的
作用范围是单个 libvirt 宿主节点，跨节点的统一管理与聚合读由独立的 PolarStar
组件提供（监听 10011，`/api/v1/nodes`、`/api/v1/cluster`），设计见
[多节点管理](multi-node-management.md)。

主要入口：[服务启动](../cmd/lightstar/main.go)、[HTTP 服务](../pkg/http/server.go)、
[v1 路由](../pkg/http/api/v1.go)。

### 1.1 面向 AI 的自动化测试平台

LightStar 的定位不是"给 VM 加一层 Web UI"，而是 **AI 驱动测试交付的执行底座与
事实底座**：AI Agent 是控制循环的中心，LightStar 负责把 libvirt、网络、存储、
cloud-init、任务、事件和证据做成确定、可审计、可回放的执行面。Dashboard、
`starctl` 和 Python SDK 都是同一套 API 的消费者，人类与 AI 共享一份契约。

职责边界保持分层，避免模型把"环境问题"误判成"业务问题"：

| 问题 | 归属 |
| --- | --- |
| 环境是否创建成功、是否就绪、环境侧故障是什么 | **LightStar**：任务/状态、诊断、日志、漂移、证据包 |
| 测试是否通过、失败的业务含义、发布还是回滚 | **上层 AI 控制循环与交付门禁** |
| 环境如何创建、重跑、重建、删除 | LightStar 执行；AI 通过受控工具/API 调用 |

设计原则：

- **API 优先**：动作与事实都在 `/api/v1`，Dashboard 不承载独有能力；
- **确定性**：后台任务、幂等键、事件水位、就绪探测使重试和重连可判定；
- **稳定词表**：`errorClass`/`stage`/`exitCode`/`envSide`/`suggestedAction` 不随模型输出漂移；
- **证据闭环**：日志 SHA-256、证据包、快照引用让判定在客户机删除后仍可回放；
- **最小权限**：`instance-read`/`instance-write`/`catalog-read`/`catalog-write`/`node-service` Token 与细粒度 scope 隔离读写；
- **分层判定**：LightStar 只给环境侧事实，业务 PASS/FAIL 与交付决策留给上层。

### 1.2 AI 控制循环与接口契约

![AI 测试交付逻辑架构](images/ai-test-delivery-architecture.svg)

一次 AI 驱动的测试交付在 LightStar 上形成固定接口序列：

```text
AI Agent / CI 编排器
  │ 1. 规划     POST /api/v1/environment | /api/v1/instance（模板/镜像）
  │ 2. 执行     GET  /api/v1/task/{id}、/instance/{id}/status、SSH/WebSSH/portmap
  │ 3. 重跑     POST /api/v1/environment/{name}/bootstrap/rerun
  │ 4. 观察     GET  /instance/{id}/diagnostics、/logs、/diff；/api/v1/events
  │ 5. 取证     POST /api/v1/instance/{id}/bundle（脱敏 XML/日志/快照/诊断，逐项 sha256）
  │ 6. 清理     DELETE /api/v1/environment | /api/v1/instance，证据包保留
  ▼
LightStar 执行与事实底座（libvirt/QEMU、存储、网络、cloud-init、task/event、evidence）
```

接口契约要点：

- **认证**：Bearer Token（固定前缀、只存哈希）、Cookie 会话或 HTTP Basic；Token
  按 scope 限权，可直接用于 CI 与 AI 工具调用；
- **异步与幂等**：长操作返回 task，`Idempotency-Key` 支持安全重试，事件流带
  `id`/`seq` 水位，断线可续传；
- **错误契约**：v1 统一 `{"error":{"code","message"}}`，错误码稳定可编程处理；
- **事实与判定分层**：环境事实读接口与业务归因分离，AI 只读事实、经受控通道行动；
- **可回放**：证据包保存脱敏 XML、串口/引导日志、诊断与快照引用，每条带 sha256。

上层完整控制循环（Facts Sidecar、Guard Gateway、证据/判定/交付服务）与八层护栏
见 [AI 原生测试与交付架构](ai-native-test-delivery.md)；本文档其余部分说明
LightStar 如何实现其执行与事实底座。

## 2. 源码目录与模块职责

```text
lightstar/
├── cmd/
│   ├── lightstar/       # 服务入口、参数解析与模块初始化
│   └── starctl/        # CLI：认证、资源管理与自动化命令
├── pkg/
│   ├── http/
│   │   ├── api/         # 资源 API、v1 自动化 API、资源访问检查
│   │   └── static/      # Dashboard 页面、JS、CSS、控制台与 SSHy
│   ├── service/         # 用户、会话、权限、镜像/模板/环境元数据
│   ├── schema/          # API 数据结构、资源模型与自动启动注册表
│   ├── compute/         # 虚拟机、设备、快照和 Domain XML
│   ├── network/         # libvirt 网络、Linux 网桥、VLAN/VXLAN、SR-IOV
│   ├── storage/         # 数据存储、文件卷、镜像克隆与路径转换
│   ├── virsh/           # virsh 子进程调用、输出解析与临时 XML
│   ├── cloudinit/       # cloud-config、meta-data 与 NoCloud seed ISO
│   ├── bootstrap/       # Git 仓库预检与项目初始化脚本
│   ├── diagnostics/     # 环境侧故障词表与判定（error_class/suggested_action）
│   ├── evidence/        # 证据包存储：manifest、sha256、索引与保留策略
│   ├── autostart/       # 宿主网络恢复、资源启动顺序与恢复进度
│   ├── task/            # 后台任务状态与 tasks.json
│   ├── event/           # 内存事件总线、事件水位与最近事件缓冲
│   ├── metrics/         # 宿主机 CPU/网卡历史与客户机 CPU/内存采样
│   ├── portmap/         # 客户机 TCP 端口的用户态转发
│   ├── proxy/           # TCP / WebSocket 代理工具
│   ├── libstar/         # 日志、序列化、HTTP、systemd 通知等公共工具
│   └── hoster/          # 宿主信息结构；资源管理实现主要在上述模块
├── docs/                # 架构、Dashboard、CLI 与产品路线图
├── docker/              # 服务与 libvirtd 镜像、Compose、入口脚本
├── dist/                # 原生安装包资源、配置示例与 systemd 单元
├── deploy/k8s/          # Kubernetes 部署示例
├── tests/scenarios/     # 资源管理与自动化的端到端场景
├── misc/                # 示例、Ansible、截图与学习资料
├── vendor/              # 随仓库提供的 Go 依赖
├── Makefile             # 构建、打包、镜像与测试入口
└── go.mod               # Go 模块与版本要求
```

### 2.1 接入与展示

`pkg/http` 使用 Gorilla mux 注册路由、登录页、静态文件和代理。Dashboard 的
HTML 位于 `static/ui`，交互逻辑位于 `static/js`，采用 JavaScript 模块、jQuery、
Bootstrap 与模板资源。页面由 Go 模板注入用户和初始配置信息，再调用 API 获取资源。
静态文件通过 `-static:dir` 指定目录提供，部署时需随服务分发。

`cmd/starctl` 解析 CLI 参数并通过 HTTP 调用服务；管理工作站无需安装 libvirt。
CLI 与 Dashboard 共用服务端权限和资源操作，命令用法见 [CLI 指南](cli.md)。

### 2.2 业务逻辑与资源适配

API handler 负责请求校验、身份与资源访问检查，并调用 `service`、`compute`、
`network` 和 `storage`。`service` 保存 LightStar 自有元数据，`schema` 定义
交换的数据结构；资源包负责从底层实际状态构造 API 响应。

这里是按职责组织的 Go 包，API 层也包含创建、删除、模板应用等编排逻辑。
例如传统实例 API 与 v1 API 共用 `createInstance`，避免两套虚拟机创建实现。

v1 还提供一组只读的环境事实接口（`diagnostics`、`logs`、`diff`、`bundle`）。
`pkg/diagnostics` 只根据 LightStar 能观测到的事实判定环境侧故障并把词表固定下来；
`pkg/evidence` 把日志、脱敏 XML、快照引用与诊断写成带 sha256 的证据包，供自动化
控制循环在客户机删除后继续取证。业务失败归因不在这两个包里。这组事实接口是
LightStar「面向 AI 的自动化测试平台」定位的核心契约：AI 控制循环只读事实、经受控
通道行动；完整的上层控制循环（Facts Sidecar、Guard Gateway、证据与交付门禁）
是独立部署的服务，设计见 [AI 原生测试与交付架构](ai-native-test-delivery.md)。

### 2.3 libvirt、宿主网络与文件系统

- **计算与虚拟网络**：通过 `pkg/virsh` 启动 `virsh --connect <URI>` 子进程，
  查询或修改 libvirt 资源，并生成/解析 Domain、Network、Snapshot XML。
- **宿主网络**：Linux 网桥、VLAN/VXLAN 和 SR-IOV 由 `pkg/network` 结合系统
  命令与 sysfs 管理；期望恢复的宿主网络状态保存在 `host.json`。
- **目录存储与镜像**：本地编号数据存储由目录和 `datastores.json` 管理，磁盘文件
  使用文件系统操作与 `qemu-img`；存储包同时保留对原有 libvirt 存储池的兼容路径。

因此部署环境既要提供 libvirt 连接，也要让 LightStar 能访问资源对应的本地路径。
仅把 `-hyper` 改成远程 URI，不会自动把宿主网络操作和文件操作移到远程执行。

## 3. 服务启动与请求处理

### 3.1 启动顺序

`cmd/lightstar/main.go` 的初始化顺序如下：

1. 解析监听地址、libvirt URI、配置/静态文件/证书目录等参数，初始化日志和指标采样。
2. 加载 `service.SERVICE` 中的用户、会话、权限和自动化元数据，启动周期落盘。
3. 加载任务记录，初始化计算与存储连接，导入已有编号目录池或创建默认目录数据存储。
4. 加载自动启动注册表与宿主网络状态，初始化虚拟网络连接。
5. 设置控制台连接地址、端口映射公开地址和证书，启动 HTTP 服务。
6. 后台执行自动恢复，发送 systemd 就绪通知，等待进程信号。

HTTP 服务与自动恢复并发启动，所以页面或存活检查可访问，并不代表 libvirt 与全部
资源已恢复。`/api/health` 是公开存活接口；认证后的 `/api/v1/health` 还返回
libvirt 检查结果，调用方需要检查其中的 `libvirt.ok`。

### 3.2 请求链路

请求进入服务后，依次完成身份识别、路由权限判断、适用的 GET 缓存查询和 handler
执行。handler 再检查具体资源归属及 v1 scope，调用本地模块；响应后
记录适用的写操作审计。WebSocket handler 还会检查控制台或 TCP 隧道目标的访问权限。

传统 `/api/...` 的部分 GET 响应采用按用户及请求 URI 区分的短期内存缓存，过软过期
时间后可先返回旧值并在后台刷新，硬过期后重新查询。`/api/` 下的写操作会使读缓存
失效；`/api/v1/...`、上传和历史指标等路径不走该缓存。
实现见[缓存策略](../pkg/http/cache.go)。

### 3.3 接口分工

| 入口 | 职责 | 典型调用方 |
| --- | --- | --- |
| `/ui`、`/static/...` | Dashboard 页面与静态资源 | 浏览器 |
| `/api/instance`、`/api/network`、`/api/datastore` 等 | 原有虚拟化资源管理接口 | Dashboard、CLI |
| `/api/v1/...` | Token、镜像/模板、项目环境、批量实例、状态、任务和事件 | AI Agent、自动化中心、CLI、CI |
| `/ext/ws/...` | 图形控制台与 TCP 的 WebSocket 转发 | noVNC、WebSSH |

v1 在原有 API 旁增量提供自动化能力，现有资源操作继续复用传统 API。
准确路径及 HTTP 方法以[路由注册](../pkg/http/server.go)和各 API 文件为准。

## 4. 核心资源与持久化

### 4.1 数据归属

| 数据 | 管理方与保存位置 | 说明 |
| --- | --- | --- |
| VM 定义、运行状态、快照、虚拟网络 | libvirt/QEMU 及其配置目录 | LightStar 查询和操作这些资源 |
| 编号目录数据存储 | `datastores.json` + `/lightstar/datastore/<ID>/` | 显示别名如 `datastore@01` |
| 镜像、实例磁盘、seed ISO | 数据存储中的实际文件 | 必须保留路径，并与 QEMU 看到的路径一致 |
| 用户、会话、权限 | 配置目录中的 JSON | LightStar 管理面的状态 |
| 镜像目录、模板、环境、实例附加信息 | 配置目录中的 JSON | 将自动化定义与实际 libvirt 资源关联 |
| 指标、事件、端口转发、读缓存、幂等记录 | 进程内存 | 进程重启后需要重新采样、查询或创建 |

镜像目录保存文件的注册信息和校验数据；模板引用镜像并提供 CPU、内存、克隆方式和
初始用户等默认值；实例元数据补充标签、所有者与手工 SSH 地址；项目环境记录模板、
Git 项目、SSH 公钥、所有者及已创建的实例标识。

### 4.2 配置文件

配置根目录由 `-conf` 指定，服务默认使用 `/etc/lightstar`：

| 文件 | 内容 |
| --- | --- |
| `auth.json` | 用户、密码凭据、角色、实例分配与认证版本 |
| `permission.json` | 非管理员的路由访问规则 |
| `session.json` | 不透明登录会话及有效期 |
| `history.json` | 审计历史 |
| `tokens.json` | API Token 元数据、哈希、scope 与有效期 |
| `instances.json` | 实例标签、所有者及 SSH 等附加信息 |
| `images.json`、`templates.json` | 镜像与实例模板目录 |
| `environments.json` | 项目环境记录 |
| `secrets.json`、`secret.key` | 加密的 deploy key 与本地加密主密钥 |
| `catalog.json`、`catalog.key` | 加密的 Codex 认证、DeepSeek / codex-lb 后端 API Key、服务器地址、模型/思考模式和默认认证项（引导前只同步默认项到客户机 home）与本地加密主密钥 |
| `tasks.json` | 后台任务状态、进度和结果 |
| `bundles/` | 证据包目录（manifest、日志、XML、截图），可用 `-bundle:dir` 或 `LIGHTSTAR_BUNDLE_DIR` 迁移 |
| `datastores.json` | 本地目录数据存储注册表 |
| `host.json` | 需要恢复的宿主网络与 SR-IOV 状态 |
| `autostart.json`、`autostart-progress.json` | 自动启动资源、宿主启动标识与恢复进度 |

元数据在进程中维护，部分变更立即保存，`service` 还每两秒保存会话、历史、Token、
镜像、模板和环境。文件间没有统一数据库事务；恢复与迁移需要同时考虑配置文件、
磁盘数据和 libvirt 定义。`secrets.json` 与 `secret.key` 应成对备份；`catalog.json` 与
`catalog.key` 也应成对备份。

### 4.3 存储布局与迁移

默认数据根为 `/lightstar/datastore/`，例如 `datastore@01:/ubuntu.qcow2` 对应
`/lightstar/datastore/01/ubuntu.qcow2`。Compose 将宿主的
`${LIGHTSTAR_ROOT:-/opt/lightstar}/data` 挂载为 `/lightstar`。

启动时会导入符合编号和路径规则的已有 libvirt 目录池，保留 UUID 和磁盘路径。
目录池注册表还记录移除状态，避免旧 libvirt 定义在重启后重新引入已删除的数据存储。
Linked clone 依赖源镜像作为 backing file，迁移时必须保留依赖链；full clone
复制为独立磁盘。实现见[目录注册](../pkg/storage/directory.go)和
[镜像操作](../pkg/storage/image.go)。

## 5. 关键业务流程

### 5.1 从模板创建实例

1. API 校验认证、权限、标签与模板引用，读取模板及其镜像元数据。
2. 应用模板默认资源和克隆方式，检查目标数据存储与源文件。
3. 使用文件操作或 `qemu-img` 创建实例磁盘；有 cloud-init 配置时生成 NoCloud seed ISO。
4. 构造 Domain XML，通过 `virsh` 定义实例，并按请求决定是否启动。
5. 保存实例标签和所有者；v1 创建发布事件并返回结果。批量创建通过后台任务执行。

单实例创建仍是同步操作；批量 API 的 task ID 用于轮询进度，不表示所有创建接口都
进入持久化任务队列。实现见[实例编排](../pkg/http/api/create.go)、
[v1 实例](../pkg/http/api/v1_instance.go)和[镜像与模板](../pkg/http/api/v1_catalog.go)。

### 5.2 创建项目环境

1. 管理员生成服务端 deploy key，将公钥登记到 Git 仓库；API 仅返回公钥等元信息。
2. 创建请求指定模板、项目 URL/ref、Secret 引用和用户 SSH 公钥。
3. 服务端调用 `git ls-remote` 预检仓库访问，并生成用于克隆和可选 `postCreate`
   命令的 cloud-config。
4. 复用实例创建逻辑，将用户公钥、项目引导数据和必要的 deploy key 写入 seed ISO，
   定义并启动客户机。
5. 保存环境与实例关联并返回初始接入信息；环境记录保存失败时尝试清理已创建的客户机。
   `POST /api/v1/environment/{name}/clone` 按已有环境记录重放同一套创建参数（模板/镜像、
   clone 方式、项目与凭据、SSH 公钥），只替换名字并使用新的客户机与引导运行。
6. 客户机首次启动执行 cloud-init，克隆项目并运行初始化命令；deploy key 安装到登录
   用户的 `~/.ssh/lightstar_deploy_key`（独立自动化仓库单独 key 为
   `lightstar_auto_deploy_key`）并保留，仅清理 `/var/lib/lightstar-bootstrap` 下的
   暂存副本。若镜像/模板里已带有非空的仓库目标路径，引导
   脚本先把它移到 `<路径>.bak-<UTC 时间戳>` 再克隆，避免 `git clone` 因目标目录已
   存在而失败。
7. 实例 XML 为每个客户机声明 `<serial type='pty'><log file='...'/></serial>`，
   串口输出落盘到数据存储目录下的 `<guest>/console.log`；引导脚本把克隆与
   `postCreate` 的输出和阶段标记（`== star-bootstrap stage=... state=... rc=...`）
   写到串口，同时在客户机内保留 `/var/log/star-bootstrap.log` 供 SSH 查看。
   `GET /api/v1/environment/{name}/log` 读取宿主侧 console.log 并解析出阶段与
   日志尾段，`starctl environment log` 和 Dashboard 的「引导日志」复用同一接口。
   这些命令在环境任务结束之后才执行，因此任务状态读不到它们的结果；读取过程不依赖
   客户机内的 agent 或 SSH。
   引导脚本会把 `post-create.sh` 和 `BOOT_USER/BOOT_REPO/BOOT_LOG` 保存在客户机
   `/var/lib/lightstar-bootstrap`；诊断面板的「重新引导」（`POST .../bootstrap/rerun`）
   由服务端按环境记录重建同一份引导脚本，连同 deploy key/known_hosts 暂存内容通过
   qemu-guest-agent 在客户机内重跑：已有完整工作区直接复用，缺失时才重新 clone，
   并沿用同样的 start/stage/end 标记发布 transcript，因此引导日志与 verdict 会随
   重新引导更新。

部署私钥在服务端加密保存，但会进入 seed ISO 和客户机初始化数据；它并非从不离开
服务端。删除客户机内的临时文件也不等于抹除 ISO 或 cloud-init 缓存中的副本，需按
凭据材料保护相关磁盘。实现见[环境 API](../pkg/http/api/v1_environment.go)、
[项目引导](../pkg/bootstrap/bootstrap.go)和[cloud-init](../pkg/cloudinit/cloudinit.go)。

### 5.3 就绪检测、SSH 与端口映射

状态 API 优先通过 guest agent 获取 IP，回退到 DHCP 租约，探测 TCP 22 端口。
当前 `ready` 表示实例运行、已发现 IP 且 SSH TCP 可达；它不确认用户认证成功，也
不确认 Git 克隆或 `postCreate` 已执行完毕；需要确认时读取引导日志（见 5.2 第 7 步）。
客户机详情页的「控制台日志」和 `GET /api/v1/instance/{id}/console-log` 读取同一个
宿主侧 console.log 尾段（默认 128 KiB，可用 `?bytes=` 调整），但不解析引导阶段，
主要用于排查客户机启动失败；只有客户机所有者或管理员可以读取。

SSH 信息 API 还支持为没有 cloud-init 的实例登记手工地址。WebSSH 在浏览器中
处理 SSH 协议（密码或私钥登录：Ed25519/RSA 私钥在浏览器内解析并签名，只把公钥
与签名发到会话里，私钥不上送服务端），服务端通过 WebSocket 转发 TCP 字节，并
限制目标为当前用户可访问的客户机地址。用户态端口映射由 `pkg/portmap` 维护 TCP listener，默认绑定 `0.0.0.0`
（所有网卡），每个映射也可选择 `127.0.0.1` 或某个宿主网卡地址；配置
`-public:host` / `LIGHTSTAR_PUBLIC_HOST` 只改变返回的连接地址。映射保存在
内存中，服务重启后需要重新创建。

实现见[状态接口](../pkg/http/api/v1_status.go)、[SSH API](../pkg/http/api/v1_ssh.go)
和[WebSocket 代理](../pkg/http/ext.go)。

### 5.4 宿主重启后的恢复

自动恢复等待 libvirt 可用，首次运行导入原有自动启动配置，并关闭对应 libvirt
自动启动标志，由 LightStar 控制启动顺序：**宿主网络 → 数据存储 → 虚拟网络 → 客户机**。

恢复使用宿主 boot ID 区分宿主重启与同一次启动内的服务重启。同一次宿主启动中
重启服务不会重新拉起用户主动关机的客户机；首次导入只登记配置，后续宿主重启
才应用资源自动启动。恢复记录已完成的资源步骤，并重试失败的恢复过程。
实现见[自动恢复](../pkg/autostart/run.go)与[进度记录](../pkg/autostart/progress.go)。

## 6. 认证与权限

认证入口支持 Bearer Token、Cookie 会话与 HTTP Basic。用户有 `admin`、`guest`
两种角色；普通用户受路由规则与实例分配限制，v1 Token 还受到 scope 和有效期约束。
scope 在具体 handler 内判定：实例写接口要 `instance:rw`，镜像注册/删除要
`image:rw`，模板创建/删除要 `template:rw`，deploy-key secret 读取要 `secret:r`、
创建/删除要 `secret:rw`，Token 管理要 `admin` scope；`admin` scope 覆盖全部资源，
镜像/模板读取对已认证身份开放。`GET /api/v1/token/self` 返回调用方 Token 的名称、
owner、scope 与有效期，供 CI 自检。创建 Token 时可用权限组预设
`instance-read`/`instance-write`（客户机实例读/读写）、`catalog-read`/`catalog-write`（模板、
镜像与部署密钥读/读写）和 `node-service`（集群 manager 所需的 node scope 全量），
服务端展开为细粒度 scope 后存储；旧标识符
`ci-read`/`ci-write`/`admin-read`/`admin-write` 仍作为兼容别名接受。这组预设是 AI
控制循环与 CI 的最小权限入口，Dashboard 只显示对应的能力名称。
密码凭据使用哈希保存，Token 明文仅在创建时返回，会话关联认证版本，使账号权限或
密码变更能够使旧会话失效。具体规则见[Dashboard 权限说明](dashboard.zh-CN.md)。

跨节点的身份与多节点管理不属于本服务的职责；需要统一管理多个 LightStar 节点时
使用 PolarStar，见[多节点管理](multi-node-management.md)。

写 API、认证和控制台等操作形成审计记录，包含用户或 Token 名、动作、目标、
HTTP 状态和结果。Token、密码和项目初始化内容需要经过相应脱敏处理；实现入口见
[审计模块](../pkg/http/audit.go)与[认证工具](../pkg/http/api/utils.go)。

## 7. 部署与运行依赖

| 方式 | 服务与 libvirt 的关系 | 目录与网络要求 |
| --- | --- | --- |
| 原生安装 | systemd 启动服务，默认连接 `qemu:///system` | 分发静态资源、配置和证书，提供系统工具与文件访问权限 |
| Compose 仅客户端 | LightStar 容器连接宿主 libvirt socket | 挂载配置、数据和 socket；使用 host 网络及所需网络管理权限 |
| Compose 完整测试栈 | LightStar 与 libvirtd/QEMU 两个容器 | 共享 socket，磁盘路径一致；libvirtd 需要 KVM/TUN 与特权配置 |
| Kubernetes 示例 | 按清单部署相关容器 | 仍依赖宿主虚拟化能力、网络权限和持久卷，不改变单进程管理模型 |

服务默认监听 `0.0.0.0:10010`。原生启动按 `-crt:dir` 配置证书路径；容器入口脚本
在存在可用的 `crt`、`key` 时传入证书目录。静态资源和原生配置分别由
`-static:dir`、`-conf` 指定，容器环境变量由入口脚本转换成启动参数。

核心运行依赖包括 `virsh`、可连接的 libvirt/QEMU、`qemu-img` 与宿主网络工具。
项目预检和初始化还需要 `git`、SSH 工具和用于 seed ISO 的
`genisoimage` / `mkisofs` / `xorriso`；自动注入配置的客户机镜像需要 cloud-init，
SSH 接入需要 sshd，guest agent 可改善地址发现。

磁盘路径必须在 LightStar 与 QEMU 所在环境中一致且可访问。采用容器化 libvirtd 时，
还需持久化其虚拟机/网络定义目录；只保留 LightStar 配置卷不足以恢复完整系统。
操作步骤见[容器指南](../docker/README.zh-CN.md)、
[原生安装](../dist/README.zh-CN.md)和[Kubernetes 示例](../deploy/k8s/README.zh-CN.md)。

## 8. 可观测性与当前边界

`pkg/metrics` 每 30 秒采样宿主 CPU 与物理网卡速率，在内存中保留 24 小时，供
`/api/hyper/history` 查询；同一周期内用一次 `virsh domstats`（含 `--block`）
采集全部活动客户机的 CPU 时间、balloon 内存与块设备吞吐，最新值供
`/api/instance/usage` 查询，每台客户机最近 1 小时的序列供
`/api/instance/usage/history` 查询（只保存在内存，不落盘）；宿主历史还会在每个
采样点记录所有客户机磁盘吞吐的合计值，供性能卡片使用。事件由内存总线分发，
通过 SSE 输出最近事件和后续通知；
它们用于提示客户端重新读取资源状态，不是持久化消息日志。

任务记录写入 `tasks.json`，可在重启后查询既有记录，但执行中的 goroutine 不会
随文件恢复为工作流。各节点使用自己的 JSON 状态和进程锁，多实例共享配置目录
并不构成可并发写入的高可用部署。

面向 AI 的自动化测试所依赖的事实层已经落地，但边界需要明确：`diagnostics` 只给
环境侧判定与稳定词表，`logs` 提供带 SHA-256 的日志索引，`diff` 给出持久化/运行态
漂移，`bundle` 保存可校验的证据包，事件流带水位可续传；这些接口都是**只读事实**。
测试是否通过、失败的业务归因、发布/回滚决策属于上层 AI 控制循环与交付门禁，不能
由 LightStar 或模型自我批准；写行动则必须通过 Token scope、资源归属和审计校验。
当前事实层仍以单节点、内存事件与本地 JSON 为主，跨节点统一事实和事务回滚由上层
平台补齐，设计见 [AI 原生测试与交付架构](ai-native-test-delivery.md)。

路线图中的 TTL 自动回收、配额、多租户和 Prometheus 等能力，不能仅根据规划
文字视为已实现。跨节点调度也不在当前实现中；宿主指标有 24 小时历史，客户机
指标只在内存中保留最近 1 小时，两者都没有接入 Prometheus 等外部时序系统。后续设计以
[产品路线图](product-roadmap.md)为依据，现状以代码与测试为依据。

## 9. 开发与验证入口

构建要求为 Go 1.26 或更新版本。`make starctl` 构建 CLI，`make bin` 打包
原生服务与客户端，`make image` 构建 LightStar 和 libvirtd 镜像。

`go test ./...` 运行 Go 测试。端到端测试通过真实 LightStar HTTP 服务验证资源
管理，`make test-e2e` 对应 `tests/scenario.sh`，`make test-automation` 对应
`tests/automation.sh`。这些场景需要测试宿主，会创建和删除临时虚拟化资源，
配置与覆盖范围见[测试指南](../tests/README.zh-CN.md)。

修改接口时同时检查 handler、`schema`、CLI 与 Dashboard 的调用；修改持久化时
检查首次加载、已有配置兼容和重启恢复；修改磁盘与网络时使用相关端到端场景验证
底层状态。文档导航见[文档索引](README.md)。
