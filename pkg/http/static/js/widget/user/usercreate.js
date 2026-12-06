import {UserFormWid} from "./userform.js";
import {InstanceAssignWid} from "./instanceassign.js";
import {I18N} from "../../lib/i18n.js";

const NAME_PATTERN = /^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$/;

export class UserCreateWid extends UserFormWid {
    // {
    //   id: '#createUserModal',
    // }
    constructor(props) {
        super(props);
        this.render();
        this.loading();
        $(this.id).off('show.bs.modal.usercreate').on('show.bs.modal.usercreate', () => {
            this.resetForm();
        });
    }

    render() {
        super.render();
        this.assign = new InstanceAssignWid({id: `${this.id} .js-instance-assign`});
        this.bindRoleToggle();
    }

    resetForm() {
        let form = this.view.find("form")[0];
        if (form && typeof form.reset === "function") {
            form.reset();
        }
        this.view.find("select[name='type']").val("guest");
        this.assign.clear();
        this.syncRole();
    }

    validate() {
        let form = this.values();
        let name = (form.name || "").trim();
        if (!name) {
            return I18N.i("username required");
        }
        if (!NAME_PATTERN.test(name)) {
            return I18N.i("username hint");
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
        let form = this.values();
        return {
            name: (form.name || "").trim(),
            type: this.typeValue(),
            password: form.password || "",
            instances: this.instances(),
        };
    }

    template() {
        return this.compile(`
        <div class="modal-dialog modal-dialog-centered modal-lg" role="document">
        <div class="modal-content">
            <form name="user-create">
            <div class="modal-header">
                <h7 class="modal-title page-head">
                    <span class="page-mark tone-brand"><i class="bi bi-person-plus" aria-hidden="true"></i></span>
                    <span>{{'create user' | i}}</span>
                </h7>
            </div>
            <div class="modal-body">
                <div class="form-row">
                    <div class="form-group col-12 col-md-6">
                        <label for="userName" class="col-form-label-sm">{{'username' | i}}</label>
                        <input type="text" class="form-control form-control-sm" id="userName" name="name"
                               value="" maxlength="64" pattern="[A-Za-z0-9][A-Za-z0-9_.-]{0,63}"
                               autocomplete="off" autofocus/>
                        <small class="form-text text-muted">{{'username hint' | i}}</small>
                    </div>
                    <div class="form-group col-12 col-md-6">
                        <label for="userType" class="col-form-label-sm">{{'role' | i}}</label>
                        <select class="form-control form-control-sm select-lg" id="userType" name="type">
                            <option value="guest" selected>{{'guest role' | i}}</option>
                            <option value="admin">{{'administrator' | i}}</option>
                        </select>
                    </div>
                </div>
                <div class="form-row">
                    <div class="form-group col-12 col-md-6">
                        <label for="userPassword" class="col-form-label-sm">{{'password' | i}}</label>
                        <input type="password" class="form-control form-control-sm" id="userPassword"
                               name="password" value="" autocomplete="new-password"/>
                    </div>
                    <div class="form-group col-12 col-md-6">
                        <label for="userRepeat" class="col-form-label-sm">{{'repeat new password' | i}}</label>
                        <input type="password" class="form-control form-control-sm" id="userRepeat"
                               name="repeat" value="" autocomplete="new-password"/>
                    </div>
                </div>
                <div class="form-group js-assign-section">
                    <label class="col-form-label-sm">{{'instance assignment' | i}}</label>
                    <div class="js-instance-assign"></div>
                    <small class="form-text text-muted">{{'no instances assigned' | i}}</small>
                </div>
                <small class="form-text text-muted js-assign-note d-none">{{'administrators access all instances' | i}}</small>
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
