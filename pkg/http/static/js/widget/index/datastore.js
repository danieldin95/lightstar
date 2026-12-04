import {Widget} from "../widget.js";
import {DataStoreApi} from "../../api/datastoresapi.js";
import {I18N} from "../../lib/i18n.js";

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

// Dashboard card with the capacity and free space of every datastore.
export class DatastoreWid extends Widget {
    // {
    //   id: '#xx'.
    // }
    constructor(props) {
        super(props);
    }

    refresh() {
        new DataStoreApi({silent: true}).list((e) => {
            this.update(e.resp || {});
        }, () => {
            this.error();
        });
    }

    update(resp) {
        let items = Array.isArray(resp.items) ? resp.items : [];
        let totalUsed = 0;
        let totalCapacity = 0;
        let rows = "";
        for (let item of items) {
            let capacity = Number(item.capacity) || 0;
            let available = Number(item.available) || 0;
            let used = Number(item.allocation) || Math.max(0, capacity - available);
            let pct = capacity > 0 ? Math.min(100, Math.max(0, used / capacity * 100)) : 0;
            totalUsed += used;
            totalCapacity += capacity;
            let tone = pct >= 90 ? "is-danger" : (pct >= 75 ? "is-warn" : "");
            let percent = capacity > 0 ? `${pct.toFixed(1)}%` : I18N.i("unavailable");
            rows += `
                <div class="ds-row">
                    <div class="ds-row-head">
                        <span class="ds-name">
                            <i class="bi bi-hdd" aria-hidden="true"></i>${escapeHtml(item.name)}
                            <span class="ds-type">${escapeHtml(item.type || "dir")}</span>
                        </span>
                        <span class="ds-percent">${percent}</span>
                    </div>
                    <div class="ds-bar" role="progressbar" aria-valuemin="0" aria-valuemax="100"
                         aria-valuenow="${pct.toFixed(0)}">
                        <span class="ds-bar-fill ${tone}" style="width:${pct.toFixed(1)}%"></span>
                    </div>
                    <div class="ds-meta">
                        <span>${I18N.i("used")} <b>${formatBytes(used)}</b></span>
                        <span>${I18N.i("free")} <b>${formatBytes(available)}</b></span>
                        <span>${I18N.i("capacity")} <b>${formatBytes(capacity)}</b></span>
                        <span class="ds-path">${escapeHtml(sourcePath(item.source))}</span>
                    </div>
                </div>`;
        }
        if (!rows) {
            rows = `<div class="ds-empty"><i class="bi bi-hdd" aria-hidden="true"></i>${I18N.i("no datastores")}</div>`;
        }
        // Datastores can share one filesystem, so summing capacities would
        // count the same disk twice. Show the aggregate only for a single
        // datastore; otherwise just the count.
        let summary = "--";
        if (items.length === 1 && totalCapacity > 0) {
            let pct = totalUsed / totalCapacity * 100;
            summary = `${formatBytes(totalUsed)} / ${formatBytes(totalCapacity)}<b>· ${pct.toFixed(1)}%</b>`;
        } else if (items.length > 1) {
            summary = `${items.length} ${I18N.i("datastores")}`;
        }
        $(this.id).html(`
            <article class="dash-card dash-card-wide ds-card">
                <div class="dash-card-head">
                    <div class="dash-card-heading">
                        <h2 class="dash-card-title">${I18N.i("datastore usage")}</h2>
                        <p class="dash-card-desc">${I18N.i("disk capacity and free space per datastore")}</p>
                    </div>
                    <span class="ds-summary">${summary}</span>
                </div>
                <div class="dash-card-body ds-body">${rows}</div>
            </article>`);
    }

    error() {
        $(this.id).html(`
            <article class="dash-card dash-card-wide ds-card">
                <div class="dash-card-head">
                    <div class="dash-card-heading">
                        <h2 class="dash-card-title">${I18N.i("datastore usage")}</h2>
                        <p class="dash-card-desc">${I18N.i("disk capacity and free space per datastore")}</p>
                    </div>
                </div>
                <div class="dash-card-body ds-body">
                    <div class="ds-empty">${I18N.i("datastore load failed")}</div>
                </div>
            </article>`);
    }
}
