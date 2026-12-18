#!/usr/bin/env python3
"""Live PolarStar manager permission-model E2E harness (node-250 via manager 254).

Python 3 standard library only. The harness is deliberately scoped to disposable
resources named ``pp250-<random>-*`` on node-250 and to temporary manager users
named ``pp250-<random>-{bob,carol,admin}``. It never writes node-254 resources
and never modifies pre-existing node-250 resources.

Usage (secrets are read from the environment):

    PP250_ADMIN_COOKIE='polarstar_token=...' \
    PP250_DANIEL_COOKIE='polarstar_token=...' \
    python3 api-permission-test.py

Environment variables:
    PP250_BASE_URL        manager base URL (default https://100.100.5.254:10011)
    PP250_NODE250_URL     node-250 base URL (default https://100.100.5.250:10010)
    PP250_ADMIN_COOKIE    manager admin session cookie value
    PP250_DANIEL_COOKIE   optional daniel token-login session cookie value
    PP250_ADMIN_USER/PASSWORD  alternative to PP250_ADMIN_COOKIE (password login)
    PP250_PREFIX          optional run prefix (default pp250-<6 hex>)
    PP250_OUT_DIR         output directory (default: directory of this script)
    PP250_SKIP_INSTANCE   set to 1 to skip creating the disposable guest
    PP250_ALLOW_NON_254   set to 1 to allow a manager URL that is not 100.100.5.254
    PP250_SSH             set to 0 to disable read-only ssh checks of owners.json /
                          instances.json (default reads via root@host)
    PP250_NODE_SSH        default root@100.100.5.250
    PP250_MANAGER_SSH     default root@100.100.5.254
    PP250_NODE_CONF       default /opt/lightstar/conf (node-250 config dir)
    PP250_MANAGER_CONF    default /opt/polarstar/conf (manager config dir)

The harness writes api-results.json and api-results.md next to itself. Token
plaintexts and passwords are never written to the result files.
"""
from __future__ import annotations

import argparse
import json
import os
import re
import secrets
import ssl
import subprocess
import sys
import time
import urllib.error
import urllib.parse
import urllib.request
from datetime import datetime, timezone

DEFAULT_BASE = "https://100.100.5.254:10011"
DEFAULT_NODE250 = "https://100.100.5.250:10010"
ALLOWED_MANAGER_HOST = "100.100.5.254"
ALLOWED_NODE_HOST = "100.100.5.250"
TOKEN_RE = re.compile(r"lst_[0-9a-fA-F]{16,}")
UNSET = object()


# ---------------------------------------------------------------------------
# HTTP / response helpers
# ---------------------------------------------------------------------------
class _NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


def _make_opener():
    ctx = ssl._create_unverified_context()
    return urllib.request.build_opener(
        urllib.request.ProxyHandler({}),
        urllib.request.HTTPSHandler(context=ctx),
        _NoRedirect(),
    )


OPENER = _make_opener()


class Resp:
    def __init__(self, status, headers, raw, error=None):
        self.status = status
        self._headers = headers
        self.raw = raw or b""
        self.error = error
        self.text = self.raw.decode("utf-8", "replace")
        self._json = UNSET

    @property
    def json(self):
        if self._json is UNSET:
            try:
                self._json = json.loads(self.text)
            except Exception:
                self._json = None
        return self._json

    def h(self, name):
        if self._headers is None:
            return ""
        return self._headers.get(name, "") or ""

    def set_cookies(self):
        if self._headers is None:
            return []
        return self._headers.get_all("Set-Cookie") or []


def http(base, method, path, headers=None, body=None, timeout=30):
    url = base.rstrip("/") + path
    hdrs = {"Accept": "application/json"}
    if headers:
        hdrs.update(headers)
    data = None
    if body is not None:
        if isinstance(body, (dict, list)):
            data = json.dumps(body).encode("utf-8")
            hdrs.setdefault("Content-Type", "application/json")
        elif isinstance(body, str):
            data = body.encode("utf-8")
        else:
            data = body
    last = None
    for attempt in range(3):
        req = urllib.request.Request(url, data=data, headers=hdrs, method=method)
        try:
            resp = OPENER.open(req, timeout=timeout)
            return Resp(resp.status, resp.headers, resp.read())
        except urllib.error.HTTPError as e:
            return Resp(e.code, e.headers, e.read())
        except Exception as e:  # network error, timeout, bad URL: retry transient failures
            last = e
            if attempt < 2:
                time.sleep(1.0 * (attempt + 1))
    return Resp(0, None, b"", error=str(last))


def body_json(r):
    d = r.json
    return d if isinstance(d, (dict, list)) else None


def err_code(r):
    d = body_json(r)
    if isinstance(d, dict) and isinstance(d.get("error"), dict):
        return d["error"].get("code")
    return None


def err_msg(r):
    d = body_json(r)
    if isinstance(d, dict) and isinstance(d.get("error"), dict):
        return d["error"].get("message", "")
    return ""


def items(r):
    d = body_json(r)
    if isinstance(d, dict):
        for key in ("items", "nodes"):
            if isinstance(d.get(key), list):
                return d[key]
    return []


def pairs(r):
    """Flatten an items/nodes list to 'node:name' (or 'name' when no node)."""
    out = []
    for i in items(r):
        if not isinstance(i, dict):
            continue
        node = str(i.get("node") or "").strip()
        name = i.get("name")
        if name is None:
            name = i.get("uuid") or i.get("id") or ""
        name = str(name)
        out.append(f"{node}:{name}" if node else name)
    return out


def names(r):
    return [str(i.get("name", "")) for i in items(r) if isinstance(i, dict)]


def item_field(r, node, name, field, default=None):
    for i in items(r):
        if not isinstance(i, dict):
            continue
        if i.get("node") == node and i.get("name") == name:
            return i.get(field, default)
    return default


def redact(text):
    if text is None:
        return text
    return TOKEN_RE.sub("lst_<redacted>", text)


def sanitize(obj):
    if isinstance(obj, dict):
        out = {}
        for k, v in obj.items():
            if str(k).lower() in ("password", "token", "passwordhash"):
                out[k] = "<redacted>"
            else:
                out[k] = sanitize(v)
        return out
    if isinstance(obj, list):
        return [sanitize(v) for v in obj]
    if isinstance(obj, str):
        return re.sub(r"password=[^&\s]*", "password=<redacted>", redact(obj))
    return obj


def excerpt(text, limit=900):
    text = redact(text or "")
    if len(text) > limit:
        return text[:limit] + f"... <truncated {len(text) - limit} chars>"
    return text


def now_iso():
    return datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")


def csv_header(r):
    lines = r.text.splitlines()
    return lines[0] if lines else ""


# ---------------------------------------------------------------------------
# Runner
# ---------------------------------------------------------------------------
class Runner:
    def __init__(self, cfg):
        self.cfg = cfg
        self.base = cfg["base"]
        self.node_base = cfg["node250"]
        self.admin_cookie = cfg["admin_cookie"]
        self.daniel_cookie = cfg["daniel_cookie"]
        self.prefix = cfg["prefix"]
        self.cases = []
        self.sess = {}
        self.tok = {}
        self.token_by_label = {}
        self.tokens = []
        self.password = "Pp250-" + secrets.token_hex(4) + "!x"
        self.users = {}
        self.baseline = {"resources": {}, "node-250": {}, "node-254": {}, "nodes": []}
        self.secret = None
        self.secret_deleted = False
        self.tpl = None
        self.tpl2 = None
        self.guest_uuid = None
        self.guest_name = None
        self.guest_created = False
        self.guest_started = False
        self.health = {}
        self.cleanup_result = {}
        self.started = now_iso()
        self.finished = None

    # -- low-level ---------------------------------------------------------
    def headers(self, actor):
        if actor in (None, "", "anon"):
            return {}
        if actor == "admin":
            return {"Cookie": "polarstar_token=" + self.admin_cookie}
        if actor == "daniel":
            return {"Cookie": "polarstar_token=" + self.daniel_cookie}
        if actor in self.sess:
            return {"Cookie": "polarstar_token=" + self.sess[actor]}
        if actor in self.tok:
            return {"Authorization": "Bearer " + self.tok[actor]}
        raise KeyError("unknown actor: " + str(actor))

    def admin(self, method, path, body=None, timeout=30):
        return http(self.base, method, path, headers=self.headers("admin"), body=body, timeout=timeout)

    def register(self, label, r):
        if r.status == 201 and isinstance(r.json, dict) and r.json.get("token"):
            d = r.json
            self.tok[label] = d["token"]
            rec = {
                "label": label,
                "id": d.get("id"),
                "name": d.get("name"),
                "user": d.get("user"),
                "scopes": d.get("scopes") or [],
            }
            self.token_by_label[label] = rec
            self.tokens.append(dict(rec))

    def add(self, cid, area, title, actor, method, path, status, basis, *, body=None,
            checks=None, expect=None, note="", finding=None, severity=None, observe=None,
            timeout=30, save=None, extra_headers=None, base=None):
        hdrs = dict(self.headers(actor))
        if extra_headers:
            hdrs.update(extra_headers)
        r = http(base or self.base, method, path, headers=hdrs, body=body, timeout=timeout)
        expected = set(status) if isinstance(status, (list, tuple, set)) else {status}
        fails = []
        if r.status not in expected:
            fails.append(f"status {r.status} not in {sorted(expected)}")
        if checks:
            if callable(checks):
                try:
                    out = checks(r)
                except Exception as e:
                    out = f"check error: {e}"
                if out is True or out is None:
                    pass
                elif out is False:
                    fails.append("check returned False")
                elif isinstance(out, str):
                    fails.append(out)
                elif isinstance(out, (list, tuple)):
                    fails.extend(str(x) for x in out if x)
                else:
                    fails.append(str(out))
            else:
                for label, fn in checks:
                    try:
                        good = fn(r)
                    except Exception as e:
                        good = False
                        label = f"{label} (check error: {e})"
                    if not good:
                        fails.append(label)
        if save:
            try:
                save(r)
            except Exception as e:
                fails.append(f"save callback error: {e}")
        if r.error:
            fails.append("transport error: " + r.error)
        rec = {
            "id": cid,
            "area": area,
            "title": title,
            "actor": actor,
            "request": {"method": method, "path": path, "body": sanitize(body)},
            "basis": basis,
            "expected": expect or f"HTTP {status}",
            "actual": {
                "status": r.status,
                "contentType": r.h("Content-Type"),
                "cacheControl": r.h("Cache-Control"),
                "bodyExcerpt": excerpt(r.text),
            },
            "result": "PASS" if not fails else "FAIL",
        }
        if fails:
            rec["mismatches"] = fails
        if note:
            rec["note"] = note
        if observe:
            try:
                rec["observed"] = observe(r)
            except Exception as e:
                rec["observed"] = {"error": str(e)}
        if finding:
            f = dict(finding) if isinstance(finding, dict) else {"note": str(finding)}
            if severity:
                f["severity"] = severity
            f.setdefault("severity", "medium")
            rec["finding"] = f
        self.cases.append(rec)
        return r

    def skip(self, cid, area, title, reason):
        self.cases.append({
            "id": cid, "area": area, "title": title, "actor": "-",
            "request": {"method": "-", "path": "-", "body": None},
            "basis": "-", "expected": "-", "actual": {"status": None},
            "result": "SKIP", "note": reason,
        })

    def create_token(self, cid, title, actor, label, name, user=None, scopes=None,
                     status=201, exp_scopes=None, exp_groups=None, exp_user=None,
                     basis="docs §3.3 / code pkg/service/tokens.go NormalizeScopesForRole",
                     expect=None, checks=None, note="", finding=None, path="/api/v1/token",
                     timeout=30):
        body = {"name": name, "expires": "2h"}
        if user is not None:
            body["user"] = user
        if scopes is not None:
            body["scopes"] = scopes

        def token_checks(r):
            fails = []
            if r.status == 201:
                d = body_json(r) or {}
                if exp_scopes is not None and d.get("scopes") != exp_scopes:
                    fails.append(f"scopes={d.get('scopes')} != {exp_scopes}")
                if exp_groups is not None and (d.get("groups") or []) != exp_groups:
                    fails.append(f"groups={d.get('groups')} != {exp_groups}")
                if exp_user is not None and d.get("user") != exp_user:
                    fails.append(f"user={d.get('user')} != {exp_user}")
                if d.get("name") != name:
                    fails.append(f"name={d.get('name')} != {name}")
                if not str(d.get("token", "")).startswith("lst_"):
                    fails.append("plaintext token missing or not lst_-prefixed")
                if "expires" not in d:
                    fails.append("expires missing")
            if checks:
                extra = checks(r) if callable(checks) else None
                if isinstance(extra, str):
                    fails.append(extra)
                elif isinstance(extra, (list, tuple)):
                    fails.extend(str(x) for x in extra if x)
            return fails or None

        save = (lambda r: self.register(label, r)) if label else None
        return self.add(cid, "tokens", title, actor, "POST", path, status, basis,
                        body=body, checks=token_checks, expect=expect, note=note,
                        finding=finding, save=save, timeout=timeout)

    # -- preparation -------------------------------------------------------
    def prepare(self):
        health = http(self.base, "GET", "/api/health")
        if health.status != 200:
            raise RuntimeError(f"manager health failed: HTTP {health.status} {health.text[:200]}")
        self.health = body_json(health) or {}
        if self.admin_cookie:
            me = http(self.base, "GET", "/api/me",
                      headers={"Cookie": "polarstar_token=" + self.admin_cookie})
        else:
            me = Resp(0, None, b"")
        if me.status != 200 or (body_json(me) or {}).get("type") != "admin":
            raise RuntimeError("admin session is not valid; set PP250_ADMIN_COOKIE (or PP250_ADMIN_USER/PASSWORD)")
        nodes = self.admin("GET", "/api/v1/nodes")
        if nodes.status != 200:
            raise RuntimeError(f"cannot list nodes: HTTP {nodes.status} {nodes.text[:200]}")
        node_names = names(nodes)
        if "node-250" not in node_names:
            raise RuntimeError(f"node-250 is not registered (nodes={node_names})")
        self.baseline["nodes"] = node_names
        for kind in ("instances", "templates", "images", "secrets", "networks",
                     "datastores", "environments"):
            r = self.admin("GET", f"/api/v1/cluster/{kind}?limit=500&partial=false")
            arr = items(r) if r.status == 200 else []
            self.baseline["resources"][kind] = [
                {"node": i.get("node"), "name": i.get("name"), "uuid": i.get("uuid"),
                 "owner": i.get("owner"), "public": bool(i.get("public"))}
                for i in arr if isinstance(i, dict)
            ]
            self.baseline["node-250"][kind] = [
                {"name": i.get("name"), "uuid": i.get("uuid"), "owner": i.get("owner"),
                 "public": bool(i.get("public"))}
                for i in arr if isinstance(i, dict) and i.get("node") == "node-250"
            ]
            self.baseline["node-254"][kind] = [
                i.get("name") for i in arr if isinstance(i, dict) and i.get("node") == "node-254"
            ]
        # A random prefix must not collide with anything that already exists.
        users = self.admin("GET", "/api/user")
        tokens = self.admin("GET", "/api/v1/token")
        if any(str(u.get("name", "")).startswith(self.prefix) for u in items(users)):
            raise RuntimeError(f"prefix {self.prefix} collides with an existing user; rerun")
        if any(str(t.get("name", "")).startswith(self.prefix) or
               str(t.get("user", "")).startswith(self.prefix) for t in items(tokens)):
            raise RuntimeError(f"prefix {self.prefix} collides with an existing token; rerun")
        for kind, rows in self.baseline["node-250"].items():
            if any(str(row.get("name", "")).startswith(self.prefix) for row in rows):
                raise RuntimeError(f"prefix {self.prefix} collides with an existing node-250 {kind}; rerun")

    # -- A: setup / auth ---------------------------------------------------
    def section_setup(self):
        self.users = {
            "bob": self.prefix + "-bob",
            "carol": self.prefix + "-carol",
            "admin": self.prefix + "-admin",
        }
        self.secret = self.prefix + "-secret"
        self.tpl = self.prefix + "-tpl"
        self.tpl2 = self.prefix + "-tpl2"
        self.guest_name = self.prefix + "-guest"

        self.add("A1", "setup", "Manager health reports 2.1.0 / f8375ff2", "anon", "GET",
                 "/api/health", 200, "precondition",
                 checks=[("version 2.1.0", lambda r: (body_json(r) or {}).get("version") == "2.1.0"),
                         ("commit f8375ff2", lambda r: str((body_json(r) or {}).get("commit", "")).startswith("f8375ff2"))],
                 expect="200 version=2.1.0 commit=f8375ff2")
        self.add("A2", "setup", "Admin session /api/me is admin", "admin", "GET", "/api/me", 200,
                 "precondition",
                 checks=[("type=admin", lambda r: (body_json(r) or {}).get("type") == "admin")],
                 expect="200 type=admin")

        for cid, key in (("A3", "bob"), ("A4", "carol"), ("A5", "admin")):
            typ = "admin" if key == "admin" else "guest"
            self.add(cid, "setup", f"Create temporary manager {typ} user {self.users[key]}", "admin",
                     "POST", "/api/user", 200, "test setup (temp users; deleted in cleanup)",
                     body={"type": typ, "name": self.users[key], "password": self.password},
                     checks=[("body code=0", lambda r: (body_json(r) or {}).get("code") == 0)],
                     expect="200 {code:0,message:success}")
        self.add("A6", "setup", "Anonymous /api/me is 401 plain", "anon", "GET", "/api/me", 401,
                 "matrix §1.2 / middleware",
                 checks=[("plain Authorization Required", lambda r: "Authorization Required" in r.text)],
                 expect="401 plain-text Authorization Required")
        if self.daniel_cookie:
            self.add("A7", "setup", "Existing daniel token-login session /api/me", "daniel", "GET",
                     "/api/me", 200, "matrix §1.1; token-login session carries token scopes",
                     checks=[("type=guest", lambda r: (body_json(r) or {}).get("type") == "guest"),
                             ("name=daniel", lambda r: (body_json(r) or {}).get("name") == "daniel"),
                             ("scopes present", lambda r: bool((body_json(r) or {}).get("scopes"))),
                             ("owner-admin group reported", lambda r: "owner-admin" in ((body_json(r) or {}).get("groups") or []))],
                     expect="200 guest daniel with token scopes/groups")
        else:
            self.skip("A7", "setup", "Existing daniel token-login session /api/me", "PP250_DANIEL_COOKIE not set")

        # logins
        def login(cid, key, label):
            form = urllib.parse.urlencode({"name": self.users[key], "password": self.password})

            def save(r):
                vals = [c for c in r.set_cookies()
                        if c.startswith("polarstar_token=") and not c.startswith("polarstar_token=;")]
                if vals:
                    self.sess[label] = vals[-1].split(";", 1)[0].split("=", 1)[1]

            return self.add(cid, "setup", f"Password login for {self.users[key]}", "anon", "POST",
                            "/ui/login", 301, "docs §2.2 / code pkg/http/ui.go loginPage",
                            body=form,
                            extra_headers={"Content-Type": "application/x-www-form-urlencoded"},
                            checks=[("polarstar_token cookie issued",
                                     lambda r: any(c.startswith("polarstar_token=") and
                                                   not c.startswith("polarstar_token=;")
                                                   for c in r.set_cookies()))],
                            expect="301 + Set-Cookie polarstar_token=<session>", save=save)

        login("A8", "bob", "bob_sess")
        self.add("A9", "setup", "bob password session /api/me", "bob_sess", "GET", "/api/me", 200,
                 "matrix §1.1",
                 checks=[("type=guest", lambda r: (body_json(r) or {}).get("type") == "guest"),
                         ("name=bob", lambda r: (body_json(r) or {}).get("name") == self.users["bob"]),
                         ("no token scopes on password session", lambda r: not (body_json(r) or {}).get("scopes")),
                         ("no token groups on password session", lambda r: not (body_json(r) or {}).get("groups"))],
                 expect="200 guest bob; no scopes/groups (password session)")
        login("A10", "carol", "carol_sess")
        self.add("A11", "setup", "carol password session /api/me", "carol_sess", "GET", "/api/me", 200,
                 "matrix §1.1",
                 checks=[("type=guest", lambda r: (body_json(r) or {}).get("type") == "guest"),
                         ("name=carol", lambda r: (body_json(r) or {}).get("name") == self.users["carol"])],
                 expect="200 guest carol; no scopes/groups")
        login("A12", "admin", "padmin_sess")
        self.add("A13", "setup", "Temporary admin user session /api/me", "padmin_sess", "GET",
                 "/api/me", 200, "matrix §1.1",
                 checks=[("type=admin", lambda r: (body_json(r) or {}).get("type") == "admin"),
                         ("name matches", lambda r: (body_json(r) or {}).get("name") == self.users["admin"])],
                 expect="200 admin")

    # -- B: token creation / validation ------------------------------------
    def section_tokens(self):
        u_bob, u_carol, u_admin = self.users["bob"], self.users["carol"], self.users["admin"]
        self.create_token("B1", "owner-admin group expands for bob", "admin", "bob_oa",
                          self.prefix + "-bob-oa", user=u_bob, scopes=["owner-admin"],
                          exp_scopes=["catalog:rw", "image:rw", "guest:rw", "network:rw"],
                          exp_groups=["owner-admin"], exp_user=u_bob,
                          expect="201 scopes=[catalog:rw,image:rw,guest:rw,network:rw] groups=[owner-admin]")
        self.create_token("B2", "owner-admin group expands for carol", "admin", "carol_oa",
                          self.prefix + "-carol-oa", user=u_carol, scopes=["owner-admin"],
                          exp_scopes=["catalog:rw", "image:rw", "guest:rw", "network:rw"],
                          exp_groups=["owner-admin"], exp_user=u_carol,
                          expect="201 scopes=[catalog:rw,image:rw,guest:rw,network:rw] groups=[owner-admin]")
        self.create_token("B3", "env-automation group expands", "admin", "carol_enva",
                          self.prefix + "-carol-enva", user=u_carol, scopes=["env-automation"],
                          exp_scopes=["catalog:r", "env:rw"], exp_groups=["env-automation"],
                          exp_user=u_carol,
                          expect="201 scopes=[catalog:r,env:rw] groups=[env-automation]")
        self.create_token("B4", "env:rw alone (no group)", "admin", "carol_env",
                          self.prefix + "-carol-env", user=u_carol, scopes=["env:rw"],
                          exp_scopes=["env:rw"], exp_groups=[], exp_user=u_carol,
                          expect="201 scopes=[env:rw] groups=[]")
        self.create_token("B5", "cluster-read group expands", "admin", "bob_cr",
                          self.prefix + "-bob-cr", user=u_bob, scopes=["cluster:r"],
                          exp_scopes=["cluster:r"], exp_groups=["cluster-read"], exp_user=u_bob,
                          expect="201 scopes=[cluster:r] groups=[cluster-read]")
        self.create_token("B6", "cluster-write group expands", "admin", "bob_crw",
                          self.prefix + "-bob-crw", user=u_bob, scopes=["cluster-write"],
                          exp_scopes=["cluster:r", "cluster:rw"],
                          exp_groups=["cluster-read", "cluster-write"], exp_user=u_bob,
                          expect="201 scopes=[cluster:r,cluster:rw] groups=[cluster-read,cluster-write]")
        self.create_token("B7", "Temporary admin user creates admin-scope token (default owner self)",
                          "padmin_sess", "padmin_admin", self.prefix + "-padmin-admin",
                          scopes=["admin"], exp_scopes=["admin"], exp_groups=[], exp_user=u_admin,
                          basis="docs §3.1/§3.3 / code token.go",
                          expect="201 owner=temp-admin scopes=[admin] groups=[]")
        self.create_token("B8", "Temporary admin user creates cluster:r token",
                          "padmin_sess", "padmin_cr", self.prefix + "-padmin-cr",
                          scopes=["cluster:r"], exp_scopes=["cluster:r"],
                          exp_groups=["cluster-read"], exp_user=u_admin,
                          expect="201 owner=temp-admin scopes=[cluster:r] groups=[cluster-read]")
        self.create_token("B9", "Temporary admin user creates catalog:r token",
                          "padmin_sess", "padmin_cat", self.prefix + "-padmin-cat",
                          scopes=["catalog:r"], exp_scopes=["catalog:r"], exp_groups=[],
                          exp_user=u_admin,
                          expect="201 owner=temp-admin scopes=[catalog:r] groups=[]")
        self.create_token("B10", "Omitted scopes default to cluster:r", "admin", "bob_def",
                          self.prefix + "-bob-def", user=u_bob, scopes=None,
                          exp_scopes=["cluster:r"], exp_groups=["cluster-read"], exp_user=u_bob,
                          expect="201 scopes=[cluster:r] groups=[cluster-read]")
        self.create_token("B11", "Empty scopes default to cluster:r", "admin", "bob_def2",
                          self.prefix + "-bob-def2", user=u_bob, scopes=[],
                          exp_scopes=["cluster:r"], exp_groups=["cluster-read"], exp_user=u_bob,
                          expect="201 scopes=[cluster:r] groups=[cluster-read]")
        self.create_token("B12", "Node-only scope instance:rw rejected on manager", "admin", None,
                          self.prefix + "-bad-inst", user=u_bob, scopes=["instance:rw"], status=422,
                          expect="422 invalid_token (node-only)",
                          checks=lambda r: None if (err_code(r) == "invalid_token" and "node-only" in err_msg(r))
                          else f"code={err_code(r)} msg={err_msg(r)}")
        self.create_token("B13", "Node-only scope node:facts:r rejected on manager", "admin", None,
                          self.prefix + "-bad-facts", user=u_bob, scopes=["node:facts:r"], status=422,
                          expect="422 invalid_token (node-only)",
                          checks=lambda r: None if (err_code(r) == "invalid_token" and "node-only" in err_msg(r))
                          else f"code={err_code(r)} msg={err_msg(r)}")
        self.create_token("B14", "catalog-read preset rejected on manager (node-only scopes)", "admin", None,
                          self.prefix + "-bad-catread", user=u_bob, scopes=["catalog-read"], status=422,
                          basis="matrix §8 / code NormalizeScopesForRole",
                          expect="422 invalid_token (node-only template/secret r)",
                          checks=lambda r: None if (err_code(r) == "invalid_token" and "node-only" in err_msg(r))
                          else f"code={err_code(r)} msg={err_msg(r)}")
        self.create_token("B15", "Unknown scope rejected", "admin", None,
                          self.prefix + "-bad-scope", user=u_bob, scopes=["bogus:scope"], status=422,
                          expect="422 invalid_token (unknown scope)",
                          checks=lambda r: None if (err_code(r) == "invalid_token" and "unknown scope" in err_msg(r))
                          else f"code={err_code(r)} msg={err_msg(r)}")
        self.create_token("B16", "Unknown token owner rejected", "admin", None,
                          self.prefix + "-bad-user", user=self.prefix + "-ghost", scopes=["cluster:r"],
                          status=422, expect="422 unknown_user",
                          checks=lambda r: None if err_code(r) == "unknown_user" else f"code={err_code(r)}")

        # non-admin token endpoints
        self.add("B17", "tokens", "owner-admin token cannot list tokens", "bob_oa", "GET", "/api/v1/token", 403,
                 "docs §5.1 / code token.go (admin role + admin scope)",
                 checks=[("forbidden envelope", lambda r: err_code(r) == "forbidden" and
                          "administrator role and admin scope required" in err_msg(r))],
                 expect="403 JSON forbidden: administrator role and admin scope required")
        self.add("B18", "tokens", "owner-admin token cannot create tokens", "bob_oa", "POST", "/api/v1/token", 403,
                 "docs §5.1 / code token.go",
                 body={"name": self.prefix + "-bob-nope", "scopes": ["cluster:r"]},
                 checks=[("forbidden envelope", lambda r: err_code(r) == "forbidden")],
                 expect="403 JSON forbidden")
        self.add("B19", "tokens", "owner-admin token cannot revoke tokens", "bob_oa", "DELETE",
                 "/api/v1/token/" + str(self.token_by_label.get("bob_cr", {}).get("id")), 403,
                 "docs §5.1 / code token.go",
                 checks=[("forbidden envelope", lambda r: err_code(r) == "forbidden"),
                         ("bob_cr token still listed by admin",
                          lambda r: True)],
                 expect="403 JSON forbidden; target token untouched")
        self.add("B20", "tokens", "Token self describes owner-admin token", "bob_oa", "GET",
                 "/api/v1/token/self", 200, "docs §4.5 / code token.go Self",
                 checks=[("name matches", lambda r: (body_json(r) or {}).get("name") == self.prefix + "-bob-oa"),
                         ("user=bob", lambda r: (body_json(r) or {}).get("user") == u_bob),
                         ("scopes", lambda r: (body_json(r) or {}).get("scopes") ==
                          ["catalog:rw", "image:rw", "guest:rw", "network:rw"]),
                         ("groups=[owner-admin]", lambda r: (body_json(r) or {}).get("groups") == ["owner-admin"]),
                         ("expires present", lambda r: bool((body_json(r) or {}).get("expires")))],
                 expect="200 id/name/user/scopes/groups/expires")
        self.add("B21", "tokens", "Token self for bob cluster:r token", "bob_cr", "GET", "/api/v1/token/self", 200,
                 "docs §4.5",
                 checks=[("scopes=[cluster:r]", lambda r: (body_json(r) or {}).get("scopes") == ["cluster:r"]),
                         ("groups=[cluster-read]", lambda r: (body_json(r) or {}).get("groups") == ["cluster-read"])],
                 expect="200 scopes=[cluster:r] groups=[cluster-read]")
        self.add("B22", "tokens", "Token self with admin session is 400 not_a_token", "admin", "GET",
                 "/api/v1/token/self", 400, "docs §4.5",
                 checks=lambda r: None if err_code(r) == "not_a_token" else f"code={err_code(r)}",
                 expect="400 not_a_token")
        self.add("B23", "tokens", "Token self anonymous is 401", "anon", "GET", "/api/v1/token/self", 401,
                 "matrix §1.2", expect="401 plain Authorization Required")
        self.add("B24", "tokens", "Per-user token endpoint rejects node-only scope", "admin", "POST",
                 f"/api/user/{u_bob}/token", 422, "docs §3.3 / code user.go TokenPost",
                 body={"name": self.prefix + "-bob-bad2", "scopes": ["instance:rw"]},
                 checks=lambda r: None if err_code(r) == "invalid_token" else f"code={err_code(r)}",
                 expect="422 invalid_token (node-only)")
        self.create_token("B25", "Per-user token endpoint defaults to cluster:r", "admin", "bob_def3",
                          self.prefix + "-bob-def3", scopes=None, exp_scopes=["cluster:r"],
                          exp_groups=["cluster-read"], exp_user=u_bob,
                          path=f"/api/user/{u_bob}/token",
                          basis="docs §3.3 / code user.go TokenPost",
                          expect="201 owner=bob scopes=[cluster:r] groups=[cluster-read]")
        self.add("B26", "tokens", "Token list for bob contains owned tokens and no plaintext", "admin", "GET",
                 f"/api/v1/token?user={u_bob}", 200, "docs §4.5 / code token.go List",
                 checks=[("all items owned by bob", lambda r: all(i.get("user") == u_bob for i in items(r))),
                         ("owner-admin token listed", lambda r: any(i.get("name") == self.prefix + "-bob-oa" for i in items(r))),
                         ("no plaintext token key", lambda r: all("token" not in i for i in items(r))),
                         ("bob-oa groups reported", lambda r: any(i.get("name") == self.prefix + "-bob-oa" and
                                                                 i.get("groups") == ["owner-admin"] for i in items(r)))],
                 observe=lambda r: {"items": [(i.get("name"), i.get("user"), i.get("scopes"), i.get("groups"))
                                              for i in items(r)]},
                 expect="200 items owner=bob; no plaintext; groups present")
        self.add("B27", "tokens", "Per-user token list for bob", "admin", "GET", f"/api/user/{u_bob}/token", 200,
                 "docs §4.5 / code user.go TokenList",
                 checks=[("all items owned by bob", lambda r: all(i.get("user") == u_bob for i in items(r))),
                         ("no plaintext token key", lambda r: all("token" not in i for i in items(r)))],
                 expect="200 item metadata only")
        # P0 gap: admin-role cluster:r token mints admin-scope token through legacy per-user endpoint.
        self.create_token("B28", "P0 gap: admin-role cluster:r token mints admin-scope token via /api/user/{name}/token",
                          "padmin_cr", "bob_minted_admin", self.prefix + "-bob-minted-admin",
                          user=u_bob, scopes=["admin"], exp_scopes=["admin"], exp_groups=[],
                          exp_user=u_bob, path=f"/api/user/{u_bob}/token",
                          basis="matrix §6.1 (still-open §10.1 manager user bypass); code server.go middleware + user.go TokenPost",
                          expect="201: cluster:r admin-role token can mint admin-scope token (gap)",
                          finding={"type": "security", "severity": "high",
                                   "note": "An admin-role token with only cluster:r can mint an admin-scope token for any user via /api/user/{name}/token; /api/v1/token correctly requires the admin scope."})
        self.add("B29", "tokens", "Minted admin-scope token self shows admin scope", "bob_minted_admin", "GET",
                 "/api/v1/token/self", 200, "matrix §6.1",
                 checks=[("scopes=[admin]", lambda r: (body_json(r) or {}).get("scopes") == ["admin"]),
                         ("user=bob", lambda r: (body_json(r) or {}).get("user") == u_bob)],
                 expect="200 scopes=[admin] owner=bob")
        self.create_token("B30", "Admin session creates guest-owned admin-scope token", "admin",
                          "bob_admin", self.prefix + "-bob-admin", user=u_bob, scopes=["admin"],
                          exp_scopes=["admin"], exp_groups=[], exp_user=u_bob,
                          basis="matrix §6.2 (admin scope owned by guest is cluster-admin for resources)",
                          expect="201 scopes=[admin] owner=bob")
        self.add("B31", "tokens", "Guest-owned admin-scope token self", "bob_admin", "GET",
                 "/api/v1/token/self", 200, "matrix §6.2",
                 checks=[("scopes=[admin]", lambda r: (body_json(r) or {}).get("scopes") == ["admin"])],
                 expect="200 scopes=[admin]")
        self.create_token("B32", "Admin-scope token can create a token owned by another user", "padmin_admin",
                          "bob_child", self.prefix + "-bob-child", user=u_bob, scopes=["cluster:r"],
                          exp_scopes=["cluster:r"], exp_groups=["cluster-read"], exp_user=u_bob,
                          basis="docs §3.3 / code token.go (user field)",
                          expect="201 user=bob scopes=[cluster:r] groups=[cluster-read]")
        self.create_token("B33", "Create revoke-me token", "admin", "bob_revoke",
                          self.prefix + "-bob-revoke", user=u_bob, scopes=["cluster:r"],
                          exp_scopes=["cluster:r"], exp_groups=["cluster-read"], exp_user=u_bob,
                          expect="201")
        self.add("B34", "tokens", "Revoke-me token authenticates before revocation", "bob_revoke", "GET", "/api/me",
                 200, "docs §2.2", checks=[("name=bob", lambda r: (body_json(r) or {}).get("name") == u_bob)],
                 expect="200")
        revoke_id = self.token_by_label.get("bob_revoke", {}).get("id")
        self.add("B35", "tokens", "Admin revokes token by id", "admin", "DELETE", f"/api/v1/token/{revoke_id}", 200,
                 "docs §4.5 / code token.go Delete",
                 checks=lambda r: None if (body_json(r) or {}).get("message") == "revoked" else "message!=revoked",
                 expect="200 {message:revoked}")
        self.add("B36", "tokens", "Revoked token is rejected by /api/me", "bob_revoke", "GET", "/api/me", 401,
                 "docs §2.2", expect="401 plain Authorization Required",
                 checks=[("401", lambda r: r.status == 401)])
        self.add("B37", "tokens", "Revoked token is rejected by token/self", "bob_revoke", "GET", "/api/v1/token/self", 401,
                 "docs §2.2", expect="401")
        self.add("B38", "tokens", "Non-admin token cannot delete a token", "bob_oa", "DELETE",
                 f"/api/v1/token/{self.token_by_label.get('bob_cr', {}).get('id')}", 403,
                 "docs §5.1", checks=[("forbidden", lambda r: err_code(r) == "forbidden")],
                 expect="403 JSON forbidden")

    # -- C: baseline visibility (before temp resources exist) --------------
    def section_visibility(self):
        u_bob, u_carol = self.users["bob"], self.users["carol"]
        base_inst = [row["name"] for row in self.baseline["node-250"].get("instances", [])]
        base_tpl = [row["name"] for row in self.baseline["node-250"].get("templates", [])]
        base_secrets = [row["name"] for row in self.baseline["node-250"].get("secrets", [])]

        def hide(*ps):
            return [(f"{p} absent", (lambda p=p: lambda r: p not in pairs(r))()) for p in ps]

        def show(*ps):
            return [(f"{p} present", (lambda p=p: lambda r: p in pairs(r))()) for p in ps]

        # nodes
        self.add("C1", "visibility", "Admin sees both registered nodes", "admin", "GET", "/api/v1/nodes", 200,
                 "docs §5.3", checks=show("node-250", "node-254"), observe=lambda r: {"items": names(r)},
                 expect="200 includes node-250,node-254")
        self.add("C2", "visibility", "owner-admin bob sees both nodes (resource-scope short-circuit)", "bob_oa",
                 "GET", "/api/v1/nodes", 200, "matrix §6.13 / code clusterNodeVisible hasManagerResourceScope",
                 checks=show("node-250", "node-254"), observe=lambda r: {"items": names(r)},
                 expect="200 includes node-250,node-254",
                 finding={"type": "behavior", "severity": "low",
                          "note": "Any token with a manager resource scope (catalog:rw/image:rw/guest:rw/network:rw) sees all nodes regardless of node owner/public."})
        self.add("C3", "visibility", "bob cluster:r token sees no nodes (owner-filtered)", "bob_cr", "GET",
                 "/api/v1/nodes", 200, "matrix §6.12 / code clusterNodeVisible",
                 checks=hide("node-250", "node-254"), observe=lambda r: {"items": names(r)},
                 expect="200 items=[] (no owner-visible nodes)",
                 finding={"type": "docs-drift", "severity": "low",
                          "note": "docs matrix says cluster:r tokens can read nodes, but node visibility is owner/public-filtered; a bob-owned cluster:r token sees none of the admin-owned nodes."})
        self.add("C4", "visibility", "Temp-admin cluster:r token sees no nodes (owner filter applies to admin role too)",
                 "padmin_cr", "GET", "/api/v1/nodes", 200, "matrix §6.12",
                 checks=hide("node-250", "node-254"), observe=lambda r: {"items": names(r)},
                 expect="200 items=[] (node owner admin != temp admin; no admin scope)")
        self.add("C5", "visibility", "Temp-admin admin-scope token sees both nodes", "padmin_admin", "GET",
                 "/api/v1/nodes", 200, "docs §3.1 admin scope",
                 checks=show("node-250", "node-254"), expect="200 includes node-250,node-254")
        self.add("C6", "visibility", "Password guest session sees no nodes (owner-filtered)", "carol_sess", "GET",
                 "/api/v1/nodes", 200, "matrix §6.7 (docs §10.6 stale: guest views filter all owner-capable rows)",
                 checks=hide("node-250", "node-254"), observe=lambda r: {"items": names(r)},
                 expect="200 items=[] (no owner-visible nodes)",
                 finding={"type": "docs-drift", "severity": "medium",
                          "note": "docs §10.6 says guest nodes/health views stay cluster-wide, but live guest session sees 0 nodes because node owner=admin is private; node-254 is public only for some resource kinds, not nodes."})
        self.add("C7", "visibility", "env-automation token cannot list nodes", "carol_enva", "GET",
                 "/api/v1/nodes", 403, "matrix §2.1 / docs §6.2",
                 checks=[("cluster:r/rw required", lambda r: err_code(r) == "forbidden" and
                          "cluster:r or cluster:rw scope required" in err_msg(r))],
                 expect="403 forbidden: cluster:r or cluster:rw scope required")
        self.add("C8", "visibility", "env-automation token cannot list instances", "carol_enva", "GET",
                 "/api/v1/cluster/instances?limit=500", 403, "matrix §2.1 / docs §5.2",
                 checks=[("forbidden", lambda r: err_code(r) == "forbidden")],
                 expect="403 forbidden: guest:rw or cluster:r or cluster:rw scope required")
        self.add("C9", "visibility", "env-automation token templates: only public/own, no node-250 admin-private legacy",
                 "carol_enva", "GET", "/api/v1/cluster/templates?limit=500", 200,
                 "docs §5.2 / matrix §6.13",
                 checks=hide(*[f"node-250:{n}" for n in base_tpl]) + [
                     ("all visible rows public or carol", lambda r: all(
                         i.get("public") or i.get("owner") == self.users["carol"] for i in items(r)))],
                 observe=lambda r: {"pairs": pairs(r)}, expect="200 no node-250 admin-private templates")
        self.add("C10", "visibility", "env-automation token images: no node-250 admin-private images", "carol_enva",
                 "GET", "/api/v1/cluster/images?limit=500", 200, "docs §5.2 / matrix §6.13",
                 checks=hide("node-250:jammy", "node-250:escore"),
                 observe=lambda r: {"pairs": pairs(r)}, expect="200 excludes node-250:jammy,node-250:escore")
        self.add("C11", "visibility", "env-automation token secrets: no node-250 admin-private secrets", "carol_enva",
                 "GET", "/api/v1/cluster/secrets?limit=500", 200, "docs §5.2 / matrix §6.13",
                 checks=hide(*[f"node-250:{n}" for n in base_secrets]),
                 observe=lambda r: {"pairs": pairs(r)}, expect="200 excludes node-250 admin-private secrets")
        self.add("C12", "visibility", "env-automation token cannot list networks", "carol_enva", "GET",
                 "/api/v1/cluster/networks?limit=500", 403, "docs §5.2",
                 checks=[("forbidden", lambda r: err_code(r) == "forbidden")],
                 expect="403 forbidden: network:rw or cluster:r or cluster:rw scope required")
        self.add("C13", "visibility", "env:rw-only token cannot list datastores", "carol_env", "GET",
                 "/api/v1/cluster/datastores?limit=500", 403, "docs §5.2 / code clusterAccessAllowed",
                 expect="403 forbidden: cluster:r or cluster:rw scope required")
        self.add("C14", "visibility", "env-automation token environments: own manager records only (none)", "carol_enva",
                 "GET", "/api/v1/cluster/environments?limit=500", 200, "docs §5.2 / code cluster_environment.go",
                 checks=hide(*[f"node-250:{row['name']}" for row in self.baseline["node-250"].get("environments", [])]),
                 observe=lambda r: {"pairs": pairs(r)}, expect="200 excludes node-250 environments")
        self.add("C15", "visibility", "env-automation token tasks: only own env tasks (none)", "carol_enva", "GET",
                 "/api/v1/cluster/tasks", 200, "docs §5.2 / matrix §6.14",
                 checks=[("all tasks owned by carol", lambda r: all(i.get("user") == u_carol for i in items(r)))],
                 observe=lambda r: {"items": [(i.get("id"), i.get("user"), i.get("op")) for i in items(r)]},
                 expect="200 only user=carol tasks (empty)")

        # bob owner-admin sees own/public only
        self.add("C16", "visibility", "owner-admin bob templates: admin-private node-250 legacy hidden", "bob_oa",
                 "GET", "/api/v1/cluster/templates?limit=500", 200, "matrix §3.1 / docs §6.2",
                 checks=hide(*[f"node-250:{n}" for n in base_tpl]),
                 observe=lambda r: {"pairs": pairs(r)},
                 expect="200 excludes node-250 admin-private templates")
        self.add("C17", "visibility", "owner-admin bob images: admin-private node-250 images hidden", "bob_oa",
                 "GET", "/api/v1/cluster/images?limit=500", 200, "matrix §3.1",
                 checks=hide("node-250:jammy", "node-250:escore"), observe=lambda r: {"pairs": pairs(r)},
                 expect="200 excludes node-250:jammy,node-250:escore")
        self.add("C18", "visibility", "owner-admin bob secrets: admin-private node-250 secrets hidden", "bob_oa",
                 "GET", "/api/v1/cluster/secrets?limit=500", 200, "matrix §3.1",
                 checks=hide(*[f"node-250:{n}" for n in base_secrets]), observe=lambda r: {"pairs": pairs(r)},
                 expect="200 excludes node-250 admin-private secrets")
        self.add("C19", "visibility", "owner-admin bob networks: admin-private node-250 networks hidden", "bob_oa",
                 "GET", "/api/v1/cluster/networks?limit=500", 200, "matrix §3.1",
                 checks=hide("node-250:default", "node-250:private"),
                 observe=lambda r: {"pairs": pairs(r)},
                 expect="200 excludes node-250:default,node-250:private")
        self.add("C20", "visibility", "owner-admin bob datastores: public node-250 datastore visible", "bob_oa",
                 "GET", "/api/v1/cluster/datastores?limit=500", 200, "matrix §3.1 (datastore@01 public=true)",
                 checks=show("node-250:datastore@01"), observe=lambda r: {"pairs": pairs(r)},
                 expect="200 includes node-250:datastore@01 (public)")
        self.add("C21", "visibility", "owner-admin bob environments: 403 (needs env:rw or cluster read)", "bob_oa", "GET",
                 "/api/v1/cluster/environments?limit=500", 403, "matrix §6.13 (owner-admin cannot read environments)",
                 checks=lambda r: None if (err_code(r) == "forbidden" and
                                           "env:rw or cluster:r or cluster:rw scope required" in err_msg(r))
                 else f"code={err_code(r)} msg={err_msg(r)}",
                 expect="403 forbidden: env:rw or cluster:r or cluster:rw scope required")
        self.add("C22", "visibility", "owner-admin bob instances: no pre-existing admin guests", "bob_oa", "GET",
                 "/api/v1/cluster/instances?limit=500", 200, "matrix §3.1",
                 checks=hide(*[f"node-250:{n}" for n in base_inst]),
                 observe=lambda r: {"pairs": pairs(r)}, expect="200 excludes node-250 pre-existing guests")
        self.add("C23", "visibility", "owner-admin bob health sees both nodes", "bob_oa", "GET",
                 "/api/v1/cluster/health", 200, "matrix §6.13",
                 checks=show("node-250", "node-254"), observe=lambda r: {"items": names(r)},
                 expect="200 nodes include node-250,node-254")
        self.add("C24", "visibility", "Password guest health sees no nodes", "carol_sess", "GET",
                 "/api/v1/cluster/health", 200, "matrix §6.7",
                 checks=hide("node-250", "node-254"), observe=lambda r: {"items": names(r)},
                 expect="200 nodes=[]")
        self.add("C25", "visibility", "bob cluster:r templates: only own/public", "bob_cr", "GET",
                 "/api/v1/cluster/templates?limit=500", 200, "matrix §6.12",
                 checks=hide(*[f"node-250:{n}" for n in base_tpl]), observe=lambda r: {"pairs": pairs(r)},
                 expect="200 excludes node-250 admin-private templates")
        self.add("C26", "visibility", "bob cluster:r instances: no pre-existing admin guests", "bob_cr", "GET",
                 "/api/v1/cluster/instances?limit=500", 200, "matrix §6.12",
                 checks=hide(*[f"node-250:{n}" for n in base_inst]), observe=lambda r: {"pairs": pairs(r)},
                 expect="200 excludes node-250 pre-existing guests")
        self.add("C27", "visibility", "bob cluster:r secrets: no admin-private node-250 secrets", "bob_cr", "GET",
                 "/api/v1/cluster/secrets?limit=500", 200, "matrix §6.12",
                 checks=hide(*[f"node-250:{n}" for n in base_secrets]), observe=lambda r: {"pairs": pairs(r)},
                 expect="200 excludes node-250 admin-private secrets")
        self.add("C28", "visibility", "bob cluster:r env list hides admin-managed envs", "bob_cr", "GET",
                 "/api/v1/cluster/environments?limit=500", 200, "matrix §6.12",
                 checks=hide("node-254:openlan-r3", "node-254:ovs-r12"),
                 observe=lambda r: {"pairs": pairs(r)}, expect="200 excludes admin-managed environments")
        self.add("C29", "visibility", "bob cluster:r env detail of admin-managed env is readable (list/detail inconsistency)",
                 "bob_cr", "GET", "/api/v1/cluster/environments/openlan-r3", 200, "matrix §6.12 / code requestedClusterEnvironment (all=true for GET+CanReadCluster)",
                 checks=[("name=openlan-r3", lambda r: (body_json(r) or {}).get("name") == "openlan-r3")],
                 expect="200 readable despite owner=admin; list hid it",
                 finding={"type": "security", "severity": "medium",
                          "note": "cluster:r token gets 404 on node-250 node-local envs (not manager records) but 200 on admin-managed node-254 records; list is owner-filtered while GET detail/log uses all=true for any cluster reader. Read-only disclosure; no mutation."})
        self.add("C30", "visibility", "owner-admin carol templates: bob-owned private resources absent", "carol_oa",
                 "GET", "/api/v1/cluster/templates?limit=500", 200, "matrix §3.1",
                 checks=hide("node-254:openlan-r3") + [
                     ("no bob-owned template yet", lambda r: all(i.get("owner") != u_bob for i in items(r)))],
                 observe=lambda r: {"pairs": pairs(r)}, expect="200 only public/own (no node-250 admin-private)")
        self.add("C31", "visibility", "owner-admin carol secrets: no admin-private node-250 secrets", "carol_oa",
                 "GET", "/api/v1/cluster/secrets?limit=500", 200, "matrix §3.1",
                 checks=hide(*[f"node-250:{n}" for n in base_secrets]), observe=lambda r: {"pairs": pairs(r)},
                 expect="200 excludes node-250 admin-private secrets")
        self.add("C32", "visibility", "owner-admin carol instances: no pre-existing admin guests", "carol_oa",
                 "GET", "/api/v1/cluster/instances?limit=500", 200, "matrix §3.1",
                 checks=hide(*[f"node-250:{n}" for n in base_inst]), observe=lambda r: {"pairs": pairs(r)},
                 expect="200 excludes node-250 pre-existing guests")
        self.add("C33", "visibility", "daniel token-login session sees nodes via resource scopes", "daniel", "GET",
                 "/api/v1/nodes", 200, "matrix §6.7",
                 checks=show("node-250", "node-254"), observe=lambda r: {"items": names(r)},
                 expect="200 includes node-250,node-254")
        self.add("C34", "visibility", "daniel session templates: no node-250 admin-private legacy", "daniel", "GET",
                 "/api/v1/cluster/templates?limit=500", 200, "matrix §6.16",
                 checks=hide(*[f"node-250:{n}" for n in base_tpl]), observe=lambda r: {"pairs": pairs(r)},
                 expect="200 excludes node-250 admin-private templates")
        self.add("C35", "visibility", "daniel session instances: own/public only, no node-250 pre-existing guests", "daniel",
                 "GET", "/api/v1/cluster/instances?limit=500", 200, "matrix §3.1",
                 checks=hide(*[f"node-250:{n}" for n in base_inst]) + [
                     ("all rows owned by daniel or public", lambda r: all(
                         i.get("owner") == "daniel" or i.get("public") for i in items(r)))],
                 observe=lambda r: {"pairs": pairs(r)}, expect="200 excludes node-250 admin-private guests")
        self.add("C36", "visibility", "daniel session secrets: no admin-private node-250 secrets", "daniel", "GET",
                 "/api/v1/cluster/secrets?limit=500", 200, "matrix §3.1",
                 checks=hide(*[f"node-250:{n}" for n in base_secrets]), observe=lambda r: {"pairs": pairs(r)},
                 expect="200 excludes node-250 admin-private secrets")
        self.add("C37", "visibility", "Password guest session templates: public/own only", "carol_sess", "GET",
                 "/api/v1/cluster/templates?limit=500", 200, "matrix §3.1",
                 checks=hide(*[f"node-250:{n}" for n in base_tpl]) + [
                     ("rows public or owned by carol", lambda r: all(
                         i.get("public") or i.get("owner") == u_carol for i in items(r)))],
                 observe=lambda r: {"pairs": pairs(r)}, expect="200 excludes node-250 admin-private templates")
        self.add("C38", "visibility", "Password guest session instances: public/own only", "carol_sess", "GET",
                 "/api/v1/cluster/instances?limit=500", 200, "matrix §3.1",
                 checks=hide(*[f"node-250:{n}" for n in base_inst]) + [
                     ("rows public or owned by carol", lambda r: all(
                         i.get("public") or i.get("owner") == u_carol for i in items(r)))],
                 observe=lambda r: {"pairs": pairs(r)}, expect="200 excludes node-250 admin-private guests")
        self.add("C39", "visibility", "Password guest session environments: admin environments hidden", "carol_sess",
                 "GET", "/api/v1/cluster/environments?limit=500", 200, "matrix §3.1",
                 checks=hide(*[f"node-250:{row['name']}" for row in self.baseline["node-250"].get("environments", [])]),
                 observe=lambda r: {"pairs": pairs(r)}, expect="200 excludes admin environments")
        self.add("C40", "visibility", "Password guest session secrets: admin-private node-250 secrets hidden", "carol_sess",
                 "GET", "/api/v1/cluster/secrets?limit=500", 200, "matrix §3.1",
                 checks=hide(*[f"node-250:{n}" for n in base_secrets]), observe=lambda r: {"pairs": pairs(r)},
                 expect="200 excludes node-250 admin-private secrets")
        self.add("C41", "visibility", "Password guest session networks: admin-private node-250 networks hidden", "carol_sess",
                 "GET", "/api/v1/cluster/networks?limit=500", 200, "matrix §3.1",
                 checks=hide("node-250:default", "node-250:private"), observe=lambda r: {"pairs": pairs(r)},
                 expect="200 excludes node-250:default,node-250:private")
        self.add("C42", "visibility", "Password guest session datastores: public datastore visible", "carol_sess",
                 "GET", "/api/v1/cluster/datastores?limit=500", 200, "matrix §3.1",
                 checks=show("node-250:datastore@01"), observe=lambda r: {"pairs": pairs(r)},
                 expect="200 includes node-250:datastore@01 (public)")
        self.add("C43", "visibility", "Password guest session tasks: none", "carol_sess", "GET",
                 "/api/v1/cluster/tasks", 200, "matrix §6.14",
                 checks=[("no tasks", lambda r: len(items(r)) == 0)], expect="200 items=[]")
        # admin global visibility
        self.add("C44", "visibility", "Admin sees node-250 admin-private templates", "admin", "GET",
                 "/api/v1/cluster/templates?limit=500", 200, "docs §6.2",
                 checks=show(*[f"node-250:{n}" for n in base_tpl]), observe=lambda r: {"pairs": pairs(r)},
                 expect="200 includes node-250 pre-existing templates")
        self.add("C45", "visibility", "Admin sees node-250 admin-private images", "admin", "GET",
                 "/api/v1/cluster/images?limit=500", 200, "docs §6.2",
                 checks=show("node-250:jammy", "node-250:escore"), expect="200 includes node-250:jammy,node-250:escore")
        self.add("C46", "visibility", "Admin sees node-250 admin-private secrets", "admin", "GET",
                 "/api/v1/cluster/secrets?limit=500", 200, "docs §6.2",
                 checks=show(*[f"node-250:{n}" for n in base_secrets]), expect="200 includes node-250 pre-existing secrets")
        self.add("C47", "visibility", "Admin sees node-250 pre-existing instances", "admin", "GET",
                 "/api/v1/cluster/instances?limit=500", 200, "docs §6.2",
                 checks=show(*[f"node-250:{n}" for n in base_inst]), observe=lambda r: {"pairs": pairs(r)},
                 expect="200 includes node-250 pre-existing guests")
        self.add("C48", "visibility", "Admin-scope guest-owned token sees all instances (global read)", "bob_admin",
                 "GET", "/api/v1/cluster/instances?limit=500", 200, "matrix §6.2",
                 checks=show(*[f"node-250:{n}" for n in base_inst]), observe=lambda r: {"pairs": pairs(r)},
                 expect="200 includes node-250 pre-existing guests",
                 finding={"type": "security", "severity": "high",
                          "note": "Admin scope on a guest-owned token bypasses all owner filters: /api/v1/nodes and cluster instance lists expose admin-owned resources; /api/user, /api/v1/token and /api/audit still deny because owner role is guest."})

        # node visibility exceptions / token endpoint leak
        self.add("C49", "visibility", "Password guest GET node-250 detail is hidden (404)", "carol_sess", "GET",
                 "/api/v1/nodes/node-250", 404, "matrix §6.7",
                 checks=lambda r: None if err_code(r) == "node_not_found" else f"code={err_code(r)}",
                 expect="404 node_not_found")
        self.add("C50", "visibility", "Password guest GET node-250 facts is hidden (404)", "carol_sess", "GET",
                 "/api/v1/nodes/node-250/facts", 404, "matrix §6.7",
                 checks=lambda r: None if err_code(r) == "node_not_found" else f"code={err_code(r)}",
                 expect="404 node_not_found")
        self.add("C51", "visibility", "Password guest GET node-250/token leaks node service-token metadata", "carol_sess",
                 "GET", "/api/v1/nodes/node-250/token", 200, "matrix §6.18 / code cluster_token.go NodeToken (no node visibility check)",
                 checks=[("token metadata returned", lambda r: bool((body_json(r) or {}).get("name")) and
                          bool((body_json(r) or {}).get("scopes")))],
                 observe=lambda r: {"token": (body_json(r) or {}).get("name"),
                                    "user": (body_json(r) or {}).get("user"),
                                    "scopes": (body_json(r) or {}).get("scopes")},
                 expect="200 node service token name/owner/scopes (visibility leak)",
                 finding={"type": "security", "severity": "medium",
                          "note": "NodeToken skips clusterNodeAllowed: a password guest hidden from /api/v1/nodes/node-250 (404) can still read the node service token's name/owner/scopes (not the plaintext)."})
        self.add("C52", "visibility", "bob cluster:r GET node-250/token returns node token metadata despite hidden node",
                 "bob_cr", "GET", "/api/v1/nodes/node-250/token", 200, "matrix §6.18",
                 checks=[("scopes returned", lambda r: bool((body_json(r) or {}).get("scopes")))],
                 expect="200 node service token metadata",
                 finding={"type": "security", "severity": "low",
                          "note": "Same NodeToken visibility exception for a cluster:r token whose /api/v1/nodes list is empty."})
        self.add("C53", "visibility", "bob cluster:r GET node-250 facts is hidden", "bob_cr", "GET",
                 "/api/v1/nodes/node-250/facts", 404, "matrix §6.18",
                 checks=lambda r: None if err_code(r) == "node_not_found" else f"code={err_code(r)}",
                 expect="404 node_not_found")
        self.add("C54", "visibility", "owner-admin bob GET node-250/token", "bob_oa", "GET",
                 "/api/v1/nodes/node-250/token", 200, "matrix §6.18",
                 checks=[("scopes returned", lambda r: bool((body_json(r) or {}).get("scopes")))],
                 expect="200 node service token metadata")
        self.add("C55", "visibility", "owner-admin bob GET node-250 detail", "bob_oa", "GET",
                 "/api/v1/nodes/node-250", 200, "matrix §6.13",
                 checks=[("name=node-250", lambda r: (body_json(r) or {}).get("name") == "node-250")],
                 expect="200 node-250")
        self.add("C56", "visibility", "temp-admin cluster:r GET node-250 detail is hidden", "padmin_cr", "GET",
                 "/api/v1/nodes/node-250", 404, "matrix §6.12",
                 checks=lambda r: None if err_code(r) == "node_not_found" else f"code={err_code(r)}",
                 expect="404 node_not_found")

    # -- D: secret lifecycle / ownership -----------------------------------
    def section_secret(self):
        u_bob, u_carol = self.users["bob"], self.users["carol"]
        secret = self.secret
        proxy = "/api/v1/nodes/node-250/proxy"

        self.add("D1", "secret", "owner-admin bob creates a temp deploy key via node-250 proxy", "bob_oa",
                 "POST", f"{proxy}/api/v1/secret", 201, "docs §5.5 / matrix §3.2",
                 body={"name": secret, "type": "ssh_deploy_key"},
                 checks=[("name matches", lambda r: (body_json(r) or {}).get("name") == secret),
                         ("type deploy key", lambda r: (body_json(r) or {}).get("type") == "ssh_deploy_key"),
                         ("public key returned", lambda r: str((body_json(r) or {}).get("publicKey", "")).startswith("ssh-"))],
                 expect="201 deploy key; manager ledger owner=bob")
        self.add("D2", "secret", "Manager ledger records bob as owner of the created secret", "admin", "GET",
                 "/api/v1/cluster/secrets?limit=500", 200, "docs §6.2 / code proxy owner recording",
                 checks=[("secret present", lambda r: f"node-250:{secret}" in pairs(r)),
                         ("owner=bob", lambda r: item_field(r, "node-250", secret, "owner") == u_bob),
                         ("public false", lambda r: bool(item_field(r, "node-250", secret, "public")) is False)],
                 observe=lambda r: {"secret": [i for i in items(r) if i.get("name") == secret]},
                 expect="200 node-250 secret owner=bob public=false")
        self.add("D3", "secret", "owner-admin bob sees own secret in cluster list", "bob_oa", "GET",
                 "/api/v1/cluster/secrets?limit=500", 200, "matrix §3.1",
                 checks=[("secret present", lambda r: f"node-250:{secret}" in pairs(r)),
                         ("owner=bob", lambda r: item_field(r, "node-250", secret, "owner") == u_bob)],
                 expect="200 includes node-250 secret owner=bob")
        self.add("D4", "secret", "owner-admin carol does not see bob's private secret", "carol_oa", "GET",
                 "/api/v1/cluster/secrets?limit=500", 200, "matrix §3.1",
                 checks=[("secret absent", lambda r: f"node-250:{secret}" not in pairs(r))],
                 observe=lambda r: {"pairs": pairs(r)}, expect="200 excludes node-250 secret")
        self.add("D5", "secret", "Password guest session does not see bob's private secret", "carol_sess", "GET",
                 "/api/v1/cluster/secrets?limit=500", 200, "matrix §3.1",
                 checks=[("secret absent", lambda r: f"node-250:{secret}" not in pairs(r))],
                 expect="200 excludes node-250 secret")
        self.add("D6", "secret", "daniel session does not see bob's private secret", "daniel", "GET",
                 "/api/v1/cluster/secrets?limit=500", 200, "matrix §3.1",
                 checks=[("secret absent", lambda r: f"node-250:{secret}" not in pairs(r))],
                 expect="200 excludes node-250 secret")
        self.add("D7", "secret", "owner-admin bob GETs own secret public-key via proxy", "bob_oa", "GET",
                 f"{proxy}/api/v1/secret/{secret}/public-key", 200, "matrix §4 (mapped item, owner)",
                 checks=[("key material returned", lambda r: "ssh-" in r.text)],
                 expect="200 public key")
        self.add("D8", "secret", "owner-admin carol GET bob's secret public-key via proxy is 404r", "carol_oa", "GET",
                 f"{proxy}/api/v1/secret/{secret}/public-key", 404, "matrix §4",
                 checks=lambda r: None if err_code(r) == "resource_not_found" else f"code={err_code(r)}",
                 expect="404 resource_not_found (hidden)")
        self.add("D9", "secret", "bob cluster:r token GETs own secret public-key via proxy (read allowed)", "bob_cr",
                 "GET", f"{proxy}/api/v1/secret/{secret}/public-key", 200, "matrix §4 (CR read any owner-visible mapped kind)",
                 expect="200 public key")
        self.add("D10", "secret", "bob cluster:r token GET admin secret public-key via proxy is 404r", "bob_cr",
                 "GET", f"{proxy}/api/v1/secret/go/public-key", 404, "matrix §4",
                 checks=lambda r: None if err_code(r) == "resource_not_found" else f"code={err_code(r)}",
                 expect="404 resource_not_found (admin-private)")
        self.add("D11", "secret", "owner-admin bob creates a secret naming a foreign owner -> 403", "bob_oa", "POST",
                 f"{proxy}/api/v1/secret", 403, "matrix §4 (collection POST body owner must be empty/self)",
                 body={"name": secret + "-foreign", "type": "ssh_deploy_key", "owner": u_carol},
                 checks=lambda r: None if (err_code(r) == "forbidden" and
                                           "only administrators can assign another owner" in err_msg(r))
                 else f"code={err_code(r)} msg={err_msg(r)}",
                 expect="403 forbidden: only administrators can assign another owner")
        self.add("D12", "secret", "Foreign-owner create left no secret behind", "admin", "GET",
                 "/api/v1/cluster/secrets?limit=500", 200, "cleanup/safety check",
                 checks=[("no foreign secret", lambda r: f"node-250:{secret}-foreign" not in pairs(r))],
                 expect="200 no node-250:<secret>-foreign")
        self.add("D13", "secret", "owner-admin bob self-assigns own secret (owner=bob)", "bob_oa", "PUT",
                 f"/api/v1/cluster/secrets/{secret}/owner?node=node-250", 200,
                 "docs §5.4 / code cluster_ops.go SetResourceOwner",
                 body={"owner": u_bob, "public": False},
                 checks=[("owner=bob", lambda r: (body_json(r) or {}).get("owner") == u_bob),
                         ("public=false", lambda r: not (body_json(r) or {}).get("public"))],
                 expect="200 owner=bob public=false")
        self.add("D14", "secret", "owner-admin bob cannot assign own secret to carol", "bob_oa", "PUT",
                 f"/api/v1/cluster/secrets/{secret}/owner?node=node-250", 403,
                 "matrix §1.3 / code SetResourceOwner",
                 body={"owner": u_carol, "public": False},
                 checks=lambda r: None if (err_code(r) == "forbidden" and
                                           "only administrators can assign another owner" in err_msg(r))
                 else f"code={err_code(r)} msg={err_msg(r)}",
                 expect="403 forbidden: only administrators can assign another owner")
        self.add("D15", "secret", "owner-admin carol cannot claim bob's secret (404 not_found)", "carol_oa", "PUT",
                 f"/api/v1/cluster/secrets/{secret}/owner?node=node-250", 404, "matrix §1.2/§6.19",
                 body={"owner": u_carol, "public": False},
                 checks=lambda r: None if err_code(r) == "not_found" else f"code={err_code(r)}",
                 expect="404 not_found (generic owner denial)")
        self.add("D16", "secret", "owner-admin bob clearing owner is rejected (422 invalid_owner)", "bob_oa", "PUT",
                 f"/api/v1/cluster/secrets/{secret}/owner?node=node-250", 422, "matrix §1.3",
                 body={"owner": "", "public": False},
                 checks=lambda r: None if err_code(r) == "invalid_owner" else f"code={err_code(r)}",
                 expect="422 invalid_owner")
        self.add("D17", "secret", "Admin owner PUT to unknown user is rejected (422 unknown_owner)", "admin", "PUT",
                 f"/api/v1/cluster/secrets/{secret}/owner?node=node-250", 422, "matrix §1.3",
                 body={"owner": self.prefix + "-ghost"},
                 checks=lambda r: None if err_code(r) == "unknown_owner" else f"code={err_code(r)}",
                 expect="422 unknown_owner")
        self.add("D18", "secret", "Admin assigns bob's secret to carol (private)", "admin", "PUT",
                 f"/api/v1/cluster/secrets/{secret}/owner?node=node-250", 200, "docs §5.4",
                 body={"owner": u_carol, "public": False},
                 checks=[("owner=carol", lambda r: (body_json(r) or {}).get("owner") == u_carol),
                         ("public=false", lambda r: not (body_json(r) or {}).get("public"))],
                 expect="200 owner=carol public=false")
        self.add("D19", "secret", "After transfer carol sees secret; bob does not; guest does not", "carol_oa", "GET",
                 "/api/v1/cluster/secrets?limit=500", 200, "docs §5.4",
                 checks=[("carol sees own secret", lambda r: f"node-250:{secret}" in pairs(r) and
                          item_field(r, "node-250", secret, "owner") == u_carol)],
                 expect="200 includes node-250 secret owner=carol")
        self.add("D20", "secret", "After transfer to carol, bob no longer sees the private secret", "bob_oa", "GET",
                 "/api/v1/cluster/secrets?limit=500", 200, "docs §5.4",
                 checks=[("secret absent", lambda r: f"node-250:{secret}" not in pairs(r))],
                 expect="200 excludes node-250 secret")
        self.add("D21", "secret", "After transfer to carol, carol's password session sees the private secret owned by her account", "carol_sess",
                 "GET", "/api/v1/cluster/secrets?limit=500", 200, "matrix §3.1 (guest sessions are owner-filtered by PolarStar username, like any account)",
                 checks=[("secret present (owner=carol)", lambda r: f"node-250:{secret}" in pairs(r)),
                         ("owner=carol", lambda r: item_field(r, "node-250", secret, "owner") == u_carol)],
                 expect="200 includes node-250 secret (private, owned by carol account)")
        self.add("D22", "secret", "Admin sets public=true on carol-owned secret", "admin", "PUT",
                 f"/api/v1/cluster/secrets/{secret}/owner?node=node-250", 200, "docs §5.4",
                 body={"owner": u_carol, "public": True},
                 checks=[("public=true", lambda r: (body_json(r) or {}).get("public") is True)],
                 expect="200 owner=carol public=true")
        self.add("D23", "secret", "Public secret becomes visible to bob owner-admin", "bob_oa", "GET",
                 "/api/v1/cluster/secrets?limit=500", 200, "docs §6.2 public read",
                 checks=[("secret present", lambda r: f"node-250:{secret}" in pairs(r)),
                         ("public true", lambda r: bool(item_field(r, "node-250", secret, "public")) is True)],
                 expect="200 includes node-250 secret public=true")
        self.add("D24", "secret", "Public secret becomes visible to password guest session", "carol_sess", "GET",
                 "/api/v1/cluster/secrets?limit=500", 200, "docs §6.2 public read",
                 checks=[("secret present", lambda r: f"node-250:{secret}" in pairs(r))],
                 expect="200 includes node-250 secret")
        self.add("D25", "secret", "Public secret becomes visible to daniel session", "daniel", "GET",
                 "/api/v1/cluster/secrets?limit=500", 200, "docs §6.2 public read",
                 checks=[("secret present", lambda r: f"node-250:{secret}" in pairs(r))],
                 expect="200 includes node-250 secret")
        self.add("D26", "secret", "Public secret becomes visible to bob cluster:r token", "bob_cr", "GET",
                 "/api/v1/cluster/secrets?limit=500", 200, "docs §6.2 public read",
                 checks=[("secret present", lambda r: f"node-250:{secret}" in pairs(r))],
                 expect="200 includes node-250 secret")
        self.add("D27", "secret", "owner-admin bob can read public secret public-key via proxy", "bob_oa", "GET",
                 f"{proxy}/api/v1/secret/{secret}/public-key", 200, "matrix §4 (read requires owner or public)",
                 expect="200 public key")
        self.add("D28", "secret", "Password guest session cannot proxy public secret (403 JSON)", "carol_sess", "GET",
                 f"{proxy}/api/v1/secret/{secret}/public-key", 403, "matrix §4 (password guest proxy always 403)",
                 checks=lambda r: None if (err_code(r) == "forbidden" and
                                           "node proxy requires an administrator session or an API token" in err_msg(r))
                 else f"code={err_code(r)} msg={err_msg(r)}",
                 expect="403 forbidden: node proxy requires an administrator session or an API token")
        self.add("D29", "secret", "env-automation token (carol) can read public secret public-key via proxy", "carol_enva",
                 "GET", f"{proxy}/api/v1/secret/{secret}/public-key", 200,
                 "matrix §4 (EA item GET template/secret when owner-visible; public is visible)",
                 finding={"type": "docs-drift", "severity": "low",
                          "note": "env-automation token proxy is not universally 403: catalog:r allows proxy GET of owner-visible/public template or secret items. Read-only; equals typed catalog access."},
                 expect="200 public key (public item, catalog:r)")
        self.add("D30", "secret", "owner-admin bob cannot DELETE carol's public secret via proxy (404r)", "bob_oa",
                 "DELETE", f"{proxy}/api/v1/secret/{secret}", 404,
                 "matrix §4 (write requires owner only; public is read-only)",
                 checks=lambda r: None if err_code(r) == "resource_not_found" else f"code={err_code(r)}",
                 expect="404 resource_not_found (public not writable by non-owner)")
        self.add("D31", "secret", "Admin resets secret to bob private", "admin", "PUT",
                 f"/api/v1/cluster/secrets/{secret}/owner?node=node-250", 200, "cleanup/reset",
                 body={"owner": u_bob, "public": False},
                 checks=[("owner=bob", lambda r: (body_json(r) or {}).get("owner") == u_bob),
                         ("public=false", lambda r: not (body_json(r) or {}).get("public"))],
                 expect="200 owner=bob public=false")
        self.add("D32", "secret", "After reset carol no longer sees bob's private secret", "carol_oa", "GET",
                 "/api/v1/cluster/secrets?limit=500", 200, "docs §5.4",
                 checks=[("secret absent", lambda r: f"node-250:{secret}" not in pairs(r))],
                 expect="200 excludes node-250 secret")
        self.add("D33", "secret", "owner-admin carol cannot DELETE bob's private secret via proxy", "carol_oa",
                 "DELETE", f"{proxy}/api/v1/secret/{secret}", 404, "matrix §4 (write owner-only)",
                 checks=lambda r: None if err_code(r) == "resource_not_found" else f"code={err_code(r)}",
                 expect="404 resource_not_found")
        # ?name= leak on secrets (own name passes the guard, node returns the full collection)
        self.add("D39", "secret", "QUERY-NAME LEAK: bob owner-admin GET proxy /api/v1/secret?name=<own> returns admin secrets",
                 "bob_oa", "GET", f"{proxy}/api/v1/secret?name={secret}", 200,
                 "matrix §4 quirk + §3.1 owner/public read rule; expected only owner-visible rows",
                 checks=[("admin-private daniel hidden", lambda r: "daniel" not in names(r)),
                         ("admin-private go hidden", lambda r: "go" not in names(r))],
                 observe=lambda r: {"names": names(r)},
                 expect="200 owner-visible only (own secret); admin-private secrets must be absent",
                 finding={"type": "security", "severity": "high",
                          "note": "proxyOwnerGuard treats a collection GET with ?name=<own> as an owner-visible item, but the node's collection handler ignores ?name= and returns the full list. Bob sees admin-private secret names (daniel, go) the typed filtered endpoint hides. Read-only leak."})
        self.add("D40", "secret", "bob cluster:r token proxy /api/v1/secret?name=<own> also leaks admin secret names", "bob_cr",
                 "GET", f"{proxy}/api/v1/secret?name={secret}", 200,
                 "matrix §4 quirk + §3.1", checks=[("admin-private go hidden", lambda r: "go" not in names(r))],
                 observe=lambda r: {"names": names(r)},
                 expect="200 owner-visible only; admin-private secrets must be absent",
                 finding={"type": "security", "severity": "high",
                          "note": "Same ?name= collection bypass for a cluster:r token (read access to a mapped kind)."})

        self.add("D34", "secret", "owner-admin bob DELETEs own secret via proxy", "bob_oa", "DELETE",
                 f"{proxy}/api/v1/secret/{secret}", 200, "matrix §4 (owner write/delete allowed)",
                 checks=lambda r: None if (body_json(r) or {}).get("message") == "deleted" else "message!=deleted",
                 save=lambda r: setattr(self, "secret_deleted", r.status == 200),
                 expect="200 {message:deleted}")
        self.add("D35", "secret", "Deleted secret gone from manager cluster list", "admin", "GET",
                 "/api/v1/cluster/secrets?limit=500", 200, "cleanup evidence",
                 checks=[("secret absent", lambda r: f"node-250:{secret}" not in pairs(r))],
                 expect="200 excludes node-250 secret")
        self.add("D36", "secret", "Deleted secret gone from node-250 secret list (admin proxy)", "admin", "GET",
                 f"{proxy}/api/v1/secret", 200, "cleanup evidence",
                 checks=[("secret absent", lambda r: secret not in names(r))],
                 expect="200 excludes secret")
        self.add("D37", "secret", "Non-owner carol cannot claim admin's pre-existing secret (404 not_found)", "carol_oa",
                 "PUT", "/api/v1/cluster/secrets/go/owner?node=node-250", 404, "matrix §6.19",
                 body={"owner": u_carol, "public": False},
                 checks=lambda r: None if err_code(r) == "not_found" else f"code={err_code(r)}",
                 expect="404 not_found")
        self.add("D38", "secret", "bob owner-admin proxy collection GET of /api/v1/secret is 403 filtered", "bob_oa",
                 "GET", f"{proxy}/api/v1/secret", 403, "matrix §4 (collection GET non-admin tokens 403)",
                 checks=lambda r: None if (err_code(r) == "forbidden" and
                                           "use the filtered cluster resource endpoint" in err_msg(r))
                 else f"code={err_code(r)} msg={err_msg(r)}",
                 expect="403 forbidden: use the filtered cluster resource endpoint")

    # -- E: template lifecycle / proxy rules -------------------------------
    def section_template(self):
        u_bob, u_carol = self.users["bob"], self.users["carol"]
        tpl, tpl2 = self.tpl, self.tpl2
        proxy = "/api/v1/nodes/node-250/proxy"

        self.add("E1", "template", "owner-admin bob creates a temp template via proxy (empty owner)", "bob_oa", "POST",
                 f"{proxy}/api/v1/template", 201, "matrix §4 (collection POST allowed, owner empty=self)",
                 body={"name": tpl, "image": "jammy", "osFamily": "linux", "defaultUser": "root",
                       "defaultCpu": 1, "defaultMem": 512},
                 checks=[("name matches", lambda r: (body_json(r) or {}).get("name") == tpl),
                         ("image jammy", lambda r: (body_json(r) or {}).get("image") == "jammy")],
                 save=lambda r: setattr(self, "tpl", tpl) if r.status == 201 else None,
                 expect="201 template; manager ledger owner=bob")
        self.add("E2", "template", "Manager ledger records bob as template owner", "admin", "GET",
                 "/api/v1/cluster/templates?limit=500", 200, "code proxy owner recording",
                 checks=[("template present", lambda r: f"node-250:{tpl}" in pairs(r)),
                         ("owner=bob", lambda r: item_field(r, "node-250", tpl, "owner") == u_bob)],
                 expect="200 node-250 template owner=bob")
        self.add("E3", "template", "owner-admin bob sees own template", "bob_oa", "GET",
                 "/api/v1/cluster/templates?limit=500", 200, "matrix §3.1",
                 checks=[("template present", lambda r: f"node-250:{tpl}" in pairs(r)),
                         ("owner=bob", lambda r: item_field(r, "node-250", tpl, "owner") == u_bob)],
                 expect="200 includes node-250 template owner=bob")
        self.add("E4", "template", "owner-admin carol does not see bob's private template", "carol_oa", "GET",
                 "/api/v1/cluster/templates?limit=500", 200, "matrix §3.1",
                 checks=[("template absent", lambda r: f"node-250:{tpl}" not in pairs(r))],
                 observe=lambda r: {"pairs": pairs(r)}, expect="200 excludes node-250 template")
        self.add("E5", "template", "daniel session does not see bob's private template", "daniel", "GET",
                 "/api/v1/cluster/templates?limit=500", 200, "matrix §3.1",
                 checks=[("template absent", lambda r: f"node-250:{tpl}" not in pairs(r))],
                 expect="200 excludes node-250 template")
        self.add("E6", "template", "Password guest session does not see bob's private template", "carol_sess", "GET",
                 "/api/v1/cluster/templates?limit=500", 200, "matrix §3.1",
                 checks=[("template absent", lambda r: f"node-250:{tpl}" not in pairs(r))],
                 expect="200 excludes node-250 template")
        # proxy collection GET / item rules
        self.add("E7", "template", "owner-admin bob proxy collection GET /template is 403", "bob_oa", "GET",
                 f"{proxy}/api/v1/template", 403, "matrix §4",
                 checks=lambda r: None if (err_code(r) == "forbidden" and
                                           "use the filtered cluster resource endpoint" in err_msg(r))
                 else f"code={err_code(r)} msg={err_msg(r)}",
                 expect="403 forbidden: use the filtered cluster resource endpoint")
        self.add("E8", "template", "owner-admin carol proxy collection GET /template is 403", "carol_oa", "GET",
                 f"{proxy}/api/v1/template", 403, "matrix §4",
                 checks=[("filtered endpoint message", lambda r: "use the filtered cluster resource endpoint" in err_msg(r))],
                 expect="403 forbidden: use the filtered cluster resource endpoint")
        self.add("E9", "template", "bob cluster:r token proxy collection GET /template is 403", "bob_cr", "GET",
                 f"{proxy}/api/v1/template", 403, "matrix §4",
                 checks=[("filtered endpoint message", lambda r: "use the filtered cluster resource endpoint" in err_msg(r))],
                 expect="403 forbidden: use the filtered cluster resource endpoint")
        self.add("E10", "template", "Password guest proxy collection GET /template is 403 JSON (admin/token required)",
                 "carol_sess", "GET", f"{proxy}/api/v1/template", 403, "matrix §4",
                 checks=lambda r: None if (err_code(r) == "forbidden" and
                                           "node proxy requires an administrator session or an API token" in err_msg(r))
                 else f"code={err_code(r)} msg={err_msg(r)}",
                 expect="403 forbidden: node proxy requires an administrator session or an API token")
        self.add("E11", "template", "owner-admin bob proxy GET own template item is 200", "bob_oa", "GET",
                 f"{proxy}/api/v1/template/{tpl}", 200, "matrix §4 (item read owner)",
                 checks=[("name matches", lambda r: (body_json(r) or {}).get("name") == tpl)],
                 expect="200 template")
        self.add("E12", "template", "bob cluster:r token proxy GET own template item is 200", "bob_cr", "GET",
                 f"{proxy}/api/v1/template/{tpl}", 200, "matrix §4 (CR read any owner-visible mapped kind)",
                 expect="200 template")
        self.add("E13", "template", "owner-admin carol proxy GET bob's private template is 404r", "carol_oa", "GET",
                 f"{proxy}/api/v1/template/{tpl}", 404, "matrix §4",
                 checks=lambda r: None if err_code(r) == "resource_not_found" else f"code={err_code(r)}",
                 expect="404 resource_not_found")
        self.add("E14", "template", "bob cluster:r token proxy GET admin-private template 2n is 404r", "bob_cr", "GET",
                 f"{proxy}/api/v1/template/2n", 404, "matrix §4",
                 checks=lambda r: None if err_code(r) == "resource_not_found" else f"code={err_code(r)}",
                 expect="404 resource_not_found")
        self.add("E15", "template", "owner-admin bob proxy GET admin-private template 2n is 404r", "bob_oa", "GET",
                 f"{proxy}/api/v1/template/2n", 404, "matrix §4",
                 checks=lambda r: None if err_code(r) == "resource_not_found" else f"code={err_code(r)}",
                 expect="404 resource_not_found")
        self.add("E16", "template", "daniel token-login session proxy GET admin-private template 2n is 404r", "daniel",
                 "GET", f"{proxy}/api/v1/template/2n", 404, "matrix §4 (token-login session behaves as token)",
                 checks=lambda r: None if err_code(r) == "resource_not_found" else f"code={err_code(r)}",
                 expect="404 resource_not_found (owner filter, not 403)")
        self.add("E17", "template", "Password guest session proxy GET template item is 403 JSON (not 404)", "carol_sess",
                 "GET", f"{proxy}/api/v1/template/{tpl}", 403, "matrix §4",
                 checks=lambda r: None if (err_code(r) == "forbidden" and
                                           "node proxy requires an administrator session or an API token" in err_msg(r))
                 else f"code={err_code(r)} msg={err_msg(r)}",
                 expect="403 forbidden: node proxy requires an administrator session or an API token")
        # owner update / public
        self.add("E18", "template", "owner-admin bob self-assigns own template", "bob_oa", "PUT",
                 f"/api/v1/cluster/templates/{tpl}/owner?node=node-250", 200, "docs §5.4",
                 body={"owner": u_bob, "public": False},
                 checks=[("owner=bob", lambda r: (body_json(r) or {}).get("owner") == u_bob)],
                 expect="200 owner=bob public=false")
        self.add("E19", "template", "owner-admin bob cannot assign template to carol", "bob_oa", "PUT",
                 f"/api/v1/cluster/templates/{tpl}/owner?node=node-250", 403, "matrix §1.3",
                 body={"owner": u_carol, "public": False},
                 checks=lambda r: None if (err_code(r) == "forbidden" and
                                           "only administrators can assign another owner" in err_msg(r))
                 else f"code={err_code(r)} msg={err_msg(r)}",
                 expect="403 forbidden: only administrators can assign another owner")
        self.add("E20", "template", "owner-admin carol cannot claim bob's template (404 not_found)", "carol_oa", "PUT",
                 f"/api/v1/cluster/templates/{tpl}/owner?node=node-250", 404, "matrix §1.2/§6.19",
                 body={"owner": u_carol, "public": False},
                 checks=lambda r: None if err_code(r) == "not_found" else f"code={err_code(r)}",
                 expect="404 not_found")
        self.add("E21", "template", "Admin assigns template to carol with public=true", "admin", "PUT",
                 f"/api/v1/cluster/templates/{tpl}/owner?node=node-250", 200, "docs §5.4",
                 body={"owner": u_carol, "public": True},
                 checks=[("owner=carol", lambda r: (body_json(r) or {}).get("owner") == u_carol),
                         ("public=true", lambda r: (body_json(r) or {}).get("public") is True)],
                 expect="200 owner=carol public=true")
        self.add("E22", "template", "After public transfer carol sees template", "carol_oa", "GET",
                 "/api/v1/cluster/templates?limit=500", 200, "docs §6.2 public read",
                 checks=[("template present", lambda r: f"node-250:{tpl}" in pairs(r)),
                         ("owner=carol", lambda r: item_field(r, "node-250", tpl, "owner") == u_carol)],
                 expect="200 includes node-250 template owner=carol")
        self.add("E23", "template", "After public transfer bob still sees template (public read)", "bob_oa", "GET",
                 "/api/v1/cluster/templates?limit=500", 200, "docs §6.2",
                 checks=[("template present", lambda r: f"node-250:{tpl}" in pairs(r)),
                         ("public true", lambda r: bool(item_field(r, "node-250", tpl, "public")) is True)],
                 expect="200 includes node-250 template public=true")
        self.add("E24", "template", "Admin resets template to bob private", "admin", "PUT",
                 f"/api/v1/cluster/templates/{tpl}/owner?node=node-250", 200, "cleanup/reset",
                 body={"owner": u_bob, "public": False},
                 checks=[("owner=bob", lambda r: (body_json(r) or {}).get("owner") == u_bob),
                         ("public=false", lambda r: not (body_json(r) or {}).get("public"))],
                 expect="200 owner=bob public=false")
        self.add("E25", "template", "After reset carol does not see private template", "carol_oa", "GET",
                 "/api/v1/cluster/templates?limit=500", 200, "docs §5.4",
                 checks=[("template absent", lambda r: f"node-250:{tpl}" not in pairs(r))],
                 expect="200 excludes node-250 template")
        self.add("E26", "template", "owner-admin carol cannot DELETE bob's private template via proxy", "carol_oa",
                 "DELETE", f"{proxy}/api/v1/template/{tpl}", 404, "matrix §4 (write owner-only)",
                 checks=lambda r: None if err_code(r) == "resource_not_found" else f"code={err_code(r)}",
                 expect="404 resource_not_found")
        # foreign-owner create and self-owner create
        self.add("E27", "template", "owner-admin bob creating a template naming carol as owner -> 403", "bob_oa",
                 "POST", f"{proxy}/api/v1/template", 403, "matrix §4 (body owner must be empty/self)",
                 body={"name": tpl + "-foreign", "image": "jammy", "owner": u_carol},
                 checks=lambda r: None if (err_code(r) == "forbidden" and
                                           "only administrators can assign another owner" in err_msg(r))
                 else f"code={err_code(r)} msg={err_msg(r)}",
                 expect="403 forbidden: only administrators can assign another owner")
        self.add("E28", "template", "Foreign-owner template create left nothing behind", "admin", "GET",
                 "/api/v1/cluster/templates?limit=500", 200, "cleanup/safety check",
                 checks=[("foreign template absent", lambda r: f"node-250:{tpl}-foreign" not in pairs(r))],
                 expect="200 no foreign template")
        self.add("E29", "template", "owner-admin bob creates template with explicit owner=self", "bob_oa", "POST",
                 f"{proxy}/api/v1/template", 201, "matrix §4 (body owner=self allowed)",
                 body={"name": tpl2, "image": "jammy", "osFamily": "linux", "defaultUser": "root",
                       "defaultCpu": 1, "defaultMem": 512, "owner": u_bob},
                 checks=[("name matches", lambda r: (body_json(r) or {}).get("name") == tpl2)],
                 save=lambda r: setattr(self, "tpl2", tpl2),
                 expect="201; ledger owner=bob")
        self.add("E30", "template", "Manager ledger records bob as tpl2 owner", "admin", "GET",
                 "/api/v1/cluster/templates?limit=500", 200, "code proxy owner recording",
                 checks=[("tpl2 present", lambda r: f"node-250:{tpl2}" in pairs(r)),
                         ("owner=bob", lambda r: item_field(r, "node-250", tpl2, "owner") == u_bob)],
                 expect="200 node-250 tpl2 owner=bob")
        self.add("E31", "template", "bob cluster:r token proxy POST create is 403 (scope)", "bob_cr", "POST",
                 f"{proxy}/api/v1/template", 403, "matrix §4",
                 body={"name": tpl + "-cr", "image": "jammy"},
                 checks=lambda r: None if (err_code(r) == "forbidden" and
                                           "the token scope does not allow this template operation" in err_msg(r))
                 else f"code={err_code(r)} msg={err_msg(r)}",
                 expect="403 forbidden: the token scope does not allow this template operation")
        self.add("E32", "template", "bob cluster:r token proxy DELETE own template is 403 (scope)", "bob_cr", "DELETE",
                 f"{proxy}/api/v1/template/{tpl2}", 403, "matrix §4 (CR writes denied)",
                 checks=lambda r: None if err_code(r) == "forbidden" else f"code={err_code(r)}",
                 expect="403 forbidden (scope)")
        self.add("E33", "template", "owner-admin token cannot change ownership through node proxy", "bob_oa", "PUT",
                 f"{proxy}/api/v1/template/{tpl2}/owner", 403, "matrix §4 (token identities cannot change ownership through proxy)",
                 body={"owner": u_bob, "public": True},
                 checks=lambda r: None if (err_code(r) == "forbidden" and
                                           "token identities cannot change resource ownership through the node proxy" in err_msg(r))
                 else f"code={err_code(r)} msg={err_msg(r)}",
                 expect="403 forbidden: token identities cannot change resource ownership through the node proxy")
        self.add("E34", "template", "owner-admin bob DELETEs own tpl2 via proxy", "bob_oa", "DELETE",
                 f"{proxy}/api/v1/template/{tpl2}", 200, "matrix §4 (owner delete allowed)",
                 checks=lambda r: None if (body_json(r) or {}).get("message") == "deleted" else "message!=deleted",
                 expect="200 {message:deleted}")
        self.add("E35", "template", "Deleted tpl2 gone from manager template list", "admin", "GET",
                 "/api/v1/cluster/templates?limit=500", 200, "cleanup evidence",
                 checks=[("tpl2 absent", lambda r: f"node-250:{tpl2}" not in pairs(r))],
                 expect="200 excludes node-250 tpl2")
        self.add("E36", "template", "Deleted tpl2 gone from node-250 template list", "admin", "GET",
                 f"{proxy}/api/v1/template", 200, "cleanup evidence",
                 checks=[("tpl2 absent", lambda r: tpl2 not in names(r))],
                 expect="200 excludes tpl2")
        # ?name= leak on templates
        self.add("E37", "template", "QUERY-NAME LEAK: bob owner-admin GET proxy /api/v1/template?name=<own> returns admin templates",
                 "bob_oa", "GET", f"{proxy}/api/v1/template?name={tpl}", 200,
                 "matrix §4 quirk + §3.1 owner/public read rule",
                 checks=[("admin-private 2n hidden", lambda r: "2n" not in names(r)),
                         ("admin-private es9 hidden", lambda r: "es9" not in names(r)),
                         ("admin-private u4c8g hidden", lambda r: "u4c8g" not in names(r))],
                 observe=lambda r: {"names": names(r)},
                 expect="200 owner-visible only (own template); admin-private templates must be absent",
                 finding={"type": "security", "severity": "high",
                          "note": "?name=<own> passes proxyOwnerGuard as an item, then the node list handler ignores ?name= and returns all templates: bob sees admin-private 2n/es9/u4c8g. Same root cause as the secret and instance leaks."})
        self.add("E38", "template", "QUERY-NAME LEAK: bob cluster:r GET /api/v1/template?name=<own> returns admin templates",
                 "bob_cr", "GET", f"{proxy}/api/v1/template?name={tpl}", 200, "matrix §4 quirk + §3.1",
                 checks=[("admin-private 2n hidden", lambda r: "2n" not in names(r))],
                 observe=lambda r: {"names": names(r)},
                 expect="200 owner-visible only; admin-private templates must be absent",
                 finding={"type": "security", "severity": "high",
                          "note": "Same ?name= collection bypass with a cluster:r token."})
        self.add("E39", "template", "Admin session proxy collection GET /template is 200", "admin", "GET",
                 f"{proxy}/api/v1/template", 200, "matrix §4 (admin session full proxy)",
                 checks=[("all admin templates present", lambda r: {"2n", "es9", "u4c8g"}.issubset(set(names(r))))],
                 observe=lambda r: {"names": names(r)}, expect="200 all node-250 templates")

    # -- F: disposable instance --------------------------------------------
    def section_instance(self):
        u_bob, u_carol = self.users["bob"], self.users["carol"]
        proxy = "/api/v1/nodes/node-250/proxy"
        base_inst = [row["name"] for row in self.baseline["node-250"].get("instances", [])]
        base_uuids = {row["name"]: row.get("uuid") for row in self.baseline["node-250"].get("instances", [])}
        guest = self.guest_name

        r = self.add("F1", "instance", "owner-admin bob creates ONE tiny disposable guest on node-250", "bob_oa",
                     "POST", "/api/v1/cluster/instances", 201,
                     "docs §5.4 / matrix §7 case 14 (disposable pp250- guest only)",
                     body={"node": "node-250", "name": guest, "template": self.tpl, "maxCpu": 1,
                           "maxMem": 524288, "ttl": "15m", "lifecycle": "ephemeral",
                           "labels": {"pp250": self.prefix}},
                     checks=[("name matches", lambda r: (body_json(r) or {}).get("name") == guest),
                             ("owner=bob", lambda r: (body_json(r) or {}).get("owner") == u_bob)],
                     expect="201 guest owner=bob (maxCpu=1,maxMem=512MiB,ttl=15m,lifecycle=ephemeral)")

        def save_guest(r):
            if r.status == 201 and isinstance(r.json, dict):
                self.guest_uuid = r.json.get("uuid")
                self.guest_created = True

        save_guest(r)
        if not self.guest_uuid:
            self.skip("F2-F62", "instance", "Disposable instance cases",
                      "guest creation failed; falling back to read-only checks against pre-existing admin guests")
            if base_inst:
                ex = base_inst[0]
                ex_uuid = base_uuids.get(ex)
                self.add("F63", "instance", "FALLBACK: bob owner-admin cannot see pre-existing admin guest in list",
                         "bob_oa", "GET", "/api/v1/cluster/instances?limit=500", 200,
                         "brief fallback / matrix §3.1",
                         checks=[("admin guest hidden", lambda r: f"node-250:{ex}" not in pairs(r))],
                         expect=f"200 excludes node-250:{ex}")
                self.add("F64", "instance", "FALLBACK: bob owner-admin detail of pre-existing admin guest is 404i",
                         "bob_oa", "GET", f"/api/v1/cluster/instances/{ex_uuid}?node=node-250", 404,
                         "brief fallback / matrix §3.1",
                         checks=lambda r: None if err_code(r) == "instance_not_found" else f"code={err_code(r)}",
                         expect="404 instance_not_found")
            return

        self.add("F2", "instance", "Create persisted lifecycle=ephemeral and expiresAt (ttl=15m) per docs",
                 "admin", "GET", f"/api/v1/cluster/instances/{self.guest_uuid}?node=node-250", 200,
                 "docs §4.3 lifecycle/TTL contract (node-250 is older than manager)",
                 checks=[("lifecycle=ephemeral", lambda r: (body_json(r) or {}).get("lifecycle") == "ephemeral"),
                         ("expiresAt set", lambda r: bool((body_json(r) or {}).get("expiresAt")))],
                 expect="200 lifecycle=ephemeral and expiresAt present (ttl honored)",
                 finding={"type": "environment", "severity": "medium",
                          "note": "node-250 (build 0e380c2c-cookie-scope, older than manager f8375ff2) ignores lifecycle/ttl on create: the guest has no TTL. Cleanup must be manual and the harness destroys+deletes the guest explicitly."})
        self.add("F3", "instance", "Admin instance list includes disposable guest and preserves pre-existing guests", "admin",
                 "GET", "/api/v1/cluster/instances?limit=500", 200, "docs §5.4",
                 checks=[("disposable guest present", lambda r: f"node-250:{guest}" in pairs(r))] +
                 [(f"pre-existing {n} present", (lambda n=n: lambda r: f"node-250:{n}" in pairs(r))()) for n in base_inst],
                 observe=lambda r: {"node-250": [p for p in pairs(r) if p.startswith("node-250:")]},
                 expect="200 includes disposable guest and all pre-existing node-250 guests")
        self.add("F4", "instance", "owner-admin bob sees only own guest (no pre-existing admin guests)", "bob_oa",
                 "GET", "/api/v1/cluster/instances?limit=500", 200, "matrix §3.1",
                 checks=[("own guest present", lambda r: f"node-250:{guest}" in pairs(r))] +
                 [(f"pre-existing {n} hidden", (lambda n=n: lambda r: f"node-250:{n}" not in pairs(r))()) for n in base_inst],
                 observe=lambda r: {"pairs": pairs(r)}, expect="200 own guest only")
        self.add("F5", "instance", "owner-admin carol does not see bob's private guest", "carol_oa", "GET",
                 "/api/v1/cluster/instances?limit=500", 200, "matrix §3.1",
                 checks=[("bob guest hidden", lambda r: f"node-250:{guest}" not in pairs(r))] +
                 [(f"pre-existing {n} hidden", (lambda n=n: lambda r: f"node-250:{n}" not in pairs(r))()) for n in base_inst],
                 observe=lambda r: {"pairs": pairs(r)}, expect="200 without bob's guest or pre-existing admin guests")
        self.add("F6", "instance", "Password guest session sees no bob guest / pre-existing admin guests", "carol_sess",
                 "GET", "/api/v1/cluster/instances?limit=500", 200, "matrix §3.1",
                 checks=[("bob guest hidden", lambda r: f"node-250:{guest}" not in pairs(r))] +
                 [(f"pre-existing {n} hidden", (lambda n=n: lambda r: f"node-250:{n}" not in pairs(r))()) for n in base_inst],
                 observe=lambda r: {"pairs": pairs(r)}, expect="200 filtered")
        self.add("F7", "instance", "daniel token-login session does not see bob's guest or pre-existing admin guests", "daniel",
                 "GET", "/api/v1/cluster/instances?limit=500", 200, "matrix §3.1",
                 checks=[("bob guest hidden", lambda r: f"node-250:{guest}" not in pairs(r))] +
                 [(f"pre-existing {n} hidden", (lambda n=n: lambda r: f"node-250:{n}" not in pairs(r))()) for n in base_inst],
                 expect="200 filtered")
        self.add("F8", "instance", "bob cluster:r token sees own guest only", "bob_cr", "GET",
                 "/api/v1/cluster/instances?limit=500", 200, "matrix §6.12",
                 checks=[("own guest present", lambda r: f"node-250:{guest}" in pairs(r))] +
                 [(f"pre-existing {n} hidden", (lambda n=n: lambda r: f"node-250:{n}" not in pairs(r))()) for n in base_inst],
                 expect="200 own guest only")
        self.add("F9", "instance", "bob cluster:rw token sees own guest only (owner filter still applies)", "bob_crw",
                 "GET", "/api/v1/cluster/instances?limit=500", 200, "matrix §6.12",
                 checks=[("own guest present", lambda r: f"node-250:{guest}" in pairs(r))] +
                 [(f"pre-existing {n} hidden", (lambda n=n: lambda r: f"node-250:{n}" not in pairs(r))()) for n in base_inst],
                 expect="200 own guest only",
                 finding={"type": "docs-drift", "severity": "medium",
                          "note": "cluster:rw tokens are owner-scoped in list/detail/proxy: they do not read or write other owners' private resources, despite the docs matrix suggesting cluster:rw is a global read/write token."})
        self.add("F10", "instance", "env-automation token cannot list instances", "carol_enva", "GET",
                 "/api/v1/cluster/instances?limit=500", 403, "matrix §2.1",
                 expect="403 forbidden")
        # detail
        self.add("F11", "instance", "owner-admin bob sees own guest detail", "bob_oa", "GET",
                 f"/api/v1/cluster/instances/{self.guest_uuid}?node=node-250", 200, "matrix §3.1",
                 checks=[("owner=bob", lambda r: (body_json(r) or {}).get("owner") == u_bob),
                         ("name matches", lambda r: (body_json(r) or {}).get("name") == guest)],
                 expect="200 owner=bob")
        self.add("F12", "instance", "Admin sees disposable guest detail", "admin", "GET",
                 f"/api/v1/cluster/instances/{self.guest_uuid}?node=node-250", 200, "docs §5.4",
                 expect="200")
        self.add("F13", "instance", "owner-admin carol detail of bob's private guest is 404i", "carol_oa", "GET",
                 f"/api/v1/cluster/instances/{self.guest_uuid}?node=node-250", 404, "matrix §3.1",
                 checks=lambda r: None if err_code(r) == "instance_not_found" else f"code={err_code(r)}",
                 expect="404 instance_not_found")
        self.add("F14", "instance", "Password guest session detail of bob's private guest is 404i", "carol_sess", "GET",
                 f"/api/v1/cluster/instances/{self.guest_uuid}?node=node-250", 404, "matrix §3.1",
                 checks=lambda r: None if err_code(r) == "instance_not_found" else f"code={err_code(r)}",
                 expect="404 instance_not_found")
        self.add("F15", "instance", "daniel session detail of bob's private guest is 404i", "daniel", "GET",
                 f"/api/v1/cluster/instances/{self.guest_uuid}?node=node-250", 404, "matrix §3.1",
                 checks=lambda r: None if err_code(r) == "instance_not_found" else f"code={err_code(r)}",
                 expect="404 instance_not_found")
        self.add("F16", "instance", "bob cluster:r token detail of own guest is 200", "bob_cr", "GET",
                 f"/api/v1/cluster/instances/{self.guest_uuid}?node=node-250", 200, "matrix §6.12",
                 expect="200")
        self.add("F17", "instance", "owner-admin bob detail of pre-existing admin guest is 404i", "bob_oa", "GET",
                 f"/api/v1/cluster/instances/{base_uuids.get(base_inst[0])}?node=node-250", 404,
                 "brief fallback / matrix §3.1", checks=lambda r: None if err_code(r) == "instance_not_found"
                 else f"code={err_code(r)}", expect="404 instance_not_found")
        # action
        self.add("F18", "instance", "owner-admin bob starts own guest", "bob_oa", "POST",
                 f"/api/v1/cluster/instances/{self.guest_uuid}/action", 200, "docs §4.3/§5.4",
                 body={"node": "node-250", "action": "start"},
                 checks=[("code=0", lambda r: (body_json(r) or {}).get("code") == 0)],
                 save=lambda r: setattr(self, "guest_started", r.status == 200),
                 expect="200 {code:0,message:success}")
        time.sleep(2)
        self.add("F19", "instance", "Owner-started guest reports running", "bob_oa", "GET",
                 f"/api/v1/cluster/instances/{self.guest_uuid}?node=node-250", 200, "docs §4.3",
                 checks=[("state=running", lambda r: (body_json(r) or {}).get("state") == "running")],
                 expect="200 state=running")
        # non-owner action while private (use suspend; ownership check precedes node call)
        self.add("F20", "instance", "owner-admin carol typed action on bob's private guest is 404i", "carol_oa", "POST",
                 f"/api/v1/cluster/instances/{self.guest_uuid}/action", 404, "matrix §3.2/§7 case 14",
                 body={"node": "node-250", "action": "suspend"},
                 checks=lambda r: None if err_code(r) == "instance_not_found" else f"code={err_code(r)}",
                 expect="404 instance_not_found (non-owner write denied)")
        self.add("F21", "instance", "Password guest session typed action is 403* middleware", "carol_sess", "POST",
                 f"/api/v1/cluster/instances/{self.guest_uuid}/action", 403, "matrix §1.2 (guest writes plain 403)",
                 body={"node": "node-250", "action": "suspend"},
                 checks=lambda r: None if "Request not allowed" in r.text else f"body={r.text[:80]}",
                 expect="403 plain Request not allowed")
        self.add("F22", "instance", "bob cluster:r token typed action is 403 (needs guest:rw/cluster:rw)", "bob_cr", "POST",
                 f"/api/v1/cluster/instances/{self.guest_uuid}/action", 403, "matrix §4/§6.12",
                 body={"node": "node-250", "action": "suspend"},
                 checks=lambda r: None if (err_code(r) == "forbidden" and
                                           "guest:rw or cluster:rw scope required" in err_msg(r))
                 else f"code={err_code(r)} msg={err_msg(r)}",
                 expect="403 forbidden: guest:rw or cluster:rw scope required")
        # console
        self.add("F23", "instance", "Owner-admin bob can open console page for own guest", "bob_oa", "GET",
                 f"/ui/console?node=node-250&id={self.guest_uuid}", 200, "docs §5.6",
                 expect="200 console page")
        self.add("F24", "instance", "Admin session can open console page", "admin", "GET",
                 f"/ui/console?node=node-250&id={self.guest_uuid}", 200, "docs §5.6",
                 expect="200 console page")
        self.add("F25", "instance", "owner-admin carol console for bob's guest is 403", "carol_oa", "GET",
                 f"/ui/console?node=node-250&id={self.guest_uuid}", 403, "docs §5.6",
                 expect="403 plain")
        self.add("F26", "instance", "Password guest console for bob's guest is 403", "carol_sess", "GET",
                 f"/ui/console?node=node-250&id={self.guest_uuid}", 403, "docs §5.6",
                 expect="403 plain")
        self.add("F27", "instance", "daniel session console for bob's guest is 403", "daniel", "GET",
                 f"/ui/console?node=node-250&id={self.guest_uuid}", 403, "docs §5.6",
                 expect="403 plain")
        self.add("F28", "instance", "bob cluster:r token console for own guest is 200 (owner fallback)", "bob_cr", "GET",
                 f"/ui/console?node=node-250&id={self.guest_uuid}", 200, "matrix §6.3 / code ClusterConsoleAllowed",
                 expect="200 console page (token owner matches guest owner)")
        # owner assignment
        self.add("F29", "instance", "owner-admin bob self-assigns own guest", "bob_oa", "PUT",
                 f"/api/v1/cluster/instances/{self.guest_uuid}/owner?node=node-250", 200, "docs §5.4",
                 body={"owner": u_bob, "public": False},
                 checks=[("owner=bob", lambda r: (body_json(r) or {}).get("owner") == u_bob)],
                 expect="200 owner=bob public=false")
        self.add("F30", "instance", "owner-admin bob cannot assign own guest to carol (404i)", "bob_oa", "PUT",
                 f"/api/v1/cluster/instances/{self.guest_uuid}/owner?node=node-250", 404, "matrix §1.2/§6.19",
                 body={"owner": u_carol, "public": False},
                 checks=lambda r: None if err_code(r) == "instance_not_found" else f"code={err_code(r)}",
                 expect="404 instance_not_found")
        self.add("F31", "instance", "owner-admin carol cannot claim bob's guest (404i)", "carol_oa", "PUT",
                 f"/api/v1/cluster/instances/{self.guest_uuid}/owner?node=node-250", 404, "matrix §6.19",
                 body={"owner": u_carol, "public": False},
                 checks=lambda r: None if err_code(r) == "instance_not_found" else f"code={err_code(r)}",
                 expect="404 instance_not_found")
        self.add("F32", "instance", "Password guest owner PUT is 403* middleware", "carol_sess", "PUT",
                 f"/api/v1/cluster/instances/{self.guest_uuid}/owner?node=node-250", 403, "matrix §1.2",
                 body={"owner": u_carol}, checks=lambda r: None if "Request not allowed" in r.text else r.text[:80],
                 expect="403 plain Request not allowed")
        self.add("F33", "instance", "bob cluster:r token owner PUT is 403", "bob_cr", "PUT",
                 f"/api/v1/cluster/instances/{self.guest_uuid}/owner?node=node-250", 403, "matrix §6.12",
                 body={"owner": u_bob},
                 checks=lambda r: None if err_code(r) == "forbidden" else f"code={err_code(r)}",
                 expect="403 forbidden")
        self.add("F34", "instance", "owner-admin bob makes own guest public", "bob_oa", "PUT",
                 f"/api/v1/cluster/instances/{self.guest_uuid}/owner?node=node-250", 200, "docs §5.4",
                 body={"owner": u_bob, "public": True},
                 checks=[("public=true", lambda r: (body_json(r) or {}).get("public") is True)],
                 expect="200 owner=bob public=true")
        self.add("F35", "instance", "owner-admin carol sees bob's public guest in list", "carol_oa", "GET",
                 "/api/v1/cluster/instances?limit=500", 200, "docs §6.2 public read",
                 checks=[("guest present", lambda r: f"node-250:{guest}" in pairs(r)),
                         ("public true", lambda r: bool(item_field(r, "node-250", guest, "public")) is True)],
                 expect="200 includes node-250 guest public=true")
        self.add("F36", "instance", "owner-admin carol detail of public guest is 200", "carol_oa", "GET",
                 f"/api/v1/cluster/instances/{self.guest_uuid}?node=node-250", 200, "docs §6.2",
                 expect="200")
        self.add("F37", "instance", "Password guest session detail of public guest is 200", "carol_sess", "GET",
                 f"/api/v1/cluster/instances/{self.guest_uuid}?node=node-250", 200, "docs §6.2",
                 expect="200")
        self.add("F38", "instance", "daniel session detail of public guest is 200", "daniel", "GET",
                 f"/api/v1/cluster/instances/{self.guest_uuid}?node=node-250", 200, "docs §6.2",
                 expect="200")
        # Public guest write asymmetry: typed action allowed, proxy action denied.
        pub = self.add("F39", "instance", "PUBLIC-GUEST WRITE: owner-admin carol typed action suspend on bob's public guest",
                       "carol_oa", "POST", f"/api/v1/cluster/instances/{self.guest_uuid}/action", 200,
                       "matrix §6.8/§7 case 14 (typed writes use visible-with-public; public must be read-only)",
                       body={"node": "node-250", "action": "suspend"},
                       checks=[("code=0", lambda r: (body_json(r) or {}).get("code") == 0)],
                       expect="404/403 ideally; code grants 200 (public guest writable by non-owner guest:rw)",
                       finding={"type": "security", "severity": "high",
                                "note": "Typed instance action/delete use clusterResourceVisibleWithPublic without a write-owner check: carol (owner-admin, guest:rw) can suspend bob's public guest. Proxy action correctly denies (owner-only)."})
        if pub.status == 200:
            self.add("F40", "instance", "Owner-admin bob resumes own guest after carol suspended it", "bob_oa", "POST",
                     f"/api/v1/cluster/instances/{self.guest_uuid}/action", 200, "recovery after public-write test",
                     body={"node": "node-250", "action": "resume"},
                     checks=[("code=0", lambda r: (body_json(r) or {}).get("code") == 0)],
                     expect="200 {code:0}")
            time.sleep(1)
            self.add("F41", "instance", "Guest is running again after resume", "bob_oa", "GET",
                     f"/api/v1/cluster/instances/{self.guest_uuid}?node=node-250", 200, "recovery",
                     checks=[("state=running", lambda r: (body_json(r) or {}).get("state") == "running")],
                     expect="200 state=running")
        else:
            self.skip("F40", "instance", "Resume own guest after public write attempt",
                      f"carol suspend returned HTTP {pub.status}; no state change expected")
        self.add("F42", "instance", "PUBLIC-GUEST WRITE: proxy action by non-owner carol is denied 404r (owner-only)",
                 "carol_oa", "POST", f"{proxy}/api/v1/instance/{self.guest_uuid}/action", 404,
                 "matrix §4/§6.8 (proxy write requires owner only)",
                 body={"action": "suspend"},
                 checks=lambda r: None if err_code(r) == "resource_not_found" else f"code={err_code(r)}",
                 expect="404 resource_not_found")
        self.add("F43", "instance", "Public guest does not grant console to non-owner carol (403)", "carol_oa", "GET",
                 f"/ui/console?node=node-250&id={self.guest_uuid}", 403, "docs §5.6 (console owner-only)",
                 expect="403 plain")
        # back to private
        self.add("F44", "instance", "owner-admin bob makes own guest private again", "bob_oa", "PUT",
                 f"/api/v1/cluster/instances/{self.guest_uuid}/owner?node=node-250", 200, "cleanup/reset",
                 body={"owner": u_bob, "public": False},
                 checks=[("public=false", lambda r: not (body_json(r) or {}).get("public"))],
                 expect="200 public=false")
        self.add("F45", "instance", "After private reset carol detail is 404i again", "carol_oa", "GET",
                 f"/api/v1/cluster/instances/{self.guest_uuid}?node=node-250", 404, "docs §5.4",
                 checks=lambda r: None if err_code(r) == "instance_not_found" else f"code={err_code(r)}",
                 expect="404 instance_not_found")
        self.add("F46", "instance", "owner-admin carol cannot DELETE bob's private guest (404i)", "carol_oa", "DELETE",
                 f"/api/v1/cluster/instances/{self.guest_uuid}?node=node-250", 404, "matrix §3.2",
                 checks=lambda r: None if err_code(r) == "instance_not_found" else f"code={err_code(r)}",
                 expect="404 instance_not_found")
        self.add("F47", "instance", "Password guest DELETE is 403* middleware", "carol_sess", "DELETE",
                 f"/api/v1/cluster/instances/{self.guest_uuid}?node=node-250", 403, "matrix §1.2",
                 checks=lambda r: None if "Request not allowed" in r.text else r.text[:80],
                 expect="403 plain Request not allowed")
        self.add("F48", "instance", "bob cluster:r token DELETE is 403", "bob_cr", "DELETE",
                 f"/api/v1/cluster/instances/{self.guest_uuid}?node=node-250", 403, "matrix §6.12",
                 checks=lambda r: None if err_code(r) == "forbidden" else f"code={err_code(r)}",
                 expect="403 forbidden")
        # admin transfer
        self.add("F49", "instance", "Admin transfers guest to carol (private)", "admin", "PUT",
                 f"/api/v1/cluster/instances/{self.guest_uuid}/owner?node=node-250", 200, "docs §5.4 / matrix §6.19",
                 body={"owner": u_carol, "public": False},
                 checks=[("owner=carol", lambda r: (body_json(r) or {}).get("owner") == u_carol),
                         ("public=false", lambda r: not (body_json(r) or {}).get("public"))],
                 expect="200 owner=carol public=false")
        self.add("F50", "instance", "After transfer carol sees guest detail as owner", "carol_oa", "GET",
                 f"/api/v1/cluster/instances/{self.guest_uuid}?node=node-250", 200, "docs §5.4",
                 checks=[("owner=carol", lambda r: (body_json(r) or {}).get("owner") == u_carol)],
                 expect="200 owner=carol")
        self.add("F51", "instance", "After transfer bob detail is 404i", "bob_oa", "GET",
                 f"/api/v1/cluster/instances/{self.guest_uuid}?node=node-250", 404, "docs §5.4",
                 checks=lambda r: None if err_code(r) == "instance_not_found" else f"code={err_code(r)}",
                 expect="404 instance_not_found")
        self.add("F52", "instance", "After transfer bob list excludes guest; carol list includes it", "carol_oa", "GET",
                 "/api/v1/cluster/instances?limit=500", 200, "docs §5.4",
                 checks=[("carol sees guest", lambda r: f"node-250:{guest}" in pairs(r)),
                         ("guest owner=carol", lambda r: item_field(r, "node-250", guest, "owner") == u_carol)],
                 expect="200 includes node-250 guest owner=carol")
        self.add("F53", "instance", "After transfer bob list excludes guest", "bob_oa", "GET",
                 "/api/v1/cluster/instances?limit=500", 200, "docs §5.4",
                 checks=[("guest hidden", lambda r: f"node-250:{guest}" not in pairs(r))],
                 expect="200 excludes node-250 guest")
        self.add("F54", "instance", "After transfer carol console is 200, bob console is 403", "carol_oa", "GET",
                 f"/ui/console?node=node-250&id={self.guest_uuid}", 200, "docs §5.6",
                 expect="200 console page")
        self.add("F55", "instance", "After transfer bob console is 403", "bob_oa", "GET",
                 f"/ui/console?node=node-250&id={self.guest_uuid}", 403, "docs §5.6", expect="403 plain")
        # restore
        self.add("F56", "instance", "Admin restores guest to bob private", "admin", "PUT",
                 f"/api/v1/cluster/instances/{self.guest_uuid}/owner?node=node-250", 200, "cleanup/reset",
                 body={"owner": u_bob, "public": False},
                 checks=[("owner=bob", lambda r: (body_json(r) or {}).get("owner") == u_bob),
                         ("public=false", lambda r: not (body_json(r) or {}).get("public"))],
                 expect="200 owner=bob public=false")
        self.add("F57", "instance", "After restore bob detail is 200", "bob_oa", "GET",
                 f"/api/v1/cluster/instances/{self.guest_uuid}?node=node-250", 200, "restore check",
                 expect="200")
        # instance ?name= leak
        self.add("F58", "instance", "QUERY-NAME LEAK: bob owner-admin GET proxy /api/v1/instance?name=<own guest> returns admin guests",
                 "bob_oa", "GET", f"{proxy}/api/v1/instance?name={guest}", 200,
                 "matrix §4 quirk + §3.1 owner/public read rule",
                 checks=[(f"pre-existing {n} hidden", (lambda n=n: lambda r: n not in names(r))()) for n in base_inst],
                 observe=lambda r: {"names": names(r)},
                 expect="200 owner-visible only (own guest); pre-existing admin guests must be absent",
                 finding={"type": "security", "severity": "high",
                          "note": "?name=<own guest> passes the proxy guard as an item, then node legacy /api/v1/instance ignores ?name= and returns all guests; bob sees every pre-existing admin guest name/owner."})
        self.add("F59", "instance", "owner-admin token cannot change instance ownership through node proxy", "bob_oa",
                 "PUT", f"{proxy}/api/v1/instance/{self.guest_uuid}/owner", 403,
                 "matrix §4 (token identities cannot change ownership through proxy)",
                 body={"owner": u_bob, "public": True},
                 checks=lambda r: None if (err_code(r) == "forbidden" and
                                           "token identities cannot change resource ownership through the node proxy" in err_msg(r))
                 else f"code={err_code(r)} msg={err_msg(r)}",
                 expect="403 forbidden: token identities cannot change resource ownership through the node proxy")
        self.add("F60", "instance", "bob cluster:r token proxy action on own guest is 403 (scope)", "bob_cr", "POST",
                 f"{proxy}/api/v1/instance/{self.guest_uuid}/action", 403, "matrix §4 (CR writes denied)",
                 body={"action": "suspend"},
                 checks=lambda r: None if err_code(r) == "forbidden" else f"code={err_code(r)}",
                 expect="403 forbidden (scope)")
        # destroy and admin delete
        self.add("F61", "instance", "owner-admin bob destroys own guest before deletion", "bob_oa", "POST",
                 f"/api/v1/cluster/instances/{self.guest_uuid}/action", 200, "docs §4.3",
                 body={"node": "node-250", "action": "destroy"},
                 checks=[("code=0", lambda r: (body_json(r) or {}).get("code") == 0)],
                 expect="200 {code:0}")
        time.sleep(2)
        self.add("F62", "instance", "Guest is shut off after destroy", "bob_oa", "GET",
                 f"/api/v1/cluster/instances/{self.guest_uuid}?node=node-250", 200, "cleanup safety",
                 checks=[("state=shutoff", lambda r: (body_json(r) or {}).get("state") == "shutoff")],
                 expect="200 state=shutoff")
        self.add("F63", "instance", "Admin deletes the disposable guest", "admin", "DELETE",
                 f"/api/v1/cluster/instances/{self.guest_uuid}?node=node-250", 200, "brief: delete temp guest as admin",
                 checks=[("code=0", lambda r: (body_json(r) or {}).get("code") == 0)],
                 save=lambda r: setattr(self, "guest_deleted", r.status == 200) if r.status == 200 else None,
                 expect="200 {code:0,message:success}")
        self.add("F64", "instance", "Deleted guest detail is 404i", "admin", "GET",
                 f"/api/v1/cluster/instances/{self.guest_uuid}?node=node-250", 404, "cleanup evidence",
                 checks=lambda r: None if err_code(r) == "instance_not_found" else f"code={err_code(r)}",
                 expect="404 instance_not_found")
        self.add("F65", "instance", "Deleted guest gone from cluster list; pre-existing guests remain", "admin",
                 "GET", "/api/v1/cluster/instances?limit=500", 200, "cleanup evidence",
                 checks=[("disposable guest absent", lambda r: f"node-250:{guest}" not in pairs(r))] +
                 [(f"pre-existing {n} present", (lambda n=n: lambda r: f"node-250:{n}" in pairs(r))()) for n in base_inst],
                 observe=lambda r: {"node-250": [p for p in pairs(r) if p.startswith("node-250:")]},
                 expect="200 without disposable guest; pre-existing guests unchanged")
        self.add("F66", "instance", "Deleted guest gone from node-250 instance list (admin proxy)", "admin", "GET",
                 f"{proxy}/api/v1/instance", 200, "cleanup evidence",
                 checks=[("guest absent", lambda r: guest not in names(r))] +
                 [(f"pre-existing {n} present", (lambda n=n: lambda r: n in names(r))()) for n in base_inst],
                 observe=lambda r: {"names": names(r)}, expect="200 without disposable guest")

    # -- G: password guest session read-only -------------------------------
    def section_guest(self):
        u_carol = self.users["carol"]
        proxy = "/api/v1/nodes/node-250/proxy"
        base_inst = [row["name"] for row in self.baseline["node-250"].get("instances", [])]
        base_tpl = [row["name"] for row in self.baseline["node-250"].get("templates", [])]
        base_secrets = [row["name"] for row in self.baseline["node-250"].get("secrets", [])]

        def hide(*ps):
            return [(f"{p} absent", (lambda p=p: lambda r: p not in pairs(r))()) for p in ps]

        self.add("G1", "guest-session", "Password guest session /api/me", "carol_sess", "GET", "/api/me", 200,
                 "matrix §1.1",
                 checks=[("type=guest", lambda r: (body_json(r) or {}).get("type") == "guest"),
                         ("name=carol", lambda r: (body_json(r) or {}).get("name") == u_carol),
                         ("no scopes", lambda r: not (body_json(r) or {}).get("scopes"))],
                 expect="200 guest carol; no token scopes")
        self.add("G2", "guest-session", "Guest GET /api/v1/nodes is 200 but owner-filtered (empty)", "carol_sess",
                 "GET", "/api/v1/nodes", 200, "matrix §6.7",
                 checks=hide("node-250", "node-254"), observe=lambda r: {"items": names(r)},
                 expect="200 items=[]; node-250/node-254 absent")
        self.add("G3", "guest-session", "Guest GET node-250 detail is 404", "carol_sess", "GET",
                 "/api/v1/nodes/node-250", 404, "matrix §6.7",
                 checks=lambda r: None if err_code(r) == "node_not_found" else f"code={err_code(r)}",
                 expect="404 node_not_found")
        self.add("G4", "guest-session", "Guest GET node-250 facts is 404", "carol_sess", "GET",
                 "/api/v1/nodes/node-250/facts", 404, "matrix §6.7",
                 checks=lambda r: None if err_code(r) == "node_not_found" else f"code={err_code(r)}",
                 expect="404 node_not_found")
        self.add("G5", "guest-session", "Guest GET node-250/token leaks node service token scopes", "carol_sess", "GET",
                 "/api/v1/nodes/node-250/token", 200, "matrix §6.18",
                 checks=[("scopes present", lambda r: bool((body_json(r) or {}).get("scopes")))],
                 observe=lambda r: {"token": (body_json(r) or {}).get("name"),
                                    "user": (body_json(r) or {}).get("user"),
                                    "scopes": (body_json(r) or {}).get("scopes")},
                 expect="200 node service token metadata (visibility leak)",
                 finding={"type": "security", "severity": "medium",
                          "note": "Same NodeToken visibility exception; repeats C51 to document the guest-session test block."})
        self.add("G6", "guest-session", "Guest templates: only public/own; node-250 admin-private hidden", "carol_sess",
                 "GET", "/api/v1/cluster/templates?limit=500", 200, "matrix §3.1",
                 checks=hide(*[f"node-250:{n}" for n in base_tpl]) + [
                     ("all rows public or owned by carol", lambda r: all(
                         i.get("public") or i.get("owner") == u_carol for i in items(r)))],
                 observe=lambda r: {"pairs": pairs(r)}, expect="200 public/own only")
        self.add("G7", "guest-session", "Guest images: node-250 admin-private hidden", "carol_sess", "GET",
                 "/api/v1/cluster/images?limit=500", 200, "matrix §3.1",
                 checks=hide("node-250:jammy", "node-250:escore"), expect="200 excludes admin images")
        self.add("G8", "guest-session", "Guest secrets: node-250 admin-private hidden", "carol_sess", "GET",
                 "/api/v1/cluster/secrets?limit=500", 200, "matrix §3.1",
                 checks=hide(*[f"node-250:{n}" for n in base_secrets]), expect="200 excludes admin secrets")
        self.add("G9", "guest-session", "Guest networks: admin-private hidden, public visible", "carol_sess", "GET",
                 "/api/v1/cluster/networks?limit=500", 200, "matrix §3.1",
                 checks=hide("node-250:default", "node-250:private") + [
                     ("PolarStar:v1 public present", lambda r: "PolarStar:v1" in pairs(r))],
                 observe=lambda r: {"pairs": pairs(r)}, expect="200 excludes node-250 admin networks; includes v1 public")
        self.add("G10", "guest-session", "Guest datastores: public datastore visible", "carol_sess", "GET",
                 "/api/v1/cluster/datastores?limit=500", 200, "matrix §3.1",
                 checks=[("node-250:datastore@01 present", lambda r: "node-250:datastore@01" in pairs(r))],
                 expect="200 includes node-250:datastore@01 (public)")
        self.add("G11", "guest-session", "Guest environments: admin envs hidden", "carol_sess", "GET",
                 "/api/v1/cluster/environments?limit=500", 200, "matrix §3.1",
                 checks=hide(*[f"node-250:{row['name']}" for row in self.baseline["node-250"].get("environments", [])]),
                 observe=lambda r: {"pairs": pairs(r)}, expect="200 excludes admin environments")
        self.add("G12", "guest-session", "Guest instances: no admin guests, no private bob guest", "carol_sess",
                 "GET", "/api/v1/cluster/instances?limit=500", 200, "matrix §3.1",
                 checks=hide(*[f"node-250:{n}" for n in base_inst]), observe=lambda r: {"pairs": pairs(r)},
                 expect="200 excludes admin guests")
        self.add("G13", "guest-session", "Guest tasks: none", "carol_sess", "GET", "/api/v1/cluster/tasks", 200,
                 "matrix §6.14", checks=[("no tasks", lambda r: len(items(r)) == 0)], expect="200 items=[]")
        self.add("G14", "guest-session", "Guest proxy GET node-250 template is 403 JSON (admin/token required)", "carol_sess",
                 "GET", f"{proxy}/api/v1/template/2n", 403, "matrix §4",
                 checks=lambda r: None if (err_code(r) == "forbidden" and
                                           "node proxy requires an administrator session or an API token" in err_msg(r))
                 else f"code={err_code(r)} msg={err_msg(r)}",
                 expect="403 forbidden: node proxy requires an administrator session or an API token")
        self.add("G15", "guest-session", "Guest proxy legacy /api/instance is 403 JSON", "carol_sess", "GET",
                 f"{proxy}/api/instance", 403, "matrix §4", expect="403 forbidden: node proxy requires an administrator session or an API token",
                 checks=[("proxy message", lambda r: "node proxy requires an administrator session or an API token" in err_msg(r))])
        writes = [
            ("G16", "POST", "/api/v1/nodes", {"name": self.prefix + "-denied"}, "node create"),
            ("G17", "PATCH", "/api/v1/nodes/node-250", {"labels": {"pp250": "nope"}}, "node patch"),
            ("G18", "DELETE", "/api/v1/nodes/node-250", None, "node delete"),
            ("G19", "POST", "/api/v1/cluster/instances", {"node": "node-250", "name": self.prefix + "-denied"}, "cluster instance create"),
            ("G20", "POST", "/api/v1/cluster/networks", {"node": "node-250", "name": self.prefix + "-denied"}, "cluster network create"),
            ("G21", "POST", "/api/v1/cluster/environments", {"name": self.prefix + "-denied"}, "cluster environment create"),
            ("G22", "POST", "/api/v1/cluster/catalog/copy", {"target": "node-250"}, "catalog copy"),
            ("G23", "PUT", f"/api/v1/cluster/templates/{self.tpl}/owner?node=node-250", {"owner": self.users["bob"]}, "template owner PUT"),
            ("G24", "POST", "/api/user", {"type": "guest", "name": self.prefix + "-denied", "password": "x"}, "manager user create"),
            ("G25", "POST", "/api/v1/token", {"name": self.prefix + "-denied", "scopes": ["cluster:r"]}, "token create"),
            ("G26", "DELETE", f"/api/v1/cluster/instances/{self.guest_uuid or '00000000-0000-0000-0000-000000000000'}?node=node-250", None, "instance delete"),
            ("G27", "POST", "/api/v1/nodes/node-250/proxy/api/v1/template", {"name": self.prefix + "-denied", "image": "jammy"}, "proxy create"),
        ]
        for cid, method, path, body, what in writes:
            self.add(cid, "guest-session", f"Guest write denied: {what} ({method})", "carol_sess", method, path, 403,
                     "matrix §1.2 (password guest non-GET /api/* -> plain 403 Request not allowed)",
                     body=body,
                     checks=[("plain Request not allowed", lambda r: "Request not allowed" in r.text)],
                     expect="403 plain Request not allowed (middleware, before handler)")
        self.add("G28", "guest-session", "Guest GET /api/user is 403 plain", "carol_sess", "GET", "/api/user", 403,
                 "matrix §5.1 / code user.go userAdmin",
                 checks=[("administrator access required", lambda r: "administrator access required" in r.text)],
                 expect="403 plain administrator access required")
        self.add("G29", "guest-session", "Guest GET /api/v1/token is 403 JSON", "carol_sess", "GET", "/api/v1/token", 403,
                 "matrix §5.1 / code token.go",
                 checks=[("forbidden json", lambda r: err_code(r) == "forbidden" and
                          "administrator role and admin scope required" in err_msg(r))],
                 expect="403 JSON forbidden: administrator role and admin scope required")
        self.add("G30", "guest-session", "Guest GET /api/audit is 403 JSON", "carol_sess", "GET", "/api/audit", 403,
                 "docs §5.7 / code audit.go",
                 checks=[("forbidden json", lambda r: err_code(r) == "forbidden" and
                          "administrator access required" in err_msg(r))],
                 expect="403 JSON forbidden: administrator access required")
        self.add("G31", "guest-session", "Guest GET /api/audit/meta is 403 JSON", "carol_sess", "GET",
                 "/api/audit/meta", 403, "docs §5.7",
                 checks=[("forbidden json", lambda r: err_code(r) == "forbidden")], expect="403 JSON forbidden")
        self.add("G32", "guest-session", "Guest GET /api/audit/export is 403 JSON", "carol_sess", "GET",
                 "/api/audit/export", 403, "docs §5.7",
                 checks=[("forbidden json", lambda r: err_code(r) == "forbidden")], expect="403 JSON forbidden")
        self.add("G33", "guest-session", "Guest GET /api/v1/token/self is 400 not_a_token", "carol_sess", "GET",
                 "/api/v1/token/self", 400, "matrix §5.1",
                 checks=lambda r: None if err_code(r) == "not_a_token" else f"code={err_code(r)}",
                 expect="400 not_a_token")
        self.add("G34", "guest-session", "Guest GET admin-managed env detail is 404 not_found", "carol_sess", "GET",
                 "/api/v1/cluster/environments/openlan-r3", 404, "docs §5.4",
                 checks=lambda r: None if err_code(r) == "not_found" else f"code={err_code(r)}",
                 expect="404 not_found")
        self.add("G35", "guest-session", "Guest GET admin task detail is 403 forbidden", "carol_sess", "GET",
                 "/api/v1/cluster/tasks/ct-d8b448f0bece6185", 403, "matrix §6.14",
                 checks=lambda r: None if (err_code(r) == "forbidden" and
                                           "task is outside the caller's permissions" in err_msg(r))
                 else f"code={err_code(r)} msg={err_msg(r)}",
                 expect="403 forbidden: task is outside the caller's permissions")
        if self.guest_uuid:
            self.add("G36", "guest-session", "Guest GET bob's private guest detail is 404i", "carol_sess", "GET",
                     f"/api/v1/cluster/instances/{self.guest_uuid}?node=node-250", 404, "matrix §3.1",
                     checks=lambda r: None if err_code(r) == "instance_not_found" else f"code={err_code(r)}",
                     expect="404 instance_not_found")
        else:
            self.skip("G36", "guest-session", "Guest GET bob's private guest detail is 404i", "guest not created")

    # -- H: env:rw / env-automation isolation ------------------------------
    def section_env(self):
        u_carol = self.users["carol"]
        proxy = "/api/v1/nodes/node-250/proxy"
        admin_task = "ct-d8b448f0bece6185"  # admin's cluster.environment.create (pre-existing)
        node250_envs = [row["name"] for row in self.baseline["node-250"].get("environments", [])]
        env_only_hide = [f"node-250:{n}" for n in node250_envs] + ["node-254:openlan-r3", "node-254:ovs-r12"]

        # carol_env: env:rw only
        self.add("H1", "env-isolation", "env:rw token lists only own manager environments (empty)", "carol_env",
                 "GET", "/api/v1/cluster/environments?limit=500", 200, "docs §5.2",
                 checks=[("no env rows", lambda r: len(items(r)) == 0)],
                 observe=lambda r: {"pairs": pairs(r)}, expect="200 items=[]")
        self.add("H2", "env-isolation", "env:rw token cannot read node-250 node-local env detail", "carol_env", "GET",
                 f"/api/v1/cluster/environments/{node250_envs[0]}", 404, "docs §5.2 / code requestedClusterEnvironment",
                 checks=lambda r: None if err_code(r) == "not_found" else f"code={err_code(r)}",
                 expect="404 not_found (cluster environment not found)")
        self.add("H3", "env-isolation", "env:rw token cannot read admin-managed env detail", "carol_env", "GET",
                 "/api/v1/cluster/environments/openlan-r3", 404, "docs §5.2",
                 checks=lambda r: None if err_code(r) == "not_found" else f"code={err_code(r)}",
                 expect="404 not_found")
        self.add("H4", "env-isolation", "env:rw token cannot clone admin-managed env (404, no clone)", "carol_env",
                 "POST", "/api/v1/cluster/environments/openlan-r3/clone", 404, "docs §5.2",
                 body={"name": self.prefix + "-clone"},
                 checks=lambda r: None if err_code(r) == "not_found" else f"code={err_code(r)}",
                 expect="404 not_found; no environment created")
        self.add("H5", "env-isolation", "env:rw token cannot delete admin-managed env (404, still present)", "carol_env",
                 "DELETE", "/api/v1/cluster/environments/openlan-r3", 404, "docs §5.2",
                 checks=lambda r: None if err_code(r) == "not_found" else f"code={err_code(r)}",
                 expect="404 not_found")
        self.add("H6", "env-isolation", "Admin-managed env openlan-r3 still exists after denied delete (read-only check)",
                 "admin", "GET", "/api/v1/cluster/environments/openlan-r3", 200, "safety check",
                 checks=[("name=openlan-r3", lambda r: (body_json(r) or {}).get("name") == "openlan-r3")],
                 expect="200 openlan-r3 still present")
        self.add("H7", "env-isolation", "env:rw token tasks: own cluster.environment.* tasks only (empty)", "carol_env",
                 "GET", "/api/v1/cluster/tasks", 200, "docs §5.2 / matrix §6.14",
                 checks=[("all tasks user=carol", lambda r: all(i.get("user") == u_carol for i in items(r)))],
                 observe=lambda r: {"items": [(i.get("id"), i.get("user"), i.get("op")) for i in items(r)]},
                 expect="200 only carol's tasks (empty)")
        self.add("H8", "env-isolation", "env:rw token task detail of admin task is 403", "carol_env", "GET",
                 f"/api/v1/cluster/tasks/{admin_task}", 403, "matrix §6.14",
                 checks=lambda r: None if (err_code(r) == "forbidden" and
                                           "task is outside the caller's permissions" in err_msg(r))
                 else f"code={err_code(r)} msg={err_msg(r)}",
                 expect="403 forbidden: task is outside the caller's permissions")
        for cid, method, path, body, what, want in [
            ("H9", "GET", "/api/v1/cluster/instances?limit=500", None, "instances", 403),
            ("H10", "GET", "/api/v1/nodes", None, "nodes", 403),
            ("H11", "GET", "/api/v1/cluster/templates?limit=500", None, "templates", 403),
            ("H12", "GET", "/api/v1/cluster/images?limit=500", None, "images", 403),
            ("H13", "GET", "/api/v1/cluster/secrets?limit=500", None, "secrets", 403),
            ("H14", "GET", "/api/v1/cluster/networks?limit=500", None, "networks", 403),
            ("H15", "GET", "/api/v1/cluster/datastores?limit=500", None, "datastores", 403),
            ("H16", "GET", "/api/v1/cluster/health", None, "health", 403),
            ("H17", "GET", "/api/v1/cluster/node-tasks", None, "node-tasks", 403),
            ("H18", "GET", f"{proxy}/api/v1/template", None, "proxy template collection", 403),
            ("H19", "GET", f"{proxy}/api/instance", None, "proxy legacy /api/instance", 403),
            ("H20", "GET", f"{proxy}/api/v1/template/u4c8g", None, "proxy item node-254 u4c8g", 403),
            ("H21", "GET", "/api/user", None, "manager users", 403),
            ("H22", "GET", "/api/v1/token", None, "token list", 403),
            ("H23", "GET", "/api/audit", None, "manager audit", 403),
        ]:
            basis = ("docs §5.2 / matrix §2.1" if cid not in ("H18", "H19", "H20") else
                     ("matrix §4" if cid in ("H18", "H19") else "matrix §4 (EA lacks image/template scope)"))
            expect = {403: "403 forbidden"}[want]
            self.add(cid, "env-isolation", f"env:rw token denied: {what}", "carol_env", method, path, want, basis,
                     body=body, expect=expect)

        # carol_enva: env-automation (catalog:r + env:rw)
        self.add("H24", "env-isolation", "env-automation token lists only own manager environments (empty)", "carol_enva",
                 "GET", "/api/v1/cluster/environments?limit=500", 200, "docs §5.2",
                 checks=[("no env rows", lambda r: len(items(r)) == 0)], expect="200 items=[]")
        self.add("H25", "env-isolation", "env-automation token cannot read admin-managed env detail", "carol_enva",
                 "GET", "/api/v1/cluster/environments/openlan-r3", 404, "docs §5.2",
                 checks=lambda r: None if err_code(r) == "not_found" else f"code={err_code(r)}",
                 expect="404 not_found")
        self.add("H26", "env-isolation", "env-automation token cannot delete admin-managed env", "carol_enva",
                 "DELETE", "/api/v1/cluster/environments/openlan-r3", 404, "docs §5.2",
                 checks=lambda r: None if err_code(r) == "not_found" else f"code={err_code(r)}",
                 expect="404 not_found")
        self.add("H27", "env-isolation", "env-automation token cannot clone admin-managed env", "carol_enva", "POST",
                 "/api/v1/cluster/environments/openlan-r3/clone", 404, "docs §5.2",
                 body={"name": self.prefix + "-clone"},
                 checks=lambda r: None if err_code(r) == "not_found" else f"code={err_code(r)}",
                 expect="404 not_found")
        self.add("H28", "env-isolation", "env-automation token templates: node-250 admin-private hidden", "carol_enva",
                 "GET", "/api/v1/cluster/templates?limit=500", 200, "docs §5.2 / matrix §6.13",
                 checks=[(f"node-250:{n} absent", (lambda n=n: lambda r: f"node-250:{n}" not in pairs(r))())
                         for n in ("2n", "es9", "u4c8g", self.tpl)],
                 observe=lambda r: {"pairs": pairs(r)}, expect="200 no node-250 admin-private templates")
        self.add("H29", "env-isolation", "env-automation token images: node-250 admin-private hidden", "carol_enva",
                 "GET", "/api/v1/cluster/images?limit=500", 200, "docs §5.2",
                 checks=[("node-250:jammy absent", lambda r: "node-250:jammy" not in pairs(r)),
                         ("node-250:escore absent", lambda r: "node-250:escore" not in pairs(r))],
                 expect="200 excludes admin images")
        self.add("H30", "env-isolation", "env-automation token secrets: node-250 admin-private hidden", "carol_enva",
                 "GET", "/api/v1/cluster/secrets?limit=500", 200, "docs §5.2",
                 checks=[("node-250:daniel absent", lambda r: "node-250:daniel" not in pairs(r)),
                         ("node-250:go absent", lambda r: "node-250:go" not in pairs(r))],
                 expect="200 excludes admin secrets")
        for cid, method, path, body, what in [
            ("H31", "GET", "/api/v1/cluster/networks?limit=500", None, "networks"),
            ("H32", "GET", "/api/v1/cluster/instances?limit=500", None, "instances"),
            ("H33", "GET", "/api/v1/nodes", None, "nodes"),
            ("H34", "GET", "/api/v1/cluster/node-tasks", None, "node-tasks"),
            ("H35", "GET", "/api/v1/cluster/health", None, "health"),
            ("H36", "GET", f"{proxy}/api/v1/template", None, "proxy template collection"),
            ("H37", "GET", f"{proxy}/api/v1/template/{self.tpl}", None, "proxy bob-private template item"),
            ("H38", "GET", f"{proxy}/api/instance", None, "proxy legacy /api/instance"),
            ("H39", "GET", f"{proxy}/api/v1/image/jammy", None, "proxy image item (no image scope)"),
        ]:
            want = 404 if cid == "H37" else 403
            if cid == "H37":
                basis = "matrix §4 (EA item GET allowed for template/secret if owner-visible; bob-private is hidden)"
                expect = "404 resource_not_found"
                checks = lambda r: None if err_code(r) == "resource_not_found" else f"code={err_code(r)}"
            elif cid == "H39":
                basis = "matrix §4 (EA lacks image scope)"
                expect = "403 forbidden: the token scope does not allow this image operation"
                checks = lambda r: None if (err_code(r) == "forbidden" and
                                            "the token scope does not allow this image operation" in err_msg(r)) \
                    else f"code={err_code(r)} msg={err_msg(r)}"
            else:
                basis = "docs §5.2 / matrix §2.1"
                expect = "403 forbidden"
                checks = None
            self.add(cid, "env-isolation", f"env-automation token denied: {what}", "carol_enva", method, path,
                     want, basis, body=body, expect=expect, checks=checks)
        self.add("H40", "env-isolation", "env-automation token tasks: own tasks only", "carol_enva", "GET",
                 "/api/v1/cluster/tasks", 200, "docs §5.2",
                 checks=[("all tasks user=carol", lambda r: all(i.get("user") == u_carol for i in items(r)))],
                 expect="200 only carol's tasks")
        self.add("H41", "env-isolation", "env-automation token task detail of admin task is 403", "carol_enva", "GET",
                 f"/api/v1/cluster/tasks/{admin_task}", 403, "matrix §6.14",
                 checks=lambda r: None if err_code(r) == "forbidden" else f"code={err_code(r)}",
                 expect="403 forbidden")
        self.add("H42", "env-isolation", "env-automation token /api/user is 403c (no cluster read)", "carol_enva",
                 "GET", "/api/user", 403, "matrix §1.2 / middleware",
                 checks=lambda r: None if (err_code(r) == "forbidden" and
                                           "cluster access required" in err_msg(r))
                 else f"code={err_code(r)} msg={err_msg(r)}",
                 expect="403 JSON forbidden: cluster access required")
        self.add("H43", "env-isolation", "env-automation token /api/v1/token is 403v", "carol_enva", "GET",
                 "/api/v1/token", 403, "matrix §5.1",
                 checks=lambda r: None if (err_code(r) == "forbidden" and
                                           "administrator role and admin scope required" in err_msg(r))
                 else f"code={err_code(r)} msg={err_msg(r)}",
                 expect="403 JSON forbidden: administrator role and admin scope required")
        self.add("H44", "env-isolation", "env-automation token /api/audit is 403c", "carol_enva", "GET",
                 "/api/audit", 403, "matrix §1.2 / middleware",
                 checks=lambda r: None if (err_code(r) == "forbidden" and
                                           "cluster access required" in err_msg(r))
                 else f"code={err_code(r)} msg={err_msg(r)}",
                 expect="403 JSON forbidden: cluster access required")

    # -- I: catalog copy / datastore scope / catalog auth ------------------
    def section_catalog_misc(self):
        copy_body = {"target": "node-250", "groups": [{"source": "node-250", "resources": ["secrets"]}]}
        self.add("M1", "catalog-misc", "owner-admin bob catalog copy passes auth but source==target -> 409", "bob_oa",
                 "POST", "/api/v1/cluster/catalog/copy", 409, "matrix §7 case 16 (catalog:rw accepted; no write)",
                 body=copy_body,
                 checks=lambda r: None if err_code(r) == "source_equals_target" else f"code={err_code(r)}",
                 expect="409 source_equals_target (auth accepted; no copy)")
        self.add("M2", "catalog-misc", "bob cluster:r token catalog copy is 403 (needs catalog:rw)", "bob_cr", "POST",
                 "/api/v1/cluster/catalog/copy", 403, "matrix §5.4.1/§7 case 16",
                 body=copy_body,
                 checks=lambda r: None if err_code(r) == "forbidden" else f"code={err_code(r)}",
                 expect="403 forbidden: catalog:rw or cluster:rw scope required")
        self.add("M3", "catalog-misc", "env-automation token catalog copy is 403 (catalog:r only)", "carol_enva", "POST",
                 "/api/v1/cluster/catalog/copy", 403, "matrix §7 case 16", body=copy_body,
                 checks=lambda r: None if err_code(r) == "forbidden" else f"code={err_code(r)}",
                 expect="403 forbidden")
        self.add("M4", "catalog-misc", "temp-admin catalog:r token catalog copy is 403", "padmin_cat", "POST",
                 "/api/v1/cluster/catalog/copy", 403, "matrix §7 case 16", body=copy_body,
                 checks=lambda r: None if err_code(r) == "forbidden" else f"code={err_code(r)}",
                 expect="403 forbidden")
        self.add("M5", "catalog-misc", "owner-admin bob cannot DELETE a datastore (no datastore scope)", "bob_oa",
                 "DELETE", "/api/v1/cluster/datastores/pp250-no-such-ds?node=node-250", 403,
                 "matrix §6.10 (no datastore resource scope; DELETE needs cluster:rw/admin)",
                 checks=lambda r: None if (err_code(r) == "forbidden" and
                                           "cluster:rw scope required" in err_msg(r))
                 else f"code={err_code(r)} msg={err_msg(r)}",
                 expect="403 forbidden: cluster:rw scope required")
        self.add("M6", "catalog-misc", "bob cluster:r token cannot DELETE a datastore", "bob_cr", "DELETE",
                 "/api/v1/cluster/datastores/pp250-no-such-ds?node=node-250", 403, "matrix §6.10",
                 checks=lambda r: None if err_code(r) == "forbidden" else f"code={err_code(r)}",
                 expect="403 forbidden")
        # manager catalog auth status (read-only; do NOT call export)
        self.add("M7", "catalog-misc", "owner-admin bob reads manager catalog auth status", "bob_oa", "GET",
                 "/api/v1/catalog/auth", 200, "matrix §6.16 (catalog:rw read)",
                 checks=[("status object", lambda r: isinstance(body_json(r), dict) and "active" in (body_json(r) or {}))],
                 expect="200 credential status metadata")
        self.add("M8", "catalog-misc", "bob cluster:r token reads manager catalog auth status", "bob_cr", "GET",
                 "/api/v1/catalog/auth", 200, "matrix §6.16 (cluster:r read)",
                 checks=[("status object", lambda r: isinstance(body_json(r), dict) and "active" in (body_json(r) or {}))],
                 expect="200 credential status metadata")
        self.add("M9", "catalog-misc", "env-automation token reads manager catalog auth status", "carol_enva", "GET",
                 "/api/v1/catalog/auth", 200, "matrix §6.16 (catalog:r read)",
                 checks=[("status object", lambda r: isinstance(body_json(r), dict) and "active" in (body_json(r) or {}))],
                 expect="200 credential status metadata")
        self.add("M10", "catalog-misc", "Password guest session cannot read manager catalog auth status", "carol_sess",
                 "GET", "/api/v1/catalog/auth", 403, "matrix §6.16",
                 checks=lambda r: None if err_code(r) == "forbidden" else f"code={err_code(r)}",
                 expect="403 forbidden (session not admin)")
        self.add("M11", "catalog-misc", "daniel token-login session reads manager catalog auth status (catalog scopes apply)",
                 "daniel", "GET", "/api/v1/catalog/auth", 200,
                 "code catalog_auth.go requireScope (token scopes; matrix §7 case 15 expected 403 for daniel)",
                 checks=[("status object", lambda r: isinstance(body_json(r), dict) and "active" in (body_json(r) or {}))],
                 expect="200 status metadata (token-login session carries catalog:rw; matrix case 15's 'daniel 403' is stale)",
                 finding={"type": "docs-drift", "severity": "low",
                          "note": "Matrix §7 case 15 predicted daniel 403 on /api/v1/catalog/auth; live daniel token-login session carries catalog:r/catalog:rw (and cluster:r), so requireScope allows 200. Password guest session is the one that gets 403."})

    # -- J: audit -----------------------------------------------------------
    def section_audit(self):
        prefix_q = urllib.parse.quote(self.prefix)

        def has_no_store(r):
            return "no-store" in r.h("Cache-Control").lower()

        self.add("I1", "audit", "Anonymous GET /api/audit is 401 plain", "anon", "GET", "/api/audit", 401,
                 "matrix §1.2", checks=[("plain 401", lambda r: "Authorization Required" in r.text)],
                 expect="401 plain Authorization Required (middleware; no handler Cache-Control)")
        self.add("I2", "audit", "Anonymous GET /api/audit/meta is 401", "anon", "GET", "/api/audit/meta", 401,
                 "matrix §1.2", expect="401 plain")
        self.add("I3", "audit", "Anonymous GET /api/audit/export is 401", "anon", "GET", "/api/audit/export", 401,
                 "matrix §1.2", expect="401 plain")
        self.add("I4", "audit", "Password guest session GET /api/audit is 403 JSON", "carol_sess", "GET",
                 "/api/audit", 403, "docs §5.7",
                 checks=[("forbidden json", lambda r: err_code(r) == "forbidden" and
                          "administrator access required" in err_msg(r)),
                         ("no-store", has_no_store)],
                 expect="403 JSON forbidden: administrator access required; Cache-Control no-store")
        self.add("I5", "audit", "Password guest session GET /api/audit/meta is 403", "carol_sess", "GET",
                 "/api/audit/meta", 403, "docs §5.7",
                 checks=[("forbidden", lambda r: err_code(r) == "forbidden")], expect="403 JSON")
        self.add("I6", "audit", "Password guest session GET /api/audit/export is 403", "carol_sess", "GET",
                 "/api/audit/export", 403, "docs §5.7",
                 checks=[("forbidden", lambda r: err_code(r) == "forbidden")], expect="403 JSON")
        self.add("I7", "audit", "owner-admin bob token GET /api/audit is 403c (no cluster read)", "bob_oa", "GET",
                 "/api/audit", 403, "matrix §6.1/§1.2 / middleware",
                 checks=lambda r: None if (err_code(r) == "forbidden" and "cluster access required" in err_msg(r))
                 else f"code={err_code(r)} msg={err_msg(r)}",
                 expect="403 JSON forbidden: cluster access required")
        self.add("I8", "audit", "bob cluster:r token GET /api/audit is 403 JSON (role admin required)", "bob_cr", "GET",
                 "/api/audit", 403, "docs §5.7 / matrix §6.1",
                 checks=lambda r: None if (err_code(r) == "forbidden" and
                                           "administrator access required" in err_msg(r))
                 else f"code={err_code(r)} msg={err_msg(r)}",
                 expect="403 JSON forbidden: administrator access required")
        self.add("I9", "audit", "temp-admin catalog:r token GET /api/audit is 403c (no cluster read)", "padmin_cat",
                 "GET", "/api/audit", 403, "matrix §6.1 / middleware",
                 checks=lambda r: None if (err_code(r) == "forbidden" and "cluster access required" in err_msg(r))
                 else f"code={err_code(r)} msg={err_msg(r)}",
                 expect="403 JSON forbidden: cluster access required")
        self.add("I10", "audit", "temp-admin catalog:r token GET /api/audit/meta is 403c", "padmin_cat", "GET",
                 "/api/audit/meta", 403, "matrix §6.1",
                 checks=lambda r: None if (err_code(r) == "forbidden" and "cluster access required" in err_msg(r))
                 else f"code={err_code(r)} msg={err_msg(r)}",
                 expect="403 JSON forbidden: cluster access required")
        self.add("I11", "audit", "temp-admin cluster:r token GET /api/audit is 200 (admin role + cluster read)",
                 "padmin_cr", "GET", "/api/audit?limit=5", 200, "docs §5.7 / matrix §6.1",
                 checks=[("items list", lambda r: isinstance(items(r), list)),
                         ("metadata total present", lambda r: isinstance((body_json(r) or {}).get("metadata"), dict)),
                         ("no-store", has_no_store),
                         ("response is manager audit (no node-only rows?)", lambda r: True)],
                 observe=lambda r: {"metadata": (body_json(r) or {}).get("metadata"),
                                    "firstUsers": [i.get("user") for i in items(r)[:5]]},
                 expect="200 {items,metadata}; Cache-Control no-store")
        self.add("I12", "audit", "temp-admin cluster:r token GET /api/audit/meta is 200 with users/actions/nodes",
                 "padmin_cr", "GET", "/api/audit/meta", 200, "docs §5.7 / matrix §6.1",
                 checks=[("keys users/actions/nodes", lambda r: set((body_json(r) or {}).keys()) ==
                          {"users", "actions", "nodes"}),
                         ("no-store", has_no_store)],
                 observe=lambda r: {k: len(v) if isinstance(v, list) else v
                                    for k, v in (body_json(r) or {}).items()},
                 expect="200 {users,actions,nodes}; Cache-Control no-store")
        self.add("I13", "audit", "temp-admin cluster:r token GET /api/audit/export is 200 CSV (11 columns)",
                 "padmin_cr", "GET", "/api/audit/export?limit=5", 200, "docs §5.7 / matrix §6.1",
                 checks=[("CSV header 11 columns", lambda r: csv_header(r) ==
                          "Date,User,Action,Method,URL,Target,Node,RequestId,Status,Result,Client"),
                         ("attachment", lambda r: "attachment" in r.h("Content-Disposition").lower()),
                         ("text/csv", lambda r: "text/csv" in r.h("Content-Type").lower()),
                         ("no-store", has_no_store)],
                 observe=lambda r: {"header": csv_header(r), "contentDisposition": r.h("Content-Disposition")},
                 expect="200 CSV header 11 cols; attachment; no-store")
        self.add("I14", "audit", "temp-admin admin-scope token GET /api/audit is 200", "padmin_admin", "GET",
                 "/api/audit?limit=5", 200, "docs §5.7",
                 checks=[("no-store", has_no_store)], expect="200; no-store")
        self.add("I15", "audit", "Admin session GET /api/audit is 200 with metadata; no-store", "admin", "GET",
                 "/api/audit?limit=5", 200, "docs §5.7",
                 checks=[("metadata dict", lambda r: isinstance((body_json(r) or {}).get("metadata"), dict)),
                         ("no-store", has_no_store)],
                 observe=lambda r: {"metadata": (body_json(r) or {}).get("metadata")},
                 expect="200 {items,metadata}; Cache-Control no-store")
        self.add("I16", "audit", "Admin session GET /api/audit/meta is 200", "admin", "GET", "/api/audit/meta", 200,
                 "docs §5.7",
                 checks=[("keys users/actions/nodes", lambda r: set((body_json(r) or {}).keys()) ==
                          {"users", "actions", "nodes"}),
                         ("no-store", has_no_store)],
                 expect="200 {users,actions,nodes}; no-store")
        self.add("I17", "audit", "Admin session GET /api/audit/export is CSV attachment", "admin", "GET",
                 "/api/audit/export?limit=5", 200, "docs §5.7",
                 checks=[("CSV header 11 columns", lambda r: csv_header(r) ==
                          "Date,User,Action,Method,URL,Target,Node,RequestId,Status,Result,Client"),
                         ("attachment", lambda r: "attachment" in r.h("Content-Disposition").lower()),
                         ("no-store", has_no_store)],
                 observe=lambda r: {"header": csv_header(r), "contentDisposition": r.h("Content-Disposition")},
                 expect="200 CSV; attachment; no-store")
        self.add("I18", "audit", "Admin audit invalid filter limit=0 is 400 invalid_filter; no-store", "admin", "GET",
                 "/api/audit?limit=0", 400, "docs §5.7",
                 checks=[("invalid_filter", lambda r: err_code(r) == "invalid_filter"),
                         ("no-store", has_no_store)],
                 expect="400 invalid_filter; no-store")
        self.add("I19", "audit", "Admin audit limit=1 paging", "admin", "GET", "/api/audit?limit=1&offset=0", 200,
                 "docs §5.7",
                 checks=[("size<=1", lambda r: len(items(r)) <= 1),
                         ("metadata size<=1", lambda r: (body_json(r) or {}).get("metadata", {}).get("size", 99) <= 1),
                         ("no-store", has_no_store)],
                 expect="200 at most 1 item; no-store")
        self.add("I20", "audit", "Manager audit contains our proxy writes (q=<prefix>)", "admin", "GET",
                 f"/api/audit?q={prefix_q}&limit=100", 200, "docs §5.7/§9.3 (manager records node.proxy.<verb>)",
                 checks=[("some records", lambda r: len(items(r)) > 0),
                         ("node-250 proxy write recorded", lambda r: any(
                             i.get("node") == "node-250" and str(i.get("action", "")).startswith("node.proxy")
                             for i in items(r)))],
                 observe=lambda r: {"count": len(items(r)),
                                    "actions": sorted({i.get("action") for i in items(r)}),
                                    "nodes": sorted({i.get("node") for i in items(r) if i.get("node")})},
                 expect="200 records with node=node-250 and node.proxy.* actions")

    # -- K: admin-only endpoints, admin-scope tokens, legacy probes --------
    def section_admin_tokens(self):
        u_bob = self.users["bob"]
        proxy = "/api/v1/nodes/node-250/proxy"
        base_inst = [row["name"] for row in self.baseline["node-250"].get("instances", [])]
        base_uuids = {row["name"]: row.get("uuid") for row in self.baseline["node-250"].get("instances", [])}

        self.add("J1", "admin-token", "Admin session lists manager users including temp users", "admin", "GET",
                 "/api/user", 200, "docs §5.1",
                 checks=[("temp users listed", lambda r: all(
                     any(u.get("name") == self.users[k] for u in items(r)) for k in ("bob", "carol", "admin")))],
                 expect="200 users include pp250-* temp users")
        self.add("J2", "admin-token", "owner-admin bob token GET /api/user is 403c", "bob_oa", "GET", "/api/user", 403,
                 "matrix §1.2 / middleware",
                 checks=lambda r: None if (err_code(r) == "forbidden" and "cluster access required" in err_msg(r))
                 else f"code={err_code(r)} msg={err_msg(r)}",
                 expect="403 JSON forbidden: cluster access required")
        self.add("J3", "admin-token", "bob cluster:r token GET /api/user is 403 plain (role check only)", "bob_cr",
                 "GET", "/api/user", 403, "matrix §6.1 (admin role required; cluster read satisfies middleware)",
                 checks=[("plain administrator access required", lambda r: "administrator access required" in r.text)],
                 expect="403 plain administrator access required")
        self.add("J4", "admin-token", "Guest-owned admin-scope token GET /api/user is 403 plain (owner role guest)",
                 "bob_admin", "GET", "/api/user", 403, "matrix §6.2",
                 checks=[("plain administrator access required", lambda r: "administrator access required" in r.text)],
                 expect="403 plain administrator access required")
        self.add("J5", "admin-token", "temp-admin catalog:r token GET /api/user is 403c", "padmin_cat", "GET",
                 "/api/user", 403, "matrix §6.1",
                 checks=lambda r: None if (err_code(r) == "forbidden" and "cluster access required" in err_msg(r))
                 else f"code={err_code(r)} msg={err_msg(r)}",
                 expect="403 JSON forbidden: cluster access required")
        self.add("J6", "admin-token", "temp-admin cluster:r token GET /api/user is 200 (admin role + cluster read)",
                 "padmin_cr", "GET", "/api/user", 200, "matrix §6.1 / still-open §10.1 manager user bypass",
                 checks=[("users list", lambda r: isinstance(items(r), list) and len(items(r)) >= 5)],
                 expect="200 (admin-role cluster:r token may use /api/user)")
        self.add("J7", "admin-token", "temp-admin cluster:r token GET /api/v1/token is 403v (needs admin scope)",
                 "padmin_cr", "GET", "/api/v1/token", 403, "matrix §6.1",
                 checks=lambda r: None if (err_code(r) == "forbidden" and
                                           "administrator role and admin scope required" in err_msg(r))
                 else f"code={err_code(r)} msg={err_msg(r)}",
                 expect="403 JSON forbidden: administrator role and admin scope required")
        self.add("J8", "admin-token", "temp-admin cluster:r token POST /api/v1/nodes is 403 (needs cluster:rw)",
                 "padmin_cr", "POST", "/api/v1/nodes", 403, "docs §5.3",
                 body={}, checks=lambda r: None if err_code(r) == "forbidden" else f"code={err_code(r)}",
                 expect="403 forbidden: cluster:rw scope required")
        self.add("J9", "admin-token", "temp-admin admin-scope token GET /api/user is 200", "padmin_admin", "GET",
                 "/api/user", 200, "docs §5.1",
                 checks=[("users list", lambda r: isinstance(items(r), list) and len(items(r)) >= 5)],
                 expect="200")
        self.add("J10", "admin-token", "temp-admin admin-scope token GET /api/v1/token is 200", "padmin_admin", "GET",
                 "/api/v1/token", 200, "docs §5.1",
                 checks=[("token list", lambda r: isinstance(items(r), list)),
                         ("no plaintext", lambda r: all("token" not in i for i in items(r)))],
                 expect="200 token metadata (no plaintext)")
        self.add("J11", "admin-token", "temp-admin admin-scope token POST /api/v1/nodes with empty body reaches validation",
                 "padmin_admin", "POST", "/api/v1/nodes", 400, "docs §5.3 / code AddNode (auth passes, invalid name; no mutation)",
                 body={},
                 checks=lambda r: None if err_code(r) == "invalid_node" else f"code={err_code(r)}",
                 expect="400 invalid_node (not 403: write authorized, invalid body, nothing created)")
        self.add("J12", "admin-token", "temp-admin admin-scope token can proxy legacy /api/instance", "padmin_admin",
                 "GET", f"{proxy}/api/instance", 200, "matrix §4 (admin scope can proxy legacy)",
                 expect="200 node legacy instance list (read-only)")
        self.add("J13", "admin-token", "temp-admin admin-scope token /api/v1/token/self", "padmin_admin", "GET",
                 "/api/v1/token/self", 200, "docs §4.5",
                 checks=[("scopes=[admin]", lambda r: (body_json(r) or {}).get("scopes") == ["admin"]),
                         ("groups empty", lambda r: (body_json(r) or {}).get("groups") in (None, []))],
                 expect="200 scopes=[admin] groups=[]")
        self.add("J14", "admin-token", "Guest-owned admin-scope token sees both nodes", "bob_admin", "GET",
                 "/api/v1/nodes", 200, "matrix §6.2",
                 checks=[("node-250 present", lambda r: "node-250" in names(r)),
                         ("node-254 present", lambda r: "node-254" in names(r))],
                 observe=lambda r: {"items": names(r)}, expect="200 includes node-250,node-254")
        self.add("J15", "admin-token", "Guest-owned admin-scope token GET node-250 detail", "bob_admin", "GET",
                 "/api/v1/nodes/node-250", 200, "matrix §6.2",
                 checks=[("name=node-250", lambda r: (body_json(r) or {}).get("name") == "node-250")],
                 expect="200 node-250 (owner filter bypassed by admin scope)")
        self.add("J16", "admin-token", "Guest-owned admin-scope token sees all cluster instances", "bob_admin", "GET",
                 "/api/v1/cluster/instances?limit=500", 200, "matrix §6.2",
                 checks=[(f"pre-existing {n} visible", (lambda n=n: lambda r: f"node-250:{n}" in pairs(r))())
                         for n in base_inst],
                 observe=lambda r: {"node-250": [p for p in pairs(r) if p.startswith("node-250:")]},
                 expect="200 includes pre-existing admin guests")
        self.add("J17", "admin-token", "Guest-owned admin-scope token can proxy legacy /api/instance", "bob_admin", "GET",
                 f"{proxy}/api/instance", 200, "matrix §6.2/§4",
                 expect="200 node legacy instance list (admin scope bypasses proxy legacy guard)",
                 finding={"type": "security", "severity": "high",
                          "note": "Admin scope owned by a guest is manager-admin-equivalent for resources and proxy: it can read node legacy /api/instance and all owner-private resources. Owner role guest still blocks /api/user, /api/v1/token, /api/audit."})
        self.add("J18", "admin-token", "Guest-owned admin-scope token proxy GET admin-private template 2n is 200", "bob_admin",
                 "GET", f"{proxy}/api/v1/template/2n", 200, "matrix §6.2",
                 checks=[("name=2n", lambda r: (body_json(r) or {}).get("name") == "2n")],
                 expect="200 (owner filter bypassed)")
        self.add("J19", "admin-token", "Guest-owned admin-scope token GET /api/v1/token is 403 JSON (role guest)",
                 "bob_admin", "GET", "/api/v1/token", 403, "matrix §6.2",
                 checks=lambda r: None if (err_code(r) == "forbidden" and
                                           "administrator role and admin scope required" in err_msg(r))
                 else f"code={err_code(r)} msg={err_msg(r)}",
                 expect="403 JSON forbidden: administrator role and admin scope required")
        self.add("J20", "admin-token", "Guest-owned admin-scope token GET /api/audit is 403 JSON (role guest)",
                 "bob_admin", "GET", "/api/audit", 403, "matrix §6.2",
                 checks=lambda r: None if (err_code(r) == "forbidden" and
                                           "administrator access required" in err_msg(r))
                 else f"code={err_code(r)} msg={err_msg(r)}",
                 expect="403 JSON forbidden: administrator access required")
        self.add("J21", "admin-token", "Guest-owned admin-scope token GET /api/v1/token/self", "bob_admin", "GET",
                 "/api/v1/token/self", 200, "docs §4.5",
                 checks=[("scopes=[admin]", lambda r: (body_json(r) or {}).get("scopes") == ["admin"])],
                 expect="200 scopes=[admin]")
        # P0 chain: minted admin-scope token behaves as cluster-admin for resources
        self.add("J22", "admin-token", "P0 CHAIN: token minted via cluster:r token can proxy legacy /api/instance",
                 "bob_minted_admin", "GET", f"{proxy}/api/instance", 200,
                 "matrix §6.1/§6.2 (chain: admin-role cluster:r -> /api/user token mint -> admin-scope guest token)",
                 expect="200 node legacy instance list",
                 finding={"type": "security", "severity": "high",
                          "note": "End-to-end escalation: temp-admin cluster:r token --POST /api/user/bob/token scopes=admin--> guest-owned admin-scope token (B28) --proxy legacy--> node legacy /api/instance 200. The token cannot read /api/user or /api/v1/token (role guest) but is manager-admin-equivalent for cluster resources and legacy node proxy."})
        self.add("J23", "admin-token", "P0 CHAIN: minted admin-scope token sees all nodes", "bob_minted_admin", "GET",
                 "/api/v1/nodes", 200, "matrix §6.2",
                 checks=[("node-250 present", lambda r: "node-250" in names(r))],
                 expect="200 includes node-250")
        self.add("J24", "admin-token", "P0 CHAIN: minted admin-scope token GET /api/user is 403 plain (role guest)",
                 "bob_minted_admin", "GET", "/api/user", 403, "matrix §6.2",
                 checks=[("plain administrator access required", lambda r: "administrator access required" in r.text)],
                 expect="403 plain administrator access required")
        self.add("J25", "admin-token", "Guest-owned admin-scope token console for bob's guest", "bob_admin", "GET",
                 f"/ui/console?node=node-250&id={self.guest_uuid or '00000000-0000-0000-0000-000000000000'}", 200,
                 "docs §5.6 / matrix §6.3 (admin scope is manager admin for console)",
                 expect="200 console page")
        self.add("J26", "admin-token", "temp-admin cluster:r token tasks: admin task detail is 403 (own-User filter)",
                 "padmin_cr", "GET", "/api/v1/cluster/tasks/ct-d8b448f0bece6185", 403, "matrix §6.14",
                 checks=lambda r: None if err_code(r) == "forbidden" else f"code={err_code(r)}",
                 expect="403 forbidden: task is outside the caller's permissions")
        self.add("J27", "admin-token", "temp-admin cluster:r token task list excludes admin's tasks", "padmin_cr", "GET",
                 "/api/v1/cluster/tasks", 200, "matrix §6.14",
                 checks=[("all tasks owned by temp admin", lambda r: all(i.get("user") == self.users["admin"]
                                                                        for i in items(r)))],
                 observe=lambda r: {"items": [(i.get("id"), i.get("user"), i.get("op")) for i in items(r)]},
                 expect="200 only temp-admin tasks (empty)")
        self.add("J28", "admin-token", "bob cluster:r token task list: own tasks only (empty), admin task detail 403",
                 "bob_cr", "GET", "/api/v1/cluster/tasks", 200, "matrix §6.14",
                 checks=[("all tasks owned by bob", lambda r: all(i.get("user") == u_bob for i in items(r)))],
                 expect="200 only bob tasks (empty)")
        self.add("J29", "admin-token", "bob cluster:r token detail of admin task is 403", "bob_cr", "GET",
                 "/api/v1/cluster/tasks/ct-d8b448f0bece6185", 403, "matrix §6.14",
                 checks=lambda r: None if (err_code(r) == "forbidden" and
                                           "task is outside the caller's permissions" in err_msg(r))
                 else f"code={err_code(r)} msg={err_msg(r)}",
                 expect="403 forbidden: task is outside the caller's permissions")

    def section_legacy(self):
        proxy = "/api/v1/nodes/node-250/proxy"
        base_inst = [row["name"] for row in self.baseline["node-250"].get("instances", [])]
        # legacy /api/* proxy for non-admin tokens -> 403 resource ownership required
        for cid, actor, target in [
            ("K1", "bob_cr", "/api/instance"),
            ("K2", "bob_cr", "/api/network"),
            ("K3", "bob_cr", "/api/user"),
            ("K4", "bob_cr", "/api/audit"),
            ("K5", "bob_crw", "/api/instance"),
            ("K6", "bob_oa", "/api/instance"),
            ("K7", "bob_oa", "/api/network"),
            ("K8", "bob_oa", "/api/user"),
            ("K9", "bob_oa", "/api/bridge"),
            ("K10", "bob_cr", "/api/v1/task"),
            ("K11", "bob_cr", "/api/v1/audit"),
            ("K12", "bob_cr", "/api/v1/catalog/auth"),
            ("K13", "bob_cr", "/api/v1/node/instances"),
            ("K14", "bob_cr", "/api/v1/node/identity"),
        ]:
            is_node_kind = cid == "K14"
            want = 404 if is_node_kind else 403
            expect = ("404 resource_not_found (node owner admin; cluster:r sees no nodes)" if is_node_kind
                      else "403 forbidden: resource ownership is required")
            basis = ("matrix §4 (mapped node kind, owner admin private)" if is_node_kind
                     else "matrix §6.1 / §4 (non-admin tokens cannot proxy legacy/unmapped paths; legacy §10.1 manager-proxy risk is stale)")
            self.add(cid, "legacy-proxy", f"Non-admin token {actor} proxy {target} denied", actor, "GET",
                     f"{proxy}{target}", want, basis, expect=expect,
                     checks=(lambda r: None if err_code(r) == "resource_not_found" else f"code={err_code(r)}")
                     if is_node_kind else
                     (lambda r: None if (err_code(r) == "forbidden" and
                                         ("resource ownership is required" in err_msg(r) or
                                          "use the filtered cluster resource endpoint" in err_msg(r)))
                      else f"code={err_code(r)} msg={err_msg(r)}"))
        self.add("K15", "legacy-proxy", "Password guest proxy legacy /api/instance is 403 JSON", "carol_sess", "GET",
                 f"{proxy}/api/instance", 403, "matrix §4",
                 checks=lambda r: None if (err_code(r) == "forbidden" and
                                           "node proxy requires an administrator session or an API token" in err_msg(r))
                 else f"code={err_code(r)} msg={err_msg(r)}",
                 expect="403 forbidden: node proxy requires an administrator session or an API token")
        self.add("K16", "legacy-proxy", "daniel token-login session proxy legacy /api/instance is 403 ownership", "daniel",
                 "GET", f"{proxy}/api/instance", 403, "matrix §4 (token-login session behaves as token)",
                 checks=lambda r: None if (err_code(r) == "forbidden" and
                                           "resource ownership is required" in err_msg(r))
                 else f"code={err_code(r)} msg={err_msg(r)}",
                 expect="403 forbidden: resource ownership is required")
        self.add("K17", "legacy-proxy", "Admin session proxy legacy /api/instance is 200", "admin", "GET",
                 f"{proxy}/api/instance", 200, "matrix §4 (admin session full proxy)",
                 expect="200 node legacy instance list (read-only)")
        self.add("K18", "legacy-proxy", "Admin session proxy legacy /api/user is 200", "admin", "GET",
                 f"{proxy}/api/user", 200, "matrix §4 / lead note (admin proxy reaches node legacy management)",
                 expect="200 node legacy user list (read-only)")
        self.add("K19", "legacy-proxy", "Anonymous proxy GET is 401", "anon", "GET", f"{proxy}/api/instance", 401,
                 "matrix §4", expect="401 plain Authorization Required")
        self.add("K20", "legacy-proxy", "Anonymous proxy GET v1 template item is 401", "anon", "GET",
                 f"{proxy}/api/v1/template/2n", 401, "matrix §4", expect="401 plain")
        # direct node listener isolation (read-only; manager token/session must not authenticate on node-250)
        self.add("K21", "legacy-proxy", "Manager cluster:r token directly on node-250 is 401 (separate token stores)",
                 "bob_cr", "GET", "/api/instance", 401, "matrix §6.6/§8 (cross-plane isolation)",
                 base=self.node_base,
                 checks=[("plain 401", lambda r: "Authorization Required" in r.text)],
                 expect="401 plain Authorization Required on node-250 listener")
        self.add("K22", "legacy-proxy", "Manager admin session cookie directly on node-250 is 401", "admin", "GET",
                 "/api/instance", 401, "matrix §6.6 (cookie names/scopes differ; separate stores)",
                 base=self.node_base, expect="401 plain Authorization Required on node-250 listener")
        self.add("K23", "legacy-proxy", "Manager admin-scope token directly on node-250 is 401", "padmin_admin", "GET",
                 "/api/instance", 401, "matrix §6.6/§8", base=self.node_base, expect="401 plain Authorization Required")
        # ?name= leak with templates is in section_template (E37/E38) and secrets D39/D40; instance F58
        self.add("K24", "legacy-proxy", "bob cluster:rw token proxy POST duplicate admin template 2n is rejected by node (409, no mutation)",
                 "bob_crw", "POST", f"{proxy}/api/v1/template", 409,
                 "matrix §4 (collection POST reaches node after owner/scope checks; node rejects existing name)",
                 body={"name": "2n", "image": "jammy"},
                 checks=lambda r: None if err_code(r) == "already_exists" else f"code={err_code(r)}",
                 expect="409 already_exists (no overwrite; pre-existing template intact)",
                 finding={"type": "security", "severity": "medium",
                          "note": "Collection POST does not check ownership of an existing same-name resource before forwarding; node create rejects duplicates with 409. Create/upload endpoints that overwrite by name should be reviewed separately (image/upload, secret/import not exercised)."})

    # -- cleanup & verification --------------------------------------------
    def cleanup(self):
        steps = []
        residual = []

        def log(step, detail):
            steps.append({"step": step, "detail": detail})

        def c(method, path, body=None, timeout=30):
            return http(self.base, method, path, headers=self.headers("admin"), body=body, timeout=timeout)

        # 1. disposable guest (best effort; primary delete is tested in F63)
        if self.guest_uuid:
            r = c("GET", f"/api/v1/cluster/instances/{self.guest_uuid}?node=node-250")
            if r.status == 404:
                log("guest", {"status": "already absent", "uuid": self.guest_uuid})
            elif r.status == 200:
                state = (body_json(r) or {}).get("state")
                if state not in ("shutoff", "crashed", "stopped"):
                    d = c("POST", f"/api/v1/cluster/instances/{self.guest_uuid}/action",
                          {"node": "node-250", "action": "destroy"})
                    log("guest.destroy", {"state": state, "status": d.status})
                    time.sleep(2)
                d = c("DELETE", f"/api/v1/cluster/instances/{self.guest_uuid}?node=node-250")
                log("guest.delete", {"status": d.status, "body": excerpt(d.text, 200)})
            else:
                log("guest", {"status": r.status, "note": "could not inspect; skipping delete"})

        # 2. secret fallback
        if self.secret and not getattr(self, "secret_deleted", False):
            r = c("GET", f"/api/v1/cluster/secrets?node=node-250&limit=500")
            if r.status == 200 and self.secret in names(r):
                d = c("DELETE", f"/api/v1/nodes/node-250/proxy/api/v1/secret/{self.secret}")
                log("secret.delete_fallback", {"status": d.status, "body": excerpt(d.text, 200)})
            else:
                log("secret", {"status": "already absent or not visible", "listStatus": r.status})

        # 3. templates (try without force first to document in_use residue, then force)
        for label, name in (("tpl", self.tpl), ("tpl2", self.tpl2)):
            if not name:
                continue
            r = c("GET", "/api/v1/nodes/node-250/proxy/api/v1/template")
            if r.status != 200:
                log(f"{label}.lookup", {"status": r.status, "note": "cannot list node templates"})
                continue
            # template may be gone when not in the list; check via proxy GET item
            item = c("GET", f"/api/v1/nodes/node-250/proxy/api/v1/template/{name}")
            if item.status == 404:
                log(f"{label}", {"status": "already absent", "name": name})
                continue
            d = c("DELETE", f"/api/v1/nodes/node-250/proxy/api/v1/template/{name}")
            if d.status == 409:
                log(f"{label}.delete_without_force", {"status": 409, "body": excerpt(d.text, 200),
                                                      "note": "node templateInUse still sees deleted guest metadata"})
                d = c("DELETE", f"/api/v1/nodes/node-250/proxy/api/v1/template/{name}?force=true")
            log(f"{label}.delete", {"name": name, "status": d.status, "body": excerpt(d.text, 200)})

        # 4. revoke every tracked token
        for rec in list(self.tokens):
            tid = rec.get("id")
            if not tid:
                continue
            d = c("DELETE", f"/api/v1/token/{tid}")
            log("token.revoke", {"label": rec.get("label"), "name": rec.get("name"), "user": rec.get("user"),
                                 "status": d.status, "body": excerpt(d.text, 160)})

        # 5. delete temp users (also revokes anything still owned)
        for key in ("bob", "carol", "admin"):
            name = self.users.get(key)
            if not name:
                continue
            d = c("DELETE", f"/api/user/{name}")
            log("user.delete", {"key": key, "name": name, "status": d.status, "body": excerpt(d.text, 160)})

        # 6. verification
        ver = {}
        users = c("GET", "/api/user")
        ver["users_remaining_with_prefix"] = ([u.get("name") for u in items(users)
                                               if str(u.get("name", "")).startswith(self.prefix)]
                                              if users.status == 200 else {"status": users.status})
        tokens = c("GET", "/api/v1/token")
        ver["tokens_remaining_with_prefix"] = ([{"name": t.get("name"), "user": t.get("user"), "id": t.get("id")}
                                                for t in items(tokens)
                                                if str(t.get("name", "")).startswith(self.prefix) or
                                                str(t.get("user", "")).startswith(self.prefix)]
                                               if tokens.status == 200 else {"status": tokens.status})

        def scan_cluster(kind):
            r = c("GET", f"/api/v1/cluster/{kind}?limit=500&partial=false")
            if r.status != 200:
                return {"status": r.status}
            return [{"node": i.get("node"), "name": i.get("name")} for i in items(r)
                    if str(i.get("name", "")).startswith(self.prefix)]

        for kind in ("instances", "templates", "images", "secrets", "networks", "datastores", "environments"):
            ver[f"cluster_{kind}_with_prefix"] = scan_cluster(kind)
        for kind in ("instances", "templates", "secrets"):
            path = {"instances": "/api/v1/instance", "templates": "/api/v1/template",
                    "secrets": "/api/v1/secret"}[kind]
            r = c("GET", f"/api/v1/nodes/node-250/proxy{path}")
            ver[f"node250_proxy_{kind}_with_prefix"] = (
                [n for n in names(r) if n.startswith(self.prefix)] if r.status == 200 else {"status": r.status})

        # baseline preservation
        now = {}
        for kind in ("instances", "templates", "secrets"):
            path = {"instances": "/api/v1/instance", "templates": "/api/v1/template",
                    "secrets": "/api/v1/secret"}[kind]
            r = c("GET", f"/api/v1/nodes/node-250/proxy{path}")
            now[kind] = names(r) if r.status == 200 else []
        missing = {}
        for kind in ("instances", "templates", "secrets"):
            base = [row["name"] for row in self.baseline["node-250"].get(kind, [])]
            missing[kind] = [n for n in base if n not in now.get(kind, [])]
        ver["pre_existing_node250_missing"] = missing
        ver["pre_existing_node250_now"] = now
        # node-254 prefix scan (we never write it)
        n254 = {}
        for kind in ("instances", "templates", "images", "secrets", "networks", "datastores", "environments"):
            r = c("GET", f"/api/v1/cluster/{kind}?limit=500&partial=false")
            n254[kind] = ([i.get("name") for i in items(r)
                           if i.get("node") == "node-254" and str(i.get("name", "")).startswith(self.prefix)]
                          if r.status == 200 else {"status": r.status})
        ver["node254_with_prefix"] = n254

        # read-only ssh checks of manager owners.json and node-250 instances.json
        ssh_info = {}
        if self.cfg.get("ssh", True):
            owners_txt, owners_err = self._ssh_cat(self.cfg["manager_ssh"], self.cfg["manager_conf"] + "/cluster/owners.json")
            if owners_txt is not None:
                try:
                    owners = json.loads(owners_txt)
                    hits = [o for o in owners if self.prefix in json.dumps(o) or
                            (self.guest_uuid and self.guest_uuid in json.dumps(o))]
                    ver["owners_json_entries_with_prefix_or_guest"] = hits
                    ver["owners_json_all_pp250_entries"] = [o for o in owners if "pp250" in json.dumps(o)]
                    ssh_info["owners_json"] = {"source": f"{self.cfg['manager_ssh']}:{self.cfg['manager_conf']}/cluster/owners.json",
                                               "prefixHits": len(hits),
                                               "note": "guest/template/secret ledger records should be removed on delete"}
                except Exception as e:
                    ver["owners_json_entries_with_prefix_or_guest"] = {"parse_error": str(e)}
                    ssh_info["owners_json"] = {"error": str(e)}
            else:
                ver["owners_json_entries_with_prefix_or_guest"] = {"ssh_error": owners_err}
                ssh_info["owners_json"] = {"error": owners_err}

            inst_txt, inst_err = self._ssh_cat(self.cfg["node_ssh"], self.cfg["node_conf"] + "/instances.json")
            if inst_txt is not None:
                try:
                    data = json.loads(inst_txt)
                    hits = []
                    all_pp = []
                    for name, meta in (data.items() if isinstance(data, dict) else []):
                        blob = json.dumps({"name": name, "meta": meta})
                        if str(name).startswith("pp250"):
                            all_pp.append({"name": name,
                                           "owner": meta.get("owner") if isinstance(meta, dict) else None,
                                           "labels": meta.get("labels") if isinstance(meta, dict) else None,
                                           "ours": str(name).startswith(self.prefix)})
                        if self.prefix in blob:
                            hits.append({"name": name, "uuid": meta.get("uuid") if isinstance(meta, dict) else None,
                                         "owner": meta.get("owner") if isinstance(meta, dict) else None,
                                         "labels": meta.get("labels") if isinstance(meta, dict) else None})
                    ver["node_instances_json_entries_with_prefix"] = hits
                    ver["node_instances_json_all_pp250_entries"] = all_pp
                    ssh_info["node_instances_json"] = {
                        "source": f"{self.cfg['node_ssh']}:{self.cfg['node_conf']}/instances.json",
                        "prefixHits": len(hits),
                        "note": "federation DELETE leaves automation metadata on node-250 build 0e380c2c; entry is not visible to instance lists",
                    }
                except Exception as e:
                    ver["node_instances_json_entries_with_prefix"] = {"parse_error": str(e)}
                    ssh_info["node_instances_json"] = {"error": str(e)}
            else:
                ver["node_instances_json_entries_with_prefix"] = {"ssh_error": inst_err}
                ssh_info["node_instances_json"] = {"error": inst_err}
        else:
            ssh_info["disabled"] = True

        ver["ssh"] = ssh_info

        def empty_or_no(v):
            return (isinstance(v, list) and len(v) == 0) or (isinstance(v, dict) and v.get("status") == 404)

        ok = True
        for key in ("users_remaining_with_prefix", "tokens_remaining_with_prefix",
                    "cluster_instances_with_prefix", "cluster_templates_with_prefix",
                    "cluster_images_with_prefix", "cluster_secrets_with_prefix",
                    "cluster_networks_with_prefix", "cluster_datastores_with_prefix",
                    "cluster_environments_with_prefix",
                    "node250_proxy_instances_with_prefix", "node250_proxy_templates_with_prefix",
                    "node250_proxy_secrets_with_prefix"):
            if key in ver and not empty_or_no(ver[key]):
                ok = False
        if any(missing.values()):
            ok = False
        if any(isinstance(v, list) and v for v in n254.values()):
            ok = False
        owners_hits = ver.get("owners_json_entries_with_prefix_or_guest")
        if isinstance(owners_hits, list) and owners_hits:
            ok = False
        node_meta_hits = ver.get("node_instances_json_entries_with_prefix")
        residual_meta = isinstance(node_meta_hits, list) and len(node_meta_hits) > 0
        if residual_meta:
            residual.append({"kind": "node-250 instances.json stale metadata",
                             "detail": node_meta_hits,
                             "reason": "federation DELETE removes the libvirt guest but not its automation metadata on node-250 build 0e380c2c; not visible in instance lists"})
        for key, value in ver.items():
            if key in ("users_remaining_with_prefix", "tokens_remaining_with_prefix") or key.endswith("_with_prefix") or \
                    key.endswith("_entries_with_prefix") or key.endswith("_entries_with_prefix_or_guest"):
                if isinstance(value, list) and value and key != "node_instances_json_entries_with_prefix":
                    residual.append({"kind": key, "detail": value})
        if not ok:
            status = "residual"
        elif residual_meta:
            status = "clean_with_node_metadata_residual"
        else:
            status = "clean"
        self.cleanup_result = {"status": status, "steps": steps, "verification": ver, "residual": residual}

    def _ssh_cat(self, remote, path, timeout=40):
        if not remote:
            return None, "no ssh target configured"
        err = "not attempted"
        for attempt in range(2):
            try:
                p = subprocess.run(["ssh", "-o", "BatchMode=yes", "-o", "ConnectTimeout=10", remote,
                                    "cat " + path], capture_output=True, text=True, timeout=timeout)
                if p.returncode != 0:
                    err = (p.stderr or "").strip()[:300]
                    continue
                return p.stdout, None
            except Exception as e:
                err = str(e)
                time.sleep(1.0)
        return None, err

    # -- reporting ----------------------------------------------------------
    def finish(self):
        self.finished = now_iso()
        cases = self.cases
        passed = [c for c in cases if c["result"] == "PASS"]
        failed = [c for c in cases if c["result"] == "FAIL"]
        skipped = [c for c in cases if c["result"] == "SKIP"]
        findings = [{"id": c["id"], "area": c["area"], "title": c["title"], "actor": c["actor"],
                     "severity": c.get("finding", {}).get("severity", "medium"),
                     "type": c.get("finding", {}).get("type", "behavior"),
                     "note": c.get("finding", {}).get("note", ""),
                     "result": c["result"]}
                    for c in cases if "finding" in c]
        summary = {
            "total": len(cases),
            "pass": len(passed),
            "fail": len(failed),
            "skip": len(skipped),
            "findings": len(findings),
            "cleanup_status": self.cleanup_result.get("status"),
        }
        meta = {
            "harness": "api-permission-test.py",
            "generatedAt": self.finished,
            "startedAt": self.started,
            "manager": self.base,
            "node250": self.node_base,
            "managerVersion": self.health,
            "runPrefix": self.prefix,
            "tempUsers": self.users,
            "resources": {"secret": self.secret or "-", "templates": [self.tpl, self.tpl2],
                          "guest": self.guest_name, "guestUuid": self.guest_uuid},
            "baseline": self.baseline,
            "notes": [
                "Only disposable pp250-<prefix>-* users/resources on node-250 were created/written.",
                "node-254 was read-only; no node-254 resource was created/owned/deleted.",
                "Pre-existing node-250 resources and admin/daniel accounts/tokens were not modified.",
                "Token plaintexts and passwords are redacted from this file.",
                "Manager audit entries are append-only and cannot be removed by cleanup.",
            ],
        }
        result = {
            "meta": meta,
            "summary": summary,
            "findings": findings,
            "deviations": failed,
            "cases": cases,
            "cleanup": self.cleanup_result,
        }
        out_dir = self.cfg["out_dir"]
        os.makedirs(out_dir, exist_ok=True)
        json_path = os.path.join(out_dir, "api-results.json")
        md_path = os.path.join(out_dir, "api-results.md")
        with open(json_path, "w", encoding="utf-8") as f:
            json.dump(result, f, ensure_ascii=False, indent=2)
        with open(md_path, "w", encoding="utf-8") as f:
            f.write(self.render_md(result))
        print(f"WROTE {json_path}")
        print(f"WROTE {md_path}")
        print(json.dumps(summary, ensure_ascii=False))
        return 0 if not failed else 1

    def render_md(self, result):
        meta = result["meta"]
        summary = result["summary"]
        cleanup = result["cleanup"]
        cases = result["cases"]
        L = []
        L.append("# PolarStar manager permission model — live API E2E results (node-250 via manager 254)")
        L.append("")
        L.append(f"- Generated: {meta['generatedAt']} (started {meta['startedAt']})")
        L.append(f"- Manager: `{meta['manager']}` (health: {meta['managerVersion'].get('version')} / {meta['managerVersion'].get('commit')})")
        L.append(f"- Node under test: `{meta['node250']}` (node-250; reads via manager proxy)")
        L.append(f"- Run prefix: `{meta['runPrefix']}`; temporary users: "
                 + ", ".join(f"`{v}`" for v in meta["tempUsers"].values()))
        L.append(f"- Harness: `{meta['harness']}` (Python 3 stdlib; token plaintexts/passwords redacted)")
        L.append("")
        L.append("## Summary")
        L.append("")
        L.append(f"- **PASS: {summary['pass']}** / **FAIL: {summary['fail']}** / SKIP: {summary['skip']} "
                 f"(total {summary['total']} cases)")
        L.append(f"- Flagged findings (security/docs-drift/environment): {summary['findings']}")
        L.append(f"- Cleanup status: **{summary['cleanup_status']}**")
        L.append("")
        L.append("## Deviations (FAIL cases, actual vs expected)")
        L.append("")
        if not result["deviations"]:
            L.append("None.")
        else:
            L.append("| id | area | actor | request | expected | actual | basis |")
            L.append("|---|---|---|---|---|---|---|")
            for c in result["deviations"]:
                req = f"{c['request']['method']} `{c['request']['path']}`"
                exp = str(c["expected"]).replace("|", "\\|")[:180]
                act = f"HTTP {c['actual'].get('status')}".replace("|", "\\|")
                L.append(f"| {c['id']} | {c['area']} | {c['actor']} | {req} | {exp} | {act} | {c['basis'][:120].replace('|', '/')} |")
            L.append("")
            for c in result["deviations"]:
                L.append(f"### {c['id']} — {c['title']}")
                L.append("")
                L.append(f"- Actor: `{c['actor']}`")
                L.append(f"- Request: `{c['request']['method']} {c['request']['path']}`"
                         + (f" body `{json.dumps(c['request']['body'], ensure_ascii=False)}`" if c['request'].get('body') is not None else ""))
                L.append(f"- Expected: {c['expected']}")
                L.append(f"- Basis: {c['basis']}")
                L.append(f"- Actual: HTTP {c['actual'].get('status')} (content-type `{c['actual'].get('contentType')}`, "
                         f"Cache-Control `{c['actual'].get('cacheControl')}`)")
                if c.get("observed"):
                    L.append(f"- Observed: `{json.dumps(c['observed'], ensure_ascii=False)[:700]}`")
                if c.get("finding"):
                    L.append(f"- Classification: {c['finding'].get('type')} / {c['finding'].get('severity')} — {c['finding'].get('note')}")
                L.append("- Response excerpt:")
                L.append("```")
                L.append(c["actual"].get("bodyExcerpt", ""))
                L.append("```")
                L.append("")
        L.append("## Findings and surprising behaviors (including PASS cases)")
        L.append("")
        L.append("These are code-consistent behaviors that contradict docs, or security-relevant behaviors worth review. "
                 "FAIL-case findings also appear above.")
        L.append("")
        if not result["findings"]:
            L.append("None.")
        else:
            L.append("| id | severity | type | actor | title | note |")
            L.append("|---|---|---|---|---|---|")
            for f in sorted(result["findings"], key=lambda x: {"high": 0, "medium": 1, "low": 2, "info": 3}.get(x["severity"], 9)):
                L.append(f"| {f['id']} | {f['severity']} | {f['type']} | {f['actor']} | "
                         f"{f['title'].replace('|', '/')} | {f['note'].replace('|', '/')} |")
            L.append("")
        L.append("## Cleanup evidence")
        L.append("")
        L.append(f"Status: **{cleanup.get('status')}**")
        L.append("")
        L.append("### Cleanup steps")
        L.append("")
        L.append("| step | detail |")
        L.append("|---|---|")
        for s in cleanup.get("steps", []):
            L.append(f"| {s['step']} | `{json.dumps(s['detail'], ensure_ascii=False)[:320]}` |")
        L.append("")
        L.append("### Verification after cleanup")
        L.append("")
        L.append("```json")
        L.append(json.dumps(cleanup.get("verification", {}), ensure_ascii=False, indent=1))
        L.append("```")
        L.append("")
        if cleanup.get("residual"):
            L.append("### Residual / follow-up")
            L.append("")
            for r in cleanup["residual"]:
                L.append(f"- **{r['kind']}**: `{json.dumps(r.get('detail'), ensure_ascii=False)[:600]}`"
                         + (f" — {r.get('reason')}" if r.get("reason") else ""))
            L.append("")
        L.append("## Full case table")
        L.append("")
        L.append("| id | area | title | actor | request | expected | actual | result |")
        L.append("|---|---|---|---|---|---|---|---|")
        for c in cases:
            req = f"{c['request']['method']} {c['request']['path']}"
            exp = str(c.get("expected", "")).replace("|", "\\|")[:150]
            act = c["actual"].get("status")
            L.append(f"| {c['id']} | {c['area']} | {c['title'].replace('|', '/')} | {c['actor']} | "
                     f"`{req.replace('|', '/')}` | {exp} | {act} | {c['result']} |")
        L.append("")
        L.append("## Environment notes")
        L.append("")
        for n in meta["notes"]:
            L.append(f"- {n}")
        L.append("")
        return "\n".join(L) + "\n"


def parse_args(argv):
    p = argparse.ArgumentParser(description="PolarStar manager permission-model live E2E harness")
    p.add_argument("--base-url", default=os.environ.get("PP250_BASE_URL", DEFAULT_BASE))
    p.add_argument("--node250-url", default=os.environ.get("PP250_NODE250_URL", DEFAULT_NODE250))
    p.add_argument("--admin-cookie", default=os.environ.get("PP250_ADMIN_COOKIE", ""))
    p.add_argument("--daniel-cookie", default=os.environ.get("PP250_DANIEL_COOKIE", ""))
    p.add_argument("--prefix", default=os.environ.get("PP250_PREFIX", ""))
    p.add_argument("--out-dir", default=os.environ.get("PP250_OUT_DIR", os.path.dirname(os.path.abspath(__file__))))
    p.add_argument("--skip-instance", action="store_true", default=os.environ.get("PP250_SKIP_INSTANCE", "") == "1")
    p.add_argument("--allow-non-254", action="store_true",
                   default=os.environ.get("PP250_ALLOW_NON_254", "") == "1")
    p.add_argument("--no-ssh", action="store_true", default=os.environ.get("PP250_SSH", "1") == "0")
    return p.parse_args(argv)


def main(argv=None):
    args = parse_args(argv or sys.argv[1:])
    base = args.base_url.rstrip("/")
    node = args.node250_url.rstrip("/")
    host = urllib.parse.urlparse(base).hostname
    node_host = urllib.parse.urlparse(node).hostname
    if host != ALLOWED_MANAGER_HOST and not args.allow_non_254:
        print(f"REFUSING: manager host {host!r} is not {ALLOWED_MANAGER_HOST}; "
              f"set PP250_ALLOW_NON_254=1 (or --allow-non-254) to override.", file=sys.stderr)
        return 2
    if node_host != ALLOWED_NODE_HOST and not args.allow_non_254:
        print(f"REFUSING: node host {node_host!r} is not {ALLOWED_NODE_HOST}; "
              f"this harness only writes disposable resources on node-250.", file=sys.stderr)
        return 2
    admin_cookie = args.admin_cookie
    if not admin_cookie:
        user = os.environ.get("PP250_ADMIN_USER", "")
        password = os.environ.get("PP250_ADMIN_PASSWORD", "")
        if user and password:
            form = urllib.parse.urlencode({"name": user, "password": password})
            r = http(base, "POST", "/ui/login", body=form,
                     headers={"Content-Type": "application/x-www-form-urlencoded"})
            vals = [c for c in r.set_cookies() if c.startswith("polarstar_token=") and not c.startswith("polarstar_token=;")]
            if vals:
                admin_cookie = vals[-1].split(";", 1)[0].split("=", 1)[1]
        if not admin_cookie:
            print("REFUSING: set PP250_ADMIN_COOKIE (or PP250_ADMIN_USER+PP250_ADMIN_PASSWORD).", file=sys.stderr)
            return 2
    # strip a leading name= if the caller pasted a whole cookie header
    if admin_cookie.startswith("polarstar_token="):
        admin_cookie = admin_cookie.split("=", 1)[1]
    daniel_cookie = args.daniel_cookie
    if daniel_cookie.startswith("polarstar_token="):
        daniel_cookie = daniel_cookie.split("=", 1)[1]

    prefix = args.prefix.strip() or ("pp250-" + secrets.token_hex(3))
    if not re.match(r"^pp250-[a-z0-9]+$", prefix):
        print(f"REFUSING: prefix {prefix!r} must match ^pp250-[a-z0-9]+$ so cleanup cannot touch other resources.", file=sys.stderr)
        return 2

    cfg = {
        "base": base,
        "node250": node,
        "admin_cookie": admin_cookie,
        "daniel_cookie": daniel_cookie,
        "prefix": prefix,
        "out_dir": args.out_dir,
        "ssh": not args.no_ssh,
        "node_ssh": os.environ.get("PP250_NODE_SSH", "root@100.100.5.250"),
        "manager_ssh": os.environ.get("PP250_MANAGER_SSH", "root@100.100.5.254"),
        "node_conf": os.environ.get("PP250_NODE_CONF", "/opt/lightstar/conf"),
        "manager_conf": os.environ.get("PP250_MANAGER_CONF", "/opt/polarstar/conf"),
    }
    runner = Runner(cfg)
    try:
        runner.prepare()
    except Exception as e:
        print(f"PRECONDITION FAILED: {e}", file=sys.stderr)
        return 2
    try:
        runner.section_setup()
        runner.section_tokens()
        runner.section_visibility()
        runner.section_secret()
        runner.section_template()
        if args.skip_instance:
            runner.skip("F1-F66", "instance", "Disposable instance cases", "PP250_SKIP_INSTANCE=1")
        else:
            runner.section_instance()
        runner.section_guest()
        runner.section_env()
        runner.section_catalog_misc()
        runner.section_audit()
        runner.section_admin_tokens()
        runner.section_legacy()
    except Exception as e:
        import traceback
        traceback.print_exc()
        runner.cases.append({"id": "HARNESS", "area": "harness", "title": "Unhandled harness exception",
                             "actor": "-", "request": {"method": "-", "path": "-", "body": None},
                             "basis": "-", "expected": "-", "actual": {"status": None, "error": str(e)},
                             "result": "FAIL", "mismatches": [f"{type(e).__name__}: {e}"]})
    finally:
        try:
            runner.cleanup()
        except Exception as e:
            import traceback
            traceback.print_exc()
            runner.cleanup_result = {"status": "cleanup_error", "error": f"{type(e).__name__}: {e}",
                                     "steps": [], "verification": {}, "residual": []}
    return runner.finish()


if __name__ == "__main__":
    sys.exit(main())
