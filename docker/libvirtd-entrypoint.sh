#!/usr/bin/env bash
#
# Boot libvirtd, wait for its socket, define the default NAT network, then sit
# in the foreground so `docker stop` reaches libvirtd (and with it qemu).
#
set -euo pipefail

log() {
    echo "libvirtd: $*" >&2
}

mkdir -p /var/run/libvirt /var/lib/libvirt/images /var/lib/libvirt/boot
chmod 0755 /var/run/libvirt

# qemu runs as a child of this daemon and needs /dev/kvm to be usable; fail
# loudly instead of booting slow, emulated guests.
if [[ ! -e /dev/kvm ]]; then
    log "warning: /dev/kvm is missing, guests will fall back to emulation"
else
    # The device node is bind mounted from the host and keeps the host group
    # id, which almost never matches the one baked into the image. Without this
    # qemu fails with "Could not access KVM kernel module: Permission denied".
    gid=$(stat -c '%g' /dev/kvm)
    # getent exits 2 when the gid has no name, which pipefail would turn into
    # a fatal error under set -e.
    group=$(getent group "$gid" | cut -d: -f1 || true)
    if [[ -z "$group" ]]; then
        group="kvm-host"
        groupadd -g "$gid" "$group" 2>/dev/null || true
        group=$(getent group "$gid" | cut -d: -f1 || true)
    fi
    if [[ -n "$group" ]]; then
        usermod -aG "$group" libvirt-qemu 2>/dev/null || true
        log "granted libvirt-qemu access to /dev/kvm via group $group ($gid)"
    fi
fi

# Without a system bus libvirt logs an error and drops firewalld integration,
# so start one when the image ships it.
if command -v dbus-daemon >/dev/null 2>&1 && [[ ! -S /run/dbus/system_bus_socket ]]; then
    mkdir -p /run/dbus
    dbus-daemon --system --fork 2>/dev/null || true
fi

# libvirt-daemon-system normally socket-activates these two from systemd; in a
# container nothing starts them, and without virtlogd every domain start fails
# with "Failed to connect socket to /run/libvirt/virtlogd-sock".
for daemon in virtlogd virtlockd; do
    if command -v "$daemon" >/dev/null 2>&1; then
        "$daemon" -d || log "warning: $daemon did not start"
    fi
done

# --verbose logs every object ref/unref, which floods the container log; keep
# it for debugging only.
libvirtd_args=()
if [[ "${LIBVIRTD_VERBOSE:-0}" != "0" ]]; then
    libvirtd_args+=(--verbose)
fi
libvirtd "${libvirtd_args[@]}" &
pid=$!

for _ in $(seq 1 100); do
    [[ -S /var/run/libvirt/libvirt-sock ]] && break
    if ! kill -0 "$pid" 2>/dev/null; then
        log "libvirtd exited during startup"
        exit 1
    fi
    sleep 0.2
done

if [[ ! -S /var/run/libvirt/libvirt-sock ]]; then
    log "timed out waiting for /var/run/libvirt/libvirt-sock"
    exit 1
fi

# The packaged default network is only defined by the postinst when systemd is
# around, so define it here; both commands are no-ops on a warm volume.
if ! virsh net-info default >/dev/null 2>&1; then
    if [[ -f /usr/share/libvirt/networks/default.xml ]]; then
        virsh net-define /usr/share/libvirt/networks/default.xml >/dev/null 2>&1 || true
        virsh net-autostart default >/dev/null 2>&1 || true
    else
        log "warning: /usr/share/libvirt/networks/default.xml is missing"
    fi
fi
virsh net-start default >/dev/null 2>&1 || true

log "ready, socket at /var/run/libvirt/libvirt-sock"

trap 'kill -TERM "$pid" 2>/dev/null || true' TERM INT
wait "$pid"
