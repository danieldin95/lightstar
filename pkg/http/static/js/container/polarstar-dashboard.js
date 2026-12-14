import {Container} from "./container.js";
import {ClusterApi} from "../api/clusterapi.js";
import {I18N} from "../lib/i18n.js";
import {formatClock, formatShortTime} from "../lib/time.js";
import {stateClass, stateLabel} from "./polarstar-guests.js";

// The manager-wide monitoring page: one snapshot of node health, guest
// states, allocated resources and datastore usage. It only reads the same
// aggregate endpoints the list pages use, so a read-only session sees the
// same numbers without any write entry.
const REFRESH_MS = 30000;

const sizeUnits = ["B", "KiB", "MiB", "GiB", "TiB"];

function sizeText(bytes) {
    let value = Number(bytes) || 0;
    let index = 0;
    while (value >= 1024 && index < sizeUnits.length - 1) {
        value /= 1024;
        index += 1;
    }
    return `${value.toFixed(index === 0 ? 0 : 1)} ${sizeUnits[index]}`;
}

function itemsOf(resp) {
    return (resp && Array.isArray(resp.items)) ? resp.items : [];
}

function totalOf(resp) {
    const metadata = resp && resp.metadata;
    if (metadata && Number.isFinite(Number(metadata.total))) {
        return Number(metadata.total);
    }
    return itemsOf(resp).length;
}

function percent(value, total) {
    if (!total) {
        return 0;
    }
    return Math.max(0, Math.min(100, Math.round(value / total * 100)));
}

function nodeStateLabel(state) {
    const key = `node state ${state}`;
    const label = I18N.i(key);
    return label === key ? (state || "—") : label;
}

function pctTone(pct) {
    return pct >= 85 ? "bg-danger" : pct >= 70 ? "bg-warning" : "bg-info";
}

export class Dashboard extends Container {
    // {
    //    parent: "#container",
    // }
    constructor(props) {
        super(props);
        this.current = "#index";
        this.api = new ClusterApi({silent: true});
        this.alive = true;
        this.seq = 0;
        this.timer = 0;
        this.render();
        this.loading();
    }

    loading() {
        this.title(I18N.i("dashboard"));
        $(this.id("#dashboard-refresh")).off("click").on("click", () => this.refresh());
        this.refresh();
        this.schedule();
    }

    schedule() {
        window.clearTimeout(this.timer);
        if (!this.alive) {
            return;
        }
        this.timer = window.setTimeout(() => {
            if (!this.alive) {
                return;
            }
            if (document.hidden) {
                this.schedule();
            } else {
                this.refresh();
            }
        }, REFRESH_MS);
    }

    refresh() {
        if (!this.alive) {
            return;
        }
        const seq = ++this.seq;
        $(this.id("#dashboard-updated")).text(I18N.i("loading") + "...");
        Promise.all([
            this.request((done, fail) => this.api.nodes(done, fail)),
            this.request((done, fail) => this.api.instances(done, fail)),
            this.request((done, fail) => this.api.networks(done, fail)),
            this.request((done, fail) => this.api.datastores(done, fail)),
            this.request((done, fail) => this.api.templates({limit: 1000}, done, fail)),
            this.request((done, fail) => this.api.images({limit: 1000}, done, fail)),
            this.request((done, fail) => this.api.secrets({limit: 1000}, done, fail)),
            this.request((done, fail) => this.api.environments({limit: 1000}, done, fail)),
        ]).then(([nodes, instances, networks, datastores, templates, images, secrets, environments]) => {
            if (!this.alive || seq !== this.seq) {
                return;
            }
            this.renderView(this.viewModel({
                nodes, instances, networks, datastores, templates, images, secrets, environments,
            }));
            $(this.id("#dashboard-updated")).text(`${I18N.i("updated")} ${formatClock(new Date())}`);
            this.schedule();
        });
    }

    request(fn) {
        return new Promise((resolve) => {
            try {
                fn((resp) => resolve(resp || {}), () => resolve(null));
            } catch (e) {
                resolve(null);
            }
        });
    }

    viewModel(data) {
        const instances = itemsOf(data.instances);
        const nodeItems = itemsOf(data.nodes);
        const networkItems = itemsOf(data.networks);
        const datastoreItems = itemsOf(data.datastores);
        const byNode = new Map();
        for (const guest of instances) {
            const node = String((guest && guest.node) || "");
            const state = String((guest && guest.state) || "").toLowerCase();
            if (!byNode.has(node)) {
                byNode.set(node, {total: 0, running: 0});
            }
            const counter = byNode.get(node);
            counter.total += 1;
            if (state === "running") {
                counter.running += 1;
            }
        }
        const running = instances.filter((guest) =>
            String((guest && guest.state) || "").toLowerCase() === "running");
        const allocated = instances.reduce((sum, guest) => sum + (Number(guest && guest.maxCpu) || 0), 0);
        const allocatedRunning = running.reduce((sum, guest) => sum + (Number(guest && guest.maxCpu) || 0), 0);
        // The instance API reports memory in KiB; sizeText works on bytes.
        const memory = instances.reduce((sum, guest) => sum + (Number(guest && guest.maxMem) || 0), 0) * 1024;
        const memoryRunning = running.reduce((sum, guest) => sum + (Number(guest && guest.maxMem) || 0), 0) * 1024;

        const nodes = nodeItems.map((node) => {
            const status = (node && node.status) || {};
            const state = String(status.state || "unknown").toLowerCase();
            const counter = byNode.get(String(node.name || "")) || {running: 0, total: 0};
            return {
                name: String((node && node.name) || "—"),
                state,
                stateClass: stateClass(state),
                stateLabel: nodeStateLabel(state),
                running: counter.running,
                total: counter.total,
                version: String((node && node.version && node.version.version) || "—"),
                lastSeen: status.lastSeenAt ? formatShortTime(status.lastSeenAt) : "—",
            };
        });
        const ready = nodes.filter((node) => node.state === "ready").length;

        const stateCounts = new Map();
        for (const guest of instances) {
            const state = String((guest && guest.state) || "unknown").toLowerCase();
            stateCounts.set(state, (stateCounts.get(state) || 0) + 1);
        }
        const guestStates = Array.from(stateCounts.entries())
            .sort((a, b) => b[1] - a[1])
            .map(([state, count]) => ({
                state,
                label: stateLabel(state),
                stateClass: stateClass(state),
                tone: state === "running" ? "bg-success" : "bg-info",
                count,
                pct: percent(count, instances.length),
            }));

        let capacity = 0;
        let used = 0;
        const datastores = datastoreItems.map((store) => {
            const cap = Number(store && store.capacity) || 0;
            const available = Number(store && store.available) || 0;
            const allocatedBytes = Number(store && store.allocation) || Math.max(0, cap - available);
            capacity += cap;
            used += allocatedBytes;
            const pct = percent(allocatedBytes, cap);
            return {
                node: String((store && store.node) || ""),
                name: String((store && store.name) || "—"),
                usedText: sizeText(allocatedBytes),
                capacityText: sizeText(cap),
                pct,
                tone: pctTone(pct),
            };
        }).sort((a, b) => b.pct - a.pct);
        const datastorePct = percent(used, capacity);

        const activeNetworks = networkItems.filter((network) =>
            String((network && network.state) || "").toLowerCase() === "active").length;

        const cards = [
            {
                label: "nodes", icon: "bi-hdd-rack", tone: "sky", href: "#/cluster",
                value: String(ready), suffix: `/${nodeItems.length}`,
                pct: percent(ready, nodeItems.length),
                meta: `${ready} ${I18N.i("ready")} · ${nodeItems.length} ${I18N.i("total")}`,
            },
            {
                label: "guests", icon: "bi-window", tone: "violet", href: "#/guests",
                value: String(running.length), suffix: `/${instances.length}`,
                pct: percent(running.length, instances.length),
                meta: `${running.length} ${I18N.i("running")} · ${instances.length} ${I18N.i("total")}`,
            },
            {
                label: "vcpu", icon: "bi-cpu", tone: "emerald", href: "#/guests",
                value: String(allocated), suffix: "",
                pct: percent(allocatedRunning, allocated),
                meta: `${allocatedRunning} ${I18N.i("running")}`,
            },
            {
                label: "memory", icon: "bi-memory", tone: "amber", href: "#/guests",
                value: sizeText(memory), suffix: "",
                pct: percent(memoryRunning, memory),
                meta: `${sizeText(memoryRunning)} ${I18N.i("running")}`,
            },
            {
                label: "datastores", icon: "bi-hdd-stack", tone: "violet", href: "#/datastores",
                value: `${datastorePct}%`, suffix: "",
                pct: datastorePct,
                meta: `${sizeText(used)} / ${sizeText(capacity)}`,
            },
            {
                label: "networks", icon: "bi-diagram-3", tone: "emerald", href: "#/networks",
                value: String(activeNetworks), suffix: `/${networkItems.length}`,
                pct: percent(activeNetworks, networkItems.length),
                meta: `${activeNetworks} ${I18N.i("active")} · ${networkItems.length} ${I18N.i("total")}`,
            },
            {
                label: "guest templates", icon: "bi-file-earmark-code", tone: "sky",
                href: "#/catalog?tab=templates",
                value: String(totalOf(data.templates)), suffix: "",
                pct: totalOf(data.templates) > 0 ? 100 : 0,
                meta: I18N.i("catalog"),
            },
            {
                label: "registered images", icon: "bi-disc", tone: "amber",
                href: "#/catalog?tab=images",
                value: String(totalOf(data.images)), suffix: "",
                pct: totalOf(data.images) > 0 ? 100 : 0,
                meta: I18N.i("catalog"),
            },
        ];

        const inventory = [
            {label: "guest templates", count: totalOf(data.templates), icon: "bi-file-earmark-code", href: "#/catalog?tab=templates"},
            {label: "registered images", count: totalOf(data.images), icon: "bi-disc", href: "#/catalog?tab=images"},
            {label: "deploy keys", count: totalOf(data.secrets), icon: "bi-key", href: "#/catalog?tab=secrets"},
            {label: "environments", count: totalOf(data.environments), icon: "bi-box-seam", href: "#/environments"},
        ];

        return {cards, nodes, guestStates, datastores, inventory};
    }

    renderView(view) {
        $(this.id("#dashboard-body")).html(this.compile(this.bodyTemplate, view));
    }

    get bodyTemplate() {
        return `
        <section class="dash-kpis" aria-label="{{'resources' | i}}">
            {{each cards card}}
            <a class="dash-kpi tone-{{card.tone}}" href="{{card.href}}">
                <div class="dash-kpi-top">
                    <span class="dash-kpi-icon"><i class="bi {{card.icon}}" aria-hidden="true"></i></span>
                    <span class="dash-kpi-label">{{card.label | i}}</span>
                    <span class="dash-kpi-pct">{{card.pct}}%</span>
                </div>
                <div class="dash-kpi-value">{{card.value}}{{if card.suffix}}<small class="text-muted ml-1">{{card.suffix}}</small>{{/if}}</div>
                <div class="dash-kpi-track"><span class="dash-kpi-fill" style="width: {{card.pct}}%"></span></div>
                <div class="dash-kpi-meta">{{card.meta}}</div>
            </a>
            {{/each}}
        </section>
        <div class="dash-panels">
            <article class="dash-card dash-card-wide">
                <div class="dash-card-head">
                    <div class="dash-card-heading">
                        <h2 class="dash-card-title">{{'node health' | i}}</h2>
                        <p class="dash-card-desc">{{'node health hint' | i}}</p>
                    </div>
                    <a class="dash-card-hint" href="#/cluster">{{'cluster' | i}}</a>
                </div>
                <div class="card-body-tbl">
                    <table class="table table-striped mb-0">
                        <thead><tr>
                            <th>{{'node' | i}}</th><th>{{'status' | i}}</th>
                            <th>{{'guests' | i}}</th><th>{{'version' | i}}</th>
                            <th>{{'last seen' | i}}</th>
                        </tr></thead>
                        <tbody id="dashboard-nodes">
                        {{if nodes.length === 0}}
                        <tr><td colspan="5" class="text-center text-muted">{{'no data' | i}}</td></tr>
                        {{/if}}
                        {{each nodes node}}
                        <tr>
                            <td class="font-weight-bold">{{node.name}}</td>
                            <td><span class="{{node.stateClass}}">{{node.stateLabel}}</span></td>
                            <td>{{node.running}}/{{node.total}}</td>
                            <td>{{node.version}}</td>
                            <td>{{node.lastSeen}}</td>
                        </tr>
                        {{/each}}
                        </tbody>
                    </table>
                </div>
            </article>
            <article class="dash-card">
                <div class="dash-card-head">
                    <div class="dash-card-heading">
                        <h2 class="dash-card-title">{{'guest states' | i}}</h2>
                        <p class="dash-card-desc">{{'guest states hint' | i}}</p>
                    </div>
                </div>
                <div id="dashboard-guest-states" class="dash-card-body">
                    {{if guestStates.length === 0}}
                    <p class="text-muted small mb-0">{{'no data' | i}}</p>
                    {{/if}}
                    {{each guestStates state}}
                    <div class="d-flex align-items-center mb-2">
                        <span class="{{state.stateClass}} mr-2">{{state.label}}</span>
                        <span class="text-muted small mr-2">{{state.count}}</span>
                        <div class="progress flex-grow-1" style="height:6px">
                            <div class="progress-bar {{state.tone}}"
                                 role="progressbar" style="width:{{state.pct}}%"
                                 aria-valuenow="{{state.pct}}" aria-valuemin="0" aria-valuemax="100"></div>
                        </div>
                        <span class="small text-muted ml-2">{{state.pct}}%</span>
                    </div>
                    {{/each}}
                </div>
            </article>
            <article class="dash-card">
                <div class="dash-card-head">
                    <div class="dash-card-heading">
                        <h2 class="dash-card-title">{{'datastore usage' | i}}</h2>
                        <p class="dash-card-desc">{{'datastore usage hint' | i}}</p>
                    </div>
                </div>
                <div id="dashboard-datastores" class="dash-card-body">
                    {{if datastores.length === 0}}
                    <p class="text-muted small mb-0">{{'no data' | i}}</p>
                    {{/if}}
                    {{each datastores store}}
                    <div class="mb-3">
                        <div class="d-flex justify-content-between">
                            <span class="font-weight-bold">{{store.name}}</span>
                            <span class="small text-muted">{{store.node}}</span>
                        </div>
                        <div class="progress" style="height:6px">
                            <div class="progress-bar {{store.tone}}" role="progressbar"
                                 style="width:{{store.pct}}%" aria-valuenow="{{store.pct}}"
                                 aria-valuemin="0" aria-valuemax="100"></div>
                        </div>
                        <div class="d-flex justify-content-between small text-muted">
                            <span>{{store.usedText}} / {{store.capacityText}}</span>
                            <span>{{store.pct}}%</span>
                        </div>
                    </div>
                    {{/each}}
                </div>
            </article>
            <article class="dash-card dash-card-wide">
                <div class="dash-card-head">
                    <div class="dash-card-heading">
                        <h2 class="dash-card-title">{{'automation inventory' | i}}</h2>
                        <p class="dash-card-desc">{{'automation inventory hint' | i}}</p>
                    </div>
                </div>
                <div id="dashboard-inventory" class="dash-card-body">
                    <div class="d-flex flex-wrap">
                        {{each inventory item}}
                        <a class="flex-fill text-center p-2 text-reset" href="{{item.href}}">
                            <i class="bi {{item.icon}}" aria-hidden="true"></i>
                            <div class="dash-kpi-value">{{item.count}}</div>
                            <div class="small text-muted">{{item.label | i}}</div>
                        </a>
                        {{/each}}
                    </div>
                </div>
            </article>
        </div>`;
    }

    template() {
        return this.compile(`
        <div id="index" class="polarstar-page dash-page">
        <div class="card shadow">
            <div class="card-header">
                <div class="d-flex align-items-center flex-wrap">
                    <div class="page-head mr-2 flex-grow-1" style="min-width:0">
                        <span class="page-mark tone-sky"><i class="bi bi-speedometer2" aria-hidden="true"></i></span>
                        <span class="page-head-text">
                            <span class="page-head-title">{{'dashboard' | i}}</span>
                            <span class="page-head-desc">{{'cluster dashboard description' | i}}</span>
                        </span>
                    </div>
                    <div class="col-auto d-flex align-items-center">
                        <span id="dashboard-updated" class="text-muted small mr-3">—</span>
                        <button id="dashboard-refresh" type="button" class="btn btn-outline-dark btn-sm">
                            <i class="bi bi-arrow-clockwise" aria-hidden="true"></i>{{'refresh' | i}}
                        </button>
                    </div>
                </div>
            </div>
            <div class="card-body">
                <div id="dashboard-body">
                    <section class="dash-kpis">
                        <div class="dash-kpi-skeleton"></div>
                        <div class="dash-kpi-skeleton"></div>
                        <div class="dash-kpi-skeleton"></div>
                        <div class="dash-kpi-skeleton"></div>
                    </section>
                    <div class="dash-panels">
                        <div class="dash-panel-skeleton"></div>
                        <div class="dash-panel-skeleton"></div>
                    </div>
                </div>
            </div>
        </div>
        </div>`);
    }

    destroy() {
        this.alive = false;
        this.seq += 1;
        window.clearTimeout(this.timer);
    }
}
