import {Container} from "./container.js";
import {Permission} from "../lib/permission.js";
import {Location} from "../lib/location.js";
import {I18N} from "../lib/i18n.js";
import {AuditApi} from "../api/auditapi.js";
import {formatTime} from "../lib/time.js";
import {hideModal} from "../lib/modal.js";
import {Toast} from "../lib/toast.js";

// Server-side paging: the manager returns one page of the audit trail at a
// time, so the table never holds more than this many rows. The select in the
// pager switches between these sizes without a reload.
const DEFAULT_PAGE_SIZE = 10;
const PAGE_SIZES = [5, 10, 20, 50];
const SEARCH_DEBOUNCE = 250;
// time, user, action, node, target, method, status, result, client, actions
const COLUMNS = 10;
// Every advanced filter applies immediately on change.
const SELECT_FILTERS = [
    "#audit-user", "#audit-action", "#audit-node", "#audit-method",
    "#audit-status", "#audit-from", "#audit-to",
];

function methodClass(method) {
    switch (method) {
    case "POST":
        return "is-post";
    case "PUT":
        return "is-put";
    case "DELETE":
        return "is-delete";
    default:
        return "is-get";
    }
}

function shortResult(value) {
    const text = String(value || "").replace(/\s+/g, " ").trim();
    if (!text) {
        return "-";
    }
    return text.length > 96 ? text.slice(0, 96) + "…" : text;
}

// The audit trail is manager-local data behind /api/audit, /api/audit/meta and
// /api/audit/export. Administrators read the whole trail; a manager guest
// password session reads and exports only its own records (the server forces
// the user filter and scopes the meta facets). It lists the filtered records
// with server-side paging and opens one record in a dialog (the full result and
// the request id do not fit the table).
export class Audit extends Container {
    // {
    //    parent: "#container",
    // }
    constructor(props) {
        super(props);
        // The router already refuses #/audit for identities without audit
        // access; guard direct construction too and fall back to the overview.
        if (!Permission.canReadAudit()) {
            Location.set("/cluster");
            return;
        }
        this.current = "#index";
        this.api = new AuditApi();
        this.items = [];
        this.total = 0;
        this.offset = 0;
        this.limit = DEFAULT_PAGE_SIZE;
        this.searchTimer = 0;
        this.seq = 0;
        this.metaSeq = 0;
        this.alive = true;
        // Tab switches destroy the page; a late callback must not touch the
        // DOM of the page that replaced it.
        this.render();
        this.loading();
    }

    destroy() {
        this.alive = false;
        this.seq = 0;
        this.metaSeq = 0;
        window.clearTimeout(this.searchTimer);
        this.searchTimer = 0;
    }

    loading() {
        this.title(I18N.i("audit log"));
        this.bind();
        this.loadMeta();
        this.refresh();
    }

    bind() {
        $(this.id("#audit-advanced")).off("click.audit").on("click.audit", () => this.toggleAdvanced());
        $(this.id("#audit-reset")).off("click.audit").on("click.audit", () => this.resetFilters());
        $(this.id("#audit-refresh")).off("click.audit").on("click.audit", () => this.refresh());
        $(this.id("#audit-prev")).off("click.audit").on("click.audit", () => this.prevPage());
        $(this.id("#audit-next")).off("click.audit").on("click.audit", () => this.nextPage());
        $(this.id("#audit-page-size")).off("change.audit").on("change.audit", (e) => {
            const size = parseInt($(e.currentTarget).val(), 10);
            this.limit = PAGE_SIZES.indexOf(size) >= 0 ? size : DEFAULT_PAGE_SIZE;
            this.offset = 0;
            this.refresh();
        });
        // The search is live like the guests page: typing reloads after a
        // short debounce, Enter applies immediately.
        $(this.id("#audit-q")).off("input.audit").on("input.audit", () => {
            window.clearTimeout(this.searchTimer);
            this.searchTimer = window.setTimeout(() => this.applyFilters(), SEARCH_DEBOUNCE);
        });
        $(this.id("#audit-q")).off("keydown.audit").on("keydown.audit", (e) => {
            if (e.key === "Enter" || e.keyCode === 13) {
                e.preventDefault();
                window.clearTimeout(this.searchTimer);
                this.applyFilters();
            }
        });
        for (const selector of SELECT_FILTERS) {
            $(this.id(selector)).off("change.audit").on("change.audit", () => this.applyFilters());
        }

        // Rows are delegated: a refresh only replaces the tbody content. The
        // row action menu lives in the last cell, so its trigger and items are
        // excluded from the row-level shortcut.
        const body = $(this.id("#audit-body"));
        body.off("click.auditrow").on("click.auditrow", "tr.js-audit-row", (e) => {
            if ($(e.target).closest(".table-row-actions").length > 0) {
                return;
            }
            this.showDetail(this.items[Number($(e.currentTarget).attr("data-index"))]);
        });
        body.off("keydown.auditrow").on("keydown.auditrow", "tr.js-audit-row", (e) => {
            if ($(e.target).closest(".table-row-actions").length > 0) {
                return;
            }
            if (e.key === "Enter" || e.key === " " || e.keyCode === 13 || e.keyCode === 32) {
                e.preventDefault();
                this.showDetail(this.items[Number($(e.currentTarget).attr("data-index"))]);
            }
        });
        // The global row-menu binder (widget/common/rowactions.js) closes the
        // menu after a [data-action] click; this only runs the action.
        body.off("click.auditaction").on("click.auditaction", ".table-row-menu [data-action]", (e) => {
            const button = $(e.currentTarget);
            const row = button.closest("tr.js-audit-row");
            const item = this.items[Number(row.attr("data-index"))];
            if (!item || button.prop("disabled") || button.hasClass("disabled")) {
                return;
            }
            const action = String(button.attr("data-action") || "");
            if (action === "detail") {
                this.showDetail(item);
            } else if (action === "copy-request-id") {
                this.copyRequestId(item.requestId);
            }
        });

        // Bootstrap 4 ignores hide() during the opening transition and would
        // leave the dialog open on a fast click; queue the close instead.
        const modal = $(this.id("#audit-detail-modal"));
        modal.find('[data-dismiss="modal"]').off("click.auditdismiss").on("click.auditdismiss", (e) => {
            e.preventDefault();
            hideModal(modal);
        });
    }

    // ---- filters ---------------------------------------------------------

    val(selector) {
        const value = $(this.id(selector)).val();
        return value == null ? "" : String(value);
    }

    filters() {
        return {
            q: this.val("#audit-q").trim(),
            user: this.val("#audit-user"),
            action: this.val("#audit-action"),
            node: this.val("#audit-node"),
            method: this.val("#audit-method"),
            statusClass: this.val("#audit-status"),
            from: this.val("#audit-from"),
            to: this.val("#audit-to"),
        };
    }

    advancedOpen() {
        return $(this.id("#auditAdvanced")).hasClass("is-open");
    }

    toggleAdvanced() {
        this.setAdvanced(!this.advancedOpen());
    }

    setAdvanced(open) {
        $(this.id("#auditAdvanced")).toggleClass("is-open", !!open);
        const button = $(this.id("#audit-advanced"));
        button.attr("aria-expanded", open ? "true" : "false");
        button.find(".audit-advanced-toggle-text")
            .text(open ? I18N.i("hide advanced filters") : I18N.i("advanced filters"));
        button.find("i.bi").attr("class", "bi " + (open ? "bi-chevron-up" : "bi-chevron-down"));
    }

    applyFilters() {
        this.offset = 0;
        this.refresh();
    }

    // Reset clears the search and every advanced value but keeps the advanced
    // panel open, so the operator can keep narrowing the trail.
    resetFilters() {
        window.clearTimeout(this.searchTimer);
        $(this.id("#audit-q")).val("");
        for (const selector of SELECT_FILTERS) {
            $(this.id(selector)).val("");
        }
        this.offset = 0;
        this.refresh();
    }

    // Copy the correlation id from the row menu. The async clipboard API can
    // be unavailable (http origin, denied permission), so fall back to the
    // hidden textarea + execCommand path.
    copyRequestId(value) {
        const text = String(value || "");
        if (text === "" || text === "-") {
            return;
        }
        const done = () => Toast.show("success", I18N.i("request id copied"));
        const fallback = () => {
            const area = document.createElement("textarea");
            area.value = text;
            area.setAttribute("readonly", "");
            area.style.position = "fixed";
            area.style.top = "-1000px";
            area.style.opacity = "0";
            document.body.appendChild(area);
            area.select();
            try {
                document.execCommand("copy");
            } catch (e) {
                // The toast still confirms the action was attempted.
            }
            area.remove();
            done();
        };
        if (navigator.clipboard && typeof navigator.clipboard.writeText === "function") {
            navigator.clipboard.writeText(text).then(done, fallback);
        } else {
            fallback();
        }
    }

    // Distinct user/action/node values come from the same endpoint; a manager
    // guest session only receives facets from its own records. Without them
    // the selects keep only the "Any" option and the filters still accept
    // anything the user types.
    loadMeta() {
        const seq = ++this.metaSeq;
        this.api.meta((resp) => {
            if (!this.alive || seq !== this.metaSeq) {
                return;
            }
            this.fillSelect("#audit-user", AuditApi.users(resp));
            this.fillSelect("#audit-action", AuditApi.actions(resp));
            this.fillSelect("#audit-node", AuditApi.nodes(resp));
        }, () => {
            // Keep the selects usable with their "Any" entry.
        });
    }

    fillSelect(selector, values) {
        const select = $(this.id(selector));
        if (select.length === 0) {
            return;
        }
        const current = select.val() || "";
        select.find("option:not(:first)").remove();
        for (const value of values) {
            if (!value) {
                continue;
            }
            select.append($("<option>").attr("value", value).text(value));
        }
        const present = values.some((value) => String(value) === String(current));
        select.val(present ? current : "");
    }

    // ---- data ------------------------------------------------------------

    refresh() {
        const seq = ++this.seq;
        const filters = this.filters();
        $(this.id("#audit-pager")).addClass("d-none");
        $(this.id("#audit-body")).html(
            `<tr><td colspan="${COLUMNS}" class="text-center text-muted">${I18N.i("loading audit")}</td></tr>`);
        $(this.id("#audit-export")).attr("href", this.api.exportUrl(filters));
        this.api.list(filters, {limit: this.limit, offset: this.offset}, (resp) => {
            if (!this.alive || seq !== this.seq) {
                return;
            }
            resp = resp || {};
            const items = Array.isArray(resp.items) ? resp.items : [];
            this.items = items.map((item) => this.prepare(item));
            const metadata = resp.metadata || {};
            const total = Number(metadata.total);
            this.total = Number.isFinite(total)
                ? Math.max(0, total)
                : this.offset + this.items.length;
            // A previous page outlives the records it showed (an old page
            // after the trail was trimmed): step back to the last real page
            // instead of rendering an empty table.
            if (this.items.length === 0 && this.offset > 0 && this.offset >= this.total) {
                const last = this.total > 0 ? Math.floor((this.total - 1) / this.limit) * this.limit : 0;
                if (last !== this.offset) {
                    this.offset = last;
                    this.refresh();
                    return;
                }
            }
            this.renderRows();
            this.renderToolbar();
            this.renderPager();
        }, (err) => {
            if (!this.alive || seq !== this.seq) {
                return;
            }
            this.items = [];
            this.total = 0;
            this.renderError(err);
            this.renderToolbar();
            this.renderPager();
        });
    }

    prepare(item) {
        item = item || {};
        const method = String(item.method || "").toUpperCase();
        const status = Number(item.status) || 0;
        const statusClass = status >= 100 ? Math.floor(status / 100) : 0;
        const result = String(item.result || "");
        return {
            date: item.date || "",
            dateDisplay: formatTime(item.date) || "-",
            user: item.user || "-",
            action: item.action || "-",
            // The manager aggregates records from nodes that may not be
            // registered any more, so a missing node stays readable.
            node: item.node ? String(item.node) : "—",
            method: method || "-",
            methodClass: methodClass(method),
            url: item.url || "-",
            target: item.target || "-",
            status: status || "-",
            statusClass: statusClass ? `is-${statusClass}xx` : "",
            result: result || "-",
            resultDisplay: shortResult(result),
            client: item.client || "-",
            requestId: item.requestId ? String(item.requestId) : "-",
            requestIdValid: !!item.requestId,
        };
    }

    page() {
        return Math.floor(this.offset / this.limit) + 1;
    }

    pageCount() {
        return Math.max(1, Math.ceil(this.total / this.limit));
    }

    prevPage() {
        if (this.page() > 1) {
            this.offset = Math.max(0, this.offset - this.limit);
            this.refresh();
        }
    }

    nextPage() {
        if (this.page() < this.pageCount()) {
            this.offset += this.limit;
            this.refresh();
        }
    }

    renderToolbar() {
        $(this.id("#audit-total")).text(
            I18N.i("total records").replace("{total}", String(this.total)));
    }

    // Guest-style pager: the row range, the page-size select and the prev/next
    // arrows. It is hidden while the page is empty (loading, error, no rows).
    renderPager() {
        const pager = $(this.id("#audit-pager"));
        if (this.items.length === 0) {
            pager.addClass("d-none");
            return;
        }
        const page = this.page();
        const pages = this.pageCount();
        pager.removeClass("d-none");
        $(this.id("#audit-pager-info")).text(
            `${this.offset + 1}–${this.offset + this.items.length} / ${this.total}`);
        $(this.id("#audit-page-current")).text(String(page));
        $(this.id("#audit-prev")).toggleClass("disabled", page <= 1);
        $(this.id("#audit-next")).toggleClass("disabled", page >= pages);
        $(this.id("#audit-page-size")).val(String(this.limit));
    }

    renderRows() {
        if (this.items.length === 0) {
            $(this.id("#audit-body")).html(this.compile(`
                <tr id="audit-empty"><td colspan="${COLUMNS}" class="text-center text-muted">
                    <i class="bi bi-shield-check" aria-hidden="true"></i>
                    {{'no audit records' | i}}
                </td></tr>`));
            return;
        }
        $(this.id("#audit-body")).html(this.compile(`
            {{each items v i}}
            <tr class="js-audit-row" data-index="{{i}}" data-node="{{v.node}}"
                data-request-id="{{v.requestId}}" tabindex="0" role="button">
                <td class="cell-audit-time">{{v.dateDisplay}}</td>
                <td class="cell-audit-user">{{v.user}}</td>
                <td class="cell-audit-action">{{v.action}}</td>
                <td class="cell-audit-node">{{v.node}}</td>
                <td class="cell-audit-target">
                    <span class="audit-target">{{v.target}}</span>
                    <span class="audit-url" title="{{v.url}}">{{v.url}}</span>
                </td>
                <td><span class="nav-history-method {{v.methodClass}}">{{v.method}}</span></td>
                <td><span class="audit-status {{v.statusClass}}">{{v.status}}</span></td>
                <td class="cell-audit-result" title="{{v.result}}">{{v.resultDisplay}}</td>
                <td class="cell-audit-client">{{v.client}}</td>
                <td class="text-nowrap">
                    <div class="table-row-actions">
                        <button type="button" class="btn btn-outline-dark btn-sm table-row-more"
                                aria-haspopup="true" aria-expanded="false"
                                title="{{'actions' | i}}" aria-label="{{'actions' | i}}">
                            <i class="bi bi-three-dots" aria-hidden="true"></i>
                        </button>
                        <div class="table-row-menu" hidden>
                            <button type="button" class="dropdown-item" data-action="detail">
                                <i class="bi bi-eye" aria-hidden="true"></i>{{'view details' | i}}
                            </button>
                            <button type="button" class="dropdown-item" data-action="copy-request-id"
                                    {{if !v.requestIdValid}}disabled{{/if}}>
                                <i class="bi bi-clipboard" aria-hidden="true"></i>{{'copy request id' | i}}
                            </button>
                        </div>
                    </div>
                </td>
            </tr>
            {{/each}}`, {items: this.items}));
    }

    renderError(err) {
        err = err || {};
        let message = err.responseText || err.statusText || "";
        message = String(message || "").trim();
        const code = message ? `<code>${$("<div>").text(message).html()}</code>` : "";
        $(this.id("#audit-body")).html(this.compile(`
            <tr id="audit-error"><td colspan="${COLUMNS}" class="text-center">
                <span class="text-danger">
                    <i class="bi bi-exclamation-triangle" aria-hidden="true"></i>
                    {{'failed to load audit' | i}}
                </span>
                ${code}
            </td></tr>`));
    }

    // ---- record detail ---------------------------------------------------

    showDetail(item) {
        if (!item) {
            return;
        }
        const modal = $(this.id("#audit-detail-modal"));
        const failed = Number(item.status) >= 400 ||
            /(fail|error|denied|forbidden|invalid|conflict|refused)/i.test(item.result || "");
        modal.find("[data-audit-method]")
            .attr("class", "nav-history-method " + item.methodClass)
            .text(item.method);
        modal.find("[data-audit-status]")
            .removeClass("is-ok is-fail")
            .addClass(failed ? "is-fail" : "is-ok")
            .text(item.status === "-" ? I18N.i("unknown") : String(item.status));
        const values = {
            date: item.dateDisplay,
            user: item.user,
            action: item.action,
            method: item.method,
            url: item.url,
            target: item.target,
            node: item.node,
            requestId: item.requestId,
            status: item.status === "-" ? I18N.i("unknown") : String(item.status),
            result: item.result,
            client: item.client,
        };
        for (const field of Object.keys(values)) {
            modal.find(`[data-audit-detail="${field}"]`).text(values[field]);
        }
        // The request id is the join key to the node-side request logs, so the
        // full value stays available on hover even when the dialog wraps it.
        modal.find('[data-audit-detail="requestId"]').attr("title", item.requestId);
        // show() is ignored while another transition is running; queue the
        // open behind a pending close so opening a second record still works.
        const instance = modal.data("bs.modal");
        if (instance && instance._isTransitioning) {
            if (!instance._isShown) {
                modal.one("hidden.bs.modal.audit", () => {
                    if (this.alive) {
                        modal.modal("show");
                    }
                });
            }
            return;
        }
        modal.modal("show");
    }

    template() {
        return this.compile(`
        <div id="index" class="polarstar-page">
        <div id="audit-page-card" class="card shadow">
            <div class="card-header">
                <div class="page-head">
                    <span class="page-mark tone-sky"><i class="bi bi-shield-check" aria-hidden="true"></i></span>
                    <span class="page-head-text">
                        <span class="page-head-title">{{'audit log' | i}}</span>
                        <span class="page-head-desc">{{'operation and security audit' | i}}</span>
                    </span>
                </div>
            </div>
            <div class="card-body">
                <div class="row card-body-hdl audit-toolbar">
                    <div class="col-auto mr-auto audit-total">
                        <span id="audit-total">—</span>
                    </div>
                    <div class="col-auto list-toolbar-right">
                        <div class="list-filter">
                            <i class="bi bi-search" aria-hidden="true"></i>
                            <input id="audit-q" type="search" class="form-control form-control-sm"
                                   autocomplete="off" placeholder="{{'filter audit' | i}}"
                                   aria-label="{{'filter audit' | i}}">
                        </div>
                        <button id="audit-advanced" type="button" class="btn btn-outline-dark btn-sm"
                                aria-expanded="false" aria-controls="auditAdvanced">
                            <i class="bi bi-chevron-down" aria-hidden="true"></i><span
                                class="audit-advanced-toggle-text">{{'advanced filters' | i}}</span>
                        </button>
                        <button id="audit-reset" type="button" class="btn btn-outline-dark btn-sm">
                            <i class="bi bi-arrow-counterclockwise" aria-hidden="true"></i>{{'reset' | i}}
                        </button>
                        <a id="audit-export" class="btn btn-outline-dark btn-sm" href="javascript:void(0)">
                            <i class="bi bi-download" aria-hidden="true"></i>{{'export csv' | i}}
                        </a>
                        <button id="audit-refresh" type="button" class="btn btn-outline-dark btn-sm">
                            <i class="bi bi-arrow-clockwise" aria-hidden="true"></i>{{'refresh' | i}}
                        </button>
                    </div>
                </div>
                <div id="auditAdvanced" class="audit-advanced mt-2">
                    <div class="form-row align-items-end">
                        <div class="form-group col-6 col-md-3">
                            <label class="audit-filter-label" for="audit-user">{{'user' | i}}</label>
                            <select id="audit-user" class="form-control form-control-sm">
                                <option value="">{{'any' | i}}</option>
                            </select>
                        </div>
                        <div class="form-group col-6 col-md-3">
                            <label class="audit-filter-label" for="audit-action">{{'action' | i}}</label>
                            <select id="audit-action" class="form-control form-control-sm">
                                <option value="">{{'any' | i}}</option>
                            </select>
                        </div>
                        <div class="form-group col-6 col-md-3">
                            <label class="audit-filter-label" for="audit-node">{{'node' | i}}</label>
                            <select id="audit-node" class="form-control form-control-sm">
                                <option value="">{{'any' | i}}</option>
                            </select>
                        </div>
                        <div class="form-group col-6 col-md-3">
                            <label class="audit-filter-label" for="audit-method">{{'method' | i}}</label>
                            <select id="audit-method" class="form-control form-control-sm">
                                <option value="">{{'any' | i}}</option>
                                <option value="POST">POST</option>
                                <option value="PUT">PUT</option>
                                <option value="DELETE">DELETE</option>
                            </select>
                        </div>
                        <div class="form-group col-6 col-md-3">
                            <label class="audit-filter-label" for="audit-status">{{'status class' | i}}</label>
                            <select id="audit-status" class="form-control form-control-sm">
                                <option value="">{{'any' | i}}</option>
                                <option value="2">2xx</option>
                                <option value="3">3xx</option>
                                <option value="4">4xx</option>
                                <option value="5">5xx</option>
                            </select>
                        </div>
                        <div class="form-group col-6 col-md-3">
                            <label class="audit-filter-label" for="audit-from">{{'from' | i}}</label>
                            <input id="audit-from" type="datetime-local" class="form-control form-control-sm">
                        </div>
                        <div class="form-group col-6 col-md-3">
                            <label class="audit-filter-label" for="audit-to">{{'to' | i}}</label>
                            <input id="audit-to" type="datetime-local" class="form-control form-control-sm">
                        </div>
                    </div>
                </div>
                <div class="card-body-tbl">
                    <table class="table table-striped">
                        <thead>
                        <tr>
                            <th>{{'time' | i}}</th>
                            <th>{{'user' | i}}</th>
                            <th>{{'action' | i}}</th>
                            <th>{{'node' | i}}</th>
                            <th>{{'target' | i}}</th>
                            <th>{{'method' | i}}</th>
                            <th>{{'status' | i}}</th>
                            <th>{{'result' | i}}</th>
                            <th>{{'client' | i}}</th>
                            <th>{{'actions' | i}}</th>
                        </tr>
                        </thead>
                        <tbody id="audit-body">
                        <tr><td colspan="${COLUMNS}" class="text-center text-muted">{{'loading audit' | i}}</td></tr>
                        </tbody>
                    </table>
                </div>
                <div id="audit-pager" class="polarstar-pager d-none">
                    <span id="audit-pager-info" class="text-muted small"></span>
                    <div class="d-flex align-items-center">
                        <label class="text-muted small mb-0 mr-1" for="audit-page-size">{{'rows per page' | i}}</label>
                        <select id="audit-page-size" class="form-control form-control-sm polarstar-page-size mr-3"
                                aria-label="{{'rows per page' | i}}">
                            <option value="5">5</option>
                            <option value="10">10</option>
                            <option value="20">20</option>
                            <option value="50">50</option>
                        </select>
                        <nav aria-label="{{'page' | i}}">
                            <ul class="pagination pagination-sm mb-0">
                                <li id="audit-prev" class="page-item disabled">
                                    <a class="page-link" href="javascript:void(0)"
                                       title="{{'previous' | i}}">&lsaquo;</a>
                                </li>
                                <li class="page-item disabled">
                                    <span id="audit-page-current" class="page-link">—</span>
                                </li>
                                <li id="audit-next" class="page-item disabled">
                                    <a class="page-link" href="javascript:void(0)"
                                       title="{{'next' | i}}">&rsaquo;</a>
                                </li>
                            </ul>
                        </nav>
                    </div>
                </div>
            </div>
        </div>
        <div id="audit-detail-modal" class="modal fade audit-full-detail-modal" tabindex="-1"
             role="dialog" aria-labelledby="audit-detail-title" aria-hidden="true">
            <div class="modal-dialog modal-dialog-centered" role="document">
                <div class="modal-content history-detail-modal">
                    <div class="modal-header">
                        <div class="page-head">
                            <span class="page-mark tone-sky"><i class="bi bi-shield-check" aria-hidden="true"></i></span>
                            <h2 class="modal-title h5" id="audit-detail-title">{{'audit detail' | i}}</h2>
                        </div>
                        <button type="button" class="close" data-dismiss="modal" aria-label="{{'close' | i}}">
                            <span aria-hidden="true">&times;</span>
                        </button>
                    </div>
                    <div class="modal-body">
                        <div class="history-detail-head">
                            <span class="nav-history-method" data-audit-method></span>
                            <span class="history-detail-status" data-audit-status></span>
                        </div>
                        <dl class="history-detail-facts">
                            <div class="history-detail-fact">
                                <dt>{{'date' | i}}</dt><dd data-audit-detail="date"></dd>
                            </div>
                            <div class="history-detail-fact">
                                <dt>{{'user' | i}}</dt><dd data-audit-detail="user"></dd>
                            </div>
                            <div class="history-detail-fact">
                                <dt>{{'action' | i}}</dt><dd data-audit-detail="action"></dd>
                            </div>
                            <div class="history-detail-fact">
                                <dt>{{'method' | i}}</dt><dd data-audit-detail="method"></dd>
                            </div>
                            <div class="history-detail-fact">
                                <dt>{{'url' | i}}</dt>
                                <dd class="history-detail-url" data-audit-detail="url"></dd>
                            </div>
                            <div class="history-detail-fact">
                                <dt>{{'target' | i}}</dt><dd data-audit-detail="target"></dd>
                            </div>
                            <div class="history-detail-fact">
                                <dt>{{'node' | i}}</dt><dd data-audit-detail="node"></dd>
                            </div>
                            <div class="history-detail-fact">
                                <dt>{{'request id' | i}}</dt>
                                <dd class="cell-audit-client" data-audit-detail="requestId"></dd>
                            </div>
                            <div class="history-detail-fact">
                                <dt>{{'status' | i}}</dt><dd data-audit-detail="status"></dd>
                            </div>
                            <div class="history-detail-fact">
                                <dt>{{'result' | i}}</dt>
                                <dd class="history-detail-result" data-audit-detail="result"></dd>
                            </div>
                            <div class="history-detail-fact">
                                <dt>{{'client' | i}}</dt><dd data-audit-detail="client"></dd>
                            </div>
                        </dl>
                    </div>
                    <div class="modal-footer">
                        <button type="button" class="btn btn-outline-dark btn-sm"
                                data-dismiss="modal">{{'close' | i}}</button>
                    </div>
                </div>
            </div>
        </div>
        </div>`);
    }
}
