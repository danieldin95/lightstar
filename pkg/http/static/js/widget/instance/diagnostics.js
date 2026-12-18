import {Widget} from "../widget.js";
import {I18N} from "../../lib/i18n.js";
import {Toast} from "../../lib/toast.js";
import {hideModal} from "../../lib/modal.js";
import {BundleApi, EnvironmentFactsApi, GuestFactsApi} from "../../api/automationapi.js";
import {formatTime} from "../../lib/time.js";
import {ansiToHtml} from "../../lib/ansilog.js";
import {markdownToHtml} from "../../lib/markdown.js";

const LOG_DOWNLOAD_BYTES = 4 * 1024 * 1024;
// The logs tab follows a running bootstrap/project; reload the log index and
// the selected transcript while that tab is open.
const LOG_REFRESH_MS = 10000;

// Bootstrap failure classes that the "Rerun bootstrap" action can fix.
const bootstrapFailures = ["bootstrap_post_create_failed", "bootstrap_clone_failed",
    "bootstrap_timeout"];

function prettyBytes(bytes) {
    let value = Number(bytes);
    if (!Number.isFinite(value) || value < 0) {
        value = 0;
    }
    const units = ["B", "KiB", "MiB", "GiB", "TiB"];
    let unit = 0;
    while (value >= 1024 && unit < units.length - 1) {
        value /= 1024;
        unit += 1;
    }
    const digits = unit === 0 || value >= 100 ? 0 : 1;
    return `${value.toFixed(digits)} ${units[unit]}`;
}

function timestamp(value) {
    return formatTime(value) || "-";
}

function shortID(id) {
    const text = String(id || "");
    return text.length > 14 ? text.slice(0, 14) + "…" : text;
}

// DiagnosticsWid is the Dashboard view of the environment facts: verdict, log
// index and transcripts, persistent/live drift and evidence bundles. It works
// for one guest and for a project environment (which owns a guest).
export class DiagnosticsWid extends Widget {
    constructor(props) {
        super(props);
        this.uuid = props.uuid || "";
        this.name = props.name || this.uuid;
        this.environment = props.environment || "";
        // Optional factories let a host (PolarStar) route the node-local facts
        // and bundles through its node proxy instead of the local /api/v1.
        this.factsFactory = typeof props.factsFactory === "function" ? props.factsFactory : null;
        this.bundleFactory = typeof props.bundleFactory === "function" ? props.bundleFactory : null;
        // Optional SSH access pane; hosts pass a factory that returns an
        // SshInfoWid-compatible widget ({refresh(), destroy()}).
        this.sshFactory = typeof props.sshFactory === "function" ? props.sshFactory : null;
        this.sshWidget = null;
        this.sshKey = "";
        this.active = false;
        this.tab = "verdict";
        this.logs = [];
        this.logIndexSignature = "";
        this.bundles = [];
        this.selectedLog = "";
        this.selectedLogText = "";
        this.bundleDetail = null;
        this.deleteTimer = 0;
        this.logRefreshTimer = 0;
        this.rerunning = false;
        this.rerunSeen = false;
        this.logScrollPending = false;
        this.render();
        this.bind();
    }

    facts() {
        if (this.factsFactory) {
            return this.factsFactory();
        }
        return this.environment ? new EnvironmentFactsApi() : new GuestFactsApi();
    }

    // Logs are always guest-scoped: an environment page resolves the guest
    // UUID first, then reads its transcripts from the same node-local API.
    guestFacts() {
        if (this.factsFactory && !this.environment) {
            return this.factsFactory();
        }
        return new GuestFactsApi();
    }

    bundleApi() {
        return this.bundleFactory ? this.bundleFactory() : new BundleApi();
    }

    // setTarget lets one dialog follow the selected environment row. Guest
    // pages keep the constructor target for their whole lifetime.
    setTarget(target) {
        const next = target || {};
        this.uuid = next.uuid || "";
        this.name = next.name || this.uuid;
        this.environment = next.environment || "";
        this.reset();
    }

    esc(value) {
        // Escape text and attribute contexts; text().html() handles <, > and &,
        // the quote replacement keeps values safe inside HTML attributes.
        return $("<div>").text(value == null ? "" : String(value)).html()
            .replace(/"/g, "&quot;").replace(/'/g, "&#39;");
    }

    template() {
        return `
        <div class="modal-dialog modal-dialog-centered modal-lg diag-dialog" role="document">
        <div class="modal-content diagnostics-modal">
            <div class="modal-header">
                <h5 class="modal-title" data-diag-title></h5>
                <button type="button" class="close" data-diag-close aria-label="${I18N.i("close")}">
                    <span aria-hidden="true">&times;</span>
                </button>
            </div>
            <div class="modal-body">
                <div class="diag-tabs" role="tablist">
                    <button type="button" class="diag-tab active" data-diag-tab="verdict" role="tab">${I18N.i("verdict")}</button>
                    <button type="button" class="diag-tab" data-diag-tab="logs" role="tab">${I18N.i("logs")}</button>
                    <button type="button" class="diag-tab" data-diag-tab="drift" role="tab">${I18N.i("drift")}</button>
                    <button type="button" class="diag-tab" data-diag-tab="bundles" role="tab">${I18N.i("evidence bundles")}</button>
                    ${this.sshFactory ? `<button type="button" class="diag-tab" data-diag-tab="ssh" role="tab">${I18N.i("ssh access")}</button>` : ""}
                </div>
                <div data-pane="verdict" role="tabpanel">
                    <div class="diag-loading">${I18N.i("loading")}…</div>
                </div>
                <div data-pane="logs" class="d-none" role="tabpanel">
                    <div class="diag-loading">${I18N.i("loading")}…</div>
                </div>
                <div data-pane="drift" class="d-none" role="tabpanel">
                    <div class="diag-loading">${I18N.i("loading")}…</div>
                </div>
                <div data-pane="bundles" class="d-none" role="tabpanel">
                    <div class="diag-loading">${I18N.i("loading")}…</div>
                </div>
                ${this.sshFactory ? `<div data-pane="ssh" class="d-none" role="tabpanel">
                    <div class="diag-loading">${I18N.i("loading")}…</div>
                </div>` : ""}
            </div>
            <div class="modal-footer">
                <span class="small text-muted mr-auto" data-diag-status aria-live="polite"></span>
                <button type="button" class="btn btn-outline-info btn-sm" data-diag-refresh>
                    <i class="bi bi-arrow-clockwise" aria-hidden="true"></i>${I18N.i("refresh")}
                </button>
                <button type="button" class="btn btn-outline-dark btn-sm" data-diag-close>
                    <i class="bi bi-x-lg" aria-hidden="true"></i>${I18N.i("close")}
                </button>
            </div>
        </div>
        </div>`;
    }

    render() {
        const modal = $(this.id);
        modal.html(this.template());
        this.view = modal;
    }

    bind() {
        const modal = $(this.id);
        // The modal element is also this.view, so the delegated click handlers
        // use a different namespace or they would remove the show/hidden
        // handlers bound right below.
        this.view.off(".diagview")
            .on("click.diagview", "[data-diag-close]", () => hideModal(modal))
            .on("click.diagview", "[data-diag-tab]", (e) => this.showTab($(e.currentTarget).attr("data-diag-tab")))
            .on("click.diagview", "[data-diag-refresh]", () => this.loadAll(true))
            .on("click.diagview", "[data-log-view]", (e) => this.viewLog($(e.currentTarget).attr("data-log-view")))
            .on("click.diagview", "[data-bundle-open]", (e) => this.openBundle($(e.currentTarget).attr("data-bundle-open")))
            .on("click.diagview", "[data-bundle-capture]", () => this.capture())
            .on("click.diagview", "[data-bundle-delete]", (e) => this.armDelete($(e.currentTarget)))
            .on("click.diagview", "[data-bootstrap-rerun]", (e) => this.rerunBootstrap($(e.currentTarget)));
        modal.off(".diagnostics")
            .on("show.bs.modal.diagnostics", () => this.open())
            .on("hidden.bs.modal.diagnostics", () => this.close());
    }

    open() {
        this.active = true;
        this.rerunning = false;
        this.rerunSeen = false;
        this.view.find("[data-diag-title]").text(`${I18N.i("diagnostics")} · ${this.name}`);
        this.reset();
        this.loadAll();
        this.startLogRefresh();
    }

    startLogRefresh() {
        this.stopLogRefresh();
        this.logRefreshTimer = window.setInterval(() => {
            if (!this.active || this.tab !== "logs") {
                return;
            }
            this.loadLogs(true);
        }, LOG_REFRESH_MS);
    }

    stopLogRefresh() {
        if (this.logRefreshTimer) {
            window.clearInterval(this.logRefreshTimer);
            this.logRefreshTimer = 0;
        }
    }

    close() {
        this.active = false;
        this.stopLogRefresh();
        this.stopDeleteTimer();
    }

    destroySSH() {
        if (this.sshWidget && typeof this.sshWidget.destroy === "function") {
            this.sshWidget.destroy();
        }
        this.sshWidget = null;
        this.sshKey = "";
    }

    reset() {
        this.destroySSH();
        this.logs = [];
        this.logIndexSignature = "";
        this.bundles = [];
        this.selectedLog = "";
        this.selectedLogText = "";
        this.bundleDetail = null;
        this.rerunSeen = false;
        this.logScrollPending = false;
        this.stopDeleteTimer();
        this.view.find("[data-diag-title]").text(`${I18N.i("diagnostics")} · ${this.name}`);
        this.pane("verdict").html(`<div class="diag-loading">${I18N.i("loading")}…</div>`);
        this.pane("logs").html(`<div class="diag-loading">${I18N.i("loading")}…</div>`);
        this.pane("drift").html(`<div class="diag-loading">${I18N.i("loading")}…</div>`);
        this.pane("bundles").html(`<div class="diag-loading">${I18N.i("loading")}…</div>`);
        if (this.sshFactory) {
            this.pane("ssh").html(`<div class="diag-loading">${I18N.i("loading")}…</div>`);
        }
        this.status("");
        this.showTab("verdict");
    }

    pane(name) {
        return this.view.find(`[data-pane="${name}"]`);
    }

    showTab(name) {
        this.tab = name || "verdict";
        this.view.find("[data-diag-tab]").removeClass("active")
            .filter(`[data-diag-tab="${this.tab}"]`).addClass("active");
        this.view.find("[data-pane]").addClass("d-none")
            .filter(`[data-pane="${this.tab}"]`).removeClass("d-none");
        if (this.tab === "logs" && this.logScrollPending) {
            this.scrollLog();
        }
        if (this.tab === "ssh") {
            this.ensureSSH(true);
        }
    }

    ensureSSH(refresh) {
        if (!this.sshFactory) {
            return;
        }
        const key = `${this.environment}\u0000${this.uuid}`;
        if (!this.sshWidget || this.sshKey !== key) {
            this.destroySSH();
            this.sshKey = key;
            const selector = `${this.id} [data-pane="ssh"]`;
            this.sshWidget = this.sshFactory(selector, {
                uuid: this.uuid, name: this.name, environment: this.environment,
            });
            refresh = true;
        }
        if (refresh && this.sshWidget && typeof this.sshWidget.refresh === "function") {
            this.sshWidget.refresh();
        }
    }

    status(text) {
        this.view.find("[data-diag-status]").text(text || "");
    }

    loadAll(silent) {
        if (!this.active) {
            return;
        }
        this.loadVerdict();
        this.loadLogs(silent);
        this.loadDrift();
        this.loadBundles();
        if (this.tab === "ssh") {
            this.ensureSSH(true);
        }
    }

    // ------------------------------------------------------------- verdict ---

    loadVerdict() {
        const facts = this.facts();
        const done = (report) => {
            if (!this.active) {
                return;
            }
            this.pane("verdict").html(this.renderVerdict(report || {}));
        };
        const fail = (e, reason) => {
            if (!this.active) {
                return;
            }
            this.pane("verdict").html(this.errorBlock(I18N.i("load diagnostics failed"), reason));
            this.fail(e, reason);
        };
        if (this.environment) {
            facts.diagnostics(this.environment, done, fail);
        } else {
            facts.diagnostics(this.uuid, done, fail);
        }
    }

    verdictTone(report) {
        if (!report || !report.errorClass || report.errorClass === "none") {
            return "success";
        }
        if (report.pending) {
            return "warning";
        }
        return report.envSide ? "danger" : "secondary";
    }

    verdictLabel(report) {
        if (!report || report.errorClass === "none" || !report.errorClass) {
            return I18N.i("no environment fault");
        }
        if (report.pending) {
            return I18N.i("waiting for readiness");
        }
        return report.envSide ? I18N.i("environment side") : I18N.i("guest side");
    }

    // canRerun reports whether the project bootstrap can be run again. A failed
    // bootstrap is always rerunnable; a healthy project environment offers the
    // same action so its setup can be re-run on demand.
    canRerun(report) {
        if (this.rerunning) {
            return true;
        }
        if (bootstrapFailures.includes(report.errorClass)) {
            return true;
        }
        const healthy = !report.errorClass || report.errorClass === "none";
        return healthy && !!(this.environment || report.environment);
    }

    renderVerdict(report) {
        const tone = this.verdictTone(report);
        const failed = bootstrapFailures.includes(report.errorClass);
        const rerunnable = this.canRerun(report);
        const refs = Array.isArray(report.evidenceRefs) ? report.evidenceRefs : [];
        const rows = [];
        if (report.stage) {
            rows.push(["stage", this.esc(report.stage)]);
        }
        if (report.exitCode) {
            rows.push(["exit code", this.esc(report.exitCode)]);
        }
        if (report.suggestedAction) {
            rows.push(["suggested action", `<span class="badge badge-info">${this.esc(report.suggestedAction)}</span>`]);
        }
        if (report.detail) {
            rows.push(["detail", `<span class="text-break">${this.esc(report.detail)}</span>`]);
        }
        if (refs.length) {
            rows.push(["evidence", refs.map((ref) => `<code class="diag-chip">${this.esc(ref)}</code>`).join(" ")]);
        }
        rows.push(["captured", this.esc(timestamp(report.capturedAt))]);
        return `
        <div class="diag-verdict">
            <div class="diag-verdict-head">
                <span class="badge badge-${tone} diag-class">${this.esc(report.errorClass || "unknown")}</span>
                <span class="badge badge-${report.envSide ? "danger" : "secondary"}">${this.esc(this.verdictLabel(report))}</span>
                ${report.pending ? `<span class="badge badge-warning">${I18N.i("pending")}</span>` : ""}
                <span class="small text-muted">${this.esc(report.classifier || "")}</span>
                ${rerunnable ? `<button type="button" class="btn ${failed ? "btn-outline-warning" : "btn-outline-info"} btn-sm ml-auto" data-bootstrap-rerun ${this.rerunning ? "disabled" : ""}>${this.rerunning ? I18N.i("rerunning") : I18N.i("rerun bootstrap")}</button>` : ""}
            </div>
            <dl class="row detail-fields diag-fields mb-0">
                ${rows.map(([label, value]) => `
                <dt class="col-sm-4 col-lg-3">${I18N.i(label)}</dt>
                <dd class="col-sm-8 col-lg-9">${value}</dd>`).join("")}
            </dl>
        </div>`;
    }

    // rerunBootstrap re-runs the project bootstrap through the guest agent and
    // keeps the verdict live until the bootstrap reports a new state.
    rerunBootstrap(btn) {
        if (this.rerunning) {
            return;
        }
        const api = this.facts();
        const done = () => {
            this.pane("verdict").find("[data-rerun-error]").remove();
            this.rerunning = true;
            this.rerunSeen = false;
            this.pollRerun(0);
        };
        const fail = (e, reason) => {
            this.rerunning = false;
            const message = `${I18N.i("rerun bootstrap failed")}: ${reason || ""}`;
            const pane = this.pane("verdict");
            pane.find("[data-rerun-error]").remove();
            pane.prepend(`<div class="alert alert-danger py-2 px-3" role="alert" data-rerun-error>
                    ${this.esc(message)}
                </div>`);
            this.status(message);
            btn.prop("disabled", false).text(I18N.i("rerun bootstrap"));
            this.fail(e, reason);
        };
        btn.prop("disabled", true);
        if (this.environment) {
            api.rerunBootstrap(this.environment, done, fail);
        } else {
            api.rerunBootstrap(this.uuid, done, fail);
        }
    }

    pollRerun(attempt) {
        if (!this.active) {
            this.rerunning = false;
            return;
        }
        const done = (resp) => {
            if (!this.active) {
                this.rerunning = false;
                return;
            }
            const report = resp || {};
            if (this.tab === "verdict") {
                this.pane("verdict").html(this.renderVerdict(report));
            }
            const failed = bootstrapFailures.includes(report.errorClass);
            const running = report.errorClass === "bootstrap_in_progress";
            if (failed || running) {
                this.rerunSeen = true;
            }
            // A rerun started from a healthy verdict begins in the same "none"
            // class as the finished state: give the fresh bootstrap markers a
            // moment to show up before treating the verdict as final.
            const waiting = (!report.errorClass || report.errorClass === "none") && !this.rerunSeen && attempt < 5;
            if ((failed || running || waiting) && attempt < 60) {
                window.setTimeout(() => this.pollRerun(attempt + 1), 3000);
                return;
            }
            this.rerunning = false;
            this.rerunSeen = false;
            this.loadAll();
        };
        const fail = () => {
            if (attempt < 60) {
                window.setTimeout(() => this.pollRerun(attempt + 1), 3000);
                return;
            }
            this.rerunning = false;
        };
        const api = this.facts();
        if (this.environment) {
            api.diagnostics(this.environment, done, fail);
        } else {
            api.diagnostics(this.uuid, done, fail);
        }
    }

    // ---------------------------------------------------------------- logs ---

    // The transcript holds the newest window of the file, so its end is what
    // explains the failure. Scroll there by default; while the logs tab is
    // hidden scrollHeight is zero, so defer until that tab is shown.
    scrollLog() {
        const out = this.view.find("[data-diag-log]")[0];
        if (!out || this.pane("logs").hasClass("d-none")) {
            this.logScrollPending = true;
            return;
        }
        out.scrollTop = out.scrollHeight;
        this.logScrollPending = false;
    }

    loadLogs(silent) {
        if (!this.uuid) {
            this.pane("logs").html(this.emptyBlock(I18N.i("no guest for environment")));
            return;
        }
        this.guestFacts().logs(this.uuid, (resp) => {
            if (!this.active) {
                return;
            }
            const items = Array.isArray(resp && resp.items) ? resp.items : [];
            const signature = JSON.stringify({
                items: items.map((item) => [item.name, item.size, item.sha256, item.updatedAt]),
                notes: Array.isArray(resp && resp.notes) ? resp.notes : [],
            });
            const changed = signature !== this.logIndexSignature;
            const pane = this.pane("logs");
            const hasTable = pane.find("[data-logs-table]").length > 0;
            this.logs = items;
            if (!silent || changed || !hasTable) {
                this.renderLogs(resp || {}, silent);
                this.logIndexSignature = signature;
            }
            if (this.logs.length) {
                const names = this.logs.map((item) => item.name);
                const selected = names.includes(this.selectedLog) ? this.selectedLog : names[0];
                this.viewLog(selected, silent);
            }
        }, (e, reason) => {
            if (!this.active) {
                return;
            }
            if (silent) {
                this.status(`${I18N.i("load logs failed")}: ${reason || ""}`);
                this.fail(e, reason);
                return;
            }
            this.pane("logs").html(this.errorBlock(I18N.i("load logs failed"), reason));
            this.fail(e, reason);
        });
    }

    renderLogs(resp, silent) {
        const notes = Array.isArray(resp.notes) ? resp.notes : [];
        const rows = this.logs.map((item) => `
            <tr class="${item.name === this.selectedLog ? "active" : ""}">
                <td><code>${this.esc(item.name)}</code></td>
                <td>${this.esc(item.kind || "")}</td>
                <td class="cell-num">${this.esc(prettyBytes(item.size))}</td>
                <td><code class="diag-hash" title="${this.esc(item.sha256 || "")}">${this.esc(String(item.sha256 || "").slice(0, 12))}</code></td>
                <td>${this.esc(timestamp(item.updatedAt))}</td>
                <td class="text-right text-nowrap">
                    <button type="button" class="btn btn-outline-info btn-sm" data-log-view="${this.esc(item.name)}">
                        <i class="bi bi-eye" aria-hidden="true"></i>${I18N.i("view")}
                    </button>
                    <a class="btn btn-outline-dark btn-sm" download
                       href="${this.esc(this.guestFacts().logURL(this.uuid, item.name, LOG_DOWNLOAD_BYTES))}">
                        <i class="bi bi-download" aria-hidden="true"></i>${I18N.i("download")}
                    </a>
                </td>
            </tr>`).join("");
        const table = this.logs.length ? `
            <div class="table-responsive">
            <table class="table table-sm table-striped diag-table">
                <thead><tr>
                    <th>${I18N.i("name")}</th><th>${I18N.i("kind")}</th><th>${I18N.i("size")}</th>
                    <th>${I18N.i("sha256")}</th><th>${I18N.i("updated")}</th><th></th>
                </tr></thead>
                <tbody>${rows}</tbody>
            </table></div>` : this.emptyBlock(I18N.i("no logs"));
        const notesHTML = notes.length
            ? `<div class="alert alert-warning py-2 px-3 small">${notes.map((note) => this.esc(note)).join("<br>")}</div>`
            : "";
        const pane = this.pane("logs");
        if (silent) {
            const notesHost = pane.find("[data-logs-notes]");
            const tableHost = pane.find("[data-logs-table]");
            if (notesHost.length > 0 && tableHost.length > 0) {
                notesHost.html(notesHTML);
                tableHost.html(table);
                return;
            }
        }
        pane.html(`
            <div data-logs-notes>${notesHTML}</div>
            <div data-logs-table>${table}</div>
            <div class="bootstrap-log diag-log mb-0" data-diag-log></div>`);
        // The transcript node was just replaced; force the next viewLog to
        // render even when the selected log's text has not changed.
        this.selectedLogText = "";
        this.view.find("[data-diag-log]").text(I18N.i("select log"));
    }

    viewLog(name, silent) {
        if (!name || !this.uuid) {
            return;
        }
        this.selectedLog = name;
        this.view.find("[data-log-view]").each((index, button) => {
            $(button).closest("tr").toggleClass("active", $(button).attr("data-log-view") === name);
        });
        const out = this.view.find("[data-diag-log]");
        if (!out.length) {
            return;
        }
        const node = out[0];
        const atBottom = node.scrollHeight - node.scrollTop - node.clientHeight < 24;
        const scrollTop = node.scrollTop;
        if (!silent) {
            // The placeholder replaces the transcript, so a reply with the same
            // text must still be rendered.
            this.selectedLogText = "";
            out.removeClass("diag-markdown").text(`${I18N.i("loading")}…`);
        }
        this.guestFacts().log(this.uuid, name, LOG_DOWNLOAD_BYTES, (text) => {
            if (!this.active || this.selectedLog !== name) {
                return;
            }
            const raw = text || "";
            const next = raw || I18N.i("log empty");
            if (this.selectedLogText !== next) {
                this.selectedLogText = next;
                if (raw) {
                    if (name === "ai-report") {
                        // The AI review is Markdown, not a terminal transcript.
                        out.addClass("diag-markdown").html(markdownToHtml(raw));
                    } else {
                        // Transcripts are serial console output; run the terminal
                        // escape sequences through the renderer instead of showing
                        // them as raw text.
                        out.removeClass("diag-markdown").html(ansiToHtml(raw));
                    }
                } else {
                    out.removeClass("diag-markdown").text(next);
                }
                if (!silent || atBottom) {
                    this.scrollLog();
                } else {
                    node.scrollTop = scrollTop;
                }
            } else if (!silent) {
                this.scrollLog();
            }
        }, (e, reason) => {
            if (!this.active || this.selectedLog !== name) {
                return;
            }
            if (silent) {
                this.status(`${I18N.i("log unavailable")}: ${reason || ""}`);
                this.fail(e, reason);
                return;
            }
            this.selectedLogText = "";
            out.text(`${I18N.i("log unavailable")}: ${reason || ""}`);
            this.fail(e, reason);
        });
    }

    // --------------------------------------------------------------- drift ---

    loadDrift() {
        const facts = this.facts();
        const done = (diff) => {
            if (!this.active) {
                return;
            }
            this.pane("drift").html(this.renderDrift(diff || {}));
        };
        const fail = (e, reason) => {
            if (!this.active) {
                return;
            }
            this.pane("drift").html(this.errorBlock(I18N.i("load drift failed"), reason));
            this.fail(e, reason);
        };
        if (this.environment) {
            facts.diff(this.environment, done, fail);
        } else {
            facts.diff(this.uuid, done, fail);
        }
    }

    renderDrift(diff) {
        const changes = Array.isArray(diff.changes) ? diff.changes : [];
        const checks = Array.isArray(diff.checks) ? diff.checks : [];
        const tone = diff.equal ? "success" : "warning";
        const summary = diff.equal
            ? `<span class="badge badge-success">${I18N.i("no drift")}</span>`
            : `<span class="badge badge-warning">${I18N.i("drift changes")}: ${changes.length}</span>`;
        const checkRows = checks.map((check) => `
            <tr>
                <td>${this.esc(check.name)}</td>
                <td><span class="badge badge-${check.ok ? "success" : "secondary"}">${check.ok ? I18N.i("ok") : I18N.i("no")}</span></td>
                <td class="text-break">${this.esc(check.detail || "-")}</td>
            </tr>`).join("");
        const changeRows = changes.map((change) => `
            <tr>
                <td><span class="badge badge-${change.kind === "removed" ? "danger" : change.kind === "added" ? "info" : "secondary"}">${this.esc(change.kind)}</span></td>
                <td><code>${this.esc(change.path)}</code></td>
                <td>${this.esc(change.field || "-")}</td>
                <td class="text-break">${this.esc(change.desired || "-")}</td>
                <td class="text-break">${this.esc(change.actual || "-")}</td>
            </tr>`).join("");
        return `
        <div class="diag-drift">
            <div class="diag-verdict-head">
                ${summary}
                <span class="small text-muted ml-auto">${this.esc(timestamp(diff.generatedAt))}</span>
            </div>
            <h6 class="diag-section-title">${I18N.i("checks")}</h6>
            ${checks.length ? `<div class="table-responsive"><table class="table table-sm diag-table">
                <thead><tr><th>${I18N.i("name")}</th><th>${I18N.i("state")}</th><th>${I18N.i("detail")}</th></tr></thead>
                <tbody>${checkRows}</tbody></table></div>` : this.emptyBlock(I18N.i("no data to display"))}
            <h6 class="diag-section-title">${I18N.i("changes")}</h6>
            ${changes.length ? `<div class="table-responsive"><table class="table table-sm table-striped diag-table">
                <thead><tr><th>${I18N.i("kind")}</th><th>${I18N.i("path")}</th><th>${I18N.i("field")}</th>
                    <th>${I18N.i("desired")}</th><th>${I18N.i("actual")}</th></tr></thead>
                <tbody>${changeRows}</tbody></table></div>` : `<div class="diag-empty text-${tone}">${I18N.i("no changes")}</div>`}
        </div>`;
    }

    // ------------------------------------------------------------- bundles ---

    loadBundles() {
        const facts = this.facts();
        const done = (resp) => {
            if (!this.active) {
                return;
            }
            this.bundles = Array.isArray(resp && resp.items) ? resp.items : [];
            this.renderBundles(resp || {});
        };
        const fail = (e, reason) => {
            if (!this.active) {
                return;
            }
            this.pane("bundles").html(this.errorBlock(I18N.i("load bundles failed"), reason));
            this.fail(e, reason);
        };
        if (this.environment) {
            facts.bundles(this.environment, done, fail);
        } else {
            facts.bundles(this.uuid, done, fail);
        }
    }

    renderBundles() {
        const rows = this.bundles.map((bundle) => `
            <tr>
                <td><code title="${this.esc(bundle.id)}">${this.esc(shortID(bundle.id))}</code></td>
                <td>${this.esc(timestamp(bundle.createdAt))}</td>
                <td>${this.esc(bundle.reason || "-")}</td>
                <td><code>${this.esc(bundle.snapshotId || "-")}</code></td>
                <td class="cell-num">${this.esc((bundle.entries || []).length)}</td>
                <td class="text-right">
                    <button type="button" class="btn btn-outline-info btn-sm" data-bundle-open="${this.esc(bundle.id)}">
                        <i class="bi bi-folder2-open" aria-hidden="true"></i>${I18N.i("open")}
                    </button>
                </td>
            </tr>`).join("");
        this.pane("bundles").html(`
            <div class="diag-toolbar">
                <input type="text" class="form-control form-control-sm" data-bundle-reason
                       placeholder="${I18N.i("bundle reason")}" maxlength="200">
                <button type="button" class="btn btn-outline-info btn-sm" data-bundle-capture>
                    <i class="bi bi-camera" aria-hidden="true"></i>${I18N.i("capture bundle")}
                </button>
            </div>
            ${this.bundles.length ? `<div class="table-responsive"><table class="table table-sm table-striped diag-table">
                <thead><tr><th>${I18N.i("bundle")}</th><th>${I18N.i("created")}</th><th>${I18N.i("reason")}</th>
                    <th>${I18N.i("snapshot")}</th><th>${I18N.i("entries")}</th><th></th></tr></thead>
                <tbody>${rows}</tbody></table></div>` : this.emptyBlock(I18N.i("no bundles"))}
            <div data-bundle-detail></div>`);
        if (this.bundleDetail) {
            this.renderBundleDetail(this.bundleDetail);
        }
    }

    capture() {
        const button = this.view.find("[data-bundle-capture]");
        const reason = String(this.view.find("[data-bundle-reason]").val() || "").trim();
        button.prop("disabled", true);
        this.status(`${I18N.i("capturing")}…`);
        const done = (bundle) => {
            if (!this.active) {
                return;
            }
            button.prop("disabled", false);
            this.view.find("[data-bundle-reason]").val("");
            Toast.show("success", I18N.i("bundle captured"));
            this.status(`${I18N.i("captured")}: ${timestamp(bundle.createdAt)}`);
            this.loadBundles();
            if (bundle && bundle.id) {
                this.openBundle(bundle.id);
            }
        };
        const fail = (e, reasonText) => {
            if (!this.active) {
                return;
            }
            button.prop("disabled", false);
            this.status(`${I18N.i("capture failed")}: ${reasonText || ""}`);
            this.fail(e, reasonText);
        };
        if (this.environment) {
            this.facts().capture(this.environment, reason, done, fail);
        } else {
            this.facts().capture(this.uuid, reason, done, fail);
        }
    }

    openBundle(id) {
        if (!id) {
            return;
        }
        this.pane("bundles").find("[data-bundle-detail]").html(`<div class="diag-loading">${I18N.i("loading")}…</div>`);
        this.bundleApi().get(id, (bundle) => {
            if (!this.active) {
                return;
            }
            this.bundleDetail = bundle;
            this.renderBundleDetail(bundle);
        }, (e, reason) => {
            if (!this.active) {
                return;
            }
            this.pane("bundles").find("[data-bundle-detail]").html(this.errorBlock(I18N.i("load bundle failed"), reason));
            this.fail(e, reason);
        });
    }

    renderBundleDetail(bundle) {
        const entries = Array.isArray(bundle.entries) ? bundle.entries : [];
        const rows = entries.map((entry) => `
            <tr>
                <td><code>${this.esc(entry.name)}</code></td>
                <td>${this.esc(entry.kind || "")}</td>
                <td class="cell-num">${this.esc(prettyBytes(entry.size))}</td>
                <td><code class="diag-hash" title="${this.esc(entry.sha256 || "")}">${this.esc(String(entry.sha256 || "").slice(0, 12))}</code></td>
                <td class="text-right">
                    <a class="btn btn-outline-dark btn-sm" download
                       href="${this.esc(this.bundleApi().entryURL(bundle.id, entry.name))}">
                        <i class="bi bi-download" aria-hidden="true"></i>${I18N.i("download")}
                    </a>
                </td>
            </tr>`).join("");
        const notes = Array.isArray(bundle.notes) ? bundle.notes : [];
        this.pane("bundles").find("[data-bundle-detail]").html(`
            <div class="diag-bundle-detail">
                <div class="diag-verdict-head">
                    <code>${this.esc(bundle.id)}</code>
                    <span class="small text-muted ml-auto">${this.esc(timestamp(bundle.createdAt))}</span>
                </div>
                <dl class="row detail-fields diag-fields">
                    <dt class="col-sm-4 col-lg-3">${I18N.i("snapshot")}</dt>
                    <dd class="col-sm-8 col-lg-9"><code>${this.esc(bundle.snapshotId || "-")}</code></dd>
                    <dt class="col-sm-4 col-lg-3">${I18N.i("reason")}</dt>
                    <dd class="col-sm-8 col-lg-9">${this.esc(bundle.reason || "-")}</dd>
                </dl>
                ${notes.length ? `<div class="alert alert-warning py-2 px-3 small">${notes.map((note) => this.esc(note)).join("<br>")}</div>` : ""}
                <div class="table-responsive">
                <table class="table table-sm diag-table">
                    <thead><tr><th>${I18N.i("name")}</th><th>${I18N.i("kind")}</th><th>${I18N.i("size")}</th>
                        <th>${I18N.i("sha256")}</th><th></th></tr></thead>
                    <tbody>${rows}</tbody>
                </table></div>
                <button type="button" class="btn btn-outline-danger btn-sm" data-bundle-delete="${this.esc(bundle.id)}">
                    <i class="bi bi-trash" aria-hidden="true"></i><span>${I18N.i("delete")}</span>
                </button>
            </div>`);
    }

    // Deleting evidence is a destructive action; the first click arms the
    // button and the second click inside four seconds performs the request.
    armDelete(button) {
        if (button.data("armed")) {
            this.stopDeleteTimer();
            const id = button.attr("data-bundle-delete");
            button.prop("disabled", true);
            this.bundleApi().remove(id, () => {
                if (!this.active) {
                    return;
                }
                Toast.show("success", I18N.i("bundle removed"));
                this.bundleDetail = null;
                this.pane("bundles").find("[data-bundle-detail]").empty();
                this.loadBundles();
            }, (e, reason) => {
                if (!this.active) {
                    return;
                }
                button.prop("disabled", false);
                this.status(`${I18N.i("delete failed")}: ${reason || ""}`);
                this.fail(e, reason);
            });
            return;
        }
        button.data("armed", true);
        button.find("span").text(I18N.i("bundle delete confirm"));
        button.removeClass("btn-outline-danger").addClass("btn-danger");
        this.deleteTimer = window.setTimeout(() => {
            button.data("armed", false);
            button.find("span").text(I18N.i("delete"));
            button.removeClass("btn-danger").addClass("btn-outline-danger");
        }, 4000);
    }

    stopDeleteTimer() {
        if (this.deleteTimer) {
            window.clearTimeout(this.deleteTimer);
            this.deleteTimer = 0;
        }
    }

    // Shared rendering helpers. All API values pass through esc() first.
    errorBlock(label, reason) {
        return `<div class="alert alert-danger py-2 px-3 mb-0">${I18N.i(label)}: ${this.esc(reason || "")}</div>`;
    }

    emptyBlock(text) {
        return `<div class="diag-empty">${this.esc(text)}</div>`;
    }

    fail(e, reason) {
        if (typeof this.props.onError === "function") {
            this.props.onError(e, reason);
        }
    }
}
