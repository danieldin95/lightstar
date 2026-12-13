#!/usr/bin/env bash
#
# End-to-end scenario test for LightStar.
#
# It checks the web assets and authentication with curl, then drives
# Dashboard operations through startctl and verifies the resulting state.
#
#   tests/scenario.sh --url https://10.0.0.5:10010 --password secret
#
# Environment (flags win):
#   LIGHTSTAR_URL       https://127.0.0.1:10010
#   LIGHTSTAR_USER      admin
#   LIGHTSTAR_PASSWORD  2c814f8fd
#   LIGHTSTAR_STORE     datastore@01     datastore used for the guest disk
#   LIGHTSTAR_INSECURE  1                skip TLS verification
#   LIGHTSTAR_STARTCTL  build/startctl   CLI binary
#   LIGHTSTAR_TEST_SERVICE_CONTAINER    optional LightStar container for restart checks
#
set -uo pipefail

URL="${LIGHTSTAR_URL:-https://127.0.0.1:10010}"
USER="${LIGHTSTAR_USER:-admin}"
PASSWORD="${LIGHTSTAR_PASSWORD:-2c814f8fd}"
STORE="${LIGHTSTAR_STORE:-datastore@01}"
INSECURE="${LIGHTSTAR_INSECURE:-1}"
KEEP=0
VERBOSE=0
TIMEOUT=60
REPORT=""
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
STARTCTL="${LIGHTSTAR_STARTCTL:-$ROOT/build/startctl}"
LIBVIRT_CONTAINER="${LIGHTSTAR_TEST_LIBVIRT_CONTAINER:-}"
LIBVIRT_URI="${LIGHTSTAR_TEST_LIBVIRT_URI:-}"
BRIDGE_TEST_CONTAINER="${LIGHTSTAR_TEST_BRIDGE_CONTAINER:-}"
SERVICE_CONTAINER="${LIGHTSTAR_TEST_SERVICE_CONTAINER:-}"

SUFFIX="$(date +%m%d%H%M%S)"
VM_NAME="lt-vm-${SUFFIX}"
NET_NAME="lt-net-${SUFFIX}"
BRIDGE_NAME="ltbr${SUFFIX: -6}"
AUTOSTART_BRIDGE="ltat${SUFFIX: -6}"
NODE_BRIDGE="ltnb${SUFFIX: -6}"
NODE_MEMBER="ltnm${SUFFIX: -6}"
NODE_VLAN_PARENT="ltvp${SUFFIX: -6}"
NODE_VLAN_ID=100
NODE_VLAN_MEMBER="${NODE_VLAN_PARENT}.${NODE_VLAN_ID}"
ISO_NAME="lt-${SUFFIX}.iso"
TEMPLATE_NAME="lt-${SUFFIX}.raw"
STORE_ALIAS=""

usage() {
    sed -n '3,17p' "$0" | sed 's/^# \{0,1\}//'
}

while [[ $# -gt 0 ]]; do
    case "$1" in
        --url) URL="${2:?}"; shift 2 ;;
        --user) USER="${2:?}"; shift 2 ;;
        --password) PASSWORD="${2:?}"; shift 2 ;;
        --store) STORE="${2:?}"; shift 2 ;;
        --timeout) TIMEOUT="${2:?}"; shift 2 ;;
        --report) REPORT="${2:?}"; shift 2 ;;
        --insecure) INSECURE=1; shift ;;
        --no-insecure) INSECURE=0; shift ;;
        --keep) KEEP=1; shift ;;
        --verbose) VERBOSE=1; shift ;;
        -h|--help) usage; exit 0 ;;
        *) echo "unknown argument: $1" >&2; usage >&2; exit 2 ;;
    esac
done

URL="${URL%/}"
if [[ ! "$TIMEOUT" =~ ^[1-9][0-9]*$ ]]; then
    printf 'timeout must be a positive integer\n' >&2
    exit 2
fi
if [[ ! -x "$STARTCTL" ]]; then
    printf 'startctl was not found at %s. Run make startctl or set LIGHTSTAR_STARTCTL.\n' "$STARTCTL" >&2
    exit 2
fi
WORK="$(mktemp -d)" || exit 1
COOKIE="$WORK/cookie"
BODY="$WORK/body"
PASS=0
FAIL=0
SKIP=0
CREATED_VM=""
CREATED_NET=""
CREATED_STORE=""
SNAPSHOT=""
UPLOADED=0
TEMPLATE_UPLOADED=0
NODE_BRIDGE_CREATED=0
NODE_MEMBER_CREATED=0
NODE_VLAN_CREATED=0
NODE_GUEST_CREATED=0
AUTOSTART_BRIDGE_CREATED=0

cleanup_node_bridge() {
    if [[ "$NODE_GUEST_CREATED" == 1 ]]; then
        cli guest remove "$NODE_BRIDGE" >/dev/null 2>&1
    fi
    if [[ "$NODE_VLAN_CREATED" == 1 ]]; then
        docker exec "$BRIDGE_TEST_CONTAINER" ip link delete dev "$NODE_VLAN_MEMBER" type vlan >/dev/null 2>&1
        docker exec "$BRIDGE_TEST_CONTAINER" ip link delete dev "$NODE_VLAN_PARENT" >/dev/null 2>&1
    fi
    if [[ "$NODE_MEMBER_CREATED" == 1 ]]; then
        docker exec "$BRIDGE_TEST_CONTAINER" ip link delete dev "$NODE_MEMBER" >/dev/null 2>&1
    fi
    if [[ "$NODE_BRIDGE_CREATED" == 1 ]]; then
        cli bridge remove "$NODE_BRIDGE" >/dev/null 2>&1 ||
            docker exec "$BRIDGE_TEST_CONTAINER" ip link delete dev "$NODE_BRIDGE" >/dev/null 2>&1
    fi
}

cleanup_autostart() {
    [[ "$AUTOSTART_BRIDGE_CREATED" == 1 ]] || return
    cli bridge remove "$AUTOSTART_BRIDGE" >/dev/null 2>&1 ||
        docker exec "$BRIDGE_TEST_CONTAINER" ip link delete dev "$AUTOSTART_BRIDGE" >/dev/null 2>&1
    AUTOSTART_BRIDGE_CREATED=0
}

cleanup() {
    local rc=$?
    cleanup_autostart
    cleanup_node_bridge
    if [[ $KEEP -eq 1 ]]; then
        echo "keep: guest ${CREATED_VM:-none}, network ${CREATED_NET:-none}, datastore ${CREATED_STORE:-none}"
        rm -rf "$WORK"
        return $rc
    fi
    [[ -n "$CREATED_VM" ]] && {
        api PUT "/api/instance/${CREATED_VM}/destroy" >/dev/null 2>&1
        if [[ -n "$SNAPSHOT" ]]; then
            api DELETE "/api/instance/${CREATED_VM}/snapshot/$SNAPSHOT" >/dev/null 2>&1
        fi
        api DELETE "/api/instance/${CREATED_VM}" >/dev/null 2>&1
        [[ "$HTTP_CODE" != 200 ]] || CREATED_VM=""
    }
    [[ -n "$CREATED_NET" ]] && api DELETE "/api/network/${CREATED_NET}" >/dev/null 2>&1
    if [[ -n "$CREATED_STORE" && -z "$CREATED_VM" ]]; then
        for file in "$ISO_NAME" "$TEMPLATE_NAME"; do
            api DELETE "/api/datastore/${CREATED_STORE}/volume/$file" >/dev/null 2>&1
        done
        api PUT "/api/datastore/${CREATED_STORE}/clean" >/dev/null 2>&1
    fi
    rm -rf "$WORK"
    return $rc
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

# ---------------------------------------------------------------- helpers ---

say() { printf '%s\n' "$*"; }

ok() {
    PASS=$((PASS + 1))
    printf '  \033[32mPASS\033[0m %s\n' "$1"
}

bad() {
    FAIL=$((FAIL + 1))
    printf '  \033[31mFAIL\033[0m %s\n' "$1"
    [[ -n "${2:-}" ]] && printf '       %s\n' "$2"
    return 1
}

skip() {
    SKIP=$((SKIP + 1))
    printf '  \033[33mSKIP\033[0m %s\n' "$1"
}

# api <method> <path> [json]
# Sets HTTP_CODE and BODY (file with the response).
api() {
    local method=$1 path=$2 data=${3:-}
    local args=(-sS --max-time "$TIMEOUT" -X "$method" -o "$BODY" -w '%{http_code}' -b "$COOKIE" -c "$COOKIE")
    [[ "$INSECURE" == 1 ]] && args+=(-k)
    [[ -n "$data" ]] && args+=(-H 'Content-Type: application/json' -d "$data")
    HTTP_CODE=$(curl "${args[@]}" "${URL}${path}")
    [[ "$VERBOSE" == 1 ]] && printf '       %s %s -> %s %s\n' "$method" "$path" "$HTTP_CODE" "$(head -c 200 "$BODY")"
    return 0
}

# form <path> <name=value>...
form() {
    local path=$1; shift
    local args=(-sS --max-time "$TIMEOUT" -o "$BODY" -w '%{http_code}' -b "$COOKIE" -c "$COOKIE")
    [[ "$INSECURE" == 1 ]] && args+=(-k)
    for pair in "$@"; do
        args+=(--data-urlencode "$pair")
    done
    HTTP_CODE=$(curl "${args[@]}" "${URL}${path}")
    return 0
}

# get <dotted.path> - read from the last response, prints empty when missing.
get() {
    python3 - "$BODY" "$1" <<'PY'
import json, sys
try:
    data = json.load(open(sys.argv[1]))
except Exception:
    sys.exit(0)
for part in sys.argv[2].split('.'):
    if not part:
        continue
    try:
        if isinstance(data, list):
            data = data[int(part)]
        else:
            data = data[part]
    except Exception:
        sys.exit(0)
if isinstance(data, (dict, list)):
    print(json.dumps(data))
else:
    print(data)
PY
}

cli() {
    local args=(--url "$URL" --user "$USER" --timeout "$TIMEOUT")
    [[ "$INSECURE" == 1 ]] || args+=(--verify)
    LIGHTSTAR_PASSWORD="$PASSWORD" "$STARTCTL" "${args[@]}" "$@"
}

cli_check() {
    local label=$1
    shift
    if cli --json "$@" >"$BODY" 2>"$WORK/error"; then
        ok "$label"
        return 0
    fi
    bad "$label" "$(head -c 400 "$WORK/error")"
    return 1
}

expect() {
    local field=$1 expected=$2
    local actual
    actual=$(get "$field")
    if [[ "$actual" == "$expected" ]]; then
        ok "$field is $expected"
    else
        bad "$field is '${actual:-missing}', expected '$expected'"
    fi
}

find_item() {
    python3 - "$BODY" "$1" "$2" "${3:-}" <<'PYTHON'
import json, sys
try:
    with open(sys.argv[1]) as response:
        data = json.load(response)
    items = data["items"] if isinstance(data, dict) else data
    if not isinstance(items, list):
        raise ValueError("expected a list of items")
    for item in items:
        if item.get(sys.argv[2]) == sys.argv[3]:
            if sys.argv[4]:
                print(item[sys.argv[4]])
            sys.exit(0)
except (OSError, ValueError, KeyError, AttributeError) as exc:
    print(exc, file=sys.stderr)
    sys.exit(2)
sys.exit(1)
PYTHON
}

expect_item() {
    local field=$1 value=$2
    if find_item "$field" "$value"; then
        ok "$field $value is listed"
    else
        bad "$field $value is missing"
    fi
}

expect_absent() {
    local field=$1 value=$2
    find_item "$field" "$value"
    case $? in
        1) ok "$field $value is absent" ;;
        *) bad "could not confirm $field $value is absent" ;;
    esac
}

expect_state() {
    local state=$1 deadline=$((SECONDS + TIMEOUT)) actual
    while ((SECONDS < deadline)); do
        if cli --json guest show "$CREATED_VM" >"$BODY"; then
            actual=$(get state)
            if [[ "$actual" == "$state" ]]; then
                ok "guest state is $state"
                return 0
            fi
        fi
        sleep 1
    done
    bad "guest state is ${actual:-unknown}, expected $state"
    return 1
}

# -------------------------------------------------------------- scenarios ---

source "$ROOT/tests/scenarios/access.sh"
source "$ROOT/tests/scenarios/libvirt.sh"
source "$ROOT/tests/scenarios/dashboard.sh"
source "$ROOT/tests/scenarios/bridge.sh"
source "$ROOT/tests/scenarios/datastore.sh"
source "$ROOT/tests/scenarios/network.sh"
source "$ROOT/tests/scenarios/guest.sh"
source "$ROOT/tests/scenarios/autostart.sh"

# -------------------------------------------------------------------- run ---

say "LightStar scenario test"
say "  url    $URL"
say "  store  $STORE"
say "  names  $VM_NAME / $NET_NAME / $BRIDGE_NAME"
say ""

if libvirt_enabled; then
    if ! libvirt_cmd uri; then
        bad "cannot connect to the configured test hypervisor"
        exit 1
    fi
fi

scenario_ui
scenario_auth
if scenario_login; then
    scenario_dashboard
    scenario_node_bridge
    scenario_datastore
    scenario_network
    scenario_instance
    if [[ -z "$CREATED_VM" ]]; then
        scenario_remove_resources
    fi
else
    bad "login failed, the remaining scenarios are skipped"
fi

say ""
say "summary: $PASS passed, $FAIL failed, $SKIP skipped"
if [[ -n "$REPORT" ]]; then
    mkdir -p "$REPORT"
    printf 'url=%s\nstore=%s\nguest=%s\nnetwork=%s\npassed=%d\nfailed=%d\nskipped=%d\n' \
        "$URL" "$STORE" "$VM_NAME" "$NET_NAME" "$PASS" "$FAIL" "$SKIP" > "$REPORT/summary.txt"
    say "report: $REPORT/summary.txt"
fi
[[ $FAIL -eq 0 ]]
