# 自动化工作流（CLI 实战）

本文把 `tests/automation.sh` 覆盖的端到端流程整理成用户可以直接照做的命令清单，
面向 CI、脚本和第一次接触自动化的开发者。所有示例都只用 `startctl` 和 `/api/v1`；
测试脚本是这些流程的可执行版本，覆盖范围与失败断言见
[tests/README.zh-CN.md](../tests/README.zh-CN.md)。

约定：`$LS` 表示服务地址，`$TOKEN` 是管理员签出的自动化 Token。

```bash
export LS=https://127.0.0.1:10010
export TOKEN=lst_...
startctl --url "$LS" --token "$TOKEN" health
```

## 1. 十分钟上手：一台可 SSH 的机器

### 1.1 签一个 CI Token（管理员执行一次）

```bash
startctl --url "$LS" --password "$LIGHTSTAR_PASSWORD" \
  token create ci --scope instance:rw --scope image:rw --scope template:rw \
  --expires 72h
# 明文只显示一次；随后所有命令都可以只带 --token
startctl --url "$LS" --token "$TOKEN" token whoami
```

`token whoami` 读取当前 Token 的名称、owner、scope、过期时间（`GET /api/v1/token/self`），
非管理员 Token 也能用，用来确认“为什么我被 403”。

### 1.2 注册镜像

镜像必须是数据存储里已经存在的 qcow2/raw 文件，注册时校验格式与 sha256：

```bash
startctl --url "$LS" --token "$TOKEN" image register ubuntu-24.04 \
  --datastore datastore@01 --file ubuntu-24.04-server-cloudimg-amd64.img \
  --os-family ubuntu --user ubuntu
startctl --url "$LS" --token "$TOKEN" image list
```

重复注册同名镜像返回 409；文件路径必须是数据存储内的相对路径；sha256 不匹配返回
422 `checksum_mismatch`。

### 1.3 建模板

模板把镜像、CPU/内存、初始用户和网卡固化下来，后续建机只引用模板：

```bash
startctl --url "$LS" --token "$TOKEN" template create ubuntu \
  --image ubuntu-24.04 --network virbr0 --cpu 2 --mem 2048 --user ubuntu \
  --min-disk 10GiB --protected
```

被实例或项目环境引用的模板会自动显示 `protected=true`，删除需要 `--force`。

### 1.4 建机并等待 SSH

```bash
startctl --url "$LS" --token "$TOKEN" guest create ci-123-1 \
  --template ubuntu --clone linked --start \
  --ssh-key ~/.ssh/id_ed25519.pub --cloud-user ubuntu \
  --label ci-run=123 --wait --timeout 180
```

`--wait` 等价于随后执行 `guest wait`：直到实例 running、拿到 IP、22 端口可达才返回。
目标镜像必须内置 cloud-init 与 sshd，宿主需要 `genisoimage` 生成 seed ISO。

### 1.5 接入与端口映射

```bash
startctl --url "$LS" --token "$TOKEN" guest ssh ci-123-1        # 命令、WebSSH、现有映射
startctl --url "$LS" --token "$TOKEN" guest portmap add ci-123-1 --guest-port 22
```

映射默认按服务端 `DefaultBind` 监听（一般是 `0.0.0.0`）；只允许宿主本机访问时用
`--bind 127.0.0.1`。从其它机器连接时用“服务器地址 + hostPort”，不要用
`127.0.0.1`；返回里的 `connectHost` 只是建议地址，跨机访问以 `bind` 为准。

## 2. 项目环境：Deploy Key + 仓库克隆

项目环境 = 一台实例 + 注入 SSH 公钥 + 首次启动时 clone 仓库，可选执行 `postCreate`。

### 2.1 生成 Deploy Key

```bash
startctl --url "$LS" --token "$TOKEN" secret create app-deploy
# 把输出的 public key 加到 Git 仓库的 Deploy Keys（只读即可）
```

`secret:rw` Token 可以完成上面的创建/删除，`secret:r` 只能列表与下载公钥；私钥永远
不通过 API 返回。

### 2.2 建环境

```bash
startctl --url "$LS" --token "$TOKEN" environment create app-env \
  --template ubuntu \
  --project-url git@github.com:acme/app.git \
  --secret app-deploy \
  --ssh-key ~/.ssh/id_ed25519.pub \
  --path /home/ubuntu/app \
  --post-create 'make setup' \
  --wait
```

创建前的 preflight 会在服务端用同一把 key 执行 `git ls-remote`：不可达或权限不足
返回 422 `project_unreachable`，不会先起一台白跑的机器。需要单独探测时用
`POST /api/v1/environment/preflight`。

### 2.3 看引导日志与排错

```bash
startctl --url "$LS" --token "$TOKEN" environment log app-env --follow --timeout 120
startctl --url "$LS" --token "$TOKEN" environment show app-env
startctl --url "$LS" --token "$TOKEN" environment wait app-env --timeout 300
```

引导分阶段：`clone → post-create → done`。`state=failed` 时日志里有 `git` 或
`postCreate` 的原始输出；常见原因是 Deploy Key 未登记、仓库不可达、`postCreate`
返回非零。引导日志来自客户机串口，不依赖 guest agent。

### 2.4 清理

```bash
startctl --url "$LS" --token "$TOKEN" environment delete app-env
startctl --url "$LS" --token "$TOKEN" secret delete app-deploy   # 被环境引用时 409 in_use
```

## 3. 批量、幂等与事件

```bash
# 批量建机（202 + taskId），进度用 task show 轮询
curl -sS -X POST -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"name":"ci-batch","template":"ubuntu","count":5,"start":"false","labels":{"ci-run":"123"}}' \
  "$LS/api/v1/instance/batch"
startctl --url "$LS" --token "$TOKEN" task show <taskId>

# 标签过滤
curl -sS -H "Authorization: Bearer $TOKEN" "$LS/api/v1/instance?label=ci-run%3D123"

# 幂等创建：同 key 同 body 返回第一次的结果，不同 body 返回 409
curl -sS -X POST -H "Authorization: Bearer $TOKEN" -H 'Idempotency-Key: ci-123-1' \
  -d '{"name":"ci-123-1","template":"ubuntu","start":"false"}' "$LS/api/v1/instance"

# 事件流（SSE），用于观察 instance.ready 等状态
curl -N -H "Authorization: Bearer $TOKEN" "$LS/api/v1/events"
```

幂等缓存只在进程内、24 小时，重启后失效；事件同样不持久化，任务记录会落盘。

## 4. 权限与 scope

| 操作 | 需要的 scope |
| --- | --- |
| 实例写、环境创建/删除、任务删除 | `instance:rw` |
| 镜像注册/删除 | `image:rw` |
| 模板创建/删除 | `template:rw` |
| Deploy Key 列表/下载公钥 | `secret:r` |
| Deploy Key 创建/删除 | `secret:rw` |
| Token 创建/列表/吊销 | `admin`（且必须是管理员账号） |
| 读取镜像/模板 | 已认证身份即可（`image:r`/`template:r` 暂无额外限制） |

`admin` scope 覆盖全部资源。Token 管理本身仍然只对管理员开放，其余能力都可以用
最小 scope 组合出来，例如 CI Token 用
`--scope instance:rw --scope image:rw --scope template:rw --scope secret:rw`
签出。

## 5. 错误与排查

| HTTP | code | 含义 / 处理 |
| --- | --- | --- |
| 400 | `invalid_body`、`invalid_file`、`invalid_expires` | 请求体或参数不合法 |
| 401 | `unauthorized` | Token 失效/被吊销；非法 Bearer 不会回退到 cookie |
| 403 | `forbidden` | scope 不足；先 `token whoami` 看 scope，再看报文里的 `... scope required` |
| 404 | `not_found`、`template_not_found` | 资源不存在 |
| 409 | `already_exists`、`in_use`、`protected` | 重名、被引用、受保护模板需要 `--force` |
| 422 | `invalid_template`、`invalid_image`、`checksum_mismatch`、`invalid_ssh_key`、`project_unreachable` | 语义错误，按 code 处理 |

排查顺序：

1. `startctl health` 看服务与 libvirt 依赖；
2. `startctl token whoami` 看 scope 与过期时间；
3. 建机失败先看 `guest show` / `/api/v1/instance/{id}/status`，再看 guest 的 console；
4. 环境失败先看 `environment log`，`project_unreachable` 多半是 Deploy Key 或网络；
5. 端口映射连不上，确认 `bind`、`hostPort` 与访问端是否在同一网络。

## 6. 镜像上传与远程下载

除了注册数据存储里已有的文件，还可以把本地文件流式上传，或者先探测 URL 再异步
下载。

### 6.1 本地文件上传

```bash
startctl --url "$LS" --token "$TOKEN" image upload ubuntu-24.04 \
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
startctl --url "$LS" --token "$TOKEN" image preflight \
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
startctl --url "$LS" --token "$TOKEN" image download ubuntu-24.04 \
  --url https://mirror.example/ubuntu-24.04.qcow2 \
  --datastore datastore@01 --file ubuntu-24.04.qcow2 --wait
```

REST：`POST /api/v1/image/download` → 202 `{"taskId","name","state"}`。提交前会做一次
与 preflight 相同的探测，不可达直接 422 `url_unreachable`；下载在后台任务
（`op=image.download`）里进行，进度用 `startctl task show <id>` 或
`GET /api/v1/task/{id}` 查看；下载完成会校验 `sha256`、落盘并注册镜像，失败会删除
临时文件并把 `state=failed`、`errorCode` 写回任务。下载落盘不会覆盖同名文件：
并发提交同一个 `file` 时只有先完成的一方注册成功，另一方任务失败并返回
`already_exists`，已注册的文件不会被覆盖或删除；注册失败时也只在没有镜像引用
该文件时才清理。`--wait` 等价于轮询到 done/failed，失败退出码 1。

### 6.4 清理

```bash
startctl --url "$LS" --token "$TOKEN" image delete ubuntu-24.04 --purge
```

默认只注销记录、保留文件；`--purge` 同时删除数据存储里的文件（若还有其它镜像记录
指向同一文件则跳过删除）。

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
| `cli` | 上述能力的 `startctl` 透传 |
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
```

安装、认证方式、错误类型（`LightStarError`/`LightStarTimeout`）、环境与事件的完整
用法见 [python/README.md](../python/README.md)；接口覆盖与 scope 规则和本文一致。
仓库自带只读巡检脚本，可直接对现网跑：

```bash
LIGHTSTAR_URL=https://127.0.0.1:10010 LIGHTSTAR_TOKEN=lst_... \
  PYTHONPATH=python python3 python/examples/readonly.py
```
