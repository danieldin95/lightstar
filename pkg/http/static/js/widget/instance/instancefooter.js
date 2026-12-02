import {Widget} from "../widget.js";
import {InstanceApi} from "../../api/instanceapi.js";

const UNITS = ["B", "KiB", "MiB", "GiB", "TiB"];

// Format a used/total pair in one shared unit: {used, total, unit}.
export function formatPair(used, total) {
    let max = Math.max(Number(total) || 0, Number(used) || 0);
    let idx = 0;
    while (max >= 1024 && idx < UNITS.length - 1) {
        max /= 1024;
        idx += 1;
    }
    let scale = Math.pow(1024, idx);
    let digits = idx === 0 ? 0 : 1;
    return {
        used: ((Number(used) || 0) / scale).toFixed(digits),
        total: ((Number(total) || 0) / scale).toFixed(digits),
        unit: UNITS[idx],
    };
}

export class InstanceFooterWid extends Widget {
    // {
    //   id: '#xx'.
    // }
    constructor(props) {
        super(props);
        this.api = new InstanceApi({tasks: this.tasks});
    }

    loading() {
        return `<div class="list-stats"><span class="list-stat"><span class="k">Loading...</span></span></div>`;
    }

    refresh(data, func) {
        if (typeof data == 'function') {
            func = data;
            data = {};
        }
        $(this.id).html(this.loading());
        this.api.stats(this, (e) => {
            $(this.id).html(this.render(this.viewModel(e.resp || {})));
            if (func) {
                func({data, resp: e.resp});
            }
        });
    }

    viewModel(stats) {
        let running = Number(stats.running) || 0;
        let shutdown = Number(stats.shutdown) || 0;
        let others = Number(stats.others) || 0;
        let occupiedMem = Number(stats.occupiedMem) || 0;
        let allocMem = Number(stats.allocMem) || 0;
        let allocStorage = Number(stats.allocStorage) || 0;
        let storage = formatPair(allocStorage, allocStorage);
        return {
            running: running,
            shutdown: shutdown,
            others: others,
            total: running + shutdown + others,
            // The stats endpoint reports memory in KiB.
            mem: formatPair(occupiedMem * 1024, allocMem * 1024),
            cpu: {
                used: Number(stats.occupiedCpu) || 0,
                total: Number(stats.allocCpu) || 0,
            },
            storage: allocStorage > 0 ? `${storage.total} ${storage.unit}` : "0 B",
        };
    }

    render(data) {
        return this.compile(`
        <div class="list-stats">
            <span class="list-stat">
                <i class="list-dot up"></i><b>{{running}}</b><span class="k">{{'running' | i}}</span>
            </span>
            <span class="list-stat">
                <i class="list-dot down"></i><b>{{shutdown}}</b><span class="k">{{'shutdown' | i}}</span>
            </span>
            {{if others > 0}}
            <span class="list-stat">
                <i class="list-dot unknown"></i><b>{{others}}</b><span class="k">{{'others' | i}}</span>
            </span>
            {{/if}}
            <span class="list-stat">
                <b>{{total}}</b><span class="k">{{'total' | i}}</span>
            </span>
            <span class="list-stat-sep"></span>
            <span class="list-stat">
                <span class="k">{{'memory' | i}}</span>
                <b>{{mem.used}}</b><span class="dim">/ {{mem.total}} {{mem.unit}}</span>
            </span>
            <span class="list-stat">
                <span class="k">{{'processor' | i}}</span>
                <b>{{cpu.used}}</b><span class="dim">/ {{cpu.total}} {{'cores' | i}}</span>
            </span>
            <span class="list-stat">
                <span class="k">{{'storage' | i}}</span>
                <b>{{storage}}</b>
            </span>
        </div>`, data);
    }
}
