import {AutomationPage} from "./page.js";
import {I18N} from "../../lib/i18n.js";
import {Option} from "../option.js";
import {FormModalWid} from "../form/formmodal.js";
import {EnvironmentApi, TemplateCatalogApi, DeployKeyApi} from "../../api/automationapi.js";
import {SshInfoWid} from "../instance/sshinfo.js";

class EnvironmentCreateWid extends FormModalWid {
    constructor(props) {
        super(props);
        this.templates = [];
        this.keys = [];
        this.render();
        this.loading();
    }

    reset(templates, keys) {
        this.templates = Array.isArray(templates) ? templates : [];
        this.keys = Array.isArray(keys) ? keys : [];
        const templateSelector = this.view.find("select[name='template']");
        templateSelector.empty();
        for (const template of this.templates) {
            templateSelector.append(Option(template.name, template.name));
        }
        if (templateSelector.find("option").length === 0) {
            templateSelector.append(Option(I18N.i("no guest templates"), ""));
        }
        const keySelector = this.view.find("select[name='secretRef']");
        keySelector.empty();
        keySelector.append(Option(I18N.i("public repository no key"), ""));
        for (const key of this.keys) {
            keySelector.append(Option(key.name, key.name));
        }
        const form = this.view.find("form")[0];
        if (form && typeof form.reset === "function") {
            form.reset();
        }
        this.renderSummary();
        templateSelector.off("change.env").on("change.env", () => this.renderSummary());
    }

    // Show the template-owned defaults as read-only summary instead of
    // duplicating image/CPU/memory/initial-user inputs.
    renderSummary() {
        const name = this.view.find("select[name='template']").val() || "";
        const summary = this.view.find("#envTemplateSummary");
        const template = this.templates.find((item) => item.name === name);
        if (!template) {
            summary.text("");
            return;
        }
        const parts = [];
        if (template.image) {
            parts.push(`${I18N.i("image")}: ${template.image}`);
        }
        if (template.defaultCpu) {
            parts.push(`${I18N.i("cpu")}: ${template.defaultCpu}`);
        }
        if (template.defaultMem) {
            parts.push(`${I18N.i("memory")}: ${template.defaultMem} MiB`);
        }
        if (template.defaultUser) {
            parts.push(`${I18N.i("initial user")}: ${template.defaultUser}`);
        }
        summary.text(parts.join(" · "));
    }

    data() {
        const values = {};
        this.view.find("form").serializeArray().forEach((item) => {
            values[item.name] = item.value;
        });
        const keys = String(values.sshKeys || "")
            .split(/\\r?\\n/)
            .map((key) => key.trim())
            .filter(Boolean);
        const project = {
            url: (values.projectUrl || "").trim(),
            ref: (values.ref || "").trim(),
            path: (values.path || "").trim(),
            postCreate: (values.postCreate || "").trim(),
        };
        if (values.secretRef) {
            project.auth = {type: "ssh_deploy_key", secretRef: values.secretRef};
        }
        return {
            name: (values.name || "").trim(),
            template: values.template || "",
            project: project,
            sshKeys: keys,
        };
    }

    template() {
        return this.compile(`
        <div class="modal-dialog modal-dialog-centered modal-lg" role="document">
        <div class="modal-content">
            <div class="modal-header">
                <h7 class="page-head">
                    <span class="page-mark tone-sky"><i class="bi bi-box-seam" aria-hidden="true"></i></span>
                    <span class="page-head-text">
                        <span class="page-head-title">{{'new project environment' | i}}</span>
                    </span>
                </h7>
            </div>
            <div class="modal-body">
                <form>
                <div class="form-row">
                    <div class="form-group col-12 col-md-6">
                        <label for="envName" class="col-form-label-sm">{{'environment name' | i}}</label>
                        <input type="text" class="form-control form-control-sm" id="envName"
                               name="name" value="" placeholder="app-dev"/>
                    </div>
                    <div class="form-group col-12 col-md-6">
                        <label for="envTemplate" class="col-form-label-sm">{{'template' | i}}</label>
                        <select class="select-lg" id="envTemplate" name="template"></select>
                    </div>
                    <div class="form-group col-12">
                        <div id="envTemplateSummary" class="form-text text-muted mb-0"></div>
                    </div>
                    <div class="form-group col-12 col-md-4">
                        <label for="envSecret" class="col-form-label-sm">{{'deploy key' | i}}</label>
                        <select class="select-lg" id="envSecret" name="secretRef"></select>
                    </div>
                    <div class="form-group col-12">
                        <label for="envProject" class="col-form-label-sm">{{'project url' | i}}</label>
                        <input type="text" class="form-control form-control-sm" id="envProject"
                               name="projectUrl" value="" placeholder="git@github.com:acme/app.git"/>
                    </div>
                    <div class="form-group col-12 col-md-4">
                        <label for="envRef" class="col-form-label-sm">{{'git ref' | i}}</label>
                        <input type="text" class="form-control form-control-sm" id="envRef"
                               name="ref" value="" placeholder="main"/>
                    </div>
                    <div class="form-group col-12 col-md-4">
                        <label for="envPath" class="col-form-label-sm">{{'guest path' | i}}</label>
                        <input type="text" class="form-control form-control-sm" id="envPath"
                               name="path" value="" placeholder="/home/ubuntu/repo"/>
                    </div>
                    <div class="form-group col-12 col-md-4">
                        <label for="envPost" class="col-form-label-sm">{{'post create command' | i}}</label>
                        <input type="text" class="form-control form-control-sm" id="envPost"
                               name="postCreate" value="" placeholder="make setup"/>
                    </div>
                    <div class="form-group col-12">
                        <label for="envSshKeys" class="col-form-label-sm">{{'ssh public keys' | i}}</label>
                        <textarea class="form-control form-control-sm" id="envSshKeys" name="sshKeys"
                                  rows="2" placeholder="{{'ssh public keys hint' | i}}"></textarea>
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

export class EnvironmentsPage extends AutomationPage {
    constructor(props) {
        super(props);
        this.columns = 7;
        this.api = new EnvironmentApi();
        this.items = [];
        this.render();
        this.loading();
    }

    template() {
        return this.layout({
            icon: "bi-box-seam",
            title: I18N.i("project environments"),
            description: I18N.i("environment description"),
            createLabel: I18N.i("new environment"),
            head: `
                <th>${I18N.i("name")}</th>
                <th>${I18N.i("template")}</th>
                <th>${I18N.i("project")}</th>
                <th>${I18N.i("guest")}</th>
                <th>${I18N.i("owner")}</th>
                <th>${I18N.i("created")}</th>
                <th class="text-right">${I18N.i("actions")}</th>`,
            table: {columns: this.columns},
            modals: `
            <div id="envSshModal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true"></div>`,
        });
    }

    loading() {
        this.createWid = new EnvironmentCreateWid({id: this.createModal});
        this.createWid.onsubmit(() => this.create());
        this.q("#refresh").on("click", () => this.refresh());
        this.refresh();
    }

    refresh() {
        this.renderRows(this.loadingRow(this.columns));
        new TemplateCatalogApi({silent: true}).list((templates) => {
            new DeployKeyApi({silent: true}).list((keys) => {
                this.createWid.reset(templates.items || [], keys.items || []);
            }, () => this.createWid.reset(templates.items || [], []));
        }, () => this.createWid.reset([], []));
        this.api.list((resp) => {
            this.items = (resp && resp.items) || [];
            this.renderTable();
        }, (e, reason) => {
            this.renderRows(this.emptyRow(this.columns, I18N.i("load environments failed")));
            this.fail(e, reason);
        });
    }

    create() {
        const data = this.createWid.data();
        if (!data.name) {
            this.fail(null, I18N.i("environment name required"));
            return;
        }
        if (!data.template) {
            this.fail(null, I18N.i("template required"));
            return;
        }
        if (!data.project.url) {
            this.fail(null, I18N.i("project url required"));
            return;
        }
        this.createWid.hide();
        this.api.create(data, (resp) => {
            this.done(I18N.i("environment created"));
            this.refresh();
            const environment = resp && resp.environment;
            if (environment && environment.instance) {
                this.openSSH(environment.instance);
            }
        }, (e, reason) => this.fail(e, reason));
    }

    renderTable() {
        if (this.items.length === 0) {
            this.renderRows(this.emptyRow(this.columns, I18N.i("no environments")));
            return;
        }
        let html = "";
        for (const item of this.items) {
            const project = item.project || {};
            const auth = project.auth && project.auth.secretRef ? project.auth.secretRef : "";
            html += `
            <tr>
                <td class="font-weight-bold">${item.name}</td>
                <td>${item.template || item.image || "-"}
                    ${item.template && item.image ? `<div class="small text-muted">${item.image}</div>` : ""}</td>
                <td><code>${project.url || ""}</code>${project.ref ? ` <span class="badge badge-secondary">${project.ref}</span>` : ""}
                    ${auth ? `<div class="small text-muted">${I18N.i("deploy key")}: ${auth}</div>` : ""}</td>
                <td>${item.instanceName || "-"}</td>
                <td>${item.owner || "-"}</td>
                <td>${(item.createdAt || "").replace("T", " ").replace(/\\+\\d\\d:\\d\\d$/, "")}</td>
                <td class="text-right">
                    <button type="button" class="btn btn-outline-dark btn-sm" data-ssh="${item.instance || ""}"
                            title="${I18N.i("ssh access")}" ${item.instance ? "" : "disabled"}>
                        <i class="bi bi-terminal" aria-hidden="true"></i>
                    </button>
                    <button type="button" class="btn btn-outline-danger btn-sm" data-delete="${item.name}"
                            title="${I18N.i("delete")}"><i class="bi bi-trash" aria-hidden="true"></i></button>
                </td>
            </tr>`;
        }
        this.renderRows(html);
        this.q("[data-ssh]").off("click").on("click", (e) => {
            this.openSSH($(e.currentTarget).attr("data-ssh"));
        });
        this.q("[data-delete]").off("click").on("click", (e) => {
            const name = $(e.currentTarget).attr("data-delete");
            this.confirmRemove(name, () => this.remove(name));
        });
    }

    openSSH(uuid) {
        if (!uuid) {
            return;
        }
        const modal = this.parent + " #envSshModal";
        const wid = new SshInfoWid({id: modal, uuid: uuid});
        wid.refresh();
        $(modal).modal("show");
    }

    remove(name) {
        this.api.remove(name, () => {
            this.done(I18N.i("environment deleted"));
            this.refresh();
        }, (e, reason) => this.fail(e, reason));
    }
}
