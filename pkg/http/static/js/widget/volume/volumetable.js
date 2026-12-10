import {Widget} from "../widget.js";
import {VolumeApi} from "../../api/volumeapi.js";
import {CheckboxWid} from "../common/checkbox.js";
import {Utils} from "../../lib/utils.js";
import {Api} from "../../api/api.js";


export class VolumeTableWid extends Widget {

    constructor(props) {
        super(props);
        this.CheckboxWid = new CheckboxWid(props);
        this.pool = props.pool;
        this.directory = "";
    }

    loading() {
        return `<tr><td colspan="5" class="text-center">Loading...</td></tr>`;
    }

    refresh(data, func) {
        if (typeof data == 'function') {
            func = data;
            data = {};
        }
        $(this.id).html(this.loading());
        new VolumeApi({
            pool: this.pool,
            directory: this.directory
        }).list(this, function (e) {
            $(e.data.id).html(e.data.render(e.resp));
            func({data, resp: e.resp});
        })
    }

    formatData(data) {
        let items = data.items;
        return Object.assign({}, data, {
            items: items.map((i) => {
                let fullName = i.name;
                let name = Utils.basename(fullName);
                return Object.assign({}, i, {name, fullName});
            })
        })
    }

    render(data) {
        let prefix = Api.path('/api/upload/'+this.pool+'/volume');
        let query = this.directory ? `?directory=${encodeURIComponent(this.directory)}` : "";

        return this.compile(`
            {{if (items.length === 0)}}
                <tr>
                    <td colspan="5" class="text-center">{{'no data to display' | i}}</td>
                </tr>
            {{/if}}
            {{each items v i}}
                <tr class="sortable">
                    <td><input id="on-one" type="checkbox" data="{{v.name}}"></td>
                    <td>
                        {{if v.type == "dir"}}
                        <img class="file-browser-icon" src="/static/images/folder-icon.svg"/>
                        {{else if v.type == "file"}}
                        <img class="file-browser-icon" src="/static/images/file-icon.svg"/>
                        {{/if}}
                    </td>
                    <td>
                      {{if v.type == "dir"}}
                      <a id="on-this" data-name="{{v.name}}" data-type="{{v.type}}" href="javascript:void(0)">{{v.name}}</a>
                      {{else if v.type == "file"}}
                      <a href="${prefix}/{{v.fullName || v.name}}${query}">{{v.name}}</a>
                      {{else}}
                      <a data-name="{{v.name}}" href="#">{{v.name}}</a>
                      {{/if}}
                    </td>
                    <td>{{if v.type == "dir"}} - {{else}} {{v.capacity | prettyByte}} {{/if}}</td>
                    <td>{{if v.type == "dir"}} - {{else}} {{v.allocation | prettyByte}} {{/if}}</td>
                </tr>
            {{/each}}
                <tr class="d-none" data-filter-empty>
                    <td colspan="5" class="text-center">{{'no matching entries' | i}}</td>
                </tr>
            `, this.formatData(data));
    }
}
