# LightStar Python SDK

`python/lightstar` 是 LightStar 自动化 API（`/api/v1`）的 Python 客户端。它只依赖
标准库（Python 3.8+），可以直接复制进 CI 镜像；接口、scope 与 `starctl`、
`tests/automation.sh` 完全一致。用户视角的完整流程见
[docs/automation.md](../docs/automation.md)。

## 安装

```bash
# 从仓库安装（版本跟随仓库）
pip install ./python

# 或者不安装，直接把 python/ 放进 PYTHONPATH
PYTHONPATH=python python3 -c 'import lightstar; print(lightstar.__version__)'
```

没有第三方依赖：`urllib` 负责 HTTP，`ssl` 负责 TLS，`json` 负责编解码。

## 连接与认证

```python
from lightstar import LightStar

# 1) Token（推荐）：管理员用 starctl token create 签出
ls = LightStar("https://127.0.0.1:10010", token="lst_...")

# 2) HTTP Basic：没有 Token 时用账号密码
ls = LightStar("https://127.0.0.1:10010", user="admin", password="...")
```

| 参数 | 默认值 | 说明 |
| --- | --- | --- |
| `url` | 必填 | 服务地址，结尾斜杠可有可无 |
| `token` | `None` | Bearer Token；设置后优先于账号密码 |
| `user` / `password` | `None` | HTTP Basic 凭据 |
| `verify` | `False` | 是否校验 TLS 证书；默认关闭以兼容自签名部署，正式环境传 `True` |
| `timeout` | `30` | 单次请求超时（秒） |

公有探活 `health()` 不会带凭据；其余请求按上面的认证方式加 `Authorization` 头。
客户端没有连接池或会话状态，可以跨线程共享。

先做个只读巡检（仓库自带脚本，不会创建或删除任何资源）：

```bash
export LIGHTSTAR_URL=https://127.0.0.1:10010
export LIGHTSTAR_TOKEN=lst_...
PYTHONPATH=python python3 python/examples/readonly.py
# server    2.1.0 cf3d170...
# token     ci scopes=instance:rw,image:rw,template:rw,secret:rw
# images      1 ['jammy']
# ...
```

## 快速开始：从镜像到可 SSH 的机器

```python
from pathlib import Path
from lightstar import LightStar

ls = LightStar("https://127.0.0.1:10010", token="lst_...")

# 1) 注册镜像（必须是数据存储里已有的 qcow2/raw）
ls.image_register("ubuntu-24.04", datastore="datastore@01",
                  file="ubuntu-24.04-server-cloudimg-amd64.img",
                  os_family="ubuntu", user="ubuntu")

# 2) 建模板
ls.template_create("ubuntu", image="ubuntu-24.04", network="virbr0",
                   cpu=2, mem=2048, user="ubuntu", min_disk="10GiB")

# 3) 建机并等待 SSH 就绪
ls.guest_create("ci-1", template="ubuntu", start=True,
                ssh_keys=[Path("id_ed25519.pub").read_text().strip()],
                labels={"ci-run": "123"},
                idempotency_key="ci-123-1")
status = ls.guest_wait("ci-1", timeout=180)          # 轮询到 ready=true
print(status["ip"])

# 4) SSH 信息与端口映射
ssh = ls.guest_ssh("ci-1")
print(ssh["command"], ssh["webssh"])
mapping = ls.portmap_add("ci-1", guest_port=22, bind="0.0.0.0")
print("connect %s:%s" % ("<server-ip>", mapping["hostPort"]))

# 5) 清理（先强制关机再删除）
ls.guest_delete("ci-1", force=True)
```

## 常用场景

### 镜像上传与远程下载

```python
# 本地文件流式上传（multipart，分块读写，不占内存）
ls.image_upload("ubuntu-24.04", "./ubuntu-24.04-server-cloudimg-amd64.img",
                datastore="datastore@01", os_family="ubuntu", user="ubuntu")

# 先探测 URL，再决定是否下载
probe = ls.image_preflight("https://mirror.example/ubuntu-24.04.qcow2")
if probe["reachable"]:
    image = ls.image_download("ubuntu-24.04",
                              "https://mirror.example/ubuntu-24.04.qcow2",
                              "datastore@01", wait=True, timeout=1800)
    print(image["sha256"])
else:
    print("unreachable:", probe.get("error"))

# 删除记录并清理数据存储文件
ls.image_delete("ubuntu-24.04", purge=True)
```

`image_download(wait=False)` 返回 `{"taskId", ...}`，可自行轮询 `wait_task`；
`wait=True` 时任务失败会抛出 `LightStarError`，`code` 为 `url_unreachable`、
`checksum_mismatch` 等。

### 从关机客户机导出镜像

```python
# 先把客户机关机（例如 starctl guest shutdown my-dev）；
# 运行中的客户机返回 409 guest_active
image = ls.guest_export_image(
    "my-dev", name="golden-dev", os_family="ubuntu", user="ubuntu",
    # 可选：datastore、file、disk（默认第一块硬盘，如 vda）
)
print(image["name"], image["file"], image["sha256"])
# 之后可像普通镜像一样创建模板
ls.template_create("golden-dev", image="golden-dev", network="virbr0")
```

导出会用 `qemu-img convert` 展平 linked clone 的 backing 链，客户机本身保持不变；
需要同时具备 `instance:rw` 与 `image:rw` scope。接口为
`POST /api/v1/instance/{guest}/export`。

### 项目环境：Deploy Key + 克隆

```python
secret = ls.secret_create("app-deploy")     # 需要 secret:rw
print(secret["publicKey"])                  # 加到仓库 Deploy Keys
print(ls.secret_public_key("app-deploy"))   # 随时下载公钥

ls.environment_create(
    "app-env",
    project_url="git@github.com:acme/app.git",
    template="ubuntu",
    secret="app-deploy",
    ssh_keys=[Path("id_ed25519.pub").read_text().strip()],
    path="/home/ubuntu/app",
    post_create="make setup",
    wait=True, timeout=300,                 # 等到 SSH 就绪
)

# 可选：自动化仓库与项目仓库分离（.star/auto 脚本放在独立 git 仓库）
ls.environment_create(
    "app-env",
    project_url="git@github.com:acme/app.git",
    template="ubuntu", secret="app-deploy",
    auto_url="git@github.com:acme/star-auto.git", auto_ref="main",
    auto_secret="auto-deploy", auto_path="/home/ubuntu/star-auto",
    auto_dir=".star/auto",
)

log = ls.environment_log("app-env")
print(log["bootstrap"])                     # {"stage": "clone", "state": "done"}
print(log["log"])                           # clone / post-create 原始输出

# 等到引导结束（done 或 failed），不用自己写轮询
log = ls.environment_log_follow("app-env", timeout=600)

ls.environment_delete("app-env")
ls.secret_delete("app-deploy")              # 被环境引用时抛 409 in_use
```

`environment_create` 的 `auto_secret` 省略时沿用项目的 `secret`（同样用于预检与克隆）；`environment_preflight` 的 `auto_secret_ref` 省略时也沿用 `secret_ref`。

异步模式（Dashboard 同款）：`environment_create(..., async_=True)` 返回
`{"taskId": ...}`，用 `ls.wait_task(taskId)` 等任务结束。创建前的 `git ls-remote`
预检失败会抛 `LightStarError`，`code == "project_unreachable"`。

### 在 PolarStar 跟踪环境和成员

`env:rw` 可读写本账号托管环境中的成员。使用环境详情返回的节点和 UUID 定位客户机。
多成员环境要用成员名选择日志，单成员环境可以省略 `member`。

```python
import os
from lightstar import LightStar

polar = LightStar(os.environ["POLARSTAR_URL"], token=os.environ["LIGHTSTAR_TOKEN"])
name = "app-env"
env = polar.cluster_environment(name)
print(env["state"], env.get("taskId"))
member = env["members"][0]
log = polar.cluster_environment_log_follow(name, member=member["name"], timeout=600)
print(log["bootstrap"])
print(log["log"])
env = polar.cluster_environment(name)
member = next(m for m in env["members"] if m["name"] == member["name"])
guest = polar.cluster_guest(member["instance"], member["node"])
print(guest["uuid"], guest["state"])
```

用 `polar.cluster_environment_create(spec)` 提交[环境创建请求](../docs/automation-multi-node.md)。
环境变为 `ready` 后，克隆和初始化脚本仍可能运行。只读当前进度时使用
`polar.cluster_environment_log(name, member=...)`。引导失败时检查 `bootstrap` 和 `log`。

电源操作使用 `polar.cluster_guest_action(uuid, node, "start")`。
`polar.cluster_guest_delete(uuid, node)` 只删除已关机的成员，环境随后标记为 `degraded`。

### 批量创建与任务

```python
task = ls.batch_create("ci-batch-", 5, template="ubuntu", start=True,
                       labels={"ci-run": "123"})
result = ls.wait_task(task["taskId"])
print(result["state"], result.get("items"))
print(ls.tasks()["items"][:3])
```

### 事件流（SSE）

```python
for event in ls.events():            # 阻塞流；break/close 即断开
    print(event["type"], event.get("name"))
    if event["type"] == "instance.ready":
        break
```

### 幂等与审计

```python
# 同 key 同 body 返回首次结果，不同 body 返回 409
ls.guest_create("ci-2", template="ubuntu", start=False,
                idempotency_key="ci-2-create")

# token:<name> 身份会写进审计；q/limit/offset 与 Dashboard 一致
items = ls.audit(q="ci", limit=20)["items"]
```

### 错误处理

```python
from lightstar import LightStarError, LightStarTimeout

try:
    ls.template_delete("ubuntu")
except LightStarError as err:
    # err.status：HTTP 状态码，0 表示连接失败
    # err.code  ：v1 错误信封里的稳定 code
    # err.message：服务端可读文本
    if err.forbidden:
        print("scope 不足，先看 ls.token_self()")
    elif err.not_found:
        print("模板不存在")
except LightStarTimeout as err:
    print("未就绪，最后一次响应：", err.last)
```

常见 code：`invalid_name`、`invalid_file`、`checksum_mismatch`、`invalid_template`、
`invalid_ssh_key`、`project_unreachable`、`in_use`、`protected`、`forbidden`。

重试建议：只对 `LightStarError.status in (0, 502, 503, 504)` 与超时做退避重试；
创建类请求带上 `idempotency_key=` 再重试，避免重复建机。

## API 参考

所有方法返回解析后的 JSON（dict/list）；`request(method, path, body=...)` 可调用
未封装的新接口。

### 健康与 Token

| 方法 | HTTP | 说明 |
| --- | --- | --- |
| `health()` | `GET /api/health` | 公有探活，不带凭据 |
| `v1_health()` | `GET /api/v1/health` | libvirt、token 数等 |
| `token_create(name, scopes=None, expires=None)` | `POST /api/v1/token` | 明文只返回一次 |
| `tokens()` | `GET /api/v1/token` | 列表（需 `admin`） |
| `token_self()` | `GET /api/v1/token/self` | 当前 Token 的 name/scopes/expires |
| `token_delete(id)` | `DELETE /api/v1/token/{id}` | 立即吊销 |

### 镜像与模板

| 方法 | HTTP | 说明 |
| --- | --- | --- |
| `images()` / `image(name)` | `GET /api/v1/image[/{name}]` | 列表 / 详情 |
| `image_register(name, datastore, file, os_family=None, user=None, sha256=None, arch=None)` | `POST /api/v1/image` | 校验格式与 sha256，架构默认跟随宿主机 |
| `image_upload(name, path, datastore, file=None, os_family=None, user=None, sha256=None, arch=None)` | `POST /api/v1/image/upload` | 流式上传本地文件 |
| `image_preflight(url)` | `POST /api/v1/image/preflight` | 探测远程 URL 是否可达 |
| `image_download(name, url, datastore, file=None, sha256=None, os_family=None, user=None, wait=False, timeout=600, arch=None)` | `POST /api/v1/image/download` | 异步下载，`wait=True` 等到完成 |
| `image_delete(name, force=False, purge=False)` | `DELETE /api/v1/image/{name}` | `purge` 同时删除数据存储文件 |
| `templates()` / `template(name)` | `GET /api/v1/template[/{name}]` | 列表 / 详情 |
| `template_create(name, image, network=None, version=None, cpu=None, mem=None, user=None, os_family=None, min_disk=None, protected=False, interfaces=None)` | `POST /api/v1/template` | 建模板 |
| `template_delete(name, force=False)` | `DELETE /api/v1/template/{name}` | 受保护需 `force` |

### 实例（Guest）

| 方法 | HTTP | 说明 |
| --- | --- | --- |
| `guests(label=None)` | `GET /api/v1/instance?label=` | 列表/标签过滤 |
| `guest(name)` | `GET /api/v1/instance/by-name/{name}` | 按名查询 |
| `guest_by_id(id)` | `GET /api/instance/{id}` | 完整实例记录 |
| `guest_status(guest)` | `GET /api/v1/instance/{guest}/status` | state/ready/ip/ssh |
| `guest_create(name, template=None, image=None, clone=None, start=None, labels=None, cloud_init=None, disks=None, cpu=None, mem=None, ssh_keys=None, user=None, hostname=None, user_data=None, seed_iso=None, idempotency_key=None, arch=None)` | `POST /api/v1/instance` | 建机，默认继承模板或镜像架构 |
| `guest_wait(guest, timeout=300, interval=2)` | 轮询 status | 等到 ready |
| `guest_start(guest)` / `guest_stop(guest)` | `PUT /api/instance/{guest}/start\|destroy` | 开机/强制关机 |
| `guest_delete(guest, force=True)` | `PUT destroy` + `DELETE /api/instance/{guest}` | 删除 |
| `guest_ssh(guest)` | `GET /api/v1/instance/{guest}/ssh` | SSH bundle、WebSSH |
| `guest_address_set(guest, host, port=22, user=None)` | `PUT .../ssh/address` | 手工地址 |
| `guest_address_clear(guest)` | `DELETE .../ssh/address` | 清除手工地址 |
| `portmaps(guest)` / `portmap_add(guest, guest_port=22, protocol="tcp", bind=None)` / `portmap_remove(guest, id)` | `/api/v1/instance/{guest}/portmap*` | 端口映射 |
| `batch_create(name_prefix, count, template=None, image=None, start=None, labels=None, cloud_init=None)` | `POST /api/v1/instance/batch` | 202 + taskId |

### 环境事实（诊断/日志/漂移/证据包）

| 方法 | HTTP | 说明 |
| --- | --- | --- |
| `guest_diagnostics(guest)` | `GET /api/v1/instance/{guest}/diagnostics` | errorClass/stage/exitCode/envSide/suggestedAction |
| `guest_logs(guest)` | `GET /api/v1/instance/{guest}/logs` | 日志索引（sha256/size/url） |
| `guest_log(guest, name="console", limit=None)` | `GET .../logs/{name}[?bytes=]` | 返回文本日志 |
| `guest_diff(guest)` | `GET /api/v1/instance/{guest}/diff` | 持久化 vs 运行态漂移 |
| `guest_bundle_create(guest, reason=None)` / `guest_forensics(guest)` | `POST .../bundle` / `.../forensics` | 采集证据包（可能创建快照） |
| `guest_bundles(guest)` / `bundles(instance=None, environment=None)` | `GET .../bundle` / `GET /api/v1/bundle` | 证据包列表 |
| `bundle(bundle_id)` / `bundle_entry(bundle_id, name)` | `GET /api/v1/bundle/{id}[/entries/{name}]` | 清单/条目文本 |
| `bundle_delete(bundle_id)` | `DELETE /api/v1/bundle/{id}` | 提前清理证据包 |
| `environment_diagnostics(name)` / `environment_diff(name)` | `GET /api/v1/environment/{name}/...` | 环境视角 |
| `environment_bundle_create(name, reason=None)` / `environment_bundles(name)` | `/api/v1/environment/{name}/bundle` | 环境证据包 |

### 环境与 Secret

| 方法 | HTTP | 说明 |
| --- | --- | --- |
| `secrets()` / `secret_create(name, type="ssh_deploy_key", public_key=None)` / `secret_delete(name, force=False)` | `/api/v1/secret*` | 需要 `secret:r`/`secret:rw` |
| `secret_public_key(name)` | `GET /api/v1/secret/{name}/public-key` | 返回文本公钥 |
| `environments()` / `environment(name)` / `environment_delete(name)` | `/api/v1/environment*` | 列表/详情/删除 |
| `environment_create(name, project_url, template=None, image=None, ref=None, secret=None, ssh_keys=None, path=None, post_create=None, cpu=None, mem=None, wait=False, timeout=300, async_=False, auto_url=None, auto_ref=None, auto_path=None, auto_dir=None, auto_secret=None)` | `POST /api/v1/environment[?async=true]` | 建环境；`auto_*` 指定独立自动化仓库 |
| `environment_preflight(url, ref=None, secret_ref=None, auto_url=None, auto_ref=None, auto_secret_ref=None)` | `POST /api/v1/environment/preflight` | 单独探测项目仓库（及可选自动化仓库） |
| `environment_ssh(name)` / `environment_wait(name, timeout=300)` | `GET .../ssh` | 环境 SSH 与就绪等待 |
| `environment_log(name)` / `environment_log_follow(name, timeout=600)` | `GET .../log` | 引导日志/跟到结束 |

### 任务与审计

| 方法 | HTTP | 说明 |
| --- | --- | --- |
| `tasks()` / `task(id)` / `task_delete(id, with_instances=False)` | `/api/v1/task*` | 后台任务 |
| `wait_task(id, timeout=600)` | 轮询 task | 等任务离开 pending/running |
| `audit(q=None, limit=None, offset=None)` | `GET /api/audit` | 审计查询 |
| `events()` | `GET /api/v1/events` | SSE 生成器 |

## 与 CLI / REST 的对应

| 任务 | SDK | starctl |
| --- | --- | --- |
| 注册镜像 | `image_register` | `image register` |
| 建模板 | `template_create` | `template create` |
| 建机等待 | `guest_create` + `guest_wait` | `guest create --wait` |
| 端口映射 | `portmap_add` | `guest portmap add` |
| Deploy Key | `secret_create` | `secret create` |
| 项目环境 | `environment_create(..., wait=True)` | `environment create ... --wait` |
| 引导日志 | `environment_log` / `environment_log_follow` | `environment log [--follow]` |
| 环境诊断 | `guest_diagnostics` / `environment_diagnostics` | `guest diagnostics` / `environment diagnostics` |
| 日志与漂移 | `guest_logs` / `guest_log` / `guest_diff` | `guest logs` / `guest log` / `guest diff` |
| 证据包 | `guest_bundle_create` + `bundle_entry` | `guest bundle` / `guest bundles` |
| 批量 | `batch_create` + `wait_task` | `task show <taskId>` |

scope 规则与 [docs/automation.md](../docs/automation.md#4-权限与-scope) 一致：
`instance:rw`、`image:rw`、`template:rw`、`secret:r/rw` 分别覆盖对应资源，
`admin` 覆盖全部，Token 管理仍只对管理员开放。403 时先调 `token_self()`。

## 开发与测试

```bash
make test-python
# 等价于
PYTHONPATH=python python3 -m unittest discover -s python/tests -v
```

单测用标准库 `http.server` 起假服务端（不依赖真实 LightStar）：认证头、错误信封、
请求体、幂等键、等待/超时、SSE 解析与环境事实接口等 23 个用例。自动化套件的 `sdk` 模块
（`tests/scenarios/automation/sdk.sh`）会用同一份 SDK 对真实服务与夹具做冒烟
（健康、目录、实例状态/SSH、环境、任务、audit、错误映射），服务端尚未部署
`token/self` 时该检查记为 SKIP。

## 兼容性

- Python 3.8+，无第三方依赖；
- 服务端 LightStar ≥ 1.0.0（`/api/v1` 自动化面）；
- `token_self()` 需要包含 `GET /api/v1/token/self` 的版本，旧服务端会抛 404/405；
- `guest_delete(force=True)` 与 CLI 的 `guest remove --force` 等价。
