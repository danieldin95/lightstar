// PolarStar dashboard entry: a standalone shell that renders the cluster
// overview and the guest/network/datastore management pages. It shares the
// static assets with the node dashboard but not its navigation or page graph.
// The section lives in the hash (#/cluster, #/guests, #/networks,
// #/datastores) so a reload keeps it and a link can point at a page. Guests
// also have a detail view at #/guests/<node>/<uuid>; the sidebar is rendered by
// polarstar.html, this module only marks the active entry and translates its
// label.
import {I18N} from "./lib/i18n.js";
import {Template} from "./lib/template.js";
import {Container} from "./container/container.js";
import {Cluster} from "./container/cluster.js";
import {Guests} from "./container/polarstar-guests.js";
import {GuestDetail} from "./container/polarstar-guest-detail.js";
import {NetworkDetail} from "./container/polarstar-network-detail.js";
import {DataStoreDetail} from "./container/polarstar-datastore-detail.js";
import {Networks} from "./container/polarstar-networks.js";
import {DataStores} from "./container/polarstar-datastores.js";
import {initPolarStarMenu, restorePolarStarMenu} from "./widget/polarstar-menu.js";
import {bindRowActionMenus} from "./widget/common/rowactions.js";

const PAGES = {
    cluster: Cluster,
    guests: Guests,
    networks: Networks,
    datastores: DataStores,
};

const DEFAULT_PAGE = "cluster";

// Navigation labels reuse the page names where the catalog already has them
// and the short form otherwise.
const TAB_LABELS = {
    cluster: "cluster",
    guests: "guests",
    networks: "tab networks",
    datastores: "tab datastores",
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
// networks/<node>/<name> and datastores/<node>/<name>.
function resolveRoute(route) {
    const page = route && PAGES[route.page] ? route.page : "";
    if (!page) {
        return null;
    }
    const parts = route.parts || [];
    if (parts.length === 0) {
        return {page, view: "list", parts: []};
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
        let resolved = resolveRoute(route);
        if (!resolved) {
            window.history.replaceState(null, "", `#/${DEFAULT_PAGE}`);
            resolved = resolveRoute({page: DEFAULT_PAGE, parts: []});
        }
        const key = resolved.view === "list"
            ? resolved.page
            : `${resolved.page}/${resolved.parts[0]}/${resolved.parts[1]}`;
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
            const key = TAB_LABELS[tab.attr("data-tab")];
            if (key) {
                tab.find(".polarstar-tab-label").text(I18N.i(key));
            }
        });

        restorePolarStarMenu();
        initPolarStarMenu();
        bindRowActionMenus();
        new PolarStarRouter({parent: "#container"}).start();
    });
});
