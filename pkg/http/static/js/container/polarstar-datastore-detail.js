import {I18N} from "../lib/i18n.js";
import {Alert} from "../lib/alert.js";
import {ClusterApi} from "../api/clusterapi.js";
import {sparkline} from "../lib/linechart.js";
import {PolarStarPage, stateClass, stateLabel} from "./polarstar-guests.js";

// One datastore on one node: configuration and capacity in the overview, the
// volume list in a tab, and the last-hour usage trend of the pool.
export class DataStoreDetail extends PolarStarPage {
    // {
    //    parent: "#container",
    //    node: "node-a",
    //    name: "datastore@01",
    // }
    constructor(props) {
        super(Object.assign({}, props, {
            title: "datastore details",
            description: "cluster datastores description",
            icon: "bi-hdd-stack",
            tone: "tone-violet",
            loading: "loading",
            failed: "failed to load cluster datastores",
            empty: "no cluster datastores",
            count: "cluster datastores count",
            filter: "filter cluster datastores",
        }));
        this.node = String(props.node || "");
        this.name = String(props.name || "");
        this.api = new ClusterApi({silent: true});
        this.store = null;
        this.stats = null;
        // Only the volumes of the current list are selectable; every reload
        // clears the selection.
        this.volumeSelection = new Map();
        this.volumeBusy = false;
        this.render();
        this.loading();
    }

    loading() {
        this.title(I18N.i("datastore details"));
        $(this.id("#refresh")).off("click").on("click", () => this.refresh());
        // The store body (tabs, volume table, batch bar) is re-rendered on
        // every refresh, so the handlers are delegated from the stable body
        // container instead of bound to the elements themselves.
        $(this.id("#ds-body"))
            .off("change.polarstar", "#ds-volume-all")
            .on("change.polarstar", "#ds-volume-all", (e) => {
                this.volumeSelectAll($(e.currentTarget).prop("checked"));
            })
            .off("change.polarstar", ".js-volume-select")
            .on("change.polarstar", ".js-volume-select", (e) => {
                this.volumeToggle($(e.currentTarget));
            })
            .off("click.polarstar", "#ds-volume-delete")
            .on("click.polarstar", "#ds-volume-delete", () => this.deleteSelectedVolumes())
            .off("click.polarstar", "#ds-volume-clear")
            .on("click.polarstar", "#ds-volume-clear", () => this.volumeClear());
        this.refresh();
    }

    template() {
        return this.compile(`
        <div id="index">
        <div id="datastore-detail" class="card shadow">
            <div class="card-header">
                <div class="row align-items-center">
                    <div class="col-auto mr-2">
                        <a class="btn btn-outline-dark btn-sm" href="#/datastores">
                            <i class="bi bi-arrow-left" aria-hidden="true"></i>{{'tab datastores' | i}}
                        </a>
                    </div>
                    <div class="col-auto mr-auto">
                        <div class="page-head">
                            <span class="page-mark tone-violet"><i class="bi bi-hdd-stack" aria-hidden="true"></i></span>
                            <span class="page-head-text">
                                <span class="page-head-title" id="ds-title">{{name}}</span>
                                <span class="page-head-desc" id="ds-subtitle">{{'datastore details' | i}}</span>
                            </span>
                        </div>
                    </div>
                    <div class="col-auto">
                        <span id="ds-state" class="res-state st-unknown">—</span>
                        <button id="refresh" type="button" class="btn btn-outline-dark btn-sm">
                            <i class="bi bi-arrow-clockwise" aria-hidden="true"></i>{{'refresh' | i}}
                        </button>
                    </div>
                </div>
            </div>
            <div id="ds-body" class="card-body"></div>
        </div>
        <div id="confirm-modal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true"></div>
        </div>`, {name: this.name});
    }

    refresh() {
        const seq = ++this.seq;
        $(this.id("#ds-state")).attr("class", "res-state st-unknown").text("—");
        $(this.id("#ds-body")).html(`<div class="text-center text-muted py-4">
            <span class="spinner-border spinner-border-sm mr-2" role="status" aria-hidden="true"></span>
            ${I18N.i("loading")}</div>`);
        this.api.datastore(this.node, this.name, (resp) => {
            if (!this.alive || seq !== this.seq) {
                return;
            }
            this.store = resp || {};
            this.apply(this.store);
            this.loadStats();
            this.loadVolumes();
        }, (err) => {
            if (!this.alive || seq !== this.seq) {
                return;
            }
            this.renderError(err);
        });
    }

    renderError(err) {
        const reason = (err && (err.message || err.statusText)) || I18N.i("failed to load cluster datastores");
        $(this.id("#ds-body")).html(this.compile(`
            <div class="alert alert-danger mb-0" role="alert">
                <i class="bi bi-exclamation-triangle" aria-hidden="true"></i>
                {{'failed to load cluster datastores' | i}}
                <span class="text-muted small d-block mt-1">{{reason}}</span>
            </div>`, {reason: String(reason)}));
    }

    apply(item) {
        const state = String(item.state || "");
        const name = String(item.name || this.name);
        const capacity = Number(item.capacity) || 0;
        const available = Number(item.available) || 0;
        const used = Number(item.allocation) || Math.max(0, capacity - available);
        const pct = capacity > 0 ? Math.min(100, Math.max(0, used / capacity * 100)) : 0;
        const tone = pct >= 90 ? "crit" : pct >= 75 ? "warn" : "ok";
        const view = Object.assign({}, item, {
            node: this.node,
            name,
            state,
            stateClass: stateClass(state),
            stateLabel: stateLabel(state),
            typeText: item.type || "—",
            formatText: item.format || "—",
            sourceText: item.source || "—",
            uuidText: item.uuid || "—",
            idText: item.id || "—",
            autostartText: item.autostart ? I18N.i("autostart") : "—",
            capacityText: capacity,
            availableText: available,
            usedText: used,
            usedPct: pct,
            usedPctText: capacity > 0 ? `${pct.toFixed(1)}%` : "—",
            usedTone: tone,
        });
        this.title(name);
        $(this.id("#ds-title")).text(name);
        $(this.id("#ds-subtitle")).text(`${view.typeText} · ${this.node}`);
        $(this.id("#ds-state")).attr("class", `res-state ${view.stateClass}`)
            .attr("data-state", state).text(view.stateLabel);
        $(this.id("#ds-body")).html(this.compile(this.detailTemplate, view));
    }

    get detailTemplate() {
        return `
        <div class="row card-body-hdl">
            <div class="col-auto mr-auto text-muted">
                <i class="bi bi-hdd-rack" aria-hidden="true"></i>
                {{'node' | i}} <span class="node-name">{{node}}</span>
            </div>
        </div>
        <div class="card-tab">
            <ul class="nav nav-pills justify-content-start pb-1 card-header" role="tablist">
                <li class="nav-item" role="presentation">
                    <a class="nav-link active" id="ds-overview-tab" data-toggle="pill" href="#ds-overview" role="tab">{{'overview' | i}}</a>
                </li>
                <li class="nav-item" role="presentation">
                    <a class="nav-link" id="ds-volumes-tab" data-toggle="pill" href="#ds-volumes" role="tab">{{'volumes' | i}}</a>
                </li>
            </ul>
            <div class="tab-content">
                <div class="tab-pane fade show active" id="ds-overview" role="tabpanel">
                    <div class="res-overview">
                        <div class="res-head">
                            <span class="res-name">{{name}}</span>
                            <span class="res-state {{stateClass}}" data-state="{{state}}">{{stateLabel}}</span>
                        </div>
                        <div class="res-metrics res-metrics-4">
                            <div class="res-metric">
                                <span class="res-metric-label">{{'capacity' | i}}</span>
                                <span class="res-metric-value">{{capacityText | prettyByte}}</span>
                            </div>
                            <div class="res-metric">
                                <span class="res-metric-label">{{'used' | i}}</span>
                                <span class="res-metric-value">{{usedText | prettyByte}}</span>
                                <span class="res-metric-sub">{{usedPctText}}</span>
                            </div>
                            <div class="res-metric">
                                <span class="res-metric-label">{{'available' | i}}</span>
                                <span class="res-metric-value">{{availableText | prettyByte}}</span>
                            </div>
                            <div class="res-metric">
                                <span class="res-metric-label">{{'type' | i}}</span>
                                <span class="res-metric-value">{{typeText}}</span>
                                <span class="res-metric-sub">{{formatText}}</span>
                            </div>
                        </div>
                        <div class="res-meter" style="height:6px">
                            <span class="res-meter-fill {{usedTone}}" style="width:{{usedPct}}%"></span>
                        </div>
                        <dl class="res-facts">
                            <div class="res-fact"><dt>{{'uuid' | i}}</dt><dd class="res-code">{{uuidText}}</dd></div>
                            <div class="res-fact"><dt>{{'id' | i}}</dt><dd>{{idText}}</dd></div>
                            <div class="res-fact"><dt>{{'source' | i}}</dt><dd class="res-code">{{sourceText}}</dd></div>
                            <div class="res-fact"><dt>{{'autostart' | i}}</dt><dd>{{autostartText}}</dd></div>
                        </dl>
                        <div class="mt-2">
                            <span class="res-metric-label">{{'usage trend' | i}}</span>
                            <div data-ds-spark-plot></div>
                        </div>
                    </div>
                </div>
                <div class="tab-pane fade" id="ds-volumes" role="tabpanel">
                    <div id="ds-volume-batch" class="polarstar-batch d-none" role="region"
                         aria-label="{{'batch actions' | i}}">
                        <span id="ds-volume-count" class="polarstar-batch-count">0</span>
                        <button id="ds-volume-delete" type="button" class="btn btn-outline-danger btn-sm" disabled>
                            <i class="bi bi-trash" aria-hidden="true"></i>{{'delete' | i}}
                        </button>
                        <button id="ds-volume-clear" type="button" class="btn btn-link btn-sm">
                            {{'clear selection' | i}}
                        </button>
                    </div>
                    <div class="card-body-tbl">
                        <table class="table table-striped">
                            <thead>
                            <tr>
                                <th class="cell-select"><input id="ds-volume-all" type="checkbox"
                                        aria-label="{{'select all rows' | i}}"></th>
                                <th>{{'name' | i}}</th>
                                <th>{{'type' | i}}</th>
                                <th>{{'capacity' | i}}</th>
                                <th>{{'allocation' | i}}</th>
                            </tr>
                            </thead>
                            <tbody id="ds-volume-body">
                            <tr><td colspan="5" class="text-center text-muted">{{'loading' | i}}</td></tr>
                            </tbody>
                        </table>
                    </div>
                </div>
            </div>
        </div>`;
    }

    loadStats() {
        this.api.datastoreStats(this.node, this.name, (resp) => {
            if (!this.alive) {
                return;
            }
            this.stats = resp || {};
            const points = Array.isArray(this.stats.points) ? this.stats.points : [];
            $(this.id("[data-ds-spark-plot]")).html(sparkline(points,
                [{key: "pct", color: "#38bdf8", axis: "left", label: I18N.i("used")}], {
                    width: 340, height: 150, yMax: 100,
                    start: this.stats.start, end: this.stats.end,
                    yFormat: (v) => `${Math.round(v)}%`,
                }));
        }, () => {
            // Stats are best-effort.
        });
    }

    loadVolumes() {
        this.api.datastoreVolumes(this.node, this.name, (resp) => {
            if (!this.alive) {
                return;
            }
            const items = (resp && Array.isArray(resp.items)) ? resp.items : [];
            $(this.id("#ds-volume-body")).html(this.compile(`
                {{if (items.length === 0)}}
                <tr><td colspan="5" class="text-center text-muted">{{'no volumes' | i}}</td></tr>
                {{/if}}
                {{each items vol}}
                <tr data-volume="{{vol.name}}" data-type="{{vol.type}}">
                    <td class="cell-select"><input class="js-volume-select" type="checkbox"
                            aria-label="{{'select row' | i}}"></td>
                    <td class="text-truncate" title="{{vol.name}}">{{vol.name}}</td>
                    <td>{{vol.type || '—'}}</td>
                    <td>{{if vol.capacity}}{{vol.capacity | prettyByte}}{{else}}—{{/if}}</td>
                    <td>{{if vol.allocation}}{{vol.allocation | prettyByte}}{{else}}—{{/if}}</td>
                </tr>
                {{/each}}`, {items: items}));
            this.volumeClear();
        }, () => {
            $(this.id("#ds-volume-body")).html(
                `<tr><td colspan="5" class="text-center text-muted">${I18N.i("no volumes")}</td></tr>`);
            this.volumeClear();
        });
    }

    // ---- volume bulk selection ------------------------------------------
    volumeKey(row) {
        return String(row.attr("data-volume") || "");
    }

    volumeToggle(input) {
        const row = input.closest("tr");
        const name = this.volumeKey(row);
        if (name === "") {
            return;
        }
        if (input.prop("checked")) {
            this.volumeSelection.set(name, {name, type: String(row.attr("data-type") || "")});
        } else {
            this.volumeSelection.delete(name);
        }
        this.volumeUpdateBar();
    }

    volumeSelectAll(checked) {
        $(this.id("#ds-volume-body")).find(".js-volume-select").each((_, element) => {
            const input = $(element);
            const row = input.closest("tr");
            const name = this.volumeKey(row);
            input.prop("checked", !!checked);
            if (checked && name !== "") {
                this.volumeSelection.set(name, {name, type: String(row.attr("data-type") || "")});
            } else {
                this.volumeSelection.delete(name);
            }
        });
        this.volumeUpdateBar();
    }

    volumeClear() {
        this.volumeSelection.clear();
        $(this.id("#ds-volume-all")).prop({checked: false, indeterminate: false});
        $(this.id("#ds-volume-body")).find(".js-volume-select").prop("checked", false);
        this.volumeUpdateBar();
    }

    volumeUpdateBar() {
        const count = this.volumeSelection.size;
        $(this.id("#ds-volume-batch")).toggleClass("d-none", count === 0);
        $(this.id("#ds-volume-count")).text(
            I18N.i("selected count").replace("{count}", String(count)));
        $(this.id("#ds-volume-delete")).prop("disabled", this.volumeBusy || count === 0);
        const boxes = $(this.id("#ds-volume-body")).find(".js-volume-select");
        const checked = boxes.filter(":checked");
        const all = $(this.id("#ds-volume-all"));
        if (all.length > 0) {
            all.prop({
                checked: boxes.length > 0 && checked.length === boxes.length,
                indeterminate: checked.length > 0 && checked.length < boxes.length,
            });
        }
    }

    deleteSelectedVolumes() {
        const items = Array.from(this.volumeSelection.values());
        if (items.length === 0 || this.volumeBusy) {
            return;
        }
        this.confirm({
            title: "confirm delete volume",
            prompt: "are you sure you want to delete",
            name: this.batchName(items),
            hint: "delete volume warning",
        }, () => this.runDeleteVolumes(items));
    }

    // Sequential like the list pages: one request per volume, then a summary.
    runDeleteVolumes(items) {
        this.volumeBusy = true;
        this.volumeUpdateBar();
        let ok = 0;
        let failed = 0;
        let firstError = "";
        const next = (index) => {
            if (!this.alive) {
                return;
            }
            if (index >= items.length) {
                this.volumeBusy = false;
                const message = I18N.i("batch result")
                    .replace("{ok}", String(ok))
                    .replace("{failed}", String(failed));
                if (failed === 0) {
                    Alert.success(this.api.tasks, message);
                } else {
                    Alert.warn(this.api.tasks, `${message}${firstError ? `: ${firstError}` : ""}`);
                }
                this.loadVolumes();
                this.loadStats();
                return;
            }
            const item = items[index];
            this.api.deleteVolume(this.name, item.name, this.node, () => {
                ok += 1;
                next(index + 1);
            }, (err) => {
                failed += 1;
                if (!firstError) {
                    firstError = this.reason(err || {});
                }
                next(index + 1);
            });
        };
        next(0);
    }
}
