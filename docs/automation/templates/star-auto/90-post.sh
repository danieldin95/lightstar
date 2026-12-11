#!/usr/bin/env bash
# 阶段：post（EXIT trap 保证执行；失败只告警，不覆盖主结果）
set -euo pipefail

# TODO 收集/打包产物（项目自定义路径即可）；不要在这里改变主结果
if [ -d tests/reports ]; then
  ls -1t tests/reports | head -n 1
fi
