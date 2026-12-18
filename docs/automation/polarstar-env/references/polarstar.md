# 项目配置与 PolarStar API

## 定义一次任务

`.star/env.json` 是随包脚本的默认输入文件，路径相对于执行目录。可以给 `run` 传任意
JSON 文件路径。平台只接收请求体，客户机从 Git 获取代码，未推送的本地文件不会随请求上传。
公开项目从 [env.example.json](../assets/env.example.json) 开始，替换示例仓库、分支和模板。
示例 `ttl` 为 8 小时，按建机、用例和取证预算调整。

私有项目与自动化仓库分离时可采用以下配置。密钥只填写节点上已有的 deploy key 名，
两个仓库分别授予对应公钥只读访问权。

```json
{
  "node": "node-a",
  "template": "ubuntu-24.04",
  "ttl": "8h",
  "project": {
    "url": "git@git.example.com:team/app.git",
    "ref": "main",
    "auth": {"type": "ssh_deploy_key", "secretRef": "app-read"},
    "auto": {
      "url": "git@git.example.com:team/app-ci.git",
      "ref": "main",
      "dir": ".star/auto",
      "auth": {"type": "ssh_deploy_key", "secretRef": "ci-read"}
    }
  }
}
```

- 单成员需要 `name`（脚本可生成）、`template` 或 `image` 二选一、`project.url`。
  `ref` 可省略，使用仓库默认分支。`node` 留空由管理面选择。私有仓库应核对目标节点的
  模板与密钥，自动放置不保证同名密钥可用。仅查看引导日志无需 `sshKeys`。
- **项目内脚本**。省略 `project.auto` 和 `project.postCreate`。在目标 ref 提交
  `.star/auto/30-case.sh`，用真实测试命令的退出码作为脚本退出码。可另加
  `10-prepare.sh`、`20-build.sh` 和 `90-post.sh`，脚本由 bash 在项目根目录执行。
  缺少整个目录时可能只克隆项目，存在目录但没有 `*-case.sh` 时引导失败。
- **独立脚本仓库**。设置 `project.auto`，省略其 `auth` 时沿用项目凭据。
  `dir` 留空时先找 `.star/auto` 再找该仓库根目录。脚本的工作目录仍是被测项目。
- **自定义命令**。`project.postCreate` 填完整命令文本，会取代内置阶段脚本调度。
  单独的 `.star/postcreate.sh` 不会自动加载。以下示例将 `make test` 的退出码写为唯一结果行。

  ```bash
  rc=0
  make test || rc=$?
  printf 'automation_RESULT rc=%s\n' "$rc"
  ```

  内置流程中 prepare/build 失败会中止引导，case 失败仍可引导成功，post 只负责收尾。
- 多成员使用 `members` 数组，每项给出唯一 `name`，可覆盖模板等参数，当前所有成员共享
  同一节点和项目配置。工具逐个核对成员，沿用同一个总等待预算。

## 管理面调用

SDK 类名为 `LightStar`。实例化时传入 PolarStar 根地址、管理面 token 和 `verify=True`。
访问集群只用下表列出的路径。`environment_create()`、`environment_log_follow()` 和
`wait_task()` 指向单节点 API，不适用于 `ct-` 任务。

| 操作 | SDK 方法或 `request` 路径 |
| --- | --- |
| 当前账号和权限 | `token_self()`，对应 `GET /api/v1/token/self` |
| 目录 | `GET /api/v1/cluster/templates`、`/api/v1/cluster/images`、`/api/v1/cluster/secrets` |
| Agent 认证 | 管理面 `GET /api/v1/catalog/auth`，`PUT|DELETE /api/v1/catalog/auth/codex`、`/deepseek`、`/codex-lb`，`GET /api/v1/catalog/auth/{codex,deepseek,codex-lb}/download`（明文配置包，需写权限）；集群环境创建时随请求下发到节点并写入客户机 home |
| 新建 | `cluster_environment_create(spec)`，对应 `POST /api/v1/cluster/environments`，返回 202 和 `taskId` |
| 查看建机 | `GET /api/v1/cluster/tasks/{ct-id}`，检查 `state`、`errorCode`、`error` |
| 复用配置 | `POST /api/v1/cluster/environments/{source}/clone`，请求体 `{"name":"ci-run-42"}`，返回新任务 |
| 成员与状态 | `cluster_environment(name)`，读取 `taskId`、`members`、`state`、`expiresAt` |
| 引导日志 | `cluster_environment_log(name, member=...)` 和 `cluster_environment_log_follow(...)`，对应 `GET /api/v1/cluster/environments/{name}/log?member=...` |

任务提交后由节点预检项目和自动化仓库。`401` 检查签发端和过期时间，`403` 检查权限，
`404` 核对账号、环境名和成员。建机失败查任务错误与节点上的模板、密钥和仓库可达性。
引导失败查 `clone`、`clone-auto`、`post-create` 阶段与退出码。日志可能被截断，
没有业务结果时检查脚本是否执行、结果前缀和项目保存的报告。

## 续期和清理

创建时可设 `ttl` 或 RFC 3339 格式的 `expiresAt`，仅选一个。两者省略时没有到期时间。
`ttl` 例如 `8h`，最长 30 天。到期回收依赖管理面启用清理进程。克隆不继承到期时间。
若任务需要限时回收，优先用带 `ttl` 的 `run`。

需要操作生命周期时，从随包 `scripts` 目录导入 `run_env`，调用 `polar = run_env.client()`。
先用 `polar.cluster_environment(name)` 核对 owner、任务 ID 和成员，按请求
操作指定环境。下表中的 `{name}` 使用 URL 编码后的实际环境名。

| 目的 | 请求 |
| --- | --- |
| 延长有效期 | `POST /api/v1/cluster/environments/{name}/renew`，请求体 `{"ttl":"2h"}` |
| 回收整个环境及其成员 | `DELETE /api/v1/cluster/environments/{name}`，创建中会返回 409 |

删除前先确认已获清理授权且需要的报告已取回。不要把删除任务记录或单独删除成员当作环境回收。
