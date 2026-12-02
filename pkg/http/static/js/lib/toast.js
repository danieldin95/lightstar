import {I18N} from "./i18n.js";

const ICONS = {
    success: "bi-check-circle-fill",
    danger: "bi-exclamation-octagon-fill",
    warning: "bi-exclamation-triangle-fill",
    info: "bi-info-circle-fill",
    primary: "bi-info-circle-fill",
};

const MAX_ITEMS = 4;

/**
 * Lightweight corner toast used for operation results.
 * Messages are plain text, so server responses cannot inject markup.
 */
export class Toast {
    static stack() {
        let stack = document.getElementById("lightstar-toast");
        if (!stack) {
            stack = document.createElement("div");
            stack.id = "lightstar-toast";
            stack.className = "lstar-toast-stack";
            stack.setAttribute("role", "status");
            stack.setAttribute("aria-live", "polite");
            document.body.appendChild(stack);
        }
        return stack;
    }

    static show(level, message, options) {
        let opts = options || {};
        let timeout = opts.timeout === undefined ? 4500 : opts.timeout;
        let stack = this.stack();
        let text = message == null ? "" : String(message);

        // Skip a duplicate that is still on screen instead of stacking it.
        for (let el of Array.from(stack.children)) {
            if (el.dataset.text === text && el.dataset.level === level) {
                return;
            }
        }
        while (stack.children.length >= MAX_ITEMS) {
            stack.removeChild(stack.lastChild);
        }

        let item = document.createElement("div");
        item.dataset.text = text;
        item.dataset.level = level;
        item.className = `lstar-toast lstar-toast-${level || "info"}`;

        let icon = document.createElement("i");
        icon.className = `bi ${ICONS[level] || ICONS.info} lstar-toast-icon`;
        icon.setAttribute("aria-hidden", "true");

        let body = document.createElement("div");
        body.className = "lstar-toast-body";
        body.textContent = text;

        let close = document.createElement("button");
        close.type = "button";
        close.className = "lstar-toast-close";
        close.setAttribute("aria-label", I18N.i("close"));
        close.innerHTML = '<i class="bi bi-x" aria-hidden="true"></i>';

        item.appendChild(icon);
        item.appendChild(body);
        item.appendChild(close);
        // Newest on top, so the corner stack grows downwards.
        stack.insertBefore(item, stack.firstChild);

        let dismiss = () => {
            if (!item.parentNode) {
                return;
            }
            item.classList.add("is-leaving");
            window.setTimeout(() => item.remove(), 180);
        };

        let timer = window.setTimeout(dismiss, timeout);
        close.addEventListener("click", () => {
            window.clearTimeout(timer);
            dismiss();
        });
    }
}
