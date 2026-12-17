// PolarStar login: the same session flow as the node dashboard, with the
// cluster manager's own brand.
import {LoginWid} from "./widget/login.js";
import {I18N} from "./lib/i18n.js";
import {Template} from "./lib/template.js";

$(function () {
    I18N.promise().then(function () {
        new Template();
        new LoginWid({
            parent: "#login",
            alias: "PolarStar",
            brand: "PolarStar",
            brandLogo: "/static/images/polarstar.svg",
            brandURL: "https://github.com/danieldin95/lightstar",
            brandDesc: I18N.i("polarstar tagline"),
            userCookie: "polarstar_user",
        });
    });
});
