#!/usr/bin/env bash
# 验证：HTTP 模式 + 新截图频率/省 LLM 逻辑
cd /mnt/d/agent/meeting
source config.env
./bin/orchestrator --no-voice --http :18080 > /tmp/meeting-logs/vision-test.log 2>&1 &
ORCH_PID=$!
sleep 3

echo "== 设置空 URL（自动测试页）=="
curl -s -X POST -H "Content-Type: application/json" -d '{"url":""}' http://127.0.0.1:18080/api/meeting; echo
echo "== 开始 =="
curl -s -X POST http://127.0.0.1:18080/api/meeting/start; echo

for i in $(seq 1 40); do
  sleep 5
  ST=$(curl -s http://127.0.0.1:18080/api/status)
  PH=$(echo "$ST" | grep -o '"phase":"[^"]*"' | head -1)
  echo "t=$((i*5))s $PH"
  case "$PH" in
    *in_meeting*) break ;;
    *error*|*stopped*) break ;;
  esac
done

echo "== 最终状态 =="
curl -s http://127.0.0.1:18080/api/status | python3 -c "
import json, sys
d = json.load(sys.stdin)
print('phase:', d['phase'], 'running:', d['running'])
for e in d['events']:
    print(' ', e['text'])
"
kill $ORCH_PID 2>/dev/null
