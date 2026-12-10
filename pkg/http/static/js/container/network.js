import {Container} from "./container.js"
import {Api} from "../api/api.js";
import {NetworkApi} from "../api/networkapi.js";
import {CollapseWid} from "../widget/collapse.js";
import {NetworkCtl as NetworkController} from "../controller/networkctl.js";
import {NetworkEditWid} from "../widget/network/networkedit.js";
import {Utils} from "../lib/utils.js";

export class Network extends Container {
    // {
    //    parent: "#container",
    //    uuid: "",
    //    default: "lease"
    // }
    constructor(props) {
        super(props);
        this.default = props.default || 'lease';
        this.uuid = props.uuid;
        this.current = "#network";

        this.render();
    }

    render() {
        new NetworkApi({uuids: this.uuid}).get(this, (e) => {
            this.title(e.resp.name);
            this.view = $(this.template(e.resp));
            this.view.find('#header #refresh').on('click', (e) => {
                this.render();
            });
            $(this.parent).html(this.view);
            this.loading(e.resp);
        });
    }

    loading(data) {
        // CollapseWid
        $(this.id('#collapseOver')).fadeIn('slow');
        $(this.id('#collapseOver')).collapse('show');
        new CollapseWid({
            pages: [
                {id: this.id('#collapseLea'), name: 'lease'},
            ],
            default: this.default,
            update: false,
        });

        new NetworkController({
            id: this.id(),
            header: {id: this.id("#header")},
            confirm: this.id("#confirmActionModal"),
            leases: {id: this.id("#leases")},
            ports: {
                id: this.id("#ports"),
                bridge: data.bridge,
            }
        });

        // Editing keeps the bridge and the name; the API updates the rest and
        // restarts an active network so the change takes effect.
        let editor = new NetworkEditWid({id: this.id('#editNetworkModal')});
        editor.onsubmit((e) => {
            new NetworkApi({uuids: this.uuid}).update(this.uuid, Utils.toJSON(e.form), () => {
                this.render();
            });
        });
        $(this.id('#edit')).on('click', () => editor.open(data));
    }

    template(v) {
        let dumpUrl = Api.path(`/api/network/${v.uuid}?format=xml`);

        let modeText = (v.mode === '' || v.mode === undefined || v.mode === null) ? 'isolated' : v.mode;
        let prefix = v.prefix || netmaskToPrefix(v.netmask);
        let addrText = v.address ? (v.address + (prefix ? "/" + prefix : "")) : "-";
        let dhcpText = "-";
        if (Array.isArray(v.range) && v.range.length > 0 && v.range[0].start) {
            dhcpText = `${v.range[0].start} - ${v.range[0].end || ""}`;
        }
        v.modeText = modeText;
        v.addrText = addrText;
        v.dhcpText = dhcpText;
        v.dnsText = (Array.isArray(v.dns) && v.dns.length > 0) ? v.dns.join(", ") : "-";
        v.domainText = v.domain || "-";
        // The bridge and the network name are structural; only NAT/isolated
        // networks have the IP settings the editor can change.
        v.editable = v.mode !== "bridge";

        return this.compile(`
        <div id="network" data="{{uuid}}" name="{{name}}" state="{{state}}" autostart="{{autostart}}">
        <div id="header" class="card shadow">
            <div class="card-header">
                <div class="text-left page-head">
                    <span class="page-mark tone-emerald"><i class="bi bi-diagram-3" aria-hidden="true"></i></span>
                    <a id="refresh" class="none" href="javascript:void(0)">{{name}}</a>
                </div>
            </div>
            <!-- Overview -->
            <div class="card-body">
                <!-- Header buttons -->
                <div class="row card-body-hdl">
                    <div class="col-auto mr-auto">
                        <button id="autostart" type="button" class="btn btn-outline-dark btn-sm">
                            <i class="bi bi-power" aria-hidden="true"></i>{{if autostart}}{{'disable autostart' | i}}{{else}}{{'enable autostart' | i}}{{/if}}
                        </button>
                        <div id="btns-more" class="btn-group btn-group-sm" role="group">
                            <button id="btns-more" type="button" class="btn btn-outline-dark dropdown-toggle"
                                    data-toggle="dropdown" aria-expanded="true" aria-expanded="false">
                                <i class="bi bi-three-dots" aria-hidden="true"></i>{{'actions' | i}}
                            </button>
                            <div name="btn-more" class="dropdown-menu" aria-labelledby="btns-more">
                                {{if editable}}
                                <a id="edit" class="dropdown-item" href="javascript:void(0)"><i class="bi bi-pencil" aria-hidden="true"></i>{{'edit' | i}}</a>
                                {{/if}}
                                <a id="dumpxml" class="dropdown-item" href="${dumpUrl}"><i class="bi bi-file-earmark-code" aria-hidden="true"></i>{{'dump xml' | i}}</a>
                                <div class="dropdown-divider"></div>
                                <a id="destroy" class="dropdown-item" href="javascript:void(0)"><i class="bi bi-x-octagon" aria-hidden="true"></i>{{'destroy' | i}}</a>
                                <a id="remove" class="dropdown-item" href="javascript:void(0)"><i class="bi bi-trash" aria-hidden="true"></i>{{'remove' | i}}</a>
                            </div>
                        </div>
                    </div>
                    <div class="col-auto">
                        <button id="refresh" type="button" class="btn btn-outline-dark btn-sm">
                            <i class="bi bi-arrow-clockwise" aria-hidden="true"></i>{{'refresh' | i}}
                        </button>
                    </div>
                </div>
                <div class="card-body-tbl">
                    <div class="res-overview">
                        <div class="res-head">
                            <span class="res-name" title="{{name}}">{{name}}</span>
                            <span class="res-state st-{{state}}">{{state}}</span>
                        </div>
                        <div class="res-metrics">
                            <div class="res-metric">
                                <span class="res-metric-label">{{'mode' | i}}</span>
                                <span class="res-metric-value">{{modeText}}</span>
                                <span class="res-metric-sub">{{if type}}{{type}}{{else}}-{{/if}}</span>
                            </div>
                            <div class="res-metric">
                                <span class="res-metric-label">{{'bridge' | i}}</span>
                                <span class="res-metric-value">{{if bridge}}{{bridge}}{{else}}-{{/if}}</span>
                            </div>
                            <div class="res-metric">
                                <span class="res-metric-label">{{'address' | i}}</span>
                                <span class="res-metric-value">{{addrText}}</span>
                                <span class="res-metric-sub">{{if netmask}}{{netmask}}{{else}}-{{/if}}</span>
                            </div>
                        </div>
                        <dl class="res-facts">
                            <div class="res-fact">
                                <dt>{{'uuid' | i}}</dt>
                                <dd class="res-code">{{uuid}}</dd>
                            </div>
                            <div class="res-fact">
                                <dt>{{'dhcp range' | i}}</dt>
                                <dd class="res-code">{{dhcpText}}</dd>
                            </div>
                            <div class="res-fact">
                                <dt>{{'dns servers' | i}}</dt>
                                <dd class="res-code">{{dnsText}}</dd>
                            </div>
                            <div class="res-fact">
                                <dt>{{'dns domain' | i}}</dt>
                                <dd class="res-code">{{domainText}}</dd>
                            </div>
                        </dl>
                    </div>
                </div>
            </div>
        </div>
        
        <div class="card-tab">
            <ul class="nav nav-pills justify-content-start pb-1 card-header" id="pills-tab" role="tablist">
              <li class="nav-item" role="presentation">
                <a class="nav-link active" id="pills-0-tab" data-toggle="pill" href="#pills-0" 
                    role="tab" aria-controls="pills-0" aria-selected="true">{{'virtual ports' | i}}</a>
              </li>
              <li class="nav-item" role="presentation">
                <a class="nav-link" id="pills-1-tab" data-toggle="pill" href="#pills-1" 
                    role="tab" aria-controls="pills-1" aria-selected="false">{{'dhcp lease' | i}}</a>
              </li>
            </ul>
            <div class="tab-content" id="pills-tabContent">
              <div class="tab-pane fade show active" id="pills-0" role="tabpanel" aria-labelledby="pills-0-tab">
                <!-- virtual Ports -->
                <div id="ports" class="card shadow">
                    <div class="card-body">
                        <div class="row card-body-hdl">
                            <div class="col-auto mr-auto">
                            </div>
                            <div class="col-auto">
                                <button id="refresh" type="button" class="btn btn-outline-dark btn-sm" ><i class="bi bi-arrow-clockwise" aria-hidden="true"></i>{{'refresh' | i}}</button>
                            </div>
                        </div>
                        <div class="card-body-tbl">
                            <table class="table table-striped">
                                <thead>
                                <tr>
                                    <th><input id="on-all" type="checkbox"></th>
                                    <th>{{'id' | i}}</th>
                                    <th>{{'instance' | i}}</th>
                                    <th>{{'device' | i}}</th>
                                    <th>{{'mac' | i}}</th>
                                    <th>{{'ip address' | i}}</th>
                                    <th>{{'model' | i}}</th>
                                </tr>
                                </thead>
                                <tbody id="display-table">
                                <!-- Loading... -->
                                </tbody>
                            </table>
                        </div>
                    </div>
                </div>             
              </div>
              <div class="tab-pane fade" id="pills-1" role="tabpanel" aria-labelledby="pills-1-tab">
                <!-- DHCP Lease -->
                <div id="leases" class="card shadow">
                    <div class="card-body">
                        <div class="row card-body-hdl">
                            <div class="col-auto mr-auto">
                            </div>
                            <div class="col-auto">
                                <button id="refresh" type="button" class="btn btn-outline-dark btn-sm" ><i class="bi bi-arrow-clockwise" aria-hidden="true"></i>{{'refresh' | i}}</button>
                            </div>
                        </div>
                        <div class="card-body-tbl">
                            <table class="table table-striped">
                                <thead>
                                <tr>
                                    <th><input id="on-all" type="checkbox"></th>
                                    <th>{{'id' | i}}</th>
                                    <th>{{'hostname' | i}}</th>
                                    <th>{{'mac' | i}}</th>
                                    <th>{{'ip address' | i}}</th>
                                </tr>
                                </thead>
                                <tbody id="display-table">
                                <!-- Loading... -->
                                </tbody>
                            </table>
                        </div>
                    </div>
                </div>
              </div>
            </div>
        </div>
        <div id="modals">
            <div id="confirmActionModal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true"></div>
            <div id="editNetworkModal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true"></div>
        </div>
        </div>`, v);
    }
}

function netmaskToPrefix(netmask) {
    if (!netmask) {
        return "";
    }
    return String(netmask.split(".").map(Number)
        .map((part) => (part >>> 0).toString(2))
        .join("").split("1").length - 1);
}
