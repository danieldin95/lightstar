import {NetworkApi} from "../../api/networkapi.js";
import {InstanceApi} from "../../api/instanceapi.js";
import {Widget} from "../widget.js";
import {Location} from "../../lib/location.js";

// Count instance NICs per network/bridge. Hostdev (SR-IOV) interfaces are not
// attached to a virtual network, so they are skipped.
function countNICs(resp) {
    let counts = {};
    let items = Array.isArray(resp.items) ? resp.items : [];
    for (let inst of items) {
        for (let iface of inst.interfaces || []) {
            if (iface.type === "hostdev") {
                continue;
            }
            let key = iface.source || iface.network;
            if (key) {
                counts[key] = (counts[key] || 0) + 1;
            }
        }
    }
    return counts;
}

export class NetworkTableWid extends Widget {
    // {
    //   id: '#xx'.
    // }
    constructor(props) {
        super(props);
    }

    loading() {
        return `<tr><td colspan="9" class="text-center">Loading...</td></tr>`;
    }

    refresh(data, func) {
        if (typeof data == 'function') {
            func = data;
            data = {};
        }
        $(this.id).html(this.loading());
        new NetworkApi({tasks: this.tasks}).list(this, (e) => {
            let resp = e.resp || {};
            let done = (counts) => {
                $(e.data.id).html(e.data.render(resp, counts));
                if (typeof func === "function") {
                    func({data, resp});
                }
            };
            new InstanceApi({silent: true}).list((ie) => {
                done(countNICs(ie.resp || {}));
            }, () => {
                done({});
            });
        });
    }

    render(data, counts) {
        let query = Location.query();
        counts = counts || {};
        let source = (data && Array.isArray(data.items)) ? data.items : [];
        let items = source.map((v) => {
            let nics = counts[v.bridge];
            if (nics === undefined) {
                nics = counts[v.name] || 0;
            }
            return Object.assign({}, v, {nics: nics});
        });
        return this.compile(`
        {{if (items.length === 0)}}
            <tr>
                <td colspan="9" class="text-center">{{'no data to display' | i}}</td>
            </tr>
        {{/if}}
        {{each items v i}}
            <tr>
                <td><input id="on-one" type="checkbox" data="{{v.uuid}}"></td>
                <td>{{i+1}}</td>
                <td><a id="on-this" class="text-decoration-none" data="{{v.uuid}}" href="#/network/{{v.uuid}}?${query}">{{v.name}}</a></td>
                <td>{{v.bridge}}</td>
                <td>{{if v.mode}}{{v.mode}}{{else}}—{{/if}}</td>
                <td class="cell-source" title="{{v.address}}">{{if v.address}}{{v.address}}{{else}}—{{/if}}</td>
                <td class="cell-num">{{v.nics}}</td>
                <td class="cell-bool">
                    {{if v.autostart}}
                    <i class="bi bi-check-circle-fill on" title="{{'autostart' | i}}"></i>
                    {{else}}
                    <i class="bi bi-dash-circle off" title="{{'autostart' | i}}"></i>
                    {{/if}}
                </td>
                <td><span class="st-{{v.state}}">{{v.state}}</span></td>
            </tr>
        {{/each}}
            <tr class="d-none" data-filter-empty>
                <td colspan="9" class="text-center">{{'no matching entries' | i}}</td>
            </tr>
        `, Object.assign({}, data, {items: items}));
    }
}
