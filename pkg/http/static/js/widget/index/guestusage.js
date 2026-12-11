import {Widget} from "../widget.js";
import {InstanceApi} from "../../api/instanceapi.js";
import {I18N} from "../../lib/i18n.js";
import {Location} from "../../lib/location.js";
import {escapeHtml} from "../datastore/usagecard.js";
import {percentText} from "../../lib/usage.js";
import {formatClock} from "../../lib/time.js";
import {bindChartHover, formatRate, lineChart, sparkline} from "../../lib/linechart.js";
import {hideModal} from "../../lib/modal.js";

const REFRESH_MS = 30000;
const RANGE = "1h";
const CPU_COLOR = "#38bdf8";
const READ_COLOR = "#34d399";
const WRITE_COLOR = "#fbbf24";

// Dashboard card with one row per running guest: the newest CPU and disk
// numbers, and a compact one hour trend. Clicking a row opens the same data as
// a full chart with axes and a value tooltip.
export class GuestUsageWid extends Widget {
    // {
    //   id: '#xx'.
    // }
    constructor(props) {
        super(props);
        this.pending = false;
        this.timer = 0;
        this.series = [];
        this.start = 0;
        this.end = 0;
        this.zoom = null;
        this.zoomGuest = "";
        this.render();
        this.startAutoRefresh();
    }

    startAutoRefresh() {
        // Keep the window sliding while the dashboard stays open; stop once
        // this card has been detached by a route change.
        this.timer = window.setInterval(() => {
            if (!this.view || this.view.length === 0 || !document.body.contains(this.view[0])) {
                window.clearInterval(this.timer);
                this.timer = 0;
                if (this.zoom) {
                    // Hide instead of removing a shown dialog, otherwise the
                    // backdrop would stay on the page after a route change.
                    hideModal(this.zoom);
                    this.zoom = null;
                    this.zoomGuest = "";
                }
                return;
            }
            this.refresh();
        }, REFRESH_MS);
    }

    seriesSpec() {
        return [
            {key: "cpu", color: CPU_COLOR, axis: "left", label: I18N.i("cpu usage")},
            {key: "read", color: READ_COLOR, axis: "right", label: I18N.i("disk read")},
            {key: "write", color: WRITE_COLOR, axis: "right", label: I18N.i("disk write"), dash: "5 4"},
        ];
    }

    template() {
        return this.compile(`
            <article class="dash-card dash-card-wide gu-card">
                <div class="dash-card-head">
                    <div class="dash-card-heading">
                        <h2 class="dash-card-title">{{'guest usage' | i}}</h2>
                        <p class="dash-card-desc">{{'processor and disk usage of the running guests' | i}}</p>
                    </div>
                    <div class="gu-head-tools">
                        <span class="gu-range">{{'last hour' | i}}</span>
                        <span class="dash-card-hint" data-sampled>--</span>
                    </div>
                </div>
                <div class="dash-card-body gu-body">
                    <div class="gu-list-head" aria-hidden="true">
                        <span class="gu-col-name">{{'guest' | i}}</span>
                        <span class="gu-col-state">{{'state' | i}}</span>
                        <span class="gu-col-value">{{'cpu usage' | i}}</span>
                        <span class="gu-col-value">{{'disk read' | i}}</span>
                        <span class="gu-col-value">{{'disk write' | i}}</span>
                        <span class="gu-col-spark">{{'last hour' | i}}</span>
                    </div>
                    <div class="gu-list" data-rows>
                        <div class="gu-empty">{{'loading' | i}}</div>
                    </div>
                    <p class="gu-chart-hint">{{'click a row for the chart with axes' | i}}</p>
                </div>
            </article>`);
    }

    render() {
        $(this.id).html(this.template());
        this.view = $(this.id);
        // Rows are replaced on every refresh, so the click handler is
        // delegated from the card itself.
        this.view.on("click", "[data-guest]", (e) => {
            if ($(e.target).closest("[data-instance]").length) {
                return;
            }
            this.openZoom($(e.currentTarget).attr("data-guest") || "");
        });
        // The guest name opens the guest detail page; the rest of the row
        // keeps opening the chart.
        this.view.on("click", "[data-instance]", (e) => {
            e.preventDefault();
            let name = $(e.currentTarget).attr("data-instance") || "";
            if (!name) {
                return;
            }
            let query = Location.query();
            window.location.hash = `#/guest/${encodeURIComponent(name)}${query ? "?" + query : ""}`;
        });
    }

    refresh() {
        if (this.pending) {
            return;
        }
        this.pending = true;
        new InstanceApi({silent: true}).usageHistory({range: RANGE}, (e) => {
            this.pending = false;
            this.update(e.resp || {});
        }, () => {
            this.pending = false;
            this.error();
        });
    }

    update(resp) {
        this.series = Array.isArray(resp.series) ? resp.series : [];
        this.start = Number(resp.start) || 0;
        this.end = Number(resp.end) || 0;
        this.view.find("[data-sampled]").text(resp.at ? formatClock(resp.at) : "--");
        this.renderRows();
        // Keep an open dialog in step with the refresh; close it when its guest
        // disappeared.
        if (this.zoom && this.zoomGuest) {
            let guest = this.guest(this.zoomGuest);
            if (guest) {
                this.renderZoom(guest);
            } else {
                hideModal(this.zoom);
            }
        }
    }

    guest(name) {
        return this.series.find((item) => item.name === name) || null;
    }

    renderRows() {
        let rows = this.series.map((guest) => this.row(guest)).join("");
        if (rows === "") {
            rows = `<div class="gu-empty">${I18N.i("no running guests")}</div>`;
        }
        this.view.find("[data-rows]").html(rows);
    }

    row(guest) {
        let name = String(guest.name || "");
        let state = String(guest.state || "");
        let label = `${I18N.i("open guest chart")} ${name}`;
        return `<button type="button" class="gu-row" data-guest="${escapeHtml(name)}" aria-label="${escapeHtml(label)}">
            <span class="gu-row-name gu-link" data-instance="${escapeHtml(name)}" title="${escapeHtml(name)}">${escapeHtml(name)}</span>
            <span class="gu-row-state"><span class="st-${escapeHtml(state)}">${escapeHtml(state)}</span></span>
            <span class="gu-row-value">${escapeHtml(percentText(guest.cpu))}</span>
            <span class="gu-row-value">${escapeHtml(formatRate(guest.read))}</span>
            <span class="gu-row-value">${escapeHtml(formatRate(guest.write))}</span>
            <span class="gu-row-spark">${this.spark(guest)}</span>
        </button>`;
    }

    spark(guest) {
        let points = Array.isArray(guest.points) ? guest.points : [];
        return sparkline(points, this.seriesSpec(), {
            width: 220,
            height: 44,
            start: this.start,
            end: this.end,
            leftMax: 100,
            rightNice: "rate",
        });
    }

    // openZoom opens one guest's full chart in a dialog; the dialog is rebuilt
    // on every open so it always starts from the newest sample.
    openZoom(name) {
        if (!this.series.length || this.zoom) {
            return;
        }
        let guest = this.guest(name);
        if (!guest) {
            return;
        }
        let modal = $(this.zoomTemplate(guest));
        modal.on("click", "[data-gu-close]", () => hideModal(modal));
        modal.on("hidden.bs.modal.guestusage", () => {
            if (this.zoom === modal) {
                this.zoom = null;
                this.zoomGuest = "";
            }
            modal.remove();
        });
        this.zoom = modal;
        this.zoomGuest = name;
        modal.appendTo(document.body);
        modal.modal("show");
        this.renderZoom(guest);
    }

    zoomTemplate(guest) {
        return `
            <div class="modal fade gu-zoom-modal" tabindex="-1" role="dialog" aria-hidden="true">
                <div class="modal-dialog modal-dialog-centered modal-lg gu-zoom-dialog" role="document">
                    <div class="modal-content">
                        <div class="modal-header">
                            <h5 class="modal-title">${escapeHtml(I18N.i("guest usage"))} · ${escapeHtml(guest.name)}</h5>
                            <button type="button" class="close" data-gu-close aria-label="${escapeHtml(I18N.i("close"))}">
                                <span aria-hidden="true">&times;</span>
                            </button>
                        </div>
                        <div class="modal-body">
                            <div class="gu-zoom-meta" data-zoom-meta></div>
                            <div data-zoom-chart></div>
                            <p class="gu-chart-hint">${escapeHtml(I18N.i("hover a point for its values"))}</p>
                        </div>
                        <div class="modal-footer">
                            <button type="button" class="btn btn-outline-dark btn-sm" data-gu-close>${escapeHtml(I18N.i("close"))}</button>
                        </div>
                    </div>
                </div>
            </div>`;
    }

    renderZoom(guest) {
        if (!this.zoom) {
            return;
        }
        let points = Array.isArray(guest.points) ? guest.points : [];
        let opts = this.zoomOptions();
        let target = this.zoom.find("[data-zoom-chart]");
        target.html(lineChart(points, this.seriesSpec(), opts));
        bindChartHover(target.find(".line-chart-frame")[0], points, this.seriesSpec(), opts);

        let cores = Number(guest.vcpu) || 0;
        let cpuText = percentText(guest.cpu);
        if (cores > 0) {
            cpuText += ` · ${coreText(cores, guest.cpu)}`;
        }
        let meta = `<span class="gu-zoom-state"><span class="st-${escapeHtml(guest.state)}">${escapeHtml(guest.state)}</span></span>` +
            `<span>${escapeHtml(I18N.i("cpu usage"))} <b>${escapeHtml(cpuText)}</b></span>` +
            `<span><i class="perf-dot read"></i>${escapeHtml(I18N.i("disk read"))} <b>${escapeHtml(formatRate(guest.read))}</b></span>` +
            `<span><i class="perf-dot write"></i>${escapeHtml(I18N.i("disk write"))} <b>${escapeHtml(formatRate(guest.write))}</b></span>` +
            `<span>${escapeHtml(I18N.i("sampled at"))} <b>${escapeHtml(formatClock(guest.at))}</b></span>`;
        this.zoom.find("[data-zoom-meta]").html(meta);
    }

    zoomOptions() {
        return {
            width: 1080,
            height: 430,
            start: this.start,
            end: this.end,
            leftMax: 100,
            leftFormat: (v) => `${Math.round(v)}%`,
            rightFormat: formatRate,
            rightNice: "rate",
            xTicks: 12,
            hover: true,
            clickable: false,
            empty: I18N.i("no data"),
            tip: (point) => this.tipHTML(point),
        };
    }

    tipHTML(point) {
        let rows = [
            [CPU_COLOR, I18N.i("cpu usage"), percentText(point.cpu)],
            [READ_COLOR, I18N.i("disk read"), formatRate(point.read)],
            [WRITE_COLOR, I18N.i("disk write"), formatRate(point.write)],
        ].map(([color, label, value]) => `<div class="line-chart-tip-row">` +
            `<i style="background:${color}"></i><span>${escapeHtml(label)}</span>` +
            `<b>${escapeHtml(value)}</b></div>`).join("");
        return `<div class="line-chart-tip-time">${escapeHtml(formatClock(Number(point.t)))}</div>${rows}`;
    }

    error() {
        this.series = [];
        this.view.find("[data-sampled]").text("--");
        this.view.find("[data-rows]").html(
            `<div class="gu-empty is-error">${I18N.i("failed to load guest usage")}</div>`);
        if (this.zoom) {
            hideModal(this.zoom);
        }
    }
}

// coreText shows how many of the guest's vCPUs were busy, e.g. "3.7 / 8 cores".
function coreText(cores, pct) {
    return `${(cores * pct / 100).toFixed(1)} / ${cores} ${I18N.i("cores")}`;
}
