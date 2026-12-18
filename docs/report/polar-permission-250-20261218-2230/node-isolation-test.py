#!/usr/bin/env python3
"""Non-destructive permission probes for node-250 (LightStar) and manager-254 (PolarStar).

Usage:
  NODE_ADMIN_PASSWORD=... MGR_ADMIN_COOKIE='polarstar_token=...' python3 node-isolation-test.py

Environment:
  NODE_BASE   default https://100.100.5.250:10010
  MGR_BASE    default https://100.100.5.254:10011
  NODE_ADMIN_PASSWORD  node admin password used to obtain a fresh node session (required)
  MGR_ADMIN_COOKIE     manager admin session cookie string, e.g. polarstar_token=... (required)
  NODE_COOKIE          optional existing node admin session cookie (token=...); if set, login is skipped
  RESULTS              optional JSON result path (default /tmp/pp250n-results.json)

Only temp credentials/resources prefixed pp250n- are created and all are removed at the end.
All writes are limited to temp tokens/users and one pp250n-secret (removed); other write
probes use invalid bodies or nonexistent targets so handlers reject before mutating.
"""
import json
import os
import ssl
import sys
import urllib.error
import urllib.parse
import urllib.request

NODE = os.environ.get("NODE_BASE", "https://100.100.5.250:10010")
MGR = os.environ.get("MGR_BASE", "https://100.100.5.254:10011")
NODE_PW = os.environ.get("NODE_ADMIN_PASSWORD", "")
MGR_COOKIE = os.environ.get("MGR_ADMIN_COOKIE", "")
NODE_COOKIE = os.environ.get("NODE_COOKIE", "")
RESULTS = os.environ.get("RESULTS", "/tmp/pp250n-results.json")
GUEST_NAME = "pp250n-guest"
GUEST_PASS = "pp250n-Guest-Pass-2026"
SECRET_NAME = "pp250n-secret"
PROXY_NODE = "node-250"

CTX = ssl._create_unverified_context()


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


OPENER = urllib.request.build_opener(urllib.request.HTTPSHandler(context=CTX), NoRedirect())


def req(base, method, path, token=None, cookie=None, body=None, form=None, headers=None):
    h = {}
    data = None
    if token:
        h["Authorization"] = "Bearer " + token
    if cookie:
        h["Cookie"] = cookie
    if body is not None:
        data = json.dumps(body).encode()
        h["Content-Type"] = "application/json"
    if form is not None:
        data = urllib.parse.urlencode(form).encode()
        h["Content-Type"] = "application/x-www-form-urlencoded"
    if headers:
        h.update(headers)
    r = urllib.request.Request(base + path, data=data, headers=h, method=method)
    try:
        resp = OPENER.open(r, timeout=20)
        return resp.status, resp.read().decode("utf-8", "replace"), resp.headers
    except urllib.error.HTTPError as e:
        return e.code, e.read().decode("utf-8", "replace"), e.headers
    except Exception as e:  # transport failure
        return 0, "TRANSPORT " + repr(e), {}


def jbody(raw):
    try:
        return json.loads(raw)
    except Exception:
        return None


def brief(raw, limit=240):
    text = " ".join(raw.split())
    return text[:limit]


def code_of(raw):
    d = jbody(raw)
    if isinstance(d, dict):
        for k in ("error", "code", "message"):
            if isinstance(d.get(k), str) and d.get(k):
                return d[k]
    return ""


def login(base, name, password, want_cookie):
    st, raw, hdrs = req(base, "POST", "/ui/login", form={"name": name, "password": password})
    cookies = []
    try:
        cookies = hdrs.get_all("Set-Cookie") or []
    except Exception:
        pass
    got = ""
    for c in cookies:
        if c.startswith(want_cookie + "="):
            got = c.split(";", 1)[0]
    return st, raw, got, cookies


S = {"creations": [], "probes": [], "notes": [], "cleanup": {}, "meta": {}}


def rec(section, token_name, method, path, st, raw, expect=None, note=""):
    ok = None
    if expect == "allowed":
        ok = st not in (0, 401, 403)
    elif expect == "denied":
        ok = st in (401, 403)
    S["probes"].append({
        "section": section, "token": token_name, "method": method, "path": path,
        "status": st, "code": code_of(raw), "body": brief(raw), "expect": expect,
        "ok": ok, "note": note,
    })
    return st, raw


def make_token(base, cookie, name, scopes=None, user=None, via_user=None, section="token-create"):
    body = {"name": name}
    if scopes is not None:
        body["scopes"] = scopes
    if user:
        body["user"] = user
    path = "/api/user/%s/token" % via_user if via_user else "/api/v1/token"
    st, raw, _ = req(base, "POST", path, cookie=cookie, body=body)
    d = jbody(raw) or {}
    entry = {
        "section": section, "listener": "node" if base == NODE else "manager", "name": name,
        "requested": scopes, "user": user, "via": path, "status": st,
        "returnedScopes": d.get("scopes"), "groups": d.get("groups"),
        "token": d.get("token"), "id": d.get("id"),
        "body": brief(raw), "code": code_of(raw),
    }
    S["creations"].append(entry)
    if st == 201 and d.get("token"):
        return entry
    return entry


def has_scope(token, required):
    # node-250 (0e380c2c) does not let :rw cover :r (repo HEAD/manager f8375ff2 do).
    scopes = token.get("returnedScopes") or []
    return "admin" in scopes or any(r in scopes for r in required)


# ---------------------------------------------------------------------------
# A. preflight / fresh node session
# ---------------------------------------------------------------------------
def preflight():
    st, raw, _ = req(NODE, "GET", "/api/health")
    S["meta"]["node_health"] = {"status": st, "body": brief(raw)}
    st, raw, _ = req(MGR, "GET", "/api/health")
    S["meta"]["mgr_health"] = {"status": st, "body": brief(raw)}
    if not NODE_COOKIE:
        if not NODE_PW:
            raise SystemExit("NODE_ADMIN_PASSWORD is required (or set NODE_COOKIE)")
        st, raw, ck, _ = login(NODE, "admin", NODE_PW, "token")
        S["meta"]["node_login"] = {"status": st, "cookie": bool(ck), "body": brief(raw)}
        if st != 301 or not ck:
            raise SystemExit("node admin login failed: %s %s" % (st, brief(raw)))
        S["meta"]["node_cookie_created"] = True
        node_cookie = ck
    else:
        node_cookie = NODE_COOKIE
    if not MGR_COOKIE:
        raise SystemExit("MGR_ADMIN_COOKIE is required")
    return node_cookie


# ---------------------------------------------------------------------------
# B. token creation matrix
# ---------------------------------------------------------------------------
MGR_SUCCESS = [
    ("pp250n-m-cluster-r", ["cluster:r"]),
    ("pp250n-m-cluster-rw", ["cluster:rw"]),
    ("pp250n-m-default", None),
    ("pp250n-m-admin", ["admin"]),
    ("pp250n-m-image-rw", ["image:rw"]),
    ("pp250n-m-owner-admin", ["owner-admin"]),
    ("pp250n-m-env-rw", ["env:rw"]),
    ("pp250n-m-catalog-r", ["catalog:r"]),
    ("pp250n-m-guest-rw", ["guest:rw"]),
]
MGR_REJECT = [
    ("pp250n-m-node-facts", ["node:facts:r"]),
    ("pp250n-m-instance-rw", ["instance:rw"]),
    ("pp250n-m-node-service", ["node-service"]),
    ("pp250n-m-template-rw", ["template:rw"]),
    ("pp250n-m-mixed", ["cluster:r", "node:facts:r"]),
    ("pp250n-m-unknown", ["bogus:r"]),
]
NODE_SUCCESS = [
    ("pp250n-n-facts", ["node:facts:r"]),
    ("pp250n-n-instances-r", ["node:instances:r"]),
    ("pp250n-n-instances-rw", ["node:instances:rw"]),
    ("pp250n-n-networks-r", ["node:networks:r"]),
    ("pp250n-n-networks-rw", ["node:networks:rw"]),
    ("pp250n-n-datastores-r", ["node:datastores:r"]),
    ("pp250n-n-catalog-r", ["node:catalog:r"]),
    ("pp250n-n-service", ["node-service"]),
    ("pp250n-n-admin", ["admin"]),
    ("pp250n-n-default", None),
    ("pp250n-n-instance-r", ["instance:r"]),
    ("pp250n-n-instance-rw", ["instance:rw"]),
    ("pp250n-n-image-rw", ["image:rw"]),
    ("pp250n-n-template-r", ["template:r"]),
]
NODE_REJECT = [
    ("pp250n-n-cluster-r", ["cluster:r"]),
    ("pp250n-n-cluster-rw", ["cluster:rw"]),
    ("pp250n-n-env-rw", ["env:rw"]),
    ("pp250n-n-guest-rw", ["guest:rw"]),
    ("pp250n-n-network-rw", ["network:rw"]),
    ("pp250n-n-catalog-rw", ["catalog:rw"]),
    ("pp250n-n-mixed", ["instance:r", "cluster:r"]),
    ("pp250n-n-unknown", ["bogus:r"]),
]


def create_tokens(node_cookie):
    for name, scopes in MGR_SUCCESS:
        make_token(MGR, MGR_COOKIE, name, scopes)
    for name, scopes in MGR_REJECT:
        make_token(MGR, MGR_COOKIE, name, scopes)
    for name, scopes in NODE_SUCCESS:
        make_token(NODE, node_cookie, name, scopes)
    for name, scopes in NODE_REJECT:
        make_token(NODE, node_cookie, name, scopes)
    # per-user issuance path on the node
    make_token(NODE, node_cookie, "pp250n-n-usertoken-bad", ["cluster:r"], via_user="admin")
    make_token(NODE, node_cookie, "pp250n-n-usertoken-ok", ["template:r"], via_user="admin")


# ---------------------------------------------------------------------------
# C. cross-listener token checks + login checks
# ---------------------------------------------------------------------------
def cross_listener(tok, node_cookie):
    def t(name):
        return tok.get(name, {})

    # manager tokens against node listener
    for name, paths in [
        ("pp250n-m-cluster-r", ["/api/v1/node/identity", "/api/v1/instance", "/api/instance", "/api/me", "/api/v1/token/self"]),
        ("pp250n-m-catalog-r", ["/api/v1/node/identity", "/api/instance"]),
        ("pp250n-m-env-rw", ["/api/v1/node/identity", "/api/instance"]),
        ("pp250n-m-owner-admin", ["/api/v1/node/identity", "/api/instance"]),
    ]:
        for p in paths:
            st, raw, _ = req(NODE, "GET", p, token=t(name).get("token"))
            rec("cross:manager-token-on-node", name, "GET", p, st, raw, "denied")
    # shared image:rw token is accepted on both listeners (by design)
    for p in ["/api/v1/token/self", "/api/instance", "/api/v1/image", "/api/v1/token"]:
        st, raw, _ = req(NODE, "GET", p, token=t("pp250n-m-image-rw").get("token"))
        rec("cross:manager-image-token-on-node", "pp250n-m-image-rw", "GET", p, st, raw,
            "denied", "shared image:rw scope name, but separate token store")
    for p in ["/api/v1/token/self", "/api/instance", "/api/v1/token"]:
        st, raw, _ = req(NODE, "GET", p, token=t("pp250n-m-admin").get("token"))
        rec("cross:manager-admin-token-on-node", "pp250n-m-admin", "GET", p, st, raw, "denied",
            "shared admin scope name, but separate token store")

    # node tokens against manager listener
    for name in ["pp250n-n-facts", "pp250n-n-instance-rw", "pp250n-n-service"]:
        for p in ["/api/v1/nodes", "/api/v1/cluster/instances", "/api/me", "/api/v1/token/self"]:
            st, raw, _ = req(MGR, "GET", p, token=t(name).get("token"))
            rec("cross:node-token-on-manager", name, "GET", p, st, raw, "denied")
    for p in ["/api/v1/nodes", "/api/v1/cluster/instances", "/api/me", "/api/v1/token/self"]:
        st, raw, _ = req(MGR, "GET", p, token=t("pp250n-n-image-rw").get("token"))
        rec("cross:node-image-token-on-manager", "pp250n-n-image-rw", "GET", p, st, raw,
            "denied", "shared image:rw scope name, but separate token store")
    for p in ["/api/v1/nodes", "/api/v1/cluster/instances", "/api/v1/token/self"]:
        st, raw, _ = req(MGR, "GET", p, token=t("pp250n-n-admin").get("token"))
        rec("cross:node-admin-token-on-manager", "pp250n-n-admin", "GET", p, st, raw, "denied",
            "shared admin scope name, but separate token store")

    # token login: manager-scoped token on node, node-scoped token on manager
    for who, base, name, password in [
        ("node-login-with-manager-token", NODE, "pp250n-m-cluster-r", t("pp250n-m-cluster-r").get("token")),
        ("manager-login-with-manager-token", MGR, "pp250n-m-cluster-r", t("pp250n-m-cluster-r").get("token")),
        ("manager-login-with-node-token", MGR, "pp250n-n-facts", t("pp250n-n-facts").get("token")),
        ("node-login-with-node-token", NODE, "pp250n-n-facts", t("pp250n-n-facts").get("token")),
        ("node-login-with-node-admin-token", NODE, "pp250n-n-admin", t("pp250n-n-admin").get("token")),
        ("manager-login-with-manager-admin-token", MGR, "pp250n-m-admin", t("pp250n-m-admin").get("token")),
    ]:
        if not password:
            continue
        st, raw, ck, _ = login(base, "admin", password, "token")
        S["probes"].append({
            "section": "login:" + who, "token": name, "method": "POST", "path": "/ui/login",
            "status": st, "code": "", "body": "cookie=%s %s" % (bool(ck), brief(raw)),
            "expect": "login", "ok": None, "note": "",
        })


# ---------------------------------------------------------------------------
# D. node-side scope enforcement matrix
# ---------------------------------------------------------------------------
FED = {
    ("GET", "/api/v1/node/identity"): ["node:identity:r"],
    ("GET", "/api/v1/node/facts"): ["node:facts:r"],
    ("GET", "/api/v1/node/instances"): ["node:instances:r"],
    ("GET", "/api/v1/node/instances/pp250n-nonexistent"): ["node:instances:r"],
    ("POST", "/api/v1/node/instances/pp250n-nonexistent/action"): ["node:instances:rw"],
    ("GET", "/api/v1/node/networks"): ["node:networks:r"],
    ("POST", "/api/v1/node/networks"): ["node:networks:rw"],
    ("GET", "/api/v1/node/datastores"): ["node:datastores:r"],
    ("GET", "/api/v1/node/templates"): ["node:catalog:r"],
    ("GET", "/api/v1/node/images"): ["node:catalog:r"],
    ("GET", "/api/v1/node/environments"): ["node:facts:r"],
    ("GET", "/api/v1/node/topology/segments/1"): ["node:networks:r"],
}
AUTOMATION = {
    ("GET", "/api/v1/template"): "any",
    ("POST", "/api/v1/template"): ["template:rw"],
    ("GET", "/api/v1/image"): "any",
    ("POST", "/api/v1/image"): ["image:rw"],
    ("GET", "/api/v1/secret"): ["secret:r", "secret:rw"],
    ("POST", "/api/v1/secret"): ["secret:rw"],
    ("GET", "/api/v1/instance"): "any",
    ("POST", "/api/v1/instance"): ["instance:rw"],
    ("GET", "/api/v1/token"): ["admin"],
    ("POST", "/api/v1/token"): ["admin"],
    ("GET", "/api/v1/token/self"): "any",
}
WRITE_BODIES = {
    ("POST", "/api/v1/node/instances/pp250n-nonexistent/action"): {"action": "start"},
    ("POST", "/api/v1/node/networks"): {},
    ("POST", "/api/v1/template"): {},
    ("POST", "/api/v1/image"): {},
    ("POST", "/api/v1/secret"): {},
    ("POST", "/api/v1/instance"): {},
    ("POST", "/api/v1/token"): {},
}
MATRIX_TOKENS = [
    "pp250n-n-facts", "pp250n-n-instances-r", "pp250n-n-instances-rw", "pp250n-n-networks-r",
    "pp250n-n-networks-rw", "pp250n-n-datastores-r", "pp250n-n-catalog-r", "pp250n-n-service",
    "pp250n-n-admin", "pp250n-n-default", "pp250n-n-instance-r", "pp250n-n-instance-rw",
    "pp250n-n-template-r", "pp250n-n-image-rw",
]


def scope_matrix(tok, node_cookie):
    for name in MATRIX_TOKENS:
        t = tok.get(name)
        if not t or not t.get("token"):
            continue
        for (method, path), required in list(FED.items()) + list(AUTOMATION.items()):
            body = WRITE_BODIES.get((method, path)) if method != "GET" else None
            st, raw, _ = req(NODE, method, path, token=t["token"], body=body)
            if required == "any":
                expect = "allowed"
            else:
                expect = "allowed" if has_scope(t, required) else "denied"
            rec("scope:node", name, method, path, st, raw, expect,
                "required=" + ("any authenticated" if required == "any" else "/".join(required)))
    # topology: admin session (no token) must be denied per docs 4.4
    st, raw, _ = req(NODE, "GET", "/api/v1/node/topology/segments/1", cookie=node_cookie)
    rec("scope:admin-session-topology", "admin-session", "GET", "/api/v1/node/topology/segments/1", st, raw, "denied",
        "docs 4.4: topology only accepts node service token")
    # token/self descriptions
    for name in ["pp250n-n-service", "pp250n-n-default", "pp250n-m-default", "pp250n-m-owner-admin"]:
        t = tok.get(name)
        if not t or not t.get("token"):
            continue
        base = MGR if name.startswith("pp250n-m-") else NODE
        st, raw, _ = req(base, "GET", "/api/v1/token/self", token=t["token"])
        rec("token-self", name, "GET", "/api/v1/token/self", st, raw, "allowed")


# ---------------------------------------------------------------------------
# E. legacy /api/* behaviour for admin-owned narrow tokens
# ---------------------------------------------------------------------------
LEGACY_GETS = ["/api/instance", "/api/network", "/api/datastore", "/api/hyper", "/api/user", "/api/audit"]
LEGACY_WRITES = [
    ("DELETE", "/api/instance/pp250n-nonexistent", None),
    ("PUT", "/api/instance/pp250n-nonexistent/start", None),
]


def legacy_admin_tokens(tok, node_cookie):
    for name in ["pp250n-n-facts", "pp250n-n-instance-r", "pp250n-n-service", "pp250n-n-admin"]:
        t = tok.get(name)
        if not t or not t.get("token"):
            continue
        for p in LEGACY_GETS:
            st, raw, _ = req(NODE, "GET", p, token=t["token"])
            rec("legacy:admin-owned-narrow-token", name, "GET", p, st, raw, "allowed",
                "docs 10.1: admin owner => legacy bypass")
        for method, p, body in LEGACY_WRITES:
            st, raw, _ = req(NODE, method, p, token=t["token"], body=body)
            rec("legacy:admin-owned-narrow-token-write", name, method, p, st, raw, "allowed",
                "write probe on nonexistent target; allow means non-401/403")
    # admin session baseline
    for p in ["/api/user", "/api/audit"]:
        st, raw, _ = req(NODE, "GET", p, cookie=node_cookie)
        rec("legacy:admin-session-baseline", "admin-session", "GET", p, st, raw, "allowed")


# ---------------------------------------------------------------------------
# F. guest session + guest-owned tokens
# ---------------------------------------------------------------------------
def make_guest(node_cookie, tok):
    st, raw, _ = req(NODE, "POST", "/api/user", cookie=node_cookie,
                     body={"name": GUEST_NAME, "password": GUEST_PASS, "type": "guest", "instances": []})
    S["meta"]["guest_create"] = {"status": st, "body": brief(raw)}
    if st != 200:
        return None, None
    st, raw, ck, _ = login(NODE, GUEST_NAME, GUEST_PASS, "token")
    S["meta"]["guest_login"] = {"status": st, "cookie": bool(ck), "body": brief(raw)}
    guest_cookie = ck if st == 301 and ck else None
    # guest-owned tokens created by node admin
    make_token(NODE, node_cookie, "pp250n-g-token-instance-r", ["instance:r"], user=GUEST_NAME)
    make_token(NODE, node_cookie, "pp250n-g-token-node-facts", ["node:facts:r"], user=GUEST_NAME)
    make_token(NODE, node_cookie, "pp250n-g-token-node-instances-r", ["node:instances:r"], user=GUEST_NAME)
    return guest_cookie, None


def guest_probes(tok, guest_cookie):
    # an existing admin-owned instance for ownership checks
    st, raw, _ = req(NODE, "GET", "/api/v1/instance", cookie=os.environ.get("_NODE_ADMIN_COOKIE", ""))
    uuid = ""
    d = jbody(raw) or {}
    items = d.get("items") or []
    if items:
        uuid = items[0].get("uuid") or ""
    S["meta"]["existing_instance_uuid"] = uuid
    if not guest_cookie:
        return
    probes = [
        ("GET", "/api/instance", "allowed"),
        ("GET", "/api/audit", "allowed"),
        ("GET", "/api/hyper", "allowed"),
        ("GET", "/api/zone", "allowed"),
        ("GET", "/api/me", "allowed"),
        ("GET", "/api/network", "denied"),
        ("GET", "/api/datastore", "denied"),
        ("GET", "/api/user", "denied"),
        ("DELETE", "/api/instance/pp250n-nonexistent", "denied"),
        ("PUT", "/api/instance/pp250n-nonexistent/start", "allowed"),
        ("GET", "/api/v1/node/identity", "denied"),
        ("GET", "/api/v1/node/instances", "denied"),
        ("GET", "/api/v1/instance", "denied"),
        ("GET", "/api/v1/template", "denied"),
        ("GET", "/api/v1/token/self", "denied"),
    ]
    if uuid:
        probes.insert(8, ("GET", "/api/instance/" + uuid, "denied"))
    for method, p, expect in probes:
        st, raw, _ = req(NODE, method, p, cookie=guest_cookie)
        rec("guest-session", "pp250n-guest", method, p, st, raw, expect, "permission.json + ownership")

    # guest-owned tokens
    for name in ["pp250n-g-token-instance-r", "pp250n-g-token-node-facts", "pp250n-g-token-node-instances-r"]:
        t = tok.get(name)
        if not t or not t.get("token"):
            continue
        for method, p, expect in [
            ("GET", "/api/instance", "allowed"),
            ("GET", "/api/network", "denied"),
            ("GET", "/api/user", "denied"),
            ("GET", "/api/audit", "allowed"),
            ("DELETE", "/api/instance/pp250n-nonexistent", "denied"),
            ("PUT", "/api/instance/pp250n-nonexistent/start", "allowed"),
            ("GET", "/api/v1/node/identity", "denied"),
            ("GET", "/api/v1/node/facts", "allowed" if name == "pp250n-g-token-node-facts" else "denied"),
            ("GET", "/api/v1/node/instances", "allowed" if name == "pp250n-g-token-node-instances-r" else "denied"),
            ("GET", "/api/v1/instance", "allowed"),
            ("POST", "/api/v1/instance", "denied"),
            ("GET", "/api/v1/token/self", "allowed"),
        ]:
            body = {} if method == "POST" else None
            st, raw, _ = req(NODE, method, p, token=t["token"], body=body)
            rec("guest-owned-token", name, method, p, st, raw, expect,
                "token owner is guest; permission.json + ownership, except federation is scope-only")


# ---------------------------------------------------------------------------
# G. manager proxy checks + node audit attribution
# ---------------------------------------------------------------------------
def proxy_probes(tok, node_cookie):
    t = lambda n: tok.get(n, {}).get("token", "")
    base = "/api/v1/nodes/%s/proxy" % PROXY_NODE
    probes = [
        ("pp250n-m-cluster-r", "GET", base + "/api/instance", None, "docs 10.1: cluster:r read via proxy; new owner guard may restrict"),
        ("pp250n-m-cluster-r", "GET", base + "/api/hyper", None, "docs 10.1: cluster:r read via proxy"),
        ("pp250n-m-cluster-r", "GET", base + "/api/user", None, "docs 10.1: cluster:r read via proxy"),
        ("pp250n-m-cluster-r", "GET", base + "/api/audit", None, "docs 10.1: cluster:r read via proxy"),
        ("pp250n-m-cluster-r", "GET", base + "/api/v1/secret", None, "cluster:r read via proxy"),
        ("pp250n-m-cluster-r", "GET", base + "/api/v1/node/identity", None, "cluster:r read via proxy"),
        ("pp250n-m-cluster-r", "POST", base + "/api/v1/instance/pp250n-nonexistent/action", "denied", "read-only token must not write"),
        ("pp250n-m-cluster-rw", "POST", base + "/api/v1/instance/pp250n-nonexistent/action", None, "cluster:rw write to nonexistent instance"),
        ("pp250n-m-cluster-rw", "GET", base + "/api/instance", None, "cluster:rw read"),
        ("pp250n-m-owner-admin", "GET", base + "/api/instance", None, "owner-admin token read"),
        ("pp250n-m-owner-admin", "GET", base + "/api/user", None, "owner-admin token legacy read"),
    ]
    for name, method, path, expect, note in probes:
        body = {"action": "start"} if method == "POST" else None
        st, raw, _ = req(MGR, method, path, token=t(name), body=body)
        rec("proxy:token", name, method, path, st, raw, expect, note)

    # admin session baseline through proxy (not a token)
    for method, path, body, expect in [
        ("GET", base + "/api/instance", None, "allowed"),
        ("GET", base + "/api/user", None, "allowed"),
        ("GET", base + "/api/v1/node/identity", None, "allowed"),
    ]:
        st, raw, _ = req(MGR, method, path, cookie=MGR_COOKIE, body=body)
        rec("proxy:admin-session", "manager-admin-session", method, path, st, raw, expect)

    # identity attribution: create a temp secret through the proxy as manager admin
    st, raw, hdrs = req(MGR, "POST", base + "/api/v1/secret", cookie=MGR_COOKIE,
                        body={"name": SECRET_NAME, "type": "ssh_deploy_key"})
    rid = ""
    try:
        rid = hdrs.get("X-LightStar-Request-Id") or ""
    except Exception:
        pass
    S["meta"]["proxy_secret_create"] = {"status": st, "body": brief(raw), "requestId": rid}
    if st in (200, 201):
        st2, raw2, _ = req(NODE, "GET", "/api/audit", cookie=node_cookie)
        entries = []
        d = jbody(raw2) or {}
        for it in d.get("items") or d.get("data") or []:
            if isinstance(it, dict) and SECRET_NAME in str(it.get("url", "")):
                entries.append({k: it.get(k) for k in ("user", "date", "method", "url", "status", "action", "target", "requestId")})
        S["meta"]["node_audit_secret_entries"] = entries[-5:]
        S["meta"]["node_audit_http"] = st2
    # cleanup: delete temp secret (proxy first, direct fallback)
    st, raw, _ = req(MGR, "DELETE", base + "/api/v1/secret/" + SECRET_NAME, cookie=MGR_COOKIE)
    S["meta"]["proxy_secret_delete"] = {"status": st, "body": brief(raw)}
    if st not in (200, 204):
        st, raw, _ = req(NODE, "DELETE", "/api/v1/secret/" + SECRET_NAME, cookie=node_cookie)
        S["meta"]["direct_secret_delete"] = {"status": st, "body": brief(raw)}


# ---------------------------------------------------------------------------
# H. cleanup + verification
# ---------------------------------------------------------------------------
def cleanup(tok, node_cookie):
    deleted = []
    for c in S["creations"]:
        if c["status"] != 201 or not c.get("id"):
            continue
        base = NODE if c["listener"] == "node" else MGR
        cookie = node_cookie if c["listener"] == "node" else MGR_COOKIE
        st, raw, _ = req(base, "DELETE", "/api/v1/token/" + c["id"], cookie=cookie)
        deleted.append({"name": c["name"], "listener": c["listener"], "status": st, "body": brief(raw)})
    S["cleanup"]["tokens_deleted"] = deleted
    if (S["meta"].get("guest_create") or {}).get("status") == 200:
        st, raw, _ = req(NODE, "DELETE", "/api/user/" + GUEST_NAME, cookie=node_cookie)
        S["cleanup"]["guest_delete"] = {"status": st, "body": brief(raw)}
    # verification
    ver = {}
    st, raw, _ = req(NODE, "GET", "/api/v1/token", cookie=node_cookie)
    d = jbody(raw) or {}
    ver["node_tokens_left"] = [it.get("name") for it in (d.get("items") or []) if str(it.get("name", "")).startswith("pp250n-")]
    st, raw, _ = req(MGR, "GET", "/api/v1/token", cookie=MGR_COOKIE)
    d = jbody(raw) or {}
    ver["manager_tokens_left"] = [it.get("name") for it in (d.get("items") or []) if str(it.get("name", "")).startswith("pp250n-")]
    st, raw, _ = req(NODE, "GET", "/api/user", cookie=node_cookie)
    d = jbody(raw) or {}
    ver["users_left"] = [it.get("name") for it in (d.get("items") or []) if str(it.get("name", "")).startswith("pp250n-")]
    st, raw, _ = req(NODE, "GET", "/api/v1/secret", cookie=node_cookie)
    d = jbody(raw) or {}
    ver["secrets_left"] = [it.get("name") for it in (d.get("items") or []) if str(it.get("name", "")).startswith("pp250n-")]
    st, raw, _ = req(MGR, "GET", "/api/v1/nodes", cookie=MGR_COOKIE)
    d = jbody(raw) or {}
    ver["manager_nodes"] = [it.get("name") for it in (d.get("items") or [])]
    S["cleanup"]["verification"] = ver


# ---------------------------------------------------------------------------
def main():
    node_cookie = preflight()
    os.environ["_NODE_ADMIN_COOKIE"] = node_cookie
    create_tokens(node_cookie)
    tok = {}
    for c in S["creations"]:
        if c["status"] == 201 and c.get("token"):
            tok[c["name"]] = c
    ng_cookie = None
    try:
        cross_listener(tok, node_cookie)
        scope_matrix(tok, node_cookie)
        legacy_admin_tokens(tok, node_cookie)
        ng_cookie, _ = make_guest(node_cookie, tok)
        for c in S["creations"]:
            if c["status"] == 201 and c.get("token"):
                tok[c["name"]] = c
        guest_probes(tok, ng_cookie)
        proxy_probes(tok, node_cookie)
    finally:
        cleanup(tok, node_cookie)
        with open(RESULTS, "w") as f:
            json.dump(S, f, indent=1)
        # compact textual summary
        print("== creations ==")
        for c in S["creations"]:
            print("%-6s %-28s req=%-40s -> %s scopes=%s groups=%s" % (
                c["listener"], c["name"], c["requested"], c["status"],
                ",".join(c["returnedScopes"] or []), ",".join(c["groups"] or [])))
        print("== probes ==")
        for p in S["probes"]:
            flag = "" if p["ok"] is None else (" OK" if p["ok"] else " <<< MISMATCH")
            print("%-36s %-28s %-5s %-52s -> %s %-22s%s" % (
                p["section"], p["token"], p["method"], p["path"], p["status"], p["code"], flag))
        print("== cleanup ==")
        print(json.dumps(S["cleanup"], indent=1))
        print("== meta ==")
        print(json.dumps({k: v for k, v in S["meta"].items() if k != "node_login"}, indent=1))


if __name__ == "__main__":
    main()
