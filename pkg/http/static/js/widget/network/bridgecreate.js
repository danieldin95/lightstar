import {FormModalWid} from "../form/formmodal.js";
import {BridgeApi} from "../../api/bridgeapi.js";
import {I18N} from "../../lib/i18n.js";


export class BridgeCreateWid extends FormModalWid {
    //
    constructor (props) {
        super(props);
        this.api = new BridgeApi({silent: true});
        this.bridgeSeq = 0;

        this.render();
        this.loading();
        this.container().on("show.bs.modal.bridgecreate", () => this.loadBridges());
    }

    loadBridges() {
        const seq = ++this.bridgeSeq;
        const select = this.view.find("select[name='bridge']");
        const submit = this.view.find("[name=finish-btn]");
        const hint = this.view.find("[data-bridge-hint]");
        select.prop("disabled", true).empty()
            .append(new Option(I18N.i("loading bridges"), ""));
        submit.prop("disabled", true);
        hint.removeClass("text-danger").text("");
        this.api.list(({resp}) => {
            if (seq !== this.bridgeSeq) {
                return;
            }
            const bridges = (Array.isArray(resp) ? resp : [])
                .filter((bridge) => bridge && bridge.node && bridge.type === "bridge" && !bridge.network);
            select.empty();
            if (bridges.length === 0) {
                select.append(new Option(I18N.i("no host-only bridges"), ""));
                select.prop("disabled", true);
                hint.addClass("text-danger").text(I18N.i("create host bridge first"));
                submit.prop("disabled", true);
                return;
            }
            for (const bridge of bridges) {
                select.append(new Option(bridge.name, bridge.name));
            }
            select.prop("disabled", false);
            hint.text(I18N.i("host-only bridge hint"));
            submit.prop("disabled", false);
        }, () => {
            if (seq !== this.bridgeSeq) {
                return;
            }
            select.empty().append(new Option(I18N.i("load bridges failed"), ""));
            select.prop("disabled", true);
            hint.addClass("text-danger").text(I18N.i("load bridges failed"));
            submit.prop("disabled", true);
        });
    }

    template() {
        return this.compile(`
        <div class="modal-dialog modal-dialog-centered create-modal model-md" role="document">
        <div class="modal-content">
            <div class="modal-header">
                <h7 class="modal-title page-head">
                    <span class="page-mark tone-emerald"><i class="bi bi-diagram-3" aria-hidden="true"></i></span>
                    <span>{{'create linux bridge network' | i}}</span>
                </h7>
            </div>
            <div id="" class="modal-body">
                <form>
                    <input type="text" class="d-none" name="mode" value="bridge"/>
                    <input type="text" class="d-none" name="dhcp" value="no"/>
                    <div class="form-group">
                        <label for="bridge-name" class="col-form-label-sm ">{{'network name' | i}}</label>
                        <div class="input-group">
                            <input type="text" class="form-control form-control-sm" id="bridge-name" name="name" value=""/>
                        </div>
                    </div>
                    <div class="form-group">
                        <label for="bridge-host" class="col-form-label-sm ">{{'host-only linux bridge' | i}}</label>
                        <div class="input-group">
                            <select class="form-control form-control-sm" id="bridge-host" name="bridge" disabled>
                                <option value="">{{'loading bridges' | i}}</option>
                            </select>
                        </div>
                        <small class="form-text text-muted" data-bridge-hint></small>
                    </div>
                </form>
            </div>
            <div id="" class="modal-footer">
                <button name="cancel-btn" class="btn btn-outline-dark btn-sm">{{'cancel' | i}}</button>
                <button name="finish-btn" class="btn btn-outline-success btn-sm" disabled>{{'create' | i}}</button>
            </div>
        </div>
        </div>`);
    }
}
