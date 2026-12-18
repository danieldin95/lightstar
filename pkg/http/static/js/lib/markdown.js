// A small, safe Markdown renderer for the AI review report shown in the
// Diagnostics dialog. It supports the subset the report prompt asks for:
// headings, paragraphs, fenced code, block quotes, lists, tables, horizontal
// rules and inline code/emphasis/links. Raw HTML is always escaped; only
// http(s) and mailto links become anchors, while guest-local paths stay text.

function escapeHtml(value) {
    return String(value == null ? "" : value)
        .replace(/&/g, "&amp;")
        .replace(/</g, "&lt;")
        .replace(/>/g, "&gt;")
        .replace(/"/g, "&quot;")
        .replace(/'/g, "&#39;");
}

function safeHref(raw) {
    const url = String(raw == null ? "" : raw).trim();
    if (/^(https?:\/\/|mailto:)/i.test(url)) {
        return url;
    }
    return "";
}

function inlineMarkdown(text) {
    const store = [];
    const put = (html) => `\u0000${store.push(html) - 1}\u0000`;
    let value = String(text == null ? "" : text);

    // Code spans are protected before escaping and emphasis rules run.
    value = value.replace(/(`+)([^`]*?)\1/g, (_, ticks, code) =>
        put(`<code>${escapeHtml(String(code).replace(/^ | $/g, ""))}</code>`));

    // Links and images. Images are reduced to their alt text; links to a
    // guest-local path are shown as a span with the path in the tooltip.
    value = value.replace(/!?\[([^\]]*)\]\(([^)\s]+)(?:\s+"[^"]*")?\)/g, (whole, label, url) => {
        if (whole.startsWith("!")) {
            return put(escapeHtml(label));
        }
        const labelHtml = escapeHtml(label);
        const href = safeHref(url);
        if (href) {
            return put(`<a href="${escapeHtml(href)}" target="_blank" rel="noopener noreferrer">${labelHtml}</a>`);
        }
        return put(`<span class="md-link-local" title="${escapeHtml(url)}">${labelHtml}</span>`);
    });

    value = escapeHtml(value);
    value = value
        .replace(/\*\*([^*]+)\*\*/g, "<strong>$1</strong>")
        .replace(/__([^_]+)__/g, "<strong>$1</strong>")
        .replace(/~~([^~]+)~~/g, "<del>$1</del>")
        .replace(/(^|[^*])\*([^*\n]+)\*/g, "$1<em>$2</em>")
        .replace(/(^|[^_])_([^_\n]+)_/g, "$1<em>$2</em>");
    let previous;
    do {
        previous = value;
        value = value.replace(/\u0000(\d+)\u0000/g, (_, index) => store[Number(index)] || "");
    } while (value !== previous);
    return value;
}

const LIST_LINE = /^(\s*)([-*+]|\d+\.)\s+(.*)$/;
const HEADING_LINE = /^\s{0,3}(#{1,6})\s+(.*?)\s*#*\s*$/;
const FENCE_LINE = /^\s{0,3}(`{3,}|~{3,})\s*([A-Za-z0-9_+-]*)\s*$/;
const HR_LINE = /^\s{0,3}((\*[ \t]*){3,}|(-[ \t]*){3,}|(_[ \t]*){3,})$/;

function tableCells(line) {
    let text = String(line || "").trim();
    if (text.startsWith("|")) {
        text = text.slice(1);
    }
    if (text.endsWith("|")) {
        text = text.slice(0, -1);
    }
    return text.split("|").map((cell) => cell.trim());
}

function isTableSeparator(line) {
    if (!String(line || "").includes("|")) {
        return false;
    }
    const cells = tableCells(line);
    return cells.length > 0 && cells.every((cell) => /^:?-{3,}:?$/.test(cell));
}

function isTableStart(lines, index) {
    if (index + 1 >= lines.length || !lines[index].includes("|")) {
        return false;
    }
    return isTableSeparator(lines[index + 1]);
}

function startsBlock(lines, index) {
    const line = lines[index];
    return FENCE_LINE.test(line) || HEADING_LINE.test(line) || HR_LINE.test(line) ||
        /^\s{0,3}>\s?/.test(line) || LIST_LINE.test(line) || isTableStart(lines, index);
}

function parseList(lines, start) {
    const first = lines[start].match(LIST_LINE);
    const baseIndent = first[1].length;
    const ordered = /\d/.test(first[2]);
    const items = [];
    let index = start;
    while (index < lines.length) {
        const line = lines[index];
        if (!line.trim()) {
            break;
        }
        const match = line.match(LIST_LINE);
        if (!match) {
            const indent = line.match(/^\s*/)[0].length;
            if (items.length && indent > baseIndent) {
                items[items.length - 1].text += "\n" + line.trim();
                index += 1;
                continue;
            }
            break;
        }
        const indent = match[1].length;
        if (indent < baseIndent) {
            break;
        }
        if (indent > baseIndent) {
            if (!items.length) {
                break;
            }
            const nested = parseList(lines, index);
            items[items.length - 1].nested += nested.html;
            index = nested.next;
            continue;
        }
        items.push({text: match[3], nested: ""});
        index += 1;
    }
    const tag = ordered ? "ol" : "ul";
    const html = `<${tag}>${items.map((item) =>
        `<li>${inlineMarkdown(item.text)}${item.nested}</li>`).join("")}</${tag}>`;
    return {html, next: index};
}

function parseTable(lines, start) {
    const headers = tableCells(lines[start]);
    const aligns = tableCells(lines[start + 1]).map((cell) => {
        if (cell.startsWith(":") && cell.endsWith(":")) {
            return "center";
        }
        if (cell.endsWith(":")) {
            return "right";
        }
        if (cell.startsWith(":")) {
            return "left";
        }
        return "";
    });
    const cellStyle = (index) => {
        const align = aligns[index];
        return align ? ` style="text-align:${align}"` : "";
    };
    const head = headers.map((cell, index) =>
        `<th${cellStyle(index)}>${inlineMarkdown(cell)}</th>`).join("");
    let index = start + 2;
    const rows = [];
    while (index < lines.length && lines[index].trim() && lines[index].includes("|")) {
        const cells = tableCells(lines[index]);
        while (cells.length < headers.length) {
            cells.push("");
        }
        const cellsHtml = cells.slice(0, headers.length).map((cell, cellIndex) =>
            `<td${cellStyle(cellIndex)}>${inlineMarkdown(cell)}</td>`).join("");
        rows.push(`<tr>${cellsHtml}</tr>`);
        index += 1;
    }
    const body = rows.length ? `<tbody>${rows.join("")}</tbody>` : "";
    return {
        html: `<div class="table-responsive"><table class="table table-sm md-table">` +
            `<thead><tr>${head}</tr></thead>${body}</table></div>`,
        next: index,
    };
}

function renderBlocks(lines) {
    const html = [];
    let index = 0;
    while (index < lines.length) {
        const line = lines[index];
        if (!line.trim()) {
            index += 1;
            continue;
        }
        const fence = line.match(FENCE_LINE);
        if (fence) {
            const marker = fence[1];
            const body = [];
            index += 1;
            while (index < lines.length && !new RegExp(
                `^\\s{0,3}${marker[0]}{${marker.length},}\\s*$`).test(lines[index])) {
                body.push(lines[index]);
                index += 1;
            }
            if (index < lines.length) {
                index += 1;
            }
            const language = fence[2] && /^[\w+-]+$/.test(fence[2])
                ? ` class="language-${fence[2]}"` : "";
            html.push(`<pre class="md-code"><code${language}>${escapeHtml(body.join("\n"))}</code></pre>`);
            continue;
        }
        const heading = line.match(HEADING_LINE);
        if (heading) {
            const level = heading[1].length;
            html.push(`<h${level}>${inlineMarkdown(heading[2])}</h${level}>`);
            index += 1;
            continue;
        }
        if (HR_LINE.test(line)) {
            html.push("<hr class=\"md-hr\">");
            index += 1;
            continue;
        }
        if (/^\s{0,3}>\s?/.test(line)) {
            const quote = [];
            while (index < lines.length && /^\s{0,3}>\s?/.test(lines[index])) {
                quote.push(lines[index].replace(/^\s{0,3}>\s?/, ""));
                index += 1;
            }
            html.push(`<blockquote>${renderBlocks(quote)}</blockquote>`);
            continue;
        }
        if (isTableStart(lines, index)) {
            const table = parseTable(lines, index);
            html.push(table.html);
            index = table.next;
            continue;
        }
        if (LIST_LINE.test(line)) {
            const list = parseList(lines, index);
            html.push(list.html);
            index = list.next;
            continue;
        }
        const paragraph = [];
        while (index < lines.length && lines[index].trim() &&
               (paragraph.length === 0 || !startsBlock(lines, index))) {
            paragraph.push(lines[index].trim());
            index += 1;
        }
        if (paragraph.length) {
            html.push(`<p>${inlineMarkdown(paragraph.join(" "))}</p>`);
        }
    }
    return html.join("\n");
}

export function markdownToHtml(text) {
    const source = String(text == null ? "" : text).replace(/\r\n?/g, "\n");
    return renderBlocks(source.split("\n"));
}
