# LightStar postCreate — CentOS / RHEL 客户机
#
# 默认不需要本文件：创建环境时 postCreate 留空，平台会扫描项目仓库
# .star/auto/（或 project.auto 独立自动化仓库）并按阶段执行脚本，平台会把
# AUTO 指向实际脚本目录。只有需要自定义基础依赖/生命周期时，
# 才把本文件内容作为 postCreate 提交（用户命令优先，平台不再运行内置 runner）。
#
# 仅支持最近的 LTS 主线：CentOS Stream 9 / RHEL 9（dnf；docker 走 docker-ce
# 官方仓库或 podman）。更老的版本（CentOS/RHEL 8 及更早、CentOS 7 的 yum）不在
# 支持范围内，本模板不做兼容处理。
#
# 平台生命周期固定，项目只提供 .star/auto/ 下的阶段脚本：
#   0. 本文件：基础依赖（按发行版不同）+ 扫描执行 auto 脚本
#   1. *-prepare.sh  环境准备（失败 = 环境 failed）
#   2. *-build.sh    构建被测物（失败 = 环境 failed）
#   3. *-case.sh     跑用例（失败 = 业务失败，环境保持 ready，写 RESULT）
#   4. *-post.sh     收尾/收集（EXIT trap 保证执行；失败只写日志）
#   auto 脚本按文件名自然排序执行，命名 <NN>-<stage>.sh，例如 10-prepare.sh。
#
# 复制到项目仓库或独立自动化仓库的 .star/postcreate.sh 后改 TODO；
# 创建环境时把内容整体作为 postCreate 提交（平台不自动读取该文件）。
# Debian / Ubuntu 客户机用同目录的 postcreate-debian.sh。
#
# 平台执行方式：su - <user> -c 'set -e; cd <clone 后的仓库>; <本脚本内容>'
# 所以先关掉继承的 -e：失败路径必须由下面 die()/timeout 自己控制，
# 否则任意一条命令失败都会静默退出，环境卡在 running 直到调用方超时。
set +e
set -u

JOB=${JOB:-automation}            # TODO 项目/任务名，进日志、报告目录与 RESULT 行
LOG=${LOG:-$HOME/$JOB.log}        # TODO 客户机内日志绝对路径，例如 /home/centos/<project>.log
AUTO=${AUTO:-$PWD/.star/auto}        # 阶段脚本目录；project.auto 模式下平台已导出 AUTO，这里自动沿用

: >"$LOG" 2>/dev/null || LOG="$PWD/automation.log"

# 控制台只留一行进度；细节全部进 $LOG（串口带宽很小，刷屏会拖慢 bootstrap）
say() { printf '%s\n' "$*"; printf '%s\n' "$*" >>"$LOG"; }
# 失败立即标红：串口标记 + 客户机状态文件（平台经 qemu-guest-agent 兜底读取）；
# 两者都用 timeout 兜底，避免写阻塞把 postCreate 挂死。
die() {
  rc=${2:-1}
  at=$(date -u +%Y-%m-%dT%H:%M:%SZ)
  printf '== lightstar-bootstrap stage=post-create state=failed rc=%s at=%s\n' \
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

started=$(date -u +%Y-%m-%dT%H:%M:%SZ)
say "== $JOB start $started =="

# ---------- 0. 环境自检 + 基础依赖（项目无关） ----------
. /etc/os-release 2>/dev/null || true
say "host=$(hostname) distro=${ID:-?}/${VERSION_ID:-?} os=${PRETTY_NAME:-unknown} kernel=$(uname -r) cpu=$(nproc) mem=$(free -m | awk '/^Mem:/{print $2}')MiB disk_free=$(df -h / | awk 'NR==2{print $4}')"
grep -q "$(hostname)" /etc/hosts 2>/dev/null || echo "127.0.1.1 $(hostname)" | sudo tee -a /etc/hosts >/dev/null
sudo -n true 2>/dev/null || die "sudo requires a password" 1
[ -d .git ] || die "not a git checkout: $PWD" 1
say "repo=$(git config --get remote.origin.url 2>/dev/null) HEAD=$(git rev-parse --short HEAD 2>/dev/null)"
say "selinux=$(getenforce 2>/dev/null || echo unknown)"

say "step 0/3: base dependencies (dnf)"
timeout 1800 sudo dnf install -y git make curl ca-certificates qemu-guest-agent >>"$LOG" 2>&1 \
  || die "dnf install" 1
sudo systemctl enable --now qemu-guest-agent >>"$LOG" 2>&1 || true
# SELinux enforcing 时容器绑定挂载/自定义网络可能被拒；按项目需要写策略或 setenforce 0。
# firewalld 同理，按项目需要放行容器网段/端口。

# ---------- 1..3. 扫描 auto 目录，按阶段执行 ----------
# 约定：<NN>-<stage>.sh，NN 决定顺序，stage ∈ prepare|build|case|post。
run_auto() {
  _stage=$1
  _budget=$2
  _rc=0
  _found=0
  for _f in "$AUTO"/*-"$_stage".sh; do
    [ -f "$_f" ] || continue
    _found=1
    [ -x "$_f" ] || { say "ERROR: ${_f} is not executable (chmod +x)"; return 4; }
    say "auto $_stage: ${_f##*/}"
    # auto 脚本是项目自己的普通脚本：平台只负责工作目录、超时和输出收集，
    # 不向它们注入平台变量或要求它们写平台文件。
    timeout "$_budget" "$_f" >>"$LOG" 2>&1 || { _rc=$?; return "$_rc"; }
  done
  [ "$_found" = 1 ] && return 0 || return 198
}
run_optional() {
  _rc=0
  run_auto "$1" "$2" || _rc=$?
  [ "$_rc" = 198 ] && _rc=0
  return "$_rc"
}

say "auto dir=$AUTO scripts=$(ls -1 "$AUTO"/*-*.sh 2>/dev/null | wc -l)"
# post 阶段放在 EXIT trap：前面任何阶段 die 也会执行；告警只写日志，不碰控制台
trap 'run_optional post "$T_POST" || printf "warn: post rc=%s\n" "$?" >>"$LOG" 2>/dev/null' EXIT

say "step 1/3: prepare"
run_optional prepare "$T_PREPARE" || die "prepare" "$?"
say "step 2/3: build"
run_optional build "$T_BUILD" || die "build" "$?"

say "step 3/3: case"
CASE_RC=0
run_auto case "$T_CASE" || CASE_RC=$?
[ "$CASE_RC" = 198 ] && die "no *-case.sh in $AUTO" 3

# ---------- 4. 摘要（只报告平台侧结果；详细报告由项目自己产出） ----------
say "log=$LOG"
say "${JOB}_RESULT rc=$CASE_RC"

# 环境就绪：业务失败用 RESULT 表达，只有环境/构建失败才非 0 退出
exit 0
