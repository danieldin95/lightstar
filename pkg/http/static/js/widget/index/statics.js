import {Widget} from "../widget.js";
import {HyperApi} from "../../api/hyperapi.js";
import {I18N} from "../../lib/i18n.js";
import {Role} from "../../lib/role.js";

// Resource counters shown on the dashboard, one card each.
const CARDS = [
    {
        key: "instance",
        label: "guest instances",
        icon: "bi-window",
        tone: "sky",
        href: "#/instances",
        upLabel: "running",
        downLabel: "shutdown",
    },
    {
        key: "datastore",
        label: "local datastores",
        icon: "bi-hdd-stack",
        tone: "violet",
        href: "#/datastores",
        upLabel: "active",
        downLabel: "inactive",
    },
    {
        key: "network",
        label: "virtual networks",
        icon: "bi-diagram-3",
        tone: "emerald",
        href: "#/networks",
        upLabel: "active",
        downLabel: "inactive",
    },
    {
        key: "ports",
        label: "virtual ports",
        icon: "bi-plug",
        tone: "amber",
        href: "#/networks",
        upLabel: "up",
        downLabel: "down",
    },
];

export class StaticsWid extends Widget {
    // {
    //   id: '#xx'.
    // }
    constructor(props) {
        super(props);
    }

    refresh(data, func) {
        if (typeof data == 'function') {
            func = data;
            data = {};
        }
        new HyperApi({tasks: this.tasks}).statics(this, (e) => {
            let view = this.viewModel(e.resp || {});
            $(this.id).html(this.render(view));
            if (func) {
                func({data, resp: e.resp});
            }
        }, (err) => {
            $(this.id).html(this.renderError(err));
        });
    }

    viewModel(resp) {
        // Datastores and virtual networks are host-wide admin data; guests
        // only get their own instance and port counters.
        let isAdmin = Role.isAdmin();
        let visible = isAdmin
            ? CARDS
            : CARDS.filter((card) => card.key === "instance" || card.key === "ports");
        let cards = visible.map((card) => {
            let info = resp[card.key] || {};
            let total = Number(info.total) || 0;
            let active = Number(info.active) || 0;
            let inactive = Number(info.inactive) || 0;
            let unknown = Number(info.unknown) || 0;
            let pct = total > 0 ? Math.round(active / total * 100) : 0;
            // The network page is admin-only; send guests to their instances.
            let href = (!isAdmin && card.key === "ports") ? "#/instances" : card.href;
            return {
                key: card.key,
                label: card.label,
                icon: card.icon,
                tone: card.tone,
                upLabel: card.upLabel,
                downLabel: card.downLabel,
                href: this.url(href),
                total: total,
                active: active,
                inactive: inactive,
                unknown: unknown,
                pct: pct,
                pctText: total > 0 ? `${pct}%` : "—",
                title: total > 0 ? `${active}/${total} ${I18N.i(card.upLabel)}` : "",
            };
        });
        return {cards};
    }

    render(data) {
        return this.compile(`
            {{each cards card}}
            <a class="dash-kpi tone-{{card.tone}}" href="{{card.href}}">
                <div class="dash-kpi-top">
                    <span class="dash-kpi-icon"><i class="bi {{card.icon}}"></i></span>
                    <span class="dash-kpi-label">{{card.label | i}}</span>
                    <span class="dash-kpi-pct" title="{{card.title}}">{{card.pctText}}</span>
                </div>
                <div class="dash-kpi-value">{{card.total}}</div>
                <div class="dash-kpi-track">
                    <span class="dash-kpi-fill" style="width: {{card.pct}}%"></span>
                </div>
                <div class="dash-kpi-meta">
                    {{if card.total > 0}}
                    <span class="dash-kpi-meta-item">
                        <i class="dash-dot up"></i>{{card.active}} {{card.upLabel | i}}
                    </span>
                    {{if card.inactive > 0}}
                    <span class="dash-kpi-meta-item">
                        <i class="dash-dot down"></i>{{card.inactive}} {{card.downLabel | i}}
                    </span>
                    {{/if}}
                    {{if card.unknown > 0}}
                    <span class="dash-kpi-meta-item">
                        <i class="dash-dot unknown"></i>{{card.unknown}} {{'unknown' | i}}
                    </span>
                    {{/if}}
                    {{else}}
                    <span class="dash-kpi-meta-item is-empty">{{'no data' | i}}</span>
                    {{/if}}
                </div>
            </a>
            {{/each}}`, data);
    }

    renderError(err) {
        let message = (err && err.statusText) ? err.statusText : "request failed";
        return this.compile(`
            <div class="dash-error">
                <i class="bi bi-exclamation-triangle"></i>
                <span>{{'failed to load resources' | i}}</span>
                <code>${message}</code>
            </div>`);
    }
}
