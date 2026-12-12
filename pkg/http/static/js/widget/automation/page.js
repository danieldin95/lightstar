import {Widget} from "../widget.js";
import {CheckboxWid} from "../../lib/checkbox.js";
import {I18N} from "../../lib/i18n.js";
import {hideModal} from "../../lib/modal.js";
import {Toast} from "../../lib/toast.js";
import {Permission} from "../../lib/permission.js";
import {ConfirmActionWid} from "../common/confirmaction.js";
import {renderTableActions} from "../common/tableactions.js";
import {V1Api} from "../../api/v1api.js";
import {formatTime} from "../../lib/time.js";

export class AutomationPage extends Widget {
    constructor(props) {
        super(props);
        this.parent = props.parent;
        this.createModal = this.parent + " #createDialogModal";
        this.confirmModal = this.parent + " #confirmActionModal";
        this.selectedItems = [];
        this.removing = false;
        // Embedded pages supply their own card/header (for example the user
        // manager tabs) and only render the body and its dialogs.
        this.embedded = props.embedded === true;
    }

    q(selector) {
        return this.view.find(selector);
    }

    render() {
        this.actions = this.tableActions();
        // Every automation record can be inspected: one selected row exposes
        // "View details", and clicking anywhere on a row opens the same dialog.
        this.actions.unshift({
            label: "view details",
            icon: "bi-eye",
            enabled: (items) => items.length === 1,
            run: ([item]) => this.openDetail(item),
        });
        this.view = $(this.template());
        $(this.parent).html(this.view);
        this.q("[data-detail-close]").on("click", () => hideModal(this.q("#detailModal")));
        this.q("[data-detail-actions]").on("click", "[data-detail-action]", (event) => {
            const action = (this.detailActionItems || [])[Number(event.currentTarget.dataset.detailAction)];
            if (action) {
                this.runDetailAction(action);
            }
        });
        this.q("[data-table]").on("click", "tr[data-detail]", (event) => this.rowClicked(event));
        this.selection = new CheckboxWid({
            one: this.parent + " [data-select-row]",
            all: this.parent + " [data-select-all]",
            change: ({store}) => {
                this.selectedItems = store.map((index) => this.items[index]);
                this.updateTableActions();
            },
        });
        this.q("[data-table-actions]").on("click", "[data-table-action]", (e) => {
            const action = this.actions[e.currentTarget.dataset.tableAction];
            if (this.canRun(action)) {
                action.run(this.selectedItems);
            }
        });
    }

    tableActions() {
        return [];
    }

    // Permission helpers for the subclasses: token identities are checked by
    // scope, password guests by the administrator role.
    can(scope) {
        return Permission.has(scope);
    }

    canAny(...scopes) {
        return Permission.hasAny(...scopes);
    }

    // Escape untrusted API data before it becomes part of an HTML template.
    esc(value) {
        return $("<div>").text(value == null ? "" : String(value)).html();
    }

    timestamp(value) {
        return this.esc(formatTime(value));
    }

    openDetail(item) {
        if (!item) {
            return;
        }
        this.detailItem = item;
        this.detailActionItems = this.detailActions(item) || [];
        this.q("[data-detail-title]").text(this.detailTitle(item));
        this.q("[data-detail-content]").html(this.detailBody(item));
        this.renderDetailActions();
        this.q("#detailModal").modal("show");
    }

    // Detail dialogs can offer one-click follow-up actions (for example
    // instantiating a template) beside "Close".
    renderDetailActions() {
        const container = this.q("[data-detail-actions]");
        container.empty();
        for (const [index, action] of this.detailActionItems.entries()) {
            const button = $("<button>", {
                type: "button",
                "class": `btn btn-outline-${action.tone || "info"} btn-sm`,
                "data-detail-action": index,
            });
            button.append($("<i>", {"class": `bi ${action.icon || "bi-gear"}`, "aria-hidden": "true"}));
            button.append(document.createTextNode(I18N.i(action.label)));
            container.append(button);
        }
    }

    runDetailAction(action) {
        const modal = this.q("#detailModal");
        if (action.close === false) {
            action.run(this.detailItem);
            return;
        }
        // Let the detail dialog finish hiding before opening another modal;
        // stacked Bootstrap modals leave their backdrop behind.
        modal.off("hidden.bs.modal.detailaction").one("hidden.bs.modal.detailaction", () => {
            action.run(this.detailItem);
        });
        hideModal(modal);
    }

    detailTitle() {
        return I18N.i("details");
    }

    detailFields() {
        return [];
    }

    detailActions() {
        return [];
    }

    detailExtra() {
        return "";
    }

    detailBody(item) {
        const fields = this.detailFields(item) || [];
        const list = fields.length ? `
            <dl class="row mb-0 detail-fields">${fields.map(([label, value]) => `
                <dt class="col-sm-4 col-lg-3">${I18N.i(label)}</dt>
                <dd class="col-sm-8 col-lg-9">${value}</dd>`).join("")}
            </dl>` : "";
        return list + (this.detailExtra(item) || "");
    }

    // Rows opt in by rendering data-detail with their index in this.items.
    rowClicked(event) {
        if ($(event.target).closest("input, button, a, select, textarea, label").length) {
            return;
        }
        const selection = window.getSelection ? window.getSelection() : null;
        if (selection && !selection.isCollapsed && selection.toString().trim()) {
            return;
        }
        const item = this.items[Number(event.currentTarget.dataset.detail)];
        if (item) {
            this.openDetail(item);
        }
    }

    removalAction({success, canForce = false, key = "name", label = "delete", icon = "bi-trash", divider = false}) {
        const options = {success, canForce, key};
        return {
            label, icon, divider,
            run: (items) => this.confirmRemoval(items, "remove", () => this.removeSelected(items, options)),
        };
    }

    rowSelection(index, name) {
        const input = $("<input>", {
            type: "checkbox",
            "data-select-row": "",
            "aria-label": `${I18N.i("select row")} ${name}`,
        }).attr("data", index);
        return `<td>${input[0].outerHTML}</td>`;
    }

    canRun(action) {
        return !this.removing && this.selectedItems.length > 0 && action.enabled?.(this.selectedItems) !== false;
    }

    updateTableActions() {
        if (!this.actions.length) {
            return;
        }
        this.q("#more").prop("disabled", this.removing || this.selectedItems.length === 0);
        this.q("[data-select-all]").prop("disabled", this.q("[data-select-row]").length === 0);
        this.q("[data-table-action]").each((index, item) => {
            const disabled = !this.canRun(this.actions[index]);
            $(item).toggleClass("disabled", disabled)
                .attr("aria-disabled", disabled ? "true" : null)
                .attr("tabindex", disabled ? "-1" : null);
        });
    }

    // Pages that keep refresh beside their own filters render it through this
    // helper instead of the default right-aligned toolbar column.
    refreshButton() {
        return `<button id="refresh" type="button" class="btn btn-outline-dark btn-sm">
            <i class="bi bi-arrow-clockwise" aria-hidden="true"></i>${I18N.i("refresh")}
        </button>`;
    }

    layout({icon, title, description, createLabel, extraButtons, head, table, modals, toolbarRefresh = true}) {
        const body = `
            <div class="card-body">
                <div class="row card-body-hdl">
                    <div class="col-auto mr-auto">
                        ${createLabel ? `
                        <button id="create" type="button" class="btn btn-outline-info btn-sm"
                                data-toggle="modal" data-target="#createDialogModal">
                            <i class="bi bi-plus-lg" aria-hidden="true"></i>${createLabel}
                        </button>` : ""}
                        ${this.actions.length ? renderTableActions(this.actions) : ""}
                        ${extraButtons || ""}
                    </div>
                    ${toolbarRefresh ? `<div class="col-auto list-toolbar-right">${this.refreshButton()}</div>` : ""}
                </div>
                <div class="card-body-tbl">
                    <table class="table table-striped">
                        <thead><tr>
                            ${this.actions.length ? `<th scope="col">
                                <input type="checkbox" data-select-all aria-label="${I18N.i("select all rows")}" disabled>
                            </th>` : ""}
                            ${head}
                        </tr></thead>
                        <tbody data-table>${this.loadingRow(table.columns)}</tbody>
                    </table>
                </div>
            </div>`;
        const dialogs = `
            <div id="modals">
                <div id="createDialogModal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true"></div>
                <div id="confirmActionModal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true"></div>
                <div id="detailModal" class="modal fade detail-modal" tabindex="-1" role="dialog"
                     aria-labelledby="detailModalTitle" aria-hidden="true">
                    <div class="modal-dialog modal-dialog-centered modal-lg" role="document">
                        <div class="modal-content">
                            <div class="modal-header">
                                <h5 class="modal-title" id="detailModalTitle" data-detail-title></h5>
                            </div>
                            <div class="modal-body">
                                <div data-detail-content></div>
                            </div>
                            <div class="modal-footer">
                                <div data-detail-actions></div>
                                <button type="button" class="btn btn-outline-dark btn-sm" data-detail-close>
                                    <i class="bi bi-x-lg" aria-hidden="true"></i>${I18N.i("close")}
                                </button>
                            </div>
                        </div>
                    </div>
                </div>
                ${modals || ""}
            </div>`;
        if (this.embedded) {
            return `<div class="automation-page">${body}${dialogs}</div>`;
        }
        return `
        <div class="card shadow automation-page">
            <div class="card-header">
                <div class="page-head">
                    <span class="page-mark tone-sky"><i class="bi ${icon}" aria-hidden="true"></i></span>
                    <span class="page-head-text">
                        <span class="page-head-title">${title}</span>
                        <span class="page-head-desc">${description}</span>
                    </span>
                </div>
            </div>
            ${body}
            ${dialogs}
        </div>`;
    }

    loadingRow(columns) {
        return `<tr><td colspan="${columns}" class="text-center text-muted">${I18N.i("loading")}...</td></tr>`;
    }

    static bytes(size) {
        let value = Number(size) || 0;
        const units = ["B", "KiB", "MiB", "GiB", "TiB"];
        let index = 0;
        while (value >= 1024 && index < units.length - 1) {
            value /= 1024;
            index++;
        }
        return value.toFixed(index === 0 ? 0 : 1) + " " + units[index];
    }

    emptyRow(columns, message) {
        return `<tr><td colspan="${columns}" class="text-center text-muted">${message}</td></tr>`;
    }

    renderRows(html) {
        if (!this.view[0].isConnected) {
            return;
        }
        this.q("[data-table-actions] [aria-expanded='true']").dropdown("toggle");
        this.q("[data-table]").html(html);
        this.selection?.refresh();
    }

    refresh() {
        this.renderRows(this.loadingRow(this.columns));
        this.fetch();
    }

    fail(e, reason) {
        Toast.show("warning", reason || V1Api.reason(e));
    }

    done(message) {
        Toast.show("success", message);
    }

    confirmRemoval(items, action, onConfirm) {
        const modal = this.q("#confirmActionModal");
        if (!this.confirmation) {
            this.confirmation = new ConfirmActionWid({id: this.confirmModal});
        }
        this.confirmation.setAction(action, items.map((item) => item.name).join(", "));
        this.confirmation.onsubmit(() => {
            modal.off("hidden.bs.modal.automation").one("hidden.bs.modal.automation", onConfirm);
        });
        modal.modal("show");
    }

    async removeSelected(items, options, force = false) {
        const {success, canForce, key} = options;
        const conflicts = [];
        let removed = 0;
        this.removing = true;
        this.updateTableActions();
        try {
            for (const item of items) {
                const args = canForce ? [item[key], force] : [item[key]];
                const result = await new Promise((resolve) => {
                    this.api.remove(...args, () => resolve(null), (error, reason) => resolve({error, reason}));
                });
                if (!result) {
                    removed++;
                    continue;
                }
                const code = result.error.responseJSON?.error?.code;
                if (canForce && !force && (code === "in_use" || code === "protected")) {
                    conflicts.push(item);
                } else {
                    this.fail(result.error, `${item.name}: ${result.reason}`);
                }
            }
        } finally {
            this.removing = false;
            if (this.view[0].isConnected) {
                this.updateTableActions();
                if (removed) {
                    this.done(items.length === 1 ? I18N.i(success) : `${I18N.i(success)} (${removed}/${items.length})`);
                    this.refresh();
                }
            }
        }
        if (conflicts.length && this.view[0].isConnected) {
            this.confirmRemoval(conflicts, "destroy", () => this.removeSelected(conflicts, options, true));
        }
    }
}
