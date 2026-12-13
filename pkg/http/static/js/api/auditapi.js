// Administrator audit log. The audit trail is local server data, so these
// calls use explicit /api/audit URLs.
const BASE = "/api/audit";

function normalizeList(value) {
    return Array.isArray(value) ? value : [];
}

export class AuditApi {
    constructor(props) {
        this.props = props || {};
    }

    // Convert a datetime-local input value to the RFC3339 string the API
    // expects. Invalid/empty values are omitted.
    toRFC3339(value) {
        if (!value) {
            return "";
        }
        let date = new Date(value);
        if (isNaN(date.getTime())) {
            return "";
        }
        return date.toISOString();
    }

    params(filters) {
        let f = filters || {};
        let params = {};
        for (let key of ["q", "user", "action", "node", "method", "statusClass"]) {
            let value = f[key] == null ? "" : String(f[key]).trim();
            if (value) {
                params[key] = value;
            }
        }
        let from = this.toRFC3339(f.from);
        if (from) {
            params.from = from;
        }
        let to = this.toRFC3339(f.to);
        if (to) {
            params.to = to;
        }
        return params;
    }

    list(filters, paging, func, fail) {
        let params = this.params(filters);
        params.limit = paging && paging.limit ? paging.limit : 50;
        params.offset = paging && paging.offset ? paging.offset : 0;
        $.GET(BASE, params, (resp) => {
            if (typeof func === "function") {
                func(resp || {});
            }
        }).fail((e) => {
            if (typeof fail === "function") {
                fail(e);
            }
        });
    }

    meta(func, fail) {
        $.GET(`${BASE}/meta`, {}, (resp) => {
            if (typeof func === "function") {
                func(resp || {});
            }
        }).fail((e) => {
            if (typeof fail === "function") {
                fail(e);
            }
        });
    }

    // Filters only: the export endpoint returns every match as a CSV
    // attachment, so paging must not be forwarded.
    exportUrl(filters) {
        let params = this.params(filters);
        let query = $.param(params);
        return query ? `${BASE}/export?${query}` : `${BASE}/export`;
    }

    static actions(resp) {
        return normalizeList(resp && resp.actions);
    }

    static users(resp) {
        return normalizeList(resp && resp.users);
    }

    // Nodes that occur in the manager's aggregated audit trail (the node
    // dashboard's own meta response has no such list, so it stays empty there).
    static nodes(resp) {
        return normalizeList(resp && resp.nodes);
    }
}
