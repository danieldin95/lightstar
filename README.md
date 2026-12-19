# LightStar

LightStar 是面向 AI 的自动化测试平台，以 libvirt 作为虚拟化执行底座。它为 AI
Agent 与 CI/CD 控制循环提供可随时创建/销毁的虚拟环境，以及机器可读的环境事实，
并通过 Web Dashboard、REST API、`starctl` 命令行客户端和 Python SDK 暴露完整
生命周期；虚拟机、虚拟网络、存储和 Linux 网桥仍由同一套平台管理。

除虚拟机管理外，它还提供面向 AI Agent 与 CI 的自动化能力：客户机模板与镜像、
限权 API 令牌、后台任务、SSH 接入（浏览器 WebSSH 与用户态端口映射）、"从镜像
创建客户机、注入 deploy key、首次启动克隆 git 仓库"的项目环境，以及同一套
自动化 API 的 Python SDK。

当前产品围绕两类场景：可远程 SSH 的开发/测试环境，以及面向 AI Agent 与 CI 的
一次性自动化测试环境。两者共用同一套 Environment/Instance 模型与自动化 API。

所有项目文档及其英文版本见[文档索引](docs/README.md)。
模块职责、请求链路、持久化与部署拓扑见[架构说明](docs/architecture.md)。

版本 **2.1.0** 把命令行客户端由 `startctl` 更名为 `starctl`（使用 `startctl` 的脚本需要切换），并完善 PolarStar：Dashboard 展示集群健康、节点容量与用量、运行客户机用量和数据存储利用率；集群节点支持批量生命周期与移除操作；资源目录支持多选分发/删除；客户机磁盘带容量/分配并可跳转到所属数据存储；控制台与 WebSSH 保持管理面品牌。本版本还包含客户机生命周期/TTL 回收、失败批次回滚，节点本地 `/api`、`/api/v1`、Dashboard 与 Python SDK 契约保持不变。

该版本仍以文件和目录的形式管理本地数据存储与客户机镜像。虚拟机、快照和虚拟
网络仍由 libvirt 管理。已有的编号目录存储池会被就地导入，并保留其 UUID 和磁盘
路径。参见[容器与迁移指南](docker/README.zh-CN.md)。

<!-- TOC -->
## 目录

- [截图](#截图)
- [面向 AI 的自动化测试](#面向-ai-的自动化测试)
  - [当前状态与下一步](#当前状态与下一步)
- [使用 Docker Compose 运行](#使用-docker-compose-运行)
  - [PolarStar 集群管理面](#polarstar-集群管理面)
  - [升级](#升级)
- [Dashboard 与 CLI](#dashboard-与-cli)
- [自动化与项目环境](#自动化与项目环境)
  - [可自动化的能力](#可自动化的能力)
  - [Token 与 scope](#token-与-scope)
  - [端到端示例](#端到端示例)
  - [首次启动、日志与清理](#首次启动日志与清理)
  - [服务端依赖](#服务端依赖)
- [测试](#测试)
- [仓库目录结构](#仓库目录结构)
<!-- /TOC -->

## 截图

客户机实例、虚拟网络、Linux 网桥和本地数据存储的截图见
[Dashboard 指南](docs/dashboard.zh-CN.md)。

## 面向 AI 的自动化测试

LightStar 是 AI 驱动测试交付的**执行底座与事实底座**。Dashboard 只是便利入口，
真正的产品契约是 AI Agent 或 CI 编排器直接驱动的机器可读接口：

1. **规划** — 通过 `/api/v1` 选择模板/镜像，创建一次性的客户机或项目环境。
2. **执行** — 等待后台任务与就绪状态，通过 SSH/WebSSH 或用户态端口映射运行
   测试，需要时调用 bootstrap rerun 重跑项目初始化。
3. **观察** — 读取带稳定词表的环境事实：诊断（`errorClass`、`stage`、
   `suggestedAction`）、带 SHA-256 的日志索引、持久化/运行态漂移，以及可续传的
   事件流。
4. **取证** — 采集证据包（脱敏 XML、日志、快照引用、诊断），每个条目带哈希，
   客户机删除后仍可回放判定依据。
5. **判定与清理** — AI Agent 或交付门禁给出 PASS/FAIL，再删除环境；证据包继续
   保留且可校验。

两条性质让 AI 控制循环可以安全使用：环境事实是只读的，并与业务判定严格分层；
所有动作都通过限权 API Token（`instance-read`、`instance-write`、`catalog-read`、
`catalog-write`）执行，任务、事件与错误契约确定。`starctl`、Python SDK 与
Dashboard 共用同一套 API，AI Agent、CI 任务和人工操作遵循同一契约。LightStar
如何实现这层底座见[架构说明](docs/architecture.md)，上层控制循环（事实
sidecar、护栏网关、证据与交付门禁）见
[AI 原生测试与交付架构](docs/ai-native-test-delivery.md)。

### 当前状态与下一步

AI 自动化测试的底座在当前代码库中已经具备：`/api/v1` 与限权 Token、镜像/模板、cloud-init
项目环境与 bootstrap、SSH/端口映射/WebSSH、环境事实层（诊断/日志哈希/漂移/
证据包/事件水位）、PolarStar 多成员集群环境，以及管理面 VXLAN 网络与成员静态 IP
分配。自动化 skill 位于 [docs/automation](docs/automation/README.md)：直连节点用的
[SKILL.md](docs/automation/SKILL.md) 和打包给 PolarStar 的
[`polarstar-env` skill](docs/automation/polarstar-env/SKILL.md)。下一阶段补齐四类能力：

- **运行闭环**：TTL/janitor、按 label 批量回收、任务取消、失败补偿与任务队列
  并发上限（当前环境仍需显式删除，TTL 与批量回收尚未实现）。
- **运行产物**：产物 API、结构化运行结果与日志 follow（当前报告仍由 CI/AI
  通过 SSH/rsync 回收）。
- **测试拓扑**：环境 link、多网络、拓扑编辑器与节点段状态对账仍待实现；
  共享 VXLAN 网络与成员静态 IP 分配已经实现。
- **可观测与治理**：Prometheus `/metrics`、配额/限流、OpenAPI/webhook；
  PolarStar 的放置/准入自动化、集群事件与节点段对账。

开发环境方向补"持久化与体验"：`persistent` 生命周期、空闲关机、端口映射持久化、
快照回滚、deploy key 复用/轮换。完整差异、优先级与实施顺序见
[能力补齐建议](docs/capability-gaps.md)，实现状态见
[产品路线图 v0.13](docs/product-roadmap.md)。

## 使用 Docker Compose 运行

在装有 libvirt 和 Docker Compose 的宿主机上，构建并运行 LightStar 客户端：

```bash
git clone https://github.com/danieldin95/lightstar.git
cd lightstar
git checkout v2.1.0
docker build -f docker/Dockerfile -t lightstar:2.1.0 .
LIGHTSTAR_SOCKET=/var/run/libvirt \
  docker compose -f docker/docker-compose.yml up -d --no-build lightstar
```

当 `/opt/lightstar/cert` 中存在证书时，服务监听 `https://<host>:10010`，否则
使用 HTTP。配置存储在 `/opt/lightstar/conf`，默认数据存储在
`/opt/lightstar/data` 下。若要使用自包含的测试宿主机，可用 `make image`
构建两个镜像，并运行
`docker compose -f docker/docker-compose.yml up -d --no-build`。

[GHCR 软件包](https://github.com/users/danieldin95/packages/container/package/lightstar)
中也包含客户端镜像。访问权限取决于其 GitHub 可见性和权限设置。

若要在 Linux 上原生安装，请用 `make bin` 构建自解压安装包，并遵循
[二进制安装指南](dist/README.zh-CN.md)。

### PolarStar 集群管理面

[![PolarStar 架构：管理自治 LightStar 节点的中心化控制面](docs/images/multi-node-architecture.svg)](docs/images/multi-node-architecture.svg)

**PolarStar 架构示意。** Dashboard（10011）、`starctl` 与 SDK/CI 经 PolarStar
访问集群；PolarStar 维护节点注册表、带显式 `partial` 结果的聚合读、向恰好一个
节点路由写操作并做放置决策。PolarStar 持有自己的账号、Token、审计日志与集群
元数据，但不连接 libvirt、不保存资源事实，也不进入客户机数据面。每个 LightStar
节点保持自治，是其客户机、网络、数据存储、任务、事件与证据的唯一事实源；节点
本地 Dashboard/API/CLI 不经过 PolarStar，管理面故障不影响节点本地使用。各条路径
详见[多节点管理设计](docs/multi-node-management.md)。

同一个镜像也能以独立容器运行集群管理面。它的状态放在 `/opt/polarstar/conf`，
监听 10011，不需要 libvirt；完整说明见
[容器指南](docker/README.zh-CN.md#polarstar集群管理面容器)。

```bash
mkdir -p /opt/polarstar/conf
docker compose -f docker/docker-compose.polarstar.yml up -d

# 与节点同机部署时叠加两个文件
docker compose -f docker/docker-compose.yml \
               -f docker/docker-compose.polarstar.yml up -d lightstar polarstar
```

节点用带 `node-service` scope 的 service token 登记一次即可
（`starctl cluster node add`）；没有管理面时节点也能独立工作。
自签名实验节点可用 `--insecure` 按节点跳过 TLS 校验；没有联邦面的 2.0.1 节点
可用 `--auth legacy_basic --username … --password …` 只读接入。
PolarStar 自己用户库里 `guest` 角色的账号也能登录；在管理面它是 **owner 自助** 身份：
能浏览统一视图、管理自己账号的 token 与 Codex 认证、创建/管理/删除自己的环境与
catalog 资源（模板/镜像/部署密钥，owner 固定为自己），并能对自己名下的客户机使用
console/SSH；不能管理用户、其他账号资源、节点/网络/存储/客户机写操作，也不能使用
目录以外的通用节点代理。节点 listener 的 guest 密码会话仍是只读；guest token 继续按
显式 scope 授权。

集群自动化（跨节点环境/拓扑编排）建立在同一控制面之上，范围与阶段见
[多节点自动化与拓扑环境设计](docs/automation-multi-node.md)。Phase A 增加单成员集群
环境，Phase B1 增加多成员环境，Phase C 增加管理面 VXLAN 网络（Networks → Create
Network）、模板网络选择、成员静态 IP 分配与节点段 API；环境 link、多网络、拓扑编辑器
与节点段状态对账仍属后续。VXLAN mesh 实现细节见
[VXLAN Mesh 实现说明](docs/vxlan-mesh.md)。

### 升级

重新构建或拉取客户端镜像，然后仅重建客户端容器；配置、证书和数据存储卷会被
复用：

```bash
docker build -f docker/Dockerfile -t lightstar:2.1.0 .
docker compose -f docker/docker-compose.yml up -d --no-build lightstar
```

使用已发布的镜像时，请在 `up` 命令之前执行 `docker compose pull lightstar`，
而不是本地构建。
管理面同理：拉取或构建镜像后重建 `polarstar`，节点注册表随配置卷保留。

## Dashboard 与 CLI

Web Dashboard 管理客户机生命周期与设备、快照、存储、虚拟网络、Linux 网桥、
审计日志和用户账号，并支持管理员与客户机两种角色以及按客户机实例分配。功能、
角色、权限和截图见 [Dashboard 指南](docs/dashboard.zh-CN.md)。

`starctl` 在 shell 中提供相同的管理功能，并且包含在容器镜像中。认证、命令、
脚本和故障排查见 [starctl CLI 指南](docs/cli.md)。

`auth.json` 只保存 bcrypt 哈希，忘记密码后无法从文件恢复。可离线重置：
`starctl passwd-reset --conf /etc/lightstar --user admin --generate` 会写入新的
哈希和凭据版本，并只打印一次生成的密码；运行中的 LightStar 会在约 2 秒内热加载
`auth.json`，无需重启（凭据版本轮换仍会使旧会话失效）。容器部署可执行
`docker exec lightstar /usr/bin/starctl passwd-reset --conf /etc/lightstar
--user admin --generate`，容器会自动生效；加 `--hash` 只打印哈希和凭据版本，不
修改 `auth.json`。

Dashboard 还包含 **自动化中心**（实例模板、镜像库、项目环境、部署密钥、任务中心），
每个客户机详情页也提供 SSH 接入面板。API 访问令牌归入用户管理：**用户** 页面的
**访问令牌** 标签页可以为任意账号签发、筛选和吊销带 scope 的 Token；PolarStar 管理面上
的 guest 另有仅来宾可见的 **访问令牌** 页，可管理自己账号的令牌。

## 自动化与项目环境

LightStar 在 Dashboard API 之外提供版本化的自动化 API（`/api/v1`）。同一套能力
也可以通过 `starctl` 和 Python SDK（`python/lightstar`）调用，Dashboard 的自动化
中心同样基于它实现：AI Agent 或 CI 任务可以注册镜像、按模板创建客户机、等待 SSH
就绪、转发端口、读取环境事实、采集证据，并在结束后删除全部资源，全程不依赖
Dashboard。

### 可自动化的能力

| 能力 | 说明 | 入口 |
| --- | --- | --- |
| 镜像库 | 把数据存储中已有的 qcow2/raw 文件注册为镜像，或把关机客户机的系统盘导出为独立镜像；识别格式并记录 sha256 | `starctl image ...`、`/api/v1/image`、`/api/v1/instance/{id}/export` |
| 实例模板 | 固化镜像、CPU/内存、网卡与初始用户；被实例或环境引用时自动受保护 | `starctl template ...`、`/api/v1/template` |
| 限权 API 令牌 | 管理员可签发，可限定资源 scope、过期时间并随时吊销，创建时可用 `instance-read`/`instance-write`/`catalog-read`/`catalog-write`/`node-service` 以及管理面专用的 `cluster-read`、`cluster-write`、`env-automation` 等权限组；PolarStar 管理面上的 guest 也可在访问令牌页自助管理自己账号的 Token（仅自己账号；guest token 只能签发自身 scope 子集）；令牌所有者也可以用它登录 Dashboard | `用户 → 访问令牌`（管理员）/ **访问令牌**（guest）、`starctl token ...`、`/api/v1/token` |
| 客户机生命周期 | 按模板或镜像建机、标签、批量创建、幂等重试（进程内缓存）与等待 SSH | `starctl guest ...`、`/api/v1/instance` |
| SSH 与端口映射 | SSH 接入信息、无 cloud-init 镜像的手工地址、宿主端口转发（默认监听 `0.0.0.0`，可用 `--bind` 收窄）与 WebSSH | `starctl guest ssh`、`starctl guest portmap`、`/api/v1/instance/{id}/ssh` |
| 项目环境 | Deploy Key、访问预检、首启克隆、创建后钩子与引导日志 | `starctl environment ...`、`/api/v1/environment` |
| Agent 认证 | **按账号**分别保存 Codex API Key/auth.json、DeepSeek 与 codex-lb 凭据；环境使用其 owner 的认证（未配置时不注入、不回退）；引导使用该账号所选默认项及其模型/思考模式；管理员可切换账号，guest 密码会话/guest token 可管理自己的认证；可下载所选账号各提供方的 `~/.codex` 配置包 | PolarStar **资源目录 → Codex 认证**、`starctl catalog auth ...`、`/api/v1/catalog/auth` |
| 集群网络 | 管理面 VXLAN 网络：按节点维护段，模板可选择网络，环境成员静态分配 IP | PolarStar **网络**、`/api/v1/cluster/networks` |
| 环境诊断 | 环境侧 `errorClass`、阶段、退出码与 `suggestedAction`，不输出业务结论 | `starctl guest diagnostics`、`/api/v1/instance/{id}/diagnostics`、`/api/v1/environment/{name}/diagnostics` |
| 日志索引 | 串口与引导日志的 sha256、大小、首次出现时间，供只读事实消费方同步 | `starctl guest logs` / `guest log`、`/api/v1/instance/{id}/logs` |
| 证据包 | 一次可校验的现场采集：快照 id、脱敏后的 domain XML、日志、就绪事实与诊断 | `starctl guest bundle`、`/api/v1/instance/{id}/bundle`、`/api/v1/instance/{id}/forensics` |
| 配置漂移 | 持久化定义与运行态 domain 的结构化 diff（磁盘、网卡、通道、串口） | `starctl guest diff`、`/api/v1/instance/{id}/diff` |
| 任务与事件 | 批量与异步创建的持久化后台任务，以及带可续传 id 的 SSE 事件流 | `starctl task ...`、`/api/v1/task`、`/api/v1/events` |

管理面 catalog 还**按账号**保存 Codex、DeepSeek 与 codex-lb 的 Agent 认证：管理员和每个
来宾各有自己的记录，环境使用其 owner 的认证，未配置的 owner 不会获得认证（不回退到
admin 或节点 catalog）。每个账号的三种认证可以同时保存；Dashboard 选择的默认项及其
模型/思考模式由 bootstrap 写入客户机 `~/.codex`。管理员可在 Codex 认证页切换账号代管；
PolarStar 管理面上的 guest 密码会话和拥有 `env-automation`/`owner-admin` 的 guest token
可管理自己的认证（节点 listener 仍只允许管理员/`secret` scope token 管理）。字段与
`catalog auth` 命令见 [Dashboard 指南](docs/dashboard.zh-CN.md#资源目录) 和
[CLI 指南](docs/cli.md)。

诊断、日志、漂移与证据包是控制循环行动前消费的只读事实；写操作仍走普通的
客户机与环境 API。诊断只判定环境侧故障（磁盘、启动、cloud-init、网络、SSH、
引导超时），把克隆失败、创建后钩子失败等客户机内部问题标为 `envSide: false`，
业务归因仍由调用方负责。证据包存放在客户机目录之外，客户机删除后依然保留；
XML 中的控制台口令会被脱敏，cloud-init user-data 不会进入证据包。每个事件都带
`id` 与 `seq`，断线后用 `Last-Event-ID`（或 `?lastEventId=`）可无缺口续传；
水位已滚出环形缓冲区时会收到 `stream.reset`，此时应通过 API 重新对账。
`instance:r` Token 可以读取全部事实，但不能采集证据包。Dashboard 在客户机页的
**诊断** 入口与项目环境详情中展示同一组事实：判定、可下载的日志索引、漂移，
以及证据包的采集、查看与删除。基于这些事实构建的
AI 原生测试与交付平台设计见
[docs/ai-native-test-delivery.md](docs/ai-native-test-delivery.md)。

### Token 与 scope

Token 通常由管理员创建（在 **用户 → 访问令牌** 标签页为任意账号签发，或使用
`starctl token ...`）；PolarStar 管理面上的 guest 也可在侧栏 **访问令牌** 页
（`#/tokens`）管理自己账号的 Token（仅自己账号；guest token 只能签发 scope 不超过
自身的 Token）。明文只在创建时返回一次。`--expires` 接受 Go duration
（`24h`）或 RFC3339 时间；不指定 scope 时默认为 `instance:rw`。令牌所有者还可以
用 Token 登录 Dashboard：登录页的 **访问令牌** 模式、把 Token 粘贴到密码框，
或 HTTP Basic `用户名:令牌`。这样建立的会话携带该 Token 的 scope，并在 Token
被吊销或过期后立即失效。

Token 通常用权限组签发。创建时权限组会展开为下面的细粒度 scope，令牌保存
展开后的列表，API 响应同时返回匹配的 `groups`。组标识符对 API/CLI 保持稳定，
Dashboard 显示其实际能力名称，避免名称与授予的权限不符：

| 权限组标识 | 展开为 | Dashboard 显示 |
| --- | --- | --- |
| `instance-read` | `instance:r` | 客户机实例 · 只读 |
| `instance-write` | `instance:rw` | 客户机实例 · 读写 |
| `catalog-read` | `template:r`、`image:r`、`secret:r` | 目录与部署密钥 · 只读 |
| `catalog-write` | `template:rw`、`image:rw`、`secret:rw` | 目录与部署密钥 · 读写 |
| `node-service` | `node:identity:r`、`node:facts:r`、`node:instances:r/rw`、`node:networks:r/rw`、`node:datastores:r/rw`、`node:catalog:r`、`template:r/rw`、`image:r/rw`、`secret:r/rw` | 节点服务 |
| `cluster-read` | `cluster:r` | 集群 · 只读 |
| `cluster-write` | `cluster:r`、`cluster:rw` | 集群 · 读写 |
| `env-automation` | `catalog:r`、`env:rw` | 环境自动化 |

最后三个预设仅在 PolarStar 管理面（`10011` 端口）提供。跑环境自动化时只勾选
**环境自动化**，即可读取目录、管理令牌所属账号的托管环境并查看相关任务。
该组不授予节点代理或集群级权限，但可管理令牌所属账号自己的 Codex 认证。PolarStar 管理面上 guest 所属账号的 token 只能拥有
**集群 · 只读**、**环境自动化**、**所属资源 · 读写** 三组及其细粒度子集；
`cluster-write`（`cluster:rw`）与 `admin` scope 只允许 admin 账号名下的 token（guest
签发返回 422，Dashboard 对 guest 隐藏 **集群 · 读写**）；节点 listener 的节点侧 scope
不受这三组限制，但 guest token 不得携带 `admin`。PolarStar 管理面上 guest 密码会话和
guest-owned token 还可以在 **访问令牌** 页自助管理自己账号的 token（列表/创建/吊销，
不能指向其他账号；guest token 只能创建自身 scope 子集，否则 403）；节点 listener 与
legacy `/api/user/{name}/token` 仍仅管理员可用。

凡接受 scope 的地方都可以直接使用权限组名：`starctl token create ci
--scope instance-write --scope catalog-read ...`，或 Dashboard 创建对话框里的复选
框。旧标识符 `ci-read`、`ci-write`、`admin-read`、`admin-write` 仍作为
兼容别名接受。也可以混用细粒度 scope；只用细粒度 scope 创建的 Token 同样会报告
其完整持有的权限组。

以 Token 登录的客户机角色会看到按权限控制的 **自动化中心**：Token 带任意 scope
就会出现导航入口，**部署密钥** 标签页需要 `secret:r` 或 `secret:rw`，创建/写入
操作只在与 scope 匹配时出现（例如 `instance-write` 可以创建客户机与环境，但不能注册
镜像或管理部署密钥）。目录与部署密钥接口对 Token 身份按 scope 授权，即使 Token
属于客户机账号；非 Token 的密码会话仍然要求管理员角色。密码登录的客户机角色
行为不变，仍然看不到自动化中心。

| scope | 授予 |
| --- | --- |
| `admin` | 全部自动化资源，以及 Token 的创建、列表与吊销 |
| `instance:rw` | 创建、修改、删除客户机与环境、端口映射和任务记录 |
| `instance:r` | 只读客户机 Token，适合不允许写操作的 CI 巡检 |
| `image:rw`、`template:rw` | 注册/删除镜像，创建/删除模板 |
| `image:r`、`template:r` | 读取镜像与模板 |
| `secret:r`、`secret:rw` | 列出 Deploy Key 并下载公钥 / 创建与删除 Deploy Key |

scope 可组合，CI Token 可以用重复的 `--scope` 组合权限组：

```bash
starctl token create ci --scope instance-write --scope catalog-read --expires 720h
# 展开为：instance:rw template:r image:r secret:r
```

`starctl token whoami`（或 `GET /api/v1/token/self`）输出当前 Token 的名称、
owner、scope 与过期时间，是排查 403 最快的方式。客户机、镜像和模板的读接口只要
求已认证身份（客户机仍受 owner 限制）；Deploy Key 的读接口需要 `secret:r` 或
`secret:rw`。带 `:r` 的 scope 用于签发“不能写”的 Token。

### 端到端示例

```bash
# 每台宿主一次：管理员签出 CI Token
starctl token create ci --scope instance-write --scope catalog-write --expires 720h
export LIGHTSTAR_TOKEN=...        # 也可以每条命令带 --token

# 每个镜像一次：注册文件并建模板
starctl image register ubuntu-24.04 --datastore datastore@01 \
  --file ubuntu-24.04-server-cloudimg-amd64.img --os-family ubuntu --user ubuntu
starctl template create ubuntu --image ubuntu-24.04 --network virbr0 \
  --cpu 2 --mem 2048 --min-disk 10GiB --protected

# 需要时：把准备好的关机客户机系统盘导出为新镜像（backing 链会展平）
starctl image export golden-dev --guest my-dev --os-family ubuntu --user ubuntu

# 每个仓库一次：服务端生成 deploy key（私钥不会离开服务器）
starctl secret create gh-deploy
# 把输出的公钥加到仓库的 Deploy Keys

# 每个任务：注入用户公钥建环境，等待 SSH 就绪
starctl environment create app-dev --template ubuntu \
  --project-url git@github.com:acme/app.git --ref main \
  --secret gh-deploy --ssh-key ~/.ssh/id_ed25519.pub --wait

# 跟踪克隆与创建后命令的输出
starctl environment log app-dev --follow
```

不需要仓库时，
`starctl guest create ci-123-1 --template ubuntu --clone linked --start --wait`
完成同样的等待：轮询 `/api/v1/instance/{id}/status`，直到客户机 running、
拿到 IP 且 SSH 端口可达。`starctl guest ssh <guest>` 输出 ssh 命令、
`~/.ssh/config` 片段和 WebSSH 地址；
`starctl guest portmap add <guest> --guest-port 22` 通过用户态代理转发客户机
端口，`--bind` 选择监听地址（默认 `0.0.0.0` 即所有网卡；设为 `127.0.0.1`
仅本机），服务端的 `--public:host` 或 `LIGHTSTAR_PUBLIC_HOST` 只改变对外公布的
连接地址。没有 cloud-init 的镜像可用 `starctl guest address set` 手工录入
SSH 地址后接入。

### 首次启动、日志与清理

首次启动时 cloud-init 会注入用户公钥与 deploy key，将 deploy key 安装到登录用户的
`~/.ssh/lightstar_deploy_key`（独立自动化仓库为 `lightstar_auto_deploy_key`）并保留，
随后把仓库克隆到客户机（可选执行 `--post-create`），客户机即可通过 SSH 访问。只有
临时暂存副本会被清理。这些
步骤在环境任务结束之后才在客户机内完成，因此可用
`starctl environment log app-dev --follow`（或 Dashboard 的
**查看详情 → 查看引导日志**）跟踪克隆与创建后命令的输出、阶段
（`clone`、`post-create`、`done`）与退出码；日志来自宿主侧保留的串口控制台
文件（`<guest>/console.log`），不依赖客户机内的 agent 或 SSH，失败时命令以非
0 退出。WebSSH 在浏览器内完成加密的 SSH 会话（支持密码或私钥登录），服务端只
转发字节，并且只允许连接到当前登录用户有权访问的客户机地址。

耗时操作会记录到**任务中心**：批量创建与 `?async=true` 请求返回 `202` 和
`taskId`，用 `starctl task show` 轮询。任务记录在重启后保留，而
`Idempotency-Key` 幂等缓存（24 小时）和事件流只存在于进程内。
`DELETE /api/v1/task/{id}?withInstances=true` 会同时删除该任务已创建的客户机。
环境回收仍依赖显式 `DELETE /api/v1/environment/{name}` 或删除客户机；TTL 自动
回收、按 label 批量删除与 janitor 尚未实现，已列入[能力补齐建议](docs/capability-gaps.md)。

### 服务端依赖

`git`、`ssh-keygen`（openssh-client）以及用于 cloud-init seed 的
`genisoimage`（或 `mkisofs`/`xorriso`），容器镜像已包含。客户机镜像需要
cloud-init 与 sshd（若包管理器可用，bootstrap 会通过 cloud-init 安装 `git`）。

完整命令清单、scope 矩阵、错误码表和排查顺序见
[自动化工作流实战](docs/automation.md)；命令参考见
[starctl CLI 指南](docs/cli.md)；SDK 用法见 [Python SDK](python/README.md)；
端到端套件为 `tests/automation.sh`（`make test-automation`）。实现状态与分阶段
路线见[产品路线图 v0.13](docs/product-roadmap.md)，下一批能力与优先级见
[能力补齐建议](docs/capability-gaps.md)。

## 测试

使用 Go 1.26 或更新版本构建和测试。使用 `go test ./...` 运行 Go 测试。端到端
场景需要运行中的测试服务器，并会创建临时的客户机、网络和存储资源：

```bash
LIGHTSTAR_URL=https://127.0.0.1:10010 \
LIGHTSTAR_PASSWORD=<password> make test-e2e
```

参见[场景配置与覆盖范围](tests/README.zh-CN.md)。场景脚本位于
`tests/scenarios/`，入口为 `tests/scenario.sh`。

`make test-automation` 运行 `/api/v1` 自动化套件（`tests/automation.sh`，模块在
`tests/scenarios/automation/`），`make test-python` 运行 Python SDK 测试。两者
分别见 [tests/README.zh-CN.md](tests/README.zh-CN.md) 和
[python/README.md](python/README.md)。

## 仓库目录结构

```text
lightstar/
├── cmd/
│   ├── lightstar/       # 服务端入口
│   ├── polarstar/       # PolarStar 集群管理面入口
│   └── starctl/        # HTTP 命令行客户端
├── pkg/                 # 后端模块与公共数据模型
│   └── http/
│       ├── api/         # 资源管理与自动化 API
│       └── static/      # Dashboard、控制台与 WebSSH 资源
├── docs/                # 架构、Dashboard、CLI、自动化、路线图与能力补齐建议
├── docker/              # 镜像、Compose 与容器入口脚本
├── dist/                # 原生安装资源与 systemd 单元
├── deploy/k8s/          # Kubernetes 部署示例
├── tests/               # 端到端场景、自动化套件与测试说明
├── python/              # 自动化 API 的 Python SDK
├── misc/                # 示例、Ansible playbook 与截图
├── vendor/              # 随仓库提供的 Go 依赖
├── Makefile             # 构建、打包与测试入口
└── go.mod               # Go 模块与依赖定义
```

各后端包的职责见[源码目录与模块职责](docs/architecture.md#2-源码目录与模块职责)。
Go 单元测试与对应包放在一起，端到端场景位于 `tests/scenarios/`，自动化套件位于
`tests/scenarios/automation/`。

LightStar 基于 [GPL-3.0](LICENSE) 许可证发布。
