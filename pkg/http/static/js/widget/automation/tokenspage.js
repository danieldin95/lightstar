import {AutomationPage} from "./page.js";
import {I18N} from "../../lib/i18n.js";
import {FormModalWid} from "../form/formmodal.js";
import {TokenApi} from "../../api/automationapi.js";

const SCOPES = [
    "instance:rw",
    "instance:r",
    "template:r",
    "template:rw",
    "image:r",
    "image:rw",
    "secret:r",
    "secret:rw",
    "admin",
];

class TokenCreateWid extends FormModalWid {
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
        this.view.find("input[name='scopes'][value='instance:rw']").prop("checked", true);
    }

    data() {
        const scopes = [];
        this.view.find("input[name='scopes']:checked").each(function () {
            scopes.push($(this).val());
        });
        return {
            name: (this.view.find("input[name='name']").val() || "").trim(),
            scopes: scopes,
            expires: (this.view.find("input[name='expires']").val() || "").trim(),
        };
    }

    template() {
        let scopeInputs = "";
        for (const scope of SCOPES) {
            scopeInputs += `
            <label class="d-inline-flex align-items-center mr-3 mb-1"
                   for="scope-${scope.replace(/[^a-z0-9]/gi, "-")}">
                <input type="checkbox" class="mr-2" name="scopes"
                       id="scope-${scope.replace(/[^a-z0-9]/gi, "-")}" value="${scope}">
                <span>${scope}</span>
            </label>`;
        }
        return this.compile(`
        <div class="modal-dialog modal-dialog-centered modal-lg" role="document">
        <div class="modal-content">
            <div class="modal-header">
                <h7 class="page-head">
                    <span class="page-mark tone-sky"><i class="bi bi-key" aria-hidden="true"></i></span>
                    <span class="page-head-text">
                        <span class="page-head-title">{{'create access token' | i}}</span>
                    </span>
                </h7>
            </div>
            <div class="modal-body">
                <form>
                <div class="form-row">
                    <div class="form-group col-12 col-md-6">
                        <label for="tokenName" class="col-form-label-sm">{{'name' | i}}</label>
                        <input type="text" class="form-control form-control-sm" id="tokenName"
                               name="name" value="" placeholder="ci-runner"/>
                    </div>
                    <div class="form-group col-12 col-md-6">
                        <label for="tokenExpires" class="col-form-label-sm">{{'expires after' | i}}</label>
                        <input type="text" class="form-control form-control-sm" id="tokenExpires"
                               name="expires" value="720h" placeholder="720h"/>
                    </div>
                    <div class="form-group col-12">
                        <label class="col-form-label-sm">{{'scopes' | i}}</label>
                        <div>${scopeInputs}</div>
                    </div>
                </div>
                </form>
            </div>
            <div class="modal-footer">
                <button type="button" name="cancel-btn" class="btn btn-outline-dark btn-sm">
                    <i class="bi bi-x-lg" aria-hidden="true"></i>{{'cancel' | i}}
                </button>
                <button type="button" name="finish-btn" class="btn btn-outline-success btn-sm">
                    <i class="bi bi-check-lg" aria-hidden="true"></i>{{'create' | i}}
                </button>
            </div>
        </div>
        </div>`);
    }
}

export class TokensPage extends AutomationPage {
    constructor(props) {
        super(props);
        this.columns = 6;
        this.api = new TokenApi();
        this.items = [];
        this.render();
        this.loading();
    }

    template() {
        return this.layout({
            icon: "bi-key",
            title: I18N.i("api tokens"),
            description: I18N.i("token description"),
            createLabel: I18N.i("create access token"),
            head: `
                <th>${I18N.i("name")}</th>
                <th>${I18N.i("user")}</th>
                <th>${I18N.i("scopes")}</th>
                <th>${I18N.i("created")}</th>
                <th>${I18N.i("expires")}</th>`,
            table: {columns: this.columns},
            modals: `
            <div id="tokenRevealModal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true">
                <div class="modal-dialog modal-dialog-centered" role="document">
                    <div class="modal-content">
                        <div class="modal-header">
                            <h7 class="modal-title">${I18N.i("api token")}</h7>
                        </div>
                        <div class="modal-body" id="tokenReveal"></div>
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

    tableActions() {
        return [this.removalAction({
            label: "revoke",
            icon: "bi-slash-circle",
            key: "id",
            success: "token revoked",
        })];
    }

    loading() {
        this.createWid = new TokenCreateWid({id: this.createModal});
        this.createWid.onsubmit(() => {
            const data = this.createWid.data();
            if (!data.name) {
                this.fail(null, I18N.i("token name required"));
                return;
            }
            this.api.create(data, (resp) => {
                this.createWid.hide();
                this.reveal(resp);
                this.refresh();
            }, (e, reason) => this.fail(e, reason));
        });
        this.q("#refresh").on("click", () => this.refresh());
        $(this.createModal).off("show.bs.modal.automation").on("show.bs.modal.automation", () => {
            this.createWid.reset();
        });
        this.refresh();
    }

    refresh() {
        this.renderRows(this.loadingRow(this.columns));
        this.api.list((resp) => {
            this.items = (resp && resp.items) || [];
            this.renderTable();
        }, (e, reason) => {
            this.renderRows(this.emptyRow(this.columns, I18N.i("load tokens failed")));
            this.fail(e, reason);
        });
    }

    detailTitle() {
        return I18N.i("token details");
    }

    detailFields(item) {
        return [
            ["name", this.esc(item.name)],
            ["user", this.esc(item.user || "-")],
            ["scopes", (item.scopes || []).length
                ? item.scopes.map((scope) => `<span class="badge badge-info mr-1">${this.esc(scope)}</span>`).join("") : "-"],
            ["created", this.timestamp(item.createdAt) || "-"],
            ["expires", this.timestamp(item.expires) || "-"],
            ["last used", this.timestamp(item.lastUsed) || "-"],
            ["id", `<code>${this.esc(item.id)}</code>`],
        ];
    }

    detailExtra() {
        return `<div class="alert alert-info mb-0 mt-3">${I18N.i("token detail hint")}</div>`;
    }

    renderTable() {
        if (this.items.length === 0) {
            this.renderRows(this.emptyRow(this.columns, I18N.i("no access tokens")));
            return;
        }
        let html = "";
        for (const [index, item] of this.items.entries()) {
            html += `
            <tr data-detail="${index}">
                ${this.rowSelection(index, item.name)}
                <td class="font-weight-bold">${this.esc(item.name)}</td>
                <td>${this.esc(item.user || "-")}</td>
                <td>${this.esc((item.scopes || []).join(", "))}</td>
                <td>${this.timestamp(item.createdAt)}</td>
                <td>${this.timestamp(item.expires) || "-"}</td>
            </tr>`;
        }
        this.renderRows(html);
    }

    reveal(created) {
        const token = (created && created.token) || "";
        this.q("#tokenReveal").html(`
            <div class="alert alert-warning">${I18N.i("token only shown once")}</div>
            <p class="mb-2">${I18N.i("name")}: <b>${(created && created.name) || ""}</b>
               · ${I18N.i("scopes")}: <code>${(created && (created.scopes || []).join(", ")) || ""}</code></p>
            <div class="input-group input-group-sm">
                <input type="text" class="form-control" id="tokenPlain" readonly value="${token}">
                <div class="input-group-append">
                    <button class="btn btn-outline-info" type="button" id="tokenCopy">
                        <i class="bi bi-clipboard" aria-hidden="true"></i>${I18N.i("copy")}
                    </button>
                </div>
            </div>`);
        this.q("#tokenCopy").off("click").on("click", () => {
            const input = this.q("#tokenPlain")[0];
            input.select();
            try {
                if (navigator.clipboard && navigator.clipboard.writeText) {
                    navigator.clipboard.writeText(token);
                } else {
                    document.execCommand("copy");
                }
                this.done(I18N.i("copied"));
            } catch (e) {
                this.fail(e, I18N.i("copy failed"));
            }
        });
        this.q("#tokenRevealModal").modal("show");
    }
}
