import {Widget} from "../widget.js";
import {I18N} from "../../lib/i18n.js";
import {AuditApi} from "../../api/auditapi.js";
import {Role} from "../../lib/role.js";

const MODAL_ID = "#auditFullModal";
const DETAIL_ID = "#auditFullDetailModal";
const PAGE_SIZE = 50;
const FILTERS = [
    '#af-q', '#af-user', '#af-action', '#af-node',
    '#af-method', '#af-status', '#af-from', '#af-to',
];

// Full audit browser opened from the expand button in the navigation audit
// rail. The rail itself stays compact for every user; this modal is
// admin-only and is appended to <body> so Bootstrap can stack it over the
// fixed navigation rail.
export class AuditFullWid extends Widget {
    // {
    //   tasks: 'tasks',
    // }
    constructor(props) {
        super(props || {});
        this.api = new AuditApi();
        this.items = [];
        this.total = 0;
        this.offset = 0;
        this.limit = PAGE_SIZE;
        this.seq = 0;
    }

    sel(selector) {
        return `${MODAL_ID} ${selector}`;
    }

    val(selector) {
        let value = $(this.sel(selector)).val();
        return value == null ? "" : String(value);
    }

    filters() {
        return {
            q: this.val('#af-q').trim(),
            user: this.val('#af-user'),
            action: this.val('#af-action'),
            node: this.val('#af-node'),
            method: this.val('#af-method'),
            statusClass: this.val('#af-status'),
            from: this.val('#af-from'),
            to: this.val('#af-to'),
        };
    }

    ensureModal() {
        this.view = $(MODAL_ID);
        if (this.view.length > 0) {
            return this.view;
        }
        this.view = $(this.compile(`
        <div id="auditFullModal" class="modal fade audit-full-modal" tabindex="-1" role="dialog"
             aria-labelledby="auditFullTitle" aria-label="{{'audit' | i}}" aria-hidden="true">
            <div class="modal-dialog modal-lg" role="document">
                <div class="modal-content">
                    <div class="modal-header">
                        <div class="page-head">
                            <span class="page-mark tone-sky"><i class="bi bi-shield-check" aria-hidden="true"></i></span>
                            <span class="audit-full-heading">
                                <h2 class="page-head-title" id="auditFullTitle">{{'audit log' | i}}</h2>
                                <span class="page-head-desc">{{'operation and security audit' | i}}</span>
                            </span>
                        </div>
                        <button type="button" class="close" data-dismiss="modal" aria-label="{{'close' | i}}">
                            <span aria-hidden="true">&times;</span>
                        </button>
                    </div>
                    <div class="modal-body audit-full-body">
                        <form id="afForm" class="audit-filters audit-full-filters"
                              aria-label="{{'filters' | i}}" onsubmit="return false">
                            <div class="form-row align-items-end audit-basic-filters">
                                <div class="form-group col-12 col-md-6">
                                    <label class="audit-filter-label" for="af-q">{{'search' | i}}</label>
                                    <div class="list-filter audit-search">
                                        <i class="bi bi-search" aria-hidden="true"></i>
                                        <input id="af-q" type="search" class="form-control form-control-sm"
                                               autocomplete="off" placeholder="{{'filter audit' | i}}"
                                               aria-label="{{'filter audit' | i}}">
                                    </div>
                                </div>
                                <div class="form-group col-12 col-md-auto audit-filter-actions">
                                    <button id="af-apply" type="button" class="btn btn-outline-info btn-sm">
                                        <i class="bi bi-funnel" aria-hidden="true"></i>{{'apply' | i}}
                                    </button>
                                    <button id="af-reset" type="button" class="btn btn-outline-dark btn-sm">
                                        <i class="bi bi-arrow-counterclockwise" aria-hidden="true"></i>{{'reset' | i}}
                                    </button>
                                    <button id="af-advanced" type="button" class="btn btn-outline-dark btn-sm"
                                            aria-expanded="false" aria-controls="afAdvanced">
                                        <i class="bi bi-chevron-down" aria-hidden="true"></i><span
                                            class="audit-advanced-toggle-text">{{'advanced filters' | i}}</span>
                                    </button>
                                </div>
                            </div>
                            <div id="afAdvanced" class="audit-advanced">
                                <div class="form-row align-items-end">
                                    <div class="form-group col-6 col-md-3">
                                        <label class="audit-filter-label" for="af-user">{{'user' | i}}</label>
                                        <select id="af-user" class="form-control form-control-sm">
                                            <option value="">{{'any' | i}}</option>
                                        </select>
                                    </div>
                                    <div class="form-group col-6 col-md-3">
                                        <label class="audit-filter-label" for="af-action">{{'action' | i}}</label>
                                        <select id="af-action" class="form-control form-control-sm">
                                            <option value="">{{'any' | i}}</option>
                                        </select>
                                    </div>
                                    <div class="form-group col-6 col-md-3">
                                        <label class="audit-filter-label" for="af-node">{{'node' | i}}</label>
                                        <select id="af-node" class="form-control form-control-sm">
                                            <option value="">{{'any' | i}}</option>
                                        </select>
                                    </div>
                                    <div class="form-group col-6 col-md-3">
                                        <label class="audit-filter-label" for="af-method">{{'method' | i}}</label>
                                        <select id="af-method" class="form-control form-control-sm">
                                            <option value="">{{'any' | i}}</option>
                                            <option value="POST">POST</option>
                                            <option value="PUT">PUT</option>
                                            <option value="DELETE">DELETE</option>
                                        </select>
                                    </div>
                                    <div class="form-group col-6 col-md-3">
                                        <label class="audit-filter-label" for="af-status">{{'status class' | i}}</label>
                                        <select id="af-status" class="form-control form-control-sm">
                                            <option value="">{{'any' | i}}</option>
                                            <option value="2">2xx</option>
                                            <option value="3">3xx</option>
                                            <option value="4">4xx</option>
                                            <option value="5">5xx</option>
                                        </select>
                                    </div>
                                    <div class="form-group col-6 col-md-3">
                                        <label class="audit-filter-label" for="af-from">{{'from' | i}}</label>
                                        <input id="af-from" type="datetime-local" class="form-control form-control-sm">
                                    </div>
                                    <div class="form-group col-6 col-md-3">
                                        <label class="audit-filter-label" for="af-to">{{'to' | i}}</label>
                                        <input id="af-to" type="datetime-local" class="form-control form-control-sm">
                                    </div>
                                </div>
                            </div>
                        </form>
                        <div class="row card-body-hdl audit-toolbar audit-full-toolbar">
                            <div class="col-auto mr-auto audit-total">
                                <span id="af-total"></span>
                            </div>
                            <div class="col-auto list-toolbar-right">
                                <a id="af-export" class="btn btn-outline-dark btn-sm" href="javascript:void(0)">
                                    <i class="bi bi-download" aria-hidden="true"></i>{{'export csv' | i}}
                                </a>
                                <button id="af-refresh" type="button" class="btn btn-outline-dark btn-sm">
                                    <i class="bi bi-arrow-clockwise" aria-hidden="true"></i>{{'refresh' | i}}
                                </button>
                            </div>
                        </div>
                        <div class="card-body-tbl audit-full-table">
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
                                </tr>
                                </thead>
                                <tbody id="af-body">
                                <tr><td colspan="9" class="text-center text-muted">{{'loading audit' | i}}</td></tr>
                                </tbody>
                            </table>
                        </div>
                        <div class="audit-pager audit-full-pager">
                            <button id="af-prev" type="button" class="btn btn-outline-dark btn-sm"
                                    title="{{'previous' | i}}" aria-label="{{'previous' | i}}">
                                <i class="bi bi-chevron-left" aria-hidden="true"></i>
                            </button>
                            <span id="af-page" class="audit-page-info">1 / 1</span>
                            <button id="af-next" type="button" class="btn btn-outline-dark btn-sm"
                                    title="{{'next' | i}}" aria-label="{{'next' | i}}">
                                <i class="bi bi-chevron-right" aria-hidden="true"></i>
                            </button>
                        </div>
                    </div>
                </div>
            </div>
        </div>`)).appendTo('body');
        return this.view;
    }

    ensureDetailModal() {
        let modal = $(DETAIL_ID);
        if (modal.length > 0) {
            return modal;
        }
        modal = $(this.compile(`
        <div id="auditFullDetailModal" class="modal fade audit-full-detail-modal" tabindex="-1"
             role="dialog" aria-labelledby="auditFullDetailTitle" aria-hidden="true">
            <div class="modal-dialog modal-dialog-centered" role="document">
                <div class="modal-content history-detail-modal">
                    <div class="modal-header">
                        <div class="page-head">
                            <span class="page-mark tone-sky"><i class="bi bi-shield-check" aria-hidden="true"></i></span>
                            <h2 class="modal-title h5" id="auditFullDetailTitle">{{'audit detail' | i}}</h2>
                        </div>
                        <button type="button" class="close" data-dismiss="modal" aria-label="{{'close' | i}}">
                            <span aria-hidden="true">&times;</span>
                        </button>
                    </div>
                    <div class="modal-body">
                        <div class="history-detail-head">
                            <span class="nav-history-method" data-af-method></span>
                            <span class="history-detail-status" data-af-status></span>
                        </div>
                        <dl class="history-detail-facts">
                            <div class="history-detail-fact">
                                <dt>{{'date' | i}}</dt><dd data-af-detail="date"></dd>
                            </div>
                            <div class="history-detail-fact">
                                <dt>{{'user' | i}}</dt><dd data-af-detail="user"></dd>
                            </div>
                            <div class="history-detail-fact">
                                <dt>{{'action' | i}}</dt><dd data-af-detail="action"></dd>
                            </div>
                            <div class="history-detail-fact">
                                <dt>{{'node' | i}}</dt><dd data-af-detail="node"></dd>
                            </div>
                            <div class="history-detail-fact">
                                <dt>{{'method' | i}}</dt><dd data-af-detail="method"></dd>
                            </div>
                            <div class="history-detail-fact">
                                <dt>{{'url' | i}}</dt><dd class="history-detail-url" data-af-detail="url"></dd>
                            </div>
                            <div class="history-detail-fact">
                                <dt>{{'target' | i}}</dt><dd data-af-detail="target"></dd>
                            </div>
                            <div class="history-detail-fact">
                                <dt>{{'status' | i}}</dt><dd data-af-detail="status"></dd>
                            </div>
                            <div class="history-detail-fact">
                                <dt>{{'result' | i}}</dt><dd class="history-detail-result" data-af-detail="result"></dd>
                            </div>
                            <div class="history-detail-fact">
                                <dt>{{'client' | i}}</dt><dd data-af-detail="client"></dd>
                            </div>
                        </dl>
                    </div>
                    <div class="modal-footer">
                        <button type="button" class="btn btn-outline-dark btn-sm"
                                data-dismiss="modal">{{'close' | i}}</button>
                    </div>
                </div>
            </div>
        </div>`)).appendTo('body');
        return modal;
    }

    bind() {
        let view = this.view;
        view.find('#af-apply').off('click.auditfull').on('click.auditfull', () => this.applyFilters());
        view.find('#af-advanced').off('click.auditfull').on('click.auditfull', () => this.toggleAdvanced());
        view.find('#af-reset').off('click.auditfull').on('click.auditfull', () => this.resetFilters());
        view.find('#af-refresh').off('click.auditfull').on('click.auditfull', () => this.refresh());
        view.find('#af-export').off('click.auditfull').on('click.auditfull', (e) => {
            e.preventDefault();
            window.location.href = this.api.exportUrl(this.filters());
        });
        for (let selector of FILTERS) {
            if (selector === '#af-q') {
                continue;
            }
            view.find(selector).off('change.auditfull').on('change.auditfull', () => this.applyFilters());
        }
        view.find('#af-q').off('keydown.auditfull').on('keydown.auditfull', (e) => {
            if (e.key === 'Enter' || e.keyCode === 13) {
                e.preventDefault();
                this.applyFilters();
            }
        });
        view.find('#af-prev').off('click.auditfull').on('click.auditfull', () => this.prevPage());
        view.find('#af-next').off('click.auditfull').on('click.auditfull', () => this.nextPage());

        let body = view.find('#af-body');
        body.off('click.auditfullrow').on('click.auditfullrow', 'tr.js-audit-row', (e) => {
            let item = this.items[Number($(e.currentTarget).attr('data-index'))];
            if (item) {
                this.showDetail(item);
            }
        });
        body.off('keydown.auditfullrow').on('keydown.auditfullrow', 'tr.js-audit-row', (e) => {
            if (e.key === 'Enter' || e.key === ' ') {
                e.preventDefault();
                let item = this.items[Number($(e.currentTarget).attr('data-index'))];
                if (item) {
                    this.showDetail(item);
                }
            }
        });
    }

    open() {
        if (!Role.isAdmin()) {
            return;
        }
        this.ensureModal();
        this.bind();
        this.loadMeta();
        this.refresh();
        this.view.modal('show');
    }

    close() {
        if (this.view) {
            this.view.modal('hide');
        }
    }

    advancedOpen() {
        return $(this.sel('#afAdvanced')).hasClass('is-open');
    }

    toggleAdvanced() {
        this.setAdvanced(!this.advancedOpen());
    }

    setAdvanced(open) {
        $(this.sel('#afAdvanced')).toggleClass('is-open', !!open);
        let button = $(this.sel('#af-advanced'));
        button.attr('aria-expanded', open ? 'true' : 'false');
        button.find('.audit-advanced-toggle-text')
            .text(open ? I18N.i('hide advanced filters') : I18N.i('advanced filters'));
        button.find('i.bi').attr('class', 'bi ' + (open ? 'bi-chevron-up' : 'bi-chevron-down'));
    }

    applyFilters() {
        this.offset = 0;
        this.refresh();
    }

    resetFilters() {
        for (let selector of FILTERS) {
            $(this.sel(selector)).val('');
        }
        this.setAdvanced(false);
        this.offset = 0;
        this.refresh();
    }

    loadMeta() {
        this.api.meta((resp) => {
            this.fillSelect('#af-user', AuditApi.users(resp));
            this.fillSelect('#af-action', AuditApi.actions(resp));
            this.fillSelect('#af-node', AuditApi.nodes(resp));
        }, () => {
            // The filters still work without the distinct value lists.
        });
    }

    fillSelect(selector, values) {
        let select = $(this.sel(selector));
        let current = select.val() || "";
        select.find('option:not(:first)').remove();
        for (let value of values) {
            if (!value) {
                continue;
            }
            select.append($("<option>").attr("value", value).text(value));
        }
        let present = values.some((value) => String(value) === String(current));
        select.val(present ? current : "");
    }

    refresh() {
        let seq = ++this.seq;
        let filters = this.filters();
        $(this.sel('#af-body')).html(
            `<tr><td colspan="9" class="text-center text-muted">${I18N.i("loading audit")}</td></tr>`);
        $(this.sel('#af-export')).attr('href', this.api.exportUrl(filters));
        this.api.list(filters, {limit: this.limit, offset: this.offset}, (resp) => {
            if (seq !== this.seq) {
                return;
            }
            let items = Array.isArray(resp.items) ? resp.items : [];
            this.items = items.map((item) => this.prepare(item));
            let metadata = resp.metadata || {};
            this.total = Number(metadata.total);
            if (!Number.isFinite(this.total)) {
                this.total = this.items.length;
            }
            this.renderRows();
            this.updatePager();
        }, (err) => {
            if (seq !== this.seq) {
                return;
            }
            this.items = [];
            this.total = 0;
            this.renderError(err);
            this.updatePager();
        });
    }

    prepare(item) {
        item = item || {};
        let method = String(item.method || "").toUpperCase();
        let status = Number(item.status) || 0;
        let result = String(item.result || "");
        let statusClass = status >= 100 ? Math.floor(status / 100) : 0;
        return {
            date: item.date || "",
            dateDisplay: this.formatDate(item.date),
            user: item.user || "-",
            action: item.action || "-",
            node: item.node || "localhost",
            method: method || "-",
            methodClass: this.methodClass(method),
            url: item.url || "-",
            target: item.target || "-",
            status: status || "-",
            statusClass: statusClass ? `is-${statusClass}xx` : "",
            result: result || "-",
            resultDisplay: this.shortResult(result),
            client: item.client || "-",
        };
    }

    formatDate(value) {
        let date = new Date(value || "");
        if (isNaN(date.getTime())) {
            return String(value || "-");
        }
        let pad = (n) => String(n).padStart(2, "0");
        return [
            date.getFullYear(), "-", pad(date.getMonth() + 1), "-", pad(date.getDate()),
            " ", pad(date.getHours()), ":", pad(date.getMinutes()), ":", pad(date.getSeconds()),
        ].join("");
    }

    shortResult(value) {
        let text = String(value || "").replace(/\s+/g, " ").trim();
        if (!text) {
            return "-";
        }
        return text.length > 96 ? text.slice(0, 96) + "…" : text;
    }

    methodClass(method) {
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

    renderRows() {
        if (this.items.length === 0) {
            $(this.sel('#af-body')).html(this.compile(`
                <tr><td colspan="9" class="text-center text-muted">{{'no audit records' | i}}</td></tr>`));
            return;
        }
        $(this.sel('#af-body')).html(this.compile(`
            {{each items v i}}
            <tr class="js-audit-row" data-index="{{i}}" tabindex="0" role="button">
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
            </tr>
            {{/each}}`, {items: this.items}));
    }

    totalPages() {
        return Math.max(1, Math.ceil(this.total / this.limit));
    }

    page() {
        return Math.floor(this.offset / this.limit) + 1;
    }

    updatePager() {
        let page = this.page();
        let pages = this.totalPages();
        $(this.sel('#af-page')).text(I18N.i('page count')
            .replace('{page}', String(page))
            .replace('{pages}', String(pages)));
        $(this.sel('#af-total')).text(I18N.i('total records')
            .replace('{total}', String(this.total)));
        $(this.sel('#af-prev')).prop('disabled', page <= 1);
        $(this.sel('#af-next')).prop('disabled', page >= pages);
    }

    prevPage() {
        if (this.page() > 1) {
            this.offset = Math.max(0, this.offset - this.limit);
            this.refresh();
        }
    }

    nextPage() {
        if (this.page() < this.totalPages()) {
            this.offset += this.limit;
            this.refresh();
        }
    }

    renderError(err) {
        let message = "";
        if (err) {
            message = err.responseText || err.statusText || "";
        }
        message = String(message || "").trim();
        let code = message ? `<code>${$("<div>").text(message).html()}</code>` : "";
        $(this.sel('#af-body')).html(this.compile(`
            <tr><td colspan="9" class="text-center">
                <span class="text-danger">
                    <i class="bi bi-exclamation-triangle" aria-hidden="true"></i>
                    {{'failed to load audit' | i}}
                </span>
                ${code}
            </td></tr>`));
    }

    showDetail(item) {
        let modal = this.ensureDetailModal();
        let failed = Number(item.status) >= 400 ||
            /(fail|error|denied|forbidden|invalid|conflict|refused)/i.test(item.result || "");
        modal.find('[data-af-method]')
            .attr('class', 'nav-history-method ' + item.methodClass)
            .text(item.method);
        modal.find('[data-af-status]')
            .removeClass('is-ok is-fail')
            .addClass(failed ? 'is-fail' : 'is-ok')
            .text(item.status === "-" ? I18N.i("unknown") : String(item.status));
        for (let field of ['date', 'user', 'action', 'node', 'method', 'url', 'target', 'status', 'result', 'client']) {
            modal.find(`[data-af-detail="${field}"]`).text(item[field] || "-");
        }
        modal.modal('show');
    }
}
