import {FormModalWid} from "../form/formmodal.js";
import {Toast} from "../../lib/toast.js";
import {Utils} from "../../lib/utils.js";

export const ZONE_NAME_PATTERN = /^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$/;
export const LOCAL_ZONE_NAME = "localhost";
export const ZONE_DEFAULT_SCHEME = "https";
export const ZONE_DEFAULT_PORT = "10010";

// Shared base for the node dialogs. Like the user dialogs, validation runs
// before submitting and the dialog only closes from the API success callback,
// so a server error leaves the typed values in place.
export class ZoneFormWid extends FormModalWid {
    constructor(props) {
        super(props);
        this.zone = null;
    }

    loading() {
        super.loading();

        this.container().off('click.formmodal', '[name=finish-btn]');
        this.view.find('[name=finish-btn]').off('click.zoneform').on('click.zoneform', (e) => {
            e.preventDefault();
            e.stopPropagation();
            let error = this.validate();
            if (error) {
                Toast.show("warning", error);
                return;
            }
            this.submit();
        });
        this.bindUrlNormalize();
    }

    // Return a translated message when the form is invalid, "" otherwise.
    validate() {
        return "";
    }

    values() {
        return Utils.toJSON($(this.forms).serializeArray());
    }

    validUrl(value) {
        let parsed = null;
        try {
            parsed = new URL(String(value || "").trim());
        } catch (e) {
            return false;
        }
        return (parsed.protocol === "http:" || parsed.protocol === "https:") && parsed.hostname !== "";
    }

    // Explicit port as typed by the operator, before URL() normalizes default
    // ports away. Handles IPv4/name hosts and bracketed IPv6 hosts.
    explicitPort(raw) {
        let rest = String(raw || "").replace(/^[a-z][a-z0-9+.-]*:\/\//i, "");
        let authority = rest.split(/[/?#]/, 1)[0] || "";
        if (!authority) {
            return "";
        }
        if (authority.charAt(0) === "[") {
            let end = authority.indexOf("]");
            if (end < 0) {
                return "";
            }
            let match = /^:(\d+)$/.exec(authority.slice(end + 1));
            return match ? match[1] : "";
        }
        let idx = authority.lastIndexOf(":");
        if (idx < 0) {
            return "";
        }
        let port = authority.slice(idx + 1);
        return /^\d+$/.test(port) ? port : "";
    }

    // Node URLs default to https://host:10010: missing schemes get https://,
    // missing ports get :10010, trailing slashes are stripped, and explicit
    // schemes/ports (e.g. http://host:8080) are preserved.
    normalizeUrl(value) {
        let raw = String(value == null ? "" : value).trim();
        if (!raw) {
            return "";
        }
        if (!/^[a-z][a-z0-9+.-]*:\/\//i.test(raw)) {
            raw = `${ZONE_DEFAULT_SCHEME}://${raw}`;
        }
        let parsed = null;
        try {
            parsed = new URL(raw);
        } catch (e) {
            return raw.replace(/\/+$/, "");
        }
        if (parsed.protocol !== "http:" && parsed.protocol !== "https:") {
            return raw.replace(/\/+$/, "");
        }
        let hostname = parsed.hostname || "";
        if (!hostname) {
            return raw.replace(/\/+$/, "");
        }
        let port = this.explicitPort(raw) || parsed.port || ZONE_DEFAULT_PORT;
        let path = (parsed.pathname || "").replace(/\/+$/, "");
        return `${parsed.protocol}//${hostname}:${port}${path}`;
    }

    normalizeUrlField() {
        let input = $(this.forms).find("input[name='url']");
        if (input.length === 0) {
            return "";
        }
        let normalized = this.normalizeUrl(input.val());
        input.val(normalized);
        return normalized;
    }

    bindUrlNormalize() {
        $(this.forms).find("input[name='url']")
            .off("blur.zoneurl")
            .on("blur.zoneurl", () => this.normalizeUrlField());
    }
}
