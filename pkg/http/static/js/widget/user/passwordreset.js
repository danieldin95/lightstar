import {UserFormWid} from "./userform.js";
import {I18N} from "../../lib/i18n.js";

export class PasswordResetWid extends UserFormWid {
    // {
    //   id: '#resetPasswordModal',
    // }
    constructor(props) {
        super(props);
        this.render();
        this.loading();
    }

    setUser(user) {
        this.user = user || null;
        this.view.find(".js-user-name").text(user && user.name ? user.name : "");
        let form = this.view.find("form")[0];
        if (form && typeof form.reset === "function") {
            form.reset();
        }
    }

    userName() {
        return this.user && this.user.name ? this.user.name : "";
    }

    validate() {
        if (!this.userName()) {
            return I18N.i("user operation failed");
        }
        let form = this.resetPasswordValues();
        if (!form.password) {
            return I18N.i("password required");
        }
        if (form.password !== form.repeat) {
            return I18N.i("passwords do not match");
        }
        return "";
    }

    data() {
        // Only the password is sent: the server keeps the current role and
        // instance assignments, including legacy name-prefixed ownership.
        let form = this.resetPasswordValues();
        return {
            password: form.password,
        };
    }

    template() {
        return this.compile(`
        <div class="modal-dialog modal-dialog-centered model-md" role="document">
        <div class="modal-content">
            <form name="user-password-reset">
            <div class="modal-header">
                <h7 class="modal-title page-head">
                    <span class="page-mark tone-amber"><i class="bi bi-key" aria-hidden="true"></i></span>
                    <span>{{'reset password' | i}} <b class="js-user-name"></b></span>
                </h7>
            </div>
            <div class="modal-body">
                <div class="alert alert-warning py-1 px-2 small" role="alert">
                    {{'reset password signs out' | i}}
                </div>
                <div class="form-group">
                    <label for="resetUserPassword" class="col-form-label-sm">{{'new password' | i}}</label>
                    <input type="password" class="form-control form-control-sm" id="resetUserPassword"
                           name="password" value="" autocomplete="new-password" autofocus/>
                </div>
                <div class="form-group">
                    <label for="resetUserRepeat" class="col-form-label-sm">{{'repeat new password' | i}}</label>
                    <input type="password" class="form-control form-control-sm" id="resetUserRepeat"
                           name="repeat" value="" autocomplete="new-password"/>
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
