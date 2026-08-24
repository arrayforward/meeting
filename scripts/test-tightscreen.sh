#!/usr/bin/env bash
# 用 TightScreen 串流 URL 测试视觉入会
cd /mnt/d/agent/meeting
source config.env
./bin/orchestrator --no-voice --http :18081 > /tmp/meeting-logs/tight.log 2>&1 &
ORCH_PID=$!
sleep 3

URL="http://127.0.0.1:18000/?v=1787296072919"
echo "== 设置网址: $URL =="
curl -s -X POST -H "Content-Type: application/json" -d "{\"url\":\"$URL\"}" http://127.0.0.1:18081/api/meeting; echo
echo "== 开始 =="
curl -s -X POST http://127.0.0.1:18081/api/meeting/start; echo

for i in $(seq 1 60); do
  sleep 10
  ST=$(curl -s http://127.0.0.1:18081/api/status)
  PH=$(echo "$ST" | grep -o '"phase":"[^"]*"' | head -1)
  echo "t=$((i*10))s $PH"
  case "$PH" in
    *in_meeting*) break ;;
    *error*|*stopped*) break ;;
  esac
done

echo "== 最终状态与事件 =="
curl -s http://127.0.0.1:18081/api/status | python3 -c "
import json, sys
d = json.load(sys.stdin)
print('phase:', d['phase'], 'running:', d['running'], 'err:', d.get('error',''))
for e in d['events']:
    print(' ', e['text'])
"
kill $ORCH_PID 2>/dev/null
