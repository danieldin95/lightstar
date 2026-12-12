import {PolarStarPage, stateClass, stateLabel} from "./polarstar-guests.js";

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

    headers() {
        return `
                            <th>{{'node' | i}}</th>
                            <th>{{'name' | i}}</th>
                            <th>{{'state' | i}}</th>
                            <th>{{'mode' | i}}</th>
                            <th>{{'bridge' | i}}</th>
                            <th>{{'address' | i}}</th>
                            <th>{{'actions' | i}}</th>`;
    }

    columnCount() {
        return 7;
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
            <tr id="empty-row"><td colspan="7" class="text-center text-muted">
                <i class="bi bi-diagram-3" aria-hidden="true"></i>
                {{'no cluster networks' | i}}
            </td></tr>
            {{/if}}
            {{each items v}}
            <tr class="js-row" data-search="{{v.search}}" data-name="{{v.name}}"
                data-node="{{v.node}}" data-state="{{v.state}}">
                <td class="cell-zone-name text-nowrap">
                    <span class="zone-name">{{v.node}}</span>
                    {{if v.local}}<span class="zone-role-badge is-local">{{'local' | i}}</span>{{/if}}
                </td>
                <td>{{v.name}}</td>
                <td><span class="{{v.stateClass}}" data-state="{{v.state}}">{{v.stateLabel}}</span></td>
                <td title="{{v.modeTitle}}">{{v.mode}}</td>
                <td>{{v.bridge}}</td>
                <td title="{{v.addressTitle}}">{{v.address}}</td>
                <td class="text-nowrap">
                    <button type="button" class="btn btn-outline-dark btn-sm" data-action="start"
                            {{if !v.canStart}}disabled{{/if}}>{{'start' | i}}</button>
                    <button type="button" class="btn btn-outline-dark btn-sm" data-action="stop"
                            {{if !v.canStop}}disabled{{/if}}>{{'stop' | i}}</button>
                    <button type="button" class="btn btn-outline-danger btn-sm"
                            data-action="delete">{{'delete' | i}}</button>
                </td>
            </tr>
            {{/each}}
            <tr id="filter-empty" class="d-none">
                <td colspan="7" class="text-center text-muted">{{'no matching entries' | i}}</td>
            </tr>`, {items: items}));
    }

    onAction(button) {
        const row = button.closest("tr");
        const item = {
            node: String(row.attr("data-node") || ""),
            name: String(row.attr("data-name") || ""),
        };
        const action = String(button.attr("data-action") || "");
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
