# SSH: HTML5 Based SSH Client

SSHy is a HTML5 SSHv2 web client implementing E2E encryption that runs well on modern web browsers.

## About

SSHy is a fast and responsive SSHv2 web client with end-to-end encryption supplied by [SJCL](https://github.com/bitwiseshiftleft/sjcl). SSHy implements a minimal subset of the SSHv2 protocol that provides and controls a pseudo-terminal. The terminal front-end interface is provided by [xterm.js](https://github.com/sourcelair/xterm.js/). Currently in use at https://linuxzoo.net , a non-functional preview is available at https://stuicey.github.io/SSHy/.

![](https://user-images.githubusercontent.com/6617743/28020759-5cb16a98-657d-11e7-8497-d493f90823f7.png)
![](https://user-images.githubusercontent.com/6617743/28020557-c342c0f0-657c-11e7-8f54-8216e9485b24.png)
## Features

* 8 Preset color schemes & Xresources upload and import
* UTF-8 Character support
* Automatic local echo detection
* Customisable terminal & font size
* Copy and Paste support for Chrome & Firefox
* Network Traffic Monitor

## Installation

Either copy or clone the repository into a directory being currently served by a web server and navigate to `index.html`.

Two versions of this project are supplied:
* `index.html` - The main page featuring a modal login container and modifiable destination IP.
* `wrapper.html` - A minimal wrapper intended for use with CGI builds. Features interactive terminal login and fixed destination IP. By default SSH-RSA is disabled on this version. To enable it comment out `	transport.settings.rsaCheckEnabled = false;` inside `wrapper.html`.

The required files are:
```
css/*
fonts/*
js/*
index.html OR wrapper.html
```

For best performance it is recommended to host a websocket proxy close to the traffic origin or destination. This can be done by modifying `wsproxyURL` near the top of `index.html` or `wrapper.html` to the IP or domain of a personal websocket proxy.

This project is intended to be used with [wsProxy](http://github.com/stuicey/wsproxy) provided as a submodule in `wsproxy/`. This application allows for IP multiplexing by appending the destination IP to the websocket proxy URI. More details on this application an be obtained from the related [README](https://github.com/stuicey/wsProxy/blob/master/README.md).

```
git submodule update --init --recursive
npm i -g  wsproxy/
wsproxy
```

Other websocket proxies such as [Websockify](https://github.com/novnc/Websockify) should be compatable with `wrapper.html`.

## Building

This project utilises the [Google Closure Compiler](https://github.com/google/closure-compiler) to minify and compile the JavaScript. The two versions `index.html` and `wrapper.html` can be either compiled manually or through [Atom build](https://atom.io/packages/build).

Index.html
```
java -jar closure-compiler.jar --js_output_file=js/combinedLibs.comb.js js/defines.js js/src/*.js js/*.js '!**.comb.js' '!**Client.js'
```

Wrapper.html
```
java -jar closure-compiler.jar --js_output_file=js/combinedJS.comb.js js/defines.js js/src/*.js js/*.js '!**.comb.js'
```

## Compatability

SSHy was designed to be compatable with a majority of SSHv2 servers. SSHy should be able to connect to any standardly configured SSHv2 server that has the following algorithms enabled:

```
diffie-hellman-group-exchange, diffie-hellman-group14, diffie-hellman-group1
ssh-rsa
aes128-ctr
hmac
```

Both SHA1 and SHA256 are supported for diffie-hellman and HMAC algorithms.

## LightStar additions

LightStar serves this client from `/static/sshy/index.html?target=host:port&user=<name>`
and keeps SSHy's end-to-end encryption: the SSH handshake runs in the browser and
the WebSocket proxy (`/ext/ws/proxy/...`) only forwards TCP bytes. Two local
additions live next to the upstream files and are loaded by `index.html` after
`combinedJS.comb.js`:

| File | Purpose |
| --- | --- |
| `js/ls-keyfix.js` | Input shim for xterm builds that create the helper textarea asynchronously (upstream SSHy drops every key, including Enter). |
| `js/ls-sshkey.js` | Dependency-free key parser and signer used for SSH "publickey" authentication. |
| `js/ls-authkey.js` | Login card with "Password" and "Private key" modes, plus an escape hatch back to SSHy's interactive terminal login. |
| `css/ls-login.css` | Styles for the login card (Material colours matching the default terminal theme). |

Private key login:

- Ed25519 and RSA keys are supported in OpenSSH (`BEGIN OPENSSH PRIVATE KEY`),
  PKCS#1 (`BEGIN RSA PRIVATE KEY`) and PKCS#8 (`BEGIN PRIVATE KEY`) formats.
- RSA keys sign with `rsa-sha2-256` (RFC 8332) and fall back to the legacy
  `ssh-rsa` signature when the server rejects it.
- The key is only read into page memory to sign the userauth request; the
  public key blob and the signature are the only values sent (through the
  encrypted SSH session). The key material is dropped after a successful login.
- Passphrase protected keys and ECDSA keys are not supported yet; the login card
  says so and explains what to do.
The `ls-*.js` files are loaded next to `combinedJS.comb.js` and must stay out of
that bundle (the page's `defer` order loads them separately), otherwise the
login card would be built twice.

`js/ls-sshkey.js` is independent of SSHy, so it is verified in Node.js:
  `node tests/sshy-auth.mjs` (RFC 8032 vectors, sha1/256/512, RSA signatures
  compared byte for byte with OpenSSL, key formats generated by `ssh-keygen`,
  and the generated SSH_MSG_USERAUTH_REQUEST packet).
