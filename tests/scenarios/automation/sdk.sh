#!/usr/bin/env bash
# Sourced by tests/automation.sh.
#
# Capability check for the Python SDK in python/lightstar. It runs the same
# client a user would import against the same server and fixtures, so a change
# that breaks the SDK is caught by the automation run instead of by consumers.

scenario_sdk() {
    module_begin "sdk"

    if ! command -v python3 >/dev/null 2>&1; then
        skip "Python SDK checks (python3 is not available)"
        module_end
        return
    fi
    if [[ ! -f "$ROOT/python/lightstar/client.py" ]]; then
        skip "Python SDK checks (python/lightstar is missing)"
        module_end
        return
    fi

    local auth_args=() verify_args=()
    if [[ "$AUTH_MODE" == bearer ]]; then
        auth_args=(--token "$BEARER")
    else
        auth_args=(--user "$USER" --password "$PASSWORD")
    fi
    [[ "$INSECURE" == 1 ]] || verify_args=(--verify)

    local out
    if ! out=$(PYTHONPATH="$ROOT/python" python3 "$ROOT/tests/scenarios/automation/sdk_check.py" \
        --url "$URL" "${auth_args[@]}" ${verify_args[@]+"${verify_args[@]}"} \
        --image "${IMAGE_NAME:-}" --template "${TPL_NAME:-}" --guest "${VM_NAME:-}" 2>&1); then
        bad "Python SDK checks crashed" "$(head -c 300 <<<"$out")"
        module_end
        return
    fi

    local line label
    while IFS= read -r line; do
        case "$line" in
            PASS\ *) ok "${line#PASS }" ;;
            SKIP\ *) skip "${line#SKIP }" ;;
            FAIL\ *) label="${line#FAIL }"; bad "$label" ;;
        esac
    done <<<"$out"

    module_end
}
