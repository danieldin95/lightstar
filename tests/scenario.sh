#!/usr/bin/env bash
#
# End-to-end scenario test for LightStar.
#
# It drives the REST API the same way the web UI does: log in, look at the
# hypervisor, create a datastore, upload an ISO into it, define a network,
# create a guest, attach a disk, an interface on that network and the ISO,
# start the guest, stop it and remove everything again. Every step is
# asserted, every resource it creates is removed on the way out (also when a
# check fails).
#
#   tests/scenario.sh --url https://10.0.0.5:10010 --password secret
#
# Environment (flags win):
#   LIGHTSTAR_URL       https://127.0.0.1:10010
#   LIGHTSTAR_USER      admin
#   LIGHTSTAR_PASSWORD  2c814f8fd
#   LIGHTSTAR_STORE     datastore@01     datastore used for the guest disk
#   LIGHTSTAR_INSECURE  1                pass -k to curl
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

SUFFIX="$(date +%m%d%H%M%S)"
VM_NAME="lt-vm-${SUFFIX}"
NET_NAME="lt-net-${SUFFIX}"
BRIDGE_NAME="ltbr${SUFFIX: -6}"
ISO_NAME="lt-${SUFFIX}.iso"
STORE_ALIAS=""
STORE_UUID=""
NET_UUID=""

usage() {
    sed -n '3,20p' "$0" | sed 's/^# \{0,1\}//'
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

WORK="$(mktemp -d)"
COOKIE="$WORK/cookie"
BODY="$WORK/body"
PASS=0
FAIL=0
SKIP=0
CREATED_VM=""
CREATED_NET=""
CREATED_STORE=""

cleanup() {
    local rc=$?
    if [[ $KEEP -eq 1 ]]; then
        echo "keep: guest ${CREATED_VM:-none}, network ${CREATED_NET:-none}, datastore ${CREATED_STORE:-none}"
        rm -rf "$WORK"
        return $rc
    fi
    [[ -n "$CREATED_VM" ]] && {
        api PUT "/api/instance/${CREATED_VM}/destroy" >/dev/null 2>&1
        api DELETE "/api/instance/${CREATED_VM}" >/dev/null 2>&1
    }
    [[ -n "$CREATED_NET" ]] && api DELETE "/api/network/${CREATED_NET}" >/dev/null 2>&1
    # The uploaded ISO lives in the datastore directory, which removing the
    # datastore deletes as well.
    [[ -n "$CREATED_STORE" ]] && api DELETE "/api/datastore/${CREATED_STORE}" >/dev/null 2>&1
    rm -rf "$WORK"
    return $rc
}
trap cleanup EXIT INT TERM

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
}

skip() {
    SKIP=$((SKIP + 1))
    printf '  \033[33mSKIP\033[0m %s\n' "$1"
}

# api <method> <path> [json]
# Sets HTTP_CODE and BODY (file with the response).
api() {
    local method=$1 path=$2 data=${3:-}
    local args=(-s -X "$method" -o "$BODY" -w '%{http_code}' -b "$COOKIE" -c "$COOKIE")
    [[ "$INSECURE" == 1 ]] && args+=(-k)
    [[ -n "$data" ]] && args+=(-H 'Content-Type: application/json' -d "$data")
    HTTP_CODE=$(curl "${args[@]}" "${URL}${path}")
    [[ "$VERBOSE" == 1 ]] && printf '       %s %s -> %s %s\n' "$method" "$path" "$HTTP_CODE" "$(head -c 200 "$BODY")"
    return 0
}

# form <path> <name=value>...
form() {
    local path=$1; shift
    local args=(-s -o "$BODY" -w '%{http_code}' -b "$COOKIE" -c "$COOKIE")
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

# count <dotted.path> - number of elements of a list.
count() {
    python3 - "$BODY" "$1" <<'PY'
import json, sys
try:
    data = json.load(open(sys.argv[1]))
except Exception:
    print(0); sys.exit(0)
for part in sys.argv[2].split('.'):
    if not part:
        continue
    try:
        data = data[int(part)] if isinstance(data, list) else data[part]
    except Exception:
        print(0); sys.exit(0)
print(len(data) if isinstance(data, list) else 0)
PY
}

# wait_for <seconds> <description> <command...>
wait_for() {
    local deadline=$((SECONDS + $1)) what=$2; shift 2
    while ((SECONDS < deadline)); do
        if "$@" >/dev/null 2>&1; then
            return 0
        fi
        sleep 1
    done
    return 1
}

instance_state() {
    api GET "/api/instance/${CREATED_VM}?format=schema"
    get state
}

instance_exists() {
    api GET /api/instance
    python3 - "$BODY" "$VM_NAME" <<'PY'
import json, sys
try:
    items = json.load(open(sys.argv[1])).get("items", [])
except Exception:
    sys.exit(1)
sys.exit(0 if any(i.get("name") == sys.argv[2] for i in items) else 1)
PY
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

scenario_datastore() {
    say "datastore: create, list, remove"
    api GET /api/datastore
    local alias=""
    for i in 04 05 06 07 08 09; do
        if ! python3 - "$BODY" "datastore@$i" <<'PY'
import json, sys
items = json.load(open(sys.argv[1])).get("items", [])
sys.exit(0 if any(i.get("name") == sys.argv[2] for i in items) else 1)
PY
        then
            alias="datastore@$i"
            break
        fi
    done
    if [[ -z "$alias" ]]; then
        skip "no free datastore alias (04..09)"
        return 0
    fi
    api POST /api/datastore "{\"name\":\"$alias\",\"type\":\"dir\"}"
    if [[ "$HTTP_CODE" != 200 ]]; then
        bad "POST /api/datastore $alias" "$HTTP_CODE $(head -c 200 "$BODY")"
        return 0
    fi
    ok "POST /api/datastore $alias -> 200"
    api GET /api/datastore
    if python3 - "$BODY" "$alias" <<'PY'
import json, sys
items = json.load(open(sys.argv[1])).get("items", [])
print("", end="")
sys.exit(0 if any(i.get("name") == sys.argv[2] for i in items) else 1)
PY
    then
        ok "$alias shows up in the list"
        CREATED_STORE=$(python3 - "$BODY" "$alias" <<'PY'
import json, sys
for i in json.load(open(sys.argv[1])).get("items", []):
    if i.get("name") == sys.argv[2]:
        print(i.get("uuid", ""))
        break
PY
)
        STORE_ALIAS="$alias"
        STORE_UUID="$CREATED_STORE"
    else
        bad "$alias is missing from the list"
    fi
}


scenario_iso() {
    say "iso: upload into the datastore, list"
    if [[ -z "$STORE_UUID" ]]; then
        skip "no scratch datastore, the upload needs one"
        return 0
    fi
    local file="$WORK/$ISO_NAME"
    head -c 65536 /dev/zero > "$file"
    local args=(-s -o "$BODY" -w '%{http_code}' -b "$COOKIE" -c "$COOKIE")
    [[ "$INSECURE" == 1 ]] && args+=(-k)
    args+=(-F "file=@${file};filename=${ISO_NAME}")
    HTTP_CODE=$(curl "${args[@]}" "${URL}/api/upload/${STORE_UUID}")
    if [[ "$HTTP_CODE" == 200 ]]; then
        ok "POST /api/upload $ISO_NAME -> 200"
    else
        bad "POST /api/upload $ISO_NAME" "$HTTP_CODE $(head -c 200 "$BODY")"
        return 0
    fi
    api GET "/api/iso?datastore=${STORE_ALIAS}"
    if python3 - "$BODY" "$ISO_NAME" <<'PY'
import json, sys
items = json.load(open(sys.argv[1]))
sys.exit(0 if any(i.get("name") == sys.argv[2] for i in items) else 1)
PY
    then
        ok "$ISO_NAME is listed for $STORE_ALIAS"
    else
        bad "$ISO_NAME is missing from /api/iso?datastore=$STORE_ALIAS"
    fi
}

scenario_network() {
    say "network: create (nat), list, remove"
    api POST /api/network "{\"name\":\"$NET_NAME\",\"bridge\":\"$BRIDGE_NAME\",\"mode\":\"nat\",\"address\":\"10.77.0.1\",\"prefix\":\"24\"}"
    if [[ "$HTTP_CODE" != 200 ]]; then
        bad "POST /api/network $NET_NAME" "$HTTP_CODE $(head -c 200 "$BODY")"
        return 0
    fi
    ok "POST /api/network $NET_NAME -> 200"
    api GET /api/network
    if python3 - "$BODY" "$NET_NAME" <<'PY'
import json, sys
items = json.load(open(sys.argv[1])).get("items", [])
sys.exit(0 if any(i.get("name") == sys.argv[2] for i in items) else 1)
PY
    then
        ok "$NET_NAME shows up in the list"
        CREATED_NET=$(python3 - "$BODY" "$NET_NAME" <<'PY'
import json, sys
for i in json.load(open(sys.argv[1])).get("items", []):
    if i.get("name") == sys.argv[2]:
        print(i.get("uuid", ""))
        break
PY
)
        NET_UUID="$CREATED_NET"
    else
        bad "$NET_NAME is missing from the list"
    fi
}

scenario_instance() {
    say "guest: create, start, stop, remove"
    local payload store="$STORE"
    [[ -n "$STORE_ALIAS" ]] && store="$STORE_ALIAS"
    payload=$(printf '{"name":"%s","family":"linux","datastore":"%s","cpuMode":"host-passthrough","maxCpu":1,"maxMem":524288,"disks":[{"size":"1","sizeUnit":"GiB"}]}' \
        "$VM_NAME" "$store")
    api POST /api/instance "$payload"
    if [[ "$HTTP_CODE" != 200 ]]; then
        bad "POST /api/instance $VM_NAME" "$HTTP_CODE $(head -c 300 "$BODY")"
        return 0
    fi
    CREATED_VM=$(get uuid)
    ok "POST /api/instance $VM_NAME -> 200"

    if wait_for "$TIMEOUT" "guest listed" instance_exists; then
        ok "the guest shows up in the list"
    else
        bad "the guest never showed up in the list"
        return 0
    fi

    # attach a second disk
    api POST "/api/instance/${CREATED_VM}/disk" \
        '{"bus":"virtio","size":"1","sizeUnit":"GiB","seq":"2"}'
    [[ "$HTTP_CODE" == 200 ]] && ok "attach a disk -> 200" \
        || bad "attach a disk" "$HTTP_CODE $(head -c 200 "$BODY")"
    api GET "/api/instance/${CREATED_VM}/disk"
    local disks
    disks=$(count items)
    if [[ "$disks" -ge 2 ]]; then
        ok "the guest reports $disks disks"
    else
        bad "the guest reports $disks disks, want at least 2"
    fi

    # attach an interface on the network created above
    api POST "/api/instance/${CREATED_VM}/interface" \
        "{\"source\":\"$BRIDGE_NAME\",\"model\":\"virtio\",\"seq\":\"1\"}"
    [[ "$HTTP_CODE" == 200 ]] && ok "attach an interface on $BRIDGE_NAME -> 200" \
        || bad "attach an interface on $BRIDGE_NAME" "$HTTP_CODE $(head -c 200 "$BODY")"
    api GET "/api/instance/${CREATED_VM}/interface"
    local nics
    nics=$(count items)
    if [[ "$nics" -ge 1 ]]; then
        ok "the guest reports $nics interface(s)"
    else
        bad "the guest reports $nics interfaces, want at least 1"
    fi

    # attach the uploaded iso as a cdrom
    if [[ -n "$STORE_UUID" ]]; then
        api POST "/api/instance/${CREATED_VM}/disk" \
            "{\"source\":\"${STORE_ALIAS}:/${ISO_NAME}\",\"seq\":\"1\"}"
        [[ "$HTTP_CODE" == 200 ]] && ok "attach $ISO_NAME as a cdrom -> 200" \
            || bad "attach $ISO_NAME" "$HTTP_CODE $(head -c 200 "$BODY")"
        api GET "/api/instance/${CREATED_VM}/disk"
        disks=$(count items)
        [[ "$disks" -ge 3 ]] && ok "the cdrom shows up among the disks" \
            || bad "the guest reports $disks disks after the cdrom"
    else
        skip "no uploaded iso to attach"
    fi

    api PUT "/api/instance/${CREATED_VM}/start"
    if [[ "$HTTP_CODE" == 200 ]]; then
        ok "PUT start -> 200"
    else
        bad "PUT start -> $HTTP_CODE $(head -c 200 "$BODY")"
        return 0
    fi
    local state="" deadline=$((SECONDS + TIMEOUT))
    while ((SECONDS < deadline)); do
        state=$(instance_state)
        [[ "$state" == "running" ]] && break
        sleep 1
    done
    [[ "$state" == "running" ]] && ok "state is running" || bad "state is $state, want running"

    api PUT "/api/instance/${CREATED_VM}/destroy"
    [[ "$HTTP_CODE" == 200 ]] && ok "PUT destroy -> 200" || bad "PUT destroy -> $HTTP_CODE $(head -c 200 "$BODY")"
    state=""
    deadline=$((SECONDS + TIMEOUT))
    while ((SECONDS < deadline)); do
        state=$(instance_state)
        [[ "$state" == "shutoff" ]] && break
        sleep 1
    done
    [[ "$state" == "shutoff" ]] && ok "state is shutoff" || bad "state is $state, want shutoff"

    api DELETE "/api/instance/${CREATED_VM}"
    if [[ "$HTTP_CODE" == 200 ]]; then
        ok "DELETE /api/instance -> 200"
        CREATED_VM=""
    else
        bad "DELETE /api/instance -> $HTTP_CODE $(head -c 200 "$BODY")"
    fi
    api GET /api/instance
    if python3 - "$BODY" "$VM_NAME" <<'PY'
import json, sys
items = json.load(open(sys.argv[1])).get("items", [])
sys.exit(0 if any(i.get("name") == sys.argv[2] for i in items) else 1)
PY
    then
        bad "$VM_NAME still shows up after the delete"
    else
        ok "the guest is gone"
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
    scenario_datastore
    scenario_iso
    scenario_network
    scenario_instance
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
