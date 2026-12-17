import {Widget} from "../widget.js";
import {InterfaceApi} from "../../api/interfaceapi.js";
import {NetworkApi} from "../../api/networkapi.js";
import {I18N} from "../../lib/i18n.js";
import {Location} from "../../lib/location.js";
import {Role} from "../../lib/role.js";
import {Toast} from "../../lib/toast.js";
import {Utils} from "../../lib/utils.js";


export class InterfaceTableWid extends Widget {
    // {
    //   id: '#xx',
    //   inst: 'uuid',
    // }
    constructor(props) {
        super(props);
        this.inst = props.inst;
    }

    loading() {
        return `<tr><td colspan="7" class="text-center">Loading...</td></tr>`;
    }

    refresh(data, func) {
        if (typeof data == 'function') {
            func = data;
            data = {};
        }
        $(this.id).html(this.loading());
        new InterfaceApi({
            tasks: this.tasks,
            inst: this.inst,
        }).list(this,function (e) {
            $(e.data.id).html(e.data.render(e.data.formatData(e.resp)));
            $(e.data.id).find(".js-network-link").off("click").on("click", function (evt) {
                evt.preventDefault();
                let bridge = ($(this).attr("data-bridge") || "").trim();
                if (!bridge) {
                    return;
                }
                new NetworkApi().list((resp) => {
                    let items = (resp && resp.resp && resp.resp.items) ? resp.resp.items : [];
                    let found = items.find((it) => {
                        return (it.bridge || "").trim() === bridge || (it.name || "").trim() === bridge;
                    });
                    if (!found || !found.uuid) {
                        return;
                    }
                    let query = Location.query();
                    window.location.hash = `#/network/${found.uuid}${query ? "?" + query : ""}`;
                });
            });
            $(e.data.id).off("click.copy", "[data-copy-text]").on("click.copy", "[data-copy-text]", (evt) => {
                evt.preventDefault();
                e.data.copyValue($(evt.currentTarget).attr("data-copy-text"));
            });
            func({data, resp: e.resp});
        });
    }

    copyValue(value) {
        const text = String(value || "");
        if (!text || text === "-") {
            return;
        }
        Utils.copyText(text).then(
            () => Toast.show("success", I18N.i("copied")),
            () => Toast.show("warning", I18N.i("copy failed")));
    }

    formatData(data) {
        let items = (data && data.items) ? data.items : [];
        return Object.assign({}, data, {
            items: items.map((v) => {
                let sourceText = v.source == "" ? (v.network == "" ? v.hostDev : v.network) : v.source;
                return Object.assign({}, v, {
                    sourceText: sourceText || "-",
                    addrText: v.addrType === "pci"
                        ? `pci:${v.addrBus || ""}:${v.addrSlot || ""}.${v.addrFunc || ""}` : "",
                    // Virtual network pages are admin-only; guests get plain text.
                    sourceBridge: Role.isAdmin() && (v.type === "bridge" || v.type === "network") ? sourceText : "",
                });
            }),
        });
    }

    render(data) {
        return this.compile(`
        {{if (items.length === 0)}}
            <tr>
                <td colspan="7" class="text-center">{{'no data to display' | i}}</td>
            </tr>
        {{/if}}
        {{each items v i}}
            <tr>
                <td><input id="on-one" type="checkbox" data="{{v.address}}"></td>
                <td>{{i+1}}</td>
                <td>{{v.model}}</td>
                <td>{{v.device == "" ? '-' : v.device}}</td>
                <td>{{v.address}}{{if v.address}} <button type="button"
                        class="btn btn-link btn-sm p-0 js-copy-text" data-copy-text="{{v.address}}"
                        title="{{'copy' | i}}" aria-label="{{'copy' | i}}"><i class="bi bi-clipboard"
                        aria-hidden="true"></i></button>{{/if}}</td>
                <td><span>
                {{if v.addrText}}{{v.addrText}} <button type="button"
                        class="btn btn-link btn-sm p-0 js-copy-text" data-copy-text="{{v.addrText}}"
                        title="{{'copy' | i}}" aria-label="{{'copy' | i}}"><i class="bi bi-clipboard"
                        aria-hidden="true"></i></button>{{/if}}</span>
                </td>
                <td>
                    {{if v.sourceBridge}}
                        <a href="javascript:void(0)" class="js-network-link" data-bridge="{{v.sourceBridge}}">{{v.sourceText}}</a>
                    {{else}}
                        {{v.sourceText}}
                    {{/if}}
                </td>
            </tr>
        {{/each}}
        <tr class="d-none" data-filter-empty>
            <td colspan="7" class="text-center">{{'no matching entries' | i}}</td>
        </tr>
        `, data);
    }
}
