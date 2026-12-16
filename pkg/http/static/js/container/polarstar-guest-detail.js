import {I18N} from "../lib/i18n.js";
import {Alert} from "../lib/alert.js";
import {Role} from "../lib/role.js";
import {Permission} from "../lib/permission.js";
import {DiagnosticsWid} from "../widget/instance/diagnostics.js";
import {ImageExportWid} from "../widget/instance/imageexport.js";
import {ClusterGuestFactsApi, ClusterBundleApi} from "../api/clusterapi.js";
import {PolarStarPage, stateClass, stateLabel} from "./polarstar-guests.js";

// One guest on one node. The manager already returns the full instance
// (disks, interfaces, graphics) from
// GET /api/v1/cluster/instances/{uuid}?node=<node>, so the page is read-only
// apart from the power and delete actions that the guests table also offers.
//
// The node dashboard's guest page is the reference for the layout: an overview
// with resource tiles and facts, then the device tables. Facts that need a
// node-local endpoint (snapshots, diagnostics, console/WebSSH) are not shown
// yet; the manager can add them once a narrow federation endpoint exists.
export class GuestDetail extends PolarStarPage {
    // {
    //    parent: "#container",
    //    node: "node-a",
    //    uuid: "5f0c...",
    // }
    constructor(props) {
        super(Object.assign({}, props, {
            title: "guest details",
            description: "cluster guest description",
            icon: "bi-window",
            tone: "tone-sky",
            filter: "filter cluster guests",
            loading: "loading",
            empty: "no cluster guests",
            failed: "failed to load cluster guests",
            count: "cluster guests count",
        }));
        this.node = String(props.node || "");
        this.uuid = String(props.uuid || "");
        this.environmentOnly = !Permission.canReadCluster() && Permission.has("env:rw");
        this.instance = null;
        // Bridge/name -> network name for this node. The instance interface
        // only carries the bridge (for a virtual network) or a host device, so
        // the source cell needs the manager's network list to build its link.
        this.networkIndex = new Map();
        this.render();
        this.loading();
    }

    loading() {
        this.title(I18N.i("guest details"));
        $(this.id("#refresh")).off("click").on("click", () => this.refresh());
        this.bindOwnerModal();
        this.diagnosticsWid = new DiagnosticsWid({
            id: this.id("#guest-diagnostics-modal"),
            uuid: this.uuid,
            name: this.uuid,
            factsFactory: () => new ClusterGuestFactsApi(this.node),
            bundleFactory: () => new ClusterBundleApi(this.node),
        });
        this.refresh();
    }

    template() {
        return this.compile(`
        <div id="index">
        <div id="guest-detail" class="card shadow">
            <div class="card-header">
                <div class="row align-items-center">
                    <div class="col-auto mr-2">
                        <a class="btn btn-outline-dark btn-sm" href="#/{{backPage}}">
                            <i class="bi bi-arrow-left" aria-hidden="true"></i>{{backPage | i}}
                        </a>
                    </div>
                    <div class="col-auto mr-auto">
                        <div class="page-head">
                            <span class="page-mark tone-sky"><i class="bi bi-window" aria-hidden="true"></i></span>
                            <span class="page-head-text">
                                <span class="page-head-title" id="guest-title">{{uuid}}</span>
                                <span class="page-head-desc" id="guest-subtitle">{{'guest details' | i}}</span>
                            </span>
                        </div>
                    </div>
                    <div class="col-auto">
                        <span id="guest-state" class="res-state st-unknown">—</span>
                        <button id="refresh" type="button" class="btn btn-outline-dark btn-sm">
                            <i class="bi bi-arrow-clockwise" aria-hidden="true"></i>{{'refresh' | i}}
                        </button>
                    </div>
                </div>
            </div>
            <div id="guest-body" class="card-body"></div>
        </div>
        <div id="confirm-modal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true"></div>
        <div id="guest-diagnostics-modal" class="modal fade detail-modal" tabindex="-1" role="dialog"
             aria-hidden="true"></div>
        <div id="guest-export-modal" class="modal fade detail-modal" tabindex="-1" role="dialog"
             aria-hidden="true"></div>
        ${this.ownerModal()}
        </div>`, {uuid: this.uuid, backPage: this.environmentOnly ? "environments" : "guests"});
    }

    refresh() {
        const seq = ++this.seq;
        this.networkIndex = new Map();
        $(this.id("#guest-state")).attr("class", "res-state st-unknown").text("—");
        $(this.id("#guest-subtitle")).text(I18N.i("guest details"));
        $(this.id("#guest-body")).html(`
            <div class="text-center text-muted py-4">
                <span class="spinner-border spinner-border-sm mr-2" role="status" aria-hidden="true"></span>
                ${I18N.i("loading")}
            </div>`);
        this.api.instance(this.node, this.uuid, (resp) => {
            if (!this.alive || seq !== this.seq) {
                return;
            }
            this.instance = resp || {};
            // Resolve the interface bridges against this node's networks first
            // so the device table renders a link the first time, without a
            // second full render that would drop the usage/snapshot panes.
            this.loadNetworkIndex(seq, () => {
                if (!this.alive || seq !== this.seq) {
                    return;
                }
                this.apply(this.instance);
                this.loadUsage();
                this.loadSnapshots();
            });
        }, (err) => {
            if (!this.alive || seq !== this.seq) {
                return;
            }
            this.renderError(err);
        });
    }

    // loadNetworkIndex builds a bridge/name -> network-name map for this node.
    // The manager serves the aggregate to every signed-in viewer; a failed
    // lookup only leaves the source cells as plain text.
    loadNetworkIndex(seq, done) {
        if (this.environmentOnly) {
            done();
            return;
        }
        this.api.networks((resp) => {
            if (!this.alive || seq !== this.seq) {
                done();
                return;
            }
            const items = (resp && Array.isArray(resp.items)) ? resp.items : [];
            const index = new Map();
            for (const item of items) {
                if (String((item && item.node) || "") !== this.node) {
                    continue;
                }
                const name = String((item && item.name) || "").trim();
                if (!name) {
                    continue;
                }
                index.set(`name\u0000${name}`, name);
                const bridge = String((item && item.bridge) || "").trim();
                if (bridge) {
                    index.set(`bridge\u0000${bridge}`, name);
                }
            }
            this.networkIndex = index;
            done();
        }, () => done());
    }

    // renderError keeps the header and back link; only the body becomes the
    // error card, so a missing guest or unreachable node still has an exit.
    renderError(err) {
        const reason = (err && (err.message || err.statusText)) || I18N.i("failed to load cluster guests");
        $(this.id("#guest-body")).html(this.compile(`
            <div class="alert alert-danger mb-0" role="alert">
                <i class="bi bi-exclamation-triangle" aria-hidden="true"></i>
                {{'failed to load cluster guests' | i}}
                <span class="text-muted small d-block mt-1">{{reason}}</span>
            </div>`, {reason: String(reason)}));
    }

    apply(inst) {
        const state = String(inst.state || "");
        const name = String(inst.name || this.uuid);
        const labels = inst.labels ? Object.entries(inst.labels)
            .map(([key, value]) => `${key}=${value}`).join(", ") : "";
        const disks = Array.isArray(inst.disks) ? inst.disks : [];
        const interfaces = Array.isArray(inst.interfaces) ? inst.interfaces : [];
        const view = Object.assign({}, inst, {
            node: inst.node || this.node,
            name,
            state,
            stateClass: stateClass(state),
            stateLabel: stateLabel(state),
            titleText: inst.title || "—",
            ownerText: inst.owner || "—",
            cpuModeText: inst.cpuMode || "—",
            createdAtText: inst.createdAt || "—",
            labelsText: labels || "—",
            archText: inst.arch || "—",
            typeText: inst.type || "—",
            disks: disks.map((disk) => this.diskRow(disk)),
            interfaces: interfaces.map((item) => this.interfaceRow(item)),
            diskCount: disks.length,
            interfaceCount: interfaces.length,
            canStart: state === "shutoff" || state === "crashed",
            canShutdown: state === "running",
            canReset: state === "running",
            canDestroy: state === "running" || state === "paused",
            canDelete: state === "shutoff",
            canConsole: state === "running" && Array.isArray(inst.graphics) && inst.graphics.length > 0,
        });
        // Environment tokens can operate the verified member. Only cluster
        // writers can change its assignment or export an image.
        const me = String($("hyper").attr("user") || "").trim();
        const guestOwner = !Permission.isToken() && !Role.isAdmin() && me !== "" && String(inst.owner || "") === me;
        view.canOperate = this.writer || this.environmentOnly;
        view.clusterWriter = this.writer;
        view.showConsole = this.writer || (guestOwner && view.canConsole);
        view.showSSH = this.writer || guestOwner || this.environmentOnly;
        // The node proxy accepts an administrator session or a cluster token;
        // a password guest owner cannot read node-local diagnostics yet.
        view.showDiagnostics = this.writer || Permission.has("cluster:r");
        this.title(name);
        $(this.id("#guest-title")).text(name);
        $(this.id("#guest-subtitle")).text(view.titleText === "—" ? this.node : view.titleText);
        $(this.id("#guest-state")).attr("class", `res-state ${view.stateClass}`)
            .attr("data-state", state).text(view.stateLabel);
        $(this.id("#guest-body")).html(this.compile(this.detailTemplate, view));
        if (this.diagnosticsWid) {
            this.diagnosticsWid.setTarget({uuid: this.uuid, name});
        }
        this.setupExport(disks, state, name);
        this.bindActions();
    }

    // setupExport builds the shared export dialog for this guest. The datastore
    // list is the manager aggregate filtered to the owning node, so the dialog
    // never posts a node-local datastore name to the wrong node.
    setupExport(disks, state, name) {
        if (!this.writer) {
            this.exportWid = null;
            return;
        }
        const wid = new ImageExportWid({
            id: this.id("#guest-export-modal"),
            name: name,
            state: state,
            disks: disks,
            datastoresLoader: (done, fail) => {
                this.api.datastores((resp) => {
                    const items = (resp && Array.isArray(resp.items)) ? resp.items : [];
                    done(items.filter((item) => String((item && item.node) || "") === this.node));
                }, fail);
            },
        });
        wid.onsubmit(() => {
            const payload = wid.data();
            if (!payload.name) {
                wid.failed(I18N.i("image name required"));
                return false;
            }
            wid.busy(true);
            this.api.exportInstanceImage(this.uuid, this.node, payload, (image) => {
                if (!this.alive) {
                    return;
                }
                wid.busy(false);
                wid.hide();
                const exported = image && image.name ? String(image.name) : payload.name;
                Alert.success(this.api.tasks, `${I18N.i("image exported")}: ${exported}`);
                document.dispatchEvent(new Event("polarstar:stats"));
            }, (err) => {
                if (!this.alive) {
                    return;
                }
                wid.failed(this.reason(err));
            });
            return false;
        });
        this.exportWid = wid;
    }

    // loadUsage fills the overview CPU/memory meters from the newest sample of
    // the node's guest sampler.
    loadUsage() {
        this.api.instanceUsage(this.uuid, this.node, (resp) => {
            if (!this.alive) {
                return;
            }
            const items = (resp && Array.isArray(resp.items)) ? resp.items : [];
            const usage = items.length > 0 ? items[0] : null;
            const cpuPct = usage ? Math.max(0, Math.min(100, Number(usage.cpu) || 0)) : 0;
            let memPct = 0;
            if (usage && Number(usage.memTotal) > 0) {
                memPct = Math.max(0, Math.min(100, Number(usage.memUsed) / Number(usage.memTotal) * 100));
            }
            $(this.id("#guest-cpu-usage")).text(usage ? `${cpuPct.toFixed(1)}%` : "—");
            // The usage sample carries memory in KiB, so one GiB is 1048576
            // KiB; dividing by 1024 would label MiB as GiB.
            const memUsedGiB = (Number(usage && usage.memUsed) || 0) / 1048576;
            const memTotalGiB = (Number(usage && usage.memTotal) || 0) / 1048576;
            $(this.id("#guest-mem-usage")).text(usage
                ? `${memUsedGiB.toFixed(2)} GiB / ${memTotalGiB.toFixed(2)} GiB`
                : "—");
            let cpuBar = $(this.id("#guest-cpu-meter"));
            cpuBar.attr("class", `res-meter-fill ${cpuPct >= 85 ? "crit" : cpuPct >= 70 ? "warn" : "ok"}`)
                .css("width", `${cpuPct}%`);
            let memBar = $(this.id("#guest-mem-meter"));
            memBar.attr("class", `res-meter-fill ${memPct >= 85 ? "crit" : memPct >= 70 ? "warn" : "ok"}`)
                .css("width", `${memPct}%`);
        }, () => {
            // A failed poll keeps the placeholders.
        });
    }

    // loadSnapshots renders the snapshots tab; the manager forwards this to the
    // node's live libvirt snapshot list.
    loadSnapshots() {
        this.api.instanceSnapshots(this.uuid, this.node, (resp) => {
            if (!this.alive) {
                return;
            }
            const items = (resp && Array.isArray(resp.items)) ? resp.items : [];
            $(this.id("#guest-snapshot-body")).html(this.compile(`
                {{if (items.length === 0)}}
                <tr><td colspan="4" class="text-center text-muted">{{'no snapshots' | i}}</td></tr>
                {{/if}}
                {{each items sn}}
                <tr>
                    <td>{{sn.name}}</td>
                    <td>{{sn.state}}</td>
                    <td>{{if sn.isCurrent}}{{'current' | i}}{{else}}—{{/if}}</td>
                    <td>{{sn.uptime}}</td>
                </tr>
                {{/each}}`, {items: items}));
        }, () => {
            $(this.id("#guest-snapshot-body")).html(
                `<tr><td colspan="4" class="text-center text-muted">${I18N.i("no snapshots")}</td></tr>`);
        });
    }

    // The node dashboard renders a datastore disk as "datastore@01:/file":
    // the store part is a link and the suffix keeps the file name. Mirror that
    // here, deriving the store from /lightstar/datastore/01/<file>.
    datastoreSource(source) {
        const value = String(source || "");
        let match = value.match(/^\/lightstar\/datastore\/([^/]+)(\/.*)?$/);
        if (match) {
            return {store: `datastore@${match[1]}`, suffix: `:${match[2] || "/"}`};
        }
        match = value.match(/^(datastore@[^:/]+)(:.*)?$/);
        if (match) {
            return {store: match[1], suffix: match[2] || ":/"};
        }
        return null;
    }

    networkNameFor(value) {
        const key = String(value || "").trim();
        if (!key) {
            return "";
        }
        return this.networkIndex.get(`name\u0000${key}`) ||
            this.networkIndex.get(`bridge\u0000${key}`) || "";
    }

    // diskRow formats the address the same way the node dashboard shows it:
    // PCI uses bus:slot.func, while drives use bus:target:unit.
    diskRow(disk) {
        let address = "—";
        if (disk.addrType === "pci" && disk.addrBus && disk.addrSlot && disk.addrFunc !== undefined) {
            address = `${disk.addrBus}:${disk.addrSlot}.${disk.addrFunc}`;
        } else if (disk.addrType === "drive" && disk.addrBus && disk.addrTgt && disk.addrUnit) {
            address = `${disk.addrBus}:${disk.addrTgt}:${disk.addrUnit}`;
        }
        // The federation instance detail carries the disk path as its name, so
        // show the file name in the narrow ID column and keep the full path in
        // the source cell only as its title.
        const path = String(disk.name || disk.source || "");
        const name = path ? path.split("/").filter(Boolean).pop() : (disk.seq || "");
        const source = String(disk.source || "");
        const store = this.datastoreSource(source);
        return Object.assign({}, disk, {
            capacityText: disk.volume && disk.volume.capacity ? disk.volume.capacity : 0,
            allocationText: disk.volume && disk.volume.allocation ? disk.volume.allocation : 0,
            addressText: address,
            sourceText: store ? `${store.store}${store.suffix}` : (source || "—"),
            sourceTitle: source || "—",
            sourceStore: store ? store.store : "",
            sourceSuffix: store ? store.suffix : "",
            sourceHref: store && this.node && !this.environmentOnly
                ? `#/datastores/${encodeURIComponent(this.node)}/${encodeURIComponent(store.store)}` : "",
            nameText: name || "—",
        });
    }

    interfaceRow(item) {
        const source = String(item.source || item.network || "");
        // A virtual network interface carries the bridge in source, so resolve
        // it to the network name the detail route addresses. A host device is
        // not a manager network and stays plain text.
        const network = this.networkNameFor(item.network) || this.networkNameFor(source);
        return Object.assign({}, item, {
            idText: item.seq || item.name || item.device || "—",
            macText: item.address || "—",
            ipText: item.ipaddr || item.ipAddr || "—",
            sourceText: source || "—",
            sourceTitle: network && network !== source ? `${source} · ${network}` : (source || "—"),
            sourceHref: network && this.node
                ? `#/networks/${encodeURIComponent(this.node)}/${encodeURIComponent(network)}` : "",
            typeText: item.type || "—",
            modelText: item.model || "—",
            deviceText: item.device || "—",
        });
    }

    get detailTemplate() {
        return `
        <div class="row card-body-hdl">
            {{if canOperate || showConsole || showSSH}}
            <div class="col-auto mr-auto" id="guest-actions">
                {{if canOperate}}
                <button data-action="start" type="button" class="btn btn-outline-dark btn-sm"
                        {{if !canStart}}disabled{{/if}}>
                    <i class="bi bi-play-fill" aria-hidden="true"></i>{{'power on' | i}}
                </button>
                <button data-action="shutdown" type="button" class="btn btn-outline-dark btn-sm"
                        {{if !canShutdown}}disabled{{/if}}>
                    <i class="bi bi-stop-fill" aria-hidden="true"></i>{{'shutdown guest' | i}}
                </button>
                <button data-action="reset" type="button" class="btn btn-outline-dark btn-sm"
                        {{if !canReset}}disabled{{/if}}>
                    <i class="bi bi-arrow-counterclockwise" aria-hidden="true"></i>{{'reset' | i}}
                </button>
                {{if clusterWriter}}
                <button data-action="owner" type="button" class="btn btn-outline-dark btn-sm">
                    <i class="bi bi-person-badge" aria-hidden="true"></i>{{'set owner' | i}}
                </button>
                {{/if}}
                <button data-action="destroy" type="button" class="btn btn-outline-danger btn-sm"
                        {{if !canDestroy}}disabled{{/if}}>
                    <i class="bi bi-x-octagon" aria-hidden="true"></i>{{'force off' | i}}
                </button>
                {{if clusterWriter}}
                <button data-action="export" type="button" class="btn btn-outline-dark btn-sm">
                    <i class="bi bi-box-arrow-up" aria-hidden="true"></i>{{'export image' | i}}
                </button>
                {{/if}}
                <button data-action="delete" type="button" class="btn btn-outline-danger btn-sm"
                        {{if !canDelete}}disabled{{/if}}>
                    <i class="bi bi-trash" aria-hidden="true"></i>{{'delete' | i}}
                </button>
                {{/if}}
                {{if showConsole}}
                <button data-action="console" type="button" class="btn btn-outline-dark btn-sm"
                        {{if !canConsole}}disabled{{/if}}>
                    <i class="bi bi-terminal" aria-hidden="true"></i>{{'console' | i}}
                </button>
                {{/if}}
                {{if showSSH}}
                <button data-action="ssh" type="button" class="btn btn-outline-dark btn-sm">
                    <i class="bi bi-terminal" aria-hidden="true"></i>{{'ssh access' | i}}
                </button>
                {{/if}}
                {{if showDiagnostics}}
                <button data-action="diagnostics" type="button" class="btn btn-outline-dark btn-sm">
                    <i class="bi bi-shield-check" aria-hidden="true"></i>{{'diagnostics' | i}}
                </button>
                {{/if}}
            </div>
            {{/if}}
            <div class="col-auto text-muted">
                <i class="bi bi-hdd-rack" aria-hidden="true"></i>
                {{'node' | i}} <span class="node-name">{{node}}</span>
            </div>
        </div>
        <pre id="guest-ssh-command" class="d-none bg-light p-2 small"></pre>
        <div class="card-tab">
            <ul class="nav nav-pills justify-content-start pb-1 card-header" id="guest-detail-tabs" role="tablist">
                <li class="nav-item" role="presentation">
                    <a class="nav-link active" id="guest-overview-tab" data-toggle="pill" href="#guest-overview"
                       role="tab" aria-controls="guest-overview" aria-selected="true">{{'overview' | i}}</a>
                </li>
                <li class="nav-item" role="presentation">
                    <a class="nav-link" id="guest-disks-tab" data-toggle="pill" href="#guest-disks"
                       role="tab" aria-controls="guest-disks" aria-selected="false">{{'virtual disk' | i}}</a>
                </li>
                <li class="nav-item" role="presentation">
                    <a class="nav-link" id="guest-interfaces-tab" data-toggle="pill" href="#guest-interfaces"
                       role="tab" aria-controls="guest-interfaces" aria-selected="false">{{'network interface' | i}}</a>
                </li>
                <li class="nav-item" role="presentation">
                    <a class="nav-link" id="guest-snapshots-tab" data-toggle="pill" href="#guest-snapshots"
                       role="tab" aria-controls="guest-snapshots" aria-selected="false">{{'snapshots' | i}}</a>
                </li>
            </ul>
            <div class="tab-content" id="guest-detail-content">
                <div class="tab-pane fade show active" id="guest-overview" role="tabpanel"
                     aria-labelledby="guest-overview-tab">
                    <div class="res-overview">
                        <div class="res-head">
                            <span class="res-name" title="{{name}}">{{name}}</span>
                            <span class="res-state {{stateClass}}" data-state="{{state}}">{{stateLabel}}</span>
                        </div>
                        <div class="res-metrics res-metrics-4">
                            <div class="res-metric">
                                <span class="res-metric-label">{{'processor' | i}}</span>
                                <span class="res-metric-value">{{maxCpu}} <small>{{'cores' | i}}</small></span>
                                <span class="res-metric-sub" id="guest-cpu-usage">{{'cpu usage' | i}}</span>
                                <span class="res-meter"><span class="res-meter-fill ok" id="guest-cpu-meter" style="width:0"></span></span>
                            </div>
                            <div class="res-metric">
                                <span class="res-metric-label">{{'memory' | i}}</span>
                                <span class="res-metric-value">{{maxMem | prettyKiB}}</span>
                                <span class="res-metric-sub" id="guest-mem-usage">{{'memory usage' | i}}</span>
                                <span class="res-meter"><span class="res-meter-fill ok" id="guest-mem-meter" style="width:0"></span></span>
                            </div>
                            <div class="res-metric">
                                <span class="res-metric-label">{{'virtual disk' | i}}</span>
                                <span class="res-metric-value">{{diskCount}}</span>
                                <span class="res-metric-sub">{{'network interface' | i}}: {{interfaceCount}}</span>
                            </div>
                            <div class="res-metric">
                                <span class="res-metric-label">{{'arch' | i}}</span>
                                <span class="res-metric-value">{{archText}}</span>
                                <span class="res-metric-sub">{{typeText}}</span>
                            </div>
                        </div>
                        <dl class="res-facts">
                            <div class="res-fact">
                                <dt>{{'uuid' | i}}</dt>
                                <dd class="res-code">{{uuid}}</dd>
                            </div>
                            <div class="res-fact">
                                <dt>{{'owner' | i}}</dt>
                                <dd>{{ownerText}}</dd>
                            </div>
                            <div class="res-fact">
                                <dt>{{'created at' | i}}</dt>
                                <dd>{{createdAtText}}</dd>
                            </div>
                            <div class="res-fact">
                                <dt>{{'title' | i}}</dt>
                                <dd>{{titleText}}</dd>
                            </div>
                            <div class="res-fact">
                                <dt>{{'labels' | i}}</dt>
                                <dd>{{labelsText}}</dd>
                            </div>
                        </dl>
                    </div>
                </div>
                <div class="tab-pane fade" id="guest-disks" role="tabpanel" aria-labelledby="guest-disks-tab">
                    <div class="card-body-tbl">
                        <table class="table table-striped">
                            <thead>
                            <tr>
                                <th>{{'id' | i}}</th>
                                <th>{{'bus' | i}}</th>
                                <th>{{'device' | i}}</th>
                                <th>{{'source' | i}}</th>
                                <th>{{'format' | i}}</th>
                                <th>{{'capacity' | i}}</th>
                                <th>{{'allocation' | i}}</th>
                                <th>{{'address' | i}}</th>
                            </tr>
                            </thead>
                            <tbody>
                            {{if disks.length === 0}}
                            <tr><td colspan="8" class="text-center text-muted">{{'no disks' | i}}</td></tr>
                            {{/if}}
                            {{each disks disk}}
                            <tr class="js-row">
                                <td class="text-truncate" title="{{disk.nameText}}">{{disk.nameText}}</td>
                                <td>{{disk.bus}}</td>
                                <td>{{disk.device}}</td>
                                <td class="text-truncate" title="{{disk.sourceTitle}}">
                                    {{if disk.sourceHref}}<a href="{{disk.sourceHref}}">{{disk.sourceStore}}</a><span>{{disk.sourceSuffix}}</span>{{else}}{{disk.sourceText}}{{/if}}
                                </td>
                                <td>{{disk.format}}</td>
                                <td>{{if disk.capacityText}}{{disk.capacityText | prettyByte}}{{else}}—{{/if}}</td>
                                <td>{{if disk.allocationText}}{{disk.allocationText | prettyByte}}{{else}}—{{/if}}</td>
                                <td>{{disk.addressText}}</td>
                            </tr>
                            {{/each}}
                            </tbody>
                        </table>
                    </div>
                </div>
                <div class="tab-pane fade" id="guest-interfaces" role="tabpanel"
                     aria-labelledby="guest-interfaces-tab">
                    <div class="card-body-tbl">
                        <table class="table table-striped">
                            <thead>
                            <tr>
                                <th>{{'id' | i}}</th>
                                <th>{{'model' | i}}</th>
                                <th>{{'device' | i}}</th>
                                <th>{{'mac' | i}}</th>
                                <th>{{'ip address' | i}}</th>
                                <th>{{'source' | i}}</th>
                                <th>{{'type' | i}}</th>
                            </tr>
                            </thead>
                            <tbody>
                            {{if interfaces.length === 0}}
                            <tr><td colspan="7" class="text-center text-muted">{{'no network interfaces' | i}}</td></tr>
                            {{/if}}
                            {{each interfaces item}}
                            <tr class="js-row">
                                <td>{{item.idText}}</td>
                                <td>{{item.modelText}}</td>
                                <td>{{item.deviceText}}</td>
                                <td class="res-code">{{item.macText}}</td>
                                <td>{{item.ipText}}</td>
                                <td title="{{item.sourceTitle}}">
                                    {{if item.sourceHref}}<a href="{{item.sourceHref}}">{{item.sourceText}}</a>{{else}}{{item.sourceText}}{{/if}}
                                </td>
                                <td>{{item.typeText}}</td>
                            </tr>
                            {{/each}}
                            </tbody>
                        </table>
                    </div>
                </div>
                <div class="tab-pane fade" id="guest-snapshots" role="tabpanel"
                     aria-labelledby="guest-snapshots-tab">
                    <div class="card-body-tbl">
                        <table class="table table-striped">
                            <thead>
                            <tr>
                                <th>{{'name' | i}}</th>
                                <th>{{'state' | i}}</th>
                                <th>{{'current' | i}}</th>
                                <th>{{'uptime' | i}}</th>
                            </tr>
                            </thead>
                            <tbody id="guest-snapshot-body">
                            <tr><td colspan="4" class="text-center text-muted">{{'loading' | i}}</td></tr>
                            </tbody>
                        </table>
                    </div>
                </div>
            </div>
        </div>`;
    }

    bindActions() {
        $(this.id("#guest-actions"))
            .off("click.polarstar", "[data-action]")
            .on("click.polarstar", "[data-action]", (e) => {
                e.preventDefault();
                this.onAction($(e.currentTarget));
            });
    }

    openDiagnostics() {
        if (!this.diagnosticsWid) {
            return;
        }
        this.openModal($(this.id("#guest-diagnostics-modal")));
    }

    // openConsole opens the shared noVNC page on the manager and points its
    // WebSocket path at the authenticating cluster proxy.
    openConsole() {
        const graphics = (this.instance && Array.isArray(this.instance.graphics)
            && this.instance.graphics.length > 0) ? this.instance.graphics[0] : null;
        if (!graphics) {
            Alert.danger(this.api.tasks, I18N.i("ssh access unavailable"));
            return;
        }
        const query = new URLSearchParams({
            node: this.node,
            id: this.uuid,
            type: graphics.type || "vnc",
            path: `api/v1/nodes/${encodeURIComponent(this.node)}/proxy/ext/ws/graphics`,
            title: String(this.instance.name || this.uuid),
        });
        if (graphics.password) {
            query.set("password", graphics.password);
        }
        window.open(`/ui/console?${query.toString()}`, "_blank", "noopener");
    }

    // openSSH resolves the node-computed SSH target, then opens the shared
    // WebSSH page with node=<name> so its socket also goes through the proxy.
    openSSH() {
        this.api.instanceSSH(this.uuid, this.node, (info) => {
            if (!this.alive) {
                return;
            }
            const host = info && (info.host || info.ip);
            if (!host) {
                Alert.danger(this.api.tasks, I18N.i("ssh access unavailable"));
                return;
            }
            const port = Number(info.port) > 0 ? Number(info.port) : 22;
            if (this.environmentOnly) {
                const user = info.user ? `${info.user}@` : "";
                $(this.id("#guest-ssh-command")).removeClass("d-none")
                    .text(info.command || `ssh -p ${port} ${user}${host}`);
                return;
            }
            const target = `${host}:${port}`;
            const query = new URLSearchParams({target, node: this.node});
            if (info.user) {
                query.set("user", info.user);
            }
            window.open(`/static/sshy/index.html?${query.toString()}`, "_blank", "noopener");
        }, (err) => {
            if (this.alive) {
                Alert.danger(this.api.tasks, this.reason(err));
            }
        });
    }

    openExport() {
        if (!this.exportWid) {
            return;
        }
        this.openModal($(this.id("#guest-export-modal")));
    }

    onAction(button) {
        const action = String(button.attr("data-action") || "");
        if (!action || button.prop("disabled")) {
            return;
        }
        if (this.environmentOnly && !["start", "shutdown", "reset", "destroy", "delete", "ssh"].includes(action)) {
            return;
        }
        if (!this.writer && !this.environmentOnly && !["console", "ssh", "diagnostics"].includes(action)) {
            return;
        }
        const name = this.instance && this.instance.name ? String(this.instance.name) : this.uuid;
        if (action === "export") {
            this.openExport();
            return;
        }
        if (action === "owner") {
            const inst = this.instance || {};
            this.openOwnerModal({
                node: this.node,
                uuid: this.uuid,
                name: inst.name || this.uuid,
                owner: inst.owner || "",
            });
            return;
        }
        if (action === "console") {
            this.openConsole();
            return;
        }
        if (action === "ssh") {
            this.openSSH();
            return;
        }
        if (action === "diagnostics") {
            this.openDiagnostics();
            return;
        }
        if (action === "delete") {
            this.confirm({title: "remove", prompt: "remove guest", name}, () => {
                this.api.deleteInstance(this.uuid, this.node, () => {
                    Alert.success(this.api.tasks, I18N.i("action completed"));
                    document.dispatchEvent(new Event("polarstar:stats"));
                    window.location.hash = this.environmentOnly ? "#/environments" : "#/guests";
                }, (err) => {
                    Alert.danger(this.api.tasks, this.reason(err));
                });
            });
            return;
        }
        this.perform((done, fail) => {
            this.api.instanceAction(this.uuid, this.node, action, done, fail);
        });
    }
}
