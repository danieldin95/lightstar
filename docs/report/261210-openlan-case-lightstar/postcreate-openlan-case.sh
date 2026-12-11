# openlan `make case` 的可运行 postCreate（示例实现，非规范）。
# 契约见 docs/automation/SKILL.md「postCreate 接口规范」；项目档案见同目录 PROJECT-openlan.md。
# 平台以 `su - ubuntu -c 'set -e; cd /home/ubuntu/openlan; <本脚本>'` 执行，
# 这里先关掉继承的 -e，由 die/timeout 控制失败路径，保证 failed 标记一定落到控制台。
set +e
set -u
LOG=/home/ubuntu/openlan-case.log
: >"$LOG"
say() { printf '%s\n' "$*"; printf '%s\n' "$*" >>"$LOG"; }
# die marks the environment failed immediately: the marker goes straight to the
# serial console (not through the stdout tee, which can block on a busy tty),
# so LightStar flips bootstrap state to failed instead of waiting for a timeout.
die() {
  rc=${2:-1}
  printf '== lightstar-bootstrap stage=post-create state=failed rc=%s at=%s\n' \
    "$rc" "$(date -u +%Y-%m-%dT%H:%M:%SZ)" | timeout 5 sudo tee /dev/ttyS0 >/dev/null 2>&1 || true
  say "FAILED: $1 (rc=$rc)"
  exit "$rc"
}
started=$(date -u +%Y-%m-%dT%H:%M:%SZ)
say "== openlan make case automation start $started =="
. /etc/os-release 2>/dev/null || true
say "host=$(hostname) os=${PRETTY_NAME:-unknown} kernel=$(uname -r) cpu=$(nproc) mem=$(free -m | awk '/^Mem:/{print $2}')MiB disk_free=$(df -h / | awk 'NR==2{print $4}')"

# cloud images resolve the host name through systemd-resolved; add a literal
# entry so sudo and the suite do not warn about "unable to resolve host".
grep -q "$(hostname)" /etc/hosts 2>/dev/null || echo "127.0.1.1 $(hostname)" | sudo tee -a /etc/hosts >/dev/null

# tests/start.sh and make builder bind-mount /etc/resolv.conf into containers.
# A systemd-resolved stub (127.0.0.53) is unreachable there, and this network's
# DHCP resolver poisons registry-1.docker.io, so pin literal nameservers.
sudo rm -f /etc/resolv.conf
printf 'nameserver 100.100.5.254\nnameserver 114.114.114.114\noptions edns0\n' | sudo tee /etc/resolv.conf >/dev/null

# docker.io is not reachable directly here (DNS/TLS interception); pulls go
# through public mirrors that answer /v2/ from this network.
sudo install -d -m 0755 /etc/docker
sudo tee /etc/docker/daemon.json >/dev/null <<'EOF'
{"registry-mirrors":["https://docker.m.daocloud.io","https://docker.1ms.run","https://docker.1panel.live"]}
EOF

export DEBIAN_FRONTEND=noninteractive
say "step 1/4: install docker and build dependencies"
sudo -n true 2>/dev/null || { say "setup failed: sudo requires a password"; exit 1; }
timeout 1800 sudo apt-get update -y >>"$LOG" 2>&1 || die "apt-get update" 1
timeout 1800 sudo apt-get install -y --no-install-recommends docker.io docker-buildx make git curl ca-certificates iperf3 iproute2 iptables >>"$LOG" 2>&1 || die "apt-get install" 1
sudo systemctl enable --now docker >>"$LOG" 2>&1 || sudo systemctl restart docker >>"$LOG" 2>&1 || true
for _ in $(seq 1 30); do sudo docker info >/dev/null 2>&1 && break; sleep 2; done
say "docker=$(sudo docker version --format '{{.Server.Version}}' 2>&1) buildx=$(sudo docker buildx version 2>&1 | head -1)"

cd /home/ubuntu/openlan || die "cannot enter /home/ubuntu/openlan" 1
VER=$(bash dist/version.sh)
say "repo=$(git config --get remote.origin.url) HEAD=$(git rev-parse --short HEAD) version=$VER files=$(git ls-files | wc -l)"
say "network: github=$(curl -sS -m 20 -o /dev/null -w '%{http_code}' https://github.com || echo FAIL) mirror=$(curl -sS -m 20 -o /dev/null -w '%{http_code}' https://docker.m.daocloud.io/v2/ || echo FAIL) go.dev=$(curl -sS -m 20 -o /dev/null -w '%{http_code}' https://go.dev/dl/ || echo FAIL)"
say "resolv: $(tr '\n' ' ' </etc/resolv.conf)"

say "step 2/4: prepare builder container openbui"
# The upstream build clones submodules (dist/cert) that the dashboard tests read;
# the bootstrap clone is shallow and does not fetch them.
timeout 600 git submodule update --init --depth 1 >>"$LOG" 2>&1 || say "warn: submodule init failed"
say "submodule=$(git submodule status | awk '{print $1, $2}' | head -1)"

# deb.debian.org is slow from this network; rebuild the Debian base images the
# builder and the Dockerfile consume with a fast archive mirror, then tag them
# back so the unmodified Makefile keeps working.
mirror_base() {
  src=$1
  for _ in 1 2 3; do sudo docker pull -q "$src" >>"$LOG" 2>&1 && break; sleep 5; done
  printf 'FROM %s\nRUN set -eux; if [ -f /etc/apt/sources.list.d/debian.sources ]; then sed -i "s|deb.debian.org|mirrors.aliyun.com|g" /etc/apt/sources.list.d/debian.sources; fi; if [ -f /etc/apt/sources.list ]; then sed -i "s|deb.debian.org|mirrors.aliyun.com|g" /etc/apt/sources.list; fi\n' "$src" |
    sudo docker build -q -t "$src.local" - >>"$LOG" 2>&1 && sudo docker tag "$src.local" "$src" || say "warn: could not mirror-seed $src; using the official archive"
}
for img in debian:bookworm debian:bookworm-slim; do mirror_base "$img"; done

# go.dev is throttled to tens of KB/s here, so cache the Go toolchain the
# Makefile pins in the builder base image and shadow wget for that one URL.
go_url=$(grep -oE 'https://go\.dev/dl/go[0-9.]+\.linux-amd64\.tar\.gz' Makefile 2>/dev/null | head -1)
go_file=$(basename "${go_url:-go-none.tar.gz}")
if [ -n "${go_url:-}" ]; then
  if [ ! -s "/tmp/$go_file" ]; then
    for u in "https://mirrors.aliyun.com/golang/$go_file" "https://golang.google.cn/dl/$go_file" "$go_url"; do
      curl -fL -m 900 -o "/tmp/$go_file" "$u" >>"$LOG" 2>&1 && break
    done
  fi
  if [ -s "/tmp/$go_file" ]; then
    mkdir -p /tmp/goimg
    cp "/tmp/$go_file" /tmp/goimg/
    wrapper='#!/bin/sh
for a in "$@"; do
  case "$a" in
    https://go.dev/dl/go*.linux-amd64.tar.gz)
      f=${a##*/}
      if [ -f "/opt/$f" ]; then cp "/opt/$f" "./$f"; exit 0; fi ;;
  esac
done
exec /usr/bin/wget "$@"'
    b64=$(printf '%s\n' "$wrapper" | base64 -w0)
    printf 'FROM debian:bookworm\nCOPY %s /opt/%s\nRUN echo "%s" | base64 -d > /usr/local/bin/wget && chmod 0755 /usr/local/bin/wget\n' "$go_file" "$go_file" "$b64" > /tmp/goimg/Dockerfile
    sudo docker build -q -t debian:bookworm.gocache /tmp/goimg >>"$LOG" 2>&1 && sudo docker tag debian:bookworm.gocache debian:bookworm ||
      say "warn: could not cache $go_file; the builder will download it from go.dev"
    say "go cache=$(du -h "/tmp/$go_file" | cut -f1) $go_file"
  fi
fi
builder_ok() { sudo docker exec openbui go version >/dev/null 2>&1; }
for _ in 1 2; do
  builder_ok && break
  sudo docker rm -f openbui >/dev/null 2>&1 || true
  timeout 7200 sudo make builder >>"$LOG" 2>&1 || true
  builder_ok && break
  say "builder attempt failed; retrying once"
done
if ! builder_ok; then
  die "builder openbui is not healthy" 1
fi
say "builder go=$(sudo docker exec openbui go version 2>&1)"

say "step 3/4: build image luscis/openlan:$VER.amd64.deb at $(date -u +%Y-%m-%dT%H:%M:%SZ)"
if timeout 5400 sudo make image >>"$LOG" 2>&1; then
  say "image=$(sudo docker image inspect luscis/openlan:$VER.amd64.deb --format '{{.Id}} created={{.Created}}' 2>&1)"
else
  rc=$?
  die "make image rc=$rc (see $LOG)" "$rc"
fi

say "disk free before suite: $(df -h / | awk 'NR==2{print $4}')"
say "step 4/4: run full make case (tests/start.sh -j 3 --report) at $(date -u +%Y-%m-%dT%H:%M:%SZ)"
RC=0
timeout 18000 sudo env HOME=/root PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin OPENLAN_TEST_WAIT=1800 make case >>"$LOG" 2>&1 || RC=$?
say "make case finished rc=$RC at $(date -u +%Y-%m-%dT%H:%M:%SZ)"

REPORT=$(ls -td tests/reports/2* 2>/dev/null | head -1)
if [ -n "${REPORT:-}" ]; then
  say "report=$REPORT"
  if [ -f "$REPORT/run.md" ]; then
    grep -E '^- (Passed|Failed|Total):' "$REPORT/run.md" | while read -r l; do say "$l"; done
  fi
  say "failed scenarios (tail 40):"
  grep -hE '\[FAIL\]' "$REPORT"/cases/*.log 2>/dev/null | tail -n 40 | while read -r l; do say "$l"; done
  [ -f "$REPORT.tar" ] && say "report bundle=$REPORT.tar"
fi
say "OPENLAN_CASE_RESULT rc=$RC"
exit 0
