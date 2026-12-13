// While a PolarStar Automation tab is open, node Automation Center widgets are
// reused unchanged against one selected node. The manager's generic proxy
// (/api/v1/nodes/{node}/proxy/api/...) swaps the caller's admin session for the
// node service token, so node APIs keep their existing contracts.
//
// Manager-only APIs are never rewritten: cluster aggregates, the node registry,
// health, and the manager user list stay local to PolarStar.
let prefix = "";

export function setNodeProxyNode(node) {
    prefix = node ? `/api/v1/nodes/${encodeURIComponent(node)}/proxy` : "";
}

export function nodeProxyNode() {
    return prefix;
}

$(function () {
    $.ajaxPrefilter(function (options) {
        if (!prefix || !options.url) {
            return;
        }
        const url = String(options.url);
        if (!url.startsWith("/api/")) {
            return;
        }
        if (url.startsWith("/api/v1/cluster") ||
            url.startsWith("/api/v1/nodes") ||
            url.startsWith("/api/user") ||
            url.startsWith("/api/health")) {
            return;
        }
        options.url = prefix + url;
    });
});
