// Dashboard timestamp formatting.
//
// Every rendered time must be converted to the browser's zone and carry the
// offset: the API returns RFC3339 in the server's zone (usually UTC), and an
// unlabeled value is read as local time. The helpers run in child processes
// with explicit TZ values so the conversion is proven for more than one zone.
//
// Node.js 20+; no browser or server needed.
import {execFileSync} from "node:child_process";

const moduleURL = new URL("../pkg/http/static/js/lib/time.js", import.meta.url).href;

function probe(tz) {
    const code = `
        const m = await import(${JSON.stringify(moduleURL)});
        console.log(JSON.stringify({
            utc: m.formatTime("2026-12-10T07:05:51Z"),
            built: m.formatTime("2026-12-10T14:52:45+0800"),
            epochSeconds: m.formatClock(1796870619),
            short: m.formatShortTime("2026-12-10T07:05:51Z"),
            epochMillis: m.formatTime(Date.UTC(2026, 11, 10, 7, 5, 51)),
            empty: m.formatTime(""),
            raw: m.formatTime("not-a-time"),
        }));`;
    const out = execFileSync(process.execPath, ["--input-type=module", "-e", code], {
        env: {...process.env, TZ: tz},
    });
    return JSON.parse(out.toString());
}

let checks = 0;
let failures = 0;
const ok = (name, condition, detail) => {
    checks += 1;
    if (condition) {
        console.log(`PASS ${name}`);
        return;
    }
    failures += 1;
    console.log(`FAIL ${name}${detail ? ": " + detail : ""}`);
};

const shanghai = probe("Asia/Shanghai");
ok("UTC instants render in +08:00", shanghai.utc === "2026-12-10 15:05:51 +08:00", shanghai.utc);
ok("epoch seconds render with the offset", shanghai.epochSeconds === "10:43:39 +08:00",
    shanghai.epochSeconds);
ok("RFC3339 with +0800 parses", shanghai.built === "2026-12-10 14:52:45 +08:00", shanghai.built);
ok("the short form keeps date and offset", shanghai.short === "12-10 15:05 +08:00", shanghai.short);
ok("epoch milliseconds are not read as seconds",
    shanghai.epochMillis === "2026-12-10 15:05:51 +08:00", shanghai.epochMillis);
ok("empty values stay empty", shanghai.empty === "", shanghai.empty);
ok("unparsable values stay raw", shanghai.raw === "not-a-time", shanghai.raw);

const newYork = probe("America/New_York");
ok("the same instant follows the browser zone",
    newYork.utc === "2026-12-10 02:05:51 -05:00", newYork.utc);
ok("the offset follows the date (winter time)",
    newYork.epochSeconds === "21:43:39 -05:00", newYork.epochSeconds);

for (const [name, result] of [["+08:00", shanghai], ["-05:00", newYork]]) {
    for (const key of ["utc", "epochSeconds", "short", "epochMillis"]) {
        ok(`${name} ${key} carries the offset`, /[+-]\d\d:\d\d$/.test(result[key]), result[key]);
    }
}

console.log(`\n${checks - failures}/${checks} checks passed`);
process.exit(failures === 0 ? 0 : 1);
