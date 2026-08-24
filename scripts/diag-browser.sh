#!/usr/bin/env bash
# 诊断 browser-mcp 与 Chrome 状态
set -uo pipefail
echo "=== browser-mcp 进程 ==="
ps aux | grep -E "browser-mcp" | grep -v grep
echo
echo "=== Chrome 进程 ==="
ps aux | grep -E "chrome" | grep -v grep | head -5
echo
echo "=== Xvfb ==="
ps aux | grep -E "Xvfb" | grep -v grep
echo
echo "=== 监听端口 ==="
ss -tlnp 2>/dev/null | grep -E "8765|9222|9223|9224|9225"
echo
echo "=== browser.log 尾部 50 行 ==="
tail -50 /tmp/meeting-logs/browser.log
