// Selection model for list tables that follow the guest instances pattern:
// a #on-all header checkbox and #on-one row checkboxes feeding a toolbar.
//
// Differences from lib/checkbox.js: rows may be non-selectable (the signed-in
// user on the Users page, the local node on the Zones page) and filtering must
// clear the selection. Select-all therefore only covers visible, selectable
// rows, and the handlers are rebound with a namespace so a table refresh never
// stacks duplicate listeners.
export class RowSelectionWid {
    // {
    //   id: "#container #index",
    //   change: function({store: []}) {},
    // }
    constructor(props) {
        this.id = props.id;
        this.func = props.change || function () {
        };
        this.store = [];
        this.bind();
    }

    child(id) {
        return `${this.id} ${id}`;
    }

    bind() {
        let one = this.child('#on-one');
        let all = this.child('#on-all');
        $(one).off('change.rowselection').on('change.rowselection', (e) => {
            let input = e.currentTarget;
            let data = $(input).attr('data');
            if (data === undefined || input.disabled) {
                return;
            }
            if (input.checked) {
                if (this.store.indexOf(data) < 0) {
                    this.store.push(data);
                }
            } else {
                this.store = this.store.filter((value) => value !== data);
            }
            this.changed();
        });
        $(all).off('change.rowselection').on('change.rowselection', (e) => {
            this.store = [];
            let checked = e.currentTarget.checked;
            $(one).each((index, input) => {
                // Select-all must never select hidden (filtered out) rows or
                // rows the page marks as read-only.
                if (checked && !input.disabled && !$(input).closest('tr').hasClass('d-none')) {
                    this.store.push($(input).attr('data'));
                    $(input).prop('checked', true);
                } else {
                    $(input).prop('checked', false);
                }
            });
            this.changed();
        });
        $(all).prop('checked', false);
    }

    // Called after the table body was re-rendered.
    refresh() {
        this.store = [];
        this.bind();
        this.changed();
    }

    clear() {
        this.store = [];
        $(this.child('#on-one')).prop('checked', false);
        $(this.child('#on-all')).prop('checked', false);
        this.changed();
    }

    changed() {
        this.func({store: this.store.slice()});
    }
}
