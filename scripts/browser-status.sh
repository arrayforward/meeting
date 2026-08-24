#!/usr/bin/env bash
# 打印 browser-mcp 状态
TOKEN=$(cat /mnt/d/agent/meeting/token.txt)
echo "== /api/status =="
curl -s -H "Authorization: Bearer $TOKEN" http://127.0.0.1:8765/api/status
echo
echo "== /api/devices =="
curl -s -H "Authorization: Bearer $TOKEN" http://127.0.0.1:8765/api/devices
echo
