import {Container} from "./container.js";
import {Permission} from "../lib/permission.js";
import {Location} from "../lib/location.js";
import {I18N} from "../lib/i18n.js";
import {TokensPage} from "../widget/user/tokenspage.js";

// Guest self-service access tokens on the PolarStar manager. Administrators
// keep using the user manager's Access Tokens tab (which can see every account);
// guests get this own-account page only. The API enforces the same boundary:
// manager listener only, own tokens only, guest-allowed presets, and a guest
// token may only mint scopes it already holds.
export class AccessTokens extends Container {
    // {
    //    parent: "#container",
    // }
    constructor(props) {
        super(props);
        if (!Permission.canManageOwnTokens()) {
            Location.set("/cluster");
            return;
        }
        this.current = "#index";
        this.render();
        this.loading();
    }

    loading() {
        this.title(I18N.i("access tokens"));
        this.page = new TokensPage({
            parent: this.id("#access-tokens"),
            local: true,
            selfService: true,
            owner: ($("hyper").attr("user") || "").trim(),
        });
    }

    template() {
        return `<div id="index"><div id="access-tokens"></div></div>`;
    }
}
