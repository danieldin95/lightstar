import {AutomationPage} from "./page.js";
import {I18N} from "../../lib/i18n.js";
import {Option} from "../option.js";
import {FormModalWid} from "../form/formmodal.js";
import {BridgeApi} from "../../api/bridgeapi.js";
import {TemplateCatalogApi, ImageCatalogApi} from "../../api/automationapi.js";
import {TemplateInstantiateWid} from "./templateinstantiate.js";
import {InstanceApi} from "../../api/instanceapi.js";

class TemplateCreateWid extends FormModalWid {
    constructor(props) {
        super(props);
        this.images = [];
        this.bridges = [];
        this.render();
        this.loading();
    }

    reset(images, bridges) {
        this.images = Array.isArray(images) ? images : [];
        this.bridges = Array.isArray(bridges) ? bridges : [];
        const bridgeSelector = this.view.find("select[name='network']");
        bridgeSelector.empty();
        for (const bridge of this.bridges) {
            bridgeSelector.append(Option(bridge.network ? `${bridge.network} #${bridge.name}` : bridge.name, bridge.name));
        }
        if (bridgeSelector.find("option").length === 0) {
            bridgeSelector.append(Option("virbr0", "virbr0"));
        }
        const selector = this.view.find("select[name='image']");
        selector.empty();
        for (const image of this.images) {
            selector.append(Option(image.name, image.name));
        }
        const form = this.view.find("form")[0];
        if (form && typeof form.reset === "function") {
            form.reset();
        }
        if (selector.find("option").length === 0) {
            selector.append(Option(I18N.i("no registered images"), ""));
        }
    }

    data() {
        const values = {};
        this.view.find("form").serializeArray().forEach((item) => {
            values[item.name] = item.value;
        });
        const network = (values.network || "").trim();
        return {
            name: (values.name || "").trim(),
            image: values.image || "",
            interfaces: network ? [{source: network, model: "virtio"}] : [],
            version: (values.version || "v1").trim(),
            defaultCpu: parseInt(values.defaultCpu || "2", 10),
            defaultMem: parseInt(values.defaultMem || "2048", 10),
            defaultUser: (values.defaultUser || "").trim(),
            osFamily: values.osFamily || "",
            minDisk: (values.minDisk || "").trim(),
            protected: values.protected === "on",
        };
    }

    template() {
        return this.compile(`
        <div class="modal-dialog modal-dialog-centered modal-lg" role="document">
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
                    <div class="form-group col-12 col-md-4">
                        <label for="templateCpu" class="col-form-label-sm">{{'cpu' | i}}</label>
                        <input type="number" min="1" class="form-control form-control-sm" id="templateCpu"
                               name="defaultCpu" value="2"/>
                    </div>
                    <div class="form-group col-12 col-md-4">
                        <label for="templateMem" class="col-form-label-sm">{{'memory' | i}} (MiB)</label>
                        <input type="number" min="128" class="form-control form-control-sm" id="templateMem"
                               name="defaultMem" value="2048"/>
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
                        <input type="text" class="form-control form-control-sm" id="templateMinDisk"
                               name="minDisk" value="" placeholder="10GiB"/>
                    </div>
                    <div class="form-group col-12 col-md-4">
                        <label for="templateNetwork" class="col-form-label-sm">{{'network interface' | i}}</label>
                        <select class="select-lg" id="templateNetwork" name="network"></select>
                    </div>
                    <div class="form-group col-12">
                        <label class="d-inline-flex align-items-center mb-0" for="templateProtected">
                            <input type="checkbox" class="mr-2" id="templateProtected" name="protected">
                            <span>{{'protected template' | i}}</span>
                        </label>
                    </div>
                </div>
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
            createLabel: I18N.i("new guest template"),
            head: `
                <th>${I18N.i("name")}</th>
                <th>${I18N.i("version")}</th>
                <th>${I18N.i("image")}</th>
                <th>${I18N.i("initial user")}</th>
                <th>${I18N.i("cpu")}</th>
                <th>${I18N.i("memory")}</th>
                <th>${I18N.i("network")}</th>
                <th>${I18N.i("protected")}</th>
                <th class="text-right">${I18N.i("actions")}</th>`,
            table: {columns: this.columns},
            modals: `<div id="instantiateModal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true"></div>`,
        });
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
            new BridgeApi().list((bridges) => {
                this.bridges = (bridges && bridges.resp) || [];
                this.createWid.reset(this.images, this.bridges);
            }, () => this.createWid.reset(this.images, []));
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

    renderTable() {
        if (this.items.length === 0) {
            this.renderRows(this.emptyRow(this.columns, I18N.i("no guest templates")));
            return;
        }
        let html = "";
        for (const item of this.items) {
            html += `
            <tr>
                <td class="font-weight-bold">${item.name}</td>
                <td>${item.version || "v1"}</td>
                <td>${item.image}</td>
                <td>${item.defaultUser || "-"}</td>
                <td>${item.defaultCpu || 0}</td>
                <td>${item.defaultMem || 0} MiB</td>
                <td>${(item.interfaces && item.interfaces[0] && item.interfaces[0].source) || "-"}</td>
                <td>${item.protected ? `<span class="badge badge-warning">${I18N.i("protected")}</span>` : "-"}</td>
                <td class="text-right">
                    <button type="button" class="btn btn-outline-info btn-sm" data-instantiate="${item.name}"
                            title="${I18N.i("instantiate template")}"><i class="bi bi-plus-lg" aria-hidden="true"></i></button>
                    <button type="button" class="btn btn-outline-danger btn-sm" data-delete="${item.name}"
                            title="${I18N.i("delete")}"><i class="bi bi-trash" aria-hidden="true"></i></button>
                </td>
            </tr>`;
        }
        this.renderRows(html);
        this.q("[data-delete]").off("click").on("click", (e) => {
            const name = $(e.currentTarget).attr("data-delete");
            this.confirmRemove(name, () => this.remove(name, false));
        });
        this.q("[data-instantiate]").off("click").on("click", (e) => {
            this.instantiate($(e.currentTarget).attr("data-instantiate"));
        });
    }

    // Template instantiation uses its own dialog, not the generic Create Guest
    // wizard: template/image/CPU/memory are fixed by the template.
    instantiate(name) {
        const template = this.items.find((item) => item.name === name);
        if (!template) {
            return;
        }
        const modal = this.parent + " #instantiateModal";
        const wid = new TemplateInstantiateWid({id: modal, template: template});
        wid.onsubmit(() => {
            const data = wid.data();
            if (!data.name) {
                this.fail(null, I18N.i("guest name required"));
                return;
            }
            wid.hide();
            new InstanceApi().create(data);
        });
        this.q("#instantiateModal").modal("show");
    }

    remove(name, force) {
        this.api.remove(name, force, () => {
            this.done(I18N.i("template deleted"));
            this.refresh();
        }, (e, reason) => {
            if (!force) {
                // Protected or in-use templates need an explicit second step.
                this.confirmForce(name, () => this.remove(name, true));
                return;
            }
            this.fail(e, reason);
        });
    }
}
