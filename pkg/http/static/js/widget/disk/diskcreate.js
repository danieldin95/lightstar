import {FormModalWid} from "../form/formmodal.js";
import {Option} from "../option.js";


export class DiskCreateWid extends FormModalWid {
    //
    constructor (props) {
        super(props);
        this.usedPciSeqs = new Set();
        this.usedDriveSeqs = new Set();

        this.render();
        this.loading();
    }

    setUsedSeqs({pciSeqs, driveSeqs}) {
        this.usedPciSeqs = new Set(pciSeqs || []);
        this.usedDriveSeqs = new Set(driveSeqs || []);
        // Refreshing the options in place keeps the dialog's .modal-dialog
        // alive during Bootstrap's opening transition.
        this.renderSeqOptions();
    }

    renderSeqOptions() {
        let seqSelector = this.view.find("select[name='seq']");
        seqSelector.find("option").remove();
        let bus = this.view.find("select[name='bus']").val();
        let usedSeqs = (bus === 'ide') ? this.usedDriveSeqs : this.usedPciSeqs;

        console.log("diskcreate.renderSeqOptions", bus, usedSeqs);
        for (let i = 1; i < 16; i++) {
            if (!usedSeqs.has(i)) {
                seqSelector.append(new Option(i, i));
            }
        }
    }

    render() {
        super.render();
        this.renderSeqOptions();
        this.view.find("select[name='bus']").off('change.disk-seq').on('change.disk-seq', () => {
            this.renderSeqOptions();
        });
    }

    template() {
        return this.compile(`
        <div class="modal-dialog modal-dialog-centered model-md" role="document">
        <div class="modal-content">
            <div class="modal-header">
                <h7 class="modal-title page-head">
                    <span class="page-mark tone-violet"><i class="bi bi-hdd" aria-hidden="true"></i></span>
                    <span>{{'add disk' | i}}</span>
                </h7>
            </div>
            <div id="" class="modal-body">
                <form name="disk-new">
                    <div class="form-group">
                        <label for="bus" class="col-form-label-sm ">{{'target bus' | i}}</label>
                        <div class="input-group">
                            <select class="select-lg" id="bus" name="bus">
                                <option value="virtio" selected>VirtIO</option>
                                <option value="scsi">SCSI</option>
                                <option value="ide">IDE</option>
                            </select>  
                        </div>            
                    </div>
                    <div class="form-group">
                        <label for="size" class="col-form-label-sm">{{'disk size' | i}}</label>
                        <div class="input-group">
                            <input type="text" class="form-control form-control-sm" id="size" name="size" value="10"/>
                            <select class="select-unit-right" name="sizeUnit">
                                <option value="Mib">MiB</option>
                                <option value="GiB" selected>GiB</option>
                                <option value="TiB">TiB</option>
                            </select>
                        </div>
                    </div>
                    <div class="form-group">
                        <label for="seq" class="col-form-label-sm ">{{'sequence number' | i}}</label>
                        <div class="input-group">
                            <!-- The sequence number is 1-based: 1 is vda/hda,
                                 the API rejects 0. -->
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
                <button name="cancel-btn" class="btn btn-outline-dark btn-sm">{{'cancel' | i}}</button>
                <button name="finish-btn" class="btn btn-outline-success btn-sm">{{'add' | i}}</button>
            </div>
        </div>
        </div>`);
    }
}
