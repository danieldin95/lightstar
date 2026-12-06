import {Api} from "./api.js";
import {Alert} from "../lib/alert.js";

// Base client for the /api/v1 automation endpoints. Unlike the legacy API,
// these return a plain envelope ({"items":[...],"total":n}) and an error
// object ({"error":{"code","message"}}).
export class V1Api extends Api {
    constructor(props) {
        super(props);
        this.tasks = (props && props.tasks) || "tasks";
    }

    url(suffix) {
        suffix = suffix || "";
        if (this._host !== "") {
            return `/host/${this._host}/api/v1${suffix}`;
        }
        return `/api/v1${suffix}`;
    }

    static reason(e) {
        try {
            const body = e.responseJSON;
            if (body && body.error && body.error.message) {
                return body.error.message;
            }
        } catch (ignore) {
        }
        return e.responseText || e.statusText || "request failed";
    }

    request(method, suffix, body, done, fail) {
        const options = {
            url: this.url(suffix),
            type: method,
            dataType: "json",
        };
        if (body !== undefined) {
            options.contentType = "application/json";
            options.data = JSON.stringify(body);
        }
        $.ajax(options).done((resp) => {
            done(resp);
        }).fail((e) => {
            if (typeof fail === "function") {
                fail(e, V1Api.reason(e));
                return;
            }
            Alert.danger(this.tasks, `${method} ${this.url(suffix)}: ${V1Api.reason(e)}`);
        });
    }

    getJSON(suffix, done, fail) {
        this.request("GET", suffix, undefined, done, fail);
    }

    postJSON(suffix, body, done, fail) {
        this.request("POST", suffix, body, done, fail);
    }

    putJSON(suffix, body, done, fail) {
        this.request("PUT", suffix, body, done, fail);
    }

    deleteJSON(suffix, done, fail) {
        this.request("DELETE", suffix, undefined, done, fail);
    }
}
