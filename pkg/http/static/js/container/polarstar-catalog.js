import {Container} from "./container.js";
import {ClusterApi} from "../api/clusterapi.js";
import {I18N} from "../lib/i18n.js";
import {formatTime} from "../lib/time.js";

const TABS = [
    {id: "templates", icon: "bi-file-earmark-code", label: "guest templates"},
    {id: "images", icon: "bi-disc", label: "registered images"},
    {id: "secrets", icon: "bi-key-fill", label: "deploy keys"},
    {id: "tasks", icon: "bi-list-task", label: "background tasks"},
];

const escapeHtml = (value) => $("<div>").text(value == null ? "" : String(value)).html();

// Catalog is the manager-wide aggregate view: every row carries the node that
// owns the template/image/deploy key/task, and there is no node filter.
export class Catalog extends Container {
    constructor(props) {
        super(props);
        this.current = "#index";
        this.api = new ClusterApi({silent: true});
        this.tab = this.queryTab();
        this.items = [];
        this.errors = [];
        this.partial = false;
        this.needle = "";
        this.seq = 0;
        this.alive = true;
        this.onHash = () => this.syncRoute();
        this.render();
        this.loading();
    }

    queryTab() {
        const value = String(new URLSearchParams((window.location.hash.split("?")[1] || "")).get("tab") || "").toLowerCase();
        return TABS.some((tab) => tab.id === value) ? value : TABS[0].id;
    }

    hashFor(tab) {
        return `#/catalog?tab=${encodeURIComponent(tab || this.tab)}`;
    }

    loading() {
        this.title(I18N.i("catalog"));
        window.addEventListener("hashchange", this.onHash);
        $(this.id("#catalog-tabs")).on("click", ".devices-tab", (e) => {
            e.preventDefault();
            const tab = String($(e.currentTarget).attr("data-tab") || "");
            if (tab && tab !== this.tab) {
                window.location.hash = this.hashFor(tab);
            }
        });
        $(this.id("#catalog-refresh")).off("click").on("click", () => this.load());
        $(this.id("#catalog-filter")).off("input").on("input", (e) => {
            this.needle = String($(e.currentTarget).val() || "").trim().toLowerCase();
            this.renderTable();
        });
        this.load();
    }

    syncRoute() {
        if (!this.alive) {
            return;
        }
        const tab = this.queryTab();
        if (tab === this.tab) {
            return;
        }
        this.tab = tab;
        this.needle = "";
        const filter = $(this.id("#catalog-filter"));
        if (filter.length) {
            filter.val("");
        }
        this.load();
    }

    load() {
        const seq = ++this.seq;
        this.items = [];
        this.errors = [];
        this.partial = false;
        this.renderTabs();
        this.renderTable(I18N.i("loading"));
        const done = (resp) => {
            if (!this.alive || seq !== this.seq) {
                return;
            }
            resp = resp || {};
            this.items = Array.isArray(resp.items) ? resp.items : [];
            this.errors = Array.isArray(resp.errors) ? resp.errors : [];
            this.partial = !!(resp.metadata && resp.metadata.partial);
            this.renderBanner();
            this.renderTable();
        };
        const fail = (err) => {
            if (!this.alive || seq !== this.seq) {
                return;
            }
            this.items = [];
            this.partial = true;
            this.errors = [{node: "", code: "node_error", message: ClusterApi.reason(err || {})}];
            this.renderBanner();
            this.renderTable();
        };
        const options = {limit: 1000};
        switch (this.tab) {
        case "images":
            this.api.images(options, done, fail);
            break;
        case "secrets":
            this.api.secrets(options, done, fail);
            break;
        case "tasks":
            this.api.nodeTasks(options, done, fail);
            break;
        default:
            this.api.templates(options, done, fail);
        }
    }

    renderTabs() {
        const tabs = $(this.id("#catalog-tabs"));
        tabs.empty();
        for (const tab of TABS) {
            const active = tab.id === this.tab;
            const link = $("<a>", {
                "class": `devices-tab${active ? " is-active" : ""}`,
                href: this.hashFor(tab.id),
                "data-tab": tab.id,
                role: "tab",
                "aria-selected": active ? "true" : "false",
            });
            link.append($("<i>", {"class": `bi ${tab.icon}`, "aria-hidden": "true"}));
            link.append($("<span>").text(I18N.i(tab.label)));
            tabs.append(link);
        }
    }

    renderBanner() {
        const box = $(this.id("#catalog-banner"));
        box.empty();
        if (!this.partial && this.errors.length === 0) {
            box.addClass("d-none");
            return;
        }
        box.removeClass("d-none");
        const names = [];
        for (const item of this.errors) {
            const node = String(item.node || "");
            const code = String(item.code || "node_error");
            names.push(node ? `${node} · ${code}` : code);
        }
        const text = names.length ? names.join(", ") : I18N.i("partial cluster hint");
        box.html(`<div class="alert alert-warning mb-2" role="alert">
            <i class="bi bi-exclamation-triangle" aria-hidden="true"></i>
            ${escapeHtml(I18N.i("partial cluster"))}
            <span class="small d-block mt-1">${escapeHtml(text)}</span>
        </div>`);
    }

    columns() {
        switch (this.tab) {
        case "images":
            return ["node", "name", "datastore", "file", "format", "size"];
        case "secrets":
            return ["node", "name", "type", "fingerprint", "created"];
        case "tasks":
            return ["node", "id", "op", "target", "state", "progress", "created at"];
        default:
            return ["node", "name", "image", "version", "cpu", "memory", "protected"];
        }
    }

    row(item) {
        switch (this.tab) {
        case "images":
            return [item.node, item.name, item.datastore, item.file, item.format, this.bytes(item.size)];
        case "secrets":
            return [item.node, item.name, item.type, item.fingerprint, this.timestamp(item.createdAt)];
        case "tasks":
            return [item.node, item.id, item.op, item.target, item.state,
                `${Number(item.progress) || 0}%`, this.timestamp(item.createdAt)];
        default:
            return [item.node, item.name, item.image, item.version,
                item.defaultCpu == null ? "—" : item.defaultCpu,
                item.defaultMem == null ? "—" : `${item.defaultMem} MiB`,
                item.protected ? I18N.i("yes") : I18N.i("no")];
        }
    }

    timestamp(value) {
        return value ? formatTime(value) : "—";
    }

    bytes(value) {
        const size = Number(value) || 0;
        if (size <= 0) {
            return "—";
        }
        const units = ["B", "KiB", "MiB", "GiB", "TiB"];
        let index = 0;
        let n = size;
        while (n >= 1024 && index < units.length - 1) {
            n /= 1024;
            index++;
        }
        return `${n.toFixed(index === 0 ? 0 : 1)} ${units[index]}`;
    }

    renderTable(emptyText) {
        const body = $(this.id("#catalog-body"));
        const columns = this.columns();
        const head = $(this.id("#catalog-head"));
        head.html(columns.map((column) => `<th>${escapeHtml(I18N.i(column))}</th>`).join(""));
        const needle = this.needle;
        const rows = this.items.map((item) => ({item, cells: this.row(item)}))
            .filter(({cells}) => !needle || cells.some((value) => String(value || "").toLowerCase().includes(needle)));
        if (rows.length === 0) {
            body.html(`<tr><td colspan="${columns.length}" class="text-center text-muted py-4">
                ${escapeHtml(emptyText || I18N.i("no data to display"))}</td></tr>`);
            return;
        }
        body.html(rows.map(({item, cells}) => `<tr>${cells.map((value, index) => {
            const text = escapeHtml(value);
            return index === 0 ? `<td class="text-nowrap"><span class="node-name">${text}</span></td>` : `<td>${text}</td>`;
        }).join("")}</tr>`).join(""));
    }

    destroy() {
        this.alive = false;
        this.seq = 0;
        window.removeEventListener("hashchange", this.onHash);
    }

    template() {
        return this.compile(`
        <div id="index" class="polarstar-page">
        <div id="catalog-page-card" class="card shadow">
            <div class="card-header">
                <div class="page-head">
                    <span class="page-mark tone-sky"><img class="page-mark-logo" src="/static/images/catalog.svg" alt=""></span>
                    <span class="page-head-text">
                        <span class="page-head-title">{{'catalog' | i}}</span>
                        <span class="page-head-desc">{{'catalog description' | i}}</span>
                    </span>
                </div>
            </div>
            <div class="card-body">
                <div class="row card-body-hdl align-items-center">
                    <div class="col-auto mr-auto">
                        <div class="devices-subnav" role="tablist" id="catalog-tabs"></div>
                    </div>
                    <div class="col-auto d-flex align-items-center">
                        <div class="list-filter mr-2">
                            <i class="bi bi-search" aria-hidden="true"></i>
                            <input id="catalog-filter" type="search" class="form-control form-control-sm"
                                   autocomplete="off" placeholder="{{'filter files' | i}}">
                        </div>
                        <button id="catalog-refresh" type="button" class="btn btn-outline-dark btn-sm">
                            <i class="bi bi-arrow-clockwise" aria-hidden="true"></i>{{'refresh' | i}}
                        </button>
                    </div>
                </div>
                <div id="catalog-banner" class="d-none"></div>
                <div class="card-body-tbl">
                    <table class="table table-striped">
                        <thead><tr id="catalog-head"></tr></thead>
                        <tbody id="catalog-body"></tbody>
                    </table>
                </div>
            </div>
        </div>
        </div>`);
    }
}
