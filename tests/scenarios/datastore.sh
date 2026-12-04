#!/usr/bin/env bash
# Sourced by tests/scenario.sh.

scenario_datastore() {
    say "datastore: create, change state, upload and download"
    cli_check "list datastores" datastore list || return
    local alias=""
    for i in 04 05 06 07 08 09; do
        find_item name "datastore@$i"
        case $? in
            0) continue ;;
            1) alias="datastore@$i"; break ;;
            *) bad "could not read datastore list"; return ;;
        esac
    done
    if [[ -z "$alias" ]]; then
        skip "no free datastore alias (04..09)"
        return
    fi
    cli_check "create $alias" datastore create "$alias" || return
    STORE_ALIAS="$alias"
    CREATED_STORE="${alias#datastore@}"
    if cli_check "show $alias" datastore show "$alias"; then
        local uuid
        uuid=$(get uuid)
        [[ -z "$uuid" ]] || CREATED_STORE="$uuid"
        expect name "$alias"
    fi
    cli_check "disable datastore autostart" datastore autostart "$CREATED_STORE" false
    if cli_check "read datastore autostart" datastore show "$CREATED_STORE"; then
        expect autostart False
    fi
    cli_check "enable datastore autostart" datastore autostart "$CREATED_STORE" true
    if cli_check "read enabled datastore autostart" datastore show "$CREATED_STORE"; then
        expect autostart True
    fi
    if [[ -n "$LIBVIRT_CONTAINER" ]] &&
        docker exec "$LIBVIRT_CONTAINER" virsh pool-info "$CREATED_STORE" >/dev/null 2>&1; then
        if docker exec "$LIBVIRT_CONTAINER" virsh pool-info "$CREATED_STORE" 2>/dev/null |
            grep -qi 'Autostart:.*no'; then
            ok "libvirt autostart stays off"
        else
            bad "libvirt autostart flag is set"
        fi
    fi
    cli_check "disable datastore autostart after enable" datastore autostart "$CREATED_STORE" false
    if cli_check "read datastore autostart after disable" datastore show "$CREATED_STORE"; then
        expect autostart False
    fi
    cli_check "stop datastore" datastore stop "$CREATED_STORE"
    cli_check "start datastore" datastore start "$CREATED_STORE"
    cli_check "refresh datastore" datastore refresh "$CREATED_STORE"
    if cli_check "dump datastore XML" datastore xml "$CREATED_STORE"; then
        grep -q '<pool ' "$BODY" && ok "pool XML" || bad "pool XML missing"
    fi

    head -c 65536 /dev/zero > "$WORK/$ISO_NAME"
    cli_check "upload $ISO_NAME" datastore upload "$CREATED_STORE" "$WORK/$ISO_NAME" || return
    UPLOADED=1
    if cli_check "list uploaded volumes" datastore volume list "$CREATED_STORE"; then
        expect_item name "$ISO_NAME"
    fi
    if cli_check "list ISO images" datastore iso "$alias"; then
        expect_item name "$ISO_NAME"
    fi
    local target=()
    [[ -z "$ZONE_HOST" ]] || target=(--host "$ZONE_HOST")
    if cli "${target[@]}" datastore volume download "$CREATED_STORE" "$ISO_NAME" >"$WORK/download.iso" &&
        cmp -s "$WORK/$ISO_NAME" "$WORK/download.iso"; then
        ok "downloaded ISO matches upload"
    else
        bad "downloaded ISO differs from upload"
    fi
    head -c 1048576 /dev/zero > "$WORK/$TEMPLATE_NAME"
    if cli_check "upload guest template" datastore upload "$CREATED_STORE" "$WORK/$TEMPLATE_NAME"; then
        TEMPLATE_UPLOADED=1
    fi
}
