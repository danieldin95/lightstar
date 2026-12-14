import {Container} from "./container.js";
import {ClusterApi} from "../api/clusterapi.js";
import {I18N} from "../lib/i18n.js";
import {formatClock, formatShortTime} from "../lib/time.js";
import {formatRate} from "../lib/linechart.js";
import {nodeStateClass} from "./cluster.js";

// The manager-wide monitoring page shows cluster aggregates and per-node facts.
const REFRESH_MS = 30000;
const GUEST_USAGE_BATCH_SIZE = 8;
const GUEST_USAGE_MAX_AGE_MS = 3 * REFRESH_MS;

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
    return pct > 90 ? "bg-danger" : pct >= 70 ? "bg-warning" : pct >= 50 ? "bg-info" : "bg-success";
}

// Utilization cells: under 50% green, 50-70% blue, 70-90% yellow, above 90% red.
function utilizationTone(value) {
    if (!Number.isFinite(value)) {
        return "";
    }
    return value > 90 ? "is-crit" : value >= 70 ? "is-warn" : value >= 50 ? "is-info" : "is-ok";
}

function utilizationText(value) {
    if (!Number.isFinite(value)) {
        return "—";
    }
    return `${Math.round(Math.min(100, Math.max(0, value)) * 10) / 10}%`;
}

function memoryUtilization(memory) {
    if (Number.isFinite(memory.usedPercent)) {
        return memory.usedPercent;
    }
    const available = memory.availableMiB ?? memory.freeMiB;
    return memory.totalMiB > 0 && Number.isFinite(available)
        ? (1 - available / memory.totalMiB) * 100
        : null;
}

function diskUtilization(storage) {
    let total = 0;
    let used = 0;
    for (const store of Array.isArray(storage) ? storage : []) {
        if (store && store.totalGiB > 0 && Number.isFinite(store.freeGiB) && store.freeGiB >= 0) {
            total += store.totalGiB;
            used += Math.max(0, store.totalGiB - store.freeGiB);
        }
    }
    return total > 0 ? used / total * 100 : null;
}

function guestUsageValues(response) {
    const sample = itemsOf(response).find((item) => item && item.state === "running");
    const at = Number(sample?.at || response?.at);
    if (!sample || !Number.isFinite(at) || Math.abs(Date.now() - at * 1000) > GUEST_USAGE_MAX_AGE_MS) {
        return {};
    }
    // The sampler reports zero used memory when no guest estimate is available.
    const hasMemory = Number.isFinite(sample.memUsed) && sample.memUsed > 0 &&
        Number.isFinite(sample.memTotal) && sample.memTotal >= sample.memUsed;
    const rate = (value) => Number.isFinite(value) && value >= 0 ? formatRate(value) : "—";
    const cpuPct = sample.cpu >= 0 && sample.cpu <= 100 ? sample.cpu : null;
    const memoryPct = hasMemory ? sample.memUsed / sample.memTotal * 100 : null;
    return {
        cpu: utilizationText(cpuPct),
        cpuPct,
        memory: hasMemory ? `${sizeText(sample.memUsed * 1024)} / ${sizeText(sample.memTotal * 1024)}` : "—",
        memoryPct,
        read: rate(sample.diskRead),
        write: rate(sample.diskWrite),
    };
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
        ]).then(([nodes, instances, networks, datastores, templates, images]) => {
            if (!this.alive || seq !== this.seq) {
                return;
            }
            const view = this.viewModel({
                nodes, instances, networks, datastores, templates, images,
            });
            this.renderView(view);
            this.loadNodeUtilization(seq);
            this.loadRunningGuestUsage(seq, view.runningGuests, view.guestUsagePartial);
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

    loadNodeUtilization(seq) {
        $(this.id("#dashboard-nodes tr[data-node]")).each((_, element) => {
            const row = $(element);
            if (["disabled", "legacy"].includes(row.attr("data-state"))) {
                return;
            }
            this.api.nodeFacts(row.attr("data-node"), (facts) => {
                if (!this.alive || seq !== this.seq || !facts) {
                    return;
                }
                const cpu = facts.cpu || {};
                const cpuUsage = cpu.utilSampledAt || cpu.utilPercent > 0 ? cpu.utilPercent : null;
                const memoryUsage = memoryUtilization(facts.memory || {});
                const diskUsage = diskUtilization(facts.storage);
                const setCell = (selector, value) => {
                    row.find(selector).text(utilizationText(value))
                        .removeClass("is-ok is-warn is-crit")
                        .addClass(utilizationTone(value));
                };
                setCell("[data-utilization=cpu]", cpuUsage);
                setCell("[data-utilization=memory]", memoryUsage);
                setCell("[data-utilization=disk]", diskUsage);
            }, () => {});
        });
    }

    async loadRunningGuestUsage(seq, guests, partial) {
        if (!guests.length) {
            return;
        }
        const card = $(this.id("#dashboard-guest-usage"));
        const rows = card.find("tbody tr");
        let hasMetrics = false;
        let missingMetrics = partial;
        for (let start = 0; start < guests.length; start += GUEST_USAGE_BATCH_SIZE) {
            await Promise.all(guests.slice(start, start + GUEST_USAGE_BATCH_SIZE).map(async (guest, index) => {
                const response = guest.id && guest.node
                    ? await this.request((done, fail) => this.api.instanceUsage(guest.id, guest.node, done, fail))
                    : null;
                if (!this.alive || seq !== this.seq) {
                    return;
                }
                const values = guestUsageValues(response);
                rows.eq(start + index).find("[data-guest-usage]").each((_, cell) => {
                    const key = cell.getAttribute("data-guest-usage");
                    const value = values[key] || "—";
                    cell.textContent = value;
                    cell.classList.remove("is-ok", "is-warn", "is-crit");
                    const pct = key === "cpu" ? values.cpuPct : key === "memory" ? values.memoryPct : null;
                    const tone = utilizationTone(pct);
                    if (tone) {
                        cell.classList.add(tone);
                    }
                    hasMetrics ||= value !== "—";
                    missingMetrics ||= value === "—";
                });
            }));
            if (!this.alive || seq !== this.seq) {
                return;
            }
        }
        const status = hasMetrics
            ? (missingMetrics ? I18N.i("partial guest usage") : "")
            : I18N.i("statistics unavailable");
        card.find("[data-guest-usage-status]").text(status).toggleClass("d-none", status === "");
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
                stateClass: nodeStateClass(state),
                stateLabel: nodeStateLabel(state),
                running: counter.running,
                total: counter.total,
                version: String((node && node.version && node.version.version) || "—"),
                lastSeen: status.lastSeenAt ? formatShortTime(status.lastSeenAt) : "—",
            };
        });
        const ready = nodes.filter((node) => node.state === "ready").length;
        const allNodesReady = ready > 0 && ready === nodes.length && ready === totalOf(data.nodes) &&
            !data.nodes.metadata?.partial && !data.nodes.metadata?.stale;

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
                label: "nodes", icon: "bi-hdd-rack", href: "#/cluster",
                healthy: allNodesReady,
                value: String(ready), suffix: `/${nodeItems.length}`,
                meta: `${ready} ${I18N.i("ready")} · ${nodeItems.length} ${I18N.i("total")}`,
            },
            {
                label: "guests", icon: "bi-window", href: "#/guests",
                value: String(running.length), suffix: `/${instances.length}`,
                meta: `${running.length} ${I18N.i("running")} · ${instances.length} ${I18N.i("total")}`,
            },
            {
                label: "vcpu", icon: "bi-cpu", href: "#/guests",
                value: String(allocated), suffix: "",
                meta: `${allocatedRunning} ${I18N.i("running")} · ${percent(allocatedRunning, allocated)}%`,
            },
            {
                label: "memory", icon: "bi-stack", href: "#/guests",
                value: sizeText(memory), suffix: "",
                meta: `${sizeText(memoryRunning)} ${I18N.i("running")} · ${percent(memoryRunning, memory)}%`,
            },
            {
                label: "datastores", icon: "bi-hdd-stack", href: "#/datastores",
                value: `${datastorePct}%`, suffix: "",
                meta: `${sizeText(used)} / ${sizeText(capacity)}`,
            },
            {
                label: "networks", icon: "bi-diagram-3", href: "#/networks",
                value: String(activeNetworks), suffix: `/${networkItems.length}`,
                meta: `${activeNetworks} ${I18N.i("active")} · ${networkItems.length} ${I18N.i("total")}`,
            },
            {
                label: "guest templates", icon: "bi-file-earmark-code",
                href: "#/catalog?tab=templates",
                value: String(totalOf(data.templates)), suffix: "",
            },
            {
                label: "registered images", icon: "bi-disc",
                href: "#/catalog?tab=images",
                value: String(totalOf(data.images)), suffix: "",
            },
        ];

        const guestUsagePartial = !data.instances || Boolean(data.instances.metadata?.partial) ||
            totalOf(data.instances) > instances.length;
        const runningGuests = running.map((guest) => ({
            name: guest.name || guest.uuid || "—",
            node: guest.node || "",
            id: guest.uuid || guest.name || "",
            href: guest.node && guest.uuid
                ? `#/guests/${encodeURIComponent(guest.node)}/${encodeURIComponent(guest.uuid)}`
                : "",
        }));
        return {cards, nodes, allNodesReady, runningGuests, guestUsagePartial, datastores};
    }

    renderView(view) {
        $(this.id("#dashboard-body")).html(this.compile(this.bodyTemplate, view));
    }

    get bodyTemplate() {
        return `
        <section class="dash-kpis" aria-label="{{'resources' | i}}">
            {{each cards card}}
            <a class="dash-kpi{{if card.healthy}} is-healthy{{/if}}" href="{{card.href}}">
                <div class="dash-kpi-top">
                    <span class="dash-kpi-icon"><i class="bi {{card.icon}}" aria-hidden="true"></i></span>
                    <span class="dash-kpi-label">{{card.label | i}}</span>
                </div>
                <div class="dash-kpi-value">{{card.value}}{{if card.suffix}}<small class="text-muted ml-1">{{card.suffix}}</small>{{/if}}</div>
                {{if card.meta}}<div class="dash-kpi-meta">{{card.meta}}</div>{{/if}}
            </a>
            {{/each}}
        </section>
        <div class="dash-panels">
            <article id="dashboard-node-health" class="dash-card dash-card-wide{{if allNodesReady}} is-healthy{{/if}}">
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
                            <th>{{'guests' | i}}</th>
                            <th>{{'cpu usage' | i}}</th><th>{{'memory usage' | i}}</th>
                            <th title="{{'node disk usage hint' | i}}">{{'disk usage' | i}}</th>
                            <th>{{'version' | i}}</th>
                            <th>{{'last seen' | i}}</th>
                        </tr></thead>
                        <tbody id="dashboard-nodes">
                        {{if nodes.length === 0}}
                        <tr><td colspan="8" class="text-center text-muted">{{'no data' | i}}</td></tr>
                        {{/if}}
                        {{each nodes node}}
                        <tr data-node="{{node.name}}" data-state="{{node.state}}">
                            <td class="font-weight-bold">{{node.name}}</td>
                            <td>
                                {{if node.state === 'ready'}}<i class="dash-dot up mr-1 align-middle" aria-hidden="true"></i>{{/if}}
                                <span class="{{node.stateClass}}">{{node.stateLabel}}</span>
                            </td>
                            <td>{{node.running}}/{{node.total}}</td>
                            <td class="cell-num" data-utilization="cpu">—</td>
                            <td class="cell-num" data-utilization="memory">—</td>
                            <td class="cell-num" data-utilization="disk">—</td>
                            <td>{{node.version}}</td>
                            <td>{{node.lastSeen}}</td>
                        </tr>
                        {{/each}}
                        </tbody>
                    </table>
                </div>
            </article>
            <article id="dashboard-guest-usage" class="dash-card" aria-labelledby="dashboard-guest-usage-title">
                <div class="dash-card-head">
                    <div class="dash-card-heading">
                        <h2 id="dashboard-guest-usage-title" class="dash-card-title">{{'running guest usage' | i}}</h2>
                    </div>
                </div>
                {{if runningGuests.length}}
                <div class="card-body-tbl">
                    <table class="table table-striped mb-0" aria-labelledby="dashboard-guest-usage-title">
                        <thead><tr>
                            <th scope="col">{{'guest' | i}}</th>
                            <th scope="col">{{'cpu usage' | i}}</th>
                            <th scope="col">{{'memory' | i}}</th>
                            <th scope="col">{{'disk read' | i}}</th>
                            <th scope="col">{{'disk write' | i}}</th>
                        </tr></thead>
                        <tbody>
                        {{each runningGuests guest}}
                        <tr data-node="{{guest.node}}" data-guest="{{guest.id}}">
                            <th scope="row">
                                {{if guest.href}}<a class="text-light" href="{{guest.href}}">{{guest.name}}</a>
                                {{else}}{{guest.name}}{{/if}}
                                {{if guest.node}}<div class="small text-muted">{{guest.node}}</div>{{/if}}
                            </th>
                            <td class="cell-num" data-guest-usage="cpu">—</td>
                            <td class="cell-num" data-guest-usage="memory">—</td>
                            <td class="cell-num" data-guest-usage="read">—</td>
                            <td class="cell-num" data-guest-usage="write">—</td>
                        </tr>
                        {{/each}}
                        </tbody>
                    </table>
                </div>
                <p class="text-muted small mb-0 px-3 py-2" data-guest-usage-status role="status">{{'loading' | i}}</p>
                {{else}}
                <div class="dash-card-body">
                    <p class="text-muted small mb-0">{{(guestUsagePartial ? 'statistics unavailable' : 'no running guests') | i}}</p>
                </div>
                {{/if}}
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
