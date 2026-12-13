import {Container} from "./container.js";
import {ClusterApi} from "../api/clusterapi.js";
import {I18N} from "../lib/i18n.js";
import {Permission} from "../lib/permission.js";
import {hideModal} from "../lib/modal.js";
import {formatTime} from "../lib/time.js";

const TABS = [
    {id: "templates", icon: "bi-file-earmark-code", label: "guest templates"},
    {id: "images", icon: "bi-disc", label: "registered images"},
    {id: "secrets", icon: "bi-key-fill", label: "deploy keys"},
    {id: "tasks", icon: "bi-list-task", label: "background tasks"},
];

const escapeHtml = (value) => $("<div>").text(value == null ? "" : String(value)).html();

// The manager copies the catalog in this fixed order (deploy keys, images,
// templates) because a template references an image. The dialog keeps the
// order visible but lets the operator select any subset.
const SYNC_RESOURCES = ["secrets", "images", "templates"];

// Task stages are the manager's resource pass names plus "done"; unknown
// stages stay readable instead of showing the i18n key.
function syncStageLabel(stage, state) {
    const value = String(stage || "").toLowerCase();
    if (!value) {
        return state === "running" ? I18N.i("sync in progress") : "—";
    }
    const key = `sync stage ${value}`;
    const label = I18N.i(key);
    return label === key ? value : label;
}

// One task item looks like "secret/deploy-a: created" or
// "image/ubuntu: skipped (already exists)"; the status word after the first
// colon is what the summary counts.
function syncItemStatus(item) {
    const match = String(item || "").match(/(?:^|:\s*)(created|skipped|failed)\b/i);
    return match ? match[1].toLowerCase() : "";
}

// Catalog is the manager-wide aggregate view: every row carries the node that
// owns the template/image/deploy key/task, and there is no node filter.
export class Catalog extends Container {
    constructor(props) {
        super(props);
        this.current = "#index";
        // Catalog sync is a cluster write: only a cluster:rw identity gets the
        // page action and its dialog; a guest shell never renders either.
        this.writer = Permission.canWriteCluster();
        this.api = new ClusterApi({silent: true});
        this.tab = this.queryTab();
        this.items = [];
        this.errors = [];
        this.partial = false;
        this.needle = "";
        this.seq = 0;
        this.alive = true;
        this.onHash = () => this.syncRoute();
        // Catalog sync dialog state: the node list, the followed task id and
        // its poll timer. syncStarted marks that a task was submitted so the
        // close handler refreshes the table and the rail counters.
        this.syncNodes = [];
        this.syncTaskId = "";
        this.syncTimer = 0;
        this.syncStarted = false;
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
        if (this.writer) {
            $(this.id("#catalog-sync")).off("click.polarstar").on("click.polarstar", () => this.openSync());
            $(this.id("#catalog-sync-source")).off("change.polarstar").on("change.polarstar", () => {
                this.fillSyncTargets(String($(this.id("#catalog-sync-source")).val() || ""), "");
            });
            $(this.id("#catalog-sync-submit")).off("click.polarstar").on("click.polarstar", () => this.submitSync());
            $(this.id("#catalog-sync-close")).off("click.polarstar").on("click.polarstar", () => this.closeSync());
            $(this.id("#catalog-sync-modal"))
                .off("hidden.bs.modal.polarstar")
                .on("hidden.bs.modal.polarstar", () => this.afterSyncClosed());
        }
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

    // ---- catalog sync ----------------------------------------------------
    // The dialog copies deploy keys, images and templates from a source node to
    // a target node. The manager starts a cluster task and the dialog follows
    // it every second, showing the stage, the item list and the per-status
    // summary until the task is done or failed.

    openSync() {
        if (!this.writer) {
            return;
        }
        this.syncStarted = false;
        this.syncTaskId = "";
        this.syncNodes = [];
        this.stopSyncPolling();
        this.syncError("");
        $(this.id("#catalog-sync-form")).removeClass("d-none");
        $(this.id("#catalog-sync-progress")).addClass("d-none");
        $(this.id("#catalog-sync-summary")).addClass("d-none").removeClass("alert-success alert-warning").text("");
        $(this.id("#catalog-sync-items")).empty();
        $(this.id("#catalog-sync-task")).text("—");
        $(this.id("#catalog-sync-bar")).css("width", "0%").attr("aria-valuenow", "0")
            .removeClass("bg-danger").addClass("bg-info");
        $(this.id("#catalog-sync-stage")).text("—");
        $(this.id("#catalog-sync-percent")).text("0%");
        $(this.id("#catalog-sync-datastore")).val("");
        $(this.id("#catalog-sync-submit")).removeClass("d-none").prop("disabled", true);
        $(this.id("#catalog-sync-close")).prop("disabled", false);
        $(this.id("#catalog-sync-modal")).find("[data-sync-resource]").prop("checked", true);
        $(this.id("#catalog-sync-source, #catalog-sync-target")).empty()
            .append(new Option(I18N.i("loading nodes"), ""));
        $(this.id("#catalog-sync-modal")).modal("show");
        this.loadSyncNodes();
    }

    // Source and target both come from the manager's node registry; the target
    // list excludes whichever node is the source.
    loadSyncNodes() {
        this.api.nodes((resp) => {
            if (!this.alive) {
                return;
            }
            const items = (resp && Array.isArray(resp.items)) ? resp.items : [];
            this.syncNodes = items.filter((node) => node && node.name && node.disabled !== true)
                .map((node) => ({
                    name: String(node.name),
                    state: node.status && node.status.state ? String(node.status.state) : "",
                }));
            this.fillSyncSelects();
        }, (err) => {
            if (!this.alive) {
                return;
            }
            this.syncNodes = [];
            this.fillSyncSelects();
            this.syncError(ClusterApi.reason(err || {}));
        });
    }

    syncNodeLabel(node) {
        return node.state ? `${node.name} · ${node.state}` : node.name;
    }

    // fillSyncSelects keeps a previously picked pair when it is still valid and
    // otherwise defaults to the first two nodes.
    fillSyncSelects() {
        const source = $(this.id("#catalog-sync-source"));
        const target = $(this.id("#catalog-sync-target"));
        const previousSource = String(source.val() || "");
        const previousTarget = String(target.val() || "");
        source.empty();
        target.empty();
        if (this.syncNodes.length === 0) {
            source.append(new Option(I18N.i("no ready nodes"), ""));
            target.append(new Option(I18N.i("sync wait nodes"), ""));
            this.syncSubmitEnabled(false);
            return;
        }
        for (const node of this.syncNodes) {
            source.append(new Option(this.syncNodeLabel(node), node.name));
        }
        const names = this.syncNodes.map((node) => node.name);
        const picked = names.indexOf(previousSource) >= 0 ? previousSource : names[0];
        source.val(picked);
        this.fillSyncTargets(picked, previousTarget);
    }

    fillSyncTargets(sourceName, preferred) {
        const target = $(this.id("#catalog-sync-target"));
        target.empty();
        const others = this.syncNodes.filter((node) => node.name !== sourceName);
        for (const node of others) {
            target.append(new Option(this.syncNodeLabel(node), node.name));
        }
        if (others.length === 0) {
            target.append(new Option(I18N.i("sync wait nodes"), ""));
            this.syncSubmitEnabled(false);
            return;
        }
        const names = others.map((node) => node.name);
        target.val(names.indexOf(preferred) >= 0 ? preferred : names[0]);
        this.syncSubmitEnabled(true);
    }

    syncSubmitEnabled(enabled) {
        const submit = $(this.id("#catalog-sync-submit"));
        if (submit.hasClass("d-none")) {
            return;
        }
        submit.prop("disabled", !enabled);
    }

    syncError(message) {
        const box = $(this.id("#catalog-sync-error"));
        if (!message) {
            box.addClass("d-none").text("");
            return;
        }
        box.removeClass("d-none").text(String(message));
    }

    syncResourceValue(kind) {
        return $(this.id(`#catalog-sync-${kind}`)).prop("checked") === true;
    }

    submitSync() {
        if (!this.writer) {
            return;
        }
        const source = String($(this.id("#catalog-sync-source")).val() || "");
        const target = String($(this.id("#catalog-sync-target")).val() || "");
        if (!source || !target || source === target) {
            this.syncError(I18N.i("sync select nodes"));
            return;
        }
        const resources = SYNC_RESOURCES.filter((kind) => this.syncResourceValue(kind));
        if (resources.length === 0) {
            this.syncError(I18N.i("sync select resources"));
            return;
        }
        const names = {};
        for (const kind of SYNC_RESOURCES) {
            names[kind] = [];
        }
        const body = {source: source, target: target, resources: resources, names: names};
        const datastore = String($(this.id("#catalog-sync-datastore")).val() || "").trim();
        if (datastore) {
            body.datastore = datastore;
        }
        this.syncError("");
        $(this.id("#catalog-sync-form")).addClass("d-none");
        $(this.id("#catalog-sync-progress")).removeClass("d-none");
        $(this.id("#catalog-sync-stage")).text(I18N.i("sync in progress"));
        $(this.id("#catalog-sync-percent")).text("0%");
        $(this.id("#catalog-sync-submit")).prop("disabled", true);
        $(this.id("#catalog-sync-close")).prop("disabled", true);
        $(this.id("#catalog-sync-items")).empty();
        $(this.id("#catalog-sync-summary")).addClass("d-none").text("");
        this.api.syncCatalog(body, (resp) => {
            if (!this.alive) {
                return;
            }
            resp = resp || {};
            const taskId = String(resp.taskId || "");
            if (!taskId) {
                this.syncFormError(I18N.i("failed"));
                return;
            }
            this.syncStarted = true;
            this.syncTaskId = taskId;
            $(this.id("#catalog-sync-task")).text(taskId);
            this.startSyncPolling(taskId);
        }, (err) => {
            if (!this.alive) {
                return;
            }
            this.syncFormError(ClusterApi.reason(err || {}));
        });
    }

    // A request failure happens before a task exists: put the form back so the
    // operator can fix the selection, and keep the server message visible.
    syncFormError(message) {
        $(this.id("#catalog-sync-progress")).addClass("d-none");
        $(this.id("#catalog-sync-form")).removeClass("d-none");
        $(this.id("#catalog-sync-submit")).prop("disabled", false);
        $(this.id("#catalog-sync-close")).prop("disabled", false);
        this.syncError(message);
    }

    startSyncPolling(taskId) {
        this.stopSyncPolling();
        const tick = () => {
            if (!this.alive || this.syncTaskId !== taskId) {
                return;
            }
            this.api.task(taskId, (task) => {
                if (!this.alive || this.syncTaskId !== taskId) {
                    return;
                }
                task = task || {};
                this.renderSyncTask(task);
                const state = String(task.state || "").toLowerCase();
                if (state === "done" || state === "failed") {
                    this.stopSyncPolling();
                    this.finishSync();
                }
            }, (err) => {
                if (!this.alive) {
                    return;
                }
                this.stopSyncPolling();
                this.syncError(ClusterApi.reason(err || {}));
                $(this.id("#catalog-sync-submit")).prop("disabled", false);
                $(this.id("#catalog-sync-close")).prop("disabled", false);
            });
        };
        this.syncTimer = window.setInterval(tick, 1000);
        tick();
    }

    stopSyncPolling() {
        if (this.syncTimer) {
            window.clearInterval(this.syncTimer);
            this.syncTimer = 0;
        }
    }

    renderSyncTask(task) {
        const state = String(task.state || "").toLowerCase();
        const progress = Math.max(0, Math.min(100, Number(task.progress) || 0));
        $(this.id("#catalog-sync-stage")).text(syncStageLabel(task.stage, state));
        $(this.id("#catalog-sync-percent")).text(`${progress}%`);
        $(this.id("#catalog-sync-bar"))
            .css("width", `${progress}%`)
            .attr("aria-valuenow", String(progress))
            .toggleClass("bg-danger", state === "failed")
            .toggleClass("bg-info", state !== "failed");
        if (task.target) {
            $(this.id("#catalog-sync-task")).attr("title", String(task.target));
        }
        const items = Array.isArray(task.items) ? task.items : [];
        this.renderSyncItems(items);
        if (state === "done" || state === "failed") {
            this.renderSyncSummary(items, task);
        }
    }

    // Items are data, not markup: escape before injecting and colour the status
    // badge from the same status word the summary counts.
    renderSyncItems(items) {
        const box = $(this.id("#catalog-sync-items"));
        if (!items || items.length === 0) {
            box.empty();
            return;
        }
        box.html(items.map((item) => {
            const text = String(item == null ? "" : item);
            const status = syncItemStatus(text);
            const tone = status === "failed" ? "badge-danger"
                : status === "skipped" ? "badge-secondary" : "badge-success";
            const badge = status ? `<span class="badge ${tone} mr-2">${escapeHtml(I18N.i(status))}</span>` : "";
            return `<div class="d-flex align-items-start mb-1">${badge}
                <span class="text-truncate" title="${escapeHtml(text)}">${escapeHtml(text)}</span></div>`;
        }).join(""));
    }

    syncCounts(items) {
        const counts = {created: 0, skipped: 0, failed: 0};
        for (const item of items || []) {
            const status = syncItemStatus(item);
            if (status) {
                counts[status] += 1;
            }
        }
        return counts;
    }

    renderSyncSummary(items, task) {
        const counts = this.syncCounts(items);
        const state = String(task.state || "").toLowerCase();
        const text = I18N.i("sync result")
            .replace("{created}", String(counts.created))
            .replace("{skipped}", String(counts.skipped))
            .replace("{failed}", String(counts.failed));
        const bad = state === "failed" || counts.failed > 0;
        const box = $(this.id("#catalog-sync-summary"));
        box.removeClass("d-none alert-success alert-warning")
            .addClass(bad ? "alert-warning" : "alert-success")
            .text(text);
        if (bad && task.errorCode) {
            box.attr("title", String(task.errorCode));
        } else {
            box.removeAttr("title");
        }
    }

    finishSync() {
        this.syncTaskId = "";
        $(this.id("#catalog-sync-submit")).addClass("d-none").prop("disabled", false);
        $(this.id("#catalog-sync-close")).prop("disabled", false);
    }

    closeSync() {
        this.stopSyncPolling();
        hideModal($(this.id("#catalog-sync-modal")));
    }

    // Closing the dialog (Close button, X or programmatic hide) ends the poll
    // and, once a task was submitted, refreshes the aggregated table and the
    // rail counters so the new catalog state is visible everywhere.
    afterSyncClosed() {
        this.stopSyncPolling();
        if (!this.syncStarted) {
            return;
        }
        this.syncStarted = false;
        this.syncTaskId = "";
        document.dispatchEvent(new Event("polarstar:stats"));
        this.load();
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
        this.stopSyncPolling();
        window.removeEventListener("hashchange", this.onHash);
    }

    template() {
        return this.compile(`
        <div id="index" class="polarstar-page">
        <div id="catalog-page-card" class="card shadow">
            <div class="card-header">
                <div class="d-flex align-items-center">
                    <div class="page-head mr-2" style="min-width:0">
                        <span class="page-mark tone-sky"><img class="page-mark-logo" src="/static/images/catalog.svg" alt=""></span>
                        <span class="page-head-text">
                            <span class="page-head-title">{{'catalog' | i}}</span>
                            <span class="page-head-desc">{{'catalog description' | i}}</span>
                        </span>
                    </div>
                    ${this.writer ? `<button id="catalog-sync" type="button"
                            class="btn btn-outline-info btn-sm flex-shrink-0 ml-2">
                        <i class="bi bi-arrow-left-right" aria-hidden="true"></i>{{'sync' | i}}
                    </button>` : ""}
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
        ${this.writer ? `<div id="catalog-sync-modal" class="modal fade" tabindex="-1" role="dialog"
             aria-hidden="true" aria-labelledby="catalog-sync-title">
            <div class="modal-dialog modal-dialog-centered" role="document">
                <div class="modal-content">
                    <div class="modal-header">
                        <h5 class="modal-title" id="catalog-sync-title">{{'sync catalog' | i}}</h5>
                        <button type="button" class="close" data-dismiss="modal"
                                aria-label="{{'close' | i}}"><span aria-hidden="true">&times;</span></button>
                    </div>
                    <div class="modal-body">
                        <p class="text-muted small">{{'sync catalog description' | i}}</p>
                        <div id="catalog-sync-error" class="alert alert-danger d-none py-2" role="alert"></div>
                        <div id="catalog-sync-form">
                            <div class="form-row">
                                <div class="form-group col">
                                    <label for="catalog-sync-source">{{'source node' | i}}</label>
                                    <select id="catalog-sync-source" class="form-control form-control-sm"></select>
                                </div>
                                <div class="form-group col">
                                    <label for="catalog-sync-target">{{'target node' | i}}</label>
                                    <select id="catalog-sync-target" class="form-control form-control-sm"></select>
                                </div>
                            </div>
                            <div class="form-group">
                                <label>{{'resources' | i}}</label>
                                <div class="d-flex align-items-center mb-1">
                                    <input id="catalog-sync-secrets" type="checkbox" class="mr-2"
                                           data-sync-resource="secrets" checked>
                                    <label class="mb-0" for="catalog-sync-secrets">{{'deploy keys' | i}}</label>
                                </div>
                                <div class="d-flex align-items-center mb-1">
                                    <input id="catalog-sync-images" type="checkbox" class="mr-2"
                                           data-sync-resource="images" checked>
                                    <label class="mb-0" for="catalog-sync-images">{{'registered images' | i}}</label>
                                </div>
                                <div class="d-flex align-items-center">
                                    <input id="catalog-sync-templates" type="checkbox" class="mr-2"
                                           data-sync-resource="templates" checked>
                                    <label class="mb-0" for="catalog-sync-templates">{{'guest templates' | i}}</label>
                                </div>
                                <small class="form-text text-muted">{{'sync catalog order hint' | i}}</small>
                            </div>
                            <div class="form-group mb-0">
                                <label for="catalog-sync-datastore">{{'target datastore' | i}}</label>
                                <input id="catalog-sync-datastore" type="text"
                                       class="form-control form-control-sm" autocomplete="off"
                                       placeholder="{{'target datastore hint' | i}}">
                            </div>
                        </div>
                        <div id="catalog-sync-progress" class="d-none">
                            <div class="progress" style="height:8px">
                                <div id="catalog-sync-bar" class="progress-bar bg-info" role="progressbar"
                                     style="width:0%" aria-valuenow="0" aria-valuemin="0" aria-valuemax="100"></div>
                            </div>
                            <div class="d-flex justify-content-between align-items-center mt-1">
                                <span id="catalog-sync-stage" class="text-muted small">—</span>
                                <span id="catalog-sync-percent" class="text-muted small">0%</span>
                            </div>
                            <div class="mt-2 small">
                                <span class="text-muted">{{'task' | i}}</span>
                                <span id="catalog-sync-task" class="res-code">—</span>
                            </div>
                            <div id="catalog-sync-items" class="mt-2 small"></div>
                            <div id="catalog-sync-summary" class="alert d-none mt-2 mb-0 py-2" role="status"></div>
                        </div>
                    </div>
                    <div class="modal-footer">
                        <button id="catalog-sync-close" type="button"
                                class="btn btn-outline-dark btn-sm">{{'close' | i}}</button>
                        <button id="catalog-sync-submit" type="button"
                                class="btn btn-outline-info btn-sm">{{'sync' | i}}</button>
                    </div>
                </div>
            </div>
        </div>` : ""}
        </div>`);
    }
}
