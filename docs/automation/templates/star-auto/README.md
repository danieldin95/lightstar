# `.star/auto/` 示例

复制到被测项目仓库的 `.star/auto/`，按项目改命令后提交：

```bash
mkdir -p <repo>/.star/auto
cp -R docs/automation/templates/star-auto/. <repo>/.star/auto/
chmod +x <repo>/.star/auto/*.sh
```

每个脚本都是**项目自己的普通脚本**：平台只负责工作目录、超时和输出收集，
不向脚本注入平台变量，也不要求脚本写平台文件。阶段由文件名决定
（`<NN>-<stage>.sh`，`stage ∈ prepare|build|case|post`），退出码表达该阶段结果：

- `prepare`/`build` 非 0 → 环境 failed；
- `case` 非 0 → 业务失败，环境保持 ready；
- `post` 非 0 → 只记告警。

详细报告（run.md、junit、tar 等）由项目自己写到它习惯的位置，回收时从客户机取。
