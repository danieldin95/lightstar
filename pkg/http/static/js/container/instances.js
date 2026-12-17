import {Container} from "./container.js"
import {Guest} from "./guest.js"
import {Utils} from "../lib/utils.js";
import {InstancesCtl as InstancesController} from '../controller/instancesctl.js';
import {InstanceCreateWid} from '../widget/instance/instancecreate.js';
import {I18N} from "../lib/i18n.js";
import {InstanceApi} from "../api/instanceapi.js";
import {Role} from "../lib/role.js";
import {renderTableActions} from "../widget/common/tableactions.js";

const actions = [
    {id: "more-start", label: "power on", icon: "bi-play-fill"},
    {id: "more-shutdown", label: "power off", icon: "bi-stop-fill"},
    {id: "more-suspend", label: "suspend", icon: "bi-pause-fill", divider: true},
    {id: "more-resume", label: "resume", icon: "bi-play-fill"},
    {id: "more-reset", label: "reset", icon: "bi-arrow-counterclockwise", divider: true},
    {id: "more-destroy", label: "destroy", icon: "bi-x-octagon"},
];

export class Instances extends Container {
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
        this.title(I18N.i('instances'));

        new InstancesController({
            id: this.id('#instances'),
            confirm: '#confirmActionModal',
            onthis: (e) => {
                new Guest({
                    parent: this.parent,
                    uuid: e.uuid,
                });
            },
        });
        if (Role.isAdmin()) {
            new InstanceCreateWid({id: '#createGuestModal'})
                .onsubmit((e) => {
                    new InstanceApi().create(Utils.toJSON(e.form));
                });
        }
    }

    template(v) {
        let createHidden = Role.isAdmin() ? '' : ' d-none';
        return this.compile(`
        <div id="index">
        
        <!-- InstancesCtl -->
        <div id="instances" class="card shadow instances">
            <div class="card-header">
                <button class="btn btn-link btn-block btn-sm page-head" type="button">
                    <span class="page-mark tone-sky"><i class="bi bi-window" aria-hidden="true"></i></span>
                    <span class="page-head-text">
                        <span class="page-head-title">{{'guest instances' | i}}</span>
                        <span class="page-head-desc">{{'virtual machines running on this host' | i}}</span>
                    </span>
                </button>
            </div>
            <div class="card-body">
                <!-- InstancesCtl buttons -->
                <div class="row card-body-hdl">
                    <div class="col-auto mr-auto">
                        <button id="create" type="button" class="btn btn-outline-info btn-sm${createHidden}"
                                data-toggle="modal" data-target="#createGuestModal">
                            <i class="bi bi-plus-lg" aria-hidden="true"></i>{{'create new instance' | i}}
                        </button>
                        <button id="console" type="button" class="btn btn-outline-dark btn-sm">
                            <i class="bi bi-terminal" aria-hidden="true"></i>{{'console' | i}}
                        </button>
                        <button id="start" type="button" class="btn btn-outline-dark btn-sm">
                            <i class="bi bi-play-fill" aria-hidden="true"></i>{{'power on' | i}}
                        </button>
                        ${renderTableActions(actions)}
                    </div>
                    <div class="col-auto list-toolbar-right">
                        <div class="list-filter">
                            <i class="bi bi-search" aria-hidden="true"></i>
                            <input id="filter" type="search" class="form-control form-control-sm"
                                   autocomplete="off" placeholder="{{'filter instances' | i}}"
                                   aria-label="{{'filter instances' | i}}">
                        </div>
                        <button id="refresh" type="button" class="btn btn-outline-dark btn-sm">
                            <i class="bi bi-arrow-clockwise" aria-hidden="true"></i>{{'refresh' | i}}
                        </button>
                    </div>
                </div>
    
                <!-- InstancesCtl display -->
                <div class="card-body-tbl">
                    <table class="table table-striped">
                        <thead>
                        <tr>
                            <th>
                                <input id="on-all" type="checkbox" aria-label="select all instances">
                            </th>
                            <th>{{'id' | i}}</th>
                            <th>{{'name' | i}}</th>
                            <th>{{'arch' | i}}</th>
                            <th>{{'uuid' | i}}</th>
                            <th>{{'processor' | i}}</th>
                            <th>{{'memory' | i}}</th>
                            <th>{{'disks' | i}}</th>
                            <th>{{'interfaces' | i}}</th>
                            <th>{{'state' | i}}</th>
                            <th>{{'autostart' | i}}</th>
                            <th>{{'title' | i}}</th>
                        </tr>
                        </thead>
                        <tbody id="display-body">
                        <!-- Loading... -->
                        </tbody>
                    </table>
                </div>
            </div>
            <div class="card-footer" id="footer"></div>
        </div>
        
        <!-- Modal -->
        <div id="modals">
            <!-- Create instance modal -->
            <div id="createGuestModal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true"></div>
            <div id="confirmActionModal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true"></div>
        </div>
        </div>`)
    }
}
