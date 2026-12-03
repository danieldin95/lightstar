import {Api} from "./api.js";
import {Alert} from "../lib/alert.js";
import {ProgressBar} from "../lib/progressbar.js"

export class UploadApi extends Api {
    // {
    //   id: '#'
    //   uuid: [datastore],
    //   tasks: 'tasks',
    //   name: ''
    // }
    constructor(props) {
        super(props);
        this.id = props.id;
        this.directory = props.directory || "";
    }

    url(uuid) {
        if (uuid) {
            const query = this.directory ? `?directory=${encodeURIComponent(this.directory)}` : "";
            return super.url(`/upload/${uuid}${query}`);
        }
        return super.url(`/upload`);
    }

    //
    // data: new FormData($('form')[0])
    // event: {start: func, process: func}
    //
    upload(data) {
        let url = this.url(this.uuids[0]);
        let now = new Date();

        let event = {
            id: this.id,
            tasks: this.tasks,
            bar: now.getTime(),
            progress: function(e) {
                if (e.lengthComputable) {
                    $(this.id).find(`#${this.bar} .progress-bar`).css('width', `${e.loaded / e.total * 100}%`);
                }
            },
            success: function(e) {
                $(this.id).find(`#${this.bar}`).remove();
                Alert.success(this.tasks,`upload ${e.message}`);
            },
            start: function(e) {
                $(this.id).append(ProgressBar(this.bar));
            },
            fail: function(e) {
                $(this.id).find(`#${this.bar}`).remove();
                Alert.danger(this.tasks,`POST ${url}: ${e.responseText}`);
            }
        };
        $.ajax({
            url: url,
            type: 'POST',
            data: data,
            contentType: false,
            processData: false,
            success: function (resp) { event.success(resp); },
            xhr: function () {
                event.start();

                let x = $.ajaxSettings.xhr();
                x.upload.addEventListener("progress", function (e) {
                    event.progress(e);
                }, false);

                return x;
            },
        }).fail(function (e) { event.fail(e); });
    }
}
