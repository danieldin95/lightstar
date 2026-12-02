import {Widget} from "../widget.js";

export class NetworkFooterWid extends Widget {
    // {
    //   id: '#xx'
    // }
    constructor(props) {
        super(props);
        $(this.id).html(this.loading());
    }

    loading() {
        return `<div class="list-stats"><span class="list-stat"><span class="k">Loading...</span></span></div>`;
    }

    update(items) {
        let list = Array.isArray(items) ? items : [];
        let active = 0;
        let modes = {nat: 0, bridge: 0, "": 0};
        for (let item of list) {
            if (item.state === "active") {
                active += 1;
            }
            let mode = item.mode || "";
            if (!(mode in modes)) {
                modes[mode] = 0;
            }
            modes[mode] += 1;
        }
        let breakdown = [];
        for (let [mode, count] of Object.entries(modes)) {
            if (count === 0) {
                continue;
            }
            breakdown.push({
                label: mode === "" ? "isolated" : mode,
                count: count,
            });
        }
        $(this.id).html(this.render({
            total: list.length,
            active: active,
            inactive: list.length - active,
            modes: breakdown,
        }));
    }

    render(data) {
        return this.compile(`
        <div class="list-stats">
            <span class="list-stat">
                <i class="list-dot up"></i><b>{{active}}</b><span class="k">{{'active' | i}}</span>
            </span>
            {{if inactive > 0}}
            <span class="list-stat">
                <i class="list-dot down"></i><b>{{inactive}}</b><span class="k">{{'inactive' | i}}</span>
            </span>
            {{/if}}
            <span class="list-stat">
                <b>{{total}}</b><span class="k">{{'total' | i}}</span>
            </span>
            <span class="list-stat-sep"></span>
            {{each modes m}}
            <span class="list-stat">
                <span class="k">{{m.label}}</span><b>{{m.count}}</b>
            </span>
            {{/each}}
        </div>`, data);
    }
}
