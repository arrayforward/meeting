#!/usr/bin/env bash
echo "=== WSL tunnel log ==="
cat /tmp/meeting-logs/tunnel.log 2>/dev/null || echo "(no log)"

echo "=== WSL 隧道进程 ==="
ps aux | grep tunnel.py | grep -v grep || echo none

echo "=== WSL 本地 18000 监听 ==="
ss -tlnp 2>/dev/null | grep 18000 || echo "no listen on 18000"

echo "=== Windows tunnel 进程 ==="
powershell.exe -NoProfile -Command 'Get-CimInstance Win32_Process -Filter "Name='"'"'python.exe'"'"'" | Where-Object { $_.CommandLine -match "tunnel.py" } | Select-Object ProcessId,CommandLine | Format-List' 2>&1 | head -8

echo "=== Windows 端 18010 直测 ==="
powershell.exe -NoProfile -Command 'curl.exe -s -m 5 -o NUL -w "%{http_code}" http://127.0.0.1:18010/' 2>&1
echo

echo "=== WSL 访问 Windows 18010 ==="
curl -s -m 5 -o /dev/null -w "HTTP %{http_code}\n" http://172.22.16.1:18010/ 2>&1 || echo "curl fail"
