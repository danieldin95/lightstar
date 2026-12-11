package bootstrap

// DefaultPostCreate runs when the project has a .star/auto directory and the
// caller leaves project.postCreate blank. It runs the project's stage scripts
// in order.
//
// Stage scripts are named <NN>-<stage>.sh with stage in prepare|build|case|post;
// missing prepare/build/post are skipped, a missing case is a configuration
// error, and a failing case is a business result (exit 0 + RESULT line).
//
// The scripts are plain project scripts: the runner only sets the working
// directory, bounds their runtime and captures their output. It does not inject
// platform variables or expect platform files from them.
const DefaultPostCreate = `set +e
set -u
JOB=${LIGHTSTAR_JOB:-automation}
LOG=${LIGHTSTAR_LOG:-$HOME/star-auto.log}
AUTO=${AUTO:-$PWD/.star/auto}

: >"$LOG" 2>/dev/null || LOG="$PWD/star-auto.log"

say() {
  printf '%s\n' "$*"
  printf '%s\n' "$*" >>"$LOG"
  printf '%s\n' "$*" | timeout 5 sudo tee -a /dev/ttyS0 >/dev/null 2>&1
}
die() {
  rc=${2:-1}
  at=$(date -u +%Y-%m-%dT%H:%M:%SZ)
  printf '== star-bootstrap stage=post-create state=failed rc=%s at=%s\n' \
    "$rc" "$at" | timeout 5 sudo tee /dev/ttyS0 >/dev/null 2>&1 || true
  printf '{"stage":"post-create","state":"failed","exitCode":%s,"at":"%s"}\n' \
    "$rc" "$at" | timeout 5 sudo tee /var/lib/lightstar-bootstrap/status.json >/dev/null 2>&1 || true
  say "FAILED: $1 (rc=$rc)"
  exit "$rc"
}

T_PREPARE=${LIGHTSTAR_TIMEOUT_PREPARE:-1800}
T_BUILD=${LIGHTSTAR_TIMEOUT_BUILD:-3600}
T_CASE=${LIGHTSTAR_TIMEOUT_CASE:-14400}
T_POST=${LIGHTSTAR_TIMEOUT_POST:-600}

say "== $JOB start $(date -u +%Y-%m-%dT%H:%M:%SZ) =="
. /etc/os-release 2>/dev/null || true
say "host=$(hostname) distro=${ID:-?}/${VERSION_ID:-?} auto=$AUTO scripts=$(ls -1 "$AUTO"/*-*.sh 2>/dev/null | wc -l)"

run_auto() {
  _stage=$1
  _budget=$2
  _rc=0
  _found=0
  for _f in "$AUTO"/*-"$_stage".sh; do
    [ -f "$_f" ] || continue
    _found=1
    say "auto $_stage: ${_f##*/}"
    # The stage scripts are plain project scripts: no platform variables or
    # files. The runner only sets the working directory, bounds the runtime and
    # streams their output to the console and the platform log, so a timeout
    # still shows how far the stage got.
    timeout "$_budget" bash "$_f" 2>&1 | tee -a "$LOG" | timeout 5 sudo tee -a /dev/ttyS0 >/dev/null || {
        _rc=${PIPESTATUS[0]}
        say "auto $_stage failed rc=$_rc"
        return "$_rc"
    }
  done
  [ "$_found" = 1 ] && return 0 || return 198
}
run_optional() {
  _rc=0
  run_auto "$1" "$2" || _rc=$?
  [ "$_rc" = 198 ] && _rc=0
  return "$_rc"
}

trap 'run_optional post "$T_POST" || printf "warn: post rc=%s\n" "$?" >>"$LOG" 2>/dev/null' EXIT

say "step 1/3: prepare"
run_optional prepare "$T_PREPARE" || die "prepare" "$?"
say "step 2/3: build"
run_optional build "$T_BUILD" || die "build" "$?"
say "step 3/3: case"
CASE_RC=0
run_auto case "$T_CASE" || CASE_RC=$?
[ "$CASE_RC" = 198 ] && die "no *-case.sh in $AUTO" 3

say "log=$LOG"
say "${JOB}_RESULT rc=$CASE_RC"
exit 0
`
