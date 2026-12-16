import {Widget} from "../widget.js";
import {I18N} from "../../lib/i18n.js";
import {Toast} from "../../lib/toast.js";
import {hideModal} from "../../lib/modal.js";
import {GuestConsoleLogApi} from "../../api/automationapi.js";
import {formatTime} from "../../lib/time.js";
import {ansiToHtml} from "../../lib/ansilog.js";

// Downloading asks for the largest window the API allows so the file keeps as
// much boot output as possible.
const downloadBytes = 4 * 1024 * 1024;

function prettyBytes(bytes) {
    const units = ["B", "KiB", "MiB", "GiB", "TiB"];
    let value = Number(bytes);
    if (!Number.isFinite(value) || value < 0) {
        value = 0;
    }
    let unit = 0;
    while (value >= 1024 && unit < units.length - 1) {
        value /= 1024;
        unit += 1;
    }
    const digits = unit === 0 || value >= 100 ? 0 : 1;
    return `${value.toFixed(digits)} ${units[unit]}`;
}

function prettyTime(value) {
    return formatTime(value);
}

// Serial console transcript dialog for one guest. The host keeps the guest's
// serial output in <guest dir>/console.log, so this dialog still explains why a
// guest never booted or accepted SSH.
export class ConsoleLogWid extends Widget {
    constructor(props) {
        super(props);
        this.uuid = props.uuid;
        this.name = props.name || props.uuid;
        this.text = "";
        this.seq = 0;
        this.timer = 0;
        this.active = false;

        const modal = $(this.id);
        this.view = $(this.template());
        modal.children(".modal-dialog").html(this.view);
        modal.off(".consolelog")
            .on("show.bs.modal.consolelog", () => this.open())
            .on("hide.bs.modal.consolelog", function () {
                if (this.contains(document.activeElement)) {
                    document.activeElement.blur();
                }
            })
            .on("hidden.bs.modal.consolelog", () => this.close())
            .on("click.consolelog", "[data-console-close]", () => hideModal(modal));
        this.view.find("[data-console-refresh]").off("click").on("click", () => this.load(true));
        this.view.find("[data-console-copy]").off("click").on("click", () => this.copy());
        this.view.find("[data-console-download]").off("click").on("click", () => this.download());
    }

    open() {
        this.active = true;
        this.text = "";
        this.view.find("[data-console-title]").text(`${I18N.i("console log")} · ${this.name}`);
        this.view.find("[data-console-status]").text(I18N.i("console log hint"));
        this.view.find("[data-console-content]").text("");
        this.load(true);
    }

    close() {
        this.active = false;
        this.stop();
    }

    stop() {
        if (this.timer) {
            clearInterval(this.timer);
            this.timer = 0;
        }
    }

    load(reset) {
        // A page refresh replaces the whole guest container; stop polling once
        // this dialog is detached or closed.
        if (!this.active || !this.view[0] || !this.view[0].isConnected) {
            this.stop();
            return;
        }
        if (reset) {
            this.stop();
            this.text = "";
        }
        const seq = ++this.seq;
        new GuestConsoleLogApi().get(this.uuid, 0, (resp) => {
            // A slower reply for an older request must not overwrite the log
            // the dialog is showing now.
            if (seq !== this.seq) {
                return;
            }
            this.render(resp || {}, reset);
        }, (e, reason) => {
            if (seq !== this.seq) {
                return;
            }
            this.stop();
            this.view.find("[data-console-status]")
                .text(`${I18N.i("console log unavailable")}: ${reason || ""}`);
        });
    }

    render(resp, reset) {
        const status = [`${I18N.i("state")}: ${I18N.i(resp.state || "-")}`];
        if (resp.size !== undefined) {
            status.push(`${I18N.i("size")}: ${prettyBytes(resp.size)}`);
        }
        if (resp.updatedAt) {
            status.push(`${I18N.i("updated")}: ${prettyTime(resp.updatedAt)}`);
        }
        if (resp.truncated) {
            status.push(I18N.i("console log truncated"));
        }
        this.view.find("[data-console-status]").text(status.join(" · "));

        const text = resp.log || "";
        const node = this.view.find("[data-console-content]")[0];
        const nearBottom = !node ||
            node.scrollHeight - node.scrollTop - node.clientHeight < 24;
        if (text !== this.text) {
            this.text = text;
            const content = this.view.find("[data-console-content]");
            if (text) {
                // The serial transcript carries terminal control sequences;
                // replay them so colours and progress lines render cleanly.
                content.html(ansiToHtml(text));
            } else {
                content.text(I18N.i("console log empty"));
            }
            if (node && (reset || nearBottom)) {
                node.scrollTop = node.scrollHeight;
            }
        }
        // Follow new output while the guest is running; a stopped guest only
        // writes when it boots again, so polling would be wasted work.
        if (this.active && resp.state === "running") {
            if (!this.timer) {
                this.timer = setInterval(() => this.load(false), 2000);
            }
        } else {
            this.stop();
        }
    }

    copy() {
        if (!this.text) {
            Toast.show("warning", I18N.i("console log empty"));
            return;
        }
        const done = () => Toast.show("success", I18N.i("copied"));
        const failed = () => Toast.show("warning", I18N.i("copy failed"));
        if (navigator.clipboard && navigator.clipboard.writeText) {
            navigator.clipboard.writeText(this.text).then(done).catch(failed);
            return;
        }
        // Fallback for insecure contexts where the clipboard API is missing.
        const area = document.createElement("textarea");
        area.value = this.text;
        area.style.position = "fixed";
        area.style.top = "-1000px";
        area.style.opacity = "0";
        document.body.appendChild(area);
        area.select();
        try {
            if (document.execCommand("copy")) {
                done();
            } else {
                failed();
            }
        } catch (e) {
            failed();
        } finally {
            area.remove();
        }
    }

    download() {
        new GuestConsoleLogApi().get(this.uuid, downloadBytes, (resp) => {
            const blob = new Blob([(resp && resp.log) || ""], {type: "text/plain;charset=utf-8"});
            const url = URL.createObjectURL(blob);
            const link = document.createElement("a");
            link.href = url;
            link.download = `${this.name}-console.log`;
            document.body.appendChild(link);
            link.click();
            link.remove();
            setTimeout(() => URL.revokeObjectURL(url), 0);
        }, (e, reason) => {
            Toast.show("warning", reason || I18N.i("console log unavailable"));
        });
    }

    template() {
        return this.compile(`
        <div class="modal-content">
            <div class="modal-header">
                <h5 class="modal-title page-head">
                    <span class="page-mark tone-sky"><i class="bi bi-journal-text" aria-hidden="true"></i></span>
                    <span id="consoleLogTitle" data-console-title>{{'console log' | i}}</span>
                </h5>
                <button type="button" class="close" data-console-close aria-label="{{'close' | i}}">
                    <span aria-hidden="true">&times;</span>
                </button>
            </div>
            <div class="modal-body">
                <p class="small text-muted mb-2" data-console-status role="status" aria-live="polite"></p>
                <pre class="bootstrap-log mb-0" data-console-content></pre>
            </div>
            <div class="modal-footer">
                <button type="button" class="btn btn-outline-info btn-sm" data-console-refresh>
                    <i class="bi bi-arrow-clockwise" aria-hidden="true"></i>{{'refresh' | i}}
                </button>
                <button type="button" class="btn btn-outline-dark btn-sm" data-console-copy>
                    <i class="bi bi-clipboard" aria-hidden="true"></i>{{'copy' | i}}
                </button>
                <button type="button" class="btn btn-outline-dark btn-sm" data-console-download>
                    <i class="bi bi-download" aria-hidden="true"></i>{{'download' | i}}
                </button>
                <button type="button" class="btn btn-outline-dark btn-sm" data-console-close>
                    <i class="bi bi-x-lg" aria-hidden="true"></i>{{'close' | i}}
                </button>
            </div>
        </div>`);
    }
}
