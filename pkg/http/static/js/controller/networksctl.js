import {Controller} from "./controller.js";
import {NetworkApi} from "../api/networkapi.js";
import {NetworkTableWid} from "../widget/network/networktable.js";
import {NetworkFooterWid} from "../widget/network/networkfooter.js";
import {CheckboxWid} from "../widget/common/checkbox.js";
import {ConfirmActionWid} from "../widget/common/confirmaction.js";


class CheckBoxCtl extends CheckboxWid {
}


export class NetworksCtl extends Controller {
    // {
    //   id: "#networks",
    //   onthis: function (e) {},
    // }
    constructor(props) {
        super(props);
        this.CheckboxWid = new CheckBoxCtl(props);
        this.uuids = this.CheckboxWid.uuids;
        this.table = new NetworkTableWid({id: `${this.id} #display-table`});
        this.footer = new NetworkFooterWid({id: `${this.id} #footer`});
        this.confirm = props.confirm;

        // register buttons's click.
        $(this.child('#delete')).on("click", (e) => {
            let uuids = this.uuids.store.slice();
            new ConfirmActionWid({
                id: this.confirm,
                action: "remove",
                name: uuids.join(", "),
                message: "remove",
            }).onsubmit(() => {
                new NetworkApi({uuids: uuids}).delete();
            });
            $(this.confirm).modal("show");
        });

        this.bindFilter(this.child('#display-table'));

        // refresh table and register refresh click.
        $(this.child('#refresh')).on("click", (e) => {
            this.refresh();
        });
        this.refresh();
    }

    create(data) {
        new NetworkApi().create(data);
    }

    updateFooter(e) {
        let items = (e && e.resp && e.resp.items) ? e.resp.items : [];
        this.footer.update(items);
    }

    refresh() {
        this.table.refresh((e) => {
            this.CheckboxWid.refresh();
            this.updateFooter(e);
            if (this.applyFilter) {
                this.applyFilter();
            }
            // register click on this table row.
            let func = this.props.onthis;
            if (func) {
                $(this.child('#on-this')).on('click', function(e) {
                    func({uuid: $(this).attr('data')});
                });
            }
        });
    }
}
