import {ZoneFormWid, LOCAL_ZONE_NAME, ZONE_NAME_PATTERN} from "./zoneform.js";
import {I18N} from "../../lib/i18n.js";

export class ZoneCreateWid extends ZoneFormWid {
    // {
    //   id: '#createZoneModal',
    // }
    constructor(props) {
        super(props);
        this.render();
        this.loading();
        $(this.id).off('show.bs.modal.zonecreate').on('show.bs.modal.zonecreate', () => {
            this.resetForm();
        });
    }

    resetForm() {
        let form = this.view.find("form")[0];
        if (form && typeof form.reset === "function") {
            form.reset();
        }
    }

    validate() {
        let url = this.normalizeUrlField();
        let form = this.values();
        let name = (form.name || "").trim();
        if (!name) {
            return I18N.i("node name required");
        }
        if (!ZONE_NAME_PATTERN.test(name)) {
            return I18N.i("node name hint");
        }
        if (name.toLowerCase() === LOCAL_ZONE_NAME) {
            return I18N.i("localhost reserved");
        }
        if (!this.validUrl(url)) {
            return I18N.i("url must be http");
        }
        if (!(form.username || "").trim()) {
            return I18N.i("username required");
        }
        let password = form.password || "";
        let repeat = form.repeat || "";
        if (!password) {
            return I18N.i("password required");
        }
        if (password !== repeat) {
            return I18N.i("passwords do not match");
        }
        return "";
    }

    data() {
        let url = this.normalizeUrlField();
        let form = this.values();
        return {
            name: (form.name || "").trim(),
            url: url,
            username: (form.username || "").trim(),
            password: form.password || "",
        };
    }

    template() {
        return this.compile(`
        <div class="modal-dialog modal-dialog-centered modal-lg" role="document">
        <div class="modal-content">
            <form name="zone-create">
            <div class="modal-header">
                <h7 class="modal-title page-head">
                    <span class="page-mark tone-emerald"><i class="bi bi-hdd-network" aria-hidden="true"></i></span>
                    <span>{{'add node' | i}}</span>
                </h7>
            </div>
            <div class="modal-body">
                <div class="form-row">
                    <div class="form-group col-12 col-md-6">
                        <label for="zoneName" class="col-form-label-sm">{{'node name' | i}}</label>
                        <input type="text" class="form-control form-control-sm" id="zoneName" name="name"
                               value="" maxlength="64" pattern="[A-Za-z0-9][A-Za-z0-9_.-]{0,63}"
                               autocomplete="off" autofocus/>
                        <small class="form-text text-muted">{{'node name hint' | i}}</small>
                    </div>
                    <div class="form-group col-12 col-md-6">
                        <label for="zoneUsername" class="col-form-label-sm">{{'username' | i}}</label>
                        <input type="text" class="form-control form-control-sm" id="zoneUsername" name="username"
                               value="" autocomplete="off"/>
                    </div>
                </div>
                <div class="form-group">
                    <label for="zoneUrl" class="col-form-label-sm">{{'node url' | i}}</label>
                    <input type="text" class="form-control form-control-sm" id="zoneUrl" name="url"
                           value="" placeholder="https://host:10010" autocomplete="off"/>
                    <small class="form-text text-muted">{{'url must be http' | i}}</small>
                </div>
                <div class="form-row">
                    <div class="form-group col-12 col-md-6">
                        <label for="zonePassword" class="col-form-label-sm">{{'password' | i}}</label>
                        <input type="password" class="form-control form-control-sm" id="zonePassword"
                               name="password" value="" autocomplete="new-password"/>
                    </div>
                    <div class="form-group col-12 col-md-6">
                        <label for="zoneRepeat" class="col-form-label-sm">{{'repeat password' | i}}</label>
                        <input type="password" class="form-control form-control-sm" id="zoneRepeat"
                               name="repeat" value="" autocomplete="new-password"/>
                    </div>
                </div>
            </div>
            <div class="modal-footer">
                <button type="button" name="cancel-btn" data-dismiss="modal" class="btn btn-outline-dark btn-sm">{{'cancel' | i}}</button>
                <button type="button" name="finish-btn" class="btn btn-outline-success btn-sm">{{'create' | i}}</button>
            </div>
            </form>
        </div>
        </div>`);
    }
}
