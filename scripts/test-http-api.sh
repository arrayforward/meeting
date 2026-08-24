#!/usr/bin/env bash
# HTTP 模式 API 验收脚本
BASE=http://127.0.0.1:18080
say() { echo "== $1 =="; }

say "GET / (控制页)"
curl -s "$BASE/" | head -c 120; echo " ..."

say "GET /api/status (初始)"
curl -s "$BASE/api/status"; echo

say "POST /api/meeting {\"url\":\"\"} (保存，空=自动测试页)"
curl -s -X POST -H "Content-Type: application/json" -d '{"url":""}' "$BASE/api/meeting"; echo

say "POST /api/meeting/start"
curl -s -X POST "$BASE/api/meeting/start"; echo

for i in $(seq 1 40); do
  sleep 5
  ST=$(curl -s "$BASE/api/status")
  PH=$(echo "$ST" | grep -o '"phase":"[^"]*"' | head -1)
  RUN=$(echo "$ST" | grep -o '"running":[a-z]*' | head -1)
  echo "t=$((i*5))s $PH $RUN"
  case "$PH" in
    *in_meeting*) break ;;
  esac
done

say "POST /api/meeting/stop"
curl -s -X POST "$BASE/api/meeting/stop"; echo

sleep 3
say "GET /api/status (停止后)"
curl -s "$BASE/api/status" | head -c 400; echo
