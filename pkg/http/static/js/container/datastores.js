import {Container} from "./container.js"
import {Utils} from "../lib/utils.js";
import {DataStoresCtl} from "../controller/datastoresctl.js";
import {DirCreateWid} from "../widget/datastore/dircreate.js";
import {NFSCreateWid} from "../widget/datastore/nfscreate.js";
import {ISCSICreateWid} from "../widget/datastore/iscsicreate.js";
import {DatastoreUsageWid} from "../widget/datastore/datastoreusage.js";
import {Pool} from "./pool.js";
import {I18N} from "../lib/i18n.js";

export class DataStores extends Container {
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
        this.title(I18N.i('datastore'));
        // loading data storage.
        let usage = new DatastoreUsageWid({id: this.id('#datastore-usage')});
        let sCtl = new DataStoresCtl({
            id: this.id('#datastores'),
            onData: (items) => {
                usage.update(items);
            },
            onthis: (e) => {
                new Pool({
                    parent: this.parent,
                    uuid: e.uuid,
                });
            },
            upload: '#uploadFileModal',
            confirm: '#confirmActionModal',
        });
        let dirCreateModal = new DirCreateWid({id: '#createDirModal'});
        dirCreateModal.onsubmit((e) => {
            sCtl.create(Utils.toJSON(e.form));
        });
        $('#createDirModal').on('show.bs.modal', () => {
            dirCreateModal.refreshUsedNames();
        });
        new NFSCreateWid({id: '#createNfsModal'})
            .onsubmit((e) => {
                sCtl.create(Utils.toJSON(e.form));
            });
        new ISCSICreateWid({id: '#createIscsiModal'})
            .onsubmit((e) => {
                sCtl.create(Utils.toJSON(e.form));
            });
    }

    template(v) {
        return this.compile(`
        <div id="index">
        <!-- DataStore -->
        <div id="datastores" class="card shadow">
            <div class="card-header">
                <button class="btn btn-link btn-block btn-sm page-head" type="button">
                    <span class="page-mark tone-violet"><i class="bi bi-hdd-stack" aria-hidden="true"></i></span>
                    <span class="page-head-text">
                        <span class="page-head-title">{{'local datastores' | i}}</span>
                        <span class="page-head-desc">{{'storage pools available to the instances' | i}}</span>
                    </span>
                </button>
            </div>
            <div class="card-body">
                <!-- DataStore buttons -->
                <div class="row card-body-hdl">
                    <div class="col-auto mr-auto">
                        <div id="create-btns" class="btn-group btn-group-sm" role="group">
                            <button id="create" type="button" class="btn btn-outline-info btn-sm"
                                    data-toggle="modal" data-target="#createDirModal">
                                <i class="bi bi-plus-lg" aria-hidden="true"></i>{{'new a datastore' | i}}
                            </button>
                            <button id="creates" type="button"
                                    class="btn btn-outline-info dropdown-toggle dropdown-toggle-split"
                                    data-toggle="dropdown" aria-expanded="false">
                                <span class="sr-only">Toggle dropdown</span>
                            </button>
                            <div id="create-more" class="dropdown-menu" aria-labelledby="creates">
                                <a id="create-nfs" class="dropdown-item" data-toggle="modal" data-target="#createNfsModal">
                                    <i class="bi bi-hdd-network" aria-hidden="true"></i>{{'nfs based' | i}}
                                </a>
                                <a id="create-iscsi" class="dropdown-item" data-toggle="modal" data-target="#createIscsiModal">
                                    <i class="bi bi-hdd" aria-hidden="true"></i>{{'iscsi based' | i}}
                                </a>
                            </div>
                        </div>
                        <button id="upload" type="button" class="btn btn-outline-dark btn-sm"
                                data-toggle="modal" data-target="#uploadFileModal">
                            <i class="bi bi-upload" aria-hidden="true"></i>{{'upload' | i}}
                        </button>
                        <button id="edit" type="button" class="btn btn-outline-dark btn-sm" disabled
                                    title="{{'not available yet' | i}}">
                            <i class="bi bi-pencil" aria-hidden="true"></i>{{'edit' | i}}
                        </button>
                        <button id="delete" type="button" class="btn btn-outline-dark btn-sm">
                            <i class="bi bi-trash" aria-hidden="true"></i>{{'delete' | i}}
                        </button>
                    </div>
                    <div class="col-auto list-toolbar-right">
                        <div class="list-filter">
                            <i class="bi bi-search" aria-hidden="true"></i>
                            <input id="filter" type="search" class="form-control form-control-sm"
                                   autocomplete="off" placeholder="{{'filter datastores' | i}}"
                                   aria-label="{{'filter datastores' | i}}">
                        </div>
                        <button id="refresh" type="button" class="btn btn-outline-dark btn-sm">
                            <i class="bi bi-arrow-clockwise" aria-hidden="true"></i>{{'refresh' | i}}
                        </button>
                    </div>
                </div>

                <!-- Datastore usage cards -->
                <div id="datastore-usage" class="ds-usage">
                    <div class="ds-usage-skeleton"></div>
                </div>

                <!-- DataStore display -->
                <div class="card-body-tbl">
                    <table class="table table-striped">
                        <thead>
                        <tr>
                            <th><input id="on-all" type="checkbox"></th>
                            <th>{{'id' | i}}</th>
                            <th>{{'name' | i}}</th>
                            <th>{{'type' | i}}</th>
                            <th>{{'source' | i}}</th>
                            <th>{{'capacity' | i}}</th>
                            <th>{{'allocation' | i}}</th>
                            <th>{{'available' | i}}</th>
                            <th>{{'autostart' | i}}</th>
                            <th>{{'state' | i}}</th>
                        </tr>
                        </thead>
                        <tbody id="display-table">
                        <!-- Loading... -->
                        </tbody>
                    </table>
                </div>
            </div>
            <div class="card-footer" id="footer"></div>
        </div>
        <!-- Modal -->
        <div id="modals">
            <!-- Create datastore modal -->
            <div id="createDirModal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true"></div>
            <!-- Upload file modal -->
            <div id="uploadFileModal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true"></div>
            <div id="createNfsModal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true"></div>
            <div id="createIscsiModal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true"></div>
            <div id="confirmActionModal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true"></div>
        </div>
        </div>`)
    }
}
