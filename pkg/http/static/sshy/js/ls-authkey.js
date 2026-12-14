/*
 * LightStar WebSSH login: password or private-key authentication.
 *
 * SSHy authenticates interactively in the terminal by default. This file adds a
 * login card in front of the terminal with two methods:
 *   - password (the original SSH "password" method)
 *   - private key (SSH "publickey", signed locally by js/ls-sshkey.js)
 *
 * The private key never leaves the browser: only the public key blob and the
 * signature are sent through the existing end-to-end encrypted SSH channel.
 *
 * Load order matters: combinedJS.comb.js, ls-keyfix.js, ls-sshkey.js, then this
 * file. Everything here degrades to SSHy's terminal prompt when LSSSHKey is not
 * available (for example a browser without BigInt support).
 */
(function () {
    "use strict";

    var KEY = window.LSSSHKey;
    if (!KEY) {
        // No key support in this browser: leave SSHy's terminal login untouched.
        return;
    }
    // Guard against double execution (for example if a future SSHy bundle
    // accidentally includes this file as well).
    if (window.__lsAuthKeyLoaded) {
        return;
    }
    window.__lsAuthKeyLoaded = true;

    /* ------------------------------------------------------------------ *
     * Texts
     * ------------------------------------------------------------------ */

    var LANGUAGES = {
        zh: {
            title: "LightStar WebSSH",
            subtitle: "实例登录",
            user: "用户名",
            password: "密码",
            key: "私钥",
            passwordPlaceholder: "实例用户的密码",
            chooseKey: "选择私钥文件",
            keyPlaceholder: "或在此粘贴私钥内容：-----BEGIN OPENSSH PRIVATE KEY-----",
            connect: "连接",
            connecting: "认证中…",
            hint: "私钥仅在本页内存中用于签名，不会发送到服务器。支持 Ed25519 / RSA 的 OpenSSH、PKCS#1、PKCS#8 格式；暂不支持带口令的私钥。",
            keyLoaded: "已读取 {name} 密钥（{bits} 位）· {fingerprint}",
            keyEmpty: "尚未选择私钥",
            keyReading: "正在读取私钥文件…",
            keyFileError: "读取私钥文件失败",
            errUser: "请输入用户名",
            errPassword: "请输入密码",
            errKey: "请选择私钥文件或粘贴私钥内容",
            disconnected: "已断开",
            tooMany: "认证失败次数过多，连接已断开",
            keyDenied: "私钥认证被拒绝，该公钥可能未加入实例的 authorized_keys",
            keyDisabled: "服务器未启用公钥登录",
            passwordDenied: "用户名或密码错误",
            passwordDisabled: "服务器未启用密码登录，请改用私钥",
            allowed: "服务器允许的方式：{methods}",
            banner: "服务器提示",
            errEmpty: "请选择私钥文件或粘贴私钥内容",
            errPublicKey: "这是公钥，请选择对应的私钥（文件名不带 .pub 后缀）",
            errPassphrase: "该私钥带口令保护，当前版本仅支持未加密的私钥",
            errUnsupported: "不支持的私钥格式，请使用 Ed25519 或 RSA 私钥",
            errECDSA: "暂不支持 ECDSA 密钥，请使用 Ed25519 或 RSA 私钥",
            errCorrupt: "私钥内容无法解析，请确认文件完整",
            errMismatch: "私钥与公钥数据不一致",
            errSession: "SSH 会话尚未完成密钥交换",
            errGeneric: "私钥解析失败",
            connectFailed: "终端连接失败，请确认实例可达并刷新重试；会话过期时请重新登录 Dashboard",
            terminalLogin: "改用终端交互登录"
        },
        en: {
            title: "LightStar WebSSH",
            subtitle: "Guest login",
            user: "Username",
            password: "Password",
            key: "Private key",
            passwordPlaceholder: "Password of the guest user",
            chooseKey: "Choose key file",
            keyPlaceholder: "or paste a private key: -----BEGIN OPENSSH PRIVATE KEY-----",
            connect: "Connect",
            connecting: "Authenticating…",
            hint: "The key is used to sign locally and never leaves this page. Ed25519 / RSA keys in OpenSSH, PKCS#1 or PKCS#8 format are supported; passphrase protected keys are not.",
            keyLoaded: "{name} key ({bits} bits) · {fingerprint}",
            keyEmpty: "No key selected",
            keyReading: "Reading key file…",
            keyFileError: "Failed to read the key file",
            errUser: "Enter a username",
            errPassword: "Enter a password",
            errKey: "Choose a key file or paste a private key",
            disconnected: "Disconnected",
            tooMany: "Too many failed authentication attempts, connection closed",
            keyDenied: "Public key authentication was rejected; the key may not be in the guest's authorized_keys",
            keyDisabled: "The server does not allow public key authentication",
            passwordDenied: "Invalid username or password",
            passwordDisabled: "The server does not allow password authentication, use a private key",
            allowed: "Server allows: {methods}",
            banner: "Server message",
            errEmpty: "Choose a key file or paste a private key",
            errPublicKey: "This is a public key, choose the matching private key file",
            errPassphrase: "This key is passphrase protected; only unencrypted keys are supported",
            errUnsupported: "Unsupported key format, use an Ed25519 or RSA private key",
            errECDSA: "ECDSA keys are not supported, use an Ed25519 or RSA private key",
            errCorrupt: "The private key could not be parsed",
            errMismatch: "The private and public key do not match",
            errSession: "The SSH session is not ready yet",
            errGeneric: "Failed to parse the private key",
            connectFailed: "Could not open the terminal; check that the guest is reachable and reload. Sign in again if the session expired",
            terminalLogin: "Use the interactive terminal login"
        }
    };

    var locale = (navigator.language || navigator.userLanguage || "en").toLowerCase()
        .indexOf("zh") === 0 ? "zh" : "en";
    var T = LANGUAGES[locale];
    // The manager opens this page with node=<name>; show the manager brand
    // there and keep the LightStar brand for the node dashboard.
    if (new URLSearchParams(window.location.search).get("node")) {
        T.title = "PolarStar WebSSH";
    }

    function text(template, values) {
        var out = template;
        for (var name in values) {
            if (Object.prototype.hasOwnProperty.call(values, name)) {
                out = out.split("{" + name + "}").join(values[name]);
            }
        }
        return out;
    }

    /* ------------------------------------------------------------------ *
     * State and DOM references
     * ------------------------------------------------------------------ */

    var state = {
        method: "password",
        ready: false,        // kex done, the server expects a userauth request
        submitted: false,    // the user pressed Connect at least once
        busy: false,         // a request is in flight
        authenticated: false,
        terminalMode: false,
        terminalPending: false,
        failures: 0,
        username: "",
        password: "",
        key: null,
        keyIndex: 0,
        keyText: ""
    };

    var dom = {};
    var LOGIN_METHODS = ["password", "key"];

    function byId(id) {
        return document.getElementById(id);
    }

    function errorText(err) {
        var code = err && err.code;
        var map = {
            EMPTY: "errEmpty",
            PUBLIC_KEY: "errPublicKey",
            PASSPHRASE: "errPassphrase",
            UNSUPPORTED_KEY: "errUnsupported",
            ECDSA_KEY: "errECDSA",
            CORRUPT: "errCorrupt",
            MISMATCH: "errMismatch",
            SESSION: "errSession"
        };
        if (code && map[code]) {
            return T[map[code]];
        }
        return T.errGeneric;
    }

    /* ------------------------------------------------------------------ *
     * Login card
     * ------------------------------------------------------------------ */

    function bind(element, event, handler) {
        if (element && element.addEventListener) {
            element.addEventListener(event, handler, false);
        }
    }

    function buildLogin() {
        var host = typeof target !== "undefined" && target ? target : "localhost:22";
        var wrapper = document.createElement("div");
        wrapper.id = "lsLogin";
        wrapper.className = "ls-login";
        wrapper.innerHTML =
            '<form class="ls-card" id="lsForm" autocomplete="off" spellcheck="false">' +
            '<div class="ls-head">' +
            '<div class="ls-brand">' + T.title + '</div>' +
            '<div class="ls-target">' + escapeHtml(host) + " · " + T.subtitle + '</div>' +
            '</div>' +
            '<label class="ls-label" for="lsUser">' + T.user + '</label>' +
            '<input class="ls-input" id="lsUser" type="text" name="username" autocomplete="username" spellcheck="false">' +
            '<div class="ls-tabs" role="tablist">' +
            '<button type="button" class="ls-tab is-active" data-method="password" role="tab" aria-selected="true">' + T.password + '</button>' +
            '<button type="button" class="ls-tab" data-method="key" role="tab" aria-selected="false">' + T.key + '</button>' +
            '</div>' +
            '<div class="ls-pane" data-pane="password">' +
            '<input class="ls-input" id="lsPassword" type="password" autocomplete="current-password" placeholder="' + T.passwordPlaceholder + '">' +
            '</div>' +
            '<div class="ls-pane" data-pane="key" hidden>' +
            '<div class="ls-file-row">' +
            '<label class="ls-file">' + T.chooseKey + '<input type="file" id="lsKeyFile"></label>' +
            '<span class="ls-key-info" id="lsKeyInfo">' + T.keyEmpty + '</span>' +
            '</div>' +
            '<textarea class="ls-textarea" id="lsKeyText" spellcheck="false" placeholder="' + T.keyPlaceholder + '"></textarea>' +
            '</div>' +
            '<div class="ls-notice" id="lsNotice" hidden></div>' +
            '<div class="ls-error" id="lsError" hidden></div>' +
            '<button class="ls-submit" id="lsConnect" type="submit">' + T.connect + '</button>' +
            '<div class="ls-hint">' + T.hint + '</div>' +
            '<div class="ls-footer"><a href="javascript:;" class="ls-link" id="lsTerminal">' + T.terminalLogin + '</a></div>' +
            '</form>';
        document.body.appendChild(wrapper);

        dom.login = wrapper;
        dom.form = byId("lsForm");
        dom.user = byId("lsUser");
        dom.password = byId("lsPassword");
        dom.keyText = byId("lsKeyText");
        dom.keyFile = byId("lsKeyFile");
        dom.keyInfo = byId("lsKeyInfo");
        dom.notice = byId("lsNotice");
        dom.error = byId("lsError");
        dom.connect = byId("lsConnect");
        dom.panes = wrapper.querySelectorAll(".ls-pane");
        dom.tabs = wrapper.querySelectorAll(".ls-tab");

        var preset = "";
        try {
            if (typeof readQueryVariable === "function") {
                preset = readQueryVariable("user", "") || "";
            }
        } catch (e) {
            preset = "";
        }
        if (!preset) {
            try {
                var match = /[?&]user=([^&#]*)/.exec(document.location.search || "");
                preset = match ? decodeURIComponent(match[1]) : "";
            } catch (e) {
                preset = "";
            }
        }
        dom.user.value = preset;
        dom.user.placeholder = "ubuntu";

        bind(dom.form, "submit", onSubmit);
        for (var i = 0; i < dom.tabs.length; i++) {
            bind(dom.tabs[i], "click", function (event) {
                switchMethod(event.currentTarget.getAttribute("data-method"));
            });
        }
        bind(dom.keyFile, "change", onKeyFile);
        bind(dom.keyText, "input", onKeyTextInput);
        bind(dom.keyText, "change", updateKeyInfo);
        bind(dom.password, "input", clearError);
        bind(dom.user, "input", clearError);
        bind(byId("lsTerminal"), "click", function (event) {
            if (event && event.preventDefault) {
                event.preventDefault();
            }
            useTerminalLogin();
        });
    }

    function escapeHtml(value) {
        return String(value).replace(/&/g, "&amp;").replace(/</g, "&lt;")
            .replace(/>/g, "&gt;").replace(/"/g, "&quot;");
    }

    function switchMethod(method) {
        if (LOGIN_METHODS.indexOf(method) < 0) {
            return;
        }
        state.method = method;
        for (var i = 0; i < dom.tabs.length; i++) {
            var active = dom.tabs[i].getAttribute("data-method") === method;
            dom.tabs[i].className = "ls-tab" + (active ? " is-active" : "");
            dom.tabs[i].setAttribute("aria-selected", active ? "true" : "false");
        }
        for (var j = 0; j < dom.panes.length; j++) {
            dom.panes[j].hidden = dom.panes[j].getAttribute("data-pane") !== method;
        }
        clearError();
        if (method === "password") {
            dom.password.focus();
        } else {
            (dom.keyText.value ? dom.keyText : dom.keyFile).focus();
        }
    }

    function setBusy(busy, label) {
        state.busy = busy;
        dom.connect.disabled = busy;
        dom.connect.textContent = busy ? (label || T.connecting) : T.connect;
    }

    function showError(message) {
        dom.error.textContent = message;
        dom.error.hidden = false;
    }

    function clearError() {
        dom.error.hidden = true;
        dom.error.textContent = "";
    }

    function showNotice(message) {
        dom.notice.textContent = message;
        dom.notice.hidden = false;
    }

    function showLogin() {
        if (!dom.login) {
            return;
        }
        dom.login.hidden = false;
        var focus = state.method === "key" ? dom.keyText : dom.password;
        if (!dom.user.value) {
            dom.user.focus();
        } else if (focus) {
            focus.focus();
        }
    }

    function hideLogin() {
        if (!dom.login) {
            return;
        }
        dom.login.hidden = true;
        if (window.term && term.focus) {
            try {
                term.focus();
            } catch (e) {
                // Ignore: some xterm builds throw when the element is detached.
            }
        }
    }

    /* ------------------------------------------------------------------ *
     * Key file handling
     * ------------------------------------------------------------------ */

    function onKeyFile() {
        var file = dom.keyFile.files && dom.keyFile.files[0];
        if (!file) {
            return;
        }
        if (typeof FileReader === "undefined") {
            showError(T.keyFileError);
            return;
        }
        dom.keyInfo.textContent = T.keyReading;
        clearError();
        var reader = new FileReader();
        reader.onload = function () {
            dom.keyText.value = String(reader.result || "");
            updateKeyInfo();
        };
        reader.onerror = function () {
            dom.keyInfo.textContent = T.keyEmpty;
            showError(T.keyFileError);
        };
        reader.readAsText(file);
    }

    var keyInfoTimer = null;

    function onKeyTextInput() {
        clearError();
        if (state.keyText !== dom.keyText.value) {
            state.key = null;
            state.keyIndex = 0;
        }
        if (keyInfoTimer) {
            clearTimeout(keyInfoTimer);
        }
        keyInfoTimer = setTimeout(updateKeyInfo, 200);
    }

    function updateKeyInfo() {
        var value = dom.keyText.value;
        state.keyText = value;
        if (!value.trim()) {
            state.key = null;
            dom.keyInfo.className = "ls-key-info";
            dom.keyInfo.textContent = T.keyEmpty;
            return;
        }
        try {
            state.key = KEY.parsePrivateKey(value);
            state.keyIndex = 0;
            dom.keyInfo.className = "ls-key-info is-ok";
            dom.keyInfo.textContent = text(T.keyLoaded, {
                name: state.key.name,
                bits: state.key.bits,
                fingerprint: state.key.fingerprint()
            });
            clearError();
        } catch (err) {
            state.key = null;
            dom.keyInfo.className = "ls-key-info is-bad";
            dom.keyInfo.textContent = errorText(err);
        }
    }

    /* ------------------------------------------------------------------ *
     * SSH authentication
     * ------------------------------------------------------------------ */

    function onSubmit(event) {
        if (event && event.preventDefault) {
            event.preventDefault();
        }
        if (state.busy || state.authenticated) {
            return;
        }
        clearError();
        var username = dom.user.value.trim();
        if (!username) {
            showError(T.errUser);
            dom.user.focus();
            return;
        }
        state.username = username;
        if (state.method === "password") {
            if (!dom.password.value) {
                showError(T.errPassword);
                dom.password.focus();
                return;
            }
            state.password = dom.password.value;
        } else {
            var value = dom.keyText.value;
            if (!value.trim()) {
                showError(T.errKey);
                dom.keyText.focus();
                return;
            }
            try {
                state.key = KEY.parsePrivateKey(value);
                state.keyIndex = 0;
            } catch (err) {
                showError(errorText(err));
                dom.keyText.focus();
                return;
            }
        }
        state.submitted = true;
        sendAuth();
    }

    // Called by the transport once the server accepted the "ssh-userauth"
    // service; from here on a userauth request may be sent.
    function sendAuth() {
        if (!state.ready || !state.submitted || state.busy || state.authenticated) {
            return;
        }
        if (!window.transport || !transport.auth) {
            return;
        }
        var auth = transport.auth;
        auth.termUsername = state.username;
        auth.termPassword = state.method === "password" ? state.password : undefined;
        auth.awaitingAuthentication = true;
        setBusy(true);
        try {
            if (state.method === "key") {
                var key = state.key;
                if (!key) {
                    throw new Error("no key");
                }
                var packet = KEY.buildUserAuthRequest({
                    username: state.username,
                    sessionId: window.SSHyClient.kex.sessionId,
                    key: key,
                    algorithm: key.algorithms[state.keyIndex]
                });
                transport.parceler.send(packet);
            } else {
                var message = new SSHyClient.Message();
                message.add_bytes(String.fromCharCode(SSHyClient.MSG_USERAUTH_REQUEST));
                message.add_string(state.username);
                message.add_string("ssh-connection");
                message.add_string("password");
                message.add_boolean(false);
                message.add_string(state.password);
                transport.parceler.send(message);
            }
        } catch (err) {
            auth.awaitingAuthentication = false;
            setBusy(false);
            showError(errorText(err));
        }
    }

    function onAuthFailure(self, message) {
        self.auth.awaitingAuthentication = false;
        setBusy(false);
        var allowed = [];
        try {
            allowed = new SSHyClient.Message(message.slice(1)).get_string()
                .split(",").filter(function (item) {
                    return item !== "";
                });
        } catch (e) {
            allowed = [];
        }
        // RFC 8332: fall back to the legacy ssh-rsa signature when the server
        // rejects rsa-sha2-256 (it may still accept the same key).
        if (state.method === "key" && state.key &&
            state.keyIndex + 1 < state.key.algorithms.length &&
            (allowed.length === 0 || allowed.indexOf("publickey") >= 0)) {
            state.keyIndex++;
            sendAuth();
            return;
        }
        state.failures++;
        if (state.failures >= 5) {
            showError(T.tooMany);
            setBusy(true, T.disconnected);
            try {
                transport.disconnect(11);
            } catch (e) {
                // The connection may already be gone.
            }
            return;
        }
        var detail = allowed.length ? "\n" + text(T.allowed, {methods: allowed.join(" / ")}) : "";
        if (state.method === "key") {
            if (allowed.length && allowed.indexOf("publickey") < 0) {
                // switchMethod() clears the error, so switch first.
                switchMethod("password");
                showError(T.keyDisabled + detail);
            } else {
                showError(T.keyDenied + detail);
            }
        } else if (allowed.length && allowed.indexOf("password") < 0) {
            switchMethod("key");
            showError(T.passwordDisabled + detail);
        } else {
            showError(T.passwordDenied + detail);
            dom.password.focus();
            dom.password.select();
        }
    }

    function onBanner(message) {
        try {
            var value = new SSHyClient.Message(message.slice(1)).get_string();
            value = value.replace(/\r\n/g, "\n").trim();
            if (value) {
                showNotice(T.banner + ": " + value);
            }
        } catch (e) {
            // Ignore malformed banners.
        }
    }

    /* ------------------------------------------------------------------ *
     * Socket health and the interactive fallback
     * ------------------------------------------------------------------ */

    // The terminal page shows transport errors in the terminal, which is hidden
    // behind the login card until authentication succeeds.
    var socketWatchTicks = 0;

    function watchSocket() {
        var socket = window.ws;
        if (socket && !socket.__lsWatched) {
            socket.__lsWatched = true;
            var onClose = socket.onclose;
            socket.onclose = function (event) {
                if (!state.authenticated) {
                    var reason = event && event.code ? " (code " + event.code + ")" : "";
                    if (state.terminalMode && !window.term) {
                        // The terminal was never created, bring the card back.
                        state.terminalMode = false;
                        state.terminalPending = false;
                        showLogin();
                    }
                    showError(T.connectFailed + reason);
                    setBusy(false);
                }
                if (onClose) {
                    try {
                        onClose.call(this, event);
                    } catch (e) {
                        // SSHy's close handler needs a live transport to print
                        // into the terminal; the login card already reported it.
                    }
                }
            };
            return;
        }
        if (!state.authenticated && ++socketWatchTicks < 300) {
            setTimeout(watchSocket, 100);
        }
    }

    // Escape hatch: fall back to SSHy's interactive login prompt.
    function showTerminal() {
        state.terminalPending = false;
        if (typeof window.startxtermjs === "function") {
            window.startxtermjs();
        }
    }

    function useTerminalLogin() {
        state.terminalMode = true;
        hideLogin();
        if (window.transport) {
            // termInit() needs the transport for the terminal settings.
            showTerminal();
        } else {
            // The websocket is still connecting; start the terminal once the
            // service is accepted (see ssh_connection below).
            state.terminalPending = true;
        }
    }

    /* ------------------------------------------------------------------ *
     * Hooks into SSHy
     * ------------------------------------------------------------------ */

    function patch() {
        var authProto = SSHyClient.auth.prototype;
        var originalConnection = authProto.ssh_connection;
        var originalSuccess = authProto.auth_success;

        // The transport calls ssh_connection() right after kex; hold the
        // request back until the user submitted the login card.
        authProto.ssh_connection = function () {
            if (state.terminalMode) {
                if (state.terminalPending || !window.term) {
                    showTerminal();
                }
                return originalConnection.call(this);
            }
            state.ready = true;
            if (!state.authenticated) {
                sendAuth();
            }
        };

        authProto.auth_success = function (success) {
            state.authenticated = true;
            state.password = "";
            state.key = null;
            state.keyText = "";
            if (dom.password) {
                dom.password.value = "";
            }
            if (dom.keyText) {
                dom.keyText.value = "";
            }
            if (dom.keyFile) {
                dom.keyFile.value = "";
            }
            hideLogin();
            originalSuccess.call(this, success);
        };

        var handlers = SSHyClient.Transport.prototype.handler_table;
        handlers[51] = function (self, message) {
            if (state.terminalMode) {
                self.auth.awaitingAuthentication = false;
                self.auth.authFailure();
                return;
            }
            onAuthFailure(self, message);
        };
        handlers[53] = function (self, message) {
            onBanner(message);
        };
    }

    // SSHy appends its settings panel with `document.body.innerHTML += ...` on
    // window load, which re-parses the body and would replace the login card
    // (and kill its listeners). Build the card after that work is done.
    function startLogin() {
        try {
            buildLogin();
            showLogin();
            watchSocket();
        } catch (err) {
            // Never leave the page stuck behind a half-built card: remove it and
            // fall back to SSHy's terminal login.
            if (window.console && window.console.error) {
                window.console.error("LightStar WebSSH login card failed", err);
            }
            if (dom.login && dom.login.parentNode) {
                dom.login.parentNode.removeChild(dom.login);
            }
            state.terminalMode = true;
        }
    }

    function boot() {
        if (!window.SSHyClient || !window.SSHyClient.Transport || !window.SSHyClient.auth) {
            setTimeout(boot, 25);
            return;
        }
        patch();
        if (document.readyState === "complete") {
            startLogin();
            return;
        }
        window.addEventListener("load", function () {
            setTimeout(startLogin, 0);
        }, false);
    }

    if (document.readyState === "loading") {
        document.addEventListener("DOMContentLoaded", boot, false);
    } else {
        boot();
    }
})();
