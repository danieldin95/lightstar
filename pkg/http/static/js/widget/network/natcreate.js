import {FormModalWid} from "../form/formmodal.js";
import {Option} from "../option.js";


export class NATCreateWid extends FormModalWid {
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
                    <span>{{'create nat network' | i}}</span>
                </h7>
            </div>
            <div class="modal-body form-body">
                <form>
                    <section class="card">
                        <h2 class="card-header">{{'bridge' | i}}</h2>
                        <div class="card-body">
                    <input type="text" class="d-none" name="mode" value="nat"/>
                    <div class="form-group">
                        <label for="nat-name" class="">{{'network name' | i}}</label>
                        <div class="input-group">
                            <input type="text" class="form-control form-control-sm" id="nat-name" name="name" value=""/>
                        </div>
                    </div>
                    <div class="form-group">
                        <label for="nat-address" class="">{{'interface address for bridge' | i}}</label>
                        <div class="input-group">
                            <input type="text" class="form-control form-control-sm" id="nat-address"
                                   name="address" value="" placeholder="192.168.100.1"/>
                            <select class="select-unit-right" name="prefix">
                                <option value="24" selected>/24</option>
                            </select>
                         </div>
                    </div>
                        </div>
                    </section>
                    <section class="card">
                        <h2 class="card-header">{{'address' | i}}</h2>
                        <div class="card-body">
                    <div class="form-group">
                        <label for="nat-range" class="col-form-label-sm">{{'address range for dhcp' | i}}</label>
                        <div class="input-group">
                            <textarea type="text" class="form-control form-control-sm" id="nat-range"
                                name="range" rows="3" placeholder="192.168.100.100,192.168.100.200"></textarea>
                        </div>
                        <small class="form-text text-muted">{{'dhcp range hint' | i}}</small>
                    </div>
                    <div class="form-group">
                        <label for="nat-dns" class="col-form-label-sm">{{'dns servers' | i}}</label>
                        <div class="input-group">
                            <input type="text" class="form-control form-control-sm" id="nat-dns"
                                   name="dns" value="" placeholder="8.8.8.8, 1.1.1.1"/>
                        </div>
                        <small class="form-text text-muted">{{'dns servers hint' | i}}</small>
                    </div>
                    <div class="form-group">
                        <label for="nat-domain" class="col-form-label-sm">{{'dns domain' | i}}</label>
                        <div class="input-group">
                            <input type="text" class="form-control form-control-sm" id="nat-domain"
                                   name="domain" value="" placeholder="lab.local"/>
                        </div>
                        <small class="form-text text-muted">{{'dns domain hint' | i}}</small>
                    </div>
                        </div>
                    </section>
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
