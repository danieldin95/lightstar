import {architectureLabel} from "../lib/architecture.js";
import {Container} from "./container.js";
import {ClusterApi} from "../api/clusterapi.js";
import {Alert} from "../lib/alert.js";
import {I18N} from "../lib/i18n.js";
import {Permission} from "../lib/permission.js";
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
        // A cluster writer gets the create buttons, the batch bar and the row
        // action menus; a read-only session (guest password login or a
        // cluster:r token) renders the same data views without any write
        // entry. The server enforces the same rule.
        this.writer = Permission.canWriteCluster();
        this.current = "#index";
        this.api = new ClusterApi({silent: true});
        this.items = [];
        this.page = 1;
        this.pageSize = 10;
        this.needle = "";
        this.meta = {};
        this.errors = [];
        this.updatedAt = "";
        this.stale = false;
        this.loaded = false;
        // Any in-flight refresh older than this sequence number is discarded.
        this.seq = 0;
        // Catalog loads belong to a dialog instance, not to the table refresh.
        this.nodeSeq = 0;
        this.templateSeq = 0;
        this.createTemplates = {};
        // Tab switches destroy the page; late callbacks must not touch the
        // DOM of the page that replaced it.
        this.alive = true;
        // Only rows of the current page are selectable: every re-render clears
        // the selection so a bulk action never reaches a row the operator can
        // no longer see.
        this.selection = new Map();
        this.batchBusy = false;
    }

    loading() {
        this.title(I18N.i(this.props.title));

        $(this.id("#refresh")).off("click").on("click", () => this.refresh());
        $(this.id("#filter")).off("input").on("input", (e) => {
            this.filter($(e.currentTarget).val() || "");
        });
        $(this.id("#page-prev")).off("click").on("click", () => this.gotoPage(this.page - 1));
        $(this.id("#page-next")).off("click").on("click", () => this.gotoPage(this.page + 1));
        $(this.id("#page-size")).off("change").on("change", (e) => {
            const size = parseInt($(e.currentTarget).val(), 10);
            this.pageSize = Number.isFinite(size) && size > 0 ? size : 10;
            this.page = 1;
            this.renderPage();
        });
        // Row buttons are delegated: refresh only replaces tbody content.
        $(this.id("#table-body"))
            .off("click.polarstar", "[data-action]")
            .on("click.polarstar", "[data-action]", (e) => {
                e.preventDefault();
                this.onAction($(e.currentTarget));
            });

        // Row selection and the batch bar share one delegated binding so a
        // table re-render never stacks duplicate listeners.
        $(this.id("#table-body"))
            .off("change.polarstar", ".js-select")
            .on("change.polarstar", ".js-select", (e) => {
                this.toggleSelection($(e.currentTarget));
            });
        $(this.id("#on-all")).off("change.polarstar").on("change.polarstar", (e) => {
            this.selectPage($(e.currentTarget).prop("checked"));
        });
        $(this.id("#batch-bar"))
            .off("click.polarstar", "[data-batch-action]")
            .on("click.polarstar", "[data-batch-action]", (e) => {
                e.preventDefault();
                this.startBatch(String($(e.currentTarget).attr("data-batch-action") || ""));
            });
        $(this.id("#batch-clear")).off("click.polarstar").on("click.polarstar", () => this.clearSelection());
        this.bindOwnerModal();

        this.refresh();
    }

    destroy() {
        this.alive = false;
        this.seq = 0;
    }

    // ---- guest owner -----------------------------------------------------

    // The owner dialog is shared by the guest table and the guest detail page.
    // Ownership lives in the node's instances.json metadata, not in libvirt.
    ownerModal() {
        return `
        <div id="owner-modal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true">
            <div class="modal-dialog modal-dialog-centered" role="document">
                <div class="modal-content">
                    <div class="modal-header">
                        <h5 class="modal-title">{{'set owner' | i}}</h5>
                        <button type="button" class="close" data-dismiss="modal"
                                aria-label="{{'cancel' | i}}"><span aria-hidden="true">&times;</span></button>
                    </div>
                    <div class="modal-body">
                        <p class="mb-2">
                            <span class="font-weight-bold" id="owner-guest-name"></span>
                            <span class="text-muted small" id="owner-guest-node"></span>
                        </p>
                        <div class="form-group mb-0">
                            <label for="owner-input">{{'owner' | i}}</label>
                            <input id="owner-input" type="text" class="form-control form-control-sm"
                                   autocomplete="off" list="owner-users" placeholder="{{'owner' | i}}">
                            <datalist id="owner-users"></datalist>
                            <small class="form-text text-muted">{{'owner hint' | i}}</small>
                        </div>
                    </div>
                    <div class="modal-footer">
                        <button type="button" class="btn btn-outline-dark btn-sm"
                                data-dismiss="modal">{{'cancel' | i}}</button>
                        <button id="owner-save" type="button" class="btn btn-outline-info btn-sm">
                            {{'save' | i}}
                        </button>
                    </div>
                </div>
            </div>
        </div>`;
    }

    bindOwnerModal() {
        $(this.id("#owner-save")).off("click.polarstar").on("click.polarstar", () => this.submitOwner());
        $(this.id("#owner-input")).off("keydown.polarstar").on("keydown.polarstar", (e) => {
            if (e.key === "Enter") {
                e.preventDefault();
                this.submitOwner();
            }
        });
    }

    // Owner values are PolarStar usernames, not node accounts. The manager user
    // list is admin-only and the owner dialog is writer-only, so this call is
    // never made for a read-only guest session.
    loadOwnerUsers() {
        if (this.ownerUsers) {
            return;
        }
        this.ownerUsers = true;
        $.ajax({url: "/api/user", dataType: "json", cache: false}).done((resp) => {
            const list = $(this.id("#owner-users")).empty();
            for (const item of (resp && Array.isArray(resp.items) ? resp.items : [])) {
                if (item && item.name) {
                    list.append(new Option(String(item.name), String(item.name)));
                }
            }
        }).fail(() => {
            this.ownerUsers = false;
        });
    }

    openOwnerModal(target, done) {
        this.ownerTarget = target;
        this.ownerDone = done;
        const modal = $(this.id("#owner-modal"));
        $(this.id("#owner-guest-name")).text(target.name || target.uuid || "");
        $(this.id("#owner-guest-node")).text(target.node ? ` · ${target.node}` : "");
        $(this.id("#owner-input")).val(target.owner && target.owner !== "—" ? target.owner : "");
        this.loadOwnerUsers();
        $(this.id("#owner-save")).prop("disabled", false);
        modal.modal("show");
    }

    submitOwner() {
        const target = this.ownerTarget;
        if (!target || !target.node || !target.uuid) {
            return;
        }
        const owner = String($(this.id("#owner-input")).val() || "").trim();
        $(this.id("#owner-save")).prop("disabled", true);
        this.api.setInstanceOwner(target.uuid, target.node, owner, () => {
            $(this.id("#owner-modal")).modal("hide");
            Alert.success(this.api.tasks, I18N.i("owner updated"));
            if (typeof this.ownerDone === "function") {
                this.ownerDone();
            } else {
                this.refresh();
            }
        }, (err) => {
            $(this.id("#owner-save")).prop("disabled", false);
            Alert.danger(this.api.tasks, ClusterApi.reason(err));
        });
    }

    refresh() {
        const seq = ++this.seq;
        this.loaded = false;
        this.items = [];
        this.hidePager();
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
            this.needle = String($(this.id("#filter")).val() || "").trim().toLowerCase();
            this.renderPage();
            this.renderBanner();
            this.renderUpdated();
            this.renderSummary(this.items);
        }, (err) => {
            if (!this.alive || seq !== this.seq) {
                return;
            }
            this.items = [];
            this.loaded = false;
            this.hidePager();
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
            document.dispatchEvent(new Event("polarstar:stats"));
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

    // ---- create-dialog support -------------------------------------------
    // The management pages may add a button to the toolbar and a modal of their
    // own; both are optional extension points of the shared card layout.
    toolbar() {
        return "";
    }

    modals() {
        return "";
    }

    formModal(suffix) {
        return $(this.id(suffix));
    }

    openForm(suffix) {
        const modal = this.formModal(suffix);
        // A previous request could have left the buttons disabled.
        this.setFormBusy(suffix, false);
        this.openModal(modal);
        return modal;
    }

    closeForm(suffix) {
        hideModal(this.formModal(suffix));
    }

    // A create request disables its submit and cancel buttons until the
    // manager answers, so a slow node cannot be asked for the same resource
    // twice.
    setFormBusy(suffix, busy) {
        const modal = this.formModal(suffix);
        modal.find("[name=finish-btn], [name=cancel-btn]").prop("disabled", !!busy);
        modal.attr("data-busy", busy ? "true" : "false");
    }

    isFormBusy(suffix) {
        return this.formModal(suffix).attr("data-busy") === "true";
    }

    // Bootstrap ignores hide() while the opening transition is still running,
    // so every dismiss control of a form dialog goes through hideModal.
    bindFormDismiss(modal) {
        modal.find('[data-dismiss="modal"]').off("click.polarstar").on("click.polarstar", () => {
            hideModal(modal);
        });
    }

    // Fills a select with the registered nodes that report ready.
    loadReadyNodes(select, done) {
        const seq = ++this.nodeSeq;
        select.prop("disabled", true).empty()
            .append(new Option(I18N.i("loading nodes"), ""));
        this.api.nodes((resp) => {
            if (!this.alive || seq !== this.nodeSeq) {
                return;
            }
            const names = ((resp && Array.isArray(resp.items)) ? resp.items : [])
                .filter((node) => node && node.status && node.status.state === "ready")
                .map((node) => node.name ? String(node.name) : "")
                .filter((name) => name !== "");
            select.empty();
            if (names.length === 0) {
                select.append(new Option(I18N.i("no ready nodes"), ""));
                select.prop("disabled", true);
            } else {
                for (const name of names) {
                    select.append(new Option(name, name));
                }
                select.prop("disabled", false);
            }
            if (typeof done === "function") {
                done(names);
            }
        }, (err) => {
            if (!this.alive || seq !== this.nodeSeq) {
                return;
            }
            select.empty().append(new Option(I18N.i("failed to load nodes"), ""));
            select.prop("disabled", true);
            this.alertFailure(err);
        });
    }

    alertFailure(err) {
        Alert.danger(this.api.tasks, this.reason(err));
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

    // filter resets to the first page and repaints the visible page slice.
    filter(value) {
        this.needle = String(value || "").trim().toLowerCase();
        this.page = 1;
        this.renderPage();
    }

    gotoPage(page) {
        const pages = this.pageCount();
        const target = Math.max(1, Math.min(pages, Number(page) || 1));
        if (target === this.page) {
            return;
        }
        this.page = target;
        this.renderPage();
    }

    pageCount() {
        return Math.max(1, Math.ceil(this.filteredItems().length / this.pageSize));
    }

    filteredItems() {
        if (!this.needle) {
            return this.items;
        }
        return this.items.filter((item) => {
            return String((item && item.search) || "").toLowerCase().indexOf(this.needle) >= 0;
        });
    }

    // renderPage paints only the current page, then updates the pager. The
    // pages keep their own row markup; this base owns filtering and slicing.
    renderPage() {
        if (!this.loaded) {
            return;
        }
        const filtered = this.filteredItems();
        const total = filtered.length;
        const pages = Math.max(1, Math.ceil(total / this.pageSize));
        this.page = Math.max(1, Math.min(pages, this.page));
        const start = (this.page - 1) * this.pageSize;
        const end = Math.min(start + this.pageSize, total);
        const pageItems = filtered.slice(start, end);
        this.clearSelection();
        if (total === 0) {
            $(this.id("#table-body")).html(
                `<tr><td colspan="${this.columnCount()}" class="text-center text-muted">` +
                `${I18N.i(this.needle ? "no matching entries" : this.props.empty)}</td></tr>`);
        } else {
            this.renderRows(pageItems);
        }
        this.renderPager(total, start, end, pages);
    }

    renderPager(total, start, end, pages) {
        const pager = $(this.id("#pager"));
        if (total === 0) {
            pager.addClass("d-none");
            return;
        }
        pager.removeClass("d-none");
        $(this.id("#pager-info")).text(`${start + 1}–${end} / ${total}`);
        $(this.id("#page-current")).text(`${I18N.i("page")} ${this.page} / ${pages}`);
        $(this.id("#page-prev")).toggleClass("disabled", this.page <= 1);
        $(this.id("#page-next")).toggleClass("disabled", this.page >= pages);
        $(this.id("#page-size")).val(String(this.pageSize));
    }

    hidePager() {
        $(this.id("#pager")).addClass("d-none");
    }

    // ---- row selection and batch actions --------------------------------
    selectHeader() {
        // The selection column exists only to feed the batch bar, so a
        // read-only view does not render it at all.
        if (!this.writer) {
            return "";
        }
        return `<th class="cell-select"><input id="on-all" type="checkbox"
                       aria-label="{{'select all rows' | i}}"></th>`;
    }

    // Pages list their bulk actions here: run(item, done, fail) executes one,
    // filter(item) keeps only the rows the action applies to, and confirm
    // carries the dialog keys for destructive actions.
    batchDefinitions() {
        return [];
    }

    batchDefinition(action) {
        return (this.batchDefinitions() || []).find((def) => def.action === action) || null;
    }

    batchButtonsHTML() {
        return (this.batchDefinitions() || []).map((def) => {
            const tone = def.danger ? "btn-outline-danger" : "btn-outline-dark";
            return `<button type="button" class="btn ${tone} btn-sm" data-batch-action="${def.action}" disabled>
                        <i class="bi ${def.icon}" aria-hidden="true"></i>${I18N.i(def.label)}
                    </button>`;
        }).join("");
    }

    rowKey(row) {
        const id = row.attr("data-uuid") || row.attr("data-name") || "";
        return `${row.attr("data-node") || ""}\u0000${id}`;
    }

    rowValue(row) {
        return {
            node: String(row.attr("data-node") || ""),
            uuid: String(row.attr("data-uuid") || ""),
            name: String(row.attr("data-name") || ""),
            state: String(row.attr("data-state") || ""),
        };
    }

    toggleSelection(input) {
        const row = input.closest("tr");
        const key = this.rowKey(row);
        if (input.prop("checked")) {
            this.selection.set(key, this.rowValue(row));
        } else {
            this.selection.delete(key);
        }
        this.updateBatchBar();
    }

    selectPage(checked) {
        $(this.id("#table-body")).find(".js-select").each((_, element) => {
            const input = $(element);
            const row = input.closest("tr");
            const key = this.rowKey(row);
            input.prop("checked", !!checked);
            if (checked) {
                this.selection.set(key, this.rowValue(row));
            } else {
                this.selection.delete(key);
            }
        });
        this.updateBatchBar();
    }

    clearSelection() {
        this.selection.clear();
        $(this.id("#on-all")).prop({checked: false, indeterminate: false});
        $(this.id("#table-body")).find(".js-select").prop("checked", false);
        this.updateBatchBar();
    }

    eligibleBatchItems(def) {
        const items = Array.from(this.selection.values());
        if (!def || typeof def.filter !== "function") {
            return {items, skipped: 0};
        }
        const eligible = items.filter((item) => def.filter(item));
        return {items: eligible, skipped: items.length - eligible.length};
    }

    updateBatchBar() {
        const count = this.selection.size;
        $(this.id("#batch-bar")).toggleClass("d-none", count === 0);
        $(this.id("#batch-count")).text(
            I18N.i("selected count").replace("{count}", String(count)));
        $(this.id("#batch-buttons")).find("[data-batch-action]").each((_, element) => {
            const button = $(element);
            const def = this.batchDefinition(String(button.attr("data-batch-action") || ""));
            const eligible = this.eligibleBatchItems(def).items.length;
            button.prop("disabled", this.batchBusy || count === 0 || eligible === 0);
        });
        const boxes = $(this.id("#table-body")).find(".js-select");
        const checked = boxes.filter(":checked");
        const all = $(this.id("#on-all"));
        if (all.length > 0) {
            all.prop({
                checked: boxes.length > 0 && checked.length === boxes.length,
                indeterminate: checked.length > 0 && checked.length < boxes.length,
            });
        }
    }

    // A batch asks once, then runs sequentially: a slow node should not be
    // asked for the same operation ten times at once. Both outcomes refresh
    // the table, because a partially applied batch must show the real state.
    startBatch(action) {
        const def = this.batchDefinition(action);
        if (!def || this.batchBusy || this.selection.size === 0) {
            return;
        }
        const {items, skipped} = this.eligibleBatchItems(def);
        if (items.length === 0) {
            Alert.warn(this.api.tasks, I18N.i("no eligible rows selected"));
            return;
        }
        const run = () => this.runBatch(def, items, skipped);
        if (def.confirm) {
            this.confirm({
                title: def.confirm.title,
                prompt: def.confirm.prompt,
                name: this.batchName(items),
                hint: def.confirm.hint,
            }, run);
            return;
        }
        run();
    }

    // The dialog shows the count and the first names, so the operator can
    // recognise the target without a wall of text.
    batchName(items) {
        const labels = items.map((item) => item.name || item.uuid || "—");
        const shown = labels.slice(0, 3).join(", ");
        const rest = labels.length > 3 ? ` +${labels.length - 3}` : "";
        return `${items.length} × ${shown}${rest}`;
    }

    runBatch(def, items, skipped) {
        this.batchBusy = true;
        this.updateBatchBar();
        let ok = 0;
        let failed = 0;
        let firstError = "";
        const next = (index) => {
            if (!this.alive) {
                return;
            }
            if (index >= items.length) {
                this.batchBusy = false;
                let message = I18N.i("batch result")
                    .replace("{ok}", String(ok))
                    .replace("{failed}", String(failed));
                if (skipped > 0) {
                    message += ` · ${I18N.i("batch skipped").replace("{count}", String(skipped))}`;
                }
                if (failed === 0) {
                    Alert.success(this.api.tasks, message);
                } else {
                    Alert.warn(this.api.tasks, `${message}${firstError ? `: ${firstError}` : ""}`);
                }
                if (ok > 0) {
                    document.dispatchEvent(new Event("polarstar:stats"));
                }
                // The next render clears it too, but the fetch may take a
                // moment: drop the selection now so a stale row cannot be
                // acted on twice.
                this.clearSelection();
                this.refresh();
                return;
            }
            def.run(items[index], () => {
                ok += 1;
                next(index + 1);
            }, (err) => {
                failed += 1;
                if (!firstError) {
                    firstError = this.reason(err || {});
                }
                next(index + 1);
            });
        };
        next(0);
    }

    template() {
        return this.compile(`
        <div id="index" class="polarstar-page{{if embedded}} automation-embedded{{/if}}">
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
                        ${this.toolbar()}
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
                ${this.writer ? `<div id="batch-bar" class="polarstar-batch d-none" role="region"
                     aria-label="{{'batch actions' | i}}">
                    <span id="batch-count" class="polarstar-batch-count">0</span>
                    <span id="batch-buttons" class="btn-group btn-group-sm">
                        ${this.batchButtonsHTML()}
                    </span>
                    <button id="batch-clear" type="button" class="btn btn-link btn-sm">
                        {{'clear selection' | i}}
                    </button>
                </div>` : ""}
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
                <div id="pager" class="polarstar-pager d-none">
                    <span id="pager-info" class="text-muted small"></span>
                    <div class="d-flex align-items-center">
                        <label class="text-muted small mb-0 mr-1" for="page-size">{{'rows per page' | i}}</label>
                        <select id="page-size" class="form-control form-control-sm polarstar-page-size mr-3"
                                aria-label="{{'rows per page' | i}}">
                            <option value="5">5</option>
                            <option value="10">10</option>
                            <option value="20">20</option>
                            <option value="50">50</option>
                        </select>
                        <nav aria-label="{{'page' | i}}">
                            <ul class="pagination pagination-sm mb-0">
                                <li id="page-prev" class="page-item">
                                    <a class="page-link" href="javascript:void(0)"
                                       title="{{'previous' | i}}">&lsaquo;</a>
                                </li>
                                <li class="page-item disabled">
                                    <span id="page-current" class="page-link">—</span>
                                </li>
                                <li id="page-next" class="page-item">
                                    <a class="page-link" href="javascript:void(0)"
                                       title="{{'next' | i}}">&rsaquo;</a>
                                </li>
                            </ul>
                        </nav>
                    </div>
                </div>
            </div>
        </div>
        <div id="confirm-modal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true"></div>
        ${this.modals()}
        ${this.ownerModal()}
        </div>`, {
            title: this.props.title,
            description: this.props.description,
            icon: this.props.icon,
            tone: this.props.tone,
            filter: this.props.filter,
            loading: this.props.loading,
            embedded: this.props.embedded === true,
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

    toolbar() {
        if (!this.writer) {
            return "";
        }
        return `
        <button id="create" type="button" class="btn btn-outline-info btn-sm mr-2">
            <i class="bi bi-plus-lg" aria-hidden="true"></i>{{'create guest' | i}}
        </button>`;
    }

    modals() {
        if (!this.writer) {
            return "";
        }
        return `<div id="create-modal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true"></div>`;
    }

    loading() {
        super.loading();
        if (!this.writer) {
            return;
        }
        this.renderCreate();
        $(this.id("#create")).off("click").on("click", () => this.openCreate());
    }

    // The create dialog is rendered once; only its selects are refreshed on
    // every open, so the field bindings cannot stack.
    renderCreate() {
        const modal = this.formModal("#create-modal");
        modal.html(this.compile(`
        <div class="modal-dialog modal-dialog-centered" role="document">
            <div class="modal-content">
                <div class="modal-header">
                    <h7 class="modal-title page-head">
                        <span class="page-mark tone-sky"><i class="bi bi-plus-lg" aria-hidden="true"></i></span>
                        <span>{{'create guest' | i}}</span>
                    </h7>
                    <button type="button" class="close" data-dismiss="modal"
                            aria-label="{{'cancel' | i}}"><span aria-hidden="true">&times;</span></button>
                </div>
                <div class="modal-body">
                    <form autocomplete="off">
                        <div class="form-group">
                            <label for="create-guest-node">{{'node' | i}}</label>
                            <select id="create-guest-node" name="node"
                                    class="form-control form-control-sm"></select>
                        </div>
                        <div class="form-group">
                            <label for="create-guest-template">{{'template' | i}}</label>
                            <select id="create-guest-template" name="template"
                                    class="form-control form-control-sm"></select>
                        </div>
                        <div class="form-group">
                            <label for="create-guest-name">{{'guest name' | i}}</label>
                            <input id="create-guest-name" name="name" type="text"
                                   class="form-control form-control-sm" autocomplete="off" required>
                        </div>
                        <div class="form-group">
                            <label for="create-guest-owner">{{'owner' | i}}</label>
                            <input id="create-guest-owner" name="owner" type="text"
                                   class="form-control form-control-sm" autocomplete="off"
                                   list="owner-users" placeholder="{{'owner' | i}}">
                            <small class="form-text text-muted">{{'owner hint' | i}}</small>
                        </div>
                        <div class="form-row">
                            <div class="form-group col">
                                <label for="create-guest-cpu">{{'vcpu' | i}}</label>
                                <input id="create-guest-cpu" name="maxCpu" type="number" min="1" step="1"
                                       class="form-control form-control-sm">
                            </div>
                            <div class="form-group col">
                                <label for="create-guest-memory">{{'memory mib' | i}}</label>
                                <input id="create-guest-memory" name="maxMem" type="number" min="64" step="64"
                                       class="form-control form-control-sm">
                            </div>
                        </div>
                        <div class="form-group d-flex align-items-center mb-0">
                            <input id="create-guest-start" name="start" type="checkbox"
                                   class="mr-2" checked>
                            <label for="create-guest-start" class="mb-0">
                                {{'start after creation' | i}}
                            </label>
                        </div>
                    </form>
                </div>
                <div class="modal-footer">
                    <button name="cancel-btn" type="button" class="btn btn-outline-dark btn-sm"
                            data-dismiss="modal">{{'cancel' | i}}</button>
                    <button name="finish-btn" type="button" class="btn btn-outline-success btn-sm" disabled>
                        {{'create' | i}}
                    </button>
                </div>
            </div>
        </div>`));
        this.bindFormDismiss(modal);
        modal.find("[name=node]").off("change").on("change", () => this.loadCreateTemplates());
        modal.find("[name=template]").off("change").on("change", () => this.applyTemplateDefaults());
        modal.find("[name=finish-btn]").off("click").on("click", () => this.submitCreate());
    }

    openCreate() {
        this.loadOwnerUsers();
        const modal = this.openForm("#create-modal");
        const form = modal.find("form");
        if (form.length > 0 && typeof form[0].reset === "function") {
            form[0].reset();
        }
        this.createTemplates = {};
        modal.find("[name=template]").prop("disabled", true).empty()
            .append(new Option(I18N.i("select template"), ""));
        modal.find("[name=finish-btn]").prop("disabled", true);
        this.loadReadyNodes(modal.find("[name=node]"), (names) => {
            if (this.alive && names.length > 0) {
                this.loadCreateTemplates();
            }
        });
    }

    // Templates are node scoped: only the selected node's catalog is offered.
    loadCreateTemplates() {
        const modal = this.formModal("#create-modal");
        const node = String(modal.find("[name=node]").val() || "");
        const select = modal.find("[name=template]");
        const finish = modal.find("[name=finish-btn]");
        const seq = ++this.templateSeq;
        this.createTemplates = {};
        finish.prop("disabled", true);
        select.prop("disabled", true).empty()
            .append(new Option(I18N.i("loading templates"), ""));
        if (node === "") {
            select.empty().append(new Option(I18N.i("no ready nodes"), ""));
            return;
        }
        this.api.templates((resp) => {
            if (!this.alive || seq !== this.templateSeq) {
                return;
            }
            const templates = ((resp && Array.isArray(resp.items)) ? resp.items : [])
                .filter((item) => item && String(item.node || "") === node &&
                    String(item.name || "") !== "")
                .sort((a, b) => String(a.name).localeCompare(String(b.name)));
            select.empty();
            if (templates.length === 0) {
                select.append(new Option(I18N.i("no available templates"), ""));
                return;
            }
            for (const item of templates) {
                const name = String(item.name);
                this.createTemplates[name] = {
                    arch: item.arch,
                    defaultCpu: Number(item.defaultCpu) || 0,
                    defaultMem: Number(item.defaultMem) || 0,
                };
                const version = item.version ? ` (${String(item.version)})` : "";
                select.append(new Option(architectureLabel(`${name}${version}`, item.arch), name));
            }
            select.prop("disabled", false);
            finish.prop("disabled", false);
            this.applyTemplateDefaults();
        }, (err) => {
            if (!this.alive || seq !== this.templateSeq) {
                return;
            }
            select.empty().append(new Option(I18N.i("failed to load templates"), ""));
            this.alertFailure(err);
        });
    }

    applyTemplateDefaults() {
        const modal = this.formModal("#create-modal");
        const name = String(modal.find("[name=template]").val() || "");
        const defaults = this.createTemplates[name];
        if (!defaults) {
            return;
        }
        modal.find("[name=maxCpu]").val(defaults.defaultCpu > 0 ? defaults.defaultCpu : "");
        modal.find("[name=maxMem]").val(defaults.defaultMem > 0 ? defaults.defaultMem : "");
    }

    submitCreate() {
        if (this.isFormBusy("#create-modal")) {
            return;
        }
        const modal = this.formModal("#create-modal");
        const form = modal.find("form");
        if (form.length > 0 && typeof form[0].reportValidity === "function" &&
            !form[0].checkValidity()) {
            form[0].reportValidity();
            return;
        }
        const node = String(modal.find("[name=node]").val() || "");
        const template = String(modal.find("[name=template]").val() || "");
        const name = String(modal.find("[name=name]").val() || "").trim();
        if (node === "" || template === "" || name === "") {
            return;
        }
        const body = {
            node: node,
            name: name,
            template: template,
            arch: this.createTemplates[template]?.arch,
            start: modal.find("[name=start]").prop("checked") ? "true" : "false",
        };
        const owner = String(modal.find("[name=owner]").val() || "").trim();
        if (owner) {
            body.owner = owner;
        }
        const cpu = Number(modal.find("[name=maxCpu]").val()) || 0;
        const memory = Number(modal.find("[name=maxMem]").val()) || 0;
        if (cpu > 0) {
            body.maxCpu = cpu;
        }
        // The API measures memory in KiB while the dialog asks for MiB;
        // omitting it lets the node apply the template default.
        if (memory > 0) {
            body.maxMem = memory * 1024;
        }
        this.setFormBusy("#create-modal", true);
        this.api.createInstance(body, () => {
            if (!this.alive) {
                return;
            }
            this.setFormBusy("#create-modal", false);
            this.closeForm("#create-modal");
            Alert.success(this.api.tasks, I18N.i("guest created"));
            document.dispatchEvent(new Event("polarstar:stats"));
            this.refresh();
        }, (err) => {
            if (!this.alive) {
                return;
            }
            this.setFormBusy("#create-modal", false);
            this.alertFailure(err);
        });
    }

    headers() {
        return `${this.selectHeader()}
                            <th>{{'node' | i}}</th>
                            <th>{{'name' | i}}</th>
                            <th>{{'arch' | i}}</th>
                            <th>{{'state' | i}}</th>
                            <th>{{'vcpu' | i}}</th>
                            <th>{{'memory' | i}}</th>
                            <th>{{'owner' | i}}</th>
                            ${this.writer ? `<th>{{'actions' | i}}</th>` : ""}`;
    }

    columnCount() {
        // select + node, name, architecture, state, vcpu, memory, owner + actions
        return this.writer ? 9 : 7;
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
                detailHref: item.uuid
                    ? `#/guests/${encodeURIComponent(node)}/${encodeURIComponent(String(item.uuid))}`
                    : "",
                state,
                stateClass: stateClass(state),
                stateLabel: stateLabel(state),
                arch: item.arch || "—",
                vcpu: Number(item.maxCpu) || 0,
                memory: Number(item.maxMem) || 0,
                owner: owner || "—",
                title,
                canStart: state === "shutoff",
                canShutdown: state === "running",
                canReset: state === "running",
                canDestroy: state === "running" || state === "paused",
                canDelete: state === "shutoff",
                search: [node, name, item.arch, owner, title, state].join(" ").toLowerCase(),
            };
        });
    }

    renderRows(items) {
        $(this.id("#table-body")).html(this.compile(`
            {{if (items.length === 0)}}
            <tr id="empty-row"><td colspan="${this.columnCount()}" class="text-center text-muted">
                <i class="bi bi-window" aria-hidden="true"></i>
                {{'no cluster guests' | i}}
            </td></tr>
            {{/if}}
            {{each items v}}
            <tr class="js-row" data-search="{{v.search}}" data-uuid="{{v.uuid}}"
                data-node="{{v.node}}" data-name="{{v.name}}" data-owner="{{v.owner}}"
                data-state="{{v.state}}">
                ${this.writer ? `<td class="cell-select"><input class="js-select" type="checkbox"
                        aria-label="{{'select row' | i}}"></td>` : ""}
                <td class="cell-node-name text-nowrap">
                    <span class="node-name">{{v.node}}</span>
                    {{if v.local}}<span class="node-role-badge is-local">{{'local' | i}}</span>{{/if}}
                </td>
                <td title="{{v.title}}">
                    {{if v.detailHref}}<a href="{{v.detailHref}}">{{v.name}}</a>{{else}}{{v.name}}{{/if}}
                </td>
                <td>{{v.arch}}</td>
                <td><span class="{{v.stateClass}}" data-state="{{v.state}}">{{v.stateLabel}}</span></td>
                <td class="cell-num">{{v.vcpu}}</td>
                <td class="text-nowrap">{{if v.memory}}{{v.memory | prettyKiB}}{{else}}—{{/if}}</td>
                <td>{{v.owner}}</td>
                ${this.writer ? `<td class="text-nowrap">
                    <div class="table-row-actions">
                        <button type="button" class="btn btn-outline-dark btn-sm table-row-more"
                                aria-haspopup="true" aria-expanded="false"
                                title="{{'actions' | i}}" aria-label="{{'actions' | i}}">
                            <i class="bi bi-three-dots" aria-hidden="true"></i>
                        </button>
                        <div class="table-row-menu" hidden>
                            <button type="button" class="dropdown-item" data-action="start"
                                    {{if !v.canStart}}disabled{{/if}}>
                                <i class="bi bi-play-fill" aria-hidden="true"></i>{{'power on' | i}}
                            </button>
                            <button type="button" class="dropdown-item" data-action="shutdown"
                                    {{if !v.canShutdown}}disabled{{/if}}>
                                <i class="bi bi-stop-fill" aria-hidden="true"></i>{{'shutdown guest' | i}}
                            </button>
                            <button type="button" class="dropdown-item" data-action="reset"
                                    {{if !v.canReset}}disabled{{/if}}>
                                <i class="bi bi-arrow-counterclockwise" aria-hidden="true"></i>{{'reset' | i}}
                            </button>
                            <button type="button" class="dropdown-item" data-action="owner">
                                <i class="bi bi-person-badge" aria-hidden="true"></i>{{'set owner' | i}}
                            </button>
                            <div class="dropdown-divider"></div>
                            <button type="button" class="dropdown-item text-danger" data-action="destroy"
                                    {{if !v.canDestroy}}disabled{{/if}}>
                                <i class="bi bi-x-octagon" aria-hidden="true"></i>{{'force off' | i}}
                            </button>
                            <button type="button" class="dropdown-item text-danger" data-action="delete"
                                    {{if !v.canDelete}}disabled{{/if}}>
                                <i class="bi bi-trash" aria-hidden="true"></i>{{'delete' | i}}
                            </button>
                        </div>
                    </div>
                </td>` : ""}
            </tr>
            {{/each}}
            <tr id="filter-empty" class="d-none">
                <td colspan="${this.columnCount()}" class="text-center text-muted">{{'no matching entries' | i}}</td>
            </tr>`, {items: items}));
    }

    batchDefinitions() {
        return [
            {
                action: "start", label: "power on", icon: "bi-play-fill",
                filter: (item) => item.state === "shutoff",
                run: (item, done, fail) => this.api.instanceAction(item.uuid, item.node, "start", done, fail),
            },
            {
                action: "shutdown", label: "shutdown guest", icon: "bi-stop-fill",
                filter: (item) => item.state === "running",
                run: (item, done, fail) => this.api.instanceAction(item.uuid, item.node, "shutdown", done, fail),
            },
            {
                action: "reset", label: "reset", icon: "bi-arrow-counterclockwise",
                filter: (item) => item.state === "running",
                run: (item, done, fail) => this.api.instanceAction(item.uuid, item.node, "reset", done, fail),
            },
            {
                action: "destroy", label: "force off", icon: "bi-x-octagon", danger: true,
                filter: (item) => item.state === "running" || item.state === "paused",
                confirm: {
                    title: "confirm force off",
                    prompt: "are you sure you want to force off",
                    hint: "force off guest warning",
                },
                run: (item, done, fail) => this.api.instanceAction(item.uuid, item.node, "destroy", done, fail),
            },
            {
                action: "delete", label: "delete", icon: "bi-trash", danger: true,
                filter: (item) => item.state === "shutoff",
                confirm: {
                    title: "confirm delete guest",
                    prompt: "are you sure you want to delete",
                    hint: "delete guest warning",
                },
                run: (item, done, fail) => this.api.deleteInstance(item.uuid, item.node, done, fail),
            },
        ];
    }

    onAction(button) {
        const row = button.closest("tr");
        const item = {
            node: String(row.attr("data-node") || ""),
            uuid: String(row.attr("data-uuid") || ""),
            name: String(row.attr("data-name") || ""),
        };
        const action = String(button.attr("data-action") || "");
        if (button.prop("disabled") || button.hasClass("disabled")) {
            return;
        }
        switch (action) {
        case "start":
        case "shutdown":
        case "reset":
            button.prop("disabled", true);
            this.perform((done, fail) => this.api.instanceAction(item.uuid, item.node, action, done, fail));
            break;
        case "owner":
            this.openOwnerModal({
                node: item.node,
                uuid: item.uuid,
                name: item.name,
                owner: String(row.attr("data-owner") || ""),
            });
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
