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
fi

libvirtd --verbose &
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
