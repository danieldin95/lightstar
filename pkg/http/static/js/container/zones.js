import {Container} from "./container.js";
import {Role} from "../lib/role.js";
import {Location} from "../lib/location.js";
import {Api} from "../api/api.js";
import {I18N} from "../lib/i18n.js";
import {ZoneApi} from "../api/zoneapi.js";
import {ZoneCreateWid} from "../widget/zone/zonecreate.js";
import {ZoneEditWid} from "../widget/zone/zoneedit.js";
import {ConfirmActionWid} from "../widget/common/confirmaction.js";
import {RowSelectionWid} from "../widget/common/rowselection.js";

export class Zones extends Container {
    // {
    //    parent: "#container",
    // }
    constructor(props) {
        super(props);
        // Routes already redirect guests; guard directly too.
        if (!Role.isAdmin()) {
            Location.set("/");
            return;
        }
        this.current = '#index';
        this.api = new ZoneApi({silent: true});
        this.zones = [];
        this.hostSeq = 0;

        this.render();
        this.loading();
    }

    find(name) {
        return this.zones.find((zone) => zone.name === name);
    }

    notifyChanged() {
        $(window).trigger("lightstar:zones-changed");
    }

    loading() {
        this.title(I18N.i('zones'));

        let createWid = new ZoneCreateWid({id: this.id('#createZoneModal')});
        createWid.onsubmit(() => {
            this.api.create(createWid.data(), () => {
                createWid.hide();
                this.selection.clear();
                this.refresh();
                this.notifyChanged();
            });
        });

        let editWid = new ZoneEditWid({id: this.id('#editZoneModal')});
        editWid.onsubmit(() => {
            this.api.update(editWid.zoneName(), editWid.data(), () => {
                editWid.hide();
                this.selection.clear();
                this.refresh();
                this.notifyChanged();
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
            let zone = this.find(store[0]);
            if (!zone || zone.local) {
                return;
            }
            editWid.setZone(zone);
            $(this.id('#editZoneModal')).modal('show');
        });
        $(this.id('#test')).off('click').on('click', () => this.testSelected());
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
                this.removeZones(names);
            });
            $(this.id('#confirmActionModal')).modal('show');
        });

        $(this.id('#filter')).off('input').on('input', (e) => {
            this.filter($(e.currentTarget).val() || '');
        });
        $(this.id('#refresh')).off('click').on('click', () => this.refresh());

        this.refresh();
    }

    // Toolbar buttons follow the guest instances pattern: edit/test need
    // exactly one remote node, the Actions menu needs at least one.
    updateSelection(store) {
        let count = Array.isArray(store) ? store.length : 0;
        let edit = $(this.id('#edit'));
        let test = $(this.id('#test'));
        let more = $(this.id('#more'));
        edit.prop('disabled', count !== 1)
            .attr('aria-disabled', count !== 1)
            .attr('title', count === 1 ? I18N.i('edit node') : I18N.i('select one to edit'));
        test.prop('disabled', count !== 1)
            .attr('aria-disabled', count !== 1)
            .attr('title', count === 1 ? I18N.i('test connection') : I18N.i('select one to test'));
        let enough = count >= 1;
        more.prop('disabled', !enough)
            .attr('aria-disabled', !enough)
            .attr('title', enough
                ? `${I18N.i('actions')} (${I18N.i('selected count').replace('{count}', String(count))})`
                : I18N.i('select at least one'));
    }

    testSelected() {
        let store = this.selection.store;
        if (store.length !== 1) {
            return;
        }
        let button = $(this.id('#test'));
        button.prop('disabled', true);
        let done = () => this.updateSelection(this.selection.store);
        this.api.test(store[0], done, done);
    }

    // Delete one or many nodes sequentially. Successful deletions of the
    // currently selected node fall back to the local dashboard; every failure
    // is additionally surfaced as a toast by ZoneApi.
    removeZones(names) {
        let pending = names.slice();
        let deleted = [];
        let current = Location.query('node') || '';
        let next = () => {
            if (pending.length === 0) {
                this.notifyChanged();
                this.selection.clear();
                if (deleted.indexOf(current) >= 0) {
                    Location.query('node', '');
                    Api.host('');
                    Location.set('/instances');
                    return;
                }
                this.refresh();
                return;
            }
            let name = pending.shift();
            this.api.remove(name, () => {
                deleted.push(name);
                next();
            }, () => next());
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
        let zones = items.map((zone) => {
            let name = zone && zone.name ? String(zone.name) : "";
            let url = zone && zone.url ? String(zone.url) : "";
            let username = zone && zone.username ? String(zone.username) : "";
            let local = name === "localhost" || url === "";
            return {
                name: name,
                url: url,
                username: username,
                // Live hostname is fetched after render; the local row keeps
                // "localhost" as a placeholder until /api/hyper answers.
                hostname: local ? "localhost" : "—",
                local: local,
                search: [
                    name,
                    url,
                    local ? I18N.i("local hypervisor") : "",
                    local ? I18N.i("local node") : I18N.i("remote node"),
                    username,
                ].join(" ").toLowerCase(),
            };
        });
        // Keep the built-in local node first, then remote nodes by name.
        zones.sort((a, b) => {
            if (a.local !== b.local) {
                return a.local ? -1 : 1;
            }
            return a.name.localeCompare(b.name);
        });
        return zones;
    }

    refresh() {
        // Invalidate hostname responses from any older refresh.
        let seq = ++this.hostSeq;
        if (this.selection) {
            this.selection.clear();
        }
        $(this.id('#display-table')).html(
            `<tr><td colspan="4" class="text-center text-muted">${I18N.i("loading nodes")}</td></tr>`);
        this.api.list(this, (e) => {
            if (seq !== this.hostSeq) {
                return;
            }
            this.zones = this.normalize(e && e.resp);
            this.renderTable(this.zones);
            this.selection.refresh();
            this.filter($(this.id('#filter')).val() || '');
            this.loadHostnames(seq);
        }, (err) => {
            if (seq !== this.hostSeq) {
                return;
            }
            this.renderError(err);
        });
    }

    // The zone list only carries URLs; ask each dashboard for its real machine
    // hostname. The local row queries /api/hyper, remotes go through the
    // /host/<name>/ proxy. Failures keep the placeholder and a newer refresh
    // always wins over in-flight responses.
    loadHostnames(seq) {
        for (let zone of this.zones) {
            if (seq !== this.hostSeq) {
                return;
            }
            let name = zone.name;
            if (!name) {
                continue;
            }
            let url = zone.local
                ? "/api/hyper"
                : `/host/${encodeURIComponent(name)}/api/hyper`;
            $.GET(url, {format: "schema"}, (resp) => {
                if (seq !== this.hostSeq) {
                    return;
                }
                let hyper = (resp && resp.hyper) || {};
                let hostname = hyper.hostname ? String(hyper.hostname).trim() : "";
                this.applyHostname(name, hostname);
            }).fail(() => {
                if (seq !== this.hostSeq) {
                    return;
                }
                // Fall back to "—" (never to the URL host).
                if (zone.local) {
                    this.applyHostname(name, "");
                }
            });
        }
    }

    zoneRow(name) {
        return $(this.id('#display-table')).find('tr.js-zone-row').filter(function () {
            return $(this).attr('data-name') === name;
        });
    }

    applyHostname(name, hostname) {
        let row = this.zoneRow(name);
        if (row.length === 0) {
            return;
        }
        let display = hostname ? hostname : "—";
        row.find('.zone-hostname').text(display).attr('title', hostname || "");
        if (!hostname) {
            return;
        }
        let search = String(row.attr('data-search') || "");
        if (search.toLowerCase().indexOf(hostname.toLowerCase()) < 0) {
            row.attr('data-search', `${search} ${hostname}`.trim().toLowerCase());
        }
        let needle = String($(this.id('#filter')).val() || '').trim().toLowerCase();
        if (needle) {
            let hay = String(row.attr('data-search') || '').toLowerCase();
            row.toggleClass('d-none', hay.indexOf(needle) < 0);
        }
    }

    renderTable(items) {
        let hasRemote = items.some((zone) => !zone.local);
        $(this.id('#display-table')).html(this.compile(`
            {{each items v}}
            <tr class="js-zone-row{{if v.local}} is-local{{/if}}" data-name="{{v.name}}"
                data-search="{{v.search}}">
                <td>
                    <input id="on-one" type="checkbox" data="{{v.name}}"
                           aria-label="{{'select node' | i}}"
                           {{if v.local}}disabled title="{{'cannot modify local node' | i}}"{{/if}}>
                </td>
                <td class="cell-zone-name">
                    <span class="zone-name">{{v.name}}</span>
                    {{if v.local}}
                    <span class="zone-role-badge is-local">{{'local node' | i}}</span>
                    {{else}}
                    <span class="zone-role-badge is-remote">{{'remote node' | i}}</span>
                    {{/if}}
                </td>
                <td class="cell-zone-address">
                    <span class="zone-hostname" title="{{v.hostname}}">{{v.hostname || '—'}}</span>
                    {{if v.url}}<span class="zone-url" title="{{v.url}}">{{v.url}}</span>{{/if}}
                </td>
                <td class="cell-zone-username">
                    {{if v.local}}<span class="text-muted">—</span>{{else}}{{v.username}}{{/if}}
                </td>
            </tr>
            {{/each}}
            {{if !hasRemote}}
            <tr class="js-zone-hint zone-empty-hint">
                <td colspan="4">
                    <i class="bi bi-hdd-network" aria-hidden="true"></i>
                    <span>{{'no remote nodes' | i}} {{'add a remote node' | i}}</span>
                </td>
            </tr>
            {{/if}}
            <tr id="zone-filter-empty" class="d-none">
                <td colspan="4" class="text-center text-muted">{{'no matching nodes' | i}}</td>
            </tr>`, {items: items, hasRemote: hasRemote}));
    }

    filter(value) {
        let needle = String(value || "").trim().toLowerCase();
        let visible = 0;
        let rows = $(this.id('#display-table')).find('tr.js-zone-row');
        rows.each((i, el) => {
            let hay = ($(el).attr('data-search') || '').toLowerCase();
            let show = !needle || hay.indexOf(needle) >= 0;
            $(el).toggleClass('d-none', !show);
            if (show) {
                visible++;
            }
        });
        $(this.id('#display-table')).find('tr.js-zone-hint').toggleClass('d-none', !!needle);
        $(this.id('#zone-filter-empty')).toggleClass('d-none', !(needle && visible === 0));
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
                    {{'failed to load nodes' | i}}
                </span>
                ${code}
            </td></tr>`));
    }

    template(v) {
        return this.compile(`
        <div id="index">
        <div id="zones" class="card shadow zones-page">
            <div class="card-header">
                <button class="btn btn-link btn-block btn-sm page-head" type="button">
                    <span class="page-mark tone-emerald"><i class="bi bi-hdd-network" aria-hidden="true"></i></span>
                    <span class="page-head-text">
                        <span class="page-head-title">{{'zones' | i}}</span>
                        <span class="page-head-desc">{{'manage nodes' | i}}</span>
                    </span>
                </button>
            </div>
            <div class="card-body">
                <div class="row card-body-hdl">
                    <div class="col-auto mr-auto">
                        <button id="create" type="button" class="btn btn-outline-info btn-sm"
                                data-toggle="modal" data-target="#createZoneModal">
                            <i class="bi bi-plus-lg" aria-hidden="true"></i>{{'add node' | i}}
                        </button>
                        <button id="edit" type="button" class="btn btn-outline-dark btn-sm" disabled
                                title="{{'select one to edit' | i}}">
                            <i class="bi bi-pencil" aria-hidden="true"></i>{{'edit' | i}}
                        </button>
                        <button id="test" type="button" class="btn btn-outline-dark btn-sm" disabled
                                title="{{'select one to test' | i}}">
                            <i class="bi bi-plug" aria-hidden="true"></i>{{'test connection' | i}}
                        </button>
                        <button id="more" type="button" class="btn btn-outline-dark btn-sm dropdown-toggle"
                                data-toggle="dropdown" aria-haspopup="true" aria-expanded="false" disabled
                                title="{{'select at least one' | i}}">
                            <i class="bi bi-three-dots" aria-hidden="true"></i>{{'actions' | i}}
                        </button>
                        <div name="btn-more" class="dropdown-menu">
                            <a id="delete" class="dropdown-item" href="javascript:void(0)"
                               title="{{'delete node' | i}}">
                                <i class="bi bi-trash" aria-hidden="true"></i>{{'delete node' | i}}
                            </a>
                        </div>
                    </div>
                    <div class="col-auto list-toolbar-right">
                        <div class="list-filter">
                            <i class="bi bi-search" aria-hidden="true"></i>
                            <input id="filter" type="search" class="form-control form-control-sm"
                                   autocomplete="off" placeholder="{{'filter nodes' | i}}"
                                   aria-label="{{'filter nodes' | i}}">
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
                                <input id="on-all" type="checkbox" aria-label="{{'select all nodes' | i}}">
                            </th>
                            <th>{{'node name' | i}}</th>
                            <th>{{'hostname' | i}}</th>
                            <th>{{'username' | i}}</th>
                        </tr>
                        </thead>
                        <tbody id="display-table">
                        <tr><td colspan="4" class="text-center text-muted">{{'loading nodes' | i}}</td></tr>
                        </tbody>
                    </table>
                </div>
            </div>
        </div>
        <div id="modals">
            <div id="createZoneModal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true"></div>
            <div id="editZoneModal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true"></div>
            <div id="confirmActionModal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true"></div>
        </div>
        </div>`);
    }
}
