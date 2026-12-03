import {Container} from "./container.js"
import {CollapseWid} from "../widget/collapse.js";
import {DataStoreApi} from "../api/datastoresapi.js";
import {PoolCtl as PoolController} from "../controller/poolctl.js";
import {Api} from "../api/api.js";
import {VolumeRemoveWid} from "../widget/volume/volumeremove.js";
import {VolumeApi} from "../api/volumeapi.js";


export class Pool extends Container {

    constructor(props) {
        super(props);
        this.default = props.default || 'volumes';
        this.uuid = props.uuid;
        this.current = "#datastores";

        this.render();
    }

    render() {
        new DataStoreApi({uuids: this.uuid}).get(this, (e) => {
            this.title(e.resp.name);
            this.view = $(this.template(e.resp));
            this.view.find('#header #refresh').on('click', (e) => {
                this.render();
            });
            $(this.parent).html(this.view);
            this.loading();
        });
    }

    loading() {
        // CollapseWid
        $(this.id('#collapseOver')).fadeIn('slow');
        $(this.id('#collapseOver')).collapse('show');
        new CollapseWid({
            pages: [
                {id: this.id('#collapseVol'), name: 'volumes'},
            ],
            default: this.default,
            update: false,
        });

        new PoolController({
            id: this.id(),
            header: {id: this.id("#header")},
            confirm: this.id("#confirmActionModal"),
            volumes: {
                id: this.id("#volumes"),
                upload: "#uploadPoolModal",
                onRemove: (objs) => {
                    new VolumeRemoveWid({
                        id: this.id('#removeVolModal'),
                        name: objs.uuids,
                    }).onsubmit((e) => {
                        new VolumeApi(objs).delete();
                    });
                }
            },
            upload: '#uploadStoreModal',
        });

    }

    template(v) {
        let dumpUrl = Api.path(`/api/datastore/${v.uuid}?format=xml`);
        v.capPct = v.capacity > 0 ? Math.min(100, Math.round((v.allocation || 0) / v.capacity * 100)) : 0;
        v.freeBytes = Math.max(0, (v.capacity || 0) - (v.allocation || 0));

        return this.compile(`
        <div id="datastores" data="{{uuid}}" name="{{name}}" state="{{state}}" autostart="{{autostart}}">
        <div id="header" class="card shadow">
            <div class="card-header">
                <div class="text-left page-head">
                    <span class="page-mark tone-violet"><i class="bi bi-hdd-stack" aria-hidden="true"></i></span>
                    <a id="refresh" class="none" href="javascript:void(0)">{{name}}</a>
                </div>
            </div>
            <!-- Overview -->
            <div class="card-body">
                <!-- Header buttons -->
                <div class="row card-body-hdl">
                    <div class="col-auto mr-auto">
                        <button id="upload" type="button" class="btn btn-outline-info btn-sm"
                                 data-toggle="modal" data-target="#uploadStoreModal">
                            <i class="bi bi-upload" aria-hidden="true"></i>{{'upload file' | i}}
                        </button>
                        <button id="autostart" type="button" class="btn btn-outline-dark btn-sm">
                            <i class="bi bi-power" aria-hidden="true"></i>{{if autostart}}{{'disable autostart' | i}}{{else}}{{'enable autostart' | i}}{{/if}}
                        </button>
                        <div id="btns-more" class="btn-group btn-group-sm" role="group">
                            <button id="btns-more" type="button" class="btn btn-outline-dark dropdown-toggle"
                                    data-toggle="dropdown" aria-expanded="true" aria-expanded="false">
                                <i class="bi bi-three-dots" aria-hidden="true"></i>{{'actions' | i}}
                            </button>
                            <div name="btn-more" class="dropdown-menu" aria-labelledby="btns-more">
                                <a id="edit" class="dropdown-item disabled" href="javascript:void(0)"
                                   aria-disabled="true" tabindex="-1"
                                   title="{{'not available yet' | i}}"><i class="bi bi-pencil" aria-hidden="true"></i>{{'edit' | i}}</a>
                                <a id="dumpxml" class="dropdown-item" href="${dumpUrl}"><i class="bi bi-file-earmark-code" aria-hidden="true"></i>{{'dump xml' | i}}</a>
                                <div class="dropdown-divider"></div>
                                <a id="destroy" class="dropdown-item" href="javascript:void(0)"><i class="bi bi-x-octagon" aria-hidden="true"></i>{{'destroy' | i}}</a>
                                <a id="remove" class="dropdown-item" href="javascript:void(0)"><i class="bi bi-trash" aria-hidden="true"></i>{{'remove' | i}}</a>
                            </div>
                        </div>
                    </div>
                    <div class="col-auto">
                        <button id="refresh" type="button" class="btn btn-outline-dark btn-sm"><i class="bi bi-arrow-clockwise" aria-hidden="true"></i>{{'refresh' | i}}</button>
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
                                <span class="res-metric-label">{{'capacity' | i}}</span>
                                <span class="res-metric-value">{{capacity | prettyByte}}</span>
                                <span class="res-metric-sub">{{capPct}}% {{'used' | i}}</span>
                                <span class="res-meter">
                                    <span class="res-meter-fill" style="width: {{capPct}}%"></span>
                                </span>
                            </div>
                            <div class="res-metric">
                                <span class="res-metric-label">{{'allocation' | i}}</span>
                                <span class="res-metric-value">{{allocation | prettyByte}}</span>
                            </div>
                            <div class="res-metric">
                                <span class="res-metric-label">{{'free' | i}}</span>
                                <span class="res-metric-value">{{freeBytes | prettyByte}}</span>
                            </div>
                        </div>
                        <dl class="res-facts">
                            <div class="res-fact">
                                <dt>{{'uuid' | i}}</dt>
                                <dd class="res-code">{{uuid}}</dd>
                            </div>
                            <div class="res-fact">
                                <dt>{{'source' | i}}</dt>
                                <dd class="res-code">{{if source}}{{source}}{{else}}-{{/if}}</dd>
                            </div>
                        </dl>
                    </div>
                </div>
            </div>
        </div>
        <!-- VolumeCtl list-->
        <div id="volumes" class="card shadow">
            <div class="card-header">
                <button class="btn btn-link btn-block text-left btn-sm"
                        type="button" data-toggle="collapse"
                        data-target="#collapseVol" aria-expanded="true" aria-controls="collapseVol">
                    {{'file browser' | i}}
                </button>
            </div>
            <!-- volume actions button-->
            <div class="card-body">
                <div class="row card-body-hdl">
                    <div class="col-auto mr-auto">
                        <button id="upload" type="button" class="btn btn-outline-dark btn-sm"
                                data-toggle="modal" data-target="#uploadPoolModal">
                            <i class="bi bi-upload" aria-hidden="true"></i>{{'upload' | i}}
                        </button>
                        <button id="remove" type="button" class="btn btn-outline-dark btn-sm"
                            data-toggle="modal" data-target="#removeVolModal">
                            <i class="bi bi-trash" aria-hidden="true"></i>{{'remove' | i}}
                        </button>
                    </div>
                    <div class="col-auto mt-auto mb-auto">
                        <button id="datastore" class="btn btn-link btn-sm p-0" data="{{uuid}}">{{name}}:</button>
                        <button id="current"  class="btn btn-link btn-sm p-0 pr-2" data=""></button>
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
                            <th>{{'type' | i}}</th>
                            <th>{{'name' | i}}</th>
                            <th>{{'capacity' | i}}</th>
                            <th>{{'allocation' | i}}</th>
                        </tr>
                        </thead>
                        <tbody id="display-table">
                        <!-- Loading... -->
                        </tbody>
                    </table>
                </div>
            </div>
        </div>
        <div id="modals">
            <div id="removeVolModal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true"></div>
            <div id="uploadStoreModal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true"></div>
            <div id="uploadPoolModal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true"></div>
            <div id="confirmActionModal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true"></div>
        </div>
        </div>`, v);
    }
}
