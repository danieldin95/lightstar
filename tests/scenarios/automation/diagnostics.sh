#!/usr/bin/env bash
# Sourced by tests/automation.sh.
#
# Environment facts for the AI control loop: diagnostics verdict, log index,
# persistent/live drift and diagnostic evidence bundles (snapshot + transcript
# + domain XML + facts). Requires the guest fixture from instance.sh.

scenario_diagnostics() {
    module_begin "diagnostics and evidence"

    if [[ -z "$VM_NAME" ]]; then
        skip "diagnostics, logs, diff and bundles (no guest fixture)"
        module_end
        return
    fi
    local target="${VM_UUID:-$VM_NAME}"

    # ---------------------------------------------------------- diagnostics ---
    api GET "/api/v1/instance/${target}/diagnostics"
    expect_code "guest diagnostics" 200
    expect_key "diagnostics reports a classifier" classifier
    expect_key "diagnostics reports an error class" errorClass
    expect_key "diagnostics says whether the fault is environment-side" envSide
    expect_key "diagnostics suggests an action" suggestedAction
    expect_present "diagnostics reports capturedAt" capturedAt
    if [[ "$(json_get envSide)" == "true" ]]; then
        expect_present "environment-side verdict suggests an action" suggestedAction
    fi

    # ----------------------------------------------------------------- logs ---
    api GET "/api/v1/instance/${target}/logs"
    expect_code "log index" 200
    expect_key "log index lists items" items
    if [[ "$(json_len items)" -ge 1 ]]; then
        expect_present "log index carries a sha256" items.0.sha256
        expect_present "log index carries a URL" items.0.url
        expect_number "log index carries a size" items.0.size
        api GET "/api/v1/instance/${target}/logs/console"
        expect_code "download the console transcript" 200
        if [[ -s "$BODY" ]]; then
            ok "console transcript has content"
        else
            skip "console transcript is still empty"
        fi
    else
        skip "console digest (the guest has no written console log yet)"
    fi

    # ----------------------------------------------------------------- diff ---
    api GET "/api/v1/instance/${target}/diff"
    expect_code "guest drift" 200
    expect_key "drift reports equality" equal
    expect_key "drift reports changes" changes
    expect_key "drift reports checks" checks
    expect_json "drift names the guest" instance "$VM_NAME"

    # --------------------------------------------------------------- bundle ---
    api POST "/api/v1/instance/${target}/bundle?reason=automation"
    local bundle_id=""
    if [[ "$HTTP_CODE" == 201 ]]; then
        ok "capture a diagnostic bundle"
        bundle_id=$(json_get id)
        expect_present "bundle has an id" id
        expect_present "bundle reports createdAt" createdAt
        expect_key "bundle lists entries" entries
        expect_present "bundle carries diagnostics evidence" entries.0.sha256
    else
        bad "capture a diagnostic bundle" "HTTP $HTTP_CODE $(head -c 300 "$BODY")"
    fi

    if [[ -n "$bundle_id" ]]; then
        api GET "/api/v1/bundle/${bundle_id}"
        expect_code "read the bundle manifest" 200
        expect_json "manifest keeps the bundle id" id "$bundle_id"

        api GET "/api/v1/bundle/${bundle_id}/entries/diagnostics.json"
        expect_code "download the diagnostics entry" 200
        expect_body_contains "diagnostics entry carries the classifier" "classifier"

        api GET "/api/v1/instance/${target}/bundle"
        expect_code "list bundles of the guest" 200
        expect_listed "guest bundle list includes the capture" id "$bundle_id"

        api DELETE "/api/v1/bundle/${bundle_id}"
        expect_code "retire the captured bundle" 200
    fi

    # The M7 name remains available for scripts.
    api POST "/api/v1/instance/${target}/forensics"
    if [[ "$HTTP_CODE" == 201 ]]; then
        ok "forensics alias captures a bundle"
        local forensics_id
        forensics_id=$(json_get id)
        [[ -n "$forensics_id" ]] && api DELETE "/api/v1/bundle/${forensics_id}" >/dev/null
    else
        bad "forensics alias captures a bundle" "HTTP $HTTP_CODE $(head -c 300 "$BODY")"
    fi

    # ------------------------------------------------- environment wrapper ---
    if [[ -n "$ENV_NAME" ]]; then
        api GET "/api/v1/environment/${ENV_NAME}/diagnostics"
        expect_code "environment diagnostics" 200
        expect_json "environment diagnostics names the environment" environment "$ENV_NAME"
        api GET "/api/v1/environment/${ENV_NAME}/diff"
        expect_code "environment drift" 200
        expect_json "environment drift names the environment" environment "$ENV_NAME"
    else
        skip "environment diagnostics (no environment fixture)"
    fi

    module_end
}
