import {FormModalWid} from "../form/formmodal.js";
import {Option} from "../option.js";


export class InstanceSetWid extends FormModalWid {
    //
    constructor (props) {
        super(props);

        this.cpu = props.data.maxCpu || 0;
        this.mem = props.data.maxMem ?  props.data.maxMem / 1024 : 0;
        this.cpuMode = props.data.cpuMode || 'host-model';
        this.arm = props.data.arch === "aarch64";
        this.render();
        this.loading();
    }

    render() {
        super.render();
        let cpu = this.view.find("select[name='cpu']");
        cpu.find("option").remove();
        for (let i = 1; i < 33; i++) {
            cpu.append(new Option(i, i));
        }
        cpu.val(this.cpu).change();
        let cpuMode = this.view.find("select[name='cpuMode']");
        if (this.arm) {
            cpuMode.empty().append(new window.Option(this.cpuMode, this.cpuMode)).prop("disabled", true);
        }
        cpuMode.val(this.cpuMode).change();
    }

    template() {
        return this.compile(`
        <div class="modal-dialog modal-dialog-centered model-md" role="document">
        <div class="modal-content">
            <div class="modal-header">
                <h7 class="modal-title page-head">
                    <span class="page-mark tone-sky"><i class="bi bi-sliders" aria-hidden="true"></i></span>
                    <span>{{'setting spec' | i}}</span>
                </h7>
            </div>
            <div id="" class="modal-body">
                <form>
                    <input type="text" class="d-none" name="mode" value=""/>
                    <div class="form-group">
                        <label for="cpuMode" class="col-form-label-sm">{{'processors' | i}}</label>
                        <div class="input-group">
                           <select class="form-control form-control-sm" id="cpuMode" name="cpuMode" value="${this.cpuMode}">
                                <option value="host-model" selected>Default</option>
                                <option value="host-passthrough">Host passthrough</option>
                            </select>
                            <select class="select-twice-md" id="cpu" name="cpu" value="${this.cpu}">
                                <option value="1">1</option>
                                <option value="2" selected>2</option>
                                <option value="3">3</option>
                                <option value="4">4</option>
                            </select>
                        </div>
                    </div>
                    <div class="form-group">
                        <label for="memSize" class="col-form-label-sm">{{'memory size' | i}}</label>
                        <div class="input-group">
                            <input type="text" class="form-control form-control-sm input-md" id="memSize"
                                   name="memSize" value="${this.mem}"/>
                            <select class="select-twice-md" name="memUnit">
                                <option value="MiB" selected>MiB</option>
                                <option value="GiB">GiB</option>
                            </select>
                        </div>
                    </div>
                </form>
            </div>
            <div id="" class="modal-footer">
                <button name="cancel-btn" class="btn btn-outline-dark btn-sm">{{'cancel' | i}}</button>
                <button name="finish-btn" class="btn btn-outline-success btn-sm">{{'save' | i}}</button>
            </div>
        </div>
        </div>`);
    }
}
