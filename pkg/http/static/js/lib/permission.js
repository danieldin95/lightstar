import {I18N} from "./i18n.js";

// Token permission groups are coarse presets. The server stores the expanded
// fine-grained scopes and the API reports both scopes and the derived groups.
// The mapping below must stay in sync with pkg/service/tokens.go.
const GROUP_ORDER = ["instance-read", "instance-write", "catalog-read", "catalog-write", "node-service", "cluster-read", "cluster-write"];

const GROUP_SCOPE_MAP = {
    "instance-read": ["instance:r"],
    "instance-write": ["instance:rw"],
    "catalog-read": ["template:r", "image:r", "secret:r"],
    "catalog-write": ["template:rw", "image:rw", "secret:rw"],
    "node-service": [
        "node:identity:r", "node:facts:r",
        "node:instances:r", "node:instances:rw",
        "node:networks:r", "node:networks:rw",
        "node:datastores:r", "node:datastores:rw", "node:catalog:r",
    ],
    "cluster-read": ["cluster:r"],
    "cluster-write": ["cluster:r", "cluster:rw"],
};

// The pre-rename identifiers are still accepted by the API and may appear in
// cached responses from an older server; normalize them to the canonical names.
const LEGACY_GROUP_ALIASES = {
    "ci-read": "instance-read",
    "ci-write": "instance-write",
    "admin-read": "catalog-read",
    "admin-write": "catalog-write",
};

// Compact capability names for badges.
const GROUP_SHORT_LABELS = {
    "instance-read": "instances:r",
    "instance-write": "instances:rw",
    "catalog-read": "catalog:r",
    "catalog-write": "catalog:rw",
    "node-service": "node:svc",
    "cluster-read": "cluster:r",
    "cluster-write": "cluster:rw",
};

function canonicalGroup(name) {
    return LEGACY_GROUP_ALIASES[name] || name;
}

// The same static token form is loaded by the node dashboard and PolarStar.
// cluster-* scopes are manager-only, so only the manager shell (which sets
// data-manager on <html>) offers them; the node API rejects them anyway.
function isManagerShell() {
    return document.documentElement.getAttribute("data-manager") === "true";
}

function visibleGroups() {
    if (isManagerShell()) {
        // PolarStar's token API accepts only cluster scopes (+ admin, which is
        // not a preset); node-side presets would be rejected, so do not offer
        // them in the manager's token dialog.
        return GROUP_ORDER.filter((name) => name.indexOf("cluster-") === 0);
    }
    return GROUP_ORDER.filter((name) => name.indexOf("cluster-") !== 0);
}

export const GROUPS = GROUP_ORDER;

export const GROUP_SCOPES = GROUP_SCOPE_MAP;

function split(value) {
    return String(value == null ? "" : value).split(/\s+/).filter(Boolean);
}

function uniq(values) {
    const out = [];
    for (const value of values) {
        if (value && out.indexOf(value) < 0) {
            out.push(value);
        }
    }
    return out;
}

// Cached snapshot of the identity. It is filled from the server-rendered
// <hyper scopes groups> attributes and refreshed from GET /api/hyper through
// Permission.set().
const state = {
    loaded: false,
    scopes: [],
    groups: [],
    token: false,
};

// Permission answers "what may the signed-in identity do?" for the Dashboard.
//
// A token-authenticated identity is authorized by its scopes: an admin-owned
// token without a write scope cannot write either, matching the v1 API. The
// legacy standalone pages (browser tests, widgets rendered without the server
// shell) have no <hyper> element and keep the old admin behaviour so every
// action stays available.
export class Permission {
    // Canonical group list, in the order the server uses.
    static get GROUPS() {
        return visibleGroups();
    }

    // Re-read the server-rendered attributes; used after a login or in tests.
    static reset() {
        state.loaded = false;
        state.scopes = [];
        state.groups = [];
        state.token = false;
    }

    // API refresh: GET /api/hyper reports the authenticated caller's scopes and
    // groups. Password sessions send neither, which clears the token state.
    static set(scopes, groups) {
        const list = Array.isArray(scopes) ? scopes.map(String) : split(scopes);
        const derived = (Array.isArray(groups) ? groups.map(String) : split(groups)).map(canonicalGroup);
        state.scopes = uniq(list);
        state.groups = uniq(derived);
        if (!state.groups.length) {
            state.groups = this.deriveGroups(state.scopes);
        }
        state.token = state.scopes.length > 0;
        state.loaded = true;
        const hyper = $("hyper");
        if (hyper.length) {
            hyper.attr("scopes", state.scopes.join(" "));
            hyper.attr("groups", state.groups.join(" "));
        }
    }

    static read() {
        if (state.loaded) {
            return;
        }
        const hyper = $("hyper");
        state.scopes = [];
        state.groups = [];
        state.token = false;
        if (hyper.length) {
            state.scopes = uniq(split(hyper.attr("scopes")));
            state.groups = uniq(split(hyper.attr("groups")).map(canonicalGroup));
            if (!state.groups.length) {
                state.groups = this.deriveGroups(state.scopes);
            }
            state.token = state.scopes.length > 0;
        }
        state.loaded = true;
    }

    static scopes() {
        this.read();
        return state.scopes.slice();
    }

    static groups() {
        this.read();
        return state.groups.slice();
    }

    // A token identity always carries at least one scope; password sessions and
    // the legacy shell-less pages carry none.
    static isToken() {
        this.read();
        return state.token;
    }

    // Administrator role, or the legacy shell-less page which historically
    // behaved as an administrator.
    static isAdmin() {
        const hyper = $("hyper");
        if (hyper.length === 0) {
            return true;
        }
        return (hyper.attr("role") || "").trim().toLowerCase() === "admin";
    }

    // Guest token logins may open the Automation Center as soon as they carry
    // any scope; password guests still have no access.
    static canAutomation() {
        return this.isAdmin() || this.isToken();
    }

    // Cluster writes (node registry, guests, networks, datastores and
    // environments) require the cluster:rw scope. A password administrator
    // session has it, a password guest session and a cluster:r token do not;
    // the server enforces the same rule in clusterAccessAllowed(). Both the
    // PolarStar pages and their row/batch actions gate on this single answer.
    static canWriteCluster() {
        return this.has("cluster:rw");
    }

    // Scope check. Non-token identities fall back to the administrator role;
    // token identities are authorized by their scopes (admin covers every
    // scope, exactly like the API's HasScope).
    static has(scope) {
        if (!this.isToken()) {
            return this.isAdmin();
        }
        const scopes = this.scopes();
        return scopes.indexOf("admin") >= 0 || scopes.indexOf(String(scope)) >= 0;
    }

    static hasAny(...scopes) {
        if (scopes.length === 1 && Array.isArray(scopes[0])) {
            scopes = scopes[0];
        }
        if (!this.isToken()) {
            return this.isAdmin();
        }
        return scopes.some((scope) => this.has(scope));
    }

    static groupScopes(name) {
        return (GROUP_SCOPE_MAP[canonicalGroup(name)] || []).slice();
    }

    // Derive the groups whose complete scope set is present. Used for API
    // responses created before `groups` existed and for defensive display.
    static deriveGroups(scopes) {
        const have = new Set(Array.isArray(scopes) ? scopes : []);
        return visibleGroups().filter((name) =>
            GROUP_SCOPE_MAP[name].every((scope) => have.has(scope)));
    }

    static groupLabel(name) {
        const key = "permission group " + canonicalGroup(name);
        return I18N.i(key) || name;
    }

    // Short capability name shown in badges; the raw group id stays in the
    // data attribute and tooltip for API/CLI compatibility.
    static groupShortLabel(name) {
        return GROUP_SHORT_LABELS[canonicalGroup(name)] || name;
    }

    static groupDescription(name) {
        const key = "permission group " + canonicalGroup(name) + " description";
        return I18N.i(key) || "";
    }
}
