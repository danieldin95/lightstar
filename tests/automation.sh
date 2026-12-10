#!/usr/bin/env bash
#
# LightStar automation feature suite.
#
# End-to-end checks for the /api/v1 automation surface described by
# docs/product-roadmap.md: health, API tokens and scopes, image/template
# catalogue, template instantiation with cloud-init and labels, readiness,
# events, tasks/batch, SSH access and port mappings, deploy-key secrets and
# project environments, environment facts (diagnostics, log index, drift and
# evidence bundles), plus the matching startctl passthrough. Features that are
# designed but not implemented yet are probed and reported as SKIP.
#
#   tests/automation.sh --url https://127.0.0.1:10010 --password secret
#   tests/automation.sh --token "$LIGHTSTAR_TOKEN" --skip-boot --report out/
#
# The suite only touches resources it creates itself: names are prefixed with
# "lt-" and carry a unique run suffix. Pre-existing catalogue entries and
# guests are never modified (images are only matched, not deleted, unless this
# run registered them).
set -uo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"

URL="${LIGHTSTAR_URL:-https://127.0.0.1:10010}"
USER="${LIGHTSTAR_USER:-admin}"
PASSWORD="${LIGHTSTAR_PASSWORD:-}"
BEARER="${LIGHTSTAR_TOKEN:-}"
INSECURE="${LIGHTSTAR_INSECURE:-1}"
TIMEOUT="${LIGHTSTAR_TIMEOUT:-60}"
STARTCTL="${LIGHTSTAR_STARTCTL:-$ROOT/build/startctl}"
TEST_IMAGE="${LIGHTSTAR_TEST_IMAGE:-}"
IMAGE_URL="${LIGHTSTAR_TEST_IMAGE_URL:-}"
GIT_URL="${LIGHTSTAR_TEST_GIT_URL:-}"
SECRET="${LIGHTSTAR_TEST_SECRET:-}"
BRIDGE="${LIGHTSTAR_TEST_BRIDGE:-virbr0}"
CLOUD_USER="${LIGHTSTAR_TEST_CLOUD_USER:-ubuntu}"
OS_FAMILY="${LIGHTSTAR_TEST_OS_FAMILY:-linux}"
SKIP_BOOT="${LIGHTSTAR_SKIP_BOOT:-0}"
VERIFY_CLONE="${LIGHTSTAR_VERIFY_CLONE:-0}"
REPORT=""
KEEP=0
VERBOSE=0
AUTH_MODE="cookie"

usage() {
    cat <<'EOF'
Usage: tests/automation.sh [options]

Options (flags win over the environment):
  --url URL            server base URL                (LIGHTSTAR_URL)
  --user NAME          login name                     (LIGHTSTAR_USER)
  --password PASS      login password                 (LIGHTSTAR_PASSWORD)
  --token TOKEN        pre-issued bearer token; skips session login
                                                      (LIGHTSTAR_TOKEN)
  --image DS:FILE      datastore image to register    (LIGHTSTAR_TEST_IMAGE)
  --image-url URL      remote image for the upload    (LIGHTSTAR_TEST_IMAGE_URL)
                       download check
  --git-url URL        public git repo for env tests  (LIGHTSTAR_TEST_GIT_URL)
  --secret NAME        existing deploy-key secret for the env happy path
                                                      (LIGHTSTAR_TEST_SECRET)
  --bridge NAME        template NIC bridge            (LIGHTSTAR_TEST_BRIDGE)
  --os-family NAME     template guest family          (LIGHTSTAR_TEST_OS_FAMILY)
  --timeout SECONDS    per-request / poll timeout     (LIGHTSTAR_TIMEOUT)
  --report DIR         write summary.txt + modules.txt
  --keep               keep created resources for inspection
  --verbose            verbose HTTP logging (secrets redacted)
  --insecure           skip TLS verification (default)
  --no-insecure        verify TLS certificates
  --skip-boot          skip checks that need a booted guest
  --verify-clone       ssh into the environment guest and verify the clone
  -h, --help           show this help

Environment only:
  LIGHTSTAR_STARTCTL        startctl binary (default build/startctl)
  LIGHTSTAR_TEST_CLOUD_USER cloud-init login user (default ubuntu)
  LIGHTSTAR_TEST_OS_FAMILY  guest family; "linux" selects virtio NICs (default linux)
  LIGHTSTAR_TEST_SECRET     same as --secret
  LIGHTSTAR_TEST_IMAGE_URL  same as --image-url
  LIGHTSTAR_SKIP_BOOT=1     same as --skip-boot
  LIGHTSTAR_VERIFY_CLONE=1  same as --verify-clone
  LIGHTSTAR_INSECURE=0      same as --no-insecure

Examples:
  tests/automation.sh --url https://127.0.0.1:10010 --password "$LIGHTSTAR_PASSWORD"
  LIGHTSTAR_TEST_IMAGE=datastore@01:base.qcow2 \
  LIGHTSTAR_TEST_GIT_URL=file:///srv/git/demo.git \
  LIGHTSTAR_VERIFY_CLONE=1 tests/automation.sh --report build/automation-report
EOF
}

while [[ $# -gt 0 ]]; do
    case "$1" in
        --url) URL="${2:?--url needs a value}"; shift 2 ;;
        --user) USER="${2:?--user needs a value}"; shift 2 ;;
        --password) PASSWORD="${2:?--password needs a value}"; shift 2 ;;
        --token) BEARER="${2:?--token needs a value}"; shift 2 ;;
        --image) TEST_IMAGE="${2:?--image needs a value}"; shift 2 ;;
        --image-url) IMAGE_URL="${2:?--image-url needs a value}"; shift 2 ;;
        --git-url) GIT_URL="${2:?--git-url needs a value}"; shift 2 ;;
        --secret) SECRET="${2:?--secret needs a value}"; shift 2 ;;
        --bridge) BRIDGE="${2:?--bridge needs a value}"; shift 2 ;;
        --os-family) OS_FAMILY="${2:?--os-family needs a value}"; shift 2 ;;
        --timeout) TIMEOUT="${2:?--timeout needs a value}"; shift 2 ;;
        --report) REPORT="${2:?--report needs a value}"; shift 2 ;;
        --keep) KEEP=1; shift ;;
        --verbose) VERBOSE=1; shift ;;
        --insecure) INSECURE=1; shift ;;
        --no-insecure) INSECURE=0; shift ;;
        --skip-boot) SKIP_BOOT=1; shift ;;
        --verify-clone) VERIFY_CLONE=1; shift ;;
        -h|--help) usage; exit 0 ;;
        *) echo "unknown argument: $1" >&2; usage >&2; exit 2 ;;
    esac
done

URL="${URL%/}"
if [[ ! "$TIMEOUT" =~ ^[1-9][0-9]*$ ]]; then
    printf 'timeout must be a positive integer\n' >&2
    exit 2
fi
[[ "$BEARER" != "" ]] && AUTH_MODE="bearer"

for tool in bash curl python3; do
    if ! command -v "$tool" >/dev/null 2>&1; then
        printf 'missing required tool: %s\n' "$tool" >&2
        exit 2
    fi
done

# ---------------------------------------------------------------- globals ---
WORK="$(mktemp -d)" || exit 1
COOKIE="$WORK/cookie"
BODY="$WORK/body"
ERR="$WORK/error"
PASS=0
FAIL=0
SKIP=0
MODULE_NAME=""
MOD_PASS=0
MOD_FAIL=0
MOD_SKIP=0
SUFFIX="$(date +%m%d%H%M%S)"
: >"$WORK/modules.txt"

# Resources created by this run (space separated names/ids; names are
# space-free). Nothing is deleted unless it was successfully created here.
GUESTS=""
TPL_NAMES=""
IMAGE_NAMES=""
PURGE_IMAGES=""
ENV_NAMES=""
SECRET_NAMES=""
TOKEN_IDS=""
PORTMAPS=""
GAP_LIST=""

# Fixtures exposed by modules to later ones.
IMAGE_NAME=""
IMAGE_DS=""
IMAGE_FILE=""
IMAGE_FORMAT=""
IMAGE_SHA=""
IMAGE_CREATED=0
TPL_NAME=""
VM_NAME=""
VM_UUID=""
VM_IP=""
VM_READY=0
ENV_NAME=""
SSH_PUB=""
SSH_KEY_OK=0

OK_COLOR=$'\033[32m'
BAD_COLOR=$'\033[31m'
SKIP_COLOR=$'\033[33m'
RESET_COLOR=$'\033[0m'

say() { printf '%s\n' "$*"; }

ok() {
    PASS=$((PASS + 1))
    printf '  %sPASS%s %s\n' "$OK_COLOR" "$RESET_COLOR" "$1"
}

bad() {
    FAIL=$((FAIL + 1))
    printf '  %sFAIL%s %s\n' "$BAD_COLOR" "$RESET_COLOR" "$1"
    [[ -n "${2:-}" ]] && printf '       %s\n' "$2"
    return 1
}

skip() {
    SKIP=$((SKIP + 1))
    printf '  %sSKIP%s %s\n' "$SKIP_COLOR" "$RESET_COLOR" "$1"
}

module_begin() {
    MODULE_NAME=$1
    MOD_PASS=$PASS
    MOD_FAIL=$FAIL
    MOD_SKIP=$SKIP
    say ""
    say "$MODULE_NAME"
}

module_end() {
    printf '%s pass=%d fail=%d skip=%d\n' "$MODULE_NAME" \
        "$((PASS - MOD_PASS))" "$((FAIL - MOD_FAIL))" "$((SKIP - MOD_SKIP))" >>"$WORK/modules.txt"
}

track_guest() { [[ -n "$1" ]] && GUESTS="$GUESTS $1"; }
track_template() { [[ -n "$1" ]] && TPL_NAMES="$TPL_NAMES $1"; }
track_image() { [[ -n "$1" ]] && IMAGE_NAMES="$IMAGE_NAMES $1"; }
track_purge_image() { [[ -n "$1" ]] && PURGE_IMAGES="$PURGE_IMAGES $1"; }
track_env() { [[ -n "$1" ]] && ENV_NAMES="$ENV_NAMES $1"; }
track_secret() { [[ -n "$1" ]] && SECRET_NAMES="$SECRET_NAMES $1"; }
track_token() { [[ -n "$1" ]] && TOKEN_IDS="$TOKEN_IDS $1"; }
track_portmap() { [[ -n "$1" ]] && PORTMAPS="$PORTMAPS $1"; }

# ------------------------------------------------------------------ HTTP ---

# verbose_log <method> <path> [request-body]
# Never prints token/secret responses or private material.
verbose_log() {
    [[ "$VERBOSE" == 1 ]] || return 0
    local method=$1 path=$2 data=${3:-} shown=""
    case "$path" in
        /api/v1/token*|/api/v1/secret*|/ui/login*) shown="[redacted]" ;;
        *) [[ -f "$BODY" ]] && shown=$(head -c 200 "$BODY" 2>/dev/null || true) ;;
    esac
    [[ -n "$data" ]] && shown="req=[redacted] resp=$shown"
    printf '       %s %s -> %s %s\n' "$method" "$path" "$HTTP_CODE" "$shown"
}

# _http <method> <path> [json] [cookie|bearer|none] [bearer-token] [extra-header]
_http() {
    local method=$1 path=$2 data=${3:-} mode=${4:-cookie} token=${5:-$BEARER} extra=${6:-}
    local args=(-sS --max-time "$TIMEOUT" -X "$method" -o "$BODY" -w '%{http_code} %{content_type}')
    [[ "$INSECURE" == 1 ]] && args+=(-k)
    case "$mode" in
        cookie) args+=(-b "$COOKIE" -c "$COOKIE") ;;
        bearer) args+=(-b "$COOKIE" -c "$COOKIE" -H "Authorization: Bearer $token") ;;
        none) ;;
        *) args+=(-b "$COOKIE" -c "$COOKIE") ;;
    esac
    [[ -n "$extra" ]] && args+=(-H "$extra")
    [[ -n "$data" ]] && args+=(-H 'Content-Type: application/json' -d "$data")
    : >"$BODY"
    local out
    if out=$(curl "${args[@]}" "${URL}${path}" 2>"$ERR"); then :; else out="000 "; fi
    HTTP_CODE=${out%% *}
    HTTP_CT=${out#* }
    verbose_log "$method" "$path" "$data"
    return 0
}

# api <method> <path> [json] [cookie|bearer|none]
api() {
    local method=$1 path=$2 data=${3:-} mode=${4:-$AUTH_MODE}
    _http "$method" "$path" "$data" "$mode"
}

# api_upload <path> <local-file> posts multipart/form-data (image upload).
api_upload() {
    local path=$1 file=$2
    local args=(-sS --max-time "$TIMEOUT" -o "$BODY" -w '%{http_code} %{content_type}')
    [[ "$INSECURE" == 1 ]] && args+=(-k)
    if [[ "$AUTH_MODE" == bearer && -n "$BEARER" ]]; then
        args+=(-H "Authorization: Bearer $BEARER")
    else
        args+=(-b "$COOKIE" -c "$COOKIE")
    fi
    args+=(-F "file=@${file}")
    : >"$BODY"
    local out
    if out=$(curl "${args[@]}" "${URL}${path}" 2>"$ERR"); then :; else out="000 "; fi
    HTTP_CODE=${out%% *}
    HTTP_CT=${out#* }
    verbose_log "POST" "$path" "[multipart ${file}]"
    return 0
}

# api_public is deliberately unauthenticated (no cookie jar, no bearer).
api_public() { _http "$1" "$2" "${3:-}" none; }

# api_token uses a specific bearer token but keeps the cookie jar; an invalid
# bearer must still be rejected (GetUser does not fall back to the cookie).
api_token() {
    local method=$1 token=$2 path=$3 data=${4:-}
    _http "$method" "$path" "$data" bearer "$token"
}

# api_idem adds an Idempotency-Key request header.
api_idem() {
    local method=$1 path=$2 data=$3 key=$4
    _http "$method" "$path" "$data" "$AUTH_MODE" "$BEARER" "Idempotency-Key: $key"
}

# form <path> <name=value>...
form() {
    local path=$1; shift
    local args=(-sS --max-time "$TIMEOUT" -o "$BODY" -w '%{http_code} %{content_type}' -b "$COOKIE" -c "$COOKIE")
    [[ "$INSECURE" == 1 ]] && args+=(-k)
    for pair in "$@"; do args+=(--data-urlencode "$pair"); done
    : >"$BODY"
    local out
    if out=$(curl "${args[@]}" "${URL}${path}" 2>"$ERR"); then :; else out="000 "; fi
    HTTP_CODE=${out%% *}
    HTTP_CT=${out#* }
    return 0
}

# asset_probe <path> sets ASSET_CODE/ASSET_SIZE (unauthenticated static file).
asset_probe() {
    local path=$1 args=(-sS --max-time "$TIMEOUT" -o /dev/null -w '%{http_code} %{size_download}')
    [[ "$INSECURE" == 1 ]] && args+=(-k)
    local out
    if out=$(curl "${args[@]}" "${URL}${path}" 2>/dev/null); then :; else out="000 0"; fi
    ASSET_CODE=${out%% *}
    ASSET_SIZE=${out##* }
}

# asset_probe_auth <path> is asset_probe for authenticated static files (the
# WebSSH assets under /static/sshy require a session or bearer token). It
# follows redirects, because /index.html redirects to the directory.
asset_probe_auth() {
    local path=$1 args=(-sS -L --max-time "$TIMEOUT" -o /dev/null -w '%{http_code} %{size_download}' -b "$COOKIE" -c "$COOKIE")
    [[ "$INSECURE" == 1 ]] && args+=(-k)
    [[ "$AUTH_MODE" == bearer && -n "$BEARER" ]] && args+=(-H "Authorization: Bearer $BEARER")
    local out
    if out=$(curl "${args[@]}" "${URL}${path}" 2>/dev/null); then :; else out="000 0"; fi
    ASSET_CODE=${out%% *}
    ASSET_SIZE=${out##* }
}

# sse_probe <path> <seconds> captures headers/body in $WORK/sse.*.
sse_probe() {
    local path=$1 seconds=$2
    local args=(-sS -N --max-time "$seconds" -D "$WORK/sse.headers" -o "$WORK/sse.body")
    [[ "$INSECURE" == 1 ]] && args+=(-k)
    if [[ "$AUTH_MODE" == bearer ]]; then
        args+=(-H "Authorization: Bearer $BEARER")
    else
        args+=(-b "$COOKIE")
    fi
    curl "${args[@]}" "${URL}${path}" >/dev/null 2>&1 || true
}

# --------------------------------------------------------------- assertions ---
json_get() {
    python3 - "$BODY" "$1" <<'PY'
import json, sys
try:
    data = json.load(open(sys.argv[1]))
except Exception:
    sys.exit(0)
for part in sys.argv[2].split('.'):
    if part == '':
        continue
    try:
        data = data[int(part)] if isinstance(data, list) else data[part]
    except Exception:
        sys.exit(0)
if isinstance(data, (dict, list, bool)) or data is None:
    print(json.dumps(data))
else:
    print(data)
PY
}

json_num() {
    python3 - "$BODY" "$1" <<'PY'
import json, sys
try:
    data = json.load(open(sys.argv[1]))
except Exception:
    sys.exit(0)
for part in sys.argv[2].split('.'):
    if part == '':
        continue
    try:
        data = data[int(part)] if isinstance(data, list) else data[part]
    except Exception:
        sys.exit(0)
if isinstance(data, (int, float)) and not isinstance(data, bool):
    print(data)
PY
}

json_len() {
    python3 - "$BODY" "$1" <<'PY'
import json, sys
try:
    data = json.load(open(sys.argv[1]))
except Exception:
    print(0)
    sys.exit(0)
for part in sys.argv[2].split('.'):
    if part == '':
        continue
    try:
        data = data[int(part)] if isinstance(data, list) else data[part]
    except Exception:
        print(0)
        sys.exit(0)
print(len(data) if isinstance(data, list) else 0)
PY
}

json_key_exists() {
    python3 - "$BODY" "$1" <<'PY'
import json, sys
try:
    data = json.load(open(sys.argv[1]))
except Exception:
    sys.exit(1)
for part in sys.argv[2].split('.'):
    if part == '':
        continue
    try:
        data = data[int(part)] if isinstance(data, list) else data[part]
    except Exception:
        sys.exit(1)
sys.exit(0)
PY
}

# find_item <field> <value> [out-field] searches the last body's items list.
find_item() {
    python3 - "$BODY" "$1" "$2" "${3:-}" <<'PY'
import json, sys
try:
    data = json.load(open(sys.argv[1]))
except Exception:
    sys.exit(2)
items = data.get("items") if isinstance(data, dict) else data
if not isinstance(items, list):
    sys.exit(2)
for item in items:
    if not isinstance(item, dict):
        continue
    if str(item.get(sys.argv[2])) == sys.argv[3]:
        if sys.argv[4]:
            value = item.get(sys.argv[4], "")
            print(json.dumps(value) if isinstance(value, (dict, list, bool)) else value)
        sys.exit(0)
sys.exit(1)
PY
}

list_has() { find_item "$1" "$2" "${3:-}" >/dev/null; }

# items_lack_field <field>: succeeds when no item in the last list has <field>.
items_lack_field() {
    python3 - "$BODY" "$1" <<'PY'
import json, sys
try:
    data = json.load(open(sys.argv[1]))
except Exception:
    sys.exit(2)
items = data.get("items") if isinstance(data, dict) else data
if not isinstance(items, list):
    sys.exit(2)
for item in items:
    if isinstance(item, dict) and sys.argv[2] in item:
        sys.exit(1)
sys.exit(0)
PY
}

expect_code() {
    local label=$1 expected=$2
    if [[ "$HTTP_CODE" == "$expected" ]]; then ok "$label"; else bad "$label" "HTTP $HTTP_CODE (wanted $expected) $(head -c 300 "$BODY")"; fi
}

# scope_denied is true when the last request was rejected because the bearer
# token lacks the scope the endpoint requires. Such checks SKIP instead of
# FAIL: the API behaved as designed, the run token is just less privileged.
scope_denied() {
    [[ "$HTTP_CODE" == 403 ]] && grep -q "scope required" "$BODY" 2>/dev/null
}

expect_json() {
    local label=$1 field=$2 expected=$3 actual
    actual=$(json_get "$field")
    if [[ "$actual" == "$expected" ]]; then ok "$label"; else bad "$label" "$field='${actual:-<missing>}' wanted '$expected'"; fi
}

expect_num() {
    local label=$1 field=$2 expected=$3 actual
    actual=$(json_num "$field")
    if [[ "$actual" == "$expected" ]]; then ok "$label"; else bad "$label" "$field='${actual:-<missing>}' wanted '$expected'"; fi
}

expect_number() {
    local label=$1 field=$2 actual
    actual=$(json_num "$field")
    if [[ "$actual" =~ ^[0-9]+([.][0-9]+)?$ ]]; then ok "$label"; else bad "$label" "$field is not numeric ('${actual:-<missing>}')"; fi
}

expect_num_between() {
    local label=$1 field=$2 low=$3 high=$4 actual
    actual=$(json_num "$field")
    if [[ "$actual" =~ ^[0-9]+$ ]] && ((actual >= low && actual <= high)); then
        ok "$label"
    else
        bad "$label" "$field='${actual:-<missing>}' outside $low..$high"
    fi
}

expect_present() {
    local label=$1 field=$2 actual
    actual=$(json_get "$field")
    if [[ -n "$actual" && "$actual" != "null" ]]; then ok "$label"; else bad "$label" "$field is empty or missing"; fi
}

expect_key() {
    local label=$1 field=$2
    if json_key_exists "$field"; then ok "$label"; else bad "$label" "$field is missing"; fi
}

expect_prefix() {
    local label=$1 value=$2 prefix=$3
    if [[ -n "$value" && "$value" == "$prefix"* ]]; then ok "$label"; else bad "$label" "value does not start with '$prefix'"; fi
}

expect_contains() {
    local label=$1 haystack=$2 needle=$3
    if [[ "$haystack" == *"$needle"* ]]; then ok "$label"; else bad "$label" "missing '$needle' in '${haystack:0:200}'"; fi
}

expect_body_contains() {
    local label=$1 needle=$2
    if grep -qF -- "$needle" "$BODY" 2>/dev/null; then ok "$label"; else bad "$label" "response does not contain '$needle'"; fi
}

expect_body_lacks() {
    local label=$1 needle=$2
    if grep -qF -- "$needle" "$BODY" 2>/dev/null; then bad "$label" "response unexpectedly contains '$needle'"; else ok "$label"; fi
}

expect_in() {
    local label=$1 value=$2; shift 2
    local allowed
    for allowed in "$@"; do
        if [[ "$value" == "$allowed" ]]; then ok "$label"; return 0; fi
    done
    bad "$label" "value '$value' not in: $*"
}

expect_listed() {
    local label=$1 field=$2 value=$3
    if list_has "$field" "$value"; then ok "$label"; else bad "$label" "$field '$value' not listed"; fi
}

expect_absent() {
    local label=$1 field=$2 value=$3
    if list_has "$field" "$value"; then bad "$label" "$field '$value' is unexpectedly listed"; else ok "$label"; fi
}

expect_items_lack() {
    local label=$1 field=$2 status
    items_lack_field "$field"
    status=$?
    case "$status" in
        0) ok "$label" ;;
        1) bad "$label" "items contain '$field'" ;;
        *) bad "$label" "response has no items list" ;;
    esac
}

# json_get_map is json_get for map keys that contain dots, for example
# labels["lightstar.io/template"].
json_get_map() {
    python3 - "$BODY" "$1" "$2" <<'PY'
import json, sys
try:
    data = json.load(open(sys.argv[1]))
except Exception:
    sys.exit(0)
for part in sys.argv[2].split('.'):
    if part == '':
        continue
    try:
        data = data[int(part)] if isinstance(data, list) else data[part]
    except Exception:
        sys.exit(0)
try:
    value = data[sys.argv[3]]
except Exception:
    sys.exit(0)
print(json.dumps(value) if isinstance(value, (dict, list, bool)) else value)
PY
}

expect_map() {
    local label=$1 path=$2 key=$3 expected=$4 actual
    actual=$(json_get_map "$path" "$key")
    if [[ "$actual" == "$expected" ]]; then ok "$label"; else bad "$label" "$key='${actual:-<missing>}' wanted '$expected'"; fi
}

expect_len() {
    local label=$1 value=$2 expected=$3
    if [[ "${#value}" -eq "$expected" ]]; then ok "$label"; else bad "$label" "length ${#value}, wanted $expected"; fi
}

# ------------------------------------------------------------------ polls ---
# wait_guest_status <uuid|name> <deadline-seconds> sets VM_IP/VM_READY.
wait_guest_status() {
    local guest=$1 deadline=$2
    VM_IP=""
    VM_READY=0
    while ((SECONDS < deadline)); do
        api GET "/api/v1/instance/${guest}/status"
        if [[ "$HTTP_CODE" == 200 ]]; then
            VM_IP=$(json_get ip)
            if [[ "$(json_get ready)" == "true" ]]; then
                VM_READY=1
                return 0
            fi
        fi
        sleep 2
    done
    return 1
}

# ssh_at <command> <host> [user]
ssh_at() {
    local cmd=$1 host=$2 login=${3:-$CLOUD_USER}
    local args=(-i "$WORK/id_ed25519" -o StrictHostKeyChecking=no
        -o UserKnownHostsFile=/dev/null -o ConnectTimeout=5
        -o BatchMode=yes -o LogLevel=ERROR)
    ssh "${args[@]}" "${login}@${host}" "$cmd"
}

# ssh_guest <command>: retried SSH against the main test guest. sshd can accept
# TCP before cloud-init has written the authorized keys, so retry with a short
# backoff instead of giving up after the first authentication failure.
ssh_guest() {
    local cmd=$1 attempt
    for attempt in 1 2 3 4 5 6 7 8; do
        if ssh_at "$cmd" "$VM_IP" "$CLOUD_USER" 2>>"$ERR"; then return 0; fi
        sleep 3
    done
    return 1
}

# cli <startctl args...>
cli() {
    local args=(--url "$URL" --user "$USER" --timeout "$TIMEOUT")
    [[ "$INSECURE" == 1 ]] || args+=(--verify)
    if [[ "$AUTH_MODE" == bearer && -n "$BEARER" ]]; then args+=(--token "$BEARER"); fi
    LIGHTSTAR_PASSWORD="$PASSWORD" "$STARTCTL" "${args[@]}" "$@"
}

# cli_json <startctl args...> captures JSON in BODY; returns startctl's status.
cli_json() { cli --json "$@" >"$BODY" 2>"$ERR"; }

cli_ok() {
    local label=$1; shift
    if cli_json "$@"; then ok "$label"; return 0; fi
    bad "$label" "$(head -c 400 "$ERR" 2>/dev/null)"
    return 1
}

# ---------------------------------------------------------------- cleanup ---
guest_delete() {
    local guest=$1
    [[ -n "$guest" ]] || return 0
    api PUT "/api/instance/${guest}/destroy" "" >/dev/null 2>&1 || true
    api DELETE "/api/instance/${guest}" "" >/dev/null 2>&1 || true
}

cleanup() {
    local rc=$?
    trap - EXIT INT TERM
    if [[ "$KEEP" == 1 ]]; then
        say ""
        say "keep: guests       ${GUESTS:-none}"
        say "keep: templates    ${TPL_NAMES:-none}"
        say "keep: images       ${IMAGE_NAMES:-none}"
        say "keep: uploads      ${PURGE_IMAGES:-none}"
        say "keep: environments ${ENV_NAMES:-none}"
        say "keep: secrets      ${SECRET_NAMES:-none}"
        say "keep: tokens       ${TOKEN_IDS:-none}"
        say "keep: portmaps     ${PORTMAPS:-none}"
        say "keep: work dir     $WORK"
        return "$rc"
    fi
    [[ -n "${WORK:-}" && -d "$WORK" ]] || return "$rc"
    local item uuid map_id
    # Reverse dependency order: port maps, environments (with their guests),
    # secrets, guests, templates, images, tokens.
    for item in $PORTMAPS; do
        uuid=${item%%:*}
        map_id=${item#*:}
        api DELETE "/api/v1/instance/${uuid}/portmap/${map_id}" "" >/dev/null 2>&1 || true
    done
    for item in $ENV_NAMES; do
        api DELETE "/api/v1/environment/${item}" "" >/dev/null 2>&1 || true
    done
    for item in $SECRET_NAMES; do
        api DELETE "/api/v1/secret/${item}?force=true" "" >/dev/null 2>&1 || true
    done
    for item in $GUESTS; do guest_delete "$item"; done
    for item in $TPL_NAMES; do
        api DELETE "/api/v1/template/${item}?force=true" "" >/dev/null 2>&1 || true
    done
    for item in $PURGE_IMAGES; do
        api DELETE "/api/v1/image/${item}?force=true&purge=true" "" >/dev/null 2>&1 || true
    done
    for item in $IMAGE_NAMES; do
        api DELETE "/api/v1/image/${item}?force=true" "" >/dev/null 2>&1 || true
    done
    for item in $TOKEN_IDS; do
        api DELETE "/api/v1/token/${item}" "" >/dev/null 2>&1 || true
    done
    rm -rf "$WORK"
    return "$rc"
}
trap cleanup EXIT

# ----------------------------------------------------------------- report ---
write_report() {
    [[ -n "$REPORT" ]] || return 0
    if ! mkdir -p "$REPORT" 2>/dev/null; then
        printf 'cannot create report directory %s\n' "$REPORT" >&2
        return 1
    fi
    {
        printf 'url=%s\n' "$URL"
        printf 'user=%s\n' "$USER"
        printf 'image=%s\n' "${TEST_IMAGE:-<first-catalog-image>}"
        printf 'imageName=%s\n' "${IMAGE_NAME:-}"
        printf 'git=%s\n' "${GIT_URL:-<none>}"
        printf 'bridge=%s\n' "$BRIDGE"
        printf 'osFamily=%s\n' "$OS_FAMILY"
        printf 'cloudUser=%s\n' "$CLOUD_USER"
        printf 'startctl=%s\n' "$STARTCTL"
        printf 'skipBoot=%s\n' "$SKIP_BOOT"
        printf 'verifyClone=%s\n' "$VERIFY_CLONE"
        printf 'template=%s\n' "${TPL_NAME:-}"
        printf 'guest=%s\n' "${VM_NAME:-}"
        printf 'guestIp=%s\n' "${VM_IP:-}"
        printf 'environment=%s\n' "${ENV_NAME:-}"
        printf 'passed=%d\n' "$PASS"
        printf 'failed=%d\n' "$FAIL"
        printf 'skipped=%d\n' "$SKIP"
        printf 'modules:\n'
        sed 's/^/  /' "$WORK/modules.txt" 2>/dev/null
        printf 'designGaps:\n'
        if [[ -n "$GAP_LIST" ]]; then
            printf '%s\n' "$GAP_LIST" | tr ',' '\n' | sed 's/^/  - /'
        else
            printf '  (none)\n'
        fi
    } >"$REPORT/summary.txt"
    cp "$WORK/modules.txt" "$REPORT/modules.txt" 2>/dev/null || true
    say "report: $REPORT/summary.txt"
}

# -------------------------------------------------------------- preflight ---
say "LightStar automation suite"
say "  url    $URL"
say "  user   $USER"
say "  image  ${TEST_IMAGE:-<first catalog image>}"
say "  git    ${GIT_URL:-<skipped>}"
say "  bridge $BRIDGE"
say "  family $OS_FAMILY"

if [[ "$AUTH_MODE" == bearer ]]; then
    say "  auth   bearer token (session login skipped)"
else
    if [[ -z "$PASSWORD" ]]; then
        printf 'password required: set LIGHTSTAR_PASSWORD/--password or pass --token\n' >&2
        exit 2
    fi
    form /ui/login "name=$USER" "password=$PASSWORD"
    api GET /api/v1/template cookie
    if [[ "$HTTP_CODE" != 200 ]]; then
        printf 'login failed for %s at %s: HTTP %s %s\n' "$USER" "$URL" "$HTTP_CODE" "$(head -c 200 "$BODY")" >&2
        exit 2
    fi
    say "  auth   session cookie"
fi

# A throwaway ed25519 key for cloud-init/SSH checks; absent ssh-keygen makes
# boot-dependent SSH checks SKIP instead of FAIL.
if command -v ssh-keygen >/dev/null 2>&1; then
    if ssh-keygen -q -t ed25519 -N '' -f "$WORK/id_ed25519" >/dev/null 2>&1; then
        SSH_KEY_OK=1
        SSH_PUB="$(cat "$WORK/id_ed25519.pub")"
    fi
fi
if [[ -z "$SSH_PUB" ]]; then
    SSH_PUB="ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIGtest ci@test"
fi

# ---------------------------------------------------------------- modules ---
source "$ROOT/tests/scenarios/automation/health.sh"
source "$ROOT/tests/scenarios/automation/catalog.sh"
source "$ROOT/tests/scenarios/automation/token.sh"
source "$ROOT/tests/scenarios/automation/instance.sh"
source "$ROOT/tests/scenarios/automation/ssh.sh"
source "$ROOT/tests/scenarios/automation/environment.sh"
source "$ROOT/tests/scenarios/automation/diagnostics.sh"
source "$ROOT/tests/scenarios/automation/upload.sh"
source "$ROOT/tests/scenarios/automation/cli.sh"
source "$ROOT/tests/scenarios/automation/sdk.sh"
source "$ROOT/tests/scenarios/automation/gaps.sh"

scenario_health
scenario_catalog
scenario_upload
scenario_token
scenario_instance
scenario_ssh
scenario_environment
scenario_diagnostics
scenario_cli
scenario_sdk
scenario_gaps

# ---------------------------------------------------------------- summary ---
say ""
say "summary: $PASS passed, $FAIL failed, $SKIP skipped"
write_report
[[ "$FAIL" -eq 0 ]]
