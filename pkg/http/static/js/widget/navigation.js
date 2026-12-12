import {Api} from "../api/api.js";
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
import {I18N} from "../lib/i18n.js";
import {PreferencesWid} from "./user/preferences.js";
import {AuditRailWid} from "./index/auditrail.js";
import {AuditFullWid} from "./index/auditfull.js";
import {Role} from "../lib/role.js";
import {Permission} from "../lib/permission.js";
import {ImageCatalogApi, TemplateCatalogApi} from "../api/automationapi.js";



const NAV_COLLAPSED_KEY = "lightstar.nav-collapsed";

// Restore the collapsed rail before the navigation renders, so the layout does
// not jump from the full-width rail on load.
export function restoreNavState() {
    try {
        if (localStorage.getItem(NAV_COLLAPSED_KEY) === "1") {
            document.documentElement.classList.add("nav-collapsed");
        }
    } catch (e) {
        // Storage can be unavailable (private mode); keep the rail expanded.
    }
}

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
        this.role = Role.get();
        this.isAdmin = this.role === "admin";
        this.active = "";
        this.auditRail = null;
        // The full audit modal is created on first use and reused, so the
        // navigation refreshes do not stack event handlers or modals.
        this.auditFull = null;
        this.countSeq = 0;
        // The node management page asks for a refresh after every mutation.
        $(window).off("lightstar:zones-changed.navigation")
            .on("lightstar:zones-changed.navigation", () => this.node());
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
                // Links with a query (e.g. the automation tabs) only match
                // when the whole hash matches, so sibling tabs stay inactive.
                const curFull = "#" + (window.location.hash ? window.location.hash.slice(1) : "");
                const matches = cur && cur === this.page(href) &&
                    (href.indexOf("?") < 0 || href === curFull);
                if (matches) {
                    $(e).addClass("active");
                } else {
                    $(e).removeClass("active");
                }
            });
        };

        new HyperApi().get(this, (e) => {
            let resp = e.resp || {};
            let user = resp.user || {};
            // The API is the source of truth; keep the shell attribute in sync
            // so the other widgets can gate on the same value.
            let role = (user.type === "admin" || user.type === "guest") ? user.type : Role.get();
            this.role = Role.set(role);
            this.isAdmin = this.role === "admin";
            // Token sessions report their scopes/groups here; password sessions
            // report neither. Permission is the single source for UI gating.
            Permission.set(user.scopes, user.groups);
            const tokenGroups = Permission.isToken() ? Permission.groups() : [];
            this.view = $(this.render(Object.assign({}, resp, {
                isAdmin: this.isAdmin,
                role: this.role,
                showAutomation: Permission.canAutomation(),
                tokenGroups: tokenGroups,
            })));
            forceActive(this.active);
            this.node();
            $(this.parent).html(this.view);
            this.auditPanel();
            this.bindCollapse();
            this.bindAuditOpen();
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
            let userName = user.name || this.user;
            this.view.find('[data-target="#preferencesModal"], [data-target="#changePasswdModal"]').on('click', function () {
                let menu = $(this).closest('.dropdown-menu');
                menu.removeClass('show');
                menu.parent('.dropdown').removeClass('show');
                menu.parent('.dropdown').find('.dropdown-toggle').attr('aria-expanded', 'false');
            });
            new ChangePasswordWid({id: '#changePasswdModal'})
                .onsubmit((e) => {
                    new PasswordApi({uuids: userName}).set(Utils.toJSON(e.form));
                });
            new PreferencesWid({id: '#preferencesModal'})
                .onsubmit((e) => {
                    let data = Utils.toJSON(e.form);
                    $.cookie('lang', data.lang);
                });
        }, (e) => {
            this.role = Role.get();
            this.isAdmin = this.role === "admin";
            this.view = $(this.render({
                user: { name: this.user },
                hyper: { host: 'default' },
                isAdmin: this.isAdmin,
                role: this.role,
                showAutomation: Permission.canAutomation(),
                tokenGroups: Permission.isToken() ? Permission.groups() : [],
            }));
            this.node();
            $(this.parent).html(this.view);
            this.auditPanel();
            this.bindCollapse();
            this.bindAuditOpen();
            this.refreshCounts();
        });
    }

    // The audit rail expand button opens the full audit browser. It is only
    // rendered for admins; the modal widget is created once and reused so
    // navigation refreshes cannot stack handlers.
    bindAuditOpen() {
        this.view.find('#nav-history-open')
            .off('click.auditfull')
            .on('click.auditfull', (e) => {
                e.preventDefault();
                this.openAudit();
            });
    }

    // The desktop rail shrinks to an icon strip. The class lives on <html> so
    // the content margin follows without a re-render; the choice is remembered
    // per browser.
    bindCollapse() {
        const root = document.documentElement;
        const button = this.view.find("#nav-collapse");
        const apply = (collapsed) => {
            root.classList.toggle("nav-collapsed", collapsed);
            const label = I18N.i(collapsed ? "expand navigation" : "collapse navigation");
            button.attr("aria-expanded", String(!collapsed))
                .attr("aria-label", label)
                .attr("title", label);
        };
        let saved = false;
        try {
            saved = localStorage.getItem(NAV_COLLAPSED_KEY) === "1";
        } catch (e) {
            saved = false;
        }
        apply(saved);
        button.off("click.navcollapse").on("click.navcollapse", () => {
            const collapsed = !root.classList.contains("nav-collapsed");
            apply(collapsed);
            try {
                localStorage.setItem(NAV_COLLAPSED_KEY, collapsed ? "1" : "0");
            } catch (e) {
                // Private mode: the toggle still works for this page view.
            }
        });
    }

    openAudit() {
        if (!this.isAdmin) {
            return;
        }
        if (!this.auditFull) {
            this.auditFull = new AuditFullWid({});
        }
        this.auditFull.open();
    }

    // The audit log lives in the rail. The navigation is rebuilt on each
    // route change, so keep one AuditRailWid and rebind it to the new nodes
    // instead of creating (and leaking) a widget per navigation refresh.
    auditPanel() {
        if (this.view.find("#nav-history-list").length === 0) {
            return;
        }
        if (!this.auditRail) {
            this.auditRail = new AuditRailWid({
                id: "#nav-history-list",
                count: "#nav-history-count",
            });
        } else {
            this.auditRail.bind();
        }
        this.auditRail.refresh();
    }

    setCount(key, value) {
        const number = Number(value);
        const count = Number.isFinite(number) && number >= 0 ? Math.floor(number) : null;
        const badge = this.view.find(`[data-nav-count="${key}"]`);
        badge.text(count === null ? "—" : (count > 99 ? "99+" : String(count)));
        if (count === null) {
            badge.removeAttr("title aria-label");
        } else {
            badge.attr("title", String(count)).attr("aria-label", `${I18N.i("total")}: ${count}`);
        }
        // Labels can be ellipsized in the narrow rail; keep their full text
        // available independently of the compact count.
        badge.siblings("span:not(.nav-count)").each(function () {
            $(this).attr("title", $(this).text());
        });
    }

    refreshCounts() {
        const seq = ++this.countSeq;
        const update = (key, value) => {
            if (seq !== this.countSeq) {
                return;
            }
            this.setCount(key, value);
        };
        const total = (resp) => {
            if (resp && resp.metadata && Number.isFinite(resp.metadata.total)) {
                return resp.metadata.total;
            }
            return resp && Array.isArray(resp.items) ? resp.items.length : 0;
        };
        new InstanceApi({silent: true}).list(this, ({resp}) => update("instances", total(resp)),
            () => update("instances", "—"));
        if (this.isAdmin) {
            new DataStoreApi({silent: true}).list(this, ({resp}) => update("datastores", total(resp)),
                () => update("datastores", "—"));
            new NetworkApi({silent: true}).list(this, ({resp}) => update("networks", total(resp)),
                () => update("networks", "—"));
        }
        // The Automation rail entry is shown to administrators and to guest
        // token sessions; only those may read the image/template catalogue.
        if (!Permission.canAutomation()) {
            return;
        }
        let automation = {done: 0, count: 0};
        const bump = (value) => {
            automation.done++;
            automation.count += Number(value) || 0;
            if (automation.done === 2) {
                update("automation", automation.count);
            }
        };
        const countOf = (resp) => {
            if (resp && Number.isFinite(resp.total)) {
                return resp.total;
            }
            return resp && Array.isArray(resp.items) ? resp.items.length : 0;
        };
        new ImageCatalogApi({silent: true}).list((resp) => bump(countOf(resp)),
            () => update("automation", "—"));
        new TemplateCatalogApi({silent: true}).list((resp) => bump(countOf(resp)),
            () => update("automation", "—"));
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
            let menu = view.find("#node");
            if (menu.length === 0) {
                return;
            }
            let zones = Array.isArray(data.resp) ? data.resp : ((data.resp && data.resp.items) || []);
            menu.empty();
            menu.append($("<div>").addClass("dropdown-header").text(I18N.i("zone")));
            for (let zone of zones) {
                let name = zone && zone.name ? String(zone.name) : "";
                if (!name) {
                    continue;
                }
                // The local node is addressed by an empty node query value.
                let local = zone.url === '';
                let value = local ? '' : name;
                let item = $("<a>")
                    .addClass("dropdown-item js-node-switch")
                    .attr("data", value);
                item.append($("<span>").addClass("node-zone-name").text(name));
                item.append(
                    $("<span>")
                        .addClass("node-zone-badge " + (local ? "is-local" : "is-remote"))
                        .text(I18N.i(local ? "local" : "remote"))
                );
                menu.append(item);
            }
            menu.find("a.js-node-switch").each(function () {
                let value = $(this).attr("data") || "";
                $(this).toggleClass("active", value === (host || ""));
            });
            menu.find("a.js-node-switch").on('click', function (e) {
                let value = $(this).attr("data");
                // reset host.
                Location.query('node', value);
                Api.host(value);
                // force to instances
                Location.set("/instances");
            });
            if (this.isAdmin) {
                menu.append($("<div>").addClass("dropdown-divider"));
                let manage = $("<a>")
                    .addClass("dropdown-item js-manage-nodes")
                    .attr("href", "javascript:void(0)")
                    .append($("<i>").addClass("bi bi-hdd-network").attr("aria-hidden", "true"))
                    .append($("<span>").text(I18N.i("manage nodes")));
                manage.on('click', (e) => {
                    e.preventDefault();
                    Location.set("/zones");
                });
                menu.append(manage);
            }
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
        v = v || {};
        // Direct render() calls (browser tests, embedded widgets) may omit the
        // permission fields; an administrator keeps the historical automation
        // entry and no token badges.
        if (v.showAutomation === undefined) {
            v.showAutomation = v.isAdmin === true;
        }
        if (v.tokenGroups === undefined) {
            v.tokenGroups = [];
        }
        if (v.tokenGroupBadges === undefined) {
            v.tokenGroupBadges = v.tokenGroups.map((group) => ({
                name: group,
                label: Permission.groupLabel(group) || group,
                short: Permission.groupShortLabel(group) || group,
            }));
        }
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
            <!-- Rail collapse (desktop only) -->
            <button id="nav-collapse" type="button" class="nav-collapse"
                    aria-label="{{'collapse navigation' | i}}" title="{{'collapse navigation' | i}}"
                    aria-expanded="true" aria-controls="navbarMore">
                <i class="bi bi-chevron-double-left" aria-hidden="true"></i>
            </button>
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
                    <a id="system" class="nav-link" href="${this.url('#/system')}" title="{{'dashboard' | i}}">
                        <i class="bi bi-grid-1x2" aria-hidden="true"></i>
                        <span>{{'dashboard' | i}}</span>
                    </a>
                </li>
                <li class="nav-item">
                    <a id="instances" class="nav-link" href="${this.url('#/instances')}" title="{{'guest instances' | i}}">
                        <i class="bi bi-window" aria-hidden="true"></i>
                        <span>{{'guest instances' | i}}</span>
                        <span class="nav-count" data-nav-count="instances">0</span>
                    </a>
                </li>
                {{if isAdmin}}
                <li class="nav-item">
                    <a id="datastore" class="nav-link" href="${this.url('#/datastores')}" title="{{'local datastores' | i}}">
                        <i class="bi bi-hdd-stack" aria-hidden="true"></i>
                        <span>{{'local datastores' | i}}</span>
                        <span class="nav-count" data-nav-count="datastores">0</span>
                    </a>
                </li>
                <li class="nav-item">
                    <a id="network" class="nav-link" href="${this.url('#/networks')}" title="{{'virtual networks' | i}}">
                        <i class="bi bi-diagram-3" aria-hidden="true"></i>
                        <span>{{'virtual networks' | i}}</span>
                        <span class="nav-count" data-nav-count="networks">0</span>
                    </a>
                </li>
                <li class="nav-item">
                    <a id="devices" class="nav-link" href="${this.url('#/devices')}" title="{{'devices' | i}}">
                        <i class="bi bi-cpu" aria-hidden="true"></i>
                        <span>{{'devices' | i}}</span>
                        <span class="nav-count" data-nav-count="devices">2</span>
                    </a>
                </li>
                <li class="nav-item">
                    <a id="cluster" class="nav-link" href="${this.url('#/cluster')}" title="{{'cluster' | i}}">
                        <i class="bi bi-hdd-rack" aria-hidden="true"></i>
                        <span>{{'cluster' | i}}</span>
                    </a>
                </li>
                {{/if}}
                {{if showAutomation}}
                <li class="nav-item">
                    <a id="automation" class="nav-link" href="${this.url('#/automation')}" title="{{'automation center' | i}}">
                        <img class="nav-logo" src="/static/images/automation.svg" alt="">
                        <span>{{'automation center' | i}}</span>
                        <span class="nav-count" data-nav-count="automation">0</span>
                    </a>
                </li>
                {{/if}}
            </ul>
            <!-- Audit log -->
            <div id="nav-history" class="nav-history">
                <div class="nav-history-head">
                    <i class="bi bi-shield-check" aria-hidden="true"></i>
                    <span class="nav-history-title">{{'audit' | i}}</span>
                    <span id="nav-history-count" class="history-count"
                          title="{{'audit records' | i}}">0</span>
                    {{if isAdmin}}
                    <button id="nav-history-open" type="button" class="nav-history-open"
                            title="{{'open audit' | i}}" aria-label="{{'open audit' | i}}">
                        <i class="bi bi-arrows-angle-expand" aria-hidden="true"></i>
                    </button>
                    {{/if}}
                </div>
                <div id="nav-history-list" class="nav-history-list" aria-live="polite"
                     aria-label="{{'audit' | i}}"></div>
            </div>
            <!-- User -->      
            <ul class="navbar-nav nav-user">
                <li class="nav-item dropdown">
                    <a id="userMore" class="nav-link dropdown-toggle" href="javascript:void(0)" data-toggle="dropdown"
                        aria-haspopup="true" aria-expanded="false" title="${this.user}">
                        <span class="nav-user-avatar" aria-hidden="true"><i class="bi bi-person"></i></span>
                        <span class="nav-user-name">${this.user}@{{hyper.host}}</span>
                    </a>
                    <div class="dropdown-menu dropdown-left" aria-labelledby="userMore">
                        <div class="dropdown-header nav-user-head">
                            <span>{{'signed in as' | i}}</span>
                            <b>${this.user}</b>
                        </div>
                        <div class="dropdown-header nav-user-head nav-user-role">
                            <span>{{'role' | i}}</span>
                            <span class="nav-role-badge{{if isAdmin}} is-admin{{else}} is-guest{{/if}}">{{if isAdmin}}{{'administrator' | i}}{{else}}{{'guest role' | i}}{{/if}}</span>
                        </div>
                        {{if tokenGroupBadges.length}}
                        <div class="dropdown-header nav-user-head nav-user-permissions" data-token-groups>
                            <span>{{'permissions' | i}}</span>
                            <span class="nav-token-groups">
                                {{each tokenGroupBadges badge}}
                                <span class="badge badge-info nav-group-badge" data-token-group="{{badge.name}}"
                                      title="{{badge.label}} ({{badge.name}})">{{badge.short}}</span>
                                {{/each}}
                            </span>
                        </div>
                        {{/if}}
                        <div class="dropdown-divider"></div>
                        <a id="fullscreen" class="dropdown-item"><i class="bi bi-arrows-fullscreen" aria-hidden="true"></i>{{'full screen' | i}}</a>
                        {{if isAdmin}}
                        <a class="dropdown-item nav-user-users" href="${this.url('#/users')}">
                            <i class="bi bi-people" aria-hidden="true"></i>{{'user management' | i}}
                        </a>
                        {{/if}}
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
