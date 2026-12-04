#!/usr/bin/env bash
# Sourced by tests/scenario.sh.

scenario_network() {
    say "network: create NAT and DHCP, then change its state"
    cli_check "create $NET_NAME" network create "$NET_NAME" --bridge "$BRIDGE_NAME" \
        --mode nat --address 10.77.0.1 --dhcp-range 10.77.0.10,10.77.0.50 || return
    CREATED_NET="$NET_NAME"
    if cli_check "list networks" network list; then
        local uuid
        uuid=$(find_item name "$NET_NAME" uuid)
        if [[ -n "$uuid" ]]; then
            CREATED_NET="$uuid"
            ok "$NET_NAME is listed"
        else
            bad "$NET_NAME is missing"
        fi
    fi
    cli_check "disable network autostart" network autostart "$CREATED_NET" false
    if cli_check "show network configuration" network show "$CREATED_NET"; then
        expect autostart False
        expect bridge "$BRIDGE_NAME"
        expect range.0.start 10.77.0.10
        expect range.0.end 10.77.0.50
    fi
    cli_check "enable network autostart" network autostart "$CREATED_NET" true
    if cli_check "read enabled network autostart" network show "$CREATED_NET"; then
        expect autostart True
    fi
    if [[ -n "$LIBVIRT_CONTAINER" ]]; then
        if docker exec "$LIBVIRT_CONTAINER" virsh net-info "$NET_NAME" 2>/dev/null |
            grep -qi 'Autostart:.*no'; then
            ok "libvirt autostart stays off"
        else
            bad "libvirt autostart flag is set"
        fi
    fi
    cli_check "disable network autostart" network autostart "$CREATED_NET" false
    if cli_check "read network autostart after disable" network show "$CREATED_NET"; then
        expect autostart False
    fi
    if cli_check "dump network XML" network xml "$CREATED_NET"; then
        grep -q '<network' "$BODY" && ok "network XML" || bad "network XML missing"
    fi
    cli_check "stop network" network stop "$CREATED_NET"
    cli_check "start network" network start "$CREATED_NET"
    cli_check "list this network's DHCP leases" network leases "$CREATED_NET"
    if cli_check "read active network state" network show "$CREATED_NET"; then
        expect state active
    fi
}
