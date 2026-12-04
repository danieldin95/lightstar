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
    cli_check "enable bridge stp" bridge stp "$NODE_BRIDGE" on || return
    if cli_check "show bridge with stp enabled" bridge show "$NODE_BRIDGE"; then
        if python3 -c 'import json,sys; assert json.load(open(sys.argv[1]))["bridge"]["stp"] is True' "$BODY"; then
            ok "stp is enabled"
        else
            bad "stp was not enabled"
        fi
    fi
    cli_check "disable bridge stp" bridge stp "$NODE_BRIDGE" off || return
    if cli_check "show bridge with stp disabled" bridge show "$NODE_BRIDGE"; then
        if python3 -c 'import json,sys; assert json.load(open(sys.argv[1]))["bridge"]["stp"] is False' "$BODY"; then
            ok "stp is disabled"
        else
            bad "stp was not disabled"
        fi
    fi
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
    if ! docker exec "$BRIDGE_TEST_CONTAINER" ip link add name "$NODE_VLAN_PARENT" type dummy; then
        bad "create vlan parent interface"
        return
    fi
    NODE_VLAN_CREATED=1
    cli_check "add whole interface with vlan 0" bridge add-vlan "$NODE_BRIDGE" "$NODE_VLAN_PARENT" 0 || return
    if cli_check "read whole interface membership" bridge show "$NODE_BRIDGE"; then
        if python3 -c 'import json,sys; assert sys.argv[2] in json.load(open(sys.argv[1]))["bridge"]["members"]' "$BODY" "$NODE_VLAN_PARENT"; then
            ok "vlan 0 attaches the whole interface"
        else
            bad "vlan 0 did not attach the whole interface"
        fi
    fi
    cli_check "remove whole interface member" bridge remove-member "$NODE_BRIDGE" "$NODE_VLAN_PARENT" || return
    docker exec "$BRIDGE_TEST_CONTAINER" ip addr add 192.0.2.1/32 dev "$NODE_VLAN_PARENT"
    api POST "/api/bridge/$NODE_BRIDGE/vlan" "{\"parent\":\"$NODE_VLAN_PARENT\",\"vlan\":$NODE_VLAN_ID}"
    [[ "$HTTP_CODE" == 409 ]] && ok "vlan rejects a parent with an address" ||
        bad "expected 409 for a parent with an address" "$HTTP_CODE"
    api POST "/api/bridge/$NODE_BRIDGE/vlan" "{\"parent\":\"$NODE_VLAN_PARENT\",\"vlan\":0}"
    [[ "$HTTP_CODE" == 409 ]] && ok "vlan 0 rejects an interface with an address" ||
        bad "expected 409 for a whole interface with an address" "$HTTP_CODE"
    docker exec "$BRIDGE_TEST_CONTAINER" ip addr del 192.0.2.1/32 dev "$NODE_VLAN_PARENT"
    cli_check "add vlan bridge member" bridge add-vlan "$NODE_BRIDGE" "$NODE_VLAN_PARENT" "$NODE_VLAN_ID" || return
    if docker exec "$BRIDGE_TEST_CONTAINER" ip -br link show dev "$NODE_VLAN_PARENT" | grep -q "UP"; then
        ok "vlan creation brings a down parent up"
    else
        bad "vlan creation left the parent interface down"
    fi
    if cli_check "read vlan bridge membership" bridge show "$NODE_BRIDGE"; then
        if python3 -c 'import json,sys; data=json.load(open(sys.argv[1])); assert sys.argv[2] in data["bridge"]["members"]; assert sys.argv[3] in data["vlanParents"]' "$BODY" "$NODE_VLAN_MEMBER" "$NODE_VLAN_PARENT"; then
            ok "vlan member is attached"
        else
            bad "vlan member is missing from the bridge"
        fi
    fi
    docker exec "$BRIDGE_TEST_CONTAINER" ip addr add 192.0.2.2/32 dev "$NODE_VLAN_MEMBER"
    api POST "/api/bridge/$NODE_BRIDGE/vlan" "{\"parent\":\"$NODE_VLAN_PARENT\",\"vlan\":$NODE_VLAN_ID}"
    [[ "$HTTP_CODE" == 409 ]] && ok "vlan rejects a subinterface with an address" ||
        bad "expected 409 for a subinterface with an address" "$HTTP_CODE"
    docker exec "$BRIDGE_TEST_CONTAINER" ip addr del 192.0.2.2/32 dev "$NODE_VLAN_MEMBER"
    cli_check "remove vlan bridge member" bridge remove-member "$NODE_BRIDGE" "$NODE_VLAN_MEMBER" || return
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
