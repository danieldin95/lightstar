import {Widget} from "../widget.js";
import {formatPair} from "../instance/instancefooter.js";

export class DataStoreFooterWid extends Widget {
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
        let capacity = 0;
        let allocation = 0;
        for (let item of list) {
            if (item.state === "active" || item.state === "running") {
                active += 1;
            }
            capacity += Number(item.capacity) || 0;
            allocation += Number(item.allocation) || 0;
        }
        let pct = capacity > 0 ? Math.round(allocation / capacity * 100) : 0;
        $(this.id).html(this.render({
            total: list.length,
            active: active,
            inactive: list.length - active,
            cap: formatPair(capacity, capacity),
            alloc: formatPair(allocation, capacity),
            pct: pct,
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
            <span class="list-stat">
                <span class="k">{{'capacity' | i}}</span>
                <b>{{cap.total}}</b><span class="dim">{{cap.unit}}</span>
            </span>
            <span class="list-stat">
                <span class="k">{{'allocation' | i}}</span>
                <b>{{alloc.used}}</b><span class="dim">{{alloc.unit}}</span>
            </span>
            <span class="list-stat">
                <span class="k">{{'used' | i}}</span><b>{{pct}}%</b>
            </span>
        </div>`, data);
    }
}
