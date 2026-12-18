# `.star/auto/` 示例

复制到被测项目仓库的 `.star/auto/`，按项目改命令后提交：

```bash
mkdir -p <repo>/.star/auto
cp -R docs/automation/templates/star-auto/. <repo>/.star/auto/
chmod +x <repo>/.star/auto/*.sh
```

也可以把 `.star/auto/` 放进独立的自动化仓库（创建环境时用 `project.auto` / CLI `--auto-url` 引用）。
此时脚本文件可以放在仓库根目录，或保留 `.star/auto/` 目录；脚本的工作目录仍然是项目仓库。
两种模式使用同一套模板文件，不需要改写阶段脚本；平台负责把 `AUTO` 指向实际脚本目录。

每个脚本都是**项目自己的普通脚本**：平台只负责工作目录、超时和输出收集，
不向脚本注入平台变量，也不要求脚本写平台文件。阶段由文件名决定
（`<NN>-<stage>.sh`，`stage ∈ prepare|build|case|post`），退出码表达该阶段结果：

- `prepare`/`build` 非 0 → 环境 failed；
- `case` 非 0 → 业务失败，环境保持 ready；
- `post` 非 0 → 只记告警。

详细报告（run.md、junit、tar 等）由项目自己写到它习惯的位置，回收时从客户机取。

默认 runner 在 `case` 阶段结束、`post` 收尾执行后，会调用已安装并认证的 Codex 复核
引导/测试日志，并把 AI 验证报告写到 `.star/ai-report.md`（结论为 `AGREE`、
`DISAGREE` 或 `UNCONFIRMED`；测试失败时先列出失败 case 清单，再逐个 case 说明直接
原因、根因判断和排查/修复建议）。Codex 以最高权限运行，但 prompt 禁止修改源码、测试和
产物；`LIGHTSTAR_ANALYZE=0` 可关闭，分析失败不影响用例结果。
