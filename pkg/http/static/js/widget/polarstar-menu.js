// The PolarStar rail keeps its own collapsed state and aggregates one counter
// per section (cluster, guests, networks, datastores, environments, automation,
// users). Counts come from the same manager list endpoints the pages use,
// so a menu badge never introduces a new backend surface.
import {ClusterApi} from "../api/clusterapi.js";
import {AuditApi} from "../api/auditapi.js";
import {UsersApi} from "../api/usersapi.js";
import {I18N} from "../lib/i18n.js";
import {Role} from "../lib/role.js";
import {Permission} from "../lib/permission.js";

const COLLAPSED_KEY = "polarstar.nav-collapsed";
const STATS_INTERVAL = 30000;

let statsSeq = 0;
let hashTimer = 0;
let statsTimer = 0;

// restorePolarStarMenu applies the saved state before the shell renders. The
// inline script in polarstar.html does the same before first paint; calling it
// here also covers a module loaded without that script.
export function restorePolarStarMenu() {
    try {
        if (localStorage.getItem(COLLAPSED_KEY) === "1") {
            document.documentElement.classList.add("polarstar-collapsed");
        }
    } catch (e) {
        // Private mode: keep the rail expanded.
    }
}

export function initPolarStarMenu() {
    const root = document.documentElement;
    const button = $("#polarstar-collapse");
    const apply = (collapsed) => {
        root.classList.toggle("polarstar-collapsed", collapsed);
        const label = I18N.i(collapsed ? "expand navigation" : "collapse navigation");
        button.attr("aria-expanded", String(!collapsed))
            .attr("aria-label", label)
            .attr("title", label);
    };
    apply(root.classList.contains("polarstar-collapsed"));
    button.off("click.polarstar").on("click.polarstar", () => {
        const collapsed = !root.classList.contains("polarstar-collapsed");
        apply(collapsed);
        try {
            localStorage.setItem(COLLAPSED_KEY, collapsed ? "1" : "0");
        } catch (e) {
            // The toggle still works for this page view.
        }
    });

    refreshPolarStarStats();
    // The manager probes newly registered nodes in the background; refresh a
    // couple of times early so the badges settle without waiting for the
    // regular interval.
    window.setTimeout(refreshPolarStarStats, 2500);
    window.setTimeout(refreshPolarStarStats, 8000);
    if (statsTimer) {
        window.clearInterval(statsTimer);
    }
    statsTimer = window.setInterval(refreshPolarStarStats, STATS_INTERVAL);
    // A page action can create or delete a resource without changing the hash,
    // so pages that mutate data can ask for an immediate refresh.
    document.addEventListener("polarstar:stats", () => refreshPolarStarStats());
    document.addEventListener("visibilitychange", () => {
        if (!document.hidden) {
            refreshPolarStarStats();
        }
    });
}

function setStat(key, text, title) {
    const badge = $(`[data-tab-count="${key}"]`);
    if (badge.length === 0) {
        return;
    }
    badge.text(text).attr("title", title).attr("aria-label", title);
}

function unavailable(key) {
    setStat(key, "—", I18N.i("statistics unavailable"));
}

function totalOf(resp) {
    if (resp && resp.metadata && Number.isFinite(Number(resp.metadata.total))) {
        return Number(resp.metadata.total);
    }
    return resp && Array.isArray(resp.items) ? resp.items.length : 0;
}

function ratio(active, total) {
    const a = active > 99 ? "99+" : String(active);
    const t = total > 999 ? "999+" : String(total);
    return `${a}/${t}`;
}

function countText(value) {
    return value > 99 ? "99+" : String(value);
}

// refreshPolarStarStats loads the section counters in parallel. A newer
// refresh invalidates older callbacks so the badges never regress to an
// older sample while a slower request is still in flight.
export function refreshPolarStarStats() {
    const seq = ++statsSeq;
    const api = new ClusterApi({silent: true});
    if (Permission.canReadCluster() || Permission.canReadResources()) {
        refreshClusterStats(api, seq);
        if (Permission.has("admin") && Role.isAdmin()) {
            refreshAdminStats(seq);
        }
    }
    if (Permission.canReadEnvironments()) {
        refreshEnvironmentStats(api, seq);
    }
    if (Permission.canReadCatalog()) {
        refreshCatalogStats(api, seq);
    }
    if (Permission.canReadAudit()) {
        refreshAuditStats(seq);
    }
}

function refreshClusterStats(api, seq) {
    api.nodes((resp) => {
        if (seq !== statsSeq) {
            return;
        }
        const items = (resp && Array.isArray(resp.items)) ? resp.items : [];
        const ready = items.filter((node) => node && node.status && node.status.state === "ready").length;
        const total = items.length || totalOf(resp);
        setStat("cluster", ratio(ready, total),
            `${ready} ${I18N.i("ready")} · ${total} ${I18N.i("nodes")}`);
    }, () => {
        if (seq === statsSeq) {
            unavailable("cluster");
        }
    });

    api.instances((resp) => {
        if (seq !== statsSeq) {
            return;
        }
        const items = (resp && Array.isArray(resp.items)) ? resp.items : [];
        const running = items.filter((item) => item && String(item.state) === "running").length;
        const total = items.length || totalOf(resp);
        setStat("guests", ratio(running, total),
            `${running} ${I18N.i("running")} · ${total} ${I18N.i("guests")}`);
    }, () => {
        if (seq === statsSeq) {
            unavailable("guests");
        }
    });

    api.networks((resp) => {
        if (seq !== statsSeq) {
            return;
        }
        const items = (resp && Array.isArray(resp.items)) ? resp.items : [];
        const active = items.filter((item) => item && String(item.state) === "active").length;
        const total = items.length || totalOf(resp);
        setStat("networks", ratio(active, total),
            `${active} ${I18N.i("active")} · ${total} ${I18N.i("networks")}`);
    }, () => {
        if (seq === statsSeq) {
            unavailable("networks");
        }
    });

    api.datastores((resp) => {
        if (seq !== statsSeq) {
            return;
        }
        const total = totalOf(resp);
        setStat("datastores", countText(total),
            `${total} ${I18N.i("datastores")}`);
    }, () => {
        if (seq === statsSeq) {
            unavailable("datastores");
        }
    });
}

function refreshEnvironmentStats(api, seq) {
    api.environments((resp) => {
        if (seq !== statsSeq) {
            return;
        }
        const total = totalOf(resp);
        setStat("environments", countText(total),
            `${total} ${I18N.i("environments")}`);
    }, () => {
        if (seq === statsSeq) {
            unavailable("environments");
        }
    });
}

function refreshCatalogStats(api, seq) {
    // Catalog status is the aggregated catalog size across nodes.
    let catalogs = {done: 0, total: 0};
    const bumpCatalog = (resp) => {
        catalogs.done++;
        catalogs.total += totalOf(resp);
        if (catalogs.done === 2 && seq === statsSeq) {
            setStat("catalog", countText(catalogs.total),
                `${catalogs.total} ${I18N.i("guest templates")} + ${I18N.i("registered images")}`);
        }
    };
    api.templates((resp) => {
        if (seq === statsSeq) {
            bumpCatalog(resp);
        }
    }, () => {
        if (seq === statsSeq) {
            unavailable("catalog");
        }
    });
    api.images((resp) => {
        if (seq === statsSeq) {
            bumpCatalog(resp);
        }
    }, () => {
        if (seq === statsSeq) {
            unavailable("catalog");
        }
    });
}

function refreshAdminStats(seq) {
    // Users are manager-local, not an aggregated node list; the Users page and
    // the UsersApi already use /api/user. That endpoint stays administrator-only
    // (PolarStar admits read-only guests), so a non-admin shell must not probe
    // it: the Users tab is not rendered and the badge would only collect a 403.
    if (Role.isAdmin()) {
        new UsersApi({silent: true}).list((result) => {
            if (seq !== statsSeq) {
                return;
            }
            const resp = result && result.resp;
            const total = totalOf(resp);
            setStat("users", countText(total), `${total} ${I18N.i("users")}`);
        }, () => {
            if (seq === statsSeq) {
                unavailable("users");
            }
        });
    }

}

// Administrators read the whole manager-local audit trail and a guest password
// session reads only its own records; other token sessions must not probe
// /api/audit (their Audit tab is removed at boot). This runs outside the
// admin-scope stats branch because guests have no admin scope.
function refreshAuditStats(seq) {
    new AuditApi({silent: true}).list({}, {limit: 1, offset: 0}, (resp) => {
        if (seq !== statsSeq) {
            return;
        }
        const total = totalOf(resp);
        setStat("audit", countText(total), `${total} ${I18N.i("audit records")}`);
    }, () => {
        if (seq === statsSeq) {
            unavailable("audit");
        }
    });
}
