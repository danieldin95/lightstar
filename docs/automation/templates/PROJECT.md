# <项目> 自动化档案

> 模板：复制到项目仓库或独立自动化仓库的 `.star/PROJECT.md` 后逐项填写（平台不读取档案，位置只影响随哪个仓库评审）。
> 只写**项目相关**的事实；平台契约（接口、bootstrap 语义、postCreate 六条要求）见
> [../SKILL.md](../SKILL.md)，不要在这里重复。

## 1. 标识

| 项 | 值 |
| --- | --- |
| 项目 / 仓库 | `git@github.com:<org>/<repo>.git` |
| 自动化仓库（可选） | `<git@github.com:<org>/<star-auto>.git，留空表示脚本在项目仓库 .star/auto/>` |
| 自动化脚本目录 | `<.star/auto/ 或仓库根目录>` |
| 自动化仓库 deploy key | `<独立 secret 名；留空表示沿用项目 deploy key>` |
| 默认 ref | `master`（留空 = 默认分支） |
| 环境名 | `<env-name>` |
| 模板 | `<template>`：`<N>C / <N>GiB / <N>GiB / <user> / <network>` |
| 客户机发行版 | `<distro + 版本>`，只允许最近的 LTS/主线：`Ubuntu 22.04 / 24.04 LTS`、`Debian 12`、`CentOS Stream 9 / RHEL 9`；与该模板的镜像一致，postCreate 按它选 debian/centos 模板 |
| deploy key | `<secret 名>`（只读 Deploy Key） |
| Token | `<token 名>`（scope：`<scopes>`，过期：`<日期>`；明文不入库） |

## 2. 入口命令

| 阶段 | 命令 | 超时预算 |
| --- | --- | --- |
| 依赖安装 | `<命令>` | `<秒>` |
| 构建 | `<命令>` | `<秒>` |
| 用例 | `<命令>` / 用例范围：`<全量或子集>` | `<秒>` |

版本来源：`<如 dist/version.sh、git describe、VERSION 文件>`。

## 3. postCreate 与 auto 脚本

- 模式：`<默认（postCreate 留空，平台扫描项目或自动化仓库的 .star/auto/） / 自定义命令>`。
- 自定义时：`<仓库内 .star/postcreate.sh>`，基线来自 `docs/automation/templates/postcreate-debian.sh`（Debian/Ubuntu）或 `postcreate-centos.sh`（CentOS/RHEL）；与基线的差异：`<无 / 列出>`。
- 项目阶段脚本（`.star/auto/` 或 `project.auto` 指向的自动化仓库，`<NN>-<stage>.sh`，按文件名排序执行）：

| 文件 | 阶段 | 命令 | 超时（秒） |
| --- | --- | --- | --- |
| `10-prepare.sh` | prepare | `<命令>` | `1800` |
| `20-build.sh` | build | `<命令>` | `3600` |
| `30-case.sh` | case | `<命令>` | `14400` |
| `90-post.sh` | post | `<命令>` | `600` |

业务结果：`<case 脚本退出码>`；详细报告：`<项目自己的报告路径，如 tests/reports/<stamp>>`。

## 4. 网络与环境特化

只在**实测确认**后填写；未确认的保持“无”。

| 症状 | 本环境处置 |
| --- | --- |
| 容器内 DNS | `<如 /etc/resolv.conf 写 <dns>；否则写“无”>` |
| 镜像仓库 | `<如 daemon.json registry-mirrors；否则写“无”>` |
| 包仓库 | `<如派生基础镜像；否则写“无”>` |
| 工具链下载 | `<如预置 /opt 缓存；否则写“无”>` |
| 子模块 | `<如 git submodule update --init --depth 1；否则写“无”>` |

## 5. 产物与成功判据

| 项 | 值 |
| --- | --- |
| 日志 | `<客户机内绝对路径>` |
| 报告目录 | `<客户机内绝对路径>`，打包 `<xxx.tar>` |
| 控制台摘要行 | `<如 <JOB>_RESULT rc=...>` |
| 就绪判据 | `bootstrap.state=done` 且摘要行出现且 `rc=0` |

## 6. 时间线（实测，单次全量）

| 阶段 | 耗时 |
| --- | --- |
| 建机 | `<分钟>` |
| 依赖 | `<分钟>` |
| 构建 | `<分钟>` |
| 用例 | `<小时>` |
| 合计 | `<小时>` |

## 7. 已知坑

| 现象 | 原因 | 处置 |
| --- | --- | --- |
| `<现象>` | `<原因>` | `<处置，注明是否已写进 postCreate>` |

## 8. 维护

- 维护者：`<name>`
- 最后验证：`<UTC 日期>`，LightStar `<版本>`，仓库 HEAD `<短 sha>`
- 复跑：删环境后按 SKILL.md「创建环境」重建；只改用例范围时不必改 postCreate。
