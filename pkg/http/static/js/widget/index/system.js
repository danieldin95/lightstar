import {Widget} from "../widget.js";
import {HyperApi} from "../../api/hyperapi.js";
import {formatTime} from "../../lib/time.js";

const RING_CIRCUMFERENCE = 207.35; // 2 * PI * 33, the ring radius used by the template.

export class SystemWid extends Widget {
    // {
    //   id: '#xx'.
    // }
    constructor(props) {
        super(props);
    }

    refresh(data, func) {
        if (typeof data == 'function') {
            func = data;
            data = {};
        }
        new HyperApi({tasks: this.tasks}).get(this, (e) => {
            let resp = e.resp || {};
            let view = this.viewModel(resp);
            $(this.id).html(this.render(view));
            if (func) {
                func({data, resp});
            }
        }, (err) => {
            $(this.id).html(this.renderError(err));
        });
    }

    viewModel(resp) {
        let hyper = resp.hyper || {};
        let version = resp.version || {version: "-", date: "-", commit: ""};
        version.commitShort = (version.commit || "").slice(0, 12);
        version.date = formatTime(version.date) || "-";
        let cpuNum = Number(hyper.cpuNum) || 0;

        // cpuUtils is the idle ratio in per-mille (1000 means fully idle).
        let idle = Number(hyper.cpuUtils);
        if (!Number.isFinite(idle)) {
            idle = 1000;
        }
        let cpuUsedPct = clamp(100 - idle / 10, 0, 100);
        let cpuUsedCores = cpuNum * cpuUsedPct / 100;
        let cpuFreeCores = Math.max(0, cpuNum - cpuUsedCores);

        let memTotal = num(hyper.memTotal);
        let memFree = Math.min(num(hyper.memFree), memTotal);
        let memCached = num(hyper.memCached);
        let memUsed = Math.max(0, memTotal - memFree);
        let memUsedPct = memTotal > 0 ? clamp(memUsed / memTotal * 100, 0, 100) : 0;

        return {
            hyper: hyper,
            version: version,
            cpuNum: cpuNum,
            cpuUsedPct: Math.round(cpuUsedPct),
            cpuDash: (cpuUsedPct / 100 * RING_CIRCUMFERENCE).toFixed(2),
            cpuFreeCores: formatNumber(cpuFreeCores),
            cpuTone: tone(cpuUsedPct),
            memTotal: memTotal,
            memFree: memFree,
            memCached: memCached,
            memUsedPct: Math.round(memUsedPct),
            memDash: (memUsedPct / 100 * RING_CIRCUMFERENCE).toFixed(2),
            memTone: tone(memUsedPct),
        };
    }

    render(data) {
        return this.compile(`
            <article class="dash-card dash-card-res">
                <div class="dash-card-head">
                    <div class="dash-card-heading">
                        <h2 class="dash-card-title">{{'host resources' | i}}</h2>
                        <p class="dash-card-desc">{{'processor and memory usage' | i}}</p>
                    </div>
                    <span class="dash-card-hint">{{'realtime utilization' | i}}</span>
                </div>
                <div class="dash-card-body">
                    <div class="dash-gauges">
                        <div class="dash-gauge">
                            <div class="dash-gauge-ring">
                                <svg viewBox="0 0 80 80" class="dash-ring" aria-hidden="true">
                                    <circle class="dash-ring-track" cx="40" cy="40" r="33"></circle>
                                    <circle class="dash-ring-fill ring-{{cpuTone}}" cx="40" cy="40" r="33"
                                            transform="rotate(-90 40 40)"
                                            stroke-dasharray="{{cpuDash}} ${RING_CIRCUMFERENCE}"></circle>
                                </svg>
                                <div class="dash-gauge-center">
                                    <span class="dash-gauge-pct">{{cpuUsedPct}}<i>%</i></span>
                                    <span class="dash-gauge-cap">{{'used' | i}}</span>
                                </div>
                            </div>
                            <div class="dash-gauge-name">
                                <i class="bi bi-cpu"></i>{{'processor' | i}}
                            </div>
                            <div class="dash-gauge-detail">
                                {{cpuFreeCores}} / {{cpuNum}} {{'free' | i}}
                            </div>
                        </div>
                        <div class="dash-gauge">
                            <div class="dash-gauge-ring">
                                <svg viewBox="0 0 80 80" class="dash-ring" aria-hidden="true">
                                    <circle class="dash-ring-track" cx="40" cy="40" r="33"></circle>
                                    <circle class="dash-ring-fill ring-{{memTone}}" cx="40" cy="40" r="33"
                                            transform="rotate(-90 40 40)"
                                            stroke-dasharray="{{memDash}} ${RING_CIRCUMFERENCE}"></circle>
                                </svg>
                                <div class="dash-gauge-center">
                                    <span class="dash-gauge-pct">{{memUsedPct}}<i>%</i></span>
                                    <span class="dash-gauge-cap">{{'used' | i}}</span>
                                </div>
                            </div>
                            <div class="dash-gauge-name">
                                <i class="bi bi-stack"></i>{{'memory' | i}}
                            </div>
                            <div class="dash-gauge-detail">
                                {{memFree | prettyByte}} / {{memTotal | prettyByte}} {{'free' | i}}
                            </div>
                        </div>
                    </div>
                    <div class="dash-facts">
                        <div class="dash-fact">
                            <span class="dash-fact-label">{{'cached' | i}}</span>
                            <span class="dash-fact-value">{{memCached | prettyByte}}</span>
                        </div>
                        <div class="dash-fact">
                            <span class="dash-fact-label">{{'cores' | i}}</span>
                            <span class="dash-fact-value">{{cpuNum}}</span>
                        </div>
                        <div class="dash-fact">
                            <span class="dash-fact-label">{{'uptime' | i}}</span>
                            <span class="dash-fact-value">{{hyper.uptime | prettyTime}}</span>
                        </div>
                    </div>
                </div>
            </article>
            <article class="dash-card dash-card-info">
                <div class="dash-card-head">
                    <div class="dash-card-heading">
                        <h2 class="dash-card-title">{{'host information' | i}}</h2>
                        <p class="dash-card-desc">{{'hypervisor build and connection' | i}}</p>
                    </div>
                </div>
                <div class="dash-card-body">
                    <dl class="dash-info">
                        <div class="dash-info-row">
                            <dt>{{'hypervisor' | i}}</dt>
                            <dd>{{hyper.name}}</dd>
                        </div>
                        <div class="dash-info-row">
                            <dt>{{'host uri' | i}}</dt>
                            <dd class="dash-info-code">{{hyper.host}}</dd>
                        </div>
                        <div class="dash-info-row">
                            <dt>{{'version' | i}}</dt>
                            <dd>{{version.version}}</dd>
                        </div>
                        <div class="dash-info-row">
                            <dt>{{'built on' | i}}</dt>
                            <dd>{{version.date}}</dd>
                        </div>
                        <div class="dash-info-row">
                            <dt>{{'commit' | i}}</dt>
                            <dd class="dash-info-code" title="{{version.commit}}">{{version.commitShort}}</dd>
                        </div>
                        <div class="dash-info-row">
                            <dt>{{'processor' | i}}</dt>
                            <dd>{{hyper.cpuVendor}}</dd>
                        </div>
                    </dl>
                </div>
            </article>`, data);
    }

    renderError(err) {
        let message = (err && err.statusText) ? err.statusText : "request failed";
        return this.compile(`
            <article class="dash-card dash-card-wide">
                <div class="dash-error">
                    <i class="bi bi-exclamation-triangle"></i>
                    <span>{{'failed to load host information' | i}}</span>
                    <code>${message}</code>
                </div>
            </article>`);
    }
}

// cpu/memory values may arrive as numbers, bytes strings or be missing.
function clamp(value, min, max) {
    if (!Number.isFinite(value)) {
        return min;
    }
    return Math.min(max, Math.max(min, value));
}

function tone(pct) {
    if (pct >= 85) {
        return "crit";
    }
    if (pct >= 65) {
        return "warn";
    }
    return "ok";
}

function formatNumber(value) {
    let n = Number(value);
    if (!Number.isFinite(n)) {
        return "0";
    }
    return Number.isInteger(n) ? String(n) : n.toFixed(1);
}

function num(v) {
    let n = toBytes(v);
    return Number.isFinite(n) ? n : 0;
}

function toBytes(v) {
    if (v === null || v === undefined) {
        return NaN;
    }
    if (typeof v === "number") {
        return v;
    }
    let s = String(v).trim();
    if (s === "") {
        return NaN;
    }
    let m = s.match(/^([0-9]+(?:\.[0-9]+)?)\s*([a-zA-Z]+)?$/);
    if (!m) {
        return Number(s);
    }
    let n = Number(m[1]);
    let u = (m[2] || "").toLowerCase();
    if (u === "" || u === "b") return n;
    if (u === "kb" || u === "kib" || u === "k") return n * 1024;
    if (u === "mb" || u === "mib" || u === "m") return n * 1024 * 1024;
    if (u === "gb" || u === "gib" || u === "g") return n * 1024 * 1024 * 1024;
    if (u === "tb" || u === "tib" || u === "t") return n * 1024 * 1024 * 1024 * 1024;
    return n;
}
