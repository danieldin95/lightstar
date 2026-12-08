import {DeployKeyApi} from "../../api/automationapi.js";
import {I18N} from "../../lib/i18n.js";

// Add saved login public keys to an existing cloud-init key textarea.
export class SavedSSHKeysWid {
    constructor({parent, input, items}) {
        this.input = $(input);
        this.view = $(`<div class="input-group input-group-sm mt-2 saved-ssh-keys">
            <select class="form-control" data-saved-ssh-key aria-label="${I18N.i("saved ssh public keys")}" disabled></select>
            <div class="input-group-append">
                <button type="button" class="btn btn-outline-info" data-add-saved-key disabled>${I18N.i("add public key")}</button>
            </div>
        </div>`);
        $(parent).append(this.view);
        this.view.find("[data-add-saved-key]").on("click", () => {
            const item = this.items.find((item) => item.name === this.view.find("select").val());
            if (!item) return;
            const lines = String(this.input.val() || "").split(/\r?\n/).map((line) => line.trim()).filter(Boolean);
            const identity = (line) => line.split(/\s+/).slice(0, 2).join(" ");
            if (!lines.some((line) => identity(line) === identity(item.publicKey))) lines.push(item.publicKey);
            this.input.val(lines.join("\n")).trigger("input");
        });
        if (items) this.setItems(items);
        else this.refresh();
    }

    setItems(items) {
        this.items = (Array.isArray(items) ? items : []).filter((item) => item.type === "ssh_public_key");
        const select = this.view.find("select").empty();
        for (const item of this.items) select.append($("<option>").val(item.name).text(item.name));
        if (!this.items.length) select.append($("<option>").val("").text(I18N.i("no saved ssh public keys")));
        this.view.find("select, button").prop("disabled", !this.items.length);
    }

    refresh() {
        this.view.find("select, button").prop("disabled", true);
        new DeployKeyApi().list((response) => this.setItems(response?.items), () => {
            this.setItems([]);
            this.view.find("option").text(I18N.i("load public keys failed"));
        });
    }
}
