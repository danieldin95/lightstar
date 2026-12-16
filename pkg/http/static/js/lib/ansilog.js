// Terminal transcript rendering for the Dashboard log viewers.
//
// Serial console logs (boot, cloud-init, bootstrap) are captured straight from
// the guest terminal, so they carry the control sequences the guest emitted:
// systemd progress spinners use "move up one line" plus "erase line", apt and
// dpkg use carriage returns and tools colour their output with SGR codes. Shown
// as raw text the sequences turn into garbage, so this module replays the
// stream into a small line buffer and returns HTML with the SGR colours turned
// into inline styles. Text is always escaped before it becomes markup.

const FG_COLORS = [
    "#000000", "#cd3131", "#0dbc79", "#e5e510",
    "#2472c8", "#bc3fbc", "#11a8cd", "#e5e5e5",
    "#666666", "#f14c4c", "#23d18b", "#f5f543",
    "#3b8eea", "#d670d6", "#29b8db", "#ffffff",
];
const CUBE = [0, 95, 135, 175, 215, 255];
const DEFAULT_FG = "#e3e3e3";
const DEFAULT_BG = "#0d0d0d";

function hex(value) {
    let n = Math.max(0, Math.min(255, Math.round(value)));
    return "#" + (n < 16 ? "0" : "") + n.toString(16);
}

function rgb(r, g, b) {
    return hex(r) + hex(g).slice(1) + hex(b).slice(1);
}

const xterm256 = new Array(256);
for (let i = 0; i < 256; i++) {
    if (i < 16) {
        xterm256[i] = FG_COLORS[i];
    } else if (i < 232) {
        const n = i - 16;
        xterm256[i] = rgb(CUBE[Math.floor(n / 36)], CUBE[Math.floor((n % 36) / 6)], CUBE[n % 6]);
    } else {
        xterm256[i] = rgb(8 + (i - 232) * 10, 8 + (i - 232) * 10, 8 + (i - 232) * 10);
    }
}

function escapeHtml(text) {
    return text.replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;")
        .replace(/"/g, "&quot;").replace(/'/g, "&#39;");
}

function defaultStyle() {
    return {
        bold: false, dim: false, italic: false, underline: false,
        strike: false, inverse: false, fg: "", bg: "",
    };
}

// The style key is the empty string for the default style; any other key maps
// to the CSS of its runs, cached because logs repeat the same few combinations.
function styleKey(style) {
    if (!style.bold && !style.dim && !style.italic && !style.underline &&
        !style.strike && !style.inverse && !style.fg && !style.bg) {
        return "";
    }
    return (style.bold ? "1" : "") + (style.dim ? "2" : "") +
        (style.italic ? "3" : "") + (style.underline ? "4" : "") +
        (style.strike ? "9" : "") + (style.inverse ? "7" : "") +
        "|" + style.fg + "|" + style.bg;
}

const cssByKey = new Map();
function cssForKey(key) {
    let css = cssByKey.get(key);
    if (css !== undefined) {
        return css;
    }
    const [flags, rawFg, rawBg] = key.split("|");
    let fg = rawFg || "";
    let bg = rawBg || "";
    if (flags.includes("7")) {
        const inverseFg = bg || DEFAULT_BG;
        const inverseBg = fg || DEFAULT_FG;
        fg = inverseFg;
        bg = inverseBg;
    }
    const parts = [];
    if (fg) {
        parts.push("color:" + fg);
    }
    if (bg) {
        parts.push("background-color:" + bg);
    }
    if (flags.includes("1")) {
        parts.push("font-weight:700");
    }
    if (flags.includes("2")) {
        parts.push("opacity:.65");
    }
    if (flags.includes("3")) {
        parts.push("font-style:italic");
    }
    if (flags.includes("4") || flags.includes("9")) {
        const decorations = [];
        if (flags.includes("4")) {
            decorations.push("underline");
        }
        if (flags.includes("9")) {
            decorations.push("line-through");
        }
        parts.push("text-decoration:" + decorations.join(" "));
    }
    css = parts.join(";");
    cssByKey.set(key, css);
    return css;
}

// ansiToHtml replays one terminal transcript and returns HTML for a <pre>.
export function ansiToHtml(text) {
    const src = String(text == null ? "" : text);
    const lines = [{runs: [], len: 0}];
    let row = 0;
    let col = 0;
    const style = defaultStyle();
    let key = "";
    let savedCursor = null;

    const lineAt = (index) => {
        while (lines.length <= index) {
            lines.push({runs: [], len: 0});
        }
        return lines[index];
    };
    const currentLine = () => lineAt(row);
    const appendRun = (target, value, runKey) => {
        if (!value) {
            return;
        }
        const runs = target.runs;
        const last = runs[runs.length - 1];
        if (last && last.s === runKey) {
            last.t += value;
        } else {
            runs.push({t: value, s: runKey});
        }
        target.len += value.length;
    };
    const putChar = (ch) => {
        const target = currentLine();
        if (col >= target.len) {
            if (col > target.len) {
                appendRun(target, " ".repeat(col - target.len), "");
            }
            appendRun(target, ch, key);
            col += 1;
            return;
        }
        // Overwrite the cell at col; the line stays contiguous so runs still
        // cover every column below len.
        const out = [];
        const push = (value, runKey) => {
            if (!value) {
                return;
            }
            const last = out[out.length - 1];
            if (last && last.s === runKey) {
                last.t += value;
            } else {
                out.push({t: value, s: runKey});
            }
        };
        let pos = 0;
        let placed = false;
        for (const run of target.runs) {
            const end = pos + run.t.length;
            if (end <= col) {
                push(run.t, run.s);
                pos = end;
                continue;
            }
            if (pos > col) {
                if (!placed) {
                    push(ch, key);
                    placed = true;
                }
                push(run.t, run.s);
                pos = end;
                continue;
            }
            const offset = col - pos;
            if (offset > 0) {
                push(run.t.slice(0, offset), run.s);
            }
            push(ch, key);
            placed = true;
            if (offset + 1 < run.t.length) {
                push(run.t.slice(offset + 1), run.s);
            }
            pos = end;
        }
        if (!placed) {
            push(ch, key);
        }
        target.runs = out;
        col += 1;
    };
    const putText = (value) => {
        const target = currentLine();
        if (col >= target.len) {
            if (col > target.len) {
                appendRun(target, " ".repeat(col - target.len), "");
            }
            appendRun(target, value, key);
            col += value.length;
            return;
        }
        for (let i = 0; i < value.length; i++) {
            putChar(value[i]);
        }
    };
    const truncateLine = (target, from) => {
        if (from >= target.len) {
            return;
        }
        const out = [];
        let pos = 0;
        for (const run of target.runs) {
            if (pos >= from) {
                break;
            }
            const end = pos + run.t.length;
            if (end <= from) {
                out.push(run);
                pos = end;
                continue;
            }
            out.push({t: run.t.slice(0, from - pos), s: run.s});
            break;
        }
        target.runs = out;
        target.len = Math.min(target.len, from);
    };
    const eraseLine = (mode) => {
        const target = currentLine();
        if (mode === 2) {
            target.runs = [];
            target.len = 0;
            return;
        }
        if (mode === 1) {
            const keepFrom = Math.min(col + 1, target.len);
            const out = [{t: " ".repeat(keepFrom), s: ""}];
            let pos = 0;
            for (const run of target.runs) {
                const end = pos + run.t.length;
                if (end <= keepFrom) {
                    pos = end;
                    continue;
                }
                if (pos < keepFrom) {
                    out.push({t: run.t.slice(keepFrom - pos), s: run.s});
                } else {
                    out.push(run);
                }
                pos = end;
            }
            target.runs = keepFrom > 0 ? out : out.slice(1);
            target.len = Math.max(target.len, keepFrom);
            return;
        }
        truncateLine(target, col);
    };
    const moveTo = (nextRow, nextCol) => {
        row = Math.max(0, nextRow);
        col = Math.max(0, nextCol);
        lineAt(row);
    };
    const parseParams = (params) => {
        if (!params) {
            return [0];
        }
        return params.split(";").map((part) => {
            const value = parseInt(part, 10);
            return Number.isFinite(value) ? value : 0;
        });
    };
    const applySgr = (params) => {
        for (let i = 0; i < params.length; i++) {
            const p = params[i];
            switch (p) {
                case 0:
                    Object.assign(style, defaultStyle());
                    break;
                case 1:
                    style.bold = true;
                    break;
                case 2:
                    style.dim = true;
                    break;
                case 3:
                    style.italic = true;
                    break;
                case 4:
                    style.underline = true;
                    break;
                case 7:
                    style.inverse = true;
                    break;
                case 9:
                    style.strike = true;
                    break;
                case 22:
                    style.bold = false;
                    style.dim = false;
                    break;
                case 23:
                    style.italic = false;
                    break;
                case 24:
                    style.underline = false;
                    break;
                case 27:
                    style.inverse = false;
                    break;
                case 29:
                    style.strike = false;
                    break;
                case 38:
                case 48: {
                    const target = p === 38 ? "fg" : "bg";
                    if (params[i + 1] === 5) {
                        const index = params[i + 2];
                        if (index >= 0 && index < 256) {
                            style[target] = xterm256[index];
                        }
                        i += 2;
                    } else if (params[i + 1] === 2) {
                        style[target] = rgb(params[i + 2], params[i + 3], params[i + 4]);
                        i += 4;
                    }
                    break;
                }
                case 39:
                    style.fg = "";
                    break;
                case 49:
                    style.bg = "";
                    break;
                default:
                    if (p >= 30 && p <= 37) {
                        style.fg = FG_COLORS[p - 30];
                    } else if (p >= 90 && p <= 97) {
                        style.fg = FG_COLORS[p - 90 + 8];
                    } else if (p >= 40 && p <= 47) {
                        style.bg = FG_COLORS[p - 40];
                    } else if (p >= 100 && p <= 107) {
                        style.bg = FG_COLORS[p - 100 + 8];
                    }
                    break;
            }
        }
        key = styleKey(style);
    };

    let i = 0;
    while (i < src.length) {
        const ch = src.charCodeAt(i);
        if (ch === 0x1b) {
            i = handleEscape(src, i);
            continue;
        }
        if (ch === 0x9b) {
            // 8-bit CSI: treat like ESC [ <rest>.
            i = handleCsi(src, i + 1);
            continue;
        }
        if (ch === 0x0a) {
            row += 1;
            col = 0;
            lineAt(row);
            i += 1;
            continue;
        }
        if (ch === 0x0d) {
            col = 0;
            i += 1;
            continue;
        }
        if (ch === 0x09) {
            const next = (Math.floor(col / 8) + 1) * 8;
            while (col < next) {
                putChar(" ");
            }
            i += 1;
            continue;
        }
        if (ch === 0x08) {
            col = Math.max(0, col - 1);
            i += 1;
            continue;
        }
        if (ch < 0x20 || ch === 0x7f) {
            // Other control characters (BEL, NUL, ...) are not shown.
            i += 1;
            continue;
        }
        let j = i + 1;
        while (j < src.length) {
            const c = src.charCodeAt(j);
            if (c === 0x1b || c === 0x9b || c < 0x20 || c === 0x7f) {
                break;
            }
            j += 1;
        }
        putText(src.slice(i, j));
        i = j;
    }

    function handleCsi(text, start) {
        // Parameter bytes 0x30-0x3f, intermediate bytes 0x20-0x2f, final 0x40-0x7e.
        let j = start;
        while (j < text.length) {
            const c = text.charCodeAt(j);
            if (c >= 0x30 && c <= 0x3f) {
                j += 1;
            } else {
                break;
            }
        }
        const params = text.slice(start, j);
        while (j < text.length) {
            const c = text.charCodeAt(j);
            if (c >= 0x20 && c <= 0x2f) {
                j += 1;
            } else {
                break;
            }
        }
        if (j >= text.length) {
            return text.length;
        }
        const final = text[j];
        const end = j + 1;
        if (params.startsWith("?") || params.startsWith(">") || params.startsWith("<") ||
            params.startsWith("=")) {
            // Private modes (cursor visibility, alternate screen, ...) do not
            // change the transcript.
            return end;
        }
        const values = parseParams(params);
        const arg = (index, fallback) => {
            const value = values[index];
            return value === undefined || value === 0 ? fallback : value;
        };
        switch (final) {
            case "m":
                applySgr(values);
                break;
            case "K":
                eraseLine(values[0] || 0);
                break;
            case "J": {
                const mode = values[0] || 0;
                if (mode === 2 || mode === 3) {
                    lines.length = 0;
                    lines.push({runs: [], len: 0});
                    moveTo(0, 0);
                } else if (mode === 0) {
                    eraseLine(0);
                    lines.length = row + 1;
                } else {
                    eraseLine(1);
                }
                break;
            }
            case "A":
                moveTo(row - arg(0, 1), col);
                break;
            case "B":
                moveTo(row + arg(0, 1), col);
                break;
            case "C":
                moveTo(row, col + arg(0, 1));
                break;
            case "D":
                moveTo(row, col - arg(0, 1));
                break;
            case "E":
                moveTo(row + arg(0, 1), 0);
                break;
            case "F":
                moveTo(row - arg(0, 1), 0);
                break;
            case "G":
                moveTo(row, arg(0, 1) - 1);
                break;
            case "d":
                moveTo(arg(0, 1) - 1, col);
                break;
            case "H":
            case "f":
                moveTo(arg(0, 1) - 1, arg(1, 1) - 1);
                break;
            case "s":
                savedCursor = {row, col, key, style: {...style}};
                break;
            case "u":
                if (savedCursor) {
                    Object.assign(style, savedCursor.style);
                    key = savedCursor.key;
                    moveTo(savedCursor.row, savedCursor.col);
                }
                break;
            default:
                break;
        }
        return end;
    }

    function handleEscape(text, start) {
        if (start + 1 >= text.length) {
            return text.length;
        }
        const next = text[start + 1];
        if (next === "[") {
            return handleCsi(text, start + 2);
        }
        if (next === "]") {
            // OSC: terminated by BEL or ST (ESC \).
            let j = start + 2;
            while (j < text.length) {
                const c = text.charCodeAt(j);
                if (c === 0x07) {
                    return j + 1;
                }
                if (c === 0x1b && text[j + 1] === "\\") {
                    return j + 2;
                }
                j += 1;
            }
            return text.length;
        }
        if (next === "P" || next === "X" || next === "^" || next === "_") {
            // DCS/SOS/PM/APC string: runs to ST.
            let j = start + 2;
            while (j < text.length) {
                if (text.charCodeAt(j) === 0x1b && text[j + 1] === "\\") {
                    return j + 2;
                }
                if (text.charCodeAt(j) === 0x07) {
                    return j + 1;
                }
                j += 1;
            }
            return text.length;
        }
        switch (next) {
            case "M":
                // Reverse index: up one line, scrolling when already on top.
                if (row > 0) {
                    row -= 1;
                } else {
                    lines.unshift({runs: [], len: 0});
                }
                break;
            case "D":
                moveTo(row + 1, col);
                break;
            case "E":
                moveTo(row + 1, 0);
                break;
            case "7":
                savedCursor = {row, col, key, style: {...style}};
                break;
            case "8":
                if (savedCursor) {
                    Object.assign(style, savedCursor.style);
                    key = savedCursor.key;
                    moveTo(savedCursor.row, savedCursor.col);
                }
                break;
            case "c":
                Object.assign(style, defaultStyle());
                key = "";
                break;
            case "(":
            case ")":
            case "*":
            case "+":
            case "#":
            case "%":
                // Character set selection carries one extra byte.
                return Math.min(start + 3, text.length);
            default:
                break;
        }
        return start + 2;
    }

    let html = "";
    for (let r = 0; r < lines.length; r++) {
        if (r > 0) {
            html += "\n";
        }
        for (const run of lines[r].runs) {
            if (!run.s) {
                html += escapeHtml(run.t);
                continue;
            }
            const css = cssForKey(run.s);
            if (!css) {
                html += escapeHtml(run.t);
                continue;
            }
            html += `<span style="${css}">${escapeHtml(run.t)}</span>`;
        }
    }
    return html;
}
