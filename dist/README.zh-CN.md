[English](README.md) | [简体中文](README.zh-CN.md)

# 从二进制安装包安装 LightStar 1.0.0

二进制安装包包含 LightStar 服务端、`startctl`、静态 Web 资源、示例配置和
systemd 单元。它需要一台装有 libvirt、QEMU 和 `qemu-img` 的 Linux 宿主机。

在 Linux 构建主机上构建自解压安装程序：

```bash
make bin
sudo ./build/lightstar-<distribution>-1.0.0.bin
```

若要使用 tarball，或将文件布置到另一个根目录：

```bash
sudo ./dist/install.sh --tar build/lightstar-<distribution>-1.0.0.tar.gz
./dist/install.sh --tar build/lightstar-<distribution>-1.0.0.tar.gz \
  --target /path/to/rootfs
```

`--target` 只复制文件并生成缺失的配置，不安装宿主机依赖，也不启用服务。
`--nodeps` 在活动宿主机上安装时跳过依赖安装。已有的 `auth.json`、
`permission.json` 和 `zone.json` 会被保留。

在活动宿主机上，检查 `/etc/lightstar/auth.json`，修改默认管理员密码，然后
启动服务：

```bash
sudo systemctl start lightstar
sudo systemctl status lightstar
```

Dashboard 参见仓库 [README](../README.zh-CN.md)，认证和命令示例参见
[startctl CLI 指南](../docs/cli.md)。
