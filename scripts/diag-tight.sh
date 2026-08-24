#!/usr/bin/env bash
echo "=== orchestrator 进程 ==="
ps aux | grep -E "orchestrator" | grep -v grep || echo "none"
echo
echo "=== tight.log 尾部 40 行 ==="
tail -40 /tmp/meeting-logs/tight.log 2>/dev/null || echo "(无日志)"
echo
echo "=== :18081 状态接口 ==="
curl -s -m 5 http://127.0.0.1:18081/api/status 2>/dev/null | head -c 1200 || echo "端口未监听"
echo
echo "=== 隧道状态 ==="
ss -tln 2>/dev/null | grep -E "18000|18010" || echo "隧道端口未监听"
ps aux | grep tunnel.py | grep -v grep || echo "无隧道进程"
