import {NetworkApi} from "../../api/networkapi.js";
import {Widget} from "../widget.js";
import {Location} from "../../lib/location.js";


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
        new NetworkApi({tasks: this.tasks}).list(this,function (e) {
            $(e.data.id).html(e.data.render(e.resp));
            func({data, resp: e.resp});
        });
    }

    render(data) {
        let query = Location.query();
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
                <td>{{if v.type}}{{v.type}}{{else}}—{{/if}}</td>
                <td class="cell-source" title="{{v.address}}">{{if v.address}}{{v.address}}{{else}}—{{/if}}</td>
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
        `, data);
    }
}
