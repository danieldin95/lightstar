#!/usr/bin/env bash
# Sourced by tests/automation.sh.
#
# Capability M5: SSH access bundle, manual address override, port mappings
# (including a real TCP connection through the forward) and WebSSH fields.
# Boot-dependent checks SKIP when the guest is not SSH-ready.

scenario_ssh() {
    module_begin "ssh"

    if [[ -z "$VM_UUID" ]]; then
        skip "SSH and port-mapping checks (no test guest)"
        module_end
        return
    fi

    api GET "/api/v1/instance/${VM_UUID}/ssh"
    expect_code "SSH bundle endpoint returns 200" 200
    expect_json "SSH bundle names the guest" name "$VM_NAME"
    expect_present "SSH bundle reports the guest state" state
    expect_present "SSH bundle suggests a login user" user
    expect_key "SSH bundle reports the SSH port" port
    expect_key "SSH bundle lists port mappings" portmaps
    if [[ -n "$VM_IP" ]]; then
        expect_contains "SSH direct command targets the detected IP" "$(json_get directCommand)" "$VM_IP"
        expect_contains "SSH bundle returns a WebSSH target" "$(json_get webssh)" "/static/sshy/index.html"
    else
        skip "detected SSH address checks (guest has no IP)"
    fi

    # A manually recorded address wins and feeds command/WebSSH/readiness.
    api PUT "/api/v1/instance/${VM_UUID}/ssh/address" '{"host":"192.0.2.10","port":2222,"user":"ci"}'
    expect_code "set manual SSH address" 200
    expect_json "manual address marks the bundle manual" manual true
    expect_json "manual address reports the host" ip 192.0.2.10
    expect_num "manual address reports the port" port 2222
    expect_json "manual address reports the user" user ci
    expect_json "manual address renders the ssh command" command "ssh -p 2222 ci@192.0.2.10"
    expect_contains "manual address feeds the WebSSH target" "$(json_get webssh)" "192.0.2.10"
    expect_contains "manual address WebSSH target keeps the port" "$(json_get webssh)" "2222"

    api GET "/api/v1/instance/${VM_UUID}/ssh"
    expect_code "read back the SSH bundle" 200
    expect_json "manual address is persisted on read" address.host 192.0.2.10
    expect_num "manual port is persisted on read" address.port 2222
    expect_json "manual user is persisted on read" address.user ci
    expect_json "manual flag is persisted on read" manual true

    api PUT "/api/v1/instance/${VM_UUID}/ssh/address" '{"host":"example.com"}'
    expect_code "manual address with a non-IP host is rejected" 400
    expect_json "invalid host uses invalid_host" error.code invalid_host
    api PUT "/api/v1/instance/${VM_UUID}/ssh/address" '{"host":"192.0.2.10","port":70000}'
    expect_code "manual address with an invalid port is rejected" 400
    expect_json "invalid port uses invalid_port" error.code invalid_port
    api PUT "/api/v1/instance/${VM_UUID}/ssh/address" '{"host":"192.0.2.10","port":2222,"user":"bad user"}'
    expect_code "manual address with an invalid user is rejected" 400
    expect_json "invalid user uses invalid_user" error.code invalid_user

    api DELETE "/api/v1/instance/${VM_UUID}/ssh/address"
    expect_code "clear manual SSH address" 200
    if [[ "$(json_get manual)" == "true" ]]; then
        bad "manual address is cleared" "manual still true"
    else
        ok "manual address is cleared"
    fi

    # Port mapping lifecycle; needs a reachable guest address.
    if [[ "$VM_READY" != 1 || "$SKIP_BOOT" == 1 ]]; then
        skip "port mapping lifecycle and TCP reachability (guest is not SSH-ready)"
        module_end
        return
    fi
    # A suite that runs on the LightStar host can reach a loopback-bound
    # mapping directly. From another machine the mapping must bind 0.0.0.0 and
    # the TCP check has to use the server address from --url.
    local probe_host="127.0.0.1" bind_json="" url_host
    url_host="${URL#*://}"; url_host="${url_host%%/*}"
    if [[ "$url_host" == \[* ]]; then
        url_host="${url_host%%]*}"; url_host="${url_host#[}"
    else
        url_host="${url_host%%:*}"
    fi
    if [[ "$url_host" != "127.0.0.1" && "$url_host" != "localhost" && "$url_host" != "::1" ]]; then
        bind_json=',"bind":"0.0.0.0"'
        probe_host="$url_host"
    fi
    api POST "/api/v1/instance/${VM_UUID}/portmap" "{\"guestPort\":22,\"protocol\":\"tcp\"${bind_json}}"
    if [[ "$HTTP_CODE" != 201 ]]; then
        bad "create port mapping" "HTTP $HTTP_CODE $(head -c 300 "$BODY")"
        module_end
        return
    fi
    ok "create port mapping"
    local map_id host_port url
    map_id=$(json_get id)
    host_port=$(json_num hostPort)
    url=$(json_get url)
    track_portmap "${VM_UUID}:${map_id}"
    expect_present "port mapping has an id" id
    expect_num_between "port mapping uses the 9000-9999 range" hostPort 9000 9999
    expect_json "port mapping forwards the requested guest port" guestPort 22
    expect_in "port mapping binds loopback unless a public host is configured" "$(json_get host)" 127.0.0.1 0.0.0.0
    expect_present "port mapping reports a connect host" connectHost
    expect_prefix "port mapping URL is a tcp URL" "$url" tcp://
    expect_contains "port mapping command uses the host port" "$(json_get command)" "$host_port"

    api GET "/api/v1/instance/${VM_UUID}/portmap"
    expect_code "list port mappings" 200
    expect_listed "created port mapping is listed" id "$map_id"

    api GET "/api/v1/instance/${VM_UUID}/ssh"
    expect_contains "SSH bundle command uses the mapped port" "$(json_get command)" "$host_port"
    expect_contains "SSH config snippet uses the mapped port" "$(json_get configSnippet)" "Port ${host_port}"

    if python3 - "$probe_host" "$host_port" <<'PY'
import socket, sys, time
host = sys.argv[1]
port = int(sys.argv[2])
for _ in range(10):
    try:
        sock = socket.create_connection((host, port), timeout=2)
        sock.close()
        sys.exit(0)
    except OSError:
        time.sleep(1)
sys.exit(1)
PY
    then
        ok "mapped port accepts a real TCP connection"
    else
        bad "mapped port accepts a real TCP connection" "${probe_host}:${host_port} refused"
    fi

    api DELETE "/api/v1/instance/${VM_UUID}/portmap/${map_id}"
    expect_code "delete port mapping" 200
    api GET "/api/v1/instance/${VM_UUID}/portmap"
    expect_code "list port mappings after delete" 200
    if [[ "$(json_len items)" -eq 0 ]]; then ok "port mapping list is empty after delete"; else bad "port mapping list is empty after delete"; fi
    api DELETE "/api/v1/instance/${VM_UUID}/portmap/lt-missing-${SUFFIX}"
    expect_code "delete unknown port mapping returns 404" 404
    api POST "/api/v1/instance/${VM_UUID}/portmap" '{"guestPort":0}'
    expect_code "port mapping with an invalid guestPort is rejected" 400
    module_end
}
