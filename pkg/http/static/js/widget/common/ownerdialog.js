import {I18N} from "../../lib/i18n.js";
import {Permission} from "../../lib/permission.js";
import {hideModal} from "../../lib/modal.js";

// Shared "Set owner & visibility" dialog used by every PolarStar resource
// page. Owner reassignment remains administrator-only; changing the
// public/private visibility of a resource the caller can already manage is
// available to owner-scoped tokens too.
let modal = null;
let active = null;
let usersLoaded = false;
let usersRequested = false;
let userNames = [];

function ensureModal() {
    if (modal && modal.length && document.body.contains(modal[0])) {
        return modal;
    }
    modal = $(`
        <div id="owner-modal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true">
            <div class="modal-dialog modal-dialog-centered" role="document">
                <div class="modal-content">
                    <div class="modal-header">
                        <h5 class="modal-title">
                            <i class="bi bi-person-badge mr-1" aria-hidden="true"></i>
                            <span data-owner-title></span>
                        </h5>
                        <button type="button" class="close" data-dismiss="modal"
                                aria-label="${I18N.i("cancel")}"><span aria-hidden="true">&times;</span></button>
                    </div>
                    <div class="modal-body">
                        <div class="owner-resource-card">
                            <div class="owner-resource-name" id="owner-guest-name"></div>
                            <div class="owner-resource-context" id="owner-guest-node"></div>
                        </div>
                        <div class="form-group">
                            <label for="owner-input">${I18N.i("owner")}</label>
                            <input id="owner-input" type="text" class="form-control form-control-sm"
                                   autocomplete="off" list="owner-users" placeholder="${I18N.i("owner")}">
                            <datalist id="owner-users"></datalist>
                            <small class="form-text text-muted" data-owner-hint></small>
                        </div>
                        <div class="form-group mb-0">
                            <label class="d-block">${I18N.i("visibility")}</label>
                            <div class="owner-visibility-options" role="radiogroup" aria-label="${I18N.i("visibility")}">
                                <label class="owner-visibility-option" data-owner-visibility-option>
                                    <input type="radio" name="owner-visibility" value="private"
                                           id="owner-visibility-private">
                                    <span class="owner-visibility-body">
                                        <span class="owner-visibility-title">
                                            <i class="bi bi-lock" aria-hidden="true"></i>${I18N.i("private")}
                                        </span>
                                        <span class="owner-visibility-hint">${I18N.i("visibility private hint")}</span>
                                    </span>
                                </label>
                                <label class="owner-visibility-option" data-owner-visibility-option>
                                    <input type="radio" name="owner-visibility" value="public"
                                           id="owner-visibility-public">
                                    <span class="owner-visibility-body">
                                        <span class="owner-visibility-title">
                                            <i class="bi bi-globe" aria-hidden="true"></i>${I18N.i("public")}
                                        </span>
                                        <span class="owner-visibility-hint">${I18N.i("visibility public hint")}</span>
                                    </span>
                                </label>
                            </div>
                        </div>
                    </div>
                    <div class="modal-footer">
                        <button type="button" class="btn btn-outline-dark btn-sm"
                                data-dismiss="modal">${I18N.i("cancel")}</button>
                        <button id="owner-save" type="button" class="btn btn-outline-info btn-sm">
                            <i class="bi bi-check-lg" aria-hidden="true"></i>${I18N.i("save")}
                        </button>
                    </div>
                </div>
            </div>
        </div>`);
    modal.appendTo(document.body);
    modal.on("click.ownerdialog", "#owner-save", () => submit());
    modal.on("keydown.ownerdialog", "#owner-input", (e) => {
        if (e.key === "Enter") {
            e.preventDefault();
            submit();
        }
    });
    modal.on("change.ownerdialog", "[name=owner-visibility]", () => syncVisibility());
    modal.on("hidden.bs.modal.ownerdialog", () => {
        active = null;
        modal.find("#owner-save").prop("disabled", false);
    });
    return modal;
}

function syncVisibility() {
    const selected = modal.find("[name=owner-visibility]:checked").val() || "private";
    modal.find("[data-owner-visibility-option]").each(function () {
        $(this).toggleClass("is-checked", $(this).find("[name=owner-visibility]").val() === selected);
    });
}

function fillUsers() {
    const list = modal.find("#owner-users").empty();
    for (const name of userNames) {
        list.append(new Option(name, name));
    }
}

function loadUsers() {
    if (!Permission.has("admin")) {
        modal.find("#owner-users").empty();
        return;
    }
    if (usersLoaded) {
        fillUsers();
        return;
    }
    if (usersRequested) {
        return;
    }
    usersRequested = true;
    $.ajax({url: "/api/user", dataType: "json", cache: false}).done((resp) => {
        usersLoaded = true;
        userNames = (resp && Array.isArray(resp.items) ? resp.items : [])
            .filter((item) => item && item.name)
            .map((item) => String(item.name));
        fillUsers();
    }).fail(() => {
        usersRequested = false;
    });
}

function submit() {
    const options = active;
    if (!options || modal.find("#owner-save").prop("disabled")) {
        return;
    }
    const owner = String(modal.find("#owner-input").val() || "").trim();
    const publicValue = modal.find("[name=owner-visibility]:checked").val() === "public";
    modal.find("#owner-save").prop("disabled", true);
    options.onSubmit(owner, publicValue, () => {
        if (!modal) {
            return;
        }
        modal.find("#owner-save").prop("disabled", false);
        hideModal(modal);
        if (typeof options.onSuccess === "function") {
            options.onSuccess();
        }
    }, (err) => {
        if (!modal) {
            return;
        }
        modal.find("#owner-save").prop("disabled", false);
        if (typeof options.onError === "function") {
            options.onError(err);
        }
    });
}

export class OwnerDialog {
    // target: {name, node, owner, public, kind}
    // options: {onSubmit(owner, publicValue, done, fail), onSuccess, onError}
    static open(target, options) {
        modal = ensureModal();
        target = target || {};
        options = options || {};
        active = options;
        modal.find("[data-owner-title]").text(I18N.i("set owner and visibility"));
        modal.find("#owner-guest-name").text(target.name || target.uuid || target.id || "");
        const context = [];
        if (target.node) {
            context.push(`${I18N.i("node")} ${target.node}`);
        }
        if (target.kind) {
            context.push(I18N.i(target.kind) || target.kind);
        }
        modal.find("#owner-guest-node").text(context.join(" · "));
        const owner = String(target.owner == null ? "" : target.owner).trim();
        const canAssign = Permission.has("admin");
        const input = modal.find("#owner-input");
        input.val(owner === "—" ? "" : owner)
            .prop("readonly", !canAssign)
            .toggleClass("text-muted", !canAssign)
            .attr("aria-readonly", String(!canAssign));
        modal.find("[data-owner-hint]").text(I18N.i(canAssign ? "owner hint" : "owner locked hint"));
        const isPublic = target.public === true;
        modal.find(`[name=owner-visibility][value="${isPublic ? "public" : "private"}"]`)
            .prop("checked", true);
        syncVisibility();
        if (canAssign) {
            loadUsers();
        } else {
            modal.find("#owner-users").empty();
        }
        modal.find("#owner-save").prop("disabled", false);
        modal.modal("show");
    }

    static close() {
        if (modal) {
            hideModal(modal);
        }
    }
}
