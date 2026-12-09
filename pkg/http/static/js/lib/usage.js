// Shared helpers for the guest usage views: the dashboard card and the guest
// overview. The server reports CPU as a percentage of the guest's own vCPUs and
// memory counters in KiB.

export function clampPercent(value) {
    let v = Number(value);
    if (!Number.isFinite(v)) {
        return 0;
    }
    return Math.min(100, Math.max(0, v));
}

// percentText keeps one decimal below ten percent so an idle guest does not
// look like a busy one.
export function percentText(value) {
    let v = clampPercent(value);
    return `${v >= 10 ? Math.round(v) : v.toFixed(1)}%`;
}

// formatKiB renders a KiB counter in the largest sensible binary unit.
export function formatKiB(value) {
    let v = Number(value);
    if (!Number.isFinite(v) || v <= 0) {
        v = 0;
    }
    const units = ["KiB", "MiB", "GiB", "TiB"];
    let unit = 0;
    while (v >= 1024 && unit < units.length - 1) {
        v /= 1024;
        unit++;
    }
    return `${v.toFixed(unit === 0 ? 0 : 1)} ${units[unit]}`;
}

// usageTone maps a percentage to the meter tone classes shared with the
// dashboard cards.
export function usageTone(value) {
    let pct = clampPercent(value);
    if (pct >= 85) {
        return "crit";
    }
    if (pct >= 65) {
        return "warn";
    }
    return "ok";
}
