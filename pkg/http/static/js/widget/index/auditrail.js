import {AuditApi} from "../../api/auditapi.js";
import {I18N} from "../../lib/i18n.js";
import {Widget} from "../widget.js";

// Compact audit panel shown in the navigation rail for every authenticated
// user. GET /api/audit is ownership-filtered by the server (admins see every
// record, guests their own); the rail shows the newest records and scrolls,
// without search, paging, refresh or CSV controls. The full server-paged
// browser lives in widget/index/auditfull.js and is admin-only.
const RAIL_LIMIT = 500;

export class AuditRailWid extends Widget {
    // {
    //   id: '#xx',
    //   count: '',
    // }
    constructor(props) {
        super(props);
        this.records = [];
        this.total = 0;
        this.count = props.count || null;
        this.onAppend = () => this.refresh();
        window.addEventListener("lightstar:Audit:append", this.onAppend);
        this.bind();
    }

    // The navigation is rebuilt on every route change, so the controls (and
    // the container itself) are new nodes; rebind them without creating a
    // second widget, which would duplicate the global append listener.
    bind() {
        $(this.id).off("auditrail:refresh").on("auditrail:refresh", () => this.refresh());
        // The navigation rebuilds the badge node on each route change; seed it
        // with the count we already have so it never flashes an empty "0".
        if (this.count) {
            $(this.count).text(this.total);
        }
        this._count = this.total;
    }

    loading() {
        return `<div class="nav-history-empty">${I18N.i("loading audit")}</div>`;
    }

    refresh() {
        $(this.id).html(this.loading());
        // Silent: a failing audit request must not raise an alert, or the
        // alert would refresh the rail again and loop forever.
        new AuditApi().list({}, {limit: RAIL_LIMIT, offset: 0}, (resp) => {
            this.records = Array.isArray(resp.items) ? resp.items.slice() : [];
            this.records.sort((a, b) => {
                let ta = Date.parse(a.date || "") || 0;
                let tb = Date.parse(b.date || "") || 0;
                return tb - ta;
            });
            let total = resp && resp.metadata ? Number(resp.metadata.total) : NaN;
            this.total = Number.isFinite(total) ? total : this.records.length;
            this.renderList();
        }, (err) => {
            let message = (err && (err.responseText || err.statusText)) ? (err.responseText || err.statusText) : I18N.i("failed to load audit");
            this.records = [];
            this.total = 0;
            this.updateCount();
            $(this.id).empty().append($("<div>").addClass("nav-history-empty").text(message));
        });
    }

    renderList() {
        $(this.id).empty().append(this.render({items: this.records}));
        this.updateCount();
    }

    updateCount() {
        if (!this.count) {
            return;
        }
        let total = this.total;
        if (this._count === total) {
            return;
        }
        let view = $(this.count);
        view.text(total);
        if (this._count !== undefined) {
            // Pulse the badge so a collapsed panel still shows activity.
            view.removeClass("is-updated");
            view.each(function () {
                void this.offsetWidth;
            });
            view.addClass("is-updated");
        }
        this._count = total;
    }

    // Compact rows are built with jQuery so audit text can never be parsed as
    // HTML. Audited writes prefer their action/target; legacy records fall
    // back to method + URL.
    render(data) {
        const view = $("<div>").addClass("nav-history-items");
        if (data.items.length === 0) {
            view.append($("<div>").addClass("nav-history-empty")
                .text(I18N.i("no audit records")));
            return view;
        }
        for (const item of data.items) {
            view.append(this.compactItem(item));
        }
        return view;
    }

    compactItem(record) {
        const method = String(record.method || "").toUpperCase();
        const result = String(record.result || "").trim();
        const status = record.status == null || record.status === "" ? "" : String(record.status);
        const failed = (Number(record.status) >= 400) || this.failed(result);
        const title = this.compactTitle(record, method, status, result);
        const item = $("<button>").attr("type", "button")
            .addClass("nav-history-item")
            .attr("title", title).attr("aria-label", title);
        item.append($("<span>").addClass("nav-history-dot")
            .addClass(failed ? "is-fail" : "is-ok"));
        const body = $("<span>").addClass("nav-history-body");
        const meta = $("<span>").addClass("nav-history-meta");
        meta.append($("<span>").addClass("nav-history-time").text(this.shortTime(record.date)));
        if (method) {
            meta.append($("<span>").addClass("nav-history-method " + this.methodClass(method)).text(method));
        }
        if (record.user) {
            meta.append($("<span>").addClass("nav-history-user").text(record.user));
        }
        if (status) {
            meta.append($("<span>").addClass("nav-history-status").text(status));
        }
        body.append(meta);
        body.append($("<span>").addClass("nav-history-text")
            .text(this.compactText(record, method)));
        item.append(body);
        item.on("click", () => this.showDetail(record, item[0]));
        return item;
    }

    compactText(record, method) {
        if (record.action) {
            return record.target ? `${record.action} ${record.target}` : String(record.action);
        }
        let url = String(record.url || "");
        return `${method} ${url}`.trim() || "-";
    }

    compactTitle(record, method, status, result) {
        let action = record.action ? `${record.action}${record.target ? " " + record.target : ""}` : "";
        let node = record.node || "localhost";
        return [
            record.date || "",
            [record.user, record.client].filter(Boolean).join(" · "),
            action,
            `${method} ${record.url || ""}`.trim(),
            `${I18N.i("node")}: ${node}`,
            status ? `${I18N.i("status")}: ${status}` : "",
            result || "-",
        ].filter(Boolean).join("\n");
    }

    shortTime(date) {
        const parsed = new Date(date);
        if (!isNaN(parsed.getTime())) {
            const pad = (n) => String(n).padStart(2, "0");
            if (parsed.toDateString() === new Date().toDateString()) {
                return `${pad(parsed.getHours())}:${pad(parsed.getMinutes())}:${pad(parsed.getSeconds())}`;
            }
            return `${pad(parsed.getMonth() + 1)}-${pad(parsed.getDate())}`;
        }
        const text = String(date || "");
        return text.slice(11, 19) || text.slice(0, 10);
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

    failed(result) {
        return /(error|fail|conflict|denied|forbidden|invalid|not found|refused|required|already exists)/i.test(result);
    }

    ensureDetailModal() {
        let modal = $("#auditDetailModal");
        if (modal.length > 0) {
            return modal;
        }
        modal = $(`
        <div id="auditDetailModal" class="modal fade" tabindex="-1" role="dialog"
             aria-labelledby="auditDetailTitle" aria-hidden="true">
          <div class="modal-dialog modal-dialog-centered" role="document">
            <div class="modal-content history-detail-modal">
              <div class="modal-header">
                <div class="page-head">
                  <span class="page-mark tone-sky"><i class="bi bi-shield-check" aria-hidden="true"></i></span>
                  <h2 class="modal-title h5" id="auditDetailTitle"></h2>
                </div>
                <button type="button" class="close" data-dismiss="modal">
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
                    <dt data-audit-label="user"></dt><dd data-audit-detail="user"></dd>
                  </div>
                  <div class="history-detail-fact">
                    <dt data-audit-label="action"></dt><dd data-audit-detail="action"></dd>
                  </div>
                  <div class="history-detail-fact">
                    <dt data-audit-label="node"></dt><dd data-audit-detail="node"></dd>
                  </div>
                  <div class="history-detail-fact">
                    <dt data-audit-label="client"></dt><dd data-audit-detail="client"></dd>
                  </div>
                  <div class="history-detail-fact">
                    <dt data-audit-label="date"></dt><dd data-audit-detail="date"></dd>
                  </div>
                  <div class="history-detail-fact">
                    <dt data-audit-label="method"></dt><dd data-audit-detail="method"></dd>
                  </div>
                  <div class="history-detail-fact">
                    <dt data-audit-label="target"></dt><dd data-audit-detail="target"></dd>
                  </div>
                  <div class="history-detail-fact">
                    <dt data-audit-label="status"></dt><dd data-audit-detail="status"></dd>
                  </div>
                  <div class="history-detail-fact">
                    <dt data-audit-label="url"></dt>
                    <dd class="history-detail-url" data-audit-detail="url"></dd>
                  </div>
                  <div class="history-detail-fact">
                    <dt data-audit-label="result"></dt>
                    <dd class="history-detail-result" data-audit-detail="result"></dd>
                  </div>
                </dl>
              </div>
              <div class="modal-footer">
                <button type="button" class="btn btn-outline-dark btn-sm" data-dismiss="modal"
                        data-audit-close></button>
              </div>
            </div>
          </div>
        </div>`);
        modal.find("#auditDetailTitle").text(I18N.i("audit detail"));
        modal.find("[data-audit-close]").text(I18N.i("close"));
        modal.find(".close").attr("aria-label", I18N.i("close"));
        for (const field of ["user", "action", "node", "client", "date", "method", "target", "status", "url", "result"]) {
            modal.find(`[data-audit-label="${field}"]`).text(I18N.i(field));
        }
        modal.on("hidden.bs.modal", () => {
            // Return focus to the row that opened the dialog when it still
            // exists; the navigation may have been rebuilt in the meantime.
            if (this.detailTrigger && document.body.contains(this.detailTrigger)) {
                this.detailTrigger.focus();
            }
            this.detailTrigger = null;
        });
        $("body").append(modal);
        return modal;
    }

    showDetail(record, trigger) {
        const method = String(record.method || "").toUpperCase();
        const result = String(record.result || "").trim();
        const status = record.status == null || record.status === "" ? "" : String(record.status);
        const failed = (Number(record.status) >= 400) || this.failed(result);
        const modal = this.ensureDetailModal();
        this.detailTrigger = trigger || null;
        modal.find("[data-audit-method]")
            .attr("class", "nav-history-method " + this.methodClass(method))
            .text(method || "-");
        modal.find("[data-audit-status]")
            .removeClass("is-ok is-fail")
            .addClass(failed ? "is-fail" : "is-ok")
            .text((failed ? I18N.i("failed") : I18N.i("success")) + (status ? " · " + status : ""));
        modal.find("[data-audit-detail=\"user\"]").text(record.user || "-");
        modal.find("[data-audit-detail=\"action\"]").text(record.action || "-");
        modal.find("[data-audit-detail=\"node\"]").text(record.node || "localhost");
        modal.find("[data-audit-detail=\"client\"]").text(record.client || "-");
        modal.find("[data-audit-detail=\"date\"]").text(record.date || "-");
        modal.find("[data-audit-detail=\"method\"]").text(method || "-");
        modal.find("[data-audit-detail=\"target\"]").text(record.target || "-");
        modal.find("[data-audit-detail=\"status\"]").text(status || "-");
        modal.find("[data-audit-detail=\"url\"]").text(record.url || "-");
        modal.find("[data-audit-detail=\"result\"]").text(result || "-");
        modal.modal("show");
    }
}
