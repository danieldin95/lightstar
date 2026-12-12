import {AutomationPage} from "./page.js";
import {I18N} from "../../lib/i18n.js";
import {hideModal} from "../../lib/modal.js";
import {DeployKeyApi} from "../../api/automationapi.js";
import {formatTime} from "../../lib/time.js";

const escapeHtml = (value) => $("<div>").text(value == null ? "" : String(value)).html();

export class DeployKeysPage extends AutomationPage {
    constructor(props) {
        super(props);
        this.columns = 5;
        this.api = new DeployKeyApi();
        this.items = [];
        this.render();
        this.view.addClass("keys-page");
        this.loading();
    }

    template() {
        const canWrite = this.can("secret:rw");
        return this.layout({
            icon: "bi-key-fill", title: I18N.i("deploy keys"),
            description: I18N.i("deploy key description"),
            createLabel: canWrite ? I18N.i("create deploy key") : "",
            extraButtons: canWrite ? `<button type="button" class="btn btn-outline-info btn-sm" data-import-public-key
                data-toggle="modal" data-target="#importSSHKeyModal"><i class="bi bi-upload" aria-hidden="true"></i>${I18N.i("import ssh public key")}</button>` : "",
            head: `<th>${I18N.i("name")}</th><th>${I18N.i("type")}</th><th>${I18N.i("fingerprint")}</th><th>${I18N.i("created")}</th>`,
            table: {columns: this.columns},
            modals: `
                <div id="importSSHKeyModal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true"></div>
                <div id="deployKeyRevealModal" class="modal fade detail-modal" tabindex="-1" role="dialog" aria-labelledby="keyRevealTitle" aria-hidden="true">
                    <div class="modal-dialog modal-dialog-centered modal-lg" role="document">
                        <div class="modal-content">
                            <div class="modal-header"><h5 class="modal-title" id="keyRevealTitle">${I18N.i("deploy key details")}</h5></div>
                            <div class="modal-body">
                                <dl class="row mb-0 detail-fields">
                                    <dt class="col-sm-4 col-lg-3">${I18N.i("name")}</dt>
                                    <dd class="col-sm-8 col-lg-9" data-key-name></dd>
                                    <dt class="col-sm-4 col-lg-3">${I18N.i("type")}</dt>
                                    <dd class="col-sm-8 col-lg-9" data-key-type></dd>
                                    <dt class="col-sm-4 col-lg-3">${I18N.i("fingerprint")}</dt>
                                    <dd class="col-sm-8 col-lg-9"><code data-key-fingerprint></code></dd>
                                    <dt class="col-sm-4 col-lg-3">${I18N.i("created")}</dt>
                                    <dd class="col-sm-8 col-lg-9" data-key-created></dd>
                                </dl>
                                <div class="alert alert-info mt-3" data-key-instruction></div>
                                <textarea class="form-control form-control-sm" id="deployKeyPlain" rows="5" readonly aria-label="${I18N.i("ssh public key")}"></textarea>
                            </div>
                            <div class="modal-footer">
                                <button type="button" class="btn btn-outline-info btn-sm" data-key-copy><i class="bi bi-clipboard" aria-hidden="true"></i>${I18N.i("copy")}</button>
                                <a class="btn btn-outline-info btn-sm" data-key-download><i class="bi bi-download" aria-hidden="true"></i>${I18N.i("download public key")}</a>
                                <button type="button" class="btn btn-outline-dark btn-sm" data-key-close>${I18N.i("close")}</button>
                            </div>
                        </div>
                    </div>
                </div>`,
        });
    }

    tableActions() {
        const actions = [
            {label: "download public key", icon: "bi-download", enabled: (items) => items.length === 1, run: ([item]) => this.download(item)},
        ];
        if (this.can("secret:rw")) {
            actions.push(this.removalAction({success: "deploy key deleted", canForce: true, divider: true}));
        }
        return actions;
    }

    creationTemplate(importing) {
        const title = I18N.i(importing ? "import ssh public key" : "generate a deploy key");
        const id = importing ? "importSSHKeyTitle" : "generateDeployKeyTitle";
        return `<div class="modal-dialog modal-dialog-centered modal-lg" role="document">
            <div class="modal-content">
                <div class="modal-header"><h5 class="modal-title" id="${id}">${title}</h5></div>
                <div class="modal-body">
                    <form data-key-form>
                        <div class="alert alert-danger d-none" data-key-error role="alert"></div>
                        <div class="form-group">
                            <label>${I18N.i("deploy key name")}
                                <input name="name" type="text" class="form-control form-control-sm" required
                                       pattern="[a-zA-Z0-9][a-zA-Z0-9_.-]*" maxlength="64" autocomplete="off">
                            </label>
                        </div>
                        ${importing ? `<div class="form-group">
                            <label class="d-block">${I18N.i("ssh public key")}
                                <textarea name="publicKey" rows="4" class="form-control form-control-sm" required placeholder="ssh-ed25519 AAAA… user@host"></textarea>
                            </label>
                            <label>${I18N.i("public key file")}<input type="file" accept=".pub,text/plain" class="form-control-file mt-1" data-key-file></label>
                        </div>` : ""}
                        <p class="small text-muted mb-0">${I18N.i(importing ? "import public key hint" : "deploy key hint")}</p>
                        <button type="submit" class="d-none" aria-hidden="true" tabindex="-1"></button>
                    </form>
                </div>
                <div class="modal-footer">
                    <button type="button" class="btn btn-outline-dark btn-sm" data-key-cancel>${I18N.i("cancel")}</button>
                    <button type="button" class="btn btn-outline-success btn-sm" data-key-submit>${title}</button>
                </div>
            </div>
        </div>`;
    }

    loading() {
        for (const [selector, importing] of [["#createDialogModal", false], ["#importSSHKeyModal", true]]) {
            const modal = this.q(selector).html(this.creationTemplate(importing));
            modal.attr("aria-labelledby", importing ? "importSSHKeyTitle" : "generateDeployKeyTitle");
            modal.on("show.bs.modal.keys", () => {
                modal.find("form")[0].reset();
                modal.find("[data-key-error]").addClass("d-none").text("");
            });
            modal.on("hide.bs.modal.keys", (event) => {
                if (modal.data("saving")) event.preventDefault();
            });
            modal.find("[data-key-cancel]").on("click", () => hideModal(modal));
            modal.find("[data-key-submit]").on("click", () => this.createKey(modal, importing));
            modal.find("form").on("submit", (event) => { event.preventDefault(); this.createKey(modal, importing); });
            modal.find("[data-key-file]").on("change", async (event) => {
                const file = event.currentTarget.files[0];
                if (!file) return;
                if (file.size > 16384) {
                    modal.find("[data-key-error]").removeClass("d-none").text(I18N.i("public key file too large"));
                    return;
                }
                try {
                    modal.find("[name=publicKey]").val(await file.text());
                    modal.find("[data-key-error]").addClass("d-none");
                } catch {
                    modal.find("[data-key-error]").removeClass("d-none").text(I18N.i("public key file unreadable"));
                }
            });
        }
        this.q("#refresh").on("click", () => this.refresh());
        this.q("[data-table]").on("click", "[data-key-index]", (event) => this.reveal(this.items[Number(event.currentTarget.dataset.keyIndex)]));
        this.q("[data-key-close]").on("click", () => hideModal(this.q("#deployKeyRevealModal")));
        this.q("[data-key-copy]").on("click", () => this.copy());
        this.refresh();
    }

    createKey(modal, importing) {
        if (modal.data("saving") || !modal.find("form")[0].reportValidity()) return;
        const data = {name: modal.find("[name=name]").val().trim(), type: importing ? "ssh_public_key" : "ssh_deploy_key"};
        if (importing) data.publicKey = modal.find("[name=publicKey]").val().trim();
        modal.data("saving", true).find(":input").prop("disabled", true);
        modal.find("[data-key-error]").addClass("d-none");
        const finish = () => modal.data("saving", false).find(":input").prop("disabled", false);
        this.api.create(data, (created) => {
            finish();
            if (!this.view[0].isConnected) return;
            if (importing) {
                // The imported public key is already available to the user, so
                // close the dialog and confirm instead of reopening it.
                hideModal(modal);
                this.done(I18N.i("ssh public key imported"));
                this.refresh();
                return;
            }
            // A generated key pair must be shown once so it can be added to the
            // repository before the private half is locked on the server.
            modal.one("hidden.bs.modal.createdkey", () => this.reveal(created));
            hideModal(modal);
            this.refresh();
        }, (error, reason) => {
            finish();
            modal.find("[data-key-error]").removeClass("d-none").text(reason || I18N.i("request failed"));
        });
    }

    refresh() {
        this.renderRows(this.loadingRow(this.columns));
        this.api.list((response) => {
            if (!this.view[0].isConnected) return;
            this.items = Array.isArray(response?.items) ? response.items : [];
            this.renderTable();
        }, (error, reason) => {
            this.renderRows(this.emptyRow(this.columns, I18N.i("load deploy keys failed")));
            this.fail(error, reason);
        });
    }

    renderTable() {
        if (!this.items.length) {
            this.renderRows(this.emptyRow(this.columns, I18N.i("no deploy keys")));
            return;
        }
        this.renderRows(this.items.map((item, index) => `<tr data-detail="${index}">
            ${this.rowSelection(index, item.name)}
            <td><button type="button" class="btn btn-link btn-sm p-0 text-left" data-key-index="${index}">${escapeHtml(item.name)}</button></td>
            <td><span class="badge badge-${item.type === "ssh_public_key" ? "info" : "secondary"}">${I18N.i(item.type === "ssh_public_key" ? "ssh public key" : "deploy key")}</span></td>
            <td class="key-fingerprint"><code>${escapeHtml(item.fingerprint || "-")}</code></td>
            <td>${escapeHtml(formatTime(item.createdAt) || "-")}</td>
        </tr>`).join(""));
    }

    // Deploy keys are inspected through the reveal dialog, which adds the
    // public half and its download/copy actions to the plain metadata.
    openDetail(item) {
        this.reveal(item);
    }

    reveal(item) {
        if (!item) return;
        this.publicItem = item;
        this.q("[data-key-name]").text(item.name || "-");
        this.q("[data-key-type]").html(`<span class="badge badge-${item.type === "ssh_public_key" ? "info" : "secondary"}">${I18N.i(item.type === "ssh_public_key" ? "ssh public key" : "deploy key")}</span>`);
        this.q("[data-key-created]").text(formatTime(item.createdAt) || "-");
        this.q("[data-key-instruction]").text(I18N.i(item.type === "ssh_public_key" ? "import public key hint" : "deploy key instruction"));
        this.q("#deployKeyPlain").val(item.publicKey || "");
        this.q("[data-key-fingerprint]").text(item.fingerprint || "");
        this.q("[data-key-download]").attr("href", this.api.publicKeyURL(item.name)).attr("download", item.name + ".pub");
        this.q("#deployKeyRevealModal").modal("show");
    }

    download(item) {
        const anchor = $("<a>").attr("href", this.api.publicKeyURL(item.name)).attr("download", item.name + ".pub").appendTo(document.body);
        anchor[0].click();
        anchor.remove();
    }

    async copy() {
        const input = this.q("#deployKeyPlain")[0];
        try {
            if (navigator.clipboard?.writeText) await navigator.clipboard.writeText(input.value);
            else {
                input.select();
                if (!document.execCommand("copy")) throw new Error("copy failed");
            }
            this.done(I18N.i("copied"));
        } catch {
            this.fail(null, I18N.i("copy failed"));
        }
    }
}
