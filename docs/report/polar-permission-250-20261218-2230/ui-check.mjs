import {spawn} from "node:child_process";
import {mkdtemp, rm} from "node:fs/promises";
import {tmpdir} from "node:os";
import {resolve} from "node:path";

const chromePath = "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome";
const base = process.env.BASE || "https://100.100.5.254:10011";
const token = process.env.TOKEN;
if (!token) { console.error("TOKEN required"); process.exit(2); }
const profile = await mkdtemp(resolve(tmpdir(), "pp250-ui-"));
let chrome, ws;
const requests = [];
try {
  chrome = spawn(chromePath, ["--headless=new", "--disable-gpu", "--ignore-certificate-errors", "--no-sandbox", "--disable-dev-shm-usage",
    "--no-first-run", "--no-default-browser-check", "--remote-debugging-port=0",
    "--remote-debugging-address=127.0.0.1", "--disable-background-networking",
    `--user-data-dir=${profile}`, "about:blank"], {stdio: ["ignore", "ignore", "pipe"]});
  const endpoint = await new Promise((done, fail) => {
    const timeout = setTimeout(() => fail(new Error("Chrome startup timed out")), 15000);
    let output = "";
    chrome.once("error", fail);
    chrome.stderr.on("data", (chunk) => {
      output += chunk;
      const m = output.match(/DevTools listening on (ws:\/\/[^\s]+)/);
      if (m) { clearTimeout(timeout); done(m[1]); }
    });
  });
  ws = new WebSocket(endpoint);
  await new Promise((done, fail) => { ws.onopen = done; ws.onerror = fail; });
  let serial = 0; const pending = new Map(); const consoleErrors = [];
  ws.onmessage = ({data}) => {
    const msg = JSON.parse(data);
    if (msg.method === "Runtime.exceptionThrown") consoleErrors.push(msg.params.exceptionDetails.exception?.description || msg.params.exceptionDetails.text);
    if (msg.method === "Network.requestWillBeSent") requests.push(msg.params.request.url);
    if (msg.method === "Network.responseReceived" && msg.params.response.status >= 400) console.error("HTTP", msg.params.response.status, msg.params.response.url);
    const e = pending.get(msg.id); if (!e) return;
    pending.delete(msg.id); clearTimeout(e.timeout);
    if (msg.error) e.fail(new Error(JSON.stringify(msg.error))); else e.done(msg.result);
  };
  const send = (method, params = {}, sessionId) => new Promise((done, fail) => {
    const id = ++serial;
    const timeout = setTimeout(() => { pending.delete(id); fail(new Error(method + " timed out")); }, 20000);
    pending.set(id, {done, fail, timeout});
    ws.send(JSON.stringify({id, method, params, sessionId}));
  });
  const {targetId} = await send("Target.createTarget", {url: "about:blank"});
  const {sessionId} = await send("Target.attachToTarget", {targetId, flatten: true});
  await send("Runtime.enable", {}, sessionId);
  await send("Page.enable", {}, sessionId);
  await send("Network.enable", {}, sessionId);
  await send("Network.setCookie", {name: "polarstar_token", value: token, domain: "100.100.5.254",
    path: "/", secure: true, httpOnly: true, sameSite: "Lax"}, sessionId);
  const evaluate = async (expression) => {
    const result = await send("Runtime.evaluate", {expression, awaitPromise: true, returnByValue: true}, sessionId);
    if (result.exceptionDetails) throw new Error(JSON.stringify(result.exceptionDetails));
    return result.result.value;
  };
  const waitFor = (expression, timeout = 15000) => evaluate(`(async () => {
    const deadline = Date.now() + ${timeout};
    for (;;) {
      let ready = false;
      try { ready = !!(${expression}); } catch (e) { ready = false; }
      if (ready) return true;
      if (Date.now() > deadline) throw new Error('Timed out: ' + ${JSON.stringify(expression)});
      await new Promise((r) => setTimeout(r, 100));
    }
  })()`);
  await send("Emulation.setDeviceMetricsOverride", {width: 1440, height: 1000, deviceScaleFactor: 1, mobile: false}, sessionId);

  const snap = async (label) => {
    const data = await evaluate(`(() => {
      const q = (s) => document.querySelectorAll(s).length;
      const txt = (s) => [...document.querySelectorAll(s)].map((e) => e.textContent.trim().replace(/\\s+/g, ' ')).slice(0, 12);
      return {
        hash: location.hash,
        tabs: [...document.querySelectorAll('#polarstar-tabs .polarstar-tab')].map((e) => e.getAttribute('data-tab')),
        usersTab: q('[data-tab=users]'), auditTab: q('[data-tab=audit]'),
        readonly: q('#polarstar-readonly'), htmlReadonly: document.documentElement.classList.contains('polarstar-readonly'),
        create: q('#create'), batchBar: q('#batch-bar'), select: q('.js-select'), rowMore: q('.table-row-more'),
        addNode: q('#add-node'), nodeRows: q('#node-body .js-node-row'),
        guestRows: q('#table-body .js-row'), guestRowsText: txt('#table-body .js-row'),
        tables: [...document.querySelectorAll('table')].slice(0,8).map((t) => ({id: t.id, rows: t.querySelectorAll('tbody tr').length, head: (t.querySelector('thead')?.textContent||'').replace(/\\s+/g,' ').trim().slice(0,140)})),
        h1: txt('h1,h2,.page-title'),
        bodyStart: document.body.innerText.replace(/\\s+/g, ' ').slice(0, 500),
        toast: document.querySelector('#lightstar-toast')?.textContent || '',
      };
    })()`);
    console.log("### " + label + "\n" + JSON.stringify(data, null, 1));
  };

  await send("Page.navigate", {url: base + "/ui#/guests"}, sessionId);
  await waitFor("$('#polarstar-tabs .polarstar-tab').length > 0 || document.body.innerText.trim().length > 0");
  await new Promise((r) => setTimeout(r, 9000));
  await snap("guests");
  for (const route of ["#/cluster", "#/catalog", "#/environments", "#/datastores", "#/networks", "#/users", "#/audit", "#/dashboard"]) {
    await evaluate(`location.hash = '${route}'`);
    await new Promise((r) => setTimeout(r, 9000));
    await snap(route);
  }
  const bad = requests.filter((u) => /\/(api\/user|api\/v1\/token|api\/audit|proxy\/)/.test(u));
  console.log("### consoleErrors " + JSON.stringify(consoleErrors));
  console.log("### adminOnlyRequests " + JSON.stringify(bad));
  console.log("### allRequests " + JSON.stringify(requests.map((u) => u.replace(base, ""))));
} finally {
  try { ws?.close(); } catch {}
  try { chrome?.kill("SIGKILL"); } catch {}
  chrome?.stderr?.destroy();
  await rm(profile, {recursive: true, force: true});
}
