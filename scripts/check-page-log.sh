#!/usr/bin/env bash
# 读取会议页当前状态与日志（验证 mic_input / speaker_play 事件）
cd /mnt/d/agent/meeting
source config.env
TOKEN=$(cat "$BROWSER_MCP_TOKEN_FILE")
JS='JSON.stringify({status:document.querySelector("#status").textContent, log:document.querySelector("#log").textContent.slice(-1500)})'
python3 - "$TOKEN" "$JS" <<'PYEOF'
import json, sys, urllib.request
token, js = sys.argv[1], sys.argv[2]
payload = json.dumps({"jsonrpc": "2.0", "id": 1, "method": "tools/call",
                      "params": {"name": "evaluate", "arguments": {"script": js}}}).encode()
req = urllib.request.Request("http://127.0.0.1:8765/mcp", data=payload, method="POST",
                             headers={"Authorization": "Bearer " + token,
                                      "Content-Type": "application/json",
                                      "Accept": "application/json, text/event-stream"})
with urllib.request.urlopen(req, timeout=30) as resp:
    body = resp.read().decode()
for line in body.splitlines():
    if line.startswith("data:"):
        msg = json.loads(line[5:].strip())
        print(msg["result"]["content"][0]["text"])
PYEOF
