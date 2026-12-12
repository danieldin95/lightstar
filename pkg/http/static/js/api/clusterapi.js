import {V1Api} from "./v1api.js";

// Cluster reads and operations are manager-local: the aggregated node view is
// always served by the dashboard that rendered the page, so these URLs must
// ignore the node= API host prefix (selecting a remote node only affects
// per-node pages).
const BASE = "/api/v1";

// Path/query segments are user controlled (guest uuid, network name, node
// name), so encode them before they reach the URL.
function segment(value) {
    return encodeURIComponent(String(value === undefined || value === null ? "" : value));
}

export class ClusterApi extends V1Api {
    // {
    //   silent: true,
    // }

    url(suffix) {
        return `${BASE}${suffix || ""}`;
    }

    // Registered nodes plus the built-in localhost node.
    nodes(done, fail) {
        this.getJSON("/nodes", done, fail);
    }

    // Instances across every reachable node. The manager caps limit at 1000;
    // the MVP table renders a single page, so ask for the maximum up front.
    instances(done, fail) {
        this.getJSON("/cluster/instances?limit=1000", done, fail);
    }

    // Power action on the node that owns the guest. The node is required
    // because names are node-scoped and the manager must not guess.
    instanceAction(uuid, node, action, done, fail) {
        this.postJSON(`/cluster/instances/${segment(uuid)}/action`,
            {node: node, action: action}, done, fail);
    }

    // Removes an inactive guest; an active guest is rejected with 409.
    deleteInstance(uuid, node, done, fail) {
        this.deleteJSON(`/cluster/instances/${segment(uuid)}?node=${segment(node)}`, done, fail);
    }

    // Virtual networks across every reachable node.
    networks(done, fail) {
        this.getJSON("/cluster/networks", done, fail);
    }

    networkAction(name, node, action, done, fail) {
        this.postJSON(`/cluster/networks/${segment(name)}/action`,
            {node: node, action: action}, done, fail);
    }

    deleteNetwork(name, node, done, fail) {
        this.deleteJSON(`/cluster/networks/${segment(name)}?node=${segment(node)}`, done, fail);
    }

    // Storage pools across every reachable node.
    datastores(done, fail) {
        this.getJSON("/cluster/datastores", done, fail);
    }

    // Manager-side node health summary; the page uses generatedAt as the
    // "updated" timestamp.
    health(done, fail) {
        this.getJSON("/cluster/health", done, fail);
    }
}
