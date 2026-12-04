import {Widget} from "../widget.js";
import {DataStoreApi} from "../../api/datastoresapi.js";
import {I18N} from "../../lib/i18n.js";
import {Location} from "../../lib/location.js";
import {formatBytes, renderUsageCard} from "../datastore/usagecard.js";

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
        let query = Location.query();
        let totalUsed = 0;
        let totalCapacity = 0;
        for (let item of items) {
            let capacity = Number(item.capacity) || 0;
            let available = Number(item.available) || 0;
            let used = Number(item.allocation) || Math.max(0, capacity - available);
            totalUsed += used;
            totalCapacity += capacity;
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

        let cards = items.map((item) => renderUsageCard(item, query)).join("");
        let body = cards
            ? `<div class="ds-usage-grid ds-usage-grid-dash">${cards}</div>`
            : `<div class="ds-usage-empty">${I18N.i("no datastores")}</div>`;
        $(this.id).html(`
            <article class="dash-card dash-card-wide ds-card">
                <div class="dash-card-head">
                    <div class="dash-card-heading">
                        <h2 class="dash-card-title">${I18N.i("datastore usage")}</h2>
                        <p class="dash-card-desc">${I18N.i("disk capacity and free space per datastore")}</p>
                    </div>
                    <span class="ds-summary">${summary}</span>
                </div>
                <div class="dash-card-body ds-usage-body">${body}</div>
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
