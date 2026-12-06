[English](README.md) | [简体中文](README.zh-CN.md)

# LightStar

LightStar 是一个面向 libvirt 宿主机的轻量级虚拟化管理平台。它通过 Web
Dashboard、REST API 和 `startctl` 命令行客户端管理虚拟机、虚拟网络、存储和
Linux 网桥。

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
