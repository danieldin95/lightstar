[English](README.md) | [简体中文](README.zh-CN.md)

# LightStar 端到端场景

该场景先用 `curl` 检查 HTTP 认证和静态资源，然后使用 `starctl` 连接由
libvirt 支撑的运行中 LightStar 服务器。它检查命令结果，并通过 CLI 读回状态。
它需要 Bash、curl、Python 3，以及对测试服务器的管理员访问权限。

`tests/scenario.sh` 是入口，负责准备、清理和汇总。各项检查拆分在
`tests/scenarios/{access,dashboard,bridge,datastore,network,guest}.sh` 中。

## 自动化功能测试

`tests/automation.sh` 是 `/api/v1` 自动化能力的入口，覆盖
`docs/product-roadmap.md` 的 M1/M2/M3/M4/M5/M6/M15/M16、环境事实层以及 Dashboard
自动化界面。它使用带唯一运行后缀的 `lt-*` 资源，结束时按反向依赖顺序清理；
只有显式传入 `--keep` 才保留资源。测试只操作自己创建的资源，已有镜像/模板/
客户机只做只读匹配，不会被修改或删除。

入口负责选项与环境变量解析、登录、HTTP 辅助函数、清理 trap、汇总和报告。具体
检查拆分在
`tests/scenarios/automation/{health,catalog,token,instance,ssh,environment,diagnostics,cli,gaps}.sh`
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
| `diagnostics.sh` | 客户机/环境诊断、日志索引与 sha256、持久化/运行态漂移、证据包采集/读取/删除与 forensics 别名 |
| `cli.sh` | starctl 透传：token、镜像、模板、客户机、端口映射、Secret、环境 |
| `upload.sh` | 本地 multipart 上传镜像、URL 预检（含回环/链路本地地址策略）与异步 URL 下载（需 `--image-url`） |
| `sdk.sh` | 用 `python/lightstar`（`sdk_check.py`）对同一服务与夹具做冒烟 |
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

`make test-automation` 会构建 `build/starctl` 并用环境变量默认值运行该套件。
只有检查 FAIL 时退出码非零；设计但未实现的能力统一记为 SKIP。

### 选项与环境变量

命令行参数优先于环境变量。

| 参数 | 环境变量 | 默认值 | 说明 |
| --- | --- | --- | --- |
| `--url` | `LIGHTSTAR_URL` | `https://127.0.0.1:10010` | 服务地址 |
| `--user` | `LIGHTSTAR_USER` | `admin` | 登录用户 |
| `--password` | `LIGHTSTAR_PASSWORD` | 无 | 登录密码（未使用 `--token` 时必填） |
| `--token` | `LIGHTSTAR_TOKEN` | 无 | 已有 Bearer Token，跳过会话登录；`instance:rw,image:rw,template:rw,secret:rw` 可跑全部模块，`admin` scope 的 Token 同样可用。缺少 scope 被拒的检查记为 SKIP |
| `--image` | `LIGHTSTAR_TEST_IMAGE` | 无 | 注册为夹具的镜像，格式 `datastore@NN:相对路径` |
| `--image-url` | `LIGHTSTAR_TEST_IMAGE_URL` | 无 | 上传模块的 URL 预检与异步下载 happy path 使用的可达远端文件；未设置时跳过 |
| `--git-url` | `LIGHTSTAR_TEST_GIT_URL` | 无 | 环境 happy path 使用的可克隆 git 地址 |
| `--secret` | `LIGHTSTAR_TEST_SECRET` | 无 | 复用已有 deploy-key Secret 克隆私有仓库；跳过该 Secret 的 CRUD 与清理（只读使用） |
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
| | `LIGHTSTAR_STARCTL` | `build/starctl` | `cli` 模块使用的 starctl 二进制 |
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
| M1 API Token 与 v1 契约 | `health`、`token`、`gaps` | 公有 `/api/health`；认证 `/api/v1/health`；错误信封；Token 创建/列表/吊销、`lst_` 前缀、默认 `instance:rw`、`instance:r` 不能建机、admin scope 可管理 Token、`template:rw`/`image:rw` Token 只能管理各自资源且不能创建 Token、非法 scope/过期时间、1 秒过期、非法 Bearer 不回退 cookie、`token:<name>` 审计身份；设计未实现接口探测后记 SKIP |
| M2 标签、幂等、按名、批量 | `instance` | 用户标签与系统标签过滤（`?label=k=v,k2`，非法选择器 400）、按名 200/404、`Idempotency-Key` 重放与不同 body 409、批量 0/51 台 400、202 任务、进度/items 轮询、任务列表/404、批量客户机按名存在 |
| M3 镜像与模板 | `catalog` | 镜像注册/详情/列表/删除、重复 409、缺失/绝对路径 400、错误 sha256 422 `checksum_mismatch`、正确 sha 201；模板 CRUD、默认值（v1/2 vCPU/2048 MiB）、`interfaces` 持久化与 model 默认、>8 或空 source 422、protected 删除 409/force 200、镜像被引用 409 |
| M4 cloud-init 与 guest agent | `instance` | linked clone 创建、`cloudInit.sshKeys`/hostname/user、用生成的密钥真实 SSH 登录、status 上报 `guestAgent`、非法 SSH key 422 |
| M5 就绪、IP、SSH、端口映射、WebSSH | `instance`、`ssh` | status `state/ready/ip/guestAgent/ssh.port=22/checkedAt`、就绪轮询、SSH bundle 字段、手动地址设置/校验/清除、端口映射 201/9000-9999/列表/删除/404/400、通过映射的真实 TCP 连接、WebSSH 目标 |
| M6 任务与 SSE 事件 | `instance` | `GET /api/v1/events` 返回 `text/event-stream`、`data:` 帧、回放 `instance.created`/`: ready`；异步批量任务轮询 |
| M15 项目环境 | `environment`、`cli` | 环境校验/预检错误（template+image、未知/缺失模板、缺少 project.url、认证类型/secretRef、不可达仓库 `project_unreachable`、非法 sshKeys）；happy path 创建/重复 409/列表/详情/ssh/删除并回收客户机；可选客户机内克隆校验；引导日志接口（state 到达 done；客户机没有串口日志时 skip） |
| M16 Deploy Key Secret | `environment`、`cli` | Secret 创建（只返回公钥、fingerprint）、重复 422、列表只含公开信息、未知 404、被环境引用 409、删除 200 |
| Dashboard 自动化界面 | `health` | `container/automation.js`、`widget/automation/*`、`api/automationapi.js`、`images/automation.svg` 为公开 200；`/static/sshy` 下的 WebSSH 资源需会话/Token 才返回 200，匿名访问 WebSSH 页面返回 401 |
| WebSSH 私钥登录 | 独立 Node 用例 | Ed25519/RSA 私钥解析（OpenSSH、PKCS#1、PKCS#8）、RFC 8032 向量、RSA 签名与 OpenSSL 逐字节一致（`rsa-sha2-256`/`ssh-rsa`）、独立解析生成的 userauth 报文并按 `session-id + request` 验签、拒绝公钥/带口令/ECDSA 密钥、页面加载登录卡片资源 |
| starctl 透传 | `cli` | `version`、`health`、`token create/list/delete`、`image list`、`template create --network`/list/delete、`guest create --template/--label/--ssh-key`、show/list/wait/ssh/portmap add/list/remove、remove --force、`secret create/list/delete`、`environment list/show/ssh`（有 git 夹具时含 create/delete） |
| 镜像上传与下载 | `upload` | 本地文件 multipart 上传到夹具数据存储（201、sha256/格式校验、重复 409、校验和不匹配 422 且不留文件），URL 预检（不可达 `reachable=false`，非 HTTP 422 `invalid_url`），异步下载任务（202 `taskId`；有 `--image-url` 时 `done` 且注册镜像，否则 422 `url_unreachable`），以及 `?purge=true` 删除数据存储文件 |
| Python SDK | `sdk` | `python/lightstar` 对同一服务与夹具运行：健康检查、认证健康、token self（接口未部署时 SKIP）、夹具镜像/模板/实例列表、实例状态与 SSH bundle、环境/任务列表、audit 查询、v1 错误信封映射（404 `not_found`）；缺少 `python3` 或 `python/lightstar` 时整模块 SKIP |
| 环境事实 | `diagnostics`、`cli` | 诊断 `classifier/errorClass/stage/envSide/suggestedAction/capturedAt`；日志索引含 `sha256`/`size`/`url` 与 console 下载；漂移 `equal/changes/checks`；证据包 201（`snapshotId`/entries）、清单与条目下载、客户机列表、删除、`forensics` 别名；环境诊断/漂移带环境名 |
| 尚未实现能力 | `gaps` | TTL 续期、janitor/`POST /api/v1/gc`、`GET /metrics`、`DELETE /api/v1/instance?label=...`、在线快照：各探测一次并始终记 SKIP，附实际 HTTP 状态 |

模板引用保护可运行 `go test -mod=vendor ./pkg/http/api -run 'TestCatalogTemplateReferenceProtection|TestCatalogEnvironmentTemplateProtectionWithoutGuestMetadata'`，覆盖列表/详情状态、实例与环境引用、重新加载后仍受保护、最后一个引用解除、手动保护保留和显式强制删除。

### Task 专项用例

以下用例在本机使用临时文件和 HTTP 测试服务执行，无需运行 LightStar 或 libvirt：

```bash
go test -mod=vendor ./pkg/task ./pkg/http/api ./cmd/starctl -run 'TestTask|TestV1Task|TestRunTask' -v
```

| 用例 | 操作 | 预期结果 | 测试文件 |
| --- | --- | --- | --- |
| 状态与部分结果 | pending → running → done/failed；终态后再次更新 | running 无结束时间；终态写入 RFC3339 结束时间且不覆盖已有值；保留进度、已完成实例与失败原因 | `pkg/task/task_test.go` |
| 列表过滤与顺序 | 创建不同用户、不同时间的任务；查询全部/指定/不存在用户 | 仅返回匹配用户的任务，按创建时间倒序；不存在用户返回空列表 | `pkg/task/task_test.go` |
| 未知任务与读取隔离 | 更新不存在的 ID；修改 Get 返回的 items | 不执行更新回调、不新增任务；修改副本不影响内部记录 | `pkg/task/task_test.go` |
| 持久化与保留上限 | 保存失败任务后重新加载；创建 3 个任务并设 Max=2 | 状态和失败原因可恢复；磁盘仅保留最新 2 个任务，自动创建父目录 | `pkg/task/task_test.go` |
| 详情认证与权限 | 匿名/错误密码/所有者/管理员/其他用户查询详情 | 分别为 401/401/200/200/403；未知 ID 返回 404；错误带 code 和 message | `pkg/http/api/v1_task_test.go` |
| 详情字段 | 查询含部分成功结果的失败任务 | ID、操作、用户、状态、进度、items、错误与时间字段完整匹配 | `pkg/http/api/v1_task_test.go` |
| API 列表 | 空列表、管理员列表、普通用户列表、匿名列表 | 空列表为 `items:[]`/`total:0`；管理员可见全部，普通用户仅见自己的任务，total 匹配；匿名 401 | `pkg/http/api/v1_task_test.go` |
| CLI 成功与空列表 | `task show/list`，分别使用文本与 `--json` | 正确的 GET 路径和 Bearer 认证；文本展示状态/进度/错误/结果；JSON 保留响应；退出码 0，stderr 为空 | `cmd/starctl/task_test.go` |
| CLI 服务错误 | 详情返回 403/404；列表返回无效 JSON | 退出码 1，错误写入 stderr，stdout 为空 | `cmd/starctl/task_test.go` |
| CLI 参数错误 | 缺少子命令/ID、show 多余参数、未知子命令 | 退出码 2，输出用法或错误说明，不发送 HTTP 请求 | `cmd/starctl/task_test.go` |

真实批量创建与轮询仍由 `instance.sh` 覆盖：返回 202 与 taskId，最终 done、
progress=100，items 与实际创建的两台客户机匹配；`cli.sh` 检查 task list/show。
`make test` 也执行上述三个包。

Dashboard 交互回归使用本地模拟 API 和仓库中的实际页面、jQuery、Bootstrap 资源，
无需运行 LightStar 或 libvirt。需要 Node.js 22+ 和 Chrome/Chromium：

```bash
make test-dashboard
# 无法自动找到浏览器时：
LIGHTSTAR_TEST_CHROME=/path/to/chromium node tests/dashboard-tasks.mjs
# 容器或嵌套沙箱中 Chrome 自身沙箱无法初始化时：
LIGHTSTAR_TEST_CHROME_NO_SANDBOX=1 make test-dashboard
```

| Dashboard 用例 | 预期结果 |
| --- | --- |
| 删除任务 | 已完成/失败任务可勾选并确认删除；确认框列出已创建的虚拟机，可勾选连同磁盘一并删除（环境任务同时删除环境记录）；不勾选则仅删记录并保留虚拟机；等待中/执行中任务不可选；取消与失败保留记录；刷新保留勾选与筛选；全选跳过活动任务 |
| 只读任务中心 | 不再提供“创建任务”按钮和批量对话框；任务来自模板实例化和项目环境 |
| 多行创建后命令 | 使用 textarea；换行在表单读取、错误保留与 JSON 提交中保持不变 |
| New Environment 后台任务 | 校验/提交错误保留表单；防止重复提交；202 后跳转任务详情且保留节点；显示创建阶段、Git 认证错误和实例链接；任务链接刷新后可重开 |
| GitHub/Gerrit 环境输入 | GitHub 地址自动识别平台并生成 `/home/<用户>/<仓库>`，无需密钥；Gerrit SSH 地址自动识别 Gerrit、选择已有部署密钥并生成路径；提示随平台变化 |
| 项目访问测试 | 测试访问会把地址、ref 和所选部署密钥提交到预检接口；可访问时显示成功提示，失败时就地显示转义后的服务端原因 |
| 模板实例化后台任务 | 未填虚拟机名时停留在对话框；只提交一次带模板和 cloud-init 的 `instance.create` 任务；跳转任务中心并显示目标虚拟机，完成后链接到新建虚拟机 |
| 客户机控制台日志 | 客户机详情页的“操作 → 控制台日志”显示宿主侧串口日志、状态、大小、更新时间和截断提示；日志按文本转义渲染，关闭后停止轮询 |
| 虚拟机资源行 | 每台虚拟机一行显示最新 CPU 与磁盘读写；行内只有无坐标的压缩曲线；点击行打开该虚拟机带坐标和悬停提示的图表，关闭后恢复列表 |
| 虚拟机概览 | 详情页概览显示采样到的 CPU 在用核数、内存占用和磁盘读写速率（带读/写色点）；没有采样时保持 `--` |
| 性能卡片 | 宿主机 CPU、物理网卡与所有虚拟机磁盘 I/O 合计三张图；磁盘图带读/写曲线和最新值，切换 2h/24h 后重新渲染 |
| 网络统计 | 网络概览显示虚拟端口数、DHCP 租约数与地址池、网桥收发速率；最近 1 小时趋势位于左侧迷你窗口（无坐标），点击打开带坐标和悬停提示的图表 |
| 客户机/环境诊断 | 客户机“操作 → 诊断”与项目环境详情显示判定（分类、环境侧、建议动作）、日志索引（内容、SHA-256、下载）、漂移差异/检查与证据包；采集只提交一次，条目可展开下载，删除需二次点击确认，接口文本按纯文本转义 |
| 部署密钥与公钥管理 | 区分两类记录；已有公钥查看/复制/真实 `.pub` 下载；文件导入后仅提示不重复打开、错误保留输入、删除；生成的密钥仍打开一次；项目环境筛除公钥认证条目，登录公钥合并去重 |
| 导航数量边界 | 中英文、390/768/1024/1440px 下验证 0、9、99、100、999、1000、九位数和最大安全整数；徽标不换行、不溢出，超过 99 显示 99+，title/aria-label 保留原值 |
| 状态与关键词组合筛选 | 按状态筛选；关键词不区分大小写，支持实例名；无匹配时显示提示 |
| 详情与部分成功结果 | 展示完整时间、进度、错误及实例链接；链接保留节点 |
| 自动化各标签页详情 | 点击行或选中一行后使用“操作 → 查看详情”打开只读详情：实例模板、镜像、项目环境、部署密钥、访问令牌和任务；勾选行不打开详情；字段来自 API 且经过转义；虚拟机链接保留节点 |
| 自动刷新与暂停 | 每 5 秒更新列表和详情，保留筛选；暂停后无请求，手动刷新可用 |
| 列表/详情失败后重试 | 保留已有数据并显示错误，刷新后恢复；失败详情保留成功实例 |
| 异步响应与离页 | 旧详情响应不能覆盖新任务；离页后停止轮询 |
| 文本、空状态与布局 | 服务端文本不执行 HTML；0% 可见；空列表提示；中英文可用；窄屏筛选可用 |

`pkg/http/api/v1_batch_template_test.go` 验证批量请求展开已保存模板的磁盘、规格、
网络、默认用户与系统标签，并在未知模板、非法克隆方式、磁盘冲突或非法 SSH 公钥时
拒绝请求且不创建任务。原有展开配置的批量接口保持兼容。

公钥后端用例在 `pkg/service/secret_test.go` 和 `pkg/http/api/v1_public_key_test.go`：
验证格式校验、私钥/多公钥/过大输入拒绝、持久化、OpenSSH 指纹一致、仅公钥下载、
401/403/404 和下载文件名，以及登录公钥不能用于仓库认证。

`pkg/http/api/v1_environment_task_test.go` 覆盖异步请求不等待预检、同名并发拒绝、
Deploy Key 传递、预检/建机失败、成功结果与归属、输入校验，以及同步 API 兼容。
`pkg/task/task_test.go` 验证重启后未完成任务的中断状态持久化。

`pkg/bootstrap/bootstrap_test.go` 实际执行生成的 shell（替换安装与克隆操作），
验证多行顺序、Windows 换行、变量共享、引号与项目目录、失败即停止，以及临时
Deploy Key 在失败后仍会被清理。

### PolarStar 页面检查

`tests/dashboard-polarstar.mjs` 用模拟管理面 API 加载独立的 PolarStar 页面，检查
管理员写入口、管理面本地审计和只读 guest 外壳。管理员侧覆盖：当前页的行勾选与
批量栏、创建/owner/删除弹窗、五个节点级页面（Guests、Networks、Datastores、
Catalog、Environments）的详情页、按节点逐个下发以及部分失败汇总。需要
Node.js 22+ 和 Chrome/Chromium：

```bash
make test-polarstar
LIGHTSTAR_TEST_CHROME=/path/to/chromium node tests/dashboard-polarstar.mjs
LIGHTSTAR_TEST_CHROME_NO_SANDBOX=1 make test-polarstar
```

| PolarStar 用例 | 预期结果 |
| --- | --- |
| 勾选范围 | 未勾选时批量栏隐藏；全选只覆盖当前页并可清空；部分勾选时表头显示 indeterminate；筛选、翻页、刷新和切换页签都会清空勾选 |
| Guests | 开机/关机/重置只作用于状态匹配的行；强制关闭与删除先弹确认；批量按勾选逐个下发并显示结果汇总 |
| Guest 创建与 owner | 创建弹窗只列出 ready 节点，切换节点会重载该节点模板及 CPU/内存默认值，提交的定义带 owner 且内存换算为 KiB；owner 弹窗提供管理面账号并 PUT 集群 owner |
| Guest 详情 | 详情页渲染管理面联邦返回的用量、磁盘、网卡与快照；生命周期按钮跟随状态；运行中且有 graphics 的客户机可打开共享 Console（走代理 WebSocket 路径）与 SSH（节点计算的 target）页面 |
| Networks 与 Datastores | 启停跟随状态；删除先确认并按所属节点下发；数据存储批量删除会列出选中的存储池 |
| Network 详情 | 创建弹窗可提交 NAT（地址/前缀/DHCP 范围）或 bridge（仅网桥）定义；行菜单与详情页的启停/删除按所属节点下发；详情页渲染配置、端口、DHCP 租约与流量计数 |
| Volumes | 数据存储详情页的卷列表有独立的全选与批量栏；删除先确认，按所属节点逐个下发；被引用的卷失败不影响其余卷 |
| Datastore 详情 | 数据存储页没有创建入口；详情页渲染容量/已用/可用与用量趋势占位，并在刷新时重新拉取 |
| Catalog | 模板、镜像、部署密钥与任务按节点聚合；Add 弹窗经管理面节点代理提交（模板 JSON、镜像 multipart 上传或 datastore 登记、部署密钥生成/导入），节点级下拉跟随所选节点；详情弹窗渲染三类资源；writer 才有的 Actions 下载镜像数据或公钥，遇到 409 二次确认后带 force 删除；每个页签都有选择列与批量栏（分发/删除，镜像与密钥另有下载，任务只删已结束记录），批量分发按源节点各提交一个复制任务；guest 密码会话见目录自助（创建、自己资源的操作与删除，他人行只读，任务页只读），只读 token 仍无写入口 |
| Environments | 托管行链接到详情页；创建弹窗支持自动放置或按节点筛选模板，提交 project、部署密钥与 SSH key 定义；详情页展示 ct- 任务（含失败任务与记录错误）、渲染成员并确认删除，创建任务未结束时删除会被页面拒绝 |
| 部分失败 | 成功的项照常生效，表格刷新，提示中给出成功/失败数量与首个错误信息 |

### 尚未实现能力

`gaps` 模块探测以下设计能力并始终记为 SKIP，使覆盖缺口在报告中明确可见：

- TTL / `POST /api/v1/instance/{id}/renew`
- janitor / `POST /api/v1/gc`（以及 `instance.expired` 事件）
- Prometheus 指标 / `GET /metrics`
- 按标签批量删除 / `DELETE /api/v1/instance?label=...`
- 在线快照（离线快照仍由旧 `/api` 接口提供）

`docs/product-roadmap.md` §5.10 记录的实现边界不作为失败：幂等缓存仅在进程内、
Token scope 只对写接口强制（`instance:rw`、`image:rw`、`template:rw`；读取开放，
deploy-key secret 仍要求 admin）、事件不持久化
（任务记录通过 `tasks.json` 持久化）、端口映射在服务重启后需重建；未认证的 `/api/v1` 路由可能被 HTTP
中间件以纯文本 401 提前拦截而不是 v1 错误信封（此时套件把信封检查记为 SKIP）。

### WebSSH 私钥登录

`node tests/sshy-auth.mjs`（或 `make test-webssh`）在无需浏览器与 SSH 服务的情况下校验浏览器端私钥认证模块：SHA-1/256/512 与 Ed25519（含 RFC 8032 向量）对照 Node 的 OpenSSL 实现；解析并签名 `ssh-keygen` 生成的 OpenSSH、PKCS#1、PKCS#8 格式 Ed25519/RSA 私钥；RSA `rsa-sha2-256`/`ssh-rsa` 签名与 OpenSSL 逐字节一致；独立解析生成的 `SSH_MSG_USERAUTH_REQUEST` 报文并按 `session-id + request` 验签；拒绝公钥、带口令与 ECDSA 密钥；检查 `/static/sshy/index.html` 的脚本顺序、`defer`、样式与两种登录方式。`ssh-keygen` 可选：缺失时跳过 OpenSSH 格式相关用例。

### Dashboard 时间格式

`node tests/time-format.mjs`（或 `make test-time`）用显式 `TZ` 在子进程中运行 Dashboard 的时间格式化模块（`pkg/http/static/js/lib/time.js`）：API 返回的时刻会转换到浏览器时区并始终带偏移量（`YYYY-MM-DD HH:mm:ss +08:00`）；构建时间里的 `+0800`（无冒号）可解析；秒与毫秒时间戳都支持；空值或无法解析的文本保持原样。

### Dashboard 折线图

`node tests/linechart.mjs`（或 `make test-chart`）在无需浏览器的情况下渲染 Dashboard 折线图模块（`pkg/http/static/js/lib/linechart.js`）：校验速率与坐标轴取整、坐标几何（窗口边界、裁剪、最近采样点）、按整点对齐的时间标签、百分比与每秒字节的双轴标签、1.2px 细线、悬停层（十字线、提示框与数据点）、无坐标的行内压缩曲线、图表按钮语义以及空数据状态。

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
LIGHTSTAR_STARCTL=/path/to/starctl tests/scenario.sh --report build/test-report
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
| | `LIGHTSTAR_STARCTL` | `build/starctl` |
| | `LIGHTSTAR_TEST_LIBVIRT_CONTAINER` | 可选容器，其中的 `virsh` 已连接被测虚拟机监控程序，用于验证新建的目录数据存储和客户机不产生 libvirt 存储池 |
| | `LIGHTSTAR_TEST_LIBVIRT_URI` | 显式 `virsh` 连接 URI；未指定容器时启用宿主机检查，指定容器时选择容器内的连接 |
| | `LIGHTSTAR_TEST_BRIDGE_CONTAINER` | 可选 LightStar 容器，带有 `ip` 和 `NET_ADMIN`，与被测服务处于同一网络命名空间 |
| | `LIGHTSTAR_TEST_SERVICE_CONTAINER` | 可选 LightStar 服务容器，用于重启以进行宿主机状态和启动 ID 检查。它还需要 `LIGHTSTAR_TEST_BRIDGE_CONTAINER` |

```bash
# LightStar 使用宿主机 libvirt socket 时（如 250），直接连接宿主机，
# 不要选择运行独立 libvirt daemon 的容器：
LIGHTSTAR_TEST_LIBVIRT_URI=qemu:///system \
  tests/scenario.sh --report build/test-report

# 完整运行，包含重启检查（服务容器和网桥容器共享宿主机网络命名空间）：
LIGHTSTAR_TEST_SERVICE_CONTAINER=lightstar \
LIGHTSTAR_TEST_BRIDGE_CONTAINER=lightstar \
LIGHTSTAR_TEST_LIBVIRT_CONTAINER=lightstar-libvirtd \
  tests/scenario.sh --url https://127.0.0.1:10010 --password secret
```

所选 libvirt 连接必须能看到 LightStar 管理的同一批客户机和网络。不同容器中
相同的 URI 字符串不代表同一个 daemon。找不到资源会报告检查目标错误，不再
误报为自动启动已开启。审计 CSV 检查遵循 `starctl audit --csv` 的九列表头，
HTTP 审计导出使用单独的格式。

## PolarStar 节点管理生命周期

`tests/polarstar-node-manager.sh` 通过 PolarStar 管理 API 跑完整节点生命周期：
**add → list → edit → disable → enable → delete**，并验证停用节点不参与聚合读、
删除后节点消失。

需要目标节点已具备带 node scope 的 service token；脚本只改管理面登记，不会
修改节点数据。依赖 Bash、curl、Python 3。

```bash
POLARSTAR_URL=https://127.0.0.1:10011 \
POLARSTAR_COOKIE=<管理员会话 cookie> \
POLARSTAR_NODE_NAME=polarstar-test-$$ \
POLARSTAR_NODE_URL=https://10.0.0.11:10010 \
POLARSTAR_NODE_TOKEN=lst_xxx \
  tests/polarstar-node-manager.sh
```

管理面认证可用 `POLARSTAR_TOKEN`（管理员 bearer）、`POLARSTAR_COOKIE`（会话
cookie）或 `POLARSTAR_USER`/`POLARSTAR_PASSWORD`。成功后自动删除测试节点；
`POLARSTAR_KEEP=1` 保留节点便于排查。

## PolarStar 权限与资源 owner 检查

`tests/polarstar-permission.py` 对一台已登记节点实测管理面权限模型，按
`POLARSTAR_AREAS` 选择区域（默认全部）：

| 区域 | 覆盖内容 |
| --- | --- |
| `admin` | 管理员会话与 admin scope token：用户/token/审计访问、节点可见性、节点代理与 service token 元数据 |
| `guest` | 口令 guest 会话：可读聚合视图、可自助管理自己的 token/Codex 认证/环境/目录资源、节点列表/详情/facts 只读可见（service-token 元数据除外）、其他写/管理接口/非目录代理被拒、owner/public 资源可见性过滤 |
| `groups` | token 权限组：guest 所属 token 的 `owner-admin`、`env-automation`、`cluster-read` 展开，以及 admin 所属 token 的 `cluster-write` 展开；默认 scope；拒绝 node-only 组/scope，以及两个签发入口对 guest 所有的 `cluster-write`/`cluster:rw`/`admin` 的拒绝；各组的接口与代理边界 |
| `owner` | 密钥、模板与一次性客户机的 owner/public 规则；owner 转移与自分配限制；公开资源只读；网络/数据存储 owner 只读检查；代理 `?name=` 集合检查 |

脚本自建唯一前缀的管理面临时用户/token，以及目标节点上的一个部署密钥、
一个模板和一台最小客户机，结束后清理（撤销 token、删除用户与资源），除非
`POLARSTAR_KEEP=1`。只依赖 Python 3 标准库；目标节点由 `POLARSTAR_NODE`
指定（默认 `node-250`）。管理面认证同节点管理脚本：`POLARSTAR_COOKIE`（会话
cookie）、`POLARSTAR_TOKEN`（admin scope bearer）或 `POLARSTAR_USER`/
`POLARSTAR_PASSWORD`。临时模板使用 `POLARSTAR_TEST_IMAGE` 或节点上的第一个
镜像；`POLARSTAR_SKIP_INSTANCE=1` 跳过一次性客户机用例。

```bash
POLARSTAR_URL=https://127.0.0.1:10011 \
POLARSTAR_COOKIE=<管理员会话 cookie> \
POLARSTAR_NODE=node-250 \
POLARSTAR_TEST_IMAGE=jammy \
  python3 tests/polarstar-permission.py
```

用例已编码 2026-12-18 的修复：admin owner 的 cluster-read token 不能走 legacy
`/api/user` 或签发 token；节点被隐藏时其 service token 元数据不可读；代理集合
GET（即使带 `?name=`）被拒绝；public 客户机对非 owner 只读；guest 所有的
`catalog:rw` token 不能写入 owner 不是自己的资源。2026-12-19 的按账号 Codex 认证也在
manager 区域覆盖：新 guest 没有自己的 Codex 认证（不回退到 admin）；持有 `env:rw`/
`catalog:rw` 的 guest token 可以保存/清除/导出/下载自己的记录，`cluster:r`/
`catalog:r` token 只能读取自己的状态；guest token 不能通过 `?user=` 指向 admin 或其他
账号；管理员会话或带 `admin` scope 的 token 可以用 `?user=<账号>` 管理 guest 的记录
（含导出/下载），而 admin-owned 的 `cluster:r` token 不能指向其他账号；管理面的
guest 密码会话也可管理自己的记录（节点 listener 的密码 guest 拒绝由 Go 测试覆盖）；
guest/跨账号尝试后 admin 自己的认证保持不变。管理面 guest 自助（2026-12-19）在 guest
区域覆盖 deploy key 创建/公钥下载/自己设置 owner-visible/删除、环境创建与 catalog copy 的
授权校验、拒绝删除他人 secret；完整环境/模板/镜像创建管理删除与 guest 目录 UI 由 Go 测试和
`dashboard-polarstar.mjs` 覆盖；节点 listener 不开放这些 manager 自助。后端探测、未知账号 422
与旧 catalog 迁移由 Go 测试和独立 live 验证覆盖（live 套件不含探测请求或 admin-owned
`catalog:rw` token）。管理面 guest token 自助管理（2026-12-19）在 guest 与 groups
区域覆盖：guest 密码会话只列出自己的 token、创建并吊销自己的 env-automation token；
owner-admin/env-automation/cluster-read token 只列出自己账号的 token；owner-admin 与
env-automation token 可签发自身 scope 子集、越界 scope 返回 403，跨账号目标与 guest
签发 admin scope 分别返回 403/422；cluster-read 的子集签发、节点 listener 仅管理员
以及缺少 admin scope 的 admin-owned token 拒绝（live 也通过 `admin_cr` 验证）由
Go 测试覆盖。用例同时覆盖 2026-12-19
的管理面 guest token 策略：管理面 guest 所属 token 只能使用 `env-automation`、
`owner-admin`、`cluster-read` 三组或其细粒度子集；以 guest 为 owner 签发带
`cluster-write` 组或 `cluster:rw`/`admin` scope 的 token，在 `POST /api/v1/token` 与
`POST /api/user/{name}/token` 均返回 422 `invalid_token`；cluster-write 的接口
检查改用 admin 所属 token。存量违规 guest token 在认证阶段被拒绝由 Go 测试覆盖
（live 套件无法通过 API 造出这类 token）。`known_gap` 机制保留给
后续已知缺口（`KNOWN-FAIL` 默认不影响退出码，`POLARSTAR_STRICT=1` 时计为失败）。
`POLARSTAR_RESULTS=/path/results.json` 可输出机器可读结果。

## 覆盖范围

- 登录、无会话访问、虚拟机监控程序和客户机统计、网桥，以及带 CSV 导出的
  审计。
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
