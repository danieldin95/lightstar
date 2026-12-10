// Dashboard chart rendering.
//
// The line chart is plain SVG built from a string, so the coordinate geometry,
// axis labels and hover wiring can be checked without a browser or a server.
// Rendering runs in the local zone; the assertions only look at label shapes
// and clock-aligned minutes so they do not depend on where the test runs.
//
// Node.js 20+; no browser or server needed.
import assert from "node:assert/strict";

import {
    bindChartHover, chartGeometry, formatRate, lineChart, niceMax, niceRateMax, sparkline,
} from "../pkg/http/static/js/lib/linechart.js";

const now = 1796873600; // 2026-12-10T07:33:20Z
const points = [];
for (let i = 0; i < 120; i++) {
    points.push({
        t: now - 3600 + i * 30,
        cpu: 40 + 10 * Math.sin(i / 10),
        read: 1e6 + i * 1000,
        write: 2e6,
    });
}

let checks = 0;
const ok = (name, condition, detail) => {
    checks += 1;
    if (condition) {
        console.log(`PASS ${name}`);
        return;
    }
    assert.fail(`${name}${detail ? ": " + detail : ""}`);
};

const texts = (svg) => [...svg.matchAll(/<text[^>]*>([^<]*)<\/text>/g)].map((m) => m[1]);

// --- unit helpers ---------------------------------------------------------
ok("formatRate keeps small rates in B/s", formatRate(512) === "512 B/s", formatRate(512));
ok("formatRate switches to MiB/s", formatRate(2 * 1024 * 1024) === "2.00 MiB/s", formatRate(2 * 1024 * 1024));
ok("formatRate treats negatives as zero", formatRate(-1) === "0.00 B/s", formatRate(-1));
ok("niceMax rounds to 1/2/5/10", niceMax(37) === 50 && niceMax(123) === 200 && niceMax(0) === 1);
ok("niceRateMax uses binary units", niceRateMax(2e6) === 2 * 1024 * 1024, String(niceRateMax(2e6)));
ok("niceRateMax keeps a floor of 1 KiB/s", niceRateMax(0) === 1024, String(niceRateMax(0)));

// --- geometry -------------------------------------------------------------
const series = [
    {key: "cpu", color: "#38bdf8", axis: "left"},
    {key: "read", color: "#34d399", axis: "right"},
    {key: "write", color: "#fbbf24", axis: "right", dash: "5 4"},
];
const geo = chartGeometry(points, series, {
    start: now - 3600, end: now, width: 640, height: 224, leftMax: 100, rightNice: "rate",
});
ok("the left edge maps to the window start", Math.abs(geo.x(now - 3600) - geo.pad.left) < 0.01, String(geo.x(now - 3600)));
ok("the right edge maps to the window end", Math.abs(geo.x(now) - (geo.width - geo.pad.right)) < 0.01);
ok("100% sits on the top grid line", Math.abs(geo.leftY(100) - geo.pad.top) < 0.01);
ok("zero sits on the bottom axis", Math.abs(geo.leftY(0) - (geo.pad.top + geo.plotH)) < 0.01);
ok("values above the maximum are clamped", geo.leftY(150) === geo.leftY(100));
ok("the right axis uses its own maximum", Math.abs(geo.rightY(geo.rightMax) - geo.pad.top) < 0.01, String(geo.rightMax));
ok("a dual axis reserves room on both sides", geo.hasRight && geo.pad.right > 40 && geo.pad.left > 40);
ok("timeAt inverts x", Math.abs(geo.timeAt(geo.x(now - 1800)) - (now - 1800)) < 0.01);
ok("nearestIndex finds the closest sample",
    geo.nearestIndex(now - 3600 + 16) === 1 && geo.nearestIndex(now - 3600 + 14) === 0,
    `${geo.nearestIndex(now - 3600 + 16)}/${geo.nearestIndex(now - 3600 + 14)}`);
ok("pointer positions outside the window stay inside the plot",
    geo.timeAt(0) === now - 3600 && geo.timeAt(geo.width) === now);
ok("an explicit window does not depend on the first sample",
    chartGeometry(points, series, {start: now - 7200, end: now}).x(now - 7200) === geo.pad.left);

const rateGeo = chartGeometry(points, [{key: "rx", color: "#34d399"}], {
    leftFormat: formatRate, width: 640, height: 200,
});
ok("a rate axis reserves room for labels like 1023 KiB/s", rateGeo.pad.left >= 64, String(rateGeo.pad.left));
const rightRateGeo = chartGeometry(points, [{key: "read", color: "#34d399", axis: "right"}], {
    leftFormat: (v) => `${v}%`, rightFormat: formatRate, width: 640, height: 200,
});
ok("a right rate axis reserves room for its labels", rightRateGeo.pad.right >= 70, String(rightRateGeo.pad.right));

// --- dual-axis chart ------------------------------------------------------
const html = lineChart(points, series, {
    start: now - 3600, end: now, width: 640, height: 224,
    leftMax: 100,
    leftFormat: (v) => `${Math.round(v)}%`,
    rightFormat: formatRate,
    rightNice: "rate",
    hover: true,
    clickable: true,
    label: "Enlarge chart",
});
const labels = texts(html);
const clockLabels = labels.filter((v) => /^\d{2}:\d{2}$/.test(v));
const minutes = (value) => {
    const [h, m] = value.split(":").map(Number);
    return h * 60 + m;
};
ok("the chart has no undefined coordinates", !/NaN|undefined/.test(html));
ok("the left axis prints percentages", ["0%", "25%", "50%", "75%", "100%"].every((v) => labels.includes(v)),
    labels.join(" | "));
ok("the right axis prints rate labels",
    labels.filter((v) => /\d+(\.\d+)? (B|KiB|MiB|GiB|TiB)\/s$/.test(v)).length >= 3, labels.join(" | "));
ok("the right axis top is the rounded peak",
    labels.includes(formatRate(geo.rightMax)), labels.join(" | "));
ok("clock labels land on aligned steps",
    clockLabels.every((v, i) => {
        if (i === 0) {
            return true;
        }
        return (minutes(v) - minutes(clockLabels[i - 1]) + 60) % 60 === 10;
    }),
    clockLabels.join(" | "));
ok("one hour has between five and eight clock labels",
    clockLabels.length >= 5 && clockLabels.length <= 8, clockLabels.join(" | "));
ok("the zone offset is named once", labels.filter((v) => /^[+-]\d{2}:\d{2}$/.test(v)).length === 1);

const paths = [...html.matchAll(/<path class="line-chart-line"[^>]*>/g)].map((m) => m[0]);
ok("one thin path per series", paths.length === 3 &&
    paths.every((p) => p.includes('stroke-width="1.2"')), paths.join("\n"));
ok("a dashed series keeps its dash pattern", paths.some((p) => p.includes('stroke-dasharray="5 4"')));
ok("each series ends with a small dot",
    (html.match(/class="line-chart-dot"[^>]*r="1\.8"/g) || []).length === 3);
ok("the crosshair and tooltip ship with hover", html.includes("line-chart-crosshair") &&
    html.includes("line-chart-tip") && (html.match(/line-chart-hover-dot/g) || []).length === 3);
ok("a clickable chart is a keyboard button",
    html.includes('class="line-chart-frame is-clickable"') && html.includes('role="button"') &&
    html.includes('tabindex="0"') && html.includes('aria-label="Enlarge chart"'));

// --- single-axis compatibility (performance card) -------------------------
const single = lineChart(points, [{key: "cpu", color: "#38bdf8"}], {
    start: now - 3600, end: now,
    yMax: 100,
    yFormat: (v) => `${Math.round(v)}%`,
});
const singleLabels = texts(single);
ok("a single-axis chart keeps its y range", singleLabels.includes("0%") && singleLabels.includes("100%"));
ok("a single-axis chart has no rate labels",
    !singleLabels.some((v) => /\/s$/.test(v)), singleLabels.join(" | "));
ok("a single-axis chart draws no right axis",
    (single.match(/class="line-chart-axis-line"/g) || []).length === 2);
ok("a single-axis chart has no hover shell",
    !single.includes("line-chart-tip") && !single.includes("is-clickable"));

const rounded = lineChart([{t: now, rx: 2 * 1024 * 1024}], [{key: "rx", color: "#34d399"}], {
    start: now - 60, end: now,
    yFormat: formatRate,
    yNice: "rate",
});
ok("the rate option rounds the left axis too",
    texts(rounded).includes(formatRate(2 * 1024 * 1024)), texts(rounded).join(" | "));

// --- compact sparkline ----------------------------------------------------
const spark = sparkline(points, series, {
    start: now - 3600, end: now, width: 220, height: 44, leftMax: 100, rightNice: "rate",
});
const sparkPaths = [...spark.matchAll(/<path class="line-spark-line"[^>]*>/g)].map((m) => m[0]);
ok("the sparkline keeps only the three thin lines", sparkPaths.length === 3 &&
    sparkPaths.every((p) => p.includes('stroke-width="1.2"')), sparkPaths.join("\n"));
ok("the sparkline prints no coordinates", !spark.includes("<text") && !spark.includes("<line") &&
    !spark.includes("line-chart-") && !spark.includes("line-spark-tip"));
ok("the sparkline spans the whole cell", spark.includes('viewBox="0 0 220 44"') &&
    spark.includes('preserveAspectRatio="none"'));
ok("an empty sparkline renders a placeholder",
    sparkline([], series, {}) === '<span class="line-spark-empty" aria-hidden="true"></span>');

// --- windows, empty data and guards --------------------------------------
const daily = lineChart(points, [{key: "cpu", color: "#38bdf8"}], {
    start: now - 24 * 3600, end: now,
});
ok("a 24 hour window labels the date",
    texts(daily).some((v) => /^\d{2}-\d{2} \d{2}:\d{2}$/.test(v)), texts(daily).join(" | "));

ok("empty data renders the empty state",
    lineChart([], [], {empty: "No data"}) === '<div class="line-chart-empty">No data</div>');
ok("hover binding tolerates an empty chart", bindChartHover(null, points, series, {}) === undefined);

console.log(`\n${checks} checks passed`);
