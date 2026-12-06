#!/usr/bin/env bash
# Sourced by tests/automation.sh.
#
# Explicit coverage gaps: features designed in docs/product-roadmap.md but not
# implemented in v0.9. Each probe only records the observed HTTP status and
# reports SKIP, so a missing endpoint never fails the run and the report shows
# exactly what is not covered yet.

# gap_probe <label> <method> <path> [json]
gap_probe() {
    local label=$1 method=$2 path=$3 data=${4:-}
    api "$method" "$path" "$data"
    local reason
    case "$HTTP_CODE" in
        404|405)
            reason="${label}: designed but not implemented in v0.9 (probe ${method} ${path} -> HTTP ${HTTP_CODE})"
            ;;
        *)
            reason="${label}: expected to be absent in v0.9 but probe ${method} ${path} returned HTTP ${HTTP_CODE}; review the roadmap"
            ;;
    esac
    skip "$reason"
    GAP_LIST="${GAP_LIST:+${GAP_LIST},}${label} [HTTP ${HTTP_CODE}]"
}

scenario_gaps() {
    module_begin "gaps"

    local id="${VM_UUID:-lt-missing-${SUFFIX}}"

    # M7: TTL renewal.
    gap_probe "TTL renewal (POST /api/v1/instance/{id}/renew)" POST "/api/v1/instance/${id}/renew" '{"ttl":"1h"}'
    # M7: janitor / manual garbage collection.
    gap_probe "janitor GC (POST /api/v1/gc)" POST /api/v1/gc '{}'
    # M7: failure forensics bundle.
    gap_probe "forensics (POST /api/v1/instance/{id}/forensics)" POST "/api/v1/instance/${id}/forensics" '{}'
    # M8: Prometheus metrics.
    gap_probe "Prometheus metrics (GET /metrics)" GET /metrics
    # M7: label-driven batch delete (DELETE /api/v1/instance?label=...).
    gap_probe "label batch delete (DELETE /api/v1/instance?label=...)" DELETE "/api/v1/instance?label=lt-run%3D${SUFFIX}"
    # M7: live snapshots (offline snapshots exist under the legacy API).
    gap_probe "live snapshots (POST /api/v1/instance/{id}/snapshot)" POST "/api/v1/instance/${id}/snapshot" '{}'

    module_end
}
