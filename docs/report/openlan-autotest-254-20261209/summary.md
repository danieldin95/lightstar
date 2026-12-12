# OpenLAN 自动化测试（LightStar Automation @ 100.100.5.254）

- **执行时间**：2026-12-09 22:53–23:02 CST（14:53–15:02 UTC）
- **平台**：`100.100.5.254`（https://100.100.5.254:10010）上的 LightStar 1.0.0（commit `b844a57-dirty`）
- **被测项目**：`git@github.com:luscis/openlan.git`，master `65c7f3bd`（2026-12-09 20:30:17 +0800，2984 个受版本控制文件）
- **结论**：**通过** —— `make test`（项目 CI 单元测试套件，Go 1.24 race detector）
  33/33 包通过，**1866 passed / 0 failed / 3 skipped**，bootstrap `stage=post-create state=done rc=0`。

> 约束遵循：全程未 SSH 登录 `100.100.5.254` 宿主机；控制面只用 Automation REST API（token 认证），
> 测试跑在 Automation 创建的项目环境客户机内。客户机 `192.168.236.140` 的 SSH 是 Automation
> 环境自身的接入方式（`environment/ssh` 返回的直达地址），不是 254 宿主机。

## 1. 使用的 Automation 能力

LightStar Automation Center 的 **Project Environments（项目环境）**：

1. **Guest Template**：`openlan-4c8g`（4 vCPU / 8192 MiB，镜像 `jammy`，`osFamily=linux`，
   初始用户 `ubuntu`，NIC `virbr0`/virtio，`minDisk=20GiB`）。
2. **Deploy Key**：复用已有 secret **`go`**（`ssh_deploy_key`，指纹
   `SHA256:74kAha1aQdedZuu49hxgbLbDxYEdENb7gSWsVEHgHSU`）作为仓库只读凭据。
3. **Project Environment**：`openlan-autotest`
   - project：`git@github.com:luscis/openlan.git`，path `/home/ubuntu/openlan`
   - auth：`ssh_deploy_key` → `secretRef=go`
   - SSH 登录公钥：`~/.ssh/id_rsa.pub`（`daniel-pc@easystack.cn`）
   - `postCreate`：见 [postcreate.sh](postcreate.sh)（安装构建工具 + Go 1.24.12 + 跑 `make test`）

创建前用 `POST /api/v1/environment/preflight` 校验过仓库可达（返回 `{"ok":true}`），
因此不会先启动一台白跑的客户机。环境创建同步完成（HTTP 201，约 10 s），
cloud-init 在客户机内完成 clone + post-create。

等价的 CLI（本机/任意可访问 254 的位置）：

```bash
export LS=https://100.100.5.254:10010
export TOKEN=lst_...          # 本次使用的 admin/CI token（scopes: instance/template/image/secret rw）
startctl --url "$LS" --token "$TOKEN" template create openlan-4c8g \
  --image jammy --os-family linux --user ubuntu --cpu 4 --mem 8192 --min-disk 20GiB \
  --network virbr0
startctl --url "$LS" --token "$TOKEN" environment create openlan-autotest \
  --template openlan-4c8g --project-url git@github.com:luscis/openlan.git \
  --secret go --path /home/ubuntu/openlan \
  --ssh-key ~/.ssh/id_rsa.pub --post-create "$(cat postcreate.sh)"
startctl --url "$LS" --token "$TOKEN" environment log openlan-autotest --follow
```

## 2. 测试环境（Automation 客户机）

| 项 | 值 |
| --- | --- |
| 环境 / 客户机 | `openlan-autotest` / uuid `42671052-ec1f-4b47-9f28-5269aee42356` |
| 资源 | **4 vCPU / 8192 MiB**（环境记录 `resources.cpu=4, mem=8192`；客户机 `nproc=4`，MemTotal 7937 MiB） |
| 系统 | Ubuntu 22.04.5 LTS，kernel 5.15.0-161-generic，root 盘 20 GiB（用 2.9 GiB） |
| 网络 | virbr0 NAT，`192.168.236.140`，自动化 `environment/ssh` 报告 `ready=true` |
| 工具链 | Go 1.24.12（/usr/local/go），gcc 11.4.0，GNU make，git 2.34 |
| 仓库 | `/home/ubuntu/openlan`，`origin=git@github.com:luscis/openlan.git`，HEAD `65c7f3bd` |

## 3. 执行内容（post-create 自动完成）

客户机首次启动时 cloud-init 用 deploy key 完成 `git clone --depth 1`，随后以初始用户 `ubuntu`
在仓库目录执行 post-create：

1. 网络探测：`github=200`、`go.dev=200`；
2. `apt-get update` + 安装 `build-essential make curl ca-certificates lsb-release`（rc=0）；
3. 安装 Go `1.24.12`（go.dev 官方包，rc=0）；
4. `sudo make test`（root 权限，项目 CI 目标）：

```
version_test: all checks passed
pause_test:   all checks passed
skip Dashboard tests: node not found        # Makefile 设计：无 node 时跳过 Dashboard 前端测试
go test -race -v -mod=vendor ./pkg/... ./cmd/...
```

> 测试套件按项目约定以 root 运行（与 `make image` 在 openbui 构建容器内的运行方式一致），
> 因此 TAP/TUN/netlink 等需要 `CAP_NET_ADMIN` 的用例会真正执行而不是跳过。

## 4. 结果

| 指标 | 值 |
| --- | --- |
| `make test` 退出码 | **0** |
| 执行用例（含子测试，`=== RUN`） | 2953 |
| 顶层用例 | 1869 = **1866 passed / 0 failed / 3 skipped** |
| 子测试通过 | 1078（0 failed） |
| Go 包 | **33 ok / 0 FAIL** |
| `go test` 墙钟 | 14:59:15Z → 15:01:54Z（**2m39s**） |
| 环境创建 → bootstrap 完成 | 14:53:43Z → 15:01:55Z（**8m12s**） |
| bootstrap 状态 | `stage=post-create state=done rc=0` |

3 个 SKIP 均为设计内条件跳过，不是失败：

| 用例 | 原因（源码条件） |
| --- | --- |
| `TestMaxClient4096` | 显式 opt-in 负载测试，需 `OPENLAN_LOADTEST=1`（`pkg/libsock/capacity_test.go:22`） |
| `TestERuleOprNotSupport` | 只测非 Linux 分支；`runtime.GOOS=="linux"` 时跳过（`pkg/network/etables_test.go:81`） |
| `TestIPSetCreateDestroy` | 客户机未安装 `ipset` 工具，`ipset create` 不可用时跳过（`pkg/network/ipset_test.go:9`） |

## 5. 关键证据（本目录）

| 文件 | 说明 |
| --- | --- |
| [environment.json](environment.json) | 环境记录：模板、4C/8G、项目 URL、deploy key `go`、guest uuid |
| [environment-create-request.json](environment-create-request.json) | 创建环境的实际请求体 |
| [environment-log.json](environment-log.json) | `GET /environment/openlan-autotest/log`：bootstrap `done rc=0` + 完整 transcript |
| [bootstrap.log](bootstrap.log) | 客户机 `/var/log/lightstar-bootstrap.log` 原件 |
| [openlan-test.log](openlan-test.log) | 客户机 `/home/ubuntu/openlan-test.log` 完整 `make test` 输出（588 KB） |
| [guest-facts.txt](guest-facts.txt) | 客户机事实：os/kernel/nproc/mem/disk/go/git/HEAD |
| [environment-ssh.json](environment-ssh.json) | Automation 返回的 SSH 接入信息（ready、IP、WebSSH） |
| [postcreate.sh](postcreate.sh) | 环境里实际执行的 post-create 脚本 |
| [template.json](template.json) / [images.json](images.json) / [secrets.json](secrets.json) | 254 上的模板、镜像、secret 清单 |
| [../openlan-autotest-254-20261209/](.) | 本报告目录 |

关键 transcript 片段（`environment-log.json`）：

```
---- counts ----
run=2953 pass=1866 fail=0 skip=3 pkgs_ok=33 pkgs_fail=0
OPENLAN_TEST_RESULT rc=0
== lightstar-bootstrap stage=post-create state=done rc=0 at=2026-12-09T15:01:55Z
== lightstar-bootstrap end 2026-12-09T15:01:55Z
```

## 6. 现场、清理与复现

- 现场**保留**：254 上的模板 `openlan-4c8g` 与项目环境 `openlan-autotest`（客户机
  `192.168.236.140`，`ready=true`）未删除，方便复查；同一 deploy key `go` 未改动。
- 清理（二选一）：

```bash
startctl --url https://100.100.5.254:10010 --token "$TOKEN" environment delete openlan-autotest
startctl --url https://100.100.5.254:10010 --token "$TOKEN" template delete openlan-4c8g
```

- 复现：用本目录 [postcreate.sh](postcreate.sh) 作为 `--post-create`，重新创建同名环境即可
  （`environment create` 会重新 clone 并重跑测试）；查看进度：

```bash
curl -sk -H "Authorization: Bearer $TOKEN" \
  https://100.100.5.254:10010/api/v1/environment/openlan-autotest/log
```

## 7. 范围说明

本次完成的是项目 **CI 门禁测试** `make test`（`version-test` + `pause-test` + `go test -race` 全量
单元测试），即 `make build` 在构建前强制执行的那套自动化测试。
Docker 场景回归 `make case`（`tests/start.sh -j 3 --report`，141 个场景，需要 Linux+root+Docker
以及 `make image` 预构建的 `luscis/openlan:*.amd64.deb` 镜像、openbui 构建容器）不在本次范围内；
如需要，可在同一 Automation 环境内安装 Docker、先 `make builder && make image` 再跑 `make case`。
