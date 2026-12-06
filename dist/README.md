[English](README.md) | [简体中文](README.zh-CN.md)

# Install LightStar 1.0.0 from a binary package

The binary package contains the LightStar server, `startctl`, static web
assets, example configuration, and a systemd unit. It requires a Linux host
with libvirt, QEMU, and `qemu-img`.

Build the self-extracting installer on a Linux build host:

```bash
make bin
sudo ./build/lightstar-<distribution>-1.0.0.bin
```

To use a tarball or stage the files into another root:

```bash
sudo ./dist/install.sh --tar build/lightstar-<distribution>-1.0.0.tar.gz
./dist/install.sh --tar build/lightstar-<distribution>-1.0.0.tar.gz \
  --target /path/to/rootfs
```

`--target` copies files and seeds missing configuration without installing
host dependencies or enabling a service. `--nodeps` skips dependency
installation when installing on the live host. Existing `auth.json`,
`permission.json`, and `zone.json` are preserved.

On a live host, check `/etc/lightstar/auth.json`, change the default admin
password, and start the service:

```bash
sudo systemctl start lightstar
sudo systemctl status lightstar
```

See the repository [README](../README.md) for the Dashboard and the
[startctl CLI guide (中文)](../docs/cli.md) for authentication and command examples.
