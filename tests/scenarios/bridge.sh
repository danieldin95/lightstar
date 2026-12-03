#!/usr/bin/env bash
# Sourced by tests/scenario.sh.

scenario_node_bridge() {
    [[ -n "$BRIDGE_TEST_CONTAINER" ]] || return
    say "node bridge: create, add and remove a temporary interface"
    if ! docker exec "$BRIDGE_TEST_CONTAINER" ip link add name "$NODE_MEMBER" type dummy; then
        bad "create temporary bridge member"
        return
    fi
    NODE_MEMBER_CREATED=1
    cli_check "create node bridge" bridge create "$NODE_BRIDGE" || return
    NODE_BRIDGE_CREATED=1
    if cli_check "list node bridges" bridge list; then
        expect_item name "$NODE_BRIDGE"
    fi
    if cli_check "show available bridge interfaces" bridge show "$NODE_BRIDGE"; then
        if python3 -c 'import json,sys; assert sys.argv[2] in json.load(open(sys.argv[1]))["available"]' "$BODY" "$NODE_MEMBER"; then
            ok "temporary interface is available"
        else
            bad "temporary interface missing from available interfaces"
        fi
    fi
    cli_check "add node bridge member" bridge add-member "$NODE_BRIDGE" "$NODE_MEMBER" || return
    if cli_check "read node bridge membership" bridge show "$NODE_BRIDGE"; then
        expect bridge.members.0 "$NODE_MEMBER"
    fi
    api DELETE "/api/bridge/$NODE_BRIDGE"
    [[ "$HTTP_CODE" == 409 ]] && ok "bridge deletion rejects attached members" ||
        bad "expected 409 while bridge still has members" "$HTTP_CODE"
    cli_check "remove node bridge member" bridge remove-member "$NODE_BRIDGE" "$NODE_MEMBER" || return
    cli_check "define a guest attached to the node bridge" guest create "$NODE_BRIDGE" --disk 0 --datastore "$STORE" --bridge "$NODE_BRIDGE" || return
    NODE_GUEST_CREATED=1
    api DELETE "/api/bridge/$NODE_BRIDGE"
    [[ "$HTTP_CODE" == 409 ]] && ok "bridge deletion rejects inactive guest references" ||
        bad "expected 409 when a guest references the bridge" "$HTTP_CODE"
    cli_check "remove guest attached to node bridge" guest remove "$NODE_BRIDGE" || return
    NODE_GUEST_CREATED=0
    if cli_check "remove node bridge" bridge remove "$NODE_BRIDGE"; then
        NODE_BRIDGE_CREATED=0
        if cli_check "list bridges after removal" bridge list; then
            expect_absent name "$NODE_BRIDGE"
        fi
    fi
}
