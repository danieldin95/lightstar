# openlan 自动化档案

> openlan `make case` 案例的项目定制记录（历史证据，不属于通用 skill）。
> 平台契约见 [docs/automation/SKILL.md](../../automation/SKILL.md)，
> 可运行脚本是同目录的 [`postcreate-openlan-case.sh`](postcreate-openlan-case.sh)。
> 新项目按 [docs/automation/templates/PROJECT.md](../../automation/templates/PROJECT.md) 另写，不要照抄本文。

## 1. 标识

| 项 | 值 |
| --- | --- |
| 项目 / 仓库 | `git@github.com:luscis/openlan.git` |
| 默认 ref | 默认分支（留空） |
| 环境名 | `openlan-case` |
| 模板 | `openlan-4c8g`：4 vCPU / 8 GiB / 20 GiB / `ubuntu` / `virbr0` |
| 客户机发行版 | Ubuntu 22.04 LTS（`jammy`，模板镜像决定） |
| deploy key | `go`（只读 Deploy Key） |
| Token | `ci-case`（admin scope，有效期 30 天；明文不入库） |

## 2. 入口命令

| 阶段 | 命令 | 超时预算 |
| --- | --- | --- |
| 依赖安装 | `apt-get install docker.io docker-buildx make git curl ca-certificates iperf3 iproute2 iptables` | 1800s |
| 构建 builder | `make builder`（产出容器 `openbui`，带 `go version` 健康检查与一次重试） | 7200s |
| 构建镜像 | `make image`（内含 `go test -race`、snort deb、buildx） | 5400s |
| 用例 | `OPENLAN_TEST_WAIT=1800 make case`（= `tests/start.sh -j 3 --report`） | 18000s |

版本来源：`bash dist/version.sh`（HEAD 有 tag 用 tag，否则 `latest`）。
关键点：`tests/start.sh` 只消费 `luscis/openlan:<version>.amd64.deb`，**不会自己构建**，所以 `make image` 必须先跑。

## 3. postCreate 与基线的差异

基线：[`docs/automation/templates/postcreate-debian.sh`](../../automation/templates/postcreate-debian.sh)（openlan 构建在 Debian/Ubuntu 上）。openlan 额外做了：

1. 修 `/etc/hosts` 的本机名条目，消掉 `sudo: unable to resolve host` 噪音。
2. 把 `/etc/resolv.conf` 从 systemd-resolved stub 换成普通文件（容器 bind-mount 后要能解析）。
3. 写 `/etc/docker/daemon.json` 的 `registry-mirrors`。
4. 用 `mirrors.aliyun.com` 派生 `debian:bookworm` / `debian:bookworm-slim` 并回贴 tag。
5. 预取 Makefile pin 的 Go 版本放进基础镜像 `/opt`，用 `/usr/local/bin/wget` 包装器把 go.dev 的 URL 变成本地拷贝。
6. `git submodule update --init --depth 1`（浅克隆不带子模块）。
7. `make case` 用 `sudo env HOME=/root PATH=...` 调用，避免 login shell 的 PATH 差异。

## 4. 网络与环境特化（100.100.5.x 客户机网络实测）

| 症状 | 本环境处置 |
| --- | --- |
| 容器内 DNS | `/etc/resolv.conf` 写 `nameserver 100.100.5.254` + `nameserver 114.114.114.114` |
| 镜像仓库 | DHCP DNS 把 `registry-1.docker.io` 投毒且 TLS 被重置；`daemon.json` 配 `docker.m.daocloud.io`、`docker.1ms.run`、`docker.1panel.live` |
| 包仓库 | `deb.debian.org` 慢；派生镜像时把 `deb.debian.org` 换成 `mirrors.aliyun.com` |
| 工具链下载 | `go.dev` 限速约 30 KB/s；从 `mirrors.aliyun.com/golang` 预取 |
| 子模块 | `dist/cert` 缺失会让 dashboard 用例 `ceci-tls-cert.cjs` 失败、`make image` 中断 |

## 5. 产物与成功判据

| 项 | 值 |
| --- | --- |
| 日志 | `/home/ubuntu/openlan-case.log` |
| 报告目录 | `/home/ubuntu/openlan/tests/reports/<stamp>/{run.md,run.html,cases}`，打包 `<stamp>.tar` |
| 控制台摘要行 | `OPENLAN_CASE_RESULT rc=<0|非0>`，前面有 `Passed/Failed/Total` 与失败场景 tail |
| 就绪判据 | `bootstrap.state=done` + `OPENLAN_CASE_RESULT` 出现 + `rc=0` |

## 6. 时间线（4C/8G，受限出口，单次全量）

| 阶段 | 耗时 |
| --- | --- |
| 建机 + clone | 1–2 min |
| Docker 安装 | 5–10 min |
| `make builder` | 60–90 min |
| `make image` | 20–40 min |
| `make case`（全量，`-j 3`） | 2.5–4 h |
| 合计 | 4–6 h |

## 7. 已验证记录

| 项 | 结果 |
| --- | --- |
| 环境创建（`POST /environment?async=true`） | 201，客户机启动 |
| bootstrap clone（deploy key `go`） | 通过 |
| Docker | docker.io 29.1.3 + buildx 0.30.1 |
| builder | `openbui`，Go 1.24.12（从 aliyun 镜像注入） |
| `make image` | 通过，`luscis/openlan:latest.amd64.deb`（215 MB，id `a907b86bd9ed`） |
| 冒烟 `access_success`（`-j 1 --report`） | **PASS**，136.7 s，`Summary: 1 passed, 0 failed, 1 total` |

## 8. 已知坑

| 现象 | 原因 | 处置 |
| --- | --- | --- |
| 容器内 `Temporary failure resolving` | systemd-resolved stub 被 bind-mount | 换普通 `/etc/resolv.conf`（已进 postCreate） |
| `docker pull` 超时/证书错误 | DNS 投毒 + TLS 重置 | `registry-mirrors`（已进 postCreate） |
| 构建卡在下载 Go | go.dev 限速 | 预置 `/opt` 缓存 + wget 包装（已进 postCreate） |
| dashboard 用例 TLS 证书缺失 | 浅克隆无子模块 | `git submodule update --init --depth 1`（已进 postCreate） |
| bootstrap 一直 `running`、客户端 timeout | 失败时 stdout tee 阻塞、标记没写出去 | 所有长步骤 `timeout`，失败 `die` 直写 `/dev/ttyS0`（已进 postCreate） |
| 20 GiB 磁盘打满 | `make case` 残留容器/镜像 | 重建环境或换更大 `minDisk` 模板 |

## 9. 维护

- 最后验证：2026-12-10（UTC），LightStar v2.0.1（commit `5a78ef6`），仓库 HEAD `e52c8ce`
- 复跑：`DELETE /api/v1/environment/openlan-case` 后按 SKILL.md「创建环境」重建；
  只缩用例范围时改 `OPENLAN_TEST_*` 环境变量或 `tests/start.sh` 参数，不必改 postCreate。
