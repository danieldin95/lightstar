import {PhysicalApi} from "../api/physicalapi.js";
import {I18N} from "../lib/i18n.js";
import {Toast} from "../lib/toast.js";
import {FormModalWid} from "../widget/form/formmodal.js";
import {Container} from "./container.js";


class PhysicalConfirmWid extends FormModalWid {
    constructor(props) {
        super({id: props.id});
        this.title = props.title || "";
        this.message = props.message || "";
        this.action = props.action || I18N.i("apply");
        this.onConfirm = props.onConfirm;
        this.count = props.count || null;
        this.render();
        this.view.find("[data-confirm-title]").text(this.title);
        this.view.find("[data-confirm-message]").text(this.message);
        this.view.find("[data-confirm-action]").text(this.action);
        this.decorateActions();
        this.container().attr("aria-label", this.title);
        if (this.count) {
            this.initCount();
        }
        this.loading();
        this.onsubmit(() => {
            if (!this.onConfirm) {
                return;
            }
            if (this.count && !this.countValid()) {
                return;
            }
            this.onConfirm(this.count ? Number(this.countInput.val()) : null);
        });
    }

    template() {
        return `
        <div class="modal-dialog modal-dialog-centered model-md" role="document">
        <div class="modal-content">
            <div class="modal-header">
                <h2 class="modal-title h5 text-warning" data-confirm-title></h2>
            </div>
            <div class="modal-body">
                <p class="text-center font-weight-normal mb-0" data-confirm-message></p>
                <div class="form-group mt-3 mb-0 d-none" data-confirm-count>
                    <label for="sriov-confirm-count" data-confirm-count-label></label>
                    <input id="sriov-confirm-count" name="count" type="number"
                           class="form-control form-control-sm" data-confirm-count-input>
                    <small class="form-text text-muted" data-confirm-count-hint></small>
                </div>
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

    initCount() {
        const block = this.view.find("[data-confirm-count]");
        block.removeClass("d-none");
        block.find("[data-confirm-count-label]").text(this.count.label || I18N.i("vf count"));
        block.find("[data-confirm-count-hint]").text(I18N.i("sriov count range")
            .replace("{min}", String(this.count.min))
            .replace("{max}", String(this.count.max)));
        this.countInput = block.find("[data-confirm-count-input]")
            .attr({min: this.count.min, max: this.count.max})
            .val(this.count.value);
        this.countInput.on("input", () => {
            this.syncCount();
            if (this.count.onInput) {
                this.count.onInput(this.countInput.val());
            }
        });
        this.syncCount();
    }

    countValid() {
        const value = Number(this.countInput.val());
        return Number.isInteger(value) && value >= this.count.min && value <= this.count.max;
    }

    syncCount() {
        this.view.find("[name=finish-btn]").prop("disabled", !this.countValid());
    }
}


export class PhysicalPage {
    constructor({parent, embedded = false, onCount}) {
        this.embedded = embedded;
        this.onCount = onCount;
        this.api = new PhysicalApi({silent: true});
        this.interfaces = [];
        this.view = $(this.template());
        if (this.embedded) {
            this.view.addClass("is-embedded");
        }
        this.view.find("[data-title]").text(I18N.i("physical interfaces"));
        this.view.find("[data-description]").text(I18N.i("physical interfaces description"));
        this.view.find("[data-refresh-label]").text(I18N.i("refresh"));
        this.content = this.view.find("[data-content]");
        this.summary = this.view.find("[data-summary]");
        $(parent).empty().append(this.view);
        if (!this.embedded) {
            $(document).attr("title", I18N.i("physical interfaces") + " - " + (Container.alias() || "LightStar"));
        }
        this.view.find("[data-refresh]").on("click", () => this.refresh());
        this.refresh();
    }

    template() {
        return `
        <section class="card shadow sriov-page" aria-labelledby="physical-title">
            <div class="card-header">
                <div class="page-head">
                    <span class="page-mark tone-sky"><i class="bi bi-hdd-network" aria-hidden="true"></i></span>
                    <span class="page-head-text">
                        <span class="page-head-title" id="physical-title" data-title></span>
                        <span class="page-head-desc" data-description></span>
                    </span>
                </div>
            </div>
            <div class="card-body sriov-body">
                <div class="sriov-toolbar">
                    <div class="sriov-summary" data-summary></div>
                    <button type="button" class="btn btn-outline-dark btn-sm" data-refresh>
                        <i class="bi bi-arrow-clockwise" aria-hidden="true"></i>
                        <span data-refresh-label></span>
                    </button>
                </div>
                <div data-content></div>
            </div>
            <div id="sriovConfirmModal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true"></div>
        </section>`;
    }

    refresh() {
        this.content.html($("<div>").addClass("sriov-empty")
            .append($("<i>").addClass("bi bi-arrow-clockwise").attr("aria-hidden", "true"))
            .append($("<span>").text(I18N.i("loading"))));
        this.api.list(({resp}) => {
            this.interfaces = (resp && resp.interfaces) ? resp.interfaces : [];
            if (this.onCount) {
                this.onCount(this.interfaces.length);
            }
            this.render();
        }, () => {
            this.content.empty().append($("<div>").addClass("sriov-empty is-error")
                .append($("<i>").addClass("bi bi-exclamation-triangle").attr("aria-hidden", "true"))
                .append($("<span>").text(I18N.i("physical load failed"))));
            this.summary.text("");
        });
    }

    render() {
        this.content.empty();
        const count = this.interfaces.length;
        const capable = this.interfaces.filter((item) => item.sriovCapable).length;
        const enabled = this.interfaces.reduce((sum, item) => sum + (item.numVfs || 0), 0);
        const used = this.interfaces.reduce((sum, item) => sum + (item.vfs || []).filter((vf) => vf.guest).length, 0);
        this.summary.text(I18N.i("physical summary")
            .replace("{count}", String(count))
            .replace("{capable}", String(capable))
            .replace("{enabled}", String(enabled))
            .replace("{used}", String(used)));
        if (count === 0) {
            this.content.append($("<div>").addClass("sriov-empty")
                .append($("<i>").addClass("bi bi-hdd-network").attr("aria-hidden", "true"))
                .append($("<span>").text(I18N.i("physical empty")))
                .append($("<small>").text(I18N.i("physical empty hint"))));
            return;
        }
        for (const item of this.interfaces) {
            this.content.append(this.card(item));
        }
    }

    card(item) {
        const card = $("<article>").addClass("sriov-card");
        const head = $("<div>").addClass("sriov-card-head");
        head.append($("<span>").addClass("sriov-card-mark")
            .append($("<i>").addClass("bi bi-hdd-network").attr("aria-hidden", "true")));

        const title = $("<div>").addClass("sriov-card-title");
        title.append($("<h3>").text(item.name));
        const tags = $("<div>").addClass("sriov-tags");
        tags.append(this.tag(`PCI ${item.pci || "-"}`));
        tags.append(this.tag(item.driver || "-"));
        tags.append(this.tag(item.mac || "-"));
        tags.append(this.tag(I18N.i(item.linkUp ? "link up" : "link down"),
            item.linkUp ? "is-up" : "is-down"));
        if (item.mtu) {
            tags.append(this.tag(`MTU ${item.mtu}`));
        }
        title.append(tags);
        head.append(title);
        head.append(this.feature(item));
        card.append(head);

        if (!item.sriovCapable) {
            card.append($("<div>").addClass("sriov-vf-empty").text(I18N.i("sriov not supported")));
            return card;
        }

        const used = (item.vfs || []).filter((vf) => vf.guest).length;
        const metrics = $("<div>").addClass("sriov-metrics");
        metrics.append(this.metric(item.totalVfs || 0, I18N.i("total vfs")));
        metrics.append(this.metric(item.numVfs || 0, I18N.i("enabled vfs")));
        metrics.append(this.metric(used, I18N.i("vfs in use")));
        card.append(metrics);

        if ((item.numVfs || 0) === 0) {
            card.append($("<div>").addClass("sriov-vf-empty").text(I18N.i("sriov disabled hint")));
            return card;
        }

        const control = $("<div>").addClass("sriov-control");
        const field = $("<div>").addClass("sriov-count");
        field.append($("<label>").text(I18N.i("vf count")));
        const input = $("<input>").addClass("form-control form-control-sm")
            .attr({type: "number", min: 0, max: item.totalVfs, value: item.numVfs});
        field.append(input);
        control.append(field);
        const apply = $("<button>").attr("type", "button")
            .addClass("btn btn-outline-info btn-sm")
            .append($("<i>").addClass("bi bi-check-lg").attr("aria-hidden", "true"))
            .append($("<span>").text(I18N.i("apply")))
            .prop("disabled", true);
        const sync = () => {
            const value = Number(input.val());
            apply.prop("disabled", !Number.isInteger(value) || value < 1 ||
                value > item.totalVfs || value === item.numVfs);
        };
        input.on("input", sync);
        apply.on("click", () => this.confirm(item, Number(input.val()), true, true));
        control.append(apply);
        control.append($("<span>").addClass("sriov-hint").text(I18N.i("sriov apply hint")));
        card.append(control);

        const wrap = $("<div>").addClass("sriov-vf-wrap card-body-tbl");
        const table = $("<table>").addClass("table table-striped sriov-vf-table");
        const headRow = $("<tr>");
        for (const label of ["index", "interface", "pci", "mac", "state", "guest"]) {
            headRow.append($("<th>").attr("scope", "col").text(I18N.i(label)));
        }
        table.append($("<thead>").append(headRow));
        const body = $("<tbody>");
        for (const vf of (item.vfs || [])) {
            const row = $("<tr>");
            row.append($("<td>").text(vf.index));
            row.append($("<td>").addClass("is-mono").text(vf.name || "-"));
            row.append($("<td>").addClass("is-mono").text(vf.pci || "-"));
            row.append($("<td>").addClass("is-mono").text(vf.mac || "-"));
            row.append($("<td>").text(vf.state || "-"));
            row.append($("<td>").text(vf.guest || "-"));
            body.append(row);
        }
        table.append(body);
        wrap.append(table);
        card.append(wrap);
        return card;
    }

    feature(item) {
        const feature = $("<label>").addClass("sriov-switch");
        const toggle = $("<input>").attr({
            type: "checkbox",
            role: "switch",
            "aria-label": I18N.i("sriov"),
        }).prop("checked", (item.numVfs || 0) > 0)
            .prop("disabled", !item.sriovCapable);
        feature.append(toggle);
        feature.append($("<span>").addClass("sriov-switch-track").attr("aria-hidden", "true"));
        feature.append($("<span>").addClass("sriov-switch-label").text(I18N.i("sriov")));
        if (!item.sriovCapable) {
            feature.addClass("is-disabled");
        }
        toggle.on("change", () => this.toggle(item, toggle.prop("checked")));
        return feature;
    }

    toggle(item, enabled) {
        const count = enabled ? ((item.numVfs || 0) > 0 ? item.numVfs : 1) : 0;
        this.confirm(item, count, enabled, false);
    }

    confirm(item, count, enabled, adjust) {
        // Enabling an idle PF asks for the VF count instead of always creating
        // exactly one VF.
        const editable = enabled && !adjust;
        const min = 1;
        const max = Math.max(min, item.totalVfs || 0);
        const title = adjust ? I18N.i("change vf count")
            : I18N.i(enabled ? "enable sriov" : "disable sriov");
        const message = (value) => {
            if (adjust) {
                return I18N.i("change vf count warning")
                    .replace("{name}", item.name).replace("{from}", String(item.numVfs))
                    .replace("{to}", String(value));
            }
            if (enabled) {
                return I18N.i("enable sriov warning")
                    .replace("{name}", item.name).replace("{count}", String(value));
            }
            return I18N.i("disable sriov warning").replace("{name}", item.name);
        };
        let confirmed = false;
        const modal = $("#sriovConfirmModal");
        modal.off("hidden.bs.modal.sriov").on("hidden.bs.modal.sriov", () => {
            modal.off("hidden.bs.modal.sriov");
            if (!confirmed) {
                this.refresh();
            }
        });
        new PhysicalConfirmWid({
            id: "#sriovConfirmModal",
            title,
            message: message(count),
            action: I18N.i("apply"),
            count: editable ? {
                value: count,
                min,
                max,
                onInput: (raw) => {
                    const value = Number(raw);
                    const shown = (Number.isInteger(value) && value >= min) ? value : min;
                    modal.find("[data-confirm-message]").text(message(shown));
                },
            } : null,
            onConfirm: (value) => {
                confirmed = true;
                this.apply(item, (editable && Number.isInteger(value)) ? value : count);
            },
        });
        modal.modal("show");
    }

    apply(item, count) {
        this.api.setNumVFs(item.name, count).done(() => {
            Toast.show("success", I18N.i("sriov updated"));
            this.refresh();
        }).fail((error) => {
            Toast.show("danger", this.errorText(error));
            this.refresh();
        });
    }

    tag(text, tone) {
        return $("<span>").addClass("sriov-tag")
            .addClass(tone ? "is-" + tone : "").text(text);
    }

    metric(value, label) {
        return $("<div>").addClass("sriov-metric")
            .append($("<span>").addClass("sriov-metric-value").text(String(value)))
            .append($("<span>").addClass("sriov-metric-label").text(label));
    }

    errorText(error) {
        return (error && error.responseText) ? error.responseText.trim() : I18N.i("sriov update failed");
    }
}
