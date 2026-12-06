import {AutomationPage} from "./page.js";
import {I18N} from "../../lib/i18n.js";
import {Option} from "../option.js";
import {FormModalWid} from "../form/formmodal.js";
import {ImageCatalogApi} from "../../api/automationapi.js";
import {DataStoreApi} from "../../api/datastoresapi.js";

class ImageRegisterWid extends FormModalWid {
    constructor(props) {
        super(props);
        this.datastores = [];
        this.render();
        this.loading();
    }

    reset(datastores) {
        this.datastores = Array.isArray(datastores) ? datastores : [];
        const selector = this.view.find("select[name='datastore']");
        selector.empty();
        for (const store of this.datastores) {
            selector.append(Option(store.name, store.name));
        }
        if (selector.find("option").length === 0) {
            selector.append(Option(I18N.i("no datastores"), "datastore@01"));
        }
        const form = this.view.find("form")[0];
        if (form && typeof form.reset === "function") {
            form.reset();
        }
    }

    data() {
        const values = {};
        this.view.find("form").serializeArray().forEach((item) => {
            values[item.name] = item.value;
        });
        return {
            name: (values.name || "").trim(),
            datastore: values.datastore || "",
            file: (values.file || "").trim(),
            osFamily: values.osFamily || "",
            defaultUser: (values.defaultUser || "").trim(),
            sha256: (values.sha256 || "").trim(),
        };
    }

    template() {
        return this.compile(`
        <div class="modal-dialog modal-dialog-centered modal-lg" role="document">
        <div class="modal-content">
            <div class="modal-header">
                <h7 class="page-head">
                    <span class="page-mark tone-sky"><i class="bi bi-disc" aria-hidden="true"></i></span>
                    <span class="page-head-text">
                        <span class="page-head-title">{{'register an image' | i}}</span>
                    </span>
                </h7>
            </div>
            <div class="modal-body">
                <form>
                <div class="form-row">
                    <div class="form-group col-12 col-md-6">
                        <label for="imageName" class="col-form-label-sm">{{'image name' | i}}</label>
                        <input type="text" class="form-control form-control-sm" id="imageName"
                               name="name" value="" placeholder="ubuntu-24.04"/>
                    </div>
                    <div class="form-group col-12 col-md-6">
                        <label for="imageDatastore" class="col-form-label-sm">{{'datastore' | i}}</label>
                        <select class="select-lg" id="imageDatastore" name="datastore"></select>
                    </div>
                    <div class="form-group col-12 col-md-8">
                        <label for="imageFile" class="col-form-label-sm">{{'file' | i}}</label>
                        <input type="text" class="form-control form-control-sm" id="imageFile"
                               name="file" value="" placeholder="ubuntu-24.04.qcow2"/>
                    </div>
                    <div class="form-group col-12 col-md-4">
                        <label for="imageFamily" class="col-form-label-sm">{{'operating system' | i}}</label>
                        <select class="select-lg" id="imageFamily" name="osFamily">
                            <option value="linux" selected>Linux</option>
                            <option value="ubuntu">Ubuntu</option>
                            <option value="debian">Debian</option>
                            <option value="centos">CentOS</option>
                            <option value="windows">Windows</option>
                            <option value="other">Other</option>
                        </select>
                    </div>
                    <div class="form-group col-12 col-md-6">
                        <label for="imageUser" class="col-form-label-sm">{{'initial user' | i}}</label>
                        <input type="text" class="form-control form-control-sm" id="imageUser"
                               name="defaultUser" value="" placeholder="ubuntu"/>
                    </div>
                    <div class="form-group col-12 col-md-6">
                        <label for="imageSha" class="col-form-label-sm">{{'sha256 check' | i}}</label>
                        <input type="text" class="form-control form-control-sm" id="imageSha"
                               name="sha256" value="" placeholder="optional"/>
                    </div>
                </div>
                </form>
            </div>
            <div class="modal-footer">
                <button type="button" name="cancel-btn" class="btn btn-outline-dark btn-sm">
                    <i class="bi bi-x-lg" aria-hidden="true"></i>{{'cancel' | i}}
                </button>
                <button type="button" name="finish-btn" class="btn btn-outline-success btn-sm">
                    <i class="bi bi-check-lg" aria-hidden="true"></i>{{'register' | i}}
                </button>
            </div>
        </div>
        </div>`);
    }
}

export class ImagesPage extends AutomationPage {
    constructor(props) {
        super(props);
        this.columns = 7;
        this.api = new ImageCatalogApi();
        this.datastores = [];
        this.items = [];
        this.render();
        this.loading();
    }

    template() {
        return this.layout({
            icon: "bi-disc",
            title: I18N.i("registered images"),
            description: I18N.i("image description"),
            createLabel: I18N.i("register image"),
            head: `
                <th>${I18N.i("name")}</th>
                <th>${I18N.i("datastore")}</th>
                <th>${I18N.i("file")}</th>
                <th>${I18N.i("format")}</th>
                <th>${I18N.i("size")}</th>
                <th>SHA256</th>
                <th class="text-right">${I18N.i("actions")}</th>`,
            table: {columns: this.columns},
        });
    }

    loading() {
        this.registerWid = new ImageRegisterWid({id: this.createModal});
        this.registerWid.onsubmit(() => {
            const data = this.registerWid.data();
            if (!data.name) {
                this.fail(null, I18N.i("image name required"));
                return;
            }
            if (!data.file) {
                this.fail(null, I18N.i("file required"));
                return;
            }
            this.api.register(data, () => {
                this.registerWid.hide();
                this.done(I18N.i("image registered"));
                this.refresh();
            }, (e, reason) => this.fail(e, reason));
        });
        this.q("#refresh").on("click", () => this.refresh());
        this.refresh();
    }

    refresh() {
        this.renderRows(this.loadingRow(this.columns));
        new DataStoreApi({silent: true}).list((data) => {
            this.datastores = (data.resp && data.resp.items) || [];
            this.registerWid.reset(this.datastores);
            this.loadImages();
        }, () => {
            this.registerWid.reset([]);
            this.loadImages();
        });
    }

    loadImages() {
        this.api.list((resp) => {
            this.items = (resp && resp.items) || [];
            this.renderTable();
        }, (e, reason) => {
            this.renderRows(this.emptyRow(this.columns, I18N.i("load images failed")));
            this.fail(e, reason);
        });
    }

    renderTable() {
        if (this.items.length === 0) {
            this.renderRows(this.emptyRow(this.columns, I18N.i("no library images")));
            return;
        }
        let html = "";
        for (const item of this.items) {
            html += `
            <tr>
                <td class="font-weight-bold">${item.name}</td>
                <td>${item.datastore}</td>
                <td><code>${item.file}</code></td>
                <td><span class="badge badge-info">${item.format}</span></td>
                <td>${AutomationPage.bytes(item.size)}</td>
                <td><code title="${item.sha256 || ""}">${(item.sha256 || "").slice(0, 12)}…</code></td>
                <td class="text-right">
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
    }

    remove(name, force) {
        this.api.remove(name, force, () => {
            this.done(I18N.i("image deleted"));
            this.refresh();
        }, (e, reason) => {
            if (!force) {
                // An image referenced by a template needs an explicit force.
                this.confirmForce(name, () => this.remove(name, true));
                return;
            }
            this.fail(e, reason);
        });
    }
}
