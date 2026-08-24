#!/usr/bin/env bash
# 彻底清理 browser-mcp 状态并重启（清理残留 pulse/chrome/profile）
set -euo pipefail
pkill -x browser-mcp 2>/dev/null || true
pkill -x chrome 2>/dev/null || true
pkill -x pulseaudio 2>/dev/null || true
sleep 2
rm -rf ~/.browser-mcp
cd /mnt/d/agent/browser-mcp
nohup ./build/browser-mcp start --port 8765 > /tmp/meeting-logs/browser.log 2>&1 &
sleep 3
# 重新签发 token（~/.browser-mcp 已清，JWT secret 已变）
./build/browser-mcp token issue --subject meeting --expires 365d --out /mnt/d/agent/meeting/token.txt
TOKEN=$(cat /mnt/d/agent/meeting/token.txt)
curl -s -H "Authorization: Bearer $TOKEN" http://127.0.0.1:8765/api/status
echo
