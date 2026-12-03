import {FormModalWid} from "../form/formmodal.js";
import {Option} from "../option.js";
import {BridgeApi} from "../../api/bridgeapi.js";


export class InterfaceCreateWid extends FormModalWid {
    //
    constructor (props) {
        super(props);
        this.usedPciSeqs = new Set();

        this.render();
        this.loading();
    }

    setUsedSeqs({pciSeqs}) {
        this.usedPciSeqs = new Set(pciSeqs || []);
        this.render();
        this.loading();
    }

    render() {
        super.render();
        let iface = {
            fresh: function () {
                let selector = this.selector;

                new BridgeApi().list((data) => {
                    selector.find("option").remove();
                    for (let e of data.resp) {
                        selector.append(Option(e.network ? `${e.network} #${e.name}` : e.name, e['name']));
                    }
                });
            },
            selector: this.view.find("select[name='source']"),
        };
        let cpu = {
            fresh: function() {
                this.selector.find('option').remove();
                for (let i = 1; i < 17; i++) {
                    if (!this.usedPciSeqs.has(i)) {
                        this.selector.append(new Option(i, i));
                    }
                }
            },
            selector: this.view.find("select[name='seq']"),
            usedPciSeqs: this.usedPciSeqs,
        };

        cpu.fresh();
        iface.fresh();
    }

    template() {
        return this.compile(`
        <div class="modal-dialog modal-dialog-centered model-md" role="document">
        <div class="modal-content">
            <div class="modal-header">
                <h7 class="modal-title page-head">
                    <span class="page-mark tone-amber"><i class="bi bi-plug" aria-hidden="true"></i></span>
                    <span>{{'add interface' | i}}</span>
                </h7>
            </div>
            <div id="" class="modal-body">
            <form>
                <div class="form-group">
                    <label for="model" class="col-form-label-sm">{{'target model' | i}}</label>
                    <div class="input-group">
                        <select class="select-lg" id="model" name="model">
                            <option value="virtio" selected>Linux Virtual IO</option>
                            <option value="rtl8139">Realtek rtl8139</option>
                            <option value="e1000">Intel e1000</option>
                        </select>
                    </div>
                </div>
                <div class="form-group">
                    <label for="source" class="col-form-label-sm">{{'bridge name' | i}}</label>
                    <div class="input-group">
                        <select class="select-lg" id="source" name="source">
                            <option value="ovs-br1">Open vSwitch #ovs-br1</option>
                            <option value="ovs-br2">Open vSwitch #ovs-br2</option>
                            <option value="br-mgt">Open vSwitch #br-mgt</option>
                        </select>
                    </div>
                </div>
                <div class="form-group">
                    <label for="seq" class="col-form-label-sm ">{{'sequence number' | i}}</label>
                    <div class="input-group">
                        <!-- PCI slots start at 1, the API rejects 0. -->
                        <select class="select-lg" id="seq" name="seq">
                            <option value="1" selected>1</option>
                            <option value="2">2</option>
                            <option value="3">3</option>
                        </select>
                    </div>
                </div>
            </form>
            </div>
            <div id="" class="modal-footer">
                <button type="button" name="cancel-btn" class="btn btn-outline-dark btn-sm">{{'cancel' | i}}</button>
                <button type="button" name="finish-btn" class="btn btn-outline-success btn-sm">{{'finish' | i}}</button>
            </div>
        </div>
        </div>`);
    }
}
