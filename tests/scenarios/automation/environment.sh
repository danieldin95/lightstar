#!/usr/bin/env bash
# Sourced by tests/automation.sh.
#
# Capabilities M15/M16: deploy-key secrets, environment validation/preflight
# errors and the happy path (environment guest with the project cloned by
# cloud-init). The happy path needs a template, a reachable git URL and a
# booted guest, so it SKIPs when those fixtures/options are absent.

# _secret_checks exercises the deploy-key secret API. It runs only when the run
# identity may manage secrets; deploy-key secrets require the admin scope.
_secret_checks() {
    api POST /api/v1/secret "{\"name\":\"${SECRET_NAME}\",\"type\":\"ssh_deploy_key\"}"
    expect_code "create a deploy-key secret" 201
    expect_json "secret echoes its name" name "$SECRET_NAME"
    expect_json "secret reports its type" type ssh_deploy_key
    local public_key
    public_key=$(json_get publicKey)
    expect_prefix "secret returns an ssh-ed25519 public key" "$public_key" ssh-ed25519
    expect_present "secret returns a fingerprint" fingerprint
    expect_present "secret returns createdAt" createdAt
    expect_body_lacks "secret response carries no private key material" "PRIVATE KEY"
    track_secret "$SECRET_NAME"

    api POST /api/v1/secret "{\"name\":\"${SECRET_NAME}\",\"type\":\"ssh_deploy_key\"}"
    expect_code "duplicate secret name is rejected" 422

    api GET /api/v1/secret
    expect_code "list deploy-key secrets" 200
    expect_listed "created secret is listed" name "$SECRET_NAME"
    expect_items_lack "secret list hides private material" privateKey
    expect_body_lacks "secret list contains no private key material" "PRIVATE KEY"
    api DELETE "/api/v1/secret/lt-missing-${SUFFIX}"
    expect_code "delete unknown secret returns 404" 404
}

scenario_environment() {
    module_begin "environment"

    # ---------------------------------------------------------- secrets ---
    # SECRET_OWNED marks a deploy-key secret this run created (it is deleted at
    # the end); a pre-existing secret supplied with --secret is only used.
    SECRET_NAME=""
    SECRET_OWNED=0
    if [[ -n "$SECRET" ]]; then
        SECRET_NAME="$SECRET"
        skip "deploy-key secret CRUD (using the pre-existing secret ${SECRET_NAME})"
    else
        SECRET_NAME="lt-key-${SUFFIX}"
        api POST /api/v1/secret "{\"name\":\"lt-key-bad-${SUFFIX}\",\"type\":\"pat\"}"
        if scope_denied; then
            skip "deploy-key secret checks (deploy-key secrets require an admin-scope token)"
            SECRET_NAME=""
        else
            expect_code "secret of an unsupported type is rejected" 422
            expect_json "unsupported secret type uses invalid_type" error.code invalid_type
            _secret_checks
            SECRET_OWNED=1
        fi
    fi

    # ------------------------------------------------------ validations ---
    local probe_tpl="${TPL_NAME:-lt-none-${SUFFIX}}"
    local bad_url="git://127.0.0.1:1/lt-nope-${SUFFIX}.git"
    api POST /api/v1/environment "{\"name\":\"lt-envbad-${SUFFIX}\",\"template\":\"${probe_tpl}\",\"image\":\"lt-other-${SUFFIX}\",\"project\":{\"url\":\"${bad_url}\"}}"
    expect_code "environment with template and image is rejected" 422
    expect_json "template/image conflict uses invalid_template" error.code invalid_template
    api POST /api/v1/environment "{\"name\":\"lt-envbad-${SUFFIX}\",\"template\":\"lt-missing-${SUFFIX}\",\"project\":{\"url\":\"${bad_url}\"}}"
    expect_code "environment with an unknown template is rejected" 422
    api POST /api/v1/environment "{\"name\":\"lt-envbad-${SUFFIX}\",\"project\":{\"url\":\"${bad_url}\"}}"
    expect_code "environment without template or image is rejected" 422

    if [[ -n "$TPL_NAME" ]]; then
        api POST /api/v1/environment "{\"name\":\"lt-envbad-${SUFFIX}\",\"template\":\"${TPL_NAME}\"}"
        expect_code "environment without project.url is rejected" 422
        expect_json "missing project url uses invalid_project" error.code invalid_project
        api POST /api/v1/environment "{\"name\":\"lt-envbad-${SUFFIX}\",\"template\":\"${TPL_NAME}\",\"project\":{\"url\":\"${bad_url}\",\"auth\":{\"type\":\"pat\"}}}"
        expect_code "environment with an unsupported auth type is rejected" 422
        expect_json "unsupported auth uses invalid_auth" error.code invalid_auth
        api POST /api/v1/environment "{\"name\":\"lt-envbad-${SUFFIX}\",\"template\":\"${TPL_NAME}\",\"project\":{\"url\":\"${bad_url}\",\"auth\":{\"type\":\"ssh_deploy_key\"}}}"
        expect_code "deploy-key auth without secretRef is rejected" 422
        api POST /api/v1/environment "{\"name\":\"lt-envbad-${SUFFIX}\",\"template\":\"${TPL_NAME}\",\"project\":{\"url\":\"${bad_url}\"},\"sshKeys\":[\"not-a-key\"]}"
        expect_code "environment with an invalid sshKey is rejected" 422
        expect_json "invalid env ssh key uses invalid_ssh_key" error.code invalid_ssh_key
        api POST /api/v1/environment "{\"name\":\"lt-envbad-${SUFFIX}\",\"template\":\"${TPL_NAME}\",\"project\":{\"url\":\"${bad_url}\"}}"
        expect_code "unreachable project URL fails preflight" 422
        expect_json "preflight failure uses project_unreachable" error.code project_unreachable
        api POST /api/v1/environment "{\"name\":\"lt-envbad-${SUFFIX}\",\"template\":\"${TPL_NAME}\",\"project\":{\"url\":\"${bad_url}\",\"auto\":{\"ref\":\"main\"}}}"
        expect_code "automation repository without URL is rejected" 422
        expect_json "automation repository without URL uses invalid_project" error.code invalid_project
        api POST /api/v1/environment "{\"name\":\"lt-envbad-${SUFFIX}\",\"template\":\"${TPL_NAME}\",\"project\":{\"url\":\"${bad_url}\",\"auto\":{\"url\":\"${bad_url}\",\"path\":\"auto\"}}}"
        expect_code "automation repository with a relative path is rejected" 422
        expect_json "automation repository path uses invalid_project" error.code invalid_project
    else
        skip "template-dependent environment validations (no template fixture)"
    fi

    # -------------------------------------------------------- happy path ---
    if [[ -z "$TPL_NAME" ]]; then
        skip "environment happy path (no template fixture)"
        module_end
        return
    fi
    if [[ -z "$GIT_URL" ]]; then
        skip "environment happy path (set LIGHTSTAR_TEST_GIT_URL)"
        module_end
        return
    fi

    ENV_NAME="lt-env-${SUFFIX}"
    local repo_path="/home/${CLOUD_USER}/repo"
    local body_auth="" body_plain
    if [[ -n "$SECRET_NAME" ]]; then
        body_auth=$(printf '{"name":"%s","template":"%s","project":{"url":"%s","path":"%s","auth":{"type":"ssh_deploy_key","secretRef":"%s"}},"sshKeys":["%s"]}' \
            "$ENV_NAME" "$TPL_NAME" "$GIT_URL" "$repo_path" "$SECRET_NAME" "$SSH_PUB")
    fi
    body_plain=$(printf '{"name":"%s","template":"%s","project":{"url":"%s","path":"%s"},"sshKeys":["%s"]}' \
        "$ENV_NAME" "$TPL_NAME" "$GIT_URL" "$repo_path" "$SSH_PUB")

    local env_auth_ref=0
    if [[ -n "$body_auth" ]]; then
        api POST /api/v1/environment "$body_auth"
        if [[ "$HTTP_CODE" == 201 ]]; then
            env_auth_ref=1
        elif [[ "$HTTP_CODE" == 422 && "$SECRET_OWNED" == 1 ]]; then
            # The git fixture may not accept the key this run generated (e.g. it
            # is served over ssh and the key is not registered); retry without
            # auth. A pre-existing --secret is authoritative, so its failure is
            # reported instead of silently falling back.
            api POST /api/v1/environment "$body_plain"
        fi
    else
        api POST /api/v1/environment "$body_plain"
    fi
    if [[ "$HTTP_CODE" != 201 ]]; then
        if [[ "$HTTP_CODE" == 422 && "$(json_get error.code)" == "project_unreachable" ]]; then
            skip "environment happy path (LIGHTSTAR_TEST_GIT_URL is not reachable: $(json_get error.message | head -c 160))"
        else
            bad "create project environment" "HTTP $HTTP_CODE $(head -c 400 "$BODY")"
        fi
        module_end
        return
    fi
    ok "create project environment"
    local env_body
    env_body="$body_auth"
    [[ "$env_auth_ref" == 1 ]] || env_body="$body_plain"
    track_env "$ENV_NAME"
    local env_guest env_uuid
    env_guest=$(json_get environment.instanceName)
    env_uuid=$(json_get environment.instance)
    track_guest "$env_guest"
    expect_json "environment echoes its name" environment.name "$ENV_NAME"
    expect_present "environment reports its owner" environment.owner
    expect_json "environment records its template" environment.template "$TPL_NAME"
    expect_json "environment records the project URL" environment.project.url "$GIT_URL"
    expect_present "environment records its guest name" environment.instanceName
    expect_present "environment records its guest uuid" environment.instance
    expect_key "create response carries the SSH bundle" ssh

    api POST /api/v1/environment "$env_body"
    expect_code "duplicate environment name returns 409" 409

    api GET /api/v1/environment
    expect_code "list project environments" 200
    expect_listed "created environment is listed" name "$ENV_NAME"
    api GET "/api/v1/environment/${ENV_NAME}"
    expect_code "show project environment" 200
    expect_json "environment detail matches the fixture" environment.name "$ENV_NAME"
    expect_key "environment detail carries live guest state" ssh
    api GET "/api/v1/environment/${ENV_NAME}/ssh"
    expect_code "environment SSH bundle returns 200" 200
    expect_present "environment SSH bundle reports state" state
    expect_present "environment SSH bundle reports a user" user

    if [[ "$env_auth_ref" == 1 && "$SECRET_OWNED" == 1 ]]; then
        api DELETE "/api/v1/secret/${SECRET_NAME}"
        expect_code "secret referenced by an environment cannot be deleted" 409
        expect_json "secret in-use uses the in_use code" error.code in_use
    elif [[ "$env_auth_ref" == 1 ]]; then
        skip "secret-in-use protection (--secret was supplied; the secret is not managed by this run)"
    else
        skip "secret-in-use protection (environment was created without deploy-key auth)"
    fi

    if [[ "$SKIP_BOOT" == 1 ]]; then
        skip "environment readiness / clone verification (--skip-boot)"
    elif wait_guest_status "$env_uuid" $((SECONDS + TIMEOUT * 4)); then
        ok "environment guest is SSH-ready (ip ${VM_IP:-?})"
        if [[ "$VERIFY_CLONE" == 1 && "$SSH_KEY_OK" == 1 ]]; then
            # cloud-init installs git and clones the project before it reports
            # done; wait for that (bounded by cloud-init's own timeout) instead
            # of assuming the clone finished as soon as sshd is reachable.
            local deadline=$((SECONDS + TIMEOUT)) cloned=0
            while ((SECONDS < deadline)); do
                if ssh_at "timeout 120 cloud-init status --wait >/dev/null 2>&1; test -d ${repo_path} && git -C ${repo_path} log --oneline -1" "$VM_IP" "$CLOUD_USER" >"$WORK/clone" 2>>"$ERR"; then
                    cloned=1
                    break
                fi
                sleep 5
            done
            if [[ "$cloned" == 1 ]]; then
                ok "project is cloned inside the environment guest (git log works)"
            else
                bad "project is cloned inside the environment guest" "$(head -c 300 "$ERR")"
            fi
        else
            skip "in-guest clone verification (--verify-clone and ssh-keygen required)"
        fi
        # The transcript is read from the host-side serial console log, so no
        # agent is needed inside the guest.
        api GET "/api/v1/environment/${ENV_NAME}/log"
        if [[ "$HTTP_CODE" == "409" ]]; then
            skip "environment bootstrap log (guest has no console log)"
        else
            expect_code "environment bootstrap log returns 200" 200
            local log_state log_deadline=$((SECONDS + TIMEOUT))
            log_state=$(json_get bootstrap.state)
            while [[ "$log_state" != "done" && "$log_state" != "failed" ]] && ((SECONDS < log_deadline)); do
                sleep 5
                api GET "/api/v1/environment/${ENV_NAME}/log"
                log_state=$(json_get bootstrap.state)
            done
            if [[ "$log_state" == "done" ]]; then
                ok "environment bootstrap log reached done"
                expect_key "environment bootstrap log carries the transcript" log
            else
                bad "environment bootstrap log reached done" "state=${log_state:-<missing>} $(head -c 300 "$BODY")"
            fi
        fi
    else
        skip "environment readiness / clone verification (guest did not become SSH-ready)"
    fi

    api DELETE "/api/v1/environment/${ENV_NAME}"
    expect_code "delete project environment" 200
    api GET "/api/v1/environment/${ENV_NAME}"
    expect_code "deleted environment returns 404" 404
    api GET "/api/v1/instance/by-name/${env_guest}"
    expect_code "environment guest was removed with the environment" 404
    if [[ "$SECRET_OWNED" == 1 ]]; then
        api DELETE "/api/v1/secret/${SECRET_NAME}"
        expect_code "delete the deploy-key secret after the environment is gone" 200
    elif [[ -n "$SECRET_NAME" ]]; then
        skip "delete the deploy-key secret (pre-existing ${SECRET_NAME} is kept)"
    else
        skip "delete the deploy-key secret (the run token cannot manage secrets)"
    fi
    ENV_NAME=""

    module_end
}
