import {Api} from "./api/api.js";
import {Location} from "./lib/location.js";
import {I18N} from "./lib/i18n.js";
import {NavigationWid} from "./widget/navigation.js";
import {Container} from "./container/container.js";
import {Routes} from "./routes.js";
import {Template} from "./lib/template.js";
import {Alert} from "./lib/alert.js";

$(function() {
    let hyper = $('hyper');
    let alias = hyper.attr('alias');
    let host = Location.query('node');
    if (!host) {
        // If host is null, using default. Keep any other query parameters
        // (for example the automation tab) instead of replacing the query.
        host = hyper.attr('default');
        const query = Location.query();
        Location.href(Location.url() + "#" + Location.get() + "?" +
            (query ? query + "&" : "") + "node=" + encodeURIComponent(host));
    }

    Api.host(host);
    Container.alias(alias);

    // Safety net: close a form dialog from its cancel button even when the
    // owning widget never bound its handler (e.g. its container was replaced).
    $(document).on("click", "[name=cancel-btn]", function (e) {
        let modal = $(this).closest(".modal");
        if (modal.length === 0) {
            return;
        }
        e.preventDefault();
        modal.modal("hide");
        window.setTimeout(function () {
            if (modal.hasClass("show") || modal.css("display") === "block") {
                modal.removeClass("show").css("display", "none").attr("aria-hidden", "true");
                $(".modal-backdrop").remove();
                $("body").removeClass("modal-open").css("padding-right", "");
            }
        }, 400);
    });

    I18N.promise().then(function () {
        // Registers the shared art-template imports (i18n, byte and time
        // formatters) used by every widget template.
        new Template();

        let nav = new NavigationWid({
            parent: "#navigation",
            home: ".",
            container: "#container",
            hyper: hyper,
        });
        let rte = new Routes({
            hyper: hyper,
            container: "#container",
            onchange: function (e) {
                // remove backdrop of modal.
                $('.modal-backdrop').remove();
                // refresh navigation (and the history panel inside it)
                nav.refresh();
            },
        });
    });
});
