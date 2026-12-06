#!/usr/bin/env bash
#
# LightStar installer / upgrader.
#
# The package is a tarball with an etc/, usr/ and var/ tree, optionally
# prefixed by this script and appended after the MARKER line (self-extracting
# .bin). Running the installer over an existing installation upgrades it:
# users (etc/lightstar/*.json), the TLS certificate (var/lightstar/cert) and
# /etc/sysconfig/lightstar.cfg are preserved, binaries are replaced atomically
# and the systemd service is restarted when it was running.

set -euo pipefail

MARKER="__ARCHIVE_BELOW__:"
PROGRAM="${0##*/}"

ARCHIVE_FILE=""
TARGET_ROOT="/"
INSTALL_DEPS="yes"
DRY_RUN="no"
RESTART_MODE="auto"
KEEP_TMP="no"
SHOW_VERSION="no"
TMP_DIR=""
INSTALLER="$0"
ARCHIVE_LINE=""
PAYLOAD_ROOT=""
STAGE_DIR=""
ROOT=""
UPGRADE="no"
PACKAGE_VERSION=""
SERVICE_ACTIVE="no"
SYS=""

usage() {
  cat <<USAGE
Usage: $PROGRAM [options]

Install or upgrade LightStar from a self-extracting package or a tarball.

Options:
  --tar <file>      Package tarball to install (default: archive embedded
                    after the "${MARKER}" line in this installer)
  --target <dir>    Install into <dir> instead of / (staging rootfs; implies
                    --nodeps and never touches system services)
  --nodeps          Do not install libvirt/qemu/iproute dependencies
  --no-restart      Do not stop or start the lightstar service
  --dry-run         Show what would be done without changing the system
  --keep-tmp        Keep the temporary unpack directory
  -V, --version     Print the package version and exit
  -h, --help        Show this help

An existing installation is upgraded in place: the editable configuration
(etc/lightstar/*.json), the TLS certificate (var/lightstar/cert) and
/etc/sysconfig/lightstar.cfg are kept. The web assets, the binaries and the
systemd unit are replaced.
USAGE
}

log() { printf '%s\n' "$*"; }
warn() { printf 'warning: %s\n' "$*" >&2; }
die() { printf 'error: %s\n' "$*" >&2; exit 1; }

# Run a command, or only print it when --dry-run was given.
act() {
  if [[ "$DRY_RUN" == "yes" ]]; then
    printf '[dry-run] %s\n' "$*"
    return 0
  fi
  "$@"
}

parse_args() {
  local opt value
  while [[ $# -gt 0 ]]; do
    case "$1" in
      --tar|--target)
        [[ $# -ge 2 && -n "${2:-}" ]] || die "$1 needs a value"
        opt="$1"
        value="$2"
        shift 2
        ;;
      --tar=*|--target=*)
        opt="${1%%=*}"
        value="${1#*=}"
        [[ -n "$value" ]] || die "$opt needs a value"
        shift
        ;;
      --nodeps|nodeps)
        INSTALL_DEPS="no"
        shift
        continue
        ;;
      --no-restart)
        RESTART_MODE="never"
        shift
        continue
        ;;
      --dry-run)
        DRY_RUN="yes"
        shift
        continue
        ;;
      --keep-tmp)
        KEEP_TMP="yes"
        shift
        continue
        ;;
      -V|--version)
        SHOW_VERSION="yes"
        shift
        continue
        ;;
      -h|--help|help)
        usage
        exit 0
        ;;
      *)
        die "unknown argument: $1 (use --help)"
        ;;
    esac
    case "$opt" in
      --tar) ARCHIVE_FILE="$value" ;;
      --target) TARGET_ROOT="$value" ;;
    esac
  done
}

locate_archive() {
  if [[ -n "$ARCHIVE_FILE" ]]; then
    [[ -f "$ARCHIVE_FILE" ]] || die "archive not found: $ARCHIVE_FILE"
    return 0
  fi
  [[ -f "$INSTALLER" && -r "$INSTALLER" ]] ||
    die "cannot read installer ($INSTALLER); pass --tar <file> instead"
  # Anchor the marker at the start of the line so a mention of the string
  # inside this script can never be mistaken for the archive boundary.
  ARCHIVE_LINE="$(LC_ALL=C grep -a -n -m1 "^${MARKER}\$" "$INSTALLER" | cut -d: -f1 || true)"
  [[ -n "$ARCHIVE_LINE" ]] ||
    die "no embedded archive found in $INSTALLER; pass --tar <file> instead"
}

unpack_archive() {
  local tmp_base="${TMPDIR:-/tmp}"
  TMP_DIR="$(mktemp -d "${tmp_base%/}/lightstar-install.XXXXXX")" ||
    die "cannot create a temporary directory"
  if [[ -n "$ARCHIVE_FILE" ]]; then
    [[ "$SHOW_VERSION" == "yes" ]] || log "Unpacking archive: $ARCHIVE_FILE"
    tar -xf "$ARCHIVE_FILE" -C "$TMP_DIR" 2>/dev/null ||
      tar -xzf "$ARCHIVE_FILE" -C "$TMP_DIR" 2>/dev/null ||
      die "cannot unpack archive: $ARCHIVE_FILE"
    return 0
  fi
  local embedded="$TMP_DIR/.package.tar"
  [[ "$SHOW_VERSION" == "yes" ]] || log "Unpacking embedded archive from $PROGRAM ..."

  tail -n +"$((ARCHIVE_LINE + 1))" "$INSTALLER" > "$embedded" ||
    die "cannot read the embedded archive"
  tar -xf "$embedded" -C "$TMP_DIR" 2>/dev/null ||
    tar -xzf "$embedded" -C "$TMP_DIR" 2>/dev/null ||
    die "the embedded archive is corrupt"
  rm -f "$embedded"
}

find_payload_root() {
  local root found="" count=0
  for root in "$TMP_DIR"/*; do
    [[ -d "$root" ]] || continue
    if [[ -d "$root/etc" && -d "$root/usr" && -d "$root/var" ]]; then
      found="$root"
      count=$((count + 1))
    fi
  done
  [[ "$count" -eq 1 ]] ||
    die "package must contain exactly one payload directory with etc/, usr/ and var/ (found $count)"
  printf '%s\n' "$found"
}

detect_version() {
  local file="$PAYLOAD_ROOT/usr/share/lightstar/version" base
  if [[ -f "$file" ]]; then
    PACKAGE_VERSION="$(tr -d '\r\n' < "$file")"
    return 0
  fi
  base="${PAYLOAD_ROOT##*/}"
  base="${base#lightstar-}"
  PACKAGE_VERSION="${base#*-}"
  [[ -n "$PACKAGE_VERSION" ]] || PACKAGE_VERSION="${PAYLOAD_ROOT##*/}"
}

detect_upgrade() {
  if [[ -e "$ROOT/usr/bin/lightstar" || -d "$ROOT/etc/lightstar" ]]; then
    UPGRADE="yes"
  fi
  if [[ "$TARGET_ROOT" == "/" ]] && command -v systemctl >/dev/null 2>&1 &&
    systemctl is-active --quiet lightstar 2>/dev/null; then
    SERVICE_ACTIVE="yes"
  fi
}

have_systemd() {
  [[ "$TARGET_ROOT" == "/" ]] && command -v systemctl >/dev/null 2>&1
}

find_sys() {
  if command -v yum >/dev/null 2>&1; then
    SYS="redhat"
  elif command -v apt-get >/dev/null 2>&1; then
    SYS="debian"
  fi
}

missing_commands() {
  local missing="" cmd
  for cmd in virsh qemu-img ip; do
    command -v "$cmd" >/dev/null 2>&1 || missing="$missing $cmd"
  done
  printf '%s' "${missing# }"
}

install_deps() {
  local missing
  if [[ "$INSTALL_DEPS" != "yes" ]]; then
    log "Skipping dependency installation."
    return 0
  fi
  missing="$(missing_commands)"
  if [[ -z "$missing" ]]; then
    log "Dependencies already installed (virsh, qemu-img, ip)."
    return 0
  fi
  log "Missing dependencies: $missing"
  find_sys
  case "$SYS" in
    redhat)
      act yum install -y libvirt-daemon libvirt qemu-kvm qemu-img iproute
      ;;
    debian)
      act apt-get update
      act apt-get install -y libvirt-daemon-system libvirt-clients qemu-kvm qemu-utils iproute2
      ;;
    *)
      die "unsupported package manager; install libvirt, qemu-img and iproute2, or use --nodeps"
      ;;
  esac
}

stop_service() {
  [[ "$SERVICE_ACTIVE" == "yes" && "$RESTART_MODE" == "auto" ]] || return 0
  log "Stopping the lightstar service for the upgrade ..."
  act systemctl stop lightstar
}

# Build a staging copy of the payload with everything that must survive an
# upgrade removed. Binaries are taken out too and replaced atomically below.
prepare_stage() {
  local file
  STAGE_DIR="$TMP_DIR/stage"
  cp -a "$PAYLOAD_ROOT" "$STAGE_DIR"

  for file in auth permission zone; do
    if [[ -e "$ROOT/etc/lightstar/$file.json" ]]; then
      rm -f "$STAGE_DIR/etc/lightstar/$file.json"
    fi
  done
  if [[ -e "$ROOT/etc/sysconfig/lightstar.cfg" ]]; then
    rm -f "$STAGE_DIR/etc/sysconfig/lightstar.cfg"
  fi
  for file in crt key csr pub ca.crt; do
    if [[ -e "$ROOT/var/lightstar/cert/$file" ]]; then
      rm -f "$STAGE_DIR/var/lightstar/cert/$file"
    fi
  done
  for file in lightstar startctl; do
    if [[ -f "$STAGE_DIR/usr/bin/$file" ]]; then
      mv -f "$STAGE_DIR/usr/bin/$file" "$TMP_DIR/$file.new"
    fi
  done
}

install_binaries() {
  local file source target temp
  for file in lightstar startctl; do
    source="$TMP_DIR/$file.new"
    [[ -f "$source" ]] || continue
    target="$ROOT/usr/bin/$file"
    log "Installing $target"
    act mkdir -p "$ROOT/usr/bin"
    # Copy next to the target and rename it: an already running daemon keeps
    # the old inode, so an upgrade does not fail with "Text file busy".
    temp="$target.new.$$"
    act cp -f "$source" "$temp"
    act chmod 0755 "$temp"
    act mv -f "$temp" "$target"
  done
}

install_files() {
  local manifest="$TMP_DIR/lightstar.db"
  log "Installing files into $TARGET_ROOT"
  act cp -af "$STAGE_DIR/." "$ROOT/"
  if [[ "$DRY_RUN" != "yes" && ! -x "$ROOT/usr/bin/lightstar" ]]; then
    die "the package does not contain a usable usr/bin/lightstar"
  fi
  if [[ -d "$STAGE_DIR/var/lightstar/script" ]] &&
    ls "$STAGE_DIR"/var/lightstar/script/*.sh >/dev/null 2>&1; then
    act chmod +x "$TARGET_ROOT"/var/lightstar/script/*.sh
  fi

  (cd "$PAYLOAD_ROOT" && find etc usr var -type f | sort) > "$manifest"
  act mkdir -p "$ROOT/usr/share"
  act cp -f "$manifest" "$ROOT/usr/share/lightstar.db"
}

post_install() {
  local etc_dir="$ROOT/etc/lightstar" file
  act mkdir -p "$ROOT/etc/lightstar" "$ROOT/var/lightstar/cert"
  if [[ "$DRY_RUN" == "yes" ]]; then
    return 0
  fi
  # Seed editable configuration from the shipped examples on a first install.
  for file in auth permission zone; do
    if [[ ! -e "$etc_dir/$file.json" && -e "$etc_dir/$file.json.example" ]]; then
      cp "$etc_dir/$file.json.example" "$etc_dir/$file.json"
      log "Seeded $etc_dir/$file.json from the shipped example."
    fi
  done
  if [[ -e "$etc_dir/auth.json" ]]; then
    chmod 0600 "$etc_dir/auth.json"
  fi
}

start_service() {
  have_systemd || return 0
  act systemctl daemon-reload
  act systemctl enable lightstar
  if [[ "$RESTART_MODE" == "never" ]]; then
    log "Service not restarted (--no-restart). Run: systemctl restart lightstar"
    return 0
  fi
  if [[ "$SERVICE_ACTIVE" == "yes" ]]; then
    log "Starting the lightstar service ..."
    act systemctl start lightstar
  fi
}

print_summary() {
  log ""
  log "LightStar ${PACKAGE_VERSION} installed to ${TARGET_ROOT}"
  log "  binary:  $ROOT/usr/bin/lightstar"
  log "  config:  $ROOT/etc/lightstar"
  log "  static:  $ROOT/var/lightstar/static"
  if ! have_systemd; then
    log "  service: not installed here (no systemd on this target)"
    return 0
  fi
  if [[ "$RESTART_MODE" == "never" ]]; then
    log "  service: left as is (--no-restart)"
  elif [[ "$SERVICE_ACTIVE" == "yes" ]]; then
    log "  service: $(systemctl is-active lightstar 2>/dev/null || echo unknown)"
  else
    log "  service: enabled; start it with: systemctl start lightstar"
  fi
  if [[ "$UPGRADE" == "no" ]]; then
    log "Change the default admin password in $ROOT/etc/lightstar/auth.json."
  else
    log "Existing configuration and TLS certificate were preserved."
  fi
}

cleanup() {
  if [[ -n "$TMP_DIR" && -d "$TMP_DIR" ]]; then
    if [[ "$KEEP_TMP" == "yes" ]]; then
      warn "temporary directory kept: $TMP_DIR"
    else
      rm -rf "$TMP_DIR"
    fi
  fi
}

trap cleanup EXIT

parse_args "$@"
locate_archive
unpack_archive
PAYLOAD_ROOT="$(find_payload_root)"
detect_version

if [[ "$SHOW_VERSION" == "yes" ]]; then
  log "${PACKAGE_VERSION:-unknown}"
  exit 0
fi

[[ "$TARGET_ROOT" == /* ]] || die "--target must be an absolute path: $TARGET_ROOT"
[[ -d "$TARGET_ROOT" ]] || die "target root not found: $TARGET_ROOT"
if [[ "$TARGET_ROOT" == "/" ]]; then
  [[ "$DRY_RUN" == "yes" || "$(id -u)" == "0" ]] ||
    die "installing to / requires root privileges (try: sudo $PROGRAM)"
else
  INSTALL_DEPS="no"
fi
# ROOT is "" for / so "$ROOT/usr/bin" stays "/usr/bin" (never "//usr/bin").
ROOT="${TARGET_ROOT%/}"

detect_upgrade
log "Installing LightStar ${PACKAGE_VERSION:-unknown} to ${TARGET_ROOT} ($([[ "$UPGRADE" == "yes" ]] && echo upgrade || echo fresh install))"

install_deps
stop_service
prepare_stage
install_binaries
install_files
post_install
start_service
print_summary

exit 0
