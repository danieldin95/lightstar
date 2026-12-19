import {Container} from "./container.js";
import {Role} from "../lib/role.js";
import {Location} from "../lib/location.js";
import {I18N} from "../lib/i18n.js";
import {UsersApi} from "../api/usersapi.js";
import {ClusterApi} from "../api/clusterapi.js";
import {UserCreateWid} from "../widget/user/usercreate.js";
import {UserEditWid} from "../widget/user/useredit.js";
import {PasswordResetWid} from "../widget/user/passwordreset.js";
import {ConfirmActionWid} from "../widget/common/confirmaction.js";
import {RowSelectionWid} from "../widget/common/rowselection.js";
import {TokensPage} from "../widget/user/tokenspage.js";

const TABS = [
    {id: "users", icon: "bi-people", label: "users"},
    {id: "tokens", icon: "bi-key", label: "access tokens"},
];

function decode(value) {
    try {
        return decodeURIComponent(value || "");
    } catch (e) {
        return String(value || "");
    }
}

// User management also owns API access tokens: the "access tokens" tab lists
// tokens for every account (or one filtered owner) and the row action opens it
// for the selected user. Tokens are always managed on the local node.
export class Users extends Container {
    // {
    //    parent: "#container",
    // }
    constructor(props) {
        super(props);
        // Routes already redirect guests; guard directly too in case this
        // container is created from somewhere else. PolarStar admits read-only
        // guest sessions, so inside its shell the fallback is the cluster view
        // rather than the node dashboard home route.
        if (!Role.isAdmin()) {
            const manager = document.documentElement.getAttribute("data-manager") === "true";
            Location.set(manager ? "/cluster" : "/");
            return;
        }
        this.current = '#index';
        this.api = new UsersApi();
        this.manager = document.documentElement.getAttribute("data-manager") === "true";
        // Manager users carry guest UUIDs; resolve them to the aggregated guest
        // names for the Assigned instances column. Node users keep the legacy
        // name/assignment display and never call the manager-only endpoint.
        this.instanceNames = new Map();
        this.users = [];
        this.signedIn = $("hyper").attr('user') || '';
        const query = (Location.query('tab') || '').trim();
        this.tab = query === "tokens" ? "tokens" : "users";
        this.userFilter = decode(Location.query('user')).trim();

        this.render();
        this.loading();
    }

    tabHref(id) {
        let href = "#/users?tab=" + id;
        const node = Location.query('node');
        if (node) {
            href += "&node=" + encodeURIComponent(node);
        }
        // Keep the owner filter while the tokens tab itself is active; other
        // tab links start from the unfiltered page.
        if (id === "tokens" && this.tab === "tokens" && this.userFilter) {
            href += "&user=" + encodeURIComponent(this.userFilter);
        }
        return href;
    }

    tokensHref(name) {
        let href = "#/users?tab=tokens&user=" + encodeURIComponent(name);
        const node = Location.query('node');
        if (node) {
            href += "&node=" + encodeURIComponent(node);
        }
        return href;
    }

    find(name) {
        return this.users.find((user) => user.name === name);
    }

    loading() {
        if (this.tab === "tokens") {
            this.loadTokens();
        } else {
            this.loadUsers();
        }
    }

    // Tokens tab: the page itself fetches the token list; the account list is
    // only needed for the create dialog's owner select and may fail silently.
    loadTokens() {
        this.title(I18N.i('access tokens'));
        this.tokenPage = new TokensPage({
            parent: this.id('#users-content'),
            embedded: true,
            local: true,
            users: [],
            user: this.userFilter,
        });
        new UsersApi({silent: true}).list((e) => {
            this.tokenPage.setUsers(this.userOptions(e && e.resp));
        }, () => {
            // The owner select stays hidden; tokens can still be listed and
            // revoked, and a new token falls back to the signed-in caller.
        });
    }

    userOptions(resp) {
        return this.normalize(resp).map((user) => ({name: user.name, type: user.type}));
    }

    loadUsers() {
        this.title(I18N.i('users'));
        $(this.id('#users-content')).html(this.usersTemplate());

        let createWid = new UserCreateWid({id: this.id('#createUserModal')});
        createWid.onsubmit(() => {
            this.api.create(createWid.data(), () => {
                createWid.hide();
                this.selection.clear();
                this.refresh();
            });
        });

        let editWid = new UserEditWid({id: this.id('#editUserModal')});
        editWid.onsubmit(() => {
            this.api.update(editWid.userName(), editWid.data(), () => {
                editWid.hide();
                this.selection.clear();
                this.refresh();
            });
        });

        let resetWid = new PasswordResetWid({id: this.id('#resetPasswordModal')});
        resetWid.onsubmit(() => {
            this.api.resetPassword(resetWid.userName(), resetWid.data(), () => {
                resetWid.hide();
                this.selection.clear();
                this.refresh();
            });
        });

        this.selection = new RowSelectionWid({
            id: this.id(),
            change: (e) => this.updateSelection(e.store),
        });
        this.updateSelection([]);

        $(this.id('#edit')).off('click').on('click', () => {
            let store = this.selection.store;
            if (store.length !== 1) {
                return;
            }
            let user = this.find(store[0]);
            if (!user) {
                return;
            }
            editWid.setUser(user);
            $(this.id('#editUserModal')).modal('show');
        });
        $(this.id('#reset')).off('click').on('click', () => {
            let store = this.selection.store;
            if (store.length !== 1) {
                return;
            }
            let user = this.find(store[0]);
            if (!user) {
                return;
            }
            resetWid.setUser(user);
            $(this.id('#resetPasswordModal')).modal('show');
        });
        $(this.id('#tokens')).off('click').on('click', () => {
            let store = this.selection.store;
            if (store.length !== 1) {
                return;
            }
            this.selection.clear();
            window.location.hash = this.tokensHref(store[0]);
        });
        $(this.id('#delete')).off('click').on('click', () => {
            let names = this.selection.store.slice();
            if (names.length === 0) {
                return;
            }
            new ConfirmActionWid({
                id: this.id('#confirmActionModal'),
                action: "remove",
                name: names.join(", "),
                message: "remove",
            }).onsubmit(() => {
                this.removeUsers(names);
            });
            $(this.id('#confirmActionModal')).modal('show');
        });

        $(this.id('#filter')).off('input').on('input', (e) => {
            this.filter($(e.currentTarget).val() || '');
        });
        $(this.id('#refresh')).off('click').on('click', () => this.refresh());

        this.refresh();
    }

    // Toolbar buttons are driven by the current selection: edit/reset/tokens
    // need exactly one row, the Actions menu needs at least one.
    updateSelection(store) {
        let count = Array.isArray(store) ? store.length : 0;
        let edit = $(this.id('#edit'));
        let reset = $(this.id('#reset'));
        let tokens = $(this.id('#tokens'));
        let more = $(this.id('#more'));
        edit.prop('disabled', count !== 1)
            .attr('aria-disabled', count !== 1)
            .attr('title', count === 1 ? I18N.i('edit user') : I18N.i('select one to edit'));
        reset.prop('disabled', count !== 1)
            .attr('aria-disabled', count !== 1)
            .attr('title', count === 1 ? I18N.i('reset password') : I18N.i('select one to reset'));
        tokens.prop('disabled', count !== 1)
            .attr('aria-disabled', count !== 1)
            .attr('title', count === 1 ? I18N.i('access tokens') : I18N.i('select one for tokens'));
        let enough = count >= 1;
        more.prop('disabled', !enough)
            .attr('aria-disabled', !enough)
            .attr('title', enough
                ? `${I18N.i('actions')} (${I18N.i('selected count').replace('{count}', String(count))})`
                : I18N.i('select at least one'));
    }

    // Delete one or many users sequentially; failures are already surfaced
    // as toasts by UsersApi, and the list is refreshed afterwards.
    removeUsers(names) {
        let pending = names.slice();
        let next = () => {
            if (pending.length === 0) {
                this.selection.clear();
                this.refresh();
                return;
            }
            let name = pending.shift();
            this.api.remove(name, () => next(), () => next());
        };
        next();
    }

    normalize(resp) {
        let items = [];
        if (Array.isArray(resp)) {
            items = resp;
        } else if (resp && Array.isArray(resp.items)) {
            items = resp.items;
        }
        return items.map((user) => {
            let instances = Array.isArray(user.instances) ? user.instances.slice() : [];
            // Manager assignments are guest UUIDs; show the guest name.
            // Unresolvable/deleted UUIDs keep the raw id rather than vanishing.
            const labels = instances.map((id) => {
                const key = String(id || "");
                return this.instanceNames.get(key) || key;
            });
            let preview = labels.slice(0, 2).join(", ");
            if (labels.length > 2) {
                preview += "…";
            }
            const titles = labels.map((label, index) =>
                label !== instances[index] ? `${label} (${instances[index]})` : label);
            return {
                name: user.name || "",
                type: user.type === "admin" ? "admin" : "guest",
                instances: instances,
                // A missing list is the legacy name-prefixed ownership model.
                legacy: !Array.isArray(user.instances),
                instancesCount: instances.length,
                instancesPreview: preview,
                instancesText: titles.join(", "),
                search: [user.name, user.type, instances.join(" "), labels.join(" ")]
                    .join(" ").toLowerCase(),
            };
        });
    }

    refresh() {
        if (this.selection) {
            this.selection.clear();
        }
        $(this.id('#display-table')).html(`
            <tr><td colspan="4" class="text-center text-muted">Loading...</td></tr>`);
        const loadUsers = () => this.api.list(this, (e) => {
            this.users = this.normalize(e && e.resp);
            this.renderTable(this.users);
            this.selection.refresh();
            this.filter($(this.id('#filter')).val() || '');
        }, (err) => {
            this.renderError(err);
        });
        if (!this.manager) {
            loadUsers();
            return;
        }
        // Resolve guest UUIDs before rendering the table. A failed/partial list
        // falls back to the raw UUIDs so the account list still loads.
        new ClusterApi({silent: true}).instances((resp) => {
            const items = (resp && Array.isArray(resp.items)) ? resp.items : [];
            this.instanceNames = new Map(items
                .filter((item) => item && item.uuid)
                .map((item) => [String(item.uuid), String(item.name || item.uuid)]));
            loadUsers();
        }, () => {
            this.instanceNames = new Map();
            loadUsers();
        });
    }

    renderTable(items) {
        let rows;
        if (items.length === 0) {
            rows = this.compile(`
            <tr><td colspan="4" class="text-center text-muted">{{'no users' | i}}</td></tr>`);
        } else {
            rows = this.compile(`
            {{each items v}}
            <tr class="js-user-row" data-search="{{v.search}}">
                <td>
                    <input id="on-one" type="checkbox" data="{{v.name}}"
                           aria-label="{{'select user' | i}}"
                           {{if v.name === signedIn}}disabled title="{{'cannot modify your own account' | i}}"{{/if}}>
                </td>
                <td class="cell-user-name">
                    {{v.name}}{{if v.name === signedIn}} <span class="user-you-badge">{{'you' | i}}</span>{{/if}}
                </td>
                <td>
                    {{if v.type === "admin"}}
                    <span class="user-role-badge is-admin">{{'administrator' | i}}</span>
                    {{else}}
                    <span class="user-role-badge is-guest">{{'guest role' | i}}</span>
                    {{/if}}
                </td>
                <td class="cell-instances">
                    {{if v.type === "admin"}}
                    <span class="text-muted">{{'all instances' | i}}</span>
                    {{else if v.legacy}}
                    <span class="user-instance-preview" title="{{'legacy assignment' | i}}">{{'legacy assignment' | i}}</span>
                    {{else}}
                    <span class="user-instance-count">{{v.instancesCount}}</span>
                    {{if v.instancesPreview}}
                    <span class="user-instance-preview" title="{{v.instancesText}}">{{v.instancesPreview}}</span>
                    {{/if}}
                    {{/if}}
                </td>
            </tr>
            {{/each}}
            <tr id="user-filter-empty" class="d-none">
                <td colspan="4" class="text-center text-muted">{{'no matching users' | i}}</td>
            </tr>`, {items: items, signedIn: this.signedIn});
        }
        $(this.id('#display-table')).html(rows);
    }

    filter(value) {
        let needle = String(value || "").trim().toLowerCase();
        let visible = 0;
        let rows = $(this.id('#display-table')).find('tr.js-user-row');
        rows.each((i, el) => {
            let hay = ($(el).attr('data-search') || '').toLowerCase();
            let show = !needle || hay.indexOf(needle) >= 0;
            $(el).toggleClass('d-none', !show);
            if (show) {
                visible++;
            }
        });
        $(this.id('#user-filter-empty')).toggleClass('d-none', visible > 0 || rows.length === 0);
        if (this.selection) {
            this.selection.clear();
        }
    }

    renderError(err) {
        let message = "";
        if (err) {
            message = err.responseText || err.statusText || "";
        }
        message = String(message || "").trim();
        let code = message ? `<code>${$("<div>").text(message).html()}</code>` : "";
        $(this.id('#display-table')).html(this.compile(`
            <tr><td colspan="4" class="text-center">
                <span class="text-danger">
                    <i class="bi bi-exclamation-triangle" aria-hidden="true"></i>
                    {{'failed to load users' | i}}
                </span>
                ${code}
            </td></tr>`));
    }

    // Tab shell: one card with the page head, the users/access-tokens subnav and
    // the #users-content mount point. Tab links keep node= in the hash.
    template() {
        let tabs = "";
        for (const tab of TABS) {
            const active = tab.id === this.tab;
            tabs += `
            <a class="devices-tab${active ? " is-active" : ""}" data-user-tab="${tab.id}"
               href="${this.tabHref(tab.id)}" role="tab" aria-selected="${active ? "true" : "false"}">
                <i class="bi ${tab.icon}" aria-hidden="true"></i>
                <span>${I18N.i(tab.label)}</span>
            </a>`;
        }
        const tokens = this.tab === "tokens";
        const title = tokens ? I18N.i("access tokens") : I18N.i("users");
        const description = tokens ? I18N.i("token description") : I18N.i("manage users and instance access");
        const icon = tokens ? "bi-key" : "bi-people";
        const tone = tokens ? "tone-sky" : "tone-brand";
        return this.compile(`
        <div id="index">
        <div id="users" class="card shadow users-page">
            <div class="card-header">
                <div class="page-head">
                    <span class="page-mark ${tone}"><i class="bi ${icon}" aria-hidden="true"></i></span>
                    <span class="page-head-text">
                        <span class="page-head-title">${title}</span>
                        <span class="page-head-desc">${description}</span>
                    </span>
                </div>
            </div>
            <div class="devices-subnav" role="tablist">${tabs}</div>
            <div class="devices-content" id="users-content"></div>
        </div>
        </div>`);
    }

    // Users tab body: the original user list, toolbar and dialogs now live
    // inside #users-content so the subnav can switch to the tokens tab.
    usersTemplate() {
        return this.compile(`
        <div class="card-body">
            <div class="row card-body-hdl">
                <div class="col-auto mr-auto">
                    <button id="create" type="button" class="btn btn-outline-info btn-sm"
                            data-toggle="modal" data-target="#createUserModal">
                        <i class="bi bi-person-plus" aria-hidden="true"></i>{{'create user' | i}}
                    </button>
                    <button id="edit" type="button" class="btn btn-outline-dark btn-sm" disabled
                            title="{{'select one to edit' | i}}">
                        <i class="bi bi-pencil" aria-hidden="true"></i>{{'edit' | i}}
                    </button>
                    <button id="reset" type="button" class="btn btn-outline-dark btn-sm" disabled
                            title="{{'select one to reset' | i}}">
                        <i class="bi bi-key" aria-hidden="true"></i>{{'reset password' | i}}
                    </button>
                    <button id="tokens" type="button" class="btn btn-outline-dark btn-sm" disabled
                            title="{{'select one for tokens' | i}}">
                        <i class="bi bi-key-fill" aria-hidden="true"></i>{{'access tokens' | i}}
                    </button>
                    <button id="more" type="button" class="btn btn-outline-dark btn-sm dropdown-toggle"
                            data-toggle="dropdown" aria-haspopup="true" aria-expanded="false" disabled
                            title="{{'select at least one' | i}}">
                        <i class="bi bi-three-dots" aria-hidden="true"></i>{{'actions' | i}}
                    </button>
                    <div name="btn-more" class="dropdown-menu">
                        <a id="delete" class="dropdown-item" href="javascript:void(0)"
                           title="{{'delete user' | i}}">
                            <i class="bi bi-trash" aria-hidden="true"></i>{{'delete user' | i}}
                        </a>
                    </div>
                </div>
                <div class="col-auto list-toolbar-right">
                    <div class="list-filter">
                        <i class="bi bi-search" aria-hidden="true"></i>
                        <input id="filter" type="search" class="form-control form-control-sm"
                               autocomplete="off" placeholder="{{'filter users' | i}}"
                               aria-label="{{'filter users' | i}}">
                    </div>
                    <button id="refresh" type="button" class="btn btn-outline-dark btn-sm">
                        <i class="bi bi-arrow-clockwise" aria-hidden="true"></i>{{'refresh' | i}}
                    </button>
                </div>
            </div>
            <div class="card-body-tbl">
                <table class="table table-striped">
                    <thead>
                    <tr>
                        <th>
                            <input id="on-all" type="checkbox" aria-label="{{'select all users' | i}}">
                        </th>
                        <th>{{'name' | i}}</th>
                        <th>{{'role' | i}}</th>
                        <th>{{'assigned instances' | i}}</th>
                    </tr>
                    </thead>
                    <tbody id="display-table">
                    <tr><td colspan="4" class="text-center text-muted">Loading...</td></tr>
                    </tbody>
                </table>
            </div>
        </div>
        <div id="modals">
            <div id="createUserModal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true"></div>
            <div id="editUserModal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true"></div>
            <div id="resetPasswordModal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true"></div>
            <div id="confirmActionModal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true"></div>
        </div>`);
    }
}
