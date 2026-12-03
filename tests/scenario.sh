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
#   LIGHTSTAR_TEST_HOST                 optional configured zone for proxy checks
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
ZONE_HOST="${LIGHTSTAR_TEST_HOST:-}"

SUFFIX="$(date +%m%d%H%M%S)"
VM_NAME="lt-vm-${SUFFIX}"
NET_NAME="lt-net-${SUFFIX}"
BRIDGE_NAME="ltbr${SUFFIX: -6}"
ISO_NAME="lt-${SUFFIX}.iso"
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

cleanup() {
    local rc=$?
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
    }
    [[ -n "$CREATED_NET" ]] && api DELETE "/api/network/${CREATED_NET}" >/dev/null 2>&1
    [[ -n "$CREATED_STORE" ]] && api PUT "/api/datastore/${CREATED_STORE}/clean" >/dev/null 2>&1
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

scenario_ui() {
    say "ui: the web assets are served"
    api GET /ui/login
    [[ "$HTTP_CODE" == 200 ]] && ok "GET /ui/login -> 200" || bad "GET /ui/login" "$HTTP_CODE"
    api GET /static/css/main.css
    [[ "$HTTP_CODE" == 200 ]] && ok "GET /static/css/main.css -> 200" || bad "GET /static/css/main.css" "$HTTP_CODE"
}

scenario_auth() {
    say "auth: the API is closed before login"
    rm -f "$COOKIE"
    api GET /api/instance
    [[ "$HTTP_CODE" == 401 ]] && ok "GET /api/instance -> 401" || bad "GET /api/instance without a session" "$HTTP_CODE"
}

scenario_login() {
    say "login: a session can be opened"
    form /ui/login "name=$USER" "password=$PASSWORD"
    local login_code=$HTTP_CODE
    # A rejected login still answers 200 with the login page, so the session
    # is only proven by an authenticated call.
    api GET /api/hyper
    local name
    name=$(get hyper.name)
    if [[ "$HTTP_CODE" == 200 && -n "$name" ]]; then
        ok "login as $USER succeeded (POST /ui/login -> $login_code)"
        ok "GET /api/hyper -> 200 ($name)"
    else
        bad "login as $USER failed" "POST /ui/login -> $login_code, GET /api/hyper -> $HTTP_CODE"
        return 1
    fi
    api GET /api/instance
    [[ "$HTTP_CODE" == 200 ]] && ok "GET /api/instance -> 200" || bad "GET /api/instance" "$HTTP_CODE"
}

scenario_dashboard() {
    say "dashboard: resource counts, topology and history"
    if cli_check "hypervisor details" hyper; then
        [[ -n "$(get hyper.name)" ]] && ok "hypervisor has an address" || bad "hypervisor address missing"
    fi
    if cli_check "dashboard resource counts" hyper stats; then
        [[ -n "$(get instance.total)" ]] && ok "instance total is present" || bad "instance total missing"
    fi
    cli_check "guest capacity statistics" guest stats
    if cli_check "configured zones" zone && [[ -n "$ZONE_HOST" ]]; then
        expect_item name "$ZONE_HOST"
        if cli_check "list guests through $ZONE_HOST" --host "$ZONE_HOST" guest list; then
            [[ "$(get items)" == "["* ]] && ok "zone guest list is valid JSON" || bad "zone guest list is missing items"
        fi
    fi
    cli_check "host bridges" bridge list
    cli_check "all DHCP leases" network leases
    cli_check "operation history" history
    if cli history --csv >"$WORK/history.csv" && head -n 1 "$WORK/history.csv" | grep -qx 'User,Date,Client,Message,URL'; then
        ok "history CSV header"
    else
        bad "history CSV export"
    fi
}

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
}

scenario_network() {
    say "network: create NAT and DHCP, then change its state"
    cli_check "create $NET_NAME" network create "$NET_NAME" --bridge "$BRIDGE_NAME" \
        --mode nat --address 10.77.0.1 --dhcp-range 10.77.0.10,10.77.0.50 || return
    CREATED_NET="$NET_NAME"
    if cli_check "list networks" network list; then
        local uuid
        uuid=$(find_item name "$NET_NAME" uuid)
        if [[ -n "$uuid" ]]; then
            CREATED_NET="$uuid"
            ok "$NET_NAME is listed"
        else
            bad "$NET_NAME is missing"
        fi
    fi
    cli_check "disable network autostart" network autostart "$CREATED_NET" false
    if cli_check "show network configuration" network show "$CREATED_NET"; then
        expect autostart False
        expect bridge "$BRIDGE_NAME"
        expect range.0.start 10.77.0.10
        expect range.0.end 10.77.0.50
    fi
    if cli_check "dump network XML" network xml "$CREATED_NET"; then
        grep -q '<network' "$BODY" && ok "network XML" || bad "network XML missing"
    fi
    cli_check "stop network" network stop "$CREATED_NET"
    cli_check "start network" network start "$CREATED_NET"
    cli_check "list this network's DHCP leases" network leases "$CREATED_NET"
    if cli_check "read active network state" network show "$CREATED_NET"; then
        expect state active
    fi
}

scenario_instance() {
    say "guest: configure devices, snapshot and exercise power states"
    local store="${STORE_ALIAS:-$STORE}" disk="" mac="" cdrom=""
    cli_check "create $VM_NAME" guest create "$VM_NAME" --datastore "$store" || return
    CREATED_VM=$(get uuid)
    if [[ -z "$CREATED_VM" ]]; then
        CREATED_VM="$VM_NAME"
        bad "guest creation did not return a UUID"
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

# -------------------------------------------------------------------- run ---

say "LightStar scenario test"
say "  url    $URL"
say "  store  $STORE"
say "  names  $VM_NAME / $NET_NAME / $BRIDGE_NAME"
say ""

scenario_ui
scenario_auth
if scenario_login; then
    scenario_dashboard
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
