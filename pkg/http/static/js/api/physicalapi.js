import {Api} from "./api.js";


export class PhysicalApi extends Api {
    url() {
        return super.url("/physical");
    }

    setNumVFs(pf, numVfs) {
        return $.ajax({
            url: super.url(`/sriov/${encodeURIComponent(pf)}`),
            method: "PUT",
            data: JSON.stringify({numVfs}),
            contentType: "application/json",
        });
    }
}
