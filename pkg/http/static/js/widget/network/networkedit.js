import {FormModalWid} from "../form/formmodal.js";
import {Option} from "../option.js";

// The network editor shows everything the API can change: address, prefix,
// DHCP range, DNS servers and the DNS domain. The bridge (and the network
// name) are structural: libvirt cannot rename them in place, so the form shows
// the bridge read-only and the dialog reuses the network's own definition.
export class NetworkEditWid extends FormModalWid {
    constructor(props) {
        super(props);
        this.network = null;
        this.render();
        this.loading();
    }

    fillPrefix(prefix) {
        const select = this.view.find("select[name='prefix']");
        select.empty();
        for (let i = 30; i >= 8; i--) {
            select.append(new Option("/" + i, String(i)));
        }
        let value = String(prefix || "24");
        if (select.find(`option[value='${value}']`).length === 0) {
            select.append(new Option("/" + value, value));
        }
        select.val(value);
    }

    // open fills the form from the network returned by GET /api/network/{id}.
    open(net) {
        if (!net) {
            return;
        }
        this.network = net;
        this.fillPrefix(net.prefix || prefixOfNetmask(net.netmask) || "24");
        this.view.find("[data-network-name]").text(net.name || "-");
        this.view.find("[data-edit-bridge]").val(net.bridge || "-");
        this.view.find("input[name='address']").val(net.address || "");
        this.view.find("textarea[name='range']").val((net.range || [])
            .filter((range) => range && range.start)
            .map((range) => `${range.start},${range.end || ""}`)
            .join("\n"));
        this.view.find("input[name='dns']").val((net.dns || []).join(", "));
        this.view.find("input[name='domain']").val(net.domain || "");
        // Isolated networks have no upstream, so DNS fields only apply to NAT.
        this.view.find("[data-dns-fields]").toggle((net.mode || "") === "nat");
        this.container().modal("show");
    }

    template() {
        return this.compile(`
        <div class="modal-dialog modal-dialog-centered create-modal model-md" role="document">
        <div class="modal-content">
            <div class="modal-header">
                <h7 class="modal-title page-head">
                    <span class="page-mark tone-emerald"><i class="bi bi-pencil" aria-hidden="true"></i></span>
                    <span>{{'edit network' | i}} <code class="text-muted" data-network-name></code></span>
                </h7>
            </div>
            <div class="modal-body form-body">
                <form>
                    <div class="form-group">
                        <label for="edit-network-bridge" class="col-form-label-sm">{{'bridge' | i}}</label>
                        <input type="text" class="form-control form-control-sm" id="edit-network-bridge"
                               name="bridge" value="" disabled data-edit-bridge/>
                        <small class="form-text text-muted">{{'bridge not editable' | i}}</small>
                    </div>
                    <div class="form-group">
                        <label for="edit-network-address" class="col-form-label-sm">{{'interface address for bridge' | i}}</label>
                        <div class="input-group">
                            <input type="text" class="form-control form-control-sm" id="edit-network-address"
                                   name="address" value="" placeholder="192.168.100.1"/>
                            <select class="select-unit-right" name="prefix">
                                <option value="24" selected>/24</option>
                            </select>
                        </div>
                    </div>
                    <div class="form-group">
                        <label for="edit-network-range" class="col-form-label-sm">{{'address range for dhcp' | i}}</label>
                        <div class="input-group">
                            <textarea type="text" class="form-control form-control-sm" id="edit-network-range"
                                name="range" rows="3" placeholder="192.168.100.100,192.168.100.200"></textarea>
                        </div>
                        <small class="form-text text-muted">{{'dhcp range hint' | i}}</small>
                    </div>
                    <div data-dns-fields>
                        <div class="form-group">
                            <label for="edit-network-dns" class="col-form-label-sm">{{'dns servers' | i}}</label>
                            <div class="input-group">
                                <input type="text" class="form-control form-control-sm" id="edit-network-dns"
                                       name="dns" value="" placeholder="8.8.8.8, 1.1.1.1"/>
                            </div>
                            <small class="form-text text-muted">{{'dns servers hint' | i}}</small>
                        </div>
                        <div class="form-group">
                            <label for="edit-network-domain" class="col-form-label-sm">{{'dns domain' | i}}</label>
                            <div class="input-group">
                                <input type="text" class="form-control form-control-sm" id="edit-network-domain"
                                       name="domain" value="" placeholder="lab.local"/>
                            </div>
                            <small class="form-text text-muted">{{'dns domain hint' | i}}</small>
                        </div>
                    </div>
                    <small class="form-text text-warning">{{'network restart hint' | i}}</small>
                </form>
            </div>
            <div class="modal-footer">
                <button name="cancel-btn" class="btn btn-outline-dark btn-sm">{{'cancel' | i}}</button>
                <button name="finish-btn" class="btn btn-outline-success btn-sm">{{'save' | i}}</button>
            </div>
        </div>
        </div>`);
    }
}

function prefixOfNetmask(netmask) {
    if (!netmask) {
        return "";
    }
    return String(netmask.split(".").map(Number)
        .map((part) => (part >>> 0).toString(2))
        .join("").split("1").length - 1);
}
