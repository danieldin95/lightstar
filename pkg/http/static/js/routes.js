import {Devices} from "./container/devices.js";
import {Location} from "./lib/location.js";
import {Home} from "./container/home.js";
import {Guest} from "./container/guest.js";
import {Network} from "./container/network.js";
import {Pool} from "./container/pool.js";
import {Instances} from "./container/instances.js"
import {Networks} from "./container/networks.js";
import {DataStores} from "./container/datastores.js";
import {Users} from "./container/users.js";
import {Zones} from "./container/zones.js";
import {Automation} from "./container/automation.js";
import {Api} from "./api/api.js";
import {Role} from "./lib/role.js";

export class Routes {
    // {
    //   hyper: $,
    //   container: ''
    //   onchange: function(e) {}.
    // }
    constructor(props) {
        this.props = props;
        this.routes = [
            {
                prefix: "/guest/",
                function: (p) => {
                    let uuid = p.split('/', 3)[2];
                    new Guest({
                        parent: props.container,
                        uuid: uuid,
                    });
                },
            },
            {
                prefix: "/datastore/",
                admin: true,
                function: (p) => {
                    let uuid = p.split('/', 3)[2];
                    new Pool({
                        parent: props.container,
                        uuid: uuid,
                    });
                },
            },
            {
                prefix: "/network/",
                admin: true,
                function: (p) => {
                    let uuid = p.split('/', 3)[2];
                    new Network({
                        parent: props.container,
                        uuid: uuid,
                    });
                },
            },
            {
                prefix: "/instances",
                function: (p) => {
                    new Instances({
                        parent: props.container,
                        name: props.hyper.attr('name'),
                    });
                },
            },
            {
                prefix: "/datastores",
                admin: true,
                function: (p) => {
                    new DataStores({
                        parent: props.container,
                        name: props.hyper.attr('name'),
                    });
                },
            },
            {
                prefix: "/devices",
                admin: true,
                function: () => new Devices({parent: props.container}),
            },
            {
                prefix: "/bridges",
                admin: true,
                function: () => {
                    window.location.hash = "#/devices?tab=bridges";
                },
            },
            {
                prefix: "/sriov",
                admin: true,
                function: () => {
                    window.location.hash = "#/devices?tab=physical";
                },
            },
            {
                prefix: "/networks",
                admin: true,
                function: (p) => {
                    new Networks({
                        parent: props.container,
                        name: props.hyper.attr('name'),
                    });
                },
            },
            {
                prefix: "/automation",
                function: () => {
                    new Automation({parent: props.container});
                },
            },
            {
                prefix: "/users",
                admin: true,
                function: () => {
                    new Users({
                        parent: props.container,
                        name: props.hyper.attr('name'),
                    });
                },
            },
            {
                prefix: "/zones",
                admin: true,
                function: () => {
                    new Zones({
                        parent: props.container,
                        name: props.hyper.attr('name'),
                    });
                },
            },
            {
                // The cluster console moved to the standalone PolarStar
                // listener. Keep old bookmarks working instead of landing on
                // the node home page with no instance list.
                prefix: "/cluster",
                admin: true,
                function: () => {
                    if (!Role.isAdmin()) {
                        Location.set("/");
                        return;
                    }
                    window.location.href = `${window.location.protocol}//${window.location.hostname}:10011/ui#/cluster`;
                },
            },
            {
                prefix: "",
                function: (p) => {
                    new Home({
                        parent: props.container,
                        name: props.hyper.attr('name'),
                    });
                },
            },
        ];
        this.render();
        window.onhashchange = (e) => {
            let host = Location.query('node');
            Api.host(host);
            if (this.props.onchange) {
                this.props.onchange(e);
            }
            this.render();
        };
    }

    render() {
        let cur = Location.get();
        for (let rte of this.routes) {
            if (!cur.startsWith(rte.prefix)) {
                continue;
            }
            if (rte.admin && !Role.isAdmin()) {
                // Guests have no access to admin sections; send them home.
                Location.set("/");
                return;
            }
            rte.function(cur);
            break;
        }
    }
}
