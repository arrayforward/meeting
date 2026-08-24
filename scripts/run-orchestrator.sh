#!/usr/bin/env bash
# 运行编排器（需先 bash scripts/start-all.sh 且 token.txt 存在）
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"
[[ -f config.env ]] && source config.env
exec ./bin/orchestrator "$@"
