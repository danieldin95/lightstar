import {AutomationPage} from "./page.js";
import {I18N} from "../../lib/i18n.js";
import {hideModal} from "../../lib/modal.js";
import {TaskApi} from "../../api/automationapi.js";
import {Location} from "../../lib/location.js";
import {formatTime} from "../../lib/time.js";

const STATE_CLASS = {pending: "secondary", running: "info", done: "success", failed: "danger"};
const REFRESH_MS = 5000;

function escapeHtml(value) {
    return String(value == null ? "" : value).replace(/[&<>"']/g, (c) => ({
        "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;",
    }[c]));
}

function progressOf(item) {
    return Number.isFinite(item.progress) ? Math.max(0, Math.min(100, item.progress)) : 0;
}

function stateBadge(state) {
    const label = Object.hasOwn(STATE_CLASS, state) ? I18N.i("task state " + state) : (state || "-");
    return `<span class="badge badge-${STATE_CLASS[state] || "secondary"}">${escapeHtml(label)}</span>`;
}

function taskTime(value) {
    if (!value) {
        return "-";
    }
    return `<time title="${escapeHtml(value)}">${escapeHtml(formatTime(value))}</time>`;
}

function stageLabel(stage) {
    if (stage === "created") {
        return I18N.i("task stage created");
    }
    return ["preflight", "creating", "saving", "done"].includes(stage) ? I18N.i("environment stage " + stage) : (stage || "");
}

export class TasksPage extends AutomationPage {
    constructor(props) {
        super(props);
        this.columns = 9;
        this.api = new TaskApi();
        this.items = [];
        this.loaded = false;
        this.pending = false;
        this.autoRefresh = true;
        this.timer = 0;
        this.detailId = "";
        this.detailRequest = 0;
        this.render();
        this.view.addClass("tasks-page");
        this.loading();
    }

    tableActions() {
        // Deleting a task may also destroy the guests it created and retrying
        // mutates them, so it needs the same instance write scope as creating.
        if (!this.can("instance:rw")) {
            return [];
        }
        return [{
            ...this.removalAction({success: "task deleted", key: "id"}),
            enabled: (items) => items.every((item) => ["done", "failed"].includes(item.state)),
        }];
    }

    taskGuests(items) {
        const guests = [];
        for (const item of items) {
            for (const name of item.items || []) {
                const guest = String(name || "").trim();
                if (guest && !guests.includes(guest)) {
                    guests.push(guest);
                }
            }
        }
        return guests;
    }

    confirmRemoval(items, action, onConfirm) {
        super.confirmRemoval(items.map((item) => ({...item, name: item.id})), action, onConfirm);
        const body = this.q("#confirmActionModal .modal-body");
        body.find("[data-task-delete-hint], [data-task-delete-instances]").remove();
        this.deleteWithInstances = false;
        const guests = this.taskGuests(items);
        if (!guests.length) {
            $("<p>", {"data-task-delete-hint": "", class: "text-muted small mb-0"})
                .text(I18N.i("task delete hint")).appendTo(body);
            return;
        }
        const cleanup = $("<div>", {"data-task-delete-instances": "", class: "mt-3"});
        $("<label>", {class: "d-flex align-items-start small mb-1"}).append(
            $("<input>", {type: "checkbox", class: "mt-1 mr-2"})
                .on("change", (event) => { this.deleteWithInstances = event.currentTarget.checked; }),
            $("<span>").text(I18N.i("task delete instances label")),
        ).appendTo(cleanup);
        $("<p>", {class: "small text-muted mb-1"}).text(I18N.i("task delete keep hint")).appendTo(cleanup);
        $("<p>", {class: "small text-danger mb-0"})
            .text(I18N.i("task delete instances hint", guests.join(", "))).appendTo(cleanup);
        cleanup.appendTo(body);
    }

    // Task records own the guests they created, so deletion needs its own
    // cleanup flag instead of the generic record-only loop.
    async removeSelected(items, options) {
        const withInstances = Boolean(this.deleteWithInstances);
        this.removing = true;
        this.updateTableActions();
        let removed = 0;
        try {
            for (const item of items) {
                const result = await new Promise((resolve) => {
                    this.api.remove(item.id, withInstances, () => resolve(null),
                        (error, reason) => resolve({error, reason}));
                });
                if (!result) {
                    removed++;
                } else {
                    this.fail(result.error, `${item.id}: ${result.reason}`);
                }
            }
        } finally {
            this.removing = false;
            if (this.view[0].isConnected) {
                this.updateTableActions();
                if (removed) {
                    this.done(items.length === 1 ? I18N.i(options.success) : `${I18N.i(options.success)} (${removed}/${items.length})`);
                    this.refresh();
                }
            }
        }
    }

    template() {
        const states = Object.keys(STATE_CLASS).map((state) =>
            `<option value="${state}">${I18N.i("task state " + state)}</option>`).join("");
        return this.layout({
            icon: "bi-list-task",
            title: I18N.i("background tasks"),
            description: I18N.i("task description"),
            extraButtons: `
                <div class="task-filters">
                    <input type="search" class="form-control form-control-sm" data-task-search
                           placeholder="${I18N.i("task search hint")}" aria-label="${I18N.i("task search hint")}">
                    <select class="form-control form-control-sm" data-task-state aria-label="${I18N.i("state")}">
                        <option value="">${I18N.i("task all states")}</option>${states}
                    </select>
                    <label class="mb-0 small text-nowrap">
                        <input type="checkbox" data-task-auto checked> ${I18N.i("task auto refresh")}
                    </label>
                </div>
                <div class="task-toolbar-notes">
                    <div class="task-summary-line">
                        <div class="task-summary small" data-task-summary aria-live="polite"></div>
                        ${this.refreshButton()}
                    </div>
                    <div class="text-muted small mt-1">${I18N.i("task delete availability")}</div>
                    <div class="text-warning small mt-2 d-none" data-task-list-error role="alert"></div>
                </div>`,
            toolbarRefresh: false,
            head: `
                <th>${I18N.i("task id")}</th>
                <th>${I18N.i("operation")}</th>
                <th>${I18N.i("user")}</th>
                <th>${I18N.i("state")}</th>
                <th>${I18N.i("progress")}</th>
                <th>${I18N.i("task results")}</th>
                <th>${I18N.i("created")}</th>
                <th>${I18N.i("finished")}</th>`,
            table: {columns: this.columns},
            modals: `
                <div id="taskDetailModal" class="modal fade" tabindex="-1" role="dialog"
                     aria-labelledby="taskDetailTitle" aria-hidden="true">
                    <div class="modal-dialog modal-dialog-centered modal-lg" role="document">
                        <div class="modal-content">
                            <div class="modal-header">
                                <h5 class="modal-title" id="taskDetailTitle">${I18N.i("task details")}</h5>
                            </div>
                            <div class="modal-body">
                                <div class="alert alert-warning d-none" data-task-detail-error role="alert"></div>
                                <div data-task-detail></div>
                            </div>
                            <div class="modal-footer">
                                <button type="button" class="btn btn-outline-info btn-sm" data-task-retry>
                                    <i class="bi bi-arrow-clockwise" aria-hidden="true"></i>${I18N.i("refresh")}
                                </button>
                                <button type="button" class="btn btn-outline-dark btn-sm" data-task-close>
                                    <i class="bi bi-x-lg" aria-hidden="true"></i>${I18N.i("close")}
                                </button>
                            </div>
                        </div>
                    </div>
                </div>`,
        });
    }

    destroy() {
        if (this.timer) {
            window.clearTimeout(this.timer);
            this.timer = 0;
        }
    }

    loading() {
        this.q("#refresh").on("click", () => this.refresh());
        this.q("[data-task-search]").on("input", () => this.renderTable());
        this.q("[data-task-state]").on("change", () => this.renderTable());
        this.q("[data-task-auto]").on("change", (e) => {
            this.autoRefresh = e.currentTarget.checked;
            if (this.autoRefresh) {
                this.refresh();
            } else {
                window.clearTimeout(this.timer);
            }
        });
        this.q("[data-table]").on("click", "[data-task-id]", (e) => {
            this.openDetail(e.currentTarget.dataset.taskId);
        });
        this.q("[data-task-retry]").on("click", () => this.refreshDetail());
        const modal = this.q("#taskDetailModal");
        this.q("[data-task-close]").on("click", () => hideModal(modal));
        modal.on("hide.bs.modal.tasks", () => {
            this.detailId = "";
            this.detailRequest++;
            if (modal[0].contains(document.activeElement)) {
                document.activeElement.blur();
            }
        });
        this.refresh();
        const id = new URLSearchParams(Location.query()).get("task");
        if (id) this.openDetail(id);
    }

    scheduleRefresh() {
        window.clearTimeout(this.timer);
        if (!this.autoRefresh || !this.view[0].isConnected) {
            return;
        }
        this.timer = window.setTimeout(() => {
            if (!this.view[0].isConnected) {
                return;
            }
            if (document.hidden) {
                this.scheduleRefresh();
            } else {
                this.refresh();
            }
        }, REFRESH_MS);
    }

    refresh() {
        if (!this.view[0].isConnected) {
            return;
        }
        if (this.pending) {
            this.refreshQueued = true;
            return;
        }
        window.clearTimeout(this.timer);
        this.pending = true;
        this.q("#refresh").prop("disabled", true);
        const finish = () => {
            this.pending = false;
            this.q("#refresh").prop("disabled", false);
            if (this.refreshQueued) {
                this.refreshQueued = false;
                this.refresh();
            } else {
                this.scheduleRefresh();
            }
        };
        this.api.list((resp) => {
            if (this.view[0].isConnected) {
                this.items = Array.isArray(resp?.items) ? resp.items : [];
                this.loaded = true;
                this.q("[data-task-list-error]").addClass("d-none").text("");
                this.renderTable();
            }
            finish();
        }, (e, reason) => {
            if (this.view[0].isConnected) {
                this.q("[data-task-list-error]").removeClass("d-none")
                    .text(`${I18N.i("load tasks failed")}: ${reason || I18N.i("task request failed")}`);
                if (!this.loaded) {
                    this.renderRows(this.emptyRow(this.columns, I18N.i("load tasks failed")));
                }
            }
            finish();
        });
        this.refreshDetail();
    }

    renderTable() {
        if (!this.loaded) {
            return;
        }
        const state = this.q("[data-task-state]").val();
        const query = String(this.q("[data-task-search]").val() || "").trim().toLowerCase();
        const items = this.items.filter((item) => (!state || item.state === state) &&
            [item.id, item.op, item.target, item.user, item.error, item.errorCode, ...(item.items || [])]
                .some((value) => String(value || "").toLowerCase().includes(query)));
        const summary = Object.keys(STATE_CLASS).map((key) =>
            `${stateBadge(key)} <span>${this.items.filter((item) => item.state === key).length}</span>`).join(" ");
        this.q("[data-task-summary]").html(`<span>${I18N.i("task matching count", items.length)} / ${this.items.length}</span> ${summary}`);
        if (items.length === 0) {
            this.renderRows(this.emptyRow(this.columns, I18N.i(this.items.length ? "task no matches" : "no tasks")));
            return;
        }
        const selected = new Set(this.selectedItems.map((item) => item.id));
        this.renderRows(items.map((item) => `
            <tr data-detail="${this.items.indexOf(item)}">
                <td><input type="checkbox" data-select-row data="${this.items.indexOf(item)}"
                           aria-label="${escapeHtml(I18N.i("select row") + " " + item.id)}"
                           ${["done", "failed"].includes(item.state) ? "" : "disabled"}></td>
                <td><button type="button" class="btn btn-link btn-sm p-0 text-left" data-task-id="${escapeHtml(item.id)}">
                    <code>${escapeHtml(item.id)}</code>
                </button></td>
                <td>${escapeHtml(item.op || "-")}${item.target ? `<div class="small text-muted">${escapeHtml(item.target)}</div>` : ""}</td>
                <td>${escapeHtml(item.user || "-")}</td>
                <td>${stateBadge(item.state)}</td>
                <td>${this.progress(item)}${item.error ? `<small class="text-danger task-error">${escapeHtml(item.error)}</small>` : ""}</td>
                <td>${(item.items || []).length}</td>
                <td>${taskTime(item.createdAt)}</td>
                <td>${taskTime(item.finishedAt)}</td>
            </tr>`).join(""));
        // Keep selection stable while polling and while filters reorder rows.
        this.q("[data-select-row]:enabled").each((_, input) => {
            input.checked = selected.has(this.items[Number($(input).attr("data"))]?.id);
        }).first().trigger("change");
    }

    progress(item) {
        const value = progressOf(item);
        const tone = STATE_CLASS[item.state] || "secondary";
        return `<div class="task-progress">
            <div class="progress flex-grow-1">
                <div class="progress-bar bg-${tone}${item.state === "running" ? " progress-bar-striped progress-bar-animated" : ""}"
                     role="progressbar" style="width:${value}%" aria-label="${I18N.i("progress")}" aria-valuenow="${value}"
                     aria-valuemin="0" aria-valuemax="100"></div>
            </div><span class="small text-nowrap">${value}%</span>
        </div>${item.stage ? `<small class="text-muted">${escapeHtml(stageLabel(item.stage))}</small>` : ""}`;
    }

    openDetail(itemOrId) {
        const id = typeof itemOrId === "string" ? itemOrId : itemOrId && itemOrId.id;
        if (!id) {
            return;
        }
        this.detailId = id;
        this.detailPending = false;
        this.detailLoaded = false;
        this.q("[data-task-detail]").html(`<p class="text-muted">${I18N.i("loading")}...</p>`);
        this.q("[data-task-detail-error]").addClass("d-none").text("");
        this.q("#taskDetailModal").modal("show");
        this.refreshDetail();
    }

    refreshDetail() {
        if (!this.detailId || this.detailPending || !this.view[0].isConnected) {
            return;
        }
        const id = this.detailId;
        const request = ++this.detailRequest;
        this.detailPending = true;
        this.q("[data-task-retry]").prop("disabled", true);
        const current = () => this.view[0].isConnected && this.detailId === id && this.detailRequest === request;
        const finish = () => {
            this.detailPending = false;
            this.q("[data-task-retry]").prop("disabled", false);
        };
        this.api.get(id, (item) => {
            if (!current()) {
                return;
            }
            this.q("[data-task-detail-error]").addClass("d-none").text("");
            this.renderDetail(item);
            this.detailLoaded = true;
            finish();
        }, (e, reason) => {
            if (!current()) {
                return;
            }
            this.q("[data-task-detail-error]").removeClass("d-none")
                .text(`${I18N.i("task detail failed")}: ${reason || I18N.i("task request failed")}`);
            if (!this.detailLoaded) {
                this.q("[data-task-detail]").empty();
            }
            finish();
        });
    }

    renderDetail(item) {
        const fields = [
            ["task id", escapeHtml(item.id)], ["operation", escapeHtml(item.op || "-")],
            ["user", escapeHtml(item.user || "-")], ["state", stateBadge(item.state)],
            ["created", taskTime(item.createdAt)], ["task started", taskTime(item.startedAt)],
            ["finished", taskTime(item.finishedAt)],
        ];
        if (item.target) fields.push(["task target", escapeHtml(item.target)]);
        if (item.stage) fields.push(["task stage", escapeHtml(stageLabel(item.stage))]);
        const results = Array.isArray(item.items) ? item.items : [];
        const links = results.map((name) => `<li>
            <a href="${escapeHtml(this.url("#/guest/" + encodeURIComponent(name)))}">${escapeHtml(name)}</a>
        </li>`).join("");
        this.q("[data-task-detail]").html(`
            <dl class="row mb-2 task-fields">${fields.map(([label, value]) => `
                <dt class="col-sm-3">${I18N.i(label)}</dt><dd class="col-sm-9">${value}</dd>`).join("")}
            </dl>
            <div class="mb-3">${this.progress(item)}</div>
            ${item.error ? `<div class="alert alert-danger task-error"><strong>${I18N.i("task failure reason")}</strong><div>${escapeHtml(item.error)}</div>${item.errorCode ? `<code>${escapeHtml(item.errorCode)}</code>` : ""}</div>` : ""}
            <h6>${I18N.i("task results")} (${results.length})</h6>
            ${links ? `<ul class="mb-0 task-results">${links}</ul>` : `<p class="text-muted mb-0">${I18N.i("task no results")}</p>`}`);
        this.q("[data-task-detail] a").on("click", () => hideModal(this.q("#taskDetailModal")));
    }
}
