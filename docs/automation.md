# 自动化工作流（CLI 实战）

本文把 `tests/automation.sh` 覆盖的端到端流程整理成用户可以直接照做的命令清单，
面向 CI、脚本和第一次接触自动化的开发者。所有示例都只用 `starctl` 和 `/api/v1`；
测试脚本是这些流程的可执行版本，覆盖范围与失败断言见
[tests/README.zh-CN.md](../tests/README.zh-CN.md)。

约定：`$LS` 表示服务地址，`$TOKEN` 是管理员签出的自动化 Token。

```bash
export LS=https://127.0.0.1:10010
export TOKEN=lst_...
starctl --url "$LS" --token "$TOKEN" health
```

## 1. 十分钟上手：一台可 SSH 的机器

### 1.1 签一个 CI Token（管理员执行一次）

```bash
starctl --url "$LS" --password "$LIGHTSTAR_PASSWORD" \
  token create ci --scope instance:rw --scope image:rw --scope template:rw \
  --expires 72h
# 明文只显示一次；随后所有命令都可以只带 --token
starctl --url "$LS" --token "$TOKEN" token whoami
```

`token whoami` 读取当前 Token 的名称、owner、scope、过期时间（`GET /api/v1/token/self`），
非管理员 Token 也能用，用来确认“为什么我被 403”。

Token 的签发与吊销也可以在 Dashboard 的 **用户 → 访问令牌** 标签页
（`#/users?tab=tokens`）完成：管理员可以为任意账号（包括运行 CI 的客户机角色）
创建带 scope 的 Token，创建后可随时吊销，明文只在创建时显示一次。PolarStar 管理面上
的 guest 账号（密码会话或 guest-owned token）还会看到仅来宾可见的侧栏 **访问令牌**
页（`#/tokens`），只能列出/创建/吊销自己账号的 token；guest token 只能创建 scope
不超过自身的 token（节点 listener 与 `/api/user/{name}/token` 仍仅管理员可管理）。
账号本人还能在登录页切换到“访问令牌”模式，用 Token 登录 Dashboard；命令行上 HTTP Basic 接受
`用户名:Token`（用户名可省略，给出时必须与 Token 所有者一致）。
`Authorization: Bearer <Token>` 与 CI 用法完全不变；Token 被吊销或过期后，Bearer
请求和由它建立的浏览器会话都会立即失效。

### 1.2 注册镜像

镜像必须是数据存储里已经存在的 qcow2/raw 文件，注册时校验格式与 sha256：

```bash
starctl --url "$LS" --token "$TOKEN" image register ubuntu-24.04 \
  --datastore datastore@01 --file ubuntu-24.04-server-cloudimg-amd64.img \
  --arch x86_64 --os-family ubuntu --user ubuntu
starctl --url "$LS" --token "$TOKEN" image list
```

重复注册同名镜像返回 409；文件路径必须是数据存储内的相对路径；sha256 不匹配返回
422 `checksum_mismatch`。

注册、上传或下载时，用 `--arch` 标明镜像的 CPU 架构。省略时采用目标宿主机架构，
旧版没有架构字段的镜像按 `x86_64` 处理。模板和项目环境继承镜像架构。
在 x86 节点使用 ARM64 镜像时，须显式标明镜像架构。

```bash
starctl --url "$LS" --token "$TOKEN" image register ubuntu-arm64 \
  --datastore datastore@01 --file ubuntu-arm64.img --arch arm64 --os-family ubuntu --user ubuntu
```

| 宿主机 | x86_64 镜像 | ARM64 镜像 |
| --- | --- | --- |
| x86_64 | KVM | QEMU TCG 软件模拟 |
| ARM64 | 拒绝创建 | KVM |

运行 ARM64 客户机需要 libvirt 所在机器提供 `qemu-system-aarch64` 和 ARM64 UEFI 固件。
Debian 12 可安装 `qemu-system-arm` 和 `qemu-efi-aarch64`。如果使用宿主机的 libvirt，
单独更新 LightStar 容器不会安装这些依赖。

### 1.3 建模板

模板把镜像、CPU/内存、初始用户和网卡固化下来，后续建机只引用模板：

```bash
starctl --url "$LS" --token "$TOKEN" template create ubuntu \
  --image ubuntu-24.04 --network virbr0 --cpu 2 --mem 2048 --user ubuntu \
  --min-disk 10GiB --protected
```

被实例或项目环境引用的模板会自动显示 `protected=true`，删除需要 `--force`。

### 1.4 建机并等待 SSH

```bash
starctl --url "$LS" --token "$TOKEN" guest create ci-123-1 \
  --template ubuntu --clone linked --start \
  --ssh-key ~/.ssh/id_ed25519.pub --cloud-user ubuntu \
  --label ci-run=123 --wait --timeout 180
```

`--wait` 等价于随后执行 `guest wait`：直到实例 running、拿到 IP、22 端口可达才返回。
目标镜像必须内置 cloud-init 与 sshd，宿主需要 `genisoimage` 生成 seed ISO。

### 1.5 接入与端口映射

```bash
starctl --url "$LS" --token "$TOKEN" guest ssh ci-123-1        # 命令、WebSSH、现有映射
starctl --url "$LS" --token "$TOKEN" guest portmap add ci-123-1 --guest-port 22
```

映射默认按服务端 `DefaultBind` 监听（一般是 `0.0.0.0`）；只允许宿主本机访问时用
`--bind 127.0.0.1`。从其它机器连接时用“服务器地址 + hostPort”，不要用
`127.0.0.1`；返回里的 `connectHost` 只是建议地址，跨机访问以 `bind` 为准。

## 2. 项目环境：Deploy Key + 仓库克隆

项目环境 = 一台实例 + 注入 SSH 公钥 + 首次启动时 clone 仓库，可选执行 `postCreate`。

### 2.1 生成 Deploy Key

```bash
starctl --url "$LS" --token "$TOKEN" secret create app-deploy
# 把输出的 public key 加到 Git 仓库的 Deploy Keys（只读即可）
```

`secret:rw` Token 可以完成上面的创建/删除，`secret:r` 只能列表与下载公钥；私钥永远
不通过 API 返回。

### 2.2 建环境

```bash
starctl --url "$LS" --token "$TOKEN" environment create app-env \
  --template ubuntu --clone full \
  --project-url git@github.com:acme/app.git \
  --secret app-deploy \
  --ssh-key ~/.ssh/id_ed25519.pub \
  --path /home/ubuntu/app \
  --post-create 'make setup' \
  --wait
```

自动化脚本放在独立仓库时，用 `project.auto`（CLI `--auto-url` 等）与项目仓库分开引用：

```bash
starctl --url "$LS" --token "$TOKEN" environment create app-env \
  --template ubuntu \
  --project-url git@github.com:acme/app.git --secret app-deploy \
  --auto-url git@github.com:acme/star-auto.git --auto-ref main \
  --auto-secret auto-deploy --auto-dir .star/auto \
  --ssh-key ~/.ssh/id_ed25519.pub --wait
```

自动化仓库会被单独预检并克隆（`clone-auto` 阶段；省略 `--auto-secret` 时沿用项目的部署密钥），阶段脚本仍在项目目录中执行，
`AUTO` 指向自动化脚本目录；详见 `docs/automation/SKILL.md`。

需要复制一个已配置好的环境时：

```bash
starctl --url "$LS" --token "$TOKEN" environment clone app-env app-env-copy --wait
```

创建前的 preflight 会在服务端用同一把 key 执行 `git ls-remote`：不可达或权限不足
返回 422 `project_unreachable`，不会先起一台白跑的机器。需要单独探测时用
`POST /api/v1/environment/preflight`。

### 2.3 看引导日志与排错

```bash
starctl --url "$LS" --token "$TOKEN" environment log app-env --follow --timeout 120
starctl --url "$LS" --token "$TOKEN" environment show app-env
starctl --url "$LS" --token "$TOKEN" environment wait app-env --timeout 300
```

引导分阶段：`clone →（配置 project.auto 时）clone-auto → post-create → done`。`state=failed` 时日志里有 `git` 或
`postCreate` 的原始输出；常见原因是 Deploy Key 未登记、仓库不可达、`postCreate`
返回非零。引导日志来自客户机串口，不依赖 guest agent。

默认 postCreate 在执行项目的 `.star/auto` 阶段脚本之前，会尽力运行官方安装脚本
`curl -fsSL https://chatgpt.com/codex/install.sh | sh` 安装 `codex`（Codex CLI，
写入登录用户的 `~/.local/bin/codex`，不再依赖 Node.js/npm）；任何失败只写告警、
不改变引导结果；设置 `LIGHTSTAR_HARNESS_INSTALL=0` 可跳过。DeepSeek 与 codex-lb
不单独安装 CLI，而是作为 Codex 的模型后端。自定义 `postCreate` 会取代默认 runner，
因此不会自动执行这一步。

引导脚本在 clone 与 postCreate 之前，会把 **环境 owner 账号** 在 catalog 中当前默认
（`active`）的 Agent 认证写入登录用户 home。Codex、DeepSeek、codex-lb 三个提供方可以同时
保存凭据，但一次引导只安装该账号默认提供方的文件；owner 未配置认证时不注入，也不会回退到
admin 或其他账号或节点 catalog。写出的内容可以是：

- **Codex API Key 模式**：写入 `~/.codex/auth.json`（`auth_mode = "apikey"`、`OPENAI_API_KEY`）
  和 `~/.codex/config.toml`（`model_provider = "codex-api"`、`requires_openai_auth = true`、
  可自定义 `base_url`，默认 `https://api.openai.com/v1`，以及所选 `model` 和
  `model_reasoning_effort`）；
- **Codex auth.json 模式**：写入 `~/.codex/auth.json` 原文，并写入 `~/.codex/config.toml`
  设置所选 `model` 和 `model_reasoning_effort`（保持默认 OpenAI provider 和该 auth.json）；
- **DeepSeek 后端**：`model`/`model_reasoning_effort` 来自 catalog（默认
  `deepseek-flash`/`high`），`[model_providers.deepseek]` 的 `base_url` 可自定义（默认
  `https://api.deepseek.com/`）、`wire_api = "responses"`、`experimental_bearer_token`
  为 API Key，并附带 `deepseek-flash`/`deepseek-v4-pro` 模型目录；
- **codex-lb 后端**：`model`/`model_reasoning_effort` 来自 catalog（默认
  `gpt-6.3-astra`/`high`），`[model_providers.codex-lb]`（`name = "openai"`、
  `wire_api = "responses"`、`supports_websockets = true`、
  `supports_standalone_web_search = true`、`requires_openai_auth = false`、`base_url`
  默认 `http://codex.easystack.cn:2455/backend-api/codex`），`experimental_bearer_token`
  为 Token。

每个账号的默认认证方式（`active`）保存在 catalog 中：首次保存且无默认时自动选中该提供方；
之后保存其他提供方保持默认不变。清除默认项时自动回退到该账号另一个已配置提供方，全部
清除后默认才为空。用 `starctl catalog auth set-codex|set-deepseek|set-codex-lb` 保存设置
（操作调用者自己的记录），`starctl catalog auth use <provider>` 切换默认，`show` 查看
配置/更新时间/模型/思考模式/服务器地址，`clear` 清除指定项但保留其他项。管理员可在
Dashboard 的 Codex 认证页选择所属账号代管其他账号，或通过 API 的 `?user=<账号>` 操作。`set-codex --auth-mode apikey` 使用 API Key，
`--auth-mode authjson`（默认）读取 `--file` 或 `~/.codex/auth.json`；三个提供方都支持
`--model` 和 `--reasoning-effort`，DeepSeek/codex-lb 还支持 `--base-url` 及环境变量。
API Key/服务器地址/模型/思考模式留空时使用后端的默认值；对已配置提供方省略凭据但修改
其他设置时保留原凭据。

文件权限均为 0600。bootstrap 只安装默认提供方的文件；切换提供方或清除认证时清理本功能
写入的旧 `auth.json`（`.lightstar-auth.managed` 标记）、`config.toml` 和 `models.json`，
用户自行创建且无标记的文件不受影响。生成的 `config.toml` 同时写入
`[projects."<项目检出路径>"]` 与 `trust_level = "trusted"`，使 Codex 信任项目仓库目录。
Dashboard 的 **Codex 认证** 卡片可按提供方 **下载配置**：把该提供方当前已保存设置对应的
`~/.codex` 文件打成 `lightstar-codex-auth-<provider>.zip`（内容取自 bootstrap 对已保存设置
的渲染结果；config.toml 不含随项目路径生成的 `[projects...]` 信任项，auth.json 为保存的
原文），解压到本机 `~/.codex` 即可直接使用；
下载的是所选账号当前已保存的配置，需要该账号的写权限（自己的记录：`env:rw` 或
`catalog:rw`，节点为 `secret:rw`，或 admin scope/管理员会话；其他账号：管理员身份），
默认认证方式不影响可下载的提供方。环境使用 owner 自己的认证：节点本地环境创建与 rerun
读取节点 catalog 中 `environment.Owner` 的记录；PolarStar 托管环境创建与 rerun 把 owner
的凭据/设置与默认项随请求显式下发（即使为空也不回退到其他账号或节点 catalog）；owner
快照读取失败时创建或代理 rerun 直接失败，不会回退。切换提供方、清除认证或 owner 未配置
时，会清理本功能写入的旧 `auth.json`、`config.toml` 和 `models.json`。升级前所有环境
实际使用全局认证（加载为 admin 的记录）；升级后属主为 guest 的环境在 guest 配置自己的
认证前不会获得 Codex 认证。

默认 postCreate 在 `case` 阶段结束、`post` 收尾执行后，会用 `codex exec` 复核引导和
测试日志，并把 Markdown 报告写到项目仓库的 `.star/ai-report.md`。默认认证为 Codex（API Key/auth.json）、DeepSeek 或 codex-lb 时，Codex 自动使用对应配置的模型和思考模式。Codex 以最高权限
运行（`--dangerously-bypass-approvals-and-sandbox`），但 prompt 限定它只验证测试结论和
分析失败原因，不得修改源码、测试、日志或产物；报告给出 `AGREE`/`DISAGREE`/
`UNCONFIRMED` 并引用证据，测试失败时必须先列出具体的失败 case/测试名称清单，再逐个
case 说明直接原因、根因判断和排查/修复建议。分析只在测试结束后启动，失败只告警，不改变 `RESULT` 和
退出码；`prepare`/`build` 失败时不会分析。`LIGHTSTAR_ANALYZE=0` 可关闭，超时由
`LIGHTSTAR_TIMEOUT_AI` 控制（默认 1800 秒），完整输出在 `$HOME/star-ai.log`。

### 2.4 清理

```bash
starctl --url "$LS" --token "$TOKEN" environment delete app-env
starctl --url "$LS" --token "$TOKEN" secret delete app-deploy   # 被环境引用时 409 in_use
```

## 3. 批量、幂等与事件

```bash
# 批量建机（202 + taskId），进度用 task show 轮询
curl -sS -X POST -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"name":"ci-batch","template":"ubuntu","count":5,"start":"false","labels":{"ci-run":"123"}}' \
  "$LS/api/v1/instance/batch"
starctl --url "$LS" --token "$TOKEN" task show <taskId>

# 标签过滤
curl -sS -H "Authorization: Bearer $TOKEN" "$LS/api/v1/instance?label=ci-run%3D123"

# 幂等创建：同 key 同 body 返回第一次的结果，不同 body 返回 409
curl -sS -X POST -H "Authorization: Bearer $TOKEN" -H 'Idempotency-Key: ci-123-1' \
  -d '{"name":"ci-123-1","template":"ubuntu","start":"false"}' "$LS/api/v1/instance"

# 事件流（SSE），用于观察 instance.ready 等状态
curl -N -H "Authorization: Bearer $TOKEN" "$LS/api/v1/events"

# 断线续传：带上次收到的 id，只收之后的事件
curl -N -H "Authorization: Bearer $TOKEN" -H 'Last-Event-ID: e-42' \
  "$LS/api/v1/events"
```

幂等缓存只在进程内、24 小时，重启后失效；事件同样不持久化，任务记录会落盘。
每个事件带 `id` 与 `seq`；水位已滚出环形缓冲区时会先收到 `stream.reset`，
此时应改用 API 查询对账。

## 3.5 环境事实：诊断、日志、漂移与证据包

这一组接口是"环境有没有问题"的只读事实层，供自动化控制循环在行动前消费。
写操作仍然走 `/api/v1/instance` 与 `/api/v1/environment`。

### 3.5.1 诊断

```bash
# 环境侧判定：errorClass / stage / exitCode / envSide / suggestedAction
curl -sS -H "Authorization: Bearer $TOKEN" \
  "$LS/api/v1/instance/ci-123-1/diagnostics"
curl -sS -H "Authorization: Bearer $TOKEN" \
  "$LS/api/v1/environment/app-env/diagnostics"
starctl --url "$LS" --token "$TOKEN" guest diagnostics ci-123-1
```

```json
{
  "classifier": "lightstar/env/1",
  "instanceName": "ci-123-1",
  "environment": "app-env",
  "errorClass": "bootstrap_in_progress",
  "stage": "bootstrap",
  "exitCode": 0,
  "envSide": true,
  "suggestedAction": "wait",
  "pending": true,
  "evidenceRefs": ["log:console.log", "libvirt:state", "bootstrap:clone"],
  "capturedAt": "2026-12-10T09:20:00+08:00"
}
```

| errorClass | 含义 | envSide | suggestedAction |
| --- | --- | --- | --- |
| `none` | 环境可用 | false | `none` |
| `boot_in_progress` / `bootstrap_in_progress` | 仍在启动/引导，未到判定窗口 | true | `wait` |
| `guest_stopped` | 关机、崩溃或读不到状态 | true | `reprovision` |
| `guest_missing` | 环境记录还在，但客户机已被删除 | true | `reprovision` |
| `boot_timeout` | 超过宽限期没有可用网络 | true | `retry` |
| `cloud_init_failed` | 串口里 cloud-init 明确报错 | true | `reprovision` |
| `network_no_ip` | 运行中但拿不到地址 | true | `retry` |
| `ssh_unreachable` | 有地址但 22 端口不通 | true | `retry` |
| `bootstrap_timeout` | 引导阶段长时间无进展 | true | `retry` |
| `disk_missing` | 磁盘 backing 文件丢失 | true | `reprovision` |
| `bootstrap_clone_failed` | 客户机内 `git clone` 非零退出 | false | `none` |
| `bootstrap_post_create_failed` | `postCreate` 非零退出 | false | `none` |
| `unknown` | 事实不足，无法判定 | false | `escalate` |

`envSide: false` 表示这不是环境故障（例如仓库凭据错误或用户脚本失败），
调用方应继续做业务归因；`envSide: true` 时可直接按 `suggestedAction` 行动，
无需再经过模型判断。`pending: true` 只表示"还没到判定时机"，不是失败；
诊断首次观察到某个环境故障时还会发一条 `instance.failed` 事件。

接口字段沿用 LightStar 的 camelCase，与设计文档中的 `error_class`、
`exit_code`、`suggested_action`、`is_env_side` 一一对应：
`errorClass`、`exitCode`、`suggestedAction`、`envSide`。环境记录还在但客户机
已被删除时，`environment .../diagnostics` 返回 `guest_missing` 判定而不是 404，
便于控制循环直接决策重建。

### 3.5.2 日志索引与下载

```bash
starctl --url "$LS" --token "$TOKEN" guest logs ci-123-1
starctl --url "$LS" --token "$TOKEN" guest log ci-123-1 bootstrap --bytes 65536

curl -sS -H "Authorization: Bearer $TOKEN" \
  "$LS/api/v1/instance/ci-123-1/logs"
curl -sS -H "Authorization: Bearer $TOKEN" \
  "$LS/api/v1/instance/ci-123-1/logs/console"
```

索引返回 `console` 与 `bootstrap` 两条引用，带 `sha256`、`size`、`firstSeen`、
`updatedAt` 和 `url`。下载响应头 `X-LightStar-SHA256` 描述本次返回内容；
`X-LightStar-Truncated: true` 表示只取了尾部窗口（`?bytes=`，默认 128 KiB，
上限 4 MiB）。控制台日志缺失的客户机返回 `409 console_log_unavailable`。

### 3.5.3 配置漂移

```bash
starctl --url "$LS" --token "$TOKEN" guest diff ci-123-1
curl -sS -H "Authorization: Bearer $TOKEN" \
  "$LS/api/v1/instance/ci-123-1/diff"
```

`changes` 是结构化差异（`added`/`removed`/`changed`），覆盖 vCPU、内存、
磁盘、网卡、通道、串口日志；`checks` 报告 guest agent 通道、串口日志与
cloud-init seed 是否仍在。`equal: true` 表示持久化定义与运行态一致。手工
热插拔、误改 XML 或丢失 seed 都会体现在这里。

### 3.5.4 证据包（bundle / forensics）

```bash
# 采集：快照 + 串口日志 + 脱敏 XML + 就绪事实 + 诊断
starctl --url "$LS" --token "$TOKEN" guest bundle ci-123-1 --reason ci-failure
# M7 旧名字是同一能力
curl -sS -X POST -H "Authorization: Bearer $TOKEN" \
  "$LS/api/v1/instance/ci-123-1/forensics"

starctl --url "$LS" --token "$TOKEN" guest bundles ci-123-1
curl -sS -H "Authorization: Bearer $TOKEN" "$LS/api/v1/bundle/<bundleId>"
curl -sS -H "Authorization: Bearer $TOKEN" \
  "$LS/api/v1/bundle/<bundleId>/entries/console.log"
```

证据包条目：`diagnostics.json`、`facts.json`、`instance.json`、`vm.xml`、
`vm-live.xml`、`console.log`、`bootstrap.log`、`screenshot.png`（libvirt 允许时）。
每条带 `sha256` 与 `size`，下载时用 `X-LightStar-SHA256` 校验。快照失败、
截图失败或客户机没有串口日志只会在 `notes` 里记一条，不会让采集失败。
证据包存放在 `<conf>/bundles`（可用 `--bundle:dir` 或 `LIGHTSTAR_BUNDLE_DIR`
改到专用卷），客户机删除后仍保留；默认保留最近 200 个，可
`DELETE /api/v1/bundle/{id}` 提前清理。XML 中的图形控制台口令会被脱敏，
cloud-init user-data 与 deploy key 不会进入证据包。

## 4. 权限与 scope

| 操作 | 需要的 scope |
| --- | --- |
| 实例写、环境创建/删除、任务删除、证据包采集/删除 | `instance:rw` |
| 镜像注册/删除 | `image:rw` |
| 模板创建/删除 | `template:rw` |
| Deploy Key 列表/下载公钥 | `secret:r` |
| Deploy Key 创建/删除 | `secret:rw` |
| Token 创建/列表/吊销 | `admin`（管理员，可管理任意账号）；PolarStar 管理面 guest 另可自助管理自己账号的 token（节点 listener 仍仅管理员） |
| 读取镜像/模板/诊断/日志/漂移/证据包 | 已认证身份即可（读取仍受客户机 owner 限制） |

`admin` scope 覆盖全部资源。Token 管理以管理员为主；PolarStar 管理面 `/api/v1/token`
允许 guest 密码会话或 guest-owned token 管理自己账号的 token（guest token 创建时受
自身 scope 子集限制，`admin`/`cluster:rw` 仍被拒绝），节点 listener 与 legacy
`/api/user/{name}/token` 仍仅管理员可用。其余能力都可以用最小 scope 组合出来。

### 4.1 权限组（instance-read / instance-write / catalog-read / catalog-write / node-service）

日常签发 Token 不需要记细粒度 scope，可以直接用权限组；服务端在创建时把它们
展开为已有的 scope，令牌保存展开后的列表，API 响应同时返回 `groups`。组标识符对
API/CLI 稳定，Dashboard 用实际能力名称展示：

| 权限组标识 | 展开为 | Dashboard 显示 |
| --- | --- | --- |
| `instance-read` | `instance:r` | 客户机实例 · 只读 |
| `instance-write` | `instance:rw` | 客户机实例 · 读写 |
| `catalog-read` | `template:r`、`image:r`、`secret:r` | 目录与部署密钥 · 只读 |
| `catalog-write` | `template:rw`、`image:rw`、`secret:rw` | 目录与部署密钥 · 读写 |
| `node-service` | `node:identity:r`、`node:facts:r`、`node:instances:r/rw`、`node:networks:r/rw`、`node:datastores:r/rw`、`node:catalog:r` | 节点服务 · 集群管理面 |

PolarStar 管理面另有 `cluster-read`（`cluster:r`）、`cluster-write`（`cluster:r` + `cluster:rw`）、
`env-automation`（`catalog:r` + `env:rw`）与 `owner-admin`（`catalog:rw` + `image:rw` +
`guest:rw` + `network:rw`）。`owner-admin` 对齐管理员的资源操作，但只能管理 owner
为令牌所属账号的资源，公开资源只读；同时可管理**本人账号**的 Codex/DeepSeek/codex-lb
认证（`env-automation` 同样可以管理本人账号的认证）；管理其他账号的认证需要管理员会话或
带 `admin` scope 的 admin 角色 token。PolarStar 管理面上
guest 所属账号的 token 只能使用 `cluster-read`、`env-automation`、`owner-admin` 三组及其
细粒度子集；`cluster-write`（`cluster:rw`）与 `admin` scope 仅供 admin 账号名下的 token
（guest 签发返回 422，存量违规 token 认证失败）。节点 listener 的节点侧 scope 不受这三组
限制，但 guest token 不得携带 `admin`。

权限组可以和细粒度 scope 混用、会自动去重，顺序按组的定义展开；未知名称仍然报错。
旧标识符 `ci-read`、`ci-write`、`admin-read`、`admin-write` 仍作为兼容别名接受，
解析到同样的预设。例如 CI 需要读写客户机并读取镜像/模板/部署密钥时：

```bash
starctl --url "$LS" --password "$LIGHTSTAR_PASSWORD" \
  token create ci --scope instance-write --scope catalog-read --expires 720h
# 等价于 instance:rw template:r image:r secret:r
```

`POST /api/v1/token`、`GET /api/v1/token`、`/api/v1/token/self` 与 Dashboard 的
访问令牌列表都会返回/显示 `groups`（由持有 scope 反推，细粒度 scope 创建的 Token
同样有组）；`starctl token create/list` 目前打印展开后的细粒度 scope。

### 4.2 客户机角色的 Token 与自动化中心

Token 身份在 `/api/v1` 上按 scope 授权：guest 账号名下的 `catalog-read` /
`catalog-write` Token 可以读取或管理模板、镜像与部署密钥，不需要把账号提升为管理员；
`ci-*` Token 仍然被这些接口以 403 拒绝。非 Token 的密码会话保持旧规则（需要
管理员角色）。

以 Token 登录 Dashboard 的客户机角色会看到 **自动化中心**：导航入口在 Token 带任意
scope 时出现；**部署密钥** 标签页需要 `secret:r` 或 `secret:rw`；创建/写入按钮按
scope 显示（`template:rw`、`image:rw`、`secret:rw`、`instance:rw`）。只读 scope 只
保留列表、详情、日志与诊断。密码登录的客户机角色行为不变，仍然看不到自动化中心。

## 5. 错误与排查

| HTTP | code | 含义 / 处理 |
| --- | --- | --- |
| 400 | `invalid_body`、`invalid_file`、`invalid_expires` | 请求体或参数不合法 |
| 401 | `unauthorized` | Token 失效/被吊销；非法 Bearer 不会回退到 cookie |
| 403 | `forbidden` | scope 不足；先 `token whoami` 看 scope，再看报文里的 `... scope required` |
| 404 | `not_found`、`template_not_found` | 资源不存在 |
| 409 | `already_exists`、`in_use`、`protected`、`console_log_unavailable` | 重名、被引用、受保护模板需要 `--force`；客户机没有串口日志 |
| 500 | `bundle_failed`、`console_log` | 证据包落盘或读取失败，检查 `bundles` 目录权限与服务日志 |
| 503 | `desired_state`、`live_state`、`console_log` | libvirt 不可用或读不到 domain 定义，稍后重试 |
| 422 | `invalid_template`、`invalid_image`、`checksum_mismatch`、`invalid_ssh_key`、`project_unreachable` | 语义错误，按 code 处理 |

排查顺序：

1. `starctl health` 看服务与 libvirt 依赖；
2. `starctl token whoami` 看 scope 与过期时间；
3. 建机失败先看 `guest show` / `/api/v1/instance/{id}/status`，再看 guest 的 console；
4. 环境失败先看 `environment log`，`project_unreachable` 多半是 Deploy Key 或网络；
5. 端口映射连不上，确认 `bind`、`hostPort` 与访问端是否在同一网络。

## 6. 镜像上传与远程下载

除了注册数据存储里已有的文件，还可以把本地文件流式上传，或者先探测 URL 再异步
下载。

### 6.1 本地文件上传

```bash
starctl --url "$LS" --token "$TOKEN" image upload ubuntu-24.04 \
  --datastore datastore@01 --local ./ubuntu-24.04-server-cloudimg-amd64.img \
  --os-family ubuntu --user ubuntu
```

REST：`POST /api/v1/image/upload?datastore=...&name=...&file=...`，请求体是
`multipart/form-data` 的 `file` 字段。文件边收边写到目标目录，不需要先 scp；
只接受目录型数据存储，文件已存在返回 409，`sha256` 不匹配返回 422
`checksum_mismatch`，失败不会留下半成品。完成后直接注册为镜像。Dashboard 的
Image Library 也有 “Upload Image” 按钮：本地文件走同一个 upload 接口，远程 URL
会先 preflight 再提交异步下载。

### 6.2 URL 预检

```bash
starctl --url "$LS" --token "$TOKEN" image preflight \
  --url https://mirror.example/ubuntu-24.04.qcow2
```

REST：`POST /api/v1/image/preflight` `{"url"}` →
`{"reachable","status","contentLength","contentType","filename","error"}`。先用 HEAD
探测，服务端不支持 HEAD 时回退到只读响应头的 GET；只允许 `http(s)://`，其它
scheme 返回 422 `invalid_url`。服务器会拒绝回环、链路本地（例如云元数据
`169.254.169.254`）和组播地址，返回 422 `url_not_allowed`；私网地址允许，方便用
内网镜像源。不可达时 CLI 退出码为 1，可直接作为 CI 门禁。

### 6.3 异步下载

```bash
starctl --url "$LS" --token "$TOKEN" image download ubuntu-24.04 \
  --url https://mirror.example/ubuntu-24.04.qcow2 \
  --datastore datastore@01 --file ubuntu-24.04.qcow2 --wait
```

REST：`POST /api/v1/image/download` → 202 `{"taskId","name","state"}`。提交前会做一次
与 preflight 相同的探测，不可达直接 422 `url_unreachable`；下载在后台任务
（`op=image.download`）里进行，进度用 `starctl task show <id>` 或
`GET /api/v1/task/{id}` 查看；下载完成会校验 `sha256`、落盘并注册镜像，失败会删除
临时文件并把 `state=failed`、`errorCode` 写回任务。下载落盘不会覆盖同名文件：
并发提交同一个 `file` 时只有先完成的一方注册成功，另一方任务失败并返回
`already_exists`，已注册的文件不会被覆盖或删除；注册失败时也只在没有镜像引用
该文件时才清理。`--wait` 等价于轮询到 done/failed，失败退出码 1。

### 6.4 清理

```bash
starctl --url "$LS" --token "$TOKEN" image delete ubuntu-24.04 --purge
```

默认只注销记录、保留文件；`--purge` 同时删除数据存储里的文件（若还有其它镜像记录
指向同一文件则跳过删除）。

### 6.5 从客户机导出镜像

关机客户机的系统盘可以直接展平为独立 qcow2 并注册进镜像库：

```bash
starctl --url "$LS" --token "$TOKEN" guest shutdown my-dev   # 等待客户机进入 shutoff
starctl --url "$LS" --token "$TOKEN" image export golden-dev \
  --guest my-dev --os-family ubuntu --user ubuntu
starctl --url "$LS" --token "$TOKEN" template create golden-dev \
  --image golden-dev --network virbr0 --cpu 2 --mem 2048
```

REST：`POST /api/v1/instance/{id}/export`，body 可选 `name`（默认客户机名）、
`datastore`（默认客户机磁盘所在的数据存储）、`file`（默认 `<name>.qcow2`）、
`disk`（默认第一块硬盘，如 `vda`）、`osFamily`、`defaultUser`。导出只覆盖所选系统盘，
不会包含额外数据盘或 cloud-init seed；linked clone 的 backing 链会被 `qemu-img
convert` 展平，输出镜像不再依赖模板镜像，客户机本身保持不变。客户机必须处于
关机状态，运行中返回 409 `guest_active`（避免读到不一致的文件系统）；源盘缺失
返回 422 `invalid_disk`，同名镜像/文件返回 409 `already_exists`。导出需要同时具备
`instance:rw`（读取客户机）和 `image:rw`（写入镜像库）scope，且调用者必须能访问该
客户机。Dashboard 客户机详情页的 **导出镜像** 按钮调用同一接口（需要
`instance:rw` + `image:rw`）；导出完成后即可在 `starctl image list` / Dashboard 的
Image Library 中看到，并像普通镜像一样创建模板。导出大容量磁盘时请调大 CLI 的
全局 `--timeout`。

## 7. 与测试套件的对应关系

`tests/automation.sh` 的模块与本文的对应：

| 测试模块 | 覆盖的流程 |
| --- | --- |
| `health` | 公有/认证健康检查、错误信封、Dashboard 与 WebSSH 资源 |
| `catalog` | 镜像注册/校验和/删除、模板 CRUD/保护/`interfaces` |
| `token` | Token 生命周期、scope 隔离、过期/吊销、`token:<name>` 审计 |
| `instance` | 模板实例化、cloud-init、标签、幂等、状态/SSE、批量任务 |
| `ssh` | SSH bundle、手工地址、端口映射与真实 TCP 连通性 |
| `environment` | Deploy Key、preflight 校验、环境 happy path 与引导日志 |
| `diagnostics` | 诊断、日志索引/下载、持久化/运行态漂移、证据包采集/读取/删除、`forensics` 别名与环境视角 |
| `cli` | 上述能力的 `starctl` 透传 |
| `upload` | 本地文件上传、URL 预检与异步 URL 下载（`--image-url`） |
| `sdk` | `python/lightstar` 对同一服务的健康、目录、实例、环境、任务、audit 与错误映射冒烟 |
| `gaps` | 设计未实现接口探测（记为 SKIP） |

需要可执行、可断言的版本时用 `tests/automation.sh`；需要给用户看的流程时用本文。

## 8. Python SDK

需要把这些流程嵌进 Python 服务或 CI 脚本时，用 `python/lightstar`（只用标准库，
Python 3.8+）：

```python
from lightstar import LightStar

ls = LightStar("https://127.0.0.1:10010", token="$TOKEN")
ls.guest_create("ci-1", template="ubuntu", start=True,
                ssh_keys=[open("id_ed25519.pub").read().strip()])
status = ls.guest_wait("ci-1", timeout=180)   # 轮询到 ready
print(status["ip"], ls.guest_ssh("ci-1")["command"])

# 环境事实：先看诊断，再决定重试/重建/上报
verdict = ls.guest_diagnostics("ci-1")
print(verdict["errorClass"], verdict["envSide"], verdict["suggestedAction"])
if verdict["envSide"] and verdict["suggestedAction"] == "retry":
    ls.guest_stop("ci-1"); ls.guest_start("ci-1")
bundle = ls.guest_bundle_create("ci-1", reason="ci-failure")
print(bundle["id"], ls.guest_log("ci-1", "bootstrap"))
```

安装、认证方式、错误类型（`LightStarError`/`LightStarTimeout`）、环境与事件的完整
用法见 [python/README.md](../python/README.md)；接口覆盖与 scope 规则和本文一致。
仓库自带只读巡检脚本，可直接对现网跑：

```bash
LIGHTSTAR_URL=https://127.0.0.1:10010 LIGHTSTAR_TOKEN=lst_... \
  PYTHONPATH=python python3 python/examples/readonly.py
```
