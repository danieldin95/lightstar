import {Widget} from "../widget.js";
import {I18N} from "../../lib/i18n.js";
import {Location} from "../../lib/location.js";
import {renderUsageCard} from "./usagecard.js";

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
        let cards = list.map((item) => renderUsageCard(item, query)).join("");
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
}
