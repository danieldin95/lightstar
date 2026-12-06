[English](README.md) | [简体中文](README.zh-CN.md)

# LightStar

LightStar 是一个面向 libvirt 宿主机的轻量级虚拟化管理平台。它通过 Web
Dashboard、REST API 和 `startctl` 命令行客户端管理虚拟机、虚拟网络、存储和
Linux 网桥。

除虚拟机管理外，它还提供面向 CI 的自动化能力：客户机模板与镜像、限权 API
令牌、后台任务、SSH 接入（浏览器 WebSSH 与用户态端口映射），以及"从镜像创建
客户机、注入 deploy key、首次启动克隆 git 仓库"的项目环境。

所有项目文档及其英文版本见[文档索引](docs/README.md)。

版本 **1.0.0** 以文件和目录的形式管理本地数据存储与客户机镜像。虚拟机、快照
和虚拟网络仍由 libvirt 管理。已有的编号目录存储池会被就地导入，并保留其 UUID
和磁盘路径。参见[容器与迁移指南](docker/README.zh-CN.md)。

## 截图

客户机实例、虚拟网络、Linux 网桥和本地数据存储的截图见
[Dashboard 指南](docs/dashboard.zh-CN.md)。

## 使用 Docker Compose 运行

在装有 libvirt 和 Docker Compose 的宿主机上，构建并运行 LightStar 客户端：

```bash
git clone https://github.com/danieldin95/lightstar.git
cd lightstar
git checkout v1.0.0
docker build -f docker/Dockerfile -t lightstar:1.0.0 .
LIGHTSTAR_SOCKET=/var/run/libvirt \
  docker compose -f docker/docker-compose.yml up -d --no-build lightstar
```

当 `/opt/lightstar/cert` 中存在证书时，服务监听 `https://<host>:10010`，否则
使用 HTTP。配置存储在 `/opt/lightstar/conf`，默认数据存储在
`/opt/lightstar/data` 下。若要使用自包含的测试宿主机，可用 `make image`
构建两个镜像，并运行
`docker compose -f docker/docker-compose.yml up -d --no-build`。

[GHCR 软件包](https://github.com/users/danieldin95/packages/container/package/lightstar)
中也包含客户端镜像。访问权限取决于其 GitHub 可见性和权限设置。

若要在 Linux 上原生安装，请用 `make bin` 构建自解压安装包，并遵循
[二进制安装指南](dist/README.zh-CN.md)。

### 升级

重新构建或拉取客户端镜像，然后仅重建客户端容器；配置、证书和数据存储卷会被
复用：

```bash
docker build -f docker/Dockerfile -t lightstar:1.0.0 .
docker compose -f docker/docker-compose.yml up -d --no-build lightstar
```

使用已发布的镜像时，请在 `up` 命令之前执行 `docker compose pull lightstar`，
而不是本地构建。

## Dashboard 与 CLI

Web Dashboard 管理客户机生命周期与设备、快照、存储、虚拟网络、Linux 网桥、
审计日志、用户账号和远程节点区域，并支持管理员与客户机两种角色以及按客户机
实例分配。功能、角色、权限和截图见 [Dashboard 指南](docs/dashboard.zh-CN.md)。

`startctl` 在 shell 中提供相同的管理功能，并且包含在容器镜像中。认证、命令、
脚本和故障排查见 [startctl CLI 指南](docs/cli.md)。

Dashboard 还包含 **自动化中心**（实例模板、镜像库、访问令牌、任务中心），每个
客户机详情页也提供 SSH 接入面板。

## 自动化与项目环境

LightStar 在 Dashboard API 之外提供版本化的自动化 API（`/api/v1`），面向 CI
流水线与开发工作站：

- **API 令牌**：`startctl token create ci --scope instance:rw --expires 24h`，
  之后用 `--token` 或 `LIGHTSTAR_TOKEN`。
- **镜像与模板**：注册已有的 qcow2/raw 文件，并创建带默认 CPU、内存和初始用户
  的模板。
- **SSH 接入**：`startctl guest ssh <guest>` 输出 ssh 命令、`~/.ssh/config`
  片段和 WebSSH 地址；`startctl guest portmap add` 通过用户态代理转发客户机
  TCP 端口（默认只绑回环；配置 `--public:host` 或 `LIGHTSTAR_PUBLIC_HOST`
  后对外）。没有 cloud-init 的镜像可用 `startctl guest address set` 手工录入
  SSH 地址后接入。
- **项目环境**：生成 deploy key，把公钥加到 git 仓库，然后基于实例模板创建环境。
  Dashboard 在 **自动化中心 → 项目环境 / 部署密钥** 中管理两者。

```bash
# 1) 服务端生成 deploy key（私钥不会离开服务器）
startctl secret create gh-deploy
# 把输出的公钥加到仓库的 Deploy Keys

# 2) 注册镜像与模板（每个镜像一次）
startctl image register ubuntu-24.04 --datastore datastore@01 --file ubuntu.qcow2 --user ubuntu
startctl template create ubuntu --image ubuntu-24.04 --protected

# 3) CI：限权令牌 + 注入用户公钥的环境，等待 SSH 就绪
startctl token create ci --scope instance:rw --expires 24h
export LIGHTSTAR_TOKEN=...
startctl environment create app-dev --template ubuntu \
  --project-url git@github.com:acme/app.git --ref main \
  --secret gh-deploy --ssh-key ~/.ssh/id_ed25519.pub --wait
```

首次启动时 cloud-init 会注入用户公钥与 deploy key，把仓库克隆到客户机（可选
执行 `--post-create`），随后删除 deploy key，客户机即可通过 SSH 访问。WebSSH
在浏览器内完成加密的 SSH 会话，服务端只转发字节，并且只允许连接到当前登录
用户有权访问的客户机地址。

服务端依赖：`git`、`ssh-keygen`（openssh-client）以及用于 cloud-init seed 的
`genisoimage`（或 `mkisofs`/`xorriso`），容器镜像已包含。客户机镜像需要
cloud-init 与 sshd（若包管理器可用，bootstrap 会通过 cloud-init 安装 `git`）。

设计与完整路线见[产品路线图](docs/product-roadmap.md)，命令参考见
[startctl CLI 指南](docs/cli.md)。

## 测试
## 测试

使用 Go 1.23 或更新版本构建和测试。使用 `go test ./...` 运行 Go 测试。端到端
场景需要运行中的测试服务器，并会创建临时的客户机、网络和存储资源：

```bash
LIGHTSTAR_URL=https://127.0.0.1:10010 \
LIGHTSTAR_PASSWORD=<password> make test-e2e
```

参见[场景配置与覆盖范围](tests/README.zh-CN.md)。场景脚本位于
`tests/scenarios/`，入口为 `tests/scenario.sh`。

LightStar 基于 [GPL-3.0](LICENSE) 许可证发布。
