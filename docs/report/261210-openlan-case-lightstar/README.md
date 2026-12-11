# openlan `make case` 案例证据

本目录是 2026-12-10 用 LightStar 自动化 API 跑 openlan 全量回归的过程留档，
**不是**通用 skill 的一部分。

| 文件 | 说明 |
| --- | --- |
| `first-attempt-log.json` | 首次尝试的 `GET /environment/openlan-case/log` 快照：`stage=post-create state=failed exitCode=1`，失败点在 `make image` 的 dashboard 用例（浅克隆缺子模块） |
| `postcreate.sh` | 首次尝试使用的 postCreate（保留原样：无 `die`，失败只 `say` 后 `exit 1`） |
| `postcreate-openlan-case.sh` | 加固后的可复跑版本：所有长步骤 `timeout`，失败走 `die` 直接写 `/dev/ttyS0` 标记 |
| `PROJECT-openlan.md` | 项目定制档案：仓库/模板/命令/超时/网络特化/时间线/踩坑 |

通用部分（平台契约与 postCreate 骨架）在 [`docs/automation/`](../../automation/README.md)，
那里不含任何具体项目信息。
