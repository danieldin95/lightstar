[English](README.md) | [简体中文](README.zh-CN.md)

# 在 Kubernetes 上运行 LightStar

四个对象，按顺序应用：

| 文件 | 内容 | 存在原因 |
| --- | --- | --- |
| `00-namespace.yaml` | `lightstar` 命名空间 | 特权 Pod 需要一个 Pod Security Admission 级别允许它的命名空间 |
| `10-pause.yaml` | 一个只执行 sleep 的非特权 Pod | 固定节点，并在任何特权工作负载运行前验证调度规则 |
| `20-libvirtd.yaml` | libvirtd + qemu，特权，宿主机网络 | 虚拟机监控程序 |
| `30-lightstar.yaml` | LightStar 客户端，非特权 | Web UI 和 REST API |

## 为什么需要 pause Pod 和亲和性规则

两个实际工作的 Pod 并不独立：

- 它们通过 `/var/lib/lightstar/run` 交换 libvirt 控制套接字，
- 它们使用相同的数据存储目录，
- 它们共享宿主机网络命名空间，因为控制台要代理到 `127.0.0.1` 上 qemu 的
  VNC/SPICE 端口。

这三者都是节点本地的，因此这些 Pod **必须**位于同一节点。为了避免依赖调度器
自行达成一致，整个栈通过锚点固定：

```
10-pause     nodeAffinity: lightstar.io/kvm=true
20-libvirtd  podAffinity -> lightstar-pause
30-lightstar podAffinity -> lightstar-libvirtd
```

锚点自身还带有反亲和性，因此一个节点永远不会有两个栈竞争同一批目录。

## 应用之前

```bash
# 1. 给可以运行客户机的节点打标签（这些节点需要 /dev/kvm）。
kubectl label node <name> lightstar.io/kvm=true

# 2. 构建并推送两个镜像（参见 ../docker/README.md）。
docker build -f docker/Dockerfile          -t lightstar:2.0.2 .
docker build -f docker/libvirtd.Dockerfile -t lightstar-libvirtd:2.0.2 .

# 3. 在节点上初始化 /var/lib/lightstar/libvirt-etc，否则空的 hostPath
#    会覆盖打包的 qemu.conf 和 libvirtd.conf。
docker run --rm --entrypoint tar lightstar-libvirtd:2.0.2 \
    -C /etc/libvirt -cf - . | ssh <node> tar -C /var/lib/lightstar/libvirt-etc -xf -

# 4. 应用清单（命名空间包含在该目录中）。
kubectl apply -f deploy/k8s/
kubectl get pod -o wide -l app.kubernetes.io/part-of=lightstar
```

随后 UI 监听节点 IP 上的 `http://<node>:10010/ui`，因为这些 Pod 使用宿主机
网络。安装包中的 `admin` 密码是 `2c814f8fd`；请在首次登录时修改，它以明文
形式存储在节点上的 `/var/lib/lightstar/conf/auth.json` 中。

## 注意事项

- **Pod Security Admission。** 特权 Pod 会被默认的 `baseline`/`restricted`
  级别拒绝，这就是 `00-namespace.yaml` 给命名空间打上
  `pod-security.kubernetes.io/enforce: privileged` 标签的原因。不要将该
  命名空间复用于其他用途。
- **特权 Pod。** libvirtd Pod 在其节点上拥有 root 权限。请让它远离共享
  集群，或用准入策略加以隔离；任何能 exec 进入该 Pod 的人都可能运行一个
  拥有宿主内核的客户机。
- **每节点一个栈。** `replicas: 1`、宿主机网络和 hostPath 目录使其成为
  按节点安装的部署。若要支持多个节点，请将两个 Deployment 改为 DaemonSet，
  并从 libvirtd 清单中移除 podAffinity。
- **使用 hostPath 而非 PVC。** 数据存储必须是节点上的真实目录，而不是由
  overlay 支撑的卷；位于网络文件系统上的 PVC 会破坏 qcow2 性能和 libvirt
  的在线操作。
- **不需要 Service**，因为 Pod 使用宿主机网络。如果切换到 Pod 网络，除非
  同时发布 qemu 的 VNC 端口，否则控制台代理将停止工作。
- **节点排空**会杀掉客户机：它们归 libvirtd Pod 所有。如果节点是共享的，
  请添加 `PodDisruptionBudget` 并正确执行 cordon。
