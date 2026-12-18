import {Widget} from "../widget.js";
import {I18N} from "../../lib/i18n.js";
import {hideModal} from "../../lib/modal.js";
import {Toast} from "../../lib/toast.js";
import {SshInfoApi, PortMapApi} from "../../api/automationapi.js";

const escapeHtml = (value) => $("<div>").text(value == null ? "" : String(value)).html();
const shellQuote = (value) => "'" + String(value).replace(/'/g, "'\\''") + "'";

// SSH access widget for one guest: readiness, ssh command, WebSSH terminal,
// local ssh launcher and (on a node) userspace port mappings. It can run as a
// modal or embedded in another dialog such as Diagnostics.
export class SshInfoWid extends Widget {
    constructor(props) {
        super(props);
        this.uuid = props.uuid;
        this.info = null;
        this.api = props.api || new SshInfoApi();
        this.portmapApi = props.portmapApi || new PortMapApi();
        // Host-provided read-only sources (PolarStar) hide the node-local
        // address and port-map editors.
        this.editable = props.editable !== false;
        this.embedded = props.embedded === true;
        this.alive = true;
        this.seq = 0;

        if (this.embedded) {
            this.view = $(this.id);
            this.view.html(`<div data-body></div>`);
            return;
        }

        const modal = $(this.id);
        this.view = $(this.template());
        // Bootstrap keeps a reference to the dialog for its transitions.
        modal.children(".modal-dialog").html(this.view);
        modal.off(".ssh")
            .on("show.bs.modal.ssh", () => this.refresh())
            .on("hide.bs.modal.ssh", function () {
                if (this.contains(document.activeElement)) {
                    document.activeElement.blur();
                }
            })
            .on("click.ssh", "[data-ssh-cancel]", () => hideModal(modal));
    }

    destroy() {
        this.alive = false;
        this.seq += 1;
    }

    refresh() {
        const seq = ++this.seq;
        if (!this.uuid) {
            this.body().html(`<div class="text-muted">${I18N.i("no guest for environment")}</div>`);
            return;
        }
        this.body().html(`<div class="text-muted">${I18N.i("loading")}...</div>`);
        this.api.get(this.uuid, (info) => {
            if (!this.alive || seq !== this.seq) {
                return;
            }
            this.info = info || {};
            this.renderInfo(this.info);
        }, (e, reason) => {
            if (!this.alive || seq !== this.seq) {
                return;
            }
            this.body().html(`<div class="alert alert-danger mb-0">${escapeHtml(reason || I18N.i("load ssh info failed"))}</div>`);
        });
    }

    body() {
        return this.view.find("[data-body]");
    }

    renderInfo(info) {
        const ready = info.ready
            ? `<span class="badge badge-success">${I18N.i("ssh ready")}</span>`
            : `<span class="badge badge-secondary">${I18N.i("ssh not ready")}</span>`;
        const address = info.ip || info.host || "";
        const ipLine = address
            ? `<span class="ml-3">${I18N.i(info.ip ? "ip" : "host")}: <code>${escapeHtml(address)}</code></span>`
            : `<span class="ml-3 text-muted">${I18N.i("guest has no ip")}</span>`;
        const command = info.command || info.directCommand || this.sshCommand(info);
        const localURL = this.sshURL(info);
        let mappingRows = "";
        const mappings = info.portmaps || [];
        for (const item of mappings) {
            mappingRows += `
            <tr>
                <td><code>${escapeHtml(item.host || "127.0.0.1")}:${escapeHtml(item.hostPort)}</code></td>
                <td>${escapeHtml(item.guestPort)}</td>
                <td><code>${escapeHtml(item.url || "")}</code></td>
                <td class="text-right">
                    <button type="button" class="btn btn-outline-danger btn-sm" data-remove="${escapeHtml(item.id)}"
                            title="${I18N.i("delete")}"><i class="bi bi-trash" aria-hidden="true"></i></button>
                </td>
            </tr>`;
        }
        if (mappingRows === "") {
            mappingRows = `<tr><td colspan="4" class="text-center text-muted">${I18N.i("no port mappings")}</td></tr>`;
        }
        const knownHosts = String(info.knownHosts || "").trim();
        const fixCommand = this.hostKeyFixCommand(info);
        const knownHostsBlock = knownHosts === "" ? "" : `
            <div class="form-group mb-2">
                <label class="col-form-label-sm">known_hosts</label>
                <textarea data-ssh-known-hosts class="form-control form-control-sm" rows="3"
                          readonly>${escapeHtml(knownHosts)}</textarea>
                <div class="mt-1 d-flex flex-wrap">
                    <button data-ssh-known-copy type="button" class="btn btn-outline-info btn-sm mr-2">
                        <i class="bi bi-clipboard" aria-hidden="true"></i>${I18N.i("copy")}
                    </button>
                    ${fixCommand === "" ? "" : `<button data-ssh-hostkey-fix type="button"
                            class="btn btn-outline-warning btn-sm">
                        <i class="bi bi-shield-exclamation" aria-hidden="true"></i>${I18N.i("copy host key fix")}
                    </button>`}
                </div>
                ${fixCommand === "" ? "" : `<pre data-ssh-hostkey-fix-command
                        class="mt-2 mb-0 small text-muted">${escapeHtml(fixCommand)}</pre>`}
                <small class="form-text text-muted">${I18N.i("known hosts hint")}</small>
            </div>`;
        const bindOptions = this.bindOptions(info);
        const addressBlock = this.editable ? `
            <div class="form-group mb-2">
                <label class="col-form-label-sm">
                    ${I18N.i("ssh address")}
                    ${info.manual ? `<span class="badge badge-info">${I18N.i("manual")}</span>` : ""}
                </label>
                <div class="input-group input-group-sm">
                    <input data-ssh-addr-host type="text" class="form-control" placeholder="192.168.1.10"
                           value="${escapeHtml((info.address && info.address.host) || info.ip || "")}">
                    <input data-ssh-addr-port type="number" min="1" max="65535" class="form-control"
                           style="max-width:96px" value="${escapeHtml((info.address && info.address.port) || info.port || 22)}">
                    <input data-ssh-addr-user type="text" class="form-control" style="max-width:130px"
                           placeholder="${I18N.i("user")}" value="${escapeHtml((info.address && info.address.user) || info.user || "")}">
                    <div class="input-group-append">
                        <button data-ssh-addr-save type="button" class="btn btn-outline-info">${I18N.i("set address")}</button>
                        ${info.manual ? `<button data-ssh-addr-clear type="button" class="btn btn-outline-danger">${I18N.i("clear address")}</button>` : ""}
                    </div>
                </div>
                <small class="form-text text-muted">${I18N.i("ssh address hint")}</small>
            </div>` : "";
        const portMapBlock = this.editable ? `
            <div class="form-group mb-1">
                <label class="col-form-label-sm">${I18N.i("port mappings")}</label>
                <div class="input-group input-group-sm mb-2">
                    <select data-ssh-bind class="form-control" style="max-width:230px"
                            aria-label="${I18N.i("bind address")}">
                        ${bindOptions}
                    </select>
                    <input data-ssh-guest-port type="number" min="1" max="65535" class="form-control"
                           value="22" placeholder="${I18N.i("guest port")}">
                    <div class="input-group-append">
                        <button data-ssh-add type="button" class="btn btn-outline-info">
                            <i class="bi bi-plus-lg" aria-hidden="true"></i>${I18N.i("add port mapping")}
                        </button>
                    </div>
                </div>
                <small class="form-text text-muted mb-2">${I18N.i("bind address hint")}</small>
                <div class="card-body-tbl">
                    <table class="table table-sm table-striped mb-0">
                        <thead><tr>
                            <th>${I18N.i("host port")}</th>
                            <th>${I18N.i("guest port")}</th>
                            <th>${I18N.i("connect url")}</th>
                            <th class="text-right">${I18N.i("actions")}</th>
                        </tr></thead>
                        <tbody data-mappings>${mappingRows}</tbody>
                    </table>
                </div>
            </div>` : "";
        this.body().html(`
            <div class="card-body-hdl mb-2">
                <span class="font-weight-bold">${escapeHtml(info.name || "")}</span>
                <span class="ml-2">${ready}</span>
                <span class="ml-2 text-muted">${escapeHtml(info.state || "")}</span>
                ${ipLine}
                <span class="ml-3">${I18N.i("initial user")}: <b>${escapeHtml(info.user || "ubuntu")}</b></span>
            </div>
            <div class="form-group mb-2">
                <label class="col-form-label-sm">${I18N.i("ssh command")}</label>
                <div class="input-group input-group-sm">
                    <input data-ssh-command type="text" class="form-control" readonly value="${escapeHtml(command)}">
                    <div class="input-group-append">
                        <button data-ssh-copy type="button" class="btn btn-outline-info">
                            <i class="bi bi-clipboard" aria-hidden="true"></i>${I18N.i("copy")}
                        </button>
                        <button data-ssh-local type="button" class="btn btn-outline-dark"
                                data-ssh-url="${escapeHtml(localURL)}" ${localURL === "" ? "disabled" : ""}>
                            <i class="bi bi-terminal" aria-hidden="true"></i>${I18N.i("open local ssh")}
                        </button>
                        <button data-ssh-web type="button" class="btn btn-outline-dark" ${info.webssh ? "" : "disabled"}>
                            <i class="bi bi-window-stack" aria-hidden="true"></i>${I18N.i("open webssh")}
                        </button>
                    </div>
                </div>
                ${info.configSnippet ? `<pre class="mt-2 mb-0 small text-muted">${escapeHtml(info.configSnippet)}</pre>` : ""}
            </div>
            ${knownHostsBlock}
            ${addressBlock}
            ${portMapBlock}`);
        this.view.find("[data-ssh-copy]").off("click").on("click", () => this.copy());
        this.view.find("[data-ssh-known-copy]").off("click").on("click", () => this.copyText(knownHosts));
        this.view.find("[data-ssh-hostkey-fix]").off("click").on("click", () => this.copyText(fixCommand));
        this.view.find("[data-ssh-web]").off("click").on("click", () => this.openTerminal());
        this.view.find("[data-ssh-local]").off("click").on("click", () => this.openLocalSSH(localURL));
        this.view.find("[data-ssh-addr-save]").off("click").on("click", () => this.setAddress());
        this.view.find("[data-ssh-addr-clear]").off("click").on("click", () => this.clearAddress());
        this.view.find("[data-ssh-add]").off("click").on("click", () => this.addMapping());
        this.view.find("[data-remove]").off("click").on("click", (e) => {
            this.removeMapping($(e.currentTarget).attr("data-remove"));
        });
    }

    sshTarget(info) {
        info = info || {};
        return {
            host: String(info.host || info.ip || "").trim(),
            port: Number(info.port) > 0 ? Number(info.port) : 22,
            user: String(info.user || "").trim(),
        };
    }

    // sshCommand is the fallback for a bundle that carries only coordinates.
    sshCommand(info) {
        const target = this.sshTarget(info);
        if (!target.host) {
            return "";
        }
        const host = target.host.includes(":") ? `[${target.host}]` : target.host;
        const user = target.user ? `${target.user}@` : "";
        const port = target.port === 22 ? "" : `-p ${target.port} `;
        return `ssh ${port}${user}${host}`;
    }

    // sshURL builds the ssh:// URL handed to the local ssh client.
    sshURL(info) {
        const target = this.sshTarget(info);
        if (!target.host) {
            return "";
        }
        const host = target.host.includes(":")
            ? `[${target.host.replace(/^\[|\]$/g, "")}]` : target.host;
        const user = target.user ? `${encodeURIComponent(target.user)}@` : "";
        return `ssh://${user}${host}:${target.port}`;
    }

    openLocalSSH(url) {
        if (!url) {
            return;
        }
        const link = document.createElement("a");
        link.href = url;
        link.rel = "noopener";
        document.body.appendChild(link);
        link.click();
        link.remove();
    }

    setAddress() {
        const host = (this.view.find("[data-ssh-addr-host]").val() || "").trim();
        const port = parseInt(this.view.find("[data-ssh-addr-port]").val(), 10) || 22;
        const user = (this.view.find("[data-ssh-addr-user]").val() || "").trim();
        if (!host) {
            Toast.show("warning", I18N.i("invalid host"));
            return;
        }
        this.api.setAddress(this.uuid, {host: host, port: port, user: user}, (info) => {
            this.info = info;
            this.renderInfo(info);
            Toast.show("success", I18N.i("ssh address saved"));
        }, (e, reason) => Toast.show("warning", reason || I18N.i("invalid host")));
    }

    clearAddress() {
        this.api.clearAddress(this.uuid, (info) => {
            this.info = info;
            this.renderInfo(info);
            Toast.show("success", I18N.i("ssh address cleared"));
        }, (e, reason) => Toast.show("warning", reason));
    }

    copy() {
        const input = this.view.find("[data-ssh-command]")[0];
        if (!input) {
            return;
        }
        input.select();
        this.copyText(input.value);
    }

    copyText(value) {
        try {
            if (navigator.clipboard && navigator.clipboard.writeText) {
                navigator.clipboard.writeText(String(value || ""));
            } else {
                const area = document.createElement("textarea");
                area.value = String(value || "");
                area.style.position = "fixed";
                area.style.opacity = "0";
                document.body.appendChild(area);
                area.select();
                document.execCommand("copy");
                area.remove();
            }
            Toast.show("success", I18N.i("copied"));
        } catch (e) {
            Toast.show("warning", I18N.i("copy failed"));
        }
    }

    // knownHostsHost is the known_hosts host field for the endpoint a client
    // dials. OpenSSH brackets the host only when the port is not 22.
    knownHostsHost(info) {
        const host = String((info.host || info.ip) || "").trim();
        if (!host) {
            return "";
        }
        const port = parseInt(info.port, 10) || 22;
        return port === 22 ? host : `[${host}]:${port}`;
    }

    // hostKeyFixCommand repairs a stale known_hosts entry: ssh-keygen -R drops
    // the old keys for the endpoint and the current keys the guest offers are
    // appended, so a rebuilt guest at a reused address reconnects without the
    // host-key-changed warning.
    hostKeyFixCommand(info) {
        const target = this.knownHostsHost(info);
        const lines = String((info && info.knownHosts) || "").trim().split("\n").filter(Boolean);
        if (!target || lines.length === 0) {
            return "";
        }
        const keys = lines.map((line) => shellQuote(line)).join(" ");
        return `ssh-keygen -R ${shellQuote(target)} && printf '%s\\n' ${keys} >> ~/.ssh/known_hosts`;
    }

    openTerminal() {
        if (!this.info || !this.info.webssh) {
            return;
        }
        window.open(this.info.webssh, "_blank");
    }

    // bindOptions renders the local addresses a forward can listen on. The
    // server reports the host's interface addresses plus the configured
    // default; loopback and the wildcards get a human readable label.
    bindOptions(info) {
        const esc = (value) => $("<div>").text(value == null ? "" : String(value)).html();
        let addresses = Array.isArray(info.bindAddresses) ? info.bindAddresses.filter(Boolean) : [];
        if (addresses.length === 0) {
            addresses = ["127.0.0.1", "0.0.0.0"];
        }
        const selected = info.defaultBind || "127.0.0.1";
        if (!addresses.includes(selected)) {
            addresses = [selected].concat(addresses);
        }
        return addresses.map((address) => {
            let label = address;
            if (address === "127.0.0.1") {
                label = `${address} (${I18N.i("bind loopback")})`;
            } else if (address === "0.0.0.0" || address === "::") {
                label = `${address} (${I18N.i("bind all interfaces")})`;
            }
            return `<option value="${esc(address)}"${address === selected ? " selected" : ""}>${esc(label)}</option>`;
        }).join("");
    }

    addMapping() {
        const port = parseInt(this.view.find("[data-ssh-guest-port]").val(), 10);
        if (!port || port < 1 || port > 65535) {
            Toast.show("warning", I18N.i("invalid guest port"));
            return;
        }
        const bind = (this.view.find("[data-ssh-bind]").val() || "").trim();
        this.portmapApi.add(this.uuid, {guestPort: port, protocol: "tcp", bind: bind}, () => {
            Toast.show("success", I18N.i("port mapping created"));
            this.refresh();
        }, (e, reason) => Toast.show("warning", reason));
    }

    removeMapping(id) {
        this.portmapApi.remove(this.uuid, id, () => {
            Toast.show("success", I18N.i("port mapping removed"));
            this.refresh();
        }, (e, reason) => Toast.show("warning", reason));
    }

    template() {
        return this.compile(`
        <div class="modal-content">
            <div class="modal-header">
                <h7 class="modal-title page-head">
                    <span class="page-mark tone-sky"><i class="bi bi-terminal" aria-hidden="true"></i></span>
                    <span>{{'ssh access' | i}}</span>
                </h7>
            </div>
            <div class="modal-body" data-body></div>
            <div class="modal-footer">
                <button type="button" data-ssh-cancel class="btn btn-outline-dark btn-sm">
                    <i class="bi bi-x-lg" aria-hidden="true"></i>{{'cancel' | i}}
                </button>
            </div>
        </div>`);
    }
}
