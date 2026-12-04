import {Api} from "./api.js";


export class SRIOVApi extends Api {
    url(pf) {
        if (pf) {
            return super.url(`/sriov/${encodeURIComponent(pf)}`);
        }
        return super.url("/sriov");
    }

    setNumVFs(pf, numVfs) {
        return $.ajax({
            url: this.url(pf),
            method: "PUT",
            data: JSON.stringify({numVfs}),
            contentType: "application/json",
        });
    }
}
