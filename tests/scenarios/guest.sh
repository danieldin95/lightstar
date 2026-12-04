#!/usr/bin/env bash
# Sourced by tests/scenario.sh.

scenario_instance() {
    say "guest: configure devices, snapshot and exercise power states"
    local store="${STORE_ALIAS:-$STORE}" disk="" mac="" cdrom=""
    local image=()
    if [[ "$TEMPLATE_UPLOADED" == 1 ]]; then
        image=(--disk-source "$store:/$TEMPLATE_NAME")
    fi
    cli_check "create $VM_NAME" guest create "$VM_NAME" --datastore "$store" "${image[@]}" || return
    CREATED_VM=$(get uuid)
    if [[ -z "$CREATED_VM" ]]; then
        CREATED_VM="$VM_NAME"
        bad "guest creation did not return a UUID"
    fi
    api GET "/api/datastore/$store/volume?directory=$VM_NAME"
    if [[ "$HTTP_CODE" == 200 ]]; then
        ok "list guest directory in its datastore"
        expect_item type file
    else
        bad "list guest directory in its datastore" "$HTTP_CODE $(head -c 200 "$BODY")"
    fi
    api GET "/api/datastore/.$VM_NAME/volume"
    [[ "$HTTP_CODE" == 200 ]] && ok "legacy guest directory URL" ||
        bad "legacy guest directory URL" "$HTTP_CODE $(head -c 200 "$BODY")"
    if [[ -n "$LIBVIRT_CONTAINER" ]]; then
        local pools
        if pools=$(docker exec "$LIBVIRT_CONTAINER" virsh pool-list --all --name) &&
            ! grep -Fxq ".$VM_NAME" <<<"$pools" &&
            { [[ -z "$STORE_ALIAS" ]] || ! grep -Fxq "${STORE_ALIAS#datastore@}" <<<"$pools"; }; then
            ok "guest and scratch datastore have no libvirt storage pools"
        else
            bad "filesystem guest or datastore unexpectedly has a libvirt pool"
        fi
    fi
    if [[ "$TEMPLATE_UPLOADED" == 1 ]]; then
        api DELETE "/api/datastore/$CREATED_STORE/volume/$TEMPLATE_NAME"
        if [[ "$HTTP_CODE" == 409 ]]; then
            ok "cannot remove the template backing the guest"
        else
            bad "expected 409 when deleting the guest template" "$HTTP_CODE $(head -c 200 "$BODY")"
        fi
    fi
    cli_check "set guest title" guest title "$VM_NAME" "LightStar scenario"
    cli_check "set guest CPU" guest cpu "$VM_NAME" 2 host-model
    cli_check "set guest memory" guest memory "$VM_NAME" 640
    if cli_check "show updated guest" guest show "$VM_NAME"; then
        expect title "LightStar scenario"
        expect maxCpu 2
        expect cpuMode host-model
        expect maxMem 655360
    fi
    if cli_check "dump guest XML" guest xml "$VM_NAME"; then
        grep -q '<domain' "$BODY" && ok "guest XML" || bad "guest XML missing"
    fi
    if cli_check "attach a second disk" guest disk add "$VM_NAME" 128MiB 2; then
        disk=$(get message)
        if cli_check "list guest disks" guest disk list "$VM_NAME"; then
            expect_item device "$disk"
        fi
    fi
    if [[ -n "$CREATED_NET" ]] && cli_check "attach interface" guest interface add "$VM_NAME" "$BRIDGE_NAME" 1; then
        if cli_check "list guest interfaces" guest interface list "$VM_NAME"; then
            mac=$(find_item source "$BRIDGE_NAME" address)
            expect_item source "$BRIDGE_NAME"
        fi
        if cli_check "list network ports" network ports "$CREATED_NET"; then
            expect_item address "$mac"
        fi
    fi
    if [[ "$UPLOADED" == 1 ]] && cli_check "attach ISO" guest disk iso "$VM_NAME" "${STORE_ALIAS}:/$ISO_NAME" 1; then
        cdrom=$(get message)
        if cli_check "list guest disks with CD-ROM" guest disk list "$VM_NAME"; then
            expect_item device "$cdrom"
        fi
    fi

    SNAPSHOT="lt-snapshot"
    if cli_check "create offline guest snapshot" guest snapshot create "$VM_NAME" "$SNAPSHOT"; then
        if cli_check "list guest snapshots" guest snapshot list "$VM_NAME"; then
            expect_item name "$SNAPSHOT"
        fi
        if cli_check "show guest snapshot" guest snapshot show "$VM_NAME" "$SNAPSHOT"; then
            expect items.0.name "$SNAPSHOT"
        fi
        cli_check "revert guest snapshot" guest snapshot revert "$VM_NAME" "$SNAPSHOT"
        if cli_check "remove guest snapshot" guest snapshot remove "$VM_NAME" "$SNAPSHOT"; then
            if cli_check "list snapshots after removal" guest snapshot list "$VM_NAME"; then
                expect_absent name "$SNAPSHOT"
            fi
            SNAPSHOT=""
        fi
    fi

    if cli_check "list guest graphics" guest graphics list "$VM_NAME"; then
        expect_item type vnc
    fi
    if cli_check "get the browser console URL" guest console "$VM_NAME"; then
        if [[ "$(get '')" == "$URL/ui/console?"* ]]; then
            ok "console URL points to the tested server"
        else
            bad "unexpected console URL"
        fi
    fi
    if cli_check "export virt-viewer configuration" guest viewer "$VM_NAME"; then
        grep -qx '\[virt-viewer\]' "$BODY" && ok "virt-viewer configuration header" || bad "viewer configuration missing"
    fi

    if cli_check "start guest" guest start "$VM_NAME" && expect_state running; then
        cli_check "reset guest" guest reset "$VM_NAME"
        if cli_check "suspend guest" guest suspend "$VM_NAME"; then
            expect_state paused
        fi
        if cli_check "resume guest" guest resume "$VM_NAME"; then
            expect_state running
        fi
        # An empty guest may ignore ACPI. Check that the command was accepted,
        # then force stop it only if it is still active.
        cli_check "request ACPI shutdown" guest shutdown "$VM_NAME"
        local state
        state=$(instance_state)
        if [[ "$state" != shutoff ]]; then
            cli_check "force stop guest" guest stop "$VM_NAME"
        fi
        expect_state shutoff
    fi

    if [[ -n "$cdrom" ]]; then
        cli_check "detach CD-ROM" guest disk remove "$VM_NAME" "$cdrom"
    fi
    if [[ -n "$disk" ]]; then
        cli_check "detach data disk" guest disk remove "$VM_NAME" "$disk"
    fi
    if cli_check "list disks after detaching" guest disk list "$VM_NAME"; then
        [[ -z "$cdrom" ]] || expect_absent device "$cdrom"
        [[ -z "$disk" ]] || expect_absent device "$disk"
    fi
    if [[ -n "$mac" ]]; then
        cli_check "detach interface" guest interface remove "$VM_NAME" "$mac"
        if cli_check "list interfaces after detaching" guest interface list "$VM_NAME"; then
            expect_absent address "$mac"
        fi
    fi
    cli_check "enable guest autostart" guest autostart "$CREATED_VM" true
    if cli_check "read guest autostart" guest show "$CREATED_VM"; then
        expect autostart True
        expect state shutoff
    fi
    if [[ -n "$LIBVIRT_CONTAINER" ]]; then
        if docker exec "$LIBVIRT_CONTAINER" virsh dominfo "$VM_NAME" 2>/dev/null |
            grep -qi 'Autostart:.*disable'; then
            ok "libvirt autostart stays off"
        else
            bad "libvirt autostart flag is set"
        fi
    fi
    cli_check "disable guest autostart" guest autostart "$CREATED_VM" false
    if cli_check "read guest autostart after disable" guest show "$CREATED_VM"; then
        expect autostart False
    fi
    if [[ -n "$SERVICE_CONTAINER" ]]; then
        scenario_autostart_restart
    fi
    [[ $KEEP -eq 0 ]] || return
    if cli_check "remove guest" guest remove "$VM_NAME"; then
        CREATED_VM=""
        if cli_check "list guests after removal" guest list; then
            expect_absent name "$VM_NAME"
        fi
    fi
}

instance_state() {
    cli --json guest show "$CREATED_VM" >"$BODY" && get state
}

scenario_remove_resources() {
    [[ $KEEP -eq 0 ]] || return
    if [[ -n "$CREATED_NET" ]] && cli_check "remove test network" network remove "$CREATED_NET"; then
        CREATED_NET=""
        if cli_check "list networks after removal" network list; then
            expect_absent name "$NET_NAME"
        fi
    fi
    if [[ -n "$CREATED_STORE" ]]; then
        if [[ "$TEMPLATE_UPLOADED" == 1 ]]; then
            if cli datastore volume download "$CREATED_STORE" "$TEMPLATE_NAME" >"$WORK/template-after.raw" &&
                cmp -s "$WORK/$TEMPLATE_NAME" "$WORK/template-after.raw"; then
                ok "guest removal preserves the original template"
            else
                bad "guest template is missing or changed after guest removal"
            fi
            cli_check "remove unused guest template" datastore volume remove "$CREATED_STORE" "$TEMPLATE_NAME"
        fi
        if [[ "$UPLOADED" == 1 ]] && cli_check "remove the uploaded ISO" datastore volume remove "$CREATED_STORE" "$ISO_NAME"; then
            if cli_check "list volumes after ISO removal" datastore volume list "$CREATED_STORE"; then
                expect_absent name "$ISO_NAME"
            fi
        fi
        if cli_check "clean and remove scratch datastore" datastore clean "$CREATED_STORE"; then
            if cli_check "list datastores after cleanup" datastore list; then
                if expect_absent name "$STORE_ALIAS"; then
                    CREATED_STORE=""
                fi
            fi
        fi
    fi
}
