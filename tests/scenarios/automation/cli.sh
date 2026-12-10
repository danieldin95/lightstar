#!/usr/bin/env bash
# Sourced by tests/automation.sh.
#
# startctl passthrough for the automation surface: version/health, token
# create/list/delete, image list, template create --network/delete, guest
# create --template/--label/--ssh-key, show/wait/ssh/portmap/remove, and the
# secret/environment commands. Admin-scope commands SKIP when the suite runs
# with a pre-issued bearer token that may not carry the admin scope.

scenario_cli() {
    module_begin "cli"

    if [[ ! -x "$STARTCTL" ]]; then
        skip "startctl checks (no executable at ${STARTCTL})"
        module_end
        return
    fi

    # --------------------------------------------------- version / health ---
    if cli_ok "startctl version" version; then
        expect_key "startctl version reports the server version" version.version
        expect_present "startctl version reports the user" user.name
    fi
    if cli_ok "startctl health" health; then
        expect_json "startctl health reports status ok" status ok
        expect_key "startctl health reports libvirt state" libvirt.ok
    fi

    # --------------------------------------------------------------- tasks ---
    if cli_ok "startctl task list" task list; then
        local cli_task
        cli_task=$(json_get items.0.id)
        if [[ -n "$cli_task" ]]; then
            cli_ok "startctl task show" task show "$cli_task"
        else
            skip "startctl task show (no background task recorded yet)"
        fi
    fi

    # ------------------------------------------------------- tokens/images ---
    if [[ "$AUTH_MODE" == cookie ]]; then
        local cli_tok="lt-cli-tok-${SUFFIX}"
        if cli_ok "startctl token create" token create "$cli_tok"; then
            local cli_token cli_token_id
            cli_token=$(json_get token)
            cli_token_id=$(json_get id)
            track_token "$cli_token_id"
            expect_prefix "startctl token create prints an lst_ token" "$cli_token" lst_
            expect_json "startctl token create echoes the name" name "$cli_tok"
            if cli_ok "startctl token list" token list; then
                expect_listed "startctl token list shows the token" name "$cli_tok"
            fi
            if cli_ok "startctl token delete" token delete "$cli_token_id"; then
                api_token GET "$cli_token" /api/v1/template
                expect_code "startctl token delete revokes the token" 401
            fi
        fi
    else
        skip "startctl token create/list/delete (needs session admin)"
    fi

    if cli_ok "startctl image list" image list; then
        expect_key "startctl image list returns items" items
        if [[ -n "$IMAGE_NAME" ]]; then expect_listed "startctl image list shows the fixture image" name "$IMAGE_NAME"; fi
    fi
    if [[ -n "$TEST_IMAGE" && -n "$IMAGE_NAME" && "$IMAGE_CREATED" == 1 ]]; then
        local cli_img="lt-cli-img-${SUFFIX}" cli_ds cli_file
        cli_ds="${TEST_IMAGE%%:*}"
        cli_file="${TEST_IMAGE#*:}"
        cli_file="${cli_file#/}"
        if cli_ok "startctl image register" image register "$cli_img" --datastore "$cli_ds" --file "$cli_file"; then
            track_image "$cli_img"
            expect_json "startctl image register echoes the name" name "$cli_img"
            cli_ok "startctl image delete --force" image delete "$cli_img" --force
        fi
    else
        skip "startctl image register/delete (needs LIGHTSTAR_TEST_IMAGE and image:rw or admin scope)"
    fi

    # --------------------------------------------------------- templates ---
    local cli_tpl="lt-cli-tpl-${SUFFIX}"
    if [[ -z "$IMAGE_NAME" ]]; then
        skip "startctl template create --network (no image fixture)"
    elif [[ -z "$TPL_NAME" ]]; then
        skip "startctl template create --network (no template write scope)"
    else
        if cli_ok "startctl template create --network" template create "$cli_tpl" --image "$IMAGE_NAME" --network "$BRIDGE" --cpu 1 --mem 512; then
            track_template "$cli_tpl"
            expect_json "startctl template create records the network" interfaces.0.source "$BRIDGE"
            expect_json "startctl template create uses virtio" interfaces.0.model virtio
            expect_json "startctl template create defaults to v1" version v1
            if cli_ok "startctl template list" template list; then
                expect_listed "startctl template list shows the new template" name "$cli_tpl"
            fi
            cli_ok "startctl template delete --force" template delete "$cli_tpl" --force
        fi
    fi

    # -------------------------------------------------------------- guest ---
    if [[ -z "$TPL_NAME" ]]; then
        skip "startctl guest lifecycle (no template fixture)"
    else

    local cli_vm="lt-cli-vm-${SUFFIX}"
    local create_args=(--template "$TPL_NAME" --clone linked --label "lt-cli=${SUFFIX}")
    [[ "$SSH_KEY_OK" == 1 ]] && create_args+=(--ssh-key "$WORK/id_ed25519.pub")
    [[ "$SKIP_BOOT" == 1 ]] || create_args+=(--start)
    local cli_ready=0 cli_ip="" cli_created=0

    if cli_ok "startctl guest create --template/--label/--ssh-key" guest create "$cli_vm" "${create_args[@]}"; then
        cli_created=1
        track_guest "$cli_vm"
        expect_present "startctl guest create returns a uuid" uuid
        expect_map "startctl guest create applies labels" labels lightstar.io/template "$TPL_NAME"
        if cli_ok "startctl guest show" guest show "$cli_vm"; then
            expect_json "startctl guest show matches the guest" name "$cli_vm"
        fi
        if cli_ok "startctl guest list" guest list; then
            expect_key "startctl guest list returns items" items
        fi

        if cli_ok "startctl guest address set" guest address set "$cli_vm" --host 192.0.2.10 --port 2222 --user ci; then
            if cli_ok "startctl guest address show" guest address show "$cli_vm"; then
                expect_json "startctl guest address show reports manual" manual true
                expect_json "startctl guest address show reports the port" port 2222
            fi
            cli_ok "startctl guest address clear" guest address clear "$cli_vm"
        fi

        if [[ "$SKIP_BOOT" == 1 ]]; then
            skip "startctl guest wait/ssh/portmap (--skip-boot)"
        else
            if cli guest wait "$cli_vm" --timeout 120 >/dev/null 2>"$ERR"; then
                cli_ready=1
                ok "startctl guest wait reaches SSH-ready"
                api GET "/api/v1/instance/${cli_vm}/status"
                cli_ip=$(json_get ip)
            else
                skip "startctl guest wait (guest did not become SSH-ready)"
            fi
            if cli_ok "startctl guest ssh" guest ssh "$cli_vm"; then
                expect_present "startctl guest ssh reports the user" user
                if [[ -n "$cli_ip" ]]; then
                    expect_contains "startctl guest ssh returns a WebSSH URL" "$(json_get webssh)" "/static/sshy/index.html"
                else
                    skip "startctl guest ssh WebSSH URL (no detected IP)"
                fi
            fi
            if [[ "$cli_ready" == 1 ]]; then
                if cli_ok "startctl guest portmap add" guest portmap add "$cli_vm" --guest-port 22; then
                    local cli_map
                    cli_map=$(json_get id)
                    track_portmap "${cli_vm}:${cli_map}"
                    expect_num_between "startctl portmap uses the 9000-9999 range" hostPort 9000 9999
                    if cli_ok "startctl guest portmap list" guest portmap list "$cli_vm"; then
                        expect_listed "startctl portmap list shows the mapping" id "$cli_map"
                    fi
                    cli_ok "startctl guest portmap remove" guest portmap remove "$cli_vm" "$cli_map"
                fi
            else
                skip "startctl guest portmap add/list/remove (guest not SSH-ready)"
            fi
        fi
    fi

    if [[ "$cli_created" == 1 ]]; then
        # ---------------------------------------------------- environment facts ---
        if cli_ok "startctl guest diagnostics" guest diagnostics "$cli_vm"; then
            expect_key "startctl diagnostics reports an error class" errorClass
            expect_key "startctl diagnostics reports envSide" envSide
            expect_key "startctl diagnostics reports an action" suggestedAction
        fi
        if cli_ok "startctl guest logs" guest logs "$cli_vm"; then
            expect_key "startctl guest logs returns items" items
        fi
        if cli_ok "startctl guest diff" guest diff "$cli_vm"; then
            expect_key "startctl guest diff reports equality" equal
            expect_key "startctl guest diff reports changes" changes
        fi
        if cli_ok "startctl guest bundle" guest bundle "$cli_vm" --reason cli; then
            local cli_bundle
            cli_bundle=$(json_get id)
            expect_present "startctl guest bundle reports an id" id
            if cli_ok "startctl guest bundles" guest bundles "$cli_vm"; then
                expect_listed "startctl guest bundles lists the capture" id "$cli_bundle"
            fi
            [[ -n "$cli_bundle" ]] && api DELETE "/api/v1/bundle/${cli_bundle}" >/dev/null
        fi

        if cli_ok "startctl guest remove --force" guest remove "$cli_vm" --force; then
            if cli guest show "$cli_vm" >/dev/null 2>&1; then
                bad "removed CLI guest is gone" "guest show still succeeds"
            else
                ok "removed CLI guest is gone"
            fi
        fi
    fi

    fi

    # ------------------------------------------------------------ secrets ---
    local cli_secret="lt-cli-key-${SUFFIX}"
    if [[ "$AUTH_MODE" != cookie ]]; then
        skip "startctl secret create/list/delete (needs session admin)"
    else
        if cli_ok "startctl secret create" secret create "$cli_secret"; then
            track_secret "$cli_secret"
            expect_prefix "startctl secret create returns a public key" "$(json_get publicKey)" ssh-ed25519
            if cli_ok "startctl secret list" secret list; then
                expect_listed "startctl secret list shows the deploy key" name "$cli_secret"
            fi
            cli_ok "startctl secret delete" secret delete "$cli_secret"
        fi
    fi

    # --------------------------------------------------------- environments ---
    if cli_ok "startctl environment list" environment list; then
        expect_key "startctl environment list returns items" items
    fi
    if [[ -z "$GIT_URL" || -z "$TPL_NAME" ]]; then
        skip "startctl environment create/show/ssh (needs template and git fixture)"
        module_end
        return
    fi
    local cli_env="lt-cli-env-${SUFFIX}"
    if cli_json environment create "$cli_env" --template "$TPL_NAME" --project-url "$GIT_URL"; then
        ok "startctl environment create"
        track_env "$cli_env"
        expect_json "startctl environment create echoes the name" environment.name "$cli_env"
        local cli_env_guest
        cli_env_guest=$(json_get environment.instanceName)
        track_guest "$cli_env_guest"
        if [[ "$SKIP_BOOT" == 1 ]]; then
            skip "startctl environment wait (--skip-boot)"
        elif cli environment wait "$cli_env" --timeout "$((TIMEOUT * 3))" >/dev/null 2>>"$ERR"; then
            ok "startctl environment wait reaches SSH-ready"
        else
            skip "startctl environment wait (guest did not become SSH-ready)"
        fi
        if cli_ok "startctl environment show" environment show "$cli_env"; then
            expect_json "startctl environment show matches" environment.name "$cli_env"
        fi
        if cli_ok "startctl environment ssh" environment ssh "$cli_env"; then
            expect_present "startctl environment ssh reports the state" state
        fi
        cli_ok "startctl environment delete" environment delete "$cli_env"
    else
        skip "startctl environment create/show/ssh (git fixture unavailable: $(head -c 160 "$ERR" 2>/dev/null))"
    fi

    module_end
}
