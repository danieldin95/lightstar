import {Container} from "./container.js";
import {ClusterApi} from "../api/clusterapi.js";
import {I18N} from "../lib/i18n.js";
import {Alert} from "../lib/alert.js";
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

// Attribute values must also escape quotes; escapeHtml only covers text nodes.
const escapeAttr = (value) => escapeHtml(value).replace(/"/g, "&quot;");

// The three catalog tables that act on one row. The manager reaches each
// resource through its node proxy, which addresses the node-local singular
// name; the background tasks feed stays read-only even for a writer.
const CATALOG_ACTIONS = {
    templates: "template",
    images: "image",
    secrets: "secret",
};

// Distribute is a per-item action: every row copies itself from the node
// that owns it to one other node. A guest template also carries the image it
// references, which the manager creates first and skips when the target
// already has it. The values are dialog title keys; the resource name is the
// tab id.
const CATALOG_DISTRIBUTE = {
    templates: "distribute template",
    images: "distribute image",
    secrets: "distribute deploy key",
};

// One "add" action per resource tab; the header button follows the active tab.
// The background tasks tab has no create action.
const CATALOG_ADD = {
    templates: {label: "add template", icon: "bi-file-earmark-plus", kind: "template"},
    images: {label: "add image", icon: "bi-plus-square", kind: "image"},
    secrets: {label: "add deploy key", icon: "bi-key", kind: "secret"},
};

// The detail dialog is read-only and open to every signed-in viewer; the tab
// decides which fields are rendered.
const CATALOG_DETAIL = {
    templates: "template details",
    images: "image details",
    secrets: "deploy key details",
};

// Task stages are the manager's resource pass names plus "done"; unknown
// stages stay readable instead of showing the i18n key.
function distributeStageLabel(stage, state) {
    const value = String(stage || "").toLowerCase();
    if (!value) {
        return state === "running" ? I18N.i("distribute in progress") : "—";
    }
    const key = `distribute stage ${value}`;
    const label = I18N.i(key);
    return label === key ? value : label;
}

// One task item looks like "secret/deploy-a: created" or
// "image/ubuntu: skipped (already exists)"; the status word after the first
// colon is what the summary counts.
function distributeItemStatus(item) {
    const match = String(item || "").match(/(?:^|:\s*)(created|skipped|failed)\b/i);
    return match ? match[1].toLowerCase() : "";
}

// Catalog is the manager-wide aggregate view: every row carries the node that
// owns the template/image/deploy key/task, and there is no node filter.
export class Catalog extends Container {
    constructor(props) {
        super(props);
        this.current = "#index";
        // Catalog distribute is a cluster write: only a cluster:rw identity
        // gets the row action and its dialog; a guest never renders either.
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
        // Catalog distribute dialog state: the row being copied, the node
        // list, the followed task id and its poll timer. distributeStarted
        // marks that a task was submitted so the close handler refreshes the
        // table and the rail counters.
        this.distributeTarget = null;
        this.distributeNodes = [];
        this.distributeTaskId = "";
        this.distributeTimer = 0;
        this.distributeStarted = false;
        // Row actions (distribute / download / delete) are cluster writes:
        // only a writer on one of the three resource tabs renders them.
        // removeTarget is the row waiting for the (possibly forced) delete
        // confirmation.
        this.removeTarget = null;
        this.removeBusy = false;
        // "Add" dialogs (image/template/deploy key) and the read-only detail
        // dialog. addNodes is shared by the three dialogs and filtered to
        // enabled nodes; addBusy guards a submit.
        this.addNodes = [];
        this.addBusy = false;
        this.addCreated = false;
        this.secretResultName = "";
        this.detailItem = null;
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
        // Resource detail is read-only and open to every signed-in viewer. The
        // dialog is rebuilt into #catalog-detail-host on each open, so its
        // handlers are delegated from that stable host.
        $(this.id("#catalog-body"))
            .off("click.polarstar", ".js-catalog-detail")
            .on("click.polarstar", ".js-catalog-detail", (e) => {
                e.preventDefault();
                const row = $(e.currentTarget).closest("tr");
                this.openDetail(String(row.attr("data-node") || ""), String(row.attr("data-name") || ""));
            });
        $(this.id("#catalog-detail-host"))
            .off("click.polarstar", "#catalog-detail-close")
            .on("click.polarstar", "#catalog-detail-close", () => this.closeDetail())
            .off("click.polarstar", "[data-detail-action=distribute]")
            .on("click.polarstar", "[data-detail-action=distribute]", (e) => {
                e.preventDefault();
                this.onDetailAction("distribute");
            })
            .off("click.polarstar", "[data-detail-action=delete]")
            .on("click.polarstar", "[data-detail-action=delete]", (e) => {
                e.preventDefault();
                this.onDetailAction("delete");
            });
        if (this.writer) {
            // The per-tab Add button is re-rendered on every load, so the click
            // is delegated from its stable container.
            $(this.id("#catalog-add"))
                .off("click.polarstar", "#catalog-add-button")
                .on("click.polarstar", "#catalog-add-button", (e) => {
                    e.preventDefault();
                    this.openAdd();
                });
            this.bindAddImage();
            this.bindAddTemplate();
            this.bindAddSecret();
            $(this.id("#catalog-distribute-submit")).off("click.polarstar").on("click.polarstar", () => this.submitDistribute());
            $(this.id("#catalog-distribute-close")).off("click.polarstar").on("click.polarstar", () => this.closeDistribute());
            $(this.id("#catalog-distribute-modal"))
                .off("hidden.bs.modal.polarstar")
                .on("hidden.bs.modal.polarstar", () => this.afterDistributeClosed());
            // Row actions are delegated: the table body is replaced on every
            // load and tab switch.
            $(this.id("#catalog-body"))
                .off("click.polarstar", "[data-action=distribute]")
                .on("click.polarstar", "[data-action=distribute]", (e) => {
                    e.preventDefault();
                    const row = $(e.currentTarget).closest("tr");
                    this.openDistribute(String(row.attr("data-node") || ""), String(row.attr("data-name") || ""));
                })
                .off("click.polarstar", "[data-action=delete]")
                .on("click.polarstar", "[data-action=delete]", (e) => {
                    e.preventDefault();
                    const row = $(e.currentTarget).closest("tr");
                    this.openRemove(String(row.attr("data-node") || ""), String(row.attr("data-name") || ""));
                });
            $(this.id("#catalog-remove-cancel")).off("click.polarstar").on("click.polarstar", () => this.closeRemove());
            $(this.id("#catalog-remove-submit")).off("click.polarstar").on("click.polarstar", () => this.submitRemove());
            $(this.id("#catalog-remove-modal"))
                .off("hidden.bs.modal.polarstar")
                .on("hidden.bs.modal.polarstar", () => {
                    this.removeTarget = null;
                    this.removeBusy = false;
                });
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

    // ---- catalog distribute ----------------------------------------------
    // Distribute copies one row (the deploy key, image or template that was
    // clicked) from the node that owns it to one other node. The manager
    // starts a cluster task and the dialog follows it every second, showing
    // the stage, the item list and the per-status summary until the task ends.

    // openDistribute takes the row identity of the resource to copy; the
    // row's node is the source and every other registered node is a target.
    openDistribute(node, name) {
        if (!this.writer || !node || !name || !CATALOG_DISTRIBUTE[this.tab]) {
            return;
        }
        const item = this.detailItemFor(node, name);
        if (!item) {
            return;
        }
        this.distributeTarget = {tab: this.tab, item: item};
        this.distributeStarted = false;
        this.distributeTaskId = "";
        this.distributeNodes = [];
        this.stopDistributePolling();
        this.distributeError("");
        $(this.id("#catalog-distribute-title")).text(I18N.i(CATALOG_DISTRIBUTE[this.tab]));
        $(this.id("#catalog-distribute-item")).html(this.distributeItemHTML(item));
        $(this.id("#catalog-distribute-datastore-group")).toggleClass("d-none", this.tab === "secrets");
        $(this.id("#catalog-distribute-form")).removeClass("d-none");
        $(this.id("#catalog-distribute-progress")).addClass("d-none");
        $(this.id("#catalog-distribute-summary")).addClass("d-none").removeClass("alert-success alert-warning").text("");
        $(this.id("#catalog-distribute-items")).empty();
        $(this.id("#catalog-distribute-task")).text("—");
        $(this.id("#catalog-distribute-bar")).css("width", "0%").attr("aria-valuenow", "0")
            .removeClass("bg-danger").addClass("bg-info");
        $(this.id("#catalog-distribute-stage")).text("—");
        $(this.id("#catalog-distribute-percent")).text("0%");
        $(this.id("#catalog-distribute-datastore")).val("");
        $(this.id("#catalog-distribute-submit")).removeClass("d-none").prop("disabled", true);
        $(this.id("#catalog-distribute-close")).prop("disabled", false);
        $(this.id("#catalog-distribute-target")).empty()
            .append(new Option(I18N.i("loading nodes"), ""));
        this.showCatalogModal(this.id("#catalog-distribute-modal"), () => this.openDistribute(node, name));
        this.loadDistributeNodes();
    }

    // The source is fixed to the row's node, so the dialog only summarises the
    // item; a guest template additionally names the image it carries over.
    distributeItemHTML(item) {
        const tab = this.distributeTarget ? this.distributeTarget.tab : this.tab;
        const label = tab === "templates" ? "template"
            : tab === "images" ? "image" : "deploy key";
        const rows = [
            [I18N.i(label), String(item.name || "")],
            [I18N.i("source node"), String(item.node || "")],
        ];
        const html = rows.map(([key, value]) => `<dt class="col-sm-4">${escapeHtml(key)}</dt>
            <dd class="col-sm-8" style="word-break:break-all">${escapeHtml(value)}</dd>`).join("");
        const image = tab === "templates" ? String(item.image || "").trim() : "";
        if (!image) {
            return `<dl class="row small mb-0">${html}</dl>`;
        }
        const hint = I18N.i("distribute template dependency")
            .replace("{name}", String(item.name || ""))
            .replace("{image}", image);
        return `<dl class="row small mb-1">${html}
            <dt class="col-sm-4">${escapeHtml(I18N.i("image"))}</dt>
            <dd class="col-sm-8" style="word-break:break-all">${escapeHtml(image)}</dd></dl>
        <p class="text-muted small mb-0">${escapeHtml(hint)}</p>`;
    }

    // The target list comes from the manager's node registry and excludes the
    // node that owns the item.
    loadDistributeNodes() {
        const source = this.distributeTarget ? String(this.distributeTarget.item.node || "") : "";
        this.api.nodes((resp) => {
            if (!this.alive || !this.distributeTarget) {
                return;
            }
            const items = (resp && Array.isArray(resp.items)) ? resp.items : [];
            this.distributeNodes = items.filter((node) => node && node.name && node.disabled !== true)
                .map((node) => ({
                    name: String(node.name),
                    state: node.status && node.status.state ? String(node.status.state) : "",
                }));
            this.fillDistributeTargets(source, "");
        }, (err) => {
            if (!this.alive || !this.distributeTarget) {
                return;
            }
            this.distributeNodes = [];
            this.fillDistributeTargets(source, "");
            this.distributeError(ClusterApi.reason(err || {}));
        });
    }

    distributeNodeLabel(node) {
        return node.state ? `${node.name} · ${node.state}` : node.name;
    }

    fillDistributeTargets(sourceName, preferred) {
        const target = $(this.id("#catalog-distribute-target"));
        target.empty();
        const others = this.distributeNodes.filter((node) => node.name !== sourceName);
        for (const node of others) {
            target.append(new Option(this.distributeNodeLabel(node), node.name));
        }
        if (others.length === 0) {
            target.append(new Option(I18N.i("distribute wait nodes"), ""));
            this.distributeSubmitEnabled(false);
            return;
        }
        const names = others.map((node) => node.name);
        target.val(names.indexOf(preferred) >= 0 ? preferred : names[0]);
        this.distributeSubmitEnabled(true);
    }

    distributeSubmitEnabled(enabled) {
        const submit = $(this.id("#catalog-distribute-submit"));
        if (submit.hasClass("d-none")) {
            return;
        }
        submit.prop("disabled", !enabled);
    }

    distributeError(message) {
        const box = $(this.id("#catalog-distribute-error"));
        if (!message) {
            box.addClass("d-none").text("");
            return;
        }
        box.removeClass("d-none").text(String(message));
    }

    // distributeRequestBody selects exactly the clicked row: the manager copies only
    // the resources whose names are listed, and a template also lists its
    // image so the target can create the template. The datastore only applies
    // when image bytes are copied.
    distributeRequestBody(item, target) {
        const tab = this.distributeTarget ? this.distributeTarget.tab : "";
        const name = String(item.name || "");
        const names = {};
        const resources = [];
        const image = tab === "templates" ? String(item.image || "").trim() : "";
        if (image) {
            resources.push("images");
            names.images = [image];
        }
        resources.push(tab);
        names[tab] = [name];
        const body = {source: String(item.node || ""), target: target, resources: resources, names: names};
        if (tab === "images" || tab === "templates") {
            const datastore = String($(this.id("#catalog-distribute-datastore")).val() || "").trim();
            if (datastore) {
                body.datastore = datastore;
            }
        }
        return body;
    }

    submitDistribute() {
        const item = this.distributeTarget ? this.distributeTarget.item : null;
        if (!this.writer || !item) {
            return;
        }
        const source = String(item.node || "");
        const target = String($(this.id("#catalog-distribute-target")).val() || "");
        if (!source || !target || source === target) {
            this.distributeError(I18N.i("distribute select target"));
            return;
        }
        const body = this.distributeRequestBody(item, target);
        this.distributeError("");
        $(this.id("#catalog-distribute-form")).addClass("d-none");
        $(this.id("#catalog-distribute-progress")).removeClass("d-none");
        $(this.id("#catalog-distribute-stage")).text(I18N.i("distribute in progress"));
        $(this.id("#catalog-distribute-percent")).text("0%");
        $(this.id("#catalog-distribute-submit")).prop("disabled", true);
        $(this.id("#catalog-distribute-close")).prop("disabled", true);
        $(this.id("#catalog-distribute-items")).empty();
        $(this.id("#catalog-distribute-summary")).addClass("d-none").text("");
        this.api.copyCatalog(body, (resp) => {
            if (!this.alive) {
                return;
            }
            resp = resp || {};
            const taskId = String(resp.taskId || "");
            if (!taskId) {
                this.distributeFormError(I18N.i("failed"));
                return;
            }
            this.distributeStarted = true;
            this.distributeTaskId = taskId;
            $(this.id("#catalog-distribute-task")).text(taskId);
            this.startDistributePolling(taskId);
        }, (err) => {
            if (!this.alive) {
                return;
            }
            this.distributeFormError(ClusterApi.reason(err || {}));
        });
    }

    // A request failure happens before a task exists: put the form back so the
    // operator can fix the selection, and keep the server message visible.
    distributeFormError(message) {
        $(this.id("#catalog-distribute-progress")).addClass("d-none");
        $(this.id("#catalog-distribute-form")).removeClass("d-none");
        $(this.id("#catalog-distribute-submit")).prop("disabled", false);
        $(this.id("#catalog-distribute-close")).prop("disabled", false);
        this.distributeError(message);
    }

    startDistributePolling(taskId) {
        this.stopDistributePolling();
        const tick = () => {
            if (!this.alive || this.distributeTaskId !== taskId) {
                return;
            }
            this.api.task(taskId, (task) => {
                if (!this.alive || this.distributeTaskId !== taskId) {
                    return;
                }
                task = task || {};
                this.renderDistributeTask(task);
                const state = String(task.state || "").toLowerCase();
                if (state === "done" || state === "failed") {
                    this.stopDistributePolling();
                    this.finishDistribute();
                }
            }, (err) => {
                if (!this.alive) {
                    return;
                }
                this.stopDistributePolling();
                this.distributeError(ClusterApi.reason(err || {}));
                $(this.id("#catalog-distribute-submit")).prop("disabled", false);
                $(this.id("#catalog-distribute-close")).prop("disabled", false);
            });
        };
        this.distributeTimer = window.setInterval(tick, 1000);
        tick();
    }

    stopDistributePolling() {
        if (this.distributeTimer) {
            window.clearInterval(this.distributeTimer);
            this.distributeTimer = 0;
        }
    }

    renderDistributeTask(task) {
        const state = String(task.state || "").toLowerCase();
        const progress = Math.max(0, Math.min(100, Number(task.progress) || 0));
        $(this.id("#catalog-distribute-stage")).text(distributeStageLabel(task.stage, state));
        $(this.id("#catalog-distribute-percent")).text(`${progress}%`);
        $(this.id("#catalog-distribute-bar"))
            .css("width", `${progress}%`)
            .attr("aria-valuenow", String(progress))
            .toggleClass("bg-danger", state === "failed")
            .toggleClass("bg-info", state !== "failed");
        if (task.target) {
            $(this.id("#catalog-distribute-task")).attr("title", String(task.target));
        }
        const items = Array.isArray(task.items) ? task.items : [];
        this.renderDistributeItems(items);
        if (state === "done" || state === "failed") {
            this.renderDistributeSummary(items, task);
        }
    }

    // Items are data, not markup: escape before injecting and colour the status
    // badge from the same status word the summary counts.
    renderDistributeItems(items) {
        const box = $(this.id("#catalog-distribute-items"));
        if (!items || items.length === 0) {
            box.empty();
            return;
        }
        box.html(items.map((item) => {
            const text = String(item == null ? "" : item);
            const status = distributeItemStatus(text);
            const tone = status === "failed" ? "badge-danger"
                : status === "skipped" ? "badge-secondary" : "badge-success";
            const badge = status ? `<span class="badge ${tone} mr-2">${escapeHtml(I18N.i(status))}</span>` : "";
            return `<div class="d-flex align-items-start mb-1">${badge}
                <span class="text-truncate" title="${escapeHtml(text)}">${escapeHtml(text)}</span></div>`;
        }).join(""));
    }

    distributeCounts(items) {
        const counts = {created: 0, skipped: 0, failed: 0};
        for (const item of items || []) {
            const status = distributeItemStatus(item);
            if (status) {
                counts[status] += 1;
            }
        }
        return counts;
    }

    renderDistributeSummary(items, task) {
        const counts = this.distributeCounts(items);
        const state = String(task.state || "").toLowerCase();
        const text = I18N.i("distribute result")
            .replace("{created}", String(counts.created))
            .replace("{skipped}", String(counts.skipped))
            .replace("{failed}", String(counts.failed));
        const bad = state === "failed" || counts.failed > 0;
        const box = $(this.id("#catalog-distribute-summary"));
        box.removeClass("d-none alert-success alert-warning")
            .addClass(bad ? "alert-warning" : "alert-success")
            .text(text);
        if (bad && task.errorCode) {
            box.attr("title", String(task.errorCode));
        } else {
            box.removeAttr("title");
        }
    }

    finishDistribute() {
        this.distributeTaskId = "";
        $(this.id("#catalog-distribute-submit")).addClass("d-none").prop("disabled", false);
        $(this.id("#catalog-distribute-close")).prop("disabled", false);
    }

    closeDistribute() {
        this.stopDistributePolling();
        hideModal($(this.id("#catalog-distribute-modal")));
    }

    // Closing the dialog (Close button, X or programmatic hide) ends the poll
    // and, once a task was submitted, refreshes the aggregated table and the
    // rail counters so the new catalog state is visible everywhere.
    afterDistributeClosed() {
        this.stopDistributePolling();
        this.distributeTarget = null;
        if (!this.distributeStarted) {
            return;
        }
        this.distributeStarted = false;
        this.distributeTaskId = "";
        document.dispatchEvent(new Event("polarstar:stats"));
        this.load();
    }

    // ---- catalog row actions ---------------------------------------------
    // Downloads and deletes are cluster writes: they are rendered only for a
    // writer on the three resource tabs. Both use the manager's node proxy, so
    // the browser never talks to the node directly and the manager keeps its
    // service-token authority on the node.

    actionable() {
        return this.writer && CATALOG_ACTIONS[this.tab] !== undefined;
    }

    // The three resource tabs render a clickable name that opens the read-only
    // detail dialog for every viewer, writer or not.
    detailable() {
        return CATALOG_DETAIL[this.tab] !== undefined;
    }

    resourceName() {
        return CATALOG_ACTIONS[this.tab] || "";
    }

    proxyURL(node, resource, name) {
        return `/api/v1/nodes/${encodeURIComponent(node)}/proxy/api/v1/${resource}/${encodeURIComponent(name)}`;
    }

    // The image file and the deploy key public key are streamed by the manager
    // proxy as attachments; the row menu points a plain anchor at them so the
    // browser downloads the file instead of the page fetching it.
    imageDownloadHref(node, name) {
        return `/api/v1/nodes/${encodeURIComponent(node)}/proxy/api/v1/node/images/${encodeURIComponent(name)}/data`;
    }

    secretPublicKeyHref(node, name) {
        return `/api/v1/nodes/${encodeURIComponent(node)}/proxy/api/v1/secret/${encodeURIComponent(name)}/public-key`;
    }

    rowActionsHTML(item) {
        const node = String((item && item.node) || "");
        const name = String((item && item.name) || "");
        if (!node || !name) {
            return "—";
        }
        const items = [];
        if (this.tab === "images") {
            items.push(`<a class="dropdown-item" data-action="download"
                    href="${escapeAttr(this.imageDownloadHref(node, name))}"
                    download="${escapeAttr(name)}">
                <i class="bi bi-download" aria-hidden="true"></i>${escapeHtml(I18N.i("download"))}
            </a>`);
        }
        if (this.tab === "secrets") {
            items.push(`<a class="dropdown-item" data-action="download-public-key"
                    href="${escapeAttr(this.secretPublicKeyHref(node, name))}"
                    download="${escapeAttr(name + ".pub")}">
                <i class="bi bi-key" aria-hidden="true"></i>${escapeHtml(I18N.i("download public key"))}
            </a>`);
        }
        items.push(`<button type="button" class="dropdown-item" data-action="distribute">
            <i class="bi bi-arrow-left-right" aria-hidden="true"></i>${escapeHtml(I18N.i("distribute"))}
        </button>`);
        items.push(`<button type="button" class="dropdown-item text-danger" data-action="delete">
            <i class="bi bi-trash" aria-hidden="true"></i>${escapeHtml(I18N.i("delete"))}
        </button>`);
        return `<div class="table-row-actions">
            <button type="button" class="btn btn-outline-dark btn-sm table-row-more"
                    aria-haspopup="true" aria-expanded="false"
                    title="${escapeAttr(I18N.i("actions"))}" aria-label="${escapeAttr(I18N.i("actions"))}">
                <i class="bi bi-three-dots" aria-hidden="true"></i>
            </button>
            <div class="table-row-menu" hidden>${items.join("")}</div>
        </div>`;
    }

    // ---- catalog row removal ---------------------------------------------
    // A normal delete is attempted first. A 409 with code in_use or protected
    // means the node refused because another object still references the
    // resource; the dialog then asks once more and retries with ?force=true.

    removeErrorCode(err) {
        const body = err && err.responseJSON;
        return body && body.error && body.error.code ? String(body.error.code) : "";
    }

    openRemove(node, name) {
        const resource = this.resourceName();
        if (!this.writer || !resource || !node || !name) {
            return;
        }
        this.removeTarget = {node: node, name: name, resource: resource, force: false};
        $(this.id("#catalog-remove-error")).addClass("d-none").text("");
        $(this.id("#catalog-remove-title")).text(I18N.i("remove"));
        $(this.id("#catalog-remove-prompt")).text(I18N.i("are you sure you want to remove"));
        $(this.id("#catalog-remove-name")).text(name);
        $(this.id("#catalog-remove-hint")).text(I18N.i("catalog remove hint"));
        $(this.id("#catalog-remove-submit"))
            .removeClass("d-none").prop("disabled", false).text(I18N.i("remove"));
        this.showRemoveModal(node, name);
    }

    // Bootstrap ignores show() while the same dialog's hide transition is
    // still running; queue the open behind the pending hidden event so a
    // dialog reopened right after a create/close still appears. reopen is the
    // entry method, which re-applies the dialog state before showing.
    showCatalogModal(selector, reopen) {
        const modal = $(selector);
        const instance = modal.data("bs.modal");
        if (instance && instance._isTransitioning) {
            if (!instance._isShown) {
                modal.one("hidden.bs.modal.polarstar-open", reopen);
            }
            return;
        }
        modal.modal("show");
    }

    // Bootstrap ignores show() while a previous hide transition is still
    // running; queue the open behind the pending hidden event so a second row
    // action right after a successful delete still gets its dialog.
    showRemoveModal(node, name) {
        const modal = $(this.id("#catalog-remove-modal"));
        const instance = modal.data("bs.modal");
        if (instance && instance._isTransitioning) {
            if (!instance._isShown) {
                modal.one("hidden.bs.modal.polarstar-open", () => this.openRemove(node, name));
            }
            return;
        }
        modal.modal("show");
    }

    closeRemove() {
        this.removeBusy = false;
        hideModal($(this.id("#catalog-remove-modal")));
    }

    submitRemove() {
        const target = this.removeTarget;
        if (!target || this.removeBusy) {
            return;
        }
        this.removeBusy = true;
        $(this.id("#catalog-remove-submit")).prop("disabled", true);
        this.deleteCatalogResource(target, (err, reason) => {
            this.removeBusy = false;
            const code = this.removeErrorCode(err);
            if (!target.force && Number(err && err.status) === 409 &&
                (code === "in_use" || code === "protected")) {
                // Second confirmation: the node explained why it refused, and
                // the operator must confirm that the resource is removed anyway.
                this.removeTarget = Object.assign({}, target, {force: true});
                $(this.id("#catalog-remove-error")).addClass("d-none").text("");
                $(this.id("#catalog-remove-title")).text(I18N.i("force remove"));
                $(this.id("#catalog-remove-prompt")).text(I18N.i("force remove prompt"));
                $(this.id("#catalog-remove-hint")).text(`${I18N.i("force remove hint")} ${reason}`);
                $(this.id("#catalog-remove-submit"))
                    .prop("disabled", false).text(I18N.i("force remove"));
                return;
            }
            $(this.id("#catalog-remove-submit")).prop("disabled", false);
            $(this.id("#catalog-remove-error")).removeClass("d-none").text(reason || I18N.i("failed"));
        }, () => {
            this.removeBusy = false;
            this.removeTarget = null;
            hideModal($(this.id("#catalog-remove-modal")));
            document.dispatchEvent(new Event("polarstar:stats"));
            this.load();
        });
    }

    // One DELETE through the manager's node proxy; force is only appended on
    // the retry after the operator confirmed the second dialog.
    deleteCatalogResource(target, fail, done) {
        const query = target.force ? "?force=true" : "";
        const suffix = `/nodes/${encodeURIComponent(target.node)}/proxy/api/v1/` +
            `${target.resource}/${encodeURIComponent(target.name)}${query}`;
        this.api.request("DELETE", suffix, undefined, () => {
            if (this.alive) {
                done();
            }
        }, (err) => {
            if (this.alive) {
                fail(err || {}, ClusterApi.reason(err || {}));
            }
        });
    }

    // ---- catalog detail (read-only) --------------------------------------
    // The aggregated list item already carries every field the dialog shows
    // (image sha256/osFamily, template interfaces, deploy key public key), so
    // opening a detail needs no extra request and works for a read-only guest.

    detailItemFor(node, name) {
        return this.items.find((item) => String((item && item.node) || "") === node &&
            String((item && item.name) || "") === name) || null;
    }

    // A fresh modal element per open avoids Bootstrap 4's stale transition
    // state when one detail is opened right after another was closed (the
    // pending hide of the old element cannot hide the new one).
    openDetail(node, name) {
        if (!this.detailable() || !node || !name) {
            return;
        }
        const item = this.detailItemFor(node, name);
        if (!item) {
            return;
        }
        this.detailItem = item;
        $(".modal-backdrop").remove();
        $("body").removeClass("modal-open").css("padding-right", "");
        const host = $(this.id("#catalog-detail-host"));
        if (host.length === 0) {
            return;
        }
        host.html(this.detailModalHTML(item));
        host.find("#catalog-detail-modal").modal("show");
    }

    closeDetail() {
        this.detailItem = null;
        hideModal($(this.id("#catalog-detail-modal")));
    }

    detailModalHTML(item) {
        const title = I18N.i(CATALOG_DETAIL[this.tab]);
        const actions = this.writer ? this.detailActionsHTML(item) : "";
        return `
        <div id="catalog-detail-modal" class="modal fade" tabindex="-1" role="dialog"
             aria-hidden="true" aria-labelledby="catalog-detail-title">
            <div class="modal-dialog modal-dialog-centered modal-lg" role="document">
                <div class="modal-content">
                    <div class="modal-header">
                        <h5 class="modal-title" id="catalog-detail-title">${escapeHtml(title)}</h5>
                        <button type="button" class="close" data-dismiss="modal"
                                aria-label="${escapeAttr(I18N.i("close"))}"><span aria-hidden="true">&times;</span></button>
                    </div>
                    <div class="modal-body">
                        <div id="catalog-detail-body">${this.detailHTML(item)}</div>
                    </div>
                    <div class="modal-footer">
                        <div id="catalog-detail-actions" class="mr-auto">${actions}</div>
                        <button id="catalog-detail-close" type="button"
                                class="btn btn-outline-dark btn-sm">${escapeHtml(I18N.i("close"))}</button>
                    </div>
                </div>
            </div>
        </div>`;
    }

    detailRows(item) {
        switch (this.tab) {
        case "images":
            return [
                ["node", item.node],
                ["name", item.name],
                ["datastore", item.datastore],
                ["file", item.file],
                ["format", item.format],
                ["size", this.bytes(item.size)],
                ["sha256", item.sha256],
                ["os family", item.osFamily],
                ["default user", item.defaultUser],
                ["created at", this.timestamp(item.createdAt)],
            ];
        case "secrets":
            return [
                ["node", item.node],
                ["name", item.name],
                ["type", item.type],
                ["fingerprint", item.fingerprint],
                ["created at", this.timestamp(item.createdAt)],
                ["public key", item.publicKey],
            ];
        default:
            return [
                ["node", item.node],
                ["name", item.name],
                ["version", item.version],
                ["image", item.image],
                ["os family", item.osFamily],
                ["default user", item.defaultUser],
                ["cpu", item.defaultCpu],
                ["memory", item.defaultMem == null ? "—" : `${item.defaultMem} MiB`],
                ["min disk", item.minDisk],
                ["protected", item.protected ? I18N.i("yes") : I18N.i("no")],
                ["created at", this.timestamp(item.createdAt)],
                ["interfaces", this.interfacesText(item.interfaces)],
            ];
        }
    }

    interfacesText(interfaces) {
        const list = Array.isArray(interfaces) ? interfaces : [];
        if (list.length === 0) {
            return "—";
        }
        return list.map((item) => {
            const source = String((item && item.source) || "—");
            const model = String((item && item.model) || "virtio");
            return `${source} (${model})`;
        }).join(", ");
    }

    detailHTML(item) {
        const rows = this.detailRows(item).map(([label, value]) => {
            const text = String(value == null || value === "" ? "—" : value);
            const code = ["sha256", "fingerprint", "public key", "file"].indexOf(label) >= 0;
            return `<dt class="col-sm-4">${escapeHtml(I18N.i(label))}</dt>
                <dd class="col-sm-8${code ? " res-code" : ""}" style="word-break:break-all">${escapeHtml(text)}</dd>`;
        }).join("");
        return `<dl class="row mb-0">${rows}</dl>`;
    }

    detailActionsHTML(item) {
        const actions = [];
        if (this.tab === "images") {
            actions.push(`<a class="btn btn-outline-dark btn-sm" data-detail-action="download"
                href="${escapeAttr(this.imageDownloadHref(item.node, item.name))}"
                download="${escapeAttr(item.name)}">
                <i class="bi bi-download" aria-hidden="true"></i>${escapeHtml(I18N.i("download"))}</a>`);
        }
        if (this.tab === "secrets") {
            actions.push(`<a class="btn btn-outline-dark btn-sm" data-detail-action="download-public-key"
                href="${escapeAttr(this.secretPublicKeyHref(item.node, item.name))}"
                download="${escapeAttr(item.name + ".pub")}">
                <i class="bi bi-key" aria-hidden="true"></i>${escapeHtml(I18N.i("download public key"))}</a>`);
        }
        actions.push(`<button type="button" class="btn btn-outline-info btn-sm" data-detail-action="distribute">
            <i class="bi bi-arrow-left-right" aria-hidden="true"></i>${escapeHtml(I18N.i("distribute"))}</button>`);
        actions.push(`<button type="button" class="btn btn-outline-danger btn-sm" data-detail-action="delete">
            <i class="bi bi-trash" aria-hidden="true"></i>${escapeHtml(I18N.i("delete"))}</button>`);
        return actions.join(" ");
    }

    // Distribute and delete both act on the row whose detail is open: close the
    // read-only dialog first so the action dialog is the only modal on screen.
    onDetailAction(action) {
        const item = this.detailItem;
        if (!this.writer || !item || (action !== "delete" && action !== "distribute")) {
            return;
        }
        const node = String(item.node || "");
        const name = String(item.name || "");
        this.closeDetail();
        if (action === "distribute") {
            this.openDistribute(node, name);
            return;
        }
        this.openRemove(node, name);
    }

    // ---- catalog create dialogs ------------------------------------------
    // Images, templates and deploy keys are created on the selected node
    // through the manager's node proxy, like the row actions.

    proxyPath(node, path) {
        return `/nodes/${encodeURIComponent(node)}/proxy/${path}`;
    }

    openAdd() {
        const spec = this.writer ? CATALOG_ADD[this.tab] : null;
        if (!spec) {
            return;
        }
        switch (spec.kind) {
        case "image":
            this.openAddImage();
            break;
        case "template":
            this.openAddTemplate();
            break;
        case "secret":
            this.openAddSecret();
            break;
        }
    }

    addError(kind, message) {
        const box = $(this.id(`#catalog-add-${kind}-error`));
        if (!message) {
            box.addClass("d-none").text("");
            return;
        }
        box.removeClass("d-none").text(String(message));
    }

    // loadAddNodes fills the shared node list used by the three create dialogs.
    // Disabled nodes are skipped and ready ones are listed first.
    loadAddNodes(kind, onDone) {
        this.api.nodes((resp) => {
            if (!this.alive) {
                return;
            }
            const items = (resp && Array.isArray(resp.items)) ? resp.items : [];
            const ready = (node) => node.state === "ready" ? 0 : 1;
            this.addNodes = items.filter((node) => node && node.name && node.disabled !== true)
                .map((node) => ({
                    name: String(node.name),
                    state: node.status && node.status.state ? String(node.status.state) : "",
                }))
                .sort((a, b) => ready(a) - ready(b) || a.name.localeCompare(b.name));
            if (typeof onDone === "function") {
                onDone();
            }
        }, (err) => {
            if (!this.alive) {
                return;
            }
            this.addNodes = [];
            if (typeof onDone === "function") {
                onDone();
            }
            this.addError(kind, ClusterApi.reason(err || {}));
        });
    }

    fillAddNodes(kind) {
        const select = $(this.id(`#catalog-add-${kind}-node`));
        select.empty();
        for (const node of this.addNodes) {
            select.append(new Option(node.state ? `${node.name} · ${node.state}` : node.name, node.name));
        }
        if (this.addNodes.length === 0) {
            select.append(new Option(I18N.i("no ready nodes"), ""));
        }
    }

    closeAdd(kind) {
        hideModal($(this.id(`#catalog-add-${kind}-modal`)));
        if (kind === "secret" && this.addCreated) {
            this.addCreated = false;
            document.dispatchEvent(new Event("polarstar:stats"));
            this.load();
        }
    }

    // Shared success path for image and template creation: the dialog closes,
    // the operator gets a toast and the current tab plus the rail counters are
    // refreshed.
    afterCreate(kind) {
        this.addBusy = false;
        hideModal($(this.id(`#catalog-add-${kind}-modal`)));
        const key = kind === "secret" ? "deploy key created" : `${kind} created`;
        Alert.success(this.api.tasks, I18N.i(key));
        document.dispatchEvent(new Event("polarstar:stats"));
        this.load();
    }

    // ---- add image -------------------------------------------------------

    bindAddImage() {
        $(this.id("#catalog-add-image-modal")).find("input[name=catalog-add-image-mode]")
            .off("change.polarstar").on("change.polarstar", () => this.updateAddImageMode());
        $(this.id("#catalog-add-image-node")).off("change.polarstar")
            .on("change.polarstar", () => this.loadImageDatastores());
        $(this.id("#catalog-add-image-cancel")).off("click.polarstar")
            .on("click.polarstar", () => this.closeAdd("image"));
        $(this.id("#catalog-add-image-submit")).off("click.polarstar")
            .on("click.polarstar", () => this.submitAddImage());
    }

    openAddImage() {
        this.addBusy = false;
        this.addError("image", "");
        $(this.id("#catalog-add-image-upload-mode")).prop("checked", true);
        for (const id of ["#catalog-add-image-name", "#catalog-add-image-os",
            "#catalog-add-image-user", "#catalog-add-image-path"]) {
            $(this.id(id)).val("");
        }
        $(this.id("#catalog-add-image-file")).val("");
        this.updateAddImageMode();
        $(this.id("#catalog-add-image-submit")).prop("disabled", true);
        $(this.id("#catalog-add-image-node")).empty().append(new Option(I18N.i("loading nodes"), ""));
        $(this.id("#catalog-add-image-datastore")).empty().append(new Option(I18N.i("select datastore"), ""));
        this.showCatalogModal(this.id("#catalog-add-image-modal"), () => this.openAddImage());
        this.loadAddNodes("image", () => {
            this.fillAddNodes("image");
            this.loadImageDatastores();
        });
    }

    addImageUploadMode() {
        return String($(this.id("#catalog-add-image-modal"))
            .find("input[name=catalog-add-image-mode]:checked").val() || "upload") === "upload";
    }

    updateAddImageMode() {
        const upload = this.addImageUploadMode();
        $(this.id("#catalog-add-image-upload-pane")).toggleClass("d-none", !upload);
        $(this.id("#catalog-add-image-register-pane")).toggleClass("d-none", upload);
        this.updateAddImageSubmit();
    }

    updateAddImageSubmit() {
        const node = String($(this.id("#catalog-add-image-node")).val() || "");
        const datastore = String($(this.id("#catalog-add-image-datastore")).val() || "");
        $(this.id("#catalog-add-image-submit")).prop("disabled", this.addBusy || !node || !datastore);
    }

    // The datastore dropdown is node-local; only pools that are running are
    // usable for a new image.
    loadImageDatastores() {
        const node = String($(this.id("#catalog-add-image-node")).val() || "");
        const select = $(this.id("#catalog-add-image-datastore"));
        select.empty();
        this.updateAddImageSubmit();
        if (!node) {
            select.append(new Option(I18N.i("select datastore"), ""));
            return;
        }
        select.append(new Option(I18N.i("loading"), ""));
        this.api.getJSON(this.proxyPath(node, "api/datastore"), (resp) => {
            if (!this.alive) {
                return;
            }
            const items = (resp && Array.isArray(resp.items)) ? resp.items : [];
            const names = items.filter((item) => item && item.name &&
                ["running", "active"].indexOf(String(item.state || "").toLowerCase()) >= 0)
                .map((item) => String(item.name));
            select.empty();
            if (names.length === 0) {
                select.append(new Option(I18N.i("select datastore"), ""));
            } else {
                for (const name of names) {
                    select.append(new Option(name, name));
                }
            }
            this.updateAddImageSubmit();
        }, (err) => {
            if (!this.alive) {
                return;
            }
            select.empty().append(new Option(I18N.i("select datastore"), ""));
            this.addError("image", ClusterApi.reason(err || {}));
            this.updateAddImageSubmit();
        });
    }

    submitAddImage() {
        if (this.addBusy) {
            return;
        }
        const node = String($(this.id("#catalog-add-image-node")).val() || "");
        const datastore = String($(this.id("#catalog-add-image-datastore")).val() || "");
        if (!node || !datastore) {
            return;
        }
        const name = String($(this.id("#catalog-add-image-name")).val() || "").trim();
        const osFamily = String($(this.id("#catalog-add-image-os")).val() || "").trim();
        const defaultUser = String($(this.id("#catalog-add-image-user")).val() || "").trim();
        this.addError("image", "");
        if (this.addImageUploadMode()) {
            const input = $(this.id("#catalog-add-image-file"))[0];
            const file = input && input.files && input.files[0];
            if (!file) {
                this.addError("image", I18N.i("upload file"));
                return;
            }
            const params = new URLSearchParams();
            if (name) {
                params.set("name", name);
            }
            params.set("datastore", datastore);
            params.set("file", file.name);
            if (osFamily) {
                params.set("osFamily", osFamily);
            }
            if (defaultUser) {
                params.set("defaultUser", defaultUser);
            }
            const formData = new FormData();
            formData.append("file", file, file.name);
            this.addBusy = true;
            $(this.id("#catalog-add-image-submit")).prop("disabled", true);
            $.ajax({
                url: `/api/v1${this.proxyPath(node, "api/v1/image/upload")}?${params.toString()}`,
                type: "POST",
                data: formData,
                processData: false,
                contentType: false,
                dataType: "json",
            }).done(() => {
                if (this.alive) {
                    this.afterCreate("image");
                }
            }).fail((e) => {
                if (!this.alive) {
                    return;
                }
                this.addBusy = false;
                this.updateAddImageSubmit();
                this.addError("image", ClusterApi.reason(e || {}));
            });
            return;
        }
        const file = String($(this.id("#catalog-add-image-path")).val() || "").trim();
        if (!file) {
            this.addError("image", I18N.i("file"));
            return;
        }
        const body = {datastore: datastore, file: file};
        if (name) {
            body.name = name;
        }
        if (osFamily) {
            body.osFamily = osFamily;
        }
        if (defaultUser) {
            body.defaultUser = defaultUser;
        }
        this.addBusy = true;
        $(this.id("#catalog-add-image-submit")).prop("disabled", true);
        this.api.postJSON(this.proxyPath(node, "api/v1/image"), body, () => {
            if (this.alive) {
                this.afterCreate("image");
            }
        }, (err) => {
            if (!this.alive) {
                return;
            }
            this.addBusy = false;
            this.updateAddImageSubmit();
            this.addError("image", ClusterApi.reason(err || {}));
        });
    }

    // ---- add template ----------------------------------------------------

    bindAddTemplate() {
        $(this.id("#catalog-add-template-node")).off("change.polarstar")
            .on("change.polarstar", () => this.loadTemplateImages());
        $(this.id("#catalog-add-template-cancel")).off("click.polarstar")
            .on("click.polarstar", () => this.closeAdd("template"));
        $(this.id("#catalog-add-template-submit")).off("click.polarstar")
            .on("click.polarstar", () => this.submitAddTemplate());
    }

    openAddTemplate() {
        this.addBusy = false;
        this.addError("template", "");
        for (const id of ["#catalog-add-template-name", "#catalog-add-template-os",
            "#catalog-add-template-mindisk"]) {
            $(this.id(id)).val("");
        }
        $(this.id("#catalog-add-template-version")).val("v1");
        $(this.id("#catalog-add-template-user")).val("root");
        $(this.id("#catalog-add-template-cpu")).val("2");
        $(this.id("#catalog-add-template-mem")).val("2048");
        $(this.id("#catalog-add-template-bridge")).val("virbr0");
        $(this.id("#catalog-add-template-submit")).prop("disabled", true);
        $(this.id("#catalog-add-template-node")).empty().append(new Option(I18N.i("loading nodes"), ""));
        $(this.id("#catalog-add-template-image")).empty()
            .append(new Option(I18N.i("template needs image"), ""));
        this.showCatalogModal(this.id("#catalog-add-template-modal"), () => this.openAddTemplate());
        this.loadAddNodes("template", () => {
            this.fillAddNodes("template");
            this.loadTemplateImages();
        });
    }

    // A template references a node-local image, so the image dropdown is
    // reloaded for the selected node.
    loadTemplateImages() {
        const node = String($(this.id("#catalog-add-template-node")).val() || "");
        const select = $(this.id("#catalog-add-template-image"));
        select.empty();
        this.updateAddTemplateSubmit();
        if (!node) {
            select.append(new Option(I18N.i("template needs image"), ""));
            return;
        }
        select.append(new Option(I18N.i("loading"), ""));
        this.api.getJSON(this.proxyPath(node, "api/v1/image"), (resp) => {
            if (!this.alive) {
                return;
            }
            const items = (resp && Array.isArray(resp.items)) ? resp.items : [];
            const names = items.filter((item) => item && item.name).map((item) => String(item.name));
            select.empty();
            if (names.length === 0) {
                select.append(new Option(I18N.i("template needs image"), ""));
            } else {
                for (const name of names) {
                    select.append(new Option(name, name));
                }
            }
            this.updateAddTemplateSubmit();
        }, (err) => {
            if (!this.alive) {
                return;
            }
            select.empty().append(new Option(I18N.i("template needs image"), ""));
            this.addError("template", ClusterApi.reason(err || {}));
            this.updateAddTemplateSubmit();
        });
    }

    updateAddTemplateSubmit() {
        const node = String($(this.id("#catalog-add-template-node")).val() || "");
        const image = String($(this.id("#catalog-add-template-image")).val() || "");
        $(this.id("#catalog-add-template-submit")).prop("disabled", this.addBusy || !node || !image);
    }

    submitAddTemplate() {
        if (this.addBusy) {
            return;
        }
        const node = String($(this.id("#catalog-add-template-node")).val() || "");
        const image = String($(this.id("#catalog-add-template-image")).val() || "");
        const name = String($(this.id("#catalog-add-template-name")).val() || "").trim();
        if (!node || !image) {
            return;
        }
        if (!name) {
            this.addError("template", I18N.i("name"));
            return;
        }
        this.addError("template", "");
        const body = {
            name: name,
            version: String($(this.id("#catalog-add-template-version")).val() || "v1").trim(),
            image: image,
            osFamily: String($(this.id("#catalog-add-template-os")).val() || "").trim(),
            defaultUser: String($(this.id("#catalog-add-template-user")).val() || "").trim(),
            defaultCpu: Number($(this.id("#catalog-add-template-cpu")).val()) || 0,
            defaultMem: Number($(this.id("#catalog-add-template-mem")).val()) || 0,
        };
        const minDisk = String($(this.id("#catalog-add-template-mindisk")).val() || "").trim();
        if (minDisk) {
            body.minDisk = minDisk;
        }
        const bridge = String($(this.id("#catalog-add-template-bridge")).val() || "").trim();
        if (bridge) {
            body.interfaces = [{source: bridge, model: "virtio"}];
        }
        this.addBusy = true;
        $(this.id("#catalog-add-template-submit")).prop("disabled", true);
        this.api.postJSON(this.proxyPath(node, "api/v1/template"), body, () => {
            if (this.alive) {
                this.afterCreate("template");
            }
        }, (err) => {
            if (!this.alive) {
                return;
            }
            this.addBusy = false;
            this.updateAddTemplateSubmit();
            this.addError("template", ClusterApi.reason(err || {}));
        });
    }

    // ---- add deploy key --------------------------------------------------

    bindAddSecret() {
        $(this.id("#catalog-add-secret-modal")).find("input[name=catalog-add-secret-mode]")
            .off("change.polarstar").on("change.polarstar", () => this.updateAddSecretMode());
        $(this.id("#catalog-add-secret-cancel")).off("click.polarstar")
            .on("click.polarstar", () => this.closeAdd("secret"));
        $(this.id("#catalog-add-secret-submit")).off("click.polarstar")
            .on("click.polarstar", () => this.submitAddSecret());
        $(this.id("#catalog-add-secret-copy")).off("click.polarstar")
            .on("click.polarstar", () => this.copySecretKey());
        $(this.id("#catalog-add-secret-download")).off("click.polarstar")
            .on("click.polarstar", () => this.downloadSecretKey());
    }

    openAddSecret() {
        this.addBusy = false;
        this.addCreated = false;
        this.secretResultName = "";
        this.addError("secret", "");
        $(this.id("#catalog-add-secret-form")).removeClass("d-none");
        $(this.id("#catalog-add-secret-result")).addClass("d-none");
        $(this.id("#catalog-add-secret-result-public")).text("—");
        $(this.id("#catalog-add-secret-result-fingerprint")).text("—");
        $(this.id("#catalog-add-secret-name")).val("");
        $(this.id("#catalog-add-secret-public")).val("");
        $(this.id("#catalog-add-secret-generate-mode")).prop("checked", true);
        $(this.id("#catalog-add-secret-submit"))
            .removeClass("d-none").prop("disabled", true);
        $(this.id("#catalog-add-secret-cancel")).text(I18N.i("cancel"));
        $(this.id("#catalog-add-secret-node")).empty().append(new Option(I18N.i("loading nodes"), ""));
        this.updateAddSecretMode();
        this.showCatalogModal(this.id("#catalog-add-secret-modal"), () => this.openAddSecret());
        this.loadAddNodes("secret", () => {
            this.fillAddNodes("secret");
            this.updateAddSecretMode();
        });
    }

    addSecretImportMode() {
        return String($(this.id("#catalog-add-secret-modal"))
            .find("input[name=catalog-add-secret-mode]:checked").val() || "generate") === "import";
    }

    updateAddSecretMode() {
        const importing = this.addSecretImportMode();
        $(this.id("#catalog-add-secret-import-pane")).toggleClass("d-none", !importing);
        $(this.id("#catalog-add-secret-submit")).prop("disabled", this.addBusy ||
            String($(this.id("#catalog-add-secret-node")).val() || "") === "");
    }

    submitAddSecret() {
        if (this.addBusy) {
            return;
        }
        const node = String($(this.id("#catalog-add-secret-node")).val() || "");
        const name = String($(this.id("#catalog-add-secret-name")).val() || "").trim();
        if (!node) {
            return;
        }
        if (!name) {
            this.addError("secret", I18N.i("name"));
            return;
        }
        const importing = this.addSecretImportMode();
        const body = {name: name, type: importing ? "ssh_public_key" : "ssh_deploy_key"};
        if (importing) {
            const publicKey = String($(this.id("#catalog-add-secret-public")).val() || "").trim();
            if (!publicKey) {
                this.addError("secret", I18N.i("public key"));
                return;
            }
            body.publicKey = publicKey;
        }
        this.addError("secret", "");
        this.addBusy = true;
        $(this.id("#catalog-add-secret-submit")).prop("disabled", true);
        this.api.postJSON(this.proxyPath(node, "api/v1/secret"), body, (resp) => {
            if (this.alive) {
                this.showSecretResult(resp || {}, name);
            }
        }, (err) => {
            if (!this.alive) {
                return;
            }
            this.addBusy = false;
            this.updateAddSecretMode();
            this.addError("secret", ClusterApi.reason(err || {}));
        });
    }

    // The created key is shown once, with Copy and Download: generated private
    // material stays on the node, only the public half is returned.
    showSecretResult(secret, name) {
        this.addBusy = false;
        this.addCreated = true;
        this.secretResultName = String(secret.name || name || "deploy-key");
        const publicKey = String(secret.publicKey || "");
        $(this.id("#catalog-add-secret-form")).addClass("d-none");
        $(this.id("#catalog-add-secret-result")).removeClass("d-none");
        $(this.id("#catalog-add-secret-result-public")).text(publicKey || "—");
        $(this.id("#catalog-add-secret-result-fingerprint")).text(String(secret.fingerprint || "—"));
        $(this.id("#catalog-add-secret-copy")).prop("disabled", !publicKey);
        $(this.id("#catalog-add-secret-download")).prop("disabled", !publicKey);
        $(this.id("#catalog-add-secret-submit")).addClass("d-none");
        $(this.id("#catalog-add-secret-cancel")).text(I18N.i("close"));
    }

    copySecretKey() {
        const text = String($(this.id("#catalog-add-secret-result-public")).text() || "");
        if (!text || text === "—") {
            return;
        }
        const done = () => Alert.success(this.api.tasks, I18N.i("public key copied"));
        if (navigator.clipboard && typeof navigator.clipboard.writeText === "function") {
            navigator.clipboard.writeText(text).then(done).catch(() => this.copySecretFallback(text, done));
            return;
        }
        this.copySecretFallback(text, done);
    }

    copySecretFallback(text, done) {
        const area = document.createElement("textarea");
        area.value = text;
        area.setAttribute("readonly", "");
        area.style.position = "fixed";
        area.style.opacity = "0";
        document.body.appendChild(area);
        area.select();
        let copied = false;
        try {
            copied = document.execCommand("copy");
        } catch (e) {
            copied = false;
        }
        area.remove();
        if (copied) {
            done();
        }
    }

    downloadSecretKey() {
        const text = String($(this.id("#catalog-add-secret-result-public")).text() || "");
        if (!text || text === "—") {
            return;
        }
        const body = text.endsWith("\n") ? text : `${text}\n`;
        const url = URL.createObjectURL(new Blob([body], {type: "text/plain"}));
        const link = document.createElement("a");
        link.href = url;
        link.download = `${this.secretResultName || "deploy-key"}.pub`;
        document.body.appendChild(link);
        link.click();
        link.remove();
        window.setTimeout(() => URL.revokeObjectURL(url), 0);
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
        this.renderAddButton();
    }

    // The header create button follows the active tab (templates / images /
    // deploy keys); the background tasks tab and a read-only shell get none.
    renderAddButton() {
        const box = $(this.id("#catalog-add"));
        if (box.length === 0) {
            return;
        }
        const spec = this.writer ? CATALOG_ADD[this.tab] : null;
        if (!spec) {
            box.empty();
            return;
        }
        box.html(`<button id="catalog-add-button" type="button"
                class="btn btn-outline-info btn-sm flex-shrink-0 mr-2">
            <i class="bi ${spec.icon}" aria-hidden="true"></i>${escapeHtml(I18N.i(spec.label))}
        </button>`);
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
        const columns = this.baseColumns();
        // The three resource tables offer row actions to a cluster writer; the
        // background tasks feed stays read-only for everyone.
        if (this.actionable()) {
            columns.push("actions");
        }
        return columns;
    }

    baseColumns() {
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
        body.html(rows.map(({item, cells}) => this.renderRow(item, cells)).join(""));
    }

    // renderRow keeps the data cells shared. On a resource tab the name opens
    // the read-only detail dialog (every viewer); the action menu cell and the
    // row identity needed by it are added only for a writer.
    renderRow(item, cells) {
        const detail = this.detailable();
        const cellsHtml = cells.map((value, index) => {
            const text = escapeHtml(value);
            if (index === 0) {
                return `<td class="text-nowrap"><span class="node-name">${text}</span></td>`;
            }
            if (detail && index === 1) {
                return `<td><button type="button"
                        class="btn btn-link btn-sm p-0 js-catalog-detail">${text}</button></td>`;
            }
            return `<td>${text}</td>`;
        }).join("");
        const attrs = detail
            ? ` data-node="${escapeAttr(item && item.node)}" data-name="${escapeAttr(item && item.name)}"` : "";
        if (!this.actionable()) {
            return `<tr${attrs}>${cellsHtml}</tr>`;
        }
        return `<tr${attrs}>${cellsHtml}<td class="text-nowrap">${this.rowActionsHTML(item)}</td></tr>`;
    }

    destroy() {
        this.alive = false;
        this.seq = 0;
        this.stopDistributePolling();
        window.removeEventListener("hashchange", this.onHash);
    }

    template() {
        return this.compile(`
        <div id="index" class="polarstar-page">
        <div id="catalog-page-card" class="card shadow">
            <div class="card-header">
                <div class="d-flex align-items-center flex-wrap">
                    <div class="page-head mr-2 flex-grow-1" style="min-width:0">
                        <span class="page-mark tone-sky"><img class="page-mark-logo" src="/static/images/catalog.svg" alt=""></span>
                        <span class="page-head-text">
                            <span class="page-head-title">{{'catalog' | i}}</span>
                            <span class="page-head-desc">{{'catalog description' | i}}</span>
                        </span>
                    </div>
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
                        <span id="catalog-add" class="d-flex align-items-center flex-shrink-0 ml-2"></span>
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
        ${this.writer ? `<div id="catalog-distribute-modal" class="modal fade" tabindex="-1" role="dialog"
             aria-hidden="true" aria-labelledby="catalog-distribute-title">
            <div class="modal-dialog modal-dialog-centered" role="document">
                <div class="modal-content">
                    <div class="modal-header">
                        <h5 class="modal-title" id="catalog-distribute-title">{{'distribute' | i}}</h5>
                        <button type="button" class="close" data-dismiss="modal"
                                aria-label="{{'close' | i}}"><span aria-hidden="true">&times;</span></button>
                    </div>
                    <div class="modal-body">
                        <p class="text-muted small">{{'distribute item description' | i}}</p>
                        <div id="catalog-distribute-error" class="alert alert-danger d-none py-2" role="alert"></div>
                        <div id="catalog-distribute-form">
                            <div id="catalog-distribute-item" class="mb-3"></div>
                            <div class="form-group">
                                <label for="catalog-distribute-target">{{'target node' | i}}</label>
                                <select id="catalog-distribute-target" class="form-control form-control-sm"></select>
                            </div>
                            <div id="catalog-distribute-datastore-group" class="form-group mb-0">
                                <label for="catalog-distribute-datastore">{{'target datastore' | i}}</label>
                                <input id="catalog-distribute-datastore" type="text"
                                       class="form-control form-control-sm" autocomplete="off"
                                       placeholder="datastore@01">
                                <small class="form-text text-muted">{{'target datastore hint' | i}}</small>
                            </div>
                        </div>
                        <div id="catalog-distribute-progress" class="d-none">
                            <div class="progress" style="height:8px">
                                <div id="catalog-distribute-bar" class="progress-bar bg-info" role="progressbar"
                                     style="width:0%" aria-valuenow="0" aria-valuemin="0" aria-valuemax="100"></div>
                            </div>
                            <div class="d-flex justify-content-between align-items-center mt-1">
                                <span id="catalog-distribute-stage" class="text-muted small">—</span>
                                <span id="catalog-distribute-percent" class="text-muted small">0%</span>
                            </div>
                            <div class="mt-2 small">
                                <span class="text-muted">{{'task' | i}}</span>
                                <span id="catalog-distribute-task" class="res-code">—</span>
                            </div>
                            <div id="catalog-distribute-items" class="mt-2 small"></div>
                            <div id="catalog-distribute-summary" class="alert d-none mt-2 mb-0 py-2" role="status"></div>
                        </div>
                    </div>
                    <div class="modal-footer">
                        <button id="catalog-distribute-close" type="button"
                                class="btn btn-outline-dark btn-sm">{{'close' | i}}</button>
                        <button id="catalog-distribute-submit" type="button"
                                class="btn btn-outline-info btn-sm">{{'distribute' | i}}</button>
                    </div>
                </div>
            </div>
        </div>` : ""}
        ${this.writer ? `<div id="catalog-remove-modal" class="modal fade" tabindex="-1" role="dialog"
             aria-hidden="true" aria-labelledby="catalog-remove-title">
            <div class="modal-dialog modal-dialog-centered" role="document">
                <div class="modal-content">
                    <div class="modal-header">
                        <h5 class="modal-title text-danger" id="catalog-remove-title">{{'remove' | i}}</h5>
                        <button type="button" class="close" data-dismiss="modal"
                                aria-label="{{'close' | i}}"><span aria-hidden="true">&times;</span></button>
                    </div>
                    <div class="modal-body">
                        <div id="catalog-remove-error" class="alert alert-danger d-none py-2" role="alert"></div>
                        <p class="text-center font-weight-normal">
                            <span id="catalog-remove-prompt"></span>
                            <span class="font-weight-bold" id="catalog-remove-name"></span>?
                        </p>
                        <p class="text-center text-muted small mb-0" id="catalog-remove-hint"></p>
                    </div>
                    <div class="modal-footer">
                        <button id="catalog-remove-cancel" type="button"
                                class="btn btn-outline-dark btn-sm">{{'cancel' | i}}</button>
                        <button id="catalog-remove-submit" type="button"
                                class="btn btn-danger btn-sm">{{'remove' | i}}</button>
                    </div>
                </div>
            </div>
        </div>` : ""}
        ${this.writer ? `<div id="catalog-add-image-modal" class="modal fade" tabindex="-1" role="dialog"
             aria-hidden="true" aria-labelledby="catalog-add-image-title">
            <div class="modal-dialog modal-dialog-centered" role="document">
                <div class="modal-content">
                    <div class="modal-header">
                        <h5 class="modal-title" id="catalog-add-image-title">{{'add image' | i}}</h5>
                        <button type="button" class="close" data-dismiss="modal"
                                aria-label="{{'close' | i}}"><span aria-hidden="true">&times;</span></button>
                    </div>
                    <div class="modal-body">
                        <div id="catalog-add-image-error" class="alert alert-danger d-none py-2" role="alert"></div>
                        <div class="form-row">
                            <div class="form-group col-md-6">
                                <label for="catalog-add-image-node">{{'node' | i}}</label>
                                <select id="catalog-add-image-node" class="form-control form-control-sm"></select>
                            </div>
                            <div class="form-group col-md-6">
                                <label for="catalog-add-image-datastore">{{'datastore' | i}}</label>
                                <select id="catalog-add-image-datastore" class="form-control form-control-sm"></select>
                            </div>
                        </div>
                        <div class="form-group">
                            <label>{{'mode' | i}}</label>
                            <div class="d-flex align-items-center">
                                <input id="catalog-add-image-upload-mode" type="radio" class="mr-2"
                                       name="catalog-add-image-mode" value="upload" checked>
                                <label class="mb-0 mr-3" for="catalog-add-image-upload-mode">{{'upload file' | i}}</label>
                                <input id="catalog-add-image-register-mode" type="radio" class="mr-2"
                                       name="catalog-add-image-mode" value="register">
                                <label class="mb-0" for="catalog-add-image-register-mode">{{'register existing file' | i}}</label>
                            </div>
                        </div>
                        <div class="form-row">
                            <div class="form-group col-md-6">
                                <label for="catalog-add-image-name">{{'name' | i}}</label>
                                <input id="catalog-add-image-name" type="text"
                                       class="form-control form-control-sm" autocomplete="off">
                            </div>
                            <div class="form-group col-md-6">
                                <label for="catalog-add-image-os">{{'os family' | i}}</label>
                                <input id="catalog-add-image-os" type="text"
                                       class="form-control form-control-sm" autocomplete="off" placeholder="linux">
                            </div>
                        </div>
                        <div class="form-group">
                            <label for="catalog-add-image-user">{{'default user' | i}}</label>
                            <input id="catalog-add-image-user" type="text"
                                   class="form-control form-control-sm" autocomplete="off" placeholder="root">
                        </div>
                        <div id="catalog-add-image-upload-pane" class="form-group">
                            <label for="catalog-add-image-file">{{'upload file' | i}}</label>
                            <input id="catalog-add-image-file" type="file" class="form-control-file">
                            <small class="form-text text-muted">{{'image upload hint' | i}}</small>
                        </div>
                        <div id="catalog-add-image-register-pane" class="form-group d-none">
                            <label for="catalog-add-image-path">{{'file' | i}}</label>
                            <input id="catalog-add-image-path" type="text"
                                   class="form-control form-control-sm" autocomplete="off"
                                   placeholder="images/base.qcow2">
                            <small class="form-text text-muted">{{'register file hint' | i}}</small>
                        </div>
                    </div>
                    <div class="modal-footer">
                        <button id="catalog-add-image-cancel" type="button"
                                class="btn btn-outline-dark btn-sm">{{'cancel' | i}}</button>
                        <button id="catalog-add-image-submit" type="button"
                                class="btn btn-outline-success btn-sm" disabled>{{'create' | i}}</button>
                    </div>
                </div>
            </div>
        </div>
        <div id="catalog-add-template-modal" class="modal fade" tabindex="-1" role="dialog"
             aria-hidden="true" aria-labelledby="catalog-add-template-title">
            <div class="modal-dialog modal-dialog-centered" role="document">
                <div class="modal-content">
                    <div class="modal-header">
                        <h5 class="modal-title" id="catalog-add-template-title">{{'add template' | i}}</h5>
                        <button type="button" class="close" data-dismiss="modal"
                                aria-label="{{'close' | i}}"><span aria-hidden="true">&times;</span></button>
                    </div>
                    <div class="modal-body">
                        <div id="catalog-add-template-error" class="alert alert-danger d-none py-2" role="alert"></div>
                        <div class="form-row">
                            <div class="form-group col-md-6">
                                <label for="catalog-add-template-node">{{'node' | i}}</label>
                                <select id="catalog-add-template-node" class="form-control form-control-sm"></select>
                            </div>
                            <div class="form-group col-md-6">
                                <label for="catalog-add-template-image">{{'image' | i}}</label>
                                <select id="catalog-add-template-image" class="form-control form-control-sm"></select>
                            </div>
                        </div>
                        <div class="form-row">
                            <div class="form-group col-md-6">
                                <label for="catalog-add-template-name">{{'name' | i}}</label>
                                <input id="catalog-add-template-name" type="text"
                                       class="form-control form-control-sm" autocomplete="off">
                            </div>
                            <div class="form-group col-md-6">
                                <label for="catalog-add-template-version">{{'version' | i}}</label>
                                <input id="catalog-add-template-version" type="text"
                                       class="form-control form-control-sm" autocomplete="off" placeholder="v1">
                            </div>
                        </div>
                        <div class="form-row">
                            <div class="form-group col-md-6">
                                <label for="catalog-add-template-os">{{'os family' | i}}</label>
                                <input id="catalog-add-template-os" type="text"
                                       class="form-control form-control-sm" autocomplete="off" placeholder="linux">
                            </div>
                            <div class="form-group col-md-6">
                                <label for="catalog-add-template-user">{{'default user' | i}}</label>
                                <input id="catalog-add-template-user" type="text"
                                       class="form-control form-control-sm" autocomplete="off" placeholder="root">
                            </div>
                        </div>
                        <div class="form-row">
                            <div class="form-group col-md-6">
                                <label for="catalog-add-template-cpu">{{'cpu' | i}}</label>
                                <input id="catalog-add-template-cpu" type="number" min="1" step="1"
                                       class="form-control form-control-sm">
                            </div>
                            <div class="form-group col-md-6">
                                <label for="catalog-add-template-mem">{{'memory' | i}} (MiB)</label>
                                <input id="catalog-add-template-mem" type="number" min="64" step="64"
                                       class="form-control form-control-sm">
                            </div>
                        </div>
                        <div class="form-row">
                            <div class="form-group col-md-6">
                                <label for="catalog-add-template-mindisk">{{'min disk' | i}}</label>
                                <input id="catalog-add-template-mindisk" type="text"
                                       class="form-control form-control-sm" autocomplete="off"
                                       placeholder="10GiB">
                            </div>
                            <div class="form-group col-md-6">
                                <label for="catalog-add-template-bridge">{{'bridge' | i}}</label>
                                <input id="catalog-add-template-bridge" type="text"
                                       class="form-control form-control-sm" autocomplete="off"
                                       placeholder="virbr0">
                            </div>
                        </div>
                    </div>
                    <div class="modal-footer">
                        <button id="catalog-add-template-cancel" type="button"
                                class="btn btn-outline-dark btn-sm">{{'cancel' | i}}</button>
                        <button id="catalog-add-template-submit" type="button"
                                class="btn btn-outline-success btn-sm" disabled>{{'create' | i}}</button>
                    </div>
                </div>
            </div>
        </div>
        <div id="catalog-add-secret-modal" class="modal fade" tabindex="-1" role="dialog"
             aria-hidden="true" aria-labelledby="catalog-add-secret-title">
            <div class="modal-dialog modal-dialog-centered" role="document">
                <div class="modal-content">
                    <div class="modal-header">
                        <h5 class="modal-title" id="catalog-add-secret-title">{{'add deploy key' | i}}</h5>
                        <button type="button" class="close" data-dismiss="modal"
                                aria-label="{{'close' | i}}"><span aria-hidden="true">&times;</span></button>
                    </div>
                    <div class="modal-body">
                        <div id="catalog-add-secret-error" class="alert alert-danger d-none py-2" role="alert"></div>
                        <div id="catalog-add-secret-form">
                            <div class="form-row">
                                <div class="form-group col-md-6">
                                    <label for="catalog-add-secret-node">{{'node' | i}}</label>
                                    <select id="catalog-add-secret-node" class="form-control form-control-sm"></select>
                                </div>
                                <div class="form-group col-md-6">
                                    <label for="catalog-add-secret-name">{{'name' | i}}</label>
                                    <input id="catalog-add-secret-name" type="text"
                                           class="form-control form-control-sm" autocomplete="off">
                                </div>
                            </div>
                            <div class="form-group">
                                <label>{{'type' | i}}</label>
                                <div class="d-flex align-items-center">
                                    <input id="catalog-add-secret-generate-mode" type="radio" class="mr-2"
                                           name="catalog-add-secret-mode" value="generate" checked>
                                    <label class="mb-0 mr-3" for="catalog-add-secret-generate-mode">{{'generate' | i}}</label>
                                    <input id="catalog-add-secret-import-mode" type="radio" class="mr-2"
                                           name="catalog-add-secret-mode" value="import">
                                    <label class="mb-0" for="catalog-add-secret-import-mode">{{'import public key' | i}}</label>
                                </div>
                            </div>
                            <div id="catalog-add-secret-import-pane" class="form-group d-none mb-0">
                                <label for="catalog-add-secret-public">{{'public key' | i}}</label>
                                <textarea id="catalog-add-secret-public" class="form-control form-control-sm"
                                          rows="3" placeholder="ssh-ed25519 AAAA..."></textarea>
                            </div>
                        </div>
                        <div id="catalog-add-secret-result" class="d-none">
                            <dl class="row mb-0">
                                <dt class="col-sm-4">{{'public key' | i}}</dt>
                                <dd class="col-sm-8 res-code" style="word-break:break-all"
                                    id="catalog-add-secret-result-public">—</dd>
                                <dt class="col-sm-4 mb-0">{{'fingerprint' | i}}</dt>
                                <dd class="col-sm-8 mb-0 res-code"
                                    id="catalog-add-secret-result-fingerprint">—</dd>
                            </dl>
                            <div class="mt-2">
                                <button id="catalog-add-secret-copy" type="button"
                                        class="btn btn-outline-dark btn-sm">
                                    <i class="bi bi-clipboard" aria-hidden="true"></i>{{'copy' | i}}
                                </button>
                                <button id="catalog-add-secret-download" type="button"
                                        class="btn btn-outline-dark btn-sm">
                                    <i class="bi bi-download" aria-hidden="true"></i>{{'download' | i}}
                                </button>
                            </div>
                        </div>
                    </div>
                    <div class="modal-footer">
                        <button id="catalog-add-secret-cancel" type="button"
                                class="btn btn-outline-dark btn-sm">{{'cancel' | i}}</button>
                        <button id="catalog-add-secret-submit" type="button"
                                class="btn btn-outline-success btn-sm" disabled>{{'create' | i}}</button>
                    </div>
                </div>
            </div>
        </div>` : ""}
        <div id="catalog-detail-host"></div>
        </div>`);
    }
}
