export class Controller {
    // {
    //    id: "#xx"
    // }
    constructor(props) {
        this.id = props.id;
        this.props = props;
    }

    child(id) {
        return [this.id, id].join(" ")
    }

    bindFilter(selector, filterSelector) {
        const input = $(filterSelector || this.child('#filter'));
        if (input.length === 0) {
            return;
        }
        const apply = () => {
            const needle = String(input.val() || "").trim().toLowerCase();
            const rows = $(selector).find("tr").filter(function () {
                return $(this).find("input#on-one").length > 0;
            });
            let shown = 0;
            rows.each(function () {
                const match = !needle || $(this).text().toLowerCase().includes(needle);
                $(this).toggleClass("d-none", !match);
                if (match) {
                    shown++;
                }
            });
            $(selector).find("[data-filter-empty]").toggleClass("d-none",
                !needle || shown > 0 || rows.length === 0);
            if (this.CheckboxWid) {
                this.CheckboxWid.clear();
            }
        };
        input.on("input", apply);
        this.applyFilter = apply;
    }
}
