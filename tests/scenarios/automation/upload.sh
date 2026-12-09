#!/usr/bin/env bash
# Sourced by tests/automation.sh.
#
# Capability: image upload (local multipart stream), URL reachability preflight
# and asynchronous URL download. The download happy path needs a reachable
# remote image (LIGHTSTAR_TEST_IMAGE_URL); everything else runs against the
# directory datastore of the image fixture.

sha256_file() {
    if command -v sha256sum >/dev/null 2>&1; then
        sha256sum "$1" | awk '{print $1}'
    elif command -v shasum >/dev/null 2>&1; then
        shasum -a 256 "$1" | awk '{print $1}'
    fi
}

# wait_task <id> <deadline-seconds>: 0 done, 1 failed, 2 timeout.
wait_task() {
    local id=$1 deadline=$2 state
    while ((SECONDS < deadline)); do
        api GET "/api/v1/task/${id}"
        state=$(json_get state)
        case "$state" in
            done) return 0 ;;
            failed) return 1 ;;
        esac
        sleep 2
    done
    return 2
}

scenario_upload() {
    module_begin "upload"

    if [[ -z "$IMAGE_DS" ]]; then
        skip "image upload checks (no directory datastore fixture; pass --image)"
        module_end
        return
    fi
    local local_file="$WORK/upload-${SUFFIX}.raw"
    head -c 1048576 /dev/urandom >"$local_file" 2>/dev/null ||
        dd if=/dev/urandom of="$local_file" bs=1024 count=1024 2>/dev/null
    local sum
    sum=$(sha256_file "$local_file")
    if [[ ! -s "$local_file" || -z "$sum" ]]; then
        skip "image upload checks (cannot create or hash a local fixture)"
        module_end
        return
    fi

    # ------------------------------------------------------------- upload ---
    local up_name="lt-up-${SUFFIX}" up_file="lt-up-${SUFFIX}.raw"
    api_upload "/api/v1/image/upload?datastore=${IMAGE_DS}&name=${up_name}&file=${up_file}" "$local_file"
    if scope_denied; then
        skip "image upload (run token lacks the image:rw scope)"
        module_end
        return
    fi
    if [[ "$HTTP_CODE" != 201 ]]; then
        bad "upload local image ${up_name}" "HTTP $HTTP_CODE $(head -c 300 "$BODY")"
        module_end
        return
    fi
    ok "upload local image ${up_name} (${up_file})"
    track_purge_image "$up_name"
    expect_json "uploaded image reports the datastore" datastore "$IMAGE_DS"
    expect_json "uploaded image reports the file" file "$up_file"
    expect_json "uploaded image keeps the local sha256" sha256 "$sum"
    expect_in "uploaded image is detected as qcow2 or raw" "$(json_get format)" qcow2 raw

    api_upload "/api/v1/image/upload?datastore=${IMAGE_DS}&name=${up_name}" "$local_file"
    expect_code "duplicate upload is rejected" 409

    api_upload "/api/v1/image/upload?datastore=${IMAGE_DS}&name=lt-up-bad-${SUFFIX}&file=lt-up-bad-${SUFFIX}.raw&sha256=0000000000000000000000000000000000000000000000000000000000000000" "$local_file"
    expect_code "upload with a mismatched sha256 is rejected" 422
    expect_json "checksum mismatch uses checksum_mismatch" error.code checksum_mismatch
    api GET "/api/v1/image/lt-up-bad-${SUFFIX}"
    expect_code "rejected upload is not registered" 404

    # ---------------------------------------------------------- preflight ---
    # .invalid never resolves, so this exercises the "unreachable" branch rather
    # than the address policy below.
    api POST /api/v1/image/preflight '{"url":"http://lt-missing-'"${SUFFIX}"'.invalid/lt-missing-'"${SUFFIX}"'.raw"}'
    expect_code "preflight an unreachable URL" 200
    expect_json "unreachable URL is reported as not reachable" reachable false

    api POST /api/v1/image/preflight '{"url":"http://127.0.0.1:1/lt-local-'"${SUFFIX}"'.raw"}'
    expect_code "preflight rejects a loopback URL" 422
    expect_json "loopback URL uses url_not_allowed" error.code url_not_allowed

    api POST /api/v1/image/preflight '{"url":"http://169.254.169.254/latest/meta-data"}'
    expect_code "preflight rejects the metadata address" 422
    expect_json "metadata URL uses url_not_allowed" error.code url_not_allowed

    api POST /api/v1/image/preflight '{"url":"file:///etc/passwd"}'
    expect_code "preflight rejects a non-HTTP URL" 422
    expect_json "non-HTTP URL uses invalid_url" error.code invalid_url

    # ------------------------------------------------- async download fail ---
    api POST /api/v1/image/download "{\"name\":\"lt-dl-${SUFFIX}\",\"url\":\"http://lt-missing-${SUFFIX}.invalid/lt-missing-${SUFFIX}.raw\",\"datastore\":\"${IMAGE_DS}\",\"file\":\"lt-dl-${SUFFIX}.raw\"}"
    expect_code "download an unreachable URL is rejected" 422
    expect_json "unreachable download uses url_unreachable" error.code url_unreachable

    api POST /api/v1/image/download "{\"name\":\"lt-local-${SUFFIX}\",\"url\":\"http://127.0.0.1:1/lt-local-${SUFFIX}.raw\",\"datastore\":\"${IMAGE_DS}\",\"file\":\"lt-local-${SUFFIX}.raw\"}"
    expect_code "download rejects a loopback URL" 422
    expect_json "loopback download uses url_not_allowed" error.code url_not_allowed

    # ------------------------------------------------ async download happy ---
    if [[ -z "$IMAGE_URL" ]]; then
        skip "URL download happy path (set LIGHTSTAR_TEST_IMAGE_URL)"
    else
        api POST /api/v1/image/preflight "{\"url\":\"${IMAGE_URL}\"}"
        if [[ "$HTTP_CODE" != 200 || "$(json_get reachable)" != "true" ]]; then
            skip "URL download happy path (LIGHTSTAR_TEST_IMAGE_URL is not reachable: $(json_get error))"
        else
            ok "preflight reaches LIGHTSTAR_TEST_IMAGE_URL"
            local dl_name="lt-dl-${SUFFIX}-url" dl_file="lt-dl-${SUFFIX}.raw"
            api POST /api/v1/image/download "{\"name\":\"${dl_name}\",\"url\":\"${IMAGE_URL}\",\"datastore\":\"${IMAGE_DS}\",\"file\":\"${dl_file}\"}"
            expect_code "submit URL download" 202
            local dl_task
            dl_task=$(json_get taskId)
            track_purge_image "$dl_name"
            if [[ -n "$dl_task" && "$(json_get name)" == "$dl_name" ]]; then
                ok "download task carries the task id"
                if wait_task "$dl_task" $((SECONDS + TIMEOUT * 4)); then
                    ok "download task finished"
                    api GET "/api/v1/image/${dl_name}"
                    expect_code "downloaded image is registered" 200
                    expect_json "downloaded image reports the datastore" datastore "$IMAGE_DS"
                else
                    bad "download task finished" "state=$(json_get state) $(head -c 300 "$BODY")"
                fi
            else
                bad "download task carries the task id" "HTTP $HTTP_CODE $(head -c 300 "$BODY")"
            fi
        fi
    fi

    # ------------------------------------------------------------- purge ---
    api DELETE "/api/v1/image/${up_name}?purge=true"
    expect_code "delete the uploaded image and purge its file" 200
    api GET "/api/v1/image/${up_name}"
    expect_code "purged image is gone" 404
    api POST /api/v1/image "{\"name\":\"lt-up-probe-${SUFFIX}\",\"datastore\":\"${IMAGE_DS}\",\"file\":\"${up_file}\"}"
    if [[ "$HTTP_CODE" == 201 ]]; then
        track_purge_image "lt-up-probe-${SUFFIX}"
        bad "purge removed the datastore file" "file ${up_file} still exists"
    else
        ok "purge removed the datastore file"
    fi

    module_end
}
