// CentStar dashboard entry: a standalone shell that renders only the cluster
// view. It shares the static assets with the node dashboard but not its
// navigation or page graph.
import {I18N} from "./lib/i18n.js";
import {Template} from "./lib/template.js";
import {Container} from "./container/container.js";
import {Cluster} from "./container/cluster.js";

$(function () {
    I18N.promise().then(function () {
        new Template();
        Container.alias("CentStar");
        new Cluster({parent: "#container"});
    });
});
