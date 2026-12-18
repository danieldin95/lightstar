import {architectureLabel} from "../../lib/architecture.js";
import {AutomationPage} from "./page.js";
import {I18N} from "../../lib/i18n.js";
import {Option} from "../option.js";
import {FormModalWid} from "../form/formmodal.js";
import {EnvironmentApi, EnvironmentPreflightApi, TemplateCatalogApi, DeployKeyApi} from "../../api/automationapi.js";
import {SshInfoWid} from "../instance/sshinfo.js";
import {DiagnosticsWid} from "../instance/diagnostics.js";
import {SavedSSHKeysWid} from "./savedsshkeys.js";
import {Location} from "../../lib/location.js";
import {Utils} from "../../lib/utils.js";
import {ansiToHtml} from "../../lib/ansilog.js";

const BOOTSTRAP_STATES = ["pending", "running", "done", "failed"];

// Bootstrap states reuse the task labels, except pending, which means
// cloud-init has not reached the project bootstrap yet.
function bootstrapStateLabel(state) {
    if (state === "pending") {
        return I18N.i("bootstrap not started");
    }
    return BOOTSTRAP_STATES.includes(state) ? I18N.i("task state " + state) : (state || "-");
}

function bootstrapStageLabel(stage) {
    const key = "bootstrap stage " + stage;
    const text = I18N.i(key);
    return text === key ? stage : text;
}

class EnvironmentCreateWid extends FormModalWid {
    constructor(props) {
        super(props);
        this.templates = [];
        this.keys = [];
        this.pathTouched = false;
        this.authTouched = false;
        this.providerTouched = false;
        this.step = 0;
        this.render();
        this.loading();
        const input = this.view.find("textarea[name=sshKeys]");
        this.sshKeyPicker = new SavedSSHKeysWid({parent: input.parent(), input, items: []});
        this.view.find("input[name=projectUrl], input[name=autoUrl]").on("input", (e) => {
            const input = $(e.currentTarget);
            const auto = e.currentTarget.name === "autoUrl";
            const {url, ref} = Utils.repositoryInput(input.val());
            if (url !== input.val().trim()) {
                input.val(url);
            }
            const select = this.view.find(auto ? "select[name=autoRef]" : "select[name=ref]");
            this.resetBranchSelect(select);
            this.setBranchValue(select, ref);
            if (auto) {
                this.view.find("[data-auto-preflight-result]").addClass("d-none").text("");
            } else {
                this.updateRepositoryHints();
            }
        });
        this.view.find("select[name='provider']").on("change", () => {
            this.providerTouched = true;
            this.applyProviderPlaceholder();
            this.updateRepositoryHints();
        });
        this.view.find("input[name='path']").on("input", () => {
            this.pathTouched = true;
            this.view.find("[data-path-hint]").text("");
        });
        this.view.find("select[name='secretRef']").on("change", () => {
            this.authTouched = true;
            this.updateRepositoryHints();
        });
        this.view.find("[data-test-project]").on("click", () => this.testProject());
        this.view.find("[data-test-auto]").on("click", () => this.testAutoRepository());
        this.view.find("#envCreateSteps a").on("click", (e) => {
            e.preventDefault();
            this.showStep(Number($(e.currentTarget).attr("data-step")) || 0);
        });
        this.view.find("#envCreatePrev").on("click", () => this.showStep(this.step - 1));
        this.view.find("#envCreateNext").on("click", () => {
            if (this.validateStep(this.step)) {
                this.showStep(this.step + 1);
            }
        });
        this.showStep(0);
    }

    // showStep switches the create dialog in place between its four cards.
    // Next and Submit swap on the last step so the form reads as a wizard
    // instead of one long column of inputs.
    showStep(pos) {
        const links = this.view.find("#envCreateSteps a");
        if (links.length === 0) {
            return;
        }
        const last = links.length - 1;
        pos = Math.max(0, Math.min(last, Number(pos) || 0));
        this.step = pos;
        links.each((i, el) => {
            const link = $(el);
            const active = i === pos;
            link.toggleClass("active", active).attr("aria-selected", active ? "true" : "false");
            this.view.find(link.attr("data-target")).toggleClass("d-none", !active);
        });
        this.view.find("#envCreatePrev").prop("disabled", pos === 0);
        this.view.find("#envCreateNext").toggleClass("d-none", pos === last);
        this.view.find("#envCreateSubmit").toggleClass("d-none", pos !== last);
        this.showError("");
    }

    validateStep(pos) {
        const value = (name) => String(this.view.find(`[name='${name}']`).val() || "").trim();
        if (pos === 0) {
            if (value("name") === "") {
                this.showError(I18N.i("environment name required"));
                this.view.find("[name='name']").focus();
                return false;
            }
            if (value("template") === "") {
                this.showError(I18N.i("template required"));
                return false;
            }
        } else if (pos === 1 && value("projectUrl") === "") {
            this.showError(I18N.i("project url required"));
            this.view.find("[name='projectUrl']").focus();
            return false;
        }
        this.showError("");
        return true;
    }

    collapsePostCommands() {
        const post = this.view.find("#envPostCollapse");
        if (typeof post.collapse === "function") {
            post.collapse("hide");
        } else {
            post.removeClass("show");
        }
        this.view.find("[data-target='#envPostCollapse']").attr("aria-expanded", "false");
    }

    reset(templates, keys) {
        this.templates = Array.isArray(templates) ? templates : [];
        this.keys = Array.isArray(keys) ? keys : [];
        this.pathTouched = false;
        this.authTouched = false;
        this.providerTouched = false;
        const templateSelector = this.view.find("select[name='template']");
        templateSelector.empty();
        for (const template of this.templates) {
            templateSelector.append(new window.Option(architectureLabel(template.name, template.arch), template.name));
        }
        if (templateSelector.find("option").length === 0) {
            templateSelector.append(Option(I18N.i("no guest templates"), ""));
        }
        const keySelector = this.view.find("select[name='secretRef']");
        keySelector.empty();
        keySelector.append(Option(I18N.i("public repository no key"), ""));
        for (const key of this.keys.filter((key) => key.type !== "ssh_public_key")) {
            keySelector.append(Option(key.name, key.name));
        }
        const autoSelector = this.view.find("select[name='autoSecretRef']");
        autoSelector.empty();
        autoSelector.append(Option(I18N.i("inherit project deploy key"), ""));
        for (const key of this.keys.filter((key) => key.type !== "ssh_public_key")) {
            autoSelector.append(Option(key.name, key.name));
        }
        const form = this.view.find("form")[0];
        if (form && typeof form.reset === "function") {
            form.reset();
        }
        this.resetBranchSelect(this.view.find("select[name='ref']"));
        this.resetBranchSelect(this.view.find("select[name='autoRef']"));
        this.renderSummary();
        this.applyProviderPlaceholder();
        this.updateRepositoryHints();
        this.collapsePostCommands();
        this.sshKeyPicker.setItems(this.keys);
        templateSelector.off("change.env").on("change.env", () => {
            this.renderSummary();
            this.updateRepositoryHints();
        });
    }

    // fill prepares the dialog to copy an existing environment: same template,
    // project, clone mode, deploy key, post-create commands and SSH keys, with
    // a new name left for the user to choose.
    fill(environment) {
        const source = environment || {};
        const project = source.project || {};
        const view = this.view;
        view.find("select[name='template']").val(source.template || "").trigger("change");
        view.find("select[name='clone']").val(source.clone || "linked");
        view.find("input[name='name']").val("").attr("placeholder", `${source.name || "environment"}-copy`);
        view.find("input[name='projectUrl']").val(project.url || "").trigger("input");
        this.setBranchValue(view.find("select[name='ref']"), project.ref || "");
        view.find("input[name='path']").val(project.path || "");
        view.find("select[name='secretRef']").val(project.auth && project.auth.secretRef || "");
        view.find("textarea[name='postCreate']").val(project.postCreate || "");
        const auto = project.auto || {};
        view.find("input[name='autoUrl']").val(auto.url || "").trigger("input");
        this.setBranchValue(view.find("select[name='autoRef']"), auto.ref || "");
        view.find("input[name='autoPath']").val(auto.path || "");
        view.find("input[name='autoDir']").val(auto.dir || "");
        view.find("select[name='autoSecretRef']").val(auto.auth && auto.auth.secretRef || "");
        const keys = Array.isArray(source.sshKeys) ? source.sshKeys : [];
        view.find("textarea[name='sshKeys']").val(keys.join("\n"));
        // Keep the recorded values instead of letting the URL hint overwrite
        // them; the user can still edit each field afterwards.
        this.pathTouched = Boolean(project.path);
        this.authTouched = Boolean(project.auth && project.auth.secretRef);
        this.providerTouched = false;
        this.updateRepositoryHints();
        this.renderSummary();
        this.collapsePostCommands();
    }

    setBusy(busy) {
        this.pending = busy;
        this.view.find(":input").prop("disabled", busy);
        if (!busy) this.sshKeyPicker.setItems(this.keys);
    }

    showError(message) {
        this.view.find("[data-environment-error]").text(message || "").toggleClass("d-none", !message);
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
            parts.push(`${I18N.i("memory")}: ${Utils.memInG(template.defaultMem)}`);
        }
        if (template.defaultUser) {
            parts.push(`${I18N.i("initial user")}: ${template.defaultUser}`);
        }
        summary.text(parts.join(" · "));
    }

    detectProvider(url) {
        const value = String(url || "").trim().toLowerCase();
        if (!value) {
            return "";
        }
        if (/(^|[@/])github\.com([:/]|$)/.test(value)) {
            return "github";
        }
        if (/gerrit/.test(value) || /:29418(\/|$)/.test(value)) {
            return "gerrit";
        }
        return "git";
    }

    providerLabel(provider) {
        if (provider === "github") {
            return "GitHub";
        }
        if (provider === "gerrit") {
            return "Gerrit";
        }
        return "Git";
    }

    // "git@host:owner/repo.git", "ssh://user@host:29418/repo" and plain HTTPS
    // URLs all reduce to the same final path component.
    repositoryName(url) {
        const value = String(url || "").trim().replace(/[?#].*$/, "").replace(/\/+$/, "");
        if (!value) {
            return "";
        }
        const scp = value.match(/^[^/@]+@[^:/]+:(.+)$/);
        let pathPart = scp ? scp[1] : "";
        if (!pathPart) {
            try {
                pathPart = new URL(value).pathname;
            } catch {
                pathPart = value;
            }
        }
        const segment = pathPart.split("/").filter(Boolean).pop() || "";
        return segment.replace(/\.git$/i, "").replace(/[^A-Za-z0-9._-]/g, "-");
    }

    currentTemplateUser() {
        const name = this.view.find("select[name='template']").val() || "";
        const template = this.templates.find((item) => item.name === name);
        return (template && template.defaultUser) || "ubuntu";
    }

    applyProviderPlaceholder() {
        const provider = this.view.find("select[name='provider']").val() || "auto";
        const placeholders = {
            auto: "git@github.com:acme/app.git",
            github: "git@github.com:acme/app.git",
            gerrit: "ssh://user@gerrit.example.com:29418/app",
            git: "https://git.example.com/acme/app.git",
        };
        this.view.find("input[name='projectUrl']").attr("placeholder", placeholders[provider] || placeholders.auto);
    }

    // GitHub and Gerrit URLs imply the provider, credential and destination:
    // derive them until the user overrides the corresponding field.
    updateRepositoryHints() {
        this.showPreflight(null, "");
        const urlInput = this.view.find("input[name='projectUrl']");
        const url = String(urlInput.val() || "").trim();
        const providerSelect = this.view.find("select[name='provider']");
        const detected = this.detectProvider(url);
        if (!this.providerTouched) {
            providerSelect.val(detected || "auto");
        }
        const selected = providerSelect.val() || "auto";
        const provider = selected === "auto" ? detected : selected;
        const badge = this.view.find("[data-repo-provider]");
        const hint = this.view.find("[data-repo-hint]");
        if (url && provider) {
            badge.removeClass("d-none").text(this.providerLabel(provider));
            hint.text(I18N.i("repository hint " + provider));
        } else {
            badge.addClass("d-none").text("");
            hint.text(I18N.i("repository hint empty"));
        }
        const sshURL = /^(git@|ssh:\/\/)/i.test(url);
        const keySelector = this.view.find("select[name='secretRef']");
        if (!this.authTouched) {
            const firstKey = keySelector.find("option").filter((_, option) => $(option).val() !== "").first();
            keySelector.val(sshURL && firstKey.length ? firstKey.val() : "");
        }
        const keyHint = this.view.find("[data-repo-key-hint]");
        if (sshURL && !keySelector.val()) {
            keyHint.removeClass("d-none").text(I18N.i("ssh repository key hint"));
        } else {
            keyHint.addClass("d-none").text("");
        }
        if (!this.pathTouched) {
            const repo = this.repositoryName(url);
            const user = this.currentTemplateUser();
            const home = user === "root" ? "/root" : `/home/${user}`;
            const derived = repo ? `${home}/${repo}` : "";
            this.view.find("input[name='path']").val(derived);
            this.view.find("[data-path-hint]").text(derived ? I18N.i("path derived hint") : "");
        }
    }

    resetBranchSelect(select) {
        select.empty().append(new Option(I18N.i("default branch"), ""));
    }

    setBranchValue(select, value) {
        const ref = String(value || "");
        if (ref !== "" && !select.find("option").filter((i, el) => el.value === ref).length) {
            select.append(new Option(ref, ref));
        }
        select.val(ref);
    }

    applyBranches(select, branches) {
        const current = String(select.val() || "");
        this.resetBranchSelect(select);
        const seen = new Set([""]);
        for (const branch of Array.isArray(branches) ? branches : []) {
            const value = String(branch || "").trim();
            if (value === "" || seen.has(value)) {
                continue;
            }
            seen.add(value);
            select.append(new Option(value, value));
        }
        if (current !== "" && !seen.has(current)) {
            select.append(new Option(current, current));
        }
        select.val(current);
    }

    showPreflight(ok, message) {
        const result = this.view.find("[data-preflight-result]");
        result.removeClass("text-muted text-success text-danger").text(message || "");
        if (!message) {
            result.addClass("d-none");
            return;
        }
        result.removeClass("d-none");
        if (ok === true) {
            result.addClass("text-success");
        } else if (ok === false) {
            result.addClass("text-danger");
        } else {
            result.addClass("text-muted");
        }
    }

    // Test the repository URL with the selected deploy key before creating the
    // environment; the server reuses the preflight run by environment.create.
    testProject() {
        if (this.pending) {
            return;
        }
        const url = Utils.repositoryURL(this.view.find("input[name='projectUrl']").val());
        if (!url) {
            this.showPreflight(false, I18N.i("project url required"));
            return;
        }
        const button = this.view.find("[data-test-project]");
        button.prop("disabled", true);
        this.showPreflight(null, I18N.i("testing"));
        const payload = {
            url: url,
            ref: String(this.view.find("select[name='ref']").val() || "").trim(),
            secretRef: this.view.find("select[name='secretRef']").val() || "",
            branches: true,
        };
        const autoUrl = Utils.repositoryURL(this.view.find("input[name='autoUrl']").val());
        if (autoUrl) {
            payload.auto = {
                url: autoUrl,
                ref: String(this.view.find("select[name='autoRef']").val() || "").trim(),
                secretRef: this.view.find("select[name='autoSecretRef']").val() || "",
            };
        }
        new EnvironmentPreflightApi().test(payload, (resp) => {
            button.prop("disabled", false);
            if (this.view[0].isConnected) {
                this.applyBranches(this.view.find("select[name='ref']"), resp && resp.branches);
                if (payload.auto) {
                    this.applyBranches(this.view.find("select[name='autoRef']"), resp && resp.autoBranches);
                }
                this.showPreflight(true, I18N.i("project reachable"));
            }
        }, (e, reason) => {
            button.prop("disabled", false);
            if (this.view[0].isConnected) {
                this.showPreflight(false, `${I18N.i("project unreachable")}: ${reason || I18N.i("request failed")}`);
            }
        });
    }

    testAutoRepository() {
        if (this.pending) {
            return;
        }
        const url = Utils.repositoryURL(this.view.find("input[name='autoUrl']").val());
        const result = this.view.find("[data-auto-preflight-result]");
        const show = (state, text) => {
            result.removeClass("d-none text-muted text-success text-danger")
                .addClass(state === true ? "text-success" : state === false ? "text-danger" : "text-muted")
                .text(text || "");
        };
        if (!url) {
            show(false, I18N.i("repository url required"));
            return;
        }
        let secretRef = String(this.view.find("select[name='autoSecretRef']").val() || "").trim();
        if (!secretRef) {
            secretRef = String(this.view.find("select[name='secretRef']").val() || "").trim();
        }
        const button = this.view.find("[data-test-auto]");
        button.prop("disabled", true);
        show(null, I18N.i("testing"));
        new EnvironmentPreflightApi().test({
            url: url,
            ref: String(this.view.find("select[name='autoRef']").val() || "").trim(),
            secretRef: secretRef,
            branches: true,
        }, (resp) => {
            button.prop("disabled", false);
            if (this.view[0].isConnected) {
                this.applyBranches(this.view.find("select[name='autoRef']"), resp && resp.branches);
                show(true, I18N.i("project reachable"));
            }
        }, (e, reason) => {
            button.prop("disabled", false);
            if (this.view[0].isConnected) {
                show(false, `${I18N.i("project unreachable")}: ${reason || I18N.i("request failed")}`);
            }
        });
    }

    data() {
        const values = {};
        this.view.find("form").serializeArray().forEach((item) => {
            values[item.name] = item.value;
        });
        const keys = String(values.sshKeys || "")
            .split(/\r?\n/)
            .map((key) => key.trim())
            .filter(Boolean);
        const project = {
            url: Utils.repositoryURL(values.projectUrl),
            ref: (values.ref || "").trim(),
            path: (values.path || "").trim(),
            postCreate: (values.postCreate || "").replace(/\r\n?/g, "\n").trim(),
        };
        if (values.secretRef) {
            project.auth = {type: "ssh_deploy_key", secretRef: values.secretRef};
        }
        const autoUrl = Utils.repositoryURL(values.autoUrl);
        if (autoUrl) {
            const auto = {url: autoUrl};
            if ((values.autoRef || "").trim()) auto.ref = values.autoRef.trim();
            if ((values.autoPath || "").trim()) auto.path = values.autoPath.trim();
            if ((values.autoDir || "").trim()) auto.dir = values.autoDir.trim();
            if (values.autoSecretRef) {
                auto.auth = {type: "ssh_deploy_key", secretRef: values.autoSecretRef};
            }
            project.auto = auto;
        }
        return {
            name: (values.name || "").trim(),
            template: values.template || "",
            clone: values.clone || "linked",
            project: project,
            sshKeys: keys,
        };
    }

    template() {
        return this.compile(`
        <div class="modal-dialog modal-dialog-centered modal-lg create-modal create-modal-scrollable environment-create-modal" role="document">
        <div class="modal-content">
            <div class="modal-header">
                <h7 class="page-head">
                    <span class="page-mark tone-sky"><i class="bi bi-box-seam" aria-hidden="true"></i></span>
                    <span class="page-head-text">
                        <span class="page-head-title" id="envCreateTitle">{{'new project environment' | i}}</span>
                    </span>
                </h7>
            </div>
            <div class="alert alert-danger mx-3 mt-3 mb-0 d-none" data-environment-error role="alert"></div>
            <div class="modal-body">
                <div class="row env-wizard-layout">
                    <div class="col-3 border-right">
                        <ul id="envCreateSteps" class="nav flex-column nav-pills env-wizard-steps" role="tablist">
                    <li class="nav-item">
                        <a class="nav-link" href="#" data-step="0" data-target="#env-pane-basics">1. {{'environment basics' | i}}</a>
                    </li>
                    <li class="nav-item">
                        <a class="nav-link" href="#" data-step="1" data-target="#env-pane-repository">2. {{'git repository' | i}}</a>
                    </li>
                    <li class="nav-item">
                        <a class="nav-link" href="#" data-step="2" data-target="#env-pane-automation">3. {{'automation repository' | i}}</a>
                    </li>
                            <li class="nav-item">
                                <a class="nav-link" href="#" data-step="3" data-target="#env-pane-guest">4. {{'guest configuration' | i}}</a>
                            </li>
                        </ul>
                    </div>
                    <div class="col-9">
                <form>
                    <section id="env-pane-basics" class="card env-step-pane" aria-labelledby="envBasicsHeading">
                        <h2 class="card-header" id="envBasicsHeading">{{'environment basics' | i}}</h2>
                        <div class="card-body">
                            <div class="form-row">
                                <div class="form-group col-12 col-md-6 mb-2">
                                    <label for="envName" class="col-form-label-sm">{{'environment name' | i}}</label>
                                    <input type="text" class="form-control form-control-sm" id="envName"
                                           name="name" value="" placeholder="app-dev"/>
                                </div>
                                <div class="form-group col-12 col-md-6 mb-2">
                                    <label for="envTemplate" class="col-form-label-sm">{{'template' | i}}</label>
                                    <select class="select-lg" id="envTemplate" name="template"
                                            aria-describedby="envTemplateSummary"></select>
                                </div>
                                <div class="form-group col-12 col-md-6 mb-2">
                                    <label for="envClone" class="col-form-label-sm">{{'clone mode' | i}}</label>
                                    <select class="select-lg" id="envClone" name="clone">
                                        <option value="linked" selected>{{'linked clone' | i}}</option>
                                        <option value="full">{{'full clone' | i}}</option>
                                    </select>
                                </div>
                                <div id="envTemplateSummary" class="col-12 form-text text-muted mt-0 mb-0"></div>
                            </div>
                        </div>
                    </section>
                    <section id="env-pane-repository" class="card env-step-pane d-none" aria-labelledby="envRepositoryHeading">
                        <h2 class="card-header" id="envRepositoryHeading">{{'git repository' | i}}</h2>
                        <div class="card-body">
                            <div class="form-row">
                                <div class="form-group col-12 col-md-4">
                                    <label for="envProvider" class="col-form-label-sm">{{'repository provider' | i}}</label>
                                    <select class="select-lg" id="envProvider" name="provider">
                                        <option value="auto" selected>{{'auto detect' | i}}</option>
                                        <option value="github">GitHub</option>
                                        <option value="gerrit">Gerrit</option>
                                        <option value="git">{{'other git' | i}}</option>
                                    </select>
                                </div>
                                <div class="form-group col-12 col-md-8">
                                    <label for="envProject" class="col-form-label-sm">{{'project url' | i}}</label>
                                    <div class="input-group input-group-sm">
                                        <input type="text" class="form-control form-control-sm" id="envProject"
                                               name="projectUrl" value="" placeholder="git@github.com:acme/app.git"/>
                                        <div class="input-group-append">
                                            <button type="button" class="btn btn-outline-info" data-test-project>
                                                <i class="bi bi-plug" aria-hidden="true"></i>{{'test access' | i}}
                                            </button>
                                        </div>
                                    </div>
                                    <div class="form-text text-muted mb-0" aria-live="polite">
                                        <span class="badge badge-secondary mr-1 d-none" data-repo-provider></span>
                                        <span data-repo-hint></span>
                                    </div>
                                    <div class="form-text mb-0 d-none" data-preflight-result role="status" aria-live="polite"></div>
                                </div>
                                <div class="form-group col-12 col-md-6">
                                    <label for="envSecret" class="col-form-label-sm">{{'deploy key' | i}}</label>
                                    <select class="select-lg" id="envSecret" name="secretRef"></select>
                                    <small class="form-text text-warning d-none mb-0" data-repo-key-hint></small>
                                </div>
                                <div class="form-group col-12 col-md-6">
                                    <label for="envRef" class="col-form-label-sm">{{'git ref' | i}}</label>
                                    <select class="form-control form-control-sm" id="envRef" name="ref">
                                        <option value="">{{'default branch' | i}}</option>
                                    </select>
                                    <small class="form-text text-muted mb-0">{{'git ref hint' | i}}</small>
                                </div>
                            </div>
                        </div>
                    </section>
                    <section id="env-pane-automation" class="card env-step-pane d-none" aria-labelledby="envAutoHeading">
                        <h2 class="card-header" id="envAutoHeading">{{'automation repository' | i}}</h2>
                        <div class="card-body">
                            <p class="form-text text-muted mt-0">{{'automation repository hint' | i}}</p>
                            <div class="form-row">
                                <div class="form-group col-12 col-md-8">
                                    <label for="envAutoUrl" class="col-form-label-sm">{{'automation repo url' | i}}</label>
                                    <div class="input-group input-group-sm">
                                        <input type="text" class="form-control form-control-sm" id="envAutoUrl"
                                               name="autoUrl" value="" placeholder="git@github.com:acme/star-auto.git"/>
                                        <div class="input-group-append">
                                            <button type="button" class="btn btn-outline-info" data-test-auto>
                                                <i class="bi bi-plug" aria-hidden="true"></i>{{'test access' | i}}
                                            </button>
                                        </div>
                                    </div>
                                    <div class="form-text mb-0 d-none" data-auto-preflight-result role="status" aria-live="polite"></div>
                                </div>
                                <div class="form-group col-12 col-md-4">
                                    <label for="envAutoSecret" class="col-form-label-sm">{{'automation deploy key' | i}}</label>
                                    <select class="select-lg" id="envAutoSecret" name="autoSecretRef"></select>
                                    <small class="form-text text-muted mb-0">{{'automation deploy key hint' | i}}</small>
                                </div>
                                <div class="form-group col-12 col-md-5">
                                    <label for="envAutoRef" class="col-form-label-sm">{{'automation git ref' | i}}</label>
                                    <select class="form-control form-control-sm" id="envAutoRef" name="autoRef">
                                        <option value="">{{'default branch' | i}}</option>
                                    </select>
                                </div>
                                <div class="form-group col-12 col-md-7">
                                    <label for="envAutoPath" class="col-form-label-sm">{{'automation guest path' | i}}</label>
                                    <input type="text" class="form-control form-control-sm" id="envAutoPath"
                                           name="autoPath" value="" placeholder="/home/ubuntu/star-auto"/>
                                </div>
                                <div class="form-group col-12 col-md-5 mb-0">
                                    <label for="envAutoDir" class="col-form-label-sm">{{'automation scripts dir' | i}}</label>
                                    <input type="text" class="form-control form-control-sm" id="envAutoDir"
                                           name="autoDir" value="" placeholder=".star/auto"/>
                                </div>
                            </div>
                        </div>
                    </section>
                    <section id="env-pane-guest" class="card env-step-pane d-none" aria-labelledby="envGuestHeading">
                        <h2 class="card-header" id="envGuestHeading">{{'guest configuration' | i}}</h2>
                        <div class="card-body">
                            <div class="form-group">
                                <label for="envPath" class="col-form-label-sm">{{'guest path' | i}}</label>
                                <input type="text" class="form-control form-control-sm" id="envPath"
                                       name="path" value="" placeholder="/home/ubuntu/repo"/>
                                <small class="form-text text-muted mb-0" data-path-hint></small>
                            </div>
                            <div class="form-group">
                                <button type="button" class="btn btn-link btn-sm p-0 text-left"
                                        data-toggle="collapse" data-target="#envPostCollapse"
                                        aria-expanded="false" aria-controls="envPostCollapse">
                                    <i class="bi bi-chevron-right" aria-hidden="true"></i>{{'post create command' | i}}
                                </button>
                                <div class="collapse" id="envPostCollapse">
                                    <div class="pt-2">
                                        <textarea class="form-control form-control-sm" id="envPost" name="postCreate" rows="4"
                                                  placeholder="sudo apt install -y make&#10;make test" aria-describedby="envPostHint"></textarea>
                                        <small class="form-text text-muted" id="envPostHint">{{'post create commands hint' | i}}</small>
                                    </div>
                                </div>
                            </div>
                            <div class="form-group">
                                <label for="envSshKeys" class="col-form-label-sm">{{'ssh public keys' | i}}</label>
                                <textarea class="form-control form-control-sm" id="envSshKeys" name="sshKeys"
                                          rows="2" placeholder="{{'ssh public keys hint' | i}}"></textarea>
                            </div>
                        </div>
                    </section>
                </form>
                    </div>
                </div>
            </div>
            <div class="modal-footer">
                <button type="button" name="cancel-btn" class="btn btn-outline-dark btn-sm">
                    <i class="bi bi-x-lg" aria-hidden="true"></i>{{'cancel' | i}}
                </button>
                <button type="button" id="envCreatePrev" class="btn btn-outline-dark btn-sm">
                    <i class="bi bi-chevron-left" aria-hidden="true"></i>{{'previous' | i}}
                </button>
                <button type="button" id="envCreateNext" class="btn btn-outline-info btn-sm">
                    {{'next' | i}}<i class="bi bi-chevron-right" aria-hidden="true"></i>
                </button>
                <button type="button" name="finish-btn" id="envCreateSubmit" class="btn btn-outline-success btn-sm">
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
            createLabel: this.can("instance:rw") ? I18N.i("new environment") : "",
            head: `
                <th>${I18N.i("name")}</th>
                <th>${I18N.i("template")}</th>
                <th>${I18N.i("project")}</th>
                <th>${I18N.i("guest")}</th>
                <th>${I18N.i("owner")}</th>
                <th>${I18N.i("created")}</th>`,
            table: {columns: this.columns},
            modals: `
            <div id="envSshModal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true">
                <div class="modal-dialog modal-dialog-centered modal-lg" role="document"></div>
            </div>
            <div id="envDiagnosticsModal" class="modal fade detail-modal" tabindex="-1" role="dialog"
                 aria-labelledby="envDiagnosticsTitle" aria-hidden="true"></div>
            <div id="envLogModal" class="modal fade detail-modal" tabindex="-1" role="dialog"
                 aria-labelledby="envLogTitle" aria-hidden="true">
                <div class="modal-dialog modal-dialog-centered modal-lg" role="document">
                    <div class="modal-content">
                        <div class="modal-header">
                            <h5 class="modal-title" id="envLogTitle" data-log-title></h5>
                            <button type="button" class="close" data-dismiss="modal" aria-label="${I18N.i("close")}">
                                <span aria-hidden="true">&times;</span>
                            </button>
                        </div>
                        <div class="modal-body">
                            <p class="small text-muted mb-2" data-log-status role="status" aria-live="polite"></p>
                            <pre class="bootstrap-log mb-0" data-log-content></pre>
                        </div>
                        <div class="modal-footer">
                            <button type="button" class="btn btn-outline-info btn-sm" data-log-refresh>
                                <i class="bi bi-arrow-clockwise" aria-hidden="true"></i>${I18N.i("refresh")}
                            </button>
                            <button type="button" class="btn btn-outline-dark btn-sm" data-dismiss="modal">
                                <i class="bi bi-x-lg" aria-hidden="true"></i>${I18N.i("close")}
                            </button>
                        </div>
                    </div>
                </div>
            </div>`,
        });
    }

    // The bootstrap transcript is a per-row follow-up action in the detail
    // dialog: clone and post-create output lives inside the guest.
    detailActions() {
        const actions = [{
            label: "view bootstrap log",
            icon: "bi-terminal",
            run: (item) => this.openLog(item),
        }, {
            label: "diagnostics",
            icon: "bi-shield-check",
            run: (item) => this.openDiagnostics(item),
        }];
        if (this.can("instance:rw")) {
            actions.push({
                label: "clone environment",
                icon: "bi-files",
                run: (item) => this.cloneEnvironment(item),
            });
        }
        // Refresh stays in the dialog so a borrowed definition can pick up
        // guest state, project settings and bootstrap progress without
        // reopening the list. The action runs in place (see close: false).
        actions.push({
            label: "refresh",
            icon: "bi-arrow-clockwise",
            close: false,
            run: (item) => this.refreshDetail(item),
        });
        return actions;
    }

    refreshDetail(item) {
        if (!item || this.detailRefreshing) {
            return;
        }
        const name = item.name;
        this.detailRefreshing = true;
        new EnvironmentApi().get(name, (fresh) => {
            this.detailRefreshing = false;
            if (!this.detailItem || this.detailItem.name !== name || !this.view[0].isConnected) {
                return;
            }
            this.detailItem = fresh;
            const index = this.items.findIndex((entry) => entry.name === name);
            if (index >= 0) {
                this.items[index] = fresh;
            }
            this.detailActionItems = this.detailActions(fresh) || [];
            this.q("[data-detail-title]").text(this.detailTitle(fresh));
            this.q("[data-detail-content]").html(this.detailBody(fresh));
            this.renderDetailActions();
        }, (e, reason) => {
            this.detailRefreshing = false;
            this.fail(e, reason);
        });
    }

    // cloneEnvironment copies the selected environment into the New
    // Environment dialog so it can be duplicated with a new name.
    cloneEnvironment(item) {
        if (!item) {
            return;
        }
        this.createWid.reset(this.createWid.templates, this.createWid.keys);
        this.createWid.fill(item);
        this.q("#createDialogModal").modal("show");
    }

    openDiagnostics(item) {
        if (!item) {
            return;
        }
        this.diagnosticsWid.setTarget({
            uuid: item.instance || item.instanceName || "",
            name: item.name,
            environment: item.name,
        });
        this.q("#envDiagnosticsModal").modal("show");
    }

    openLog(item) {
        if (!item) {
            return;
        }
        this.logItem = item;
        this.logPrinted = "";
        const modal = this.q("#envLogModal");
        this.q("[data-log-title]").text(`${I18N.i("bootstrap log")} · ${item.name}`);
        this.q("[data-log-status]").text(I18N.i("bootstrap log hint"));
        this.q("[data-log-content]").text("");
        this.q("[data-log-refresh]").off("click.envlog").on("click.envlog", () => this.loadLog(true));
        modal.off("hidden.bs.modal.envlog").on("hidden.bs.modal.envlog", () => this.stopLogTimer());
        modal.modal("show");
        this.loadLog(true);
    }

    stopLogTimer() {
        if (this.logTimer) {
            clearInterval(this.logTimer);
            this.logTimer = 0;
        }
    }

    loadLog(reset) {
        if (!this.logItem) {
            return;
        }
        if (reset) {
            this.stopLogTimer();
            this.logPrinted = "";
        }
        const name = this.logItem.name;
        new EnvironmentApi().log(name, (resp) => {
            // A slower reply for a previous environment must not overwrite the
            // dialog that is open now.
            if (!this.logItem || this.logItem.name !== name) {
                return;
            }
            const bootstrap = (resp && resp.bootstrap) || {};
            const status = [`${I18N.i("state")}: ${bootstrapStateLabel(bootstrap.state)}`];
            if (bootstrap.stage) {
                status.push(bootstrapStageLabel(bootstrap.stage));
            }
            if (bootstrap.state === "failed") {
                status.push(`${I18N.i("bootstrap exit code")}: ${bootstrap.exitCode || 0}`);
            }
            if (resp && resp.truncated) {
                status.push(I18N.i("bootstrap log truncated"));
            }
            this.q("[data-log-status]").text(status.join(" · "));
            const text = (resp && resp.log) || "";
            if (text !== this.logPrinted) {
                const content = this.q("[data-log-content]");
                if (text) {
                    // The transcript is serial console output, so replay its
                    // terminal sequences instead of showing them as garbage.
                    content.html(ansiToHtml(text));
                } else {
                    content.text(I18N.i("bootstrap log empty"));
                }
                const node = content[0];
                if (node) {
                    node.scrollTop = node.scrollHeight;
                }
                this.logPrinted = text;
            }
            // Keep following while cloud-init is still working.
            if (bootstrap.state === "running" || bootstrap.state === "pending") {
                if (!this.logTimer) {
                    this.logTimer = setInterval(() => this.loadLog(false), 2000);
                }
            } else {
                this.stopLogTimer();
            }
        }, (e, reason) => {
            this.stopLogTimer();
            this.q("[data-log-status]").text(`${I18N.i("bootstrap log unavailable")}: ${reason || ""}`);
            this.q("[data-log-content]").text("");
            this.fail(e, reason);
        });
    }

    tableActions() {
        const actions = [
            {
                label: "ssh access",
                icon: "bi-terminal",
                enabled: (items) => items.length === 1 && Boolean(items[0].instance),
                run: ([item]) => this.openSSH(item.instance),
            },
            {
                label: "diagnostics",
                icon: "bi-shield-check",
                enabled: (items) => items.length === 1,
                run: ([item]) => this.openDiagnostics(item),
            },
        ];
        if (this.can("instance:rw")) {
            actions.push({
                label: "clone environment",
                icon: "bi-files",
                enabled: (items) => items.length === 1,
                run: ([item]) => this.cloneEnvironment(item),
            }, this.removalAction({success: "environment deleted", divider: true}));
        }
        return actions;
    }

    loading() {
        this.diagnosticsWid = new DiagnosticsWid({
            id: this.parent + " #envDiagnosticsModal",
            onError: (e, reason) => this.fail(e, reason),
            sshFactory: (selector, target) => new SshInfoWid({
                id: selector, uuid: target.uuid, embedded: true,
            }),
        });
        this.createWid = new EnvironmentCreateWid({id: this.createModal});
        this.createWid.onsubmit(() => { this.create(); return false; });
        this.q("#createDialogModal").attr("aria-labelledby", "envCreateTitle")
            .on("shown.bs.modal.environment", () => {
                this.createWid.showStep(0);
                this.createWid.view.find(".modal-body").scrollTop(0);
            })
            .on("hide.bs.modal.environment", (event) => {
                if (this.createWid.pending) event.preventDefault();
            });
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
        if (this.createWid.pending) return;
        const data = this.createWid.data();
        if (!data.name) {
            this.createWid.showError(I18N.i("environment name required"));
            return;
        }
        if (!data.template) {
            this.createWid.showError(I18N.i("template required"));
            return;
        }
        if (!data.project.url) {
            this.createWid.showError(I18N.i("project url required"));
            return;
        }
        this.createWid.showError("");
        this.createWid.setBusy(true);
        this.api.create(data, (resp) => {
            this.createWid.setBusy(false);
            if (!this.view[0].isConnected) return;
            if (resp?.taskId) {
                const query = new URLSearchParams(Location.query());
                query.set("tab", "tasks");
                query.set("task", resp.taskId);
                this.q("#createDialogModal").one("hidden.bs.modal.environmenttask", () => {
                    Location.href("#/automation?" + query.toString());
                });
                this.createWid.hide();
                return;
            }
            this.createWid.hide();
            this.done(I18N.i("environment created"));
            this.refresh();
            const environment = resp && resp.environment;
            if (environment && environment.instance) {
                this.openSSH(environment.instance);
            }
        }, (e, reason) => {
            this.createWid.setBusy(false);
            if (this.view[0].isConnected) this.createWid.showError(reason || I18N.i("request failed"));
        });
    }

    detailTitle() {
        return I18N.i("environment details");
    }

    detailFields(item) {
        const project = item.project || {};
        const auth = project.auth && project.auth.secretRef ? project.auth.secretRef : "";
        const keys = Array.isArray(item.sshKeys) ? item.sshKeys : [];
        const resources = item.resources || {};
        const fields = [
            ["name", this.esc(item.name)],
            ["template", this.esc(item.template || "-")],
            ["image", this.esc(item.image || "-")],
            ["clone mode", this.esc(item.clone || "linked")],
            ["project", project.url ? `<code class="text-break">${this.esc(project.url)}</code>` : "-"],
            ["git ref", this.esc(project.ref || "-")],
            ["guest path", this.esc(project.path || "-")],
            ["deploy key", this.esc(auth || I18N.i("public repository no key"))],
        ];
        if (project.postCreate) {
            fields.push(["post create command", `<pre class="mb-0">${this.esc(project.postCreate)}</pre>`]);
        }
        if (project.auto) {
            const auto = project.auto || {};
            fields.push(["automation repository",
                auto.url ? `<code class="text-break">${this.esc(auto.url)}</code>` : "-"]);
            if (auto.ref) fields.push(["automation git ref", this.esc(auto.ref)]);
            if (auto.path) fields.push(["automation guest path", this.esc(auto.path)]);
            if (auto.dir) fields.push(["automation scripts dir", this.esc(auto.dir)]);
            const autoAuth = auto.auth && auto.auth.secretRef ? auto.auth.secretRef : "";
            if (autoAuth) fields.push(["automation deploy key", this.esc(autoAuth)]);
        }
        fields.push(["ssh public keys", keys.length
            ? `<ol class="pl-3 mb-0">${keys.map((key) => `<li><code class="text-break">${this.esc(key)}</code></li>`).join("")}</ol>`
            : "-"]);
        fields.push(["resources", resources.cpu || resources.mem
            ? [resources.cpu ? `${this.esc(resources.cpu)} vCPU` : "", resources.mem ? this.esc(Utils.memInG(resources.mem)) : ""]
                .filter(Boolean).join(" · ") : "-"]);
        fields.push(["owner", this.esc(item.owner || "-")]);
        fields.push(["guest", item.instanceName
            ? `<a href="${this.esc(this.url("#/guest/" + encodeURIComponent(item.instanceName)))}">${this.esc(item.instanceName)}</a>`
            : "-"]);
        fields.push(["created", this.timestamp(item.createdAt) || "-"]);
        return fields;
    }

    renderTable() {
        if (this.items.length === 0) {
            this.renderRows(this.emptyRow(this.columns, I18N.i("no environments")));
            return;
        }
        let html = "";
        for (const [index, item] of this.items.entries()) {
            const project = item.project || {};
            const auth = project.auth && project.auth.secretRef ? project.auth.secretRef : "";
            html += `
            <tr data-detail="${index}">
                ${this.rowSelection(index, item.name)}
                <td class="font-weight-bold">${this.esc(item.name)}</td>
                <td>${this.esc(item.template || item.image || "-")}
                    ${item.template && item.image ? `<div class="small text-muted">${this.esc(item.image)}</div>` : ""}</td>
                <td><code>${this.esc(project.url || "")}</code>${project.ref ? ` <span class="badge badge-secondary">${this.esc(project.ref)}</span>` : ""}
                    ${auth ? `<div class="small text-muted">${I18N.i("deploy key")}: ${this.esc(auth)}</div>` : ""}</td>
                <td>${this.esc(item.instanceName || "-")}</td>
                <td>${this.esc(item.owner || "-")}</td>
                <td>${this.timestamp(item.createdAt)}</td>
            </tr>`;
        }
        this.renderRows(html);
    }

    openSSH(uuid) {
        if (!uuid) {
            return;
        }
        const modal = this.parent + " #envSshModal";
        new SshInfoWid({id: modal, uuid: uuid});
        $(modal).modal("show");
    }
}
