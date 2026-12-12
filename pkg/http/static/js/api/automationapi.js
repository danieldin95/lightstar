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

    // Upload a local file as multipart/form-data. Metadata travels in the query
    // string so the body is the raw file stream.
    upload(query, file, done, fail, progress) {
        const params = new URLSearchParams();
        for (const [key, value] of Object.entries(query || {})) {
            if (value) {
                params.set(key, value);
            }
        }
        const suffix = "/image/upload" + (params.toString() ? "?" + params.toString() : "");
        const form = new FormData();
        form.append("file", file);
        $.ajax({
            url: this.url(suffix),
            type: "POST",
            data: form,
            dataType: "json",
            contentType: false,
            processData: false,
            xhr: () => {
                const xhr = $.ajaxSettings.xhr();
                if (progress && xhr.upload) {
                    xhr.upload.addEventListener("progress", (event) => {
                        if (event.lengthComputable) {
                            progress(event.loaded, event.total);
                        }
                    }, false);
                }
                return xhr;
            },
        }).done(done).fail((e) => {
            fail(e, V1Api.reason(e));
        });
    }

    // Report whether a remote image URL is reachable before downloading it.
    preflight(url, done, fail) {
        this.postJSON("/image/preflight", {url}, done, fail);
    }

    // Submit an asynchronous URL download; poll task() for progress.
    download(data, done, fail) {
        this.postJSON("/image/download", data, done, fail);
    }

    task(id, done, fail) {
        this.getJSON("/task/" + encodeURIComponent(id), done, fail);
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

// API tokens for CI and other automation clients. Host-aware by default (the
// Automation Center v1 API); the user manager passes local: true so token
// administration always targets the local node.
export class TokenApi extends V1Api {
    constructor(props) {
        super(props);
        this.local = !!(props && props.local);
    }

    url(suffix) {
        suffix = suffix || "";
        if (this.local) {
            return `/api/v1${suffix}`;
        }
        return super.url(suffix);
    }

    // list(done, fail) keeps the original signature; list(user, done, fail)
    // narrows the result to one owner.
    list(user, done, fail) {
        if (typeof user === "function") {
            fail = done;
            done = user;
            user = "";
        }
        let suffix = "/token";
        if (user) {
            suffix += "?user=" + encodeURIComponent(user);
        }
        this.getJSON(suffix, done, fail);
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

// Host-side serial console transcript of one guest. A zero bytes value asks
// for the server's default tail.
export class GuestConsoleLogApi extends V1Api {
    get(uuid, bytes, done, fail) {
        let suffix = "/instance/" + encodeURIComponent(uuid) + "/console-log";
        if (bytes) {
            suffix += "?bytes=" + encodeURIComponent(bytes);
        }
        this.getJSON(suffix, done, fail);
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

// Read-only environment facts of one guest: verdict, log index, drift and the
// evidence bundles captured from the guest.
export class GuestFactsApi extends V1Api {
    diagnostics(uuid, done, fail) {
        this.getJSON("/instance/" + encodeURIComponent(uuid) + "/diagnostics", done, fail);
    }

    rerunBootstrap(uuid, done, fail) {
        this.request("POST", "/instance/" + encodeURIComponent(uuid) + "/bootstrap/rerun", {}, done, fail);
    }

    logs(uuid, done, fail) {
        this.getJSON("/instance/" + encodeURIComponent(uuid) + "/logs", done, fail);
    }

    // log returns the transcript as plain text. A zero bytes value asks for the
    // server's default tail.
    log(uuid, name, bytes, done, fail) {
        $.ajax({
            url: this.logURL(uuid, name, bytes),
            type: "GET",
            dataType: "text",
        }).done(done).fail((e) => {
            if (typeof fail === "function") {
                fail(e, V1Api.reason(e));
                return;
            }
            Alert.danger(this.tasks, `GET log ${name}: ${V1Api.reason(e)}`);
        });
    }

    logURL(uuid, name, bytes) {
        let suffix = "/instance/" + encodeURIComponent(uuid) + "/logs/" + encodeURIComponent(name);
        if (bytes) {
            suffix += "?bytes=" + encodeURIComponent(bytes);
        }
        return this.url(suffix);
    }

    diff(uuid, done, fail) {
        this.getJSON("/instance/" + encodeURIComponent(uuid) + "/diff", done, fail);
    }

    bundles(uuid, done, fail) {
        this.getJSON("/instance/" + encodeURIComponent(uuid) + "/bundle", done, fail);
    }

    capture(uuid, reason, done, fail) {
        let suffix = "/instance/" + encodeURIComponent(uuid) + "/bundle";
        if (reason) {
            suffix += "?reason=" + encodeURIComponent(reason);
        }
        this.postJSON(suffix, {}, done, fail);
    }
}

// Environment-scoped facts. Logs still belong to the environment's guest and
// are read through GuestFactsApi once the guest UUID is known.
export class EnvironmentFactsApi extends V1Api {
    diagnostics(name, done, fail) {
        this.getJSON("/environment/" + encodeURIComponent(name) + "/diagnostics", done, fail);
    }

    rerunBootstrap(name, done, fail) {
        this.request("POST", "/environment/" + encodeURIComponent(name) + "/bootstrap/rerun", {}, done, fail);
    }

    diff(name, done, fail) {
        this.getJSON("/environment/" + encodeURIComponent(name) + "/diff", done, fail);
    }

    bundles(name, done, fail) {
        this.getJSON("/environment/" + encodeURIComponent(name) + "/bundle", done, fail);
    }

    capture(name, reason, done, fail) {
        let suffix = "/environment/" + encodeURIComponent(name) + "/bundle";
        if (reason) {
            suffix += "?reason=" + encodeURIComponent(reason);
        }
        this.postJSON(suffix, {}, done, fail);
    }
}

// One evidence bundle manifest and its entries.
export class BundleApi extends V1Api {
    get(id, done, fail) {
        this.getJSON("/bundle/" + encodeURIComponent(id), done, fail);
    }

    remove(id, done, fail) {
        this.deleteJSON("/bundle/" + encodeURIComponent(id), done, fail);
    }

    entryURL(id, name) {
        return this.url("/bundle/" + encodeURIComponent(id) + "/entries/" + encodeURIComponent(name));
    }
}
