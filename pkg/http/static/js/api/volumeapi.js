import {Api} from "./api.js"


export class VolumeApi extends Api {
    // {
    //   uuids: [],
    //   tasks: 'tasks',
    //   name: ''
    // }
    constructor(props) {
        super(props);
        this.pool = this.props.pool;
        this.directory = this.props.directory || "";
    }

    url(uuid) {
        const query = this.directory ? `?directory=${encodeURIComponent(this.directory)}` : "";
        if (uuid) {
            return super.url(`/datastore/${this.pool}/volume/${encodeURIComponent(uuid)}${query}`);
        }
        return super.url(`/datastore/${this.pool}/volume${query}`);
    }
}
