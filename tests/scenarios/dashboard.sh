#!/usr/bin/env bash
# Sourced by tests/scenario.sh.

scenario_dashboard() {
    say "dashboard: resource counts, topology and history"
    if cli_check "hypervisor details" hyper; then
        [[ -n "$(get hyper.name)" ]] && ok "hypervisor has an address" || bad "hypervisor address missing"
    fi
    if cli_check "dashboard resource counts" hyper stats; then
        [[ -n "$(get instance.total)" ]] && ok "instance total is present" || bad "instance total missing"
    fi
    cli_check "guest capacity statistics" guest stats
    if cli_check "configured zones" zone && [[ -n "$ZONE_HOST" ]]; then
        expect_item name "$ZONE_HOST"
        if cli_check "list guests through $ZONE_HOST" --host "$ZONE_HOST" guest list; then
            [[ "$(get items)" == "["* ]] && ok "zone guest list is valid JSON" || bad "zone guest list is missing items"
        fi
    fi
    cli_check "host bridges" bridge list
    cli_check "all DHCP leases" network leases
    cli_check "operation history" history
    if cli history --csv >"$WORK/history.csv" && head -n 1 "$WORK/history.csv" | grep -qx 'User,Date,Client,Message,URL'; then
        ok "history CSV header"
    else
        bad "history CSV export"
    fi
}
