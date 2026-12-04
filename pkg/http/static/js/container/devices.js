import {I18N} from "../lib/i18n.js";
import {Location} from "../lib/location.js";
import {Container} from "./container.js";
import {Bridges} from "./bridges.js";
import {SRIOVPage} from "./sriov.js";


export class Devices {
    constructor({parent}) {
        const tab = Location.query("tab") === "sriov" ? "sriov" : "bridges";
        this.view = $(this.template(tab));
        this.view.find("[data-title]").text(I18N.i("device management"));
        this.view.find("[data-description]").text(I18N.i("device management description"));
        $(parent).empty().append(this.view);
        $(document).attr("title", I18N.i("device management") + " - " + (Container.alias() || "LightStar"));
        const content = this.view.find("[data-content]");
        if (tab === "sriov") {
            new SRIOVPage({parent: content, embedded: true});
        } else {
            new Bridges({parent: content, embedded: true});
        }
    }

    tabHref(tab) {
        const node = Location.query("node");
        return "#/devices?tab=" + tab + (node ? "&node=" + encodeURIComponent(node) : "");
    }

    template(tab) {
        return `
        <section class="card shadow devices-page" aria-labelledby="devices-title">
            <div class="card-header">
                <div class="page-head">
                    <span class="page-mark tone-sky"><i class="bi bi-cpu" aria-hidden="true"></i></span>
                    <span class="page-head-text">
                        <span class="page-head-title" id="devices-title" data-title></span>
                        <span class="page-head-desc" data-description></span>
                    </span>
                </div>
            </div>
            <div class="devices-subnav" role="tablist">
                <a class="devices-tab${tab === "bridges" ? " is-active" : ""}"
                   href="${this.tabHref("bridges")}" role="tab"
                   aria-selected="${tab === "bridges" ? "true" : "false"}">
                    <i class="bi bi-hdd-network" aria-hidden="true"></i>
                    <span>${I18N.i("node bridges")}</span>
                </a>
                <a class="devices-tab${tab === "sriov" ? " is-active" : ""}"
                   href="${this.tabHref("sriov")}" role="tab"
                   aria-selected="${tab === "sriov" ? "true" : "false"}">
                    <i class="bi bi-cpu" aria-hidden="true"></i>
                    <span>${I18N.i("sriov")}</span>
                </a>
            </div>
            <div class="devices-content" data-content></div>
        </section>`;
    }
}
