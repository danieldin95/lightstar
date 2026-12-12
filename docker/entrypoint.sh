#!/usr/bin/env bash
#
# Prepare the configuration volume and hand over to the right daemon.
#
# One image runs two roles:
#
#   node       the libvirt-backed LightStar node (default, port 10010)
#   polarstar  the standalone cluster manager (port 10011, no libvirt access)
#
# Every path and flag can be overridden with an environment variable, and
# arguments given after the image name (a compose `command:` or `docker run
# ... <args>`) are appended to the daemon command line, so a one-off flag
# needs neither a new variable nor a new image.
#
set -euo pipefail

role="${LIGHTSTAR_ROLE:-node}"
case "$role" in
    node|polarstar) ;;
    *)
        echo "star: unknown LIGHTSTAR_ROLE '${role}' (expected node or polarstar)" >&2
        exit 2
        ;;
esac

conf="${LIGHTSTAR_CONF:-/etc/lightstar}"
static="${LIGHTSTAR_STATIC:-/var/lightstar/static}"
cert="${LIGHTSTAR_CRT:-/var/lightstar/cert}"
hyper="${LIGHTSTAR_HYPER:-qemu:///system}"
level="${LIGHTSTAR_LOG_LEVEL:-2}"
cluster_ca="${LIGHTSTAR_CLUSTER_CA:-}"
cluster_insecure="${LIGHTSTAR_CLUSTER_INSECURE:-0}"
cluster_probe="${LIGHTSTAR_CLUSTER_PROBE:-30s}"
# A plain `-` keeps an explicitly empty value: empty disables the node's
# embedded cluster listener and is the intended setting for a managed node.
cluster_listen="${LIGHTSTAR_CLUSTER_LISTEN-0.0.0.0:10011}"

# The manager owns a separate port, so the role alone keeps the two dashboards
# apart when no port is given. The image exports the node port for
# LIGHTSTAR_LISTEN, so a manager start without an explicit port is worth a
# warning: it would collide with a node on the same host.
if [[ -n "${LIGHTSTAR_LISTEN:-}" ]]; then
    listen="$LIGHTSTAR_LISTEN"
elif [[ "$role" == polarstar ]]; then
    listen="0.0.0.0:10011"
else
    listen="0.0.0.0:10010"
fi

log() { echo "star: $*" >&2; }

if [[ "$role" == polarstar && "$listen" == "0.0.0.0:10010" ]]; then
    log "warning: polarstar is using the node port ${listen}; set LIGHTSTAR_LISTEN=0.0.0.0:10011"
fi

# 0700 only applies when the directory is created here: the volume holds
# auth.json, secret.key and the cluster registry key, but an operator-managed
# directory keeps whatever mode it already has.
mkdir -p -m 700 "$conf"
if [[ "$role" == node ]]; then
    # Only the node owns the certificate directory. The manager mounts the
    # node's directory read-only, so touching it here would hide a bad mount.
    mkdir -p -m 700 "$cert"
fi

# Seed the shipped examples once. An existing file is never overwritten, so
# users and permissions survive `docker compose up --force-recreate`.
for name in auth permission; do
    target="${conf}/${name}.json"
    [[ -f "$target" ]] && continue
    example="/usr/share/lightstar/${name}.json"
    if [[ -f "$example" ]]; then
        install -m 0600 "$example" "$target"
        log "seeded ${target} from the packaged example"
    else
        log "warning: ${example} is missing, ${target} was not seeded"
    fi
done

# Flags shared by both roles.
args=(
    -conf "$conf"
    -static:dir "$static"
    -listen "$listen"
    -log:level "$level"
    -cluster:probe "$cluster_probe"
)

if [[ -n "$cluster_ca" ]]; then
    args+=(-cluster:ca "$cluster_ca")
fi
if [[ "$cluster_insecure" == "1" || "$cluster_insecure" == "true" ]]; then
    args+=(-cluster:insecure)
    log "warning: node certificate verification is disabled"
fi

# Both daemons enable HTTPS as soon as the certificate directory they are given
# exists, so the flag is always explicit: a usable pair switches TLS on, an
# empty value keeps the listener on HTTP. Without the empty value the manager
# would pick up /var/lightstar/cert (it is created in the image) and then fail
# to listen because that directory holds no crt/key pair.
if [[ -s "$cert/crt" && -s "$cert/key" ]]; then
    args+=(-crt:dir "$cert")
    log "serving https with ${cert}/crt"
else
    args+=(-crt:dir "")
    if [[ -e "$cert/crt" || -e "$cert/key" ]]; then
        log "warning: ${cert} has no usable crt/key pair, serving http://${listen}"
    fi
fi

if [[ "$role" == polarstar ]]; then
    binary="polarstar"
else
    binary="lightstar"
    # The node image ships virsh; a wrong base image would fail much later with
    # a confusing "virsh: executable file not found" on the first request.
    if ! command -v virsh >/dev/null 2>&1; then
        log "virsh is missing; mount the libvirt socket and install libvirt-clients"
        exit 1
    fi
    if [[ "$hyper" == qemu:///system* && ! -S /var/run/libvirt/libvirt-sock ]]; then
        log "warning: /var/run/libvirt/libvirt-sock is not mounted, libvirt calls will fail"
    fi
    args+=(-hyper "$hyper")
    # Empty disables the node's own cluster listener; a dedicated PolarStar
    # deployment runs every node dashboard-only.
    case "$cluster_listen" in
        off|none) cluster_listen="" ;;
    esac
    args+=(-cluster:listen "$cluster_listen")
fi

if ! command -v "$binary" >/dev/null 2>&1; then
    log "${binary} is not in PATH"
    exit 127
fi

log "starting ${binary} (role ${role}) on ${listen}"
exec "$binary" "${args[@]}" "$@"
