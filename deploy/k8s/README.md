[English](README.md) | [简体中文](README.zh-CN.md)

# LightStar on Kubernetes

Four objects, applied in order:

| file | what | why it exists |
| --- | --- | --- |
| `00-namespace.yaml` | the `lightstar` namespace | the privileged pod needs a namespace whose Pod Security Admission level allows it |
| `10-pause.yaml` | an unprivileged pod that only sleeps | pins a node and proves the placement rules before anything privileged runs |
| `20-libvirtd.yaml` | libvirtd + qemu, privileged, host network | the virtualisation host |
| `30-lightstar.yaml` | the LightStar client, unprivileged | the web UI and REST API |

## Why the pause pod and the affinity rules

The two real pods are not independent:

- they exchange the libvirt control socket in `/var/lib/lightstar/run`,
- they use the same datastore directories,
- they share the host network namespace, because the console is proxied to
  qemu's VNC/SPICE port on `127.0.0.1`.

All three are node-local, so the pods **must** be on the same node. Rather than
relying on the scheduler to agree, the stack is anchored:

```
10-pause     nodeAffinity: lightstar.io/kvm=true
20-libvirtd  podAffinity -> lightstar-pause
30-lightstar podAffinity -> lightstar-libvirtd
```

The anchor also carries an anti-affinity on itself, so a node never gets two
stacks competing for the same directories.

## Before applying

```bash
# 1. Label the nodes that can run guests (they need /dev/kvm).
kubectl label node <name> lightstar.io/kvm=true

# 2. Build and push the two images (see ../docker/README.md).
docker build -f docker/Dockerfile          -t lightstar:2.0.2 .
docker build -f docker/libvirtd.Dockerfile -t lightstar-libvirtd:2.0.2 .

# 3. Seed /var/lib/lightstar/libvirt-etc on the node, otherwise the empty
#    hostPath hides the packaged qemu.conf and libvirtd.conf.
docker run --rm --entrypoint tar lightstar-libvirtd:2.0.2 \
    -C /etc/libvirt -cf - . | ssh <node> tar -C /var/lib/lightstar/libvirt-etc -xf -

# 4. Apply (the namespace is part of the directory).
kubectl apply -f deploy/k8s/
kubectl get pod -o wide -l app.kubernetes.io/part-of=lightstar
```

The UI then listens on the node IP, `http://<node>:10010/ui`, because the pods
use the host network. The packaged `admin` password is `2c814f8fd`; change it
on the first login, it is stored (in clear text) in
`/var/lib/lightstar/conf/auth.json` on the node.

## Things to know

- **Pod Security Admission.** Privileged pods are rejected by the default
  `baseline`/`restricted` levels, which is why `00-namespace.yaml` labels the
  namespace `pod-security.kubernetes.io/enforce: privileged`. Do not reuse that
  namespace for anything else.
- **Privileged pod.** The libvirtd pod is root on its node. Keep it off shared
  clusters or fence it with admission policies; anyone who can exec into it can
  run a guest that owns the kernel.
- **One stack per node.** `replicas: 1`, host network and hostPath directories
  make this a per-node installation. For several nodes, turn both deployments
  into DaemonSets and drop the podAffinity from the libvirtd manifest.
- **hostPath instead of PVC.** Datastores must be real directories on the node,
  not overlay-backed volumes; a PVC on a network filesystem will break qcow2
  performance and live libvirt operations.
- **No Service needed** while the pods use the host network. If you switch to
  pod networking, the console proxy stops working unless the qemu VNC ports are
  published too.
- **Node drain** kills the guests: the libvirtd pod owns them. Add a
  `PodDisruptionBudget` and cordon properly if the node is shared.
