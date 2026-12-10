import {Api} from "./api.js"
import {Alert} from "../lib/alert.js";



// normalize a comma, semicolon or whitespace separated list.
function parseList(value) {
    return String(value == null ? "" : value)
        .split(/[\s,;]+/)
        .map((item) => item.trim())
        .filter((item) => item !== "");
}

export class NetworkApi extends Api {
    // {
    //   uuids: [],
    //   tasks: 'tasks',
    //   name: ''
    // }
    constructor(props) {
        super(props);
    }

    url(uuid) {
        if (uuid) {
            return super.url(`/network/${uuid}`);
        }
        return super.url('/network');
    }

    // stats loads the live port, lease and bridge traffic statistics of one
    // network for the detail overview.
    stats(data, func, fail) {
        if (typeof data == 'function') {
            fail = func;
            func = data;
            data = {};
        }
        let url = this.url(this.uuids[0]) + "/stats";
        $.GET(url, (resp) => {
            func({data, resp});
        }).fail((e) => {
            if (fail) {
                fail(e);
            }
        });
    }

    // payload turns the form fields into the API body: one range object per
    // line, and the DNS servers as a list. An empty range asks the server to
    // generate one after the bridge address.
    payload(data) {
        let range = data.range || "";
        data.range = [];
        if (range !== "") {
            for (let line of String(range).split(/\r?\n/)) {
                if (line.indexOf(',') > 0) {
                    let [start, end] = line.split(',', 2);
                    data.range.push({start: start.trim(), end: end.trim()});
                }
            }
        }
        data.dns = parseList(data.dns);
        if (data.domain) {
            data.domain = String(data.domain).trim();
        }
        return data;
    }

    create(data) {
        super.create(this.payload(data));
    }

    update(uuid, data, done, fail) {
        let url = this.url(uuid);
        $.PUT(url, JSON.stringify(this.payload(data)), (resp) => {
            Alert.success(this.tasks, `edit ${resp.message}`);
            if (typeof done === "function") {
                done(resp);
            }
        }).fail((e) => {
            Alert.danger(this.tasks, `PUT ${url}: ${e.responseText}`);
            if (typeof fail === "function") {
                fail(e);
            }
        });
    }

    putAction(uuid, action) {
        let url = this.url(uuid) + "/" + action;
        $.PUT(url, (resp, status) => {
            Alert.success(this.tasks, `${action} '${uuid}' success`);
        }).fail((e) => {
            Alert.danger(this.tasks, `PUT ${url}: ${e.responseText}`);
        });
    }

    start(uuid) {
        this.putAction(uuid, "start");
    }

    destroy(uuid) {
        this.putAction(uuid, "destroy");
    }

    autostart(uuid, enable) {
        let url = this.url(uuid) + "/autostart?enable=" + (enable ? "true" : "false");
        $.PUT(url, (resp, status) => {
            Alert.success(this.tasks, `autostart '${uuid}' success`);
        }).fail((e) => {
            Alert.danger(this.tasks, `PUT ${url}: ${e.responseText}`);
        });
    }

    removeAction(uuid) {
        this.putAction(uuid, "remove");
    }

    remove(uuid) {
        let url = this.url(uuid);
        $.DELETE(url, (resp, status) => {
            Alert.success(this.tasks, `remove '${uuid}' success`);
        }).fail((e) => {
            Alert.danger(this.tasks, `DELETE ${url}: ${e.responseText}`);
        });
    }
}
