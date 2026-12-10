import {Container} from "./container.js"
import {CollapseWid} from "../widget/collapse.js";
import {DataStoreApi} from "../api/datastoresapi.js";
import {PoolCtl as PoolController} from "../controller/poolctl.js";
import {Api} from "../api/api.js";
import {VolumeRemoveWid} from "../widget/volume/volumeremove.js";
import {VolumeApi} from "../api/volumeapi.js";
import {I18N} from "../lib/i18n.js";
import {formatClock} from "../lib/time.js";
import {bindChartHover, lineChart, sparkline} from "../lib/linechart.js";
import {formatBytes, escapeHtml} from "../widget/datastore/usagecard.js";
import {hideModal} from "../lib/modal.js";


export class Pool extends Container {

    constructor(props) {
        super(props);
        this.default = props.default || 'volumes';
        this.uuid = props.uuid;
        this.current = "#datastores";

        this.render();
    }

    render() {
        new DataStoreApi({uuids: this.uuid}).get(this, (e) => {
            this.title(e.resp.name);
            this.view = $(this.template(e.resp));
            this.view.find('#header #refresh').on('click', (e) => {
                this.render();
            });
            $(this.parent).html(this.view);
            this.loading();
        });
    }

    loading() {
        // CollapseWid
        $(this.id('#collapseOver')).fadeIn('slow');
        $(this.id('#collapseOver')).collapse('show');
        new CollapseWid({
            pages: [
                {id: this.id('#collapseVol'), name: 'volumes'},
            ],
            default: this.default,
            update: false,
        });

        new PoolController({
            id: this.id(),
            header: {id: this.id("#header")},
            confirm: this.id("#confirmActionModal"),
            volumes: {
                id: this.id("#volumes"),
                upload: "#uploadPoolModal",
                onRemove: (objs) => {
                    new VolumeRemoveWid({
                        id: this.id('#removeVolModal'),
                        name: objs.uuids,
                    }).onsubmit((e) => {
                        new VolumeApi(objs).delete();
                    });
                }
            },
            upload: '#uploadStoreModal',
        });

        // Live usage trend: the sampler records every datastore's capacity.
        this.view.on('click', '[data-ds-spark]', () => this.openZoom());
        this.watchStats();
    }

    watchStats() {
        if (this.statsTimer) {
            window.clearInterval(this.statsTimer);
            this.statsTimer = 0;
        }
        this.refreshStats();
        this.statsTimer = window.setInterval(() => {
            if (!this.view || this.view.length === 0 || !document.body.contains(this.view[0])) {
                window.clearInterval(this.statsTimer);
                this.statsTimer = 0;
                return;
            }
            this.refreshStats();
        }, 30000);
    }

    refreshStats() {
        new DataStoreApi({uuids: this.uuid}).stats((e) => {
            this.updateStats(e.resp || {});
        }, () => {
            // A failed poll keeps the values already on screen.
        });
    }

    updateStats(resp) {
        this.stats = resp;
        this.statsName = resp.name || "";
        let points = Array.isArray(resp.points) ? resp.points : [];
        let target = this.view.find("[data-ds-spark-plot]");
        target.html(sparkline(points, this.usageSeries(), {
            width: 340,
            height: 150,
            yMax: 100,
            start: resp.start,
            end: resp.end,
            yFormat: (v) => `${Math.round(v)}%`,
        }));
        this.view.find("[data-ds-used]").text(formatBytes(Number(resp.used) || 0));
        this.view.find("[data-ds-pct]").text(`${(Number(resp.pct) || 0).toFixed(1)}%`);
        if (this.zoom) {
            this.renderZoom();
        }
    }

    usageSeries() {
        return [{key: "pct", color: "#38bdf8", axis: "left", label: I18N.i("used")}];
    }

    openZoom() {
        if (!this.stats || !Array.isArray(this.stats.points) || this.stats.points.length === 0 || this.zoom) {
            return;
        }
        let modal = $(this.zoomTemplate());
        modal.on("click", "[data-ds-close]", () => hideModal(modal));
        modal.on("hidden.bs.modal.dsstats", () => {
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
                            <h5 class="modal-title">${escapeHtml(I18N.i("usage trend"))} · ${escapeHtml(this.statsName || "")}</h5>
                            <button type="button" class="close" data-ds-close aria-label="${escapeHtml(I18N.i("close"))}">
                                <span aria-hidden="true">&times;</span>
                            </button>
                        </div>
                        <div class="modal-body">
                            <div class="gu-zoom-meta" data-ds-zoom-meta></div>
                            <div data-ds-zoom-chart></div>
                            <p class="gu-chart-hint">${escapeHtml(I18N.i("hover a point for its values"))}</p>
                        </div>
                        <div class="modal-footer">
                            <button type="button" class="btn btn-outline-dark btn-sm" data-ds-close>${escapeHtml(I18N.i("close"))}</button>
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
            yMax: 100,
            start: this.stats.start,
            end: this.stats.end,
            yFormat: (v) => `${Math.round(v)}%`,
            xTicks: 12,
            hover: true,
            empty: I18N.i("no data"),
            tip: (point) => this.tipHTML(point),
        };
        let target = this.zoom.find("[data-ds-zoom-chart]");
        target.html(lineChart(points, this.usageSeries(), opts));
        bindChartHover(target.find(".line-chart-frame")[0], points, this.usageSeries(), opts);
        let meta = `<span><i class="perf-dot rx"></i>${escapeHtml(I18N.i("capacity"))} ` +
            `<b>${escapeHtml(formatBytes(Number(this.stats.capacity) || 0))}</b></span>` +
            `<span><i class="perf-dot tx"></i>${escapeHtml(I18N.i("used"))} ` +
            `<b>${escapeHtml(formatBytes(Number(this.stats.used) || 0))}</b></span>` +
            `<span>${escapeHtml(this.stats.name || "-")}</span>`;
        this.zoom.find("[data-ds-zoom-meta]").html(meta);
    }

    tipHTML(point) {
        let pct = Number(point.pct) || 0;
        let used = Number(point.used) || 0;
        return `<div class="line-chart-tip-time">${escapeHtml(formatClock(Number(point.t)))}</div>` +
            `<div class="line-chart-tip-row"><i style="background:#38bdf8"></i>` +
            `<span>${escapeHtml(I18N.i("used"))}</span>` +
            `<b>${escapeHtml(formatBytes(used))} · ${pct.toFixed(1)}%</b></div>`;
    }

    template(v) {
        let dumpUrl = Api.path(`/api/datastore/${v.uuid}?format=xml`);
        v.capPct = v.capacity > 0 ? Math.min(100, Math.round((v.allocation || 0) / v.capacity * 100)) : 0;
        v.freeBytes = Math.max(0, (v.capacity || 0) - (v.allocation || 0));

        return this.compile(`
        <div id="datastores" data="{{uuid}}" name="{{name}}" state="{{state}}" autostart="{{autostart}}">
        <div id="header" class="card shadow">
            <div class="card-header">
                <div class="text-left page-head">
                    <span class="page-mark tone-violet"><i class="bi bi-hdd-stack" aria-hidden="true"></i></span>
                    <a id="refresh" class="none" href="javascript:void(0)">{{name}}</a>
                </div>
            </div>
            <!-- Overview -->
            <div class="card-body">
                <!-- Header buttons -->
                <div class="row card-body-hdl">
                    <div class="col-auto mr-auto">
                        <button id="upload" type="button" class="btn btn-outline-info btn-sm"
                                 data-toggle="modal" data-target="#uploadStoreModal">
                            <i class="bi bi-upload" aria-hidden="true"></i>{{'upload file' | i}}
                        </button>
                        <button id="autostart" type="button" class="btn btn-outline-dark btn-sm">
                            <i class="bi bi-power" aria-hidden="true"></i>{{if autostart}}{{'disable autostart' | i}}{{else}}{{'enable autostart' | i}}{{/if}}
                        </button>
                        <div id="btns-more" class="btn-group btn-group-sm" role="group">
                            <button id="btns-more" type="button" class="btn btn-outline-dark dropdown-toggle"
                                    data-toggle="dropdown" aria-expanded="true" aria-expanded="false">
                                <i class="bi bi-three-dots" aria-hidden="true"></i>{{'actions' | i}}
                            </button>
                            <div name="btn-more" class="dropdown-menu" aria-labelledby="btns-more">
                                <a id="edit" class="dropdown-item disabled" href="javascript:void(0)"
                                   aria-disabled="true" tabindex="-1"
                                   title="{{'not available yet' | i}}"><i class="bi bi-pencil" aria-hidden="true"></i>{{'edit' | i}}</a>
                                <a id="dumpxml" class="dropdown-item" href="${dumpUrl}"><i class="bi bi-file-earmark-code" aria-hidden="true"></i>{{'dump xml' | i}}</a>
                                <div class="dropdown-divider"></div>
                                <a id="destroy" class="dropdown-item" href="javascript:void(0)"><i class="bi bi-x-octagon" aria-hidden="true"></i>{{'destroy' | i}}</a>
                                <a id="remove" class="dropdown-item" href="javascript:void(0)"><i class="bi bi-trash" aria-hidden="true"></i>{{'remove' | i}}</a>
                            </div>
                        </div>
                    </div>
                    <div class="col-auto">
                        <button id="refresh" type="button" class="btn btn-outline-dark btn-sm"><i class="bi bi-arrow-clockwise" aria-hidden="true"></i>{{'refresh' | i}}</button>
                    </div>
                </div>
                <div class="card-body-tbl row mr-auto ml-auto pt-2 pb-2 pr-1 pl-1">
                    <div class="col-sm-12 col-md-5 col-lg-4">
                        <div class="ds-console">
                            <div class="ds-console-head">
                                <span class="ds-console-title">{{'usage trend' | i}}</span>
                                <span class="gu-range">{{'last hour' | i}}</span>
                            </div>
                            <button type="button" class="ds-spark" data-ds-spark
                                    title="{{'click the trend for the chart with axes' | i}}"
                                    aria-label="{{'usage trend' | i}}">
                                <span data-ds-spark-plot><span class="ds-spark-empty">{{'loading' | i}}</span></span>
                            </button>
                            <p class="gu-chart-hint">{{'click the trend for the chart with axes' | i}}</p>
                        </div>
                    </div>
                    <div class="col-sm-12 col-md-7 col-lg-8">
                        <div class="res-overview ds-overview">
                        <div class="res-head">
                            <span class="res-name" title="{{name}}">{{name}}</span>
                            <span class="res-state st-{{state}}">{{state}}</span>
                        </div>
                        <div class="res-metrics">
                            <div class="res-metric">
                                <span class="res-metric-label">{{'capacity' | i}}</span>
                                <span class="res-metric-value">{{capacity | prettyByte}}</span>
                                <span class="res-metric-sub">{{capPct}}% {{'used' | i}}</span>
                                <span class="res-meter">
                                    <span class="res-meter-fill" style="width: {{capPct}}%"></span>
                                </span>
                            </div>
                            <div class="res-metric">
                                <span class="res-metric-label">{{'allocation' | i}}</span>
                                <span class="res-metric-value">{{allocation | prettyByte}}</span>
                            </div>
                            <div class="res-metric">
                                <span class="res-metric-label">{{'free' | i}}</span>
                                <span class="res-metric-value">{{freeBytes | prettyByte}}</span>
                            </div>
                        </div>
                        <dl class="res-facts">
                            <div class="res-fact">
                                <dt>{{'uuid' | i}}</dt>
                                <dd class="res-code">{{uuid}}</dd>
                            </div>
                            <div class="res-fact">
                                <dt>{{'source' | i}}</dt>
                                <dd class="res-code">{{if source}}{{source}}{{else}}-{{/if}}</dd>
                            </div>
                        </dl>
                        </div>
                    </div>
                </div>
            </div>
        </div>
        <!-- VolumeCtl list-->
        <div id="volumes" class="card shadow">
            <div class="card-header">
                <button class="btn btn-link btn-block text-left btn-sm"
                        type="button" data-toggle="collapse"
                        data-target="#collapseVol" aria-expanded="true" aria-controls="collapseVol">
                    {{'file browser' | i}}
                </button>
            </div>
            <!-- volume actions button-->
            <div class="card-body">
                <div class="row card-body-hdl">
                    <div class="col-auto mr-auto">
                        <button id="upload" type="button" class="btn btn-outline-dark btn-sm"
                                data-toggle="modal" data-target="#uploadPoolModal">
                            <i class="bi bi-upload" aria-hidden="true"></i>{{'upload' | i}}
                        </button>
                        <button id="remove" type="button" class="btn btn-outline-dark btn-sm"
                            data-toggle="modal" data-target="#removeVolModal">
                            <i class="bi bi-trash" aria-hidden="true"></i>{{'remove' | i}}
                        </button>
                    </div>
                    <div class="col-auto mt-auto mb-auto">
                        <button id="datastore" class="btn btn-link btn-sm p-0" data="{{uuid}}">{{name}}:</button>
                        <button id="current"  class="btn btn-link btn-sm p-0 pr-2" data=""></button>
                    </div>
                    <div class="col-auto list-toolbar-right">
                        <div class="list-filter">
                            <i class="bi bi-search" aria-hidden="true"></i>
                            <input id="filter-volumes" type="search" class="form-control form-control-sm"
                                   autocomplete="off" placeholder="{{'filter files' | i}}"
                                   aria-label="{{'filter files' | i}}">
                        </div>
                        <button id="refresh" type="button" class="btn btn-outline-dark btn-sm" ><i class="bi bi-arrow-clockwise" aria-hidden="true"></i>{{'refresh' | i}}</button>
                    </div>
                </div>
                <div class="card-body-tbl">
                    <table class="table table-striped">
                        <thead>
                        <tr>
                            <th><input id="on-all" type="checkbox"></th>
                            <th>{{'type' | i}}</th>
                            <th>{{'name' | i}}</th>
                            <th>{{'capacity' | i}}</th>
                            <th>{{'allocation' | i}}</th>
                        </tr>
                        </thead>
                        <tbody id="display-table">
                        <!-- Loading... -->
                        </tbody>
                    </table>
                </div>
            </div>
        </div>
        <div id="modals">
            <div id="removeVolModal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true"></div>
            <div id="uploadStoreModal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true"></div>
            <div id="uploadPoolModal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true"></div>
            <div id="confirmActionModal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true"></div>
        </div>
        </div>`, v);
    }
}
