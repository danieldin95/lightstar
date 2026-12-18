import {V1Api} from "./v1api.js";
import {GuestFactsApi, BundleApi} from "./automationapi.js";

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

    // Registers a node. The body follows schema.ClusterNode:
    // {name, url, authType: "service_token"|"legacy_basic", token?,
    //  username?, password?, insecure?, labels?}. The service token and the
    // legacy Basic password are write-only: they are sealed in nodes.json by
    // the manager and never echoed back. Legacy nodes are read-only.
    addNode(body, done, fail) {
        this.postJSON("/nodes", body, done, fail);
    }

    // Edit a node. Only the fields present in body change; an empty token or
    // password keeps the stored credential and the name is immutable.
    // Accepted: {url?, token?, labels?, insecure?:bool, authType?,
    //            username?, password?, role?, tenant?, capacity?}.
    // insecure=false is sent explicitly to turn TLS verification back on.
    updateNode(name, body, done, fail) {
        this.request("PATCH", `/nodes/${segment(name)}`, body, done, fail);
    }

    deleteNode(name, force, done, fail) {
        this.deleteJSON(`/nodes/${segment(name)}${force ? "?force=true" : ""}`, done, fail);
    }

    // Disable parks a node (no probes, excluded from aggregates) while keeping
    // its registration; enable probes it immediately.
    disableNode(name, done, fail) {
        this.postJSON(`/nodes/${segment(name)}/disable`, {}, done, fail);
    }

    enableNode(name, done, fail) {
        this.postJSON(`/nodes/${segment(name)}/enable`, {}, done, fail);
    }

    // Manager-side lifecycle actions. Reads keep working while draining;
    // maintenance and quarantine reject resource writes. All are idempotent.
    drainNode(name, done, fail) {
        this.postJSON(`/nodes/${segment(name)}/drain`, {}, done, fail);
    }

    undrainNode(name, done, fail) {
        this.postJSON(`/nodes/${segment(name)}/undrain`, {}, done, fail);
    }

    // enterMaintenance and exitMaintenance share one endpoint with an explicit
    // enabled flag so the body is unambiguous.
    maintenanceNode(name, enabled, done, fail) {
        this.postJSON(`/nodes/${segment(name)}/maintenance`, {enabled: enabled === true}, done, fail);
    }

    quarantineNode(name, done, fail) {
        this.postJSON(`/nodes/${segment(name)}/quarantine`, {}, done, fail);
    }

    releaseNode(name, done, fail) {
        this.postJSON(`/nodes/${segment(name)}/release`, {}, done, fail);
    }

    // The permission set of the service token the manager uses for one node.
    // The node answers /api/v1/token/self with that token, so the result never
    // carries the secret and is exactly what the node sees when it authorises
    // the manager's federation calls.
    nodeToken(name, done, fail) {
        this.getJSON(`/nodes/${segment(name)}/token`, done, fail);
    }

    // The node's last facts snapshot: CPU, memory, datastore capacity and the
    // allocation counters. The Cluster page uses it for the capacity column.
    nodeFacts(name, done, fail) {
        this.getJSON(`/nodes/${segment(name)}/facts`, done, fail);
    }

    // Instances across every reachable node. The manager caps limit at 1000;
    // the MVP table renders a single page, so ask for the maximum up front.
    instances(done, fail) {
        this.getJSON("/cluster/instances?limit=1000", done, fail);
    }

    // One guest. The manager resolves the UUID across nodes when node is
    // omitted; pass the node to pin the lookup or to resolve a node-scoped
    // name. The ?node= query is only appended when a node is known.
    instance(node, uuid, done, fail) {
        const query = node ? `?node=${segment(node)}` : "";
        this.getJSON(`/cluster/instances/${segment(uuid)}${query}`, done, fail);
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

    // Exports one shut-off guest disk as a new image on the guest's node. The
    // manager proxies the long qemu-img conversion to the owning node.
    exportInstanceImage(uuid, node, body, done, fail) {
        this.postJSON(`/nodes/${segment(node)}/proxy/api/v1/instance/${segment(uuid)}/export`,
            body, done, fail);
    }

    // Updates the owner recorded in the guest's node-side automation metadata.
    // The owner is what guest-scoped access control uses; an empty value clears
    // it. The manager performs the node lifecycle checks and forwards to the
    // node's PUT /api/v1/instance/{id}/owner.
    setInstanceOwner(uuid, node, owner, done, fail) {
        this.putJSON(`/cluster/instances/${segment(uuid)}/owner?node=${segment(node)}`,
            {owner: String(owner || "").trim()}, done, fail);
    }

    setResourceOwner(resource, id, node, owner, publicValue, done, fail) {
        const query = node ? `?node=${segment(node)}` : "";
        const body = {owner: String(owner || "").trim()};
        if (typeof publicValue === "boolean") body.public = publicValue;
        this.putJSON(`/cluster/${segment(resource)}/${segment(id)}/owner${query}`, body, done, fail);
    }

    // Virtual networks across every reachable node.
    networks(done, fail) {
        this.getJSON("/cluster/networks", done, fail);
    }

    // Virtual networks available on one node, including manager-owned VXLAN
    // networks with a segment on that node.
    networksForNode(node, done, fail) {
        this.getJSON(`/cluster/networks?node=${segment(node)}`, done, fail);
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

    // range selects the chart window: 1h (default) for the sparkline, 6h or
    // 24h for the zoom dialog. The node downsamples the series per range.
    networkStats(node, name, range, done, fail) {
        const query = `node=${segment(node)}` + (range ? `&range=${segment(range)}` : "");
        this.getJSON(`/cluster/networks/${segment(name)}/stats?${query}`, done, fail);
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

    // directory selects one nested directory inside a directory datastore;
    // omit it (or pass a function as the third argument) for the root listing.
    datastoreVolumes(node, name, directory, done, fail) {
        if (typeof directory === "function") {
            fail = done;
            done = directory;
            directory = "";
        }
        const params = new URLSearchParams();
        params.set("node", String(node));
        if (directory) {
            params.set("directory", String(directory));
        }
        this.getJSON(`/cluster/datastores/${segment(name)}/volumes?${params.toString()}`, done, fail);
    }

    // range selects the chart window: 1h (default) for the sparkline, 6h or
    // 24h for the zoom dialog. The node downsamples the series per range.
    datastoreStats(node, name, range, done, fail) {
        const query = `node=${segment(node)}` + (range ? `&range=${segment(range)}` : "");
        this.getJSON(`/cluster/datastores/${segment(name)}/stats?${query}`, done, fail);
    }

    // Removal is routed by the manager to the node that owns the pool; the
    // node enforces the datastore write scope on its service token.
    deleteDatastore(name, node, done, fail) {
        this.deleteJSON(`/cluster/datastores/${segment(name)}?node=${segment(node)}`, done, fail);
    }

    // One volume of one datastore, routed to the node that owns the pool.
    deleteVolume(name, volume, node, directory, done, fail) {
        if (typeof directory === "function") {
            fail = done;
            done = directory;
            directory = "";
        }
        const params = new URLSearchParams();
        params.set("node", String(node));
        if (directory) {
            params.set("directory", String(directory));
        }
        this.deleteJSON(
            `/cluster/datastores/${segment(name)}/volumes/${segment(volume)}?${params.toString()}`,
            done, fail);
    }

    // Template catalog aggregated across nodes.
    templates(options, done, fail) {
        if (typeof options === "function") {
            fail = done;
            done = options;
            options = {};
        }
        this.getJSON("/cluster/templates" + this.limitQuery(options), done, fail);
    }

    // Image catalog aggregated across nodes.
    images(options, done, fail) {
        if (typeof options === "function") {
            fail = done;
            done = options;
            options = {};
        }
        this.getJSON("/cluster/images" + this.limitQuery(options), done, fail);
    }

    // Deploy keys aggregated across nodes.
    secrets(options, done, fail) {
        if (typeof options === "function") {
            fail = done;
            done = options;
            options = {};
        }
        this.getJSON("/cluster/secrets" + this.limitQuery(options), done, fail);
    }

    // Node-local background tasks aggregated across nodes.
    nodeTasks(options, done, fail) {
        if (typeof options === "function") {
            fail = done;
            done = options;
            options = {};
        }
        this.getJSON("/cluster/node-tasks" + this.limitQuery(options), done, fail);
    }

    // Distributes deploy keys, images and guest templates to another node. The
    // PolarStar Catalog sends the whole selection at once: one group per source
    // node, each listing only the rows that node owns plus the image a template
    // references.
    // The body is {target, groups: [{source,
    // resources: ["secrets","images","templates"],
    // names: {secrets: [], images: [], templates: []}}], datastore: ""}.
    // resources/names are optional (empty = every resource); datastore only
    // applies to images and an empty value lets the manager pick the target
    // node's same-name datastore, else its first available one. A single-source
    // caller may still send {source, resources, names} instead of groups.
    // The manager validates the request, then answers 202
    // {taskId, sources, target, state:"pending"} and copies everything inside
    // that one task; follow it with task(id) until its state is done or failed.
    // The task is not cancelled by the request ending, so the dialog may close.
    copyCatalog(body, done, fail) {
        this.postJSON("/cluster/catalog/copy", body, done, fail);
    }

    limitQuery(options) {
        const limit = Number(options && options.limit);
        return limit > 0 ? `?limit=${Math.trunc(limit)}` : "";
    }

    // Automation environments aggregated across nodes. options is optional:
    // {node?, limit?, offset?}; node is the manager's ?node= alias for the
    // node filter. The envelope carries the same metadata/errors as the other
    // cluster lists (partial/stale/node results).
    environments(options, done, fail) {
        if (typeof options === "function") {
            fail = done;
            done = options;
            options = {};
        }
        options = options || {};
        const params = new URLSearchParams();
        if (options.node) {
            params.set("node", String(options.node));
        }
        if (Number(options.limit) > 0) {
            params.set("limit", String(Math.trunc(Number(options.limit))));
        }
        if (Number(options.offset) > 0) {
            params.set("offset", String(Math.trunc(Number(options.offset))));
        }
        const query = params.toString();
        this.getJSON(`/cluster/environments${query ? "?" + query : ""}`, done, fail);
    }

    // Creates a manager-owned cluster environment. The body follows
    // schema.Environment plus an optional node:
    // {name, node?, template?, image?, clone?, project:{url, ref?, path?,
    //  postCreate?, auth?:{type:"ssh_deploy_key", secretRef?}}, sshKeys?,
    //  resources?:{cpu, mem, disk}}. When node is omitted the manager places
    // the environment on a ready node that has the template. The call returns
    // 202 {taskId, name, state:"pending"}; the guest itself is created by the
    // cluster task, so the page follows it by task id instead of the response.
    createEnvironment(body, done, fail) {
        this.postJSON("/cluster/environments", body, done, fail);
    }

    // Repository reachability test on one node. The manager proxies the node's
    // preflight endpoint so the node resolves its own deploy key.
    environmentPreflight(node, body, done, fail) {
        this.postJSON(`/nodes/${segment(node)}/proxy/api/v1/environment/preflight`, body, done, fail);
    }

    // One managed environment: the list item shape plus managed, state,
    // taskId and members. A node-local environment, if any, is not resolved
    // here; the aggregated list keeps those rows.
    environment(name, done, fail) {
        this.getJSON(`/cluster/environments/${segment(name)}`, done, fail);
    }

    environmentLog(name, member, done, fail) {
        const query = member ? `?member=${segment(member)}` : "";
        this.getJSON(`/cluster/environments/${segment(name)}/log${query}`, done, fail);
    }

    // Removes the environment and its members. The manager rejects a delete
    // with 409 while the environment is still being created.
    deleteEnvironment(name, done, fail) {
        this.deleteJSON(`/cluster/environments/${segment(name)}`, done, fail);
    }

    // Copies an environment definition to a new name; the copy is a 202 task.
    cloneEnvironment(name, newName, done, fail) {
        this.postJSON(`/cluster/environments/${segment(name)}/clone`,
            {name: newName}, done, fail);
    }

    // Cluster tasks (ct- prefix) aggregate the member stages of an environment
    // create/clone/delete operation and catalog distribute. The method cannot
    // be named tasks(): V1Api uses this.tasks for the alert container.
    clusterTasks(done, fail) {
        this.getJSON("/cluster/tasks", done, fail);
    }

    task(id, done, fail) {
        this.getJSON(`/cluster/tasks/${segment(id)}`, done, fail);
    }

    // Creates a guest on the selected node. The body follows schema.Instance:
    // maxMem is KiB (the dialog collects MiB) and start is the string
    // "true"/"false", the same wire format as /api/v1/instance. The template is
    // applied by the node, so omitted maxCpu/maxMem fall back to its defaults.
    createInstance(body, done, fail) {
        this.postJSON("/cluster/instances", body, done, fail);
    }

    // Creates a virtual network on the selected node. mode is nat or bridge;
    // prefix is the string form ("24"), matching schema.Network. VXLAN mode
    // uses provider=vxlan-mesh and must declare dhcp:false.
    createNetwork(body, done, fail) {
        this.postJSON("/cluster/networks", body, done, fail);
    }

    // Edits the participating nodes (and optional extra remotes) of a
    // manager-owned VXLAN network.
    updateNetwork(name, body, done, fail) {
        this.putJSON(`/cluster/networks/${segment(name)}`, body, done, fail);
    }

    // Manager-side node health summary; the page uses generatedAt as the
    // "updated" timestamp.
    health(done, fail) {
        this.getJSON("/cluster/health", done, fail);
    }
}

// Guest diagnostics are node-local. The manager has no copy of the guest's
// console transcript or evidence bundles, so PolarStar reads them through the
// node proxy with the node's own service token.
export class ClusterGuestFactsApi extends GuestFactsApi {
    constructor(node) {
        super({silent: true});
        this.node = String(node || "");
    }

    url(suffix) {
        return `/api/v1/nodes/${segment(this.node)}/proxy/api/v1${suffix || ""}`;
    }
}

// Evidence bundles are stored on the node that captured them; keep bundle
// looks/downloads/deletes on the same node proxy.
export class ClusterBundleApi extends BundleApi {
    constructor(node) {
        super({silent: true});
        this.node = String(node || "");
    }

    url(suffix) {
        return `/api/v1/nodes/${segment(this.node)}/proxy/api/v1${suffix || ""}`;
    }
}
