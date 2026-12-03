import {BridgeApi} from "../api/bridgeapi.js";
import {I18N} from "../lib/i18n.js";

export class Bridges {
    constructor({parent}) {
        this.api = new BridgeApi({silent: true});
        this.selected = "";
        this.view = $([
            "<section class='card shadow' aria-labelledby='linux-bridge-title'>",
            "  <div class='card-header'>",
            "    <div class='page-head'>",
            "      <span class='page-mark tone-emerald'><i class='bi bi-diagram-3' aria-hidden='true'></i></span>",
            "      <span class='page-head-text'>",
            "        <span class='page-head-title' id='linux-bridge-title' data-title></span>",
            "        <span class='page-head-desc' data-description></span>",
            "      </span>",
            "    </div>",
            "  </div>",
            "  <div class='card-body'>",
            "    <div class='row card-body-hdl'>",
            "      <div class='col-auto mr-auto'>",
            "        <button type='button' class='btn btn-outline-info btn-sm' data-create-open",
            "                data-toggle='modal' data-target='#createBridgeModal'></button>",
            "      </div>",
            "      <div class='col-auto'>",
            "        <button type='button' class='btn btn-outline-dark btn-sm' data-refresh></button>",
            "      </div>",
            "    </div>",
            "    <div data-status class='alert d-none' role='status' aria-live='polite'></div>",
            "    <div class='card-body-tbl'>",
            "      <table class='table table-striped'>",
            "        <thead><tr>",
            "          <th data-name-heading></th>",
            "          <th data-network-heading></th>",
            "          <th data-members-heading></th>",
            "          <th data-actions-heading></th>",
            "        </tr></thead>",
            "        <tbody data-bridges></tbody>",
            "      </table>",
            "    </div>",
            "    <div data-details class='bridge-detail d-none'></div>",
            "  </div>",
            "  <div class='card-footer' data-count></div>",
            "  <div id='createBridgeModal' class='modal fade' tabindex='-1' role='dialog' aria-hidden='true'>",
            "    <div class='modal-dialog modal-dialog-centered' role='document'>",
            "      <div class='modal-content'>",
            "        <form data-create>",
            "          <div class='modal-header'>",
            "            <h2 class='modal-title h5' data-create-title></h2>",
            "            <button type='button' class='close' data-dismiss='modal' aria-label='Close'><span aria-hidden='true'>&times;</span></button>",
            "          </div>",
            "          <div class='modal-body'>",
            "            <label for='node-bridge-name' data-create-label></label>",
            "            <input id='node-bridge-name' class='form-control' required maxlength='15'",
            "                   pattern='[A-Za-z0-9_][A-Za-z0-9_.\\-]{0,14}'>",
            "          </div>",
            "          <div class='modal-footer'>",
            "            <button type='button' class='btn btn-outline-dark btn-sm' data-dismiss='modal' data-cancel></button>",
            "            <button type='submit' class='btn btn-outline-info btn-sm' data-submit></button>",
            "          </div>",
            "        </form>",
            "      </div>",
            "    </div>",
            "  </div>",
            "</section>",
        ].join(""));
        this.view.find("[data-title]").text(I18N.i("node bridges"));
        this.view.find("[data-description]").text(I18N.i("linux bridges on this host"));
        this.view.find("[data-create-open], [data-create-title], [data-submit]").text(I18N.i("create bridge"));
        this.view.find("[data-create-label]").text(I18N.i("bridge name"));
        this.view.find("[data-cancel]").text(I18N.i("cancel"));
        this.view.find("[data-refresh]").text(I18N.i("refresh"));
        this.view.find("[data-name-heading]").text(I18N.i("name"));
        this.view.find("[data-network-heading]").text(I18N.i("network"));
        this.view.find("[data-members-heading]").text(I18N.i("members"));
        this.view.find("[data-actions-heading]").text(I18N.i("actions"));
        this.status = this.view.find("[data-status]");
        this.list = this.view.find("[data-bridges]");
        this.details = this.view.find("[data-details]");
        $(parent).empty().append(this.view);
        this.view.find("[data-create]").on("submit", (event) => {
            event.preventDefault();
            const input = this.view.find("#node-bridge-name");
            const name = input.val().trim();
            this.change(event.currentTarget, "POST", this.api.url(), {name}, () => {
                input.val("");
                this.view.find("#createBridgeModal").modal("hide");
                this.refresh(name);
            });
        });
        this.view.find("[data-refresh]").on("click", () => this.refresh());
        this.refresh();
    }

    refresh(select = this.selected) {
        this.api.list(({resp}) => {
            const bridges = resp.filter((bridge) => bridge.node);
            this.list.empty();
            this.selected = bridges.some((bridge) => bridge.name === select) ? select : "";
            for (const bridge of bridges) {
                const row = $("<tr>").toggleClass("bridge-row-active", bridge.name === this.selected);
                const choose = () => {
                    this.selected = bridge.name;
                    this.list.find("tr").removeClass("bridge-row-active");
                    row.addClass("bridge-row-active");
                    this.showDetails(bridge.name, true);
                };
                row.append($("<td>").append($("<button type='button'>")
                    .addClass("btn btn-link btn-sm p-0").text(bridge.name).on("click", choose)));
                row.append($("<td>").text(bridge.network || "—"));
                row.append($("<td>").text((bridge.members || []).join(", ") || "—"));
                row.append($("<td>").append($("<button type='button'>")
                    .addClass("btn btn-outline-info btn-sm")
                    .text(I18N.i("manage"))
                    .on("click", choose)));
                this.list.append(row);
            }
            if (bridges.length === 0) {
                this.list.append($("<tr>").append($("<td colspan='4' class='text-center py-4'>")
                    .text(I18N.i("no node bridges"))));
            }
            this.view.find("[data-count]").text(
                I18N.i("linux bridge count").replace("{count}", String(bridges.length)));
            if (this.selected) {
                this.showDetails(this.selected);
            } else {
                this.details.addClass("d-none").empty();
            }
        }, (error) => this.error(error));
    }

    showDetails(name, scroll = false) {
        const url = this.api.url(encodeURIComponent(name));
        $.GET(url, {}, ({bridge, available}) => {
            if (name !== this.selected) return;
            const members = bridge.members || [];
            this.details.empty().removeClass("d-none");
            const heading = $("<div>").addClass("d-flex align-items-center justify-content-between mb-3");
            heading.append($("<div>").append(
                $("<span>").addClass("page-mark tone-emerald mr-2")
                    .append($("<i>").addClass("bi bi-diagram-3").attr("aria-hidden", "true")),
                $("<strong>").text(name)));
            const removeBridge = $("<button type='button'>")
                .addClass("btn btn-outline-danger btn-sm")
                .text(I18N.i("delete bridge"))
                .prop("disabled", members.length > 0)
                .on("click", (event) => {
                    if (window.confirm(I18N.i("delete bridge") + " " + name + "?")) {
                        this.change(event.currentTarget, "DELETE", url, null, () => {
                            this.selected = "";
                            this.refresh("");
                        });
                    }
                });
            heading.append(removeBridge);
            this.details.append(heading);
            this.details.append($("<h3>").addClass("h6 mb-2").text(I18N.i("members")));
            const memberList = $("<div>").addClass("bridge-members mb-3");
            for (const member of members) {
                const chip = $("<span>").addClass("bridge-member");
                chip.append($("<i>").addClass("bi bi-ethernet").attr("aria-hidden", "true"));
                chip.append($("<span>").text(member));
                chip.append($("<button type='button'>")
                    .addClass("btn btn-link btn-sm p-0")
                    .attr("aria-label", I18N.i("remove member") + " " + member)
                    .attr("title", I18N.i("remove member"))
                    .text("×")
                    .on("click", (event) => {
                        if (window.confirm(I18N.i("remove member") + " " + member + "?")) {
                            this.change(event.currentTarget, "DELETE",
                                url + "/member/" + encodeURIComponent(member), null,
                                () => this.refresh(name));
                        }
                    }));
                memberList.append(chip);
            }
            if (members.length === 0) {
                memberList.append($("<span>").addClass("text-muted").text(I18N.i("no bridge members")));
            }
            this.details.append(memberList);
            const addRow = $("<div>").addClass("form-inline");
            const select = $("<select>").addClass("form-control form-control-sm mr-2")
                .attr("aria-label", I18N.i("available interfaces"));
            for (const port of available) {
                select.append(new Option(port, port));
            }
            if (available.length === 0) {
                select.append(new Option(I18N.i("no available interfaces"), ""));
            }
            const add = $("<button type='button'>")
                .addClass("btn btn-outline-info btn-sm")
                .text(I18N.i("add member"))
                .prop("disabled", available.length === 0)
                .on("click", (event) => {
                    this.change(event.currentTarget, "PUT",
                        url + "/member/" + encodeURIComponent(select.val()), null,
                        () => this.refresh(name));
                });
            addRow.append(select, add);
            this.details.append(addRow);
            if (scroll) {
                this.details[0].scrollIntoView({behavior: "smooth", block: "nearest"});
            }
        }).fail((error) => this.error(error));
    }

    change(control, method, url, data, done) {
        const button = $(control).is("form") ? $(control).find("[data-submit]") : $(control);
        button.prop("disabled", true);
        this.status.addClass("d-none").removeClass("alert-success alert-danger").empty();
        $.ajax({
            url,
            method,
            data: data ? JSON.stringify(data) : undefined,
            contentType: "application/json",
        }).done(() => {
            this.status.addClass("alert-success").removeClass("d-none")
                .text(I18N.i("bridge operation complete"));
            done();
        }).fail((error) => this.error(error)).always(() => button.prop("disabled", false));
    }

    error(error) {
        this.status.addClass("alert-danger").removeClass("d-none")
            .text(error.responseText || error.statusText);
    }
}
