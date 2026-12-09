#!/usr/bin/env bash
# Sourced by tests/automation.sh.
#
# Capability M3 (image catalogue + guest templates, including the template
# `interfaces` field added on this branch). Exposes IMAGE_NAME/IMAGE_DS/
# IMAGE_FILE/IMAGE_FORMAT/IMAGE_SHA and TPL_NAME to later modules.

scenario_catalog() {
    module_begin "catalog"

    api GET /api/v1/image
    expect_code "list registered images" 200
    local missing="lt-img-missing-${SUFFIX}"

    if [[ -n "$TEST_IMAGE" ]]; then
        local ds file
        ds="${TEST_IMAGE%%:*}"
        file="${TEST_IMAGE#*:}"
        file="${file#/}"
        while [[ "$file" == ./* ]]; do file="${file#./}"; done
        IMAGE_DS="$ds"
        IMAGE_FILE="$file"
        IMAGE_NAME="lt-img-${SUFFIX}"
        api POST /api/v1/image "{\"name\":\"${IMAGE_NAME}\",\"datastore\":\"${ds}\",\"file\":\"${file}\",\"osFamily\":\"${OS_FAMILY}\",\"defaultUser\":\"${CLOUD_USER}\"}"
        if [[ "$HTTP_CODE" == 201 ]]; then
            ok "register image ${IMAGE_NAME} from ${ds}:${file}"
            IMAGE_CREATED=1
            track_image "$IMAGE_NAME"
            IMAGE_SHA=$(json_get sha256)
            IMAGE_FORMAT=$(json_get format)
            expect_json "image reports the requested datastore" datastore "$ds"
            expect_json "image stores a datastore-relative file" file "$file"
            expect_in "image format is qcow2 or raw" "$IMAGE_FORMAT" qcow2 raw
            expect_num_between "image size is positive" size 1 1099511627776
            expect_len "image sha256 is a 64 hex-char digest" "$IMAGE_SHA" 64

            api POST /api/v1/image "{\"name\":\"${IMAGE_NAME}\",\"datastore\":\"${ds}\",\"file\":\"${file}\"}"
            expect_code "duplicate image name is rejected" 409
            api POST /api/v1/image "{\"name\":\"lt-img-nofile-${SUFFIX}\",\"datastore\":\"${ds}\",\"file\":\"no-such-${SUFFIX}.qcow2\"}"
            expect_code "image with a missing file is rejected" 400
            api POST /api/v1/image "{\"name\":\"lt-img-abs-${SUFFIX}\",\"datastore\":\"${ds}\",\"file\":\"/etc/passwd\"}"
            expect_code "image with an absolute file path is rejected" 400
            api POST /api/v1/image "{\"name\":\"lt-img-badsum-${SUFFIX}\",\"datastore\":\"${ds}\",\"file\":\"${file}\",\"sha256\":\"0000000000000000000000000000000000000000000000000000000000000000\"}"
            expect_code "image with a mismatched sha256 is rejected" 422
            expect_json "checksum failure uses the checksum_mismatch code" error.code checksum_mismatch

            api DELETE "/api/v1/image/${IMAGE_NAME}"
            expect_code "delete registered image" 200
            IMAGE_CREATED=0
            api POST /api/v1/image "{\"name\":\"${IMAGE_NAME}\",\"datastore\":\"${ds}\",\"file\":\"${file}\",\"sha256\":\"${IMAGE_SHA}\"}"
            expect_code "image registers again with the correct sha256" 201
            if [[ "$HTTP_CODE" == 201 ]]; then IMAGE_CREATED=1; else IMAGE_NAME=""; fi
        elif scope_denied; then
            skip "image registration (run token lacks the image:rw scope)"
            IMAGE_NAME=""
        else
            bad "register image ${IMAGE_NAME}" "HTTP $HTTP_CODE $(head -c 300 "$BODY")"
        fi
    else
        skip "image registration fixture (set LIGHTSTAR_TEST_IMAGE to register one)"
    fi

    # Fall back to the first catalog image so template/guest coverage can still
    # run on hosts that already have images; never delete a pre-existing image.
    if [[ -z "$IMAGE_NAME" || "$IMAGE_CREATED" != 1 ]]; then
        api GET /api/v1/image
        if [[ "$(json_len items)" -gt 0 ]]; then
            IMAGE_NAME=$(json_get items.0.name)
            IMAGE_DS=$(json_get items.0.datastore)
            IMAGE_FILE=$(json_get items.0.file)
            IMAGE_FORMAT=$(json_get items.0.format)
            IMAGE_SHA=$(json_get items.0.sha256)
            IMAGE_CREATED=0
            skip "image fixture (reusing pre-existing image ${IMAGE_NAME})"
        else
            skip "template and guest checks (image catalog is empty)"
            api GET "/api/v1/image/${missing}"
            expect_code "unknown image returns 404" 404
            module_end
            return
        fi
    fi

    api GET "/api/v1/image/${IMAGE_NAME}"
    expect_code "get registered image" 200
    expect_json "image detail matches the fixture" name "$IMAGE_NAME"
    expect_present "image detail includes format" format
    expect_present "image detail includes sha256" sha256
    api GET "/api/v1/image/${missing}"
    expect_code "unknown image returns 404" 404
    api GET /api/v1/image
    expect_listed "image is listed" name "$IMAGE_NAME"

    # ------------------------------------------------------------ templates ---
    TPL_NAME="lt-tpl-${SUFFIX}"
    api POST /api/v1/template "{\"name\":\"${TPL_NAME}\",\"image\":\"${IMAGE_NAME}\",\"defaultCpu\":1,\"defaultMem\":512,\"defaultUser\":\"${CLOUD_USER}\",\"osFamily\":\"${OS_FAMILY}\",\"minDisk\":\"10GiB\",\"protected\":true,\"interfaces\":[{\"source\":\"${BRIDGE}\",\"model\":\"virtio\"}]}"
    if [[ "$HTTP_CODE" != 201 ]]; then
        if scope_denied; then
            skip "template CRUD checks (run token lacks the template:rw scope)"
        else
            bad "create guest template ${TPL_NAME}" "HTTP $HTTP_CODE $(head -c 300 "$BODY")"
        fi
        TPL_NAME=""
        module_end
        return
    fi
    ok "create guest template ${TPL_NAME}"
    track_template "$TPL_NAME"
    expect_json "template version defaults to v1" version v1
    expect_json "template keeps defaultCpu" defaultCpu 1
    expect_json "template keeps defaultMem" defaultMem 512
    expect_json "template keeps defaultUser" defaultUser "$CLOUD_USER"
    expect_json "template keeps osFamily" osFamily "$OS_FAMILY"
    expect_json "template keeps minDisk" minDisk 10GiB
    expect_json "template is protected" protected true
    expect_json "template persists interface source" interfaces.0.source "$BRIDGE"
    expect_json "template persists interface model" interfaces.0.model virtio

    api POST /api/v1/template "{\"name\":\"${TPL_NAME}\",\"image\":\"${IMAGE_NAME}\"}"
    expect_code "duplicate template is rejected" 409
    api POST /api/v1/template "{\"name\":\"lt-tpl-noimg-${SUFFIX}\",\"image\":\"lt-missing-${SUFFIX}\"}"
    expect_code "template with an unknown image is rejected" 422
    expect_json "unknown image uses invalid_image" error.code invalid_image
    api POST /api/v1/template "{\"name\":\"lt-tpl-many-${SUFFIX}\",\"image\":\"${IMAGE_NAME}\",\"interfaces\":[{\"source\":\"a\"},{\"source\":\"b\"},{\"source\":\"c\"},{\"source\":\"d\"},{\"source\":\"e\"},{\"source\":\"f\"},{\"source\":\"g\"},{\"source\":\"h\"},{\"source\":\"i\"}]}"
    expect_code "template rejects more than 8 interfaces" 422
    expect_json "too many interfaces uses invalid_network" error.code invalid_network
    api POST /api/v1/template "{\"name\":\"lt-tpl-empty-${SUFFIX}\",\"image\":\"${IMAGE_NAME}\",\"interfaces\":[{\"source\":\"\"}]}"
    expect_code "template rejects an empty interface source" 422

    api GET "/api/v1/template/${TPL_NAME}"
    expect_code "get guest template" 200
    expect_json "template detail matches the fixture" name "$TPL_NAME"
    expect_json "template detail keeps its interface" interfaces.0.source "$BRIDGE"
    api GET "/api/v1/template/lt-tpl-missing-${SUFFIX}"
    expect_code "unknown template returns 404" 404
    api GET /api/v1/template
    expect_listed "template is listed" name "$TPL_NAME"
    api DELETE "/api/v1/template/${TPL_NAME}"
    expect_code "protected template cannot be deleted without force" 409
    expect_json "protected template uses the protected code" error.code protected

    # A template without interfaces records the legacy default NIC.
    local tmp="lt-tpl-def-${SUFFIX}"
    api POST /api/v1/template "{\"name\":\"${tmp}\",\"image\":\"${IMAGE_NAME}\"}"
    expect_code "create template with defaults" 201
    expect_json "default template cpu is 2" defaultCpu 2
    expect_json "default template memory is 2048" defaultMem 2048
    expect_json "default template version is v1" version v1
    expect_json "default template falls back to virbr0" interfaces.0.source virbr0
    expect_json "default template interface model is virtio" interfaces.0.model virtio
    api DELETE "/api/v1/template/${tmp}?force=true"
    expect_code "delete unprotected template" 200

    # A template that only sets a source still gets model=virtio, and a
    # protected template only disappears with force=true.
    local prot="lt-tpl-prot-${SUFFIX}"
    api POST /api/v1/template "{\"name\":\"${prot}\",\"image\":\"${IMAGE_NAME}\",\"protected\":true,\"interfaces\":[{\"source\":\"${BRIDGE}\"}]}"
    expect_code "create protected template with an implicit model" 201
    expect_json "interface model defaults to virtio" interfaces.0.model virtio
    api DELETE "/api/v1/template/${prot}"
    expect_code "protected template delete needs force" 409
    api DELETE "/api/v1/template/${prot}?force=true"
    expect_code "protected template deletes with force" 200

    # An image referenced by the fixture template is protected from deletion.
    if [[ "$IMAGE_CREATED" == 1 ]]; then
        api DELETE "/api/v1/image/${IMAGE_NAME}"
        expect_code "image used by a template cannot be deleted" 409
        expect_json "image in-use uses the in_use code" error.code in_use
    fi

    module_end
}
