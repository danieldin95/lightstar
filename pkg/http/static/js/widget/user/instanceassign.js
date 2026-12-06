import {I18N} from "../../lib/i18n.js";

// Shared instance-assignment picker used by the admin user dialogs. It lists
// the local instances plus the instances of every configured remote zone and
// keeps existing grants selected, including grants from older data that only
// match an instance name or UUID.

const LOCAL = "";
let CACHE = null;
let CACHE_PROMISE = null;

function normalizeList(resp) {
    if (Array.isArray(resp)) {
        return resp;
    }
    if (resp && Array.isArray(resp.items)) {
        return resp.items;
    }
    return [];
}

function get(url, data) {
    return new Promise((resolve, reject) => {
        $.GET(url, data || {}, (resp) => resolve(resp)).fail((err) => reject(err));
    });
}

function instanceOptions(resp, zone) {
    let options = [];
    for (let item of normalizeList(resp)) {
        let uuid = item && item.uuid ? String(item.uuid) : "";
        if (!uuid) {
            continue;
        }
        let name = item && item.name ? String(item.name) : uuid;
        options.push({
            value: zone ? `${zone}/${uuid}` : uuid,
            uuid: uuid,
            name: name,
            zone: zone || "",
            label: zone ? `${name} — ${zone}` : `${name} — ${I18N.i("local")}`,
        });
    }
    return options;
}

function finalize(local, groups, warning) {
    let seen = new Set();
    let options = [];
    for (let list of [local].concat(groups)) {
        for (let option of list) {
            if (seen.has(option.value)) {
                continue;
            }
            seen.add(option.value);
            options.push(option);
        }
    }
    return {options: options, warning: warning};
}

// Load once per page: the create and edit dialogs share the same list.
function loadOptions() {
    if (CACHE) {
        return Promise.resolve(CACHE);
    }
    if (CACHE_PROMISE) {
        return CACHE_PROMISE;
    }
    let warning = false;
    CACHE_PROMISE = get("/api/instance", {format: "schema"})
        .then((resp) => instanceOptions(resp, LOCAL), () => {
            warning = true;
            return [];
        })
        .then((local) => get("/api/zone", {format: "schema"}).then((resp) => normalizeList(resp), () => {
            warning = true;
            return [];
        }).then((zones) => {
            let remotes = zones.filter((zone) => {
                let url = zone && zone.url ? String(zone.url).trim() : "";
                // The local node has an empty URL; it is covered by the local
                // instance list above.
                return !!(zone && zone.name && url !== "");
            });
            let tasks = remotes.map((zone) => {
                let url = `/host/${encodeURIComponent(zone.name)}/api/instance`;
                return get(url, {format: "schema"}).then((resp) => instanceOptions(resp, zone.name), () => {
                    warning = true;
                    return [];
                });
            });
            return Promise.all(tasks).then((groups) => finalize(local, groups, warning));
        }))
        .then((result) => {
            CACHE = result;
            return result;
        }, () => {
            CACHE_PROMISE = null;
            return {options: [], warning: true};
        });
    return CACHE_PROMISE;
}

export class InstanceAssignWid {
    // {
    //   id: '#assign',
    //   grants: ['uuid', 'zone/uuid'],
    // }
    constructor(props) {
        this.id = props.id || "";
        this.grants = Array.isArray(props.grants) ? props.grants.slice() : [];
        this.options = [];
        this.extra = [];
        this.selected = new Set();
        this.filter = "";
        this.loaded = false;
        this.warning = false;

        this.renderShell();
        this.load();
    }

    renderShell() {
        this.view = $(this.id);
        this.view.html(`
            <div class="instance-assign">
                <div class="list-filter instance-assign-filter">
                    <i class="bi bi-search" aria-hidden="true"></i>
                    <input type="search" class="form-control form-control-sm js-filter" autocomplete="off"
                           placeholder="${I18N.i("filter instances")}"
                           aria-label="${I18N.i("filter instances")}">
                </div>
                <div class="instance-assign-list js-list" role="group" aria-label="${I18N.i("select instances")}">
                    <div class="instance-assign-empty">${I18N.i("loading instances")}</div>
                </div>
                <div class="instance-assign-warning js-warning d-none" role="status"></div>
            </div>`);
        this.view.find(".js-filter").off("input.instassign").on("input.instassign", (e) => {
            this.filter = ($(e.currentTarget).val() || "").trim().toLowerCase();
            this.renderList();
        });
    }

    load() {
        loadOptions().then((result) => {
            this.options = result.options || [];
            this.warning = result.warning === true;
            this.loaded = true;
            this.applyGrants();
        });
    }

    setGrants(grants) {
        this.grants = Array.isArray(grants) ? grants.slice() : [];
        this.filter = "";
        this.view.find(".js-filter").val("");
        if (this.loaded) {
            this.applyGrants();
        } else {
            this.renderList();
        }
    }

    clear() {
        this.setGrants([]);
    }

    matchOption(grant) {
        let exact = this.options.find((option) => option.value === grant);
        if (exact) {
            return exact;
        }
        let zoneName = this.options.find((option) => option.zone && `${option.zone}/${option.name}` === grant);
        if (zoneName) {
            return zoneName;
        }
        let uuid = this.options.find((option) => option.uuid === grant);
        if (uuid) {
            return uuid;
        }
        return this.options.find((option) => option.name === grant);
    }

    applyGrants() {
        let selected = new Set();
        let extra = [];
        let seen = new Set();
        for (let grant of this.grants) {
            let raw = grant === null || grant === undefined ? "" : String(grant).trim();
            if (!raw) {
                continue;
            }
            let matched = this.matchOption(raw);
            if (matched) {
                if (!seen.has(matched.value)) {
                    seen.add(matched.value);
                    selected.add(matched.value);
                }
                continue;
            }
            if (seen.has(raw)) {
                selected.add(raw);
                continue;
            }
            seen.add(raw);
            // Keep unmatched legacy grants visible instead of silently
            // dropping them when the dialog is saved.
            extra.push({value: raw, label: raw, legacy: true});
            selected.add(raw);
        }
        this.selected = selected;
        this.extra = extra;
        this.renderList();
    }

    matches(option) {
        if (!this.filter) {
            return true;
        }
        let hay = [option.label, option.value, option.name, option.uuid, option.zone]
            .filter((value) => !!value)
            .join(" ")
            .toLowerCase();
        return hay.indexOf(this.filter) >= 0;
    }

    row(option) {
        // The row is a custom flex label, not a Bootstrap .form-check: the
        // form-check-input class would absolutely position the box, which
        // breaks the row layout and lets it escape the list's overflow clip.
        let input = $("<input>")
            .attr("type", "checkbox")
            .addClass("js-instance-check")
            .attr("value", option.value)
            .prop("checked", this.selected.has(option.value));
        let label = $("<span>")
            .addClass("instance-assign-label")
            .text(option.label);
        let row = $("<label>").addClass("instance-assign-row");
        row.append(input);
        row.append(label);
        if (option.legacy) {
            row.append($("<span>").addClass("instance-assign-legacy").text(I18N.i("legacy assignment")));
        }
        return row[0];
    }

    renderList() {
        let list = this.view.find(".js-list");
        if (list.length === 0) {
            return;
        }
        let rows = [];
        for (let option of this.options.concat(this.extra)) {
            if (this.matches(option)) {
                rows.push(this.row(option));
            }
        }
        if (!this.loaded) {
            list.html(`<div class="instance-assign-empty">${I18N.i("loading instances")}</div>`);
        } else if (rows.length === 0) {
            list.html(`<div class="instance-assign-empty">${
                this.filter ? I18N.i("no matching entries") : I18N.i("no instances available")
            }</div>`);
        } else {
            list.empty();
            list.append(rows);
        }
        list.off("change.instassign").on("change.instassign", ".js-instance-check", (e) => {
            let input = e.currentTarget;
            let value = $(input).attr("value");
            if (input.checked) {
                this.selected.add(value);
            } else {
                this.selected.delete(value);
            }
        });
        this.view.find(".js-warning")
            .toggleClass("d-none", !this.warning)
            .text(this.warning ? I18N.i("some zones could not be loaded") : "");
    }

    values() {
        let result = [];
        let seen = new Set();
        for (let option of this.options.concat(this.extra)) {
            if (!this.selected.has(option.value) || seen.has(option.value)) {
                continue;
            }
            seen.add(option.value);
            result.push(option.value);
        }
        return result;
    }
}
