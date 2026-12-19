import {AutomationPage} from "../automation/page.js";
import {I18N} from "../../lib/i18n.js";
import {Permission} from "../../lib/permission.js";
import {FormModalWid} from "../form/formmodal.js";
import {Location} from "../../lib/location.js";
import {TokenApi} from "../../api/automationapi.js";

// Create dialog shared by the standalone Automation Center page (kept as a
// compatibility shim) and the user manager's embedded Access Tokens tab.
// The owner select is only rendered when the caller supplies a user list; an
// administrator may still create a token for themselves without one.
class TokenCreateWid extends FormModalWid {
    constructor(props) {
        super(props);
        this.selfService = props.selfService === true;
        this.users = [];
        this.lockedUser = "";
        // Guest self-service lists only the caller's own account and only the
        // presets the caller may mint (the server enforces the same limits).
        this.groups = this.selfService ? Permission.ownTokenGroups() : Permission.GROUPS;
        this.render();
        this.loading();
    }

    loading() {
        super.loading();
        // The selected owner decides whether the cluster write preset applies.
        this.view.off("change.tokenowner").on("change.tokenowner", "select[name='user']",
            () => this.applyOwnerGroups());
    }

    setOwners(users, lockedUser) {
        this.users = this.selfService ? [] : (Array.isArray(users) ? users : []);
        this.lockedUser = String(lockedUser || "").trim();
        this.populateOwners();
    }

    // Rebuild the owner options on every open so a user list loaded after the
    // page rendered is picked up, while the locked filter always wins.
    populateOwners() {
        const group = this.view.find("[data-owner-group]");
        const select = this.view.find("select[name='user']");
        if (this.selfService) {
            // The page is bound to the signed-in guest; the hidden select still
            // carries the owner for ownerName()/data().
            group.addClass("d-none");
            select.empty().prop("disabled", true);
            if (this.lockedUser) {
                select.append($("<option>").val(this.lockedUser).text(this.lockedUser))
                    .val(this.lockedUser);
            }
            this.applyOwnerGroups();
            return;
        }
        if (!this.users.length && !this.lockedUser) {
            group.addClass("d-none");
            select.empty().prop("disabled", true);
            // The signed-in administrator is the implicit owner: keep every
            // preset and drop the guest hint.
            this.applyOwnerGroups();
            return;
        }
        group.removeClass("d-none");
        select.empty();
        const names = [];
        if (this.lockedUser) {
            // A page-level filter pins the dialog to that owner; showing the
            // other accounts would only invite a locked, misleading choice.
            names.push(this.lockedUser);
        } else {
            for (const user of this.users) {
                if (user && user.name && names.indexOf(user.name) < 0) {
                    names.push(user.name);
                }
            }
        }
        for (const name of names) {
            select.append($("<option>").val(name).text(name));
        }
        const selected = this.lockedUser || this.defaultOwner(names);
        if (selected) {
            select.val(selected);
        }
        // A page-level filter always locks the owner, even when the account
        // list later loads more names.
        select.prop("disabled", !!this.lockedUser || names.length < 2);
        // The owner list may have loaded after the dialog rendered, so resolve
        // the role here instead of only when the select changes.
        this.applyOwnerGroups();
    }

    // The owner select (or the page-level filter) names the token owner.
    ownerName() {
        return this.lockedUser || String(this.view.find("select[name='user']").val() || "").trim();
    }

    // Account types are admin or guest. A named owner whose role is unknown
    // (the account list has not loaded yet, failed to load, or lists a type
    // other than admin) fails closed as a guest so Cluster · read/write is not
    // offered; an empty owner means the signed-in administrator.
    ownerType() {
        const name = this.ownerName();
        if (!name) {
            return "";
        }
        const user = this.users.find((item) => item && item.name === name);
        const type = user ? String(user.type || "").trim().toLowerCase() : "";
        return type === "admin" ? "admin" : "guest";
    }

    // Guests may not hold Cluster · read/write: hide the preset row, clear a
    // previously checked box so it cannot be submitted, and explain the limit.
    applyOwnerGroups() {
        const self = this.selfService;
        const guest = !self && Permission.isGuestTokenOwner(this.ownerType());
        const row = this.view.find('[data-token-group-row="cluster-write"]');
        row.toggleClass("d-none", guest || self);
        if (guest || self) {
            row.find("input[name='scopes'][value='cluster-write']").prop("checked", false);
        }
        this.view.find("[data-token-guest-hint]").toggleClass("d-none", !guest);
        this.view.find("[data-token-self-hint]").toggleClass("d-none", !self);
        this.view.find("[data-token-self-empty]").toggleClass("d-none", !(self && !this.groups.length));
        if (self) {
            // A fine-scope token with no fully held preset cannot clone its
            // scopes through this group-based dialog; it would send an empty
            // scope list, which the server defaults to cluster:r and rejects.
            this.view.find("[name=finish-btn]").prop("disabled", this.groups.length === 0);
        }
    }

    defaultOwner(names) {
        const signedIn = ($("hyper").attr("user") || "").trim();
        if (signedIn && names.indexOf(signedIn) >= 0) {
            return signedIn;
        }
        const admin = this.users.find((user) => user && user.type === "admin");
        if (admin && names.indexOf(admin.name) >= 0) {
            return admin.name;
        }
        return names.length ? names[0] : "";
    }

    reset() {
        const form = this.view.find("form")[0];
        if (form && typeof form.reset === "function") {
            form.reset();
        }
        if (this.selfService) {
            this.view.find("input[name='scopes']").prop("checked", false);
            // Default to the usual runner preset when this token may mint it,
            // otherwise to the first available preset.
            const preferred = this.groups.indexOf("env-automation") >= 0
                ? "env-automation" : (this.groups[0] || "");
            if (preferred) {
                this.view.find(`input[name='scopes'][value='${preferred}']`).prop("checked", true);
            }
        } else {
            // instance-write covers creating and operating guests, the usual CI preset.
            this.view.find("input[name='scopes'][value='instance-write']").prop("checked", true);
        }
        this.populateOwners();
    }

    data() {
        const scopes = [];
        this.view.find("input[name='scopes']:checked").each(function () {
            scopes.push($(this).val());
        });
        // Defense in depth: a hidden preset must never travel in the create
        // body even if a box was checked before the owner changed.
        const allowed = this.selfService
            ? Permission.ownTokenGroups()
            : Permission.tokenGroupsForOwner(this.ownerType());
        return {
            name: (this.view.find("input[name='name']").val() || "").trim(),
            user: this.ownerName(),
            scopes: scopes.filter((scope) => allowed.indexOf(scope) >= 0),
            expires: (this.view.find("input[name='expires']").val() || "").trim(),
        };
    }

    template() {
        let groupInputs = "";
        for (const group of this.groups) {
            const scopes = Permission.groupScopes(group).join(", ");
            groupInputs += `
            <div class="form-group col-12 col-md-6" data-token-group-row="${group}">
                <label class="d-flex align-items-start mb-0" for="tokenGroup-${group}"
                       title="${Permission.groupDescription(group)}">
                    <input type="checkbox" class="mr-2 mt-1" name="scopes"
                           id="tokenGroup-${group}" value="${group}">
                    <span>
                        <span class="d-block">${Permission.groupLabel(group)}</span>
                        <small class="form-text text-muted mt-0">${scopes}</small>
                    </span>
                </label>
            </div>`;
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
                    <div class="form-group col-12 col-md-6" data-owner-group>
                        <label for="tokenOwner" class="col-form-label-sm">{{'token owner' | i}}</label>
                        <select class="form-control form-control-sm" id="tokenOwner" name="user"></select>
                    </div>
                    <div class="form-group col-12 col-md-6">
                        <label for="tokenExpires" class="col-form-label-sm">{{'expires after' | i}}</label>
                        <input type="text" class="form-control form-control-sm" id="tokenExpires"
                               name="expires" value="720h" placeholder="720h"/>
                    </div>
                    <div class="form-group col-12">
                        <label class="col-form-label-sm">{{'permission groups' | i}}</label>
                        <div class="form-row">${groupInputs}</div>
                        <small class="form-text text-muted">{{'permission group hint' | i}}</small>
                        <small class="form-text text-warning d-none" data-token-guest-hint
                               role="note">{{'token guest group hint' | i}}</small>
                        <small class="form-text text-muted d-none" data-token-self-hint
                               role="note">{{'token self service hint' | i}}</small>
                        <small class="form-text text-warning d-none" data-token-self-empty
                               role="note">{{'token self service no groups' | i}}</small>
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

// Access tokens live in the user manager (#/users?tab=tokens) but the standalone
// page URL is kept working through widget/automation/tokenspage.js.
export class TokensPage extends AutomationPage {
    // {
    //   parent: "#tasks",
    //   embedded: true,          // render the card body only, no page header
    //   local: true,             // always use the local node token API
    //   users: [{name, type}],   // owners for the create dialog
    //   user: "alice",           // optional owner filter
    // }
    constructor(props) {
        super(props);
        this.columns = 6;
        this.embedded = props.embedded === true;
        this.local = props.local === true;
        this.selfService = props.selfService === true;
        this.owner = String(props.owner || ($("hyper").attr("user") || "")).trim();
        this.users = Array.isArray(props.users) ? props.users : [];
        this.user = String(props.user || "").trim();
        if (this.selfService) {
            // Self-service always lists the signed-in guest's own tokens; the
            // owner filter and account list are not exposed.
            this.user = "";
            this.users = this.owner ? [{name: this.owner, type: "guest"}] : [];
        }
        this.api = new TokenApi({local: this.local});
        this.items = [];
        this.render();
        this.loading();
    }

    // The user manager loads its user list asynchronously; refresh the owner
    // options once it arrives without re-fetching the tokens.
    setUsers(users) {
        if (this.selfService) {
            return;
        }
        this.users = Array.isArray(users) ? users : [];
        this.createWid?.setOwners(this.users, this.user);
    }

    template() {
        return this.layout({
            icon: "bi-key",
            title: I18N.i(this.selfService ? "access tokens" : "api tokens"),
            description: I18N.i(this.selfService ? "token self service description" : "token description"),
            createLabel: I18N.i("create access token"),
            extraButtons: this.filterButtons(),
            head: `
                <th>${I18N.i("name")}</th>
                <th>${I18N.i("user")}</th>
                <th>${I18N.i("permission groups")}</th>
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
                            <button type="button" name="cancel-btn" class="btn btn-outline-dark btn-sm"
                                    data-dismiss="modal">
                                ${I18N.i("close")}
                            </button>
                        </div>
                    </div>
                </div>
            </div>`,
        });
    }

    // Show which owner narrows the list and offer a one-click way back to all
    // tokens. The clear action reloads the page through its hash so the user
    // manager can drop the filter from the deep link as well.
    filterButtons() {
        if (this.selfService || !this.user) {
            return "";
        }
        return `
            <span class="badge badge-info align-self-center mr-2" data-token-user-filter
                  title="${I18N.i("tokens for user", this.esc(this.user))}">
                <i class="bi bi-person" aria-hidden="true"></i>
                ${I18N.i("tokens for user", this.esc(this.user))}
            </span>
            <button id="showAllTokens" type="button" class="btn btn-outline-dark btn-sm"
                    title="${I18N.i("clear filter")}">
                <i class="bi bi-x-lg" aria-hidden="true"></i>${I18N.i("all users")}
            </button>`;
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
        this.createWid = new TokenCreateWid({id: this.createModal, selfService: this.selfService});
        this.createWid.setOwners(this.users, this.selfService ? this.owner : this.user);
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
        this.q("#showAllTokens").on("click", () => this.clearFilter());
        $(this.createModal).off("show.bs.modal.tokens").on("show.bs.modal.tokens", () => {
            this.createWid.reset();
        });
        this.refresh();
    }

    clearFilter() {
        if (this.selfService || !this.user) {
            return;
        }
        if (this.embedded) {
            // Drop user= but keep tab=/node= so the user manager re-renders
            // the unfiltered Access Tokens tab.
            Location.replace("user", "");
            return;
        }
        this.user = "";
        this.refresh();
    }

    refresh() {
        this.renderRows(this.loadingRow(this.columns));
        this.api.list(this.selfService ? "" : this.user, (resp) => {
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

    // Groups are reported by the API; older responses only carry fine scopes,
    // so derive the presets from the complete scope sets as a fallback.
    tokenGroups(item) {
        if (!item) {
            return [];
        }
        if (Array.isArray(item.groups) && item.groups.length) {
            return item.groups.slice();
        }
        return Permission.deriveGroups(item.scopes || []);
    }

    groupBadges(item) {
        const groups = this.tokenGroups(item);
        if (!groups.length) {
            return "-";
        }
        return groups.map((group) =>
            `<span class="badge badge-info mr-1" data-token-group="${this.esc(group)}" title="${this.esc(Permission.groupLabel(group))} (${this.esc(group)})">${this.esc(Permission.groupShortLabel(group))}</span>`).join("");
    }

    detailFields(item) {
        return [
            ["name", this.esc(item.name)],
            ["user", this.esc(item.user || "-")],
            ["permission groups", this.groupBadges(item)],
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
            const message = this.user ? I18N.i("no matching tokens") : I18N.i("no access tokens");
            this.renderRows(this.emptyRow(this.columns, message));
            return;
        }
        let html = "";
        for (const [index, item] of this.items.entries()) {
            html += `
            <tr data-detail="${index}">
                ${this.rowSelection(index, item.name)}
                <td class="font-weight-bold">${this.esc(item.name)}</td>
                <td>${this.esc(item.user || "-")}</td>
                <td>${this.groupBadges(item)}</td>
                <td>${this.timestamp(item.createdAt)}</td>
                <td>${this.timestamp(item.expires) || "-"}</td>
            </tr>`;
        }
        this.renderRows(html);
    }

    reveal(created) {
        const token = (created && created.token) || "";
        const groups = this.tokenGroups(created);
        const groupText = groups.map((group) =>
            `${Permission.groupShortLabel(group)} (${group})`).join(", ");
        this.q("#tokenReveal").html(`
            <div class="alert alert-warning">${I18N.i("token only shown once")}</div>
            <p class="mb-2">${I18N.i("name")}: <b>${(created && created.name) || ""}</b>
               · ${I18N.i("permission groups")}: <code>${this.esc(groupText) || "-"}</code>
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
