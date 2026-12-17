# VXLAN Mesh 与水平分割实现说明

> 适用范围：PolarStar 管理面 + LightStar 节点，Phase C 环境共享 VXLAN 网络。
> 实现日期：2026-12-17。

## 1. 目标

为多节点上的环境 VM 提供一层受控二层网络：

- PolarStar 通过 **Networks → Create Network → VXLAN** 创建网络；
- 同一个 VXLAN 网络覆盖多个节点，节点之间通过 underlay 做单播 VXLAN 封装；
- 模板（Template）网络接口下拉选择该网络；
- 环境创建时由 PolarStar 为成员分配静态 IP，节点把 VM 挂到对应 VXLAN bridge；
- 远端（remote）全部显式配置，不依赖 VXLAN 自动学习；
- 多节点 full-mesh 下不产生广播环路，节点侧实现水平分割。

## 2. 总体架构

```text
PolarStar（manager）
  ├─ cluster/networks.json         VXLAN 网络定义、VNI、underlay remotes
  ├─ cluster/environments.json     环境记录、成员 IP、共享网络引用
  ├─ POST /api/v1/node/topology/segments
  └─ POST /api/v1/node/automation/environments（带 attachment）

LightStar 节点（每个参与节点）
  ├─ vr-<VNI> Linux bridge
  ├─ vni<VNI> 单个 bridge 端口，nolearning
  ├─ bridge link set dev vni<VNI> learning off
  ├─ bridge link set dev vni<VNI> hairpin off
  ├─ bridge fdb append 00:00:00:00:00:00 dev vni<VNI> dst <remote> self permanent
  └─ host.json 保存 segments，重启后恢复

环境成员 VM
  ├─ 管理网卡：保持 DHCP，用于 SSH / bootstrap
  ├─ overlay 网卡：接入 vr-<VNI>，cloud-init 下发静态 IP/MTU
  └─ network-config v2：overlay 无网关、无 nameserver
```

## 3. 管理面实现

### 3.1 创建 VXLAN 网络

接口：

```http
POST /api/v1/cluster/networks
```

请求示例：

```json
{
  "name": "lab",
  "mode": "vxlan",
  "provider": "vxlan-mesh",
  "dhcp": false,
  "nodes": ["node-254", "node-250"],
  "subnet": "10.77.0.0/24",
  "mtu": 1450,
  "vni": 0,
  "remotes": ["100.100.5.254", "100.100.5.250"]
}
```

字段说明：

| 字段 | 说明 |
| --- | --- |
| `name` | 网络名，DNS label 规则，manager 内唯一 |
| `mode` / `provider` | `vxlan` / `vxlan-mesh` 触发管理面 VXLAN 网络创建 |
| `dhcp` | 必须显式声明为 `false`：VXLAN 网络不提供 DHCP，使用静态 IPAM；缺失或 `true` 返回 422 `invalid_topology` |
| `nodes` | 参与节点，至少一个；节点需 ready、未 drain/quarantine/maintenance |
| `subnet` | IPv4 网段，默认 `10.77.0.0/24`，要求至少 8 个地址 |
| `mtu` | 环境 overlay MTU，默认 `1450` |
| `vni` | `0` 自动分配；范围 `10000–16383` |
| `remotes` | 额外远端 underlay IPv4；选中节点的 underlay 会自动加入 |

**选中节点的自动互为远端**：

- manager 取每个选中节点的 underlay IP；
- 自动把这些 IP 合并进 `remotes` 并去重；
- 再逐个追加用户额外填写的 remote；
- 每个节点的 segment peers = `remotes - 本节点 local`，因此选中节点互为 remote，额外 remote 也会被每个节点加入；
- 最终 `remotes` 作为显式配置落盘，不依赖自动学习。

### 3.2 underlay IP 选择

节点 underlay 地址按以下顺序确定：

1. `labels["vxlan-under"]`；
2. 兼容旧标签 `labels["vxlan-ip"]`；
3. 未配置上述标签时，使用**管理地址**：节点注册 URL 的 IPv4 hostname。

如果不是合法 IPv4，创建网络返回 `invalid_topology`。参与节点的 underlay 地址必须唯一。

当前 254/250 的节点 URL 是 `https://100.100.5.254:10010` / `https://100.100.5.250:10010`，且未设置 `vxlan-under` 时，underlay 自动使用 `100.100.5.254` / `100.100.5.250`。

### 3.3 VNI 与静态 IP 分配

- VXLAN 网络不提供 DHCP，创建时必须声明 `"dhcp": false` 并使用静态 IPAM；
- VNI 范围：`10000–16383`；
- 显式 VNI 必须未占用，否则 `vni_conflict`；
- 自动分配找不到空闲 VNI 返回 `vni_exhausted`；
- 网络记录持久化在 `cluster/networks.json`；
- 静态 IP 分配键：`<environment>/<member>`；
- 网段第一个可用地址 `.1` 保留，广播地址不分配；
- 环境删除或创建失败回收时释放该环境的 IP；
- 网络被环境或模板引用时拒绝删除：`409 network_in_use`；
- 删除网络时才逐节点回收 segment。

### 3.4 编辑 VXLAN 网络成员

接口：

```http
PUT /api/v1/cluster/networks/{name}
{
  "nodes": ["node-254", "node-250"]
}
```

行为：

- `nodes` 为编辑后的完整参与节点集合；
- 可同时传 `remotes` 覆盖额外 remote 列表（不传则保留原额外 remote）；
- 新加入的节点自动成为互惠 remote，manager 逐节点 `POST /api/v1/node/topology/segments` 创建 segment；
- 保留的节点通过 `PUT /api/v1/node/topology/segments/{vni}` 更新 peers，节点侧会删除不再需要的 permanent FDB 项并追加新项；
- 移除的节点先确认没有环境成员或模板仍引用该网络，再删除其 segment；移除后网络如果只剩一个节点，会自动移除 VXLAN 隧道端口，仅保留 `vr-<VNI>` bridge；
- 任何步骤失败时网络记录保留为 `partial` 并带错误，重复提交同一编辑请求可重试清理/更新。

### 3.5 模板选择网络

PolarStar **Catalog → Add template** 的网络接口为下拉框：

- 列表来自所选节点的 `/api/v1/cluster/networks?node=<node>`；
- 包含节点本地 libvirt 网络；
- 包含该节点参与的 manager VXLAN 网络；
- 选中 VXLAN 网络后，模板保存：

```json
{
  "interfaces": [
    { "source": "vr-10000", "model": "virtio" }
  ]
}
```

即模板只保存节点侧 bridge 名 `vr-<VNI>`。

### 3.5 环境创建与清理

环境创建时：

1. manager 读取成员模板（`GET /api/v1/node/templates`）；
2. 解析模板 interfaces 中匹配 `vr-<VNI>` 的网络；
3. 所有成员模板必须选择同一个 VXLAN 网络；
4. 按 `<env>/<member>` 分配静态 IP；
5. 成员创建请求携带 `attachment{id: cn-…, vni, ip}`；
6. 节点校验 attachment 对应的 segment 存在且 ID 一致；
7. 节点创建 VM，并将模板中的 VXLAN NIC 作为 overlay 网卡，或追加第二块 virtio 网卡；
8. cloud-init 下发 management DHCP + overlay 静态 IP/MTU。

删除环境时：

- 先核对节点成员环境并删除（带 `?segmentId=<cn-id>`），
- 再释放静态 IP；
- **不删除共享 VXLAN 网络的 segment**；
- 环境引用释放后，网络才可删除。

兼容：环境请求里仍可传 `networks[0]` 创建环境私有网络；该路径使用 `ct-` 任务 ID 作为 segment ID，删除环境时回收自己的 segment。

## 4. 节点数据面实现

节点接口：

```text
POST   /api/v1/node/topology/segments
GET    /api/v1/node/topology/segments/{vni}
DELETE /api/v1/node/topology/segments/{vni}?id=<allocation-id>
```

segment payload：

```json
{
  "id": "cn-0123456789abcdef",
  "vni": 10000,
  "prefix": "10.77.0.0/24",
  "mtu": 1450,
  "local": "100.100.5.254",
  "peers": ["100.100.5.250"]
}
```

接口只接受节点 service token，scope 使用 `node:networks:r/rw`；`id` 支持 `ct-`（环境私有网络）和 `cn-`（manager VXLAN 网络）。

### 4.1 创建 segment 的命令序列

节点对每个参与节点执行等价操作：

```bash
ip link add name vr-10000 alias polarstar-cn-0123456789abcdef type bridge
ip link set dev vr-10000 mtu 1450 up

ip link add name vni10000 alias polarstar-cn-0123456789abcdef type vxlan \
  id 10000 local 100.100.5.254 dstport 4789 nolearning
ip link set dev vni10000 mtu 1450 master vr-10000 up

bridge link set dev vni10000 learning off
bridge link set dev vni10000 hairpin off

bridge fdb append 00:00:00:00:00:00 dev vni10000 dst 100.100.5.250 self permanent
```

说明：

- 每个节点每个 VNI 只有一个 VXLAN bridge 端口；
- 所有 remote 都作为同一个 `vni<VNI>` 设备的 FDB flood 项；
- `nolearning` + bridge 端口 `learning off`：不自动学习远端 MAC/peer；
- `hairpin off`：显式保证入口端口不回发，配合 Linux bridge 泛洪排除入口端口；
- 创建前检查到每个 peer 的路由存在、出接口 UP、且 underlay MTU ≥ 环境 MTU + 50；
- link alias 为 `polarstar-<allocation-id>`，节点拒绝复用/误删同名或同 VNI 的外部设备。

### 4.2 更新 segment peers

节点接口：

```http
PUT /api/v1/node/topology/segments/{vni}
```

只允许更新同一个 allocation 的 `peers`（VNI、ID、prefix、MTU 不变；单节点与多节点切换时 local 可随 peers 变化）。节点会：

- 校验 bridge、VXLAN 设备和 allocation ID；
- 删除旧 remote 的 `00:00:00:00:00:00` permanent FDB 项；
- 追加新 remote 的 FDB 项；
- peers 变为空时删除 `vni<VNI>` VXLAN 设备，只保留 bridge；
- 更新 `host.json` 中的 segment peers。

### 4.3 持久化与恢复

segment 期望状态写入节点：

```text
host.json
{
  "segments": {
    "10000": {
      "id": "cn-...",
      "vni": 10000,
      "prefix": "10.77.0.0/24",
      "mtu": 1450,
      "local": "...",
      "peers": ["..."]
    }
  }
}
```

节点重启时 `HostState.Apply` 读取 segments，并重建 bridge、VXLAN 设备、bridge 端口选项和 FDB 表项；状态恢复失败会进入 autostart 重试。

### 4.4 删除保护

删除 segment 时节点校验：

- allocation ID 必须匹配；
- 当前没有进行中的 attachment；
- bridge 上没有其他端口（如有 guest tap 端口拒绝删除）；
- bridge 未被 libvirt 虚拟网络/客户机占用。

删除顺序是清理 VXLAN / bridge，再持久化删除记录。

## 5. 水平分割与环路防护

### 5.1 三节点 full-mesh 为什么不形成广播环路

以 A、B、C 三个节点为例，每个节点只有一个 `vni<VNI>` bridge 端口，多个 remote 是同一个设备上的 FDB flood 项，不是多个 VXLAN 设备。

A 发广播：

```text
A 的唯一 vni<VNI> 端口
  ├─ FDB dst B → 封装发到 B
  └─ FDB dst C → 封装发到 C
```

B 收到后：

```text
进入 bridge 端口 vni<VNI>
  ├─ 泛洪排除入口端口
  ├─ hairpin off 禁止从入口端口回发
  ├─ learning off 不产生动态 MAC 转发路径
  └─ 只转发到本地 VM tap 端口
```

C 同理。因此：

- 广播路径最长只有一跳：`A → B`、`A → C`；
- 不存在 `A → B → C → A` 的 L2 转发环路；
- underlay 上的 A-B、A-C、B-C 是 VXLAN/UDP full-mesh 连接，但每个 VTEP 只有一个 overlay bridge 端口，不会把隧道入口流量再转给其他隧道。

### 5.2 为什么不用“每个 remote 一个 VXLAN 设备”

如果 B 上创建两个独立端口 `vxlan-a`、`vxlan-c` 并都挂到同一 bridge：

```text
从 vxlan-a 收到广播
  → bridge 泛洪到除 vxlan-a 外的所有端口
  → 泛洪到 vxlan-c
  → C 又收到并可能继续泛洪
```

Linux bridge 没有原生的 per-ingress VXLAN 端口组策略，这种方式需要额外的过滤/隔离机制，容易形成环路。

当前实现刻意采用：

- 每个节点、每个 VNI、一个 VXLAN bridge 端口；
- 多 remote 作为同一 VXLAN 设备的 FDB 项；
- bridge 泛洪天然排除入口端口；
- 显式 `hairpin off` 保证入口端口不回发；
- `nolearning` + `learning off` 禁止动态学习产生额外路径。

### 5.3 节点侧约束

- 拒绝同一 VNI 但不同名称的 VXLAN 设备，避免一个 bridge 中出现多个同 VNI 隧道端口；
- 拒绝已有 bridge/设备名称冲突；
- 删除时检查 bridge 仍有 guest 端口则拒绝，避免误删运行中的 VM 网络；
- manager 侧 segment peers 显式计算，peer 不包含 local；非法/重复 peer 在节点创建前校验。

### 5.4 与 Static FDB 的关系

可以概括为“使用 static FDB 做远端复制列表”，但准确地说：

- static FDB（`00:00:00:00:00:00 dev vni<VNI> dst <remote> permanent`）负责把远端列表固定下来，提供 head-end replication 的目标，不依赖 VXLAN 自动学习；
- 水平分割本身来自“每个节点每个 VNI 只有一个 VXLAN bridge 端口”，Linux bridge 泛洪天然排除入端口，再叠加 `hairpin off`；从隧道收到的帧不会再进入该隧道端口；
- VXLAN 设备和 bridge 端口的 `learning off`/`nolearning` 禁止动态 MAC/peer 学习，避免出现静态 FDB 之外的隐式转发路径。

因此单靠 static FDB 并不等于水平分割；本实现是 **single VXLAN port + static FDB + nolearning + hairpin off** 的组合。

### 5.5 是否需要为所有 VM MAC 下发 FDB

当前实现**不需要**为每个 VM 的 MAC 单独下发 FDB，只下发每个 remote underlay 的默认泛洪表项：

```bash
bridge fdb append 00:00:00:00:00:00 dev vni<VNI> dst <remote> self permanent
```

原因是：

- VXLAN 设备为 `nolearning`，目的 MAC 没有精确 FDB 项时，会使用 `00:00:00:00:00:00` 的 permanent 默认项，把报文泛洪复制到该网络的所有 remote；
- 收到报文的远端节点在唯一 VXLAN bridge 端口上入站，bridge 会排除入端口（配合 `hairpin off`），只转发给本地 VM tap 端口；
- 单播/ARP/广播因此可以工作，不需要逐 VM MAC 的静态表项。

代价是所有未知单播和广播都会发往所有 remote，适合当前小规模测试拓扑。若后续需要避免未知单播泛洪，可补充 **VM MAC → remote underlay** 的静态单播 FDB 项：

```bash
bridge fdb append <vm-mac> dev vni<VNI> dst <remote> self permanent
```

但这需要节点/管理面持续掌握每个 VM MAC 及其所在节点，并在 VM 创建/删除/迁移时同步更新；即使有 per-MAC 表项，二层广播和未知单播仍需要默认 flood 项，且水平分割仍由单 VXLAN 端口和 `hairpin off` 保证。当前版本没有做 per-VM MAC FDB 下发。

## 6. 环境成员的 NIC 与 cloud-init

### 6.1 VM port 接入 VXLAN 的路径

VM 的网卡不是直接挂到 `vni<VNI>` 上，而是通过 host bridge 间接接入 VXLAN：

```text
VM eth (virtio)
  -> libvirt tap 端口 vnetN
  -> vr-<VNI> Linux bridge
       ├─ VM tap 端口（bridge 学习本地 VM MAC）
       └─ vni<VNI> 端口（learning off + hairpin off）
            └─ UDP 4789 underlay
                 -> 远端节点 vni<VNI>
                    -> 远端 vr-<VNI>
                       -> 远端 VM tap
```

具体步骤：

1. 节点先创建 `vr-<VNI>` bridge 和 `vni<VNI>`，并把 VXLAN 端口加入 bridge；
2. 模板的网络接口选中该 VXLAN 网络后，保存 `interfaces[].source = "vr-<VNI>"`；
3. 环境创建时，`attachEnvironmentNetwork` 找到模板中的 `vr-<VNI>` 网卡并作为 overlay 网卡复用，没有则追加一块 virtio 网卡；
4. 节点写入 libvirt domain XML，例如：

```xml
<interface type='bridge'>
  <source bridge='vr-10000'/>
  <model type='virtio'/>
  <mac address='52:54:00:...'/>
</interface>
```

5. libvirt 启动 VM 时自动创建 tap 设备（`vnetN`）并执行等价的 bridge 添加操作，把 tap 端口挂到 `vr-<VNI>`；LightStar 不需要手工 `brctl addif` tap；
6. VM 的 overlay 网卡通过 cloud-init `network-config` 获得静态 IP/MTU，管理网卡继续走默认管理网络。

因此一个节点上通常看到：

```bash
# VM tap 和 VXLAN 端口都在同一个 bridge 中
bridge link show master vr-10000
# 其中包含 vni10000 以及每个 VM 的 vnetN tap 端口
```

流量方向：

- **VM 出方向**：VM eth → tap → `vr-<VNI>` → `vni<VNI>` → 按 FDB/默认 flood 项封装到 remote underlay；
- **VM 入方向**：远端 UDP 4789 → `vni<VNI>` → `vr-<VNI>` → 本地 VM tap → VM eth。

节点使用 `attachEnvironmentNetwork` 处理 overlay 网卡：

- 如果模板已包含 `vr-<VNI>` 网卡：复用该网卡作为 overlay，不重复追加；
- 如果没有：自动追加第二块 virtio 网卡；
- 若模板没有管理网卡：补一块默认 `virbr0` 管理网卡；
- 管理网卡使用随机 MAC 并保持 DHCP；
- overlay 网卡使用独立 MAC，cloud-init 通过 MAC 匹配下发静态地址；
- network-config v2 内容：
  - management：`dhcp4: true`
  - overlay：`dhcp4: false`、`addresses: ["<ip>/<prefix>"]`、`mtu`
  - overlay 不设置网关和 DNS。

示例：

```yaml
version: 2
ethernets:
  management:
    match:
      macaddress: "52:54:00:..."
    dhcp4: true
  overlay:
    match:
      macaddress: "52:54:00:..."
    dhcp4: false
    mtu: 1450
    addresses:
      - 10.77.0.2/24
```

## 7. 失败与状态

- manager 创建网络先写 `creating`，逐节点建 segment，全部成功改 `ready`；
- segment 创建失败：删除已创建 segment；清理失败则网络记录保留为 `partial`；
- 环境成员创建失败：删除已建成员、释放静态 IP；共享网络 segment 不删除；
- 回收失败：环境标记 `partial` / `cleanup_failed`，可重试删除；
- manager 重启时 `creating/deleting` 网络或环境转 `partial`，成员 `creating` 转 `unknown`；
- 网络删除在环境或模板仍引用时返回 `409 network_in_use`。

## 8. 运行前置条件

- 节点内核加载 `vxlan` 模块；
- LightStar 容器使用 host 网络并具备 `NET_ADMIN`；
- 镜像包含 `iproute2`、`bridge-utils`；
- 节点之间 UDP `4789` 可达；
- underlay 路由存在且 MTU ≥ 环境 MTU + 50（默认环境 MTU 1450，underlay 1500 可满足）；
- 参与节点 underlay IP 唯一；未配置 `vxlan-under` 时使用节点 URL 的管理 IPv4 地址；
- 节点 service token 包含 `node:networks:r/rw`、`node:instances:r/rw`、`node:catalog:r`；
- 模板/镜像支持 cloud-init NoCloud `network-config` v2。

## 9. 代码落点

| 模块 | 文件 |
| --- | --- |
| schema | `pkg/schema/topology.go`、`pkg/schema/cluster.go` |
| 网络账本/IPAM | `pkg/service/cluster_network.go` |
| PolarStar VXLAN 网络 CRUD/模板解析 | `pkg/http/api/cluster_network.go` |
| 环境私有网络兼容路径 | `pkg/http/api/cluster_topology.go` |
| 环境生命周期 | `pkg/http/api/cluster_environment.go` |
| 节点 segment API/网卡注入 | `pkg/http/api/node_topology.go` |
| 节点数据面/水平分割/FDB | `pkg/network/topology.go` |
| 节点持久化恢复 | `pkg/network/hoststate.go` |
| cloud-init network-config | `pkg/cloudinit/cloudinit.go` |
| PolarStar Networks UI | `pkg/http/static/js/container/polarstar-networks.js` |
| PolarStar 模板网络下拉 | `pkg/http/static/js/container/polarstar-catalog.js` |
| PolarStar 环境向导 | `pkg/http/static/js/container/polarstar-environments.js` |

## 10. 验证

单元/集成测试：

```bash
go test ./pkg/schema ./pkg/cloudinit ./pkg/service ./pkg/network ./pkg/http/api ./cmd/starctl
LIGHTSTAR_TEST_CHROME_NO_SANDBOX=1 node tests/dashboard-polarstar.mjs
```

覆盖：

- VXLAN 网络创建、VNI/IPAM、显式/自动互惠 remote、`vxlan-under` 与管理地址回退；
- 节点 segment 生命周期、nolearning、`learning off`、`hairpin off`、FDB 写入；
- 模板选网络后的环境创建、静态 IP 分配、删除释放 IP、网络删除保护；
- PolarStar 浏览器测试中的 Create Network VXLAN、模板网络下拉、跨节点成员选择。

当前 254/250 节点已实际执行 `bridge link set dev ... learning off` 与 `hairpin off` 验证成功。
