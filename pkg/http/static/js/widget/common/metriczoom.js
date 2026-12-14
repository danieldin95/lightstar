// Full monitoring chart behind a sparkline tile: axes, hover values and a
// range switch that re-reads the node history. The dashboard tiles keep the
// one-hour sparkline for a glance; this dialog is where the operator gets the
// complete coordinates and a longer window.
import {lineChart, bindChartHover} from "../../lib/linechart.js";
import {I18N} from "../../lib/i18n.js";
import {hideModal} from "../../lib/modal.js";

// Ranges the node history endpoints accept (?range=).
export const METRIC_RANGES = ["1h", "6h", "24h"];

const escapeHtml = (value) => $("<div>").text(value == null ? "" : String(value)).html();

const escapeAttr = (value) => escapeHtml(value).replace(/"/g, "&quot;");

// openMetricZoom builds the dialog and returns {close}. Callers only provide
// how to read and draw their own metric:
//   title     localised dialog title
//   subtitle  item name shown after the title
//   range     initial range (default "1h")
//   load      (range, done, fail) => void, fetches the stats
//   draw      (stats) => {points, series, opts} for lineChart
//   meta      (stats) => html summary line
//   empty     empty-state text
export function openMetricZoom(options) {
    options = options || {};
    const title = String(options.title || "");
    const subtitle = String(options.subtitle || "");
    const empty = options.empty || I18N.i("no data");
    let range = METRIC_RANGES.indexOf(options.range) >= 0 ? options.range : METRIC_RANGES[0];
    let stats = null;
    let busy = false;

    const modal = $(`
        <div id="metric-zoom-modal" class="modal fade gu-zoom-modal" tabindex="-1" role="dialog"
             aria-hidden="true" aria-labelledby="metric-zoom-title">
            <div class="modal-dialog modal-dialog-centered modal-lg gu-zoom-dialog" role="document">
                <div class="modal-content">
                    <div class="modal-header">
                        <h5 class="modal-title" id="metric-zoom-title">${escapeHtml(title)}
                            <span class="text-muted">${escapeHtml(subtitle ? ` · ${subtitle}` : "")}</span></h5>
                        <button type="button" class="close" data-metric-close
                                aria-label="${escapeAttr(I18N.i("close"))}"><span aria-hidden="true">&times;</span></button>
                    </div>
                    <div class="modal-body">
                        <div class="d-flex align-items-center flex-wrap mb-2">
                            <div class="gu-zoom-meta mr-auto" data-metric-meta></div>
                            <div class="btn-group btn-group-sm" role="group"
                                 aria-label="${escapeAttr(I18N.i("time range"))}">
                                ${METRIC_RANGES.map((item) => `<button type="button"
                                    class="btn btn-outline-info${item === range ? " active" : ""}"
                                    data-metric-range="${item}">${item}</button>`).join("")}
                            </div>
                        </div>
                        <div data-metric-chart></div>
                        <p class="gu-chart-hint">${escapeHtml(I18N.i("hover a point for its values"))}</p>
                        <div class="alert alert-danger d-none mt-2 mb-0 py-2" role="alert"
                             data-metric-error></div>
                    </div>
                    <div class="modal-footer">
                        <button type="button" class="btn btn-outline-dark btn-sm"
                                data-metric-close>${escapeHtml(I18N.i("close"))}</button>
                    </div>
                </div>
            </div>
        </div>`);

    const error = (message) => {
        const box = modal.find("[data-metric-error]");
        if (!message) {
            box.addClass("d-none").text("");
            return;
        }
        box.removeClass("d-none").text(String(message));
    };

    const render = () => {
        if (!stats || typeof options.draw !== "function") {
            return;
        }
        const view = options.draw(stats) || {};
        const points = Array.isArray(view.points) ? view.points : [];
        const series = Array.isArray(view.series) ? view.series : [];
        const opts = Object.assign({empty}, view.opts || {});
        const chart = modal.find("[data-metric-chart]");
        chart.html(lineChart(points, series, opts));
        bindChartHover(chart.find(".line-chart-frame")[0], points, series, opts);
        modal.find("[data-metric-meta]").html(
            typeof options.meta === "function" ? options.meta(stats) : "");
    };

    const select = (next) => {
        const value = METRIC_RANGES.indexOf(next) >= 0 ? next : METRIC_RANGES[0];
        range = value;
        modal.find("[data-metric-range]").removeClass("active")
            .filter(`[data-metric-range="${value}"]`).addClass("active");
        error("");
        if (typeof options.load !== "function") {
            return;
        }
        busy = true;
        options.load(value, (resp) => {
            busy = false;
            stats = resp || {};
            render();
        }, (err) => {
            busy = false;
            error((err && (err.message || err.statusText)) || I18N.i("failed"));
        });
    };

    const close = () => hideModal(modal);

    modal.on("click", "[data-metric-close]", () => close());
    modal.on("click", "[data-metric-range]", (e) => {
        e.preventDefault();
        if (!busy) {
            select($(e.currentTarget).attr("data-metric-range"));
        }
    });
    // Navigating away (hash change) must not leave the dialog over the new
    // page: Bootstrap would keep the backdrop and the scroll lock behind.
    const onRoute = () => close();
    window.addEventListener("hashchange", onRoute);
    modal.on("hidden.bs.modal.metriczoom", () => {
        window.removeEventListener("hashchange", onRoute);
        if (modal.parent().length === 0) {
            return;
        }
        modal.remove();
    });

    modal.appendTo(document.body);
    modal.modal("show");
    select(range);

    return {close};
}
