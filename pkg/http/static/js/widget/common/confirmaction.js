import {FormModalWid} from "../form/formmodal.js";
import {I18N} from "../../lib/i18n.js";

export class ConfirmActionWid extends FormModalWid {
    constructor(props) {
        super(props);
        this.render();
        this.loading();
        this.setAction(props.action, props.name);
    }

    setAction(action, name) {
        const destroy = action === "destroy";
        this.view.find(".modal-title").text(I18N.i(destroy ? "confirm destruction" : "confirm removal"));
        this.view.find("[data-confirm-prompt]").text(I18N.i(destroy ? "are you sure you want to destroy" : "are you sure you want to remove"));
        this.view.find("[data-confirm-name]").text(name || "");
    }

    template() {
        return this.compile(`
        <div class="modal-dialog modal-dialog-centered model-md" role="document">
        <div class="modal-content">
            <div class="modal-header">
                <h7 class="modal-title text-danger"></h7>
            </div>
            <div class="modal-body">
                <p class="text-center font-weight-normal">
                    <span data-confirm-prompt></span>
                    <span class="font-weight-bold" data-confirm-name></span>{{'?' | i}}
                </p>
            </div>
            <div class="modal-footer">
                <button name="cancel-btn" class="btn btn-outline-dark btn-sm">{{'cancel' | i}}</button>
                <button name="finish-btn" class="btn btn-outline-danger btn-sm">{{'confirm' | i}}</button>
            </div>
        </div>
        </div>`);
    }
}
