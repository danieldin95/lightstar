// Dashboard terminal transcript rendering.
//
// Serial console logs carry terminal control sequences; the renderer replays
// them so colours show up and progress spinners collapse into their last line.
// It is a pure string function, so it runs without a browser or a server.
//
// Node.js 20+; no browser or server needed.
import assert from "node:assert/strict";

import {ansiToHtml} from "../pkg/http/static/js/lib/ansilog.js";

let checks = 0;
const ok = (name, condition, detail) => {
    checks += 1;
    if (condition) {
        console.log(`PASS ${name}`);
        return;
    }
    assert.fail(`${name}${detail ? ": " + detail : ""}`);
};

const stripTags = (html) => html.replace(/<[^>]*>/g, "");

// --- plain text and escaping ----------------------------------------------
ok("plain text is returned escaped with line breaks intact",
    ansiToHtml('line one\nline <two> & "three"') ===
    'line one\nline &lt;two&gt; &amp; &quot;three&quot;');
const injected = ansiToHtml('login: <img src=x onerror="window.injected=true">\n');
ok("markup in a transcript cannot become an element",
    !/(^|[^&])<img/.test(injected) && injected.includes('&lt;img') &&
    injected.includes('&quot;window.injected=true&quot;'), injected);
ok("empty input renders nothing", ansiToHtml("") === "" && ansiToHtml(null) === "");

// --- SGR colours -----------------------------------------------------------
ok("basic red text becomes a coloured span",
    ansiToHtml("\u001b[0;31mred\u001b[0m") ===
    '<span style="color:#cd3131">red</span>',
    ansiToHtml("\u001b[0;31mred\u001b[0m"));
ok("bold and bright colours combine",
    ansiToHtml("\u001b[0;1;31m*\u001b[0m") ===
    '<span style="color:#cd3131;font-weight:700">*</span>',
    ansiToHtml("\u001b[0;1;31m*\u001b[0m"));
ok("background and inverse swap foreground and background",
    ansiToHtml("\u001b[41mX\u001b[0m") ===
    '<span style="background-color:#cd3131">X</span>' &&
    ansiToHtml("\u001b[7mX\u001b[0m") ===
    '<span style="color:#0d0d0d;background-color:#e3e3e3">X</span>');
ok("256-colour and truecolour palette values resolve",
    ansiToHtml("\u001b[38;5;196mX\u001b[0m") ===
    '<span style="color:#ff0000">X</span>' &&
    ansiToHtml("\u001b[38;2;18;52;86mX\u001b[0m") ===
    '<span style="color:#123456">X</span>');
ok("attributes reset independently",
    ansiToHtml("\u001b[1;4;32mA\u001b[22mB\u001b[39mC\u001b[0m") ===
    '<span style="color:#0dbc79;font-weight:700;text-decoration:underline">A</span>' +
    '<span style="color:#0dbc79;text-decoration:underline">B</span>' +
    '<span style="text-decoration:underline">C</span>');
ok("a reset returns to unstyled text",
    ansiToHtml("\u001b[31mred\u001b[0m plain") ===
    '<span style="color:#cd3131">red</span> plain');

// --- control sequences -----------------------------------------------------
const frames = [25, 26, 27].map((seconds) =>
    "\u001bM\u001b[K[ \u001b[0;31m*\u001b[0;1;31m*\u001b[0;31m*  \u001b[0m] " +
    `A start job is running for LSB: Bring up/down networking (${seconds}s / no limit)\n`).join("");
const spinner = ansiToHtml(frames);
ok("systemd spinner frames collapse into the newest line",
    stripTags(spinner) ===
    "[ ***  ] A start job is running for LSB: Bring up/down networking (27s / no limit)\n" &&
    !spinner.includes("(25s") && !spinner.includes("(26s"), spinner);
ok("the collapsed spinner keeps its colours",
    spinner.includes('<span style="color:#cd3131">*</span>') &&
    spinner.includes('<span style="color:#cd3131;font-weight:700">*</span>'), spinner);
ok("carriage returns overwrite the current line",
    ansiToHtml("apt: 10%\rapt: 50%\rapt: 100%\n") === "apt: 100%\n");
ok("erase-line clears the remainder of the line",
    ansiToHtml("abcdef\r\u001b[Kxy") === "xy");
ok("erase-whole-line clears the line",
    ansiToHtml("abcdef\r\u001b[2Kxy") === "xy");
ok("backspace moves one column left",
    ansiToHtml("ab\b\bX") === "Xb");
ok("tabs advance to the next eight-column stop",
    ansiToHtml("a\tb") === "a       b");
ok("an escape sequence before the first line does not add a blank line", 
    ansiToHtml("\u001bM\u001b[Kfirst\n") === "first\n");
ok("cursor-up lines rewrite earlier output",
    ansiToHtml("old\n\u001b[1A\u001b[2Knew\n") === "new\n");
ok("OSC titles and charset switches are dropped",
    ansiToHtml("\u001b]0;window title\u0007visible\u001b(Bok") === "visibleok");
ok("other control characters are not shown",
    ansiToHtml("a\u0007b\u0000c") === "abc");
ok("colour survives a line break and clears on reset",
    stripTags(ansiToHtml("\u001b[32mline1\nline2\u001b[0m\nplain")) === "line1\nline2\nplain" &&
    ansiToHtml("\u001b[32mline1\nline2\u001b[0m") ===
    '<span style="color:#0dbc79">line1</span>\n<span style="color:#0dbc79">line2</span>');
ok("private modes and unknown sequences are ignored",
    ansiToHtml("\u001b[?25lshow\u001b[?25h") === "show");

console.log(`\nANSI log rendering: ${checks} checks passed`);
