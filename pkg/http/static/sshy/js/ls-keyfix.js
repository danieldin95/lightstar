/*
 * LightStar compatibility shim for SSHy.
 *
 * Some xterm.js builds create the helper textarea asynchronously. SSHy then
 * assigns term.textarea.onkeydown while it is still undefined, the assignment
 * throws and the interactive login prompt stays without any keyboard handler
 * (Enter appears to do nothing). This shim attaches the same handler with
 * addEventListener and retries until the textarea exists.
 */
(function () {
    function sshyKeyHandler(e) {
        var term = window.term;
        var transport = window.transport;
        var ws = window.ws;
        if (!term || !term.textarea || !transport || !transport.auth || !ws) {
            return;
        }
        // Only handle keys while the terminal helper textarea is focused.
        if (document.activeElement !== term.textarea) {
            return;
        }
        // We replace SSHy's property handler on purpose: xterm.js stops
        // propagation for special keys (notably Enter) before a same-target
        // listener runs, which is why the login prompt never advanced.
        e.preventDefault();
        e.stopPropagation();
        if (transport.auth.failedAttempts >= 5 || transport.auth.awaitingAuthentication) {
            return;
        }
        var pressedKey = (e.char && e.char.length === 1) ? e.char : e.key;
        if (pressedKey.length > 1 && (e.altKey || e.ctrlKey || e.metaKey || e.shiftKey) &&
            pressedKey !== "Backspace") {
            return;
        }
        if (!transport.auth.authenticated) {
            if (e.altKey || e.ctrlKey || e.metaKey) {
                return;
            }
            if (pressedKey.length > 1 && e.keyCode !== 13 && e.keyCode !== 8) {
                return;
            }
            switch (e.keyCode) {
                case 8:
                    if (transport.auth.termPassword === undefined) {
                        if (transport.auth.termUsername.length > 0) {
                            if (typeof window.termBackspace === "function") {
                                window.termBackspace(term);
                            }
                            transport.auth.termUsername =
                                transport.auth.termUsername.slice(0, transport.auth.termUsername.length - 1);
                        }
                    } else {
                        transport.auth.termPassword =
                            transport.auth.termPassword.slice(0, transport.auth.termPassword.length - 1);
                    }
                    break;
                case 13:
                    if (transport.auth.termPassword === undefined) {
                        if (transport.auth.termUsername.length > 0) {
                            term.write("\n\rpassword: ");
                            transport.auth.termPassword = "";
                        } else {
                            term.write("\n\r" + transport.auth.hostname + " login: ");
                        }
                    } else if (transport.auth.termPassword.length > 0) {
                        term.write("\n\r");
                        transport.auth.ssh_connection();
                    } else {
                        term.write("\n\rpassword: ");
                    }
                    break;
                default:
                    if (transport.auth.termPassword === undefined) {
                        transport.auth.termUsername += pressedKey;
                        term.write(pressedKey);
                    } else {
                        transport.auth.termPassword += pressedKey;
                    }
            }
            return;
        }
        // Authenticated: forward the key to the remote shell.
        var command;
        if (pressedKey.length === 1 && (!(e.altKey || e.ctrlKey || e.metaKey) || (e.altKey && e.ctrlKey))) {
            command = pressedKey;
        } else if (pressedKey.length === 1 && e.shiftKey && e.ctrlKey) {
            if (e.key !== "V") {
                e.preventDefault();
                return;
            }
        } else if (term._evaluateKeyEscapeSequence) {
            command = term._evaluateKeyEscapeSequence(e).key;
        }
        if (transport.settings && transport.settings.localEcho) {
            transport.settings.parseKey(e);
        }
        if (command !== null && command !== undefined) {
            transport.expect_key(command);
        }
    }

    var documentBound = false;
    function attach() {
        var term = window.term;
        if (!term || !term.textarea) {
            return;
        }
        if (term.textarea.__lightstarKeyFix && documentBound) {
            return;
        }
        // Retire SSHy's property handler, which misses keys that xterm.js
        // consumes before same-target listeners (Enter).
        term.textarea.onkeydown = null;
        term.textarea.__lightstarKeyFix = true;
        if (!documentBound) {
            document.addEventListener("keydown", sshyKeyHandler, true);
            documentBound = true;
        }
    }

    // Some xterm builds attach their own handler again after init; keep ours
    // authoritative.
    setInterval(function () {
        if (window.term && window.term.textarea && typeof window.term.textarea.onkeydown === "function") {
            window.term.textarea.onkeydown = null;
        }
    }, 1000);

    window.addEventListener("load", function () {
        setTimeout(attach, 0);
        setTimeout(attach, 500);
        setTimeout(attach, 1500);
    });
    document.addEventListener("focusin", attach, true);
    setInterval(attach, 1000);
})();
