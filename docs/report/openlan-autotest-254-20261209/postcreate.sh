set -u
set +e
LOG=/home/ubuntu/openlan-test.log
exec 3>&1
exec >>"$LOG" 2>&1
log() { echo "$*" >&3; echo "$*" >>"$LOG"; }
log "== openlan autotest start $(date -u +%Y-%m-%dT%H:%M:%SZ) =="
. /etc/os-release 2>/dev/null || true
log "os=${PRETTY_NAME:-unknown} kernel=$(uname -r) cpu=$(nproc) mem=$(free -m | awk '/^Mem:/{print $2}')MiB"
cd /home/ubuntu/openlan
log "repo url=$(git config --get remote.origin.url) HEAD=$(git rev-parse --short HEAD) branch=$(git rev-parse --abbrev-ref HEAD) tracked=$(git ls-files | wc -l)"
export DEBIAN_FRONTEND=noninteractive
log "network: github=$(curl -sS -m 20 -o /dev/null -w '%{http_code}' https://github.com || echo FAIL) go.dev=$(curl -sS -m 20 -o /dev/null -w '%{http_code}' https://go.dev/dl/ || echo FAIL)"
log "apt update..."
sudo apt-get update -y >>"$LOG" 2>&1
log "apt update rc=$?"
sudo apt-get install -y --no-install-recommends build-essential make curl ca-certificates lsb-release >>"$LOG" 2>&1
log "apt install rc=$?"
GO_VER=1.24.12
if ! /usr/local/go/bin/go version >/dev/null 2>&1; then
  rm -f /tmp/go.tgz
  got=0
  for u in "https://go.dev/dl/go${GO_VER}.linux-amd64.tar.gz" \
           "https://golang.google.cn/dl/go${GO_VER}.linux-amd64.tar.gz" \
           "https://mirrors.aliyun.com/golang/go${GO_VER}.linux-amd64.tar.gz" \
           "https://mirrors.tuna.tsinghua.edu.cn/golang/go${GO_VER}.linux-amd64.tar.gz"; do
    log "download $u"
    if curl -fL --retry 2 --connect-timeout 15 -m 900 -o /tmp/go.tgz "$u"; then got=1; break; fi
  done
  if [ "$got" = 1 ]; then
    sudo rm -rf /usr/local/go && sudo tar -C /usr/local -xzf /tmp/go.tgz && log "go installed: $(/usr/local/go/bin/go version)"
  else
    log "GO DOWNLOAD FAILED"
  fi
fi
export PATH=/usr/local/go/bin:$PATH
export GOCACHE=/home/ubuntu/.cache/go-build
log "toolchain go=$(go version 2>&1) gcc=$(gcc --version 2>/dev/null | head -1)"
log "starting make test (go test -race) at $(date -u +%Y-%m-%dT%H:%M:%SZ)"
sudo env PATH=/usr/local/go/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin HOME=/root make test >>"$LOG" 2>&1
RC=$?
log "make test finished rc=$RC at $(date -u +%Y-%m-%dT%H:%M:%SZ)"
echo "---- package summary (tail) ----" >&3
grep -E '^(ok|FAIL|---)' "$LOG" | tail -n 80 >&3
echo "---- counts ----" >&3
echo "run=$(grep -cE '^=== RUN' "$LOG") pass=$(grep -cE '^--- PASS' "$LOG") fail=$(grep -cE '^--- FAIL' "$LOG") skip=$(grep -cE '^--- SKIP' "$LOG") pkgs_ok=$(grep -cE '^ok ' "$LOG") pkgs_fail=$(grep -cE '^FAIL\s' "$LOG")" >&3
echo "OPENLAN_TEST_RESULT rc=$RC" >&3
echo "OPENLAN_TEST_RESULT rc=$RC" >>"$LOG"
true
