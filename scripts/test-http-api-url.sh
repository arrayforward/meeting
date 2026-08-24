#!/usr/bin/env bash
# 验证「人工输入网址」：上传现有测试页 → POST /api/meeting 指定 → 开始 → 观察
cd /mnt/d/agent/meeting
source config.env
TOKEN=$(cat "$BROWSER_MCP_TOKEN_FILE")
BASE=http://127.0.0.1:18080

URL=$(python3 - "$TOKEN" <<'PYEOF'
import json, sys, urllib.request
token = sys.argv[1]
payload = json.dumps({"jsonrpc": "2.0", "id": 1, "method": "tools/call",
                      "params": {"name": "media_upload", "arguments": {"path": "/mnt/d/agent/meeting/out/meeting.html"}}}).encode()
req = urllib.request.Request("http://127.0.0.1:8765/mcp", data=payload, method="POST",
                             headers={"Authorization": "Bearer " + token,
                                      "Content-Type": "application/json",
                                      "Accept": "application/json, text/event-stream"})
with urllib.request.urlopen(req, timeout=30) as resp:
    body = resp.read().decode()
for line in body.splitlines():
    if line.startswith("data:"):
        msg = json.loads(line[5:].strip())
        text = msg["result"]["content"][0]["text"]
        print(json.loads(text)["url"])
        break
PYEOF
)
echo "== 已上传测试页: $URL =="
echo "== 设置网址 =="
curl -s -X POST -H "Content-Type: application/json" -d "{\"url\":\"$URL\"}" "$BASE/api/meeting"; echo
echo "== 开始 =="
curl -s -X POST "$BASE/api/meeting/start"; echo
for i in $(seq 1 30); do
  sleep 5
  ST=$(curl -s "$BASE/api/status")
  PH=$(echo "$ST" | grep -o '"phase":"[^"]*"' | head -1)
  RUN=$(echo "$ST" | grep -o '"running":[a-z]*' | head -1)
  echo "t=$((i*5))s $PH $RUN"
  case "$PH" in
    *in_meeting*) break ;;
    *error*) break ;;
  esac
done
echo "== 状态 =="
curl -s "$BASE/api/status" | head -c 500; echo
