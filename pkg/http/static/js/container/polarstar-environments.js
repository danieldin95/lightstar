import {PolarStarPage, stateClass, stateLabel} from "./polarstar-guests.js";
import {ClusterApi} from "../api/clusterapi.js";
import {Alert} from "../lib/alert.js";
import {I18N} from "../lib/i18n.js";
import {hideModal} from "../lib/modal.js";
import {formatShortTime} from "../lib/time.js";

// Environment states are manager task phases; map them onto the shared status
// classes so the list and the detail badge scan like the guest/network tables.
function environmentStateClass(state) {
    const value = String(state || "").toLowerCase();
    switch (value) {
    case "ready":
        return "st-active";
    case "failed":
    case "error":
        return "st-crashed";
    case "creating":
    case "pending":
    case "deleting":
        return "st-building";
    default:
        return stateClass(value);
    }
}

function environmentStateLabel(state) {
    const value = String(state || "").toLowerCase();
    switch (value) {
    case "creating":
        return I18N.i("creating");
    case "deleting":
        return I18N.i("deleting");
    default:
        return stateLabel(value);
    }
}

// Cluster task states are the same catalogue the task pages use; unknown
// values stay readable and are shown verbatim.
function taskStateLabel(state) {
    const value = String(state || "").toLowerCase();
    const key = `task state ${value}`;
    const text = I18N.i(key);
    return text === key ? String(state || "") : text;
}

// Unique non-empty values in their original order (member node names).
function uniqueValues(values) {
    const seen = new Set();
    const result = [];
    for (const value of values) {
        const text = String(value || "");
        if (text === "" || seen.has(text)) {
            continue;
        }
        seen.add(text);
        result.push(text);
    }
    return result;
}

function environmentMember(member) {
    member = member || {};
    const node = member.node ? String(member.node) : "";
    const instance = member.instance ? String(member.instance) : "";
    const state = member.state ? String(member.state).toLowerCase() : "";
    return {
        name: member.name ? String(member.name) : "",
        node,
        template: member.template ? String(member.template) : "",
        image: member.image ? String(member.image) : "",
        clone: member.clone ? String(member.clone) : "",
        instance,
        instanceName: member.instanceName ? String(member.instanceName) : "",
        instanceHref: instance
            ? `#/guests/${encodeURIComponent(node)}/${encodeURIComponent(instance)}`
            : "",
        instanceText: member.instanceName ? String(member.instanceName) : instance,
        state,
        stateClass: environmentStateClass(state),
        stateLabel: environmentStateLabel(state),
        error: member.error ? String(member.error) : "",
    };
}

// normalizeEnvironment folds the manager's managed record (with its members)
// and the node-local aggregated item into one view model shared by the list and
// the detail views. Node names and UUIDs are URL-encoded before they become
// links, and only http(s) project URLs become anchors.
function normalizeEnvironment(item) {
    item = item || {};
    const members = (Array.isArray(item.members) ? item.members : []).map(environmentMember);
    const managed = item.managed === true;
    const first = members[0] || {};
    const node = item.node
        ? String(item.node)
        : uniqueValues(members.map((member) => member.node)).join(", ");
    const name = item.name ? String(item.name) : "";
    const owner = item.owner ? String(item.owner) : "";
    const template = item.template ? String(item.template) : (item.image ? String(item.image) : "");
    const project = item.project || {};
    const projectURL = project.url ? String(project.url) : "";
    const projectRef = project.ref ? String(project.ref) : "";
    const projectHref = /^https?:\/\//i.test(projectURL) ? projectURL : "";
    const projectText = projectURL
        ? `${projectURL}${projectRef ? ` @ ${projectRef}` : ""}`
        : "—";
    const instance = item.instance ? String(item.instance) : (first.instance || "");
    const instanceName = item.instanceName ? String(item.instanceName) : (first.instanceName || "");
    const instanceNode = first.node || node;
    const createdAt = item.createdAt ? String(item.createdAt) : "";
    const state = (item.state ? String(item.state) : (first.state || "")).toLowerCase();
    const taskID = item.taskId ? String(item.taskId) : "";
    const error = item.error ? String(item.error) : (first.error || "");
    return {
        members,
        managed,
        name,
        node: node || "—",
        local: node === "localhost",
        owner: owner || "—",
        template: template || "—",
        image: item.image ? String(item.image) : "",
        clone: item.clone ? String(item.clone) : "",
        projectURL,
        projectRef,
        projectPath: project.path ? String(project.path) : "",
        postCreate: project.postCreate ? String(project.postCreate) : "",
        secretRef: project.auth && project.auth.secretRef ? String(project.auth.secretRef) : "",
        projectHref,
        projectText,
        projectTitle: projectURL,
        instance,
        instanceName,
        instanceHref: instance
            ? `#/guests/${encodeURIComponent(instanceNode)}/${encodeURIComponent(instance)}`
            : "",
        instanceText: instanceName || instance || "—",
        instanceTitle: instance,
        state,
        stateClass: environmentStateClass(state),
        stateLabel: state ? environmentStateLabel(state) : "—",
        taskID,
        error,
        createdAt,
        createdText: createdAt ? formatShortTime(createdAt) : "—",
        search: [node, name, owner, template, projectURL, projectRef, instanceName, instance, state, taskID]
            .join(" ").toLowerCase(),
    };
}

const ENVIRONMENT_MEMBERS_TEMPLATE = `
        <h3 class="h6 text-uppercase text-muted mt-4 mb-2">{{'environment members' | i}}</h3>
        <div class="card-body-tbl">
            <table class="table table-striped">
                <thead>
                <tr>
                    <th>{{'member' | i}}</th>
                    <th>{{'node' | i}}</th>
                    <th>{{'template' | i}}</th>
                    <th>{{'clone mode' | i}}</th>
                    <th>{{'state' | i}}</th>
                    <th>{{'instance' | i}}</th>
                    <th>{{'error' | i}}</th>
                </tr>
                </thead>
                <tbody>
                {{if members.length === 0}}
                <tr><td colspan="7" class="text-center text-muted">{{'no environment members' | i}}</td></tr>
                {{/if}}
                {{each members member}}
                <tr>
                    <td>{{member.name !== '' ? member.name : '—'}}</td>
                    <td class="cell-node-name text-nowrap">
                        <span class="node-name">{{member.node}}</span>
                    </td>
                    <td>{{member.template !== '' ? member.template : (member.image !== '' ? member.image : '—')}}</td>
                    <td>{{member.clone !== '' ? member.clone : '—'}}</td>
                    <td>
                        {{if member.state}}
                        <span class="{{member.stateClass}}" data-state="{{member.state}}">{{member.stateLabel}}</span>
                        {{else}}—{{/if}}
                    </td>
                    <td>
                        {{if member.instanceHref}}
                        <a href="{{member.instanceHref}}"
                           title="{{member.instance}}">{{member.instanceText}}</a>
                        {{else}}—{{/if}}
                    </td>
                    <td class="text-danger small">{{member.error}}</td>
                </tr>
                {{/each}}
                </tbody>
            </table>
        </div>`;

class EnvironmentPage extends PolarStarPage {
    // The record already has a task ID. The task endpoint adds live progress.
    loadTask(taskID, state) {
        if (!taskID) {
            return;
        }
        this.api.task(taskID, (task) => {
            if (!this.alive || !task) {
                return;
            }
            const parts = [];
            if (task.state) {
                parts.push(taskStateLabel(task.state));
            }
            if (task.stage) {
                parts.push(String(task.stage));
            }
            let text = parts.join(" · ");
            const progress = Number(task.progress) || 0;
            if (progress > 0) {
                text += ` (${progress}%)`;
            }
            if (task.error) {
                text += ` · ${String(task.error)}`;
            }
            state.text(text || "—");
        }, () => {
            // The environment record still provides the task ID and state.
        });
    }

    confirmDelete(name, onDeleted, showError) {
        this.confirm({
            title: "confirm delete environment",
            prompt: "are you sure you want to delete",
            name,
            hint: "delete environment warning",
        }, () => {
            this.api.deleteEnvironment(name, () => {
                if (!this.alive) {
                    return;
                }
                Alert.success(this.api.tasks, I18N.i("environment deleted"));
                document.dispatchEvent(new Event("polarstar:stats"));
                onDeleted();
            }, (err) => {
                if (!this.alive) {
                    return;
                }
                let message = this.reason(err);
                if (Number(err && err.status) === 409) {
                    message = `${message} · ${I18N.i("delete environment while creating")}`;
                }
                if (showError) {
                    showError(message);
                }
                Alert.danger(this.api.tasks, message);
            });
        });
    }
}

// Automation environments aggregated across nodes: a guest template plus a git
// project. The manager can delete managed environments from their details.
export class Environments extends EnvironmentPage {
    // {
    //    parent: "#container",
    // }
    constructor(props) {
        super(Object.assign({
            parent: "#container",
            title: "environments",
            description: "cluster environments description",
            icon: "bi-box-seam",
            tone: "tone-amber",
            filter: "filter cluster environments",
            loading: "loading cluster environments",
            empty: "no cluster environments",
            failed: "failed to load cluster environments",
            count: "cluster environments count",
        }, props || {}));
        this.render();
        this.loading();
    }

    toolbar() {
        if (!this.writer) {
            return "";
        }
        return `
        <button id="create" type="button" class="btn btn-outline-info btn-sm mr-2">
            <i class="bi bi-plus-lg" aria-hidden="true"></i>{{'create environment' | i}}
        </button>`;
    }

    modals() {
        const create = this.writer
            ? '<div id="create-modal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true"></div>'
            : "";
        return `
        <div id="environment-detail-host"></div>
        ${create}`;
    }

    loading() {
        super.loading();
        $(this.id("#table-body"))
            .off("click.polarstar", ".js-environment-detail")
            .on("click.polarstar", ".js-environment-detail", (e) => {
                const trigger = $(e.currentTarget);
                const row = trigger.closest("tr");
                const item = this.items.find((item) =>
                    item.node === row.attr("data-node") && item.name === row.attr("data-name"));
                if (item) {
                    this.openDetail(item, trigger);
                }
            });
        if (!this.writer) {
            return;
        }
        this.renderCreate();
        $(this.id("#create")).off("click").on("click", () => this.openCreate());
    }

    destroy() {
        super.destroy();
        const modal = this.formModal("#environment-detail-modal");
        const instance = modal.data("bs.modal");
        if (instance && instance._isShown) {
            // A member link can change the route while Bootstrap traps focus.
            $(document).off("focusin.bs.modal");
            $(window).off("resize.bs.modal");
        }
    }

    headers() {
        return `
                            <th>{{'node' | i}}</th>
                            <th>{{'name' | i}}</th>
                            <th>{{'state' | i}}</th>
                            <th>{{'owner' | i}}</th>
                            <th>{{'template' | i}}</th>
                            <th>{{'project' | i}}</th>
                            <th>{{'instance' | i}}</th>
                            <th>{{'created at' | i}}</th>`;
    }

    columnCount() {
        return 8;
    }

    fetch(done, fail) {
        // The aggregated list is small; request the manager maximum in one
        // page and let the shared pager/filter slice it client-side.
        this.api.environments({limit: 1000}, done, fail);
    }

    normalize(resp) {
        const items = (resp && Array.isArray(resp.items)) ? resp.items : [];
        return items.map(normalizeEnvironment);
    }

    renderRows(items) {
        $(this.id("#table-body")).html(this.compile(`
            {{if (items.length === 0)}}
            <tr id="empty-row"><td colspan="8" class="text-center text-muted">
                <i class="bi bi-box-seam" aria-hidden="true"></i>
                {{'no cluster environments' | i}}
            </td></tr>
            {{/if}}
            {{each items v}}
            <tr class="js-row" data-search="{{v.search}}" data-node="{{v.node}}" data-name="{{v.name}}">
                <td class="cell-node-name text-nowrap">
                    <span class="node-name">{{v.node}}</span>
                    {{if v.local}}<span class="node-role-badge is-local">{{'local' | i}}</span>{{/if}}
                </td>
                <td>
                    {{if v.name}}
                    <button type="button" class="btn btn-link btn-sm p-0 js-environment-detail">{{v.name}}</button>
                    {{/if}}
                </td>
                <td class="text-nowrap">
                    {{if v.state}}
                    <span class="{{v.stateClass}}" data-state="{{v.state}}"
                          {{if v.error}}title="{{v.error}}"{{/if}}>{{v.stateLabel}}</span>
                    {{if v.taskID}}<div class="small text-muted"><code>{{v.taskID}}</code></div>{{/if}}
                    {{else}}—{{/if}}
                </td>
                <td>{{v.owner}}</td>
                <td>{{v.template}}</td>
                <td>
                    {{if v.projectHref}}
                    <a href="{{v.projectHref}}" target="_blank" rel="noopener noreferrer"
                       title="{{v.projectTitle}}">{{v.projectText}}</a>
                    {{else}}
                    <span title="{{v.projectTitle}}">{{v.projectText}}</span>
                    {{/if}}
                </td>
                <td>
                    {{if v.instanceHref}}
                    <a href="{{v.instanceHref}}" title="{{v.instanceTitle}}">{{v.instanceText}}</a>
                    {{else}}
                    {{v.instanceText}}
                    {{/if}}
                </td>
                <td class="text-nowrap" title="{{v.createdAt}}">{{v.createdText}}</td>
            </tr>
            {{/each}}
            <tr id="filter-empty" class="d-none">
                <td colspan="8" class="text-center text-muted">{{'no matching entries' | i}}</td>
            </tr>`, {items: items}));
    }

    openDetail(item, trigger) {
        const host = $(this.id("#environment-detail-host"));
        if (host.children().length) {
            return;
        }
        const canDelete = this.writer && item.managed;
        host.html(this.detailModalHTML(item, canDelete));
        const modal = host.children();
        modal.one("hidden.bs.modal", () => {
            modal.remove();
            if (this.alive) {
                trigger.trigger("focus");
            }
        });
        this.bindFormDismiss(modal);
        modal.find("[data-detail-action=delete]").one("click", () => {
            modal.one("hidden.bs.modal", () => {
                if (this.alive) {
                    this.confirmDelete(item.name, () => this.refresh());
                }
            });
            hideModal(modal);
        });
        this.openModal(modal);
        this.loadTask(item.taskID, modal.find("[data-environment-task-state]"));
    }

    detailModalHTML(item, canDelete) {
        const facts = [
            {label: "node", value: item.node},
            {label: "name", value: item.name},
            {label: "state", value: item.stateLabel, state: item.state, stateClass: item.stateClass},
            {label: "owner", value: item.owner},
            {label: "template", value: item.template},
            {label: "image", value: item.image},
            {label: "clone mode", value: item.clone},
            {label: "project url", value: item.projectURL, href: item.projectHref, external: true},
            {label: "git ref", value: item.projectRef},
            {label: "guest path", value: item.projectPath},
            {label: "deploy key", value: item.secretRef},
            {label: "instance", value: item.instanceText, href: item.instanceHref},
            {label: "created at", value: item.createdAt},
        ];
        return this.compile(`
        <div id="environment-detail-modal" class="modal fade" tabindex="-1" role="dialog"
             aria-hidden="true" aria-labelledby="environment-detail-title">
            <div class="modal-dialog modal-dialog-centered modal-lg" role="document">
                <div class="modal-content">
                    <div class="modal-header">
                        <h5 class="modal-title" id="environment-detail-title">{{'environment details' | i}}</h5>
                        <button type="button" class="close" data-dismiss="modal"
                                aria-label="{{'close' | i}}"><span aria-hidden="true">&times;</span></button>
                    </div>
                    <div class="modal-body" id="environment-detail-body">
                        {{if error}}<div class="alert alert-danger" role="alert">{{error}}</div>{{/if}}
                        <dl class="row mb-0">
                            {{each facts fact}}
                            <dt class="col-sm-4">{{fact.label | i}}</dt>
                            <dd class="col-sm-8" style="overflow-wrap:anywhere">
                                {{if fact.href}}
                                <a href="{{fact.href}}" {{if fact.external}}target="_blank" rel="noopener noreferrer"{{/if}}>{{fact.value}}</a>
                                {{else if fact.state}}
                                <span class="{{fact.stateClass}}" data-state="{{fact.state}}">{{fact.value}}</span>
                                {{else}}{{fact.value || '—'}}{{/if}}
                            </dd>
                            {{/each}}
                            {{if taskID}}
                            <dt class="col-sm-4">{{'task' | i}}</dt>
                            <dd class="col-sm-8">
                                <code>{{taskID}}</code>
                                <span class="text-muted small ml-2" data-environment-task-state></span>
                            </dd>
                            {{/if}}
                            {{if postCreate}}
                            <dt class="col-sm-4">{{'post create command' | i}}</dt>
                            <dd class="col-sm-8"><pre class="res-code small mb-0">{{postCreate}}</pre></dd>
                            {{/if}}
                        </dl>
                        {{if managed}}
                        ${ENVIRONMENT_MEMBERS_TEMPLATE}
                        {{/if}}
                    </div>
                    <div class="modal-footer">
                        {{if canDelete}}
                        <button type="button" class="btn btn-outline-danger btn-sm mr-auto" data-detail-action="delete">
                            <i class="bi bi-trash" aria-hidden="true"></i>{{'delete' | i}}
                        </button>
                        {{/if}}
                        <button id="environment-detail-close" type="button" class="btn btn-outline-dark btn-sm"
                                data-dismiss="modal">{{'close' | i}}</button>
                    </div>
                </div>
            </div>
        </div>`, {...item, canDelete, facts});
    }

    // ---- create dialog ----------------------------------------------------
    // The dialog is rendered once and only its selects are refreshed on every
    // open, so the field bindings cannot stack.
    renderCreate() {
        const modal = this.formModal("#create-modal");
        modal.html(this.compile(`
        <div class="modal-dialog modal-dialog-centered modal-lg" role="document">
            <div class="modal-content">
                <div class="modal-header">
                    <h7 class="modal-title page-head">
                        <span class="page-mark tone-amber"><i class="bi bi-plus-lg" aria-hidden="true"></i></span>
                        <span>{{'create environment' | i}}</span>
                    </h7>
                    <button type="button" class="close" data-dismiss="modal"
                            aria-label="{{'cancel' | i}}"><span aria-hidden="true">&times;</span></button>
                </div>
                <div class="alert alert-danger mx-3 mt-3 mb-0 d-none" data-environment-error
                     role="alert"></div>
                <div class="modal-body">
                    <form autocomplete="off">
                        <div class="form-row">
                            <div class="form-group col-md-6">
                                <label for="create-env-name">{{'environment name' | i}}</label>
                                <input id="create-env-name" name="name" type="text"
                                       class="form-control form-control-sm" autocomplete="off" required>
                            </div>
                            <div class="form-group col-md-6">
                                <label for="create-env-node">{{'node' | i}}</label>
                                <select id="create-env-node" name="node"
                                        class="form-control form-control-sm"></select>
                            </div>
                        </div>
                        <div class="form-row">
                            <div class="form-group col-md-6">
                                <label for="create-env-template">{{'template' | i}}</label>
                                <select id="create-env-template" name="template"
                                        class="form-control form-control-sm" required></select>
                            </div>
                            <div class="form-group col-md-6">
                                <label for="create-env-clone">{{'clone mode' | i}}</label>
                                <select id="create-env-clone" name="clone"
                                        class="form-control form-control-sm">
                                    <option value="linked" selected>{{'linked clone' | i}}</option>
                                    <option value="full">{{'full clone' | i}}</option>
                                </select>
                            </div>
                        </div>
                        <div class="form-group">
                            <label for="create-env-project">{{'project url' | i}}</label>
                            <input id="create-env-project" name="projectUrl" type="text"
                                   class="form-control form-control-sm" autocomplete="off" required
                                   placeholder="git@github.com:acme/app.git">
                        </div>
                        <div class="form-row">
                            <div class="form-group col-md-6">
                                <label for="create-env-ref">{{'git ref' | i}}</label>
                                <input id="create-env-ref" name="projectRef" type="text"
                                       class="form-control form-control-sm" autocomplete="off"
                                       placeholder="main">
                                <small class="form-text text-muted mb-0">{{'git ref hint' | i}}</small>
                            </div>
                            <div class="form-group col-md-6">
                                <label for="create-env-path">{{'guest path' | i}}</label>
                                <input id="create-env-path" name="projectPath" type="text"
                                       class="form-control form-control-sm" autocomplete="off"
                                       placeholder="/home/ubuntu/repo">
                            </div>
                        </div>
                        <div class="form-row">
                            <div class="form-group col-md-6">
                                <label for="create-env-secret">{{'deploy key' | i}}</label>
                                <input id="create-env-secret" name="secretRef" type="text"
                                       class="form-control form-control-sm" autocomplete="off"
                                       placeholder="{{'deploy key name' | i}}">
                                <small class="form-text text-muted mb-0">{{'ssh repository key hint' | i}}</small>
                            </div>
                            <div class="form-group col-md-6">
                                <label for="create-env-post">{{'post create command' | i}}</label>
                                <textarea id="create-env-post" name="postCreate" rows="2"
                                          class="form-control form-control-sm"></textarea>
                            </div>
                        </div>
                        <div class="form-group mb-0">
                            <label for="create-env-ssh">{{'ssh public keys' | i}}</label>
                            <textarea id="create-env-ssh" name="sshKeys" rows="2"
                                      class="form-control form-control-sm"
                                      placeholder="{{'ssh public keys hint' | i}}"></textarea>
                        </div>
                    </form>
                </div>
                <div class="modal-footer">
                    <button name="cancel-btn" type="button" class="btn btn-outline-dark btn-sm"
                            data-dismiss="modal">{{'cancel' | i}}</button>
                    <button name="finish-btn" type="button" class="btn btn-outline-success btn-sm">
                        {{'create' | i}}
                    </button>
                </div>
            </div>
        </div>`));
        this.bindFormDismiss(modal);
        modal.find("[name=node]").off("change").on("change", () => this.loadCreateTemplates());
        modal.find("[name=finish-btn]").off("click").on("click", () => this.submitCreate());
    }

    openCreate() {
        const modal = this.openForm("#create-modal");
        const form = modal.find("form");
        if (form.length > 0 && typeof form[0].reset === "function") {
            form[0].reset();
        }
        modal.find("[data-environment-error]").addClass("d-none").text("");
        modal.find("[name=template]").prop("disabled", true).empty()
            .append(new Option(I18N.i("select template"), ""));
        this.loadCreateNodes();
    }

    // The node is optional: the empty option lets the manager place the
    // environment on a ready node that owns the template.
    loadCreateNodes() {
        const modal = this.formModal("#create-modal");
        const select = modal.find("[name=node]");
        const seq = ++this.nodeSeq;
        select.prop("disabled", true).empty()
            .append(new Option(I18N.i("loading nodes"), ""));
        this.api.nodes((resp) => {
            if (!this.alive || seq !== this.nodeSeq) {
                return;
            }
            const names = ((resp && Array.isArray(resp.items)) ? resp.items : [])
                .filter((node) => node && node.status && node.status.state === "ready")
                .map((node) => node.name ? String(node.name) : "")
                .filter((name) => name !== "");
            select.empty().append(new Option(I18N.i("auto select node"), ""));
            for (const name of names) {
                select.append(new Option(name, name));
            }
            select.prop("disabled", false);
            this.loadCreateTemplates();
        }, (err) => {
            if (!this.alive || seq !== this.nodeSeq) {
                return;
            }
            select.empty().append(new Option(I18N.i("auto select node"), ""));
            select.prop("disabled", false);
            this.loadCreateTemplates();
            this.alertFailure(err);
        });
    }

    // Templates are node scoped: only the selected node's catalog is offered.
    // With the auto node the whole aggregated catalog is shown (deduplicated).
    loadCreateTemplates() {
        const modal = this.formModal("#create-modal");
        const node = String(modal.find("[name=node]").val() || "");
        const select = modal.find("[name=template]");
        const seq = ++this.templateSeq;
        select.prop("disabled", true).empty()
            .append(new Option(I18N.i("loading templates"), ""));
        this.api.templates((resp) => {
            if (!this.alive || seq !== this.templateSeq) {
                return;
            }
            const templates = ((resp && Array.isArray(resp.items)) ? resp.items : [])
                .filter((item) => item && String(item.name || "") !== "")
                .filter((item) => node === "" || String(item.node || "") === node)
                .sort((a, b) => String(a.name).localeCompare(String(b.name)));
            const seen = new Set();
            select.empty();
            for (const item of templates) {
                const name = String(item.name);
                if (seen.has(name)) {
                    continue;
                }
                seen.add(name);
                const suffix = node === "" && item.node ? ` · ${String(item.node)}` : "";
                select.append(new Option(`${name}${suffix}`, name));
            }
            if (seen.size === 0) {
                select.append(new Option(I18N.i("no available templates"), ""));
            }
            select.prop("disabled", seen.size === 0);
            if (seen.size > 0) {
                select.val(Array.from(seen)[0]);
            }
        }, (err) => {
            if (!this.alive || seq !== this.templateSeq) {
                return;
            }
            select.empty().append(new Option(I18N.i("failed to load templates"), ""));
            this.alertFailure(err);
        });
    }

    submitCreate() {
        if (this.isFormBusy("#create-modal")) {
            return;
        }
        const modal = this.formModal("#create-modal");
        const form = modal.find("form");
        if (form.length > 0 && typeof form[0].checkValidity === "function" &&
            !form[0].checkValidity()) {
            form[0].reportValidity();
            return;
        }
        const name = String(modal.find("[name=name]").val() || "").trim();
        const node = String(modal.find("[name=node]").val() || "");
        const template = String(modal.find("[name=template]").val() || "");
        const projectURL = String(modal.find("[name=projectUrl]").val() || "").trim();
        if (name === "" || template === "" || projectURL === "") {
            return;
        }
        const project = {url: projectURL};
        const ref = String(modal.find("[name=projectRef]").val() || "").trim();
        if (ref !== "") {
            project.ref = ref;
        }
        const repoPath = String(modal.find("[name=projectPath]").val() || "").trim();
        if (repoPath !== "") {
            project.path = repoPath;
        }
        const postCreate = String(modal.find("[name=postCreate]").val() || "").trim();
        if (postCreate !== "") {
            project.postCreate = postCreate;
        }
        const secretRef = String(modal.find("[name=secretRef]").val() || "").trim();
        if (secretRef !== "") {
            project.auth = {type: "ssh_deploy_key", secretRef: secretRef};
        }
        const sshKeys = String(modal.find("[name=sshKeys]").val() || "")
            .split(/\r?\n/)
            .map((key) => key.trim())
            .filter(Boolean);
        const body = {
            name: name,
            template: template,
            clone: String(modal.find("[name=clone]").val() || "linked"),
            project: project,
        };
        if (node !== "") {
            body.node = node;
        }
        if (sshKeys.length > 0) {
            body.sshKeys = sshKeys;
        }
        const errorBox = modal.find("[data-environment-error]");
        errorBox.addClass("d-none").text("");
        this.setFormBusy("#create-modal", true);
        this.api.createEnvironment(body, (resp) => {
            if (!this.alive) {
                return;
            }
            this.setFormBusy("#create-modal", false);
            this.closeForm("#create-modal");
            resp = resp || {};
            const taskID = resp.taskId ? String(resp.taskId) : "";
            Alert.success(this.api.tasks,
                I18N.i("environment create queued").replace("{task}", taskID || "—"));
            document.dispatchEvent(new Event("polarstar:stats"));
            this.refresh();
        }, (err) => {
            if (!this.alive) {
                return;
            }
            this.setFormBusy("#create-modal", false);
            errorBox.removeClass("d-none").text(this.reason(err));
            this.alertFailure(err);
        });
    }
}

// One managed environment: its definition, the cluster task and the member
// guest(s) the manager placed. The detail route keeps the operator in the
// PolarStar shell and links the member guest to the existing guest page.
export class EnvironmentDetail extends EnvironmentPage {
    // {
    //    parent: "#container",
    //    name: "env-1",
    // }
    constructor(props) {
        super(Object.assign({}, props, {
            parent: "#container",
            title: "environment details",
            description: "cluster environments description",
            icon: "bi-box-seam",
            tone: "tone-amber",
            loading: "loading",
            empty: "no cluster environments",
            failed: "failed to load cluster environments",
            count: "cluster environments count",
            filter: "filter cluster environments",
        }));
        this.name = String(props.name || "");
        this.api = new ClusterApi({silent: true});
        this.view = null;
        this.render();
        this.loading();
    }

    loading() {
        this.title(I18N.i("environment details"));
        $(this.id("#refresh")).off("click").on("click", () => this.refresh());
        this.refresh();
    }

    template() {
        return this.compile(`
        <div id="index">
        <div id="environment-detail" class="card shadow">
            <div class="card-header">
                <div class="row align-items-center">
                    <div class="col-auto mr-2">
                        <a class="btn btn-outline-dark btn-sm" href="#/environments">
                            <i class="bi bi-arrow-left" aria-hidden="true"></i>{{'environments' | i}}
                        </a>
                    </div>
                    <div class="col-auto mr-auto">
                        <div class="page-head">
                            <span class="page-mark tone-amber"><i class="bi bi-box-seam" aria-hidden="true"></i></span>
                            <span class="page-head-text">
                                <span class="page-head-title" id="env-title">{{name}}</span>
                                <span class="page-head-desc" id="env-subtitle">{{'environment details' | i}}</span>
                            </span>
                        </div>
                    </div>
                    <div class="col-auto">
                        <span id="env-state" class="res-state st-unknown">—</span>
                        <button id="refresh" type="button" class="btn btn-outline-dark btn-sm">
                            <i class="bi bi-arrow-clockwise" aria-hidden="true"></i>{{'refresh' | i}}
                        </button>
                    </div>
                </div>
            </div>
            <div id="env-body" class="card-body"></div>
        </div>
        <div id="confirm-modal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true"></div>
        </div>`, {name: this.name});
    }

    refresh() {
        const seq = ++this.seq;
        this.view = null;
        $(this.id("#env-state")).attr("class", "res-state st-unknown").text("—");
        $(this.id("#env-body")).html(`<div class="text-center text-muted py-4">
            <span class="spinner-border spinner-border-sm mr-2" role="status" aria-hidden="true"></span>
            ${I18N.i("loading")}</div>`);
        this.api.environment(this.name, (resp) => {
            if (!this.alive || seq !== this.seq) {
                return;
            }
            this.view = normalizeEnvironment(resp);
            this.apply(this.view);
        }, (err) => {
            if (!this.alive || seq !== this.seq) {
                return;
            }
            this.renderError(err);
        });
    }

    renderError(err) {
        const reason = this.reason(err || {});
        $(this.id("#env-state")).attr("class", "res-state st-crashed").text(I18N.i("failed"));
        $(this.id("#env-body")).html(this.compile(`
            <div class="alert alert-danger mb-0" role="alert">
                <i class="bi bi-exclamation-triangle" aria-hidden="true"></i>
                {{'failed to load cluster environments' | i}}
                <span class="text-muted small d-block mt-1">{{reason}}</span>
            </div>`, {reason: String(reason)}));
    }

    apply(view) {
        const name = view.name || this.name;
        this.title(name);
        $(this.id("#env-title")).text(name);
        $(this.id("#env-subtitle")).text(`${view.owner} · ${view.node}`);
        $(this.id("#env-state")).attr("class", `res-state ${view.stateClass}`)
            .attr("data-state", view.state).text(view.stateLabel);
        $(this.id("#env-body")).html(this.compile(this.detailTemplate, view));
        this.bindActions();
        this.loadTask(view.taskID, $(this.id("#env-task-state")));
    }

    get detailTemplate() {
        return `
        <div class="row card-body-hdl">
            ${this.writer ? `<div id="env-actions" class="col-auto mr-auto">
                <button data-action="delete" type="button" class="btn btn-outline-danger btn-sm">
                    <i class="bi bi-trash" aria-hidden="true"></i>{{'delete' | i}}
                </button>
            </div>` : ""}
            <div class="col-auto text-muted">
                <i class="bi bi-hdd-rack" aria-hidden="true"></i>
                {{'node' | i}} <span class="node-name">{{node}}</span>
            </div>
        </div>
        <div id="env-error" class="alert alert-danger d-none" role="alert"></div>
        <div class="res-overview">
            <div class="res-head">
                <span class="res-name">{{name}}</span>
                <span class="res-state {{stateClass}}" data-state="{{state}}">{{stateLabel}}</span>
            </div>
            <div class="res-metrics res-metrics-4">
                <div class="res-metric">
                    <span class="res-metric-label">{{'state' | i}}</span>
                    <span class="res-metric-value">{{stateLabel}}</span>
                    <span class="res-metric-sub">{{owner}}</span>
                </div>
                <div class="res-metric">
                    <span class="res-metric-label">{{'task' | i}}</span>
                    <span class="res-metric-value res-code">{{taskID !== '' ? taskID : '—'}}</span>
                    <span class="res-metric-sub" id="env-task-state">—</span>
                </div>
                <div class="res-metric">
                    <span class="res-metric-label">{{'template' | i}}</span>
                    <span class="res-metric-value">{{template}}</span>
                    <span class="res-metric-sub">{{clone !== '' ? clone : '—'}}</span>
                </div>
                <div class="res-metric">
                    <span class="res-metric-label">{{'instance' | i}}</span>
                    <span class="res-metric-value">
                        {{if instanceHref}}<a href="{{instanceHref}}">{{instanceText}}</a>{{else}}—{{/if}}
                    </span>
                    <span class="res-metric-sub">{{createdText}}</span>
                </div>
            </div>
            {{if error}}
            <div class="alert alert-danger mt-2 mb-0" role="alert">
                <i class="bi bi-exclamation-triangle" aria-hidden="true"></i>
                <span class="small">{{error}}</span>
            </div>
            {{/if}}
            <dl class="res-facts">
                <div class="res-fact"><dt>{{'owner' | i}}</dt><dd>{{owner}}</dd></div>
                <div class="res-fact"><dt>{{'node' | i}}</dt><dd>{{node}}</dd></div>
                <div class="res-fact"><dt>{{'clone mode' | i}}</dt><dd>{{clone !== '' ? clone : '—'}}</dd></div>
                <div class="res-fact"><dt>{{'image' | i}}</dt><dd>{{image !== '' ? image : '—'}}</dd></div>
                <div class="res-fact"><dt>{{'created at' | i}}</dt><dd>{{createdAt !== '' ? createdAt : '—'}}</dd></div>
            </dl>
        </div>
        <h3 class="h6 text-uppercase text-muted mt-4 mb-2">{{'project' | i}}</h3>
        <div class="res-overview">
            <dl class="res-facts">
                <div class="res-fact">
                    <dt>{{'project url' | i}}</dt>
                    <dd>
                        {{if projectHref}}
                        <a href="{{projectHref}}" target="_blank" rel="noopener noreferrer">{{projectURL}}</a>
                        {{else}}{{projectURL !== '' ? projectURL : '—'}}{{/if}}
                    </dd>
                </div>
                <div class="res-fact"><dt>{{'git ref' | i}}</dt><dd>{{projectRef !== '' ? projectRef : '—'}}</dd></div>
                <div class="res-fact"><dt>{{'guest path' | i}}</dt><dd>{{projectPath !== '' ? projectPath : '—'}}</dd></div>
                <div class="res-fact"><dt>{{'deploy key' | i}}</dt><dd>{{secretRef !== '' ? secretRef : '—'}}</dd></div>
            </dl>
            {{if postCreate}}
            <div class="mt-2">
                <span class="res-metric-label">{{'post create command' | i}}</span>
                <pre class="res-code small mt-1 mb-0">{{postCreate}}</pre>
            </div>
            {{/if}}
        </div>
        ${ENVIRONMENT_MEMBERS_TEMPLATE}`;
    }

    bindActions() {
        $(this.id("#env-actions"))
            .off("click.polarstar", "[data-action]")
            .on("click.polarstar", "[data-action]", (e) => {
                e.preventDefault();
                this.onAction($(e.currentTarget));
            });
    }

    onAction(button) {
        if (String(button.attr("data-action") || "") !== "delete") {
            return;
        }
        const name = this.view ? (this.view.name || this.name) : this.name;
        this.confirmDelete(name, () => {
            window.location.hash = "#/environments";
        }, (message) => {
            $(this.id("#env-error")).removeClass("d-none").text(message);
        });
    }
}
