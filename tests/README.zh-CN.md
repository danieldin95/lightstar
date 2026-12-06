[English](README.md) | [简体中文](README.zh-CN.md)

# LightStar 端到端场景

该场景先用 `curl` 检查 HTTP 认证和静态资源，然后使用 `startctl` 连接由
libvirt 支撑的运行中 LightStar 服务器。它检查命令结果，并通过 CLI 读回状态。
它需要 Bash、curl、Python 3，以及对测试服务器的管理员访问权限。

`tests/scenario.sh` 是入口，负责准备、清理和汇总。各项检查拆分在
`tests/scenarios/{access,dashboard,bridge,datastore,network,guest}.sh` 中。

## 自动化功能测试

`tests/automation.sh` 是 `/api/v1` 自动化能力的入口，覆盖
`docs/product-roadmap.md` v0.9 的 M1/M2/M3/M4/M5/M6/M15/M16 以及 Dashboard
自动化界面。它使用带唯一运行后缀的 `lt-*` 资源，结束时按反向依赖顺序清理；
只有显式传入 `--keep` 才保留资源。测试只操作自己创建的资源，已有镜像/模板/
客户机只做只读匹配，不会被修改或删除。

入口负责选项与环境变量解析、登录、HTTP 辅助函数、清理 trap、汇总和报告。具体
检查拆分在
`tests/scenarios/automation/{health,catalog,token,instance,ssh,environment,cli,gaps}.sh`
中，并通过入口共享测试夹具（`IMAGE_NAME`、`TPL_NAME`、`VM_NAME`、`VM_UUID`、
`ENV_NAME` 等）。

| 模块 | 职责 |
| --- | --- |
| `health.sh` | 公有/认证健康检查、v1 错误信封、Dashboard 与 SSH 静态资源 |
| `token.sh` | Token 生命周期、scope、过期、吊销、`token:<name>` 审计身份 |
| `catalog.sh` | 镜像注册/详情/列表/删除/校验和，模板 CRUD/保护/`interfaces` |
| `instance.sh` | 模板实例化、cloud-init、标签、按名、幂等、校验、状态/就绪、SSE、批量任务；创建主测试机 |
| `ssh.sh` | SSH bundle、手动地址、端口映射与真实 TCP 连通性、WebSSH 字段 |
| `environment.sh` | Deploy Key Secret、环境校验/预检与环境 happy path |
| `cli.sh` | startctl 透传：token、镜像、模板、客户机、端口映射、Secret、环境 |
| `gaps.sh` | 探测设计但未实现的接口并记为 SKIP |

### 运行

```bash
# 本机运行：服务在本机，夹具指向数据存储文件和 git 仓库。该地址必须能被
# LightStar 宿主机读取（预检），启用克隆校验时还必须能被客户机访问（克隆在客户机内执行）。
export LIGHTSTAR_URL=https://127.0.0.1:10010
export LIGHTSTAR_PASSWORD=secret            # 也可以使用 LIGHTSTAR_TOKEN / --token
export LIGHTSTAR_TEST_IMAGE=datastore@01:ubuntu-24.04-cloudimg-amd64.qcow2
# file:// 只适合预检；要与 LIGHTSTAR_VERIFY_CLONE=1 一起用，请改成客户机可达的地址（git://、https）。
export LIGHTSTAR_TEST_GIT_URL=file:///srv/git/demo.git
export LIGHTSTAR_TEST_BRIDGE=virbr0
tests/automation.sh --report build/automation-report

# 250 风格：在 250 测试机上对本地部署运行。凭据与夹具路径全部来自环境变量，
# 仓库中不保存任何 250 的凭据或固定路径。
LIGHTSTAR_URL=https://127.0.0.1:10010 \
LIGHTSTAR_PASSWORD="$LIGHTSTAR_PASSWORD" \
LIGHTSTAR_TEST_IMAGE="datastore@01:images/<cloud-image>.qcow2" \
LIGHTSTAR_TEST_GIT_URL="git://192.168.240.1/lightstar-repo.git" \
LIGHTSTAR_TEST_BRIDGE=virbr3 \
LIGHTSTAR_TEST_CLOUD_USER=debian \
LIGHTSTAR_VERIFY_CLONE=1 \
  tests/automation.sh --report build/automation-250 --verbose

# 没有可用 cloud 镜像时的免启动冒烟运行：
tests/automation.sh --skip-boot --token "$LIGHTSTAR_TOKEN"
```

`make test-automation` 会构建 `build/startctl` 并用环境变量默认值运行该套件。
只有检查 FAIL 时退出码非零；设计但未实现的能力统一记为 SKIP。

### 选项与环境变量

命令行参数优先于环境变量。

| 参数 | 环境变量 | 默认值 | 说明 |
| --- | --- | --- | --- |
| `--url` | `LIGHTSTAR_URL` | `https://127.0.0.1:10010` | 服务地址 |
| `--user` | `LIGHTSTAR_USER` | `admin` | 登录用户 |
| `--password` | `LIGHTSTAR_PASSWORD` | 无 | 登录密码（未使用 `--token` 时必填） |
| `--token` | `LIGHTSTAR_TOKEN` | 无 | 已有 Bearer Token，跳过会话登录；完整运行建议使用 `admin` scope 的 Token |
| `--image` | `LIGHTSTAR_TEST_IMAGE` | 无 | 注册为夹具的镜像，格式 `datastore@NN:相对路径` |
| `--git-url` | `LIGHTSTAR_TEST_GIT_URL` | 无 | 环境 happy path 使用的可克隆 git 地址 |
| `--bridge` | `LIGHTSTAR_TEST_BRIDGE` | `virbr0` | 写入模板 `interfaces` 的网桥 |
| `--os-family` | `LIGHTSTAR_TEST_OS_FAMILY` | `linux` | 模板 `osFamily`；`linux` 才会使用 virtio 网卡（其它分支会强制 rtl8139） |
| `--timeout` | `LIGHTSTAR_TIMEOUT` | `60` | 单请求与状态轮询超时（秒） |
| `--report` | | 无 | 写入 `summary.txt` 与 `modules.txt` 的目录 |
| `--keep` | | 关 | 保留创建的资源并打印名称 |
| `--verbose` | | 关 | 输出方法/路径/状态和少量响应体（Token、Secret、密码会脱敏） |
| `--insecure` | `LIGHTSTAR_INSECURE` | `1` | 跳过 TLS 校验 |
| `--no-insecure` | `LIGHTSTAR_INSECURE=0` | | 校验 TLS 证书 |
| `--skip-boot` | `LIGHTSTAR_SKIP_BOOT` | `0` | 跳过需要启动客户机的检查（就绪、SSH、端口映射连通性、环境等待/克隆）；创建本身出错仍记 FAIL |
| `--verify-clone` | `LIGHTSTAR_VERIFY_CLONE` | `0` | SSH 进入环境客户机，用 `git log` 验证项目已克隆 |
| | `LIGHTSTAR_STARTCTL` | `build/startctl` | `cli` 模块使用的 startctl 二进制 |
| | `LIGHTSTAR_TEST_CLOUD_USER` | `ubuntu` | cloud-init 登录用户（模板 `defaultUser`） |
| | `LIGHTSTAR_TEST_OS_FAMILY` | `linux` | 夹具模板使用的客户机 family |

依赖：Bash 4+、`curl`、`python3`。`ssh`/`ssh-keygen` 可选：缺少时真实 SSH 登录、
客户机内克隆等依赖生成密钥的检查记为 SKIP（端口映射 TCP 检查只需要 `python3`
和已就绪的客户机）。目标镜像需内置 cloud-init 与 sshd；LightStar 宿主机需要
`genisoimage`（或 mkisofs/xorriso）、`qemu-img` 和 `git`。Linux cloud 镜像请设置
`LIGHTSTAR_TEST_OS_FAMILY=linux`：其它 family 会强制 rtl8139 网卡，很多 cloud
内核没有该驱动，导致客户机永远不就绪。端口映射连通性检查假设套件运行在
LightStar 宿主机上（默认只绑定 `127.0.0.1`）。

### 覆盖矩阵

| 能力 | 模块 | 主要检查 |
| --- | --- | --- |
| M1 API Token 与 v1 契约 | `health`、`token`、`gaps` | 公有 `/api/health`；认证 `/api/v1/health`；错误信封；Token 创建/列表/吊销、`lst_` 前缀、默认 `instance:rw`、`instance:r` 不能建机、admin scope 可管理 Token、非法 scope/过期时间、1 秒过期、非法 Bearer 不回退 cookie、`token:<name>` 审计身份；设计未实现接口探测后记 SKIP |
| M2 标签、幂等、按名、批量 | `instance` | 用户标签与系统标签过滤（`?label=k=v,k2`，非法选择器 400）、按名 200/404、`Idempotency-Key` 重放与不同 body 409、批量 0/51 台 400、202 任务、进度/items 轮询、任务列表/404、批量客户机按名存在 |
| M3 镜像与模板 | `catalog` | 镜像注册/详情/列表/删除、重复 409、缺失/绝对路径 400、错误 sha256 422 `checksum_mismatch`、正确 sha 201；模板 CRUD、默认值（v1/2 vCPU/2048 MiB）、`interfaces` 持久化与 model 默认、>8 或空 source 422、protected 删除 409/force 200、镜像被引用 409 |
| M4 cloud-init 与 guest agent | `instance` | linked clone 创建、`cloudInit.sshKeys`/hostname/user、用生成的密钥真实 SSH 登录、status 上报 `guestAgent`、非法 SSH key 422 |
| M5 就绪、IP、SSH、端口映射、WebSSH | `instance`、`ssh` | status `state/ready/ip/guestAgent/ssh.port=22/checkedAt`、就绪轮询、SSH bundle 字段、手动地址设置/校验/清除、端口映射 201/9000-9999/列表/删除/404/400、通过映射的真实 TCP 连接、WebSSH 目标 |
| M6 任务与 SSE 事件 | `instance` | `GET /api/v1/events` 返回 `text/event-stream`、`data:` 帧、回放 `instance.created`/`: ready`；异步批量任务轮询 |
| M15 项目环境 | `environment`、`cli` | 环境校验/预检错误（template+image、未知/缺失模板、缺少 project.url、认证类型/secretRef、不可达仓库 `project_unreachable`、非法 sshKeys）；happy path 创建/重复 409/列表/详情/ssh/删除并回收客户机；可选客户机内克隆校验 |
| M16 Deploy Key Secret | `environment`、`cli` | Secret 创建（只返回公钥、fingerprint）、重复 422、列表只含公开信息、未知 404、被环境引用 409、删除 200 |
| Dashboard 自动化界面 | `health` | `container/automation.js`、`widget/automation/*`、`api/automationapi.js`、`images/automation.svg` 为公开 200；`/static/sshy` 下的 WebSSH 资源需会话/Token 才返回 200，匿名访问 WebSSH 页面返回 401 |
| startctl 透传 | `cli` | `version`、`health`、`token create/list/delete`、`image list`、`template create --network`/list/delete、`guest create --template/--label/--ssh-key`、show/list/wait/ssh/portmap add/list/remove、remove --force、`secret create/list/delete`、`environment list/show/ssh`（有 git 夹具时含 create/delete） |
| v0.9 未实现能力 | `gaps` | TTL 续期、janitor/`POST /api/v1/gc`、forensics、`GET /metrics`、`DELETE /api/v1/instance?label=...`、在线快照：各探测一次并始终记 SKIP，附实际 HTTP 状态 |

### v0.9 未实现能力

`gaps` 模块探测以下设计能力并始终记为 SKIP，使覆盖缺口在报告中明确可见：

- TTL / `POST /api/v1/instance/{id}/renew`
- janitor / `POST /api/v1/gc`（以及 `instance.expired` 事件）
- 失败留现场 / `POST /api/v1/instance/{id}/forensics`
- Prometheus 指标 / `GET /metrics`
- 按标签批量删除 / `DELETE /api/v1/instance?label=...`
- 在线快照（离线快照仍由旧 `/api` 接口提供）

`docs/product-roadmap.md` §5.10 记录的实现边界不作为失败：幂等缓存仅在进程内、
Token scope 目前只在 Token/实例接口强制（模板/镜像 scope 预留）、事件与任务
不持久化、端口映射在服务重启后需重建；未认证的 `/api/v1` 路由可能被 HTTP
中间件以纯文本 401 提前拦截而不是 v1 错误信封（此时套件把信封检查记为 SKIP）。

### 报告

`--report DIR` 写入 `summary.txt`（URL/用户/镜像/git/网桥/模板/客户机/环境、
通过/失败/跳过计数、各模块计数、跳过的设计缺口）以及 `modules.txt`（每个模块
一行 `module pass=... fail=... skip=...`）。

## 运行

```bash
export LIGHTSTAR_URL=https://127.0.0.1:10010
export LIGHTSTAR_PASSWORD=secret
make test-e2e

# 使用预构建的 CLI 并写入汇总。
LIGHTSTAR_STARTCTL=/path/to/startctl tests/scenario.sh --report build/test-report
```

`make test-e2e` 会构建 CLI。`make scenario` 是别名，`make test-all` 会运行
单元测试和该场景。任一检查失败时场景以非零状态退出。报告目录包含
`summary.txt`，其中有客户机和网络名称以及通过、失败和跳过计数。

| 选项 | 环境变量 | 默认值 |
| --- | --- | --- |
| `--url` | `LIGHTSTAR_URL` | `https://127.0.0.1:10010` |
| `--user` | `LIGHTSTAR_USER` | `admin` |
| `--password` | `LIGHTSTAR_PASSWORD` | 演示账号密码 |
| `--store` | `LIGHTSTAR_STORE` | `datastore@01`，回退的客户机数据存储 |
| `--timeout` | | 每个请求和状态检查 60 秒 |
| `--report` | | 不生成汇总文件 |
| `--keep` | | 保留测试客户机、网络和数据存储 |
| `--verbose` | | 显示 HTTP 认证和资源请求 |
| `--no-insecure` | `LIGHTSTAR_INSECURE=0` | 校验 TLS 证书 |
| | `LIGHTSTAR_STARTCTL` | `build/startctl` |
| | `LIGHTSTAR_TEST_HOST` | 用于代理检查的可选已配置区域，必须指向同一台测试服务器 |
| | `LIGHTSTAR_TEST_LIBVIRT_CONTAINER` | 可选容器，其中的 `virsh` 已连接被测虚拟机监控程序，用于验证新建的目录数据存储和客户机不产生 libvirt 存储池 |
| | `LIGHTSTAR_TEST_BRIDGE_CONTAINER` | 可选 LightStar 容器，带有 `ip` 和 `NET_ADMIN`，与被测服务处于同一网络命名空间 |
| | `LIGHTSTAR_TEST_SERVICE_CONTAINER` | 可选 LightStar 服务容器，用于重启以进行宿主机状态和启动 ID 检查。它还需要 `LIGHTSTAR_TEST_BRIDGE_CONTAINER` |

```bash
# 完整运行，包含重启检查（服务容器和网桥容器共享宿主机网络命名空间）：
LIGHTSTAR_TEST_SERVICE_CONTAINER=lightstar \
LIGHTSTAR_TEST_BRIDGE_CONTAINER=lightstar \
LIGHTSTAR_TEST_LIBVIRT_CONTAINER=lightstar-libvirtd \
  tests/scenario.sh --url https://127.0.0.1:10010 --password secret
```

## 覆盖范围

- 登录、无会话访问、虚拟机监控程序和客户机统计、网桥、区域发现，以及带 CSV
  导出的审计。
- 目录数据存储的创建、自动启动、停止/启动、刷新、XML 和清理。会上传一个
  小型 ISO 测试文件，比较下载的字节，并验证删除。
- NAT 和 DHCP 配置、自动启动、停止/启动、XML、租约和虚拟端口。
- 自动启动由 LightStar 自有：网络、数据存储和客户机的开关会切换 API 状态，
  而 libvirt 自身的自动启动标志保持关闭。关机状态的客户机可以被标记为自动
  启动，而不会被启动。
- 在提供两个可选容器时，重启服务并验证：记录在 `host.json` 中的网桥会被
  重建；记录的 SR-IOV VF 数量与宿主机一致且 PF 处于 up 状态；处于关机状态
  且启用自动启动的客户机保持关闭，因为宿主机没有重启。
- 可选的 Linux 网桥创建、STP 启用/禁用、使用 VLAN 0 临时挂载成员、VLAN
  子接口创建（包括拉起 down 状态的父接口）、父接口或子接口带地址时拒绝
  操作、仍有成员挂载时拒绝删除，以及网桥清理。
- 客户机创建、标题、CPU 和内存修改、XML、磁盘和接口挂载与卸载、ISO 挂载，
  以及离线快照的创建、列出、查看、回滚和删除。
- 从上传的模板创建客户机，在模板仍作为客户机磁盘后端时拒绝删除，客户机
  删除后比较模板字节，并通过当前和旧版卷 URL 浏览客户机目录。
- 启动、重置、挂起、恢复、ACPI 关机请求、需要时强制停止，以及客户机删除。
  检查浏览器控制台 URL 和 virt-viewer 配置。

该场景使用以 `lt-` 为前缀的名称、位于 `10.77.0.1/24` 的临时 NAT 网桥，以及
从 `datastore@04` 到 `datastore@09` 的第一个空闲数据存储。请使用该子网可用的
测试宿主机。如果所有临时别名都被占用，它会跳过存储相关检查，并为客户机使用
`LIGHTSTAR_STORE`。`--keep` 会保留资源以便检查。

图形控制台会话、客户机内部的 DHCP 流量、外部 NFS 设置和密码修改需要单独的
测试环境。
