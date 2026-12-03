#!/usr/bin/env bash
# Sourced by tests/scenario.sh.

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
