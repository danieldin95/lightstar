import {Api} from "../api/api.js";
import {HyperApi} from "../api/hyperapi.js";
import {ZoneApi} from "../api/zoneapi.js";
import {Location} from "../lib/location.js";
import {ChangePasswordWid} from "./user/changepassword.js";
import {PasswordApi} from "../api/passwordapi.js";
import {Utils} from "../lib/utils.js";
import {Widget} from "./widget.js";
import {PreferencesWid} from "./user/preferences.js";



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
        });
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
        <nav id="navs" class="navbar navbar-expand-md navbar-dark bg-dark sidebar-nav">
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
                data-target="#navbarMore" aria-controls="navbarMore" aria-expanded="false" aria-label="Toggle Navigation">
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
                    </a>
                </li>
                <li class="nav-item">
                    <a id="datastore" class="nav-link" href="${this.url('#/datastores')}">
                        <i class="bi bi-hdd-stack" aria-hidden="true"></i>
                        <span>{{'local datastores' | i}}</span>
                    </a>
                </li>
                <li class="nav-item">
                    <a id="network" class="nav-link" href="${this.url('#/networks')}">
                        <i class="bi bi-diagram-3" aria-hidden="true"></i>
                        <span>{{'virtual networks' | i}}</span>
                    </a>
                </li>
                <li class="nav-item">
                    <a id="bridges" class="nav-link" href="${this.url('#/bridges')}">
                        <i class="bi bi-hdd-network" aria-hidden="true"></i>
                        <span>{{'node bridges' | i}}</span>
                    </a>
                </li>
            </ul>
            <!-- User -->      
            <ul class="navbar-nav">
                <li class="nav-item dropdown">
                    <a id="userMore" class="nav-link dropdown-toggle" href="javascript:void(0)" data-toggle="dropdown" 
                        aria-haspopup="true" aria-expanded="false">
                        ${this.user}@{{hyper.host}}
                    </a>
                    <div class="dropdown-menu dropdown-left" aria-labelledby="userMore">
                        <a id="fullscreen" class="dropdown-item">{{'full screen' | i}}</a>
                        <div class="dropdown-divider"></div>
                        <a class="dropdown-item" href="javascript:void(0)" data-toggle="modal" 
                            data-target="#preferencesModal">{{'preferences' | i}}</a>
                        <a class="dropdown-item" href="javascript:void(0)" 
                            data-toggle="modal" data-target="#changePasswdModal">{{'change password' | i}}</a>
                        <div class="dropdown-divider"></div>
                        <a class="dropdown-item" href="/ui/login">{{'logout' | i}}</a>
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
