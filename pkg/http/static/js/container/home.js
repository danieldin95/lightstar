import {Container} from "./container.js"
import {SystemWid} from "../widget/index/system.js";
import {StaticsWid} from "../widget/index/statics.js";
import {PerformanceWid} from "../widget/index/performance.js";
import {GuestUsageWid} from "../widget/index/guestusage.js";
import {DatastoreWid} from "../widget/index/datastore.js";
import {I18N} from "../lib/i18n.js";
import {InstanceCreateWid} from "../widget/instance/instancecreate.js";
import {Utils} from "../lib/utils.js";
import {InstanceApi} from "../api/instanceapi.js";
import {UsersApi} from "../api/usersapi.js";
import {Role} from "../lib/role.js";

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

        // Guests may only see their own instances: host-wide datastore and
        // performance panels are admin-only views.
        let isAdmin = Role.isAdmin();

        let sys = new SystemWid({
            id: this.id('#dash-system'),
        });
        let sts = new StaticsWid({
            id: this.id('#dash-statics'),
        });
        // Guest usage is scoped to the guests the signed-in user owns, so it is
        // shown to guests as well.
        let usage = new GuestUsageWid({
            id: this.id('#dash-usage'),
        });
        let perf = isAdmin ? new PerformanceWid({
            id: this.id('#dash-performance'),
        }) : null;
        let ds = isAdmin ? new DatastoreWid({
            id: this.id('#dash-datastore'),
        }) : null;

        let refreshUsers = () => {
            if (!isAdmin) {
                return;
            }
            new UsersApi({silent: true}).list(this, (e) => {
                this.renderUsers(e && e.resp);
            }, (err) => {
                this.usersError(err);
            });
        };

        let stamp = () => {
            let now = new Date();
            let hh = String(now.getHours()).padStart(2, "0");
            let mm = String(now.getMinutes()).padStart(2, "0");
            let ss = String(now.getSeconds()).padStart(2, "0");
            $(this.id('#dash-updated')).text(`${hh}:${mm}:${ss}`);
        };
        let refresh = () => {
            sts.refresh(() => stamp());
            usage.refresh();
            if (ds) {
                ds.refresh();
            }
            if (perf) {
                perf.refresh();
            }
            refreshUsers();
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
        if (isAdmin) {
            new InstanceCreateWid({id: '#dashCreateModal'})
                .onsubmit((e) => {
                    new InstanceApi().create(Utils.toJSON(e.form));
                });
        }
    }

    renderUsers(resp) {
        let items = Array.isArray(resp) ? resp : ((resp && Array.isArray(resp.items)) ? resp.items : []);
        let total = (resp && resp.metadata && Number.isFinite(resp.metadata.total))
            ? resp.metadata.total : items.length;
        let admins = items.filter((user) => user && user.type === "admin").length;
        let guests = items.filter((user) => user && user.type === "guest").length;
        let assigned = items.filter((user) => {
            return user && user.type === "guest" && Array.isArray(user.instances) && user.instances.length > 0;
        }).length;
        this.userStat('#dash-users-all', total);
        this.userStat('#dash-users-admin', admins);
        this.userStat('#dash-users-guest', guests);
        this.userStat('#dash-users-assigned', assigned);
        $(this.id('#dash-users-status'))
            .removeClass('is-error')
            .text(this.replaceCount(I18N.i('users count'), total));
    }

    usersError(err) {
        for (let key of ['#dash-users-all', '#dash-users-admin', '#dash-users-guest', '#dash-users-assigned']) {
            $(this.id(key)).text('—');
        }
        let message = '';
        if (err) {
            message = err.responseText || err.statusText || '';
        }
        message = String(message || '').trim() || I18N.i('failed to load users');
        $(this.id('#dash-users-status')).addClass('is-error').text(message);
    }

    userStat(selector, value) {
        $(this.id(selector)).text(Number.isFinite(Number(value)) ? String(Number(value)) : '—');
    }

    replaceCount(text, count) {
        return String(text || '').replace('{count}', String(count));
    }

    template(v) {
        let isAdmin = Role.isAdmin();
        let adminHidden = isAdmin ? '' : ' d-none';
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
                    <button id="dash-create" type="button" class="btn btn-outline-info btn-sm${adminHidden}"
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
            <!-- User management card (admin only) -->
            <section id="dash-users" class="dash-panels dash-users${adminHidden}">
                <article class="dash-card dash-card-wide">
                    <div class="dash-card-head">
                        <div class="dash-card-heading">
                            <h2 class="dash-card-title">{{'user management' | i}}</h2>
                            <p class="dash-card-desc">{{'accounts roles and instance access' | i}}</p>
                        </div>
                        <span id="dash-users-status" class="dash-card-hint"></span>
                    </div>
                    <div class="dash-card-body dash-users-body">
                        <div class="dash-users-stats">
                            <div class="dash-users-stat">
                                <span id="dash-users-all" class="dash-users-value">--</span>
                                <span class="dash-users-label">{{'users' | i}}</span>
                            </div>
                            <div class="dash-users-stat is-admin">
                                <span id="dash-users-admin" class="dash-users-value">--</span>
                                <span class="dash-users-label">{{'administrators' | i}}</span>
                            </div>
                            <div class="dash-users-stat is-guest">
                                <span id="dash-users-guest" class="dash-users-value">--</span>
                                <span class="dash-users-label">{{'guests' | i}}</span>
                            </div>
                            <div class="dash-users-stat">
                                <span id="dash-users-assigned" class="dash-users-value">--</span>
                                <span class="dash-users-label">{{'assigned instance users' | i}}</span>
                            </div>
                        </div>
                        <div class="dash-users-actions">
                            <a class="btn btn-outline-dark btn-sm" href="${this.url('#/users')}">
                                <i class="bi bi-people" aria-hidden="true"></i>{{'manage users' | i}}
                            </a>
                            <a class="btn btn-outline-info btn-sm" href="${this.url('#/users')}">
                                <i class="bi bi-person-plus" aria-hidden="true"></i>{{'create user' | i}}
                            </a>
                        </div>
                    </div>
                </article>
            </section>
            <!-- SystemWid: host resources and host facts -->
            <section id="dash-system" class="dash-panels">
                <div class="dash-panel-skeleton"></div>
                <div class="dash-panel-skeleton"></div>
            </section>
            <!-- DatastoreWid: capacity and free space per datastore -->
            <section id="dash-datastore" class="dash-panels dash-datastore${adminHidden}">
                <div class="dash-panel-skeleton"></div>
            </section>
            <!-- GuestUsageWid: CPU and memory usage per running guest -->
            <section id="dash-usage" class="dash-panels dash-usage">
                <div class="dash-panel-skeleton"></div>
            </section>
            <!-- PerformanceWid: CPU and physical NIC history -->
            <section id="dash-performance" class="dash-panels dash-performance${adminHidden}">
                <div class="dash-panel-skeleton"></div>
            </section>
            <!-- Modals -->
            <div id="modals">
                <div id="dashCreateModal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true"></div>
            </div>
        </div>`)
    }
}
