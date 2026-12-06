[English](README.md) | [简体中文](README.zh-CN.md)

# LightStar 端到端场景

该场景先用 `curl` 检查 HTTP 认证和静态资源，然后使用 `startctl` 连接由
libvirt 支撑的运行中 LightStar 服务器。它检查命令结果，并通过 CLI 读回状态。
它需要 Bash、curl、Python 3，以及对测试服务器的管理员访问权限。

`tests/scenario.sh` 是入口，负责准备、清理和汇总。各项检查拆分在
`tests/scenarios/{access,dashboard,bridge,datastore,network,guest}.sh` 中。

## 自动化功能测试

`tests/automation.sh` 聚焦 `/api/v1` 自动化接口，会创建唯一命名的临时资源并在结束时清理，可对任意已部署服务运行：

```bash
export LIGHTSTAR_URL=https://127.0.0.1:10010
export LIGHTSTAR_PASSWORD=secret
export LIGHTSTAR_TEST_IMAGE=datastore@01:base.qcow2      # 可选：用于注册镜像
export LIGHTSTAR_TEST_GIT_URL=file:///lightstar/datastore/01/repo.git  # 可选
make test-automation
```

覆盖：健康检查；会话 + Bearer 令牌（创建/使用/拒绝/吊销）；Dashboard 自动化静态资源；镜像注册与目录；Guest Template 创建/列表/重复；通过 v1 实例化模板；SSH 接入、手动 SSH 地址、端口映射；后台任务与批量创建；Deploy Key 与项目环境。缺少镜像或 git 资源时记为 SKIP。

## 运行

```bash
export LIGHTSTAR_URL=https://127.0.0.1:10010
export LIGHTSTAR_PASSWORD=secret
make test-e2e

# 使用预构建的 CLI 并写入汇总。
LIGHTSTAR_STARTCTL=/path/to/startctl tests/scenario.sh --report build/test-report
```

`make test-e2e` 会构建 CLI。`make scenario` 是别名，`make test-all` 会运行
单元测试和该场景。任一检查失败时场景以非零状态退出。报告目录包含
`summary.txt`，其中有客户机和网络名称以及通过、失败和跳过计数。

| 选项 | 环境变量 | 默认值 |
| --- | --- | --- |
| `--url` | `LIGHTSTAR_URL` | `https://127.0.0.1:10010` |
| `--user` | `LIGHTSTAR_USER` | `admin` |
| `--password` | `LIGHTSTAR_PASSWORD` | 演示账号密码 |
| `--store` | `LIGHTSTAR_STORE` | `datastore@01`，回退的客户机数据存储 |
| `--timeout` | | 每个请求和状态检查 60 秒 |
| `--report` | | 不生成汇总文件 |
| `--keep` | | 保留测试客户机、网络和数据存储 |
| `--verbose` | | 显示 HTTP 认证和资源请求 |
| `--no-insecure` | `LIGHTSTAR_INSECURE=0` | 校验 TLS 证书 |
| | `LIGHTSTAR_STARTCTL` | `build/startctl` |
| | `LIGHTSTAR_TEST_HOST` | 用于代理检查的可选已配置区域，必须指向同一台测试服务器 |
| | `LIGHTSTAR_TEST_LIBVIRT_CONTAINER` | 可选容器，其中的 `virsh` 已连接被测虚拟机监控程序，用于验证新建的目录数据存储和客户机不产生 libvirt 存储池 |
| | `LIGHTSTAR_TEST_BRIDGE_CONTAINER` | 可选 LightStar 容器，带有 `ip` 和 `NET_ADMIN`，与被测服务处于同一网络命名空间 |
| | `LIGHTSTAR_TEST_SERVICE_CONTAINER` | 可选 LightStar 服务容器，用于重启以进行宿主机状态和启动 ID 检查。它还需要 `LIGHTSTAR_TEST_BRIDGE_CONTAINER` |

```bash
# 完整运行，包含重启检查（服务容器和网桥容器共享宿主机网络命名空间）：
LIGHTSTAR_TEST_SERVICE_CONTAINER=lightstar \
LIGHTSTAR_TEST_BRIDGE_CONTAINER=lightstar \
LIGHTSTAR_TEST_LIBVIRT_CONTAINER=lightstar-libvirtd \
  tests/scenario.sh --url https://127.0.0.1:10010 --password secret
```

## 覆盖范围

- 登录、无会话访问、虚拟机监控程序和客户机统计、网桥、区域发现，以及带 CSV
  导出的审计。
- 目录数据存储的创建、自动启动、停止/启动、刷新、XML 和清理。会上传一个
  小型 ISO 测试文件，比较下载的字节，并验证删除。
- NAT 和 DHCP 配置、自动启动、停止/启动、XML、租约和虚拟端口。
- 自动启动由 LightStar 自有：网络、数据存储和客户机的开关会切换 API 状态，
  而 libvirt 自身的自动启动标志保持关闭。关机状态的客户机可以被标记为自动
  启动，而不会被启动。
- 在提供两个可选容器时，重启服务并验证：记录在 `host.json` 中的网桥会被
  重建；记录的 SR-IOV VF 数量与宿主机一致且 PF 处于 up 状态；处于关机状态
  且启用自动启动的客户机保持关闭，因为宿主机没有重启。
- 可选的 Linux 网桥创建、STP 启用/禁用、使用 VLAN 0 临时挂载成员、VLAN
  子接口创建（包括拉起 down 状态的父接口）、父接口或子接口带地址时拒绝
  操作、仍有成员挂载时拒绝删除，以及网桥清理。
- 客户机创建、标题、CPU 和内存修改、XML、磁盘和接口挂载与卸载、ISO 挂载，
  以及离线快照的创建、列出、查看、回滚和删除。
- 从上传的模板创建客户机，在模板仍作为客户机磁盘后端时拒绝删除，客户机
  删除后比较模板字节，并通过当前和旧版卷 URL 浏览客户机目录。
- 启动、重置、挂起、恢复、ACPI 关机请求、需要时强制停止，以及客户机删除。
  检查浏览器控制台 URL 和 virt-viewer 配置。

该场景使用以 `lt-` 为前缀的名称、位于 `10.77.0.1/24` 的临时 NAT 网桥，以及
从 `datastore@04` 到 `datastore@09` 的第一个空闲数据存储。请使用该子网可用的
测试宿主机。如果所有临时别名都被占用，它会跳过存储相关检查，并为客户机使用
`LIGHTSTAR_STORE`。`--keep` 会保留资源以便检查。

图形控制台会话、客户机内部的 DHCP 流量、外部 NFS 设置和密码修改需要单独的
测试环境。
