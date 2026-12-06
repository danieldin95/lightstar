import {UserFormWid} from "./userform.js";
import {InstanceAssignWid} from "./instanceassign.js";
import {I18N} from "../../lib/i18n.js";

export class UserEditWid extends UserFormWid {
    // {
    //   id: '#editUserModal',
    // }
    constructor(props) {
        super(props);
        this.render();
        this.loading();
    }

    render() {
        super.render();
        this.assign = new InstanceAssignWid({id: `${this.id} .js-instance-assign`});
        this.bindRoleToggle();
    }

    setUser(user) {
        this.user = user || null;
        let role = user && user.type === "admin" ? "admin" : "guest";
        this.view.find("select[name='type']").val(role);
        this.view.find(".js-user-name").text(user && user.name ? user.name : "");
        let legacy = !!user && (user.legacy === true || !Array.isArray(user.instances));
        this.view.find(".js-legacy-note").toggleClass("d-none", !legacy);
        this.view.find(".js-legacy-convert").prop("checked", false);
        let grants = user && Array.isArray(user.instances) ? user.instances : [];
        this.assign.setGrants(grants);
        this.syncRole();
    }

    userName() {
        return this.user && this.user.name ? this.user.name : "";
    }

    validate() {
        if (!this.userName()) {
            return I18N.i("user operation failed");
        }
        let role = this.typeValue();
        if (role !== "admin" && role !== "guest") {
            return I18N.i("user operation failed");
        }
        return "";
    }

    data() {
        // An omitted/null instances field keeps the stored assignments. That
        // is what legacy users (instances = null, name-prefixed ownership)
        // need when the picker was not changed to an explicit list.
        let instances = this.instances();
        let legacy = this.user && (this.user.legacy === true || !Array.isArray(this.user.instances));
        let convert = this.view.find(".js-legacy-convert").prop("checked") === true;
        return {
            type: this.typeValue(),
            instances: (legacy && !convert && instances.length === 0) ? null : instances,
            password: "",
        };
    }

    template() {
        return this.compile(`
        <div class="modal-dialog modal-dialog-centered modal-lg" role="document">
        <div class="modal-content">
            <form name="user-edit">
            <div class="modal-header">
                <h7 class="modal-title page-head">
                    <span class="page-mark tone-brand"><i class="bi bi-person-gear" aria-hidden="true"></i></span>
                    <span>{{'edit user' | i}} <b class="js-user-name"></b></span>
                </h7>
            </div>
            <div class="modal-body">
                <div class="alert alert-warning py-1 px-2 small" role="alert">
                    {{'edit account signs out' | i}}
                </div>
                <div class="form-group">
                    <label for="editUserType" class="col-form-label-sm">{{'role' | i}}</label>
                    <select class="form-control form-control-sm select-lg" id="editUserType" name="type">
                        <option value="guest">{{'guest role' | i}}</option>
                        <option value="admin">{{'administrator' | i}}</option>
                    </select>
                </div>
                <div class="form-group js-assign-section">
                    <label class="col-form-label-sm">{{'instance assignment' | i}}</label>
                    <div class="js-instance-assign"></div>
                    <small class="form-text text-muted">{{'no instances assigned' | i}}</small>
                </div>
                <div class="form-group js-legacy-note d-none">
                    <div class="alert alert-warning py-1 px-2 small" role="alert">
                        {{'legacy ownership note' | i}}
                    </div>
                    <div class="form-check">
                        <input type="checkbox" class="form-check-input js-legacy-convert" id="convertLegacy">
                        <label class="form-check-label col-form-label-sm" for="convertLegacy">
                            {{'replace legacy ownership' | i}}
                        </label>
                    </div>
                </div>
                <small class="form-text text-muted js-assign-note d-none">{{'administrators access all instances' | i}}</small>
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
