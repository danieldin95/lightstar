import {Container} from "./container.js";
import {ClusterApi} from "../api/clusterapi.js";
import {Alert} from "../lib/alert.js";
import {I18N} from "../lib/i18n.js";
import {formatClock} from "../lib/time.js";
import {hideModal} from "../lib/modal.js";

// Semantic colours reused from the node dashboard (.st-* in main.css). Cluster
// states map onto the closest status class so every PolarStar table scans the
// same way as the node lists.
const STATE_CLASS = {
    running: "st-running",
    active: "st-active",
    shutoff: "st-shutdown",
    shutdown: "st-shutdown",
    inactive: "st-inactive",
    paused: "st-paused",
    blocked: "st-blocked",
    "pm-suspended": "st-pm-suspended",
    crashed: "st-crashed",
    "no-state": "st-no-state",
    building: "st-building",
    degraded: "st-degraded",
    inaccessible: "st-inaccessible",
};

export function stateClass(state) {
    const value = String(state || "").toLowerCase();
    return STATE_CLASS[value] || "st-unknown";
}

// Unknown future states stay readable: fall back to the raw state text when
// the message catalog has no label for it.
export function stateLabel(state) {
    const value = String(state || "").toLowerCase();
    if (!value) {
        return "—";
    }
    const label = I18N.i(value);
    return label === value ? value : label;
}

// Shared skeleton of the three PolarStar management pages: a dense card with a
// filterable table, the partial-data banner, the read-error state and the
// confirmation dialog for destructive operations. It lives with the guests
// page because the standalone shell only loads these three page modules.
export class PolarStarPage extends Container {
    // {
    //    parent: "#container",
    //    title: "guests",
    //    description: "cluster guests description",
    //    icon: "bi-window",
    //    tone: "tone-sky",
    //    filter: "filter cluster guests",
    //    loading: "loading cluster guests",
    //    empty: "no cluster guests",
    //    failed: "failed to load cluster guests",
    //    count: "cluster guests count",
    // }
    constructor(props) {
        super(props);
        this.current = "#index";
        this.api = new ClusterApi({silent: true});
        this.items = [];
        this.meta = {};
        this.errors = [];
        this.updatedAt = "";
        this.stale = false;
        this.loaded = false;
        // Any in-flight refresh older than this sequence number is discarded.
        this.seq = 0;
        // Tab switches destroy the page; late callbacks must not touch the
        // DOM of the page that replaced it.
        this.alive = true;
    }

    loading() {
        this.title(I18N.i(this.props.title));

        $(this.id("#refresh")).off("click").on("click", () => this.refresh());
        $(this.id("#filter")).off("input").on("input", (e) => {
            this.filter($(e.currentTarget).val() || "");
        });
        // Row buttons are delegated: refresh only replaces tbody content.
        $(this.id("#table-body"))
            .off("click.polarstar", "[data-action]")
            .on("click.polarstar", "[data-action]", (e) => {
                e.preventDefault();
                this.onAction($(e.currentTarget));
            });

        this.refresh();
    }

    destroy() {
        this.alive = false;
        this.seq = 0;
    }

    refresh() {
        const seq = ++this.seq;
        this.loaded = false;
        this.items = [];
        this.meta = {};
        this.errors = [];
        this.updatedAt = "";
        this.stale = false;
        $(this.id("#banner")).addClass("d-none").empty();
        $(this.id("#summary")).text("");
        $(this.id("#updated")).text("").removeAttr("title");
        $(this.id("#table-body")).html(
            `<tr><td colspan="${this.columnCount()}" class="text-center text-muted">${I18N.i(this.props.loading)}</td></tr>`);

        this.fetch((resp) => {
            if (!this.alive || seq !== this.seq) {
                return;
            }
            resp = resp || {};
            this.meta = resp.metadata || {};
            this.errors = Array.isArray(resp.errors) ? resp.errors : [];
            this.stale = this.meta.stale === true;
            this.updatedAt = this.meta.generatedAt ? String(this.meta.generatedAt) : "";
            this.items = this.normalize(resp);
            this.loaded = true;
            this.renderRows(this.items);
            this.renderBanner();
            this.renderUpdated();
            this.renderSummary(this.items);
            // Keep the active name/node filter applied across refreshes.
            this.filter($(this.id("#filter")).val() || "");
        }, (err) => {
            if (!this.alive || seq !== this.seq) {
                return;
            }
            this.items = [];
            this.loaded = false;
            this.renderReadError(err);
            this.renderSummary(this.items);
        });
    }

    // fetch(done, fail) is implemented by each page: instances, networks or
    // datastores, all aggregated across the registered nodes.
    fetch(done, fail) {
        throw new Error("PolarStarPage.fetch() is not implemented");
    }

    headers() {
        return "";
    }

    columnCount() {
        return 1;
    }

    normalize(resp) {
        return (resp && Array.isArray(resp.items)) ? resp.items : [];
    }

    renderRows(items) {
    }

    onAction(button) {
    }

    reason(err) {
        return ClusterApi.reason(err || {});
    }

    // Runs one mutating request. Both outcomes refresh: the node may have
    // applied part of a failed operation, so the table must show its real
    // state; the failure message itself is the API error.message.
    perform(request) {
        request(() => {
            if (!this.alive) {
                return;
            }
            Alert.success(this.api.tasks, I18N.i("action completed"));
            this.refresh();
        }, (err) => {
            if (!this.alive) {
                return;
            }
            Alert.danger(this.api.tasks, this.reason(err));
            this.refresh();
        });
    }

    // Destructive actions ask first; the dialog follows the node dashboard's
    // confirmation style.
    confirm(options, onConfirm) {
        options = options || {};
        const modal = $(this.id("#confirm-modal"));
        modal.html(this.compile(`
        <div class="modal-dialog modal-dialog-centered" role="document">
            <div class="modal-content">
                <div class="modal-header">
                    <h5 class="modal-title text-danger">{{title | i}}</h5>
                    <button type="button" class="close" data-dismiss="modal"
                            aria-label="{{'cancel' | i}}"><span aria-hidden="true">&times;</span></button>
                </div>
                <div class="modal-body">
                    <p class="text-center font-weight-normal">
                        <span>{{prompt | i}}</span>
                        <span class="font-weight-bold">{{name}}</span>?
                    </p>
                    {{if hint}}<p class="text-center text-muted small mb-0">{{hint | i}}</p>{{/if}}
                </div>
                <div class="modal-footer">
                    <button name="cancel-btn" type="button" class="btn btn-outline-dark btn-sm">
                        {{'cancel' | i}}
                    </button>
                    <button name="finish-btn" type="button" class="btn btn-danger btn-sm">
                        {{'confirm' | i}}
                    </button>
                </div>
            </div>
        </div>`, options));
        // Bootstrap 4 ignores hide() while the dialog is still opening, and a
        // fast cancel click must not leave the dialog open.
        modal.find("[name=cancel-btn]").off("click").on("click", () => hideModal(modal));
        modal.find("[name=finish-btn]").off("click").on("click", () => {
            hideModal(modal);
            if (this.alive && typeof onConfirm === "function") {
                onConfirm();
            }
        });
        this.openModal(modal);
    }

    // show() is ignored while another transition is running; queue the open
    // behind a pending close so a second destructive action still gets a dialog.
    openModal(modal) {
        const instance = modal.data("bs.modal");
        if (instance && instance._isTransitioning) {
            if (!instance._isShown) {
                modal.one("hidden.bs.modal.polarstar", () => modal.modal("show"));
            }
            return;
        }
        modal.modal("show");
    }

    renderSummary(items) {
        const el = $(this.id("#summary"));
        if (!this.loaded) {
            el.text("");
            return;
        }
        el.text(I18N.i(this.props.count).replace("{count}", String(items.length)));
    }

    renderBanner() {
        const banner = $(this.id("#banner"));
        if (this.meta.partial !== true && this.errors.length === 0) {
            banner.addClass("d-none").empty();
            return;
        }
        const errors = this.errors.map((item) => {
            item = item || {};
            return {
                node: item.node ? String(item.node) : "",
                code: item.code ? String(item.code) : "",
                message: item.message ? String(item.message) : "",
            };
        });
        banner.removeClass("d-none").html(this.compile(`
            <div class="alert alert-warning" role="status">
                <div>
                    <i class="bi bi-exclamation-triangle" aria-hidden="true"></i>
                    <b>{{'partial cluster' | i}}</b>
                    <span>{{'partial cluster hint' | i}}</span>
                </div>
                <div class="mt-1">
                    {{each items v}}
                    <span class="badge badge-warning m-1" title="{{v.message}}">{{v.node}} · {{v.code}}</span>
                    {{/each}}
                </div>
            </div>`, {items: errors}));
    }

    renderUpdated() {
        const el = $(this.id("#updated"));
        if (!this.updatedAt) {
            el.text("").removeAttr("title");
            return;
        }
        let text = `${I18N.i("updated")} ${formatClock(this.updatedAt)}`;
        if (this.stale) {
            text += ` · ${I18N.i("stale cluster data")}`;
        }
        el.text(text).attr("title", this.updatedAt);
    }

    renderReadError(err) {
        err = err || {};
        const detail = this.reason(err);
        // Stale sessions fail every request at once; Alert fires one toast.
        if (Alert.isAuthFailure(`${err.status || ""} ${err.statusText || ""} ${detail}`)) {
            Alert.danger("tasks", detail);
        }
        const cell = $("<td>").attr("colspan", this.columnCount()).addClass("text-center");
        cell.append(
            $("<span>").addClass("text-danger")
                .append($("<i>").addClass("bi bi-exclamation-triangle").attr("aria-hidden", "true"))
                .append(document.createTextNode(` ${I18N.i(this.props.failed)}`))
        );
        if (detail) {
            cell.append($("<code>").text(detail));
        }
        $(this.id("#table-body")).empty().append($("<tr>").append(cell));
    }

    filter(value) {
        const needle = String(value || "").trim().toLowerCase();
        let visible = 0;
        $(this.id("#table-body")).find("tr.js-row").each((i, el) => {
            const hay = String($(el).attr("data-search") || "").toLowerCase();
            const show = !needle || hay.indexOf(needle) >= 0;
            $(el).toggleClass("d-none", !show);
            if (show) {
                visible++;
            }
        });
        $(this.id("#empty-row")).toggleClass("d-none", !!needle);
        $(this.id("#filter-empty")).toggleClass("d-none", !(needle && visible === 0));
    }

    template() {
        return this.compile(`
        <div id="index" class="polarstar-page">
        <div id="page-card" class="card shadow">
            <div class="card-header">
                <button class="btn btn-link btn-block btn-sm page-head" type="button">
                    <span class="page-mark {{tone}}"><i class="bi {{icon}}" aria-hidden="true"></i></span>
                    <span class="page-head-text">
                        <span class="page-head-title">{{title | i}}</span>
                        <span class="page-head-desc">{{description | i}}</span>
                    </span>
                </button>
            </div>
            <div class="card-body">
                <div id="banner" class="d-none"></div>
                <div class="row card-body-hdl">
                    <div class="col-auto mr-auto">
                        <span id="summary" class="text-muted">—</span>
                    </div>
                    <div class="col-auto list-toolbar-right">
                        <span id="updated" class="text-muted mr-2"></span>
                        <div class="list-filter">
                            <i class="bi bi-search" aria-hidden="true"></i>
                            <input id="filter" type="search" class="form-control form-control-sm"
                                   autocomplete="off" placeholder="{{filter | i}}"
                                   aria-label="{{filter | i}}">
                        </div>
                        <button id="refresh" type="button" class="btn btn-outline-dark btn-sm">
                            <i class="bi bi-arrow-clockwise" aria-hidden="true"></i>{{'refresh' | i}}
                        </button>
                    </div>
                </div>
                <div class="card-body-tbl">
                    <table class="table table-striped">
                        <thead>
                        <tr>${this.headers()}</tr>
                        </thead>
                        <tbody id="table-body">
                        <tr><td colspan="${this.columnCount()}" class="text-center text-muted">{{loading | i}}</td></tr>
                        </tbody>
                    </table>
                </div>
            </div>
        </div>
        <div id="confirm-modal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true"></div>
        </div>`, {
            title: this.props.title,
            description: this.props.description,
            icon: this.props.icon,
            tone: this.props.tone,
            filter: this.props.filter,
            loading: this.props.loading,
        });
    }
}

export class Guests extends PolarStarPage {
    // {
    //    parent: "#container",
    // }
    constructor(props) {
        super(Object.assign({
            parent: "#container",
            title: "guests",
            description: "cluster guests description",
            icon: "bi-window",
            tone: "tone-sky",
            filter: "filter cluster guests",
            loading: "loading cluster guests",
            empty: "no cluster guests",
            failed: "failed to load cluster guests",
            count: "cluster guests count",
        }, props || {}));
        this.render();
        this.loading();
    }

    headers() {
        return `
                            <th>{{'node' | i}}</th>
                            <th>{{'name' | i}}</th>
                            <th>{{'state' | i}}</th>
                            <th>{{'vcpu' | i}}</th>
                            <th>{{'memory' | i}}</th>
                            <th>{{'owner' | i}}</th>
                            <th>{{'actions' | i}}</th>`;
    }

    columnCount() {
        return 7;
    }

    fetch(done, fail) {
        this.api.instances(done, fail);
    }

    normalize(resp) {
        const items = (resp && Array.isArray(resp.items)) ? resp.items : [];
        return items.map((item) => {
            item = item || {};
            const node = item.node ? String(item.node) : "";
            const name = item.name ? String(item.name) : "";
            const state = item.state ? String(item.state).toLowerCase() : "unknown";
            const owner = item.owner ? String(item.owner) : "";
            const title = item.title ? String(item.title) : "";
            return {
                node,
                local: node === "localhost",
                uuid: item.uuid ? String(item.uuid) : "",
                name,
                state,
                stateClass: stateClass(state),
                stateLabel: stateLabel(state),
                vcpu: Number(item.maxCpu) || 0,
                memory: Number(item.maxMem) || 0,
                owner: owner || "—",
                title,
                canStart: state === "shutoff",
                canShutdown: state === "running",
                canReset: state === "running",
                canDestroy: state === "running" || state === "paused",
                canDelete: state === "shutoff",
                search: [node, name, owner, title, state].join(" ").toLowerCase(),
            };
        });
    }

    renderRows(items) {
        $(this.id("#table-body")).html(this.compile(`
            {{if (items.length === 0)}}
            <tr id="empty-row"><td colspan="7" class="text-center text-muted">
                <i class="bi bi-window" aria-hidden="true"></i>
                {{'no cluster guests' | i}}
            </td></tr>
            {{/if}}
            {{each items v}}
            <tr class="js-row" data-search="{{v.search}}" data-uuid="{{v.uuid}}"
                data-node="{{v.node}}" data-name="{{v.name}}" data-state="{{v.state}}">
                <td class="cell-zone-name text-nowrap">
                    <span class="zone-name">{{v.node}}</span>
                    {{if v.local}}<span class="zone-role-badge is-local">{{'local' | i}}</span>{{/if}}
                </td>
                <td title="{{v.title}}">{{v.name}}</td>
                <td><span class="{{v.stateClass}}" data-state="{{v.state}}">{{v.stateLabel}}</span></td>
                <td class="cell-num">{{v.vcpu}}</td>
                <td class="text-nowrap">{{if v.memory}}{{v.memory | prettyKiB}}{{else}}—{{/if}}</td>
                <td>{{v.owner}}</td>
                <td class="text-nowrap">
                    <button type="button" class="btn btn-outline-dark btn-sm" data-action="start"
                            {{if !v.canStart}}disabled{{/if}}>{{'start' | i}}</button>
                    <button type="button" class="btn btn-outline-dark btn-sm" data-action="shutdown"
                            {{if !v.canShutdown}}disabled{{/if}}>{{'shutdown guest' | i}}</button>
                    <button type="button" class="btn btn-outline-dark btn-sm" data-action="reset"
                            {{if !v.canReset}}disabled{{/if}}>{{'reset' | i}}</button>
                    <button type="button" class="btn btn-outline-danger btn-sm" data-action="destroy"
                            {{if !v.canDestroy}}disabled{{/if}}>{{'force off' | i}}</button>
                    <button type="button" class="btn btn-outline-danger btn-sm" data-action="delete"
                            {{if !v.canDelete}}disabled{{/if}}>{{'delete' | i}}</button>
                </td>
            </tr>
            {{/each}}
            <tr id="filter-empty" class="d-none">
                <td colspan="7" class="text-center text-muted">{{'no matching entries' | i}}</td>
            </tr>`, {items: items}));
    }

    onAction(button) {
        const row = button.closest("tr");
        const item = {
            node: String(row.attr("data-node") || ""),
            uuid: String(row.attr("data-uuid") || ""),
            name: String(row.attr("data-name") || ""),
        };
        const action = String(button.attr("data-action") || "");
        switch (action) {
        case "start":
        case "shutdown":
        case "reset":
            button.prop("disabled", true);
            this.perform((done, fail) => this.api.instanceAction(item.uuid, item.node, action, done, fail));
            break;
        case "destroy":
            this.confirm({
                title: "confirm force off",
                prompt: "are you sure you want to force off",
                name: item.name,
                hint: "force off guest warning",
            }, () => this.perform((done, fail) =>
                this.api.instanceAction(item.uuid, item.node, "destroy", done, fail)));
            break;
        case "delete":
            this.confirm({
                title: "confirm delete guest",
                prompt: "are you sure you want to delete",
                name: item.name,
                hint: "delete guest warning",
            }, () => this.perform((done, fail) =>
                this.api.deleteInstance(item.uuid, item.node, done, fail)));
            break;
        }
    }
}
