import {V1Api} from "./v1api.js";

// Auth is stored per account. Every method takes the owner (the signed-in
// caller or the account an administrator selected) and appends
// ?user=<owner> when known; the server defaults to the caller without it.
function ownerQuery(owner) {
    const value = String(owner == null ? "" : owner).trim();
    return value ? `?user=${encodeURIComponent(value)}` : "";
}

// Catalog-backed agent credentials: Codex (API key or auth.json), DeepSeek and
// codex-lb. All three can stay configured; active selects the one bootstrap
// uses for that account. Status reports configured/updatedAt and effective
// non-secret setting; secrets stay write-only.
export class CatalogAuthApi extends V1Api {
    status(owner, done, fail) {
        this.getJSON(`/catalog/auth${ownerQuery(owner)}`, done, fail);
    }

    setCodex(owner, payload, done, fail) {
        this.putJSON(`/catalog/auth/codex${ownerQuery(owner)}`, payload, done, fail);
    }

    clearCodex(owner, done, fail) {
        this.deleteJSON(`/catalog/auth/codex${ownerQuery(owner)}`, done, fail);
    }

    setDeepSeek(owner, payload, done, fail) {
        this.putJSON(`/catalog/auth/deepseek${ownerQuery(owner)}`, payload, done, fail);
    }

    clearDeepSeek(owner, done, fail) {
        this.deleteJSON(`/catalog/auth/deepseek${ownerQuery(owner)}`, done, fail);
    }

    setCodexLB(owner, payload, done, fail) {
        this.putJSON(`/catalog/auth/codex-lb${ownerQuery(owner)}`, payload, done, fail);
    }

    clearCodexLB(owner, done, fail) {
        this.deleteJSON(`/catalog/auth/codex-lb${ownerQuery(owner)}`, done, fail);
    }

    setActive(owner, provider, done, fail) {
        this.putJSON(`/catalog/auth/active${ownerQuery(owner)}`, {provider}, done, fail);
    }

    // Probe the model backend with the current form values. The server falls
    // back to the stored credential or default URL when a field is empty.
    test(owner, provider, payload, done, fail) {
        this.postJSON(`/catalog/auth/${encodeURIComponent(provider)}/test${ownerQuery(owner)}`,
            payload, done, fail);
    }

    // The download is a plain GET returning a zip attachment, so an anchor can
    // fetch it with the existing cookie auth and the browser keeps the page.
    downloadURL(owner, provider) {
        return this.url(`/catalog/auth/${encodeURIComponent(provider)}/download${ownerQuery(owner)}`);
    }
}
