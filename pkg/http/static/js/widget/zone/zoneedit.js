import {ZoneFormWid} from "./zoneform.js";
import {I18N} from "../../lib/i18n.js";

export class ZoneEditWid extends ZoneFormWid {
    // {
    //   id: '#editZoneModal',
    // }
    constructor(props) {
        super(props);
        this.render();
        this.loading();
    }

    setZone(zone) {
        this.zone = zone || null;
        let value = zone || {};
        this.view.find(".js-zone-name").text(value.name || "");
        this.view.find("input[name='name']").val(value.name || "");
        this.view.find("input[name='url']").val(value.url || "");
        this.view.find("input[name='username']").val(value.username || "");
        this.view.find("input[name='password']").val("");
        this.view.find("input[name='repeat']").val("");
    }

    zoneName() {
        return this.zone && this.zone.name ? this.zone.name : "";
    }

    validate() {
        if (!this.zoneName()) {
            return I18N.i("node operation failed");
        }
        let url = this.normalizeUrlField();
        let form = this.values();
        if (!this.validUrl(url)) {
            return I18N.i("url must be http");
        }
        if (!(form.username || "").trim()) {
            return I18N.i("username required");
        }
        let password = form.password || "";
        let repeat = form.repeat || "";
        // Empty password keeps the stored one; otherwise both must match.
        if ((password || repeat) && password !== repeat) {
            return I18N.i("passwords do not match");
        }
        return "";
    }

    data() {
        let url = this.normalizeUrlField();
        let form = this.values();
        return {
            url: url,
            username: (form.username || "").trim(),
            password: form.password || "",
        };
    }

    template() {
        return this.compile(`
        <div class="modal-dialog modal-dialog-centered modal-lg" role="document">
        <div class="modal-content">
            <form name="zone-edit">
            <div class="modal-header">
                <h7 class="modal-title page-head">
                    <span class="page-mark tone-emerald"><i class="bi bi-hdd-network" aria-hidden="true"></i></span>
                    <span>{{'edit node' | i}} <b class="js-zone-name"></b></span>
                </h7>
            </div>
            <div class="modal-body">
                <div class="form-row">
                    <div class="form-group col-12 col-md-6">
                        <label for="editZoneName" class="col-form-label-sm">{{'node name' | i}}</label>
                        <input type="text" class="form-control form-control-sm" id="editZoneName" name="name"
                               value="" readonly/>
                        <small class="form-text text-muted">{{'node name hint' | i}}</small>
                    </div>
                    <div class="form-group col-12 col-md-6">
                        <label for="editZoneUsername" class="col-form-label-sm">{{'username' | i}}</label>
                        <input type="text" class="form-control form-control-sm" id="editZoneUsername" name="username"
                               value="" autocomplete="off"/>
                    </div>
                </div>
                <div class="form-group">
                    <label for="editZoneUrl" class="col-form-label-sm">{{'node url' | i}}</label>
                    <input type="text" class="form-control form-control-sm" id="editZoneUrl" name="url"
                           value="" placeholder="https://host:10010" autocomplete="off"/>
                    <small class="form-text text-muted">{{'url must be http' | i}}</small>
                </div>
                <div class="form-row">
                    <div class="form-group col-12 col-md-6">
                        <label for="editZonePassword" class="col-form-label-sm">{{'password' | i}}</label>
                        <input type="password" class="form-control form-control-sm" id="editZonePassword"
                               name="password" value="" autocomplete="new-password"/>
                        <small class="form-text text-muted">{{'leave blank to keep password' | i}}</small>
                    </div>
                    <div class="form-group col-12 col-md-6">
                        <label for="editZoneRepeat" class="col-form-label-sm">{{'repeat password' | i}}</label>
                        <input type="password" class="form-control form-control-sm" id="editZoneRepeat"
                               name="repeat" value="" autocomplete="new-password"/>
                    </div>
                </div>
            </div>
            <div class="modal-footer">
                <button type="button" name="cancel-btn" data-dismiss="modal" class="btn btn-outline-dark btn-sm">{{'cancel' | i}}</button>
                <button type="button" name="finish-btn" class="btn btn-outline-success btn-sm">{{'save' | i}}</button>
            </div>
            </form>
        </div>
        </div>`);
    }
}
