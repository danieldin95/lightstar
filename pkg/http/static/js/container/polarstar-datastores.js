import {PolarStarPage, stateClass, stateLabel} from "./polarstar-guests.js";
import {I18N} from "../lib/i18n.js";
import {Alert} from "../lib/alert.js";
import {OwnerDialog} from "../widget/common/ownerdialog.js";

// Storage pools aggregated across nodes. The overview reports capacity and
// allocation; the only write routed from here is bulk removal, which the
// manager forwards to the node that owns the pool.
export class DataStores extends PolarStarPage {
    // {
    //    parent: "#container",
    // }
    constructor(props) {
        super(Object.assign({
            parent: "#container",
            title: "local datastores",
            description: "cluster datastores description",
            icon: "bi-hdd-stack",
            tone: "tone-violet",
            filter: "filter cluster datastores",
            loading: "loading cluster datastores",
            empty: "no cluster datastores",
            failed: "failed to load cluster datastores",
            count: "cluster datastores count",
        }, props || {}));
        this.render();
        this.loading();
    }

    headers() {
        return `${this.selectHeader()}
                            <th>{{'node' | i}}</th>
                            <th>{{'name' | i}}</th>
							<th>{{'owner' | i}}</th>
                            <th>{{'visibility' | i}}</th>
                            <th>{{'type' | i}}</th>
                            <th>{{'state' | i}}</th>
                            <th>{{'capacity' | i}}</th>
                            <th>{{'available' | i}}</th>
                            <th>{{'used percent' | i}}</th>
                            ${this.writer ? `<th>{{'actions' | i}}</th>` : ""}`;
    }

    columnCount() {
        // select + node, name, owner, visibility, type, state, capacity, available, used + actions
        return this.writer ? 11 : 9;
    }

    fetch(done, fail) {
        this.api.datastores(done, fail);
    }

    normalize(resp) {
        const items = (resp && Array.isArray(resp.items)) ? resp.items : [];
        return items.map((item) => {
            item = item || {};
            const node = item.node ? String(item.node) : "";
            const name = item.name ? String(item.name) : "";
            const owner = item.owner ? String(item.owner) : "—";
            const type = item.type ? String(item.type) : "";
            const state = item.state ? String(item.state).toLowerCase() : "unknown";
            const capacity = Number(item.capacity) || 0;
            const available = Number(item.available) || 0;
            // Pools may report allocation as 0 while capacity-available is
            // meaningful; the node dashboard uses the same fallback.
            const used = Number(item.allocation) || Math.max(0, capacity - available);
            const percent = capacity > 0 ? Math.min(100, Math.max(0, used / capacity * 100)) : 0;
            let tone = "";
            if (percent >= 90) {
                tone = "is-danger";
            } else if (percent >= 75) {
                tone = "is-warn";
            }
            return {
                node,
                local: node === "localhost",
                uuid: item.uuid ? String(item.uuid) : "",
                name,
                owner,
                public: item.public === true,
                visibilityText: I18N.i(item.public ? "public" : "private"),
                visibilityClass: item.public ? "badge badge-success" : "badge badge-secondary",
                detailHref: `#/datastores/${encodeURIComponent(node)}/${encodeURIComponent(name)}`,
                type: type || "—",
                state,
                stateClass: stateClass(state),
                stateLabel: stateLabel(state),
                capacity,
                available,
                usedPct: capacity > 0 ? `${percent.toFixed(1)}%` : "—",
                usedWidth: percent.toFixed(1),
                usedTone: tone,
                usedTitle: `${percent.toFixed(1)}%`,
                search: [node, name, owner, item.public ? "public" : "private", type, state].join(" ").toLowerCase(),
            };
        });
    }

    batchDefinitions() {
        return [
            {
                action: "delete", label: "delete", icon: "bi-trash", danger: true,
                confirm: {
                    title: "confirm delete datastore",
                    prompt: "are you sure you want to delete",
                    hint: "delete datastore warning",
                },
                run: (item, done, fail) => this.api.deleteDatastore(item.name, item.node, done, fail),
            },
        ];
    }

    renderRows(items) {
        $(this.id("#table-body")).html(this.compile(`
            {{if (items.length === 0)}}
            <tr id="empty-row"><td colspan="${this.columnCount()}" class="text-center text-muted">
                <i class="bi bi-hdd-stack" aria-hidden="true"></i>
                {{'no cluster datastores' | i}}
            </td></tr>
            {{/if}}
            {{each items v}}
            <tr class="js-row" data-search="{{v.search}}" data-node="{{v.node}}" data-name="{{v.name}}">
                ${this.writer ? `<td class="cell-select"><input class="js-select" type="checkbox"
                        aria-label="{{'select row' | i}}"></td>` : ""}
                <td class="cell-node-name text-nowrap">
                    <span class="node-name">{{v.node}}</span>
                    {{if v.local}}<span class="node-role-badge is-local">{{'local' | i}}</span>{{/if}}
                </td>
                <td>{{if v.detailHref}}<a href="{{v.detailHref}}">{{v.name}}</a>{{else}}{{v.name}}{{/if}}</td>
				<td>{{v.owner}}</td>
                <td><span class="{{v.visibilityClass}}">{{v.visibilityText}}</span></td>
                <td>{{v.type}}</td>
                <td><span class="{{v.stateClass}}" data-state="{{v.state}}">{{v.stateLabel}}</span></td>
                <td class="text-nowrap">{{if v.capacity}}{{v.capacity | prettyByte}}{{else}}—{{/if}}</td>
                <td class="text-nowrap">{{if v.capacity}}{{v.available | prettyByte}}{{else}}—{{/if}}</td>
                <td class="text-nowrap">
                    <span>{{v.usedPct}}</span>
                    {{if v.capacity}}
                    <div class="ds-usage-bar d-inline-block align-middle ml-2" style="width:70px" title="{{v.usedTitle}}">
                        <span class="{{v.usedTone}}" style="width:{{v.usedWidth}}%"></span>
                    </div>
                    {{/if}}
                </td>
				${this.writer ? `<td><button type="button" class="btn btn-outline-dark btn-sm" data-action="owner">{{'set owner' | i}}</button></td>` : ""}
            </tr>
            {{/each}}
            <tr id="filter-empty" class="d-none">
                <td colspan="${this.columnCount()}" class="text-center text-muted">{{'no matching entries' | i}}</td>
            </tr>`, {items: items}));
    }

    onAction(button) {
        if (String(button.attr("data-action") || "") !== "owner") return;
        const row = button.closest("tr");
        const node = String(row.attr("data-node") || "");
        const name = String(row.attr("data-name") || "");
        const item = (this.items || []).find((entry) => entry.node === node && entry.name === name) || {};
        OwnerDialog.open({
            name: name,
            node: node,
            owner: item.owner === "—" ? "" : item.owner,
            public: item.public === true,
            kind: "datastore",
        }, {
            onSubmit: (owner, publicValue, done, fail) =>
                this.api.setResourceOwner("datastore", name, node, owner, publicValue, done, fail),
            onSuccess: () => this.refresh(),
            onError: (err) => Alert.danger(this.api.tasks, this.reason(err)),
        });
    }
}
