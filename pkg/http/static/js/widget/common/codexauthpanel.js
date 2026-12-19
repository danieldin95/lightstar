import {I18N} from "../../lib/i18n.js";
import {Toast} from "../../lib/toast.js";
import {formatTime} from "../../lib/time.js";
import {ConfirmActionWid} from "./confirmaction.js";
import {CatalogAuthApi} from "../../api/catalogauthapi.js";
import {V1Api} from "../../api/v1api.js";

const escapeHtml = (value) => $("<div>").text(value == null ? "" : String(value)).html();
const escapeAttr = (value) => escapeHtml(value).replace(/"/g, "&quot;");

// Catalog-backed agent credentials shown in the PolarStar Catalog page. Auth is
// stored per account: the panel manages one owner at a time (the signed-in
// caller, or the account an administrator selects). All three providers can
// stay configured; the default radio selects the one bootstrap uses for that
// account. Secrets are write-only and never read back.
const MODEL_SUGGESTIONS = [
    "gpt-6.3-astra", "gpt-6.2-astra", "gpt-6.2-sol", "gpt-reserve",
    "gpt-6.1-terra", "gpt-6.1-sol", "gpt-6-astra", "gpt-6-sol",
    "gpt-6-luna", "gpt-5.6-sol", "gpt-5.6-terra", "gpt-5.6-luna",
    "codex-auto-review", "gpt-5.5", "gpt-5.4", "gpt-5.4-mini",
    "gpt-5.3-codex", "gpt-5.3-codex-spark", "gpt-5.2",
];
const THINK_OPTIONS = ["low", "medium", "high", "xhigh", "max", "ultra"];

const PROVIDERS = [
    {
        id: "codex", statusKey: "codex", kind: "codex",
        label: "codex provider", hint: "codex login hint",
        modelOptions: MODEL_SUGGESTIONS, reasoningOptions: THINK_OPTIONS,
    },
    {
        id: "deepseek", statusKey: "deepseek", kind: "key",
        label: "deepseek backend", hint: "deepseek backend hint",
        modelOptions: ["deepseek-flash", "deepseek-v4-pro"],
        reasoningOptions: ["low", "high", "max"],
    },
    {
        id: "codex-lb", statusKey: "codexLb", kind: "key",
        label: "codex-lb backend", hint: "codex-lb backend hint",
        modelOptions: MODEL_SUGGESTIONS, reasoningOptions: THINK_OPTIONS,
    },
];

export class CodexAuthPanel {
    // {
    //   parent: '#container #index #catalog-auth-panel',
    //   writer: true,
    //   canSwitchOwner: true,
    // }
    constructor(props) {
        this.parent = props.parent;
        this.writer = props.writer === true;
        this.canSwitchOwner = props.canSwitchOwner === true;
        // Every call targets `owner` (the signed-in caller by default); only an
        // administrator identity may switch it and manage another account.
        this.owner = this.signedInUser();
        this.owners = [];
        this.api = new CatalogAuthApi({silent: true});
        this.status = {};
        this.busy = {};
        this.activeBusy = false;
        this.initialized = false;
        this.seq = 0;
        this.testSeq = {};
        this.alive = true;
        this.render();
        this.bind();
        if (this.canSwitchOwner) {
            this.loadOwners();
        }
        this.load();
    }

    q(selector) {
        return $(`${this.parent} ${selector}`);
    }

    signedInUser() {
        return String($("hyper").attr("user") || "").trim();
    }

    provider(id) {
        return PROVIDERS.find((item) => item.id === id) || null;
    }

    isConfigured(id) {
        const item = this.provider(id);
        if (!item) {
            return false;
        }
        return !!(this.status[item.statusKey] || {}).configured;
    }

    codexMode() {
        const checked = this.q("[data-auth-codex-mode]:checked");
        return checked.length ? String(checked.val() || "apikey") : "apikey";
    }

    isTestable(item) {
        if (item.kind === "codex") {
            return this.codexMode() === "apikey";
        }
        return true;
    }

    // The owner selector is only rendered for an administrator identity that
    // may manage another account's auth.
    ownerHTML() {
        if (!this.canSwitchOwner) {
            return "";
        }
        const owner = escapeAttr(this.owner);
        return `
            <div class="form-group mb-3" data-auth-owner-group>
                <label class="small text-muted d-block mb-1" for="codex-auth-owner">
                    ${I18N.i("codex auth owner")}
                </label>
                <select class="form-control form-control-sm" id="codex-auth-owner"
                        data-auth-owner="${owner}">
                    ${owner ? `<option value="${owner}">${escapeHtml(this.owner)}</option>` : ""}
                </select>
                <small class="form-text text-muted">${I18N.i("codex auth owner hint")}</small>
            </div>`;
    }

    // Administrators may manage another account's auth; the user list comes
    // from the admin-only /api/user endpoint. The signed-in account is always
    // an option and the list stays sorted so the selector is stable.
    loadOwners() {
        if (!this.canSwitchOwner) {
            return;
        }
        $.GET("/api/user", (resp) => {
            if (!this.alive) {
                return;
            }
            const items = Array.isArray(resp) ? resp : ((resp && resp.items) || []);
            const names = [];
            const self = this.signedInUser();
            if (self) {
                names.push(self);
            }
            for (const user of items) {
                if (user && user.name && names.indexOf(user.name) < 0) {
                    names.push(user.name);
                }
            }
            names.sort((left, right) => left.localeCompare(right));
            this.owners = names;
            // A shell without a signed-in user name falls back to the first
            // listed account instead of leaving the select and the API calls
            // out of sync.
            const fallback = !this.owner && names.length ? names[0] : this.owner;
            const changed = fallback !== this.owner;
            if (changed) {
                this.owner = fallback;
            }
            this.renderOwnerOptions();
            if (changed) {
                this.updateDownloadHrefs();
                this.load();
            }
        }).fail(() => {
            // Keep the signed-in account as the only option.
        });
    }

    renderOwnerOptions() {
        const select = this.q("[data-auth-owner]");
        if (!select.length) {
            return;
        }
        const names = this.owners.slice();
        if (this.owner && names.indexOf(this.owner) < 0) {
            names.push(this.owner);
        }
        select.empty();
        for (const name of names) {
            select.append($("<option>").val(name).text(name));
        }
        if (this.owner) {
            select.val(this.owner);
        }
    }

    render() {
        $(this.parent).html(`
            <div class="codex-auth-panel" data-auth-current-owner="${escapeAttr(this.owner)}">
                <div class="small text-muted mb-3" role="note">
                    ${I18N.i("codex auth note")}
                </div>
                ${this.ownerHTML()}
                <div class="form-group mb-3">
                    <span class="small text-muted d-block mb-1">${I18N.i("codex auth default")}</span>
                    <div class="d-flex flex-wrap" role="radiogroup"
                         aria-label="${I18N.i("codex auth default")}">
                        ${PROVIDERS.map((item) => this.activeOptionHTML(item)).join("")}
                    </div>
                    <small class="form-text text-muted">${I18N.i("codex auth default hint")}</small>
                </div>
                <div class="row codex-auth-cards">
                    ${PROVIDERS.map((item) => this.cardHTML(item)).join("")}
                </div>
                <div id="codex-auth-confirm" class="modal fade" tabindex="-1" role="dialog"
                     aria-hidden="true"></div>
            </div>`);
    }

    activeOptionHTML(item) {
        return `
            <div class="form-check form-check-inline mr-4 mb-2">
                <input class="form-check-input" type="radio" name="codex-auth-active"
                       id="codex-auth-active-${item.id}" value="${item.id}"
                       data-auth-active="${item.id}" ${this.writer ? "" : "disabled"}>
                <label class="form-check-label" for="codex-auth-active-${item.id}">
                    ${I18N.i(item.label)}
                    <span class="badge badge-secondary ml-1"
                          data-auth-method-badge="${item.statusKey}">—</span>
                </label>
            </div>`;
    }

    cardHTML(item) {
        return `
            <div class="col-12 col-md-6 col-xl-4">
                <div class="card border mb-3 h-100" data-auth-card="${item.id}">
                    <div class="card-body p-3">
                        <div class="d-flex justify-content-between align-items-start mb-1">
                            <h6 class="mb-0">
                                ${I18N.i(item.label)}
                                <span class="badge badge-secondary ml-1 d-none"
                                      data-auth-in-use="${item.id}">${I18N.i("codex auth in use")}</span>
                            </h6>
                            <span class="small text-muted text-nowrap">
                                <span class="badge badge-secondary"
                                      data-auth-badge="${item.statusKey}">—</span>
                                <span class="ml-2" data-auth-updated="${item.statusKey}">—</span>
                            </span>
                        </div>
                        <p class="text-muted small mb-2">${I18N.i(item.hint)}</p>
                        ${this.writer ? this.fieldsHTML(item) : this.readOnlySummaryHTML(item)}
                    </div>
                </div>
            </div>`;
    }

    fieldsHTML(item) {
        if (item.kind === "codex") {
            return this.codexFieldsHTML(item) + this.modelThinkHTML(item) + this.actionsHTML(item);
        }
        return this.keyFieldsHTML(item) + this.modelThinkHTML(item) + this.actionsHTML(item);
    }

    readOnlySummaryHTML(item) {
        return `
            <p class="small text-muted mb-0">
                <i class="bi bi-lock" aria-hidden="true"></i>
                ${I18N.i("codex auth read only")}
            </p>
            <p class="small text-muted mb-0 mt-1" data-auth-summary="${item.id}"></p>
            <div class="d-flex flex-wrap align-items-center mt-2">
                <button type="button" class="btn btn-outline-info btn-sm mr-2"
                        data-auth-test="${item.id}" disabled
                        title="${I18N.i("codex auth read only")}">
                    <i class="bi bi-speedometer2" aria-hidden="true"></i>${I18N.i("test backend")}
                </button>
            </div>`;
    }

    codexFieldsHTML(item) {
        return `
            <div class="form-group mb-2">
                <label class="small mb-1">${I18N.i("codex auth auth mode")}</label>
                <div>
                    <div class="form-check form-check-inline">
                        <input class="form-check-input" type="radio" name="codex-auth-mode"
                               id="codex-auth-mode-apikey" value="apikey" data-auth-codex-mode="apikey">
                        <label class="form-check-label" for="codex-auth-mode-apikey">
                            ${I18N.i("codex auth api key")}
                        </label>
                    </div>
                    <div class="form-check form-check-inline">
                        <input class="form-check-input" type="radio" name="codex-auth-mode"
                               id="codex-auth-mode-authjson" value="authjson"
                               data-auth-codex-mode="authjson">
                        <label class="form-check-label" for="codex-auth-mode-authjson">
                            ${I18N.i("codex auth authjson")}
                        </label>
                    </div>
                </div>
            </div>
            <div data-auth-codex-panel="apikey">
                <div class="form-group mb-2">
                    <input type="password" class="form-control form-control-sm" autocomplete="new-password"
                           data-auth-key="${item.id}" placeholder="${I18N.i("api key placeholder")}">
                </div>
                ${this.baseURLHTML(item)}
            </div>
            <div data-auth-codex-panel="authjson" class="d-none">
                <div class="form-group mb-2">
                    <textarea class="form-control form-control-sm" rows="4" spellcheck="false"
                              autocomplete="off" data-auth-json="${item.id}"
                              placeholder='{"OPENAI_API_KEY":"..."}'></textarea>
                </div>
                <div class="form-group mb-2">
                    <label class="small mb-1" for="codex-auth-file-${item.id}">${I18N.i("codex auth file")}</label>
                    <input id="codex-auth-file-${item.id}" type="file"
                           accept=".json,application/json"
                           class="form-control-file form-control-sm" data-auth-file="${item.id}">
                </div>
            </div>`;
    }

    keyFieldsHTML(item) {
        return `
            <div class="form-group mb-2">
                <input type="password" class="form-control form-control-sm" autocomplete="new-password"
                       data-auth-key="${item.id}" placeholder="${I18N.i("api key placeholder")}">
            </div>
            ${this.baseURLHTML(item)}`;
    }

    baseURLHTML(item) {
        return `
            <div class="form-group mb-2">
                <label class="small mb-1" for="codex-auth-base-url-${item.id}">${I18N.i("codex base url")}</label>
                <input id="codex-auth-base-url-${item.id}" type="url"
                       class="form-control form-control-sm" autocomplete="off"
                       data-auth-base-url="${item.id}">
                <small class="form-text text-muted">${I18N.i("codex base url hint")}</small>
            </div>`;
    }

    modelThinkHTML(item) {
        const models = item.modelOptions.map((value) =>
            `<option value="${value}"></option>`).join("");
        const think = item.reasoningOptions.map((value) =>
            `<option value="${value}">${value}</option>`).join("");
        return `
            <div class="form-row">
                <div class="form-group col-12 mb-2">
                    <label class="small mb-1" for="codex-auth-model-${item.id}">${I18N.i("codex auth model")}</label>
                    <input id="codex-auth-model-${item.id}" type="text"
                           class="form-control form-control-sm" autocomplete="off"
                           list="codex-auth-models-${item.id}" data-auth-model="${item.id}">
                    <datalist id="codex-auth-models-${item.id}">${models}</datalist>
                    <small class="form-text text-muted">${I18N.i("codex auth model hint")}</small>
                </div>
                <div class="form-group col-12 mb-2">
                    <label class="small mb-1" for="codex-auth-reasoning-${item.id}">${I18N.i("codex auth think mode")}</label>
                    <select class="form-control form-control-sm"
                            data-auth-reasoning="${item.id}">${think}</select>
                </div>
            </div>`;
    }

    actionsHTML(item) {
        return `
            <div class="d-flex flex-wrap align-items-center mt-2">
                <button type="button" class="btn btn-outline-success btn-sm mr-2" data-auth-save="${item.id}">
                    <i class="bi bi-check-lg" aria-hidden="true"></i>${I18N.i("save")}
                </button>
                <button type="button" class="btn btn-outline-danger btn-sm mr-2"
                        data-auth-clear="${item.id}" disabled>
                    <i class="bi bi-trash" aria-hidden="true"></i>${I18N.i("clear")}
                </button>
                <button type="button" class="btn btn-outline-info btn-sm mr-2 d-none"
                        data-auth-test="${item.id}">
                    <i class="bi bi-speedometer2" aria-hidden="true"></i>${I18N.i("test backend")}
                </button>
                <a class="btn btn-outline-secondary btn-sm mr-2 disabled"
                   data-auth-download="${item.id}" data-auth-download-owner="${escapeAttr(this.owner)}"
                   download="lightstar-codex-auth-${item.id}.zip"
                   href="${escapeAttr(this.api.downloadURL(this.owner, item.id))}"
                   title="${I18N.i("codex auth download hint")}"
                   aria-disabled="true" tabindex="-1">
                    <i class="bi bi-download" aria-hidden="true"></i>${I18N.i("codex auth download")}
                </a>
            </div>
            <div data-auth-test-result="${item.id}" class="alert d-none mt-2 mb-0 py-2"
                 role="status"></div>`;
    }

    bind() {
        const root = $(this.parent);
        root.off(".codexauth");
        root.on("change.codexauth", "[data-auth-owner]", (event) => {
            this.switchOwner(String($(event.currentTarget).val() || ""));
        });
        root.on("change.codexauth", "[data-auth-active]", (event) => {
            this.setActive(String($(event.currentTarget).val() || ""));
        });
        root.on("change.codexauth", "[data-auth-codex-mode]", () => {
            this.testSeq.codex = (this.testSeq.codex || 0) + 1;
            this.clearTestResult("codex");
            this.applyCodexMode();
        });
        root.on("click.codexauth", "[data-auth-save]", (event) => {
            event.preventDefault();
            this.save(String($(event.currentTarget).attr("data-auth-save") || ""));
        });
        root.on("click.codexauth", "[data-auth-clear]", (event) => {
            event.preventDefault();
            this.confirmClear(String($(event.currentTarget).attr("data-auth-clear") || ""));
        });
        root.on("click.codexauth", "[data-auth-test]", (event) => {
            event.preventDefault();
            this.test(String($(event.currentTarget).attr("data-auth-test") || ""));
        });
        // The download is a plain GET anchor so the browser handles the zip
        // attachment and the page (and its form state) stays put. A disabled
        // anchor keeps its href for styling, so the click is refused here.
        root.on("click.codexauth", "[data-auth-download]", (event) => {
            const id = String($(event.currentTarget).attr("data-auth-download") || "");
            if (!this.writer || this.busy[id] || this.activeBusy || !this.isConfigured(id)) {
                event.preventDefault();
            }
        });
        root.on("change.codexauth", "[data-auth-file]", (event) => this.readFile(event.currentTarget));
    }

    load() {
        const seq = ++this.seq;
        this.api.status(this.owner, (status) => {
            if (!this.alive || seq !== this.seq) {
                return;
            }
            this.applyStatus(status || {});
        }, (err) => {
            if (!this.alive || seq !== this.seq) {
                return;
            }
            Toast.show("danger", `${I18N.i("codex auth load failed")}: ${V1Api.reason(err || {})}`);
        });
    }

    applyStatus(status) {
        const first = !this.initialized;
        const previous = this.status || {};
        this.status = status || {};
        this.renderStatus(previous, first);
        this.initialized = true;
    }

    setInput(selector, value) {
        const field = this.q(selector);
        if (field.length && document.activeElement !== field[0]) {
            field.val(value == null ? "" : String(value));
        }
    }

    setSelect(selector, value) {
        const select = this.q(selector);
        if (!select.length) {
            return;
        }
        const text = String(value || "");
        if (text && select.find(`option[value="${text}"]`).length === 0) {
            select.append($("<option>").val(text).text(text));
        }
        if (document.activeElement !== select[0]) {
            select.val(text);
        }
    }

    renderStatus(previous = {}, first = false) {
        const active = String(this.status.active || "");
        for (const item of PROVIDERS) {
            const entry = this.status[item.statusKey] || {};
            const old = previous[item.statusKey] || {};
            const configured = !!entry.configured;
            const text = I18N.i(configured ? "configured" : "not configured");
            this.q(`[data-auth-badge="${item.statusKey}"]`)
                .text(text)
                .removeClass("badge-success")
                .addClass("badge-secondary");
            this.q(`[data-auth-method-badge="${item.statusKey}"]`)
                .text(text)
                .removeClass("badge-success")
                .addClass("badge-secondary");
            this.q(`[data-auth-updated="${item.statusKey}"]`)
                .text(entry.updatedAt ? formatTime(entry.updatedAt) : "—");
            this.q(`[data-auth-in-use="${item.id}"]`).toggleClass("d-none", active !== item.id);

            const changed = first || old.updatedAt !== entry.updatedAt ||
                !!old.configured !== !!entry.configured ||
                old.authMode !== entry.authMode;
            if (!this.writer) {
                let summary = `${I18N.i("codex auth model")}: ${entry.model || "—"} · ` +
                    `${I18N.i("codex auth think mode")}: ${entry.reasoningEffort || "—"} · ` +
                    `${I18N.i("codex base url")}: ${entry.baseUrl || "—"}`;
                if (item.kind === "codex") {
                    const mode = entry.authMode === "authjson" ? "codex auth authjson" : "codex auth api key";
                    summary = `${I18N.i("codex auth auth mode")}: ${I18N.i(mode)} · ${summary}`;
                }
                this.q(`[data-auth-summary="${item.id}"]`).text(summary);
                continue;
            }
            if (!changed) {
                continue;
            }
            this.setInput(`[data-auth-base-url="${item.id}"]`, entry.baseUrl || "");
            this.setInput(`[data-auth-model="${item.id}"]`, entry.model || "");
            this.setSelect(`[data-auth-reasoning="${item.id}"]`, entry.reasoningEffort || "high");
            if (item.kind === "codex") {
                const mode = entry.authMode === "authjson" ? "authjson" : "apikey";
                this.q(`[data-auth-codex-mode="${mode}"]`).prop("checked", true);
            }
        }
        if (this.writer) {
            this.applyCodexMode();
        }
        this.syncActiveRadios(active);
        this.updateActions();
    }

    syncActiveRadios(active) {
        $(this.parent).find("[data-auth-active]").each((_, element) => {
            const id = String($(element).val() || "");
            const configured = this.isConfigured(id);
            $(element).prop("checked", id === active);
            $(element).prop("disabled", !this.writer || this.activeBusy || !configured);
        });
    }

    applyCodexMode() {
        const mode = this.codexMode();
        $(this.parent).find("[data-auth-codex-panel]").each((_, element) => {
            $(element).toggleClass("d-none", $(element).attr("data-auth-codex-panel") !== mode);
        });
        this.updateActions();
    }

    // Switching accounts drops everything tied to the previous owner: its
    // form values, secrets, test results, status badges and pending requests.
    // Late callbacks compare the captured owner and are ignored.
    switchOwner(owner) {
        const next = String(owner || "").trim();
        if (!this.canSwitchOwner) {
            return;
        }
        if (!next || next === this.owner) {
            this.q("[data-auth-owner]").val(this.owner);
            return;
        }
        this.owner = next;
        this.seq += 1;
        this.testSeq = {};
        this.busy = {};
        this.activeBusy = false;
        this.initialized = false;
        this.status = {};
        this.clearTestResult("");
        this.resetForms();
        this.updateDownloadHrefs();
        this.resetStatusDisplay();
        this.q("[data-auth-owner]").val(this.owner);
        this.load();
    }

    resetForms() {
        for (const item of PROVIDERS) {
            this.clearSecretFields(item);
            this.q(`[data-auth-base-url="${item.id}"]`).val("");
            this.q(`[data-auth-model="${item.id}"]`).val("");
            this.q(`[data-auth-reasoning="${item.id}"]`).val("high");
        }
        this.q('[data-auth-codex-mode="apikey"]').prop("checked", true);
        this.q('[data-auth-codex-mode="authjson"]').prop("checked", false);
        if (this.writer) {
            this.applyCodexMode();
        }
    }

    // Blank the previous account's badges while the replacement status loads;
    // renderStatus fills the cards once the ?user= response arrives.
    resetStatusDisplay() {
        for (const item of PROVIDERS) {
            this.q(`[data-auth-badge="${item.statusKey}"]`)
                .text("—").removeClass("badge-success").addClass("badge-secondary");
            this.q(`[data-auth-method-badge="${item.statusKey}"]`)
                .text("—").removeClass("badge-success").addClass("badge-secondary");
            this.q(`[data-auth-updated="${item.statusKey}"]`).text("—");
            this.q(`[data-auth-in-use="${item.id}"]`).addClass("d-none");
            this.q(`[data-auth-summary="${item.id}"]`).text("");
        }
        $(this.parent).find("[data-auth-active]").prop("checked", false).prop("disabled", true);
        this.updateActions();
    }

    updateDownloadHrefs() {
        $(this.parent).find(".codex-auth-panel").attr("data-auth-current-owner", this.owner);
        this.q("[data-auth-owner]").attr("data-auth-owner", this.owner);
        for (const item of PROVIDERS) {
            this.q(`[data-auth-download="${item.id}"]`)
                .attr("href", this.api.downloadURL(this.owner, item.id))
                .attr("data-auth-download-owner", this.owner);
        }
    }

    updateActions() {
        for (const item of PROVIDERS) {
            const busy = !!this.busy[item.id] || this.activeBusy;
            const configured = this.isConfigured(item.id);
            this.q(`[data-auth-save="${item.id}"]`).prop("disabled", busy);
            this.q(`[data-auth-clear="${item.id}"]`).prop("disabled", busy || !configured);
            const testable = this.isTestable(item);
            this.q(`[data-auth-test="${item.id}"]`)
                .toggleClass("d-none", !testable)
                .prop("disabled", busy || !testable || !this.writer);
            // Downloading is only meaningful for a stored provider and follows
            // the same per-provider busy flag as save/clear/test/active.
            const downloadDisabled = busy || !configured;
            this.q(`[data-auth-download="${item.id}"]`)
                .toggleClass("disabled", downloadDisabled)
                .attr("aria-disabled", downloadDisabled ? "true" : null)
                .attr("tabindex", downloadDisabled ? "-1" : null);
        }
        this.syncActiveRadios(String(this.status.active || ""));
    }

    save(id) {
        const item = this.provider(id);
        if (!item || this.busy[id] || this.activeBusy) {
            return;
        }
        const mode = item.kind === "codex" ? this.codexMode() : "";
        const configured = this.isConfigured(id);
        let secret;
        if (item.kind === "codex") {
            secret = mode === "authjson"
                ? String(this.q('[data-auth-json="codex"]').val() || "").trim()
                : String(this.q('[data-auth-key="codex"]').val() || "").trim();
        } else {
            secret = String(this.q(`[data-auth-key="${id}"]`).val() || "").trim();
        }
        const storedMode = (this.status[item.statusKey] || {}).authMode || "";
        const keepSecret = configured && (item.kind !== "codex" || storedMode === mode);
        if (!secret && !keepSecret) {
            Toast.show("danger", I18N.i("codex auth required"));
            return;
        }
        const baseURL = item.kind === "codex" && mode === "authjson"
            ? "" : String(this.q(`[data-auth-base-url="${id}"]`).val() || "").trim();
        const model = String(this.q(`[data-auth-model="${id}"]`).val() || "").trim();
        const reasoningEffort = String(this.q(`[data-auth-reasoning="${id}"]`).val() || "").trim();
        let payload;
        if (item.kind === "codex") {
            payload = {authMode: mode, model, reasoningEffort};
            if (mode === "authjson") {
                payload.content = secret;
            } else {
                payload.apiKey = secret;
                payload.baseUrl = baseURL;
            }
        } else {
            payload = {apiKey: secret, baseUrl: baseURL, model, reasoningEffort};
        }
        const owner = this.owner;
        this.clearTestResult(id);
        this.busy[id] = true;
        this.updateActions();
        const done = (status) => this.finish(id, status, "codex auth saved",
            () => this.clearSecretFields(item), owner);
        const fail = (err) => this.failed(id, "codex auth save failed", err, owner);
        switch (id) {
        case "codex":
            this.api.setCodex(owner, payload, done, fail);
            break;
        case "deepseek":
            this.api.setDeepSeek(owner, payload, done, fail);
            break;
        case "codex-lb":
            this.api.setCodexLB(owner, payload, done, fail);
            break;
        }
    }

    test(id) {
        const item = this.provider(id);
        if (!this.writer || !item || this.busy[id] || this.activeBusy || !this.isTestable(item)) {
            return;
        }
        const mode = item.kind === "codex" ? this.codexMode() : "";
        const configured = this.isConfigured(id);
        let key;
        let baseURL;
        if (item.kind === "codex") {
            key = String(this.q('[data-auth-key="codex"]').val() || "").trim();
            baseURL = String(this.q('[data-auth-base-url="codex"]').val() || "").trim();
            const storedMode = (this.status[item.statusKey] || {}).authMode || "";
            if (!key && !(configured && storedMode === "apikey")) {
                Toast.show("danger", I18N.i("codex auth required"));
                return;
            }
        } else {
            key = String(this.q(`[data-auth-key="${id}"]`).val() || "").trim();
            baseURL = String(this.q(`[data-auth-base-url="${id}"]`).val() || "").trim();
            if (!key && !configured) {
                Toast.show("danger", I18N.i("codex auth required"));
                return;
            }
        }
        const model = String(this.q(`[data-auth-model="${id}"]`).val() || "").trim();
        const reasoningEffort = String(this.q(`[data-auth-reasoning="${id}"]`).val() || "").trim();
        const payload = {apiKey: key, baseUrl: baseURL, model, reasoningEffort};
        const owner = this.owner;
        const seq = (this.testSeq[id] || 0) + 1;
        this.testSeq[id] = seq;
        this.busy[id] = true;
        this.clearTestResult(id);
        this.showTestResult(id, "info", I18N.i("testing backend"));
        this.updateActions();
        this.api.test(owner, id, payload, (result) => {
            if (!this.alive || owner !== this.owner) {
                return;
            }
            this.busy[id] = false;
            this.updateActions();
            if (seq !== this.testSeq[id]) {
                return;
            }
            const data = result || {};
            const parts = [I18N.i("backend test success")];
            for (const value of [data.provider, data.model, data.reasoningEffort, data.baseUrl]) {
                if (value) {
                    parts.push(String(value));
                }
            }
            if (data.latencyMs != null) {
                parts.push(`${data.latencyMs}ms`);
            }
            this.showTestResult(id, "success", parts.join(" · "));
        }, (err) => {
            if (!this.alive || owner !== this.owner) {
                return;
            }
            this.busy[id] = false;
            this.updateActions();
            if (seq !== this.testSeq[id]) {
                return;
            }
            this.showTestResult(id, "danger",
                `${I18N.i("backend test failed")}: ${V1Api.reason(err || {})}`);
        });
    }

    showTestResult(id, level, text) {
        this.q(`[data-auth-test-result="${id}"]`)
            .removeClass("d-none alert-success alert-danger alert-info alert-warning")
            .addClass(`alert-${level}`)
            .text(text);
    }

    clearTestResult(id) {
        const selector = id ? `[data-auth-test-result="${id}"]` : "[data-auth-test-result]";
        this.q(selector)
            .addClass("d-none")
            .removeClass("alert-success alert-danger alert-info alert-warning")
            .text("");
    }

    setActive(id) {
        const item = this.provider(id);
        if (!this.writer || !item) {
            return;
        }
        if (this.activeBusy || !this.isConfigured(id)) {
            this.syncActiveRadios(String(this.status.active || ""));
            return;
        }
        const owner = this.owner;
        this.activeBusy = true;
        this.updateActions();
        this.api.setActive(owner, id, (status) => {
            if (!this.alive || owner !== this.owner) {
                return;
            }
            this.activeBusy = false;
            this.applyStatus(status || {});
        }, (err) => {
            if (!this.alive || owner !== this.owner) {
                return;
            }
            this.activeBusy = false;
            this.renderStatus(this.status, false);
            Toast.show("danger",
                `${I18N.i("codex auth default switch failed")}: ${V1Api.reason(err || {})}`);
        });
    }

    confirmClear(id) {
        const item = this.provider(id);
        if (!item) {
            return;
        }
        if (this.busy[id] || this.activeBusy || !this.isConfigured(id)) {
            return;
        }
        const modal = this.q("#codex-auth-confirm");
        if (!this.confirmation) {
            this.confirmation = new ConfirmActionWid({id: `${this.parent} #codex-auth-confirm`});
        }
        const owner = this.owner;
        this.confirmation.setAction("remove", I18N.i(item.label));
        this.confirmation.onsubmit(() => {
            modal.off("hidden.bs.modal.codexauth").one("hidden.bs.modal.codexauth", () => {
                // The owner selector is behind the modal; still refuse to clear
                // if the account changed before the confirmation completed.
                if (this.alive && owner === this.owner) {
                    this.clear(id);
                }
            });
        });
        modal.modal("show");
    }

    clear(id) {
        const item = this.provider(id);
        if (!item || this.busy[id] || this.activeBusy) {
            return;
        }
        const owner = this.owner;
        this.clearTestResult(id);
        this.busy[id] = true;
        this.updateActions();
        const done = (status) => this.finish(id, status, "codex auth cleared",
            () => this.clearSecretFields(item), owner);
        const fail = (err) => this.failed(id, "codex auth clear failed", err, owner);
        switch (id) {
        case "codex":
            this.api.clearCodex(owner, done, fail);
            break;
        case "deepseek":
            this.api.clearDeepSeek(owner, done, fail);
            break;
        case "codex-lb":
            this.api.clearCodexLB(owner, done, fail);
            break;
        }
    }

    clearSecretFields(item) {
        if (!item) {
            return;
        }
        if (item.kind === "codex") {
            this.q('[data-auth-key="codex"]').val("");
            this.q('[data-auth-json="codex"]').val("");
            this.q('[data-auth-file="codex"]').val("");
            return;
        }
        this.q(`[data-auth-key="${item.id}"]`).val("");
    }

    finish(provider, status, message, after, owner) {
        if (!this.alive || (owner !== undefined && owner !== this.owner)) {
            return;
        }
        this.busy[provider] = false;
        this.applyStatus(status || {});
        if (typeof after === "function") {
            after();
        }
        Toast.show("success", I18N.i(message));
    }

    failed(provider, message, err, owner) {
        if (!this.alive || (owner !== undefined && owner !== this.owner)) {
            return;
        }
        this.busy[provider] = false;
        this.updateActions();
        Toast.show("danger", `${I18N.i(message)}: ${V1Api.reason(err || {})}`);
    }

    readFile(input) {
        const file = input.files && input.files[0];
        if (!file) {
            return;
        }
        const owner = this.owner;
        const reader = new FileReader();
        reader.onload = () => {
            // A slow file read must not populate a form that was reset for a
            // different account in the meantime.
            if (!this.alive || owner !== this.owner) {
                return;
            }
            this.q('[data-auth-json="codex"]').val(String(reader.result || ""));
        };
        reader.onerror = () => {
            if (this.alive && owner === this.owner) {
                Toast.show("danger", I18N.i("codex auth file read failed"));
            }
        };
        reader.readAsText(file);
        input.value = "";
    }

    destroy() {
        this.alive = false;
        this.seq = 0;
        $(this.parent).off(".codexauth").empty();
    }
}
