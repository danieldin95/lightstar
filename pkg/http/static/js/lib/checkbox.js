
export class CheckboxWid {
    // {
    //  all: selector for top CheckboxWid
    //  one: selector for bottom CheckboxWid
    //  change: callback on check
    // }
    constructor(props) {
        this.one = props.one;
        this.all = props.all;
        this.func = props.change;
        this.props = props;

        this.refresh();
    }

    refresh() {
        const rows = $(this.one);
        const all = $(this.all);
        const selectable = () => rows.filter(":enabled").filter((_, row) => !$(row).closest("tr").hasClass("d-none"));
        const update = () => {
            const visible = selectable();
            const selected = visible.filter(":checked");
            all.prop({
                checked: visible.length > 0 && selected.length === visible.length,
                indeterminate: selected.length > 0 && selected.length < visible.length,
            });
            this.func({store: selected.map((_, row) => $(row).attr("data")).get()});
        };

        rows.prop("checked", false).off("change.list-checkbox").on("change.list-checkbox", update);
        all.off("change.list-checkbox").on("change.list-checkbox", () => {
            rows.prop("checked", false);
            selectable().prop("checked", all.prop("checked"));
            update();
        });
        update();
    }
}
