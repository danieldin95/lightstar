import {V1Api} from "./v1api.js";

// Cluster reads are manager-local: the aggregated node view is always served by
// the dashboard that rendered the page, so these URLs must ignore the node=
// API host prefix (selecting a remote node only affects per-node pages).
const BASE = "/api/v1";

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

    // Manager-side node health summary; the page uses generatedAt as the
    // "updated" timestamp.
    health(done, fail) {
        this.getJSON("/cluster/health", done, fail);
    }
}
