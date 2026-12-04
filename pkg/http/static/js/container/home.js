import {Container} from "./container.js"
import {SystemWid} from "../widget/index/system.js";
import {StaticsWid} from "../widget/index/statics.js";
import {PerformanceWid} from "../widget/index/performance.js";
import {DatastoreWid} from "../widget/index/datastore.js";
import {I18N} from "../lib/i18n.js";
import {InstanceCreateWid} from "../widget/instance/instancecreate.js";
import {Utils} from "../lib/utils.js";
import {InstanceApi} from "../api/instanceapi.js";

export class Home extends Container {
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
        this.title(I18N.i('dashboard'));

        let sys = new SystemWid({
            id: this.id('#dash-system'),
        });
        let sts = new StaticsWid({
            id: this.id('#dash-statics'),
        });
        let perf = new PerformanceWid({
            id: this.id('#dash-performance'),
        });
        let ds = new DatastoreWid({
            id: this.id('#dash-datastore'),
        });

        let stamp = () => {
            let now = new Date();
            let hh = String(now.getHours()).padStart(2, "0");
            let mm = String(now.getMinutes()).padStart(2, "0");
            let ss = String(now.getSeconds()).padStart(2, "0");
            $(this.id('#dash-updated')).text(`${hh}:${mm}:${ss}`);
        };
        let refresh = () => {
            sts.refresh(() => stamp());
            ds.refresh();
            perf.refresh();
            sys.refresh((e) => {
                let hyper = (e.resp && e.resp.hyper) || {};
                if (hyper.name) {
                    this.props.name = hyper.name;
                    $(this.id('#dash-host')).text(hyper.name);
                }
                stamp();
            });
        };
        refresh();

        $(this.id('#dash-refresh')).off('click').on('click', refresh);
        new InstanceCreateWid({id: '#dashCreateModal'})
            .onsubmit((e) => {
                new InstanceApi().create(Utils.toJSON(e.form));
            });
    }

    template(v) {
        return this.compile(`
        <div id="index" class="home-layout dash-page">
            <!-- Page header -->
            <header class="dash-head">
                <div class="dash-head-text">
                    <h1 class="dash-title page-head">
                        <span class="page-mark tone-brand"><i class="bi bi-grid-1x2" aria-hidden="true"></i></span>
                        <span>{{'dashboard' | i}}</span>
                    </h1>
                    <p class="dash-subtitle">
                        <span class="dash-subtitle-item">
                            {{'hypervisor' | i}}
                            <b id="dash-host" class="dash-host-name">${this.props.name || ""}</b>
                        </span>
                    </p>
                </div>
                <div class="dash-head-actions">
                    <span class="dash-updated">
                        {{'updated' | i}} <span id="dash-updated">--:--:--</span>
                    </span>
                    <button id="dash-refresh" type="button" class="btn btn-outline-dark btn-sm">
                        <i class="bi bi-arrow-clockwise"></i><span>{{'refresh' | i}}</span>
                    </button>
                    <button id="dash-create" type="button" class="btn btn-outline-info btn-sm"
                            data-toggle="modal" data-target="#dashCreateModal">
                        <i class="bi bi-plus-lg"></i><span>{{'create new instance' | i}}</span>
                    </button>
                </div>
            </header>
            <!-- StaticsWid: resource counters -->
            <section id="dash-statics" class="dash-kpis" aria-label="{{'resources' | i}}">
                <div class="dash-kpi-skeleton"></div>
                <div class="dash-kpi-skeleton"></div>
                <div class="dash-kpi-skeleton"></div>
                <div class="dash-kpi-skeleton"></div>
            </section>
            <!-- SystemWid: host resources and host facts -->
            <section id="dash-system" class="dash-panels">
                <div class="dash-panel-skeleton"></div>
                <div class="dash-panel-skeleton"></div>
            </section>
            <!-- DatastoreWid: capacity and free space per datastore -->
            <section id="dash-datastore" class="dash-panels dash-datastore">
                <div class="dash-panel-skeleton"></div>
            </section>
            <!-- PerformanceWid: CPU and physical NIC history -->
            <section id="dash-performance" class="dash-panels dash-performance">
                <div class="dash-panel-skeleton"></div>
            </section>
            <!-- Modals -->
            <div id="modals">
                <div id="dashCreateModal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true"></div>
            </div>
        </div>`)
    }
}
