import {FormModalWid} from "../form/formmodal.js";
import {I18N} from "../../lib/i18n.js";
import {SavedSSHKeysWid} from "./savedsshkeys.js";
import {Utils} from "../../lib/utils.js";

// Dedicated dialog for instantiating a Guest Template. It is intentionally
// separate from the generic Create Guest dialog: image, CPU, memory and clone
// mode come from the template, so only guest identity and cloud-init input
// are requested here.
export class TemplateInstantiateWid extends FormModalWid {
    constructor(props) {
        super(props);
        this.templateData = props.template || {};
        this.render();
        this.loading();
        this.prefill();
        const input = this.view.find("textarea[name=sshKeys]");
        this.sshKeyPicker = new SavedSSHKeysWid({parent: input.parent(), input});
    }

    prefill() {
        const template = this.templateData || {};
        const networkSources = (template.interfaces || []).map((nic) => nic.source).filter(Boolean).join(", ");
        this.view.find("#instantiateSummary").text(
            [template.image, template.arch, template.defaultCpu ? `${template.defaultCpu} vCPU` : "",
             template.defaultMem ? Utils.memInG(template.defaultMem) : "",
             template.minDisk ? `${I18N.i("minimum disk")}: ${Utils.diskInG(template.minDisk)}` : "",
             template.defaultUser ? `${I18N.i("initial user")}: ${template.defaultUser}` : "",
             networkSources ? `${I18N.i("network")}: ${networkSources}` : ""]
                .filter(Boolean).join(" · "));
        this.view.find("input[name='cloudUser']").val(template.defaultUser || "");
    }

    showError(message) {
        this.view.find("[data-instantiate-error]").text(message || "").toggleClass("d-none", !message);
    }

    setBusy(busy) {
        this.pending = busy;
        this.view.find(":input").prop("disabled", busy);
    }

    data() {
        const values = {};
        this.view.find("form").serializeArray().forEach((item) => {
            values[item.name] = item.value;
        });
        return {
            name: (values.name || "").trim(),
            template: this.templateData.name,
            clone: values.clone || "linked",
            hostname: (values.hostname || "").trim(),
            cloudUser: (values.cloudUser || "").trim(),
            sshKeys: (values.sshKeys || "").trim(),
        };
    }

    template() {
        return this.compile(`
        <div class="modal-dialog modal-dialog-centered modal-lg" role="document">
        <div class="modal-content">
            <div class="modal-header">
                <h7 class="page-head">
                    <span class="page-mark tone-sky"><i class="bi bi-file-earmark-code" aria-hidden="true"></i></span>
                    <span class="page-head-text">
                        <span class="page-head-title">{{'instantiate template' | i}}</span>
                    </span>
                </h7>
            </div>
            <div class="modal-body">
                <form>
                <div class="alert alert-danger d-none" data-instantiate-error role="alert"></div>
                <div class="form-group">
                    <label class="col-form-label-sm">{{'template' | i}}</label>
                    <div class="form-control form-control-sm bg-light" id="instantiateTemplateName">${this.templateData.name || ""}</div>
                    <div class="form-text text-muted" id="instantiateSummary"></div>
                </div>
                <div class="form-row">
                    <div class="form-group col-12 col-md-6">
                        <label for="instantiateName" class="col-form-label-sm">{{'guest name' | i}}</label>
                        <input type="text" class="form-control form-control-sm" id="instantiateName"
                               name="name" value="" placeholder="guest.01"/>
                    </div>
                    <div class="form-group col-12 col-md-6">
                        <label for="instantiateClone" class="col-form-label-sm">{{'clone mode' | i}}</label>
                        <select class="select-lg" id="instantiateClone" name="clone">
                            <option value="linked" selected>{{'linked clone' | i}}</option>
                            <option value="full">{{'full clone' | i}}</option>
                        </select>
                    </div>
                    <div class="form-group col-12 col-md-6">
                        <label for="instantiateHostname" class="col-form-label-sm">{{'hostname' | i}}</label>
                        <input type="text" class="form-control form-control-sm" id="instantiateHostname"
                               name="hostname" value="" placeholder="{{'hostname hint' | i}}"/>
                    </div>
                    <div class="form-group col-12 col-md-6">
                        <label for="instantiateUser" class="col-form-label-sm">{{'initial user' | i}}</label>
                        <input type="text" class="form-control form-control-sm" id="instantiateUser"
                               name="cloudUser" value=""/>
                    </div>
                    <div class="form-group col-12">
                        <label for="instantiateKeys" class="col-form-label-sm">{{'ssh public keys' | i}}</label>
                        <textarea class="form-control form-control-sm" id="instantiateKeys" name="sshKeys"
                                  rows="3" placeholder="{{'ssh public keys hint' | i}}"></textarea>
                    </div>
                </div>
                </form>
            </div>
            <div class="modal-footer">
                <button type="button" name="cancel-btn" class="btn btn-outline-dark btn-sm">
                    <i class="bi bi-x-lg" aria-hidden="true"></i>{{'cancel' | i}}
                </button>
                <button type="button" name="finish-btn" class="btn btn-outline-success btn-sm">
                    <i class="bi bi-check-lg" aria-hidden="true"></i>{{'instantiate' | i}}
                </button>
            </div>
        </div>
        </div>`);
    }
}
