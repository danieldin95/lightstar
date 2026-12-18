import {V1Api} from "./v1api.js";

// Catalog-backed agent credentials: Codex (API key or auth.json), DeepSeek and
// codex-lb. All three can stay configured; active selects the one bootstrap
// uses. Status reports configured/updatedAt and effective non-secret setting;
// secrets stay write-only.
export class CatalogAuthApi extends V1Api {
    status(done, fail) {
        this.getJSON("/catalog/auth", done, fail);
    }

    setCodex(payload, done, fail) {
        this.putJSON("/catalog/auth/codex", payload, done, fail);
    }

    clearCodex(done, fail) {
        this.deleteJSON("/catalog/auth/codex", done, fail);
    }

    setDeepSeek(payload, done, fail) {
        this.putJSON("/catalog/auth/deepseek", payload, done, fail);
    }

    clearDeepSeek(done, fail) {
        this.deleteJSON("/catalog/auth/deepseek", done, fail);
    }

    setCodexLB(payload, done, fail) {
        this.putJSON("/catalog/auth/codex-lb", payload, done, fail);
    }

    clearCodexLB(done, fail) {
        this.deleteJSON("/catalog/auth/codex-lb", done, fail);
    }

    setActive(provider, done, fail) {
        this.putJSON("/catalog/auth/active", {provider}, done, fail);
    }

    // Probe the model backend with the current form values. The server falls
    // back to the stored credential or default URL when a field is empty.
    test(provider, payload, done, fail) {
        this.postJSON(`/catalog/auth/${encodeURIComponent(provider)}/test`,
            payload, done, fail);
    }

    // The download is a plain GET returning a zip attachment, so an anchor can
    // fetch it with the existing cookie auth and the browser keeps the page.
    downloadURL(provider) {
        return this.url(`/catalog/auth/${encodeURIComponent(provider)}/download`);
    }
}
