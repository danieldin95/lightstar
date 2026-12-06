import {AutomationPage} from "./page.js";
import {I18N} from "../../lib/i18n.js";
import {TaskApi} from "../../api/automationapi.js";

const STATE_CLASS = {
    pending: "secondary",
    running: "info",
    done: "success",
    failed: "danger",
};

export class TasksPage extends AutomationPage {
    constructor(props) {
        super(props);
        this.columns = 7;
        this.api = new TaskApi();
        this.items = [];
        this.render();
        this.loading();
    }

    template() {
        return this.layout({
            icon: "bi-list-task",
            title: I18N.i("background tasks"),
            description: I18N.i("task description"),
            createLabel: "",
            head: `
                <th>${I18N.i("id")}</th>
                <th>${I18N.i("operation")}</th>
                <th>${I18N.i("user")}</th>
                <th>${I18N.i("state")}</th>
                <th>${I18N.i("progress")}</th>
                <th>${I18N.i("created")}</th>
                <th>${I18N.i("finished")}</th>`,
            table: {columns: this.columns},
        });
    }

    loading() {
        this.q("#refresh").on("click", () => this.refresh());
        this.refresh();
    }

    refresh() {
        this.renderRows(this.loadingRow(this.columns));
        this.api.list((resp) => {
            this.items = (resp && resp.items) || [];
            this.renderTable();
        }, (e, reason) => {
            this.renderRows(this.emptyRow(this.columns, I18N.i("load tasks failed")));
            this.fail(e, reason);
        });
    }

    renderTable() {
        if (this.items.length === 0) {
            this.renderRows(this.emptyRow(this.columns, I18N.i("no tasks")));
            return;
        }
        let html = "";
        for (const item of this.items) {
            const state = STATE_CLASS[item.state] || "secondary";
            const progress = Number.isFinite(item.progress) ? Math.max(0, Math.min(100, item.progress)) : 0;
            html += `
            <tr>
                <td><code>${item.id}</code></td>
                <td>${item.op || "-"}</td>
                <td>${item.user || "-"}</td>
                <td><span class="badge badge-${state}">${item.state || "-"}</span></td>
                <td>
                    <div class="progress" style="min-width:80px;">
                        <div class="progress-bar bg-${state}" role="progressbar"
                             style="width:${progress}%" aria-valuenow="${progress}"
                             aria-valuemin="0" aria-valuemax="100">${progress}%</div>
                    </div>
                    ${item.error ? `<small class="text-danger">${item.error}</small>` : ""}
                </td>
                <td>${(item.createdAt || "").replace("T", " ").replace(/\+\d\d:\d\d$/, "")}</td>
                <td>${(item.finishedAt || "-").replace("T", " ").replace(/\+\d\d:\d\d$/, "")}</td>
            </tr>`;
        }
        this.renderRows(html);
    }
}
