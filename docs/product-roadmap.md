# LightStar 产品路线图：自动化测试优先

> 状态：草案 v0.1（2026-12-06）
> 性质：产品方向与能力规划，不含实现代码
> 前置阅读：[Dashboard 指南](dashboard.md)、[startctl CLI 指南](cli.md)、[E2E 场景](../tests/README.md)、[容器与迁移指南](../docker/README.md)
> 说明：API 路径、字段与代码标识保持英文；正文为中文。

---

## TL;DR（一页纸）

- **定位**：单机/小集群的 libvirt 管理面，以"强自动化接口 + 开发体验"为核心差异；不做 OpenStack / KubeVirt 替代。
- **首要场景**：CI/CD 按需创建一次性 VM 与测试拓扑，注入初始化配置，跑完自动回收，失败可留现场。
- **Phase 1 MVP 的目标**：让一个 CI 流水线能用 **一条命令 + 一份模板** 在 60 秒内拿到可 SSH 的测试机，失败可诊断、资源不泄漏。
- **Phase 1 包含 9 个能力**：API Token 与 v1 契约、标签/幂等/批量、模板与 linked clone、cloud-init 与 guest agent、就绪检测与 IP 发现、异步任务与事件、TTL 与清理、端口映射与 WebSSH、每 VM 指标。
- **不重写内核**：复用现有 VM/快照/网络/存储/zone/审计能力，核心新增是"任务与事件层"，以及把已有的 `pkg/proxy`、`sshy` 半成品接线。
- **预计规模**：约 30–40 人日；单人 7–8 周，2–3 人并行 4 周左右。

---

## 1. 定位与目标用户

### 1.1 一句话定位

> LightStar 是面向 libvirt 宿主机/小集群的轻量管理面，让"测试环境"和"开发工作站"可以像云资源一样被 API 编排，同时保留单机部署的简单性。

### 1.2 目标用户与场景

| 优先级 | 用户 | 场景 | 关键诉求 | 成功标准 |
| --- | --- | --- | --- | --- |
| P1 | CI 工程师 / 测试开发 | 每次流水线创建 N 台一次性 VM，跑测试后销毁 | API 驱动、无人值守、可诊断、零残留 | 创建到 SSH 可达 ≤ 60s；失败留现场；TTL 自动回收 |
| P2 | 平台/运维 | 多团队共享一台或几台宿主机 | 配额、项目隔离、审计 | 超额创建被拒；资源账单可追溯 |
| P3 | 开发者 | 浏览器进入远程开发机，持久化 + 快照回滚 | 控制台、端口转发、GPU/嵌套虚拟化 | 一键进入桌面；关机不丢状态 |
| P4 | 自动化框架作者 | 用 Python/pytest/Terraform 驱动 LightStar | SDK、OpenAPI、稳定契约 | 框架接入无需读源码 |

### 1.3 产品原则

1. **先让"一次 CI 运行"完整跑通**，再加平台化能力；每期必须有可演示闭环。
2. **API 是产品的一等公民**：UI 和 `startctl` 都是 API 的消费者，不为某端开小灶。
3. **保持轻量**：单二进制 + JSON 配置文件 + libvirt；不引入数据库、消息队列、外部依赖。
4. **复用不重造**：初始化复用 cloud-init，网络复用 libvirt/dnsmasq，端口转发复用 userspace proxy，镜像复用 `qemu-img`。
5. **默认安全**：Token 可撤销可限权；初始化配置（可能含密钥）不进日志与审计；端口映射默认只绑 `127.0.0.1`。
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
| 多节点 | zone 配置 + `/host/{name}/api/` 反向代理 | `pkg/http/host.go` |
| 可观测 | 宿主机 CPU/NIC 24h 采样、实例 CPU time、完整审计 + CSV | `pkg/metrics`、`pkg/service/history.go` |
| 控制台 | noVNC Web 控制台（`/ui/console`、`/ui/lite`）+ ws 图形代理 + 审计 | `pkg/http/ext.go` |
| 自启恢复 | autostart + 宿主机 `boot_id` 断点续跑 | `pkg/autostart` |
| 自动化入口 | REST API + `startctl --json` + 稳定退出码 | `cmd/startctl` |

### 2.1 两块"半成品"（投入产出比最高）

| 半成品 | 现状 | 说明 |
| --- | --- | --- |
| `pkg/proxy` | 已实现"本机 TCP 监听 → websocket → 目标"的完整链路，但**没有任何地方 import** | 端口映射/远程访问的现成引擎 |
| `pkg/http/static/sshy` | WebSSH 前端资源已随二进制分发、已加入免认证静态路径，但**没有路由、没有 UI 入口** | 浏览器内 SSH 终端的现成前端 |
| `/api/proxy/tcp` | 只"列出" SSH(22)/RDP(3389) 目标，且仅对 NAT+DHCP 网络有效 | 与 `pkg/proxy` 接线即可形成能力 |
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
| 端口映射 | `pkg/proxy` 未接线 | 无 per-VM hostPort→guestPort API | 浏览器预览/IDE 访问要手工搭 | P1 |
| WebSSH | sshy 未接线 | 无浏览器内终端 | 开发者只能用 noVNC | P1 |
| 每 VM 指标 | 仅宿主机采样 + 实例 CPU time | 无 per-VM CPU/内存/IO/网络指标、无 Prometheus | 无法监控/告警/flaky 归因 | P1 |
| health/契约 | 无 | 无 `/api/health`、无版本前缀 | 编排系统无法健康检查 | P1 |
| 静态 IP/DNS | 仅 DHCP 范围 | 无保留、无 DNS 名 | 多机测试互相访问靠扫网段 | P2 |
| 隔离网络 | 手工创建 | 无"每测试自动建网" | 并行测试互相干扰 | P2 |
| 在线/自动快照 | 关机态快照 | 无 live/内存快照、无定时 | 测试前打点需停 VM | P2 |
| 配额/项目 | 仅角色 + 实例指派 | 无项目、无配额 | 多团队共享不可控 | P2 |
| SDK/生态 | 仅 REST + startctl | 无 OpenAPI/SDK/Terraform/Ansible | 接入成本高 | P2 |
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
| M13 测试编排 | Sandbox API（网络 + N 台 VM + 等待就绪，一次调用） | Phase 2 |
| M14 工作站 | GPU/PCI/vGPU、nested、USB/音频/共享文件夹、定时/空闲策略、备份导出、迁移 | Phase 3 |

---

## 5. Phase 1 MVP：CI 可用的最短闭环

### 5.1 目标与 Definition of Done

**目标**：CI 流水线用"一条命令 + 一份模板"创建可 SSH 的测试机，测试结束自动回收；失败时能拿到现场。

**Definition of Done（全部满足才算完成）**：

1. 管理员可创建/撤销**限权 Token**，CI 用 `Authorization: Bearer` 调用。
2. 可注册模板（含 cloud 镜像、默认规格、默认用户），并从模板**并行创建 3 台** VM（linked clone）。
3. 创建请求支持 `cloudInit.sshKeys`，**60 秒内** `ssh` 可达（KVM + cloud 镜像 + guest agent 条件下）。
4. `GET /api/v1/instance/{id}/status` 返回 `ready/ip`；`GET /api/v1/events` 能收到 `instance.ready`。
5. 支持 `ttl`，到期自动回收；支持按 label 批量删除；**0 残留**（janitor 可验证）。
6. 失败时 `POST /api/v1/instance/{id}/forensics` 产出快照 + 串口日志 + 屏幕截图。
7. 可创建端口映射（hostPort → guestPort），并打印可访问地址。
8. 浏览器可打开 WebSSH 终端（复用 `sshy` + `pkg/proxy`）。
9. `GET /metrics` 输出 per-VM CPU/内存/状态等 Prometheus 指标。
10. `startctl` 覆盖上述能力；E2E 场景新增覆盖；文档更新。

### 5.2 范围（In / Out）

**In（Phase 1 交付）**：M1–M8；`/api/v1` 新前缀；`startctl` 新子命令；E2E 场景 5 个新场景；OpenAPI 摘要。

**Out（Phase 1 不做）**：项目/配额/SSO、静态 IP/DNS、在线快照、Sandbox 编排、GPU/PCI、Windows sysprep、live migration、跨节点事件同步。

### 5.3 能力详设

#### 5.3.1 API Token 与 v1 契约（M1）

- **Token**：
  - `POST /api/v1/token`（管理员，Basic 或已有 session）：`{"name":"ci-runner","scope":["instance:rw","template:r"],"expires":"168h"}` → `{"id","token","name","scope","expiresAt"}`；`token` 只在响应中出现一次，落盘只存哈希。
  - `GET /api/v1/token`（管理员）列出元信息；`DELETE /api/v1/token/{id}` 立即吊销。
  - 认证中间件顺序：`Bearer` → `session cookie` → `Basic`；`scope` 在权限规则之前判定。
  - 审计中的 `user` 记为 `token:<name>`，与真人操作可区分。
- **health/version**：
  - `GET /api/health`（免认证）：`{"status":"ok","version":"1.0.0"}`，仅用于 liveness。
  - `GET /api/v1/health`（认证）：额外返回 `libvirt` 可达性、宿主机容量、janitor/task 是否在跑。
- **错误码规范**：400 参数错误、401 未认证、403 无权限/超配额、404 不存在、409 冲突/幂等键冲突、422 语义错误（如镜像格式不支持）、429 限流、503 依赖不可用（libvirt/guest agent）。响应体统一 `{"error":{"code","message"}}`。

#### 5.3.2 标签、幂等、批量（M2）

- **labels**：`map[string]string`，键 `^[a-z0-9][a-z0-9._/-]{0,62}$`，最多 32 对；写入 VM 元数据（libvirt `<metadata>` 自定义命名空间 + `instances.json` 缓存），列表支持 `?label=ci-run=123,stage=test`。
- **幂等**：写接口支持 `Idempotency-Key`；24 小时内同 key + 同 body 返回首次结果；同 key 不同 body → 409。存储：内存 LRU + 落盘（重启不保证，文档说明）。
- **按名查询**：`GET /api/v1/instance/by-name/{name}`。
- **批量**：`POST /api/v1/instance/batch`：`{"template":"ubuntu-24.04","count":3,"namePrefix":"ci-123","labels":{...},"ttl":"2h","start":true,"async":true}` → `202 {taskId}`；串行创建、单台失败即整体失败（回滚已创建项，可配置 `partialOk`）。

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
- 默认用户取模板 `defaultUser`；`sshKeys` 也可作为顶层快捷字段。
- **guest agent 通道**：默认实例增加 `org.qemu.guest_agent.0` channel（现有 `ChannelDeviceXML` 结构可直接构造），供 IP 发现与优雅关机使用。
- 安全：`userData`/`sshKeys` 只写入 ISO，**不写入审计、不写进 App 日志**；需要时在 VM 目录以 `0600` 保留一份原件供排查。

#### 5.3.5 就绪检测与 IP 发现（M5）

- `GET /api/v1/instance/{id}/status` → `{"state":"running","ready":true,"ip":"10.0.0.12","guestAgent":"ok","ssh":{"port":22,"reachable":true},"checkedAt":...}`
- IP 发现顺序：guest agent（`virsh domifaddr --source agent`）→ DHCP lease（现有逻辑）→ 模板/用户声明的静态 IP。bridge 场景依赖 guest agent。
- `ready` 判定：state=running 且（IP 非空 且 SSH 端口可达）或 guest agent 报 ready；可配置只等 state。
- 事件：`instance.ready`（带 ip）、`instance.failed`（带 error）。
- 兼容：guest agent 不可用的镜像回退到 DHCP lease + 端口探测，并在 status 中标记 `guestAgent:"unavailable"`。

#### 5.3.6 异步任务与事件（M6）

- `async` 语义：写接口加 `?async=true`（或 body `async:true`）→ `202 {"taskId","status":"pending"}`；`GET /api/v1/task/{id}` → `{"id","op","target","state":"pending|running|done|failed","progress":0-100,"error","startedAt","finishedAt"}`。
- 任务执行：进程内 worker 队列（默认并发 4，可配），落盘 `tasks.json` 仅保留最近 N 条（默认 1000）；重启用 `running` 任务标记 `failed: interrupted`，不自动重放。
- 事件：`GET /api/v1/events?label=...`（SSE，事件类型见附录 B）；`webhooks.json` 配置 URL + 事件过滤 + HMAC（`X-LightStar-Signature: sha256=...`），失败重试 3 次指数退避。
- 事件是"通知"，不是"真相"：消费者仍应以 `GET /status` 为准（文档写明）。

#### 5.3.7 TTL、清理与失败留现场（M7）

- 创建参数 `ttl`（Go duration 字符串，如 `"2h"`；也接受秒数）→ `expiresAt`；`POST /api/v1/instance/{id}/renew {"ttl":"1h"}` 续期。
- janitor 每 30s 扫描：过期实例按"关机 → 删除磁盘/定义 → 清端口映射/临时 ISO"顺序回收，写审计与 `instance.expired` 事件；支持 `POST /api/v1/gc` 手动触发。
- 批量清理：`DELETE /api/v1/instance?label=ci-run=123`（危险操作，需 `confirm=true`，默认 dry-run 返回将删列表）。
- **失败留现场**：`POST /api/v1/instance/{id}/forensics` → 依次做：关机态快照（或暂停）、导出串口日志、`virsh screenshot` 截图、生成"诊断包"（VM XML、日志、截图、审计片段）路径；默认保留到 TTL 到期，可 `keepUntil` 覆盖。

#### 5.3.8 端口映射与 WebSSH（M5）

- **端口映射**：`POST /api/v1/instance/{id}/portmap {"guestPort":8080,"protocol":"tcp"}` → `{"host":"127.0.0.1","port":9000,"url":"http://127.0.0.1:9000"}`；`GET`/`DELETE`。实现直接接线 `pkg/proxy`（端口池 9000+，默认只绑 `127.0.0.1`；绑定地址可配）。
- **WebSSH**：UI 增加"SSH 终端"入口；前端复用 `sshy`，后端复用 `/ext/ws/tcp`（补上权限校验、审计 `console.open type=ssh`、空闲超时）；`startctl guest ssh <name>` 输出一次性 URL 或直接打开本地映射端口。
- 权限：仅实例 owner/admin；guest 角色按现有实例指派规则校验；审计字段补 `type`。
- 限制：userspace proxy 面向开发/测试流量，文档注明不用于生产大流量；后续可加 nftables 直连模式。

#### 5.3.9 指标与 Prometheus（M8）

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
| GET/DELETE | `/api/v1/token/{id}` | 列出/吊销 | admin |
| GET | `/api/health` | liveness | 免认证 |
| GET | `/api/v1/health` | 依赖与组件状态 | 认证 |
| GET/POST | `/api/v1/image` | 镜像列表/上传 | admin |
| GET/POST/DELETE | `/api/v1/template[/{name}]` | 模板 | admin |
| GET | `/api/v1/instance` | 列表，支持 `label=`、`owner=` | 认证 |
| GET | `/api/v1/instance/by-name/{name}` | 按名查询 | 认证 |
| POST | `/api/v1/instance` | 创建（支持 `template`/`clone`/`cloudInit`/`ttl`/`labels`/`async`） | admin 或 `instance:rw` |
| POST | `/api/v1/instance/batch` | 批量创建 | 同上 |
| DELETE | `/api/v1/instance` | 按 label 批量删除（dry-run 默认） | admin |
| GET | `/api/v1/instance/{id}/status` | 就绪聚合 | owner/admin |
| POST | `/api/v1/instance/{id}/renew` | 续 TTL | owner/admin |
| POST | `/api/v1/instance/{id}/portmap` | 端口映射 | owner/admin |
| POST | `/api/v1/instance/{id}/forensics` | 诊断留现场 | owner/admin |
| GET | `/api/v1/task/{id}` | 任务状态 | 认证 |
| GET | `/api/v1/events` | SSE 事件流 | 认证 |
| GET | `/metrics` | Prometheus | 可配置 |

> 现有 `/api/*` 保持兼容；`/api/v1` 只增不改。`startctl` 同步扩展：`guest wait`、`guest ssh`、`guest portmap`、`template`、`image`、`guest batch`、`guest renew`、`guest forensics`、`token`。

### 5.5 数据模型变更

**实例扩展**（`schema.Instance` + `instances.json` 侧车缓存，VM XML 同步 `<metadata>`）：

```go
Labels    map[string]string // 标签
Owner     string            // 创建者
CreatedAt string            // RFC3339
ExpiresAt string            // RFC3339，空表示不过期
Template  string            // 来源模板
Source    string            // api | startctl | web | batch
IP        string            // 最近一次已知 IP（缓存）
```

**新增 schema**：`Token`、`Image`、`Template`、`PortMap`、`Task`、`Event`。

**新增配置文件**：`tokens.json`、`images.json`、`templates.json`、`portmaps.json`、`webhooks.json`、`tasks.json`（均 `0600`，与现有 `auth.json`/`session.json` 风格一致）。

### 5.6 代码落点（实现时按此拆任务）

| 能力 | 文件 |
| --- | --- |
| Token/Bearer/权限 | `pkg/service/credentials.go`、`pkg/http/api/utils.go`（GetUser）、`pkg/http/server.go`（中间件）、新 `pkg/schema/token.go`、新 `pkg/http/api/token.go` |
| labels/幂等/批量/v1 路由 | `pkg/schema/instance.go`、`pkg/http/api/instance.go`、新 `pkg/http/api/batch.go`、新 `pkg/http/idempotency.go`、`pkg/http/server.go` |
| 模板/镜像/克隆 | 新 `pkg/http/api/template.go`、`pkg/storage/files.go`（复用 `CreateImage`）、`pkg/http/api/instance.go`（`Instance2XML`/`NewFileXML`） |
| cloud-init/guest agent | 新 `pkg/cloudinit/`、`pkg/http/api/instance.go`、`pkg/compute/instanceXML.go`（channel） |
| 就绪/IP | `pkg/compute/domain.go`（`domifaddr`）、新 `pkg/http/api/status.go`、`pkg/http/api/interface.go` |
| 任务/事件 | 新 `pkg/task/`、新 `pkg/event/`、`pkg/http/api/task.go`、`pkg/http/api/events.go`、`pkg/http/server.go`（SSE） |
| TTL/janitor/留现场 | 新 `pkg/janitor/`、`cmd/lightstar/main.go`（启动 goroutine）、`pkg/http/api/instance.go`、`pkg/http/api/snapshot.go` |
| 端口映射/WebSSH | `pkg/proxy/`（接线）、`pkg/http/api/proxy.go`、`pkg/http/ui.go`、`pkg/http/ext.go`、`pkg/service/permis.go`（规则） |
| 指标 | `pkg/metrics/`、新 `pkg/http/api/metrics.go`、`pkg/compute/domain.go`（`domstats`） |
| startctl | `cmd/startctl/*`（新子命令与 `--wait`、`--ttl`、`--label`） |
| 测试 | `tests/scenarios/{template,cloudinit,ttl,portmap,metrics,webssh}.sh`、`tests/README.md` |

### 5.7 实施计划（里程碑）

> 里程碑按"实施批次"划分，编号与第 4 节的能力模块 M1–M8 **不是一一对应**；一个批次可能覆盖多个能力。

| 里程碑 | 内容 | 依赖 | 预估 | 验收 |
| --- | --- | --- | --- | --- |
| M1 契约与安全 | `/api/v1` 路由、Token、health、错误码、startctl 透传 | 无 | 3–5 人日 | token 创建/调用/吊销；health 200 |
| M2 资源语义 | labels、按名查询、幂等、批量、task/event 骨架 | M1 | 5–7 人日 | 重复 create 只成功一次；批量 3 台返回 taskId |
| M3 模板与克隆 | 镜像库、模板 CRUD/保护、linked clone | M2 | 5–7 人日 | 模板克隆 3 台 < 15s；删模板被拒 |
| M4 初始化与就绪 | cloud-init ISO、guest agent、status/IP、`instance.ready` | M3 | 6–8 人日 | SSH 60s 可达；status 返回 ip/ready |
| M5 生命周期 | TTL、janitor、forensics | M2 | 3–4 人日 | `--ttl 30s` 60s 内回收；forensics 产物齐全 |
| M6 访问与指标 | 端口映射、WebSSH、per-VM 指标、`/metrics` | M4 | 5–6 人日 | 端口映射可 curl；浏览器 SSH 可登录；指标可抓取 |
| M7 收尾 | E2E 新场景、startctl 补齐、文档与示例 | M1–M6 | 3–4 人日 | 全部验收用例通过 |

**总计约 30–40 人日**；建议 2–3 人并行（M1→M2 串行，M3/M4 可并行，M5 与 M6 可由另一人推进）。

### 5.8 风险与开放问题

| 风险 | 影响 | 缓解 |
| --- | --- | --- |
| 镜像不含 qemu-guest-agent | IP/就绪探测退化 | 文档要求镜像内置；DHCP lease + 端口探测回退；status 显式标记 |
| cloud-init ISO 生成依赖 | 部署环境缺 `genisoimage` | 纯 Go ISO9660 实现为主，外部工具仅回退 |
| `virsh` 并发与 fork 开销 | 批量 10+ 台变慢 | 任务队列限流（默认并发 4）、批量串行、后续可加连接池 |
| linked clone 依赖 backing 链 | 模板删除破坏实例 | 模板 `protected` + 引用检查（复用现有 backing 保护逻辑） |
| Token / user-data 泄露 | 凭据风险 | 只存哈希；user-data 不进日志/审计；端口映射默认绑 127.0.0.1 |
| SSE/webhook 仅进程内 | 多节点/重启丢事件 | 事件定位为"通知"；关键状态以 API 查询为准；Phase 2 再做 zone 转发 |
| userspace proxy 性能 | 大流量场景不适用 | 明确适用边界；后续 nftables 直连模式 |
| 现有权限规则需扩展 | 新接口默认拒绝 | 在 `pkg/service/permis.go` 为新路径补规则并加测试 |

**开放问题（实现前需确认）**：
1. OpenAPI 采用"手写 + 校验脚本"还是"注解生成"（建议前者，避免与 handler 漂移）。
2. 事件是否需要在 Phase 1 就持久化（建议不持久化，仅 SSE + webhook）。
3. Python SDK/pytest 插件是否进 Phase 1（建议 Phase 2，Phase 1 先保证 curl/startctl 足够）。
4. cloud-init 是否只支持 NoCloud（建议 Phase 1 只有 NoCloud，ConfigDrive 视 Windows 节奏再定）。
5. 端口映射默认监听地址（建议 `127.0.0.1`，可配置）。

---

## 6. Phase 2 / Phase 3 预览

### Phase 2：多租户、网络与生态（约 4–6 周）

- **多租户**：项目/命名空间、配额（vCPU/内存/磁盘/实例数/端口映射数/快照数）、角色扩展（operator/developer/viewer）、LDAP/OIDC。
- **网络**：静态 IP/DHCP 保留、内置 DNS 名、每测试隔离网络自动创建（网段/端口段池）、VLAN 网络模式。
- **快照增强**：live/内存快照（`--live --memspec`）、测试前自动打点、快照链合并与清理。
- **测试编排（Changelog 级新能力）**：`POST /api/v1/sandbox`——一次调用创建"网络 + N 台 VM + 等待全部 ready"，返回拓扑与 IP 列表；`DELETE` 整体回收。这是相对通用 IaaS 的差异化点。
- **生态**：OpenAPI 3 + Go/Python SDK、pytest 插件（fixture 自动建删）、Terraform provider（instance/template/network/volume/snapshot）、Ansible collection、GitHub Actions action。

### Phase 3：开发工作站体验（约 4–6 周）

- 显示与外设：SPICE Web 控制台接线、USB 重定向、音频、剪贴板/文件传输、virtiofs 共享文件夹、多显示器。
- 硬件：GPU/PCI passthrough（通用 `hostdev` API，复用 `HostDevXML`）、vGPU(mdev)、nested 虚拟化开关、NUMA/pinning/hugepages/IOPS 限速。
- 使用策略：定时开关机、空闲休眠、按用户持久化家目录、快照一键回滚、备份/导出 OVA、live migration。
- 身份与会话：SSO、会话录制（审计增强）。

---

## 7. 附录

### A. 目标 CI 使用流程（Phase 1 验收脚本形态）

```bash
# 1) 管理员一次性配置：创建 CI Token、注册模板
curl -u admin:"$PW" -X POST https://lightstar/api/v1/token \
  -d '{"name":"ci","scope":["instance:rw","template:r"],"expires":"168h"}'
startctl template create ubuntu-24.04 \
  --image ubuntu-24.04-server-cloudimg-amd64.qcow2 \
  --os-family ubuntu --user ubuntu --disk 10GiB

# 2) CI 每次运行：起 3 台，注入 key，打标签，2 小时 TTL
export LIGHTSTAR_TOKEN=...
startctl guest create --template ubuntu-24.04 --count 3 --name-prefix ci-123 \
  --ssh-key ~/.ssh/id_ed25519.pub --ttl 2h --label ci-run=123 --wait ready --json

# 3) 访问：端口映射 / 浏览器 SSH
startctl guest portmap ci-123-1 --guest-port 8080
startctl guest ssh ci-123-1

# 4) 失败留现场（仅在测试失败时）
startctl guest forensics ci-123-1 --json

# 5) 清理：按标签批量删除，或等 TTL 自动回收
startctl guest remove --label ci-run=123 --confirm
```

**预期**：创建到 `ready` ≤ 60s（KVM + cloud 镜像）；SSH 可达；端口可访问；删除后无残留；`/metrics` 中实例状态归零。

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

事件类型（Phase 1）：`instance.created`、`instance.ready`、`instance.failed`、`instance.expired`、`instance.deleted`、`task.finished`。

### C. 标签与 TTL 约定

- 标签键：小写字母/数字开头，可含 `.` `_` `/` `-`，≤ 63 字符；值 ≤ 255 字符；≤ 32 对。
- 保留前缀 `lightstar.io/` 由系统写入（如 `lightstar.io/template`、`lightstar.io/ttl`）。
- `ttl`：Go duration（`30s`/`2h`/`168h`）或秒数；最短 60s，最长 30 天；续期不能超过创建后 30 天。
- 过期回收顺序：停止 → 删除端口映射/临时 ISO → 删除磁盘 → 删除 VM 定义 → 写审计/事件。

### D. 安全与审计

- Token：只存 sha256；scope 最小化；吊销立即生效；审计记录 `token:<name>`。
- cloud-init：user-data 可能含敏感信息，只落 VM 目录（`0600`），不进应用日志/审计/事件。
- 端口映射：默认 `127.0.0.1`；对外开放需显式配置并记录审计。
- WebSSH：仅 owner/admin；审计 `console.open`，新增 `type=ssh`；空闲超时。
- forensics 诊断包可能含敏感内容：默认仅 admin/owner 可下载，路径不进入公开列表。

### E. 兼容与迁移

- 现有 `/api/*`、`startctl` 旧命令、审计字段保持兼容；Phase 1 只新增。
- 新元数据（labels/ttl/owner）写入侧车文件 + libvirt `<metadata>`；旧实例读取时缺失字段按空值处理。
- 升级不要求停机；janitor 只处理带 `expiresAt` 的实例，不触碰存量 VM。

---

## 8. 变更记录

| 版本 | 日期 | 变更 |
| --- | --- | --- |
| v0.1 | 2026-12-06 | 首版：定位、现状盘点、缺口、Phase 1 MVP 详设、Phase 2/3 预览 |
