#!/usr/bin/env bash

set -euo pipefail

usage() {
  cat <<USAGE
Usage:
  $0 --tar <lightstar.tar.gz> [--target /] [--nodeps]

Options:
  --tar <file>      Path to lightstar tar/tar.gz package (optional when embedded)
  --target <dir>    Target root directory, default '/' (skips host dependencies)
  --nodeps          Skip dependency installation
  -h, --help        Show this help
USAGE
}

ARCHIVE_FILE=""
TARGET_ROOT="/"
INSTALL_DEPS="yes"
SYS="linux"
TMP_DIR=""
INSTALLER="$0"
ARCHIVE_LINE=""

while [[ $# -gt 0 ]]; do
  case "$1" in
    --tar)
      [[ $# -ge 2 ]] && [[ -n "$2" ]] || { echo "--tar needs a file" >&2; exit 2; }
      ARCHIVE_FILE="${2:-}"
      shift 2
      ;;
    --target)
      [[ $# -ge 2 ]] && [[ -n "$2" ]] || { echo "--target needs a directory" >&2; exit 2; }
      TARGET_ROOT="${2:-}"
      shift 2
      ;;
    --nodeps|nodeps)
      INSTALL_DEPS="no"
      shift
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      echo "Unknown argument: $1" >&2
      usage
      exit 1
      ;;
  esac
done

if [[ -z "$ARCHIVE_FILE" ]]; then
  ARCHIVE_LINE="$(grep -a -n "__ARCHIVE_BELOW__:$" "$INSTALLER" | cut -f1 -d: || true)"
  if [[ -z "$ARCHIVE_LINE" ]]; then
    echo "--tar is required when installer has no embedded archive" >&2
    usage
    exit 1
  fi
fi

if [[ -n "$ARCHIVE_FILE" && ! -f "$ARCHIVE_FILE" ]]; then
  echo "archive not found: $ARCHIVE_FILE" >&2
  exit 1
fi

if [[ ! -d "$TARGET_ROOT" ]]; then
  echo "target root not found: $TARGET_ROOT" >&2
  exit 1
fi

if [[ "$TARGET_ROOT" != "/" ]]; then
  INSTALL_DEPS="no"
elif [[ "$(id -u)" != 0 ]]; then
  echo "installing to / requires root privileges" >&2
  exit 1
fi

find_sys() {
  if command -v yum >/dev/null 2>&1; then
    SYS="redhat"
  elif command -v apt-get >/dev/null 2>&1; then
    SYS="debian"
  fi
}

requires() {
  echo "Installing dependencies ..."
  if [[ "$SYS" == "redhat" ]]; then
    yum install -y libvirt-daemon libvirt qemu-kvm qemu-img iproute
  elif [[ "$SYS" == "debian" ]]; then
    apt-get update
    apt-get install -y libvirt-daemon-system libvirt-clients qemu-kvm qemu-utils iproute2
  else
    echo "unsupported package manager; use --nodeps after installing libvirt, qemu-img, and iproute2" >&2
    exit 1
  fi
}

unpack_archive() {
  TMP_DIR="$(mktemp -d)"
  if [[ -n "$ARCHIVE_FILE" ]]; then
    echo "Unpacking archive: $ARCHIVE_FILE"
    tar -xf "$ARCHIVE_FILE" -C "$TMP_DIR" 2>/dev/null || tar -xzf "$ARCHIVE_FILE" -C "$TMP_DIR" || exit 1
    return
  fi

  local embedded_tar="$TMP_DIR/embedded.tar"
  echo "Unpacking embedded tar archive from installer ..."
  tail -n +"$((ARCHIVE_LINE + 1))" "$INSTALLER" > "$embedded_tar" || exit 1
  tar -xf "$embedded_tar" -C "$TMP_DIR" 2>/dev/null || tar -xzf "$embedded_tar" -C "$TMP_DIR" || exit 1
}

find_payload_root() {
  local root count=0 found=""
  for root in "$TMP_DIR"/*; do
    [[ -d "$root/etc" && -d "$root/usr" && -d "$root/var" ]] || continue
    found="$root"
    count=$((count + 1))
  done
  if [[ $count -ne 1 ]]; then
    echo "expected one payload directory containing etc, usr, and var" >&2
    exit 1
  fi
  printf '%s\n' "$found"
}

install_files() {
  local payload_root
  payload_root="$(find_payload_root)"

  echo "Installing files from: $payload_root"
  for d in etc usr var; do
    if [[ -d "$payload_root/$d" ]]; then
      mkdir -p "$TARGET_ROOT/$d"
      cp -af "$payload_root/$d/." "$TARGET_ROOT/$d/"
    fi
  done

  if [[ -d "$TARGET_ROOT/var/lightstar/script" ]]; then
    chmod +x "$TARGET_ROOT"/var/lightstar/script/*.sh || true
  fi

  mkdir -p "$TARGET_ROOT/usr/share"
  (cd "$payload_root" && find etc usr var -type f | sort) > "$TARGET_ROOT/usr/share/lightstar.db"
}

post_install() {
  local etc_dir="$TARGET_ROOT/etc/lightstar" file
  for file in auth permission zone; do
    if [[ ! -e "$etc_dir/$file.json" ]]; then
      cp "$etc_dir/$file.json.example" "$etc_dir/$file.json"
      if [[ "$file" == auth ]]; then
        chmod 0600 "$etc_dir/$file.json"
      fi
    fi
  done
  if [[ "$TARGET_ROOT" == "/" ]]; then
    echo "Check /etc/lightstar/auth.json and change the default admin password."
    if command -v systemctl >/dev/null 2>&1; then
      systemctl daemon-reload
      systemctl enable lightstar
    fi
  fi
}

cleanup() {
  [[ -n "$TMP_DIR" && -d "$TMP_DIR" ]] && rm -rf "$TMP_DIR"
}

trap cleanup EXIT

unpack_archive
find_sys
if [[ "$INSTALL_DEPS" == "yes" ]]; then
  requires
fi
install_files
post_install

echo "Install finished. target=${TARGET_ROOT}"

exit 0
