import {AutomationPage} from "./page.js";
import {I18N} from "../../lib/i18n.js";
import {FormModalWid} from "../form/formmodal.js";
import {DeployKeyApi} from "../../api/automationapi.js";

class DeployKeyCreateWid extends FormModalWid {
    constructor(props) {
        super(props);
        this.render();
        this.loading();
    }

    reset() {
        const form = this.view.find("form")[0];
        if (form && typeof form.reset === "function") {
            form.reset();
        }
    }

    data() {
        return {
            name: (this.view.find("input[name='name']").val() || "").trim(),
            type: "ssh_deploy_key",
        };
    }

    template() {
        return this.compile(`
        <div class="modal-dialog modal-dialog-centered" role="document">
        <div class="modal-content">
            <div class="modal-header">
                <h7 class="page-head">
                    <span class="page-mark tone-sky"><i class="bi bi-key-fill" aria-hidden="true"></i></span>
                    <span class="page-head-text">
                        <span class="page-head-title">{{'generate a deploy key' | i}}</span>
                    </span>
                </h7>
            </div>
            <div class="modal-body">
                <form>
                <div class="form-group">
                    <label for="deployKeyName" class="col-form-label-sm">{{'deploy key name' | i}}</label>
                    <input type="text" class="form-control form-control-sm" id="deployKeyName"
                           name="name" value="" placeholder="gh-deploy"/>
                </div>
                <p class="small text-muted mb-0">{{'deploy key hint' | i}}</p>
                </form>
            </div>
            <div class="modal-footer">
                <button type="button" name="cancel-btn" class="btn btn-outline-dark btn-sm">
                    <i class="bi bi-x-lg" aria-hidden="true"></i>{{'cancel' | i}}
                </button>
                <button type="button" name="finish-btn" class="btn btn-outline-success btn-sm">
                    <i class="bi bi-check-lg" aria-hidden="true"></i>{{'generate' | i}}
                </button>
            </div>
        </div>
        </div>`);
    }
}

export class DeployKeysPage extends AutomationPage {
    constructor(props) {
        super(props);
        this.columns = 4;
        this.api = new DeployKeyApi();
        this.items = [];
        this.render();
        this.loading();
    }

    template() {
        return this.layout({
            icon: "bi-key-fill",
            title: I18N.i("deploy keys"),
            description: I18N.i("deploy key description"),
            createLabel: I18N.i("create deploy key"),
            head: `
                <th>${I18N.i("name")}</th>
                <th>${I18N.i("fingerprint")}</th>
                <th>${I18N.i("created")}</th>
                <th class="text-right">${I18N.i("actions")}</th>`,
            table: {columns: this.columns},
            modals: `
            <div id="deployKeyRevealModal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true">
                <div class="modal-dialog modal-dialog-centered modal-lg" role="document">
                    <div class="modal-content">
                        <div class="modal-header">
                            <h7 class="modal-title">${I18N.i("deploy key")}</h7>
                        </div>
                        <div class="modal-body" id="deployKeyReveal"></div>
                        <div class="modal-footer">
                            <button type="button" name="cancel-btn" class="btn btn-outline-dark btn-sm">
                                ${I18N.i("close")}
                            </button>
                        </div>
                    </div>
                </div>
            </div>`,
        });
    }

    loading() {
        this.createWid = new DeployKeyCreateWid({id: this.createModal});
        this.createWid.onsubmit(() => {
            const data = this.createWid.data();
            if (!data.name) {
                this.fail(null, I18N.i("deploy key name required"));
                return;
            }
            this.api.create(data, (created) => {
                this.createWid.hide();
                this.reveal(created);
                this.refresh();
            }, (e, reason) => this.fail(e, reason));
        });
        this.q("#refresh").on("click", () => this.refresh());
        $(this.createModal).off("show.bs.modal.deploykeys").on("show.bs.modal.deploykeys", () => this.createWid.reset());
        this.refresh();
    }

    refresh() {
        this.renderRows(this.loadingRow(this.columns));
        this.api.list((resp) => {
            this.items = (resp && resp.items) || [];
            this.renderTable();
        }, (e, reason) => {
            this.renderRows(this.emptyRow(this.columns, I18N.i("load deploy keys failed")));
            this.fail(e, reason);
        });
    }

    renderTable() {
        if (this.items.length === 0) {
            this.renderRows(this.emptyRow(this.columns, I18N.i("no deploy keys")));
            return;
        }
        let html = "";
        for (const item of this.items) {
            html += `
            <tr>
                <td class="font-weight-bold">${item.name}</td>
                <td><code>${item.fingerprint || "-"}</code></td>
                <td>${(item.createdAt || "").replace("T", " ").replace(/\\+\\d\\d:\\d\\d$/, "")}</td>
                <td class="text-right">
                    <button type="button" class="btn btn-outline-danger btn-sm" data-delete="${item.name}"
                            title="${I18N.i("delete")}"><i class="bi bi-trash" aria-hidden="true"></i></button>
                </td>
            </tr>`;
        }
        this.renderRows(html);
        this.q("[data-delete]").off("click").on("click", (e) => {
            const name = $(e.currentTarget).attr("data-delete");
            this.confirmRemove(name, () => this.remove(name, false));
        });
    }

    remove(name, force) {
        this.api.remove(name, force, () => {
            this.done(I18N.i("deploy key deleted"));
            this.refresh();
        }, (e, reason) => {
            if (!force) {
                this.confirmForce(name, () => this.remove(name, true));
                return;
            }
            this.fail(e, reason);
        });
    }

    reveal(created) {
        const publicKey = (created && created.publicKey) || "";
        this.q("#deployKeyReveal").html(`
            <div class="alert alert-info">${I18N.i("deploy key instruction")}</div>
            <div class="input-group input-group-sm">
                <input type="text" class="form-control" id="deployKeyPlain" readonly value="${publicKey}">
                <div class="input-group-append">
                    <button class="btn btn-outline-info" type="button" id="deployKeyCopy">
                        <i class="bi bi-clipboard" aria-hidden="true"></i>${I18N.i("copy")}
                    </button>
                </div>
            </div>
            <p class="small text-muted mt-2 mb-0">${I18N.i("fingerprint")}: <code>${(created && created.fingerprint) || ""}</code></p>`);
        this.q("#deployKeyCopy").off("click").on("click", () => {
            const input = this.q("#deployKeyPlain")[0];
            input.select();
            try {
                if (navigator.clipboard && navigator.clipboard.writeText) {
                    navigator.clipboard.writeText(publicKey);
                } else {
                    document.execCommand("copy");
                }
                this.done(I18N.i("copied"));
            } catch (e) {
                this.fail(e, I18N.i("copy failed"));
            }
        });
        this.q("#deployKeyRevealModal").modal("show");
    }
}
