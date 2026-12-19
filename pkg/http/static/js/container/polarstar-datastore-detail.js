import {I18N} from "../lib/i18n.js";
import {Alert} from "../lib/alert.js";
import {ClusterApi} from "../api/clusterapi.js";
import {sparkline} from "../lib/linechart.js";
import {formatTime} from "../lib/time.js";
import {formatBytes, escapeHtml} from "../widget/datastore/usagecard.js";
import {openMetricZoom} from "../widget/common/metriczoom.js";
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
        // Relative directory currently shown in the Volumes tab; "" is the
        // datastore root. Directory rows are navigable.
        this.volumeDirectory = "";
        // Volume search: the table is filtered client-side over the loaded
        // directory listing (name, type, date). volumeQuery keeps the typed
        // text, volumeNeedle its normalised matching form.
        this.volumes = [];
        this.volumeQuery = "";
        this.volumeNeedle = "";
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
            .on("click.polarstar", "#ds-volume-clear", () => this.volumeClear())
            .off("click.polarstar", ".js-volume-open")
            .on("click.polarstar", ".js-volume-open", (e) => {
                e.preventDefault();
                this.openVolumeDirectory($(e.currentTarget).attr("data-dir") || "");
            })
            // A directory row is clickable as a whole; the name button remains
            // for keyboard users, so skip the bubbling click it generates.
            .off("click.polarstar", "#ds-volume-body tr[data-type='dir']")
            .on("click.polarstar", "#ds-volume-body tr[data-type='dir']", (e) => {
                if ($(e.target).closest("input, .js-volume-open").length > 0) {
                    return;
                }
                this.openVolumeDirectory($(e.currentTarget).attr("data-dir") || "");
            })
            .off("click.polarstar", ".js-volume-path")
            .on("click.polarstar", ".js-volume-path", (e) => {
                e.preventDefault();
                this.openVolumeDirectory($(e.currentTarget).attr("data-dir") || "");
            })
            .off("click.polarstar", "#ds-trend-tile")
            .on("click.polarstar", "#ds-trend-tile", () => this.openTrendZoom())
            .off("click.polarstar", "#ds-volume-up")
            .on("click.polarstar", "#ds-volume-up", () => this.openVolumeParent())
            .off("input.polarstar", "#ds-volume-filter")
            .on("input.polarstar", "#ds-volume-filter", (e) => {
                this.volumeFilter($(e.currentTarget).val() || "");
            });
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
                                <span class="page-head-line">
                                    <span class="page-head-title" id="ds-title">{{name}}</span>
                                    <span class="page-head-node" id="ds-node" title="{{'node' | i}} {{node}}">
                                        <i class="bi bi-hdd-rack" aria-hidden="true"></i>{{node}}
                                    </span>
                                </span>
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
        </div>`, {name: this.name, node: this.node});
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
        this.title(`${name} · ${this.node}`);
        $(this.id("#ds-title")).text(name);
        $(this.id("#ds-subtitle")).text(view.typeText);
        $(this.id("#ds-state")).attr("class", `res-state ${view.stateClass}`)
            .attr("data-state", state).text(view.stateLabel);
        $(this.id("#ds-body")).html(this.compile(this.detailTemplate, view));
    }

    // A read-only session browses the volume list (including directories) but
    // gets no selection column or batch bar, so the colspan shrinks by one.
    // Columns: [select], name, type, capacity, allocation, modified.
    volumeColumnCount() {
        return this.writer ? 6 : 5;
    }

    get detailTemplate() {
        return `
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
                        <div class="res-metrics res-metrics-5">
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
                            <button type="button" id="ds-trend-tile" class="res-metric res-metric-button"
                                    title="{{'click to enlarge' | i}}"
                                    aria-label="{{'usage trend' | i}} — {{'click to enlarge' | i}}">
                                <span class="res-metric-label">{{'usage trend' | i}}</span>
                                <span class="res-metric-value">{{usedPctText}}</span>
                                <span class="res-metric-sub">{{'last hour' | i}}</span>
                                <span class="d-block" data-ds-spark-plot></span>
                            </button>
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
                    </div>
                </div>
                <div class="tab-pane fade" id="ds-volumes" role="tabpanel">
                    ${this.writer ? `<div id="ds-volume-batch" class="polarstar-batch d-none" role="region"
                         aria-label="{{'batch actions' | i}}">
                        <span id="ds-volume-count" class="polarstar-batch-count">0</span>
                        <button id="ds-volume-delete" type="button" class="btn btn-outline-danger btn-sm" disabled>
                            <i class="bi bi-trash" aria-hidden="true"></i>{{'delete' | i}}
                        </button>
                        <button id="ds-volume-clear" type="button" class="btn btn-link btn-sm">
                            {{'clear selection' | i}}
                        </button>
                    </div>` : ""}
                    <div class="card-body-tbl">
                        <div class="d-flex align-items-center mb-2" id="ds-volume-path-bar">
                            <button id="ds-volume-up" type="button" class="btn btn-outline-dark btn-sm mr-2">
                                <i class="bi bi-arrow-up" aria-hidden="true"></i>{{'parent directory' | i}}
                            </button>
                            <nav id="ds-volume-path" class="small text-muted"
                                 aria-label="{{'volume path' | i}}"></nav>
                            <div class="list-filter ml-auto">
                                <i class="bi bi-search" aria-hidden="true"></i>
                                <input id="ds-volume-filter" type="search"
                                       class="form-control form-control-sm" autocomplete="off"
                                       placeholder="{{'filter volumes' | i}}"
                                       aria-label="{{'filter volumes' | i}}">
                            </div>
                        </div>
                        <table class="table table-striped">
                            <thead>
                            <tr id="ds-volume-head">
                                ${this.writer ? `<th class="cell-select"><input id="ds-volume-all" type="checkbox"
                                        aria-label="{{'select all rows' | i}}"></th>` : ""}
                                <th>{{'name' | i}}</th>
                                <th>{{'type' | i}}</th>
                                <th>{{'capacity' | i}}</th>
                                <th>{{'allocation' | i}}</th>
                                <th>{{'modified at' | i}}</th>
                            </tr>
                            </thead>
                            <tbody id="ds-volume-body">
                            <tr><td colspan="${this.volumeColumnCount()}" class="text-center text-muted">{{'loading' | i}}</td></tr>
                            </tbody>
                        </table>
                    </div>
                </div>
            </div>
        </div>`;
    }

    loadStats() {
        this.api.datastoreStats(this.node, this.name, "1h", (resp) => {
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

    // The usage trend tile opens the full chart: the same percentage series
    // with axes, hover values and a 1h/6h/24h switch that re-reads the node.
    openTrendZoom() {
        const name = String((this.store && this.store.name) || this.name);
        openMetricZoom({
            title: I18N.i("usage trend"),
            subtitle: name,
            load: (range, done, fail) => this.api.datastoreStats(this.node, this.name, range, done, fail),
            draw: (stats) => ({
                points: Array.isArray(stats.points) ? stats.points : [],
                series: [{key: "pct", color: "#38bdf8", axis: "left", label: I18N.i("used")}],
                opts: {
                    width: 1080, height: 430, yMax: 100,
                    start: stats.start, end: stats.end,
                    yFormat: (v) => `${Math.round(v)}%`,
                    xTicks: 12, hover: true,
                    tip: (point) => `<div class="line-chart-tip-time">${escapeHtml(formatTime(point.t))}</div>` +
                        `<div class="line-chart-tip-row"><i style="background:#38bdf8"></i>` +
                        `<span>${escapeHtml(I18N.i("used"))}</span>` +
                        `<b>${escapeHtml(formatBytes(point.used))} · ${(Number(point.pct) || 0).toFixed(1)}%</b></div>`,
                },
            }),
            meta: (stats) => `<span><i class="perf-dot rx"></i>${escapeHtml(I18N.i("capacity"))} ` +
                `<b>${escapeHtml(formatBytes(stats.capacity))}</b></span>` +
                `<span><i class="perf-dot tx"></i>${escapeHtml(I18N.i("used"))} ` +
                `<b>${escapeHtml(formatBytes(stats.used))}</b></span>` +
                `<span>${escapeHtml(name)}</span>`,
        });
    }

    loadVolumes() {
        this.renderVolumePath();
        this.api.datastoreVolumes(this.node, this.name, this.volumeDirectory, (resp) => {
            if (!this.alive) {
                return;
            }
            const items = (resp && Array.isArray(resp.items)) ? resp.items : [];
            this.volumes = items.map((vol) => {
                const type = String((vol && vol.type) || "");
                const modifiedText = vol && vol.modifiedAt ? formatTime(vol.modifiedAt) : "—";
                // The search box matches the name, the type, the rendered date
                // and the raw RFC3339 value, so a pasted timestamp also hits
                // regardless of the browser zone.
                return Object.assign({}, vol, {
                    modifiedText,
                    search: `${(vol && vol.name) || ""} ${type} ${vol && vol.modifiedAt ? vol.modifiedAt : ""} ${modifiedText}`
                        .toLowerCase(),
                });
            });
            this.renderVolumes();
        }, () => {
            // A failed listing keeps the pre-existing message instead of
            // pretending the filter matched nothing.
            this.volumes = [];
            $(this.id("#ds-volume-body")).html(
                `<tr><td colspan="${this.volumeColumnCount()}" class="text-center text-muted">${I18N.i("no volumes")}</td></tr>`);
            this.renderVolumePath();
            this.volumeClear();
        });
    }

    // renderVolumes paints the loaded listing after applying the search box.
    // A filtered repaint clears the batch selection, like the other tables, so
    // a row the operator can no longer see is never deleted by accident.
    renderVolumes() {
        const needle = this.volumeNeedle;
        const items = needle
            ? this.volumes.filter((vol) => String(vol.search || "").indexOf(needle) >= 0)
            : this.volumes;
        const emptyText = needle ? I18N.i("no matching entries") : I18N.i("no volumes");
        $(this.id("#ds-volume-body")).html(this.compile(`
            {{if (items.length === 0)}}
            <tr><td colspan="${this.volumeColumnCount()}" class="text-center text-muted">{{emptyText}}</td></tr>
            {{/if}}
            {{each items vol}}
            <tr data-volume="{{vol.name}}" data-type="{{vol.type}}" data-dir="{{vol.name}}">
                ${this.writer ? `<td class="cell-select"><input class="js-volume-select" type="checkbox"
                        aria-label="{{'select row' | i}}"></td>` : ""}
                <td class="text-truncate" title="{{vol.name}}">
                    {{if vol.type === 'dir'}}
                    <button type="button" class="btn btn-link btn-sm p-0 js-volume-open"
                            data-dir="{{vol.name}}" title="{{'open directory' | i}}">
                        <i class="bi bi-folder2-open" aria-hidden="true"></i>{{vol.name}}
                    </button>
                    {{else}}
                    {{vol.name}}
                    {{/if}}
                </td>
                <td>{{vol.type || '—'}}</td>
                <td>{{if vol.capacity}}{{vol.capacity | prettyByte}}{{else}}—{{/if}}</td>
                <td>{{if vol.allocation}}{{vol.allocation | prettyByte}}{{else}}—{{/if}}</td>
                <td class="text-nowrap" title="{{vol.modifiedAt}}">{{vol.modifiedText}}</td>
            </tr>
            {{/each}}`, {items, emptyText}));
        // Keep the box in sync when the body is repainted (refresh, tab
        // switch); the typed text is compared as-is, so the caret and the
        // operator's casing survive while they are typing.
        const box = $(this.id("#ds-volume-filter"));
        if (box.length && String(box.val() || "") !== this.volumeQuery) {
            box.val(this.volumeQuery);
        }
        this.renderVolumePath();
        this.volumeClear();
    }

    // volumeFilter re-paints the current listing with the new needle.
    volumeFilter(value) {
        this.volumeQuery = String(value || "");
        this.volumeNeedle = this.volumeQuery.trim().toLowerCase();
        this.renderVolumes();
    }

    // ---- directory navigation -------------------------------------------
    // Entering or leaving a directory starts a fresh listing: the filter is
    // cleared so a needle from the parent does not hide the child's contents.
    openVolumeDirectory(directory) {
        this.volumeDirectory = String(directory || "");
        this.volumeQuery = "";
        this.volumeNeedle = "";
        $(this.id("#ds-volume-filter")).val("");
        this.volumeClear();
        this.loadVolumes();
    }

    openVolumeParent() {
        if (this.volumeDirectory === "") {
            return;
        }
        const parts = this.volumeDirectory.split("/").filter(Boolean);
        parts.pop();
        this.openVolumeDirectory(parts.join("/"));
    }

    // renderVolumePath draws Root / sub / dir and keeps the Up button in sync.
    renderVolumePath() {
        const box = $(this.id("#ds-volume-path"));
        if (box.length === 0) {
            return;
        }
        box.empty();
        const root = $("<button type=\"button\" class=\"btn btn-link btn-sm p-0 js-volume-path\"></button>")
            .attr("data-dir", "")
            .text(I18N.i("root directory"));
        box.append(root);
        let prefix = "";
        for (const part of this.volumeDirectory.split("/").filter(Boolean)) {
            prefix = prefix ? `${prefix}/${part}` : part;
            box.append($("<span class=\"mx-1\">/</span>"));
            box.append($("<button type=\"button\" class=\"btn btn-link btn-sm p-0 js-volume-path\"></button>")
                .attr("data-dir", prefix)
                .text(part));
        }
        $(this.id("#ds-volume-up")).prop("disabled", this.volumeDirectory === "");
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
            this.api.deleteVolume(this.name, item.name, this.node, this.volumeDirectory, () => {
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
