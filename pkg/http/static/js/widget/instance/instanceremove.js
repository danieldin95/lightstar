import {FormModalWid} from "../form/formmodal.js";


export class InstanceRemoveWid extends FormModalWid {
    //
    constructor (props) {
        super(props);
        this.name = props.name;
        this.uuid = props.uuid;
        this.render();
        this.loading();
    }

    template() {
        return this.compile(`
        <div class="modal-dialog modal-dialog-centered model-md" role="document">
        <div class="modal-content">
            <div class="modal-header">
                <h7 class="modal-title text-danger" id="">{{'confirm removal' | i}}</h7>
            </div>
            <div id="" class="modal-body">
                <p class="text-center font-weight-normal">
                   {{'are you sure you want to remove' | i}} <span class="font-weight-bold">${this.name}</span class="font-weight-bold">{{'?' | i}}
                </p>
                <p class="text-center font-weight-light">
                  {{'if you confirm to remove it, all data of this guest will be clear.' | i}}
                </p>
            </div>
            <div id="" class="modal-footer">
                <button name="cancel-btn" class="btn btn-outline-dark btn-sm">{{'cancel' | i}}</button>
                <button name="finish-btn" class="btn btn-outline-danger btn-sm">{{'confirm' | i}}</button>
            </div>
        </div>
        </div>`);
    }
}
