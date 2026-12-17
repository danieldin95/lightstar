import {architectureOptions} from "../../lib/architecture.js";
import {AutomationPage} from "./page.js";
import {I18N} from "../../lib/i18n.js";
import {Option} from "../option.js";
import {FormModalWid} from "../form/formmodal.js";
import {ImageCatalogApi} from "../../api/automationapi.js";
import {DataStoreApi} from "../../api/datastoresapi.js";
import {Toast} from "../../lib/toast.js";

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
            arch: values.arch || "",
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
                <section class="card">
                    <h2 class="card-header">{{'image' | i}}</h2>
                    <div class="card-body">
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
                        <label for="imageArch" class="col-form-label-sm">{{'arch' | i}}</label>
                        <select class="select-lg" id="imageArch" name="arch">${architectureOptions}</select>
                    </div>
                </div>
                    </div>
                </section>
                <section class="card">
                    <h2 class="card-header">{{'details' | i}}</h2>
                    <div class="card-body">
                <div class="form-row">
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
                    </div>
                </section>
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


class ImageUploadWid extends FormModalWid {
    constructor(props) {
        super(props);
        this.datastores = [];
        this.oncheck = null;
        this.render();
        this.loading();
        this.view.find("select[name='source']").on("change", (event) => {
            this.source($(event.currentTarget).val());
        });
        this.view.find("[name='check-url']").on("click", () => {
            if (this.oncheck) {
                this.oncheck();
            }
        });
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
        this.source("local");
        this.progress(null);
        this.status("", "muted");
    }

    source(value) {
        this.view.find("select[name='source']").val(value);
        this.view.find("[data-source]").each(function () {
            const section = $(this);
            section.toggleClass("d-none", section.attr("data-source") !== value);
        });
    }

    data() {
        const values = {};
        this.view.find("form").serializeArray().forEach((item) => {
            values[item.name] = item.value;
        });
        const input = this.view.find("input[name='upload']")[0];
        return {
            source: values.source || "local",
            name: (values.name || "").trim(),
            datastore: values.datastore || "",
            file: (values.file || "").trim(),
            arch: values.arch || "",
            osFamily: values.osFamily || "",
            defaultUser: (values.defaultUser || "").trim(),
            sha256: (values.sha256 || "").trim(),
            url: (values.url || "").trim(),
            upload: input && input.files ? input.files[0] : null,
        };
    }

    progress(percent, text) {
        const box = this.view.find("[data-progress]");
        if (percent === null || percent === undefined) {
            box.addClass("d-none");
        } else {
            box.removeClass("d-none");
        }
        const value = Math.max(0, Math.min(100, Number(percent) || 0));
        box.find(".progress-bar").css("width", `${value}%`).attr("aria-valuenow", value);
        box.find("[data-progress-text]").text(text || "");
    }

    status(text, tone) {
        const node = this.view.find("[data-url-status]");
        node.removeClass("text-muted text-success text-danger");
        node.addClass(tone === "ok" ? "text-success" : tone === "fail" ? "text-danger" : "text-muted");
        node.text(text || "");
    }

    failed(reason) {
        this.progress(null);
        Toast.show("warning", reason);
    }

    template() {
        return this.compile(`
        <div class="modal-dialog modal-dialog-centered modal-lg" role="document">
        <div class="modal-content">
            <div class="modal-header">
                <h7 class="page-head">
                    <span class="page-mark tone-amber"><i class="bi bi-cloud-arrow-up" aria-hidden="true"></i></span>
                    <span class="page-head-text">
                        <span class="page-head-title">{{'upload image' | i}}</span>
                    </span>
                </h7>
            </div>
            <div class="modal-body">
                <form>
                <div class="form-row">
                    <div class="form-group col-12 col-md-4">
                        <label for="uploadSource" class="col-form-label-sm">{{'image source' | i}}</label>
                        <select class="select-lg" id="uploadSource" name="source">
                            <option value="local" selected>{{'local file' | i}}</option>
                            <option value="url">{{'remote url' | i}}</option>
                        </select>
                    </div>
                    <div class="form-group col-12 col-md-4">
                        <label for="uploadArch" class="col-form-label-sm">{{'arch' | i}}</label>
                        <select class="select-lg" id="uploadArch" name="arch">${architectureOptions}</select>
                    </div>
                    <div class="form-group col-12 col-md-4">
                        <label for="uploadDatastore" class="col-form-label-sm">{{'datastore' | i}}</label>
                        <select class="select-lg" id="uploadDatastore" name="datastore"></select>
                    </div>
                    <div class="form-group col-12 col-md-6">
                        <label for="uploadName" class="col-form-label-sm">{{'image name' | i}}</label>
                        <input type="text" class="form-control form-control-sm" id="uploadName"
                               name="name" value="" placeholder="ubuntu-24.04"/>
                    </div>
                    <div class="form-group col-12 col-md-6">
                        <label for="uploadFile" class="col-form-label-sm">{{'file' | i}}</label>
                        <input type="text" class="form-control form-control-sm" id="uploadFile"
                               name="file" value="" placeholder="{{'defaults to the file name' | i}}"/>
                    </div>
                    <div class="form-group col-12 col-md-4">
                        <label for="uploadFamily" class="col-form-label-sm">{{'operating system' | i}}</label>
                        <select class="select-lg" id="uploadFamily" name="osFamily">
                            <option value="linux" selected>Linux</option>
                            <option value="ubuntu">Ubuntu</option>
                            <option value="debian">Debian</option>
                            <option value="centos">CentOS</option>
                            <option value="windows">Windows</option>
                            <option value="other">Other</option>
                        </select>
                    </div>
                    <div class="form-group col-12 col-md-4">
                        <label for="uploadUser" class="col-form-label-sm">{{'initial user' | i}}</label>
                        <input type="text" class="form-control form-control-sm" id="uploadUser"
                               name="defaultUser" value="" placeholder="ubuntu"/>
                    </div>
                    <div class="form-group col-12 col-md-4">
                        <label for="uploadSha" class="col-form-label-sm">{{'sha256 check' | i}}</label>
                        <input type="text" class="form-control form-control-sm" id="uploadSha"
                               name="sha256" value="" placeholder="optional"/>
                    </div>
                    <div class="form-group col-12" data-source="local">
                        <label for="uploadLocal" class="col-form-label-sm">{{'image file' | i}}</label>
                        <input type="file" class="form-control-file" id="uploadLocal" name="upload"
                               accept=".qcow2,.raw,.img,.qcow"/>
                    </div>
                    <div class="form-group col-12 d-none" data-source="url">
                        <label for="uploadUrl" class="col-form-label-sm">{{'remote url' | i}}</label>
                        <div class="input-group">
                            <input type="text" class="form-control form-control-sm" id="uploadUrl"
                                   name="url" value="" placeholder="https://mirror.example/ubuntu.qcow2"/>
                            <div class="input-group-append">
                                <button type="button" name="check-url" class="btn btn-outline-info btn-sm">
                                    <i class="bi bi-search" aria-hidden="true"></i>{{'check url' | i}}
                                </button>
                            </div>
                        </div>
                        <small class="form-text text-muted" data-url-status></small>
                    </div>
                    <div class="form-group col-12 d-none" data-progress>
                        <div class="progress">
                            <div class="progress-bar" role="progressbar" style="width: 0%"
                                 aria-valuemin="0" aria-valuemax="100"></div>
                        </div>
                        <small class="form-text text-muted" data-progress-text></small>
                    </div>
                </div>
                </form>
            </div>
            <div class="modal-footer">
                <button type="button" name="cancel-btn" class="btn btn-outline-dark btn-sm">
                    <i class="bi bi-x-lg" aria-hidden="true"></i>{{'cancel' | i}}
                </button>
                <button type="button" name="finish-btn" class="btn btn-outline-success btn-sm">
                    <i class="bi bi-cloud-arrow-up" aria-hidden="true"></i>{{'upload' | i}}
                </button>
            </div>
        </div>
        </div>`);
    }
}

export class ImagesPage extends AutomationPage {
    constructor(props) {
        super(props);
        this.columns = 8;
        this.api = new ImageCatalogApi();
        this.datastores = [];
        this.items = [];
        this.render();
        this.loading();
    }

    template() {
        const canWrite = this.can("image:rw");
        return this.layout({
            icon: "bi-disc",
            title: I18N.i("registered images"),
            description: I18N.i("image description"),
            createLabel: canWrite ? I18N.i("register image") : "",
            extraButtons: canWrite ? `
                <button id="uploadImage" type="button" class="btn btn-outline-amber btn-sm"
                        data-toggle="modal" data-target="#uploadImageModal">
                    <i class="bi bi-cloud-arrow-up" aria-hidden="true"></i>${I18N.i("upload image")}
                </button>` : "",
            modals: `
                <div id="uploadImageModal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true"></div>`,
            head: `
                <th>${I18N.i("name")}</th>
                <th>${I18N.i("arch")}</th>
                <th>${I18N.i("datastore")}</th>
                <th>${I18N.i("file")}</th>
                <th>${I18N.i("format")}</th>
                <th>${I18N.i("size")}</th>
                <th>SHA256</th>`,
            table: {columns: this.columns},
        });
    }

    tableActions() {
        if (!this.can("image:rw")) {
            return [];
        }
        return [this.removalAction({success: "image deleted", canForce: true})];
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
        this.uploadWid = new ImageUploadWid({id: this.parent + " #uploadImageModal"});
        this.uploadWid.oncheck = () => this.checkImageURL();
        this.uploadWid.onsubmit(() => {
            this.submitUpload();
            return false;
        });
        this.q("#refresh").on("click", () => this.refresh());
        this.refresh();
    }

    refresh() {
        this.renderRows(this.loadingRow(this.columns));
        new DataStoreApi({silent: true}).list((data) => {
            this.datastores = (data.resp && data.resp.items) || [];
            this.registerWid.reset(this.datastores);
            this.uploadWid.reset(this.datastores);
            this.loadImages();
        }, () => {
            this.registerWid.reset([]);
            this.uploadWid.reset([]);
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

    checkImageURL() {
        const url = (this.uploadWid.data().url || "").trim();
        if (!url) {
            this.fail(null, I18N.i("url required"));
            return;
        }
        this.uploadWid.status(I18N.i("checking url"), "muted");
        this.api.preflight(url, (probe) => {
            if (probe.reachable) {
                const detail = [probe.status, AutomationPage.bytes(probe.contentLength), probe.filename]
                    .filter((value) => value).join(" · ");
                this.uploadWid.status(`${I18N.i("url reachable")} · ${detail}`, "ok");
            } else {
                const detail = probe.error ? ` · ${probe.error}` : "";
                this.uploadWid.status(`${I18N.i("url unreachable")}${detail}`, "fail");
            }
        }, (e, reason) => this.uploadWid.status(reason, "fail"));
    }

    submitUpload() {
        const data = this.uploadWid.data();
        if (!data.datastore) {
            this.fail(null, I18N.i("datastore required"));
            return;
        }
        if (data.source === "url") {
            if (!data.url) {
                this.fail(null, I18N.i("url required"));
                return;
            }
            this.uploadWid.progress(0, I18N.i("download submitted"));
            this.api.download({
                name: data.name,
                url: data.url,
                datastore: data.datastore,
                file: data.file,
                arch: data.arch,
                osFamily: data.osFamily,
                defaultUser: data.defaultUser,
                sha256: data.sha256,
            }, (resp) => {
                this.uploadWid.progress(0, I18N.i("waiting for the download task"));
                this.pollDownload(resp.taskId);
            }, (e, reason) => this.uploadWid.failed(reason));
            return;
        }
        if (!data.upload) {
            this.fail(null, I18N.i("select a file"));
            return;
        }
        this.uploadWid.progress(0, I18N.i("uploading"));
        this.api.upload({
            datastore: data.datastore,
            name: data.name,
            file: data.file,
            arch: data.arch,
            osFamily: data.osFamily,
            defaultUser: data.defaultUser,
            sha256: data.sha256,
        }, data.upload, () => {
            this.uploadWid.progress(100, "");
            this.uploadWid.hide();
            this.done(I18N.i("image uploaded"));
            this.refresh();
        }, (e, reason) => this.uploadWid.failed(reason), (loaded, total) => {
            this.uploadWid.progress(Math.round(loaded / total * 100), I18N.i("uploading"));
        });
    }

    pollDownload(taskId) {
        const tick = () => {
            if (!this.q("#uploadImageModal").hasClass("show")) {
                return;
            }
            this.api.task(taskId, (task) => {
                if (task.state === "done") {
                    this.uploadWid.progress(100, "");
                    this.uploadWid.hide();
                    this.done(I18N.i("download finished"));
                    this.refresh();
                    return;
                }
                if (task.state === "failed") {
                    this.uploadWid.failed(task.error || I18N.i("download failed"));
                    return;
                }
                this.uploadWid.progress(task.progress || 0, I18N.i("waiting for the download task"));
                setTimeout(tick, 2000);
            }, (e, reason) => this.uploadWid.failed(reason));
        };
        tick();
    }

    detailTitle() {
        return I18N.i("image details");
    }

    detailFields(item) {
        return [
            ["name", this.esc(item.name)],
            ["arch", this.esc(item.arch || "—")],
            ["datastore", this.esc(item.datastore)],
            ["file", `<code>${this.esc(item.file)}</code>`],
            ["format", `<span class="badge badge-info">${this.esc(item.format)}</span>`],
            ["size", AutomationPage.bytes(item.size)],
            ["sha256", item.sha256 ? `<code class="text-break">${this.esc(item.sha256)}</code>` : "-"],
            ["operating system", this.esc(item.osFamily || "-")],
            ["initial user", this.esc(item.defaultUser || "-")],
            ["created", this.timestamp(item.createdAt) || "-"],
        ];
    }

    renderTable() {
        if (this.items.length === 0) {
            this.renderRows(this.emptyRow(this.columns, I18N.i("no library images")));
            return;
        }
        let html = "";
        for (const [index, item] of this.items.entries()) {
            html += `
            <tr data-detail="${index}">
                ${this.rowSelection(index, item.name)}
                <td class="font-weight-bold">${this.esc(item.name)}</td>
                <td>${this.esc(item.arch || "—")}</td>
                <td>${this.esc(item.datastore)}</td>
                <td><code>${this.esc(item.file)}</code></td>
                <td><span class="badge badge-info">${this.esc(item.format)}</span></td>
                <td>${AutomationPage.bytes(item.size)}</td>
                <td><code title="${this.esc(item.sha256 || "")}">${this.esc((item.sha256 || "").slice(0, 12))}…</code></td>
            </tr>`;
        }
        this.renderRows(html);
    }
}
