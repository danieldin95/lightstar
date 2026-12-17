export class Utils {
    static os() {
        let OSName = "Unknown";
        if (window.navigator.userAgent.indexOf("Windows NT 10.0")!== -1) OSName="Windows 10";
        if (window.navigator.userAgent.indexOf("Windows NT 6.2") !== -1) OSName="Windows 8";
        if (window.navigator.userAgent.indexOf("Windows NT 6.1") !== -1) OSName="Windows 7";
        if (window.navigator.userAgent.indexOf("Windows NT 6.0") !== -1) OSName="Windows Vista";
        if (window.navigator.userAgent.indexOf("Windows NT 5.1") !== -1) OSName="Windows XP";
        if (window.navigator.userAgent.indexOf("Windows NT 5.0") !== -1) OSName="Windows 2000";
        if (window.navigator.userAgent.indexOf("Mac")            !== -1) OSName="Mac/iOS";
        if (window.navigator.userAgent.indexOf("X11")            !== -1) OSName="UNIX";
        if (window.navigator.userAgent.indexOf("Linux")          !== -1) OSName="Linux";
        return OSName.toLocaleLowerCase();
    }

    static firefox() {
        return navigator.userAgent.match(/firefox/i);
    }

    static chrome() {
        return navigator.userAgent.match(/chrome/i);
    }

    // num: int
    static i2n (data, n) {
        return (Array(n).join(0) + data).slice(-n);
    }

    // num: string
    static a2n(data, n) {
        let num = "" + data;
        if (num.length > n) {
            return num;
        }
        let ret = "";
        for (let i = 0; i < n - num.length; i++) {
            ret += "0";
        }
        return ret + num;
    }

    static toJSON (data) {
        let ret = {};
        data.forEach(function (element, index) {
            let key = element['name'];
            let value = element['value'];
            if (key && value) {
                ret[key] = value;
            }
        });
        return ret;
    }

    static toKiB(size, unit) {
        if (unit === 'MiB') return size * 1024;
        if (unit === 'GiB') return size * 1024 * 1024;
    }

    static graphic(instance, type, name) {
        if (!instance.graphics) {
            return ""
        }
        for (let g of instance.graphics) {
            if (g.type === type) {
                return g[name];
            }
        }
        return ''
    }

    // Template sizing is stored canonically (memory in MiB, minimum disk as a
    // free-form string such as "10GiB"). The Dashboard edits and shows both in
    // GB so users do not have to deal with MiB/GiB conversions.
    static memInG(mib) {
        const value = Number(mib);
        if (!Number.isFinite(value) || value <= 0) {
            return "0G";
        }
        return `${+(value / 1024).toFixed(2)}G`;
    }

    static diskInG(size) {
        const text = String(size === undefined || size === null ? "" : size).trim();
        if (!text) {
            return "";
        }
        // Accepts "10", "10G", "10GB", "10GiB", "10240MiB", "1TiB".
        const match = /^([0-9]+(?:\.[0-9]+)?)\s*([KMGT]?)(?:i?B)?$/i.exec(text);
        if (!match) {
            return text;
        }
        const factors = {K: 1 / 1024 / 1024, M: 1 / 1024, G: 1, T: 1024};
        const number = parseFloat(match[1]);
        const unit = (match[2] || "G").toUpperCase();
        return `${+(number * factors[unit]).toFixed(2)}G`;
    }

    static basename(str) {
        let idx = str.lastIndexOf('/');
        idx = idx > -1 ? idx : str.lastIndexOf('\\');
        if (idx < 0) {
            return str;
        }
        return str.substring(idx + 1);
    }

    static repositoryURL(value) {
        return Utils.repositoryInput(value).url;
    }

    // copyText writes text to the clipboard and falls back to a hidden textarea
    // for plain-http origins where navigator.clipboard is unavailable.
    static copyText(value) {
        const text = String(value == null ? "" : value);
        if (text === "") {
            return Promise.reject(new Error("empty value"));
        }
        const fallback = () => new Promise((resolve, reject) => {
            const area = document.createElement("textarea");
            area.value = text;
            area.setAttribute("readonly", "");
            area.style.position = "fixed";
            area.style.top = "-1000px";
            area.style.opacity = "0";
            document.body.appendChild(area);
            area.select();
            let copied = false;
            try {
                copied = document.execCommand("copy");
            } catch (e) {
                copied = false;
            }
            area.remove();
            if (copied) {
                resolve();
            } else {
                reject(new Error("copy failed"));
            }
        });
        if (navigator.clipboard && typeof navigator.clipboard.writeText === "function") {
            return navigator.clipboard.writeText(text).catch(fallback);
        }
        return fallback();
    }

    // Gerrit's "Checkout" command supplies both fields. FETCH_HEAD is a local
    // alias, so only keep the remote patch set ref and never run the command.
    static repositoryInput(value) {
        const text = String(value ?? "").trim();
        const fetch = /^(?:\$\s*)?git\s+fetch\s+([\s\S]+)$/.exec(text);
        if (fetch) {
            const args = fetch[1].replace(/\s*&&\s*git\s+checkout\s+(?:--detach\s+)?FETCH_HEAD$/, "").split(/\s+/);
            const [url, ref] = args.map(arg => arg.replace(/^(["'])(.*)\1$/, "$2"));
            if (args.length === 2 && url && !url.startsWith("-") && /^refs\/changes\/\d{2}\/\d+\/\d+$/.test(ref)) {
                return {url, ref};
            }
            return {url: "", ref: ""};
        }
        const command = /^(?:\$\s*)?git\s+clone(?:\s+([\s\S]*))?$/i.exec(text);
        if (!command) {
            return {url: text.replace(/^["']|["']$/g, "").trim(), ref: ""};
        }
        const tokens = (command[1] || "").match(/(?:[^\s"']+|"[^"]*"|'[^']*')+/g) || [];
        const takesValue = new Set([
            "-b", "--branch", "--depth", "--origin", "-o", "--config", "-c",
            "--reference", "--reference-if-able", "--separate-git-dir",
            "--shallow-since", "--shallow-exclude", "--jobs", "-j", "--filter",
            "--template", "-u", "--upload-pack", "--server-option",
        ]);
        for (let i = 0; i < tokens.length; i++) {
            const token = tokens[i];
            if (token === "--") {
                continue;
            }
            if (token.startsWith("-")) {
                if (!token.includes("=") && takesValue.has(token)) {
                    i += 1;
                }
                continue;
            }
            return {url: token.replace(/^["']|["']$/g, "").trim(), ref: ""};
        }
        return {url: "", ref: ""};
    }
}
