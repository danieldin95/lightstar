import {Api} from "./api.js";
import {I18N} from "../lib/i18n.js";
import {Toast} from "../lib/toast.js";

// Zone (node) management always talks to the local dashboard: the zone list
// and its credentials belong to this node, never to the currently selected
// remote host. Hence all URLs below are absolute /api and /host paths and the
// inherited Api.host() prefix is intentionally bypassed.
const BASE = "/api/zone";

export class ZoneApi extends Api {
    // {
    //   tasks: 'tasks',
    //   silent: true,
    // }
    constructor(props) {
        super(props);
    }

    url(name) {
        if (name) {
            return `${BASE}/${encodeURIComponent(name)}`;
        }
        return BASE;
    }

    errorText(err) {
        let text = "";
        if (err) {
            text = err.responseText || err.statusText || "";
        }
        text = String(text || "").trim();
        return text || I18N.i("node operation failed");
    }

    failed(err, fail) {
        if (typeof fail === "function") {
            fail(err);
        }
        Toast.show("danger", `${I18N.i("node operation failed")}: ${this.errorText(err)}`);
    }

    create(data, func, fail) {
        $.POST(this.url(), JSON.stringify(data), (resp) => {
            Toast.show("success", I18N.i("node created"));
            if (typeof func === "function") {
                func(resp);
            }
        }).fail((e) => this.failed(e, fail));
    }

    update(name, data, func, fail) {
        $.PUT(this.url(name), JSON.stringify(data), (resp) => {
            Toast.show("success", I18N.i("node updated"));
            if (typeof func === "function") {
                func(resp);
            }
        }).fail((e) => this.failed(e, fail));
    }

    remove(name, func, fail) {
        $.DELETE(this.url(name), (resp) => {
            Toast.show("success", I18N.i("node removed"));
            if (typeof func === "function") {
                func(resp);
            }
        }).fail((e) => this.failed(e, fail));
    }

    // Test the stored credentials by asking the remote dashboard for its
    // identity. /host/<name>/api/hyper is resolved and authenticated by the
    // local proxy.
    test(name, func, fail) {
        let url = `/host/${encodeURIComponent(name)}/api/hyper`;
        $.GET(url, {format: "schema"}, (resp) => {
            let hyper = (resp && resp.hyper) || {};
            let label = hyper.name || name;
            Toast.show("success", `${I18N.i("connection ok")}: ${label}`);
            if (typeof func === "function") {
                func({name: name, resp: resp});
            }
        }).fail((e) => {
            Toast.show("danger", `${I18N.i("connection failed")}: ${this.errorText(e)}`);
            if (typeof fail === "function") {
                fail(e);
            }
        });
    }
}
