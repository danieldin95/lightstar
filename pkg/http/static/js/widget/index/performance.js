import {Widget} from "../widget.js";
import {HyperApi} from "../../api/hyperapi.js";
import {I18N} from "../../lib/i18n.js";
import {formatRate, lineChart} from "../../lib/linechart.js";

const CPU_COLOR = "#38bdf8";
const RX_COLOR = "#34d399";
const TX_COLOR = "#fbbf24";

// Dashboard card with the CPU and physical NIC history. One request fills
// both charts: the API returns the CPU series and the selected NIC's rates.
export class PerformanceWid extends Widget {
    // {
    //   id: '#xx'.
    // }
    constructor(props) {
        super(props);
        this.range = "2h";
        this.nic = "";
        this.nics = [];
        this.pending = false;
        this.timer = 0;
        this.render();
        this.startAutoRefresh();
    }

    startAutoRefresh() {
        // Keep the fixed window sliding while the dashboard stays open; stop
        // once this card has been detached by a route change.
        this.timer = window.setInterval(() => {
            if (!this.view || this.view.length === 0 || !document.body.contains(this.view[0])) {
                window.clearInterval(this.timer);
                this.timer = 0;
                return;
            }
            this.refresh();
        }, 30000);
    }

    template() {
        return this.compile(`
            <article class="dash-card dash-card-wide">
                <div class="dash-card-head">
                    <div class="dash-card-heading">
                        <h2 class="dash-card-title">{{'performance' | i}}</h2>
                        <p class="dash-card-desc">{{'cpu and network history' | i}}</p>
                    </div>
                    <div class="perf-controls">
                        <div class="perf-toggle" role="group" aria-label="{{'time range' | i}}">
                            <button type="button" data-range="2h">2h</button>
                            <button type="button" data-range="24h">24h</button>
                        </div>
                        <select class="perf-select" data-nic aria-label="{{'network interface' | i}}">
                            <option value="">{{'all interfaces' | i}}</option>
                        </select>
                    </div>
                </div>
                <div class="dash-card-body perf-body">
                    <div class="perf-charts">
                        <section class="perf-chart">
                            <div class="perf-chart-head">
                                <span class="perf-chart-title">{{'cpu usage' | i}}</span>
                                <span class="perf-chart-value" data-latest-cpu>--</span>
                            </div>
                            <div class="perf-chart-plot" data-cpu-chart></div>
                        </section>
                        <section class="perf-chart">
                            <div class="perf-chart-head">
                                <span class="perf-chart-title">{{'network traffic' | i}}</span>
                                <span class="perf-chart-legend">
                                    <span><i class="perf-dot rx"></i>{{'receive' | i}} <b data-latest-rx>--</b></span>
                                    <span><i class="perf-dot tx"></i>{{'transmit' | i}} <b data-latest-tx>--</b></span>
                                </span>
                            </div>
                            <div class="perf-chart-plot" data-net-chart></div>
                        </section>
                    </div>
                </div>
            </article>`);
    }

    render() {
        $(this.id).html(this.template());
        this.view = $(this.id);
        this.view.find("[data-range]").on("click", (e) => {
            let value = $(e.currentTarget).attr("data-range");
            if (!value || value === this.range) {
                return;
            }
            this.range = value;
            this.updateRange();
            this.refresh();
        });
        this.view.find("[data-nic]").on("change", (e) => {
            this.nic = $(e.currentTarget).val() || "";
            this.refresh();
        });
        this.updateRange();
    }

    updateRange() {
        this.view.find("[data-range]").each((_, el) => {
            $(el).toggleClass("active", $(el).attr("data-range") === this.range);
        });
    }

    refresh() {
        if (this.pending) {
            return;
        }
        this.pending = true;
        new HyperApi({silent: true}).history({range: this.range, nic: this.nic}, (e) => {
            this.pending = false;
            this.update(e.resp || {});
        }, () => {
            this.pending = false;
            this.error();
        });
    }

    update(resp) {
        this.nics = Array.isArray(resp.nics) ? resp.nics : [];
        if (this.nic && !this.nics.some((nic) => nic.name === this.nic)) {
            // The interface disappeared; fall back to the aggregate series.
            this.nic = "";
            this.updateNics();
            this.refresh();
            return;
        }
        this.updateNics();

        let points = Array.isArray(resp.points) ? resp.points : [];
        let axis = {};
        let start = Number(resp.start);
        let end = Number(resp.end);
        if (Number.isFinite(start) && Number.isFinite(end) && end > start) {
            axis = {start: start, end: end};
        }
        let cpu = lineChart(points, [{key: "cpu", color: CPU_COLOR}], Object.assign({
            yMax: 100,
            yFormat: (v) => `${Math.round(v)}%`,
            empty: I18N.i("no data"),
        }, axis));
        // RX and TX are often almost identical; a dashed TX line lets the
        // solid RX line show through instead of being painted over.
        let network = lineChart(points, [
            {key: "rx", color: RX_COLOR, dotRadius: 4.2},
            {key: "tx", color: TX_COLOR, dash: "5 4", dotRadius: 2.2},
        ], Object.assign({
            yFormat: formatRate,
            empty: I18N.i("no data"),
        }, axis));
        this.view.find("[data-cpu-chart]").html(cpu);
        this.view.find("[data-net-chart]").html(network);

        let last = points.length > 0 ? points[points.length - 1] : null;
        this.view.find("[data-latest-cpu]").text(last ? `${Math.round(Number(last.cpu) || 0)}%` : "--");
        this.view.find("[data-latest-rx]").text(last ? formatRate(last.rx) : "--");
        this.view.find("[data-latest-tx]").text(last ? formatRate(last.tx) : "--");
    }

    updateNics() {
        let select = this.view.find("[data-nic]");
        let current = this.nic;
        select.find("option:not(:first)").remove();
        for (let nic of this.nics) {
            select.append($("<option>").attr("value", nic.name).text(nic.name));
        }
        select.val(current);
    }

    error() {
        let message = `<div class="line-chart-empty">${I18N.i("no data")}</div>`;
        this.view.find("[data-cpu-chart]").html(message);
        this.view.find("[data-net-chart]").html(message);
        this.view.find("[data-latest-cpu], [data-latest-rx], [data-latest-tx]").text("--");
    }
}
