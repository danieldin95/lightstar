// Time formatting shared by the Dashboard. Every rendered timestamp is shown
// in the browser's time zone and carries the offset, because the API returns
// RFC3339 in the server's zone (usually UTC) and an unlabeled value is read as
// local time. The raw value stays available to callers for title attributes.

const pad = (n) => String(n).padStart(2, "0");

// zoneOffset is the browser's offset from UTC at the given instant, "+08:00".
export function zoneOffset(date = new Date()) {
    const minutes = -date.getTimezoneOffset();
    const sign = minutes >= 0 ? "+" : "-";
    const abs = Math.abs(minutes);
    return `${sign}${pad(Math.floor(abs / 60))}:${pad(abs % 60)}`;
}

// toDate accepts a Date, epoch seconds or milliseconds, and RFC3339 text
// (including "+0800" without the colon). Unparsable values yield null so the
// formatters can fall back to the raw text.
export function toDate(value) {
    if (value instanceof Date) {
        return Number.isNaN(value.getTime()) ? null : value;
    }
    if (value === null || value === undefined || value === "") {
        return null;
    }
    let date;
    if (typeof value === "number") {
        date = new Date(value < 1e12 ? value * 1000 : value);
    } else {
        date = new Date(String(value).trim().replace(/([+-]\d{2})(\d{2})$/, "$1:$2"));
    }
    return Number.isNaN(date.getTime()) ? null : date;
}

// formatTime renders "YYYY-MM-DD HH:mm:ss +08:00" in the browser's zone.
export function formatTime(value) {
    const date = toDate(value);
    if (!date) {
        return value === null || value === undefined ? "" : String(value);
    }
    return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())} ` +
        `${pad(date.getHours())}:${pad(date.getMinutes())}:${pad(date.getSeconds())} ` +
        zoneOffset(date);
}

// formatClock renders the clock with the same offset, for compact places such
// as the audit rail, chart axes and status hints.
export function formatClock(value, withSeconds = true) {
    const date = toDate(value);
    if (!date) {
        return value === null || value === undefined ? "" : String(value);
    }
    const clock = withSeconds
        ? `${pad(date.getHours())}:${pad(date.getMinutes())}:${pad(date.getSeconds())}`
        : `${pad(date.getHours())}:${pad(date.getMinutes())}`;
    return `${clock} ${zoneOffset(date)}`;
}

// formatShortTime renders "MM-DD HH:mm +08:00", used where the full date would
// not fit but the value still has to stay unambiguous.
export function formatShortTime(value) {
    const date = toDate(value);
    if (!date) {
        return value === null || value === undefined ? "" : String(value);
    }
    return `${pad(date.getMonth() + 1)}-${pad(date.getDate())} ` +
        `${pad(date.getHours())}:${pad(date.getMinutes())} ${zoneOffset(date)}`;
}
