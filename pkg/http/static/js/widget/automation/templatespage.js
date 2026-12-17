import {architectureLabel} from "../../lib/architecture.js";
import {AutomationPage} from "./page.js";
import {I18N} from "../../lib/i18n.js";
import {Option} from "../option.js";
import {FormModalWid} from "../form/formmodal.js";
import {BridgeApi} from "../../api/bridgeapi.js";
import {TemplateCatalogApi, ImageCatalogApi, InstanceCreateApi} from "../../api/automationapi.js";
import {TemplateInstantiateWid} from "./templateinstantiate.js";
import {Location} from "../../lib/location.js";
import {Utils} from "../../lib/utils.js";

const maxTemplateInterfaces = 8;

class TemplateCreateWid extends FormModalWid {
    constructor(props) {
        super(props);
        this.bridges = [];
        this.render();
        this.loading();
        this.networkRows = this.view.find("[data-template-networks]");
        this.addNetworkButton = this.view.find("[data-add-network]");
        this.addNetworkButton.on("click", () => this.addNetwork().focus());
        this.networkRows.on("click", "[data-remove-network]", (e) => {
            const row = $(e.currentTarget).closest("[data-network-row]");
            const nextRow = row.next().length ? row.next() : row.prev();
            row.remove();
            this.updateNetworkActions();
            nextRow.find("select").focus();
        });
        this.addNetwork();
    }

    reset(images, bridges) {
        this.bridges = Array.isArray(bridges) ? bridges : [];
        this.networkRows.empty();
        this.addNetwork();
        const selector = this.view.find("select[name='image']");
        selector.empty();
        for (const image of Array.isArray(images) ? images : []) {
            selector.append(new window.Option(architectureLabel(image.name, image.arch), image.name));
        }
        const form = this.view.find("form")[0];
        if (form && typeof form.reset === "function") {
            form.reset();
        }
        if (selector.find("option").length === 0) {
            selector.append(Option(I18N.i("no registered images"), ""));
        }
    }

    addNetwork() {
        const row = $(this.compile(`
            <div class="col-12 col-md-6 mb-2" data-network-row>
                <div class="input-group input-group-sm">
                    <select class="form-control" name="network" aria-label="{{'network interface' | i}}"></select>
                    <div class="input-group-append">
                        <button type="button" class="btn btn-outline-danger" data-remove-network
                                title="{{'remove network interface' | i}}" aria-label="{{'remove network interface' | i}}">
                            <i class="bi bi-x-lg" aria-hidden="true"></i>
                        </button>
                    </div>
                </div>
            </div>`));
        const selector = row.find("select");
        const bridges = this.bridges.length ? this.bridges : [{name: "virbr0"}];
        for (const bridge of bridges) {
            const label = bridge.network ? `${bridge.network} #${bridge.name}` : bridge.name;
            selector.append($("<option>").val(bridge.name).text(label));
        }
        this.networkRows.append(row);
        this.updateNetworkActions();
        return selector;
    }

    updateNetworkActions() {
        const count = this.networkRows.children().length;
        this.addNetworkButton.prop("disabled", count >= maxTemplateInterfaces);
        this.networkRows.find("[data-remove-network]").prop("disabled", count <= 1);
    }

    data() {
        const values = {};
        const interfaces = [];
        this.view.find("form").serializeArray().forEach((item) => {
            if (item.name === "network") {
                interfaces.push({source: item.value, model: "virtio"});
            } else {
                values[item.name] = item.value;
            }
        });
        // The form asks for GB; the API stores memory in MiB and the minimum
        // disk as a "<n><unit>" string whose unit defaults to GiB.
        const memG = parseFloat(values.defaultMem);
        const diskValue = parseFloat(values.minDisk);
        const diskUnit = ["GiB", "MiB", "TiB"].includes(values.minDiskUnit) ? values.minDiskUnit : "GiB";
        return {
            name: (values.name || "").trim(),
            image: values.image || "",
            interfaces: interfaces,
            version: (values.version || "v1").trim(),
            defaultCpu: parseInt(values.defaultCpu || "2", 10),
            defaultMem: Number.isFinite(memG) && memG > 0 ? Math.round(memG * 1024) : 2048,
            defaultUser: (values.defaultUser || "").trim(),
            osFamily: values.osFamily || "",
            minDisk: Number.isFinite(diskValue) && diskValue > 0 ? `${diskValue}${diskUnit}` : "",
            protected: values.protected === "on",
        };
    }

    template() {
        return this.compile(`
        <div class="modal-dialog modal-dialog-centered create-modal create-modal-scrollable modal-lg" role="document">
        <div class="modal-content">
            <div class="modal-header">
                <h7 class="page-head">
                    <span class="page-mark tone-sky"><i class="bi bi-file-earmark-code" aria-hidden="true"></i></span>
                    <span class="page-head-text">
                        <span class="page-head-title">{{'new guest template' | i}}</span>
                    </span>
                </h7>
            </div>
            <div class="modal-body">
                <form>
                <section class="card" aria-labelledby="tplBasicsHeading">
                    <h2 class="card-header" id="tplBasicsHeading">{{'template basics' | i}}</h2>
                    <div class="card-body">
                <div class="form-row">
                    <div class="form-group col-12 col-md-6">
                        <label for="templateName" class="col-form-label-sm">{{'template name' | i}}</label>
                        <input type="text" class="form-control form-control-sm" id="templateName"
                               name="name" value="" placeholder="ubuntu-24.04"/>
                    </div>
                    <div class="form-group col-12 col-md-6">
                        <label for="templateImage" class="col-form-label-sm">{{'image' | i}}</label>
                        <select class="select-lg" id="templateImage" name="image"></select>
                    </div>
                    <div class="form-group col-12 col-md-4">
                        <label for="templateVersion" class="col-form-label-sm">{{'version' | i}}</label>
                        <input type="text" class="form-control form-control-sm" id="templateVersion"
                               name="version" value="v1"/>
                    </div>
                </div>
                    </div>
                </section>
                <section class="card" aria-labelledby="tplDefaultsHeading">
                    <h2 class="card-header" id="tplDefaultsHeading">{{'default resources' | i}}</h2>
                    <div class="card-body">
                <div class="form-row">
                    <div class="form-group col-12 col-md-4">
                        <label for="templateCpu" class="col-form-label-sm">{{'cpu' | i}}</label>
                        <input type="number" min="1" class="form-control form-control-sm" id="templateCpu"
                               name="defaultCpu" value="2"/>
                    </div>
                    <div class="form-group col-12 col-md-4">
                        <label for="templateMem" class="col-form-label-sm">{{'memory' | i}} (G)</label>
                        <input type="number" min="1" step="1" class="form-control form-control-sm" id="templateMem"
                               name="defaultMem" value="2"/>
                    </div>
                    <div class="form-group col-12 col-md-4">
                        <label for="templateUser" class="col-form-label-sm">{{'initial user' | i}}</label>
                        <input type="text" class="form-control form-control-sm" id="templateUser"
                               name="defaultUser" value="" placeholder="ubuntu"/>
                    </div>
                    <div class="form-group col-12 col-md-4">
                        <label for="templateFamily" class="col-form-label-sm">{{'operating system' | i}}</label>
                        <select class="select-lg" id="templateFamily" name="osFamily">
                            <option value="linux" selected>Linux</option>
                            <option value="ubuntu">Ubuntu</option>
                            <option value="debian">Debian</option>
                            <option value="centos">CentOS</option>
                            <option value="windows">Windows</option>
                            <option value="other">Other</option>
                        </select>
                    </div>
                    <div class="form-group col-12 col-md-4">
                        <label for="templateMinDisk" class="col-form-label-sm">{{'minimum disk' | i}}</label>
                        <div class="input-group">
                            <input type="number" min="1" step="1" class="form-control form-control-sm" id="templateMinDisk"
                                   name="minDisk" value="10" placeholder="10"/>
                            <select class="select-twice-md" name="minDiskUnit" aria-label="{{'disk unit' | i}}">
                                <option value="GiB" selected>GiB</option>
                                <option value="MiB">MiB</option>
                                <option value="TiB">TiB</option>
                            </select>
                        </div>
                    </div>
                </div>
                    </div>
                </section>
                <section class="card" aria-labelledby="tplNetworksHeading">
                    <h2 class="card-header" id="tplNetworksHeading">{{'network interfaces' | i}}</h2>
                    <div class="card-body">
                    <div class="form-group col-12">
                        <div class="d-flex flex-wrap align-items-center justify-content-between mb-2">
                            <span id="templateNetworksLabel" class="col-form-label-sm">{{'network interfaces' | i}}</span>
                            <button type="button" class="btn btn-outline-info btn-sm" data-add-network>
                                <i class="bi bi-plus-lg" aria-hidden="true"></i>{{'add network interface' | i}}
                            </button>
                        </div>
                        <div class="form-row" data-template-networks role="group" aria-labelledby="templateNetworksLabel"></div>
                    </div>
                    <div class="form-group col-12">
                        <label class="d-inline-flex align-items-center mb-0" for="templateProtected">
                            <input type="checkbox" class="mr-2" id="templateProtected" name="protected">
                            <span>{{'protected template' | i}}</span>
                        </label>
                    </div>
                    </div>
                </section>
                </form>
            </div>
            <div class="modal-footer">
                <button type="button" name="cancel-btn" class="btn btn-outline-dark btn-sm">
                    <i class="bi bi-x-lg" aria-hidden="true"></i>{{'cancel' | i}}
                </button>
                <button type="button" name="finish-btn" class="btn btn-outline-success btn-sm">
                    <i class="bi bi-check-lg" aria-hidden="true"></i>{{'create' | i}}
                </button>
            </div>
        </div>
        </div>`);
    }
}

export class TemplatesPage extends AutomationPage {
    constructor(props) {
        super(props);
        this.columns = 9;
        this.api = new TemplateCatalogApi();
        this.images = [];
        this.items = [];
        this.render();
        this.loading();
    }

    template() {
        return this.layout({
            icon: "bi-file-earmark-code",
            title: I18N.i("guest templates"),
            description: I18N.i("template description"),
            createLabel: this.can("template:rw") ? I18N.i("new guest template") : "",
            head: `
                <th>${I18N.i("name")}</th>
                <th>${I18N.i("version")}</th>
                <th>${I18N.i("image")}</th>
                <th>${I18N.i("initial user")}</th>
                <th>${I18N.i("cpu")}</th>
                <th>${I18N.i("memory")}</th>
                <th>${I18N.i("network")}</th>
                <th>${I18N.i("protected")}</th>`,
            table: {columns: this.columns},
            modals: `<div id="instantiateModal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true"></div>`,
        });
    }

    tableActions() {
        const actions = [];
        if (this.can("instance:rw")) {
            actions.push({
                label: "instantiate template",
                icon: "bi-plus-lg",
                enabled: (items) => items.length === 1,
                run: ([item]) => this.instantiate(item.name),
            });
        }
        if (this.can("template:rw")) {
            actions.push(this.removalAction({success: "template deleted", canForce: true, divider: true}));
        }
        return actions;
    }

    loading() {
        this.createWid = new TemplateCreateWid({id: this.createModal});
        this.createWid.onsubmit(() => {
            const data = this.createWid.data();
            if (!data.name) {
                this.fail(null, I18N.i("template name required"));
                return;
            }
            if (!data.image) {
                this.fail(null, I18N.i("image required"));
                return;
            }
            this.api.create(data, () => {
                this.createWid.hide();
                this.done(I18N.i("template created"));
                this.refresh();
            }, (e, reason) => this.fail(e, reason));
        });
        this.q("#refresh").on("click", () => this.refresh());
        this.refresh();
    }

    refresh() {
        this.renderRows(this.loadingRow(this.columns));
        new ImageCatalogApi().list((resp) => {
            this.images = (resp && resp.items) || [];
            // Only template writers need the bridge list for the create dialog;
            // read-only automation identities must not probe the admin-only
            // /api/bridge endpoint (the failed request would surface a toast).
            this.createWid.reset(this.images, []);
            if (this.can("template:rw")) {
                new BridgeApi({silent: true}).list((bridges) => {
                    this.bridges = (bridges && bridges.resp) || [];
                    this.createWid.reset(this.images, this.bridges);
                }, () => this.createWid.reset(this.images, []));
            }
            this.api.list((list) => {
                this.items = (list && list.items) || [];
                this.renderTable();
            }, (e, reason) => {
                this.renderRows(this.emptyRow(this.columns, I18N.i("load templates failed")));
                this.fail(e, reason);
            });
        }, () => {
            this.api.list((list) => {
                this.items = (list && list.items) || [];
                this.renderTable();
            }, (e, reason) => {
                this.renderRows(this.emptyRow(this.columns, I18N.i("load templates failed")));
                this.fail(e, reason);
            });
        });
    }

    detailTitle() {
        return I18N.i("template details");
    }

    // Offer the same flow as Actions → Instantiate Template directly from the
    // detail dialog, so a template can be instantiated without closing it first.
    // Read-only automation identities still get the plain detail dialog.
    detailActions(item) {
        if (!this.can("instance:rw")) {
            return [];
        }
        return [
            {
                label: "create a instance",
                icon: "bi-plus-lg",
                tone: "success",
                run: () => this.instantiate(item.name),
            },
        ];
    }

    detailFields(item) {
        const networks = (item.interfaces || []).map((nic) => nic.source).filter(Boolean);
        return [
            ["name", this.esc(item.name)],
            ["version", this.esc(item.version || "v1")],
            ["image", this.esc(item.image)],
            ["arch", this.esc(item.arch || "—")],
            ["operating system", this.esc(item.osFamily || "-")],
            ["initial user", this.esc(item.defaultUser || "-")],
            ["cpu", this.esc(item.defaultCpu || 0)],
            ["memory", this.esc(Utils.memInG(item.defaultMem))],
            ["minimum disk", this.esc(Utils.diskInG(item.minDisk) || "-")],
            ["network interfaces", networks.length
                ? networks.map((source) => `<code>${this.esc(source)}</code>`).join(", ") : "-"],
            ["protected", item.protected
                ? `<span class="badge badge-warning">${I18N.i("protected")}</span>` : "-"],
            ["created", this.timestamp(item.createdAt) || "-"],
        ];
    }

    renderTable() {
        if (this.items.length === 0) {
            this.renderRows(this.emptyRow(this.columns, I18N.i("no guest templates")));
            return;
        }
        let html = "";
        for (const [index, item] of this.items.entries()) {
            const networkSources = (item.interfaces || []).map((nic) => nic.source).filter(Boolean).join(", ");
            html += `
            <tr data-detail="${index}">
                ${this.rowSelection(index, item.name)}
                <td class="font-weight-bold">${this.esc(item.name)}</td>
                <td>${this.esc(item.version || "v1")}</td>
                <td>${this.esc(architectureLabel(item.image, item.arch))}</td>
                <td>${this.esc(item.defaultUser || "-")}</td>
                <td>${this.esc(item.defaultCpu || 0)}</td>
                <td>${this.esc(Utils.memInG(item.defaultMem))}</td>
                <td>${this.esc(networkSources || "-")}</td>
                <td>${item.protected ? `<span class="badge badge-warning">${I18N.i("protected")}</span>` : "-"}</td>
            </tr>`;
        }
        this.renderRows(html);
    }

    // Template instantiation uses its own dialog, not the generic Create Guest
    // wizard: template/image/CPU/memory are fixed by the template. Creation
    // runs as a background task so the Dashboard can follow progress and the
    // stored task keeps the result (including a failed libvirt create).
    instantiate(name) {
        const template = this.items.find((item) => item.name === name);
        if (!template) {
            return;
        }
        const modal = this.parent + " #instantiateModal";
        const wid = new TemplateInstantiateWid({id: modal, template: template});
        // Keep the dialog open until the task is accepted so validation and
        // service errors stay next to the form.
        wid.onsubmit(() => {
            if (wid.pending) {
                return false;
            }
            const data = wid.data();
            if (!data.name) {
                wid.showError(I18N.i("guest name required"));
                return false;
            }
            wid.showError("");
            wid.setBusy(true);
            const sshKeys = String(data.sshKeys || "").split(/\r?\n/)
                .map((key) => key.trim()).filter(Boolean);
            new InstanceCreateApi().createAsync({
                name: data.name,
                template: data.template,
                clone: data.clone,
                cloudInit: {hostname: data.hostname, user: data.cloudUser, sshKeys: sshKeys},
            }, (resp) => {
                wid.setBusy(false);
                if (!this.view[0].isConnected) return;
                const taskId = resp && resp.taskId;
                if (taskId) {
                    // Open the task before leaving the tab, like New Environment.
                    this.q("#instantiateModal").one("hidden.bs.modal.instantiate", () => {
                        const query = new URLSearchParams(Location.query());
                        query.set("tab", "tasks");
                        query.set("task", taskId);
                        Location.href("#/automation?" + query.toString());
                    });
                    this.done(I18N.i("guest creation task started"));
                }
                wid.hide();
                if (!taskId) {
                    this.refresh();
                }
            }, (e, reason) => {
                wid.setBusy(false);
                wid.showError(reason || I18N.i("request failed"));
            });
            return false;
        });
        this.q("#instantiateModal").modal("show");
    }
}
