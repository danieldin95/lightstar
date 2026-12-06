import {Container} from "./container.js";
import {Role} from "../lib/role.js";
import {Location} from "../lib/location.js";
import {I18N} from "../lib/i18n.js";
import {TemplatesPage} from "../widget/automation/templatespage.js";
import {ImagesPage} from "../widget/automation/imagespage.js";
import {EnvironmentsPage} from "../widget/automation/environmentspage.js";
import {DeployKeysPage} from "../widget/automation/deploykeyspage.js";
import {TokensPage} from "../widget/automation/tokenspage.js";
import {TasksPage} from "../widget/automation/taskspage.js";

const TABS = [
    {id: "templates", icon: "bi-file-earmark-code", label: "guest templates", page: TemplatesPage},
    {id: "images", icon: "bi-disc", label: "registered images", page: ImagesPage},
    {id: "environments", icon: "bi-box-seam", label: "project environments", page: EnvironmentsPage},
    {id: "secrets", icon: "bi-key-fill", label: "deploy keys", page: DeployKeysPage},
    {id: "tokens", icon: "bi-key", label: "api tokens", page: TokensPage},
    {id: "tasks", icon: "bi-list-task", label: "background tasks", page: TasksPage},
];

// One "Automation" menu entry whose submenu switches between template, image,
// API token and background task management.
export class Automation extends Container {
    constructor(props) {
        super(props);
        if (!Role.isAdmin()) {
            Location.set("/");
            return;
        }
        this.current = "#index";
        const query = (Location.query("tab") || "").trim();
        this.tab = TABS.some((tab) => tab.id === query) ? query : "templates";
        this.render();
        this.loading();
    }

    tabHref(id) {
        const node = Location.query("node");
        let href = "#/automation?tab=" + id;
        if (node) {
            href += "&node=" + encodeURIComponent(node);
        }
        return href;
    }

    loading() {
        this.title(I18N.i("automation center"));
        const tab = TABS.find((item) => item.id === this.tab) || TABS[0];
        this.page = new tab.page({
            parent: this.id("#automation-content"),
        });
    }

    template() {
        let tabs = "";
        for (const tab of TABS) {
            const active = tab.id === this.tab;
            tabs += `
            <a class="devices-tab${active ? " is-active" : ""}" href="${this.tabHref(tab.id)}"
               role="tab" aria-selected="${active ? "true" : "false"}">
                <i class="bi ${tab.icon}" aria-hidden="true"></i>
                <span>${I18N.i(tab.label)}</span>
            </a>`;
        }
        return this.compile(`
        <div id="index">
        <div id="automation" class="card shadow automation-page">
            <div class="card-header">
                <div class="page-head">
                    <span class="page-mark tone-sky">
                        <img class="page-mark-logo" src="/static/images/automation.svg" alt="">
                    </span>
                    <span class="page-head-text">
                        <span class="page-head-title">{{'automation center' | i}}</span>
                        <span class="page-head-desc">{{'automation description' | i}}</span>
                    </span>
                </div>
            </div>
            <div class="devices-subnav" role="tablist">${tabs}</div>
            <div class="devices-content" id="automation-content"></div>
        </div>
        </div>`);
    }
}
