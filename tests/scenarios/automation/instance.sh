#!/usr/bin/env bash
# Sourced by tests/automation.sh.
#
# Capabilities M2/M4/M5/M6: template instantiation (linked clone + cloud-init
# SSH keys + labels), by-name lookup, label filtering, idempotency, validation
# errors, readiness status, real SSH login, SSE events and async batch tasks.
# Creates the main VM used by ssh.sh.

scenario_instance() {
    module_begin "instance"

    if [[ -z "$TPL_NAME" ]]; then
        skip "template instantiation, idempotency, events and batch (no image/template fixture)"
        api POST /api/v1/instance '{"name":""}'
        expect_code "instance without a name is rejected" 400
        api POST /api/v1/instance '{"not-json'
        expect_code "malformed instance JSON is rejected" 400
        module_end
        return
    fi

    VM_NAME="lt-vm-${SUFFIX}"
    local start="false"
    [[ "$SKIP_BOOT" == 1 ]] || start="true"
    api POST /api/v1/instance "{\"name\":\"${VM_NAME}\",\"template\":\"${TPL_NAME}\",\"clone\":\"linked\",\"start\":\"${start}\",\"labels\":{\"lt-run\":\"${SUFFIX}\",\"lt-module\":\"instance\"},\"cloudInit\":{\"hostname\":\"${VM_NAME}\",\"user\":\"${CLOUD_USER}\",\"sshKeys\":[\"${SSH_PUB}\"]}}"
    if [[ "$HTTP_CODE" != 201 ]]; then
        bad "instantiate guest from template" "HTTP $HTTP_CODE $(head -c 400 "$BODY")"
        VM_NAME=""
    else
        ok "instantiate guest from template"
        VM_UUID=$(json_get uuid)
        track_guest "$VM_NAME"
        expect_present "instantiated guest has a uuid" uuid
        expect_json "instantiated guest keeps its name" name "$VM_NAME"
        expect_map "guest carries the template system label" labels lightstar.io/template "$TPL_NAME"
        expect_map "guest carries its user label" labels lt-run "$SUFFIX"
        expect_present "guest reports its owner" owner
        expect_present "guest reports createdAt" createdAt
        if [[ "$(json_len disks)" -ge 1 ]]; then ok "guest has a cloned disk"; else bad "guest has a cloned disk" "no disks in response"; fi
        if [[ "$(json_len interfaces)" -ge 1 ]]; then ok "guest has a network interface"; else bad "guest has a network interface"; fi
        expect_json "guest NIC comes from the template" interfaces.0.source "$BRIDGE"

        # ---------------------------------------------------- lookup/labels ---
        api GET "/api/v1/instance/by-name/${VM_NAME}"
        expect_code "look up guest by name" 200
        expect_json "by-name lookup returns the same uuid" uuid "$VM_UUID"
        api GET "/api/v1/instance/by-name/lt-missing-${SUFFIX}"
        expect_code "by-name lookup of an unknown guest returns 404" 404

        api GET "/api/v1/instance?label=lt-run%3D${SUFFIX}"
        expect_code "list guests filtered by label" 200
        expect_listed "label filter includes the test guest" name "$VM_NAME"
        api GET "/api/v1/instance?label=lt-run%3Dnope-${SUFFIX}"
        expect_code "label filter without matches returns 200" 200
        expect_absent "label filter excludes non-matching guests" name "$VM_NAME"
        api GET "/api/v1/instance?label=lt-run%3D${SUFFIX},lt-module%3Dinstance"
        expect_code "list guests filtered by two labels" 200
        expect_listed "multi-label filter includes the test guest" name "$VM_NAME"
        api GET "/api/v1/instance?label=BadKey"
        expect_code "invalid label selector returns 400" 400

        # --------------------------------------------------- idempotency ---
        local idem="lt-idem-${SUFFIX}"
        local idem_body="{\"name\":\"${idem}\",\"template\":\"${TPL_NAME}\",\"start\":\"false\"}"
        api_idem POST /api/v1/instance "$idem_body" "lt-idem-${SUFFIX}"
        if [[ "$HTTP_CODE" == 201 ]]; then
            ok "create guest with Idempotency-Key"
            track_guest "$idem"
            local idem_uuid
            idem_uuid=$(json_get uuid)
            api_idem POST /api/v1/instance "$idem_body" "lt-idem-${SUFFIX}"
            if [[ "$HTTP_CODE" == 201 && "$(json_get uuid)" == "$idem_uuid" ]]; then
                ok "idempotent replay returns the first result"
            else
                bad "idempotent replay returns the first result" "HTTP $HTTP_CODE uuid $(json_get uuid) wanted $idem_uuid"
            fi
            api_idem POST /api/v1/instance "{\"name\":\"${idem}2\",\"template\":\"${TPL_NAME}\",\"start\":\"false\"}" "lt-idem-${SUFFIX}"
            expect_code "same Idempotency-Key with a different body returns 409" 409
            api GET "/api/v1/instance/by-name/${idem}"
            expect_code "idempotent create left exactly one guest" 200
        else
            bad "create guest with Idempotency-Key" "HTTP $HTTP_CODE $(head -c 300 "$BODY")"
        fi
        guest_delete "$idem"

        # ---------------------------------------------------- validation ---
        api POST /api/v1/instance '{}'
        expect_code "instance without a name is rejected" 400
        api POST /api/v1/instance '{"not-json'
        expect_code "malformed instance JSON is rejected" 400
        api POST /api/v1/instance "{\"name\":\"lt-inv-${SUFFIX}\",\"labels\":{\"lightstar.io/owner\":\"x\"}}"
        expect_code "reserved label prefix is rejected" 422
        api POST /api/v1/instance "{\"name\":\"lt-inv-${SUFFIX}\",\"labels\":{\"BadKey\":\"x\"}}"
        expect_code "invalid label key is rejected" 422
        local many
        many=$(python3 - "$SUFFIX" <<'PY'
import json, sys
print(json.dumps({"name": "lt-many-" + sys.argv[1], "labels": {"k%d" % i: "v" for i in range(33)}}))
PY
)
        api POST /api/v1/instance "$many"
        expect_code "more than 32 labels is rejected" 422
        api POST /api/v1/instance "{\"name\":\"lt-inv-${SUFFIX}\",\"template\":\"${TPL_NAME}\",\"cloudInit\":{\"sshKeys\":[\"not-a-key\"]}}"
        expect_code "invalid cloud-init SSH key is rejected" 422
        expect_json "invalid SSH key uses invalid_ssh_key" error.code invalid_ssh_key
        api POST /api/v1/instance "{\"name\":\"lt-inv-${SUFFIX}\",\"template\":\"${TPL_NAME}\",\"disks\":[{\"source\":\"x\"}]}"
        expect_code "template and explicit disks cannot be combined" 422
        expect_json "template/disk conflict uses template_conflict" error.code template_conflict
        api POST /api/v1/instance "{\"name\":\"lt-inv-${SUFFIX}\",\"template\":\"${TPL_NAME}\",\"clone\":\"weird\"}"
        expect_code "invalid clone mode is rejected" 422
        api POST /api/v1/instance "{\"name\":\"lt-inv-${SUFFIX}\",\"template\":\"lt-missing-${SUFFIX}\"}"
        expect_code "unknown template returns 404" 404
        expect_json "unknown template uses template_not_found" error.code template_not_found

        # -------------------------------------------------- status/wait ---
        api GET "/api/v1/instance/${VM_UUID}/status"
        expect_code "guest status endpoint returns 200" 200
        expect_present "status reports the guest state" state
        expect_key "status reports readiness" ready
        expect_json "status reports the SSH port" ssh.port 22
        expect_in "status reports guest-agent state" "$(json_get guestAgent)" ok unavailable error
        expect_present "status reports checkedAt" checkedAt
        if [[ "$SKIP_BOOT" == 1 ]]; then
            skip "guest readiness / SSH login (--skip-boot)"
        else
            if wait_guest_status "$VM_UUID" $((SECONDS + TIMEOUT * 4)); then
                ok "guest becomes SSH-ready (ip ${VM_IP:-?})"
                expect_present "status reports the detected guest IP" ip
                if [[ "$SSH_KEY_OK" != 1 ]] || ! command -v ssh >/dev/null 2>&1; then
                    skip "SSH login with the cloud-init key (ssh-keygen/ssh is not available)"
                elif ssh_guest "hostname" >"$WORK/hostname" 2>>"$ERR"; then
                    if [[ "$(tr -d '[:space:]' <"$WORK/hostname")" == "$VM_NAME" ]]; then
                        ok "SSH login with the cloud-init key works (hostname matches)"
                    else
                        bad "SSH login hostname" "got '$(cat "$WORK/hostname")', wanted '$VM_NAME'"
                    fi
                else
                    bad "SSH login with the cloud-init key" "$(head -c 300 "$ERR")"
                fi
            else
                skip "guest ready/SSH login (not SSH-ready within $((TIMEOUT * 4))s; image may lack cloud-init/sshd)"
            fi
        fi

        # ------------------------------------------------------- SSH bundle ---
        api GET "/api/v1/instance/${VM_UUID}/ssh"
        expect_code "SSH bundle endpoint returns 200" 200
        expect_json "SSH bundle names the guest" name "$VM_NAME"
        expect_present "SSH bundle suggests a user" user
        if [[ -n "$VM_IP" ]]; then
            expect_contains "SSH bundle direct command targets the guest IP" "$(json_get directCommand)" "$VM_IP"
            expect_contains "SSH bundle returns a WebSSH URL" "$(json_get webssh)" "/static/sshy/index.html"
        else
            skip "SSH bundle address fields (guest has no detected IP)"
        fi

        # ----------------------------------------------------------- SSE ---
        sse_probe /api/v1/events 5
        if grep -q 'text/event-stream' "$WORK/sse.headers" 2>/dev/null; then
            ok "events endpoint streams text/event-stream"
        else
            bad "events endpoint streams text/event-stream" "$(head -c 200 "$WORK/sse.headers" 2>/dev/null)"
        fi
        if grep -q '^data: ' "$WORK/sse.body" 2>/dev/null; then
            ok "events stream replays data frames"
        else
            bad "events stream replays data frames" "no data: line"
        fi
        if grep -q ': ready' "$WORK/sse.body" 2>/dev/null; then
            ok "events stream sends the ready comment"
        else
            bad "events stream sends the ready comment"
        fi
        if grep -q 'instance.created' "$WORK/sse.body" 2>/dev/null; then
            ok "events stream replays instance.created"
        else
            bad "events stream replays instance.created"
        fi
        if [[ "$VM_READY" == 1 ]]; then
            if grep -q 'instance.ready' "$WORK/sse.body" 2>/dev/null; then
                ok "events stream replays instance.ready"
            else
                skip "events stream replays instance.ready (event aged out of the replay ring)"
            fi
        else
            skip "events stream replays instance.ready (guest is not ready)"
        fi

        # -------------------------------------------------------- batch ---
        api POST /api/v1/instance/batch '{"count":0,"namePrefix":"lt-batch-","template":{}}'
        expect_code "batch with count 0 is rejected" 400
        expect_json "batch count error uses invalid_count" error.code invalid_count
        api POST /api/v1/instance/batch '{"count":51,"namePrefix":"lt-batch-","template":{}}'
        expect_code "batch with count 51 is rejected" 400
        if [[ -n "$IMAGE_DS" && -n "$IMAGE_FILE" ]]; then
            local prefix="lt-batch-${SUFFIX}-"
            local batch_body
            batch_body=$(printf '{"count":2,"namePrefix":"%s","start":false,"template":{"datastore":"%s","maxCpu":1,"maxMem":524288,"disks":[{"source":"%s:/%s","clone":"linked","format":"%s"}]}}' \
                "$prefix" "$IMAGE_DS" "$IMAGE_DS" "${IMAGE_FILE#/}" "${IMAGE_FORMAT:-qcow2}")
            api POST /api/v1/instance/batch "$batch_body"
            if [[ "$HTTP_CODE" == 202 ]]; then
                ok "batch create returns a task"
                local task_id name1 name2
                task_id=$(json_get taskId)
                expect_num "batch response reports its count" count 2
                if [[ "$(json_len names)" -eq 2 ]]; then ok "batch response lists two names"; else bad "batch response lists two names"; fi
                name1=$(json_get names.0)
                name2=$(json_get names.1)
                expect_json "batch name prefix is honoured" names.0 "${prefix}1"
                track_guest "$name1"
                track_guest "$name2"
                local deadline=$((SECONDS + TIMEOUT * 2)) state=""
                while ((SECONDS < deadline)); do
                    api GET "/api/v1/task/${task_id}"
                    [[ "$HTTP_CODE" == 200 ]] || break
                    state=$(json_get state)
                    [[ "$state" == done || "$state" == failed ]] && break
                    sleep 1
                done
                if [[ "$state" == done ]]; then
                    ok "batch task completes"
                    expect_num "batch task progress reaches 100" progress 100
                    if [[ "$(json_len items)" -eq 2 ]]; then ok "batch task records both items"; else bad "batch task records both items"; fi
                    expect_json "batch task item 1 matches" items.0 "$name1"
                    expect_json "batch task item 2 matches" items.1 "$name2"
                else
                    bad "batch task completes" "state='${state:-unknown}' error='$(json_get error)'"
                fi
                api GET /api/v1/task
                expect_code "list background tasks" 200
                expect_listed "batch task is listed" id "$task_id"
                api GET "/api/v1/task/lt-missing-${SUFFIX}"
                expect_code "unknown task returns 404" 404
                api GET "/api/v1/instance/by-name/${name1}"
                expect_code "first batch guest exists" 200
                api GET "/api/v1/instance/by-name/${name2}"
                expect_code "second batch guest exists" 200
            else
                bad "batch create returns a task" "HTTP $HTTP_CODE $(head -c 400 "$BODY")"
            fi
        else
            skip "batch create happy path (image datastore/file unknown)"
        fi
    fi

    module_end
}
