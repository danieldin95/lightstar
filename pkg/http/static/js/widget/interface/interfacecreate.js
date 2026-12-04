import {FormModalWid} from "../form/formmodal.js";
import {Option} from "../option.js";
import {BridgeApi} from "../../api/bridgeapi.js";
import {SRIOVApi} from "../../api/sriovapi.js";
import {I18N} from "../../lib/i18n.js";


export class InterfaceCreateWid extends FormModalWid {
    //
    constructor (props) {
        super(props);
        this.usedPciSeqs = new Set();
        this.vfAvailable = false;
        this.sriovSeq = 0;
        this.sriovLoaded = false;
        this.sriovError = false;
        this.freeVFs = [];

        this.render();
        this.loading();
    }

    setUsedSeqs({pciSeqs}) {
        this.usedPciSeqs = new Set(pciSeqs || []);
        this.sriovLoaded = false;
        // Update the options in place. A full render here replaces the
        // .modal-dialog while the dialog is still opening, which cancels
        // Bootstrap's transition and leaves the modal stuck (cancel then
        // cannot be reopened).
        this.renderSeqOptions();
        this.renderVFOptions();
        this.syncMode();
        this.loadSRIOV();
    }

    renderSeqOptions() {
        let seqSelector = this.view.find("select[name='seq']");
        let current = seqSelector.val();
        seqSelector.find("option").remove();
        for (let i = 1; i < 17; i++) {
            if (!this.usedPciSeqs.has(i)) {
                seqSelector.append(new Option(i, i));
            }
        }
        if (current && !this.usedPciSeqs.has(Number(current))) {
            seqSelector.val(current);
        }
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
            selector: this.view.find("[data-bridge-source]"),
        };

        this.renderSeqOptions();
        iface.fresh();
        this.view.find("select[name='type']").on("change", () => this.syncMode());
        this.renderVFOptions();
        this.loadSRIOV();
    }

    syncMode() {
        const hostdev = this.view.find("select[name='type']").val() === "hostdev";
        this.view.find("[data-bridge-fields]").toggleClass("d-none", hostdev);
        this.view.find("[data-bridge-fields]").find("select,input").prop("disabled", hostdev);
        this.view.find("[data-sriov-fields]").toggleClass("d-none", !hostdev);
        this.view.find("[data-sriov-fields]").find("select,input").prop("disabled", !hostdev);
        this.view.find("[data-sriov-source]").prop("disabled", !hostdev || !this.vfAvailable);
        const finishDisabled = hostdev && !this.vfAvailable;
        this.view.find("[name=finish-btn]")
            .prop("disabled", finishDisabled)
            .toggleClass("disabled", finishDisabled);
    }

    renderVFOptions() {
        const selector = this.view.find("[data-sriov-source]");
        selector.empty();
        if (!this.sriovLoaded) {
            selector.append(new Option(I18N.i("loading"), ""));
            this.vfAvailable = false;
            return;
        }
        if (this.sriovError) {
            selector.append(new Option(I18N.i("sriov unavailable"), ""));
            this.vfAvailable = false;
            return;
        }
        if (this.freeVFs.length === 0) {
            selector.append(new Option(I18N.i("no sriov vfs"), ""));
            this.vfAvailable = false;
            return;
        }
        for (const {port, vf} of this.freeVFs) {
            const label = `${port.name} vf${vf.index} · ${vf.name || vf.pci}`;
            selector.append(new Option(label, vf.name || vf.pci));
        }
        this.vfAvailable = true;
    }

    loadSRIOV() {
        const seq = ++this.sriovSeq;
        new SRIOVApi({silent: true}).list(({resp}) => {
            if (seq !== this.sriovSeq) {
                return;
            }
            const ports = (resp && resp.ports) ? resp.ports : [];
            const free = [];
            for (const port of ports) {
                for (const vf of (port.vfs || [])) {
                    if (!vf.guest) {
                        free.push({port, vf});
                    }
                }
            }
            this.freeVFs = free;
            this.sriovError = false;
            this.sriovLoaded = true;
            this.renderVFOptions();
            this.syncMode();
        }, () => {
            if (seq !== this.sriovSeq) {
                return;
            }
            this.freeVFs = [];
            this.sriovError = true;
            this.sriovLoaded = true;
            this.renderVFOptions();
            this.syncMode();
        });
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
                    <label for="interface-type" class="col-form-label-sm">{{'interface type' | i}}</label>
                    <div class="input-group">
                        <select class="select-lg" id="interface-type" name="type">
                            <option value="bridge" selected>{{'linux bridge' | i}}</option>
                            <option value="hostdev">{{'sr-iov vf' | i}}</option>
                        </select>
                    </div>
                </div>
                <div data-bridge-fields>
                    <div class="form-group">
                        <label for="model" class="col-form-label-sm">{{'target model' | i}}</label>
                        <div class="input-group">
                            <select class="select-lg" id="model" name="model">
                                <option value="virtio" selected>VirtIO</option>
                                <option value="rtl8139">Realtek rtl8139</option>
                                <option value="e1000">Intel e1000</option>
                            </select>
                        </div>
                    </div>
                    <div class="form-group">
                        <label for="source" class="col-form-label-sm">{{'bridge name' | i}}</label>
                        <div class="input-group">
                            <select class="select-lg" id="source" name="source" data-bridge-source>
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
                </div>
                <div class="d-none" data-sriov-fields>
                    <div class="form-group">
                        <label for="vf-source" class="col-form-label-sm">{{'sr-iov vf' | i}}</label>
                        <div class="input-group">
                            <select class="select-lg" id="vf-source" name="source" data-sriov-source>
                            </select>
                        </div>
                        <div class="form-text text-muted">{{'sriov hint' | i}}</div>
                    </div>
                    <div class="form-group">
                        <label for="vf-mac" class="col-form-label-sm">{{'mac address' | i}}</label>
                        <div class="input-group">
                            <input class="form-control form-control-sm" id="vf-mac" name="address"
                                   autocomplete="off" placeholder="{{'optional' | i}}">
                        </div>
                    </div>
                    <div class="form-group">
                        <label for="vf-vlan" class="col-form-label-sm">{{'vlan id' | i}}</label>
                        <div class="input-group">
                            <input class="form-control form-control-sm" id="vf-vlan" name="vlan"
                                   type="number" min="0" max="4094" value="0" autocomplete="off">
                        </div>
                    </div>
                </div>
            </form>
            </div>
            <div id="" class="modal-footer">
                <button type="button" name="cancel-btn" class="btn btn-outline-dark btn-sm">{{'cancel' | i}}</button>
                <button type="button" name="finish-btn" class="btn btn-outline-success btn-sm">{{'add' | i}}</button>
            </div>
        </div>
        </div>`);
    }
}
