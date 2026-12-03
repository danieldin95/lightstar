import {HistoryApi} from "../../api/historyapi.js";
import {I18N} from "../../lib/i18n.js";
import {Widget} from "../widget.js";


export class HistoryWid extends Widget {
    // {
    //   id: '#xx'.
    // }
    constructor(props) {
        super(props);
        this.filter = props.filter || null;
        this.search = "";
        this.pageSize = props.pageSize || 10;
        this.page = 1;
        this.items = [];
        this.pager = props.pager || null;
        this.count = props.count || null;
        this.onAppend = () => this.refresh();
        window.addEventListener("lightstar:History:append", this.onAppend);
        this.bind();
    }

    // The navigation is rebuilt on every route change, so the controls (and
    // the container itself) are new nodes; rebind them without creating a
    // second widget, which would duplicate the global append listener.
    bind() {
        $(this.id).off("history:refresh").on("history:refresh", () => this.refresh());
        if (this.pager) {
            $(this.pager.prev).off("click.history").on("click.history", () => this.prevPage());
            $(this.pager.next).off("click.history").on("click.history", () => this.nextPage());
        }
        // The navigation rebuilds the badge node on each route change; seed it
        // with the count we already have so it never flashes an empty "0".
        if (this.count) {
            $(this.count).text(this.items.length);
        }
        this._count = this.items.length;
    }

    loading() {
        return `<div class="nav-history-empty">Loading...</div>`;
    }

    refresh(data, func) {
        if (typeof data == 'function') {
            func = data;
            data = {};
        }
        $(this.id).html(this.loading());
        // Silent: a failing history request must not raise an alert, or the
        // alert would refresh the history again and loop forever.
        new HistoryApi({tasks: this.tasks, silent: true}).list(this, function (e) {
            let items = (e.resp && e.resp.items) ? e.resp.items : [];
            if (typeof e.data.filter === "function") {
                items = items.filter((v) => e.data.filter(v));
            }
            if (e.data.search) {
                let q = e.data.search.toLowerCase();
                items = items.filter((v) => {
                    let text = [
                        v.user,
                        v.date,
                        v.client,
                        v.result,
                        v.method,
                        v.url,
                    ].map((x) => (x || "").toString().toLowerCase()).join(" ");
                    return text.indexOf(q) >= 0;
                });
            }
            items = items.map((v) => {
                let item = {...v};
                let method = (item.method || "").toUpperCase();
                let result = (item.result || "").trim();
                if ((method === "POST" || method === "PUT" || method === "DELETE") &&
                    (result === "" || result === "-")) {
                    item.result = "success";
                }
                return item;
            });
            items = items.slice().sort((a, b) => {
                let ta = Date.parse(a.date || "") || 0;
                let tb = Date.parse(b.date || "") || 0;
                return tb - ta;
            });
            e.data.items = items;
            e.data.page = 1;
            e.data.renderPage();
            if (func) {
                func({data, resp: {...e.resp, items}});
            }
        }, (err) => {
            let message = (err && err.statusText) ? err.statusText : "request failed";
            this.items = [];
            this.page = 1;
            this.updatePager();
            if (this.count) {
                $(this.count).text("0");
                this._count = 0;
            }
            $(this.id).empty().append($("<div>").addClass("nav-history-empty").text(message));
        });
    }

    setSearch(q) {
        this.search = (q || "").trim();
        this.page = 1;
        this.refresh();
    }

    totalPages() {
        return Math.max(1, Math.ceil(this.items.length / this.pageSize));
    }

    pageItems() {
        let start = (this.page - 1) * this.pageSize;
        return this.items.slice(start, start + this.pageSize);
    }

    renderPage() {
        let pageTotal = this.totalPages();
        if (this.page > pageTotal) {
            this.page = pageTotal;
        }
        let data = {items: this.pageItems()};
        $(this.id).empty().append(this.render(data));
        this.updatePager();
        this.updateCount();
    }

    updatePager() {
        if (!this.pager) {
            return;
        }
        let pageTotal = this.totalPages();
        $(this.pager.info).text(`${this.page}/${pageTotal}`);
        $(this.pager.prev).prop("disabled", this.page <= 1);
        $(this.pager.next).prop("disabled", this.page >= pageTotal);
    }

    updateCount() {
        if (!this.count) {
            return;
        }
        let total = this.items.length;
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

    prevPage() {
        if (this.page > 1) {
            this.page -= 1;
            this.renderPage();
        }
    }

    nextPage() {
        if (this.page < this.totalPages()) {
            this.page += 1;
            this.renderPage();
        }
    }

    toCSVValue(v) {
        let s = v == null ? "" : String(v);
        return `"${s.replace(/"/g, '""')}"`;
    }

    downloadCSV() {
        new HistoryApi({tasks: this.tasks, silent: true}).list(this, (e) => {
            let items = (e.resp && e.resp.items) ? e.resp.items.slice() : [];
            if (typeof this.filter === "function") {
                items = items.filter((v) => this.filter(v));
            }
            items.sort((a, b) => {
                let ta = Date.parse(a.date || "") || 0;
                let tb = Date.parse(b.date || "") || 0;
                return tb - ta;
            });
            let header = ["User", "Date", "Client", "Message", "URL"];
            let lines = [header.map((v) => this.toCSVValue(v)).join(",")];
            items.forEach((v) => {
                let urlDisplay = `${v.method || ""} ${v.url || ""}`.trim() || "-";
                let row = [
                    v.user || "",
                    v.date || "",
                    v.client || "",
                    v.result || "-",
                    urlDisplay,
                ];
                lines.push(row.map((x) => this.toCSVValue(x)).join(","));
            });
            let csv = "\uFEFF" + lines.join("\n");
            let blob = new Blob([csv], {type: "text/csv;charset=utf-8;"});
            let ts = new Date().toISOString().replace(/[:.]/g, "-");
            let filename = `History-${ts}.csv`;
            let a = document.createElement("a");
            a.href = URL.createObjectURL(blob);
            a.download = filename;
            document.body.appendChild(a);
            a.click();
            document.body.removeChild(a);
            URL.revokeObjectURL(a.href);
        });
    }

    // History list for the navigation rail. Items are built with jQuery so
    // history text (which can echo a request URL) is never parsed as HTML.
    render(data) {
        const view = $("<div>").addClass("nav-history-items");
        if (data.items.length === 0) {
            view.append($("<div>").addClass("nav-history-empty")
                .text(I18N.i("no data to display")));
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
        const title = this.compactTitle(record, method, result);
        const item = $("<button>").attr("type", "button")
            .addClass("nav-history-item")
            .attr("title", title).attr("aria-label", title);
        item.append($("<span>").addClass("nav-history-dot")
            .addClass(this.failed(result) ? "is-fail" : "is-ok"));
        const body = $("<span>").addClass("nav-history-body");
        const meta = $("<span>").addClass("nav-history-meta");
        meta.append($("<span>").addClass("nav-history-time").text(this.shortTime(record.date)));
        if (method) {
            meta.append($("<span>").addClass("nav-history-method " + this.methodClass(method)).text(method));
        }
        body.append(meta);
        body.append($("<span>").addClass("nav-history-text")
            .text(this.compactText(record, result)));
        item.append(body);
        item.on("click", () => this.showDetail(record, item[0]));
        return item;
    }

    ensureDetailModal() {
        let modal = $("#historyDetailModal");
        if (modal.length > 0) {
            return modal;
        }
        modal = $(`
        <div id="historyDetailModal" class="modal fade" tabindex="-1" role="dialog"
             aria-labelledby="historyDetailTitle" aria-hidden="true">
          <div class="modal-dialog modal-dialog-centered" role="document">
            <div class="modal-content history-detail-modal">
              <div class="modal-header">
                <div class="page-head">
                  <span class="page-mark tone-sky"><i class="bi bi-clock-history" aria-hidden="true"></i></span>
                  <h2 class="modal-title h5" id="historyDetailTitle" data-detail-title></h2>
                </div>
                <button type="button" class="close" data-dismiss="modal">
                  <span aria-hidden="true">&times;</span>
                </button>
              </div>
              <div class="modal-body">
                <div class="history-detail-head">
                  <span class="nav-history-method" data-detail-method></span>
                  <span class="history-detail-status" data-detail-status></span>
                </div>
                <dl class="history-detail-facts">
                  <div class="history-detail-fact">
                    <dt data-detail-label="user"></dt><dd data-detail-user></dd>
                  </div>
                  <div class="history-detail-fact">
                    <dt data-detail-label="client"></dt><dd data-detail-client></dd>
                  </div>
                  <div class="history-detail-fact">
                    <dt data-detail-label="date"></dt><dd data-detail-date></dd>
                  </div>
                  <div class="history-detail-fact">
                    <dt data-detail-label="method"></dt><dd data-detail-method-text></dd>
                  </div>
                  <div class="history-detail-fact">
                    <dt data-detail-label="url"></dt>
                    <dd class="history-detail-url" data-detail-url></dd>
                  </div>
                  <div class="history-detail-fact">
                    <dt data-detail-label="result"></dt>
                    <dd class="history-detail-result" data-detail-result></dd>
                  </div>
                </dl>
              </div>
              <div class="modal-footer">
                <button type="button" class="btn btn-outline-dark btn-sm" data-dismiss="modal"
                        data-detail-close></button>
              </div>
            </div>
          </div>
        </div>`);
        modal.find("[data-detail-title]").text(I18N.i("operation detail"));
        modal.find("[data-detail-close]").text(I18N.i("close"));
        modal.find(".close").attr("aria-label", I18N.i("close"));
        for (const field of ["user", "client", "date", "method", "url", "result"]) {
            modal.find(`[data-detail-label="${field}"]`).text(I18N.i(field));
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
        const failed = this.failed(result);
        const modal = this.ensureDetailModal();
        this.detailTrigger = trigger || null;
        modal.find("[data-detail-method]")
            .attr("class", "nav-history-method " + this.methodClass(method))
            .text(method || "-");
        modal.find("[data-detail-method-text]").text(method || "-");
        modal.find("[data-detail-status]")
            .removeClass("is-ok is-fail")
            .addClass(failed ? "is-fail" : "is-ok")
            .text(failed ? I18N.i("failed") : I18N.i("success"));
        modal.find("[data-detail-user]").text(record.user || "-");
        modal.find("[data-detail-client]").text(record.client || "-");
        modal.find("[data-detail-date]").text(record.date || "-");
        modal.find("[data-detail-url]").text(record.url || "-");
        modal.find("[data-detail-result]").text(result || "-");
        modal.modal("show");
    }

    compactText(record, result) {
        // A plain "success" says nothing; show the endpoint instead.
        if (result && !/^(success|ok|-)$/i.test(result)) {
            return result;
        }
        return this.shortURL(record.url);
    }

    shortURL(url) {
        const path = String(url || "")
            .replace(/^https?:\/\/[^/]+/i, "")
            .replace(/^\/api\//, "");
        return path || "-";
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

    compactTitle(record, method, result) {
        return [
            record.date || "",
            [record.user, record.client].filter(Boolean).join(" · "),
            `${method} ${record.url || ""}`.trim(),
            result || "-",
        ].filter(Boolean).join("\n");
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
}
