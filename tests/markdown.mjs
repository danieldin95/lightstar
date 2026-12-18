// Diagnostics AI report Markdown rendering.
// It is a pure string function, so it runs without a browser or a server.
import assert from "node:assert/strict";

import {markdownToHtml} from "../pkg/http/static/js/lib/markdown.js";

let checks = 0;
const ok = (name, condition, detail) => {
    checks += 1;
    if (condition) {
        console.log(`PASS ${name}`);
        return;
    }
    assert.fail(`${name}${detail ? ": " + detail : ""}`);
};

const report = `结论：**AGREE**。runner 记录 \`rc=2\`，主 OVS 测试和 DPDK 测试各报告 2 项意外失败，持久化测试日志、最终 \`make\` 错误及 runner 结果相互印证。

报告已写入 [.star/ai-report.md](/root/repo/.star/ai-report.md)。验证过程未修改其他文件、未重跑测试或执行项目脚本。`;
const html = markdownToHtml(report);
ok("report bold and inline code become markup",
    html.includes("<strong>AGREE</strong>") &&
    html.includes("<code>rc=2</code>") && html.includes("<code>make</code>"), html);
ok("report paragraphs are separated",
    html.includes("<p>结论：") && html.includes("<p>报告已写入"), html);
ok("guest-local report links stay non-clickable text with a tooltip",
    html.includes('<span class="md-link-local" title="/root/repo/.star/ai-report.md">' +
        '.star/ai-report.md</span>') && !html.includes("<a "), html);

ok("headings, lists, quotes and code fences render",
    (() => {
        const out = markdownToHtml("## 证据\n\n- one\n- two\n\n> quote\n\n```sh\necho <x>\n```");
        return out.includes("<h2>证据</h2>") && out.includes("<ul><li>one</li><li>two</li></ul>") &&
            out.includes("<blockquote><p>quote</p></blockquote>") &&
            out.includes('<pre class="md-code"><code class="language-sh">echo &lt;x&gt;</code></pre>');
    })());

ok("tables render escaped cells",
    (() => {
        const out = markdownToHtml("| name | value |\n| --- | ---: |\n| a | **1** |");
        return out.includes("<table") && out.includes("<th>name</th>") &&
            out.includes('style="text-align:right"') && out.includes("<strong>1</strong>");
    })());

ok("markup and unsafe links cannot become active content",
    (() => {
        const out = markdownToHtml('<img src=x onerror="window.injected=true"> [x](javascript:alert(1))');
        return !/(^|[^&])<img/.test(out) && out.includes("&lt;img") &&
            !out.includes('href="javascript:') && out.includes('<span class="md-link-local"');
    })());

ok("http links open safely in a new tab",
    markdownToHtml("[docs](https://example.com/a?b=1&c=2)").includes(
        '<a href="https://example.com/a?b=1&amp;c=2" target="_blank" rel="noopener noreferrer">docs</a>'));

console.log(`ALL MARKDOWN CHECKS PASSED (${checks})`);
