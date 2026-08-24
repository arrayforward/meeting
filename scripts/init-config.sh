#!/usr/bin/env bash
# 生成 meeting/config.env：从 feino config.env 提取 MiniMax Key 填充视觉配置。
# 用法: bash scripts/init-config.sh
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

FEINO_ENV=/mnt/d/agent/feino/config.env
KEY="$(grep '^export MINIMAX_API_KEY=' "$FEINO_ENV" | head -1 | cut -d= -f2- | tr -d '"')"
if [[ -z "$KEY" ]]; then
    echo "ERROR: 未在 $FEINO_ENV 中找到 MINIMAX_API_KEY" >&2
    exit 1
fi

cat > config.env <<EOF
export BROWSER_MCP_URL=http://127.0.0.1:8765
export BROWSER_MCP_TOKEN_FILE=$ROOT/token.txt
export ASR_ADDR=127.0.0.1:50051
export TTS_ADDR=127.0.0.1:50061
export FEINO_ADDR=127.0.0.1:50052
export VISION_BASE_URL=https://api.minimaxi.com/v1
export VISION_API_KEY=$KEY
export VISION_MODEL=MiniMax-M3
export VISION_MAX_STEPS=12
export SESSION_ID=meeting:test1
export RECORD_SECONDS=4.0
export IDLE_RECORD_GAP_MS=800
export MIN_SPEAK_INTERVAL_S=6.0
export SPEAKER_SCRIPT=scripts/speaker.json
EOF
chmod 600 config.env
echo "OK: config.env written (api key length=${#KEY})"
