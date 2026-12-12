// PolarStar dashboard entry: a standalone shell that renders the cluster
// overview and the guest/network/datastore management pages. It shares the
// static assets with the node dashboard but not its navigation or page graph.
// The section lives in the hash (#/cluster, #/guests, #/networks,
// #/datastores) so a reload keeps it and a link can point at a page. The
// sidebar is rendered by polarstar.html; this module only marks the active
// entry and translates its label.
import {I18N} from "./lib/i18n.js";
import {Template} from "./lib/template.js";
import {Container} from "./container/container.js";
import {Cluster} from "./container/cluster.js";
import {Guests} from "./container/polarstar-guests.js";
import {Networks} from "./container/polarstar-networks.js";
import {DataStores} from "./container/polarstar-datastores.js";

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

// #/guests and #/guests?x=1 both name the guests page; unknown values are
// reported as empty so the caller can fall back to the default page.
function currentPage() {
    const raw = String(window.location.hash || "").replace(/^#/, "");
    const path = raw.split("?")[0].replace(/^\/+/, "").replace(/\/+$/, "").toLowerCase();
    return PAGES[path] ? path : "";
}

export class PolarStarRouter {
    // {
    //   parent: "#container",
    // }
    constructor(props) {
        this.parent = props.parent;
        this.page = null;
        this.shown = "";
        window.addEventListener("hashchange", () => this.activate(currentPage()));
    }

    // activate normalizes the hash, rebuilds the page container and marks the
    // matching navigation entry. The previous page is destroyed first so late
    // API callbacks cannot write into the table that replaced it.
    activate(name) {
        if (!name) {
            window.history.replaceState(null, "", `#/${DEFAULT_PAGE}`);
            name = DEFAULT_PAGE;
        }
        if (name === this.shown) {
            return;
        }
        // A dialog left open by the previous page would keep its body backdrop.
        $(".modal-backdrop").remove();
        $("body").removeClass("modal-open").css("padding-right", "");
        if (this.page && typeof this.page.destroy === "function") {
            this.page.destroy();
        }
        this.shown = name;
        this.page = new PAGES[name]({parent: this.parent});
        $("#polarstar-tabs .polarstar-tab").each(function () {
            const tab = $(this);
            const active = tab.attr("data-tab") === name;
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
        this.activate(currentPage());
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

        new PolarStarRouter({parent: "#container"}).start();
    });
});
