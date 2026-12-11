#!/usr/bin/env bash
# 阶段：case（退出码 = 业务结果；非 0 只标记用例失败，环境保持 ready）
set -euo pipefail

# TODO 换成项目真实用例命令；详细报告由项目自己写（如 tests/reports/），
# 平台不读取项目文件，只记录本脚本的退出码和输出。
make test
