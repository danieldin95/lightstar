# starctl CLI 使用指南

`starctl` 通过 LightStar 的 HTTP API 管理虚拟机、数据存储、虚拟网络和宿主机 Linux Bridge。命令可以在管理工作站运行，也可以在 LightStar 容器内运行；执行权限与登录账号在 Dashboard 中的权限一致。

本文对应当前仓库的命令实现。示例中的主机名、网卡、数据存储和文件名需要替换为实际值。

<!-- TOC -->
## 目录

- [1. 安装与首次连接](#1-安装与首次连接)
- [2. 参数位置与认证](#2-参数位置与认证)
  - [全局参数](#全局参数)
  - [修改密码](#修改密码)
  - [忘记密码（离线重置）](#忘记密码离线重置)
  - [会话与凭据安全](#会话与凭据安全)
  - [角色与实例归属](#角色与实例归属)
- [3. 查询资源](#3-查询资源)
- [4. 虚拟机](#4-虚拟机)
  - [创建与检查](#创建与检查)
  - [电源、配置与删除](#电源配置与删除)
  - [磁盘与网卡](#磁盘与网卡)
  - [SR-IOV VF 直通](#sr-iov-vf-直通)
  - [快照与控制台](#快照与控制台)
- [5. 数据存储与文件](#5-数据存储与文件)
- [6. 虚拟网络](#6-虚拟网络)
- [7. Linux Bridge、VLAN 与 VXLAN](#7-linux-bridgevlan-与-vxlan)
- [8. 自动启动与恢复](#8-自动启动与恢复)
- [9. 脚本、导出与退出码](#9-脚本导出与退出码)
- [10. API Token、健康检查与任务](#10-api-token健康检查与任务)
  - [创建与使用 Token](#创建与使用-token)
  - [健康检查](#健康检查)
  - [镜像与模板](#镜像与模板)
  - [SSH 接入与端口映射](#ssh-接入与端口映射)
  - [项目环境（Secret + Environment）](#项目环境secret--environment)
  - [标签、幂等与批量（REST v1）](#标签幂等与批量rest-v1)
- [11. 集群管理（PolarStar）](#11-集群管理polarstar)
  - [节点登记与认证](#节点登记与认证)
  - [生命周期动作](#生命周期动作)
  - [集群环境（Phase A）](#集群环境phase-a)
  - [聚合视图与单实例查询](#聚合视图与单实例查询)
- [12. 常见问题](#12-常见问题)
<!-- /TOC -->

## 1. 安装与首次连接

从源码构建需要 Go 1.26 或更新版本。在仓库根目录执行：

```bash
make starctl
./build/starctl --help
export PATH="$PWD/build:$PATH"
```

原生安装包将客户端安装到 `/usr/bin/starctl`；容器镜像也内置该命令。客户端通过 API 访问服务，不需要在管理工作站安装 libvirt。

设置连接信息并检查服务：

```bash
export LIGHTSTAR_URL='https://lightstar.example.com:10010'
export LIGHTSTAR_USER='admin'
export LIGHTSTAR_PASSWORD='<当前密码>'

starctl --verify version
starctl --verify hyper
starctl --verify hyper stats
```

`--verify` 使用客户端系统的可信 CA 校验证书。当前 CLI 默认跳过证书校验；连接已配置可信证书的服务时应显式使用 `--verify`。如果服务器没有启用 TLS，将 URL 改成实际的 `http://...` 地址。

在正在运行的容器中执行：

```bash
export LIGHTSTAR_PASSWORD='<当前密码>'
docker exec -e LIGHTSTAR_PASSWORD lightstar starctl \
  --url https://127.0.0.1:10010 version
```

`docker exec -e` 将本机环境变量传给容器中的客户端。这里的回环地址指容器所处网络环境中的服务地址。使用 `--verify` 时，URL 主机名必须与证书匹配。

## 2. 参数位置与认证

命令格式：

```text
starctl [全局参数] <命令> [子命令] [位置参数] [该子命令的选项]
```

**全局参数必须放在命令前；创建资源的选项放在资源名称后。** 例如：

```bash
starctl --json guest list
starctl --timeout 120 guest create demo-vm --cpu 2 --mem 2048 --disk 20GiB
```

### 全局参数

| 参数 | 环境变量 | 默认值与含义 |
| --- | --- | --- |
| `--url <url>` | `LIGHTSTAR_URL` | `https://127.0.0.1:10010`，LightStar API 地址 |
| `--user <name>` | `LIGHTSTAR_USER` | `admin` |
| `--password <password>` | `LIGHTSTAR_PASSWORD` | 登录密码 |
| `--auth-file <path>` | `LIGHTSTAR_AUTH_FILE` | 客户端凭据 JSON 文件 |
| `--verify` | 无 | 开启 TLS 证书校验，优先于 `--insecure` |
| `--insecure=false` | 无 | 同样开启证书校验；`--insecure` 默认是 `true` |
| `--timeout <seconds>` | 无 | 每次 HTTP 请求的超时，默认 30 秒 |
| `--json` | 无 | 输出服务端原始 JSON，适合脚本处理 |
| `--help` | 无 | 显示完整命令帮助，不需要认证 |

命令行参数覆盖对应环境变量。密码非空时直接使用；没有提供密码时，才读取凭据文件。客户端每次执行都会登录，当前没有独立的 `login` 命令或跨命令保存的登录凭据。

服务器启动时会把旧 `auth.json` 中的明文密码迁移成哈希。**迁移后的服务端 `auth.json` 不能作为 CLI 密码来源，哈希也不能当作密码传入。** 优先使用 `LIGHTSTAR_PASSWORD`；使用 `--password` 时，密码可能进入 shell 历史和进程参数。

如果需要文件方式，可以单独维护客户端凭据文件，例如 `client-auth.json`：

```json
{
  "admin": {
    "password": "<当前密码>"
  }
}
```

```bash
chmod 600 ./client-auth.json
unset LIGHTSTAR_PASSWORD
starctl --auth-file ./client-auth.json --user admin version
```

该文件保存的是明文客户端凭据，应限制访问，不要与服务端配置文件混用。只有连接 `localhost` 或回环 IP 时，CLI 才会自动寻找旧明文配置：先使用 `LIGHTSTAR_CONF/auth.json`（设置了 `LIGHTSTAR_CONF` 时），否则依次检查 `/etc/lightstar/auth.json`、`/opt/lightstar/conf/auth.json`。远程连接必须提供密码或显式凭据文件。

### 修改密码

```bash
export LIGHTSTAR_NEW_PASSWORD='<新密码>'
starctl passwd
# 上一条命令成功后，更新后续命令使用的密码。
export LIGHTSTAR_PASSWORD="$LIGHTSTAR_NEW_PASSWORD"
unset LIGHTSTAR_NEW_PASSWORD
```

密码最长 72 字节，修改成功后旧会话失效。`passwd` 修改 `--url` 指向的服务器上的当前账号；要修改另一台服务器的账号，应直接指定其 `--url`。非管理员账号还需服务器权限规则允许调用改密接口。

### 忘记密码（离线重置）

`auth.json` 只保存 bcrypt 哈希，不需要旧密码。忘记管理员密码时，可在服务端本机（或容器内）用 `passwd-reset` 离线重置：

```bash
# 生成随机密码并写入 auth.json；新密码只打印一次
sudo starctl passwd-reset --conf /etc/lightstar --user admin --generate

# 或使用指定密码；LIGHTSTAR_NEW_PASSWORD 不会被回显
sudo LIGHTSTAR_NEW_PASSWORD='<新密码>' \
  starctl passwd-reset --conf /etc/lightstar --user admin

# 只生成密码/哈希/凭据版本，不写文件（手工粘贴到 auth.json）
sudo starctl passwd-reset --hash --generate
```

命令会原子写入 `auth.json`（`0600`）：替换 `passwordHash`、轮换 `authVersion`，并删除遗留的明文 `password`/`session` 字段，因此该账号现有会话全部失效；运行中的 LightStar（节点或 PolarStar）会在 2 秒内热加载 `auth.json`，无需重启即生效（服务已停止时下次启动生效）。容器部署可在容器内执行：

```bash
docker exec lightstar /usr/bin/starctl passwd-reset --conf /etc/lightstar --user admin --generate
# 运行中的容器会在 2 秒内自动热加载，无需重启
```

`--hash` 不读取也不写文件，适合手工维护 `auth.json`；记得同时替换 `passwordHash` 和 `authVersion`。手工方式仍然可用：直接编辑 `auth.json`（写入新的 `password`，或同时替换 `passwordHash` 和 `authVersion`），运行中的服务会在 2 秒内热加载并完成迁移；文件解析失败或文件不存在时继续使用内存中的上一份凭据，不会把操作者锁在门外。哈希格式的配置文件不兼容旧版 LightStar 二进制。

### 会话与凭据安全

服务器启动时会把旧 `auth.json` 中的明文密码原子迁移为 bcrypt 哈希，并把文件权限收紧为仅属主可读写；迁移或凭据文件错误会阻止启动，而不是以部分加载的凭据继续服务。旧会话随之失效，使用原密码重新登录即可。

新会话只保存用户标识和凭据版本，不保存密码。修改密码、角色或实例分配会立即吊销该用户已有会话。会话 Cookie 为 HttpOnly、SameSite=Lax，并在服务器直接处理 HTTPS 时带 Secure 标记。由反向代理终止 TLS 时，代理也必须自行保证 Secure Cookie；LightStar 不会自动信任转发头。

### 角色与实例归属

LightStar 只有 `admin` 和 `guest` 两种角色。`admin` 可以访问全部主机和实例；`guest` 只能看到并操作分配给自己的实例，或旧版按 `<用户名>.*` 名称规则归属于自己、且尚未改为显式分配列表的实例。CLI 受同样的限制：即使直接指定实例 UUID，越权查看详情、启动、关机、改标题、删除、下载 XML 或连接控制台都会被服务端拒绝。新建用户、调整角色、重置密码和分配实例请在 Dashboard 的「用户」页面完成，该接口仅管理员可用；修改角色、分配或密码后，该用户现有会话立即失效。Dashboard 的图形界面说明见 [Dashboard 指南](dashboard.zh-CN.md)。

## 3. 查询资源

```bash
starctl version
starctl hyper          # address, hostname, hypervisor host, CPU and memory
starctl hyper stats
starctl guest list
starctl datastore list
starctl network list
starctl bridge list
```

虚拟机、数据存储和虚拟网络通常可用名称或 UUID 指定；脚本可从列表结果中取得 UUID。数据存储建议使用列表显示的完整别名，例如 `datastore@01`。Linux Bridge 使用接口名称，例如 `br-lab`。

`--url` 选择接收请求的 LightStar 服务，未指定时使用 `LIGHTSTAR_URL` 或默认的回环地址：

```bash
starctl --url https://lightstar.example.com:10010 --verify hyper
starctl --url https://lightstar.example.com:10010 --json guest list
```

CLI 一次只面向一个 LightStar 节点；需要统一管理多个节点时用 `starctl --url <PolarStar>:10011 cluster …`（见 §11 与[多节点管理](multi-node-management.md)）。

## 4. 虚拟机

### 创建与检查

先用 `datastore list`、`network list` 确认数据存储和网桥。以下示例使用已有的 `datastore@01` 和 `ltbrlab`：

```bash
starctl guest create demo-vm \
  --datastore datastore@01 \
  --cpu 2 --mem 2048 --disk 20GiB \
  --family linux --cpu-mode host-model \
  --bridge ltbrlab
starctl guest show demo-vm
starctl guest xml demo-vm > demo-vm.xml
starctl guest start demo-vm
```

不带 `--start` 时只创建虚拟机；添加 `--start` 可在创建后立即启动。

| 创建选项 | 含义 |
| --- | --- |
| `--cpu <n>` | vCPU 数量，默认 1 |
| `--mem <MiB>` | 内存，默认 512 MiB |
| `--disk <size>` | 默认 1 GiB；整数可带 `MiB`、`GiB`、`TiB`，无单位按 GiB；`0` 表示不新建空白磁盘 |
| `--datastore <alias>` | 默认读取 `LIGHTSTAR_STORE`，未设置时为 `datastore@01` |
| `--family <name>` | `linux`、`windows` 或 `other`，默认 `linux` |
| `--cpu-mode <mode>` | `host-passthrough` 或 `host-model`，默认前者 |
| `--iso <store:/file>` | 使用服务端数据存储中的安装 ISO |
| `--disk-source <store:/file>` | 使用已有镜像作为 backing image，代替新建空白磁盘 |
| `--bridge <name>` | 创建时连接到宿主机上的网桥名称 |
| `--start` | 创建后立即启动 |

安装 ISO 和模板镜像必须先上传到数据存储。`--iso`、`--disk-source` 接收服务端路径，不是客户端本地路径：

```bash
starctl --timeout 600 datastore upload datastore@01 ./installer.iso
starctl guest create install-vm --disk 20GiB --mem 2048 \
  --iso datastore@01:/installer.iso --bridge ltbrlab --start

starctl --timeout 600 datastore upload datastore@01 ./template.qcow2
starctl guest create clone-vm --disk-source datastore@01:/template.qcow2
```

模板仍会被新虚拟机磁盘引用，不能在引用存在时删除。创建参数只设置虚拟硬件，不会自动完成客户机操作系统安装。

### 电源、配置与删除

| 命令 | 行为 |
| --- | --- |
| `guest start <guest>` | 启动 |
| `guest shutdown <guest>` | 请求客户机通过 ACPI 关机，不等待关机完成 |
| `guest stop <guest>` / `guest destroy <guest>` | 强制停止，相当于断电 |
| `guest reset <guest>` | 重置虚拟机 |
| `guest suspend <guest>` / `guest resume <guest>` | 暂停 / 恢复运行 |
| `guest title <guest> <title>` | 修改显示标题 |
| `guest cpu <guest> <count> [mode]` | 修改 vCPU 数量和模式，省略模式时使用 `host-passthrough` |
| `guest memory <guest> <MiB>` | 修改内存配置 |
| `guest stats` | 查询虚拟机统计信息 |
| `guest usage` | 查询各客户机的 CPU、内存与磁盘吞吐（与服务端后台采样一致，30 秒一次） |
| `guest remove <guest>` | 删除已停止的虚拟机及其自有磁盘 |
| `guest remove <guest> --force` | 先尝试强制停止，再删除 |

涉及 CPU、内存、设备或快照时，是否允许在线操作及何时生效取决于对应 API 和 libvirt；可以先在关机状态下配置，再启动验证。`remove` 会删除虚拟机自有磁盘，不只是移除列表记录；快照元数据随虚拟机定义一起回收，快照数据随磁盘和客户机目录一起删除。证据包（bundle）本身仍保留，但其中的快照 ID 不再可用。

```bash
starctl guest title demo-vm '开发测试机'
starctl guest cpu demo-vm 4 host-model
starctl guest memory demo-vm 4096
starctl guest shutdown demo-vm
starctl guest show demo-vm
# 确认状态为 shutoff，且确实要删除时执行：
starctl guest remove demo-vm
```

### 磁盘与网卡

```bash
starctl guest disk list demo-vm
starctl guest disk add demo-vm 10GiB 2 virtio
starctl guest disk iso demo-vm datastore@01:/installer.iso 3
starctl guest interface list demo-vm
starctl guest interface add demo-vm ltbrlab 1 virtio
```

磁盘槽位范围是 1–26，选择尚未使用的槽位；网卡的槽位用于 PCI 地址，也应避免冲突。磁盘总线可选 `virtio`（默认）、`ide`、`scsi`。普通网卡默认型号是 `virtio`。

移除设备时，磁盘使用列表中的 `device`，网卡使用 MAC 地址：

```bash
starctl guest disk remove demo-vm vdb
starctl guest interface remove demo-vm 52:54:00:12:34:56
```

### SR-IOV VF 直通

先在 Dashboard 的物理接口页面启用 PF 的 VF，确认 IOMMU/VFIO 已准备好，并选择空闲 VF。当前 CLI 可通过通用网卡命令附加已有 VF：

```bash
starctl guest interface add demo-vm 0000:3b:02.1 0 virtio hostdev
starctl guest interface list demo-vm
```

这里的 `0000:3b:02.1` 是 VF 的 PCI 地址，也可使用 VF 的网卡名称。`0` 和 `virtio` 用于填充通用命令的位置参数；`hostdev` 模式实际使用服务器解析出的 VF PCI 地址，不用这两个参数生成普通 virtio 网卡。解绑仍使用 `guest interface remove <guest> <MAC>`。

CLI 暂无 PF 列表、启用 SR-IOV、调整 VF 数量的专用命令，也不能指定 VF 的 MAC/VLAN；这些操作使用 Dashboard 或 REST API。VF 已被占用时会拒绝分配，无法读取占用信息时返回错误，不会按空闲设备处理。

### 快照与控制台

下面的快照示例适用于已关机的虚拟机；实际支持情况由磁盘格式和 libvirt 决定：

```bash
starctl guest snapshot create demo-vm before-upgrade
starctl guest snapshot list demo-vm
starctl guest snapshot show demo-vm before-upgrade
starctl guest snapshot revert demo-vm before-upgrade
starctl guest snapshot remove demo-vm before-upgrade
```

```bash
starctl guest graphics list demo-vm
starctl guest graphics add demo-vm vnc
starctl guest graphics add demo-vm spice
starctl guest console demo-vm
starctl guest viewer demo-vm > demo-vm.vv
```

只在需要新增显示设备时执行 `graphics add`。`console` 输出 VNC 网页控制台 URL，不会自动打开浏览器；`viewer` 输出供 virt-viewer 使用的配置。URL 或 `.vv` 文件可能包含显示连接密码，应按凭据保存。

## 5. 数据存储与文件

```bash
starctl datastore list
starctl datastore create datastore@04 --type dir
starctl datastore show datastore@04
starctl datastore xml datastore@04
starctl datastore refresh datastore@04
```

别名采用 `datastore@NN` 形式；先确认编号未使用。创建命令也接受 `04`，但后续查询建议使用完整别名或 UUID。`dir` 使用服务端配置的数据目录，不能通过 `--path` 指定任意本地目录。

创建 NFS 数据存储：

```bash
starctl datastore create datastore@05 --type netfs \
  --host 192.0.2.20 --path /exports/lightstar
```

这里名称后面的 `--host` 是 NFS 服务器主机；NFS 导出和宿主机挂载条件需要事先准备好。

```bash
starctl datastore stop datastore@04
starctl datastore start datastore@04
starctl --timeout 600 datastore upload datastore@04 ./installer.iso
starctl datastore volume list datastore@04
starctl datastore iso datastore@04
starctl --timeout 600 datastore volume download datastore@04 installer.iso > downloaded.iso
starctl datastore volume remove datastore@04 installer.iso
```

上传的路径相对于执行 CLI 的机器；在容器内执行时，文件也必须在该容器内可读。下载直接将文件字节写到 stdout，应重定向到文件；`--json` 不会把文件内容转换为 JSON。

删除操作要区分存储类型：

| 命令 | 目录型数据存储 | libvirt 管理的非目录池 |
| --- | --- | --- |
| `datastore remove <store>` / `datastore undefine <store>` | 取消注册，保留目录和文件 | 调用池停止、删除、取消定义；具体效果取决于存储后端 |
| `datastore clean <store>` | 仅允许清理空目录，并取消注册 | 会尝试删除池中的卷，再删除池；具有破坏性 |
| `datastore volume remove <store> <file>` | 删除指定文件，检查虚拟机及 backing image 引用 | 通过对应存储逻辑删除卷 |

不要将 `clean` 当作刷新列表；刷新用 `refresh`。

## 6. 虚拟网络

创建 NAT 网络并配置 DHCP 与 DNS，地址段应与现有网络不冲突：

```bash
starctl network create lab-net --bridge ltbrlab --mode nat \
  --address 10.77.0.1 --prefix 24 \
  --dns 8.8.8.8,1.1.1.1 --domain lab.local
starctl network show lab-net
starctl network leases lab-net
starctl network ports lab-net
starctl network xml lab-net
```

网络创建会立即启动，并设置自动启动。`--dhcp-range` 可重复指定，使用它时必须提供 `--address`；省略后在桥地址之后自动生成到广播地址之前（`10.77.0.1/24` 得到 `10.77.0.2-10.77.0.254`）。`--netmask` 可以替代 `--prefix`。`--dns` 接受逗号或空格分隔的上游 DNS 服务器，dnsmasq 会把外部查询转发给它们；`--domain` 设置本网络的 DNS 域名。省略 `--bridge` 时名称为 `ltbr` 加网络名最后最多 6 个字符；显式指定便于避免重名。

已创建网络的地址、前缀、DHCP 范围、DNS 服务器与 DNS 域名可以在 Dashboard 的网络详情页通过 **操作 → 编辑** 修改；名称与网桥不可改，保存活动网络会重启该网络生效。

隔离网络不指定 `--mode`：

```bash
starctl network create isolated-net --bridge ltbriso \
  --address 10.78.0.1 --prefix 24
```

桥接网络使用事先创建、尚未绑定其他虚拟网络的 Linux Bridge：

```bash
starctl bridge create br-uplink
starctl network create uplink-net --mode bridge --bridge br-uplink
```

`guest create --bridge` 和 `guest interface add` 使用的是网桥名（如 `ltbrlab`），不是虚拟网络名（如 `lab-net`）。当前不支持 Open vSwitch 虚拟网络。

```bash
starctl network leases
starctl network stop lab-net
starctl network start lab-net
starctl network remove lab-net
```

停止或删除网络会影响连接到它的虚拟机。CLI 还提供 `network undefine <network>`，同样会尝试停止并取消网络定义，不应视为只改元数据。

## 7. Linux Bridge、VLAN 与 VXLAN

桥接写操作需要管理员权限，目标服务还需要宿主机网络管理权限。以下使用专门的无地址测试接口 `eth-test`；不要替换成正在承载管理连接的接口。

```bash
starctl bridge list
starctl bridge create br-lab
starctl bridge show br-lab
starctl bridge stp br-lab on
starctl bridge add-member br-lab eth-test
starctl bridge remove-member br-lab eth-test
starctl bridge add-vlan br-lab eth-test 100
starctl bridge show br-lab
```

`add-member` 加入已有接口；`add-vlan ... 0` 加入整个父接口，`1–4094` 创建并加入 `<parent>.<vlan>` 子接口。相关接口不能配置 IP 地址；创建 VLAN 时会按需要将父接口置为 UP。

VXLAN 参数顺序为网桥、VXLAN 接口名、VNI、远端 IP、可选本地 IP、可选 UDP 端口：

```bash
starctl bridge add-vxlan br-lab vxlan100 100 192.0.2.11 192.0.2.10 4789
# 用 - 让服务端生成接口名；默认 UDP 端口为 4789。
starctl bridge add-vxlan br-lab - 200 192.0.2.12
```

要跳过本地 IP 并指定端口，可以传空字符串：`bridge add-vxlan br-lab vxlan300 300 192.0.2.13 '' 4789`。

`bridge show` 可查看成员、可用接口及转发表等信息。删除网桥前需移除其成员，并解除虚拟网络对网桥的占用：

```bash
starctl bridge remove-member br-lab eth-test.100
# 其余成员和虚拟网络占用都已解除后：
starctl bridge remove br-lab
```

LightStar 会记录并恢复自己创建的桥；外部网络管理器创建的桥仍由其管理。不要把“从桥移除成员”理解为一定删除对应 VLAN/VXLAN 接口。

## 8. 自动启动与恢复

```bash
starctl datastore autostart datastore@01 true
starctl network autostart lab-net true
starctl guest autostart demo-vm true
starctl --json guest show demo-vm
# 禁用时使用 false。
starctl guest autostart demo-vm false
```

自动启动设置由 LightStar 管理，libvirt 自身的 autostart 标志会关闭。启用标志不会立即启动已关机的虚拟机；需要立即启动时执行 `guest start`。

主机重启时，服务依次恢复宿主机网络、数据存储、虚拟网络、虚拟机。失败不会标记本轮启动完成，后续阶段会等待，恢复流程会重试。成功资源的进度会持久化，同一主机启动周期内不会因服务重启或其他资源重试而把它们再次拉起。首次导入旧自动启动配置时记录当前启动周期，从下一次主机启动开始应用。

CLI 暂无恢复队列查询或手动重试命令。排查可结合各资源的 `show`、服务日志以及配置目录中的 `autostart.json`、`autostart-progress.json`、`host.json`；目录型存储的自动启动配置在 `datastores.json` 中。

## 9. 脚本、导出与退出码

```bash
starctl --json guest list > guests.json
starctl --json datastore list > datastores.json
starctl audit
starctl audit --csv > audit.csv
```

默认列表通常是表格，详情和设备命令通常是格式化 JSON。`--json` 输出原始 JSON；XML、virt-viewer 配置、文件下载等命令仍输出对应格式。`--json` 不能与 `audit --csv` 同时使用。

装有 `jq` 时，可以按字段读取结果：

```bash
starctl --json guest list | jq -r '.items[] | [.uuid, .name, .state] | @tsv'
starctl --json guest show demo-vm | jq -r '.state'
```

| 退出码 | 含义 |
| --- | --- |
| `0` | CLI 命令成功；对关机等异步请求，还需查询状态确认最终结果 |
| `1` | HTTP、连接、资源解析、文件处理或其他执行错误 |
| `2` | 参数、命令或认证配置错误，包括无法从服务端哈希文件读取密码 |

错误写入 stderr，数据写入 stdout。上传或下载大文件可增加 `--timeout`；超时不代表服务端操作已回滚，重试创建或删除前先查询资源状态。批量创建通过 REST API `/api/v1/instance/batch` 完成，CLI 可用 `task show/list` 查看任务进度。

## 10. API Token、健康检查与任务

面向 CI 与自动化的 v1 接口；原有命令保持兼容，新增命令如下。按任务串联的完整
流程见[自动化工作流实战](automation.md)。

### 创建与使用 Token

```bash
starctl token create ci --scope instance-write --expires 24h

# 集群管理面接入节点：node-service 预设一次授予全部 node scope
starctl token create polarstar-node --scope node-service --expires 720h

# 管理面（PolarStar 10011）的 CI/AI token：cluster-read 只读，cluster-write 读写
starctl --url https://<manager>:10011 token create cluster-ci --scope cluster-read --expires 24h
starctl --url https://<manager>:10011 token create cluster-ops --scope cluster-write --expires 24h
# 在 PolarStar 上只授予目录读取、本账号环境管理和相关任务查询权限
starctl --url https://polarstar.example.com:10011 token create env-ci --group env-automation --expires 24h
# 输出中的 token 只显示一次，请立即保存
export LIGHTSTAR_TOKEN=lst_...
# 确认 env-ci 只有 catalog:r 和 env:rw
starctl --url https://polarstar.example.com:10011 --token "$LIGHTSTAR_TOKEN" token whoami
```

- 也可以使用全局参数 `--token`；设置后不再需要密码或会话。
- 权限组：`instance-read`（客户机实例只读，展开为 `instance:r`）、`instance-write`（客户机实例读写，`instance:rw`）、`catalog-read`（目录与部署密钥只读，`template:r`、`image:r`、`secret:r`）、`catalog-write`（目录与部署密钥读写，`template:rw`、`image:rw`、`secret:rw`）、`node-service`（节点联邦 + 管理面 Catalog 代理，`node:identity:r`、`node:facts:r`、`node:instances:r/rw`、`node:networks:r/rw`、`node:datastores:r/rw`、`node:catalog:r`、`template:r/rw`、`image:r/rw`、`secret:r/rw`）、`cluster-read`（管理面只读，`cluster:r`）、`cluster-write`（管理面读写，`cluster:r`+`cluster:rw`）、`env-automation`（环境自动化，`catalog:r`+`env:rw`）、`owner-admin`（管理面对齐 admin 的 `catalog:rw`、`image:rw`、`guest:rw`、`network:rw`，但只能管理 `owner` 为自己的资源，公开资源只读；可管理**本人账号**的 Codex/DeepSeek/codex-lb 认证，不能管理其他账号的认证）。Dashboard 显示实际能力名称；旧标识符 `ci-read`、`ci-write`、`admin-read`、`admin-write` 仍作为兼容别名接受。权限组可直接作为 `--scope` 或 `--group` 使用，也可与下面的细粒度 scope 混用（创建时展开并去重）；`token create` 会额外输出展开后的 scope 与匹配的 `groups`，`token list` 有 `GROUPS` 列，`token whoami` 同时显示 `groups` 与 scopes。
- scope 取值：`instance:rw`（默认）、`instance:r`、`template:r`、`template:rw`、`image:r`、`image:rw`、`secret:r`、`secret:rw`、`node:identity:r`、`node:facts:r`、`node:instances:r`、`node:instances:rw`、`node:networks:r`、`node:networks:rw`、`node:datastores:r`、`node:datastores:rw`、`node:catalog:r`、`cluster:r`、`cluster:rw`、`catalog:r`、`catalog:rw`、`env:rw`、`guest:rw`、`network:rw`、`admin`。`image:r`/`image:rw` 两端共用（节点镜像操作和管理面 owner 资源 token）。
- scope 强制点：实例写接口需要 `instance:rw`；镜像注册/删除需要 `image:rw`；模板创建/删除需要 `template:rw`；deploy-key secret 的读取需要 `secret:r`，创建/删除需要 `secret:rw`；节点 listener 的 Token 管理、legacy `/api/user/{name}/token` 以及 admin-owned 资源 token 的 Token 管理仍要求管理员且具备 `admin` scope；PolarStar 管理面 `/api/v1/token` 另允许 guest 密码会话/guest token 自助管理**自己账号**的 token（见下条与 §3.3.1）。`admin` scope 覆盖全部资源（只能签发给 admin 所属账号的 token）。管理面集群级读取用 `cluster:r`，读写用 `cluster:rw`（`cluster:rw` 同样只允许 admin 所属账号）。环境自动化只需 `env-automation`。`guest:rw`/`network:rw`/`catalog:rw` 用于管理面按 owner 授权的客户机、网络和目录（模板/密钥）操作。Codex/DeepSeek/codex-lb 认证按账号隔离：每个账号默认管理自己的记录；manager 上的 guest 密码会话和 `env-automation`（`env:rw`）/`owner-admin`（`catalog:rw`）guest token 可写/测试/导出/下载自己的认证，`cluster:r`/`catalog:r` 等只读 scope 只读自己的状态；管理其他账号需要管理员身份（admin 角色 + `admin` scope token 或管理员会话）并通过 `?user=<账号>` 指定；节点 listener 仍不允许密码 guest 管理 Codex 认证。读取状态可用 `catalog:r/rw`、`cluster:r/rw`、`secret:r/rw`、`env:rw`。
- `cluster-read`、`cluster-write`、`env-automation` 和 `owner-admin` 仅在 PolarStar（10011）签发。节点（10010）拒绝上述组及其 scope。PolarStar 拒绝节点专用组，如 `catalog-read` 和 `node-service`。
- **PolarStar 管理面 guest 所属账号的权限上限**：管理面 guest 的 token 只能拥有 `cluster-read`、`env-automation`、`owner-admin` 三组及其细粒度子集（`cluster:r`、`catalog:r/rw`、`env:rw`、`image:r/rw`、`guest:rw`、`network:rw`）；`cluster-write`（`cluster:rw`）与 `admin` scope 只允许 admin 账号名下的 token。`POST /api/v1/token` 与 `POST /api/user/{name}/token` 对 guest owner 的这类请求返回 422 `invalid_token`，存量违规 guest token 在认证时被拒绝（401/登录失败，相关会话失效）。Dashboard 新建 token 选择 guest 所属账号时隐藏并清除 **Cluster · read/write**。节点 listener（10010）上 guest 名下仍可签发节点侧 scope（`instance:*`、`template:*`、`secret:*`、`node:*`），但 `admin` scope 同样不得携带。`starctl token create` 创建的是调用者本人名下的 token（guest 调用者受自助规则限制）；管理员为其他账号签发请用 Dashboard 的所属账号选择或 API 的 `user` 字段。
- `catalog:r` 允许查询聚合模板、镜像和密钥公开信息；`catalog:rw` 还允许管理自己的模板/密钥和本人账号的 Codex 认证；`guest:rw`/`network:rw` 只能管理 owner 为自己的客户机/网络，公开资源只读（非 owner 的 public 客户机 typed action/delete 也被拒绝）。`env:rw` 允许管理所属账号的托管环境，并查询该账号的环境任务。权限组可以叠加。只跑环境自动化时，单独指定 `--group env-automation`，等价于 `--scope catalog:r --scope env:rw`。
- 镜像/模板的读接口对已认证身份开放；`template:r`、`image:r` 目前不改变读取权限，保留给未来的按资源读取隔离。secret 的读接口要求 `secret:r` 或 `secret:rw`。
- **guest 自助 token（仅 PolarStar 管理面）**：guest 密码会话和 guest-owned token 可以 `GET/POST /api/v1/token` 与 `DELETE /api/v1/token/{id}`，但只能看到、签发和吊销 owner 为自己的 token；`?user=<其他账号>`、body `user` 为其他账号或删除其他账号的 token 返回 403。guest 密码会话可签发 guest 允许的三组及其子集；guest token 进一步只能签发 scope 不超过自身的新 token（否则 403 `forbidden`），`admin`/`cluster:rw` 仍返回 422 `invalid_token`。节点 listener 与 `/api/user/{name}/token` 仍只允许管理员；admin-owned 但缺 `admin` scope 的 token 仍不能管理 token。Dashboard 为 guest 提供侧栏 **访问令牌** 页（`#/tokens`，只列自己的 token，预设按当前身份可签发范围过滤）；管理员仍使用 **用户 → 访问令牌**。

- **guest 自助环境/目录（仅 PolarStar 管理面）**：guest 密码会话可创建/查看/克隆/删除自己名下的环境（owner 固定为自己），可经管理面节点代理创建/删除自己的模板、镜像与部署密钥，下载自己的镜像数据/部署密钥公钥，对自己资源执行分发和设置 owner/public；他人资源不可写。部署密钥私钥材料不经通用节点代理暴露（非管理员统一 403，即使是 owner/public secret）。仍不能写节点/网络/存储/客户机、使用目录与环境预检以外的节点代理、删除任务历史；节点 listener 的密码 guest 仍只读。
- `token whoami` 读取当前 Token 的名称、owner、scope 与过期时间（`GET /api/v1/token/self`），非管理员 Token 也能用，便于 CI 自检。
- `token list` 只显示元信息（不含明文与哈希）；`token delete <id>` 立即吊销，吊销后携带该 token 的请求返回 401。管理员会话/带 `admin` scope 的 token 仍可管理所有账号的 token；guest 身份受上一条自助范围限制。

### 健康检查

```bash
curl https://127.0.0.1:10010/api/health   # 免认证，仅表示进程存活
starctl health                            # 认证，包含 libvirt 可达性与 token 数量
```

### 镜像与模板

`image register`、`image upload` 和 `image download` 支持 `--arch x86_64` 或
`--arch arm64`，也接受 `amd64` 和 `aarch64`。默认使用目标宿主机架构。旧版未标明架构的
镜像按 `x86_64` 处理。导出镜像保留客户机架构，分发镜像保留源镜像架构。

`guest create` 从模板或已登记的系统盘继承架构，显式指定的 `--arch` 必须与其一致。
使用 ISO 或空盘时默认跟随宿主机。相同架构使用 KVM，x86 节点可用 QEMU TCG 模拟
ARM64，ARM64 节点拒绝 x86 客户机。运行 ARM64 客户机需要 ARM64 QEMU 和 UEFI 固件。

```bash
# 注册数据存储里已有的镜像文件（qcow2 或 raw，自动校验格式与 sha256）
starctl image register ubuntu-arm64 --datastore datastore@01 --file ubuntu-arm64.img \
  --arch arm64 --os-family ubuntu --user ubuntu
starctl guest create arm-vm --image ubuntu-arm64 --cpu 2 --mem 2048 --start
starctl image register ubuntu-24.04 --datastore datastore@01 --file ubuntu.qcow2 \
  --os-family ubuntu --user ubuntu
starctl image list

# 把关机客户机的系统盘导出为独立 qcow2 并注册进镜像库（默认使用客户机名和
# 客户机磁盘所在的数据存储；linked clone 的 backing 链会被展平，客户机保持不变；
# 运行中的客户机返回 409 guest_active；大容量磁盘可加大全局 --timeout）
starctl image export golden-dev --guest my-dev \
  --os-family ubuntu --user ubuntu --disk vda

# 把本地文件流式上传到数据存储并注册（不用先 scp）
starctl image upload ubuntu-24.04 --datastore datastore@01 --local ./ubuntu.qcow2

# 先探测远程 URL 是否可达（HEAD，失败回退 GET 只读响应头；不可达退出码 1；
# 回环/链路本地/组播地址返回 422 url_not_allowed，私网镜像源仍允许）
starctl image preflight --url https://mirror.example/ubuntu.qcow2

# 提交异步下载：202 + taskId，用 task show 看进度，--wait 等到完成并打印镜像
starctl image download ubuntu-24.04 --url https://mirror.example/ubuntu.qcow2 \
  --datastore datastore@01 --file ubuntu.qcow2 --wait

# 注销记录；--purge 同时删除数据存储里的文件
starctl image delete ubuntu-24.04 --purge

# 基于镜像创建模板（默认 CPU/内存/初始用户，可加保护）
starctl template create ubuntu --image ubuntu-24.04 --network virbr0 --cpu 2 --mem 2048 --protected
starctl template list

# 从模板创建实例：linked 走 qcow2 backing，full 复制镜像；可带标签与启动
starctl guest create ci-123-1 --template ubuntu --clone linked --start --label ci-run=123

# 注入 SSH 公钥并等待 SSH 就绪（cloud-init → 可 ssh）
starctl guest create ci-123-2 --template ubuntu --start \
  --ssh-key ~/.ssh/id_ed25519.pub --cloud-user ubuntu --wait --timeout 180

# 单独等待/查询就绪状态
starctl guest wait ci-123-2 --timeout 180
curl -H "Authorization: Bearer $LIGHTSTAR_TOKEN" \
  https://127.0.0.1:10010/api/v1/instance/ci-123-2/status
```

cloud-init 参数：`--ssh-key` 可重复（路径或公钥字符串），`--cloud-user` 指定登录用户，`--hostname` 指定主机名，`--user-data <file>` 追加/覆盖 cloud-config。目标镜像需内置 cloud-init 与 sshd；宿主机需安装 `genisoimage` 生成 seed ISO（Docker 镜像已包含）。`guest wait` 依据 `state + IP + 22 端口可达` 判定就绪。

注意：从模板创建时不能再指定 `--disk`/`--disk-source`；额外磁盘用 `guest disk add` 追加。被实例或项目环境引用的模板在 `template list/show` 中自动显示 `protected=true`；全部引用解除后自动取消，手动保护仍保留。`template delete` 对这些模板需要管理员显式指定 `--force`。

### SSH 接入与端口映射

```bash
# 查看 SSH 接入信息：状态、IP、建议用户、ssh 命令、known_hosts 行、WebSSH 链接、现有映射
starctl guest ssh ci-123-1

# 把实例的 22 端口映射到宿主 9000+ 的可用端口（默认绑 0.0.0.0，即所有网卡）
starctl guest portmap list ci-123-1
starctl guest portmap add ci-123-1 --guest-port 22
starctl guest portmap add ci-123-1 --guest-port 22 --bind 0.0.0.0   # 也可指定某个宿主网卡地址
starctl guest portmap remove ci-123-1 <mapping-id>
```

- `guest ssh` 返回的 `knownHosts` 是当前客户机 sshd 的主机公钥（`known_hosts` 格式，非 22 端口写成 `[host]:port`）。客户机重装/重建后同一 IP 的主机密钥会变，客户端会报 `REMOTE HOST IDENTIFICATION HAS CHANGED`；此时先 `ssh-keygen -R <host>` 清掉旧记录，再连接确认新指纹。Dashboard 的 SSH 接入面板直接提供 known_hosts 条目和“复制主机密钥修复命令”按钮，一条命令完成删除旧条目 + 追加当前密钥（`GET /api/v1/instance/{id}/ssh` 与 `/api/v1/environment/{name}/ssh` 都以 `knownHosts` 字段返回）。
- `guest ssh` 的 `webssh` 地址可直接在浏览器打开，使用 sshy 在浏览器内完成端到端加密的 SSH 登录。登录页提供两种方式，认证成功后在浏览器内打开终端：
  - **密码**：输入实例内该用户的密码；
  - **私钥**：选择或粘贴 Ed25519 / RSA 私钥，签名在浏览器内完成，私钥不会上传到服务器。支持 OpenSSH、PKCS#1、PKCS#8 格式；带口令保护的私钥与 ECDSA 私钥暂不支持。
  用户名会从 WebSSH 链接的 `user` 参数预填（模板默认用户或手动地址中的用户）。服务端只允许公钥时登录页会自动切到私钥页，并提示服务器允许的认证方式；需要时仍可点“改用终端交互登录”回到 sshy 原生的终端提示登录。
- **镜像没有 cloud-init 时**：guest agent / DHCP 都拿不到地址，可手工录入 SSH 地址（仅 IP，可选端口与用户），之后 `guest ssh` / WebSSH / 端口映射都会用它：
  ```bash
  starctl guest address set app-dev --host 192.168.50.10 --port 2222 --user ubuntu
  starctl guest address show app-dev
  starctl guest address clear app-dev
  ```
  只有实例 owner 或管理员可以设置；WS 隧道授权也会把该手动地址视为合法目标。
- 每个映射可用 `--bind`（Dashboard 为“绑定地址”下拉框）选择本地监听地址：默认 `0.0.0.0`（所有网卡）；填 `127.0.0.1` 仅本机；也可填宿主某个网卡地址，仅在该网络暴露。默认与网卡地址都会对宿主机所在网络开放，请配合防火墙使用。
- 配置 `--public:host` 或 `LIGHTSTAR_PUBLIC_HOST` 后，端口映射与 ssh 命令会返回该外部地址；否则只返回 `127.0.0.1`，避免误暴露。该配置只影响返回的连接地址，不改变监听地址。
- 端口映射由服务进程内的用户态代理转发；服务重启或实例重启导致 IP 变化后需要重新创建（旧映射会自动清理）。实例删除时会清理其全部映射。
- 管理接口为 `/api/v1/instance/{id}/ssh` 与 `/api/v1/instance/{id}/portmap`，权限遵循实例归属（owner/admin）。

### 诊断、日志、漂移与证据包

```bash
# 环境侧判定：errorClass / stage / exitCode / envSide / suggestedAction
starctl guest diagnostics ci-123-1
starctl environment diagnostics app-dev

# 日志索引（sha256 / size / 首次出现时间）与内容
starctl guest logs ci-123-1
starctl guest log ci-123-1 console
starctl guest log ci-123-1 bootstrap --bytes 65536

# 持久化定义 vs 运行态的配置漂移
starctl guest diff ci-123-1

# 采集证据包：快照 + 脱敏 XML + 日志 + 就绪事实 + 诊断
starctl guest bundle ci-123-1 --reason ci-failure
starctl guest forensics ci-123-1      # 同一能力的 M7 名字
starctl guest bundles ci-123-1
starctl environment bundle app-dev
```

说明：

- 诊断只判定**环境侧**问题（磁盘丢失、启动超时、cloud-init 失败、无 IP、SSH 不通、引导超时）。克隆或 `postCreate` 非零退出会以 `envSide: false` 返回，业务归因仍由调用方负责；`pending: true` 表示还没到判定窗口。
- 日志索引来自宿主侧 `<guest>/console.log`，`bootstrap` 是其中的引导片段；下载响应头 `X-LightStar-SHA256` 可用于校验。`?bytes=` 默认 128 KiB、上限 4 MiB。
- `guest diff` 比较 `virsh dumpxml --inactive` 与运行态 XML，输出 `changes`（增删改）和 `checks`（guest agent、串口日志、cloud-init seed）。
- 证据包存放在 `<conf>/bundles`（可用 `--bundle:dir` / `LIGHTSTAR_BUNDLE_DIR` 迁移），客户机删除后仍保留，默认保留最近 200 个。XML 中的图形控制台口令会脱敏，cloud-init user-data 与 deploy key 不会写入。`guest bundle` 可能需要创建 domain 快照，因此要求 `instance:rw`；`instance:r` 只能读取。
- 对应的 REST 接口：`/api/v1/instance/{id}/diagnostics`、`/logs[/{name}]`、`/diff`、`/bundle`、`/forensics`，以及 `/api/v1/bundle[/{id}[/entries/{name}]]`。

### 项目环境（Secret + Environment）

```bash
# 1) 生成 deploy key；把输出的 public key 加到 git 仓库的 Deploy Keys
starctl secret create gh-deploy
starctl secret list

# 2) 创建项目环境：预检仓库 → 建客户机 → cloud-init 注入 key 并克隆 → 等待 SSH
starctl environment create app-dev --template ubuntu --clone full \
  --project-url git@github.com:acme/app.git --ref main \
  --secret gh-deploy --ssh-key ~/.ssh/id_ed25519.pub \
  --path /home/ubuntu/app --post-create "make setup" --wait

# 2a) 自动化脚本放独立仓库（项目仓库与 star/auto 仓库分离）
starctl environment create app-dev --template ubuntu \
  --project-url git@github.com:acme/app.git --ref main --secret gh-deploy \
  --auto-url git@github.com:acme/star-auto.git --auto-ref main \
  --auto-secret auto-deploy --auto-path /home/ubuntu/star-auto \
  --auto-dir .star/auto --ssh-key ~/.ssh/id_ed25519.pub --wait

# 2b) 复制已有环境：沿用模板、项目、Deploy Key、SSH 公钥与克隆方式，只换名字
starctl environment clone app-dev app-dev-2 --wait

# 3) 查看与访问
starctl environment list
starctl environment show app-dev
starctl environment ssh app-dev
starctl environment wait app-dev --timeout 300
starctl environment log app-dev            # 打印 clone 与 post-create 的输出
starctl environment log app-dev --follow   # 持续跟踪到 done/failed，失败时退出码非 0
starctl environment delete app-dev
```

说明：

- **实例模板提供镜像、CPU、内存与初始用户**：环境只补充项目与用户 SSH 公钥，避免和 Create Guest 重复配置；`--clone linked|full` 单独选择盘克隆方式，默认 `linked`（完整克隆不依赖模板镜像的 backing file，便于独立保留环境）。
- 创建前会在宿主机执行 `git ls-remote` 预检 URL 与凭据，失败直接返回 422，不创建客户机。
- 分支、标签和 Gerrit 补丁共用 `project.ref`。指定补丁时，单节点使用 `--ref refs/changes/18/98518/1`，集群使用 `--project-ref refs/changes/18/98518/1`。节点预检完整引用，客户机通过 `git fetch` 拉取并检出该补丁。独立自动化仓库的 `--auto-ref` 也支持相同格式。
- REST API 可加 `?async=true`：立即返回 202 与 `taskId`，使用 `GET /api/v1/task/{id}` 或 `starctl task show <taskId>` 查看 `environment.create` 的目标、阶段、进度和错误。Dashboard 的 New Environment 使用此模式；不加参数的同步 API 和现有 CLI 创建流程保持兼容。
- 兼容旧调用：仍可用 `--image/--cpu/--mem`，但新用法应使用 `--template`（两者不能同时传）。
- `environment clone <source> <new-name>` 调用 `POST /api/v1/environment/{name}/clone`：复制源环境的模板/镜像、clone 方式、项目（URL/ref/path/postCreate/auth）与 SSH 公钥，新环境重新 clone 仓库并跑引导；客户机磁盘不复制，源环境保持不变。
- deploy key 由服务端生成并以 AES-GCM 加密保存在 `secrets.json`（主密钥为 `secret.key`）；API 只返回公钥，私钥不外泄。
- Deploy Key 的读（列表/下载公钥）需要 `secret:r`，创建/删除需要 `secret:rw`；`admin` scope 覆盖两者。这样 CI Token 不必拿 `admin` 也能管理自己的 deploy key。
- cloud-init 在首次启动时写入 deployment key、`known_hosts` 并克隆项目仓库；配置 `--auto-url` 时再克隆独立自动化仓库（`--auto-ref/--auto-path/--auto-dir/--auto-secret`，路径默认在登录用户 home 下的 `star-auto`（root 为 `/root/star-auto`），脚本目录默认先找 `.star/auto` 再回退仓库根目录；**省略 `--auto-secret` 时沿用 `--secret` 的项目部署密钥**），deploy key 会安装到登录用户的 `~/.ssh/lightstar_deploy_key`（自动化仓库单独 key 为 `lightstar_auto_deploy_key`）并保留；`--post-create` 在项目仓库目录内执行，此时 `AUTO` 指向自动化脚本目录。
- `--post-create` 支持多行，Bash/zsh 示例：`--post-create $'sudo apt install -y make\nmake test'`。各行在同一 shell 中以初始用户依次执行，失败即停止；bootstrap 退出时只清理 `/var/lib/lightstar-bootstrap` 下的暂存副本，`~/.ssh` 下已安装的 Deploy Key 保留。
- 默认 postCreate 在运行项目的 `.star/auto` 阶段脚本之前，会尽力执行官方安装脚本 `curl -fsSL https://chatgpt.com/codex/install.sh | sh` 安装 Codex CLI（`codex`，写入登录用户的 `~/.local/bin/codex`，无需 Node.js/npm），失败只在引导日志中告警，不阻塞 clone 与用例；设置 `LIGHTSTAR_HARNESS_INSTALL=0` 可跳过。DeepSeek 与 codex-lb 不单独安装 CLI，而是作为 Codex 的模型后端。自定义 `--post-create` 会取代默认 runner，因此不会自动执行这一步。
- 默认 postCreate 在 `case` 阶段完成并执行 `post` 收尾之后，调用 `codex exec` 复核引导与测试日志：以 `--dangerously-bypass-approvals-and-sandbox` 运行（最高权限），但 prompt 只允许验证测试结论、分析失败原因，禁止修改源码、测试、日志或产物，唯一允许写入的是项目仓库内的 `.star/ai-report.md`；报告结论为 `AGREE` / `DISAGREE` / `UNCONFIRMED`，测试失败时先列出具体的失败 case/测试名称清单，再按清单逐个 case 输出错误输出、直接原因、根因判断（区分证据与推测）和排查/修复建议，并引用日志证据。测试 `RESULT` 与退出码不受分析影响，分析失败只告警。`prepare`/`build` 失败导致 `case` 未执行时不会启动分析。`LIGHTSTAR_ANALYZE=0` 关闭分析，`LIGHTSTAR_TIMEOUT_AI` 控制超时（默认 1800 秒），codex 输出写在 `$HOME/star-ai.log`（`LIGHTSTAR_AI_LOG` 可覆盖）。
- `environment ... --wait` / `environment wait` 以 SSH 可达为就绪标准；克隆完成与否不在 ready 中体现，用 `environment log` 查看克隆与 `--post-create` 的实际输出（`GET /api/v1/environment/{name}/log`）。
- `environment log` 从宿主侧串口控制台日志读取：每个客户机在数据存储目录下保留 `<guest>/console.log`（实例 XML 中的 `<serial><log .../></serial>`），引导脚本把 clone/创建后命令的输出和阶段标记写进串口，因此不依赖客户机内的 agent 或 SSH。客户机尚无输出时返回 `state=pending`；早期创建、没有串口日志的客户机返回 409 `console_log_unavailable`，重建环境即可。
- 服务端需要 `git`、`ssh-keygen`（openssh-client）与 `genisoimage`（或 `mkisofs`/`xorriso`）；客户机镜像需要 cloud-init 与 sshd，bootstrap 会用 cloud-init 安装 `git`；引导日志走串口控制台，不要求镜像内装 agent。
- 目前只支持 SSH deploy key 认证；公开仓库可不带 `--secret`。PAT/用户自带私钥留到后续阶段。
- 安全提示：cloud-init seed ISO 会随实例保留到删除，其中包含 deploy key 与 catalog 同步的 Agent 认证；同时 bootstrap 会把 key 安装到登录用户 `~/.ssh` 下并保留。请使用只读、可轮换的 Deploy Key，并在环境销毁后确认清理。

### Agent 认证（Codex / DeepSeek / codex-lb）

Codex 认证（Codex API Key 或 auth.json、DeepSeek、codex-lb）**按账号**保存在独立的 catalog 配置中（`catalog.json` + `catalog.key`，格式 `{"version":2,"owners":{<账号>:<记录>}}`；旧单账号格式加载为 admin 的记录）。每次创建环境或重新引导时写入该环境 owner 账号的记录到登录用户 home，早于 clone 与 postCreate；owner 未配置时不注入、不回退到 admin 或节点 catalog。每个账号的三个提供方可以同时配置，该账号的 `active` 字段决定 bootstrap 使用哪一个；只安装 active 提供方的文件。

| 提供方 | 保存内容 | 客户机落点 |
| --- | --- | --- |
| Codex | API Key（`authMode=apikey`）或 `~/.codex/auth.json` 原文（`authMode=authjson`） | API Key 模式生成 `~/.codex/auth.json`（`auth_mode=apikey`）和 `~/.codex/config.toml`（`model_provider=codex-api`、`requires_openai_auth=true`）；auth.json 模式写入原文，并用 `config.toml` 设置 model/think。两者都会写入所选模型和思考模式。 |
| DeepSeek | API Key、服务器地址、模型、思考模式 | `~/.codex/config.toml` 中 `[model_providers.deepseek]` 的 `experimental_bearer_token`，以及 `~/.codex/models.json` 模型目录 |
| codex-lb | Token、服务器地址、模型、思考模式 | `~/.codex/config.toml` 中 `[model_providers.codex-lb]` 的 `experimental_bearer_token` |

默认值：Codex API Key 模式 `base_url = "https://api.openai.com/v1"`、`model = "gpt-6.3-astra"`；DeepSeek `https://api.deepseek.com/`、`deepseek-flash`；codex-lb `http://codex.easystack.cn:2455/backend-api/codex`、`gpt-6.3-astra`。三者默认 `model_reasoning_effort = "high"`，模型名可输入自定义值；思考模式可填 `minimal|low|medium|high|xhigh|max|ultra`，Dashboard 会按后端给出常用选项（DeepSeek 默认列出 `low/high/max`，Codex/codex-lb 列出 `low/medium/high/xhigh/max/ultra`）。服务器地址留空使用默认地址；只修改地址、模型或思考模式而不填新 key 时保留已保存凭据。

首次保存且尚未选择默认时，自动把该提供方设为 `active`；之后保存其他提供方不会改变默认。清除非默认提供方不影响默认；清除默认提供方时自动回退到另一个已配置提供方，全部清除后默认才为空。bootstrap 只安装 active 提供方的认证/配置，并清理本功能写入的旧 `auth.json`（通过 `.lightstar-auth.managed` 标记）、`config.toml` 和 `models.json`；用户自行创建且无标记的文件不受影响。生成的 `config.toml` 同时写入 `[projects."<项目检出路径>"]` 与 `trust_level = "trusted"`，让 Codex 信任项目仓库目录并可直接加载项目级配置。Codex 不安装 `dsh`。

```bash
# Codex API Key（推荐）或 auth.json 原文；默认读取 ~/.codex/auth.json
starctl catalog auth set-codex --auth-mode apikey --api-key "$OPENAI_API_KEY" \
  --base-url https://api.openai.com/v1 --model gpt-6.3-astra --reasoning-effort high
starctl catalog auth set-codex --file ~/.codex/auth.json --model gpt-6.3-astra --reasoning-effort high
# 后端 API Key / Token；也支持 --file 或环境变量 DEEPSEEK_API_KEY / CODEX_LB_TOKEN
starctl catalog auth set-deepseek --api-key "$DEEPSEEK_API_KEY" \
  --base-url https://api.deepseek.com/ --model deepseek-flash --reasoning-effort high
starctl catalog auth set-codex-lb --api-key "$CODEX_LB_TOKEN" \
  --base-url http://codex.easystack.cn:2455/backend-api/codex --model gpt-6.3-astra --reasoning-effort high
starctl catalog auth use codex|deepseek|codex-lb
starctl catalog auth show
starctl catalog auth clear codex|deepseek|codex-lb
```

- Dashboard：PolarStar 的 **资源目录 → Codex 认证**（`#/catalog?tab=auth`）按账号展示三个配置卡片，均可保存/清除；管理员身份（管理员会话或 admin 角色 + `admin` scope token）在顶部有 **Codex 认证账号** 选择器，可切换并代管任意账号，其他身份只能操作自己的记录。每个账号的 **默认认证方式** 单选只列出已配置项，点选即保存该账号的默认。Codex 卡片可在 API Key 与 auth.json 之间切换（auth.json 支持文件上传/粘贴），三个卡片都可编辑服务器地址、模型和思考模式；输入只写不回显。每个卡片提供 **测试后端** 按钮（Codex 仅在 API Key 模式显示），用当前表单值（凭据留空用已保存 key，地址留空用保存值/默认地址）发送最小流式 Responses API 请求并显示结果，不会保存或修改 catalog。每张写权限卡片都提供 **下载配置** 按钮（已配置时可用），下载所选账号该提供方当前已保存设置对应的 `~/.codex` 文件包 `lightstar-codex-auth-<provider>.zip`（Codex：`auth.json` + `config.toml`；DeepSeek：`config.toml` + `models.json`；codex-lb：`config.toml`），内容取自 bootstrap 对同一设置的渲染结果（config.toml 不含项目信任项，auth.json 为保存的原文），解压到本机 `~/.codex` 即可使用；下载不使用表单中未保存的修改，也不受默认认证方式影响。manager 上的 guest 密码会话和拥有 `env:rw`（环境自动化）或 `catalog:rw`（所属资源 · 读写）的 guest token 管理自己的认证；`cluster:r`/`catalog:r` 等只读 token 只显示自己的状态摘要；节点 listener 的密码 guest 不显示/不能管理 Codex 认证。
- 权限：每个账号默认管理自己的记录；读取自己的状态接受 `catalog:r/rw`、`cluster:r/rw`、`secret:r/rw`、`env:rw`；写入/清除/默认切换/测试/导出/下载自己的记录需要 `env:rw` 或 `catalog:rw`（节点 `secret:rw`）或 admin scope/管理员会话；PolarStar 管理面的 guest 密码会话可管理自己的记录；管理其他账号（`?user=<账号>`）需要管理员身份（管理员会话或 admin 角色 + `admin` scope token）；节点 listener 的密码 guest 会话仍返回 403。
- API：`GET /api/v1/catalog/auth`、`PUT /api/v1/catalog/auth/active`、`PUT|DELETE /api/v1/catalog/auth/{codex,deepseek,codex-lb}`、`POST /api/v1/catalog/auth/{codex,deepseek,codex-lb}/test`、`GET /api/v1/catalog/auth/{codex,deepseek,codex-lb}/download`、`GET /api/v1/catalog/auth/export` 均接受可选 `?user=<账号>`；省略时操作调用者自己，指定其他账号需要管理员身份（目标不存在返回 422 `unknown_user`）。`/export` 返回目标账号三个提供方的明文/设置和 `active`；`/download` 返回 `lightstar-codex-auth-<provider>.zip`（`Content-Type: application/zip`，`Content-Disposition: attachment`），压缩包根目录是该提供方 bootstrap 会写入的 `auth.json`/`config.toml`/`models.json`（内容取自 bootstrap 对已保存设置的渲染结果，config.toml 不含项目信任项，auth.json 为保存的原文），提供方未配置时返回 404 `auth_not_configured`；`test` 返回 `{ok,provider,model,reasoningEffort,baseUrl,latencyMs}`，后端失败为 502 + `error`，不修改 catalog。Codex PUT body 支持 `{"authMode":"apikey|authjson","apiKey"...}` 或 `{"authMode":"authjson","content":"..."}`，并可选 `baseUrl`、`model`、`reasoningEffort`；DeepSeek/codex-lb 的 PUT body 支持 `{"apiKey":"...","baseUrl":"...","model":"...","reasoningEffort":"..."}`。
- 凭据值以 AES-GCM 加密存储在 `catalog.json`，主密钥 `catalog.key`（模式 0600）；状态接口不返回凭据本身，只有具有写权限的 `/export` 和下载配置接口返回凭据明文。API Key/Token 必须单行、无空白且不含双引号/反斜杠；模型必须单行且不含空白/双引号/反斜杠；base URL 必须是绝对 http(s) 地址且不含用户名密码、空白或控制字符；思考模式必须在上面的支持列表内。
- 环境使用 owner 自己的认证：节点创建的本地环境读取节点 catalog 中 `environment.Owner` 的记录；PolarStar 创建的集群环境把环境 owner 的认证/设置和默认项随节点创建请求下发（即使为空也显式下发），owner 未配置时不再回退到 admin 或节点 catalog；PolarStar 托管的 bootstrap rerun 同样下发 owner 的当前记录（含空记录），且 owner 快照读取失败时该次代理 rerun 直接失败（不会回退到节点 catalog）。节点本地 rerun 读取环境 owner 的节点 catalog 记录。新建环境在首次引导时安装，重新引导会重新读取当前认证值；只写入该账号的 `active` 提供方，并清理本功能写入的旧文件；未配置的 owner 会清理本功能托管的旧文件。认证文件在 bootstrap 的 clone/postCreate 之前就位。`starctl catalog auth ...` 操作调用者（通常为 admin）自己的记录；管理其他账号的认证请用 Dashboard 的账号选择器或 API 的 `?user=`。
- 升级与回滚：升级前的全局认证记录会加载为 admin 的记录；升级前依赖全局认证的 guest 属主环境，在 guest 配置自己的认证前不会获得 Codex 认证（先让 guest 配置认证，或把环境改为 admin 属主）。`catalog.json` 的 v2 格式不能被旧版二进制读取，回滚旧镜像前必须同时恢复升级备份中的 `catalog.json`（回滚会丢失升级后新增的按账号认证）；否则旧版会显示无认证，并在下次写入时覆盖按账号记录。
- 后端测试（`*/test`）允许请求任意绝对 http(s) 地址（包括内网/回环）；具备自身写权限的 guest token 也可以测试自己的认证，这是既有探测能力的扩展；该操作不保存配置。

### 标签、幂等与批量（REST v1）

- 创建实例时可在 JSON 中携带 `labels`；列表用 `?label=ci-run=123,stage=test` 过滤；按名查询 `GET /api/v1/instance/by-name/<name>`。
- 写接口支持 `Idempotency-Key` 请求头：同 key 同 body 返回首次结果，同 key 不同 body 返回 409。
- 批量创建：`POST /api/v1/instance/batch` 返回 202 与 `taskId`，用 `starctl task show <taskId>` 查看进度、失败原因与已创建实例。

```bash
starctl task list
starctl task show <taskId>
starctl task delete <taskId>
```

`task delete` 对应 `DELETE /api/v1/task/{id}`，仅删除已完成或失败的任务记录，保留已创建的实例和项目环境；等待中、执行中的任务返回 409 `task_active`。任务所有者或管理员可删除，Token 需要 `instance:rw` 或 `admin` scope。删除结果会持久化；持久化失败时返回错误并保留记录。任务在服务重启后恢复，未完成任务会标记为失败；事件仅保存在进程内。实例最终状态以 `guest show` 或 REST API 查询为准。

## 11. 集群管理（PolarStar）

PolarStar 是独立的集群管理面（默认监听 10011）。`starctl cluster …` 只连接管理面，不直连节点；节点自身的命令（`guest`/`network`/`datastore` 等）仍指向节点 10010。集群级操作可使用管理员会话或带 `cluster:r`/`cluster:rw` 的用户 token。只跑环境自动化时使用 `env-automation`。

```bash
# 管理员会话
starctl --url https://<manager>:10011 --user admin --password '<password>' cluster node list

# 用户 token：cluster-read/cluster-write 预设组，或细粒度 cluster:r / cluster:rw
export LIGHTSTAR_TOKEN=lst_...
starctl --url https://<manager>:10011 --token "$LIGHTSTAR_TOKEN" cluster instances
```

### 节点登记与认证

```bash
# 标准节点：service token（节点侧 starctl token create polarstar-node --scope node-service）
starctl --url https://<manager>:10011 cluster node add --name node-a \
  --url https://10.0.0.11:10010 --token lst_xxx --label site=sh-a

# 自签名/实验证书：只对这一个节点跳过 TLS 校验（仅 https 节点可用）
starctl --url https://<manager>:10011 cluster node add --name node-a \
  --url https://10.0.0.11:10010 --token lst_xxx --insecure

# 2.0.1 老节点：用节点管理员 Basic 凭据登记，只读接入
starctl --url https://<manager>:10011 cluster node add --name node-old \
  --url https://10.0.0.12:10010 --auth legacy_basic --username admin --password '<node-password>'
```

- `--auth service_token`（默认）用 Bearer token；`--auth legacy_basic` 用 HTTP Basic，只用于没有联邦面的 2.0.1 节点，接入成功时状态为 `legacy`、只读：manager 通用代理仅允许 `GET/HEAD` 且限节点 `/api/`，代理写请求返回 409 `node_read_only`；节点没有联邦写接口，typed 集群写会以 `capability_missing` 失败。`--token` 与 `--auth legacy_basic` 不能同时使用。
- `--insecure` 按节点保存，只对 `https://` URL 生效；不指定时沿用 PolarStar 进程的 `-cluster:insecure`（实验兜底）。生产建议给 PolarStar 配置 `-cluster:ca`。
- 注意区分：`cluster node add`/`update --insecure` 是**命令参数**，写入节点注册表、只作用于 manager→该节点的调用；全局 `starctl --insecure`（默认 true）只影响 starctl 连接管理面/节点本身的 TLS 校验，两者互不替代（全局校验用 `--verify` 或 `--insecure=false` 开启）。
- `cluster node update <name> …` 只发送显式给出的字段：`--insecure=false` 恢复证书校验；`--token`/`--password` 留空保留原凭据；`update` 还接受 `--role`、`--tenant`、`--capacity-cpu/--capacity-mem/--capacity-disk`（申报值，供展示与后续放置参考）。
- `cluster node list` 显示名称、URL、认证方式、INSECURE、生命周期状态等；`cluster node show` 显示 role/tenant/capacity/reserved、labels 与凭据 ID。

```bash
starctl --url https://<manager>:10011 cluster node list
starctl --url https://<manager>:10011 cluster node show node-a
starctl --url https://<manager>:10011 cluster node facts node-a   # legacy 节点无 facts，只有 /api/health 探测结果
starctl --url https://<manager>:10011 cluster node probe node-a
```

### 生命周期动作

```bash
starctl --url https://<manager>:10011 cluster node drain node-a
starctl --url https://<manager>:10011 cluster node undrain node-a
starctl --url https://<manager>:10011 cluster node maintenance node-a --enabled=true
starctl --url https://<manager>:10011 cluster node maintenance node-a --enabled=false
starctl --url https://<manager>:10011 cluster node quarantine node-a
starctl --url https://<manager>:10011 cluster node release node-a
```

- 这些是**管理面状态**：`drain` 只改状态，不迁移、不阻断既有资源；放置联动属 P2，当前没有实际调度影响。
- `maintenance` 期间聚合读继续，资源写（typed 写与通用代理）返回 409 `node_maintenance`；生命周期动作本身仍可用。
- `quarantined` 期间该节点不参与代理与聚合读，聚合结果标记 `partial` 并带 `node_quarantined`；排查后用 `release` 解除。
- `disable`/`enable` 仍然完全停用/恢复探测与聚合；`remove` 只注销注册表，不删除节点数据；节点仍上报实例时返回 409 `node_has_instances`，需显式 `remove <name> --force` 才注销。

### 集群环境（Phase A–C）

集群环境由 manager 托管：创建请求立即返回 `ct-` 任务，manager 负责放置（可显式 `--node`，否则选一个就绪且具备模板/镜像的节点），节点侧同步创建客户机。Phase B1 起支持多成员；VXLAN 网络建议先在 PolarStar **Create Network** 创建并在 Catalog 模板中选择，`--vxlan` 作为环境私有网段的兼容入口仍可用。详见[多节点自动化与拓扑环境](automation-multi-node.md)。

```bash
# 创建：返回 cluster task id（ct-...）与 state；--json 输出原始 202 响应
starctl --url https://<manager>:10011 cluster environment create --name app-dev \
  --template ubuntu-24.04 --project-url git@github.com:acme/app.git \
  --project-ref main --secret repo-key --ssh-key ~/.ssh/id_ed25519.pub \
  --cpu 4 --mem 4096

starctl --url https://<manager>:10011 cluster environment list  [--node <name>] [--limit N] [--offset N]
starctl --url https://<manager>:10011 cluster environment show app-dev
starctl --url https://<manager>:10011 cluster environment delete app-dev
starctl --url https://<manager>:10011 cluster environment clone app-dev --name app-dev-2

# 两个节点上的双成员 + 10.88.0.0/24 共享 VXLAN 网段
starctl --url https://<manager>:10011 cluster environment create --name mesh \
  --template ubuntu-24.04 --project-url git@github.com:acme/app.git \
  --member client@node-a --member server@node-b --vxlan 10.88.0.0/24
```

- `env-automation` 可创建、列出、查看、克隆和删除所属账号的托管环境。管理员会话或 `cluster:rw` 可管理全部环境，`cluster:r` 可读取全部环境。
- `create` 参数：`--name`、`--project-url` 必填；`--template` 与 `--image` 二选一（优先 `--template`）；可选 `--node`、`--clone linked|full`、`--project-ref`、`--project-path`、`--post-create`、`--secret`（节点上已存在的 deploy key 名）、`--ssh-key`（可重复，公钥文本或公钥文件路径）、`--cpu`、`--mem`（MiB，作为资源提示）、`--member <name[@node]>`（可重复，替代隐式成员并可指定节点）、`--vxlan <IPv4-CIDR>`（声明一个共享 `vxlan-mesh` 网段，名称 `lab`、MTU 1450）。
- `create`/`clone` 打印 `ct-` 任务 ID 与 `state`；任务进度可用 `curl -H "Authorization: Bearer $LIGHTSTAR_TOKEN" https://<manager>:10011/api/v1/cluster/tasks/<ct-id>` 查看（CLI 暂未提供 `cluster tasks` 子命令）。
- `delete` 没有 `--force`；环境仍在创建中时 manager 返回 409，命令会把原因打印到 stderr，稍后重试即可。`clone` 沿用源环境的节点/模板/项目/SSH key，并创建新的 `ct-` 任务；源环境有共享 VXLAN 网段时会复制网段定义但重新分配 VNI/IP。`show` 输出网段名/VNI/前缀/MTU 和成员 `PRIVATE-IP`。
- **命令区分**：`cluster environments`（复数、无子命令）仍是旧的**节点本地环境聚合只读列表**；`cluster environment <action>`（单数）才是 Phase A 的**托管集群环境** CRUD。
- 当前推荐流程是在 PolarStar **Create Network** 创建 VXLAN 网络，并在 Catalog 模板中选择该网络；环境成员由模板自动挂网并静态分配 IP。`cluster environment create --vxlan` 仍保留为环境私有网段的兼容入口；`links[]`、多网段、拓扑编辑器和 OpenLAN 尚未实现，见[多节点自动化与拓扑环境](automation-multi-node.md)。

### 聚合视图与单实例查询

```bash
starctl --url https://<manager>:10011 cluster instances  [--node node-a] [--limit N] [--offset N]
starctl --url https://<manager>:10011 cluster environments [--node node-a] [--limit N] [--offset N]
starctl --url https://<manager>:10011 cluster health

starctl --url https://<manager>:10011 cluster instance get <uuid> [--node node-a]
starctl --url https://<manager>:10011 cluster instance by-name <name> --node node-a
```

- 聚合读在不可达/legacy 节点上返回 `partial`，命令会打印每节点错误；加全局 `--json` 可拿到完整 `metadata`/`errors`。
- `cluster instance get` 省略 `--node` 时按 UUID 跨节点解析，重复 UUID 返回 409 `ambiguous_uuid`；`by-name` 的名称是节点作用域，必须带 `--node`，否则 409 `ambiguous_name`。
- 其余资源的写操作走通用代理路径 `/api/v1/nodes/{node}/proxy/api/...`、`/proxy/ext/...`（`Idempotency-Key` 与 `X-LightStar-Request-Id` 透传）；目前 CLI 只提供上面的集群读取命令与节点管理命令，未按资源逐个封装。

## 12. 常见问题

| 现象 | 检查方式 |
| --- | --- |
| `server passwords are hashed` | 提供真实密码或独立客户端凭据文件，不要使用服务端哈希作为密码 |
| `Authorization Required` / HTTP 401 | 核对账号密码；升级或改密后更新客户端凭据 |
| `Request not allowed` / HTTP 403 | 核对账号类型及服务器权限规则；桥接管理需要管理员 |
| 证书校验失败 | 核对 URL 主机名、证书有效期及客户端信任的 CA；确认使用的是 HTTPS 地址 |
| 连接被拒绝或 HTTP/HTTPS 不匹配 | 核对 `--url`、监听地址、10010 端口以及服务是否启用了证书 |
| `<name>: not found` | 在相同 `--url` 下执行对应 `list`；使用返回的名称或 UUID |
| `guest must be inactive before removal` | 请求关机后查询状态；`--force` 会先强制停止再删除 |
| 桥无法删除或成员无法加入 | 查看 `bridge show`，检查成员、IP 地址和虚拟网络占用 |
| VF 已占用或无法确认占用 | 先解除原虚拟机绑定；查询失败时检查 libvirt 和虚拟机 XML，恢复后再试 |
| 开机后资源未启动 | 查看服务日志及网络/存储状态；依赖失败会阻止后续启动阶段 |
| `expected ...` 或选项未生效 | 检查全局选项是否位于命令前、创建选项是否位于资源名称后 |
| `node_maintenance` / `node_quarantined` | 用 `cluster node show <name>` 查看生命周期状态；maintenance 下只允许读与生命周期动作，quarantined 需 `cluster node release <name>` 解除 |
| `node_read_only` / legacy 节点写操作失败 | `legacy_basic` 节点只读：manager 代理写返回 409 `node_read_only`，typed 写因节点无联邦面返回 `capability_missing`；升级节点后改用 service token 登记，或经节点 10010 本地操作 |
| `insecure only applies to https node urls` | `--insecure` 只适用于 `https://` 节点 URL；HTTP 节点无需该参数 |

安装与部署参见 [项目 README](../README.md)、[容器部署指南](../docker/README.zh-CN.md) 和 [原生安装指南](../dist/README.zh-CN.md)。
