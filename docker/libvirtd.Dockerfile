# syntax=docker/dockerfile:1
#
# A libvirtd + qemu container. Only useful when the host cannot run libvirt
# itself (immutable OS, demo box, CI). It is a virtualisation host in a box:
# whoever can talk to this container owns the host kernel.
#
FROM debian:bookworm-slim

# Both host architectures run ARM64 guests. x86 hosts also run native x86 guests.
RUN set -eu; \
    set -- qemu-system-arm qemu-efi-aarch64; \
    if [ "$(dpkg --print-architecture)" = amd64 ]; then set -- "$@" qemu-system-x86; fi; \
    apt-get update; \
    apt-get install -y --no-install-recommends \
        libvirt-daemon-system \
        libvirt-clients \
        "$@" \
        qemu-utils \
        dnsmasq-base \
        iptables \
        dbus \
        ca-certificates; \
    rm -rf /var/lib/apt/lists/*

COPY docker/libvirtd-entrypoint.sh /usr/local/bin/libvirtd-entrypoint
RUN chmod 0755 /usr/local/bin/libvirtd-entrypoint \
    && mkdir -p /var/run/libvirt /var/lib/libvirt/images /var/lib/libvirt/boot

VOLUME ["/var/run/libvirt", "/var/lib/libvirt/images"]
EXPOSE 16509

# Ready once the daemon answers on its socket; the client container waits for
# this instead of racing the socket creation.
HEALTHCHECK --interval=15s --timeout=5s --start-period=20s --retries=3 \
    CMD ["virsh", "--connect", "qemu:///system", "uri"]

# libvirt manages guests through cgroups, so the daemon is normally launched
# with --cgroupns=host and /sys/fs/cgroup mounted read-write (see the compose
# file). Without it qemu still runs, but CPU/memory limits are not applied.
ENTRYPOINT ["/usr/local/bin/libvirtd-entrypoint"]
