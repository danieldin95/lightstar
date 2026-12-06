import {I18N} from "../lib/i18n.js";
import {Toast} from "../lib/toast.js";

const BASE = "/api/user";

// Admin-only user management. These calls use explicit /api/user URLs: users
// are always managed on the local node, never through the selected zone.
export class UsersApi {
    constructor(props) {
        this.props = props || {};
        // Dashboard cards report failures through their own error state.
        this.silent = this.props.silent === true;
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
        return text || I18N.i("user operation failed");
    }

    failed(err, fail) {
        if (typeof fail === "function") {
            fail(err);
        }
        Toast.show("danger", `${I18N.i("user operation failed")}: ${this.errorText(err)}`);
    }

    list(data, func, fail) {
        if (typeof data === "function") {
            fail = func;
            func = data;
            data = {};
        }
        $.GET(this.url(), {format: "schema"}, (resp) => {
            if (typeof func === "function") {
                func({data: data, resp: resp});
            }
        }).fail((e) => {
            if (typeof fail === "function") {
                fail(e);
            }
            if (!this.silent) {
                Toast.show("danger", `${I18N.i("user operation failed")}: ${this.errorText(e)}`);
            }
        });
    }

    create(data, func, fail) {
        $.POST(this.url(), JSON.stringify(data), (resp) => {
            Toast.show("success", I18N.i("user created"));
            if (typeof func === "function") {
                func(resp);
            }
        }).fail((e) => this.failed(e, fail));
    }

    update(name, data, func, fail) {
        $.PUT(this.url(name), JSON.stringify(data), (resp) => {
            Toast.show("success", I18N.i("user updated"));
            if (typeof func === "function") {
                func(resp);
            }
        }).fail((e) => this.failed(e, fail));
    }

    resetPassword(name, data, func, fail) {
        $.PUT(this.url(name), JSON.stringify(data), (resp) => {
            Toast.show("success", I18N.i("password reset"));
            if (typeof func === "function") {
                func(resp);
            }
        }).fail((e) => this.failed(e, fail));
    }

    remove(name, func, fail) {
        $.DELETE(this.url(name), (resp) => {
            Toast.show("success", I18N.i("user removed"));
            if (typeof func === "function") {
                func(resp);
            }
        }).fail((e) => this.failed(e, fail));
    }
}
