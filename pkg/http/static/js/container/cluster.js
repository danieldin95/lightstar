import {Container} from "./container.js";
import {Permission} from "../lib/permission.js";
import {I18N} from "../lib/i18n.js";
import {Alert} from "../lib/alert.js";
import {ClusterApi} from "../api/clusterapi.js";
import {formatClock, formatShortTime} from "../lib/time.js";

// Node states are coloured with the same semantic classes the instance tables
// use (see .st-* in main.css), so the cluster view matches the rest of the
// dashboard without adding new styles. The lifecycle states reuse the existing
// paused/crashed classes because they share the same "writes are blocked"
// meaning.
const NODE_STATE_CLASS = {
    ready: "st-running",
    degraded: "st-paused",
    unreachable: "st-crashed",
    legacy: "st-shutdown",
    disabled: "st-inactive",
    draining: "st-paused",
    maintenance: "st-blocked",
    quarantined: "st-crashed",
    unknown: "st-unknown",
};

export function nodeStateClass(state) {
    return NODE_STATE_CLASS[state] || NODE_STATE_CLASS.unknown;
}

// Manager-side lifecycle actions confirm before they run; power-style actions
// (disable/enable) keep their one-click behaviour.
const NODE_LIFECYCLE_ACTIONS = {
    drain: "drain node",
    undrain: "undrain node",
    "maintenance-enter": "enter maintenance",
    "maintenance-exit": "exit maintenance",
    quarantine: "quarantine node",
    release: "release node",
};

// Success toast per manager action; the lifecycle words stay in the i18n files.
const NODE_ACTION_DONE = {
    drain: "node drained",
    undrain: "node undrained",
    "maintenance-enter": "node maintenance entered",
    "maintenance-exit": "node maintenance exited",
    quarantine: "node quarantined",
    release: "node released",
    disable: "node disabled",
    enable: "node enabled",
};

function formatPercent(value) {
    if (value == null || String(value).trim() === "") {
        return "—";
    }
    const pct = Number(value);
    return Number.isFinite(pct) ? `${pct.toFixed(2)}%` : "—";
}

export function normalizeNode(node) {
            node = node || {};
            const status = node.status || {};
            const version = node.version || {};
            const stats = node.instances || {};
            const name = node.name ? String(node.name) : "";
            const url = node.url ? String(node.url) : "";
            const local = name === "localhost" || url === "";
            const legacy = node.legacy === true || node.authType === "legacy_basic";
            const authType = legacy ? "legacy_basic" : "service_token";
            // The manager may keep the probe state in status.state and carry
            // the lifecycle flags separately; the lifecycle flag wins.
            let state = String(status.state || "unknown").toLowerCase();
            if (status.quarantined === true) {
                state = "quarantined";
            } else if (status.maintenance === true) {
                state = "maintenance";
            } else if (status.drain === true) {
                state = "draining";
            }
            const key = `node state ${state}`;
            const label = I18N.i(key);
            const lastSeen = status.lastSeenAt ? formatShortTime(status.lastSeenAt) : "";
            return {
                name,
                url,
                local,
                owner: node.owner ? String(node.owner) : "",
                public: node.public === true,
                capabilities: Array.isArray(node.capabilities) ? node.capabilities.map(String) : [],
                state,
                stateClass: nodeStateClass(state),
                // Keep unknown future states readable instead of showing the key.
                stateLabel: label === key ? state : label,
                stateMessage: status.message ? String(status.message) : "",
                nodeId: node.nodeId ? String(node.nodeId) : "",
                disabled: node.disabled === true,
                legacy,
                authType,
                authLabel: local ? "—" : (legacy ? I18N.i("auth legacy basic") : I18N.i("auth service token")),
                insecure: node.insecure === true,
                // legacy Basic user name is readable; the password never is.
                username: node.username ? String(node.username) : "",
                drain: status.drain === true,
                maintenance: status.maintenance === true,
                quarantined: status.quarantined === true,
                role: node.role ? String(node.role) : "",
                tenant: node.tenant ? String(node.tenant) : "",
                labels: node.labels || {},
                labelsText: Object.entries(node.labels || {}).sort().map(([k, v]) => `${k}=${v}`).join("\n"),
                version: version.version ? String(version.version) : "",
                versionDetail: [version.commitShort, version.date].filter(Boolean).join(" · "),
                running: Number(stats.running) || 0,
                total: Number(stats.total) || 0,
                lastSeen: lastSeen || "—",
                lastSeenRaw: status.lastSeenAt ? String(status.lastSeenAt) : "",
                detailHref: name ? `#/cluster/${encodeURIComponent(name)}` : "",
            };
}

// The Cluster page is the node registry and health view. Guest details live on
// the Guests page, so this page intentionally does not aggregate instances.
export class Cluster extends Container {
    // {
    //    parent: "#container",
    // }
    constructor(props) {
        super(props);
        // Guests and cluster:r tokens browse the node registry read-only: the
        // server allows their GET/HEAD requests, so the page renders the same
        // data without any write entry (add, edit, token, lifecycle, remove).
        this.writer = Permission.canWriteCluster();
        this.alive = true;
        this.current = "#index";
        this.api = new ClusterApi({silent: true});
        this.nodes = [];
        // Architecture and capacity come from each node's facts after the
        // registry renders so a slow or legacy node never blocks the table.
        this.facts = new Map();
        this.updatedAt = "";
        this.nodesLoaded = false;
        this.nodeFilter = "";
        this.detailNode = "";
        this.editNodeName = "";
        this.removeNodeName = "";
        // Batch selection by node name; only a writer renders the column.
        this.selection = new Set();
        this.batchBusy = false;
        this.removeNodes = [];
        this.confirmNodeName = "";
        this.confirmNodes = [];
        // Any in-flight refresh older than this sequence number is discarded.
        this.seq = 0;

        this.render();
        this.loading();
    }

    // The actions column only exists for a cluster writer; a read-only shell
    // renders the same registry without the per-node action menu.
    columnCount() {
        // select + node/labels/auth/id/state/version/instances/capacity/last seen + actions
        return this.writer ? 11 : 9;
    }

    loading() {
        this.title(I18N.i("cluster"));

        $(this.id("#refresh")).off("click").on("click", () => this.refresh());
        $(this.id("#add-node")).off("click").on("click", () => this.openAddNode());
        $(this.id("#add-node-submit")).off("click").on("click", () => this.submitAddNode());
        $(this.id("#edit-node-submit")).off("click").on("click", () => this.submitEditNode());
        $(this.id("#remove-node-submit")).off("click").on("click", () => this.submitRemoveNode());
        $(this.id("#node-confirm-submit")).off("click").on("click", () => this.submitNodeConfirm());
        $(this.id("#add-node-auth")).off("change").on("change", () => this.toggleAuthFields("add"));
        $(this.id("#edit-node-auth")).off("change").on("change", () => this.toggleAuthFields("edit"));
        $(this.id("#node-body"))
            .off("click.polarstar", "[data-action]")
            .on("click.polarstar", "[data-action]", (e) => {
                e.preventDefault();
                this.onNodeAction($(e.currentTarget));
            })
            .off("click.polarstar", ".js-node-detail")
            .on("click.polarstar", ".js-node-detail", (e) => {
                // Node names link to the dedicated detail page (like
                // environments/guests/datastores); keep the dialog methods for
                // compatibility with any existing openNodeDetail() callers.
                if ($(e.currentTarget).is("a")) {
                    return;
                }
                e.preventDefault();
                this.openNodeDetail(String($(e.currentTarget).closest("tr").attr("data-name") || ""));
            });
        $(this.id("#node-filter")).off("input.polarstar").on("input.polarstar", (e) => {
            this.nodeFilter = String($(e.currentTarget).val() || "");
            this.clearSelection();
            this.renderNodes();
        });
        $(this.id("#node-detail-refresh")).off("click.polarstar").on("click.polarstar", () => this.refreshNodeDetail());
        $(this.id("#node-detail-modal")).off("hidden.bs.modal.polarstar").on("hidden.bs.modal.polarstar", () => {
            this.detailNode = "";
        });
        // Selection and the batch bar are delegated from the stable card: the
        // table head and body are replaced on every refresh.
        $(this.id("#cluster-nodes"))
            .off("change.polarstar", "#node-select-all")
            .on("change.polarstar", "#node-select-all", (e) => {
                this.selectPage($(e.currentTarget).prop("checked"));
            })
            .off("change.polarstar", ".js-select")
            .on("change.polarstar", ".js-select", (e) => {
                this.toggleSelect($(e.currentTarget));
            })
            .off("click.polarstar", "#node-batch-buttons [data-batch-action]")
            .on("click.polarstar", "#node-batch-buttons [data-batch-action]", (e) => {
                e.preventDefault();
                this.startBatch(String($(e.currentTarget).attr("data-batch-action") || ""));
            })
            .off("click.polarstar", "#node-batch-clear")
            .on("click.polarstar", "#node-batch-clear", (e) => {
                e.preventDefault();
                this.clearSelection();
            });

        this.refresh();
    }

    // Service-token nodes show the token field; legacy Basic nodes show the
    // username/password pair instead. The same helper drives both modals.
    toggleAuthFields(prefix) {
        const legacy = String($(this.id(`#${prefix}-node-auth`)).val() || "") === "legacy_basic";
        $(this.id(`#${prefix}-node-token-group`)).toggleClass("d-none", legacy);
        $(this.id(`#${prefix}-node-username-group`)).toggleClass("d-none", !legacy);
        $(this.id(`#${prefix}-node-password-group`)).toggleClass("d-none", !legacy);
    }

    openAddNode() {
        $(this.id("#add-node-error")).addClass("d-none").text("");
        $(this.id("#add-node-name, #add-node-url, #add-node-token, #add-node-username, #add-node-password, #add-node-labels"))
            .val("");
        $(this.id("#add-node-auth")).val("service_token");
        $(this.id("#add-node-insecure")).prop("checked", false);
        $(this.id("#add-node-submit")).prop("disabled", false);
        this.toggleAuthFields("add");
        $(this.id("#add-node-modal")).modal("show");
    }

    submitAddNode() {
        const name = String($(this.id("#add-node-name")).val() || "").trim();
        const url = String($(this.id("#add-node-url")).val() || "").trim();
        const authType = String($(this.id("#add-node-auth")).val() || "service_token");
        const token = String($(this.id("#add-node-token")).val() || "").trim();
        const username = String($(this.id("#add-node-username")).val() || "").trim();
        const password = String($(this.id("#add-node-password")).val() || "");
        const insecure = $(this.id("#add-node-insecure")).prop("checked") === true;
        const parsed = this.parseNodeLabels($(this.id("#add-node-labels")).val());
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
        if (parsed.error) {
            fail(parsed.error);
            return;
        }
        const body = {name: name, url: url, authType: authType};
        if (authType === "legacy_basic") {
            if (!username || !password) {
                fail(I18N.i("legacy credentials required"));
                return;
            }
            body.username = username;
            body.password = password;
        } else {
            if (!token) {
                fail(I18N.i("api token"));
                return;
            }
            body.token = token;
        }
        if (insecure) {
            body.insecure = true;
        }
        if (Object.keys(parsed.labels).length > 0) {
            body.labels = parsed.labels;
        }
        $(this.id("#add-node-submit")).prop("disabled", true);
        this.api.addNode(body, () => {
            $(this.id("#add-node-modal")).modal("hide");
            Alert.success("tasks", I18N.i("node created"));
            document.dispatchEvent(new Event("polarstar:stats"));
            this.refresh();
        }, (err) => {
            fail(ClusterApi.reason(err));
        });
    }

    destroy() {
        this.alive = false;
        this.seq = 0;
    }

    refresh() {
        const seq = ++this.seq;
        this.facts.clear();
        this.nodesLoaded = false;
        this.clearSelection();
        this.updatedAt = "";
        $(this.id("#cluster-updated")).text("").removeAttr("title");
        $(this.id("#node-body")).html(
            `<tr><td colspan="${this.columnCount()}" class="text-center text-muted">${I18N.i("loading nodes")}</td></tr>`);

        this.api.nodes((resp) => {
            if (seq !== this.seq) {
                return;
            }
            this.nodes = this.normalizeNodes(resp);
            this.nodesLoaded = true;
            this.renderNodes();
            this.updateSummary();
            this.loadNodeFacts(seq);
        }, (err) => {
            if (seq !== this.seq) {
                return;
            }
            this.nodes = [];
            this.nodesLoaded = false;
            this.updateSummary();
            this.renderTableError("#node-body", this.columnCount(), I18N.i("failed to load cluster nodes"), err);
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
        return items.map(normalizeNode);
    }

    // Facts are per node; fetch them after the registry is visible so a slow
    // or legacy node never delays the table. A failed facts read leaves the
    // capacity cells as a dash.
    loadNodeFacts(seq) {
        const pending = this.nodes.map((node) => new Promise((resolve) => {
            this.api.nodeFacts(node.name, (resp) => {
                if (seq === this.seq) {
                    this.facts.set(node.name, resp || {});
                }
                resolve();
            }, () => resolve());
        }));
        Promise.all(pending).then(() => {
            if (seq === this.seq) {
                this.renderNodes();
            }
        });
    }

    formatGiB(value) {
        const number = Number(value) || 0;
        return number >= 100 ? String(Math.round(number)) : String(+number.toFixed(1));
    }

    nodeFactsView(name) {
        const facts = this.facts.get(name) || {};
        const cpu = facts.cpu || {};
        const cores = Number(cpu.cores) || Number(cpu.threads) || 0;
        const allocCpu = Number(facts.instances && facts.instances.allocCpu) || 0;
        const memTotal = (Number(facts.memory && facts.memory.totalMiB) || 0) / 1024;
        const allocMem = (Number(facts.instances && facts.instances.allocMemMiB) || 0) / 1024;
        let diskTotal = 0;
        let diskFree = 0;
        for (const store of Array.isArray(facts.storage) ? facts.storage : []) {
            diskTotal += Number(store && store.totalGiB) || 0;
            diskFree += Number(store && store.freeGiB) || 0;
        }
        return {
            arch: cpu.arch || "",
            capacityCpu: cores ? `${allocCpu} / ${cores}` : "—",
            capacityMem: memTotal ? `${this.formatGiB(allocMem)} / ${this.formatGiB(memTotal)} GiB` : "—",
            capacityDisk: diskTotal ? `${this.formatGiB(diskTotal - diskFree)} / ${this.formatGiB(diskTotal)} GiB` : "—",
        };
    }

    // ---- node selection and batch actions --------------------------------
    selectedNodes() {
        return this.nodes.filter((node) => this.selection.has(node.name));
    }

    batchDefinitions() {
        return [
            {
                action: "enable", label: "enable", icon: "bi-play-circle",
                filter: (node) => node.disabled,
            },
            {
                action: "disable", label: "disable", icon: "bi-pause-circle",
                filter: (node) => !node.disabled,
            },
            {
                action: "undrain", label: "undrain node", icon: "bi-box-arrow-up",
                filter: (node) => node.drain,
            },
            {
                action: "drain", label: "drain node", icon: "bi-box-arrow-down",
                filter: (node) => !node.drain && !node.maintenance && !node.quarantined && !node.disabled,
            },
            {
                action: "maintenance-enter", label: "enter maintenance", icon: "bi-tools",
                filter: (node) => !node.maintenance,
            },
            {
                action: "maintenance-exit", label: "exit maintenance", icon: "bi-check2-circle",
                filter: (node) => node.maintenance,
            },
            {
                action: "quarantine", label: "quarantine", icon: "bi-shield-exclamation",
                filter: (node) => !node.quarantined,
            },
            {
                action: "release", label: "release", icon: "bi-shield-check",
                filter: (node) => node.quarantined,
            },
            {
                action: "remove", label: "remove node", icon: "bi-trash", danger: true,
                filter: () => true,
            },
        ];
    }

    batchDefinition(action) {
        return this.batchDefinitions().find((def) => def.action === action) || null;
    }

    batchButtonsHTML() {
        return this.batchDefinitions().map((def) => {
            const tone = def.danger ? "btn-outline-danger" : "btn-outline-dark";
            return `<button type="button" class="btn ${tone} btn-sm" data-batch-action="${def.action}" disabled>
                        <i class="bi ${def.icon}" aria-hidden="true"></i>${I18N.i(def.label)}
                    </button>`;
        }).join("");
    }

    toggleSelect(input) {
        const name = String(input.attr("data-name") || "");
        if (!name) {
            return;
        }
        if (input.prop("checked")) {
            this.selection.add(name);
        } else {
            this.selection.delete(name);
        }
        this.updateBatchBar();
    }

    selectPage(checked) {
        $(this.id("#node-body")).find(".js-select").each((_, element) => {
            const input = $(element);
            const name = String(input.attr("data-name") || "");
            if (!name) {
                return;
            }
            input.prop("checked", !!checked);
            if (checked) {
                this.selection.add(name);
            } else {
                this.selection.delete(name);
            }
        });
        this.updateBatchBar();
    }

    clearSelection() {
        this.selection.clear();
        $(this.id("#node-select-all")).prop({checked: false, indeterminate: false});
        $(this.id("#node-body")).find(".js-select").prop("checked", false);
        this.updateBatchBar();
    }

    eligibleBatchNodes(def) {
        const nodes = this.selectedNodes();
        if (!def || typeof def.filter !== "function") {
            return {nodes, skipped: 0};
        }
        const eligible = nodes.filter((node) => def.filter(node));
        return {nodes: eligible, skipped: nodes.length - eligible.length};
    }

    updateBatchBar() {
        const box = $(this.id("#node-batch-bar"));
        if (box.length === 0) {
            return;
        }
        const count = this.selection.size;
        box.toggleClass("d-none", count === 0);
        $(this.id("#node-batch-count")).text(
            I18N.i("selected count").replace("{count}", String(count)));
        $(this.id("#node-batch-buttons")).find("[data-batch-action]").each((_, element) => {
            const button = $(element);
            const def = this.batchDefinition(String(button.attr("data-batch-action") || ""));
            const eligible = this.eligibleBatchNodes(def).nodes.length;
            button.prop("disabled", this.batchBusy || count === 0 || eligible === 0);
        });
        const boxes = $(this.id("#node-body")).find(".js-select");
        const checked = boxes.filter(":checked");
        const all = $(this.id("#node-select-all"));
        if (all.length > 0) {
            all.prop({
                checked: boxes.length > 0 && checked.length === boxes.length,
                indeterminate: checked.length > 0 && checked.length < boxes.length,
            });
        }
    }

    batchName(nodes) {
        const names = nodes.map((node) => node.name);
        const shown = names.slice(0, 3).join(", ");
        return `${names.length} × ${shown}${names.length > 3 ? ` +${names.length - 3}` : ""}`;
    }

    startBatch(action) {
        const def = this.batchDefinition(action);
        if (!def || this.batchBusy || this.selection.size === 0) {
            return;
        }
        const {nodes, skipped} = this.eligibleBatchNodes(def);
        if (nodes.length === 0) {
            Alert.warn("tasks", I18N.i("no eligible rows selected"));
            return;
        }
        if (action === "remove") {
            this.openRemoveBatch(nodes);
            return;
        }
        if (NODE_LIFECYCLE_ACTIONS[action]) {
            this.openNodeBatchConfirm(nodes, action);
            return;
        }
        this.runNodeBatch(nodes, (node) => this.nodeActionRequest(node.name, action), skipped);
    }

    // A batch asks once, then runs sequentially; a partial failure keeps the
    // successful operations and reports the counts with the first error.
    runNodeBatch(nodes, requestFor, skipped) {
        this.batchBusy = true;
        this.updateBatchBar();
        let ok = 0;
        let failed = 0;
        let firstError = "";
        const next = (index) => {
            if (!this.alive) {
                return;
            }
            if (index >= nodes.length) {
                this.batchBusy = false;
                let message = I18N.i("batch result")
                    .replace("{ok}", String(ok))
                    .replace("{failed}", String(failed));
                if (skipped > 0) {
                    message += ` · ${I18N.i("batch skipped").replace("{count}", String(skipped))}`;
                }
                if (failed === 0) {
                    Alert.success("tasks", message);
                } else {
                    Alert.warn("tasks", `${message}${firstError ? `: ${firstError}` : ""}`);
                }
                if (ok > 0) {
                    document.dispatchEvent(new Event("polarstar:stats"));
                }
                this.clearSelection();
                this.refresh();
                return;
            }
            const request = requestFor(nodes[index]);
            if (typeof request !== "function") {
                failed += 1;
                next(index + 1);
                return;
            }
            request(() => {
                ok += 1;
                next(index + 1);
            }, (err) => {
                failed += 1;
                if (!firstError) {
                    firstError = ClusterApi.reason(err || {});
                }
                next(index + 1);
            });
        };
        next(0);
    }

    // Node search matches node names, ownership/placement metadata and every
    // label as key=value; whitespace-separated terms are ANDed so a label
    // query such as "site=lab gpu=a100" narrows the table.
    nodeFilterTerms() {
        return String(this.nodeFilter || "").trim().toLowerCase().split(/\s+/).filter(Boolean);
    }

    nodeMatchesFilter(node, terms) {
        if (terms.length === 0) {
            return true;
        }
        const labels = Object.entries(node.labels || {}).map(([key, value]) => `${key}=${value}`).join(" ");
        const haystack = [node.name, node.owner, node.role, node.tenant, node.url, node.nodeId,
            node.stateLabel, node.authLabel, node.version, node.arch, labels]
            .filter(Boolean).join(" ").toLowerCase();
        return terms.every((term) => haystack.indexOf(term) >= 0);
    }

    renderNodes() {
        const terms = this.nodeFilterTerms();
        const visible = this.nodes.filter((node) => this.nodeMatchesFilter(node, terms));
        if (this.nodes.length === 0) {
            $(this.id("#node-body")).html(this.compile(`
                <tr><td colspan="${this.columnCount()}" class="text-center text-muted">
                    <i class="bi bi-hdd-rack" aria-hidden="true"></i>
                    {{'no cluster nodes' | i}}
                </td></tr>`));
            return;
        }
        if (visible.length === 0) {
            $(this.id("#node-body")).html(this.compile(`
                <tr id="node-filter-empty"><td colspan="${this.columnCount()}" class="text-center text-muted">
                    {{'no matching entries' | i}}
                </td></tr>`));
            this.updateBatchBar();
            return;
        }
        const items = visible.map((node) => Object.assign({}, node, this.nodeFactsView(node.name)));
        $(this.id("#node-body")).html(this.compile(`
            {{each items v}}
            <tr class="js-node-row" data-name="{{v.name}}">
                ${this.writer ? `<td class="cell-select"><input type="checkbox" class="js-select"
                        data-name="{{v.name}}" aria-label="{{'select row' | i}}"></td>` : ""}
                <td class="cell-node-name">
                    <a class="btn btn-link btn-sm p-0 js-node-detail"
                       href="{{v.detailHref}}" title="{{'node details' | i}}">
                        <span class="node-name">{{v.name}}</span>
                    </a>
                    {{if v.local}}<span class="node-role-badge is-local">{{'local' | i}}</span>{{/if}}
                    {{if v.arch}}<span class="node-role-badge node-arch" title="{{'arch' | i}}">{{v.arch}}</span>{{/if}}
                    {{if v.url}}<span class="node-url" title="{{v.url}}">{{v.url}}</span>{{/if}}
                </td>
                <td class="node-labels">
                    {{if v.labelsText}}<span class="node-labels-text" title="{{v.labelsText}}">{{v.labelsText}}</span>{{else}}—{{/if}}
                </td>
                <td>
                    <span title="{{v.authLabel}}">{{v.authLabel}}</span>
                    {{if v.insecure}}<span class="node-role-badge ml-2" title="{{'insecure hint' | i}}">{{'insecure' | i}}</span>{{/if}}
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
                <td class="cell-capacity" title="{{'capacity hint' | i}}">
                    <span class="capacity-line"><i class="bi bi-cpu" aria-hidden="true"></i><span class="capacity-value">{{v.capacityCpu}}</span></span>
                    <span class="capacity-line"><i class="bi bi-memory" aria-hidden="true"></i><span class="capacity-value">{{v.capacityMem}}</span></span>
                    <span class="capacity-line"><i class="bi bi-hdd" aria-hidden="true"></i><span class="capacity-value">{{v.capacityDisk}}</span></span>
                </td>
                <td>
                    <span title="{{v.lastSeenRaw}}">{{v.lastSeen}}</span>
                </td>
                {{if writer}}
                <td class="text-nowrap">
                    <div class="table-row-actions">
                        <button type="button" class="btn btn-outline-dark btn-sm table-row-more"
                                aria-haspopup="true" aria-expanded="false"
                                title="{{'actions' | i}}" aria-label="{{'actions' | i}}">
                            <i class="bi bi-three-dots" aria-hidden="true"></i>
                        </button>
                        <div class="table-row-menu" hidden>
                            <button type="button" class="dropdown-item" data-action="details">
                                <i class="bi bi-info-circle" aria-hidden="true"></i>{{'details' | i}}
                            </button>
                            <button type="button" class="dropdown-item" data-action="edit">
                                <i class="bi bi-pencil" aria-hidden="true"></i>{{'edit' | i}}
                            </button>
                            <button type="button" class="dropdown-item" data-action="token">
                                <i class="bi bi-key" aria-hidden="true"></i>{{'token permissions' | i}}
                            </button>
                            <div class="dropdown-divider"></div>
                            <button type="button" class="dropdown-item" data-action="drain"
                                    {{if v.drain || v.maintenance || v.quarantined}}disabled{{/if}}>
                                <i class="bi bi-box-arrow-down" aria-hidden="true"></i>{{'drain' | i}}
                            </button>
                            <button type="button" class="dropdown-item" data-action="undrain"
                                    {{if !v.drain}}disabled{{/if}}>
                                <i class="bi bi-box-arrow-up" aria-hidden="true"></i>{{'undrain' | i}}
                            </button>
                            <button type="button" class="dropdown-item" data-action="maintenance-enter"
                                    {{if v.maintenance}}disabled{{/if}}>
                                <i class="bi bi-tools" aria-hidden="true"></i>{{'enter maintenance' | i}}
                            </button>
                            <button type="button" class="dropdown-item" data-action="maintenance-exit"
                                    {{if !v.maintenance}}disabled{{/if}}>
                                <i class="bi bi-check2-circle" aria-hidden="true"></i>{{'exit maintenance' | i}}
                            </button>
                            <button type="button" class="dropdown-item" data-action="quarantine"
                                    {{if v.quarantined}}disabled{{/if}}>
                                <i class="bi bi-shield-exclamation" aria-hidden="true"></i>{{'quarantine' | i}}
                            </button>
                            <button type="button" class="dropdown-item" data-action="release"
                                    {{if !v.quarantined}}disabled{{/if}}>
                                <i class="bi bi-shield-check" aria-hidden="true"></i>{{'release' | i}}
                            </button>
                            <div class="dropdown-divider"></div>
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
                {{/if}}
            </tr>
            {{/each}}`, {items: items, writer: this.writer}));
        this.updateBatchBar();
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

    openNodeDetail(name) {
        const node = this.nodeByName(name);
        if (!node) {
            return;
        }
        this.detailNode = name;
        this.renderNodeDetail(node);
        $(this.id("#node-detail-modal")).modal("show");
        // The table's capacity cells may arrive before facts; opening the detail
        // fetches a missing snapshot so the modal is complete without blocking
        // the registry table.
        if (!this.facts.has(name)) {
            this.api.nodeFacts(name, (resp) => {
                this.facts.set(name, resp || {});
                const current = this.nodeByName(name);
                if (current && this.detailNode === name) {
                    this.renderNodeDetail(current);
                }
                this.renderNodes();
            }, () => {
            });
        }
    }

    // Refresh the open detail dialog from the registry and the node's latest
    // facts, matching the environment detail dialog's Refresh/Close footer.
    refreshNodeDetail() {
        const name = this.detailNode;
        if (!name) {
            return;
        }
        const button = $(this.id("#node-detail-refresh"));
        button.prop("disabled", true).find("i").attr("class", "spinner-border spinner-border-sm");
        const finish = () => {
            button.prop("disabled", false).find("i").attr("class", "bi bi-arrow-clockwise");
        };
        this.api.nodes((resp) => {
            this.nodes = this.normalizeNodes(resp);
            this.api.nodeFacts(name, (facts) => {
                this.facts.set(name, facts || {});
                const node = this.nodeByName(name);
                if (node && this.detailNode === name) {
                    this.renderNodeDetail(node);
                }
                this.renderNodes();
                this.updateSummary();
                finish();
            }, () => {
                this.renderNodes();
                finish();
            });
        }, () => {
            finish();
        });
    }

    renderNodeDetail(node) {
        const body = $(this.id("#node-detail-body")).empty();
        const facts = this.facts.get(node.name) || {};
        const cpu = facts.cpu || {};
        const mem = facts.memory || {};
        const alloc = facts.instances || {};
        const storage = Array.isArray(facts.storage) ? facts.storage : [];
        const labelItems = Object.entries(node.labels || {}).sort()
            .map(([key, value]) => `${key}=${value}`);
        const capabilityItems = Array.isArray(node.capabilities) ? node.capabilities : [];
        const dl = $("<dl>").addClass("row mb-0");
        body.append(dl);
        const addRow = (label, value) => {
            const dd = $("<dd>").addClass("col-sm-8").attr("style", "overflow-wrap:anywhere");
            if (value && value.jquery) {
                dd.append(value);
            } else {
                dd.text(value == null || value === "" ? "—" : String(value));
            }
            dl.append($("<dt>").addClass("col-sm-4").text(I18N.i(label)), dd);
        };
        const state = $("<span>").addClass(node.stateClass).attr("data-state", node.state).text(node.stateLabel);
        if (node.stateMessage) {
            state.append(document.createTextNode(` · ${node.stateMessage}`));
        }
        let url = "—";
        if (node.url) {
            url = $("<a>").attr({href: node.url, target: "_blank", rel: "noopener noreferrer"}).text(node.url);
        }
        addRow("node", node.name);
        addRow("node id", node.nodeId);
        addRow("status", state);
        addRow("url", url);
        addRow("owner", node.owner || "—");
        addRow("visibility", I18N.i(node.public ? "public" : "private"));
        addRow("auth type", node.authLabel);
        addRow("username", node.username);
        addRow("insecure", I18N.i(node.insecure ? "yes" : "no"));
        addRow("role", node.role);
        addRow("tenant", node.tenant);
        addRow("version", node.version);
        addRow("commit", node.versionDetail);
        addRow("last seen", node.lastSeen);
        addRow("labels", labelItems.join(", "));
        addRow("capabilities", capabilityItems.join(", "));
        const cores = Number(cpu.cores) || Number(cpu.threads) || 0;
        const threads = Number(cpu.threads) || 0;
        const cpuBits = [];
        if (cpu.arch) {
            cpuBits.push(String(cpu.arch));
        }
        if (cpu.model) {
            cpuBits.push(String(cpu.model));
        }
        if (cores) {
            cpuBits.push(`${cores} ${I18N.i("cores")}` + (threads ? ` / ${threads} ${I18N.i("threads")}` : ""));
        }
        if (cpu.utilPercent != null) {
            cpuBits.push(formatPercent(cpu.utilPercent));
        }
        const memBits = [];
        if (mem.usedPercent != null) {
            memBits.push(formatPercent(mem.usedPercent));
        }
        if (mem.totalMiB) {
            memBits.push(`${Number(mem.availableMiB) || 0} ${I18N.i("available")} / ${Number(mem.totalMiB)} MiB`);
        }
        const instanceBits = [`${node.running} ${I18N.i("running")} / ${node.total} ${I18N.i("total")}`];
        if (alloc.allocCpu != null) {
            instanceBits.push(`${alloc.allocCpu} ${I18N.i("cpu")}`);
        }
        if (alloc.allocMemMiB != null) {
            instanceBits.push(`${alloc.allocMemMiB} MiB ${I18N.i("memory")}`);
        }
        const storageText = storage.map((store) => {
            const name = String(store.name || "—");
            const free = Number(store.freeGiB) || 0;
            const total = Number(store.totalGiB) || 0;
            return `${name}: ${free} / ${total} GiB`;
        }).join("; ");
        addRow("cpu", cpuBits.join(" · "));
        addRow("memory", memBits.join(" · "));
        addRow("instances", instanceBits.join(" · "));
        addRow("storage", storageText);
    }

    onNodeAction(button) {
        if (!this.writer) {
            return;
        }
        const name = String(button.closest("tr").attr("data-name") || "");
        if (!name || button.prop("disabled") || button.hasClass("disabled")) {
            return;
        }
        const action = String(button.attr("data-action") || "");
        switch (action) {
        case "details":
            window.location.hash = `#/cluster/${encodeURIComponent(name)}`;
            break;
        case "edit":
            this.openEditNode(name);
            break;
        case "token":
            this.openNodeToken(name);
            break;
        case "remove":
            this.openRemoveNode(name);
            break;
        case "disable":
        case "enable":
            button.prop("disabled", true);
            this.runNodeAction(name, action);
            break;
        case "drain":
        case "undrain":
        case "maintenance-enter":
        case "maintenance-exit":
        case "quarantine":
        case "release":
            this.openNodeConfirm(name, action);
            break;
        }
    }

    // Lifecycle changes are manager-side state; ask first and show the same
    // one-line prompt for every action.
    openNodeConfirm(name, action) {
        if (!NODE_LIFECYCLE_ACTIONS[action]) {
            return;
        }
        this.confirmNodeName = name;
        this.confirmNodes = [];
        this.confirmNodeAction = action;
        $(this.id("#node-confirm-prompt")).text(I18N.i(NODE_LIFECYCLE_ACTIONS[action]));
        $(this.id("#node-confirm-name")).text(name);
        $(this.id("#node-confirm-hint")).text(I18N.i("node lifecycle hint"));
        $(this.id("#node-confirm-submit")).prop("disabled", false);
        $(this.id("#node-confirm-modal")).modal("show");
    }

    // The batch lifecycle action names the count and the first few nodes; the
    // same dialog and confirmation wording is reused.
    openNodeBatchConfirm(nodes, action) {
        if (!NODE_LIFECYCLE_ACTIONS[action]) {
            return;
        }
        this.confirmNodeName = "";
        this.confirmNodes = nodes.slice();
        this.confirmNodeAction = action;
        $(this.id("#node-confirm-prompt")).text(I18N.i(NODE_LIFECYCLE_ACTIONS[action]));
        $(this.id("#node-confirm-name")).text(this.batchName(nodes));
        $(this.id("#node-confirm-hint")).text(I18N.i("node lifecycle hint"));
        $(this.id("#node-confirm-submit")).prop("disabled", false);
        $(this.id("#node-confirm-modal")).modal("show");
    }

    submitNodeConfirm() {
        const action = this.confirmNodeAction;
        const batch = this.confirmNodes.slice();
        const name = this.confirmNodeName;
        if (!action || (!name && batch.length === 0)) {
            return;
        }
        $(this.id("#node-confirm-submit")).prop("disabled", true);
        $(this.id("#node-confirm-modal")).modal("hide");
        if (batch.length > 0) {
            this.runNodeBatch(batch, (node) => this.nodeActionRequest(node.name, action), 0);
            return;
        }
        this.runNodeAction(name, action);
    }

    nodeActionRequest(name, action) {
        switch (action) {
        case "drain":
            return (done, fail) => this.api.drainNode(name, done, fail);
        case "undrain":
            return (done, fail) => this.api.undrainNode(name, done, fail);
        case "maintenance-enter":
            return (done, fail) => this.api.maintenanceNode(name, true, done, fail);
        case "maintenance-exit":
            return (done, fail) => this.api.maintenanceNode(name, false, done, fail);
        case "quarantine":
            return (done, fail) => this.api.quarantineNode(name, done, fail);
        case "release":
            return (done, fail) => this.api.releaseNode(name, done, fail);
        case "disable":
            return (done, fail) => this.api.disableNode(name, done, fail);
        case "enable":
            return (done, fail) => this.api.enableNode(name, done, fail);
        }
        return null;
    }

    runNodeAction(name, action) {
        const request = this.nodeActionRequest(name, action);
        if (!request) {
            return;
        }
        request(() => {
            Alert.success("tasks", I18N.i(NODE_ACTION_DONE[action] || "node updated"));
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
        $(this.id("#edit-node-auth")).val(node.authType || "service_token");
        $(this.id("#edit-node-token")).val("");
        $(this.id("#edit-node-username")).val(node.username || "");
        $(this.id("#edit-node-password")).val("");
        $(this.id("#edit-node-insecure")).prop("checked", node.insecure === true);
        $(this.id("#edit-node-labels")).val(node.labelsText || "");
        $(this.id("#edit-node-role")).val(node.role || "");
        $(this.id("#edit-node-tenant")).val(node.tenant || "");
        $(this.id("#edit-node-submit")).prop("disabled", false);
        this.toggleAuthFields("edit");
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

    sortedPairs(object) {
        return Object.entries(object || {}).sort(([a], [b]) => a.localeCompare(b));
    }

    submitEditNode() {
        const name = this.editNodeName;
        const node = this.nodeByName(name) || {};
        const url = String($(this.id("#edit-node-url")).val() || "").trim();
        const authType = String($(this.id("#edit-node-auth")).val() || "service_token");
        const legacy = authType === "legacy_basic";
        const token = String($(this.id("#edit-node-token")).val() || "").trim();
        const username = String($(this.id("#edit-node-username")).val() || "").trim();
        const password = String($(this.id("#edit-node-password")).val() || "");
        const insecure = $(this.id("#edit-node-insecure")).prop("checked") === true;
        const role = String($(this.id("#edit-node-role")).val() || "").trim();
        const tenant = String($(this.id("#edit-node-tenant")).val() || "").trim();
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
        const body = {};
        if (url !== (node.url || "")) {
            body.url = url;
        }
        if (authType !== (node.authType || "service_token")) {
            body.authType = authType;
        }
        // Switching from a service token to legacy Basic needs credentials;
        // once the node is legacy, the stored password can be kept.
        if (legacy && !node.legacy && (!username || !password)) {
            fail(I18N.i("legacy credentials required"));
            return;
        }
        if (!legacy && node.legacy && !token) {
            fail(I18N.i("api token"));
            return;
        }
        if (token) {
            body.token = token;
        }
        if (username && username !== (node.username || "")) {
            body.username = username;
        }
        if (password) {
            body.password = password;
        }
        // insecure is tri-state in the API: absent keeps it, so send the
        // explicit checked value only when the checkbox actually changed.
        if (insecure !== (node.insecure === true)) {
            body.insecure = insecure;
        }
        if (role && role !== (node.role || "")) {
            body.role = role;
        }
        if (tenant && tenant !== (node.tenant || "")) {
            body.tenant = tenant;
        }
        const currentLabels = JSON.stringify(this.sortedPairs(node.labels));
        const nextLabels = JSON.stringify(this.sortedPairs(parsed.labels));
        if (currentLabels !== nextLabels) {
            body.labels = parsed.labels;
        }
        if (Object.keys(body).length === 0) {
            fail(I18N.i("no changes to save"));
            return;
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
        this.removeNodes = [];
        $(this.id("#remove-node-name")).text(name);
        $(this.id("#remove-node-force")).prop("checked", false);
        $(this.id("#remove-node-submit")).prop("disabled", false);
        $(this.id("#remove-node-modal")).modal("show");
    }

    openRemoveBatch(nodes) {
        if (!this.writer || nodes.length === 0) {
            return;
        }
        this.removeNodeName = "";
        this.removeNodes = nodes.slice();
        $(this.id("#remove-node-name")).text(this.batchName(nodes));
        $(this.id("#remove-node-force")).prop("checked", false);
        $(this.id("#remove-node-submit")).prop("disabled", false);
        $(this.id("#remove-node-modal")).modal("show");
    }

    submitRemoveNode() {
        const batch = this.removeNodes.slice();
        const name = this.removeNodeName;
        if (!name && batch.length === 0) {
            return;
        }
        $(this.id("#remove-node-submit")).prop("disabled", true);
        const force = $(this.id("#remove-node-force")).prop("checked") === true;
        if (batch.length > 0) {
            $(this.id("#remove-node-modal")).modal("hide");
            this.runNodeBatch(batch, (node) => (done, fail) =>
                this.api.deleteNode(node.name, force, done, fail), 0);
            return;
        }
        this.api.deleteNode(name, force, () => {
            $(this.id("#remove-node-modal")).modal("hide");
            Alert.success("tasks", I18N.i("node removed"));
            document.dispatchEvent(new Event("polarstar:stats"));
            this.refresh();
        }, (err) => {
            Alert.danger("tasks", ClusterApi.reason(err));
            $(this.id("#remove-node-submit")).prop("disabled", false);
        });
    }

    // The manager calls this node with its service token; a missing scope is
    // what surfaces as node_auth or capability_missing in aggregated reads, so
    // show the token's own view of its permissions.
    openNodeToken(name) {
        $(this.id("#node-token-name")).text(name);
        $(this.id("#node-token-token-name")).text("—");
        $(this.id("#node-token-user")).text("—");
        $(this.id("#node-token-expires")).text("—");
        $(this.id("#node-token-groups")).empty();
        $(this.id("#node-token-scopes")).empty();
        $(this.id("#node-token-error")).addClass("d-none").text("");
        $(this.id("#node-token-body")).addClass("d-none");
        $(this.id("#node-token-loading")).removeClass("d-none");
        $(this.id("#node-token-modal")).modal("show");
        this.api.nodeToken(name, (resp) => {
            resp = resp || {};
            $(this.id("#node-token-token-name")).text(String(resp.name || "—"));
            $(this.id("#node-token-user")).text(String(resp.user || "—"));
            $(this.id("#node-token-expires")).text(String(resp.expires || "—"));
            this.renderTokenBadges("#node-token-groups", resp.groups, "badge-info");
            this.renderTokenBadges("#node-token-scopes", resp.scopes, "badge-secondary");
            $(this.id("#node-token-loading")).addClass("d-none");
            $(this.id("#node-token-body")).removeClass("d-none");
        }, (err) => {
            $(this.id("#node-token-loading")).addClass("d-none");
            $(this.id("#node-token-error")).removeClass("d-none").text(ClusterApi.reason(err));
        });
    }

    // Permission lists are rendered as text: the node's answer is data, not
    // markup.
    renderTokenBadges(selector, values, tone) {
        const target = $(this.id(selector));
        target.empty();
        const list = Array.isArray(values) ? values : [];
        if (list.length === 0) {
            target.append($("<span>").addClass("text-muted").text("—"));
            return;
        }
        for (const value of list) {
            target.append($("<span>").addClass(`badge ${tone} mr-1`).text(String(value)));
        }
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
                        <div class="input-group input-group-sm node-filter-group mr-2">
                            <div class="input-group-prepend">
                                <span class="input-group-text"><i class="bi bi-search" aria-hidden="true"></i></span>
                            </div>
                            <input id="node-filter" type="search" class="form-control form-control-sm"
                                   autocomplete="off" placeholder="{{'filter cluster nodes' | i}}"
                                   aria-label="{{'filter cluster nodes' | i}}">
                        </div>
                        <span id="cluster-updated" class="text-muted mr-2"></span>
                        ${this.writer ? `<button id="add-node" type="button" class="btn btn-outline-info btn-sm mr-2">
                            <i class="bi bi-plus-lg" aria-hidden="true"></i>{{'add' | i}} {{'node' | i}}
                        </button>` : ""}
                        <button id="refresh" type="button" class="btn btn-outline-dark btn-sm">
                            <i class="bi bi-arrow-clockwise" aria-hidden="true"></i>{{'refresh' | i}}
                        </button>
                    </div>
                </div>
                ${this.writer ? `<div id="node-batch-bar" class="polarstar-batch d-none" role="region"
                     aria-label="{{'batch actions' | i}}">
                    <span id="node-batch-count" class="polarstar-batch-count">0</span>
                    <span id="node-batch-buttons" class="btn-group btn-group-sm">
                        ${this.batchButtonsHTML()}
                    </span>
                    <button id="node-batch-clear" type="button" class="btn btn-link btn-sm">
                        {{'clear selection' | i}}
                    </button>
                </div>` : ""}
                <div class="card-body-tbl">
                        <table class="table table-striped">
                        <thead>
                        <tr>
                            ${this.writer ? `<th class="cell-select"><input id="node-select-all" type="checkbox"
                                    aria-label="{{'select all rows' | i}}" disabled></th>` : ""}
                            <th>{{'node name' | i}}</th>
                            <th>{{'labels' | i}}</th>
                            <th>{{'auth type' | i}}</th>
                            <th>{{'node id' | i}}</th>
                            <th>{{'status' | i}}</th>
                            <th>{{'version' | i}}</th>
                            <th>{{'instances' | i}}</th>
                            <th>{{'capacity' | i}}</th>
                            <th>{{'last seen' | i}}</th>
                            ${this.writer ? `<th>{{'actions' | i}}</th>` : ""}
                        </tr>
                        </thead>
                        <tbody id="node-body">
                        <tr><td colspan="${this.columnCount()}" class="text-center text-muted">{{'loading nodes' | i}}</td></tr>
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
                            <label for="add-node-auth">{{'auth type' | i}}</label>
                            <select id="add-node-auth" class="form-control">
                                <option value="service_token">{{'auth service token' | i}}</option>
                                <option value="legacy_basic">{{'auth legacy basic' | i}}</option>
                            </select>
                            <small class="form-text text-muted">{{'auth type hint' | i}}</small>
                        </div>
                        <div id="add-node-token-group" class="form-group">
                            <label for="add-node-token">{{'api token' | i}}</label>
                            <input id="add-node-token" type="password" class="form-control"
                                   autocomplete="new-password" placeholder="lst_...">
                        </div>
                        <div id="add-node-username-group" class="form-group d-none">
                            <label for="add-node-username">{{'username' | i}}</label>
                            <input id="add-node-username" type="text" class="form-control" autocomplete="off">
                        </div>
                        <div id="add-node-password-group" class="form-group d-none">
                            <label for="add-node-password">{{'password' | i}}</label>
                            <input id="add-node-password" type="password" class="form-control"
                                   autocomplete="new-password">
                        </div>
                        <div class="form-group d-flex align-items-center">
                            <input id="add-node-insecure" type="checkbox" class="mr-2">
                            <label for="add-node-insecure" class="mb-0">{{'insecure' | i}}</label>
                            <small class="form-text text-muted ml-2 mb-0">{{'insecure hint' | i}}</small>
                        </div>
                        <div class="form-group">
                            <label for="add-node-labels">{{'labels' | i}}</label>
                            <textarea id="add-node-labels" class="form-control" rows="2"
                                      placeholder="site=lab"></textarea>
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
                            <label for="edit-node-auth">{{'auth type' | i}}</label>
                            <select id="edit-node-auth" class="form-control">
                                <option value="service_token">{{'auth service token' | i}}</option>
                                <option value="legacy_basic">{{'auth legacy basic' | i}}</option>
                            </select>
                        </div>
                        <div id="edit-node-token-group" class="form-group">
                            <label for="edit-node-token">{{'api token' | i}}</label>
                            <input id="edit-node-token" type="password" class="form-control"
                                   autocomplete="new-password" placeholder="lst_...">
                            <small class="form-text text-muted">{{'leave blank to keep token' | i}}</small>
                        </div>
                        <div id="edit-node-username-group" class="form-group d-none">
                            <label for="edit-node-username">{{'username' | i}}</label>
                            <input id="edit-node-username" type="text" class="form-control" autocomplete="off">
                        </div>
                        <div id="edit-node-password-group" class="form-group d-none">
                            <label for="edit-node-password">{{'password' | i}}</label>
                            <input id="edit-node-password" type="password" class="form-control"
                                   autocomplete="new-password">
                            <small class="form-text text-muted">{{'leave blank to keep password' | i}}</small>
                        </div>
                        <div class="form-group d-flex align-items-center">
                            <input id="edit-node-insecure" type="checkbox" class="mr-2">
                            <label for="edit-node-insecure" class="mb-0">{{'insecure' | i}}</label>
                            <small class="form-text text-muted ml-2 mb-0">{{'insecure hint' | i}}</small>
                        </div>
                        <div class="form-row">
                            <div class="form-group col">
                                <label for="edit-node-role">{{'role' | i}}</label>
                                <input id="edit-node-role" type="text" class="form-control" autocomplete="off">
                            </div>
                            <div class="form-group col">
                                <label for="edit-node-tenant">{{'tenant' | i}}</label>
                                <input id="edit-node-tenant" type="text" class="form-control" autocomplete="off">
                            </div>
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
                        <div class="form-check text-left mt-3">
                            <input class="form-check-input" type="checkbox" id="remove-node-force">
                            <label class="form-check-label small" for="remove-node-force">{{'force unregister' | i}}</label>
                        </div>
                    </div>
                    <div class="modal-footer">
                        <button type="button" class="btn btn-outline-dark btn-sm" data-dismiss="modal">{{'cancel' | i}}</button>
                        <button id="remove-node-submit" type="button" class="btn btn-danger btn-sm">{{'remove' | i}}</button>
                    </div>
                </div>
            </div>
        </div>
        <div id="node-token-modal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true">
            <div class="modal-dialog modal-dialog-centered" role="document">
                <div class="modal-content">
                    <div class="modal-header">
                        <h5 class="modal-title">{{'token permissions' | i}}</h5>
                        <button type="button" class="close" data-dismiss="modal" aria-label="{{'close' | i}}">
                            <span aria-hidden="true">&times;</span>
                        </button>
                    </div>
                    <div class="modal-body">
                        <p class="text-muted small">{{'token permissions hint' | i}}</p>
                        <dl id="node-token-body" class="row mb-0 d-none">
                            <dt class="col-sm-4">{{'node' | i}}</dt>
                            <dd class="col-sm-8" id="node-token-name">—</dd>
                            <dt class="col-sm-4">{{'token name' | i}}</dt>
                            <dd class="col-sm-8 res-code" id="node-token-token-name">—</dd>
                            <dt class="col-sm-4">{{'token owner' | i}}</dt>
                            <dd class="col-sm-8" id="node-token-user">—</dd>
                            <dt class="col-sm-4">{{'token expires' | i}}</dt>
                            <dd class="col-sm-8" id="node-token-expires">—</dd>
                            <dt class="col-sm-4">{{'token groups' | i}}</dt>
                            <dd class="col-sm-8" id="node-token-groups">—</dd>
                            <dt class="col-sm-4 mb-0">{{'token scopes' | i}}</dt>
                            <dd class="col-sm-8 mb-0" id="node-token-scopes">—</dd>
                        </dl>
                        <div id="node-token-loading" class="text-center text-muted small d-none">
                            {{'loading' | i}}
                        </div>
                        <div id="node-token-error" class="alert alert-danger d-none py-2 mb-0" role="alert"></div>
                    </div>
                    <div class="modal-footer">
                        <button type="button" class="btn btn-outline-dark btn-sm" data-dismiss="modal">{{'close' | i}}</button>
                    </div>
                </div>
            </div>
        </div>
        <div id="node-detail-modal" class="modal fade" tabindex="-1" role="dialog"
             aria-hidden="true" aria-labelledby="node-detail-title">
            <div class="modal-dialog modal-dialog-centered modal-lg" role="document">
                <div class="modal-content">
                    <div class="modal-header">
                        <h5 class="modal-title" id="node-detail-title">{{'node details' | i}}</h5>
                        <button type="button" class="close" data-dismiss="modal"
                                aria-label="{{'close' | i}}"><span aria-hidden="true">&times;</span></button>
                    </div>
                    <div class="modal-body detail-kv-only" id="node-detail-body"></div>
                    <div class="modal-footer">
                        <button id="node-detail-refresh" type="button" class="btn btn-outline-dark btn-sm">
                            <i class="bi bi-arrow-clockwise" aria-hidden="true"></i>{{'refresh' | i}}
                        </button>
                        <button id="node-detail-close" type="button" class="btn btn-outline-dark btn-sm"
                                data-dismiss="modal">{{'close' | i}}</button>
                    </div>
                </div>
            </div>
        </div>
        <div id="node-confirm-modal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true">
            <div class="modal-dialog modal-dialog-centered" role="document">
                <div class="modal-content">
                    <div class="modal-header">
                        <h5 class="modal-title text-danger">{{'confirm node action' | i}}</h5>
                        <button type="button" class="close" data-dismiss="modal" aria-label="{{'close' | i}}">
                            <span aria-hidden="true">&times;</span>
                        </button>
                    </div>
                    <div class="modal-body">
                        <p class="text-center font-weight-normal">
                            <span id="node-confirm-prompt"></span>
                            <span class="font-weight-bold" id="node-confirm-name"></span>?
                        </p>
                        <p class="text-center text-muted small mb-0" id="node-confirm-hint"></p>
                    </div>
                    <div class="modal-footer">
                        <button type="button" class="btn btn-outline-dark btn-sm" data-dismiss="modal">{{'cancel' | i}}</button>
                        <button id="node-confirm-submit" type="button" class="btn btn-danger btn-sm">{{'confirm' | i}}</button>
                    </div>
                </div>
            </div>
        </div>
        </div>`);
    }
}

// NodeDetail is the dedicated node page (#/cluster/<name>), mirroring the
// environment detail page: a page head with status/refresh, overview metric
// cards, and label/value facts as a multi-column card grid.
export class NodeDetail extends Container {
    // {
    //    parent: "#container",
    //    name: "node-a",
    // }
    constructor(props) {
        super(props);
        this.name = String(props.name || "");
        this.current = "#index";
        this.api = new ClusterApi({silent: true});
        this.alive = true;
        this.seq = 0;
        this.node = null;
        this.facts = {};
        this.render();
        this.loading();
    }

    render() {
        $(this.parent).html(this.compile(`
        <div id="index">
        <div id="node-detail-page" class="card shadow">
            <div class="card-header">
                <div class="row align-items-center">
                    <div class="col-auto mr-2">
                        <a class="btn btn-outline-dark btn-sm" href="#/cluster">
                            <i class="bi bi-arrow-left" aria-hidden="true"></i>{{'cluster' | i}}
                        </a>
                    </div>
                    <div class="col-auto mr-auto">
                        <div class="page-head">
                            <span class="page-mark tone-sky"><i class="bi bi-hdd-rack" aria-hidden="true"></i></span>
                            <span class="page-head-text">
                                <span class="page-head-title" id="node-page-title">{{name}}</span>
                                <span class="page-head-desc" id="node-page-subtitle">{{'node details' | i}}</span>
                            </span>
                        </div>
                    </div>
                    <div class="col-auto">
                        <span id="node-page-state" class="res-state st-unknown">—</span>
                        <button id="refresh" type="button" class="btn btn-outline-dark btn-sm">
                            <i class="bi bi-arrow-clockwise" aria-hidden="true"></i>{{'refresh' | i}}
                        </button>
                    </div>
                </div>
            </div>
            <div id="node-page-body" class="card-body"></div>
        </div>
        </div>`, {name: this.name}));
    }

    loading() {
        this.title(I18N.i("node details"));
        $(this.id("#refresh")).off("click").on("click", () => this.refresh());
        this.refresh();
    }

    refresh() {
        const seq = ++this.seq;
        $(this.id("#node-page-state")).attr("class", "res-state st-unknown").text("—");
        $(this.id("#node-page-body")).html(`<div class="text-center text-muted py-4">
            <span class="spinner-border spinner-border-sm mr-2" role="status" aria-hidden="true"></span>
            ${I18N.i("loading")}</div>`);
        this.api.nodes((resp) => {
            if (!this.alive || seq !== this.seq) {
                return;
            }
            const node = this.normalizeNodes(resp).find((item) => item.name === this.name);
            if (!node) {
                this.renderError("node not found");
                return;
            }
            this.node = node;
            this.api.nodeFacts(node.name, (facts) => {
                if (!this.alive || seq !== this.seq) {
                    return;
                }
                this.facts = facts || {};
                this.apply(node, this.facts);
            }, () => {
                if (!this.alive || seq !== this.seq) {
                    return;
                }
                this.facts = {};
                this.apply(node, {});
            });
        }, (err) => {
            if (!this.alive || seq !== this.seq) {
                return;
            }
            this.renderError(ClusterApi.reason(err || {}));
        });
    }

    normalizeNodes(resp) {
        const items = (resp && Array.isArray(resp.items)) ? resp.items : [];
        return items.map(normalizeNode);
    }

    apply(node, facts) {
        this.node = node;
        this.facts = facts || {};
        this.title(node.name);
        $(this.id("#node-page-title")).text(node.name);
        const subtitle = node.role || (node.local ? I18N.i("local") : node.url) || I18N.i("node details");
        $(this.id("#node-page-subtitle")).text(subtitle);
        $(this.id("#node-page-state")).attr("class", `res-state ${node.stateClass}`)
            .attr("data-state", node.state).text(node.stateLabel);
        const cpu = this.facts.cpu || {};
        const mem = this.facts.memory || {};
        const alloc = this.facts.instances || {};
        const storage = Array.isArray(this.facts.storage) ? this.facts.storage : [];
        const cores = Number(cpu.cores) || Number(cpu.threads) || 0;
        const threads = Number(cpu.threads) || 0;
        const cpuBits = [];
        if (cpu.arch) {
            cpuBits.push(String(cpu.arch));
        }
        if (threads) {
            cpuBits.push(`${threads} ${I18N.i("threads")}`);
        }
        if (cpu.utilPercent != null) {
            cpuBits.push(formatPercent(cpu.utilPercent));
        }
        const memBits = [];
        if (mem.totalMiB) {
            memBits.push(`${Number(mem.availableMiB) || 0} ${I18N.i("available")} / ${Number(mem.totalMiB)} MiB`);
        }
        const allocBits = [];
        if (alloc.allocCpu != null) {
            allocBits.push(`${alloc.allocCpu} ${I18N.i("cpu")}`);
        }
        if (alloc.allocMemMiB != null) {
            allocBits.push(`${alloc.allocMemMiB} MiB ${I18N.i("memory")}`);
        }
        const labelItems = Object.entries(node.labels || {}).sort().map(([key, value]) => `${key}=${value}`);
        const storageText = storage.map((store) => {
            const name = String(store.name || "—");
            const free = Number(store.freeGiB) || 0;
            const total = Number(store.totalGiB) || 0;
            return `${name}: ${free} / ${total} GiB`;
        }).join("; ");
        const view = Object.assign({}, node, {
            cpuValue: cores ? `${cores} ${I18N.i("cores")}` : "—",
            cpuSub: cpuBits.join(" · "),
            memValue: formatPercent(mem.usedPercent),
            memSub: memBits.join(" · "),
            allocSub: allocBits.join(" · "),
            labelsValue: labelItems.join(", "),
            capabilitiesValue: (Array.isArray(node.capabilities) ? node.capabilities : []).join(", "),
            storageValue: storageText,
            urlHref: /^https?:\/\//i.test(node.url) ? node.url : "",
            visibilityText: node.public ? I18N.i("public") : I18N.i("private"),
            insecureText: I18N.i(node.insecure ? "yes" : "no"),
            subtitle,
        });
        $(this.id("#node-page-body")).html(this.compile(this.detailTemplate, view));
    }

    renderError(message) {
        $(this.id("#node-page-state")).attr("class", "res-state st-crashed").text(I18N.i("failed"));
        $(this.id("#node-page-body")).html(this.compile(`
            <div class="alert alert-danger mb-0" role="alert">
                <i class="bi bi-exclamation-triangle" aria-hidden="true"></i>
                {{'failed to load cluster nodes' | i}}
                <span class="text-muted small d-block mt-1">{{reason}}</span>
            </div>`, {reason: String(message || "")}));
    }

    get detailTemplate() {
        return `
        <div class="res-overview">
            <div class="res-head">
                <span class="res-name">{{name}}</span>
                <span class="res-state {{stateClass}}" data-state="{{state}}">{{stateLabel}}</span>
                {{if stateMessage}}<span class="small text-muted">{{stateMessage}}</span>{{/if}}
            </div>
            <div class="res-metrics res-metrics-4">
                <div class="res-metric">
                    <span class="res-metric-label">{{'state' | i}}</span>
                    <span class="res-metric-value">{{stateLabel}}</span>
                    <span class="res-metric-sub">{{role || subtitle}}</span>
                </div>
                <div class="res-metric">
                    <span class="res-metric-label">{{'instances' | i}}</span>
                    <span class="res-metric-value">{{running}} / {{total}}</span>
                    <span class="res-metric-sub">{{allocSub}}</span>
                </div>
                <div class="res-metric">
                    <span class="res-metric-label">{{'cpu' | i}}</span>
                    <span class="res-metric-value">{{cpuValue}}</span>
                    <span class="res-metric-sub">{{cpuSub}}</span>
                </div>
                <div class="res-metric">
                    <span class="res-metric-label">{{'memory' | i}}</span>
                    <span class="res-metric-value">{{memValue}}</span>
                    <span class="res-metric-sub">{{memSub}}</span>
                </div>
            </div>
        </div>
        <h3 class="h6 text-uppercase text-muted mt-4 mb-2">{{'registration' | i}}</h3>
        <div class="res-overview">
            <dl class="res-facts">
                <div class="res-fact"><dt>{{'node id' | i}}</dt><dd>{{nodeId || '—'}}</dd></div>
                <div class="res-fact">
                    <dt>{{'url' | i}}</dt>
                    <dd>{{if urlHref}}<a href="{{urlHref}}" target="_blank" rel="noopener noreferrer">{{url}}</a>{{else}}{{url || '—'}}{{/if}}</dd>
                </div>
                <div class="res-fact"><dt>{{'owner' | i}}</dt><dd>{{owner || '—'}}</dd></div>
                <div class="res-fact"><dt>{{'visibility' | i}}</dt><dd>{{visibilityText}}</dd></div>
                <div class="res-fact"><dt>{{'auth type' | i}}</dt><dd>{{authLabel}}</dd></div>
                <div class="res-fact"><dt>{{'username' | i}}</dt><dd>{{username || '—'}}</dd></div>
                <div class="res-fact"><dt>{{'insecure' | i}}</dt><dd>{{insecureText}}</dd></div>
                <div class="res-fact"><dt>{{'role' | i}}</dt><dd>{{role || '—'}}</dd></div>
                <div class="res-fact"><dt>{{'tenant' | i}}</dt><dd>{{tenant || '—'}}</dd></div>
            </dl>
        </div>
        <h3 class="h6 text-uppercase text-muted mt-4 mb-2">{{'runtime' | i}}</h3>
        <div class="res-overview">
            <dl class="res-facts">
                <div class="res-fact"><dt>{{'version' | i}}</dt><dd>{{version || '—'}}</dd></div>
                <div class="res-fact"><dt>{{'commit' | i}}</dt><dd>{{versionDetail || '—'}}</dd></div>
                <div class="res-fact"><dt>{{'last seen' | i}}</dt><dd>{{lastSeen || '—'}}</dd></div>
            </dl>
        </div>
        <h3 class="h6 text-uppercase text-muted mt-4 mb-2">{{'labels and capabilities' | i}}</h3>
        <div class="res-overview">
            <dl class="res-facts">
                <div class="res-fact"><dt>{{'labels' | i}}</dt><dd>{{labelsValue || '—'}}</dd></div>
                <div class="res-fact"><dt>{{'capabilities' | i}}</dt><dd>{{capabilitiesValue || '—'}}</dd></div>
            </dl>
        </div>
        <h3 class="h6 text-uppercase text-muted mt-4 mb-2">{{'storage' | i}}</h3>
        <div class="res-overview">
            <dl class="res-facts">
                <div class="res-fact res-fact-wide"><dt>{{'storage' | i}}</dt><dd>{{storageValue || '—'}}</dd></div>
            </dl>
        </div>`;
    }

    destroy() {
        this.alive = false;
        this.seq = 0;
    }
}
