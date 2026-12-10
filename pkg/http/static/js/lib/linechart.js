// Small SVG line chart used by the dashboard performance card. It avoids a
// charting dependency: the payload is already downsampled by the server.
import {zoneOffset} from "./time.js";

const WIDTH = 640;
const HEIGHT = 200;
const PAD = {left: 64, right: 16, top: 14, bottom: 28};

function pad2(value) {
    return String(value).padStart(2, "0");
}

function clock(t, withDate) {
    let date = new Date(Number(t) * 1000);
    let hm = `${pad2(date.getHours())}:${pad2(date.getMinutes())}`;
    if (!withDate) {
        return hm;
    }
    return `${pad2(date.getMonth() + 1)}-${pad2(date.getDate())} ${hm}`;
}

export function formatRate(value) {
    let v = Number(value);
    if (!Number.isFinite(v) || v < 0) {
        v = 0;
    }
    const units = ["B/s", "KiB/s", "MiB/s", "GiB/s", "TiB/s"];
    let unit = 0;
    while (v >= 1024 && unit < units.length - 1) {
        v /= 1024;
        unit++;
    }
    let digits = 0;
    if (v < 10) {
        digits = 2;
    } else if (v < 100) {
        digits = 1;
    }
    return `${v.toFixed(digits)} ${units[unit]}`;
}

export function niceMax(value) {
    let v = Number(value);
    if (!Number.isFinite(v) || v <= 0) {
        return 1;
    }
    let exp = Math.pow(10, Math.floor(Math.log10(v)));
    let f = v / exp;
    let n = f <= 1 ? 1 : f <= 2 ? 2 : f <= 5 ? 5 : 10;
    return n * exp;
}

function valueOf(point, key) {
    let v = Number(point[key]);
    return Number.isFinite(v) ? Math.max(0, v) : 0;
}

export function lineChart(points, series, opts = {}) {
    if (!Array.isArray(points) || points.length === 0) {
        return `<div class="line-chart-empty">${opts.empty || "No data"}</div>`;
    }
    let yFormat = opts.yFormat || ((v) => String(Math.round(v)));
    let yMax = Number(opts.yMax);
    if (!Number.isFinite(yMax) || yMax <= 0) {
        let peak = 0;
        for (let s of series) {
            for (let p of points) {
                peak = Math.max(peak, valueOf(p, s.key));
            }
        }
        yMax = niceMax(peak);
    }
    // The selected range is the x-axis window, not the first/last sample, so
    // 2h and 24h always show their full span and the plot slides with "now".
    let t0 = Number(opts.start);
    let t1 = Number(opts.end);
    if (!Number.isFinite(t0) || !Number.isFinite(t1) || t1 <= t0) {
        t0 = Number(points[0].t);
        t1 = Number(points[points.length - 1].t);
    }
    const span = Math.max(1, t1 - t0);
    const plotW = WIDTH - PAD.left - PAD.right;
    const plotH = HEIGHT - PAD.top - PAD.bottom;
    const x = (t) => {
        const ratio = (Number(t) - t0) / span;
        return PAD.left + Math.min(1, Math.max(0, ratio)) * plotW;
    };
    const y = (v) => PAD.top + plotH - (Math.min(Math.max(v, 0), yMax) / yMax) * plotH;

    let out = `<svg class="line-chart" viewBox="0 0 ${WIDTH} ${HEIGHT}" role="img" aria-hidden="true">`;

    // Horizontal grid and y labels, plus tick marks on the y axis.
    const ticks = opts.yTicks || 4;
    for (let i = 0; i <= ticks; i++) {
        let value = yMax * i / ticks;
        let py = y(value);
        out += `<line class="line-chart-grid" x1="${PAD.left}" y1="${py.toFixed(1)}" x2="${WIDTH - PAD.right}" y2="${py.toFixed(1)}"></line>`;
        out += `<line class="line-chart-tick" x1="${PAD.left - 4}" y1="${py.toFixed(1)}" x2="${PAD.left}" y2="${py.toFixed(1)}"></line>`;
        out += `<text class="line-chart-axis" x="${PAD.left - 9}" y="${(py + 3).toFixed(1)}" text-anchor="end">${yFormat(value)}</text>`;
    }

    // Coordinate axes.
    const plotBottom = PAD.top + plotH;
    out += `<line class="line-chart-axis-line" x1="${PAD.left}" y1="${PAD.top}" x2="${PAD.left}" y2="${plotBottom}"></line>`;
    out += `<line class="line-chart-axis-line" x1="${PAD.left}" y1="${plotBottom}" x2="${WIDTH - PAD.right}" y2="${plotBottom}"></line>`;

    // Three clock labels: start, middle and end of the window.
    // A 24h window starts and ends at the same clock time; add the date so
    // the first and last labels are not identical.
    const withDate = span >= 12 * 60 * 60;
    const xTicks = 4;
    for (let i = 0; i <= xTicks; i++) {
        let px = PAD.left + plotW * i / xTicks;
        let anchor = i === 0 ? "start" : (i === xTicks ? "end" : "middle");
        out += `<line class="line-chart-tick" x1="${px.toFixed(1)}" y1="${plotBottom}" x2="${px.toFixed(1)}" y2="${plotBottom + 4}"></line>`;
        out += `<text class="line-chart-axis" x="${px.toFixed(1)}" y="${HEIGHT - 8}" text-anchor="${anchor}">${clock(t0 + span * i / xTicks, withDate)}</text>`;
    }
    // The axis reads in the browser's zone; name the offset once so the window
    // is never mistaken for another zone.
    out += `<text class="line-chart-axis" x="${WIDTH - PAD.right}" y="${PAD.top - 4}" text-anchor="end">${zoneOffset(new Date(Number(t1) * 1000))}</text>`;

    // One polyline per series plus a dot for the newest sample.
    for (let s of series) {
        let d = "";
        for (let i = 0; i < points.length; i++) {
            let px = x(points[i].t);
            let py = y(valueOf(points[i], s.key));
            d += `${i === 0 ? "M" : "L"}${px.toFixed(1)} ${py.toFixed(1)}`;
        }
        let dash = s.dash ? ` stroke-dasharray="${s.dash}"` : "";
        out += `<path class="line-chart-line" d="${d}" fill="none" stroke="${s.color}"${dash} vector-effect="non-scaling-stroke"></path>`;
        let last = points[points.length - 1];
        let dotRadius = Number(s.dotRadius);
        if (!Number.isFinite(dotRadius) || dotRadius <= 0) {
            dotRadius = 2.6;
        }
        out += `<circle cx="${x(last.t).toFixed(1)}" cy="${y(valueOf(last, s.key)).toFixed(1)}" r="${dotRadius}" fill="${s.color}" stroke="#0b1220" stroke-width="1"></circle>`;
    }
    out += `</svg>`;
    return out;
}
