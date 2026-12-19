import {I18N} from "./i18n.js";

// Token permission groups are coarse presets. The server stores the expanded
// fine-grained scopes and the API reports both scopes and the derived groups.
// The mapping below must stay in sync with pkg/service/tokens.go.
const NODE_GROUPS = ["instance-read", "instance-write", "catalog-read", "catalog-write", "node-service"];
const MANAGER_GROUPS = ["cluster-read", "cluster-write", "env-automation", "owner-admin"];
// Manager presets a guest-owned token may hold. Cluster write is reserved for
// administrator-owned tokens; the API enforces the same rule on create.
const GUEST_MANAGER_GROUPS = ["cluster-read", "env-automation", "owner-admin"];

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
    "env-automation": ["catalog:r", "env:rw"],
    "owner-admin": ["catalog:rw", "image:rw", "guest:rw", "network:rw"],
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
    "env-automation": "catalog:r + env:rw",
    "owner-admin": "owner:rw",
};

function canonicalGroup(name) {
    return LEGACY_GROUP_ALIASES[name] || name;
}

// The same static token form is loaded by the node dashboard and PolarStar.
function isManagerShell() {
    return document.documentElement.getAttribute("data-manager") === "true";
}

function visibleGroups() {
    return (isManagerShell() ? MANAGER_GROUPS : NODE_GROUPS).slice();
}

export const GROUPS = [...NODE_GROUPS, ...MANAGER_GROUPS];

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

    // Password guests can browse PolarStar. A resource-scoped token can
    // only open its own sections, even if the owner is an administrator.
    static canReadCluster() {
        return !this.isToken() || this.hasAny("cluster:r", "cluster:rw");
    }

    static canWriteCluster() {
        return this.has("cluster:rw");
    }

    // Owner-scoped resource tokens get the same page-level actions as a
    // cluster writer on their resource, while the API enforces object ownership.
    static canReadGuests() {
        return this.canReadCluster() || this.has("guest:rw");
    }

    static canWriteGuests() {
        return this.canWriteCluster() || this.has("guest:rw");
    }

    static canReadNetworks() {
        return this.canReadCluster() || this.has("network:rw");
    }

    static canWriteNetworks() {
        return this.canWriteCluster() || this.has("network:rw");
    }

    static canReadCatalog() {
        return this.canReadCluster() || this.has("catalog:r") ||
            this.has("catalog:rw") || this.has("image:rw");
    }

    static canWriteCatalog() {
        return this.canWriteCluster() || this.has("catalog:rw") || this.has("image:rw");
    }

    static canReadResources() {
        return this.hasAny("catalog:rw", "image:rw", "guest:rw", "network:rw");
    }

    static canReadDatastores() {
        return this.canReadCluster() || this.canReadResources();
    }

    // Manager audit: administrators with cluster read (including admin-owned
    // cluster tokens) read everything; a guest password session reads its own
    // records. Guest-owned tokens keep their existing denial.
    static canReadAudit() {
        if (this.isManagerGuestSession()) {
            return true;
        }
        return this.isAdmin() && this.canReadCluster();
    }

    static canWriteAnyResource() {
        return this.canWriteCluster() || this.canWriteEnvironments() ||
            this.has("catalog:rw") || this.has("image:rw") ||
            this.has("guest:rw") || this.has("network:rw");
    }

    // Catalog-backed Codex credentials (Codex auth.json plus the DeepSeek and
    // codex-lb backend API keys). Auth is per account. On the manager any
    // password session (administrator or guest) manages its own record; a
    // token needs the backend's read scopes (catalog:*, cluster:*, env:rw or
    // admin), and image:rw alone is not a read scope even though
    // canReadCatalog() includes it for image listings. The node endpoint keeps
    // its secret:* token scopes and does not expose the manager UI.
    static canReadCodexAuth() {
        if (isManagerShell()) {
            if (!this.isToken()) {
                return true;
            }
            return this.hasAny("catalog:r", "catalog:rw", "cluster:r", "cluster:rw", "env:rw", "admin");
        }
        return this.hasAny("secret:r", "secret:rw");
    }

    // Self-management: on the manager a password session (admin or guest) and
    // a token with Environment automation (env:rw), Owner resources ·
    // read/write (catalog:rw) or admin may write its own record. A token without
    // one of those scopes (cluster:r / cluster:rw alone) stays read-only. The
    // node endpoint uses secret:rw.
    static canWriteCodexAuth() {
        if (isManagerShell()) {
            if (!this.isToken()) {
                return true;
            }
            return this.hasAny("env:rw", "catalog:rw", "admin");
        }
        return this.has("secret:rw");
    }

    // Managing another account's Codex auth (and listing users for the owner
    // selector) needs an administrator identity: admin role AND admin scope,
    // i.e. an admin password session or an admin-owned token carrying the
    // admin scope. Guest tokens and resource-scoped admin tokens cannot.
    static canManageOtherCodexAuth() {
        return isManagerShell() && this.isAdmin() && this.has("admin");
    }

    // Guest self-service access tokens: only the PolarStar manager exposes this
    // page, and only to guest identities (password session or guest-owned
    // token). An admin-owned resource token without the admin scope stays
    // denied, matching /api/v1/token. A password guest session can mint any
    // guest-allowed preset; a guest token can only mint presets whose complete
    // scope set it already holds (the server enforces the same subset rule).
    static canManageOwnTokens() {
        return isManagerShell() && !this.isAdmin();
    }

    static ownTokenGroups() {
        if (!this.canManageOwnTokens()) {
            return [];
        }
        if (!this.isToken()) {
            return GUEST_MANAGER_GROUPS.slice();
        }
        // The server's subset rule is literal (it does not treat catalog:rw as
        // covering catalog:r), so compare the exact expanded scopes rather than
        // using has(), which applies the rw-implies-r authorization rule.
        const held = this.scopes();
        return GUEST_MANAGER_GROUPS.filter((name) =>
            GROUP_SCOPE_MAP[name].every((scope) => held.indexOf(scope) >= 0));
    }

    // A manager guest password session manages its own environments and catalog
    // resources; every other guest browse/write capability stays gated by the
    // token scopes below. Owner-scoped tokens keep their explicit scope rules.
    static isManagerGuestSession() {
        return isManagerShell() && !this.isToken() && !this.isAdmin();
    }

    static canManageOwnCatalog() {
        return this.isManagerGuestSession();
    }

    static canWriteEnvironments(owner) {
        const own = owner === undefined || owner === $("hyper").attr("user");
        return this.canWriteCluster() ||
            ((this.has("env:rw") || this.isManagerGuestSession()) && own);
    }

    static canReadEnvironments() {
        return this.canReadCluster() || this.has("env:rw");
    }

    // Guest-owned tokens may only hold the three non-cluster-write manager
    // presets. An unknown owner type (the account list has not loaded yet)
    // keeps the full list so an administrator never loses the preset; the node
    // shell has no manager presets and is unaffected.
    static isGuestTokenOwner(ownerType) {
        if (!isManagerShell()) {
            return false;
        }
        const type = String(ownerType == null ? "" : ownerType).trim().toLowerCase();
        return !!type && type !== "admin";
    }

    static tokenGroupsForOwner(ownerType) {
        const groups = visibleGroups();
        if (!this.isGuestTokenOwner(ownerType)) {
            return groups;
        }
        return groups.filter((name) =>
            MANAGER_GROUPS.indexOf(name) < 0 || GUEST_MANAGER_GROUPS.indexOf(name) >= 0);
    }

    // Scope check. Non-token identities fall back to the administrator role;
    // token identities are authorized by their scopes (admin covers every
    // scope, exactly like the API's HasScope).
    static has(scope) {
        if (!this.isToken()) {
            return this.isAdmin();
        }
        const scopes = this.scopes();
        const value = String(scope);
        if (scopes.indexOf("admin") >= 0 || scopes.indexOf(value) >= 0) {
            return true;
        }
        return value.endsWith(":r") && scopes.indexOf(value.slice(0, -2) + ":rw") >= 0;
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
