import {Widget} from "../widget.js";
import {InstanceApi} from "../../api/instanceapi.js";
import {Location} from "../../lib/location.js";


export class InstanceTableWid extends Widget {
    // {
    //   id: '#xx'.
    // }
    constructor(props) {
        super(props);
    }

    loading() {
        return `<tr><td colspan="12" class="text-center">Loading...</td></tr>`;
    }

    refresh(data, func) {
        if (typeof data == 'function') {
            func = data;
            data = {};
        }
        $(this.id).html(this.loading());
        new InstanceApi({tasks: this.tasks}).list(this,function (e) {
            $(e.data.id).html(e.data.render(e.resp));
            func({data, resp: e.resp});
        });
    }

    render(data) {
        let query = Location.query();
        return this.compile(`
        {{if (items.length === 0)}}
            <tr>
                <td colspan="12" class="text-center">{{'no data to display' | i}}</td>
            </tr>
        {{/if}}
        {{each items v i}}
            <tr>
                <td><input id="on-one" type="checkbox" data="{{v.uuid}}" passwd="{{v | vncPassword}}" name="{{v.name}}"></td>
                <td>{{i+1}}</td>
                <td><a id="on-this" class="text-decoration-none" data="{{v.uuid}}" href="#/guest/{{v.uuid}}?${query}">{{v.name}}</a></td>
                <td>{{v.arch || "—"}}</td>
                <td class="cell-uuid" title="{{v.uuid}}">{{v.uuid.substring(0, 8)}}</td>
                <td>{{v.maxCpu}}</td>
                <td>{{v.maxMem | prettyKiB}}</td>
                <td class="cell-num">{{(v.disks || []).length}}</td>
                <td class="cell-num">{{(v.interfaces || []).length}}</td>
                <td><span class="st-{{v.state}}">{{v.state}}</span></td>
                <td class="cell-bool">
                    {{if v.autostart}}
                    <i class="bi bi-check-circle-fill on" title="{{'autostart' | i}}"></i>
                    {{else}}
                    <i class="bi bi-dash-circle off" title="{{'autostart' | i}}"></i>
                    {{/if}}
                </td>
                <td class="cell-title" title="{{v.title}}">{{v.title}}</td>
            </tr>
        {{/each}}
            <tr class="d-none" data-filter-empty>
                <td colspan="12" class="text-center">{{'no matching entries' | i}}</td>
            </tr>
        `, data);
    }
}
