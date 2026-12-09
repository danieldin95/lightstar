#!/usr/bin/env bash
# Sourced by tests/automation.sh.
#
# Capability M1: API token lifecycle, scope enforcement, expiry, revocation and
# the token:<name> audit identity. When the suite is started with a pre-issued
# bearer token the lifecycle checks cannot run (they need a session admin), so
# only the bearer contract is verified and the rest is SKIPped.

scenario_token() {
    module_begin "token"

    if [[ "$AUTH_MODE" == bearer ]]; then
        api GET /api/v1/template
        expect_code "pre-issued bearer token is accepted" 200
        api_token GET "lst_invalid_${SUFFIX}" /api/v1/template
        expect_code "invalid bearer is rejected" 401
        skip "token lifecycle checks (requires session admin; LIGHTSTAR_TOKEN was supplied)"
        module_end
        return
    fi

    local name="lt-tok-${SUFFIX}"
    local token secret id

    # Default scope: create, inspect, and use the returned lst_ token.
    api POST /api/v1/token "{\"name\":\"${name}\"}"
    expect_code "create API token with default scope" 201
    token=$(json_get token)
    id=$(json_get id)
    track_token "$id"
    expect_prefix "token plaintext uses the lst_ prefix" "$token" lst_
    expect_json "default token scope is instance:rw" scopes '["instance:rw"]'
    expect_present "token response carries the id" id
    expect_json "token response echoes the name" name "$name"
    expect_present "token response carries createdAt" createdAt

    api_token GET "$token" /api/v1/template
    expect_code "bearer token authenticates a GET" 200

    api_token POST "$token" /api/v1/template "{\"name\":\"lt-tok-denied-${SUFFIX}\",\"image\":\"x\"}"
    expect_code "instance:rw token cannot create a template" 403
    api_token POST "$token" /api/v1/token "{\"name\":\"lt-tok-denied-${SUFFIX}\"}"
    expect_code "instance:rw token cannot create a token" 403

    # instance:rw may create an instance (creation is a write scope, not an
    # admin-only endpoint).
    if [[ -n "$TPL_NAME" ]]; then
        local tok_guest="lt-tokvm-${SUFFIX}"
        api_token POST "$token" /api/v1/instance "{\"name\":\"${tok_guest}\",\"template\":\"${TPL_NAME}\",\"start\":\"false\"}"
        expect_code "instance:rw token can create an instance" 201
        track_guest "$tok_guest"
        guest_delete "$tok_guest"
    else
        skip "instance:rw token can create an instance (no template fixture)"
    fi

    # instance:r is read-only for guests.
    local name_r="lt-tokr-${SUFFIX}"
    api POST /api/v1/token "{\"name\":\"${name_r}\",\"scopes\":[\"instance:r\"]}"
    expect_code "create instance:r token" 201
    local token_r id_r
    token_r=$(json_get token)
    id_r=$(json_get id)
    track_token "$id_r"
    api_token POST "$token_r" /api/v1/instance "{\"name\":\"lt-tokr-vm-${SUFFIX}\"}"
    expect_code "instance:r token cannot create an instance" 403

    # Token listing is metadata only: no plaintext and no stored hash.
    api GET /api/v1/token
    expect_code "list API tokens" 200
    expect_listed "created token is listed" id "$id"
    expect_items_lack "token list has no plaintext token field" token
    expect_items_lack "token list has no hash field" hash

    # An admin-scope token may manage other tokens.
    local name_admin="lt-tokadm-${SUFFIX}"
    api POST /api/v1/token "{\"name\":\"${name_admin}\",\"scopes\":[\"admin\"]}"
    expect_code "create admin-scope token" 201
    local token_admin id_admin
    token_admin=$(json_get token)
    id_admin=$(json_get id)
    track_token "$id_admin"
    api_token POST "$token_admin" /api/v1/token "{\"name\":\"lt-tokchild-${SUFFIX}\",\"scopes\":[\"instance:r\"]}"
    expect_code "admin-scope token can create a token" 201
    local child_id
    child_id=$(json_get id)
    track_token "$child_id"
    api_token DELETE "$token_admin" "/api/v1/token/${child_id}"
    expect_code "admin-scope token can revoke a token" 200

    # Resource scopes: template:rw manages templates, image:rw manages images;
    # neither may manage tokens or the other resource.
    if [[ -n "$IMAGE_NAME" ]]; then
        local name_tpl="lt-toktpl-${SUFFIX}"
        api POST /api/v1/token "{\"name\":\"${name_tpl}\",\"scopes\":[\"template:rw\"]}"
        expect_code "create template:rw token" 201
        local token_tpl id_tpl
        token_tpl=$(json_get token)
        id_tpl=$(json_get id)
        track_token "$id_tpl"
        local tpl_tok="lt-toktpl-tpl-${SUFFIX}"
        api_token POST "$token_tpl" /api/v1/template "{\"name\":\"${tpl_tok}\",\"image\":\"${IMAGE_NAME}\"}"
        if expect_code "template:rw token can create a template" 201; then
            track_template "$tpl_tok"
            api_token DELETE "$token_tpl" "/api/v1/template/${tpl_tok}?force=true"
            expect_code "template:rw token can delete a template" 200
        fi
        api_token POST "$token_tpl" /api/v1/image "{\"name\":\"lt-toktpl-img-${SUFFIX}\",\"datastore\":\"${IMAGE_DS}\",\"file\":\"${IMAGE_FILE}\"}"
        expect_code "template:rw token cannot register an image" 403
        api_token POST "$token_tpl" /api/v1/token "{\"name\":\"lt-toktpl-denied-${SUFFIX}\"}"
        expect_code "template:rw token cannot create a token" 403

        api POST /api/v1/token "{\"name\":\"lt-tokimg-${SUFFIX}\",\"scopes\":[\"image:rw\"]}"
        expect_code "create image:rw token" 201
        local token_img id_img
        token_img=$(json_get token)
        id_img=$(json_get id)
        track_token "$id_img"
        api_token POST "$token_img" /api/v1/template "{\"name\":\"lt-tokimg-tpl-${SUFFIX}\",\"image\":\"${IMAGE_NAME}\"}"
        expect_code "image:rw token cannot create a template" 403
        local img_tok="lt-tokimg-img-${SUFFIX}"
        api_token POST "$token_img" /api/v1/image "{\"name\":\"${img_tok}\",\"datastore\":\"${IMAGE_DS}\",\"file\":\"${IMAGE_FILE}\",\"sha256\":\"${IMAGE_SHA}\"}"
        if expect_code "image:rw token can register an image" 201; then
            track_image "$img_tok"
            api_token DELETE "$token_img" "/api/v1/image/${img_tok}"
            expect_code "image:rw token can delete an image" 200
        fi
    else
        skip "template:rw / image:rw token checks (no image fixture)"
    fi

    # Error contract for malformed token requests.
    api POST /api/v1/token "{\"name\":\"lt-tokbad-${SUFFIX}\",\"scopes\":[\"bogus:scope\"]}"
    expect_code "unknown token scope returns 422" 422
    expect_json "unknown scope uses invalid_token" error.code invalid_token
    api POST /api/v1/token "{\"name\":\"lt-tokexp-${SUFFIX}\",\"expires\":\"not-a-duration\"}"
    expect_code "invalid token expiry returns 400" 400
    expect_json "invalid expiry uses invalid_expires" error.code invalid_expires
    api DELETE "/api/v1/token/lt-missing-${SUFFIX}"
    expect_code "delete unknown token returns 404" 404

    # A malformed bearer must not fall back to the still-valid session cookie.
    api_token GET "lst_invalid_${SUFFIX}" /api/v1/instance
    expect_code "invalid bearer is rejected even with a valid cookie" 401

    # Writes executed with a token are audited as token:<name>.
    api_token POST "$token_r" /api/v1/instance "{\"name\":\"lt-tokaudit-${SUFFIX}\"}"
    expect_code "instance:r write is rejected (audit probe)" 403
    api GET "/api/audit?q=${name_r}&limit=50"
    expect_code "query audit log for token activity" 200
    expect_listed "audit records the token:<name> identity" user "token:${name_r}"

    # A token that expires after one second must stop authenticating.
    api POST /api/v1/token "{\"name\":\"lt-tok1s-${SUFFIX}\",\"expires\":\"1s\"}"
    expect_code "create a one-second token" 201
    local token_1s id_1s
    token_1s=$(json_get token)
    id_1s=$(json_get id)
    track_token "$id_1s"
    sleep 2
    api_token GET "$token_1s" /api/v1/template
    expect_code "expired token is rejected" 401

    # Revocation is immediate.
    api DELETE "/api/v1/token/${id}"
    expect_code "revoke API token" 200
    api_token GET "$token" /api/v1/template
    expect_code "revoked token is rejected" 401
    module_end
}
