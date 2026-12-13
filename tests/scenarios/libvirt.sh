#!/usr/bin/env bash
# Sourced by tests/scenario.sh. Explicit URI enables host-side checks; an
# optional container runs virsh there, with the same URI when supplied.

libvirt_enabled() {
    [[ -n "$LIBVIRT_CONTAINER" || -n "$LIBVIRT_URI" ]]
}

libvirt_cmd() {
    local connection=()
    [[ -z "$LIBVIRT_URI" ]] || connection=(-c "$LIBVIRT_URI")
    if [[ -n "$LIBVIRT_CONTAINER" ]]; then
        docker exec -e LC_ALL=C "$LIBVIRT_CONTAINER" virsh "${connection[@]}" "$@"
    else
        LC_ALL=C virsh "${connection[@]}" "$@"
    fi
}

libvirt_autostart_off() {
    local kind=$1 resource=$2 info
    if ! info=$(libvirt_cmd "$kind" "$resource" 2>&1); then
        bad "cannot inspect libvirt resource $resource; check the test hypervisor target" "$info"
    elif grep -Eq '^Autostart:[[:space:]]+(no|disable)[[:space:]]*$' <<<"$info"; then
        ok "libvirt autostart stays off"
    else
        bad "libvirt autostart is not disabled for $resource" "$info"
    fi
}
