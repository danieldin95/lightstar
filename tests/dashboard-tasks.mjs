// Browser regression checks using repository assets and a local mock API.
// Node.js 22+ and Chrome/Chromium; override its path with LIGHTSTAR_TEST_CHROME.
import assert from "node:assert/strict";
import {spawn} from "node:child_process";
import {existsSync} from "node:fs";
import {mkdtemp, readFile, rm} from "node:fs/promises";
import {createServer} from "node:http";
import {tmpdir} from "node:os";
import {dirname, extname, resolve} from "node:path";
import {fileURLToPath} from "node:url";

const root = resolve(dirname(fileURLToPath(import.meta.url)), "../pkg/http/static");
const chromePath = process.env.LIGHTSTAR_TEST_CHROME || [
    "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
    "/usr/bin/google-chrome", "/usr/bin/chromium", "/usr/bin/chromium-browser",
].find(existsSync);
assert(chromePath, "Set LIGHTSTAR_TEST_CHROME to a Chrome/Chromium executable");
// Nested sandboxes (containers, agent harnesses) can block Chrome's own
// sandbox and leave the renderer unresponsive; opt out explicitly.
const chromeFlags = process.env.LIGHTSTAR_TEST_CHROME_NO_SANDBOX ? ["--no-sandbox"] : [];
const baseTasks = [
    {id: "t-running", op: "instance.batch", user: "admin", state: "running", progress: 25,
        createdAt: "2026-12-07T08:00:00Z", startedAt: "2026-12-07T08:00:01Z", items: ["batch-1"]},
    {id: "t-failed", op: "instance.batch", user: "bob", state: "failed", progress: 50,
        createdAt: "2026-12-07T07:00:00Z", finishedAt: "2026-12-07T07:00:10Z",
        error: '<img src=x onerror="window.injected=true"> disk failed', items: ["partial-1"]},
    {id: "t-done", op: "instance.batch", user: "admin", state: "done", progress: 100,
        createdAt: "2026-12-07T06:00:00Z", finishedAt: "2026-12-07T06:00:10Z", items: ["done-1", "done-2"]},
    {id: "t-pending", op: "instance.batch", user: "alice", state: "pending", progress: 0, items: []},
];
let items = structuredClone(baseTasks);
let listError = false, detailError = false, detailDelay = 0;
let taskDeleteError = false;
const taskDeletes = [];
const taskDeleteOptions = [];
const baseTemplates = [{name: "ubuntu", version: "v1", image: "ubuntu-24.04", arch: "aarch64", osFamily: "ubuntu",
    defaultCpu: 2, defaultMem: 2048, defaultUser: "ubuntu", minDisk: "10GiB",
    interfaces: [{source: "virbr0", model: "virtio"}], protected: true, createdAt: "2026-12-01T10:00:00Z"}];
let templates = structuredClone(baseTemplates);
const baseImages = [
    {name: "ubuntu-24.04", arch: "aarch64", datastore: "datastore@01", file: 'x<img src=x onerror="window.injected=true">.qcow2',
        format: "qcow2", size: 1073741824, sha256: "a".repeat(64), osFamily: "ubuntu",
        defaultUser: "ubuntu", createdAt: "2026-12-01T10:00:00Z"},
    {name: "legacy", datastore: "datastore@01", file: "images/legacy.qcow2", format: "raw", size: 2048,
        sha256: "b".repeat(64), createdAt: "2026-12-02T10:00:00Z"},
];
let images = structuredClone(baseImages);
const baseTokens = [
    {id: "tok-1", name: "ci-runner", user: "admin", scopes: ["instance:rw", "template:r", "<b>instance:r</b>"],
        createdAt: "2026-12-01T10:00:00Z", expires: "2027-01-01T10:00:00Z", lastUsed: "2026-12-05T09:00:00Z"},
    {id: "tok-2", name: "readonly", user: "bob", scopes: ["instance:r"],
        createdAt: "2026-12-03T10:00:00Z"},
];
let tokens = structuredClone(baseTokens);
// Token permission groups are presets the server expands into fine scopes;
// mirror that contract in the mock so the UI is tested against real payloads.
const TOKEN_GROUP_SCOPES = {
    "instance-read": ["instance:r"],
    "instance-write": ["instance:rw"],
    "catalog-read": ["template:r", "image:r", "secret:r"],
    "catalog-write": ["template:rw", "image:rw", "secret:rw"],
};
const TOKEN_GROUP_ORDER = ["instance-read", "instance-write", "catalog-read", "catalog-write"];

function expandTokenScopes(values) {
    const out = [];
    for (const value of values || []) {
        for (const scope of TOKEN_GROUP_SCOPES[value] || [value]) {
            if (!out.includes(scope)) {
                out.push(scope);
            }
        }
    }
    return out.length ? out : ["instance:rw"];
}

function tokenGroupsFor(scopes) {
    return TOKEN_GROUP_ORDER.filter((group) =>
        TOKEN_GROUP_SCOPES[group].every((scope) => (scopes || []).includes(scope)));
}

function tokenListPayload(items) {
    return items.map((item) => ({
        ...item,
        groups: Array.isArray(item.groups) && item.groups.length
            ? item.groups.slice() : tokenGroupsFor(item.scopes),
    }));
}
// The user manager always manages tokens on the local node and creates them
// for a named owner, so the merged page needs its own request log.
const localTokenRequests = [];
const localTokenDeletes = [];
const usersFixture = [
    {name: "admin", type: "admin", instances: []},
    {name: "bob", type: "guest", instances: []},
];
const baseEnvironments = [{
    name: "app-dev", template: "ubuntu", image: "ubuntu-24.04", resources: {cpu: 2, mem: 2048},
    project: {url: "git@github.com:acme/app.git", ref: "main", path: "/home/ubuntu/repo",
        postCreate: 'make test\n<img src=x onerror="window.injected=true">',
        auth: {type: "ssh_deploy_key", secretRef: "gh-deploy"}},
    sshKeys: ["ssh-ed25519 AAAA app@test"], owner: "admin", instance: "uuid-1",
    instanceName: "app-dev-1", createdAt: "2026-12-04T10:00:00Z",
}];
let environments = structuredClone(baseEnvironments);
let bundles = [];
const bundleRequests = [];
const bootstrapRerunRequests = [];
const bundleDeletes = [];
const calls = [];
const publicBlob = Buffer.concat([Buffer.from([0, 0, 0, 11]), Buffer.from('ssh-ed25519'), Buffer.from([0, 0, 0, 32]), Buffer.alloc(32, 7)]).toString('base64');
const loginPublicKey = 'ssh-ed25519 ' + publicBlob + ' laptop@test';
let savedKeys = [
    {name: 'gh-deploy', type: 'ssh_deploy_key', publicKey: 'ssh-ed25519 ' + publicBlob + ' deploy@test', fingerprint: 'SHA256:deploy'},
    {name: 'laptop', type: 'ssh_public_key', publicKey: loginPublicKey, fingerprint: 'SHA256:login'},
];
let keyImportError = false;
const keyRequests = [];
const environmentRequests = [];
let environmentDetailRequests = 0;
const preflightRequests = [];
let preflightFailure = false;
const instanceRequests = [];
const templateRequests = [];
const networkRequests = [];
const networkUpdates = [];
const networkFixture = {
    uuid: 'net-1', name: 'lab', bridge: 'ltbrlab', state: 'active', autostart: true,
    address: '10.77.0.1', prefix: '24', mode: 'nat',
    range: [{start: '10.77.0.2', end: '10.77.0.254'}],
    dns: ['8.8.8.8', '1.1.1.1'], domain: 'lab.local',
};
let environmentSubmissionError = false;
const fixture = `<!doctype html><html><head><meta charset="utf-8">
    <meta name="viewport" content="width=device-width, initial-scale=1">
    <link rel="stylesheet" href="/static/asset/bootstrap/4.0.0/css/bootstrap.css">
    <link rel="stylesheet" href="/static/asset/bootstrap-icons-1.5.0/bootstrap-icons.css">
    <link rel="stylesheet" href="/static/css/boot.css">
    <link rel="stylesheet" href="/static/css/main.css">
    <link rel="stylesheet" href="/static/css/modal.css"></head>
    <body><main id="tasks" style="padding:24px"></main>
    <script src="/static/asset/jquery-1.12.4.js"></script>
    <script src="/static/asset/ui/1.12.1/jquery-ui.js"></script>
    <script src="/static/asset/popper.js/1.12.9/umd/popper.js"></script>
    <script src="/static/asset/bootstrap/4.0.0/js/bootstrap.js"></script>
    <script src="/static/asset/template-web.js"></script>
    <script type="module">
        import {TasksPage} from '/static/js/widget/automation/taskspage.js';
        import {NavigationWid} from '/static/js/widget/navigation.js';
        import {Template} from '/static/js/lib/template.js';
        import {DeployKeysPage} from '/static/js/widget/automation/deploykeyspage.js';
        import {EnvironmentsPage} from '/static/js/widget/automation/environmentspage.js';
        import {TemplatesPage} from '/static/js/widget/automation/templatespage.js';
        import {ImagesPage} from '/static/js/widget/automation/imagespage.js';
        import {TokensPage} from '/static/js/widget/automation/tokenspage.js';
        import {Users} from '/static/js/container/users.js';
        import {Automation} from '/static/js/container/automation.js';
        import {Permission} from '/static/js/lib/permission.js';
        import {Guest} from '/static/js/container/guest.js';
        import {Networks} from '/static/js/container/networks.js';
        import {Network} from '/static/js/container/network.js';
        import {GuestUsageWid} from '/static/js/widget/index/guestusage.js';
        import {PerformanceWid} from '/static/js/widget/index/performance.js';
        const locale = new URLSearchParams(location.search).get('lang') || 'zh-CN';
        const dictionary = await (await fetch('/static/i18n/' + locale + '.json')).json();
        $.i18n = (key, value) => (dictionary[key] || key).replace('$1', value);
        new Template();
        const params = new URLSearchParams(location.search);
        if (params.has('keys')) {
            window.keysPage = new DeployKeysPage({parent: '#tasks'});
        } else if (params.has('environment')) {
            const renderEnvironmentRoute = () => {
                const query = new URLSearchParams(location.hash.split('?')[1] || '');
                if (query.get('tab') === 'tasks') window.taskPage = new TasksPage({parent: '#tasks'});
                else window.environmentPage = new EnvironmentsPage({parent: '#tasks'});
            };
            window.addEventListener('hashchange', renderEnvironmentRoute);
            renderEnvironmentRoute();
        } else if (params.has('instantiate')) {
            const renderInstantiateRoute = () => {
                const query = new URLSearchParams(location.hash.split('?')[1] || '');
                if (query.get('tab') === 'tasks') window.taskPage = new TasksPage({parent: '#tasks'});
                else window.templatePage = new TemplatesPage({parent: '#tasks'});
            };
            window.addEventListener('hashchange', renderInstantiateRoute);
            renderInstantiateRoute();
        } else if (params.get('page') === 'templates') {
            window.detailPage = new TemplatesPage({parent: '#tasks'});
        } else if (params.get('page') === 'images') {
            window.detailPage = new ImagesPage({parent: '#tasks'});
        } else if (params.get('page') === 'tokens') {
            window.detailPage = new TokensPage({parent: '#tasks'});
        } else if (params.get('page') === 'users') {
            // The admin Users page owns the Access Tokens tab; hyper supplies
            // the signed-in identity the page reads for the token owner.
            document.body.insertAdjacentHTML('afterbegin', '<hyper role="admin" user="admin"></hyper>');
            window.usersPage = new Users({parent: '#tasks'});
        } else if (params.get('page') === 'automation-token') {
            // A guest who signed in with an API token: the server-rendered
            // scopes/groups drive which Automation tabs and actions appear.
            const scopes = params.get('scopes') || '';
            const groups = params.get('groups') || '';
            document.body.insertAdjacentHTML('afterbegin',
                '<hyper role="guest" user="bob" scopes="' + scopes + '" groups="' + groups + '"></hyper>');
            window.automationPage = new Automation({parent: '#tasks'});
        } else if (params.get('page') === 'environments') {
            window.detailPage = new EnvironmentsPage({parent: '#tasks'});
        } else if (params.has('guest')) {
            document.body.insertAdjacentHTML('afterbegin', '<hyper role="admin"></hyper>');
            window.guestPage = new Guest({parent: '#tasks', uuid: 'uuid-1'});
        } else if (params.has('networks')) {
            window.networksPage = new Networks({parent: '#tasks'});
        } else if (params.has('network-detail')) {
            window.networkPage = new Network({parent: '#tasks', uuid: 'net-1'});
        } else if (params.has('usage')) {
            window.usageWidget = new GuestUsageWid({id: '#tasks'});
            window.usageWidget.refresh();
        } else if (params.has('performance')) {
            window.perfWidget = new PerformanceWid({id: '#tasks'});
            window.perfWidget.refresh();
        } else if (params.has('navigation')) {
            document.querySelector('#tasks').remove();
            document.body.insertAdjacentHTML('afterbegin', '<div id="navigation"></div>');
            const navToken = params.get('nav-token') === '1';
            const navGuest = params.get('nav-guest') === '1';
            if (navToken || navGuest) {
                const scopes = navToken ? 'instance:rw' : '';
                const groups = navToken ? 'instance-write' : '';
                document.body.insertAdjacentHTML('beforeend',
                    '<hyper role="guest" user="bob" scopes="' + scopes + '" groups="' + groups + '"></hyper>');
            }
            window.navigationWidget = Object.assign(Object.create(NavigationWid.prototype), {
                user: navToken || navGuest ? 'bob' : 'admin', home: '/',
            });
            $('#navigation').html(navigationWidget.render({
                isAdmin: !(navToken || navGuest),
                showAutomation: Permission.canAutomation(),
                tokenGroups: Permission.isToken() ? Permission.groups() : [],
                hyper: {host: 'localhost'},
            }));
            navigationWidget.view = $('#navigation');
            $('#navbarMore').addClass('show');
        } else {
            window.taskPage = new TasksPage({parent: '#tasks'});
        }
    </script></body></html>`;
// A boot transcript is much longer than the log pane, so the diagnostics
// dialog has to open it at the newest output instead of the first line.
const guestConsoleLog = [
    'Linux version 5.15.0 (buildd@lcy02-amd64) (gcc 11.4.0) #1 SMP',
    'Kernel command line: ' + 'console=ttyS0,115200 '.repeat(12),
    ...Array.from({length: 80}, (_, index) => `[    0.${String(index).padStart(6, '0')}] cloud-init: stage ${index}`),
    'login: <img src=x onerror="window.injected=true">',
].join('\n') + '\n';
const guestAIReport = `结论：**AGREE**。runner 记录 \`rc=2\`。

报告已写入 [.star/ai-report.md](/root/repo/.star/ai-report.md)。`;
const server = createServer(async (req, res) => {
    const pathname = new URL(req.url, "http://localhost").pathname;
    if (pathname === '/api/v1/environment/preflight' && req.method === 'POST') {
        let body = '';
        for await (const chunk of req) body += chunk;
        preflightRequests.push(JSON.parse(body));
        if (preflightFailure) {
            res.writeHead(422, {'Content-Type': 'application/json'})
                .end(JSON.stringify({error: {code: 'project_unreachable', message: 'Permission denied (publickey) <test>'}}));
        } else {
            res.writeHead(200, {'Content-Type': 'application/json'}).end(JSON.stringify({ok: true}));
        }
        return;
    }
    if (pathname === '/api/v1/environment') {
        if (req.method === 'POST') {
            let body = '';
            for await (const chunk of req) body += chunk;
            const request = JSON.parse(body);
            environmentRequests.push({body: request, async: new URL(req.url, 'http://localhost').searchParams.get('async')});
            if (environmentSubmissionError) {
                res.writeHead(422, {'Content-Type': 'application/json'}).end(JSON.stringify({error: {message: 'Invalid template <test>'}}));
            } else {
                const taskId = 't-environment-' + environmentRequests.length;
                items.unshift({id: taskId, op: 'environment.create', target: request.name, user: 'admin',
                    state: 'running', stage: 'preflight', progress: 10, items: []});
                setTimeout(() => res.writeHead(202, {'Content-Type': 'application/json'}).end(JSON.stringify({taskId, status: 'pending', name: request.name})), 300);
            }
            return;
        }
        res.writeHead(200, {'Content-Type': 'application/json'}).end(JSON.stringify({items: environments}));
        return;
    }
    if (pathname.startsWith('/api/v1/environment/') && pathname.endsWith('/log')) {
        res.writeHead(200, {'Content-Type': 'application/json'}).end(JSON.stringify({
            name: decodeURIComponent(pathname.split('/').at(-2)),
            bootstrap: {stage: 'post-create', state: 'done', exitCode: 0, at: '2026-12-04T10:01:00Z'},
            log: '== lightstar bootstrap start\nmake setup\nbuilt ok\n<img src=x onerror="window.injected=true">\n',
        }));
        return;
    }
    if (req.method === 'GET' && /^\/api\/v1\/environment\/[^/]+$/.test(pathname)) {
        const name = decodeURIComponent(pathname.split('/').pop());
        const found = environments.find((item) => item.name === name);
        if (!found) {
            res.writeHead(404, {'Content-Type': 'application/json'})
                .end(JSON.stringify({error: {code: 'not_found', message: 'environment not found'}}));
            return;
        }
        environmentDetailRequests++;
        // A refreshed dialog must show the server's latest record rather than
        // the copy captured when the rows were rendered.
        res.writeHead(200, {'Content-Type': 'application/json'})
            .end(JSON.stringify({...found, owner: 'refreshed-owner-' + environmentDetailRequests}));
        return;
    }
    if (pathname === '/api/v1/secret' && req.method === 'GET') {
        res.writeHead(200, {'Content-Type': 'application/json'}).end(JSON.stringify({items: savedKeys}));
        return;
    }
    if (pathname === '/api/v1/secret' && req.method === 'POST') {
        let body = '';
        for await (const chunk of req) body += chunk;
        const request = JSON.parse(body);
        keyRequests.push(request);
        if (keyImportError) {
            res.writeHead(422, {'Content-Type': 'application/json'}).end(JSON.stringify({error: {message: 'Invalid public key <test>'}}));
        } else {
            const item = {...request, publicKey: request.publicKey || loginPublicKey, fingerprint: 'SHA256:imported'};
            savedKeys.push(item);
            res.writeHead(201, {'Content-Type': 'application/json'}).end(JSON.stringify(item));
        }
        return;
    }
    if (pathname.startsWith('/api/v1/secret/') && pathname.endsWith('/public-key')) {
        const name = decodeURIComponent(pathname.split('/').at(-2));
        const item = savedKeys.find(item => item.name === name);
        if (!item) { res.writeHead(404).end(); return; }
        res.writeHead(200, {'Content-Type': 'text/plain', 'Content-Disposition': 'attachment; filename="' + name + '.pub"'});
        res.end(item.publicKey + '\n');
        return;
    }
    if (pathname.startsWith('/api/v1/secret/') && req.method === 'DELETE') {
        savedKeys = savedKeys.filter(item => item.name !== decodeURIComponent(pathname.split('/').pop()));
        res.writeHead(200, {'Content-Type': 'application/json'}).end('{}');
        return;
    }
    if (pathname === "/api/v1/image" && req.method === "GET") {
        res.writeHead(200, {"Content-Type": "application/json"}).end(JSON.stringify({items: images}));
        return;
    }
    // Both token views use the local API. The Users page can filter by owner.
    if (pathname === "/api/user" && req.method === "GET") {
        res.writeHead(200, {"Content-Type": "application/json"})
            .end(JSON.stringify({items: usersFixture, metadata: {size: usersFixture.length, total: usersFixture.length}}));
        return;
    }
    if (pathname === "/api/v1/token" && req.method === "GET") {
        const owner = new URL(req.url, "http://localhost").searchParams.get("user") || "";
        const items = tokenListPayload(owner ? tokens.filter((item) => item.user === owner) : tokens);
        res.writeHead(200, {"Content-Type": "application/json"}).end(JSON.stringify({items, total: items.length}));
        return;
    }
    if (pathname === "/api/v1/token" && req.method === "POST") {
        let body = "";
        for await (const chunk of req) body += chunk;
        const request = JSON.parse(body);
        localTokenRequests.push(request);
        const serial = tokens.length + 1;
        // The UI posts group names; the server stores expanded scopes and
        // reports both the scopes and the derived groups.
        const scopes = expandTokenScopes(request.scopes);
        const groups = tokenGroupsFor(scopes);
        const created = {
            id: "tok-local-" + serial,
            name: request.name,
            user: request.user || "admin",
            scopes: scopes,
            groups: groups,
            createdAt: "2026-12-11T10:00:00Z",
            token: "lst_local_token_" + serial,
        };
        tokens.push({id: created.id, name: created.name, user: created.user,
            scopes: created.scopes, groups: created.groups, createdAt: created.createdAt});
        res.writeHead(201, {"Content-Type": "application/json"}).end(JSON.stringify(created));
        return;
    }
    if (pathname.startsWith("/api/v1/token/") && req.method === "DELETE") {
        const id = decodeURIComponent(pathname.split("/").pop());
        localTokenDeletes.push(id);
        tokens = tokens.filter((item) => item.id !== id);
        res.writeHead(200, {"Content-Type": "application/json"}).end(JSON.stringify({message: "revoked"}));
        return;
    }
    if (pathname === "/api/bridge" && req.method === "GET") {
        res.writeHead(200, {"Content-Type": "application/json"})
            .end(JSON.stringify([{name: "virbr0", network: "default"}]));
        return;
    }
    if (pathname === "/api/datastore" && req.method === "GET") {
        res.writeHead(200, {"Content-Type": "application/json"})
            .end(JSON.stringify({items: [{name: "datastore@01"}], metadata: {size: 1, total: 1}}));
        return;
    }
    if (pathname === "/api/v1/template") {
        if (req.method === "POST") {
            let body = "";
            for await (const chunk of req) body += chunk;
            const request = JSON.parse(body);
            templateRequests.push(request);
            const created = {...request, createdAt: "2026-12-08T10:00:00Z"};
            templates.push(created);
            res.writeHead(201, {"Content-Type": "application/json"}).end(JSON.stringify(created));
            return;
        }
        res.writeHead(200, {"Content-Type": "application/json"}).end(JSON.stringify({items: templates}));
        return;
    }
    if (pathname === "/api/v1/instance" && req.method === "POST") {
        let data = "";
        for await (const chunk of req) data += chunk;
        const request = JSON.parse(data);
        instanceRequests.push({body: request, async: new URL(req.url, "http://localhost").searchParams.get("async")});
        const taskId = "t-instantiate-" + instanceRequests.length;
        items.unshift({id: taskId, op: "instance.create", target: request.name, user: "admin",
            state: "running", stage: "creating", progress: 10, items: []});
        res.writeHead(202, {"Content-Type": "application/json"});
        res.end(JSON.stringify({taskId, name: request.name, status: "pending"}));
        return;
    }
    if (pathname.startsWith("/api/v1/task")) {
        calls.push(pathname);
        const isList = pathname === "/api/v1/task";
        const item = items.find((item) => item.id === decodeURIComponent(pathname.split("/").pop()));
        if (req.method === 'DELETE') {
            taskDeletes.push(item?.id);
            taskDeleteOptions.push(new URL(req.url, "http://localhost").searchParams.get("withInstances"));
            const status = taskDeleteError ? 503 : !item ? 404 : ['done', 'failed'].includes(item.state) ? 200 : 409;
            if (status === 200) items = items.filter(candidate => candidate.id !== item.id);
            res.writeHead(status, {'Content-Type': 'application/json'}).end(JSON.stringify(status === 200 ? {message: 'deleted'}
                : {error: {code: status === 409 ? 'task_active' : 'unavailable', message: 'Task deletion unavailable <test>'}}));
            return;
        }
        const failed = isList ? listError : detailError;
        const status = failed ? 503 : (!isList && !item ? 404 : 200);
        const body = status === 200 ? (isList ? {items, total: items.length} : item)
            : {error: {code: "unavailable", message: "temporarily unavailable <test>"}};
        const reply = () => {
            res.writeHead(status, {"Content-Type": "application/json"});
            res.end(JSON.stringify(body));
        };
        if (!isList && detailDelay) setTimeout(reply, detailDelay);
        else reply();
        return;
    }
    if (pathname === '/api/instance/uuid-1' && req.method === 'GET') {
        res.writeHead(200, {'Content-Type': 'application/json'}).end(JSON.stringify({
            name: 'ci-1', uuid: 'uuid-1', state: 'running', maxCpu: 2, maxMem: 2097152,
            memory: 1048576, cpuMode: 'host-passthrough', cpuTime: 1234, arch: 'x86_64',
            type: 'kvm', title: 'CI guest',
        }));
        return;
    }
    if (pathname === '/api/instance/usage') {
        res.writeHead(200, {'Content-Type': 'application/json'}).end(JSON.stringify({
            at: 1700000000,
            items: [{name: 'ci-1', state: 'running', vcpu: 2, cpu: 42.5,
                memUsed: 524288, memTotal: 1048576,
                diskRead: 2 * 1024 * 1024, diskWrite: 1024 * 1024, at: 1700000000}],
        }));
        return;
    }
    if (/^\/api\/instance\/uuid-1\/(disk|interface|graphics|snapshot)$/.test(pathname)) {
        res.writeHead(200, {'Content-Type': 'application/json'}).end(JSON.stringify({items: []}));
        return;
    }
    if (pathname === '/api/v1/instance/uuid-1/ssh') {
        res.writeHead(200, {'Content-Type': 'application/json'}).end(JSON.stringify({
            name: 'ci-1', uuid: 'uuid-1', state: 'running', ready: true,
            ip: '10.0.0.12', user: 'ubuntu', port: 22, host: '10.0.0.12',
            command: 'ssh ubuntu@10.0.0.12', directCommand: 'ssh ubuntu@10.0.0.12',
            webssh: '/static/sshy/index.html?target=10.0.0.12%3A22&user=ubuntu',
            knownHosts: '10.0.0.12 ssh-ed25519 AAAA-task\n',
            portmaps: [], bindAddresses: ['127.0.0.1', '0.0.0.0'], defaultBind: '127.0.0.1',
        }));
        return;
    }
    if (pathname === '/api/v1/instance/uuid-1/diagnostics') {
        res.writeHead(200, {'Content-Type': 'application/json'}).end(JSON.stringify({
            classifier: 'lightstar/env/1', instanceUuid: 'uuid-1', instanceName: 'ci-1',
            environment: '', errorClass: 'ssh_unreachable', stage: 'ssh', exitCode: 0,
            envSide: true, suggestedAction: 'retry', pending: false,
            detail: 'SSH on 10.0.0.12 did not answer <img src=x onerror="window.injected=true">',
            evidenceRefs: ['log:console.log', 'libvirt:state'],
            capturedAt: '2026-12-10T09:20:00Z',
        }));
        return;
    }
    if (pathname === '/api/v1/environment/app-dev/bootstrap/rerun' && req.method === 'POST') {
        bootstrapRerunRequests.push(pathname);
        res.writeHead(200, {'Content-Type': 'application/json'}).end(JSON.stringify({status: 'rerunning'}));
        return;
    }
    if (pathname === '/api/v1/environment/app-dev/diagnostics') {
        res.writeHead(200, {'Content-Type': 'application/json'}).end(JSON.stringify({
            classifier: 'lightstar/env/1', instanceUuid: 'uuid-1', instanceName: 'app-dev-1',
            environment: 'app-dev', errorClass: 'none', stage: '', exitCode: 0,
            envSide: false, suggestedAction: 'none', pending: false, detail: '',
            evidenceRefs: ['libvirt:state'], capturedAt: '2026-12-10T09:21:00Z',
        }));
        return;
    }
    if (pathname === '/api/v1/instance/uuid-1/logs') {
        res.writeHead(200, {'Content-Type': 'application/json'}).end(JSON.stringify({
            instance: 'ci-1', uuid: 'uuid-1', state: 'running', environment: '',
            capturedAt: '2026-12-10T09:20:00Z',
            items: [
                {name: 'console', kind: 'console', url: '/api/v1/instance/uuid-1/logs/console',
                    sha256: 'a'.repeat(64), size: 2048, firstSeen: '2026-12-09T06:00:00Z',
                    updatedAt: '2026-12-10T09:19:00Z'},
                {name: 'bootstrap', kind: 'bootstrap', url: '/api/v1/instance/uuid-1/logs/bootstrap',
                    sha256: 'b'.repeat(64), size: 512, firstSeen: '2026-12-09T06:00:00Z',
                    updatedAt: '2026-12-10T09:19:00Z'},
                {name: 'ai-report', kind: 'ai-report', url: '/api/v1/instance/uuid-1/logs/ai-report',
                    sha256: 'c'.repeat(64), size: 100, firstSeen: '2026-12-09T06:00:00Z',
                    updatedAt: '2026-12-10T09:19:00Z'},
            ],
        }));
        return;
    }
    if (pathname === '/api/v1/instance/uuid-1/logs/console' ||
        pathname === '/api/v1/instance/uuid-1/logs/bootstrap') {
        res.writeHead(200, {'Content-Type': 'text/plain; charset=utf-8'}).end(guestConsoleLog);
        return;
    }
    if (pathname === '/api/v1/instance/uuid-1/logs/ai-report') {
        res.writeHead(200, {'Content-Type': 'text/markdown; charset=utf-8'}).end(guestAIReport);
        return;
    }
    if (pathname === '/api/v1/instance/uuid-1/diff' ||
        pathname === '/api/v1/environment/app-dev/diff') {
        res.writeHead(200, {'Content-Type': 'application/json'}).end(JSON.stringify({
            instance: 'ci-1', uuid: 'uuid-1', generatedAt: '2026-12-10T09:20:00Z',
            equal: false,
            changes: [{kind: 'changed', path: 'memory', field: 'size',
                desired: '2097152', actual: '4194304'}],
            checks: [
                {name: 'guest_agent', ok: true, detail: 'configured'},
                {name: 'console_log', ok: false, detail: 'not captured'},
            ],
        }));
        return;
    }
    if (pathname === '/api/v1/instance/uuid-1/bundle' ||
        pathname === '/api/v1/environment/app-dev/bundle') {
        if (req.method === 'POST') {
            bundleRequests.push(new URL(req.url, 'http://localhost').search || '');
            const bundle = {
                id: 'bnd-ui-' + (bundles.length + 1), instanceUuid: 'uuid-1', instanceName: 'ci-1',
                environment: pathname.includes('/environment/') ? 'app-dev' : '',
                owner: 'admin', snapshotId: 'snap-1', reason: new URL(req.url, 'http://localhost').searchParams.get('reason') || '',
                createdAt: '2026-12-10T09:22:00Z', notes: [],
                entries: [
                    {name: 'console.log', kind: 'console', contentType: 'text/plain', size: 5, sha256: 'c'.repeat(64)},
                    {name: 'diagnostics.json', kind: 'diagnostics', contentType: 'application/json', size: 10, sha256: 'd'.repeat(64)},
                ],
            };
            bundles.unshift(bundle);
            res.writeHead(201, {'Content-Type': 'application/json'}).end(JSON.stringify(bundle));
            return;
        }
        res.writeHead(200, {'Content-Type': 'application/json'}).end(JSON.stringify({items: bundles, total: bundles.length}));
        return;
    }
    if (pathname.startsWith('/api/v1/bundle/')) {
        const parts = pathname.split('/');
        const id = decodeURIComponent(parts[4] || '');
        if (parts[5] === 'entries') {
            res.writeHead(200, {'Content-Type': 'text/plain'}).end('evidence');
            return;
        }
        if (req.method === 'DELETE') {
            bundleDeletes.push(id);
            bundles = bundles.filter((bundle) => bundle.id !== id);
            res.writeHead(200, {'Content-Type': 'application/json'}).end(JSON.stringify({message: 'deleted', id}));
            return;
        }
        const bundle = bundles.find((item) => item.id === id);
        if (!bundle) {
            res.writeHead(404, {'Content-Type': 'application/json'}).end(JSON.stringify({error: {code: 'not_found', message: 'missing'}}));
            return;
        }
        res.writeHead(200, {'Content-Type': 'application/json'}).end(JSON.stringify(bundle));
        return;
    }
    if (pathname === '/api/v1/instance/uuid-1/console-log') {
        res.writeHead(200, {'Content-Type': 'application/json'}).end(JSON.stringify({
            name: 'ci-1', uuid: 'uuid-1', state: 'running', size: 2048, limit: 131072,
            truncated: true, updatedAt: '2026-12-09T06:00:00Z', checkedAt: '2026-12-09T06:00:01Z',
            log: '\u001b[0;31mLinux version 5.15.0\u001b[0m\ncloud-init: finished\nlogin: <img src=x onerror="window.injected=true">\n',
        }));
        return;
    }
    if (pathname === '/api/network' && req.method === 'POST') {
        let body = '';
        for await (const chunk of req) body += chunk;
        networkRequests.push(JSON.parse(body));
        res.writeHead(200, {'Content-Type': 'application/json'}).end(JSON.stringify({message: 'lab success'}));
        return;
    }
    if (pathname === '/api/network/net-1/stats') {
        const base = Math.floor(Date.now() / 1000) - 3600;
        const points = [];
        for (let i = 0; i <= 120; i++) {
            points.push({t: base + i * 30, rx: 2 * 1024 * 1024, tx: 1024 * 1024,
                cpu: 0, diskRead: 0, diskWrite: 0});
        }
        res.writeHead(200, {'Content-Type': 'application/json'}).end(JSON.stringify({
            uuid: 'net-1', name: 'lab', bridge: 'ltbrlab', state: 'active',
            ports: {total: 5, active: 4},
            leases: {used: 3, pool: 253},
            rx: 2 * 1024 * 1024, tx: 1024 * 1024,
            start: base, end: base + 3600, step: 30, points,
        }));
        return;
    }
    if (pathname === '/api/network' || pathname === '/api/network/net-1') {
        if (pathname.endsWith('/net-1') && req.method === 'PUT') {
            let body = '';
            for await (const chunk of req) body += chunk;
            const update = JSON.parse(body);
            networkUpdates.push(update);
            Object.assign(networkFixture, update);
            res.writeHead(200, {'Content-Type': 'application/json'}).end(JSON.stringify({message: 'success'}));
            return;
        }
        if (pathname.endsWith('/net-1')) {
            res.writeHead(200, {'Content-Type': 'application/json'}).end(JSON.stringify(networkFixture));
            return;
        }
        res.writeHead(200, {'Content-Type': 'application/json'}).end(JSON.stringify({
            items: [networkFixture], metadata: {size: 1, total: 1},
        }));
        return;
    }
    if (pathname === '/api/network/net-1/lease' ||
        pathname === '/api/network/ltbrlab/interface') {
        res.writeHead(200, {'Content-Type': 'application/json'}).end(JSON.stringify({
            items: [], metadata: {size: 0, total: 0},
        }));
        return;
    }
    if (pathname === '/api/instance/usage/history') {
        // One hour of flat samples per guest so the rows are predictable.
        const base = Math.floor(Date.now() / 1000) - 3600;
        const series = (name, state, vcpu, cpu, read, write) => {
            const points = [];
            for (let i = 0; i <= 120; i++) {
                points.push({t: base + i * 30, cpu, read, write});
            }
            return {name, state, vcpu, cpu, read, write, at: base + 120 * 30, points};
        };
        res.writeHead(200, {'Content-Type': 'application/json'}).end(JSON.stringify({
            at: base + 120 * 30, range: '1h', start: base, end: base + 3600, step: 30,
            guests: 2, cores: 3,
            series: [
                series('vm-a', 'running', 2, 50, 2 * 1024 * 1024, 1024 * 1024),
                series('vm-b', 'paused', 1, 10, 0, 512 * 1024),
            ],
        }));
        return;
    }
    if (pathname === '/api/hyper/history') {
        const range = new URL(req.url, 'http://localhost').searchParams.get('range') || '2h';
        const base = Math.floor(Date.now() / 1000) - 3600;
        const points = [];
        for (let i = 0; i <= 20; i++) {
            points.push({t: base + i * 180, cpu: 40, rx: 1024 * 1024, tx: 512 * 1024,
                diskRead: 2 * 1024 * 1024, diskWrite: 1024 * 1024});
        }
        res.writeHead(200, {'Content-Type': 'application/json'}).end(JSON.stringify({
            range, start: base, end: base + 3600, step: 30, points,
            nics: [{name: 'eth0', rx: 1024 * 1024, tx: 512 * 1024}],
        }));
        return;
    }
    if (pathname === '/ui/lite') {
        res.writeHead(200, {'Content-Type': 'text/html'}).end('<!doctype html><title>lite</title>');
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
            const mime = {".js": "text/javascript", ".css": "text/css", ".json": "application/json", ".woff2": "font/woff2"};
            res.writeHead(200, {"Content-Type": mime[extname(path)] || "application/octet-stream"});
            res.end(content);
        } catch {
            res.writeHead(404).end();
        }
        return;
    }
    res.writeHead(200, {"Content-Type": "text/html; charset=utf-8"});
    res.end(fixture);
});
const profile = await mkdtemp(resolve(tmpdir(), "lightstar-task-dashboard-"));
let chrome, ws;
try {
    await new Promise((done) => server.listen(0, "127.0.0.1", done));
    const url = `http://127.0.0.1:${server.address().port}/?lang=zh-CN#/automation?tab=tasks&node=edge`;
    chrome = spawn(chromePath, ["--headless=new", "--disable-gpu", ...chromeFlags, "--no-first-run", "--no-default-browser-check",
        "--remote-debugging-port=0", "--remote-debugging-address=127.0.0.1", "--disable-background-networking",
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
        if (message.method === 'Runtime.exceptionThrown') {
            console.error('Browser error:', message.params.exceptionDetails.exception?.description || message.params.exceptionDetails.text);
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
    await send('Runtime.enable', {}, sessionId);
    const evaluate = async (expression) => {
        const result = await send("Runtime.evaluate", {expression, awaitPromise: true, returnByValue: true}, sessionId);
        if (result.exceptionDetails) throw new Error(JSON.stringify(result.exceptionDetails));
        return result.result.value;
    };
    const waitFor = (expression) => evaluate(`(async () => {
        const deadline = Date.now() + 10000;
        while (!(${expression})) {
            if (Date.now() > deadline) throw new Error('Timed out: ' + ${JSON.stringify(expression)});
            await new Promise(resolve => setTimeout(resolve, 25));
        }
        return true;
    })()`).catch(async (error) => {
        console.error(await evaluate(`JSON.stringify({id: window.taskPage?.detailId,
            request: window.taskPage?.detailRequest, pending: window.taskPage?.detailPending,
            detail: document.querySelector('[data-task-detail]')?.innerText,
            error: document.querySelector('[data-task-detail-error]')?.innerText,
            selected: window.taskPage?.selectedItems, removing: window.taskPage?.removing,
            usage: {widget: !!window.usageWidget, search: location.search,
                html: (document.querySelector('#tasks')?.innerHTML || '').slice(0, 300)},
            confirm: {classes: $('#confirmActionModal').attr('class'), shown: $('#confirmActionModal').data('bs.modal')?._isShown,
                transition: $('#confirmActionModal').data('bs.modal')?._isTransitioning},
            taskModal: {classes: $('#taskDetailModal').attr('class'), shown: $('#taskDetailModal').data('bs.modal')?._isShown,
                transition: $('#taskDetailModal').data('bs.modal')?._isTransitioning},
            pageState: {hidden: document.hidden, auto: window.taskPage?.autoRefresh, timer: window.taskPage?.timer,
                connected: window.taskPage?.view?.[0]?.isConnected, pending: window.taskPage?.pending}})`));
        throw error;
    });
    const check = async (name, expression) => {
        assert.equal(await evaluate(expression), true, name);
        console.log("PASS " + name);
    };
    const click = (selector) => evaluate(`document.querySelector(${JSON.stringify(selector)}).click()`);
    const filter = (state, query = "") => evaluate(`
        $('[data-task-state]').val(${JSON.stringify(state)}).trigger('change');
        $('[data-task-search]').val(${JSON.stringify(query)}).trigger('input');`);
    await send("Emulation.setDeviceMetricsOverride", {width: 1440, height: 1000, deviceScaleFactor: 1, mobile: false}, sessionId);
    if (!process.env.LIGHTSTAR_TEST_NAV_ONLY && !process.env.LIGHTSTAR_TEST_KEYS_ONLY) {
        await send("Page.navigate", {url}, sessionId);
        await waitFor("window.taskPage?.loaded && !taskPage.pending");
        await check("all states, localized labels and visible 0% progress", `
            $('[data-task-id]').length === 4 && $('[data-table]').text().includes('等待中') &&
            $('[data-table]').text().includes('0%') && $('[data-task-summary]').text().includes('匹配 4 项')`);
        // Timestamps are local time with the zone offset, never a bare clock.
        await check("table timestamps carry the time zone offset",
            `/[+-]\\d\\d:\\d\\d/.test($('[data-table]').text())`);
        await check('Task Center is read-only and offers no batch create action', `
            $('#create').length === 0 && !document.body.innerText.includes('创建任务') &&
            $('[data-table-actions]').length === 1`);
        await check('running and pending tasks are not selectable', `$('[data-select-row]:disabled').length === 2`);
        await check("API data is rendered as text", `!window.injected && $('[data-table] img').length === 0 && $('[data-table]').text().includes('<img')`);
        await filter("failed", "BOB");
        await check("state and case-insensitive search combine", `$('[data-task-id]').length === 1 && $('[data-task-id]').attr('data-task-id') === 't-failed'`);
        await filter("", "done-2");
        await check("search includes created instance names", `$('[data-task-id]').length === 1 && $('[data-task-id]').attr('data-task-id') === 't-done'`);
        await filter("", "missing");
        await check("filtered empty state", `$('[data-task-id]').length === 0 && $('[data-table]').text().includes('没有匹配')`);
        await filter("running");
        await click('[data-task-id="t-running"]');
        await waitFor("!taskPage.detailPending && $('#taskDetailModal').hasClass('show') && !$('#taskDetailModal').data('bs.modal')._isTransitioning");
        await check("detail fields and instance link preserve node", `
            $('[data-task-detail]').text().includes('开始时间') &&
            $('[data-task-detail] a').attr('href') === '#/guest/batch-1?tab=tasks&node=edge'`);
        await check("detail timestamps carry the time zone offset",
            `/[+-]\\d\\d:\\d\\d/.test($('[data-task-detail]').text())`);
        await check("task detail dialog keeps a fixed content-sized frame", `
            (() => {
                const dialog = document.querySelector('#taskDetailModal .modal-dialog').getBoundingClientRect();
                const body = document.querySelector('#taskDetailModal .modal-body');
                window.__taskDetailSize = {width: Math.round(dialog.width), height: Math.round(dialog.height)};
                return window.__taskDetailSize.width === 800 && window.__taskDetailSize.height === 640 &&
                    body.scrollHeight <= body.clientHeight;
            })()`);
        items[0].state = "done";
        items[0].progress = 100;
        items[0].items.push("batch-2");
        items[0].finishedAt = "2026-12-07T08:01:00Z";
        await waitFor("$('[data-task-detail] a').length === 2 && $('[data-task-id]').length === 0");
        await check("automatic refresh updates detail and preserves filters", `
            $('[data-task-state]').val() === 'running' && $('[data-task-detail] [aria-valuenow]').attr('aria-valuenow') === '100'`);
        await click("[data-task-close]");
        await waitFor("!$('#taskDetailModal').hasClass('show') && !$('#taskDetailModal').data('bs.modal')._isTransitioning && $('.modal-backdrop').length === 0");
        await filter("");
        await evaluate("document.querySelector('tr[data-detail=\"0\"] td:nth-child(3)').click()");
        await waitFor("!taskPage.detailPending && $('#taskDetailModal').hasClass('show') && !$('#taskDetailModal').data('bs.modal')._isTransitioning");
        await check("clicking a task row opens its details", "taskPage.detailId === 't-running'");
        await click("[data-task-close]");
        await waitFor("!$('#taskDetailModal').hasClass('show') && !$('#taskDetailModal').data('bs.modal')._isTransitioning && $('.modal-backdrop').length === 0");
        await filter("done", "t-done");
        await click('[data-select-row]');
        await click('[data-table-action="0"]');
        await waitFor("!taskPage.detailPending && $('#taskDetailModal').hasClass('show') && !$('#taskDetailModal').data('bs.modal')._isTransitioning");
        await check("Actions → View details opens the selected task", `
            taskPage.detailId === 't-done' && $('[data-table-actions] .dropdown-item').first().text().includes('查看详情')`);
        await check("task detail dialog keeps its pinned frame for another task", `
            (() => {
                const dialog = document.querySelector('#taskDetailModal .modal-dialog').getBoundingClientRect();
                return Math.round(dialog.width) === window.__taskDetailSize.width &&
                    Math.round(dialog.height) === window.__taskDetailSize.height;
            })()`);
        await click("[data-task-close]");
        await waitFor("!$('#taskDetailModal').hasClass('show') && !$('#taskDetailModal').data('bs.modal')._isTransitioning && $('.modal-backdrop').length === 0");
        await filter("");
        await click("[data-task-auto]");
        const pausedCalls = calls.length;
        await evaluate("new Promise(resolve => setTimeout(resolve, 5300))");
        assert.equal(calls.length, pausedCalls, "paused refresh must issue no requests");
        console.log("PASS pause automatic refresh and close modal");
        listError = true;
        await click("#refresh");
        await waitFor("!taskPage.pending");
        await check("list error retains data and escapes diagnostics", `taskPage.items.length === 4 && !$('[data-task-list-error]').hasClass('d-none') && $('[data-task-list-error]').text().includes('<test>')`);
        listError = false;
        await click("#refresh");
        await waitFor("!taskPage.pending");
        await check("list refresh recovers", `$('[data-task-list-error]').hasClass('d-none')`);
        await filter("failed");
        detailError = true;
        await click('[data-task-id="t-failed"]');
        await waitFor("!taskPage.detailPending && !document.querySelector('[data-task-detail-error]').classList.contains('d-none')");
        detailError = false;
        await click("[data-task-retry]");
        await waitFor("!taskPage.detailPending && $('[data-task-detail] a').length === 1");
        await check("detail error retry, partial results and escaped failure reason", `
            $('[data-task-detail-error]').hasClass('d-none') && $('[data-task-detail]').text().includes('partial-1') &&
            $('[data-task-detail]').text().includes('disk failed') && $('[data-task-detail] img').length === 0`);
        detailError = true;
        await click("[data-task-retry]");
        await waitFor("!taskPage.detailPending");
        await check("detail refresh error retains the last successful results", `
            !$('[data-task-detail-error]').hasClass('d-none') && $('[data-task-detail] a').text() === 'partial-1'`);
        detailError = false;
        await click("[data-task-retry]");
        await waitFor("!taskPage.detailPending");
        await waitFor("$('#taskDetailModal').hasClass('show') && !$('#taskDetailModal').data('bs.modal')._isTransitioning");
        if (process.env.LIGHTSTAR_TEST_SCREENSHOT) {
            const {data} = await send("Page.captureScreenshot", {format: "png"}, sessionId);
            const {writeFile} = await import("node:fs/promises");
            await writeFile(process.env.LIGHTSTAR_TEST_SCREENSHOT, Buffer.from(data, "base64"));
        }
        await click("[data-task-close]");
        await waitFor("!$('#taskDetailModal').hasClass('show') && !$('#taskDetailModal').data('bs.modal')._isTransitioning && $('.modal-backdrop').length === 0");
        detailDelay = 400;
        await evaluate("taskPage.openDetail('t-failed'); taskPage.openDetail('t-done')");
        await waitFor("!taskPage.detailPending && $('[data-task-detail] a').length === 2");
        await check("stale detail response cannot overwrite the current task", `$('[data-task-detail]').text().includes('t-done') && !$('[data-task-detail]').text().includes('t-failed')`);
        await click("[data-task-close]");
        await waitFor("!$('#taskDetailModal').hasClass('show') && !$('#taskDetailModal').data('bs.modal')._isTransitioning && $('.modal-backdrop').length === 0");
        detailDelay = 0;
        await filter('pending');
        await check('pending tasks cannot be selected for deletion', `
            $('[data-select-row]').length === 1 && $('[data-select-row]').prop('disabled') &&
            $('[data-table-action="1"]').hasClass('disabled')`);
        await filter('failed');
        await click('[data-select-row]');
        await click('#refresh');
        await waitFor('!taskPage.pending');
        await check('selection survives polling and refers to the filtered task', `
            $('[data-select-row]').prop('checked') && taskPage.selectedItems.length === 1 && taskPage.selectedItems[0].id === 't-failed'`);
        await click('[data-table-action="1"]');
        await waitFor("$('#confirmActionModal').hasClass('show') && !$('#confirmActionModal').data('bs.modal')._isTransitioning");
        await check('delete confirmation offers guest cleanup and lists created guests', `
            $('[data-confirm-name]').text() === 't-failed' &&
            $('[data-task-delete-instances] input[type=checkbox]').prop('checked') === false &&
            $('[data-task-delete-instances]').text().includes('partial-1') &&
            $('[data-task-delete-instances]').text().includes('不勾选时只删除任务记录')`);
        await click('#confirmActionModal [name="cancel-btn"]');
        await waitFor("!$('#confirmActionModal').hasClass('show') && !$('#confirmActionModal').data('bs.modal')._isTransitioning && $('.modal-backdrop').length === 0");
        assert.equal(taskDeletes.length, 0, 'cancel must not delete a task');
        console.log('PASS cancelling deletion leaves task untouched');
        await check('selection remains available after cancelling deletion', `taskPage.selectedItems.length === 1 && !taskPage.removing && !$('[data-table-action="1"]').hasClass('disabled')`);
        taskDeleteError = true;
        await click('[data-table-action="1"]');
        await waitFor("$('#confirmActionModal').hasClass('show') && !$('#confirmActionModal').data('bs.modal')._isTransitioning");
        await click('#confirmActionModal [name="finish-btn"]');
        await waitFor("!$('#confirmActionModal').hasClass('show') && !$('#confirmActionModal').data('bs.modal')._isTransitioning && $('.modal-backdrop').length === 0 && !taskPage.removing");
        assert.equal(taskDeletes.length, 1);
        await check('failed task deletion retains the task', `taskPage.items.some(item => item.id === 't-failed') && $('[data-task-id="t-failed"]').length === 1`);
        taskDeleteError = false;
        await click('[data-table-action="1"]');
        await waitFor("$('#confirmActionModal').hasClass('show') && !$('#confirmActionModal').data('bs.modal')._isTransitioning");
        await click('#confirmActionModal [name="finish-btn"]');
        await waitFor("!taskPage.removing && !taskPage.pending && !taskPage.items.some(item => item.id === 't-failed')");
        assert.deepEqual(taskDeletes, ['t-failed', 't-failed']);
        assert.deepEqual(taskDeleteOptions, [null, null], 'record-only deletion must not pass the cleanup flag');
        await check('deletion removes the selected record and preserves other tasks and filters', `
            taskPage.items.length === 3 && $('[data-task-state]').val() === 'failed' &&
            $('[data-task-id]').length === 0 && taskPage.items.some(item => item.id === 't-pending')`);
        await filter("");
        await click('[data-select-all]');
        await check('select all includes finished tasks and skips pending tasks', `
            taskPage.selectedItems.length === 2 && taskPage.selectedItems.every(item => item.state === 'done')`);
        await click('[data-table-action="1"]');
        await waitFor("$('#confirmActionModal').hasClass('show') && !$('#confirmActionModal').data('bs.modal')._isTransitioning");
        await check('bulk delete lists every created guest before cleanup', `
            $('[data-task-delete-instances]').text().includes('batch-1') &&
            $('[data-task-delete-instances]').text().includes('done-1')`);
        await click('[data-task-delete-instances] input[type=checkbox]');
        await click('#confirmActionModal [name="finish-btn"]');
        await waitFor("!taskPage.removing && !taskPage.pending && taskPage.items.length === 1");
        assert.deepEqual(taskDeletes.slice(2), ['t-running', 't-done']);
        assert.deepEqual(taskDeleteOptions.slice(2), ['true', 'true'], 'cleanup flag must be sent for both tasks');
        await check('bulk deletion removes only selected terminal records', `taskPage.items[0].id === 't-pending' && $('[data-select-row]').prop('disabled')`);
        items = [];
        await click("#refresh");
        await waitFor("!taskPage.pending");
        await check("empty API list", `$('[data-table]').text().includes('暂无任务') && $('[data-task-summary]').text().includes('匹配 0 项')`);
        await click("[data-task-auto]");
        await waitFor("!taskPage.pending");
        await evaluate("$('#tasks').empty()");
        const detachedCalls = calls.length;
        await evaluate("new Promise(resolve => setTimeout(resolve, 5300))");
        assert.equal(calls.length, detachedCalls, "detached page must stop polling");
        console.log("PASS stop polling after page removal");
        items = structuredClone(baseTasks);
        await send("Page.navigate", {url: url.replace("lang=zh-CN", "lang=en-US")}, sessionId);
        await waitFor("window.taskPage?.loaded && !taskPage.pending");
        await check("English task controls and state labels", `document.body.innerText.includes('Auto refresh (5s)') && $('[data-table]').text().includes('Pending')`);
        await send("Emulation.setDeviceMetricsOverride", {width: 390, height: 844, deviceScaleFactor: 1, mobile: false}, sessionId);
        await check("filters fit a narrow viewport", `document.querySelector('[data-task-state]').getBoundingClientRect().right <= innerWidth`);
        await click('[data-task-id="t-failed"]');
        await waitFor("!taskPage.detailPending && $('#taskDetailModal').hasClass('show') && !$('#taskDetailModal').data('bs.modal')._isTransitioning");
        await check("detail dialog fits a narrow viewport", `
            (() => {
                const rect = document.querySelector('#taskDetailModal .modal-dialog').getBoundingClientRect();
                return rect.width <= innerWidth && rect.bottom <= innerHeight;
            })()`);
        await click("[data-task-close]");
        await waitFor("!$('#taskDetailModal').hasClass('show') && !$('#taskDetailModal').data('bs.modal')._isTransitioning");
    }
    if (!process.env.LIGHTSTAR_TEST_KEYS_ONLY && !process.env.LIGHTSTAR_TEST_TASKS_ONLY) for (const locale of ['en-US', 'zh-CN']) {
        await send('Page.navigate', {url: url.replace('lang=zh-CN', 'lang=' + locale).replace('/?lang=', '/?navigation=1&lang=')}, sessionId);
        await waitFor('window.navigationWidget && document.querySelector("[data-nav-count=automation]")');
        for (const width of [1440, 1024, 768, 390]) {
            await send('Emulation.setDeviceMetricsOverride', {width, height: 1000, deviceScaleFactor: 1, mobile: false}, sessionId);
            await evaluate(`window.countBaseline = null`);
            for (const count of [0, 9, 99, 100, 999, 1000, 999999999, Number.MAX_SAFE_INTEGER]) {
                await evaluate(`['instances','datastores','networks','devices','automation'].forEach(key => navigationWidget.setCount(key, ${count}))`);
                await check(`navigation ${locale} ${width}px count=${count} stays on one line`, `(() => {
                    const links = [...document.querySelectorAll('.nav-main .nav-link')];
                    const heights = links.map(link => link.getBoundingClientRect().height);
                    if (!window.countBaseline) window.countBaseline = heights;
                    return links.every((link, index) => {
                        const badge = link.querySelector('.nav-count');
                        if (!badge) return true;
                        const box = badge.getBoundingClientRect();
                        const row = link.getBoundingClientRect();
                        return Math.abs(heights[index] - window.countBaseline[index]) < 0.5 &&
                            box.height <= parseFloat(getComputedStyle(badge).lineHeight) + 1 &&
                            box.right <= row.right + 0.5 && badge.scrollWidth <= badge.clientWidth + 1 &&
                            badge.textContent === ${JSON.stringify(count > 99 ? '99+' : String(count))} &&
                            badge.title === ${JSON.stringify(String(count))} &&
                            badge.getAttribute('aria-label').endsWith(': ' + ${JSON.stringify(String(count))});
                    });
                })()`);
            }
        }
        await evaluate("navigationWidget.setCount('automation', '—')");
        await check(`navigation ${locale} unavailable count clears tooltip`, `
            $('[data-nav-count=automation]').text() === '—' && !$('[data-nav-count=automation]').attr('title')`);
    }
    // A guest who signed in with an API token sees the Automation rail entry
    // and its permission groups; a password guest keeps the old navigation.
    if (!process.env.LIGHTSTAR_TEST_KEYS_ONLY && !process.env.LIGHTSTAR_TEST_TASKS_ONLY) {
        await send('Page.navigate', {url: url.replace('/?lang=', '/?navigation=1&nav-token=1&lang=')}, sessionId);
        await waitFor("window.navigationWidget && $('#navigation #automation').length === 1");
        await check('guest token navigation exposes the Automation Center and its group', `
            $('#navigation #automation').length === 1 &&
            $('#navigation [data-token-groups]').length === 1 &&
            $('#navigation [data-token-group="instance-write"]').length === 1 &&
            $('#navigation [data-token-group="instance-read"]').length === 0`);
        await send('Page.navigate', {url: url.replace('/?lang=', '/?navigation=1&nav-guest=1&lang=')}, sessionId);
        await waitFor("window.navigationWidget && $('#navigation #instances').length === 1");
        await check('password guest navigation keeps the Automation Center hidden', `
            $('#navigation #automation').length === 0 &&
            $('#navigation [data-token-groups]').length === 0 &&
            $('#navigation [data-token-group="instance-write"]').length === 0`);
    }
    if (!process.env.LIGHTSTAR_TEST_NAV_ONLY && !process.env.LIGHTSTAR_TEST_KEYS_ONLY && !process.env.LIGHTSTAR_TEST_TASKS_ONLY) {
        // Guest token Automation Center: tabs and actions follow the scopes the
        // server rendered into <hyper>.
        // A distinct query string forces a full reload when only the hash
        // (active tab) changes; a hash-only navigation would not re-run the
        // fixture module.
        const automationTokenURL = (scopes, groups, tab, extra = '') => url
            .replace('/?lang=', `/?page=automation-token&scopes=${encodeURIComponent(scopes)}&groups=${encodeURIComponent(groups)}${extra}&lang=`)
            .replace('#/automation?tab=tasks&node=edge', '#/automation?tab=' + tab);
        await send("Emulation.setDeviceMetricsOverride", {width: 1440, height: 1000, deviceScaleFactor: 1, mobile: false}, sessionId);
        await send('Page.navigate', {url: automationTokenURL('instance:rw', 'instance-write', 'environments')}, sessionId);
        await waitFor("window.automationPage && $('#automation-content [data-table] tr[data-detail]').length === 1");
        await check('instance-write token opens Automation with scope-gated tabs', `
            $('.devices-tab').length === 4 &&
            $('.devices-tab[href*="tab=secrets"]').length === 0 &&
            $('.devices-tab[href*="tab=environments"]').hasClass('is-active') &&
            $('#automation-content #create').length === 1`);
        await evaluate("$('#automation-content [data-select-row]').first().click()");
        await check('instance-write token gets the environment write actions', `
            $('[data-table-actions] .dropdown-item').length === 5 &&
            $('[data-table-actions]').text().includes('复制环境')`);
        await send('Page.navigate', {url: automationTokenURL('instance:r', 'instance-read', 'environments')}, sessionId);
        await waitFor("window.automationPage && $('#automation-content [data-table] tr[data-detail]').length === 1");
        await check('instance-read token sees the Automation Center read-only', `
            $('.devices-tab').length === 4 &&
            $('#automation-content #create').length === 0 &&
            $('#automation-content [data-table]').text().includes('app-dev')`);
        await evaluate("$('#automation-content [data-select-row]').first().click()");
        await check('instance-read token gets no catalog or guest write actions', `
            $('[data-table-actions] .dropdown-item').length === 3 &&
            !$('[data-table-actions]').text().includes('复制环境') &&
            !$('[data-table-actions]').text().includes('删除')`);
        await send('Page.navigate', {url: automationTokenURL('template:rw image:rw secret:rw', 'catalog-write', 'templates', '&view=templates')}, sessionId);
        await waitFor("window.automationPage && $('#automation-content [data-table] tr[data-detail]').length > 0");
        await check('catalog-write token manages the catalog and sees deploy keys', `
            $('.devices-tab').length === 5 &&
            $('.devices-tab[href*="tab=secrets"]').length === 1 &&
            $('#automation-content #create').length === 1`);
        await send('Page.navigate', {url: automationTokenURL('template:rw image:rw secret:rw', 'catalog-write', 'images', '&view=images')}, sessionId);
        await waitFor("window.automationPage && $('#automation-content #uploadImage').length === 1");
        await check('catalog-write token may register images', `
            $('#automation-content #uploadImage').length === 1 &&
            $('.devices-tab[href*="tab=secrets"]').length === 1`);
    }
    if (!process.env.LIGHTSTAR_TEST_NAV_ONLY && !process.env.LIGHTSTAR_TEST_TASKS_ONLY) {
        await send('Emulation.setDeviceMetricsOverride', {width: 1440, height: 1000, deviceScaleFactor: 1, mobile: false}, sessionId);
        await send('Page.navigate', {url: url.replace('/?lang=', '/?keys=1&lang=')}, sessionId);
        await waitFor('window.keysPage?.items.length === 2');
        await check('key management distinguishes generated deploy keys and imported public keys', `
            $('[data-table]').text().includes('部署密钥') && $('[data-table]').text().includes('SSH 公钥')`);
        await click('[data-key-index="0"]');
        await waitFor("$('#deployKeyRevealModal').hasClass('show') && !$('#deployKeyRevealModal').data('bs.modal')._isTransitioning");
        await check('existing deploy key public half remains viewable', `
            $('#deployKeyPlain').val().endsWith('deploy@test') && $('[data-key-download]').attr('download') === 'gh-deploy.pub'`);
        await evaluate("Object.defineProperty(navigator, 'clipboard', {configurable: true, value: {writeText: async text => { window.copiedPublicKey = text; }}})");
        await click('[data-key-copy]');
        await check('copy action copies the complete public key', "window.copiedPublicKey === $('#deployKeyPlain').val()");
        await send('Browser.setDownloadBehavior', {behavior: 'allow', downloadPath: resolve(profile, 'downloads')});
        await click('[data-key-download]');
        let downloaded;
        for (let attempt = 0; attempt < 100; attempt++) {
            try { downloaded = await readFile(resolve(profile, 'downloads/gh-deploy.pub'), 'utf8'); break; }
            catch { await new Promise(done => setTimeout(done, 50)); }
        }
        assert.equal(downloaded, savedKeys[0].publicKey + '\n', 'download must contain the public key only');
        console.log('PASS public key downloads as a .pub file with exact content');
        await click('[data-key-close]');
        await waitFor("!$('#deployKeyRevealModal').hasClass('show') && !$('#deployKeyRevealModal').data('bs.modal')._isTransitioning && $('.modal-backdrop').length === 0");
        await evaluate("document.querySelector('tr[data-detail=\"1\"] td:nth-child(3)').click()");
        await waitFor("$('#deployKeyRevealModal').hasClass('show') && !$('#deployKeyRevealModal').data('bs.modal')._isTransitioning");
        await check('clicking a key row opens its details', `
            $('[data-key-name]').text() === 'laptop' && $('[data-key-type]').text().includes('SSH 公钥') &&
            $('#deployKeyPlain').val().includes('laptop@test')`);
        await click('[data-key-close]');
        await waitFor("!$('#deployKeyRevealModal').hasClass('show') && !$('#deployKeyRevealModal').data('bs.modal')._isTransitioning && $('.modal-backdrop').length === 0");
        await click('[data-select-row]');
        await click('[data-table-action="0"]');
        await waitFor("$('#deployKeyRevealModal').hasClass('show') && !$('#deployKeyRevealModal').data('bs.modal')._isTransitioning");
        await check('Actions → View details opens the selected key', `
            $('[data-key-name]').text() === 'gh-deploy' && $('[data-key-type]').text().includes('部署密钥')`);
        await click('[data-key-close]');
        await waitFor("!$('#deployKeyRevealModal').hasClass('show') && !$('#deployKeyRevealModal').data('bs.modal')._isTransitioning");
        await click('[data-import-public-key]');
        await waitFor("$('#importSSHKeyModal').hasClass('show') && !$('#importSSHKeyModal').data('bs.modal')._isTransitioning");
        await evaluate(`$('#importSSHKeyModal [name=name]').val('workstation');
            const upload = new DataTransfer();
            upload.items.add(new File([${JSON.stringify(loginPublicKey)}], 'id_ed25519.pub', {type: 'text/plain'}));
            const input = document.querySelector('[data-key-file]');
            input.files = upload.files; input.dispatchEvent(new Event('change', {bubbles: true}));`);
        await waitFor(`$('#importSSHKeyModal [name=publicKey]').val() === ${JSON.stringify(loginPublicKey)}`);
        console.log('PASS import dialog reads a .pub file');
        keyImportError = true;
        await click('#importSSHKeyModal [data-key-submit]');
        await waitFor("!$('#importSSHKeyModal').data('saving') && !$('#importSSHKeyModal [data-key-error]').hasClass('d-none')");
        await check('failed public key import preserves form values and escapes errors', `
            $('#importSSHKeyModal [name=name]').val() === 'workstation' &&
            $('#importSSHKeyModal [data-key-error]').text().includes('<test>') && $('#importSSHKeyModal test').length === 0`);
        keyImportError = false;
        await evaluate("keysPage.createKey($('#importSSHKeyModal'), true); keysPage.createKey($('#importSSHKeyModal'), true)");
        await waitFor("keysPage.items.length === 3 && !$('#importSSHKeyModal').hasClass('show') && !$('#importSSHKeyModal').data('bs.modal')._isTransitioning && $('.modal-backdrop').length === 0");
        assert.equal(keyRequests.length, 2, 'retry must not double submit');
        assert.deepEqual(keyRequests[1], {name: 'workstation', type: 'ssh_public_key', publicKey: loginPublicKey});
        await check('imported public key is saved without reopening it', `
            !$('#deployKeyRevealModal').hasClass('show') &&
            $('#lightstar-toast').text().includes('SSH 公钥已导入') &&
            keysPage.items.some(key => key.name === 'workstation' && key.type === 'ssh_public_key')`);
        await evaluate("keysPage.removeSelected([keysPage.items.find(key => key.name === 'workstation')], {success: 'deploy key deleted', canForce: true, key: 'name'})");
        await waitFor('keysPage.items.length === 2');
        await check('imported public keys can be removed without removing deploy keys', "keysPage.items.some(key => key.name === 'gh-deploy') && !keysPage.items.some(key => key.name === 'workstation')");
        await click('#create');
        await waitFor("$('#createDialogModal').hasClass('show') && !$('#createDialogModal').data('bs.modal')._isTransitioning");
        await evaluate("$('#createDialogModal [name=name]').val('ci-deploy')");
        await click('#createDialogModal [data-key-submit]');
        await waitFor("keysPage.items.length === 3 && $('#deployKeyRevealModal').hasClass('show') && !$('#deployKeyRevealModal').data('bs.modal')._isTransitioning");
        await check('generated deploy key still opens its public key', `
            $('[data-key-name]').text() === 'ci-deploy' && $('#deployKeyPlain').val() === ${JSON.stringify(loginPublicKey)}`);
        await click('[data-key-close]');
        await waitFor("!$('#deployKeyRevealModal').hasClass('show') && !$('#deployKeyRevealModal').data('bs.modal')._isTransitioning && $('.modal-backdrop').length === 0");
        await evaluate("keysPage.removeSelected([keysPage.items.find(key => key.name === 'ci-deploy')], {success: 'deploy key deleted', canForce: true, key: 'name'})");
        await waitFor('keysPage.items.length === 2');
        const environmentURL = url.replace('/?lang=', '/?environment=1&lang=').replace('tab=tasks', 'tab=environments');
        await send('Page.navigate', {url: environmentURL}, sessionId);
        await waitFor('window.environmentPage?.createWid?.keys.length === 2');
        await check('project credentials exclude public-only keys', `$('#envSecret option').length === 2 && $('#envSecret option[value=laptop]').length === 0 && $('#envSecret option[value=gh-deploy]').length === 1`);
        await evaluate("$('#envSshKeys').val('ssh-ed25519 AAAA manual@test'); $('[data-add-saved-key]').click().click()");
        await check('environment form merges manual and imported login keys as separate lines', `
            environmentPage.createWid.data().sshKeys.length === 2 && environmentPage.createWid.data().sshKeys[1] === ${JSON.stringify(loginPublicKey)}`);
        await click('#create');
        await waitFor("$('#createDialogModal').hasClass('show') && !$('#createDialogModal').data('bs.modal')._isTransitioning");
        await check('New Environment offers the guest clone mode', `
            $('#envClone').val() === 'linked' && $('#envClone option').length === 2 &&
            $('#envClone option[value=full]').length === 1`);
        await click('#createDialogModal [name=finish-btn]');
        await check('invalid New Environment input keeps the form open and creates no task', `
            $('#createDialogModal').hasClass('show') && !$('[data-environment-error]').hasClass('d-none')`);
        assert.equal(environmentRequests.length, 0);
        await evaluate("$('#envProject').val('https://github.com/acme/app.git').trigger('input')");
        await check('GitHub URL detects the provider and derives the guest path', `
            $('#envProvider').val() === 'github' && $('[data-repo-provider]').text() === 'GitHub' &&
            $('#envPath').val() === '/home/ubuntu/app' && $('#envSecret').val() === '' &&
            $('[data-repo-key-hint]').hasClass('d-none') && $('[data-repo-hint]').text().includes('GitHub')`);
        await evaluate(`$('#envProject').val('git fetch "ssh://user@gerrit.example.com:29418/demo" refs/changes/18/98518/1 && git checkout FETCH_HEAD').trigger('input')`);
        await check('Gerrit SSH URL selects a deploy key and derives its path', `
            $('#envProvider').val() === 'gerrit' && $('[data-repo-provider]').text() === 'Gerrit' &&
            $('#envSecret').val() === 'gh-deploy' && $('#envPath').val() === '/home/ubuntu/demo' &&
            $('[data-path-hint]').text().includes('自动生成')`);
        await click('[data-test-project]');
        await waitFor("$('[data-preflight-result]').text().includes('仓库可访问')");
        assert.deepEqual(preflightRequests[0], {url: 'ssh://user@gerrit.example.com:29418/demo', ref: 'refs/changes/18/98518/1', secretRef: 'gh-deploy', branches: true});
        await evaluate(`$('#envAutoUrl').val('git fetch https://gerrit.example.com/auto refs/changes/42/142/3').trigger('input')`);
        await check('project and automation refs are independent and survive form serialization', `
            $('#envRef').val() === 'refs/changes/18/98518/1' &&
            environmentPage.createWid.data().project.ref === 'refs/changes/18/98518/1' &&
            environmentPage.createWid.data().project.auto.url === 'https://gerrit.example.com/auto' &&
            environmentPage.createWid.data().project.auto.ref === 'refs/changes/42/142/3'`);
        await evaluate("$('#envAutoUrl').val('').trigger('input')");
        await check('project access test reports a reachable repository', `
            $('[data-preflight-result]').hasClass('text-success') && $('#envProject').val().includes('gerrit')`);
        preflightFailure = true;
        await evaluate("$('#envProject').val('git@github.com:acme/missing.git').trigger('input')");
        await check('changing repositories clears pasted patch sets', `$('#envRef').val() === '' && $('#envAutoRef').val() === ''`);
        await click('[data-test-project]');
        await waitFor("$('[data-preflight-result]').hasClass('text-danger') && $('[data-preflight-result]').text().includes('仓库不可访问')");
        assert.equal(preflightRequests.length, 2, 'second access test must reach the preflight endpoint');
        await check('project access test surfaces repository errors', `
            $('[data-preflight-result]').text().includes('仓库不可访问') &&
            $('[data-preflight-result]').text().includes('<test>') && $('[data-preflight-result] test').length === 0`);
        preflightFailure = false;
        await check('post-create commands are collapsed by default', `
            !$('#envPostCollapse').hasClass('show') &&
            $('[data-target="#envPostCollapse"]').attr('aria-expanded') === 'false'`);
        const postCommands = 'sudo apt install -y make\nmake test';
        await evaluate(`$('#envName').val('app-env'); $('#envProject').val('git@github.com:acme/app.git').trigger('input'); $('#envClone').val('full'); $('#envSshKeys').val(${JSON.stringify(loginPublicKey)}); $('#envPost').val(${JSON.stringify(postCommands)})`);
        await check('New Environment preserves multiline post commands', `
            document.querySelector('#envPost').tagName === 'TEXTAREA' && environmentPage.createWid.data().project.postCreate === ${JSON.stringify(postCommands)}`);
        environmentSubmissionError = true;
        await click('#createDialogModal [name=finish-btn]');
        await waitFor("!environmentPage.createWid.pending");
        await check('New Environment submission errors preserve the form', `
            $('#createDialogModal').hasClass('show') && $('#envName').val() === 'app-env' &&
            $('#envPost').val() === ${JSON.stringify(postCommands)} &&
            $('[data-environment-error]').text().includes('<test>') && $('[data-environment-error] test').length === 0`);
        environmentSubmissionError = false;
        await evaluate("$('#createDialogModal [name=finish-btn]').click().click()");
        await waitFor("window.taskPage?.detailId === 't-environment-2' && !taskPage.detailPending && $('#taskDetailModal').hasClass('show')");
        assert.equal(environmentRequests.length, 2, 'New Environment must not double-submit');
        assert.equal(environmentRequests[1].async, 'true');
        assert.equal(environmentRequests[1].body.project.postCreate, postCommands, 'post-command line breaks must survive JSON submission');
        assert.equal(environmentRequests[1].body.clone, 'full', 'clone mode must be submitted');
        await check('New Environment opens its task on the selected node', `
            location.hash.includes('tab=tasks') && location.hash.includes('node=edge') && location.hash.includes('task=t-environment-2') &&
            $('[data-task-detail]').text().includes('app-env') && $('[data-task-detail]').text().includes('检查仓库访问')`);
        await filter('', 'app-env');
        await check('environment tasks are searchable by target before a guest exists', `$('[data-task-id]').length === 1 && $('[data-task-id]').attr('data-task-id') === 't-environment-2'`);
        Object.assign(items.find(item => item.id === 't-environment-2'), {state: 'failed', errorCode: 'project_unreachable', error: 'Permission denied (publickey)', finishedAt: '2026-12-07T10:00:00Z'});
        // Refresh explicitly: headless Chrome may report the tab as hidden and
        // the page intentionally pauses its five-second polling then.
        await click('[data-task-retry]');
        await waitFor("!taskPage.detailPending && $('[data-task-detail]').text().includes('Permission denied (publickey)')");
        await check('environment preflight failures remain visible in task details', `
            $('[data-task-detail]').text().includes('project_unreachable') && $('[data-task-detail]').text().includes('失败')`);
        const failedTaskURL = await evaluate('location.href');
        await send('Page.navigate', {url: failedTaskURL}, sessionId);
        await waitFor("window.taskPage?.detailId === 't-environment-2' && !taskPage.detailPending");
        await check('task deep links survive a page reload', `$('[data-task-detail]').text().includes('Permission denied (publickey)')`);
        await send('Page.navigate', {url: environmentURL}, sessionId);
        await waitFor('window.environmentPage?.createWid?.keys.length === 2');
        await click('#create');
        await waitFor("$('#createDialogModal').hasClass('show') && !$('#createDialogModal').data('bs.modal')._isTransitioning");
        await evaluate("$('#envName').val('app-env-done'); $('#envProject').val('https://github.com/acme/app.git')");
        await click('#createDialogModal [name=finish-btn]');
        await waitFor("window.taskPage?.detailId === 't-environment-3' && !taskPage.detailPending");
        Object.assign(items.find(item => item.id === 't-environment-3'), {stage: 'creating', progress: 45});
        await click('[data-task-retry]');
        await waitFor('!taskPage.detailPending');
        await check('environment task shows the creation stage and progress', `$('[data-task-detail]').text().includes('创建实例') && $('[data-task-detail] [aria-valuenow]').attr('aria-valuenow') === '45'`);
        Object.assign(items.find(item => item.id === 't-environment-3'), {stage: 'done', state: 'done', progress: 100, items: ['app-env-done']});
        await click('[data-task-retry]');
        await waitFor('!taskPage.detailPending');
        await check('successful environment tasks link to the created guest', `
            $('[data-task-detail]').text().includes('环境已创建') && $('[data-task-detail] a').attr('href').includes('/guest/app-env-done') &&
            $('[data-task-detail] a').attr('href').includes('node=edge') && $('[data-task-detail] [aria-valuenow]').attr('aria-valuenow') === '100'`);

        // Every Automation Center tab exposes the same detail dialog: clicking a
        // row or using Actions → View details inspects the record read-only.
        templates = structuredClone(baseTemplates);
        images = structuredClone(baseImages);
        tokens = structuredClone(baseTokens);
        environments = structuredClone(baseEnvironments);
        const detailURL = (page) => url.replace('/?lang=', `/?page=${page}&lang=`);
        await check('guest architecture has its own column after the name', `
            (async () => {
                const {Instances} = await import('/static/js/container/instances.js');
                const {InstanceTableWid} = await import('/static/js/widget/instance/instancetable.js');
                const table = $(Instances.prototype.template()).find('#instances table');
                const widget = new InstanceTableWid({});
                const guest = {uuid: 'guest-uuid', name: 'example', graphics: [], maxMem: 1024};
                const rows = table.find('tbody').html(widget.render({items: [{...guest, arch: 'x86_64'}, guest]}));
                return table.find('th').eq(3).text() === '架构' &&
                    rows.find('tr').first().find('td').length === 12 &&
                    rows.find('tr').first().find('td').eq(2).text() === 'example' &&
                    rows.find('tr').first().find('td').eq(3).text() === 'x86_64' &&
                    rows.find('tr').eq(1).find('td').eq(3).text() === '—' &&
                    rows.find('[data-filter-empty] td').attr('colspan') === '12';
            })()`);
        await check('manual guest creation preserves architecture and lets the node choose the ARM CPU', `
            (async () => {
                const {InstanceCreateWid} = await import('/static/js/widget/instance/instancecreate.js');
                const {InstanceApi} = await import('/static/js/api/instanceapi.js');
                const root = $('<div id="arch-guest"></div>').appendTo('body');
                new InstanceCreateWid({id: '#arch-guest'});
                const arch = root.find('#guestArch');
                const cpu = root.find('select[name=cpuMode]');
                const body = () => new InstanceApi({}).schema(Object.fromEntries(new FormData(root.find('form')[0])));
                const initial = body().arch === '';
                arch.val('aarch64').trigger('change');
                const arm = body().arch === 'aarch64' && cpu.prop('disabled') && !body().cpuMode;
                arch.val('x86_64').trigger('change');
                const pc = body().arch === 'x86_64' && !cpu.prop('disabled') && body().cpuMode === 'host-passthrough';
                root.remove();
                return initial && arm && pc;
            })()`);
        const openRowStep = async (page, cell) => {
            await send('Page.navigate', {url: detailURL(page)}, sessionId);
            await waitFor('window.detailPage?.items.length > 0');
            await evaluate(`document.querySelector('tr[data-detail="0"] td:nth-child(${cell})').click()`);
            await waitFor("$('#detailModal').hasClass('show') && !$('#detailModal').data('bs.modal')._isTransitioning");
        };
        await openRowStep('templates', 2);
        await check('template row click opens its detail dialog', `
            $('[data-detail-title]').text() === '实例模板详情' &&
            $('[data-detail-content]').text().includes('aarch64') &&
            $('[data-detail-content]').text().includes('10G') && $('[data-detail-content]').text().includes('2G') && $('[data-detail-content]').text().includes('virbr0') &&
            $('[data-detail-content]').text().includes('受保护') && $('[data-detail-content]').text().includes('ubuntu-24.04')`);
        await click('[data-detail-close]');
        await waitFor("!$('#detailModal').hasClass('show') && !$('#detailModal').data('bs.modal')._isTransitioning && $('.modal-backdrop').length === 0");
        await click('[data-select-row]');
        await evaluate("new Promise(resolve => setTimeout(resolve, 150))");
        await check('selecting a row does not open the detail dialog', `
            !$('#detailModal').hasClass('show') && !$('#more').prop('disabled') &&
            $('[data-table-action="0"]').text().includes('查看详情')`);
        await click('[data-table-action="0"]');
        await waitFor("$('#detailModal').hasClass('show') && !$('#detailModal').data('bs.modal')._isTransitioning");
        await check('Actions → View details opens the selected template', `$('[data-detail-title]').text() === '实例模板详情'`);
        await check('template detail offers an instantiate button', `
            $('[data-detail-actions] [data-detail-action]').length === 1 &&
            $('[data-detail-actions]').text().includes('创建实例')`);
        await click('[data-detail-actions] [data-detail-action="0"]');
        await waitFor(`!$('#detailModal').hasClass('show') && !$('#detailModal').data('bs.modal')._isTransitioning &&
            $('#instantiateModal').hasClass('show') && !$('#instantiateModal').data('bs.modal')._isTransitioning`);
        await check('template detail instantiate opens the prefilled dialog', `
            $('#instantiateTemplateName').text() === 'ubuntu' && $('#instantiateUser').val() === 'ubuntu' &&
            $('.modal-backdrop').length === 1`);
        await click('#instantiateModal [name=cancel-btn]');
        await waitFor("!$('#instantiateModal').hasClass('show') && !$('#instantiateModal').data('bs.modal')._isTransitioning && $('.modal-backdrop').length === 0");
        // Template sizing is edited in GB (memory in G, minimum disk in G) and
        // converted to the canonical API units (MiB, "<n>GiB").
        await send('Page.navigate', {url: detailURL('templates')}, sessionId);
        await waitFor('window.detailPage?.items.length > 0');
        await click('#create');
        await waitFor("$('#createDialogModal').hasClass('show') && !$('#createDialogModal').data('bs.modal')._isTransitioning");
        await check('template form sizes memory and minimum disk in GB', `
            $('#createDialogModal [name=defaultMem]').val() === '2' &&
            $('#createDialogModal [name=minDisk]').val() === '10' &&
            $('#createDialogModal [name=minDiskUnit]').val() === 'GiB' &&
            $('label[for=templateMem]').text().includes('(G)')`);
        await evaluate(`
            const form = $('#createDialogModal form');
            form.find('[name=name]').val('ui-template');
            form.find('select[name=image]').val('ubuntu-24.04');
            form.find('[name=defaultMem]').val('4');
            form.find('[name=minDisk]').val('20');
        `);
        await click('#createDialogModal [name=finish-btn]');
        await waitFor("window.detailPage.items.some(item => item.name === 'ui-template')");
        assert.equal(templateRequests.length, 1, 'template create must submit exactly once');
        assert.equal(templateRequests[0].name, 'ui-template');
        assert.equal(templateRequests[0].image, 'ubuntu-24.04');
        assert.equal(templateRequests[0].defaultMem, 4096, 'memory must be converted from GB to MiB');
        assert.equal(templateRequests[0].minDisk, '20GiB', 'minimum disk must be submitted as a GiB string');
        console.log('PASS template create converts GB sizing to the API units');
        await openRowStep('images', 2);
        await check('image row click shows format, size, checksum and escapes metadata', `
            $('[data-detail-content]').text().includes('aarch64') &&
            $('[data-detail-title]').text() === '镜像详情' && $('[data-detail-content]').text().includes('1.0 GiB') &&
            $('[data-detail-content]').text().includes(${JSON.stringify('a'.repeat(64))}) &&
            $('[data-detail-content]').text().includes('<img') && $('[data-detail-content] img').length === 0 && !window.injected`);
        await click('[data-detail-close]');
        await waitFor("!$('#detailModal').hasClass('show') && !$('#detailModal').data('bs.modal')._isTransitioning");
        await click('#uploadImage');
        await waitFor("$('#uploadImageModal').hasClass('show') && !$('#uploadImageModal').data('bs.modal')._isTransitioning");
        await check('image upload button uses the amber outline on the dark toolbar', `(() => {
            const style = getComputedStyle(document.querySelector('#uploadImage'));
            return style.color === 'rgb(201, 171, 115)' && style.borderTopColor === 'rgba(201, 171, 115, 0.42)';
        })()`);
        await check('image upload file picker is readable on the dark dialog', `(() => {
            const input = document.querySelector('#uploadLocal');
            const style = getComputedStyle(input);
            const button = getComputedStyle(input, '::file-selector-button');
            return style.color === 'rgb(227, 227, 227)' &&
                button.color === 'rgb(240, 240, 240)' &&
                button.backgroundColor === 'rgba(156, 156, 156, 0.12)';
        })()`);
        await check('image upload dialog offers local and URL sources', `
            $('#uploadArch option').map((_, el) => el.value).get().join(',') === ',x86_64,aarch64' &&
            $('#imageArch option').map((_, el) => el.value).get().join(',') === ',x86_64,aarch64' &&
            $('#uploadImageModal [name=source]').val() === 'local' &&
            !$('#uploadImageModal [data-source=local]').hasClass('d-none') &&
            $('#uploadImageModal [data-source=url]').hasClass('d-none')`);
        await evaluate("$('#uploadImageModal [name=source]').val('url').trigger('change')");
        await check('image upload dialog switches to the remote URL source', `
            !$('#uploadImageModal [data-source=url]').hasClass('d-none') &&
            $('#uploadImageModal [data-source=local]').hasClass('d-none')`);
        await click('#uploadImageModal [name=cancel-btn]');
        await waitFor("!$('#uploadImageModal').hasClass('show')");
        await openRowStep('tokens', 2);
        await check('token row click shows groups, scopes, expiry and usage', `
            $('[data-detail-title]').text() === '访问令牌详情' &&
            $('[data-detail-content]').text().includes('instance:rw') && $('[data-detail-content]').text().includes('最近使用') &&
            $('[data-detail-content]').text().includes('<b>instance:r</b>') && $('[data-detail-content] b').length === 0 &&
            $('[data-detail-content] [data-token-group="instance-write"]').length === 1`);
        await click('[data-detail-close]');
        await waitFor("!$('#detailModal').hasClass('show') && !$('#detailModal').data('bs.modal')._isTransitioning");

        // Token administration now lives in the admin Users page. The Access
        // Tokens tab embeds the same widget, always targets the local node and
        // creates tokens for the selected owner.
        tokens = structuredClone(baseTokens);
        // A distinct query string forces a full reload when only the hash
        // filter changes; an in-page hash edit would not re-run the fixture.
        const usersURL = (hash, extra = '') => url.replace('/?lang=', `/?page=users${extra}&lang=`)
            .replace('#/automation?tab=tasks&node=edge', hash);
        await send('Page.navigate', {url: usersURL('#/users?tab=tokens')}, sessionId);
        await waitFor("window.usersPage && window.usersPage.tokenPage?.users.length === 2 && $('#users-content [data-table] tr[data-detail]').length === 2");
        await check('Users page embeds the Access Tokens tab without its own card header', `
            $('[data-user-tab="users"]').length === 1 && $('[data-user-tab="tokens"]').hasClass('is-active') &&
            $('#users-content .automation-page').length === 1 &&
            $('#users-content .automation-page.card').length === 0 &&
            $('#users-content [data-table]').text().includes('ci-runner') &&
            $('#users-content [data-table]').text().includes('readonly') &&
            $('#users-content [data-token-group="instance-write"]').length === 1 &&
            $('#users-content [data-token-group="instance-read"]').length === 1 &&
            $('[data-token-user-filter]').length === 0`);
        await click('#users-content #create');
        await waitFor("$('#users-content #createDialogModal').hasClass('show') && !$('#users-content #createDialogModal').data('bs.modal')._isTransitioning");
        await check('token create dialog offers an owner select for every user', `
            $('#tokenOwner').length === 1 && $('#tokenOwner option').length === 2 &&
            $('#tokenOwner').val() === 'admin' && $('#tokenOwner').prop('disabled') === false`);
        await check('token create dialog only offers node permission groups', `
            $('#users-content #createDialogModal input[name="scopes"]').map((_, el) => el.value).get().join(',') ===
                'instance-read,instance-write,catalog-read,catalog-write,node-service' &&
            $('#users-content #createDialogModal input[name="scopes"]:checked').length === 1 &&
            $('#users-content #createDialogModal input[value="instance-write"]').prop('checked') === true &&
            $('#users-content #createDialogModal input[value="catalog-read"]').prop('checked') === false`);
        await click('#users-content #createDialogModal [name=cancel-btn]');
        await waitFor("!$('#users-content #createDialogModal').hasClass('show') && !$('#users-content #createDialogModal').data('bs.modal')._isTransitioning");

        // Deep link with a user filter: only that owner's tokens, and the
        // create dialog is locked to the filtered account.
        await send('Page.navigate', {url: usersURL('#/users?tab=tokens&user=bob', '&filtered=1')}, sessionId);
        await waitFor("window.usersPage && $('#users-content [data-table] tr[data-detail]').length === 1");
        await check('filtered Access Tokens tab shows one owner and a clearable badge', `
            $('#users-content [data-table]').text().includes('readonly') &&
            !$('#users-content [data-table]').text().includes('ci-runner') &&
            $('[data-token-user-filter]').text().includes('bob') && $('#showAllTokens').length === 1`);
        await click('#users-content #create');
        await waitFor("$('#users-content #createDialogModal').hasClass('show') && !$('#users-content #createDialogModal').data('bs.modal')._isTransitioning");
        await check('token create dialog locks the filtered owner', `
            $('#tokenOwner').val() === 'bob' && $('#tokenOwner').prop('disabled') === true &&
            $('#users-content #createDialogModal input[name="scopes"]').length === 5 &&
            $('#tokenGroup-env-automation').length === 0`);
        await evaluate("$('#tokenName').val('bob-ui'); $('#users-content #createDialogModal [name=finish-btn]').click()");
        await waitFor("window.usersPage.tokenPage.items.some(item => item.name === 'bob-ui') && $('#tokenRevealModal').hasClass('show')");
        assert.equal(localTokenRequests.length, 1, 'one local token create request');
        assert.equal(localTokenRequests[0].name, 'bob-ui');
        assert.equal(localTokenRequests[0].user, 'bob', 'the locked owner must travel in the create body');
        assert.deepEqual(localTokenRequests[0].scopes, ['instance-write'], 'the dialog posts group names, not fine scopes');
        await check('new token is revealed once with its group and added to the owner filter', `
            $('#tokenPlain').val().startsWith('lst_') &&
            $('#tokenReveal').text().includes('instance-write') && $('#tokenReveal').text().includes('instance:rw') &&
            $('#users-content [data-table]').text().includes('bob-ui') &&
            $('#users-content [data-table]').text().includes('readonly') &&
            $('#users-content [data-token-group="instance-write"]').length === 1`);
        // Reload the filtered page: modal transitions can overlap after the
        // create dialog closes, and a reload leaves a clean list to revoke from.
        await send('Page.navigate', {url: usersURL('#/users?tab=tokens&user=bob', '&after=1')}, sessionId);
        await waitFor("window.usersPage && $('#users-content [data-table] tr[data-detail]').length === 2");
        // Revoking from the merged page uses the local token API.
        await evaluate("$('[data-select-row]').last().click()");
        await click('[data-table-action="1"]');
        await waitFor("$('#confirmActionModal').hasClass('show') && !$('#confirmActionModal').data('bs.modal')._isTransitioning");
        await click('#confirmActionModal [name="finish-btn"]');
        await waitFor("!$('#confirmActionModal').hasClass('show') && !$('#confirmActionModal').data('bs.modal')._isTransitioning && $('#users-content [data-table] tr[data-detail]').length === 1");
        assert.deepEqual(localTokenDeletes, ['tok-local-3'], 'revoking must delete the created local token');
        await check('revoking a token refreshes the merged list', `
            !$('#users-content [data-table]').text().includes('bob-ui') &&
            $('#users-content [data-table]').text().includes('readonly')`);

        await openRowStep('environments', 2);
        await check('environment row click shows project, credentials, commands and guest link', `
            $('[data-detail-title]').text() === '项目环境详情' &&
            $('[data-detail-content]').text().includes('git@github.com:acme/app.git') &&
            $('[data-detail-content]').text().includes('gh-deploy') && $('[data-detail-content]').text().includes('make test') &&
            $('[data-detail-content]').text().includes('<img') && $('[data-detail-content] img').length === 0 && !window.injected &&
            $('[data-detail-content] a').attr('href').includes('/guest/app-dev-1') &&
            $('[data-detail-content] a').attr('href').includes('node=edge')`);
        await check('post-create commands stay readable on the dark detail dialog', `(() => {
            const pre = document.querySelector('[data-detail-content] pre');
            const style = getComputedStyle(pre);
            return style.color === 'rgb(227, 227, 227)' && style.backgroundColor === 'rgb(13, 13, 13)';
        })()`);
        await click('[data-detail-actions] [data-detail-action="3"]');
        await waitFor("$('[data-detail-content]').text().includes('refreshed-owner-1')");
        await check('environment detail refresh reloads the record in place', `
            $('#detailModal').hasClass('show') &&
            $('[data-detail-content]').text().includes('refreshed-owner-1') &&
            $('[data-detail-actions] [data-detail-action="3"]').length === 1`);
        // Clone and post-create output only exists inside the guest, so the
        // detail dialog offers the bootstrap transcript as a follow-up action.
        await click('[data-detail-actions] [data-detail-action]');
        await waitFor("$('#envLogModal').hasClass('show') && !$('#envLogModal').data('bs.modal')._isTransitioning");
        await waitFor("$('[data-log-content]').text().includes('built ok')");
        await check('environment detail opens the guest bootstrap log', `
            $('[data-log-title]').text().includes('引导日志') && $('[data-log-title]').text().includes('app-dev') &&
            $('[data-log-content]').text().includes('make setup') && $('[data-log-content]').text().includes('built ok') &&
            $('[data-log-content]').text().includes('<img') && $('[data-log-content] img').length === 0 && !window.injected &&
            $('[data-log-status]').text().includes('已完成') && $('[data-log-status]').text().includes('执行创建后命令')`);
        await click('#envLogModal [data-dismiss="modal"]');
        await waitFor("!$('#envLogModal').hasClass('show') && !$('#envLogModal').data('bs.modal')._isTransitioning");

        // The same detail dialog exposes the environment facts, so an operator
        // can see the verdict and evidence without leaving the environment.
        // Opening a follow-up dialog closes the detail dialog first, so reopen
        // the environment row before using the second action.
        await openRowStep('environments', 2);
        await click('[data-detail-actions] [data-detail-action="1"]');
        await waitFor("$('#envDiagnosticsModal').hasClass('show') && !$('#envDiagnosticsModal').data('bs.modal')._isTransitioning");
        await waitFor("$('#envDiagnosticsModal [data-pane=verdict]').text().includes('none')");
        await check('environment detail opens the diagnostics dialog', `
            $('#envDiagnosticsModal [data-diag-title]').text().includes('诊断') &&
            $('#envDiagnosticsModal [data-diag-title]').text().includes('app-dev') &&
            $('#envDiagnosticsModal [data-pane=verdict]').text().includes('未发现环境故障') &&
            $('#envDiagnosticsModal [data-pane=verdict]').text().includes('lightstar/env/1')`);
        await check('healthy environment diagnostics offers rerun bootstrap', `
            $('#envDiagnosticsModal [data-pane=verdict] [data-bootstrap-rerun]').length === 1 &&
            $('#envDiagnosticsModal [data-pane=verdict] [data-bootstrap-rerun]').text().includes('重新引导')`);
        await click('#envDiagnosticsModal [data-pane=verdict] [data-bootstrap-rerun]');
        await evaluate("new Promise(resolve => setTimeout(resolve, 150))");
        assert.equal(bootstrapRerunRequests.length, 1, 'rerun bootstrap must submit once');
        await click('#envDiagnosticsModal [data-diag-tab="ssh"]');
        await waitFor("$('#envDiagnosticsModal [data-pane=ssh] [data-ssh-command]').val() === 'ssh ubuntu@10.0.0.12'");
        await check('environment diagnostics dialog embeds SSH access', `
            $('#envDiagnosticsModal [data-pane=ssh]').text().includes('ubuntu') &&
            $('#envDiagnosticsModal [data-pane=ssh] [data-ssh-local]').attr('data-ssh-url') === 'ssh://ubuntu@10.0.0.12:22'`);
        await click('#envDiagnosticsModal [data-diag-close]');
        await waitFor("!$('#envDiagnosticsModal').hasClass('show') && !$('#envDiagnosticsModal').data('bs.modal')._isTransitioning");
        await click('[data-detail-close]');
        await waitFor("!$('#detailModal').hasClass('show') && !$('#detailModal').data('bs.modal')._isTransitioning");

        // Duplicating an existing environment reuses its whole spec in the New
        // Environment dialog so only the new name has to be typed.
        await openRowStep('environments', 2);
        await click('[data-detail-actions] [data-detail-action="2"]');
        await waitFor("$('#createDialogModal').hasClass('show') && !$('#createDialogModal').data('bs.modal')._isTransitioning");
        await check('environment clone prefills the New Environment form', `
            $('#envName').val() === '' && $('#envTemplate').val() === 'ubuntu' &&
            $('#envProject').val() === 'git@github.com:acme/app.git' && $('#envRef').val() === 'main' &&
            $('#envPath').val() === '/home/ubuntu/repo' && $('#envSecret').val() === 'gh-deploy' &&
            $('#envPost').val().includes('make test') &&
            $('#envSshKeys').val().includes('ssh-ed25519 AAAA app@test')`);
        await check('environment clone keeps the project spec, clone mode and keys', `
            (() => {
                const data = window.detailPage.createWid.data();
                return data.template === 'ubuntu' && data.clone === 'linked' &&
                    data.project.url === 'git@github.com:acme/app.git' && data.project.ref === 'main' &&
                    data.project.path === '/home/ubuntu/repo' &&
                    data.project.postCreate.includes('make test') &&
                    data.project.auth.secretRef === 'gh-deploy' && data.sshKeys.length === 1;
            })()`);
        await click('#createDialogModal [name=cancel-btn]');
        await waitFor("!$('#createDialogModal').hasClass('show') && !$('#createDialogModal').data('bs.modal')._isTransitioning && $('.modal-backdrop').length === 0");

        // Template instantiation submits one async instance task and follows it
        // in the Task Center instead of blocking the Templates tab.
        await send('Page.navigate', {url: url.replace('/?lang=', '/?instantiate=1&lang=').replace('tab=tasks', 'tab=templates')}, sessionId);
        await waitFor('window.templatePage?.items.length > 0');
        await click('[data-select-row]');
        await click('[data-table-action="1"]');
        await waitFor("$('#instantiateModal').hasClass('show') && !$('#instantiateModal').data('bs.modal')._isTransitioning");
        await click('#instantiateModal [name=finish-btn]');
        await evaluate("new Promise(resolve => setTimeout(resolve, 100))");
        await check('instantiate validates the guest name before submitting', `
            !$('[data-instantiate-error]').hasClass('d-none') && $('#instantiateModal').hasClass('show')`);
        assert.equal(instanceRequests.length, 0, 'missing name must not submit');
        await evaluate("$('#instantiateName').val('ui-guest'); $('#instantiateUser').val('ubuntu'); $('#instantiateKeys').val('ssh-ed25519 AAAA ui@test')");
        await click('#instantiateModal [name=finish-btn]');
        await waitFor("window.taskPage?.detailId === 't-instantiate-1' && !taskPage.detailPending");
        assert.equal(instanceRequests.length, 1, 'instantiate must submit exactly once');
        assert.equal(instanceRequests[0].async, 'true', 'instantiate must request a background task');
        assert.deepEqual(instanceRequests[0].body, {name: 'ui-guest', template: 'ubuntu', clone: 'linked',
            cloudInit: {hostname: '', user: 'ubuntu', sshKeys: ['ssh-ed25519 AAAA ui@test']}});
        await check('template instantiate opens the running task with the guest target', `
            location.hash.includes('tab=tasks') && location.hash.includes('task=t-instantiate-1') &&
            $('[data-task-detail]').text().includes('ui-guest') && $('[data-task-detail]').text().includes('创建实例')`);
        Object.assign(items.find(item => item.id === 't-instantiate-1'), {state: 'done', stage: 'created', progress: 100, items: ['ui-guest']});
        await click('[data-task-retry]');
        await waitFor('!taskPage.detailPending');
        await check('completed instantiate task links to the created guest', `
            $('[data-task-detail]').text().includes('虚拟机已创建') &&
            $('[data-task-detail] a').attr('href').includes('/guest/ui-guest') &&
            $('[data-task-detail] a').attr('href').includes('node=edge')`);

        // Guest detail page: Actions → Console log opens the host-side serial
        // transcript, which is the diagnostic users need when a guest never
        // reaches SSH.
        await send('Page.navigate', {url: url.replace('/?lang=', '/?guest=1&lang=')}, sessionId);
        await waitFor("window.guestPage && $('#tasks #instance #consoleLogModal').length === 1");
        await waitFor("$('[data-disk-read]').text() !== '--'");
        await check('guest overview shows the sampled disk I/O rates', `
            $('[data-disk-read]').text() === '2.00 MiB/s' &&
            $('[data-disk-write]').text() === '1.00 MiB/s' &&
            $('.res-metric-label').filter((_, node) => node.textContent.includes('磁盘 I/O')).length === 1`);
        await click('#console-log');
        await waitFor("$('#consoleLogModal').hasClass('show') && !$('#consoleLogModal').data('bs.modal')._isTransitioning");
        await waitFor("$('#consoleLogModal [data-console-content]').text().includes('login:')");
        await check('guest console log dialog renders the serial transcript as text', `
            $('#consoleLogModal [data-console-title]').text().includes('控制台日志') &&
            $('#consoleLogModal [data-console-title]').text().includes('ci-1') &&
            $('#consoleLogModal [data-console-content]').text().includes('Linux version 5.15.0') &&
            $('#consoleLogModal [data-console-content]').text().includes('<img') &&
            !$('#consoleLogModal [data-console-content]').text().includes('[0;31m') &&
            $('#consoleLogModal [data-console-content] span[style*="color"]').text().includes('Linux version 5.15.0') &&
            $('#consoleLogModal [data-console-content] img').length === 0 && !window.injected &&
            $('#consoleLogModal [data-console-status]').text().includes('运行中') &&
            $('#consoleLogModal [data-console-status]').text().includes('仅显示最近的输出')`);
        await click('#consoleLogModal [data-console-close]');
        await waitFor("!$('#consoleLogModal').hasClass('show') && !$('#consoleLogModal').data('bs.modal')._isTransitioning");

        // Diagnostics dialog: verdict, log index, drift and evidence bundles.
        await click('#diagnostics');
        await waitFor("$('#diagnosticsModal').hasClass('show') && !$('#diagnosticsModal').data('bs.modal')._isTransitioning");
        await waitFor("$('#diagnosticsModal [data-pane=verdict]').text().includes('ssh_unreachable')");
        await check('guest diagnostics dialog shows the environment verdict', `
            $('#diagnosticsModal [data-diag-title]').text().includes('诊断') &&
            $('#diagnosticsModal [data-diag-title]').text().includes('ci-1') &&
            $('#diagnosticsModal [data-pane=verdict]').text().includes('ssh_unreachable') &&
            $('#diagnosticsModal [data-pane=verdict]').text().includes('环境侧') &&
            $('#diagnosticsModal [data-pane=verdict]').text().includes('retry') &&
            $('#diagnosticsModal [data-pane=verdict]').text().includes('log:console.log') &&
            $('#diagnosticsModal [data-pane=verdict]').text().includes('<img') &&
            $('#diagnosticsModal [data-pane=verdict] img').length === 0 && !window.injected &&
            $('#diagnosticsModal [data-pane=verdict] [data-bootstrap-rerun]').length === 0`);

        await click('#diagnosticsModal [data-diag-tab="logs"]');
        await waitFor("$('#diagnosticsModal [data-pane=logs] [data-diag-log]').text().includes('Linux version')");
        await check('diagnostics dialog reserves height for the logs pane', `
            Math.abs($('#diagnosticsModal .modal-content')[0].getBoundingClientRect().height -
                Math.min(window.innerHeight * 0.9, 780)) < 2 &&
            getComputedStyle($('#diagnosticsModal [data-diag-log]')[0]).maxHeight === '384px' &&
            (() => {
                const body = $('#diagnosticsModal .modal-body')[0];
                return body.scrollHeight <= body.clientHeight + 1;
            })()`);
        await check('guest diagnostics dialog lists logs and renders the transcript as text', `
            $('#diagnosticsModal [data-pane=logs]').text().includes('console') &&
            $('#diagnosticsModal [data-pane=logs]').text().includes('bootstrap') &&
            $('#diagnosticsModal [data-pane=logs]').text().includes('2.0 KiB') &&
            $('#diagnosticsModal [data-pane=logs]').text().includes(${JSON.stringify('a'.repeat(12))}) &&
            $('#diagnosticsModal [data-pane=logs] a[download]').attr('href').includes('/logs/console') &&
            $('#diagnosticsModal [data-pane=logs] [data-diag-log]').text().includes('<img') &&
            $('#diagnosticsModal [data-pane=logs] [data-diag-log] img').length === 0 && !window.injected &&
            getComputedStyle($('#diagnosticsModal [data-pane=logs] [data-diag-log]')[0]).marginBottom === '0px'`);

        await check('guest diagnostics log scrolls horizontally for long lines', `
            (() => {
                const node = $('#diagnosticsModal [data-diag-log]')[0];
                return node.scrollWidth > node.clientWidth && getComputedStyle(node).overflowX === 'auto';
            })()`);

        await check('guest diagnostics log opens scrolled to its newest lines', `
            (() => {
                const node = $('#diagnosticsModal [data-pane=logs] [data-diag-log]')[0];
                return node.scrollHeight > node.clientHeight &&
                    node.scrollTop + node.clientHeight >= node.scrollHeight - 1;
            })()`);

        await click('#diagnosticsModal [data-log-view="ai-report"]');
        await waitFor("$('#diagnosticsModal [data-diag-log]').find('strong').text() === 'AGREE'");
        await check('guest diagnostics renders the AI report as Markdown', `
            $('#diagnosticsModal [data-diag-log]').hasClass('diag-markdown') &&
            $('#diagnosticsModal [data-diag-log] strong').text() === 'AGREE' &&
            $('#diagnosticsModal [data-diag-log] code').first().text() === 'rc=2' &&
            $('#diagnosticsModal [data-diag-log] .md-link-local').attr('title') === '/root/repo/.star/ai-report.md' &&
            $('#diagnosticsModal [data-diag-log] a').length === 0 &&
            !$('#diagnosticsModal [data-diag-log]').text().includes('**AGREE**') &&
            $('#diagnosticsModal [data-pane=logs] a[download]').filter((_, el) =>
                (el.getAttribute('href') || '').includes('/logs/ai-report')).length === 1`);
        await click('#diagnosticsModal [data-diag-tab="drift"]');
        await waitFor("$('#diagnosticsModal [data-pane=drift]').text().includes('memory')");
        await check('guest diagnostics dialog shows drift changes and checks', `
            $('#diagnosticsModal [data-pane=drift]').text().includes('memory') &&
            $('#diagnosticsModal [data-pane=drift]').text().includes('2097152') &&
            $('#diagnosticsModal [data-pane=drift]').text().includes('4194304') &&
            $('#diagnosticsModal [data-pane=drift]').text().includes('guest_agent') &&
            $('#diagnosticsModal [data-pane=drift]').text().includes('console_log')`);

        await click('#diagnosticsModal [data-diag-tab="bundles"]');
        await waitFor("$('#diagnosticsModal [data-pane=bundles] [data-bundle-capture]').length === 1");
        await evaluate("$('#diagnosticsModal [data-bundle-reason]').val('ui-test')");
        await click('#diagnosticsModal [data-bundle-capture]');
        await waitFor("$('#diagnosticsModal [data-bundle-detail]').text().includes('bnd-ui-1')");
        assert.equal(bundleRequests.length, 1, 'bundle capture must submit once');
        assert.equal(bundleRequests[0], '?reason=ui-test');
        await check('guest diagnostics dialog captures and lists evidence bundles', `
            $('#diagnosticsModal [data-pane=bundles]').text().includes('bnd-ui-1') &&
            $('#diagnosticsModal [data-bundle-detail]').text().includes('snap-1') &&
            $('#diagnosticsModal [data-bundle-detail]').text().includes('diagnostics.json') &&
            $('#diagnosticsModal [data-bundle-detail] a[download]').attr('href').includes('/entries/console.log') &&
            $('#diagnosticsModal [data-bundle-detail]').text().includes('ui-test')`);

        await click('#diagnosticsModal [data-bundle-delete]');
        await click('#diagnosticsModal [data-bundle-delete]');
        await waitFor("!$('#diagnosticsModal [data-bundle-detail]').text().includes('bnd-ui-1') && " +
            "$('#diagnosticsModal [data-pane=bundles]').text().includes('暂无证据包')");
        assert.deepEqual(bundleDeletes, ['bnd-ui-1']);
        await check('guest diagnostics dialog retires a bundle after confirmation', `
            $('#diagnosticsModal [data-pane=bundles]').text().includes('暂无证据包')`);
        await click('#diagnosticsModal [data-diag-tab="ssh"]');
        await waitFor("$('#diagnosticsModal [data-pane=ssh] [data-ssh-command]').val() === 'ssh ubuntu@10.0.0.12'");
        await check('guest diagnostics dialog embeds SSH access', `
            $('#diagnosticsModal [data-pane=ssh]').text().includes('ubuntu') &&
            $('#diagnosticsModal [data-pane=ssh] [data-ssh-local]').prop('disabled') === false &&
            $('#diagnosticsModal [data-pane=ssh] [data-ssh-local]').attr('data-ssh-url') === 'ssh://ubuntu@10.0.0.12:22' &&
            $('#diagnosticsModal [data-pane=ssh] [data-ssh-web]').prop('disabled') === false &&
            $('#diagnosticsModal [data-pane=ssh] [data-ssh-known-hosts]').val() === '10.0.0.12 ssh-ed25519 AAAA-task' &&
            $('#diagnosticsModal [data-pane=ssh] [data-ssh-addr-host]').length === 1 &&
            $('#diagnosticsModal [data-pane=ssh] [data-ssh-add]').length === 1`);
        await click('#diagnosticsModal [data-diag-close]');
        await waitFor("!$('#diagnosticsModal').hasClass('show') && !$('#diagnosticsModal').data('bs.modal')._isTransitioning");

        // Virtual network creation: DNS servers, DNS domain and an optional
        // DHCP range (the server fills it after the bridge address).
        await send('Page.navigate', {url: url.replace('/?lang=', '/?networks=1&lang=')}, sessionId);
        await waitFor("window.networksPage && $('#createNatModal').length === 1");
        await evaluate(`$('#createNatModal').modal('show')`);
        await waitFor("$('#createNatModal').hasClass('show')");
        await check('NAT create dialog offers DNS fields and an optional DHCP range', `
            $('#createNatModal [name=address]').length === 1 &&
            $('#createNatModal [name=prefix]').length === 1 &&
            $('#createNatModal [name=range]').length === 1 &&
            $('#createNatModal [name=dns]').length === 1 &&
            $('#createNatModal [name=domain]').length === 1`);
        await evaluate(`
            $('#createNatModal [name=name]').val('lab2');
            $('#createNatModal [name=address]').val('10.77.0.1');
            $('#createNatModal [name=prefix]').val('24');
            $('#createNatModal [name=range]').val('');
            $('#createNatModal [name=dns]').val('8.8.8.8, 1.1.1.1');
            $('#createNatModal [name=domain]').val('lab.local');
            $('#createNatModal [name=finish-btn]').click();`);
        await waitFor("!$('#createNatModal').hasClass('show')");
        await new Promise((resolve) => setTimeout(resolve, 100));
        assert.equal(networkRequests.length, 1, 'one create request');
        assert.deepEqual(networkRequests[0].dns, ['8.8.8.8', '1.1.1.1']);
        assert.equal(networkRequests[0].domain, 'lab.local');
        assert.equal(networkRequests[0].address, '10.77.0.1');
        assert.deepEqual(networkRequests[0].range, []);
        await check('NAT create posts DNS and lets the server generate the range', 'true');

        // Network detail: the DNS facts, the enabled editor, its prefill and
        // the update payload.
        await send('Page.navigate', {url: url.replace('/?lang=', '/?network-detail=1&lang=')}, sessionId);
        await waitFor("window.networkPage && $('#network').length === 1");
        await waitFor("$('[data-net-ports]').text() === '5'");
        await check('network overview shows port, lease and bridge traffic statistics', `
            $('[data-net-ports]').text() === '5' &&
            $('[data-net-ports-sub]').text().includes('4') &&
            $('[data-net-leases]').text() === '3' &&
            $('[data-net-leases-sub]').text().includes('253') &&
            $('[data-net-rx]').text() === '2.00 MiB/s' &&
            $('[data-net-tx]').text() === '1.00 MiB/s'`);
        await check('the network cards show guest-style meters', `
            parseFloat($('[data-net-ports-meter]').css('width')) > 70 &&
            parseFloat($('[data-net-leases-meter]').css('width')) > 0 &&
            $('[data-net-leases-meter]').attr('class').includes('res-meter-fill')`);
        await check('the bridge trend sits in the left mini window', `
            $('.net-console .net-spark').length === 1 && $('.net-traffic').length === 0 &&
            $('.net-spark').width() < 600 &&
            $('.net-console').offset().left < $('.res-overview').offset().left`);
        await check('the overview draws the one hour bridge traffic trend', `
            $('.net-spark .line-spark path.line-spark-line').length === 2 &&
            document.querySelector('.net-spark .line-spark').textContent === ''`);
        await click('.net-spark');
        await waitFor("$('.gu-zoom-modal').hasClass('show') && $('.gu-zoom-modal .line-chart').length === 1");
        await check('clicking the trend opens the bridge chart with axes', `
            $('.gu-zoom-modal .modal-title').text().includes('网桥流量') &&
            document.querySelector('.gu-zoom-modal .line-chart').getAttribute('viewBox') === '0 0 1080 430' &&
            $('.gu-zoom-modal .line-chart text').length >= 10 &&
            $('.gu-zoom-modal path.line-chart-line').length === 2`);
        await evaluate(`(() => {
            const frame = document.querySelector('.gu-zoom-modal .line-chart-frame');
            const svg = frame.querySelector('svg');
            const rect = svg.getBoundingClientRect();
            frame.dispatchEvent(new PointerEvent('pointermove', {
                clientX: rect.left + rect.width * 0.6, clientY: rect.top + 40, bubbles: true,
            }));
        })()`);
        await check('hovering the bridge chart shows its coordinates', `
            $('.gu-zoom-modal .line-chart-tip').css('display') !== 'none' &&
            $('.gu-zoom-modal .line-chart-tip').text().includes('接收') &&
            $('.gu-zoom-modal .line-chart-tip').text().includes('2.00 MiB/s') &&
            /[+-]\\d\\d:\\d\\d/.test($('.gu-zoom-modal .line-chart-tip').text())`);
        await click('.gu-zoom-modal [data-net-close]');
        await waitFor("$('.gu-zoom-modal').length === 0 && $('.modal-backdrop').length === 0");
        await check('network page shows the DNS servers and domain', `
            $('#network .res-facts').text().includes('8.8.8.8, 1.1.1.1') &&
            $('#network .res-facts').text().includes('lab.local')`);
        await check('a NAT network offers the editor', `$('#edit').length === 1 && !$('#edit').hasClass('disabled')`);
        await evaluate(`$('#edit').click()`);
        await waitFor("$('#editNetworkModal').hasClass('show')");
        await check('the editor prefills the network and keeps the bridge read-only', `
            $('#editNetworkModal [name=address]').val() === '10.77.0.1' &&
            $('#editNetworkModal [name=prefix]').val() === '24' &&
            $('#editNetworkModal [name=range]').val() === '10.77.0.2,10.77.0.254' &&
            $('#editNetworkModal [name=dns]').val() === '8.8.8.8, 1.1.1.1' &&
            $('#editNetworkModal [name=domain]').val() === 'lab.local' &&
            $('#editNetworkModal [name=bridge]').prop('disabled') === true`);
        await check('the network editor fits its fields without an inner scrollbar', `
            (() => {
                const content = document.querySelector('#editNetworkModal .modal-content');
                const body = document.querySelector('#editNetworkModal .modal-body');
                return content && body && body.scrollHeight <= body.clientHeight + 1;
            })()`);
        await evaluate(`
            $('#editNetworkModal [name=address]').val('10.88.0.1');
            $('#editNetworkModal [name=range]').val('10.88.0.10,10.88.0.20');
            $('#editNetworkModal [name=dns]').val('1.1.1.1');
            $('#editNetworkModal [name=domain]').val('new.lan');
            $('#editNetworkModal [name=finish-btn]').click();`);
        await waitFor("$('#network .res-facts').text().includes('new.lan')");
        await check('saving the editor refreshes the network facts', `
            $('#network .res-facts').text().includes('1.1.1.1') &&
            $('#network .res-facts').text().includes('10.88.0.10 - 10.88.0.20')`);
        assert.equal(networkUpdates.length, 1, 'one update request');
        assert.deepEqual(networkUpdates[0], {
            address: '10.88.0.1', prefix: '24',
            range: [{start: '10.88.0.10', end: '10.88.0.20'}],
            dns: ['1.1.1.1'], domain: 'new.lan',
        });
        await check('the editor posts only the configurable fields', 'true');
        // Dashboard guest usage: one row per guest with a compact trend; the
        // row click opens the guest chart with coordinates.
        await send('Page.navigate', {url: url.replace('/?lang=', '/?usage=1&lang=')}, sessionId);
        await waitFor("window.usageWidget && $('.gu-row').length === 2 && $('.gu-row .line-spark').length === 2");
        await check('guest usage lists one row per guest with its newest values', `
            $('.gu-row').length === 2 &&
            $('.gu-row').first().attr('data-guest') === 'vm-a' &&
            $('.gu-row').first().text().includes('vm-a') &&
            $('.gu-row').first().text().includes('50%') &&
            $('.gu-row').first().text().includes('2.00 MiB/s') &&
            $('.gu-row').first().text().includes('1.00 MiB/s') &&
            $('.gu-row').last().text().includes('vm-b') &&
            $('.gu-row').last().text().includes('10%')`);
        await check('each row draws a compact trend without coordinates', `
            $('.line-spark').length === 2 &&
            $('.line-spark path.line-spark-line').length === 6 &&
            document.querySelector('.line-spark').textContent === '' &&
            $('.line-spark line').length === 0 && $('.line-spark text').length === 0`);
        await click('.gu-row[data-guest="vm-a"]');
        await waitFor("$('.gu-zoom-modal').hasClass('show') && $('.gu-zoom-modal .line-chart').length === 1");
        await check('clicking a row opens that guest chart with axes', `
            $('.gu-zoom-modal .modal-title').text().includes('vm-a') &&
            document.querySelector('.gu-zoom-modal .line-chart').getAttribute('viewBox') === '0 0 1080 430' &&
            $('.gu-zoom-modal .line-chart text').length >= 10 &&
            $('.gu-zoom-modal [data-zoom-meta]').text().includes('1.0 / 2') &&
            $('.gu-zoom-modal [data-zoom-meta]').text().includes('2.00 MiB/s') &&
            $('.gu-zoom-modal [data-zoom-chart] path.line-chart-line').length === 3`);
        await evaluate(`(() => {
            const frame = document.querySelector('.gu-zoom-modal .line-chart-frame');
            const svg = frame.querySelector('svg');
            const rect = svg.getBoundingClientRect();
            frame.dispatchEvent(new PointerEvent('pointermove', {
                clientX: rect.left + rect.width * 0.6, clientY: rect.top + 40, bubbles: true,
            }));
        })()`);
        await check('hovering the enlarged chart shows its coordinates', `
            $('.gu-zoom-modal .line-chart-tip').css('display') !== 'none' &&
            $('.gu-zoom-modal .line-chart-tip').text().includes('CPU 使用率') &&
            $('.gu-zoom-modal .line-chart-tip').text().includes('50%') &&
            /[+-]\\d\\d:\\d\\d/.test($('.gu-zoom-modal .line-chart-tip').text())`);
        await click('.gu-zoom-modal [data-gu-close]');
        await waitFor("$('.gu-zoom-modal').length === 0 && $('.modal-backdrop').length === 0");
        await check('the enlarged chart closes back to the guest rows', `
            $('.gu-row').length === 2 && $('.gu-zoom-modal').length === 0`);

        // Performance card: host CPU, physical NICs and the summed guest disk I/O.
        await send('Page.navigate', {url: url.replace('/?lang=', '/?performance=1&lang=')}, sessionId);
        await waitFor("window.perfWidget && $('.perf-chart').length === 3 && $('.perf-chart-wide .line-chart').length === 1");
        await check('performance card adds the summed guest disk I/O chart', `
            $('.perf-chart-wide path.line-chart-line').length === 2 &&
            $('.perf-chart-wide .line-chart text').length >= 10 &&
            $('[data-latest-disk-read]').text() === '2.00 MiB/s' &&
            $('[data-latest-disk-write]').text() === '1.00 MiB/s' &&
            $('[data-nic] option').length === 2`);
        await click('[data-range="24h"]');
        await waitFor("window.perfWidget.range === '24h' && !window.perfWidget.pending");
        await check('the guest disk chart follows the selected range', `
            $('.perf-chart-wide .line-chart').length === 1 &&
            $('.perf-chart-wide path.line-chart-line').length === 2 &&
            window.perfWidget.range === '24h'`);
    }
    assert(calls.every((path) => path.startsWith("/api/v1/task")));
    console.log("All Dashboard browser checks passed.");
} finally {
    if (ws) ws.close();
    if (chrome && chrome.exitCode === null) {
        chrome.kill();
        await new Promise((done) => chrome.once("exit", done));
    }
    chrome?.stderr?.destroy();
    server.closeAllConnections();
    await new Promise((done) => server.close(done));
    await rm(profile, {recursive: true, force: true, maxRetries: 5, retryDelay: 100});
}
