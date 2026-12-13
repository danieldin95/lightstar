import {PolarStarPage, stateClass, stateLabel} from "./polarstar-guests.js";
import {I18N} from "../lib/i18n.js";
import {Alert} from "../lib/alert.js";

// Virtual networks aggregated across nodes. Start/stop and remove are routed by
// the manager to the owning node; a network is node-scoped, so the row carries
// its node next to the name.
export class Networks extends PolarStarPage {
    // {
    //    parent: "#container",
    // }
    constructor(props) {
        super(Object.assign({
            parent: "#container",
            title: "virtual networks",
            description: "cluster networks description",
            icon: "bi-diagram-3",
            tone: "tone-emerald",
            filter: "filter cluster networks",
            loading: "loading cluster networks",
            empty: "no cluster networks",
            failed: "failed to load cluster networks",
            count: "cluster networks count",
        }, props || {}));
        this.render();
        this.loading();
    }

    toolbar() {
        if (!this.writer) {
            return "";
        }
        return `
        <button id="create" type="button" class="btn btn-outline-info btn-sm mr-2">
            <i class="bi bi-plus-lg" aria-hidden="true"></i>{{'create network' | i}}
        </button>`;
    }

    modals() {
        if (!this.writer) {
            return "";
        }
        return `<div id="create-modal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true"></div>`;
    }

    loading() {
        super.loading();
        if (!this.writer) {
            return;
        }
        this.renderCreate();
        $(this.id("#create")).off("click").on("click", () => this.openCreate());
    }

    // The create dialog is rendered once; the node list and the bridge hints
    // are refreshed on every open.
    renderCreate() {
        const modal = this.formModal("#create-modal");
        modal.html(this.compile(`
        <div class="modal-dialog modal-dialog-centered" role="document">
            <div class="modal-content">
                <div class="modal-header">
                    <h7 class="modal-title page-head">
                        <span class="page-mark tone-emerald">
                            <i class="bi bi-plus-lg" aria-hidden="true"></i>
                        </span>
                        <span>{{'create network' | i}}</span>
                    </h7>
                    <button type="button" class="close" data-dismiss="modal"
                            aria-label="{{'cancel' | i}}"><span aria-hidden="true">&times;</span></button>
                </div>
                <div class="modal-body">
                    <form autocomplete="off">
                        <div class="form-group">
                            <label for="create-net-node">{{'node' | i}}</label>
                            <select id="create-net-node" name="node"
                                    class="form-control form-control-sm"></select>
                        </div>
                        <div class="form-group">
                            <label for="create-net-name">{{'network name' | i}}</label>
                            <input id="create-net-name" name="name" type="text"
                                   class="form-control form-control-sm" autocomplete="off" required>
                        </div>
                        <div class="form-row">
                            <div class="form-group col">
                                <label for="create-net-mode">{{'mode' | i}}</label>
                                <select id="create-net-mode" name="mode"
                                        class="form-control form-control-sm">
                                    <option value="nat">{{'mode nat' | i}}</option>
                                    <option value="bridge">{{'mode bridge' | i}}</option>
                                </select>
                            </div>
                            <div class="form-group col">
                                <label for="create-net-bridge">{{'bridge' | i}}</label>
                                <input id="create-net-bridge" name="bridge" type="text"
                                       class="form-control form-control-sm" list="create-net-bridges"
                                       autocomplete="off">
                                <datalist id="create-net-bridges"></datalist>
                            </div>
                        </div>
                        <div class="form-row">
                            <div class="form-group col">
                                <label for="create-net-address">{{'address' | i}}</label>
                                <input id="create-net-address" name="address" type="text"
                                       class="form-control form-control-sm" autocomplete="off"
                                       placeholder="192.168.100.1">
                            </div>
                            <div class="form-group col-auto">
                                <label for="create-net-prefix">{{'prefix' | i}}</label>
                                <select id="create-net-prefix" name="prefix"
                                        class="form-control form-control-sm"></select>
                            </div>
                        </div>
                        <div class="form-row">
                            <div class="form-group col">
                                <label for="create-net-range-start">{{'range start' | i}}</label>
                                <input id="create-net-range-start" name="rangeStart" type="text"
                                       class="form-control form-control-sm" autocomplete="off"
                                       placeholder="192.168.100.100">
                            </div>
                            <div class="form-group col">
                                <label for="create-net-range-end">{{'range end' | i}}</label>
                                <input id="create-net-range-end" name="rangeEnd" type="text"
                                       class="form-control form-control-sm" autocomplete="off"
                                       placeholder="192.168.100.200">
                            </div>
                        </div>
                        <small class="form-text text-muted" data-mode-hint></small>
                    </form>
                </div>
                <div class="modal-footer">
                    <button name="cancel-btn" type="button" class="btn btn-outline-dark btn-sm"
                            data-dismiss="modal">{{'cancel' | i}}</button>
                    <button name="finish-btn" type="button" class="btn btn-outline-success btn-sm" disabled>
                        {{'create' | i}}
                    </button>
                </div>
            </div>
        </div>`));
        const prefix = modal.find("[name=prefix]");
        prefix.empty();
        for (let i = 8; i <= 30; i++) {
            // Mark /24 as the default option so form.reset() keeps it.
            prefix.append(new Option(`/${i}`, String(i), i === 24, i === 24));
        }
        this.bindFormDismiss(modal);
        modal.find("[name=mode]").off("change").on("change", () => this.applyCreateMode());
        modal.find("[name=finish-btn]").off("click").on("click", () => this.submitCreate());
    }

    openCreate() {
        const modal = this.openForm("#create-modal");
        const form = modal.find("form");
        if (form.length > 0 && typeof form[0].reset === "function") {
            form[0].reset();
        }
        modal.find("[name=finish-btn]").prop("disabled", true);
        this.applyCreateMode();
        this.loadReadyNodes(modal.find("[name=node]"), (names) => {
            if (!this.alive) {
                return;
            }
            this.applyCreateMode();
            modal.find("[name=finish-btn]").prop("disabled", names.length === 0);
        });
    }

    // Bridge mode attaches the network to an existing host bridge and keeps no
    // address; a NAT network configures its own bridge address.
    applyCreateMode() {
        const modal = this.formModal("#create-modal");
        const bridgeMode = String(modal.find("[name=mode]").val() || "") === "bridge";
        modal.find("[name=address], [name=prefix], [name=rangeStart], [name=rangeEnd]")
            .prop("disabled", bridgeMode);
        modal.find("[name=address]").attr("required", bridgeMode ? null : "required");
        modal.find("[name=bridge]")
            .attr("required", bridgeMode ? "required" : null)
            .attr("placeholder", I18N.i(bridgeMode ? "select a bridge" : "auto bridge placeholder"));
        modal.find("[data-mode-hint]")
            .text(I18N.i(bridgeMode ? "bridge mode hint" : "nat mode hint"));
        this.refreshCreateBridges();
    }

    // Suggests the bridges this page already saw on the selected node.
    refreshCreateBridges() {
        const modal = this.formModal("#create-modal");
        const list = modal.find("#create-net-bridges");
        if (list.length === 0) {
            return;
        }
        const node = String(modal.find("[name=node]").val() || "");
        const seen = {};
        list.empty();
        for (const item of this.items) {
            if (!item || item.node !== node) {
                continue;
            }
            const bridge = String(item.bridge || "");
            if (bridge === "" || bridge === "—" || seen[bridge]) {
                continue;
            }
            seen[bridge] = true;
            list.append($("<option>").attr("value", bridge));
        }
    }

    submitCreate() {
        if (this.isFormBusy("#create-modal")) {
            return;
        }
        const modal = this.formModal("#create-modal");
        const form = modal.find("form");
        if (form.length > 0 && typeof form[0].reportValidity === "function" &&
            !form[0].checkValidity()) {
            form[0].reportValidity();
            return;
        }
        const node = String(modal.find("[name=node]").val() || "");
        const name = String(modal.find("[name=name]").val() || "").trim();
        const mode = String(modal.find("[name=mode]").val() || "nat");
        const bridge = String(modal.find("[name=bridge]").val() || "").trim();
        if (node === "" || name === "" || (mode === "bridge" && bridge === "")) {
            return;
        }
        const body = {node: node, name: name, mode: mode, bridge: bridge};
        if (mode !== "bridge") {
            const address = String(modal.find("[name=address]").val() || "").trim();
            const rangeStart = String(modal.find("[name=rangeStart]").val() || "").trim();
            const rangeEnd = String(modal.find("[name=rangeEnd]").val() || "").trim();
            if (address !== "") {
                body.address = address;
                // schema.Network carries the prefix as text ("24").
                body.prefix = String(modal.find("[name=prefix]").val() || "24");
                if (rangeStart !== "" && rangeEnd !== "") {
                    body.range = [{start: rangeStart, end: rangeEnd}];
                }
            }
        }
        this.setFormBusy("#create-modal", true);
        this.api.createNetwork(body, () => {
            if (!this.alive) {
                return;
            }
            this.setFormBusy("#create-modal", false);
            this.closeForm("#create-modal");
            Alert.success(this.api.tasks, I18N.i("network created"));
            document.dispatchEvent(new Event("polarstar:stats"));
            this.refresh();
        }, (err) => {
            if (!this.alive) {
                return;
            }
            this.setFormBusy("#create-modal", false);
            this.alertFailure(err);
        });
    }

    headers() {
        return `${this.selectHeader()}
                            <th>{{'node' | i}}</th>
                            <th>{{'name' | i}}</th>
                            <th>{{'state' | i}}</th>
                            <th>{{'mode' | i}}</th>
                            <th>{{'bridge' | i}}</th>
                            <th>{{'address' | i}}</th>
                            ${this.writer ? `<th>{{'actions' | i}}</th>` : ""}`;
    }

    columnCount() {
        // select + node, name, state, mode, bridge, address + actions
        return this.writer ? 8 : 6;
    }

    fetch(done, fail) {
        this.api.networks(done, fail);
    }

    normalize(resp) {
        const items = (resp && Array.isArray(resp.items)) ? resp.items : [];
        return items.map((item) => {
            item = item || {};
            const node = item.node ? String(item.node) : "";
            const name = item.name ? String(item.name) : "";
            const state = item.state ? String(item.state).toLowerCase() : "inactive";
            const address = item.address ? String(item.address) : "";
            const netmask = item.netmask ? String(item.netmask) : "";
            const mode = item.mode ? String(item.mode) : "";
            const type = item.type ? String(item.type) : "";
            const bridge = item.bridge ? String(item.bridge) : "";
            const active = state === "active";
            return {
                node,
                local: node === "localhost",
                uuid: item.uuid ? String(item.uuid) : "",
                name,
                detailHref: `#/networks/${encodeURIComponent(node)}/${encodeURIComponent(name)}`,
                state,
                stateClass: stateClass(state),
                stateLabel: stateLabel(state),
                mode: mode || "—",
                modeTitle: type,
                bridge: bridge || "—",
                address: address || "—",
                addressTitle: [address, netmask].filter(Boolean).join(" / "),
                active,
                canStart: !active,
                canStop: active,
                search: [node, name, mode, type, bridge, address, state].join(" ").toLowerCase(),
            };
        });
    }

    renderRows(items) {
        $(this.id("#table-body")).html(this.compile(`
            {{if (items.length === 0)}}
            <tr id="empty-row"><td colspan="${this.columnCount()}" class="text-center text-muted">
                <i class="bi bi-diagram-3" aria-hidden="true"></i>
                {{'no cluster networks' | i}}
            </td></tr>
            {{/if}}
            {{each items v}}
            <tr class="js-row" data-search="{{v.search}}" data-name="{{v.name}}"
                data-node="{{v.node}}" data-state="{{v.state}}">
                ${this.writer ? `<td class="cell-select"><input class="js-select" type="checkbox"
                        aria-label="{{'select row' | i}}"></td>` : ""}
                <td class="cell-node-name text-nowrap">
                    <span class="node-name">{{v.node}}</span>
                    {{if v.local}}<span class="node-role-badge is-local">{{'local' | i}}</span>{{/if}}
                </td>
                <td>{{if v.detailHref}}<a href="{{v.detailHref}}">{{v.name}}</a>{{else}}{{v.name}}{{/if}}</td>
                <td><span class="{{v.stateClass}}" data-state="{{v.state}}">{{v.stateLabel}}</span></td>
                <td title="{{v.modeTitle}}">{{v.mode}}</td>
                <td>{{v.bridge}}</td>
                <td title="{{v.addressTitle}}">{{v.address}}</td>
                ${this.writer ? `<td class="text-nowrap">
                    <div class="table-row-actions">
                        <button type="button" class="btn btn-outline-dark btn-sm table-row-more"
                                aria-haspopup="true" aria-expanded="false"
                                title="{{'actions' | i}}" aria-label="{{'actions' | i}}">
                            <i class="bi bi-three-dots" aria-hidden="true"></i>
                        </button>
                        <div class="table-row-menu" hidden>
                            <button type="button" class="dropdown-item" data-action="start"
                                    {{if !v.canStart}}disabled{{/if}}>
                                <i class="bi bi-play-fill" aria-hidden="true"></i>{{'start' | i}}
                            </button>
                            <button type="button" class="dropdown-item" data-action="stop"
                                    {{if !v.canStop}}disabled{{/if}}>
                                <i class="bi bi-stop-fill" aria-hidden="true"></i>{{'stop' | i}}
                            </button>
                            <div class="dropdown-divider"></div>
                            <button type="button" class="dropdown-item text-danger" data-action="delete">
                                <i class="bi bi-trash" aria-hidden="true"></i>{{'delete' | i}}
                            </button>
                        </div>
                    </div>
                </td>` : ""}
            </tr>
            {{/each}}
            <tr id="filter-empty" class="d-none">
                <td colspan="${this.columnCount()}" class="text-center text-muted">{{'no matching entries' | i}}</td>
            </tr>`, {items: items}));
    }

    batchDefinitions() {
        return [
            {
                action: "start", label: "start", icon: "bi-play-fill",
                filter: (item) => item.state !== "active",
                run: (item, done, fail) => this.api.networkAction(item.name, item.node, "start", done, fail),
            },
            {
                action: "stop", label: "stop", icon: "bi-stop-fill",
                filter: (item) => item.state === "active",
                run: (item, done, fail) => this.api.networkAction(item.name, item.node, "stop", done, fail),
            },
            {
                action: "delete", label: "delete", icon: "bi-trash", danger: true,
                confirm: {
                    title: "confirm delete network",
                    prompt: "are you sure you want to remove",
                    hint: "delete network warning",
                },
                run: (item, done, fail) => this.api.deleteNetwork(item.name, item.node, done, fail),
            },
        ];
    }

    onAction(button) {
        const row = button.closest("tr");
        const item = {
            node: String(row.attr("data-node") || ""),
            name: String(row.attr("data-name") || ""),
        };
        const action = String(button.attr("data-action") || "");
        if (button.prop("disabled") || button.hasClass("disabled")) {
            return;
        }
        switch (action) {
        case "start":
        case "stop":
            button.prop("disabled", true);
            this.perform((done, fail) => this.api.networkAction(item.name, item.node, action, done, fail));
            break;
        case "delete":
            this.confirm({
                title: "confirm delete network",
                prompt: "are you sure you want to remove",
                name: item.name,
                hint: "delete network warning",
            }, () => this.perform((done, fail) =>
                this.api.deleteNetwork(item.name, item.node, done, fail)));
            break;
        }
    }
}
