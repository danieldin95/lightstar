# automation skill 目录

连接 PolarStar 管理面（通常为 10011）时使用 [polarstar-env](polarstar-env/SKILL.md)。
直连 LightStar 节点（通常为 10010）时使用 [automation](SKILL.md)。
各项目的构建和用例脚本由被测仓库的 `.star/` 或独立自动化仓库维护。

## 打包 PolarStar ENV skill

在 LightStar 仓库根目录运行下面的命令，生成 `build/polarstar-env.zip`。

```bash
python3 docs/automation/package_polarstar_env.py
```

运行 `python3 docs/automation/test_polarstar_env.py` 可离线验证解压后的 SDK、示例保护和结果判定。

[打包脚本](package_polarstar_env.py)只收录以下文件。SDK 直接取自当前工作区，
修改 SDK 或 skill 后重新打包即可。

| ZIP 内路径（相对 `polarstar-env/`） | 用途 |
| --- | --- |
| [SKILL.md](polarstar-env/SKILL.md)、[agents/openai.yaml](polarstar-env/agents/openai.yaml) | Codex 入口与操作说明 |
| [references/polarstar.md](polarstar-env/references/polarstar.md) | 项目配置、权限、管理面 API、结果判定和回收 |
| [assets/env.example.json](polarstar-env/assets/env.example.json) | 单成员任务配置样例 |
| [scripts/run_env.py](polarstar-env/scripts/run_env.py) | 只读检查、提交、克隆、跟踪、读取日志 |
| `scripts/lightstar/{__init__,client,errors}.py`、`LICENSE` | [Python SDK](../../python/lightstar/) 源码与许可证 |

将 ZIP 交给另一台机器上的 Codex，解压到 `~/.agents/skills/` 或直接指定解压后的
`SKILL.md`。Python 3.8+ 即可，运行时不用克隆 LightStar、安装 pip 包或携带节点服务令牌。

```bash
python3 -m zipfile -e polarstar-env.zip "$HOME/.agents/skills"
export POLARSTAR_URL=https://polar.example.com:10011
# 通过凭据管理工具向进程注入 LIGHTSTAR_TOKEN
python3 "$HOME/.agents/skills/polarstar-env/scripts/run_env.py" check
```

使用 PolarStar 签发的 [env-automation 权限组](../api-permissions.md)，包含 `catalog:r`
和 `env:rw`。`check` 只读。执行前把示例改成真实任务配置放在项目的 `.star/env.json`，
或指定已有托管 ENV 作为克隆源。不要把 token、私钥、真实任务配置或测试报告放进通用包。

可向 Codex 发送「使用 `$polarstar-env` 按当前项目的 `.star/env.json` 运行一次自动化，
等到用例结束，汇报 ENV 名、任务 ID、各成员结果和到期时间」。

## LightStar 单节点文件

| 路径 | 说明 |
| --- | --- |
| [`SKILL.md`](SKILL.md) | agent 技能本体：鉴权/接口、bootstrap 契约、postCreate 接口规范、监控、证据、清理、故障排查 |
| [`templates/postcreate-debian.sh`](templates/postcreate-debian.sh) | **可选**的 Debian / Ubuntu 自定义 postCreate（apt）；默认留空即可，平台内置 auto runner。仅支持最近 LTS：Ubuntu 22.04/24.04、Debian 12 |
| [`templates/postcreate-centos.sh`](templates/postcreate-centos.sh) | **可选**的 CentOS / RHEL 自定义 postCreate（dnf）；默认留空即可。仅支持最近主线：CentOS Stream 9 / RHEL 9，含 SELinux/firewalld/docker-ce 提示 |
| [`templates/star-auto/`](templates/star-auto/) | `.star/auto/` 阶段脚本示例（prepare/build/case/post），普通项目脚本，不依赖平台变量/文件；可放在项目仓库内，也可放在独立自动化仓库 |
| [`templates/PROJECT.md`](templates/PROJECT.md) | 项目档案模板，复制成 `.star/PROJECT.md` 后记录仓库/模板/命令/超时/产物/坑 |

具体项目的事实写在它自己的 `.star/PROJECT.md` 和 `.star/postcreate.sh` 里，
跟代码一起评审、一起回滚；自动化脚本与项目代码也可以分仓（`project.auto`），
此时它们随自动化仓库一起评审、回滚。

## 职责边界

- **本目录只回答“平台怎么用”**：怎么建环境、怎么读 bootstrap、postCreate 必须满足哪六条契约、失败怎么暴露。它不认识任何技术栈。
- **项目层只回答“这个项目怎么跑”**：仓库、模板、构建/用例命令、超时预算、源与网络特化、产物路径、成功判据、已知坑。
- 判据：换一个被测仓库时，本目录**一个字都不用改**。

## 新增一个项目

1. 建 `.star/auto/`（项目仓库内，或独立自动化仓库里），按阶段放 `10-prepare.sh`、`20-build.sh`、`30-case.sh`、`90-post.sh`（可多个，按文件名排序，无需 `chmod +x`）。创建环境时 **postCreate 留空**，平台会自动扫描这里。独立仓库用创建参数的 `project.auto`（CLI `--auto-url`）引用，脚本仍在项目目录中执行；两种模式共用 [`templates/star-auto/`](templates/star-auto/) 的同一套模板。
2. 只有需要自定义基础依赖/生命周期时，才从 `templates/postcreate-{debian,centos}.sh` 复制 `.star/postcreate.sh`（放项目仓库或独立自动化仓库均可），创建环境时把它的内容作为 postCreate 提交（用户命令优先，平台不再运行内置 runner）。
3. 同目录建 `.star/PROJECT.md`，从 `templates/PROJECT.md` 复制后填写。
4. 按 `SKILL.md`「创建环境」跑一次，确认 `bootstrap.state=done`、控制台有最终摘要、产物已回收。
5. 把时间线、资源占用、踩过的坑写回 `.star/PROJECT.md`。

## 安装单节点 skill

```bash
mkdir -p ~/.agents/skills/automation
cp -R docs/automation/SKILL.md docs/automation/README.md docs/automation/templates \
      ~/.agents/skills/automation/
```
