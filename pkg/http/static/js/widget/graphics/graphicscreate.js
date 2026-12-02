import {FormModalWid} from "../form/formmodal.js";


export class GraphicsCreateWid extends FormModalWid {
    //
    constructor (props) {
        super(props);

        this.render();
        this.loading();
    }

    template() {
        return this.compile(`
        <div class="modal-dialog modal-dialog-centered model-md" role="document">
        <div class="modal-content">
            <div class="modal-header">
                <h7 class="modal-title page-head">
                    <span class="page-mark tone-sky"><i class="bi bi-display" aria-hidden="true"></i></span>
                    <span>{{'add graphics' | i}}</span>
                </h7>
            </div>
            <div id="" class="modal-body">
                <form name="disk-new">
                    <input type="text" class="d-none" name="autoport" value="yes"/>
                    <div class="form-group">
                        <label for="type" class="col-form-label-sm ">{{'type' | i}}</label>
                        <div class="input-group">
                            <select class="select-lg" id="type" name="type">
                                <option value="vnc" selected>VNC</option>
                                <option value="spice">Spice</option>
                            </select>
                        </div>
                    </div>
                </form>
            </div>
            <div id="" class="modal-footer">
                <button name="cancel-btn" class="btn btn-outline-dark btn-sm">{{'cancel' | i}}</button>
                <button name="finish-btn" class="btn btn-outline-success btn-sm">{{'finish' | i}}</button>
            </div>
        </div>
        </div>`);
    }
}
