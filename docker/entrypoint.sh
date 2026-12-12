#!/usr/bin/env bash
#
# Prepare the configuration volume on first start and hand over to LightStar.
# Every path can be overridden with an environment variable, so the same image
# works for a plain docker run and for the compose file next to it.
#
set -euo pipefail

conf="${LIGHTSTAR_CONF:-/etc/lightstar}"
static="${LIGHTSTAR_STATIC:-/var/lightstar/static}"
cert="${LIGHTSTAR_CRT:-/var/lightstar/cert}"
listen="${LIGHTSTAR_LISTEN:-0.0.0.0:10010}"
hyper="${LIGHTSTAR_HYPER:-qemu:///system}"
level="${LIGHTSTAR_LOG_LEVEL:-2}"
role="${LIGHTSTAR_ROLE:-node}"
cluster_ca="${LIGHTSTAR_CLUSTER_CA:-}"
cluster_insecure="${LIGHTSTAR_CLUSTER_INSECURE:-0}"
cluster_probe="${LIGHTSTAR_CLUSTER_PROBE:-30s}"
cluster_listen="${LIGHTSTAR_CLUSTER_LISTEN-0.0.0.0:10011}"
if [[ "$cluster_listen" == "off" || "$cluster_listen" == "none" ]]; then
    cluster_listen=""
fi

log() {
    echo "star: $*" >&2
}

mkdir -p "$conf" "$cert"

# Seed the shipped examples once. An existing file is never overwritten, so
# users, zones and permissions survive `docker compose up --force-recreate`.
for name in auth zone permission; do
    target="$conf/$name.json"
    if [[ ! -f "$target" ]]; then
        install -m 0600 "/usr/share/lightstar/$name.json" "$target"
        log "seeded $target from the packaged example"
    fi
done

# Standalone PolarStar: no libvirt, no node data; only the cluster API and its
# own dashboard on its own port.
if [[ "$role" == "polarstar" ]]; then
    args=(
        -conf "$conf"
        -static:dir "$static"
        -listen "$listen"
        -log:level "$level"
        -cluster:probe "$cluster_probe"
    )
    if [[ -s "$cert/crt" && -s "$cert/key" ]]; then
        args+=(-crt:dir "$cert")
        log "serving https with $cert/crt"
    fi
    if [[ -n "$cluster_ca" ]]; then
        args+=(-cluster:ca "$cluster_ca")
    fi
    if [[ "$cluster_insecure" == "1" || "$cluster_insecure" == "true" ]]; then
        args+=(-cluster:insecure)
    fi
    exec polarstar "${args[@]}"
fi

# The image ships virsh, but a wrong base image would fail much later with a
# confusing "virsh: executable file not found" on the first request.
if ! command -v virsh >/dev/null 2>&1; then
    log "virsh is missing; mount the libvirt socket and install libvirt-clients"
    exit 1
fi

# qemu:///system talks to libvirtd over this socket; without it the UI loads
# but every resource call fails, which is hard to diagnose from the web page.
if [[ "$hyper" == qemu:///system* && ! -S /var/run/libvirt/libvirt-sock ]]; then
    log "warning: /var/run/libvirt/libvirt-sock is not mounted, libvirt calls will fail"
fi

args=(
    -conf "$conf"
    -static:dir "$static"
    -listen "$listen"
    -hyper "$hyper"
    -log:level "$level"
    -cluster:probe "$cluster_probe"
    -cluster:listen "$cluster_listen"
)

# Cluster mode: the manager verifies node certificates with the system roots or
# this CA. Skipping verification is a lab-only escape hatch.
if [[ -n "$cluster_ca" ]]; then
    args+=(-cluster:ca "$cluster_ca")
fi
if [[ "$cluster_insecure" == "1" || "$cluster_insecure" == "true" ]]; then
    args+=(-cluster:insecure)
fi

# Only ask for TLS when a usable pair is actually mounted: the daemon enables
# HTTPS as soon as the certificate directory exists.
if [[ -s "$cert/crt" && -s "$cert/key" ]]; then
    args+=(-crt:dir "$cert")
    log "serving https with $cert/crt"
fi

exec lightstar "${args[@]}"
