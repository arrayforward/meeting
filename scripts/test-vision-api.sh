#!/usr/bin/env bash
# 直接测 MiniMax 视觉 API：小 PNG + 延迟
cd /mnt/d/agent/meeting
source config.env
KEY="$VISION_API_KEY"
URL="$VISION_BASE_URL/chat/completions"
MODEL="$VISION_MODEL"

# 1x1 红点 PNG
PNG_B64="iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="

for i in 1 2 3; do
  START=$(date +%s.%N)
  RESP=$(curl -s -m 120 -w "\nHTTP:%{http_code} TIME:%{time_total}" \
    -H "Authorization: Bearer $KEY" -H "Content-Type: application/json" \
    -d "{\"model\":\"$MODEL\",\"temperature\":0,\"max_tokens\":64,\"messages\":[{\"role\":\"user\",\"content\":[{\"type\":\"text\",\"text\":\"这张图片是什么颜色？只回答颜色名。\"},{\"type\":\"image_url\",\"image_url\":{\"url\":\"data:image/png;base64,$PNG_B64\"}}]}]}" \
    "$URL")
  echo "--- call $i ---"
  echo "$RESP" | tail -1
  echo "$RESP" | grep -o '"content":"[^"]*"' | head -1
done
