import {Api} from "./api.js";
import {Alert} from "../lib/alert.js";
import {Utils} from "../lib/utils.js";
import {Toast} from "../lib/toast.js";
import {I18N} from "../lib/i18n.js";
import {V1Api} from "./v1api.js";
import {InstanceStatusApi} from "./automationapi.js";


export class InstanceApi extends Api {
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
                return super.url(`/instance/${uuid}/${action}`);
            }
            return super.url(`/instance/${uuid}`);
        }
        return super.url(`/instance`);
    }

    start() {
        this.uuids.forEach((uuid) => {
            let url = this.url(uuid, 'start');

            $.PUT(url, (resp, status) => {
                Alert.success(this.tasks, `start '${uuid}' success`);
            }).fail((e) => {
                Alert.danger(this.tasks,`PUT ${url}: ${e.responseText}`);
            });
        });
    }

    shutdown() {
        this.uuids.forEach((uuid) => {
            let url = this.url(uuid, 'shutdown');

            $.PUT(url, (resp, status) => {
                Alert.success(this.tasks, `shutdown '${uuid}' success`);
            }).fail((e) => {
                Alert.warn(this.tasks,`PUT ${url}: ${e.responseText}`);
            });
        });
    }

    reset() {
        this.uuids.forEach((uuid, index, err) => {
            let url = this.url(uuid, 'reset');

            $.PUT(url, (resp, status) => {
                Alert.success(this.tasks, `reset '${uuid}' success`);
            }).fail((e) => {
                Alert.danger(this.tasks,`PUT ${url}: ${e.responseText}`);
            });
        });
    }

    suspend() {
        this.uuids.forEach((uuid, index, err) => {
            let url = this.url(uuid, 'suspend');

            $.PUT(url, (resp, status) => {
                Alert.success(this.tasks, `suspend '${uuid}' success`);
            }).fail((e) => {
                Alert.danger(this.tasks,`PUT ${url}: ${e.responseText}`);
            });
        });
    }

    resume() {
        this.uuids.forEach((uuid, index, err) => {
            let url = this.url(uuid, 'resume');

            $.PUT(url, (resp, status) => {
                Alert.success(this.tasks, `resume '${uuid}' success`);
            }).fail((e) => {
                Alert.danger(this.tasks,`PUT ${url}: ${e.responseText}`);
            });
        });
    }

    destroy() {
        this.uuids.forEach((uuid, index, err) => {
            let url = this.url(uuid, 'destroy');

            $.PUT(url, (resp, status) => {
                Alert.success(this.tasks, `destroy '${uuid}' success`);
            }).fail((e) => {
                Alert.danger(this.tasks, `PUT ${url}: ${e.responseText}`);
            });
        });
    }

    remove() {
        this.uuids.forEach((uuid, index, err) => {
            let url = this.url(uuid);

            $.DELETE(url, (resp, status) => {
                Alert.success(this.tasks, `remove '${uuid}' success`);
            }).fail((e) => {
                Alert.danger(this.tasks, `DELETE ${url}: ${e.responseText}`);
            });
        });
    }

    edit(data) {
        let uuid = this.uuids[0];

        if (data.cpu !== "") {
            let url = this.url(uuid, 'processor');
            let cpu = {cpu: data.cpu, mode: data.cpuMode};

            $.PUT(url, JSON.stringify(cpu), (resp, status) => {
                Alert.success(this.tasks, `set processor for '${uuid}' success`);
            }).fail((e) => {
                Alert.warn(this.tasks,`PUT ${url}: ${e.responseText}`);
            });
        }
        if (data.memSize !== "") {
            let url = this.url(uuid, 'memory');
            let mem = {size: data.memSize, unit: data.memUnit};

            $.PUT(url, JSON.stringify(mem), (resp, status) => {
                Alert.success(this.tasks, `set memory for '${uuid}' success`);
            }).fail((e) => {
                Alert.warn(this.tasks,`PUT ${url}: ${e.responseText}`);
            });
        }
    }

    title(data) {
        let uuid = this.uuids[0];
        let url = this.url(uuid, 'title');
        let params = JSON.stringify({title: data.title});

        $.PUT(url, params, (resp, status) => {
            Alert.success(this.tasks, `destroy '${uuid}' success`);
        }).fail((e) => {
            Alert.danger(this.tasks, `PUT ${url}: ${e.responseText}`);
        });
    }

    // Export one disk of a shut-off guest as a standalone catalogue image.
    exportImage(data, done, fail) {
        let uuid = Array.isArray(this.uuids) ? this.uuids[0] : this.uuids;
        if (!uuid) {
            if (fail) {
                fail(null, "guest id is required");
            }
            return;
        }
        const url = this.v1url(`/instance/${encodeURIComponent(uuid)}/export`);
        $.ajax({
            url,
            type: "POST",
            contentType: "application/json",
            dataType: "json",
            data: JSON.stringify(data || {}),
        }).done((resp) => {
            if (done) {
                done(resp);
            }
        }).fail((e) => {
            if (fail) {
                fail(e, V1Api.reason(e));
                return;
            }
            Alert.danger(this.tasks, `POST ${url}: ${V1Api.reason(e)}`);
        });
    }

    console() {
        this.uuids.forEach((uuid, index, err) => {
            let password = '', name = '';
            if (this.props.passwd) {
                password = this.props.passwd[uuid] || "";
            }
            if (this.props.name) {
                name = this.props.name[uuid] || "";
            }
            let url = "/ui/console?id="+uuid+"&password="+password+"&title="+name;
            window.open(url);
        });
    }

    create (data) {
        const keys = String(data.sshKeys || "").split(/\r?\n/).map((key) => key.trim()).filter(Boolean);
        const automation = Boolean(data.template) || keys.length > 0 || Boolean(data.cloudUser) || Boolean(data.hostname);
        if (!automation) {
            this.createLegacy(this.schema(data));
            return;
        }
        const body = {name: data.name};
        if (data.template) {
            body.template = data.template;
            body.clone = data.clone || "linked";
        } else {
            const schema = this.schema(data);
            delete schema.boots;
            Object.assign(body, schema);
        }
        if (keys.length > 0 || data.cloudUser || data.hostname) {
            body.cloudInit = {sshKeys: keys};
            if (data.cloudUser) {
                body.cloudInit.user = data.cloudUser;
            }
            if (data.hostname) {
                body.cloudInit.hostname = data.hostname;
            }
        }
        $.ajax({
            url: this.v1url("/instance"),
            type: "POST",
            contentType: "application/json",
            dataType: "json",
            data: JSON.stringify(body),
        }).done((resp) => {
            Alert.success(this.tasks, I18N.i("guest created") + ": " + resp.name);
            this.waitReady(resp.uuid);
        }).fail((e) => {
            Alert.danger(this.tasks, V1Api.reason(e));
        });
    }

    schema (data) {
        return {
            name: data.name,
            family: data.family,
            arch: data.arch || "",
            datastore: data.datastore,
            boots: 'hd,cdrom,network',
            maxCpu: parseInt(data.cpu),
            cpuMode: data.cpuMode || '',
            maxMem: Utils.toKiB(data.memSize, data.memUnit),
            disks: [
                {source: data.disk0File},
                {size: data.disk1Size, sizeUnit: data.disk1Unit || 'MiB', source: data.disk1File || ''},
            ],
            interfaces: [
                {source: data.interface0Source, Modal: data.interface0Model || 'virtio'},
            ],
        };
    }

    createLegacy (schema) {
        $.POST(this.url(), JSON.stringify(schema), (resp, status) => {
            Alert.success(this.tasks, `create ${resp.name} success`);
        }).fail((e) => {
            Alert.danger(this.tasks,`POST ${this.url()}: ${e.responseText}`);
        });
    }

    v1url (suffix) {
        suffix = suffix || "";
        return `/api/v1${suffix}`;
    }

    // Poll the v1 status endpoint after a template/cloud-init create so the
    // operator sees the SSH endpoint without opening the guest page.
    waitReady (uuid) {
        if (!uuid) {
            return;
        }
        let left = 45;
        const tick = () => {
            new InstanceStatusApi().get(uuid, (status) => {
                if (status && status.ready) {
                    Toast.show("success", `${I18N.i("guest is ready")}: ssh ${status.ip}`, {timeout: 15000});
                    return;
                }
                if (--left <= 0) {
                    Toast.show("info", I18N.i("guest not ready yet"));
                    return;
                }
                window.setTimeout(tick, 2000);
            }, () => {
                if (--left > 0) {
                    window.setTimeout(tick, 2000);
                }
            });
        };
        window.setTimeout(tick, 2000);
    }

    stats(data, func, fail) {
        if (typeof data == 'function') {
            func = data;
            data = {};
        }
        let url = this.url('stats');

        $.GET(url, {format: 'schema'}, (resp, status) => {
            func({data, resp});
        }).fail((e) => {
            if (fail) {
                fail(e);
            }
            Alert.danger(this.tasks,`GET ${url}: ${e.responseText}`);
        });
    }

    // usage loads the CPU and memory usage sampled in the background by the
    // server for the guests the signed-in user can see.
    usage(data, func, fail) {
        if (typeof data == 'function') {
            fail = func;
            func = data;
            data = {};
        }
        let url = this.url('usage');

        $.GET(url, {format: 'schema'}, (resp, status) => {
            func({data, resp});
        }).fail((e) => {
            if (fail) {
                fail(e);
            }
            if (this.silent) {
                return;
            }
            Alert.danger(this.tasks,`GET ${url}: ${e.responseText}`);
        });
    }

    // usageHistory loads the last hour of aggregated guest CPU and disk usage
    // that the server keeps for the dashboard chart.
    usageHistory(data, func, fail) {
        if (typeof data == 'function') {
            fail = func;
            func = data;
            data = {};
        }
        let url = this.url('usage', 'history');

        $.GET(url, {range: data.range || '1h', format: 'schema'}, (resp, status) => {
            func({data, resp});
        }).fail((e) => {
            if (fail) {
                fail(e);
            }
            if (this.silent) {
                return;
            }
            Alert.danger(this.tasks,`GET ${url}: ${e.responseText}`);
        });
    }
}
