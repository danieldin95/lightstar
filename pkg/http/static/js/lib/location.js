
export class Location {
    // {
    //   data: '',
    //   func: function (e) {}
    // }
    static listen(on) {
        if (!this.on) {
            this.on = [];
        }
        this.on.push(on);
    }

    static href(value) {
        if (value) {
            window.location.href = value;
        }
        return window.location.href;
    }

    // set page name after # and not change query.
    static set(name) {
        name = name || "";
        let path = this.href();
        let uri = path.split('#', 2)[0];
        let query = this.query();

        this.href(uri + '#' + name + "?" + query);
        if (!this.on) {
            this.on = [];
        }
        for (let on of this.on) {
            if (on && on.func) {
                on.func({data: on.data, name});
            }
        }
    }

    static get (name) {
        name = name || "";
        let path = this.href();
        let rawPage = '';
        if (path.indexOf('#') >= 0) {
            rawPage = path.split('#', 2)[1];
        }
        let cur = rawPage.split('?')[0];
        return cur ? cur : name;
    }

    static url() {
        let path = this.href();
        return path.split('#')[0];
    }

    // get query by name if value is undefined.
    // set query by name if value is defined and string.
    static query(name, value) {
        let url = this.url();
        let page = this.get();

        if (name && value !== undefined) {
            this.href(url + "#" + page + "?" + name + "=" + value);
        }
        let path = this.href();
        page = "";
        if (path.indexOf('#') >= 0) {
            page = path.split('#', 2)[1];
        }
        let query = "";
        if (page.indexOf('?') >= 0) {
            query = page.split("?", 2)[1];
        }
        if (name && value === undefined) {
            let values = query.split('&');
            for (let ele of values) {
                if (ele.indexOf('=') < 0) {
                    continue
                }
                let [k, v] = ele.split('=', 2);
                if (k === name) {
                    return v;
                }
            }
            return undefined
        }
        return query;
    }

    // Query parameters as [name, value] pairs, keeping their order.
    static list() {
        const query = this.query() || "";
        return query.split('&').filter(Boolean).map((item) => {
            const index = item.indexOf('=');
            if (index < 0) {
                return [item, undefined];
            }
            return [item.slice(0, index), item.slice(index + 1)];
        });
    }

    // Keep exactly one occurrence of name; an empty value removes it and the
    // other parameters keep their order.
    static replace(name, value) {
        const params = this.list().filter(([key]) => key !== name);
        if (value) {
            params.push([name, encodeURIComponent(value)]);
        }
        const query = params
            .map(([key, item]) => item === undefined ? key : key + '=' + item)
            .join('&');
        this.href(this.url() + '#' + this.get() + (query ? '?' + query : ''));
    }

    // The node= parameter selects the API host. A zone without a default URL
    // must not invent an empty one, and the parameter is replaced instead of
    // appended so reloading a page cannot pile up duplicate entries.
    static node(defaultHost) {
        const current = this.query('node');
        if (current) {
            return current;
        }
        const fallback = defaultHost || "";
        const listed = this.list().some(([key]) => key === 'node');
        if (fallback || listed) {
            this.replace('node', fallback);
            return fallback || undefined;
        }
        return undefined;
    }
}
