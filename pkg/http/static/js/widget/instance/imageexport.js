import {FormModalWid} from "../form/formmodal.js";
import {I18N} from "../../lib/i18n.js";
import {DataStoreApi} from "../../api/datastoresapi.js";

// ImageExportWid turns one disk of a shut-off guest into a new registered
// image. The disc and datastore selectors are filled from the guest's live
// definition and the datastore list so the operator never has to type paths.
export class ImageExportWid extends FormModalWid {
    constructor(props) {
        super(props);
        this.guestName = props.name || "";
        this.guestState = props.state || "";
        this.disks = Array.isArray(props.disks) ? props.disks : [];
        this.datastores = Array.isArray(props.datastores) ? props.datastores : null;
        this.datastoresLoader = typeof props.datastoresLoader === "function"
            ? props.datastoresLoader : null;
        this.render();
        this.loading();
        this.view.find("input[name='name']").val(this.guestName);
        this.renderDiskOptions();
        this.refresh();
    }

    addOption(selector, label, value) {
        selector.append($("<option>").val(value).text(label));
    }

    isExportableDisk(disk) {
        if (!disk) {
            return false;
        }
        if (disk.kind) {
            return disk.kind === "disk";
        }
        // Older API responses do not carry the libvirt kind; hide ISO media.
        return Boolean(disk.device) && !/\.iso$/i.test(String(disk.source || ""));
    }

    renderDiskOptions() {
        const selector = this.view.find("select[name='disk']");
        selector.empty();
        let count = 0;
        for (const disk of this.disks) {
            if (!this.isExportableDisk(disk)) {
                continue;
            }
            const device = String(disk.device || "").trim();
            if (!device) {
                continue;
            }
            const source = String(disk.source || "").trim();
            const file = source ? source.split("/").pop() : "";
            const details = [file, disk.format].filter(Boolean).join(" · ");
            this.addOption(selector, details ? `${device} · ${details}` : device, device);
            count += 1;
        }
        if (count === 0) {
            this.addOption(selector, I18N.i("default first hard disk"), "");
        }
    }

    fillDatastores(items) {
        const selector = this.view.find("select[name='datastore']");
        for (const store of Array.isArray(items) ? items : []) {
            if (store && store.name) {
                this.addOption(selector, store.name, store.name);
            }
        }
    }

    refresh() {
        const selector = this.view.find("select[name='datastore']");
        selector.empty();
        this.addOption(selector, I18N.i("guest datastore default"), "");
        if (this.datastores) {
            this.fillDatastores(this.datastores);
            return;
        }
        if (this.datastoresLoader) {
            this.datastoresLoader((items) => {
                selector.find("option").not(":first").remove();
                this.fillDatastores(items);
            }, () => {
                // Keep the guest-datastore default when the list cannot be loaded.
            });
            return;
        }
        new DataStoreApi({silent: true}).list((data) => {
            const items = (data.resp && data.resp.items) || [];
            this.fillDatastores(items);
        }, () => {
            // Keep the guest-datastore default when the list cannot be loaded.
        });
    }

    data() {
        const values = {};
        this.view.find("form").serializeArray().forEach((item) => {
            values[item.name] = item.value;
        });
        return {
            name: (values.name || "").trim(),
            datastore: values.datastore || "",
            file: (values.file || "").trim(),
            disk: (values.disk || "").trim(),
            osFamily: values.osFamily || "",
            defaultUser: (values.defaultUser || "").trim(),
        };
    }

    status(text, tone) {
        const box = this.view.find("[data-export-status]");
        const node = box.find("[data-export-status-text]");
        node.removeClass("text-muted text-success text-danger");
        node.addClass(tone === "danger" ? "text-danger" : tone === "success" ? "text-success" : "text-muted");
        node.text(text || "");
        if (text) {
            box.removeClass("d-none");
        } else {
            box.addClass("d-none");
        }
    }

    busy(on) {
        this.view.find("[name=finish-btn], [name=cancel-btn]").prop("disabled", !!on);
        if (on) {
            this.status(I18N.i("exporting image"), "muted");
        }
    }

    failed(message) {
        this.busy(false);
        this.status(message, "danger");
    }

    template() {
        const warning = this.guestState === "shutoff" ? "d-none" : "";
        return this.compile(`
        <div class="modal-dialog modal-dialog-centered modal-lg" role="document">
        <div class="modal-content">
            <div class="modal-header">
                <h7 class="modal-title page-head">
                    <span class="page-mark tone-sky"><i class="bi bi-box-arrow-up" aria-hidden="true"></i></span>
                    <span>{{'export image' | i}}</span>
                </h7>
            </div>
            <div class="modal-body">
                <form>
                    <div class="alert alert-warning ${warning}" role="alert">
                        <i class="bi bi-exclamation-triangle" aria-hidden="true"></i>
                        {{'export requires a shut-off guest' | i}}
                    </div>
                    <div class="form-row">
                        <div class="form-group col-12">
                            <small class="form-text text-muted">{{'export image hint' | i}}</small>
                        </div>
                        <div class="form-group col-12 col-md-6">
                            <label for="exportImageName" class="col-form-label-sm">{{'image name' | i}}</label>
                            <input type="text" class="form-control form-control-sm" id="exportImageName"
                                   name="name" value="" placeholder="golden-dev"/>
                        </div>
                        <div class="form-group col-12 col-md-6">
                            <label for="exportImageDatastore" class="col-form-label-sm">{{'datastore' | i}}</label>
                            <select class="select-lg" id="exportImageDatastore" name="datastore"></select>
                        </div>
                        <div class="form-group col-12 col-md-6">
                            <label for="exportImageFile" class="col-form-label-sm">{{'file' | i}}</label>
                            <input type="text" class="form-control form-control-sm" id="exportImageFile"
                                   name="file" value="" placeholder="{{'defaults to the file name' | i}}"/>
                        </div>
                        <div class="form-group col-12 col-md-6">
                            <label for="exportImageDisk" class="col-form-label-sm">{{'disk device' | i}}</label>
                            <select class="select-lg" id="exportImageDisk" name="disk"></select>
                        </div>
                        <div class="form-group col-12 col-md-6">
                            <label for="exportImageFamily" class="col-form-label-sm">{{'operating system' | i}}</label>
                            <select class="select-lg" id="exportImageFamily" name="osFamily">
                                <option value="linux" selected>Linux</option>
                                <option value="ubuntu">Ubuntu</option>
                                <option value="debian">Debian</option>
                                <option value="centos">CentOS</option>
                                <option value="windows">Windows</option>
                                <option value="other">Other</option>
                            </select>
                        </div>
                        <div class="form-group col-12 col-md-6">
                            <label for="exportImageUser" class="col-form-label-sm">{{'initial user' | i}}</label>
                            <input type="text" class="form-control form-control-sm" id="exportImageUser"
                                   name="defaultUser" value="" placeholder="ubuntu"/>
                        </div>
                        <div class="form-group col-12 d-none" data-export-status>
                            <small class="form-text" data-export-status-text></small>
                        </div>
                    </div>
                </form>
            </div>
            <div class="modal-footer">
                <button type="button" name="cancel-btn" class="btn btn-outline-dark btn-sm">
                    <i class="bi bi-x-lg" aria-hidden="true"></i>{{'cancel' | i}}
                </button>
                <button type="button" name="finish-btn" class="btn btn-outline-success btn-sm">
                    <i class="bi bi-box-arrow-up" aria-hidden="true"></i>{{'export' | i}}
                </button>
            </div>
        </div>
        </div>`);
    }
}
