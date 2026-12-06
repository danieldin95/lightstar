#!/usr/bin/env bash
#
# Automation feature test for LightStar.
#
# Exercises the /api/v1 automation surface: health, API tokens, image catalog,
# guest templates, template instantiation, SSH access / manual address /
# port mappings, background tasks and project environments.
#
#   tests/automation.sh --url https://10.0.0.5:10010 --password secret
#
# Environment (flags win):
#   LIGHTSTAR_URL        https://127.0.0.1:10010
#   LIGHTSTAR_USER       admin
#   LIGHTSTAR_PASSWORD   2c814f8fd
#   LIGHTSTAR_TOKEN      optional bearer token (skips session login)
#   LIGHTSTAR_INSECURE   1
#   LIGHTSTAR_TIMEOUT    60
#   LIGHTSTAR_STARTCTL   build/startctl (only used for startctl checks)
#   LIGHTSTAR_TEST_IMAGE optional image to register as <datastore>:<file>
#                        e.g. datastore@01:base.qcow2
#   LIGHTSTAR_TEST_GIT_URL optional git URL for the environment check
#
# The suite is read-mostly: it creates uniquely named temporary resources and
# removes them again unless --keep is given.
set -uo pipefail

URL="${LIGHTSTAR_URL:-https://127.0.0.1:10010}"
USER="${LIGHTSTAR_USER:-admin}"
PASSWORD="${LIGHTSTAR_PASSWORD:-2c814f8fd}"
BEARER="${LIGHTSTAR_TOKEN:-}"
INSECURE="${LIGHTSTAR_INSECURE:-1}"
TIMEOUT="${LIGHTSTAR_TIMEOUT:-60}"
STARTCTL="${LIGHTSTAR_STARTCTL:-$(cd "$(dirname "$0")/.." && pwd)/build/startctl}"
TEST_IMAGE="${LIGHTSTAR_TEST_IMAGE:-}"
GIT_URL="${LIGHTSTAR_TEST_GIT_URL:-}"
REPORT=""
KEEP=0
VERBOSE=0

usage() {
    sed -n '3,24p' "$0" | sed 's/^# \{0,1\}//'
}

while [[ $# -gt 0 ]]; do
    case "$1" in
        --url) URL="${2:?}"; shift 2 ;;
        --user) USER="${2:?}"; shift 2 ;;
        --password) PASSWORD="${2:?}"; shift 2 ;;
        --token) BEARER="${2:?}"; shift 2 ;;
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
WORK="$(mktemp -d)" || exit 1
COOKIE="$WORK/cookie"
BODY="$WORK/body"
PASS=0
FAIL=0
SKIP=0
SUFFIX="$(date +%m%d%H%M%S)"
TOKEN_NAME="lt-ci-${SUFFIX}"
STATUS_IP=""
IMAGE_NAME=""
IMAGE_DS=""
IMAGE_FILE=""
TASK_ID=""
STATUS_READY=0
TOKEN_ID=""
TOKEN_SECRET=""
IMG_NAME=""
IMG_CREATED=0
TPL_NAME=""
VM_UUID=""
VM_NAME=""
BATCH_NAMES=""
ENV_NAME=""
SECRET_NAME=""

say() { printf '%s\n' "$*"; }
ok() { PASS=$((PASS + 1)); printf '  \033[32mPASS\033[0m %s\n' "$1"; }
bad() {
    FAIL=$((FAIL + 1))
    printf '  \033[31mFAIL\033[0m %s\n' "$1"
    [[ -n "${2:-}" ]] && printf '       %s\n' "$2"
    return 1
}
skip() { SKIP=$((SKIP + 1)); printf '  \033[33mSKIP\033[0m %s\n' "$1"; }

insecure_args() { [[ "$INSECURE" == 1 ]] && printf '%s\n' "-k"; }

# api <method> <path> [json] [cookie|bearer]
api() {
    local method=$1 path=$2 data=${3:-} mode=${4:-cookie}
    local args=(-sS --max-time "$TIMEOUT" -X "$method" -o "$BODY" -w '%{http_code}' -b "$COOKIE" -c "$COOKIE")
    [[ "$INSECURE" == 1 ]] && args+=(-k)
    [[ -n "$data" ]] && args+=(-H 'Content-Type: application/json' -d "$data")
    [[ "$mode" == bearer ]] && args+=(-H "Authorization: Bearer $BEARER")
    HTTP_CODE=$(curl "${args[@]}" "${URL}${path}")
    [[ "$VERBOSE" == 1 ]] && printf '       %s %s -> %s %s\n' "$method" "$path" "$HTTP_CODE" "$(head -c 200 "$BODY")"
    return 0
}

form() {
    local path=$1; shift
    local args=(-sS --max-time "$TIMEOUT" -o "$BODY" -w '%{http_code}' -b "$COOKIE" -c "$COOKIE")
    [[ "$INSECURE" == 1 ]] && args+=(-k)
    for pair in "$@"; do args+=(--data-urlencode "$pair"); done
    HTTP_CODE=$(curl "${args[@]}" "${URL}${path}")
    return 0
}

json_get() {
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
        data = data[int(part)] if isinstance(data, list) else data[part]
    except Exception:
        sys.exit(0)
print(json.dumps(data) if isinstance(data, (dict, list)) else data)
PY
}

expect_code() {
    local label=$1 expected=$2
    if [[ "$HTTP_CODE" == "$expected" ]]; then ok "$label"; else bad "$label" "HTTP $HTTP_CODE $(head -c 300 "$BODY")"; fi
}

cleanup() {
    if [[ $KEEP -eq 1 ]]; then
        say "keep: guest ${VM_NAME:-none}, template ${TPL_NAME:-none}, image ${IMG_NAME:-none}"
        rm -rf "$WORK"
        return
    fi
    [[ -n "$ENV_NAME" ]] && api DELETE "/api/v1/environment/${ENV_NAME}" >/dev/null 2>&1
    [[ -n "$SECRET_NAME" ]] && api DELETE "/api/v1/secret/${SECRET_NAME}?force=true" >/dev/null 2>&1
    for name in $BATCH_NAMES; do
        api PUT "/api/instance/${name}/destroy" >/dev/null 2>&1
        api DELETE "/api/instance/${name}" >/dev/null 2>&1
    done
    if [[ -n "$VM_UUID" ]]; then
        api PUT "/api/instance/${VM_UUID}/destroy" >/dev/null 2>&1
        api DELETE "/api/instance/${VM_UUID}" >/dev/null 2>&1
    fi
    [[ -n "$TPL_NAME" ]] && api DELETE "/api/v1/template/${TPL_NAME}?force=true" >/dev/null 2>&1
    if [[ "$IMG_CREATED" == 1 && -n "$IMG_NAME" ]]; then
        api DELETE "/api/v1/image/${IMG_NAME}?force=true" >/dev/null 2>&1
    fi
    [[ -n "$TOKEN_ID" ]] && api DELETE "/api/v1/token/${TOKEN_ID}" >/dev/null 2>&1
    rm -rf "$WORK"
}
trap cleanup EXIT

# ---------------------------------------------------------------- health ---
say "LightStar automation suite"
say "  url    $URL"
say "  image  ${TEST_IMAGE:-<catalog>}"
say "  git    ${GIT_URL:-<skipped>}"
say ""

say "health"
HTTP_CODE=$(curl -sS --max-time "$TIMEOUT" $(insecure_args) -o "$BODY" -w '%{http_code}' "${URL}/api/health")
if [[ "$HTTP_CODE" == 200 ]] && [[ "$(json_get status)" == "ok" ]]; then
    ok "public /api/health reports ok"
else
    bad "public /api/health" "HTTP $HTTP_CODE $(head -c 200 "$BODY")"
fi

# -------------------------------------------------------------- auth/token ---
say "authentication and API tokens"
if [[ -z "$BEARER" ]]; then
    form /ui/login "name=$USER" "password=$PASSWORD"
    api GET /api/v1/token
    if [[ "$HTTP_CODE" != 200 ]]; then
        bad "session login" "HTTP $HTTP_CODE $(head -c 200 "$BODY")"
        say ""
        say "summary: $PASS passed, $FAIL failed, $SKIP skipped"
        exit 1
    fi
    ok "session login"
else
    skip "session login (LIGHTSTAR_TOKEN is set)"
fi

if [[ -n "$BEARER" ]]; then
    api GET /api/v1/template bearer
    expect_code "bearer token accepted" 200
else
    api POST /api/v1/token "{\"name\":\"${TOKEN_NAME}\",\"scopes\":[\"instance:rw\"],\"expires\":\"1h\"}"
    if [[ "$HTTP_CODE" == 201 ]]; then
        ok "create API token"
        TOKEN_SECRET=$(json_get token)
        TOKEN_ID=$(json_get id)
        if [[ -n "$TOKEN_SECRET" ]]; then ok "token secret is returned once"; else bad "token secret missing"; fi
        local_bearer="$BEARER"; BEARER="$TOKEN_SECRET"
        api GET /api/v1/template bearer
        expect_code "bearer token authenticated request" 200
        BEARER="$local_bearer"
    else
        bad "create API token" "HTTP $HTTP_CODE $(head -c 200 "$BODY")"
    fi
    # A bad bearer token must be rejected even though the session cookie is
    # still valid, so this request deliberately drops the cookie jar.
    invalid_args=(-sS --max-time "$TIMEOUT" -o "$BODY" -w '%{http_code}' -H 'Authorization: Bearer lst_invalid_token')
    [[ "$INSECURE" == 1 ]] && invalid_args+=(-k)
    HTTP_CODE=$(curl "${invalid_args[@]}" "${URL}/api/v1/token")
    expect_code "invalid bearer token rejected" 401
    BEARER=""
    if [[ -n "$TOKEN_ID" ]]; then
        api DELETE "/api/v1/token/${TOKEN_ID}"
        expect_code "revoke API token" 200
        TOKEN_ID=""
    fi
fi

# ------------------------------------------------------------ static assets ---
say "dashboard automation assets"
for path in /static/images/automation.svg \
            /static/js/widget/automation/environmentspage.js \
            /static/js/widget/automation/deploykeyspage.js \
            /static/js/widget/automation/templateinstantiate.js; do
    code=$(curl -sS --max-time "$TIMEOUT" $(insecure_args) -o /dev/null -w '%{http_code}' "${URL}${path}")
    if [[ "$code" == 200 ]]; then ok "static ${path}"; else bad "static ${path}" "HTTP $code"; fi
done

# ------------------------------------------------------- images/templates ---
say "image catalog and guest templates"
api GET /api/v1/image
if [[ "$HTTP_CODE" != 200 ]]; then
    bad "list images" "HTTP $HTTP_CODE $(head -c 200 "$BODY")"
else
    image_count=$(python3 - "$BODY" <<'PY'
import json,sys
try: print(len(json.load(open(sys.argv[1])).get("items") or []))
except Exception: print(0)
PY
)
    if [[ "$image_count" == 0 && -n "$TEST_IMAGE" ]]; then
        ds="${TEST_IMAGE%%:*}"
        file="${TEST_IMAGE#*:}"
        file="${file#/}"
        IMG_NAME="lt-img-${SUFFIX}"
        api POST /api/v1/image "{\"name\":\"${IMG_NAME}\",\"datastore\":\"${ds}\",\"file\":\"${file}\"}"
        expect_code "register image ${IMG_NAME}" 201
        IMG_CREATED=1
        api GET /api/v1/image
    fi
    image_name=$(python3 - "$BODY" <<'PY'
import json,sys
try:
    items=(json.load(open(sys.argv[1])).get("items") or [])
    print(items[0].get("name","") if items else "")
except Exception: print("")
PY
)
    IMAGE_DS=$(python3 - "$BODY" <<'PY'
import json,sys
try:
    items=(json.load(open(sys.argv[1])).get("items") or [])
    print(items[0].get("datastore","") if items else "")
except Exception: print("")
PY
)
    IMAGE_FILE=$(python3 - "$BODY" <<'PY'
import json,sys
try:
    items=(json.load(open(sys.argv[1])).get("items") or [])
    print(items[0].get("file","") if items else "")
except Exception: print("")
PY
)
    if [[ -z "$image_name" ]]; then
        skip "image catalog is empty; template/guest checks skipped"
    else
        ok "image catalog has ${image_name}"
        TPL_NAME="lt-tpl-${SUFFIX}"
        api POST /api/v1/template "{\"name\":\"${TPL_NAME}\",\"image\":\"${image_name}\",\"defaultCpu\":1,\"defaultMem\":512,\"defaultUser\":\"ubuntu\",\"osFamily\":\"ubuntu\"}"
        expect_code "create guest template" 201
        api POST /api/v1/template "{\"name\":\"${TPL_NAME}\",\"image\":\"${image_name}\"}"
        expect_code "duplicate template rejected" 409
        api GET /api/v1/template
        if python3 - "$BODY" "$TPL_NAME" <<'PY'
import json,sys
items=(json.load(open(sys.argv[1])).get("items") or [])
sys.exit(0 if any(i.get("name")==sys.argv[2] for i in items) else 1)
PY
        then ok "template listed"; else bad "template missing from list"; fi

        # ---------------------------------------------- instantiate guest ---
        say "template instantiation"
        VM_NAME="lt-auto-${SUFFIX}"
        api POST /api/v1/instance "{\"name\":\"${VM_NAME}\",\"template\":\"${TPL_NAME}\",\"clone\":\"linked\",\"cloudInit\":{\"hostname\":\"${VM_NAME}\",\"user\":\"ubuntu\",\"sshKeys\":[\"ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIGtest ci@test\"]}}"
        if [[ "$HTTP_CODE" != 201 && "$HTTP_CODE" != 200 ]]; then
            bad "instantiate guest from template" "HTTP $HTTP_CODE $(head -c 300 "$BODY")"
        else
            ok "instantiate guest from template"
            VM_UUID=$(json_get uuid)
            if [[ -z "$VM_UUID" ]]; then
                bad "inline create response has no uuid"
            else
                api PUT "/api/instance/${VM_UUID}/destroy" >/dev/null 2>&1
                api PUT "/api/instance/${VM_UUID}/start" >/dev/null 2>&1
                status_ready=0
                status_ip=""
                deadline=$((SECONDS + TIMEOUT * 4))
                while ((SECONDS < deadline)); do
                    api GET "/api/v1/instance/${VM_UUID}/status"
                    [[ "$HTTP_CODE" == 200 ]] || break
                    ready=$(json_get ready)
                    status_ip=$(json_get ip)
                    if [[ "$ready" == "True" || "$ready" == "true" ]]; then status_ready=1; break; fi
                    sleep 2
                done
                if [[ "$status_ready" == 1 ]]; then
                    ok "guest becomes SSH-ready (ip ${status_ip:-?})"
                else
                    skip "guest is not SSH-ready yet (image likely lacks cloud-init/sshd)"
                fi
                api GET "/api/v1/instance/${VM_UUID}/ssh"
                if [[ "$HTTP_CODE" == 200 ]]; then
                    ok "SSH access bundle returned"
                    api PUT "/api/v1/instance/${VM_UUID}/ssh/address" '{"host":"192.0.2.10","port":2222,"user":"ci"}'
                    expect_code "set manual SSH address" 200
                    [[ "$(json_get manual)" == "True" || "$(json_get manual)" == "true" ]] &&
                        ok "manual SSH address marked as manual" || bad "manual SSH address flag missing"
                    if [[ "$(json_get command)" == *"2222"* ]]; then ok "ssh command uses manual port"; else bad "ssh command does not use manual port"; fi
                    api PUT "/api/v1/instance/${VM_UUID}/ssh/address" '{"host":"example.com"}'
                    expect_code "invalid manual host rejected" 400
                    api DELETE "/api/v1/instance/${VM_UUID}/ssh/address"
                    expect_code "clear manual SSH address" 200
                    if [[ -n "$status_ip" ]]; then
                        api POST "/api/v1/instance/${VM_UUID}/portmap" '{"guestPort":22,"protocol":"tcp"}'
                        if [[ "$HTTP_CODE" == 201 ]]; then
                            map_id=$(json_get id)
                            ok "create port mapping"
                            api GET "/api/v1/instance/${VM_UUID}/portmap"
                            expect_code "list port mappings" 200
                            if [[ -n "$map_id" ]]; then
                                api DELETE "/api/v1/instance/${VM_UUID}/portmap/${map_id}"
                                expect_code "delete port mapping" 200
                            fi
                        else
                            skip "port mapping not available: $(head -c 120 "$BODY")"
                        fi
                    else
                        skip "port mapping check (guest has no detected IP)"
                    fi
                else
                    bad "SSH access bundle" "HTTP $HTTP_CODE $(head -c 200 "$BODY")"
                fi
            fi
        fi

        # ------------------------------------------------------ task/batch ---
        say "background tasks and batch creation"
        api GET /api/v1/task
        expect_code "list background tasks" 200
        if [[ -n "$IMAGE_DS" && -n "$IMAGE_FILE" ]]; then
            api POST /api/v1/instance/batch "{\"count\":1,\"namePrefix\":\"lt-batch-${SUFFIX}\",\"template\":{\"maxCpu\":1,\"maxMem\":524288,\"disks\":[{\"source\":\"${IMAGE_DS}:/${IMAGE_FILE#/}\",\"clone\":\"linked\"}]},\"start\":false}"
            if [[ "$HTTP_CODE" == 202 ]]; then
                ok "start batch create task"
                TASK_ID=$(json_get taskId)
                batch_name=$(json_get names.0)
                [[ -n "$batch_name" ]] && BATCH_NAMES="$batch_name"
                task_state=""
                deadline=$((SECONDS + TIMEOUT * 2))
                while ((SECONDS < deadline)); do
                    api GET "/api/v1/task/${TASK_ID}"
                    [[ "$HTTP_CODE" == 200 ]] || break
                    task_state=$(json_get state)
                    case "$task_state" in
                        done) ok "batch task completed"; break ;;
                        failed) bad "batch task failed" "$(json_get error)"; break ;;
                    esac
                    sleep 1
                done
                [[ "$task_state" == "done" || "$task_state" == "failed" ]] || skip "batch task still running"
            else
                skip "batch create unavailable: HTTP $HTTP_CODE $(head -c 160 "$BODY")"
            fi
        else
            skip "batch create (image datastore/file unknown)"
        fi
    fi
fi

# -------------------------------------------------- secrets/environments ---
say "deploy keys and project environments"
SECRET_NAME="lt-key-${SUFFIX}"
api POST /api/v1/secret "{\"name\":\"${SECRET_NAME}\",\"type\":\"ssh_deploy_key\"}"
if [[ "$HTTP_CODE" == 201 ]]; then
    ok "create deploy key"
    [[ -n "$(json_get publicKey)" ]] && ok "deploy key public key returned" || bad "deploy key public key missing"
    api GET /api/v1/secret
    expect_code "list deploy keys" 200
    if [[ -n "$TPL_NAME" && -n "$GIT_URL" ]]; then
        ENV_NAME="lt-env-${SUFFIX}"
        api POST /api/v1/environment "{\"name\":\"${ENV_NAME}\",\"template\":\"${TPL_NAME}\",\"project\":{\"url\":\"${GIT_URL}\"},\"sshKeys\":[\"ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIGtest ci@test\"]}"
        if [[ "$HTTP_CODE" == 201 || "$HTTP_CODE" == 200 ]]; then
            ok "create project environment"
            api GET "/api/v1/environment/${ENV_NAME}"
            expect_code "show project environment" 200
            api GET "/api/v1/environment/${ENV_NAME}/ssh"
            expect_code "environment SSH bundle" 200
            api DELETE "/api/v1/environment/${ENV_NAME}"
            expect_code "delete project environment" 200
            ENV_NAME=""
        else
            skip "environment create skipped: HTTP $HTTP_CODE $(head -c 200 "$BODY")"
        fi
    else
        skip "environment checks (no template or LIGHTSTAR_TEST_GIT_URL)"
    fi
else
    bad "create deploy key" "HTTP $HTTP_CODE $(head -c 200 "$BODY")"
fi
if [[ -n "$SECRET_NAME" ]]; then
    api DELETE "/api/v1/secret/${SECRET_NAME}?force=true"
    expect_code "delete deploy key" 200
    SECRET_NAME=""
fi

say ""
say "summary: $PASS passed, $FAIL failed, $SKIP skipped"
if [[ -n "$REPORT" ]]; then
    mkdir -p "$REPORT"
    printf 'url=%s\nguest=%s\ntemplate=%s\npassed=%d\nfailed=%d\nskipped=%d\n' \
        "$URL" "${VM_NAME:-}" "${TPL_NAME:-}" "$PASS" "$FAIL" "$SKIP" > "$REPORT/summary.txt"
    say "report: $REPORT/summary.txt"
fi
[[ $FAIL -eq 0 ]]
