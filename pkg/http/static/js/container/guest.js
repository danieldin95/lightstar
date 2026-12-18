import {Container} from "./container.js"
import {Utils} from "../lib/utils.js";
import {GuestCtl as GuestController} from '../controller/guestctl.js';
import {Api} from "../api/api.js";
import {InstanceApi} from "../api/instanceapi.js";

import {DiskCreateWid} from '../widget/disk/diskcreate.js';
import {IsoCreateWid} from "../widget/disk/isocreate.js";
import {InterfaceCreateWid} from '../widget/interface/interfacecreate.js';
import {InstanceSetWid} from "../widget/instance/instanceset.js";
import {InstanceRemoveWid} from "../widget/instance/instanceremove.js";
import {GraphicsCreateWid} from "../widget/graphics/graphicscreate.js";
import {TitleSetWid} from "../widget/instance/titleset.js";
import {SshInfoWid} from "../widget/instance/sshinfo.js";
import {ConsoleLogWid} from "../widget/instance/consolelog.js";
import {DiagnosticsWid} from "../widget/instance/diagnostics.js";
import {ImageExportWid} from "../widget/instance/imageexport.js";
import {SnapshotCreateWid} from "../widget/snapshot/snapshotcreate.js";
import {DiskRemoveWid} from "../widget/disk/diskremove.js";
import {DiskApi} from "../api/diskapi.js";
import {InterfaceApi} from "../api/interfaceapi.js";
import {Role} from "../lib/role.js";
import {Permission} from "../lib/permission.js";
import {Alert} from "../lib/alert.js";
import {I18N} from "../lib/i18n.js";
import {clampPercent, formatKiB, percentText, usageTone} from "../lib/usage.js";
import {formatRate} from "../lib/linechart.js";

// USAGE_MS matches the sampling period of the server side guest sampler.
const USAGE_MS = 30000;

export class Guest extends Container {
    // {
    //    parent: "#container",
    //    uuid: "",
    //    default: "disk"
    // }
    constructor(props) {
        super(props);
        this.current = "#instance";
        this.name = "";
        this.uuid = props.uuid;

        this.render();
    }

    render() {
        new InstanceApi({uuids: this.uuid}).get(this, (e) => {
            this.name = e.resp.name;
            this.title(this.name);
            this.view = $(this.template(e.resp));
            this.view.find('#header #refresh').on('click', (e) => {
                this.render();
            });
            $(this.parent).html(this.view);
            this.loading(e.resp);
        });
    }

    loading(data) {
        let isAdmin = Role.isAdmin();
        let ctl = new GuestController({
            id: this.id(),
            name: data.name,
            uuid: data.uuid,
            header: {id: this.id("#header"), confirm: this.id("#confirmActionModal")},
            disks: {
                id: this.id("#disk"),
                onRemove: (objs) => {
                    new DiskRemoveWid({
                        id: this.id('#removeDiskModal'),
                        name: objs.uuids,
                    }).onsubmit((e) => {
                        new DiskApi(objs).delete();
                    });
                }
            },
            interfaces: {id: this.id("#interface")},
            graphics: {id: this.id("#graphics")},
            snapshot: {id: this.id('#snapshot')},
            data: data,
        });
        if (isAdmin) {
            new InstanceSetWid({id: this.id('#settingModal'), data: data })
                .onsubmit((e) => {
                    ctl.edit(Utils.toJSON(e.form));
                });
        }
        // Guests may change the title of their own instances.
        new TitleSetWid({id: this.id('#settingTitleModal'), data: data })
            .onsubmit((e) => {
                ctl.title(Utils.toJSON(e.form));
            });
        new SshInfoWid({id: this.id('#sshModal'), uuid: this.uuid});
        new ConsoleLogWid({id: this.id('#consoleLogModal'), uuid: this.uuid, name: data.name});
        new DiagnosticsWid({
            id: this.id('#diagnosticsModal'), uuid: this.uuid, name: data.name,
            sshFactory: (selector, target) => new SshInfoWid({
                id: selector, uuid: target.uuid, embedded: true,
            }),
        });
        if (Permission.has("instance:rw") && Permission.has("image:rw")) {
            const exportImageModal = new ImageExportWid({
                id: this.id('#exportImageModal'),
                name: data.name,
                state: data.state,
                disks: Array.isArray(data.disks) ? data.disks : [],
            });
            exportImageModal.onsubmit(() => {
                const payload = exportImageModal.data();
                if (!payload.name) {
                    exportImageModal.failed(I18N.i("image name required"));
                    return false;
                }
                exportImageModal.busy(true);
                new InstanceApi({uuids: this.uuid}).exportImage(payload, (image) => {
                    exportImageModal.busy(false);
                    exportImageModal.hide();
                    Alert.success("tasks", `${I18N.i("image exported")}: ${image.name}`);
                }, (e, reason) => {
                    exportImageModal.failed(reason);
                });
                return false;
            });
        }
        if (isAdmin) {
            new InstanceRemoveWid({id: this.id('#removeModal'), name: this.name, uuid: this.uuid })
                .onsubmit((e) => {
                    ctl.remove();
                });
            // loading disks and interfaces.
            let diskCreateModal = new DiskCreateWid({id: this.id('#createDiskModal')});
            diskCreateModal.onsubmit((e) => {
                ctl.disk.create(Utils.toJSON(e.form));
            });
            let isoCreateModal = new IsoCreateWid({id: this.id("#createIsoModal")});
            isoCreateModal.onsubmit((e) => {
                ctl.disk.create(Utils.toJSON(e.form));
            });

            let refreshUsedDiskSeqs = () => {
                new DiskApi({inst: this.uuid}).list(this, (resp) => {
                    let items = (resp && resp.resp && resp.resp.items) ? resp.resp.items : [];
                    let usedPciSeqs = new Set();
                    let usedDriveSeqs = new Set();
                    for (let item of items) {
                        if (item.addrType === 'pci') {
                            let bus = Number(item.addrBus);
                            let slot = Number(item.addrSlot);
                            let func = Number(item.addrFunc);
                            if (bus === 1 && func === 0 && Number.isInteger(slot) && slot >= 1 && slot <= 15) {
                                usedPciSeqs.add(slot);
                            }
                        } else if (item.addrType === 'drive') {
                            let bus = Number(item.addrBus);
                            let tgt = Number(item.addrTgt);
                            let unit = Number(item.addrUnit);
                            if (bus === 0 && tgt === 0 && Number.isInteger(unit) && unit >= 1 && unit <= 15) {
                                usedDriveSeqs.add(unit);
                            }
                        }
                    }
                    diskCreateModal.setUsedSeqs({pciSeqs: usedPciSeqs, driveSeqs: usedDriveSeqs});
                    isoCreateModal.setUsedSeqs({driveSeqs: usedDriveSeqs});
                });
            };
            $(this.id('#createDiskModal')).on('show.bs.modal', refreshUsedDiskSeqs);
            $(this.id('#createIsoModal')).on('show.bs.modal', refreshUsedDiskSeqs);
            let interfaceCreateModal = new InterfaceCreateWid({id: this.id('#createInterfaceModal')});
            interfaceCreateModal.onsubmit((e) => {
                ctl.interface.create(Utils.toJSON(e.form));
            });
            let refreshUsedInterfaceSeqs = () => {
                new InterfaceApi({inst: this.uuid}).list(this, (resp) => {
                    let items = (resp && resp.resp && resp.resp.items) ? resp.resp.items : [];
                    let usedPciSeqs = new Set();
                    for (let item of items) {
                        if (item.addrType !== 'pci') {
                            continue;
                        }
                        let bus = Number(item.addrBus);
                        let slot = Number(item.addrSlot);
                        let func = Number(item.addrFunc);
                        if (bus === 2 && func === 0 && Number.isInteger(slot) && slot >= 1 && slot <= 16) {
                            usedPciSeqs.add(slot);
                        }
                    }
                    interfaceCreateModal.setUsedSeqs({pciSeqs: usedPciSeqs});
                });
            };
            $(this.id('#createInterfaceModal')).on('show.bs.modal', refreshUsedInterfaceSeqs);
            new GraphicsCreateWid({id: this.id('#createGraphicModal')})
                .onsubmit((e) => {
                    ctl.graphics.create(Utils.toJSON(e.form));
                });
            new SnapshotCreateWid({id: this.id('#createSnapshotModal')})
                .onsubmit((e) => {
                    ctl.snapshot.create(Utils.toJSON(e.form));
                });
        }
        // register console draggable.
        $((e) => {
            $(this.id('#consoleModal')).draggable();
        });
        const consoleModal = $(this.id('#consoleModal'));
        consoleModal.off('hide.bs.modal.a11y hidden.bs.modal.a11y');
        consoleModal.on('hide.bs.modal.a11y', function () {
            if (document.activeElement && typeof document.activeElement.blur === "function") {
                document.activeElement.blur();
            }
            if (this && typeof this.blur === "function") {
                this.blur();
            }
        });
        consoleModal.on('hidden.bs.modal.a11y', function () {
            $(this).find('.modal-body').empty();
            if (document.body && typeof document.body.focus === "function") {
                document.body.focus();
            }
        });
        this.watchUsage(data);
    }

    // watchUsage fills the overview tiles with the sampled CPU and memory usage
    // and keeps them live while the page stays open. The daemon samples libvirt
    // in the background, so each poll is one API request.
    watchUsage(data) {
        this.inst = data || {};
        if (this.usageTimer) {
            window.clearInterval(this.usageTimer);
            this.usageTimer = 0;
        }
        this.refreshUsage();
        this.usageTimer = window.setInterval(() => {
            if (!this.view || this.view.length === 0 || !document.body.contains(this.view[0])) {
                window.clearInterval(this.usageTimer);
                this.usageTimer = 0;
                return;
            }
            this.refreshUsage();
        }, USAGE_MS);
    }

    refreshUsage() {
        new InstanceApi({silent: true}).usage((e) => {
            let resp = e.resp || {};
            let items = Array.isArray(resp.items) ? resp.items : [];
            this.updateUsage(items.find((item) => item && item.name === this.name) || null);
        }, () => {
            // A failed poll keeps the values already on screen; the tiles still
            // show "--" until the first successful sample.
        });
    }

    updateUsage(usage) {
        let view = this.view;
        if (!view) {
            return;
        }
        let cpuPct = 0, memPct = 0;
        let cpuText = "--", memText = "--";
        let readText = "--", writeText = "--";
        if (usage) {
            let maxCpu = Number(this.inst.maxCpu) || 0;
            let cores = Number(usage.vcpu) > 0 ? Number(usage.vcpu) : maxCpu;
            cpuPct = clampPercent(usage.cpu);
            // The CPU rate is relative to the guest's vCPUs, so the cores in
            // use follow from the percentage.
            cpuText = percentText(cpuPct);
            if (cores > 0) {
                cpuText += ` · ${(cores * cpuPct / 100).toFixed(1)} / ${cores} ${I18N.i("cores")}`;
            }
            let used = Number(usage.memUsed) || 0;
            let total = Number(usage.memTotal) || 0;
            memPct = total > 0 ? clampPercent(used / total * 100) : 0;
            if (total > 0) {
                memText = used > 0
                    ? `${formatKiB(used)} ${I18N.i("used")} · ${percentText(memPct)}`
                    : `${I18N.i("used")} -- / ${formatKiB(total)}`;
            }
            readText = formatRate(usage.diskRead);
            writeText = formatRate(usage.diskWrite);
        }
        view.find("[data-cpu-usage]").text(cpuText);
        view.find("[data-mem-usage]").text(memText);
        view.find("[data-disk-read]").text(readText);
        view.find("[data-disk-write]").text(writeText);
        view.find("[data-cpu-meter]")
            .css("width", `${cpuPct.toFixed(1)}%`)
            .attr("class", `res-meter-fill ${usageTone(cpuPct)}`);
        view.find("[data-mem-meter]")
            .css("width", `${memPct.toFixed(1)}%`)
            .attr("class", `res-meter-fill ${usageTone(memPct)}`);
    }

    template(v) {
        let isAdmin = Role.isAdmin();
        let adminOnly = isAdmin ? '' : ' d-none';
        let canExport = Permission.has("instance:rw") && Permission.has("image:rw");
        let exportOnly = canExport ? '' : ' d-none';
        let disabled = (v.state === 'running' || v.state === 'paused' ) ? '' : 'disabled';
        // Hosts were removed with the zone cleanup; the console always opens
        // the guest on the node that served this dashboard.
        let pass = Utils.graphic(v, 'vnc', 'password');
        let vncUrl = `/ui/console?id=${v.uuid}&password=${pass}&title=${v.name}`;
        let liteUrl = `/ui/lite?id=${v.uuid}&password=${pass}&title=${v.name}`;
        let dumpUrl = Api.path(`/api/instance/${v.uuid}?format=xml`);
        let os = Utils.os();
        let localUrl = Api.path(`/api/instance/${v.uuid}/graphics?format=vv&os=${os}`);

        return this.compile(`
        <div id="instance" data="{{uuid}}" name="{{name}}">
        <div id="header" class="card header shadow">
            <div class="card-header">
                <div class="text-left page-head">
                    <span class="page-mark tone-sky"><i class="bi bi-window" aria-hidden="true"></i></span>
                    <a id="refresh" class="none" href="javascript:void(0)">{{name}}</a>
                </div>
            </div>
            <!-- Overview -->
            <div id="collapseOver">
            <div class="card-body">
                <!-- Header buttons -->
                <div class="row card-body-hdl">
                    <div class="col-auto mr-auto">
                        <div id="console-btns" class="btn-group btn-group-sm" role="group">
                            <button id="console" type="button" class="btn btn-outline-dark btn-sm"
                                    data-toggle="modal" data-target="#consoleModal" data="${vncUrl}" ${disabled}>
                                <i class="bi bi-terminal" aria-hidden="true"></i>{{'console' | i}}</button>
                            <button id="consoles" type="button"
                                    class="btn btn-outline-dark dropdown-toggle dropdown-toggle-split"
                                    data-toggle="dropdown" aria-expanded="false" ${disabled}>
                                <span class="sr-only">Toggle dropdown</span></button>
                            <div id="console-more" class="dropdown-menu" aria-labelledby="consoles">
                                <a id="console-self" class="dropdown-item" href="javascript:void(0)" data="${vncUrl}">
                                    <i class="bi bi-window" aria-hidden="true"></i>{{'console in self' | i}}
                                </a>
                                <a id="console-blank" class="dropdown-item" href="javascript:void(0)" data="${vncUrl}">
                                    <i class="bi bi-box-arrow-up-right" aria-hidden="true"></i>{{'console in new blank' | i}}
                                </a>
                                <a id="console-window" class="dropdown-item" href="javascript:void(0)" data="${vncUrl}">
                                    <i class="bi bi-window" aria-hidden="true"></i>{{'console in new window' | i}}
                                </a>
                                <a id="console-local" class="dropdown-item" href="${localUrl}">
                                    <i class="bi bi-display" aria-hidden="true"></i>{{'console by remote viewer' | i}}
                                </a>
                            </div>
                        </div>
                        <button id="ssh" type="button" class="btn btn-outline-dark btn-sm"
                                data-toggle="modal" data-target="#sshModal">
                            <i class="bi bi-terminal" aria-hidden="true"></i>{{'ssh access' | i}}
                        </button>
                        <button id="diagnostics" type="button" class="btn btn-outline-dark btn-sm"
                                data-toggle="modal" data-target="#diagnosticsModal">
                            <i class="bi bi-shield-check" aria-hidden="true"></i>{{'diagnostics' | i}}
                        </button>
                        <button id="export-image" type="button" class="btn btn-outline-dark btn-sm${exportOnly}"
                                data-toggle="modal" data-target="#exportImageModal">
                            <i class="bi bi-box-arrow-up" aria-hidden="true"></i>{{'export image' | i}}
                        </button>
                        <div id="power-btns" class="btn-group btn-group-sm" role="group">
                            <button id="start" type="button" class="btn btn-outline-dark btn-sm">
                                <i class="bi bi-play-fill" aria-hidden="true"></i>{{'power on' | i}}
                            </button>
                            <button id="power" type="button"
                                    class="btn btn-outline-dark dropdown-toggle dropdown-toggle-split"
                                    data-toggle="dropdown" aria-expanded="false">
                                <span class="sr-only">Toggle dropdown</span>
                            </button>
                            <div id="power-more" class="dropdown-menu" aria-labelledby="power">
                                <a id="start" class="dropdown-item" href="javascript:void(0)"><i class="bi bi-play-fill" aria-hidden="true"></i>{{'power on' | i}}</a>
                                <a id="shutdown" class="dropdown-item" href="javascript:void(0)"><i class="bi bi-stop-fill" aria-hidden="true"></i>{{'power off' | i}}</a>
                                <div class="dropdown-divider"></div>
                                <a id="reset" class="dropdown-item" href="javascript:void(0)"><i class="bi bi-arrow-counterclockwise" aria-hidden="true"></i>{{'reset' | i}}</a>
                                <a id="destroy" class="dropdown-item" href="javascript:void(0)"><i class="bi bi-x-octagon" aria-hidden="true"></i>{{'destroy' | i}}</a>
                            </div>
                        </div>
                        <div id="btns-more" class="btn-group btn-group-sm" role="group">
                            <button id="btns-more" type="button" class="btn btn-outline-dark dropdown-toggle btn-sm"
                                    data-toggle="dropdown" aria-expanded="true" aria-expanded="false">
                                <i class="bi bi-three-dots" aria-hidden="true"></i>{{'actions' | i}}
                            </button>
                            <div name="btn-more" class="dropdown-menu" aria-labelledby="btns-more">
                                <a id="suspend" class="dropdown-item ${disabled}" href="javascript:void(0)"><i class="bi bi-pause-fill" aria-hidden="true"></i>{{'suspend' | i}}</a>
                                <a id="resume" class="dropdown-item" href="javascript:void(0)"><i class="bi bi-play-fill" aria-hidden="true"></i>{{'resume' | i}}</a>
                                <a id="setting" class="dropdown-item${adminOnly}" href="javascript:void(0)"
                                    data-toggle="modal" data-target="#settingModal"><i class="bi bi-sliders" aria-hidden="true"></i>{{'setting spec' | i}}</a>
                                <a id="title" class="dropdown-item" href="javascript:void(0)" 
                                    data-toggle="modal" data-target="#settingTitleModal"><i class="bi bi-card-text" aria-hidden="true"></i>{{'setting title' | i}}</a>
                                <a id="console-log" class="dropdown-item" href="javascript:void(0)"
                                    data-toggle="modal" data-target="#consoleLogModal"><i class="bi bi-journal-text" aria-hidden="true"></i>{{'console log' | i}}</a>
                                <a id="diagnostics-more" class="dropdown-item" href="javascript:void(0)"
                                    data-toggle="modal" data-target="#diagnosticsModal"><i class="bi bi-shield-check" aria-hidden="true"></i>{{'diagnostics' | i}}</a>
                                <a id="export-image-more" class="dropdown-item${exportOnly}" href="javascript:void(0)"
                                    data-toggle="modal" data-target="#exportImageModal"><i class="bi bi-box-arrow-up" aria-hidden="true"></i>{{'export image' | i}}</a>
                                <a id="dumpxml" class="dropdown-item" href="${dumpUrl}"><i class="bi bi-file-earmark-code" aria-hidden="true"></i>{{'dump xml' | i}}</a>
                                <div class="dropdown-divider${adminOnly}"></div>
                                <a id="remove" class="dropdown-item${adminOnly}" href="javascript:void(0)"
                                    data-toggle="modal" data-target="#removeModal"><i class="bi bi-trash" aria-hidden="true"></i>{{'remove' | i}}</a>
                            </div>
                        </div>
                    </div>
                    <div class="col-auto">
                        <button id="refresh" type="button" class="btn btn-outline-dark btn-sm">
                            <i class="bi bi-arrow-clockwise" aria-hidden="true"></i>{{'refresh' | i}}
                        </button>
                    </div>
                </div>
                <div class="card-body-tbl row mr-auto ml-auto pt-2 pb-2 pr-1 pl-1">
                    <div class="col-sm-12 col-md-5 col-lg-4">
                        <div class="guest-console">
                            <iframe width="320px" height="180px" src="${liteUrl}" frameborder="0"></iframe>
                        </div>
                    </div>
                    <div class="col-sm-12 col-md-7 col-lg-8">
                        <div class="res-overview">
                            <div class="res-head">
                                <span class="res-name" title="{{name}}">{{name}}</span>
                                <span class="res-state st-{{state}}">{{state}}</span>
                            </div>
                            <div class="res-metrics res-metrics-4">
                                <div class="res-metric">
                                    <span class="res-metric-label">{{'processor' | i}}</span>
                                    <span class="res-metric-value">{{maxCpu}} <small>{{'cores' | i}}</small></span>
                                    <span class="res-metric-sub" data-cpu-usage title="{{'cpu usage' | i}}">--</span>
                                    <span class="res-meter">
                                        <span class="res-meter-fill" data-cpu-meter></span>
                                    </span>
                                </div>
                                <div class="res-metric">
                                    <span class="res-metric-label">{{'memory' | i}}</span>
                                    <span class="res-metric-value">{{maxMem | prettyKiB}}</span>
                                    <span class="res-metric-sub" data-mem-usage>--</span>
                                    <span class="res-meter">
                                        <span class="res-meter-fill" data-mem-meter></span>
                                    </span>
                                </div>
                                <div class="res-metric">
                                    <span class="res-metric-label">{{'disk i/o' | i}}</span>
                                    <span class="res-metric-value res-io" title="{{'disk read' | i}}">
                                        <i class="perf-dot read"></i><span data-disk-read>--</span>
                                    </span>
                                    <span class="res-metric-sub res-io" title="{{'disk write' | i}}">
                                        <i class="perf-dot write"></i><span data-disk-write>--</span>
                                    </span>
                                </div>
                                <div class="res-metric">
                                    <span class="res-metric-label">{{'arch' | i}}</span>
                                    <span class="res-metric-value">{{arch}}</span>
                                    <span class="res-metric-sub">{{type}}</span>
                                </div>
                            </div>
                            <dl class="res-facts">
                                <div class="res-fact">
                                    <dt>{{'uuid' | i}}</dt>
                                    <dd class="res-code">{{uuid}}</dd>
                                </div>
                                <div class="res-fact">
                                    <dt>{{'cpu mode' | i}}</dt>
                                    <dd>{{cpuMode | prettyCpuMode}}</dd>
                                </div>
                                <div class="res-fact">
                                    <dt>{{'title' | i}}</dt>
                                    <dd>{{if title}}{{title}}{{else}}-{{/if}}</dd>
                                </div>
                            </dl>
                        </div>
                    </div>
                </div>
            </div>
            </div>
        </div>
        
        <div class="card-tab">
            <ul class="nav nav-pills justify-content-start pb-1 card-header" id="pills-tab" role="tablist">
              <li class="nav-item" role="presentation">
                <a class="nav-link active" id="pills-0-tab" data-toggle="pill" href="#pills-0" 
                    role="tab" aria-controls="pills-0" aria-selected="true">{{'virtual disk' | i}}</a>
              </li>
              <li class="nav-item" role="presentation">
                <a class="nav-link" id="pills-1-tab" data-toggle="pill" href="#pills-1" 
                    role="tab" aria-controls="pills-1" aria-selected="false">{{'network interface' | i}}</a>
              </li>
              <li class="nav-item" role="presentation">
                <a class="nav-link" id="pills-2-tab" data-toggle="pill" href="#pills-2" 
                    role="tab" aria-controls="pills-2" aria-selected="false">{{'instance snapshot' | i}}</a>
              </li>
            </ul>
            <div class="tab-content" id="pills-tabContent">
              <div class="tab-pane fade show active" id="pills-0" role="tabpanel" aria-labelledby="pills-0-tab">
                <!-- Virtual DiskCtl -->
                <div id="disk" class="card shadow">
                    <div class="card-body">
                        <div class="row card-body-hdl">
                            <div class="col-auto mr-auto">
                                <div id="create-btns" class="btn-group btn-group-sm${adminOnly}" role="group">
                                    <button id="create" type="button" class="btn btn-outline-info btn-sm"
                                            data-toggle="modal" data-target="#createDiskModal">
                                        <i class="bi bi-hdd" aria-hidden="true"></i>{{'attach disk' | i}}
                                    </button>
                                    <button id="creates" type="button"
                                        class="btn btn-outline-info dropdown-toggle dropdown-toggle-split"
                                        data-toggle="dropdown" aria-expanded="false">
                                        <span class="sr-only">Toggle dropdown</span>
                                    </button>
                                    <div id="create-more" class="dropdown-menu" aria-labelledby="creates">
                                        <a id="create-iso" class="dropdown-item" data-toggle="modal" data-target="#createIsoModal">
                                            <i class="bi bi-disc" aria-hidden="true"></i>{{'attach cdrom' | i}}
                                        </a>
                                    </div>
                                </div>  
                                <button id="edit" type="button" class="btn btn-outline-dark btn-sm${adminOnly}" disabled
                                    title="{{'not available yet' | i}}">
                                    <i class="bi bi-pencil" aria-hidden="true"></i>{{'edit' | i}}
                                </button>
                                <button id="remove" type="button" class="btn btn-outline-dark btn-sm${adminOnly}"
                                    data-toggle="modal" data-target="#removeDiskModal">
                                    <i class="bi bi-trash" aria-hidden="true"></i>{{'remove' | i}}
                                </button>
                            </div>
                            <div class="col-auto">
                                <button id="refresh" type="button" class="btn btn-outline-dark btn-sm">
                                    <i class="bi bi-arrow-clockwise" aria-hidden="true"></i>{{'refresh' | i}}
                                </button>
                            </div>
                        </div>
                        <div class="card-body-tbl">
                            <table class="table table-striped">
                                <thead>
                                <tr>
                                    <th><input id="on-all" type="checkbox"></th>
                                    <th>{{'id' | i}}</th>
                                    <th>{{'bus' | i}}</th>
                                    <th>{{'device' | i}}</th>
                                    <th>{{'source' | i}}</th>
                                    <th>{{'capacity' | i}}</th>
                                    <th>{{'allocation' | i}}</th>
                                    <th>{{'address' | i}}</th>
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
                <!-- InterfaceCtl -->
                <div id="interface" class="card shadow">
                    <div class="card-body">
                        <div class="row card-body-hdl">
                            <div class="col-auto mr-auto">
                                <button id="create" type="button" class="btn btn-outline-info btn-sm${adminOnly}"
                                        data-toggle="modal" data-target="#createInterfaceModal">
                                    <i class="bi bi-plug" aria-hidden="true"></i>{{'attach interface' | i}}
                                </button>
                                <button id="edit" type="button" class="btn btn-outline-dark btn-sm${adminOnly}" disabled
                                    title="{{'not available yet' | i}}">
                                    <i class="bi bi-pencil" aria-hidden="true"></i>{{'edit' | i}}
                                </button>
                                <button id="remove" type="button" class="btn btn-outline-dark btn-sm${adminOnly}">
                                    <i class="bi bi-trash" aria-hidden="true"></i>{{'remove' | i}}
                                </button>
                            </div>
                            <div class="col-auto">
                                <button id="refresh" type="button" class="btn btn-outline-dark btn-sm">
                                    <i class="bi bi-arrow-clockwise" aria-hidden="true"></i>{{'refresh' | i}}
                                </button>
                            </div>
                        </div>
                        <div class="card-body-tbl">
                            <table class="table table-striped">
                                <thead>
                                <tr>
                                    <th><input id="on-all" type="checkbox" aria-label="select all interfaces"></th>
                                    <th>{{'id' | i}}</th>
                                    <th>{{'model' | i}}</th>
                                    <th>{{'device' | i}}</th>
                                    <th>{{'mac' | i}}</th>
                                    <th>{{'address' | i}}</th>
                                    <th>{{'source' | i}}</th>
                                </tr>
                                </thead>
                                <tbody id="display-table">
                                <!-- Loading -->
                                </tbody>
                            </table>
                        </div>
                    </div>
                </div>
              </div>
              <div class="tab-pane fade" id="pills-2" role="tabpanel" aria-labelledby="pills-2-tab">
                <!-- Snapshots -->
                <div id="snapshot" class="card shadow">
                    <div class="card-body">
                        <div class="row card-body-hdl">
                            <div class="col-auto mr-auto">
                                <button id="create" type="button" class="btn btn-outline-info btn-sm${adminOnly}"
                                        data-toggle="modal" data-target="#createSnapshotModal">
                                    <i class="bi bi-camera" aria-hidden="true"></i>{{'create snapshot' | i}}
                                </button>
                                <button id="revert" type="button" class="btn btn-outline-dark btn-sm${adminOnly}">
                                    <i class="bi bi-arrow-counterclockwise" aria-hidden="true"></i>{{'revert' | i}}
                                </button>
                                <button id="remove" type="button" class="btn btn-outline-dark btn-sm${adminOnly}">
                                    <i class="bi bi-trash" aria-hidden="true"></i>{{'remove' | i}}
                                </button>
                            </div>
                            <div class="col-auto">
                                <button id="refresh" type="button" class="btn btn-outline-dark btn-sm">
                                    <i class="bi bi-arrow-clockwise" aria-hidden="true"></i>{{'refresh' | i}}
                                </button>
                            </div>
                        </div>
                        <div class="card-body-tbl">
                            <table class="table table-striped">
                                <thead>
                                <tr>
                                    <th><input id="on-all" type="checkbox" aria-label="select all"></th>
                                    <th>{{'id' | i}}</th>
                                    <th>{{'name' | i}}</th>
                                    <th>{{'uptime' | i}}</th>
                                    <th>{{'state' | i}}</th>
                                </tr>
                                </thead>
                                <tbody id="display-table">
                                </tbody>
                            </table>
                        </div>
                    </div>
                </div>
              </div>
            </div>
        </div>
        
        <!-- Modals -->
        <div id="modals">
            <!-- Console modal -->
            <div id="consoleModal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true">
                <div class="modal-dialog modal-lg modal-console" role="document">
                    <div class="modal-content">
                        <div class="modal-body"></div>
                    </div>
                </div>
            </div>
            <div id="sshModal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true">
                <div class="modal-dialog modal-dialog-centered modal-lg" role="document"></div>
            </div>
            <!-- Serial console transcript for boot diagnostics -->
            <div id="consoleLogModal" class="modal fade detail-modal" tabindex="-1" role="dialog"
                 aria-labelledby="consoleLogTitle" aria-hidden="true">
                <div class="modal-dialog modal-dialog-centered modal-lg" role="document"></div>
            </div>
            <!-- Environment facts: verdict, logs, drift and evidence bundles -->
            <div id="diagnosticsModal" class="modal fade detail-modal" tabindex="-1" role="dialog"
                 aria-labelledby="diagnosticsTitle" aria-hidden="true"></div>
            <!-- Remove confirm -->
            <div id="removeModal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true"></div>
            <div id="confirmActionModal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true"></div>
            <!-- Setting instance modal -->
            <div id="settingModal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true"></div>
            <!-- Create disk modal -->
            <div id="createDiskModal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true"></div>
            <div id="removeDiskModal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true"></div>
            <!-- Create ISO/CDROM modal -->
            <div id="createIsoModal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true"></div>
            <!-- Create interface modal -->
            <div id="createInterfaceModal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true"></div>
            <!-- Create snapshot modal -->
            <div id="createSnapshotModal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true"></div>
            <!-- Setting title modal -->
            <div id="settingTitleModal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true"></div>
            <!-- Export guest disk as a catalogue image -->
            <div id="exportImageModal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true"></div>
        </div>
        </div>`, v);
    }
}
