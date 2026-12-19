#!/usr/bin/env python3
"""PolarStar guest / admin / permission-group / resource-owner live tests.

Runs against a running PolarStar manager and exercises the permission model
through the same HTTP API the dashboard and starctl use:

  admin       administrator session and admin-scope token surface
  guest       password guest session: readable views, own token, Codex auth,
              environment and catalog self-service, denied other writes and
              admin APIs
  groups      token permission groups: expansion, scope validation, per-account
              Codex auth rules and gates
  owner       resource ownership: owner/public visibility, transfer and write rules
              (secret, template, disposable guest, plus read-only network/datastore checks)

The script creates uniquely named temporary manager users, tokens and (on the
selected node) a deploy key, a template and a disposable guest. Everything it
creates is removed again unless POLARSTAR_KEEP=1. Existing resources are only
read (except checking that non-owner writes are denied), and node-254 is never
the target unless POLARSTAR_NODE says so.

Auth (one of):
  POLARSTAR_COOKIE=<polarstar_token session value>   administrator session cookie
  POLARSTAR_TOKEN=<admin-scope bearer token>
  POLARSTAR_USER=admin POLARSTAR_PASSWORD=<password>

Other environment:
  POLARSTAR_URL=https://127.0.0.1:10011   manager base URL
  POLARSTAR_NODE=node-250                 target node for resources
  POLARSTAR_TEST_IMAGE=jammy              image used by the temporary template;
                                          by default the first image on the node
  POLARSTAR_AREAS=admin,guest,groups,owner  subset of areas to run
  POLARSTAR_SKIP_INSTANCE=1               skip the disposable guest owner cases
  POLARSTAR_INSECURE=0                    verify TLS (default 1: self-signed lab certs)
  POLARSTAR_KEEP=1                        leave temporary users/tokens/resources
  POLARSTAR_STRICT=1                      count known-gap failures as failures
  POLARSTAR_PREFIX=pp-abc123              temp name prefix (default random)
  POLARSTAR_TIMEOUT=30                    per-request timeout (seconds)
  POLARSTAR_RESULTS=/path/results.json    optional machine-readable result file

The checks encode the permission model including the 2026-12-18 fixes, the
2026-12-19 guest-token policy and the 2026-12-19 per-account Codex auth model:
an admin-owned cluster-read token cannot use legacy /api/user or mint tokens,
node service-token metadata follows node visibility, proxy collection GET (even
with ?name=) is rejected, and public guests are read-only for non-owners.
Manager guest-owned tokens are limited to the env-automation, owner-admin and
cluster-read permission groups (or fine scopes drawn from them): cluster-write,
cluster:rw and admin are refused with 422 invalid_token on both POST
/api/v1/token and POST /api/user/{name}/token. Auth-time rejection of
pre-existing guest tokens carrying those scopes is covered by the Go tests (the
live suite cannot mint them through the API). Cluster-write endpoint coverage
therefore uses the admin-owned admin_crw token.

Manager guest token self-service (2026-12-19): on the PolarStar manager only, a
guest password session may list/create/revoke tokens owned by itself with any
guest-allowed preset, and a guest token may additionally only mint tokens whose
scopes are a subset of its own. A guest can never target another account with
?user=, and the node listener keeps token management administrator-only.
Admin-owned tokens without the admin scope stay 403; the legacy
/api/user/{name}/token* routes stay admin-only.

The Codex/DeepSeek/codex-lb agent credentials are stored per owner account (no
admin fallback): a fresh guest has an empty record; on the PolarStar manager a
guest password session and a guest token with env:rw or catalog:rw may
read/write/clear/export/download their own record, cluster:r and catalog:r
tokens read own status only, admin identities (admin session, or admin-owned
token with the admin scope) may target another owner with ?user=<owner>, and a
guest may never target another account. On the manager, guest password sessions
also create/manage/delete their own environments and catalog resources (the
live suite covers deploy-key create/read/own/delete, environment-create and
catalog-copy authorization, and the admin-only node proxy; full environment and
template create/delete are covered by Go and browser tests); the node listener
keeps Codex auth and catalog management to administrators and scoped tokens
(guest password sessions are covered by the Go tests). The suite's
cross-account checks only touch the temporary guest users' records and verify
admin's own status is unchanged.
The known-gap reporting machinery remains for future documented gaps
(known_gap="..." marks a check as KNOWN-FAIL; POLARSTAR_STRICT=1 counts them).
"""
from __future__ import annotations

import json
import os
import re
import secrets
import ssl
import sys
import time
import urllib.error
import urllib.parse
import urllib.request

DEFAULT_URL = "https://127.0.0.1:10011"
EXCERPT = 220


class Response:
    def __init__(self, status, text, headers):
        self.status = status
        self.text = text
        self.headers = headers
        self.json = None
        try:
            self.json = json.loads(text)
        except Exception:
            pass

    def items(self):
        if isinstance(self.json, dict):
            value = self.json.get("items")
            if isinstance(value, list):
                return value
        return []

    def names(self):
        out = []
        for item in self.items():
            if isinstance(item, dict):
                value = item.get("name")
                if value is None:
                    value = item.get("uuid", "")
                out.append(str(value))
        return out

    def pairs(self):
        out = []
        for item in self.items():
            if isinstance(item, dict):
                out.append("%s:%s" % (item.get("node", ""), item.get("name", "")))
        return out

    def short(self):
        return " ".join(self.text.split())[:EXCERPT]


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


class Suite:
    def __init__(self):
        self.base = os.environ.get("POLARSTAR_URL", DEFAULT_URL).rstrip("/")
        self.insecure = os.environ.get("POLARSTAR_INSECURE", "1") != "0"
        self.timeout = float(os.environ.get("POLARSTAR_TIMEOUT", "30"))
        self.node = os.environ.get("POLARSTAR_NODE", "node-250").strip()
        self.areas = [
            a.strip() for a in os.environ.get("POLARSTAR_AREAS", "admin,guest,groups,owner").split(",")
            if a.strip() in ("admin", "guest", "groups", "owner")
        ]
        self.prefix = os.environ.get("POLARSTAR_PREFIX") or ("pp-" + secrets.token_hex(3))
        self.keep = os.environ.get("POLARSTAR_KEEP", "0") == "1"
        self.strict = os.environ.get("POLARSTAR_STRICT", "0") == "1"
        self.skip_instance = os.environ.get("POLARSTAR_SKIP_INSTANCE", "0") == "1"
        self.results_path = os.environ.get("POLARSTAR_RESULTS", "").strip()
        self.spec_image = os.environ.get("POLARSTAR_TEST_IMAGE", "").strip()
        ctx = ssl._create_unverified_context() if self.insecure else ssl.create_default_context()
        self.opener = urllib.request.build_opener(urllib.request.HTTPSHandler(context=ctx), NoRedirect())

        self.admin_headers = {}
        self.users = {}
        self.sessions = {}     # bob_sess / carol_sess -> session cookie value
        self.tokens = {}       # label -> creation response data (token, id, scopes, groups, user)
        self.token_ids = []    # every token id created for cleanup
        self.checks = []
        self.created = {
            "secret": "",
            "secret_deleted": False,
            "template": "",
            "template_deleted": False,
            "guest_uuid": "",
            "guest_name": "",
            "guest_deleted": False,
            "image": "",
        }
        self.setup_notes = []
        self.cleanup_notes = []
        self.residual = []

    # -- low level ---------------------------------------------------------
    def request(self, method, path, actor="admin", body=None, form=None, headers=None, timeout=None):
        url = self.base + path
        data = None
        hdrs = {"Accept": "application/json"}
        if actor != "anon":
            hdrs.update(self.actor_headers(actor))
        if body is not None:
            data = json.dumps(body).encode()
            hdrs["Content-Type"] = "application/json"
        elif form is not None:
            data = urllib.parse.urlencode(form).encode()
            hdrs["Content-Type"] = "application/x-www-form-urlencoded"
        if headers:
            hdrs.update(headers)
        req = urllib.request.Request(url, data=data, method=method, headers=hdrs)
        last = None
        for attempt in range(2):
            try:
                resp = self.opener.open(req, timeout=timeout or self.timeout)
                return Response(resp.getcode(), resp.read().decode("utf-8", "replace"), resp.headers)
            except urllib.error.HTTPError as err:
                return Response(err.code, err.read().decode("utf-8", "replace"), err.headers)
            except (urllib.error.URLError, ConnectionError, TimeoutError) as err:
                last = err
                if attempt == 0:
                    time.sleep(0.5)
        raise SystemExit("polarstar-permission: request failed: %s %s: %s" % (method, path, last))

    def actor_headers(self, actor):
        if actor == "admin":
            return dict(self.admin_headers)
        if actor in self.sessions:
            return {"Cookie": "polarstar_token=" + self.sessions[actor]}
        if actor in self.tokens:
            return {"Authorization": "Bearer " + self.tokens[actor]["token"]}
        raise SystemExit("polarstar-permission: unknown actor %r" % actor)

    def login(self, user, password):
        r = self.request("POST", "/ui/login", actor="anon", form={"name": user, "password": password})
        cookies = r.headers.get_all("Set-Cookie") if r.headers else None
        for cookie in cookies or []:
            m = re.match(r"\s*polarstar_token=([^;]+)", cookie)
            if m and m.group(1) and m.group(1) != '""':
                return m.group(1)
        return ""

    # -- recording ---------------------------------------------------------
    def record(self, area, desc, ok, detail="", response=None, known_gap="", sensitive=False):
        entry = {
            "area": area, "desc": desc, "ok": bool(ok), "detail": detail,
            "known_gap": known_gap, "status": response.status if response is not None else None,
            "path": None,
        }
        if response is not None and not sensitive and not ok:
            entry["response"] = response.short()
        self.checks.append(entry)
        prefix = "PASS" if ok else ("KNOWN-FAIL" if known_gap else "FAIL")
        line = "%-10s [%s] %s" % (prefix, area, desc)
        if detail:
            line += " (%s)" % detail
        if known_gap and not ok:
            line += " | known gap: %s" % known_gap
        print(line, flush=True)
        return entry

    def check(self, area, desc, method, path, actor="admin", expected=200, body=None,
              predicate=None, known_gap="", sensitive=False, headers=None):
        r = self.request(method, path, actor=actor, body=body, headers=headers)
        ok = r.status in (expected if isinstance(expected, (tuple, list, set)) else (expected,))
        detail = "status=%s want=%s" % (r.status, expected)
        if ok and predicate is not None:
            try:
                result = predicate(r)
            except Exception as exc:  # a predicate bug is a test failure, not a crash
                result = (False, "predicate error: %s" % exc)
            if isinstance(result, tuple):
                ok, extra = result
            else:
                ok, extra = bool(result), ""
            if extra:
                detail += " " + str(extra)
        entry = self.record(area, desc, ok, detail, r, known_gap, sensitive)
        entry["method"] = method
        entry["path"] = path
        entry["actor"] = actor
        return r

    def local(self, area, desc, ok, detail="", known_gap=""):
        self.record(area, desc, ok, detail, None, known_gap)

    def skip(self, area, desc, reason):
        print("SKIP       [%s] %s (%s)" % (area, desc, reason), flush=True)
        self.checks.append({"area": area, "desc": desc, "ok": True, "skipped": True, "detail": reason})

    # -- setup -------------------------------------------------------------
    def setup_auth(self):
        cookie = os.environ.get("POLARSTAR_COOKIE", "").strip()
        token = os.environ.get("POLARSTAR_TOKEN", "").strip()
        if cookie:
            if cookie.startswith("polarstar_token="):
                cookie = cookie.split("=", 1)[1]
            self.admin_headers = {"Cookie": "polarstar_token=" + cookie}
        elif token:
            self.admin_headers = {"Authorization": "Bearer " + token}
        else:
            user = os.environ.get("POLARSTAR_USER", "admin")
            password = os.environ.get("POLARSTAR_PASSWORD", "")
            if not password:
                raise SystemExit("polarstar-permission: set POLARSTAR_COOKIE, POLARSTAR_TOKEN or POLARSTAR_PASSWORD")
            value = self.login(user, password)
            if not value:
                raise SystemExit("polarstar-permission: manager login failed for %r" % user)
            self.admin_headers = {"Cookie": "polarstar_token=" + value}

    def setup(self):
        self.setup_auth()
        health = self.request("GET", "/api/health", actor="anon")
        if health.status != 200:
            raise SystemExit("polarstar-permission: manager health returned %s" % health.status)
        me = self.request("GET", "/api/me")
        if me.status != 200 or (me.json or {}).get("type") != "admin":
            raise SystemExit("polarstar-permission: auth is not a manager administrator session/token")
        node = self.request("GET", "/api/v1/nodes/" + urllib.parse.quote(self.node))
        if node.status != 200:
            raise SystemExit("polarstar-permission: node %r not found (HTTP %s)" % (self.node, node.status))

        for key in ("bob", "carol"):
            name = self.prefix + "-" + key
            password = "Pp-" + secrets.token_hex(6) + "!x"
            r = self.request("POST", "/api/user", body={"name": name, "type": "guest", "password": password})
            if r.status not in (200, 201):
                raise SystemExit("polarstar-permission: cannot create temp user %s: HTTP %s %s" % (name, r.status, r.short()))
            self.users[key] = {"name": name, "password": password}

        for key in ("bob", "carol"):
            value = self.login(self.users[key]["name"], self.users[key]["password"])
            if not value:
                raise SystemExit("polarstar-permission: temp login failed for %s" % self.users[key]["name"])
            self.sessions[key + "_sess"] = value

        specs = [
            ("bob_oa", "bob", ["owner-admin"]),
            ("bob_ea", "bob", ["env-automation"]),
            ("bob_cr", "bob", ["cluster-read"]),
            ("bob_catr", "bob", ["catalog:r"]),
            ("bob_catw", "bob", ["catalog:rw"]),
            ("bob_img", "bob", ["image:rw"]),
            ("bob_guest", "bob", ["guest:rw"]),
            ("bob_net", "bob", ["network:rw"]),
            ("bob_env", "bob", ["env:rw"]),
            ("bob_def", "bob", []),
            ("carol_oa", "carol", ["owner-admin"]),
            ("admin_cr", "admin", ["cluster:r"]),
            ("admin_crw", "admin", ["cluster-write"]),
            ("admin_admin", "admin", ["admin"]),
        ]
        for label, owner, scopes in specs:
            name = self.prefix + "-" + label.replace("_", "-")
            owner_name = self.users[owner]["name"] if owner in self.users else "admin"
            payload = {"name": name, "user": owner_name, "scopes": scopes, "expires": "2h"}
            r = self.request("POST", "/api/v1/token", body=payload)
            data = r.json or {}
            if r.status != 201 or not data.get("token"):
                raise SystemExit("polarstar-permission: setup token %s failed: HTTP %s %s" % (label, r.status, r.short()))
            self.tokens[label] = {
                "name": data.get("name", name), "id": data.get("id", ""), "token": data.get("token", ""),
                "scopes": data.get("scopes", []), "groups": data.get("groups", []), "user": data.get("user", owner_name),
            }
            if data.get("id"):
                self.token_ids.append(data["id"])

        # Discover an image for the temporary template unless one was supplied.
        if self.spec_image:
            self.created["image"] = self.spec_image
        else:
            images = self.request("GET", "/api/v1/cluster/images?limit=500&fresh=true").items()
            ours = [i for i in images if i.get("node") == self.node]
            preferred = [i for i in ours if i.get("name") == "jammy"] or \
                        [i for i in ours if str(i.get("osFamily", "")).lower() in ("linux", "ubuntu", "debian")]
            pick = (preferred or ours)[0] if (preferred or ours) else None
            if pick:
                self.created["image"] = str(pick.get("name", ""))

    def admin_list(self, kind):
        return self.request("GET", "/api/v1/cluster/%s?limit=500&fresh=true" % kind).items()

    def node_visible(self, actor):
        r = self.request("GET", "/api/v1/nodes", actor=actor)
        if r.status != 200:
            return False
        return any(isinstance(i, dict) and i.get("name") == self.node for i in r.items())

    # -- admin area --------------------------------------------------------
    def area_admin(self):
        A = "admin"
        self.check(A, "anonymous manager health is public", "GET", "/api/health", "anon", 200)
        self.check(A, "anonymous API request is rejected", "GET", "/api/v1/nodes", "anon", 401)
        self.check(A, "admin session reports type=admin", "GET", "/api/me", "admin", 200,
                   predicate=lambda r: ((r.json or {}).get("type") == "admin", "type=%s" % (r.json or {}).get("type")))
        self.check(A, "admin lists manager users", "GET", "/api/user", "admin", 200,
                   predicate=lambda r: (any(u.get("name") == "admin" for u in r.items()), "users=%d" % len(r.items())))
        self.check(A, "admin lists manager tokens without plaintext", "GET", "/api/v1/token", "admin", 200,
                   predicate=lambda r: (all("token" not in t for t in r.items()), "tokens=%d" % len(r.items())))
        self.check(A, "admin reads manager audit", "GET", "/api/audit?limit=1", "admin", 200)
        self.check(A, "admin sees the registered target node", "GET", "/api/v1/nodes", "admin", 200,
                   predicate=lambda r: (self.node in r.names(), "nodes=%s" % ",".join(r.names())))
        self.check(A, "admin lists cluster instances", "GET", "/api/v1/cluster/instances?limit=500&fresh=true", "admin", 200)
        self.check(A, "admin reads node service token metadata", "GET",
                   "/api/v1/nodes/%s/token" % self.node, "admin", 200,
                   predicate=lambda r: (bool((r.json or {}).get("scopes")) and "lst_" not in r.text,
                                        "scopes=%s" % len((r.json or {}).get("scopes") or [])))
        self.check(A, "admin proxies node federation facts", "GET",
                   "/api/v1/nodes/%s/proxy/api/v1/node/facts" % self.node, "admin", 200)
        self.check(A, "admin proxies a node collection read", "GET",
                   "/api/v1/nodes/%s/proxy/api/v1/secret" % self.node, "admin", 200)
        self.check(A, "admin-scope token manages users", "GET", "/api/user", "admin_admin", 200)
        self.check(A, "admin-scope token lists tokens", "GET", "/api/v1/token", "admin_admin", 200)
        self.check(A, "admin-scope token proxies node legacy API", "GET",
                   "/api/v1/nodes/%s/proxy/api/instance" % self.node, "admin_admin", 200)
        # Admin-session proxy to node legacy resources uses the node service
        # token, whose scopes map onto the legacy resource prefixes.
        for kind in ("instance", "network", "datastore", "hyper"):
            self.check(A, "admin proxies node legacy %s via the service token" % kind, "GET",
                       "/api/v1/nodes/%s/proxy/api/%s" % (self.node, kind), "admin", 200)
        # Node user/audit legacy paths need admin scope, which the node service
        # token does not carry; the proxy must not be an admin bypass.
        for kind in ("user", "audit"):
            self.check(A, "admin proxy to node legacy %s is denied for the service token" % kind, "GET",
                       "/api/v1/nodes/%s/proxy/api/%s" % (self.node, kind), "admin", 502,
                       predicate=lambda r: ((r.json or {}).get("error", {}).get("code") == "node_auth",
                                            "code=%s" % (r.json or {}).get("error", {}).get("code")))

    # -- guest area --------------------------------------------------------
    def area_guest(self):
        G = "guest"
        u_bob = self.users["bob"]["name"]
        bob_sess, carol_sess = "bob_sess", "carol_sess"
        self.check(G, "guest session reports type=guest and no scopes", "GET", "/api/me", bob_sess, 200,
                   predicate=lambda r: ((r.json or {}).get("type") == "guest" and not (r.json or {}).get("scopes"),
                                        "type=%s scopes=%s" % ((r.json or {}).get("type"), (r.json or {}).get("scopes"))))
        reads = [
            ("nodes", "/api/v1/nodes"),
            ("instances", "/api/v1/cluster/instances?limit=500&fresh=true"),
            ("templates", "/api/v1/cluster/templates?limit=500&fresh=true"),
            ("images", "/api/v1/cluster/images?limit=500&fresh=true"),
            ("secrets", "/api/v1/cluster/secrets?limit=500&fresh=true"),
            ("networks", "/api/v1/cluster/networks?limit=500&fresh=true"),
            ("datastores", "/api/v1/cluster/datastores?limit=500&fresh=true"),
            ("environments", "/api/v1/cluster/environments?limit=500&fresh=true"),
            ("tasks", "/api/v1/cluster/tasks"),
        ]
        for kind, path in reads:
            self.check(G, "guest session can read %s" % kind, "GET", path, bob_sess, 200,
                       **({"predicate": lambda r: (
                           any(i.get("name") == self.node for i in r.items()),
                           "nodes=%s" % [i.get("name") for i in r.items()])} if kind == "nodes" else {}))
        writes = [
            ("nodes create", "POST", "/api/v1/nodes", {"name": self.prefix + "-denied"}),
            ("guest create", "POST", "/api/v1/cluster/instances", {"node": self.node}),
            ("network create", "POST", "/api/v1/cluster/networks", {}),
            ("user create", "POST", "/api/user", {"name": self.prefix + "-denied"}),
        ]
        for desc, method, path, body in writes:
            self.check(G, "guest session cannot %s" % desc, method, path, bob_sess, 403, body=body)
        self.check(G, "guest session cannot delete a node", "DELETE",
                   "/api/v1/nodes/%s" % self.node, bob_sess, 403)
        self.check(G, "guest session cannot read users", "GET", "/api/user", bob_sess, 403)
        # A manager guest password session reads, facets and exports only its
        # own audit trail; an explicit ?user=admin cannot widen the scope.
        self.check(G, "guest session reads only its own audit", "GET",
                   "/api/audit?limit=500&user=admin", bob_sess, 200,
                   predicate=lambda r: (all((i.get("user") or "") == u_bob for i in r.items()),
                                        "users=%s" % sorted({(i.get("user") or "") for i in r.items()})))
        self.check(G, "guest session audit meta is scoped to itself", "GET", "/api/audit/meta", bob_sess, 200,
                   predicate=lambda r: ((r.json or {}).get("users") == [u_bob],
                                        "users=%s" % (r.json or {}).get("users")))
        self.check(G, "guest session exports only its own audit", "GET",
                   "/api/audit/export?user=admin", bob_sess, 200,
                   predicate=lambda r: (",admin," not in r.text, "csv contains admin rows"))

        # Manager guest password sessions self-manage their own Codex auth.
        self.check(G, "guest session reads its own empty Codex auth", "GET",
                   "/api/v1/catalog/auth", bob_sess, 200,
                   predicate=lambda r: (
                       not any(((r.json or {}).get(k) or {}).get("configured")
                               for k in ("codex", "deepseek", "codexLb")),
                       "active=%s configured=%s" % (
                           (r.json or {}).get("active"),
                           {k: ((r.json or {}).get(k) or {}).get("configured")
                            for k in ("codex", "deepseek", "codexLb")})))
        self.check(G, "guest session cannot read the admin's Codex auth", "GET",
                   "/api/v1/catalog/auth?user=admin", bob_sess, 403, sensitive=True)

        # Guest self-service tokens: a password guest may list/create/revoke
        # only tokens owned by its own account; it can never target another
        # account or grant admin-only scopes.
        own_token = lambda r: (
            all((t.get("user") == u_bob) for t in r.items()) and
            all("hash" not in t and "token" not in t for t in r.items()),
            "users=%s" % sorted(set(t.get("user") for t in r.items())))
        self.check(G, "guest session lists only its own tokens", "GET", "/api/v1/token",
                   bob_sess, 200, predicate=own_token)
        self.check(G, "guest session cannot list another account's tokens", "GET",
                   "/api/v1/token?user=admin", bob_sess, 403)
        r = self.check(G, "guest session creates its own token", "POST", "/api/v1/token", bob_sess,
                       201, body={"name": self.prefix + "-guest-self-session",
                                  "scopes": ["env-automation"], "expires": "1h"},
                       predicate=lambda r: ((r.json or {}).get("user") == u_bob and
                                            set((r.json or {}).get("scopes") or []) ==
                                            {"catalog:r", "env:rw"},
                                            "user=%s scopes=%s" % ((r.json or {}).get("user"),
                                                                   (r.json or {}).get("scopes"))),
                       sensitive=True)
        created_session_token = (r.json or {}).get("id") if r.status == 201 else ""
        if created_session_token:
            self.token_ids.append(created_session_token)
            self.check(G, "guest session revokes its own token", "DELETE",
                       "/api/v1/token/" + created_session_token, bob_sess, 200)
        self.check(G, "guest session cannot create a token for admin", "POST", "/api/v1/token",
                   bob_sess, 403, body={"name": self.prefix + "-guest-self-admin",
                                        "user": "admin", "scopes": ["env-automation"],
                                        "expires": "1h"}, sensitive=True)
        self.check(G, "guest session cannot create an admin-scope token", "POST", "/api/v1/token",
                   bob_sess, 422, body={"name": self.prefix + "-guest-self-admin-scope",
                                        "scopes": ["admin"], "expires": "1h"},
                   predicate=lambda r: ((r.json or {}).get("error", {}).get("code") == "invalid_token",
                                        "code=%s" % (r.json or {}).get("error", {}).get("code")))
        self.check(G, "guest session cannot use the node proxy", "GET",
                   "/api/v1/nodes/%s/proxy/api/v1/node/facts" % self.node, bob_sess, 403)
        self.check(G, "guest session cannot proxy a collection", "GET",
                   "/api/v1/nodes/%s/proxy/api/v1/secret" % self.node, bob_sess, 403)

        # Manager guest password sessions now create and manage their own
        # environments and catalog resources. Their request reaches validation
        # (permission passes, the empty payload is rejected by the handler) and
        # they can create/manage/delete their own deploy keys through the proxy;
        # other owners' resources and non-catalog proxies stay denied.
        proxy = "/api/v1/nodes/%s/proxy" % self.node
        guest_secret = self.prefix + "-guest-secret"
        self.check(G, "guest session reaches environment create validation", "POST",
                   "/api/v1/cluster/environments", bob_sess, 400, body={})
        self.check(G, "guest session gets not_found deleting a missing environment", "DELETE",
                   "/api/v1/cluster/environments/%s-missing" % self.prefix, bob_sess, 404)
        self.check(G, "guest session gets not_found cloning a missing environment", "POST",
                   "/api/v1/cluster/environments/%s-missing/clone" % self.prefix, bob_sess, 404,
                   body={"name": self.prefix + "-missing-copy"})
        self.check(G, "guest session reaches catalog copy validation", "POST",
                   "/api/v1/cluster/catalog/copy", bob_sess, 422, body={})
        self.check(G, "guest session creates a deploy key through the proxy", "POST",
                   proxy + "/api/v1/secret", bob_sess, 201,
                   body={"name": guest_secret, "type": "ssh_deploy_key"}, sensitive=True)
        self.check(G, "manager records the guest as the secret owner", "GET",
                   "/api/v1/cluster/secrets?limit=500&fresh=true", bob_sess, 200,
                   predicate=lambda r: (any(i.get("node") == self.node and
                                            i.get("name") == guest_secret and
                                            i.get("owner") == u_bob and not i.get("public")
                                            for i in r.items()), "entry=%s" % guest_secret))
        self.check(G, "guest session downloads its own deploy key public key", "GET",
                   proxy + "/api/v1/secret/%s/public-key" % guest_secret, bob_sess, 200,
                   predicate=lambda r: ("ssh-" in r.text, "body=%r" % r.text[:60]),
                   sensitive=True)
        self.check(G, "guest session sets its own secret public", "PUT",
                   "/api/v1/cluster/secrets/%s/owner?node=%s" % (guest_secret, self.node),
                   bob_sess, 200, body={"owner": u_bob, "public": True},
                   predicate=lambda r: ((r.json or {}).get("owner") == u_bob and
                                        (r.json or {}).get("public") is True,
                                        "owner=%s public=%s" % ((r.json or {}).get("owner"),
                                                                (r.json or {}).get("public"))))
        self.check(G, "guest session cannot assign its secret to admin", "PUT",
                   "/api/v1/cluster/secrets/%s/owner?node=%s" % (guest_secret, self.node),
                   bob_sess, 403, body={"owner": "admin", "public": False})
        self.check(G, "guest session cannot read its own private key via the proxy", "GET",
                   proxy + "/api/v1/secret/%s/private-key" % guest_secret, bob_sess, 403,
                   sensitive=True)
        self.check(G, "public secret private key is not readable by another guest", "GET",
                   proxy + "/api/v1/secret/%s/private-key" % guest_secret, carol_sess, 403,
                   sensitive=True)
        self.check(G, "guest session restores its secret private", "PUT",
                   "/api/v1/cluster/secrets/%s/owner?node=%s" % (guest_secret, self.node),
                   bob_sess, 200, body={"owner": u_bob, "public": False})
        admin_secret = next((str(i.get("name")) for i in self.admin_list("secrets")
                             if isinstance(i, dict) and
                             (i.get("owner") or "admin") not in ("", u_bob,
                                                                  self.users["carol"]["name"])), "")
        if admin_secret:
            self.check(G, "guest session cannot delete an admin-owned secret", "DELETE",
                       proxy + "/api/v1/secret/%s" % admin_secret, bob_sess, 404)
        self.check(G, "guest session deletes its own deploy key", "DELETE",
                   proxy + "/api/v1/secret/%s" % guest_secret, bob_sess, 200)
        self.check(G, "the guest-created secret is gone", "GET",
                   "/api/v1/cluster/secrets?limit=500&fresh=true", bob_sess, 200,
                   predicate=lambda r: (guest_secret not in r.names(),
                                        "secret=%s" % (guest_secret in r.names())))

        # Owner/public visibility: a guest never sees another account's private rows.
        for kind in ("templates", "images", "secrets", "networks", "datastores", "instances"):
            admin_items = self.admin_list(kind)
            hidden = set()
            for item in admin_items:
                if not isinstance(item, dict):
                    continue
                owner = str(item.get("owner") or "admin")
                if owner in (self.users["bob"]["name"], self.users["carol"]["name"]):
                    continue
                if item.get("public") is True:
                    continue
                key = str(item.get("name") if item.get("name") is not None else item.get("uuid", ""))
                hidden.add("%s:%s" % (item.get("node", ""), key))
            for actor, who in ((bob_sess, "bob"), (carol_sess, "carol")):
                def pred(r, hidden=hidden):
                    seen = set(r.pairs()) | set(r.names())
                    leaked = sorted(hidden & (set(r.pairs()) if r.pairs() else seen))
                    return (not leaked, "hidden=%d leaked=%s" % (len(hidden), ",".join(leaked[:3])))
                self.check(G, "%s session does not see admin-private %s" % (who, kind),
                           "GET", "/api/v1/cluster/%s?limit=500&fresh=true" % kind, actor, 200, predicate=pred)

        # Node visibility and the service-token metadata endpoint.
        visible = self.node_visible(bob_sess)
        self.check(G, "guest node detail follows the node visibility filter", "GET",
                   "/api/v1/nodes/%s" % self.node, bob_sess, 200 if visible else 404)
        self.check(G, "guest node facts follow the node visibility filter", "GET",
                   "/api/v1/nodes/%s/facts" % self.node, bob_sess, 200 if visible else 404)
        if not visible:
            self.check(G, "hidden node service-token metadata is not readable by a guest", "GET",
                       "/api/v1/nodes/%s/token" % self.node, bob_sess, (403, 404))
        else:
            self.skip(G, "hidden node service-token metadata", "node is visible to this guest")

    # -- permission groups area -------------------------------------------
    def area_groups(self):
        P = "groups"
        u_bob = self.users["bob"]["name"]
        u_carol = self.users["carol"]["name"]

        def scopes(label):
            return set(self.tokens[label].get("scopes") or [])

        def groups(label):
            return set(self.tokens[label].get("groups") or [])

        self.local(P, "owner-admin expands to catalog/image/guest/network rw",
                   scopes("bob_oa") == {"catalog:rw", "image:rw", "guest:rw", "network:rw"} and
                   "owner-admin" in groups("bob_oa"),
                   "scopes=%s groups=%s" % (sorted(scopes("bob_oa")), sorted(groups("bob_oa"))))
        self.local(P, "env-automation expands to catalog:r + env:rw",
                   scopes("bob_ea") == {"catalog:r", "env:rw"} and "env-automation" in groups("bob_ea"),
                   "scopes=%s groups=%s" % (sorted(scopes("bob_ea")), sorted(groups("bob_ea"))))
        self.local(P, "cluster-read expands to cluster:r",
                   scopes("bob_cr") == {"cluster:r"} and "cluster-read" in groups("bob_cr"),
                   "scopes=%s groups=%s" % (sorted(scopes("bob_cr")), sorted(groups("bob_cr"))))
        self.local(P, "admin-owned cluster-write expands to cluster:r + cluster:rw",
                   scopes("admin_crw") == {"cluster:r", "cluster:rw"} and "cluster-write" in groups("admin_crw"),
                   "scopes=%s groups=%s" % (sorted(scopes("admin_crw")), sorted(groups("admin_crw"))))
        self.local(P, "omitted scopes default to cluster:r",
                   scopes("bob_def") == {"cluster:r"} and "cluster-read" in groups("bob_def"),
                   "scopes=%s groups=%s" % (sorted(scopes("bob_def")), sorted(groups("bob_def"))))
        self.local(P, "shared image:rw scope is accepted on the manager",
                   scopes("bob_img") == {"image:rw"}, "scopes=%s" % sorted(scopes("bob_img")))
        self.local(P, "admin scope is accepted on the manager",
                   scopes("admin_admin") == {"admin"}, "scopes=%s" % sorted(scopes("admin_admin")))

        # Node-only permission presets and scopes must be rejected by the manager.
        for group in ("instance-read", "instance-write", "catalog-read", "catalog-write", "node-service"):
            self.check(P, "manager token refuses node-only group %s" % group, "POST", "/api/v1/token",
                       "admin", 422, body={"name": "%s-bad-%s" % (self.prefix, group), "scopes": [group]},
                       predicate=lambda r: ((r.json or {}).get("error", {}).get("code") == "invalid_token",
                                            "code=%s" % (r.json or {}).get("error", {}).get("code")))
        for scope in ("node:facts:r", "node:instances:rw", "instance:rw", "template:rw", "secret:rw", "bogus:r"):
            self.check(P, "manager token refuses node-only/unknown scope %s" % scope, "POST", "/api/v1/token",
                       "admin", 422, body={"name": "%s-bad-scope" % self.prefix, "scopes": [scope]},
                       predicate=lambda r: ((r.json or {}).get("error", {}).get("code") == "invalid_token",
                                            "code=%s" % (r.json or {}).get("error", {}).get("code")))

        # Per-user token endpoint: defaults and role validation.
        r = self.check(P, "per-user token endpoint creates a cluster:r token owned by bob", "POST",
                       "/api/user/%s/token" % u_bob, "admin", 201,
                       body={"name": self.prefix + "-usertok", "scopes": ["cluster:r"], "expires": "1h"},
                       predicate=lambda r: ((r.json or {}).get("user") == u_bob and
                                            set((r.json or {}).get("scopes") or []) == {"cluster:r"},
                                            "owner=%s scopes=%s" % ((r.json or {}).get("user"),
                                                                    (r.json or {}).get("scopes"))),
                       sensitive=True)
        if r.status == 201 and (r.json or {}).get("id"):
            self.token_ids.append(r.json["id"])
        self.check(P, "per-user token endpoint refuses node-only scope", "POST",
                   "/api/user/%s/token" % u_bob, "admin", 422,
                   body={"name": self.prefix + "-usertok-bad", "scopes": ["template:rw"]})

        # Guest-token policy: guest-owned tokens may only use env-automation,
        # owner-admin and cluster-read (or their fine scopes). cluster-write,
        # cluster:rw and admin must be refused by both token-creation
        # endpoints; even a mix with an allowed scope is refused.
        def invalid_token(r):
            code = (r.json or {}).get("error", {}).get("code")
            return (code == "invalid_token", "code=%s" % code)

        guest_denied = [
            ("cluster-write", "cluster-write group", ["cluster-write"]),
            ("cluster-rw", "cluster:rw scope", ["cluster:rw"]),
            ("admin", "admin scope", ["admin"]),
            ("mixed", "mixed catalog:r + cluster:rw", ["catalog:r", "cluster:rw"]),
        ]
        for slug, label, wanted in guest_denied:
            self.check(P, "guest-owned token refuses %s via /api/v1/token" % label, "POST",
                       "/api/v1/token", "admin", 422,
                       body={"name": "%s-guest-bad-%s" % (self.prefix, slug), "user": u_bob,
                             "scopes": wanted, "expires": "1h"},
                       predicate=invalid_token, sensitive=True)
        for slug, label, wanted in guest_denied:
            self.check(P, "guest-owned token refuses %s via /api/user/{name}/token" % label, "POST",
                       "/api/user/%s/token" % u_bob, "admin", 422,
                       body={"name": "%s-userguest-bad-%s" % (self.prefix, slug),
                             "scopes": wanted, "expires": "1h"},
                       predicate=invalid_token, sensitive=True)

        # The policy is owner-scoped: an admin-owned raw cluster:rw token is
        # still accepted (it is the same scope the guest owner above is
        # refused).
        r = self.check(P, "admin-owned cluster:rw scope is still accepted", "POST", "/api/v1/token",
                       "admin", 201,
                       body={"name": self.prefix + "-admin-rw", "user": "admin",
                             "scopes": ["cluster:rw"], "expires": "1h"},
                       predicate=lambda r: ((r.json or {}).get("user") == "admin" and
                                            set((r.json or {}).get("scopes") or []) == {"cluster:rw"},
                                            "owner=%s scopes=%s" % ((r.json or {}).get("user"),
                                                                    (r.json or {}).get("scopes"))),
                       sensitive=True)
        if r.status == 201 and (r.json or {}).get("id"):
            self.token_ids.append(r.json["id"])

        # The three allowed presets still create 201 for a guest owner and
        # come back with exactly their expanded fine scopes and groups.
        guest_allowed = [
            ("env-automation", {"catalog:r", "env:rw"}),
            ("owner-admin", {"catalog:rw", "image:rw", "guest:rw", "network:rw"}),
            ("cluster-read", {"cluster:r"}),
        ]
        for group, want_scopes in guest_allowed:
            r = self.check(
                P, "per-user token endpoint accepts guest group %s" % group, "POST",
                "/api/user/%s/token" % u_bob, "admin", 201,
                body={"name": "%s-ug-%s" % (self.prefix, group), "scopes": [group], "expires": "1h"},
                predicate=lambda r, group=group, want_scopes=want_scopes: (
                    (r.json or {}).get("user") == u_bob and
                    set((r.json or {}).get("scopes") or []) == want_scopes and
                    group in ((r.json or {}).get("groups") or []),
                    "owner=%s scopes=%s groups=%s" % ((r.json or {}).get("user"),
                                                      (r.json or {}).get("scopes"),
                                                      (r.json or {}).get("groups"))),
                sensitive=True)
            if r.status == 201 and (r.json or {}).get("id"):
                self.token_ids.append(r.json["id"])

        # Token self description.
        self.check(P, "owner-admin token self-describes scopes and groups", "GET", "/api/v1/token/self",
                   "bob_oa", 200,
                   predicate=lambda r: ((r.json or {}).get("user") == u_bob and
                                        set((r.json or {}).get("scopes") or []) ==
                                        {"catalog:rw", "image:rw", "guest:rw", "network:rw"} and
                                        "owner-admin" in ((r.json or {}).get("groups") or []),
                                        "scopes=%s groups=%s" % ((r.json or {}).get("scopes"),
                                                                 (r.json or {}).get("groups"))))

        def paths(actor, items):
            for desc, method, path, expected, body in items:
                self.check(P, desc, method, path, actor, expected, body=body)

        # Guest tokens manage only their own account's tokens. A guest token
        # may only mint a subset of its own scopes; a password guest session
        # may mint any guest-allowed preset. Cross-account and admin-only
        # grants stay refused. (The session case is covered in the guest area.)
        own_bob_tokens = lambda r: (
            all((t.get("user") == u_bob) for t in r.items()),
            "users=%s" % sorted(set(t.get("user") for t in r.items())))
        def forbidden_code(r):
            return ((r.json or {}).get("error", {}).get("code") == "forbidden",
                    "code=%s" % (r.json or {}).get("error", {}).get("code"))

        for actor, who in (("bob_oa", "owner-admin"), ("bob_ea", "env-automation"),
                           ("bob_cr", "cluster-read")):
            self.check(P, "%s token lists only its own account's tokens" % who, "GET",
                       "/api/v1/token", actor, 200, predicate=own_bob_tokens)
            self.check(P, "%s token cannot list the admin's tokens" % who, "GET",
                       "/api/v1/token?user=admin", actor, 403, sensitive=True)

        self.check(P, "env-automation token cannot clear an admin token", "DELETE",
                   "/api/v1/token/" + self.tokens["admin_admin"]["id"], "bob_ea", 403, sensitive=True)
        r = self.check(P, "owner-admin token creates a subset token", "POST", "/api/v1/token", "bob_oa",
                       201, body={"name": self.prefix + "-owner-self", "scopes": ["owner-admin"],
                                  "expires": "1h"},
                       predicate=lambda r: ((r.json or {}).get("user") == u_bob and
                                            "owner-admin" in ((r.json or {}).get("groups") or []),
                                            "user=%s groups=%s" % ((r.json or {}).get("user"),
                                                                   (r.json or {}).get("groups"))),
                       sensitive=True)
        owner_self_id = (r.json or {}).get("id") if r.status == 201 else ""
        if owner_self_id:
            self.token_ids.append(owner_self_id)
            self.check(P, "owner-admin token revokes its own subset token", "DELETE",
                       "/api/v1/token/" + owner_self_id, "bob_oa", 200)
        r = self.check(P, "env-automation token creates a subset token", "POST", "/api/v1/token", "bob_ea",
                       201, body={"name": self.prefix + "-env-self", "scopes": ["env-automation"],
                                  "expires": "1h"},
                       predicate=lambda r: ((r.json or {}).get("user") == u_bob and
                                            set((r.json or {}).get("scopes") or []) == {"catalog:r", "env:rw"},
                                            "scopes=%s" % ((r.json or {}).get("scopes"),)),
                       sensitive=True)
        env_self_id = (r.json or {}).get("id") if r.status == 201 else ""
        if env_self_id:
            self.token_ids.append(env_self_id)
            self.check(P, "env-automation token revokes its own subset token", "DELETE",
                       "/api/v1/token/" + env_self_id, "bob_ea", 200)
        self.check(P, "env-automation token cannot mint a cluster-read token outside its scopes", "POST",
                   "/api/v1/token", "bob_ea", 403,
                   body={"name": self.prefix + "-env-escalate", "scopes": ["cluster-read"],
                         "expires": "1h"}, predicate=forbidden_code, sensitive=True)
        self.check(P, "owner-admin token cannot mint an env-automation token outside its scopes", "POST",
                   "/api/v1/token", "bob_oa", 403,
                   body={"name": self.prefix + "-owner-escalate", "scopes": ["env-automation"],
                         "expires": "1h"}, predicate=forbidden_code, sensitive=True)
        self.check(P, "guest token cannot create a token for another account", "POST",
                   "/api/v1/token", "bob_ea", 403,
                   body={"name": self.prefix + "-env-other", "user": "admin",
                         "scopes": ["env-automation"], "expires": "1h"}, sensitive=True)
        self.check(P, "guest token cannot create an admin-scope token", "POST",
                   "/api/v1/token", "bob_ea", 422,
                   body={"name": self.prefix + "-env-admin", "scopes": ["admin"],
                         "expires": "1h"}, predicate=lambda r: (
                       (r.json or {}).get("error", {}).get("code") == "invalid_token",
                       "code=%s" % (r.json or {}).get("error", {}).get("code")), sensitive=True)

        # owner-admin is owner-scoped and lacks cluster/env/datastore-admin access.
        admin_private_secret = ""
        for item in self.admin_list("secrets"):
            if isinstance(item, dict) and (item.get("owner") or "admin") not in (u_bob, u_carol) and \
                    not item.get("public"):
                admin_private_secret = str(item.get("name", ""))
                break
        paths("bob_oa", [
            ("owner-admin reads nodes", "GET", "/api/v1/nodes", 200, None),
            ("owner-admin reads cluster instances", "GET", "/api/v1/cluster/instances?limit=500&fresh=true", 200, None),
            ("owner-admin reads templates", "GET", "/api/v1/cluster/templates?limit=500&fresh=true", 200, None),
            ("owner-admin reads images", "GET", "/api/v1/cluster/images?limit=500&fresh=true", 200, None),
            ("owner-admin reads secrets", "GET", "/api/v1/cluster/secrets?limit=500&fresh=true", 200, None),
            ("owner-admin reads networks", "GET", "/api/v1/cluster/networks?limit=500&fresh=true", 200, None),
            ("owner-admin reads datastores", "GET", "/api/v1/cluster/datastores?limit=500&fresh=true", 200, None),
            ("owner-admin reads own tasks", "GET", "/api/v1/cluster/tasks", 200, None),
            ("owner-admin reads node tasks", "GET", "/api/v1/cluster/node-tasks", 200, None),
            ("owner-admin reads health", "GET", "/api/v1/cluster/health", 200, None),
            ("owner-admin cannot read environments", "GET", "/api/v1/cluster/environments?limit=500&fresh=true", 403, None),
            ("owner-admin cannot manage users", "GET", "/api/user", 403, None),
            ("owner-admin cannot read audit", "GET", "/api/audit", 403, None),
            ("owner-admin cannot create nodes", "POST", "/api/v1/nodes", 403, {}),
            ("owner-admin cannot create environments", "POST", "/api/v1/cluster/environments", 403, {}),
            ("owner-admin proxy collection GET is forbidden", "GET",
             "/api/v1/nodes/%s/proxy/api/v1/secret" % self.node, 403, None),
            ("owner-admin proxy legacy GET is forbidden", "GET",
             "/api/v1/nodes/%s/proxy/api/instance" % self.node, 403, None),
        ])
        if admin_private_secret:
            self.check(P, "owner-admin proxy hides an admin-private secret", "GET",
                       "/api/v1/nodes/%s/proxy/api/v1/secret/%s/public-key" %
                       (self.node, urllib.parse.quote(admin_private_secret)), "bob_oa", 404)

        # env-automation = catalog:r + env:rw, no cluster or instance access.
        paths("bob_ea", [
            ("env-automation reads templates", "GET", "/api/v1/cluster/templates?limit=500&fresh=true", 200, None),
            ("env-automation reads images", "GET", "/api/v1/cluster/images?limit=500&fresh=true", 200, None),
            ("env-automation reads secrets", "GET", "/api/v1/cluster/secrets?limit=500&fresh=true", 200, None),
            ("env-automation reads environments", "GET", "/api/v1/cluster/environments?limit=500&fresh=true", 200, None),
            ("env-automation reads own tasks", "GET", "/api/v1/cluster/tasks", 200, None),
            ("env-automation cannot read nodes", "GET", "/api/v1/nodes", 403, None),
            ("env-automation cannot read instances", "GET", "/api/v1/cluster/instances?limit=500&fresh=true", 403, None),
            ("env-automation cannot read networks", "GET", "/api/v1/cluster/networks?limit=500&fresh=true", 403, None),
            ("env-automation cannot read datastores", "GET", "/api/v1/cluster/datastores?limit=500&fresh=true", 403, None),
            ("env-automation cannot read node tasks", "GET", "/api/v1/cluster/node-tasks", 403, None),
            ("env-automation cannot read health", "GET", "/api/v1/cluster/health", 403, None),
            ("env-automation cannot manage users", "GET", "/api/user", 403, None),
            ("env-automation proxy collection GET is forbidden", "GET",
             "/api/v1/nodes/%s/proxy/api/v1/template" % self.node, 403, None),
            ("env-automation proxy legacy GET is forbidden", "GET",
             "/api/v1/nodes/%s/proxy/api/instance" % self.node, 403, None),
        ])
        if admin_private_secret:
            self.check(P, "env-automation proxy hides an admin-private secret", "GET",
                       "/api/v1/nodes/%s/proxy/api/v1/secret/%s/public-key" %
                       (self.node, urllib.parse.quote(admin_private_secret)), "bob_ea", 404)

        # cluster-read: read-only cluster token, owner-scoped in lists.
        self.check(P, "cluster-read sees admin-owned nodes (owner=admin token)", "GET", "/api/v1/nodes",
                   "admin_cr", 200,
                   predicate=lambda r: (self.node in r.names(), "nodes=%s" % ",".join(r.names())))
        self.check(P, "cluster-read sees admin-owned secrets", "GET", "/api/v1/cluster/secrets?limit=500&fresh=true",
                   "admin_cr", 200,
                   predicate=lambda r: (bool(admin_private_secret) and admin_private_secret in r.names(),
                                        "secrets=%d" % len(r.items())))
        self.check(P, "cluster-read token sees no nodes for its guest owner", "GET", "/api/v1/nodes",
                   "bob_cr", 200,
                   predicate=lambda r: (self.node not in r.names(), "nodes=%s" % ",".join(r.names())))
        paths("bob_cr", [
            ("cluster-read reads cluster instances", "GET", "/api/v1/cluster/instances?limit=500&fresh=true", 200, None),
            ("cluster-read reads templates", "GET", "/api/v1/cluster/templates?limit=500&fresh=true", 200, None),
            ("cluster-read reads images", "GET", "/api/v1/cluster/images?limit=500&fresh=true", 200, None),
            ("cluster-read reads secrets", "GET", "/api/v1/cluster/secrets?limit=500&fresh=true", 200, None),
            ("cluster-read reads networks", "GET", "/api/v1/cluster/networks?limit=500&fresh=true", 200, None),
            ("cluster-read reads datastores", "GET", "/api/v1/cluster/datastores?limit=500&fresh=true", 200, None),
            ("cluster-read reads environments", "GET", "/api/v1/cluster/environments?limit=500&fresh=true", 200, None),
            ("cluster-read reads tasks", "GET", "/api/v1/cluster/tasks", 200, None),
            ("cluster-read reads node tasks", "GET", "/api/v1/cluster/node-tasks", 200, None),
            ("cluster-read reads health", "GET", "/api/v1/cluster/health", 200, None),
            ("cluster-read cannot create nodes", "POST", "/api/v1/nodes", 403, {}),
            ("cluster-read cannot create guests", "POST", "/api/v1/cluster/instances", 403, {}),
            ("cluster-read cannot create networks", "POST", "/api/v1/cluster/networks", 403, {}),
            ("cluster-read cannot delete guests", "DELETE",
             "/api/v1/cluster/instances/00000000-0000-0000-0000-000000000000?node=%s" % self.node, 403, None),
            ("cluster-read proxy legacy is forbidden", "GET",
             "/api/v1/nodes/%s/proxy/api/instance" % self.node, 403, None),
            ("cluster-read proxy collection is forbidden", "GET",
             "/api/v1/nodes/%s/proxy/api/v1/secret" % self.node, 403, None),
        ])
        self.check(P, "cluster-read token cannot manage legacy users", "GET", "/api/user", "bob_cr", 403)
        self.check(P, "cluster-read token cannot mint tokens via legacy user endpoint", "POST",
                   "/api/user/%s/token" % u_bob, "bob_cr", 403,
                   body={"name": self.prefix + "-minted", "scopes": ["cluster:r"], "expires": "1h"},
                   sensitive=True)

        # Guest-owned cluster-write is rejected at creation (covered by the
        # guest-token policy checks above), so the write-capable cluster token
        # endpoint checks below run as the admin-owned admin_crw token.

        # catalog:r / catalog:rw / image:rw / guest:rw / network:rw / env:rw.
        paths("bob_catr", [
            ("catalog:r reads templates", "GET", "/api/v1/cluster/templates?limit=500&fresh=true", 200, None),
            ("catalog:r reads images", "GET", "/api/v1/cluster/images?limit=500&fresh=true", 200, None),
            ("catalog:r reads secrets", "GET", "/api/v1/cluster/secrets?limit=500&fresh=true", 200, None),
            ("catalog:r cannot read nodes", "GET", "/api/v1/nodes", 403, None),
            ("catalog:r cannot read instances", "GET", "/api/v1/cluster/instances?limit=500&fresh=true", 403, None),
            ("catalog:r cannot read networks", "GET", "/api/v1/cluster/networks?limit=500&fresh=true", 403, None),
            ("catalog:r cannot read datastores", "GET", "/api/v1/cluster/datastores?limit=500&fresh=true", 403, None),
            ("catalog:r cannot read environments", "GET", "/api/v1/cluster/environments?limit=500&fresh=true", 403, None),
            ("catalog:r cannot read tasks", "GET", "/api/v1/cluster/tasks", 403, None),
            ("catalog:r reads its own catalog auth status", "GET", "/api/v1/catalog/auth", 200, None),
            ("catalog:r cannot create secrets", "POST",
             "/api/v1/nodes/%s/proxy/api/v1/secret" % self.node, 403,
             {"name": self.prefix + "-catr", "type": "ssh_deploy_key"}),
        ])
        self.check(P, "catalog:r cannot export its own Codex auth", "GET",
                   "/api/v1/catalog/auth/export", "bob_catr", 403, sensitive=True)
        self.check(P, "catalog:r cannot download its own Codex auth bundle", "GET",
                   "/api/v1/catalog/auth/codex/download", "bob_catr", 403, sensitive=True)
        self.check(P, "catalog:rw reads its own catalog auth status", "GET",
                   "/api/v1/catalog/auth", "bob_catw", 200)
        paths("bob_catw", [
            ("catalog:rw reads templates", "GET", "/api/v1/cluster/templates?limit=500&fresh=true", 200, None),
            ("catalog:rw reads images", "GET", "/api/v1/cluster/images?limit=500&fresh=true", 200, None),
            ("catalog:rw reads secrets", "GET", "/api/v1/cluster/secrets?limit=500&fresh=true", 200, None),
            ("catalog:rw reads nodes", "GET", "/api/v1/nodes", 200, None),
            ("catalog:rw reads datastores", "GET", "/api/v1/cluster/datastores?limit=500&fresh=true", 200, None),
            ("catalog:rw reads tasks", "GET", "/api/v1/cluster/tasks", 200, None),
            ("catalog:rw cannot read instances", "GET", "/api/v1/cluster/instances?limit=500&fresh=true", 403, None),
            ("catalog:rw cannot read networks", "GET", "/api/v1/cluster/networks?limit=500&fresh=true", 403, None),
            ("catalog:rw cannot read environments", "GET", "/api/v1/cluster/environments?limit=500&fresh=true", 403, None),
        ])
        paths("bob_img", [
            ("image:rw reads images", "GET", "/api/v1/cluster/images?limit=500&fresh=true", 200, None),
            ("image:rw reads nodes", "GET", "/api/v1/nodes", 200, None),
            ("image:rw reads datastores", "GET", "/api/v1/cluster/datastores?limit=500&fresh=true", 200, None),
            ("image:rw cannot read templates", "GET", "/api/v1/cluster/templates?limit=500&fresh=true", 403, None),
            ("image:rw cannot read secrets", "GET", "/api/v1/cluster/secrets?limit=500&fresh=true", 403, None),
            ("image:rw cannot read instances", "GET", "/api/v1/cluster/instances?limit=500&fresh=true", 403, None),
        ])
        paths("bob_guest", [
            ("guest:rw reads instances", "GET", "/api/v1/cluster/instances?limit=500&fresh=true", 200, None),
            ("guest:rw reads nodes", "GET", "/api/v1/nodes", 200, None),
            ("guest:rw reads datastores", "GET", "/api/v1/cluster/datastores?limit=500&fresh=true", 200, None),
            ("guest:rw reads tasks", "GET", "/api/v1/cluster/tasks", 200, None),
            ("guest:rw cannot read templates", "GET", "/api/v1/cluster/templates?limit=500&fresh=true", 403, None),
            ("guest:rw cannot read secrets", "GET", "/api/v1/cluster/secrets?limit=500&fresh=true", 403, None),
            ("guest:rw cannot read images", "GET", "/api/v1/cluster/images?limit=500&fresh=true", 403, None),
            ("guest:rw cannot read networks", "GET", "/api/v1/cluster/networks?limit=500&fresh=true", 403, None),
        ])
        paths("bob_net", [
            ("network:rw reads networks", "GET", "/api/v1/cluster/networks?limit=500&fresh=true", 200, None),
            ("network:rw reads nodes", "GET", "/api/v1/nodes", 200, None),
            ("network:rw reads datastores", "GET", "/api/v1/cluster/datastores?limit=500&fresh=true", 200, None),
            ("network:rw reads tasks", "GET", "/api/v1/cluster/tasks", 200, None),
            ("network:rw cannot read instances", "GET", "/api/v1/cluster/instances?limit=500&fresh=true", 403, None),
            ("network:rw cannot read templates", "GET", "/api/v1/cluster/templates?limit=500&fresh=true", 403, None),
        ])
        paths("bob_env", [
            ("env:rw reads environments", "GET", "/api/v1/cluster/environments?limit=500&fresh=true", 200, None),
            ("env:rw reads tasks", "GET", "/api/v1/cluster/tasks", 200, None),
            ("env:rw cannot read templates", "GET", "/api/v1/cluster/templates?limit=500&fresh=true", 403, None),
            ("env:rw cannot read nodes", "GET", "/api/v1/nodes", 403, None),
            ("env:rw cannot read instances", "GET", "/api/v1/cluster/instances?limit=500&fresh=true", 403, None),
            ("env:rw cannot read networks", "GET", "/api/v1/cluster/networks?limit=500&fresh=true", 403, None),
            ("env:rw cannot read datastores", "GET", "/api/v1/cluster/datastores?limit=500&fresh=true", 403, None),
            ("env:rw cannot read health", "GET", "/api/v1/cluster/health", 403, None),
            ("env:rw cannot read node tasks", "GET", "/api/v1/cluster/node-tasks", 403, None),
        ])

        # admin-owned cluster-read, cluster-write and admin-scope token gates.
        paths("admin_cr", [
            ("admin-owned cluster-read reads admin-private secret", "GET",
             "/api/v1/cluster/secrets?limit=500&fresh=true", 200, None),
            ("admin-owned cluster-read reaches project proxy legacy", "GET",
             "/api/v1/nodes/%s/proxy/api/instance" % self.node, 403, None),
            ("admin-owned cluster-read cannot manage tokens", "GET", "/api/v1/token", 403, None),
            ("admin-owned cluster-read reads manager audit", "GET", "/api/audit?limit=1", 200, None),
        ])
        self.check(P, "admin-owned cluster-read cannot manage legacy users", "GET", "/api/user",
                   "admin_cr", 403)
        self.check(P, "admin-owned cluster-read cannot mint tokens via legacy user endpoint", "POST",
                   "/api/user/%s/token" % u_bob, "admin_cr", 403,
                   body={"name": self.prefix + "-minted-admin", "scopes": ["admin"], "expires": "1h"},
                   sensitive=True)
        paths("admin_crw", [
            ("admin-owned cluster-write reads nodes", "GET", "/api/v1/nodes", 200, None),
            ("admin-owned cluster-write reads cluster instances", "GET",
             "/api/v1/cluster/instances?limit=500&fresh=true", 200, None),
            ("admin-owned cluster-write passes node validation", "POST", "/api/v1/nodes", 400, {}),
            ("admin-owned cluster-write reaches node delete", "DELETE",
             "/api/v1/nodes/%s-nonexistent" % self.prefix, 404, None),
            ("admin-owned cluster-write proxy legacy is forbidden", "GET",
             "/api/v1/nodes/%s/proxy/api/instance" % self.node, 403, None),
            ("admin-owned cluster-write proxy collection is forbidden", "GET",
             "/api/v1/nodes/%s/proxy/api/v1/secret" % self.node, 403, None),
            ("admin-owned cluster-write cannot create a resource for another owner", "POST",
             "/api/v1/nodes/%s/proxy/api/v1/secret" % self.node, 403,
             {"name": self.prefix + "-foreign", "owner": u_carol, "type": "ssh_public_key",
              "publicKey": "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAINDuucRjqnA+f5jdE+YTBMTvEBnvXva5RsWC3UL7GoxT"}),
        ])

        # ---- per-account Codex auth --------------------------------------
        # Codex/DeepSeek/codex-lb credentials belong to one owner account (a
        # fresh guest starts empty; admin's record is never a fallback). A
        # guest token with env:rw or catalog:rw manages its own record and can
        # export/download it; cluster:r/catalog:r tokens read own status only;
        # admin identities may target another owner with ?user=<owner>; a guest
        # never targets another account; password guest sessions are refused.
        bob_q = "?user=" + urllib.parse.quote(u_bob)
        carol_q = "?user=" + urllib.parse.quote(u_carol)
        admin_q = "?user=" + urllib.parse.quote("admin")
        fake_key = "sk-pp-" + secrets.token_hex(8)
        dz = "/api/v1/catalog/auth/deepseek"

        def auth_entry(r, provider):
            return ((r.json or {}).get(provider) or {}).get("configured")

        def configured(provider, expected):
            def predicate(r):
                value = auth_entry(r, provider)
                return ((value is True) == expected, "%s.configured=%r" % (provider, value))
            return predicate

        def nothing_configured(r):
            flags = {k: auth_entry(r, k) for k in ("codex", "deepseek", "codexLb")}
            return (not any(flags.values()), "configured=%s" % flags)

        def own_export(key):
            def predicate(r):
                data = r.json or {}
                ok = (data.get("deepseekApiKey") == key and
                      not data.get("codexAuth") and not data.get("codexApiKey") and
                      not data.get("codexLbToken"))
                return (ok, "deepseek=%s codex=%s codexLb=%s" % (
                    data.get("deepseekApiKey") == key,
                    bool(data.get("codexAuth") or data.get("codexApiKey")),
                    bool(data.get("codexLbToken"))))
            return predicate

        def auth_zip(filename):
            def predicate(r):
                ctype = (r.headers.get("Content-Type") or "") if r.headers else ""
                disposition = (r.headers.get("Content-Disposition") or "") if r.headers else ""
                magic = r.text[:2] == "PK"
                ok = "application/zip" in ctype.lower() and filename in disposition and magic
                return (ok, "content-type=%s zip=%s disposition=%s" % (ctype, magic, disposition))
            return predicate

        admin_auth_before = self.request("GET", "/api/v1/catalog/auth")

        # Per-account means no admin fallback: a newly created guest record is
        # empty even when admin has Codex auth configured.
        self.check(P, "new guest account has no Codex auth of its own (no admin fallback)", "GET",
                   "/api/v1/catalog/auth", "bob_oa", 200, predicate=nothing_configured)

        # Self status reads: env:rw, catalog:rw, catalog:r and cluster:r.
        for actor, who in (("bob_oa", "owner-admin"), ("bob_ea", "env-automation"),
                           ("bob_env", "env:rw"), ("bob_cr", "cluster-read")):
            self.check(P, "%s token reads its own Codex auth status" % who, "GET",
                       "/api/v1/catalog/auth", actor, 200)

        # Tokens without a catalog/cluster/env scope cannot read it.
        for actor, who in (("bob_img", "image:rw"), ("bob_guest", "guest:rw"), ("bob_net", "network:rw")):
            self.check(P, "%s token cannot read Codex auth status" % who, "GET",
                       "/api/v1/catalog/auth", actor, 403)

        # Read-only identities cannot write, clear, export or download.
        self.check(P, "catalog:r token cannot write its own Codex auth", "PUT", dz,
                   "bob_catr", 403, body={"apiKey": fake_key}, sensitive=True)
        self.check(P, "catalog:r token cannot clear its own Codex auth", "DELETE", dz,
                   "bob_catr", 403)
        self.check(P, "cluster-read token cannot write its own Codex auth", "PUT", dz,
                   "bob_cr", 403, body={"apiKey": fake_key}, sensitive=True)
        self.check(P, "cluster-read token cannot clear its own Codex auth", "DELETE", dz,
                   "bob_cr", 403)
        self.check(P, "cluster-read token cannot export its own Codex auth", "GET",
                   "/api/v1/catalog/auth/export", "bob_cr", 403, sensitive=True)
        self.check(P, "cluster-read token cannot download its own Codex auth bundle", "GET",
                   dz + "/download", "bob_cr", 403, sensitive=True)

        # owner-admin (catalog:rw) writes its own deepseek key; its read-only
        # sibling sees the same owner record; export/download return exactly
        # that record; clearing removes it again.
        self.check(P, "owner-admin writes its own deepseek key", "PUT", dz, "bob_oa", 200,
                   body={"apiKey": fake_key}, predicate=configured("deepseek", True),
                   sensitive=True)
        self.check(P, "catalog:r token sees the owner-admin deepseek key as configured", "GET",
                   "/api/v1/catalog/auth", "bob_catr", 200,
                   predicate=configured("deepseek", True))
        self.check(P, "owner-admin exports its own plaintext Codex auth snapshot", "GET",
                   "/api/v1/catalog/auth/export", "bob_oa", 200,
                   predicate=own_export(fake_key), sensitive=True)
        self.check(P, "owner-admin downloads its own configured deepseek bundle", "GET",
                   dz + "/download", "bob_oa", 200,
                   predicate=auth_zip("lightstar-codex-auth-deepseek.zip"), sensitive=True)
        self.check(P, "owner-admin clears its own deepseek key", "DELETE", dz, "bob_oa", 200,
                   predicate=configured("deepseek", False))

        # env-automation (env:rw), raw env:rw and raw catalog:rw are also
        # self-management writers for the token owner's record.
        for actor, who in (("bob_ea", "env-automation"), ("bob_env", "env:rw"),
                           ("bob_catw", "catalog:rw")):
            self.check(P, "%s token writes its own deepseek key" % who, "PUT", dz, actor, 200,
                       body={"apiKey": fake_key}, predicate=configured("deepseek", True),
                       sensitive=True)
            self.check(P, "%s token clears its own deepseek key" % who, "DELETE", dz, actor, 200,
                       predicate=configured("deepseek", False))

        # A guest writer can only manage its own record: targeting admin or
        # another guest is refused on every endpoint.
        for target, target_q in (("admin", admin_q), ("carol", carol_q)):
            self.check(P, "owner-admin guest cannot read %s's Codex auth" % target, "GET",
                       "/api/v1/catalog/auth" + target_q, "bob_oa", 403, sensitive=True)
            self.check(P, "owner-admin guest cannot write %s's deepseek key" % target, "PUT",
                       dz + target_q, "bob_oa", 403, body={"apiKey": fake_key}, sensitive=True)
            self.check(P, "owner-admin guest cannot clear %s's deepseek key" % target, "DELETE",
                       dz + target_q, "bob_oa", 403, sensitive=True)
            self.check(P, "owner-admin guest cannot export %s's Codex auth" % target, "GET",
                       "/api/v1/catalog/auth/export" + target_q, "bob_oa", 403, sensitive=True)
            self.check(P, "owner-admin guest cannot download %s's Codex auth bundle" % target, "GET",
                       dz + "/download" + target_q, "bob_oa", 403, sensitive=True)

        # Admin session targets bob with ?user=: read, write, export, download
        # and clear all operate on bob's record.
        self.check(P, "admin reads bob's empty Codex auth record via ?user=", "GET",
                   "/api/v1/catalog/auth" + bob_q, "admin", 200, predicate=nothing_configured)
        self.check(P, "admin writes bob's deepseek key via ?user=", "PUT", dz + bob_q, "admin", 200,
                   body={"apiKey": fake_key}, predicate=configured("deepseek", True),
                   sensitive=True)
        self.check(P, "admin sees bob's deepseek key as configured via ?user=", "GET",
                   "/api/v1/catalog/auth" + bob_q, "admin", 200,
                   predicate=configured("deepseek", True))
        self.check(P, "bob sees the deepseek key admin stored for him", "GET",
                   "/api/v1/catalog/auth", "bob_oa", 200, predicate=configured("deepseek", True))
        self.check(P, "admin exports bob's plaintext Codex auth snapshot via ?user=", "GET",
                   "/api/v1/catalog/auth/export" + bob_q, "admin", 200,
                   predicate=own_export(fake_key), sensitive=True)
        self.check(P, "admin downloads bob's configured deepseek bundle via ?user=", "GET",
                   dz + "/download" + bob_q, "admin", 200,
                   predicate=auth_zip("lightstar-codex-auth-deepseek.zip"), sensitive=True)
        self.check(P, "admin clears bob's deepseek key via ?user=", "DELETE", dz + bob_q, "admin", 200,
                   predicate=configured("deepseek", False), sensitive=True)

        # The admin-owned admin-scope token is also an admin identity for the
        # cross-account ?user= surface.
        self.check(P, "admin-scope token reads bob's Codex auth status via ?user=", "GET",
                   "/api/v1/catalog/auth" + bob_q, "admin_admin", 200,
                   predicate=nothing_configured)
        self.check(P, "admin-scope token writes bob's deepseek key via ?user=", "PUT",
                   dz + bob_q, "admin_admin", 200, body={"apiKey": fake_key},
                   predicate=configured("deepseek", True), sensitive=True)
        self.check(P, "admin-scope token clears bob's deepseek key via ?user=", "DELETE",
                   dz + bob_q, "admin_admin", 200, predicate=configured("deepseek", False),
                   sensitive=True)

        # Admin-owned cluster-read (no admin scope, no write scope): own status
        # is readable, everything else (including targeting bob) is refused.
        self.check(P, "admin-owned cluster-read reads its own Codex auth status", "GET",
                   "/api/v1/catalog/auth", "admin_cr", 200)
        self.check(P, "admin-owned cluster-read cannot write its own Codex auth", "PUT",
                   dz, "admin_cr", 403, body={"apiKey": fake_key}, sensitive=True)
        self.check(P, "admin-owned cluster-read cannot export its own Codex auth", "GET",
                   "/api/v1/catalog/auth/export", "admin_cr", 403, sensitive=True)
        self.check(P, "admin-owned cluster-read cannot download its own Codex auth bundle", "GET",
                   dz + "/download", "admin_cr", 403, sensitive=True)
        self.check(P, "admin-owned cluster-read cannot read bob's Codex auth via ?user=", "GET",
                   "/api/v1/catalog/auth" + bob_q, "admin_cr", 403, sensitive=True)
        self.check(P, "admin-owned cluster-read cannot write bob's Codex auth via ?user=", "PUT",
                   dz + bob_q, "admin_cr", 403, body={"apiKey": fake_key}, sensitive=True)

        # Password guest sessions self-manage their own Codex auth on the
        # manager; the node listener keeps them denied (Go tests). They can
        # never target another account and never receive admin's record as a
        # fallback.
        pw_key = "sk-pp-" + secrets.token_hex(8)
        self.check(P, "password guest session reads its own Codex auth status", "GET",
                   "/api/v1/catalog/auth", "bob_sess", 200, sensitive=True)
        self.check(P, "password guest session writes its own deepseek key", "PUT", dz,
                   "bob_sess", 200,
                   body={"apiKey": pw_key, "baseUrl": "https://guest-pw.example/v1"},
                   sensitive=True)
        self.check(P, "password guest session sees its own deepseek key configured", "GET",
                   "/api/v1/catalog/auth", "bob_sess", 200,
                   predicate=configured("deepseek", True), sensitive=True)
        self.check(P, "password guest session exports its own snapshot", "GET",
                   "/api/v1/catalog/auth/export", "bob_sess", 200,
                   predicate=own_export(pw_key), sensitive=True)
        self.check(P, "password guest session downloads its own deepseek bundle", "GET",
                   dz + "/download", "bob_sess", 200,
                   predicate=auth_zip("lightstar-codex-auth-deepseek.zip"), sensitive=True)
        for target, target_q in (("admin", admin_q), ("carol", carol_q)):
            self.check(P, "password guest session cannot read %s's Codex auth" % target, "GET",
                       "/api/v1/catalog/auth" + target_q, "bob_sess", 403, sensitive=True)
            self.check(P, "password guest session cannot write %s's Codex auth" % target, "PUT",
                       dz + target_q, "bob_sess", 403, body={"apiKey": pw_key}, sensitive=True)
        self.check(P, "password guest session clears its own deepseek key", "DELETE", dz,
                   "bob_sess", 200, predicate=configured("deepseek", False))
        self.check(P, "carol password guest session reads her own empty Codex auth", "GET",
                   "/api/v1/catalog/auth", "carol_sess", 200,
                   predicate=nothing_configured)

        # The denied guest attempts left carol's record empty and admin's own
        # record untouched.
        self.check(P, "carol's Codex auth is still empty after guest cross-account attempts", "GET",
                   "/api/v1/catalog/auth" + carol_q, "admin", 200, predicate=nothing_configured)
        admin_auth_after = self.request("GET", "/api/v1/catalog/auth")
        self.local(P, "admin's own Codex auth status is untouched by guest/cross-account checks",
                   admin_auth_before.status == 200 and admin_auth_after.status == 200 and
                   admin_auth_before.json == admin_auth_after.json,
                   "before=%s after=%s equal=%s" % (
                       admin_auth_before.status, admin_auth_after.status,
                       admin_auth_before.json == admin_auth_after.json))

    # -- resource owner area ----------------------------------------------
    def area_owner(self):
        O = "owner"
        u_bob = self.users["bob"]["name"]
        u_carol = self.users["carol"]["name"]
        proxy = "/api/v1/nodes/%s/proxy" % self.node
        secret = self.prefix + "-secret"
        tpl = self.prefix + "-tpl"
        guest = self.prefix + "-guest"

        admin_private_secret_names = {
            str(i.get("name")) for i in self.admin_list("secrets")
            if isinstance(i, dict) and not i.get("public") and
            (i.get("owner") or "admin") not in (u_bob, u_carol)
        }
        admin_private_template_names = {
            str(i.get("name")) for i in self.admin_list("templates")
            if isinstance(i, dict) and i.get("node") == self.node and not i.get("public") and
            (i.get("owner") or "admin") not in (u_bob, u_carol)
        }

        # ---- secret ------------------------------------------------------
        created_secret = self.check(O, "owner-admin bob creates a temp deploy key via the node proxy", "POST",
                                    proxy + "/api/v1/secret", "bob_oa", 201,
                                    body={"name": secret, "type": "ssh_deploy_key"})
        if created_secret.status == 201:
            self.created["secret"] = secret
        self.check(O, "manager records bob as the secret owner (private)", "GET",
                   "/api/v1/cluster/secrets?limit=500&fresh=true", "admin", 200,
                   predicate=lambda r: (any(i.get("node") == self.node and i.get("name") == secret and
                                            i.get("owner") == u_bob and not i.get("public")
                                            for i in r.items()), "entry=%s" % secret))
        for actor, who, expected in (("bob_oa", "owner-admin bob", True), ("bob_cr", "cluster-read bob", True),
                                     ("carol_oa", "owner-admin carol", False),
                                     ("bob_sess", "password guest bob", True),
                                     ("carol_sess", "password guest carol", False),
                                     ("admin_cr", "admin-owned cluster-read", False)):
            self.check(O, "%s %s the private secret" % (who, "sees" if expected else "does not see"),
                       "GET", "/api/v1/cluster/secrets?limit=500&fresh=true", actor, 200,
                       predicate=lambda r, expected=expected: ((secret in r.names()) == expected,
                                                               "secret=%s" % (secret in r.names())))
        self.check(O, "owner-admin bob reads own secret public key", "GET",
                   proxy + "/api/v1/secret/%s/public-key" % secret, "bob_oa", 200)
        self.check(O, "cluster-read bob reads own secret public key", "GET",
                   proxy + "/api/v1/secret/%s/public-key" % secret, "bob_cr", 200)
        self.check(O, "owner-admin bob cannot read the secret private key through the proxy", "GET",
                   proxy + "/api/v1/secret/%s/private-key" % secret, "bob_oa", 403, sensitive=True)
        self.check(O, "cluster-read bob cannot read the secret private key through the proxy", "GET",
                   proxy + "/api/v1/secret/%s/private-key" % secret, "bob_cr", 403, sensitive=True)
        self.check(O, "owner-admin carol cannot read bob's private secret", "GET",
                   proxy + "/api/v1/secret/%s/public-key" % secret, "carol_oa", 404)
        self.check(O, "admin-owned cluster-read cannot read bob's private secret", "GET",
                   proxy + "/api/v1/secret/%s/public-key" % secret, "admin_cr", 404)
        self.check(O, "password guest uses the proxy for its own secret public key", "GET",
                   proxy + "/api/v1/secret/%s/public-key" % secret, "bob_sess", 200)
        self.check(O, "owner-admin bob can assign the secret to himself", "PUT",
                   "/api/v1/cluster/secrets/%s/owner?node=%s" % (secret, self.node), "bob_oa", 200,
                   body={"owner": u_bob, "public": False},
                   predicate=lambda r: ((r.json or {}).get("owner") == u_bob and
                                        (r.json or {}).get("public") is False,
                                        "owner=%s public=%s" % ((r.json or {}).get("owner"),
                                                                (r.json or {}).get("public"))))
        self.check(O, "owner-admin bob cannot assign the secret to carol", "PUT",
                   "/api/v1/cluster/secrets/%s/owner?node=%s" % (secret, self.node), "bob_oa", 403,
                   body={"owner": u_carol, "public": True})
        self.check(O, "owner-admin carol cannot take bob's secret", "PUT",
                   "/api/v1/cluster/secrets/%s/owner?node=%s" % (secret, self.node), "carol_oa", 404,
                   body={"owner": u_carol, "public": False})
        self.check(O, "admin can transfer the secret to carol and make it public", "PUT",
                   "/api/v1/cluster/secrets/%s/owner?node=%s" % (secret, self.node), "admin", 200,
                   body={"owner": u_carol, "public": True},
                   predicate=lambda r: ((r.json or {}).get("owner") == u_carol and
                                        (r.json or {}).get("public") is True,
                                        "owner=%s public=%s" % ((r.json or {}).get("owner"),
                                                                (r.json or {}).get("public"))))
        for actor, who, expected in (("bob_oa", "owner-admin bob", True), ("carol_oa", "owner-admin carol", True),
                                     ("bob_sess", "password guest bob", True),
                                     ("carol_sess", "password guest carol", True)):
            self.check(O, "%s %s the public secret" % (who, "sees" if expected else "does not see"),
                       "GET", "/api/v1/cluster/secrets?limit=500&fresh=true", actor, 200,
                       predicate=lambda r, expected=expected: ((secret in r.names()) == expected,
                                                               "secret=%s" % (secret in r.names())))
        self.check(O, "public secret is readable by a non-owner through the proxy", "GET",
                   proxy + "/api/v1/secret/%s/public-key" % secret, "bob_oa", 200)
        self.check(O, "public secret is not writable by a non-owner", "DELETE",
                   proxy + "/api/v1/secret/%s" % secret, "bob_oa", 404)
        self.check(O, "owner-admin carol (new owner) can make the secret private again", "PUT",
                   "/api/v1/cluster/secrets/%s/owner?node=%s" % (secret, self.node), "carol_oa", 200,
                   body={"owner": u_carol, "public": False})
        self.check(O, "password guest bob no longer sees carol's private secret", "GET",
                   "/api/v1/cluster/secrets?limit=500&fresh=true", "bob_sess", 200,
                   predicate=lambda r: (secret not in r.names(), "secret=%s" % (secret in r.names())))
        self.check(O, "admin can transfer the secret back to bob (private)", "PUT",
                   "/api/v1/cluster/secrets/%s/owner?node=%s" % (secret, self.node), "admin", 200,
                   body={"owner": u_bob, "public": False})

        # The ?name= collection GET must be rejected (mid-2026 fix for the
        # collection leak); it must never reach the node's unfiltered list.
        self.check(O, "proxy ?name= collection GET is rejected for secrets", "GET",
                   proxy + "/api/v1/secret?name=%s" % secret, "bob_oa", 403)
        deleted = self.check(O, "owner-admin bob can delete own secret", "DELETE",
                             proxy + "/api/v1/secret/%s" % secret, "bob_oa", 200)
        if deleted.status in (200, 204):
            self.created["secret_deleted"] = True

        # ---- template ----------------------------------------------------
        if not self.created["image"]:
            self.skip(O, "template owner cases", "no image available on the target node (set POLARSTAR_TEST_IMAGE)")
        else:
            created_tpl = self.check(O, "owner-admin bob creates a temp template via the node proxy", "POST",
                                     proxy + "/api/v1/template", "bob_oa", 201,
                                     body={"name": tpl, "image": self.created["image"], "osFamily": "linux",
                                           "defaultUser": "root", "defaultCpu": 1, "defaultMem": 512})
            if created_tpl.status == 201:
                self.created["template"] = tpl
            self.check(O, "manager records bob as the template owner (private)", "GET",
                       "/api/v1/cluster/templates?limit=500&fresh=true", "admin", 200,
                       predicate=lambda r: (any(i.get("node") == self.node and i.get("name") == tpl and
                                                i.get("owner") == u_bob and not i.get("public")
                                                for i in r.items()), "entry=%s" % tpl))
            for actor, who, expected in (("bob_oa", "owner-admin bob", True),
                                         ("carol_oa", "owner-admin carol", False),
                                         ("bob_sess", "password guest bob", True),
                                         ("carol_sess", "password guest carol", False),
                                         ("admin_cr", "admin-owned cluster-read", False)):
                self.check(O, "%s %s the private template" % (who, "sees" if expected else "does not see"),
                           "GET", "/api/v1/cluster/templates?limit=500&fresh=true", actor, 200,
                           predicate=lambda r, expected=expected: ((tpl in r.names()) == expected,
                                                                   "template=%s" % (tpl in r.names())))
            self.check(O, "owner-admin bob reads own template via the proxy", "GET",
                       proxy + "/api/v1/template/%s" % tpl, "bob_oa", 200)
            self.check(O, "owner-admin carol cannot read bob's private template", "GET",
                       proxy + "/api/v1/template/%s" % tpl, "carol_oa", 404)
            self.check(O, "admin can transfer the template to carol and make it public", "PUT",
                       "/api/v1/cluster/templates/%s/owner?node=%s" % (tpl, self.node), "admin", 200,
                       body={"owner": u_carol, "public": True})
            for actor, who, expected in (("bob_oa", "owner-admin bob", True),
                                         ("carol_oa", "owner-admin carol", True),
                                         ("carol_sess", "password guest carol", True)):
                self.check(O, "%s %s the public template" % (who, "sees" if expected else "does not see"),
                           "GET", "/api/v1/cluster/templates?limit=500&fresh=true", actor, 200,
                           predicate=lambda r, expected=expected: ((tpl in r.names()) == expected,
                                                                   "template=%s" % (tpl in r.names())))
            self.check(O, "public template is readable via the proxy", "GET",
                       proxy + "/api/v1/template/%s" % tpl, "bob_oa", 200)
            self.check(O, "public template is not writable by a non-owner", "DELETE",
                       proxy + "/api/v1/template/%s" % tpl, "bob_oa", 404)
            self.check(O, "admin can transfer the template back to bob (private)", "PUT",
                       "/api/v1/cluster/templates/%s/owner?node=%s" % (tpl, self.node), "admin", 200,
                       body={"owner": u_bob, "public": False})
            self.check(O, "proxy ?name= collection GET is rejected for templates", "GET",
                       proxy + "/api/v1/template?name=%s" % tpl, "bob_oa", 403)

        # ---- disposable guest (instance owner) ---------------------------
        if not self.created["template"]:
            self.skip(O, "guest owner cases", "no temporary template")
        elif self.skip_instance:
            self.skip(O, "guest owner cases", "POLARSTAR_SKIP_INSTANCE=1")
        else:
            self.created["guest_name"] = guest
            r = self.check(O, "owner-admin bob creates one tiny disposable guest", "POST",
                           "/api/v1/cluster/instances", "bob_oa", 201,
                           body={"node": self.node, "name": guest, "template": tpl, "maxCpu": 1,
                                 "maxMem": 524288, "labels": {"polarstar-permission": self.prefix}},
                           predicate=lambda r: ((r.json or {}).get("owner") == u_bob and
                                                bool((r.json or {}).get("uuid")),
                                                "owner=%s uuid=%s" % ((r.json or {}).get("owner"),
                                                                      (r.json or {}).get("uuid"))))
            payload = r.json or {}
            uuid = payload.get("uuid")
            if not uuid:
                self.skip(O, "remaining guest owner cases", "disposable guest creation failed")
            else:
                self.created["guest_uuid"] = uuid
                detail = "/api/v1/cluster/instances/%s?node=%s" % (uuid, self.node)
                for actor, who, expected in (("admin", "admin", True), ("bob_oa", "owner-admin bob", True),
                                             ("bob_cr", "cluster-read bob", True),
                                             ("carol_oa", "owner-admin carol", False),
                                             ("bob_sess", "password guest bob", True),
                                             ("carol_sess", "password guest carol", False),
                                             ("admin_cr", "admin-owned cluster-read", False)):
                    self.check(O, "%s %s the private guest" % (who, "sees" if expected else "does not see"),
                               "GET", detail, actor, 200 if expected else 404)
                for actor, who, expected in (("bob_oa", "owner-admin bob", True),
                                             ("carol_oa", "owner-admin carol", False),
                                             ("bob_sess", "password guest bob", True),
                                             ("carol_sess", "password guest carol", False)):
                    self.check(O, "%s %s the private guest in the list" % (who, "sees" if expected else "does not see"),
                               "GET", "/api/v1/cluster/instances?limit=500&fresh=true", actor, 200,
                               predicate=lambda r, expected=expected: (
                                   any(i.get("uuid") == uuid for i in r.items()) == expected,
                                   "present=%s" % any(i.get("uuid") == uuid for i in r.items())))
                self.check(O, "proxy ?name= collection GET is rejected for guests", "GET",
                           proxy + "/api/v1/instance?name=%s" % guest, "bob_oa", 403)
                self.check(O, "admin can transfer the guest to carol", "PUT",
                           "/api/v1/cluster/instances/%s/owner?node=%s" % (uuid, self.node), "admin", 200,
                           body={"owner": u_carol, "public": False})
                self.check(O, "owner-admin bob no longer sees the transferred guest", "GET",
                           detail, "bob_oa", 404)
                self.check(O, "owner-admin carol sees the transferred guest", "GET",
                           detail, "carol_oa", 200)
                self.check(O, "admin can transfer the guest back to bob", "PUT",
                           "/api/v1/cluster/instances/%s/owner?node=%s" % (uuid, self.node), "admin", 200,
                           body={"owner": u_bob, "public": False})
                self.check(O, "admin can make bob's guest public", "PUT",
                           "/api/v1/cluster/instances/%s/owner?node=%s" % (uuid, self.node), "admin", 200,
                           body={"owner": u_bob, "public": True})
                for actor, who, expected in (("carol_oa", "owner-admin carol", True),
                                             ("carol_sess", "password guest carol", True),
                                             ("bob_sess", "password guest bob", True)):
                    self.check(O, "%s %s the public guest" % (who, "sees" if expected else "does not see"),
                               "GET", detail, actor, 200 if expected else 404)
                self.check(O, "non-owner cannot delete a public guest (public is read-only)", "DELETE",
                           "/api/v1/cluster/instances/%s?node=%s" % (uuid, self.node), "carol_oa", (403, 404))
                # Some builds accept the delete; record what actually happened for cleanup.
                probe = self.request("GET", detail)
                if probe.status == 404:
                    self.created["guest_deleted"] = True
                if uuid and not self.created.get("guest_deleted"):
                    # A password guest owner operates its own VM: power action,
                    # visibility/owner self-service and no transfer to another
                    # account. Another guest keeps the same public row read-only.
                    state_probe = self.request("GET", detail)
                    state = str((state_probe.json or {}).get("state") or "").lower() if state_probe.status == 200 else ""
                    action = "shutdown" if state in ("running", "paused") else (
                        "start" if state in ("shutoff", "crashed") else "")
                    if action:
                        self.check(O, "password guest bob powers its own guest", "POST",
                                   "/api/v1/cluster/instances/%s/action" % uuid, "bob_sess", 200,
                                   body={"node": self.node, "action": action})
                    self.check(O, "password guest carol cannot power bob's public guest", "POST",
                               "/api/v1/cluster/instances/%s/action" % uuid, "carol_sess", 404,
                               body={"node": self.node, "action": "shutdown"})
                    self.check(O, "password guest bob keeps its own guest public", "PUT",
                               "/api/v1/cluster/instances/%s/owner?node=%s" % (uuid, self.node), "bob_sess", 200,
                               body={"owner": u_bob, "public": True})
                    self.check(O, "password guest bob cannot assign its guest to carol", "PUT",
                               "/api/v1/cluster/instances/%s/owner?node=%s" % (uuid, self.node), "bob_sess", 404,
                               body={"owner": u_carol, "public": False})
                    self.check(O, "password guest bob restores its guest private", "PUT",
                               "/api/v1/cluster/instances/%s/owner?node=%s" % (uuid, self.node), "bob_sess", 200,
                               body={"owner": u_bob, "public": False})
                    self.check(O, "password guest bob reads its own guest diagnostics", "GET",
                               proxy + "/api/v1/instance/%s/diagnostics" % uuid, "bob_sess", 200)

        # ---- read-only ownership checks for shared resources ------------
        networks = self.admin_list("networks")
        public_net = next((i for i in networks if isinstance(i, dict) and i.get("public") is True), None)
        if public_net:
            name = urllib.parse.quote(str(public_net.get("name", "")))
            node = str(public_net.get("node", ""))
            path = "/api/v1/cluster/networks/%s/owner" % name
            if node == "PolarStar":
                query = ""
            else:
                query = "?node=" + urllib.parse.quote(node)
            self.check(O, "owner-admin cannot take an admin-owned public network", "PUT",
                       path + query, "bob_oa", (403, 404), body={"owner": u_bob, "public": False})
        stores = self.admin_list("datastores")
        public_store = next((i for i in stores if isinstance(i, dict) and i.get("public") is True), None)
        if public_store:
            name = urllib.parse.quote(str(public_store.get("name", "")))
            node = urllib.parse.quote(str(public_store.get("node", self.node)))
            self.check(O, "owner-admin cannot reassign a datastore owner", "PUT",
                       "/api/v1/cluster/datastores/%s/owner?node=%s" % (name, node), "bob_oa", 403,
                       body={"owner": u_bob, "public": False})
        if self.admin_list("images"):
            self.check(O, "owner-admin images view hides admin-private images", "GET",
                       "/api/v1/cluster/images?limit=500&fresh=true", "bob_oa", 200,
                       predicate=lambda r: (all(
                           i.get("public") is True or (i.get("owner") or "admin") in (u_bob, u_carol)
                           for i in r.items()), "items=%d" % len(r.items())))

    # -- cleanup -----------------------------------------------------------
    def cleanup(self):
        if self.keep:
            print("KEEP       temporary users/tokens/resources left as requested")
            return

        def c(method, path, body=None, actor="admin"):
            return self.request(method, path, actor=actor, body=body)

        if self.created["guest_uuid"] and not self.created["guest_deleted"]:
            uuid = self.created["guest_uuid"]
            detail = "/api/v1/cluster/instances/%s?node=%s" % (uuid, self.node)
            r = c("GET", detail)
            if r.status == 200:
                state = (r.json or {}).get("state", "")
                if state not in ("shutoff", "crashed", "stopped"):
                    d = c("POST", "/api/v1/cluster/instances/%s/action" % uuid,
                          body={"node": self.node, "action": "destroy"})
                    self.cleanup_notes.append("guest.destroy=%s state=%s" % (d.status, state))
                    time.sleep(2)
                d = c("DELETE", "/api/v1/cluster/instances/%s?node=%s" % (uuid, self.node))
                self.cleanup_notes.append("guest.delete=%s" % d.status)
                if d.status in (200, 204):
                    self.created["guest_deleted"] = True
            elif r.status == 404:
                self.created["guest_deleted"] = True
                self.cleanup_notes.append("guest=already absent")
            else:
                self.residual.append("guest %s lookup status %s" % (uuid, r.status))

        if self.created["template"] and not self.created["template_deleted"]:
            tpl = urllib.parse.quote(self.created["template"])
            d = c("DELETE", "/api/v1/nodes/%s/proxy/api/v1/template/%s" % (self.node, tpl))
            if d.status == 409:
                d = c("DELETE", "/api/v1/nodes/%s/proxy/api/v1/template/%s?force=true" % (self.node, tpl))
            self.cleanup_notes.append("template.delete=%s" % d.status)
            if d.status in (200, 204, 404):
                self.created["template_deleted"] = True
            else:
                self.residual.append("template %s delete status %s" % (self.created["template"], d.status))

        if self.created["secret"] and not self.created["secret_deleted"]:
            d = c("DELETE", "/api/v1/nodes/%s/proxy/api/v1/secret/%s" %
                  (self.node, urllib.parse.quote(self.created["secret"])))
            self.cleanup_notes.append("secret.delete=%s" % d.status)
            if d.status in (200, 204, 404):
                self.created["secret_deleted"] = True
            else:
                self.residual.append("secret %s delete status %s" % (self.created["secret"], d.status))

        for tid in sorted(set(self.token_ids)):
            d = c("DELETE", "/api/v1/token/%s" % tid)
            self.cleanup_notes.append("token.revoke=%s" % d.status)
            if d.status not in (200, 204, 404):
                self.residual.append("token %s revoke status %s" % (tid, d.status))

        for key in ("bob", "carol"):
            name = self.users.get(key, {}).get("name")
            if not name:
                continue
            d = c("DELETE", "/api/user/%s" % name)
            self.cleanup_notes.append("user.delete.%s=%s" % (key, d.status))
            if d.status not in (200, 204, 404):
                self.residual.append("user %s delete status %s" % (name, d.status))

        # Verification through the API: nothing with our prefix may remain.
        users = self.request("GET", "/api/user")
        if users.status == 200:
            left = [u.get("name") for u in users.items() if str(u.get("name", "")).startswith(self.prefix)]
            if left:
                self.residual.append("users=%s" % ",".join(left))
        tokens = self.request("GET", "/api/v1/token")
        if tokens.status == 200:
            left = [t.get("name") for t in tokens.items() if str(t.get("name", "")).startswith(self.prefix)]
            if left:
                self.residual.append("tokens=%s" % ",".join(left))
        for kind in ("instances", "templates", "secrets", "environments"):
            path = "/api/v1/cluster/%s?limit=500&fresh=true" % kind
            r = self.request("GET", path)
            if r.status == 200:
                left = [i.get("name") for i in r.items() if str(i.get("name", "")).startswith(self.prefix)]
                if left:
                    self.residual.append("%s=%s" % (kind, ",".join(left)))

    # -- run / report ------------------------------------------------------
    def run(self):
        self.setup()
        if "admin" in self.areas:
            self.area_admin()
        if "guest" in self.areas:
            self.area_guest()
        if "groups" in self.areas:
            self.area_groups()
        if "owner" in self.areas:
            self.area_owner()

    def report(self):
        passed = [c for c in self.checks if c.get("ok") and not c.get("skipped")]
        failed = [c for c in self.checks if not c.get("ok") and not c.get("known_gap") and not c.get("skipped")]
        known = [c for c in self.checks if not c.get("ok") and c.get("known_gap")]
        skipped = [c for c in self.checks if c.get("skipped")]
        print("")
        print("Summary: %d PASS, %d FAIL, %d KNOWN-FAIL, %d SKIP" %
              (len(passed), len(failed), len(known), len(skipped)))
        if known:
            print("Known gaps (fix these, then rerun with POLARSTAR_STRICT=1):")
            for c in known:
                print("  - [%s] %s | %s" % (c["area"], c["desc"], c.get("known_gap", "")))
        if failed:
            print("Failures:")
            for c in failed:
                print("  - [%s] %s: %s %s -> %s" %
                      (c["area"], c["desc"], c.get("method", ""), c.get("path", ""), c.get("detail", "")))
        if self.cleanup_notes:
            print("Cleanup: " + ", ".join(self.cleanup_notes))
        if self.residual:
            print("Residual: " + ", ".join(self.residual))
        data = {
            "when": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
            "manager": self.base,
            "node": self.node,
            "prefix": self.prefix,
            "areas": self.areas,
            "summary": {"pass": len(passed), "fail": len(failed), "known_fail": len(known),
                        "skip": len(skipped), "total": len(self.checks)},
            "checks": self.checks,
            "cleanup": self.cleanup_notes,
            "residual": self.residual,
            "known_gaps": [c.get("known_gap") for c in known],
        }
        if self.results_path:
            with open(self.results_path, "w") as fh:
                json.dump(data, fh, indent=2, sort_keys=True)
        return 1 if failed or (self.strict and known) else 0


def main():
    suite = Suite()
    code = 0
    try:
        suite.run()
    except SystemExit:
        raise
    except KeyboardInterrupt:
        print("interrupted", file=sys.stderr)
        code = 130
    except Exception as exc:
        print("polarstar-permission: unexpected error: %s" % exc, file=sys.stderr)
        code = 2
    finally:
        try:
            suite.cleanup()
        except SystemExit:
            raise
        except Exception as exc:
            print("polarstar-permission: cleanup error: %s" % exc, file=sys.stderr)
            code = code or 2
    if code == 0:
        code = suite.report()
    else:
        suite.report()
    return code


if __name__ == "__main__":
    sys.exit(main())
