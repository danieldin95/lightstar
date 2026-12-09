#!/usr/bin/env bash
# Sourced by tests/scenario.sh.

scenario_dashboard() {
    say "dashboard: resource counts, topology and audit"
    if cli_check "hypervisor details" hyper; then
        [[ -n "$(get hyper.name)" ]] && ok "hypervisor has an address" || bad "hypervisor address missing"
    fi
    if cli_check "dashboard resource counts" hyper stats; then
        [[ -n "$(get instance.total)" ]] && ok "instance total is present" || bad "instance total missing"
    fi
    cli_check "guest capacity statistics" guest stats
    if cli_check "guest resource usage" guest usage; then
        [[ "$(get at)" =~ ^[0-9]+$ ]] && ok "guest usage sample time" || bad "guest usage sample time missing"
        [[ "$(get metadata.total)" =~ ^[0-9]+$ ]] && ok "guest usage metadata" || bad "guest usage metadata missing"
    fi
    if cli_check "configured zones" zone && [[ -n "$ZONE_HOST" ]]; then
        expect_item name "$ZONE_HOST"
        if cli_check "list guests through $ZONE_HOST" --host "$ZONE_HOST" guest list; then
            [[ "$(get items)" == "["* ]] && ok "zone guest list is valid JSON" || bad "zone guest list is missing items"
        fi
    fi
    cli_check "host bridges" bridge list
    cli_check "all DHCP leases" network leases
    cli_check "audit log" audit
    if cli audit --csv >"$WORK/audit.csv" && head -n 1 "$WORK/audit.csv" | grep -qx 'User,Date,Client,Action,Node,Method,URL,Target,Status,Message'; then
        ok "audit CSV header"
    else
        bad "audit CSV export"
    fi
}
