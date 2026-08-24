#!/usr/bin/env bash
echo "=== WSL 访问 127.0.0.1:18000 ==="
curl -s -m 5 -o /dev/null -w "HTTP %{http_code}\n" "http://127.0.0.1:18000/" 2>&1 || echo "curl failed"
echo "=== Windows 主机 IP 探测 ==="
WINIP=$(ip route show default | awk '{print $3}')
echo "win host ip = $WINIP"
curl -s -m 5 -o /dev/null -w "HTTP %{http_code}\n" "http://$WINIP:18000/" 2>&1 || echo "curl failed"
echo "=== Windows 侧 18000 监听探测 ==="
powershell.exe -NoProfile -Command "Get-NetTCPConnection -LocalPort 18000 -State Listen -ErrorAction SilentlyContinue | Select-Object LocalAddress,LocalPort,OwningProcess | Format-Table -AutoSize" 2>/dev/null || echo "ps failed"
