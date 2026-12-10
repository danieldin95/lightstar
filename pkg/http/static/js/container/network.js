import {Container} from "./container.js"
import {Api} from "../api/api.js";
import {NetworkApi} from "../api/networkapi.js";
import {CollapseWid} from "../widget/collapse.js";
import {NetworkCtl as NetworkController} from "../controller/networkctl.js";
import {NetworkEditWid} from "../widget/network/networkedit.js";
import {Utils} from "../lib/utils.js";
import {I18N} from "../lib/i18n.js";
import {formatClock} from "../lib/time.js";
import {bindChartHover, formatRate, lineChart, sparkline} from "../lib/linechart.js";
import {escapeHtml} from "../widget/datastore/usagecard.js";
import {hideModal} from "../lib/modal.js";
import {usageTone} from "../lib/usage.js";

export class Network extends Container {
    // {
    //    parent: "#container",
    //    uuid: "",
    //    default: "lease"
    // }
    constructor(props) {
        super(props);
        this.default = props.default || 'lease';
        this.uuid = props.uuid;
        this.current = "#network";
        this.stats = null;
        this.statsTimer = 0;
        this.zoom = null;

        this.render();
    }

    render() {
        new NetworkApi({uuids: this.uuid}).get(this, (e) => {
            this.title(e.resp.name);
            this.view = $(this.template(e.resp));
            this.view.find('#header #refresh').on('click', (e) => {
                this.render();
            });
            $(this.parent).html(this.view);
            this.loading(e.resp);
        });
    }

    loading(data) {
        // CollapseWid
        $(this.id('#collapseOver')).fadeIn('slow');
        $(this.id('#collapseOver')).collapse('show');
        new CollapseWid({
            pages: [
                {id: this.id('#collapseLea'), name: 'lease'},
            ],
            default: this.default,
            update: false,
        });

        new NetworkController({
            id: this.id(),
            header: {id: this.id("#header")},
            confirm: this.id("#confirmActionModal"),
            leases: {id: this.id("#leases")},
            ports: {
                id: this.id("#ports"),
                bridge: data.bridge,
            }
        });

        // Editing keeps the bridge and the name; the API updates the rest and
        // restarts an active network so the change takes effect.
        let editor = new NetworkEditWid({id: this.id('#editNetworkModal')});
        editor.onsubmit((e) => {
            new NetworkApi({uuids: this.uuid}).update(this.uuid, Utils.toJSON(e.form), () => {
                this.render();
            });
        });
        $(this.id('#edit')).on('click', () => editor.open(data));

        // Live statistics: port and lease counts plus the bridge traffic trend.
        this.view.on('click', '[data-net-spark]', () => this.openZoom());
        this.watchStats(data);
    }

    // watchStats keeps the overview statistics live while the page stays open.
    // The daemon samples the bridge counters in the background, so a refresh is
    // one API request.
    watchStats(data) {
        this.statsName = data.name || "";
        if (this.statsTimer) {
            window.clearInterval(this.statsTimer);
            this.statsTimer = 0;
        }
        this.refreshStats();
        this.statsTimer = window.setInterval(() => {
            if (!this.view || this.view.length === 0 || !document.body.contains(this.view[0])) {
                window.clearInterval(this.statsTimer);
                this.statsTimer = 0;
                if (this.zoom) {
                    hideModal(this.zoom);
                    this.zoom = null;
                }
                return;
            }
            this.refreshStats();
        }, 30000);
    }

    refreshStats() {
        new NetworkApi({uuids: this.uuid}).stats((e) => {
            this.updateStats(e.resp || {});
        }, () => {
            // A failed poll keeps the values already on screen.
        });
    }

    updateStats(resp) {
        this.stats = resp;
        let ports = resp.ports || {};
        let leases = resp.leases || {};
        let total = Number(ports.total) || 0;
        let active = Number(ports.active) || 0;
        let used = Number(leases.used) || 0;
        let pool = Number(leases.pool) || 0;
        let portPct = total > 0 ? Math.min(100, active / total * 100) : 0;
        let leasePct = pool > 0 ? Math.min(100, used / pool * 100) : 0;
        this.view.find("[data-net-ports]").text(String(total));
        this.view.find("[data-net-ports-sub]").text(
            total > 0 ? `${active} ${I18N.i("active")} · ${portPct.toFixed(0)}%` : "");
        this.view.find("[data-net-leases]").text(String(used));
        this.view.find("[data-net-leases-sub]").text(
            pool > 0 ? `${I18N.i("address pool")} ${pool} · ${leasePct.toFixed(1)}%` : "");
        this.view.find("[data-net-ports-meter]")
            .css("width", `${portPct.toFixed(1)}%`)
            .attr("class", "res-meter-fill ok");
        this.view.find("[data-net-leases-meter]")
            .css("width", `${leasePct.toFixed(1)}%`)
            .attr("class", `res-meter-fill ${usageTone(leasePct)}`);
        this.view.find("[data-net-rx]").text(formatRate(resp.rx));
        this.view.find("[data-net-tx]").text(formatRate(resp.tx));
        this.renderSpark();
        if (this.zoom) {
            this.renderZoom();
        }
    }

    trafficSeries() {
        return [
            {key: "rx", color: "#34d399", axis: "left", label: I18N.i("receive")},
            {key: "tx", color: "#fbbf24", axis: "left", label: I18N.i("transmit"), dash: "5 4"},
        ];
    }

    renderSpark() {
        let points = Array.isArray(this.stats.points) ? this.stats.points : [];
        let target = this.view.find("[data-net-spark-plot]");
        target.html(sparkline(points, this.trafficSeries(), {
            width: 340,
            height: 150,
            start: this.stats.start,
            end: this.stats.end,
            yNice: "rate",
        }));
    }

    // openZoom opens the bridge traffic trend as a full chart with axes.
    openZoom() {
        if (!this.stats || !Array.isArray(this.stats.points) || this.stats.points.length === 0 || this.zoom) {
            return;
        }
        let modal = $(this.zoomTemplate());
        modal.on("click", "[data-net-close]", () => hideModal(modal));
        modal.on("hidden.bs.modal.netstats", () => {
            if (this.zoom === modal) {
                this.zoom = null;
            }
            modal.remove();
        });
        this.zoom = modal;
        modal.appendTo(document.body);
        modal.modal("show");
        this.renderZoom();
    }

    zoomTemplate() {
        return `
            <div class="modal fade gu-zoom-modal" tabindex="-1" role="dialog" aria-hidden="true">
                <div class="modal-dialog modal-dialog-centered modal-lg gu-zoom-dialog" role="document">
                    <div class="modal-content">
                        <div class="modal-header">
                            <h5 class="modal-title">${escapeHtml(I18N.i("bridge traffic"))} · ${escapeHtml(this.statsName || "")}</h5>
                            <button type="button" class="close" data-net-close aria-label="${escapeHtml(I18N.i("close"))}">
                                <span aria-hidden="true">&times;</span>
                            </button>
                        </div>
                        <div class="modal-body">
                            <div class="gu-zoom-meta" data-net-zoom-meta></div>
                            <div data-net-zoom-chart></div>
                            <p class="gu-chart-hint">${escapeHtml(I18N.i("hover a point for its values"))}</p>
                        </div>
                        <div class="modal-footer">
                            <button type="button" class="btn btn-outline-dark btn-sm" data-net-close>${escapeHtml(I18N.i("close"))}</button>
                        </div>
                    </div>
                </div>
            </div>`;
    }

    renderZoom() {
        if (!this.zoom || !this.stats) {
            return;
        }
        let points = Array.isArray(this.stats.points) ? this.stats.points : [];
        let opts = {
            width: 1080,
            height: 430,
            start: this.stats.start,
            end: this.stats.end,
            yFormat: formatRate,
            yNice: "rate",
            xTicks: 12,
            hover: true,
            empty: I18N.i("no data"),
            tip: (point) => this.tipHTML(point),
        };
        let target = this.zoom.find("[data-net-zoom-chart]");
        target.html(lineChart(points, this.trafficSeries(), opts));
        bindChartHover(target.find(".line-chart-frame")[0], points, this.trafficSeries(), opts);
        let meta = `<span><i class="perf-dot rx"></i>${escapeHtml(I18N.i("receive"))} ` +
            `<b>${escapeHtml(formatRate(this.stats.rx))}</b></span>` +
            `<span><i class="perf-dot tx"></i>${escapeHtml(I18N.i("transmit"))} ` +
            `<b>${escapeHtml(formatRate(this.stats.tx))}</b></span>` +
            `<span>${escapeHtml(this.stats.bridge || "-")}</span>`;
        this.zoom.find("[data-net-zoom-meta]").html(meta);
    }

    tipHTML(point) {
        let rows = [
            ["#34d399", I18N.i("receive"), formatRate(point.rx)],
            ["#fbbf24", I18N.i("transmit"), formatRate(point.tx)],
        ].map(([color, label, value]) => `<div class="line-chart-tip-row">` +
            `<i style="background:${color}"></i><span>${escapeHtml(label)}</span>` +
            `<b>${escapeHtml(value)}</b></div>`).join("");
        return `<div class="line-chart-tip-time">${escapeHtml(formatClock(Number(point.t)))}</div>${rows}`;
    }

    template(v) {
        let dumpUrl = Api.path(`/api/network/${v.uuid}?format=xml`);

        let modeText = (v.mode === '' || v.mode === undefined || v.mode === null) ? 'isolated' : v.mode;
        let prefix = v.prefix || netmaskToPrefix(v.netmask);
        let addrText = v.address ? (v.address + (prefix ? "/" + prefix : "")) : "-";
        let dhcpText = "-";
        if (Array.isArray(v.range) && v.range.length > 0 && v.range[0].start) {
            dhcpText = `${v.range[0].start} - ${v.range[0].end || ""}`;
        }
        v.modeText = modeText;
        v.addrText = addrText;
        v.dhcpText = dhcpText;
        v.dnsText = (Array.isArray(v.dns) && v.dns.length > 0) ? v.dns.join(", ") : "-";
        v.domainText = v.domain || "-";
        // The bridge and the network name are structural; only NAT/isolated
        // networks have the IP settings the editor can change.
        v.editable = v.mode !== "bridge";

        return this.compile(`
        <div id="network" data="{{uuid}}" name="{{name}}" state="{{state}}" autostart="{{autostart}}">
        <div id="header" class="card shadow">
            <div class="card-header">
                <div class="text-left page-head">
                    <span class="page-mark tone-emerald"><i class="bi bi-diagram-3" aria-hidden="true"></i></span>
                    <a id="refresh" class="none" href="javascript:void(0)">{{name}}</a>
                </div>
            </div>
            <!-- Overview -->
            <div class="card-body">
                <!-- Header buttons -->
                <div class="row card-body-hdl">
                    <div class="col-auto mr-auto">
                        <button id="autostart" type="button" class="btn btn-outline-dark btn-sm">
                            <i class="bi bi-power" aria-hidden="true"></i>{{if autostart}}{{'disable autostart' | i}}{{else}}{{'enable autostart' | i}}{{/if}}
                        </button>
                        <div id="btns-more" class="btn-group btn-group-sm" role="group">
                            <button id="btns-more" type="button" class="btn btn-outline-dark dropdown-toggle"
                                    data-toggle="dropdown" aria-expanded="true" aria-expanded="false">
                                <i class="bi bi-three-dots" aria-hidden="true"></i>{{'actions' | i}}
                            </button>
                            <div name="btn-more" class="dropdown-menu" aria-labelledby="btns-more">
                                {{if editable}}
                                <a id="edit" class="dropdown-item" href="javascript:void(0)"><i class="bi bi-pencil" aria-hidden="true"></i>{{'edit' | i}}</a>
                                {{/if}}
                                <a id="dumpxml" class="dropdown-item" href="${dumpUrl}"><i class="bi bi-file-earmark-code" aria-hidden="true"></i>{{'dump xml' | i}}</a>
                                <div class="dropdown-divider"></div>
                                <a id="destroy" class="dropdown-item" href="javascript:void(0)"><i class="bi bi-x-octagon" aria-hidden="true"></i>{{'destroy' | i}}</a>
                                <a id="remove" class="dropdown-item" href="javascript:void(0)"><i class="bi bi-trash" aria-hidden="true"></i>{{'remove' | i}}</a>
                            </div>
                        </div>
                    </div>
                    <div class="col-auto">
                        <button id="refresh" type="button" class="btn btn-outline-dark btn-sm">
                            <i class="bi bi-arrow-clockwise" aria-hidden="true"></i>{{'refresh' | i}}
                        </button>
                    </div>
                </div>
                <div class="card-body-tbl row mr-auto ml-auto pt-2 pb-2 pr-1 pl-1">
                    <div class="col-sm-12 col-md-5 col-lg-4">
                        <div class="net-console">
                            <div class="net-console-head">
                                <span class="net-console-title">{{'bridge traffic' | i}}</span>
                                <span class="gu-range">{{'last hour' | i}}</span>
                            </div>
                            <button type="button" class="net-spark" data-net-spark
                                    title="{{'click the trend for the chart with axes' | i}}"
                                    aria-label="{{'bridge traffic' | i}}">
                                <span data-net-spark-plot><span class="net-spark-empty">{{'loading' | i}}</span></span>
                            </button>
                            <p class="gu-chart-hint">{{'click the trend for the chart with axes' | i}}</p>
                        </div>
                    </div>
                    <div class="col-sm-12 col-md-7 col-lg-8">
                        <div class="res-overview">
                        <div class="res-head">
                            <span class="res-name" title="{{name}}">{{name}}</span>
                            <span class="res-state st-{{state}}">{{state}}</span>
                        </div>
                        <div class="res-metrics">
                            <div class="res-metric">
                                <span class="res-metric-label">{{'mode' | i}}</span>
                                <span class="res-metric-value">{{modeText}}</span>
                                <span class="res-metric-sub">{{if type}}{{type}}{{else}}-{{/if}}</span>
                            </div>
                            <div class="res-metric">
                                <span class="res-metric-label">{{'bridge' | i}}</span>
                                <span class="res-metric-value">{{if bridge}}{{bridge}}{{else}}-{{/if}}</span>
                            </div>
                            <div class="res-metric">
                                <span class="res-metric-label">{{'address' | i}}</span>
                                <span class="res-metric-value">{{addrText}}</span>
                                <span class="res-metric-sub">{{if netmask}}{{netmask}}{{else}}-{{/if}}</span>
                            </div>
                        </div>
                        <!-- Live statistics: ports, DHCP leases and bridge traffic -->
                        <div class="res-metrics res-metrics-stats">
                            <div class="res-metric">
                                <span class="res-metric-label">{{'virtual ports' | i}}</span>
                                <span class="res-metric-value" data-net-ports>--</span>
                                <span class="res-metric-sub" data-net-ports-sub></span>
                                <span class="res-meter">
                                    <span class="res-meter-fill ok" data-net-ports-meter></span>
                                </span>
                            </div>
                            <div class="res-metric">
                                <span class="res-metric-label">{{'dhcp lease' | i}}</span>
                                <span class="res-metric-value" data-net-leases>--</span>
                                <span class="res-metric-sub" data-net-leases-sub></span>
                                <span class="res-meter">
                                    <span class="res-meter-fill" data-net-leases-meter></span>
                                </span>
                            </div>
                            <div class="res-metric">
                                <span class="res-metric-label">{{'bridge traffic' | i}}</span>
                                <span class="res-metric-value res-io" title="{{'receive' | i}}">
                                    <i class="perf-dot rx"></i><span data-net-rx>--</span>
                                </span>
                                <span class="res-metric-sub res-io" title="{{'transmit' | i}}">
                                    <i class="perf-dot tx"></i><span data-net-tx>--</span>
                                </span>
                            </div>
                        </div>
                        <dl class="res-facts">
                            <div class="res-fact">
                                <dt>{{'uuid' | i}}</dt>
                                <dd class="res-code">{{uuid}}</dd>
                            </div>
                            <div class="res-fact">
                                <dt>{{'dhcp range' | i}}</dt>
                                <dd class="res-code">{{dhcpText}}</dd>
                            </div>
                            <div class="res-fact">
                                <dt>{{'dns servers' | i}}</dt>
                                <dd class="res-code">{{dnsText}}</dd>
                            </div>
                            <div class="res-fact">
                                <dt>{{'dns domain' | i}}</dt>
                                <dd class="res-code">{{domainText}}</dd>
                            </div>
                        </dl>
                        </div>
                    </div>
                </div>
            </div>
        </div>
        
        <div class="card-tab">
            <ul class="nav nav-pills justify-content-start pb-1 card-header" id="pills-tab" role="tablist">
              <li class="nav-item" role="presentation">
                <a class="nav-link active" id="pills-0-tab" data-toggle="pill" href="#pills-0" 
                    role="tab" aria-controls="pills-0" aria-selected="true">{{'virtual ports' | i}}</a>
              </li>
              <li class="nav-item" role="presentation">
                <a class="nav-link" id="pills-1-tab" data-toggle="pill" href="#pills-1" 
                    role="tab" aria-controls="pills-1" aria-selected="false">{{'dhcp lease' | i}}</a>
              </li>
            </ul>
            <div class="tab-content" id="pills-tabContent">
              <div class="tab-pane fade show active" id="pills-0" role="tabpanel" aria-labelledby="pills-0-tab">
                <!-- virtual Ports -->
                <div id="ports" class="card shadow">
                    <div class="card-body">
                        <div class="row card-body-hdl">
                            <div class="col-auto mr-auto">
                            </div>
                            <div class="col-auto list-toolbar-right">
                                <div class="list-filter">
                                    <i class="bi bi-search" aria-hidden="true"></i>
                                    <input id="filter-ports" type="search" class="form-control form-control-sm"
                                           autocomplete="off" placeholder="{{'filter ports' | i}}"
                                           aria-label="{{'filter ports' | i}}">
                                </div>
                                <button id="refresh" type="button" class="btn btn-outline-dark btn-sm" ><i class="bi bi-arrow-clockwise" aria-hidden="true"></i>{{'refresh' | i}}</button>
                            </div>
                        </div>
                        <div class="card-body-tbl">
                            <table class="table table-striped">
                                <thead>
                                <tr>
                                    <th><input id="on-all" type="checkbox"></th>
                                    <th>{{'id' | i}}</th>
                                    <th>{{'instance' | i}}</th>
                                    <th>{{'device' | i}}</th>
                                    <th>{{'mac' | i}}</th>
                                    <th>{{'ip address' | i}}</th>
                                    <th>{{'model' | i}}</th>
                                </tr>
                                </thead>
                                <tbody id="display-table">
                                <!-- Loading... -->
                                </tbody>
                            </table>
                        </div>
                    </div>
                </div>             
              </div>
              <div class="tab-pane fade" id="pills-1" role="tabpanel" aria-labelledby="pills-1-tab">
                <!-- DHCP Lease -->
                <div id="leases" class="card shadow">
                    <div class="card-body">
                        <div class="row card-body-hdl">
                            <div class="col-auto mr-auto">
                            </div>
                            <div class="col-auto list-toolbar-right">
                                <div class="list-filter">
                                    <i class="bi bi-search" aria-hidden="true"></i>
                                    <input id="filter-leases" type="search" class="form-control form-control-sm"
                                           autocomplete="off" placeholder="{{'filter leases' | i}}"
                                           aria-label="{{'filter leases' | i}}">
                                </div>
                                <button id="refresh" type="button" class="btn btn-outline-dark btn-sm" ><i class="bi bi-arrow-clockwise" aria-hidden="true"></i>{{'refresh' | i}}</button>
                            </div>
                        </div>
                        <div class="card-body-tbl">
                            <table class="table table-striped">
                                <thead>
                                <tr>
                                    <th><input id="on-all" type="checkbox"></th>
                                    <th>{{'id' | i}}</th>
                                    <th>{{'hostname' | i}}</th>
                                    <th>{{'mac' | i}}</th>
                                    <th>{{'ip address' | i}}</th>
                                </tr>
                                </thead>
                                <tbody id="display-table">
                                <!-- Loading... -->
                                </tbody>
                            </table>
                        </div>
                    </div>
                </div>
              </div>
            </div>
        </div>
        <div id="modals">
            <div id="confirmActionModal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true"></div>
            <div id="editNetworkModal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true"></div>
        </div>
        </div>`, v);
    }
}

function netmaskToPrefix(netmask) {
    if (!netmask) {
        return "";
    }
    return String(netmask.split(".").map(Number)
        .map((part) => (part >>> 0).toString(2))
        .join("").split("1").length - 1);
}
