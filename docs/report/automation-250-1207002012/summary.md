# LightStar automation E2E suite on 250 — 2026-12-07

- **代码**：产品提交 `c0b70361`（在此之上为 `c0197078`）；测试套件提交 `a9fb58b8`
- **被测镜像**：`lightstar:1.0.0-c0b70361-autotest-r3`
  （`sha256:144621471a6a632f9edd14b978acc6a36449a35bacfc1cc7a15936dc81b70e33`，built 2026-12-06T16:05:37Z）
- **环境**：250 `k8s-3`，Ubuntu 24.04.4 LTS / kernel 6.8.0-138-generic，
  12 vCPU / 15 GiB / 93 GiB free，Docker 29.1.3，libvirt 10.0.0（`lightstar-libvirtd` 容器），
  LightStar 容器 host network，配置/数据/Cert 卷与旧部署一致
- **URL**：`https://127.0.0.1:10010`（250 本机），用户 `ciadmin`（admin）
- **被测版本自证**：`/api/health` = `{"status":"ok","version":"1.0.0","commit":"c0b70361"}`；
  `/api/v1/health` libvirt.ok=true

## 测试夹具

| 夹具 | 值 |
| --- | --- |
| 云镜像 | `datastore@01:images/debian-12-genericcloud-amd64.qcow2`（sha256 `7830dc49…f2008`，Debian 12 genericcloud，含 cloud-init+sshd，无 guest agent） |
| 网络 | container libvirtd 网络 `lightstar-autotest`：bridge `virbr3`，192.168.240.0/24，NAT + DHCP .10–.200，autostart/persistent（`internal`/`physnet1` 未改动） |
| Git | `lightstar-gitfixture.service` → `git://192.168.240.1/lightstar-repo.git`（2 commits，`d9eeae3`/`b9da83f`，宿主与客户机均可达） |
| CLI | `/root/lightstar-autotest/build/startctl`（与镜像同源） |
| 模板 | 由套件创建：`osFamily=linux`（virtio NIC）、`BRIDGE=virbr3`、`CLOUD_USER=debian` |

> 重要前提：客户机 family 必须为 `linux`。domain builder 对其它 family 强制
> rtl8139 NIC，而 Debian cloud 内核没有该驱动，客户机将永远不就绪。

## 结果（250，登录态实测）

| 运行 | 命令 | 结果 |
| --- | --- | --- |
| full #3 | `LIGHTSTAR_VERIFY_CLONE=1 tests/automation.sh --report report-full3` | **354 passed / 0 failed / 7 skipped**（exit 0） |
| full #4（连续复跑） | 同上 → `report-full4` | **354 passed / 0 failed / 7 skipped**（exit 0） |
| skip-boot | `tests/automation.sh --skip-boot --report report-skipboot` | **316 passed / 0 failed / 15 skipped**（exit 0） |

模块通过数（full #4）：

```
health      pass=28  fail=0  skip=1
catalog     pass=56  fail=0  skip=0
token       pass=32  fail=0  skip=0
instance    pass=72  fail=0  skip=0
ssh         pass=47  fail=0  skip=0
environment pass=53  fail=0  skip=0
cli         pass=66  fail=0  skip=0
gaps        pass=0   fail=0  skip=6
```

7 个 SKIP 全部是"设计中有、v0.9 未实现"的显式缺口，而不是失败：
TTL/renew、janitor GC、forensics、`/metrics`、按 label 批量删除、live snapshot
（分别实测 404/404/404/404/405/404）；另 1 个是未认证 `/api/v1` 路由被 HTTP
中间件以纯文本 401 短路、未走 v1 错误信封的已知产品边界。

关键端到端证据（run.log）：

```
PASS authenticated WebSSH asset /static/sshy/index.html is served
PASS anonymous WebSSH page is rejected (401)
PASS idempotent replay returns the first result
PASS guest becomes SSH-ready (ip 192.168.240.197)
PASS SSH login with the cloud-init key works (hostname matches)
PASS events stream replays instance.created
PASS batch task completes
PASS mapped port accepts a real TCP connection
PASS environment guest is SSH-ready (ip 192.168.240.146)
PASS project is cloned inside the environment guest (git log works)
```

即真实覆盖了：cloud-init 注 SSH key → 就绪（约 15–20s）→ 宿主用生成的
密钥 SSH 登录并校验 hostname → 端口映射 127.0.0.1:9000–9999 真实 TCP 可达 →
环境客户机内 `cloud-init status --wait` 后项目已 clone 并 `git log` 成功。

## 覆盖范围

入口 `tests/automation.sh` + `tests/scenarios/automation/*.sh`，共 8 个模块、
约 2000 行、360+ 断言，覆盖 `pkg/http/api` 中 v1 相关的全部 35 条路由与
`startctl` 的全部自动化子命令（token/image/template/health/task/guest
wait+ssh+address+portmap/secret/environment），并覆盖 Dashboard Automation
静态资源与 WebSSH 资源。完整矩阵见 `tests/README.md` 的 "Coverage matrix"：

| 设计能力 | 模块 |
| --- | --- |
| M1 契约/Token/health/错误码 | `health`、`token`、`gaps` |
| M2 labels/按名/幂等/批量/task/事件 | `instance` |
| M3 镜像/模板/clone/interfaces | `catalog` |
| M4 cloud-init/guest agent/status/ready | `instance` |
| M5 SSH bundle/端口映射/WebSSH | `instance`、`ssh` |
| M6 任务与 SSE | `instance` |
| M15 项目环境 | `environment`、`cli` |
| M16 deploy key/Secret | `environment`、`cli` |
| Dashboard/startctl 透传 | `health`、`cli` |
| v0.9 未实现项（显式 SKIP） | `gaps` |

## 本轮发现并修复的产品缺陷

1. **`virsh net-dhcp-leases` 解析错位**（`pkg/network/network.go`，提交 `c0b70361`）：
   libvirt 把 Expiry Time 渲染成两个空格分隔的 token（`2026-12-06 16:58:12`），
   旧解析按固定列偏移，导致 MAC=时间、IP=`ipv4`、hostname=IP。无 qemu-guest-agent
   的客户机因此永远拿不到 IP、`ready=false`。改为在行内定位 MAC 后再解析
   protocol/address/hostname（兼容单 token expiry、缺失 client id、ipv6、`-`
   hostname、畸形行），并新增 `pkg/network/network_test.go` 3 个用例。
2. **测试侧修正**：WebSSH 资源在 `/static/sshy` 下受认证保护（匿名 401），套件改为
   登录态探测并新增"匿名访问被拒"断言；模板 family 固定为 `linux`；环境克隆校验
   改为等待 `cloud-init status --wait` 后再验 `git log`（避免 apt 安装 git 的竞态）。

## 清理与现场

- 套件清理仅删除自己创建的 `lt-*` 资源（端口映射 → 环境 → Secret → 客户机 →
  模板 → 镜像 → Token 逆序），`--keep` 可保留；`/root/lightstar-autotest/report-full4/summary.txt`
  中 `failed=0`。
- 250 上无套件遗留：`virsh list --all` 仅剩既有的 `ee`/`xx`；无 lt-* 模板/镜像/
  环境/Secret/端口映射；git daemon、云镜像、virbr3 网络、ciadmin、r3 部署保留。
- 回滚见 `/opt/lightstar/ROLLBACK-autotest-r3.txt`（旧 r7 镜像与
  `container-before-autotest-*.json` 均在）。

## 复现

```bash
# 在 250 上（fixtures 见 /root/lightstar-autotest/.env.250）
cd /root/lightstar-autotest
set -a && . ./.env.250 && set +a
export LIGHTSTAR_TEST_OS_FAMILY=linux LIGHTSTAR_VERIFY_CLONE=1
tests/automation.sh --report /root/lightstar-autotest/report-full
```

产物：本目录 `summary.txt`、`modules.txt`、`run.log`（full #4 完整日志）、
`skipboot-summary.txt`、`skipboot-run.log`、`evidence.txt`（health/镜像/网络/
清理检查）。
