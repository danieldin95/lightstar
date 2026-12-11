#!/usr/bin/env bash
# 阶段：prepare（失败 = 环境 failed）
# 普通项目脚本：平台只负责 cwd、超时和输出收集，不注入平台变量、不要求平台文件。
set -euo pipefail

# TODO 换成项目真实依赖（示例，Debian/Ubuntu）：
# sudo apt-get update -y
# sudo apt-get install -y --no-install-recommends build-essential docker.io docker-buildx
