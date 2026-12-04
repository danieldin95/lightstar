import {Api} from "./api.js";


export class SRIOVApi extends Api {
    url() {
        return super.url("/sriov");
    }
}
