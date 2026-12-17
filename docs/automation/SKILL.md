---
name: automation
description: 用 LightStar /api/v1 把任意仓库变成“一次性干净机器上的自动化任务”：创建项目环境 → 云初始化克隆 → 执行项目自带的 postCreate → 跟踪 bootstrap 状态 → 回收日志/产物/报告。本技能只定义平台契约与通用流程；构建、测试与源修复属于项目定制，放在被测项目仓库的 postCreate 与项目档案里。
---

# automation

LightStar 的“项目环境”就是一台按模板创建的客户机：云初始化时注入 deploy key、浅克隆仓库、把 `postCreate` 作为登录用户执行。本技能把这条链路当作**通用 CI 载体**：任何“起一台干净机器 → 拉代码 → 构建 → 跑测试 → 留证据”的任务都可以用它，与技术栈、构建系统、用例框架无关。

## 分层：什么是通用的，什么是项目定制

本技能**只写与项目无关的部分**。项目怎么构建、跑哪些用例、要不要换源，全部属于项目定制，不要写回本文件。

| 层 | 内容 | 位置 | 变更频率 |
| --- | --- | --- | --- |
| 平台契约（本文件） | 鉴权、接口、bootstrap 语义、postCreate 接口规范、监控、证据、清理 | `docs/automation/SKILL.md` | 随平台变，很少 |
| 项目定制 | 仓库/模板/构建命令/用例范围/超时预算/网络特化/产物路径 | 项目仓库或独立自动化仓库里的 `.star/postcreate.sh`、`.star/PROJECT.md` 与 `.star/auto/` 阶段脚本；两种模式共用 `templates/` 模板 | 随项目变，每个项目一份 |
| 骨架 | 可直接复制的 postCreate 骨架与项目档案模板 | `docs/automation/templates/` | 平台维护 |

换一个项目时**不要改本文件**：复制 `templates/`，写项目自己的 `postCreate` 即可。项目脚本默认放在被测项目仓库内（`.star/`），跟代码一起评审、一起回滚；也可以把 `.star/auto/` 放进独立自动化仓库，用 `project.auto` 引用。

## 适用

- 需要一台隔离 VM 跑构建/回归，且希望从创建到执行全自动、可重复、可审计。
- CI 侧只需要一个 Token：建环境、等结果、取日志/报告，不用登宿主机。
- 不适用：需要 GPU/大内存的固定基础设施、需要人工交互的任务、longrun 常驻任务（另建环境或换专用机）。

## 心智模型

```text
token(admin) ──▶ image/template/secret ──▶ environment(name)
                                              │
                    cloud-init: deploy key + shallow clone + postCreate
                                              │
                serial console transcript ──▶ GET /environment/{name}/log
                                              │
                   guest 内报告、构建产物、日志 ──▶ ssh/rsync 回收
```

`POST /api/v1/environment` 返回 201 时只是“客户机创建并启动”，**不代表 postCreate 跑完**；bootstrap 是客户机内 cloud-init 的 `runcmd`，状态从控制台 transcript 解析，慢任务（小时级）完全允许（`cloud-final.service` 的 `TimeoutSec=0`）。

## 鉴权与 API 速查

```bash
export LS=https://<lightstar>:10010       # 自签证书：curl -k / starctl --insecure
export TOKEN=lst_...                      # 管理员签发，明文只出现一次

curl -sk "$LS/api/health"
curl -sk -H "Authorization: Bearer $TOKEN" "$LS/api/v1/token/self"
curl -sk -H "Authorization: Bearer $TOKEN" "$LS/api/v1/environment"
curl -sk -H "Authorization: Bearer $TOKEN" "$LS/api/v1/instance"
curl -sk -H "Authorization: Bearer $TOKEN" "$LS/api/v1/template"
curl -sk -H "Authorization: Bearer $TOKEN" "$LS/api/v1/image"
curl -sk -H "Authorization: Bearer $TOKEN" "$LS/api/v1/secret"
curl -sk -H "Authorization: Bearer $TOKEN" "$LS/api/v1/task/<id>"
```

| 用途 | 接口 | scope |
| --- | --- | --- |
| 环境创建/删除/详情 | `POST/GET/DELETE /api/v1/environment[/{name}]` | `instance:rw` |
| bootstrap transcript + 状态 | `GET /api/v1/environment/{name}/log` | `instance:r`+ |
| 仓库可达性预检 | `POST /api/v1/environment/preflight` | `instance:rw` |
| 实例状态/SSH | `GET /api/v1/instance/{id}/status`、`/ssh` | `instance:r` |
| 诊断/日志索引/漂移/证据包 | `/instance/{id}/diagnostics`、`/logs`、`/diff`、`POST /bundle` | `instance:r`（bundle 需 rw） |
| 模板/镜像 | `/api/v1/template`、`/api/v1/image` | `template:rw`、`image:rw` |
| deploy key/公钥 | `/api/v1/secret` | `secret:rw` |

排 `403` 先看 `token/self` 的 scopes：CI Token 通常要 `admin` 或同时具备 `instance:rw image:rw template:rw secret:rw`。

Token 也可以由管理员在 Dashboard 的 **用户 → 访问令牌**（`#/users?tab=tokens`）
为任意账号签发；账号本人可用 Token 在登录页登录，或用 HTTP Basic `用户名:Token`。
Bearer 与 CI 用法不变，Token 吊销或过期后相关会话立即失效。

## 资源准备（一次性，项目间可复用）

1. **镜像**：数据存储里已有 qcow2/raw 文件；
   `starctl image register <name> --datastore datastore@01 --file <file> --os-family ubuntu --user ubuntu`
2. **模板**：固化 image/CPU/内存/磁盘/网卡/初始用户；后续环境只引用模板。
   `starctl template create <name> --image <image> --network virbr0 --cpu 4 --mem 8192 --min-disk 20GiB --user ubuntu`
   镜像决定客户机发行版与版本（如 `jammy` = Ubuntu 22.04）；模板名与 `PROJECT.md` 里要注明该发行版/版本，postCreate 据此选 debian 或 centos 骨架。**只支持最近的 LTS/主线**（Ubuntu 22.04/24.04、Debian 12、CentOS Stream 9/RHEL 9），更老版本不在支持范围。
3. **deploy key**：`starctl secret create <name>`（打印 public key，加到 Git 仓库 Deploy Keys，只读即可）。
4. **登录公钥**：用用户自己的 `~/.ssh/*.pub`，或 `secret list` 里已有的 `ssh_public_key`。

模板决定 CPU/内存/磁盘/用户/网卡，是不同项目之间唯一需要按规模挑选的资源；镜像、deploy key、登录公钥都可以跨项目共用。**客户机发行版与版本由模板引用的镜像固定**（本次 `jammy` = Ubuntu 22.04），换发行版就换模板/镜像，并同步换 postCreate 骨架（debian ↔ centos）。

## 创建环境

`postCreate` **可选**，两种模式：

- **留空**：仓库有 `.star/auto/` 时，平台使用内置 runner 按阶段执行脚本（见下文“项目 hook”）。配置了 `project.auto`（独立自动化仓库）时也会使用内置 runner，脚本目录取自该仓库。两者都没有时，bootstrap 在克隆完成后结束。
- **提供**：整段命令原样提交，平台不再运行内置 runner（用户命令优先）。需要自定义基础依赖/生命周期时使用，通常来自项目仓库的 `.star/postcreate.sh`；配置了 `project.auto` 时自动化仓库仍会克隆并导出 `AUTO`，命令可自行调用阶段脚本。

提供自定义命令时，创建时把脚本内容整体提交（不是路径）：

```bash
# 留空 = 扫描 auto；要自定义时指向项目脚本
export POSTCREATE=${POSTCREATE:-}

python3 - "$LS" "$TOKEN" "$POSTCREATE" <<'PY'
import json, subprocess, sys
ls, token, script = sys.argv[1], sys.argv[2], sys.argv[3]
sec = json.loads(subprocess.check_output(
    ["curl", "-sk", "-H", f"Authorization: Bearer {token}", ls + "/api/v1/secret"]))
pub = [s["publicKey"] for s in sec["items"] if s["name"] == "<ssh_public_key 名>"][0]
body = {
    "name": "<env-name>",
    "template": "<template>",                # 与 image 互斥，模板优先
    "project": {
        "url": "git@github.com:<org>/<repo>.git",
        "ref": "",                           # 可选分支/tag
        "path": "/home/ubuntu/<repo>",
        "postCreate": open(script).read() if script else "",   # 留空 = 平台扫描 .star/auto/
        "auth": {"type": "ssh_deploy_key", "secretRef": "<deploy-key 名>"},
        # 可选：独立自动化仓库；省略时只在项目仓库内找 .star/auto/
        "auto": {
            "url": "git@github.com:<org>/<star-auto repo>.git",
            "ref": "",                       # 可选分支/tag
            "path": "/home/ubuntu/star-auto",# 可省略，默认 /home/<user>/star-auto
            "dir": "",                       # 可省略：先找 .star/auto，再回退到仓库根目录；也可显式写 .star/auto 或 .
            "auth": {"type": "ssh_deploy_key", "secretRef": "<auto-deploy-key 名>"},  # 省略 = 沿用项目 deploy key
        },
    },
    "sshKeys": [pub],
}
open("/tmp/env.json", "w").write(json.dumps(body))
PY

curl -sk -X POST -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  --data-binary @/tmp/env.json "$LS/api/v1/environment?async=true"
# {"name":"...","status":"pending","taskId":"t-..."}
```

要点：

- `template` 与 `image` 不能同时给；模板决定 CPU/内存/磁盘/用户/网卡。
- 不带 `?async=true` 会同步等待建机（约 10–60s）；长任务不影响，postCreate 在客户机内继续跑。
- 常见错误：409 `already_exists`（同名环境/创建中）、422 `invalid_template`/`project_unreachable`/`invalid_auth`。
- 同名环境不覆盖：重跑必须先 `DELETE`。
- 内置 runner 启动后，`.star/auto/` 中缺少 `*-case.sh` 会导致 bootstrap 以配置错误结束。
- 独立自动化仓库使用 `project.auto`：它会被单独预检、克隆到 `project.auto.path`，凭据与项目仓库分开配置；克隆失败会把 bootstrap 标在 `clone-auto` 阶段。`project.auto` 与 `project.postCreate` 可同时使用，此时 `AUTO` 环境变量指向自动化脚本目录，自定义命令可自行调用它。

## bootstrap 契约

- 服务端生成 cloud-init：写 deploy key/known_hosts → `git clone --depth 1` 项目仓库 →（配置 `project.auto` 时）`git clone --depth 1` 自动化仓库 → `su - <user> -c 'set -e; cd <项目路径>; <postCreate>'`。两个仓库各自有独立的 deploy key 与 `GIT_SSH_COMMAND`，`known_hosts` 合并后共用。
- `postCreate` 的 stdout 会同时写入 `/var/log/star-bootstrap.log` 和串口控制台（`<guest dir>/console.log`）；**只把进度打一行，详细输出重定向到文件**，否则串口会被海量日志拖慢。
- transcript 标记：`== star-bootstrap start|stage=clone|stage=clone-auto|stage=post-create|end`（`clone-auto` 仅在配置了 `project.auto` 时出现）；`GET /environment/{name}/log` 返回 `bootstrap.stage/state/exitCode/at` + `log`。
- 内置 runner 按 `*-<stage>.sh` 的**自身退出码**判定成败：失败日志是 `auto <stage> failed rc=<rc>: <脚本名>`（rc=124 表示超时），并停止后续 stage；串口/日志镜像失败不算 stage 失败。
- 任何一行失败（`set -e`）→ `stage=post-create state=failed exitCode=N`；`postCreate` 最后 `exit 0` 表示环境“就绪”，业务失败请写进日志与摘要而不是让环境变 failed（除非你想让平台标红）。
- **状态有两个来源**：控制台标记（主）与客户机 `/var/lib/lightstar-bootstrap/status.json`（兜底）。环境日志/diagnostics 合并两者，取 `at` 更新的那个；状态文件由 cloud-init 在每个 stage 写入，平台经 qemu-guest-agent 读取，不依赖串口。
- **串口 tee 可能被阻塞**：postCreate 卡住不返回、或 failed 标记没写出来时，环境会一直显示 `running`，`environment log --follow`/仪表盘只能等到自己的 timeout。实测：标记一旦出现，API 在 1–2 秒内变成 `failed`。
- 因此每个长步骤都必须用 `timeout` 兜底，失败路径要**同时写 `/dev/ttyS0` 和 `status.json`** 再 `exit`（绕过可能阻塞的 stdout tee），见下节。
- 部署密钥在 bootstrap 结束后被删除；需要 clone 子模块/私有依赖时在 `postCreate` 里自行处理凭据。
- 克隆是 `--depth 1` 且不取子模块；依赖子模块的项目要在 postCreate 里 `git submodule update --init`。
- 目标路径已存在且非空时（常见于从已引导客户机导出镜像后再建环境，或模板里自带 `/home/<user>/repo`），首次引导会先把旧路径移到 `<路径>.bak-<UTC 时间戳>` 再执行 clone，不会因 `destination path ... already exists and is not an empty directory` 失败；bootstrap rerun 遇到完整 `.git` 工作区仍直接复用。

## 项目 hook：`.star/auto/`

平台 postCreate 是固定的（基础依赖 + 扫描执行），项目只在项目仓库或独立自动化仓库里提供阶段脚本，不改平台逻辑；两种模式使用同一套模板。

| 项 | 约定 |
| --- | --- |
| 目录 | `<repo>/.star/auto/`，或独立自动化仓库的脚本目录（`project.auto`）；runner 读取 `AUTO` 环境变量，平台已按项目/自动化仓库设置好 |
| 命名 | `<NN>-<stage>.sh`：`NN` 决定执行顺序（自然排序），`stage ∈ prepare\|build\|case\|post` |
| 示例 | `10-prepare.sh`、`20-build.sh`、`30-case.sh`、`90-post.sh` |
| 可执行 | 不需要 `chmod +x`；平台用 `bash <file>` 执行 |
| 工作目录 | clone 后的项目仓库根目录（自动化仓库与项目仓库分离时仍是项目目录） |
| 脚本接口 | **无**：普通项目脚本，不读平台变量、不写平台文件；平台只负责 cwd、超时和输出收集 |
| 输出 | stdout/stderr 由平台重定向进 `$LOG`；脚本不要往控制台刷屏 |
| 退出码 | 0 = 该阶段成功；非 0 = 该阶段失败（语义见下表） |

| 阶段 | 没有脚本时 | 脚本非 0 退出 |
| --- | --- | --- |
| `prepare` | 跳过 | 环境 failed（`die`，平台 1–2s 内看到 failed） |
| `build` | 跳过 | 环境 failed（`die`） |
| `case` | 配置错误（`die`，避免“没跑任何用例”） | **业务失败**：写 `${JOB}_RESULT rc=N`，环境保持 ready |
| `post` | 跳过 | 只写日志告警，不覆盖主结果 |

- `post` 由 EXIT trap 调用：`prepare/build/case` 任一 `die` 后仍会执行，用于收集产物/清理。
- 每个脚本统一套 `timeout`，默认 prepare 30 min、build 60 min、case 4 h、post 10 min，可用 `LIGHTSTAR_TIMEOUT_<STAGE>` 覆盖。
- **业务结果 = `case` 脚本的退出码**；详细报告（run.md、junit、tar 等）由项目自己写到它习惯的位置，路径写进 `PROJECT.md`，回收时从客户机取，平台不读项目文件。
- 同一环境可重跑；清理只删自己标签的资源，不做全局 prune。

可直接复制的平台骨架：[`templates/postcreate-debian.sh`](templates/postcreate-debian.sh)（Debian/Ubuntu）、[`templates/postcreate-centos.sh`](templates/postcreate-centos.sh)（CentOS/RHEL）。它们已经实现上述生命周期、`die` 双通道标记与超时，项目只需补 `.star/auto/` 脚本。

### 独立自动化仓库（project.auto）

项目仓库与自动化脚本仓库可以分开：项目仓库只放被测代码，`.star/auto/` 放到单独的 git 仓库，随自动化仓库独立评审和回滚。创建环境时在 `project.auto` 里给出仓库地址即可。

| 字段 | 说明 |
| --- | --- |
| `url` | 自动化仓库地址，必填 |
| `ref` | 分支/tag，留空用默认分支 |
| `path` | 客户机内检出路径，默认 `/home/<user>/star-auto`；必须与 `project.path` 不同 |
| `dir` | 仓库内的脚本目录；留空时先找 `<path>/.star/auto`，不存在则用仓库根目录，可显式写 `.star/auto` 或 `.` |
| `auth` | 与 `project.auth` 相同格式的凭据；**省略时沿用 `project.auth` 的 deploy key**（项目也未配置时视为公开仓库）。配置后预检与克隆使用独立凭据 |

布局两种都可以：仓库根目录直接放 `10-prepare.sh` 等脚本，或保持与项目仓库相同的 `.star/auto/` 目录。阶段脚本的工作目录仍是**项目仓库**，`$AUTO` 指向自动化脚本目录；脚本引用的项目文件路径不变，引用同仓库的辅助文件请基于 `$AUTO`/`dirname "$0"`，不要假设在当前目录。`project.postCreate` 留空时平台自动运行内置 runner；提供自定义命令时自动化仓库仍会克隆并导出 `AUTO`，命令可自行决定是否调用阶段脚本。

`project.auto` 已持久化在环境记录中，环境克隆会一并复制；`bootstrap/rerun` 会重新预检两个仓库并复用已有检出（缺哪个克隆哪个）。

实现约定（推荐但非强制）：固定 `$LOG` 路径、固定产物目录、最后一行汇总 `${JOB}_RESULT rc=...`、阶段前缀 `step N/M: ...`。

## 监控

```bash
# 建机进度（done 后 bootstrap 仍在客户机内跑）
curl -sk -H "Authorization: Bearer $TOKEN" "$LS/api/v1/task/<taskId>"
# bootstrap 状态 + 控制台尾部（主入口）
curl -sk -H "Authorization: Bearer $TOKEN" "$LS/api/v1/environment/<name>/log" \
 | python3 -c 'import json,sys;d=json.load(sys.stdin);print(d["bootstrap"]);print(d["log"][-2000:])'
# 客户机内细粒度
ssh ubuntu@<guest-ip> 'tail -20 /home/<user>/automation.log; sudo docker ps; df -h /'
```

排除环境侧问题时用 `diagnostics`（`errorClass/envSide/suggestedAction`），业务失败不要归到环境。

## 取证据与报告

```bash
# 证据包（可选，含脱敏 XML、日志索引、就绪事实、诊断）
curl -sk -X POST -H "Authorization: Bearer $TOKEN" "$LS/api/v1/instance/<id>/bundle"

# 业务产物（报告/日志/截图）直接从客户机取
stamp=$(ssh ubuntu@<guest-ip> 'ls -t <产物目录> | head -1')
rsync -a "ubuntu@<guest-ip>:<产物目录>/$stamp.tar" "docs/report/$stamp-<job>/"
rsync -a "ubuntu@<guest-ip>:<产物目录>/$stamp/"{run.md,cases} "docs/report/$stamp-<job>/"
rsync -a "ubuntu@<guest-ip>:/home/<user>/automation.log" "docs/report/$stamp-<job>/"
```

报告至少写：环境名/模板、仓库 HEAD 与版本、镜像 id、起止 UTC、Passed/Failed/Total、失败首条断言、分类、复跑、产物路径。

## 重跑与清理

- 重跑 = `DELETE /api/v1/environment/<name>` 后按“创建环境”重建（postCreate 重新 clone/build/test）。
- 客户机内残留容器/网络按标签清理，不做全局 prune：

```bash
sudo docker ps -aq --filter label=<your-label> | xargs -r sudo docker rm -f
sudo docker network ls -q --filter label=<your-label> | xargs -r sudo docker network rm
```

- 不要动别人的环境、宿主机上的生产容器、平台自身的服务。

## 受限网络下工作（清单）

客户机不总能直连外网。**先探测、再修**，并把修法写进项目 `postCreate`（具体镜像地址因环境而异，不要写进本文件）：

| 症状 | 探测 | 通用处置 |
| --- | --- | --- |
| 容器内解析不了域名 | `docker run --rm <base> getent hosts <host>`；`readlink -f /etc/resolv.conf` | systemd-resolved stub（`127.0.0.53`）被 bind-mount 进容器 → 把 `/etc/resolv.conf` 换成普通文件并写可达 DNS |
| 拉镜像超时/证书错误 | `curl -sS -m 10 -o /dev/null -w '%{http_code}\n' https://registry-1.docker.io/v2/`（`000` = 不通） | 配 `daemon.json` 的 `registry-mirrors`，不要改构建脚本里的镜像名 |
| DNS 被投毒 | `getent ahostsv4 <域名>` 与 `dig +short A @<dns> <域名>` 对比 | 换解析器，或在 `/etc/hosts` 固化真实 IP |
| 包仓库慢/不可达 | `time curl -sI <repo>/...` | 在客户机内派生基础镜像并回贴 tag，保持 Dockerfile/Makefile 不动 |
| 工具链下载限速 | 测 `curl -o /dev/null -w '%{speed_download}'` | 预取到基础镜像，用 PATH 上的包装脚本把该 URL 变成本地拷贝 |
| 浅克隆缺子模块 | `git submodule status` | `git submodule update --init --depth 1` |

具体取值（域名、镜像源、时间线）属于项目定制，写进项目自己的 `.star/PROJECT.md`，本文件不收录。

## 新增一个项目

1. 在项目仓库（或独立自动化仓库）建 `.star/postcreate.sh`，按客户机发行版从 [`templates/postcreate-debian.sh`](templates/postcreate-debian.sh)（Debian/Ubuntu）或 [`templates/postcreate-centos.sh`](templates/postcreate-centos.sh)（CentOS/RHEL）复制，一般不需要改；创建环境时把它的内容作为 `postCreate` 提交。
2. 建 `.star/auto/`（或独立自动化仓库根目录），按阶段放脚本：`10-prepare.sh`、`20-build.sh`、`30-case.sh`、`90-post.sh`（可多个，按文件名排序执行；`chmod +x`）。可从 [`templates/star-auto/`](templates/star-auto/) 复制示例；分离模式在创建环境时用 `project.auto` 引用该仓库。
3. 同目录写 `.star/PROJECT.md`，按 [`templates/PROJECT.md`](templates/PROJECT.md) 记录仓库、模板、auto 脚本与超时预算、产物路径、成功判据、已知坑。两种模式都使用同一套模板，模板脚本本身不需要为分离模式改写。
4. 用本文件的“创建环境”跑一次；确认 `bootstrap.state=done`、控制台有最终摘要、产物已回收。
4. 把这次的时间线、资源占用、踩过的坑写回 `.star/PROJECT.md`，随项目一起提交。
5. **不要**把项目细节写进本文件；通用契约有变化才改本文件。

## 故障排查

先分侧：环境侧（客户机起不来、网络、磁盘）看 `diagnostics` 和实例状态；项目侧（构建、用例）看控制台与 `$LOG`。

| 现象 | 处理 |
| --- | --- |
| 创建返回 422 `project_unreachable` | deploy key 未登记/仓库不可达；先 `POST /environment/preflight` |
| 环境长期 `pending` | 客户机没起来：看 `instance/status`、宿主机 `virsh list`、控制台开头 |
| bootstrap `failed` 但客户机正常 | 项目侧设置/构建失败，看 `$LOG` 与 transcript 末尾；对照项目 `PROJECT.md` 的已知坑 |
| bootstrap 一直 `running`、客户端等到 timeout | 控制台标记与 status.json 都没更新：检查 postCreate 是否卡住；所有长步骤加 `timeout`，失败用 `die` 同时写 `/dev/ttyS0` 与 status.json |
| `source` 字段 | `environment log` 的 `bootstrap` 带 `source`：`console`（控制台标记）或 `status-file`（guest agent 兜底），用于判断状态来自哪条通道 |
| 报告目录是空的 | runner 可能仍在跑或提前退出；`pgrep -af <测试入口>`、`tail $LOG` |
| 磁盘不足 | 看模板 `minDisk` 与产物大小；重建环境或换更大模板 |
| `Temporary failure resolving` | 见“受限网络下工作” |

## 完成标准

- `GET /environment/<name>/log` 的 `bootstrap.state=done`（或明确 failed 且定位到设置失败）；
- transcript 有最终摘要行（项目自定义的 `RESULT`）；
- 业务报告（`run.md`/用例产物/运行日志）已拉回本地并写 `summary.md`；
- 客户机无本环境遗留的测试容器（复跑除外）。
