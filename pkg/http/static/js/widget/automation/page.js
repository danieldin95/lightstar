import {Widget} from "../widget.js";
import {I18N} from "../../lib/i18n.js";
import {Toast} from "../../lib/toast.js";
import {ConfirmActionWid} from "../common/confirmaction.js";
import {V1Api} from "../../api/v1api.js";

// Shared behaviour for the four automation pages: layout, loading/empty rows,
// toast helpers and the delete confirmation dialog.
export class AutomationPage extends Widget {
    constructor(props) {
        super(props);
        this.parent = props.parent;
        this.createModal = this.parent + " #createDialogModal";
        this.confirmModal = this.parent + " #confirmActionModal";
    }

    q(selector) {
        return $(this.parent).find(selector);
    }

    render() {
        $(this.parent).html(this.template());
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
                        <thead><tr>${head}</tr></thead>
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
        this.q("[data-table]").html(html);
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

    confirmRemove(name, onConfirm) {
        new ConfirmActionWid({
            id: this.confirmModal,
            action: "remove",
            name: name,
            message: "remove",
        }).onsubmit(onConfirm);
        $(this.confirmModal).modal("show");
    }

    confirmForce(name, onConfirm) {
        new ConfirmActionWid({
            id: this.confirmModal,
            action: "destroy",
            name: name,
            message: "destroy",
        }).onsubmit(onConfirm);
        $(this.confirmModal).modal("show");
    }
}
