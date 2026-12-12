// Table row action menus. The trigger is a three-dot button; the menu is
// positioned with fixed coordinates so it is not clipped by the table's
// horizontal-scroll container. Keeping the menu inside the row preserves the
// existing delegated [data-action] handlers and their row context.
let opened = null;

function close() {
    if (!opened) {
        return;
    }
    opened.menu.removeClass("show").attr("hidden", "");
    opened.button.attr("aria-expanded", "false");
    opened = null;
}

function place(button, menu) {
    const rect = button[0].getBoundingClientRect();
    menu.css({ visibility: "hidden", display: "block" });
    const width = menu.outerWidth();
    const height = menu.outerHeight();
    let top = rect.bottom + 4;
    if (top + height > window.innerHeight - 8) {
        top = Math.max(8, rect.top - height - 4);
    }
    let left = rect.right - width;
    left = Math.max(8, Math.min(left, window.innerWidth - width - 8));
    menu.css({ top: `${Math.round(top)}px`, left: `${Math.round(left)}px`, visibility: "visible" });
}

function toggle(button) {
    const menu = button.next(".table-row-menu");
    if (menu.length === 0) {
        return;
    }
    if (opened && opened.button[0] === button[0]) {
        close();
        return;
    }
    close();
    menu.removeAttr("hidden").addClass("show");
    button.attr("aria-expanded", "true");
    place(button, menu);
    opened = { button, menu };
}

export function bindRowActionMenus() {
    $(document)
        .off("click.polarstar-rowmenu", ".table-row-more")
        .on("click.polarstar-rowmenu", ".table-row-more", function (e) {
            e.preventDefault();
            e.stopPropagation();
            toggle($(this));
        })
        .off("click.polarstar-rowmenu", ".table-row-menu [data-action]")
        .on("click.polarstar-rowmenu", ".table-row-menu [data-action]", () => close())
        .off("click.polarstar-rowmenu-outside")
        .on("click.polarstar-rowmenu-outside", (e) => {
            if (!$(e.target).closest(".table-row-actions").length) {
                close();
            }
        })
        .off("keydown.polarstar-rowmenu")
        .on("keydown.polarstar-rowmenu", (e) => {
            if (e.key === "Escape") {
                close();
            }
        });
    $(window)
        .off("resize.polarstar-rowmenu scroll.polarstar-rowmenu")
        .on("resize.polarstar-rowmenu scroll.polarstar-rowmenu", () => close());
}
