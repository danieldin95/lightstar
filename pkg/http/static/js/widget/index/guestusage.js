import {Widget} from "../widget.js";
import {InstanceApi} from "../../api/instanceapi.js";
import {I18N} from "../../lib/i18n.js";
import {escapeHtml} from "../datastore/usagecard.js";
import {clampPercent, formatKiB, percentText, usageTone} from "../../lib/usage.js";

const REFRESH_MS = 30000;

// Dashboard card with the CPU and memory usage of every running guest. The
// daemon samples libvirt in the background, so a refresh is one API request
// and never waits for a hypervisor round trip.
export class GuestUsageWid extends Widget {
    // {
    //   id: '#xx'.
    // }
    constructor(props) {
        super(props);
        this.pending = false;
        this.timer = 0;
        this.render();
        this.startAutoRefresh();
    }

    startAutoRefresh() {
        // Keep the numbers live while the dashboard stays open; stop once this
        // card has been detached by a route change.
        this.timer = window.setInterval(() => {
            if (!this.view || this.view.length === 0 || !document.body.contains(this.view[0])) {
                window.clearInterval(this.timer);
                this.timer = 0;
                return;
            }
            this.refresh();
        }, REFRESH_MS);
    }

    template() {
        return this.compile(`
            <article class="dash-card dash-card-wide">
                <div class="dash-card-head">
                    <div class="dash-card-heading">
                        <h2 class="dash-card-title">{{'guest usage' | i}}</h2>
                        <p class="dash-card-desc">{{'processor and memory usage of running guests' | i}}</p>
                    </div>
                    <span class="dash-card-hint" data-sampled>--</span>
                </div>
                <div class="dash-card-body gu-body">
                    <div class="gu-summary">
                        <div class="gu-stat">
                            <span class="gu-stat-value" data-total-cpu>--</span>
                            <span class="gu-stat-label">{{'guest processor' | i}}</span>
                            <span class="gu-stat-sub" data-total-cores></span>
                        </div>
                        <div class="gu-stat">
                            <span class="gu-stat-value" data-total-mem>--</span>
                            <span class="gu-stat-label">{{'guest memory' | i}}</span>
                            <span class="gu-stat-sub" data-total-mem-sub></span>
                        </div>
                        <div class="gu-stat">
                            <span class="gu-stat-value" data-running>--</span>
                            <span class="gu-stat-label">{{'running guests' | i}}</span>
                            <span class="gu-stat-sub">{{'sampled every 30 seconds' | i}}</span>
                        </div>
                    </div>
                    <div class="gu-table-wrap">
                        <table class="gu-table">
                            <thead>
                                <tr>
                                    <th>{{'guest' | i}}</th>
                                    <th class="gu-col-state">{{'state' | i}}</th>
                                    <th class="gu-num">{{'cores' | i}}</th>
                                    <th>{{'cpu' | i}}</th>
                                    <th>{{'memory' | i}}</th>
                                </tr>
                            </thead>
                            <tbody data-rows>
                                <tr>
                                    <td colspan="5" class="gu-placeholder">${I18N.i("loading")}</td>
                                </tr>
                            </tbody>
                        </table>
                    </div>
                </div>
            </article>`);
    }

    render() {
        $(this.id).html(this.template());
        this.view = $(this.id);
    }

    refresh() {
        if (this.pending) {
            return;
        }
        this.pending = true;
        new InstanceApi({silent: true}).usage((e) => {
            this.pending = false;
            this.update(e.resp || {});
        }, () => {
            this.pending = false;
            this.error();
        });
    }

    update(resp) {
        let items = Array.isArray(resp.items) ? resp.items : [];
        this.view.find("[data-sampled]").text(sampledText(resp.at));

        let cores = 0, cpuUsed = 0, memUsed = 0, memTotal = 0;
        for (let item of items) {
            let vcpu = Number(item.vcpu) || 0;
            let cpu = clampPercent(item.cpu);
            let used = Number(item.memUsed) || 0;
            let total = Number(item.memTotal) || 0;
            cores += vcpu;
            // CPU is a percentage of the guest's own vCPUs, so weighting it by
            // the vCPU count gives the utilisation of all guest cores.
            cpuUsed += cpu * Math.max(vcpu, 1);
            memUsed += used;
            memTotal += total;
        }
        let cpuPct = cores > 0 ? clampPercent(cpuUsed / cores) : 0;
        this.view.find("[data-total-cpu]").text(percentText(cpuPct));
        this.view.find("[data-total-cores]").text(cores > 0 ? coreText(cores, cpuPct) : "");
        this.view.find("[data-total-mem]").text(memTotal > 0 ? formatKiB(memUsed) : "--");
        this.view.find("[data-total-mem-sub]").text(memTotal > 0
            ? `${I18N.i("of")} ${formatKiB(memTotal)} · ${percentText(memUsed / memTotal * 100)}`
            : "");
        this.view.find("[data-running]").text(String(items.length));

        let rows = items.map((item) => this.row(item)).join("");
        if (rows === "") {
            rows = `<tr><td colspan="5" class="gu-placeholder">${I18N.i("no running guests")}</td></tr>`;
        }
        this.view.find("[data-rows]").html(rows);
    }

    row(item) {
        let name = String(item.name || "");
        let state = String(item.state || "");
        let cpu = clampPercent(item.cpu);
        let used = Number(item.memUsed) || 0;
        let total = Number(item.memTotal) || 0;
        let memPct = total > 0 ? clampPercent(used / total * 100) : 0;
        // The sampler reports zero used memory when the guest cannot answer;
        // showing "0 KiB" would read as an idle guest instead of an unknown value.
        let mem = total > 0 ? `${used > 0 ? formatKiB(used) : "--"} / ${formatKiB(total)}` : "--";
        let href = escapeHtml(this.url(`#/guest/${encodeURIComponent(name)}`));
        return `<tr>
            <td><a class="gu-name" href="${href}">${escapeHtml(name)}</a></td>
            <td class="gu-col-state"><span class="st-${escapeHtml(state)}">${escapeHtml(state)}</span></td>
            <td class="gu-num">${Number(item.vcpu) || 0}</td>
            <td class="gu-cell">
                <span class="gu-value">${percentText(cpu)}</span>
                <span class="gu-meter"><span class="gu-meter-fill ${usageTone(cpu)}" style="width:${cpu.toFixed(1)}%"></span></span>
            </td>
            <td class="gu-cell">
                <span class="gu-value">${mem}</span>
                <span class="gu-meter"><span class="gu-meter-fill ${usageTone(memPct)}" style="width:${memPct.toFixed(1)}%"></span></span>
            </td>
        </tr>`;
    }

    error() {
        this.view.find("[data-sampled]").text("--");
        this.view.find("[data-total-cpu], [data-total-mem], [data-running]").text("--");
        this.view.find("[data-total-cores], [data-total-mem-sub]").text("");
        this.view.find("[data-rows]").html(
            `<tr><td colspan="5" class="gu-placeholder is-error">${I18N.i("failed to load guest usage")}</td></tr>`);
    }
}

// coreText shows how many of the allocated vCPUs were busy, e.g. "8.6 / 19
// cores"; it stays empty when no vCPU was sampled.
function coreText(cores, pct) {
    let used = cores * pct / 100;
    return `${used.toFixed(1)} / ${cores} ${I18N.i("cores")}`;
}

function sampledText(at) {
    let time = Number(at);
    if (!Number.isFinite(time) || time <= 0) {
        return "--";
    }
    let date = new Date(time * 1000);
    let pad = (v) => String(v).padStart(2, "0");
    return `${pad(date.getHours())}:${pad(date.getMinutes())}:${pad(date.getSeconds())}`;
}
