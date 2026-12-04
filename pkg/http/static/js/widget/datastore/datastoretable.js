import {Widget} from "../widget.js";
import {Api} from "../../api/api.js";
import {DataStoreApi} from "../../api/datastoresapi.js";
import {Location} from "../../lib/location.js";

export class DataStoreTableWid extends Widget {
    // {
    //   id: '#xx'.
    // }
    constructor(props) {
        super(props);
    }

    loading() {
        return `<tr><td colspan="10" class="text-center">Loading...</td></tr>`;
    }

    refresh(data, func) {
        if (typeof data == 'function') {
            func = data;
            data = {};
        }
        $(this.id).html(this.loading());
        new DataStoreApi({tasks: this.tasks}).list(this,function (e) {
            $(e.data.id).html(e.data.render(e.resp));
            func({data, resp: e.resp});
        });
    }

    render(data) {
        let query = Location.query();

        return this.compile(`
        {{if (items.length === 0)}}
            <tr>
                <td colspan="10" class="text-center">{{'no data to display' | i}}</td>
            </tr>
        {{/if}}
        {{each items v i}}
            <tr>
                <td><input id="on-one" type="checkbox" data="{{v.uuid}}"></td>
                <td>{{i+1}}</td>
                <td><a id="on-this" class="text-decoration-none" data="{{v.uuid}}" href="#/datastore/{{v.uuid}}?${query}">{{v.name}}</a></td>
                <td>{{if v.type}}{{v.type}}{{else}}—{{/if}}</td>
                <td class="cell-source" title="{{v.source}}">{{v.source}}</td>
                <td>{{v.capacity | prettyByte}}</td>
                <td>{{v.allocation | prettyByte}}</td>
                <td>{{v.available | prettyByte}}</td>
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
                <td colspan="10" class="text-center">{{'no matching entries' | i}}</td>
            </tr>
        `, data);
    }
}
