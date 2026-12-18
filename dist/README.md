[English](README.md) | [简体中文](README.zh-CN.md)

# Install or upgrade LightStar from a binary package

The binary package contains the LightStar server, `starctl`, static web
assets, example configuration, the systemd unit and a version marker. It needs
a Linux host with libvirt, QEMU and `qemu-img`.

Build the self-extracting installer on a Linux build host:

```bash
make bin
sudo ./build/lightstar-<distribution>-2.1.0.bin
```

The `dist/resource/cert` submodule only supplies the default self-signed
certificate for fresh installs; the package builds without it (the server then
serves plain HTTP until you drop a `crt`/`key` pair into `/var/lightstar/cert`).

To use a tarball, or to stage the files into another root:

```bash
sudo ./dist/install.sh --tar build/lightstar-<distribution>-2.1.0.tar.gz
./dist/install.sh --tar build/lightstar-<distribution>-2.1.0.tar.gz \
  --target /path/to/rootfs
```

## Upgrading

Run the newer `.bin` (or `dist/install.sh --tar ...`) over the existing
installation. The installer detects the existing deployment and upgrades it in
place:

- `/etc/lightstar/auth.json` and `permission.json` are kept; a legacy
  `zone.json` is obsolete and can be deleted;
- the TLS certificate in `/var/lightstar/cert` is kept, only missing files are
  seeded from the package;
- `/etc/sysconfig/lightstar.cfg` is kept when present, so custom `OPTIONS` are
  not lost;
- the binaries are copied next to the target and renamed into place, so an
  upgrade does not fail with "Text file busy" while the daemon runs;
- the systemd unit and web assets are replaced, and a running `lightstar`
  service is stopped, updated and started again.

Useful flags:

```bash
sudo ./lightstar-<distribution>-2.1.0.bin --dry-run    # show the actions only
sudo ./lightstar-<distribution>-2.1.0.bin --no-restart # update files, keep the service stopped
sudo ./lightstar-<distribution>-2.1.0.bin --nodeps     # skip libvirt/qemu dependency installation
sudo ./lightstar-<distribution>-2.1.0.bin --version    # print the packaged version
```

`--target <dir>` installs into a staging rootfs: it copies files, seeds missing
configuration, never installs dependencies and never touches system services.

On a live host a first install enables the unit; check `/etc/lightstar/auth.json`
and change the default admin password, then start the service:

```bash
sudo systemctl start lightstar
sudo systemctl status lightstar
```

See the repository [README](../README.en.md) for the Dashboard and the
[starctl CLI guide (中文)](../docs/cli.md) for authentication and command examples.
