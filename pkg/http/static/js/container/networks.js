import {Container} from "./container.js"
import {Network} from "./network.js";
import {Utils} from "../lib/utils.js";
import {NetworksCtl as NetworksController} from "../controller/networksctl.js";
import {NATCreateWid} from "../widget/network/natcreate.js";
import {BridgeCreateWid} from "../widget/network/bridgecreate.js";
import {IsolatedCreateWid} from "../widget/network/isolatedcreate.js";
import {I18N} from "../lib/i18n.js";

export class Networks extends Container {
    // {
    //    parent: "#container",
    // }
    constructor(props) {
        super(props);
        this.current = '#index';

        this.render();
        this.loading();
    }

    loading() {
        this.title(I18N.i('network'));
        // loading network.
        let nCtl = new NetworksController({
            id: this.id('#networks'),
            onthis: (e) => {
                new Network({
                    parent: this.parent,
                    uuid: e.uuid,
                });
            },
            confirm: '#confirmActionModal',
        });
        new NATCreateWid({id: '#createNatModal'})
            .onsubmit((e) => {
                nCtl.create(Utils.toJSON(e.form));
            });
        new BridgeCreateWid({id: '#createBridgeModal'})
            .onsubmit((e) => {
                nCtl.create(Utils.toJSON(e.form));
            });
        new IsolatedCreateWid({id: '#createIsolatedModal'})
            .onsubmit((e) => {
                nCtl.create(Utils.toJSON(e.form));
            });
    }

    template(v) {
        return this.compile(`
        <div id="index">
        <!-- NetworkCtl -->
        <div id="networks" class="card shadow">
            <div class="card-header">
                <button class="btn btn-link btn-block btn-sm page-head" type="button">
                    <span class="page-mark tone-emerald"><i class="bi bi-diagram-3" aria-hidden="true"></i></span>
                    <span class="page-head-text">
                        <span class="page-head-title">{{'virtual networks' | i}}</span>
                        <span class="page-head-desc">{{'bridges and nat networks on this host' | i}}</span>
                    </span>
                </button>
            </div>
            <div class="card-body">
                <!-- NetworkCtl buttons -->
                <div class="row card-body-hdl">
                    <div class="col-auto mr-auto">
                        <div id="create-btns" class="btn-group btn-group-sm" role="group">
                            <button id="create" type="button" class="btn btn-outline-info btn-sm"
                                    data-toggle="modal" data-target="#createNatModal">
                                <i class="bi bi-plus-lg" aria-hidden="true"></i>{{'create network' | i}}
                            </button>
                            <button id="creates" type="button"
                                    class="btn btn-outline-info dropdown-toggle dropdown-toggle-split"
                                    data-toggle="dropdown" aria-expanded="false">
                                <span class="sr-only">Toggle dropdown</span>
                            </button>
                            <div id="create-more" class="dropdown-menu" aria-labelledby="creates">
                                <a id="create-bridge" class="dropdown-item" data-toggle="modal" data-target="#createBridgeModal">
                                    <i class="bi bi-diagram-3" aria-hidden="true"></i>{{'linux bridge based' | i}}
                                </a>                            
                            </div>
                        </div>
                        <button id="edit" type="button" class="btn btn-outline-dark btn-sm" disabled
                                    title="{{'not available yet' | i}}">
                            <i class="bi bi-pencil" aria-hidden="true"></i>{{'edit' | i}}
                        </button>
                        <button id="delete" type="button" class="btn btn-outline-dark btn-sm">
                            <i class="bi bi-trash" aria-hidden="true"></i>{{'remove' | i}}
                        </button>
                    </div>
                    <div class="col-auto list-toolbar-right">
                        <div class="list-filter">
                            <i class="bi bi-search" aria-hidden="true"></i>
                            <input id="filter" type="search" class="form-control form-control-sm"
                                   autocomplete="off" placeholder="{{'filter networks' | i}}"
                                   aria-label="{{'filter networks' | i}}">
                        </div>
                        <button id="refresh" type="button" class="btn btn-outline-dark btn-sm">
                            <i class="bi bi-arrow-clockwise" aria-hidden="true"></i>{{'refresh' | i}}
                        </button>
                    </div>
                </div>

                <!-- NetworkCtl display -->
                <div class="card-body-tbl">
                    <table class="table table-striped">
                        <thead>
                        <tr>
                            <th><input id="on-all" type="checkbox"></th>
                            <th>{{'id' | i}}</th>
                            <th>{{'name' | i}}</th>
                            <th>{{'bridge' | i}}</th>
                            <th>{{'mode' | i}}</th>
                            <th>{{'address' | i}}</th>
                            <th>{{'interfaces' | i}}</th>
                            <th>{{'autostart' | i}}</th>
                            <th>{{'state' | i}}</th>
                        </tr>
                        </thead>
                        <tbody id="display-table">
                        <!-- Loading -->
                        </tbody>
                    </table>
                </div>
            </div>
            <div class="card-footer" id="footer"></div>
        </div>
        <!-- Modal -->
        <div id="modals">
            <!-- Create network modal -->
            <div id="createNatModal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true"></div>
            <div id="createBridgeModal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true"></div>
            <div id="createIsolatedModal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true"></div>
            <div id="confirmActionModal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true"></div>
        </div>
        </div>`)
    }
}
