import {Widget} from "../widget.js";
import {I18N} from "../../lib/i18n.js";
import {Location} from "../../lib/location.js";

function formatBytes(value) {
    let v = Number(value);
    if (!Number.isFinite(v) || v <= 0) {
        return "0 B";
    }
    const units = ["B", "KiB", "MiB", "GiB", "TiB", "PiB"];
    let unit = 0;
    while (v >= 1024 && unit < units.length - 1) {
        v /= 1024;
        unit++;
    }
    return `${v.toFixed(unit === 0 ? 0 : 1)} ${units[unit]}`;
}

function sourcePath(source) {
    return String(source || "").replace(/^[a-z][a-z0-9+.-]*:\/\//i, "");
}

function escapeHtml(value) {
    return String(value == null ? "" : value).replace(/[&<>"']/g, (c) => ({
        "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;",
    }[c]));
}

// Capacity/usage cards shown above the datastore table.
export class DatastoreUsageWid extends Widget {
    // {
    //   id: '#xx'.
    // }
    constructor(props) {
        super(props);
    }

    update(items) {
        let list = Array.isArray(items) ? items : [];
        let query = Location.query();
        let cards = list.map((item) => this.card(item, query)).join("");
        let body = cards
            ? `<div class="ds-usage-grid">${cards}</div>`
            : `<div class="ds-usage-empty">${I18N.i("no datastores")}</div>`;
        $(this.id).html(`
            <div class="ds-usage-head">
                <span class="ds-usage-title">${I18N.i("usage")}</span>
                <span class="ds-usage-count">${list.length} ${I18N.i("datastores")}</span>
            </div>
            ${body}`);
    }

    card(item, query) {
        let capacity = Number(item.capacity) || 0;
        let available = Number(item.available) || 0;
        let used = Number(item.allocation) || Math.max(0, capacity - available);
        let pct = capacity > 0 ? Math.min(100, Math.max(0, used / capacity * 100)) : 0;
        let tone = pct >= 90 ? "is-danger" : (pct >= 75 ? "is-warn" : "");
        let pctText = capacity > 0 ? pct.toFixed(1) : "—";
        let state = item.state || "";
        let auto = item.autostart
            ? `<i class="bi bi-check-circle-fill on" title="${I18N.i("autostart")}"></i>`
            : `<i class="bi bi-dash-circle off" title="${I18N.i("autostart")}"></i>`;
        return `
            <a class="ds-usage-card" href="#/datastore/${escapeHtml(item.uuid)}?${query}">
                <div class="ds-usage-card-head">
                    <span class="ds-usage-name">
                        <i class="bi bi-hdd" aria-hidden="true"></i>${escapeHtml(item.name)}
                        <span class="ds-usage-type">${escapeHtml(item.type || "dir")}</span>
                    </span>
                    <span class="ds-usage-state st-${escapeHtml(state)}">${escapeHtml(state)}</span>
                </div>
                <div class="ds-usage-card-body">
                    <div class="ds-usage-pct">${pctText}${capacity > 0 ? "<i>%</i>" : ""}</div>
                    <div class="ds-usage-bars">
                        <div class="ds-usage-bar">
                            <span class="${tone}" style="width:${pct.toFixed(1)}%"></span>
                        </div>
                        <div class="ds-usage-meta">
                            <span><em>${I18N.i("used")}</em> <b>${formatBytes(used)}</b></span>
                            <span><em>${I18N.i("free")}</em> <b>${formatBytes(available)}</b></span>
                            <span><em>${I18N.i("capacity")}</em> <b>${formatBytes(capacity)}</b></span>
                        </div>
                    </div>
                </div>
                <div class="ds-usage-card-foot">
                    <span class="ds-usage-path" title="${escapeHtml(item.source)}">${escapeHtml(sourcePath(item.source))}</span>
                    ${auto}
                </div>
            </a>`;
    }
}
