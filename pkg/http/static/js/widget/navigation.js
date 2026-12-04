import {Api} from "../api/api.js";
import {BridgeApi} from "../api/bridgeapi.js";
import {DataStoreApi} from "../api/datastoresapi.js";
import {HyperApi} from "../api/hyperapi.js";
import {InstanceApi} from "../api/instanceapi.js";
import {NetworkApi} from "../api/networkapi.js";
import {ZoneApi} from "../api/zoneapi.js";
import {Location} from "../lib/location.js";
import {ChangePasswordWid} from "./user/changepassword.js";
import {PasswordApi} from "../api/passwordapi.js";
import {Utils} from "../lib/utils.js";
import {Widget} from "./widget.js";
import {PreferencesWid} from "./user/preferences.js";
import {HistoryWid} from "./index/history.js";



export class NavigationWid extends Widget {
    // {
    //   parent: '#xx'.
    //   hyper: {}
    // }
    constructor(props) {
        super(props);
        this.parent = props.parent;
        this.user = props.hyper.attr('user');
        this.home = props.hyper.attr('name');
        this.active = "";
        this.history = null;
        this.countSeq = 0;
        this.refresh();
    }

    page(url) {
        if (url.indexOf('?') >= 0) {
            return url.split("?", 2)[0];
        }
        return url
    }

    refresh() {
        let page = Location.get("/SystemWid");
        this.active = "#" + page;
        console.log("NavigationWid.refresh", this.active);

        let forceActive = (cur) => {
            this.active = cur;
            console.log("NavigationWid.force", cur);
            this.view.find('li').each((i, e) => {
                let href = $(e).find('a').attr("href");
                if (!href) {
                    $(e).removeClass("active");
                    return;
                }
                if (cur && cur === this.page(href)) {
                    $(e).addClass("active");
                } else {
                    $(e).removeClass("active");
                }
            });
        };

        new HyperApi().get(this, (e) => {
            this.view = $(this.render(e.resp));
            forceActive(this.active);
            this.node();
            $(this.parent).html(this.view);
            this.historyPanel();
            this.refreshCounts();
            // Move account modals to body to avoid sidebar stacking-context overlay issues.
            let prefsModal = this.view.find('#preferencesModal');
            let passwdModal = this.view.find('#changePasswdModal');
            if (prefsModal.length) {
                $('body').append(prefsModal);
            }
            if (passwdModal.length) {
                $('body').append(passwdModal);
            }

            // register fullscreen click.
            this.view.find("#fullscreen").on('click', (e) => {
                this.fullscreen();
            });
            // register change password and PreferencesWid.
            let user = e.resp.user.name;
            this.view.find('[data-target="#preferencesModal"], [data-target="#changePasswdModal"]').on('click', function () {
                let menu = $(this).closest('.dropdown-menu');
                menu.removeClass('show');
                menu.parent('.dropdown').removeClass('show');
                menu.parent('.dropdown').find('.dropdown-toggle').attr('aria-expanded', 'false');
            });
            new ChangePasswordWid({id: '#changePasswdModal'})
                .onsubmit((e) => {
                    new PasswordApi({uuids: user}).set(Utils.toJSON(e.form));
                });
            new PreferencesWid({id: '#preferencesModal'})
                .onsubmit((e) => {
                    let data = Utils.toJSON(e.form);
                    $.cookie('lang', data.lang);
                });
        }, (e) => {
            this.view = $(this.render({
                user: { name: this.user },
                hyper: { host: 'default' },
            }));
            this.node();
            $(this.parent).html(this.view);
            this.historyPanel();
            this.refreshCounts();
        });
    }

    // Operation history lives in the rail. The navigation is rebuilt on each
    // route change, so keep one HistoryWid and rebind it to the new nodes
    // instead of creating (and leaking) a widget per navigation refresh.
    historyPanel() {
        if (this.view.find("#nav-history-list").length === 0) {
            return;
        }
        if (!this.history) {
            this.history = new HistoryWid({
                id: "#nav-history-list",
                pageSize: 12,
                pager: {
                    prev: "#nav-history-prev",
                    next: "#nav-history-next",
                    info: "#nav-history-page",
                },
                count: "#nav-history-count",
            });
        } else {
            this.history.bind();
        }
        const search = this.view.find("#nav-history-search");
        search.val(this.history.search).off("input").on("input", (e) => {
            this.history.setSearch($(e.currentTarget).val() || "");
        });
        this.view.find("#nav-history-refresh").off("click").on("click", () => this.history.refresh());
        this.view.find("#nav-history-download").off("click").on("click", () => this.history.downloadCSV());
        this.history.refresh();
    }

    refreshCounts() {
        const seq = ++this.countSeq;
        const update = (key, value) => {
            if (seq !== this.countSeq) {
                return;
            }
            const count = Number(value);
            this.view.find(`[data-nav-count="${key}"]`).text(Number.isFinite(count) ? String(count) : "—");
        };
        const total = (resp) => {
            if (resp && resp.metadata && Number.isFinite(resp.metadata.total)) {
                return resp.metadata.total;
            }
            return resp && Array.isArray(resp.items) ? resp.items.length : 0;
        };
        new InstanceApi({silent: true}).list(this, ({resp}) => update("instances", total(resp)),
            () => update("instances", "—"));
        new DataStoreApi({silent: true}).list(this, ({resp}) => update("datastores", total(resp)),
            () => update("datastores", "—"));
        new NetworkApi({silent: true}).list(this, ({resp}) => update("networks", total(resp)),
            () => update("networks", "—"));
        new BridgeApi({silent: true}).list(({resp}) => {
            const bridges = Array.isArray(resp) ? resp.filter((item) => item && item.node) : [];
            update("bridges", bridges.length);
        }, () => update("bridges", "—"));
    }

    nodeName(host, view) {
        view = view || this.view;
        if (host === "") {
            view.find("node-name").text('localhost');
        } else {
            view.find("node-name").text(host);
        }
    }

    node() {
        let view = this.view;
        let host = Location.query('node');

        this.nodeName(host);
        new ZoneApi().list(this, (data) => {
            view.find("#node").empty();
            data.resp.forEach((v, i) => {
                let name = v['name'];
                let value = v['name'];
                if (v['url'] === '') {
                    value = '';
                }
                let elem = $(`<a class="dropdown-item" data="${value}">${name}</a>`);
                if (i === 0) {
                    elem = $(`<a class="dropdown-item" data="${value}">${name}</a>`);
                }
                view.find("#node").append(elem);
            });
            view.find("#node a").on('click', this, function (e) {
                let host = $(this).attr("data");
                // reset host.
                Location.query('node', host);
                Api.host(host);
                // fore to instances
                Location.set("/instances");
            });
        });
    }

    fullscreen() {
        let el = document.documentElement;
        let rfs = el.requestFullScreen
            || el.webkitRequestFullScreen
            || el.mozRequestFullScreen
            || el.msRequestFullScreen;
        if (rfs) {
            rfs.call(el);
        } else if (window.ActiveXObject) {
            // for Internet Explorer
            let ws = new ActiveXObject("WScript.Shell");
            if (ws != null) {
                ws.SendKeys("{F11}");
            }
        }
    }

    render(v) {
        return this.compile(`
        <nav id="navs" class="navbar navbar-expand-lg navbar-dark bg-dark sidebar-nav">
        <div class="nav-top d-flex align-items-center justify-content-between w-100">
            <!-- Brand -->
            <a class="navbar-brand" href="${this.home}" aria-label="LightStar">
                <img src="/static/images/lightstar.svg" width="30" height="30" alt="">
                <span class="brand-name">{{'lightstar' | i}}</span>
            </a>
            <!-- Zone -->
            <ul class="navbar-nav nav-zone-top">
                <li class="nav-item dropdown">
                    <a id="nodeMore" class="nav-link dropdown-toggle" href="javascript:void(0)" data-toggle="dropdown" aria-haspopup="true"
                       aria-expanded="false">
                        <node-name>localhost</node-name>
                    </a>
                    <div id="node" class="dropdown-menu" aria-labelledby="nodeMore">
                        <a class="dropdown-item" data="">default</a>
                    </div>
                </li>
            </ul>
        </div>
        <!-- Collapse bar -->
        <button class="navbar-toggler" type="button" data-toggle="collapse"
                data-target="#navbarMore" aria-controls="navbarMore" aria-expanded="false" aria-label="Toggle navigation">
            <span class="navbar-toggler-icon"/>
        </button>
        <!-- More bar -->
        <div class="collapse navbar-collapse" id="navbarMore">
            <ul class="navbar-nav mr-auto nav-main">
                <li class="nav-item">
                    <a id="system" class="nav-link" href="${this.url('#/system')}">
                        <i class="bi bi-grid-1x2" aria-hidden="true"></i>
                        <span>{{'dashboard' | i}}</span>
                    </a>
                </li>
                <li class="nav-item">
                    <a id="instances" class="nav-link" href="${this.url('#/instances')}">
                        <i class="bi bi-window" aria-hidden="true"></i>
                        <span>{{'guest instances' | i}}</span>
                        <span class="nav-count" data-nav-count="instances">0</span>
                    </a>
                </li>
                <li class="nav-item">
                    <a id="datastore" class="nav-link" href="${this.url('#/datastores')}">
                        <i class="bi bi-hdd-stack" aria-hidden="true"></i>
                        <span>{{'local datastores' | i}}</span>
                        <span class="nav-count" data-nav-count="datastores">0</span>
                    </a>
                </li>
                <li class="nav-item">
                    <a id="network" class="nav-link" href="${this.url('#/networks')}">
                        <i class="bi bi-diagram-3" aria-hidden="true"></i>
                        <span>{{'virtual networks' | i}}</span>
                        <span class="nav-count" data-nav-count="networks">0</span>
                    </a>
                </li>
                <li class="nav-section-title">{{'device management' | i}}</li>
                <li class="nav-item">
                    <a id="bridges" class="nav-link" href="${this.url('#/bridges')}">
                        <i class="bi bi-hdd-network" aria-hidden="true"></i>
                        <span>{{'node bridges' | i}}</span>
                        <span class="nav-count" data-nav-count="bridges">0</span>
                    </a>
                </li>
                <li class="nav-item">
                    <a id="sriov" class="nav-link" href="${this.url('#/sriov')}">
                        <i class="bi bi-cpu" aria-hidden="true"></i>
                        <span>{{'sriov' | i}}</span>
                    </a>
                </li>
            </ul>
            <!-- Operation history -->
            <div id="nav-history" class="nav-history">
                <div class="nav-history-head">
                    <i class="bi bi-clock-history" aria-hidden="true"></i>
                    <span class="nav-history-title">{{'history' | i}}</span>
                    <span id="nav-history-count" class="history-count"
                          title="{{'records' | i}}">0</span>
                </div>
                <div class="nav-history-search">
                    <i class="bi bi-search" aria-hidden="true"></i>
                    <input id="nav-history-search" type="search" class="form-control form-control-sm"
                           autocomplete="off" placeholder="{{'search' | i}}"
                           aria-label="{{'search' | i}}">
                </div>
                <div id="nav-history-list" class="nav-history-list" aria-live="polite"></div>
                <div class="nav-history-foot">
                    <button id="nav-history-prev" type="button" class="btn btn-sm"
                            title="{{'previous' | i}}" aria-label="{{'previous' | i}}">
                        <i class="bi bi-chevron-left" aria-hidden="true"></i>
                    </button>
                    <span id="nav-history-page" class="nav-history-page">1/1</span>
                    <button id="nav-history-next" type="button" class="btn btn-sm"
                            title="{{'next' | i}}" aria-label="{{'next' | i}}">
                        <i class="bi bi-chevron-right" aria-hidden="true"></i>
                    </button>
                    <span class="nav-history-spacer"></span>
                    <button id="nav-history-refresh" type="button" class="btn btn-sm"
                            title="{{'refresh' | i}}" aria-label="{{'refresh' | i}}">
                        <i class="bi bi-arrow-clockwise" aria-hidden="true"></i>
                    </button>
                    <button id="nav-history-download" type="button" class="btn btn-sm"
                            title="{{'download' | i}}" aria-label="{{'download' | i}}">
                        <i class="bi bi-download" aria-hidden="true"></i>
                    </button>
                </div>
            </div>
            <!-- User -->      
            <ul class="navbar-nav nav-user">
                <li class="nav-item dropdown">
                    <a id="userMore" class="nav-link dropdown-toggle" href="javascript:void(0)" data-toggle="dropdown"
                        aria-haspopup="true" aria-expanded="false">
                        <span class="nav-user-avatar" aria-hidden="true"><i class="bi bi-person"></i></span>
                        <span class="nav-user-name">${this.user}@{{hyper.host}}</span>
                    </a>
                    <div class="dropdown-menu dropdown-left" aria-labelledby="userMore">
                        <a id="fullscreen" class="dropdown-item"><i class="bi bi-arrows-fullscreen" aria-hidden="true"></i>{{'full screen' | i}}</a>
                        <div class="dropdown-divider"></div>
                        <a class="dropdown-item" href="javascript:void(0)" data-toggle="modal" 
                            data-target="#preferencesModal"><i class="bi bi-sliders" aria-hidden="true"></i>{{'preferences' | i}}</a>
                        <a class="dropdown-item" href="javascript:void(0)" 
                            data-toggle="modal" data-target="#changePasswdModal"><i class="bi bi-key" aria-hidden="true"></i>{{'change password' | i}}</a>
                        <div class="dropdown-divider"></div>
                        <a class="dropdown-item" href="/ui/login"><i class="bi bi-box-arrow-right" aria-hidden="true"></i>{{'logout' | i}}</a>
                    </div>
                </li>
            </ul>
        </div>
        </nav>
        <!-- Modals -->
        <div id="modals" class="modals">
            <div id="preferencesModal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true"></div>
            <div id="changePasswdModal" class="modal fade" tabindex="-1" role="dialog" aria-hidden="true"></div>
        </div>
        `, v)
    }
}
