import {architectureLabel} from "../lib/architecture.js";
import {PolarStarPage, stateClass, stateLabel} from "./polarstar-guests.js";
import {ClusterApi} from "../api/clusterapi.js";
import {Alert} from "../lib/alert.js";
import {I18N} from "../lib/i18n.js";
import {Permission} from "../lib/permission.js";
import {hideModal} from "../lib/modal.js";
import {formatShortTime} from "../lib/time.js";
import {Utils} from "../lib/utils.js";
import {ansiToHtml} from "../lib/ansilog.js";
import {SavedSSHKeysWid} from "../widget/automation/savedsshkeys.js";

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

// The detail page and the Environments list are two routes of the same module.
// Cloning from the detail page sends the source definition to the list, where
// the shared create wizard can open pre-filled and editable.
let pendingEnvironmentClone = null;

function environmentMember(member, canReadGuest) {
    member = member || {};
    const node = member.node ? String(member.node) : "";
    const instance = member.instance ? String(member.instance) : "";
    const state = member.state ? String(member.state).toLowerCase() : "";
    return {
        name: member.name ? String(member.name) : "",
        ip: member.ip || "",
        node,
        template: member.template ? String(member.template) : "",
        image: member.image ? String(member.image) : "",
        clone: member.clone ? String(member.clone) : "",
        resources: member.resources && typeof member.resources === "object" ? {...member.resources} : null,
        networksText: Array.isArray(member.networks) ? member.networks.map((net) => String(net)).join(", ") : "",
        instance,
        instanceName: member.instanceName ? String(member.instanceName) : "",
        networks: Array.isArray(member.networks) ? member.networks.map((net) => String(net)) : [],
        instanceHref: instance && state !== "deleted" && canReadGuest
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
    const managed = item.managed === true;
    const canReadGuest = Permission.canReadCluster() ||
        (managed && item.owner && Permission.canWriteEnvironments(item.owner) &&
            ["ready", "degraded"].includes(item.state));
    const members = (Array.isArray(item.members) ? item.members : [])
        .map((member) => environmentMember(member, canReadGuest));
    const first = members[0] || {};
    const node = uniqueValues(members.map((member) => member.node)).join(", ") || item.node || "";
    const name = item.name ? String(item.name) : "";
    const detailHref = name ? `#/environments/${encodeURIComponent(name)}` : "";
    const networks = Array.isArray(item.networks) ? item.networks : [];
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
    const instanceHref = instance && first.state !== "deleted" && canReadGuest
        ? `#/guests/${encodeURIComponent(instanceNode)}/${encodeURIComponent(instance)}`
        : "";
    const instanceText = instanceName || instance || "—";
    // One entry per member instance so every view can link each guest. The
    // old single instanceText/instanceHref stay for callers that only need the
    // primary record. A node-local environment has no members, so its
    // record-level guest is the whole list; an environment with neither still
    // gets a placeholder entry so templates never need a separate branch.
    const instances = members
        .filter((member) => member.instance !== "" || member.instanceName !== "")
        .map((member) => ({
            member: member.name,
            text: member.instanceText || member.instance || "—",
            href: member.instanceHref,
            title: member.instance,
            log: managed && Boolean(member.instanceHref),
        }));
    if (instances.length === 0) {
        instances.push({
            member: "",
            text: instanceText,
            href: instanceHref,
            title: instance,
            log: false,
        });
    }
    const createdAt = item.createdAt ? String(item.createdAt) : "";
    const state = (item.state ? String(item.state) : (first.state || "")).toLowerCase();
    const taskID = item.taskId ? String(item.taskId) : "";
    const error = item.error ? String(item.error) : (first.error || "");
    return {
        members,
        networks,
        network: networks[0] || null,
        detailHref,
        managed,
        writable: Permission.canWriteEnvironments(owner),
        name,
        node: node || "—",
        nodeName: first.node || (item.node ? String(item.node) : ""),
        local: node === "localhost",
        owner: owner || "—",
        template: template || "—",
        image: item.image ? String(item.image) : "",
        clone: item.clone ? String(item.clone) : "",
        resources: item.resources && typeof item.resources === "object" ? {...item.resources} : null,
        sshKeys: Array.isArray(item.sshKeys) ? item.sshKeys.map((key) => String(key)) : [],
        projectURL,
        projectRef,
        projectPath: project.path ? String(project.path) : "",
        postCreate: project.postCreate ? String(project.postCreate) : "",
        secretRef: project.auth && project.auth.secretRef ? String(project.auth.secretRef) : "",
        autoURL: project.auto && project.auto.url ? String(project.auto.url) : "",
        autoRef: project.auto && project.auto.ref ? String(project.auto.ref) : "",
        autoPath: project.auto && project.auto.path ? String(project.auto.path) : "",
        autoDir: project.auto && project.auto.dir ? String(project.auto.dir) : "",
        autoSecretRef: project.auto && project.auto.auth && project.auto.auth.secretRef
            ? String(project.auto.auth.secretRef) : "",
        projectHref,
        projectText,
        projectTitle: projectURL,
        instance,
        instanceName,
        instances,
        instanceHref,
        instanceText,
        instanceTitle: instance,
        state,
        stateClass: environmentStateClass(state),
        stateLabel: state ? environmentStateLabel(state) : "—",
        taskID,
        error,
        createdAt,
        createdText: createdAt ? formatShortTime(createdAt) : "—",
        // Filter the list by any member's guest name/UUID and networks, not
        // only the primary record-level instance.
        search: [node, name, owner, template, projectURL, projectRef, instanceName, instance, state, taskID,
            ...instances.flatMap((entry) => [entry.text, entry.title]),
            ...networks.map((net) => net.name),
            ...members.flatMap((member) => member.networks)]
            .join(" ").toLowerCase(),
    };
}

const ENVIRONMENT_MEMBERS_TEMPLATE = `
        <h3 class="h6 text-uppercase text-muted mt-4 mb-2">{{'environment instances' | i}}</h3>
        {{if networks.length}}
        <div class="small mb-2">
            {{each networks net}}
            <div>{{net.name}} · VXLAN {{net.vni}} · {{net.prefix}} · MTU {{net.mtu}}</div>
            {{/each}}
        </div>
        {{/if}}
        <div class="card-body-tbl">
            <table class="table table-striped">
                <thead>
                <tr>
                    <th>{{'name' | i}}</th>
                    <th>{{'node' | i}}</th>
                    <th>{{'template' | i}}</th>
                    <th>{{'clone mode' | i}}</th>
                    <th>{{'state' | i}}</th>
                    <th>{{'networks' | i}}</th>
                    <th>{{'instance' | i}}</th>
                    <th>{{'error' | i}}</th>
                </tr>
                </thead>
                <tbody>
                {{if members.length === 0}}
                <tr><td colspan="8" class="text-center text-muted">{{'no environment instances' | i}}</td></tr>
                {{/if}}
                {{each members member}}
                <tr>
                    <td>{{member.name !== '' ? member.name : '—'}}
                        {{if member.ip}}<div class="small text-muted">{{member.ip}}</div>{{/if}}
                    </td>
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
                    <td class="text-nowrap">{{member.networksText || '—'}}</td>
                    <td>
                        {{if member.instanceHref}}
                        <a href="{{member.instanceHref}}"
                           title="{{member.instance}}">{{member.instanceText}}</a>
                        {{else}}{{member.instanceText || '—'}}{{/if}}
                        {{if member.instanceHref && managed}}
                        <button type="button" class="btn btn-link btn-sm p-0 ml-1"
                                data-member-log="{{member.name}}" title="{{'view bootstrap log' | i}}"
                                aria-label="{{'view bootstrap log' | i}}">
                            <i class="bi bi-file-text" aria-hidden="true"></i>
                        </button>
                        {{/if}}
                    </td>
                    <td class="text-danger small">{{member.error}}</td>
                </tr>
                {{/each}}
                </tbody>
            </table>
        </div>
        <div class="d-none mt-2" data-log-panel>
            <div class="d-flex align-items-center">
                <strong>{{'bootstrap log' | i}}</strong>
                <span class="ml-2 small" data-log-status role="status"></span>
                <button type="button" class="close ml-auto" data-hide-log aria-label="{{'close' | i}}">&times;</button>
            </div>
            <pre class="bootstrap-log mt-2 mb-0" data-log-output></pre>
        </div>`;

class EnvironmentPage extends PolarStarPage {
    constructor(props) {
        super(props);
        this.writer = Permission.canWriteEnvironments();
        this.canCreate = this.writer && Permission.canReadCatalog();
    }

    // Both the dialog and the deep-linked detail view show one live log.
    // Stop following when the panel closes, the member changes or we navigate.
    bindMemberLogs(root, name) {
        const panel = root.find("[data-log-panel]");
        const status = panel.find("[data-log-status]");
        const output = panel.find("[data-log-output]");
        let timer, current;
        const close = () => {
            clearTimeout(timer);
            current = null;
            panel.addClass("d-none");
            output.empty();
        };
        panel.find("[data-hide-log]").on("click", close);
        root.one("hide.bs.modal", close);
        root.find("[data-member-log]").on("click", (e) => {
            close();
            const member = e.currentTarget.dataset.memberLog;
            const active = () => this.alive && current === poll && panel[0].isConnected;
            const poll = () => {
                if (!active()) {
                    return;
                }
                this.api.environmentLog(name, member, (resp) => {
                    if (!active()) {
                        return;
                    }
                    const boot = resp.bootstrap || {};
                    const parts = [member, boot.stage, taskStateLabel(boot.state)];
                    if (boot.state === "failed") {
                        parts.push(`${I18N.i("bootstrap exit code")} ${boot.exitCode}`);
                    }
                    if (resp.truncated) {
                        parts.push(I18N.i("bootstrap log truncated"));
                    }
                    status.text(parts.filter(Boolean).join(" · "));
                    const text = resp.log || "";
                    if (text) {
                        // The transcript comes from the guest serial console;
                        // replay its terminal colours and progress lines.
                        output.html(ansiToHtml(text));
                    } else {
                        output.text(I18N.i("bootstrap log empty"));
                    }
                    if (["running", "pending"].includes(boot.state)) {
                        timer = setTimeout(poll, 3000);
                    }
                }, (err) => {
                    if (active()) {
                        status.text(I18N.i("bootstrap log unavailable"));
                        output.text(this.reason(err));
                    }
                });
            };
            current = poll;
            panel.removeClass("d-none");
            status.text(I18N.i("loading"));
            poll();
        });
    }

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

    cloneModalHTML() {
        return `
        <div id="environment-clone-modal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true">
            <div class="modal-dialog modal-dialog-centered" role="document">
                <div class="modal-content">
                    <div class="modal-header">
                        <h5 class="modal-title">{{'clone environment' | i}}</h5>
                        <button type="button" class="close" data-dismiss="modal"
                                aria-label="{{'close' | i}}"><span aria-hidden="true">&times;</span></button>
                    </div>
                    <div class="modal-body">
                        <div class="alert alert-danger d-none py-2" role="alert" data-clone-error></div>
                        <div class="form-group">
                            <label for="env-clone-source">{{'source' | i}}</label>
                            <input id="env-clone-source" type="text"
                                   class="form-control form-control-sm" readonly>
                        </div>
                        <div class="form-group mb-0">
                            <label for="env-clone-name">{{'environment name' | i}}</label>
                            <input id="env-clone-name" type="text" name="name"
                                   class="form-control form-control-sm" autocomplete="off"
                                   placeholder="env-copy">
                        </div>
                    </div>
                    <div class="modal-footer">
                        <button type="button" name="cancel-btn" class="btn btn-outline-dark btn-sm"
                                data-dismiss="modal">{{'cancel' | i}}</button>
                        <button type="button" id="environment-clone-submit" name="finish-btn"
                                class="btn btn-outline-success btn-sm">{{'clone environment' | i}}</button>
                    </div>
                </div>
            </div>
        </div>`;
    }

    bindCloneModal() {
        if (!this.writer) {
            return;
        }
        const cloneModal = this.formModal("#environment-clone-modal");
        if (!cloneModal.length) {
            return;
        }
        this.bindFormDismiss(cloneModal);
        cloneModal.find("#environment-clone-submit")
            .off("click.polarstar").on("click.polarstar", () => this.submitClone());
        cloneModal.find("#env-clone-name")
            .off("keydown.polarstar").on("keydown.polarstar", (e) => {
                if (e.key === "Enter") {
                    e.preventDefault();
                    this.submitClone();
                }
            });
        cloneModal.off("hidden.bs.modal.polarstar").on("hidden.bs.modal.polarstar", () => {
            this.cloneSource = "";
            cloneModal.find("[data-clone-error]").addClass("d-none").text("");
        });
    }

    // openClone copies a managed environment definition into a second manager
    // task on the same node. Only a new name is requested; the backend copies
    // template, project, clone mode, deploy key and SSH keys from the source.
    openClone(item) {
        if (!item || !item.writable || !item.managed) {
            return;
        }
        const modal = this.formModal("#environment-clone-modal");
        if (!modal.length) {
            return;
        }
        this.cloneSource = item.name;
        modal.find("[data-clone-error]").addClass("d-none").text("");
        modal.find("#env-clone-source").val(item.name);
        modal.find("#env-clone-name").val(`${item.name}-copy`);
        this.setFormBusy("#environment-clone-modal", false);
        this.openModal(modal);
        modal.find("#env-clone-name").trigger("focus").select();
    }

    submitClone() {
        if (!this.cloneSource || this.isFormBusy("#environment-clone-modal")) {
            return;
        }
        const modal = this.formModal("#environment-clone-modal");
        const name = String(modal.find("#env-clone-name").val() || "").trim();
        const errorBox = modal.find("[data-clone-error]");
        errorBox.addClass("d-none").text("");
        if (!name) {
            errorBox.removeClass("d-none").text(I18N.i("environment name required"));
            return;
        }
        this.setFormBusy("#environment-clone-modal", true);
        this.api.cloneEnvironment(this.cloneSource, name, (resp) => {
            if (!this.alive) {
                return;
            }
            this.setFormBusy("#environment-clone-modal", false);
            this.closeForm("#environment-clone-modal");
            resp = resp || {};
            const taskID = resp.taskId ? String(resp.taskId) : "";
            Alert.success(this.api.tasks,
                I18N.i("environment clone queued").replace("{task}", taskID || "—"));
            document.dispatchEvent(new Event("polarstar:stats"));
            this.refresh();
        }, (err) => {
            if (!this.alive) {
                return;
            }
            this.setFormBusy("#environment-clone-modal", false);
            errorBox.removeClass("d-none").text(this.reason(err));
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
        this.secretSeq = 0;
        this.createSecrets = [];
        this.sshKeyPicker = null;
        this.createStep = 0;
        this.createNodes = [];
        this.createTemplates = [];
        this.pendingClone = null;
        this.cloneResources = null;
        this.createFromClone = false;
        this.cloneSelectionApplied = false;
        this.cloneSecretsApplied = false;
        this.render();
        this.loading();
        if (pendingEnvironmentClone) {
            const source = pendingEnvironmentClone;
            pendingEnvironmentClone = null;
            this.openCreate(source);
        }
    }

    toolbar() {
        if (!this.canCreate) {
            return "";
        }
        return `
        <button id="create" type="button" class="btn btn-outline-info btn-sm mr-2">
            <i class="bi bi-plus-lg" aria-hidden="true"></i>{{'create environment' | i}}
        </button>`;
    }

    modals() {
        const create = this.canCreate
            ? '<div id="create-modal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true"></div>'
            : "";
        const clone = this.writer ? this.cloneModalHTML() : "";
        return `
        <div id="environment-detail-host"></div>
        ${clone}
        ${create}`;
    }

    loading() {
        super.loading();
        $(this.id("#table-body"))
            .off("click.polarstar", ".js-environment-detail")
            .on("click.polarstar", ".js-environment-detail", (e) => {
                const trigger = $(e.currentTarget);
                // Managed environments use the same dedicated detail page as
                // guests and datastores; only node-local rows (no manager
                // record endpoint) keep the lightweight dialog.
                if (trigger.is("a")) {
                    return;
                }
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
        if (this.canCreate) {
            this.renderCreate();
            $(this.id("#create")).off("click").on("click", () => this.openCreate());
        }
        this.bindCloneModal();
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
        return `${this.selectHeader()}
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
        return 8 + (this.writer ? 1 : 0);
    }

    // Batch delete only applies to manager-owned environments that are not in
    // the middle of a create/delete task; node-local rows are skipped.
    batchDefinitions() {
        if (!this.writer) {
            return [];
        }
        return [{
            action: "delete", label: "delete", icon: "bi-trash", danger: true,
            filter: (item) => item.managed === true &&
                item.state !== "creating" && item.state !== "deleting",
            run: (item, done, fail) => {
                this.api.deleteEnvironment(item.name, () => done(), (err) => fail(err));
            },
            confirm: {
                title: "confirm delete environment",
                prompt: "are you sure you want to delete",
                hint: "delete environment warning",
            },
        }];
    }

    rowValue(row) {
        const value = super.rowValue(row);
        value.managed = row.attr("data-managed") === "true";
        return value;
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
            <tr id="empty-row"><td colspan="{{columnCount}}" class="text-center text-muted">
                <i class="bi bi-box-seam" aria-hidden="true"></i>
                {{'no cluster environments' | i}}
            </td></tr>
            {{/if}}
            {{each items v}}
            <tr class="js-row" data-search="{{v.search}}" data-node="{{v.node}}" data-name="{{v.name}}"
                data-state="{{v.state}}" data-managed="{{v.managed ? 'true' : 'false'}}">
                {{if writer}}
                <td class="cell-select">{{if v.writable}}<input class="js-select" type="checkbox"
                    aria-label="{{'select row' | i}}">{{/if}}</td>
                {{/if}}
                <td class="cell-node-name text-nowrap">
                    <span class="node-name">{{v.node}}</span>
                    {{if v.local}}<span class="node-role-badge is-local">{{'local' | i}}</span>{{/if}}
                </td>
                <td>
                    {{if v.name}}
                    {{if v.managed}}
                    <a class="js-environment-detail" href="{{v.detailHref}}">{{v.name}}</a>
                    {{else}}
                    <button type="button" class="btn btn-link btn-sm p-0 js-environment-detail">{{v.name}}</button>
                    {{/if}}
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
                    {{each v.instances inst idx}}
                    {{if idx > 0}}, {{/if}}
                    {{if inst.href}}
                    <a href="{{inst.href}}" title="{{inst.title}}">{{inst.text}}</a>
                    {{else}}{{inst.text}}{{/if}}
                    {{/each}}
                </td>
                <td class="text-nowrap" title="{{v.createdAt}}">{{v.createdText}}</td>
            </tr>
            {{/each}}
            <tr id="filter-empty" class="d-none">
                <td colspan="{{columnCount}}" class="text-center text-muted">{{'no matching entries' | i}}</td>
            </tr>`, {items: items, writer: this.writer, columnCount: this.columnCount()}));
    }

    // Cloning opens the same create wizard pre-filled from the source, so every
    // copied field (name, node, template, members, project, deploy keys and
    // post-create commands) stays editable before the copy is submitted.
    openClone(item) {
        if (!item || !item.writable || !item.managed) {
            return;
        }
        if (this.canCreate && item.template && item.template !== "—") {
            this.openCreate(item);
            return;
        }
        super.openClone(item);
    }

    openDetail(item, trigger) {
        const host = $(this.id("#environment-detail-host"));
        if (host.children().length) {
            return;
        }
        const state = {item, trigger, seq: 0, refreshing: false};
        const canDelete = item.writable && item.managed;
        const canClone = item.writable && item.managed;
        host.html(this.detailModalHTML(item, canDelete, canClone));
        const modal = host.children();
        modal.one("hidden.bs.modal", () => {
            modal.remove();
            state.seq++;
            if (this.alive) {
                trigger.trigger("focus");
            }
        });
        this.bindFormDismiss(modal);
        this.bindDetailActions(modal, state);
        this.openModal(modal);
        this.bindMemberLogs(modal, item.name);
        this.loadTask(item.taskID, modal.find("[data-environment-task-state]"));
    }

    // Clone and delete close this dialog first; refresh reloads the detail
    // definition, state and members in place so a live environment stays open.
    bindDetailActions(modal, state) {
        modal.off("click.envdetail", "[data-detail-action]")
            .on("click.envdetail", "[data-detail-action]", (event) => {
                const action = $(event.currentTarget).attr("data-detail-action");
                if (action === "refresh") {
                    event.preventDefault();
                    this.refreshDetail(modal, state);
                    return;
                }
                if (action === "clone") {
                    modal.one("hidden.bs.modal", () => {
                        if (this.alive) {
                            this.openClone(state.item);
                        }
                    });
                    hideModal(modal);
                } else if (action === "delete") {
                    modal.one("hidden.bs.modal", () => {
                        if (this.alive) {
                            this.confirmDelete(state.item.name, () => this.refresh());
                        }
                    });
                    hideModal(modal);
                }
            });
    }

    refreshDetail(modal, state) {
        if (!state.item || state.refreshing) {
            return;
        }
        const name = state.item.name;
        const managed = state.item.managed;
        const node = state.item.node;
        state.refreshing = true;
        const seq = ++state.seq;
        const button = modal.find("[data-detail-action=refresh]");
        const errorBox = modal.find("[data-detail-refresh-error]");
        button.prop("disabled", true).find("i").attr("class", "spinner-border spinner-border-sm");
        errorBox.addClass("d-none").text("");
        const finish = () => {
            state.refreshing = false;
        };
        const apply = (fresh) => {
            if (!this.alive || !modal[0].isConnected || seq !== state.seq) {
                finish();
                return;
            }
            state.item = fresh;
            const canDelete = fresh.writable && fresh.managed;
            const canClone = fresh.writable && fresh.managed;
            modal.find(".modal-dialog").html(this.detailContentHTML(fresh, canDelete, canClone));
            this.bindFormDismiss(modal);
            this.bindMemberLogs(modal, fresh.name);
            this.loadTask(fresh.taskID, modal.find("[data-environment-task-state]"));
            finish();
        };
        const fail = (err) => {
            if (!this.alive || !modal[0].isConnected || seq !== state.seq) {
                finish();
                return;
            }
            button.prop("disabled", false).find("i").attr("class", "bi bi-arrow-clockwise");
            errorBox.removeClass("d-none")
                .text(`${I18N.i("failed to load cluster environments")}: ${this.reason(err || {})}`);
            finish();
        };
        if (managed) {
            this.api.environment(name, (resp) => apply(normalizeEnvironment(resp)), fail);
            return;
        }
        // Node-local environments are only listed by the aggregate endpoint.
        this.api.environments({limit: 1000}, (resp) => {
            const items = ((resp && Array.isArray(resp.items)) ? resp.items : []).map(normalizeEnvironment);
            const found = items.find((entry) => entry.name === name && entry.node === node);
            if (!found) {
                fail({responseJSON: {error: {message: I18N.i("no cluster environments")}}});
                return;
            }
            apply(found);
        }, fail);
    }

    detailModalHTML(item, canDelete, canClone) {
        return `
        <div id="environment-detail-modal" class="modal fade" tabindex="-1" role="dialog"
             aria-hidden="true" aria-labelledby="environment-detail-title">
            <div class="modal-dialog modal-dialog-centered modal-lg" role="document">
                ${this.detailContentHTML(item, canDelete, canClone)}
            </div>
        </div>`;
    }

    detailContentHTML(item, canDelete, canClone) {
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
        ];
        // Managed environments list every member (links, state and bootstrap
        // log) in the Members table below; an extra Instance row would repeat
        // the same names. Node-local environments have no member table, so the
        // single instance link stays in the facts.
        if (!item.managed) {
            facts.push({label: "instance", value: item.instanceText, href: item.instanceHref, instances: item.instances});
        }
        facts.push({label: "created at", value: item.createdAt});
        return this.compile(`
                <div class="modal-content">
                    <div class="modal-header">
                        <h5 class="modal-title" id="environment-detail-title">{{'environment details' | i}}</h5>
                        <button type="button" class="close" data-dismiss="modal"
                                aria-label="{{'close' | i}}"><span aria-hidden="true">&times;</span></button>
                    </div>
                    <div class="modal-body" id="environment-detail-body">
                        <div class="alert alert-danger d-none" data-detail-refresh-error role="alert"></div>
                        {{if error}}<div class="alert alert-danger" role="alert">{{error}}</div>{{/if}}
                        <div class="res-overview">
                            <dl class="res-facts">
                                {{each facts fact}}
                                <div class="res-fact">
                                    <dt>{{fact.label | i}}</dt>
                                    <dd>
                                        {{if fact.instances}}
                                        {{each fact.instances inst idx}}
                                        {{if idx > 0}}, {{/if}}
                                        {{if inst.href}}
                                        <a href="{{inst.href}}" title="{{inst.title}}">{{inst.text}}</a>
                                        {{else}}{{inst.text || '—'}}{{/if}}
                                        {{if inst.log}}
                                        <button type="button" class="btn btn-link btn-sm p-0 ml-1"
                                                data-member-log="{{inst.member}}" title="{{'view bootstrap log' | i}}"
                                                aria-label="{{'view bootstrap log' | i}}">
                                            <i class="bi bi-file-text" aria-hidden="true"></i>
                                        </button>
                                        {{/if}}
                                        {{/each}}
                                        {{else if fact.href}}
                                        <a href="{{fact.href}}" {{if fact.external}}target="_blank" rel="noopener noreferrer"{{/if}}>{{fact.value}}</a>
                                        {{else if fact.state}}
                                        <span class="{{fact.stateClass}}" data-state="{{fact.state}}">{{fact.value}}</span>
                                        {{else}}{{fact.value || '—'}}{{/if}}
                                    </dd>
                                </div>
                                {{/each}}
                                {{if taskID}}
                                <div class="res-fact">
                                    <dt>{{'task' | i}}</dt>
                                    <dd>
                                        <code>{{taskID}}</code>
                                        <span class="text-muted small ml-2" data-environment-task-state></span>
                                    </dd>
                                </div>
                                {{/if}}
                                {{if postCreate}}
                                <div class="res-fact res-fact-wide">
                                    <dt>{{'post create command' | i}}</dt>
                                    <dd><pre class="res-code small mb-0">{{postCreate}}</pre></dd>
                                </div>
                                {{/if}}
                            </dl>
                        </div>
                        {{if managed}}
                        ${ENVIRONMENT_MEMBERS_TEMPLATE}
                        {{/if}}
                    </div>
                    <div class="modal-footer">
                        {{if canClone}}
                        <button type="button" class="btn btn-outline-info btn-sm{{if !canDelete}} mr-auto{{/if}}"
                                data-detail-action="clone">
                            <i class="bi bi-files" aria-hidden="true"></i>{{'clone environment' | i}}
                        </button>
                        {{/if}}
                        {{if canDelete}}
                        <button type="button" class="btn btn-outline-danger btn-sm{{if !canClone}} mr-auto{{/if}}"
                                data-detail-action="delete">
                            <i class="bi bi-trash" aria-hidden="true"></i>{{'delete' | i}}
                        </button>
                        {{/if}}
                        <button type="button" class="btn btn-outline-dark btn-sm" data-detail-action="refresh">
                            <i class="bi bi-arrow-clockwise" aria-hidden="true"></i>{{'refresh' | i}}
                        </button>
                        <button id="environment-detail-close" type="button" class="btn btn-outline-dark btn-sm"
                                data-dismiss="modal">{{'close' | i}}</button>
                    </div>
                </div>`, {...item, canDelete, canClone, facts});
    }

    // ---- create dialog ----------------------------------------------------
    // The dialog is rendered once and only its selects are refreshed on every
    // open, so the field bindings cannot stack.
    renderCreate() {
        const modal = this.formModal("#create-modal");
        modal.html(this.compile(`
        <div class="modal-dialog modal-dialog-centered modal-lg create-modal create-modal-scrollable environment-create-modal" role="document">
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
                    <div class="row env-wizard-layout">
                        <div class="col-3 border-right">
                            <ul id="create-env-steps" class="nav flex-column nav-pills env-wizard-steps" role="tablist">
                        <li class="nav-item">
                            <a class="nav-link" href="#" data-step="0" data-target="#create-env-pane-basics">1. {{'environment basics' | i}}</a>
                        </li>
                        <li class="nav-item">
                            <a class="nav-link" href="#" data-step="1" data-target="#create-env-pane-repository">2. {{'git repository' | i}}</a>
                        </li>
                        <li class="nav-item">
                            <a class="nav-link" href="#" data-step="2" data-target="#create-env-pane-automation">3. {{'automation repository' | i}}</a>
                        </li>
                                <li class="nav-item">
                                    <a class="nav-link" href="#" data-step="3" data-target="#create-env-pane-guest">4. {{'guest configuration' | i}}</a>
                                </li>
                            </ul>
                        </div>
                        <div class="col-9">
                    <form id="create-env-form" autocomplete="off">
                        <div id="create-env-pane-basics" class="d-none">
                            <section class="card" aria-labelledby="create-env-basics-heading">
                                <h2 class="card-header" id="create-env-basics-heading">{{'environment basics' | i}}</h2>
                                <div class="card-body">
                                    <div class="form-row">
                                        <div class="form-group col-md-6">
                                            <label for="create-env-name" class="col-form-label-sm">{{'environment name' | i}}</label>
                                            <input id="create-env-name" name="name" type="text"
                                                   class="form-control form-control-sm" autocomplete="off" required>
                                        </div>
                                        <div class="form-group col-md-6">
                                            <label for="create-env-node" class="col-form-label-sm">{{'node' | i}}</label>
                                            <select id="create-env-node" name="node"
                                                    class="form-control form-control-sm"></select>
                                        </div>
                                    </div>
                                    <div class="form-row">
                                        <div class="form-group col-md-6 mb-0">
                                            <label for="create-env-template" class="col-form-label-sm">{{'template' | i}}</label>
                                            <select id="create-env-template" name="template"
                                                    class="form-control form-control-sm" required></select>
                                        </div>
                                        <div class="form-group col-md-6 mb-0">
                                            <label for="create-env-clone" class="col-form-label-sm">{{'clone mode' | i}}</label>
                                            <select id="create-env-clone" name="clone"
                                                    class="form-control form-control-sm">
                                                <option value="linked" selected>{{'linked clone' | i}}</option>
                                                <option value="full">{{'full clone' | i}}</option>
                                            </select>
                                        </div>
                                    </div>
                                    <div class="form-group mb-0 mt-3">
                                        <div class="d-flex align-items-center justify-content-between mb-1">
                                            <label id="create-env-instances-label" class="mb-0">{{'environment instances' | i}}</label>
                                            <button id="create-env-add-member" type="button"
                                                    class="btn btn-outline-info btn-sm">
                                                <i class="bi bi-plus-lg" aria-hidden="true"></i>{{'add environment instance' | i}}
                                            </button>
                                        </div>
                                        <div id="create-env-members" class="form-row"></div>
                                        <small id="create-env-instances-hint" class="form-text text-muted mb-0">{{'environment instances hint' | i}}</small>
                                    </div>
                                    <div class="form-group mb-0 mt-3">
                                        <div class="d-flex align-items-center justify-content-between mb-1">
                                            <label id="create-env-networks-label" class="mb-0">{{'environment networks' | i}}</label>
                                            <button id="create-env-add-network" type="button"
                                                    class="btn btn-outline-info btn-sm">
                                                <i class="bi bi-plus-lg" aria-hidden="true"></i>{{'add environment network' | i}}
                                            </button>
                                        </div>
                                        <div id="create-env-networks" class="form-row"></div>
                                        <small id="create-env-networks-hint" class="form-text text-muted mb-0">{{'environment networks hint' | i}}</small>
                                    </div>
                                </div>
                            </section>
                        </div>
                        <div id="create-env-pane-repository" class="d-none">
                            <section class="card" aria-labelledby="create-env-repo-heading">
                                <h2 class="card-header" id="create-env-repo-heading">{{'git repository' | i}}</h2>
                                <div class="card-body">
                                    <div class="form-group">
                                        <label for="create-env-project" class="col-form-label-sm">{{'project url' | i}}</label>
                                        <div class="input-group input-group-sm">
                                            <input id="create-env-project" name="projectUrl" type="text"
                                                   class="form-control form-control-sm" autocomplete="off" required
                                                   placeholder="git@github.com:acme/app.git">
                                            <div class="input-group-append">
                                                <button type="button" class="btn btn-outline-info" data-test-project>
                                                    <i class="bi bi-plug" aria-hidden="true"></i>{{'test access' | i}}
                                                </button>
                                            </div>
                                        </div>
                                        <div class="form-text mb-0 d-none" data-project-preflight-result role="status" aria-live="polite"></div>
                                    </div>
                                    <div class="form-row">
                                        <div class="form-group col-md-6">
                                            <label for="create-env-ref" class="col-form-label-sm">{{'git ref' | i}}</label>
                                            <select id="create-env-ref" name="projectRef"
                                                    class="form-control form-control-sm">
                                                <option value="">{{'default branch' | i}}</option>
                                            </select>
                                            <small class="form-text text-muted mb-0">{{'git ref hint' | i}}</small>
                                        </div>
                                        <div class="form-group col-md-6">
                                            <label for="create-env-path" class="col-form-label-sm">{{'guest path' | i}}</label>
                                            <input id="create-env-path" name="projectPath" type="text"
                                                   class="form-control form-control-sm" autocomplete="off"
                                                   placeholder="/home/ubuntu/repo">
                                        </div>
                                    </div>
                                    <div class="form-row">
                                        <div class="form-group col-md-6 mb-0">
                                            <label for="create-env-secret" class="col-form-label-sm">{{'deploy key' | i}}</label>
                                            <select id="create-env-secret" name="secretRef"
                                                    class="form-control form-control-sm">
                                                <option value="">{{'public repository no key' | i}}</option>
                                            </select>
                                            <small class="form-text text-muted mb-0">{{'ssh repository key hint' | i}}</small>
                                        </div>
                                    </div>
                                </div>
                            </section>
                        </div>
                        <div id="create-env-pane-automation" class="d-none">
                            <section class="card" aria-labelledby="create-env-auto-heading">
                                <h2 class="card-header" id="create-env-auto-heading">{{'automation repository' | i}}</h2>
                                <div class="card-body">
                                    <div class="form-group">
                                        <label for="create-env-auto-url" class="col-form-label-sm">{{'automation repo url' | i}}</label>
                                        <div class="input-group input-group-sm">
                                            <input id="create-env-auto-url" name="autoUrl" type="text"
                                                   class="form-control form-control-sm" autocomplete="off"
                                                   placeholder="git@github.com:acme/star-auto.git">
                                            <div class="input-group-append">
                                                <button type="button" class="btn btn-outline-info" data-test-auto>
                                                    <i class="bi bi-plug" aria-hidden="true"></i>{{'test access' | i}}
                                                </button>
                                            </div>
                                        </div>
                                        <div class="form-text text-muted mb-0">{{'automation repository hint' | i}}</div>
                                        <div class="form-text mb-0 d-none" data-auto-preflight-result role="status" aria-live="polite"></div>
                                    </div>
                                    <div class="form-row">
                                        <div class="form-group col-md-4">
                                            <label for="create-env-auto-ref" class="col-form-label-sm">{{'automation git ref' | i}}</label>
                                            <select id="create-env-auto-ref" name="autoRef"
                                                    class="form-control form-control-sm">
                                                <option value="">{{'default branch' | i}}</option>
                                            </select>
                                        </div>
                                        <div class="form-group col-md-4">
                                            <label for="create-env-auto-path" class="col-form-label-sm">{{'automation guest path' | i}}</label>
                                            <input id="create-env-auto-path" name="autoPath" type="text"
                                                   class="form-control form-control-sm" autocomplete="off"
                                                   placeholder="/home/ubuntu/star-auto">
                                        </div>
                                        <div class="form-group col-md-4">
                                            <label for="create-env-auto-dir" class="col-form-label-sm">{{'automation scripts dir' | i}}</label>
                                            <input id="create-env-auto-dir" name="autoDir" type="text"
                                                   class="form-control form-control-sm" autocomplete="off"
                                                   placeholder=".star/auto">
                                        </div>
                                    </div>
                                    <div class="form-row">
                                        <div class="form-group col-md-6 mb-0">
                                            <label for="create-env-auto-secret" class="col-form-label-sm">{{'automation deploy key' | i}}</label>
                                            <select id="create-env-auto-secret" name="autoSecretRef"
                                                    class="form-control form-control-sm">
                                                <option value="">{{'inherit project deploy key' | i}}</option>
                                            </select>
                                            <small class="form-text text-muted mb-0">{{'automation deploy key hint' | i}}</small>
                                        </div>
                                    </div>
                                </div>
                            </section>
                        </div>
                        <div id="create-env-pane-guest" class="d-none">
                            <section class="card" aria-labelledby="create-env-guest-heading">
                                <h2 class="card-header" id="create-env-guest-heading">{{'guest configuration' | i}}</h2>
                                <div class="card-body">
                                    <div class="form-group">
                                        <button type="button" class="btn btn-link btn-sm p-0 text-left"
                                                data-toggle="collapse" data-target="#create-env-post-collapse"
                                                aria-expanded="false" aria-controls="create-env-post-collapse">
                                            <i class="bi bi-chevron-right" aria-hidden="true"></i>{{'post create command' | i}}
                                        </button>
                                        <div class="collapse" id="create-env-post-collapse">
                                            <div class="pt-2">
                                                <textarea id="create-env-post" name="postCreate" rows="3"
                                                          class="form-control form-control-sm"
                                                          aria-describedby="create-env-post-hint"></textarea>
                                                <small class="form-text text-muted" id="create-env-post-hint">{{'post create commands hint' | i}}</small>
                                            </div>
                                        </div>
                                    </div>
                                    <div class="form-group mb-0">
                                        <label for="create-env-ssh" class="col-form-label-sm">{{'ssh public keys' | i}}</label>
                                        <textarea id="create-env-ssh" name="sshKeys" rows="2"
                                                  class="form-control form-control-sm"
                                                  placeholder="{{'ssh public keys hint' | i}}"></textarea>
                                    </div>
                                </div>
                            </section>
                        </div>
                    </form>
                        </div>
                    </div>
                </div>
                <div class="modal-footer">
                    <button name="cancel-btn" type="button" class="btn btn-outline-dark btn-sm"
                            data-dismiss="modal">{{'cancel' | i}}</button>
                    <button id="env-wizard-prev" type="button" class="btn btn-outline-dark btn-sm">
                        <i class="bi bi-chevron-left" aria-hidden="true"></i>{{'previous' | i}}
                    </button>
                    <button id="env-wizard-next" type="button" class="btn btn-outline-info btn-sm">
                        {{'next' | i}}<i class="bi bi-chevron-right" aria-hidden="true"></i>
                    </button>
                    <button id="env-wizard-submit" name="finish-btn" type="button" class="btn btn-outline-success btn-sm">
                        {{'create' | i}}
                    </button>
                </div>
            </div>
        </div>`));
        this.bindFormDismiss(modal);
        modal.off("hidden.bs.modal.polarstar").on("hidden.bs.modal.polarstar", () => {
            this.clearCloneDraft();
        });
        const sshInput = modal.find("textarea[name=sshKeys]");
        this.sshKeyPicker = new SavedSSHKeysWid({parent: sshInput.parent(), input: sshInput, items: []});
        modal.find("#create-env-steps a").off("click").on("click", (e) => {
            e.preventDefault();
            this.showCreateStep(Number($(e.currentTarget).attr("data-step")) || 0);
        });
        modal.find("#env-wizard-prev").off("click").on("click", () => {
            if (this.createStep > 0) {
                this.showCreateStep(this.createStep - 1);
            }
        });
        modal.find("#env-wizard-next").off("click").on("click", () => {
            if (this.validateCreateStep(this.createStep)) {
                this.showCreateStep(this.createStep + 1);
            }
        });
        modal.find("#env-wizard-submit").off("click").on("click", () => this.submitCreate());
        modal.find("#create-env-add-member").off("click").on("click", () => this.addCreateMember());
        modal.find("#create-env-members").off("click", "[data-remove-member]")
            .on("click", "[data-remove-member]", (e) => {
                $(e.currentTarget).closest("[data-env-member-row]").remove();
            });
        modal.find("#create-env-add-network").off("click").on("click", () => this.addCreateNetwork());
        modal.find("#create-env-networks").off("click", "[data-remove-network]")
            .on("click", "[data-remove-network]", (e) => {
                $(e.currentTarget).closest("[data-env-network-row]").remove();
                this.updateCreateNetworkActions();
            });
        if (Permission.canWriteCluster() || Permission.isManagerGuestSession()) {
            // Administrators and manager guest password sessions can run the
            // repository preflight through the manager proxy. Scoped env:rw
            // tokens keep the ref-input fallback to avoid changing their
            // existing wizard contract (the backend still accepts their
            // preflight if a caller invokes it directly).
            modal.find("[data-test-project]").off("click").on("click", () => this.testCreateRepository("project"));
            modal.find("[data-test-auto]").off("click").on("click", () => this.testCreateRepository("auto"));
        } else {
            // Listing branches uses the node proxy. Read-only viewers can
            // still specify a ref directly and creation performs the preflight.
            modal.find("[data-test-project], [data-test-auto]").closest(".input-group-append").remove();
            modal.find("select[name=projectRef], select[name=autoRef]").each((_, select) => {
                $(select).next("small").remove();
                $(select).replaceWith($("<input>", {
                    id: select.id, name: select.name, class: select.className,
                    type: "text", placeholder: I18N.i("default branch"),
                }));
            });
        }
        modal.find("input[name=projectUrl], input[name=autoUrl]").off("input.branches").on("input.branches", (e) => {
            const input = $(e.currentTarget);
            const auto = e.currentTarget.name === "autoUrl";
            const {url, ref} = Utils.repositoryInput(input.val());
            if (url !== input.val().trim()) {
                input.val(url);
            }
            this.resetCreateBranches(auto ? "autoRef" : "projectRef", ref);
            modal.find(auto ? "[data-auto-preflight-result]" : "[data-project-preflight-result]")
                .addClass("d-none").text("");
        });
        modal.find("[name=node]").off("change").on("change", () => {
            this.loadCreateTemplates();
            this.populateCreateSecrets();
        });
        this.showCreateStep(0);
    }

    // The create dialog is a four-step wizard. Steps switch in place so the
    // dialog keeps one height, and each step shows only its own card instead of
    // the whole form. The footer exposes Previous/Next and swaps Next for
    // Create on the final step.
    showCreateStep(pos) {
        const modal = this.formModal("#create-modal");
        const links = modal.find("#create-env-steps a");
        if (links.length === 0) {
            return;
        }
        const last = links.length - 1;
        pos = Math.max(0, Math.min(last, Number(pos) || 0));
        this.createStep = pos;
        links.each((i, el) => {
            const link = $(el);
            const active = i === pos;
            link.toggleClass("active", active).attr("aria-selected", active ? "true" : "false");
            modal.find(link.attr("data-target")).toggleClass("d-none", !active);
        });
        modal.find("#env-wizard-prev").prop("disabled", pos === 0);
        modal.find("#env-wizard-next").toggleClass("d-none", pos === last);
        modal.find("#env-wizard-submit").toggleClass("d-none", pos !== last);
        this.showCreateError("");
        modal.find(".modal-body").scrollTop(0);
    }

    showCreateError(message) {
        const box = this.formModal("#create-modal").find("[data-environment-error]");
        box.toggleClass("d-none", !message).text(message || "");
    }

    fillMemberTemplates() {
        const modal = this.formModal("#create-modal");
        modal.find("[data-env-member-row]").each((i, el) => {
            const row = $(el);
            const placement = row.find("[name=memberNode]");
            const currentNode = placement.val();
            placement.empty().append(new Option(I18N.i("inherit environment node"), ""));
            for (const name of this.createNodes) {
                placement.append(new Option(name, name));
            }
            if (currentNode) {
                this.ensureOption(placement, currentNode);
            }
            const target = placement.val() || modal.find("[name=node]").val();
            const templates = this.createTemplates.filter((item) => !target || item.node === target);
            const names = uniqueValues(templates.map((item) => item.name));
            const select = row.find("[name=memberTemplate]");
            const current = select.val();
            select.empty();
            for (const name of names) {
                select.append(new Option(name, name));
            }
            if (names.includes(current)) {
                select.val(current);
            } else if (!names.length) {
                select.append(new Option(I18N.i("no available templates"), ""));
            }
            select.prop("disabled", !names.length);
        });
    }

    // ensureOption keeps a copied value selectable even when the node catalog
    // no longer lists it; the server still validates the submitted request.
    ensureOption(select, value) {
        if (!select || !select.length || !value) {
            return;
        }
        const present = select.find("option").filter((i, el) => String(el.value) === String(value)).length > 0;
        if (!present) {
            select.append(new Option(String(value), String(value)));
        }
        select.val(String(value));
    }

    // addCreateNetwork adds the optional private VXLAN row. The manager
    // currently supports one environment network; the Add button disables
    // while a row exists, and removing the row creates the environment without
    // an environment network. Clones prefill name/prefix/MTU but leave VNI on
    // auto so the copy gets a fresh allocation.
    addCreateNetwork(network = null) {
        const modal = this.formModal("#create-modal");
        const rows = modal.find("#create-env-networks");
        const row = $(`<div class="col-12 mb-2" data-env-network-row>
                <div class="env-network-row">
                    <input type="text" class="form-control form-control-sm env-network-name"
                           name="networkName" autocomplete="off" placeholder="k8s-net"
                           aria-label="${I18N.i("network name")}">
                    <input type="text" class="form-control form-control-sm env-network-prefix"
                           name="networkPrefix" autocomplete="off" placeholder="10.77.0.0/24"
                           aria-label="${I18N.i("prefix")}">
                    <input type="number" class="form-control form-control-sm env-network-mtu"
                           name="networkMtu" value="1450" aria-label="${I18N.i("mtu")}">
                    <input type="number" class="form-control form-control-sm env-network-vni"
                           name="networkVni" placeholder="${I18N.i("auto allocate")}"
                           aria-label="${I18N.i("vni")}">
                    <button type="button" class="btn btn-outline-danger btn-sm env-network-remove"
                            data-remove-network title="${I18N.i("remove environment network")}"
                            aria-label="${I18N.i("remove environment network")}">
                        <i class="bi bi-x-lg" aria-hidden="true"></i>
                    </button>
                </div>
            </div>`);
        row.find("input[name=networkName]").val(network && network.name ? String(network.name) : "lab");
        row.find("input[name=networkPrefix]").val(network && network.prefix ? String(network.prefix) : "10.77.0.0/24");
        row.find("input[name=networkMtu]").val(network && network.mtu ? String(network.mtu) : "1450");
        rows.append(row);
        this.updateCreateNetworkActions();
        return row;
    }

    updateCreateNetworkActions() {
        const modal = this.formModal("#create-modal");
        const count = modal.find("#create-env-networks [data-env-network-row]").length;
        modal.find("#create-env-add-network").prop("disabled", count > 0);
    }

    readCreateNetworks() {
        const modal = this.formModal("#create-modal");
        const networks = [];
        modal.find("#create-env-networks [data-env-network-row]").each((i, el) => {
            const row = $(el);
            const name = String(row.find("input[name=networkName]").val() || "").trim();
            const prefix = String(row.find("input[name=networkPrefix]").val() || "").trim();
            const mtu = Number(row.find("input[name=networkMtu]").val()) || 0;
            const vni = Number(row.find("input[name=networkVni]").val()) || 0;
            if (name === "" && prefix === "" && mtu === 0 && vni === 0) {
                return;
            }
            const network = {name: name, provider: "vxlan-mesh", prefix: prefix, mtu: mtu};
            if (vni > 0) {
                network.vni = vni;
            }
            networks.push(network);
        });
        return networks;
    }

    addCreateMember(member = null) {
        const modal = this.formModal("#create-modal");
        const rows = modal.find("#create-env-members");
        const seq = rows.children().length + 2;
        // One member per full-width row. The old half-width input-group let
        // the node/template/clone selects squeeze the name input to a few
        // pixels; the flex row keeps the name readable and wraps on narrow
        // dialogs.
        const row = $(`<div class="col-12 mb-2" data-env-member-row>
                <div class="env-member-row">
                    <input type="text" class="form-control form-control-sm env-member-name"
                           name="memberName" autocomplete="off"
                           placeholder="vm${seq}" aria-label="${I18N.i("instance name")}">
                    <select class="form-control form-control-sm env-member-node" name="memberNode"
                            aria-label="${I18N.i("node")}"></select>
                    <select class="form-control form-control-sm env-member-template" name="memberTemplate"
                            aria-label="${I18N.i("template")}"></select>
                    <select class="form-control form-control-sm env-member-clone" name="memberClone"
                            aria-label="${I18N.i("clone mode")}">
                        <option value="linked" selected>${I18N.i("linked clone")}</option>
                        <option value="full">${I18N.i("full clone")}</option>
                    </select>
                    <button type="button" class="btn btn-outline-danger btn-sm env-member-remove"
                            data-remove-member
                            title="${I18N.i("remove environment instance")}" aria-label="${I18N.i("remove environment instance")}">
                        <i class="bi bi-x-lg" aria-hidden="true"></i>
                    </button>
                </div>
            </div>`);
        row.find("select[name=memberClone]").val(String(modal.find("select[name=clone]").val() || "linked"));
        if (member) {
            row.find("input[name=memberName]").val(String(member.name || ""));
            row.find("select[name=memberClone]").val(member.clone === "full" ? "full" : "linked");
            if (member.resources && typeof member.resources === "object") {
                row.data("resources", {...member.resources});
            }
        }
        rows.append(row);
        const placement = row.find("[name=memberNode]");
        placement.on("change", () => this.fillMemberTemplates());
        if (member && member.node) {
            this.ensureOption(placement, member.node);
            placement.val(String(member.node));
        }
        this.fillMemberTemplates();
        const select = row.find("select[name=memberTemplate]");
        const wanted = member && member.template
            ? String(member.template)
            : String(modal.find("select[name=template]").val() || "");
        if (wanted && (member || select.find("option").toArray().some((option) => option.value === wanted))) {
            this.ensureOption(select, wanted);
        }
        if (!member) {
            row.find("input[name=memberName]").trigger("focus");
        }
    }

    readCreateMembers() {
        const modal = this.formModal("#create-modal");
        const members = [];
        modal.find("#create-env-members [data-env-member-row]").each((i, el) => {
            const row = $(el);
            const member = {
                name: String(row.find("input[name=memberName]").val() || "").trim(),
                template: String(row.find("select[name=memberTemplate]").val() || "").trim(),
                clone: String(row.find("select[name=memberClone]").val() || "linked"),
            };
            const node = row.find("[name=memberNode]").val();
            if (node) {
                member.node = node;
            }
            const resources = row.data("resources");
            if (resources && typeof resources === "object" && Object.keys(resources).length > 0) {
                member.resources = resources;
            }
            members.push(member);
        });
        return members;
    }

    validateCreateMembers(name) {
        const members = this.readCreateMembers();
        const seen = new Set([name]);
        for (const member of members) {
            if (member.name === "") {
                this.showCreateError(I18N.i("instance name required"));
                return false;
            }
            if (seen.has(member.name)) {
                this.showCreateError(I18N.i("duplicate instance name"));
                return false;
            }
            seen.add(member.name);
            if (member.template === "") {
                this.showCreateError(I18N.i("template required"));
                return false;
            }
        }
        return true;
    }

    validateCreateStep(pos) {
        const modal = this.formModal("#create-modal");
        const value = (name) => String(modal.find(`[name=${name}]`).val() || "").trim();
        if (pos === 0) {
            if (value("name") === "") {
                this.showCreateError(I18N.i("environment name required"));
                modal.find("[name=name]").focus();
                return false;
            }
            if (value("template") === "") {
                this.showCreateError(I18N.i("template required"));
                return false;
            }
            if (!this.validateCreateMembers(value("name"))) {
                return false;
            }
        } else if (pos === 1 && value("projectUrl") === "") {
            this.showCreateError(I18N.i("project url required"));
            modal.find("[name=projectUrl]").focus();
            return false;
        }
        this.showCreateError("");
        return true;
    }

    clearCloneDraft() {
        this.pendingClone = null;
        this.cloneResources = null;
        this.createFromClone = false;
        this.cloneSelectionApplied = false;
        this.cloneSecretsApplied = false;
    }

    // Clone opens the normal create wizard with every source field filled in.
    // The fields stay editable; submitting posts the edited definition.
    openCreate(source = null) {
        const modal = this.openForm("#create-modal");
        const form = modal.find("form");
        if (form.length > 0 && typeof form[0].reset === "function") {
            form[0].reset();
        }
        modal.find("[data-environment-error]").addClass("d-none").text("");
        modal.find("#create-env-members").empty();
        modal.find("#create-env-networks").empty();
        this.updateCreateNetworkActions();
        const postCollapse = modal.find("#create-env-post-collapse");
        if (typeof postCollapse.collapse === "function") {
            postCollapse.collapse("hide");
        } else {
            postCollapse.removeClass("show");
        }
        modal.find("[data-target='#create-env-post-collapse']").attr("aria-expanded", "false");
        this.fillMemberTemplates();
        modal.find("[name=template]").prop("disabled", true).empty()
            .append(new Option(I18N.i("select template"), ""));
        this.showCreateStep(0);
        modal.find("select[name=secretRef]").empty()
            .append(new Option(I18N.i("public repository no key"), ""));
        modal.find("select[name=autoSecretRef]").empty()
            .append(new Option(I18N.i("inherit project deploy key"), ""));
        this.resetCreateBranches("projectRef");
        this.resetCreateBranches("autoRef");
        this.createSecrets = [];
        if (this.sshKeyPicker) {
            this.sshKeyPicker.setItems([]);
        }
        this.pendingClone = source || null;
        this.cloneResources = source && source.resources && typeof source.resources === "object" &&
            Object.keys(source.resources).length > 0 ? {...source.resources} : null;
        this.createFromClone = Boolean(source);
        this.cloneSelectionApplied = false;
        this.cloneSecretsApplied = false;
        if (source) {
            this.applyCloneFields(modal);
            // Apply the copied deploy key before the async node/key lists load.
            // The key list may be filtered, slow or fail; the cloned selection
            // must still reach the submit payload.
            this.applyCloneSecrets();
        }
        this.loadCreateNodes();
        this.loadCreateSecrets();
    }

    // Text fields and repository URLs can be placed immediately. Node, template,
    // members and deploy keys are filled as their async option lists arrive.
    applyCloneFields(modal) {
        const source = this.pendingClone;
        if (!source) {
            return;
        }
        modal.find("[name=name]").val(`${source.name}-copy`);
        modal.find("[name=clone]").val(source.clone === "full" ? "full" : "linked");
        modal.find("[name=projectUrl]").val(source.projectURL || "");
        modal.find("[name=projectPath]").val(source.projectPath || "");
        modal.find("[name=postCreate]").val(source.postCreate || "");
        modal.find("[name=autoUrl]").val(source.autoURL || "");
        modal.find("[name=autoPath]").val(source.autoPath || "");
        modal.find("[name=autoDir]").val(source.autoDir || "");
        modal.find("[name=sshKeys]").val((source.sshKeys || []).join("\n"));
        const sourceNetworks = Array.isArray(source.networks) ? source.networks : [];
        if (sourceNetworks.length > 0) {
            this.addCreateNetwork(sourceNetworks[0]);
        }
        this.resetCreateBranches("projectRef", source.projectRef || "");
        this.resetCreateBranches("autoRef", source.autoRef || "");
    }

    applyCloneSelection(modal) {
        const source = this.pendingClone;
        if (!source || this.cloneSelectionApplied) {
            return;
        }
        this.cloneSelectionApplied = true;
        if (source.nodeName) {
            this.ensureOption(modal.find("[name=node]"), source.nodeName);
        }
        const template = modal.find("[name=template]");
        if (source.template && source.template !== "—") {
            this.ensureOption(template, source.template);
            template.prop("disabled", false);
        }
        this.fillMemberTemplates();
        for (const member of (source.members || []).slice(1)) {
            this.addCreateMember(member);
        }
    }

    applyCloneSecrets() {
        const source = this.pendingClone;
        if (!source || this.cloneSecretsApplied) {
            return;
        }
        const modal = this.formModal("#create-modal");
        if (!modal.length) {
            return;
        }
        this.cloneSecretsApplied = true;
        if (source.secretRef) {
            this.ensureOption(modal.find("select[name=secretRef]"), source.secretRef);
        }
        if (source.autoSecretRef) {
            this.ensureOption(modal.find("select[name=autoSecretRef]"), source.autoSecretRef);
        }
    }

    // Deploy keys and saved login public keys live on the nodes; the manager's
    // aggregated secret list is filtered to the selected node. The dropdowns
    // keep the free-text fallback semantics: an empty deploy key means a public
    // repository (project) or the project deploy key (automation repository).
    loadCreateSecrets() {
        const modal = this.formModal("#create-modal");
        const seq = ++this.secretSeq;
        modal.find("select[name=secretRef], select[name=autoSecretRef]").prop("disabled", true);
        this.api.secrets({limit: 1000}, (resp) => {
            if (!this.alive || seq !== this.secretSeq) {
                return;
            }
            this.createSecrets = (resp && Array.isArray(resp.items)) ? resp.items : [];
            this.populateCreateSecrets();
        }, (err) => {
            if (!this.alive || seq !== this.secretSeq) {
                return;
            }
            this.createSecrets = [];
            this.populateCreateSecrets();
            this.alertFailure(err);
        });
    }

    populateCreateSecrets() {
        const modal = this.formModal("#create-modal");
        const node = String(modal.find("[name=node]").val() || "");
        const items = (Array.isArray(this.createSecrets) ? this.createSecrets : [])
            .filter((item) => item && item.name && (node === "" || String(item.node || "") === node));
        const deployKeys = new Map();
        for (const item of items) {
            if (String(item.type || "") !== "ssh_deploy_key") {
                continue;
            }
            const name = String(item.name);
            const nodes = deployKeys.get(name) || [];
            if (item.node) {
                nodes.push(String(item.node));
            }
            deployKeys.set(name, nodes);
        }
        const projectKeys = [];
        for (const [name, nodes] of deployKeys) {
            const suffix = node === "" && nodes.length ? ` · ${nodes.join(", ")}` : "";
            projectKeys.push({name, label: `${name}${suffix}`});
        }
        projectKeys.sort((a, b) => a.label.localeCompare(b.label));
        this.fillKeySelect(modal.find("select[name=secretRef]"),
            I18N.i("public repository no key"), projectKeys);
        this.fillKeySelect(modal.find("select[name=autoSecretRef]"),
            I18N.i("inherit project deploy key"), projectKeys);

        const savedKeys = [];
        const seen = new Set();
        for (const item of items) {
            if (String(item.type || "") !== "ssh_public_key" || !item.publicKey) {
                continue;
            }
            const publicKey = String(item.publicKey);
            if (seen.has(publicKey)) {
                continue;
            }
            seen.add(publicKey);
            let label = String(item.name);
            if (node === "" && item.node) {
                label = `${label} · ${String(item.node)}`;
            }
            savedKeys.push({name: label, publicKey, type: "ssh_public_key"});
        }
        savedKeys.sort((a, b) => a.name.localeCompare(b.name));
        if (this.sshKeyPicker) {
            this.sshKeyPicker.setItems(savedKeys);
        }
        this.applyCloneSecrets();
    }

    fillKeySelect(select, placeholder, keys) {
        const current = String(select.val() || "");
        select.empty().append(new Option(placeholder, ""));
        for (const key of keys) {
            select.append(new Option(key.label, key.name));
        }
        if (current !== "") {
            // Keep a copied or selected key even when the refreshed catalog no
            // longer lists it (for example while a cloned environment loads or
            // the node filter narrows). The server still validates the name.
            if (!keys.some((key) => key.name === current)) {
                select.append(new Option(current, current));
            }
            select.val(current);
        } else {
            select.val("");
        }
        select.prop("disabled", false);
    }

    // The node is optional: the empty option lets the manager place the
    // environment on a ready node that owns the template.
    loadCreateNodes() {
        const modal = this.formModal("#create-modal");
        const select = modal.find("[name=node]");
        if (!Permission.canReadCluster()) {
            select.empty().append(new Option(I18N.i("auto select node"), ""));
            this.loadCreateTemplates();
            return;
        }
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
            this.createNodes = names;
            select.empty().append(new Option(I18N.i("auto select node"), ""));
            for (const name of names) {
                select.append(new Option(name, name));
            }
            select.prop("disabled", false);
            if (this.pendingClone && this.pendingClone.nodeName) {
                this.ensureOption(select, this.pendingClone.nodeName);
                this.populateCreateSecrets();
            }
            this.loadCreateTemplates();
        }, (err) => {
            if (!this.alive || seq !== this.nodeSeq) {
                return;
            }
            this.createNodes = [];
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
                .sort((a, b) => String(a.name).localeCompare(String(b.name)));
            this.createTemplates = templates;
            if (!Permission.canReadCluster()) {
                this.createNodes = uniqueValues(templates.map((item) => item.node));
            }
            if (!Permission.canReadCluster() && node === "") {
                // Offer only the node names already present in the catalog.
                const nodes = modal.find("[name=node]");
                nodes.find("option:not(:first)").remove();
                for (const name of uniqueValues(templates.map((item) => item.node))) {
                    nodes.append(new Option(name, name));
                }
            }
            const seen = new Set();
            select.empty();
            for (const item of templates) {
                if (node && item.node !== node) {
                    continue;
                }
                const name = String(item.name);
                if (seen.has(name)) {
                    continue;
                }
                seen.add(name);
                const suffix = node === "" && item.node ? ` · ${String(item.node)}` : "";
                select.append(new Option(architectureLabel(`${name}${suffix}`, item.arch), name));
            }
            if (seen.size === 0) {
                select.append(new Option(I18N.i("no available templates"), ""));
            }
            select.prop("disabled", seen.size === 0);
            if (seen.size > 0) {
                select.val(Array.from(seen)[0]);
            }
            this.fillMemberTemplates();
            this.applyCloneSelection(modal);
            this.applyCloneSecrets();
        }, (err) => {
            if (!this.alive || seq !== this.templateSeq) {
                return;
            }
            this.createTemplates = [];
            select.empty().append(new Option(I18N.i("failed to load templates"), ""));
            this.fillMemberTemplates();
            this.alertFailure(err);
        });
    }

    resetCreateBranches(name, ref = "") {
        const field = this.formModal("#create-modal").find(`[name=${name}]`);
        if (field.is("select")) {
            field.empty().append(new Option(I18N.i("default branch"), ""));
            if (ref) {
                field.append(new Option(ref, ref));
            }
        }
        field.val(ref);
    }

    setCreateBranches(name, branches) {
        const select = this.formModal("#create-modal").find(`select[name=${name}]`);
        const current = String(select.val() || "");
        this.resetCreateBranches(name);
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

    // Repository access tests run on a node through the manager's node proxy,
    // so the node resolves its own deploy key. With auto placement the test
    // uses the first ready node that owns the selected template.
    preflightNode() {
        const modal = this.formModal("#create-modal");
        const node = String(modal.find("[name=node]").val() || "");
        if (node) {
            return node;
        }
        const template = String(modal.find("[name=template]").val() || "");
        const candidates = (this.createTemplates || [])
            .filter((item) => item && String(item.name || "") === template && item.node)
            .map((item) => String(item.node));
        if (candidates.length > 0) {
            return candidates[0];
        }
        return (this.createNodes || [])[0] || "";
    }

    testCreateRepository(kind) {
        const auto = kind === "auto";
        const modal = this.formModal("#create-modal");
        const url = Utils.repositoryURL(modal.find(`[name=${auto ? "autoUrl" : "projectUrl"}]`).val());
        const result = modal.find(auto ? "[data-auto-preflight-result]" : "[data-project-preflight-result]");
        const button = modal.find(auto ? "[data-test-auto]" : "[data-test-project]");
        const show = (state, text) => {
            result.removeClass("d-none text-muted text-success text-danger")
                .addClass(state === true ? "text-success" : state === false ? "text-danger" : "text-muted")
                .text(text || "");
        };
        if (url === "") {
            show(false, I18N.i("repository url required"));
            return;
        }
        const node = this.preflightNode();
        if (node === "") {
            show(false, I18N.i("no cluster nodes"));
            return;
        }
        let secretRef = String(modal.find(`[name=${auto ? "autoSecretRef" : "secretRef"}]`).val() || "").trim();
        if (auto && secretRef === "") {
            secretRef = String(modal.find("[name=secretRef]").val() || "").trim();
        }
        const body = {
            url: url,
            ref: String(modal.find(`[name=${auto ? "autoRef" : "projectRef"}]`).val() || "").trim(),
            secretRef: secretRef,
            branches: true,
        };
        button.prop("disabled", true);
        show(null, I18N.i("testing"));
        this.api.environmentPreflight(node, body, (resp) => {
            if (!this.alive) {
                return;
            }
            button.prop("disabled", false);
            this.setCreateBranches(auto ? "autoRef" : "projectRef", resp && resp.branches);
            show(true, `${I18N.i("project reachable")} (${node})`);
        }, (e, reason) => {
            if (!this.alive) {
                return;
            }
            button.prop("disabled", false);
            show(false, `${I18N.i("project unreachable")}: ${reason || I18N.i("request failed")}`);
        });
    }

    submitCreate() {
        if (this.isFormBusy("#create-modal")) {
            return;
        }
        const modal = this.formModal("#create-modal");
        const name = String(modal.find("[name=name]").val() || "").trim();
        const node = String(modal.find("[name=node]").val() || "");
        const template = String(modal.find("[name=template]").val() || "");
        const projectURL = Utils.repositoryURL(modal.find("[name=projectUrl]").val());
        if (name === "" || template === "") {
            this.showCreateStep(0);
            this.showCreateError(I18N.i(name === "" ? "environment name required" : "template required"));
            return;
        }
        if (!this.validateCreateMembers(name)) {
            this.showCreateStep(0);
            return;
        }
        if (projectURL === "") {
            this.showCreateStep(1);
            this.showCreateError(I18N.i("project url required"));
            return;
        }
        const form = modal.find("form");
        if (form.length > 0 && typeof form[0].checkValidity === "function" &&
            !form[0].checkValidity()) {
            form[0].reportValidity();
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
        const autoURL = Utils.repositoryURL(modal.find("[name=autoUrl]").val());
        if (autoURL !== "") {
            project.auto = {url: autoURL};
            const autoRef = String(modal.find("[name=autoRef]").val() || "").trim();
            if (autoRef !== "") project.auto.ref = autoRef;
            const autoPath = String(modal.find("[name=autoPath]").val() || "").trim();
            if (autoPath !== "") project.auto.path = autoPath;
            const autoDir = String(modal.find("[name=autoDir]").val() || "").trim();
            if (autoDir !== "") project.auto.dir = autoDir;
            const autoSecret = String(modal.find("[name=autoSecretRef]").val() || "").trim();
            if (autoSecret !== "") {
                project.auto.auth = {type: "ssh_deploy_key", secretRef: autoSecret};
            }
        }
        const sshKeys = String(modal.find("[name=sshKeys]").val() || "")
            .split(/\r?\n/)
            .map((key) => key.trim())
            .filter(Boolean);
        const cloneMode = String(modal.find("[name=clone]").val() || "linked");
        const body = {
            name: name,
            template: template,
            clone: cloneMode,
            project: project,
        };
        const extraMembers = this.readCreateMembers();
        if (extraMembers.length > 0) {
            body.members = [{name: name, template: template, clone: cloneMode}, ...extraMembers];
        }
        if (node !== "") {
            body.node = node;
        }
        if (sshKeys.length > 0) {
            body.sshKeys = sshKeys;
        }
        if (this.cloneResources) {
            body.resources = {...this.cloneResources};
        }
        const networks = this.readCreateNetworks();
        if (networks.length > 0) {
            body.networks = networks;
        }
        const errorBox = modal.find("[data-environment-error]");
        errorBox.addClass("d-none").text("");
        const queuedKey = this.createFromClone ? "environment clone queued" : "environment create queued";
        this.setFormBusy("#create-modal", true);
        this.api.createEnvironment(body, (resp) => {
            if (!this.alive) {
                return;
            }
            this.setFormBusy("#create-modal", false);
            this.clearCloneDraft();
            this.closeForm("#create-modal");
            resp = resp || {};
            const taskID = resp.taskId ? String(resp.taskId) : "";
            Alert.success(this.api.tasks,
                I18N.i(queuedKey).replace("{task}", taskID || "—"));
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
        this.bindCloneModal();
        this.refresh();
    }

    // The detail route has no create wizard; hand the source definition to the
    // Environments route so the copy opens in the same editable wizard.
    openClone(item) {
        if (!item || !item.writable || !item.managed) {
            return;
        }
        if (this.canCreate && item.template && item.template !== "—") {
            pendingEnvironmentClone = item;
            window.location.hash = "#/environments";
            return;
        }
        super.openClone(item);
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
                                <span class="page-head-line">
                                    <span class="page-head-title" id="env-title">{{name}}</span>
                                    <span class="page-head-node" id="env-node" title="{{'node' | i}} {{node}}">
                                        <i class="bi bi-hdd-rack" aria-hidden="true"></i>{{node}}
                                    </span>
                                </span>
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
        ${this.writer ? this.cloneModalHTML() : ""}
        </div>`, {name: this.name, node: ""});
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
        this.node = String(view.node || "");
        this.title(`${name} · ${this.node}`.replace(/ · $/, ""));
        $(this.id("#env-title")).text(name);
        $(this.id("#env-node")).empty()
            .attr("title", `${I18N.i("node")} ${this.node}`)
            .append($("<i>", {"class": "bi bi-hdd-rack", "aria-hidden": "true"}), document.createTextNode(this.node));
        $(this.id("#env-subtitle")).text(view.owner);
        $(this.id("#env-state")).attr("class", `res-state ${view.stateClass}`)
            .attr("data-state", view.state).text(view.stateLabel);
        $(this.id("#env-body")).html(this.compile(this.detailTemplate, view));
        this.bindMemberLogs($(this.id("#env-body")), name);
        this.bindActions();
        this.loadTask(view.taskID, $(this.id("#env-task-state")));
    }

    get detailTemplate() {
        return `
        <div class="row card-body-hdl">
            ${this.view?.writable ? `<div id="env-actions" class="col-auto mr-auto">
                {{if managed}}
                <button data-action="clone" type="button" class="btn btn-outline-info btn-sm">
                    <i class="bi bi-files" aria-hidden="true"></i>{{'clone environment' | i}}
                </button>
                {{/if}}
                <button data-action="delete" type="button" class="btn btn-outline-danger btn-sm">
                    <i class="bi bi-trash" aria-hidden="true"></i>{{'delete' | i}}
                </button>
            </div>` : ""}
        </div>
        <div id="env-error" class="alert alert-danger d-none" role="alert"></div>
        <div class="res-overview">
            <div class="res-head">
                <span class="res-name">{{name}}</span>
                <span class="res-state {{stateClass}}" data-state="{{state}}">{{stateLabel}}</span>
            </div>
            <div class="res-metrics{{if !managed}} res-metrics-4{{/if}}">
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
                {{if !managed}}
                <div class="res-metric">
                    <span class="res-metric-label">{{'instance' | i}}</span>
                    <span class="res-metric-value">
                        {{each instances inst idx}}
                        {{if idx > 0}}, {{/if}}
                        {{if inst.href}}<a href="{{inst.href}}" title="{{inst.title}}">{{inst.text}}</a>{{else}}{{inst.text}}{{/if}}
                        {{if inst.log}}
                        <button type="button" class="btn btn-link btn-sm p-0 ml-1"
                                data-member-log="{{inst.member}}" title="{{'view bootstrap log' | i}}"
                                aria-label="{{'view bootstrap log' | i}}">
                            <i class="bi bi-file-text" aria-hidden="true"></i>
                        </button>
                        {{/if}}
                        {{/each}}
                    </span>
                    <span class="res-metric-sub">{{createdText}}</span>
                </div>
                {{/if}}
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
                {{if postCreate}}
                <div class="res-fact res-fact-wide">
                    <dt>{{'post create command' | i}}</dt>
                    <dd><pre class="res-code small mb-0">{{postCreate}}</pre></dd>
                </div>
                {{/if}}
            </dl>
            {{if autoURL}}
            <h3 class="h6 text-uppercase text-muted mt-4 mb-2">{{'automation repository' | i}}</h3>
            <dl class="res-facts">
                <div class="res-fact"><dt>{{'automation repo url' | i}}</dt><dd>{{autoURL}}</dd></div>
                <div class="res-fact"><dt>{{'automation git ref' | i}}</dt><dd>{{autoRef !== '' ? autoRef : '—'}}</dd></div>
                <div class="res-fact"><dt>{{'automation guest path' | i}}</dt><dd>{{autoPath !== '' ? autoPath : '—'}}</dd></div>
                <div class="res-fact"><dt>{{'automation scripts dir' | i}}</dt><dd>{{autoDir !== '' ? autoDir : '—'}}</dd></div>
                <div class="res-fact"><dt>{{'automation deploy key' | i}}</dt><dd>{{autoSecretRef !== '' ? autoSecretRef : '—'}}</dd></div>
            </dl>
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
        const action = String(button.attr("data-action") || "");
        if (action === "clone") {
            this.openClone(this.view);
            return;
        }
        if (action !== "delete") {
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
