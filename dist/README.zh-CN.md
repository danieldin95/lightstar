[English](README.md) | [简体中文](README.zh-CN.md)

# 从二进制安装包安装或升级 LightStar

二进制安装包包含 LightStar 服务端、`startctl`、静态 Web 资源、示例配置、
systemd 单元和版本标记。它需要一台装有 libvirt、QEMU 和 `qemu-img` 的
Linux 宿主机。

在 Linux 构建主机上构建自解压安装程序：

```bash
make bin
sudo ./build/lightstar-<distribution>-2.0.2.bin
```

`dist/resource/cert` 子模块只提供全新安装使用的默认自签名证书；未检出该
子模块时安装包仍可构建（服务端先以 HTTP 提供服务，把 `crt`/`key` 放进
`/var/lightstar/cert` 后即可启用 HTTPS）。

若要使用 tarball，或将文件布置到另一个根目录：

```bash
sudo ./dist/install.sh --tar build/lightstar-<distribution>-2.0.2.tar.gz
./dist/install.sh --tar build/lightstar-<distribution>-2.0.2.tar.gz \
  --target /path/to/rootfs
```

## 升级

用新的 `.bin`（或 `dist/install.sh --tar ...`）覆盖安装即可。安装程序会
识别已有部署并原地升级：

- 保留 `/etc/lightstar/auth.json`、`permission.json`；遗留的 `zone.json` 已
  废弃，可以删除；
- 保留 `/var/lightstar/cert` 中的 TLS 证书，只补齐安装包中缺失的文件；
- 已存在 `/etc/sysconfig/lightstar.cfg` 时保留，避免丢失自定义 `OPTIONS`；
- 二进制先复制到同目录临时文件再改名替换，服务运行中升级也不会出现
  “Text file busy”；
- 替换 systemd 单元和 Web 静态资源；服务原本在运行时自动停止、更新并重新
  启动。

常用参数：

```bash
sudo ./lightstar-<distribution>-2.0.2.bin --dry-run    # 只打印将执行的操作
sudo ./lightstar-<distribution>-2.0.2.bin --no-restart # 只更新文件，不重启服务
sudo ./lightstar-<distribution>-2.0.2.bin --nodeps     # 跳过 libvirt/qemu 依赖安装
sudo ./lightstar-<distribution>-2.0.2.bin --version    # 打印安装包版本
```

`--target <dir>` 安装到暂存根目录：只复制文件、补齐缺失配置，不安装宿主机
依赖，也不会操作系统服务。

首次安装在活动宿主机上会启用 systemd 单元；检查 `/etc/lightstar/auth.json`
并修改默认管理员密码，然后启动服务：

```bash
sudo systemctl start lightstar
sudo systemctl status lightstar
```

Dashboard 参见仓库 [README](../README.zh-CN.md)，认证和命令示例参见
[startctl CLI 指南](../docs/cli.md)。
