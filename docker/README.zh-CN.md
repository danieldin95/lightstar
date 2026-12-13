[English](README.md) | [简体中文](README.zh-CN.md)

# 将 LightStar 容器化

LightStar 是一个单一的静态 Go 二进制文件，负责渲染 SPA、暴露 REST API 并
驱动 libvirt。它**不**链接 libvirt：每个操作都执行
`virsh --connect <uri> ...`（见 `pkg/virsh`）。这决定了它能够以何种方式
容器化。

有两种形态，成本差异非常大：

| 形态 | 容器内运行的内容 | 适用场景 |
| --- | --- | --- |
| **A. 客户端**（推荐） | lightstar + virsh | 生产环境，与已有的 libvirtd 并存 |
| **B. 一体化（all-in-one）** | lightstar + libvirtd + qemu | 演示、CI、一次性宿主机 |

镜像里还包含 `polarstar`，即多节点场景下的集群管理面。它不是第三种形态：
同一个镜像以管理面角色启动（`LIGHTSTAR_ROLE=polarstar`），不依赖 libvirt，
部署方式见下文《PolarStar：集群管理面容器》。

本文件其余部分先描述形态 A，再说明 PolarStar 管理面；形态 B 仅在末尾给出
草图。

## 形态 A：客户端容器

```
┌──────────────── container ────────────────┐
│ lightstar ── virsh ──┐                     │
└──────────────────────┼─────────────────────┘
                       │ /var/run/libvirt/libvirt-sock
┌──────────────────────┼──────── host ───────┐
│ libvirtd ────────────┘                     │
│   ├── qemu:///system  VMs                  │
│   ├── networks, storage pools              │
│   └── VNC/SPICE on 127.0.0.1:59xx          │
└────────────────────────────────────────────┘
```

### 容器需要什么，以及为什么

| 需求 | 原因 |
| --- | --- |
| 镜像中提供 `libvirt-clients`（virsh） | 每次 API 调用都会通过 shell 调用它 |
| `iproute2` 和 `NET_ADMIN` | 管理员可以在宿主机网络命名空间中管理 Linux 网桥 |
| 挂载 `/var/run/libvirt/libvirt-sock` | `qemu:///system` 通过该套接字连接 |
| 宿主机网络命名空间 | UI 通过 `/ext/ws/graphics` 将控制台代理到 qemu 的 VNC/SPICE 端口，该端口监听回环地址 |
| 数据存储路径以**相同**路径挂载 | 域 XML 保存宿主机路径；ISO 上传会写入存储池目录 |
| 挂载 `/lightstar` | 数据存储 `01` 位于 `/lightstar/datastore/01`。客户机磁盘路径在 LightStar 与 libvirt 中必须一致 |
| `/etc/lightstar` 可写 | `history.json` 和 `session.json` 会被定期重写 |
| `/var/lightstar/cert` 包含 `crt` + `key` | 可选，将监听器切换为 HTTPS |
| 容器内为 root | 套接字权限为 `root:libvirt 0660`；否则请映射 libvirt 的 GID |

容器可以使用 `--network host --cap-add NET_ADMIN` 管理 Linux 网桥。虚拟机与
虚拟网络操作仍由 libvirt 通过其控制套接字处理。Linux 网桥变更会应用到正在
运行的内核。需要重启后仍然保留的设置，请使用节点的网络配置。

### 构建

```bash
docker build -f docker/Dockerfile -t lightstar:2.0.2 .
```

构建阶段使用 vendor 中的依赖（`-mod=vendor`），并设置 `CGO_ENABLED=0`。
运行时镜像包含服务端、`startctl` CLI、`virsh`、`qemu-img` 和静态资源。运行
`docker exec lightstar startctl --help` 可查看可用命令。
[startctl CLI 指南](../docs/cli.md)涵盖凭据、容器内执行、资源管理和故障排查。

LightStar 在其配置目录下的 `datastores.json` 中记录目录数据存储。首次启动时，
它会就地导入标准的 libvirt 编号目录存储池，并保留其 UUID 和磁盘路径。已有的
libvirt 存储池定义会保留以便回滚。NFS 及其他受支持的非目录存储池仍使用 libvirt。
iSCSI 池已退出 LightStar 的数据存储管理，其定义和数据仍保留在宿主机上。

删除目录数据存储会注销它并保留其文件。清理数据存储要求目录为空。请逐个删除
卷，以便 LightStar 在删除前检查客户机和后端镜像的引用。

### 运行

```bash
# 部署所拥有的一切都放在同一个根目录 /opt/lightstar 下：
#   conf/ cert/ data/   （data 是 libvirt 数据存储，挂载到 /lightstar）
mkdir -p /opt/lightstar/{conf,cert,data}

docker run -d --name lightstar \
  --network host \
  --cap-add NET_ADMIN \
  -v /var/run/libvirt/libvirt-sock:/var/run/libvirt/libvirt-sock \
  -v /opt/lightstar/conf:/etc/lightstar \
  -v /opt/lightstar/cert:/var/lightstar/cert \
  -v /opt/lightstar/data:/lightstar \
  -v /var/lib/libvirt/images:/var/lib/libvirt/images \
  -v /sys/devices:/sys/devices:rw \
  lightstar:2.0.2
```

也可以使用 compose 文件：它从 `LIGHTSTAR_ROOT`（默认为 `/opt/lightstar`）
读取同样的布局，并在客户端旁边启动 libvirtd：

```bash
# 宿主机 libvirtd 已在运行：仅启动客户端
LIGHTSTAR_SOCKET=/var/run/libvirt \
  docker compose -f docker/docker-compose.yml up -d lightstar
```

入口脚本会在首次启动时从打包的示例生成
`/etc/lightstar/{auth,permission}.json`，然后 `exec` 守护进程，因此
`docker stop` 会将 SIGTERM 直接送达 LightStar（退出时会刷新会话和历史记录）。

### 迁移运行二进制安装包的宿主机

从 `dist/` 安装的宿主机将其状态保存在 `/etc/lightstar`、
`/var/lightstar/cert`、`/var/lightstar/static` 以及 `/lightstar` 下的数据
存储（存储池 `01`）中。配置和证书迁移到新卷；SPA 已烘焙进镜像，数据存储保持
原位置，因为域 XML、`qemu-img` 后端和客户机磁盘都使用绝对路径。

```bash
# 1. 暂存配置和证书；保留旧目录树以便回滚。
mkdir -p /opt/lightstar/{conf,cert}
cp -a /etc/lightstar/. /opt/lightstar/conf/
cp -a /var/lightstar/cert/. /opt/lightstar/cert/
tar czf /opt/lightstar/pre-docker.tgz -C / etc/lightstar lightstar/datastore/libvirt

# 2. 以现有 /lightstar 对宿主机 libvirtd 运行客户端。
docker run -d --name lightstar --restart unless-stopped \
  --network host --cap-add NET_ADMIN \
  -v /var/run/libvirt:/var/run/libvirt \
  -v /opt/lightstar/conf:/etc/lightstar \
  -v /opt/lightstar/cert:/var/lightstar/cert \
  -v /lightstar:/lightstar \
  -v /sys/devices:/sys/devices:rw \
  ghcr.io/danieldin95/lightstar:2.0.2

# 3. 从 systemd 单元接管 :10010。
systemctl stop lightstar && systemctl disable lightstar
cp -a /etc/lightstar/{auth,permission,history,session}.json /opt/lightstar/conf/
curl -sk -o /dev/null -w '%{http_code}\n' https://127.0.0.1:10010/ui/login

# 回滚就是反向操作。
docker rm -f lightstar
systemctl enable --now lightstar
```

首次启动时，守护进程会把旧的 `virsh autostart` 标志导入 `autostart.json`，
在 libvirt 中清除这些标志，此后按该顺序启动数据存储、网络和客户机。每个
客户机的辅助存储池（名称以点开头）不是用户数据存储，不会进入注册表。

镜像附带 libvirt 9.0 的 `virsh`；宿主机仍可能在 CentOS 7 上运行 libvirt
5.3。LightStar 只使用长期存在的子命令，这种搭配已在生产环境中验证，但请让
客户端与守护进程的版本保持在大版本相近的范围内。由于会话保存在容器自己的
`session.json` 中，切换后用户需要再登录一次。

### 配置

| 环境变量 | 默认值 | 含义 |
| --- | --- | --- |
| `LIGHTSTAR_LISTEN` | `0.0.0.0:10010` | HTTP/HTTPS 监听地址 |
| `LIGHTSTAR_HYPER` | `qemu:///system` | 传给 virsh 的 libvirt URI |
| `LIGHTSTAR_CONF` | `/etc/lightstar` | 配置目录 |
| `LIGHTSTAR_STATIC` | `/var/lightstar/static` | 烘焙进镜像的 SPA 资源 |
| `LIGHTSTAR_CRT` | `/var/lightstar/cert` | TLS 目录（`crt` + `key`） |
| `LIGHTSTAR_BUNDLE_DIR` | `<conf>/bundles` | 诊断证据包目录（建议放在持久卷上） |
| `LIGHTSTAR_LOG_LEVEL` | `2` | 日志详细程度 |
| `LIGHTSTAR_ROLE` | `node` | `node` 或 `polarstar`，入口脚本据此选择二进制 |
| `LIGHTSTAR_CLUSTER_LISTEN` | `0.0.0.0:10011` | 节点进程内嵌的管理面监听地址；空、`off`、`none` 关闭 |
| `LIGHTSTAR_CLUSTER_PROBE` | `30s` | 管理面探测节点的间隔 |
| `LIGHTSTAR_CLUSTER_CA` | 空 | 管理面校验节点证书用的 CA；为空用系统根证书 |
| `LIGHTSTAR_CLUSTER_INSECURE` | `0` | `1` 跳过节点证书校验（仅实验室） |

启动时，`auth.json` 中的明文 `password` 字段会被原子地替换为 bcrypt
`passwordHash` 字段和凭据修订号。包含密码的现有会话会被移除；请使用原密码
重新登录。文件权限模式为 `0600`。密码不得超过 72 字节。迁移或凭据文件失败
会阻止启动。经过哈希的服务端凭据不能用作 CLI 密码：请显式传入
`LIGHTSTAR_PASSWORD` 或 `--password`。修改密码会使所有先前的会话失效，访问
登录页面会吊销服务器上的当前会话。请保持配置卷私有，并在首次登录时修改随附
的管理员密码。旧版二进制无法读取新的密码格式。

如果忘记管理员密码，可离线重置（不需要旧密码）；命令会向配置卷写入新的
bcrypt 哈希和凭据版本，并只打印一次生成的密码：

```bash
docker exec lightstar /usr/bin/startctl passwd-reset \
  --conf /etc/lightstar --user admin --generate
```

运行中的容器会在约 2 秒内热加载该文件，无需重启。文件缺失或只写了一半时，服务会
继续使用上一份可用凭据，编辑失误不会把任何人锁在外面。

加 `--hash` 则只打印哈希和凭据版本，不写文件（适合手工维护 `auth.json`）。

令牌 Cookie 为 HttpOnly 和 SameSite=Lax；直接使用 HTTPS 时还会设置 Secure。
当 TLS 在反向代理处终止时，请配置反向代理强制启用 Secure Cookie。LightStar
不信任客户端提供的转发头来检测 HTTPS。

### 入口脚本在运行时做什么

`docker/entrypoint.sh`（同一镜像的两个角色）：

- 校验 `LIGHTSTAR_ROLE`（`node` 或 `polarstar`，默认 `node`），非法值直接退出，
- 配置卷为空时从打包示例生成 `auth.json` 和 `permission.json`（示例缺失只告警，
  不中断启动），
- 创建配置目录（新建时 `0700`）以及节点角色的证书目录，
- 始终显式传 `-crt:dir`：仅当 `<crt-dir>/{crt,key}` 都在时启用 TLS，否则传
  空值让监听器保持 HTTP —— 两个守护进程都是「目录存在即上 HTTPS」，空值才能
  让管理面在没有证书时正常启动，
- 把容器后附的参数（compose 的 `command:`、`docker run ... <args>`）追加到
  守护进程命令行，
- `exec` 守护进程，因此 `docker stop` 会送达 SIGTERM，并刷新会话/历史记录。

`docker/libvirtd-entrypoint.sh`（宿主机）执行 systemd 原本会做的工作：

- 将拥有 `/dev/kvm` 的组映射到 `libvirt-qemu` —— 该设备保留*宿主机*的组
  ID，永远无法与镜像中的组匹配，否则 qemu 会以
  `Could not access KVM kernel module: Permission denied` 失败，
- 启动 `virtlogd` 和 `virtlockd`，否则每次域启动都会以
  `Failed to connect socket to /run/libvirt/virtlogd-sock` 失败，
- 在可用时启动系统总线（否则 libvirt 会记录错误并丢弃 firewalld 集成），
- 定义并启动 `default` NAT 网络。

### 自动启动与宿主机状态

自动启动由 LightStar 负责，libvirtd 不负责。每次启动时，守护进程会：

1. 等待 libvirt 套接字，
2. 在升级后的首次启动时，将旧的 `virsh autostart` 标志复制到配置卷中的
   `autostart.json`，
3. 清除 libvirt 自身的自动启动标志，使 libvirtd 无法在宿主机网络就绪前
   启动数据存储、网络或客户机，
4. 恢复 `host.json`：SR-IOV VF 数量、PF 的链路状态，以及通过网桥 API 创建
   的 Linux 网桥（VLAN 成员、VXLAN、STP、链路），
5. 依次启动自动启动的数据存储、网络和客户机。

这两个文件都与 `auth.json` 一起位于配置卷中。只有通过 LightStar 创建的网桥
会被记录；由 NetworkManager 或 libvirt 拥有的网桥仍归其所有者控制。写入
`sriov_numvfs` 需要以读写方式挂载 `/sys/devices`（compose 文件已这样做）；
否则 LightStar 只能重试恢复，并阻止依赖的资源启动，直到配置的 VF 数量能够
恢复。

该序列在每次宿主机启动的首次启动时运行，而不是在每次容器重启时运行：
`autostart.json` 记录宿主机的启动 ID。容器重启仍会重新应用 `host.json`，
因此被手动删除的网桥会被重建，但被有意停止的客户机不会再次启动。如果恢复
失败，启动 ID 不会被确认，恢复会每 10 秒重试一次（libvirt 连接尝试最长可
等待三分钟）。失败会停止后续启动阶段。`autostart-progress.json` 记录已成功
处理的资源，因此在同一启动周期内的重试和服务重启不会在操作员停止这些资源后
重新启动它们。该进度会在下一次宿主机启动时被逻辑丢弃。恢复服务配置时，请将
此文件与 `autostart.json` 一同保留。

客户机自动启动可以在不启动客户机的情况下通过
`PUT /api/instance/{id}/autostart?enable=true|false` 修改；网络和数据存储也
有相同的端点。启动客户机仍会启用自动启动，关闭则会禁用它。

### 验证

```bash
curl -sI http://127.0.0.1:10010/ui | head -1        # 301 跳转到 /ui/login
curl -s -o /dev/null -w '%{http_code}\n' http://127.0.0.1:10010/ui/login   # 200

# 随附的管理员密码是 2c814f8fd：请在首次登录后立即修改。
# 该 POST 会设置下方所有操作使用的会话 Cookie。
curl -c /tmp/c -s -o /dev/null -d 'name=admin&password=2c814f8fd' \
  http://127.0.0.1:10010/ui/login
curl -b /tmp/c -s http://127.0.0.1:10010/api/hyper

docker exec lightstar virsh --connect qemu:///system uri
docker exec lightstar virsh --connect qemu:///system list --all
docker logs lightstar | tail
```

如果 UI 加载成功但每个面板都报告 `Authorization Required`，说明会话已过期
——请退出后重新登录。如果面板报告 virsh 错误，说明套接字挂载或其权限有误。

### 注意事项

- **SELinux 宿主机**：套接字和数据存储绑定挂载需要重新打标签，例如
  `-v ...:z` 或 `security_opt: ["label:disable"]`。
- **AppArmor**：Debian 的 libvirt 软件包配置可能拒绝容器化客户端访问套接字
  （在 Ubuntu 上）；使用 `aa-complain` 或本地配置可以解决。
- **套接字组**：容器内的 root 总能使用套接字。对于非 root 容器，使用
  `--group-add "$(getent group libvirt | cut -d: -f3)"`。
- **virsh 版本偏差**：镜像内的客户端与宿主机 libvirtd 通信；请让
  `libvirt-clients` 与宿主机保持相同的 major 版本。
- **存储**：向未在其宿主机路径上绑定挂载的存储池上传会失败或写入错误位置。
  请挂载 `virsh pool-dumpxml` 列出的每个存储池。守护进程会自行添加一个
  存储池 `01`，位于 `/lightstar/datastore/01`，并将域 XML 保存在
  `/lightstar/datastore/libvirt`；若没有 `/lightstar` 挂载，首次启动会记录
  `mkdir /lightstar/datastore/libvirt: no such file or directory`，且该
  存储池永远不会出现。
- **遗留配置**：遗留的 `zone.json` 不再被 LightStar 读取，可以删除。
  多节点管理由独立的 PolarStar 集群管理器（端口 10011）提供，见
  [多节点管理](../docs/multi-node-management.md)。

## PolarStar：集群管理面容器

同一个镜像还包含 `polarstar`，即集群管理面，用 `LIGHTSTAR_ROLE=polarstar` 选择。
它不碰 libvirt、存储和节点数据：只在独立端口提供集群 Dashboard、`/api/v1/nodes`
与 `/api/v1/cluster`，并探测注册表里的 LightStar 节点。节点不需要管理面也能独立
工作，管理面是额外组件。

> 节点默认也会在 10011 上提供同一套管理接口（同进程形态）。部署独立 PolarStar
> 时，应给每个节点设置 `LIGHTSTAR_CLUSTER_LISTEN=off`。

`docker/docker-compose.polarstar.yml` 是现成的部署文件：

```bash
mkdir -p /opt/polarstar/conf          # 注册表和密钥，保持 0700
docker compose -f docker/docker-compose.polarstar.yml up -d
```

与节点同机部署时，把该文件叠加到节点 compose 上，一条命令起两个容器
（服务名不冲突）：

```bash
docker compose -f docker/docker-compose.yml \
               -f docker/docker-compose.polarstar.yml up -d lightstar polarstar
```

目录布局与节点的 `/opt` 风格一致：

| 路径 | 用途 |
| --- | --- |
| `${POLARSTAR_ROOT:-/opt/polarstar}/conf` → `/etc/polarstar` | 管理员、`secret.key`、`session.json`、`cluster/{cluster.key,nodes.json}` |
| `${LIGHTSTAR_ROOT:-/opt/lightstar}/cert` → `/var/lightstar/cert`（只读） | 可选 TLS 证书对，通常与节点共用 |

`cluster/nodes.json` 是唯一不可重建的文件：注册表和加密后的 service token 都在
里面。请备份配置卷；重建容器时丢掉该卷等于所有节点都要重新登记。

| 环境变量 | 默认值 | 含义 |
| --- | --- | --- |
| `POLARSTAR_ROOT` | `/opt/polarstar` | 配置卷的宿主机目录 |
| `POLARSTAR_LISTEN` | `0.0.0.0:10011` | 管理面监听地址（`LIGHTSTAR_LISTEN`） |
| `POLARSTAR_PROBE` | `30s` | 探测间隔 |
| `POLARSTAR_CLUSTER_CA` | 空 | 校验节点证书的 CA；为空用系统根证书 |
| `POLARSTAR_INSECURE` | `0` | `1` 跳过节点证书校验（仅实验室） |

镜像 `HEALTHCHECK` 通过 bash `/dev/tcp` 探测 `LIGHTSTAR_LISTEN`，会自动跟随上面的
端口，不需要镜像里有 curl。管理面不需要 `--cap-add`、特权或 libvirt 套接字。

首次启动与节点登记：

```bash
# 首次启动时入口脚本会从打包示例生成 /etc/polarstar/auth.json，随附管理员密码
# 可直接登录：请在首次登录后立即修改。想与节点共用登录，就在首次启动前把节点
# 的 conf/auth.json 拷过来。

# 1. 在节点上创建一个带联邦权限的 service token。
docker exec lightstar startctl token create polarstar-node \
  --scope node-service --expires 720h

# 2. 在管理面上登记一次。token 用上一步的输出；nodeId 由首次成功探测回填。
docker exec polarstar startctl --url https://127.0.0.1:10011 \
  --user admin --password '<管理员密码>' \
  cluster node add --name node-a --url https://10.0.0.11:10010 --token lst_...
```

节点的身份是它自己的 `nodeId`（首次启动时生成在 `<节点 conf>/cluster/node-id`），
所以同一节点换 URL 再次登记会返回 `409 node_duplicate`。守护进程启动时会把它
写入日志（`Cluster.Load local node id <nodeId>`），因此
`docker logs lightstar | grep 'local node id'` 就能取到登记用的 nodeId。
管理面的配置卷里也会出现一个 `cluster/node-id`，但管理面从不登记自己，该文件
及其启动日志中的同一行可以忽略。

### 验证管理面

```bash
curl -sk -o /dev/null -w '%{http_code}\n' https://127.0.0.1:10011/api/health   # 200
curl -sk -o /dev/null -w '%{http_code}\n' https://127.0.0.1:10011/ui/login     # 200
docker logs polarstar | grep 'cluster probe'          # node-a ready/recovered
docker exec polarstar startctl --url https://127.0.0.1:10011 \
  --user admin --password '<管理员密码>' cluster node list
```

10011 不提供节点 API（`/api/v1/node/*`），10010 也不提供管理面 API，两个 Dashboard
互相独立。管理面日志里的 `TLS handshake error` 通常是客户端拒绝了服务端证书：在
证书卷放一张正式证书，上面的 CA/insecure 设置只用于节点联邦方向。

## 形态 B：把 libvirt 也放进容器

有时宿主机无法运行 libvirt：不可变操作系统、演示用笔记本、CI 运行器、所有
东西都必须以 Pod 形式运行的 Kubernetes 节点。此时 libvirtd 和 qemu 也移入
容器，拓扑变为：

```
┌─ lightstar container ─┐        ┌─ libvirtd container ──────────────┐
│ lightstar ── virsh ───┼──sock──┤ libvirtd ── qemu ── VNC/SPICE :59xx│
│ (client only)         │        │ (privileged, host network)        │
└───────────────────────┘        └───────────────────────────────────┘
        └────────────── shared datastore volumes ────────────────────┘
```

一个 compose 文件覆盖两种形态。默认运行会启动这一对容器；已经运行 libvirtd
的宿主机只需要客户端，并指向宿主机套接字。

| 运行方式 | 容器 |
| --- | --- |
| `docker compose -f docker/docker-compose.yml up -d` | libvirtd + lightstar |
| `LIGHTSTAR_SOCKET=/var/run/libvirt docker compose -f docker/docker-compose.yml up -d lightstar` | 仅 lightstar，连接宿主机 libvirtd |

不提供一体化镜像（两个守护进程在同一个容器中）：它只省下一个容器，却失去了
仅有的隔离。

拆分方式更可取，因为 LightStar 保持以非特权方式运行：只有 libvirtd 容器
等价于 root。

### libvirt 容器需要什么

| 需求 | 原因 |
| --- | --- |
| `privileged: true`（或 `/dev/kvm` + `/dev/net/tun` + `SYS_ADMIN`/`NET_ADMIN`） | qemu 打开 `/dev/kvm`，NAT 网络需要 tun 设备 |
| `cgroup: host`（`--cgroupns=host`）和可读写的 `/sys/fs/cgroup` | libvirt 通过 cgroup 应用 CPU/内存限制 |
| 宿主机网络命名空间 | `virbr0` 网桥和客户机的 VNC 端口必须可达 |
| 两个容器之间共享 `/var/run/libvirt` | `qemu:///system` 是 unix 套接字，且 URI 硬编码了该路径 |
| **两个**容器中使用完全相同的数据存储路径 | 域 XML 和 `vol-*` 命令使用绝对路径 |
| `apparmor=unconfined`（通常还有 `seccomp=unconfined`） | 宿主机配置禁止 qemu 的某些操作 |

### LightStar 需要改什么

什么都不用改。它仍然运行 `virsh --connect qemu:///system`；只是套接字现在
属于另一个容器。客户端镜像保持小巧且非特权。

### 在容器中运行 libvirt 的注意事项

- **等价 root。** 任何能访问 libvirtd 容器的人都能运行一个拥有宿主内核的
  客户机。请像对待 SSH 服务器一样对待它，切勿在没有 SASL 和 TLS 的情况下
  通过 TCP 发布套接字。
- **宿主机上的 `virsh` 看不到任何东西。** 客户机存在于容器的 libvirt 实例
  中；宿主机上的 `virsh list` 始终为空，宿主机工具（virt-manager、监控代理、
  cron 中的 `virsh`）对它们不可见。
- **防火墙。** 使用宿主机网络命名空间时，libvirt 会在宿主机上为 `default`
  NAT 网络写入 iptables 规则。预计宿主机规则会发生变化。
- **嵌套虚拟化。** 只有当宿主机暴露 `/dev/kvm` 时它才存在；在云虚拟机上请
  启用嵌套虚拟化，否则客户机会以模拟方式运行，速度极慢。
- **存储驱动。** 将镜像放在真实卷（绑定挂载或块设备）上，而不是 overlayfs
  上：overlay 上的 qcow2 每次写入都需要 copy-up。
- **设备直通**（USB、PCI、GPU）需要容器内存在这些设备以及可用的 IOMMU 组；
  这是可行的，但不再是可以直接复制的配方。
- **升级**意味着替换 libvirtd 容器；只有镜像卷被持久化，客户机才能存活。
  客户机定义位于 `/etc/libvirt`，因此它也必须被持久化——但将空目录挂载到
  其上会隐藏打包的 `qemu.conf`/`libvirtd.conf`，所以请先从运行中的容器
  复制 `/etc/libvirt`，再将其挂载回来。
- **一体化**（B2）只是把两个镜像合并到一个入口点；它省下一个容器却失去了
  仅有的隔离，因此这里不提供。

尽管如此，仅客户端形态 A 仍是更好的默认选择：它让虚拟化宿主留在宿主机上，
内核、设备和网络本来就在那里。
