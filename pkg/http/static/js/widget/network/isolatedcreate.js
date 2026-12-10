import {FormModalWid} from "../form/formmodal.js";
import {Option} from "../option.js";


export class IsolatedCreateWid extends FormModalWid {
    //
    constructor (props) {
        super(props);

        this.render();
        this.loading();
    }

    render() {
        super.render();
        let prefix = {
            fresh: function() {
                this.selector.find('option').remove();
                for (let i = 26; i >= 8; i--) {
                    let alias = "/"+i;
                    this.selector.append(new Option(alias, i));
                }
                this.selector.find('option[value=24]').prop('selected', true);
            },
            selector: this.view.find("select[name='prefix']"),
        };
        prefix.fresh();
    }

    template() {
        return this.compile(`
        <div class="modal-dialog modal-dialog-centered create-modal model-md" role="document">
        <div class="modal-content">
            <div class="modal-header">
                <h7 class="modal-title page-head">
                    <span class="page-mark tone-emerald"><i class="bi bi-diagram-3" aria-hidden="true"></i></span>
                    <span>{{'create isolated network' | i}}</span>
                </h7>
            </div>
            <div id="" class="modal-body form-body">
                <form>
                    <input type="text" class="d-none" name="mode" value=""/>
                    <div class="form-group">
                        <label for="isolated-name" class="col-form-label-sm ">{{'network name' | i}}</label>
                        <div class="input-group">
                            <input type="text" class="form-control form-control-sm" id="isolated-name" name="name" value=""/>
                        </div>
                    </div>
                    <div class="form-group">
                        <label for="isolated-address" class="col-form-label-sm">{{'interface address for bridge' | i}}</label>
                        <div class="input-group">
                            <input type="text" class="form-control form-control-sm" id="isolated-address"
                                   name="address" value="" placeholder="192.168.2.1"/>
                            <select class="select-unit-right" name="prefix">
                                <option value="24" selected>/24</option>
                            </select>
                        </div>
                    </div>
                    <div class="form-group">
                        <label for="isolated-range" class="col-form-label-sm">{{'address range for dhcp' | i}}</label>
                        <div class="input-group">
                            <textarea type="text" class="form-control form-control-sm" id="isolated-range"
                                name="range" rows="3" placeholder="192.168.2.10,192.168.2.200"></textarea>
                        </div>
                        <small class="form-text text-muted">{{'dhcp range hint' | i}}</small>
                    </div>
                </form>
            </div>
            <div id="" class="modal-footer">
                <button name="cancel-btn" class="btn btn-outline-dark btn-sm">{{'cancel' | i}}</button>
                <button name="finish-btn" class="btn btn-outline-success btn-sm">{{'create' | i}}</button>
            </div>
        </div>
        </div>`);
    }
}
