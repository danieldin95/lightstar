import {Widget} from "../widget.js";
import {CheckboxWid} from "../../lib/checkbox.js";
import {I18N} from "../../lib/i18n.js";
import {Toast} from "../../lib/toast.js";
import {ConfirmActionWid} from "../common/confirmaction.js";
import {renderTableActions} from "../common/tableactions.js";
import {V1Api} from "../../api/v1api.js";

export class AutomationPage extends Widget {
    constructor(props) {
        super(props);
        this.parent = props.parent;
        this.createModal = this.parent + " #createDialogModal";
        this.confirmModal = this.parent + " #confirmActionModal";
        this.selectedItems = [];
        this.removing = false;
    }

    q(selector) {
        return this.view.find(selector);
    }

    render() {
        this.actions = this.tableActions();
        this.view = $(this.template());
        $(this.parent).html(this.view);
        if (!this.actions.length) {
            return;
        }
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

    layout({icon, title, description, createLabel, extraButtons, head, table, modals}) {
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
                    <div class="col-auto list-toolbar-right">
                        <button id="refresh" type="button" class="btn btn-outline-dark btn-sm">
                            <i class="bi bi-arrow-clockwise" aria-hidden="true"></i>${I18N.i("refresh")}
                        </button>
                    </div>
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
            </div>
            <div id="modals">
                <div id="createDialogModal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true"></div>
                <div id="confirmActionModal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true"></div>
                ${modals || ""}
            </div>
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
