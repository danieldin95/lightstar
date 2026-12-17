import {architectureOptions} from "../../lib/architecture.js";
import {Option} from "../option.js";
import {FormModalWid} from "../form/formmodal.js";
import {FormWizardWid} from "../form/formwizard.js";
import {BridgeApi} from "../../api/bridgeapi.js";
import {IsoApi} from "../../api/isoapi.js"
import {DataStoreApi} from "../../api/datastoresapi.js";
import {Toast} from "../../lib/toast.js";
import {I18N} from "../../lib/i18n.js";


export class InstanceCreateWid extends FormModalWid {
    // {
    //   id: "#InstanceCrateModal",
    //   wizardId: "",
    // }
    constructor (props) {
        super(props);

        this.render();
        this.loading();

        $(this.id).off('show.bs.modal');
        $(this.id).on('show.bs.modal', (e) => {
            this.fetch();
        });
    }

    fetch() {
        let iso = {
            selector: this.view.find("select[name='disk0File']"),
            refresh: function (datastore) {
                let selector = this.selector;
                new IsoApi().list(datastore, (data) => {
                    let older = selector.val();
                    selector.find("option").remove();
                    for (let ele of data.resp) {
                        selector.append(Option(ele['path'], ele['path']));
                    }
                    selector.append(Option('CDROM device:/sr0', '/dev/sr0'));
                    if (older) {
                        selector.val(older);
                    }
                });
            },
        };

        let store = {
            selector: this.view.find("select[name='datastore']"),
            refresh: function () {
                let selector = this.selector;
                new DataStoreApi().list(this,  (data) => {
                    let older = selector.val();
                    selector.find("option").remove();
                    for (let ele of data.resp.items) {
                        selector.append(Option(ele['name'], ele['name']));
                    }
                    if (data.resp.items.length > 0) {
                        iso.refresh(data.resp.items[0]['name']);
                    }
                    if (older) {
                        selector.val(older);
                    }
                });
            },
        };

        let iface = {
            refresh: function (){
                let selector = this.selector;
                new BridgeApi().list(this, (data) => {
                    let older = selector.val();
                    selector.find("option").remove();
                    for (let ele of data.resp) {
                        selector.append(Option(ele.network ? `${ele.network} #${ele.name}` : ele.name, ele.name));
                    }
                    if (older) {
                        selector.val(older);
                    }
                });
            },
            selector: this.view.find("select[name='interface0Source']"),
        };

        iface.refresh();
        store.refresh();
        store.selector.on("change", this, function (e) {
            iso.refresh($(this).val());
        });
    }

    render() {
        super.render();
        this.view.find("select[name='cpu'] option").remove();
        for (let i = 1; i < 33; i++) {
            this.view.find("select[name='cpu']").append(new Option(i, i));
        }
    }

    loading() {
        this.view.find("[name=arch]").on("change", (event) => {
            const arm = event.target.value === "aarch64";
            const mode = this.view.find("[name=cpuMode]");
            mode.prop("disabled", arm).toggleClass("d-none", arm);
            this.view.find("[data-arm-cpu]").toggleClass("d-none", !arm);
        });
        new FormWizardWid({
            id: this.id,
            default: '#head1',
            NavigationWid: '#nav-tabs li a',
            form: '#form',
            buttons: {
                prev: '#btn-prev',
                next: '#btn-next',
                submit: '#btn-submit',
                cancel: '#btn-cancel',
            },
        }).load({
            submit: (e) => {
                // An empty name would make the server create a pool on the
                // datastore root, which libvirt refuses.
                let name = ($(this.id).find("input[name='name']").val() || "").trim();
                if (!name) {
                    Toast.show("warning", I18N.i("the guest name is required"));
                    $(this.id).find("input[name='name']").focus();
                    return;
                }
                this.submit(e);
                $(this.id).modal('hide');
            },
            cancel: (e) => {
                $(this.id).modal('hide');
            },
        });
    }

    template(props) {
        return this.compile(`
        <div class="modal-dialog modal-dialog-centered create-modal create-modal-scrollable modal-lg" role="document">
        <div class="modal-content ">
            <div class="modal-header">
                <h7 class="page-head">
                    <span class="page-mark tone-sky"><i class="bi bi-window" aria-hidden="true"></i></span>
                    <span>{{'create a instance' | i}}</span>
                </h7>
            </div>
            <div class="modal-body">
            <div class="row">
                <div class="col-3 border-right">
                    <div class="">
                        <ul id="nav-tabs" class="nav flex-column nav-pills">
                            <li class="nav-item">
                                <a id="head1" class="nav-link" data-target="#pane-guest">{{'configure guest' | i}}</a>
                            </li>
                            <li class="nav-item">
                                <a id="head2" class="nav-link" data-target="#pane-datastore">{{'select datastore' | i}}</a>
                            </li>
                            <li class="nav-item">
                                <a id="head3" class="nav-link" data-target="#pane-custom">{{'custom setting' | i}}</a>
                            </li>
                            <li class="nav-item">
                                <a id="head4" class="nav-link" data-target="#pane-automation">{{'cloud init' | i}}</a>
                            </li>
                        </ul>
                    </div>
                </div>
                <div class="col-9">
                <form>
                <div id="pane-guest" class="d-none">
                    <div class="form-group">
                        <label for="name" class="col-form-label-sm">{{'guest name' | i}}</label>
                        <div class="input-group">
                            <input type="text" class="form-control form-control-sm" id="name" name="name" value="" placeholder="guest.01"/>
                        </div>
                    </div>
                    <div class="form-group">
                        <label for="guestArch" class="col-form-label-sm">{{'arch' | i}}</label>
                        <select class="select-lg" id="guestArch" name="arch">${architectureOptions}</select>
                    </div>
                    <div class="form-group">
                        <label for="family" class="col-form-label-sm">{{'operating system' | i}}</label>
                        <div class="input-group">
                            <select class="select-lg" id="family" name="family">
                                <option value="linux" selected>Linux</option>
                                <option value="windows">Windows</option>
                                <option value="other">Other</option>
                            </select>
                        </div>
                    </div>
                </div>
                <div id="pane-datastore" class="d-none">
                    <div class="form-group">
                        <label for="datastore" class="col-form-label-sm">{{'datastore location' | i}}</label>
                        <div class="input-group">
                            <select class="select-lg" id="datastore" name="datastore">
                                <option value="datastore@01" selected>datastore01</option>
                                <option value="datastore@02">datastore02</option>
                            </select>
                        </div>
                    </div>
                </div>
                <div id="pane-custom" class="d-none custom-setting-grid row">
                    <div class="form-group col-12 col-md-6">
                        <label for="cpuMode" class="col-form-label-sm">{{'processors' | i}}</label>
                        <div class="input-group">
                            <select class="form-control form-control-sm" id="cpuMode" name="cpuMode">
                                <option value="host-model">Default</option>
                                <option value="host-passthrough" selected>Host passthrough</option>
                            </select>
                            <span class="form-control form-control-sm d-none" data-arm-cpu>ARM64 · KVM / QEMU</span>
                            <select class="select-twice-md" id="cpu" name="cpu">
                                <option value="1">1</option>
                                <option value="2" selected>2</option>
                                <option value="3">3</option>
                                <option value="4">4</option>
                            </select>
                        </div>
                    </div>
                    <div class="form-group col-12 col-md-6">
                        <label for="memSize" class="col-form-label-sm">{{'memory size' | i}}</label>
                        <div class="input-group">
                            <input type="text" class="form-control form-control-sm" id="memSize"
                                   name="memSize" value="2"/>
                            <select class="select-twice-md" name="memUnit">
                                <option value="MiB">MiB</option>
                                <option value="GiB" selected>GiB</option>
                            </select>
                        </div>
                    </div>
                    <div class="form-group col-12 col-md-6">
                        <label for="interface0Source" class="col-form-label-sm">{{'network interface' | i}}</label>
                        <div class="input-group">
                            <select class="form-control form-control-sm" id="interface0Source" name="interface0Source">
                                <option value="virbr0" selected>Linux bridge #virbr0</option>
                                <option value="virbr1">Linux bridge #virbr1</option>
                                <option value="virbr2">Linux bridge #virbr2</option>
                                <option value="virbr3">Linux bridge #virbr3</option>
                            </select>
                        </div>
                    </div>
                    <div class="form-group col-12 col-md-6">
                        <label for="disk1Size" class="col-form-label-sm">{{'hardware disk' | i}}</label>
                        <div class="input-group">
                            <input type="text" class="form-control form-control-sm" id="disk1Size"
                                   name="disk1Size" value="10"/>
                            <select class="select-twice-md" name="disk1Unit">
                                <option value="Mib">MiB</option>
                                <option value="GiB" selected>GiB</option>
                                <option value="TiB">TiB</option>
                            </select>
                        </div>
                    </div>
                    <div class="form-group col-12">
                        <label for="disk0File" class="col-form-label-sm">{{'select ISO or image' | i}}</label>
                        <div class="input-group">
                            <select class="form-control form-control-sm" id="disk0File" name="disk0File">
                                <option value="/dev/sr0">sr0</option>
                            </select>
                        </div>
                    </div>
                    </div>
                <div id="pane-automation" class="d-none">
                    <div class="form-row">
                        <div class="form-group col-12 col-md-6">
                            <label for="hostname" class="col-form-label-sm">{{'hostname' | i}}</label>
                            <input type="text" class="form-control form-control-sm" id="hostname"
                                   name="hostname" value="" placeholder="{{'hostname hint' | i}}"/>
                        </div>
                        <div class="form-group col-12 col-md-6">
                            <label for="cloudUser" class="col-form-label-sm">{{'initial user' | i}}</label>
                            <input type="text" class="form-control form-control-sm" id="cloudUser"
                                   name="cloudUser" value="" placeholder="{{'cloud user hint' | i}}"/>
                        </div>
                        <div class="form-group col-12">
                            <label for="sshKeys" class="col-form-label-sm">{{'ssh public keys' | i}}</label>
                            <textarea class="form-control form-control-sm" id="sshKeys" name="sshKeys"
                                      rows="3" placeholder="{{'ssh public keys hint' | i}}"></textarea>
                        </div>
                    </div>
                    <p class="small text-muted mb-0">{{'cloud init hint' | i}}</p>
                </div>
                </form>
                </div>
            </div>
            </div>
            <div class="modal-footer text-right">
                <button type="button" id="btn-prev" class="btn btn-outline-dark btn-sm">
                    <i class="bi bi-chevron-left" aria-hidden="true"></i>{{'previous' | i}}
                </button>
                <button type="button" id="btn-next" class="btn btn-outline-info btn-sm">
                    {{'next' | i}}<i class="bi bi-chevron-right" aria-hidden="true"></i>
                </button>
                <button type="button" id="btn-cancel" class="btn btn-outline-dark btn-sm">
                    <i class="bi bi-x-lg" aria-hidden="true"></i>{{'cancel' | i}}
                </button>
                <button type="button" id="btn-submit" class="btn btn-outline-success btn-sm">
                    <i class="bi bi-check-lg" aria-hidden="true"></i>{{'create' | i}}
                </button>
            </div>
        </div>
        </div>`);
    }
}
