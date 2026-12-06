import {Container} from "./container.js";
import {Role} from "../lib/role.js";
import {Location} from "../lib/location.js";
import {I18N} from "../lib/i18n.js";
import {UsersApi} from "../api/usersapi.js";
import {UserCreateWid} from "../widget/user/usercreate.js";
import {UserEditWid} from "../widget/user/useredit.js";
import {PasswordResetWid} from "../widget/user/passwordreset.js";
import {ConfirmActionWid} from "../widget/common/confirmaction.js";
import {RowSelectionWid} from "../widget/common/rowselection.js";

export class Users extends Container {
    // {
    //    parent: "#container",
    // }
    constructor(props) {
        super(props);
        // Routes already redirect guests; guard directly too in case this
        // container is created from somewhere else.
        if (!Role.isAdmin()) {
            Location.set("/");
            return;
        }
        this.current = '#index';
        this.api = new UsersApi();
        this.users = [];
        this.signedIn = $("hyper").attr('user') || '';

        this.render();
        this.loading();
    }

    find(name) {
        return this.users.find((user) => user.name === name);
    }

    loading() {
        this.title(I18N.i('users'));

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

    // Toolbar buttons are driven by the current selection: edit/reset need
    // exactly one row, the Actions menu needs at least one.
    updateSelection(store) {
        let count = Array.isArray(store) ? store.length : 0;
        let edit = $(this.id('#edit'));
        let reset = $(this.id('#reset'));
        let more = $(this.id('#more'));
        edit.prop('disabled', count !== 1)
            .attr('aria-disabled', count !== 1)
            .attr('title', count === 1 ? I18N.i('edit user') : I18N.i('select one to edit'));
        reset.prop('disabled', count !== 1)
            .attr('aria-disabled', count !== 1)
            .attr('title', count === 1 ? I18N.i('reset password') : I18N.i('select one to reset'));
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
            let preview = instances.slice(0, 2).join(", ");
            if (instances.length > 2) {
                preview += "…";
            }
            return {
                name: user.name || "",
                type: user.type === "admin" ? "admin" : "guest",
                instances: instances,
                // A missing list is the legacy name-prefixed ownership model.
                legacy: !Array.isArray(user.instances),
                instancesCount: instances.length,
                instancesPreview: preview,
                instancesText: instances.join(", "),
                search: [user.name, user.type, instances.join(" ")].join(" ").toLowerCase(),
            };
        });
    }

    refresh() {
        if (this.selection) {
            this.selection.clear();
        }
        $(this.id('#display-table')).html(`
            <tr><td colspan="4" class="text-center text-muted">Loading...</td></tr>`);
        this.api.list(this, (e) => {
            this.users = this.normalize(e && e.resp);
            this.renderTable(this.users);
            this.selection.refresh();
            this.filter($(this.id('#filter')).val() || '');
        }, (err) => {
            this.renderError(err);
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

    template(v) {
        return this.compile(`
        <div id="index">
        <div id="users" class="card shadow users-page">
            <div class="card-header">
                <button class="btn btn-link btn-block btn-sm page-head" type="button">
                    <span class="page-mark tone-brand"><i class="bi bi-people" aria-hidden="true"></i></span>
                    <span class="page-head-text">
                        <span class="page-head-title">{{'users' | i}}</span>
                        <span class="page-head-desc">{{'manage users and instance access' | i}}</span>
                    </span>
                </button>
            </div>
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
        </div>
        <div id="modals">
            <div id="createUserModal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true"></div>
            <div id="editUserModal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true"></div>
            <div id="resetPasswordModal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true"></div>
            <div id="confirmActionModal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true"></div>
        </div>
        </div>`);
    }
}
