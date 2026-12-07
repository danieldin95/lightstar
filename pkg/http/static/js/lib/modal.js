export function hideModal(modal) {
    if (modal.length === 0) {
        return;
    }
    const instance = modal.data("bs.modal");
    if (instance && instance._isTransitioning) {
        // Bootstrap 4 ignores hide() during the opening transition.
        if (instance._isShown) {
            modal.off("shown.bs.modal.dismiss").one("shown.bs.modal.dismiss", () => modal.modal("hide"));
        }
        return;
    }
    modal.modal("hide");
}
