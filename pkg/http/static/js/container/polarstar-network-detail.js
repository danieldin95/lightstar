import {I18N} from "../lib/i18n.js";
import {ClusterApi} from "../api/clusterapi.js";
import {sparkline, formatRate} from "../lib/linechart.js";
import {escapeHtml} from "../widget/datastore/usagecard.js";
import {formatTime} from "../lib/time.js";
import {Toast} from "../lib/toast.js";
import {Utils} from "../lib/utils.js";
import {openMetricZoom} from "../widget/common/metriczoom.js";
import {PolarStarPage, stateClass, stateLabel} from "./polarstar-guests.js";
import {Permission} from "../lib/permission.js";

// One virtual network on one node. The manager forwards the node's federation
// reads; the page groups them by tab so the list stays dense and the detail
// page can show all configuration plus the live port/lease/traffic stats.
export class NetworkDetail extends PolarStarPage {
    // {
    //    parent: "#container",
    //    node: "node-a",
    //    name: "default",
    // }
    constructor(props) {
        super(Object.assign({}, props, {
            title: "network details",
            description: "cluster networks description",
            icon: "bi-diagram-3",
            tone: "tone-emerald",
            loading: "loading",
            failed: "failed to load cluster networks",
            empty: "no cluster networks",
            count: "cluster networks count",
            filter: "filter cluster networks",
        }));
        this.writer = Permission.canWriteNetworks();
        this.node = String(props.node || "");
        this.name = String(props.name || "");
        this.api = new ClusterApi({silent: true});
        this.network = null;
        this.stats = null;
        this.ports = [];
        this.leases = [];
        this.render();
        this.loading();
    }

    loading() {
        this.title(I18N.i("network details"));
        $(this.id("#refresh")).off("click").on("click", () => this.refresh());
        $(this.id("#net-actions"))
            .off("click.polarstar", "[data-action]")
            .on("click.polarstar", "[data-action]", (e) => {
                e.preventDefault();
                this.onAction($(e.currentTarget));
            });
        this.refresh();
    }

    template() {
        return this.compile(`
        <div id="index">
        <div id="network-detail" class="card shadow">
            <div class="card-header">
                <div class="row align-items-center">
                    <div class="col-auto mr-2">
                        <a class="btn btn-outline-dark btn-sm" href="#/networks">
                            <i class="bi bi-arrow-left" aria-hidden="true"></i>{{'tab networks' | i}}
                        </a>
                    </div>
                    <div class="col-auto mr-auto">
                        <div class="page-head">
                            <span class="page-mark tone-emerald"><i class="bi bi-diagram-3" aria-hidden="true"></i></span>
                            <span class="page-head-text">
                                <span class="page-head-line">
                                    <span class="page-head-title" id="net-title">{{name}}</span>
                                    <span class="page-head-node" id="net-node" title="{{'node' | i}} {{node}}">
                                        <i class="bi bi-hdd-rack" aria-hidden="true"></i>{{node}}
                                    </span>
                                </span>
                                <span class="page-head-desc" id="net-subtitle">{{'network details' | i}}</span>
                            </span>
                        </div>
                    </div>
                    <div class="col-auto">
                        <span id="net-state" class="res-state st-unknown">—</span>
                        <button id="refresh" type="button" class="btn btn-outline-dark btn-sm">
                            <i class="bi bi-arrow-clockwise" aria-hidden="true"></i>{{'refresh' | i}}
                        </button>
                    </div>
                </div>
            </div>
            <div id="net-body" class="card-body"></div>
        </div>
        <div id="confirm-modal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true"></div>
        </div>`, {name: this.name, node: this.node});
    }

    refresh() {
        const seq = ++this.seq;
        $(this.id("#net-state")).attr("class", "res-state st-unknown").text("—");
        $(this.id("#net-body")).html(`<div class="text-center text-muted py-4">
            <span class="spinner-border spinner-border-sm mr-2" role="status" aria-hidden="true"></span>
            ${I18N.i("loading")}</div>`);
        this.api.network(this.node, this.name, (resp) => {
            if (!this.alive || seq !== this.seq) {
                return;
            }
            this.network = resp || {};
            this.apply(this.network);
            this.loadStats();
            this.loadPorts();
            this.loadLeases();
        }, (err) => {
            if (!this.alive || seq !== this.seq) {
                return;
            }
            this.renderError(err);
        });
    }

    renderError(err) {
        const reason = (err && (err.message || err.statusText)) || I18N.i("failed to load cluster networks");
        $(this.id("#net-body")).html(this.compile(`
            <div class="alert alert-danger mb-0" role="alert">
                <i class="bi bi-exclamation-triangle" aria-hidden="true"></i>
                {{'failed to load cluster networks' | i}}
                <span class="text-muted small d-block mt-1">{{reason}}</span>
            </div>`, {reason: String(reason)}));
    }

    apply(item) {
        const state = String(item.state || "");
        const name = String(item.name || this.name);
        const range = Array.isArray(item.range) && item.range.length > 0
            ? item.range.map((r) => `${r.start} - ${r.end}`).join(", ") : "—";
        const dns = Array.isArray(item.dns) && item.dns.length > 0 ? item.dns.join(", ") : "—";
        const view = Object.assign({}, item, {
            node: this.node,
            name,
            state,
            stateClass: stateClass(state),
            stateLabel: stateLabel(state),
            bridgeText: item.bridge || "—",
            modeText: item.mode || "—",
            typeText: item.type || "—",
            addressText: item.address ? `${item.address}/${item.prefix || item.netmask || "—"}` : "—",
            netmaskText: item.netmask || "—",
            prefixText: item.prefix || "—",
            rangeText: range,
            dnsText: dns,
            domainText: item.domain || "—",
            autostartText: item.autostart ? I18N.i("autostart") : "—",
            uuidText: item.uuid || "—",
            canStart: state !== "active",
            canStop: state === "active",
        });
        this.title(`${name} · ${this.node}`);
        $(this.id("#net-title")).text(name);
        $(this.id("#net-subtitle")).text(`${view.bridgeText} · ${view.modeText}`);
        $(this.id("#net-state")).attr("class", `res-state ${view.stateClass}`)
            .attr("data-state", state).text(view.stateLabel);
        $(this.id("#net-body")).html(this.compile(this.detailTemplate, view));
        this.bindActions();
    }

    get detailTemplate() {
        return `
        <div class="row card-body-hdl">
            ${this.writer ? `<div class="col-auto mr-auto" id="net-actions">
                <button data-action="start" type="button" class="btn btn-outline-dark btn-sm"
                        {{if !canStart}}disabled{{/if}}>
                    <i class="bi bi-play-fill" aria-hidden="true"></i>{{'start' | i}}
                </button>
                <button data-action="stop" type="button" class="btn btn-outline-dark btn-sm"
                        {{if !canStop}}disabled{{/if}}>
                    <i class="bi bi-stop-fill" aria-hidden="true"></i>{{'stop' | i}}
                </button>
                <button data-action="delete" type="button" class="btn btn-outline-danger btn-sm">
                    <i class="bi bi-trash" aria-hidden="true"></i>{{'delete' | i}}
                </button>
            </div>` : ""}
        </div>
        <div class="card-tab">
            <ul class="nav nav-pills justify-content-start pb-1 card-header" role="tablist">
                <li class="nav-item" role="presentation">
                    <a class="nav-link active" id="net-overview-tab" data-toggle="pill" href="#net-overview" role="tab">{{'overview' | i}}</a>
                </li>
                <li class="nav-item" role="presentation">
                    <a class="nav-link" id="net-ports-tab" data-toggle="pill" href="#net-ports" role="tab">{{'ports' | i}}</a>
                </li>
                <li class="nav-item" role="presentation">
                    <a class="nav-link" id="net-leases-tab" data-toggle="pill" href="#net-leases" role="tab">{{'leases' | i}}</a>
                </li>
            </ul>
            <div class="tab-content">
                <div class="tab-pane fade show active" id="net-overview" role="tabpanel">
                    <div class="res-overview">
                        <div class="res-head">
                            <span class="res-name">{{name}}</span>
                            <span class="res-state {{stateClass}}" data-state="{{state}}">{{stateLabel}}</span>
                        </div>
                        <div class="res-metrics res-metrics-5">
                            <div class="res-metric">
                                <span class="res-metric-label">{{'bridge' | i}}</span>
                                <span class="res-metric-value">{{bridgeText}}</span>
                                <span class="res-metric-sub">{{modeText}}</span>
                            </div>
                            <div class="res-metric">
                                <span class="res-metric-label">{{'address' | i}}</span>
                                <span class="res-metric-value">{{addressText}}</span>
                                <span class="res-metric-sub">{{'netmask' | i}} {{netmaskText}}</span>
                            </div>
                            <div class="res-metric">
                                <span class="res-metric-label">{{'ports' | i}}</span>
                                <span class="res-metric-value" data-net-ports>--</span>
                                <span class="res-metric-sub" data-net-ports-sub>--</span>
                            </div>
                            <div class="res-metric">
                                <span class="res-metric-label">{{'leases' | i}}</span>
                                <span class="res-metric-value" data-net-leases>--</span>
                                <span class="res-metric-sub" data-net-leases-sub>--</span>
                            </div>
                            <button type="button" id="net-traffic-tile" class="res-metric res-metric-button"
                                    title="{{'click to enlarge' | i}}">
                                <span class="res-metric-label">{{'traffic' | i}}</span>
                                <span class="res-metric-value">RX <b data-net-rx>--</b></span>
                                <span class="res-metric-sub">TX <b data-net-tx>--</b></span>
                                <span class="d-block" data-net-spark-plot></span>
                            </button>
                        </div>
                        <dl class="res-facts">
                            <div class="res-fact"><dt>{{'uuid' | i}}</dt><dd class="res-code">{{uuidText}}</dd></div>
                            <div class="res-fact"><dt>{{'type' | i}}</dt><dd>{{typeText}}</dd></div>
                            <div class="res-fact"><dt>{{'range' | i}}</dt><dd>{{rangeText}}</dd></div>
                            <div class="res-fact"><dt>{{'dns' | i}}</dt><dd>{{dnsText}}</dd></div>
                            <div class="res-fact"><dt>{{'domain' | i}}</dt><dd>{{domainText}}</dd></div>
                            <div class="res-fact"><dt>{{'autostart' | i}}</dt><dd>{{autostartText}}</dd></div>
                        </dl>
                    </div>
                </div>
                <div class="tab-pane fade" id="net-ports" role="tabpanel">
                    <div class="card-body-tbl">
                        <table class="table table-striped">
                            <thead>
                            <tr>
                                <th>{{'guest' | i}}</th>
                                <th>{{'device' | i}}</th>
                                <th>{{'mac' | i}}</th>
                                <th>{{'ip address' | i}}</th>
                                <th>{{'model' | i}}</th>
                                <th>{{'type' | i}}</th>
                                <th>{{'source' | i}}</th>
                            </tr>
                            </thead>
                            <tbody id="net-port-body">
                            <tr><td colspan="7" class="text-center text-muted">{{'loading' | i}}</td></tr>
                            </tbody>
                        </table>
                    </div>
                </div>
                <div class="tab-pane fade" id="net-leases" role="tabpanel">
                    <div class="card-body-tbl">
                        <table class="table table-striped">
                            <thead>
                            <tr>
                                <th>{{'ip address' | i}}</th>
                                <th>{{'mac' | i}}</th>
                                <th>{{'hostname' | i}}</th>
                                <th>{{'prefix' | i}}</th>
                                <th>{{'type' | i}}</th>
                            </tr>
                            </thead>
                            <tbody id="net-lease-body">
                            <tr><td colspan="5" class="text-center text-muted">{{'loading' | i}}</td></tr>
                            </tbody>
                        </table>
                    </div>
                </div>
            </div>
        </div>`;
    }

    loadStats() {
        this.api.networkStats(this.node, this.name, "1h", (resp) => {
            if (!this.alive) {
                return;
            }
            this.stats = resp || {};
            const ports = this.stats.ports || {};
            const leases = this.stats.leases || {};
            $(this.id("[data-net-ports]")).text(String(Number(ports.total) || 0));
            $(this.id("[data-net-ports-sub]")).text(
                `${Number(ports.active) || 0} ${I18N.i("active")}`);
            $(this.id("[data-net-leases]")).text(String(Number(leases.used) || 0));
            $(this.id("[data-net-leases-sub]")).text(
                `${I18N.i("address pool")} ${Number(leases.pool) || 0}`);
            $(this.id("[data-net-rx]")).text(formatRate(this.stats.rx));
            $(this.id("[data-net-tx]")).text(formatRate(this.stats.tx));
            const points = Array.isArray(this.stats.points) ? this.stats.points : [];
            $(this.id("[data-net-spark-plot]")).html(sparkline(points, [
                {key: "rx", color: "#34d399", axis: "left", label: I18N.i("receive")},
                {key: "tx", color: "#fbbf24", axis: "left", label: I18N.i("transmit"), dash: "5 4"},
            ], {
                width: 340, height: 150, start: this.stats.start, end: this.stats.end, yNice: "rate",
            }));
        }, () => {
            // Stats are best-effort; the config view remains useful.
        });
    }

    // The traffic tile opens the bridge chart: the same RX/TX rates with axes,
    // hover values and a 1h/6h/24h switch that re-reads the node history.
    openTrafficZoom() {
        const name = String((this.network && this.network.name) || this.name);
        const series = () => [
            {key: "rx", color: "#34d399", axis: "left", label: I18N.i("receive")},
            {key: "tx", color: "#fbbf24", axis: "left", label: I18N.i("transmit"), dash: "5 4"},
        ];
        openMetricZoom({
            title: I18N.i("traffic"),
            subtitle: name,
            load: (range, done, fail) => this.api.networkStats(this.node, this.name, range, done, fail),
            draw: (stats) => ({
                points: Array.isArray(stats.points) ? stats.points : [],
                series: series(),
                opts: {
                    width: 1080, height: 430,
                    start: stats.start, end: stats.end,
                    yFormat: formatRate, yNice: "rate",
                    xTicks: 12, hover: true,
                    tip: (point) => `<div class="line-chart-tip-time">${escapeHtml(formatTime(point.t))}</div>` +
                        `<div class="line-chart-tip-row"><i style="background:#34d399"></i>` +
                        `<span>${escapeHtml(I18N.i("receive"))}</span>` +
                        `<b>${escapeHtml(formatRate(point.rx))}</b></div>` +
                        `<div class="line-chart-tip-row"><i style="background:#fbbf24"></i>` +
                        `<span>${escapeHtml(I18N.i("transmit"))}</span>` +
                        `<b>${escapeHtml(formatRate(point.tx))}</b></div>`,
                },
            }),
            meta: (stats) => `<span><i class="perf-dot rx"></i>${escapeHtml(I18N.i("receive"))} ` +
                `<b>${escapeHtml(formatRate(stats.rx))}</b></span>` +
                `<span><i class="perf-dot tx"></i>${escapeHtml(I18N.i("transmit"))} ` +
                `<b>${escapeHtml(formatRate(stats.tx))}</b></span>` +
                `<span>${escapeHtml(stats.bridge || "—")}</span>`,
        });
    }

    loadPorts() {
        this.api.networkPorts(this.node, this.name, (resp) => {
            if (!this.alive) {
                return;
            }
            const items = (resp && Array.isArray(resp.items)) ? resp.items : [];
            this.ports = items;
            $(this.id("#net-port-body")).html(this.compile(`
                {{if (items.length === 0)}}
                <tr><td colspan="7" class="text-center text-muted">{{'no ports' | i}}</td></tr>
                {{/if}}
                {{each items port}}
                <tr>
                    <td>{{port.domain && port.domain.name ? port.domain.name : '—'}}</td>
                    <td>{{port.device || port.name || '—'}}</td>
                    <td class="res-code">{{port.address || '—'}}{{if port.address}} <button type="button"
                            class="btn btn-link btn-sm p-0 js-copy-text" data-copy-text="{{port.address}}"
                            title="{{'copy' | i}}" aria-label="{{'copy' | i}}"><i class="bi bi-clipboard"
                            aria-hidden="true"></i></button>{{/if}}</td>
                    <td>{{port.ipaddr || '—'}}{{if port.ipaddr}} <button type="button"
                            class="btn btn-link btn-sm p-0 js-copy-text" data-copy-text="{{port.ipaddr}}"
                            title="{{'copy' | i}}" aria-label="{{'copy' | i}}"><i class="bi bi-clipboard"
                            aria-hidden="true"></i></button>{{/if}}</td>
                    <td>{{port.model || '—'}}</td>
                    <td>{{port.type || '—'}}</td>
                    <td>{{port.source || '—'}}</td>
                </tr>
                {{/each}}`, {items: items}));
        }, () => {
            $(this.id("#net-port-body")).html(
                `<tr><td colspan="7" class="text-center text-muted">${I18N.i("no ports")}</td></tr>`);
        });
    }

    loadLeases() {
        this.api.networkLeases(this.node, this.name, (resp) => {
            if (!this.alive) {
                return;
            }
            const items = ((resp && Array.isArray(resp.items)) ? resp.items : []).map((lease) => Object.assign({}, lease, {
                typeText: Number(lease.type) === 1 ? "IPv6" : "IPv4",
            }));
            this.leases = items;
            $(this.id("#net-lease-body")).html(this.compile(`
                {{if (items.length === 0)}}
                <tr><td colspan="5" class="text-center text-muted">{{'no leases' | i}}</td></tr>
                {{/if}}
                {{each items lease}}
                <tr>
                    <td>{{lease.ipAddr || '—'}}{{if lease.ipAddr}} <button type="button"
                            class="btn btn-link btn-sm p-0 js-copy-text" data-copy-text="{{lease.ipAddr}}"
                            title="{{'copy' | i}}" aria-label="{{'copy' | i}}"><i class="bi bi-clipboard"
                            aria-hidden="true"></i></button>{{/if}}</td>
                    <td class="res-code">{{lease.mac || '—'}}{{if lease.mac}} <button type="button"
                            class="btn btn-link btn-sm p-0 js-copy-text" data-copy-text="{{lease.mac}}"
                            title="{{'copy' | i}}" aria-label="{{'copy' | i}}"><i class="bi bi-clipboard"
                            aria-hidden="true"></i></button>{{/if}}</td>
                    <td>{{lease.hostname || '—'}}</td>
                    <td>{{lease.prefix}}</td>
                    <td>{{lease.typeText}}</td>
                </tr>
                {{/each}}`, {items: items}));
        }, () => {
            $(this.id("#net-lease-body")).html(
                `<tr><td colspan="5" class="text-center text-muted">${I18N.i("no leases")}</td></tr>`);
        });
    }

    bindActions() {
        $(this.id("#net-actions"))
            .off("click.polarstar", "[data-action]")
            .on("click.polarstar", "[data-action]", (e) => {
                e.preventDefault();
                this.onAction($(e.currentTarget));
            });
        // The traffic tile opens the full bridge chart.
        $(this.id("#net-body"))
            .off("click.polarstar", "#net-traffic-tile")
            .on("click.polarstar", "#net-traffic-tile", () => this.openTrafficZoom());
        $(this.id("#net-body"))
            .off("click.polarstar", "[data-copy-text]")
            .on("click.polarstar", "[data-copy-text]", (e) => {
                e.preventDefault();
                this.copyValue($(e.currentTarget).attr("data-copy-text"));
            });
    }

    copyValue(value) {
        const text = String(value || "");
        if (!text || text === "—" || text === "-") {
            return;
        }
        Utils.copyText(text).then(
            () => Toast.show("success", I18N.i("copied")),
            () => Toast.show("warning", I18N.i("copy failed")));
    }

    onAction(button) {
        const action = String(button.attr("data-action") || "");
        if (!action) {
            return;
        }
        if (action === "delete") {
            this.confirm({
                title: "confirm delete network",
                prompt: "are you sure you want to remove",
                name: this.name,
                hint: "delete network warning",
            }, () => this.perform((done, fail) => this.api.deleteNetwork(this.name, this.node, done, fail)));
            return;
        }
        this.perform((done, fail) => this.api.networkAction(this.name, this.node, action, done, fail));
    }
}
