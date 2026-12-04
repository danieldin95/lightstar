import {BridgeApi} from "../api/bridgeapi.js";
import {I18N} from "../lib/i18n.js";
import {Toast} from "../lib/toast.js";
import {Container} from "./container.js";
import {FormModalWid} from "../widget/form/formmodal.js";


// Confirmation dialog for the two destructive bridge actions. It reuses the
// shared form modal so the Bootstrap open/close quirks are handled once.
class BridgeConfirmWid extends FormModalWid {
    // {
    //   id: "#bridgeConfirmModal",
    //   title: "",
    //   message: "",
    //   action: "",
    //   onConfirm: function () {},
    // }
    constructor(props) {
        super({id: props.id});
        this.title = props.title || "";
        this.message = props.message || "";
        this.action = props.action || I18N.i("confirm");
        this.onConfirm = props.onConfirm;
        this.render();
        this.view.find("[data-confirm-title]").text(this.title);
        this.view.find("[data-confirm-message]").text(this.message);
        this.view.find("[data-confirm-action]").text(this.action);
        this.decorateActions();
        this.container().attr("aria-label", this.title);
        this.loading();
        this.onsubmit(this.onConfirm || function () {});
    }

    template() {
        return `
        <div class="modal-dialog modal-dialog-centered model-md" role="document">
        <div class="modal-content">
            <div class="modal-header">
                <h2 class="modal-title h5 text-danger" data-confirm-title></h2>
            </div>
            <div class="modal-body">
                <p class="text-center font-weight-normal mb-0" data-confirm-message></p>
            </div>
            <div class="modal-footer">
                <button name="cancel-btn" type="button" class="btn btn-outline-dark btn-sm"></button>
                <button name="finish-btn" type="button" class="btn btn-outline-danger btn-sm" data-confirm-action></button>
            </div>
        </div>
        </div>`;
    }

    render() {
        super.render();
        this.view.find("[name=cancel-btn]").text(I18N.i("cancel"));
    }
}


export class Bridges {
    // {
    //   parent: "#container",
    // }
    constructor({parent, embedded = false, onCount}) {
        this.embedded = embedded;
        this.onCount = onCount;
        this.api = new BridgeApi({silent: true});
        this.bridges = [];
        this.selected = "";
        this.detailName = "";
        this.filter = "";
        this.detailSeq = 0;
        this.memberDetails = [];
        this.view = $(this.template());
        if (this.embedded) {
            this.view.addClass("is-embedded");
        }
        this.view.find("[data-member-vlan-hint]").text(I18N.i("vlan hint"));
        this.view.find("[data-title]").text(I18N.i("node bridges"));
        this.view.find("[data-description]").text(I18N.i("linux bridges on this host"));
        this.view.find("[data-create-label], [data-create-title]").text(I18N.i("create bridge"));
        this.view.find("[data-submit-label]").text(I18N.i("create bridge"));
        this.view.find("[data-cancel-label]").text(I18N.i("cancel"));
        this.view.find("[data-refresh-label]").text(I18N.i("refresh"));
        this.view.find("[data-list-title]").text(I18N.i("bridges"));
        this.view.find("[data-create-desc]").text(I18N.i("create bridge description"));
        this.view.find("[data-create-name-label]").text(I18N.i("bridge name"));
        this.view.find("[data-create-name-hint]").text(I18N.i("bridge name hint"));
        this.view.find("[data-filter]").attr("placeholder", I18N.i("filter bridges"))
            .attr("aria-label", I18N.i("filter bridges"));
        this.view.find("[data-bridges]").attr("aria-label", I18N.i("bridges"));
        this.list = this.view.find("[data-bridges]");
        this.details = this.view.find("[data-details]");
        this.footer = this.view.find("[data-count]");
        this.footerCard = this.view.find(".card-footer");
        this.grid = this.view.find("[data-grid]");
        this.pageState = this.view.find("[data-page-state]");

        $(parent).empty().append(this.view);
        if (!this.embedded) {
            $(document).attr("title", I18N.i("node bridges") + " - " + (Container.alias() || "LightStar"));
        }

        this.bind();
        this.refresh();
    }

    template() {
        return `
        <section class="card shadow bridge-page" aria-labelledby="linux-bridge-title">
            <div class="card-header">
                <div class="page-head">
                    <span class="page-mark tone-emerald"><i class="bi bi-diagram-3" aria-hidden="true"></i></span>
                    <span class="page-head-text">
                        <span class="page-head-title" id="linux-bridge-title" data-title></span>
                        <span class="page-head-desc" data-description></span>
                    </span>
                </div>
            </div>
            <div class="card-body bridge-body">
                <div class="bridge-toolbar">
                    <button type="button" class="btn btn-outline-info btn-sm" data-create-open data-toggle="modal"
                            data-target="#createBridgeModal">
                        <i class="bi bi-plus-lg" aria-hidden="true"></i><span data-create-label></span>
                    </button>
                    <button type="button" class="btn btn-outline-dark btn-sm" data-refresh>
                        <i class="bi bi-arrow-clockwise" aria-hidden="true" data-refresh-icon></i>
                        <span data-refresh-label></span>
                    </button>
                </div>
                <div class="bridge-grid" data-grid>
                    <div class="bridge-pane bridge-pane-list">
                        <div class="bridge-pane-head">
                            <span class="bridge-pane-title" data-list-title></span>
                            <span class="bridge-pane-count" data-list-count aria-live="polite"></span>
                        </div>
                        <div class="bridge-search">
                            <i class="bi bi-search" aria-hidden="true"></i>
                            <input type="search" class="form-control form-control-sm" data-filter autocomplete="off">
                        </div>
                        <div class="bridge-list" data-bridges role="listbox"></div>
                    </div>
                    <div class="bridge-pane bridge-pane-detail">
                        <div class="bridge-detail" data-details></div>
                    </div>
                </div>
                <div class="bridge-page-state d-none" data-page-state></div>
            </div>
            <div class="card-footer">
                <div class="list-stats" data-count></div>
            </div>
            <div id="createBridgeModal" class="modal fade" tabindex="-1" role="dialog"
                 aria-labelledby="createBridgeTitle" aria-hidden="true">
                <div class="modal-dialog modal-dialog-centered" role="document">
                    <div class="modal-content bridge-modal">
                        <form data-create>
                            <div class="modal-header">
                                <div class="page-head">
                                    <span class="page-mark tone-emerald"><i class="bi bi-diagram-3"
                                                                           aria-hidden="true"></i></span>
                                    <h2 class="modal-title h5" id="createBridgeTitle" data-create-title></h2>
                                </div>
                                <button type="button" class="close" data-dismiss="modal" aria-label="Close">
                                    <span aria-hidden="true">&times;</span>
                                </button>
                            </div>
                            <div class="modal-body">
                                <p class="bridge-modal-desc" data-create-desc></p>
                                <label class="bridge-field-label" for="node-bridge-name"
                                       data-create-name-label></label>
                                <input id="node-bridge-name" class="form-control form-control-sm" required
                                       maxlength="15" pattern="[A-Za-z0-9_][A-Za-z0-9_.-]{0,14}"
                                       autocomplete="off" placeholder="br0" aria-describedby="bridge-name-hint">
                                <p class="bridge-field-hint" id="bridge-name-hint" data-create-name-hint></p>
                                <div class="alert alert-danger bridge-modal-error" role="alert"
                                     data-create-error></div>
                            </div>
                            <div class="modal-footer">
                                <button type="button" class="btn btn-outline-dark btn-sm" data-dismiss="modal">
                                    <i class="bi bi-x-lg" aria-hidden="true"></i><span data-cancel-label></span>
                                </button>
                                <button type="submit" class="btn btn-outline-info btn-sm" data-submit>
                                    <i class="bi bi-plus-lg" aria-hidden="true"></i><span data-submit-label></span>
                                </button>
                            </div>
                        </form>
                    </div>
                </div>
            </div>
            <div id="bridgeMemberDetailModal" class="modal fade" tabindex="-1" role="dialog"
                 aria-labelledby="bridgeMemberDetailTitle" aria-hidden="true">
                <div class="modal-dialog modal-dialog-centered" role="document">
                    <div class="modal-content bridge-modal">
                        <div class="modal-header">
                            <div class="page-head">
                                <span class="page-mark tone-sky"><i class="bi bi-hdd-network"
                                                                   aria-hidden="true"></i></span>
                                <h2 class="modal-title h5" id="bridgeMemberDetailTitle">${I18N.i("member details")}</h2>
                            </div>
                            <button type="button" class="close" data-dismiss="modal"
                                    aria-label="${I18N.i("close")}">
                                <span aria-hidden="true">&times;</span>
                            </button>
                        </div>
                        <div class="modal-body">
                            <dl class="bridge-member-detail" data-member-detail-body></dl>
                        </div>
                        <div class="modal-footer">
                            <button type="button" class="btn btn-outline-dark btn-sm" data-dismiss="modal">
                                <i class="bi bi-x-lg" aria-hidden="true"></i>${I18N.i("close")}
                            </button>
                        </div>
                    </div>
                </div>
            </div>
            <div id="bridgeMemberModal" class="modal fade" tabindex="-1" role="dialog"
                 aria-labelledby="bridgeMemberTitle" aria-hidden="true">
                <div class="modal-dialog modal-dialog-centered" role="document">
                    <div class="modal-content bridge-modal">
                        <form data-member-form>
                            <div class="modal-header">
                                <div class="page-head">
                                    <span class="page-mark tone-emerald"><i class="bi bi-plus-lg"
                                                                           aria-hidden="true"></i></span>
                                    <h2 class="modal-title h5" id="bridgeMemberTitle">${I18N.i("add member")}</h2>
                                </div>
                                <button type="button" class="close" data-dismiss="modal"
                                        aria-label="${I18N.i("close")}">
                                    <span aria-hidden="true">&times;</span>
                                </button>
                            </div>
                            <div class="modal-body">
                                <p class="bridge-modal-desc">${I18N.i("available interfaces hint")}</p>
                                <div class="form-group">
                                    <label class="bridge-field-label" for="bridge-member-interface">${I18N.i("interface")}</label>
                                    <select id="bridge-member-interface" name="interface"
                                            class="form-control form-control-sm" required></select>
                                </div>
                                <div class="form-group">
                                    <label class="bridge-field-label" for="bridge-member-vlan">${I18N.i("vlan")}</label>
                                    <input id="bridge-member-vlan" name="vlan" type="number" min="0" max="4094"
                                           step="1" value="0" class="form-control form-control-sm">
                                </div>
                                <p class="bridge-field-hint" data-member-vlan-hint></p>
                                <div class="alert alert-danger bridge-modal-error" role="alert"
                                     data-member-error></div>
                            </div>
                            <div class="modal-footer">
                                <button type="button" class="btn btn-outline-dark btn-sm" data-dismiss="modal">
                                    <i class="bi bi-x-lg" aria-hidden="true"></i>${I18N.i("cancel")}
                                </button>
                                <button type="submit" class="btn btn-outline-info btn-sm" data-member-submit>
                                    <i class="bi bi-plus-lg" aria-hidden="true"></i>${I18N.i("add member")}
                                </button>
                            </div>
                        </form>
                    </div>
                </div>
            </div>
            <div id="bridgeVxlanModal" class="modal fade" tabindex="-1" role="dialog"
                 aria-labelledby="bridgeVxlanTitle" aria-hidden="true">
                <div class="modal-dialog modal-dialog-centered" role="document">
                    <div class="modal-content bridge-modal">
                        <form data-vxlan-form>
                            <div class="modal-header">
                                <div class="page-head">
                                    <span class="page-mark tone-sky"><i class="bi bi-diagram-2"
                                                                       aria-hidden="true"></i></span>
                                    <h2 class="modal-title h5" id="bridgeVxlanTitle">${I18N.i("add vxlan interface")}</h2>
                                </div>
                                <button type="button" class="close" data-dismiss="modal"
                                        aria-label="${I18N.i("close")}">
                                    <span aria-hidden="true">&times;</span>
                                </button>
                            </div>
                            <div class="modal-body">
                                <p class="bridge-modal-desc">${I18N.i("vxlan hint")}</p>
                                <div class="bridge-vxlan-grid">
                                    <div class="bridge-field">
                                        <label class="bridge-field-label" for="bridge-vxlan-name">${I18N.i("vxlan name")}</label>
                                        <input id="bridge-vxlan-name" name="name" class="form-control form-control-sm"
                                               maxlength="15" pattern="[A-Za-z0-9_][A-Za-z0-9_.-]{0,14}"
                                               autocomplete="off" placeholder="vxlan100">
                                    </div>
                                    <div class="bridge-field">
                                        <label class="bridge-field-label" for="bridge-vxlan-vni">${I18N.i("vni")}</label>
                                        <input id="bridge-vxlan-vni" name="vni" type="number" required
                                               min="1" max="16777215" step="1" class="form-control form-control-sm">
                                    </div>
                                    <div class="bridge-field">
                                        <label class="bridge-field-label" for="bridge-vxlan-remote">${I18N.i("remote ip")}</label>
                                        <input id="bridge-vxlan-remote" name="remote" class="form-control form-control-sm"
                                               required autocomplete="off" placeholder="192.0.2.1">
                                    </div>
                                    <div class="bridge-field">
                                        <label class="bridge-field-label" for="bridge-vxlan-local">${I18N.i("local ip")}</label>
                                        <input id="bridge-vxlan-local" name="local" class="form-control form-control-sm"
                                               autocomplete="off" placeholder="192.0.2.2">
                                    </div>
                                    <div class="bridge-field">
                                        <label class="bridge-field-label" for="bridge-vxlan-port">${I18N.i("destination port")}</label>
                                        <input id="bridge-vxlan-port" name="port" type="number" required
                                               min="1" max="65535" step="1" value="4789"
                                               class="form-control form-control-sm">
                                    </div>
                                </div>
                                <p class="bridge-field-hint">${I18N.i("vxlan name hint")}</p>
                                <div class="alert alert-danger bridge-modal-error" role="alert"
                                     data-vxlan-error></div>
                            </div>
                            <div class="modal-footer">
                                <button type="button" class="btn btn-outline-dark btn-sm" data-dismiss="modal">
                                    <i class="bi bi-x-lg" aria-hidden="true"></i>${I18N.i("cancel")}
                                </button>
                                <button type="submit" class="btn btn-outline-info btn-sm" data-vxlan-submit>
                                    <i class="bi bi-plus-lg" aria-hidden="true"></i>${I18N.i("add vxlan")}
                                </button>
                            </div>
                        </form>
                    </div>
                </div>
            </div>
            <div id="bridgeConfirmModal" class="modal fade" tabindex="-1" role="dialog"
                 aria-hidden="true"></div>
        </section>`;
    }

    bind() {
        this.view.find("[data-refresh]").on("click", () => this.refresh());
        this.view.find("[data-filter]").on("input", (event) => {
            this.filter = String(event.target.value || "").trim().toLowerCase();
            this.renderList();
            this.followFilter();
        });
        this.list.on("click", ".bridge-item", (event) => {
            this.select($(event.currentTarget).attr("data-bridge"));
        });
        this.list.on("keydown", ".bridge-item", (event) => this.navigate(event));
        this.view.on("click", "[data-empty-create]", () => this.openCreate());
        this.list.on("click", "[data-filter-clear]", () => this.clearFilter());
        this.view.on("click", "[data-retry]", () => this.refresh());
        this.view.find("[data-create]").on("submit", (event) => this.create(event));
        this.view.find("#createBridgeModal")
            .on("shown.bs.modal", () => this.view.find("#node-bridge-name").trigger("focus"))
            .on("hidden.bs.modal", () => this.resetCreate());
        this.view.find("[data-member-form]").on("submit", (event) => this.createMember(event));
        this.view.find("#bridgeMemberModal")
            .on("shown.bs.modal", () => this.view.find("#bridge-member-interface").trigger("focus"))
            .on("hidden.bs.modal", () => this.resetMember());
        this.view.find("[data-vxlan-form]").on("submit", (event) => this.createVxlan(event));
        this.view.find("#bridgeVxlanModal")
            .on("shown.bs.modal", () => this.view.find("#bridge-vxlan-vni").trigger("focus"))
            .on("hidden.bs.modal", () => this.resetVxlan());
    }

    // ---- list ---------------------------------------------------------

    refresh(select = this.selected) {
        const initial = this.bridges.length === 0;
        this.setBusy(true);
        if (initial) {
            this.setPageState(null);
            this.renderListLoading();
            this.renderDetailLoading();
        }
        this.api.list(({resp}) => {
            const bridges = (Array.isArray(resp) ? resp : []).filter((bridge) => bridge && bridge.node);
            this.bridges = bridges;
            if (this.onCount) {
                this.onCount(bridges.length);
            }
            if (select && bridges.some((bridge) => bridge.name === select)) {
                this.selected = select;
            } else if (!bridges.some((bridge) => bridge.name === this.selected)) {
                this.selected = bridges.length > 0 ? bridges[0].name : "";
            }
            this.renderList();
            this.renderFooter();
            this.footerCard.removeClass("d-none");
            this.setBusy(false);
            if (this.selected) {
                this.showDetails(this.selected, {silent: !initial && this.detailName === this.selected});
            } else {
                this.renderDetailPlaceholder();
            }
        }, (error) => {
            this.setBusy(false);
            this.selected = "";
            this.detailName = "";
            this.setPageState(this.emptyView("bi-exclamation-triangle", I18N.i("load bridges failed"),
                this.errorText(error), {retry: true}));
            this.footer.empty();
            this.footerCard.addClass("d-none");
        });
    }

    filtered() {
        if (!this.filter) {
            return this.bridges;
        }
        return this.bridges.filter((bridge) => {
            const haystack = [bridge.name, bridge.network || ""]
                .concat(bridge.members || [])
                .join(" ")
                .toLowerCase();
            return haystack.includes(this.filter);
        });
    }

    renderList() {
        const matches = this.filtered();
        this.list.removeAttr("aria-busy");
        if (this.bridges.length === 0) {
            this.list.empty();
            this.view.find("[data-list-count]").text("0");
            this.setPageState(this.emptyView("bi-diagram-3", I18N.i("no node bridges"),
                I18N.i("create bridge description"), {create: true}));
            return;
        }
        this.setPageState(null);
        this.list.empty();
        this.view.find("[data-list-count]").text(this.filter
            ? `${matches.length} / ${this.bridges.length}`
            : String(this.bridges.length));

        if (matches.length === 0) {
            this.list.append(this.emptyView("bi-search", I18N.i("no bridges match the filter"), "",
                {clear: true}));
            return;
        }
        for (const bridge of matches) {
            this.list.append(this.itemView(bridge));
        }
    }

    // When the filter hides the current bridge, follow the list so the detail
    // pane always describes one of the visible rows.
    followFilter() {
        const matches = this.filtered();
        if (matches.length === 0 || matches.some((bridge) => bridge.name === this.selected)) {
            return;
        }
        this.select(matches[0].name);
    }

    setPageState(view) {
        this.grid.toggleClass("d-none", Boolean(view));
        this.pageState.toggleClass("d-none", !view).empty();
        if (view) {
            this.pageState.append(view);
        }
    }

    itemView(bridge) {
        const members = bridge.members || [];
        const active = bridge.name === this.selected;
        const item = $("<button>")
            .attr({
                type: "button",
                role: "option",
                "aria-selected": String(active),
                "data-bridge": bridge.name,
                title: bridge.name + (bridge.network ? " · " + bridge.network : ""),
            })
            .addClass("bridge-item")
            .toggleClass("is-active", active);
        item.append($("<span>").addClass("bridge-item-mark")
            .append($("<i>").addClass("bi bi-diagram-3").attr("aria-hidden", "true")));
        const main = $("<span>").addClass("bridge-item-main");
        main.append($("<span>").addClass("bridge-item-name").text(bridge.name));
        const meta = $("<span>").addClass("bridge-item-meta");
        meta.append(this.networkTag(bridge));
        main.append(meta);
        item.append(main);
        item.append($("<span>").addClass("bridge-item-count")
            .toggleClass("is-empty", members.length === 0)
            .attr("aria-label", I18N.i("members") + " " + members.length)
            .text(String(members.length)));
        item.append($("<i>").addClass("bi bi-chevron-right bridge-item-arrow").attr("aria-hidden", "true"));
        return item;
    }

    networkTag(bridge) {
        if (bridge.network) {
            return $("<span>").addClass("bridge-tag")
                .attr("title", I18N.i("network") + ": " + bridge.network)
                .append($("<i>").addClass("bi bi-diagram-3").attr("aria-hidden", "true"))
                .append($("<span>").text(bridge.network));
        }
        return $("<span>").addClass("bridge-tag is-host").text(I18N.i("host only"));
    }

    select(name) {
        if (!name) {
            return;
        }
        if (this.selected === name) {
            return;
        }
        this.selected = name;
        this.list.find(".bridge-item").each(function () {
            const active = $(this).attr("data-bridge") === name;
            $(this).toggleClass("is-active", active).attr("aria-selected", String(active));
        });
        this.showDetails(name);
    }

    navigate(event) {
        const keys = ["ArrowDown", "ArrowUp", "Home", "End"];
        if (!keys.includes(event.key)) {
            return;
        }
        const items = this.list.find(".bridge-item");
        if (items.length === 0) {
            return;
        }
        event.preventDefault();
        let index = items.index(event.currentTarget);
        if (event.key === "ArrowDown") {
            index = Math.min(index + 1, items.length - 1);
        } else if (event.key === "ArrowUp") {
            index = Math.max(index - 1, 0);
        } else if (event.key === "Home") {
            index = 0;
        } else {
            index = items.length - 1;
        }
        items.eq(index).trigger("focus");
    }

    clearFilter() {
        this.filter = "";
        this.view.find("[data-filter]").val("").trigger("focus");
        this.renderList();
    }

    renderListLoading() {
        this.list.empty().attr("aria-busy", "true");
        const holder = $("<div>").addClass("bridge-skeleton-list");
        for (let i = 0; i < 4; i++) {
            holder.append($("<div>").addClass("bridge-skeleton"));
        }
        this.list.append(holder);
    }

    emptyView(icon, title, text, actions = {}) {
        const view = $("<div>").addClass("bridge-empty");
        view.append($("<span>").addClass("bridge-empty-icon")
            .append($("<i>").addClass("bi " + icon).attr("aria-hidden", "true")));
        view.append($("<p>").addClass("bridge-empty-title").text(title));
        if (text) {
            view.append($("<p>").addClass("bridge-empty-text").text(text));
        }
        if (actions.create) {
            view.append($("<button>").attr("type", "button").addClass("btn btn-outline-info btn-sm")
                .attr("data-empty-create", "")
                .text(I18N.i("create bridge")));
        }
        if (actions.clear) {
            view.append($("<button>").attr("type", "button").addClass("btn btn-outline-dark btn-sm")
                .text(I18N.i("clear filter"))
                .on("click", () => this.clearFilter()));
        }
        if (actions.retry) {
            view.append($("<button>").attr("type", "button").addClass("btn btn-outline-dark btn-sm")
                .attr("data-retry", "")
                .text(I18N.i("refresh")));
        }
        return view;
    }

    renderFooter() {
        const members = this.bridges.reduce((sum, bridge) => sum + (bridge.members || []).length, 0);
        const bound = this.bridges.filter((bridge) => bridge.network).length;
        this.footer.empty();
        const stat = (value, label) => {
            const item = $("<span>").addClass("list-stat");
            item.append($("<b>").text(String(value)));
            item.append($("<span>").addClass("k").text(label));
            return item;
        };
        this.footer.append(stat(this.bridges.length, I18N.i("bridges")));
        this.footer.append($("<span>").addClass("list-stat-sep"));
        this.footer.append(stat(members, I18N.i("members")));
        this.footer.append($("<span>").addClass("list-stat-sep"));
        this.footer.append(stat(bound, I18N.i("bound to networks")));
    }

    setBusy(busy) {
        this.view.attr("aria-busy", String(busy));
        this.view.find("[data-refresh]").prop("disabled", busy);
        this.view.find("[data-refresh-icon]").toggleClass("is-spinning", busy);
    }

    // ---- detail -------------------------------------------------------

    showDetails(name, options = {}) {
        const seq = ++this.detailSeq;
        if (!options.silent || this.detailName !== name) {
            this.renderDetailLoading();
        }
        $.GET(this.api.url(encodeURIComponent(name)), {}, ({bridge, available, memberDetails, fdb, fdbError}) => {
            if (seq !== this.detailSeq) {
                return;
            }
            this.memberDetails = Array.isArray(memberDetails) ? memberDetails : [];
            const ports = Array.isArray(available) ? available : [];
            const entries = Array.isArray(fdb) ? fdb : [];
            this.renderDetail(bridge || {name, members: []}, ports, entries, fdbError || "");
        }).fail((error) => {
            if (seq !== this.detailSeq) {
                return;
            }
            this.detailName = "";
            this.renderDetailError(error);
        });
    }

    renderDetail(bridge, available, fdb, fdbError) {
        const members = bridge.members || [];
        this.detailName = bridge.name;
        this.bridgeSTP = Boolean(bridge.stp);
        this.details.removeAttr("aria-busy").empty();
        this.details.append(this.detailHead(bridge, members, available), this.detailMetrics(bridge, available),
            this.detailMembers(bridge, members), this.detailFDB(fdb, fdbError));
    }

    detailHead(bridge, members, available) {
        const head = $("<div>").addClass("bridge-detail-head");
        head.append($("<span>").addClass("bridge-detail-mark")
            .append($("<i>").addClass("bi bi-diagram-3").attr("aria-hidden", "true")));
        const id = $("<div>").addClass("bridge-detail-id");
        id.append($("<h2>").addClass("bridge-detail-name").text(bridge.name));
        const tags = $("<div>").addClass("bridge-detail-tags");
        tags.append($("<span>").addClass("bridge-tag is-type").text(I18N.i("linux bridge")));
        tags.append(this.networkTag(bridge));
        id.append(tags);
        head.append(id);

        // The API refuses both cases, so do not offer the action at all.
        let blocked = "";
        if (bridge.network) {
            blocked = I18N.i("bridge belongs to network");
        } else if (members.length > 0) {
            blocked = I18N.i("remove members first");
        }
        const actions = $("<div>").addClass("bridge-detail-actions");
        const member = $("<button>").attr("type", "button").addClass("btn btn-outline-info btn-sm")
            .prop("disabled", available.length === 0)
            .attr("title", available.length === 0 ? I18N.i("no available interfaces") : I18N.i("add member"))
            .append($("<i>").addClass("bi bi-plus-lg").attr("aria-hidden", "true"))
            .append($("<span>").text(I18N.i("add member")))
            .on("click", () => this.openMember(bridge, available));
        const vxlan = $("<button>").attr("type", "button").addClass("btn btn-outline-info btn-sm")
            .append($("<i>").addClass("bi bi-diagram-2").attr("aria-hidden", "true"))
            .append($("<span>").text(I18N.i("add vxlan")))
            .on("click", () => this.openVxlan(bridge));
        const stp = $("<button>").attr("type", "button").addClass("btn btn-outline-dark btn-sm")
            .append($("<i>").addClass("bi bi-arrow-repeat").attr("aria-hidden", "true"))
            .append($("<span>").text(bridge.stp ? I18N.i("disable stp") : I18N.i("enable stp")))
            .on("click", () => this.setSTP(bridge, !bridge.stp));
        const remove = $("<button>").attr("type", "button")
            .addClass("btn btn-outline-danger btn-sm")
            .prop("disabled", Boolean(blocked))
            .attr("title", blocked || I18N.i("delete bridge"))
            .append($("<i>").addClass("bi bi-trash").attr("aria-hidden", "true"))
            .append($("<span>").text(I18N.i("delete bridge")))
            .on("click", () => this.confirmDelete(bridge));
        actions.append(member, vxlan, stp, remove);
        head.append(actions);
        return head;
    }

    detailMetrics(bridge, available) {
        const metrics = $("<div>").addClass("res-metrics bridge-metrics");
        const metric = (label, value) => {
            const tile = $("<div>").addClass("res-metric bridge-metric");
            tile.append($("<span>").addClass("res-metric-label").text(label));
            tile.append($("<span>").addClass("res-metric-value").attr("title", value).text(value));
            return tile;
        };
        metrics.append(metric(I18N.i("members"), String((bridge.members || []).length)));
        metrics.append(metric(I18N.i("network"), bridge.network || I18N.i("host only")));
        metrics.append(metric(I18N.i("available interfaces"), String(available.length)));
        metrics.append(metric(I18N.i("stp"), bridge.stp ? I18N.i("enabled") : I18N.i("disabled")));
        return metrics;
    }

    detailMembers(bridge, members) {
        const section = $("<div>").addClass("bridge-section");
        const head = $("<div>").addClass("bridge-section-head");
        head.append($("<h3>").addClass("bridge-section-title")
            .append($("<span>").text(I18N.i("members")))
            .append($("<span>").addClass("bridge-count").text(String(members.length))));
        section.append(head);

        if (members.length === 0) {
            section.append($("<div>").addClass("bridge-members-empty")
                .append($("<i>").addClass("bi bi-plug").attr("aria-hidden", "true"))
                .append($("<span>").text(I18N.i("no bridge members"))));
            return section;
        }

        const wrap = $("<div>").addClass("bridge-member-table-wrap card-body-tbl");
        const table = $("<table>").addClass("table table-striped bridge-member-table");
        const headRow = $("<tr>");
        for (const label of ["interface", "type", "stp", "mac", "link", "admin state", ""]) {
            headRow.append($("<th>").attr("scope", "col").text(label ? I18N.i(label) : ""));
        }
        table.append($("<thead>").append(headRow));
        const body = $("<tbody>");
        for (const member of members) {
            body.append(this.memberRow(bridge, member));
        }
        table.append(body);
        wrap.append(table);
        section.append(wrap);
        return section;
    }

    memberType(detail) {
        if (!detail.kind) {
            return I18N.i("physical");
        }
        if (detail.kind === "vlan") {
            return "VLAN";
        }
        if (detail.kind === "vxlan") {
            return "VXLAN";
        }
        return detail.kind;
    }

    memberRow(bridge, member) {
        const detail = (this.memberDetails || []).find((item) => item.name === member) || {};
        const row = $("<tr>").attr("title", I18N.i("member details"))
            .on("click", () => this.showMemberDetail(member));
        const name = $("<button>").attr({
            type: "button",
            title: I18N.i("member details"),
        }).addClass("bridge-member-name")
            .append($("<i>").addClass("bi bi-hdd-network").attr("aria-hidden", "true"))
            .append($("<span>").text(member))
            .on("click", (event) => {
                event.stopPropagation();
                this.showMemberDetail(member);
            });
        row.append($("<td>").addClass("bridge-member-interface").append(name));
        row.append($("<td>").addClass("bridge-member-type").text(this.memberType(detail)));

        const stp = $("<td>").addClass("bridge-member-stp-cell");
        if (bridge.stp && detail.stpState) {
            stp.append($("<span>").addClass("bridge-member-stp is-" + detail.stpState)
                .text(I18N.i(detail.stpState)));
        } else {
            stp.text("—");
        }
        row.append(stp);
        row.append($("<td>").addClass("bridge-member-mac").text(detail.mac || "—"));
        row.append($("<td>").addClass("bridge-member-link")
            .addClass(detail.linkUp ? "is-up" : "is-down")
            .text(I18N.i(detail.linkUp ? "up" : "down")));
        row.append($("<td>").addClass("bridge-member-admin")
            .addClass(detail.state === "up" ? "is-up" : "is-down")
            .text(I18N.i(detail.state || "unknown")));
        row.append($("<td>").addClass("bridge-member-actions")
            .append($("<button>").attr({
                type: "button",
                title: I18N.i("remove member"),
                "aria-label": I18N.i("remove member") + " " + member,
            }).addClass("bridge-member-remove")
                .append($("<i>").addClass("bi bi-x").attr("aria-hidden", "true"))
                .on("click", (event) => {
                    event.stopPropagation();
                    this.confirmRemoveMember(bridge, member);
                })));
        return row;
    }

    showMemberDetail(name) {
        const detail = (this.memberDetails || []).find((item) => item.name === name) || {name};
        const body = this.view.find("[data-member-detail-body]").empty();
        const add = (label, value, mono) => {
            if (value === undefined || value === null || value === "") {
                return;
            }
            body.append($("<dt>").text(label));
            const item = $("<dd>").text(String(value));
            if (mono) {
                item.addClass("is-mono");
            }
            body.append(item);
        };
        add(I18N.i("name"), detail.name || name, true);
        add(I18N.i("type"), this.memberType(detail));
        if (this.bridgeSTP && detail.stpState) {
            add(I18N.i("stp state"), I18N.i(detail.stpState));
        }
        add(I18N.i("admin state"), I18N.i(detail.state || "unknown"));
        add(I18N.i("link"), I18N.i(detail.linkUp ? "up" : "down"));
        add(I18N.i("mac"), detail.mac, true);
        add(I18N.i("mtu"), detail.mtu);
        add(I18N.i("master"), detail.master, true);
        add(I18N.i("parent"), detail.parent, true);
        add(I18N.i("vlan id"), detail.vlan);
        add(I18N.i("vni"), detail.vni);
        add(I18N.i("remote ip"), detail.remote, true);
        add(I18N.i("local ip"), detail.local, true);
        add(I18N.i("destination port"), detail.port);
        const addresses = Array.isArray(detail.addresses) && detail.addresses.length
            ? detail.addresses.join(", ") : I18N.i("none");
        add(I18N.i("addresses"), addresses, true);
        $("#bridgeMemberDetailModal").modal("show");
    }

    detailFDB(fdb, fdbError) {
        const section = $("<div>").addClass("bridge-section");
        const head = $("<div>").addClass("bridge-fdb-toolbar");
        const title = $("<h3>").addClass("bridge-section-title")
            .append($("<span>").text(I18N.i("forwarding database")));
        const count = $("<span>").addClass("bridge-count").text(String(fdb.length));
        title.append(count);
        head.append(title);
        section.append(head);

        if (fdbError) {
            section.append($("<div>").addClass("bridge-fdb-empty")
                .attr("title", fdbError)
                .append($("<i>").addClass("bi bi-exclamation-triangle").attr("aria-hidden", "true"))
                .append($("<span>").text(I18N.i("fdb load failed"))));
            return section;
        }
        if (fdb.length === 0) {
            section.append($("<div>").addClass("bridge-fdb-empty")
                .append($("<i>").addClass("bi bi-diagram-2").attr("aria-hidden", "true"))
                .append($("<span>").text(I18N.i("fdb empty"))));
            return section;
        }

        const search = $("<div>").addClass("bridge-fdb-search")
            .append($("<i>").addClass("bi bi-search").attr("aria-hidden", "true"))
            .append($("<input>").attr({
                type: "search",
                placeholder: I18N.i("filter fdb"),
                "aria-label": I18N.i("filter fdb"),
                autocomplete: "off",
            }).addClass("form-control form-control-sm"));
        head.append(search);

        const wrap = $("<div>").addClass("bridge-fdb-wrap card-body-tbl");
        const table = $("<table>").addClass("table table-striped bridge-fdb")
            .attr("aria-label", I18N.i("forwarding database"));
        const headRow = $("<tr>");
        for (const label of ["port no", "interface", "mac", "is local", "ageing timer"]) {
            headRow.append($("<th>").attr("scope", "col").text(I18N.i(label)));
        }
        table.append($("<thead>").append(headRow));
        const body = $("<tbody>");
        const rows = [];
        for (const entry of fdb) {
            const ageing = Number(entry.ageing || 0).toFixed(2);
            const local = entry.local ? I18N.i("yes") : I18N.i("no");
            const row = $("<tr>");
            row.append($("<td>").addClass("bridge-fdb-portno").text(String(entry.portNo)));
            row.append($("<td>").addClass("bridge-fdb-port").text(entry.port || "—"));
            row.append($("<td>").addClass("bridge-fdb-mac").text(entry.mac || "—"));
            row.append($("<td>").addClass("bridge-fdb-local").text(local));
            row.append($("<td>").addClass("bridge-fdb-ageing").text(ageing));
            row.attr("data-fdb-search", [
                entry.portNo, entry.port || "", entry.mac || "",
                entry.local ? "yes local" : "no", ageing,
            ].join(" ").toLowerCase());
            body.append(row);
            rows.push(row);
        }
        const noMatch = $("<tr>").addClass("bridge-fdb-no-match d-none")
            .append($("<td>").attr("colspan", "5").text(I18N.i("no fdb match")));
        body.append(noMatch);
        table.append(body);
        wrap.append(table);
        section.append(wrap);

        search.find("input").on("input", (event) => {
            const needle = String(event.target.value || "").trim().toLowerCase();
            let shown = 0;
            for (const row of rows) {
                const match = !needle || String(row.attr("data-fdb-search") || "").includes(needle);
                row.toggleClass("d-none", !match);
                if (match) {
                    shown++;
                }
            }
            count.text(String(shown));
            noMatch.toggleClass("d-none", shown > 0);
        });
        return section;
    }

    renderDetailPlaceholder() {
        this.detailSeq++;
        this.detailName = "";
        this.details.removeAttr("aria-busy").empty().append(
            this.emptyView("bi-diagram-3", I18N.i("select a bridge"),
                I18N.i("select a bridge to inspect its members")));
    }

    renderDetailLoading() {
        this.detailName = "";
        this.details.empty().attr("aria-busy", "true");
        const holder = $("<div>").addClass("bridge-detail-skeleton");
        holder.append($("<div>").addClass("bridge-skeleton is-name"));
        holder.append($("<div>").addClass("bridge-skeleton is-tags"));
        holder.append($("<div>").addClass("bridge-skeleton is-metrics"));
        holder.append($("<div>").addClass("bridge-skeleton is-members"));
        this.details.append(holder);
    }

    renderDetailError(error) {
        this.details.removeAttr("aria-busy").empty();
        this.details.append(this.emptyView("bi-exclamation-triangle", I18N.i("load bridges failed"),
            this.errorText(error), {retry: true}));
    }

    // ---- actions ------------------------------------------------------

    create(event) {
        event.preventDefault();
        const input = this.view.find("#node-bridge-name");
        const name = String(input.val() || "").trim();
        const error = this.view.find("[data-create-error]").removeClass("is-visible").text("");
        const submit = this.view.find("[data-submit]").prop("disabled", true);
        input.removeClass("is-invalid");
        $.ajax({
            url: this.api.url(),
            method: "POST",
            data: JSON.stringify({name}),
            contentType: "application/json",
        }).done(() => {
            this.view.find("#createBridgeModal").modal("hide");
            input.val("");
            Toast.show("success", I18N.i("bridge operation complete"));
            this.refresh(name);
        }).fail((err) => {
            input.addClass("is-invalid");
            error.text(this.errorText(err)).addClass("is-visible");
        }).always(() => submit.prop("disabled", false));
    }

    resetCreate() {
        this.view.find("#node-bridge-name").val("").removeClass("is-invalid");
        this.view.find("[data-create-error]").removeClass("is-visible").text("");
    }

    openMember(bridge, available) {
        this.memberBridge = bridge.name;
        this.resetMember();
        const select = this.view.find("#bridge-member-interface");
        const submit = this.view.find("[data-member-submit]");
        select.empty();
        if (available.length === 0) {
            select.append(new Option(I18N.i("no available interfaces"), ""));
            select.prop("disabled", true);
            submit.prop("disabled", true);
            this.memberError(I18N.i("no available interfaces"));
        } else {
            for (const port of available) {
                select.append(new Option(port, port));
            }
            select.prop("disabled", false);
            submit.prop("disabled", false);
        }
        $("#bridgeMemberModal").modal("show");
    }

    resetMember() {
        const form = this.view.find("[data-member-form]")[0];
        if (form) {
            form.reset();
        }
        this.view.find("#bridge-member-vlan").val("0");
        this.view.find("[data-member-error]").removeClass("is-visible").text("");
        this.view.find("[data-member-submit]").prop("disabled", false);
        this.view.find("#bridge-member-interface").prop("disabled", false);
    }

    memberError(message) {
        this.view.find("[data-member-error]").text(message).addClass("is-visible");
    }

    createMember(event) {
        event.preventDefault();
        const bridge = this.memberBridge || this.detailName;
        const form = this.view.find("[data-member-form]");
        const iface = String(form.find("[name='interface']").val() || "");
        const vlan = Number(String(form.find("[name='vlan']").val() || "0").trim());
        if (!iface) {
            this.memberError(I18N.i("no available interfaces"));
            return;
        }
        if (!Number.isInteger(vlan) || vlan < 0 || vlan > 4094) {
            this.memberError(I18N.i("invalid vlan id"));
            return;
        }
        if (!bridge) {
            return;
        }
        this.view.find("[data-member-error]").removeClass("is-visible").text("");
        const submit = form.find("[data-member-submit]").prop("disabled", true);
        $.ajax({
            url: this.api.url(encodeURIComponent(bridge) + "/vlan"),
            method: "POST",
            data: JSON.stringify({parent: iface, vlan}),
            contentType: "application/json",
        }).done(() => {
            $("#bridgeMemberModal").modal("hide");
            this.memberBridge = "";
            Toast.show("success", I18N.i("bridge operation complete"));
            this.refresh(bridge);
        }).fail((error) => {
            this.memberError(this.errorText(error));
        }).always(() => submit.prop("disabled", false));
    }

    openVxlan(bridge) {
        this.vxlanBridge = bridge.name;
        this.resetVxlan();
        $("#bridgeVxlanModal").modal("show");
    }

    resetVxlan() {
        const form = this.view.find("[data-vxlan-form]")[0];
        if (form) {
            form.reset();
        }
        this.view.find("#bridge-vxlan-port").val("4789");
        this.view.find("[data-vxlan-error]").removeClass("is-visible").text("");
        this.view.find("[data-vxlan-submit]").prop("disabled", false);
    }

    vxlanError(message) {
        this.view.find("[data-vxlan-error]").text(message).addClass("is-visible");
    }

    createVxlan(event) {
        event.preventDefault();
        const bridge = this.vxlanBridge || this.detailName;
        const form = this.view.find("[data-vxlan-form]");
        const name = String(form.find("[name='name']").val() || "").trim();
        const vni = Number(String(form.find("[name='vni']").val() || "").trim());
        const remote = String(form.find("[name='remote']").val() || "").trim();
        const local = String(form.find("[name='local']").val() || "").trim();
        const port = Number(String(form.find("[name='port']").val() || "4789").trim());
        if (!bridge || !Number.isInteger(vni) || vni < 1 || vni > 16777215 ||
            !remote || !Number.isInteger(port) || port < 1 || port > 65535) {
            this.vxlanError(I18N.i("invalid vxlan"));
            return;
        }
        this.view.find("[data-vxlan-error]").removeClass("is-visible").text("");
        const submit = form.find("[data-vxlan-submit]").prop("disabled", true);
        $.ajax({
            url: this.api.url(encodeURIComponent(bridge) + "/vxlan"),
            method: "POST",
            data: JSON.stringify({name, vni, remote, local, port}),
            contentType: "application/json",
        }).done(() => {
            $("#bridgeVxlanModal").modal("hide");
            this.vxlanBridge = "";
            Toast.show("success", I18N.i("bridge operation complete"));
            this.refresh(bridge);
        }).fail((error) => {
            this.vxlanError(this.errorText(error));
        }).always(() => submit.prop("disabled", false));
    }

    confirmRemoveMember(bridge, member) {
        new BridgeConfirmWid({
            id: "#bridgeConfirmModal",
            title: I18N.i("remove member"),
            message: I18N.i("remove member warning")
                .replace("{member}", member)
                .replace("{name}", bridge.name),
            action: I18N.i("remove"),
            onConfirm: () => this.detachMember(bridge, member),
        });
        $("#bridgeConfirmModal").modal("show");
    }

    detachMember(bridge, member) {
        $.ajax({
            url: this.memberUrl(bridge.name, member),
            method: "DELETE",
        }).done(() => {
            Toast.show("success", I18N.i("bridge operation complete"));
            this.refresh(bridge.name);
        }).fail((error) => {
            Toast.show("danger", this.errorText(error));
        });
    }

    setSTP(bridge, enabled) {
        $.ajax({
            url: this.api.url(encodeURIComponent(bridge.name) + "/stp"),
            method: "PUT",
            data: JSON.stringify({enabled}),
            contentType: "application/json",
        }).done(() => {
            Toast.show("success", I18N.i(enabled ? "stp enabled" : "stp disabled"));
            this.refresh(bridge.name);
        }).fail((error) => {
            Toast.show("danger", this.errorText(error));
        });
    }

    confirmDelete(bridge) {
        new BridgeConfirmWid({
            id: "#bridgeConfirmModal",
            title: I18N.i("delete bridge"),
            message: I18N.i("delete bridge warning").replace("{name}", bridge.name),
            action: I18N.i("delete"),
            onConfirm: () => this.deleteBridge(bridge.name),
        });
        $("#bridgeConfirmModal").modal("show");
    }

    deleteBridge(name) {
        $.ajax({
            url: this.api.url(encodeURIComponent(name)),
            method: "DELETE",
        }).done(() => {
            Toast.show("success", I18N.i("bridge operation complete"));
            this.selected = "";
            this.detailName = "";
            this.refresh("");
        }).fail((error) => {
            Toast.show("danger", this.errorText(error));
        });
    }

    memberUrl(name, member) {
        return this.api.url(encodeURIComponent(name)) + "/member/" + encodeURIComponent(member);
    }

    openCreate() {
        $("#createBridgeModal").modal("show");
    }

    errorText(error) {
        const text = String((error && error.responseText) || "").trim();
        return text || I18N.i("bridge operation failed");
    }
}
