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

    // Registers a node. The node service token is write-only from the
    // dashboard's point of view: it is sealed in nodes.json by the manager.
    addNode(body, done, fail) {
        this.postJSON("/nodes", body, done, fail);
    }

    // Edit a node: URL/token rotation and labels. An empty token keeps the
    // stored credential, and the name is immutable.
    updateNode(name, body, done, fail) {
        this.request("PATCH", `/nodes/${segment(name)}`, body, done, fail);
    }

    deleteNode(name, done, fail) {
        this.deleteJSON(`/nodes/${segment(name)}`, done, fail);
    }

    // Disable parks a node (no probes, excluded from aggregates) while keeping
    // its registration; enable probes it immediately.
    disableNode(name, done, fail) {
        this.postJSON(`/nodes/${segment(name)}/disable`, {}, done, fail);
    }

    enableNode(name, done, fail) {
        this.postJSON(`/nodes/${segment(name)}/enable`, {}, done, fail);
    }

    // Instances across every reachable node. The manager caps limit at 1000;
    // the MVP table renders a single page, so ask for the maximum up front.
    instances(done, fail) {
        this.getJSON("/cluster/instances?limit=1000", done, fail);
    }

    // One guest, resolved on the node that owns it. Names and uuids are
    // node-scoped, so the owning node is mandatory.
    instance(node, uuid, done, fail) {
        this.getJSON(`/cluster/instances/${segment(uuid)}?node=${segment(node)}`, done, fail);
    }

    // Read-only guest detail tabs: snapshots, the newest usage sample and the
    // SSH access bundle used by the cross-node console/SSH proxy.
    instanceSnapshots(uuid, node, done, fail) {
        this.getJSON(`/cluster/instances/${segment(uuid)}/snapshots?node=${segment(node)}`, done, fail);
    }

    instanceUsage(uuid, node, done, fail) {
        this.getJSON(`/cluster/instances/${segment(uuid)}/usage?node=${segment(node)}`, done, fail);
    }

    instanceSSH(uuid, node, done, fail) {
        this.getJSON(`/cluster/instances/${segment(uuid)}/ssh?node=${segment(node)}`, done, fail);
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

    // One network and its detail tabs (ports, DHCP leases, traffic stats).
    network(node, name, done, fail) {
        this.getJSON(`/cluster/networks/${segment(name)}?node=${segment(node)}`, done, fail);
    }

    networkPorts(node, name, done, fail) {
        this.getJSON(`/cluster/networks/${segment(name)}/ports?node=${segment(node)}`, done, fail);
    }

    networkLeases(node, name, done, fail) {
        this.getJSON(`/cluster/networks/${segment(name)}/leases?node=${segment(node)}`, done, fail);
    }

    networkStats(node, name, done, fail) {
        this.getJSON(`/cluster/networks/${segment(name)}/stats?node=${segment(node)}`, done, fail);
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

    // One datastore and its detail tabs (volumes, usage stats).
    datastore(node, name, done, fail) {
        this.getJSON(`/cluster/datastores/${segment(name)}?node=${segment(node)}`, done, fail);
    }

    datastoreVolumes(node, name, done, fail) {
        this.getJSON(`/cluster/datastores/${segment(name)}/volumes?node=${segment(node)}`, done, fail);
    }

    datastoreStats(node, name, done, fail) {
        this.getJSON(`/cluster/datastores/${segment(name)}/stats?node=${segment(node)}`, done, fail);
    }

    // Removal is routed by the manager to the node that owns the pool; the
    // node enforces the datastore write scope on its service token.
    deleteDatastore(name, node, done, fail) {
        this.deleteJSON(`/cluster/datastores/${segment(name)}?node=${segment(node)}`, done, fail);
    }

    // One volume of one datastore, routed to the node that owns the pool.
    deleteVolume(name, volume, node, done, fail) {
        this.deleteJSON(
            `/cluster/datastores/${segment(name)}/volumes/${segment(volume)}?node=${segment(node)}`,
            done, fail);
    }

    // Template catalog aggregated across nodes; the create dialog filters the
    // items by the selected node.
    templates(done, fail) {
        this.getJSON("/cluster/templates", done, fail);
    }

    // Image catalog aggregated across nodes.
    images(done, fail) {
        this.getJSON("/cluster/images", done, fail);
    }

    // Creates a guest on the selected node. The body follows schema.Instance:
    // maxMem is KiB (the dialog collects MiB) and start is the string
    // "true"/"false", the same wire format as /api/v1/instance. The template is
    // applied by the node, so omitted maxCpu/maxMem fall back to its defaults.
    createInstance(body, done, fail) {
        this.postJSON("/cluster/instances", body, done, fail);
    }

    // Creates a virtual network on the selected node. mode is nat or bridge;
    // prefix is the string form ("24"), matching schema.Network.
    createNetwork(body, done, fail) {
        this.postJSON("/cluster/networks", body, done, fail);
    }

    // Manager-side node health summary; the page uses generatedAt as the
    // "updated" timestamp.
    health(done, fail) {
        this.getJSON("/cluster/health", done, fail);
    }
}
