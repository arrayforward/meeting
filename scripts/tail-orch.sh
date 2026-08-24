#!/usr/bin/env bash
# 用法: tail-orch.sh [日志文件]，默认 orchestrator2.log
F=${1:-/tmp/meeting-logs/orchestrator2.log}
grep -E "INFO|ERROR|joined|voice loop|speak|asr|feino|tts|turn" "$F" | tail -40
