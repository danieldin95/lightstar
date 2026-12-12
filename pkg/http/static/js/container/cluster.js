import {Container} from "./container.js";
import {Role} from "../lib/role.js";
import {Location} from "../lib/location.js";
import {I18N} from "../lib/i18n.js";
import {Alert} from "../lib/alert.js";
import {ClusterApi} from "../api/clusterapi.js";
import {formatClock, formatShortTime} from "../lib/time.js";

// Node states are coloured with the same semantic classes the instance tables
// use (see .st-* in main.css), so the cluster view matches the rest of the
// dashboard without adding new styles.
const NODE_STATE_CLASS = {
    ready: "st-running",
    degraded: "st-paused",
    unreachable: "st-crashed",
    legacy: "st-shutdown",
    unknown: "st-unknown",
};

export class Cluster extends Container {
    // {
    //    parent: "#container",
    // }
    constructor(props) {
        super(props);
        // Routes already redirect guests; guard directly too.
        if (!Role.isAdmin()) {
            Location.set("/");
            return;
        }
        this.current = "#index";
        this.api = new ClusterApi({silent: true});
        this.nodes = [];
        this.instances = [];
        this.errors = [];
        this.meta = {};
        this.updatedAt = "";
        this.stale = false;
        this.nodesLoaded = false;
        this.instancesLoaded = false;
        // Any in-flight refresh older than this sequence number is discarded.
        this.seq = 0;

        this.render();
        this.loading();
    }

    loading() {
        this.title(I18N.i("cluster"));

        $(this.id("#refresh")).off("click").on("click", () => this.refresh());
        $(this.id("#add-node")).off("click").on("click", () => this.openAddNode());
        $(this.id("#add-node-submit")).off("click").on("click", () => this.submitAddNode());
        $(this.id("#filter")).off("input").on("input", (e) => {
            this.filter($(e.currentTarget).val() || "");
        });

        this.refresh();
    }

    openAddNode() {
        $(this.id("#add-node-error")).addClass("d-none").text("");
        $(this.id("#add-node-name, #add-node-url, #add-node-token")).val("");
        $(this.id("#add-node-submit")).prop("disabled", false);
        $(this.id("#add-node-modal")).modal("show");
    }

    submitAddNode() {
        const name = String($(this.id("#add-node-name")).val() || "").trim();
        const url = String($(this.id("#add-node-url")).val() || "").trim();
        const token = String($(this.id("#add-node-token")).val() || "").trim();
        const fail = (message) => {
            $(this.id("#add-node-error")).text(message).removeClass("d-none");
            $(this.id("#add-node-submit")).prop("disabled", false);
        };
        if (!name) {
            fail(I18N.i("node name"));
            return;
        }
        if (!url) {
            fail(I18N.i("node address"));
            return;
        }
        if (!token) {
            fail(I18N.i("api token"));
            return;
        }
        $(this.id("#add-node-submit")).prop("disabled", true);
        this.api.addNode({name: name, url: url, token: token}, () => {
            $(this.id("#add-node-modal")).modal("hide");
            Alert.success("tasks", I18N.i("node created"));
            document.dispatchEvent(new Event("polarstar:stats"));
            this.refresh();
        }, (err) => {
            fail(ClusterApi.reason(err));
        });
    }

    // A node can be briefly unreachable while the page is open (probe,
    // restart, network). Retry aggregated reads on a timer so the instance
    // table fills in by itself instead of waiting for a manual refresh.
    scheduleRetry() {
        if (this.retryTimer) {
            return;
        }
        this.retryTimer = window.setTimeout(() => {
            this.retryTimer = null;
            this.refresh();
        }, 15000);
    }

    clearRetry() {
        if (this.retryTimer) {
            window.clearTimeout(this.retryTimer);
            this.retryTimer = null;
        }
    }

    destroy() {
        this.clearRetry();
        this.seq = 0;
    }

    refresh() {
        const seq = ++this.seq;
        this.clearRetry();
        this.nodesLoaded = false;
        this.instancesLoaded = false;
        this.updatedAt = "";
        this.stale = false;
        $(this.id("#cluster-banner")).addClass("d-none").empty();
        $(this.id("#cluster-updated")).text("").removeAttr("title");
        $(this.id("#node-body")).html(
            `<tr><td colspan="5" class="text-center text-muted">${I18N.i("loading nodes")}</td></tr>`);
        $(this.id("#instance-body")).html(
            `<tr><td colspan="6" class="text-center text-muted">${I18N.i("loading instances")}</td></tr>`);
        $(this.id("#instance-summary")).text("");

        this.api.nodes((resp) => {
            if (seq !== this.seq) {
                return;
            }
            this.nodes = this.normalizeNodes(resp);
            this.nodesLoaded = true;
            this.renderNodes();
            this.updateSummary();
        }, (err) => {
            if (seq !== this.seq) {
                return;
            }
            this.nodes = [];
            this.nodesLoaded = false;
            this.updateSummary();
            this.renderTableError("#node-body", 5, I18N.i("failed to load cluster nodes"), err);
        });

        this.api.instances((resp) => {
            if (seq !== this.seq) {
                return;
            }
            this.meta = (resp && resp.metadata) || {};
            this.errors = (resp && Array.isArray(resp.errors)) ? resp.errors : [];
            this.instances = this.normalizeInstances(resp);
            this.instancesLoaded = true;
            this.stale = this.meta.stale === true;
            if (!this.updatedAt && this.meta.generatedAt) {
                this.updatedAt = String(this.meta.generatedAt);
            }
            this.renderPartial();
            this.renderInstances();
            this.renderUpdated();
            this.updateInstanceSummary();
            // Keep the active name filter applied across refreshes.
            this.filter($(this.id("#filter")).val() || "");
            if (this.meta.partial === true) {
                this.scheduleRetry();
            }
        }, (err) => {
            if (seq !== this.seq) {
                return;
            }
            this.instances = [];
            this.errors = [];
            this.meta = {};
            this.instancesLoaded = false;
            $(this.id("#cluster-banner")).addClass("d-none").empty();
            this.renderTableError("#instance-body", 6, I18N.i("failed to load cluster instances"), err);
            this.renderUpdated();
            this.updateInstanceSummary();
            this.scheduleRetry();
        });

        // Health only supplies the freshness timestamp; a failure here is not
        // fatal because both tables have their own error states.
        this.api.health((resp) => {
            if (seq !== this.seq) {
                return;
            }
            if (resp && resp.generatedAt) {
                this.updatedAt = String(resp.generatedAt);
                this.renderUpdated();
            }
        }, () => {
        });
    }

    normalizeNodes(resp) {
        const items = (resp && Array.isArray(resp.items)) ? resp.items : [];
        return items.map((node) => {
            node = node || {};
            const status = node.status || {};
            const version = node.version || {};
            const stats = node.instances || {};
            const name = node.name ? String(node.name) : "";
            const url = node.url ? String(node.url) : "";
            const state = String(status.state || "unknown").toLowerCase();
            const key = `node state ${state}`;
            const label = I18N.i(key);
            const lastSeen = status.lastSeenAt ? formatShortTime(status.lastSeenAt) : "";
            return {
                name,
                url,
                local: name === "localhost" || url === "",
                state,
                stateClass: NODE_STATE_CLASS[state] || NODE_STATE_CLASS.unknown,
                // Keep unknown future states readable instead of showing the key.
                stateLabel: label === key ? state : label,
                stateMessage: status.message ? String(status.message) : "",
                version: version.version ? String(version.version) : "",
                versionDetail: [version.commitShort, version.date].filter(Boolean).join(" · "),
                running: Number(stats.running) || 0,
                total: Number(stats.total) || 0,
                lastSeen: lastSeen || "—",
                lastSeenRaw: status.lastSeenAt ? String(status.lastSeenAt) : "",
            };
        });
    }

    normalizeInstances(resp) {
        const items = (resp && Array.isArray(resp.items)) ? resp.items : [];
        return items.map((item) => {
            item = item || {};
            const node = item.node ? String(item.node) : "";
            const name = item.name ? String(item.name) : "";
            const state = item.state ? String(item.state).toLowerCase() : "unknown";
            return {
                node,
                name,
                local: node === "localhost",
                state,
                maxCpu: Number(item.maxCpu) || 0,
                maxMem: Number(item.maxMem) || 0,
                owner: item.owner ? String(item.owner) : "—",
                search: name.toLowerCase(),
            };
        });
    }

    renderNodes() {
        if (this.nodes.length === 0) {
            $(this.id("#node-body")).html(this.compile(`
                <tr><td colspan="5" class="text-center text-muted">
                    <i class="bi bi-hdd-rack" aria-hidden="true"></i>
                    {{'no cluster nodes' | i}}
                </td></tr>`));
            return;
        }
        $(this.id("#node-body")).html(this.compile(`
            {{each items v}}
            <tr class="js-node-row" data-name="{{v.name}}">
                <td class="cell-node-name">
                    <span class="node-name">{{v.name}}</span>
                    {{if v.local}}<span class="node-role-badge is-local">{{'local' | i}}</span>{{/if}}
                    {{if v.url}}<span class="node-url" title="{{v.url}}">{{v.url}}</span>{{/if}}
                </td>
                <td>
                    <span class="{{v.stateClass}}" data-state="{{v.state}}" title="{{v.stateMessage}}">{{v.stateLabel}}</span>
                </td>
                <td>
                    <span title="{{v.versionDetail}}">{{v.version || '—'}}</span>
                </td>
                <td class="cell-num">
                    <span title="{{v.running}} {{'running' | i}} / {{v.total}} {{'total' | i}}">
                        <b>{{v.running}}</b>/{{v.total}}
                    </span>
                </td>
                <td>
                    <span title="{{v.lastSeenRaw}}">{{v.lastSeen}}</span>
                </td>
            </tr>
            {{/each}}`, {items: this.nodes}));
    }

    renderInstances() {
        $(this.id("#instance-body")).html(this.compile(`
            {{if (items.length === 0)}}
            <tr id="instance-empty"><td colspan="6" class="text-center text-muted">
                <i class="bi bi-window" aria-hidden="true"></i>
                {{'no cluster instances' | i}}
            </td></tr>
            {{/if}}
            {{each items v}}
            <tr class="js-instance-row" data-search="{{v.search}}" data-node="{{v.node}}" data-state="{{v.state}}">
                <td class="cell-node-name">
                    <span class="node-name">{{v.node}}</span>
                    {{if v.local}}<span class="node-role-badge is-local">{{'local' | i}}</span>{{/if}}
                </td>
                <td>{{v.name}}</td>
                <td><span class="st-{{v.state}}">{{v.state}}</span></td>
                <td class="cell-num">{{v.maxCpu}}</td>
                <td>{{if v.maxMem}}{{v.maxMem | prettyKiB}}{{else}}—{{/if}}</td>
                <td>{{v.owner}}</td>
            </tr>
            {{/each}}
            <tr id="instance-filter-empty" class="d-none">
                <td colspan="6" class="text-center text-muted">{{'no matching entries' | i}}</td>
            </tr>`, {items: this.instances}));
    }

    renderPartial() {
        const banner = $(this.id("#cluster-banner"));
        if (this.meta.partial !== true && this.errors.length === 0) {
            banner.addClass("d-none").empty();
            return;
        }
        const errors = this.errors.map((item) => {
            item = item || {};
            return {
                node: item.node ? String(item.node) : "",
                code: item.code ? String(item.code) : "",
                message: item.message ? String(item.message) : "",
            };
        });
        banner.removeClass("d-none").html(this.compile(`
            <div class="alert alert-warning" role="status">
                <div>
                    <i class="bi bi-exclamation-triangle" aria-hidden="true"></i>
                    <b>{{'partial cluster' | i}}</b>
                    <span>{{'partial cluster hint' | i}}</span>
                </div>
                <div class="mt-1">
                    {{each items v}}
                    <span class="badge badge-warning m-1" title="{{v.message}}">{{v.node}} · {{v.code}}</span>
                    {{/each}}
                </div>
            </div>`, {items: errors}));
    }

    renderUpdated() {
        const el = $(this.id("#cluster-updated"));
        if (!this.updatedAt) {
            el.text("").removeAttr("title");
            return;
        }
        let text = `${I18N.i("updated")} ${formatClock(this.updatedAt)}`;
        if (this.stale) {
            text += ` · ${I18N.i("stale cluster data")}`;
        }
        el.text(text).attr("title", this.updatedAt);
    }

    updateSummary() {
        const el = $(this.id("#cluster-summary"));
        if (!this.nodesLoaded) {
            el.text("—");
            return;
        }
        let running = 0;
        let total = 0;
        for (const node of this.nodes) {
            running += node.running;
            total += node.total;
        }
        el.text(I18N.i("cluster summary")
            .replace("{nodes}", String(this.nodes.length))
            .replace("{running}", String(running))
            .replace("{total}", String(total)));
    }

    updateInstanceSummary() {
        const el = $(this.id("#instance-summary"));
        if (!this.instancesLoaded) {
            el.text("");
            return;
        }
        el.text(I18N.i("instances count").replace("{count}", String(this.instances.length)));
    }

    filter(value) {
        const needle = String(value || "").trim().toLowerCase();
        let visible = 0;
        $(this.id("#instance-body")).find("tr.js-instance-row").each((i, el) => {
            const hay = String($(el).attr("data-search") || "").toLowerCase();
            const show = !needle || hay.indexOf(needle) >= 0;
            $(el).toggleClass("d-none", !show);
            if (show) {
                visible++;
            }
        });
        $(this.id("#instance-empty")).toggleClass("d-none", !!needle);
        $(this.id("#instance-filter-empty")).toggleClass("d-none", !(needle && visible === 0));
    }

    renderTableError(target, cols, label, err) {
        err = err || {};
        const detail = ClusterApi.reason(err);
        // Stale sessions fail every request at once; Alert fires one toast.
        if (Alert.isAuthFailure(`${(err && err.status) || ""} ${(err && err.statusText) || ""} ${detail}`)) {
            Alert.danger("tasks", detail);
        }
        const cell = $("<td>").attr("colspan", cols).addClass("text-center");
        cell.append(
            $("<span>").addClass("text-danger")
                .append($("<i>").addClass("bi bi-exclamation-triangle").attr("aria-hidden", "true"))
                .append(document.createTextNode(` ${label}`))
        );
        if (detail) {
            cell.append($("<code>").text(detail));
        }
        $(this.id(target)).empty().append($("<tr>").append(cell));
    }

    template(v) {
        return this.compile(`
        <div id="index" class="cluster-page">
        <div id="cluster-nodes" class="card shadow">
            <div class="card-header">
                <button class="btn btn-link btn-block btn-sm page-head" type="button">
                    <span class="page-mark tone-violet"><i class="bi bi-hdd-rack" aria-hidden="true"></i></span>
                    <span class="page-head-text">
                        <span class="page-head-title">{{'cluster' | i}}</span>
                        <span class="page-head-desc">{{'cluster description' | i}}</span>
                    </span>
                </button>
            </div>
            <div class="card-body">
                <div id="cluster-banner" class="d-none"></div>
                <div class="row card-body-hdl">
                    <div class="col-auto mr-auto">
                        <span id="cluster-summary" class="text-muted">—</span>
                    </div>
                    <div class="col-auto list-toolbar-right">
                        <span id="cluster-updated" class="text-muted mr-2"></span>
                        <button id="add-node" type="button" class="btn btn-outline-info btn-sm mr-2">
                            <i class="bi bi-plus-lg" aria-hidden="true"></i>{{'add' | i}} {{'node' | i}}
                        </button>
                        <button id="refresh" type="button" class="btn btn-outline-dark btn-sm">
                            <i class="bi bi-arrow-clockwise" aria-hidden="true"></i>{{'refresh' | i}}
                        </button>
                    </div>
                </div>
                <div class="card-body-tbl">
                    <table class="table table-striped">
                        <thead>
                        <tr>
                            <th>{{'node name' | i}}</th>
                            <th>{{'status' | i}}</th>
                            <th>{{'version' | i}}</th>
                            <th>{{'instances' | i}}</th>
                            <th>{{'last seen' | i}}</th>
                        </tr>
                        </thead>
                        <tbody id="node-body">
                        <tr><td colspan="5" class="text-center text-muted">{{'loading nodes' | i}}</td></tr>
                        </tbody>
                    </table>
                </div>
            </div>
        </div>
        <div id="cluster-instances" class="card shadow">
            <div class="card-header">
                <button class="btn btn-link btn-block btn-sm page-head" type="button">
                    <span class="page-mark tone-sky"><i class="bi bi-window" aria-hidden="true"></i></span>
                    <span class="page-head-text">
                        <span class="page-head-title">{{'cluster instances' | i}}</span>
                        <span class="page-head-desc">{{'cluster instances description' | i}}</span>
                    </span>
                </button>
            </div>
            <div class="card-body">
                <div class="row card-body-hdl">
                    <div class="col-auto mr-auto">
                        <span id="instance-summary" class="text-muted"></span>
                    </div>
                    <div class="col-auto list-toolbar-right">
                        <div class="list-filter">
                            <i class="bi bi-search" aria-hidden="true"></i>
                            <input id="filter" type="search" class="form-control form-control-sm"
                                   autocomplete="off" placeholder="{{'filter cluster instances' | i}}"
                                   aria-label="{{'filter cluster instances' | i}}">
                        </div>
                    </div>
                </div>
                <div class="card-body-tbl">
                    <table class="table table-striped">
                        <thead>
                        <tr>
                            <th>{{'node' | i}}</th>
                            <th>{{'name' | i}}</th>
                            <th>{{'state' | i}}</th>
                            <th>{{'processor' | i}}</th>
                            <th>{{'memory' | i}}</th>
                            <th>{{'owner' | i}}</th>
                        </tr>
                        </thead>
                        <tbody id="instance-body">
                        <tr><td colspan="6" class="text-center text-muted">{{'loading instances' | i}}</td></tr>
                        </tbody>
                    </table>
                </div>
            </div>
        </div>
        <div id="add-node-modal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true">
            <div class="modal-dialog" role="document">
                <div class="modal-content">
                    <div class="modal-header">
                        <h5 class="modal-title">{{'add' | i}} {{'node' | i}}</h5>
                        <button type="button" class="close" data-dismiss="modal" aria-label="{{'close' | i}}">
                            <span aria-hidden="true">&times;</span>
                        </button>
                    </div>
                    <div class="modal-body">
                        <div id="add-node-error" class="alert alert-danger d-none py-2" role="alert"></div>
                        <div class="form-group">
                            <label for="add-node-name">{{'node name' | i}}</label>
                            <input id="add-node-name" type="text" class="form-control" autocomplete="off"
                                   placeholder="node-a">
                        </div>
                        <div class="form-group">
                            <label for="add-node-url">{{'node address' | i}}</label>
                            <input id="add-node-url" type="text" class="form-control" autocomplete="off"
                                   placeholder="https://10.0.0.11:10010">
                            <small class="form-text text-muted">{{'node address' | i}}</small>
                        </div>
                        <div class="form-group">
                            <label for="add-node-token">{{'api token' | i}}</label>
                            <input id="add-node-token" type="password" class="form-control"
                                   autocomplete="new-password" placeholder="lst_...">
                        </div>
                    </div>
                    <div class="modal-footer">
                        <button type="button" class="btn btn-outline-dark btn-sm" data-dismiss="modal">{{'cancel' | i}}</button>
                        <button id="add-node-submit" type="button" class="btn btn-outline-info btn-sm">{{'add' | i}}</button>
                    </div>
                </div>
            </div>
        </div>
        </div>`);
    }
}
