import {V1Api} from "./v1api.js";

// Image catalogue: datastore files registered as reusable images.
export class ImageCatalogApi extends V1Api {
    list(done, fail) {
        this.getJSON("/image", done, fail);
    }

    register(data, done, fail) {
        this.postJSON("/image", data, done, fail);
    }

    remove(name, force, done, fail) {
        const suffix = "/image/" + encodeURIComponent(name) + (force ? "?force=true" : "");
        this.deleteJSON(suffix, done, fail);
    }
}

// Template catalogue: image + default CPU/memory/user.
export class TemplateCatalogApi extends V1Api {
    list(done, fail) {
        this.getJSON("/template", done, fail);
    }

    create(data, done, fail) {
        this.postJSON("/template", data, done, fail);
    }

    remove(name, force, done, fail) {
        const suffix = "/template/" + encodeURIComponent(name) + (force ? "?force=true" : "");
        this.deleteJSON(suffix, done, fail);
    }
}

// API tokens for CI and other automation clients.
export class TokenApi extends V1Api {
    list(done, fail) {
        this.getJSON("/token", done, fail);
    }

    create(data, done, fail) {
        this.postJSON("/token", data, done, fail);
    }

    remove(id, done, fail) {
        this.deleteJSON("/token/" + encodeURIComponent(id), done, fail);
    }
}

// Background tasks started by batch operations.
export class TaskApi extends V1Api {
    remove(id, withInstances, done, fail) {
        const suffix = "/task/" + encodeURIComponent(id) + (withInstances ? "?withInstances=true" : "");
        this.deleteJSON(suffix, done, fail);
    }

    create(data, done, fail) {
        this.postJSON("/instance/batch", data, done, fail);
    }

    list(done, fail) {
        this.getJSON("/task", done, fail);
    }

    get(id, done, fail) {
        this.getJSON("/task/" + encodeURIComponent(id), done, fail);
    }
}

// Single guest creation. async=true answers 202 with a background task id.
export class InstanceCreateApi extends V1Api {
    createAsync(data, done, fail) {
        this.postJSON("/instance?async=true", data, done, fail);
    }
}

// Aggregated readiness of one guest.
export class InstanceStatusApi extends V1Api {
    get(uuid, done, fail) {
        this.getJSON("/instance/" + encodeURIComponent(uuid) + "/status", done, fail);
    }
}

// SSH connection bundle and userspace port mappings.
export class SshInfoApi extends V1Api {
    get(uuid, done, fail) {
        this.getJSON("/instance/" + encodeURIComponent(uuid) + "/ssh", done, fail);
    }

    setAddress(uuid, data, done, fail) {
        this.putJSON("/instance/" + encodeURIComponent(uuid) + "/ssh/address", data, done, fail);
    }

    clearAddress(uuid, done, fail) {
        this.deleteJSON("/instance/" + encodeURIComponent(uuid) + "/ssh/address", done, fail);
    }
}

export class PortMapApi extends V1Api {
    list(uuid, done, fail) {
        this.getJSON("/instance/" + encodeURIComponent(uuid) + "/portmap", done, fail);
    }

    add(uuid, data, done, fail) {
        this.postJSON("/instance/" + encodeURIComponent(uuid) + "/portmap", data, done, fail);
    }

    remove(uuid, id, done, fail) {
        this.deleteJSON("/instance/" + encodeURIComponent(uuid) + "/portmap/" + encodeURIComponent(id), done, fail);
    }
}

// SSH deploy keys used to clone private repositories.
export class DeployKeyApi extends V1Api {
    publicKeyURL(name) {
        return this.url("/secret/" + encodeURIComponent(name) + "/public-key");
    }

    list(done, fail) {
        this.getJSON("/secret", done, fail);
    }

    create(data, done, fail) {
        this.postJSON("/secret", data, done, fail);
    }

    remove(name, force, done, fail) {
        const suffix = "/secret/" + encodeURIComponent(name) + (force ? "?force=true" : "");
        this.deleteJSON(suffix, done, fail);
    }
}

// Environment access test: resolves the deploy key and runs git ls-remote.
export class EnvironmentPreflightApi extends V1Api {
    test(data, done, fail) {
        this.postJSON("/environment/preflight", data, done, fail);
    }
}

// Project environments: image + git project + injected SSH keys.
export class EnvironmentApi extends V1Api {
    list(done, fail) {
        this.getJSON("/environment", done, fail);
    }

    get(name, done, fail) {
        this.getJSON("/environment/" + encodeURIComponent(name), done, fail);
    }

    create(data, done, fail) {
        this.postJSON("/environment?async=true", data, done, fail);
    }

    remove(name, done, fail) {
        this.deleteJSON("/environment/" + encodeURIComponent(name), done, fail);
    }

    ssh(name, done, fail) {
        this.getJSON("/environment/" + encodeURIComponent(name) + "/ssh", done, fail);
    }

    // Clone and post-create transcript captured inside the guest.
    log(name, done, fail) {
        this.getJSON("/environment/" + encodeURIComponent(name) + "/log", done, fail);
    }
}
