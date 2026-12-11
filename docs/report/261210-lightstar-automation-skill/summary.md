# LightStar 自动化 skill 与 openlan make case 验证

- 时间：2026-12-10（UTC）
- LightStar：https://100.100.5.254:10010（v2.0.1，commit 5a78ef6）
- Token：`ci-case`（admin scope，到期 2027-01-09；明文不入库）
- 模板：`openlan-4c8g`（4 vCPU / 8 GiB / 20 GiB / ubuntu / virbr0）
- 仓库：`git@github.com:luscis/openlan.git`（HEAD `e52c8ce`，`dist/version.sh` = `latest`）
- 客户机：`openlan-case` → 192.168.236.133（运行中）

## 交付物

通用 skill（未安装到 `~/.agents/skills`，见下）：目录已按“通用契约 / 项目定制”分层调整。

- `docs/automation/SKILL.md` — 与项目无关的平台契约：token/资源准备 → environment 创建 → bootstrap 契约 → postCreate 接口规范 → 监控 → 证据/报告 → 受限网络清单 → 故障排查
- `docs/automation/templates/{postcreate.sh,PROJECT.md}` — 新项目复制用的骨架

openlan 的项目定制不再放在 skill 目录里，随案例证据留在 `docs/report/261210-openlan-case-lightstar/`：
`postcreate-openlan-case.sh`（可运行脚本）与 `PROJECT-openlan.md`（仓库/模板/命令/时间线/踩坑）。

安装（需在工作区外写文件，本次沙箱拒绝；由用户执行或授权）：

```bash
mkdir -p ~/.agents/skills/automation
cp -R docs/automation/SKILL.md docs/automation/README.md docs/automation/templates \
      ~/.agents/skills/automation/
```

## 已验证（本环境实测）

| 步骤 | 结果 |
|---|---|
| 环境创建（`POST /environment?async=true`） | 201，guest 192.168.236.133 启动 |
| bootstrap clone（deploy key `go`） | 通过，HEAD `e52c8ce` |
| Docker 安装（docker.io 29.1.3 + buildx 0.30.1） | 通过 |
| builder `openbui`（Go 1.24.12） | 通过（Go 从 aliyun 镜像注入） |
| `make image`（`go test -race` + snort deb + buildx） | 通过，`luscis/openlan:latest.amd64.deb`（215MB，id `a907b86bd9ed`） |
| 冒烟场景 `access_success`（`-j 1 --report`） | **PASS**，136.7s；`Summary: 1 passed, 0 failed, 1 total` |

冒烟证据：`smoke-261210-085001/261210-085001/{run.md,run.html,cases/}`，构建日志 `img.log`。

## 已知问题与修复（均已写入 skill 的 postCreate）

1. **容器内 DNS 失败**：jammy 的 `/etc/resolv.conf` 是 systemd-resolved stub（127.0.0.53），被 `make builder` bind-mount 进容器后不可解析 → 改为普通文件（100.100.5.254 / 114.114.114.114）。
2. **Docker Hub 直连不可用**：DHCP DNS 对 `registry-1.docker.io` 投毒且 TLS 被重置 → daemon.json 配 daocloud/1ms/1panel 镜像。
3. **deb.debian.org 慢**：用 `mirrors.aliyun.com` 派生 `debian:bookworm(-slim)` 并回贴 tag。
4. **go.dev 限速（~30 KB/s）**：从 `mirrors.aliyun.com/golang` 预取 pin 的 Go 版本放进基础镜像 `/opt`，并用 `/usr/local/bin/wget` 包装器把该 URL 变成本地拷贝。
5. **浅克隆缺子模块**：`git submodule update --init --depth 1`（`dist/cert`，否则 dashboard 测试 `ceci-tls-cert.cjs` 失败、`make image` 中断）。

## 环境当前状态与下一步

- `openlan-case` 是**第二次**创建的实例，其 postCreate 是修复前版本：在 `make image` 的 dashboard 测试处中断（子模块缺失），bootstrap transcript 停在 running/failed；客户机本身健康，后续用修复后的流程手工补完并跑通冒烟。
- 要得到一次干净的全自动全量回归：删除该环境后，用 skill 的 `postCreate` 重建（`DELETE /api/v1/environment/openlan-case` + 重新 POST），预计 Docker 5–10 min、builder 60–90 min、镜像 20–40 min、`make case` 2.5–4 h。
- 首次尝试的失败日志留档：`docs/report/261210-openlan-case-lightstar/first-attempt-log.json`。

## 追加：失败可见性实测（2026-12-10 09:10–09:18）

- 探针 `probe-fail`（postCreate 3s 后 `exit 3`）：`stage=post-create state=failed rc=1`，API 在失败后数秒内返回 failed。
- 探针 `probe-long`（sleep 240s 后 `exit 3`）：失败时间 09:17:02，09:18:12 查询已是 `failed`，说明平台对"标记出现"的失败检测是及时的。
- 结论：长跑那次的 `setup failed: make image rc=2` 之后 postCreate 没有返回/没有写出 failed 标记（stdout tee 写串口被阻塞），平台只能显示 `running`，客户端就一直等到自己的 timeout。
- 加固（`docs/report/261210-openlan-case-lightstar/postcreate-openlan-case.sh`）：所有长步骤加 `timeout`；失败走 `die`，直接把 `state=failed` 标记写 `/dev/ttyS0`（`timeout 5` 兜底）后立即退出，避免再出现"失败但等到 timeout"。
