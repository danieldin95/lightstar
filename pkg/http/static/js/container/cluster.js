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
    disabled: "st-inactive",
    unknown: "st-unknown",
};

// The Cluster page is the node registry and health view. Guest details live on
// the Guests page, so this page intentionally does not aggregate instances.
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
        this.updatedAt = "";
        this.nodesLoaded = false;
        this.editNodeName = "";
        this.removeNodeName = "";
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
        $(this.id("#edit-node-submit")).off("click").on("click", () => this.submitEditNode());
        $(this.id("#remove-node-submit")).off("click").on("click", () => this.submitRemoveNode());
        $(this.id("#node-body"))
            .off("click.polarstar", "[data-action]")
            .on("click.polarstar", "[data-action]", (e) => {
                e.preventDefault();
                this.onNodeAction($(e.currentTarget));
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

    destroy() {
        this.seq = 0;
    }

    refresh() {
        const seq = ++this.seq;
        this.nodesLoaded = false;
        this.updatedAt = "";
        $(this.id("#cluster-updated")).text("").removeAttr("title");
        $(this.id("#node-body")).html(
            `<tr><td colspan="7" class="text-center text-muted">${I18N.i("loading nodes")}</td></tr>`);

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
            this.renderTableError("#node-body", 7, I18N.i("failed to load cluster nodes"), err);
        });

        // Health only supplies the freshness timestamp; per-node state is
        // already in the nodes response.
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
                nodeId: node.nodeId ? String(node.nodeId) : "",
                disabled: node.disabled === true,
                labels: node.labels || {},
                labelsText: Object.entries(node.labels || {}).sort().map(([k, v]) => `${k}=${v}`).join("\n"),
                version: version.version ? String(version.version) : "",
                versionDetail: [version.commitShort, version.date].filter(Boolean).join(" · "),
                running: Number(stats.running) || 0,
                total: Number(stats.total) || 0,
                lastSeen: lastSeen || "—",
                lastSeenRaw: status.lastSeenAt ? String(status.lastSeenAt) : "",
            };
        });
    }

    renderNodes() {
        if (this.nodes.length === 0) {
            $(this.id("#node-body")).html(this.compile(`
                <tr><td colspan="7" class="text-center text-muted">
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
                <td class="res-code" title="{{v.nodeId}}">{{v.nodeId || '—'}}</td>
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
                <td class="text-nowrap">
                    <div class="table-row-actions">
                        <button type="button" class="btn btn-outline-dark btn-sm table-row-more"
                                aria-haspopup="true" aria-expanded="false"
                                title="{{'actions' | i}}" aria-label="{{'actions' | i}}">
                            <i class="bi bi-three-dots" aria-hidden="true"></i>
                        </button>
                        <div class="table-row-menu" hidden>
                            <button type="button" class="dropdown-item" data-action="edit">
                                <i class="bi bi-pencil" aria-hidden="true"></i>{{'edit' | i}}
                            </button>
                            <button type="button" class="dropdown-item" data-action="disable"
                                    {{if v.disabled}}disabled{{/if}}>
                                <i class="bi bi-pause-circle" aria-hidden="true"></i>{{'disable' | i}}
                            </button>
                            <button type="button" class="dropdown-item" data-action="enable"
                                    {{if !v.disabled}}disabled{{/if}}>
                                <i class="bi bi-play-circle" aria-hidden="true"></i>{{'enable' | i}}
                            </button>
                            <div class="dropdown-divider"></div>
                            <button type="button" class="dropdown-item text-danger" data-action="remove">
                                <i class="bi bi-trash" aria-hidden="true"></i>{{'remove' | i}}
                            </button>
                        </div>
                    </div>
                </td>
            </tr>
            {{/each}}`, {items: this.nodes}));
    }

    renderUpdated() {
        const el = $(this.id("#cluster-updated"));
        if (!this.updatedAt) {
            el.text("").removeAttr("title");
            return;
        }
        el.text(`${I18N.i("updated")} ${formatClock(this.updatedAt)}`)
            .attr("title", this.updatedAt);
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

    nodeByName(name) {
        return this.nodes.find((node) => node.name === name) || null;
    }

    onNodeAction(button) {
        const name = String(button.closest("tr").attr("data-name") || "");
        if (!name || button.prop("disabled") || button.hasClass("disabled")) {
            return;
        }
        switch (String(button.attr("data-action") || "")) {
        case "edit":
            this.openEditNode(name);
            break;
        case "remove":
            this.openRemoveNode(name);
            break;
        case "disable":
        case "enable":
            button.prop("disabled", true);
            this.runNodeAction(name, String(button.attr("data-action")));
            break;
        }
    }

    runNodeAction(name, action) {
        const request = action === "disable"
            ? (done, fail) => this.api.disableNode(name, done, fail)
            : (done, fail) => this.api.enableNode(name, done, fail);
        request(() => {
            Alert.success("tasks", I18N.i(action === "disable" ? "node disabled" : "node enabled"));
            document.dispatchEvent(new Event("polarstar:stats"));
            this.refresh();
        }, (err) => {
            Alert.danger("tasks", ClusterApi.reason(err));
            this.refresh();
        });
    }

    openEditNode(name) {
        const node = this.nodeByName(name);
        if (!node) {
            return;
        }
        this.editNodeName = name;
        $(this.id("#edit-node-error")).addClass("d-none").text("");
        $(this.id("#edit-node-url")).val(node.url || "");
        $(this.id("#edit-node-token")).val("");
        $(this.id("#edit-node-labels")).val(node.labelsText || "");
        $(this.id("#edit-node-submit")).prop("disabled", false);
        $(this.id("#edit-node-modal")).modal("show");
    }

    parseNodeLabels(value) {
        const labels = {};
        const lines = String(value || "").split(/\r?\n/);
        for (const line of lines) {
            const text = line.trim();
            if (!text) {
                continue;
            }
            const at = text.indexOf("=");
            if (at <= 0) {
                return {error: `invalid label line: ${text}`};
            }
            labels[text.slice(0, at).trim()] = text.slice(at + 1).trim();
        }
        return {labels};
    }

    submitEditNode() {
        const name = this.editNodeName;
        const url = String($(this.id("#edit-node-url")).val() || "").trim();
        const token = String($(this.id("#edit-node-token")).val() || "").trim();
        const parsed = this.parseNodeLabels($(this.id("#edit-node-labels")).val());
        const fail = (message) => {
            $(this.id("#edit-node-error")).text(message).removeClass("d-none");
            $(this.id("#edit-node-submit")).prop("disabled", false);
        };
        if (!url) {
            fail(I18N.i("node address"));
            return;
        }
        if (parsed.error) {
            fail(parsed.error);
            return;
        }
        const body = {url: url, labels: parsed.labels};
        if (token) {
            body.token = token;
        }
        $(this.id("#edit-node-submit")).prop("disabled", true);
        this.api.updateNode(name, body, () => {
            $(this.id("#edit-node-modal")).modal("hide");
            Alert.success("tasks", I18N.i("node updated"));
            document.dispatchEvent(new Event("polarstar:stats"));
            this.refresh();
        }, (err) => {
            fail(ClusterApi.reason(err));
        });
    }

    openRemoveNode(name) {
        const node = this.nodeByName(name);
        if (!node) {
            return;
        }
        this.removeNodeName = name;
        $(this.id("#remove-node-name")).text(name);
        $(this.id("#remove-node-submit")).prop("disabled", false);
        $(this.id("#remove-node-modal")).modal("show");
    }

    submitRemoveNode() {
        const name = this.removeNodeName;
        $(this.id("#remove-node-submit")).prop("disabled", true);
        this.api.deleteNode(name, () => {
            $(this.id("#remove-node-modal")).modal("hide");
            Alert.success("tasks", I18N.i("node removed"));
            document.dispatchEvent(new Event("polarstar:stats"));
            this.refresh();
        }, (err) => {
            Alert.danger("tasks", ClusterApi.reason(err));
            $(this.id("#remove-node-submit")).prop("disabled", false);
        });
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
                            <th>{{'node id' | i}}</th>
                            <th>{{'status' | i}}</th>
                            <th>{{'version' | i}}</th>
                            <th>{{'instances' | i}}</th>
                            <th>{{'last seen' | i}}</th>
                            <th>{{'actions' | i}}</th>
                        </tr>
                        </thead>
                        <tbody id="node-body">
                        <tr><td colspan="7" class="text-center text-muted">{{'loading nodes' | i}}</td></tr>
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
        <div id="edit-node-modal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true">
            <div class="modal-dialog" role="document">
                <div class="modal-content">
                    <div class="modal-header">
                        <h5 class="modal-title">{{'edit node' | i}}</h5>
                        <button type="button" class="close" data-dismiss="modal" aria-label="{{'close' | i}}">
                            <span aria-hidden="true">&times;</span>
                        </button>
                    </div>
                    <div class="modal-body">
                        <div id="edit-node-error" class="alert alert-danger d-none py-2" role="alert"></div>
                        <div class="form-group">
                            <label for="edit-node-url">{{'node address' | i}}</label>
                            <input id="edit-node-url" type="text" class="form-control" autocomplete="off"
                                   placeholder="https://10.0.0.11:10010">
                        </div>
                        <div class="form-group">
                            <label for="edit-node-token">{{'api token' | i}}</label>
                            <input id="edit-node-token" type="password" class="form-control"
                                   autocomplete="new-password" placeholder="lst_...">
                            <small class="form-text text-muted">{{'leave blank to keep token' | i}}</small>
                        </div>
                        <div class="form-group">
                            <label for="edit-node-labels">{{'labels' | i}}</label>
                            <textarea id="edit-node-labels" class="form-control" rows="3"
                                      placeholder="site=lab"></textarea>
                        </div>
                    </div>
                    <div class="modal-footer">
                        <button type="button" class="btn btn-outline-dark btn-sm" data-dismiss="modal">{{'cancel' | i}}</button>
                        <button id="edit-node-submit" type="button" class="btn btn-outline-info btn-sm">{{'save' | i}}</button>
                    </div>
                </div>
            </div>
        </div>
        <div id="remove-node-modal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true">
            <div class="modal-dialog modal-dialog-centered" role="document">
                <div class="modal-content">
                    <div class="modal-header">
                        <h5 class="modal-title text-danger">{{'confirm remove node' | i}}</h5>
                        <button type="button" class="close" data-dismiss="modal" aria-label="{{'close' | i}}">
                            <span aria-hidden="true">&times;</span>
                        </button>
                    </div>
                    <div class="modal-body">
                        <p class="text-center font-weight-normal">
                            {{'remove node' | i}} <span class="font-weight-bold" id="remove-node-name"></span>?
                        </p>
                        <p class="text-center text-muted small mb-0">{{'remove node warning' | i}}</p>
                    </div>
                    <div class="modal-footer">
                        <button type="button" class="btn btn-outline-dark btn-sm" data-dismiss="modal">{{'cancel' | i}}</button>
                        <button id="remove-node-submit" type="button" class="btn btn-danger btn-sm">{{'remove' | i}}</button>
                    </div>
                </div>
            </div>
        </div>
        </div>`);
    }
}
