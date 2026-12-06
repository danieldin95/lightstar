import {FormModalWid} from "../form/formmodal.js";
import {Toast} from "../../lib/toast.js";
import {Utils} from "../../lib/utils.js";

// Shared base for the user management dialogs. The default FormModalWid
// finish button submits and closes immediately; the user dialogs validate
// first and let the API success callback close the dialog so an error keeps
// the form open with the typed values intact.
export class UserFormWid extends FormModalWid {
    constructor(props) {
        super(props);
        this.user = null;
    }

    loading() {
        super.loading();

        // Replace the base finish handler (submit + hide) with a validating
        // one that only submits; the caller hides the dialog on success.
        // Binding directly on the button also stops the delegated base
        // handler from closing the dialog before the request completes.
        this.container().off('click.formmodal', '[name=finish-btn]');
        this.view.find('[name=finish-btn]').off('click.userform').on('click.userform', (e) => {
            e.preventDefault();
            e.stopPropagation();
            let error = this.validate();
            if (error) {
                Toast.show("warning", error);
                return;
            }
            this.submit();
        });
    }

    // Return a translated message when the form is invalid, "" otherwise.
    validate() {
        return "";
    }

    values() {
        return Utils.toJSON($(this.forms).serializeArray());
    }

    typeValue() {
        let value = $(this.forms).find("select[name='type']").val();
        return value === "admin" ? "admin" : "guest";
    }

    bindRoleToggle() {
        let selector = $(this.forms).find("select[name='type']");
        selector.off("change.usertype").on("change.usertype", () => this.syncRole());
        this.syncRole();
    }

    syncRole() {
        let admin = this.typeValue() === "admin";
        this.view.find(".js-assign-section").toggleClass("d-none", admin);
        this.view.find(".js-assign-note").toggleClass("d-none", !admin);
    }

    // Selected instance grants from the shared picker, if mounted.
    instances() {
        if (this.assign) {
            return this.assign.values();
        }
        return [];
    }

    resetPasswordValues() {
        let form = this.values();
        return {
            password: form.password || "",
            repeat: form.repeat || "",
        };
    }
}
