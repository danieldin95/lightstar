import {Api} from "./api.js"
import {Alert} from "../lib/alert.js";


export class HyperApi extends Api {
    // {
    //   uuids: [],
    //   tasks: 'tasks',
    //   name: ''
    // }
    constructor(props) {
        super(props);
    }

    url(uuid, action) {
        if (uuid) {
            if (action) {
                return super.url(`/hyper/${uuid}/${action}`);
            }
            return super.url(`/hyper/${uuid}`);
        }
        return super.url('/hyper');
    }

    statics(data, func, fail) {
        if (typeof data == "function") {
            fail = func;
            func = data;
            data = {};
        }
        let url = super.url('/hyper/statics');
        $.GET(url, {format: 'schema'}, (resp, status) => {
            func({data, resp});
        }).fail((e) => {
            if (fail) {
                fail(e)
            }
            console.log(`GET ${url}: ${e.responseText}`);
        });
    }

    // history loads the 2h/24h CPU and NIC series for the dashboard charts.
    history(data, func, fail) {
        if (typeof data == "function") {
            fail = func;
            func = data;
            data = {};
        }
        let url = super.url('/hyper/history');
        $.GET(url, {
            range: data.range || '2h',
            nic: data.nic || '',
            format: 'schema',
        }, (resp, status) => {
            func({data, resp});
        }).fail((e) => {
            if (fail) {
                fail(e)
            }
            console.log(`GET ${url}: ${e.responseText}`);
        });
    }
}
