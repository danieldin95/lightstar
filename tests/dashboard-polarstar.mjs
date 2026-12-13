// PolarStar dashboard: row selection and the per-page batch bar, confirmation
// dialogs, per-node request fan-out and the partial-failure summary for an
// administrator, then the read-only guest shell (no Users tab, no write entry,
// data views still readable and no admin-only API calls). Uses a local mock
// manager API with the repository's real page and jQuery/Bootstrap assets, so
// no LightStar service or libvirt is required.
// Node.js 22+ and Chrome/Chromium; override its path with LIGHTSTAR_TEST_CHROME
// (add LIGHTSTAR_TEST_CHROME_NO_SANDBOX=1 when the sandbox forbids Chrome's own).
import assert from "node:assert/strict";
import {spawn} from "node:child_process";
import {existsSync} from "node:fs";
import {mkdtemp, readFile, rm} from "node:fs/promises";
import {createServer} from "node:http";
import {tmpdir} from "node:os";
import {dirname, extname, resolve} from "node:path";
import {fileURLToPath} from "node:url";

const root = resolve(dirname(fileURLToPath(import.meta.url)), "../pkg/http/static");
const shell = resolve(root, "ui/polarstar.html");
const shellText = await readFile(shell, "utf8");
const chromePath = process.env.LIGHTSTAR_TEST_CHROME || [
    "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
    "/usr/bin/google-chrome", "/usr/bin/chromium", "/usr/bin/chromium-browser",
].find(existsSync);
assert(chromePath, "Set LIGHTSTAR_TEST_CHROME to a Chrome/Chromium executable");

const meta = () => ({generatedAt: new Date().toISOString(), partial: false});

// polarstar.html is a Go html/template. The mock reproduces only what the
// shell needs: the placeholders and the admin-only Users tab guard, so the
// same file can be served to an administrator or to a read-only guest.
function renderShell(role) {
    const admin = role === "admin";
    let html = shellText.replace(
        /\{\{\s*if eq \.User\.Type "admin"\s*\}\}([\s\S]*?)\{\{\s*end\s*\}\}/g,
        (_, block) => (admin ? block : ""));
    return html
        .replaceAll("{{.User.Name}}", admin ? "admin" : "guest")
        .replaceAll("{{.User.Type}}", role)
        .replaceAll("{{.User.ScopeAttr}}", "")
        .replaceAll("{{.User.GroupAttr}}", "")
        .replaceAll("{{.Version.Version}}", "test");
}
const guests = [
    {node: "node-a", uuid: "g-1", name: "db-1", state: "shutoff", maxCpu: 2, maxMem: 1024, owner: "admin"},
    {node: "node-b", uuid: "g-2", name: "web-1", state: "shutoff", maxCpu: 2, maxMem: 2048, owner: "admin"},
    {node: "node-a", uuid: "g-3", name: "cache-1", state: "running", maxCpu: 4, maxMem: 4096, owner: "admin"},
];
const networks = [
    {node: "node-a", name: "net-a", state: "active", bridge: "virbr0", mode: "nat", type: "nat", address: "192.168.122.1"},
    {node: "node-b", name: "net-b", state: "inactive", bridge: "virbr1", mode: "bridge", type: "bridge"},
];
const datastores = [
    {node: "node-a", name: "store-a", type: "dir", state: "running", capacity: 1000, available: 400, allocation: 600},
    {node: "node-b", name: "store-b", type: "dir", state: "running", capacity: 2000, available: 1500, allocation: 500},
];
const environments = [
    {node: "node-a", name: "env-1", owner: "alice", template: "ubuntu-24.04",
        project: {url: "https://github.com/acme/repo", ref: "main"}, instance: "g-1", instanceName: "db-1",
        createdAt: "2026-12-13T10:00:00+08:00"},
    {node: "node-b", name: "env-2", owner: "bob", template: "rocky-9",
        project: {url: "git@github.com:acme/repo.git"}, instance: "", instanceName: "",
        createdAt: "2026-12-13T11:00:00+08:00"},
];
const chromeFlags = process.env.LIGHTSTAR_TEST_CHROME_NO_SANDBOX ? ["--no-sandbox"] : [];
const requests = [];
const mime = {".js": "text/javascript", ".css": "text/css", ".json": "application/json",
    ".svg": "image/svg+xml", ".png": "image/png", ".woff2": "font/woff2", ".html": "text/html"};

function reply(res, value, status = 200) {
    res.writeHead(status, {"Content-Type": "application/json"});
    res.end(JSON.stringify(value));
}

const server = createServer(async (req, res) => {
    const url = new URL(req.url, "http://127.0.0.1");
    const pathname = url.pathname;
    // The guest scenario loads the same shell under /guest; its cookie keeps
    // the API handlers aligned with the shell that was rendered.
    const role = /(?:^|;\s*)polarstar-role=guest(?:;|$)/.test(req.headers.cookie || "") ? "guest" : "admin";
    const guestShell = pathname === "/guest" || pathname.startsWith("/guest/");
    if (pathname === "/__requests") {
        reply(res, requests);
        return;
    }
    if (pathname.startsWith("/static/")) {
        const path = resolve(root, "." + pathname.slice(7));
        if (!path.startsWith(root + "/")) {
            res.writeHead(403).end();
            return;
        }
        try {
            const content = await readFile(path);
            res.writeHead(200, {"Content-Type": mime[extname(path)] || "application/octet-stream"});
            res.end(content);
        } catch {
            res.writeHead(404).end();
        }
        return;
    }
    let body = "";
    req.on("data", (chunk) => { body += chunk; });
    await new Promise((done) => req.on("end", done));
    requests.push({method: req.method, path: pathname + url.search, body, role});
    // Users and access tokens stay administrator-only; a read-only guest must
    // never probe them (the UI hides the page and the users counter).
    if (role === "guest" && (pathname === "/api/user" || pathname === "/api/v1/token")) {
        reply(res, {error: {code: "forbidden", message: "administrator access required"}}, 403);
        return;
    }
    if (req.method !== "GET") {
        // One datastore and one volume removal fail so the partial-failure
        // summary can be verified on both tables.
        if (pathname.includes("/datastores/store-b")) {
            reply(res, {error: {code: "datastore_delete_failed", message: "pool is in use"}}, 500);
            return;
        }
        if (pathname.includes("/volumes/vol-2")) {
            reply(res, {error: {code: "volume_in_use", message: "volume in use"}}, 409);
            return;
        }
        reply(res, {code: 0, message: "success"});
        return;
    }
    if (pathname === "/api/v1/cluster/datastores/store-a") {
        reply(res, {name: "store-a", type: "dir", state: "running", capacity: 1000,
            available: 400, allocation: 600, uuid: "ds-a", source: "/lightstar/datastore/01", autostart: false});
        return;
    }
    if (pathname === "/api/v1/cluster/datastores/store-a/stats") {
        reply(res, {points: [], start: 0, end: 0, step: 30});
        return;
    }
    if (pathname === "/api/v1/cluster/datastores/store-a/volumes") {
        if (url.searchParams.get("directory") === "dir-1") {
            reply(res, {metadata: meta(), items: [
                {name: "nested.img", type: "file", capacity: 104857600, allocation: 52428800},
            ]});
            return;
        }
        reply(res, {metadata: meta(), items: [
            {name: "dir-1", type: "dir"},
            {name: "vol-1", type: "file", capacity: 104857600, allocation: 52428800},
            {name: "vol-2", type: "file", capacity: 209715200, allocation: 104857600},
        ]});
        return;
    }
    switch (pathname) {
    case "/api/v1/cluster/instances/g-1":
        reply(res, {
            node: "node-a", uuid: "g-1", name: "db-1", state: "shutoff",
            maxCpu: 2, maxMem: 1048576, owner: "admin", title: "database",
            type: "qemu", arch: "x86_64", createdAt: "2026-12-13T10:00:00+08:00",
            disks: [{name: "/lightstar/datastore/01/db-1.img", source: "/lightstar/datastore/01/db-1.img",
                bus: "virtio", device: "disk", format: "qcow2", addrType: "pci",
                addrBus: 0, addrSlot: 4, addrFunc: 0,
                volume: {capacity: 1073741824, allocation: 536870912}}],
            interfaces: [{seq: "0", address: "52:54:00:00:00:01", network: "net-a",
                type: "network", model: "virtio", ipAddr: "192.168.122.10"}],
            graphics: [],
        });
        return;
    case "/api/v1/cluster/instances/g-1/snapshots":
        reply(res, {metadata: meta(), items: [
            {name: "clean", state: "shutoff", isCurrent: true, uptime: "—"},
        ]});
        return;
    case "/api/v1/cluster/instances/g-1/usage":
        reply(res, {items: [{cpu: 12.5, memUsed: 524288, memTotal: 1048576}]});
        return;
    case "/api/v1/cluster/networks/net-a":
        reply(res, {node: "node-a", name: "net-a", state: "active", bridge: "virbr0",
            mode: "nat", type: "nat", address: "192.168.122.1", prefix: "24",
            uuid: "net-a-uuid", autostart: true});
        return;
    case "/api/v1/cluster/networks/net-a/ports":
        reply(res, {metadata: meta(), items: [
            {domain: {name: "db-1"}, device: "vnet0", address: "52:54:00:00:00:01",
                ipaddr: "192.168.122.10", model: "virtio", type: "network", source: "virbr0"},
        ]});
        return;
    case "/api/v1/cluster/networks/net-a/leases":
        reply(res, {metadata: meta(), items: [
            {ipAddr: "192.168.122.10", mac: "52:54:00:00:00:01", hostname: "db-1", prefix: 24, type: 0},
        ]});
        return;
    case "/api/v1/cluster/networks/net-a/stats":
        reply(res, {ports: {total: 1, active: 1}, leases: {used: 1, pool: 100},
            rx: 1024, tx: 2048, points: [], start: 0, end: 0, step: 30});
        return;
    case "/api/v1/cluster/environments/env-1":
        reply(res, {managed: true, name: "env-1", node: "node-a", owner: "alice",
            template: "ubuntu-24.04", state: "ready", taskId: "t-1", clone: "linked",
            createdAt: "2026-12-13T10:00:00+08:00",
            project: {url: "https://github.com/acme/repo", ref: "main", path: "/srv/app"},
            members: [{name: "db-1", node: "node-a", template: "ubuntu-24.04",
                clone: "linked", state: "shutoff", instance: "g-1", instanceName: "db-1"}]});
        return;
    case "/api/v1/cluster/tasks/t-1":
        reply(res, {id: "t-1", state: "done", progress: 100});
        return;
    case "/api/v1/cluster/instances":
        reply(res, {metadata: meta(), items: guests});
        return;
    case "/api/v1/cluster/networks":
        reply(res, {metadata: meta(), items: networks});
        return;
    case "/api/v1/cluster/datastores":
        reply(res, {metadata: meta(), items: datastores});
        return;
    case "/api/v1/cluster/environments":
        reply(res, {metadata: meta(), items: environments});
        return;
    case "/api/v1/nodes":
        reply(res, {items: [
            {name: "node-a", status: {state: "ready"}},
            {name: "node-b", status: {state: "ready"}},
        ]});
        return;
    case "/api/v1/cluster/health":
        reply(res, {});
        return;
    case "/api/v1/cluster/templates":
        reply(res, {items: [
            {node: "node-a", name: "ubuntu-24.04", image: "ubuntu", version: "v1",
                defaultCpu: 2, defaultMem: 2048, protected: false},
            {node: "node-b", name: "rocky-9", image: "rocky", version: "v1",
                defaultCpu: 4, defaultMem: 4096, protected: true},
        ]});
        return;
    case "/api/v1/cluster/images":
        reply(res, {items: [
            {node: "node-a", name: "ubuntu", datastore: "datastore@01", file: "ubuntu.img",
                format: "qcow2", size: 104857600},
        ]});
        return;
    case "/api/v1/cluster/secrets":
        reply(res, {items: [
            {node: "node-a", name: "ci-key", type: "ssh_deploy_key",
                fingerprint: "SHA256:abc", createdAt: "2026-12-13T10:00:00+08:00"},
        ]});
        return;
    case "/api/v1/cluster/node-tasks":
        reply(res, {items: [
            {node: "node-a", id: "t-1", op: "environment.create", target: "env-1",
                state: "done", progress: 100, createdAt: "2026-12-13T10:00:00+08:00"},
        ]});
        return;
    case "/api/user":
        reply(res, {items: [
            {name: "admin", type: "admin", authVersion: "v1"},
            {name: "bob", type: "guest", authVersion: "v1", instances: ["g-1"]},
        ]});
        return;
    case "/api/v1/token":
        reply(res, {items: [
            {id: "t-1", name: "cluster-ci", user: "admin", scopes: ["cluster:r"],
                groups: ["cluster-read"], createdAt: "2026-12-13T10:00:00Z"},
        ], total: 1});
        return;
    case "/api/health":
        res.writeHead(200).end("ok");
        return;
    }
    const headers = {"Content-Type": "text/html; charset=utf-8"};
    if (guestShell) {
        headers["Set-Cookie"] = "polarstar-role=guest; Path=/";
    }
    res.writeHead(200, headers);
    res.end(renderShell(guestShell ? "guest" : role));
});

const profile = await mkdtemp(resolve(tmpdir(), "polarstar-batch-"));
let chrome, ws;
let browserErrors = 0;
try {
    await new Promise((done) => server.listen(0, "127.0.0.1", done));
    const url = `http://127.0.0.1:${server.address().port}/#/guests`;
    const guestUrl = `http://127.0.0.1:${server.address().port}/guest/#/guests`;
    chrome = spawn(chromePath, ["--headless=new", "--disable-gpu", ...chromeFlags, "--no-first-run",
        "--no-default-browser-check", "--remote-debugging-port=0",
        "--remote-debugging-address=127.0.0.1", "--disable-background-networking",
        `--user-data-dir=${profile}`, "about:blank"], {stdio: ["ignore", "ignore", "pipe"]});
    const endpoint = await new Promise((done, fail) => {
        const timeout = setTimeout(() => fail(new Error("Chrome startup timed out")), 15000);
        let output = "";
        chrome.once("error", (error) => { clearTimeout(timeout); fail(error); });
        chrome.stderr.on("data", (chunk) => {
            output += chunk;
            const match = output.match(/DevTools listening on (ws:\/\/[^\s]+)/);
            if (match) { clearTimeout(timeout); done(match[1]); }
        });
    });
    ws = new WebSocket(endpoint);
    await new Promise((done, fail) => { ws.onopen = done; ws.onerror = fail; });
    let serial = 0;
    const pending = new Map();
    ws.onmessage = ({data}) => {
        const message = JSON.parse(data);
        if (message.method === "Runtime.exceptionThrown") {
            browserErrors += 1;
            console.error("Browser error:", message.params.exceptionDetails.exception?.description ||
                message.params.exceptionDetails.text);
        }
        const entry = pending.get(message.id);
        if (!entry) return;
        pending.delete(message.id);
        clearTimeout(entry.timeout);
        if (message.error) entry.fail(new Error(JSON.stringify(message.error)));
        else entry.done(message.result);
    };
    const send = (method, params = {}, sessionId) => new Promise((done, fail) => {
        const id = ++serial;
        const timeout = setTimeout(() => { pending.delete(id); fail(new Error(method + " timed out")); }, 15000);
        pending.set(id, {done, fail, timeout});
        ws.send(JSON.stringify({id, method, params, sessionId}));
    });
    const {targetId} = await send("Target.createTarget", {url: "about:blank"});
    const {sessionId} = await send("Target.attachToTarget", {targetId, flatten: true});
    await send("Runtime.enable", {}, sessionId);
    const evaluate = async (expression) => {
        const result = await send("Runtime.evaluate", {
            expression, awaitPromise: true, returnByValue: true}, sessionId);
        if (result.exceptionDetails) throw new Error(JSON.stringify(result.exceptionDetails));
        return result.result.value;
    };
    const waitFor = (expression) => evaluate(`(async () => {
        const deadline = Date.now() + 10000;
        for (;;) {
            let ready = false;
            try { ready = !!(${expression}); } catch (e) { ready = false; }
            if (ready) return true;
            if (Date.now() > deadline) throw new Error('Timed out: ' + ${JSON.stringify(expression)});
            await new Promise((resolve) => setTimeout(resolve, 25));
        }
    })()`);
    const check = async (name, expression) => {
        assert.equal(await evaluate(expression), true, name);
        console.log("PASS " + name);
    };
    const click = (selector) => evaluate(`document.querySelector(${JSON.stringify(selector)}).click()`);
    const waitRequests = async (predicate, label) => {
        const deadline = Date.now() + 10000;
        for (;;) {
            const list = await evaluate("fetch('/__requests').then((r) => r.json())");
            if (predicate(list)) return list;
            if (Date.now() > deadline) {
                throw new Error("Timed out waiting for " + label + ": " + JSON.stringify(list));
            }
            await new Promise((done) => setTimeout(done, 50));
        }
    };
    const count = (list, method, part) => list.filter((item) =>
        item.method === method && item.path.includes(part)).length;
    const toastText = "($('#lightstar-toast').text() || '')";

    await send("Emulation.setDeviceMetricsOverride",
        {width: 1440, height: 1000, deviceScaleFactor: 1, mobile: false}, sessionId);
    await send("Page.navigate", {url}, sessionId);
    await waitFor("$('#table-body .js-row').length === 3");

    await check("bulk bar is hidden until a row is selected", `
        $('#batch-bar').hasClass('d-none') && $('#batch-count').text() === '0 selected'`);

    await click("#on-all");
    await check("select-all takes the visible page", `
        $('#table-body .js-select:checked').length === 3 &&
        $('#batch-count').text() === '3 selected' && !$('#batch-bar').hasClass('d-none')`);
    await click("#on-all");
    await check("select-all can clear the page", `
        $('#table-body .js-select:checked').length === 0 && $('#batch-bar').hasClass('d-none')`);

    await evaluate(`$('#table-body .js-select').eq(0).prop('checked', true).trigger('change');
        $('#table-body .js-select').eq(1).prop('checked', true).trigger('change')`);
    await check("actions follow the selected states", `
        $('#batch-count').text() === '2 selected' &&
        !$('[data-batch-action=start]').prop('disabled') &&
        $('[data-batch-action=shutdown]').prop('disabled') &&
        !$('[data-batch-action=delete]').prop('disabled')`);
    await check("partial selection marks the header indeterminate", `
        $('#on-all').prop('indeterminate') === true && $('#on-all').prop('checked') === false`);

    await click('[data-batch-action=start]');
    let list = await waitRequests((value) => value.filter((item) => item.method === "POST").length === 2, "two start actions");
    {
        const posts = list.filter((item) => item.method === "POST");
        assert.equal(posts.length, 2, "two start actions");
        for (const post of posts) {
            const body = JSON.parse(post.body);
            assert.equal(body.action, "start", post.path);
            assert.match(post.path, /\/cluster\/instances\/(g-1|g-2)\/action/);
            assert.ok(["node-a", "node-b"].includes(body.node), post.body);
        }
    }
    console.log("PASS bulk start posts one action per selected guest");
    await waitFor("$('#lightstar-toast').text().includes('2 succeeded, 0 failed') && $('#batch-bar').hasClass('d-none')");
    console.log("PASS bulk result summary is shown and the selection is cleared");

    await evaluate(`$('#table-body .js-select').eq(2).prop('checked', true).trigger('change')`);
    await check("force off is offered for the running guest only", `
        !$('[data-batch-action=destroy]').prop('disabled') && $('[data-batch-action=start]').prop('disabled')`);
    await click('[data-batch-action=destroy]');
    await waitFor("$('#confirm-modal').hasClass('show')");
    await check("the confirmation names the batch target", `$('#confirm-modal').text().includes('1 × cache-1')`);
    await click('#confirm-modal [name=finish-btn]');
    list = await waitRequests((value) => value.filter((item) => item.method === "POST").length === 3, "destroy action");
    {
        const hit = list.filter((item) => item.method === "POST").find((item) =>
            item.path.includes("/instances/g-3/action") && JSON.parse(item.body).action === "destroy");
        assert.ok(hit, "confirmed force off did not post destroy: " + JSON.stringify(list));
    }
    console.log("PASS confirmed force off posts the destroy action");

    await evaluate(`$('#table-body .js-select').eq(0).prop('checked', true).trigger('change')`);
    await evaluate(`$('#filter').val('db').trigger('input')`);
    await check("filtering drops the selection", `
        $('#batch-bar').hasClass('d-none') && $('#table-body .js-row').length === 1`);

    await evaluate("location.hash = '#/networks'");
    await waitFor("$('#table-body .js-row').length === 2 && location.hash === '#/networks'");
    await evaluate(`$('#table-body .js-select').eq(1).prop('checked', true).trigger('change')`);
    await check("network bulk actions follow the state", `
        !$('[data-batch-action=start]').prop('disabled') && $('[data-batch-action=stop]').prop('disabled')`);
    await click('[data-batch-action=start]');
    list = await waitRequests((tally) => count(tally, "POST", "/networks/net-b/action") === 1, "network start");
    {
        const hit = list.filter((item) => item.method === "POST").find((item) =>
            item.path.includes("/networks/net-b/action") && JSON.parse(item.body).action === "start");
        assert.ok(hit, "network start was not forwarded: " + JSON.stringify(list));
    }
    console.log("PASS network start is forwarded");

    await evaluate(`$('#table-body .js-select').eq(0).prop('checked', true).trigger('change')`);
    await click('[data-batch-action=delete]');
    await waitFor("$('#confirm-modal').hasClass('show')");
    await click('#confirm-modal [name=finish-btn]');
    list = await waitRequests((tally) => count(tally, "DELETE", "/networks/net-a") === 1, "network delete");
    {
        const hit = list.filter((item) => item.method === "DELETE").find((item) =>
            item.path.includes("/networks/net-a?node=node-a"));
        assert.ok(hit, "network delete was not forwarded: " + JSON.stringify(list));
    }
    console.log("PASS network delete is forwarded with the owning node");

    await evaluate("location.hash = '#/datastores'");
    await waitFor("$('#table-body .js-row').length === 2 && location.hash === '#/datastores'");
    await click("#on-all");
    await click('[data-batch-action=delete]');
    await waitFor("$('#confirm-modal').hasClass('show')");
    await check("the datastore confirmation lists both pools", `$('#confirm-modal').text().includes('2 × store-a, store-b')`);
    await click('#confirm-modal [name=finish-btn]');
    list = await waitRequests((tally) => tally.filter((item) => item.method === "DELETE").length === 3, "datastore deletes");
    {
        const paths = list.filter((item) => item.method === "DELETE").map((item) => item.path);
        assert.ok(paths.some((path) => path.includes("/datastores/store-a?node=node-a")), JSON.stringify(paths));
        assert.ok(paths.some((path) => path.includes("/datastores/store-b?node=node-b")), JSON.stringify(paths));
    }
    console.log("PASS datastore deletes are forwarded per node");
    await waitFor(`${toastText}.includes('1 succeeded, 1 failed') && ${toastText}.includes('pool is in use')`);
    console.log("PASS partial failures are summarised with the first error");

    // Datastore detail: the volume tab has its own selection and batch delete.
    await evaluate("location.hash = '#/datastores/node-a/store-a'");
    await waitFor("$('#ds-volume-body tr[data-volume]').length === 3");
    await check("the volume batch bar starts hidden", `$('#ds-volume-batch').hasClass('d-none')`);
    await click("#ds-volume-all");
    await check("volume select-all drives the batch bar", `
        $('#ds-volume-count').text() === '3 selected' &&
        $('#ds-volume-body .js-volume-select:checked').length === 3 &&
        !$('#ds-volume-delete').prop('disabled')`);
    await click("#ds-volume-delete");
    await waitFor("$('#confirm-modal').hasClass('show')");
    await check("the volume confirmation lists the batch", `$('#confirm-modal').text().includes('3 × dir-1, vol-1, vol-2')`);
    await click('#confirm-modal [name=finish-btn]');
    list = await waitRequests((tally) => {
        const paths = tally.filter((item) => item.method === "DELETE").map((item) => item.path);
        return paths.some((path) => path.includes("/volumes/vol-1?")) &&
            paths.some((path) => path.includes("/volumes/vol-2?"));
    }, "volume deletes");
    {
        const paths = list.filter((item) => item.method === "DELETE").map((item) => item.path);
        assert.ok(paths.some((path) => path.includes("/datastores/store-a/volumes/vol-1?node=node-a")), JSON.stringify(paths));
        assert.ok(paths.some((path) => path.includes("/datastores/store-a/volumes/vol-2?node=node-a")), JSON.stringify(paths));
    }
    console.log("PASS volume deletes are forwarded per node");
    await waitFor(`${toastText}.includes('1 succeeded, 1 failed') && ${toastText}.includes('volume in use')`);
    console.log("PASS volume partial failures are summarised");
    await waitFor("$('#ds-volume-batch').hasClass('d-none')");

    // Directory volumes are navigable: open dir-1, see its child, then Up.
    await waitFor("$('#ds-volume-body tr[data-volume]').length === 3");
    await click('#ds-volume-body .js-volume-open[data-dir="dir-1"]');
    await waitFor("$('#ds-volume-body tr[data-volume]').length === 1 && $('#ds-volume-body').text().includes('nested.img')");
    await check("directory volume opens and lists its children", `
        $('#ds-volume-path').text().includes('dir-1') && $('#ds-volume-up').prop('disabled') === false`);
    const volumeRequests = await waitRequests(
        (items) => items.some((item) => item.path.includes("/datastores/store-a/volumes?node=node-a&directory=dir-1")),
        "directory volume listing");
    assert.ok(volumeRequests.some((item) =>
        item.path.includes("/datastores/store-a/volumes?node=node-a&directory=dir-1")), JSON.stringify(volumeRequests));
    await click("#ds-volume-up");
    await waitFor("$('#ds-volume-body tr[data-volume]').length === 3");
    await check("Up returns to the datastore root", `
        $('#ds-volume-path').text().includes('Root') && $('#ds-volume-up').prop('disabled') === true`);
    // Clicking anywhere on the directory row (not just the name) also opens it.
    await click('#ds-volume-body tr[data-dir="dir-1"] td:nth-child(4)');
    await waitFor("$('#ds-volume-body tr[data-volume]').length === 1 && $('#ds-volume-body').text().includes('nested.img')");
    await check("clicking the directory row opens it", `
        $('#ds-volume-path').text().includes('dir-1')`);
    console.log("PASS volume directories are browsable");

    // Environments are back as a standalone rail section; Catalog holds the
    // node-local catalog tabs.
    await evaluate("location.hash = '#/environments'");
    await waitFor("$('#table-body .js-row').length === 2 && location.hash === '#/environments'");
    await check("environment rows expose node, owner and template", `
        $('#table-body .js-row').eq(0).text().includes('node-a') &&
        $('#table-body .js-row').eq(0).text().includes('alice') &&
        $('#table-body .js-row').eq(0).text().includes('ubuntu-24.04')`);
    await check("only http(s) project URLs become links", `
        $('#table-body .js-row').eq(0).find('a[href="https://github.com/acme/repo"]').length === 1 &&
        $('#table-body .js-row').eq(1).find('a[href^="git@"]').length === 0`);
    await check("environment instance links to the guest detail route", `
        $('#table-body .js-row').eq(0).find('a[href="#/guests/node-a/g-1"]').length === 1 &&
        $('#table-body .js-row').eq(1).find('a[href^="#/guests/"]').length === 0`);
    await check("environments tab counts the aggregated rows", `
        $('[data-tab-count=environments]').text() === '2'`);
    await check("Environments is back in the rail", `
        $('#polarstar-tabs .polarstar-tab[data-tab=environments]').hasClass('active')`);
    console.log("PASS environments page renders safely and links to guest detail");

    // Automation is renamed Catalog; old links redirect and the first tab is
    // guest templates. Catalog is an aggregate view with a Node column and no
    // node filter.
    await evaluate("location.hash = '#/automation'");
    await waitFor("location.hash === '#/catalog' && $('#catalog-body tr').length > 0");
    await check("legacy Automation URL redirects to Catalog", `
        $('#polarstar-tabs .polarstar-tab[data-tab=catalog]').hasClass('active')`);
    await check("Catalog uses its own logo in the rail and page header", `
        $('#polarstar-tabs .polarstar-tab[data-tab=catalog] img.polarstar-tab-logo').attr('src') === '/static/images/catalog.svg' &&
        $('#catalog-page-card img.page-mark-logo').attr('src') === '/static/images/catalog.svg'`);
    await check("Catalog first submenu is guest templates, not Environments", `
        $('#catalog-tabs .devices-tab').first().attr('data-tab') === 'templates' &&
        $('#catalog-tabs .devices-tab[data-tab=environments]').length === 0`);
    await check("Catalog has no node selector and shows node per row", `
        $('#catalog-node').length === 0 &&
        $('#catalog-head th').first().text().toLowerCase() === 'node' &&
        $('#catalog-body tr').first().find('td').first().text().includes('node-a')`);
    await evaluate("$('#catalog-tabs .devices-tab[data-tab=secrets]').click()");
    await waitFor("$('#catalog-body tr').length === 1 && $('#catalog-body').text().includes('ci-key')");
    await check("Catalog deploy keys aggregate across nodes", `
        $('#catalog-body tr').first().find('td').first().text().includes('node-a') &&
        $('#catalog-body').text().includes('ci-key')`);
    console.log("PASS Catalog aggregates resources with node columns");

    // PolarStar user management: the manager shell shows its own users and
    // access tokens, and the manager-only cluster presets are available in the
    // token dialog.
    await evaluate("location.hash = '#/users'");
    await waitFor("$('#users-content').length === 1 && $('#users-content').text().includes('bob')");
    await check("manager users page lists accounts", `
        $('#users-content').text().includes('admin') && $('#users-content').text().includes('bob')`);
    await check("users sidebar counter reflects the manager user count", `
        $('[data-tab-count=users]').text() === '2'`);
    await evaluate("location.hash = '#/users?tab=tokens'");
    await waitFor("$('#users-content').text().includes('cluster-ci')");
    await check("manager tokens page lists cluster tokens", `
        $('#users-content').text().includes('cluster-ci')`);
    await evaluate("$('#users-content #create').click()");
    await waitFor("$('#createDialogModal').hasClass('show')");
    await check("manager token dialog offers manager-only cluster presets", `
        $('#tokenGroup-cluster-read').length === 1 && $('#tokenGroup-cluster-write').length === 1`);
    await check("manager token dialog hides node-only presets", `
        $('#tokenGroup-instance-read').length === 0 && $('#tokenGroup-node-service').length === 0`);
    console.log("PASS PolarStar users and access tokens pages");

    // ---- guest read-only shell -------------------------------------------
    // A guest account can sign in to PolarStar but only browse: the Users tab
    // and every write entry are gone, the data views still render, and the
    // admin-only /api/user endpoint is never requested.
    await send("Page.navigate", {url: guestUrl}, sessionId);
    await waitFor("$('#table-body .js-row').length === 3");
    await check("guest shell hides the Users tab", `
        $('#polarstar-tabs .polarstar-tab[data-tab=users]').length === 0`);
    await check("guest shell marks itself read-only", `
        $('#polarstar-readonly').length === 1 &&
        $('#polarstar-readonly').text().includes('Read only') &&
        ($('#polarstar-readonly').attr('title') || '').length > 0 &&
        document.documentElement.classList.contains('polarstar-readonly')`);
    await check("guest guests page has no write entry", `
        $('#create').length === 0 && $('#batch-bar').length === 0 &&
        $('#table-body .js-select').length === 0 &&
        $('#table-body .table-row-more').length === 0`);
    await check("guest guests page still renders the list", `
        $('#table-body .js-row').length === 3 &&
        $('#table-body').text().includes('db-1') &&
        $('#table-body a[href="#/guests/node-a/g-1"]').length === 1 &&
        $('#filter').length === 1 && $('#pager').length === 1`);
    console.log("PASS guest guests page is read-only but fully readable");

    await evaluate("location.hash = '#/cluster'");
    await waitFor("$('#node-body .js-node-row').length === 2");
    await check("guest cluster page hides node writes", `
        $('#add-node').length === 0 &&
        $('#node-body .table-row-more').length === 0 &&
        $('#cluster-nodes thead th').length === 7`);
    await check("guest cluster page still renders the nodes", `
        $('#node-body .js-node-row').length === 2 &&
        $('#node-body').text().includes('node-a')`);
    console.log("PASS guest cluster view hides add/lifecycle actions");

    await evaluate("location.hash = '#/networks'");
    await waitFor("$('#table-body .js-row').length === 2");
    await check("guest networks page is read-only", `
        $('#create').length === 0 && $('#batch-bar').length === 0 &&
        $('#table-body .js-select').length === 0 &&
        $('#table-body .table-row-more').length === 0 &&
        $('#table-body').text().includes('net-a')`);
    await evaluate("location.hash = '#/networks/node-a/net-a'");
    await waitFor("$('#net-title').text() === 'net-a' && $('#net-port-body').text().includes('db-1')");
    await check("guest network detail hides start/stop/delete but shows data", `
        $('#net-actions').length === 0 &&
        $('#net-body').text().includes('virbr0') &&
        $('#net-lease-body').text().includes('192.168.122.10')`);
    console.log("PASS guest network list and detail are read-only");

    await evaluate("location.hash = '#/datastores'");
    await waitFor("$('#table-body .js-row').length === 2");
    await check("guest datastores page has no batch delete", `
        $('#batch-bar').length === 0 &&
        $('#table-body .js-select').length === 0 &&
        $('#table-body .js-row').length === 2`);
    await evaluate("location.hash = '#/datastores/node-a/store-a'");
    await waitFor("$('#ds-volume-body tr[data-volume]').length === 3");
    await check("guest volume list has no selection column or batch bar", `
        $('#ds-volume-batch').length === 0 && $('#ds-volume-all').length === 0 &&
        $('#ds-volume-body .js-volume-select').length === 0 &&
        $('#ds-volume-body').text().includes('vol-1')`);
    await click('#ds-volume-body .js-volume-open[data-dir="dir-1"]');
    await waitFor("$('#ds-volume-body tr[data-volume]').length === 1 && $('#ds-volume-body').text().includes('nested.img')");
    console.log("PASS guest datastore/volume views stay browsable without deletes");

    await evaluate("location.hash = '#/environments'");
    await waitFor("$('#table-body .js-row').length === 2");
    await check("guest environments page hides create", `
        $('#create').length === 0 && $('#table-body .js-row').length === 2 &&
        $('#table-body').text().includes('env-1')`);
    await evaluate("location.hash = '#/environments/env-1'");
    await waitFor("$('#env-title').text() === 'env-1' && $('#env-body').text().includes('acme/repo')");
    await check("guest environment detail hides delete but shows members", `
        $('#env-actions').length === 0 &&
        $('#env-body').text().includes('db-1') &&
        $('#env-body').text().includes('ubuntu-24.04')`);
    console.log("PASS guest environment views are read-only");

    await evaluate("location.hash = '#/guests/node-a/g-1'");
    await waitFor("$('#guest-title').text() === 'db-1' && $('#guest-body').text().includes('db-1.img')");
    await check("guest guest detail hides power/console/SSH/delete", `
        $('#guest-actions').length === 0 &&
        $('#guest-body').text().includes('x86_64') &&
        $('#guest-body').text().includes('192.168.122.10')`);
    console.log("PASS guest guest detail is read-only but complete");

    await evaluate("location.hash = '#/catalog'");
    await waitFor("$('#catalog-body tr').length > 0 && $('#catalog-body').text().includes('ubuntu-24.04')");
    await check("guest catalog still renders aggregated rows", `
        $('#catalog-body tr').length > 0 &&
        $('#catalog-body').text().includes('node-a') &&
        $('#catalog-refresh').length === 1`);
    console.log("PASS guest catalog remains a read-only aggregate");

    // A hand-typed #/users is not a valid page for a guest shell: the router
    // falls back to the cluster view instead of instantiating the users page.
    await evaluate("location.hash = '#/users'");
    await waitFor("location.hash === '#/cluster' && $('#node-body .js-node-row').length === 2");
    console.log("PASS guest #/users falls back to the cluster view");

    {
        const audit = await evaluate("fetch('/__requests').then((r) => r.json())");
        const forbidden = audit.filter((item) => item.role === "guest" &&
            (item.path.startsWith("/api/user") || item.path.startsWith("/api/v1/token")));
        assert.equal(forbidden.length, 0,
            "guest shell must not call admin-only endpoints: " + JSON.stringify(forbidden));
        assert.ok(audit.some((item) => item.role === "guest" &&
            item.path.startsWith("/api/v1/cluster/instances")), "guest reads should still be issued");
    }
    console.log("PASS guest shell never calls the admin-only user/token APIs");

    assert.equal(browserErrors, 0, "browser exceptions");
    console.log("ALL POLARSTAR DASHBOARD CHECKS PASSED");
} finally {
    try { ws?.close(); } catch {}
    try { chrome?.kill("SIGKILL"); } catch {}
    await new Promise((done) => server.close(done));
    await rm(profile, {recursive: true, force: true});
}
