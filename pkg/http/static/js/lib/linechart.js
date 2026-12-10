// Small SVG line chart used by the dashboard monitoring cards. It avoids a
// charting dependency: the payload is already downsampled by the server. One
// chart can carry two axes (for example CPU percent on the left and bytes per
// second on the right), keeps the lines thin, prints clock-aligned coordinates
// and, when enabled, reports the value under the pointer.
import {zoneOffset} from "./time.js";

const WIDTH = 640;
const HEIGHT = 200;
const LINE_WIDTH = 1.2;
const DOT_RADIUS = 1.8;
// Clock-aligned steps for the x axis, from one minute to one day. The first
// step that keeps the label count under the limit wins.
const TICK_STEPS = [60, 120, 300, 600, 900, 1200, 1800, 3600, 5400, 7200, 10800, 14400, 21600, 43200, 86400];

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

function escapeAttr(value) {
    return String(value == null ? "" : value).replace(/[&<>"']/g, (c) => ({
        "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;",
    }[c]));
}

function number(value, fallback) {
    let v = Number(value);
    return Number.isFinite(v) ? v : fallback;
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

// niceRateMax rounds a bytes-per-second peak up to a whole binary unit
// (1 KiB/s, 512 KiB/s, 2 MiB/s, ...) so the rate axis prints round labels.
export function niceRateMax(value) {
    let v = Number(value);
    if (!Number.isFinite(v) || v <= 0) {
        v = 1;
    }
    let exp = 0;
    while (v > 1024 && exp < 4) {
        v /= 1024;
        exp += 1;
    }
    let n = 1;
    while (n < v) {
        n *= 2;
    }
    return Math.max(1024, n * Math.pow(1024, exp));
}

// axisMax picks the explicit maximum, the binary rate maximum or the decimal
// nice maximum of the peak, in that order.
function axisMax(opts, axis, peak) {
    // yMax is the older single-axis name used by the performance card.
    let legacy = axis === "left" ? number(opts.yMax, 0) : 0;
    let fixed = number(opts[`${axis}Max`], legacy);
    if (fixed > 0) {
        return fixed;
    }
    if (opts[`${axis}Nice`] === "rate" || (axis === "left" && opts.yNice === "rate")) {
        return niceRateMax(peak);
    }
    return niceMax(peak);
}

function seriesValue(point, key) {
    let v = Number(point[key]);
    return Number.isFinite(v) ? Math.max(0, v) : 0;
}

function axisPeak(points, series, axis) {
    let peak = 0;
    for (let s of series) {
        if ((s.axis || "left") !== axis) {
            continue;
        }
        for (let p of points) {
            peak = Math.max(peak, seriesValue(p, s.key));
        }
    }
    return peak;
}

function tickStep(span, limit) {
    for (let step of TICK_STEPS) {
        if (span / step <= limit) {
            return step;
        }
    }
    return TICK_STEPS[TICK_STEPS.length - 1];
}

// chartGeometry computes the shared scales of a chart. lineChart renders with
// it and bindChartHover maps pointer positions back through it, so the two
// cannot drift apart.
export function chartGeometry(points, series, opts = {}) {
    series = Array.isArray(series) ? series : [];
    const width = number(opts.width, WIDTH);
    const height = number(opts.height, HEIGHT);
    const hasRight = series.some((s) => (s.axis || "left") === "right");
    // Rate labels ("1023 KiB/s") are wider than percentages, so those axes
    // reserve more room for their text.
    const leftRate = opts.leftFormat === formatRate || opts.yFormat === formatRate;
    const rightRate = opts.rightFormat === formatRate;
    const pad = Object.assign({
        left: leftRate ? 64 : (hasRight ? 56 : 48),
        right: rightRate ? 72 : (hasRight ? 66 : 16),
        top: 16,
        bottom: 30,
    }, opts.pad || {});
    let t0 = Number(opts.start);
    let t1 = Number(opts.end);
    if (!Number.isFinite(t0) || !Number.isFinite(t1) || t1 <= t0) {
        t0 = Number(points[0].t);
        t1 = Number(points[points.length - 1].t);
    }
    const span = Math.max(1, t1 - t0);
    const plotW = Math.max(1, width - pad.left - pad.right);
    const plotH = Math.max(1, height - pad.top - pad.bottom);
    const leftMax = axisMax(opts, "left", axisPeak(points, series, "left"));
    const rightMax = axisMax(opts, "right", axisPeak(points, series, "right"));
    const times = points.map((p) => Number(p.t));
    const x = (t) => {
        const ratio = (Number(t) - t0) / span;
        return pad.left + Math.min(1, Math.max(0, ratio)) * plotW;
    };
    const leftY = (v) => pad.top + plotH - (Math.min(Math.max(v, 0), leftMax) / leftMax) * plotH;
    const rightY = (v) => pad.top + plotH - (Math.min(Math.max(v, 0), rightMax) / rightMax) * plotH;
    const timeAt = (px) => {
        const ratio = (px - pad.left) / plotW;
        return t0 + Math.min(1, Math.max(0, ratio)) * span;
    };
    const nearestIndex = (t) => {
        let lo = 0;
        let hi = times.length - 1;
        if (t <= times[lo]) {
            return lo;
        }
        if (t >= times[hi]) {
            return hi;
        }
        while (lo + 1 < hi) {
            const mid = (lo + hi) >> 1;
            if (times[mid] <= t) {
                lo = mid;
            } else {
                hi = mid;
            }
        }
        return (t - times[lo] <= times[hi] - t) ? lo : hi;
    };
    return {
        width, height, pad, plotW, plotH, t0, t1, span,
        leftMax, rightMax, hasRight,
        x, leftY, rightY, timeAt, nearestIndex,
        withDate: span >= 12 * 60 * 60,
    };
}

// seriesPath builds the polyline of one series in the coordinates of geo.
function seriesPath(points, s, geo) {
    const axisY = (s.axis || "left") === "right" ? geo.rightY : geo.leftY;
    let d = "";
    for (let i = 0; i < points.length; i++) {
        let px = geo.x(points[i].t);
        let py = axisY(seriesValue(points[i], s.key));
        d += `${i === 0 ? "M" : "L"}${px.toFixed(1)} ${py.toFixed(1)}`;
    }
    return d;
}

// lineChart renders one frame: coordinate axes with labels, a subtle grid, one
// thin polyline per series and, when opts.hover is set, a crosshair and a
// tooltip shell that bindChartHover fills in.
export function lineChart(points, series, opts = {}) {
    if (!Array.isArray(points) || points.length === 0) {
        return `<div class="line-chart-empty">${opts.empty || "No data"}</div>`;
    }
    series = Array.isArray(series) ? series : [];
    const geo = chartGeometry(points, series, opts);
    const {width, height, pad, plotW, plotH} = geo;
    const leftFormat = opts.leftFormat || opts.yFormat || ((v) => String(Math.round(v)));
    const rightFormat = opts.rightFormat || leftFormat;
    const leftTicks = number(opts.leftTicks, number(opts.yTicks, 4));
    const rightTicks = number(opts.rightTicks, 4);
    const plotBottom = pad.top + plotH;

    let out = "";
    if (opts.clickable) {
        out += `<div class="line-chart-frame is-clickable" role="button" tabindex="0"` +
            ` aria-label="${escapeAttr(opts.label || "Enlarge chart")}">`;
    } else {
        out += `<div class="line-chart-frame">`;
    }
    out += `<svg class="line-chart" viewBox="0 0 ${width} ${height}" role="img" aria-hidden="true">`;

    // Horizontal grid and left axis labels.
    for (let i = 0; i <= leftTicks; i++) {
        let value = geo.leftMax * i / leftTicks;
        let py = geo.leftY(value);
        out += `<line class="line-chart-grid" x1="${pad.left}" y1="${py.toFixed(1)}" x2="${width - pad.right}" y2="${py.toFixed(1)}"></line>`;
        out += `<line class="line-chart-tick" x1="${pad.left - 4}" y1="${py.toFixed(1)}" x2="${pad.left}" y2="${py.toFixed(1)}"></line>`;
        out += `<text class="line-chart-axis" x="${pad.left - 8}" y="${(py + 3).toFixed(1)}" text-anchor="end">${leftFormat(value)}</text>`;
    }

    // A right axis labels the series with the other unit (bytes per second).
    if (geo.hasRight) {
        for (let i = 0; i <= rightTicks; i++) {
            let value = geo.rightMax * i / rightTicks;
            let py = geo.rightY(value);
            out += `<line class="line-chart-tick" x1="${width - pad.right}" y1="${py.toFixed(1)}" x2="${width - pad.right + 4}" y2="${py.toFixed(1)}"></line>`;
            out += `<text class="line-chart-axis" x="${width - pad.right + 8}" y="${(py + 3).toFixed(1)}" text-anchor="start">${rightFormat(value)}</text>`;
        }
    }

    // Coordinate axes.
    out += `<line class="line-chart-axis-line" x1="${pad.left}" y1="${pad.top}" x2="${pad.left}" y2="${plotBottom}"></line>`;
    out += `<line class="line-chart-axis-line" x1="${pad.left}" y1="${plotBottom}" x2="${width - pad.right}" y2="${plotBottom}"></line>`;
    if (geo.hasRight) {
        out += `<line class="line-chart-axis-line" x1="${width - pad.right}" y1="${pad.top}" x2="${width - pad.right}" y2="${plotBottom}"></line>`;
    }

    // Clock-aligned x labels and vertical grid lines. A 24h window starts and
    // ends at the same clock time, so the date is added to the label then.
    const step = Number(opts.xTickStep) || tickStep(geo.span, number(opts.xTicks, 6));
    const first = Math.ceil(geo.t0 / step) * step;
    for (let t = first; t <= geo.t1; t += step) {
        let px = geo.x(t);
        let anchor = "middle";
        if (px < pad.left + 26) {
            anchor = "start";
        } else if (px > width - pad.right - 26) {
            anchor = "end";
        }
        out += `<line class="line-chart-grid" x1="${px.toFixed(1)}" y1="${pad.top}" x2="${px.toFixed(1)}" y2="${plotBottom}"></line>`;
        out += `<line class="line-chart-tick" x1="${px.toFixed(1)}" y1="${plotBottom}" x2="${px.toFixed(1)}" y2="${plotBottom + 4}"></line>`;
        out += `<text class="line-chart-axis" x="${px.toFixed(1)}" y="${height - 8}" text-anchor="${anchor}">${clock(t, geo.withDate)}</text>`;
    }
    // The axis reads in the browser's zone; name the offset once so the window
    // is never mistaken for another zone.
    out += `<text class="line-chart-axis" x="${width - pad.right}" y="${pad.top - 5}" text-anchor="end">${zoneOffset(new Date(geo.t1 * 1000))}</text>`;

    // One thin polyline per series plus a dot for the newest sample.
    for (let s of series) {
        const axisY = (s.axis || "left") === "right" ? geo.rightY : geo.leftY;
        const dash = s.dash ? ` stroke-dasharray="${s.dash}"` : "";
        const strokeWidth = number(s.width, LINE_WIDTH);
        out += `<path class="line-chart-line" d="${seriesPath(points, s, geo)}" fill="none" stroke="${s.color}"${dash}` +
            ` stroke-width="${strokeWidth}" vector-effect="non-scaling-stroke"></path>`;
        let last = points[points.length - 1];
        let dotRadius = number(s.dotRadius, DOT_RADIUS);
        if (dotRadius > 0) {
            out += `<circle class="line-chart-dot" cx="${geo.x(last.t).toFixed(1)}"` +
                ` cy="${axisY(seriesValue(last, s.key)).toFixed(1)}" r="${dotRadius}"` +
                ` fill="${s.color}" stroke="#0d0d0d" stroke-width="1"></circle>`;
        }
    }

    if (opts.hover) {
        out += `<line class="line-chart-crosshair" x1="0" y1="${pad.top}" x2="0" y2="${plotBottom}" style="display:none"></line>`;
        for (let i = 0; i < series.length; i++) {
            out += `<circle class="line-chart-hover-dot" data-series="${i}" r="2.6" fill="${series[i].color}"` +
                ` stroke="#0d0d0d" stroke-width="1" style="display:none"></circle>`;
        }
    }
    out += `</svg>`;
    if (opts.hover) {
        out += `<div class="line-chart-tip" role="presentation" style="display:none"></div>`;
    }
    out += `</div>`;
    return out;
}

// sparkline renders a compact trend for one row: only the thin polylines, no
// axes, labels, grid, dots or tooltip. The row click opens lineChart with the
// full coordinates instead.
export function sparkline(points, series, opts = {}) {
    if (!Array.isArray(points) || points.length === 0) {
        return `<span class="line-spark-empty" aria-hidden="true"></span>`;
    }
    series = Array.isArray(series) ? series : [];
    const width = number(opts.width, 220);
    const height = number(opts.height, 44);
    const geo = chartGeometry(points, series, Object.assign({}, opts, {
        width, height,
        pad: Object.assign({left: 0, right: 0, top: 3, bottom: 3}, opts.pad || {}),
    }));
    let out = `<svg class="line-spark" viewBox="0 0 ${width} ${height}"` +
        ` preserveAspectRatio="none" role="img" aria-hidden="true">`;
    for (let s of series) {
        const dash = s.dash ? ` stroke-dasharray="${s.dash}"` : "";
        out += `<path class="line-spark-line" d="${seriesPath(points, s, geo)}" fill="none"` +
            ` stroke="${s.color}"${dash} stroke-width="${number(s.width, LINE_WIDTH)}"` +
            ` vector-effect="non-scaling-stroke"></path>`;
    }
    out += `</svg>`;
    return out;
}

// bindChartHover turns pointer movement over a rendered chart into a crosshair
// and a tooltip. The widget calls it after inserting the markup; a refresh
// replaces the nodes, which drops the old listeners with them.
export function bindChartHover(frame, points, series, opts = {}) {
    if (!frame || !Array.isArray(points) || points.length === 0) {
        return;
    }
    const svg = frame.querySelector("svg.line-chart");
    const tip = frame.querySelector(".line-chart-tip");
    const crosshair = frame.querySelector(".line-chart-crosshair");
    if (!svg || !tip || !crosshair) {
        return;
    }
    const geo = chartGeometry(points, series || [], opts);
    const leftFormat = opts.leftFormat || opts.yFormat || ((v) => String(Math.round(v)));
    const rightFormat = opts.rightFormat || leftFormat;
    const dots = Array.from(frame.querySelectorAll(".line-chart-hover-dot"));
    const tipFor = opts.tip || ((point) => defaultTip(point, series || [], leftFormat, rightFormat, geo));

    const hide = () => {
        crosshair.style.display = "none";
        tip.style.display = "none";
        for (let dot of dots) {
            dot.style.display = "none";
        }
    };
    const move = (event) => {
        const rect = svg.getBoundingClientRect();
        if (rect.width <= 0) {
            return;
        }
        const frameRect = frame.getBoundingClientRect();
        const px = (event.clientX - rect.left) * (geo.width / rect.width);
        if (px < geo.pad.left || px > geo.width - geo.pad.right) {
            hide();
            return;
        }
        const point = points[geo.nearestIndex(geo.timeAt(px))];
        const cx = geo.x(point.t);
        crosshair.setAttribute("x1", cx.toFixed(1));
        crosshair.setAttribute("x2", cx.toFixed(1));
        crosshair.style.display = "";
        for (let i = 0; i < dots.length; i++) {
            const s = series[i];
            const axisY = (s.axis || "left") === "right" ? geo.rightY : geo.leftY;
            dots[i].setAttribute("cx", cx.toFixed(1));
            dots[i].setAttribute("cy", axisY(seriesValue(point, s.key)).toFixed(1));
            dots[i].style.display = "";
        }
        tip.innerHTML = tipFor(point);
        tip.style.display = "block";
        const left = (event.clientX - frameRect.left);
        tip.style.left = `${left}px`;
        tip.style.top = "8px";
        tip.classList.toggle("is-left", left > frameRect.width * 0.55);
    };

    frame.addEventListener("pointermove", move);
    frame.addEventListener("pointerleave", hide);
    frame.addEventListener("blur", hide);
}

// defaultTip lists every series value at the hovered point when the caller does
// not supply its own formatter.
function defaultTip(point, series, leftFormat, rightFormat, geo) {
    let out = `<div class="line-chart-tip-time">${escapeAttr(clock(point.t, geo.withDate))} ${escapeAttr(zoneOffset(new Date(Number(point.t) * 1000)))}</div>`;
    for (let s of series) {
        const format = (s.axis || "left") === "right" ? rightFormat : leftFormat;
        out += `<div class="line-chart-tip-row"><i style="background:${s.color}"></i>` +
            `<span>${escapeAttr(s.label || s.key)}</span><b>${escapeAttr(format(seriesValue(point, s.key)))}</b></div>`;
    }
    return out;
}
