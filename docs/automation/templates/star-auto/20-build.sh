#!/usr/bin/env bash
# 阶段：build（失败 = 环境 failed）
set -euo pipefail

# TODO 换成项目真实构建命令
make build
