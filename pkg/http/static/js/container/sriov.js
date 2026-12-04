import {SRIOVApi} from "../api/sriovapi.js";
import {I18N} from "../lib/i18n.js";
import {Toast} from "../lib/toast.js";
import {FormModalWid} from "../widget/form/formmodal.js";
import {Container} from "./container.js";


class SRIOVConfirmWid extends FormModalWid {
    constructor(props) {
        super({id: props.id});
        this.title = props.title || "";
        this.message = props.message || "";
        this.action = props.action || I18N.i("apply");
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
                <h2 class="modal-title h5 text-warning" data-confirm-title></h2>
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


export class SRIOVPage {
    constructor({parent, embedded = false}) {
        this.embedded = embedded;
        this.api = new SRIOVApi({silent: true});
        this.ports = [];
        this.view = $(this.template());
        if (this.embedded) {
            this.view.addClass("is-embedded");
        }
        this.view.find("[data-title]").text(I18N.i("sriov"));
        this.view.find("[data-description]").text(I18N.i("sriov description"));
        this.view.find("[data-refresh-label]").text(I18N.i("refresh"));
        this.content = this.view.find("[data-content]");
        this.summary = this.view.find("[data-summary]");
        $(parent).empty().append(this.view);
        if (!this.embedded) {
            $(document).attr("title", I18N.i("sriov") + " - " + (Container.alias() || "LightStar"));
        }
        this.view.find("[data-refresh]").on("click", () => this.refresh());
        this.refresh();
    }

    template() {
        return `
        <section class="card shadow sriov-page" aria-labelledby="sriov-title">
            <div class="card-header">
                <div class="page-head">
                    <span class="page-mark tone-sky"><i class="bi bi-cpu" aria-hidden="true"></i></span>
                    <span class="page-head-text">
                        <span class="page-head-title" id="sriov-title" data-title></span>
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
            this.ports = (resp && resp.ports) ? resp.ports : [];
            this.render();
        }, () => {
            this.content.empty().append($("<div>").addClass("sriov-empty is-error")
                .append($("<i>").addClass("bi bi-exclamation-triangle").attr("aria-hidden", "true"))
                .append($("<span>").text(I18N.i("sriov load failed"))));
            this.summary.text("");
        });
    }

    render() {
        this.content.empty();
        const total = this.ports.reduce((sum, port) => sum + (port.totalVfs || 0), 0);
        const enabled = this.ports.reduce((sum, port) => sum + (port.numVfs || 0), 0);
        const used = this.ports.reduce((sum, port) => sum + (port.vfs || []).filter((vf) => vf.guest).length, 0);
        this.summary.text(I18N.i("sriov summary")
            .replace("{pf}", String(this.ports.length))
            .replace("{total}", String(total))
            .replace("{enabled}", String(enabled))
            .replace("{used}", String(used)));
        if (this.ports.length === 0) {
            this.content.append($("<div>").addClass("sriov-empty")
                .append($("<i>").addClass("bi bi-cpu").attr("aria-hidden", "true"))
                .append($("<span>").text(I18N.i("sriov empty")))
                .append($("<small>").text(I18N.i("sriov empty hint"))));
            return;
        }
        for (const port of this.ports) {
            this.content.append(this.card(port));
        }
    }

    card(port) {
        const card = $("<article>").addClass("sriov-card");
        const head = $("<div>").addClass("sriov-card-head");
        head.append($("<span>").addClass("sriov-card-mark")
            .append($("<i>").addClass("bi bi-cpu").attr("aria-hidden", "true")));
        const title = $("<div>").addClass("sriov-card-title");
        title.append($("<h3>").text(port.name));
        const tags = $("<div>").addClass("sriov-tags");
        tags.append(this.tag(`PCI ${port.pci || "-"}`));
        tags.append(this.tag(port.driver || "-"));
        tags.append(this.tag(I18N.i(port.linkUp ? "link up" : "link down"),
            port.linkUp ? "is-up" : "is-down"));
        title.append(tags);
        head.append(title);
        card.append(head);

        const used = (port.vfs || []).filter((vf) => vf.guest).length;
        const metrics = $("<div>").addClass("sriov-metrics");
        metrics.append(this.metric(port.totalVfs || 0, I18N.i("total vfs")));
        metrics.append(this.metric(port.numVfs || 0, I18N.i("enabled vfs")));
        metrics.append(this.metric(used, I18N.i("vfs in use")));
        card.append(metrics);

        const control = $("<div>").addClass("sriov-control");
        const field = $("<div>").addClass("sriov-count");
        field.append($("<label>").text(I18N.i("vf count")));
        const input = $("<input>").addClass("form-control form-control-sm")
            .attr({type: "number", min: 0, max: port.totalVfs, value: port.numVfs});
        field.append(input);
        control.append(field);
        const apply = $("<button>").attr("type", "button")
            .addClass("btn btn-outline-info btn-sm")
            .append($("<i>").addClass("bi bi-check-lg").attr("aria-hidden", "true"))
            .append($("<span>").text(I18N.i("apply")))
            .prop("disabled", true);
        const sync = () => {
            const value = Number(input.val());
            apply.prop("disabled", !Number.isInteger(value) || value < 0 ||
                value > port.totalVfs || value === port.numVfs);
        };
        input.on("input", sync);
        apply.on("click", () => this.confirm(port, Number(input.val())));
        control.append(apply);
        control.append($("<span>").addClass("sriov-hint").text(I18N.i("sriov apply hint")));
        card.append(control);

        if ((port.vfs || []).length === 0) {
            card.append($("<div>").addClass("sriov-vf-empty").text(I18N.i("no vfs enabled")));
            return card;
        }
        const wrap = $("<div>").addClass("sriov-vf-wrap card-body-tbl");
        const table = $("<table>").addClass("table table-striped sriov-vf-table");
        const headRow = $("<tr>");
        for (const label of ["index", "interface", "pci", "mac", "state", "guest"]) {
            headRow.append($("<th>").attr("scope", "col").text(I18N.i(label)));
        }
        table.append($("<thead>").append(headRow));
        const body = $("<tbody>");
        for (const vf of port.vfs) {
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

    tag(text, tone) {
        return $("<span>").addClass("sriov-tag")
            .addClass(tone ? "is-" + tone : "").text(text);
    }

    metric(value, label) {
        return $("<div>").addClass("sriov-metric")
            .append($("<span>").addClass("sriov-metric-value").text(String(value)))
            .append($("<span>").addClass("sriov-metric-label").text(label));
    }

    confirm(port, count) {
        const message = I18N.i("change vf count warning")
            .replace("{name}", port.name)
            .replace("{from}", String(port.numVfs))
            .replace("{to}", String(count));
        new SRIOVConfirmWid({
            id: "#sriovConfirmModal",
            title: I18N.i("change vf count"),
            message,
            action: I18N.i("apply"),
            onConfirm: () => this.apply(port, count),
        });
        $("#sriovConfirmModal").modal("show");
    }

    apply(port, count) {
        this.api.setNumVFs(port.name, count).done(() => {
            Toast.show("success", I18N.i("sriov updated"));
            this.refresh();
        }).fail((error) => {
            Toast.show("danger", this.errorText(error));
        });
    }

    errorText(error) {
        return (error && error.responseText) ? error.responseText.trim() : I18N.i("sriov update failed");
    }
}
