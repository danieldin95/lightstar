// PolarStar dashboard entry: a standalone shell that renders the cluster
// monitoring overview and the guest/network/datastore/environment management
// pages. It shares the static assets with the node dashboard but not its
// navigation or page graph. The section lives in the hash (#/dashboard,
// #/cluster, #/guests, #/networks, #/datastores, #/environments, #/catalog,
// #/audit, #/users) so a reload keeps it and a link can point at a page.
// Guests also have a detail view at #/guests/<node>/<uuid>; the sidebar is
// rendered by polarstar.html, this module only marks the active entry and
// translates its label.
import {I18N} from "./lib/i18n.js";
import {Template} from "./lib/template.js";
import {Permission} from "./lib/permission.js";
import {Role} from "./lib/role.js";
import {Container} from "./container/container.js";
import {Dashboard} from "./container/polarstar-dashboard.js";
import {Cluster, NodeDetail} from "./container/cluster.js";
import {Guests} from "./container/polarstar-guests.js";
import {GuestDetail} from "./container/polarstar-guest-detail.js";
import {NetworkDetail} from "./container/polarstar-network-detail.js";
import {DataStoreDetail} from "./container/polarstar-datastore-detail.js";
import {Networks} from "./container/polarstar-networks.js";
import {DataStores} from "./container/polarstar-datastores.js";
import {Environments, EnvironmentDetail} from "./container/polarstar-environments.js";
import {Catalog} from "./container/polarstar-catalog.js";
import {Audit} from "./container/polarstar-audit.js";
import {Users} from "./container/users.js";
import {AccessTokens} from "./container/access-tokens.js";
import {initPolarStarMenu, restorePolarStarMenu} from "./widget/polarstar-menu.js";
import {bindRowActionMenus} from "./widget/common/rowactions.js";

const PAGES = {
    dashboard: Dashboard,
    cluster: Cluster,
    guests: Guests,
    networks: Networks,
    datastores: DataStores,
    environments: Environments,
    catalog: Catalog,
    audit: Audit,
    users: Users,
    tokens: AccessTokens,
};

function canOpenPage(page) {
    if (page === "tokens") {
        // Guest self-service access tokens live on the manager only; the node
        // shell has no such page and administrators use the Users page.
        return Permission.canManageOwnTokens();
    }
    if (page === "environments") {
        return Permission.canReadEnvironments();
    }
    if (page === "catalog") {
        return Permission.canReadCatalog();
    }
    if (page === "guests") {
        return Permission.canReadGuests();
    }
    if (page === "networks") {
        return Permission.canReadNetworks();
    }
    if (page === "datastores") {
        return Permission.canReadDatastores();
    }
    if (page === "audit") {
        return Permission.canReadAudit();
    }
    const adminOnly = page === "users";
    return (Permission.canReadCluster() || Permission.canReadResources()) &&
        (!adminOnly || Role.isAdmin());
}

function defaultPage() {
    if (Permission.canReadCluster() || Permission.canReadResources()) {
        return "dashboard";
    }
    return Permission.canReadEnvironments() ? "environments" : "catalog";
}

// Navigation labels reuse the page names where the catalog already has them
// and the short form otherwise.
const TAB_LABELS = {
    dashboard: "dashboard",
    cluster: "cluster",
    guests: "guests",
    networks: "tab networks",
    datastores: "tab datastores",
    environments: "environments",
    catalog: "catalog",
    audit: "audit",
    users: "users",
    tokens: "access tokens",
};

// #/guests and #/guests?x=1 both name the guests list; #/guests/<node>/<uuid>
// names one guest. Unknown values are reported as empty so the caller can fall
// back to the default page.
function parseRoute() {
    const raw = String(window.location.hash || "").replace(/^#/, "").split("?")[0];
    const parts = raw.split("/").filter(Boolean).map((part) => decodeURIComponent(part));
    const page = parts.length > 0 ? parts[0].toLowerCase() : "";
    return {page, parts: parts.slice(1)};
}

// resolveRoute maps a parsed hash to a page constructor key and its props.
// Each management list has one detail route: guests/<node>/<uuid>,
// networks/<node>/<name>, datastores/<node>/<name> and
// environments/<name> (the manager records an environment by name).
function resolveRoute(route) {
    if (route?.page === "guests" && route.parts?.length === 2 && route.parts.every(Boolean) &&
        !Permission.canReadCluster() && Permission.has("env:rw")) {
        return {page: "environments", view: "guest-detail", parts: route.parts};
    }
    const page = route && PAGES[route.page] && canOpenPage(route.page) ? route.page : "";
    if (!page) {
        return null;
    }
    const parts = route.parts || [];
    if (parts.length === 0) {
        return {page, view: "list", parts: []};
    }
    if (parts.length === 1 && parts[0] && page === "environments") {
        return {page, view: "environment-detail", parts};
    }
    if (parts.length === 1 && parts[0] && page === "cluster") {
        return {page, view: "node-detail", parts};
    }
    if (parts.length === 2 && parts[0] && parts[1]) {
        if (page === "guests") {
            return {page, view: "guest-detail", parts};
        }
        if (page === "networks") {
            return {page, view: "network-detail", parts};
        }
        if (page === "datastores") {
            return {page, view: "datastore-detail", parts};
        }
    }
    return null;
}

// renderSidebarUser fills the rail's signed-in identity block from the shell's
// <hyper> element. The server renders the name/type as a fallback; this adds
// the initial avatar, translated role label and the "signed in as" tooltip,
// keeping the collapsed rail's avatar informative via its title.
function renderSidebarUser() {
    const block = $("#polarstar-user");
    if (block.length === 0) {
        return;
    }
    const name = String($("hyper").attr("user") || "").trim();
    const admin = Role.isAdmin();
    const role = admin ? I18N.i("administrator") : I18N.i("guest role");
    const signedIn = I18N.i("signed in as");
    block.toggleClass("is-admin", admin).toggleClass("is-guest", !admin);
    block.attr("title", `${signedIn}: ${name || "—"} (${role})`);
    block.attr("aria-label", `${signedIn}: ${name || "—"} (${role})`);
    block.find(".polarstar-user-avatar").text(name ? name.slice(0, 1).toUpperCase() : "?");
    block.find(".polarstar-user-name").text(name || "—");
    block.find(".polarstar-user-role").text(role);
}

// applyReadOnlyShell marks the document and the rail when the signed-in
// identity may read the cluster but not write it (a guest password session or a
// cluster:r token). The pages themselves hide every write entry; this only adds
// the visible read-only marker and the CSS fallback for the selection column.
function applyReadOnlyShell() {
    const readOnly = !Permission.canWriteAnyResource();
    document.documentElement.classList.toggle("polarstar-readonly", readOnly);
    if (!readOnly) {
        return;
    }
    const foot = $(".polarstar-side-foot");
    if (foot.length === 0 || $("#polarstar-readonly").length > 0) {
        return;
    }
    const chip = $("<span>", {id: "polarstar-readonly", "class": "polarstar-readonly-chip"})
        .attr("title", I18N.i("read only hint"))
        .attr("aria-label", I18N.i("read only hint"))
        .append($("<i>", {"class": "bi bi-lock-fill", "aria-hidden": "true"}))
        .append($("<span>").text(I18N.i("read only")));
    foot.prepend(chip);
}

export class PolarStarRouter {
    // {
    //   parent: "#container",
    // }
    constructor(props) {
        this.parent = props.parent;
        this.page = null;
        this.shown = "";
        window.addEventListener("hashchange", () => this.activate(parseRoute()));
    }

    // activate normalizes the hash, rebuilds the page container and marks the
    // matching navigation entry. The previous page is destroyed first so late
    // API callbacks cannot write into the table that replaced it.
    activate(route) {
        // Automation was renamed to Catalog. Keep old links working; the hash
        // query (tab/node) is preserved.
        if (route && route.page === "automation") {
            const raw = window.location.hash.includes("?")
                ? window.location.hash.slice(window.location.hash.indexOf("?"))
                : "";
            const params = new URLSearchParams(raw.replace(/^\?/, ""));
            // The short-lived Automation > Environments URL goes back to the
            // restored standalone Environments page; other old links map to
            // the renamed Catalog page.
            const next = params.get("tab") === "environments"
                ? "#/environments"
                : "#/catalog" + raw;
            window.history.replaceState(null, "", next);
            route = parseRoute();
        }
        let resolved = resolveRoute(route);
        if (!resolved) {
            const page = defaultPage();
            window.history.replaceState(null, "", `#/${page}`);
            resolved = resolveRoute({page, parts: []});
            if (!resolved) {
                return;
            }
        }
        // The users page switches between "users" and "access tokens" via the
        // hash query; include it in the identity so a tab change re-creates
        // the page instead of being treated as the same list view.
        const key = resolved.view === "list"
            ? (resolved.page === "users" ? `users:${window.location.hash}` : resolved.page)
            : `${resolved.page}/${resolved.parts.join("/")}`;
        if (key === this.shown) {
            return;
        }
        // A dialog left open by the previous page would keep its body backdrop.
        $(".modal-backdrop").remove();
        $("body").removeClass("modal-open").css("padding-right", "");
        if (this.page && typeof this.page.destroy === "function") {
            this.page.destroy();
        }
        this.shown = key;
        if (resolved.view === "guest-detail") {
            this.page = new GuestDetail({
                parent: this.parent,
                node: resolved.parts[0],
                uuid: resolved.parts[1],
            });
        } else if (resolved.view === "network-detail") {
            this.page = new NetworkDetail({
                parent: this.parent,
                node: resolved.parts[0],
                name: resolved.parts[1],
            });
        } else if (resolved.view === "datastore-detail") {
            this.page = new DataStoreDetail({
                parent: this.parent,
                node: resolved.parts[0],
                name: resolved.parts[1],
            });
        } else if (resolved.view === "environment-detail") {
            this.page = new EnvironmentDetail({
                parent: this.parent,
                name: resolved.parts[0],
            });
        } else if (resolved.view === "node-detail") {
            this.page = new NodeDetail({
                parent: this.parent,
                name: resolved.parts[0],
            });
        } else {
            this.page = new PAGES[resolved.page]({parent: this.parent});
        }
        $("#polarstar-tabs .polarstar-tab").each(function () {
            const tab = $(this);
            const active = tab.attr("data-tab") === resolved.page;
            tab.toggleClass("active", active);
            if (active) {
                tab.attr("aria-current", "page");
            } else {
                tab.removeAttr("aria-current");
            }
        });
        window.scrollTo(0, 0);
    }

    start() {
        this.activate(parseRoute());
    }
}

$(function () {
    I18N.promise().then(function () {
        // Registers the shared art-template imports (i18n and byte formatters).
        new Template();
        Container.alias("PolarStar");

        // Replace only the label: the icon markup stays part of the shell.
        $("#polarstar-tabs .polarstar-tab").each(function () {
            const tab = $(this);
            if (!canOpenPage(tab.attr("data-tab"))) {
                tab.remove();
                return;
            }
            const key = TAB_LABELS[tab.attr("data-tab")];
            if (key) {
                tab.find(".polarstar-tab-label").text(I18N.i(key));
            }
        });

        restorePolarStarMenu();
        initPolarStarMenu();
        renderSidebarUser();
        applyReadOnlyShell();
        bindRowActionMenus();
        new PolarStarRouter({parent: "#container"}).start();
    });
});
